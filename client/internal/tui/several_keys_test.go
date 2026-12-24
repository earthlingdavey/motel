package tui

import (
	"cmp"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/smallhoursorg/motel/client/internal/tui/demo"
	"github.com/smallhoursorg/motel/client/internal/tui/door"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// rowRead is a read a box not selected makes (spec 2.5): whoami, the
// list and the watch.
func rowRead(j model.Job) bool {
	return j.Kind == model.KWhoAmI || j.Kind == model.KApps || j.Kind == model.KBoxAlerts
}

// stopOn stops the selected box with a refused key, through its own
// read.
func (h *several) stopOn() {
	b := h.u.front()
	b.client.(*demo.Fake).Set("whoami", &model.Failure{Kind: model.FailSignedOut, Message: b.S.Host + " did not accept your key"})
	h.now = h.now.Add(10 * time.Second)
	h.loop(func() { b.S.Engine.Again(h.now, model.Job{Kind: model.KWhoAmI}) })
	h.press()
}

// openers are how the twins' selected box reaches each screen.
var openers = map[model.Screen]func(h *several){
	model.ScreenApps:       func(h *several) { h.press("2") },
	model.ScreenApp:        func(h *several) { h.press("2"); h.open(app("blog")) },
	model.ScreenRecord:     func(h *several) { h.press("2"); h.open(app("blog")); h.open(record("blog", "e9a0b3f2c118")) },
	model.ScreenMe:         func(h *several) { h.press("6") },
	model.ScreenBox:        func(h *several) { h.press("1") },
	model.ScreenBackups:    func(h *several) { h.press("4") },
	model.ScreenAlerts:     func(h *several) { h.press("3") },
	model.ScreenRules:      func(h *several) { h.press("5") },
	model.ScreenAppRules:   func(h *several) { h.press("2"); h.open(app("hostile")); h.press("r") },
	model.ScreenMetrics:    func(h *several) { h.press("2"); h.open(app("blog")); h.press("g") },
	model.ScreenBoxMetrics: func(h *several) { h.press("1", "g") },
	model.ScreenLogs:       func(h *several) { h.press("2"); h.open(app("blog")); h.press("l") },
	model.ScreenHelp:       func(h *several) { h.press("2", "?") },
	model.ScreenBoxes:      func(h *several) { h.typeIn(":all"); h.press(tcell.KeyDown) },
	model.ScreenAllApps:    func(h *several) { h.typeIn(":all"); h.press("2", tcell.KeyDown) },
	model.ScreenAllAlerts:  func(h *several) { h.typeIn(":all"); h.press("3", tcell.KeyDown) },
	model.ScreenAllBackups: func(h *several) { h.typeIn(":all"); h.press("4", tcell.KeyDown) },
	model.ScreenRefused:    func(h *several) { h.stopOn() },
	model.ScreenStopHelp:   func(h *several) { h.stopOn(); h.press("?") },
}

// keyActs is what each binding of a run of several boxes acts on (spec
// 2.7), by its keys and words: "box", the selected box alone; "cursor",
// the list's cursor; "enter", which box is selected, the cursor's; "tab",
// "sort", "wrap", "window", a setting of the run's; "move", which box
// is selected; "quit", the run; "every", each box, for its row;
// "stopped", each stopped box.
var keyActs = map[string]string{
	"enter|open the app":                                                                            "box",
	"enter|open the deploy's record":                                                                "box",
	"enter|select the box the cursor is on":                                                         "enter",
	"enter|open the app the cursor is on, on its box":                                               "enter",
	"enter|go to the box of the alert the cursor is on":                                             "enter",
	"enter|go to that box's backups":                                                                "enter",
	"d|its newest deploy record if it failed, else the app":                                         "box",
	"d|the newest deploy's record":                                                                  "box",
	"g|its numbers over time: memory, cpu, requests, 5xx share, p95":                                "box",
	"g|its numbers over time: every app's memory and cpu, moteld's, requests, 5xx share, disk free": "box",
	"t|another window: 1h, 24h, 7d, 14d":                                                            "window",
	"l|its own lines, as the box's journal holds them, followed (a logs grant)":                     "box",
	"r|its alert rules, as :rules <app> lists them":                                                 "box",
	"/|filter by name; /! keeps only marked rows":                                                   "box",
	"/|filter every box's apps by name; /! keeps only apps with a mark of their own":                "box",
	"s|sort: attention, name, memory, 5xx":                                                          "sort",
	"w|wrap long lines (off: a line stays a line)":                                                  "wrap",
	"p n|the previous (older) and next deploy's record":                                             "box",
	"j k ↑ ↓|move (scroll the log tail on a record)":                                                "box",
	"j k ↑ ↓|put a cursor on the first row in view, then move it":                                   "cursor",
	"PgUp PgDn Home End|the same, by a page, to the start or the end":                               "cursor",
	"j k ↑ ↓|scroll a row; scrolled up, held where it is as lines arrive":                           "box",
	"PgUp PgDn Home|scroll by a page, to the oldest line held":                                      "box",
	"End|the newest line, following again":                                                          "box",
	"PgUp PgDn Home End|move by a page, to the start or the end":                                    "box",
	"PgUp PgDn Home End|scroll the overlay":                                                         "box",
	"↑ ↓|scroll":                                                                                    "box",
	"↑ ↓|scroll the overlay":                                                                        "box",
	"c|the motel command for this view":                                                             "box",
	"y|what the box said, as JSON":                                                                  "box",
	"P|quit and print it (safe on a terminal)":                                                      "quit",
	"P|quit, and print the person line below the prompt (a refused key)":                            "quit",
	"ctrl-r|ask the box again now, for what this screen shows":                                      "box",
	"r|ask again, with a token signed afresh (once in 5 s)":                                         "box",
	"c|the motel command for the apps of the box the cursor is on":                                  "box",
	"y|what that box said of its apps, as JSON":                                                     "box",
	"c|the motel command for that box's alerts, or with app grants only for that app's":             "box",
	"y|what that box said of its alerts, or of that app's, as JSON":                                 "box",
	"c|the motel command for that box's backups":                                                    "box",
	"y|what that box said of its backups, as JSON":                                                  "box",
	"ctrl-r|ask every box that is not stopped again now, for what the lists show":                   "every",
	"r|ask every stopped box again, with a token signed afresh (once in 5 s)":                       "stopped",
	"1 2 3 4 5 6|a tab as it was left: box, apps, alerts, backups, rules, me":                       "tab",
	"tab shift-tab|the next, the previous tab you may view":                                         "tab",
	"← →|the stop before, the stop after, in the row above the tabs":                                "move",
	":|go to a view (Tab completes)":                                                                "box",
	"esc|after enter on a list under all: back to that list":                                        "box",
	"esc|back one screen in this tab; never quits":                                                  "box",
	"esc|close the overlay":                                                                         "box",
	"esc|back to why every read stopped":                                                            "box",
	"?|the keys of this screen":                                                                     "box",
	"q|quit":                                                                                        "quit",
}

// untouched is what a key must not change of a box not selected: its
// places, filter, rows, cursors, last app, tabs seen, its signing and
// stop, and the reads asked of it.
func (h *several) untouched(b *box) string {
	var s string
	h.loop(func() {
		var places []string
		for _, t := range tabs {
			places = append(places, fmt.Sprint(b.places[t.screen].stack, len(b.places[t.screen].scrolls)))
		}
		stop, _ := b.S.StopUp()
		s = fmt.Sprint(places, b.filter, len(b.appRows), len(b.deployRows), b.appAt, b.deployAt, b.lastFocused, b.viewed, b.S.Signing, stop, b.S.Engine.Stopped(),
			len(b.client.(*demo.Fake).Calls))
	})
	return s
}

// TestKeysActOnSelected: every binding of a run of several boxes,
// pressed where it works on the selected box, and each of the lists' own
// keys on each list, leaves the other box as
// it was: its places, filter, rows, cursors, stop and reads; the
// run-wide rows change the run's setting, ← → the selection, enter on the
// list the selection and the tab, and the cursor's keys nothing but the
// cursor; ctrl-r on each list asks the other box for its row's reads
// (listReads) and no more, and r, with no box stopped, nothing. A binding with no entry in keyActs fails,
// and so does one that works on no screen openers reaches. Keys pressed on one
// box for 11 minutes keep the other from pausing.
func TestKeysActOnSelected(t *testing.T) {
	t.Parallel()
	type at struct {
		binding
		on model.Screen
	}
	var tries []at
	for _, k := range keyTable(true) {
		on := slices.DeleteFunc(slices.Clone(k.on), func(s model.Screen) bool { return !slices.Contains(onList, s) })
		if len(on) != len(k.on) {
			// Not a list's own key: the first screen it works on.
			on = slices.DeleteFunc(slices.Clone(k.on), func(s model.Screen) bool { return openers[s] == nil })
			on = on[:min(1, len(on))]
		}
		if len(on) == 0 || slices.ContainsFunc(on, func(s model.Screen) bool { return openers[s] == nil }) {
			t.Fatalf("%s (%s): no screen to press it on", k.keys, k.what)
		}
		for _, s := range on {
			tries = append(tries, at{k, s})
		}
	}
	for _, k := range tries {
		on := k.on
		act, ok := keyActs[k.keys+"|"+k.what]
		if !ok {
			t.Errorf("%s (%s): no expectation in keyActs", k.keys, k.what)
			continue
		}
		var key any
		for _, p := range probes() {
			var ev *tcell.EventKey
			switch x := p.key.(type) {
			case string:
				ev = tcell.NewEventKey(tcell.KeyRune, []rune(x)[0], tcell.ModNone)
			case tcell.Key:
				ev = tcell.NewEventKey(x, 0, tcell.ModNone)
			}
			if k.match(ev) {
				key = p.key
				break
			}
		}
		if key == nil {
			t.Fatalf("%s (%s): no key to press it with", k.keys, k.what)
		}
		h := startBoxes(t, 80, 24, 2, twins)
		h.press()
		other := h.box(1)
		openers[on](h)
		if k.overlay == open {
			h.press("c")
		}
		if h.top().Screen != on {
			t.Fatalf("%s (%s): opened %v, not %v", k.keys, k.what, h.top(), on)
		}
		// Past AgainAfter, so a read asked again of the other box would
		// be made at once.
		h.now = h.now.Add(model.AgainAfter)
		h.press()
		before := h.untouched(other)
		var setting string
		run := func() {
			h.loop(func() {
				setting = fmt.Sprint(h.u.tab, h.u.sort, h.u.wrap, cmp.Or(h.u.metricsRange, model.SeriesRanges[0]), h.u.at)
			})
		}
		run()
		was := setting
		if act == "quit" {
			h.quit([]rune(key.(string))[0])
			continue
		}
		h.press(key)
		after := h.untouched(other)
		if act == "every" {
			calls, want := other.client.(*demo.Fake).Calls, listReads(on, 0)
			if got := readsOf(other.client.(*demo.Fake), len(calls)-len(want)); !sameJobs(got, want) || after != strings.TrimSuffix(before, fmt.Sprint(len(calls)-len(want)))+fmt.Sprint(len(calls)) {
				t.Errorf("%s on a list: the other box's last reads are %+v, and it went from\n%s\nto\n%s", k.keys, got, before, after)
			}
			after = before
		}
		if act == "enter" && h.at() != 0 {
			t.Errorf("enter on the list, the cursor on its top row, selected %d, want the first box", h.at())
		}
		if act == "enter" && on == model.ScreenAllApps && h.top() != app("billing") {
			t.Errorf("enter on every box's apps, the cursor on its top row, opened %v, want billing", h.top())
		}
		if act == "enter" && on == model.ScreenAllAlerts && (h.top() != model.View{Screen: model.ScreenAlerts}) {
			t.Errorf("enter on every box's alerts opened %v, want the box's", h.top())
		}
		if act == "enter" && on == model.ScreenAllBackups && (h.top() != model.View{Screen: model.ScreenBackups}) {
			t.Errorf("enter on every box's backups opened %v, want the box's", h.top())
		}
		if act == "move" {
			after = before
			if h.at() != 1 {
				t.Errorf("%s: the selection is %d", k.keys, h.at())
			}
		}
		if after != before {
			t.Errorf("%s (%s) on %v changed the box not selected:\n%s\n%s", k.keys, k.what, on, before, after)
		}
		run()
		if moved := setting != was; moved != !slices.Contains([]string{"box", "cursor", "every", "stopped"}, act) {
			t.Errorf("%s (%s), %s: the run's settings went from %s to %s", k.keys, k.what, act, was, setting)
		}
	}

	h := startBoxes(t, 80, 24, 2, twins)
	h.press()
	for range 11 {
		h.now = h.now.Add(time.Minute)
		h.press("x")
	}
	if h.box(1).S.Engine.Idle(h.now) || h.box(1).st.Link == model.LinkPaused {
		t.Error("after 11 minutes of keys on one box, the other is paused")
	}
}

// TestBoxWord: :box <name>, every row of spec 5.4: all is :all, and a
// host that begins all is reached by more of its name; a whole host,
// whole leading labels and a start select its box, tried in that order;
// the selected box, nothing, its reads then and for a minute after as
// with no :box, and the screen as drawn; several at the first level
// that matches, or none, say so; a second word is one too many. The
// typed name is cut in its middle at 60 columns and the words stay
// whole. : completes box <host> for each box, and with one box none.
func TestBoxWord(t *testing.T) {
	t.Parallel()
	hosts := []string{"dev.example.com", "allegro.example.com", "prod.eu.example.com", "prod.us.example.com", "shop.example.com", "shopfront.example.com", "shop.example.com.au"}
	h := startBoxes(t, 60, 16, len(hosts), func(fbs []demo.FakeBox) {
		for i := range fbs {
			f := &demo.Fake{Now: fbs[i].Fake.Now, Host: hosts[i]}
			f.Body("whoami.json", strings.Replace(boxWhoami, "@BOX@", hosts[i], 1))
			fbs[i] = demo.FakeBox{Host: hosts[i], Fake: f}
		}
	})
	h.press()
	crumb := func() string { return strings.Split(h.screen(), "\n")[3] }
	calls := func() (n int) {
		for _, f := range h.fakes {
			n += len(f.Calls)
		}
		return n
	}
	for _, c := range []struct {
		typed string
		at    int
		says  string
	}{
		{"all", -1, ""},
		{"all", -1, ""},
		{"all b", -1, `one word too many: "b" is more than :box takes`},
		{"alle", 1, ""},
		{"dev.example.com", 0, ""},
		{"prod.eu", 2, ""},
		{"prod.eu", 2, ""},
		{"prod", 2, `"prod" begins 2 boxes' names: type more of one`},
		{"shop", 2, `"shop" begins 2 boxes' names: type more of one`},
		{"shop.example.com", 4, ""},
		{"sh", 4, `"sh" begins 3 boxes' names: type more of one`},
		{"shopf", 5, ""},
		{"x", 5, `no box "x" in this run`},
		{"prod.us.example.com", 3, ""},
		{"a b", 3, `one word too many: "b" is more than :box takes`},
	} {
		was, asked := h.at(), calls()
		h.typeIn(":box " + c.typed)
		if got := h.at(); got != c.at {
			t.Errorf(":box %s selected box %d, want %d", c.typed, got, c.at)
		}
		if got := strings.TrimSpace(crumb()); c.says != "" && got != c.says {
			t.Errorf(":box %s says %q, want %q", c.typed, got, c.says)
		}
		var notice string
		h.loop(func() { notice = h.u.notice.Text() })
		if c.says == "" && notice != "" {
			t.Errorf(":box %s says %q", c.typed, notice)
		}
		if was == c.at && calls() != asked {
			t.Errorf(":box %s, which moves nothing, asked %d reads", c.typed, calls()-asked)
		}
	}
	// Nor does it later: the selected box's reads for a minute after it
	// are those after a : line closed with esc.
	after := func(keys func(h *several)) []demo.Call {
		h := startBoxes(t, 60, 16, 2, nil)
		h.press()
		h.now = h.now.Add(7 * time.Second)
		mark := len(h.fakes[0].Calls)
		keys(h)
		for range 70 {
			h.now = h.now.Add(time.Second)
			h.pumpUnseen()
		}
		return slices.Clone(h.fakes[0].Calls[mark:])
	}
	if a, b := after(func(h *several) { h.typeIn(":box " + demo.DevHost) }), after(func(h *several) { h.press(":", tcell.KeyEscape) }); !slices.Equal(a, b) {
		t.Errorf(":box naming the selected box changed its reads:\n%v\nwant\n%v", a, b)
	}
	// Nor what is drawn, a list scrolled past its top included.
	sc := startBoxes(t, 60, 16, 2, nil)
	sc.press()
	sc.press(tcell.KeyRight, tcell.KeyEnd, "k", "k", "k", "k", "k")
	var off int
	sc.loop(func() { off, _ = sc.u.apps.GetOffset() })
	if off == 0 {
		t.Fatal("the apps list is not scrolled past its top")
	}
	before := sc.screen()
	sc.typeIn(":box " + demo.ProdHost)
	if got := sc.screen(); sc.at() != 1 || got != before {
		t.Errorf(":box naming the selected box changed the screen:\n%s\nwas\n%s", got, before)
	}

	long := strings.Repeat("y", 300)
	h.typeIn(":box " + long)
	if got := crumb(); !strings.HasPrefix(got, `no box "yy`) || !strings.HasSuffix(got, `yy" in this run`) || !strings.Contains(got, "…") || len([]rune(got)) > 59 {
		t.Errorf("a 300-character name at 60 columns: %q", got)
	}
	begins := model.Quoting("", long, " begins 3 boxes' names: type more of one", 59).Text()
	if !strings.HasPrefix(begins, `"yy`) || !strings.HasSuffix(begins, `yy" begins 3 boxes' names: type more of one`) || len([]rune(begins)) > 59 {
		t.Errorf("the begins notice of a 300-character name at 60 columns: %q", begins)
	}
	var got []string
	h.loop(func() { h.u.promptMode = ':'; got = h.u.complete("box "); h.u.promptMode = 0 })
	want := []string{}
	for _, host := range hosts {
		want = append(want, "box "+host)
	}
	if !slices.Equal(got, want) {
		t.Errorf(": completes %q, want %q", got, want)
	}

	one := start(t, 60, 16, nil)
	one.loop(func() { one.u.promptMode = ':'; got = one.u.complete("box ") })
	if len(got) != 0 {
		t.Errorf("with one box, : completes %q", got)
	}
	one.press(":box prod", tcell.KeyEnter)
	if got := strings.TrimSpace(strings.Split(one.screen(), "\n")[2]); got != `one word too many: "prod" is more than :box takes` {
		t.Errorf("with one box, :box prod says %q", got)
	}
}

// linkWords is a word of help's BOXES for each Link state that gives the
// row a reason (spec 2.3), "" for none.
//
//exhaustive:enforce
var linkWords = map[model.Link]string{
	model.LinkSignedOut: "stopped", model.LinkNotSigned: "stopped", model.LinkBadCert: "stopped", model.LinkOtherKey: "stopped",
	model.LinkUnheardSilent: "not answering", model.LinkSilent: "not answering", model.LinkRefusedFirst: "refusing every read",
	model.LinkRetrying: "stopped", model.LinkSlowed: "slowed", model.LinkUnheard: "slow", model.LinkSlow: "slow",
	model.LinkWaiting: "waited for", model.LinkPausedBlind: "paused with no fresh read", model.LinkRefused: "refusing a read",
	model.LinkAsking: "still asking",
	model.LinkTouch:  "", model.LinkSigning: "", model.LinkPaused: "", model.LinkBack: "", model.LinkLive: "",
}

// alertsWords is linkWords for the Alerts states.
//
//exhaustive:enforce
var alertsWords = map[model.Alerts]string{
	model.AlertsFiring: "a critical alert fires", model.AlertsFiringOld: "a critical alert fires",
	model.AlertsNotKnown: "alerts not known", model.AlertsQuietOld: "their count old", model.AlertsQuietMore: "not whole",
	model.AlertsQuietMoreOld: "not whole", model.AlertsAsking: "still asking",
	model.AlertsNoMonitor: "no alerts are watched", model.AlertsNothingToWatch: "no alerts are watched",
	model.AlertsQuiet: "",
}

// lookWords is linkWords for what the list of apps says.
//
//exhaustive:enforce
var lookWords = map[model.Look]string{
	model.LookAsking: "still asking", model.LookNotKnown: "the list of apps not known", model.LookOld: "the list of apps not known, old",
	model.LookNoSummary: "without what each app needs, as from a box older than v0.8.0", model.LookKnown: "",
}

// appWords is linkWords for the worst mark an app gives its box.
var appWords = map[model.Mark]string{
	model.MarkBroken: "or an app has ✖ on its apps tab", model.MarkLook: "or an app has ▲ there",
	model.MarkMoving: "a deploy is on its way", model.MarkNone: "",
}

// boxesHelp is help's BOXES paragraph, whole.
const boxesHelp = "BOXES   every box found when motel started, on the row under the title, after all, the one in front in [ ]. After each its mark: " +
	"✖ stopped, refusing every read, or not answering; " +
	"✖ a critical alert fires, or an app has ✖ on its apps tab; " +
	"▲ a warning fires, or an app has ▲ there, and ? after ✖ or ▲ when the count or the list it is from is old; " +
	"? slow, slowed, waited for or refusing a read, paused with no fresh read, alerts not known, or their count old or not whole, or the list of apps not known, old, or without what each app needs, as from a box older than v0.8.0; " +
	"⟳ a deploy is on its way; … still asking; · no alerts are watched; " +
	"no mark: no alert fires and no app needs a look, by fresh reads. " +
	"‹+2 and +3› count boxes that do not fit, with the worst mark among them. " +
	"A mark is reversed while an alert is new on its box, or on a box it counts, until a key is pressed on that box or on all. " +
	"← and → the stop before and after, from any screen; :box <name> a box by name, :all the list. " +
	"The tab is kept where that box opens it, else apps, and apps when the box answered about another key. " +
	"Each box keeps each tab's screens, and is read only for its mark while another box is in front\n"

// listHelp is help's LIST paragraph, whole.
const listHelp = "\nLIST    under all, tab 1 has a row for each box, with its mark as BOXES gives it, worst first. " +
	"STATE how it answers; APPS how many you may view there; LOOK how many of them need a look, by the rule of its apps tab; " +
	"ALERTS how many fire; AGE how long ago the box last answered; RELEASE the motel it runs, a long release cut with …; YOU your roles there. " +
	"? after a number or a release: it is old; + after ALERTS: there may be more; ? alone: not known; … still asking; — not read yet. " +
	"stale: or whoami failed: before YOU: the roles as last read. ↓ or ↑ picks a row, and enter selects its box. " +
	"Tab 2 has a row for each app of every box and tab 3 one for each alert, worst first; enter opens it on its box. " +
	"not all shown: names the boxes that may have more than is here, and why; in part: some of it is not here. " +
	"· held: silenced, or held back by the box, so it tells no one. ? after a mark or a word: it is old, as is a row marked ? alone with a ? after its word. " +
	"SINCE ahead: the start is after this machine's clock. " +
	"Tab 4 has a row for each box, by what it says of its own backups, worst first; enter opens its backups. " +
	"BACKUPS is the box's verdict, or why there is none. ▲ where the box's own tab marks something; LOOK AT names it: the box, then the apps. " +
	"FRESH how many of the apps in its backups have one under 3 hours old; OLDEST the oldest of them; AGE how long ago the box said so. " +
	"healthy with none: a fresh answer with every app fresh, nothing marked and no warning. " +
	"The mark is of the backups alone, and an alert about a backup can come up to 5 minutes after this tab shows it\n"

// TestHelpOfSeveral: with several boxes help's BOXES is boxesHelp, with
// every BoxNeed's words in order, and each state of the link, the alerts and
// the list of apps that gives the row a mark has its word in the words
// of its need; after each arrival the tab is the one BOXES gives; the
// LIST names every column of the list, in its order; the
// key line, the :box and :all lines, what is said of a box's views under
// all, TABS, ALERTS and the stop help say what is true with a row of
// boxes, and with one box help is as it was. Help opened under all lists
// the keys that work there.
func TestHelpOfSeveral(t *testing.T) {
	t.Parallel()
	marks := strings.Split(model.RowWords(), "; ")
	says := func(what string, b model.BoxStatus, w string) {
		t.Helper()
		need := model.NewBoxesView([]*model.Session{{Host: demo.Host}}, []model.BoxStatus{b}, 80, door.Width).Rows[0].Need
		if w != "" && !strings.Contains(marks[need], w) || w == "" && need != model.NeedNone {
			t.Errorf("%s gives %v, whose words %q do not say %q", what, need, marks[need], w)
		}
	}
	well := model.BoxStatus{Link: model.LinkLive, Alerts: model.AlertsQuiet, Look: model.BoxLook{Look: model.LookKnown, Worst: model.MarkNone}}
	for l, w := range linkWords {
		b := well
		b.Link = l
		says(fmt.Sprintf("Link %v", l), b, w)
	}
	for a, w := range alertsWords {
		b := well
		b.Alerts = a
		says(fmt.Sprintf("Alerts %v", a), b, w)
	}
	b := well
	b.Alerts, b.Firing.Worst = model.AlertsFiring, model.MarkLook
	says("a warning", b, "a warning fires")
	b.Alerts = model.AlertsFiringOld
	says("a warning by an old count", b, "? after ✖ or ▲ when the count or the list it is from is old")
	for l, w := range lookWords {
		b := well
		b.Look.Look = l
		says(fmt.Sprintf("Look %v", l), b, w)
	}
	for m, w := range appWords {
		b := well
		b.Look.Worst = m
		says(fmt.Sprintf("an app marked %q", m.Glyph()), b, w)
	}

	rest := listHelp
	for _, c := range model.BoxColHeads[1:] {
		_, after, ok := strings.Cut(rest, c+" ")
		if !ok {
			t.Errorf("LIST does not name %s after the columns before it", c)
			continue
		}
		rest = after
	}

	h := startBoxes(t, 80, 24, 9, nil)
	h.press()
	var help, one string
	h.loop(func() { help = h.u.help() })
	single := start(t, 100, 30, nil)
	single.loop(func() { one = single.u.help() })
	for _, s := range []string{
		boxesHelp,
		"\n box <name>                   that box (its host, or enough of its start)\n",
		"\n all                          every box, a row each\n",
		listHelp,
		"TABS    1 box, or 1 boxes under all  2 apps",
		"Under all, box and all give the list of boxes, apps every box's apps, alerts every box's alerts, backups every box's backups, and the views of one box, tabs 5 and 6 among them, are refused or say so: ←→ to one box first.\n",
		"the box's metrics in the box tab. Under all, tabs 5 and 6 are one box's\n",
		"← →                 the stop before, the stop after, in the row above the tabs",
		"6 me, on the row under the boxes, the one in front",
		"and on its first screen does nothing, but on the page enter opened from a list under all, esc goes back to that list: its footer says esc to all, and :apps is that box's list. An app's screens",
		"how many fire on the box in front, or on every box under all, that you may see",
		"? when the count is old or not known, + when there may be more, as where a box's count is not known. The terminal",
	} {
		if !strings.Contains(help, s) {
			t.Errorf("help with several boxes does not say %q", s)
		}
		if strings.Contains(one, s) {
			t.Errorf("help with one box says %q", s)
		}
	}
	for _, s := range []string{"on its first screen does nothing. An app's screens", "6 me, on the row under the title, the one", "how many fire that you may see"} {
		if !strings.Contains(one, s) || strings.Contains(help, s) {
			t.Errorf("%q: with one box %v, with several %v", s, strings.Contains(one, s), strings.Contains(help, s))
		}
	}
	for _, s := range []model.Screen{model.ScreenApps, model.ScreenApp, model.ScreenRecord, model.ScreenMe, model.ScreenBox, model.ScreenBackups, model.ScreenAlerts, model.ScreenRules, model.ScreenAppRules, model.ScreenMetrics, model.ScreenBoxMetrics, model.ScreenLogs, model.ScreenHelp, model.ScreenRefused, model.ScreenStopHelp, model.ScreenOneBox, model.ScreenBoxes, model.ScreenAllApps, model.ScreenAllAlerts, model.ScreenAllBackups} {
		if !strings.Contains(listKeys(keyTable(true), s), "← →") || strings.Contains(keyHelp(s), "← →") {
			t.Errorf("screen %v: ← → listed with several %v, with one %v", s, strings.Contains(listKeys(keyTable(true), s), "← →"), strings.Contains(keyHelp(s), "← →"))
		}
	}
	h.press(tcell.KeyLeft, "5", "?")
	var page string
	h.loop(func() { page = h.u.help() })
	works := " 1 2 3 4 5 6         a tab as it was left: box, apps, alerts, backups, rules, me\n" +
		" tab shift-tab       the next, the previous tab you may view\n" +
		" ← →                 the stop before, the stop after, in the row above the tabs\n" +
		" :                   go to a view (Tab completes)\n" +
		" ?                   the keys of this screen\n" +
		" q                   quit\n"
	if h.at() != -1 || !strings.HasPrefix(page, "KEYS OF THE SCREEN BELOW\n"+works+"\nVIEWS") {
		t.Errorf("help under all does not list its keys alone:\n%s", page)
	}
	h.press("1", "?")
	h.loop(func() { page = h.u.help() })
	works = " enter               select the box the cursor is on\n" +
		" j k ↑ ↓             put a cursor on the first row in view, then move it\n" +
		" PgUp PgDn Home End  the same, by a page, to the start or the end\n" +
		" PgUp PgDn Home End  scroll the overlay (with c or y open)\n" +
		" ↑ ↓                 scroll the overlay (with c or y open)\n" +
		" c                   the motel command for the apps of the box the cursor is on\n" +
		" y                   what that box said of its apps, as JSON\n" +
		" P                   quit and print it (safe on a terminal) (with c or y open)\n" +
		" ctrl-r              ask every box that is not stopped again now, for what the lists show\n" +
		" r                   ask every stopped box again, with a token signed afresh (once in 5 s)\n" +
		strings.Replace(works, " ?  ", " esc                 close the overlay (with c or y open)\n ?  ", 1)
	if !strings.HasPrefix(page, "KEYS OF THE SCREEN BELOW\n"+works+"\nVIEWS") {
		t.Errorf("help over the list does not list its keys alone:\n%s", page)
	}
	h.press("2", "?")
	h.loop(func() { page = h.u.help() })
	const filters = " /                   filter every box's apps by name; /! keeps only apps with a mark of their own\n"
	works = strings.Replace(works, "select the box the cursor is on\n", "open the app the cursor is on, on its box\n"+filters, 1)
	if !strings.HasPrefix(page, "KEYS OF THE SCREEN BELOW\n"+works+"\nVIEWS") {
		t.Errorf("help over every box's apps does not list its keys alone:\n%s", page)
	}
	h.press("3", "?")
	h.loop(func() { page = h.u.help() })
	works = strings.NewReplacer(filters, "", "open the app the cursor is on, on its box", "go to the box of the alert the cursor is on",
		"the motel command for the apps of the box the cursor is on", "the motel command for that box's alerts, or with app grants only for that app's",
		"what that box said of its apps, as JSON", "what that box said of its alerts, or of that app's, as JSON").Replace(works)
	if !strings.HasPrefix(page, "KEYS OF THE SCREEN BELOW\n"+works+"\nVIEWS") {
		t.Errorf("help over every box's alerts does not list its keys alone:\n%s", page)
	}
	h.press("4", "?")
	h.loop(func() { page = h.u.help() })
	works = strings.NewReplacer("go to the box of the alert the cursor is on", "go to that box's backups",
		"the motel command for that box's alerts, or with app grants only for that app's", "the motel command for that box's backups",
		"what that box said of its alerts, or of that app's, as JSON", "what that box said of its backups, as JSON").Replace(works)
	if !strings.HasPrefix(page, "KEYS OF THE SCREEN BELOW\n"+works+"\nVIEWS") {
		t.Errorf("help over every box's backups does not list its keys alone:\n%s", page)
	}
	h.press(tcell.KeyRight)
	stopSays := "Every read of this box is stopped, so nothing of it opens from here: no view, no command or answer overlay, no : line. ← and → leave this box. r asks again; once the box answers, about this key and this box, the screens come back."
	if !strings.HasSuffix(stopHelp(true), stopSays) || strings.Contains(stopHelp(false), "← and →") {
		t.Errorf("the stop help's sentence:\n%s\n%s", stopHelp(true), stopHelp(false))
	}

	for _, digit := range []string{"1", "2", "3", "4", "5", "6"} {
		for _, key := range []tcell.Key{tcell.KeyRight, tcell.KeyLeft} {
			h.press(digit)
			for range len(h.u.boxes) + 1 {
				was := h.tab()
				h.press(key)
				b := h.u.front()
				if b == nil {
					if got := h.tab(); got != was {
						t.Errorf("from tab %v, %v to all: tab %v", was, key, got)
					}
					continue
				}
				var want model.Screen
				h.loop(func() {
					want = was
					if stop, why := b.S.StopUp(); stop && why == model.NotThisKey || !opens(b.S.Access(), was) {
						want = model.ScreenApps
					}
				})
				if got := h.tab(); got != want {
					t.Errorf("from tab %v, %v to %s: tab %v, want %v", was, key, b.S.Host, got, want)
				}
			}
		}
	}
}

// TestSelectionMovesOnlyByKey: by the source, a selector named at is
// written only in toBox and one named boxes nowhere, written being the
// target of an assignment, ++ or --, & or a range clause, in
// parentheses or indexed; either is read only in the functions spec
// 7.1 and phase 2's 3.2 list, and boxes in show, which tells each engine
// whether every box's backups are in front; u.toBox is called only from stepBox,
// boxWord, allWord, enterBox and toList, u.toList only from the table of
// a run of several's keys, u.enterBox, u.askAll and u.retry only from
// the table of keys,
// u.stepBox only from the ← → binding, and in run.go u.front only from
// applied. A walk over names holds these forms and no more: that the
// selection moves only by a key is held by behaviour, in
// TestKeysActOnSelected and TestWrongBox.
func TestSelectionMovesOnlyByKey(t *testing.T) {
	t.Parallel()
	reads := []string{"front", "toBox", "stepBox", "several", "newUI", "Run", "render", "rowOf", "boxRow", "boxWord", "complete", "tick", "key", "now", "renderList", "enterBox", "target", "overList", "askAll", "retry"}
	fset := token.NewFileSet()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range file.Decls {
			name := ""
			switch d := d.(type) {
			case *ast.FuncDecl:
				name = d.Name.Name
			case *ast.GenDecl:
				for _, s := range d.Specs {
					if v, ok := s.(*ast.ValueSpec); ok {
						name = "var " + v.Names[0].Name
					}
				}
			}
			ast.Inspect(d, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.AssignStmt, *ast.IncDecStmt, *ast.UnaryExpr, *ast.RangeStmt:
					var set []ast.Expr
					switch n := n.(type) {
					case *ast.AssignStmt:
						set = n.Lhs
					case *ast.IncDecStmt:
						set = []ast.Expr{n.X}
					case *ast.UnaryExpr:
						if n.Op == token.AND {
							set = []ast.Expr{n.X}
						}
					case *ast.RangeStmt:
						set = []ast.Expr{n.Key, n.Value}
					}
					// Any selector named at or boxes, whatever it is taken
					// from, in parentheses or indexed: the package has no
					// other selectors of those names.
					for _, l := range set {
						l = ast.Unparen(l)
						if x, ok := l.(*ast.IndexExpr); ok {
							l = ast.Unparen(x.X)
						}
						if s, ok := l.(*ast.SelectorExpr); ok && (s.Sel.Name == "at" && name != "toBox" || s.Sel.Name == "boxes") {
							t.Errorf("%s: %s sets %s", fset.Position(n.Pos()), name, s.Sel.Name)
						}
					}
				case *ast.SelectorExpr:
					if (n.Sel.Name == "boxes" && name != "show" || n.Sel.Name == "at") && !slices.Contains(reads, name) {
						t.Errorf("%s: %s reads %s", fset.Position(n.Pos()), name, n.Sel.Name)
					}
				case *ast.CallExpr:
					s, ok := n.Fun.(*ast.SelectorExpr)
					if !ok || !isU(s.X) {
						return true
					}
					seen[s.Sel.Name+" in "+name]++
					switch {
					case s.Sel.Name == "toBox" && name != "stepBox" && name != "boxWord" && name != "allWord" && name != "enterBox" && name != "toList",
						(s.Sel.Name == "enterBox" || s.Sel.Name == "askAll" || s.Sel.Name == "retry") && name != "var bindings",
						(s.Sel.Name == "stepBox" || s.Sel.Name == "toList") && name != "var boxKeys",
						s.Sel.Name == "front" && f == "run.go" && name != "applied":
						t.Errorf("%s: %s calls %s", fset.Position(n.Pos()), name, s.Sel.Name)
					}
				}
				return true
			})
		}
	}
	for _, c := range []string{"toBox in stepBox", "toBox in boxWord", "toBox in allWord", "toBox in enterBox", "enterBox in var bindings", "askAll in var bindings", "retry in var bindings", "stepBox in var boxKeys", "toBox in toList", "toList in var boxKeys", "front in applied"} {
		if seen[c] == 0 {
			t.Errorf("the source walk did not see %s", c)
		}
	}
}

