package model_test

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/smallhoursorg/motel/client/internal/tui/demo"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// paced runs s on the fake clock until end, each read made when it is
// due and answered at once, before (when not nil) called as it is
// taken and read told of it after; at each whole second a key is
// pressed when keys, then each is called.
func paced(s *model.Session, f *demo.Fake, now *time.Time, end time.Time, keys bool, before func(), read func(model.Job), each func()) {
	e := s.Engine
	for now.Before(end) {
		j, ok, wait := e.Take(*now)
		if ok {
			if before != nil {
				before()
			}
			apply, err := s.Fetch(context.Background(), f, j)
			apply()
			e.Done(j, *now, err)
			read(j)
			continue
		}
		tick := now.Truncate(time.Second).Add(time.Second)
		if wait > 0 && now.Add(wait).Before(tick) {
			*now = now.Add(wait)
			continue
		}
		*now = tick
		if keys {
			e.Touch(*now)
		}
		each()
	}
}

// TestSeatPace: under all, and while another box is selected, a box
// makes only whoami's, the list's and the watch's reads, whatever it had
// open (phase 2's spec, 4.1; TestSeatHour has the box selected). In each
// of the two seats, for a viewer of the box and for app grants, the box
// is left with nothing open and after each of the eleven calls that open
// a screen of one box, with the person at the keys and with the run
// paused. In the hour from 2 minutes after the move (the first reads
// after it are at the paces before it), or from 12 with the run paused
// (it pauses 10 minutes after the move's key), whoami is read 12 times,
// the list 60 and each of the watch's reads 60, under all at the keys
// 240; no other read is made. At every second (paceCheckEvery), and as
// each read is taken, the box is live, or paused once the run is, its
// count is fresh and its list no older than its interval and
// WaitingAfter. A key then pulls nothing in while another box is
// selected, and under all each of the watch's reads to WatchEvery after
// its last answer. Selected again, the watch is read within its own
// interval of its last answer, what was opened is read at once, and the
// open app's screen, its alerts and who am I at their own pace; in the
// three minutes after, the box is live and its count fresh. With sixty
// apps, whose number sets the watch's pace, the pace is the same after
// each open call.
func TestSeatPace(t *testing.T) {
	t.Parallel()
	type opener struct {
		name string
		open func(s *model.Session, app string, now time.Time)
		job  func(app string) model.Job
	}
	app := func(k model.Kind) func(string) model.Job {
		return func(a string) model.Job { return model.Job{Kind: k, App: a} }
	}
	box := func(k model.Kind) func(string) model.Job {
		return func(string) model.Job { return model.Job{Kind: k} }
	}
	opens := []opener{
		{"nothing", nil, nil},
		{"Focus", func(s *model.Session, a string, now time.Time) { s.Engine.Focus(a, now) }, app(model.KStatus)},
		{"BoxOpen", func(s *model.Session, _ string, now time.Time) { s.Engine.BoxOpen(true, now) }, box(model.KBox)},
		{"BackupsOpen", func(s *model.Session, _ string, now time.Time) { s.Engine.BackupsOpen(true, now) }, box(model.KBackups)},
		{"AlertsOpen", func(s *model.Session, a string, now time.Time) { s.Engine.AlertsOpen(a, now) }, app(model.KAlerts)},
		{"SeriesOpen", func(s *model.Session, a string, now time.Time) { s.Engine.SeriesOpen(a, "1h", now) }, func(a string) model.Job { return model.Job{Kind: model.KSeries, App: a, Range: "1h"} }},
		{"BoxSeriesOpen", func(s *model.Session, _ string, now time.Time) { s.Engine.BoxSeriesOpen("1h", now) }, func(string) model.Job { return model.Job{Kind: model.KBoxSeries, Range: "1h"} }},
		// Through the session, as the logs screen does: each whoami
		// answer tells the engine again (Session.logsAsk).
		{"LogsOpen", func(s *model.Session, a string, now time.Time) { s.LogsShown(a, now) }, app(model.KLogs)},
		{"BoxAlertsOpen", func(s *model.Session, _ string, now time.Time) { s.Engine.BoxAlertsOpen(true, now) }, box(model.KBoxAlerts)},
		{"BoxRulesOpen", func(s *model.Session, _ string, now time.Time) { s.Engine.BoxRulesOpen(true, now) }, box(model.KBoxRules)},
		{"RulesOpen", func(s *model.Session, a string, now time.Time) { s.Engine.RulesOpen(a, now) }, app(model.KRules)},
		{"MeOpen", func(s *model.Session, _ string, now time.Time) { s.Engine.MeOpen(true, now) }, box(model.KWhoAmI)},
	}
	whoami, list := model.Job{Kind: model.KWhoAmI}, model.Job{Kind: model.KApps}
	watches := []struct {
		name string
		seat model.Seat
		// apps is the number of apps granted, 0 a viewer of the box.
		apps int
		app  string
		// every is the watch's pace at the keys.
		every time.Duration
	}{
		{"other/viewer", model.SeatOther, 0, "blog", model.PausedWatchEvery},
		{"other/grants", model.SeatOther, 3, "app-0", model.PausedWatchEvery},
		{"all/viewer", model.SeatAll, 0, "blog", model.WatchEvery},
		{"all/grants", model.SeatAll, 3, "app-0", model.WatchEvery},
	}
	for _, w := range watches {
		watch := watchReads(w.apps)
		for _, keys := range []bool{true, false} {
			want := map[model.Job]int{whoami: 12, list: 60}
			for _, j := range watch {
				want[j] = 60
				if keys {
					want[j] = int(time.Hour / w.every)
				}
			}
			for _, o := range opens {
				name := w.name + "/" + o.name + "/paused"
				if keys {
					name = w.name + "/" + o.name + "/keys"
				}
				t.Run(name, func(t *testing.T) {
					s, f, now := watchedBy(t, w.apps)
					e := s.Engine
					last := map[model.Job]time.Time{}
					note := func(j model.Job) { last[j] = *now }
					paced(s, f, now, t0.Add(2*time.Minute), true, nil, note, func() {})
					if st := s.StatusAt(*now); st.Link != model.LinkLive || st.Alerts != model.AlertsQuiet {
						t.Fatalf("before the move: %v, %v", st.Link, st.Alerts)
					}
					move := *now
					e.Touch(move)
					if o.open != nil {
						o.open(s, w.app, move)
					}
					e.Sit(w.seat, move)

					from := move.Add(2 * time.Minute)
					if !keys {
						from = from.Add(model.Idle)
					}
					end := from.Add(time.Hour)
					got := map[model.Job]int{}
					bad, since, back := 0, move, false
					// check reads the status. Between reads only the pause's
					// start (a whole second) changes it but for the count's
					// age, which is greatest as the next read is taken.
					check := func() {
						wantLink := model.LinkLive
						if !keys && !back && now.Sub(move) >= model.Idle {
							wantLink = model.LinkPaused
						}
						if st := s.StatusAt(*now); (st.Link != wantLink || st.Alerts != model.AlertsQuiet) && bad < 3 {
							bad++
							t.Errorf("+%s after the %s: %v, %v; want %v, %v", now.Sub(since), map[bool]string{false: "move", true: "return"}[back], st.Link, st.Alerts, wantLink, model.AlertsQuiet)
						}
						if age := now.Sub(s.List.At); !back && age > model.AppsEvery+model.WaitingAfter && bad < 3 {
							bad++
							t.Errorf("+%s after the move: the list is %s old", now.Sub(since), age)
						}
					}
					paced(s, f, now, end, keys, check, func(j model.Job) {
						if !now.Before(from) {
							got[j]++
						}
						note(j)
					}, func() {
						if now.Sub(move)%paceCheckEvery == 0 {
							check()
						}
					})
					for j, n := range got {
						if want[j] != n {
							t.Errorf("%+v read %d times in the hour, want %d", j, n, want[j])
						}
					}
					for j, n := range want {
						if got[j] == 0 {
							t.Errorf("%+v not read in the hour, want %d", j, n)
						}
					}

					// A key, the box still in its seat.
					key := *now
					e.Touch(key)
					before := map[model.Job]time.Time{}
					for _, j := range watch {
						before[j] = last[j]
					}
					first := map[model.Job]time.Time{}
					paced(s, f, now, now.Add(model.PausedWatchEvery+5*time.Second), true, nil, func(j model.Job) {
						if _, ok := first[j]; !ok {
							first[j] = *now
						}
						note(j)
					}, func() {})
					for j, at := range before {
						due := maxT(key, at.Add(w.every))
						if next, ok := first[j]; !ok || next.Before(at.Add(w.every)) || w.seat == model.SeatAll && next.Sub(due) > time.Second {
							t.Errorf("after a key, %+v read %s after its last answer, want %s, or at the key, %s after", j, next.Sub(at), w.every, key.Sub(at))
						}
					}

					// Selected again, as a move does: the key, then the move,
					// a second after the watch's read, so a watch not pulled
					// in is read well after its own interval.
					anchor, read := watch[0], false
					for limit := now.Add(model.PausedWatchEvery + 5*time.Second); !read && now.Before(limit); {
						paced(s, f, now, now.Add(time.Second), true, nil, func(j model.Job) { note(j); read = read || j == anchor }, func() {})
					}
					ret := *now
					e.Touch(ret)
					e.Sit(model.SeatSelected, ret)
					since, back = ret, true
					prev := map[model.Job]time.Time{}
					for j, at := range last {
						prev[j] = at
					}
					var reads []call
					paced(s, f, now, ret.Add(3*time.Minute), true, check, func(j model.Job) { reads = append(reads, call{j, *now}) }, func() {
						if now.Sub(ret)%paceCheckEvery == 0 {
							check()
						}
					})
					// within says j is read first by by and then every, each
					// and a little (the rate may hold a read back), in the
					// three minutes after the return.
					within := func(j model.Job, by time.Time, every time.Duration) {
						t.Helper()
						at := prev[j]
						n := 0
						for _, c := range reads {
							if c.j != j {
								continue
							}
							if n == 0 && c.at.After(by.Add(every/5)) || n > 0 && c.at.Sub(at) > every+every/5 {
								t.Errorf("%+v read at +%s after the return, the read before at +%s; want by +%s, then every %s", j, c.at.Sub(ret), at.Sub(ret), by.Sub(ret), every)
								return
							}
							at, n = c.at, n+1
						}
						if n == 0 {
							t.Errorf("%+v not read after the return", j)
						}
					}
					// due is j's own interval after its last answer, or the return.
					due := func(j model.Job, every time.Duration) time.Time {
						return maxT(ret, prev[j].Add(every))
					}
					for _, j := range watch {
						if j.Kind == model.KAlerts && j.App == w.app && o.name == "AlertsOpen" {
							continue // the open app's, below
						}
						every := e.WatchInterval(j, ret)
						within(j, due(j, every), every)
					}
					switch {
					case o.job == nil:
					case o.name == "Focus":
						within(o.job(w.app), ret, model.FocusEvery)
					case o.name == "AlertsOpen":
						within(o.job(w.app), due(o.job(w.app), model.AlertsEvery), model.AlertsEvery)
					case o.name == "MeOpen":
						within(whoami, due(whoami, model.MeEvery), model.MeEvery)
					case !slices.Contains(watch, o.job(w.app)):
						within(o.job(w.app), ret, 3*time.Minute)
					}
				})
			}
		}
	}

	// With sixty apps their number sets the watch's pace: it is the same
	// after each open call as with nothing open.
	for seat, least := range map[model.Seat]time.Duration{model.SeatOther: model.PausedWatchEvery, model.SeatAll: model.WatchEvery} {
		pace := map[string]time.Duration{}
		for _, o := range opens {
			s, f, now := granted(t, 60)
			paced(s, f, now, t0.Add(2*time.Minute), true, nil, func(model.Job) {}, func() {})
			if o.open != nil {
				o.open(s, "app-0", *now)
			}
			s.Engine.Sit(seat, *now)
			pace[o.name] = s.Engine.WatchInterval(model.Job{Kind: model.KAlerts, App: "app-1"}, *now)
			if pace[o.name] != pace["nothing"] {
				t.Errorf("seat %d, sixty apps, after %s: the watch every %s, with nothing open %s", seat, o.name, pace[o.name], pace["nothing"])
			}
		}
		if pace["nothing"] <= least {
			t.Errorf("seat %d, sixty apps: the watch every %s, which their number does not set", seat, pace["nothing"])
		}
	}
}

