package tui

import (
	"cmp"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/smallhoursorg/motel/client/internal/tui/demo"
	"github.com/smallhoursorg/motel/client/internal/tui/door"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// specS is phase 2's S (its spec's 5.2).
const specS = "←→ to one box first: this view is one box's"

// listScreen is ScreenBoxes alone, tab 1's places under all.
var listScreen = []model.View{{Screen: model.ScreenBoxes}}

// screenUnderAll is the one screen of tab i under all.
func screenUnderAll(i int) model.Screen {
	switch i {
	case 0:
		return model.ScreenBoxes
	case 1:
		return model.ScreenAllApps
	case 2:
		return model.ScreenAllAlerts
	case 3:
		return model.ScreenAllBackups
	}
	return model.ScreenOneBox
}

// underAll puts all in front on tab, its places afresh, with help open
// over the tab where help is set, whatever was in front. No frame is
// drawn: one of help is slow under -race.
func (h *several) underAll(tab model.Screen, help bool) {
	h.t.Helper()
	h.loop(func() {
		h.u.toBox(onAll)
		h.u.closeLine()
		door.SetInput(h.u.prompt, "")
		h.u.allPlaces, h.u.tab = newAllPlaces(), tab
		h.u.show()
		if help {
			h.u.open(model.View{Screen: model.ScreenHelp})
		}
	})
	h.pumpUnseen()
	if h.at() != -1 || h.tab() != tab {
		h.t.Fatalf("not under all on tab %v: stop %d, tab %v", tab, h.at(), h.tab())
	}
}

// runState is what a key could change of the run: the stop, the tab,
// all's places and filter, what the list's cursor is on, the overlay, the :
// line and what is typed there, the notice, the run's settings and what P prints.
func (h *several) runState() string {
	var s string
	h.loop(func() {
		u := h.u
		front, _ := u.row2.GetFrontPage()
		at := u.target()
		s = fmt.Sprintf("%d %d %d/%s%s ", u.at, u.tab, at.Box, at.App, at.Alert)
		for _, t := range tabs {
			s += fmt.Sprint(u.allPlaces[t.screen].stack)
		}
		s += fmt.Sprintf("|%q|%d|%q|%s|%q|%q|%d|%v|%s|%q", u.allFilter, u.overlay, u.promptMode, front, door.Typed(u.prompt), u.notice.Text(), u.sort, u.wrap, u.metricsRange, u.Print)
	})
	return s
}

// boxesState is untouched of every box.
func (h *several) boxesState() string {
	var s string
	for _, b := range h.u.boxes {
		s += h.untouched(b) + "\n"
	}
	return s
}

// oneBoxPage fails unless the page draws S on its first row and nothing
// else, with nothing on the crumb's row.
func (h *several) oneBoxPage(what string) {
	h.t.Helper()
	rows := strings.Split(strings.TrimSuffix(h.screen(), "\n"), "\n")
	if rows[3] != "" || rows[4] != specS || strings.Join(rows[5:len(rows)-1], "") != "" {
		h.t.Errorf("%s: the crumb and the page are not S alone:\n%s", what, h.screen())
	}
}

// allKeys are the keys that do something on every screen under all (phase
// 2's 5.1), pickKeys those that put a cursor on the list or move it,
// listKeys1 the others of the four lists with no overlay open, and
// overKeys those with an overlay open, by probes' names.
var allKeys = []string{"1", "2", "3", "4", "5", "6", "tab", "shift-tab", "left", "right", ":", "?", "q"}

var pickKeys = []string{"j", "k", "↑", "↓", "PgUp", "PgDn", "Home", "End"}

var listKeys1 = []string{"enter", "c", "y", "ctrl-r", "r"}

var overKeys = []string{"↑", "↓", "PgUp", "PgDn", "Home", "End", "c", "y", "P", "esc", "ctrl-r", "r"}

// rowReads are what ctrl-r on either list asks of each of the first three
// sample boxes (5.1): the first two are viewed, the third by an app grant.
var rowReads = [3][]model.Job{
	{{Kind: model.KWhoAmI}, {Kind: model.KApps}, {Kind: model.KBoxAlerts}},
	{{Kind: model.KWhoAmI}, {Kind: model.KApps}, {Kind: model.KBoxAlerts}},
	{{Kind: model.KWhoAmI}, {Kind: model.KApps}, {Kind: model.KAlerts, App: "shop"}},
}

// listReads is rowReads of sample box i on the list s: on that of the
// backups its backups too, of a box viewed.
func listReads(s model.Screen, i int) []model.Job {
	if s == model.ScreenAllBackups && i < 2 {
		return append(slices.Clone(rowReads[i]), model.Job{Kind: model.KBackups})
	}
	return rowReads[i]
}

// readsOf is the reads f was asked from its nth call on.
func readsOf(f *demo.Fake, n int) (js []model.Job) {
	for _, c := range f.Calls[n:] {
		js = append(js, c.Job)
	}
	return js
}

// sameJobs says a and b hold the same reads, each as often, in any order.
func sameJobs(a, b []model.Job) bool {
	by := func(x, y model.Job) int { return cmp.Or(int(x.Kind)-int(y.Kind), strings.Compare(x.App, y.App)) }
	return slices.Equal(slices.SortedFunc(slices.Values(a), by), slices.SortedFunc(slices.Values(b), by))
}

// wordsOfRun are the : words the source of run has a case for, or
// compares its first word with.
func wordsOfRun(t *testing.T) []string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "prompt.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, d := range file.Decls {
		f, ok := d.(*ast.FuncDecl)
		if !ok || f.Name.Name != "run" {
			continue
		}
		ast.Inspect(f, func(n ast.Node) bool {
			var es []ast.Expr
			switch n := n.(type) {
			case *ast.CaseClause:
				es = n.List
			case *ast.BinaryExpr:
				if (n.Op == token.EQL || n.Op == token.NEQ) && types.ExprString(n.X) == "w[0]" {
					es = []ast.Expr{n.Y}
				}
			}
			for _, e := range es {
				if l, ok := e.(*ast.BasicLit); ok && l.Kind == token.STRING {
					if w, _ := strconv.Unquote(l.Value); !slices.Contains(out, w) {
						out = append(out, w)
					}
				}
			}
			return true
		})
	}
	return out
}

