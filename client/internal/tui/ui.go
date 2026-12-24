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

	"github.com/smallhoursorg/motel/client/internal/tui/door"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// The smallest screen the TUI lays out; below it, it says what it
// needs.
const (
	minW, minH = 60, 16
)

// pageRows is the page's height in the window: the title, the row of
// boxes in a run of several, the tab row, the crumb's row and the
// footer take the rest.
func (u *UI) pageRows() int {
	if u.several() {
		return u.h - 5
	}
	return u.h - 4
}

// headRows is the most rows the lines above an app's deploys or a
// record's tail take: half the window, less the row of boxes, so the
// table keeps the rows it has with one box.
func (u *UI) headRows() int { return u.h/2 - (u.h - 4 - u.pageRows()) }

// tooSmall says the window is under the smallest screen.
func (u *UI) tooSmall() bool { return u.w < minW || u.h < minH }

// UI is the screens. Its fields are touched only on tview's event
// goroutine, but boxes, which the tick reads off it: newUI sets it, and
// nothing writes it after.
type UI struct {
	App *tview.Application
	// boxes are the run's boxes (box.go); at is the index of the one in
	// front, or onAll; allPlaces are all's, as each box has its own.
	boxes     []*box
	at        int
	allPlaces map[model.Screen]*place
	// Colour is false with NO_COLOR or a terminal without colour:
	// every meaning is still carried by a mark or a word.
	Colour bool
	// Print is what to print below the prompt once the TUI ends (P), as
	// the command's --json prints it; Shown, the box's answer indented
	// and made safe, for a stdout that is a terminal ("" when P printed
	// only the client's words).
	Print, Shown string

	// tab is the tab in front; each box, and all, keeps each tab's place.
	tab model.Screen
	// allFilter is the filter of the list of every box's apps; each box has
	// its own of its apps (kept).
	allFilter string
	// way is where esc goes back to from the page enter opened under all, nil
	// for none (box.go). A key or : word that goes on from the page forgets it.
	way     *wayBack
	overlay int // 0 none, 1 command, 2 JSON
	sort    int
	wrap    bool
	w, h    int
	// inFront is the view show last put in front, inFrontBox its box (nil
	// under all), inFrontTab its tab and inFrontAt its place in the tab's
	// stack: where it was scrolled is kept there as it leaves, so c, y, ?,
	// the : line, a return to it and a change of tab and back keep it, and
	// a view opened afresh starts at the top.
	inFront    model.View
	inFrontBox *box
	inFrontTab model.Screen
	inFrontAt  int
	// notice is what the : line said of what was typed, or why a tab
	// did not open or left the front (shutSays), shown in the crumb's
	// place until the next key, an answer that changes which tabs may be
	// viewed (roles), or a stop (closeLine).
	notice model.Line
	// overBox and overView are what an overlay open on a list under all is
	// of (overList).
	overBox  *box
	overView model.View
	// overKey is what the overlay was last made of.
	overKey overKey
	// ended is closed once the event loop has ended.
	ended    chan struct{}
	panicked atomic.Pointer[panicked]

	root, body                  *tview.Pages
	title, row, tabs, crumb     *tview.TextView
	foot                        *tview.TextView
	prompt                      *tview.InputField
	row2                        *tview.Pages
	strip                       *tview.TextView
	apps, list                  *tview.Table
	above                       *tview.TextView
	listFlex                    *tview.Flex
	appsFlex, appFlex, recFlex  *tview.Flex
	fields, onDisk              *tview.TextView
	deploys                     *tview.Table
	recHead, recTailTitle, tail *tview.TextView
	page, over                  *tview.TextView
	promptMode                  rune
	// metricsRange is the window the metrics screen last showed: g
	// opens it again.
	metricsRange string
	// Bell rings the terminal's bell for a read that brings a new alert
	// (Session.Ring): on unless MOTEL_BELL=off.
	Bell bool
}

func textView() *tview.TextView {
	return tview.NewTextView().SetDynamicColors(true).SetWrap(false)
}

// New builds the screens over s, with no client to read it: for a
// caller that makes the reads itself (cli's TestHostileThroughTheClient).
func New(s *model.Session, colour bool, start model.View) *UI {
	return newUI([]*box{boxOf(Options{Session: s})}, colour, start)
}

// Once, before any UI is made: the colours are tview's global, which
// every widget made and every width measured reads.
func init() { door.TerminalColours() }

