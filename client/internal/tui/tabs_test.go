package tui

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/smallhoursorg/motel/client/internal/tui/demo"
	"github.com/smallhoursorg/motel/client/internal/tui/door"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
	"github.com/smallhoursorg/motel/liveswap/wire"
)

// appsOnly makes the person a viewer of one app, not of the box.
func appsOnly(f *demo.Fake) {
	f.Body("whoami.json", `{"name":"bob@example.com","key":"SHA256:SAMPLE0000000000000000000000000000000000000","roles":[{"role":"viewer","scope":"app:blog"}],"box":"deploy.example.com","version":"v0.7.0","protocol":1,"token_expires_at":"@9m"}`)
}

// tab is the tab in front.
func (h *harness) tab() model.Screen {
	var t model.Screen
	h.on(func() { t = h.u.tab })
	return t
}

// tabCell is one cell of the tab row as drawn: its text, and whether it
// is dim or reversed.
type tabCell struct {
	s        string
	dim, rev bool
}

// tabRowCells is the tab row read from the screen's cells, where the
// frame laid it out.
func tabRowCells(h *harness) (text string, cells []tabCell) {
	done := make(chan struct{})
	h.u.App.QueueUpdate(func() {
		defer close(done)
		w, _ := h.scr.Size()
		_, y, _, _ := h.u.tabs.GetRect()
		for x := 0; x < w; {
			s, st, cw := h.scr.Get(x, y)
			_, _, a := st.Decompose()
			cells = append(cells, tabCell{s, a&tcell.AttrDim != 0, a&tcell.AttrReverse != 0})
			x += max(cw, 1)
		}
		text = cellRow(h.scr, y, 0, w).text
	})
	<-done
	return text, cells
}

// tabStyle is how the tab row draws label's first cell: dim, reversed,
// or neither; ok is false when the row has no such label.
func tabStyle(text string, cells []tabCell, label string) (dim, rev bool, ok bool) {
	i := strings.Index(text, label)
	if i < 0 {
		return false, false, false
	}
	at := len([]rune(text[:i]))
	return cells[at].dim, cells[at].rev, true
}

// TestTabOrderAndKeys: the tab row is the six tabs in their order under
// the title, apps in front at a start; each digit opens its tab, Tab and
// Shift-Tab step round the row; no other key changes the tab.
func TestTabOrderAndKeys(t *testing.T) {
	t.Parallel()
	h := start(t, 100, 30, nil)
	if row, _ := tabRowCells(h); row != "1 box  [2 apps]  3 alerts ✖2  4 backups  5 rules  6 me" {
		t.Errorf("the tab row is drawn %q", row)
	}
	if rows := screenRows(h); !strings.HasPrefix(rows[1].text, "1 box") {
		t.Errorf("the row under the title is %q", rows[1].text)
	}
	if tb := h.tab(); tb != model.ScreenApps {
		t.Fatalf("a run opens on tab %d, not apps", tb)
	}
	order := []model.Screen{model.ScreenBox, model.ScreenApps, model.ScreenAlerts, model.ScreenBackups, model.ScreenRules, model.ScreenMe}
	for i, s := range order {
		h.press(string(rune('1' + i)))
		if tb, v := h.tab(), h.top(); tb != s || v.Screen != s {
			t.Errorf("%d opened tab %d on %+v, want %d", i+1, tb, v, s)
		}
	}
	h.press("2")
	for _, want := range []model.Screen{model.ScreenAlerts, model.ScreenBackups, model.ScreenRules, model.ScreenMe, model.ScreenBox, model.ScreenApps} {
		h.press(tcell.KeyTab)
		if tb := h.tab(); tb != want {
			t.Errorf("Tab went to %d, want %d", tb, want)
		}
	}
	for _, want := range []model.Screen{model.ScreenBox, model.ScreenMe, model.ScreenRules} {
		h.press(tcell.KeyBacktab)
		if tb := h.tab(); tb != want {
			t.Errorf("Shift-Tab went to %d, want %d", tb, want)
		}
	}
	h.press("2")
	for _, k := range []any{tcell.KeyLeft, tcell.KeyRight, tcell.KeyUp, tcell.KeyDown, "!", "@", "#", "7", "0"} {
		h.press(k)
		if tb := h.tab(); tb != model.ScreenApps {
			t.Errorf("%v moved to tab %d", k, tb)
		}
	}
	h.on(func() { h.u.key(tcell.NewEventKey(tcell.KeyRight, 0, tcell.ModShift)) })
	if tb := h.tab(); tb != model.ScreenApps {
		t.Errorf("Shift-→ moved to tab %d", tb)
	}
}

