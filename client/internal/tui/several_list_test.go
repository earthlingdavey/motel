package tui

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/smallhoursorg/motel/client/internal/tui/demo"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// listed is the list of boxes as drawn, by host from the top row down,
// and the place in it of the row drawn reversed, -1 for none. It is what
// the person sees: nothing of it is asked of the code under test. The
// names are whole hosts. An overlay hides it, and none is then given.
func (h *several) listed() (hosts []string, on int) {
	on = -1
	h.loop(func() {
		if h.u.top().Screen != model.ScreenBoxes || h.u.overlay != 0 {
			return
		}
		cells, w, height := h.scr.(*beeps).GetContents()
		for y := 5; y < height-1; y++ {
			host := ""
			for x := 3; x < w && string(cells[y*w+x].Runes) != " "; x++ {
				host += string(cells[y*w+x].Runes)
			}
			if host == "" {
				return
			}
			if _, _, attr := cells[y*w+3].Style.Decompose(); attr&tcell.AttrReverse != 0 {
				on = len(hosts)
			}
			hosts = append(hosts, host)
		}
	})
	return hosts, on
}

// picked is the host on the row the cursor is drawn on, "" for none.
func (h *several) picked() string {
	hosts, on := h.listed()
	if on < 0 {
		return ""
	}
	return hosts[on]
}

// typing says the : or / line has the keys.
func (h *several) typing() (on bool) {
	h.loop(func() { on = h.u.App.GetFocus() == h.u.prompt })
	return on
}

// tap is press with no read made.
func (h *several) tap(keys ...any) {
	every := h.every
	h.every = func(bool) {}
	h.press(keys...)
	h.every = every
}

// crowd is n boxes that this person views, b01.example.com first: each
// has one app, and nothing needs a look.
func crowd(n int) func(func() time.Time) []demo.FakeBox {
	return func(now func() time.Time) (out []demo.FakeBox) {
		for i := range n {
			host := fmt.Sprintf("b%02d.example.com", i+1)
			f := &demo.Fake{Now: now, Host: host}
			f.Body("whoami.json", strings.Replace(boxWhoami, "@BOX@", host, 1))
			f.Body("apps.json", `{"apps":[{"name":"blog","summary":{"phase":"idle","running":true,"current_version":"v1","newest_deploy":{"version":"v1","status":"succeeded"}}}]}`)
			f.Body("box-alerts.json", boxAlerts())
			out = append(out, demo.FakeBox{Host: host, Fake: f})
		}
		return out
	}
}

// says gives box i a new answer about its alerts, one of severity firing
// or, for "", none, applied as drive applies it, and draws the frame
// after it only where drawn is set.
func (h *several) says(i int, severity string, drawn bool) {
	h.t.Helper()
	b := h.box(i)
	body := boxAlerts()
	if severity != "" {
		body = boxAlerts(alertRow("a", severity, t0))
	}
	h.fakes[i].Body("box-alerts.json", body)
	apply, err := b.S.Fetch(context.Background(), b.client, model.Job{Kind: model.KBoxAlerts})
	if err != nil {
		h.t.Fatal(err)
	}
	if run := func() { h.u.applied(b, apply) }; drawn {
		h.on(run)
	} else {
		h.loop(run)
	}
}

func names(places ...int) (out []string) {
	for _, i := range places {
		out = append(out, fmt.Sprintf("b%02d.example.com", i+1))
	}
	return out
}