// TestReturnAcrossTheListsMinute: test 5's check after the return,
// walked over the list's minute. For a person with app grants on 16 to
// 40 apps, with an app's screen or the logs open, a box selected again
// two minutes after it was left, at each second of a minute (where the
// list's last read falls), is live and its count fresh as each read is
// taken in the two minutes after. The return lays the apps' places in
// their cycle for what is open (Sit), and reads no list: the list
// is never read again within AppsEvery of its last read. Up to 22 apps
// a status is read again no more than 11 s past its interval; it is read
// later when the places stay as laid for nothing open. The walk stops
// at 40 apps for its own time. The numbers walked are in returnWalk,
// fewer under -race.
func TestReturnAcrossTheListsMinute(t *testing.T) {
	t.Parallel()
	opens := []struct {
		name string
		open func(s *model.Session, now time.Time)
	}{
		{"app", func(s *model.Session, now time.Time) { s.Engine.Focus("app-0", now); s.Engine.AlertsOpen("app-0", now) }},
		{"logs", func(s *model.Session, now time.Time) { s.LogsShown("app-0", now) }},
	}
	for _, o := range opens {
		for _, n := range returnWalk[o.name] {
			bad := 0
			for off := time.Duration(0); off < time.Minute && bad < 3; off += time.Second {
				s, f, now := granted(t, n)
				e := s.Engine
				paced(s, f, now, t0.Add(2*time.Minute), true, nil, func(model.Job) {}, func() {})
				o.open(s, *now)
				e.Sit(model.SeatOther, *now)
				var list time.Time
				lists := func(j model.Job) {
					if j.Kind != model.KApps {
						return
					}
					if !list.IsZero() && now.Sub(list) < model.AppsEvery && bad < 3 {
						bad++
						t.Errorf("%s open, %d apps, back %s after the move: the list read again %s after its last read", o.name, n, 2*time.Minute+off, now.Sub(list))
					}
					list = *now
				}
				paced(s, f, now, now.Add(2*time.Minute+off), true, nil, lists, func() {})
				ret, status := *now, map[string]time.Time{}
				e.Touch(ret)
				e.Sit(model.SeatSelected, ret)
				paced(s, f, now, ret.Add(2*time.Minute), true, func() {
					if st := s.StatusAt(*now); (st.Link != model.LinkLive || st.Alerts != model.AlertsQuiet) && bad < 3 {
						bad++
						t.Errorf("%s open, %d apps, back %s after the move: +%s after the return: %v, %v", o.name, n, 2*time.Minute+off, now.Sub(ret), st.Link, st.Alerts)
					}
				}, func(j model.Job) {
					lists(j)
					if j.Kind != model.KStatus || j.App == "app-0" || n > 22 {
						return
					}
					if at, ok := status[j.App]; ok && now.Sub(at) > e.Interval(j.App)+11*time.Second && bad < 3 {
						bad++
						t.Errorf("%s open, %d apps, back %s after the move: %s's status read %s after its last read, every %s", o.name, n, 2*time.Minute+off, j.App, now.Sub(at), e.Interval(j.App))
					}
					status[j.App] = *now
				}, func() {})
			}
		}
	}
}

