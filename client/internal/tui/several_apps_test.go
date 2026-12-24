package tui

import (
	"flag"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/smallhoursorg/motel/client/internal/tui/demo"
	"github.com/smallhoursorg/motel/client/internal/tui/door"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
	"github.com/smallhoursorg/motel/liveswap/wire"
)

// appRow is a row of the list of every box's apps as drawn: its BOX cell up
// to the first dot, its NAME cell, and the whole line. On the list of their
// alerts app is its ALERT cell.
type appRow struct{ box, app, line string }

// appRows is that list as the person sees it, from the top row in view
// down, and the place in it of the row drawn reversed, -1 for none; no row
// where another screen is in front.
func (h *several) appRows() (rows []appRow, on int) {
	return h.rowsBy(model.ScreenAllApps, "NAME")
}

// rowsBy is the list s as appRows gives it, app the cell under head.
func (h *several) rowsBy(s model.Screen, head string) (rows []appRow, on int) {
	h.t.Helper()
	on = -1
	none := false
	h.loop(func() {
		if h.u.top().Screen != s || h.u.overlay != 0 {
			return
		}
		cells, w, height := h.scr.(*beeps).GetContents()
		word := func(x, y int) (s string) {
			for ; x < w && string(cells[y*w+x].Runes) != " "; x++ {
				s += string(cells[y*w+x].Runes)
			}
			return s
		}
		name, lines := 0, strings.Split(dump(h.scr.(*beeps)), "\n")
		for y := 4; y < height-1; y++ {
			if name == 0 {
				if word(3, y) == "BOX" {
					for name = 6; name < w && word(name, y) != head; name++ {
					}
					if none = name == w; none {
						return
					}
				}
				continue
			}
			if word(3, y) == "" {
				return
			}
			if _, _, attr := cells[y*w+3].Style.Decompose(); attr&tcell.AttrReverse != 0 {
				on = len(rows)
			}
			host, _, _ := strings.Cut(word(3, y), ".")
			rows = append(rows, appRow{host, word(name, y), lines[y]})
		}
	})
	// Not in the loop, which a failed test would end.
	if none {
		h.t.Fatalf("no heading %s on the list:\n%s", head, h.screen())
	}
	return rows, on
}

// pickedApp is the row the cursor is drawn on, none of its fields set
// where there is no cursor.
func (h *several) pickedApp() appRow { return pickedOf(h.appRows()) }

func pickedOf(rows []appRow, on int) appRow {
	if on < 0 {
		return appRow{}
	}
	return rows[on]
}

// shortName is b's host up to its first dot, as appRow has it.
func shortName(b *box) string {
	s, _, _ := strings.Cut(b.S.Host, ".")
	return s
}

// reversed is the row of the page drawn reversed, "" for none.
func (h *several) reversed() (out string) {
	h.loop(func() {
		cells, w, height := h.scr.(*beeps).GetContents()
		for y := 4; y < height-1; y++ {
			if _, _, attr := cells[y*w+3].Style.Decompose(); attr&tcell.AttrReverse != 0 {
				out = strings.Split(dump(h.scr.(*beeps)), "\n")[y]
				return
			}
		}
	})
	return out
}

// toApp puts the cursor of the list of every box's apps, brought to the
// front afresh, on box's app.
func (h *several) toApp(box, app string) {
	h.t.Helper()
	h.typeIn(":all")
	h.press("2")
	for range 40 {
		h.tap(tcell.KeyDown)
		if r := h.pickedApp(); r.box == box && r.app == app {
			return
		}
	}
	h.t.Fatalf("no row for %s on %s:\n%s", app, box, h.screen())
}

// sampleApps are the apps of the six sample boxes, in the row of boxes'
// order.
var sampleApps = []appRow{
	{box: "dev", app: "ledger"}, {box: "dev", app: "notes"}, {box: "dev", app: "queue"},
	{box: "prod", app: "api"}, {box: "prod", app: "billing"}, {box: "prod", app: "blog"}, {box: "prod", app: "cron-runner"}, {box: "prod", app: "docs"}, {box: "prod", app: "hostile"},
	{box: "prod", app: "images"}, {box: "prod", app: "mailer"}, {box: "prod", app: "search"}, {box: "prod", app: "shop"}, {box: "prod", app: "status-page"}, {box: "prod", app: "wiki"},
	{box: "shop", app: "shop"}, {box: "legacy", app: "blog"}, {box: "legacy", app: "docs"},
}

