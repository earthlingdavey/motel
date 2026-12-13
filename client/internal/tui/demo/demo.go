// Package demo is a box made of fixtures: the TUI's --demo, which
// shows sample data with no box, and the fake client its tests run
// against. Its fixtures are bodies as a box writes them, with times
// written as "@-12m" (twelve minutes before the fake's clock at its
// first read, or, in a body a test set, when it was set) so that ages
// read as they would, and grow as a box's do.
package demo

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"math"
	"regexp"
	"strconv"
	"sync"
	"time"

	"github.com/smallhoursorg/motel/client/internal/tui/model"
	"github.com/smallhoursorg/motel/liveswap/wire"
)

//go:embed fixtures
var fixtures embed.FS

// Host is the box the fixtures are of.
const Host = "deploy.example.com"

// Fake is model.Client over the fixtures. A test sets Errs to make a
// read fail, and reads Calls to see what was asked and when.
type Fake struct {
	Now func() time.Time
	// Delay is how long each read takes.
	Delay time.Duration
	// Host is the box a 404 names, Host's when unset.
	Host string

	mu sync.Mutex
	// Errs makes a read fail: keyed "whoami", "apps", "box", "backups", "box-alerts",
	// "box-rules", "box-series", an app's name, "<app>@<version>", "alerts:<app>",
	// "rules:<app>", "series:<app>" or "logs:<app>".
	Errs map[string]error
	// Bodies replaces a fixture's body, keyed by its path in fixtures/.
	Bodies map[string]string
	Calls  []Call
	// anchor is the fake's clock at its first read, which the fixtures'
	// times are read against, and set when each body set was set, which
	// its times are: a box's times stay put from one read to the next,
	// so the deploy in flight is the same deploy at each.
	anchor time.Time
	set    map[string]time.Time
	// firing is what the demo's script fires (Arrive), newest first.
	firing []Arrival
}

// Call is one read the fake answered: for a logs read, the cursor it
// sent too.
type Call struct {
	Job   model.Job
	At    time.Time
	After string
}

// Set makes the read keyed k fail with err, or answer again with nil.
func (f *Fake) Set(k string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Errs == nil {
		f.Errs = map[string]error{}
	}
	if err == nil {
		delete(f.Errs, k)
		return
	}
	f.Errs[k] = err
}

// Body replaces the fixture at path with body.
func (f *Fake) Body(path, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Bodies == nil {
		f.Bodies = map[string]string{}
	}
	f.Bodies[path] = body
	if f.set == nil {
		f.set = map[string]time.Time{}
	}
	if f.Now != nil {
		f.set[path] = f.Now()
	}
}

// bodyIfNone sets path's body when none is set, at one hold of the
// lock: the demo's script (Arrive) may set it meanwhile.
func (f *Fake) bodyIfNone(path, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, set := f.Bodies[path]; set {
		return
	}
	if f.Bodies == nil {
		f.Bodies = map[string]string{}
	}
	f.Bodies[path] = body
	if f.set == nil {
		f.set = map[string]time.Time{}
	}
	if f.Now != nil {
		f.set[path] = f.Now()
	}
}

var token = regexp.MustCompile(`"@(-?[0-9]+)([smhd])"`)

var units = map[string]time.Duration{"s": time.Second, "m": time.Minute, "h": time.Hour, "d": 24 * time.Hour}

// load reads a fixture, makes its times real, and decodes it into v.
func (f *Fake) load(ctx context.Context, j model.Job, key, path string, v any) ([]byte, error) {
	if f.Delay > 0 {
		t := time.NewTimer(f.Delay)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil, ctx.Err()
		case <-t.C:
		}
	}
	f.mu.Lock()
	now := f.Now()
	f.Calls = append(f.Calls, Call{Job: j, At: now})
	if f.anchor.IsZero() {
		f.anchor = now
	}
	err := f.Errs[key]
	body, replaced := f.Bodies[path]
	anchor := f.anchor
	if at, ok := f.set[path]; ok && replaced {
		anchor = at
	}
	f.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if !replaced {
		b, err := fs.ReadFile(fixtures, "fixtures/"+path)
		if err != nil {
			host := f.Host
			if host == "" {
				host = Host
			}
			return nil, &model.Failure{Kind: model.FailNotFound, Message: host + ` answered 404; the box says: "no such record"`}
		}
		body = string(b)
	}
	body = token.ReplaceAllStringFunc(body, func(m string) string {
		p := token.FindStringSubmatch(m)
		n, _ := strconv.Atoi(p[1])
		return `"` + anchor.Add(time.Duration(n)*units[p[2]]).UTC().Format(time.RFC3339) + `"`
	})
	if err := json.Unmarshal([]byte(body), v); err != nil {
		return nil, fmt.Errorf("fixture %s: %w", path, err)
	}
	return []byte(body), nil
}