// TestAllReachesNoBox (phase 2's test 12): under all, on each of its
// screens, no key and no : word acts on a box. Every key of probes, which
// presses every binding of the table, is pressed on each tab, on tabs 1
// to 4 with a cursor on the list, with none and with an overlay open, and
// in help over tab 3: one that 5.1 does not name there changes nothing of
// the run, nor do c and y with no cursor, nor r with no box stopped; each in allKeys does
// what 5.1 says and no more; and none but ← →, and enter with a cursor,
// changes anything of a box or makes a read, but for ctrl-r on a list,
// which asks each box for listReads, once each, and changes nothing else;
// the backups that tab 4 shows are read before, and are not due again.
// Each of pickKeys changes what the cursor is on alone, and enter selects
// its box, on tab 2 with its app open, on tab 3 on its alerts and on tab 4 on its backups, and touches no other box. c, y, P and esc in an overlay are
// TestOverlayKeepsItsBox's. So with every word run knows, alone and with one to five after it, and with one
// over help. An overlay left open on a box is not open under all.
func TestAllReachesNoBox(t *testing.T) {
	t.Parallel()
	h := startBoxes(t, 80, 24, 3, nil)
	h.press()
	// Something to lose on each box: a filter, a record open, a cursor.
	h.press("2", "/", "l", tcell.KeyEnter)
	h.open(app("ledger"))
	h.press(tcell.KeyRight)
	h.open(app("blog"))
	h.open(record("blog", "e9a0b3f2c118"))
	h.press("c")
	h.press("5", tcell.KeyLeft, tcell.KeyLeft)
	if h.at() != -1 || h.u.overlay != 0 {
		t.Fatalf("← from the first box: stop %d, overlay %d", h.at(), h.u.overlay)
	}
	h.oneBoxPage("← from a record")
	// Each read made, then AgainAfter: none is due, and one asked again by
	// a key would be made at once.
	h.now = h.now.Add(2 * time.Minute)
	h.press("4")
	h.now = h.now.Add(model.AgainAfter)

	event := func(p probe) *tcell.EventKey {
		if k, ok := p.key.(tcell.Key); ok {
			return tcell.NewEventKey(k, 0, tcell.ModNone)
		}
		return tcell.NewEventKey(tcell.KeyRune, []rune(p.key.(string))[0], tcell.ModNone)
	}
	for _, k := range keyTable(true) {
		if !slices.ContainsFunc(probes(), func(p probe) bool { return k.match(event(p)) }) {
			t.Errorf("%s (%s): no probe presses it", k.keys, k.what)
		}
		for _, overlay := range []bool{false, true} {
			for _, p := range probes() {
				if !k.match(event(p)) {
					continue
				}
				if k.works(model.ScreenOneBox, overlay) != (slices.Contains(allKeys, p.name) && k.works(model.ScreenOneBox, false)) {
					t.Errorf("%s (%s) works on ScreenOneBox with an overlay open %v", k.keys, k.what, overlay)
				}
				may := slices.Concat(allKeys, pickKeys, listKeys1)
				if overlay {
					may = slices.Concat(allKeys, overKeys)
				}
				for _, s := range onList {
					if filters := p.name == "/" && s == model.ScreenAllApps && !overlay; k.works(s, overlay) && !slices.Contains(may, p.name) && !filters {
						t.Errorf("%s (%s) works on screen %v with an overlay open %v", k.keys, k.what, s, overlay)
					}
				}
			}
		}
	}

	var still, acts []probe
	for _, p := range probes() {
		if slices.Contains(allKeys, p.name) {
			acts = append(acts, p)
		} else {
			still = append(still, p)
		}
	}
	if len(acts) != len(allKeys) {
		t.Fatalf("%d of allKeys are probed, want %d", len(acts), len(allKeys))
	}
	pressed := 0
	for i, tab := range tabs {
		for _, more := range []string{"", "help", "a cursor", "an overlay"} {
			help, over := more == "help", more == "an overlay"
			picked := over || more == "a cursor"
			if help && i != 2 || picked && i > 3 {
				continue
			}
			on := fmt.Sprintf("tab %d, %s", i+1, cmp.Or(more, "nothing open"))
			under := func() {
				h.underAll(tab.screen, help)
				if picked {
					h.press(tcell.KeyDown, tcell.KeyDown)
				}
				if over {
					h.press("c")
				}
			}
			under()
			run, boxes := h.runState(), h.boxesState()
			quiet := slices.DeleteFunc(slices.Clone(still), func(p probe) bool {
				switch p.name {
				case "esc":
					return help || over
				case "ctrl-r":
					return i <= 3 && !help
				case "enter", "c":
					return more == "a cursor"
				case "y":
					return picked
				case "P":
					return over
				case "/":
					return i == 1 && !help && !over
				}
				return i <= 3 && !help && !over && slices.Contains(pickKeys, p.name)
			})
			pressed += len(quiet)
			// All at once first; one at a time only to name the key.
			h.pressAll(quiet)
			if h.runState() != run || h.boxesState() != boxes {
				for _, p := range quiet {
					under()
					h.press(p.key)
					if got := h.runState() + h.boxesState(); got != run+boxes {
						t.Fatalf("%s: %s changed the run or a box, or asked one:\n%s\n%s", on, p.name, run+boxes, got)
					}
				}
				t.Fatalf("%s: the keys that do nothing, pressed in turn, changed the run or a box", on)
			}
			if !help && i > 3 {
				h.oneBoxPage(on)
			}
			if i <= 3 && more == "" {
				// Each alone: esc among those pressed at once would close what
				// they open.
				for _, k := range []string{"c", "y"} {
					if h.press(k); h.runState() != run {
						t.Fatalf("%s: %s with no cursor changed the run:\n%s\n%s", on, k, run, h.runState())
					}
				}
			}
			if i <= 3 && !help {
				// Between two turns of each alerts read, and each backups read: none is due by itself.
				h.now = h.now.Add(time.Minute)
				h.underAll(model.ScreenBackups, false)
				under()
				run = h.runState()
				h.now = h.now.Add(model.AgainAfter)
				var from [3]int
				for j, f := range h.fakes {
					from[j] = len(f.Calls)
				}
				h.press(tcell.KeyCtrlR)
				pressed++
				for j, f := range h.fakes {
					if got := readsOf(f, from[j]); !sameJobs(got, listReads(screenUnderAll(i), j)) {
						t.Errorf("%s: ctrl-r asked box %d for %+v, want %+v", on, j, got, listReads(screenUnderAll(i), j))
					}
				}
				if got := h.runState(); got != run {
					t.Errorf("%s: ctrl-r changed the run:\n%s\n%s", on, run, got)
				}
				boxes = h.boxesState()
			}
			if i <= 3 && !help && !over {
				for _, p := range still {
					if !slices.Contains(pickKeys, p.name) {
						continue
					}
					pressed++
					under()
					before := strings.SplitN(h.runState(), " ", 4)
					h.press(p.key)
					after := strings.SplitN(h.runState(), " ", 4)
					if strings.HasPrefix(after[2], "-1/") || (strings.HasSuffix(after[2], "/")) != (i == 0 || i == 3) || after[0] != before[0] || after[1] != before[1] || after[3] != before[3] || h.boxesState() != boxes {
						t.Fatalf("%s: %s gives the run %q from %q, the boxes\n%s\nfrom\n%s", on, p.name, after, before, h.boxesState(), boxes)
					}
				}
				under()
			}
			if i == 1 && !help && !over {
				// The line opens; what is typed there is all's filter alone.
				pressed++
				under()
				for _, c := range []struct {
					keys   []any
					filter string
					line   bool
				}{{[]any{"/"}, "", true}, {[]any{"b", "l"}, "bl", true}, {[]any{tcell.KeyEnter}, "bl", false}, {[]any{"/"}, "bl", true}, {[]any{tcell.KeyEscape}, "", false}} {
					h.press(c.keys...)
					var filter string
					h.loop(func() { filter = h.u.allFilter })
					if filter != c.filter || h.typing() != c.line || h.at() != onAll || h.top().Screen != model.ScreenAllApps || h.boxesState() != boxes {
						t.Errorf("%s, %v: the filter %q, its line open %v, stop %d, %v, the boxes\n%s\nwere\n%s", on, c.keys, filter, h.typing(), h.at(), h.top(), h.boxesState(), boxes)
					}
				}
				under()
			}
			if more == "a cursor" {
				pressed++
				var on2 model.Thing
				h.loop(func() { on2 = h.u.target() })
				to := on2.Box
				others := func() (s string) {
					for j, b := range h.u.boxes {
						if j != to {
							s += h.untouched(b)
						}
					}
					return s
				}
				was := others()
				if h.press(tcell.KeyEnter); h.at() != to || others() != was {
					t.Errorf("%s: enter selected %d, want %d, and the others are\n%s\nwere\n%s", on, h.at(), to, others(), was)
				}
				if i == 1 && (h.tab() != model.ScreenApps || h.top() != app(on2.App)) {
					t.Errorf("%s: enter opened %v on tab %v, want %s", on, h.top(), h.tab(), on2.App)
				}
				if i == 2 && (h.tab() != model.ScreenAlerts || h.top().Screen != model.ScreenAlerts) {
					t.Errorf("%s: enter opened %v on tab %v, want the box's alerts", on, h.top(), h.tab())
				}
				if want := map[bool]model.Screen{true: model.ScreenBackups, false: model.ScreenApps}[h.viewer(to)]; i == 3 && (h.tab() != want || h.top().Screen != want) {
					t.Errorf("%s: enter opened %v on tab %v, want %v", on, h.top(), h.tab(), want)
				}
				under()
				boxes = h.boxesState()
			}
			for _, p := range slices.Concat(acts, []probe{{"esc", tcell.KeyEscape}}) {
				if p.name == "q" || p.name == "esc" && !help {
					continue // q: TestQuitUnderAll
				}
				what := on + ", " + p.name
				pressed++
				h.press(p.key)
				var line rune
				h.loop(func() { line = h.u.promptMode })
				wantAt, wantTab, wantTop, wantLine := -1, tab.screen, screenUnderAll(i), rune(0)
				wantOver := 0
				if over && (p.name == ":" || p.name == strconv.Itoa(i+1)) {
					wantOver = 1
				}
				if help {
					wantTop = model.ScreenHelp
				}
				switch p.name {
				case "left", "right":
					if wantAt = 0; p.name == "left" {
						wantAt = 2
					}
					if h.at() != wantAt {
						t.Errorf("%s: stop %d, want %d", what, h.at(), wantAt)
					}
					under()
					boxes = h.boxesState()
					continue
				case ":":
					wantLine = ':'
				case "?":
					wantTop = model.ScreenHelp
				case "esc":
					wantTop = screenUnderAll(i)
				default:
					n := map[string]int{"tab": (i + 1) % 6, "shift-tab": (i + 5) % 6, "1": 0, "2": 1, "3": 2, "4": 3, "5": 4, "6": 5}[p.name]
					if wantTab = tabs[n].screen; n != i {
						wantTop = screenUnderAll(n)
					}
				}
				if at, front, top := h.at(), h.tab(), h.top().Screen; at != wantAt || front != wantTab || top != wantTop || line != wantLine || h.u.overlay != wantOver {
					t.Errorf("%s: stop %d, tab %v, screen %v, line %q, overlay %d; want %d, %v, %v, %q, %d", what, at, front, top, line, h.u.overlay, wantAt, wantTab, wantTop, wantLine, wantOver)
				}
				if got := h.boxesState(); got != boxes {
					t.Fatalf("%s changed a box, or asked one:\n%s\n%s", what, boxes, got)
				}
				if h.runState() != run {
					under()
				}
			}
		}
	}

	words := wordsOfRun(t)
	if len(words) < 17 {
		t.Fatalf("the source gives the : words %q", words)
	}
	typed := 0
	for i, help := range []bool{false, true} {
		for _, w := range words {
			if w == "q" || w == "quit" {
				continue
			}
			for _, args := range [][]string{{"", " blog", " zzz", " blog e9a0b3f2c118", " blog 1h x", " a b c d e"}, {" blog"}}[i] {
				h.underAll(model.ScreenAlerts, help)
				boxes := h.boxesState()
				typed++
				h.typeIn(":" + w + args)
				if top := h.top().Screen; h.at() != -1 || top != model.ScreenOneBox && !slices.Contains(onList, top) && top != model.ScreenHelp || h.boxesState() != boxes {
					t.Errorf(":%s%s, help open %v: stop %d, %v, or a box changed or was asked:\n%s\n%s", w, args, help, h.at(), top, boxes, h.boxesState())
				}
			}
		}
	}
	t.Logf("%d keys pressed, %d lines typed", pressed, typed)
}