// TestTabAsLeftAndWordAfresh: a digit opens a tab as it was left, its
// screens and its scroll, and help open over it; a : word opens its tab
// afresh, on the word's screen, and an app's word opens the apps tab
// whichever tab it is typed in, the tab it was typed in left as it was.
func TestTabAsLeftAndWordAfresh(t *testing.T) {
	t.Parallel()
	h := start(t, 60, 16, nil)
	offset := func() int {
		var off int
		h.on(func() { off, _ = h.u.page.GetScrollOffset() })
		return off
	}
	h.press(tcell.KeyEnter) // the first row's app
	opened := h.stack()
	if len(opened) != 2 || opened[1].Screen != model.ScreenApp {
		t.Fatalf("enter on the list: %+v", opened)
	}
	h.press("1", "2")
	if st := h.stack(); !slices.Equal(st, opened) {
		t.Errorf("1 then 2: the apps tab is %+v, want %+v as it was left", st, opened)
	}
	h.press("3", tcell.KeyDown, tcell.KeyDown, "?")
	h.press("2", "3")
	if v := h.top(); v.Screen != model.ScreenHelp {
		t.Errorf("help opened over the alerts tab is not there on a return: %+v", v)
	}
	h.press(tcell.KeyEscape)
	if v, off := h.top(), offset(); v.Screen != model.ScreenAlerts || off != 2 {
		t.Errorf("esc from help: %+v at offset %d, want the alerts at 2", v, off)
	}
	h.press(":", "status shop", tcell.KeyEnter)
	if tb, st := h.tab(), h.stack(); tb != model.ScreenApps || !slices.Equal(st, []model.View{{Screen: model.ScreenApps}, app("shop")}) {
		t.Errorf(":status shop on the alerts tab: tab %d, %+v", tb, st)
	}
	h.press("3")
	if v, off := h.top(), offset(); v.Screen != model.ScreenAlerts || off != 2 {
		t.Errorf("the alerts tab after :status shop: %+v at offset %d, want as it was left", v, off)
	}
	h.press("2", ":", "alerts", tcell.KeyEnter)
	if tb, off := h.tab(), offset(); tb != model.ScreenAlerts || off != 0 {
		t.Errorf(":alerts: tab %d at offset %d, want the alerts tab afresh", tb, off)
	}
	h.press(":", "deploys blog e9a0b3f2c118", tcell.KeyEnter)
	want := []model.View{{Screen: model.ScreenApps}, app("blog"), record("blog", "e9a0b3f2c118")}
	if tb, st := h.tab(), h.stack(); tb != model.ScreenApps || !slices.Equal(st, want) {
		t.Errorf(":deploys: tab %d, %+v", tb, st)
	}
	h.press("5", ":", "rules shop", tcell.KeyEnter)
	want = []model.View{{Screen: model.ScreenApps}, app("shop"), {Screen: model.ScreenAppRules, App: "shop"}}
	if tb, st := h.tab(), h.stack(); tb != model.ScreenApps || !slices.Equal(st, want) {
		t.Errorf(":rules shop: tab %d, %+v", tb, st)
	}
	h.press("4", ":", "apps", tcell.KeyEnter)
	if tb, st := h.tab(), h.stack(); tb != model.ScreenApps || !slices.Equal(st, []model.View{{Screen: model.ScreenApps}}) {
		t.Errorf(":apps: tab %d, %+v", tb, st)
	}
}

// TestEscInsideTheTab: esc goes back inside the tab in front only: on a
// tab's first screen it does nothing, and it never changes the tab.
func TestEscInsideTheTab(t *testing.T) {
	t.Parallel()
	h := start(t, 100, 30, nil)
	for i := range tabs {
		h.press(string(rune('1'+i)), tcell.KeyEscape, tcell.KeyEscape)
		if tb, st := h.tab(), h.stack(); tb != tabs[i].screen || !slices.Equal(st, []model.View{{Screen: tabs[i].screen}}) {
			t.Errorf("esc on tab %d's first screen: tab %d, %+v", i+1, tb, st)
		}
	}
	h.press("1", "g", tcell.KeyEscape)
	if tb, st := h.tab(), h.stack(); tb != model.ScreenBox || !slices.Equal(st, []model.View{{Screen: model.ScreenBox}}) {
		t.Errorf("g then esc on the box screen: tab %d, %+v", tb, st)
	}
	h.press(":", "deploys blog e9a0b3f2c118", tcell.KeyEnter, tcell.KeyEscape)
	if tb, v := h.tab(), h.top(); tb != model.ScreenApps || v != app("blog") {
		t.Errorf("esc on a record: tab %d, %+v", tb, v)
	}
	h.press(tcell.KeyEscape, tcell.KeyEscape, tcell.KeyEscape)
	if tb, v := h.tab(), h.top(); tb != model.ScreenApps || v.Screen != model.ScreenApps {
		t.Errorf("esc past the apps list: tab %d, %+v", tb, v)
	}
	// Nor do a first screen's footer and help offer esc, but to close an
	// overlay.
	for i, tb := range tabs {
		h.press(string(rune('1' + i)))
		if f := footer(h); strings.Contains(f, "esc") {
			t.Errorf("tab %d's first screen: the footer is %q", i+1, f)
		}
		for _, l := range strings.Split(keyHelp(tb.screen), "\n") {
			if strings.HasPrefix(l, " esc ") && !strings.HasSuffix(l, "close the overlay (with c or y open)") {
				t.Errorf("tab %d's first screen: help lists %q", i+1, l)
			}
		}
	}
}

