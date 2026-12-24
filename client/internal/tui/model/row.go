package model

import (
	"slices"
	"strconv"
	"strings"

	"github.com/smallhoursorg/motel/client/internal/termtext"
)

// rowMark is a box's RowMark, its cell as drawn when nothing is new, and
// whether it is drawn loud.
type rowMark struct {
	mark RowMark
	cell Line
	loud bool
}

// onRow is the box's mark by its RowMark alone. It is loud wherever the
// title's mark is (firing), whatever RowMark it is: a stopped box's ✖ is
// loud while an alert there is new.
func (b BoxStatus) onRow() rowMark {
	m := rowMark{mark: b.Row(), loud: b.Loud && alertsRow[b.Alerts] == RowFiring}
	b.Loud = false
	m.cell = rowCells[m.mark](b)
	return m
}

func (m rowMark) drawn() Line {
	if !m.loud {
		return m.cell
	}
	out := slices.Clone(m.cell)
	for i := range out {
		out[i].C = loud(out[i].C)
	}
	return out
}

// worse orders marks by BoxNeed, then Bad before Warn before Plain, then
// the old form (✖?) before the fresh.
func (m needMark) worse(o needMark) bool {
	if m.need != o.need || m.need == NeedNone {
		return m.need < o.need
	}
	order := []Class{Bad, Warn, Plain}
	a, b := slices.Index(order, m.cell[0].C), slices.Index(order, o.cell[0].C)
	return a < b || a == b && len(m.cell.Text()) > len(o.cell.Text())
}

// RowCell is the box's mark on the row of boxes, the list's, nil for
// NeedNone.
func (b BoxStatus) RowCell() Line { return b.marked().drawn() }

// rowItem is a box, or a count of boxes left out, on the row.
type rowItem struct {
	name string
	c    Class
	mark needMark
}

// BoxRow is the row of boxes at width w, for a run of several: all, with
// no mark, then each box by name, followed by two cells for its mark,
// and ←→ box at the end. The box at at is in [ ], or all where at is -1.
// The names are the first form that fits: whole hosts, short names
// (shortNames), or column names (ShownNames over the short names); else
// column names round the box at at (from the first box where at is -1),
// as many as fit, with how many are left out at each side (‹+2, +3›),
// each count with the mark of the worst box it counts. The form follows
// from the hosts and w, and every name's column from those and at: a
// mark that comes or goes moves nothing.
func BoxRow(hosts []string, sts []BoxStatus, at, w int, cells Cells) Line {
	gap := 1
	if w >= 80 {
		gap = 2
	}
	// Less ←→ box and the cell before it, and less [all] and its gap.
	room := w - 7 - (5 + gap)
	marks := make([]needMark, len(sts))
	for i, b := range sts {
		marks[i] = b.marked()
	}
	items := func(names []string, from, to int) []rowItem {
		var out []rowItem
		if from > 0 {
			out = append(out, rowItem{"‹+" + strconv.Itoa(from), Dim, worst(marks[:from])})
		}
		for i := from; i < to; i++ {
			if i == at {
				out = append(out, rowItem{"[" + names[i] + "]", Chosen, marks[i]})
			} else {
				out = append(out, rowItem{names[i], Plain, marks[i]})
			}
		}
		if to < len(names) {
			out = append(out, rowItem{"+" + strconv.Itoa(len(names)-to) + "›", Dim, worst(marks[to:])})
		}
		return out
	}
	fits := func(names []string, from, to int) bool {
		n := 0
		if at < 0 {
			// The [ ] that a box has at every other stop.
			n = 2
		}
		for _, it := range items(names, from, to) {
			n += cells(termtext.From(it.name)) + 3 + gap
		}
		return n-gap <= room
	}
	short := shortNames(hosts)
	// The column: less the brackets and the mark's slot, and less both
	// counts at their widest, each with its slot and gap, so that the
	// window always fits and a name is cut the same with counts or none.
	n := room - 5 - 2*(2+len(strconv.Itoa(max(len(hosts)-1, 0)))+3+gap)
	shown := ShownNames(short, n)
	cols := make([]string, len(short))
	for i, s := range short {
		cols[i] = shown[s]
	}
	for _, names := range [][]string{hosts, short, cols} {
		if fits(names, 0, len(names)) {
			return drawRow(at < 0, items(names, 0, len(names)), gap, w, cells)
		}
	}
	from, to := max(at, 0), max(at, 0)+1
	for grew := true; grew; {
		grew = false
		if to < len(cols) && fits(cols, from, to+1) {
			to, grew = to+1, true
		}
		if from > 0 && fits(cols, from-1, to) {
			from, grew = from-1, true
		}
	}
	return drawRow(at < 0, items(cols, from, to), gap, w, cells)
}

// promptName is the cells a box's name has in the key's prompt.
const promptName = 21

// Asked is the prompt of the box the key is asked for in a run of
// several, and whether there is one: the first box whose Link has a
// prompt (linkPrompt), the box at at first (none where at is -1), then
// in the row's order, named by its short name in promptName cells
// (ShownNames). The boxes sign one at a time, so no frame has two; the
// order makes the rule whole. A run of one box keeps its own words.
func Asked(hosts []string, sts []BoxStatus, at int) (Line, bool) {
	if len(hosts) < 2 {
		return nil, false
	}
	asks := func(b BoxStatus) bool { return linkPrompt[b.Link] != nil }
	i := slices.IndexFunc(sts, asks)
	if at >= 0 && asks(sts[at]) {
		i = at
	}
	if i < 0 {
		return nil, false
	}
	short := shortNames(hosts)
	return linkPrompt[sts[i].Link](sts[i], ShownNames(short, promptName)[short[i]]), true
}

func worst(ms []needMark) needMark {
	out := needMark{need: NeedNone}
	for _, m := range ms {
		if m.worse(out) {
			out.need, out.cell = m.need, m.cell
		}
		out.loud = out.loud || m.loud
	}
	return out
}

func drawRow(all bool, items []rowItem, gap, w int, cells Cells) Line {
	out := Line{own("all")}
	if all {
		out = Line{ownC("[all]", Chosen)}
	}
	for _, it := range items {
		out = append(out, own(strings.Repeat(" ", gap)))
		m := it.mark.drawn()
		out = append(append(out, ownC(it.name, it.c), own(" ")), m...)
		out = append(out, own(strings.Repeat(" ", max(0, 2-m.Width(cells)))))
	}
	return append(out, own(strings.Repeat(" ", max(0, w-6-out.Width(cells)))), ownC("←→ box", Dim))
}

// shortNames is each host's shortest run of leading labels that begins
// no other host (dev for dev.example.com beside prod.example.com), the
// whole host where there is none. No short name is all, the row's first
// stop: every host has a dot (local.BoxRepo), so none is all whole.
func shortNames(hosts []string) []string {
	// begins counts the hosts each run of leading labels begins, a host
	// beginning itself.
	begins := map[string]int{}
	for _, h := range hosts {
		for i := range len(h) {
			if h[i] == '.' {
				begins[h[:i]]++
			}
		}
		begins[h]++
	}
	out := slices.Clone(hosts)
	for i, h := range hosts {
		for j := range len(h) {
			if p := h[:j]; h[j] == '.' && begins[p] == 1 && p != "all" {
				out[i] = p
				break
			}
		}
	}
	return out
}
