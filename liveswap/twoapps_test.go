package liveswap

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/smallhoursorg/motel/liveswap/access"
	"github.com/smallhoursorg/motel/liveswap/access/accesstest"
	"github.com/smallhoursorg/motel/liveswap/deploytrust"
	"github.com/smallhoursorg/motel/liveswap/deploytrust/trusttest"
	"github.com/smallhoursorg/motel/liveswap/wire"
)

// The two-apps-two-people test (DESIGN-access.md, "Scoping as
// structure"): one webhook running two apps, each deployed, each with
// a canary value in its env_file, and every kind of caller. For every
// row of both route tables and every caller it asserts the status the
// action table gives, and that no 200 holds the name, the canary or
// the socket path of an app the caller may not view; and that each row
// of the app list holds nothing of the other app, and its own canary
// only as its filter's marker. Alertmanager holds an alert of each app
// and a box event naming the first: an app-scoped row's answer holds
// its own app's alert alone. (That a box event carries no app label,
// whatever its instance names, is notify's: TestHeldAlerts.) The
// store holds a series of each app, its points carrying a number of
// the app's: an app's series row holds its own app's number alone. It reads the route tables, and a row
// whose shape it does not know fails it, so a route added without its
// expectations fails here. The rules source lists a rule of every app
// with each app's number, a rule pinned to each, and the box's own: an
// app's read of the rules holds its own number and pinned rule alone.

// twoApps are the test's apps: names no JSON key or word of a body
// holds by chance.
var twoApps = []string{"appalpha", "appbravo"}

type twoAppsRig struct {
	h       *Handler
	deploy  map[string]ed25519.PrivateKey // each app's deploy source
	canary  map[string]string
	sockets map[string]string // each app's run directory, which its socket is under
	people  map[string]accesstest.Key
	views   map[string][]string // the apps each caller may read
	onBox   map[string]bool     // the callers whose grant is on the box
	journal identLogs           // every app's journal, each its own lines
}

