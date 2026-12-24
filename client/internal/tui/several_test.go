package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/smallhoursorg/motel/client/internal/tui/demo"
	"github.com/smallhoursorg/motel/client/internal/tui/door"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// several is a harness over the sample boxes of --demo-boxes.
type several struct {
	*harness
	fakes []*demo.Fake
}

// startBoxes is startAll with the first box then selected, on its apps
// tab, nothing read yet.
func startBoxes(t *testing.T, w, h, n int, setup func([]demo.FakeBox)) *several {
	t.Helper()
	sv := startAll(t, w, h, n, setup)
	sv.firstInFront()
	return sv
}

// firstInFront selects the first box of a run just opened, on its apps
// tab.
func (h *harness) firstInFront() {
	h.on(func() {
		// A size toBox takes, whatever the window's; the frame sets it back.
		h.u.w, h.u.h = 80, 24
		h.u.toBox(0)
		h.u.notice, h.u.tab = nil, model.ScreenApps
		h.u.show()
	})
}

// startAll opens the TUI at w x h over the first n sample boxes
// (demo.Boxes), after setup has had its say on them, as a run of several
// opens: on the list of boxes, nothing read yet. Each key's reads are
// every box's, each answer applied as drive applies it (UI.applied).
func startAll(t *testing.T, w, h, n int, setup func([]demo.FakeBox)) *several {
	t.Helper()
	return startOver(t, w, h, func(now func() time.Time) []demo.FakeBox {
		fbs := demo.Boxes(now, n)
		if setup != nil {
			setup(fbs)
		}
		return fbs
	})
}

// startOver is startAll over the boxes made gives for the run's clock.
func startOver(t *testing.T, w, h int, made func(now func() time.Time) []demo.FakeBox) *several {
	t.Helper()
	hs := &harness{t: t, now: t0, stuck: make(chan struct{})}
	hs.clock = fixedClock{&hs.now}
	fbs := made(hs.clock.Now)
	sv := &several{harness: hs}
	var o Options
	for i, fb := range fbs {
		s := &model.Session{Host: fb.Host, Version: "v0.7.0", Key: demo.Key, Now: hs.clock.Now, Engine: model.NewEngine(t0),
			TokenExpires: func() time.Time { return t0.Add(9 * time.Minute) }}
		sv.fakes = append(sv.fakes, fb.Fake)
		if i == 0 {
			o.Session, o.Client = s, fb.Fake
			hs.s, hs.fake = s, fb.Fake
			continue
		}
		o.More = append(o.More, Box{Session: s, Client: fb.Fake})
	}
	hs.every = sv.readsAll
	hs.scr = &beeps{sizedSim: sizedSim{tcell.NewSimulationScreen("UTF-8"), w, h}}
	hs.u = newUI(boxesOf(o), false, model.View{Screen: model.ScreenApps})
	hs.u.App.SetScreen(hs.scr)
	done := make(chan struct{})
	hs.done = done
	go func() { defer close(done); _ = hs.u.App.Run(); close(hs.u.ended) }()
	t.Cleanup(func() {
		hs.u.App.QueueEvent(tcell.NewEventKey(tcell.KeyCtrlC, 0, tcell.ModNone))
		select {
		case <-done:
		case <-hs.stuck:
		}
	})
	hs.sync()
	return sv
}

// readsAll makes every read each box's engine would make now, a box at
// a time, as each box's drive would: the engine records it, then the
// answer is applied with the follow-up drive runs. One frame is drawn
// after the last, where reads takes one for each.
func (h *several) readsAll(frames bool) {
	for range 200 {
		took := false
		for _, b := range h.u.boxes {
			j, ok, _ := b.S.Engine.Take(h.now)
			if !ok {
				continue
			}
			took = true
			apply, err := b.S.Fetch(context.Background(), b.client, j)
			b.S.Engine.Done(j, h.now, err)
			h.loop(func() { h.u.applied(b, apply) })
		}
		if !took {
			break
		}
	}
	if frames {
		h.sync()
	}
}

