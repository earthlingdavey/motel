package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/smallhoursorg/motel/client/internal/tui/demo"
	"github.com/smallhoursorg/motel/client/internal/tui/door"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// twins makes the first sample box a second prod: the fixtures, named
// dev.example.com, so both boxes reach every screen.
func twins(fbs []demo.FakeBox) {
	f := &demo.Fake{Now: fbs[0].Fake.Now, Host: demo.DevHost}
	f.Body("whoami.json", strings.Replace(boxWhoami, "@BOX@", demo.DevHost, 1))
	fbs[0].Fake = f
}

const boxWhoami = `{"name":"alice@example.com","key":"SHA256:SAMPLE0000000000000000000000000000000000000","roles":[{"role":"viewer","scope":"box"},{"role":"logs","scope":"app:blog"},{"role":"logs","scope":"app:hostile"}],"box":"@BOX@","version":"v0.7.0","protocol":1,"token_expires_at":"@9m"}`

// screenOf is a screen of the twins' and how it is opened on the
// selected box: its tab first.
type screenOf struct {
	name string
	open func(h *several)
	v    model.View
}

func twinScreens() []screenOf {
	blog := app("blog")
	return []screenOf{
		{"apps", func(h *several) { h.press("2") }, model.View{Screen: model.ScreenApps}},
		{"an app", func(h *several) { h.press("2"); h.open(blog) }, blog},
		{"a record", func(h *several) { h.press("2"); h.open(blog); h.open(record("blog", "e9a0b3f2c118")) }, record("blog", "e9a0b3f2c118")},
		{"who am I", func(h *several) { h.press("6") }, model.View{Screen: model.ScreenMe}},
		{"the box", func(h *several) { h.press("1") }, model.View{Screen: model.ScreenBox}},
		{"backups", func(h *several) { h.press("4") }, model.View{Screen: model.ScreenBackups}},
		{"alerts", func(h *several) { h.press("3") }, model.View{Screen: model.ScreenAlerts}},
		{"rules", func(h *several) { h.press("5") }, model.View{Screen: model.ScreenRules}},
		{"an app's rules", func(h *several) { h.press("2"); h.open(app("hostile")); h.press("r") }, model.View{Screen: model.ScreenAppRules, App: "hostile"}},
		{"an app's metrics", func(h *several) { h.press("2"); h.open(blog); h.press("g") }, model.View{Screen: model.ScreenMetrics, App: "blog", Range: "1h"}},
		{"the box's metrics", func(h *several) { h.press("1", "g") }, model.View{Screen: model.ScreenBoxMetrics, Range: "1h"}},
		{"logs", func(h *several) { h.press("2"); h.open(blog); h.press("l") }, model.View{Screen: model.ScreenLogs, App: "blog"}},
		{"help", func(h *several) { h.press("2", "?") }, model.View{Screen: model.ScreenHelp}},
	}
}

// place is what a box keeps of the screen in front: the view, the
// filter, both tables' cursors and the page's scroll.
type keptPlace struct {
	v                     model.View
	filter                string
	appAt, deployAt, page int
}

func (h *several) kept() keptPlace {
	var k keptPlace
	h.loop(func() {
		k = keptPlace{v: h.u.top(), filter: h.u.front().filter}
		k.appAt, _ = h.u.apps.GetSelection()
		k.deployAt, _ = h.u.deploys.GetSelection()
		if slices.Contains(paged, k.v.Screen) {
			k.page, _ = h.u.page.GetScrollOffset()
		}
	})
	return k
}

