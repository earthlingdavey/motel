// Package tui is the screens `motel` alone opens: k9s-style, over the
// model. It sees the box only through model, which reads it only
// through the Client it is given, and it hands tview no text but through
// boxtext.go. It acts on nothing: every screen reads.
package tui

import (
	"slices"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/smallhoursorg/motel/client/internal/termtext"
	"github.com/smallhoursorg/motel/client/internal/tui/door"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// The smallest screen the TUI lays out; below it, it says what it
// needs.
const (
	minW, minH = 60, 16
)

// pageRows is the page's height in the window: the title, the row of
// boxes in a run of several, the tab row, the crumb's row and the footer
// take the rest.
func (u *UI) pageRows() int {
	if u.several() {
		return u.h - 5
	}
	return u.h - 4
}

// UI is the screens. Its fields are touched only on tview's event
// goroutine, but boxes, which newUI sets and nothing writes after: every
// box of a run is known at its start, and the tick reads the list.
type UI struct {
	App *tview.Application
	// boxes are the run's boxes (box.go), set by newUI and never
	// written after; at is the index of the one in front, or the last
	// in front while all is (several boxes alone).
	boxes []*box
	at    int
	all   bool
	// allPlaces are all's tabs, as a box's places are its tabs (all.go).
	allPlaces map[model.Screen]*place
	// Colour is false with NO_COLOR or a terminal without colour:
	// every meaning is still carried by a mark or a word.
	Colour bool
	// Print is what to print below the prompt once the TUI ends (P), as
	// the command's --json prints it; Shown, the box's answer indented
	// and made safe, for a stdout that is a terminal ("" when P printed
	// only the client's words).
	Print, Shown string

	// tab is the tab in front; each box keeps each tab's place.
	tab     model.Screen
	overlay int // 0 none, 1 command, 2 JSON
	sort    int
	wrap    bool
	w, h    int
	// inFront is the view show last put in front, inFrontBox its box
	// (nil on all's own screens), inFrontPlace its tab's place (nil for
	// all's lists, which keep no scroll) and inFrontAt its place in the
	// tab's stack: where it was scrolled is kept there as it leaves, so
	// c, y, ?, the : line, a return to it and a change of tab and back
	// keep it, and a view opened afresh starts at the top.
	inFront      model.View
	inFrontBox   *box
	inFrontPlace *place
	inFrontAt    int
	// notice is what the : line said of what was typed, or why a tab
	// did not open or left the front (shutSays), shown in the crumb's
	// place until the next key, an answer that changes which tabs may be
	// viewed (roles), or a stop of the box in front (closeLine).
	notice model.Line
	// overKey is what the overlay was last made of.
	overKey overKey
	// ended is closed once the event loop has ended.
	ended    chan struct{}
	panicked atomic.Pointer[panicked]

	root, body                  *tview.Pages
	title, tabs, crumb, foot    *tview.TextView
	prompt                      *tview.InputField
	row2                        *tview.Pages
	strip                       *tview.TextView
	apps                        *tview.Table
	appsFlex, appFlex, recFlex  *tview.Flex
	fields, onDisk              *tview.TextView
	deploys                     *tview.Table
	recHead, recTailTitle, tail *tview.TextView
	page, over                  *tview.TextView
	appRows                     []model.AppRow
	deployRows                  []model.DeployRow
	promptMode                  rune
	// metricsRange is the window the metrics screen last showed: g
	// opens it again.
	metricsRange string
	// Bell rings the terminal's bell for a read that brings a new alert
	// (Session.Ring): on unless MOTEL_BELL=off.
	Bell bool
	// boxRow is the row of boxes, in a run of several; boxList the
	// lists under all, listOrder the boxes in the order last drawn, and
	// listing says renderList, not a key, moves its cursor.
	boxRow    *tview.TextView
	boxList   *tview.Table
	listOrder []*box
	listing   bool
}

func textView() *tview.TextView {
	return tview.NewTextView().SetDynamicColors(true).SetWrap(false)
}

// New builds the screens over s, with no client to read it: for a
// caller that makes the reads itself (the cli's TestHostileThroughTheClient).
func New(s *model.Session, colour bool, start model.View) *UI {
	return newUI([]*box{boxOf(Options{Session: s})}, colour, start)
}

// newUI builds the screens over boxes, opening on start: a tab's first
// screen in its tab, any other view in the apps tab. An app's screen
// opens with the apps list under it, so esc goes back to the list, as
// the footer says, and an app granted later is reached from there.
// Several boxes open on all, on start's tab (Prime's: the box tab);
// each box opens on its apps list, and is read for the row alone until
// it is in front.
func newUI(boxes []*box, colour bool, start model.View) *UI {
	door.TerminalColours()
	u := &UI{App: tview.NewApplication(), boxes: boxes, all: len(boxes) > 1, allPlaces: newPlaces(), Colour: colour, tab: model.ScreenApps, ended: make(chan struct{})}
	if tabAt(start.Screen) >= 0 {
		u.tab = start.Screen
	}
	if tabAt(start.Screen) < 0 {
		p := boxes[0].places[model.ScreenApps]
		p.stack = append(p.stack, start)
	}
	u.title, u.boxRow, u.tabs, u.crumb, u.foot = textView(), textView(), textView(), textView(), textView()
	u.prompt = tview.NewInputField().SetFieldStyle(tcell.StyleDefault).SetLabelStyle(tcell.StyleDefault).
		SetAutocompleteUseTags(false)
	u.prompt.SetAutocompleteStyles(tcell.ColorDefault, tcell.StyleDefault, tcell.StyleDefault.Reverse(true))
	door.SetCompletions(u.prompt, u.complete)
	u.prompt.SetChangedFunc(func(string) {
		if u.promptMode == '/' {
			u.front().filter = door.Typed(u.prompt)
		}
	})
	u.prompt.SetDoneFunc(u.promptDone)
	u.row2 = tview.NewPages().AddPage("crumb", u.crumb, true, true).AddPage("prompt", u.prompt, true, false)

	selected := tcell.StyleDefault.Reverse(true)
	u.strip = textView()
	u.apps = door.Table(selected)
	u.apps.SetSelectedFunc(func(r, _ int) { u.openApp(r) })
	u.appsFlex = tview.NewFlex().SetDirection(tview.FlexRow).AddItem(u.strip, 1, 0, false).AddItem(u.apps, 0, 1, true)

	u.fields, u.onDisk = textView(), textView()
	u.deploys = door.Table(selected)
	u.deploys.SetSelectedFunc(func(r, _ int) {
		if r >= 1 && r-1 < len(u.deployRows) {
			u.open(model.View{Screen: model.ScreenRecord, App: u.top().App, Version: u.deployRows[r-1].Version})
		}
	})
	u.appFlex = tview.NewFlex().SetDirection(tview.FlexRow).AddItem(u.fields, 1, 0, false).
		AddItem(u.onDisk, 1, 0, false).AddItem(u.deploys, 0, 1, true)

	u.recHead, u.recTailTitle, u.tail = textView(), textView(), textView()
	u.recFlex = tview.NewFlex().SetDirection(tview.FlexRow).AddItem(u.recHead, 1, 0, false).
		AddItem(u.recTailTitle, 1, 0, false).AddItem(u.tail, 0, 1, true)

	u.boxList = door.Table(selected)
	u.boxList.SetSelectionChangedFunc(func(r, _ int) {
		if u.all && !u.listing && r >= 1 && r-1 < len(u.listOrder) {
			u.here().sel = u.listOrder[r-1]
		}
	})

	u.page, u.over = textView(), textView()
	u.page.SetWrap(true).SetWordWrap(true)
	u.over.SetBorder(true)
	u.body = tview.NewPages().
		AddPage("apps", u.appsFlex, true, false).AddPage("app", u.appFlex, true, false).
		AddPage("record", u.recFlex, true, false).AddPage("page", u.page, true, false).AddPage("boxes", u.boxList, true, false)
	frame := tview.NewFlex().SetDirection(tview.FlexRow).AddItem(u.title, 1, 0, false)
	// The overlay leaves the title, the row of boxes, the tab row and the
	// crumb's row in sight.
	over := tview.NewFlex().SetDirection(tview.FlexRow)
	if u.several() {
		frame.AddItem(u.boxRow, 1, 0, false)
		over.AddItem(nil, 4, 0, false)
	} else {
		over.AddItem(nil, 3, 0, false)
	}
	frame.AddItem(u.tabs, 1, 0, false).AddItem(u.row2, 1, 0, false).AddItem(u.body, 0, 1, true).AddItem(u.foot, 1, 0, false)
	u.root = tview.NewPages().AddPage("frame", frame, true, true).
		AddPage("overlay", over.AddItem(u.over, 0, 1, true).AddItem(nil, 1, 0, false), true, false)
	u.App.SetRoot(u.root, true).SetInputCapture(u.key)
	u.App.SetBeforeDrawFunc(func(scr tcell.Screen) bool {
		u.w, u.h = scr.Size()
		now := u.now()
		// The bell owed, at the frame that shows its mark, or says the
		// window is too small for it: taken whether or not it rings, so
		// its floor counts the same with it off. A lone BEL written by
		// tcell, outside the frame's own bytes. One bell for every box,
		// and one floor: no box's is taken within RingFloor of the last
		// any box rang, so each waits, owed, for the floor to end.
		defer func() {
			var last time.Time
			for _, b := range u.boxes {
				if at := b.S.RangAt(now); at.After(last) {
					last = at
				}
			}
			if !last.IsZero() && now.Sub(last) < model.RingFloor {
				return
			}
			ring := false
			for _, b := range u.boxes {
				ring = b.S.Ring(now) || ring
			}
			if ring && u.Bell {
				_ = scr.Beep()
			}
		}()
		if u.w < minW || u.h < minH {
			// Below this nothing lays out; say what is needed instead.
			door.PrintAt(scr, 0, 0, u.w, "window too small: the screen needs "+itoa(minW)+"x"+itoa(minH)+
				", this one is "+itoa(u.w)+"x"+itoa(u.h)+". q quits.")
			return true
		}
		u.render(now)
		return false
	})
	u.show()
	u.stopped()
	return u
}

func itoa(n int) string { return strconv.Itoa(n) }

func (u *UI) top() model.View { st := u.stack(); return st[len(st)-1] }

// now is the run's clock, every box's.
func (u *UI) now() time.Time { return u.boxes[0].S.Now() }

// open pushes a view in the tab in front and shows it.
func (u *UI) open(v model.View) {
	if v == u.top() {
		return
	}
	u.here().stack = append(u.here().stack, v)
	u.overlay = 0
	u.show()
}

// cut leaves the bottom n views of p's stack, a place of what the row
// of boxes has in front, as esc leaves each view above them: a record's
// read is not wanted. Under all, n of 1 or none leaves no box's view.
func (u *UI) cut(p *place, n int) {
	b := p.of
	if !u.all {
		b = u.boxes[u.at]
	}
	for i := len(p.stack) - 1; i >= n; i-- {
		if v := p.stack[i]; v.Screen == model.ScreenRecord && b != nil {
			b.S.Engine.Drop(model.Job{Kind: model.KDeploy, App: v.App, Version: v.Version})
		}
		delete(p.scrolls, i)
	}
	p.stack = p.stack[:n]
	if n <= 1 {
		p.of = nil
	}
}

// back is esc: an overlay closes, a prompt closes, or one screen goes
// back in the tab in front. It never quits and never changes the tab.
func (u *UI) back() {
	switch {
	case u.overlay != 0:
		u.overlay = 0
	case len(u.stack()) > 1:
		v := u.top()
		u.cut(u.here(), len(u.stack())-1)
		if b := u.top(); v.Screen == model.ScreenRecord && b.Screen == model.ScreenApp && b.App == v.App {
			// The cursor goes to the record left. d and the : line open
			// the record with its app's screen, never drawn between: the
			// table may still hold another app's rows and cursor.
			// renderApp keeps it on these rows' version.
			rows := u.front().S.Overview(v.App, u.now()).Deploys
			if i := deployRow(rows, v.Version); i >= 0 {
				u.deployRows = rows
				u.deploys.Select(i+1, 0)
			}
		}
	}
	u.show()
}

// show puts the top view's page in front, and tells the engines what to
// read for it: the box it is of reads it, every other is at the back
// (toBack).
func (u *UI) show() {
	b, v, now := u.front(), u.top(), u.now()
	p := u.here()
	for _, x := range u.boxes {
		x.S.Engine.AtPace(u.all, now)
		switch {
		case x == b && x.back:
			x.back = false
			x.S.Engine.Back(false, now)
		case x != b && !x.back:
			x.toBack(now)
		}
	}
	// Kept while the view left in front is still at its place (a : word
	// cut its tab and put it back, as :metrics puts the box screen back);
	// pruned with the views no longer at theirs. Only the tab in front's
	// stack changes under a kept scroll: a : word that opens another tab
	// cuts that tab's.
	if slices.Contains(paged, u.inFront.Screen) && u.inFrontPlace != nil {
		row, _ := u.page.GetScrollOffset()
		u.inFrontPlace.scrolls[u.inFrontAt] = scrolled{u.inFront, u.inFrontBox, row}
	}
	for d, s := range p.scrolls {
		if d >= len(p.stack) || p.stack[d] != s.v || s.of != b {
			delete(p.scrolls, d)
		}
	}
	scroll := p.scrolls[len(u.stack())-1].row
	focus := ""
	page := v.Screen
	if b == nil && page != model.ScreenHelp {
		page = -1
	}
	switch page {
	case -1:
		u.body.SwitchToPage("boxes")
		u.App.SetFocus(u.boxList)
	case model.ScreenApps:
		u.body.SwitchToPage("apps")
		u.App.SetFocus(u.apps)
	case model.ScreenApp:
		focus = v.App
		u.body.SwitchToPage("app")
		u.App.SetFocus(u.deploys)
	case model.ScreenMetrics:
		// The app's status goes on being read: its deploys are the
		// plots' marks.
		focus = v.App
		u.body.SwitchToPage("page")
		u.page.ScrollTo(scroll, 0)
		u.App.SetFocus(u.page)
	case model.ScreenLogs:
		// The page holds the rows that fit, and the screen scrolls its
		// lines itself (keys.go): the page never scrolls.
		u.body.SwitchToPage("page")
		u.page.ScrollToBeginning()
		u.App.SetFocus(u.page)
	case model.ScreenRecord:
		focus = v.App
		if v != u.inFront || p != u.inFrontPlace || b != u.inFrontBox {
			// Opened, not shown again for an overlay or the : line: read
			// again, since the box may have rewritten it.
			b.S.Engine.Once(model.Job{Kind: model.KDeploy, App: v.App, Version: v.Version}, now)
		}
		u.body.SwitchToPage("record")
		u.tail.ScrollToBeginning()
		u.App.SetFocus(u.tail)
	default:
		u.body.SwitchToPage("page")
		u.page.ScrollTo(scroll, 0)
		u.App.SetFocus(u.page)
	}
	u.inFront, u.inFrontBox, u.inFrontPlace, u.inFrontAt = v, b, p, len(u.stack())-1
	u.allReads(now)
	if b == nil {
		if page == -1 {
			u.inFrontPlace = nil
		}
		u.showOverlay()
		return
	}
	if focus != b.lastFocused {
		b.S.Engine.Focus(focus, now)
		b.lastFocused = focus
	}
	b.S.Engine.BoxOpen(v.Screen == model.ScreenBox, now)
	b.S.Engine.BackupsOpen(v.Screen == model.ScreenBackups || v.Screen == model.ScreenBox, now)
	alerts := ""
	if v.Screen == model.ScreenApp {
		alerts = v.App
	}
	b.S.Engine.AlertsOpen(alerts, now)
	switch v.Screen {
	case model.ScreenMetrics:
		b.S.Engine.SeriesOpen(v.App, v.Range, now)
	case model.ScreenBoxMetrics:
		b.S.Engine.BoxSeriesOpen(v.Range, now)
	default:
		b.S.Engine.SeriesOpen("", "", now)
	}
	b.S.Engine.BoxAlertsOpen(v.Screen == model.ScreenAlerts || v.Screen == model.ScreenBox, now)
	b.S.Engine.BoxRulesOpen(v.Screen == model.ScreenRules, now)
	rules := ""
	if v.Screen == model.ScreenAppRules {
		rules = v.App
	}
	b.S.Engine.RulesOpen(rules, now)
	b.S.Engine.MeOpen(v.Screen == model.ScreenMe, now)
	logs := ""
	if v.Screen == model.ScreenLogs {
		logs = v.App
	}
	b.S.LogsShown(logs, now)
	u.showOverlay()
}

// showOverlay shows c's or y's overlay when one is open, and hides it
// when none is.
func (u *UI) showOverlay() {
	if u.overlay != 0 {
		u.root.ShowPage("overlay")
		u.over.ScrollToBeginning()
		u.App.SetFocus(u.over)
	} else {
		u.root.HidePage("overlay")
	}
}

// key is every key pressed, before any widget: what it means is the
// same on every screen, but for the screen's own keys.
func (u *UI) key(ev *tcell.EventKey) *tcell.EventKey {
	now := u.now()
	// The person is there for every box: none pauses while keys are
	// pressed. What is seen is the box in front's.
	for _, b := range u.boxes {
		b.S.Engine.Touch(now)
	}
	// Any key sees what arrived a second or more before it, the one that
	// resumes from PAUSED among them; on all's own screens, every box's.
	for _, b := range u.boxes {
		if f := u.front(); f == b || f == nil {
			b.S.Seen(now)
		}
	}
	u.notice = nil
	if ev.Key() == tcell.KeyCtrlC {
		return ev // tview's own: it quits from inside its event loop
	}
	if u.App.GetFocus() == u.prompt {
		// Enter runs what is typed, exactly: a completion is taken with
		// Tab only, so an open list cannot replace what Enter runs.
		if ev.Key() == tcell.KeyEnter {
			u.promptDone(tcell.KeyEnter)
			return nil
		}
		return ev
	}
	// Only the keys the table binds for this screen do anything: help
	// is written from the same table.
	v := u.top()
	for _, b := range u.keys() {
		if b.works(v.Screen, u.overlay != 0) && b.match(ev) {
			out := b.do(u, v, ev)
			u.stopped()
			return out
		}
	}
	return nil
}

// openNewest is d: the app's screen, and its newest deploy's record
// when that failed.
func (u *UI) openNewest() {
	if row, _ := u.apps.GetSelection(); row >= 1 && row-1 < len(u.appRows) {
		a := u.appRows[row-1]
		u.open(model.View{Screen: model.ScreenApp, App: a.Name})
		if a.Failed != "" {
			u.open(model.View{Screen: model.ScreenRecord, App: a.Name, Version: a.Failed})
		}
	}
}

// printAndQuit is P: what there is to print of b's v, printed once the
// screen is gone; nothing where there is nothing.
func (u *UI) printAndQuit(b *box, v model.View) {
	if p, ok := b.S.Printable(v, u.overlay); ok {
		u.Print = string(p)
		u.Shown, _ = b.S.PrintShown(v, u.overlay)
		u.App.Stop()
	}
}

// retry is r on a stop screen: the token forgotten, then one whoami.
// Forgotten first: Retry wakes the reads, and the whoami must not go
// out with the refused token; held to one in RetryEvery.
func (u *UI) retry() {
	b := u.front()
	if now := u.now(); b.S.Engine.RetryReady(now) {
		if b.Resign != nil {
			b.Resign()
		}
		b.S.Engine.Retry(now)
	}
}

// shown is the reads behind what v shows, for ctrl-r: the list and every
// app's row; an app's status; a record, and the status beside it;
// whoami; the box, its backups and its alerts (the box screen has a
// line of each); the backups; the alerts; the rules, the box's or an
// app's; an app's series over the window shown, and its status; an
// app's lines, or whoami without a logs grant on it (who you are is then
// what the screen shows); nothing on help.
func (u *UI) shown(v model.View) []model.Job {
	st := func(a string) model.Job { return model.Job{Kind: model.KStatus, App: a} }
	switch v.Screen {
	case model.ScreenApps:
		out := []model.Job{{Kind: model.KApps}}
		for _, a := range u.front().S.Names() {
			out = append(out, st(a))
		}
		return out
	case model.ScreenApp:
		return []model.Job{st(v.App), {Kind: model.KAlerts, App: v.App}}
	case model.ScreenRecord:
		return []model.Job{{Kind: model.KDeploy, App: v.App, Version: v.Version}, st(v.App)}
	case model.ScreenMe:
		return []model.Job{{Kind: model.KWhoAmI}}
	case model.ScreenBox:
		return []model.Job{{Kind: model.KBox}, {Kind: model.KBackups}, {Kind: model.KBoxAlerts}}
	case model.ScreenBackups:
		return []model.Job{{Kind: model.KBackups}}
	case model.ScreenAlerts:
		return []model.Job{{Kind: model.KBoxAlerts}}
	case model.ScreenRules:
		return []model.Job{{Kind: model.KBoxRules}}
	case model.ScreenAppRules:
		return []model.Job{{Kind: model.KRules, App: v.App}}
	case model.ScreenMetrics:
		return []model.Job{{Kind: model.KSeries, App: v.App, Range: v.Range}, st(v.App)}
	case model.ScreenBoxMetrics:
		return []model.Job{{Kind: model.KBoxSeries, Range: v.Range}}
	case model.ScreenLogs:
		if u.front().S.LogsGrant(v.App) == model.Granted {
			return []model.Job{{Kind: model.KLogs, App: v.App}}
		}
		return []model.Job{{Kind: model.KWhoAmI}}
	}
	return nil
}

// logsView is app's logs screen on b, its lines read afresh: what l
// opens over the app's screen and :logs in the apps tab.
func (u *UI) logsView(b *box, app string) model.View {
	b.S.LogsOpen(app, u.now())
	return model.View{Screen: model.ScreenLogs, App: app}
}

// openMetrics is g on an app's screen: its numbers over the window last
// shown, the hour at first.
func (u *UI) openMetrics(app string) {
	if u.metricsRange == "" {
		u.metricsRange = model.SeriesRanges[0]
	}
	u.open(model.View{Screen: model.ScreenMetrics, App: app, Range: u.metricsRange})
}

// boxMetrics is the box's numbers over the window last shown, the hour
// at first: g on the box screen opens it over the box screen, and
// :metrics the box tab on the two.
func (u *UI) boxMetrics() model.View {
	if u.metricsRange == "" {
		u.metricsRange = model.SeriesRanges[0]
	}
	return model.View{Screen: model.ScreenBoxMetrics, Range: u.metricsRange}
}

// nextRange is t on a metrics screen: the next window, in the screen's
// place, so esc still goes back to the app or the box.
func (u *UI) nextRange() {
	v := u.top()
	v.Range = model.NextRange(v.Range)
	u.metricsRange = v.Range
	u.here().stack[len(u.stack())-1] = v
	u.overlay = 0
	u.show()
}

// step opens the record next to this one in the app's deploys: p the
// one before (older), n the one after, from this version's row; the
// table's cursor goes to the row stepped to, so esc returns there.
func (u *UI) step(by int) {
	v := u.top()
	rows := u.front().S.Overview(v.App, u.now()).Deploys
	i := deployRow(rows, v.Version)
	if i < 0 || i+by < 0 || i+by >= len(rows) {
		return
	}
	// The record left, as esc leaves it: its read is not wanted.
	u.front().S.Engine.Drop(model.Job{Kind: model.KDeploy, App: v.App, Version: v.Version})
	u.here().stack[len(u.stack())-1].Version = rows[i+by].Version
	// The cursor is set against these rows, which may not be the ones
	// the table was last drawn with (a status read since): renderApp
	// reads the cursor's version from deployRows.
	u.deployRows = rows
	u.deploys.Select(i+by+1, 0)
	u.show()
}

// deployRow is the index in rows of version's row; -1 when none is.
func deployRow(rows []model.DeployRow, version string) int {
	return slices.IndexFunc(rows, func(r model.DeployRow) bool { return r.Version == version })
}

func (u *UI) openApp(row int) {
	if row >= 1 && row-1 < len(u.appRows) {
		u.open(model.View{Screen: model.ScreenApp, App: u.appRows[row-1].Name})
	}
}

// Stopped shows the refusal screen when the box in front's reads
// stopped, over the tab in front, and leaves it when they run again.
// Under all, a box's view over all's tab goes when its box stops: the
// box's row says why, and its own screens lay the stop out.
func (u *UI) stopped() {
	b := u.front()
	if u.all {
		if b != nil && b.S.Engine.Stopped() != model.Running {
			u.cut(u.here(), 1)
			u.closeLine()
			u.notice = model.Line{{T: termtext.From(b.S.Host + " stopped: its row says why, and enter on it or ←→ to it shows it"), C: model.Warn}}
			u.show()
		}
		u.roles()
		return
	}
	stop := b.S.Engine.Stopped()
	at := slices.IndexFunc(u.stack(), func(v model.View) bool { return v.Screen == model.ScreenRefused })
	switch {
	case stop == model.NotThisKey && at != 0:
		// The session dropped all the box said (Session.forget): no
		// screen of it stays under the stop, in any tab, and nothing drawn
		// from it stays in a widget. After r, the apps tab fills from
		// empty, as at a start; in a run of several boxes the tab is the
		// run's, kept for the others where the box's forgotten roles let
		// it be viewed (me), and fills from empty as it is.
		b.places = newPlaces()
		if !u.several() || !u.mayView(u.tab) {
			u.tab = model.ScreenApps
		}
		u.here().stack = []model.View{{Screen: model.ScreenRefused}}
		u.inFront, u.inFrontBox, u.inFrontPlace = model.View{}, nil, nil
		u.closeLine()
		b.filter, u.appRows, u.deployRows, u.overKey = "", nil, nil, overKey{}
		u.apps.Clear()
		u.deploys.Clear()
		door.SetInput(u.prompt, "")
		u.show()
	case stop != model.Running && at < 0:
		// One refusal screen: help opened over it returns to it, and
		// nothing opens from either (keys.go's stops).
		u.here().stack = append(u.here().stack, model.View{Screen: model.ScreenRefused})
		u.closeLine()
		u.show()
	case stop == model.Running && at >= 0 && b.S.Me != nil && b.S.StopErr == nil:
		u.here().stack = u.stack()[:at]
		if at == 0 {
			u.here().stack = []model.View{{Screen: u.tab}}
		}
		u.show()
	}
	u.roles()
}

// closeLine closes the : line and any overlay: nothing on them is asked
// while every read is stopped.
func (u *UI) closeLine() {
	u.overlay, u.promptMode, u.notice = 0, 0, nil
	u.row2.SwitchToPage("crumb")
}
