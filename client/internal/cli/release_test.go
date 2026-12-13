package cli

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/smallhoursorg/motel/client/internal/render"
	"github.com/smallhoursorg/motel/client/internal/termtext"
	"github.com/smallhoursorg/motel/liveswap/wire"
)

// latestPath is the releases/latest page's path, as on github.com.
const latestPath = "/smallhoursorg/motel/releases/latest"

// fakeGitHub stands in for github.com: no test asks the real one. It
// answers with answer, and keeps each request's method, target and
// headers.
type fakeGitHub struct {
	srv    *httptest.Server
	answer http.HandlerFunc
	mu     sync.Mutex
	asked  []*http.Request
}

func newFakeGitHub(t *testing.T, answer http.HandlerFunc) *fakeGitHub {
	t.Helper()
	g := &fakeGitHub{answer: answer}
	g.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.mu.Lock()
		g.asked = append(g.asked, r.Clone(context.Background()))
		g.mu.Unlock()
		g.answer(w, r)
	}))
	t.Cleanup(g.srv.Close)
	return g
}

func (g *fakeGitHub) latest() string { return g.srv.URL + latestPath }

func (g *fakeGitHub) requests() []*http.Request {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]*http.Request(nil), g.asked...)
}

// redirect answers as github.com does: 302 to the page of the release
// tagged tag, on the same host.
func redirect(tag string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "/smallhoursorg/motel/releases/tag/"+tag)
		w.WriteHeader(http.StatusFound)
	}
}

// runReleases runs the client as runKey does, as release mine, asking
// latest for the latest release.
func runReleases(t *testing.T, fb *fakeBox, latest, mine string, env map[string]string, args ...string) result {
	t.Helper()
	return runReleasesAt(t, fb, latest, mine, env, func() time.Time { return whoamiNow }, &fixedSigner{}, nil, args...)
}

// runReleasesAt is runReleases on the clock now, signing with s, and
// writing stdout to also too when it is not nil.
func runReleasesAt(t *testing.T, fb *fakeBox, latest, mine string, env map[string]string, now func() time.Time, s *fixedSigner, also io.Writer, args ...string) result {
	t.Helper()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "me.pub"), []byte(meLine+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	all := map[string]string{"MOTEL_KEY": "~/me.pub", "MOTEL_URL": fb.srv.URL + "/blog"}
	for k, v := range env {
		all[k] = v
	}
	var out, errOut bytes.Buffer
	var stdout io.Writer = &out
	if also != nil {
		stdout = io.MultiWriter(&out, also)
	}
	code := Main(context.Background(), args, Env{
		Getenv: func(k string) string { return all[k] }, Stdout: stdout, Stderr: &errOut, Dir: t.TempDir(), Home: home,
		Now: now, Sleep: func(context.Context, time.Duration) error { return nil },
		Transport: fb.srv.Client().Transport, Run: noPrograms{}, Signer: s, Version: mine, Releases: latest,
	})
	return result{code, out.String(), errOut.String()}
}

// version names the latest release beside the client's, as a fact:
// newer, the same, or older than the client's; a dev build's version
// is said as it is. The request is a bare GET of the releases/latest
// page: nothing of the box or the client's release in it.
func TestVersionNamesTheLatestRelease(t *testing.T) {
	fb := newFakeBox(t)
	g := newFakeGitHub(t, redirect("v0.8.3"))
	for _, c := range []struct{ mine, want string }{
		{"v0.8.2", "latest release v0.8.3 (github.com): this client runs v0.8.2\n"},
		{"v0.8.3", "latest release v0.8.3 (github.com): this client runs it\n"},
		{"0.8.3", "latest release v0.8.3 (github.com): this client runs it\n"},
		{"v0.9.0", "latest release v0.8.3 (github.com): this client runs v0.9.0\n"},
		{"(devel)", "latest release v0.8.3 (github.com): this client runs (devel)\n"},
		{"v0.0.0-dev", "latest release v0.8.3 (github.com): this client runs v0.0.0-dev\n"},
	} {
		r := runReleases(t, fb, g.latest(), c.mine, nil, "version")
		head := "motel " + c.mine + "\nprotocol 1 (person token m1)\n"
		if r.code != 0 || r.stderr != "" || r.stdout != head+c.want {
			t.Errorf("%s: exit %d, stdout %q, stderr %q; want %q", c.mine, r.code, r.stdout, r.stderr, head+c.want)
		}
	}
	reqs := g.requests()
	if len(reqs) != 6 {
		t.Fatalf("%d requests, want one a run", len(reqs))
	}
	for _, q := range reqs {
		if q.Method != http.MethodGet || q.URL.RequestURI() != latestPath {
			t.Errorf("asked %s %s, want GET %s", q.Method, q.URL.RequestURI(), latestPath)
		}
		for k, v := range q.Header {
			if k != "User-Agent" && k != "Accept-Encoding" || strings.Contains(strings.Join(v, " "), "0.") || strings.Contains(strings.Join(v, " "), "devel") {
				t.Errorf("the request carries %s: %q", k, v)
			}
		}
	}
	if len(fb.auth) != 0 {
		t.Errorf("version asked the box: %d requests", len(fb.auth))
	}
}