// TestPlacePerBox: on every screen of the twins, the apps filter and
// cursor, the deploys cursor and a page's scroll set on one box, then
// others set on the other, are each as left on a return, in both
// directions, and by all; a box's first visit starts fresh; a move
// closes the overlay. From a list short enough to fit to a long one and
// back, the cursor's row is drawn. A box that answered about another
// key while not selected, left on me with a view below each tab but
// apps (its box's metrics, help on the others), has every tab's places
// reset on arrival, the tab apps where it was me, and the other box's
// places stay as they were.
func TestPlacePerBox(t *testing.T) {
	t.Parallel()
	set := func(h *several, s screenOf, n int) {
		switch s.v.Screen {
		case model.ScreenApps:
			h.press("/", "o"[:n%2]+"i", tcell.KeyEnter)
			for range n {
				h.press("j")
			}
		case model.ScreenApp:
			h.press("j")
		default:
			for range 3 * n {
				h.press(tcell.KeyDown)
			}
		}
	}
	scrolled := 0
	for _, s := range twinScreens() {
		h := startBoxes(t, 60, 16, 2, twins)
		h.press()
		s.open(h)
		set(h, s, 1)
		a := h.kept()
		if a.v != s.v {
			t.Fatalf("%s: on %v", s.name, a.v)
		}
		h.press(tcell.KeyLeft)
		h.press(tcell.KeyRight)
		if got := h.kept(); h.at() != 0 || got != a {
			t.Errorf("%s: by all and back the box shows %+v, want %+v as left", s.name, got, a)
		}
		h.press("c")
		h.on(func() { h.u.key(tcell.NewEventKey(tcell.KeyRight, 0, tcell.ModNone)) })
		if h.u.overlay != 0 {
			t.Errorf("%s: the overlay is still open after a move", s.name)
		}
		if b := h.kept(); b.filter != "" || b.page != 0 || b.appAt > 1 || b.deployAt > 1 {
			t.Errorf("%s: the other box's first visit is not fresh: %+v", s.name, b)
		}
		h.pump()
		s.open(h)
		set(h, s, 2)
		b := h.kept()
		for _, c := range []struct {
			key  tcell.Key
			want keptPlace
		}{{tcell.KeyLeft, a}, {tcell.KeyRight, b}, {tcell.KeyLeft, a}} {
			h.press(c.key)
			if got := h.kept(); got != c.want {
				t.Errorf("%s: after %v the box shows %+v, want %+v as left", s.name, c.key, got, c.want)
			}
		}
		if a.page > 0 {
			scrolled++
		}
		if s.v.Screen == model.ScreenApps && (a.filter == b.filter || a.appAt == b.appAt) || s.v.Screen == model.ScreenApp && a.deployAt < 2 {
			t.Errorf("%s: the test set nothing to tell the boxes apart: %+v, %+v", s.name, a, b)
		}
	}
	if scrolled < 5 {
		t.Errorf("only %d screens scrolled at 60x16: the test holds too little", scrolled)
	}

	short := startBoxes(t, 60, 16, 2, nil)
	short.press()
	for _, c := range []struct {
		keys []any
		row  string
	}{{[]any{tcell.KeyRight}, "billing"}, {[]any{"j", "j", "j", "j", "j", "j", "j", "j", "j", "j", "j", tcell.KeyLeft}, "ledger"}, {[]any{tcell.KeyRight}, "wiki"}} {
		short.press(c.keys...)
		var off int
		short.loop(func() { off, _ = short.u.apps.GetOffset() })
		lines := strings.Split(short.screen(), "\n")
		if !slices.ContainsFunc(lines[7:], func(l string) bool { return strings.HasPrefix(strings.TrimLeft(l, "✖▲⟳·? "), c.row+" ") }) {
			t.Errorf("after %v the cursor's row, %s, is not drawn (offset %d):\n%s", c.keys, c.row, off, short.screen())
		}
	}

	h := startBoxes(t, 60, 16, 2, twins)
	h.press()
	h.press(tcell.KeyRight, "1", "g", "3", "?", "4", "?", "5", "?", "6", "?", tcell.KeyLeft, "2")
	h.open(app("blog"))
	h.press("6")
	before := h.kept()
	other := h.box(1)
	tabs := []model.Screen{model.ScreenBox, model.ScreenAlerts, model.ScreenBackups, model.ScreenRules, model.ScreenMe}
	below := map[model.Screen][]model.View{}
	h.loop(func() {
		for _, tab := range tabs {
			below[tab] = slices.Clone(other.places[tab].stack)
		}
	})
	for _, tab := range tabs {
		if len(below[tab]) < 2 {
			t.Fatalf("the box not selected has nothing below its %v tab: %v", tab, below[tab])
		}
	}
	h.fakes[1].Body("whoami.json", otherKey)
	h.now = h.now.Add(10 * time.Second)
	h.loop(func() { other.S.Engine.Again(h.now, model.Job{Kind: model.KWhoAmI}) })
	h.press()
	if h.kept() != before || h.tab() != model.ScreenMe {
		t.Fatalf("another key on the box not selected changed the screen: %+v", h.kept())
	}
	h.press(tcell.KeyRight)
	if h.tab() != model.ScreenApps || !slices.Equal(h.stack(), []model.View{{Screen: model.ScreenRefused}}) {
		t.Errorf("arrived at a box that answered about another key: tab %v, %v", h.tab(), h.stack())
	}
	h.loop(func() {
		for tab, p := range other.places {
			if tab != model.ScreenApps && !slices.Equal(p.stack, []model.View{{Screen: tab}}) {
				t.Errorf("its %v tab kept %v", tab, p.stack)
			}
		}
		if p := h.box(0).places[model.ScreenApps].stack; !slices.Equal(p, []model.View{{Screen: model.ScreenApps}, app("blog")}) {
			t.Errorf("the other box's apps tab is %v", p)
		}
	})
}