// TestListComesWithNoCursor (phase 2's test 13, 6.7): 20 boxes at 60x16.
// Each way the list comes into view, before the first answers and after,
// with the list left each time with the cursor on its last row: no row is
// reversed, the worst box's row is at the top (the first box's, while
// none has answered), and enter, c and y change nothing. With no cursor a sort,
// and a window to 60x40 and back, leave the top in view.
func TestListComesWithNoCursor(t *testing.T) {
	t.Parallel()
	ways := []struct {
		name       string
		away, back []any
	}{
		{"→", []any{tcell.KeyLeft}, []any{tcell.KeyRight}},
		{"←", []any{tcell.KeyRight}, []any{tcell.KeyLeft}},
		{"1", []any{"4"}, []any{"1"}},
		{"Tab", []any{"6"}, []any{tcell.KeyTab}},
		{"Shift-Tab", []any{"2"}, []any{tcell.KeyBacktab}},
		{":all", []any{":box b07", tcell.KeyEnter}, []any{":all", tcell.KeyEnter}},
		{":box", []any{"3"}, []any{":box", tcell.KeyEnter}},
		{"enter and :all", []any{tcell.KeyEnter}, []any{":all", tcell.KeyEnter}},
	}
	h := startOver(t, 60, 16, crowd(20))
	fresh := func(what string, top string) {
		t.Helper()
		hosts, on := h.listed()
		if on != -1 || len(hosts) != 10 || hosts[0] != top {
			t.Errorf("%s: the row reversed is %d, and the list begins %q; want none and %s first of 10", what, on, hosts[:min(1, len(hosts))], top)
		}
		run, boxes := h.runState(), h.boxesState()
		for _, key := range []any{tcell.KeyEnter, "c", "y"} {
			if h.tap(key); h.runState() != run || h.boxesState() != boxes {
				t.Errorf("%s: %v with no cursor changed the run or a box", what, key)
			}
		}
	}
	for _, answered := range []bool{false, true} {
		top, bottom := "b01.example.com", "b20.example.com"
		if answered {
			h.press()
			h.says(12, "critical", true)
			top = "b13.example.com"
		}
		fresh(fmt.Sprintf("the start, answered %v", answered), top)
		for _, w := range ways {
			what := fmt.Sprintf("%s, answered %v", w.name, answered)
			h.tap(tcell.KeyEnd)
			if got := h.picked(); got != bottom {
				t.Fatalf("%s: End put the cursor on %q, want %s", what, got, bottom)
			}
			h.tap(w.away...)
			// A box that whoami has not answered for opens on its apps, and
			// the list is on tab 1.
			if !answered && w.away[0] == tcell.KeyLeft || !answered && w.away[0] == tcell.KeyRight {
				h.tap(w.back...)
				h.tap("1")
			} else {
				h.tap(w.back...)
			}
			fresh(what, top)
		}
	}
	h.says(17, "critical", true)
	h.says(12, "", true)
	fresh("a sort", "b18.example.com")
	h.on(func() { h.scr.(*beeps).SetSize(60, 40) })
	if hosts, _ := h.listed(); len(hosts) != 20 {
		t.Fatalf("at 60x40 %d boxes are drawn, want all 20", len(hosts))
	}
	h.sync()
	h.on(func() { h.scr.(*beeps).SetSize(60, 16) })
	fresh("a window to 60x40 and back", "b18.example.com")
}

// TestCursorKeys (6.7's first table): each key with no cursor and with
// one on the sixth row, at 60x16, where ten of the 20 rows are drawn; and
// at each end. The rows drawn move only to keep the cursor in view.
func TestCursorKeys(t *testing.T) {
	t.Parallel()
	h := startOver(t, 60, 16, crowd(20))
	h.press()
	for _, c := range []struct {
		key        any
		none, some int
	}{
		{tcell.KeyDown, 1, 7}, {"j", 1, 7}, {tcell.KeyUp, 1, 5}, {"k", 1, 5}, {tcell.KeyHome, 1, 1},
		{tcell.KeyPgUp, 1, 1}, {tcell.KeyPgDn, 11, 16}, {tcell.KeyEnd, 20, 20},
	} {
		for _, some := range []bool{false, true} {
			h.press("2", "1")
			want := c.none
			if some {
				want = c.some
				h.press("j", "j", "j", "j", "j", "j")
			}
			h.press(c.key)
			if got := h.picked(); got != names(want - 1)[0] {
				t.Errorf("%v with a cursor %v: on %q, want row %d", c.key, some, got, want)
			}
		}
	}
	for _, c := range []struct {
		keys []any
		want int
	}{{[]any{tcell.KeyHome, tcell.KeyUp}, 1}, {[]any{tcell.KeyEnd, tcell.KeyDown}, 20}, {[]any{tcell.KeyEnd, tcell.KeyPgUp}, 10}} {
		if h.press(c.keys...); h.picked() != names(c.want - 1)[0] {
			t.Errorf("%v: on %q, want row %d", c.keys, h.picked(), c.want)
		}
	}
	h.press(tcell.KeyEnd, tcell.KeyUp, tcell.KeyUp, tcell.KeyUp)
	h.sync()
	if hosts, on := h.listed(); on != 6 || hosts[0] != "b11.example.com" {
		t.Errorf("End, then ↑ three times: row %d of the ten drawn from %q, want the seventh from b11.example.com", on+1, hosts[:1])
	}
}