// newUI builds the screens over boxes: several open on the list of
// boxes, whatever start is, and one on start: a tab's first screen in
// its tab, any other view in the apps tab. An app's screen opens with the
// apps list under it, so esc goes back to the list, as the footer says,
// and an app granted later is reached from there.
func newUI(boxes []*box, colour bool, start model.View) *UI {
	at, tab := 0, model.ScreenApps
	if len(boxes) > 1 {
		at, tab = onAll, model.ScreenBox
	}
	u := &UI{App: tview.NewApplication(), boxes: boxes, at: at, Colour: colour, tab: tab, allPlaces: newAllPlaces(), ended: make(chan struct{})}
	switch {
	case u.several():
		for _, b := range boxes {
			b.S.Engine.Sit(model.SeatAll, b.S.Now())
		}
	case tabAt(start.Screen) >= 0:
		u.tab = start.Screen
	default:
		u.here().stack = append(u.here().stack, start)
	}
	u.title, u.row, u.tabs, u.crumb, u.foot = textView(), textView(), textView(), textView(), textView()
	u.prompt = tview.NewInputField().SetFieldStyle(tcell.StyleDefault).SetLabelStyle(tcell.StyleDefault).
		SetAutocompleteUseTags(false)
	u.prompt.SetAutocompleteStyles(tcell.ColorDefault, tcell.StyleDefault, tcell.StyleDefault.Reverse(true))
	door.SetCompletions(u.prompt, u.complete)
	u.prompt.SetChangedFunc(func(string) {
		if u.promptMode == '/' {
			*u.filter() = door.Typed(u.prompt)
		}
	})
	u.prompt.SetDoneFunc(u.promptDone)
	u.row2 = tview.NewPages().AddPage("crumb", u.crumb, true, true).AddPage("prompt", u.prompt, true, false)

	selected := tcell.StyleDefault.Reverse(true)
	u.strip = textView()
	u.apps = door.Table(selected)
	u.apps.SetSelectedFunc(func(r, _ int) { u.openApp(r) })
	u.list = door.Table(selected).SetSelectable(false, false).SetEvaluateAllRows(true)
	u.above = textView()
	u.listFlex = tview.NewFlex().SetDirection(tview.FlexRow).AddItem(u.above, 0, 0, false).AddItem(u.list, 0, 1, true)
	u.appsFlex = tview.NewFlex().SetDirection(tview.FlexRow).AddItem(u.strip, 1, 0, false).AddItem(u.apps, 0, 1, true)

	u.fields, u.onDisk = textView(), textView()
	u.deploys = door.Table(selected)
	u.deploys.SetSelectedFunc(func(r, _ int) {
		if b := u.front(); r >= 1 && r-1 < len(b.deployRows) {
			u.open(model.View{Screen: model.ScreenRecord, App: u.top().App, Version: b.deployRows[r-1].Version})
		}
	})
	u.appFlex = tview.NewFlex().SetDirection(tview.FlexRow).AddItem(u.fields, 1, 0, false).
		AddItem(u.onDisk, 1, 0, false).AddItem(u.deploys, 0, 1, true)

	u.recHead, u.recTailTitle, u.tail = textView(), textView(), textView()
	u.recFlex = tview.NewFlex().SetDirection(tview.FlexRow).AddItem(u.recHead, 1, 0, false).
		AddItem(u.recTailTitle, 1, 0, false).AddItem(u.tail, 0, 1, true)

	u.page, u.over = textView(), textView()
	u.page.SetWrap(true).SetWordWrap(true)
	u.over.SetBorder(true)
	u.body = tview.NewPages().
		AddPage("apps", u.appsFlex, true, false).AddPage("app", u.appFlex, true, false).
		AddPage("record", u.recFlex, true, false).AddPage("page", u.page, true, false).
		AddPage("boxes", u.listFlex, true, false)
	frame := tview.NewFlex().SetDirection(tview.FlexRow).AddItem(u.title, 1, 0, false)
	// The overlay leaves the title, the row of boxes, the tab row and the
	// crumb's row in sight.
	over := tview.NewFlex().SetDirection(tview.FlexRow).AddItem(nil, 3, 0, false)
	if u.several() {
		frame.AddItem(u.row, 1, 0, false)
		over.AddItem(nil, 1, 0, false)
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
		// tcell, outside the frame's own bytes. One bell for the run, at
		// most one a floor: the floor runs from the last bell of any box,
		// read before any rings, so boxes owed at one frame ring once.
		defer func() {
			var rang time.Time
			for _, b := range u.boxes {
				if at := b.S.RangAt(now); at.After(rang) {
					rang = at
				}
			}
			ring := false
			for _, b := range u.boxes {
				ring = b.S.Ring(now, rang) || ring
			}
			if ring && u.Bell {
				_ = scr.Beep()
			}
		}()
		if u.tooSmall() {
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

// now is the run's clock, one for every session of it.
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

// cut leaves the bottom n views of p's stack, one of b's places, or all's
// where b is nil, as esc leaves each view above them: a record's read is
// not wanted.
func (u *UI) cut(b *box, p *place, n int) {
	for i := len(p.stack) - 1; i >= n; i-- {
		if v := p.stack[i]; v.Screen == model.ScreenRecord {
			b.S.Engine.Drop(model.Job{Kind: model.KDeploy, App: v.App, Version: v.Version})
		}
		delete(p.scrolls, i)
	}
	p.stack = p.stack[:n]
}

// back is esc: an overlay closes, a prompt closes, or one screen goes
// back in the tab in front. It never quits and never changes the tab.
func (u *UI) back() {
	switch {
	case u.overlay != 0:
		u.overlay = 0
	case len(u.stack()) > 1:
		v := u.top()
		u.cut(u.front(), u.here(), len(u.stack())-1)
		if b := u.top(); v.Screen == model.ScreenRecord && b.Screen == model.ScreenApp && b.App == v.App {
			// The cursor goes to the record left. d and the : line open
			// the record with its app's screen, never drawn between: the
			// table may still hold another app's rows and cursor.
			// renderApp keeps it on these rows' version.
			rows := u.front().S.Overview(v.App, u.now()).Deploys
			if i := deployRow(rows, v.Version); i >= 0 {
				u.front().deployRows = rows
				u.deploys.Select(i+1, 0)
			}
		}
	}
	u.show()
}

// show puts the top view's page in front, and tells the engine what to
// read for it. Each box's is told whether the list of every box's backups
// is in front; under all it is told no more, and what each box had open
// stays as it was left.
func (u *UI) show() {
	b, v, now := u.front(), u.top(), u.now()
	// Kept while the view left in front is still at its place (a : word
	// cut its tab and put it back, as :metrics puts the box screen back);
	// pruned with the views no longer at theirs. Only the tab in front's
	// stack changes under a kept scroll: a : word that opens another tab
	// cuts that tab's.
	if slices.Contains(paged, u.inFront.Screen) {
		row, _ := u.page.GetScrollOffset()
		u.placesOf(u.inFrontBox)[u.inFrontTab].scrolls[u.inFrontAt] = scrolled{u.inFront, row}
	}
	if b != nil || u.inFrontBox != nil || u.tab != u.inFrontTab {
		// The list is left, or comes into view: at its top, with no cursor,
		// and with no row until it is drawn.
		u.list.SetSelectable(false, false).Clear().ScrollToBeginning()
	}
	p := u.here()
	for d, s := range p.scrolls {
		if d >= len(p.stack) || p.stack[d] != s.v {
			delete(p.scrolls, d)
		}
	}
	scroll := u.here().scrolls[len(u.stack())-1].row
	focus := ""
	switch v.Screen {
	case model.ScreenApps:
		u.body.SwitchToPage("apps")
		u.App.SetFocus(u.apps)
	case model.ScreenBoxes, model.ScreenAllApps, model.ScreenAllAlerts, model.ScreenAllBackups:
		u.body.SwitchToPage("boxes")
		u.App.SetFocus(u.list)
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
		if v != u.inFront || b != u.inFrontBox {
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
	u.inFront, u.inFrontBox, u.inFrontTab, u.inFrontAt = v, b, u.tab, len(u.stack())-1
	if u.overlay != 0 {
		u.root.ShowPage("overlay")
		u.over.ScrollToBeginning()
		u.App.SetFocus(u.over)
	} else {
		u.root.HidePage("overlay")
	}
	for _, x := range u.boxes {
		x.S.Engine.BackupsUnderAll(v.Screen == model.ScreenAllBackups, now)
	}
	if b == nil {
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
}

// key is every key pressed, before any widget: what it means is the
// same on every screen, but for the screen's own keys.
func (u *UI) key(ev *tcell.EventKey) *tcell.EventKey {
	now := u.now()
	// Any key restarts every box's idle clock, so all pause together and
	// all wake together. And any key sees what arrived a second or more
	// before it, the one that resumes from PAUSED among them, on the box
	// in front alone, or on every box under all, whose title counts them
	// all: a new alert elsewhere stays new until a key is pressed on its
	// box, and the key that moves sees the stop it leaves.
	for _, b := range u.boxes {
		b.S.Engine.Touch(now)
		if f := u.front(); f == nil || f == b {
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
	for _, b := range keyTable(u.several()) {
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
	if row, _ := u.apps.GetSelection(); row >= 1 && row-1 < len(u.front().appRows) {
		a := u.front().appRows[row-1]
		u.open(model.View{Screen: model.ScreenApp, App: a.Name})
		if a.Failed != "" {
			u.open(model.View{Screen: model.ScreenRecord, App: a.Name, Version: a.Failed})
		}
	}
}

// overList is c (1) and y (2) on a list under all: of the box the cursor is
// on, and the read its row came from; nothing with no cursor. With an
// overlay open it is of what that is of.
func (u *UI) overList(mode int) {
	if u.overlay == 0 {
		at := u.target()
		if at.Box == onAll {
			return
		}
		u.overBox, u.overView = u.boxes[at.Box], u.top()
		// By the access of the frame drawn: the row is from that read.
		if u.overView.Screen == model.ScreenAllAlerts && !model.BoxTabs(u.overBox.st.Access) {
			u.overView = model.View{Screen: model.ScreenAppAlerts, App: at.App}
		}
		// As drawn: the list of apps by its box, an alert by its SEVERITY,
		// whose ? is for nothing else, and the backups by their row (renderList).
		row, _ := u.list.GetSelection()
		st := u.overBox.st
		old := st.Look.Old
		switch u.tab {
		case model.ScreenAlerts:
			old = slices.Contains([]rune(u.list.GetCell(row, 2).Text), '?')
		case model.ScreenBackups:
			old, _ = u.list.GetCell(row, 1).GetReference().(bool)
		}
		if st.StopUp || old {
			_, u.overView.Old, _ = u.overBox.S.Body(u.overView)
		}
	}
	u.overlay = mode
	u.show()
}

// printAndQuit is P: what there is to print, printed once the screen
// is gone; nothing where there is nothing.
func (u *UI) printAndQuit() {
	b, v := u.acted()
	if p, ok := b.S.Printable(v, u.overlay); ok {
		u.Print = string(p)
		u.Shown, _ = b.S.PrintShown(v, u.overlay)
		u.App.Stop()
	}
}

// retry is r on a stop screen, and on the list of every stopped box: the
// token forgotten, then one whoami. Forgotten first: Retry wakes the
// reads, and the whoami must not go out with the refused token; held to
// one in RetryEvery, a box.
func (u *UI) retry() {
	now := u.now()
	for _, b := range u.boxes {
		if f := u.front(); f != nil && f != b || !b.S.Engine.RetryReady(now) {
			continue
		}
		if u.front() == nil && b.S.Engine.Stopped() == model.NotThisKey {
			// No stop screen was laid here to drop them (stopped).
			b.fresh()
		}
		if b.Resign != nil {
			b.Resign()
		}
		b.S.Retry(now)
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

// logsView is app's logs screen, its lines read afresh: what l opens
// over the app's screen and :logs in the apps tab.
func (u *UI) logsView(app string) model.View {
	u.front().S.LogsOpen(app, u.now())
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
	u.front().deployRows = rows
	u.deploys.Select(i+by+1, 0)
	u.show()
}

// deployRow is the index in rows of version's row; -1 when none is.
func deployRow(rows []model.DeployRow, version string) int {
	return slices.IndexFunc(rows, func(r model.DeployRow) bool { return r.Version == version })
}

func (u *UI) openApp(row int) {
	if b := u.front(); row >= 1 && row-1 < len(b.appRows) {
		u.open(model.View{Screen: model.ScreenApp, App: b.appRows[row-1].Name})
	}
}

// Stopped shows the refusal screen while the box in front's session
// says it is up (Session.StopUp), over the tab in front, and leaves it
// when it is not. None is laid under all: toBox lays each box's.
func (u *UI) stopped() {
	b := u.front()
	if b == nil {
		return
	}
	up, stop := b.S.StopUp()
	at := slices.IndexFunc(u.stack(), func(v model.View) bool { return v.Screen == model.ScreenRefused })
	switch {
	case up && stop == model.NotThisKey && at != 0:
		// The session dropped all the box said (Session.forget): no
		// screen of it stays under the stop, in any tab, and nothing drawn
		// from it stays in a widget. After r, the apps tab fills from
		// empty, as at a start.
		b.fresh()
		if u.way != nil {
			u.way.place, u.way.stack = nil, []model.View{{Screen: model.ScreenApps}}
		}
		u.tab, u.overKey = model.ScreenApps, overKey{}
		u.here().stack = []model.View{{Screen: model.ScreenRefused}}
		u.inFront, u.inFrontBox = model.View{}, nil
		u.closeLine()
		u.apps.Clear()
		u.deploys.Clear()
		door.SetInput(u.prompt, "")
		u.show()
	case up && at < 0:
		// One refusal screen: help opened over it returns to it, and
		// nothing opens from either (keys.go's stops).
		u.here().stack = append(u.here().stack, model.View{Screen: model.ScreenRefused})
		u.closeLine()
		u.show()
	case !up && at >= 0:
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