// goAway leaves the box for another for away, a key pressed each second
// there, and selects it again, as a move does: the key, then the move.
func goAway(s *model.Session, f *demo.Fake, now *time.Time, away, lat time.Duration) {
	s.Engine.Sit(model.SeatOther, *now)
	pacedFor(s, f, now, away, lat, true, func() {})
	s.Engine.Touch(*now)
	s.Engine.Sit(model.SeatSelected, *now)
}

// returnOpens are the screens a box is left with in the tests of a
// return under app grants.
var returnOpens = map[string]func(s *model.Session, now time.Time){
	"nothing": func(*model.Session, time.Time) {},
	"an app's screen": func(s *model.Session, now time.Time) {
		s.Engine.Focus("app-0", now)
		s.Engine.AlertsOpen("app-0", now)
	},
	"the logs": func(s *model.Session, now time.Time) { s.LogsShown("app-0", now) },
}

// TestReturnCountNotOld: for a person with app grants only, on more apps
// than the budget reads every 30 s, the count does not read old after a
// box is selected again, while the box answers every read, at once or
// 400 ms after it is asked: away 2 or 10 minutes, one of them passed
// through on the way (selected for a second, then left for two), with an
// app added on the box meanwhile, or with the clock set back after the
// return. An app added is listed while the box is not selected, or only
// after it; the count may be not known until its alerts are read, and
// its status is read. With no screen open every status is read in the
// minute after the return.
func TestReturnCountNotOld(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		apps  int
		open  string
		away  time.Duration
		lat   time.Duration
		then  string
		later bool // the app added is listed after the return
	}{
		{apps: 40, open: "nothing", away: 2 * time.Minute},
		{apps: 36, open: "nothing", away: 10 * time.Minute},
		{apps: 32, open: "an app's screen", away: 2 * time.Minute},
		{apps: 40, open: "the logs", away: 2 * time.Minute},
		{apps: 24, open: "the logs", away: 10 * time.Minute},
		{apps: 16, open: "nothing", away: 2 * time.Minute, lat: 400 * time.Millisecond},
		{apps: 28, open: "the logs", away: 2 * time.Minute, lat: 400 * time.Millisecond},
		{apps: 40, open: "an app's screen", away: 10 * time.Minute, lat: 400 * time.Millisecond},
		{apps: 40, open: "nothing", away: 10 * time.Minute, lat: 400 * time.Millisecond, then: "passed through"},
		{apps: 32, open: "an app's screen", away: 10 * time.Minute, lat: 400 * time.Millisecond, then: "passed through"},
		{apps: 40, open: "nothing", away: 5 * time.Minute, then: "added"},
		{apps: 40, open: "nothing", away: 5 * time.Minute, lat: 400 * time.Millisecond, then: "added"},
		{apps: 28, open: "the logs", away: 5 * time.Minute, then: "added"},
		{apps: 40, open: "an app's screen", away: 5 * time.Minute, then: "added", later: true},
		{apps: 40, open: "nothing", away: 5 * time.Minute, lat: 400 * time.Millisecond, then: "the clock set back"},
	} {
		name := strconv.Itoa(c.apps) + " apps, " + c.lat.String() + " a read, " + c.open + ", away " + c.away.String()
		if c.then != "" {
			name += ", " + c.then
		}
		if c.later {
			name += ", listed after"
		}
		t.Run(name, func(t *testing.T) {
			// Two places in the cycle: every one takes minutes.
			for _, off := range []time.Duration{0, 46 * time.Second} {
				s, f, now := granted(t, c.apps)
				pacedFor(s, f, now, 2*time.Minute+off, c.lat, true, func() {})
				returnOpens[c.open](s, *now)
				if c.then == "added" && !c.later {
					grant(f, append(names(c.apps), "new"), append(names(c.apps), "new"))
				}
				goAway(s, f, now, c.away, c.lat)
				returned := *now
				switch c.then {
				case "passed through":
					pacedFor(s, f, now, time.Second, c.lat, true, func() {})
					goAway(s, f, now, 2*time.Second, c.lat)
				case "added":
					grant(f, append(names(c.apps), "new"), append(names(c.apps), "new"))
				case "the clock set back":
					*now = now.Add(-back)
					returned = *now
				}
				from, old, minute := *now, 0, false
				pacedFor(s, f, now, 90*time.Second, c.lat, true, func() {
					if fw := s.Firing(*now); fw.Old || fw.Why != model.Known && c.then != "added" {
						if old++; old == 1 {
							t.Errorf("%s into the cycle, +%s: %+v", off, now.Sub(from), fw)
						}
					}
					if c.open == "nothing" && !minute && now.Sub(from) >= time.Minute {
						minute = true
						for _, a := range s.Names() {
							if s.ReadOf(model.Job{Kind: model.KStatus, App: a}, *now).At.Before(returned) && a != "new" {
								t.Errorf("%s into the cycle: %s's status not read in the minute after the return", off, a)
							}
						}
					}
				})
				if old > 0 {
					t.Errorf("%s into the cycle: old for %d s", off, old)
				}
				if c.then == "added" && s.ReadOf(model.Job{Kind: model.KStatus, App: "new"}, *now).At.IsZero() {
					t.Error("the new app's status was not read")
				}
			}
		})
	}
}