// TestForgottenOnArrival: a box left on a record or its logs that
// answers about another key while not selected is shown, on arrival,
// as a stop with no screen of it under it; once r is answered about
// this key, nothing of the screens it had is read.
func TestForgottenOnArrival(t *testing.T) {
	t.Parallel()
	for _, open := range []func(h *several){
		func(h *several) { h.open(app("blog")); h.open(record("blog", "e9a0b3f2c118")) },
		func(h *several) { h.open(app("blog")); h.press("l") },
	} {
		h := startBoxes(t, 80, 24, 2, twins)
		h.press()
		h.press(tcell.KeyRight, "2")
		open(h)
		h.press(tcell.KeyLeft)
		h.fakes[1].Body("whoami.json", otherKey)
		h.now = h.now.Add(10 * time.Second)
		h.loop(func() { h.box(1).S.Engine.Again(h.now, model.Job{Kind: model.KWhoAmI}) })
		h.press()
		h.press(tcell.KeyRight)
		if !slices.Equal(h.stack(), []model.View{{Screen: model.ScreenRefused}}) {
			t.Fatalf("arrived at a box that answered about another key: %v", h.stack())
		}
		h.fakes[1].Body("whoami.json", strings.Replace(boxWhoami, "@BOX@", demo.ProdHost, 1))
		mark := len(h.fakes[1].Calls)
		h.press("r")
		for range 20 {
			h.now = h.now.Add(time.Second)
			h.press()
		}
		if h.top().Screen != model.ScreenApps {
			t.Fatalf("after r the box shows %v", h.stack())
		}
		for _, call := range h.fakes[1].Calls[mark:] {
			if call.Job.Kind == model.KDeploy || call.Job.Kind == model.KLogs {
				t.Errorf("after r, %+v of a screen it had was read", call.Job)
			}
		}
	}
}

