package model

import (
	"context"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/smallhoursorg/motel/liveswap/wire"
)

// partBox is a box as a client: whoami's roles, its apps, and each app's
// alerts, or the box's under "". errs is each read's failure.
type partBox struct {
	Client
	host   string
	roles  []wire.RoleHeld
	apps   []string
	alerts map[string]wire.BoxAlerts
	errs   map[Job]error
}

func (c *partBox) WhoAmI(context.Context) (Got[wire.WhoAmI], error) {
	return Got[wire.WhoAmI]{V: wire.WhoAmI{Name: "alice@example.com", Box: c.host, Version: "v0.8.2", Roles: c.roles}}, c.errs[Job{Kind: KWhoAmI}]
}

func (c *partBox) Apps(context.Context) (Got[wire.Apps], error) {
	var l wire.Apps
	for _, a := range c.apps {
		l.Apps = append(l.Apps, wire.AppEntry{Name: a})
	}
	return Got[wire.Apps]{V: l}, c.errs[Job{Kind: KApps}]
}

func (c *partBox) Status(_ context.Context, app string) (Got[wire.Status], error) {
	return Got[wire.Status]{V: wire.Status{Phase: "idle", Running: true, CurrentVersion: "v1"}}, c.errs[Job{Kind: KStatus, App: app}]
}

func (c *partBox) Alerts(_ context.Context, app string) (Got[wire.Alerts], error) {
	v := wire.Alerts{Monitor: c.alerts[app].Monitor}
	for _, a := range c.alerts[app].Alerts {
		v.Alerts = append(v.Alerts, a.Alert)
	}
	return Got[wire.Alerts]{V: v}, c.errs[Job{Kind: KAlerts, App: app}]
}

func (c *partBox) BoxAlerts(context.Context) (Got[wire.BoxAlerts], error) {
	return Got[wire.BoxAlerts]{V: c.alerts[""]}, c.errs[Job{Kind: KBoxAlerts}]
}

// partRun is boxes under all, on one clock. Reads are made as they are
// named, not when they are due.
type partRun struct {
	t   *testing.T
	now time.Time
	ss  []*Session
	cs  []*partBox
	// hung is the read of the box down in flight (second), since hungAt.
	hung   *Job
	hungAt time.Time
}

// add is a box more: with apps, one where the person has a grant on each
// of them alone; with none, one they view.
func (r *partRun) add(name string, apps ...string) {
	c := &partBox{host: name + ".example.com", apps: apps, alerts: map[string]wire.BoxAlerts{}, errs: map[Job]error{}}
	for _, a := range append([]string{""}, apps...) {
		c.alerts[a] = wire.BoxAlerts{Monitor: wire.MonitorOn}
	}
	for _, a := range apps {
		c.roles = append(c.roles, wire.RoleHeld{Role: "viewer", Scope: "app:" + a})
	}
	if len(apps) == 0 {
		c.roles = []wire.RoleHeld{{Role: "viewer", Scope: "box"}}
	}
	s := &Session{Host: c.host, Engine: NewEngine(r.now), Now: func() time.Time { return r.now }}
	s.Engine.Sit(SeatAll, r.now)
	r.ss, r.cs = append(r.ss, s), append(r.cs, c)
}

// read makes box i's reads js, each failing with err where it is not nil.
func (r *partRun) read(i int, err error, js ...Job) {
	r.t.Helper()
	for _, j := range js {
		r.cs[i].errs[j] = err
		apply, got := r.ss[i].Fetch(r.t.Context(), r.cs[i], j)
		apply()
		if out, stop := Classify(got); out == Stopped {
			r.ss[i].Engine.stopped = stop
		}
	}
}

func (r *partRun) fires(i int, app, state string) {
	a := firedAlert("deploy_refused", "critical", firesOn(app, ""), startedAgo(rowNow.Sub(r.now)+6*time.Minute))
	a.State = state
	r.cs[i].alerts[app] = wire.BoxAlerts{Monitor: wire.MonitorOn, Alerts: []wire.BoxAlert{a}}
}