// TestEnterTakesTheCursorsBox (phase 2's test 13; 3.1, A6, A7): 20 boxes
// at 60x16, the fourth critical and the ninth with a warning. With the
// cursor on each row in turn, an answer sorts the list so that another box
// comes to that row, drawn before enter or not yet: the cursor's own box
// gets worse, or better, or another moves past it. Enter selects the box
// whose row was reversed when the person put the cursor there. Then the
// same answers before the last ↓: it goes to the row under the cursor, or
// to the top one, in the rows last drawn, and enter selects that box.
func TestEnterTakesTheCursorsBox(t *testing.T) {
	t.Parallel()
	h := startOver(t, 60, 16, crowd(20))
	h.press()
	first := map[int]string{3: "critical", 8: "warning"}
	for i, s := range first {
		h.says(i, s, true)
	}
	// 6.7's order: critical, warning, then none, each in the run's order.
	sorted := func(severity map[int]string) (order []int) {
		for _, s := range []string{"critical", "warning", ""} {
			for i := range 20 {
				if severity[i] == s {
					order = append(order, i)
				}
			}
		}
		return order
	}
	press := func(k tcell.Key) {
		if ev := h.u.key(tcell.NewEventKey(k, 0, tcell.ModNone)); ev != nil {
			h.u.App.GetFocus().InputHandler()(ev, nil)
		}
	}
	down := func(n int) {
		h.on(func() {
			for range n {
				press(tcell.KeyDown)
			}
		})
	}
	cases := 0
	for row, box := range sorted(first) {
		here := 0
		for _, by := range []int{box, 19, 3, 8, 0} {
			for _, severity := range []string{"critical", ""} {
				after := maps.Clone(first)
				after[by] = severity
				if order := sorted(after); order[row] == box {
					continue // no other box comes to the cursor's row
				}
				here++
				for _, drawn := range []bool{true, false} {
					cases++
					what := fmt.Sprintf("the cursor on row %d, b%02d; b%02d says %q, drawn %v", row+1, box+1, by+1, severity, drawn)
					down(row + 1)
					if got := h.picked(); got != names(box)[0] {
						t.Fatalf("%s: the cursor is on %q", what, got)
					}
					h.says(by, severity, drawn)
					if hosts, on := h.listed(); drawn && (on < 0 || hosts[on] != names(box)[0]) {
						t.Errorf("%s: after the sort the cursor is on row %d of %q", what, on, hosts)
					}
					h.loop(func() { press(tcell.KeyEnter) })
					if got := h.at(); got != box {
						t.Errorf("%s: enter selected b%02d", what, got+1)
					}
					h.on(func() { h.u.toBox(onAll) })
					if hosts, _ := h.listed(); !slices.Equal(hosts, names(sorted(after)[:10]...)) {
						t.Errorf("%s: the answer sorts the list %q, want %v", what, hosts, sorted(after))
					}
					h.says(by, first[by], true)
				}
			}
		}
		if here == 0 {
			t.Errorf("no answer brings another box to row %d", row+1)
		}
	}
	keys := map[bool]int{}
	seen := sorted(first)
	for row, box := range seen {
		for _, by := range []int{box, 19, 3, 8, 0} {
			for _, severity := range []string{"critical", ""} {
				after := maps.Clone(first)
				after[by] = severity
				fresh := sorted(after)[0]
				if row > 0 {
					order := sorted(after)
					fresh = order[min(slices.Index(order, seen[row-1])+1, 19)]
				}
				if fresh == box {
					continue // the key goes to the same box in both orders
				}
				for _, drawn := range []bool{true, false} {
					cases++
					keys[row == 0]++
					want := map[bool]int{true: fresh, false: box}[drawn]
					what := fmt.Sprintf("b%02d says %q, drawn %v, before the ↓ to row %d", by+1, severity, drawn, row+1)
					down(row)
					h.says(by, severity, drawn)
					h.loop(func() { press(tcell.KeyDown) })
					h.loop(func() { press(tcell.KeyEnter) })
					if got := h.at(); got != want {
						t.Errorf("%s: enter selected b%02d, want b%02d", what, got+1, want+1)
					}
					h.on(func() { h.u.toBox(onAll) })
					h.says(by, first[by], true)
				}
			}
		}
	}
	if keys[true] == 0 || keys[false] == 0 {
		t.Errorf("the first ↓ and a later one were tried %v times", keys)
	}
	t.Logf("%d cases", cases)
}