// TestDimTabs: for a person who is not a viewer of the box, the tabs
// but apps and me are dim and the alerts tab has no count; a digit for
// one opens nothing, asks nothing, and says why on the : line's row,
// whole at 60 columns, as its : word does (:metrics alone the box tab's);
// Tab and Shift-Tab skip them.
func TestDimTabs(t *testing.T) {
	t.Parallel()
	h := start(t, 60, 16, appsOnly)
	text, cells := tabRowCells(h)
	if text != "1 box [2 apps] 3 alerts 4 backups 5 rules 6 me" {
		t.Errorf("the tab row is drawn %q", text)
	}
	for _, c := range []struct {
		label string
		dim   bool
	}{{"1 box", true}, {"[2 apps]", false}, {"3 alerts", true}, {"4 backups", true}, {"5 rules", true}, {"6 me", false}} {
		if dim, _, ok := tabStyle(text, cells, c.label); !ok || dim != c.dim {
			t.Errorf("%s: dim %v, want %v", c.label, dim, c.dim)
		}
	}
	for _, d := range []string{"1", "3", "4", "5"} {
		before := len(h.fake.Calls)
		h.press(d)
		if tb, v := h.tab(), h.top(); tb != model.ScreenApps || v.Screen != model.ScreenApps {
			t.Errorf("%s opened tab %d, %+v", d, tb, v)
		}
		if n := len(h.fake.Calls) - before; n != 0 {
			t.Errorf("%s made %d reads", d, n)
		}
		i := int(d[0] - '1')
		says := d + " " + tabs[i].word + " is for a viewer of the box; 6 me lists your roles"
		if got := frameRows(h).crumb.text; got != says {
			t.Errorf("%s: the : line's row says %q, want %q", d, got, says)
		}
		before = len(h.fake.Calls)
		h.press(":", tabs[i].word, tcell.KeyEnter)
		h.pump()
		if tb, got := h.tab(), frameRows(h).crumb.text; tb != model.ScreenApps || got != says {
			t.Errorf(":%s: tab %d, the : line's row says %q, want %q", tabs[i].word, tb, got, says)
		}
		for _, c := range h.fake.Calls[before:] {
			if c.Job.Kind != model.KStatus && c.Job.Kind != model.KAlerts {
				t.Errorf(":%s read %+v", tabs[i].word, c.Job)
			}
		}
	}
	before := len(h.fake.Calls)
	h.press(":", "metrics", tcell.KeyEnter)
	h.pump()
	if tb, got := h.tab(), frameRows(h).crumb.text; tb != model.ScreenApps || got != "1 box is for a viewer of the box; 6 me lists your roles" {
		t.Errorf(":metrics: tab %d, the : line's row says %q", tb, got)
	}
	for _, c := range h.fake.Calls[before:] {
		if c.Job.Kind == model.KBoxSeries {
			t.Errorf(":metrics read %+v", c.Job)
		}
	}
	h.press(tcell.KeyTab)
	if tb := h.tab(); tb != model.ScreenMe {
		t.Errorf("Tab from apps went to %d, want me", tb)
	}
	h.press(tcell.KeyTab)
	if tb := h.tab(); tb != model.ScreenApps {
		t.Errorf("Tab from me went to %d, want apps", tb)
	}
	h.press(tcell.KeyBacktab)
	if tb := h.tab(); tb != model.ScreenMe {
		t.Errorf("Shift-Tab from apps went to %d, want me", tb)
	}
}

// TestAlertsTabCount: the alerts tab carries the count the title bar
// shows, from the reads already made: drawing it reads nothing.
func TestAlertsTabCount(t *testing.T) {
	t.Parallel()
	h := start(t, 80, 24, nil)
	text, _ := tabRowCells(h)
	title := screenRows(h)[0].text
	if !strings.Contains(text, "3 alerts ✖2") || !strings.HasPrefix(title, "✖ 2 · ") {
		t.Errorf("the tab row is %q under the title %q", text, title)
	}
	before := len(h.fake.Calls)
	for _, k := range []string{"3", "2", "6", "2"} {
		h.press(k)
		h.sync()
	}
	for _, c := range h.fake.Calls[before:] {
		t.Errorf("drawing the tabs read %+v", c.Job)
	}
}

