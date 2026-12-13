package cli

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/smallhoursorg/motel/client/internal/client"
	"github.com/smallhoursorg/motel/client/internal/local"
	"github.com/smallhoursorg/motel/client/internal/sshkey"
	"github.com/smallhoursorg/motel/liveswap/wire"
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
	return boxRepo(t, "a.example.com", "b.example.com")
}

// boxRepo is a box repository of the hosts given.
func boxRepo(t *testing.T, hosts ...string) string {
	t.Helper()
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range hosts {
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
// two boxes asks the first before the screen opens, the line said while
// it waits naming it alone, and the second once the screen is up; each
// with a token of its own, whose aud is the box it is sent to. Under a
// real pty (script(1) makes one), as the screen needs a terminal.
func TestScreenAsksEveryBox(t *testing.T) {
	script := ptyScript(t, "the second box's first read, made with the screen up, is not held here")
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
	if len(asked) == 0 || !strings.HasPrefix(asked[0], "a.example.com ") || !slices.ContainsFunc(asked, func(a string) bool { return strings.HasPrefix(a, "b.example.com ") }) {
		t.Errorf("asked %q: want a.example.com first, and b.example.com", asked)
	}
	for _, a := range asked {
		if host, aud, _ := strings.Cut(a, " aud "); host != aud {
			t.Errorf("%s was sent a token for %q", host, aud)
		}
	}
	_, got, _ := strings.Cut(tty, "RESULT ")
	got, _, _ = strings.Cut(got, "\n")
	want := `exit 130, stderr "motel: asking a.example.com who you are and for its apps; the screen opens when it answers, or within a minute if it does not (ctrl-c quits)\n"`
	if strings.TrimSpace(got) != want {
		t.Errorf("got %s; want %s", got, want)
	}
}

// TestScreenAsksEveryBoxHelper is not a test of its own:
// TestScreenAsksEveryBox runs the test binary with it under a pty,
// where the screen can open. The first box does not answer, once the
// line is said; the run ends at the second box's first read.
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
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		asked = append(asked, r.URL.Host+" aud "+tokenAud(r))
		mu.Unlock()
		if r.URL.Host == "b.example.com" {
			cancel()
			<-r.Context().Done()
			return nil, r.Context().Err()
		}
		select {
		case <-errOut.first:
		case <-r.Context().Done():
		case <-time.After(20 * time.Second): // a guard
		}
		return nil, errors.New("no answer")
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

// TestBoxesSignOneAtATime: in a run of several boxes, two boxes whose
// tokens are due at once are signed one after the other, never both at
// once: as the screen opens, b.example.com and c.example.com sign their
// first tokens together. Under a real pty, as TestScreenAsksEveryBox.
func TestBoxesSignOneAtATime(t *testing.T) {
	script := ptyScript(t, "two boxes signing at once is not held here")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, script, "-qec", self+" -test.run=^TestBoxesSignOneAtATimeHelper$ -test.count=1 -test.v", "/dev/null")
	cmd.Env = append(os.Environ(), "MOTEL_TEST_SIGN_HELPER=1", "TERM=xterm")
	out, _ := cmd.CombinedOutput()
	tty := string(out)
	_, got, ok := strings.Cut(tty, "RESULT ")
	if !ok {
		t.Fatalf("the helper said nothing:\n%q", tty)
	}
	got, _, _ = strings.Cut(got, "\n")
	if want := "exit 130, at most 1 signing at once, asked b.example.com c.example.com"; strings.TrimSpace(got) != want {
		t.Errorf("got %s; want %s", got, want)
	}
}

// TestBoxesSignOneAtATimeHelper is not a test of its own:
// TestBoxesSignOneAtATime runs the test binary with it under a pty. The
// first box does not answer, its token kept; each signature after its
// first waits up to a second for another to begin beside it, and the
// run ends once b.example.com and c.example.com have both been asked.
func TestBoxesSignOneAtATimeHelper(t *testing.T) {
	if os.Getenv("MOTEL_TEST_SIGN_HELPER") == "" {
		t.Skip("run by TestBoxesSignOneAtATime")
	}
	top, home := boxRepo(t, "a.example.com", "b.example.com", "c.example.com"), t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "me.pub"), []byte(meLine+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"MOTEL_KEY": "~/me.pub"}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sig := &besideSigner{beside: make(chan struct{})}
	var mu sync.Mutex
	asked := map[string]bool{}
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "a.example.com" {
			return nil, errors.New("no answer")
		}
		mu.Lock()
		asked[r.URL.Host] = tokenAud(r) == r.URL.Host
		if len(asked) == 2 {
			cancel()
		}
		mu.Unlock()
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	var out, errOut bytes.Buffer
	code := Main(ctx, nil, Env{Terminal: true,
		Getenv: func(k string) string { return env[k] }, Stdout: &out, Stderr: &errOut, Dir: top, Home: home,
		Now: time.Now, Sleep: func(context.Context, time.Duration) error { return nil },
		Transport: rt, Run: gitTop(top), Signer: sig, Version: "test",
	})
	mu.Lock()
	var hosts []string
	for h, own := range asked {
		if own {
			hosts = append(hosts, h)
		}
	}
	mu.Unlock()
	slices.Sort(hosts)
	sig.mu.Lock()
	most := sig.most
	sig.mu.Unlock()
	_, _ = os.Stdout.WriteString("RESULT exit " + strconv.Itoa(code) + ", at most " + strconv.Itoa(most) + " signing at once, asked " + strings.Join(hosts, " ") + "\n")
}