// TestMoveAsksTheNewBox: on every screen of the twins, the arrived box
// is asked for that screen's reads, a record again among them, and the
// box left for none but the row's from then on; back on a box, its open
// app is read every FocusEvery again, and its logs follow on.
func TestMoveAsksTheNewBox(t *testing.T) {
	t.Parallel()
	row := func(j model.Job) bool {
		return j.Kind == model.KWhoAmI || j.Kind == model.KApps || j.Kind == model.KBoxAlerts
	}
	for _, s := range twinScreens() {
		if s.v.Screen == model.ScreenHelp {
			continue
		}
		h := startBoxes(t, 80, 24, 2, twins)
		h.press()
		h.press(tcell.KeyRight)
		s.open(h)
		h.press(tcell.KeyLeft)
		s.open(h)
		h.now = h.now.Add(2 * time.Minute)
		left, arrived := len(h.fakes[0].Calls), len(h.fakes[1].Calls)
		h.press(tcell.KeyRight)
		var want []model.Job
		h.loop(func() { want = h.u.shown(s.v) })
		for _, j := range want {
			if s.v.Screen == model.ScreenApps && j.Kind == model.KStatus {
				continue // the apps' background, spread over its cycle
			}
			if !slices.ContainsFunc(h.fakes[1].Calls[arrived:], func(c demo.Call) bool { return c.Job == j }) {
				t.Errorf("%s: the arrived box was not asked for %+v", s.name, j)
			}
		}
		for range 6 {
			h.now = h.now.Add(30 * time.Second)
			h.press()
		}
		for _, c := range h.fakes[0].Calls[left:] {
			if !row(c.Job) {
				t.Errorf("%s: the box left was asked for %+v", s.name, c.Job)
			}
		}
		if s.v.Screen != model.ScreenApp && s.v.Screen != model.ScreenLogs {
			continue
		}
		h.press(tcell.KeyLeft)
		back := len(h.fakes[0].Calls)
		for range 30 {
			h.now = h.now.Add(time.Second)
			h.press()
		}
		want = []model.Job{{Kind: model.KStatus, App: "blog"}}
		if s.v.Screen == model.ScreenLogs {
			want = []model.Job{{Kind: model.KLogs, App: "blog"}}
		}
		var at []time.Time
		for _, c := range h.fakes[0].Calls[back:] {
			if c.Job == want[0] {
				at = append(at, c.At)
			}
		}
		if len(at) < 30/int(model.FocusEvery/time.Second) {
			t.Errorf("%s: back on the box, %+v was read %d times in 30 s", s.name, want[0], len(at))
		}
	}
}

// kindOf is a read of one of the 13 kinds, and the screen that has the
// selected box make it.
type kindOf struct {
	j    model.Job
	open func(h *several)
	row  bool
}

func kinds13() []kindOf {
	blog := func(h *several) { h.press("2"); h.open(app("blog")) }
	return []kindOf{
		{model.Job{Kind: model.KWhoAmI}, func(*several) {}, true},
		{model.Job{Kind: model.KApps}, func(*several) {}, true},
		{model.Job{Kind: model.KBoxAlerts}, func(*several) {}, true},
		{model.Job{Kind: model.KStatus, App: "blog"}, blog, false},
		{model.Job{Kind: model.KAlerts, App: "blog"}, blog, false},
		{model.Job{Kind: model.KDeploy, App: "blog", Version: "e9a0b3f2c118"}, func(h *several) { blog(h); h.open(record("blog", "e9a0b3f2c118")) }, false},
		{model.Job{Kind: model.KBox}, func(h *several) { h.press("1") }, false},
		{model.Job{Kind: model.KBackups}, func(h *several) { h.press("4") }, false},
		{model.Job{Kind: model.KBoxRules}, func(h *several) { h.press("5") }, false},
		{model.Job{Kind: model.KRules, App: "hostile"}, func(h *several) { h.press("2"); h.open(app("hostile")); h.press("r") }, false},
		{model.Job{Kind: model.KSeries, App: "blog", Range: "1h"}, func(h *several) { blog(h); h.press("g") }, false},
		{model.Job{Kind: model.KBoxSeries, Range: "1h"}, func(h *several) { h.press("1", "g") }, false},
		{model.Job{Kind: model.KLogs, App: "blog"}, func(h *several) { blog(h); h.press("l") }, false},
	}
}

