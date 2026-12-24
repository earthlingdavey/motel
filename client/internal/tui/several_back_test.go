package tui

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/smallhoursorg/motel/client/internal/tui/demo"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// unstopped is the stack st of tab without a stop screen.
func unstopped(st []model.View, tab model.Screen) []model.View {
	st = slices.DeleteFunc(slices.Clone(st), func(v model.View) bool { return v.Screen == model.ScreenRefused })
	if len(st) == 0 {
		return []model.View{{Screen: tab}}
	}
	return st
}

// ownPlaces is what box i keeps of its screens: each tab's, and where they
// are scrolled, the filter and both tables' cursors. A stop screen is left
// out: it is laid as a box is selected.
func (h *several) ownPlaces(i int) (s string) {
	h.loop(func() {
		b := h.u.boxes[i]
		for _, t := range tabs {
			p := b.places[t.screen]
			for d, v := range unstopped(p.stack, t.screen) {
				row := 0
				if p.scrolls[d].v == v {
					row = p.scrolls[d].row
				}
				s += fmt.Sprintf("%v at %d; ", v, row)
			}
		}
		s += fmt.Sprintf("filter %q, on app %d of", b.filter, b.appAt)
		for _, r := range b.appRows {
			s += " " + r.Name
		}
		s += fmt.Sprintf(", on deploy %d of", b.deployAt)
		for _, r := range b.deployRows {
			s += " " + r.Version
		}
	})
	return s
}

// foot is the footer as drawn.
func (h *several) foot() string {
	l := strings.Split(strings.TrimRight(h.screen(), "\n"), "\n")
	return l[len(l)-1]
}

// listAs is a list under all: its rows, in view or not, what the cursor is
// on, how far it is scrolled, and how many rows are above it.
type listAs struct {
	tab   model.Screen
	rows  []model.Thing
	on    model.Thing
	row   int
	above int
}

func (h *several) list() (l listAs) {
	h.loop(func() {
		l.tab, l.on = h.u.tab, h.u.target()
		l.row, _ = h.u.list.GetOffset()
		l.above = strings.Count(h.u.above.GetText(false), "\n")
		for y := 1; y < h.u.list.GetRowCount(); y++ {
			at, _ := h.u.list.GetCell(y, 0).GetReference().(model.Thing)
			l.rows = append(l.rows, at)
		}
	})
	return l
}

// entered is a way back as the test keeps it, by the rules and not from
// the run: the list enter is pressed on, the page it opens, and what the
// box had before. lost says the box was forgotten meanwhile.
type entered struct {
	listAs
	page []model.View
	own  string
	lost bool
}

// entering is what enter pressed now is to open, and to come back to. The
// answers held may be newer than the rows drawn.
func (h *several) entering() *entered {
	w := &entered{listAs: h.list()}
	if w.on.Box == onAll {
		return w
	}
	w.own = h.ownPlaces(w.on.Box)
	apps := model.View{Screen: model.ScreenApps}
	h.loop(func() {
		s := h.u.boxes[w.on.Box].S
		stop, why := s.StopUp()
		w.lost = stop && why == model.NotThisKey
		viewer := s.Access() == model.AccessBox
		switch {
		case w.lost, (w.tab == model.ScreenBox || w.tab == model.ScreenBackups) && !viewer, w.tab == model.ScreenAlerts && !viewer && !slices.Contains(s.Names(), w.on.App):
			w.page = []model.View{apps}
		case w.tab == model.ScreenApps, !viewer:
			w.page = []model.View{apps, app(w.on.App)}
		default:
			w.page = []model.View{{Screen: w.tab}}
		}
	})
	return w
}

