package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/smallhoursorg/motel/client/internal/client"
	"github.com/smallhoursorg/motel/client/internal/tui"
	"github.com/smallhoursorg/motel/client/internal/tui/demo"
	tuihostile "github.com/smallhoursorg/motel/client/internal/tui/hostile"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// hostileNow is the clock of the hostile run through the real client.
var hostileNow = time.Date(2026, 11, 15, 10, 0, 0, 0, time.UTC)

// fixture is a body of the TUI's fixtures with its times made real, as
// demo.Fake makes them: "@-70m" is seventy minutes before hostileNow.
func fixture(t *testing.T, path string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "tui", "demo", "fixtures", path))
	if err != nil {
		t.Fatal(err)
	}
	units := map[string]time.Duration{"s": time.Second, "m": time.Minute, "h": time.Hour, "d": 24 * time.Hour}
	b = regexp.MustCompile(`"@(-?[0-9]+)([smhd])"`).ReplaceAllFunc(b, func(m []byte) []byte {
		p := regexp.MustCompile(`"@(-?[0-9]+)([smhd])"`).FindSubmatch(m)
		n, _ := strconv.Atoi(string(p[1]))
		return []byte(`"` + hostileNow.Add(time.Duration(n)*units[string(p[2])]).Format(time.RFC3339) + `"`)
	})
	var v map[string]any
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// attacks is every attack of the hostile fixture, each named, in one
// string: what a box puts in each free-text field below. The URL tag
// comes first, so its words are on screen before any cap cuts the rest.
func attacks() string {
	var names []string
	for n := range tuihostile.Payloads {
		if n != "urltag" {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	names = append([]string{"urltag"}, names...)
	var b strings.Builder
	for _, n := range names {
		b.WriteString(n + " <" + tuihostile.Payloads[n] + "> ")
	}
	return b.String()
}

// hostileRun is a box answering from bodies, the TUI's client and
// session over it as tui.go builds them, and the reads made.
type hostileRun struct {
	t   *testing.T
	now time.Time
	s   *model.Session
	c   model.Client
}

func newHostileRun(t *testing.T, bodies map[string]any) *hostileRun {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		v, ok := bodies[r.URL.RequestURI()]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"not found"}` + "\n"))
			return
		}
		_, _ = w.Write(encode(v))
	}))
	t.Cleanup(srv.Close)
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "me.pub"), []byte(meLine+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := &hostileRun{t: t, now: hostileNow}
	wall := func() time.Time { return h.now }
	env := map[string]string{"MOTEL_KEY": "~/me.pub", "MOTEL_URL": srv.URL + "/blog"}
	r := &runner{env: Env{Getenv: func(k string) string { return env[k] }, Stderr: &bytes.Buffer{}, Dir: t.TempDir(), Home: home,
		Now: wall, Sleep: func(context.Context, time.Duration) error { return nil },
		Transport: srv.Client().Transport, Run: noPrograms{}, Signer: &fixedSigner{}, Version: "test"}}
	cl, err := r.client(context.Background(), &target{}, nil, "", "the screen")
	if err != nil {
		t.Fatal(err)
	}
	h.s = &model.Session{Now: wall, Engine: model.NewEngine(wall()), Version: "test"}
	sig := forTUI(cl, wall, make(chan struct{}, 1), h.s)
	boxSession(h.s, cl, cl.Cred.(*client.PersonToken))
	h.s.TokenExpires = sig.Expires
	h.c = live{cl}
	// Every read: whoami, the list, the statuses, then blog open, its
	// record v7 and the box.
	h.read()
	h.s.Engine.Focus("blog", h.now)
	h.s.Engine.Once(model.Job{Kind: model.KDeploy, App: "blog", Version: "v7"}, h.now)
	h.s.Engine.BoxOpen(true, h.now)
	h.s.Engine.BackupsOpen(true, h.now)
	h.s.Engine.BoxAlertsOpen(true, h.now)
	h.read()
	return h
}

// read makes every read the engine gives within a few seconds.
func (h *hostileRun) read() {
	for range 50 {
		h.s.Engine.Touch(h.now)
		j, ok, wait := h.s.Engine.Take(h.now)
		if !ok {
			if wait <= 0 || wait > 2*time.Second {
				return
			}
			h.now = h.now.Add(wait)
			continue
		}
		apply, err := h.s.Fetch(context.Background(), h.c, j)
		apply()
		h.s.Engine.Done(j, h.now, err)
		h.now = h.now.Add(10 * time.Millisecond)
	}
}

// draw shows v, then presses keys, on tcell's real terminfo screen, and
// returns every byte tcell wrote.
func (h *hostileRun) draw(v model.View, keys string) []byte {
	h.t.Helper()
	tty := tuihostile.NewTTY()
	scr, err := tuihostile.Screen(tty)
	if err != nil {
		h.t.Fatal(err)
	}
	u := tui.New(h.s, false, v)
	u.App.SetScreen(scr)
	done := make(chan struct{})
	go func() { defer close(done); _ = u.App.Run() }()
	on := func(f func()) {
		var wg sync.WaitGroup
		wg.Add(1)
		u.App.QueueUpdateDraw(func() { f(); wg.Done() })
		wg.Wait()
		wg.Add(1)
		u.App.QueueUpdate(wg.Done) // after the frame drawn above
		wg.Wait()
	}
	on(func() {})
	for _, k := range keys {
		on(func() { u.App.GetInputCapture()(tcell.NewEventKey(tcell.KeyRune, k, tcell.ModNone)) })
	}
	u.App.QueueUpdate(u.App.Stop) // from inside the loop, as the TUI stops
	<-done
	return tty.Bytes()
}

// hostileBodies are a box's answers: the hostile fixture as it is, and
// every free-text field of each answer the client takes carrying every
// attack.
func hostileBodies(t *testing.T) (asIs, every map[string]any) {
	who := map[string]any{"name": "alice@example.com", "key": meFingerprint(),
		"roles": []any{map[string]any{"role": "viewer", "scope": "box"}, map[string]any{"role": "viewer", "scope": "app:blog"}},
		"box":   "127.0.0.1", "version": "v0.7.0", "protocol": 1, "token_expires_at": hostileNow.Add(9 * time.Minute).Format(time.RFC3339)}
	apps := map[string]any{"apps": []any{map[string]any{"name": "blog"}}}
	box := fixture(t, "box.json")
	box["box_webhook"] = "127.0.0.1"
	status := fixture(t, "status/hostile.json")
	status["app"] = "blog"
	record := fixture(t, "deploys/hostile/v7.json")

	// The fixture as it is: the client does not take its status (a
	// watchdog state outside the grammar), and does take its record.
	backups := fixture(t, "backups.json")
	alerts := fixture(t, "box-alerts.json")
	asIs = map[string]any{"/_motel/whoami": who, "/_motel/apps": apps, "/blog": status, "/blog?deploy=v7": record, "/": box, "/_motel/backups": backups, "/_motel/alerts": alerts}

	// Taken: the status held to its grammars, and every free-text field
	// of each answer the client takes carrying every attack.
	a := attacks()
	taken := fixture(t, "status/hostile.json")
	taken["app"] = "blog"
	wd := taken["watchdog"].(map[string]any)
	wd["state"], wd["last_failure"], wd["last_restart_cause"] = "watching", a, a
	taken["metrics"].(map[string]any)["window"] = "1h"
	taken["command"] = []any{"node", a}
	taken["socket"] = a
	taken["deploying"] = map[string]any{"version": "v8", "deployed_by": a, "started_at": hostileNow.Add(-time.Minute).Format(time.RFC3339)}
	for _, d := range taken["deploys"].([]any) {
		d.(map[string]any)["deployed_by"] = a
	}
	free := func(d map[string]any) map[string]any {
		d["deployed_by"], d["error"], d["note"] = a, a, a
		d["redacted_env"] = []any{a}
		det := d["detail"].(map[string]any)
		det["exit"], det["log_tail"], det["log_tail_error"] = a, []any{a, a}, a
		det["probe"].(map[string]any)["location"] = a
		det["probe"].(map[string]any)["body"] = a
		return d
	}
	free(taken["last_deploy"].(map[string]any))
	takenBox := fixture(t, "box.json")
	takenBox["box_webhook"], takenBox["recipient"] = "127.0.0.1", a
	takenBackups := fixture(t, "backups.json")
	for _, l := range takenBackups["lines"].([]any) {
		l.(map[string]any)["text"] = a
	}
	takenBackups["could_not_tell"] = a
	takenAlerts := fixture(t, "box-alerts.json")
	for _, al := range takenAlerts["alerts"].([]any) {
		for _, k := range []string{"name", "summary", "app", "instance"} {
			al.(map[string]any)[k] = a
		}
	}
	for _, sl := range takenAlerts["silences"].([]any) {
		for _, k := range []string{"id", "created_by", "comment"} {
			sl.(map[string]any)[k] = a
		}
		for _, m := range sl.(map[string]any)["matchers"].([]any) {
			m.(map[string]any)["name"], m.(map[string]any)["value"] = a, a
		}
	}
	sum := map[string]any{"phase": a, "running": true, "current_version": a, "watchdog": a, "deploying": a,
		"newest_deploy": map[string]any{"version": a, "status": a, "phase": a, "deployed_by": a, "sha256": a, "started_at": a, "finished_at": a}}
	takenApps := map[string]any{"apps": []any{map[string]any{"name": "blog", "summary": sum}, map[string]any{"name": "docs", "error": a, "summary": sum}}}
	every = map[string]any{"/_motel/whoami": who, "/_motel/apps": takenApps, "/blog": taken, "/blog?deploy=v7": free(fixture(t, "deploys/hostile/v7.json")), "/": takenBox, "/_motel/backups": takenBackups, "/_motel/alerts": takenAlerts}

	return asIs, every
}

// TestHostileThroughTheClient: the hostile fixture's bodies, and bodies
// the client does take with every attack in each free-text field, sent
// by a box through the real client into the TUI, drawn on a real
// terminfo screen: none of the attacks is in what tcell writes, and the
// text that carried them is on screen, made inert, or the client's
// sentence saying it took no such answer. No summary of the apps list is
// held.
func TestHostileThroughTheClient(t *testing.T) {
	asIs, every := hostileBodies(t)
	views := []struct {
		name string
		v    model.View
		keys string
	}{
		{"the apps", model.View{Screen: model.ScreenApps}, ""},
		{"the apps' answer", model.View{Screen: model.ScreenApps}, "y"},
		{"blog", model.View{Screen: model.ScreenApp, App: "blog"}, ""},
		{"blog's answer", model.View{Screen: model.ScreenApp, App: "blog"}, "y"},
		{"the record", model.View{Screen: model.ScreenRecord, App: "blog", Version: "v7"}, ""},
		{"the record's answer", model.View{Screen: model.ScreenRecord, App: "blog", Version: "v7"}, "y"},
		{"the box", model.View{Screen: model.ScreenBox}, ""},
		{"the box's answer", model.View{Screen: model.ScreenBox}, "y"},
		{"the backups", model.View{Screen: model.ScreenBackups}, ""},
		{"the backups' answer", model.View{Screen: model.ScreenBackups}, "y"},
		{"the alerts", model.View{Screen: model.ScreenAlerts}, ""},
		{"the alerts' answer", model.View{Screen: model.ScreenAlerts}, "y"},
	}
	for _, c := range []struct {
		name   string
		bodies map[string]any
		apps   int
		// need and worst are what the one status taken, blog's, gives the
		// list: a deploy of it on its way.
		need  int
		worst model.Mark
		// shown is what each view's bytes must hold: the inert attack
		// words, or the client's own sentence.
		shown map[string]string
	}{
		{"the fixture as it is", asIs, 1, 0, model.MarkNone, map[string]string{
			"blog": "not moteld's answer", "the record": "evil.example", "the record's answer": "evil.example"}},
		{"every free-text field", every, 2, 1, model.MarkMoving, map[string]string{
			"the apps": "blog", "the apps' answer": "evil.example",
			"blog": "evil.example", "blog's answer": "evil.example",
			"the record": "evil.example", "the record's answer": "evil.example", "the box's answer": "evil.example",
			"the backups": "evil.example", "the backups' answer": "evil.example",
			"the alerts": "evil.example", "the alerts' answer": "evil.example"}},
	} {
		h := newHostileRun(t, c.bodies)
		if h.s.Engine.Stopped() != model.Running || h.s.Me == nil || len(h.s.Names()) != c.apps {
			t.Fatalf("%s: the session did not read: stopped %v, %v", c.name, h.s.Engine.Stopped(), h.s.StopErr)
		}
		if g, err, ok := h.s.Record("blog", "v7"); !ok || g == nil {
			t.Fatalf("%s: the client did not take the record: %v", c.name, err)
		}
		if l, want := h.s.LookAt(h.now), (model.BoxLook{Look: model.LookNoSummary, Apps: c.apps, Need: c.need, Worst: c.worst}); l != want {
			t.Errorf("%s: the list says %+v, want %+v", c.name, l, want)
		}
		for _, e := range h.s.List.V.Apps {
			if e.Summary != nil {
				t.Errorf("%s: %q has its summary, of phase %q", c.name, e.Name, e.Summary.Phase)
			}
		}
		for _, v := range views {
			out := h.draw(v.v, v.keys)
			if found := tuihostile.Scan(out); len(found) > 0 {
				t.Errorf("%s, %s: attacks reached the terminal: %v", c.name, v.name, found)
			}
			if want := c.shown[v.name]; want != "" && !bytes.Contains(out, []byte(want)) {
				t.Errorf("%s, %s: %q is not on screen", c.name, v.name, want)
			}
		}
	}
}

// TestSummariesHeld: an apps list read through the real client keeps
// every app's name, and the summary of each app whose summary holds only
// values its status could: a value outside its grammar, of each field
// and in each attack, with an error beside the summary or without,
// leaves its app with no summary.
func TestSummariesHeld(t *testing.T) {
	well := func(k string, v any) map[string]any {
		m := map[string]any{"phase": "idle", "running": true, "current_version": "v1", "watchdog": "watching",
			"newest_deploy": map[string]any{"version": "v1", "status": "succeeded", "deployed_by": "me"}}
		if at, in, ok := strings.Cut(k, "."); ok {
			m[at].(map[string]any)[in] = v
		} else if v == nil {
			delete(m, k)
		} else if k != "" {
			m[k] = v
		}
		return m
	}
	type entry struct {
		what string
		sum  any
		held bool
	}
	entries := []entry{{"as a box sends it", well("", nil), true}, {"none", nil, false}, {"an empty one", map[string]any{}, false}}
	add := func(held bool, k string, vs ...any) {
		for _, v := range vs {
			entries = append(entries, entry{k + " " + strconv.Quote(fmt.Sprint(v)), well(k, v), held})
		}
	}
	add(true, "phase", "downloading", "extracting", "preparing", "starting", "soaking", "promoting", "draining", "stopping_old")
	add(true, "watchdog", nil, "disabled", "idle", "grace", "backoff", "throttled")
	add(true, "current_version", nil, "7c1e55d0a913")
	add(true, "deploying", "v2")
	add(true, "newest_deploy", nil)
	add(true, "newest_deploy.status", "failed")
	add(true, "newest_deploy.phase", "soaking")
	// Who deployed, the pin and the times are carried as they are, as a
	// status's are. Nothing draws the first two from a summary; of the
	// times, LAST DEPLOY draws an age, or ? for one that does not read.
	add(true, "newest_deploy.deployed_by", attacks())
	for _, k := range []string{"sha256", "started_at", "finished_at"} {
		add(true, "newest_deploy."+k, attacks(), map[string]any{"a": 1})
	}
	add(false, "phase", nil, "", "running", "Idle", "succeeded")
	add(false, "watchdog", "ok", "Throttled", "throttled ")
	add(false, "newest_deploy.status", "", "ok", "Failed", "running")
	add(false, "newest_deploy.version", "", "a b")
	bad := []any{"v 1", strings.Repeat("v", 65)}
	for _, p := range tuihostile.Payloads {
		bad = append(bad, p)
	}
	for _, k := range []string{"phase", "current_version", "watchdog", "deploying", "newest_deploy.version", "newest_deploy.status", "newest_deploy.phase"} {
		add(false, k, bad...)
	}
	var list []any
	for _, e := range entries {
		entries = append(entries, entry{e.what + ", beside an error", e.sum, e.held})
	}
	for i, e := range entries {
		app := map[string]any{"name": "app-" + strconv.Itoa(i), "summary": e.sum}
		if i >= len(entries)/2 {
			app["error"] = "forbidden"
		}
		list = append(list, app)
	}
	asIs, _ := hostileBodies(t)
	asIs["/_motel/apps"] = map[string]any{"apps": list}
	h := newHostileRun(t, asIs)
	got := h.s.List
	if got == nil || len(got.V.Apps) != len(entries) {
		t.Fatalf("the list was not taken: %q", fmt.Sprint(h.s.ListErr))
	}
	for i, e := range entries {
		if a := got.V.Apps[i]; a.Name != "app-"+strconv.Itoa(i) || (a.Summary != nil) != e.held {
			t.Errorf("%s: %q, a summary held: %v, want %v", e.what, a.Name, a.Summary != nil, e.held)
		}
	}
}

// TestHostileBesideAnotherBox (spec test 27): a box whose every
// free-text field carries every attack, read through the real client,
// second in a run of two whose first is a sample box. The list the run
// opens on, drawn on a real terminfo screen with the hostile box's row
// answered, holds none of the attacks. Then, with the first box selected,
// its tabs, its box screen and that screen's answer hold none of them
// and none of the hostile box's words; the hostile box is on the row, by
// its host.
func TestHostileBesideAnotherBox(t *testing.T) {
	// The keys go once every box has answered, on the list: what is
	// written after that is of the first box's screens.
	_, every := hostileBodies(t)
	h := newHostileRun(t, every)
	if h.s.Engine.Stopped() != model.Running || len(h.s.Names()) != 2 {
		t.Fatalf("the hostile box did not read: stopped %v, %v", h.s.Engine.Stopped(), h.s.StopErr)
	}
	wall := func() time.Time { return hostileNow }
	dev := demo.Boxes(wall, 1)[0]
	front := &model.Session{Version: "test", Now: wall, Host: dev.Host, Demo: true, Key: demo.Key, Engine: model.NewEngine(wall()),
		TokenExpires: func() time.Time { return wall().Add(9 * time.Minute) }}
	tty := tuihostile.NewTTY()
	real, err := tuihostile.Screen(tty)
	if err != nil {
		t.Fatal(err)
	}
	scr := &toldScreen{Screen: real, shown: make(chan string, 1)}
	o := tui.Options{Session: front, Client: dev.Fake, Clock: tui.RealClock{}, Screen: scr,
		More: []tui.Box{{Session: h.s, Client: h.c}}}
	done := make(chan error, 1)
	go func() { _, err := tui.Run(context.Background(), o, model.View{Screen: model.ScreenApps}); done <- err }()
	for guard, listed := time.After(10*time.Second), false; !listed; {
		select {
		case text := <-scr.shown:
			listed = strings.Contains(text, "2 boxes ·") && !strings.Contains(text, " asking ·") && strings.Contains(text, " 127.0.0.1")
		case <-guard:
			t.Fatal("no frame of the list with both boxes answered in 10 s")
		}
	}
	list := len(tty.Bytes())
	_ = scr.PostEvent(tcell.NewEventKey(tcell.KeyRight, 0, tcell.ModNone))
	for _, k := range "234561y" {
		_ = scr.PostEvent(tcell.NewEventKey(tcell.KeyRune, k, tcell.ModNone))
	}
	_ = scr.PostEvent(tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone))
	_ = scr.PostEvent(tcell.NewEventKey(tcell.KeyRune, 'q', tcell.ModNone))
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("q did not end the screen in 10 s")
	}
	out := tty.Bytes()
	if found := tuihostile.Scan(out); len(found) > 0 {
		t.Errorf("attacks reached the terminal: %v", found)
	}
	for _, w := range []string{"evil.example", "urltag", "alice@example.com"} {
		if bytes.Contains(out[list:], []byte(w)) {
			t.Errorf("the hostile box's %q is on the first box's screens", w)
		}
	}
	for _, w := range []string{dev.Host, "127.0.0.1", "dana@example.org"} {
		if !bytes.Contains(out, []byte(w)) {
			t.Errorf("%q is not on screen", w)
		}
	}
}

// toldScreen gives the text of the newest frame shown.
type toldScreen struct {
	tcell.Screen
	shown chan string
}

func (s *toldScreen) Show() {
	s.Screen.Show()
	w, h := s.Size()
	var b strings.Builder
	for y := range h {
		for x := range w {
			r, _, _, _ := s.GetContent(x, y)
			b.WriteRune(r)
		}
		b.WriteByte('\n')
	}
	select {
	case <-s.shown:
	default:
	}
	s.shown <- b.String()
}