// due makes j the read b's engine takes next: every read due made, then
// j asked again.
func (h *several) due(b *box, j model.Job) {
	h.now = h.now.Add(10 * time.Second)
	h.press()
	h.now = h.now.Add(model.FocusEvery + time.Second)
	h.loop(func() { b.S.Engine.Again(h.now, j) })
}

// take takes j off b's engine, as drive does, the reads due before it
// made and applied: the context it is read in is returned.
func (h *several) take(b *box, j model.Job) context.Context {
	h.t.Helper()
	for range 20 {
		got, ok, _ := b.S.Engine.Take(h.now)
		if !ok {
			break
		}
		if got == j {
			ctx, cancel := context.WithCancel(context.Background())
			b.S.Engine.Started(cancel)
			return ctx
		}
		apply, err := b.S.Fetch(context.Background(), b.client, got)
		b.S.Engine.Done(got, h.now, err)
		h.on(func() { h.u.applied(b, apply) })
	}
	h.t.Fatalf("%v is not taken", j)
	return nil
}

// answer ends j's read on b as drive does: the engine records it, and
// the answer is applied with drive's follow-up.
func (h *several) answer(b *box, j model.Job, ctx context.Context) {
	apply, err := b.S.Fetch(ctx, b.client, j)
	b.S.Engine.Done(j, h.now, err)
	h.on(func() { h.u.applied(b, apply) })
}

// TestAnswerHeldForItsBox: each of the 13 read kinds of a box, at a move
// made before it is taken, while it is in flight and after it answered,
// the move away from the box that asked and toward it. A read in flight
// or answered is in the asking box's session afterwards, its context
// never cancelled; one not taken is asked after a move away only when
// it is a row read, and after a move toward always. While the box is
// not selected, its answer changes nothing drawn but the row. Then the
// signing hook's on and off and the tick across moves; and a stop,
// another key and a role taken away, for a box not selected, with the
// : line open on the box tab, the filter line on the apps list or the
// overlay open on the selected box: the line, the filter, the overlay,
// the tab and the notice stay as they were, and on arrival a stop's
// screen is laid and r asks that box alone.
func TestAnswerHeldForItsBox(t *testing.T) {
	t.Parallel()
	cases := 0
	for _, k := range kinds13() {
		for _, toward := range []bool{false, true} {
			for _, phase := range []string{"before", "in flight", "answered"} {
				cases++
				name := fmt.Sprintf("%v %s, the move %s", k.j, phase, map[bool]string{false: "away", true: "toward"}[toward])
				h := startBoxes(t, 80, 24, 2, twins)
				h.press()
				asker := h.box(0)
				k.open(h)
				if toward && !k.row {
					// Opened and, but for before, taken while selected.
					h.due(asker, k.j)
					var ctx context.Context
					if phase != "before" {
						ctx = h.take(asker, k.j)
					}
					if phase == "answered" {
						h.now = h.now.Add(time.Second)
						h.answer(asker, k.j, ctx)
					}
					h.press(tcell.KeyRight)
					h.held(name, asker, k, phase, ctx, true)
					continue
				}
				if toward {
					h.press(tcell.KeyRight)
				}
				h.due(asker, k.j)
				var ctx context.Context
				if phase != "before" {
					ctx = h.take(asker, k.j)
				}
				if phase == "answered" {
					h.now = h.now.Add(time.Second)
					h.answer(asker, k.j, ctx)
				}
				h.held(name, asker, k, phase, ctx, toward)
			}
		}
	}
	if cases != 78 {
		t.Fatalf("%d cases, want 78", cases)
	}
	hooksAcrossMoves(t)
	answersBehindTheLine(t)
}

