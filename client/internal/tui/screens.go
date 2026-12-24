package tui

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/smallhoursorg/motel/client/internal/termtext"
	"github.com/smallhoursorg/motel/client/internal/tui/door"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// render lays out every screen from the session, before each frame: a
// frame is drawn after a key, an answer, or the clock's tick, so every
// age on screen is the age now. A frame reads the clock once: the
// session and the engine take a time earlier than the last they saw
// for a step of the clock back, and two readings in one frame, handed
// to them out of order, would be one at every frame.
//
// It runs inside tview's draw, which holds the application's lock: it
// must not change the focus or show a page (both take the lock), so it
// only sets text and sizes.
func (u *UI) render(now time.Time) {
	for _, x := range u.boxes {
		x.st = x.S.StatusAt(now)
	}
	hosts, sts := u.rowOf()
	prompt, _ := model.Asked(hosts, sts, u.at)
	b := model.Total(sts)
	var left, right model.Line
	if f := u.front(); f != nil {
		b = f.st
		left, right = f.S.TitleFit(b, prompt, u.w, door.Width)
	} else {
		left, right = model.AllTitle(sts, u.boxes[0].S.Demo, prompt, u.w, door.Width)
	}
	door.SetText(u.title, door.Line(spread(left, right, u.w), u.Colour))
	if u.several() {
		door.SetText(u.row, door.Line(u.boxRow(), u.Colour))
	}
	door.SetText(u.tabs, door.Line(u.tabRow(b), u.Colour))
	v := u.top()
	// Only the refusal and help (over it or over any screen) are prose;
	// the other pages are labelled lines, which a wrap would break under
	// the labels: who am I and the box screen lay a failure's sentence on
	// rows themselves.
	u.page.SetWrap(v.Screen == model.ScreenRefused || v.Screen == model.ScreenStopHelp || v.Screen == model.ScreenHelp)
	crumbL, crumbR := u.crumbs(v, now)
	hidden := false
	if slices.Contains(onList, v.Screen) {
		crumbR = u.renderList(v.Screen)
		// No row, but a count of them: the filter hides every one.
		hidden = u.list.GetRowCount() == 0 && crumbR != nil
	}
	if u.atFirst() {
		// The tab row says where this is.
		crumbL = nil
	}
	if u.notice != nil {
		// What the : line said of what was typed, or why a tab did not
		// open or left the front, until the next key, an answer that
		// changes which tabs may be viewed, or a stop: whole, the right
		// side left out.
		crumbL, crumbR = u.notice, nil
	}
	door.SetText(u.crumb, door.Line(spread(crumbL, crumbR, u.w), u.Colour))
	foot := footers[v.Screen]
	stopped := slices.ContainsFunc(sts, func(b model.BoxStatus) bool { return b.Stop != model.Running })
	switch {
	case hidden && stopped:
		foot = "/ filter  r ask again  ? more  q quit"
	case hidden:
		foot = "/ filter  ? more  q quit"
	case v.Screen == model.ScreenRefused && u.front().S.CanPrint(v, 0):
		foot = "↑↓ scroll  r ask again  P print person line  ? keys  q quit"
	case slices.Contains(onList, v.Screen) && u.list.GetRowCount() == 0 && stopped:
		foot = "r ask again  ←→ a box  1 boxes  ? more  q quit"
	case slices.Contains(onList, v.Screen) && u.list.GetRowCount() == 0:
		foot = footers[model.ScreenOneBox]
	case slices.Contains(onList, v.Screen):
		foot = listFoot[v.Screen][[2]bool{u.target().Box != onAll, stopped}]
	case v.Screen == model.ScreenLogs:
		// Laid as the page below it is (LogsViewFit's size and clock).
		foot = logsFoot(u.front().S.LogsKeys(v.App, now, u.w, u.pageRows(), door.Width))
	}
	if u.atWay() {
		if foot = wayFoot[v.Screen]; v.Screen == model.ScreenRefused && u.front().S.CanPrint(v, 0) {
			foot = "r ask again  P print person line  esc to all  ? keys  q quit"
		}
	}
	if !b.CanAskAgain {
		foot = strings.Replace(foot, "  ctrl-r ask again", "", 1)
	}
	door.SetText(u.foot, door.Lit(foot))
	switch v.Screen {
	case model.ScreenApps:
		u.renderApps(now)
	case model.ScreenApp:
		u.renderApp(v, now)
	case model.ScreenRecord:
		u.renderRecord(v, now)
	case model.ScreenMe:
		door.SetText(u.page, door.Lines(u.front().S.MeViewFit(now, u.w, door.Width), u.Colour))
	case model.ScreenBox:
		door.SetText(u.page, door.Lines(u.front().S.BoxViewFit(now, u.w, door.Width), u.Colour))
	case model.ScreenBackups:
		door.SetText(u.page, door.Lines(u.front().S.BackupsViewFit(now, u.w, door.Width), u.Colour))
	case model.ScreenAlerts:
		door.SetText(u.page, door.Lines(u.front().S.BoxAlertsViewFit(now, u.w, door.Width), u.Colour))
	case model.ScreenRules, model.ScreenAppRules:
		door.SetText(u.page, door.Lines(u.front().S.RulesViewFit(v.App, now, u.w, door.Width), u.Colour))
	case model.ScreenMetrics:
		door.SetText(u.page, door.Lines(u.front().S.MetricsViewFit(v.App, v.Range, now, u.w, u.pageRows(), door.Width), u.Colour))
	case model.ScreenBoxMetrics:
		door.SetText(u.page, door.Lines(u.front().S.BoxMetricsViewFit(v.Range, now, u.w, u.pageRows(), door.Width), u.Colour))
	case model.ScreenLogs:
		door.SetText(u.page, door.Lines(u.front().S.LogsViewFit(v.App, now, u.w, u.pageRows(), door.Width, u.wrap), u.Colour))
	case model.ScreenOneBox:
		door.SetText(u.page, door.Lit(oneBoxFirst))
	case model.ScreenHelp:
		door.SetText(u.page, door.LitLines(hang(u.help(), u.w)))
	case model.ScreenStopHelp:
		door.SetText(u.page, door.LitLines(hang(stopHelp(u.several()), u.w)))
	case model.ScreenRefused:
		door.SetText(u.page, door.Lines(u.front().S.RefusedView(b), u.Colour))
	}
	if u.overlay != 0 {
		o, v := u.acted()
		title := map[int]string{1: "command", 2: "the box's answer"}[u.overlay]
		if u.front() == nil {
			// Two corners and a space inside each.
			title = o.S.Whose(title, u.w-4)
		}
		door.SetTitle(u.over.Box, title)
		// Made once per answer and mode: a large body made every frame
		// slow when it was indented and set again at each.
		body, at, have := o.S.Body(v)
		key := overKey{b: o, v: v, mode: u.overlay, at: at, n: len(body), w: u.w}
		if !have {
			key.none = o.S.NoAnswer(v)
		}
		if key != u.overKey {
			u.overKey = key
			door.SetText(u.over, door.Lines(o.S.Overlay(v, u.overlay == 2, u.w-2, door.Width, door.AsIs), u.Colour))
		}
		foot := "esc close  c command  y json"
		if o.S.CanPrint(v, u.overlay) {
			foot += "  P quit and print"
		}
		door.SetText(u.foot, door.Lit(foot+"  ↑↓ scroll"))
	}
	if name, _ := u.row2.GetFrontPage(); name == "prompt" {
		// The line takes every key typed but these: the screen's own
		// would be typed into it.
		door.SetText(u.foot, door.Lit(promptFooters[u.promptMode]))
	}
}