// TestAppsEnter: enter on each of the sample's apps, on boxes not gone to
// and on boxes left with a record of another app open and the cursor on
// the last app, with each kind of filter a box may have: the box is selected on its
// apps tab with the app open, nothing is said, and no record is asked for. esc goes back to the row, with the box as it was left. Enter again,
// and the way back forgotten by another tab: esc goes to the box's own list with the cursor on the app, and
// esc again does nothing. A filter that has the app is then kept, one that has
// not and any that keeps marked rows alone is cleared.
func TestAppsEnter(t *testing.T) {
	t.Parallel()
	for _, left := range []bool{false, true} {
		h := startAll(t, 100, 40, 6, nil)
		h.press()
		h.press("2")
		rows, on := h.appRows()
		var drawn []string
		for _, r := range rows {
			drawn = append(drawn, r.box+" "+r.app)
		}
		var want []string
		for _, r := range sampleApps {
			want = append(want, r.box+" "+r.app)
		}
		if slices.Sort(drawn); on != -1 || !slices.Equal(drawn, slices.Sorted(slices.Values(want))) {
			t.Fatalf("the list is %q with the cursor on %d, want the 18 apps and none", drawn, on)
		}
		for n, r := range sampleApps {
			type filter struct {
				typed string
				kept  bool
			}
			filters := []filter{{"", true}, {"zzz", false}, {r.app[1:3], true}, {" " + r.app + " ", true}, {"!", false}, {"!ok", false}, {"!" + r.app, false}}
			// Two of the seven for each app: each has its turn on several.
			filters = []filter{filters[n%7], filters[(n+3)%7]}
			i := slices.IndexFunc(h.u.boxes, func(b *box) bool { return shortName(b) == r.box })
			for k, f := range filters {
				what := fmt.Sprintf("%s on %s, left %v, the filter %q", r.app, r.box, left, f.typed)
				if left {
					h.typeIn(":box " + h.box(i).S.Host)
					h.press("2", tcell.KeyEscape, tcell.KeyEscape, tcell.KeyEnd)
					other := map[string]string{"dev": "queue", "prod": "wiki", "shop": "shop", "legacy": "docs"}[r.box]
					h.open(app(other))
					h.open(record(other, "v1"))
				}
				h.loop(func() { h.box(i).filter = f.typed })
				h.toApp(r.box, r.app)
				from := len(h.fakes[i].Calls)
				if own := h.ownPlaces(i); k == n%2 {
					h.press(tcell.KeyEnter)
					if l := strings.Split(h.screen(), "\n")[39]; l != "enter record  g metrics  y json  c cmd  esc to all  ? more" {
						t.Errorf("%s: the footer after enter is %q", what, l)
					}
					h.press(tcell.KeyEscape)
					if p := h.pickedApp(); h.at() != onAll || p.box != r.box || p.app != r.app || h.ownPlaces(i) != own {
						t.Fatalf("%s: esc to stop %d with the cursor on %+v, the box\n%s\nwas\n%s", what, h.at(), p, h.ownPlaces(i), own)
					}
				}
				h.press(tcell.KeyEnter)
				var says string
				h.loop(func() { says = h.u.notice.Text() })
				if h.at() != i || h.tab() != model.ScreenApps || !slices.Equal(h.stack(), []model.View{{Screen: model.ScreenApps}, app(r.app)}) || says != "" {
					t.Fatalf("%s: enter to stop %d, tab %v, %v, saying %q", what, h.at(), h.tab(), h.stack(), says)
				}
				for _, j := range readsOf(h.fakes[i], from) {
					if j.Kind == model.KDeploy {
						t.Errorf("%s: enter had %+v asked for", what, j)
					}
				}
				h.press("6", "2")
				if l := strings.Split(h.screen(), "\n")[39]; !strings.Contains(l, "esc back") {
					t.Errorf("%s: the app's footer is %q", what, l)
				}
				h.press(tcell.KeyEscape)
				var has string
				h.loop(func() { has = h.u.front().filter })
				if keep := map[bool]string{true: f.typed}[f.kept]; has != keep {
					t.Errorf("%s: the filter is %q, want %q", what, has, keep)
				}
				if l := strings.Fields(strings.Trim(h.reversed(), " ✖▲⟳?·")); h.at() != i || h.top().Screen != model.ScreenApps || len(l) == 0 || l[0] != r.app {
					t.Errorf("%s: esc to %v on stop %d with the cursor on %q", what, h.top(), h.at(), l)
				}
				was := h.runState()
				if h.press(tcell.KeyEscape); h.at() != i || h.runState() != was {
					t.Errorf("%s: a further esc changed the run", what)
				}
			}
		}
	}
}

// TestAppsEnterKeeps: enter opens an app left with the cursor on its last
// deploy with the cursor there; a stopped box shows its stop screen, and
// once it answers the app, and esc puts back what it had open, with its
// filter; and in a window too small nothing moves.
func TestAppsEnterKeeps(t *testing.T) {
	t.Parallel()
	h := startAll(t, 80, 24, 6, nil)
	h.press()
	h.typeIn(":box prod")
	h.press("2")
	h.open(app("blog"))
	h.press(tcell.KeyEnd)
	last := h.kept().deployAt
	if last < 2 {
		t.Fatalf("End is on deploy %d", last)
	}
	h.toApp("prod", "blog")
	if h.press(tcell.KeyEnter); h.top() != app("blog") || h.kept().deployAt != last {
		t.Errorf("enter opened %v with the cursor on deploy %d, want %d", h.top(), h.kept().deployAt, last)
	}

	h.press("6", "2", tcell.KeyEscape, "/", "!", tcell.KeyEnter)
	h.open(app("mailer"))
	h.toApp("prod", "shop")
	size := func(w, height int) { h.on(func() { h.scr.(*beeps).SetSize(w, height) }) }
	size(59, 16)
	was := h.boxesState()
	if h.tap(tcell.KeyEnter); h.at() != onAll || h.boxesState() != was {
		t.Errorf("enter in a window too small moved to stop %d, or changed a box", h.at())
	}
	size(80, 24)
	if r := h.pickedApp(); r.box != "prod" || r.app != "shop" {
		t.Errorf("the window as it was, the cursor is on %+v", r)
	}

	h.stops(1, refusedKey)
	if r := h.pickedApp(); r.box != "prod" || r.app != "shop" {
		t.Fatalf("with its box stopped the cursor is on %+v", r)
	}
	if h.press(tcell.KeyEnter); h.at() != 1 || h.top().Screen != model.ScreenRefused {
		t.Fatalf("enter on a stopped box shows %v on stop %d", h.top(), h.at())
	}
	h.fakes[1].Set("whoami", nil)
	h.now = h.now.Add(10 * time.Second)
	h.press("r")
	if k := h.kept(); h.at() != 1 || k.v != app("shop") || k.filter != "" {
		t.Errorf("the box answers again and shows %+v on stop %d, want shop and no filter", k, h.at())
	}
	h.press(tcell.KeyEscape)
	if r := h.pickedApp(); h.at() != onAll || r.box != "prod" || r.app != "shop" {
		t.Errorf("esc then goes to stop %d with the cursor on %+v", h.at(), r)
	}
	h.typeIn(":box prod")
	if k := h.kept(); k.v != app("mailer") || k.filter != "!" {
		t.Errorf("the box has %+v, want mailer and the filter ! as before enter", k)
	}
}