// TestFirstReturnRowsFirst: for a person with app grants only, a box of
// the run not selected since the start has its apps' alerts read and no
// status asked: at its first selection every status is read before any
// alerts, so its rows fill first, though the count may read old
// meanwhile (client/README.md, Owed).
func TestFirstReturnRowsFirst(t *testing.T) {
	t.Parallel()
	for _, n := range []int{18, 28, 40} {
		for _, away := range []time.Duration{70 * time.Second, 5 * time.Minute} {
			s, f, now := granted(t, n)
			s.Engine.Sit(model.SeatOther, *now)
			paced(s, f, now, now.Add(away), true, nil, func(model.Job) {}, func() {})
			s.Engine.Touch(*now)
			s.Engine.Sit(model.SeatSelected, *now)
			read, before := map[string]bool{}, 0
			paced(s, f, now, now.Add(time.Minute), true, nil, func(j model.Job) {
				switch {
				case j.Kind == model.KStatus:
					read[j.App] = true
				case j.Kind == model.KAlerts && len(read) < n:
					before++
				}
			}, func() {})
			if before > 0 || len(read) != n {
				t.Errorf("%d apps, first selected after %s: %d alerts read before the last status, %d statuses read", n, away, before, len(read))
			}
		}
	}
}

// TestReturnAfterAMinuteCountNotOld: for a person with app grants only,
// the count does not read old after a box left with the logs open is
// selected again, whatever the time away from 5 s to 2 minutes, and
// whether the logs were opened long before the box is left or just
// before: the alerts read meanwhile are spread evenly over the cycle
// they are read in, shorter than the one laid for the logs. At 28, 34
// and 38 apps, and at some numbers above 40, the count does read old
// with the logs opened shortly before (client/README.md, Owed).
func TestReturnAfterAMinuteCountNotOld(t *testing.T) {
	t.Parallel()
	for _, n := range []int{32, 36, 40} {
		for _, held := range []time.Duration{10 * time.Second, 30 * time.Second, time.Minute, 95 * time.Second, 5 * time.Minute} {
			for away := 5 * time.Second; away <= 2*time.Minute; away += awayStep {
				for _, off := range []time.Duration{0, 13 * time.Second, 39 * time.Second} {
					s, f, now := granted(t, n)
					pacedFor(s, f, now, 2*time.Minute+off, 0, true, func() {})
					returnOpens["the logs"](s, *now)
					pacedFor(s, f, now, held, 0, true, func() {})
					goAway(s, f, now, away, 0)
					old := 0
					pacedFor(s, f, now, 90*time.Second, 0, true, func() {
						if fw := s.Firing(*now); fw.Old || fw.Why != model.Known {
							old++
						}
					})
					if old > 0 {
						t.Errorf("%d apps, %s into the cycle, the logs open for %s, away %s: old for %d s", n, off, held, away, old)
					}
				}
			}
		}
	}
}

// TestLeftCountNotOld: for a person with app grants only, the count of a
// box left does not read old while another is selected: its alerts due
// at the leave are not put off to the places laid then. At 40 apps
// with the logs opened a minute before, it does (client/README.md,
// Owed).
func TestLeftCountNotOld(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		apps int
		open string
	}{{28, "nothing"}, {28, "the logs"}, {40, "nothing"}, {40, "an app's screen"}} {
		for off := time.Duration(0); off < time.Minute; off += 13 * time.Second {
			s, f, now := granted(t, c.apps)
			pacedFor(s, f, now, 2*time.Minute+off, 0, true, func() {})
			returnOpens[c.open](s, *now)
			pacedFor(s, f, now, time.Minute, 0, true, func() {})
			s.Engine.Sit(model.SeatOther, *now)
			old := 0
			pacedFor(s, f, now, 3*time.Minute, 0, true, func() {
				if fw := s.Firing(*now); fw.Old || fw.Why != model.Known {
					old++
				}
			})
			if old > 0 {
				t.Errorf("%d apps, %s open, %s into the cycle: old for %d s while away", c.apps, c.open, off, old)
			}
		}
	}
}

// TestReturnStatusOrder: for a person with app grants only, the statuses
// of a box selected again, all overdue, are read in the order they were
// last read.
func TestReturnStatusOrder(t *testing.T) {
	t.Parallel()
	s, f, now := granted(t, 40)
	last := map[string]time.Time{}
	e := s.Engine
	paced(s, f, now, t0.Add(2*time.Minute), true, nil, func(j model.Job) {
		if j.Kind == model.KStatus {
			last[j.App] = *now
		}
	}, func() {})
	e.Sit(model.SeatOther, *now)
	paced(s, f, now, now.Add(10*time.Minute), true, nil, func(model.Job) {}, func() {})
	e.Touch(*now)
	e.Sit(model.SeatSelected, *now)
	var before time.Time
	read := map[string]bool{}
	paced(s, f, now, now.Add(time.Minute), true, nil, func(j model.Job) {
		if j.Kind != model.KStatus || read[j.App] {
			return
		}
		if last[j.App].Before(before) {
			t.Errorf("%s read after one read later than it before the move", j.App)
		}
		before, read[j.App] = last[j.App], true
	}, func() {})
	if len(read) != 40 {
		t.Errorf("%d of 40 statuses read", len(read))
	}
}