// TestCrumbAtTheFirstScreen: on a tab's first screen the crumb's left
// side is empty, its right side the screen's summary or age; deeper in a
// tab it is the path.
func TestCrumbAtTheFirstScreen(t *testing.T) {
	t.Parallel()
	h := start(t, 80, 24, nil)
	for i := range tabs {
		h.press(string(rune('1' + i)))
		crumb := frameRows(h).crumb.text
		if !strings.HasPrefix(crumb, " ") || strings.HasPrefix(strings.TrimSpace(crumb), tabs[i].word) {
			t.Errorf("tab %d's first screen: the crumb is %q", i+1, crumb)
		}
	}
	for _, c := range []struct {
		keys []any
		path string
	}{
		{[]any{"2", ":", "status blog", tcell.KeyEnter}, "apps › blog "},
		{[]any{"r"}, "apps › blog › rules "},
		{[]any{"1", "g"}, "box › metrics 1h "},
		{[]any{"?"}, "help "},
	} {
		h.press(c.keys...)
		if crumb := frameRows(h).crumb.text; !strings.HasPrefix(crumb, c.path) {
			t.Errorf("after %q the crumb is %q, want %q first", c.keys, crumb, c.path)
		}
	}
}

// TestStopScreenTabs: on a stop screen the tab row is drawn dim, the tab
// in front still in [ ], and no digit or Tab opens anything, from it or
// from help over it; the stop takes away what the : line said.
func TestStopScreenTabs(t *testing.T) {
	t.Parallel()
	h := start(t, 60, 16, nil)
	h.press("3", ":", "frobnicate", tcell.KeyEnter)
	h.fake.Set("whoami", &model.Failure{Kind: model.FailSignedOut, Message: "no"})
	h.now = h.now.Add(model.MeAlways)
	h.pump()
	if h.top().Screen != model.ScreenRefused {
		t.Fatalf("not stopped: %+v", h.top())
	}
	var notice string
	h.on(func() { notice = h.u.notice.Text() })
	if notice != "" {
		t.Errorf("the stop kept the notice %q", notice)
	}
	text, cells := tabRowCells(h)
	if !strings.Contains(text, "[3 alerts]") {
		t.Errorf("the tab row on the stop is %q", text)
	}
	for i, c := range cells {
		if c.s != " " && c.s != "" && (!c.dim || c.rev) {
			t.Errorf("the tab row on the stop: cell %d %q is dim %v, reversed %v", i, c.s, c.dim, c.rev)
		}
	}
	h.press("?")
	if _, cells := tabRowCells(h); slices.ContainsFunc(cells, func(c tabCell) bool { return c.s != " " && c.s != "" && !c.dim }) {
		t.Errorf("the tab row on help over the stop is not dim")
	}
	h.press(tcell.KeyEscape)
	below := h.stack()
	for _, keys := range [][]any{{"1", "2", tcell.KeyTab, tcell.KeyBacktab}, {"?", "1", "2", tcell.KeyTab, tcell.KeyBacktab, tcell.KeyEscape}} {
		h.press(keys...)
		if tb, st := h.tab(), h.stack(); tb != model.ScreenAlerts || !slices.Equal(st, below) {
			t.Errorf("after %q on the stop: tab %d, %+v", keys, tb, st)
		}
	}
}

// TestTabRowWidths: the tabs one space apart below 80 columns and two
// from 80.
func TestTabRowWidths(t *testing.T) {
	t.Parallel()
	mark := ownLine("✖2")
	open := func(int) bool { return false }
	for _, c := range []struct {
		w     int
		front int
		want  string
	}{
		{60, 1, "1 box [2 apps] 3 alerts ✖2 4 backups 5 rules 6 me"},
		{79, 3, "1 box 2 apps 3 alerts ✖2 [4 backups] 5 rules 6 me"},
		{80, 1, "1 box  [2 apps]  3 alerts ✖2  4 backups  5 rules  6 me"},
		{100, 5, "1 box  2 apps  3 alerts ✖2  4 backups  5 rules  [6 me]"},
	} {
		if got := tabLine(false, c.front, open, false, mark, c.w).Text(); got != c.want {
			t.Errorf("%d columns: %q, want %q", c.w, got, c.want)
		}
	}
	for _, w := range []int{60, 70} {
		h := start(t, w, 16, nil)
		if row, _ := tabRowCells(h); row != "1 box [2 apps] 3 alerts ✖2 4 backups 5 rules 6 me" {
			t.Errorf("%d columns: the tab row is drawn %q", w, row)
		}
	}
}

// TestTabRowWholeAt60: with the widest count the box can send (all it
// holds past BoxAlertsMax, old), every tab's word is whole at 60
// columns, the smallest window, whichever tab is in front.
func TestTabRowWholeAt60(t *testing.T) {
	t.Parallel()
	mark := ownLine("✖" + strconv.Itoa(wire.BoxAlertsMax) + "+?")
	open := func(int) bool { return false }
	for front := range tabs {
		l := tabLine(false, front, open, false, mark, 60)
		got := l.Text()
		if w := l.Width(door.Width); w > 60 || strings.Contains(got, "…") {
			t.Errorf("tab %d in front: %q, %d cells", front+1, got, w)
		}
		for i, tb := range tabs {
			if !strings.Contains(got, strconv.Itoa(i+1)+" "+tb.word) {
				t.Errorf("tab %d in front: %q has no %d %s", front+1, got, i+1, tb.word)
			}
		}
	}
}

