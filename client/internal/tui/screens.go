package tui

import (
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
	v := u.top()
	if u.front() == nil {
		u.renderAll(v, now)
		return
	}
	left, right := u.front().S.Title(now)
	if u.several() {
		right = u.signingNote(now, right)
		door.SetText(u.boxRow, door.Line(u.boxRowLine(now), u.Colour))
	}
	door.SetText(u.title, door.Line(bar(u.front().S.Mark(now), left, right, u.w), u.Colour))
	door.SetText(u.tabs, door.Line(u.tabRow(now), u.Colour))
	// Only the refusal and help (over it or over any screen) are prose;
	// the other pages are labelled lines, which a wrap would break under
	// the labels: who am I and the box screen lay a failure's sentence on
	// rows themselves.
	u.page.SetWrap(v.Screen == model.ScreenRefused || v.Screen == model.ScreenStopHelp || v.Screen == model.ScreenHelp)
	crumbL, crumbR := u.crumbs(v, now)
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
	switch {
	case v.Screen == model.ScreenRefused && u.front().S.CanPrint(v, 0):
		foot = "↑↓ scroll  r ask again  P print person line  ? keys  q quit"
	case v.Screen == model.ScreenLogs:
		// Laid as the page below it is (LogsViewFit's size and clock).
		foot = logsFoot(u.front().S.LogsKeys(v.App, now, u.w, u.pageRows(), door.Width))
	}
	if !u.front().S.Engine.CanAskAgain(now) {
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
	case model.ScreenHelp:
		door.SetText(u.page, door.LitLines(hang(u.help(), u.w)))
	case model.ScreenStopHelp:
		door.SetText(u.page, door.LitLines(hang(stopHelpOf(keyTable(u.several())), u.w)))
	case model.ScreenRefused:
		door.SetText(u.page, door.Lines(u.front().S.RefusedView(now), u.Colour))
	}
	if u.overlay != 0 {
		u.renderOverlay(u.front(), v, map[int]string{1: "command", 2: "the box's answer"}[u.overlay])
	}
	u.promptFoot()
}

// renderAll lays out all's own screens (all.go), and help over one: the
// title of every box, each tab's list of them, and c's or y's overlay of
// the row's box, which its title names.
func (u *UI) renderAll(v model.View, now time.Time) {
	left, right, mark := u.allTitle(now)
	door.SetText(u.title, door.Line(bar(mark, left, u.signingNote(now, right), u.w), u.Colour))
	door.SetText(u.boxRow, door.Line(u.boxRowLine(now), u.Colour))
	door.SetText(u.tabs, door.Line(u.tabRow(now), u.Colour))
	help := v.Screen == model.ScreenHelp
	u.page.SetWrap(help)
	crumbL, crumbR := model.Line(nil), u.allSummary(now)
	foot := allFoot
	if u.tab == model.ScreenApps {
		foot = allAppsFoot
		if u.allFilter != "" {
			crumbR = append(ownLine("/"+u.allFilter+" · "), crumbR...)
		}
	}
	if help {
		crumbL, crumbR, foot = ownLine("help"), ownLine("esc closes"), footers[model.ScreenHelp]
		door.SetText(u.page, door.LitLines(hang(u.help(), u.w)))
	} else {
		u.renderList(now)
	}
	if u.notice != nil {
		crumbL, crumbR = u.notice, nil
	}
	door.SetText(u.crumb, door.Line(spread(crumbL, crumbR, u.w), u.Colour))
	door.SetText(u.foot, door.Lit(foot))
	if b := u.overBox; u.overlay != 0 {
		u.renderOverlay(b, rowViews[u.tab], map[int]string{1: "command · " + b.S.Host, 2: b.S.Host + "'s answer"}[u.overlay])
	}
	u.promptFoot()
}

// renderOverlay lays out c's or y's overlay of b's v, under title.
func (u *UI) renderOverlay(b *box, v model.View, title string) {
	door.SetTitle(u.over.Box, title)
	// Made once per answer and mode: a large body made every frame
	// slow when it was indented and set again at each.
	body, at, have := b.S.Body(v)
	key := overKey{b: b, v: v, mode: u.overlay, at: at, n: len(body), w: u.w, shut: b.S.ShutSays(v), all: u.all}
	if !have {
		key.none = b.S.NoAnswer(v)
	}
	if key != u.overKey {
		u.overKey = key
		overlay := b.S.Overlay
		if u.all {
			overlay = b.S.RowOverlay
		}
		door.SetText(u.over, door.Lines(overlay(v, u.overlay == 2, u.w-2, door.Width, door.AsIs), u.Colour))
	}
	foot := "esc close  c command  y json"
	if b.S.CanPrint(v, u.overlay) {
		foot += "  P quit and print"
	}
	door.SetText(u.foot, door.Lit(foot+"  ↑↓ scroll"))
}