// WhoAmI answers whoami.json.
func (f *Fake) WhoAmI(ctx context.Context) (model.Got[wire.WhoAmI], error) {
	var g model.Got[wire.WhoAmI]
	b, err := f.load(ctx, model.Job{Kind: model.KWhoAmI}, "whoami", "whoami.json", &g.V)
	g.Body = b
	return g, err
}

// Apps answers apps.json, whose names it takes as the TUI does,
// as client.AppNames does: the fake stands in for the client package,
// whose import the TUI's packages may not have.
func (f *Fake) Apps(ctx context.Context) (model.Got[[]string], error) {
	var list wire.Apps
	b, err := f.load(ctx, model.Job{Kind: model.KApps}, "apps", "apps.json", &list)
	names := make([]string, len(list.Apps))
	for i, e := range list.Apps {
		names[i] = e.Name
	}
	return model.Got[[]string]{V: names, Body: b}, err
}

// Status answers status/<app>.json.
func (f *Fake) Status(ctx context.Context, app string) (model.Got[wire.Status], error) {
	var g model.Got[wire.Status]
	b, err := f.load(ctx, model.Job{Kind: model.KStatus, App: app}, app, "status/"+app+".json", &g.V)
	g.Body = b
	return g, err
}

// Deploy answers deploys/<app>/<version>.json, else the status's last
// deploy when it is that version.
func (f *Fake) Deploy(ctx context.Context, app, version string) (model.Got[wire.DeployResult], error) {
	var g model.Got[wire.DeployResult]
	j := model.Job{Kind: model.KDeploy, App: app, Version: version}
	b, err := f.load(ctx, j, app+"@"+version, "deploys/"+app+"/"+version+".json", &g.V)
	if model.NotFound(err) {
		var st wire.Status
		if _, serr := f.load(ctx, j, app, "status/"+app+".json", &st); serr == nil && st.LastDeploy != nil && st.LastDeploy.Version == version {
			b, _ = json.Marshal(st.LastDeploy)
			return model.Got[wire.DeployResult]{V: *st.LastDeploy, Body: b}, nil
		}
	}
	g.Body = b
	return g, err
}

// BoxStatus answers box.json.
func (f *Fake) BoxStatus(ctx context.Context) (model.Got[wire.BoxStatus], error) {
	var g model.Got[wire.BoxStatus]
	b, err := f.load(ctx, model.Job{Kind: model.KBox}, "box", "box.json", &g.V)
	g.Body = b
	return g, err
}

// Backups answers backups.json.
func (f *Fake) Backups(ctx context.Context) (model.Got[wire.Backups], error) {
	var g model.Got[wire.Backups]
	b, err := f.load(ctx, model.Job{Kind: model.KBackups}, "backups", "backups.json", &g.V)
	g.Body = b
	return g, err
}

// Alerts answers alerts/<app>.json, or no alert held for an app with
// none: every app of the fixtures is on a box with a monitor.
func (f *Fake) Alerts(ctx context.Context, app string) (model.Got[wire.Alerts], error) {
	var g model.Got[wire.Alerts]
	j := model.Job{Kind: model.KAlerts, App: app}
	path := "alerts/" + app + ".json"
	if _, err := fs.Stat(fixtures, "fixtures/"+path); err != nil {
		f.bodyIfNone(path, `{"monitor":"on","alerts":[]}`)
	}
	b, err := f.load(ctx, j, "alerts:"+app, path, &g.V)
	g.Body = b
	return g, err
}