// box is the run's box i.
func (h *several) box(i int) *box { return h.u.boxes[i] }

// at is the index of the selected box.
func (h *several) at() int {
	var at int
	h.loop(func() { at = h.u.at })
	return at
}

// rowLine is the row of boxes as drawn: the screen's second row.
func (h *several) rowLine() string { return strings.Split(h.screen(), "\n")[1] }

// goldenSizes are the sizes TestRowGoldens draws each frame at.
var goldenSizes = [][2]int{{60, 16}, {80, 24}, {100, 30}, {120, 40}}

// TestAppsMarkTheRow: with the first box in front from the start and no
// key pressed again, the row draws each box's mark by its list of apps
// through a pause: a failed deploy, and one on its way that begins ten
// minutes in, in the cells the terminal gives them, with every name where
// it was. The list of the box in front is read each minute then, as who
// am I says, and a run of one box reads none, as before.
func TestAppsMarkTheRow(t *testing.T) {
	t.Parallel()
	apps := func(summary string) string {
		return `{"apps":[{"name":"blog","summary":{"phase":"idle","running":true,"current_version":"v1",` + summary + `}}]}`
	}
	well, failed, moving := apps(`"newest_deploy":{"version":"v1","status":"succeeded"}`), apps(`"newest_deploy":{"version":"v2","status":"failed"}`), apps(`"deploying":"v2"`)
	h := startBoxes(t, 60, 16, 3, func(fbs []demo.FakeBox) {
		for i, list := range []string{well, failed, well} {
			fbs[i].Fake.Body("box-alerts.json", boxAlerts())
			fbs[i].Fake.Body("apps.json", list)
		}
		fbs[2].Fake.Body("whoami.json", `{"name":"lee@example.net","key":"SHA256:SAMPLE0000000000000000000000000000000000000","roles":[{"role":"viewer","scope":"box"}],"box":"shop.example.com","version":"v0.8.2","protocol":1,"token_expires_at":"@9m"}`)
	})
	h.pump()
	hold := func(when, want string) {
		t.Helper()
		if got := h.rowLine(); got != want {
			t.Errorf("%s the row is\n%q, want\n%q", when, got, want)
		}
	}
	hold("at the start", "all [dev]    prod ▲  shop                             ←→ box")
	h.on(func() { h.s.TokenExpires = func() time.Time { return h.now.Add(9 * time.Minute) } })
	if !slices.ContainsFunc(h.s.MeView(h.now), func(l model.Line) bool {
		return strings.TrimSpace(l.Text()) == "signed again a minute before it ends; after ten idle minutes only who you are, the list of apps and the alerts are read, soon each at most once a minute, and it is signed for them"
	}) {
		t.Error("who am I does not say a pause reads the list")
	}
	h.away(model.Idle + 30*time.Second)
	hold("in the pause", "all [dev]    prod ▲  shop                             ←→ box")
	h.fakes[0].Body("apps.json", moving)
	h.fakes[2].Body("apps.json", moving)
	h.away(model.AppsEvery + time.Second)
	hold("with two deploys on their way", "all [dev] ⟳  prod ▲  shop ⟳                           ←→ box")

	one := start(t, 60, 16, nil)
	one.away(model.Idle + 90*time.Second)
	if at := one.s.List.At; at.After(t0.Add(model.Idle)) {
		t.Errorf("a run of one box read its list %s into the pause", at.Sub(t0.Add(model.Idle)))
	}
}