// An answer that is not a redirect to a release's page on the same
// host, or names a tag outside the release grammar, is said in the
// client's own words, with nothing of the answer in them; no answer
// within 2 s, and no connection, likewise. Each exits 0.
func TestVersionWhenGitHubDoesNotSay(t *testing.T) {
	fb := newFakeBox(t)
	for _, c := range []struct {
		name   string
		answer http.HandlerFunc
		want   string
	}{
		{"an escape in the tag", redirect("v0.8.3%1b%5b2J%1b%5dtitle%07"), "the tag it named is not a release"},
		{"hostile text in the tag", redirect(url.PathEscape("v0.8.3" + hostile[0] + hostile[5])), "the tag it named is not a release"},
		{"a tag of no release", redirect("latest-and-greatest"), "the tag it named is not a release"},
		{"a page under the tag", redirect("v0.8.3/assets"), "the tag it named is not a release"},
		{"another host", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Location", "https://evil.example/smallhoursorg/motel/releases/tag/v9.9.9")
			w.WriteHeader(http.StatusFound)
		}, "it pointed somewhere other than a release's page"},
		{"no release yet", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/smallhoursorg/motel/releases", http.StatusFound)
		}, "it pointed somewhere other than a release's page"},
		{"a query", redirect("v0.8.3?x=1"), "it pointed somewhere other than a release's page"},
		{"no redirect", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("v9.9.9 " + hostile[0]))
		}, "it answered 200, not a redirect to a release"},
	} {
		g := newFakeGitHub(t, c.answer)
		r := runReleases(t, fb, g.latest(), "v0.8.2", nil, "version")
		want := "could not ask github.com for the latest release: " + c.want + "; this client runs v0.8.2\n"
		if r.code != 0 || r.stderr != "" || !strings.HasSuffix(r.stdout, "\n"+want) || strings.Contains(r.stdout, "9.9.9") || unsafeOutput.MatchString(r.stdout) {
			t.Errorf("%s: exit %d, stdout %q, stderr %q; want it to end %q", c.name, r.code, r.stdout, r.stderr, want)
		}
	}

	gone := newFakeGitHub(t, redirect("v0.8.3"))
	gone.srv.Close()
	long := "v0.8.2-" + strings.Repeat("x", 300)
	if r := runReleases(t, fb, gone.latest(), long, nil, "version"); !strings.HasSuffix(r.stdout, "…[cut]\n") || len([]rune(r.stdout[strings.LastIndex(r.stdout[:len(r.stdout)-1], "\n")+1:])) != render.LineMax+len([]rune("…[cut]\n")) {
		t.Errorf("a long release: the line is not cut at %d: %q", render.LineMax, r.stdout)
	}
	r := runReleases(t, fb, gone.latest(), "v0.8.2", nil, "version")
	if want := "could not ask github.com for the latest release: no answer: no network, or the connection failed; this client runs v0.8.2\n"; r.code != 0 || !strings.HasSuffix(r.stdout, "\n"+want) {
		t.Errorf("no network: exit %d, stdout %q, stderr %q", r.code, r.stdout, r.stderr)
	}
}