// promptFooters are the keys of the : line and the / filter while
// open, whole at 60 columns as the screens' footers are.
var promptFooters = map[rune]string{
	':': "enter run it  tab complete  esc close",
	'/': "enter keep the filter  esc clear it and close",
}

// overKey names what the overlay was last made of, and of which box:
// with no answer held, what it says of the read in place of one.
type overKey struct {
	b    *box
	v    model.View
	mode int
	at   time.Time
	n, w int
	none string
}

// spread puts left at the start and right at the end of a row w cells
// wide, cutting left first: the right side is the freshness word, or the
// apps' summary (in the longest of its forms that fits), cut only when
// it alone takes the whole row or more. The title's left side comes
// laid to fit (TitleFit).
func spread(left, right model.Line, w int) model.Line {
	right = right.Cut(max(w-1, 0), door.Width)
	room := w - right.Width(door.Width) - 1
	left = left.Cut(max(room, 0), door.Width)
	gap := max(w-left.Width(door.Width)-right.Width(door.Width), 1)
	out := append(model.Line{}, left...)
	out = append(out, model.Seg{T: termtext.From(strings.Repeat(" ", gap))})
	return append(out, right...)
}

// oneBoxFirst is all that a tab with no list shows under all, and what
// a : word of one box's says there. It names no box, app or state, so it
// is true whatever the boxes answer.
const oneBoxFirst = "←→ to one box first: this view is one box's"

