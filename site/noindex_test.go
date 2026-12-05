package main

import "testing"

// TestNoIndex: with SITE_NOINDEX=1 every answer, whatever its path,
// method or status, tells crawlers not to index it; unset, none does.
func TestNoIndex(t *testing.T) {
	for _, tc := range []struct {
		v    string
		want bool
	}{{"", false}, {"1", true}} {
		got, err := noIndex(tc.v)
		if err != nil || got != tc.want {
			t.Errorf("noIndex(%q) = %v, %v; want %v", tc.v, got, err, tc.want)
		}
	}
	for _, v := range []string{"0", "true", "yes", " 1", "1 "} {
		if _, err := noIndex(v); err == nil {
			t.Errorf("noIndex(%q) was taken", v)
		}
	}

	s := built(t)
	var asset string
	for name := range s.assets {
		asset = s.prefix + name
		break
	}
	answers := []struct{ method, path string }{
		{"GET", "/"}, {"HEAD", "/"}, {"GET", "/health"}, {"GET", asset},
		{"GET", "/a/000000000000/site.css"}, {"GET", "/nothing"}, {"POST", "/"},
		{"GET", "/favicon.ico"}, {"HEAD", "/favicon.ico"}, {"GET", s.prefix + "favicon.svg"},
	}
	for _, noindex := range []bool{false, true} {
		s.noindex = noindex
		want := map[bool]string{true: "noindex"}[noindex]
		for _, a := range answers {
			res := get(t, s, a.method, a.path)
			if got := res.Header.Get("X-Robots-Tag"); got != want {
				t.Errorf("noindex %v: %s %s (%d): X-Robots-Tag %q, want %q",
					noindex, a.method, a.path, res.StatusCode, got, want)
			}
		}
	}
}

// TestAssembleReadsNoIndex: the binary takes SITE_NOINDEX from its
// environment, by that name, and refuses a value it does not know
// before it serves anything.
func TestAssembleReadsNoIndex(t *testing.T) {
	for v, want := range map[string]bool{"": false, "1": true} {
		t.Setenv("SITE_NOINDEX", v)
		s, err := assemble()
		if err != nil || s.noindex != want {
			t.Errorf("SITE_NOINDEX=%q: noindex %v, %v; want %v", v, s != nil && s.noindex, err, want)
		}
	}
	t.Setenv("SITE_NOINDEX", "0")
	if _, err := assemble(); err == nil {
		t.Error("SITE_NOINDEX=0 was taken")
	}
}