// MOTEL_RELEASE_CHECK off, or a word for it, asks nothing, and so does
// --json, of version or of box health: their output is as it was.
func TestReleaseCheckOffAndJSON(t *testing.T) {
	fb := newFakeBox(t)
	h := hostileHealth()
	fb.health = &h
	g := newFakeGitHub(t, redirect("v0.8.3"))
	for _, v := range []string{"off", "OFF", " no ", "false", "0"} {
		r := runReleases(t, fb, g.latest(), "v0.8.2", map[string]string{"MOTEL_RELEASE_CHECK": v}, "version")
		if r.code != 0 || r.stdout != "motel v0.8.2\nprotocol 1 (person token m1)\n" {
			t.Errorf("MOTEL_RELEASE_CHECK=%q: exit %d, stdout %q", v, r.code, r.stdout)
		}
		r = runReleases(t, fb, g.latest(), "v0.8.2", map[string]string{"MOTEL_RELEASE_CHECK": v}, "box", "health")
		if r.code != 0 || strings.Contains(r.stdout, "latest release") {
			t.Errorf("MOTEL_RELEASE_CHECK=%q, box health: exit %d, stdout %q", v, r.code, r.stdout)
		}
	}
	if r := runReleases(t, fb, g.latest(), "v0.8.2", nil, "version", "--json"); r.code != 0 || r.stdout != `{"version":"v0.8.2","protocols":[1],"token_forms":["m1"]}`+"\n" {
		t.Errorf("version --json: exit %d, stdout %q", r.code, r.stdout)
	}
	fb.auth = nil
	if r := runReleases(t, fb, g.latest(), "v0.8.2", nil, "box", "health", "--json"); r.code != 0 || r.stdout != string(withNewline(termtext.JSON(fb.bodies["/_motel/health"]))) || len(fb.auth) != 1 {
		t.Errorf("box health --json: exit %d, %d asked of the box, stdout %q", r.code, len(fb.auth), r.stdout)
	}
	// A request started and left would reach the fake within this.
	time.Sleep(300 * time.Millisecond)
	if n := len(g.requests()); n != 0 {
		t.Errorf("%d requests for the latest release, want none", n)
	}
	if r := runReleases(t, fb, g.latest(), "v0.8.2", map[string]string{"MOTEL_RELEASE_CHECK": "on"}, "version"); !strings.Contains(r.stdout, "latest release v0.8.3") {
		t.Errorf("MOTEL_RELEASE_CHECK=on: stdout %q", r.stdout)
	}
}

// box health names the latest release after the rows and the box's
// claim, unindented, beside the box's release (whoami's) and the
// client's: behind, ahead, all the same, and where whoami answers about
// another key, that it did.
func TestBoxHealthNamesTheLatestRelease(t *testing.T) {
	fb := newFakeBox(t)
	h := hostileHealth()
	fb.health = &h
	g := newFakeGitHub(t, redirect("v0.8.3"))
	for _, c := range []struct{ box, mine, key, want string }{
		{"v0.7.0", "v0.8.2", "", "latest release v0.8.3 (github.com): this box runs v0.7.0, this client v0.8.2"},
		{"v0.9.0", "v0.8.3", "", "latest release v0.8.3 (github.com): this box runs v0.9.0, this client v0.8.3"},
		{"v0.8.3", "v0.8.3", "", "latest release v0.8.3 (github.com): this box and this client run it"},
		{"v0.8.3", "(devel)", "", "latest release v0.8.3 (github.com): this box runs v0.8.3, this client (devel)"},
		{"", "v0.8.3", "", "latest release v0.8.3 (github.com): this box names no release, this client v0.8.3"},
		{"v0.8.3", "v0.8.3", "SHA256:another", "latest release v0.8.3 (github.com): whoami answered about another key or box, this client v0.8.3"},
	} {
		me := hostileWhoAmI()
		me.Version = c.box
		if c.key != "" {
			me.Key = c.key
		}
		fb.whoami = me
		r := runReleases(t, fb, g.latest(), c.mine, nil, "box", "health")
		if r.code != 0 || r.stderr != "" {
			t.Fatalf("%v: exit %d, stderr %q", c, r.code, r.stderr)
		}
		if !strings.HasSuffix(r.stdout, "\n"+render.HealthClaim+"\n"+c.want+"\n") {
			t.Errorf("%v: the line is not after the box's claim:\n%s", c, r.stdout)
		}
	}

	fb.whoami = hostileWhoAmI()
	fb.forbidHealth = true
	if r := runReleases(t, fb, g.latest(), "v0.8.2", nil, "box", "health"); r.code != 5 || r.stdout != "" {
		t.Errorf("refused: exit %d, stdout %q", r.code, r.stdout)
	}
}