func newTwoAppsRig(t *testing.T) *twoAppsRig {
	t.Helper()
	r := &twoAppsRig{
		deploy: map[string]ed25519.PrivateKey{}, canary: map[string]string{}, sockets: map[string]string{},
		people: map[string]accesstest.Key{
			"viewer of appalpha":  accesstest.Ed25519(),
			"viewer of appbravo":  accesstest.SKEd25519(),
			"viewer of the box":   accesstest.Ed25519(),
			"logs of appalpha":    accesstest.Ed25519(),
			"logs of the box":     accesstest.SKEd25519(),
			"no grant":            accesstest.Ed25519(),
			"a key no line lists": accesstest.Ed25519(),
		},
		views: map[string][]string{
			"viewer of appalpha":   {"appalpha"},
			"viewer of appbravo":   {"appbravo"},
			"viewer of the box":    twoApps,
			"logs of appalpha":     {"appalpha"},
			"logs of the box":      twoApps,
			"deployer of appalpha": {"appalpha"},
			"deployer of appbravo": {"appbravo"},
		},
		onBox:   map[string]bool{"viewer of the box": true, "logs of the box": true},
		journal: identLogs{byIdent: map[string]*scriptedLogs{}},
	}
	app := &App{managed: map[string]*managedApp{}, observed: new(sync.Map)}
	for _, name := range twoApps {
		priv, pub := trusttest.GenerateKey()
		r.deploy[name] = priv
		r.canary[name] = "canary-" + name + "-5f1d0c7e9a"
		spec := testSpec(t)
		spec.name = name
		spec.dirs = newAppDirs(shortTempDir(t), name)
		spec.trust = []deploytrust.Source{localSource(t, pub, name)}
		spec.envFile = filepath.Join(t.TempDir(), name+".env")
		if err := os.WriteFile(spec.envFile, []byte("SECRET_TOKEN="+r.canary[name]+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		ma := newManagedApp(name)
		ma.spec = spec
		ma.verifiers = deploytrust.Verifiers(spec.trust, nil)
		ma.runner, ma.prober, ma.fetch, ma.clock, ma.store = &fakeRunner{}, &fakeProber{}, &fakeFetcher{}, newFakeClock(), &fakeStore{}
		ma.logger = zap.NewNop()
		ma.wdCtx, ma.wdCancel = context.WithCancel(context.Background())
		t.Cleanup(ma.wdCancel)
		if err := ma.Deploy(context.Background(), deployRequest{url: "https://x/" + name + ".tgz", version: "v1"}); err != nil {
			t.Fatal(err)
		}
		// Then a deploy whose version and deployer hold the canary, which
		// fails: its record is the newest (the version sorts after v1, for
		// two records written in one tick), so the canary is in two fields
		// the app list's summary carries, newest_deploy's version and
		// deployed_by, as a deployer could shape them.
		fetch := ma.fetch.(*fakeFetcher)
		fetch.err = errors.New("the download failed")
		if err := ma.Deploy(context.Background(), deployRequest{url: "https://x/" + name + "2.tgz", version: "z-" + r.canary[name], by: "local:" + r.canary[name]}); err == nil {
			t.Fatal("the canary's deploy succeeded")
		}
		fetch.err = nil
		r.sockets[name] = spec.dirs.root
		// The journal holds a line of each app under its own identifier,
		// holding its log canary and its env_file's value.
		spec.deployLogLines = 200
		ma.logs = r.journal
		lines := appJournal(1, func(int) string { return logCanary(name) + " said " + r.canary[name] })
		lines[0].userUnit = unitPrefix + name + ".v1.0a1b2c3d0a1b2c3d.service"
		r.journal.byIdent[syslogIdentifier(name)] = &scriptedLogs{journal: lines}
		app.managed[name] = ma
	}
	var l access.Lines
	for who, k := range r.people {
		if who == "a key no line lists" {
			continue
		}
		key, err := access.ParsePerson([]string{strings.ReplaceAll(who, " ", "-"), k.Type(), k.B64()})
		if err != nil {
			t.Fatal(err)
		}
		l.Keys = append(l.Keys, key)
	}
	for _, args := range [][]string{
		{"viewer-of-appalpha", "viewer", "app", "appalpha"},
		{"viewer-of-appbravo", "viewer", "app", "appbravo"},
		{"viewer-of-the-box", "viewer", "box"},
		{"logs-of-appalpha", "logs", "app", "appalpha"},
		{"logs-of-the-box", "logs", "box"},
	} {
		g, err := access.ParseGrant(args)
		if err != nil {
			t.Fatal(err)
		}
		l.Grants = append(l.Grants, g)
	}
	if _, err := access.CheckLines(l, &access.Around{Apps: twoApps, Channels: true}); err != nil {
		t.Fatal(err)
	}
	r.h = &Handler{app: app, logger: zap.NewNop(), limiter: deploytrust.NewLimiter(newFakeClock()), people: access.NewRegistry(personBox, l)}
	// Alertmanager holds an alert of each app, its summary holding the
	// app's alert canary, and a box event that names appalpha in its
	// instance and summary, as backup_stale/<app> does: no answer to any
	// caller may hold another app's alert, and none the box's.
	held := []AppAlert{{Alert: wire.Alert{Name: "backup_stale", Severity: "critical",
		Summary: "the backup of appalpha is stale: " + boxAlertCanary, State: "active"}}}
	for _, name := range twoApps {
		held = append(held, AppAlert{App: name, Alert: wire.Alert{Name: "errors_high", Severity: "warning",
			Summary: name + ": " + alertCanary(name), State: "active"}})
	}
	app.SetAlertsSource(&fakeAlerts{held: held, ok: true})
	app.SetRulesSource(&fakeRules{l: twoAppsRules()})
	// The store holds a series of each app whose points carry the app's
	// series canary, a number: no answer to any caller may hold another
	// app's, and each app's 200 holds its own.
	byApp := map[string]wire.Series{}
	for _, name := range twoApps {
		byApp[name] = wire.Series{Store: wire.StoreOn, Window: "24h", StepSeconds: 300, Panels: []wire.Panel{
			{Name: wire.PanelMemory, Unit: wire.UnitBytes, Points: [][2]float64{{1794000000, seriesCanary(name)}}}}}
	}
	// The box's series holds a number of its own, which only the box's
	// read holds.
	box := wire.Series{Store: wire.StoreOn, Window: "1h", StepSeconds: 60, Panels: []wire.Panel{
		{Name: wire.PanelDiskFree, Unit: wire.UnitBytes, Points: [][2]float64{{1794000000, boxSeriesCanary}}}}}
	app.SetSeriesSource(&fakeSeries{byApp: byApp, box: &box})
	return r
}

// boxSeriesCanary is in the box's series, which only a read of the
// box's holds.
const boxSeriesCanary = 619283746

// seriesCanary is in app's series, which only a read of app holds.
func seriesCanary(app string) float64 {
	return map[string]float64{"appalpha": 731948265, "appbravo": 582017346}[app]
}

// The rules canaries: each app's number of a rule of every app, and the
// name of the rule pinned to it, which only a read of that app (or the
// box's) holds; and the box's own rule's filesystem, which only the
// box's holds.
var (
	ruleValueCanary = map[string]float64{"appalpha": 0.4417, "appbravo": 0.7731}
	pinnedRule      = map[string]string{"appalpha": "pinned_first", "appbravo": "pinned_second"}
)

const boxRuleCanary = "/srv/box-rule-canary"

// ruleCanaries are what a read of app's rules holds of app alone.
func ruleCanaries(app string) []string {
	return []string{strconv.FormatFloat(ruleValueCanary[app], 'f', -1, 64), pinnedRule[app]}
}

// twoAppsRules is the box's listing: a rule of every app with each
// app's number, a rule pinned to each, a box rule and a box check whose
// readings name each app in their instance.
func twoAppsRules() wire.RulesListing {
	at := time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)
	l := wire.RulesListing{Store: &wire.StoreQueries{Socket: "/run/motel-metrics/vm.sock", Values: wire.StoreOn}, Alerts: []wire.AlertListing{
		{Name: "backup_stale", Source: "motel check", Severity: "critical", Subject: "box", Kind: "threshold"},
		{Name: "disk_filling", Source: "operator", Severity: "critical", Subject: "box", Kind: "threshold", ValueQuery: "min by (path) (x)",
			Readings: []wire.Reading{{Instance: boxRuleCanary, Value: num(-1), MeasuredAt: at, State: wire.RuleInactive}}},
		{Name: "errors_high", Source: "operator", Severity: "warning", Subject: "app", Kind: "threshold", ValueQuery: "sum by (app) (x)"},
	}}
	for _, name := range twoApps {
		l.Alerts[0].Readings = append(l.Alerts[0].Readings, wire.Reading{Instance: name, Value: num(60), MeasuredAt: at})
		l.Alerts[2].Readings = append(l.Alerts[2].Readings, wire.Reading{App: name, Value: num(ruleValueCanary[name]), MeasuredAt: at, State: wire.RulePending, ActiveSince: &at})
		l.Alerts = append(l.Alerts, wire.AlertListing{Name: pinnedRule[name], Source: "operator", Severity: "warning", Subject: "app", App: name, Kind: "threshold",
			ValueQuery: `sum by (app) (x{app="` + name + `"})`, Readings: []wire.Reading{{App: name, Value: num(0.5), MeasuredAt: at, State: wire.RuleInactive}}})
	}
	return l
}

// boxAlertCanary is in the box's own alert, which no app's read holds.
const boxAlertCanary = "box-canary-0c41e5"

// alertCanary is in app's alert, which only a read of app holds.
func alertCanary(app string) string { return "alert-canary-" + app + "-77e2" }

// authorization is a caller's header: a person's token, a deploy
// source's, the box channel's (a source liveswap does not trust), or
// none.
func (r *twoAppsRig) authorization(t *testing.T, caller string) string {
	if k, ok := r.people[caller]; ok {
		return token(k)
	}
	switch caller {
	case "deployer of appalpha":
		return "Bearer " + trusttest.Mint(t, r.deploy["appalpha"], "appalpha", nil)
	case "deployer of appbravo":
		return "Bearer " + trusttest.Mint(t, r.deploy["appbravo"], "appbravo", nil)
	case "the box channel's source":
		priv, _ := trusttest.GenerateKey()
		return "Bearer " + trusttest.Mint(t, priv, "box", nil)
	}
	return ""
}

// motelAppRequest is a request of an app-scoped row under /_motel/ on
// app, or nil for a read this test does not know.
func motelAppRequest(rt motelAppRoute, app string) *http.Request {
	switch rt.read {
	case "alerts", "rules":
		return httptest.NewRequest(http.MethodGet, "http://"+personBox+motelAppsPrefix+app+"/"+rt.read, nil)
	case "series":
		return httptest.NewRequest(http.MethodGet, "http://"+personBox+motelAppsPrefix+app+"/series?range=24h", nil)
	case "logs":
		return httptest.NewRequest(http.MethodGet, "http://"+personBox+motelAppsPrefix+app+"/logs?lines=50", nil)
	}
	return nil
}

// logCanary is in app's journal, which only a read of app's logs holds.
func logCanary(app string) string { return "log-canary-" + app + "-3e8a1f" }

// identLogs is a journal of several apps: each read is of the
// identifier its argv selects, and of nothing else.
type identLogs struct{ byIdent map[string]*scriptedLogs }

func (j identLogs) entries(ctx context.Context, args []string, each func([]byte) bool) error {
	for _, a := range args {
		if ident, ok := strings.CutPrefix(a, "SYSLOG_IDENTIFIER="); ok && j.byIdent[ident] != nil {
			return j.byIdent[ident].entries(ctx, args, each)
		}
	}
	return nil
}

// appReadCanaries are what an app-scoped read of app holds of app
// alone, and boxReadCanaries what none holds: the box's own.
func appReadCanaries(read, app string) []string {
	switch read {
	case "rules":
		return ruleCanaries(app)
	case "series":
		return []string{strconv.FormatFloat(seriesCanary(app), 'f', -1, 64)}
	case "logs":
		return []string{logCanary(app)}
	}
	return []string{alertCanary(app)}
}

func boxReadCanaries(read string) []string {
	switch read {
	case "rules":
		return []string{boxRuleCanary}
	case "series":
		return []string{strconv.Itoa(boxSeriesCanary)}
	}
	return []string{boxAlertCanary}
}

// rowRequest is a request of the row's shape on app, or nil for a shape
// this test does not know: the row then has no expectations.
func rowRequest(rt route, app string) *http.Request {
	var req *http.Request
	switch rt.shape {
	case "?deploy=<v>":
		req = httptest.NewRequest(rt.method, "http://"+personBox+"/"+app+"?deploy=v1", nil)
	case "[?range=1h|24h]":
		req = httptest.NewRequest(rt.method, "http://"+personBox+"/"+app+"?range=24h", nil)
	case "a gzip body [?version=<v>]":
		req = httptest.NewRequest(rt.method, "http://"+personBox+"/"+app+"?version=v9", strings.NewReader("not a gzip"))
		req.Header.Set("Content-Type", "application/gzip")
	case "?rollback=<v>":
		req = httptest.NewRequest(rt.method, "http://"+personBox+"/"+app+"?rollback=v1", nil)
	case "a JSON body":
		req = httptest.NewRequest(rt.method, "http://"+personBox+"/"+app, strings.NewReader(`{"url":"https://x/`+app+`.tgz","version":"v1"}`))
	default:
		return nil
	}
	return req
}

func TestTwoAppsTwoPeople(t *testing.T) {
	callers := []string{
		"viewer of appalpha", "viewer of appbravo", "viewer of the box", "logs of appalpha", "logs of the box", "no grant", "a key no line lists",
		"deployer of appalpha", "deployer of appbravo", "the box channel's source", "no token",
	}
	r := newTwoAppsRig(t)
	views := func(caller, app string) bool {
		for _, a := range r.views[caller] {
			if a == app {
				return true
			}
		}
		return false
	}
	person := func(caller string) bool {
		_, ok := r.people[caller]
		return ok && caller != "a key no line lists"
	}
	// leaks fails a 200 that names an app the caller may not view, its
	// canary, or its socket's directory.
	leaks := func(what, caller, body string, may func(app string) bool) {
		t.Helper()
		for _, other := range twoApps {
			if may(other) {
				continue
			}
			for _, s := range []string{other, r.canary[other], r.sockets[other]} {
				if strings.Contains(body, s) {
					t.Errorf("%s, %s: the 200 holds %q: %s", caller, what, s, body)
				}
			}
		}
	}
	// The rows under /_motel/ first, while each app's newest deploy is
	// still the canary's: the deployers' acts below change it.
	for _, rt := range motelRoutes {
		for _, caller := range callers {
			req := httptest.NewRequest(http.MethodGet, "http://"+personBox+rt.path, nil)
			if auth := r.authorization(t, caller); auth != "" {
				req.Header.Set("Authorization", auth)
			}
			w := httptest.NewRecorder()
			if err := r.h.ServeHTTP(w, req, nil); err != nil {
				t.Fatal(err)
			}
			want := http.StatusUnauthorized // a deploy token is judged against the global sources: none here
			switch {
			case person(caller) && (rt.action == access.BoxBackups || rt.action == access.BoxAlerts || rt.action == access.BoxRules || rt.action == access.BoxSeries) && !r.onBox[caller]:
				// The box's backups, alerts and silences, and its rules with
				// every app's numbers, name every app, and its series adds
				// every app's numbers together: a viewer or a logs reader of
				// the box's alone.
				want = http.StatusForbidden
			case person(caller) && rt.action == access.BoxHealth:
				// No caller here holds a health grant, which no other
				// grant gives (TestHealthRoute reads it).
				want = http.StatusForbidden
			case person(caller):
				want = http.StatusOK
			}
			if w.Code != want {
				t.Errorf("%s, GET %s: %d %s, want %d", caller, rt.path, w.Code, w.Body, want)
			}
			if w.Code == http.StatusOK {
				leaks("GET "+rt.path, caller, w.Body.String(), func(other string) bool { return views(caller, other) })
			}
			if w.Code == http.StatusOK && rt.action == access.BoxApps {
				r.rowsKeepToTheirApp(t, caller, w.Body.Bytes(), r.views[caller])
			}
			if w.Code == http.StatusOK && rt.action == access.BoxAlerts {
				// Every alert, the box's own among them.
				for _, c := range []string{boxAlertCanary, alertCanary("appalpha"), alertCanary("appbravo")} {
					if !strings.Contains(w.Body.String(), c) {
						t.Errorf("%s, GET %s: the 200 does not hold %q: %s", caller, rt.path, c, w.Body)
					}
				}
			}
			if w.Code == http.StatusOK && rt.action == access.BoxSeries {
				for _, c := range boxReadCanaries("series") {
					if !strings.Contains(w.Body.String(), c) {
						t.Errorf("%s, GET %s: the 200 does not hold %q: %s", caller, rt.path, c, w.Body)
					}
				}
			}
			if w.Code == http.StatusOK && rt.action == access.BoxRules {
				// Every rule and every number, the box's own among them.
				for _, c := range append(append([]string{boxRuleCanary}, ruleCanaries("appalpha")...), ruleCanaries("appbravo")...) {
					if !strings.Contains(w.Body.String(), c) {
						t.Errorf("%s, GET %s: the 200 does not hold %q: %s", caller, rt.path, c, w.Body)
					}
				}
			}
		}
	}
	// The app-scoped rows under /_motel/: each app's for every caller,
	// a person's only, as far as their grants cover it.
	for _, rt := range motelAppRoutes {
		for _, app := range twoApps {
			for _, caller := range callers {
				req := motelAppRequest(rt, app)
				if req == nil {
					t.Fatalf("the row %s<app>/%s has no request in this test: write its expectations", motelAppsPrefix, rt.read)
				}
				if auth := r.authorization(t, caller); auth != "" {
					req.Header.Set("Authorization", auth)
				}
				w := httptest.NewRecorder()
				if err := r.h.ServeHTTP(w, req, nil); err != nil {
					t.Fatal(err)
				}
				what := "GET " + req.URL.Path
				want := http.StatusUnauthorized // a deploy token is judged against the global sources: none here
				may := views(caller, app)
				if rt.action == access.AppLogs {
					// A logs grant's alone: no viewer reads logs.
					may = may && strings.HasPrefix(caller, "logs of ")
				}
				switch {
				case person(caller) && may:
					want = http.StatusOK
				case person(caller):
					want = http.StatusForbidden
				}
				if w.Code != want {
					t.Errorf("%s, %s: %d %s, want %d", caller, what, w.Code, w.Body, want)
				}
				body := w.Body.String()
				for _, other := range twoApps {
					// Every read's canaries of the other app: an alerts read
					// holds no rule of it either.
					for _, read := range []string{"alerts", "rules", "series", "logs"} {
						for _, c := range appReadCanaries(read, other) {
							if other != app && strings.Contains(body, c) {
								t.Errorf("%s, %s: the answer holds %s's %q: %s", caller, what, other, c, body)
							}
						}
					}
				}
				for _, c := range slices.Concat(boxReadCanaries("alerts"), boxReadCanaries("rules"), boxReadCanaries("series")) {
					if strings.Contains(body, c) {
						t.Errorf("%s, %s: the answer holds the box's %q: %s", caller, what, c, body)
					}
				}
				if w.Code == http.StatusOK {
					leaks(what, caller, body, func(other string) bool { return other == app })
					for _, c := range appReadCanaries(rt.read, app) {
						if !strings.Contains(body, c) {
							t.Errorf("%s, %s: the 200 does not hold its own app's %q: %s", caller, what, c, body)
						}
					}
				}
			}
		}
	}
	for _, rt := range routes {
		for _, app := range twoApps {
			for _, caller := range callers {
				req := rowRequest(rt, app)
				if req == nil {
					t.Fatalf("the row %s %s has no request in this test: write its expectations", rt.method, rt.shape)
				}
				if auth := r.authorization(t, caller); auth != "" {
					req.Header.Set("Authorization", auth)
				}
				w := httptest.NewRecorder()
				if err := r.h.ServeHTTP(w, req, nil); err != nil {
					t.Fatal(err)
				}
				what := rt.method + " /" + app + " " + rt.shape
				read := rt.method == http.MethodGet
				var want []int // any of these
				switch {
				case caller == "deployer of "+app && read:
					want = []int{http.StatusOK}
				case caller == "deployer of "+app:
					// The act is taken: its answer is the pipeline's, never the
					// preamble's or Decide's.
					want = []int{http.StatusOK, http.StatusBadRequest, http.StatusConflict, http.StatusUnprocessableEntity, http.StatusInternalServerError}
				case person(caller) && read && views(caller, app):
					want = []int{http.StatusOK}
				case person(caller) && read:
					want = []int{http.StatusForbidden}
				default:
					// A stranger, an unlisted key, another app's deployer, the
					// box's source, and a person's token on anything but a GET.
					want = []int{http.StatusUnauthorized}
				}
				ok := false
				for _, code := range want {
					ok = ok || w.Code == code
				}
				if !ok {
					t.Errorf("%s, %s: %d %s, want one of %v", caller, what, w.Code, w.Body, want)
				}
				if w.Code == http.StatusOK {
					leaks(what, caller, w.Body.String(), func(other string) bool { return other == app })
				}
			}
		}
	}
}

// rowsKeepToTheirApp holds GET /_motel/apps's body, row by row: the
// rows are the apps the caller may view, each holds nothing of the
// other app (its name, canary or socket directory), and its own app's
// newest deploy is named as the deployer named it: the version is
// moteld's own data, which no filter changes, though it holds an
// env_file value (an older moteld replaced it with the value's marker).
func (r *twoAppsRig) rowsKeepToTheirApp(t *testing.T, caller string, body []byte, views []string) {
	t.Helper()
	var list struct {
		Apps []json.RawMessage `json:"apps"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatalf("%s, GET /_motel/apps: %v: %s", caller, err, body)
	}
	if len(list.Apps) != len(views) {
		t.Errorf("%s, GET /_motel/apps: %d rows, want %v: %s", caller, len(list.Apps), views, body)
	}
	for i, raw := range list.Apps {
		row := string(raw)
		if i >= len(views) || !strings.HasPrefix(row, `{"name":"`+views[i]+`",`) {
			t.Errorf("%s, GET /_motel/apps: row %d is %s, want %v in order", caller, i, row, views)
			continue
		}
		app := views[i]
		for _, other := range twoApps {
			if other == app {
				continue
			}
			for _, s := range []string{other, r.canary[other], r.sockets[other]} {
				if strings.Contains(row, s) {
					t.Errorf("%s, GET /_motel/apps: %s's row holds %q: %s", caller, app, s, row)
				}
			}
		}
		if !strings.Contains(row, `"version":"z-`+r.canary[app]+`"`) || strings.Contains(row, "redacted") || strings.Contains(row, r.sockets[app]) {
			t.Errorf("%s, GET /_motel/apps: %s's row does not name its newest deploy as it was named: %s", caller, app, row)
		}
	}
}