// isBack fails unless the list w was entered from is in front with the
// cursor on the row enter was pressed on, in view, and scrolled where it was
// if its rows are the same; or, that row gone, with no cursor; and unless
// the box has what it had before enter.
func (h *several) isBack(what string, w *entered) {
	h.t.Helper()
	l := h.list()
	if h.at() != onAll || l.tab != w.tab {
		h.t.Fatalf("%s: esc is on stop %d, tab %v, want all on tab %v", what, h.at(), l.tab, w.tab)
	}
	if there := slices.Contains(l.rows, w.on); there && (l.on != w.on || h.reversed() == "") || !there && (l.on.Box != onAll || h.reversed() != "") {
		h.t.Fatalf("%s: esc puts the cursor on %+v, from %+v, in the list %v:\n%s", what, l.on, w.on, there, h.screen())
	}
	if slices.Equal(l.rows, w.rows) && l.above == w.above && l.row != w.row {
		h.t.Fatalf("%s: esc has the list scrolled to %d, not %d", what, l.row, w.row)
	}
	if own := h.ownPlaces(w.on.Box); !w.lost && own != w.own {
		h.t.Fatalf("%s: before enter the box had\n%s\nand after esc\n%s", what, w.own, own)
	}
}

// visited counts what visit met.
type visited struct{ keys, back, forgotten, stops, lost, roles, unseen int }