// TestCursorStaysOrGoes (6.7's second table, with a cursor; A2, A4): what
// leaves the cursor on its box, in view, and what takes it away.
func TestCursorStaysOrGoes(t *testing.T) {
	t.Parallel()
	h := startOver(t, 60, 16, crowd(20))
	h.press()
	h.press(tcell.KeyEnd)
	const last = "b20.example.com"
	size := func(w, hh int) { h.on(func() { h.scr.(*beeps).SetSize(w, hh) }) }
	for _, c := range []struct {
		name string
		do   func()
	}{
		{"its box the worst", func() { h.says(19, "critical", true) }},
		{"its box quiet again", func() { h.says(19, "", true) }},
		{"c, scrolled, and esc", func() { h.press("c", tcell.KeyDown, tcell.KeyEnd, tcell.KeyPgUp, "j", tcell.KeyEscape) }},
		{"y, 1 and esc", func() { h.press("y", "1", tcell.KeyEscape) }},
		{"ctrl-r and r", func() { h.press(tcell.KeyCtrlR, "r") }},
		{"help and esc", func() { h.press("?", tcell.KeyPgDn, tcell.KeyDown, tcell.KeyEscape) }},
		{"the : line and esc", func() { h.press(":", "al", tcell.KeyEscape) }},
		{"1", func() { h.press("1") }},
		{":all", func() { h.typeIn(":all") }},
		{":box all", func() { h.typeIn(":box all") }},
		{":box", func() { h.typeIn(":box") }},
		{"help and :all", func() { h.press("?"); h.typeIn(":all") }},
		{"help and :box", func() { h.press("?"); h.typeIn(":box") }},
		{"a refused word", func() { h.typeIn(":status blog") }},
		{"a window too small and back", func() { size(60, 15); size(60, 16) }},
		{"a tall window and back", func() { size(60, 40); size(60, 16) }},
	} {
		if c.do(); h.picked() != last {
			t.Errorf("%s: the cursor is on %q, want %s:\n%s", c.name, h.picked(), last, h.screen())
		}
	}
	for _, c := range []struct {
		name string
		do   func()
	}{
		{"another tab", func() { h.press("5", "1") }},
		{"help over another tab", func() { h.press("5", "?", "1") }},
		{"→ ←", func() { h.press(tcell.KeyRight, tcell.KeyLeft) }},
		{":box b03 and :all", func() { h.typeIn(":box b03"); h.typeIn(":all") }},
		{"enter and :all", func() { h.press(tcell.KeyEnter); h.typeIn(":all") }},
	} {
		h.press(tcell.KeyEnd)
		if h.picked() != last {
			t.Fatalf("%s: End put no cursor on %s", c.name, last)
		}
		if c.do(); h.picked() != "" || h.at() != -1 || h.top().Screen != model.ScreenBoxes {
			t.Errorf("%s: stop %d, %v, the cursor on %q, want the list with none", c.name, h.at(), h.top(), h.picked())
		}
	}
}