func ownLine(s string) model.Line { return model.Line{{T: termtext.From(s)}} }

func (u *UI) crumbs(v model.View, now time.Time) (model.Line, model.Line) {
	switch v.Screen {
	case model.ScreenApps:
		return ownLine("apps"), u.front().S.AppsView(now, u.front().filter, u.sort, u.w, door.Width).Summary
	case model.ScreenApp:
		return ownLine("apps › " + v.App), u.front().S.Overview(v.App, now).AsOf
	case model.ScreenRecord:
		return ownLine("apps › " + v.App + " › deploy " + v.Version), u.front().S.RecordAsOf(v.App, v.Version, now)
	case model.ScreenMe:
		return ownLine("me"), u.front().S.MeAsOf(now)
	case model.ScreenBox:
		return ownLine("box"), u.front().S.BoxAsOf(now)
	case model.ScreenBackups:
		return ownLine("backups"), u.front().S.BackupsAsOf(now)
	case model.ScreenAlerts:
		return ownLine("alerts"), u.front().S.BoxAlertsAsOf(now)
	case model.ScreenRules:
		return ownLine("rules"), u.front().S.RulesAsOf("", now)
	case model.ScreenAppRules:
		return ownLine("apps › " + v.App + " › rules"), u.front().S.RulesAsOf(v.App, now)
	case model.ScreenMetrics:
		return ownLine("apps › " + v.App + " › metrics " + v.Range), u.front().S.MetricsAsOf(v.App, v.Range, now)
	case model.ScreenBoxMetrics:
		return ownLine("box › metrics " + v.Range), u.front().S.BoxMetricsAsOf(v.Range, now)
	case model.ScreenLogs:
		return ownLine("apps › " + v.App + " › logs"), u.front().S.LogsAsOf(v.App, now)
	case model.ScreenHelp, model.ScreenStopHelp:
		return ownLine("help"), ownLine("esc closes")
	case model.ScreenOneBox, model.ScreenBoxes, model.ScreenAllApps, model.ScreenAllAlerts, model.ScreenAllBackups:
		return nil, nil
	}
	if u.front().S.Answered() {
		return ownLine("stopped"), nil
	}
	return ownLine("first run"), nil
}

// footers are each screen's keys: at most six, then "? more", each
// footer whole at 60 columns, the smallest window
// (TestFootersWholeAtTheSmallest); a key left out is listed by ?.
var footers = map[model.Screen]string{
	model.ScreenApps:       "enter open  / filter  : go to  y json  c cmd  ? more  q quit",
	model.ScreenApp:        "enter record  g metrics  y json  c cmd  esc back  ? more",
	model.ScreenRecord:     "↑↓ scroll  w wrap  p previous  n next  esc back  ? more",
	model.ScreenMe:         "↑↓ scroll  y json  c command  ? more  q quit",
	model.ScreenBox:        "↑↓ scroll  g metrics  y json  c cmd  ? more  q quit",
	model.ScreenBackups:    "↑↓ scroll  y json  c command  ? more  q quit",
	model.ScreenAlerts:     "↑↓ scroll  y json  c command  ? more  q quit",
	model.ScreenRules:      "↑↓ scroll  y json  c command  ? more  q quit",
	model.ScreenAppRules:   "↑↓ scroll  y json  c command  esc back  ? more",
	model.ScreenMetrics:    "↑↓ scroll  t window  y json  c cmd  esc back  ? more",
	model.ScreenBoxMetrics: "↑↓ scroll  t window  y json  c cmd  esc back  ? more",
	model.ScreenLogs:       "↑↓ scroll  End follow  w wrap  c cmd  esc back  ? more",
	model.ScreenOneBox:     "←→ a box  1 boxes  : go to  ? more  q quit",
	model.ScreenBoxes:      "↑↓ pick a box  ? more  q quit",
	model.ScreenAllApps:    "↑↓ pick an app  / filter  ? more  q quit",
	model.ScreenHelp:       "↑↓ scroll  esc close  q quit",
	model.ScreenRefused:    "↑↓ scroll  r ask again  ? keys  q quit",
	model.ScreenStopHelp:   "↑↓ scroll  esc back  r ask again  q quit",
}