// TestAnotherKeyEmptiesEveryTab: after an answer about another key, and
// r with the right one, every tab is on its first screen at the top, as
// at a start, whichever tab was in front and however each was scrolled.
func TestAnotherKeyEmptiesEveryTab(t *testing.T) {
	t.Parallel()
	h := start(t, 60, 16, nil)
	h.press("3", tcell.KeyDown, tcell.KeyDown, "2", tcell.KeyEnter, "6", tcell.KeyDown, tcell.KeyDown, tcell.KeyDown)
	offset := func() int {
		var off int
		h.on(func() { off, _ = h.u.page.GetScrollOffset() })
		return off
	}
	if off := offset(); off != 3 {
		t.Fatalf("me is not scrolled: offset %d", off)
	}
	h.fake.Body("whoami.json", otherKey)
	h.now = h.now.Add(model.MeAlways)
	h.pump()
	if tb, st := h.tab(), h.stack(); tb != model.ScreenApps || !slices.Equal(st, []model.View{{Screen: model.ScreenRefused}}) {
		t.Fatalf("after an answer about another key: tab %d, %+v", tb, st)
	}
	delete(h.fake.Bodies, "whoami.json")
	h.press("r")
	for _, c := range []struct {
		key string
		tab model.Screen
	}{{"6", model.ScreenMe}, {"3", model.ScreenAlerts}, {"2", model.ScreenApps}} {
		h.press(c.key)
		if st := h.stack(); !slices.Equal(st, []model.View{{Screen: c.tab}}) {
			t.Errorf("%s after r: %+v", c.key, st)
		}
		if off := offset(); c.tab != model.ScreenApps && off != 0 {
			t.Errorf("%s after r opens at offset %d", c.key, off)
		}
	}
}

// appRoleOnly is whoami's answer about the fixtures' key once its role
// on the box is taken away: a viewer of blog alone.
const appRoleOnly = `{"name":"alice@example.com","key":"SHA256:SAMPLE0000000000000000000000000000000000000","roles":[{"role":"viewer","scope":"app:blog"}],"box":"deploy.example.com","version":"v0.7.0","protocol":1,"token_expires_at":"@9m"}`

// TestLosingTheBoxRole: an answer of whoami that no longer lists a role
// on the box, with a tab of the box's in front, brings the apps tab to
// the front, says why on the : line's row, and asks nothing more of the
// box, a : line being typed closed, or c or y open; the role back, the
// tab is as it was left, help over its screen and that screen scrolled.
func TestLosingTheBoxRole(t *testing.T) {
	t.Parallel()
	h := start(t, 60, 16, nil)
	h.press("5")
	h.pump()
	h.press(tcell.KeyDown)
	var off int
	h.on(func() { off, _ = h.u.page.GetScrollOffset() })
	if off != 1 {
		t.Fatalf("the rules are not scrolled: offset %d", off)
	}
	h.press("?", ":", "rules bl")
	h.fake.Body("whoami.json", appRoleOnly)
	h.now = h.now.Add(model.MeAlways)
	h.pump()
	if tb, v := h.tab(), h.top(); tb != model.ScreenApps || v.Screen != model.ScreenApps {
		t.Fatalf("after the role went: tab %d on %+v", tb, v)
	}
	if got, want := frameRows(h).crumb.text, "5 rules is for a viewer of the box; 6 me lists your roles"; got != want || h.row2() != "crumb" {
		t.Errorf("the : line's row is the %s, saying %q, want %q", h.row2(), got, want)
	}
	before := len(h.fake.Calls)
	h.now = h.now.Add(2 * time.Minute)
	h.pump()
	for _, c := range h.fake.Calls[before:] {
		if c.Job.Kind == model.KBoxRules {
			t.Errorf("the box's rules were asked for after the role went")
		}
	}
	h.press("5")
	if tb := h.tab(); tb != model.ScreenApps {
		t.Errorf("5 opened tab %d without the role", tb)
	}
	delete(h.fake.Bodies, "whoami.json")
	h.now = h.now.Add(model.MeAlways)
	h.pump()
	h.press("5")
	if tb, st := h.tab(), h.stack(); tb != model.ScreenRules || !slices.Equal(st, []model.View{{Screen: model.ScreenRules}, {Screen: model.ScreenHelp}}) {
		t.Errorf("5 with the role back: tab %d, %+v", tb, st)
	}
	h.press(tcell.KeyEscape)
	h.on(func() { off, _ = h.u.page.GetScrollOffset() })
	if off != 1 {
		t.Errorf("the rules under help, the role back: offset %d", off)
	}
	h.press("y")
	h.fake.Body("whoami.json", appRoleOnly)
	h.now = h.now.Add(model.MeAlways)
	h.pump()
	var overlay int
	h.on(func() { overlay = h.u.overlay })
	if tb := h.tab(); tb != model.ScreenApps || overlay != 0 {
		t.Errorf("the role gone with y open: tab %d, overlay %d", tb, overlay)
	}
}

