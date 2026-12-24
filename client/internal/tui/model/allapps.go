package model

import (
	"slices"
	"strconv"
	"strings"

	"github.com/smallhoursorg/motel/client/internal/termtext"
	"github.com/smallhoursorg/motel/liveswap/wire"
)

// Thing is what a row of a list under all is of, and what its cursor is
// on: a box, by its place in the run's order, an app of it, and an alert
// of it by its alertKey, each "" where the row has none.
type Thing struct {
	Box        int
	App, Alert string
}

// AllRow is one row of a list of every box's apps, alerts or backups.
type AllRow struct {
	Thing Thing
	// Own is the mark of the row's app, alert or box. Mark is that as drawn,
	// with ? where the row is old. Old says so in the list of backups alone.
	Own   Mark
	Mark  Line
	Old   bool
	Cells []Line
}

// AllView is a list of every box's apps, alerts or backups: its rows, worst
// first, its headings, each column's width (0 for one dropped, whose cells
// are empty), and the crumb's right side. NotAllShown is the line above it
// that names the boxes that may have more, nil for none. Empty is said in
// place of the rows and the headings where there is no row.
type AllView struct {
	NotAllShown Line

	Rows    []AllRow
	Heads   []string
	Widths  []int
	Summary Line
	Empty   Line
}

// The columns of the list of every box's apps, after its mark.
const (
	AllAppBox = iota
	AllAppName
	AllAppState
	AllAppVersion
	AllAppLast
	AllAppAge
)

var allAppHeads = []string{"BOX", "NAME", "STATE", "VERSION", "LAST DEPLOY", "AGE"}

// AppRowState is what is known of an app in the list of every box's.
type AppRowState int

// The states of an app's row.
const (
	// AppRowKnown: by the app's newest answer (Session.one), not old.
	AppRowKnown AppRowState = iota
	// AppRowOld: by an answer that may no longer hold, or on a box whose
	// stop screen is up, as it is after r until the box answers.
	AppRowOld
	// AppRowNotKnown: no answer is held, or the newest is a refusal.
	AppRowNotKnown
)

// allAppRow is the row of the app of e, its entry in the list of the box
// whose status is b, uncut.
func (s *Session) allAppRow(box int, b BoxStatus, e wire.AppEntry) (AllRow, AppRowState) {
	r, rs := s.row(e, b.Now), s.ReadOf(Job{Kind: KStatus, App: e.Name}, b.Now)
	_, _, list := s.one(e)
	bare := e.Summary == nil || e.Error != ""
	st := AppRowKnown
	switch {
	case rowTokens[r.read].Word != "":
		st = AppRowNotKnown
	case b.StopUp || b.Look.Old:
		// Under all the list is the only read made of the apps, so an old
		// one makes a status old too.
		st = AppRowOld
	case !list && (rs.Err != nil || bare && (rs.Stale() || overdue(rs.At, AppsEvery, b.Now))):
		// With no summary no list replaces the status, so it is held to
		// the list's age.
		st = AppRowOld
	}
	//exhaustive:enforce
	switch st {
	case AppRowNotKnown:
		// row gives - for the version and the deploy.
		r.Mark, r.state, r.age = MarkUnknown, "not known", "-"
	case AppRowOld:
		r.state += "?"
	case AppRowKnown:
	}
	return AllRow{Thing: Thing{Box: box, App: e.Name}, Own: r.Mark, Mark: r.Mark.drawn(st == AppRowOld), Cells: []Line{
		AllAppBox:     nil, // layAll
		AllAppName:    {own(e.Name)},
		AllAppState:   {ownC(r.state, r.Mark.Class())},
		AllAppVersion: {{T: r.Cells[ColVersion]}},
		AllAppLast:    {own(strings.TrimRight(r.Cells[ColLast].String(), " "))},
		AllAppAge:     {own(r.age)},
	}}, st
}

// drawn is the mark in a list under all: nil for none, with ? where its
// row is old, and ? alone for none there.
func (m Mark) drawn(old bool) Line {
	g, c := strings.TrimSpace(m.Glyph()), m.Class()
	switch {
	case g == "" && !old:
		return nil
	case g == "":
		c = Warn
	}
	if old {
		g = strings.TrimSuffix(g, "?") + "?"
	}
	return Line{ownC(g, c)}
}

// ListRefused says whether the last read of the list of apps was
// answered 403 or 404.
func (s *Session) ListRefused() bool { return Forbidden(s.ListErr) || NotFound(s.ListErr) }

// AllAppsPage is NewAllApps with the line of the boxes not all shown. While
// no box's list has been read there is no line: Empty says it of every box.
func AllAppsPage(ss []*Session, sts []BoxStatus, filter string, width int, cells Cells) AllView {
	hosts, lacks, asking := make([]string, len(ss)), make([]Lack, len(ss)), true
	for i, s := range ss {
		rows := 0
		if s.List != nil {
			rows = len(s.List.V.Apps)
		}
		hosts[i], lacks[i] = s.Host, appsLack(sts[i], rows, s.ListRefused())
		asking = asking && lacks[i] == LackNotRead
	}
	v := NewAllApps(ss, sts, asking, filter, width, cells)
	if !asking {
		v.NotAllShown = notAllShown(lacks, hosts, sts, width, cells)
	}
	return v
}