// TestRowGoldens: the frames of runs of 2, 3, 6 and 9 sample boxes,
// at 60x16, 80x24, 100x30 and 120x40, through spec 5.3's rows, on the
// list of boxes: the start, with no box answered; every box answered once (a stop, a box
// not found, a warning and alerts firing); a box not found at its
// third miss; a new alert on a box, its mark reversed and
// the run's bell taken; then → to each box in turn, so the 9 boxes
// arrive at each row of spec 2.8 (not found, refused, a certificate,
// another box, something that is not motel) with its row mark and its
// title.
func TestRowGoldens(t *testing.T) {
	t.Parallel()
	for _, n := range []int{2, 3, 6, 9} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			var whats []string
			frames := map[string][]string{}
			for _, sz := range goldenSizes {
				h := startAll(t, sz[0], sz[1], n, nil)
				snap := func(what string) {
					if len(frames[what]) == 0 {
						whats = append(whats, what)
					}
					frames[what] = append(frames[what], fmt.Sprintf("== %s, %dx%d\n%s", what, sz[0], sz[1], h.screen()))
				}
				snap("start: no box has answered")
				h.press()
				snap("every box has answered once")
				if n >= 5 {
					old := h.box(4)
					for range 10 {
						if old.st.Link == model.LinkUnheardSilent {
							break
						}
						h.now = h.now.Add(30 * time.Second)
						h.press()
					}
					if old.st.Link != model.LinkUnheardSilent {
						t.Fatalf("old.example.com is %v, not silent", old.st.Link)
					}
					snap("old.example.com is not found at its third read")
				}
				prod := h.box(1)
				h.fakes[1].Arrive(0)
				h.now = h.now.Add(model.PausedWatchEvery)
				h.press()
				if !prod.st.Loud {
					t.Fatalf("prod.example.com's new alert is not new: %+v", prod.st)
				}
				if !prod.S.RangAt(h.now).Equal(h.now) {
					t.Error("the run's bell was not taken for a new alert on a box not selected")
				}
				snap("a new alert on prod.example.com")
				h.assertLoudOnRow("prod")
				for i := range n {
					h.press(tcell.KeyRight)
					snap("→ to " + h.box(i).S.Host)
				}
			}
			var out strings.Builder
			for _, w := range whats {
				out.WriteString(strings.Join(frames[w], ""))
			}
			golden(t, fmt.Sprintf("boxes-%d", n), out.String())
		})
	}
}

// TestTenthBoxNotSigned: the tenth sample box reaches spec 5.3's row
// "a box's signature failed": ✖ on the row while another box is
// selected, and on arrival NOT SIGNED on the title's right side, with
// the stop screen naming the key.
func TestTenthBoxNotSigned(t *testing.T) {
	t.Parallel()
	h := startBoxes(t, 80, 24, 10, nil)
	h.press()
	edge := h.box(9)
	if edge.S.Host != demo.EdgeHost || edge.st.Link != model.LinkNotSigned || edge.st.Row() != model.RowBroken {
		t.Fatalf("the tenth box: %s, %v, %v; want %s, LinkNotSigned, RowBroken", edge.S.Host, edge.st.Link, edge.st.Row(), demo.EdgeHost)
	}
	for range 9 {
		h.press(tcell.KeyRight)
	}
	scr := h.screen()
	lines := strings.Split(scr, "\n")
	if h.at() != 9 || !strings.HasSuffix(strings.TrimRight(lines[0], " "), "NOT SIGNED: r signs again") ||
		!strings.Contains(lines[1], "[edge] ✖") || !strings.Contains(scr, demo.Key.Shown+" did not sign within 60 s") {
		t.Errorf("arrived at the tenth box:\n%s", scr)
	}
}

// assertLoudOnRow fails unless the mark after name on the row is drawn
// reversed.
func (h *several) assertLoudOnRow(name string) {
	h.t.Helper()
	if !h.loudOnRow(name) {
		h.t.Errorf("%s's mark on the row is not reversed:\n%s", name, h.rowLine())
	}
}

// loudOnRow says whether the mark after name on the row is reversed.
func (h *several) loudOnRow(name string) bool {
	var ok bool
	h.loop(func() {
		scr := h.scr.(*beeps)
		cells, w, _ := scr.GetContents()
		row := cells[w : 2*w]
		var text []rune
		for _, c := range row {
			text = append(text, c.Runes...)
		}
		at := strings.Index(string(text), name)
		if at < 0 {
			return
		}
		at = len([]rune(string(text)[:at]))
		for text[at] != ' ' {
			at++
		}
		mark := row[at+1]
		_, _, attr := mark.Style.Decompose()
		ok = attr&tcell.AttrReverse != 0
	})
	return ok
}