// visit walks on from the page enter has just opened, w, until esc or
// another key leaves the box, while change changes what the boxes answer and
// its own key and roles come and go, each answer drawn before the next key
// or not. The test keeps the way back by the rules: esc goes to all, to the
// row, from the page and from the box's stop screen alone, and only until a
// key or word opens another tab or box or changes the screen, or the role
// the page needs goes. The footer drawn says esc to all exactly there.
func (h *several) visit(r *rand.Rand, what string, w *entered, change func(), n *visited) {
	h.t.Helper()
	i, live := w.on.Box, true
	f, viewer := h.fakes[i], ""
	h.loop(func() {
		if s := h.u.boxes[i].S; s.Access() == model.AccessBox {
			viewer = f.Bodies["whoami.json"]
		}
	})
	was, had := f.Bodies["whoami.json"]
	defer func() {
		if f.Body("whoami.json", was); !had {
			delete(f.Bodies, "whoami.json")
		}
		f.Set("whoami", nil)
		// Its roles as they were, for who walks on; a stopped box waits for r.
		h.now = h.now.Add(model.AgainAfter)
		h.loop(func() { h.u.boxes[i].S.Engine.Again(h.now, model.Job{Kind: model.KWhoAmI}) })
		h.press()
	}()
	type now struct {
		at, overlay int
		tab         model.Screen
		stack       []model.View
		stop        bool
	}
	look := func() (s now) {
		h.loop(func() {
			u := h.u
			s = now{at: u.at, overlay: u.overlay, tab: u.tab, stack: slices.Clone(u.stack())}
			stop, why := u.boxes[i].S.StopUp()
			if s.stop = stop && u.at == i; stop && why == model.NotThisKey {
				if !w.lost {
					n.lost++
				}
				w.lost, w.page = true, []model.View{{Screen: model.ScreenApps}}
			}
			if live && u.at == i && u.tab != w.page[0].Screen {
				if live = false; opens(u.boxes[i].S.Access(), w.page[0].Screen) {
					h.t.Errorf("%s: the tab went from %v to %v by an answer, with the role still there", what, w.page[0].Screen, u.tab)
				}
				n.roles++
			}
		})
		return s
	}
	onPage := func(s now) bool {
		return live && s.at == i && s.overlay == 0 && (s.stack[len(s.stack)-1].Screen == model.ScreenRefused || slices.Equal(s.stack, w.page))
	}
	if s := look(); s.at != i || !slices.Equal(unstopped(s.stack, s.tab), w.page) || (s.stack[len(s.stack)-1].Screen == model.ScreenRefused) != s.stop {
		h.t.Fatalf("%s: enter on %+v opened %v on stop %d, want %v", what, w.on, s.stack, s.at, w.page)
	}
	words := []any{":status shop", ":status blog", ":apps", ":alerts", ":box", ":metrics", ":logs shop", ":help", ":nonsense", ":all", ":box " + h.box(i).S.Host}
	page := []any{"d", "g", "l", "r", "t", "w", "c", "y", "?", tcell.KeyCtrlR, tcell.KeyEnd, tcell.KeyEnter, "r"}
	away := []any{"1", "2", "3", "6", tcell.KeyTab, tcell.KeyBacktab, tcell.KeyLeft, tcell.KeyRight}
	for step := 0; step < 16; step++ {
		drawn, before := true, look()
		if step < 8 && r.IntN(3) == 0 {
			switch k := r.IntN(8); {
			case k < 3:
				f.Set("whoami", refusedKey)
			case k == 3:
				f.Body("whoami.json", otherKey)
				f.Set("whoami", nil)
			case k == 4 && viewer != "":
				f.Body("whoami.json", strings.Replace(strings.Replace(boxWhoami, "@BOX@", h.box(i).S.Host, 1), `"scope":"box"`, `"scope":"app:shop"`, 1))
				f.Set("whoami", nil)
			case k == 5:
				if f.Body("whoami.json", was); !had {
					delete(f.Bodies, "whoami.json")
				}
				f.Set("whoami", nil)
			default:
				change()
			}
			h.now = h.now.Add(time.Duration(6+r.IntN(20)) * time.Second)
			h.loop(func() { h.u.boxes[i].S.Engine.Again(h.now, model.Job{Kind: model.KWhoAmI}) })
			if drawn = r.IntN(2) == 0; drawn {
				h.press()
			} else {
				h.pumpUnseen()
				n.unseen++
			}
		}
		said, s := strings.Contains(h.foot(), "esc to all"), look()
		if drawn && said != onPage(s) {
			h.t.Fatalf("%s: the footer says esc to all %v on %v, the page being %v and the way back kept %v:\n%s", what, said, s.stack, w.page, live, h.screen())
		}
		var key any = tcell.KeyEscape
		if k := r.IntN(10); step < 8 && k > 3 {
			switch {
			case k < 8:
				key = page[r.IntN(len(page))]
			case k == 8:
				key = words[r.IntN(len(words))]
			default:
				key = away[r.IntN(len(away))]
			}
			if s.stack[len(s.stack)-1].Screen == model.ScreenRefused && r.IntN(3) > 0 {
				key = "r"
			}
		}
		n.keys++
		word, isWord := key.(string)
		if isWord = isWord && len(word) > 1; isWord {
			every := h.every
			h.every = func(bool) {}
			h.typeIn(word)
			h.every = every
		} else {
			h.tap(key)
		}
		at := fmt.Sprintf("%s, %v on %v, the page being %v and the way back kept %v", what, key, s.stack, w.page, live)
		to := onPage(s)
		var after now
		h.loop(func() { after.at, after.tab, after.stack = h.u.at, h.u.tab, slices.Clone(h.u.stack()) })
		switch {
		case key == tcell.KeyEscape && to:
			// An answer not drawn yet has stopped the box, or has lifted the
			// stop screen and the help over it.
			if !said && (drawn || !s.stop && !before.stop) {
				h.t.Fatalf("%s: esc goes to all, and the footer did not say so", at)
			}
			h.isBack(at, w)
			run := h.runState()
			if h.tap(tcell.KeyEscape); h.runState() != run {
				h.t.Fatalf("%s: a second esc changed the run", at)
			}
			n.back++
			return
		case after.at != i:
			if key != tcell.KeyLeft && key != tcell.KeyRight && word != ":all" {
				h.t.Fatalf("%s: to stop %d", at, after.at)
			}
			if got := h.list().on.Box; got != onAll {
				h.t.Fatalf("%s: the list has a cursor on box %d", at, got)
			}
			n.forgotten++
			return
		case live && (after.tab != s.tab || isWord && word != ":help" && !slices.Equal(after.stack, s.stack)):
			live = false
			n.forgotten++
		}
		if s.stop {
			n.stops++
		}
		if says := strings.Contains(h.foot(), "esc to all"); says != onPage(look()) {
			h.t.Fatalf("%s: then the footer says esc to all %v on %v:\n%s", at, says, h.stack(), h.screen())
		}
		if !live && step > 8 {
			return
		}
	}
	if live {
		h.t.Fatalf("%s: esc eight times does not leave %v", what, h.stack())
	}
}