// TestNoTabDimUnderAll (spec 6.3): on each tab of all no tab is drawn
// dim, a box of app grants alone among the run's.
func TestNoTabDimUnderAll(t *testing.T) {
	t.Parallel()
	h := startBoxes(t, 80, 24, 3, nil)
	h.press()
	h.press(tcell.KeyLeft)
	for _, key := range []string{"1", "2", "3", "4", "5", "6"} {
		h.press(key)
		if h.at() != onAll {
			t.Fatalf("on tab %s: stop %d", key, h.at())
		}
		h.loop(func() {
			_, sts := h.u.rowOf()
			for _, seg := range h.u.tabRow(model.Total(sts)) {
				if seg.C == model.Dim {
					t.Errorf("on tab %s under all, %q is dim", key, seg.T)
				}
			}
		})
	}
}

// TestQuitUnderAll: q ends the run under all, printing nothing.
func TestQuitUnderAll(t *testing.T) {
	t.Parallel()
	h := startBoxes(t, 80, 24, 2, nil)
	h.press(tcell.KeyLeft)
	h.quit('q')
	select {
	case <-h.done:
	case <-time.After(10 * time.Second):
		t.Fatal("q did not end the run in 10 s")
	}
	if h.u.Print != "" {
		t.Errorf("q prints %q", h.u.Print)
	}
}