// TestTooSmallMovesNoBox: below the smallest window, where the row is
// not drawn, ←, →, :box and :all typed blind leave the selected stop as it
// was, and so does enter on the list; at the smallest window each moves
// it. Made too small with all in
// front, and with a box, on a tab with help open, none changes the stop,
// the tab or a stack; nor, with a cursor on the list, does enter, and
// the cursor is on its box once the window is as it was.
func TestTooSmallMovesNoBox(t *testing.T) {
	t.Parallel()
	for _, sz := range [][2]int{{59, 16}, {60, 15}, {60, 16}} {
		h := startBoxes(t, sz[0], sz[1], 6, nil)
		h.press()
		fits := sz == [2]int{60, 16}
		for _, c := range []struct {
			keys []any
			want int
		}{
			{[]any{tcell.KeyRight}, 1},
			{[]any{tcell.KeyLeft}, 0},
			{[]any{tcell.KeyLeft}, -1},
			{[]any{tcell.KeyLeft}, 5},
			{[]any{":all", tcell.KeyEnter}, -1},
			{[]any{tcell.KeyRight}, 0},
			{[]any{":all", tcell.KeyEnter, tcell.KeyDown, tcell.KeyDown, tcell.KeyEnter}, 1},
			{[]any{":box all", tcell.KeyEnter}, -1},
			{[]any{":box legacy", tcell.KeyEnter}, 5},
			{[]any{":box prod", tcell.KeyEnter}, 1},
		} {
			before := h.at()
			h.press(c.keys...)
			want := before
			if fits {
				want = c.want
			}
			if got := h.at(); got != want {
				t.Errorf("%dx%d: %v moved the selection from %d to %d, want %d", sz[0], sz[1], c.keys, before, got, want)
			}
		}
		if scr := h.screen(); !fits && !strings.HasPrefix(scr, "window too small") {
			t.Errorf("%dx%d draws:\n%s", sz[0], sz[1], scr)
		}
	}
	for _, to := range []tcell.Key{tcell.KeyLeft, tcell.KeyRight} {
		h := startBoxes(t, 60, 16, 3, nil)
		h.press()
		h.press(to, "2", "?")
		stop := h.at()
		h.on(func() { h.scr.(*beeps).SetSize(59, 16) })
		run := h.runState()
		moves := [][]any{{tcell.KeyLeft}, {tcell.KeyRight}, {":all", tcell.KeyEnter}, {":box all", tcell.KeyEnter}, {":box dev", tcell.KeyEnter}}
		if stop == -1 {
			moves = append(moves, []any{":box", tcell.KeyEnter})
		}
		for _, c := range moves {
			h.press(c...)
			h.loop(func() { door.SetInput(h.u.prompt, ""); h.u.promptMode = 0 })
			if got := h.runState(); got != run || h.top().Screen != model.ScreenHelp {
				t.Errorf("too small at stop %d, %v changed the run:\n%s\n%s", stop, c, run, got)
			}
		}
	}
	h := startAll(t, 60, 16, 3, nil)
	h.press()
	h.press(tcell.KeyDown, tcell.KeyDown)
	h.on(func() { h.scr.(*beeps).SetSize(60, 15) })
	run := h.runState()
	if h.press(tcell.KeyEnter); h.runState() != run {
		t.Errorf("too small, enter on the list changed the run:\n%s\n%s", run, h.runState())
	}
	h.on(func() { h.scr.(*beeps).SetSize(60, 16) })
	if got := h.picked(); got != demo.DevHost {
		t.Errorf("the window as it was, the cursor is on %q, want the second row's box, %s", got, demo.DevHost)
	}
}