// wayPages are the pages and screens over them that enter and keys reach
// on prod: the list's tab, the row's app or alert, and the keys after enter.
var wayPages = []struct {
	name, tab, row string
	over           []any
	foot           string
}{
	{"the box", "1", "", nil, "↑↓ scroll  g metrics  y json  c cmd  esc to all  ? more"},
	{"its metrics", "1", "", []any{"g"}, "↑↓ scroll  t window  y json  c cmd  esc back  ? more"},
	{"the app", "2", "shop", nil, "enter record  g metrics  y json  c cmd  esc to all  ? more"},
	{"a record", "2", "shop", []any{"d"}, "↑↓ scroll  w wrap  p previous  n next  esc back  ? more"},
	{"logs", "2", "shop", []any{"l"}, ""},
	{"metrics", "2", "shop", []any{"g"}, "↑↓ scroll  t window  y json  c cmd  esc back  ? more"},
	{"rules", "2", "shop", []any{"r"}, "↑↓ scroll  y json  c command  esc back  ? more"},
	{"the alerts", "3", "disk_low", nil, "↑↓ scroll  y json  c command  esc to all  ? more"},
}

// toRow puts the cursor of the list on tab, brought to the front afresh, on
// box's row, or its row for the app or alert name.
func (h *several) toRow(tab, box, name string) {
	h.t.Helper()
	switch tab {
	case "2":
		h.toApp(box, name)
	case "3":
		h.toAlert(box, name)
	default:
		h.typeIn(":all")
		h.press("6", tab)
		for range 40 {
			h.tap(tcell.KeyDown)
			if strings.HasPrefix(h.picked(), box+".") || h.pickedBackup().box == box {
				return
			}
		}
		h.t.Fatalf("no row for %s:\n%s", box, h.screen())
	}
}

