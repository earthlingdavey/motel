package tui

import (
	"slices"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/smallhoursorg/motel/client/internal/termtext"
	"github.com/smallhoursorg/motel/client/internal/tui/door"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// All is the row of boxes' first choice in a run of several, and where
// the run opens: each tab's own screen is over every box, a row a box,
// the boxes list on the box tab. No screen of all is one box's, so
// every key there that reads takes the box of the row the cursor is on,
// or is off (allKeys), and every : word of one box's view is refused
// (oneBoxFirst). The row moves only by the person's own key: ← →, enter
// on a row, :box, :all, :boxes.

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

// allHeads is each tab's head over its rows under all, but the box
// tab's (model.BoxColHeads).
var allHeads = map[model.Screen]string{model.ScreenApps: "APPS", model.ScreenAlerts: "ALERTS",
	model.ScreenBackups: "BACKUPS (the box's own claim)", model.ScreenRules: "RULES", model.ScreenMe: "WHO YOU ARE"}

// allFoot is the footer of all's own screens, whole at 60 columns.
const allFoot = "enter that box  ↑↓ move  c cmd  y json  ? more  q quit"

// picked is the binding of the table's whose keys are k, first of them.
func picked(k string) binding {
	return bindings[slices.IndexFunc(bindings, func(b binding) bool { return b.keys == k })]
}

// pinned is picked(k)'s act with the cursor put on the row's box first:
// what it opens stays that box's as the order changes.
func pinned(k string) func(*UI, model.View, *tcell.EventKey) *tcell.EventKey {
	return func(u *UI, v model.View, ev *tcell.EventKey) *tcell.EventKey {
		u.here().sel = u.rowBox()
		return picked(k).do(u, v, ev)
	}
}

// allKeys are the keys of all's own screens and of help over one.
var allKeys = []binding{
	{"enter", "the row's box in front, on this tab (1: its box screen, or its apps)", allRoots, closed, keys(tcell.KeyEnter), done(func(u *UI, _ model.View) {
		u.toBox(slices.Index(u.boxes, u.rowBox()))
	})},
	{"j k ↑ ↓", "move", allRoots, closed, picked("j k ↑ ↓").match, picked("j k ↑ ↓").do},
	{"PgUp PgDn Home End", "move by a page, to the start or the end", append(slices.Clone(allRoots), model.ScreenHelp), either, keys(tcell.KeyPgUp, tcell.KeyPgDn, tcell.KeyHome, tcell.KeyEnd), pass},
	{"↑ ↓", "scroll", []model.Screen{model.ScreenHelp}, closed, keys(tcell.KeyUp, tcell.KeyDown), pass},
	{"↑ ↓", "scroll the overlay", allRoots, open, keys(tcell.KeyUp, tcell.KeyDown), pass},
	{"c", "the motel command for the row's box, which --box names", allRoots, either, rune1('c'), pinned("c")},
	{"y", "what the row's box said, as JSON", allRoots, either, rune1('y'), pinned("y")},
	{"P", "quit and print it (safe on a terminal)", allRoots, open, rune1('P'), done(func(u *UI, _ model.View) { u.printAndQuit(u.rowBox(), rowViews[u.tab]) })},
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

// rowBox is the box of the row the cursor is on in all's tab in front:
// where it was left in this tab, or else the first row drawn, since the
// ranks may have moved since that frame.
func (u *UI) rowBox() *box {
	if p := u.here(); p.sel != nil {
		return p.sel
	}
	if len(u.listOrder) > 0 {
		return u.listOrder[0]
	}
	return u.ordered(u.now())[0]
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

// renderList lays out all's own screen on the tab in front: the boxes
// list on the box tab, a row a box on the others, each box's mark first
// and its name whole while the table fits with a cell to spare. Too
// wide, the box tab drops YOU unless 12 cells of it fit, then RELEASE,
// then shortens the names, then drops AGE; the other tabs shorten the
// names; the last column is cut to what is left. The cursor stays on
// the box it was moved to in this tab, wherever the order puts it; on
// the first row until it is moved.
func (u *UI) renderList(now time.Time) {
	order := u.ordered(now)
	heads := []string{"BOX", allHeads[u.tab]}
	if u.tab == model.ScreenBox {
		heads = append(heads[:1], model.BoxColHeads[:]...)
	}
	rows := make([][]model.Line, len(order))
	for i, b := range order {
		rows[i] = []model.Line{ownLine(b.S.Host)}
		if u.tab == model.ScreenBox {
			cells := b.S.BoxRow(now)
			rows[i] = append(rows[i], cells[:]...)
		} else {
			rows[i] = append(rows[i], b.S.BoxSays(u.tab, now))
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
	if u.tab == model.ScreenBox {
		drops = []int{1 + model.BColYou, 1 + model.BColRelease, 0, 1 + model.BColAge}
	}
	for _, c := range drops {
		last := len(keep) - 1
		for !keep[last] {
			last--
		}
		switch {
		case total() <= u.w, u.tab == model.ScreenBox && last == 1+model.BColYou && total()-wd[last]+min(wd[last], 12) <= u.w:
		case c == 0:
			for i, b := range order {
				rows[i][0] = ownLine(u.shortNames()[slices.Index(u.boxes, b)])
			}
		default:
			keep[c] = false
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
	u.listOrder = order
	u.boxList.Clear()
	u.boxList.SetCell(0, 0, door.Head(" "))
	for i, b := range order {
		u.boxList.SetCell(i+1, 0, u.lineCell(b.S.Look(now)))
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
	u.listing = true
	u.boxList.Select(max(slices.Index(order, u.here().sel), 0)+1, 0)
	u.listing = false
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
