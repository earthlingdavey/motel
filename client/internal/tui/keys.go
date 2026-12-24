package tui

import (
	"slices"
	"strings"

	"github.com/gdamore/tcell/v2"

	"github.com/smallhoursorg/motel/client/internal/tui/door"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// binding is one key of one or more screens: the keys are bound from
// this table and help is written from it, so the two cannot differ
// (TestHelpIsTheKeys).
type binding struct {
	// keys and what are help's words for it.
	keys, what string
	// on are the screens it works on; overlay says it works only with
	// the command or JSON overlay open (help says so), or only with it
	// closed.
	on      []model.Screen
	overlay overlayRule
	match   func(ev *tcell.EventKey) bool
	// do acts; a key it returns goes on to the widget (a table's
	// arrows, a text view's scrolling).
	do func(u *UI, v model.View, ev *tcell.EventKey) *tcell.EventKey
}

type overlayRule int

const (
	either overlayRule = iota
	closed
	open
)

var (
	reading = []model.Screen{model.ScreenApps, model.ScreenApp, model.ScreenRecord, model.ScreenMe, model.ScreenBox, model.ScreenBackups, model.ScreenAlerts, model.ScreenRules, model.ScreenAppRules, model.ScreenMetrics, model.ScreenBoxMetrics, model.ScreenLogs}
	// covered are the screens c and y open an overlay over.
	covered = slices.Concat(reading, onList)
	lists   = []model.Screen{model.ScreenApps, model.ScreenApp, model.ScreenRecord}
	// onList are the lists under all, whose keys put a cursor on a row.
	onList = []model.Screen{model.ScreenBoxes, model.ScreenAllApps, model.ScreenAllAlerts, model.ScreenAllBackups}
	// deeper are the screens that open over another in a tab, never its
	// first: esc goes back a screen from them alone.
	deeper = []model.Screen{model.ScreenApp, model.ScreenRecord, model.ScreenAppRules, model.ScreenMetrics, model.ScreenBoxMetrics, model.ScreenLogs, model.ScreenHelp}
	browse = []model.Screen{model.ScreenApps, model.ScreenApp, model.ScreenRecord, model.ScreenMe, model.ScreenBox, model.ScreenBackups, model.ScreenAlerts, model.ScreenRules, model.ScreenAppRules, model.ScreenMetrics, model.ScreenBoxMetrics, model.ScreenLogs, model.ScreenHelp, model.ScreenOneBox, model.ScreenBoxes, model.ScreenAllApps, model.ScreenAllAlerts, model.ScreenAllBackups}
	every  = append(append([]model.Screen{}, browse...), model.ScreenRefused)
	// stops are a stop screen and help over it, where nothing is asked
	// and so nothing opens: only scrolling, leaving help, r and q.
	stops = []model.Screen{model.ScreenRefused, model.ScreenStopHelp}
	all   = append(append([]model.Screen{}, every...), model.ScreenStopHelp)
	// paged are the screens drawn on the page and scrolled by it: the
	// logs screen is drawn there too, but scrolls its lines itself.
	paged = []model.Screen{model.ScreenMe, model.ScreenBox, model.ScreenBackups, model.ScreenAlerts, model.ScreenRules, model.ScreenAppRules, model.ScreenMetrics, model.ScreenBoxMetrics, model.ScreenHelp, model.ScreenRefused, model.ScreenStopHelp}
	// byPage is all but the logs screen, whose lines scroll by its own
	// keys (with an overlay open, the overlay's), the one row of all's
	// tabs, and the lists there.
	byPage = slices.DeleteFunc(slices.Clone(all), func(s model.Screen) bool {
		return s == model.ScreenLogs || s == model.ScreenOneBox || slices.Contains(onList, s)
	})
)

func rune1(r rune) func(*tcell.EventKey) bool {
	return func(ev *tcell.EventKey) bool { return ev.Key() == tcell.KeyRune && ev.Rune() == r }
}

func keys(ks ...tcell.Key) func(*tcell.EventKey) bool {
	return func(ev *tcell.EventKey) bool {
		for _, k := range ks {
			if ev.Key() == k {
				return true
			}
		}
		return false
	}
}

func pass(_ *UI, _ model.View, ev *tcell.EventKey) *tcell.EventKey { return ev }

func done(f func(u *UI, v model.View)) func(*UI, model.View, *tcell.EventKey) *tcell.EventKey {
	return func(u *UI, v model.View, _ *tcell.EventKey) *tcell.EventKey {
		f(u, v)
		return nil
	}
}

// logsKeys is which of the logs screen's own keys act now, asked as
// render asks it for the footer: the last frame's size, the clock now.
func (u *UI) logsKeys(v model.View) model.LogsKeysOn {
	return u.front().S.LogsKeys(v.App, u.now(), u.w, u.pageRows(), door.Width)
}

// bindings is every key the screens take.
var bindings = []binding{
	{"enter", "open the app", []model.Screen{model.ScreenApps}, closed, keys(tcell.KeyEnter), pass},
	{"enter", "open the deploy's record", []model.Screen{model.ScreenApp}, closed, keys(tcell.KeyEnter), pass},
	{"enter", "select the box the cursor is on", []model.Screen{model.ScreenBoxes}, closed, keys(tcell.KeyEnter), done(func(u *UI, _ model.View) { u.enterBox() })},
	{"enter", "open the app the cursor is on, on its box", []model.Screen{model.ScreenAllApps}, closed, keys(tcell.KeyEnter), done(func(u *UI, _ model.View) { u.enterBox() })},
	{"enter", "go to the box of the alert the cursor is on", []model.Screen{model.ScreenAllAlerts}, closed, keys(tcell.KeyEnter), done(func(u *UI, _ model.View) { u.enterBox() })},
	{"enter", "go to that box's backups", []model.Screen{model.ScreenAllBackups}, closed, keys(tcell.KeyEnter), done(func(u *UI, _ model.View) { u.enterBox() })},
	{"d", "its newest deploy record if it failed, else the app", []model.Screen{model.ScreenApps}, closed, rune1('d'), done(func(u *UI, _ model.View) { u.openNewest() })},
	{"d", "the newest deploy's record", []model.Screen{model.ScreenApp}, closed, rune1('d'), done(func(u *UI, v model.View) {
		if ver, ok := u.front().S.Newest(v.App); ok {
			u.open(model.View{Screen: model.ScreenRecord, App: v.App, Version: ver})
		}
	})},
	{"g", "its numbers over time: memory, cpu, requests, 5xx share, p95", []model.Screen{model.ScreenApp}, closed, rune1('g'), done(func(u *UI, v model.View) { u.openMetrics(v.App) })},
	{"g", "its numbers over time: every app's memory and cpu, moteld's, requests, 5xx share, disk free", []model.Screen{model.ScreenBox}, closed, rune1('g'), done(func(u *UI, _ model.View) { u.open(u.boxMetrics()) })},
	{"t", "another window: 1h, 24h, 7d, 14d", []model.Screen{model.ScreenMetrics, model.ScreenBoxMetrics}, closed, rune1('t'), done(func(u *UI, _ model.View) { u.nextRange() })},
	{"l", "its own lines, as the box's journal holds them, followed (a logs grant)", []model.Screen{model.ScreenApp}, closed, rune1('l'), done(func(u *UI, v model.View) { u.open(u.logsView(v.App)) })},
	{"r", "its alert rules, as :rules <app> lists them", []model.Screen{model.ScreenApp}, closed, rune1('r'), done(func(u *UI, v model.View) { u.open(model.View{Screen: model.ScreenAppRules, App: v.App}) })},
	{"/", "filter by name; /! keeps only marked rows", []model.Screen{model.ScreenApps}, closed, rune1('/'), done(func(u *UI, _ model.View) { u.ask('/') })},
	{"/", "filter every box's apps by name; /! keeps only apps with a mark of their own", []model.Screen{model.ScreenAllApps}, closed, rune1('/'), done(func(u *UI, _ model.View) { u.ask('/') })},
	{"s", "sort: attention, name, memory, 5xx", []model.Screen{model.ScreenApps}, closed, rune1('s'), done(func(u *UI, _ model.View) { u.sort++ })},
	{"w", "wrap long lines (off: a line stays a line)", []model.Screen{model.ScreenRecord, model.ScreenLogs}, closed, rune1('w'), done(func(u *UI, v model.View) {
		if v.Screen == model.ScreenLogs && !u.logsKeys(v).Wrap {
			return
		}
		u.wrap = !u.wrap
		u.tail.SetWrap(u.wrap)
	})},
	{"p n", "the previous (older) and next deploy's record", []model.Screen{model.ScreenRecord}, closed, func(ev *tcell.EventKey) bool { return rune1('p')(ev) || rune1('n')(ev) }, func(u *UI, _ model.View, ev *tcell.EventKey) *tcell.EventKey {
		if rune1('p')(ev) {
			u.step(1)
		} else {
			u.step(-1)
		}
		return nil
	}},
	{"j k ↑ ↓", "move (scroll the log tail on a record)", lists, closed, func(ev *tcell.EventKey) bool {
		return rune1('j')(ev) || rune1('k')(ev) || keys(tcell.KeyUp, tcell.KeyDown)(ev)
	}, func(_ *UI, _ model.View, ev *tcell.EventKey) *tcell.EventKey {
		switch {
		case rune1('j')(ev):
			return tcell.NewEventKey(tcell.KeyDown, 0, tcell.ModNone)
		case rune1('k')(ev):
			return tcell.NewEventKey(tcell.KeyUp, 0, tcell.ModNone)
		}
		return ev
	}},
	{"j k ↑ ↓", "put a cursor on the first row in view, then move it", onList, closed, func(ev *tcell.EventKey) bool {
		return rune1('j')(ev) || rune1('k')(ev) || keys(tcell.KeyUp, tcell.KeyDown)(ev)
	}, (*UI).pick},
	{"PgUp PgDn Home End", "the same, by a page, to the start or the end", onList, closed, keys(tcell.KeyPgUp, tcell.KeyPgDn, tcell.KeyHome, tcell.KeyEnd), (*UI).pick},
	{"j k ↑ ↓", "scroll a row; scrolled up, held where it is as lines arrive", []model.Screen{model.ScreenLogs}, closed, func(ev *tcell.EventKey) bool {
		return rune1('j')(ev) || rune1('k')(ev) || keys(tcell.KeyUp, tcell.KeyDown)(ev)
	}, func(u *UI, v model.View, ev *tcell.EventKey) *tcell.EventKey {
		if !u.logsKeys(v).Scroll {
			return nil
		}
		by := 1
		if rune1('k')(ev) || ev.Key() == tcell.KeyUp {
			by = -1
		}
		u.front().S.LogsScroll(v.App, by, u.w, door.Width, u.wrap)
		return nil
	}},
	{"PgUp PgDn Home", "scroll by a page, to the oldest line held", []model.Screen{model.ScreenLogs}, closed, keys(tcell.KeyPgUp, tcell.KeyPgDn, tcell.KeyHome), func(u *UI, v model.View, ev *tcell.EventKey) *tcell.EventKey {
		if !u.logsKeys(v).Scroll {
			return nil
		}
		switch ev.Key() {
		case tcell.KeyPgUp:
			u.front().S.LogsPage(v.App, -1, u.w, door.Width, u.wrap)
		case tcell.KeyPgDn:
			u.front().S.LogsPage(v.App, 1, u.w, door.Width, u.wrap)
		default:
			u.front().S.LogsHome(v.App, u.w, door.Width, u.wrap)
		}
		return nil
	}},
	// End asks nothing of LogsKeys: where the footer does not list it no
	// view is held, and LogsEnd then changes nothing.
	{"End", "the newest line, following again", []model.Screen{model.ScreenLogs}, closed, keys(tcell.KeyEnd), done(func(u *UI, v model.View) { u.front().S.LogsEnd(v.App) })},
	{"PgUp PgDn Home End", "move by a page, to the start or the end", byPage, either, keys(tcell.KeyPgUp, tcell.KeyPgDn, tcell.KeyHome, tcell.KeyEnd), pass},
	{"PgUp PgDn Home End", "scroll the overlay", append([]model.Screen{model.ScreenLogs}, onList...), open, keys(tcell.KeyPgUp, tcell.KeyPgDn, tcell.KeyHome, tcell.KeyEnd), pass},
	{"↑ ↓", "scroll", paged, closed, keys(tcell.KeyUp, tcell.KeyDown), pass},
	{"↑ ↓", "scroll the overlay", covered, open, keys(tcell.KeyUp, tcell.KeyDown), pass},
	{"c", "the motel command for this view", reading, either, rune1('c'), done(func(u *UI, _ model.View) { u.overlay = 1; u.show() })},
	{"c", "the motel command for the apps of the box the cursor is on", []model.Screen{model.ScreenBoxes, model.ScreenAllApps}, either, rune1('c'), done(func(u *UI, _ model.View) { u.overList(1) })},
	{"c", "the motel command for that box's alerts, or with app grants only for that app's", []model.Screen{model.ScreenAllAlerts}, either, rune1('c'), done(func(u *UI, _ model.View) { u.overList(1) })},
	{"c", "the motel command for that box's backups", []model.Screen{model.ScreenAllBackups}, either, rune1('c'), done(func(u *UI, _ model.View) { u.overList(1) })},
	{"y", "what the box said, as JSON", reading, either, rune1('y'), done(func(u *UI, _ model.View) { u.overlay = 2; u.show() })},
	{"y", "what that box said of its apps, as JSON", []model.Screen{model.ScreenBoxes, model.ScreenAllApps}, either, rune1('y'), done(func(u *UI, _ model.View) { u.overList(2) })},
	{"y", "what that box said of its alerts, or of that app's, as JSON", []model.Screen{model.ScreenAllAlerts}, either, rune1('y'), done(func(u *UI, _ model.View) { u.overList(2) })},
	{"y", "what that box said of its backups, as JSON", []model.Screen{model.ScreenAllBackups}, either, rune1('y'), done(func(u *UI, _ model.View) { u.overList(2) })},
	{"P", "quit and print it (safe on a terminal)", covered, open, rune1('P'), done(func(u *UI, _ model.View) { u.printAndQuit() })},
	{"P", "quit, and print the person line below the prompt (a refused key)", []model.Screen{model.ScreenRefused}, either, rune1('P'), done(func(u *UI, _ model.View) { u.printAndQuit() })},
	{"ctrl-r", "ask the box again now, for what this screen shows", reading, either, keys(tcell.KeyCtrlR), done(func(u *UI, v model.View) {
		if v.Screen == model.ScreenLogs {
			// A follow the box stopped (kept off) reads again.
			u.front().S.LogsAgain(u.now())
		}
		u.front().S.Engine.Again(u.now(), u.shown(v)...)
	})},
	{"ctrl-r", "ask every box that is not stopped again now, for what the lists show", onList, either, keys(tcell.KeyCtrlR), done(func(u *UI, _ model.View) { u.askAll() })},
	{"r", "ask again, with a token signed afresh (once in 5 s)", stops, either, rune1('r'), done(func(u *UI, _ model.View) { u.retry() })},
	{"r", "ask every stopped box again, with a token signed afresh (once in 5 s)", onList, either, rune1('r'), done(func(u *UI, _ model.View) { u.retry() })},
	{"1 2 3 4 5 6", "a tab as it was left: box, apps, alerts, backups, rules, me", browse, either, func(ev *tcell.EventKey) bool {
		return ev.Key() == tcell.KeyRune && ev.Rune() >= '1' && ev.Rune() < '1'+rune(len(tabs))
	}, func(u *UI, _ model.View, ev *tcell.EventKey) *tcell.EventKey {
		u.toTab(tabs[ev.Rune()-'1'].screen)
		return nil
	}},
	{"tab shift-tab", "the next, the previous tab you may view", browse, either, keys(tcell.KeyTab, tcell.KeyBacktab), func(u *UI, _ model.View, ev *tcell.EventKey) *tcell.EventKey {
		if ev.Key() == tcell.KeyTab {
			u.stepTab(1)
		} else {
			u.stepTab(-1)
		}
		return nil
	}},
	{":", "go to a view (Tab completes)", browse, either, rune1(':'), done(func(u *UI, _ model.View) { u.ask(':') })},
	{"esc", "back one screen in this tab; never quits", deeper, closed, keys(tcell.KeyEscape), done(func(u *UI, _ model.View) { u.back() })},
	{"esc", "close the overlay", covered, open, keys(tcell.KeyEscape), done(func(u *UI, _ model.View) { u.back() })},
	{"esc", "back to why every read stopped", []model.Screen{model.ScreenStopHelp}, either, keys(tcell.KeyEscape), done(func(u *UI, _ model.View) { u.back() })},
	{"?", "the keys of this screen", every, either, rune1('?'), done(func(u *UI, v model.View) {
		if v.Screen == model.ScreenRefused {
			u.open(model.View{Screen: model.ScreenStopHelp})
			return
		}
		u.open(model.View{Screen: model.ScreenHelp})
	})},
	{"q", "quit", all, either, rune1('q'), done(func(u *UI, _ model.View) { u.App.Stop() })},
}

// boxKeys are the keys of a run of several boxes, bound and listed only
// there: on every screen, a stop's among them, so a stopped box can be
// left. esc's comes before the app's own, which it does too where there is
// no way back.
var boxKeys = []binding{
	{"← →", "the stop before, the stop after, in the row above the tabs", all, either, keys(tcell.KeyLeft, tcell.KeyRight), func(u *UI, _ model.View, ev *tcell.EventKey) *tcell.EventKey {
		if ev.Key() == tcell.KeyLeft {
			u.stepBox(-1)
		} else {
			u.stepBox(1)
		}
		return nil
	}},
	{"esc", "after enter on a list under all: back to that list", []model.Screen{model.ScreenBox, model.ScreenApps, model.ScreenApp, model.ScreenAlerts, model.ScreenBackups, model.ScreenRefused}, closed, keys(tcell.KeyEscape), done(func(u *UI, v model.View) {
		if u.atWay() {
			u.toList()
		} else if v.Screen == model.ScreenApp {
			u.back()
		}
	})},
}

// keyTable is every key a run takes: bindings, and in a run of several
// boxes boxKeys after the tab keys.
func keyTable(several bool) []binding {
	if !several {
		return bindings
	}
	i := slices.IndexFunc(bindings, func(b binding) bool { return b.keys == "tab shift-tab" }) + 1
	return slices.Concat(bindings[:i], boxKeys, bindings[i:])
}

func (b binding) works(s model.Screen, overlay bool) bool {
	if b.overlay == open && !overlay || b.overlay == closed && overlay {
		return false
	}
	for _, o := range b.on {
		if o == s {
			return true
		}
	}
	return false
}

// keyHelp is help's list of a screen's keys in a run of one box.
func keyHelp(s model.Screen) string { return listKeys(bindings, s) }

// listKeys is help's list of a screen's keys, from table.
func listKeys(table []binding, s model.Screen) string {
	var lines []string
	for _, k := range table {
		if k.overlay != open && !k.works(s, false) || k.overlay == open && !k.works(s, true) {
			continue
		}
		what := k.what
		if k.overlay == open {
			what += " (with c or y open)"
		}
		lines = append(lines, " "+pad(k.keys, 19)+" "+what)
	}
	return strings.Join(lines, "\n")
}

func pad(s string, n int) string {
	if r := len([]rune(s)); r < n {
		return s + strings.Repeat(" ", n-r)
	}
	return s
}
