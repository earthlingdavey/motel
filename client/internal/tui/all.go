package tui

import (
	"slices"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/smallhoursorg/motel/client/internal/termtext"
	"github.com/smallhoursorg/motel/client/internal/tui/door"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// All is the row of boxes' first choice in a run of several, and where
// the run opens: each tab's own screen is over every box, the boxes
// list on the box tab, every box's apps or alerts merged on tabs 2 and
// 3 (allList), a row a box on the others. No screen of all is one
// box's, so every key there that reads takes the box of the row the
// cursor is on, or is off (allKeys), but ctrl-r, which reads every box;
// / filters every box's apps and reads nothing; and every : word of one
// box's view is refused (oneBoxFirst). The row moves only by the
// person's own key: ← →, enter on a row, :box, :all, :boxes.

// allRoots are all's own screens: each tab's first.
var allRoots = []model.Screen{model.ScreenBox, model.ScreenApps, model.ScreenAlerts, model.ScreenBackups, model.ScreenRules, model.ScreenMe}

// rowViews is, for each tab, the view of a box its rows under all are
// read for: what c and y show of the row's box, and P prints.
var rowViews = map[model.Screen]model.View{
	model.ScreenBox: {Screen: model.ScreenApps}, model.ScreenApps: {Screen: model.ScreenApps}, model.ScreenAlerts: {Screen: model.ScreenAlerts},
	model.ScreenBackups: {Screen: model.ScreenBackups}, model.ScreenRules: {Screen: model.ScreenRules}, model.ScreenMe: {Screen: model.ScreenMe},
}

// allAsked is what ctrl-r asks every box again for, on each tab under
// all: the reads its rows are made of, with the watch's own on the tabs
// that show its alerts (allAgain).
var allAsked = map[model.Screen][]model.Job{
	model.ScreenBox: {{Kind: model.KWhoAmI}, {Kind: model.KApps}}, model.ScreenApps: {{Kind: model.KApps}},
	model.ScreenBackups: {{Kind: model.KBackups}}, model.ScreenRules: {{Kind: model.KBoxRules}}, model.ScreenMe: {{Kind: model.KWhoAmI}},
}

// allAgain is what ctrl-r asks b again for on tab: on the box and
// alerts tabs, its alerts as its watch reads them, the box's or each
// app's; a box whose watch is not yet known has none to ask.
func allAgain(b *box, tab model.Screen) []model.Job {
	js := allAsked[tab]
	if tab == model.ScreenBox || tab == model.ScreenAlerts {
		js = append(slices.Clip(js), b.S.WatchReads()...)
	}
	return js
}

// allHeads is the head over the rows of tabs 4 to 6 under all, a row a
// box.
var allHeads = map[model.Screen]string{model.ScreenBackups: "BACKUPS (the box's own claim)", model.ScreenRules: "RULES", model.ScreenMe: "WHO YOU ARE"}

// allFoot is the footer of all's own screens, and allAppsFoot of its
// merged apps, whole at 60 columns.
const (
	allFoot     = "enter that box  ↑↓ move  c cmd  y json  ? more  q quit"
	allAppsFoot = "enter open  / filter  ↑↓ move  c cmd  y json  ? more"
)

// picked is the binding of the table's whose keys are k, first of them.
func picked(k string) binding {
	return bindings[slices.IndexFunc(bindings, func(b binding) bool { return b.keys == k })]
}

// overlaid is picked(k)'s act, c or y, under all: opened, the overlay
// is of the cursor's row's box, the cursor put on that row, and stays
// that box's as the rows change; with no row, nothing opens.
func overlaid(k string) func(*UI, model.View, *tcell.EventKey) *tcell.EventKey {
	return func(u *UI, v model.View, ev *tcell.EventKey) *tcell.EventKey {
		if u.overlay == 0 {
			r, ok := u.rowAt()
			if !ok {
				return nil
			}
			u.here().sel, u.overBox = r, r.b
		}
		return picked(k).do(u, v, ev)
	}
}

// allKeys are the keys of all's own screens and of help over one.
var allKeys = []binding{
	{"enter", "the row's box in front, on this tab, or on its apps where that box does not let you view this tab (2: and the row's app)", allRoots, closed, keys(tcell.KeyEnter), done(func(u *UI, _ model.View) {
		r, ok := u.rowAt()
		if !ok {
			return
		}
		u.toBox(slices.Index(u.boxes, r.b))
		if u.tab == model.ScreenApps && u.top().Screen != model.ScreenRefused && slices.Contains(r.b.S.Names(), r.key) {
			u.goTo(model.ScreenApps, model.View{Screen: model.ScreenApps}, model.View{Screen: model.ScreenApp, App: r.key})
		}
	})},
	{"j k ↑ ↓", "move", allRoots, closed, picked("j k ↑ ↓").match, picked("j k ↑ ↓").do},
	{"PgUp PgDn Home End", "move by a page, to the start or the end", append(slices.Clone(allRoots), model.ScreenHelp), either, keys(tcell.KeyPgUp, tcell.KeyPgDn, tcell.KeyHome, tcell.KeyEnd), pass},
	{"↑ ↓", "scroll", []model.Screen{model.ScreenHelp}, closed, keys(tcell.KeyUp, tcell.KeyDown), pass},
	{"↑ ↓", "scroll the overlay", allRoots, open, keys(tcell.KeyUp, tcell.KeyDown), pass},
	{"c", "the motel command for the row's box, which --box names", allRoots, either, rune1('c'), overlaid("c")},
	{"y", "what the row's box said, as JSON", allRoots, either, rune1('y'), overlaid("y")},
	{"P", "quit and print it (safe on a terminal)", allRoots, open, rune1('P'), done(func(u *UI, _ model.View) { u.printAndQuit(u.overBox, rowViews[u.tab]) })},
	picked("/"),
	{"ctrl-r", "ask every box again now, for what its row shows", allRoots, either, keys(tcell.KeyCtrlR), done(func(u *UI, _ model.View) {
		for _, b := range u.boxes {
			b.S.Engine.Again(u.now(), allAgain(b, u.tab)...)
		}
	})},
	picked("1 2 3 4 5 6"),
	picked("tab shift-tab"),
	boxKeys[0],
	picked(":"),
	{"esc", "close the overlay", allRoots, open, keys(tcell.KeyEscape), done(func(u *UI, _ model.View) { u.back() })},
	{"esc", "back to the boxes", []model.Screen{model.ScreenHelp}, closed, keys(tcell.KeyEscape), done(func(u *UI, _ model.View) { u.back() })},
	picked("?"),
	picked("q"),
}

// keys is the key table of what is in front: all's own screens', or a
// box's.
func (u *UI) keys() []binding {
	if u.all && u.front() == nil {
		return allKeys
	}
	return keyTable(u.several())
}

// allRow is a row of a list under all: its box, and on the merged
// lists the app or the alert it is (model.AlertRow's Key); "" on a list
// of a row a box.
type allRow struct {
	b   *box
	key string
}

// rowAt is the row the cursor is on in all's tab in front, of the rows
// last drawn, which the person sees: where it was left in this tab, or
// else, or once that row is gone, the first; false when none is drawn.
func (u *UI) rowAt() (allRow, bool) {
	if sel := u.here().sel; slices.Contains(u.drawn, sel) {
		return sel, true
	}
	if len(u.drawn) > 0 {
		return u.drawn[0], true
	}
	return allRow{}, false
}

// filter is the / filter of the apps in front: the box's, or under all
// the merged apps'.
func (u *UI) filter() *string {
	if b := u.front(); b != nil {
		return &b.filter
	}
	return &u.allFilter
}

// ordered is the boxes worst first (Session.Rank), in the row's order
// among equals: every list under all is in it, so a box's row is the
// same row on each tab.
func (u *UI) ordered(now time.Time) []*box {
	rank := map[*box]int{}
	for _, b := range u.boxes {
		rank[b] = b.S.Rank(now)
	}
	return slices.SortedStableFunc(slices.Values(u.boxes), func(a, b *box) int { return rank[b] - rank[a] })
}

// allTitle is the title bar under all (model.AllTitle), each box named
// as the row of boxes shortens it.
func (u *UI) allTitle(now time.Time) (model.Line, model.Line, model.MarkForms) {
	var ss []*model.Session
	for _, b := range u.boxes {
		ss = append(ss, b.S)
	}
	return model.AllTitle(ss, u.shortNames(), now)
}

// shortNames is each box's name as the row of boxes shortens it, beside
// all: a box all.example.com is not all.
func (u *UI) shortNames() []string {
	hosts := []string{"all"}
	for _, b := range u.boxes {
		hosts = append(hosts, b.S.Host)
	}
	return shortNames(hosts)[1:]
}

// allSummary is the crumb's right side on all's own screens: no count
// of boxes needing a look where it would be 0 with a box not yet heard
// (its alerts too, as the title's …) or whose need is not known
// (Session.Unsure), each counted beside it.
func (u *UI) allSummary(now time.Time) model.Line {
	need, asking, unsure := 0, 0, 0
	for _, b := range u.boxes {
		switch {
		case b.S.Rank(now) > 0:
			need++
		case !b.S.Answered(), b.S.Firing(now).Why == model.NotAsked:
			asking++
		case b.S.Unsure(now):
			unsure++
		}
	}
	needs := itoa(need) + " need a look · "
	switch {
	case need == 0 && asking+unsure > 0:
		needs = ""
	case need == 1:
		needs = "1 needs a look · "
	}
	if asking > 0 {
		needs += itoa(asking) + " asking… · "
	}
	if unsure > 0 {
		needs += itoa(unsure) + " not known · "
	}
	return ownLine(itoa(len(u.boxes)) + " boxes · " + needs + "worst first")
}

// allReads opens, on each box at the back, what its row on all's tab in
// front shows beyond the reads of the back: its backups on 4, its rules
// on 5, for a viewer of the box; and closes them once the tab is not in
// front.
func (u *UI) allReads(now time.Time) {
	tab := model.ScreenApps
	if u.all && u.front() == nil && u.top().Screen == u.tab {
		tab = u.tab
	}
	for _, b := range u.boxes {
		want := model.ScreenApps
		if (tab == model.ScreenBackups || tab == model.ScreenRules) && b.S.BoxViewer() {
			want = tab
		}
		if b.back && want != b.reads {
			b.S.Engine.BackupsOpen(want == model.ScreenBackups, now)
			b.S.Engine.BoxRulesOpen(want == model.ScreenRules, now)
			b.reads = want
		}
	}
}

// listRow is a row of a list under all as it is laid out: the row, its
// mark, and its cells, BOX first.
type listRow struct {
	allRow
	mark  model.Line
	cells []model.Line
}

// allList is the list under all on the tab in front, its heads after
// the mark, and the line for the boxes it does not show (nil for none).
// The boxes list on the box tab, and a row a box on tabs 4 to 6, worst
// first (ordered); on the apps and alerts tabs every box's apps or
// alerts merged, the apps filtered by /, the row's own mark first, then
// the app's or the alert's name, then the row of boxes' order. A box
// that cannot be read, or whose apps or alerts are not known, has no
// row there; one with none has none. The line counts those, and on the
// alerts tab each box whose rows may not be all that fires there
// (AlertsInPart), and names each and why when all of them fit whole:
// else that each box in front says why.
func (u *UI) allList(now time.Time) ([]string, []listRow, model.Line) {
	var rows []listRow
	if u.tab != model.ScreenApps && u.tab != model.ScreenAlerts {
		heads := []string{"BOX", allHeads[u.tab]}
		if u.tab == model.ScreenBox {
			heads = append(heads[:1], model.BoxColHeads[:]...)
		}
		for _, b := range u.ordered(now) {
			r := listRow{allRow{b: b}, b.S.Look(now), []model.Line{ownLine(b.S.Host), b.S.BoxSays(u.tab, now)}}
			if u.tab == model.ScreenBox {
				cells := b.S.BoxRow(now)
				r.cells = append(r.cells[:1], cells[:]...)
			}
			rows = append(rows, r)
		}
		return heads, rows, nil
	}
	heads := append([]string{"BOX"}, model.AlertColHeads[:]...)
	if u.tab == model.ScreenApps {
		heads = []string{"BOX", "NAME", "STATE", "VERSION", "LAST DEPLOY", "AGE"}
	}
	type merged struct {
		r    listRow
		m    model.Mark
		name string
		at   int
	}
	var ms []merged
	mark := func(m model.Mark) model.Line { return model.Line{{T: termtext.From(m.Glyph()), C: m.Class()}} }
	name, marked := model.Filter(u.allFilter)
	var whys model.Line
	n := 0
	names := u.shortNames()
	say := func(i int, why model.Line) {
		if n++; n > 1 {
			whys = append(whys, ownLine(" · ")...)
		}
		whys = append(append(whys, ownLine(names[i]+" ")...), why...)
	}
	for i, b := range u.boxes {
		if why := b.S.Unshown(u.tab, now); why != nil {
			say(i, why)
			continue
		}
		if u.tab == model.ScreenAlerts {
			if why := b.S.AlertsInPart(now); why != nil {
				say(i, why)
			}
			for _, a := range b.S.AlertRows(now) {
				ms = append(ms, merged{listRow{allRow{b, a.Key}, mark(a.Mark), append([]model.Line{ownLine(b.S.Host)}, a.Cells[:]...)}, a.Mark, a.Name, i})
			}
			continue
		}
		for _, a := range b.S.ListRows(now) {
			if marked && a.Mark >= model.MarkNone || !strings.Contains(a.Name, name) {
				continue
			}
			cells := []model.Line{ownLine(b.S.Host)}
			for _, c := range []int{model.ColName, model.ColState, model.ColVersion, model.ColLast, model.ColAge} {
				cells = append(cells, model.Line{{T: a.Cells[c]}})
			}
			ms = append(ms, merged{listRow{allRow{b, a.Name}, mark(a.Mark), cells}, a.Mark, a.Name, i})
		}
	}
	slices.SortStableFunc(ms, func(a, b merged) int {
		switch {
		case a.m != b.m:
			return int(a.m) - int(b.m)
		case a.name != b.name:
			return strings.Compare(a.name, b.name)
		}
		return a.at - b.at
	})
	for _, m := range ms {
		rows = append(rows, m.r)
	}
	if n == 0 {
		return heads, rows, nil
	}
	what := "alerts"
	if u.tab == model.ScreenApps {
		what = "apps"
	}
	line := ownLine(itoa(n) + " of " + itoa(len(u.boxes)) + " boxes' " + what + " not all shown: ")
	if full := append(slices.Clone(line), whys...); full.Width(door.Width) <= u.w {
		return heads, rows, full
	}
	return heads, rows, append(line, ownLine("←→ to each says why")...)
}

// renderList lays out all's own screen on the tab in front (allList),
// each row's mark first and its box's name whole while the table fits
// with a cell to spare. On the apps and alerts tabs a column but BOX
// and the last is cut to 32 cells. Too wide, the box tab drops YOU
// unless 12 cells of it fit, then RELEASE, then shortens the names,
// then drops AGE; the apps tab
// shortens the names, then drops AGE; the alerts tab keeps the names
// whole while 12 cells of SUMMARY fit beside them, else shortens
// them, then drops SUMMARY unless 12 cells of it fit, then cuts ON
// and ALERT, each down to its head's width, while SINCE does not fit
// whole; the others shorten the names. The last column is cut to what
// is left. The cursor stays on the row it was moved to in this tab,
// wherever the order puts it; on the first row until it is moved, or
// once its row is gone.
func (u *UI) renderList(now time.Time) {
	heads, list, missing := u.allList(now)
	rows := make([][]model.Line, len(list))
	for i, r := range list {
		rows[i] = r.cells
	}
	if u.tab == model.ScreenApps || u.tab == model.ScreenAlerts {
		for _, r := range rows {
			for c := 1; c < len(heads)-1; c++ {
				r[c] = r[c].Cut(32, door.Width)
			}
		}
	}
	keep := make([]bool, len(heads))
	wd := make([]int, len(heads))
	total := func() int {
		n := 2
		for c := range heads {
			wd[c] = len([]rune(heads[c]))
			for _, r := range rows {
				wd[c] = max(wd[c], r[c].Width(door.Width))
			}
			if keep[c] {
				n += wd[c] + 1
			}
		}
		return n
	}
	for c := range keep {
		keep[c] = true
	}
	drops := []int{0}
	switch u.tab {
	case model.ScreenBox:
		drops = []int{1 + model.BColYou, 1 + model.BColRelease, 0, 1 + model.BColAge}
	case model.ScreenApps, model.ScreenAlerts:
		drops = []int{0, len(heads) - 1}
	}
	for _, c := range drops {
		last := len(keep) - 1
		for !keep[last] {
			last--
		}
		switch {
		case total() <= u.w, (u.tab == model.ScreenBox && last == 1+model.BColYou || u.tab == model.ScreenAlerts) && total()-wd[last]+min(wd[last], 12) <= u.w:
		case c == 0:
			names := u.shortNames()
			for i, r := range list {
				rows[i][0] = ownLine(names[slices.Index(u.boxes, r.b)])
			}
		default:
			keep[c] = false
		}
	}
	if u.tab == model.ScreenAlerts && !keep[len(keep)-1] {
		// SINCE, last now, says an alert is held: ON, then ALERT, give
		// it their cells, down to their heads' width; past that SINCE is
		// cut.
		for _, c := range []int{1 + model.AColOn, 1 + model.AColAlert} {
			if over := total() - u.w; over > 0 {
				for _, r := range rows {
					r[c] = r[c].Cut(max(wd[c]-over, len([]rune(heads[c]))), door.Width)
				}
			}
		}
	}
	last := len(keep) - 1
	for !keep[last] {
		last--
	}
	room := max(u.w-total()+wd[last], 1)
	for _, r := range rows {
		r[last] = r[last].Cut(room, door.Width)
	}
	door.SetText(u.notShown, door.Line(missing.Cut(u.w, door.Width), u.Colour))
	u.listFlex.ResizeItem(u.notShown, min(len(missing), 1), 0)
	u.drawn = u.drawn[:0]
	u.boxList.Clear()
	u.boxList.SetCell(0, 0, door.Head(" "))
	for i, r := range list {
		u.drawn = append(u.drawn, r.allRow)
		u.boxList.SetCell(i+1, 0, u.lineCell(r.mark))
	}
	col := 1
	for c := range heads {
		if !keep[c] {
			continue
		}
		u.boxList.SetCell(0, col, door.Head(heads[c]))
		for i, r := range rows {
			u.boxList.SetCell(i+1, col, u.lineCell(r[c]))
		}
		col++
	}
	// tview keeps a table at its end once its rows fit: the offset kept,
	// that is undone, and Select brings the cursor's row into sight.
	off, _ := u.boxList.GetOffset()
	u.boxList.SetOffset(off, 0)
	if len(list) > 0 {
		u.listing = true
		u.boxList.Select(max(slices.Index(u.drawn, u.here().sel), 0)+1, 0)
		u.listing = false
	}
}

// lineCell is l in a table's cell, in its first part's colour.
func (u *UI) lineCell(l model.Line) *tview.TableCell {
	c := door.Cell(termtext.From(l.Text()))
	if u.Colour && len(l) > 0 {
		c.SetTextColor(colourOf(l[0].C))
	}
	return c
}

// oneBoxFirst is what a : word of one box's view says under all, an
// app's or the box's metrics: whole at 60 columns, the smallest window
// (TestAllWords).
var oneBoxFirst = model.Seg{T: termtext.From("←→ to one box first: this view is one box's"), C: model.Warn}
