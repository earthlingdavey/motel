package client

import (
	"context"
	"testing"
)

// SameRelease: equal releases but for a leading v; a version outside
// the release grammar, a dev build's among them, is never the same.
func TestSameRelease(t *testing.T) {
	for _, c := range []struct {
		a, b string
		same bool
	}{
		{"v0.8.3", "v0.8.3", true}, {"0.8.3", "v0.8.3", true}, {"v0.8.3", "v0.8.2", false},
		{"v0.8.3-rc1", "v0.8.3", false}, {"(devel)", "(devel)", false}, {"", "", false},
		{"v0.8.3\x1b[2J", "v0.8.3\x1b[2J", false},
	} {
		if got := SameRelease(c.a, c.b); got != c.same {
			t.Errorf("SameRelease(%q, %q) = %v, want %v", c.a, c.b, got, c.same)
		}
	}
}

// Latest asks only an https releases/latest page: any other address
// is refused before anything is sent.
func TestLatestAsksOnlyAReleasesPage(t *testing.T) {
	for _, u := range []string{"http://127.0.0.1:1/smallhoursorg/motel/releases/latest", "https://127.0.0.1:1/smallhoursorg/motel/releases", "::"} {
		if _, err := Latest(context.Background(), nil, u); err == nil || err.Error() != "motel's own address for it is not a releases page" {
			t.Errorf("%q: %v", u, err)
		}
	}
}
