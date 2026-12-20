package tui

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/smallhoursorg/motel/client/internal/tui/demo"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// startTwo is start at 100x30 with the run's list holding two boxes,
// each with a fake client of its own: the harness's in front, and
// another after it, whose fake is other.
func startTwo(t *testing.T, other *demo.Fake) *harness {
	t.Helper()
	hs := &harness{t: t, now: t0, stuck: make(chan struct{})}
	hs.clock = fixedClock{&hs.now}
	hs.fake = &demo.Fake{Now: hs.clock.Now}
	session := func() *model.Session {
		return &model.Session{Host: demo.Host, Version: "v0.7.0", Key: demo.Key, Now: hs.clock.Now, Engine: model.NewEngine(t0),
			TokenExpires: func() time.Time { return t0.Add(9 * time.Minute) }}
	}
	hs.s = session()
	o := Options{Session: hs.s, Client: hs.fake, Clock: hs.clock}
	v := Prime(context.Background(), o)
	hs.pump()
	hs.scr = &sizedSim{tcell.NewSimulationScreen("UTF-8"), 100, 30}
	hs.u = newUI([]*box{boxOf(o), boxOf(Options{Session: session(), Client: other, Clock: hs.clock})}, false, v)
	hs.u.App.SetScreen(hs.scr)
	done := make(chan struct{})
	hs.done = done
	go func() { defer close(done); _ = hs.u.App.Run(); close(hs.u.ended) }()
	t.Cleanup(func() {
		hs.u.App.QueueEvent(tcell.NewEventKey(tcell.KeyCtrlC, 0, tcell.ModNone))
		<-done
	})
	hs.sync()
	return hs
}

// driveUntil runs b's reads as Run does, until ok holds on the event
// goroutine (10 s at the most), then stops them.
func (h *harness) driveUntil(b *box, what string, ok func() bool) {
	h.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	driven := make(chan struct{})
	go func() { defer close(driven); h.u.drive(ctx, b, h.clock) }()
	defer func() { cancel(); b.S.Engine.Touch(h.now); <-driven }()
	deadline := time.Now().Add(10 * time.Second)
	for {
		var held bool
		h.loop(func() { held = ok() })
		if held {
			return
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("%s: not within 10 s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestInputsBoundToTheirBox: a read's answer and the clock's tick, which
// reach a box from another goroutine, reach the box they were bound to,
// whichever box is in front; and a key restarts every box's idle clock.
// Another box's whoami, about another key, is asked with its own client
// and stops that box alone: the box in front keeps its answers and the
// screen is as it was. The box in front, driven alike, takes its own
// answer of the same kind and its refusal screen comes.
func TestInputsBoundToTheirBox(t *testing.T) {
	other := &demo.Fake{Now: func() time.Time { return t0 }}
	other.Body("whoami.json", otherKey)
	h := startTwo(t, other)
	before := h.screen()
	back := h.u.boxes[1]
	asked := len(h.fake.Calls)

	h.driveUntil(back, "the other box's answer about another key stops it", func() bool {
		return back.S.Engine.Stopped() == model.NotThisKey
	})
	h.loop(func() {
		if !back.S.Forgotten() {
			t.Error("the other box holds what it said before its answer about another key")
		}
		if h.s.Engine.Stopped() != model.Running || h.s.Me == nil || len(h.s.Names()) == 0 {
			t.Errorf("the box in front took another box's answer: %v", h.s.Engine.Stopped())
		}
	})
	if got := h.screen(); got != before || h.top().Screen == model.ScreenRefused {
		t.Fatalf("the screen changed for another box's answer:\n%s", got)
	}
	if len(h.fake.Calls) != asked || !slices.ContainsFunc(other.Calls, func(c demo.Call) bool { return c.Job.Kind == model.KWhoAmI }) {
		t.Fatalf("the other box's reads went to the box in front's client: %d calls there, %d to its own", len(h.fake.Calls)-asked, len(other.Calls))
	}

	whoami := model.Job{Kind: model.KWhoAmI}
	h.u.tick(h.now)
	h.u.tick(h.now.Add(model.WakeAfter + time.Second))
	for i, b := range h.u.boxes {
		if !b.S.Engine.Woke(whoami) {
			t.Errorf("box %d of the list did not see the clock's tick", i)
		}
	}

	h.now = h.now.Add(model.Idle + time.Minute)
	if !back.S.Engine.Idle(h.now) {
		t.Fatal("the other box is not idle after no key for Idle")
	}
	h.press("x")
	if back.S.Engine.Idle(h.now) {
		t.Error("a key pressed did not restart the other box's idle clock")
	}

	h.now = h.now.Add(model.MeAlways)
	h.fake.Body("whoami.json", otherKey)
	h.driveUntil(h.u.front(), "the box in front's own answer about another key stops it", func() bool {
		return h.u.top().Screen == model.ScreenRefused
	})
	if h.s.Engine.Stopped() != model.NotThisKey {
		t.Fatalf("the box in front is %v after its own answer about another key", h.s.Engine.Stopped())
	}
}

// TestSigningBoundToItsBox: the signing hook's on and off, made for a
// box that is not in front, reach that box's engine, which does not
// count the signature as the box waited for, and that box's session;
// the box in front is told nothing.
func TestSigningBoundToItsBox(t *testing.T) {
	h := startTwo(t, &demo.Fake{Now: func() time.Time { return t0 }})
	back := h.u.boxes[1]
	if _, ok, _ := back.S.Engine.Take(h.now); !ok {
		t.Fatal("the other box has no read to make")
	}
	state := func() (front, other bool, at time.Time, waited time.Duration) {
		h.loop(func() { front, other, at = h.s.Signing, back.S.Signing, back.S.SigningAt })
		return front, other, at, back.S.Engine.Health(h.now).Waiting
	}
	signs := h.u.signs(back, h.clock)
	h.now = t0.Add(10 * time.Second)
	signs(true)
	if f, o, at, w := state(); f || !o || !at.Equal(h.now) || w != 0 {
		t.Fatalf("the other box's hook on: in front %v, the other %v at %v, waited %v", f, o, at, w)
	}
	h.now = h.now.Add(10 * time.Second)
	signs(false)
	h.now = h.now.Add(3 * time.Second)
	if f, o, _, w := state(); f || o || w != 3*time.Second {
		t.Fatalf("the other box's hook off: in front %v, the other %v, waited %v", f, o, w)
	}
}