// TestBackAfterSilence: a box not selected that answered, then missed
// reads until silent, then answers again, is back from the frame that
// first sees its answer: selected within 5 s of it, its title says
// back; selected later, its own state.
func TestBackAfterSilence(t *testing.T) {
	t.Parallel()
	for _, after := range []time.Duration{4 * time.Second, 6 * time.Second} {
		h := startBoxes(t, 100, 30, 2, nil)
		h.press()
		prod, fake := h.box(1), h.fakes[1]
		down := &model.Failure{Kind: model.FailNoAnswer, Message: "prod.example.com did not answer"}
		for _, k := range []string{"whoami", "apps", "box-alerts"} {
			fake.Set(k, down)
		}
		for i := 0; prod.st.Link != model.LinkSilent; i++ {
			if i == 20 {
				t.Fatalf("prod.example.com is %v, not silent", prod.st.Link)
			}
			h.now = h.now.Add(30 * time.Second)
			h.press()
		}
		for _, k := range []string{"whoami", "apps", "box-alerts"} {
			fake.Set(k, nil)
		}
		for i := 0; prod.st.Link == model.LinkSilent; i++ {
			if i == 300 {
				t.Fatal("prod.example.com did not answer again")
			}
			h.now = h.now.Add(time.Second)
			h.press()
		}
		if prod.st.Link != model.LinkBack {
			t.Fatalf("prod.example.com answered again and is %v, not back", prod.st.Link)
		}
		h.now = h.now.Add(after)
		h.press(tcell.KeyRight)
		title := strings.Split(h.screen(), "\n")[0]
		if back := strings.Contains(title, "back · "); back != (after < 5*time.Second) {
			t.Errorf("selected %v after it answered again, its title reads %q", after, title)
		}
	}
}

