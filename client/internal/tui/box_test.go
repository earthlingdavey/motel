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

// TestAnswerForAnotherBox: each box of the run is read with its own
// client and its answers are applied to it. Another box's whoami, about
// another key, stops that box and drops all it holds; the box in front
// keeps its answers, its reads run, and the screen is as it was. The
// box in front, driven alike, takes its own answer of the same kind:
// it stops, and the refusal screen comes. The clock's tick reaches
// every box in the list.
func TestAnswerForAnotherBox(t *testing.T) {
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
		if h.s.Engine.Stopped() != model.Running || h.s.StopErr != nil || h.s.Me == nil || len(h.s.Names()) == 0 {
			t.Errorf("the box in front took another box's answer: %v, %v", h.s.Engine.Stopped(), h.s.StopErr)
		}
	})
	if got := h.screen(); got != before || h.top().Screen == model.ScreenRefused {
		t.Fatalf("the screen changed for another box's answer:\n%s", got)
	}
	if len(h.fake.Calls) != asked || !slices.ContainsFunc(other.Calls, func(c demo.Call) bool { return c.Job.Kind == model.KWhoAmI }) {
		t.Fatalf("the other box's reads went to the box in front's client: %d calls there, %d to its own", len(h.fake.Calls)-asked, len(other.Calls))
	}

	h.now = t0.Add(model.MeAlways)
	h.fake.Body("whoami.json", otherKey)
	h.driveUntil(h.u.front(), "the box in front's own answer about another key stops it", func() bool {
		return h.u.top().Screen == model.ScreenRefused
	})
	if h.s.Engine.Stopped() != model.NotThisKey {
		t.Fatalf("the box in front is %v after its own answer about another key", h.s.Engine.Stopped())
	}

	whoami := model.Job{Kind: model.KWhoAmI}
	h.u.tick(h.now)
	h.u.tick(h.now.Add(model.WakeAfter + time.Second))
	for i, b := range h.u.boxes {
		if !b.S.Engine.Woke(whoami) {
			t.Errorf("box %d of the list did not see the clock's tick", i)
		}
	}
}