func isU(e ast.Expr) bool { id, ok := e.(*ast.Ident); return ok && id.Name == "u" }

// TestWrongBox: a random walk of keys, : words and waits over all and
// three boxes whose data differ, three steps in ten a key bound on the
// screen the walk is on, or on the list one ↓, one enter and one c. After each
// step nothing drawn but the row is another box's (any box's under all,
// but for a row of the list of boxes that begins with that box's host, and
// a row of the lists of apps, alerts and backups that begins with its short name), every read
// made of a box not selected is a row read, or its backups, for a viewer of
// the box, while tab 4 is in front, the selection moved only on
// ←, →, :box, :all, esc to all where the footer drawn says so, which puts
// back what the box had before enter, or enter with a cursor on a list as last drawn, to
// the box of that row and, on the list of apps, to its app, on that of
// alerts to its alerts, on that of backups to its backups, every box but
// the one the step began on keeps what it had (keeps), but for the one
// whose page enter opened, and that one too on ← or →, and no box but the one arrived
// at has its engine told of another app; and a step that begins and
// ends on all makes no read but by a wait, by coming to tab 4, which may
// ask each box for its backups once, or by ctrl-r on a list, which
// asks each box for whoami, its apps and the box's alerts, and on tab 4 its
// backups, once each at most, and no more: all three are viewed. None of the three stops, so r
// asks nothing. c or y on a list opens an overlay of the box whose row the
// cursor was drawn on; it names that box, and gives the command of its apps,
// of its alerts or of its backups, until it closes, and what is drawn in it is that box's. The walk begins with steps
// that do not vary: a cursor of its own on each box, all by each end
// and by a word, every key there with the reads old enough to be made
// again, the list's keys with a cursor and enter, and each way off it. Each kind of check is counted, and the
// walk fails under a floor for each. The seed differs by run, so CI
// walks another 200 steps each time, and is logged, so a failing walk
// can be run again.
var walkSeed = flag.Uint64("walkseed", 0, "TestWrongBox's seed; 0 takes one from the clock")

