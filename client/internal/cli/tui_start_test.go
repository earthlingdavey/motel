package cli

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/smallhoursorg/motel/client/internal/client"
	"github.com/smallhoursorg/motel/client/internal/local"
	"github.com/smallhoursorg/motel/client/internal/sshkey"
	"github.com/smallhoursorg/motel/client/internal/tui/demo"
	"github.com/smallhoursorg/motel/client/internal/tui/door"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
	"github.com/smallhoursorg/motel/liveswap/wire"
)

// skLine is a hardware key, made up for these tests.
const skLine = "sk-ssh-ed25519@openssh.com AAAAGnNrLXNzaC1lZDI1NTE5QG9wZW5zc2guY29tAAAAIMuTYJV40qpZ7rH7T4/BJP6ERoj5JgqFQwHIEBTe5wrnAAAABHNzaDo=" // gitleaks:allow — made up for this test

// repoMachine answers git's top level with top, and runs ssh-keygen
// as keygen when it is set; it has no other program.
type repoMachine struct {
	top    string
	keygen *standInKeygen
}

func (m *repoMachine) Output(ctx context.Context, c local.Cmd) ([]byte, error) {
	switch {
	case c.Name == "git" && len(c.Args) > 0 && c.Args[0] == "rev-parse":
		return []byte(m.top + "\n"), nil
	case c.Name == "ssh-keygen" && m.keygen != nil:
		return m.keygen.Output(ctx, c)
	}
	return nil, exec.ErrNotFound
}

// audOf is the box a token's claims name, from the Authorization header
// or the claims themselves.
func audOf(b []byte) string {
	s, ok := strings.CutPrefix(string(b), sshkey.Scheme+" "+sshkey.Envelope)
	if ok {
		claims, _, _ := strings.Cut(s, ".")
		b, _ = base64.RawURLEncoding.DecodeString(claims)
	}
	var c struct{ Aud string }
	_ = json.Unmarshal(b, &c)
	return c.Aud
}

// expOf is the exp of a token's claims.
func expOf(h string) int64 {
	s, _ := strings.CutPrefix(h, sshkey.Scheme+" "+sshkey.Envelope)
	claims, _, _ := strings.Cut(s, ".")
	b, _ := base64.RawURLEncoding.DecodeString(claims)
	var c struct{ Exp int64 }
	_ = json.Unmarshal(b, &c)
	return c.Exp
}

// fleet is a repository's boxes as the transport reaches them: each a
// box whose whoami is about the key, its person a viewer of the box,
// with one app, blog, and no alert firing; or one that refuses every
// token (Go's plain 404), or does not answer.
type fleet struct {
	key            string // the key's fingerprint
	refuse, silent map[string]bool
	mu             sync.Mutex
	asked          map[string][]string // each host's paths, in order
	auds           map[string][]string // the aud of each token it was sent
	exps           map[string]int64    // the exp of the token it was last sent
	changed        chan struct{}
}

func newFleet(key string) *fleet {
	return &fleet{key: key, refuse: map[string]bool{}, silent: map[string]bool{}, asked: map[string][]string{}, auds: map[string][]string{}, exps: map[string]int64{}, changed: make(chan struct{}, 1)}
}

