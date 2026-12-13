package cli

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/smallhoursorg/motel/client/internal/client"
	"github.com/smallhoursorg/motel/client/internal/local"
	"github.com/smallhoursorg/motel/client/internal/sshkey"
)

// gitTop answers `git rev-parse --show-toplevel` with its directory,
// and runs no other program.
type gitTop string

func (g gitTop) Output(_ context.Context, c local.Cmd) ([]byte, error) {
	if c.Name == "git" && len(c.Args) > 0 && c.Args[0] == "rev-parse" {
		return []byte(string(g) + "\n"), nil
	}
	return nil, errors.New("exit status 127")
}

// twoBoxes is a box repository of a.example.com and b.example.com.
func twoBoxes(t *testing.T) string {
	t.Helper()
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range []string{"a.example.com", "b.example.com"} {
		if err := os.MkdirAll(filepath.Join(top, b), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(top, b, "Caddyfile"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return top
}

// lockedSigner is fixedSigner for several boxes signing at once.
type lockedSigner struct {
	mu sync.Mutex
	s  fixedSigner
}

func (l *lockedSigner) Sign(ctx context.Context, k sshkey.Key, ns string, m []byte) ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.s.Sign(ctx, k, ns, m)
}

// TestScreenAsksEveryBox: motel alone at the top of a box repository of
// two boxes waits for neither: the screen opens on all with no line said
// before it, and asks both boxes; each with a token of its own, whose
// aud is the box it is sent to. Under a real pty (script(1) makes one),
// as the screen needs a terminal.
func TestScreenAsksEveryBox(t *testing.T) {
	script := ptyScript(t, "the boxes' first reads, made with the screen up, are not held here")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, script, "-qec", self+" -test.run=^TestScreenAsksEveryBoxHelper$ -test.count=1 -test.v", "/dev/null")
	cmd.Env = append(os.Environ(), "MOTEL_TEST_BOXES_HELPER=1", "TERM=xterm")
	out, _ := cmd.CombinedOutput()
	tty := string(out)
	if !strings.Contains(tty, "\x1b[?1049h") {
		t.Fatalf("the screen did not open:\n%q", tty)
	}
	var asked []string
	for _, l := range strings.Split(tty, "\n") {
		if _, a, ok := strings.Cut(l, "ASKED "); ok {
			asked = append(asked, strings.TrimSpace(a))
		}
	}
	for _, host := range []string{"a.example.com ", "b.example.com "} {
		if !slices.ContainsFunc(asked, func(a string) bool { return strings.HasPrefix(a, host) }) {
			t.Errorf("asked %q: want a.example.com and b.example.com", asked)
		}
	}
	for _, a := range asked {
		if host, aud, _ := strings.Cut(a, " aud "); host != aud {
			t.Errorf("%s was sent a token for %q", host, aud)
		}
	}
	_, got, _ := strings.Cut(tty, "RESULT ")
	got, _, _ = strings.Cut(got, "\n")
	want := `exit 130, stderr ""`
	if strings.TrimSpace(got) != want {
		t.Errorf("got %s; want %s", got, want)
	}
}

// TestScreenAsksEveryBoxHelper is not a test of its own:
// TestScreenAsksEveryBox runs the test binary with it under a pty,
// where the screen can open. Neither box answers; the run ends once
// both are asked.
func TestScreenAsksEveryBoxHelper(t *testing.T) {
	if os.Getenv("MOTEL_TEST_BOXES_HELPER") == "" {
		t.Skip("run by TestScreenAsksEveryBox")
	}
	was := askingAfter
	askingAfter = time.Millisecond
	t.Cleanup(func() { askingAfter = was })
	top, home := twoBoxes(t), t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "me.pub"), []byte(meLine+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"MOTEL_KEY": "~/me.pub"}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errOut := newHeard()
	var mu sync.Mutex
	var asked []string
	hosts := map[string]bool{}
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		asked = append(asked, r.URL.Host+" aud "+tokenAud(r))
		hosts[r.URL.Host] = true
		if len(hosts) == 2 {
			cancel()
		}
		mu.Unlock()
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	var out bytes.Buffer
	code := Main(ctx, nil, Env{Terminal: true,
		Getenv: func(k string) string { return env[k] }, Stdout: &out, Stderr: errOut, Dir: top, Home: home,
		Now: time.Now, Sleep: func(context.Context, time.Duration) error { return nil },
		Transport: rt, Run: gitTop(top), Signer: &lockedSigner{}, Version: "test",
	})
	mu.Lock()
	for _, a := range asked {
		_, _ = os.Stdout.WriteString("ASKED " + a + "\n")
	}
	mu.Unlock()
	_, _ = os.Stdout.WriteString("RESULT exit " + strconv.Itoa(code) + ", stderr " + strconv.Quote(errOut.String()) + "\n")
}

// tokenAud is the aud of the token r is sent with: Motel m1.<claims>.<sig>,
// the claims base64url JSON.
func tokenAud(r *http.Request) string {
	tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Motel m1.")
	claims, err := base64.RawURLEncoding.DecodeString(strings.SplitN(tok, ".", 2)[0])
	if err != nil {
		return "none"
	}
	var c struct{ Aud string }
	if json.Unmarshal(claims, &c) != nil {
		return "none"
	}
	return c.Aud
}

// TestCommandsRefuseAtTheTop: every command but the screen still
// refuses at the top of several boxes, in its own words, and asks
// nothing.
func TestCommandsRefuseAtTheTop(t *testing.T) {
	top, home := twoBoxes(t), t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "me.pub"), []byte(meLine+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"MOTEL_KEY": "~/me.pub"}
	for _, args := range [][]string{{"whoami"}, {"status", "blog"}, {"box", "status"}, {"box", "health"}} {
		var out, errOut bytes.Buffer
		code := Main(context.Background(), args, Env{
			Getenv: func(k string) string { return env[k] }, Stdout: &out, Stderr: &errOut, Dir: top, Home: home,
			Now: time.Now, Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				t.Errorf("%v asked %s", args, r.URL)
				return nil, errors.New("not asked")
			}), Run: gitTop(top), Signer: &lockedSigner{}, Version: "test",
		})
		want := "motel: this repository has 2 boxes (a.example.com, b.example.com): name one with --box, or run inside its directory\n"
		if code != client.ExitUsage || errOut.String() != want {
			t.Errorf("motel %v at the top: exit %d, %q", args, code, errOut.String())
		}
	}
}