// TestAppsEnterDropsARecord: enter opens an app on a box left with a record
// open whose read was not yet made. That read is not made: no screen shows
// the record. Put back by esc and the box selected again, it is asked for.
// One opened over the page enter opened, whose read stops the box, is not
// asked for once esc has gone to all and the box answers again.
func TestAppsEnterDropsARecord(t *testing.T) {
	t.Parallel()
	h := startAll(t, 80, 24, 6, nil)
	h.press()
	h.typeIn(":box prod")
	h.press("2")
	h.open(app("blog"))
	every := h.every
	h.every = func(bool) {}
	h.open(record("blog", "e9a0b3f2c118"))
	h.toApp("prod", "shop")
	h.every = every
	from := len(h.fakes[1].Calls)
	h.press(tcell.KeyEnter)
	got := readsOf(h.fakes[1], from)
	if h.at() != 1 || h.top() != app("shop") || !slices.Contains(got, model.Job{Kind: model.KAlerts, App: "shop"}) {
		t.Fatalf("enter to stop %d, %v, with the reads %+v", h.at(), h.top(), got)
	}
	if slices.ContainsFunc(got, func(j model.Job) bool { return j.Kind == model.KDeploy }) {
		t.Errorf("the record left is asked for: %+v", got)
	}
	h.press(tcell.KeyEscape)
	from = len(h.fakes[1].Calls)
	h.typeIn(":box prod")
	if got := readsOf(h.fakes[1], from); h.top() != record("blog", "e9a0b3f2c118") || !slices.Contains(got, model.Job{Kind: model.KDeploy, App: "blog", Version: "e9a0b3f2c118"}) {
		t.Errorf("put back, the box shows %v, with the reads %+v", h.top(), got)
	}

	h = startAll(t, 80, 24, 6, nil)
	h.press()
	h.toApp("prod", "blog")
	h.press(tcell.KeyEnter)
	h.fakes[1].Set("blog@e9a0b3f2c118", refusedKey)
	h.open(record("blog", "e9a0b3f2c118"))
	if h.top().Screen != model.ScreenRefused {
		t.Fatalf("the record's read does not stop the box: %v", h.top())
	}
	h.press(tcell.KeyEscape)
	h.fakes[1].Set("blog@e9a0b3f2c118", nil)
	h.now = h.now.Add(10 * time.Second)
	h.press("r")
	from = len(h.fakes[1].Calls)
	h.typeIn(":box prod")
	if got := readsOf(h.fakes[1], from); h.at() != 1 || h.top().Screen != model.ScreenApps || len(got) == 0 || slices.ContainsFunc(got, func(j model.Job) bool { return j.Kind == model.KDeploy }) {
		t.Errorf("a record left by esc from the stop screen: the box shows %v, with the reads %+v", h.top(), got)
	}
}

// TestListsShareNoCursor: a key that comes to the list of boxes or of every
// box's apps from the other, and the next keys with no frame between: enter
// finds no row of the list left, and nothing moves.
func TestListsShareNoCursor(t *testing.T) {
	t.Parallel()
	h := startAll(t, 80, 24, 6, nil)
	h.press()
	send := func(keys ...any) {
		h.loop(func() {
			for _, k := range keys {
				ev := tcell.NewEventKey(tcell.KeyRune, 0, tcell.ModNone)
				switch k := k.(type) {
				case string:
					ev = tcell.NewEventKey(tcell.KeyRune, []rune(k)[0], tcell.ModNone)
				case tcell.Key:
					ev = tcell.NewEventKey(k, 0, tcell.ModNone)
				}
				if ev = h.u.key(ev); ev != nil {
					h.u.App.GetFocus().InputHandler()(ev, nil)
				}
			}
		})
	}
	for _, c := range []struct {
		from string
		keys []any
	}{
		{"1", []any{"2", tcell.KeyEnter}},
		{"1", []any{"2", "j", tcell.KeyEnter}},
		{"2", []any{"1", tcell.KeyEnter}},
		{"2", []any{"1", "j", tcell.KeyEnter}},
	} {
		h.press("3", c.from, "j", "j")
		if h.picked() == "" && h.pickedApp().app == "" {
			t.Fatalf("no cursor on tab %s", c.from)
		}
		was := h.boxesState()
		if send(c.keys...); h.at() != onAll || h.boxesState() != was {
			t.Errorf("from tab %s, %v with no frame between: stop %d, or a box changed", c.from, c.keys, h.at())
		}
	}
}

// manyApps is two boxes, the first with n apps, a01 first, and the second
// with none.
func manyApps(n int) func(func() time.Time) []demo.FakeBox {
	return func(now func() time.Time) []demo.FakeBox {
		fbs := crowd(2)(now)
		fbs[0].Fake.Body("apps.json", appsBut(n, 0))
		fbs[1].Fake.Body("apps.json", `{"apps":[]}`)
		return fbs
	}
}

// appsBut is a list of the apps a01 to an but the one numbered gone.
func appsBut(n, gone int) string {
	var as []string
	for i := 1; i <= n; i++ {
		if i != gone {
			as = append(as, fmt.Sprintf(`{"name":"a%02d","summary":{"phase":"idle","running":true}}`, i))
		}
	}
	return `{"apps":[` + strings.Join(as, ",") + `]}`
}

// alertsBut is a box's alerts a01 to an, all of one start, but the one
// numbered gone.
func alertsBut(n, gone int) string {
	var as []string
	for i := 1; i <= n; i++ {
		if i != gone {
			as = append(as, alertRow(fmt.Sprintf("a%02d", i), "warning", t0))
		}
	}
	return boxAlerts(as...)
}