// TestSmallestWindowSeveral: at 60x16 with six boxes every screen of a
// box draws the row, the tab row, the title's right side and the footer
// whole (all's screens are in TestAllGoldens at that size); the logs and
// both metrics pages are laid in the rows the page is drawn in; an app's
// details leave the deploys table the rows it has with one box; the stop
// help drawn names ← → and says the box's reads are stopped; an overlay
// leaves the title, the row, the tab row and the crumb in sight. 59x16
// and 60x15 draw the too-small words.
func TestSmallestWindowSeveral(t *testing.T) {
	t.Parallel()
	one := start(t, 60, 16, nil)
	one.open(app("blog"))
	var oneRows int
	one.loop(func() { _, _, _, oneRows = one.u.deploys.GetRect() })

	stop := func(h *several) { h.typeIn(":box staging") }
	for _, c := range []struct {
		name string
		then func(h *several)
		want model.Screen
	}{
		{"apps", func(*several) {}, model.ScreenApps},
		{"an app", func(h *several) { h.open(app("blog")) }, model.ScreenApp},
		{"a record", func(h *several) { h.open(record("blog", "e9a0b3f2c118")) }, model.ScreenRecord},
		{"who am I", func(h *several) { h.press("6") }, model.ScreenMe},
		{"the box", func(h *several) { h.press("1") }, model.ScreenBox},
		{"backups", func(h *several) { h.press("4") }, model.ScreenBackups},
		{"alerts", func(h *several) { h.press("3") }, model.ScreenAlerts},
		{"rules", func(h *several) { h.press("5") }, model.ScreenRules},
		{"an app's rules", func(h *several) { h.open(app("hostile")); h.press("r") }, model.ScreenAppRules},
		{"an app's metrics", func(h *several) { h.open(app("blog")); h.press("g") }, model.ScreenMetrics},
		{"the box's metrics", func(h *several) { h.press("1", "g") }, model.ScreenBoxMetrics},
		{"logs", func(h *several) { h.open(app("blog")); h.press("l") }, model.ScreenLogs},
		{"help", func(h *several) { h.press("?") }, model.ScreenHelp},
		{"a stop", stop, model.ScreenRefused},
		{"help over a stop", func(h *several) { stop(h); h.press("?") }, model.ScreenStopHelp},
	} {
		h := startBoxes(t, 60, 16, 6, nil)
		h.press(tcell.KeyRight)
		c.then(h)
		if got := h.top().Screen; got != c.want {
			t.Fatalf("%s: on %v, want %v", c.name, got, c.want)
		}
		rows := strings.Split(h.screen(), "\n")
		var want []string
		h.loop(func() {
			b := h.u.front()
			_, right := b.S.TitleFit(b.st, nil, 60, door.Width)
			want = []string{right.Text(), h.u.boxRow().Text(), h.u.tabRow(b.st).Text()}
		})
		if !strings.HasSuffix(rows[0], want[0]) || rows[1] != strings.TrimRight(want[1], " ") || rows[2] != strings.TrimRight(want[2], " ") {
			t.Errorf("%s: the title's right side, the row or the tab row is cut:\n%s\nwant %q", c.name, strings.Join(rows[:3], "\n"), want)
		}
		if !strings.HasSuffix(rows[1], "←→ box") || !strings.Contains(rows[1], "[") {
			t.Errorf("%s: the row is not whole: %q", c.name, rows[1])
		}
		if foot := rows[15]; c.want != model.ScreenLogs && !strings.HasSuffix(foot, "q quit") && !strings.HasSuffix(foot, "? more") {
			t.Errorf("%s: the footer is cut: %q", c.name, foot)
		}
		if c.want == model.ScreenLogs || c.want == model.ScreenMetrics || c.want == model.ScreenBoxMetrics {
			var got, want string
			h.loop(func() {
				_, _, _, height := h.u.page.GetRect()
				b, v, tv := h.u.front().S, h.u.top(), textView()
				lines := map[model.Screen][]model.Line{
					model.ScreenLogs:       b.LogsViewFit(v.App, h.now, 60, height, door.Width, h.u.wrap),
					model.ScreenMetrics:    b.MetricsViewFit(v.App, v.Range, h.now, 60, height, door.Width),
					model.ScreenBoxMetrics: b.BoxMetricsViewFit(v.Range, h.now, 60, height, door.Width),
				}[c.want]
				door.SetText(tv, door.Lines(lines, false))
				got, want = h.u.page.GetText(true), tv.GetText(true)
			})
			if got != want {
				t.Errorf("%s: the page is not laid for the rows it is drawn in:\n%s\nwant\n%s", c.name, got, want)
			}
		}
		if c.want == model.ScreenStopHelp {
			var page string
			h.loop(func() { page = strings.Join(strings.Fields(h.u.page.GetText(true)), " ") })
			if !strings.Contains(page, "← → the stop before, the stop after") || !strings.Contains(page, "Every read of this box is stopped") || !strings.Contains(page, "← and → leave this box.") {
				t.Errorf("the stop help drawn with several boxes:\n%s", page)
			}
		}
		if c.want == model.ScreenApp {
			var got int
			h.loop(func() { _, _, _, got = h.u.deploys.GetRect() })
			if got != oneRows {
				t.Errorf("the deploys table has %d rows at 60x16 with six boxes, %d with one", got, oneRows)
			}
		}
		if c.want == model.ScreenApps || c.want == model.ScreenRecord {
			h.press("c")
			over := strings.Split(h.screen(), "\n")
			if strings.Join(over[:4], "\n") != strings.Join(rows[:4], "\n") || !strings.HasPrefix(over[4], "╔") {
				t.Errorf("%s: the overlay does not leave the title, the row, the tab row and the crumb in sight:\n%s", c.name, strings.Join(over[:6], "\n"))
			}
		}
	}
	for _, sz := range [][2]int{{59, 16}, {60, 15}} {
		h := startBoxes(t, sz[0], sz[1], 6, nil)
		h.press()
		if scr := h.screen(); !strings.HasPrefix(scr, "window too small: the screen needs 60x16, this one is "+fmt.Sprintf("%dx%d", sz[0], sz[1])) {
			t.Errorf("%dx%d draws:\n%s", sz[0], sz[1], scr)
		}
	}
}

// withoutRow is a screen of several boxes with its row of boxes left
// out: what an answer of a box not selected must not change.
func withoutRow(screen string) string {
	l := strings.Split(screen, "\n")
	return strings.Join(append(l[:1:1], l[2:]...), "\n")
}

