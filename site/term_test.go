package main

import (
	"strings"
	"testing"
)

func TestScreenHTML(t *testing.T) {
	got, err := screenHTML([]byte(`[[["a<b & c","red bold"],[" ✖ ok",""]],[],[["x","rev"]],[]]`))
	if err != nil {
		t.Fatal(err)
	}
	want := `<span class="t-red t-bold">a&lt;b &amp; c</span> <span class="c">✖</span> ok` + "\n\n" + `<span class="t-rev">x</span>`
	if string(got) != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// TestBrailleDots: each dot of a braille cell lands where a terminal
// draws it, two columns by four rows, and a run is one SVG as wide as
// its cells.
func TestBrailleDots(t *testing.T) {
	var b strings.Builder
	// ⠁ is dot 1 (top left), ⢀ dot 8 (bottom right).
	cells(&b, "|⠁⢀|")
	want := `|<svg class="br" aria-hidden="true" width="1.2em" viewBox="0 0 12 15" preserveAspectRatio="none">` +
		`<circle cx="1.5" cy="1.875" r="1"/><circle cx="10.5" cy="13.125" r="1"/></svg>|`
	if b.String() != want {
		t.Errorf("got\n%s\nwant\n%s", b.String(), want)
	}
	b.Reset()
	cells(&b, "⣿")
	if n := strings.Count(b.String(), "<circle"); n != 8 {
		t.Errorf("⣿ has %d dots, want 8", n)
	}
}