// TestAnswersUnderAll (phase 2's A10 to A15 as far as PR 2E goes): under
// all, with nothing open, help open, a : line half typed, or a list with a
// cursor on a box or an alert, an answer, a stop, another key, a new alert, a
// token being signed and signed, a pause, a wake and a window too small and
// back change nothing of the run: not the stop, the tab, a screen, what the
// cursor is on, the line or what is typed. Where the fifth tab has nothing
// open the page is S; the third's is the alerts as last answered. No stop
// screen is laid until the person goes to that box. The title's right side
// says of each what 6.1 says.
func TestAnswersUnderAll(t *testing.T) {
	t.Parallel()
	const (
		wide  = "   BOX  SEVERITY        ALERT              ON                SINCE"
		cert  = "✖  prod critical        cert_failed        wiki.example.com  24h"
		shop  = "▲  prod warning         deploy_refused     shop              7m"
		dev   = "▲  dev  warning         queue_depth_high   queue             16m"
		old   = "▲? dev  warning?        queue_depth_high   queue             16m"
		held  = "   prod critical · held watchdog_throttled images            2h"
		disk  = "   prod warning · held  disk_low           /var/lib/liveswap 3h"
		alone = "   BOX             SEVERITY ALERT            ON    SINCE SUMMARY"
	)
	five := []string{"5 alerts · 3 firing · 2 held quiet · worst first", wide, cert, shop, dev, held, disk}
	// devAlone is dev's alert with prod's forgotten.
	devAlone := func(line, since string) []string {
		return []string{"1 alert · 1 firing · 1 old · worst first", "not all shown: prod another key or box" + line, alone, "▲? dev.example.com warning? queue_depth_high queue " + since + "   queue: 4100 jobs wait…"}
	}
	for _, c := range []struct {
		name string
		keys []any
	}{{"nothing open", []any{"5"}}, {"every box's alerts", []any{"3"}}, {"a cursor on dev's alert", []any{"3", tcell.KeyDown, tcell.KeyDown, tcell.KeyDown}}, {"help open", []any{"3", "?"}}, {"a line half typed", []any{"3", ":", "sta"}}, {"a cursor on the list", []any{"1", tcell.KeyDown, tcell.KeyDown}}} {
		h := startBoxes(t, 80, 24, 3, nil)
		h.press()
		h.press(tcell.KeyLeft)
		h.press(c.keys...)
		before := h.runState()
		signs := h.u.signs(h.box(1), h.clock)
		size := func(w, hh int) { h.on(func() { h.scr.(*beeps).SetSize(w, hh) }) }
		again := func(i int) {
			h.now = h.now.Add(10 * time.Second)
			h.loop(func() { h.box(i).S.Engine.Again(h.now, model.Job{Kind: model.KWhoAmI}) })
			h.press()
		}
		for _, e := range []struct {
			name string
			do   func()
			says string
			page []string
		}{
			{"every box's next answers", func() { h.now = h.now.Add(70 * time.Second); h.press() }, "3 of 3 boxes answer", five},
			{"prod's token being signed", func() { h.loop(func() { h.box(1).S.Key.Hardware = true }); signs(true) }, "TOUCH YOUR KEY to sign for prod", five},
			{"prod's token signed", func() { signs(false); h.press() }, "3 of 3 boxes answer", five},
			{"a new alert on prod", func() { h.fakes[1].Arrive(0); h.now = h.now.Add(20 * time.Second); h.press() }, "3 of 3 boxes answer", []string{"6 alerts · 4 firing · 2 held quiet · worst first", wide, "✖  prod critical        relaunch_refused   blog              20s", cert, shop, dev, held, disk}},
			{"a stop on dev", func() {
				h.fakes[0].Set("whoami", &model.Failure{Kind: model.FailSignedOut, Message: "dev.example.com did not accept your key"})
				again(0)
			}, "2 of 3 boxes answer", []string{"6 alerts · 4 firing · 2 held quiet · 1 old · worst first", wide, "✖  prod critical        relaunch_refused   blog              30s", cert, shop, old, held, disk}},
			{"another key on prod", func() { h.fakes[1].Body("whoami.json", otherKey); again(1) }, "1 of 3 boxes answer", devAlone("", "16m")},
			{"a window too small", func() { size(59, 16) }, "", nil},
			{"the window as it was", func() { size(80, 24) }, "1 of 3 boxes answer", devAlone("", "16m")},
			{"ten minutes with no key", func() {
				for range 63 {
					h.now = h.now.Add(10 * time.Second)
					h.pumpUnseen()
				}
				h.sync()
			}, "PAUSED (idle 10m): any key resumes", devAlone("", "27m")},
			{"a wake", func() { h.now = h.now.Add(time.Hour); h.u.tick(h.now); h.sync() }, "PAUSED (idle 10m): any key resumes", devAlone(" · shop had no alert", "1h ")},
		} {
			e.do()
			if got := h.runState(); got != before {
				t.Errorf("%s, %s: the run went from\n%s\nto\n%s", c.name, e.name, before, got)
			}
			if e.says == "" {
				continue
			}
			if l := h.title(); !strings.HasSuffix(l, " "+e.says) {
				t.Errorf("%s, %s: the title is %q, want it to end in %q", c.name, e.name, l, e.says)
			}
			if c.keys[0] == "5" {
				h.oneBoxPage(e.name)
			}
			if c.keys[0] == "3" && len(c.keys) != 2 && !h.typing() {
				rows := strings.Split(strings.TrimRight(strings.Join(strings.Split(h.screen(), "\n")[3:23], "\n"), "\n"), "\n")
				if rows[0] = strings.TrimSpace(rows[0]); !slices.Equal(rows, e.page) {
					t.Errorf("%s, %s: the page is\n%s\nwant\n%s", c.name, e.name, strings.Join(rows, "\n"), strings.Join(e.page, "\n"))
				}
			}
		}
		h.press(tcell.KeyEscape, tcell.KeyEscape, "x")
		if l := h.title(); !strings.HasSuffix(l, " 1 of 3 boxes answer") {
			t.Errorf("%s: after the key that resumes the title is %q", c.name, l)
		}
		h.press(tcell.KeyRight)
		if h.at() != 0 || h.top().Screen != model.ScreenRefused {
			t.Errorf("%s: → to the stopped box shows %v at stop %d", c.name, h.top(), h.at())
		}
	}
}

