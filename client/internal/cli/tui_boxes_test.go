package cli

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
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
// two boxes asks both, each with a token of its own (the token's aud is
// the box), and the line said while the first reads wait names both.
// Every command still refuses there, in its own words.
func TestScreenAsksEveryBox(t *testing.T) {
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
	asked := map[string]int{}
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		asked[r.URL.Host]++
		mu.Unlock()
		select {
		case <-errOut.first:
		case <-time.After(20 * time.Second): // a guard
			t.Error("nothing said while the first reads waited")
		}
		cancel()
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	var out bytes.Buffer
	code := Main(ctx, nil, Env{Terminal: true,
		Getenv: func(k string) string { return env[k] }, Stdout: &out, Stderr: errOut, Dir: top, Home: home,
		Now: time.Now, Sleep: func(context.Context, time.Duration) error { return nil },
		Transport: rt, Run: gitTop(top), Signer: &lockedSigner{}, Version: "test",
	})
	want := "motel: asking 2 boxes (a.example.com, b.example.com) who you are and for their apps; the screen opens when they answer, or within a minute if one does not (ctrl-c quits)\n"
	if code != client.ExitInterrupted || errOut.String() != want || out.Len() != 0 {
		t.Errorf("exit %d, stderr %q, stdout %q; want %d, %q and nothing", code, errOut.String(), out.String(), client.ExitInterrupted, want)
	}
	mu.Lock()
	hosts := []string{}
	for h := range asked {
		hosts = append(hosts, h)
	}
	mu.Unlock()
	slices.Sort(hosts)
	if !slices.Equal(hosts, []string{"a.example.com", "b.example.com"}) {
		t.Errorf("asked %v, want both boxes", hosts)
	}

	for _, args := range [][]string{{"whoami"}, {"status", "blog"}, {"box", "status"}} {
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
