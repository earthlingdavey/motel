package tui

import (
	"context"
	"testing"
	"time"

	"github.com/smallhoursorg/motel/client/internal/tui/demo"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// TestAnswerForAnotherBox: a box's reads, driven as Run drives them,
// are applied to that box. Another box's answer about another key,
// which stops it and drops all it holds, changes its session alone:
// the box in front keeps its answers, its reads run, and the screen is
// as it was. The same answer read for the box in front stops it, and
// the refusal screen comes.
func TestAnswerForAnotherBox(t *testing.T) {
	h := start(t, 100, 30, nil)
	before := h.screen()

	f := &demo.Fake{Now: h.clock.Now}
	f.Body("whoami.json", otherKey)
	other := newBox(&model.Session{Host: demo.Host, Version: "v0.7.0", Key: demo.Key, Now: h.clock.Now, Engine: model.NewEngine(t0),
		TokenExpires: func() time.Time { return t0.Add(9 * time.Minute) }})
	ctx, cancel := context.WithCancel(context.Background())
	driven := make(chan struct{})
	go func() { defer close(driven); h.u.drive(ctx, other, f, h.clock) }()
	stopped := func() (s model.Stop) {
		h.loop(func() { s = other.S.Engine.Stopped() })
		return s
	}
	deadline := time.Now().Add(10 * time.Second)
	for stopped() != model.NotThisKey {
		if time.Now().After(deadline) {
			t.Fatal("the other box's answer about another key did not stop it")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	other.S.Engine.Touch(h.now)
	<-driven
	h.loop(func() {
		if !other.S.Forgotten() {
			t.Error("the other box holds what it said before its answer about another key")
		}
		if h.s.Engine.Stopped() != model.Running || h.s.StopErr != nil || h.s.Me == nil || len(h.s.Names()) == 0 {
			t.Errorf("the box in front took another box's answer: %v, %v", h.s.Engine.Stopped(), h.s.StopErr)
		}
	})
	if got := h.screen(); got != before || h.top().Screen == model.ScreenRefused {
		t.Fatalf("the screen changed for another box's answer:\n%s", got)
	}

	// The test sees a wrong box: the same answer, read for the box in
	// front, stops it.
	h.now = t0.Add(model.MeAlways)
	h.fake.Body("whoami.json", otherKey)
	h.pump()
	if h.s.Engine.Stopped() != model.NotThisKey || h.top().Screen != model.ScreenRefused {
		t.Fatalf("the box in front's own answer did not stop it: %v on %+v", h.s.Engine.Stopped(), h.top())
	}
}