// TestAllPace (phase 2's test 12, its end): the reads of two minutes on
// all from the start, and with every box's apps and alerts in front, each box's as SeatAll's (4.1: the alerts 15 s apart, a viewer's
// and app grants'), whatever was open on the box left; then, after → to
// the first box, its as SeatSelected's and the others' as SeatOther's
// (the alerts 60 s apart), and the app open there every FocusEvery. No
// read but whoami, the list and the alerts is made of a box not
// selected, but its backups while every box's are in front, a viewer's, each
// AllBackupsEvery, the first as they come.
func TestAllPace(t *testing.T) {
	t.Parallel()
	h := startAll(t, 80, 24, 3, nil)
	h.press()
	watch := []model.Job{{Kind: model.KBoxAlerts}, {Kind: model.KBoxAlerts}, {Kind: model.KAlerts, App: "shop"}}
	twoMinutes := func(what string, selected int, every [3]time.Duration) {
		t.Helper()
		var from [3]int
		for i, f := range h.fakes {
			from[i] = len(f.Calls)
		}
		backups := h.top().Screen == model.ScreenAllBackups
		if backups {
			h.pumpUnseen()
		}
		for range 120 {
			h.now = h.now.Add(time.Second)
			h.pumpUnseen()
		}
		for i, f := range h.fakes {
			var at, backed []time.Time
			for _, c := range f.Calls[from[i]:] {
				switch {
				case c.Job == watch[i]:
					at = append(at, c.At)
				case backups && i < 2 && c.Job.Kind == model.KBackups:
					backed = append(backed, c.At)
				case i != selected && c.Job.Kind != model.KWhoAmI && c.Job.Kind != model.KApps:
					t.Errorf("%s: box %d was asked for %+v", what, i, c.Job)
				}
			}
			if n := len(backed); backups && i < 2 && (n != 3 || backed[1].Sub(backed[0]) != model.AllBackupsEvery || backed[2].Sub(backed[1]) != model.AllBackupsEvery) {
				t.Errorf("%s: box %d's backups were read at %v", what, i, backed)
			}
			// An app's first alerts read after a change of seat can come
			// early, in its new place in the cycle.
			if n := len(at); n < int(2*time.Minute/every[i]) || at[n-1].Sub(at[n-2]) != every[i] {
				t.Errorf("%s: box %d's alerts were read at %v, want %v apart", what, i, at, every[i])
			}
			for k := 1; k < len(at); k++ {
				if got := at[k].Sub(at[k-1]); got > every[i] {
					t.Errorf("%s: box %d's alerts were read %v apart, want %v at most", what, i, got, every[i])
				}
			}
		}
	}
	const fast, slow = 15 * time.Second, time.Minute
	twoMinutes("on all from the start", -1, [3]time.Duration{fast, fast, fast})
	h.press("2")
	twoMinutes("on all, every box's apps in front", -1, [3]time.Duration{fast, fast, fast})
	h.press(tcell.KeyRight)
	h.open(app("ledger"))
	h.press(tcell.KeyLeft)
	twoMinutes("on all", -1, [3]time.Duration{fast, fast, fast})
	h.press(tcell.KeyRight)
	if h.at() != 0 || h.top() != app("ledger") {
		t.Fatalf("→ from all: stop %d, %v", h.at(), h.top())
	}
	from := len(h.fakes[0].Calls)
	twoMinutes("on dev", 0, [3]time.Duration{fast, slow, slow})
	open := 0
	for _, c := range h.fakes[0].Calls[from:] {
		if c.Job == (model.Job{Kind: model.KStatus, App: "ledger"}) {
			open++
		}
	}
	if want := int(2 * time.Minute / model.FocusEvery); open < want {
		t.Errorf("back on dev, its open app was read %d times in two minutes, want %d", open, want)
	}
	h.press(tcell.KeyLeft, "3")
	twoMinutes("on all again, every box's alerts in front", -1, [3]time.Duration{fast, fast, fast})
	h.tap("4")
	twoMinutes("every box's backups in front", -1, [3]time.Duration{fast, fast, fast})
	h.press("?")
	twoMinutes("help over them", -1, [3]time.Duration{fast, fast, fast})
}