// drawn is the line, then the rows or what is said in their place, at 80.
func (r *partRun) drawn() []string {
	var sts []BoxStatus
	for _, s := range r.ss {
		sts = append(sts, s.StatusAt(r.now))
	}
	v := NewAllAlerts(r.ss, sts, 80, oneCell)
	line := v.NotAllShown.Text()
	if len(v.Rows) == 0 {
		return []string{line, v.Empty.Text()}
	}
	return append([]string{line}, rowTexts(v)...)
}

var (
	partMe, partList = Job{Kind: KWhoAmI}, Job{Kind: KApps}
	partSignedOut    = &Failure{Kind: FailSignedOut, Message: "signed out"}
	partRefused      = &Failure{Kind: FailForbidden, Message: "refused"}
)

func partAlerts(app string) Job { return Job{Kind: KAlerts, App: app} }

// TestAlertsInPart: what the line and the list say of boxes some of whose
// alerts are not in.
func TestAlertsInPart(t *testing.T) {
	t.Parallel()
	boxes := func(apps ...string) *partRun {
		r := &partRun{t: t, now: rowNow}
		r.add("dev", "a00")
		r.add("www", apps...)
		sameLines(t, "nothing read", r.drawn(), []string{"", "asking every box for its alerts…"})
		for i := range r.ss {
			r.read(i, nil, partMe, partList)
		}
		sameLines(t, "the lists read", r.drawn(), []string{"", "asking every box for its alerts…"})
		r.read(0, nil, partAlerts("a00"))
		return r
	}
	silent := func(r *partRun, j Job) {
		r.read(1, rowNoAnswer, j)
		r.ss[1].Engine.misses = StaleAfter
	}

	t.Run("one app's in and two not", func(t *testing.T) {
		r := boxes("a00", "a01", "a02")
		r.fires(1, "a00", "active")
		r.read(1, nil, partAlerts("a00"))
		row := "✖|www.example.com|critical|deploy_refused|a00|6m|s"
		sameLines(t, "one in", r.drawn(), []string{"not all shown: www in part", row})
		silent(r, partAlerts("a01"))
		sameLines(t, "one in, then silent", r.drawn(), []string{"not all shown: www in part", row})
		r.read(1, nil, partAlerts("a01"), partAlerts("a02"))
		sameLines(t, "all in", r.drawn(), []string{"", row})
	})
	t.Run("silent, the last answer held none", func(t *testing.T) {
		r := boxes("a00")
		r.read(1, nil, partAlerts("a00"))
		sameLines(t, "read", r.drawn(), []string{"", "nothing is firing that you may see, on any of 2 boxes"})
		silent(r, partAlerts("a00"))
		sameLines(t, "silent", r.drawn(), []string{"not all shown: www no answer", "no alert to show"})
	})
	for state, after := range map[string][]string{
		"active":     {"not all shown: www in part", "no alert to show"},
		"suppressed": {"", "nothing is firing that you may see, on any of 2 boxes"},
		"none":       {"", "nothing is firing that you may see, on any of 2 boxes"},
	} {
		t.Run("a status refused, its alert "+state, func(t *testing.T) {
			r := boxes("a00")
			if state != "none" {
				r.fires(1, "a00", state)
			}
			r.read(1, nil, partAlerts("a00"))
			r.read(1, partRefused, Job{Kind: KStatus, App: "a00"})
			sameLines(t, "refused", r.drawn(), after)
			if state != "active" {
				return
			}
			r.read(1, partSignedOut, partAlerts("a00"))
			sameLines(t, "then signed out", r.drawn(), []string{"not all shown: www signed out", "no alert to show"})
		})
	}
	for state, line := range map[string]string{"active": "not all shown: www in part", "suppressed": ""} {
		t.Run("a status refused, another app firing, its alert "+state, func(t *testing.T) {
			r := boxes("a00", "a01")
			r.fires(1, "a00", state)
			r.fires(1, "a01", "active")
			r.read(1, nil, partAlerts("a00"), partAlerts("a01"))
			r.read(1, partRefused, Job{Kind: KStatus, App: "a00"})
			sameLines(t, "refused", r.drawn(), []string{line, "✖|www.example.com|critical|deploy_refused|a01|6m|s"})
		})
	}
	for word, line := range map[string]string{
		wire.MonitorOff:        "not all shown: www no monitor",
		wire.MonitorUnanswered: "not all shown: www alerts not known",
		"odd":                  "not all shown: www alerts not known",
	} {
		t.Run("alerts beside the monitor word "+word, func(t *testing.T) {
			r := boxes("a00")
			r.fires(1, "a00", "active")
			r.read(1, nil, partAlerts("a00"))
			r.cs[1].alerts["a00"] = wire.BoxAlerts{Monitor: word, Alerts: r.cs[1].alerts["a00"].Alerts}
			r.read(1, nil, partAlerts("a00"))
			sameLines(t, "read", r.drawn(), []string{line, "no alert to show"})
		})
	}
	const heldRow = "|www.example.com|critical · held|deploy_refused|a00|6m|s"
	for state, row := range map[string]string{"active": "✖|www.example.com|critical|deploy_refused|a00|6m|s", "suppressed": heldRow} {
		t.Run("one app's old answer held none, beside another's row "+state, func(t *testing.T) {
			r := boxes("a00", "a01")
			r.fires(1, "a00", state)
			r.read(1, nil, partAlerts("a00"), partAlerts("a01"))
			sameLines(t, "read", r.drawn(), []string{"", row})
			r.read(1, rowNoAnswer, partAlerts("a01"))
			sameLines(t, "a01's failed", r.drawn(), []string{"not all shown: www in part", row})
			r.read(1, nil, partAlerts("a01"))
			r.read(1, rowNoAnswer, partAlerts("a00"))
			old := strings.NewReplacer("✖|", "✖?|", "critical|", "critical?|", "held|", "held?|").Replace(row)
			if state == "suppressed" {
				old = "?" + old
			}
			sameLines(t, "a00's failed", r.drawn(), []string{"", old})
			silent(r, partAlerts("a01"))
			sameLines(t, "silent", r.drawn(), []string{"not all shown: www in part", old})
		})
	}
	for name, stops := range map[string]Job{"whoami": partMe, "its alerts": partAlerts("a00")} {
		t.Run("stopped by "+name+", the last answers held none", func(t *testing.T) {
			r := boxes("a00", "a01")
			r.read(1, nil, partAlerts("a00"), partAlerts("a01"))
			r.read(1, partSignedOut, stops)
			sameLines(t, "stopped", r.drawn(), []string{"not all shown: www signed out", "no alert to show"})
			if !r.ss[1].Retry(r.now) {
				t.Fatal("r asked nothing")
			}
			line := map[string]string{"whoami": "", "its alerts": "not all shown: www had no alert"}[name]
			sameLines(t, "after r", r.drawn(), []string{line, "no alert to show"})
		})
	}
	t.Run("stopped, one app's alert and another's none", func(t *testing.T) {
		r := boxes("a00", "a01")
		r.fires(1, "a00", "active")
		r.read(1, nil, partAlerts("a00"), partAlerts("a01"))
		r.read(1, partSignedOut, partMe)
		want := []string{"not all shown: www in part", "✖?|www.example.com|critical?|deploy_refused|a00|6m|s"}
		sameLines(t, "stopped", r.drawn(), want)
		r.ss[1].Retry(r.now)
		sameLines(t, "after r", r.drawn(), want)
		r.read(1, nil, partMe)
		sameLines(t, "answered", r.drawn(), []string{"", "✖|www.example.com|critical|deploy_refused|a00|6m|s"})
	})
	t.Run("a wake with nothing read", func(t *testing.T) {
		r := &partRun{t: t, now: rowNow}
		r.add("dev")
		r.add("prod")
		for i, s := range r.ss {
			r.read(i, nil, partMe, partList, Job{Kind: KBoxAlerts})
			s.Engine.Tick(r.now)
		}
		r.now = r.now.Add(20 * time.Minute)
		for _, s := range r.ss {
			s.Engine.Tick(r.now)
		}
		sameLines(t, "awake", r.drawn(), []string{"not all shown: dev had no alert · prod had no alert", "no alert to show"})
	})
}