// wayFoot is the footer of each page that enter on a list under all opens,
// while esc goes back to that list.
var wayFoot = map[model.Screen]string{
	model.ScreenBox:     "↑↓ scroll  g metrics  y json  c cmd  esc to all  ? more",
	model.ScreenApps:    "enter open  / filter  y json  c cmd  esc to all  ? more",
	model.ScreenApp:     "enter record  g metrics  y json  c cmd  esc to all  ? more",
	model.ScreenAlerts:  "↑↓ scroll  y json  c command  esc to all  ? more",
	model.ScreenBackups: "↑↓ scroll  y json  c command  esc to all  ? more",
	model.ScreenRefused: "↑↓ scroll  r ask again  esc to all  ? keys  q quit",
}

// listFoot is the footer of each list under all, by whether a cursor is on
// it and whether a box is stopped, which r asks again.
var listFoot = map[model.Screen]map[[2]bool]string{
	model.ScreenBoxes: {
		{false, false}: footers[model.ScreenBoxes],
		{false, true}:  "↑↓ pick a box  r ask again  ? more  q quit",
		{true, false}:  "enter that box  ↑↓ move  c cmd  y json  ? more  q quit",
		{true, true}:   "enter that box  ↑↓ move  r ask again  ? more  q quit",
	},
	model.ScreenAllApps: {
		{false, false}: footers[model.ScreenAllApps],
		{false, true}:  "↑↓ pick an app  / filter  r ask again  ? more  q quit",
		{true, false}:  "enter open it on its box  ↑↓ move  / filter  ? more",
		{true, true}:   "enter open it on its box  ↑↓ move  r ask again  ? more",
	},
	model.ScreenAllAlerts: {
		{false, false}: "↑↓ pick an alert  ? more  q quit",
		{false, true}:  "↑↓ pick an alert  r ask again  ? more  q quit",
		{true, false}:  "enter go to its box  ↑↓ move  c cmd  y json  ? more",
		{true, true}:   "enter go to its box  ↑↓ move  r ask again  ? more",
	},
	model.ScreenAllBackups: {
		{false, false}: "↑↓ pick a box  ? more  q quit",
		{false, true}:  "↑↓ pick a box  r ask again  ? more  q quit",
		{true, false}:  "enter its backups  ↑↓ move  c cmd  y json  ? more",
		{true, true}:   "enter its backups  ↑↓ move  r ask again  ? more",
	},
}

// logsFoot is the logs screen's footer on a frame where its own keys
// act as k says: each of them listed only when it acts, so every form is
// the full footer (footers, k all true) with parts left out.
func logsFoot(k model.LogsKeysOn) string {
	var parts []string
	for _, p := range []struct {
		on   bool
		text string
	}{{k.Scroll, "↑↓ scroll"}, {k.Follow, "End follow"}, {k.Wrap, "w wrap"}} {
		if p.on {
			parts = append(parts, p.text)
		}
	}
	return strings.Join(append(parts, "c cmd", "esc back", "? more"), "  ")
}