// keeps is what a move leaves of b, in front or not: each tab's stack
// and scrolls, the filter and both tables' cursors.
func (h *several) keeps(b *box) string {
	var s string
	h.loop(func() {
		front := h.u.front() == b
		var places []string
		for _, t := range tabs {
			p := b.places[t.screen]
			rows := make([]int, len(p.stack))
			for d := range p.stack {
				rows[d] = p.scrolls[d].row
			}
			if top := len(p.stack) - 1; front && t.screen == h.u.tab && slices.Contains(paged, p.stack[top].Screen) {
				rows[top], _ = h.u.page.GetScrollOffset()
			}
			places = append(places, fmt.Sprint(p.stack, rows))
		}
		app, deploy := b.appAt, b.deployAt
		if front {
			app, _ = h.u.apps.GetSelection()
			deploy, _ = h.u.deploys.GetSelection()
		}
		// The apps' cursor by name: it stays on its app where the sort has
		// changed while the box was away. Row 0 is the heading.
		name := ""
		if app > 0 && app <= len(b.appRows) {
			name = b.appRows[app-1].Name
		}
		s = fmt.Sprintf("%v filter %q, on app %q, on deploy %d", places, b.filter, name, max(deploy, 1))
	})
	return s
}

func TestWrongBox(t *testing.T) {
	t.Parallel()
	steps := walkSteps
	h := startBoxes(t, 80, 24, 6, func(fbs []demo.FakeBox) {
		fbs[2] = fbs[5]
		fbs[2].Fake.Body("whoami.json", `{"name":"lee@example.net","key":"SHA256:SAMPLE0000000000000000000000000000000000000","roles":[{"role":"viewer","scope":"box"}],"box":"legacy.example.com","version":"v0.7.0","protocol":1,"token_expires_at":"@9m"}`)
	})
	h.u.boxes = h.u.boxes[:3]
	h.fakes = h.fakes[:3]
	h.press()
	// Each box's apps drawn once, so its cursor is on an app.
	for _, k := range []tcell.Key{tcell.KeyRight, tcell.KeyRight, tcell.KeyLeft, tcell.KeyLeft} {
		h.press(k)
	}
	own := [][]string{
		{"ledger", "dana@example.org", "queue_depth_high"},
		{"billing", "alice@example.com", "hostile"},
		{"lee@example.net"},
	}
	words := []string{":box dev", ":box prod", ":box legacy", ":box le", ":box zzz", ":box all", ":all", ":status blog", ":deploys blog", ":logs blog", ":metrics", ":me", ":alerts", ":apps", ":rules", ":box"}
	var keys []any
	for _, p := range probes() {
		if p.key != "q" && p.key != "P" {
			keys = append(keys, p.key)
		}
	}
	seed := *walkSeed
	if seed == 0 {
		seed = uint64(time.Now().UnixNano())
	}
	t.Logf("seed %d (run this walk again with -args -walkseed=%d)", seed, seed)
	r := rand.New(rand.NewPCG(seed, 2))
	arrows := []string{fmt.Sprint(tcell.KeyLeft), fmt.Sprint(tcell.KeyRight)}
	type act struct {
		what string
		step []any
	}
	press := func(ks ...any) act { return act{fmt.Sprint(ks...), ks} }
	word := func(w string) act { return act{w, []any{tcell.KeyEscape, w, tcell.KeyEnter}} }
	left, right := press(tcell.KeyLeft), press(tcell.KeyRight)
	first := []act{
		press("2", "j", "j"), right, press("2", "j", "j", "j", "j", "j"), press(tcell.KeyEnter), left, press("k"), left,
		right, right, left, word(":all"), word(":box prod"), word(":all"), word(":box legacy"), word(":all"), word(":box legacy"), press("4", "?", tcell.KeyDown, tcell.KeyDown), right,
		{"wait 6 s", nil},
	}
	for _, k := range keys {
		switch k {
		case tcell.KeyLeft, tcell.KeyRight:
		case ":", "?":
			first = append(first, press(k, tcell.KeyEscape))
		case tcell.KeyEnter:
			// On a tab with no cursor: with one it leaves all.
			first = append(first, press("5"), press(k))
		default:
			first = append(first, press(k))
		}
	}
	down, enter := press(tcell.KeyDown), press(tcell.KeyEnter)
	first = append(first, press("4"), press("1"), press("c"), enter,
		down, press("y"), press("c"), press(tcell.KeyCtrlR), press("r"), enter, press(tcell.KeyEscape),
		down, press("j"), press("k"), press(tcell.KeyEnd), press(tcell.KeyPgUp), press(tcell.KeyPgDn), press(tcell.KeyHome), down, enter,
		word(":all"), down, enter, word(":all"), press(tcell.KeyEnd), enter, word(":all"),
		press("2"), press("c"), press("y"), enter, down, press("j"), press("c"), press("y"), press(tcell.KeyCtrlR), press("r"), enter, press(tcell.KeyEscape), enter, press(tcell.KeyEscape),
		word(":all"), press("2"), press(tcell.KeyEnd), enter, word(":all"), press("2"), press(tcell.KeyPgDn), press(tcell.KeyUp), enter,
		word(":all"), press("2"), down, press("/"), press("b", "l"), enter, down, enter, press(tcell.KeyEscape), press("/", tcell.KeyEscape),
		word(":all"), press("3"), press("c"), press("y"), enter, down, press("j"), press("c"), press("y"), press(tcell.KeyCtrlR), press("r"), enter, press(tcell.KeyEscape), enter, press(tcell.KeyPgDn),
		word(":all"), press("3"), press(tcell.KeyEnd), enter, word(":all"), press("3"), down, enter,
		word(":all"), press("4"), press("c"), press("y"), enter, down, press("j"), press("c"), press("y"), press(tcell.KeyCtrlR), press("r"), enter, press(tcell.KeyEscape), enter, press(tcell.KeyEscape), press("?"), press(tcell.KeyEscape),
		word(":all"), press("4"), press(tcell.KeyEnd), enter, word(":all"), press("4"), down, enter,
		word(":all"), press("1"), left, right, right, left, word(":box prod"))
	var frames, ownSeen, reads, moves, entered, opened, alerted, kept, quiet, asked, overs, alertOvers, backed, backupReads, backupOvers int
	// over is the host whose overlay is open on the list, "" for none.
	over := ""
	overlaid := func() (open bool) {
		h.loop(func() { open = h.u.front() == nil && h.u.overlay != 0 })
		return open
	}
	for i := range len(first) + steps {
		var step []any
		var what string
		if i < len(first) {
			what, step = first[i].what, first[i].step
			if step == nil {
				h.now = h.now.Add(model.AgainAfter + time.Second)
			}
		} else {
			switch n, list := r.IntN(10), slices.Contains(onList, h.top().Screen); {
			case n == 0:
				what = words[r.IntN(len(words))]
				step = []any{tcell.KeyEscape, what, tcell.KeyEnter}
			case n == 1:
				what = "wait"
				h.now = h.now.Add(20 * time.Second)
			case n < 4:
				step = []any{[]tcell.Key{tcell.KeyLeft, tcell.KeyRight}[r.IntN(2)]}
				what = fmt.Sprint(step[0])
			case list && n < 7:
				step = []any{[]any{tcell.KeyDown, tcell.KeyEnter, "c"}[n-4]}
				what = fmt.Sprint(step[0])
			case n < 7:
				// A key bound where the walk is, so each screen's own keys are
				// pressed there.
				var bound []any
				h.loop(func() {
					v, over := h.u.top(), h.u.overlay != 0
					for _, k := range keys {
						var ev *tcell.EventKey
						if s, ok := k.(string); ok {
							ev = tcell.NewEventKey(tcell.KeyRune, []rune(s)[0], tcell.ModNone)
						} else {
							ev = tcell.NewEventKey(k.(tcell.Key), 0, tcell.ModNone)
						}
						if slices.ContainsFunc(keyTable(true), func(b binding) bool { return b.works(v.Screen, over) && b.match(ev) }) {
							bound = append(bound, k)
						}
					}
				})
				step = []any{bound[r.IntN(len(bound))]}
				what = fmt.Sprint(step[0])
			default:
				step = []any{keys[r.IntN(len(keys))]}
				what = fmt.Sprint(step[0])
			}
		}
		front := h.top().Screen
		was, on, onApp, onAlert, onBackup, listing := h.at(), h.picked(), h.pickedApp(), h.pickedAlert(), h.pickedBackup(), slices.Contains(onList, front)
		if h.typing() {
			on, onApp, onAlert, onBackup = "", appRow{}, appRow{}, appRow{}
		}
		had, told := make([]string, len(h.u.boxes)), make([]string, len(h.u.boxes))
		for j, b := range h.u.boxes {
			had[j] = h.keeps(b)
			h.loop(func() { told[j] = b.lastFocused })
		}
		calls := make([]int, len(h.fakes))
		for j, f := range h.fakes {
			calls[j] = len(f.Calls)
		}
		foot := h.foot()
		h.press(step...)
		at := h.at()
		if len(step) == 1 && step[0] == tcell.KeyEscape && strings.Contains(foot, "esc to all") != (at != was) {
			t.Fatalf("step %d: esc from stop %d to %d, the footer being %q", i, was, at, foot)
		}
		if at != was {
			moves++
			switch {
			case what == enter.what && on != "":
				entered++
				if at < 0 || h.box(at).S.Host != on {
					t.Fatalf("step %d: enter with the cursor on %s selected %d", i, on, at)
				}
			case what == enter.what && onApp.app != "":
				opened++
				if at < 0 || shortName(h.box(at)) != onApp.box || h.top() != app(onApp.app) {
					t.Fatalf("step %d: enter with the cursor on %v selected %d, on %v", i, onApp, at, h.top())
				}
			case what == enter.what && onAlert.app != "":
				alerted++
				if at < 0 || shortName(h.box(at)) != onAlert.box || h.top().Screen != model.ScreenAlerts {
					t.Fatalf("step %d: enter with the cursor on %v selected %d, on %v", i, onAlert, at, h.top())
				}
			case what == enter.what && onBackup.box != "":
				backed++
				if at < 0 || shortName(h.box(at)) != onBackup.box || h.top().Screen != model.ScreenBackups {
					t.Fatalf("step %d: enter with the cursor on %v selected %d, on %v", i, onBackup, at, h.top())
				}
			case !strings.HasPrefix(what, ":box") && what != ":all" && !slices.Contains(arrows, what) && (step[0] != tcell.KeyEscape || !strings.Contains(foot, "esc to all")):
				t.Fatalf("step %d, %s, moved the selection from %d to %d", i, what, was, at)
			}
		}
		for j, b := range h.u.boxes {
			if j == was && !slices.Contains(arrows, what) {
				continue
			}
			kept++
			var now string
			if h.loop(func() { now = b.lastFocused }); j != at && now != told[j] {
				t.Fatalf("step %d, %s, from %d to %d, told box %d's engine %q is open, not %q", i, what, was, at, j, now, told[j])
			}
			if j == at && what == enter.what && on+onApp.app+onAlert.app+onBackup.box != "" {
				continue
			}
			if got := h.keeps(b); got != had[j] {
				t.Fatalf("step %d, %s, from %d to %d, changed what box %d keeps:\n%s\n%s", i, what, was, at, j, had[j], got)
			}
		}
		still := was == onAll && at == onAll && !strings.HasPrefix(what, "wait")
		if still {
			quiet++
		}
		to := h.top().Screen
		for j, f := range h.fakes {
			for _, c := range f.Calls[calls[j]:] {
				if c.Job.Kind == model.KBackups && j != at {
					backupReads++
				}
				if still && listing && what == fmt.Sprint(tcell.KeyCtrlR) {
					if asked++; !slices.Contains(listReads(front, 0), c.Job) || slices.Contains(readsOf(f, calls[j])[:slices.Index(f.Calls[calls[j]:], c)], c.Job) {
						t.Fatalf("step %d: ctrl-r on the list had box %d asked for %+v", i, j, readsOf(f, calls[j]))
					}
				} else if comes := front != to && to == model.ScreenAllBackups; still && (!comes || !slices.Equal(readsOf(f, calls[j]), []model.Job{{Kind: model.KBackups}})) {
					t.Fatalf("step %d, %s, under all, had box %d asked for %+v", i, what, j, c.Job)
				}
				if j != at {
					reads++
					if !rowRead(c.Job) && (c.Job != model.Job{Kind: model.KBackups} || to != model.ScreenAllBackups || !h.viewer(j)) {
						t.Fatalf("step %d, %s: box %d, not selected, was asked for %+v", i, what, j, c.Job)
					}
				}
			}
		}
		drawn := withoutRow(h.screen())
		frames++
		if overlaid() {
			// The step that opened it pressed c or y once, on a cursor drawn.
			if over == "" {
				over = on
				for _, b := range h.u.boxes {
					if s := shortName(b); s == onApp.box || s == onAlert.box || s == onBackup.box {
						over = b.S.Host
					}
				}
			}
			overs++
			if border := strings.Split(h.screen(), "\n")[4]; over == "" || !strings.Contains(border, " · "+over+" ") {
				t.Fatalf("step %d, %s: the overlay opened on %q is titled %q", i, what, over, border)
			}
			command := "motel apps --box " + over
			if h.tab() == model.ScreenAlerts {
				alertOvers++
				command = "motel monitor alerts --box " + over
			}
			if h.tab() == model.ScreenBackups {
				backupOvers++
				command = "motel backup status --box " + over
			}
			if strings.Contains(drawn, "║  motel ") && !strings.Contains(drawn, "║  "+command) || strings.Count(drawn, "--box ") != strings.Count(drawn, command) {
				t.Fatalf("step %d, %s: the overlay opened on %q does not give %q:\n%s", i, what, over, command, h.screen())
			}
			for j, ts := range own {
				if slices.ContainsFunc(ts, func(tok string) bool { return strings.Contains(drawn, tok) }) && h.box(j).S.Host != over {
					t.Fatalf("step %d, %s: box %d's words are in %s's overlay:\n%s", i, what, j, over, h.screen())
				}
			}
			continue
		}
		over = ""
		if h.top().Screen == model.ScreenBoxes {
			rows := strings.Split(drawn, "\n")
			for _, r := range rows[4 : 4+len(h.u.boxes)] {
				for j, ts := range own {
					if slices.ContainsFunc(ts, func(tok string) bool { return strings.Contains(r, tok) }) && !strings.Contains(r, " "+h.box(j).S.Host+" ") {
						t.Fatalf("step %d, %s: box %d's words are on another's row:\n%s", i, what, j, h.screen())
					}
				}
			}
			drawn = strings.Join(slices.Delete(rows, 4, 4+len(h.u.boxes)), "\n")
		}
		if s := h.top().Screen; s == model.ScreenAllApps || s == model.ScreenAllAlerts {
			var rest []string
			rows, _ := h.appRows()
			if s == model.ScreenAllAlerts {
				rows, _ = h.alertRows()
				for _, r := range rows {
					if at := slices.Index([]string{"queue_depth_high", "cert_failed", "deploy_refused", "watchdog_throttled", "disk_low"}, r.app); at < 0 || r.box != []string{"dev", "prod"}[min(at, 1)] {
						t.Fatalf("step %d, %s: %s is on %s's row:\n%s", i, what, r.app, r.box, h.screen())
					}
				}
			}
			for _, l := range strings.Split(drawn, "\n") {
				at := slices.IndexFunc(rows, func(r appRow) bool { return r.line == l })
				if at < 0 {
					rest = append(rest, l)
					continue
				}
				for j, ts := range own {
					if slices.ContainsFunc(ts, func(tok string) bool { return strings.Contains(l, tok) }) && rows[at].box != shortName(h.box(j)) {
						t.Fatalf("step %d, %s: box %d's words are on another's row:\n%s", i, what, j, h.screen())
					}
				}
			}
			var filter string
			h.loop(func() { filter = h.u.allFilter })
			if len(rows) == 0 && len(h.s.List.V.Apps) > 0 && (s == model.ScreenAllAlerts || filter == "") {
				t.Fatalf("step %d, %s: no row is read of\n%s", i, what, h.screen())
			}
			drawn = strings.Join(rest, "\n")
		}
		if to == model.ScreenAllBackups {
			rows, _ := h.backupRows()
			facts := map[string]string{"dev": " healthy     1 of 1 ", "prod": " not healthy 3 of 4 ", "legacy": " not said    -      "}
			for _, r := range rows {
				if f, ok := facts[r.box]; !ok || !strings.Contains(r.line, f) {
					t.Fatalf("step %d, %s: %s's row is not what it said:\n%s", i, what, r.box, h.screen())
				}
			}
			if len(rows) != len(facts) {
				t.Fatalf("step %d, %s: not a row for each box:\n%s", i, what, h.screen())
			}
		}
		for j, ts := range own {
			for _, tok := range ts {
				if strings.Contains(drawn, tok) {
					if j != at {
						t.Fatalf("step %d, %s: box %d's %q is drawn with box %d selected:\n%s", i, what, j, tok, at, h.screen())
					}
					ownSeen++
				}
			}
		}
	}
	t.Logf("%d frames, %d with the box's own facts, %d reads of boxes not selected, %d moves, %d by enter, %d to an app and %d to an alert, %d boxes compared, %d steps on all, %d reads by ctrl-r there, %d frames of an overlay there, %d of them of alerts and %d of backups, %d moves by enter to a box's backups, %d reads of them on all", frames, ownSeen, reads, moves, entered, opened, alerted, kept, quiet, asked, overs, alertOvers, backupOvers, backed, backupReads)
	if ownSeen < steps/4 || reads < steps/20 || moves < steps/10 || kept < 2*steps || quiet < len(keys)-2 || entered < 3 || opened < 3 || alerted < 3 || asked < 3 || overs < 5 || alertOvers < 2 || backed < 3 || backupReads < 3 || backupOvers < 2 {
		t.Errorf("the walk checked too little: %d frames, %d with the box's own facts, %d reads of boxes not selected, %d moves, %d by enter", frames, ownSeen, reads, moves, entered)
	}
}