// BoxAlerts answers box-alerts.json.
func (f *Fake) BoxAlerts(ctx context.Context) (model.Got[wire.BoxAlerts], error) {
	var g model.Got[wire.BoxAlerts]
	b, err := f.load(ctx, model.Job{Kind: model.KBoxAlerts}, "box-alerts", "box-alerts.json", &g.V)
	g.Body = b
	return g, err
}

// Rules answers rules/<app>.json, or the store on with no rule for an
// app with none.
func (f *Fake) Rules(ctx context.Context, app string) (model.Got[wire.Rules], error) {
	var g model.Got[wire.Rules]
	path := "rules/" + app + ".json"
	f.mu.Lock()
	_, replaced := f.Bodies[path]
	f.mu.Unlock()
	if _, err := fs.Stat(fixtures, "fixtures/"+path); err != nil && !replaced {
		f.Body(path, `{"store":"on","alerts":[]}`)
	}
	b, err := f.load(ctx, model.Job{Kind: model.KRules, App: app}, "rules:"+app, path, &g.V)
	g.Body = b
	return g, err
}

// BoxRules answers box-rules.json.
func (f *Fake) BoxRules(ctx context.Context) (model.Got[wire.Rules], error) {
	var g model.Got[wire.Rules]
	b, err := f.load(ctx, model.Job{Kind: model.KBoxRules}, "box-rules", "box-rules.json", &g.V)
	g.Body = b
	return g, err
}

// Logs answers logs/<app>.json: to a tail (after ""), the fixture or
// what a test set (Body); to a follow, what a test set, else no new
// line, as a box whose app writes nothing more. An app with no fixture
// holds no line.
func (f *Fake) Logs(ctx context.Context, app, after string) (model.Got[wire.Logs], error) {
	var g model.Got[wire.Logs]
	path := "logs/" + app + ".json"
	f.mu.Lock()
	_, replaced := f.Bodies[path]
	f.mu.Unlock()
	_, err := fs.Stat(fixtures, "fixtures/"+path)
	if !replaced && (after != "" || err != nil) {
		f.Body(path, `{"kept":"on","lines":[],"more":false,"gap":false}`)
		defer func() {
			f.mu.Lock()
			delete(f.Bodies, path)
			f.mu.Unlock()
		}()
	}
	f.mu.Lock()
	n := len(f.Calls)
	f.mu.Unlock()
	b, err := f.load(ctx, model.Job{Kind: model.KLogs, App: app}, "logs:"+app, path, &g.V)
	f.mu.Lock()
	if len(f.Calls) > n {
		f.Calls[n].After = after
	}
	f.mu.Unlock()
	g.Body = b
	return g, err
}

// Series answers series/<app>/<range>.json when a test gave one
// (Body), else a series it makes over the window ending at its clock's
// last step: every app's memory and CPU, and for blog and shop their
// requests too, with a gap of eight hours (a stop) three days back, so a
// screen shows a window whole (1h, 24h), a gap (7d, 14d) and the request
// panels.
// For an app the fixtures do not have, the store holds nothing.
func (f *Fake) Series(ctx context.Context, app, rng string) (model.Got[wire.Series], error) {
	var g model.Got[wire.Series]
	j := model.Job{Kind: model.KSeries, App: app, Range: rng}
	path := "series/" + app + "/" + rng + ".json"
	f.mu.Lock()
	_, replaced := f.Bodies[path]
	now := f.Now()
	f.mu.Unlock()
	if !replaced {
		b, err := json.Marshal(made(app, rng, now))
		if err != nil {
			return g, err
		}
		f.Body(path, string(b))
	}
	b, err := f.load(ctx, j, "series:"+app, path, &g.V)
	g.Body = b
	if !replaced {
		f.mu.Lock()
		delete(f.Bodies, path)
		f.mu.Unlock()
	}
	return g, err
}

