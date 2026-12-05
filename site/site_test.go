package main

import (
	"bytes"
	"context"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"
)

func built(t *testing.T) *site {
	t.Helper()
	s, err := build(files, "")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func get(t *testing.T, h http.Handler, method, target string, hdr ...string) *http.Response {
	t.Helper()
	r := httptest.NewRequest(method, target, nil)
	for i := 0; i+1 < len(hdr); i += 2 {
		r.Header.Set(hdr[i], hdr[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Result()
}

func TestPage(t *testing.T) {
	s := built(t)
	res := get(t, s, "GET", "/")
	if res.StatusCode != 200 {
		t.Fatalf("GET / = %d", res.StatusCode)
	}
	// Written out here, not taken from page.go: a change to what the
	// page allows is a change to this test.
	for k, want := range map[string]string{
		"Content-Type":  "text/html; charset=utf-8",
		"Cache-Control": "public, max-age=300",
		"Content-Security-Policy": "default-src 'none'; style-src 'self'; script-src 'self'; " +
			"font-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'",
		"X-Content-Type-Options":       "nosniff",
		"X-Frame-Options":              "DENY",
		"Referrer-Policy":              "strict-origin-when-cross-origin",
		"Cross-Origin-Opener-Policy":   "same-origin",
		"Cross-Origin-Resource-Policy": "same-origin",
		"Strict-Transport-Security":    "max-age=31536000",
	} {
		if got := res.Header.Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	tag := res.Header.Get("ETag")
	if tag == "" {
		t.Fatal("no ETag")
	}
	if res := get(t, s, "GET", "/", "If-None-Match", tag); res.StatusCode != http.StatusNotModified {
		t.Errorf("GET / with its ETag = %d, want 304", res.StatusCode)
	}
	res = get(t, s, "HEAD", "/")
	if b, _ := io.ReadAll(res.Body); res.StatusCode != 200 || len(b) != 0 {
		t.Errorf("HEAD / = %d with %d bytes", res.StatusCode, len(b))
	}
}

// TestPageAsksNoOtherOrigin: the page loads nothing from another
// origin and holds no inline script or style, which the CSP would block.
func TestPageAsksNoOtherOrigin(t *testing.T) {
	page := string(built(t).page.body)
	// An attribute may start a line of its own.
	if regexp.MustCompile(`\sstyle=`).MatchString(page) || strings.Contains(page, "<style") {
		t.Error("the page holds inline style")
	}
	// A path on this origin: "/" and not "//", which is another host.
	here := regexp.MustCompile(`\s(src|href)="/[^/]`)
	for _, m := range regexp.MustCompile(`<script[^>]*>`).FindAllString(page, -1) {
		if !here.MatchString(m) {
			t.Errorf("script not loaded from this origin: %s", m)
		}
	}
	for _, m := range regexp.MustCompile(`<link[^>]*>`).FindAllString(page, -1) {
		if !here.MatchString(m) {
			t.Errorf("link to another origin: %s", m)
		}
	}
	if regexp.MustCompile(`(?i)<(img|iframe|object|embed)\b`).MatchString(page) {
		t.Error("the page embeds something")
	}
	css := string(built(t).assets["site.css"].body)
	if strings.Contains(css, "http:") || strings.Contains(css, "https:") ||
		strings.Contains(css, "@import") {
		t.Error("site.css loads from another origin")
	}
}

func TestAssets(t *testing.T) {
	s := built(t)
	for name, f := range s.assets {
		res := get(t, s, "GET", s.prefix+name)
		if res.StatusCode != 200 {
			t.Errorf("%s = %d", name, res.StatusCode)
			continue
		}
		if got := res.Header.Get("Content-Type"); got != f.ctype {
			t.Errorf("%s: Content-Type %q", name, got)
		}
		if got := res.Header.Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
			t.Errorf("%s: Cache-Control %q", name, got)
		}
		if res.Header.Get("ETag") == "" {
			t.Errorf("%s: no ETag", name)
		}
	}
	for _, p := range []string{
		"/a/00000000000/site.css", "/a/00000000000G/site.css", "/a/000000000000/nope.css",
		s.prefix + "page.html", s.prefix + "screens/apps.json", s.prefix,
		"/site.css", "/favicon.ico", "/health/x",
	} {
		if res := get(t, s, "GET", p); res.StatusCode != 404 {
			t.Errorf("GET %s = %d, want 404", p, res.StatusCode)
		}
	}
	// A page cached from another build asks under that build's hash.
	other := "/a/000000000000/site.css"
	if strings.HasPrefix(other, s.prefix) {
		other = "/a/111111111111/site.css"
	}
	res := get(t, s, "GET", other)
	if res.StatusCode != 200 || res.Header.Get("Cache-Control") != "public, max-age=300" {
		t.Errorf("GET %s = %d, Cache-Control %q; want this build's file, cached as long as the page",
			other, res.StatusCode, res.Header.Get("Cache-Control"))
	}
	page := string(s.page.body)
	for _, n := range []string{"site.css", "tabs.js", "nav.js", "fonts/inter-OFL.txt"} {
		if !strings.Contains(page, `"`+s.prefix+n+`"`) {
			t.Errorf("the page does not link %s at %s", n, s.prefix+n)
		}
	}
	// Every face site.css names is served beside it.
	css := string(s.assets["site.css"].body)
	for _, m := range regexp.MustCompile(`url\(([^)]+)\)`).FindAllStringSubmatch(css, -1) {
		if _, ok := s.assets[path.Clean(m[1])]; !ok {
			t.Errorf("site.css names %s, which is not served", m[1])
		}
	}
}

// TestHeaderLinks: the header's links are in the page itself, none
// hidden there, and site.css hides them only on a nav of class "menu",
// which nav.js adds with its Menu button: without the script every link
// shows. The words are written out because site.css's header widths
// were measured with them.
func TestHeaderLinks(t *testing.T) {
	s := built(t)
	header := regexp.MustCompile(`(?s)<header class="top">.*?</header>`).FindString(string(s.page.body))
	at := regexp.MustCompile(`(?s)<div class="nav-links" id="nav-links">(.*?)</div>`).FindStringSubmatchIndex(header)
	if at == nil {
		t.Fatal(`the header has no <div class="nav-links" id="nav-links">, which nav.js folds`)
	}
	var words []string
	for _, m := range regexp.MustCompile(`<a href="[^"]+">([^<]+)</a>`).FindAllStringSubmatch(header[at[2]:at[3]], -1) {
		words = append(words, m[1])
	}
	want := []string{"Your app", "Data", "What’s included", "Client", "Security", "Questions",
		"Check in", "Docs", "GitHub"}
	if !slices.Equal(words, want) {
		t.Errorf("the header's links are %q, not %q: if that is meant, measure the widths in "+
			"site.css's header rules again (its comment says which) and change this list", words, want)
	}
	if strings.Contains(header, "hidden") || strings.Contains(header, "<button") {
		t.Error("the header hides something, or holds a button, before nav.js runs")
	}
	// Undeferred and after the links, it runs as soon as they are parsed.
	if strings.Index(header, `<script src="`+s.prefix+`nav.js"></script>`) < at[1] {
		t.Error("the header does not load nav.js, undeferred, after the links")
	}
	css := regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(string(s.assets["site.css"].body), "")
	hiding := regexp.MustCompile(`display:\s*none|visibility:\s*(hidden|collapse)`)
	menu := regexp.MustCompile(`\.nav\.menu([^\w-]|$)`)
	for _, m := range regexp.MustCompile(`([^{}]+)\{([^{}]*)\}`).FindAllStringSubmatch(css, -1) {
		if !hiding.MatchString(m[2]) {
			continue
		}
		for _, sel := range strings.Split(m[1], ",") {
			if strings.Contains(sel, "nav-links") && !menu.MatchString(sel) {
				t.Errorf("site.css hides %s on a nav that is not of class menu", strings.TrimSpace(sel))
			}
		}
	}
	js := string(s.assets["nav.js"].body)
	for _, w := range []string{`getElementById("nav-links")`, `classList.add("menu")`} {
		if !strings.Contains(js, w) {
			t.Errorf("nav.js does not hold %s", w)
		}
	}
}

func TestHealthAndMethods(t *testing.T) {
	s := built(t)
	res := get(t, s, "GET", "/health")
	if res.StatusCode != 200 || res.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("GET /health = %d, Cache-Control %q", res.StatusCode, res.Header.Get("Cache-Control"))
	}
	for _, m := range []string{"POST", "PUT", "DELETE", "OPTIONS"} {
		res := get(t, s, m, "/")
		if res.StatusCode != http.StatusMethodNotAllowed || res.Header.Get("Allow") != "GET, HEAD" {
			t.Errorf("%s / = %d, Allow %q", m, res.StatusCode, res.Header.Get("Allow"))
		}
	}
}

// TestScreensAllDrawn: every screen the client writes for the site is
// on the page, and the page draws no other.
func TestScreensAllDrawn(t *testing.T) {
	s := built(t)
	entries, err := fs.ReadDir(files, "screens")
	if err != nil {
		t.Fatal(err)
	}
	var have []string
	for _, e := range entries {
		have = append(have, strings.TrimSuffix(e.Name(), ".json"))
	}
	drawn := slices.Clone(s.screens)
	slices.Sort(drawn)
	if !slices.Equal(have, drawn) {
		t.Errorf("screens/ holds %v, the page draws %v", have, drawn)
	}
}

// TestBuildRefuses: a fault in the template or the data stops the
// binary before it serves anything.
// copied is the site's files, to change in a test.
func copied(t *testing.T) fstest.MapFS {
	t.Helper()
	m := fstest.MapFS{}
	err := fs.WalkDir(files, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(files, p)
		m[p] = &fstest.MapFile{Data: b}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// TestAssetPrefixFollowsBytes: a change to an asset's bytes, its
// name and length kept, moves every asset's URL, which is what lets
// each be cached for good.
func TestAssetPrefixFollowsBytes(t *testing.T) {
	m := copied(t)
	a, err := build(m, "")
	if err != nil {
		t.Fatal(err)
	}
	css := bytes.Clone(m["site.css"].Data)
	css[len(css)-2] ^= 1
	m["site.css"] = &fstest.MapFile{Data: css}
	b, err := build(m, "")
	if err != nil {
		t.Fatal(err)
	}
	if a.prefix == b.prefix {
		t.Errorf("site.css changed and the prefix stayed %s", a.prefix)
	}
}

// TestAssembleTakesTheStamp: the binary builds the page of the release
// stamped in, and refuses a stamp that is no release tag.
func TestAssembleTakesTheStamp(t *testing.T) {
	defer func(r string) { release = r }(release)
	release = "v1.2.3"
	s, err := assemble()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(s.page.body), ">v1.2.3 · Debian 13") {
		t.Error("the page assembled with the stamp v1.2.3 does not name it")
	}
	release = "v1.2"
	if _, err := assemble(); err == nil {
		t.Error("the stamp v1.2 was taken")
	}
}

func TestBuildRefuses(t *testing.T) {
	base := copied(t)
	data := func(s string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(s)} }
	if _, err := build(base, ""); err != nil {
		t.Fatalf("the copy does not build: %v", err)
	}
	page := string(base["page.html"].Data)
	for name, change := range map[string]func(fstest.MapFS){
		"a screen that is not JSON":    func(m fstest.MapFS) { m["screens/apps.json"] = data(`[[["x",`) },
		"a screen with no rows":        func(m fstest.MapFS) { m["screens/apps.json"] = data(`[]`) },
		"a screen of empty rows":       func(m fstest.MapFS) { m["screens/apps.json"] = data(`[[],[]]`) },
		"a style the site lacks":       func(m fstest.MapFS) { m["screens/apps.json"] = data(`[[["x","blink"]]]`) },
		"a screen file missing":        func(m fstest.MapFS) { delete(m, "screens/logs.json") },
		"a template that cannot parse": func(m fstest.MapFS) { m["page.html"] = data(page + "{{if}}") },
		"an asset it does not have":    func(m fstest.MapFS) { m["page.html"] = data(page + `{{asset "nope.css"}}`) },
		"a font of an unknown kind":    func(m fstest.MapFS) { m["fonts/x.ttf"] = data("x") },
		"no page":                      func(m fstest.MapFS) { delete(m, "page.html") },
	} {
		t.Run(name, func(t *testing.T) {
			m := fstest.MapFS{}
			for k, v := range base {
				m[k] = v
			}
			change(m)
			if _, err := build(m, ""); err == nil {
				t.Error("it built")
			}
		})
	}
}

// TestServesOnSocketAndStops: on $SOCKET it serves, and when told to
// stop it lets a request in flight finish before it returns.
func TestServesOnSocketAndStops(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "app.sock")
	ln, err := listen(sock)
	if err != nil {
		t.Fatal(err)
	}
	s := built(t)
	started := make(chan struct{})
	var once sync.Once
	var answered atomic.Bool
	slow := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			once.Do(func() { close(started) })
			time.Sleep(300 * time.Millisecond)
			defer answered.Store(true)
		}
		s.ServeHTTP(w, r)
	})
	ctx, cancel := context.WithCancel(context.Background())
	type ended struct {
		err error
		// answered is whether /slow had its answer when run returned:
		// in the binary, run's return ends the process.
		answered bool
	}
	done := make(chan ended, 1)
	go func() {
		err := run(ctx, ln, slow)
		done <- ended{err, answered.Load()}
	}()
	dial := func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", sock)
	}
	c := &http.Client{Transport: &http.Transport{DialContext: dial}}
	res, err := c.Get("http://site/health")
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("health = %d", res.StatusCode)
	}
	type answer struct {
		code int
		err  error
	}
	got := make(chan answer, 1)
	go func() {
		res, err := c.Get("http://site/slow")
		if err != nil {
			got <- answer{err: err}
			return
		}
		_ = res.Body.Close()
		got <- answer{code: res.StatusCode}
	}()
	select {
	case <-started:
	case a := <-got:
		t.Fatalf("/slow never reached the handler: %d, %v", a.code, a.err)
	case <-time.After(grace):
		t.Fatal("/slow never reached the handler")
	}
	cancel()
	if a := <-got; a.err != nil || a.code != 404 {
		t.Errorf("the request in flight got %d, %v; want its answer (404)", a.code, a.err)
	}
	// The transport may hold a connection it dialed and never sent on;
	// the server waits 5 s before it counts such a one idle.
	c.CloseIdleConnections()
	select {
	case e := <-done:
		if e.err != nil {
			t.Errorf("run = %v", e.err)
		}
		if !e.answered {
			t.Error("run returned before the request in flight was answered")
		}
	case <-time.After(grace):
		t.Fatal("run did not return")
	}
}
