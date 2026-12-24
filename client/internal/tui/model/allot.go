package model

import "github.com/smallhoursorg/motel/client/internal/termtext"

// Cut is how a column's cells are cut when it is shown narrower than
// they are.
type Cut int

// The cuts.
const (
	// CutEnd cuts a cell at its end, the cut marked "…".
	CutEnd Cut = iota
	// CutMiddle cuts a name in its middle (ShownNames), and only when
	// the column is narrower than its widest cell.
	CutMiddle
)

// Col is one column of a list: its heading, its widest cell (capped),
// the least it is shown at (0 for its want), and its cut.
type Col struct {
	Head        string
	Want, Floor int
	Cut         Cut
}

// Step is one place in a list's give-way order: a column shrunk to its
// floor, or dropped.
type Step struct {
	Col  int
	Drop bool
}

// Allot is each column's width in width cells, with gap cells between
// two that are shown: every column starts at its want, and while the
// row is wider than width the next step is taken. The room left then
// goes back to the columns shrunk, the last shrunk first, up to their
// want; a column dropped stays dropped. A dropped column is 0, and so
// is one still cut below 3 cells, its room given back too. Once every
// step is taken the row is as it is, wider or not.
func Allot(cols []Col, steps []Step, width, gap int) []int {
	w := make([]int, len(cols))
	for i, c := range cols {
		w[i] = c.Want
	}
	used := func() int {
		n, shown := 0, 0
		for _, x := range w {
			if x > 0 {
				n, shown = n+x, shown+1
			}
		}
		return n + gap*max(shown-1, 0)
	}
	var shrunk []int
	for _, s := range steps {
		switch {
		case used() <= width:
		case s.Drop:
			w[s.Col] = 0
		case w[s.Col] > cols[s.Col].Floor:
			w[s.Col] = cols[s.Col].Floor
			shrunk = append(shrunk, s.Col)
		}
	}
	grow := func() {
		room := width - used()
		for i := len(shrunk) - 1; i >= 0 && room > 0; i-- {
			if c := shrunk[i]; w[c] > 0 {
				g := min(room, cols[c].Want-w[c])
				w[c], room = w[c]+g, room-g
			}
		}
	}
	grow()
	for i, c := range cols {
		if w[i] < c.Want && w[i] < 3 {
			w[i] = 0
		}
	}
	grow()
	return w
}

// layList is a list laid in width cells, gap between two columns: each
// column's width (0 when dropped) and its rows' cells cut to it. A
// column's Want caps its widest cell, which is then its want, never
// narrower than its heading; its floor is never above its want. A name
// column cut narrower than it was given (names apart at 20 stay cut at
// 20) is laid again at its cut width, so the columns dropped for the
// room it leaves come back where they fit.
func layList(cols []Col, steps []Step, rows [][]termtext.Text, width, gap int, cells Cells) ([]int, [][]termtext.Text) {
	for i := range cols {
		c := &cols[i]
		head := cells(termtext.From(c.Head))
		c.Want = max(min(c.Want, widest(rows, i, cells)), head)
		if c.Floor == 0 || c.Floor > c.Want {
			c.Floor = c.Want
		}
		c.Floor = max(c.Floor, head)
	}
	w := Allot(cols, steps, width, gap)
	out := make([][]termtext.Text, len(rows))
	for i, r := range rows {
		out[i] = append([]termtext.Text(nil), r...)
	}
	again := false
	for c, col := range cols {
		if col.Cut == CutMiddle && w[c] > 0 && w[c] < widest(rows, c, cells) {
			names := make([]string, len(rows))
			for i, r := range rows {
				names[i] = r[c].String()
			}
			shown := ShownNames(names, w[c])
			for i := range out {
				// ShownNames counts characters, of which some take two cells.
				out[i][c] = cutEnd(termtext.From(shown[names[i]]), w[c], cells)
			}
			cols[c].Want = max(widest(out, c, cells), cols[c].Floor)
			cols[c].Floor, again = cols[c].Want, true
		}
	}
	if again {
		w = Allot(cols, steps, width, gap)
	}
	for c := range cols {
		for i := range out {
			out[i][c] = cutEnd(out[i][c], w[c], cells)
		}
	}
	return w, out
}

// widest is the widest cell of column c, in cells.
func widest(rows [][]termtext.Text, c int, cells Cells) int {
	n := 0
	for _, r := range rows {
		n = max(n, cells(r[c]))
	}
	return n
}

// cutEnd is t cut at its end to w cells, the cut marked; empty when w
// is 0.
func cutEnd(t termtext.Text, w int, cells Cells) termtext.Text {
	if cells(t) <= w {
		return t
	}
	return termtext.From(Line{{T: t}}.Cut(w, cells).Text())
}