// TestWayBackKeys: from each page enter opens and from each screen over it,
// each key and word that may open what is there, and from an app every
// other, then esc until it does nothing. The way back is
// forgotten by a key or word that opens another tab or box, and by a word
// that changes the screen, and by nothing else. The footer of each is
// whole at three widths.
func TestWayBackKeys(t *testing.T) {
	t.Parallel()
	h := startAll(t, 80, 24, 6, nil)
	h.press()
	kept := []any{"?", "c", ":box prod", "y", tcell.KeyCtrlR, "w", "t", "p", "n", tcell.KeyEnd, tcell.KeyDown, ":help", ":nonsense", ":status zzz", ":box zzz"}
	gone := []any{"6", tcell.KeyLeft, tcell.KeyRight, "4", "5", tcell.KeyTab, tcell.KeyBacktab, ":all", ":box all", ":box dev", ":me", ":backups", ":rules", ":status blog", ":deploys blog", ":logs blog"}
	// What a screen's own tab, and the word that opens what is there, keep:
	// every other of these forgets.
	own := []any{"1", "2", "3", ":box", ":metrics", ":apps", ":alerts", ":status shop", ":logs shop", ":metrics shop", ":rules shop"}
	keeps := map[string][]any{
		"the box":     {"1", ":box"},
		"its metrics": {"1", ":metrics"},
		"the app":     {"2", ":status shop"},
		"a record":    {"2"},
		"logs":        {"2", ":logs shop"},
		"metrics":     {"2", ":metrics shop"},
		"rules":       {"2", ":rules shop"},
		"the alerts":  {"3", ":alerts"},
	}
	// atOnce presses ks, a word typed and run, then draws one frame.
	atOnce := func(ks ...any) {
		var ps []probe
		for _, k := range ks {
			if w, ok := k.(string); ok && len(w) > 1 {
				for _, r := range w {
					ps = append(ps, probe{key: string(r)})
				}
				k = tcell.KeyEnter
			}
			ps = append(ps, probe{key: k})
		}
		h.pressAll(ps)
	}
	for _, p := range wayPages {
		h.toRow(p.tab, "prod", p.row)
		h.press(tcell.KeyEnter)
		h.press(p.over...)
		for _, width := range []int{60, 120, 80} {
			h.on(func() { h.scr.(*beeps).SetSize(width, 24) })
			if p.foot != "" && h.foot() != p.foot {
				t.Errorf("%s at %d columns: the footer is %q, want %q", p.name, width, h.foot(), p.foot)
			}
		}
		h.toRow(p.tab, "prod", p.row)
		w := h.entering()
		down := slices.Repeat([]any{tcell.KeyDown}, slices.Index(w.rows, w.on)+1)
		keys := slices.Concat(kept, gone, own)
		if p.name != "the app" {
			keys = slices.Concat(kept[:3], gone[:3], own)
		}
		for _, k := range keys {
			back := slices.Contains(kept, k) || slices.Contains(keeps[p.name], k)
			h.loop(func() { h.u.metricsRange = "" })
			w.own = h.ownPlaces(1)
			atOnce(slices.Concat([]any{tcell.KeyEnter}, p.over, []any{k}, slices.Repeat([]any{tcell.KeyEscape}, 6))...)
			if what := fmt.Sprintf("%s, then %v", p.name, k); back {
				h.isBack(what, w)
				continue
			} else if h.at() == onAll && h.list().on.Box != onAll || h.at() != onAll && strings.Contains(h.foot(), "esc to all") {
				t.Errorf("%s: esc goes back to the list, or says so:\n%s", what, h.screen())
			}
			atOnce(":all", p.tab)
			if atOnce(down...); h.list().on != w.on {
				t.Fatalf("%s: the list's cursor is on %+v, want %+v", p.name, h.list().on, w.on)
			}
		}
	}
}

// TestWayBackHelp: help lists esc's way back on each page enter opens, on
// an app beside the esc it has in every run, and on no other screen, and in
// a run of one box nowhere; the words of TABS are there with several boxes
// alone.
func TestWayBackHelp(t *testing.T) {
	t.Parallel()
	const line, up = " esc                 after enter on a list under all: back to that list", " esc                 back one screen in this tab; never quits"
	for _, s := range all {
		several, one := listKeys(keyTable(true), s), keyHelp(s)
		page := slices.Contains([]model.Screen{model.ScreenBox, model.ScreenApps, model.ScreenApp, model.ScreenAlerts, model.ScreenBackups, model.ScreenRefused}, s)
		if strings.Contains(several, line) != page || strings.Contains(one, line) || strings.Contains(several, up) != strings.Contains(one, up) {
			t.Errorf("screen %v: help lists\n%s\nand with one box\n%s", s, several, one)
		}
	}
	if s := listKeys(keyTable(true), model.ScreenApp); !strings.Contains(s, up) {
		t.Errorf("an app's help does not list its own esc:\n%s", s)
	}
}