// held makes the move (← when toward is the asker, else →) and checks
// what became of k's read.
func (h *several) held(name string, asker *box, k kindOf, phase string, ctx context.Context, toward bool) {
	t := h.t
	t.Helper()
	key := tcell.KeyRight
	if toward {
		key = tcell.KeyLeft
	}
	calls := len(asker.client.(*demo.Fake).Calls)
	h.press(key)
	if (h.u.front() == asker) != toward {
		t.Fatalf("%s: the move left box %d selected", name, h.at())
	}
	if ctx != nil && ctx.Err() != nil {
		t.Errorf("%s: the move cancelled the read in flight", name)
	}
	if phase == "in flight" {
		h.now = h.now.Add(time.Second)
		h.sync()
		before := withoutRow(h.screen())
		h.answer(asker, k.j, ctx)
		if !toward && withoutRow(h.screen()) != before {
			t.Errorf("%s: the answer of a box not selected changed the screen beyond its row:\n%s", name, h.screen())
		}
	}
	if phase != "before" {
		var at time.Time
		h.loop(func() { at = asker.S.ReadOf(k.j, h.now).At })
		if at.IsZero() || at.Before(h.now.Add(-time.Second)) {
			t.Errorf("%s: the answer is not in the asking box's session (read at %v, now %v)", name, at, h.now)
		}
		return
	}
	asked := slices.ContainsFunc(asker.client.(*demo.Fake).Calls[calls:], func(c demo.Call) bool { return c.Job == k.j })
	if want := toward || k.row; asked != want {
		t.Errorf("%s: asked after the move %v, want %v", name, asked, want)
	}
}

// hooksAcrossMoves: the signing hook's on and off, and the tick, each
// with a move between it and the one before, in both directions: the
// signing box alone is told, and every box gets the tick.
func hooksAcrossMoves(t *testing.T) {
	for _, from := range []int{0, 1} {
		h := startBoxes(t, 80, 24, 2, twins)
		h.press()
		if from == 1 {
			h.press(tcell.KeyRight)
		}
		signer, other := h.box(0), h.box(1)
		signs := h.u.signs(signer, h.clock)
		signing := func() (a, b bool) {
			h.loop(func() { a, b = signer.S.Signing, other.S.Signing })
			return a, b
		}
		signs(true)
		if a, b := signing(); !a || b {
			t.Errorf("from box %d, on: the signing box %v, the other %v", from, a, b)
		}
		h.press(tcell.KeyRight)
		signs(false)
		if a, b := signing(); a || b {
			t.Errorf("from box %d, off after a move: the signing box %v, the other %v", from, a, b)
		}
		h.press(tcell.KeyRight)
		h.u.tick(h.now)
		h.press(tcell.KeyRight)
		h.u.tick(h.now.Add(model.WakeAfter + time.Second))
		for i, b := range h.u.boxes {
			if !b.S.Engine.Woke(model.Job{Kind: model.KWhoAmI}) {
				t.Errorf("from box %d: box %d did not get the tick across a move", from, i)
			}
		}
	}
}

