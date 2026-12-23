package model

import (
	"context"
	"math/rand/v2"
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
	hosts, sts, lacks := []string{}, []BoxStatus{}, []Lack{}
	asking := true
	for i, s := range r.ss {
		b := s.StatusAt(r.now)
		rows, dropped := s.allAlertRows(i, b)
		l := alertsLack(b, len(rows), dropped)
		hosts, sts, lacks, asking = append(hosts, s.Host), append(sts, b), append(lacks, l), asking && l == LackNotAllRead
	}
	v := NewAllAlerts(r.ss, sts, asking, 80, oneCell)
	line := ""
	if !asking {
		line = notAllShown(lacks, hosts, sts, 80, oneCell).Text()
	}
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

// TestAlertsRowsAgreeWithTheMark walks boxes whose alerts come, go, fail
// and are refused. The rows that fire are as many as each box's Firing
// counts, or the box is said to be in part; a box with an old row is
// Firing.Old or not known; and nothing is said to be quiet but with every
// box AlertsQuiet.
func TestAlertsRowsAgreeWithTheMark(t *testing.T) {
	quiet, dropped := 0, 0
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
			switch rng.IntN(9) {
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
			default:
				r.read(i, nil, partMe, partList, alerts)
			}
			allQuiet, rows := true, 0
			for i, s := range r.ss {
				b := s.StatusAt(r.now)
				allQuiet = allQuiet && b.Alerts == AlertsQuiet
				of, gone := s.allAlertRows(i, b)
				rows += len(of)
				firing := 0
				for _, a := range of {
					if a.Own != MarkNone {
						firing++
					}
					if a.state == AlertRowOld && b.Firing.Why == Known && !b.Firing.Old {
						t.Fatalf("seed %d, step %d: an old row under %+v", seed, step, b.Firing)
					}
				}
				lack := alertsLack(b, len(of), gone)
				if gone {
					dropped++
				}
				if b.Firing.Why == Known && firing != b.Firing.N && lack != LackPart {
					t.Fatalf("seed %d, step %d: %d rows fire, the mark counts %d, and the lack is %d", seed, step, firing, b.Firing.N, lack)
				}
			}
			sts := []BoxStatus{r.ss[0].StatusAt(r.now), r.ss[1].StatusAt(r.now)}
			v := NewAllAlerts(r.ss, sts, false, 80, oneCell)
			said := v.Empty.Text() == "nothing is firing that you may see, on any of 2 boxes"
			if said != (allQuiet && rows == 0) || len(v.Rows) != rows {
				t.Fatalf("seed %d, step %d: %q, %q", seed, step, rowTexts(v), v.Empty.Text())
			}
			if said {
				quiet++
			}
		}
	}
	if quiet == 0 || dropped == 0 {
		t.Errorf("nothing fired %d times, and rows were dropped %d times", quiet, dropped)
	}
}
