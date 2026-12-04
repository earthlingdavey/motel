package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"html/template"
	"strconv"
	"strings"
)

// styleClass is each style word a screen's data may hold (the client's
// TestSiteScreens writes them) and the class site.css draws it with.
var styleClass = map[string]string{
	"red": "t-red", "yellow": "t-yellow", "green": "t-green",
	"bold": "t-bold", "dim": "t-dim", "rev": "t-rev",
}

// screenHTML draws a screen's data, rows of [text, style] runs, as the
// lines of a terminal: each row a line, each styled run a span.
func screenHTML(raw []byte) (template.HTML, error) {
	var rows [][][2]string
	if err := json.Unmarshal(raw, &rows); err != nil {
		return "", err
	}
	// The rows after the last that holds anything would only add height.
	for len(rows) > 0 && len(rows[len(rows)-1]) == 0 {
		rows = rows[:len(rows)-1]
	}
	if len(rows) == 0 {
		return "", errors.New("no rows, or none that holds anything")
	}
	var b strings.Builder
	for i, row := range rows {
		// Before every row, the first too: the HTML parser drops one
		// newline right after <pre>, where the page puts the screen,
		// and it must not take a blank first row with it.
		b.WriteByte('\n')
		for _, r := range row {
			text, style := r[0], r[1]
			var classes []string
			for _, w := range strings.Fields(style) {
				c, ok := styleClass[w]
				if !ok {
					return "", fmt.Errorf("row %d: style %q has no class", i+1, w)
				}
				classes = append(classes, c)
			}
			if len(classes) > 0 {
				b.WriteString(`<span class="` + strings.Join(classes, " ") + `">`)
			}
			cells(&b, text)
			if len(classes) > 0 {
				b.WriteString("</span>")
			}
		}
	}
	return template.HTML(b.String()), nil // #nosec G203 -- escaped text, fixed markup
}

// cells writes text for a monospace line that does not depend on the
// reader's fallback fonts. No web font here carries braille, so each
// cell of it (the TUI's plots) is drawn as dots in an SVG, two columns
// and four rows, as a terminal's cell grid places them; any other
// character outside ASCII sits in a box one cell wide, whatever the
// width of the font the browser finds it in.
func cells(b *strings.Builder, text string) {
	rs := []rune(text)
	for i := 0; i < len(rs); {
		switch r := rs[i]; {
		case braille(r):
			j := i
			for j < len(rs) && braille(rs[j]) {
				j++
			}
			dots(b, rs[i:j])
			i = j
		case r < 0x80:
			b.WriteString(html.EscapeString(string(r)))
			i++
		default:
			b.WriteString(`<span class="c">` + html.EscapeString(string(r)) + `</span>`)
			i++
		}
	}
}

func braille(r rune) bool { return r >= 0x2800 && r <= 0x28FF }

// brailleDots is each dot's bit in a braille character, by column and
// row (Unicode's numbering: 1-3 and 7 on the left, 4-6 and 8 on the
// right).
var brailleDots = [8]struct {
	bit      rune
	col, row int
}{
	{0x01, 0, 0}, {0x02, 0, 1}, {0x04, 0, 2}, {0x40, 0, 3},
	{0x08, 1, 0}, {0x10, 1, 1}, {0x20, 1, 2}, {0x80, 1, 3},
}

// dots draws braille cells, an SVG each. site.css makes each 1ch
// wide, as the boxes of other characters are, so a plot keeps to the
// columns of the text in whatever monospace font the browser draws it
// with. A cell is 6 units by 15, the 0.6 em advance of JetBrains Mono
// by the screens' line height of 1.5, so in that font the dots are
// round.
func dots(b *strings.Builder, run []rune) {
	for _, r := range run {
		b.WriteString(`<svg class="br" aria-hidden="true" viewBox="0 0 6 15" preserveAspectRatio="none">`)
		bits := r - 0x2800
		for _, d := range brailleDots {
			if bits&d.bit != 0 {
				cx := 1.5 + 3*float64(d.col)
				cy := 3.75 * (float64(d.row) + 0.5)
				b.WriteString(`<circle cx="` + strconv.FormatFloat(cx, 'g', -1, 64) +
					`" cy="` + strconv.FormatFloat(cy, 'g', -1, 64) + `" r="1"/>`)
			}
		}
		b.WriteString("</svg>")
	}
}
