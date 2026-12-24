package tui

import (
	"slices"
	"strings"

	"github.com/gdamore/tcell/v2"

	"github.com/smallhoursorg/motel/client/internal/termtext"
	"github.com/smallhoursorg/motel/client/internal/tui/door"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// ask opens row 2's prompt: ':' for the command line, '/' for the
// filter.
func (u *UI) ask(mode rune) {
	u.promptMode = mode
	door.SetLabel(u.prompt, string(mode))
	// Set once: setting the field runs its changed handler, which in /
	// mode makes the filter what the field holds.
	text := ""
	if mode == '/' {
		text = *u.filter()
	}
	door.SetInput(u.prompt, text)
	u.row2.SwitchToPage("prompt")
	u.App.SetFocus(u.prompt)
}

// filter is that of the list of apps where the run is: the box's in front, or
// under all that of every box's apps.
func (u *UI) filter() *string {
	if b := u.front(); b != nil {
		return &b.filter
	}
	return &u.allFilter
}

// promptDone is enter, esc or tab on the prompt.
func (u *UI) promptDone(k tcell.Key) {
	if k == tcell.KeyTab || k == tcell.KeyBacktab {
		return // nothing to complete: what is typed stays
	}
	text := strings.TrimSpace(door.Typed(u.prompt))
	switch {
	case u.promptMode == '/' && k == tcell.KeyEscape:
		*u.filter() = ""
	case u.promptMode == ':' && k == tcell.KeyEnter:
		u.row2.SwitchToPage("crumb")
		u.show()
		u.run(text)
		return
	}
	u.row2.SwitchToPage("crumb")
	u.show()
}

// run is a command line: the motel command words, which mean here
// what they mean in a shell. What is typed is held to the grammars the
// client holds it to, and a version to the box's own (at most 64
// characters; the command sends a longer one for the box to refuse),
// before anything is asked, and what is wrong is
// said on the prompt's line, the typing echoed only as a quotation.
func (u *UI) run(text string) {
	w := strings.Fields(text)
	if len(w) == 0 {
		return
	}
	say := func(parts ...model.Seg) { u.notice = model.Line(parts) }
	own := func(s string) model.Seg { return model.Seg{T: termtext.From(s), C: model.Warn} }
	switch w[0] {
	case "status", "app", "deploys", "logs", "metrics", "rules":
		// Before what follows the word is read: under all no box's list or
		// roles say whether it is right.
		if u.front() == nil && (w[0] != "rules" || len(w) > 1) {
			say(own(oneBoxFirst))
			return
		}
	case "all":
		if !u.several() {
			say(own("this run has one box: there is no :all"))
			return
		}
	}
	quoted := func(s string) model.Seg { return model.Seg{T: termtext.Quote(s), C: model.Warn} }
	app := func() (string, bool) {
		if len(w) < 2 {
			say(own(w[0] + " needs an app: :" + w[0] + " <app>"))
			return "", false
		}
		// One sentence whether the app does not exist or is not yours to
		// view: the list is the box's answer to what you may view.
		if !slices.Contains(u.front().S.Names(), w[1]) {
			say(own("no app "), quoted(w[1]), own(" that you may view here"))
			return "", false
		}
		return w[1], true
	}
	// An app's screens open in the apps tab, on the list and the app's
	// screen, neither shown on the way: shown, the app's would ask its
	// alerts and cancel a series read.
	appsTab := func(a string, vs ...model.View) {
		u.goTo(model.ScreenApps, append([]model.View{{Screen: model.ScreenApps}, {Screen: model.ScreenApp, App: a}}, vs...)...)
	}
	// Each word takes so many: more is not run, and said.
	most, known := map[string]int{"status": 2, "app": 2, "deploys": 3, "q": 1, "quit": 1, "apps": 1, "whoami": 1, "me": 1, "box": 1, "backups": 1, "alerts": 1, "rules": 2, "metrics": 3, "logs": 2, "help": 1, "keys": 1, "all": 1}[w[0]]
	if w[0] == "box" && u.several() {
		most = 2
	}
	if known && len(w) > most {
		say(own("one word too many: "), quoted(strings.Join(w[most:], " ")), own(" is more than :"+w[0]+" takes"))
		return
	}
	switch w[0] {
	case "q", "quit":
		u.App.Stop()
	case "apps":
		u.wordTab(model.ScreenApps)
	case "status", "app", "deploys":
		a, ok := app()
		if !ok {
			return
		}
		if w[0] == "deploys" && len(w) > 2 && !model.ValidVersion(w[2]) {
			say(quoted(w[2]), own(" is not a version (letters, digits, . _ -, at most 64; not starting with .)"))
			return
		}
		if w[0] == "deploys" && len(w) > 2 {
			appsTab(a, model.View{Screen: model.ScreenRecord, App: a, Version: w[2]})
			return
		}
		appsTab(a)
	case "metrics":
		if len(w) == 1 {
			if !u.mayView(model.ScreenBox) {
				// As 1 says: the box's metrics are in the box tab.
				u.notice = u.shutSays(model.ScreenBox)
				return
			}
			if u.top().Screen == model.ScreenBoxMetrics {
				return
			}
			u.goTo(model.ScreenBox, model.View{Screen: model.ScreenBox}, u.boxMetrics())
			return
		}
		// A word after it is an app's name, never the box's window: 24h
		// is a name an app may have.
		a, ok := app()
		if !ok {
			return
		}
		rng := model.SeriesRanges[0]
		if len(w) > 2 {
			if !slices.Contains(model.SeriesRanges, w[2]) {
				say(quoted(w[2]), own(" is not a window: 1h, 24h, 7d or 14d"))
				return
			}
			rng = w[2]
		}
		u.metricsRange = rng
		appsTab(a, model.View{Screen: model.ScreenMetrics, App: a, Range: rng})
	case "logs":
		a, ok := app()
		if !ok {
			return
		}
		if u.top() == (model.View{Screen: model.ScreenLogs, App: a}) {
			return
		}
		appsTab(a, u.logsView(a))
	case "whoami", "me":
		u.wordTab(model.ScreenMe)
	case "box":
		if len(w) == 1 && u.front() == nil {
			u.allWord()
			return
		}
		if len(w) == 1 {
			u.wordTab(model.ScreenBox)
			return
		}
		u.boxWord(w[1])
	case "all":
		u.allWord()
	case "backups":
		u.wordTab(model.ScreenBackups)
	case "alerts":
		u.wordTab(model.ScreenAlerts)
	case "rules":
		if len(w) == 1 {
			u.wordTab(model.ScreenRules)
			return
		}
		a, ok := app()
		if !ok {
			return
		}
		appsTab(a, model.View{Screen: model.ScreenAppRules, App: a})
	case "help", "keys":
		u.open(model.View{Screen: model.ScreenHelp})
	default:
		// The remedy first, where a narrow window cuts it last: help lists
		// the views : takes.
		say(own("? lists the : views; no command "), quoted(w[0]), own(" here"))
	}
}

// allWord is :all, and :box under all: the row's stop all, on its first tab afresh.
func (u *UI) allWord() {
	if u.tooSmall() {
		return
	}
	u.toBox(onAll)
	u.wordTab(model.ScreenBox)
}

// boxWord is :box <name>: the box whose host is name, else the one
// host name's whole leading labels begin, else the one host name
// begins, tried in that order; the first that matches any box decides.
// Where it selects none, the notice says why. :box all is :all: no
// host is all whole, since each has a dot.
func (u *UI) boxWord(name string) {
	if name == "all" {
		u.allWord()
		return
	}
	for _, match := range []func(string) bool{
		func(h string) bool { return h == name },
		func(h string) bool { return strings.HasPrefix(h, name+".") },
		func(h string) bool { return strings.HasPrefix(h, name) },
	} {
		var hit []int
		for i, b := range u.boxes {
			if match(b.S.Host) {
				hit = append(hit, i)
			}
		}
		switch {
		case len(hit) == 1:
			u.toBox(hit[0])
			return
		case len(hit) > 1:
			u.notice = model.Quoting("", name, " begins "+itoa(len(hit))+" boxes' names: type more of one", u.w-1)
			return
		}
	}
	u.notice = model.Quoting("no box ", name, " in this run", u.w-1)
}

// complete offers the views this person can reach on this box, or under
// all: no box for a viewer of apps alone, and app names from the box's
// list, neither under all. It offers logs <app> for every listed app, a
// logs grant or not: the logs screen opens on any app and says which
// grant it needs.
func (u *UI) complete(text string) []string {
	if u.promptMode != ':' || text == "" {
		return nil
	}
	all := []string{"apps", "whoami", "help", "quit"}
	front := u.front()
	if front != nil && front.S.BoxViewer() {
		all = append(all, "box", "backups", "alerts", "rules")
	}
	if u.several() {
		all = append(all, "all")
		for _, b := range u.boxes {
			all = append(all, "box "+b.S.Host)
		}
	}
	if front != nil {
		for _, a := range front.S.Names() {
			// Not "metrics <app>": offered for "me", it would stand between
			// esc and closing the line.
			all = append(all, "status "+a, "deploys "+a, "rules "+a, "logs "+a)
		}
	}
	var out []string
	for _, c := range all {
		if strings.HasPrefix(c, text) && c != text {
			out = append(out, c)
		}
	}
	if len(out) > 8 {
		out = out[:8]
	}
	return out
}