// TestListLeavesTheBoxes: a box left with a filter and a cursor in its
// apps, and one in an app's deploys, has them as they were after the
// list's cursor has moved, enter has selected another box, and enter
// selects it again; and a box not gone to keeps its first rows.
func TestListLeavesTheBoxes(t *testing.T) {
	t.Parallel()
	h := startBoxes(t, 80, 24, 3, twins)
	h.press()
	h.press(tcell.KeyRight, "2", "/", "i", tcell.KeyEnter, "j", "j")
	apps := h.kept()
	h.open(app("blog"))
	h.press("j", "j")
	left := h.kept()
	if apps.appAt < 3 || left.deployAt < 2 || left.v.Screen != model.ScreenApp {
		t.Fatalf("the test set no cursors: %+v, %+v", apps, left)
	}
	others := h.untouched(h.box(0)) + h.untouched(h.box(2))
	h.typeIn(":all")
	for _, keys := range [][]any{{tcell.KeyEnd}, {"k"}, {tcell.KeyHome}, {"5"}, {"1"}} {
		h.press(keys...)
	}
	if got := h.untouched(h.box(0)) + h.untouched(h.box(2)); got != others {
		t.Errorf("the list's keys changed a box not gone to:\n%s\n%s", others, got)
	}
	enter := func(host string) {
		t.Helper()
		h.typeIn(":all")
		for i := 0; h.picked() != host; i++ {
			if i > 3 {
				t.Fatalf("no row for %s", host)
			}
			h.press(tcell.KeyDown)
		}
		h.press(tcell.KeyEnter, "2")
	}
	enter(h.box(2).S.Host)
	enter(h.box(1).S.Host)
	if got := h.kept(); got != left {
		t.Errorf("selected again its app shows %+v, want %+v as left", got, left)
	}
	apps.deployAt = left.deployAt
	if h.press(tcell.KeyEscape); h.kept() != apps {
		t.Errorf("selected again its apps show %+v, want %+v as left", h.kept(), apps)
	}
	if got := h.untouched(h.box(0)); !strings.HasPrefix(others, got) {
		t.Errorf("a box not gone to is\n%s\nwant\n%s", got, others)
	}
}

// TestCursorInViewAsTheWindowShrinks: 20 boxes, the cursor on each row in
// a window that holds them all. In the first frame of a smaller one the
// cursor's row is drawn, reversed; and, where an overlay was open as the
// window shrank, in the first frame after it closes.
func TestCursorInViewAsTheWindowShrinks(t *testing.T) {
	t.Parallel()
	h := startOver(t, 60, 40, crowd(20))
	h.press()
	for _, to := range [][2]int{{60, 16}, {120, 16}, {80, 24}} {
		h.press("2", "1")
		for row := range 20 {
			h.tap(tcell.KeyDown)
			h.on(func() { h.scr.(*beeps).SetSize(to[0], to[1]) })
			if got := h.picked(); got != names(row)[0] {
				t.Errorf("60x40 to %v, the cursor on row %d: it is drawn on %q", to, row+1, got)
			}
			h.on(func() { h.scr.(*beeps).SetSize(60, 40) })
			// The same with an overlay open: the list is as it was left.
			h.tap("c")
			h.on(func() { h.scr.(*beeps).SetSize(to[0], to[1]) })
			title, _ := h.overlay()
			h.tap(tcell.KeyEscape)
			if got := h.picked(); title != "command · "+names(row)[0] || got != names(row)[0] {
				t.Errorf("60x40 to %v over an overlay, the cursor on row %d: the overlay is %q, then the cursor is drawn on %q", to, row+1, title, got)
			}
			h.on(func() { h.scr.(*beeps).SetSize(60, 40) })
		}
	}
}

