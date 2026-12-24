package model_test

import (
	"testing"
	"time"

	"github.com/smallhoursorg/motel/client/internal/tui/demo"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

var backupsJob = model.Job{Kind: model.KBackups}

// backupsRun is a box of a run of several on the fake clock, and when
// each read of its backups was made.
type backupsRun struct {
	t   *testing.T
	s   *model.Session
	f   *demo.Fake
	now *time.Time
	at  []time.Time
}

// allBackups is a box under all with the list of every box's backups in
// front, for a viewer of the box (apps 0) or a person with app grants on
// apps apps.
func allBackups(t *testing.T, apps int) *backupsRun {
	t.Helper()
	s, f, now := watchedBy(t, apps)
	s.Engine.Sit(model.SeatAll, *now)
	s.Engine.BackupsUnderAll(true, *now)
	return &backupsRun{t: t, s: s, f: f, now: now}
}

// run is d of reads, each called at every whole second when not nil.
func (r *backupsRun) run(d time.Duration, keys bool, each func()) {
	paced(r.s, r.f, r.now, r.now.Add(d), keys, nil, func(j model.Job) {
		if j == backupsJob {
			r.at = append(r.at, *r.now)
		}
	}, func() {
		r.s.Engine.Tick(*r.now)
		if each != nil {
			each()
		}
	})
}

// want fails unless the backups were read since the last want at each of
// after from from, to the second.
func (r *backupsRun) want(what string, from time.Time, after ...time.Duration) {
	r.t.Helper()
	var got []time.Duration
	for _, at := range r.at {
		got = append(got, at.Sub(from))
	}
	r.at = nil
	same := len(got) == len(after)
	for i := 0; same && i < len(after); i++ {
		same = (got[i] - after[i]).Abs() <= time.Second
	}
	if !same {
		r.t.Errorf("%s: the backups read at +%v, want +%v", what, got, after)
	}
}

func (r *backupsRun) again() { r.s.Engine.Again(*r.now, backupsJob) }

// TestAllBackupsReads: GET /_motel/backups under all is read only as
// BACKUPS-TAB-SPEC, 4, says: for a viewer of the box while the list of
// every box's backups is in front, at once and then every 60 s, in a pause
// too.
func TestAllBackupsReads(t *testing.T) {
	five := []time.Duration{0, time.Minute, 2 * time.Minute, 3 * time.Minute, 4 * time.Minute}

	t.Run("in front", func(t *testing.T) {
		r := allBackups(t, 0)
		r.run(5*time.Minute-2*time.Second, true, nil)
		r.want("at the keys", t0, five...)
	})

	t.Run("not made", func(t *testing.T) {
		for _, c := range []struct {
			name string
			apps int
			set  func(r *backupsRun)
		}{
			{"app grants", 3, func(*backupsRun) {}},
			{"no role", 0, func(r *backupsRun) { r.f.Body("whoami.json", viewer("")) }},
			{"whoami failed", 0, func(r *backupsRun) { r.f.Set("whoami", fail(model.FailThis)) }},
			{"another tab", 0, func(r *backupsRun) { r.s.Engine.BackupsUnderAll(false, *r.now) }},
			{"another tab, left on its own backups", 0, func(r *backupsRun) {
				r.s.Engine.BackupsOpen(true, *r.now)
				r.s.Engine.BackupsUnderAll(false, *r.now)
			}},
			{"another box", 0, func(r *backupsRun) { r.s.Engine.Sit(model.SeatOther, *r.now) }},
			{"this box", 0, func(r *backupsRun) { r.s.Engine.Sit(model.SeatSelected, *r.now) }},
		} {
			r := allBackups(t, c.apps)
			c.set(r)
			r.run(2*time.Minute, true, nil)
			r.again()
			r.run(3*time.Minute, true, nil)
			r.want(c.name, t0)
		}
	})

	t.Run("help and back", func(t *testing.T) {
		r := allBackups(t, 0)
		r.run(10*time.Second, true, nil)
		r.s.Engine.BackupsUnderAll(false, *r.now)
		r.run(20*time.Second, true, nil)
		r.s.Engine.BackupsUnderAll(true, *r.now)
		r.run(40*time.Second, true, nil)
		r.want("closed for 20 s", t0, 0, time.Minute)
		r.s.Engine.BackupsUnderAll(false, *r.now)
		r.run(2*time.Minute, true, nil)
		r.want("closed", t0)
		back := *r.now
		r.s.Engine.BackupsUnderAll(true, back)
		r.run(30*time.Second, true, nil)
		r.want("closed for 2 minutes", back, 0)
	})

	t.Run("a pause", func(t *testing.T) {
		r := allBackups(t, 0)
		r.run(model.Idle+30*time.Second, false, nil)
		if !r.s.Engine.Idle(*r.now) {
			t.Fatal("not paused")
		}
		r.at = nil
		from := r.now.Add(-30 * time.Second)
		r.run(5*time.Minute, false, func() {
			if age := r.now.Sub(r.s.BackupsSt.At); age > model.AllBackupsEvery+model.WaitingAfter {
				t.Errorf("paused, the answer held is %s old", age)
			}
		})
		r.want("paused", from, time.Minute, 2*time.Minute, 3*time.Minute, 4*time.Minute, 5*time.Minute)
		// One box's own backups stop in a pause.
		r = allBackups(t, 0)
		r.s.Engine.Sit(model.SeatSelected, *r.now)
		r.s.Engine.BackupsOpen(true, *r.now)
		r.run(model.Idle+time.Second, false, nil)
		r.at = nil
		r.run(5*time.Minute, false, nil)
		r.want("the box's own tab, paused", t0)
	})

	t.Run("a wake", func(t *testing.T) {
		// The second is a sleep past Idle, with no key after it.
		for _, sleep := range []time.Duration{model.WakeAfter + time.Second, 20 * time.Minute} {
			for _, off := range []time.Duration{2 * time.Second, 25 * time.Second, 55 * time.Second} {
				r := allBackups(t, 0)
				r.run(time.Minute+off, true, nil)
				r.at = nil
				*r.now = r.now.Add(sleep)
				woke := *r.now
				if !r.s.Engine.Tick(woke) || !r.s.Engine.Woke(backupsJob) {
					t.Fatalf("asleep %s: not taken for a wake, or the answer not marked", sleep)
				}
				r.run(30*time.Second, false, func() {
					if len(r.at) == 0 && !r.s.Engine.Woke(backupsJob) {
						t.Errorf("asleep %s: the answer from before is no longer marked at +%s", sleep, r.now.Sub(woke))
					}
				})
				if len(r.at) != 1 || r.s.Engine.Woke(backupsJob) {
					t.Errorf("asleep %s, %s after a read: read %d times in 30 s, marked %v", sleep, off, len(r.at), r.s.Engine.Woke(backupsJob))
				}
			}
		}
	})

	t.Run("refused", func(t *testing.T) {
		for _, k := range []model.Fail{model.FailNotFound, model.FailForbidden} {
			r := allBackups(t, 0)
			r.f.Set("backups", fail(k))
			// Past a whoami answer that lists the role.
			r.run(3*time.Minute, true, nil)
			r.s.Engine.BackupsUnderAll(false, *r.now)
			r.run(time.Minute, true, nil)
			r.s.Engine.BackupsUnderAll(true, *r.now)
			r.run(3*time.Minute, true, nil)
			r.want("refused", t0, 0)
			r.f.Set("backups", nil)
			asked := *r.now
			r.again()
			r.run(time.Minute+2*time.Second, true, nil)
			r.want("ctrl-r after a refusal", asked, 0, time.Minute)
		}
	})

	t.Run("ctrl-r held", func(t *testing.T) {
		r := allBackups(t, 0)
		r.run(20*time.Second, true, nil)
		r.at = nil
		from := *r.now
		r.again()
		r.run(12*time.Second, true, r.again)
		r.want("ctrl-r each second", from, 0, 5*time.Second, 10*time.Second)
	})

	t.Run("enter", func(t *testing.T) {
		r := allBackups(t, 0)
		r.run(20*time.Second, true, nil)
		held := r.s.BackupsSt
		if held == nil {
			t.Fatal("no answer to enter from")
		}
		r.s.Engine.Sit(model.SeatSelected, *r.now)
		r.s.Engine.BackupsUnderAll(false, *r.now)
		r.s.Engine.BackupsOpen(true, *r.now)
		if r.run(30*time.Second, true, nil); r.s.BackupsSt != held {
			t.Error("the box's own tab does not hold the row's answer")
		}
		r.run(75*time.Second, true, nil)
		r.want("the box's own tab", t0, 0, 60*time.Second, 90*time.Second, 120*time.Second)
	})

	t.Run("left for all in flight", func(t *testing.T) {
		r := allBackups(t, 0)
		e := r.s.Engine
		e.BackupsUnderAll(false, *r.now)
		e.Sit(model.SeatSelected, *r.now)
		e.BackupsOpen(true, *r.now)
		left := false
		for end := r.now.Add(time.Minute); !left; {
			j, ok, _ := e.Take(*r.now)
			if !ok {
				if *r.now = r.now.Add(100 * time.Millisecond); r.now.After(end) {
					t.Fatal("the backups not read in a minute")
				}
				continue
			}
			if left = j == backupsJob; left {
				e.Sit(model.SeatAll, *r.now)
			}
			apply, err := r.s.Fetch(t.Context(), r.f, j)
			apply()
			e.Done(j, *r.now, err)
		}
		r.run(36*time.Second, true, nil)
		r.want("under all", t0)
		back := *r.now
		e.Sit(model.SeatSelected, back)
		r.run(35*time.Second, true, nil)
		r.want("back on the box after 36 s", back, 0, 30*time.Second)
	})

	t.Run("another key, then r", func(t *testing.T) {
		r := allBackups(t, 0)
		r.run(20*time.Second, true, nil)
		r.f.Set("whoami", fail(model.FailAboutAnother))
		r.s.Engine.Again(*r.now, model.Job{Kind: model.KWhoAmI})
		r.run(10*time.Second, true, nil)
		if r.s.Engine.Stopped() != model.NotThisKey {
			t.Fatal("not stopped")
		}
		r.f.Set("whoami", nil)
		r.at = nil
		from := *r.now
		if !r.s.Retry(from) {
			t.Fatal("r did not ask")
		}
		r.run(30*time.Second, true, nil)
		r.want("after r", from, 0)
	})
}

// TestAllBackupsHang: a read of the backups under all that gets no
// answer for 30 s, the client's limit, is followed by the alerts' read,
// and is not made again within 60 s.
func TestAllBackupsHang(t *testing.T) {
	r := allBackups(t, 0)
	r.run(90*time.Second, true, nil)
	e := r.s.Engine
	take := func(d time.Duration) (j model.Job) {
		t.Helper()
		for end := r.now.Add(d); r.now.Before(end); *r.now = r.now.Add(100 * time.Millisecond) {
			e.Tick(*r.now)
			e.Touch(*r.now)
			if j, ok, _ := e.Take(*r.now); ok {
				return j
			}
		}
		t.Fatalf("no read in %s", d)
		return j
	}
	answer := func(j model.Job) {
		apply, err := r.s.Fetch(t.Context(), r.f, j)
		apply()
		e.Done(j, *r.now, err)
	}
	for j := take(time.Minute); j != backupsJob; j = take(time.Minute) {
		answer(j)
	}
	for range 30 {
		*r.now = r.now.Add(time.Second)
		e.Tick(*r.now)
		e.Touch(*r.now)
	}
	r.f.Set("backups", fail(model.FailNoAnswer))
	answer(backupsJob)
	r.f.Set("backups", nil)
	failed := *r.now
	next := take(time.Second)
	if next.Kind != model.KBoxAlerts {
		t.Errorf("after the hang the next read is %v, want the box's alerts", next)
	}
	answer(next)
	r.at = nil
	r.run(65*time.Second, true, nil)
	r.want("after the hang", failed, model.AllBackupsEvery)
}