// TestReturnStatusWaits: for a person with app grants only, reads slow
// enough that alerts are always due, the first status after a return is
// read in the third interval from it, and at the same time with the
// clock set back while the box is not selected or after the return, or
// the engine told twice that it is not.
func TestReturnStatusWaits(t *testing.T) {
	t.Parallel()
	const lat = 2 * time.Second
	var even time.Duration
	for _, step := range []string{"", "set back while away", "set back after the return", "told twice"} {
		s, f, now := granted(t, 28)
		e := s.Engine
		pacedFor(s, f, now, 2*time.Minute, 50*time.Millisecond, true, func() {})
		e.Sit(model.SeatOther, *now)
		pacedFor(s, f, now, 5*time.Minute, 50*time.Millisecond, true, func() {})
		switch step {
		case "set back while away":
			*now = now.Add(-back)
		case "told twice":
			e.Sit(model.SeatOther, *now)
		}
		pacedFor(s, f, now, 5*time.Minute, 50*time.Millisecond, true, func() {})
		e.Sit(model.SeatSelected, *now)
		if step == "set back after the return" {
			*now = now.Add(-back)
		}
		from, waited := *now, time.Duration(-1)
		pacedFor(s, f, now, 5*time.Minute, lat, true, func() {
			for _, a := range names(28) {
				if at := s.ReadOf(model.Job{Kind: model.KStatus, App: a}, *now).At; waited < 0 && at.After(from) {
					waited = at.Sub(from)
				}
			}
		})
		every := e.Interval("app-1")
		if step == "" {
			even = waited
		}
		if waited < 2*every || waited >= 3*every || (waited-even).Abs() > 6*lat {
			t.Errorf("%q: the first status read %s after the return, at an interval of %s; %s with none of these", step, waited, every, even)
		}
	}
}

// TestReturnStatusesNotStarved: for a person with app grants only, at
// 2 s a read, a box left for three seconds every minute has every status
// read again: what a status waited before the box was left still counts.
func TestReturnStatusesNotStarved(t *testing.T) {
	t.Parallel()
	for _, n := range []int{16, 28} {
		s, f, now := granted(t, n)
		pacedFor(s, f, now, 3*time.Minute, 2*time.Second, true, func() {})
		from := *now
		for now.Before(from.Add(8 * time.Minute)) {
			goAway(s, f, now, 3*time.Second, 2*time.Second)
			pacedFor(s, f, now, time.Minute, 2*time.Second, true, func() {})
		}
		for _, a := range names(n) {
			if at := s.ReadOf(model.Job{Kind: model.KStatus, App: a}, *now).At; now.Sub(at) > 6*time.Minute {
				t.Errorf("%d apps: %s's status last read %s ago", n, a, now.Sub(at))
			}
		}
	}
}

// TestAwayKeepsTheWait: for a person with app grants only, at 2 s a
// read, a status is read within an interval of the key that ends a time
// away, however the box was away: what the statuses waited before it,
// in the ten minutes with no key that lead to a pause too, still counts.
func TestAwayKeepsTheWait(t *testing.T) {
	t.Parallel()
	const lat = 2 * time.Second
	run := func(s *model.Session, f *demo.Fake, now *time.Time, d time.Duration, keys bool) {
		pacedFor(s, f, now, d, lat, keys, func() {})
	}
	leave := func(s *model.Session, f *demo.Fake, now *time.Time, d time.Duration) {
		s.Engine.Touch(*now)
		s.Engine.Sit(model.SeatOther, *now)
		run(s, f, now, d, false)
		s.Engine.Touch(*now)
		s.Engine.Sit(model.SeatSelected, *now)
	}
	for way, away := range map[string]func(*model.Session, *demo.Fake, *time.Time){
		"a pause": func(s *model.Session, f *demo.Fake, now *time.Time) {
			run(s, f, now, model.Idle+5*time.Second, false)
			s.Engine.Touch(*now)
		},
		"another box selected": func(s *model.Session, f *demo.Fake, now *time.Time) {
			leave(s, f, now, 5*time.Second)
		},
		"another box selected, and a pause there": func(s *model.Session, f *demo.Fake, now *time.Time) {
			leave(s, f, now, model.Idle+5*time.Second)
		},
		"a pause, its first key selecting another box": func(s *model.Session, f *demo.Fake, now *time.Time) {
			run(s, f, now, model.Idle+5*time.Second, false)
			leave(s, f, now, 5*time.Second)
		},
	} {
		for off := time.Duration(0); off < time.Minute; off += 7 * time.Second {
			s, f, now := granted(t, 28)
			run(s, f, now, 3*time.Minute+off, true)
			away(s, f, now)
			from, waited := *now, time.Duration(-1)
			pacedFor(s, f, now, 3*time.Minute, lat, true, func() {
				for _, a := range names(28) {
					if at := s.ReadOf(model.Job{Kind: model.KStatus, App: a}, *now).At; waited < 0 && at.After(from) {
						waited = at.Sub(from)
					}
				}
			})
			if every := s.Engine.Interval("app-1"); waited < 0 || waited > every {
				t.Errorf("%s, %s into the cycle: the first status read %s after the key, every %s", way, off, waited, every)
			}
		}
	}
}

// TestReturnLogsFirst: for a person with app grants only, at 2 s a read,
// with the logs of an app that always leaves lines open, the lines are
// read within three reads of a box selected again, and of a pause's
// first key, not behind the apps' alerts due by then.
func TestReturnLogsFirst(t *testing.T) {
	t.Parallel()
	const lat = 2 * time.Second
	for _, pause := range []bool{false, true} {
		for _, off := range []time.Duration{0, 13 * time.Second, 26 * time.Second, 39 * time.Second} {
			s, f, now := granted(t, 28)
			more := func() {
				f.Body("logs/app-0.json", `{"kept":"on","lines":[],"more":true,"gap":false,"cursor":"`+now.String()+`"}`)
			}
			pacedFor(s, f, now, 3*time.Minute+off, lat, true, more)
			s.LogsShown("app-0", *now)
			pacedFor(s, f, now, time.Minute, lat, true, more)
			if pause {
				pacedFor(s, f, now, model.Idle+2*time.Minute, lat, false, more)
				s.Engine.Touch(*now)
			} else {
				s.Engine.Sit(model.SeatOther, *now)
				pacedFor(s, f, now, 2*time.Minute, lat, true, more)
				s.Engine.Touch(*now)
				s.Engine.Sit(model.SeatSelected, *now)
			}
			from := *now
			pacedFor(s, f, now, 3*lat, lat, true, more)
			if at := s.ReadOf(model.Job{Kind: model.KLogs, App: "app-0"}, *now).At; !at.After(from) {
				t.Errorf("a pause %v, %s into the cycle: the lines not read in the %s after, last read %s before", pause, off, 3*lat, from.Sub(at))
			}
		}
	}
}