// TestAlertsOfOneKeyBySummary: two alerts that differ in their summary alone
// are one row, with the first one's; and one whose summary changes at the
// next read is the same row, and not new.
func TestAlertsOfOneKeyBySummary(t *testing.T) {
	t.Parallel()
	r := &partRun{t: t, now: rowNow}
	r.add("dev")
	failed := func(summary string) wire.BoxAlert {
		return firedAlert("ChannelFailed", "warning", firesOn("", ""), func(a *wire.BoxAlert) { a.Summary = summary })
	}
	of := func(as ...wire.BoxAlert) AllView {
		r.cs[0].alerts[""] = wire.BoxAlerts{Monitor: wire.MonitorOn, Alerts: as}
		r.read(0, nil, partMe, partList, Job{Kind: KBoxAlerts})
		return allAlerts(r.ss, 120)
	}
	v := of(failed("failing channel: phone"), failed("failing channel: chat"))
	sameLines(t, "two channels", rowTexts(v), []string{"▲|dev.example.com|warning|ChannelFailed|—|6m|failing channel: phone"})
	if got := v.Summary.Text(); got != "1 alert · 1 firing · worst first" {
		t.Errorf("two channels: %q", got)
	}
	thing := v.Rows[0].Thing
	v = of(failed("failing channel: phone, 2 times"))
	sameLines(t, "a new summary", rowTexts(v), []string{"▲|dev.example.com|warning|ChannelFailed|—|6m|failing channel: phone, 2 times"})
	if f := r.ss[0].Firing(r.now); v.Rows[0].Thing != thing || f.New != 0 || r.ss[0].Ring(r.now, time.Time{}) {
		t.Errorf("a new summary: %v, was %v, with %d new", v.Rows[0].Thing, thing, f.New)
	}
}