// typeIn is press for a line typed and entered: every rune and the
// enter in one turn of the event loop, then the reads and one frame.
func (h *several) typeIn(line string) {
	var ps []probe
	for _, r := range line {
		ps = append(ps, probe{key: string(r)})
	}
	h.pressAll(append(ps, probe{key: tcell.KeyEnter}))
}

// bellRun is two twins with the bell on, a frame a second and no key:
// step draws a frame and returns the bells taken so far, and each box's
// last.
func bellRun(t *testing.T) (h *several, step func() ([]time.Time, [2]time.Time)) {
	h = startBoxes(t, 80, 24, 2, twins)
	h.loop(func() { h.u.Bell = true })
	h.press()
	var bells []time.Time
	var last [2]time.Time
	return h, func() ([]time.Time, [2]time.Time) {
		h.now = h.now.Add(time.Second)
		h.press()
		h.loop(func() {
			for i, b := range h.u.boxes {
				if at := b.S.RangAt(h.now); !at.Equal(last[i]) {
					last[i] = at
					if len(bells) == 0 || !bells[len(bells)-1].Equal(at) {
						bells = append(bells, at)
					}
				}
			}
		})
		return bells, last
	}
}

// TestOneBellForTheRunDrawn: two boxes owed a bell at one frame ring
// once, at the first frame after the run's floor, which runs from the
// last bell of either box: with a frame a second and no key, a new
// alert on one box takes the bell; a second alert on it and a first on
// the other, both inside the floor, take one bell together when the
// floor ends, and none rings between. The same with the box not
// selected ringing first: the selected box, owed ten seconds later, is
// held to the floor's end. The terminal's bell rings once for each.
func TestOneBellForTheRunDrawn(t *testing.T) {
	t.Parallel()
	rung := func(h *several, bells []time.Time) {
		var rang int
		h.loop(func() { rang = h.scr.(*beeps).n })
		if rang != len(bells) {
			t.Errorf("the terminal's bell rang %d times for %d bells", rang, len(bells))
		}
	}
	h, step := bellRun(t)
	h.fakes[0].Arrive(0)
	var bells []time.Time
	var last [2]time.Time
	for range 20 {
		bells, _ = step()
	}
	if len(bells) != 1 {
		t.Fatalf("the first alert took %d bells: %v", len(bells), bells)
	}
	h.fakes[0].Arrive(1)
	h.fakes[1].Arrive(0)
	for range 240 {
		bells, last = step()
	}
	if len(bells) != 2 || bells[1].Sub(bells[0]) < model.RingFloor || !last[0].Equal(last[1]) {
		t.Errorf("two boxes owed inside the floor rang at %v (box 0 last at %v, box 1 at %v), want once, a floor or more after %v", bells, last[0], last[1], bells[0])
	}
	rung(h, bells)

	h, step = bellRun(t)
	h.fakes[1].Arrive(0)
	for range 130 {
		if bells, _ = step(); len(bells) == 1 {
			break
		}
	}
	if len(bells) != 1 {
		t.Fatalf("the first alert, on the box not selected, took %d bells: %v", len(bells), bells)
	}
	for range 10 {
		step()
	}
	h.fakes[0].Arrive(0)
	for range 180 {
		bells, last = step()
	}
	if len(bells) != 2 || bells[1].Sub(bells[0]) < model.RingFloor || !last[0].Equal(bells[1]) {
		t.Errorf("the selected box, owed inside the floor of the other's bell, rang at %v (box 0 last at %v), want once, a floor or more after %v", bells, last[0], bells[0])
	}
	rung(h, bells)
}