// TestReturnLinesLeftKeepTheirTurn: for a viewer of the box, and with no
// watch, at 2 s a read, the first logs read after a return, or after a
// pause's first key, due for lines left, comes after the statuses due
// before it: over ten places in the cycle some are read first. For a
// person with app grants only, none is.
func TestReturnLinesLeftKeepTheirTurn(t *testing.T) {
	t.Parallel()
	const lat = 2 * time.Second
	for _, w := range []model.Watch{model.WatchNone, model.WatchBox, model.WatchApps} {
		for _, pause := range []bool{false, true} {
			first := 0
			for off := range 10 {
				s, f, now := granted(t, 28)
				f.Body("box-alerts.json", alerts(false))
				if w == model.WatchBox {
					f.Body("whoami.json", viewer(`{"role":"viewer","scope":"box"},{"role":"logs","scope":"app:app-0"}`))
				}
				more := func() {
					f.Body("logs/app-0.json", `{"kept":"on","lines":[],"more":true,"gap":false,"cursor":"`+now.String()+`"}`)
				}
				run := func(d time.Duration, keys bool) { pacedFor(s, f, now, d, lat, keys, more) }
				run(3*time.Minute, true)
				if w == model.WatchNone {
					// No session with a grant is without a watch.
					s.Engine.SetWatch(w, *now)
				}
				s.LogsShown("app-0", *now)
				run(time.Minute+time.Duration(off)*7*time.Second, true)
				if pause {
					run(model.Idle+2*time.Minute, false)
					s.Engine.Touch(*now)
				} else {
					s.Engine.Sit(model.SeatOther, *now)
					run(2*time.Minute, true)
					s.Engine.Touch(*now)
					s.Engine.Sit(model.SeatSelected, *now)
				}
				from := *now
				after := func(k model.Kind, app string) bool {
					return s.ReadOf(model.Job{Kind: k, App: app}, *now).At.After(from)
				}
				for !after(model.KLogs, "app-0") {
					if run(lat, true); now.Sub(from) > 5*time.Minute {
						t.Fatalf("watch %v, a pause %v: the lines not read in 5 minutes", w, pause)
					}
				}
				for _, a := range names(28) {
					if after(model.KStatus, a) {
						first++
					}
				}
			}
			if (first == 0) != (w == model.WatchApps) {
				t.Errorf("watch %v, a pause %v: %d statuses read before the lines in 10 returns", w, pause, first)
			}
		}
	}
}

// TestOpenAppBackAfterReadInFlight: the open app's status read in
// flight at the move, and answered while the box is not selected, is
// read again within FocusEvery of that answer once the box is selected
// again, not at its place in the background cycle (spec 2.5, T4).
func TestOpenAppBackAfterReadInFlight(t *testing.T) {
	t.Parallel()
	e := model.NewEngine(t0)
	e.Focus("app-0", t0)
	open := model.Job{Kind: model.KStatus, App: "app-0"}
	now := t0
	for range 1000 {
		e.Touch(now)
		j, ok, wait := e.Take(now)
		if !ok {
			now = now.Add(max(wait, 100*time.Millisecond))
			continue
		}
		if j == open && now.Sub(t0) > time.Minute {
			break
		}
		if j.Kind == model.KApps {
			e.SetApps(names(12), now)
		}
		e.Done(j, now, nil)
	}
	e.Sit(model.SeatOther, now)
	now = now.Add(50 * time.Millisecond)
	e.Done(open, now, nil)
	answered := now
	now = now.Add(2 * time.Second)
	e.Touch(now)
	e.Sit(model.SeatSelected, now)
	for range 1000 {
		j, ok, wait := e.Take(now)
		if !ok {
			now = now.Add(max(wait, 100*time.Millisecond))
			continue
		}
		if j == open {
			if now.Sub(answered) > model.FocusEvery+time.Second {
				t.Errorf("read %s after the answer it had in flight at the move, want within %s", now.Sub(answered), model.FocusEvery)
			}
			return
		}
		e.Done(j, now, nil)
	}
	t.Error("the open app was not read after the return")
}

// TestLeaveKeepsARefusedRead: for a viewer of the box, the alerts of an
// app off the list, refused while its screen was open, are not asked
// again when the box is left and selected again and the screen opened
// again: only ctrl-r asks a refused read.
func TestLeaveKeepsARefusedRead(t *testing.T) {
	t.Parallel()
	e, now := model.NewEngine(t0), t0
	gone := model.Job{Kind: model.KAlerts, App: "gone"}
	reads := func(d time.Duration) (n int) {
		for end := now.Add(d); now.Before(end); {
			e.Touch(now)
			j, ok, wait := e.Take(now)
			if !ok {
				now = now.Add(min(max(wait, 100*time.Millisecond), time.Second))
				continue
			}
			var err error
			if j == gone {
				n++
				err = fail(model.FailForbidden)
			}
			e.Done(j, now, err)
		}
		return n
	}
	e.SetWatch(model.WatchBox, now)
	e.SetApps(names(4), now)
	e.AlertsOpen("gone", now)
	if n := reads(time.Minute); n != 1 {
		t.Fatalf("the refused read made %d times, want once", n)
	}
	e.AlertsOpen("", now)
	e.Sit(model.SeatOther, now)
	reads(10 * time.Second)
	e.Touch(now)
	e.Sit(model.SeatSelected, now)
	e.AlertsOpen("gone", now)
	if n := reads(time.Minute); n != 0 {
		t.Errorf("the refused read made %d times more after the return", n)
	}
}

// TestSitIsAKey: a box selected again, or all selected, after longer
// than Idle with no key pressed on its engine meanwhile, is not paused:
// the move is a key, and its watch is read within WatchEvery of its
// last answer. Told of the seat it has, or that another box is
// selected, it stays paused.
func TestSitIsAKey(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		from, to model.Seat
		key      bool
	}{
		{model.SeatOther, model.SeatSelected, true},
		{model.SeatOther, model.SeatAll, true},
		{model.SeatSelected, model.SeatAll, true},
		{model.SeatAll, model.SeatSelected, true},
		{model.SeatSelected, model.SeatOther, false},
		{model.SeatAll, model.SeatOther, false},
		{model.SeatSelected, model.SeatSelected, false},
		{model.SeatAll, model.SeatAll, false},
	} {
		s, f, now := watcher(t)
		e := s.Engine
		paced(s, f, now, t0.Add(2*time.Minute), true, nil, func(model.Job) {}, func() {})
		e.Sit(c.from, *now)
		var last time.Time
		paced(s, f, now, now.Add(model.Idle+5*time.Minute), false, nil, func(j model.Job) {
			if j.Kind == model.KBoxAlerts {
				last = *now
			}
		}, func() {})
		ret := *now
		e.Sit(c.to, ret)
		if paused := e.Health(ret).Paused; paused == c.key {
			t.Errorf("seat %d to %d: paused %v after the move, want %v", c.from, c.to, paused, !c.key)
		}
		if !c.key {
			continue
		}
		read := false
		paced(s, f, now, ret.Add(model.WatchEvery+time.Second), false, nil, func(j model.Job) {
			read = read || j.Kind == model.KBoxAlerts && !now.After(maxT(ret, last.Add(model.WatchEvery)).Add(time.Second))
		}, func() {})
		if !read {
			t.Errorf("seat %d to %d: the watch, last answered %s before the move, not read within %s of it", c.from, c.to, ret.Sub(last), model.WatchEvery)
		}
	}
}