// TestAppsCursorsRowGoes: 40 rows at 60x16, ten in view, and the app the
// cursor is on leaves its box's list, or, on the list of alerts, the alert
// ends. The cursor goes to no other row, enter does nothing, the rows in
// view stay but for a list shorter than its place, and each key goes on from
// the first row in view. The list left and come back to is at its top.
func TestAppsCursorsRowGoes(t *testing.T) {
	t.Parallel()
	for _, tab := range []string{"2", "3"} {
		cursorsRowGoes(t, tab)
	}
}

func cursorsRowGoes(t *testing.T, tab string) {
	h := startOver(t, 60, 16, manyApps(40))
	list := func(gone int) {
		h.fakes[0].Body("apps.json", appsBut(40, gone))
		h.fakes[0].Body("box-alerts.json", alertsBut(40, gone))
		h.press(tcell.KeyCtrlR)
	}
	drawn := h.appRows
	if tab == "3" {
		drawn = h.alertRows
	}
	picked := func() string { return pickedOf(drawn()).app }
	h.press()
	for _, c := range []struct {
		row  int
		top  string
		keys map[any]string
	}{
		{1, "a02", nil},
		{5, "a01", nil},
		{30, "a21", map[any]string{tcell.KeyHome: "a01", tcell.KeyPgUp: "a11", tcell.KeyPgDn: "a32", tcell.KeyEnd: "a40"}},
		{40, "a30", nil},
	} {
		keys := map[any]string{tcell.KeyDown: c.top, tcell.KeyUp: c.top, "j": c.top, "k": c.top}
		for k, to := range c.keys {
			keys[k] = to
		}
		for key, to := range keys {
			h.now = h.now.Add(model.AgainAfter)
			list(0)
			h.press("1", tab)
			for range c.row {
				h.tap(tcell.KeyDown)
			}
			if got, want := picked(), fmt.Sprintf("a%02d", c.row); got != want {
				t.Fatalf("↓ %d times is on %q", c.row, got)
			}
			h.now = h.now.Add(model.AgainAfter)
			list(c.row)
			rows, on := drawn()
			if on != -1 || len(rows) != 10 || rows[0].app != c.top {
				t.Fatalf("row %d gone: the cursor on %d of the rows %v, want none and %s on top", c.row, on, rows, c.top)
			}
			was := h.runState() + h.boxesState()
			if h.tap(tcell.KeyEnter); h.runState()+h.boxesState() != was {
				t.Errorf("row %d gone: enter changed the run or a box", c.row)
			}
			if h.tap(key); picked() != to {
				t.Errorf("row %d gone, then %v: the cursor is on %q, want %s", c.row, key, picked(), to)
			}
		}
		h.press("1", tab)
		if rows, on := drawn(); on != -1 || rows[0].app != map[bool]string{true: "a02", false: "a01"}[c.row == 1] {
			t.Errorf("row %d gone, the tab left and come back to: the cursor on %d, %v on top", c.row, on, rows[0])
		}
	}
}

// TestAppsEmpty: what tab 2 says with no row, on the page's first rows,
// with no headings, nothing on the crumb's row and no line of the boxes not
// all shown where the sentence is of every box; its footer; and the keys of
// a list, which do nothing there.
func TestAppsEmpty(t *testing.T) {
	t.Parallel()
	none := func(now func() time.Time) []demo.FakeBox {
		fbs := crowd(2)(now)
		for _, fb := range fbs {
			fb.Fake.Body("apps.json", `{"apps":[]}`)
		}
		return fbs
	}
	noGrant := func(now func() time.Time) []demo.FakeBox {
		fbs := none(now)
		for _, fb := range fbs {
			fb.Fake.Body("whoami.json", strings.Replace(`{"name":"alice@example.com","key":"SHA256:SAMPLE0000000000000000000000000000000000000","roles":[],"box":"@BOX@","version":"v0.8.2","protocol":1,"token_expires_at":"@9m"}`, "@BOX@", fb.Host, 1))
		}
		return fbs
	}
	const goTo, stopped = "←→ a box  1 boxes  : go to  ? more  q quit", "r ask again  ←→ a box  1 boxes  ? more  q quit"
	for _, c := range []struct {
		name string
		made func(func() time.Time) []demo.FakeBox
		do   func(h *several)
		page []string
		foot string
	}{
		{"nothing read", crowd(2), func(*several) {}, []string{"asking every box for the apps you may view…"}, goTo},
		{"no app", none, func(h *several) { h.press() }, []string{"no box lists an app"}, goTo},
		{"no app and no grant", noGrant, func(h *several) { h.press() }, []string{"no box lists an app you may view: ask an operator for a", "  grant line"}, goTo},
		{"no app, a box stopped", none, func(h *several) { h.press(); h.stops(1, refusedKey) }, []string{"not all shown: b02 signed out", "no app to show"}, stopped},
	} {
		h := startOver(t, 60, 16, c.made)
		c.do(h)
		h.tap("2")
		l := strings.Split(h.screen(), "\n")
		if got := l[4 : 4+len(c.page)]; l[3] != "" || !slices.Equal(got, c.page) || strings.Join(l[4+len(c.page):15], "") != "" || l[15] != c.foot {
			t.Errorf("%s:\n%s", c.name, h.screen())
		}
		was, scr := h.runState()+h.boxesState(), h.screen()
		for _, k := range []any{tcell.KeyDown, tcell.KeyUp, "j", "k", tcell.KeyEnd, tcell.KeyPgDn, tcell.KeyPgUp, tcell.KeyHome, tcell.KeyEnter} {
			if h.tap(k); h.runState()+h.boxesState() != was || h.screen() != scr {
				t.Errorf("%s: %v changed the run, a box or the screen:\n%s", c.name, k, h.screen())
			}
		}
	}
}