// BoxSeries answers box-series/<range>.json when a test gave one
// (Body), else the box's series it makes over the window ending at its
// clock's last step (madeBox).
func (f *Fake) BoxSeries(ctx context.Context, rng string) (model.Got[wire.Series], error) {
	var g model.Got[wire.Series]
	path := "box-series/" + rng + ".json"
	f.mu.Lock()
	_, replaced := f.Bodies[path]
	now := f.Now()
	f.mu.Unlock()
	if !replaced {
		b, err := json.Marshal(madeBox(rng, now))
		if err != nil {
			return g, err
		}
		f.Body(path, string(b))
	}
	b, err := f.load(ctx, model.Job{Kind: model.KBoxSeries, Range: rng}, "box-series", path, &g.V)
	g.Body = b
	if !replaced {
		f.mu.Lock()
		delete(f.Bodies, path)
		f.mu.Unlock()
	}
	return g, err
}

// madeBox is the box's series over rng ending at now's last step: every
// app's memory and cpu, and the requests of blog and shop, added up from
// made's; moteld's own, and the disks' free space falling slowly, from a
// sine as made's are.
func madeBox(rng string, now time.Time) wire.Series {
	s := wire.Series{Store: wire.StoreOn, Window: rng, Panels: []wire.Panel{}}
	span := model.SeriesSpan(rng)
	if span == 0 {
		return s
	}
	entries, _ := fs.ReadDir(fixtures, "fixtures/status")
	sums := map[string]map[float64]float64{}
	add := func(name string, t, v float64) {
		if sums[name] == nil {
			sums[name] = map[float64]float64{}
		}
		sums[name][t] += v
	}
	for _, e := range entries {
		name := e.Name()
		if len(name) <= len(".json") || name[len(name)-len(".json"):] != ".json" {
			continue
		}
		m := made(name[:len(name)-len(".json")], rng, now)
		s.StepSeconds, s.End = m.StepSeconds, m.End
		rates := map[float64]float64{}
		for _, p := range m.Panels {
			for _, pt := range p.Points {
				add(p.Name, pt[0], pt[1])
				if p.Name == wire.PanelRequests {
					rates[pt[0]] = pt[1]
				}
			}
		}
		// The 5xx share of every app's requests together: each app's
		// share weighed by its rate.
		for _, p := range m.Panels {
			if p.Name == wire.Panel5xx {
				for _, pt := range p.Points {
					add("5xx", pt[0], pt[1]*rates[pt[0]])
				}
			}
		}
	}
	if s.End == nil {
		return s
	}
	panels := map[string][][2]float64{}
	step := time.Duration(s.StepSeconds) * time.Second
	for t := s.End.Add(-span); !t.After(*s.End); t = t.Add(step) {
		ts := float64(t.Unix())
		at := func(name string, v float64) { panels[name] = append(panels[name], [2]float64{ts, v}) }
		if v, ok := sums[wire.PanelMemory][ts]; ok {
			at(wire.PanelAppsMemory, v)
		}
		if v, ok := sums[wire.PanelCPU][ts]; ok {
			at(wire.PanelAppsCPU, math.Round(v*1e6)/1e6)
		}
		if v, ok := sums[wire.PanelRequests][ts]; ok {
			at(wire.PanelRequests, math.Round(v*1e6)/1e6)
			if v > 0 {
				// None where nothing was sent, as the box's.
				at(wire.Panel5xx, math.Round(sums["5xx"][ts]/v*1e4)/1e4)
			}
		}
		x := ts / 3600
		day := (math.Sin(x*2*math.Pi/24) + 1) / 2
		at(wire.PanelMoteldMemory, math.Round((70+12*day)*(1<<20)))
		at(wire.PanelMoteldCPU, math.Round((0.004+0.006*day)*1e6)/1e6)
		// About 21 GiB free, a GiB less a week, and less by day than by
		// night.
		at(wire.PanelDiskFree, math.Round((21+s.End.Sub(t).Hours()/168)*(1<<30)-300*(1<<20)*day))
	}
	for _, p := range []struct{ name, unit string }{{wire.PanelAppsMemory, wire.UnitBytes}, {wire.PanelAppsCPU, wire.UnitCores},
		{wire.PanelMoteldMemory, wire.UnitBytes}, {wire.PanelMoteldCPU, wire.UnitCores}, {wire.PanelRequests, wire.UnitPerSecond},
		{wire.Panel5xx, wire.UnitShare}, {wire.PanelDiskFree, wire.UnitBytes}} {
		if pts := panels[p.name]; len(pts) > 0 {
			s.Panels = append(s.Panels, wire.Panel{Name: p.name, Unit: p.unit, Points: pts})
		}
	}
	return s
}