// TestSitSeesTheStep: a change of seat that is the first call after the
// clock is set back an hour is still a key at the time it is given: the
// box is not paused.
func TestSitSeesTheStep(t *testing.T) {
	t.Parallel()
	for _, seat := range []model.Seat{model.SeatSelected, model.SeatAll} {
		s, f, now := watcher(t)
		e := s.Engine
		e.Sit(model.SeatOther, t0)
		paced(s, f, now, t0.Add(2*time.Minute), true, nil, func(model.Job) {}, func() {})
		*now = now.Add(-time.Hour)
		e.Sit(seat, *now)
		if e.Health(*now).Paused {
			t.Errorf("seat %d: paused after the move", seat)
		}
	}
}

// TestOneAppOpenPaused: with one app listed and its screen open, no
// background read is left to share the budget; in a pause its alerts
// are read every PausedWatchEvery all the same.
func TestOneAppOpenPaused(t *testing.T) {
	t.Parallel()
	s, f, now := granted(t, 1)
	e := s.Engine
	paced(s, f, now, t0.Add(2*time.Minute), true, nil, func(model.Job) {}, func() {})
	e.Focus("app-0", *now)
	e.AlertsOpen("app-0", *now)
	paced(s, f, now, now.Add(model.Idle+2*time.Minute), false, nil, func(model.Job) {}, func() {})
	n := 0
	paced(s, f, now, now.Add(time.Hour), false, nil, func(j model.Job) {
		if j.Kind == model.KAlerts {
			n++
		}
	}, func() {})
	if n != 60 {
		t.Errorf("its alerts read %d times in the hour, want 60", n)
	}
}

// TestOpenAppNotInTheCycle: the open app's status, read every
// FocusEvery, takes its reads from the budget and is not counted among
// those the cycle spreads: with 40 apps granted and one open, 39 statuses
// and 40 alerts share 85% of what it and the list leave.
func TestOpenAppNotInTheCycle(t *testing.T) {
	t.Parallel()
	s, f, now := granted(t, 40)
	e := s.Engine
	paced(s, f, now, t0.Add(2*time.Minute), true, nil, func(model.Job) {}, func() {})
	e.Focus("app-0", *now)
	left := model.Rate - 1/model.AppsEvery.Seconds() - 1/model.FocusEvery.Seconds()
	want := time.Duration(79 / (left * 0.85) * float64(time.Second))
	got := e.WatchInterval(model.Job{Kind: model.KAlerts, App: "app-1"}, *now)
	if (got - want).Abs() > time.Millisecond {
		t.Errorf("the cycle is %s with an app open, want %s", got, want)
	}
}

// TestSitWakesTheReads: a change of seat changes what Take would say,
// so it wakes the read loop (Run), which would otherwise sleep out the
// wait it worked out before, up to PausedWatchEvery.
func TestSitWakesTheReads(t *testing.T) {
	t.Parallel()
	e := model.NewEngine(t0)
	for _, seat := range []model.Seat{model.SeatOther, model.SeatAll, model.SeatSelected} {
		select {
		case <-e.Woken():
		default:
		}
		e.Sit(seat, t0)
		select {
		case <-e.Woken():
		default:
			t.Errorf("Sit(%d) did not wake the reads", seat)
		}
	}
}

// TestReturnKeepsAFailingRead: an app's alerts not answered once while
// the box is not selected keep the place their failure gave them in the
// cycle when the box is selected again, a second after it: only reads
// last answered are pulled in, so the return does not ask again what
// just failed.
func TestReturnKeepsAFailingRead(t *testing.T) {
	t.Parallel()
	s, f, now := granted(t, 8)
	e := s.Engine
	failing := model.Job{Kind: model.KAlerts, App: "app-2"}
	paced(s, f, now, t0.Add(2*time.Minute), true, nil, func(model.Job) {}, func() {})
	e.Sit(model.SeatOther, *now)
	paced(s, f, now, now.Add(2*time.Minute), true, nil, func(model.Job) {}, func() {})
	f.Set("alerts:app-2", fail(model.FailNoAnswer))
	var failed time.Time
	for limit := now.Add(model.PausedWatchEvery * 2); failed.IsZero() && now.Before(limit); {
		paced(s, f, now, now.Add(time.Second), true, nil, func(j model.Job) {
			if j == failing {
				failed = *now
			}
		}, func() {})
	}
	if failed.IsZero() {
		t.Fatal("the failing app's alerts not read while the box was not selected")
	}
	ret := *now
	e.Touch(ret)
	e.Sit(model.SeatSelected, ret)
	var again time.Time
	paced(s, f, now, ret.Add(2*time.Minute), true, nil, func(j model.Job) {
		if j == failing && again.IsZero() {
			again = *now
		}
	}, func() {})
	if again.Sub(ret) < model.WatchEvery {
		t.Errorf("not answered %s before the return, asked again %s after it", ret.Sub(failed), again.Sub(ret))
	}
}