// TestTabKeysCloseTheOverlay: a digit or Tab with c or y open closes it
// and opens the tab.
func TestTabKeysCloseTheOverlay(t *testing.T) {
	t.Parallel()
	h := start(t, 80, 24, nil)
	for _, k := range []any{"3", tcell.KeyTab} {
		h.press("y")
		var overlay int
		h.on(func() { overlay = h.u.overlay })
		if overlay == 0 {
			t.Fatalf("y opened no overlay")
		}
		from := h.tab()
		h.press(k)
		h.on(func() { overlay = h.u.overlay })
		if tb := h.tab(); tb == from || overlay != 0 {
			t.Errorf("%v with y open: tab %d, overlay %d", k, tb, overlay)
		}
	}
}

// TestNotKnownYet: while whoami's first read has failed (a 5xx), a
// digit or a : word for a tab of the box's opens nothing, reads nothing
// of the box, and says that it is not known, since whoami failed.
func TestNotKnownYet(t *testing.T) {
	t.Parallel()
	h := start(t, 60, 16, func(f *demo.Fake) { f.Set("whoami", fiveHundred()) })
	if h.s.Me != nil || h.top().Screen != model.ScreenApps {
		t.Fatalf("the fixtures: whoami %v, on %+v", h.s.Me, h.top())
	}
	boxWide := []model.Kind{model.KBox, model.KBackups, model.KBoxAlerts, model.KBoxRules, model.KBoxSeries}
	for _, keys := range [][]any{
		{"1"}, {":", "box", tcell.KeyEnter}, {":", "metrics", tcell.KeyEnter}, {"3"}, {":", "alerts", tcell.KeyEnter},
		{"4"}, {":", "backups", tcell.KeyEnter}, {"5"}, {":", "rules", tcell.KeyEnter},
	} {
		before := len(h.fake.Calls)
		h.press(keys...)
		h.pump()
		if tb := h.tab(); tb != model.ScreenApps {
			t.Errorf("%q opened tab %d", keys, tb)
		}
		if got, want := frameRows(h).crumb.text, "not known whether you view the box: whoami failed"; got != want {
			t.Errorf("%q: the : line's row says %q, want %q", keys, got, want)
		}
		for _, c := range h.fake.Calls[before:] {
			if slices.Contains(boxWide, c.Job.Kind) {
				t.Errorf("%q read %+v", keys, c.Job)
			}
		}
	}
}

// TestHelpOfTheTabInFront: help lists the keys of the screen under it in
// the tab in front, not those of another tab's.
func TestHelpOfTheTabInFront(t *testing.T) {
	t.Parallel()
	h := start(t, 100, 30, nil)
	h.press(tcell.KeyEnter, "1", "?")
	s := h.screen()
	if !strings.Contains(s, "every app's memory and cpu") || strings.Contains(s, "its own lines, as the box's journal") || strings.Contains(s, "filter by name") {
		t.Errorf("help over the box screen, an app open in the apps tab:\n%s", s)
	}
}

// TestNewOnATabsScreen: New on a tab's first screen opens that tab; on
// any other view, the apps tab with the view over its list.
func TestNewOnATabsScreen(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		v     model.View
		tab   model.Screen
		stack []model.View
	}{
		{model.View{Screen: model.ScreenBackups}, model.ScreenBackups, []model.View{{Screen: model.ScreenBackups}}},
		{record("blog", "e9a0b3f2c118"), model.ScreenApps, []model.View{{Screen: model.ScreenApps}, record("blog", "e9a0b3f2c118")}},
	} {
		h := startFrom(t, &sizedSim{tcell.NewSimulationScreen("UTF-8"), 80, 24}, nil, &c.v)
		if tb, st := h.tab(), h.stack(); tb != c.tab || !slices.Equal(st, c.stack) {
			t.Errorf("New on %+v: tab %d, %+v", c.v, tb, st)
		}
	}
}