// made is the series Series makes of app over rng ending at now's last
// step: numbers from a sine and the app's name, so a screen draws the
// same plots at every run.
func made(app, rng string, now time.Time) wire.Series {
	spans := map[string]time.Duration{"1h": time.Hour, "24h": 24 * time.Hour, "7d": 7 * 24 * time.Hour, "14d": 14 * 24 * time.Hour}
	steps := map[string]time.Duration{"1h": time.Minute, "24h": 5 * time.Minute, "7d": 30 * time.Minute, "14d": time.Hour}
	span, step := spans[rng], steps[rng]
	s := wire.Series{Store: wire.StoreOn, Window: rng, Panels: []wire.Panel{}}
	if span == 0 {
		return s
	}
	end := now.Truncate(step).UTC()
	s.StepSeconds, s.End = int(step/time.Second), &end
	if _, err := fs.Stat(fixtures, "fixtures/status/"+app+".json"); err != nil {
		return s
	}
	seed := 0.0
	for _, c := range app {
		seed += float64(c)
	}
	observed := app == "blog" || app == "shop"
	panels := map[string][][2]float64{}
	for t := end.Add(-span); !t.After(end); t = t.Add(step) {
		back := end.Sub(t)
		// Stopped: no point. Past the 24h window, which the site's
		// screen shows; eight hours, so it breaks more than one cell of
		// the 7d and 14d plots.
		if back > 72*time.Hour && back < 80*time.Hour {
			continue
		}
		x := float64(t.Unix())/3600 + seed
		ts := float64(t.Unix())
		day := (math.Sin(x*2*math.Pi/24) + 1) / 2
		// The CPU and the requests follow the day hours apart from the
		// memory, so the plots are not one shape.
		busy := (math.Sin((x-7)*2*math.Pi/24) + 1) / 2
		panels[wire.PanelMemory] = append(panels[wire.PanelMemory], [2]float64{ts, math.Round((120 + 60*day + float64(int(seed)%40)) * (1 << 20))})
		panels[wire.PanelCPU] = append(panels[wire.PanelCPU], [2]float64{ts, math.Round((0.02+0.05*busy)*1e6) / 1e6})
		if observed {
			panels[wire.PanelRequests] = append(panels[wire.PanelRequests], [2]float64{ts, math.Round((2+6*busy)*1e6) / 1e6})
			panels[wire.Panel5xx] = append(panels[wire.Panel5xx], [2]float64{ts, math.Round(0.004*busy*busy*1e4) / 1e4})
			panels[wire.PanelP95] = append(panels[wire.PanelP95], [2]float64{ts, math.Round((40+80*busy*busy)*10) / 10})
		}
	}
	for _, p := range []struct{ name, unit string }{{wire.PanelMemory, wire.UnitBytes}, {wire.PanelCPU, wire.UnitCores},
		{wire.PanelRequests, wire.UnitPerSecond}, {wire.Panel5xx, wire.UnitShare}, {wire.PanelP95, wire.UnitMs}} {
		if pts := panels[p.name]; len(pts) > 0 {
			s.Panels = append(s.Panels, wire.Panel{Name: p.name, Unit: p.unit, Points: pts})
		}
	}
	return s
}

// Key is the key the demo says it signs with: a made-up one.
var Key = model.Key{
	Fingerprint: "SHA256:SAMPLE0000000000000000000000000000000000000",
	Shown:       "~/.ssh/id_ed25519.pub",
	Source:      "the default file",
	Line:        "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIMuTYJV40qpZ7rH7T4/BJP6ERoj5JgqFQwHIEBTe5wrn", // gitleaks:allow — made up for this test
}