// second makes every read due and moves the clock on by one. A read of the
// box down fails after 10 s, and no other of its reads is made meanwhile.
func (r *partRun) second(down int) {
	r.t.Helper()
	for i, s := range r.ss {
		if i == down && r.hung != nil {
			if r.now.Sub(r.hungAt) < 10*time.Second {
				continue
			}
			r.cs[i].errs[*r.hung] = rowNoAnswer
			r.done(i, *r.hung)
			r.hung = nil
		}
		for j, ok, _ := s.Engine.Take(r.now); ok; j, ok, _ = s.Engine.Take(r.now) {
			if i == down {
				r.hung, r.hungAt = &j, r.now
				break
			}
			r.done(i, j)
		}
	}
	r.now = r.now.Add(time.Second)
}

func (r *partRun) done(i int, j Job) {
	r.t.Helper()
	apply, err := r.ss[i].Fetch(r.t.Context(), r.cs[i], j)
	r.ss[i].Engine.Done(j, r.now, err)
	apply()
}

// TestAlertsQuietBoxGoesDown: of three quiet boxes one stops answering, one
// the person views or one with grants on apps, at every third second of a
// minute, with a key pressed each second, in a pause, and with a touch asked
// for by the read after the failed one.
// Once a read has waited 5 s its mark on the row of boxes says so, and that
// nothing is firing is not said, also while its alerts are quiet by an
// answer that is not old.
func TestAlertsQuietBoxGoesDown(t *testing.T) {
	t.Parallel()
	const quiet = "nothing is firing that you may see, on any of 3 boxes"
	for _, mode := range []string{"keys pressed", "paused", "touch"} {
		paused, between := mode == "paused", 0
		for n := range 40 {
			from, box := n/2*3, n%2*2
			r := &partRun{t: t, now: rowNow}
			r.add("dev")
			r.add("prod")
			r.add("www", "a00", "a01")
			start := 60
			if paused {
				start = 11 * 60
			}
			said := false
			for sec := range start + from + 90 {
				down := -1
				if sec >= start+from {
					down = box
				}
				if !paused {
					for _, s := range r.ss {
						s.Engine.Touch(r.now)
					}
				}
				r.second(down)
				if s := r.ss[box]; mode == "touch" && r.hung != nil && r.hungAt.Sub(rowNow) > time.Duration(start+from)*time.Second {
					// The read after the failed one needs a new signature.
					s.Signing, s.Key.Hardware = true, true
				}
				got, b := r.drawn(), r.ss[box].StatusAt(r.now)
				if sec == start+from-1 {
					sameLines(t, "before", got, []string{"", quiet})
				}
				if down < 0 {
					continue
				}
				if b.Link == LinkWaiting || b.Link == LinkSlow || b.Link == LinkSilent || b.Link == LinkTouch {
					said = true
					if b.Link != LinkTouch && b.RowCell() == nil || got[1] != "no alert to show" {
						t.Fatalf("%s, box %d down from %d, second %d: the mark is %q, and the page says %q", mode, box, from, sec, b.RowCell().Text(), got)
					}
					if b.Alerts == AlertsQuiet {
						between++
						sameLines(t, "quiet and not answering", got, []string{"", "no alert to show"})
					}
				}
			}
			if !said {
				t.Errorf("%s, box %d down from %d: the box is never said not to answer", mode, box, from)
			}
		}
		if between == 0 {
			t.Errorf("%s: its alerts were never quiet while it did not answer", mode)
		}
	}
}