// TestColumnsStay: twelve boxes at 60x16, where ten rows are drawn, the
// longest host and the widest STATE each on one row. The heading is the
// same as the list scrolls to its end and back, and as a sort takes
// either row in or out of view.
func TestColumnsStay(t *testing.T) {
	t.Parallel()
	h := startOver(t, 60, 16, func(now func() time.Time) []demo.FakeBox {
		fbs := crowd(12)(now)
		long := &fbs[11]
		long.Host = "customer-portal.example.com"
		long.Fake.Host = long.Host
		long.Fake.Body("whoami.json", strings.Replace(boxWhoami, "@BOX@", long.Host, 1))
		return fbs
	})
	h.press()
	h.fakes[0].Set("whoami", &model.Failure{Kind: model.FailSignedOut, Message: "no"})
	h.on(func() { h.box(0).S.Engine.Again(h.now, model.Job{Kind: model.KWhoAmI}) })
	h.press()
	head := func() string { return strings.Split(h.screen(), "\n")[4] }
	want, drawn := head(), map[string]bool{}
	for _, c := range []struct {
		name string
		do   func()
	}{
		{"the top", func() {}},
		{"End", func() { h.press(tcell.KeyEnd) }},
		{"Home", func() { h.press(tcell.KeyHome) }},
		{"the long host critical", func() { h.says(11, "critical", true) }},
		{"the long host quiet", func() { h.says(11, "", true) }},
	} {
		c.do()
		hosts, _ := h.listed()
		drawn[fmt.Sprint(slices.Contains(hosts, h.box(0).S.Host), slices.Contains(hosts, h.box(11).S.Host))] = true
		if got := head(); got != want {
			t.Errorf("%s: the heading is\n%q\nwant\n%q", c.name, got, want)
		}
	}
	if !drawn["true false"] || !drawn["false true"] {
		t.Errorf("the two rows came and went only so: %v", drawn)
	}
}