// answersBehindTheLine: a stop, another key and a role taken away, each
// for a box not selected while the : line, the filter or the overlay is
// open on the selected one, change none of them, nor the tab or the
// notice; arrived at, a stop's screen is laid, and r there asks that
// box alone.
func answersBehindTheLine(t *testing.T) {
	answers := []struct {
		name string
		set  func(f *demo.Fake)
		stop bool
	}{
		{"a stop", func(f *demo.Fake) {
			f.Set("whoami", &model.Failure{Kind: model.FailSignedOut, Message: "prod.example.com did not accept your key"})
		}, true},
		{"another key", func(f *demo.Fake) { f.Body("whoami.json", otherKey) }, true},
		{"a role taken away", func(f *demo.Fake) {
			f.Body("whoami.json", strings.Replace(strings.Replace(boxWhoami, "@BOX@", demo.ProdHost, 1), `{"role":"viewer","scope":"box"},`, "", 1))
		}, false},
	}
	opens := []struct {
		name string
		keys []any
		open func(u *UI) bool
	}{
		{"the : line", []any{"1", ":", "al"}, func(u *UI) bool { return u.promptMode == ':' && door.Typed(u.prompt) == "al" }},
		{"the filter", []any{"2", "/", "bl"}, func(u *UI) bool { return u.promptMode == '/' && u.front().filter == "bl" }},
		{"the overlay", []any{"1", "c"}, func(u *UI) bool { return u.overlay != 0 }},
	}
	for _, a := range answers {
		for _, o := range opens {
			h := startBoxes(t, 80, 24, 2, twins)
			h.press()
			h.press(o.keys...)
			var open bool
			h.loop(func() { open = o.open(h.u) })
			if !open {
				t.Fatalf("%s is not open", o.name)
			}
			state := func() string {
				var s string
				h.loop(func() {
					front, _ := h.u.row2.GetFrontPage()
					s = fmt.Sprintf("%v %d %q %s %q %q %v", h.u.tab, h.u.overlay, h.u.promptMode, front, door.Typed(h.u.prompt), h.u.front().filter, h.u.notice)
				})
				return s
			}
			before := state()
			other := h.box(1)
			a.set(h.fakes[1])
			h.now = h.now.Add(10 * time.Second)
			h.loop(func() { other.S.Engine.Again(h.now, model.Job{Kind: model.KWhoAmI}) })
			h.press()
			if up, _ := other.S.StopUp(); up != a.stop || !a.stop && other.S.Access() != model.AccessApps {
				t.Fatalf("%s: the other box took no answer: stop %v, %v", a.name, up, other.S.Access())
			}
			if got := state(); got != before {
				t.Errorf("%s with %s open: %s became %s", a.name, o.name, before, got)
			}
			if !a.stop {
				continue
			}
			h.press(tcell.KeyEscape, tcell.KeyEscape)
			h.typeIn(":box " + demo.ProdHost)
			if h.top().Screen != model.ScreenRefused {
				t.Fatalf("%s: arrived at, the box shows %v", a.name, h.top())
			}
			mine, its := len(h.fakes[0].Calls), len(h.fakes[1].Calls)
			h.press("r")
			if len(h.fakes[0].Calls) != mine || len(h.fakes[1].Calls) == its {
				t.Errorf("%s: r asked the box not selected %d times, the stopped one %d", a.name, len(h.fakes[0].Calls)-mine, len(h.fakes[1].Calls)-its)
			}
		}
	}
}