func (u *UI) renderApps(now time.Time) {
	view := u.front().S.AppsView(now, u.front().filter, u.sort, u.w, door.Width)
	n := 4
	if u.h < 30 {
		n = 1
	}
	var strip []model.Line
	switch {
	case len(view.Rows) == 0 && view.Empty != nil:
		strip = []model.Line{view.Empty}
	case len(view.Strip) == 0 && view.AllWell != nil:
		strip = view.AllWell
	case len(view.Strip) > n && n == 1:
		more := ownLine(" · +" + strconv.Itoa(len(view.Strip)-1) + " more (/!ok)")
		room := u.w - more.Width(door.Width)
		if view.Strip[0][:view.StripLead[0]].Width(door.Width)+len("throttled:") > room {
			// Names told apart only by their tail read alike cut at their
			// end, and a reason cut shorter than its state's word says
			// nothing; the crumb still counts the rest.
			more, room = nil, u.w
		}
		strip = []model.Line{append(view.Strip[0].Cut(room, door.Width), more...)}
	case len(view.Strip) > n:
		strip = append(append([]model.Line{}, view.Strip[:n-1]...), ownLine("  +"+strconv.Itoa(len(view.Strip)-n+1)+" more (/!ok to list them)"))
	default:
		strip = view.Strip
	}
	if view.ListFailed != nil {
		strip = append([]model.Line{view.ListFailed}, strip...)
	}
	strip = u.withStop(strip)
	for i := range strip {
		strip[i] = strip[i].Cut(u.w, door.Width)
	}
	strip = append(strip, ownLine(strings.Repeat("─", u.w)))
	door.SetText(u.strip, door.Lines(strip, u.Colour))
	u.appsFlex.ResizeItem(u.strip, len(strip), 0)

	selName := ""
	if r, _ := u.apps.GetSelection(); r >= 1 && r-1 < len(u.front().appRows) {
		selName = u.front().appRows[r-1].Name
	}
	u.front().appRows = view.Rows
	u.apps.Clear()
	u.apps.SetCell(0, 0, door.Head(" "))
	col := 1
	for c := 0; c < model.NCols; c++ {
		if view.Widths[c] > 0 {
			u.apps.SetCell(0, col, door.Head(model.ColHeads[c]))
			col++
		}
	}
	sel := 1
	for i, r := range view.Rows {
		if r.Name == selName {
			sel = i + 1
		}
		u.apps.SetCell(i+1, 0, u.markCell(r.Mark))
		col := 1
		for c := 0; c < model.NCols; c++ {
			if view.Widths[c] == 0 {
				continue
			}
			cl := door.Cell(r.Cells[c])
			if c == model.ColState && r.Token == "failed" {
				cl = door.LineCell(r.StateLine(), u.Colour)
			}
			if r.Stale {
				cl.SetAttributes(tcell.AttrDim)
			}
			if c == model.ColState && u.Colour {
				cl.SetTextColor(colourOf(r.Mark.Class()))
			}
			u.apps.SetCell(i+1, col, cl)
			col++
		}
	}
	if len(view.Rows) > 0 {
		u.apps.Select(min(sel, len(view.Rows)), 0)
	}
}

// renderList draws the list s, one of onList, and gives its summary. A
// cursor stays on its Thing as the rows sort, and in view; when its row
// goes it goes too, and the list stays scrolled where it was. tview holds a
// table's end once every row has fitted, until its offset is set.
func (u *UI) renderList(s model.Screen) model.Line {
	ss := make([]*model.Session, len(u.boxes))
	for i, b := range u.boxes {
		ss[i] = b.S
	}
	_, sts := u.rowOf()
	var view model.AllView
	switch s {
	case model.ScreenAllApps:
		view = model.AllAppsPage(ss, sts, u.allFilter, u.w, door.Width)
	case model.ScreenAllAlerts:
		view = model.NewAllAlerts(ss, sts, u.w, door.Width)
	case model.ScreenAllBackups:
		view = model.NewAllBackups(ss, sts, u.w, door.Width)
	default:
		view = model.NewBoxesView(ss, sts, u.w, door.Width).AllView()
	}
	var above []model.Line
	for _, l := range []model.Line{view.NotAllShown, view.Empty} {
		if l != nil {
			above = append(above, model.Sentence(l, u.w, door.Width)...)
		}
	}
	door.SetText(u.above, door.Lines(above, u.Colour))
	u.listFlex.ResizeItem(u.above, len(above), 0)
	at := u.target()
	if !slices.ContainsFunc(view.Rows, func(r model.AllRow) bool { return r.Thing == at }) {
		u.list.SetSelectable(false, false)
	}
	u.list.SetOffset(u.list.GetOffset())
	if u.list.Clear(); len(view.Rows) == 0 {
		return view.Summary
	}
	// Two cells, the widest mark's, so the columns stay as marks change.
	u.list.SetCell(0, 0, door.Head("  "))
	for i, r := range view.Rows {
		u.list.SetCell(i+1, 0, door.LineCell(r.Mark, u.Colour).SetReference(r.Thing))
		if r.Thing == at {
			u.list.Select(i+1, 0)
		}
	}
	col := 1
	for c, w := range view.Widths {
		if w == 0 {
			continue
		}
		u.list.SetCell(0, col, door.Head(view.Heads[c]))
		for i, r := range view.Rows {
			u.list.SetCell(i+1, col, door.LineCell(r.Cells[c], u.Colour).SetReference(r.Old))
		}
		col++
	}
	return view.Summary
}

