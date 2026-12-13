package tui

import (
	"context"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/smallhoursorg/motel/client/internal/tui/demo"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

var update = flag.Bool("update", false, "rewrite the golden files")

// t0 is the tests' clock: it does not move unless a test moves it.
var t0 = time.Date(2026, 11, 15, 14, 12, 40, 0, time.UTC)

type fixedClock struct{ t *time.Time }

func (c fixedClock) Now() time.Time                       { return *c.t }
func (c fixedClock) After(time.Duration) <-chan time.Time { return nil }

// harness is a UI on a simulation screen, its event loop in a
// goroutine, driven only by press and pump: no engine runs on its own,
// so every frame is the same on every run.
type harness struct {
	t     *testing.T
	u     *UI
	scr   tcell.Screen
	fake  *demo.Fake
	s     *model.Session
	now   time.Time
	clock fixedClock
	// done is closed when the event loop has ended.
	done chan struct{}
	// stuck is closed when the event loop did not come back from a key
	// (within): the cleanup then does not wait for it to end.
	stuck chan struct{}
}

// start opens the TUI on the fixtures at w x h, after setup has had
// its say on the fake, and each of with on the session, and reads
// every app's status first.
func start(t *testing.T, w, h int, setup func(*demo.Fake), with ...func(*model.Session)) *harness {
	t.Helper()
	return startOn(t, &sizedSim{tcell.NewSimulationScreen("UTF-8"), w, h}, setup, with...)
}

// startOn is start on a screen of the test's own.
func startOn(t *testing.T, scr tcell.Screen, setup func(*demo.Fake), with ...func(*model.Session)) *harness {
	t.Helper()
	return startFrom(t, scr, setup, nil, with...)
}

// startFrom is startOn opening on at, where it is not nil, in place of
// the view Prime chooses: what the client's own tests start New on.
func startFrom(t *testing.T, scr tcell.Screen, setup func(*demo.Fake), at *model.View, with ...func(*model.Session)) *harness {
	t.Helper()
	hs := &harness{t: t, now: t0, stuck: make(chan struct{})}
	hs.clock = fixedClock{&hs.now}
	hs.fake = &demo.Fake{Now: hs.clock.Now}
	if setup != nil {
		setup(hs.fake)
	}
	s := &model.Session{Host: demo.Host, Version: "v0.7.0", Key: demo.Key, Now: hs.clock.Now, Engine: model.NewEngine(t0),
		TokenExpires: func() time.Time { return t0.Add(9 * time.Minute) }}
	for _, f := range with {
		f(s)
	}
	hs.s = s
	hs.run(scr, Options{Session: s, Client: hs.fake, Clock: hs.clock}, at)
	return hs
}

// testBox is a box of a run of several in a test: its host, the fake it
// is read with, and its Resign, when not nil.
type testBox struct {
	host   string
	fake   *demo.Fake
	resign func()
}

// startBoxes is start at w x h on a run of several boxes, each read with
// its own fake, all in front: the harness's fake and session are the
// first's.
func startBoxes(t *testing.T, w, h int, boxes ...testBox) *harness {
	t.Helper()
	return startBoxesOn(t, &sizedSim{tcell.NewSimulationScreen("UTF-8"), w, h}, boxes...)
}

// first is → from all, where a run of several boxes opens: the first
// box in front, where a test of one box's screens in such a run starts.
func (h *harness) first() *harness {
	h.t.Helper()
	h.within(tcell.KeyRight)
	return h
}

// startBoxesOn is startBoxes on a screen of the test's own.
func startBoxesOn(t *testing.T, scr tcell.Screen, boxes ...testBox) *harness {
	t.Helper()
	hs := &harness{t: t, now: t0, stuck: make(chan struct{})}
	hs.clock = fixedClock{&hs.now}
	o := Options{Clock: hs.clock}
	for i, b := range boxes {
		if b.fake.Now == nil {
			b.fake.Now = hs.clock.Now
		}
		s := &model.Session{Host: b.host, Version: "v0.7.0", Key: demo.Key, Now: hs.clock.Now, Engine: model.NewEngine(t0),
			TokenExpires: func() time.Time { return t0.Add(9 * time.Minute) }}
		if i == 0 {
			hs.s, hs.fake, o.Session, o.Client, o.Resign = s, b.fake, s, b.fake, b.resign
			continue
		}
		o.More = append(o.More, Box{Session: s, Client: b.fake, Resign: b.resign})
	}
	hs.run(scr, o, nil)
	return hs
}

// run primes o's boxes, opens the screens of them on scr, at at when it
// is not nil, and starts the event loop. A run of several boxes reads
// none before the screen opens (Prime), and every box as it opens.
func (hs *harness) run(scr tcell.Screen, o Options, at *model.View) {
	t := hs.t
	t.Helper()
	v := Prime(context.Background(), o)
	if at != nil {
		v = *at
	}
	if len(o.More) == 0 {
		hs.pump()
	}
	hs.scr = scr
	hs.u = newUI(boxesOf(o), false, v)
	hs.u.App.SetScreen(hs.scr)
	_, onTTY := scr.Tty()
	if onTTY {
		takeFirstResize(t, scr)
	}
	done := make(chan struct{})
	hs.done = done
	go func() { defer close(done); _ = hs.u.App.Run(); close(hs.u.ended) }()
	// Stopped as the product stops it, from inside the event loop:
	// tview clears its screen unlocked as Run returns, so a Stop from
	// outside races it.
	t.Cleanup(func() {
		hs.u.App.QueueEvent(tcell.NewEventKey(tcell.KeyCtrlC, 0, tcell.ModNone))
		select {
		case <-done:
		case <-hs.stuck:
		}
	})
	if onTTY {
		// What tview does with the size taken, in its turn here: the
		// screen cleared, and drawn again.
		hs.on(func() { hs.scr.Clear() })
	}
	hs.sync()
	if len(o.More) > 0 {
		hs.pump()
	}
}

// takeFirstResize takes the size a screen on a terminal (tcell's
// terminfo screen, the hostile package's) says at its Init, in
// SetScreen, before the event loop starts; startOn then clears and
// draws the screen again in its turn, as tview's Run would for it. tcell
// posts that size from a goroutine of its own, so tview would draw its
// frame at no point any wait here orders: a frame that reads the clock
// as a test moves it, a data race (TestSafeBytesAlertArrives failed so
// on arm64). A simulation screen is on no terminal and says no size.
// The test fails if the screen did not start (SetScreen drops Init's
// error), if another event comes first, or if none comes in 10 s.
func takeFirstResize(t *testing.T, scr tcell.Screen) {
	t.Helper()
	if w, _ := scr.Size(); w == 0 {
		t.Fatal("the screen did not start: its Init failed (tview's SetScreen drops the error)")
	}
	got := make(chan tcell.Event, 1)
	go func() { got <- scr.PollEvent() }()
	select {
	case ev := <-got:
		if _, ok := ev.(*tcell.EventResize); !ok {
			scr.Fini()
			t.Fatalf("the screen's first event is %T, not its size", ev)
		}
	case <-time.After(10 * time.Second):
		// Fini ends the screen's own loops, and the PollEvent waiting.
		scr.Fini()
		t.Fatal("the screen said no size in 10 s")
	}
}

// pump makes every read the engine would make now, in its order, each
// answer applied on the event loop with its frame.
func (h *harness) pump() { h.reads(true) }

// pumpUnseen is pump with no frame drawn, for a step no one reads the
// screen after.
func (h *harness) pumpUnseen() { h.reads(false) }

func (h *harness) reads(frames bool) {
	if h.u == nil {
		h.readsFor(h.s, h.fake, frames)
		return
	}
	for _, b := range h.u.boxes {
		h.readsFor(b.S, b.client, frames)
	}
}

// readsFor is reads of one box, with its own client.
func (h *harness) readsFor(s *model.Session, c model.Client, frames bool) {
	for range 200 {
		j, ok, _ := s.Engine.Take(h.now)
		if !ok {
			return
		}
		// As Drive does: the engine records the read, then the answer is
		// applied and the screen looks for a stop.
		apply, err := s.Fetch(context.Background(), c, j)
		s.Engine.Done(j, h.now, err)
		switch {
		case h.u != nil && frames:
			h.on(func() { h.u.applied(apply) })
		case h.u != nil:
			h.loop(func() { h.u.applied(apply) })
		default:
			apply()
		}
	}
}

// on runs f on the event loop and waits until it and its frame are done:
// one frame, as the product draws one after each key and each answer.
func (h *harness) on(f func()) {
	h.u.App.QueueUpdateDraw(f)
	h.wait()
}

// loop runs f on the event loop and waits for it, drawing no frame: for
// a step no one reads the screen after.
func (h *harness) loop(f func()) {
	h.u.App.QueueUpdate(f)
	h.wait()
}

// sync waits for every update queued before it, then draws a frame and
// waits for it.
func (h *harness) sync() { h.on(func() {}) }

// wait waits for every update queued before it, and their frames: tview
// runs its updates in the order queued, each update's frame inside it.
func (h *harness) wait() {
	done := make(chan struct{})
	h.u.App.QueueUpdate(func() { close(done) })
	<-done
}

// press sends keys as tview would: the capture first, then the focused
// widget, then one frame. A string is typed rune by rune; a tcell.Key
// is that key. The reads the keys make due are made, each answer with
// its frame; with no key at all, one frame is drawn.
func (h *harness) press(keys ...any) {
	sent := h.send(keys...)
	h.pump()
	if !sent {
		h.sync()
	}
}

// send is press with no read made: it says whether a key was sent.
func (h *harness) send(keys ...any) bool {
	sent := false
	for _, k := range keys {
		var evs []*tcell.EventKey
		switch k := k.(type) {
		case string:
			for _, r := range k {
				evs = append(evs, tcell.NewEventKey(tcell.KeyRune, r, tcell.ModNone))
			}
		case tcell.Key:
			evs = append(evs, tcell.NewEventKey(k, 0, tcell.ModNone))
		}
		for _, ev := range evs {
			sent = true
			h.on(func() {
				if ev = h.u.key(ev); ev != nil {
					if p := h.u.App.GetFocus(); p != nil {
						p.InputHandler()(ev, func(p2 tview.Primitive) { h.u.App.SetFocus(p2) })
					}
				}
			})
		}
	}
	return sent
}

// keyBack is how long a key may take before within calls the event
// loop stuck: a key comes back in milliseconds, even under -race.
const keyBack = 5 * time.Second

// stuckIn is the test whose event loop within last left stuck: it
// spins until the test binary ends, so within sends no key after it, and
// a fault that freezes the loop costs one spinning loop and one wait.
var stuckIn atomic.Pointer[string]

// within is press, failed at keyBack when the keys have not come back:
// a key that never returns holds the event loop, and every wait on it,
// until go test's own timeout.
func (h *harness) within(keys ...any) {
	h.t.Helper()
	h.inTime(func() { h.press(keys...) })
}

// inTime is within for keys sent by f.
func (h *harness) inTime(f func()) {
	h.t.Helper()
	if s := stuckIn.Load(); s != nil {
		h.t.Fatalf("no key sent: the event loop of %s was left stuck", *s)
	}
	back := make(chan struct{})
	go func() { defer close(back); f() }()
	select {
	case <-back:
	case <-time.After(keyBack):
		close(h.stuck)
		name := h.t.Name()
		stuckIn.Store(&name)
		h.t.Fatalf("the event loop did not come back in %s", keyBack)
	}
}

// quit sends a key that ends the event loop (q, P), and waits only for
// the key itself: after the loop ends no update is run, so press's
// waits would never return.
func (h *harness) quit(r rune) {
	done := make(chan struct{})
	go h.u.App.QueueUpdate(func() {
		defer close(done)
		h.u.key(tcell.NewEventKey(tcell.KeyRune, r, tcell.ModNone))
	})
	<-done
}

// open goes to v as the screens do: a tab's first screen in its tab,
// as its : word opens it, any other view over the view in front, as
// enter opens it; one frame, and the reads it makes due.
func (h *harness) open(v model.View) {
	h.on(func() {
		if tabAt(v.Screen) >= 0 {
			h.u.goTo(v.Screen, v)
			return
		}
		h.u.open(v)
	})
	h.pump()
}

func app(a string) model.View { return model.View{Screen: model.ScreenApp, App: a} }

func record(a, v string) model.View {
	return model.View{Screen: model.ScreenRecord, App: a, Version: v}
}

// screen is the simulation screen as text, trailing spaces cut.
func (h *harness) screen() string {
	var out string
	done := make(chan struct{})
	h.u.App.QueueUpdate(func() { out = dump(h.scr.(tcell.SimulationScreen)); close(done) })
	<-done
	return out
}

func dump(scr tcell.SimulationScreen) string {
	cells, w, hgt := scr.GetContents()
	var b strings.Builder
	for y := range hgt {
		var l strings.Builder
		for x := range w {
			l.WriteString(string(cells[y*w+x].Runes))
		}
		b.WriteString(strings.TrimRight(l.String(), " "))
		b.WriteByte('\n')
	}
	return b.String()
}

// sizedSim sets its size in Init: tview's SetScreen calls Init itself,
// and a simulation screen's Init resets the size to 80x25.
type sizedSim struct {
	tcell.SimulationScreen
	w, h int
}

func (s *sizedSim) Init() error {
	if err := s.SimulationScreen.Init(); err != nil {
		return err
	}
	s.SetSize(s.w, s.h)
	return nil
}

func golden(t *testing.T, name, got string) {
	t.Helper()
	p := filepath.Join("testdata", name+".golden")
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if string(want) != got {
		t.Errorf("%s differs; got:\n%s", name, got)
	}
}