// TestRoleBackTakesTheSentence: the sentence saying why the apps tab came
// to the front goes when the role it speaks of is back, with no key
// pressed: the : line's row is the screen's own again.
func TestRoleBackTakesTheSentence(t *testing.T) {
	t.Parallel()
	h := start(t, 80, 24, nil)
	h.press("3")
	h.fake.Body("whoami.json", appRoleOnly)
	h.now = h.now.Add(model.MeAlways)
	h.pump()
	says := "3 alerts is for a viewer of the box; 6 me lists your roles"
	if got := frameRows(h).crumb.text; got != says {
		t.Fatalf("the role gone, the : line's row says %q, want %q", got, says)
	}
	delete(h.fake.Bodies, "whoami.json")
	h.now = h.now.Add(model.MeAlways)
	h.pump()
	if got := frameRows(h).crumb.text; strings.Contains(got, "viewer") || !strings.Contains(got, "12 apps · ") {
		t.Errorf("the role back, the : line's row says %q", got)
	}
}

// TestAnswerClearsTheNotice: an answer that changes which tabs the person
// may view clears the : line's row, whatever it says: whoami's first
// answer after a digit or a word said it was not known yet, with the
// role or without it.
func TestAnswerClearsTheNotice(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		body string
	}{{"a viewer of the box", ""}, {"a viewer of an app", appRoleOnly}} {
		for _, keys := range [][]any{{"1"}, {":", "box", tcell.KeyEnter}} {
			h := start(t, 60, 16, func(f *demo.Fake) { f.Set("whoami", fiveHundred()) })
			h.press(keys...)
			if got := frameRows(h).crumb.text; got != "not known whether you view the box: whoami failed" {
				t.Fatalf("%s, %q: the : line's row says %q", c.name, keys, got)
			}
			h.fake.Set("whoami", nil)
			if c.body != "" {
				h.fake.Body("whoami.json", c.body)
			}
			h.now = h.now.Add(model.MeAlways)
			h.pump()
			if h.s.Me == nil {
				t.Fatalf("%s: whoami did not answer", c.name)
			}
			if got := frameRows(h).crumb.text; strings.Contains(got, "whoami") || !strings.Contains(got, " apps · ") {
				t.Errorf("%s, %q, whoami answered: the : line's row says %q", c.name, keys, got)
			}
		}
	}
}

// TestAnswerKeepsTheNotice: the rule's other half. What the : line said
// of what was typed stays through an answer that leaves the tabs the
// person may view as they were, and goes with one that changes them.
func TestAnswerKeepsTheNotice(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		typed string
		says  string
	}{{"frobnicate", "frobnicate"}, {"metrics blog 9h", "is not a window"}} {
		h := start(t, 80, 24, nil)
		h.press(":", c.typed, tcell.KeyEnter)
		said := frameRows(h).crumb.text
		if !strings.Contains(said, c.says) {
			t.Fatalf(":%s says %q", c.typed, said)
		}
		h.now = h.now.Add(model.MeAlways)
		h.pump()
		if got := frameRows(h).crumb.text; got != said {
			t.Errorf(":%s, an answer that changes nothing: the row says %q, want %q", c.typed, got, said)
		}
		h.fake.Body("whoami.json", appRoleOnly)
		h.now = h.now.Add(model.MeAlways)
		h.pump()
		if got := frameRows(h).crumb.text; strings.Contains(got, c.says) {
			t.Errorf(":%s, an answer that takes the role: the row still says %q", c.typed, got)
		}
	}
}

// TestDimDigitAwayFromApps: a digit for a dim tab, pressed away from the
// apps tab with y open, before whoami has answered and for someone who
// is not a viewer of the box, opens nothing: the me tab stays in front,
// the overlay stays open, and the : line's row says why.
func TestDimDigitAwayFromApps(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		setup func(*demo.Fake)
		says  string
	}{
		{"not known yet", func(f *demo.Fake) { f.Set("whoami", fiveHundred()) }, "not known whether you view the box: whoami failed"},
		{"a viewer of an app", appsOnly, "1 box is for a viewer of the box; 6 me lists your roles"},
	} {
		h := start(t, 80, 24, c.setup)
		h.press("6", "y", "1")
		var overlay int
		var notice string
		h.on(func() { overlay, notice = h.u.overlay, h.u.notice.Text() })
		if tb := h.tab(); tb != model.ScreenMe || overlay == 0 || notice != c.says {
			t.Errorf("%s: 1 on me with y open: tab %d, overlay %d, notice %q", c.name, tb, overlay, notice)
		}
	}
}

// marksFire is each state of the alerts with whether some fire.
//
//exhaustive:enforce
var marksFire = map[model.Alerts]bool{
	model.AlertsNothingToWatch: false, model.AlertsAsking: false, model.AlertsNotKnown: false,
	model.AlertsNoMonitor: false, model.AlertsQuietMoreOld: false, model.AlertsQuietMore: false,
	model.AlertsQuiet: false, model.AlertsQuietOld: false, model.AlertsFiringOld: true, model.AlertsFiring: true,
}