func (u *UI) markCell(m model.Mark) *tview.TableCell {
	c := door.Cell(termtext.From(m.Glyph()))
	if u.Colour {
		c.SetTextColor(colourOf(m.Class()))
	}
	return c
}

func colourOf(c model.Class) tcell.Color {
	switch c {
	case model.Bad, model.LoudBad:
		return tcell.ColorRed
	case model.Warn, model.LoudWarn:
		return tcell.ColorYellow
	case model.Good:
		return tcell.ColorGreen
	}
	return tcell.ColorDefault
}

func (u *UI) renderApp(v model.View, now time.Time) {
	view := u.front().S.Overview(v.App, now)
	fs := view.Fields
	if view.Note != nil {
		fs = view.Note
	}
	if view.Failed != nil {
		fs = append(model.Sentence(view.Failed, u.w, door.Width), fs...)
	}
	fs = u.withStop(fs)
	for i := range fs {
		fs[i] = fs[i].Cut(u.w, door.Width)
	}
	fs = fitRows(fs, u.headRows(), u.w)
	door.SetText(u.fields, door.Lines(fs, u.Colour))
	u.appFlex.ResizeItem(u.fields, len(fs), 0)
	// The cursor stays on its deploy, by version, as the apps table's
	// stays on its app by name: a new deploy lands above it.
	sel, _ := u.deploys.GetSelection()
	selVersion := ""
	if sel >= 1 && sel-1 < len(u.front().deployRows) {
		selVersion = u.front().deployRows[sel-1].Version
	}
	u.front().deployRows = view.Deploys
	u.deploys.Clear()
	if len(view.Deploys) == 0 {
		door.SetText(u.onDisk, door.Lit(""))
		return
	}
	door.SetText(u.onDisk, door.Line(spread(append(ownLine(strings.Repeat("─", 1)+" "), ownLine("DEPLOYS, newest first")...), view.OnDisk, u.w), u.Colour))
	wide, cells := model.DeployTable(view.Deploys, u.w, door.Width)
	u.deploys.SetCell(0, 0, door.Head(" "))
	for i, r := range view.Deploys {
		if r.Version == selVersion {
			sel = i + 1
		}
		u.deploys.SetCell(i+1, 0, u.markCell(r.Mark))
	}
	col := 1
	for c, h := range model.DeployCols {
		if wide[c] == 0 {
			continue
		}
		u.deploys.SetCell(0, col, door.Head(h))
		for i := range view.Deploys {
			u.deploys.SetCell(i+1, col, door.Cell(cells[i][c]))
		}
		col++
	}
	u.deploys.Select(min(max(sel, 1), len(view.Deploys)), 0)
}

func (u *UI) renderRecord(v model.View, now time.Time) {
	view := u.front().S.RecordView(v.App, v.Version, now)
	hd := view.Head
	if view.Note != nil {
		hd = view.Note
	}
	hd = u.withStop(hd)
	for i := range hd {
		hd[i] = hd[i].Cut(u.w, door.Width)
	}
	hd = fitRows(hd, u.headRows(), u.w)
	door.SetText(u.recHead, door.Lines(hd, u.Colour))
	u.recFlex.ResizeItem(u.recHead, len(hd), 0)
	title := model.Line{}
	if view.TailTitle != nil {
		title = append(ownLine("── "), view.TailTitle...).Cut(u.w, door.Width)
		title = append(title, ownLine(" "+strings.Repeat("─", max(u.w-title.Width(door.Width)-1, 0)))...)
	}
	door.SetText(u.recTailTitle, door.Line(title, u.Colour))
	tail := view.Tail
	if !u.wrap {
		// A line stays a line, cut at the window's edge as every other
		// line is, the cut marked.
		tail = make([]termtext.Text, len(view.Tail))
		for i, t := range view.Tail {
			tail[i] = termtext.From(model.Line{{T: t}}.Cut(u.w, door.Width).Text())
		}
	}
	door.SetText(u.tail, door.Texts(tail))
}