// TestArrivalOnShutTab: arrived at from the box tab, a box where the
// person views apps only, nothing, or not known brings the apps tab
// with its notice, and the tab stays apps on the way back; a box
// stopped before whoami answered, or about another key, shows its stop
// screen on apps with no notice, the first time and the second. A stop
// laid on two tabs goes from the other once r has an answer and that
// tab is shown.
func TestArrivalOnShutTab(t *testing.T) {
	t.Parallel()
	shut := []struct {
		name string
		set  func(f *demo.Fake)
		want model.Access
	}{
		{"apps only", func(f *demo.Fake) {
			f.Body("whoami.json", strings.Replace(strings.Replace(boxWhoami, "@BOX@", demo.ProdHost, 1), `{"role":"viewer","scope":"box"},`, "", 1))
		}, model.AccessApps},
		{"no role", func(f *demo.Fake) {
			f.Body("whoami.json", `{"name":"alice@example.com","key":"SHA256:SAMPLE0000000000000000000000000000000000000","roles":[],"box":"prod.example.com","version":"v0.7.0","protocol":1,"token_expires_at":"@9m"}`)
		}, model.AccessNone},
		{"not known", func(f *demo.Fake) {
			f.Set("whoami", &model.Failure{Kind: model.FailNoAnswer, Message: "prod.example.com did not answer"})
		}, model.AccessUnknown},
	}
	for _, c := range shut {
		h := startBoxes(t, 100, 30, 2, func(fbs []demo.FakeBox) { twins(fbs); c.set(fbs[1].Fake) })
		h.press()
		h.press("1", tcell.KeyRight)
		b := h.box(1)
		var want, got string
		h.loop(func() {
			if a := b.S.Access(); a != c.want {
				t.Fatalf("%s: the box's access is %v", c.name, a)
			}
			want = model.Notice(b.S.Access(), b.S.Who(), "1 box", "6 me").Text()
			got = h.u.notice.Text()
		})
		if h.tab() != model.ScreenApps || got != want {
			t.Errorf("%s: arrived on %v saying %q, want apps saying %q", c.name, h.tab(), got, want)
		}
		h.press(tcell.KeyLeft)
		if h.tab() != model.ScreenApps {
			t.Errorf("%s: back on the first box, the tab is %v", c.name, h.tab())
		}
	}
	for _, n := range []int{4, 8} {
		h := startBoxes(t, 100, 30, n, func(fbs []demo.FakeBox) { twins(fbs); fbs[1] = fbs[n-1] })
		h.press()
		for visit := 1; visit <= 2; visit++ {
			h.press("1", tcell.KeyRight)
			var notice model.Line
			h.loop(func() { notice = h.u.notice })
			if h.tab() != model.ScreenApps || h.top().Screen != model.ScreenRefused || notice != nil {
				t.Errorf("%s, visit %d: on %v, %v, saying %q", h.box(1).S.Host, visit, h.tab(), h.top(), notice.Text())
			}
			h.press(tcell.KeyLeft)
		}
	}

	h := startBoxes(t, 80, 24, 2, twins)
	h.press()
	fake := h.fakes[1]
	for _, k := range []string{"whoami", "apps", "box-alerts"} {
		fake.Set(k, &model.Failure{Kind: model.FailSignedOut, Message: "prod.example.com did not accept your key"})
	}
	h.now = h.now.Add(10 * time.Second)
	h.loop(func() { h.box(1).S.Engine.Again(h.now, model.Job{Kind: model.KWhoAmI}) })
	h.press()
	h.press("1", tcell.KeyRight)
	h.press(tcell.KeyLeft, "6")
	h.typeIn(":box " + demo.ProdHost)
	if h.tab() != model.ScreenMe || h.top().Screen != model.ScreenRefused {
		t.Fatalf("a stopped box arrived at on me: %v, %v", h.tab(), h.top())
	}
	for _, k := range []string{"whoami", "apps", "box-alerts"} {
		fake.Set(k, nil)
	}
	h.now = h.now.Add(model.RetryEvery)
	h.press("r")
	h.press("1")
	if h.tab() != model.ScreenBox || h.top().Screen == model.ScreenRefused {
		t.Errorf("after r and an answer, the box tab shows %v", h.stack())
	}
}

// TestOverlayOfTheBox: c and y on every view of the twins, opened on one
// box, closed, moved from and opened on the other, show what the other
// box's session makes of it now.
func TestOverlayOfTheBox(t *testing.T) {
	t.Parallel()
	h := startBoxes(t, 80, 24, 2, twins)
	h.press()
	for _, s := range twinScreens() {
		if s.v.Screen == model.ScreenHelp {
			continue
		}
		for _, mode := range []string{"c", "y"} {
			s.open(h)
			h.press(mode, tcell.KeyEscape, tcell.KeyRight)
			s.open(h)
			h.press(mode)
			var got, want string
			h.loop(func() {
				b, v := h.u.front(), h.u.top()
				tv := textView()
				door.SetText(tv, door.Lines(b.S.Overlay(v, mode == "y", h.u.w-2, door.Width, door.AsIs), false))
				got, want = h.u.over.GetText(true), tv.GetText(true)
			})
			if got != want {
				t.Errorf("%s, %s: the overlay shows\n%s\nwant\n%s", s.name, mode, got, want)
			}
			h.press(tcell.KeyEscape, tcell.KeyLeft)
		}
	}
}
