package model_test

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/smallhoursorg/motel/client/internal/tui/demo"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// granted is a session of a person with app grants only, on twenty
// apps, none of them firing, with the logs of the first.
func granted(t *testing.T) (*model.Session, *demo.Fake, *time.Time) {
	t.Helper()
	s, f, now := session(t)
	var roles, list []string
	for _, a := range names(20) {
		roles = append(roles, `{"role":"viewer","scope":"app:`+a+`"}`)
		list = append(list, `{"name":"`+a+`"}`)
		f.Body("status/"+a+".json", `{"app":"`+a+`","phase":"idle","running":true}`)
		f.Body("alerts/"+a+".json", `{"monitor":"on","alerts":[]}`)
	}
	f.Body("whoami.json", viewer(strings.Join(append(roles, `{"role":"logs","scope":"app:app-0"}`), ",")))
	f.Body("apps.json", `{"apps":[`+strings.Join(list, ",")+`]}`)
	return s, f, now
}

// paced runs s on the fake clock until end, each read made when it is
// due and answered at once, read told of it; at each whole second a key
// is pressed when keys, then each is called.
func paced(s *model.Session, f *demo.Fake, now *time.Time, end time.Time, keys bool, read func(model.Job), each func()) {
	e := s.Engine
	for now.Before(end) {
		j, ok, wait := e.Take(*now)
		if ok {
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

// TestUnselectedPace: a box that is not selected makes only the row's
// reads, at a paused run's paces, whatever it had open when it was
// left (spec 2.5, test 5). For each watch, a viewer of the box and app
// grants on twenty apps, the box is left with nothing open and after
// each of the engine's eleven open calls, with the person at the keys
// and with the run paused. In the hour from 2 minutes after the move
// (the first reads after it are at the paces before it), or from 12
// with the run paused (it pauses 10 minutes after the move's key), the
// viewer's box reads whoami 12 times, the list 60 and the watch 60;
// app grants' whoami 12, the list 60 and each app's alerts 60; no other
// read is made. At every second (paceCheckEvery) the box is live, or
// paused once the run is, and its count is fresh. A key then pulls
// nothing in. Selected again, the watch is read within its own
// interval of its last answer, what was opened is read at once, and
// the open app's screen, its alerts and who am I at their own pace.
func TestUnselectedPace(t *testing.T) {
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
		name  string
		setup func(*testing.T) (*model.Session, *demo.Fake, *time.Time)
		app   string
		// watch is the watch's reads.
		watch []model.Job
	}{
		{"viewer", watcher, "blog", []model.Job{{Kind: model.KBoxAlerts}}},
		{"grants", granted, "app-0", func() (out []model.Job) {
			for _, a := range names(20) {
				out = append(out, model.Job{Kind: model.KAlerts, App: a})
			}
			return out
		}()},
	}
	for _, w := range watches {
		want := map[model.Job]int{whoami: 12, list: 60}
		for _, j := range w.watch {
			want[j] = 60
		}
		for _, keys := range []bool{true, false} {
			for _, o := range opens {
				name := w.name + "/" + o.name + "/paused"
				if keys {
					name = w.name + "/" + o.name + "/keys"
				}
				t.Run(name, func(t *testing.T) {
					s, f, now := w.setup(t)
					e := s.Engine
					last := map[model.Job]time.Time{}
					note := func(j model.Job) { last[j] = *now }
					paced(s, f, now, t0.Add(2*time.Minute), true, note, func() {})
					if st := s.StatusAt(*now); st.Link != model.LinkLive || st.Alerts != model.AlertsQuiet {
						t.Fatalf("before the move: %v, %v", st.Link, st.Alerts)
					}
					move := *now
					e.Touch(move)
					if o.open != nil {
						o.open(s, w.app, move)
					}
					e.Selected(false, move)

					from := move.Add(2 * time.Minute)
					if !keys {
						from = from.Add(model.Idle)
					}
					end := from.Add(time.Hour)
					got := map[model.Job]int{}
					bad := 0
					paced(s, f, now, end, keys, func(j model.Job) {
						if !now.Before(from) {
							got[j]++
						}
						note(j)
					}, func() {
						if now.Sub(move)%paceCheckEvery != 0 {
							return
						}
						wantLink := model.LinkLive
						if !keys && now.Sub(move) >= model.Idle {
							wantLink = model.LinkPaused
						}
						if st := s.StatusAt(*now); (st.Link != wantLink || st.Alerts != model.AlertsQuiet) && bad < 3 {
							bad++
							t.Errorf("+%s: %v, %v; want %v, %v", now.Sub(move), st.Link, st.Alerts, wantLink, model.AlertsQuiet)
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

					// A key, the box still not selected: the watch keeps its pace.
					e.Touch(*now)
					before := map[model.Job]time.Time{}
					for _, j := range w.watch {
						before[j] = last[j]
					}
					first := map[model.Job]time.Time{}
					paced(s, f, now, now.Add(model.PausedWatchEvery+5*time.Second), true, func(j model.Job) {
						if _, ok := first[j]; !ok {
							first[j] = *now
						}
						note(j)
					}, func() {})
					for j, at := range before {
						if next, ok := first[j]; ok && next.Sub(at) < model.PausedWatchEvery {
							t.Errorf("after a key, %+v read %s after its last answer, want %s", j, next.Sub(at), model.PausedWatchEvery)
						}
					}

					// Selected again, as a move does: the key, then the move,
					// a second after the watch's read, so a watch not pulled
					// in is read well after its own interval.
					anchor, read := w.watch[0], false
					for limit := now.Add(model.PausedWatchEvery + 5*time.Second); !read && now.Before(limit); {
						paced(s, f, now, now.Add(time.Second), true, func(j model.Job) { note(j); read = read || j == anchor }, func() {})
					}
					ret := *now
					e.Touch(ret)
					e.Selected(true, ret)
					prev := map[model.Job]time.Time{}
					for j, at := range last {
						prev[j] = at
					}
					var reads []call
					paced(s, f, now, ret.Add(3*time.Minute), true, func(j model.Job) { reads = append(reads, call{j, *now}) }, func() {})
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
							if n == 0 && c.at.After(by.Add(time.Second)) || n > 0 && c.at.Sub(at) > every+every/5 {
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
					if w.name == "viewer" {
						within(model.Job{Kind: model.KBoxAlerts}, due(model.Job{Kind: model.KBoxAlerts}, model.WatchEvery), model.WatchEvery)
					}
					switch {
					case o.job == nil:
					case o.name == "Focus":
						within(o.job(w.app), ret, model.FocusEvery)
					case o.name == "AlertsOpen":
						within(o.job(w.app), due(o.job(w.app), model.AlertsEvery), model.AlertsEvery)
					case o.name == "MeOpen":
						within(whoami, due(whoami, model.MeEvery), model.MeEvery)
					case !slices.Contains(w.watch, o.job(w.app)):
						within(o.job(w.app), ret, 3*time.Minute)
					}
				})
			}
		}
	}
}

// TestOpenAppBackAfterReadInFlight: the open app's status read in
// flight at the move, and answered while the box is not selected, is
// read again within FocusEvery of that answer once the box is selected
// again, not at its place in the background cycle (spec 2.5, T4).
func TestOpenAppBackAfterReadInFlight(t *testing.T) {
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
	e.Selected(false, now)
	now = now.Add(50 * time.Millisecond)
	e.Done(open, now, nil)
	answered := now
	now = now.Add(2 * time.Second)
	e.Touch(now)
	e.Selected(true, now)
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

// TestPaceRuleInTwoFunctions: in engine.go the pause (idleAt) and the
// ten fields the open calls set are read only where spec 2.5 says: the
// two functions every pace is worked out through (watchSlow, open), and
// the functions that read them as they are. The engine's receiver is e
// throughout the file.
func TestPaceRuleInTwoFunctions(t *testing.T) {
	asIs := []string{
		"open",
		// The apps table, drawn for the selected box only.
		"Interval", "Row",
		// The open calls, and what decides which entries are kept.
		"Focus", "BoxOpen", "BackupsOpen", "AlertsOpen", "openSeries", "LogsOpen", "BoxAlertsOpen", "BoxRulesOpen", "RulesOpen", "MeOpen",
		"watchApps", "SetApps", "forgetBox",
	}
	allowed := map[string][]string{
		"idleAt":     {"watchSlow", "Health", "Idle"},
		"unselected": {"Selected", "open", "watchSlow", "next"},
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
					t.Errorf("%s: %s reads e.%s; spec 2.5 has it read only in %v", fset.Position(sel.Pos()), fn.Name.Name, sel.Sel.Name, fns)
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
// owed then. After the clock is set back an hour a new alert still
// rings within RingFloor: each box's last bell is moved back with its
// other times.
func TestOneBellForTheRun(t *testing.T) {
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
	fire := func(i int, name string) {
		t.Helper()
		fs[i].Body("box-alerts.json", alerts(false, alert(name, "critical", "active", now, "")))
		watchRead(t, ss[i], fs[i], &now)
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
	bells := 0
	for now = now.Add(time.Second); now.Before(rang.Add(model.RingFloor)); now = now.Add(time.Second) {
		if ringRun(now, ss...) {
			bells++
		}
	}
	if bells != 0 {
		t.Errorf("%d bells inside the floor", bells)
	}
	if !ringRun(now, ss...) {
		t.Errorf("no bell at the floor's end")
	}
	for range 5 {
		now = now.Add(time.Second)
		if ringRun(now, ss...) {
			t.Errorf("+%s after the floor's end: a second bell for what was owed", now.Sub(rang.Add(model.RingFloor)))
		}
	}

	// The clock set back an hour, 30 s after the last bell.
	rang = now.Add(-5 * time.Second)
	now = rang.Add(-time.Hour + 30*time.Second)
	fire(1, "b2")
	arrived := now
	for !ringRun(now, ss...) {
		if now.Sub(arrived) > model.RingFloor {
			t.Fatalf("after the clock was set back an hour, a new alert has not rung in %s", now.Sub(arrived))
		}
		now = now.Add(time.Second)
	}
}