// TestCursorFooter (6.10): the list's footer offers what a key does there:
// enter, c and y with a cursor on it alone, and r with a box stopped
// alone, until r is pressed; with an overlay open it is the overlay's.
// Tab 3's says the same of the alert the cursor is on, and tab 2's of the
// app, but for c and y; with no row TestAppsEmpty's and
// TestAlertsSaid's; tab 4's says of a box what tab 1's does; tab 5's names the way to a list.
func TestCursorFooter(t *testing.T) {
	t.Parallel()
	h := startOver(t, 60, 16, crowd(2))
	h.press()
	foot := func(what, want string) {
		t.Helper()
		if got := strings.Split(h.screen(), "\n")[15]; got != want {
			t.Errorf("%s: the footer is %q, want %q", what, got, want)
		}
	}
	foot("no cursor", "↑↓ pick a box  ? more  q quit")
	h.press(tcell.KeyDown)
	foot("a cursor", "enter that box  ↑↓ move  c cmd  y json  ? more  q quit")
	h.press("c")
	foot("the command", "esc close  c command  y json  P quit and print  ↑↓ scroll")
	h.press(tcell.KeyEscape)
	h.stops(1, &model.Failure{Kind: model.FailSignedOut, Message: "b02.example.com did not accept your key"})
	foot("a cursor, a box stopped", "enter that box  ↑↓ move  r ask again  ? more  q quit")
	h.press("2", "1")
	foot("no cursor, a box stopped", "↑↓ pick a box  r ask again  ? more  q quit")
	h.tap("r")
	foot("r pressed, whoami not answered yet", "↑↓ pick a box  ? more  q quit")
	h.press()
	foot("refused again", "↑↓ pick a box  r ask again  ? more  q quit")
	h.press("2")
	foot("tab 2, no cursor, a box stopped", "↑↓ pick an app  / filter  r ask again  ? more  q quit")
	h.press(tcell.KeyDown)
	foot("tab 2, a cursor, a box stopped", "enter open it on its box  ↑↓ move  r ask again  ? more")
	h.says(0, "warning", true)
	h.press("3")
	foot("tab 3, no cursor, a box stopped", "↑↓ pick an alert  r ask again  ? more  q quit")
	h.press(tcell.KeyDown)
	foot("tab 3, a cursor, a box stopped", "enter go to its box  ↑↓ move  r ask again  ? more")
	h.press("4")
	foot("tab 4, no cursor, a box stopped", "↑↓ pick a box  r ask again  ? more  q quit")
	h.press(tcell.KeyDown)
	foot("tab 4, a cursor, a box stopped", "enter its backups  ↑↓ move  r ask again  ? more")
	h.press("2", tcell.KeyDown)
	h.fakes[1].Set("whoami", nil)
	h.now = h.now.Add(10 * time.Second)
	h.press("r")
	foot("tab 2, a cursor", "enter open it on its box  ↑↓ move  / filter  ? more")
	h.press("1", "2")
	foot("tab 2, no cursor", "↑↓ pick an app  / filter  ? more  q quit")
	h.press("3")
	foot("tab 3, no cursor", "↑↓ pick an alert  ? more  q quit")
	h.press(tcell.KeyDown)
	foot("tab 3, a cursor", "enter go to its box  ↑↓ move  c cmd  y json  ? more")
	h.press("4")
	foot("tab 4, no cursor", "↑↓ pick a box  ? more  q quit")
	h.press(tcell.KeyDown)
	foot("tab 4, a cursor", "enter its backups  ↑↓ move  c cmd  y json  ? more")
	h.press("5")
	foot("tab 5", "←→ a box  1 boxes  : go to  ? more  q quit")
}

// TestStartIgnoresTheView (2.1): a run of several opens on the list
// whatever view it is given; one box opens on that view.
func TestStartIgnoresTheView(t *testing.T) {
	t.Parallel()
	now := func() time.Time { return t0 }
	one := func(host string) *box {
		return boxOf(Options{Session: &model.Session{Host: host, Key: demo.Key, Now: now, Engine: model.NewEngine(t0)}, Client: &demo.Fake{Now: now}})
	}
	for _, v := range []model.View{{Screen: model.ScreenApps}, app("blog")} {
		if u := newUI([]*box{one("a.example.com"), one("b.example.com")}, false, v); u.at != onAll || u.tab != model.ScreenBox || !slices.Equal(u.stack(), listScreen) {
			t.Errorf("two boxes given %v: stop %d, tab %v, %v", v, u.at, u.tab, u.stack())
		}
		if u := newUI([]*box{one("a.example.com")}, false, v); u.at != 0 || u.top() != v {
			t.Errorf("one box given %v: stop %d, %v", v, u.at, u.top())
		}
	}
}