// TestWayBackEvents: what stops, answers and small windows leave of the way
// back, from each of the four lists.
func TestWayBackEvents(t *testing.T) {
	t.Parallel()
	const app1, disk = "a01", "disk"
	begin := func(tab string, n int) (*several, *entered) {
		h := startOver(t, 60, 16, func(now func() time.Time) []demo.FakeBox {
			fbs := []demo.FakeBox{grants(now, "dev.example.com", -1), grants(now, "www.example.com", n)}
			f := fbs[1].Fake
			f.Body("alerts/a01.json", monitored(alertRow(disk, "critical", t0)))
			f.Body("box-alerts.json", boxAlerts(strings.Replace(alertRow(disk, "critical", t0), "{", `{"app":"a01",`, 1)))
			f.Body("status/a01.json", `{"app":"a01","phase":"idle","running":true}`)
			f.Body("status/a02.json", `{"app":"a02","phase":"idle","running":true}`)
			f.Body("apps.json", `{"apps":[{"name":"a01"},{"name":"a02"}]}`)
			return fbs
		})
		h.press()
		// Something of its own in each tab it has.
		h.typeIn(":box www")
		h.press("1", "g", "2", "/", "2", tcell.KeyEnter)
		h.open(app("a02"))
		if n < 0 {
			h.press("3", tcell.KeyEnd)
		}
		h.toRow(tab, "www", map[string]string{"2": app1, "3": disk}[tab])
		return h, h.entering()
	}
	r := func(h *several, err error) {
		h.fakes[1].Set("whoami", err)
		h.now = h.now.Add(10 * time.Second)
		h.press("r")
	}
	on := func(h *several, what string, foot string, st ...model.View) {
		t.Helper()
		if h.at() != 1 || !slices.Equal(h.stack(), st) || h.foot() != foot {
			t.Errorf("%s: %v on stop %d with the footer %q, want %v and %q", what, h.stack(), h.at(), h.foot(), st, foot)
		}
	}
	apps, refused := model.View{Screen: model.ScreenApps}, model.View{Screen: model.ScreenRefused}
	const (
		appFoot  = "enter record  g metrics  y json  c cmd  esc to all  ? more"
		listFoot = "enter open  / filter  y json  c cmd  esc to all  ? more"
		stopFoot = "r ask again  P print person line  esc to all  ? keys  q quit"
		another  = "↑↓ scroll  r ask again  esc to all  ? keys  q quit"
	)
	pages := []struct {
		tab  string
		n    int
		page []model.View
		foot string
	}{
		{"1", -1, []model.View{{Screen: model.ScreenBox}}, "↑↓ scroll  g metrics  y json  c cmd  esc to all  ? more"},
		{"1", 3, []model.View{apps}, listFoot},
		{"2", -1, []model.View{apps, app(app1)}, appFoot},
		{"3", -1, []model.View{{Screen: model.ScreenAlerts}}, "↑↓ scroll  y json  c command  esc to all  ? more"},
		{"3", 3, []model.View{apps, app(app1)}, appFoot},
		{"4", -1, []model.View{{Screen: model.ScreenBackups}}, "↑↓ scroll  y json  c command  esc to all  ? more"},
	}
	for _, p := range pages {
		what := fmt.Sprintf("from tab %s, grants %d", p.tab, p.n)
		stopped := append(slices.Clone(p.page), refused)

		h, w := begin(p.tab, p.n)
		h.press(tcell.KeyEnter)
		on(h, what, p.foot, p.page...)
		h.on(func() { h.scr.(*beeps).SetSize(59, 16) })
		h.tap(tcell.KeyEscape)
		h.on(func() { h.scr.(*beeps).SetSize(60, 16) })
		on(h, what+", esc in a window too small", p.foot, p.page...)
		h.stops(1, refusedKey)
		on(h, what+", stopped on the page", stopFoot, stopped...)
		h.press("?", tcell.KeyEscape)
		r(h, refusedKey)
		on(h, what+", refused again", stopFoot, stopped...)
		r(h, nil)
		on(h, what+", answered", p.foot, p.page...)
		h.press(tcell.KeyEscape)
		h.isBack(what+", after a stop", w)

		h.press(tcell.KeyEnter)
		h.press("?")
		h.stops(1, refusedKey)
		h.press(tcell.KeyEscape)
		h.isBack(what+", stopped under help", w)

		w = h.entering()
		h.press(tcell.KeyEnter)
		on(h, what+", entered stopped", stopFoot, stopped...)
		r(h, refusedKey)
		r(h, nil)
		on(h, what+", entered stopped and answered", p.foot, p.page...)

		h.stops(1, nil)
		on(h, what+", another key", another, refused)
		h.fakes[1].Body("whoami.json", grants(func() time.Time { return h.now }, "www.example.com", p.n).Fake.Bodies["whoami.json"])
		r(h, nil)
		on(h, what+", another key, then its own", listFoot, apps)
		w.lost = true
		now := h.ownPlaces(1)
		h.press(tcell.KeyEscape)
		h.isBack(what+", another key, then its own", w)
		if own := h.ownPlaces(1); own != now {
			t.Errorf("%s: another key, and esc puts back what the box had:\n%s\nwhere it had\n%s", what, own, now)
		}

		h.press(tcell.KeyEnter)
		h.stops(1, nil)
		h.press(tcell.KeyEscape)
		h.isBack(what+", esc on another key's stop", &entered{listAs: listAs{tab: w.tab, on: w.on}, lost: true})
	}

	// The page needs a role that goes: its tab's screens are as enter left
	// them, and the box's metrics are dropped.
	h, _ := begin("1", -1)
	h.press(tcell.KeyEnter)
	h.fakes[1].Body("whoami.json", grants(func() time.Time { return h.now }, "www.example.com", 3).Fake.Bodies["whoami.json"])
	h.now = h.now.Add(10 * time.Second)
	h.loop(func() { h.box(1).S.Engine.Again(h.now, model.Job{Kind: model.KWhoAmI}) })
	h.press()
	const plain = "enter record  g metrics  y json  c cmd  esc back  ? more"
	on(h, "the role on the box gone", plain, apps, app("a02"))
	if l := strings.Split(h.screen(), "\n")[3]; !strings.HasPrefix(l, "1 box is for a viewer of the box") {
		t.Errorf("the role gone: the crumb's row is %q", l)
	}
	if h.press(tcell.KeyEscape); h.at() != 1 || h.top() != apps {
		t.Errorf("the role gone: esc to %v on stop %d", h.top(), h.at())
	}
	h.loop(func() {
		if st := h.u.boxes[1].places[model.ScreenBox].stack; !slices.Equal(st, []model.View{{Screen: model.ScreenBox}}) {
			t.Errorf("the role gone: the box tab holds %v", st)
		}
	})
	h.stops(1, refusedKey)
	if h.press(tcell.KeyEscape); h.at() != 1 || strings.Contains(h.foot(), "esc to all") {
		t.Errorf("the role gone, then stopped: esc to stop %d with the footer %q", h.at(), h.foot())
	}

	// The app refused, and gone from the list with its row.
	h, w := begin("2", -1)
	h.press(tcell.KeyEnter)
	h.fakes[1].Set(app1, &model.Failure{Kind: model.FailNotFound, Message: "no app"})
	h.fakes[1].Body("apps.json", `{"apps":[{"name":"a02"}]}`)
	h.now = h.now.Add(70 * time.Second)
	h.press()
	on(h, "the app gone", appFoot, apps, app(app1))
	if h.press(tcell.KeyEscape); slices.Contains(h.list().rows, w.on) {
		t.Errorf("the app is in the list still")
	}
	h.isBack("the app gone", w)

	// Going on from the box screen drops the metrics it had.
	h, _ = begin("1", -1)
	h.press(tcell.KeyEnter, "3", "1")
	on(h, "3 and 1", "↑↓ scroll  g metrics  y json  c cmd  ? more  q quit", model.View{Screen: model.ScreenBox})
	h.press(tcell.KeyEscape)
	on(h, "3, 1 and esc", "↑↓ scroll  g metrics  y json  c cmd  ? more  q quit", model.View{Screen: model.ScreenBox})
}