// went is where a : word leads: what the notice says, or the stop, the
// tab and the screen in front.
type went struct {
	says string
	at   int
	tab  model.Screen
	on   model.Screen
}

// TestAllWords (phase 2's test 14): 5.2's table, each word typed on the
// alerts tab in three runs: several boxes under all, several with prod in
// front, and one box. Every word run knows is in the table, but q and
// quit. S is whole on the crumb's row at 60 columns, the same for every
// word and what follows it, with no box answered, with one stopped, and
// paused. Then what Tab completes in each run.
func TestAllWords(t *testing.T) {
	t.Parallel()
	const (
		allTab, apps, alerts, backups, rules, me = model.ScreenBox, model.ScreenApps, model.ScreenAlerts, model.ScreenBackups, model.ScreenRules, model.ScreenMe
		oneBox                                   = model.ScreenOneBox
		oneRun                                   = "this run has one box: there is no :all"
	)
	says := func(s string) went { return went{says: s} }
	s := says(specS)
	under := func(tab model.Screen) went {
		switch tab {
		case allTab:
			return went{at: -1, tab: tab, on: model.ScreenBoxes}
		case apps:
			return went{at: -1, tab: tab, on: model.ScreenAllApps}
		case alerts:
			return went{at: -1, tab: tab, on: model.ScreenAllAlerts}
		case backups:
			return went{at: -1, tab: tab, on: model.ScreenAllBackups}
		}
		return went{at: -1, tab: tab, on: oneBox}
	}
	// on is a place in a run of several with prod in front, box its place
	// in a run of one box.
	type row struct {
		typed        string
		all, on, box went
	}
	same := func(typed string, all, w went) row {
		one := w
		one.at = 0
		if w.says == "" {
			w.at = 1
		}
		return row{typed, all, w, one}
	}
	table := []row{
		{":all", under(allTab), under(allTab), says(oneRun)},
		{":all prod", says(`one word too many: "prod" is more than :all takes`), says(`one word too many: "prod" is more than :all takes`), says(oneRun)},
		{":box all", under(allTab), under(allTab), says(`one word too many: "all" is more than :box takes`)},
		{":box dev", went{at: 0, tab: alerts, on: alerts}, went{at: 0, tab: alerts, on: alerts}, says(`one word too many: "dev" is more than :box takes`)},
		{":box zzz", says(`no box "zzz" in this run`), says(`no box "zzz" in this run`), says(`one word too many: "zzz" is more than :box takes`)},
		same(":box", under(allTab), went{tab: allTab, on: model.ScreenBox}),
		same(":status", s, says("status needs an app: :status <app>")),
		same(":status blog", s, went{tab: apps, on: model.ScreenApp}),
		same(":status zzz", s, says(`no app "zzz" that you may view here`)),
		same(":status a b c", s, says(`one word too many: "b c" is more than :status takes`)),
		same(":app blog", s, went{tab: apps, on: model.ScreenApp}),
		same(":deploys blog", s, went{tab: apps, on: model.ScreenApp}),
		same(":deploys blog e9a0b3f2c118", s, went{tab: apps, on: model.ScreenRecord}),
		same(":deploys blog .x", s, says(`".x" is not a version (letters, digits, . _ -, at most 64; not starting with .)`)),
		same(":logs", s, says("logs needs an app: :logs <app>")),
		same(":logs blog", s, went{tab: apps, on: model.ScreenLogs}),
		same(":metrics", s, went{tab: allTab, on: model.ScreenBoxMetrics}),
		same(":metrics blog 24h", s, went{tab: apps, on: model.ScreenMetrics}),
		same(":metrics blog 9z", s, says(`"9z" is not a window: 1h, 24h, 7d or 14d`)),
		same(":rules hostile", s, went{tab: apps, on: model.ScreenAppRules}),
		same(":rules a b", s, says(`one word too many: "b" is more than :rules takes`)),
		same(":rules", under(rules), went{tab: rules, on: rules}),
		same(":apps", under(apps), went{tab: apps, on: apps}),
		same(":apps x", says(`one word too many: "x" is more than :apps takes`), says(`one word too many: "x" is more than :apps takes`)),
		same(":alerts", under(alerts), went{tab: alerts, on: alerts}),
		same(":backups", under(backups), went{tab: backups, on: backups}),
		same(":me", under(me), went{tab: me, on: me}),
		same(":whoami", under(me), went{tab: me, on: me}),
		same(":help", went{at: -1, tab: alerts, on: model.ScreenHelp}, went{tab: alerts, on: model.ScreenHelp}),
		same(":keys", went{at: -1, tab: alerts, on: model.ScreenHelp}, went{tab: alerts, on: model.ScreenHelp}),
		same(":zzz", says(`? lists the : views; no command "zzz" here`), says(`? lists the : views; no command "zzz" here`)),
	}
	for _, w := range wordsOfRun(t) {
		if w != "q" && w != "quit" && !slices.ContainsFunc(table, func(r row) bool { return strings.Fields(r.typed)[0] == ":"+w }) {
			t.Errorf("the table has no row for :%s", w)
		}
	}
	runs := []*several{startBoxes(t, 60, 16, 2, nil), startBoxes(t, 60, 16, 2, nil), {harness: start(t, 60, 16, nil)}}
	for _, h := range runs[:2] {
		h.press()
	}
	for _, r := range table {
		for run, want := range []went{r.all, r.on, r.box} {
			h := runs[run]
			h.loop(func() {
				h.u.closeLine()
				if h.u.toBox([]int{onAll, 1, 0}[run]); h.u.front() == nil {
					h.u.allPlaces = newAllPlaces()
				} else {
					h.u.front().places = newPlaces()
				}
				h.u.tab = alerts
				h.u.show()
			})
			h.typeIn(r.typed)
			var got went
			h.loop(func() {
				if got = (went{says: h.u.notice.Text()}); got.says == "" {
					got = went{at: h.u.at, tab: h.u.tab, on: h.u.top().Screen}
				}
			})
			if got != want {
				t.Errorf("%s in run %d: %+v, want %+v", r.typed, run, got, want)
			}
		}
	}

	h := startBoxes(t, 60, 16, 4, nil)
	h.on(func() { h.u.key(tcell.NewEventKey(tcell.KeyLeft, 0, tcell.ModNone)) })
	for _, state := range []struct {
		name string
		to   func()
	}{
		{"no box answered", func() {}},
		{"three answered and one stopped", func() { h.press() }},
		{"after a pause", func() { h.now = h.now.Add(model.Idle + time.Minute); h.press() }},
	} {
		state.to()
		for _, w := range []string{"status", "app", "deploys", "logs", "metrics", "rules"} {
			for _, args := range []string{"", " ledger", " zzz", " ledger 9z", " a b c d e f"} {
				if w == "rules" && args == "" {
					continue
				}
				h.on(func() {
					for _, r := range ":" + w + args {
						if ev := h.u.key(tcell.NewEventKey(tcell.KeyRune, r, tcell.ModNone)); ev != nil {
							h.u.prompt.InputHandler()(ev, nil)
						}
					}
					h.u.key(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone))
				})
				if got := strings.Split(h.screen(), "\n")[3]; got != specS {
					t.Errorf("%s, :%s%s: the crumb's row is %q, want %q", state.name, w, args, got, specS)
				}
			}
		}
	}

	complete := func(h *harness, typed string) (out []string) {
		h.loop(func() { h.u.promptMode = ':'; out = h.u.complete(typed); h.u.promptMode = 0 })
		return out
	}
	sv := startBoxes(t, 60, 16, 2, nil)
	sv.press()
	one := start(t, 60, 16, nil)
	hold := func(run string, h *harness, want map[string][]string) {
		t.Helper()
		for typed, w := range want {
			if got := complete(h, typed); !slices.Equal(got, w) {
				t.Errorf("%s: %q completes to %q, want %q", run, typed, got, w)
			}
		}
	}
	hold("on a box", sv.harness, map[string][]string{"a": {"apps", "alerts", "all"}, "al": {"alerts", "all"}, "b": {"box", "backups", "box dev.example.com", "box prod.example.com"}})
	hold("one box", one, map[string][]string{"al": {"alerts"}, "all": nil, "box": nil})
	sv.press(tcell.KeyLeft)
	hold("under all", sv.harness, map[string][]string{
		"a": {"apps", "all"}, "al": {"all"}, "b": {"box dev.example.com", "box prod.example.com"}, "w": {"whoami"}, "h": {"help"}, "q": {"quit"},
		"s": nil, "d": nil, "r": nil, "l": nil, "m": nil, "ba": nil,
	})
}