// TestEnterOpensATabItMay (phase 2's test 25, A5): enter on a box opens
// its box tab where the person views the box, else its apps, and says
// nothing either way; whoami's answer after it leaves the tab; and enter
// on it again goes by what is known then. esc goes back to the list with
// the cursor on the box each time. A box stopped, by a refused key
// or an answer about another, shows its stop screen, saying nothing.
func TestEnterOpensATabItMay(t *testing.T) {
	t.Parallel()
	whoami := func(roles string) string {
		return `{"name":"lee@example.net","key":"` + demo.Key.Fingerprint + `","roles":[` + roles + `],"box":"b01.example.com","version":"v0.8.2","protocol":1,"token_expires_at":"@9m"}`
	}
	const viewer, blog = `{"role":"viewer","scope":"box"}`, `{"role":"viewer","scope":"app:blog"}`
	noAnswer := &model.Failure{Kind: model.FailNoAnswer, Message: "b01.example.com did not answer"}
	for _, c := range []struct {
		name  string
		set   func(f *demo.Fake)
		tab   model.Screen
		on    model.Screen
		later model.Screen // the tab after whoami lists the box, and enter again
	}{
		{"a viewer of the box", func(f *demo.Fake) { f.Body("whoami.json", whoami(viewer)) }, model.ScreenBox, model.ScreenBox, model.ScreenBox},
		{"app grants", func(f *demo.Fake) { f.Body("whoami.json", whoami(blog)) }, model.ScreenApps, model.ScreenApps, model.ScreenBox},
		{"no grant", func(f *demo.Fake) { f.Body("whoami.json", whoami("")) }, model.ScreenApps, model.ScreenApps, model.ScreenBox},
		{"whoami not answered", func(f *demo.Fake) { f.Set("whoami", noAnswer) }, model.ScreenApps, model.ScreenApps, model.ScreenBox},
		{"a refused key", func(f *demo.Fake) {
			f.Set("whoami", &model.Failure{Kind: model.FailSignedOut, Message: "b01.example.com did not accept your key"})
		}, model.ScreenApps, model.ScreenRefused, 0},
		{"another key", func(f *demo.Fake) { f.Body("whoami.json", otherKey) }, model.ScreenApps, model.ScreenRefused, 0},
	} {
		h := startOver(t, 80, 24, func(now func() time.Time) []demo.FakeBox {
			fbs := crowd(2)(now)
			c.set(fbs[0].Fake)
			return fbs
		})
		h.press()
		enter := func(when string, tab, on model.Screen) {
			t.Helper()
			for h.picked() != "b01.example.com" {
				h.press(tcell.KeyDown)
			}
			h.press(tcell.KeyEnter)
			if h.press(tcell.KeyEscape); h.at() != onAll || h.tab() != model.ScreenBox || h.picked() != "b01.example.com" {
				t.Errorf("%s, %s: esc to stop %d, tab %v, the cursor on %q", c.name, when, h.at(), h.tab(), h.picked())
			}
			h.press(tcell.KeyEnter)
			var says string
			h.loop(func() { says = h.u.notice.Text() })
			if h.at() != 0 || h.tab() != tab || h.top().Screen != on || says != "" {
				t.Errorf("%s, %s: stop %d, tab %v, %v, saying %q; want box 0, tab %v, screen %v and nothing said", c.name, when, h.at(), h.tab(), h.top(), says, tab, on)
			}
		}
		enter("enter", c.tab, c.on)
		if c.later == 0 {
			continue
		}
		h.fakes[0].Set("whoami", nil)
		h.fakes[0].Body("whoami.json", whoami(viewer))
		h.now = h.now.Add(model.MeAlways + time.Minute)
		h.press()
		if a := h.box(0).S.Access(); a != model.AccessBox || h.tab() != c.tab {
			t.Errorf("%s: after whoami lists the box, access %v, tab %v, want tab %v", c.name, a, h.tab(), c.tab)
		}
		h.typeIn(":all")
		enter("enter again", c.later, c.later)
	}
}

// TestListColours: a critical alert's mark is red and STATE beside it is
// not; with no colour neither is.
func TestListColours(t *testing.T) {
	t.Parallel()
	for _, colour := range []bool{true, false} {
		h := startOver(t, 80, 24, crowd(2))
		h.loop(func() { h.u.Colour = colour })
		h.press()
		h.says(1, "critical", true)
		var mark, state string
		h.loop(func() { mark, state = h.u.list.GetCell(1, 0).Text, h.u.list.GetCell(1, 2).Text })
		if !strings.Contains(mark, "✖") || !strings.Contains(state, "live") || colour != strings.Contains(mark, "red") || strings.Contains(state, "red") {
			t.Errorf("colour %v: the mark is %q, STATE %q", colour, mark, state)
		}
	}
}