// TestTabRowWalk: the tab row for each access × state of the alerts
// (with a small count and the widest the box can send) × the stop
// screen up or not × each tab in front × every width from 60 to 120:
// it fits, every tab's word is whole, the one in front is in [ ], a tab
// is dim when it does not open or the stop screen is up, and the
// alerts tab carries the title's mark in its tiny form unless dim.
func TestTabRowWalk(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 11, 15, 14, 12, 40, 0, time.UTC)
	for _, a := range []model.Access{model.AccessUnknown, model.AccessBox, model.AccessApps, model.AccessNone} {
		for st, fires := range marksFire {
			for _, f := range []model.Firing{
				{Why: model.Known, N: 2, Worst: model.MarkBroken, At: at.Add(-time.Minute)},
				{Why: model.Known, N: wire.BoxAlertsMax, More: true, New: 3, Worst: model.MarkBroken, At: at.Add(-99 * time.Hour)},
			} {
				if !fires {
					f.N, f.New = 0, 0
				}
				for _, up := range []bool{false, true} {
					b := model.BoxStatus{Access: a, Alerts: st, Firing: f, StopUp: up, Now: at}
					tiny := b.Mark().Tiny
					shut := func(i int) bool { return !opens(a, tabs[i].screen) }
					for front := range tabs {
						for w := 60; w <= 120; w++ {
							checkTabRow(t, tabLine(false, front, shut, up, tiny, w), front, shut, up, tiny, w)
						}
					}
				}
			}
		}
	}
}

func checkTabRow(t *testing.T, l model.Line, front int, shut func(int) bool, up bool, tiny model.Line, w int) {
	t.Helper()
	text := l.Text()
	// The mark of alerts being asked is "…" too.
	if cw := l.Width(door.Width); cw > w || strings.Count(text, "…") > strings.Count(tiny.Text(), "…") {
		t.Fatalf("at %d: %q is %d cells or cut", w, text, cw)
	}
	for i, tb := range tabs {
		word := strconv.Itoa(i+1) + " " + tb.word
		if i == front {
			word = "[" + word + "]"
		}
		k := slices.IndexFunc(l, func(s model.Seg) bool { return s.T.String() == word })
		if k < 0 {
			t.Fatalf("at %d: %q has no %s", w, text, word)
		}
		dim := up || shut(i)
		switch c := l[k].C; {
		case dim && c != model.Dim, !dim && i == front && c != model.Chosen, !dim && i != front && c != model.Plain:
			t.Fatalf("at %d, front %d, stop screen up %v: %s drawn %v in %q", w, front, up, word, c, text)
		}
		if tabs[i].screen != model.ScreenAlerts {
			continue
		}
		// After the word: a space and the mark, or the gap and the next tab.
		rest := l[k+1:]
		bare := len(rest) > 1 && strings.HasPrefix(strings.TrimPrefix(rest[1].T.String(), "["), strconv.Itoa(i+2)+" ")
		marked := len(rest) > len(tiny) && len(tiny) > 0 && rest[0].T.String() == " " && slices.Equal(rest[1:1+len(tiny)], tiny)
		if want := !dim && len(tiny) > 0; want && !marked || !want && !bare {
			t.Fatalf("at %d: %q, the alerts tab's mark %q, want it (%v)", w, text, tiny.Text(), want)
		}
	}
}

// TestNoticeWalk: for each access and each who that stands beside it,
// a tab of the box's opens or the notice says why it does not, naming
// the tab, or whoami; and every notice is whole at 60 columns, the
// smallest window, so at every width.
func TestNoticeWalk(t *testing.T) {
	t.Parallel()
	//exhaustive:enforce
	whos := map[model.Access][]model.Who{
		model.AccessUnknown: {model.WhoAsking, model.WhoFailedFirst, model.WhoOther, model.WhoNone},
		model.AccessBox:     {model.WhoHeld, model.WhoHeldFailing},
		model.AccessApps:    {model.WhoHeld, model.WhoHeldFailing},
		model.AccessNone:    {model.WhoHeld, model.WhoHeldFailing},
	}
	me := tabName(model.ScreenMe)
	for a, ws := range whos {
		for _, who := range ws {
			for _, tb := range tabs {
				name := tabName(tb.screen)
				n := model.Notice(a, who, name, me)
				switch {
				case opens(a, tb.screen):
					if tb.screen != model.ScreenApps && tb.screen != model.ScreenMe && len(n) > 0 {
						t.Errorf("access %d: %s opens, and the notice says %q", a, name, n.Text())
					}
				case len(n) == 0:
					t.Errorf("access %d, who %d: %s does not open, and no notice says why", a, who, name)
				case n.Width(door.Width) > 60:
					t.Errorf("access %d, who %d: the notice %q is past 60 cells", a, who, n.Text())
				case !strings.Contains(n.Text(), name) && !strings.Contains(n.Text(), "whoami"):
					t.Errorf("access %d, who %d: the notice %q names neither %s nor whoami", a, who, n.Text(), name)
				}
			}
		}
	}
}