// TestAllFromHelp: :all and :box, typed over help on a tab of all, close
// help and open tab 1; a tab of all left with help open has it open, at
// the row it was scrolled to, on a return from a box and from a tab.
func TestAllFromHelp(t *testing.T) {
	t.Parallel()
	for _, w := range []string{":all", ":box", ":box all"} {
		h := startBoxes(t, 60, 16, 2, nil)
		h.press()
		h.press(tcell.KeyLeft, "1", "?")
		h.typeIn(w)
		if h.at() != -1 || h.tab() != model.ScreenBox || !slices.Equal(h.stack(), listScreen) {
			t.Errorf("%s from help: stop %d, tab %v, %v", w, h.at(), h.tab(), h.stack())
		}
	}
	h := startBoxes(t, 60, 16, 2, nil)
	h.press()
	h.press(tcell.KeyLeft, "4", "?", tcell.KeyDown, tcell.KeyDown, tcell.KeyDown)
	for _, away := range [][]any{{tcell.KeyRight, tcell.KeyLeft}, {"5", "4"}, {"1", tcell.KeyRight, "?", tcell.KeyDown, tcell.KeyLeft, "4"}} {
		h.press(away...)
		if k := h.scrolledTo(); h.at() != -1 || h.top().Screen != model.ScreenHelp || k != 3 {
			t.Errorf("after %v: stop %d, %v, scrolled to %d; want help at 3", away, h.at(), h.top(), k)
		}
	}
}