// TestPaceRuleInTwoFunctions: in engine.go the pause (idleAt) and the
// eleven fields the open calls set are read only where phase 1's spec,
// 2.5, says: the two functions every pace is worked out through
// (watchSlow, open), and the functions that read them as they are. The
// seat is read only where phase 2's spec, 4.3, says: in those two, in
// next's filter, in the interval (spread, appAlertsEvery, backupsEvery)
// and in Sit; and where the apps' places are laid (watchApps), a refused
// read is asked again (Again) and a time away or a pause ends (Touch,
// pullIn). That the run has several boxes is read only where the pause's
// reads are chosen (watchJob) and said (Several). The engine's receiver
// is e throughout the file.
func TestPaceRuleInTwoFunctions(t *testing.T) {
	t.Parallel()
	asIs := []string{
		"open",
		// The apps table, drawn for the selected box only.
		"Interval", "Row",
		// The open calls, and what decides which entries are kept.
		"Focus", "BoxOpen", "BackupsOpen", "AlertsOpen", "openSeries", "LogsOpen", "BoxAlertsOpen", "BoxRulesOpen", "RulesOpen", "MeOpen",
		"watchApps", "setApps", "forgetBox",
	}
	allowed := map[string][]string{
		"idleAt":     {"watchSlow", "Health", "Idle"},
		"seat":       {"Sit", "open", "watchSlow", "next", "spread", "appAlertsEvery", "backupsEvery", "watchApps", "Again", "Touch", "pullIn"},
		"several":    {"Sit", "watchJob", "Several"},
		"backupsAll": {"open", "BackupsUnderAll", "forgetBox"},
	}
	for _, f := range []string{"focus", "alertsApp", "rulesApp", "series", "logs", "meOpen", "boxOpen", "backupsOpen", "boxAlertsOpen", "boxRulesOpen"} {
		allowed[f] = asIs
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "engine.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, d := range file.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok {
			continue
		}
		found[fn.Name.Name] = true
		ast.Inspect(fn, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if x, ok := sel.X.(*ast.Ident); ok && x.Name == "e" {
				if fns, guarded := allowed[sel.Sel.Name]; guarded && !slices.Contains(fns, fn.Name.Name) {
					t.Errorf("%s: %s reads e.%s; it is read only in %v", fset.Position(sel.Pos()), fn.Name.Name, sel.Sel.Name, fns)
				}
			}
			return true
		})
	}
	for _, fns := range allowed {
		for _, fn := range fns {
			if !found[fn] {
				t.Errorf("%s is not in engine.go: the list is stale", fn)
			}
		}
	}
}

// ringRun is the run's bell over its boxes at a frame: each box's Ring
// given the run's last bell, the latest of theirs, read once before any
// rings.
func ringRun(now time.Time, ss ...*model.Session) bool {
	var rang time.Time
	for _, s := range ss {
		if at := s.RangAt(now); at.After(rang) {
			rang = at
		}
	}
	ring := false
	for _, s := range ss {
		ring = s.Ring(now, rang) || ring
	}
	return ring
}

// TestOneBellForTheRun: two boxes' bells share one floor (T14). A new
// alert on one box rings; one on the other inside RingFloor is held,
// and rung once the floor ends, with one bell for both when both are
// owed then. A box whose bell is held while its count is not known,
// and whose count is known again after the other box rang, rings once
// that bell's floor ends: what it is owed for came after its own last
// bell. After the clock is set back an hour a new alert rings within
// RingFloor: each box's last bell is moved back with its other times.
func TestOneBellForTheRun(t *testing.T) {
	t.Parallel()
	now := t0
	clock := func() time.Time { return now }
	var ss []*model.Session
	var fs []*demo.Fake
	for range 2 {
		f := &demo.Fake{Now: clock}
		f.Body("box-alerts.json", alerts(false))
		ss = append(ss, &model.Session{Host: demo.Host, Key: demo.Key, Now: clock, Engine: model.NewEngine(t0)})
		fs = append(fs, f)
	}
	fire := func(i int, name string) string {
		t.Helper()
		body := alerts(false, alert(name, "critical", "active", now, ""))
		fs[i].Body("box-alerts.json", body)
		watchRead(t, ss[i], fs[i], &now)
		return body
	}
	// floor steps a second at a time from the bell at rang to the end
	// of its floor, and says how many bells rang before it, and whether
	// one rang at its end.
	floor := func(rang time.Time) (inside int, atEnd bool) {
		for now = now.Add(time.Second); now.Before(rang.Add(model.RingFloor)); now = now.Add(time.Second) {
			if ringRun(now, ss...) {
				inside++
			}
		}
		return inside, ringRun(now, ss...)
	}
	for i := range ss {
		watchRead(t, ss[i], fs[i], &now)
	}
	fire(0, "a1")
	if !ringRun(now, ss...) {
		t.Fatal("a new alert on the first box: no bell")
	}
	rang := now
	fire(1, "b1")
	fire(0, "a2")
	if inside, atEnd := floor(rang); inside != 0 || !atEnd {
		t.Errorf("both owed inside the floor: %d bells inside it, one at its end %v", inside, atEnd)
	}
	rang = now
	now = now.Add(time.Second)
	if ringRun(now, ss...) {
		t.Error("a second bell for what was owed")
	}

	a3 := fire(0, "a3")
	fs[0].Body("box-alerts.json", `{"monitor":"unanswered","alerts":[],"silences":[]}`)
	watchRead(t, ss[0], fs[0], &now)
	fire(1, "b2")
	if inside, atEnd := floor(rang); inside != 0 || !atEnd {
		t.Errorf("the second box owed: %d bells inside the floor, one at its end %v", inside, atEnd)
	}
	rang = now
	fs[0].Body("box-alerts.json", a3)
	watchRead(t, ss[0], fs[0], &now)
	if inside, atEnd := floor(rang); inside != 0 || !atEnd {
		t.Errorf("the first box's count known again after the second rang: %d bells inside the floor, one at its end %v", inside, atEnd)
	}

	// The clock set back an hour, five frames after the last bell. The
	// second box reads a new alert at its pace, a frame a second.
	rang = now
	for range 5 {
		now = now.Add(time.Second)
		ringRun(now, ss...)
	}
	now = now.Add(-time.Hour)
	stepped := rang.Add(-time.Hour)
	if at := ss[0].RangAt(now); !at.Equal(stepped) {
		t.Errorf("the clock set back an hour: the first box's last bell moved by %s, want %s", at.Sub(rang), -time.Hour)
	}
	fs[1].Body("box-alerts.json", alerts(false, alert("b3", "critical", "active", now, "")))
	var arrived, bell time.Time
	paced(ss[1], fs[1], &now, now.Add(2*time.Minute), true, nil, func(j model.Job) {
		if j.Kind == model.KBoxAlerts && arrived.IsZero() {
			arrived = now
		}
	}, func() {
		if ringRun(now, ss...) && bell.IsZero() {
			bell = now
		}
	})
	switch due := maxT(arrived, stepped.Add(model.RingFloor)); {
	case arrived.IsZero():
		t.Error("the new alert was not read after the clock was set back")
	case bell.IsZero() || bell.Sub(due) > time.Second:
		t.Errorf("after the clock was set back an hour: the new alert read %s after the last bell rang at +%s, want by +%s", arrived.Sub(stepped), bell.Sub(stepped), due.Sub(stepped))
	}
}