// besideSigner counts the signatures made at once (most). Each after the
// first waits up to a second for another to begin beside it, so two
// asked together are always seen together.
type besideSigner struct {
	mu       sync.Mutex
	n, now   int
	most     int
	beside   chan struct{}
	together bool
}

func (b *besideSigner) Sign(ctx context.Context, k sshkey.Key, ns string, m []byte) ([]byte, error) {
	b.mu.Lock()
	b.n++
	first := b.n == 1
	b.now++
	b.most = max(b.most, b.now)
	if b.now > 1 && !b.together {
		b.together = true
		close(b.beside)
	}
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		b.now--
		b.mu.Unlock()
	}()
	if !first {
		select {
		case <-b.beside:
		case <-time.After(time.Second):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return (&fixedSigner{}).Sign(ctx, k, ns, m)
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

// TestBoxWaitingItsTurnIsNotWaitingForItsBox: a box in front, waiting
// for its turn behind other boxes' signatures, is not taken as waiting
// for its own box: the title bar never says `waiting Ns for an answer`.
// Under a real pty, as TestScreenAsksEveryBox. b, c and d sign as the
// screen opens, 4.2 s each (under the 5 s after which a key that needs
// no touch has the title bar say it waits for the key); as the second
// of them begins, the one still waiting is named, and → puts it in
// front, its whoami waiting on for its turn.
func TestBoxWaitingItsTurnIsNotWaitingForItsBox(t *testing.T) {
	script := ptyScript(t, "the title bar of a box waiting its turn is not held here")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	last := filepath.Join(t.TempDir(), "last")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, script, "-qec", self+" -test.run=^TestBoxWaitingItsTurnHelper$ -test.count=1 -test.v", "/dev/null")
	cmd.Env = append(os.Environ(), "MOTEL_TEST_TURN_HELPER="+last, "TERM=xterm")
	keys, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var host []byte
	for host == nil && ctx.Err() == nil {
		host, _ = os.ReadFile(last)
		time.Sleep(20 * time.Millisecond)
	}
	for range slices.Index([]string{"a.example.com", "b.example.com", "c.example.com", "d.example.com"}, string(host)) {
		_, _ = keys.Write([]byte("\x1b[C"))
		time.Sleep(50 * time.Millisecond)
	}
	_ = cmd.Wait()
	_ = keys.Close()
	tty := out.String()
	_, got, ok := strings.Cut(tty, "RESULT ")
	if !ok {
		t.Fatalf("the helper said nothing:\n%q", tty)
	}
	got, _, _ = strings.Cut(got, "\n")
	if want := "exit 130, " + string(host) + " in front while it waited"; strings.TrimSpace(got) != want {
		t.Fatalf("got %s; want %s", got, want)
	}
	// The words as drawn: tcell moves the cursor between them, where a
	// space would be.
	drawn := regexp.MustCompile(`(\x1b(\[[0-9;?>]*[A-Za-z]|\([A-Z0-9])| )+`).ReplaceAllString(tty, " ")
	if !strings.Contains(drawn, "["+string(host)+"]") {
		t.Fatalf("%s was never in front", host)
	}
	if w := regexp.MustCompile(`waiting [0-9]+s for an answer`).FindString(drawn); w != "" {
		t.Errorf("%s, waiting its turn, was said to be %q", host, w)
	}
}

// TestBoxWaitingItsTurnHelper is not a test of its own:
// TestBoxWaitingItsTurnIsNotWaitingForItsBox runs the test binary with
// it under a pty, MOTEL_TEST_TURN_HELPER naming the file that names the
// box still waiting. a.example.com answers as the fake box does; b, c
// and d are asked and never answer. The run ends a second after the
// last of their signatures.
func TestBoxWaitingItsTurnHelper(t *testing.T) {
	last := os.Getenv("MOTEL_TEST_TURN_HELPER")
	if last == "" {
		t.Skip("run by TestBoxWaitingItsTurnIsNotWaitingForItsBox")
	}
	hosts := []string{"a.example.com", "b.example.com", "c.example.com", "d.example.com"}
	top, home := boxRepo(t, hosts...), t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "me.pub"), []byte(meLine+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"MOTEL_KEY": "~/me.pub"}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fb := newFakeBox(t)
	fb.whoami.Box = "a.example.com"
	fb.apps = wire.Apps{Apps: []wire.AppEntry{{Name: "blog"}}}
	var mu sync.Mutex
	front := ""
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "a.example.com" {
			<-r.Context().Done()
			return nil, r.Context().Err()
		}
		mu.Lock()
		defer mu.Unlock()
		rec := httptest.NewRecorder()
		fb.srv.Config.Handler.ServeHTTP(rec, r)
		resp := rec.Result()
		resp.Request = r
		return resp, nil
	})
	sig := &turnSigner{hosts: hosts[1:], last: func(h string) {
		mu.Lock()
		front = h
		mu.Unlock()
		_ = os.WriteFile(last+".new", []byte(h), 0o600)
		_ = os.Rename(last+".new", last)
	}, end: cancel}
	var out, errOut bytes.Buffer
	code := Main(ctx, nil, Env{Terminal: true,
		Getenv: func(k string) string { return env[k] }, Stdout: &out, Stderr: &errOut, Dir: top, Home: home,
		Now: time.Now, Sleep: func(context.Context, time.Duration) error { return nil },
		Transport: rt, Run: gitTop(top), Signer: sig, Version: "test",
	})
	mu.Lock()
	said := front + " in front while it waited"
	mu.Unlock()
	sig.mu.Lock()
	if len(sig.auds) != 4 || sig.auds[3] != front {
		said = "signed " + strings.Join(sig.auds, " ") + ", " + front + " named"
	}
	sig.mu.Unlock()
	_, _ = os.Stdout.WriteString("RESULT exit " + strconv.Itoa(code) + ", " + said + "\n")
}

// turnSigner signs at once for a.example.com, and holds the other
// boxes' signatures 4.2 s each. As the second of those begins it names
// (last) the one of hosts not yet signing, and a second after that
// one's signature it ends the run.
type turnSigner struct {
	hosts []string
	mu    sync.Mutex
	auds  []string
	last  func(string)
	end   func()
}

func (s *turnSigner) Sign(ctx context.Context, k sshkey.Key, ns string, m []byte) ([]byte, error) {
	var c struct{ Aud string }
	_ = json.Unmarshal(m, &c)
	s.mu.Lock()
	s.auds = append(s.auds, c.Aud)
	n, auds := len(s.auds), slices.Clone(s.auds)
	s.mu.Unlock()
	if n == 1 {
		return (&fixedSigner{}).Sign(ctx, k, ns, m)
	}
	if n == 3 {
		for _, h := range s.hosts {
			if !slices.Contains(auds, h) {
				s.last(h)
			}
		}
	}
	select {
	case <-time.After(4200 * time.Millisecond):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if n == 4 {
		time.AfterFunc(time.Second, s.end)
	}
	return (&fixedSigner{}).Sign(ctx, k, ns, m)
}
