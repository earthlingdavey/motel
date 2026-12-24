package model

import (
	"slices"
	"strconv"

	"github.com/smallhoursorg/motel/client/internal/termtext"
)

// BoxNeed is what a box needs of the person, worst first: the worst of
// its RowMark, its Look and its apps' worst mark. The marks on the row
// of boxes and in the list, the list's order and its summary's counts are
// all read from it.
type BoxNeed int

// The needs.
const (
	// NeedBroken: RowBroken.
	NeedBroken BoxNeed = iota
	// NeedCritical: a critical alert fires, or an app is broken.
	NeedCritical
	// NeedWarning: another alert fires, or an app needs a look.
	NeedWarning
	// NeedUnsure: the box answers badly, or its alerts or its apps are
	// not known, or not by a fresh answer.
	NeedUnsure
	// NeedMoving: a deploy is on its way.
	NeedMoving
	// NeedAsking: the first answers are not in yet.
	NeedAsking
	// NeedUnwatched: no alerts are watched for this person here.
	NeedUnwatched
	// NeedNone: no alert fires and no app needs a look, by fresh reads. It
	// alone draws nothing.
	NeedNone
)

// needMark is a box's BoxNeed and its cell: its RowMark's, or its apps'
// where they give the worse need, loud wherever its RowMark's is.
type needMark struct {
	rowMark
	need BoxNeed
}

// marked is the box's mark by its BoxNeed; its cell is nil for NeedNone.
func (b BoxStatus) marked() needMark {
	m := needMark{rowMark: b.onRow()}
	m.need = rowNeed[m.mark]
	if m.mark == RowFiring {
		m.need = b.Firing.Worst.need()
	}
	if n := min(lookCells[b.Look.Look].need, b.Look.Worst.need()); n < m.need {
		m.need, m.cell = n, needCells[n].cell(b)
	}
	return m
}

// The columns of the list of boxes, after its mark.
const (
	BoxColName = iota
	BoxColState
	BoxColApps
	BoxColLook
	BoxColAlerts
	BoxColAge
	BoxColRelease
	BoxColYou
	NBoxCols
)

// BoxColHeads are the columns' headings.
var BoxColHeads = [NBoxCols]string{"BOX", "STATE", "APPS", "LOOK", "ALERTS", "AGE", "RELEASE", "YOU"}

const (
	// boxMarkW is the mark's cells: two (✖?) and the gap after it.
	boxMarkW = 3
	// boxNameMin and boxYouMin are the least BOX and YOU are cut to; YOU's
	// holds its longest lead, `whoami failed`, and the cut's sign.
	boxNameMin = 16
	boxYouMin  = 14
	// boxRelMax is the longest release drawn whole, its ? not counted. A
	// longer one, up to 95 cells by the client's releaseRe, would take a
	// column from every row, and is cut to it.
	boxRelMax = 12
)

// BoxesRow is one box in the list of boxes.
type BoxesRow struct {
	// Box is the box's place in the run's order.
	Box   int
	Need  BoxNeed
	Mark  Line
	Cells [NBoxCols]Line
}

// BoxesView is the list of boxes: its rows, worst first and then in the
// run's order, each column's width (0 for one dropped, whose cells are
// empty), and the crumb's right side.
type BoxesView struct {
	Rows    []BoxesRow
	Widths  [NBoxCols]int
	Summary Line
}

// AllView is the list as the lists of every box's apps and alerts are, for
// one way to draw them.
func (v BoxesView) AllView() AllView {
	out := AllView{Heads: BoxColHeads[:], Widths: v.Widths[:], Summary: v.Summary}
	for _, r := range v.Rows {
		out.Rows = append(out.Rows, AllRow{Thing: Thing{Box: r.Box}, Mark: r.Mark, Cells: r.Cells[:]})
	}
	return out
}

// NewBoxesView is the list of the boxes ss, whose statuses at the frame's
// time are sts, for a screen width wide as cells measures it.
func NewBoxesView(ss []*Session, sts []BoxStatus, width int, cells Cells) BoxesView {
	var v BoxesView
	hosts := make([]string, len(ss))
	for i, s := range ss {
		m := sts[i].marked()
		hosts[i] = s.Host
		v.Rows = append(v.Rows, BoxesRow{Box: i, Need: m.need, Mark: m.drawn(), Cells: s.boxCells(sts[i], cells)})
	}
	slices.SortStableFunc(v.Rows, func(a, b BoxesRow) int { return int(a.Need) - int(b.Need) })
	v.Widths = layBoxes(v.Rows, hosts, width-boxMarkW, cells)
	v.Summary = boxesSummary(v.Rows, width-1, cells)
	return v
}