// TestAlertsRowsAgreeWithTheMark walks boxes whose alerts come, go, fail
// and are refused, and that are stopped and asked again. A box that the
// line leaves out has fresh answers alone, or for each old one a row, each
// with ?, but for one with no row after r. The rows that fire are as many
// as each box's Firing counts, or the box is said to be in part, or with no
// row not to answer; a box with an old row is Firing.Old or not known; a
// box that counts one is in the rows or in the line; and that nothing is
// firing is said only with every box AlertsQuiet, none in the line, no stop
// screen up, and each one answering by the title's count, or paused with
// its watch answered.
func TestAlertsRowsAgreeWithTheMark(t *testing.T) {
	t.Parallel()
	quiet, dropped, silent := 0, 0, 0
	for seed := range uint64(20) {
		rng := rand.New(rand.NewPCG(seed, 3))
		r := &partRun{t: t, now: rowNow}
		r.add("dev")
		r.add("www", "a00", "a01")
		for step := range 200 {
			i := rng.IntN(2)
			app := ""
			if i == 1 {
				app = []string{"a00", "a01"}[rng.IntN(2)]
			}
			alerts := Job{Kind: KBoxAlerts}
			if app != "" {
				alerts = partAlerts(app)
			}
			if s := r.ss[i]; s.Engine.Stopped() != Running && !s.Retry(r.now) {
				r.now = r.now.Add(RetryEvery)
				s.Retry(r.now)
			}
			switch rng.IntN(10) {
			case 9:
				r.read(i, partSignedOut, []Job{partMe, alerts}[rng.IntN(2)])
			case 0:
				r.fires(i, app, []string{"active", "suppressed"}[rng.IntN(2)])
			case 1, 2:
				r.cs[i].alerts[app] = wire.BoxAlerts{Monitor: []string{wire.MonitorOn, wire.MonitorOn, wire.MonitorOff, wire.MonitorUnanswered, "odd"}[rng.IntN(5)]}
			case 3:
				r.read(i, []error{rowNoAnswer, partRefused}[rng.IntN(2)], alerts)
			case 4:
				if app != "" {
					r.read(i, partRefused, Job{Kind: KStatus, App: app})
				}
			case 5:
				r.now = r.now.Add(time.Duration(rng.IntN(20)) * time.Second)
				r.ss[i].Engine.misses = rng.IntN(2)
				r.ss[i].Signing, r.ss[i].Key.Hardware = rng.IntN(4) == 0, true
			default:
				r.read(i, nil, partMe, partList, alerts)
			}
			allQuiet, rows := true, 0
			for i, s := range r.ss {
				b := s.StatusAt(r.now)
				a := b.answering()
				notAnswering := a != answers && a != pausedRead
				allQuiet = allQuiet && b.Alerts == AlertsQuiet && !b.StopUp && !notAnswering
				if notAnswering && b.Alerts == AlertsQuiet {
					silent++
				}
				of, gone := s.allAlertRows(i, b)
				rows += len(of)
				firing := 0
				for _, a := range of {
					if a.Own != MarkNone {
						firing++
					}
					if a.state == AlertRowOld && b.Firing.Why == Known && !b.Firing.Old && !b.StopUp {
						t.Fatalf("seed %d, step %d: an old row under %+v", seed, step, b.Firing)
					}
				}
				lack := alertsLack(b, len(of), gone)
				if lack == LackNone && (len(of) > 0 || !b.StopUp) {
					for app, w := range s.watch.srcs {
						// Each read's interval is 15 s here.
						old := b.StopUp || w.failed || r.now.Sub(w.at) > 20*time.Second
						row := false
						for _, a := range of {
							if app == "" || a.Thing.App == app {
								row = true
								if strings.HasSuffix(a.Cells[AllAlertSeverity].Text(), "?") != old {
									t.Fatalf("seed %d, step %d: %s, its read old %v", seed, step, a.Cells[AllAlertSeverity].Text(), old)
								}
							}
						}
						if old && !row {
							t.Fatalf("seed %d, step %d: the line leaves out box %d, whose read %q is old and has no row", seed, step, i, app)
						}
					}
				}
				if gone {
					dropped++
				}
				if b.Firing.Why == Known && firing != b.Firing.N && lack != LackPart && (len(of) > 0 || lack != LackLink) {
					t.Fatalf("seed %d, step %d: %d rows fire, the mark counts %d, and the lack is %d", seed, step, firing, b.Firing.N, lack)
				}
			}
			sts := []BoxStatus{r.ss[0].StatusAt(r.now), r.ss[1].StatusAt(r.now)}
			v := NewAllAlerts(r.ss, sts, 80, oneCell)
			line := v.NotAllShown.Text()
			for i, b := range sts {
				has := slices.ContainsFunc(v.Rows, func(r AllRow) bool { return r.Thing.Box == i })
				if named := strings.Contains(line, []string{"dev", "www"}[i]+" "); b.Firing.N > 0 && !has && !named {
					t.Fatalf("seed %d, step %d: box %d counts %d, and is in no row nor in %q", seed, step, i, b.Firing.N, line)
				}
			}
			if line != "" && strings.HasPrefix(v.Empty.Text(), "nothing is firing") {
				t.Fatalf("seed %d, step %d: %q under %q", seed, step, v.Empty.Text(), line)
			}
			said := v.Empty.Text() == "nothing is firing that you may see, on any of 2 boxes"
			if said != (allQuiet && rows == 0) || len(v.Rows) != rows {
				t.Fatalf("seed %d, step %d: %q, %q", seed, step, rowTexts(v), v.Empty.Text())
			}
			if said {
				quiet++
			}
		}
	}
	if quiet == 0 || dropped == 0 || silent == 0 {
		t.Errorf("nothing fired %d times, rows were dropped %d times, and a quiet box did not answer %d times", quiet, dropped, silent)
	}
}