// TestAppsFilter: / on tab 2 of the six sample boxes. The rows, the crumb,
// the line above the rows, the cursor and the footer with a filter typed,
// kept, cleared and matching nothing; the list of alerts, a box's own list
// and each box's own filter, which it does not change; c and y on a row left;
// and enter and esc with a filter on both.
func TestAppsFilter(t *testing.T) {
	t.Parallel()
	const (
		rest   = " · 6 need a look · 2 not known · worst first"
		line   = "not all shown: staging signed out · old slow"
		noRow  = "/ filter  r ask again  ? more  q quit"
		noPick = "↑↓ pick an app  / filter  r ask again  ? more  q quit"
	)
	h := startAll(t, 80, 30, 6, nil)
	h.press()
	h.typeIn(":box prod")
	h.press("2", "/", "blog", tcell.KeyEnter)
	h.typeIn(":all")
	// is fails unless the list has rows, box and app each, the cursor on the
	// one numbered on, and the crumb and the footer given.
	is := func(what, rows string, on int, crumb, foot string) {
		t.Helper()
		got, at := h.appRows()
		var drawn []string
		for _, r := range got {
			drawn = append(drawn, r.box+" "+r.app)
		}
		l := strings.Split(h.screen(), "\n")
		if s := strings.Join(drawn, ", "); s != rows || at != on || !h.typing() && strings.TrimSpace(l[3]) != crumb || l[4] != line || h.foot() != foot {
			t.Errorf("%s: want %q, the cursor on %d, %q and %q:\n%s", what, rows, on, crumb, foot, h.screen())
		}
		var own []string
		h.loop(func() {
			for _, b := range h.u.boxes {
				own = append(own, b.filter)
			}
		})
		if !slices.Equal(own, []string{"", "blog", "", "", "", ""}) {
			t.Errorf("%s: the boxes' own filters are %q", what, own)
		}
	}
	const shops, typing = "prod shop, shop shop", "enter keep the filter  esc clear it and close"
	h.press("3")
	alerts, _ := h.alertRows()
	h.press("2", "/", "shop")
	is("typed", shops, -1, "", typing)
	h.press(tcell.KeyEnter)
	is("kept", shops, -1, "2 of 18 apps"+rest, noPick)
	if h.press("3"); len(alerts) == 0 {
		t.Fatal("no alert is listed")
	}
	if got, _ := h.alertRows(); !slices.Equal(got, alerts) {
		t.Errorf("with a filter on tab 2 the alerts are\n%v\nnot\n%v", got, alerts)
	}
	h.press("2")
	is("another tab and back", shops, -1, "2 of 18 apps"+rest, noPick)

	h.press("j", "j")
	const picked = "enter open it on its box  ↑↓ move  r ask again  ? more"
	is("a cursor", shops, 1, "2 of 18 apps"+rest, picked)
	for _, mode := range []string{"c", "y"} {
		h.press(mode)
		h.overRow("on a row left by the filter", mode, appRow{box: "shop", app: "shop"}, "shop", nil, false)
		h.press(tcell.KeyEscape)
		is(mode+" and esc", shops, 1, "2 of 18 apps"+rest, picked)
	}
	h.press(tcell.KeyEnter)
	if h.at() != 2 || h.top() != app("shop") {
		t.Errorf("enter opens %v on stop %d", h.top(), h.at())
	}
	h.press(tcell.KeyEscape)
	is("enter and esc", shops, 1, "2 of 18 apps"+rest, picked)
	h.press("k", tcell.KeyEnter)
	var own string
	if h.loop(func() { own = h.u.boxes[1].filter }); h.at() != 1 || h.top() != app("shop") || own != "" {
		t.Errorf("enter opens %v on stop %d, the box's own filter %q", h.top(), h.at(), own)
	}
	h.press(tcell.KeyEscape)
	is("enter on a box with a filter of its own, and esc", shops, 0, "2 of 18 apps"+rest, picked)

	h.press("/", "x")
	page := func(what, foot string) {
		t.Helper()
		is(what, "", -1, "0 of 18 apps"+rest, foot)
		if l := strings.Split(h.screen(), "\n"); l[5] != "no app matches the filter" || strings.Join(l[6:29], "") != "" {
			t.Errorf("%s: the page is\n%s", what, h.screen())
		}
	}
	page("no match, typed", typing)
	h.press(tcell.KeyEnter)
	page("no match", noRow)
	was := h.runState() + h.boxesState()
	for _, k := range []any{tcell.KeyDown, "k", tcell.KeyEnd, tcell.KeyPgUp, tcell.KeyEnter, "c", "y", tcell.KeyEscape} {
		if h.tap(k); h.runState()+h.boxesState() != was {
			t.Errorf("no match: %v changed the run or a box", k)
		}
	}
	h.typeIn(":nonsense")
	if h.foot() != noRow {
		t.Errorf("a word refused, the footer is %q", h.foot())
	}
	h.press("/", tcell.KeyEscape)
	if rows, on := h.appRows(); len(rows) != 18 || on != -1 || strings.TrimSpace(strings.Split(h.screen(), "\n")[3]) != "18 apps"+rest {
		t.Errorf("cleared, %d rows, the cursor on %d:\n%s", len(rows), on, h.screen())
	}
	h.press(tcell.KeyDown, "/", "shop", tcell.KeyEnter)
	is("the row the cursor was on filtered out", shops, -1, "2 of 18 apps"+rest, noPick)
	h.typeIn(":box prod")
	if h.press("2"); h.top() != (model.View{Screen: model.ScreenApps}) || !strings.Contains(h.screen(), " 1 of 12 apps ") {
		t.Errorf("prod's own list, its own filter on:\n%s", h.screen())
	}
	h.press("/", tcell.KeyEscape)
	h.typeIn(":all")
	h.press("2")
	if rows, _ := h.appRows(); len(rows) != 2 || !strings.Contains(h.screen(), " 2 of 18 apps ") {
		t.Errorf("esc on prod's own line, then every box's apps:\n%s", h.screen())
	}

	two := startOver(t, 60, 16, crowd(2))
	two.press()
	two.press("2", "/", "zzz", tcell.KeyEnter)
	if l := strings.Split(two.screen(), "\n"); l[4] != "no app matches the filter" || l[15] != "/ filter  ? more  q quit" {
		t.Errorf("no match, no box stopped:\n%s", two.screen())
	}
}