func (h *several) scrolledTo() int {
	var row int
	h.loop(func() { row, _ = h.u.page.GetScrollOffset() })
	return row
}

// TestAllGoldens (phase 2's test 15, for PR 2E): six sample boxes under
// all at 60x16, 80x24, 100x30 and 120x40, from the start: before any
// answer, answered, with a cursor on the list and an overlay of its box, on each
// tab, with a cursor on every box's apps and on their alerts, and c, y and enter there, every box's apps filtered, a : word of one box's refused, help, the key asked for prod, and
// paused; then two boxes, none stopped, with no cursor and with one, both
// paused with their alerts read, and both of sample data.
func TestAllGoldens(t *testing.T) {
	t.Parallel()
	var whats []string
	frames := map[string][]string{}
	for _, sz := range goldenSizes {
		h := startAll(t, sz[0], sz[1], 6, nil)
		snap := func(what string) {
			if len(frames[what]) == 0 {
				whats = append(whats, what)
			}
			frames[what] = append(frames[what], fmt.Sprintf("== %s, %dx%d\n%s", what, sz[0], sz[1], h.screen()))
		}
		pause := func() {
			for range 63 {
				h.now = h.now.Add(10 * time.Second)
				h.pumpUnseen()
			}
			h.sync()
		}
		snap("no box has answered, tab 1")
		for range 4 {
			h.now = h.now.Add(10 * time.Second)
			h.press()
		}
		snap("answered, tab 1")
		h.press("j", "j", "j")
		snap("a cursor on the third row")
		h.press("c")
		snap("c on the third row")
		h.press("y")
		snap("y on the third row")
		h.press(tcell.KeyEscape, tcell.KeyHome, "y")
		snap("y on the first row, which is stopped")
		h.press(tcell.KeyEscape, "?")
		snap("help over the list")
		h.press(tcell.KeyEscape)
		for i := 2; i <= 6; i++ {
			h.press(strconv.Itoa(i))
			snap(fmt.Sprintf("tab %d", i))
		}
		h.press("2", "j", "j", "j")
		snap("tab 2, a cursor on the third row")
		h.press("c")
		snap("c on tab 2's third row")
		h.press("y")
		snap("y on tab 2's third row")
		h.press(tcell.KeyEscape, "?")
		snap("help over every box's apps")
		h.press(tcell.KeyEscape, tcell.KeyEnter)
		snap("enter on the third row")
		h.typeIn(":all")
		h.press("2", "/shop")
		snap("tab 2, /shop typed")
		h.press(tcell.KeyEnter)
		snap("tab 2, filtered by shop")
		h.press("/", "x", tcell.KeyEnter)
		snap("tab 2, a filter that no app matches")
		h.press("/", tcell.KeyEscape)
		h.press("3", "j", "j", "j")
		snap("tab 3, a cursor on the third row")
		h.press("c")
		snap("c on tab 3's third row")
		h.press("y")
		snap("y on tab 3's third row")
		h.press(tcell.KeyEscape, "?")
		snap("help over every box's alerts")
		h.press(tcell.KeyEscape, tcell.KeyEnter)
		snap("enter on tab 3's third row")
		h.typeIn(":all")
		h.press("2")
		h.typeIn(":status blog")
		snap(":status blog refused")
		h.press("?")
		snap("help")
		h.press(tcell.KeyEscape)
		h.loop(func() { h.box(1).S.Key.Hardware = true })
		signs := h.u.signs(h.box(1), h.clock)
		signs(true)
		snap("the key asked for prod")
		signs(false)
		pause()
		snap("paused")
		h.press("1")
		pause()
		snap("paused, tab 1")
		h = startAll(t, sz[0], sz[1], 2, nil)
		h.press()
		snap("two boxes")
		h.press("j")
		snap("two boxes, a cursor")
		h.press("2", "1")
		pause()
		snap("two boxes, paused")
		h.loop(func() {
			for _, b := range h.u.boxes {
				b.S.Demo = true
			}
		})
		h.press("x")
		snap("two boxes of sample data")
	}
	var out strings.Builder
	for _, w := range whats {
		out.WriteString(strings.Join(frames[w], ""))
	}
	golden(t, "boxes-all", out.String())
}