// fitRows keeps the lines that fit in rows, the room a screen gives
// its details above a table or a log tail. When some do not fit, the
// last row that shows says how many are not shown (that row's own line
// among them) and where they all are, in the colour the overlay's own
// cut is said in; a line cut at the width is already marked by its "…".
func fitRows(ls []model.Line, rows, w int) []model.Line {
	switch {
	case len(ls) <= rows:
		return ls
	case rows <= 0:
		return nil
	}
	n := len(ls) - rows + 1
	more := model.Line{{T: termtext.From("… " + strconv.Itoa(n) + " more lines: y shows the answer; then P prints it whole"), C: model.Warn}}
	return append(ls[:rows-1:rows-1], more.Cut(w, door.Width))
}

// withStop puts why every read stopped above a screen's lines, so the
// title bar's word has its reason on screen.
func (u *UI) withStop(ls []model.Line) []model.Line {
	if l := u.front().S.StopLine(); l != nil {
		return append([]model.Line{l}, ls...)
	}
	return ls
}

// hang lays each of help's entries (a name, two spaces or more, its
// words) that is wider than width on rows of its own, the words after
// the first row under the first's, so that no part of one reads as a
// new entry at the left edge. Prose, with no such column, is left for
// the page's own wrap.
func hang(text string, width int) string {
	var out []string
	for _, l := range strings.Split(text, "\n") {
		col := entryCol(l)
		if door.Width(termtext.From(l)) <= width || col < 0 || width-col < 20 {
			out = append(out, l)
			continue
		}
		indent := strings.Repeat(" ", door.Width(termtext.From(l[:col])))
		// Split at each space, so a run of them between words (the marks'
		// groups) stays a run on its row.
		row, words := l[:col], ""
		for _, w := range strings.Split(l[col:], " ") {
			if words != "" && door.Width(termtext.From(strings.TrimRight(row+words+" "+w, " "))) > width {
				out = append(out, strings.TrimRight(row+words, " "))
				row, words = indent, ""
			}
			if words == "" && w == "" {
				continue
			}
			if words != "" {
				words += " "
			}
			words += w
		}
		out = append(out, row+words)
	}
	return strings.Join(out, "\n")
}

// entryCol is where an entry's words begin, after its name and the run
// of two spaces or more that ends it; -1 for a line with none.
func entryCol(l string) int {
	name := strings.TrimLeft(l, " ")
	i := strings.Index(name, "  ")
	if i <= 0 {
		return -1
	}
	i += len(l) - len(name)
	for i < len(l) && l[i] == ' ' {
		i++
	}
	if i == len(l) {
		return -1
	}
	return i
}

// stopHelp is help over a stop screen: its keys, and those of help
// itself, which opens nothing of the box while every read of it is
// stopped.
func stopHelp(several bool) string {
	table, says := bindings, "Every read is stopped, so nothing opens from here: no view, no command or answer overlay, no : line."
	if several {
		table, says = keyTable(true), "Every read of this box is stopped, so nothing of it opens from here: no view, no command or answer overlay, no : line. ← and → leave this box."
	}
	return "KEYS OF THE SCREEN BELOW\n" + listKeys(table, model.ScreenRefused) + "\n\nKEYS HERE\n" + listKeys(table, model.ScreenStopHelp) + "\n\n" + says +
		" r asks again; once the box answers, about this key and this box, the screens come back."
}