// overRow fails unless the overlay in front is mode's, c or y, of the row
// cur of the lists of apps and alerts: its box in the border, that box's
// command, by its alerts read where viewed says so of the box and by the
// app's where not, app being the alert's, and for y the answer P prints, or that there is none.
// With no cursor there is no overlay, and it says false.
func (h *several) overRow(what, mode string, cur appRow, app string, viewed []bool, alerts bool) bool {
	h.t.Helper()
	var open int
	h.loop(func() { open = h.u.overlay })
	if open == 0 && cur.app == "" {
		return false
	}
	i := slices.IndexFunc(h.u.boxes, func(b *box) bool { return shortName(b) == cur.box })
	if want := map[string]int{"c": 1, "y": 2}[mode]; open != want || i < 0 {
		h.t.Fatalf("%s: overlay %d is open on %+v, want %d:\n%s", what, open, cur, want, h.screen())
	}
	host := h.box(i).S.Host
	command := "motel apps --box " + host
	if alerts && viewed[i] {
		command = "motel monitor alerts --box " + host
	} else if alerts {
		if app == "" || !strings.Contains(cur.line, " "+app+" ") {
			h.t.Fatalf("%s: the row does not name %q: %+v", what, app, cur)
		}
		command = "motel monitor alerts --app " + app + " --box " + host
	}
	title, text := h.overlay()
	if want := map[string]string{"c": "command · ", "y": "the box's answer · "}[mode] + host; title != want {
		h.t.Fatalf("%s: on %+v the border says %q, want %q", what, cur, title, want)
	}
	none := mode == "y" && strings.HasPrefix(text, "no answer ")
	if none == strings.Contains(text, "\n  "+command+"\n") || none == strings.Contains(h.foot(), "P quit and print") {
		h.t.Fatalf("%s: on %+v the overlay does not give %q:\n%s", what, cur, command, h.screen())
	}
	if mode == "y" && !none {
		var prints string
		h.loop(func() {
			b, v := h.u.acted()
			prints, _ = b.S.PrintShown(v, 2)
		})
		_, shown, _ := strings.Cut(text, "\n\n")
		all := strings.Split(prints, "\n")
		for y, l := range strings.Split(strings.TrimRight(shown, "\n"), "\n") {
			if y >= len(all) || !strings.HasPrefix(all[y], l) {
				h.t.Fatalf("%s: on %+v y shows %q where P prints\n%s", what, cur, l, prints)
			}
		}
	}
	return true
}

var appsSeed = flag.Uint64("appsseed", 0, "TestAppsWalk's seed; 0 takes one from the clock")