// TestMoveIsAKeyFirst pins the order of a move's calls: ← → and :box's
// enter are a key first, Touch on every box while the left box is
// still selected, then Sit(SeatOther) on the left box and
// Sit(SeatSelected) on the arrived one, in the row's order. After a pause, with an app's
// screen open on the left box, the left box's watch is brought back to
// its own pace by the key, so it is read once at WatchEvery after its
// last answer, and then slowly; the arrived box's watch is pulled in by
// Sit(SeatSelected), read at WatchEvery after its last answer or at once;
// and the left box is asked no page read.
func TestMoveIsAKeyFirst(t *testing.T) {
	t.Parallel()
	watch := model.Job{Kind: model.KBoxAlerts}
	for _, move := range []string{"→", ":box"} {
		h := startBoxes(t, 80, 24, 2, twins)
		h.press()
		h.press("2")
		h.open(app("blog"))
		for range 33 {
			h.now = h.now.Add(20 * time.Second)
			h.pumpUnseen()
		}
		if !h.box(0).S.Engine.Idle(h.now) {
			t.Fatalf("%s: not paused after 11 minutes", move)
		}
		last := func(f *demo.Fake) time.Time {
			var at time.Time
			for _, c := range f.Calls {
				if c.Job == watch {
					at = c.At
				}
			}
			return at
		}
		for was := last(h.fakes[0]); last(h.fakes[0]).Equal(was); {
			h.now = h.now.Add(time.Second)
			h.pumpUnseen()
		}
		read, readB := last(h.fakes[0]), last(h.fakes[1])
		h.now = read.Add(5 * time.Second)
		moveAt := h.now
		mark, markB := len(h.fakes[0].Calls), len(h.fakes[1].Calls)
		if move == "→" {
			h.press(tcell.KeyRight)
		} else {
			h.typeIn(":box " + demo.ProdHost)
		}
		if h.at() != 1 {
			t.Fatalf("%s did not move", move)
		}
		var left []time.Time
		for h.now.Before(read.Add(model.PausedWatchEvery - time.Second)) {
			h.now = h.now.Add(time.Second)
			h.pumpUnseen()
		}
		for _, c := range h.fakes[0].Calls[mark:] {
			if !rowRead(c.Job) {
				t.Errorf("%s: the left box was asked for %+v", move, c.Job)
			}
			if c.Job == watch {
				left = append(left, c.At)
			}
		}
		if want := read.Add(model.WatchEvery); len(left) != 1 || !left[0].Equal(want) {
			t.Errorf("%s: the left box read its watch at %v, want once at %v", move, left, want)
		}
		var arrived time.Time
		for _, c := range h.fakes[1].Calls[markB:] {
			if c.Job == watch {
				arrived = c.At
				break
			}
		}
		if want := readB.Add(model.WatchEvery); want.Before(moveAt) && !arrived.Equal(moveAt) || !want.Before(moveAt) && !arrived.Equal(want) {
			t.Errorf("%s: the arrived box, its watch last read at %v, read it next at %v, want at %v or at the move, %v", move, readB, arrived, want, moveAt)
		}
	}
}