// help is the help page: the keys of the screen below it, from the
// table they are bound from, then the views : takes, and the marks.
func (u *UI) help() string {
	below := model.ScreenApps
	if st := u.stack(); len(st) > 1 {
		below = st[len(st)-2].Screen
	}
	boxWord, allWord, boxes, under, front, more, first, list, oneBox, way := "", "", "", "title", "", "", "1 box", "", "", ""
	if u.several() {
		boxWord = "\n box <name>                   that box (its host, or enough of its start)\n all                          every box, a row each"
		allWord = " Under all, box and all give the list of boxes, apps every box's apps, alerts every box's alerts, backups every box's backups, and the views of one box, tabs 5 and 6 among them, are refused or say so: ←→ to one box first."
		boxes = "BOXES   every box found when motel started, on the row under the title, after all, the one in front in [ ]. After each its mark: " + model.RowWords() +
			". ‹+2 and +3› count boxes that do not fit, with the worst mark among them. A mark is reversed while an alert is new on its box, or on a box it counts, until a key is pressed on that box or on all. ← and → the stop before and after, from any screen; :box <name> a box by name, :all the list. The tab is kept where that box opens it, else apps, and apps when the box answered about another key. Each box keeps each tab's screens, and is read only for its mark while another box is in front\n"
		under, front = "boxes", " on the box in front, or on every box under all,"
		first, oneBox = "1 box, or 1 boxes under all", ". Under all, tabs 5 and 6 are one box's"
		way = ", but on the page enter opened from a list under all, esc goes back to that list: its footer says esc to all, and :apps is that box's list"
		list = `LIST    under all, tab 1 has a row for each box, with its mark as BOXES gives it, worst first. STATE how it answers; APPS how many you may view there; LOOK how many of them need a look, by the rule of its apps tab; ALERTS how many fire; AGE how long ago the box last answered; RELEASE the motel it runs, a long release cut with …; YOU your roles there. ? after a number or a release: it is old; + after ALERTS: there may be more; ? alone: not known; … still asking; — not read yet. stale: or whoami failed: before YOU: the roles as last read. ↓ or ↑ picks a row, and enter selects its box. Tab 2 has a row for each app of every box and tab 3 one for each alert, worst first; enter opens it on its box. not all shown: names the boxes that may have more than is here, and why; in part: some of it is not here. · held: silenced, or held back by the box, so it tells no one. ? after a mark or a word: it is old, as is a row marked ? alone with a ? after its word. SINCE ahead: the start is after this machine's clock. Tab 4 has a row for each box, by what it says of its own backups, worst first; enter opens its backups. BACKUPS is the box's verdict, or why there is none. ▲ where the box's own tab marks something; LOOK AT names it: the box, then the apps. FRESH how many of the apps in its backups have one under 3 hours old; OLDEST the oldest of them; AGE how long ago the box said so. healthy with none: a fresh answer with every app fresh, nothing marked and no warning. The mark is of the backups alone, and an alert about a backup can come up to 5 minutes after this tab shows it
`
		more = ", + when there may be more, as where a box's count is not known"
	}
	return "KEYS OF THE SCREEN BELOW\n" + listKeys(keyTable(u.several()), below) + `

VIEWS (type after :)
 apps                         the apps tab afresh: every app you may view
 status <app>                 one app's overview (also: app <app>)
 deploys <app> [<version>]    one app's deploys, or one record
 whoami                       who you are here (also: me)
 box                          what the box runs (viewers of the box)` + boxWord + `
 backups                      what the box says of its backups (viewers of the box)
 alerts                       what fires on the box, and its silences (viewers of the box)
 rules [<app>]                each rule the box alerts on, how close it is (no app: viewers of the box)
 metrics <app> [<window>]     one app's numbers over 1h (or 24h, 7d, 14d), drawn
 metrics                      the box's numbers, drawn; t another window (viewers of the box)
 logs <app>                   one app's own lines, followed (a logs grant on it)
 help                         this
whoami, box, backups, alerts and rules open their tab afresh, on its first screen, and metrics with no app the box tab, on the box's metrics over the box screen. A word with an app opens the apps tab, on the list, the app's screen and the view asked for.` + allWord + `

` + boxes + list + `TABS    ` + first + `  2 apps  3 alerts  4 backups  5 rules  6 me, on the row under the ` + under + `, the one in front in [ ]. A digit opens a tab as it was left; Tab and Shift-Tab the next and the previous you may view. A dim tab is for a viewer of the box. Each tab keeps its own screens: esc goes back inside the tab in front, and on its first screen does nothing` + way + `. An app's screens are in the apps tab, the box's metrics in the box tab` + oneBox + `
MARKS   ✖ broken now   ▲ look   ⟳ deploying   ? cannot tell   · nothing to show
AGE     how old each answer is, and on a row its numbers: its state can be newer, from the list of apps; "stale" until it is read again after the machine slept, and on a row after three missed reads or by a list that is old; "failed" on a row until its next answer. Where AGE does not fit, a ? after a number means stale: 14M?
ALERTS  first in the title bar, on every screen: how many fire` + front + ` that you may see (✖ 3 firing; ▲ when none is critical), reversed while one is new until a key, ? when the count is old or not known` + more + `. The terminal's bell rings once for a read that brings a new one, at most once a minute; MOTEL_BELL=off turns it off

These screens only read. Rolling back and adding silences arrive when the box offers them.
Backups are the box's own claim: look from a machine of your own with restic too.
Deploys come from CI; config and secrets from signed pushes; root's work is over ssh.`
}