// whoami beside box health goes with the health read's token and never
// a new one: past the time that token would be sent again, the box's
// release is not asked, and the key is asked for no second signature
// (a hardware key's touch, a passphrase).
func TestBoxHealthSignsOnce(t *testing.T) {
	fb := newFakeBox(t)
	h := hostileHealth()
	fb.health = &h
	g := newFakeGitHub(t, redirect("v0.8.3"))
	calls := 0
	late := func() time.Time {
		calls++
		if calls == 1 {
			return whoamiNow
		}
		return whoamiNow.Add(4 * time.Minute)
	}
	s := &fixedSigner{}
	fb.auth = nil
	r := runReleasesAt(t, fb, g.latest(), "v0.8.3", nil, late, s, nil, "box", "health")
	if want := "\nlatest release v0.8.3 (github.com): this box's release could not be read, this client v0.8.3\n"; r.code != 0 || !strings.HasSuffix(r.stdout, want) || s.calls != 1 || len(fb.auth) != 1 {
		t.Errorf("exit %d, %d signed, %d asked of the box, stdout:\n%s", r.code, s.calls, len(fb.auth), r.stdout)
	}
	s = &fixedSigner{}
	r = runReleasesAt(t, fb, g.latest(), "v0.8.3", nil, func() time.Time { return whoamiNow }, s, nil, "box", "health")
	if r.code != 0 || !strings.Contains(r.stdout, "this box runs v0.7.0") || s.calls != 1 {
		t.Errorf("on time: exit %d, %d signed, stdout:\n%s", r.code, s.calls, r.stdout)
	}
}

// A GitHub that never answers leaves the box's read as it is: the rows
// printed, exit 0, and no answer said after 2 s.
func TestBoxHealthBesideASlowGitHub(t *testing.T) {
	fb := newFakeBox(t)
	h := hostileHealth()
	fb.health = &h
	g := newFakeGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(10 * time.Second):
		}
	})
	start := time.Now()
	r := runReleases(t, fb, g.latest(), "v0.8.2", nil, "box", "health")
	took := time.Since(start)
	want := "\n" + render.HealthClaim + "\ncould not ask github.com for the latest release: no answer within 2 s; this box runs v0.7.0, this client v0.8.2\n"
	if r.code != 0 || r.stderr != "" || !strings.Contains(r.stdout, "\nmoteld release ") || !strings.HasSuffix(r.stdout, want) {
		t.Errorf("exit %d, stderr %q, stdout:\n%s", r.code, r.stderr, r.stdout)
	}
	if took > 5*time.Second {
		t.Errorf("box health took %s beside a GitHub that does not answer", took)
	}
}

// claimSeen closes seen once the box's claim has been written.
type claimSeen struct {
	seen chan struct{}
	once sync.Once
}

func (c *claimSeen) Write(b []byte) (int, error) {
	if strings.Contains(string(b), render.HealthClaim) {
		c.once.Do(func() { close(c.seen) })
	}
	return len(b), nil
}

// box health prints the rows as soon as the box answers, not when
// GitHub does: a GitHub that answers only once the box's claim is
// printed is answered in time.
func TestBoxHealthRowsBeforeGitHub(t *testing.T) {
	fb := newFakeBox(t)
	h := hostileHealth()
	fb.health = &h
	claim := &claimSeen{seen: make(chan struct{})}
	g := newFakeGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-claim.seen:
			redirect("v0.8.3")(w, r)
		case <-r.Context().Done():
		}
	})
	r := runReleasesAt(t, fb, g.latest(), "v0.8.2", nil, func() time.Time { return whoamiNow }, &fixedSigner{}, claim, "box", "health")
	if want := "\nlatest release v0.8.3 (github.com): this box runs v0.7.0, this client v0.8.2\n"; r.code != 0 || !strings.HasSuffix(r.stdout, want) {
		t.Errorf("exit %d, stdout:\n%s", r.code, r.stdout)
	}
}

// The release line is held to the box's grammar: a whoami whose
// version is not a release is not taken, and the line says so.
func TestBoxHealthReleaseFromAHostileWhoami(t *testing.T) {
	fb := newFakeBox(t)
	h := wire.Health{At: whoamiNow, Rows: []wire.HealthRow{{ID: wire.HealthMoteldRelease, State: wire.HealthOK, Says: "running 0.8.1"}}}
	fb.health = &h
	me := hostileWhoAmI()
	me.Version = "v0.8.1" + hostile[1]
	fb.whoami = me
	g := newFakeGitHub(t, redirect("v0.8.3"))
	r := runReleases(t, fb, g.latest(), "v0.8.2", nil, "box", "health")
	if want := "\nlatest release v0.8.3 (github.com): this box's release could not be read, this client v0.8.2\n"; r.code != 0 || !strings.HasSuffix(r.stdout, want) || unsafeOutput.MatchString(r.stdout) {
		t.Errorf("exit %d, stdout:\n%s", r.code, r.stdout)
	}
}