func (f *fleet) RoundTrip(r *http.Request) (*http.Response, error) {
	host := r.URL.Hostname()
	f.mu.Lock()
	f.asked[host] = append(f.asked[host], r.URL.Path)
	f.auds[host] = append(f.auds[host], audOf([]byte(r.Header.Get("Authorization"))))
	f.exps[host] = expOf(r.Header.Get("Authorization"))
	f.mu.Unlock()
	select {
	case f.changed <- struct{}{}:
	default:
	}
	if f.silent[host] {
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
	}
	w := httptest.NewRecorder()
	w.Header().Set("Content-Type", "application/json")
	switch {
	case f.refuse[host]:
		http.NotFound(w, r)
	case r.URL.Path == "/_motel/whoami":
		_, _ = w.Write(encode(wire.WhoAmI{Name: "alice@example.com", Key: f.key, Roles: []wire.RoleHeld{{Role: "viewer", Scope: "box"}},
			Box: host, Version: "v0.8.2", Protocol: 1, TokenExpiresAt: time.Now().Add(9 * time.Minute)}))
	case r.URL.Path == "/_motel/apps":
		_, _ = w.Write(encode(wire.Apps{Apps: []wire.AppEntry{{Name: "blog", Summary: &wire.AppSummary{Phase: "idle"}}}}))
	case r.URL.Path == "/_motel/alerts":
		_, _ = w.Write([]byte(`{"monitor":"on","alerts":[],"silences":[]}` + "\n"))
	case r.URL.Path == "/blog":
		_, _ = w.Write(encode(wire.Status{App: "blog", Phase: "idle"}))
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"not found"}` + "\n"))
	}
	res := w.Result()
	res.Request = r
	return res, nil
}

// paths is what host was asked, in order.
func (f *fleet) paths(host string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.asked[host])
}

// waitAsked waits until every host in hosts has been asked each path.
func (f *fleet) waitAsked(t *testing.T, hosts []string, paths ...string) {
	t.Helper()
	guard := time.After(10 * time.Second)
	for {
		missing := ""
		for _, h := range hosts {
			got := f.paths(h)
			for _, p := range paths {
				if !slices.Contains(got, p) && missing == "" {
					missing = h + " " + p
				}
			}
		}
		if missing == "" {
			return
		}
		select {
		case <-f.changed:
		case <-guard:
			t.Fatalf("after 10 s, %s was not asked", missing)
		}
	}
}

// shownScreen is an 80x24 simulation screen that keeps the text of
// every frame shown and says when one is, and why motel ended if it
// did.
type shownScreen struct {
	tcell.SimulationScreen
	mu     sync.Mutex
	text   string
	frames []string
	drawn  chan struct{}
	gone   chan struct{}
	why    string
}

func newShown() *shownScreen {
	return &shownScreen{SimulationScreen: tcell.NewSimulationScreen("UTF-8"), drawn: make(chan struct{}, 1), gone: make(chan struct{})}
}

// ended says motel ended, and why.
func (s *shownScreen) ended(why string) {
	s.mu.Lock()
	s.why = why
	s.mu.Unlock()
	close(s.gone)
}

func (s *shownScreen) Init() error {
	if err := s.SimulationScreen.Init(); err != nil {
		return err
	}
	s.SetSize(80, 24)
	return nil
}

func (s *shownScreen) Show() {
	s.SimulationScreen.Show()
	cells, w, h := s.GetContents()
	var b strings.Builder
	for y := range h {
		var l strings.Builder
		for x := range w {
			l.WriteString(string(cells[y*w+x].Runes))
		}
		b.WriteString(strings.TrimRight(l.String(), " ") + "\n")
	}
	s.mu.Lock()
	s.text = b.String()
	s.frames = append(s.frames, s.text)
	s.mu.Unlock()
	select {
	case s.drawn <- struct{}{}:
	default:
	}
}

// first waits for a frame with the row of boxes, and returns the first
// such frame drawn, whenever the test looks.
func (s *shownScreen) first(t *testing.T) []string {
	t.Helper()
	s.wait(t, "with the row of boxes", func(l []string) bool { return strings.Contains(l[1], "←→ box") })
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, f := range s.frames {
		if l := strings.Split(f, "\n"); len(l) > 2 && strings.Contains(l[1], "←→ box") {
			return l
		}
	}
	return nil
}

// seen says whether any frame shown so far is one ok takes.
func (s *shownScreen) seen(ok func(lines []string) bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, f := range s.frames {
		if l := strings.Split(f, "\n"); len(l) > 2 && ok(l) {
			return true
		}
	}
	return false
}

// wait waits for a frame ok takes, and returns its lines.
func (s *shownScreen) wait(t *testing.T, what string, ok func(lines []string) bool) []string {
	t.Helper()
	guard := time.After(10 * time.Second)
	for {
		s.mu.Lock()
		lines := strings.Split(s.text, "\n")
		s.mu.Unlock()
		if len(lines) > 2 && ok(lines) {
			return lines
		}
		select {
		case <-s.drawn:
		case <-s.gone:
			s.mu.Lock()
			why := s.why
			s.mu.Unlock()
			t.Fatalf("no frame %s: %s; the last:\n%s", what, why, strings.Join(lines, "\n"))
		case <-guard:
			t.Fatalf("no frame %s in 10 s; the last:\n%s", what, strings.Join(lines, "\n"))
		}
	}
}

// lockedBuffer is a buffer written from several goroutines.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// heldKey is the key: each signature waits for the test's word, nil
// to sign, an error to fail, or for its context's end.
type heldKey struct {
	entered  chan heldSig
	mu       sync.Mutex
	in, most int
}

type heldSig struct {
	aud string
	end chan error
}

func (k *heldKey) Sign(ctx context.Context, key sshkey.Key, ns string, m []byte) ([]byte, error) {
	k.mu.Lock()
	k.in++
	k.most = max(k.most, k.in)
	k.mu.Unlock()
	defer func() {
		k.mu.Lock()
		k.in--
		k.mu.Unlock()
	}()
	e := heldSig{audOf(m), make(chan error, 1)}
	select {
	case k.entered <- e:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	select {
	case err := <-e.end:
		if err != nil {
			return nil, err
		}
		return (&fixedSigner{}).Sign(ctx, key, ns, m)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// toldNow is the clock, telling told each time oneAtATime reads it: as
// a box begins to wait its turn behind another's signature, and as its
// wait ends.
func toldNow(told chan<- struct{}) func() time.Time {
	return func() time.Time {
		pcs := make([]uintptr, 8)
		frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs)])
		for {
			f, more := frames.Next()
			if strings.Contains(f.Function, "cli.oneAtATime") {
				select {
				case told <- struct{}{}:
				default:
				}
				break
			}
			if !more {
				break
			}
		}
		return time.Now()
	}
}

// severalRun is a run of motel at the top of a repository of boxes.
type severalRun struct {
	t      *testing.T
	top    string
	hosts  []string
	fleet  *fleet
	key    *heldKey
	told   chan struct{}
	scr    *shownScreen
	stderr *lockedBuffer
	cancel context.CancelFunc
	exit   chan int
}

// startOf is how a run is started: n boxes, b0.example.test and on,
// the one at link a link to a box directory outside the repository;
// the key's line; motel's arguments and environment; what the fleet
// does; the machine (nil: one that runs only git); a signer (nil: a
// heldKey, unless the machine runs ssh-keygen); the working directory
// under the top ("" the top); the screen.
type startOf struct {
	n, link int
	key     string
	args    []string
	env     map[string]string
	set     func(*fleet)
	m       *repoMachine
	signer  sshkey.Signer
	dir     string
	scr     *shownScreen
}

// startSeveral runs motel alone, on a terminal, as o says.
func startSeveral(t *testing.T, o startOf) *severalRun {
	t.Helper()
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	away := t.TempDir()
	var hosts []string
	for i := range o.n {
		h := fmt.Sprintf("b%d.example.test", i)
		hosts = append(hosts, h)
		dir := filepath.Join(top, h)
		if i == o.link {
			dir = filepath.Join(away, h)
			if err := os.Symlink(dir, filepath.Join(top, h)); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "Caddyfile"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "me.pub"), []byte(o.key+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pk, err := sshkey.ParsePublic(o.key)
	if err != nil {
		t.Fatal(err)
	}
	r := &severalRun{t: t, top: top, hosts: hosts, fleet: newFleet(pk.Fingerprint()), told: make(chan struct{}, 4*o.n+4), scr: o.scr, stderr: &lockedBuffer{}, exit: make(chan int, 1)}
	if o.set != nil {
		o.set(r.fleet)
	}
	if o.m == nil {
		o.m = &repoMachine{}
	}
	o.m.top = top
	env := map[string]string{"MOTEL_KEY": "~/me.pub", "MOTEL_BELL": "off"}
	for k, v := range o.env {
		env[k] = v
	}
	e := Env{Getenv: func(k string) string { return env[k] }, Stdout: &bytes.Buffer{}, Stderr: r.stderr, Terminal: true,
		Dir: filepath.Join(top, o.dir), Home: home, Now: toldNow(r.told), Sleep: func(context.Context, time.Duration) error { return nil },
		Transport: r.fleet, Run: o.m, Signer: o.signer, Version: "test", Screen: o.scr}
	if o.signer == nil && o.m.keygen == nil {
		r.key = &heldKey{entered: make(chan heldSig)}
		e.Signer = r.key
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	go func() {
		// Not nil: cobra would read the test binary's own arguments.
		code := Main(ctx, append([]string{}, o.args...), e)
		o.scr.ended(fmt.Sprintf("motel ended, exit %d, stderr %q", code, r.stderr.String()))
		r.exit <- code
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-r.exit:
		case <-time.After(10 * time.Second):
			t.Error("motel did not end 10 s after its context")
		}
	})
	return r
}

// signAll gives each box's signature in turn, as they come, and
// fails if two are asked at once.
func (r *severalRun) signAll() {
	r.t.Helper()
	for range r.hosts {
		select {
		case e := <-r.key.entered:
			e.end <- nil
		case <-time.After(10 * time.Second):
			r.t.Fatal("no signature asked for in 10 s")
		}
	}
	r.key.mu.Lock()
	defer r.key.mu.Unlock()
	if r.key.most != 1 {
		r.t.Errorf("%d signatures at once", r.key.most)
	}
}

// end ends the run as an interrupt does, and returns its exit.
func (r *severalRun) end() int {
	r.t.Helper()
	r.cancel()
	select {
	case code := <-r.exit:
		r.exit <- code
		return code
	case <-time.After(10 * time.Second):
		r.t.Fatal("motel did not end 10 s after its context")
	}
	return 0
}

// row is the row of boxes as model.BoxRow lays it at 80 columns, the box
// at front selected (all, for -1), every box with status st but those in
// each.
func row(front int, hosts []string, st model.BoxStatus, each map[int]model.BoxStatus) string {
	sts := make([]model.BoxStatus, len(hosts))
	for i := range sts {
		sts[i] = st
		if s, ok := each[i]; ok {
			sts[i] = s
		}
	}
	return strings.TrimRight(model.BoxRow(hosts, sts, front, 80, door.Width).Text(), " ")
}

var (
	asking = model.BoxStatus{Link: model.LinkAsking, Alerts: model.AlertsAsking, Look: model.BoxLook{Worst: model.MarkNone}}
	quiet  = model.BoxStatus{Link: model.LinkLive, Alerts: model.AlertsQuiet, Look: model.BoxLook{Look: model.LookKnown, Apps: 1, Worst: model.MarkNone}}
)

// TestStartOfSeveral (spec test 26; T1 and 5.3's start table): motel
// alone at the top of a repository of two, six and ten boxes, and of
// three whose second is a link to a box directory elsewhere (test 28's
// run), through Main, with a key that signs only on the test's word. The screen opens
// before any box is asked anything, on the list of boxes, each still
// asking there and on the row, and stderr empty. Every
// box signs, one at a time: while one signs every other waits its turn
// (oneAtATime), and none sends a request before its own token is
// signed; with a hardware key the title names the box being signed for.
// Once signed, each box is asked whoami first, with a token for itself,
// then its list and its watch, and the row shows each box's mark. No box
// is asked more until ↓ and enter select the first, whose apps tab then
// asks its app's status; the others are asked nothing more. Nothing is
// written to stderr, and an interrupt ends it, 130.
func TestStartOfSeveral(t *testing.T) {
	for _, c := range []struct {
		n, link  int
		hardware bool
	}{{2, -1, false}, {6, -1, false}, {10, -1, false}, {2, -1, true}, {6, -1, true}, {10, -1, true}, {3, 1, false}} {
		t.Run(fmt.Sprintf("%d boxes, hardware %v, link %d", c.n, c.hardware, c.link), func(t *testing.T) {
			keyLine := meLine
			if c.hardware {
				keyLine = skLine
			}
			r := startSeveral(t, startOf{n: c.n, link: c.link, key: keyLine, scr: newShown()})
			first := r.scr.first(t)
			if want := row(-1, r.hosts, asking, nil); first[1] != want {
				t.Errorf("the first frame's row:\n%q\nwant\n%q", first[1], want)
			}
			if !strings.HasSuffix(first[0], "asking…") {
				t.Errorf("the first frame's title: %q", first[0])
			}
			if crumb := fmt.Sprintf("%d boxes · %d asking · worst first", c.n, c.n); !strings.HasSuffix(first[3], crumb) {
				t.Errorf("the first frame's crumb is %q, want %q", first[3], crumb)
			}
			for i, h := range r.hosts {
				if !strings.HasPrefix(first[5+i], "…  "+h+" ") || !strings.Contains(first[5+i], " asking… ") {
					t.Errorf("the first frame's row %d is %q, want %s asking", i+1, first[5+i], h)
				}
			}
			for _, h := range r.hosts {
				if got := r.fleet.paths(h); len(got) != 0 {
					t.Errorf("%s was asked %q before any token was signed", h, got)
				}
			}
			guard := func() <-chan time.Time { return time.After(10 * time.Second) }
			tells, signed := 0, map[string]bool{}
			for round := range c.n {
				var holder heldSig
				have := false
				for !have || round == 0 && tells < c.n-1 {
					select {
					case e := <-r.key.entered:
						if have {
							t.Fatalf("%s signs while %s does", e.aud, holder.aud)
						}
						holder, have = e, true
					case <-r.told:
						tells++
					case <-guard():
						t.Fatalf("round %d: after 10 s, %d of %d boxes wait their turn (holder %q)", round, tells, c.n-1, holder.aud)
					}
				}
				if signed[holder.aud] || !slices.Contains(r.hosts, holder.aud) {
					t.Fatalf("a signature for %q, signed before: %v", holder.aud, signed[holder.aud])
				}
				if got := r.fleet.paths(holder.aud); len(got) != 0 {
					t.Errorf("%s was asked %q before its token was signed", holder.aud, got)
				}
				if c.hardware {
					short, _, _ := strings.Cut(holder.aud, ".")
					r.scr.wait(t, "naming "+short+" in the title", func(l []string) bool {
						return strings.HasSuffix(l[0], "TOUCH YOUR KEY to sign for "+short)
					})
				}
				signed[holder.aud] = true
				holder.end <- nil
			}
			r.fleet.waitAsked(t, r.hosts, "/_motel/whoami", "/_motel/apps", "/_motel/alerts")
			for _, h := range r.hosts {
				got := r.fleet.paths(h)
				if got[0] != "/_motel/whoami" {
					t.Errorf("%s was asked %q first", h, got[0])
				}
				r.fleet.mu.Lock()
				for _, aud := range r.fleet.auds[h] {
					if aud != h {
						t.Errorf("%s was sent a token for %q", h, aud)
					}
				}
				r.fleet.mu.Unlock()
			}
			want := row(-1, r.hosts, quiet, nil)
			r.scr.wait(t, "with every box answered", func(l []string) bool { return l[1] == want })
			r.key.mu.Lock()
			most := r.key.most
			r.key.mu.Unlock()
			if most != 1 {
				t.Errorf("%d signatures at once", most)
			}
			rows := func(hosts []string) {
				t.Helper()
				for _, h := range hosts {
					for _, p := range r.fleet.paths(h) {
						if p != "/_motel/whoami" && p != "/_motel/apps" && p != "/_motel/alerts" {
							t.Errorf("%s, not selected, was asked %s", h, p)
						}
					}
				}
			}
			rows(r.hosts)
			r.scr.InjectKey(tcell.KeyDown, 0, tcell.ModNone)
			r.scr.InjectKey(tcell.KeyEnter, 0, tcell.ModNone)
			r.scr.InjectKey(tcell.KeyRune, '2', tcell.ModNone)
			r.fleet.waitAsked(t, r.hosts[:1], "/blog")
			if code := r.end(); code != client.ExitInterrupted || r.stderr.String() != "" {
				t.Errorf("exit %d, stderr %q; want 130 and nothing", code, r.stderr.String())
			}
			rows(r.hosts[1:])
		})
	}
}

// TestStartOfSeveralFirstBox (spec test 26, 5.3's start table): a
// first box that refuses the key, or does not answer, holds nothing
// up. The screen opens at once, every box asking, and → selects that box.
// Once the boxes have
// signed, a refusing first box's stop screen is laid as its answer
// comes. One that does not answer is marked on the row, `?` and slow
// in the title at its first misses (a frame drawn, whenever the test
// looks), and `?` or, from its third miss, `✖` and stale, beside the
// others answered. Nothing is written to stderr.
func TestStartOfSeveralFirstBox(t *testing.T) {
	flat := func(l []string) string { return strings.Join(strings.Fields(strings.Join(l[2:], " ")), " ") }
	for _, c := range []struct {
		name string
		set  func(*fleet)
		// seen is a frame shown on the way; then the frame waited for.
		seen  func(hosts []string, l []string) bool
		final func(hosts []string, l []string) bool
	}{
		{"refuses", func(f *fleet) { f.refuse["b0.example.test"] = true }, nil,
			func(hosts []string, l []string) bool {
				return l[1] == row(0, hosts, quiet, map[int]model.BoxStatus{0: {StopUp: true, Link: model.LinkSignedOut, Alerts: model.AlertsAsking, Look: asking.Look}}) &&
					strings.HasSuffix(l[0], "SIGNED OUT: refused, or no motel box here · r asks again") &&
					strings.Contains(flat(l), "b0.example.test did not accept your key")
			}},
		{"does not answer", func(f *fleet) { f.silent["b0.example.test"] = true },
			func(hosts []string, l []string) bool {
				return strings.HasPrefix(l[1], "all  [b0.example.test] ? ") && strings.HasSuffix(l[0], "slow · never")
			},
			func(hosts []string, l []string) bool {
				unsure := row(0, hosts, quiet, map[int]model.BoxStatus{0: {Link: model.LinkUnheard, Alerts: model.AlertsAsking, Look: asking.Look}})
				broken := strings.Replace(unsure, "[b0.example.test] ?", "[b0.example.test] ✖", 1)
				return (l[1] == unsure && strings.HasSuffix(l[0], "slow · never") || l[1] == broken && strings.Contains(l[0], "STALE · never")) &&
					strings.Contains(flat(l), "no apps list: b0.example.test did not answer on 443 (connection refused)")
			}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := startSeveral(t, startOf{n: 3, link: -1, key: meLine, set: c.set, scr: newShown()})
			first := r.scr.first(t)
			if want := row(-1, r.hosts, asking, nil); first[1] != want {
				t.Errorf("the first frame's row:\n%q\nwant\n%q", first[1], want)
			}
			r.scr.InjectKey(tcell.KeyRight, 0, tcell.ModNone)
			r.signAll()
			r.scr.wait(t, "with the first box "+c.name+" beside the others answered", func(l []string) bool { return c.final(r.hosts, l) })
			if c.seen != nil && !r.scr.seen(func(l []string) bool { return c.seen(r.hosts, l) }) {
				t.Error("no frame had the first box `?` and slow in the title")
			}
			if code := r.end(); code != client.ExitInterrupted || r.stderr.String() != "" {
				t.Errorf("exit %d, stderr %q; want 130 and nothing", code, r.stderr.String())
			}
		})
	}
}

// TestStartSaysNothing (5.3's start table, stderr): in a run of
// several boxes ssh-keygen's own words at each box's signature (a
// hardware key's "Confirm user presence") are not written: the screen
// holds the terminal from the start, and its title says them instead.
func TestStartSaysNothing(t *testing.T) {
	m := &repoMachine{keygen: &standInKeygen{}}
	r := startSeveral(t, startOf{n: 3, link: -1, key: meLine, m: m, scr: newShown()})
	// Drawn after the first frame, as the screen sets tview's colours
	// once it starts.
	r.scr.wait(t, "with the row of boxes", func(l []string) bool { return strings.Contains(l[1], "←→ box") })
	want := row(-1, r.hosts, quiet, nil)
	r.scr.wait(t, "with every box answered", func(l []string) bool { return l[1] == want })
	if code := r.end(); code != client.ExitInterrupted || r.stderr.String() != "" {
		t.Errorf("exit %d, stderr %q; want 130 and nothing", code, r.stderr.String())
	}
}

// TestOneBoxRuns (spec test 24 through motel alone): --box, MOTEL_BOX,
// MOTEL_URL or a shell inside a box's directory, at the top of a
// repository of three boxes, and a repository of one box, each give a
// run of that box alone, as before E: its first reads made before the
// screen opens (its one app open), no row of boxes, and no other box
// asked.
func TestOneBoxRuns(t *testing.T) {
	for _, c := range []struct {
		name string
		o    startOf
		host string
	}{
		{"--box", startOf{n: 3, args: []string{"--box", "b1.example.test"}}, "b1.example.test"},
		{"MOTEL_BOX", startOf{n: 3, env: map[string]string{"MOTEL_BOX": "b1.example.test"}}, "b1.example.test"},
		{"MOTEL_URL", startOf{n: 3, env: map[string]string{"MOTEL_URL": "https://b1.example.test/blog"}}, "b1.example.test"},
		{"inside a box's directory", startOf{n: 3, dir: "b1.example.test"}, "b1.example.test"},
		{"a repository of one box", startOf{n: 1}, "b0.example.test"},
	} {
		t.Run(c.name, func(t *testing.T) {
			c.o.link, c.o.key, c.o.signer, c.o.scr = -1, meLine, &fixedSigner{}, newShown()
			r := startSeveral(t, c.o)
			l := r.scr.wait(t, "with blog open", func(l []string) bool { return strings.HasPrefix(l[2], "apps › blog") })
			if !strings.Contains(l[0], " · "+c.host+" │ alice@example.com") || strings.Contains(strings.Join(l, "\n"), "←→ box") {
				t.Errorf("a run of one box draws the row of boxes:\n%s", strings.Join(l, "\n"))
			}
			r.fleet.mu.Lock()
			for h := range r.fleet.asked {
				if h != c.host {
					t.Errorf("%s was asked, in a run of %s", h, c.host)
				}
			}
			r.fleet.mu.Unlock()
			r.end()
		})
	}
}

// TestScreenLongSeveralBoxes (spec test 32, motel --help's half; tui's
// TestReadmeSeveralBoxes holds the README's): the help says a run at
// the top of a repository of several boxes opens on a list of them, where
// the arrows pick one and enter selects it, below a row of them, which
// the arrows move along, and that a command there takes --box. With its
// two phrases that hold a figure or ? taken out (the rates, and "?
// lists the keys"), the whole help holds no digit and no rune of a row
// mark (✖ ▲ ? … · ‹ ›), as tui's noMarkNorWidth holds the README's: the
// screen's own help carries the marks and the widths. The two phrases
// are written here too, so a changed rate fails this test, by name.
func TestScreenLongSeveralBoxes(t *testing.T) {
	one := strings.Join(strings.Fields(screenLong), " ")
	for _, w := range []string{"At the top of a box repository of several boxes it shows them all: it opens on a list of them", "the up and down arrows pick a box and enter selects it", "A row of boxes", "the left and right arrows move along", "A command there takes --box."} {
		if !strings.Contains(one, w) {
			t.Errorf("motel --help does not say %q", w)
		}
	}
	rest := one
	for _, own := range []string{"well inside each box's limit of 2 requests a second and 60 at once: up to 30 at once to start, then at most 1.5 a second", "? lists the keys"} {
		if !strings.Contains(rest, own) {
			t.Errorf("motel --help does not say %q, one of its two phrases with a figure or ?", own)
		}
		rest = strings.Replace(rest, own, "", 1)
	}
	if m := regexp.MustCompile(`[✖▲?⟳…·‹›]|\d+`).FindString(rest); m != "" {
		t.Errorf("motel --help holds %q: a mark or a figure, which help carries", m)
	}
}

// TestFurtherBoxOwnToken (spec test 26, a further box's wiring), in
// runs of three boxes. Where the second box alone signs, its me tab
// says a token's end: its own, no other box having one. Where the
// first box's signature fails and the third box refuses the key, r on
// the third box's stop screen has that box sign afresh, and the second
// box reads on with the token it has, signing nothing.
func TestFurtherBoxOwnToken(t *testing.T) {
	start := func(t *testing.T, signs func(aud string) bool, set func(*fleet)) *severalRun {
		r := startSeveral(t, startOf{n: 3, link: -1, key: meLine, set: set, scr: newShown()})
		r.scr.first(t)
		for range r.hosts {
			select {
			case e := <-r.key.entered:
				if signs(e.aud) {
					e.end <- nil
				} else {
					e.end <- errors.New("the key did not sign")
				}
			case <-time.After(10 * time.Second):
				t.Fatal("no signature asked for in 10 s")
			}
		}
		r.scr.wait(t, "with b0 and b2 stopped and b1 answered", func(l []string) bool {
			return strings.Join(strings.Fields(l[1]), " ") == "[all] b0.example.test ✖ b1.example.test b2.example.test ✖ ←→ box"
		})
		return r
	}
	t.Run("its own token's end", func(t *testing.T) {
		r := start(t, func(aud string) bool { return aud == "b1.example.test" }, nil)
		r.scr.InjectKey(tcell.KeyRight, 0, tcell.ModNone)
		r.scr.InjectKey(tcell.KeyRight, 0, tcell.ModNone)
		r.scr.InjectKey(tcell.KeyRune, '6', tcell.ModNone)
		r.fleet.mu.Lock()
		exp := time.Unix(r.fleet.exps["b1.example.test"], 0).UTC()
		r.fleet.mu.Unlock()
		// The signer reads the clock just after the token's times are
		// made, so the end it says may be a second on.
		ends := []string{"good until " + exp.Format("15:04:05") + " UTC", "good until " + exp.Add(time.Second).Format("15:04:05") + " UTC"}
		r.scr.wait(t, "with b1's me tab saying its token's end, "+ends[0], func(l []string) bool {
			all := strings.Join(l, "\n")
			return strings.Contains(l[0], "b1.example.test │") && (strings.Contains(all, ends[0]) || strings.Contains(all, ends[1]))
		})
	})
	t.Run("r signs for its box alone", func(t *testing.T) {
		r := start(t, func(aud string) bool { return aud != "b0.example.test" }, func(f *fleet) { f.refuse["b2.example.test"] = true })
		r.scr.InjectKey(tcell.KeyLeft, 0, tcell.ModNone)
		r.scr.wait(t, "with b2's stop screen", func(l []string) bool {
			return strings.Contains(l[1], "[b2.example.test] ✖") && strings.Contains(l[0], "SIGNED OUT")
		})
		r.scr.InjectKey(tcell.KeyRune, 'r', tcell.ModNone)
		select {
		case e := <-r.key.entered:
			if e.aud != "b2.example.test" {
				t.Errorf("r on b2's stop screen had %s sign", e.aud)
			}
			e.end <- nil
		case <-time.After(10 * time.Second):
			t.Fatal("r on b2's stop screen: no signature asked for in 10 s")
		}
		asked := len(r.fleet.paths("b1.example.test"))
		r.scr.InjectKey(tcell.KeyLeft, 0, tcell.ModNone)
		r.scr.InjectKey(tcell.KeyRune, '1', tcell.ModNone)
		for guard := time.After(10 * time.Second); len(r.fleet.paths("b1.example.test")) == asked; {
			select {
			case e := <-r.key.entered:
				t.Fatalf("r on b2's stop screen had %s sign too", e.aud)
			case <-r.fleet.changed:
			case <-guard:
				t.Fatal("b1 was asked nothing in 10 s after its box tab was opened")
			}
		}
	})
}

// TestScreenLongSaysThePausesReads: motel --help's sentence on ten idle
// minutes against the reads an hour of such a pause makes, for a person
// with no grant, a viewer of the box and app grants, in a run of one box
// and of several: who they are always, the alerts where some are
// counted, and the apps list where the sentence's brackets name the
// grants or the run, and no other read. Past the pause's first minute no
// read is made twice within a minute (TestMeSaysThePausesReads).
func TestScreenLongSaysThePausesReads(t *testing.T) {
	help := strings.Join(strings.Fields(screenLong), " ")
	_, said, ok := strings.Cut(help, "After ten minutes with no key pressed it reads only the alerts it counts, soon each at most once a minute, who you are, and the apps list (")
	when, _, closed := strings.Cut(said, "). ")
	if !ok || !closed || when != "with app grants, or several boxes" {
		t.Fatalf("motel --help's sentence on a pause is another: %s", help)
	}
	for _, c := range []struct {
		name, roles string
		alerts      model.Kind
	}{
		{"no grant", "", 0},
		{"a viewer of the box", `{"role":"viewer","scope":"box"}`, model.KBoxAlerts},
		{"app grants", `{"role":"viewer","scope":"app:blog"},{"role":"viewer","scope":"app:shop"}`, model.KAlerts},
	} {
		for _, several := range []bool{false, true} {
			at := time.Date(2026, 12, 23, 14, 0, 0, 0, time.UTC)
			now := func() time.Time { return at }
			fb := demo.Boxes(now, 2)[0]
			fb.Fake.Body("whoami.json", `{"name":"lee@example.net","key":"`+demo.Key.Fingerprint+`","roles":[`+c.roles+`],"box":"`+fb.Host+`","version":"v0.8.2","protocol":1}`)
			fb.Fake.Body("apps.json", `{"apps":[{"name":"blog"},{"name":"shop"}]}`)
			s := &model.Session{Host: fb.Host, Key: demo.Key, Now: now, Engine: model.NewEngine(at)}
			if several {
				s.Engine.Sit(model.SeatSelected, at)
			}
			settled := at.Add(model.Idle + time.Minute)
			got, last := map[model.Kind]bool{}, map[model.Job]time.Time{}
			for end := settled.Add(time.Hour); at.Before(end); {
				j, ok, _ := s.Engine.Take(at)
				if !ok {
					at = at.Add(time.Second)
					continue
				}
				apply, err := s.Fetch(context.Background(), fb.Fake, j)
				if err != nil && at.After(settled) {
					t.Fatalf("%s, several boxes %v: %+v: %v", c.name, several, j, err)
				}
				apply()
				s.Engine.Done(j, at, err)
				if at.After(settled) {
					if was, ok := last[j]; ok && at.Sub(was) < 59*time.Second {
						t.Errorf("%s, several boxes %v: %+v is read again after %s", c.name, several, j, at.Sub(was))
					}
					got[j.Kind] = true
				}
				last[j] = at
			}
			want := map[model.Kind]bool{model.KWhoAmI: true}
			if c.roles != "" {
				want[c.alerts] = true
			}
			if several && strings.Contains(when, "several boxes") || c.alerts == model.KAlerts && strings.Contains(when, "app grants") {
				want[model.KApps] = true
			}
			if !maps.Equal(got, want) {
				t.Errorf("%s, several boxes %v: a pause reads the kinds %v, motel --help says %v (%s)", c.name, several, got, want, when)
			}
		}
	}
}