// TestAppsWalk: a random walk over the lists of every box's apps and of
// their alerts, while apps and alerts come, go and change state, reads fail
// and boxes stop, each answer drawn before the next key or not yet. After
// each: the cursor is on the app or alert it was on, or gone because that
// is; ↓ goes to the next row as drawn; enter selects the box of the row that
// was drawn reversed and opens its app, or for an alert the box's alerts
// from the top, and with an app grant alone the app, or the box's apps where
// it is not in them; or shows that box's stop screen; and with no row
// reversed does nothing; no other key but ← → selects a box; and no box but the one enter
// went to is changed by a key. c and y give the command and the answer of the
// row that was drawn reversed (overRow), also after answers that take the row
// away or stop its box, and nothing with no row reversed. From each page enter opens, half the
// time, and from the list of boxes now and then, visit walks on until esc or another key
// leaves the box. The apps are filtered now and then: the rows are those the
// filter keeps, and the line above them and the counts but the first are as
// with none. The seed differs by run and is logged.
func TestAppsWalk(t *testing.T) {
	t.Parallel()
	seed := *appsSeed
	if seed == 0 {
		seed = uint64(time.Now().UnixNano())
	}
	t.Logf("seed %d (run this walk again with -args -appsseed=%d)", seed, seed)
	r := rand.New(rand.NewPCG(seed, 3))
	pick := func(of ...string) string { return of[r.IntN(len(of))] }
	var entered, alerted, granted, scrolled, stops, gone, unseen, moved, idle, overlaid, stayed, filtered, hidden, ofLeft int
	var n visited
	for _, sz := range [][2]int{{60, 16}, {80, 24}, {120, 40}} {
		h := startAll(t, sz[0], sz[1], 6, nil)
		h.press()
		h.press("2")
		var was appRow
		var wasOn model.Thing
		var before string
		onAlerts, filter := false, ""
		// left fails unless the list of apps just drawn is that with no
		// filter, less the rows the filter hides and with a count of them.
		left := func(what string) {
			var want, got, line, above string
			crumb := strings.TrimSpace(strings.Split(h.screen(), "\n")[3])
			h.loop(func() {
				var ss []*model.Session
				for _, b := range h.u.boxes {
					ss = append(ss, b.S)
				}
				_, sts := h.u.rowOf()
				v := model.AllAppsPage(ss, sts, "", h.u.w, door.Width)
				n := 0
				for _, r := range v.Rows {
					name, marked := strings.CutPrefix(filter, "!")
					own := strings.ContainsAny(r.Mark.Text(), "✖▲⟳") || r.Cells[model.AllAppState].Text() == "not known"
					if strings.Contains(r.Thing.App, name) && (!marked || own) {
						n++
						want += fmt.Sprint(r.Thing, " ")
					}
				}
				for y := 1; y < h.u.list.GetRowCount(); y++ {
					got += fmt.Sprint(h.u.list.GetCell(y, 0).GetReference(), " ")
				}
				above = v.NotAllShown.Text() + v.Empty.Text()
				if line = v.Summary.Text(); len(v.Rows) > 0 && filter != "" {
					filtered++
					line = fmt.Sprintf("%d of %s", n, line)
					if n == 0 {
						hidden++
						above += "no app matches the filter"
					}
				}
				above = strings.Join(strings.Fields(above), "")
				if drawn := strings.ReplaceAll(strings.Join(strings.Fields(h.u.above.GetText(true)), ""), "\u2060", ""); drawn != above {
					t.Errorf("%s: with the filter %q the lines above are %q, want %q", what, filter, drawn, above)
				}
			})
			if got != want || strings.TrimSuffix(crumb, " · worst first") != strings.TrimSuffix(line, " · worst first") {
				t.Fatalf("%s: with the filter %q the rows are %s and the crumb %q, want %s and %q:\n%s", what, filter, got, crumb, want, line, h.screen())
			}
		}
		picked := func() appRow {
			if onAlerts {
				return h.pickedAlert()
			}
			return h.pickedApp()
		}
		// same holds the cursor in a frame just drawn to where it was in the
		// one before: an app may leave its list and be in it again. An alert's
		// name can be cut otherwise in the next frame, as a column's width
		// changes.
		same := func(what string) {
			now, on := picked(), model.Thing{}
			there := false
			h.loop(func() {
				on = h.u.target()
				if onAlerts || strings.HasPrefix(filter, "!") {
					// The rows drawn, in view or not.
					for y := 1; y < h.u.list.GetRowCount(); y++ {
						there = there || h.u.list.GetCell(y, 0).GetReference() == wasOn
					}
					return
				}
				for _, b := range h.u.boxes {
					there = there || strings.Contains(was.app, filter) && shortName(b) == was.box && b.S.List != nil && slices.ContainsFunc(b.S.List.V.Apps, func(a wire.AppEntry) bool { return a.Name == was.app })
				}
			})
			switch {
			case was.app != "" && now.app == "" && !there:
				gone++
			case now.box != was.box || now.app != was.app && (!onAlerts || on != wasOn):
				t.Fatalf("%s: the cursor went from %+v to %+v:\n%s\n%s", what, was, now, before, h.screen())
			}
			if was, wasOn, before = now, on, h.screen(); !onAlerts {
				left(what)
			}
		}
		// stir changes what a box answers, and says whether every box
		// answers again.
		stir := func() bool {
			f := h.fakes[r.IntN(len(h.fakes))]
			kind := r.IntN(8)
			if kind < 5 && onAlerts && r.IntN(3) > 0 {
				kind = 8
			}
			switch kind {
			case 8:
				var as []string
				for i, n := range []string{"cert", "cron", "disk", "http", "queue"} {
					if r.IntN(4) > 0 {
						a := alertRow(n, []string{"critical", "warning", "info", "warning", "critical"}[i], t0.Add(-time.Duration(i)*time.Minute))
						a = strings.Replace(a, `"active"`, `"`+pick("active", "active", "suppressed")+`"`, 1)
						as = append(as, strings.Replace(a, "{", `{"app":"shop",`, 1))
					}
				}
				f.Body("box-alerts.json", boxAlerts(as...))
				f.Body("alerts/shop.json", monitored(as...))
			case 0, 1, 2, 3, 4:
				var as []string
				for _, n := range []string{"api", "blog", "cron", "docs", "shop", "web"} {
					if r.IntN(4) > 0 {
						v := pick("v1", "v2", "v3")
						as = append(as, fmt.Sprintf(`{"name":"%s","summary":{"phase":"idle","running":%v,"current_version":"%s","newest_deploy":{"version":"%s","status":"%s"}}}`, n, r.IntN(5) > 0, v, v, pick("succeeded", "failed")))
					}
				}
				f.Body("apps.json", `{"apps":[`+strings.Join(as, ",")+`]}`)
			case 5:
				kind := []model.Fail{model.FailNoAnswer, model.FailForbidden, model.FailSignedOut}[r.IntN(3)]
				f.Set(pick("apps", "whoami", "box-alerts", "alerts:shop"), &model.Failure{Kind: kind, Message: "no"})
			default:
				for _, f := range h.fakes {
					f.Set("apps", nil)
					f.Set("whoami", nil)
					f.Set("box-alerts", nil)
					f.Set("alerts:shop", nil)
				}
				return true
			}
			return false
		}
		change := func(what string) {
			if stir() {
				h.tap("r")
				same(what)
			}
		}
		for step := range walkSteps / 2 {
			what := fmt.Sprintf("%dx%d, step %d", sz[0], sz[1], step)
			if r.IntN(10) == 0 {
				h.loop(func() { h.u.toBox(onAll) })
				h.press("1")
				h.tap(slices.Repeat([]any{tcell.KeyDown}, 1+r.IntN(6))...)
				w := h.entering()
				host, _, _ := strings.Cut(h.picked(), ".")
				if h.tap(tcell.KeyEnter); h.at() < 0 || shortName(h.box(h.at())) != host {
					t.Fatalf("%s: enter on %q went to stop %d:\n%s", what, host, h.at(), h.screen())
				}
				h.visit(r, what, w, func() { stir() }, &n)
				h.loop(func() { h.u.toBox(onAll) })
				h.press(map[bool]string{true: "3", false: "2"}[onAlerts])
			}
			// ← or a role that goes can come to all on another tab than the
			// list's.
			var other bool
			h.loop(func() {
				other = h.u.at != onAll || h.u.tab != map[bool]model.Screen{true: model.ScreenAlerts, false: model.ScreenApps}[onAlerts]
			})
			if other || r.IntN(8) == 0 {
				h.loop(func() { h.u.toBox(onAll) })
				onAlerts = r.IntN(2) == 0
				h.press(map[bool]string{true: "3", false: "2"}[onAlerts])
			}
			if r.IntN(3) == 0 {
				h.tap(tcell.KeyDown)
			}
			if !onAlerts && r.IntN(4) == 0 {
				was, before = picked(), h.screen()
				h.loop(func() { wasOn = h.u.target() })
				filter = pick("", "", "", "s", "o", "shop", "!", "!b", "zzz")
				h.tap("/", tcell.KeyEscape, "/", filter, tcell.KeyEnter)
				same(fmt.Sprintf("%s, filtered by %q", what, filter))
			}
			was, before = picked(), h.screen()
			h.loop(func() { wasOn = h.u.target() })
			// viewed is which boxes the person views, by the frame drawn.
			viewed := make([]bool, len(h.u.boxes))
			see := func() {
				h.loop(func() {
					for i, b := range h.u.boxes {
						viewed[i] = b.S.BoxViewer()
					}
				})
			}
			see()
			drawn := true
			for range r.IntN(3) {
				change(what)
				h.now = h.now.Add(time.Duration(r.IntN(70)) * time.Second)
				if drawn = r.IntN(2) == 0; drawn {
					h.press()
					same(what)
					see()
				} else {
					h.pumpUnseen()
				}
			}
			if !drawn {
				unseen++
			}
			rows, on := h.appRows()
			if onAlerts {
				rows, on = h.alertRows()
			}
			cur := pickedOf(rows, on)
			boxes := make([]string, len(h.u.boxes))
			for i, b := range h.u.boxes {
				boxes[i] = h.untouched(b)
			}
			keys := []any{tcell.KeyDown, tcell.KeyDown, tcell.KeyUp, tcell.KeyPgDn, tcell.KeyPgUp, tcell.KeyHome, tcell.KeyEnd, tcell.KeyEnter, tcell.KeyEnter, tcell.KeyEnter, tcell.KeyEnter, "c", "y", "/", "s", "d", "g", "l", tcell.KeyEscape, tcell.KeyLeft, tcell.KeyRight}
			key := keys[r.IntN(len(keys))]
			w := h.entering()
			h.tap(key)
			at := h.at()
			if h.typing() {
				// / on the apps: closed again, the filter as it was.
				h.tap(tcell.KeyEnter)
			}
			switch {
			case key == tcell.KeyLeft || key == tcell.KeyRight:
				moved++
				continue
			case key == tcell.KeyEnter && cur.app != "":
				if at < 0 || shortName(h.box(at)) != cur.box {
					t.Fatalf("%s: enter on %+v went to stop %d:\n%s", what, cur, at, before)
				}
				if up, _ := h.box(at).S.StopUp(); up {
					if stops++; h.top().Screen != model.ScreenRefused {
						t.Fatalf("%s: enter on %+v, whose box is stopped, shows %v", what, cur, h.top())
					}
				} else if onAlerts {
					want := []model.View{{Screen: model.ScreenAlerts}}
					if alerted++; cur.box == "shop" {
						granted++
						if want = []model.View{{Screen: model.ScreenApps}}; slices.Contains(h.box(at).S.Names(), "shop") {
							want = append(want, app("shop"))
						}
					}
					if !slices.Equal(h.stack(), want) || h.tab() != want[0].Screen || cur.box != "shop" && h.scrolledTo() != 0 {
						t.Fatalf("%s: enter on %+v opened %v, scrolled to %d:\n%s", what, cur, h.stack(), h.scrolledTo(), before)
					}
					// Left scrolled, for the next enter there.
					if h.tap(tcell.KeyEnd); h.scrolledTo() > 0 {
						scrolled++
					}
				} else if entered++; h.top() != app(cur.app) {
					t.Fatalf("%s: enter on %+v opened %v:\n%s", what, cur, h.top(), before)
				}
			case at != onAll:
				t.Fatalf("%s: %v on %+v went to stop %d", what, key, cur, at)
			case key == tcell.KeyDown && drawn && on >= 0 && on+1 < len(rows):
				if now := picked(); now.box != rows[on+1].box || now.app != rows[on+1].app {
					t.Fatalf("%s: ↓ from %+v is on %+v, want %+v", what, cur, now, rows[on+1])
				}
			}
			for i, b := range h.u.boxes {
				if got := h.untouched(b); i != at && got != boxes[i] {
					t.Fatalf("%s: %v on %+v changed box %d:\n%s\n%s", what, key, cur, i, boxes[i], got)
				}
			}
			if key == "c" || key == "y" {
				of := wasOn.App
				if filter != "" && !onAlerts && cur.app != "" {
					ofLeft++
				}
				if overlaid++; !h.overRow(what, key.(string), cur, of, viewed, onAlerts) {
					continue
				}
				if drawn && r.IntN(2) == 0 {
					stayed++
					if stir() {
						h.tap("r")
					}
					h.now = h.now.Add(time.Duration(r.IntN(70)) * time.Second)
					h.press()
					h.overRow(what+", answers since", key.(string), cur, of, viewed, onAlerts)
				}
				other := map[any]string{"c": "y", "y": "c"}[key]
				h.tap(other)
				h.overRow(what+", then "+other, other, cur, of, viewed, onAlerts)
				h.tap(tcell.KeyEscape)
				was = cur
				same(what + ", the overlay closed")
				continue
			}
			if key == tcell.KeyEnter && cur.app == "" {
				idle++
			} else if key == tcell.KeyEnter && r.IntN(2) == 0 {
				h.visit(r, what, w, func() { stir() }, &n)
			}
		}
	}
	t.Logf("%d entered an app, %d by an alert, %d of them by a grant, %d left scrolled, %d on a stop, %d cursors gone, %d keys on answers not drawn, %d moves, %d enters with no cursor", entered, alerted, granted, scrolled, stops, gone, unseen, moved, idle)
	t.Logf("from the pages: %+v; %d times c or y, %d with answers since, %d on a list filtered; %d lists filtered, %d of every row", n, overlaid, stayed, ofLeft, filtered, hidden)
	if filtered < 5 || overlaid < 5 || entered < 5 || alerted < 5 || unseen < 10 || idle < 1 || n.back < 10 || n.forgotten < 1 || n.unseen < 5 {
		t.Errorf("the walk checked too little")
	}
}