// TestHooksOfEachBox: each box of a run has the signing hook and the
// resign its Options gave: the first box Options' own, each of More
// its entry's.
func TestHooksOfEachBox(t *testing.T) {
	t.Parallel()
	var signed, resigned []int
	signing := func(i int) func(func(bool)) { return func(func(bool)) { signed = append(signed, i) } }
	resign := func(i int) func() { return func() { resigned = append(resigned, i) } }
	o := Options{Session: &model.Session{}, Signing: signing(0), Resign: resign(0)}
	for i := 1; i < 3; i++ {
		o.More = append(o.More, Box{Session: &model.Session{}, Signing: signing(i), Resign: resign(i)})
	}
	for _, b := range boxesOf(o) {
		b.signing(func(bool) {})
		b.Resign()
	}
	if want := []int{0, 1, 2}; !slices.Equal(signed, want) || !slices.Equal(resigned, want) {
		t.Errorf("the boxes' signing hooks are %v and their resigns %v, want %v", signed, resigned, want)
	}
}

// titled is a simulation screen that keeps its top line as each frame
// shows it, for a test with no way onto the event loop.
type titled struct {
	sizedSim
	mu  sync.Mutex
	top string
}

func (s *titled) Show() {
	s.sizedSim.Show()
	top := strings.Split(dump(&s.sizedSim), "\n")[0]
	s.mu.Lock()
	s.top = top
	s.mu.Unlock()
}

// TestRunGivesEachBoxItsSigns: in a run Run made of two boxes, each
// box's signing hook is given what tells that box: the other box's
// note puts the prompt naming it on the first box's title, and on its
// own once it is selected; its off takes it away; the first box's note
// names the first box.
func TestRunGivesEachBoxItsSigns(t *testing.T) { //nolint:paralleltest // drives the real Run, whose own goroutines read and draw
	now := t0
	clock := fixedClock{&now}
	scr := &titled{sizedSim: sizedSim{tcell.NewSimulationScreen("UTF-8"), 100, 30}}
	notes := [2]chan func(bool){make(chan func(bool), 1), make(chan func(bool), 1)}
	var o Options
	for i, fb := range demo.Boxes(clock.Now, 2) {
		s := &model.Session{Host: fb.Host, Version: "v0.7.0", Key: demo.Key, Now: clock.Now, Engine: model.NewEngine(t0),
			TokenExpires: func() time.Time { return t0.Add(9 * time.Minute) }}
		s.Key.Hardware = true
		hook := func(note func(bool)) {
			if note != nil {
				notes[i] <- note
			}
		}
		if i == 0 {
			o = Options{Session: s, Client: fb.Fake, Clock: clock, Screen: scr, Signing: hook}
			continue
		}
		o.More = append(o.More, Box{Session: s, Client: fb.Fake, Signing: hook})
	}
	start := Prime(context.Background(), o)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { _, err := Run(ctx, o, start); done <- err }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run ended with %v", err)
		}
	}()
	var note [2]func(bool)
	for i := range note {
		select {
		case note[i] = <-notes[i]:
		case <-time.After(10 * time.Second):
			t.Fatalf("box %d's signing hook was given nothing in 10 s", i)
		}
	}
	title := func(want string, host string, prompt string) {
		t.Helper()
		var l string
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			scr.mu.Lock()
			l = scr.top
			scr.mu.Unlock()
			if strings.Contains(l, host) && (prompt == "" && !strings.Contains(l, "TOUCH YOUR KEY") || prompt != "" && strings.HasSuffix(l, prompt)) {
				return
			}
		}
		t.Fatalf("%s: the title is %q", want, l)
	}
	scr.InjectKey(tcell.KeyRight, 0, tcell.ModNone)
	note[1](true)
	title("the first box, after the other box's note", demo.DevHost, "TOUCH YOUR KEY to sign for prod")
	scr.InjectKey(tcell.KeyRight, 0, tcell.ModNone)
	title("the other box, after its note", demo.ProdHost, "TOUCH YOUR KEY to sign for prod")
	note[1](false)
	title("the other box, after its off", demo.ProdHost, "")
	scr.InjectKey(tcell.KeyLeft, 0, tcell.ModNone)
	title("the first box, back from the other", demo.DevHost, "")
	note[0](true)
	title("the first box, after its note", demo.DevHost, "TOUCH YOUR KEY to sign for dev")
}
