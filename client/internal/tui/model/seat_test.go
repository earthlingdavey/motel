package model_test

import (
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/smallhoursorg/motel/client/internal/tui/demo"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// watchedBy is a session of a viewer of the box (n 0), or of a person
// with app grants on n apps, none of them firing.
func watchedBy(t *testing.T, n int) (*model.Session, *demo.Fake, *time.Time) {
	t.Helper()
	if n == 0 {
		return watcher(t)
	}
	return granted(t, n)
}

// watchReads is the watch's reads for watchedBy's n.
func watchReads(n int) []model.Job {
	if n == 0 {
		return []model.Job{{Kind: model.KBoxAlerts}}
	}
	var out []model.Job
	for _, a := range names(n) {
		out = append(out, model.Job{Kind: model.KAlerts, App: a})
	}
	return out
}

// readsOld says what of s reads old at now: "" when its count is fresh and
// none, and its list is no older than its interval and WaitingAfter.
func readsOld(s *model.Session, now time.Time) string {
	if st := s.StatusAt(now); st.Alerts != model.AlertsQuiet {
		return fmt.Sprintf("the count is %v", st.Alerts)
	}
	if s.List == nil {
		return "there is no list"
	}
	if age := now.Sub(s.List.At); age > model.AppsEvery+model.WaitingAfter {
		return fmt.Sprintf("the list is %s old", age)
	}
	return ""
}

// seatHour is one of TestSeatHour's cases: the number of apps granted,
// 0 a viewer of the box, the reads of alerts and of statuses in the
// hour, and the alerts' interval to the second.
type seatHour struct {
	seat                   model.Seat
	apps, alerts, statuses int
	every                  time.Duration
}

// TestSeatHour: with nothing open and a person at the keys, an hour of
// reads from 3 minutes after the start, in the seat from the start: the
// numbers of phase 2's spec, 4.2, for all, and a selected box's beside
// them. No other kind is read. At every second (paceCheckEvery), and as
// each read is taken, the count and the list are fresh.
func TestSeatHour(t *testing.T) {
	for _, c := range seatHours {
		t.Run(fmt.Sprintf("seat %d, %d apps", c.seat, c.apps), func(t *testing.T) {
			s, f, now := watchedBy(t, c.apps)
			s.Engine.Sit(c.seat, t0)
			paced(s, f, now, t0.Add(3*time.Minute), true, nil, func(model.Job) {}, func() {})
			from, bad := *now, 0
			check := func() {
				if old := readsOld(s, *now); old != "" && bad < 3 {
					bad++
					t.Errorf("+%s: %s", now.Sub(from), old)
				}
			}
			got, last := map[model.Kind]int{}, map[model.Job]time.Time{}
			var widest time.Duration
			paced(s, f, now, from.Add(time.Hour), true, check, func(j model.Job) {
				got[j.Kind]++
				if at, ok := last[j]; ok && (j.Kind == model.KAlerts || j.Kind == model.KBoxAlerts) {
					widest = max(widest, now.Sub(at))
				}
				last[j] = *now
			}, func() {
				if now.Sub(from)%paceCheckEvery == 0 {
					check()
				}
			})
			want := map[model.Kind]int{model.KWhoAmI: 12, model.KApps: 60, model.KAlerts: c.alerts}
			if c.apps == 0 {
				want = map[model.Kind]int{model.KWhoAmI: 12, model.KApps: 60, model.KBoxAlerts: c.alerts}
			}
			if c.statuses > 0 {
				want[model.KStatus] = c.statuses
			}
			if !maps.Equal(got, want) {
				t.Errorf("reads by kind %v, want %v", got, want)
			}
			if widest.Round(time.Second) != c.every {
				t.Errorf("an alerts read %s after the one before it, want %s", widest, c.every)
			}
		})
	}
}

// TestSeatChange: each change of seat, and a pause's end in each seat,
// with nothing open: after five minutes in the seat before, and after a
// pause there. The key, then the move. Each alerts read is made within
// its new interval of its last answer, or in the first seconds after
// the move (the rate may hold it back); the count and the list stay
// fresh for three minutes; and the reads keep to the bucket throughout.
// After a change to a selected box or to all, and a pause's end under
// all, which lay the apps' places in the cycle again, each quarter of the second round has a quarter of
// the alerts, or one more or fewer, so they are not made together. The
// changes to a selected box stop at 20 apps: with more its count can
// read old (client/README.md, the Owed row on a box selected again,
// #764).
func TestSeatChange(t *testing.T) {
	seats := []model.Seat{model.SeatSelected, model.SeatAll, model.SeatOther}
	for _, n := range changeApps {
		for _, from := range seats {
			for _, to := range seats {
				for _, pause := range []bool{false, true} {
					if from == to && !pause || to == model.SeatSelected && n > 20 {
						continue
					}
					for _, off := range changeMoments {
						t.Run(fmt.Sprintf("%d apps, seat %d to %d, pause %v, +%s", n, from, to, pause, off), func(t *testing.T) {
							seatChange(t, n, from, to, pause, off)
						})
					}
				}
			}
		}
	}
}

func seatChange(t *testing.T, n int, from, to model.Seat, pause bool, off time.Duration) {
	s, f, now := watchedBy(t, n)
	e := s.Engine
	e.Sit(from, t0)
	last := map[model.Job]time.Time{}
	var reads []call
	note := func(j model.Job) { last[j] = *now; reads = append(reads, call{j, *now}) }
	paced(s, f, now, t0.Add(5*time.Minute+off), true, nil, note, func() {})
	if pause {
		paced(s, f, now, now.Add(model.Idle+2*time.Minute), false, nil, note, func() {})
		if !e.Idle(*now) {
			t.Fatal("not paused")
		}
	}
	move := *now
	e.Touch(move)
	e.Sit(to, move)
	before, mark := maps.Clone(last), len(reads)
	// A viewer's selected box reads no list in a pause.
	unlisted := pause && n == 0 && from == model.SeatSelected
	bad := 0
	check := func() {
		if old := readsOld(s, *now); old != "" && bad < 3 && (now.After(move) || !unlisted) {
			bad++
			t.Errorf("+%s after the move: %s", now.Sub(move), old)
		}
	}
	paced(s, f, now, move.Add(3*time.Minute), true, check, note, check)
	ownBucket(t, reads)

	watch := watchReads(n)
	every := e.WatchInterval(watch[0], *now)
	second := move.Add(every)
	quarters := [4]int{}
	first := map[model.Job]time.Time{}
	for _, c := range reads[mark:] {
		if !slices.Contains(watch, c.j) {
			continue
		}
		if _, ok := first[c.j]; !ok {
			first[c.j] = c.at
		}
		if !c.at.Before(second) && c.at.Before(second.Add(every)) {
			quarters[4*c.at.Sub(second)/every]++
		}
	}
	for _, j := range watch {
		if by := maxT(move, before[j].Add(every)); first[j].IsZero() || first[j].Sub(by) > 3*time.Second {
			t.Errorf("%+v read at +%s after the move, its last answer at +%s, its interval %s", j, first[j].Sub(move), before[j].Sub(move), every)
		}
	}
	for q, got := range quarters {
		if n >= 18 && (from != to || to == model.SeatAll) && to != model.SeatOther && (4*got < n-4 || 4*got > n+4) {
			t.Errorf("quarter %d of the second round has %d of the %d alerts reads", q+1, got, n)
		}
	}
}

// TestSeatChangeSoon: 28 apps, whose first alerts reads under all spend
// the bucket. A box selected 5 s after the start has every status read,
// and under all again 20 s later its count reads fresh for good, each
// within a minute of its move.
func TestSeatChangeSoon(t *testing.T) {
	const n = 28
	s, f, now := granted(t, n)
	e := s.Engine
	to := func(seat model.Seat) time.Time {
		e.Touch(*now)
		e.Sit(seat, *now)
		return *now
	}
	to(model.SeatAll)
	paced(s, f, now, t0.Add(5*time.Second), true, nil, func(model.Job) {}, func() {})
	move := to(model.SeatSelected)
	statuses := map[string]bool{}
	paced(s, f, now, move.Add(20*time.Second), true, nil, func(j model.Job) {
		if j.Kind == model.KStatus {
			statuses[j.App] = true
		}
	}, func() {})
	if len(statuses) != n {
		t.Errorf("%d of %d statuses read in the 20 s the box was selected", len(statuses), n)
	}
	back := to(model.SeatAll)
	check := func() {
		if old := readsOld(s, *now); old != "" && now.Sub(back) >= time.Minute {
			t.Fatalf("+%s after the return to all: %s", now.Sub(back), old)
		}
	}
	paced(s, f, now, back.Add(5*time.Minute), true, check, func(model.Job) {}, check)
}