// boxCells is the box's cells but its name's, uncut but for a long
// release.
func (s *Session) boxCells(b BoxStatus, cells Cells) [NBoxCols]Line {
	c := [NBoxCols]Line{BoxColState: b.state(), BoxColAlerts: alertsWords[b.Alerts](b), BoxColAge: {own("—")},
		BoxColRelease: {own("—")}, BoxColYou: youCells[b.Who](b)}
	c[BoxColApps], c[BoxColLook] = lookCells[b.Look.Look].cells(b.Look)
	if !b.Last.IsZero() {
		c[BoxColAge] = Line{own(Ago(b.Now.Sub(b.Last)))}
	}
	if b.Who == WhoHeld || b.Who == WhoHeldFailing {
		c[BoxColRelease] = Line{own(s.Me.V.Version)}.Cut(boxRelMax, cells)
		if b.MeOld {
			c[BoxColRelease] = append(c[BoxColRelease], own("?"))
		}
		c[BoxColYou] = append(c[BoxColYou], s.scopes()...)
	}
	return c
}

func (b BoxStatus) state() Line {
	switch {
	case b.Unusable:
		return Line{ownC("unusable answer", Warn)}
	case b.Link == LinkRetrying && b.MeFailedAfterR:
		return Line{ownC("whoami failed", Warn)}
	}
	return Line{ownC(linkWords[b.Link], linkCells[b.Link](b)[0].C)}
}

// boxesSteps is the list's give-way order. The first three are taken with
// whole hosts; where the row is still too wide, all of them with short
// names (shortNames).
var boxesSteps = []Step{{BoxColYou, false}, {BoxColYou, true}, {BoxColRelease, true}, {BoxColAge, true}, {BoxColName, false}}

// layBoxes names the rows, lays them in width cells and cuts their cells
// to it. STATE, APPS, LOOK and ALERTS have no step, so are whole, and
// RELEASE is as boxCells gives it or dropped. YOU can be the narrower of
// the two: where RELEASE goes, YOU stays if there is room without it.
func layBoxes(rows []BoxesRow, hosts []string, width int, cells Cells) (w [NBoxCols]int) {
	lay := func(names []string, steps []Step, cut Cut) ([]int, [][]termtext.Text) {
		cols, tab := make([]Col, NBoxCols), make([][]termtext.Text, len(rows))
		for c := range cols {
			cols[c] = Col{Head: BoxColHeads[c], Want: width}
		}
		cols[BoxColName].Floor, cols[BoxColName].Cut = boxNameMin, cut
		cols[BoxColYou].Floor = boxYouMin
		for i, r := range rows {
			for _, l := range r.Cells {
				tab[i] = append(tab[i], termtext.From(l.Text()))
			}
			tab[i][BoxColName] = termtext.From(names[r.Box])
		}
		ws, out := layList(cols, steps, tab, width, 1, cells)
		// cols holds the wants and floors the first lay set, a cut BOX's
		// width among them; the second starts from them.
		if ws[BoxColYou] == 0 && ws[BoxColRelease] == 0 {
			ws, out = layList(cols, append([]Step{{BoxColRelease, true}}, steps...), tab, width, 1, cells)
		}
		return ws, out
	}
	ws, out := lay(hosts, boxesSteps[:3], CutEnd)
	used := -1
	for _, x := range ws {
		if x > 0 {
			used += x + 1
		}
	}
	if used > width {
		ws, out = lay(shortNames(hosts), boxesSteps, CutMiddle)
	}
	copy(w[:], ws)
	for i := range rows {
		for c, l := range rows[i].Cells {
			rows[i].Cells[c] = l.Cut(w[c], cells)
		}
		rows[i].Cells[BoxColName] = Line{{T: out[i][BoxColName]}}
	}
	return w
}

// boxesSummary is the crumb's right side: the first of its forms that
// fits in room cells, else the shortest. Each box is counted once, by its
// BoxNeed, and none needing a look is said only when every box is
// NeedNone.
func boxesSummary(rows []BoxesRow, room int, cells Cells) Line {
	n := map[string]int{}
	for _, r := range rows {
		n[needCells[r.Need].count]++
	}
	all, need, look, rest := strconv.Itoa(len(rows)), "", "", ""
	if k := n[countLook]; k > 0 || n[""] == len(rows) {
		need, look = " · "+strconv.Itoa(k)+" "+countLook, " · "+strconv.Itoa(k)+" look"
		if k == 1 {
			need = " · 1 needs a look"
		}
	}
	for _, m := range []BoxNeed{NeedUnsure, NeedAsking, NeedUnwatched} {
		if kind := needCells[m].count; n[kind] > 0 {
			rest += " · " + strconv.Itoa(n[kind]) + " " + kind
		}
	}
	long := all + " boxes" + need + rest
	for _, f := range []string{long + " · worst first", long} {
		if l := (Line{own(f)}); l.Width(cells) <= room {
			return l
		}
	}
	return Line{own(all + look + rest)}
}