// TestWayBackPlace: 40 rows at 60x16, on each list: enter on the first row,
// one part of the way down and the last, then esc: the same rows in view
// with the cursor on the same one. Where the rows have changed meanwhile the
// row is in view at its new place; where it has gone, no cursor is on
// another, and the list is scrolled where it was. esc and ↓ or enter with no
// frame between act on that row.
func TestWayBackPlace(t *testing.T) {
	t.Parallel()
	lists := map[string]*several{"1": startOver(t, 60, 16, crowd(20)), "2": startOver(t, 60, 16, manyApps(40)), "3": nil}
	lists["3"] = lists["2"]
	for i := range 40 {
		// Else the box's own list, once opened, has them not known.
		a := fmt.Sprintf("a%02d", i+1)
		lists["2"].fakes[0].Body("status/"+a+".json", `{"app":"`+a+`","phase":"idle","running":true}`)
	}
	for tab, h := range lists {
		h.fakes[0].Body("box-alerts.json", alertsBut(40, 0))
		h.press()
		h.now = h.now.Add(model.AgainAfter)
		h.press(tcell.KeyCtrlR)
		for _, keys := range [][]any{{tcell.KeyDown}, {tcell.KeyEnd}, {tcell.KeyDown, tcell.KeyPgDn, tcell.KeyPgDn, "k", "k", "k"}} {
			h.press("6", tab)
			h.press(keys...)
			w, page := h.entering(), strings.Split(h.screen(), "\n")[4:15]
			h.press(tcell.KeyEnter)
			h.press(tcell.KeyEscape)
			what := fmt.Sprintf("tab %s, %v", tab, keys)
			h.isBack(what, w)
			if got := strings.Split(h.screen(), "\n")[4:15]; !slices.Equal(got, page) {
				t.Errorf("%s: the page was\n%s\nand is\n%s", what, strings.Join(page, "\n"), strings.Join(got, "\n"))
			}
			esc := func(k tcell.Key) {
				h.press(tcell.KeyEnter)
				h.loop(func() {
					h.u.key(tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone))
					if ev := h.u.key(tcell.NewEventKey(k, 0, tcell.ModNone)); ev != nil {
						h.u.App.GetFocus().InputHandler()(ev, nil)
					}
				})
				h.sync()
			}
			esc(tcell.KeyDown)
			h.isBack(what+", esc and ↓ in one frame", w)
			if esc(tcell.KeyEnter); h.at() != w.on.Box || !slices.Equal(h.stack(), w.page) {
				t.Errorf("%s: esc and enter in one frame open %v on stop %d", what, h.stack(), h.at())
			}
			h.press(tcell.KeyEscape)
			h.isBack(what+", esc, enter and esc", w)
		}
	}

	h := lists["2"]
	for _, c := range []struct {
		gone int
		top  string
	}{{0, "a21"}, {30, "a21"}} {
		h.fakes[0].Body("apps.json", appsBut(40, 0))
		h.now = h.now.Add(model.AgainAfter)
		h.press("6", "2", tcell.KeyCtrlR)
		h.press(slices.Repeat([]any{tcell.KeyDown}, 30)...)
		w := h.entering()
		h.press(tcell.KeyEnter)
		h.fakes[0].Body("apps.json", appsBut(40, c.gone))
		if c.gone == 0 {
			// a30 does not run: it is first in the list now.
			h.fakes[0].Body("status/a30.json", `{"app":"a30","phase":"idle","running":false,"current_version":"v1","deploys":[{"version":"v1","status":"succeeded"}]}`)
			h.fakes[0].Body("apps.json", strings.Replace(appsBut(40, 0), `"a30","summary":{"phase":"idle","running":true}`, `"a30","summary":{"phase":"idle","running":false,"current_version":"v1","newest_deploy":{"version":"v1","status":"succeeded"}}`, 1))
		}
		h.now = h.now.Add(70 * time.Second)
		h.press()
		h.press(tcell.KeyEscape)
		what := fmt.Sprintf("a30, %d gone", c.gone)
		h.isBack(what, w)
		rows, on := h.appRows()
		if c.gone == 0 && (on != 0 || rows[0].app != "a30") || c.gone != 0 && (on != -1 || rows[0].app != c.top) {
			t.Errorf("%s: the cursor on %d, %+v on top:\n%s", what, on, rows[0], h.screen())
		}
	}
}
