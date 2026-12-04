package main

import (
	"strings"
	"testing"
)

func TestScreenHTML(t *testing.T) {
	got, err := screenHTML([]byte(`[[],[["a<b & c","red bold"],[" ✖ ok",""]],[],[["x","rev"]],[]]`))
	if err != nil {
		t.Fatal(err)
	}
	// A blank first row stays: the newline before it is the one an
	// HTML parser drops after <pre>.
	want := "\n\n" + `<span class="t-red t-bold">a&lt;b &amp; c</span> <span class="c">✖</span> ok` +
		"\n\n" + `<span class="t-rev">x</span>`
	if string(got) != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// TestBrailleDots: each dot of a braille cell lands where a terminal
// draws it, two columns by four rows, in an SVG of its own.
func TestBrailleDots(t *testing.T) {
	var b strings.Builder
	// ⠁ is dot 1 (top left), ⢀ dot 8 (bottom right).
	cells(&b, "|⠁⢀|")
	svg := `<svg class="br" aria-hidden="true" viewBox="0 0 6 15" preserveAspectRatio="none">`
	want := `|` + svg + `<circle cx="1.5" cy="1.875" r="1"/></svg>` +
		svg + `<circle cx="4.5" cy="13.125" r="1"/></svg>|`
	if b.String() != want {
		t.Errorf("got\n%s\nwant\n%s", b.String(), want)
	}
	// Every dot alone, where Unicode numbers it: 1-3 and 7 down the
	// left column, 4-6 and 8 down the right.
	for bit, at := range map[rune]string{
		0x01: `cx="1.5" cy="1.875"`, 0x02: `cx="1.5" cy="5.625"`,
		0x04: `cx="1.5" cy="9.375"`, 0x40: `cx="1.5" cy="13.125"`,
		0x08: `cx="4.5" cy="1.875"`, 0x10: `cx="4.5" cy="5.625"`,
		0x20: `cx="4.5" cy="9.375"`, 0x80: `cx="4.5" cy="13.125"`,
	} {
		b.Reset()
		cells(&b, string(0x2800+bit))
		if !strings.Contains(b.String(), `<circle `+at+` r="1"/>`) {
			t.Errorf("U+%04X: got %s, want a dot at %s", 0x2800+bit, b.String(), at)
		}
	}
	b.Reset()
	cells(&b, "⣿")
	if n := strings.Count(b.String(), "<circle"); n != 8 {
		t.Errorf("⣿ has %d dots, want 8", n)
	}
}
