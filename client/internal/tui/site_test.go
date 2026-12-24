package tui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/uniseg"

	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// siteScreens is where the website keeps the screens it shows
// (site/README.md): the site cannot import this package, so it reads
// them as data, and this test is what keeps that data true.
var siteScreens = filepath.Join("..", "..", "..", "site", "screens")

// TestSiteScreens draws the six screens the website shows, as the
// hidden --demo draws them (sample data, in colour) at the tests'
// clock and 80x25 (a row more than 80x24, for the tab row), and
// compares each, styles and all, with the file the site renders it
// from; -update rewrites the files. A change to
// what the TUI draws on these screens fails here until the site's copy
// is written again.
func TestSiteScreens(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		keys []any
	}{
		{"apps", nil},
		{"app", []any{":", "status blog", tcell.KeyEnter}},
		{"failed", []any{":", "deploys blog e9a0b3f2c118", tcell.KeyEnter}},
		{"logs", []any{":", "status blog", tcell.KeyEnter, "l"}},
		{"metrics", []any{":", "metrics blog 24h", tcell.KeyEnter}},
		{"alerts", []any{":", "alerts", tcell.KeyEnter}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := start(t, 80, 25, nil, func(s *model.Session) { s.Demo = true })
			h.on(func() { h.u.Colour = true })
			h.press(c.keys...)
			var got []byte
			var err error
			h.loop(func() { got, err = styledRows(h.scr.(tcell.SimulationScreen)) })
			if err != nil {
				t.Fatal(err)
			}
			p := filepath.Join(siteScreens, c.name+".json")
			if *update {
				if err := os.WriteFile(p, got, 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(want, got) {
				t.Errorf("%s differs from what the TUI draws; if the change is meant, "+
					"rewrite the site's screens with\n"+
					"  docker compose run --rm dev go test ./client/internal/tui -run TestSiteScreens -update\n"+
					"It draws:\n%s", p, got)
			}
		})
	}
}

// styledRows is the screen as the site's data: a row per line, each a
// list of [text, style] runs, style the words red, yellow, green, bold,
// dim and rev that apply, space-separated. A row ends at its last
// character, or its last reversed space, as the terminal would show
// the row's end. A colour or an attribute the site has no style for is
// an error, so that it is given one rather than drawn plain; so is a
// cell of more than one rune (a combining mark) or of a wide character,
// which the site's one-column cells would put out of line.
func styledRows(scr tcell.SimulationScreen) ([]byte, error) {
	cells, w, h := scr.GetContents()
	var b bytes.Buffer
	b.WriteString("[\n")
	for y := range h {
		type run struct{ text, style string }
		var runs []run
		for x := range w {
			c := cells[y*w+x]
			// The site draws a rune a cell, each one column wide.
			if len(c.Runes) != 1 || uniseg.StringWidth(string(c.Runes)) != 1 {
				return nil, fmt.Errorf("row %d, column %d (%q): not one rune one column wide, "+
					"which the site cannot draw in its cell", y, x, string(c.Runes))
			}
			st, err := styleWords(c.Style)
			if err != nil {
				return nil, fmt.Errorf("row %d, column %d (%q): %w", y, x, string(c.Runes), err)
			}
			if n := len(runs); n > 0 && runs[n-1].style == st {
				runs[n-1].text += string(c.Runes)
			} else {
				runs = append(runs, run{string(c.Runes), st})
			}
		}
		for n := len(runs); n > 0 && !strings.Contains(runs[n-1].style, "rev"); n-- {
			runs[n-1].text = strings.TrimRight(runs[n-1].text, " ")
			if runs[n-1].text != "" {
				break
			}
			runs = runs[:n-1]
		}
		row := make([][2]string, len(runs))
		for i, r := range runs {
			row[i] = [2]string{r.text, r.style}
		}
		var line bytes.Buffer
		enc := json.NewEncoder(&line)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(row); err != nil {
			return nil, err
		}
		b.Write(bytes.TrimSuffix(line.Bytes(), []byte("\n")))
		if y < h-1 {
			b.WriteByte(',')
		}
		b.WriteByte('\n')
	}
	b.WriteString("]\n")
	return b.Bytes(), nil
}

func styleWords(s tcell.Style) (string, error) {
	fg, bg, attrs := s.Decompose()
	if bg != tcell.ColorDefault {
		return "", fmt.Errorf("background %v: the site draws none", bg)
	}
	var words []string
	switch fg {
	case tcell.ColorDefault:
	case tcell.ColorRed:
		words = append(words, "red")
	case tcell.ColorYellow:
		words = append(words, "yellow")
	case tcell.ColorGreen:
		words = append(words, "green")
	default:
		return "", fmt.Errorf("colour %v: the site has no style for it", fg)
	}
	for _, a := range []struct {
		attr tcell.AttrMask
		word string
	}{{tcell.AttrBold, "bold"}, {tcell.AttrDim, "dim"}, {tcell.AttrReverse, "rev"}} {
		if attrs&a.attr != 0 {
			words = append(words, a.word)
			attrs &^= a.attr
		}
	}
	if attrs != 0 {
		return "", fmt.Errorf("attributes %v: the site has no style for them", attrs)
	}
	return strings.Join(words, " "), nil
}
