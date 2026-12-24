package model_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/smallhoursorg/motel/client/internal/tui/demo"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// TestRefusalEndsAnOutage: after reads that got no answer, any answer
// from the box (a 200, a 403, a 404, a 409, a 429, a 200 that could not
// be read) to the first read back ends the run alike: the misses are
// cleared, the box is said to be back and then not STALE, and whoami is
// asked again, since the box may have been upgraded meanwhile.
func TestRefusalEndsAnOutage(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		err  error
	}{
		{"200", nil},
		{"403", fail(model.FailForbidden)},
		{"404", fail(model.FailNotFound)},
		{"409", fail(model.FailThis)},
		{"429", &model.Failure{Kind: model.FailSlowed, RetryAfter: time.Second}},
		{"unusable", fail(model.FailUnusable)},
	} {
		t.Run(c.name, func(t *testing.T) {
			now := t0
			f := &demo.Fake{Now: func() time.Time { return now }}
			s := &model.Session{Host: demo.Host, Now: f.Now, Engine: model.NewEngine(t0)}
			e := s.Engine
			for range 20 {
				step(t, s, f, &now)
			}
			keys := append(s.Names(), "apps", "whoami")
			for _, n := range keys {
				f.Set(n, fail(model.FailNoAnswer))
			}
			for range model.StaleAfter {
				step(t, s, f, &now)
			}
			if _, r := s.Title(now); !strings.HasPrefix(r.Text(), "STALE") {
				t.Fatalf("after %d reads with no answer the title says %q", model.StaleAfter, r.Text())
			}
			for _, n := range keys {
				f.Set(n, c.err)
			}
			before := len(f.Calls)
			step(t, s, f, &now)
			for _, n := range keys {
				f.Set(n, nil)
			}
			if h := e.Health(now); h.Misses != 0 || !h.Back {
				t.Errorf("after a %s the misses are %d, back %v", c.name, h.Misses, h.Back)
			}
			for end := now.Add(10 * time.Second); now.Before(end); {
				step(t, s, f, &now)
			}
			me := 0
			for _, call := range f.Calls[before:] {
				if call.Job.Kind == model.KWhoAmI {
					me++
				}
			}
			if me == 0 {
				t.Errorf("after a %s ended the run, whoami not asked in 10 s", c.name)
			}
			if _, r := s.Title(now); strings.HasPrefix(r.Text(), "STALE") {
				t.Errorf("after a %s the title says %q", c.name, r.Text())
			}
		})
	}
}

// TestNotSentKeepsAnOutage: a read the client fails without sending
// anything (a read no command makes) while the box
// does not answer changes nothing of the run: its misses, its backoff
// and the title's STALE stay.
func TestNotSentKeepsAnOutage(t *testing.T) {
	t.Parallel()
	now := t0
	f := &demo.Fake{Now: func() time.Time { return now }}
	s := &model.Session{Host: demo.Host, Now: f.Now, Engine: model.NewEngine(t0)}
	e := s.Engine
	e.Focus("blog", now)
	for range 20 {
		step(t, s, f, &now)
	}
	for _, n := range append(s.Names(), "apps", "whoami") {
		f.Set(n, fail(model.FailNoAnswer))
	}
	for range 5 {
		step(t, s, f, &now)
	}
	rec := model.Job{Kind: model.KDeploy, App: "blog", Version: "(hidden)"}
	f.Set("blog@(hidden)", fail(model.FailNotSent))
	e.Once(rec, now)
	misses := e.Health(now).Misses
	if j := step(t, s, f, &now); j != rec {
		t.Fatalf("read %v, not the record", j)
	}
	h := e.Health(now)
	if h.Misses != misses || h.Back {
		t.Errorf("after a read not sent the misses are %d (were %d), back %v", h.Misses, misses, h.Back)
	}
	if _, r := s.Title(now); !strings.HasPrefix(r.Text(), "STALE") {
		t.Errorf("after a read not sent the title says %q", r.Text())
	}
}

// TestWakeDuringA429: a wake from sleep while a 429's wait runs leaves
// the bucket empty until the wait ends, as the 429 did: the reads
// resume at the rate, not in a burst.
func TestWakeDuringA429(t *testing.T) {
	t.Parallel()
	apps := names(60)
	e := model.NewEngine(t0)
	sim(e, apps, t0, 30*time.Second, 10*time.Millisecond, ok)
	now := t0.Add(30 * time.Second)
	e.Touch(now)
	j, took, _ := e.Take(now)
	for !took {
		now = now.Add(100 * time.Millisecond)
		j, took, _ = e.Take(now)
	}
	e.Done(j, now, &model.Failure{Kind: model.FailSlowed, RetryAfter: 2 * time.Minute})
	until := e.SlowUntil(now)
	e.Tick(now)
	now = now.Add(time.Minute)
	if !e.Tick(now) {
		t.Fatal("a minute between two ticks not taken for a wake")
	}
	calls := sim(e, apps, until, 2*time.Second, 10*time.Millisecond, ok)
	n := 0
	for _, c := range calls {
		if c.at.Before(until.Add(time.Second)) {
			n++
		}
	}
	if n > 2 {
		t.Errorf("%d reads in the first second after the wait: a burst", n)
	}
}

