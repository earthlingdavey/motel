package main

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
)

// release is the motel release this build is of, stamped in by a
// release build (-ldflags "-X main.release=<tag>", site/README.md).
// Stamped, the page names it and pins every link into the repository
// to its tag; unstamped (a local run, the tests, a build of main), the
// links follow main and the page names no release.
var release string

// releaseTag is what a stamp must be: a plain release tag, no
// pre-release or build suffix.
var releaseTag = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`)

const repo = "https://github.com/smallhoursorg/motel"

//go:embed page.html site.css tabs.js nav.js favicon.svg favicon.ico fonts screens
var files embed.FS

// contentTypes are the types of the files served beside the page. A
// file of any other kind under the assets is a fault at start.
var contentTypes = map[string]string{
	".css":   "text/css; charset=utf-8",
	".js":    "text/javascript; charset=utf-8",
	".svg":   "image/svg+xml",
	".woff2": "font/woff2",
	".txt":   "text/plain; charset=utf-8",
}

// assetFiles are the files served beside the page: every file under
// fonts/ (the faces and their licences), and these.
var assetFiles = []string{"favicon.svg", "nav.js", "site.css", "tabs.js"}

type file struct {
	body  []byte
	ctype string
	etag  string
	cache string
}

// site is everything the binary serves, made once at start.
type site struct {
	page file
	// icon is /favicon.ico, for the clients that ask for it without
	// reading the page; the page links favicon.svg, an asset.
	icon file
	// prefix is where the assets are served, /a/<hash of them all>/:
	// a change to any of them changes every URL, so each can be cached
	// for good.
	prefix string
	assets map[string]file
	// screens are the screens the page drew, by name.
	screens []string
	// noindex asks crawlers not to index any answer (main.go's
	// noIndex): by a header, not robots.txt, since a crawler that
	// robots.txt keeps out never reads the header, and may still list
	// the URLs it was kept from.
	noindex bool
}

// build assembles the page from its template and the screens' data,
// as of rel ("" for none), and fails on anything it cannot use: a
// stamp that is not a release tag, a template that does not parse or
// run, a screen file that is missing or malformed, an asset of an
// unknown kind.
func build(fsys fs.FS, rel string) (*site, error) {
	ref := "main"
	if rel != "" {
		if !releaseTag.MatchString(rel) {
			return nil, fmt.Errorf("the release stamped in is %q, not a release tag (vN.N.N)", rel)
		}
		ref = rel
	}
	s := &site{assets: map[string]file{}}
	names := slices.Clone(assetFiles)
	err := fs.WalkDir(fsys, "fonts", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			names = append(names, p)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	slices.Sort(names)
	sum := sha256.New()
	for _, n := range names {
		ctype, ok := contentTypes[path.Ext(n)]
		if !ok {
			return nil, fmt.Errorf("%s: no content type for its kind", n)
		}
		b, err := fs.ReadFile(fsys, n)
		if err != nil {
			return nil, err
		}
		_, _ = fmt.Fprintf(sum, "%s\x00%d\x00", n, len(b))
		sum.Write(b)
		s.assets[n] = file{body: b, ctype: ctype, etag: etag(b),
			cache: "public, max-age=31536000, immutable"}
	}
	s.prefix = "/a/" + hex.EncodeToString(sum.Sum(nil))[:12] + "/"
	ico, err := fs.ReadFile(fsys, "favicon.ico")
	if err != nil {
		return nil, err
	}
	// Its URL cannot change with its bytes, so a changed icon reaches a
	// browser that cached the old one within a day.
	s.icon = file{body: ico, ctype: "image/vnd.microsoft.icon", etag: etag(ico),
		cache: "public, max-age=86400"}

	funcs := template.FuncMap{
		"doc":  func(p string) string { return repo + "/blob/" + ref + "/" + p },
		"tree": func(p string) string { return repo + "/tree/" + ref + "/" + p },
		"asset": func(n string) (string, error) {
			if _, ok := s.assets[n]; !ok {
				return "", fmt.Errorf("no asset %s", n)
			}
			return s.prefix + n, nil
		},
		"screen": func(n string) (template.HTML, error) {
			raw, err := fs.ReadFile(fsys, "screens/"+n+".json")
			if err != nil {
				return "", err
			}
			h, err := screenHTML(raw)
			if err != nil {
				return "", fmt.Errorf("screens/%s.json: %w", n, err)
			}
			s.screens = append(s.screens, n)
			return h, nil
		},
	}
	src, err := fs.ReadFile(fsys, "page.html")
	if err != nil {
		return nil, err
	}
	t, err := template.New("page.html").Funcs(funcs).Option("missingkey=error").
		Parse(string(src))
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := t.Execute(&out, struct{ Release string }{rel}); err != nil {
		return nil, err
	}
	if len(s.screens) == 0 {
		return nil, errors.New("page.html draws no screen")
	}
	s.page = file{body: out.Bytes(), ctype: "text/html; charset=utf-8", etag: etag(out.Bytes()),
		cache: "public, max-age=300"}
	return s, nil
}

func etag(b []byte) string {
	h := sha256.Sum256(b)
	return `"` + hex.EncodeToString(h[:16]) + `"`
}

// csp allows the page its own styles, script, fonts and icon and
// nothing else: no inline script or style, no request to another
// origin.
const csp = "default-src 'none'; style-src 'self'; script-src 'self'; font-src 'self'; " +
	"img-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

func (s *site) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", csp)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Strict-Transport-Security", "max-age=31536000")
	if s.noindex {
		h.Set("X-Robots-Tag", "noindex")
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		h.Set("Allow", "GET, HEAD")
		h.Set("Cache-Control", "no-store")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	p := r.URL.Path
	switch {
	case p == "/":
		serve(w, r, s.page)
	case p == "/favicon.ico":
		serve(w, r, s.icon)
	case p == "/health":
		h.Set("Cache-Control", "no-store")
		h.Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok\n"))
	case strings.HasPrefix(p, "/a/"):
		hash, name, _ := strings.Cut(strings.TrimPrefix(p, "/a/"), "/")
		f, ok := s.assets[name]
		if !ok || !assetHash.MatchString(hash) {
			notFound(w)
			return
		}
		// A page from another build, held in a cache across a deploy or
		// a rollback, names its files under that build's hash: it gets
		// this build's, cached no longer than the page.
		if "/a/"+hash+"/" != s.prefix {
			f.cache = s.page.cache
		}
		serve(w, r, f)
	default:
		notFound(w)
	}
}

var assetHash = regexp.MustCompile(`^[0-9a-f]{12}$`)

func serve(w http.ResponseWriter, r *http.Request, f file) {
	h := w.Header()
	h.Set("Content-Type", f.ctype)
	h.Set("ETag", f.etag)
	h.Set("Cache-Control", f.cache)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(f.body))
}

func notFound(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	http.Error(w, "not found", http.StatusNotFound)
}
