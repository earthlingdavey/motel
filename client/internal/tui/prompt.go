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
		text = u.front().filter
	}
	door.SetInput(u.prompt, text)
	u.row2.SwitchToPage("prompt")
	u.App.SetFocus(u.prompt)
}

// promptDone is enter, esc or tab on the prompt.
func (u *UI) promptDone(k tcell.Key) {
	if k == tcell.KeyTab || k == tcell.KeyBacktab {
		return // nothing to complete: what is typed stays
	}
	text := strings.TrimSpace(door.Typed(u.prompt))
	switch {
	case u.promptMode == '/' && k == tcell.KeyEscape:
		u.front().filter = ""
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
	quoted := func(s string) model.Seg { return model.Seg{T: termtext.Quote(s), C: model.Warn} }
	// Under all, a word with an app takes the one box that lists it (of),
	// and is refused where none or several do, or a box has not listed
	// its apps yet: it never takes the box last in front.
	var of *box
	app := func() (string, bool) {
		if len(w) < 2 {
			say(own(w[0] + " needs an app: :" + w[0] + " <app>"))
			return "", false
		}
		if u.all {
			var hosts, on, unsaid []string
			for _, b := range u.boxes {
				hosts = append(hosts, b.S.Host)
			}
			names := shortNames(hosts)
			for i, b := range u.boxes {
				switch {
				case b.S.List == nil:
					why := "asking…"
					switch now := u.now(); {
					case b.S.Rank(now) == 3:
						why = b.S.BoxRow(now)[model.BColState].Text()
					case b.S.ListErr != nil:
						why = "its last read failed"
					}
					unsaid = append(unsaid, names[i]+"'s apps not known: "+why)
				case slices.Contains(b.S.Names(), w[1]):
					of = b
					on = append(on, names[i])
				}
			}
			switch {
			case len(unsaid) > 0:
				lists := "no box that answered lists it; "
				if len(on) > 0 {
					lists = "on " + boxesSaid(on) + "; "
				}
				say(quoted(w[1]), own(": "+lists+strings.Join(unsaid, "; ")+": ←→ to one first"))
			case len(on) == 0:
				say(own("no app "), quoted(w[1]), own(" that you may view on any box"))
			case len(on) == 1:
				return w[1], true
			default:
				say(quoted(w[1]), own(" is on "+itoa(len(on))+" boxes, "+boxesSaid(on)+": ←→ to one first"))
			}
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
		u.goToOf(model.ScreenApps, of, append([]model.View{{Screen: model.ScreenApps}, {Screen: model.ScreenApp, App: a}}, vs...)...)
	}
	// Each word takes so many: more is not run, and said.
	most, known := map[string]int{"status": 2, "app": 2, "deploys": 3, "q": 1, "quit": 1, "apps": 1, "whoami": 1, "me": 1, "box": 1, "backups": 1, "alerts": 1, "rules": 2, "metrics": 3, "logs": 2, "help": 1, "keys": 1, "all": 1, "boxes": 1}[w[0]]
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
		u.goTo(model.ScreenApps, model.View{Screen: model.ScreenApps})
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
		if len(w) == 1 && u.all {
			say(own("metrics alone are one box's: ←→ to one box, then 1 and g"))
			return
		}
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
		b := u.front()
		if u.all {
			b = of
		}
		if u.top() == (model.View{Screen: model.ScreenLogs, App: a}) && u.front() == b {
			return
		}
		appsTab(a, u.logsView(b, a))
	case "whoami", "me":
		u.wordTab(model.ScreenMe)
	case "box":
		if len(w) == 1 {
			u.wordTab(model.ScreenBox)
			return
		}
		// Another box of the run in front, by its name or a part of it
		// that begins no other's: the whole name, then whole leading
		// labels, as the row shortens names (dev beside dev2).
		var named, labels []int
		for i, b := range u.boxes {
			if b.S.Host == w[1] {
				labels = []int{i}
				break
			}
			if strings.HasPrefix(b.S.Host, w[1]+".") {
				labels = append(labels, i)
			}
			if strings.HasPrefix(b.S.Host, w[1]) {
				named = append(named, i)
			}
		}
		if len(labels) == 1 {
			named = labels
		}
		switch len(named) {
		case 0:
			say(own("no box "), quoted(w[1]), own(" in this run: ←→ moves along the row above the tabs"))
		case 1:
			u.toBox(named[0])
		default:
			say(quoted(w[1]), own(" begins "+itoa(len(named))+" boxes' names: type more of one"))
		}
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
	case "all", "boxes":
		if !u.several() {
			say(own("? lists the : views; no command "), quoted(w[0]), own(" here"))
			return
		}
		u.toAll()
		if w[0] == "boxes" {
			u.wordTab(model.ScreenBox)
		}
	default:
		// The remedy first, where a narrow window cuts it last: help lists
		// the views : takes.
		say(own("? lists the : views; no command "), quoted(w[0]), own(" here"))
	}
}

// complete offers the views this person can reach on this box: no box
// for a viewer of apps alone, and app names from the box's list. It
// offers logs <app> for every listed app, a logs grant or not: the logs
// screen opens on any app and says which grant it needs.
func (u *UI) complete(text string) []string {
	if u.promptMode != ':' || text == "" {
		return nil
	}
	all := []string{"apps", "whoami", "help", "quit"}
	if u.mayView(model.ScreenBox) {
		all = append(all, "box", "backups", "alerts", "rules")
	}
	names := u.boxes[u.at].S.Names()
	if u.several() {
		all = append(all, "all", "boxes")
		for _, b := range u.boxes {
			all = append(all, "box "+b.S.Host)
		}
	}
	if u.all {
		names = nil
		for _, b := range u.boxes {
			names = append(names, b.S.Names()...)
		}
		slices.Sort(names)
		names = slices.Compact(names)
	}
	for _, a := range names {
		// Not "metrics <app>": offered for "me", it would stand between
		// esc and closing the line.
		all = append(all, "status "+a, "deploys "+a, "rules "+a, "logs "+a)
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