// TestRecordNoAnswerHeld: a record whose read gets a 5xx (no answer,
// by cli's failure) is held as a refused one is: with its screen open
// for two minutes it is read once, the open app every FocusEvery, and
// the title bar is not STALE. Opening it again asks it again.
func TestRecordNoAnswerHeld(t *testing.T) {
	t.Parallel()
	now := t0
	f := &demo.Fake{Now: func() time.Time { return now }}
	s := &model.Session{Host: demo.Host, Now: f.Now, Engine: model.NewEngine(t0)}
	for range 20 {
		step(t, s, f, &now)
	}
	rec := model.Job{Kind: model.KDeploy, App: "blog", Version: "e9a0b3f2c118"}
	f.Set("blog@e9a0b3f2c118", &model.Failure{Kind: model.FailNoAnswer, Message: "deploy.example.com answered 500"})
	s.Engine.Focus("blog", now)
	s.Engine.Once(rec, now)
	before := len(f.Calls)
	end := now.Add(2 * time.Minute)
	for now.Before(end) {
		step(t, s, f, &now)
	}
	reads := map[model.Job]int{}
	for _, c := range f.Calls[before:] {
		reads[c.Job]++
	}
	if n := reads[rec]; n != 1 {
		t.Errorf("the record read %d times in two minutes", n)
	}
	if n := reads[model.Job{Kind: model.KStatus, App: "blog"}]; n < 20 {
		t.Errorf("the open app read %d times in two minutes", n)
	}
	if _, r := s.Title(now); strings.HasPrefix(r.Text(), "STALE") {
		t.Errorf("the title says %q", r.Text())
	}
	s.Engine.Once(rec, now)
	if j := step(t, s, f, &now); j != rec {
		t.Errorf("opening the record again read %v", j)
	}
}

// TestRecordLeftInFlight: a record read before is asked again on
// opening it, never twice at once: opened again while that read is in
// flight, it is read once. Left while the read is in flight, the read is
// cancelled and the record held as it was, not read with nothing asking.
// Opened again within RecordAgainAfter of the read left (before that
// read ended, or after), it is not read at once, and is read once
// RecordAgainAfter has passed.
func TestRecordLeftInFlight(t *testing.T) {
	t.Parallel()
	e := model.NewEngine(t0)
	sim(e, names(1), t0, time.Second, time.Millisecond, ok)
	now := t0.Add(time.Minute)
	rec := model.Job{Kind: model.KDeploy, App: "app-0", Version: "v1"}
	e.Once(rec, now)
	if !takeRec(e, now, rec) {
		t.Fatal("the record was not read")
	}
	e.Done(rec, now, nil)
	for _, c := range []string{"kept open", "left", "opened again before the cancel ended", "opened again after it"} {
		now = now.Add(time.Minute)
		e.Once(rec, now)
		if !takeRec(e, now, rec) {
			t.Fatalf("%s: the record was not read again on opening it", c)
		}
		inside, later := now.Add(time.Second), now.Add(model.RecordAgainAfter)
		if c == "kept open" {
			e.Once(rec, inside) // opened again, the read in flight
			e.Done(rec, inside, nil)
			if takeRec(e, later, rec) {
				t.Fatalf("%s: opened again while its read was in flight: read twice", c)
			}
			continue
		}
		cancelled := false
		e.Started(func() { cancelled = true })
		e.Drop(rec) // esc
		if !cancelled {
			t.Fatalf("%s: esc did not cancel the read in flight", c)
		}
		if c == "opened again before the cancel ended" {
			e.Once(rec, inside) // enter
		}
		e.Done(rec, inside, context.Canceled)
		if c == "opened again after it" {
			e.Once(rec, inside) // enter
		}
		if takeRec(e, inside, rec) {
			t.Fatalf("%s: read again within %s of the last", c, model.RecordAgainAfter)
		}
		if read := takeRec(e, later, rec); read != (c != "left") {
			t.Fatalf("%s: once %s had passed, read: %v", c, model.RecordAgainAfter, read)
		}
		if c != "left" {
			e.Done(rec, later, nil)
			if takeRec(e, later.Add(time.Minute), rec) {
				t.Fatalf("%s: read twice", c)
			}
		}
	}
}

// TestClockBackTitle: after the wall clock is set back an hour, the
// title bar's word is true of the reads made since: not "back" for the
// length of the step after a run of no answer ended before it, nor
// "refused" for answers that came after a refusal made before it.
func TestClockBackTitle(t *testing.T) {
	t.Parallel()
	for _, before := range []string{"back", "refused"} {
		t.Run(before, func(t *testing.T) {
			now := t0
			f := &demo.Fake{Now: func() time.Time { return now }}
			s := &model.Session{Host: demo.Host, Now: f.Now, Engine: model.NewEngine(t0)}
			e := s.Engine
			for range 20 {
				step(t, s, f, &now)
			}
			keys := append(s.Names(), "apps", "whoami")
			switch before {
			case "back":
				for _, n := range keys {
					f.Set(n, fail(model.FailNoAnswer))
				}
				// Two reads, of two jobs, with no answer: a run (one alone
				// is not).
				step(t, s, f, &now)
				step(t, s, f, &now)
				for _, n := range keys {
					f.Set(n, nil)
				}
				step(t, s, f, &now)
			case "refused":
				for _, n := range keys {
					f.Set(n, fail(model.FailThis))
				}
				step(t, s, f, &now)
				for _, n := range keys {
					f.Set(n, nil)
				}
			}
			if _, r := s.Title(now); !strings.HasPrefix(r.Text(), before) {
				t.Fatalf("before the step the title says %q", r.Text())
			}
			e.Tick(now)
			now = now.Add(time.Second)
			e.Tick(now)
			now = now.Add(-time.Hour)
			e.Tick(now)
			for end := now.Add(time.Minute); now.Before(end); {
				step(t, s, f, &now)
				e.Tick(now)
			}
			if _, r := s.Title(now); !strings.HasPrefix(r.Text(), "live") {
				t.Errorf("a minute after the step the title says %q", r.Text())
			}
		})
	}
}
