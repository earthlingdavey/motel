package model_test

import (
	"fmt"
	"hash/fnv"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/smallhoursorg/motel/client/internal/termtext"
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
	t.Parallel()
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
// After a change of seat, and a pause's end under all, the alerts are
// spread over the second round (spreadOver). The changes to a selected
// box stop at 20 apps: with more the rate holds some alerts back for
// longer than this allows (TestSeatCountNotOld has their count).
func TestSeatChange(t *testing.T) {
	t.Parallel()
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

// TestSeatToOther: a change from all to another box, 7 s into the
// list's minute, which TestSeatChange walks only without the race
// detector. With the places of the cycle under all, shorter than the
// one the box is then read in, the alerts would come together.
func TestSeatToOther(t *testing.T) {
	t.Parallel()
	seatChange(t, 20, model.SeatAll, model.SeatOther, false, 7*time.Second)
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
	bad := 0
	check := func() {
		if old := readsOld(s, *now); old != "" && bad < 3 {
			bad++
			t.Errorf("+%s after the move: %s", now.Sub(move), old)
		}
	}
	paced(s, f, now, move.Add(3*time.Minute), true, check, note, check)
	ownBucket(t, reads)

	watch := watchReads(n)
	every := e.WatchInterval(watch[0], *now)
	first := map[model.Job]time.Time{}
	for _, c := range reads[mark:] {
		if !slices.Contains(watch, c.j) {
			continue
		}
		if _, ok := first[c.j]; !ok {
			first[c.j] = c.at
		}
	}
	for _, j := range watch {
		if by := maxT(move, before[j].Add(every)); first[j].IsZero() || first[j].Sub(by) > 3*time.Second {
			t.Errorf("%+v read at +%s after the move, its last answer at +%s, its interval %s", j, first[j].Sub(move), before[j].Sub(move), every)
		}
	}
	if n >= 18 && (from != to || to == model.SeatAll) {
		spreadOver(t, reads, watch, move.Add(every), every)
	}
}

// spreadOver fails unless the watch's reads are spread over the round
// from from, not made together: each quarter of it has a quarter of
// them, or one more or fewer.
func spreadOver(t *testing.T, reads []call, watch []model.Job, from time.Time, every time.Duration) {
	t.Helper()
	quarters, n := [4]int{}, len(watch)
	for _, c := range reads {
		if !c.at.Before(from) && c.at.Before(from.Add(every)) && slices.Contains(watch, c.j) {
			quarters[4*c.at.Sub(from)/every]++
		}
	}
	for q, got := range quarters {
		if 4*got < n-4 || 4*got > n+4 {
			t.Errorf("quarter %d of the round has %d of the %d alerts reads", q+1, got, n)
		}
	}
}

// TestCycleUnderAll: under all, every way the cycle of the apps' alerts
// changes but a change of seat after a key, a pause's end by a key
// (TestSeatChange), and a 429, after which the count can read old
// (client/README.md, the accepted row on all the boxes). The cycle follows
// the number of alerts read, the pause and the watch; alerts refused are
// not read, and whoami's next answer asks them again with no list read.
// In the four minutes after each no count reads old. After a move that
// ends a pause the alerts are spread over the second round too
// (spreadOver).
func TestCycleUnderAll(t *testing.T) {
	t.Parallel()
	type run struct {
		s   *model.Session
		f   *demo.Fake
		now *time.Time
	}
	quiet := func(r run, d time.Duration) {
		paced(r.s, r.f, r.now, r.now.Add(d), false, nil, func(model.Job) {}, func() {})
	}
	others := func(n int) (out []string) {
		for _, a := range names(n) {
			out = append(out, "new-"+a)
		}
		return out
	}
	again := func(r run) { r.s.Engine.Again(*r.now, model.Job{Kind: model.KWhoAmI}) }
	const (
		start      = "a start"
		grantsLost = "grants lost on half"
		pause      = "a pause starts"
		move       = "a move after a pause, with no key before it"
	)
	for _, c := range []struct {
		name string
		// before is the apps listed at first and after those from the
		// change on, each granted; boxBefore and boxAfter say that the
		// person is a viewer of the box instead.
		before, after       func(n int) []string
		boxBefore, boxAfter bool
		// change makes what of the change the box's answers do not.
		change func(r run)
	}{
		{name: start, after: names},
		{name: "the list grows", before: func(int) []string { return names(5) }, after: names},
		{name: "the list grows by one", before: func(n int) []string { return names(n - 1) }, after: names},
		{name: "the list shrinks", before: names, after: func(int) []string { return names(5) }},
		{name: "the list replaced", before: names, after: others},
		{name: "a viewer becomes a grantee", before: names, after: names, boxBefore: true, change: again},
		{name: "a grantee becomes a viewer", before: names, after: names, boxAfter: true, change: again},
		{name: grantsLost, before: names, after: names, change: func(r run) {
			for i, a := range names(40) {
				if i%2 == 0 {
					r.f.Set("alerts:"+a, fail(model.FailForbidden))
				}
			}
		}},
		{name: "grants lost on all, then given back", before: names, after: names, change: func(r run) {
			for _, a := range names(40) {
				r.f.Set("alerts:"+a, fail(model.FailForbidden))
			}
			paced(r.s, r.f, r.now, r.now.Add(3*time.Minute), true, nil, func(model.Job) {}, func() {})
			for _, a := range names(40) {
				r.f.Set("alerts:"+a, nil)
			}
			again(r)
		}},
		{name: pause, before: names, after: names, change: func(r run) { quiet(r, model.Idle) }},
		{name: move, before: names, after: names, change: func(r run) {
			r.s.Engine.Sit(model.SeatOther, *r.now)
			quiet(r, model.Idle+2*time.Minute)
			r.s.Engine.Sit(model.SeatAll, *r.now)
		}},
	} {
		for _, n := range cycleApps {
			t.Run(fmt.Sprintf("%s, %d apps", c.name, n), func(t *testing.T) {
				s, f, now := session(t)
				set := func(apps []string, box bool) {
					grant(f, slices.Concat(names(40), others(40)), apps)
					if box {
						f.Body("whoami.json", viewer(`{"role":"viewer","scope":"box"}`))
						f.Body("box-alerts.json", alerts(false))
					}
				}
				s.Engine.Sit(model.SeatAll, t0)
				if c.before != nil {
					set(c.before(n), c.boxBefore)
					paced(s, f, now, t0.Add(5*time.Minute+10*time.Second), true, nil, func(model.Job) {}, func() {})
				}
				set(c.after(n), c.boxAfter)
				if c.change != nil {
					c.change(run{s, f, now})
				}
				from, bad := *now, false
				var reads []call
				paced(s, f, now, from.Add(4*time.Minute), c.name != pause, func() {
					if a := s.StatusAt(*now).Alerts; a == model.AlertsQuietOld && !bad {
						bad = true
						t.Errorf("+%s: the count reads old", now.Sub(from))
					}
				}, func(j model.Job) { reads = append(reads, call{j, *now}) }, func() {})
				if a := s.StatusAt(*now).Alerts; a != model.AlertsQuiet && c.name != grantsLost {
					t.Errorf("at the end the count is %v, want quiet", a)
				}
				if every := s.Engine.WatchInterval(watchReads(n)[0], *now); c.name == move && n >= 18 {
					spreadOver(t, reads, watchReads(n), from.Add(every), every)
				}
			})
		}
	}
}

// TestSeatIntervals: an app's alerts' interval in the two seats nothing
// is open in, where the budget does not set it and where it does, and
// with half the apps' alerts refused, which are not read. An app's
// screen and its logs, open when the box was left, take nothing from the
// budget: counted, they would make every interval here longer.
func TestSeatIntervals(t *testing.T) {
	t.Parallel()
	left := (model.Rate - 1/model.AppsEvery.Seconds()) * 0.85
	need := func(reads float64) time.Duration { return time.Duration(reads / left * float64(time.Second)) }
	for _, c := range []struct {
		seat    model.Seat
		apps    int
		refused int
		want    time.Duration
	}{
		{model.SeatOther, 20, 0, model.PausedWatchEvery},
		// Forty statuses and forty alerts.
		{model.SeatOther, 40, 0, need(80)},
		{model.SeatAll, 18, 0, model.WatchEvery},
		{model.SeatAll, 20, 0, need(20)},
		{model.SeatAll, 40, 0, need(40)},
		{model.SeatAll, 40, 20, need(20)},
	} {
		s, f, now := granted(t, c.apps)
		for _, a := range names(c.apps)[c.apps-c.refused:] {
			f.Set("alerts:"+a, fail(model.FailForbidden))
		}
		s.Engine.Focus("app-0", t0)
		s.Engine.AlertsOpen("app-0", t0)
		s.LogsShown("app-0", t0)
		s.Engine.Sit(c.seat, t0)
		paced(s, f, now, t0.Add(2*time.Minute), true, nil, func(model.Job) {}, func() {})
		if got := s.Engine.WatchInterval(model.Job{Kind: model.KAlerts, App: "app-1"}, *now); (got - c.want).Abs() > time.Millisecond {
			t.Errorf("seat %d, %d apps, %d refused: the alerts every %s, want %s", c.seat, c.apps, c.refused, got, c.want)
		}
	}
}

// TestSeatReadsRecorded: every read, and its time, of a selected box and
// of another box, with app grants, through a start, alerts refused on
// half the apps and allowed again, a pause and two minutes after it:
// the sums were recorded without SeatAll, another box's at 1076efbd and
// a selected box's at 97ec7f59 (#770). A change meant to alter these
// reads records them again.
func TestSeatReadsRecorded(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		seat model.Seat
		apps int
		want string
	}{
		{model.SeatSelected, 28, "9a26fd1957722c9f"},
		{model.SeatOther, 40, "5d849274c98bbc19"},
	} {
		s, f, now := granted(t, c.apps)
		s.Engine.Sit(c.seat, t0)
		h := fnv.New64a()
		read := func(j model.Job) {
			// To the millisecond: the last bit of the bucket's sums differs
			// from one architecture to another.
			_, _ = fmt.Fprintf(h, "%v@%d;", j, now.Sub(t0).Round(time.Millisecond))
		}
		for _, err := range []error{nil, fail(model.FailForbidden), nil} {
			for i, a := range names(c.apps) {
				if i%2 == 0 {
					f.Set("alerts:"+a, err)
				}
			}
			s.Engine.Again(*now, model.Job{Kind: model.KWhoAmI})
			paced(s, f, now, now.Add(140*time.Second), true, nil, read, func() {})
		}
		paced(s, f, now, now.Add(model.Idle+80*time.Second), false, nil, read, func() {})
		paced(s, f, now, now.Add(2*time.Minute), true, nil, read, func() {})
		if got := fmt.Sprintf("%x", h.Sum64()); got != c.want {
			t.Errorf("seat %d, %d apps: the reads' sum is %s, want %s", c.seat, c.apps, got, c.want)
		}
	}
}

// TestSeatChangeSoon: 28 apps, whose first alerts reads under all spend
// the bucket. A box selected 5 s after the start has every status read,
// and under all again 20 s later its count reads fresh for good, each
// within a minute of its move.
func TestSeatChangeSoon(t *testing.T) {
	t.Parallel()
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

// TestPauseReads: ten minutes into a pause and for the hour after, with
// nothing open, an app's screen and the logs, for a person with no
// grant, a viewer of the box and app grants. In a run of several boxes a
// box reads its list 60 times in the hour, selected or not, and at every
// second the list is not old and its apps are known. A box never told of
// a seat, a run of one, reads its list only under app grants, where it
// says which apps are watched; its other reads are the selected box's.
func TestPauseReads(t *testing.T) {
	t.Parallel()
	const none = -1
	for _, n := range append([]int{none, 0}, pauseGrants...) {
		alone := map[string]map[model.Kind]int{}
		for _, seat := range []string{"one box", "selected", "other"} {
			for _, open := range []string{"nothing", "app", "logs"} {
				t.Run(fmt.Sprintf("%d grants, %s, %s open", n, seat, open), func(t *testing.T) {
					s, f, now := watchedBy(t, max(n, 0))
					if n == none {
						f.Body("whoami.json", viewer(""))
					}
					listed(f, max(n, 1))
					e := s.Engine
					switch seat {
					case "selected":
						e.Sit(model.SeatSelected, t0)
					case "other":
						e.Sit(model.SeatOther, t0)
					}
					paced(s, f, now, t0.Add(2*time.Minute), true, nil, func(model.Job) {}, func() {})
					switch open {
					case "app":
						e.Focus("app-0", *now)
						e.AlertsOpen("app-0", *now)
					case "logs":
						s.LogsShown("app-0", *now)
					}
					// check is called as each read is taken, where the list is
					// oldest, and at each second (paceCheckEvery).
					bad := 0
					check := func() {
						if l := s.LookAt(*now); seat != "one box" && (l.Look != model.LookKnown || l.Old) && bad < 3 {
							bad++
							t.Errorf("+%s: the list says %+v", now.Sub(t0), l)
						}
					}
					each := func() {
						if now.Sub(t0)%paceCheckEvery == 0 {
							check()
						}
					}
					paced(s, f, now, now.Add(model.Idle), false, check, func(model.Job) {}, each)
					if !e.Idle(*now) {
						t.Fatal("not paused")
					}
					got := map[model.Kind]int{}
					paced(s, f, now, now.Add(time.Hour), false, check, func(j model.Job) { got[j.Kind]++ }, each)
					lists, watch := 60, []model.Kind{model.KAlerts}
					switch n {
					case none:
						watch = nil
					case 0:
						watch = []model.Kind{model.KBoxAlerts}
					}
					if seat == "one box" && n <= 0 {
						lists = 0
					}
					if got[model.KWhoAmI] != 12 || got[model.KApps] != lists {
						t.Errorf("whoami read %d times and the list %d, want 12 and %d", got[model.KWhoAmI], got[model.KApps], lists)
					}
					delete(got, model.KWhoAmI)
					delete(got, model.KApps)
					if kinds := slices.Collect(maps.Keys(got)); !slices.Equal(kinds, watch) {
						t.Errorf("the other kinds read are %v, want %v", kinds, watch)
					}
					if seat == "one box" {
						alone[open] = got
					} else if seat == "selected" && !maps.Equal(got, alone[open]) {
						t.Errorf("the watch's reads %v, a run of one box's %v", got, alone[open])
					}
				})
			}
		}
	}
}

// listed is a list of n apps, each running, with a summary, and their
// statuses.
func listed(f *demo.Fake, n int) {
	var list []string
	for _, a := range names(n) {
		list = append(list, `{"name":"`+a+`"`+lookWell.json+`}`)
		f.Body("status/"+a+".json", `{"app":"`+a+`","phase":"idle","running":true}`)
	}
	f.Body("apps.json", `{"apps":[`+strings.Join(list, ",")+`]}`)
}

// TestMarkFollowsTheBox: the row's mark of a well box through a start, a
// pause of an hour, a sleep at the keys and in a pause, a stop and r, a
// 429, a minute with no answer, a list and then a count that fails
// alone, and a time in the other seat, for a viewer of the box and for
// app grants, selected and not. The marks come in the order written, but
// for ✖, left out where no read is answered for a minute, and the last
// within its time of the box answering again. At every second nothing is
// drawn only where the newest list and the newest count were both
// answered, no longer ago than their interval and WaitingAfter and since
// the machine last slept; and a live box draws a mark only until its
// list and its count are read again. A person with no grant is
// TestPauseReads' to hold.
func TestMarkFollowsTheBox(t *testing.T) {
	t.Parallel()
	signedOut, noAnswer := fail(model.FailSignedOut), fail(model.FailNoAnswer)
	slowed := &model.Failure{Kind: model.FailSlowed, RetryAfter: 2 * time.Minute}
	type run struct {
		s    *model.Session
		f    *demo.Fake
		now  *time.Time
		keys bool
		all  func(err error)
		on   func(d time.Duration)
		// down is that the box answers no read, and again the moment it
		// answers again.
		down  bool
		again time.Time
		slept time.Time
	}
	sleep := func(r *run) {
		*r.now = r.now.Add(2 * time.Hour)
		r.s.Engine.Tick(*r.now)
		r.again, r.slept = *r.now, *r.now
		r.on(2 * time.Minute)
	}
	// A minute and its reads: the longest a list or a count waits its turn.
	turn := model.AppsEvery + model.WaitingAfter
	for _, c := range []struct {
		name  string
		do    func(r *run, seat model.Seat)
		marks []string
		// within is how long after the box answers again nothing is drawn.
		within time.Duration
	}{
		{"a pause", func(r *run, _ model.Seat) { r.keys = false; r.on(70 * time.Minute) }, nil, 0},
		{"a sleep", func(r *run, _ model.Seat) { sleep(r) }, []string{"?", ""}, turn},
		{"a sleep in a pause", func(r *run, _ model.Seat) { r.keys = false; r.on(20 * time.Minute); sleep(r) }, []string{"?", ""}, turn},
		{"a stop", func(r *run, _ model.Seat) {
			r.all(signedOut)
			r.on(6 * time.Minute)
			r.all(nil)
			r.again = *r.now
			if !r.s.Retry(*r.now) {
				t.Fatal("r did not ask")
			}
			r.on(2 * time.Minute)
		}, []string{"✖", ""}, 10 * time.Second},
		{"a 429", func(r *run, _ model.Seat) {
			r.all(slowed)
			r.on(time.Minute)
			r.all(nil)
			r.again = r.s.Engine.SlowUntil(*r.now)
			r.on(4 * time.Minute)
		}, []string{"?", ""}, 10 * time.Second},
		{"no answer", func(r *run, _ model.Seat) {
			r.all(noAnswer)
			r.on(time.Minute)
			r.all(nil)
			r.again = *r.now
			r.on(3 * time.Minute)
		}, []string{"?", ""}, turn},
		{"the list alone not answered", func(r *run, _ model.Seat) {
			r.f.Set("apps", noAnswer)
			r.on(model.AppsEvery + time.Second)
			r.f.Set("apps", nil)
			r.again = *r.now
			r.on(3 * time.Minute)
		}, []string{"?", ""}, turn},
		{"the count alone not answered", func(r *run, _ model.Seat) {
			count := func(err error) {
				r.f.Set("box-alerts", err)
				r.f.Set("alerts:app-0", err)
			}
			count(noAnswer)
			r.on(model.PausedWatchEvery + 10*time.Second)
			count(nil)
			r.again = *r.now
			r.on(3 * time.Minute)
		}, []string{"?", ""}, turn},
		{"left and back", func(r *run, seat model.Seat) {
			r.s.Engine.Sit(model.SeatSelected+model.SeatOther-seat, *r.now)
			r.on(150 * time.Second)
			r.s.Engine.Sit(seat, *r.now)
			r.on(3 * time.Minute)
		}, nil, 0},
	} {
		for _, n := range []int{0, 3} {
			for _, seat := range []model.Seat{model.SeatSelected, model.SeatOther} {
				name := fmt.Sprintf("%s, %d apps, seat %d", c.name, n, seat)
				s, f, now := watchedBy(t, n)
				listed(f, max(n, 1))
				s.Engine.Sit(seat, t0)
				r := &run{s: s, f: f, now: now, keys: true}
				r.all = func(err error) {
					r.down = err != nil
					for _, k := range []string{"whoami", "apps", "box-alerts"} {
						f.Set(k, err)
					}
					for _, a := range names(max(n, 1)) {
						f.Set("alerts:"+a, err)
						f.Set(a, err)
					}
				}
				answered := map[model.Job]time.Time{}
				needs := append([]model.Job{{Kind: model.KApps}}, watchReads(n)...)
				var marks []string
				blank := time.Time{}
				check := func() {
					m := s.StatusAt(*now).RowCell().Text()
					if len(marks) == 0 || marks[len(marks)-1] != m {
						marks = append(marks, m)
						blank = *now
					}
					known := true
					for _, j := range needs {
						at, ok := answered[j]
						known = known && ok && !at.Before(r.slept) && now.Sub(at) <= model.PausedWatchEvery+model.WaitingAfter
					}
					if m == "" && !known {
						t.Fatalf("%s: +%s: nothing is drawn, the reads answered at %v", name, now.Sub(t0), answered)
					}
					if m != "" && known && s.StatusAt(*now).Link == model.LinkLive {
						t.Fatalf("%s: +%s: %q is drawn beside a list and a count read since", name, now.Sub(t0), m)
					}
				}
				r.on = func(d time.Duration) {
					paced(s, f, now, now.Add(d), false, nil, func(j model.Job) {
						// Between two reads of one moment no frame is drawn.
						delete(answered, j)
						if s.Engine.Misses(j) == 0 && s.Engine.Stopped() == model.Running && !s.Engine.SlowUntil(*now).After(*now) {
							answered[j] = *now
							if r.down {
								t.Errorf("%s: +%s: %+v is answered while no read is", name, now.Sub(t0), j)
							}
						}
					}, func() {
						if r.keys {
							s.Engine.Touch(*now)
						}
						s.Engine.Tick(*now)
						check()
					})
				}
				check()
				r.on(3*time.Minute + 37*time.Second)
				if want := []string{"…", ""}; !slices.Equal(marks, want) || blank.Sub(t0) > 2*time.Second {
					t.Fatalf("%s: from the start the marks are %q, the last at +%s; want %q", name, marks, blank.Sub(t0), want)
				}
				marks = []string{""}
				c.do(r, seat)
				if c.name == "no answer" {
					// ✖ comes and goes there with the reads' backoff.
					marks = slices.Compact(slices.DeleteFunc(marks, func(m string) bool { return m == "✖" }))
				}
				if want := append([]string{""}, c.marks...); !slices.Equal(marks, want) {
					t.Errorf("%s: the marks are %q, want %q", name, marks, want)
				}
				if c.within > 0 && blank.Sub(r.again) > c.within {
					t.Errorf("%s: nothing is drawn from %s after the box answers again, want within %s", name, blank.Sub(r.again), c.within)
				}
			}
		}
	}
}

// TestNothingWatchedInAPause: a box in a run of several where this person
// has no grant, or one on an app not listed. In an hour's pause its mark
// is ·, the list says not watched and the crumb counts it as that. Where
// whoami's answer may no longer hold it is not: with whoami's read alone
// failing or refused, or no read answered, no frame past the first miss
// has · until whoami is answered again. A grant given in the pause has
// the count watched within whoami's interval, and one taken away gives ·
// again. A viewer whose count alone is not answered is not known.
func TestNothingWatchedInAPause(t *testing.T) {
	t.Parallel()
	const elsewhere = `{"role":"viewer","scope":"app:elsewhere"}`
	const ofBox = `{"role":"viewer","scope":"box"}`
	noAnswer, refused := fail(model.FailNoAnswer), fail(model.FailThis)
	set := func(err error, reads ...string) func(*demo.Fake) {
		return func(f *demo.Fake) {
			for _, r := range reads {
				f.Set(r, err)
			}
		}
	}
	grants := func(roles string) func(*demo.Fake) {
		return func(f *demo.Fake) { f.Body("whoami.json", viewer(roles)) }
	}
	turn := model.MeAlways + model.WaitingAfter
	for _, c := range []struct {
		name, roles string
		do          func(*demo.Fake)
		// marks are those it may have once whoami's next read is past.
		marks []string
		crumb string
		// then undoes do, and gives · again.
		then func(*demo.Fake)
	}{
		{"nothing changes", "", func(*demo.Fake) {}, []string{"·"}, "1 boxes · 1 not watched · worst first", func(*demo.Fake) {}},
		{"a grant on an app not listed", elsewhere, func(*demo.Fake) {}, []string{"·"}, "1 boxes · 1 not watched · worst first", func(*demo.Fake) {}},
		{"whoami not answered", "", set(noAnswer, "whoami"), []string{"?", "✖"}, "", set(nil, "whoami")},
		{"whoami refused", "", set(refused, "whoami"), []string{"?"}, "1 boxes · 1 not known · worst first", set(nil, "whoami")},
		{"no read answered", "", set(noAnswer, "whoami", "apps"), []string{"?", "✖"}, "1 boxes · 1 needs a look · worst first", set(nil, "whoami", "apps")},
		{"a grant given", "", grants(ofBox), []string{""}, "1 boxes · 0 need a look · worst first", grants("")},
		{"a viewer's count not answered", ofBox, set(noAnswer, "box-alerts"), []string{"?", "✖"}, "", nil},
	} {
		s, f, now := watchedBy(t, 0)
		listed(f, 1)
		f.Body("box-alerts.json", `{"monitor":"on","alerts":[],"silences":[]}`)
		grants(c.roles)(f)
		s.Engine.Sit(model.SeatOther, t0)
		view := func() model.BoxesView {
			return model.NewBoxesView([]*model.Session{s}, []model.BoxStatus{s.StatusAt(*now)}, 80, runes)
		}
		run := func(d time.Duration, keys bool, each func(mark string)) {
			paced(s, f, now, now.Add(d), keys, nil, func(model.Job) {}, func() {
				s.Engine.Tick(*now)
				each(s.StatusAt(*now).RowCell().Text())
			})
		}
		any := func(string) {}
		unwatched := func(when string) func(string) {
			return func(mark string) {
				if v := view(); mark != "·" || v.Rows[0].Cells[model.BoxColAlerts].Text() != "not watched" {
					t.Fatalf("%s, %s, +%s: the mark is %q and ALERTS %q", c.name, when, now.Sub(t0), mark, v.Rows[0].Cells[model.BoxColAlerts].Text())
				}
			}
		}
		run(time.Minute, true, any)
		if c.roles != ofBox {
			run(2*time.Minute, true, unwatched("at the keys"))
			run(model.Idle+time.Hour, false, unwatched("in the pause"))
		} else {
			run(model.Idle+time.Hour, false, any)
		}
		c.do(f)
		run(turn, false, any)
		last := ""
		run(20*time.Minute, false, func(mark string) {
			if last = mark; !slices.Contains(c.marks, mark) {
				t.Fatalf("%s, +%s: the mark is %q, want one of %q", c.name, now.Sub(t0), mark, c.marks)
			}
		})
		if got := view().Summary.Text(); c.crumb != "" && got != c.crumb {
			t.Errorf("%s: the mark is %q and the crumb %q, want %q", c.name, last, got, c.crumb)
		}
		if c.then != nil {
			c.then(f)
			run(turn, false, any)
			run(20*time.Minute, false, unwatched("undone"))
		}
	}
}

// TestMeSaysThePausesReads: in a run of one box and of several who am I's
// token sentence names each kind of read an hour of a pause makes, and no
// other, for a person with no grant, a viewer of the box and app grants,
// in the seat it is drawn in. Past the pause's first minute, in which
// each app's alerts move to their place in the slower cycle, no read is
// made twice within a minute. The sentence is whole from 60 columns up.
func TestMeSaysThePausesReads(t *testing.T) {
	t.Parallel()
	words := map[model.Kind]string{model.KWhoAmI: "who you are", model.KApps: "the list of apps", model.KBoxAlerts: "the alerts", model.KAlerts: "the alerts"}
	for _, c := range []struct {
		name    string
		n       int
		several bool
		says    string
	}{
		{"no grant", -1, true, "who you are and the list of apps"},
		{"a viewer of the box", 0, true, "who you are, the list of apps and the alerts"},
		{"app grants", 3, true, "who you are, the list of apps and the alerts"},
		{"no grant, one box", -1, false, "who you are"},
		{"a viewer of the box, one box", 0, false, "who you are and the alerts"},
		{"app grants, one box", 3, false, "who you are, the list of apps and the alerts"},
	} {
		s, f, now := watchedBy(t, max(c.n, 0))
		if c.n < 0 {
			f.Body("whoami.json", viewer(""))
		}
		if c.several {
			s.Engine.Sit(model.SeatSelected, t0)
		}
		s.TokenExpires = func() time.Time { return now.Add(9 * time.Minute) }
		paced(s, f, now, t0.Add(2*time.Minute), true, nil, func(model.Job) {}, func() {})
		paced(s, f, now, now.Add(model.Idle), false, nil, func(model.Job) {}, func() {})
		settled := now.Add(time.Minute)
		read, last := map[string]bool{}, map[model.Job]time.Time{}
		paced(s, f, now, now.Add(time.Hour), false, nil, func(j model.Job) {
			if at, ok := last[j]; ok && now.After(settled) && now.Sub(at) < 59*time.Second {
				t.Errorf("%s: %+v is read again after %s", c.name, j, now.Sub(at))
			}
			last[j] = *now
			w := words[j.Kind]
			if w == "" {
				w = fmt.Sprintf("a read of kind %d", j.Kind)
			}
			read[w] = true
		}, func() {})
		said := map[string]bool{}
		for _, w := range strings.Split(strings.ReplaceAll(c.says, " and ", ", "), ", ") {
			said[w] = true
		}
		if !maps.Equal(read, said) {
			t.Errorf("%s: a pause reads %v, the sentence names %v", c.name, read, said)
		}
		// Whole: from the token's line before it to the grants after it.
		then := " are read, soon each at most once a minute, and it is signed for them"
		if c.says == "who you are" {
			then = " is read, and it is signed for it"
		}
		want := "(9m left) signed again a minute before it ends; after ten idle minutes only " + c.says + then + " from here you may"
		for _, w := range []int{60, 80, 100, 120} {
			var text []string
			for _, l := range s.MeViewFit(*now, w, func(t termtext.Text) int { return len([]rune(t.String())) }) {
				if n := len([]rune(l.Text())); n > w {
					t.Errorf("%s at %d: a line of %d cells: %q", c.name, w, n, l.Text())
				}
				text = append(text, l.Text())
			}
			if got := strings.Join(strings.Fields(strings.Join(text, " ")), " "); !strings.Contains(got, want) {
				t.Errorf("%s at %d: who am I says\n%s\nwant\n%s", c.name, w, got, want)
			}
		}
	}
}

// seatMove is one step of a time away: the key, then the seat, then d
// there, with a person at the keys or no key pressed.
type seatMove struct {
	seat model.Seat
	d    time.Duration
	keys bool
}

// seatWays are the ways a selected box is away and comes back: each
// change of seat, straight or through the third seat, and a pause in
// each seat, whose first key stays there, or is the next move's. Each
// step but the last is short, a step in a pause longer than Idle by
// short.
func seatWays(short, last time.Duration) map[string][]seatMove {
	const sel, all, other = model.SeatSelected, model.SeatAll, model.SeatOther
	pause := model.Idle + short
	return map[string][]seatMove{
		"all":                      {{all, last, true}},
		"other":                    {{other, last, true}},
		"all, other":               {{all, short, true}, {other, last, true}},
		"other, all":               {{other, short, true}, {all, last, true}},
		"all, other, all":          {{all, short, true}, {other, short, true}, {all, last, true}},
		"paused":                   {{sel, model.Idle + last, false}},
		"paused, all":              {{sel, pause, false}, {all, last, true}},
		"paused, other":            {{sel, pause, false}, {other, last, true}},
		"all, paused there":        {{all, pause, false}, {all, last, true}},
		"other, paused there":      {{other, pause, false}, {other, last, true}},
		"all paused, back":         {{all, model.Idle + last, false}},
		"all paused, other paused": {{all, pause, false}, {other, model.Idle + last, false}},
	}
}

// goThrough makes a way's steps, each read answered lat after it is
// asked, and selects the box again; each is called every second.
func goThrough(s *model.Session, f *demo.Fake, now *time.Time, way []seatMove, lat time.Duration, each func()) {
	for _, m := range append(slices.Clone(way), seatMove{seat: model.SeatSelected}) {
		s.Engine.Touch(*now)
		s.Engine.Sit(m.seat, *now)
		pacedFor(s, f, now, m.d, lat, m.keys, each)
	}
}

// firstStatus is how long after now the first status of n apps is read,
// a person at the keys, within 5 minutes.
func firstStatus(s *model.Session, f *demo.Fake, now *time.Time, n int, lat time.Duration) time.Duration {
	from, waited := *now, time.Duration(-1)
	pacedFor(s, f, now, 5*time.Minute, lat, true, func() {
		for _, a := range names(n) {
			if at := s.ReadOf(model.Job{Kind: model.KStatus, App: a}, *now).At; waited < 0 && at.After(from) {
				waited = at.Sub(from)
			}
		}
	})
	return waited
}

// TestSeatAwayKeepsTheWait: for app grants, at 2 s a read, a status is
// read within an interval of the box's return however it was away
// (seatWays), 40 s in each seat on the way: what the statuses waited before
// it left still counts, and time in one seat is left out once
// (TestAwayKeepsTheWait has #764's ways, without all).
func TestSeatAwayKeepsTheWait(t *testing.T) {
	t.Parallel()
	const lat, n = 2 * time.Second, 28
	for name, way := range seatWays(40*time.Second, 5*time.Second) {
		s, f, now := granted(t, n)
		pacedFor(s, f, now, 3*time.Minute+14*time.Second, lat, true, func() {})
		goThrough(s, f, now, way, lat, func() {})
		if waited, every := firstStatus(s, f, now, n, lat), s.Engine.Interval("app-1"); waited < 0 || waited > every {
			t.Errorf("%s: the first status read %s after the return, every %s", name, waited, every)
		}
	}
}

// TestSeatAwayIsNoWait: for app grants, the statuses read on time before
// the box left and reads slow after its return, so that alerts are
// always due: however it was away (seatWays), four minutes or more, the
// first status lets the alerts ahead for two intervals from the return.
// The time in every seat but SeatSelected, and a pause, is not waited,
// since no status is read in it.
func TestSeatAwayIsNoWait(t *testing.T) {
	t.Parallel()
	const n = 28
	for name, way := range seatWays(time.Minute, 4*time.Minute) {
		s, f, now := granted(t, n)
		pacedFor(s, f, now, 3*time.Minute, 0, true, func() {})
		goThrough(s, f, now, way, 0, func() {})
		if waited, every := firstStatus(s, f, now, n, 2*time.Second), s.Engine.Interval("app-1"); waited < 2*every || waited > 3*every+20*time.Second {
			t.Errorf("%s: the first status read %s after the return, every %s", name, waited, every)
		}
	}
}

// TestSeatAwayLogsFirst: for app grants, at 2 s a read, with the logs of
// an app that always leaves lines open, the lines are read within three
// reads of the box's return, however it was away (seatWays), not behind
// the alerts due by then.
func TestSeatAwayLogsFirst(t *testing.T) {
	t.Parallel()
	const lat = 2 * time.Second
	for name, way := range seatWays(3*time.Second, time.Minute) {
		s, f, now := granted(t, 28)
		more := func() {
			f.Body("logs/app-0.json", `{"kept":"on","lines":[],"more":true,"gap":false,"cursor":"`+now.String()+`"}`)
		}
		pacedFor(s, f, now, 3*time.Minute, lat, true, more)
		s.LogsShown("app-0", *now)
		pacedFor(s, f, now, time.Minute, lat, true, more)
		goThrough(s, f, now, way, lat, more)
		from := *now
		pacedFor(s, f, now, 3*lat, lat, true, more)
		if at := s.ReadOf(model.Job{Kind: model.KLogs, App: "app-0"}, *now).At; !at.After(from) {
			t.Errorf("%s: the lines not read in the %s after the return, last read %s before", name, 3*lat, from.Sub(at))
		}
	}
}

// TestSeatOrder: for app grants, with every read overdue, the reads in
// each seat, and once a box is selected again from each of the others,
// go in the order a run of one box takes them
// (TestWatchAppsAheadOfStatuses): the alerts, longest unread first,
// then the statuses, longest unread first; an app new to the list has
// its status read before them all, and its alerts in their turn. In the
// two seats that read no status, that one is not read, and holds no
// alerts back.
func TestSeatOrder(t *testing.T) {
	t.Parallel()
	const old = 5
	for _, c := range []struct{ stay, read model.Seat }{
		{model.SeatSelected, model.SeatSelected},
		{model.SeatAll, model.SeatAll},
		{model.SeatOther, model.SeatOther},
		{model.SeatAll, model.SeatSelected},
		{model.SeatOther, model.SeatSelected},
	} {
		for _, add := range [][]string{nil, {"new"}} {
			t.Run(fmt.Sprintf("seat %d to %d, %d never asked", c.stay, c.read, len(add)), func(t *testing.T) {
				e := model.NewEngine(t0)
				e.SetWatch(model.WatchApps, t0)
				at := map[model.Job]time.Time{}
				note := func(calls []call) {
					for _, cl := range calls {
						at[cl.j] = cl.at
					}
				}
				note(sim(e, names(old), t0, 2*time.Minute, 0, ok))
				e.Sit(c.stay, t0.Add(2*time.Minute))
				note(sim(e, names(old), t0.Add(2*time.Minute), 2*time.Minute, 0, ok))
				now := t0.Add(7 * time.Minute)
				e.Touch(now)
				e.Sit(c.read, now)
				e.SetApps(append(names(old), add...), now)
				var got []model.Job
				added := 0
				for {
					j, taken, _ := e.Take(now)
					if !taken {
						break
					}
					if j.Kind == model.KAlerts && j.App == "new" {
						added++
					} else if j.Kind == model.KStatus || j.Kind == model.KAlerts {
						got = append(got, j)
					}
					e.Done(j, now, nil)
				}
				var want []model.Job
				longest := func(k model.Kind) {
					var js []model.Job
					for _, a := range names(old) {
						js = append(js, model.Job{Kind: k, App: a})
					}
					slices.SortFunc(js, func(a, b model.Job) int { return at[a].Compare(at[b]) })
					want = append(want, js...)
				}
				for _, a := range add {
					if c.read == model.SeatSelected {
						want = append(want, model.Job{Kind: model.KStatus, App: a})
					}
				}
				longest(model.KAlerts)
				if c.read == model.SeatSelected {
					longest(model.KStatus)
				}
				if !slices.Equal(got, want) || added != len(add) {
					t.Errorf("read\n%v, want\n%v; the new app's alerts read %d times", got, want, added)
				}
			})
		}
	}
}

// TestSeatCountNotOld: for app grants on more apps than the budget
// reads every 30 s, a box selected after one or five minutes under all:
// its count does not read old in the three minutes after, while the box
// answers every read, at once or 400 ms after it is asked
// (TestReturnCountNotOld is a return from another box).
func TestSeatCountNotOld(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		away time.Duration
		apps int
		open string
		lat  time.Duration
	}{
		{time.Minute, 35, "logs", 0},
		{time.Minute, 37, "app", 0},
		{5 * time.Minute, 40, "app", 400 * time.Millisecond},
	} {
		t.Run(fmt.Sprintf("%d apps, %q open, away %s, %s a read", c.apps, c.open, c.away, c.lat), func(t *testing.T) {
			for _, off := range []time.Duration{5 * time.Second, 50 * time.Second} {
				s, f, now := granted(t, c.apps)
				e, quiet := s.Engine, func() {}
				pacedFor(s, f, now, 2*time.Minute+off, c.lat, true, quiet)
				switch c.open {
				case "app":
					e.Focus("app-0", *now)
					e.AlertsOpen("app-0", *now)
				case "logs":
					s.LogsShown("app-0", *now)
				}
				pacedFor(s, f, now, time.Minute, c.lat, true, quiet)
				e.Sit(model.SeatAll, *now)
				pacedFor(s, f, now, c.away, c.lat, true, quiet)
				move, bad := *now, 0
				e.Touch(move)
				e.Sit(model.SeatSelected, move)
				pacedFor(s, f, now, 3*time.Minute, c.lat, true, func() {
					if old := readsOld(s, *now); old != "" && bad < 3 {
						bad++
						t.Errorf("%s into the cycle, +%s: %s", off, now.Sub(move), old)
					}
				})
			}
		})
	}
}