// promptFoot is the footer while the : line or the / filter is open.
func (u *UI) promptFoot() {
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
// with no answer held, what it says of the read in place of one; all,
// that it was a row's of all's (RowOverlay).
type overKey struct {
	b    *box
	v    model.View
	mode int
	at   time.Time
	n, w int
	none string
	shut string
	all  bool
}

// spread puts left at the start and right at the end of a row w cells
// wide, cutting left first: the right side is the freshness word, or the
// apps' summary, cut only when it alone takes the whole row or more
// (the summary of hundreds of apps at 60 columns).
func spread(left, right model.Line, w int) model.Line {
	right = right.Cut(max(w-1, 0), door.Width)
	room := w - right.Width(door.Width) - 1
	left = left.Cut(max(room, 0), door.Width)
	gap := max(w-left.Width(door.Width)-right.Width(door.Width), 1)
	out := append(model.Line{}, left...)
	out = append(out, model.Seg{T: termtext.From(strings.Repeat(" ", gap))})
	return append(out, right...)
}

// markKeeps is the least of the left side the mark's long form leaves
// beside it, in cells: `motel` and most of the host.
const markKeeps = 24

// bar is the title bar: the mark of what fires first, then the left
// side, and the freshness word at the end, which is never cut for the
// mark. The mark's long form is taken when the left side keeps
// markKeeps cells beside it, else the first of the short, the tiny and
// the glyph alone that fits; beside the longest freshness words at 60
// columns only the tiny form or the glyph does, and the mark then
// stands alone before the word.
func bar(m model.MarkForms, left, right model.Line, w int) model.Line {
	if m.Empty() {
		return spread(left, right, w)
	}
	cells := func(l model.Line) int { return l.Width(door.Width) }
	right = right.Cut(max(w-1, 0), door.Width)
	room := w - 1 - cells(right)
	sep := ownLine(" · ")
	var mark model.Line
	for i, f := range []model.Line{m.Long, m.Short, m.Tiny, m.Glyph} {
		if f == nil {
			continue
		}
		need := cells(f)
		if i == 0 {
			need += cells(sep) + markKeeps
		}
		if need <= room {
			mark = f
			break
		}
	}
	switch {
	case mark == nil:
		return spread(left, right, w)
	case cells(mark)+cells(sep)+len("motel") > room:
		return spread(mark, right, w)
	}
	return spread(append(append(append(model.Line{}, mark...), sep...), left...), right, w)
}

func ownLine(s string) model.Line { return model.Line{{T: termtext.From(s)}} }

func (u *UI) crumbs(v model.View, now time.Time) (model.Line, model.Line) {
	switch v.Screen {
	case model.ScreenApps:
		return ownLine("apps"), u.front().S.AppsView(now, u.front().filter, u.sort, u.w).Summary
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
	model.ScreenHelp:       "↑↓ scroll  esc close  q quit",
	model.ScreenRefused:    "↑↓ scroll  r ask again  ? keys  q quit",
	model.ScreenStopHelp:   "↑↓ scroll  esc back  r ask again  q quit",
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

// The apps table's columns, dropped in this order when the screen is
// too narrow: AGE first, each row's age then going in its STATE cell,
// then P95, 5xx, OF CAP and MEM. NAME, STATE, VERSION and LAST DEPLOY
// stay, but that two long names shown longer to be told apart (the
// model's shownNames) may take VERSION's and LAST DEPLOY's room: only
// STATE is kept beside them.
var dropOrder = []int{model.ColAge, model.ColP95, model.Col5xx, model.ColOfCap, model.ColMem}

func (u *UI) renderApps(now time.Time) {
	view := u.front().S.AppsView(now, u.front().filter, u.sort, u.w)
	n := 4
	if u.h < 30 {
		n = 1
	}
	var strip []model.Line
	switch {
	case len(view.Rows) == 0 && view.Empty != nil:
		strip = []model.Line{view.Empty}
	case len(view.Strip) == 0 && view.AllWell != nil:
		strip = []model.Line{view.AllWell}
	case len(view.Strip) > n && n == 1:
		strip = []model.Line{append(view.Strip[0], ownLine(" · +"+strconv.Itoa(len(view.Strip)-1)+" more (/!ok)")...)}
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

	// Each column's width, then the columns that fit.
	var wd [model.NCols]int
	for c := range wd {
		wd[c] = len([]rune(model.ColHeads[c]))
		for _, r := range view.Rows {
			wd[c] = max(wd[c], door.Width(r.Cells[c]))
		}
	}
	keep := map[int]bool{}
	total := 2
	for c := range wd {
		keep[c] = true
		total += wd[c] + 1
	}
	for _, c := range dropOrder {
		if total <= u.w {
			break
		}
		keep[c], total = false, total-wd[c]-1
		if c == model.ColAge {
			// Every value shows its age: STATE takes it, and widens.
			aged := wd[model.ColState]
			for _, r := range view.Rows {
				aged = max(aged, door.Width(r.StateAged))
			}
			total, wd[model.ColState] = total+aged-wd[model.ColState], aged
		}
	}
	selName := ""
	if r, _ := u.apps.GetSelection(); r >= 1 && r-1 < len(u.appRows) {
		selName = u.appRows[r-1].Name
	}
	u.appRows = view.Rows
	u.apps.Clear()
	u.apps.SetCell(0, 0, door.Head(" "))
	col := 1
	for c := 0; c < model.NCols; c++ {
		if keep[c] {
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
			if !keep[c] {
				continue
			}
			t := r.Cells[c]
			if c == model.ColState && !keep[model.ColAge] {
				t = r.StateAged
			}
			cl := door.Cell(t)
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
	if sel >= 1 && sel-1 < len(u.deployRows) {
		selVersion = u.deployRows[sel-1].Version
	}
	u.deployRows = view.Deploys
	u.deploys.Clear()
	if len(view.Deploys) == 0 {
		door.SetText(u.onDisk, door.Lit(""))
		return
	}
	door.SetText(u.onDisk, door.Line(spread(append(ownLine(strings.Repeat("─", 1)+" "), ownLine("DEPLOYS, newest first")...), view.OnDisk, u.w), u.Colour))
	u.deploys.SetCell(0, 0, door.Head(" "))
	for c, h := range model.DeployCols {
		u.deploys.SetCell(0, c+1, door.Head(h))
	}
	for i, r := range view.Deploys {
		if r.Version == selVersion {
			sel = i + 1
		}
		u.deploys.SetCell(i+1, 0, u.markCell(r.Mark))
		for c, t := range r.Cells {
			u.deploys.SetCell(i+1, c+1, door.Cell(t))
		}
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

// headRows is the most rows the lines above a screen's table take: half
// the window, less the row of boxes in a run of several, so the table
// keeps the rows it has with one box.
func (u *UI) headRows() int { return u.h/2 - (u.h - 4 - u.pageRows()) }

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

// stopHelp is help over a stop screen in a run of one box: its keys,
// and those of help itself, which opens nothing while every read is
// stopped.
func stopHelp() string { return stopHelpOf(bindings) }

// stopHelpOf is help over a stop screen, its keys from table.
func stopHelpOf(table []binding) string {
	return "KEYS OF THE SCREEN BELOW\n" + listKeys(table, model.ScreenRefused) + "\n\nKEYS HERE\n" + listKeys(table, model.ScreenStopHelp) + `

Every read is stopped, so nothing opens from here: no view, no command or answer overlay, no : line. r asks again; once the box answers, about this key and this box, the screens come back.`
}

// help is the help page: the keys of the screen below it, from the
// table they are bound from, then the views : takes, and the marks.
func (u *UI) help() string {
	below := model.ScreenApps
	if st := u.stack(); len(st) > 1 {
		below = st[len(st)-2].Screen
	}
	boxWord, boxes, tabsAt := "", "", "under the title"
	if u.several() {
		boxWord = "\n box <name>                   another box of this run in front, the tab kept; a leading part of its name will do" +
			"\n all                          all in front, the tab kept" +
			"\n boxes                        all in front, on the boxes list"
		boxes = "\nBOXES   all, then every box of the repository, on the row under the title, the one in front in [ ], and ✖ or ▲ after a box that needs a look. ← and → the one before and after, round the row, from any screen; each box keeps each tab's screens, and is read for that row alone while it is not in front, with its backups or rules while all's tab 4 or 5 is. Under all the apps and alerts tabs merge every box's, a row an app or an alert naming its box, its own trouble first, then by name; each other tab's first screen is a row a box, trouble first. enter, c, y and P take the box of the row the cursor is on (enter puts it in front, and on the apps tab opens the row's app there), / filters the apps of every box, ctrl-r asks every box again, and the other keys of a box do nothing; a : word that takes an app, or metrics alone, says ←→ to one box first"
		tabsAt = "under the boxes"
	}
	return "KEYS OF THE SCREEN BELOW\n" + listKeys(u.keys(), below) + `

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
whoami, box, backups, alerts and rules open their tab afresh, on its first screen, and metrics with no app the box tab, on the box's metrics over the box screen. A word with an app opens the apps tab, on the list, the app's screen and the view asked for.
` + boxes + `
TABS    1 box  2 apps  3 alerts  4 backups  5 rules  6 me, on the row ` + tabsAt + `, the one in front in [ ]. A digit opens a tab as it was left; Tab and Shift-Tab the next and the previous you may view. A dim tab is for a viewer of the box. Each tab keeps its own screens: esc goes back inside the tab in front, and on its first screen does nothing. An app's screens are in the apps tab, the box's metrics in the box tab
MARKS   ✖ broken now   ▲ look   ⟳ deploying   ? cannot tell   · nothing to show
AGE     how old each answer is; "stale" until it is read again after the machine slept, and on a row after three missed reads
ALERTS  first in the title bar, on every screen: how many fire that you may see (✖ 3 firing; ▲ when none is critical), reversed while one is new until a key, ? when the count is old or not known. The terminal's bell rings once for a read that brings a new one, at most once a minute; MOTEL_BELL=off turns it off

These screens only read. Rolling back and adding silences arrive when the box offers them.
Backups are the box's own claim: look from a machine of your own with restic too.
Deploys come from CI; config and secrets from signed pushes; root's work is over ssh.`
}