// NewAllApps is the list of the apps of the boxes ss, whose statuses at the
// frame's time are sts, for a screen width wide as cells measures it.
// asking says that every box answers or may yet, and that no read of its
// list has ended: what the line of the boxes not all shown says of each.
// filter takes rows away and nothing else: what is cut or left out for width
// is as with every row, and the counts are of every app.
func NewAllApps(ss []*Session, sts []BoxStatus, asking bool, filter string, width int, cells Cells) AllView {
	v := AllView{Heads: allAppHeads}
	hosts, need, n := make([]string, len(ss)), 0, map[AppRowState]int{}
	known, noBoxRole := true, true
	for i, s := range ss {
		b := sts[i]
		hosts[i], need = s.Host, need+b.Look.Need
		known = known && b.Look.Look == LookKnown && !b.StopUp
		noBoxRole = noBoxRole && (b.Access == AccessApps || b.Access == AccessNone)
		if s.List == nil {
			continue
		}
		for _, e := range s.List.V.Apps {
			r, st := s.allAppRow(i, b, e)
			v.Rows = append(v.Rows, r)
			n[st]++
		}
	}
	if len(v.Rows) == 0 {
		switch {
		case asking:
			v.Empty = Line{own("asking every box for the apps you may view…")}
		case known && noBoxRole:
			v.Empty = Line{own("no box lists an app you may view: ask an operator for a grant line")}
		case known:
			v.Empty = Line{own("no box lists an app")}
		default:
			v.Empty = Line{own("no app to show")}
		}
		return v
	}
	// The rows are in the run's order, which stands between two of one name.
	slices.SortStableFunc(v.Rows, func(a, b AllRow) int {
		if a.Own != b.Own {
			return int(a.Own) - int(b.Own)
		}
		return strings.Compare(a.Thing.App, b.Thing.App)
	})
	v.Widths = layAll(v.Rows, v.Heads, allAppLays(hosts), width-boxMarkW, cells)
	parts := []string{some(len(v.Rows), "app")}
	if keep, on := filterOf(filter); on {
		v.Rows = slices.DeleteFunc(v.Rows, func(r AllRow) bool { return !keep(r.Thing.App, r.Own) })
		parts[0] = strconv.Itoa(len(v.Rows)) + " of " + parts[0]
		if len(v.Rows) == 0 {
			v.Empty = Line{own("no app matches the filter")}
		}
	}
	switch {
	case need == 1:
		parts = append(parts, "1 needs a look")
	case need > 1 || known && n[AppRowOld] == 0:
		parts = append(parts, strconv.Itoa(need)+" need a look")
	}
	if k := n[AppRowNotKnown]; k > 0 {
		parts = append(parts, strconv.Itoa(k)+" not known")
	}
	if k := n[AppRowOld]; k > 0 {
		parts = append(parts, strconv.Itoa(k)+" old")
	}
	v.Summary = allSummary(parts, width-1, cells)
	return v
}

// allSummary is the crumb's right side over a list under all: its counts,
// and its order where that fits in room cells too.
func allSummary(parts []string, room int, cells Cells) Line {
	t := strings.Join(parts, " · ")
	if l := (Line{own(t + " · worst first")}); l.Width(cells) <= room {
		return l
	}
	return Line{own(t)}
}

// allLay is one way to lay a list under all: BOX's names, a box each, the
// columns but for their headings, and the steps they give way in.
type allLay struct {
	names []string
	cols  []Col
	steps []Step
}

// allAppLays are the list of apps' ways: with whole hosts, then with short
// names. STATE has no step, so is whole.
func allAppLays(hosts []string) []allLay {
	cols := func(cut Cut) []Col {
		return []Col{
			AllAppBox:     {Floor: boxNameMin, Cut: cut},
			AllAppName:    {Floor: NameMax, Cut: CutMiddle},
			AllAppState:   {},
			AllAppVersion: {},
			AllAppLast:    {Floor: 16},
			AllAppAge:     {},
		}
	}
	return []allLay{
		{hosts, cols(CutEnd), []Step{{AllAppLast, false}}},
		{shortNames(hosts), cols(CutMiddle), []Step{{AllAppLast, false}, {AllAppAge, true}, {AllAppVersion, true}, {AllAppLast, true}, {AllAppName, false}, {AllAppBox, false}}},
	}
}

// layAll names each row's box, lays the rows in width cells by the first
// of lays that fits, else the last, and cuts their cells to it. Every
// box's name is laid, with a row or not, so a name is cut the same as rows
// come and go.
func layAll(rows []AllRow, heads []string, lays []allLay, width int, cells Cells) []int {
	var ws []int
	var out [][]termtext.Text
	for _, l := range lays {
		tab := make([][]termtext.Text, 0, len(rows)+len(l.names))
		for _, r := range rows {
			x := make([]termtext.Text, len(heads))
			for c, cell := range r.Cells {
				x[c] = termtext.From(cell.Text())
			}
			x[0] = termtext.From(l.names[r.Thing.Box])
			tab = append(tab, x)
		}
		for _, n := range l.names {
			x := make([]termtext.Text, len(heads))
			x[0] = termtext.From(n)
			tab = append(tab, x)
		}
		for c := range l.cols {
			l.cols[c].Head, l.cols[c].Want = heads[c], width
		}
		ws, out = layList(l.cols, l.steps, tab, width, 1, cells)
		used := -1
		for _, x := range ws {
			if x > 0 {
				used += x + 1
			}
		}
		if used <= width {
			break
		}
	}
	for i, r := range rows {
		for c, cell := range r.Cells {
			class := Plain
			if len(cell) > 0 {
				class = cell[0].C
			}
			r.Cells[c] = Line{{T: out[i][c], C: class}}
		}
	}
	return ws
}