// TestSeenOnTheSelectedBox: a key marks what is new seen on the box
// selected when it is pressed, and on no other; a move is such a key,
// so it sees the box it leaves and not the one it arrives at, whose new
// alert stays reversed on the row until a key is pressed on it. A key
// under all sees every box, though not what came within its last second;
// the key that comes to all sees the box it leaves alone, and the one
// that leaves all every box.
func TestSeenOnTheSelectedBox(t *testing.T) {
	t.Parallel()
	h := startBoxes(t, 80, 24, 2, twins)
	h.press()
	dev, prod := demo.DevHost, demo.ProdHost
	wait := func(what string, loud ...string) {
		t.Helper()
		for range 120 {
			if !slices.ContainsFunc(loud, func(n string) bool { return !h.loudOnRow(n) }) {
				// Past its first blinking seconds, so reversed at every frame.
				h.now = h.now.Add(model.MoveFor)
				h.press()
				return
			}
			h.now = h.now.Add(time.Second)
			h.press()
		}
		t.Fatalf("%s: %v not loud on the row:\n%s", what, loud, h.rowLine())
	}
	check := func(what string, devLoud, prodLoud bool) {
		t.Helper()
		if d, p := h.loudOnRow(dev), h.loudOnRow(prod); d != devLoud || p != prodLoud {
			t.Errorf("%s: dev's mark reversed %v, prod's %v; want %v, %v", what, d, p, devLoud, prodLoud)
		}
	}
	h.fakes[0].Arrive(0)
	h.fakes[1].Arrive(0)
	wait("an alert on each box", dev, prod)
	h.press("x")
	check("a key on dev", false, true)
	h.fakes[0].Arrive(1)
	wait("a second alert on dev", dev)
	h.press(tcell.KeyRight)
	if h.at() != 1 {
		t.Fatal("→ did not move")
	}
	check("→ from dev to prod", false, true)
	h.press("x")
	check("a key on prod", false, false)

	h.fakes[0].Arrive(0)
	h.fakes[1].Arrive(1)
	wait("a new alert on each box", dev, prod)
	h.press(tcell.KeyRight)
	if h.at() != -1 {
		t.Fatal("→ from the last box did not come to all")
	}
	check("→ from prod to all", true, false)
	h.press("x")
	check("a key under all", false, false)
	h.fakes[0].Arrive(1)
	h.fakes[1].Arrive(0)
	wait("a new alert on each box under all", dev, prod)
	h.press(tcell.KeyRight)
	if h.at() != 0 {
		t.Fatal("→ from all did not come to the first box")
	}
	check("→ from all to dev", false, false)

	h.press(tcell.KeyLeft)
	for i, f := range h.fakes {
		f.Arrive(0)
		for n := 0; h.box(i).st.Firing.New == 0; n++ {
			if n == 120 {
				t.Fatalf("box %d's new alert was not read in two minutes", i)
			}
			h.now = h.now.Add(time.Second)
			h.press()
		}
		h.press("x")
		if h.box(i).st.Firing.New == 0 {
			t.Errorf("a key under all sees box %d's alert in the second it came", i)
		}
	}
}
