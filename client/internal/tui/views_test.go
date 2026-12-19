package tui

import (
	"encoding/json"
	"maps"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/gdamore/tcell/v2"

	"github.com/smallhoursorg/motel/client/internal/tui/demo"
	"github.com/smallhoursorg/motel/client/internal/tui/door"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// TestListFailureShown: once a list is held, a later read of it that
// fails is said above the strip, with the age of the list held.
func TestListFailureShown(t *testing.T) {
	h := start(t, 100, 30, nil)
	h.fake.Set("apps", &model.Failure{Kind: model.FailNoAnswer, Message: "deploy.example.com closed the connection"})
	h.now = h.now.Add(61 * time.Second)
	h.pump()
	scr := h.screen()
	if !strings.Contains(scr, "list as of 14:12:40 UTC, 1m ago · the last read failed: deploy.example.com closed the connection") {
		t.Errorf("a failed read of a held list is not said:\n%s", scr)
	}
}

// TestFirstDeployFailed: an app whose first deploy failed has no
// version, and its screen shows the failed deploy and its error.
func TestFirstDeployFailed(t *testing.T) {
	failed := `{"version": "e9a0b3f2c118", "status": "failed", "deployed_by": "github:example/wiki@refs/heads/main", "started_at": "@-782s", "finished_at": "@-12m", "phase": "starting"}`
	h := start(t, 100, 30, func(f *demo.Fake) {
		f.Body("status/wiki.json", `{"app": "wiki", "phase": "idle", "running": false, "available_versions": [], "deploys": [`+failed+`],
			"last_deploy": {"version": "e9a0b3f2c118", "status": "failed", "deployed_by": "github:example/wiki@refs/heads/main", "started_at": "@-782s", "finished_at": "@-12m", "phase": "starting", "error": "the app exited before it listened"}}`)
	})
	h.press(":", "status wiki", tcell.KeyEnter)
	scr := h.screen()
	for _, want := range []string{"wiki has no version yet: no deploy of it serves.", "error       the app exited before it listened", "▲ e9a0b3f2c118 failed"} {
		if !strings.Contains(scr, want) {
			t.Errorf("no %q on the screen:\n%s", want, scr)
		}
	}
}

// TestDeployCursorKeepsItsDeploy: when a new deploy lands above the
// one the cursor is on, the cursor stays on its deploy, and enter opens
// that one.
func TestDeployCursorKeepsItsDeploy(t *testing.T) {
	h := start(t, 100, 30, nil)
	h.press(":", "status blog", tcell.KeyEnter, tcell.KeyDown)
	selected := func() string {
		var v string
		h.on(func() {
			if r, _ := h.u.deploys.GetSelection(); r >= 1 && r-1 < len(h.u.deployRows) {
				v = h.u.deployRows[r-1].Version
			}
		})
		return v
	}
	meant := selected()
	if meant == "" {
		t.Fatal("no deploy selected")
	}
	raw, err := os.ReadFile("demo/fixtures/status/blog.json")
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	ds := m["deploys"].([]any)
	newer := maps.Clone(ds[0].(map[string]any))
	newer["version"] = "ffff00001111"
	m["deploys"] = append([]any{newer}, ds...)
	body, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	h.fake.Body("status/blog.json", string(body))
	h.now = h.now.Add(6 * time.Second)
	h.pump()
	if got := selected(); got != meant {
		t.Errorf("the cursor moved from %s to %s", meant, got)
	}
	h.press(tcell.KeyEnter)
	var top model.View
	h.on(func() { top = h.u.top() })
	if top != record("blog", meant) {
		t.Errorf("enter opens %+v, want the record of %s", top, meant)
	}
}

// TestLongNames: two 63-character names that share their start are cut
// in the middle, so NAME leaves STATE, and stale, on a 60- and an
// 80-column screen, and the strip begins the reason of the one stopped,
// cut before its "+1 more" at 60; the whole name is what is filtered
// and opened.
func TestLongNames(t *testing.T) {
	staging := strings.Repeat("a", 55) + "-staging"
	production := strings.Repeat("a", 52) + "-production"
	st, err := os.ReadFile("demo/fixtures/status/blog.json")
	if err != nil {
		t.Fatal(err)
	}
	stopped, err := os.ReadFile("demo/fixtures/status/mailer.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, sz := range [][2]int{{60, 16}, {80, 24}} {
		name := "apps-long-names-" + strconv.Itoa(sz[0]) + "x" + strconv.Itoa(sz[1])
		t.Run(name, func(t *testing.T) {
			h := start(t, sz[0], sz[1], func(f *demo.Fake) {
				f.Body("apps.json", `{"apps": [{"name": "`+staging+`"}, {"name": "`+production+`"}, {"name": "blog"}, {"name": "mailer"}]}`)
				f.Body("status/"+staging+".json", string(stopped))
				f.Body("status/"+production+".json", string(st))
			})
			// production's reads stop answering until its row is stale.
			h.fake.Set(production, &model.Failure{Kind: model.FailNoAnswer, Message: "no answer"})
			stale := func() bool {
				for _, r := range h.s.AppsView(h.now, "", 0, 0, nil).Rows {
					if r.Name == production {
						return r.Stale
					}
				}
				return false
			}
			for i := 0; !stale() && i < 60; i++ {
				h.now = h.now.Add(5 * time.Second)
				h.pump()
			}
			if !stale() {
				t.Fatal("production is not stale")
			}
			h.sync()
			golden(t, name, h.screen())
			if s := h.screen(); !strings.Contains(s, "\n✖ aaaaaaaaaaaa…staging stopped: 9f02bb1c4e") || !strings.Contains(s, " · +1 more (/!ok)\n") {
				t.Errorf("the strip has no reason for the long name:\n%s", s)
			}
			h.press("/", "-staging", tcell.KeyEnter, tcell.KeyEnter)
			var top model.View
			h.on(func() { top = h.u.top() })
			if top != app(staging) {
				t.Errorf("enter opens %+v, want %s", top, staging)
			}
		})
	}
}

// TestLongNamesAlike: two names the cut would show alike are shown so
// that they differ, on a 60- and an 80-column screen, each row with its
// STATE.
func TestLongNamesAlike(t *testing.T) {
	staging, production := "acme-website-staging-frontend", "acme-website-production-frontend"
	stopped, err := os.ReadFile("demo/fixtures/status/mailer.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []int{60, 80} {
		h := start(t, w, 24, func(f *demo.Fake) {
			f.Body("apps.json", `{"apps": [{"name": "`+staging+`"}, {"name": "`+production+`"}, {"name": "blog"}]}`)
			f.Body("status/"+staging+".json", string(stopped))
			f.Body("status/"+production+".json", string(stopped))
		})
		h.sync()
		scr := h.screen()
		got := rowsShown(scr)
		if len(got) != 3 || got[0] == got[1] {
			t.Errorf("%d columns: the rows show %q:\n%s", w, got, scr)
		}
		for _, l := range strings.Split(scr, "\n") {
			if strings.HasPrefix(l, "✖ acme") && !strings.Contains(l, " stopped") {
				t.Errorf("%d columns: a row without its STATE: %q", w, l)
			}
		}
	}
}

// TestStripNameWhole: the strip on one line keeps its row's name whole,
// and ten cells of its reason, before " · +1 more", and keeps the count
// wherever they fit before it. It walks pairs of names told apart only
// by their tail, from 20 cells to NAME's room at 60, in each state that
// puts words before the reason (none, and a stale row's age): a line
// cut into the name would read as either app, and one cut to its name
// and "…" says nothing.
func TestStripNameWhole(t *testing.T) {
	stopped, err := os.ReadFile("demo/fixtures/status/mailer.json")
	if err != nil {
		t.Fatal(err)
	}
	lead := regexp.MustCompile(`^\S+ old, stale: `)
	for _, stale := range []bool{false, true} {
		for tail := 0; tail <= 24; tail++ {
			a := strings.Repeat("a", 62-tail) + "x" + strings.Repeat("b", tail)
			b := strings.Repeat("a", 62-tail) + "y" + strings.Repeat("b", tail)
			h := start(t, 60, 24, func(f *demo.Fake) {
				f.Body("apps.json", `{"apps": [{"name": "`+a+`"}, {"name": "`+b+`"}, {"name": "blog"}]}`)
				f.Body("status/"+a+".json", string(stopped))
				f.Body("status/"+b+".json", string(stopped))
			})
			if stale {
				for _, n := range []string{a, b} {
					h.fake.Set(n, &model.Failure{Kind: model.FailNoAnswer, Message: "no answer"})
				}
				for i := 0; i < 60 && !strings.Contains(h.screen(), "· stale"); i++ {
					h.now = h.now.Add(5 * time.Second)
					h.pump()
					h.sync()
				}
			}
			h.sync()
			scr := h.screen()
			got := rowsShown(scr)
			if len(got) != 3 {
				t.Fatalf("tail %d: the rows show %q:\n%s", tail, got, scr)
			}
			if got[0] == got[1] {
				// Past NAME's room at 60 the two read alike in the table too.
				continue
			}
			lines := strings.Split(scr, "\n")
			i := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, "────") })
			if i < 1 {
				t.Fatalf("tail %d: no strip line:\n%s", tail, scr)
			}
			strip := lines[i-1]
			name := got[0]
			if !strings.HasPrefix(strip, "✖ "+name+" ") {
				name = got[1]
			}
			rest := strings.TrimPrefix(strip, "✖ "+name+" ")
			before := lead.FindString(rest)
			if stale && before == "" && strings.HasPrefix(strip, "✖ "+name+" ") && utf8.RuneCountInString(strip) == 60 {
				// The name leaves no room for the whole age; STATE says stale.
				continue
			}
			if stale != (before != "") {
				t.Fatalf("tail %d, stale %v: the strip is %q", tail, stale, strip)
			}
			head := 2 + utf8.RuneCountInString(name) + 1 + utf8.RuneCountInString(before)
			reason, more := strings.CutSuffix(strings.TrimPrefix(rest, before), " · +1 more (/!ok)")
			if !strings.HasPrefix(strip, "✖ "+name+" ") || utf8.RuneCountInString(reason) < min(10, 60-head) {
				t.Errorf("tail %d, stale %v: the strip cuts its name or its reason: %q\n%s", tail, stale, strip, scr)
			}
			if fits := head+10+utf8.RuneCountInString(" · +1 more (/!ok)") <= 60; more != fits {
				t.Errorf("tail %d, stale %v: the strip's count is drawn %v where name and reason fit %v: %q", tail, stale, more, fits, strip)
			}
		}
	}
}

// TestMovingOverFailedSaysIt: a row deploying over a failed newest
// record (⟳) says the failure on the apps screen at every width from 60
// to 120, beside names told apart only at 40 cells, where LAST DEPLOY
// gives way: the strip says it before the deploy.
func TestMovingOverFailedSaysIt(t *testing.T) {
	b, err := os.ReadFile("demo/fixtures/status/shop.json")
	if err != nil {
		t.Fatal(err)
	}
	inFlight := `"phase": "soaking",
 "deploying": {"version": "e9a0b3f2c118", "deployed_by": "local:bob-laptop", "started_at": "@-20s"},`
	shop := strings.Replace(string(b), `"phase": "idle",`, inFlight, 1)
	one, two := "inventory-sync-worker-eu-west-1-production-blue", "inventory-sync-worker-eu-west-2-production-blue"
	blog, _ := os.ReadFile("demo/fixtures/status/blog.json")
	for w := 60; w <= 120; w++ {
		h := start(t, w, 24, func(f *demo.Fake) {
			f.Body("apps.json", `{"apps": [{"name": "`+one+`"}, {"name": "`+two+`"}, {"name": "blog"}, {"name": "shop"}]}`)
			f.Body("status/shop.json", shop)
			f.Body("status/"+one+".json", string(blog))
			f.Body("status/"+two+".json", string(blog))
		})
		h.sync()
		scr := h.screen()
		if !strings.Contains(scr, "\n⟳ shop         last deploy failed; deploying e9a0b3f2c118") {
			t.Errorf("%d columns: the screen does not say shop's failed deploy:\n%s", w, scr)
		}
	}
}

// TestDeploysDrawnAsLaid: an app's deploys are drawn as DeployTable
// lays them, a column dropped leaving no gap, at widths where a long
// version drops some columns and keeps others.
func TestDeploysDrawnAsLaid(t *testing.T) {
	b, err := os.ReadFile("demo/fixtures/status/shop.json")
	if err != nil {
		t.Fatal(err)
	}
	long := "release-2026-12-19-99999999999999999999-build-4c2d9e7b1a05"
	body := strings.Replace(string(b), `"version": "7c1e55d0a913",
   "status": "succeeded"`, `"version": "`+long+`",
   "status": "succeeded"`, 1)
	if body == string(b) {
		t.Fatal("the shop fixture moved")
	}
	pad := func(s string, n int) string { return s + strings.Repeat(" ", max(0, n-utf8.RuneCountInString(s))) }
	for _, w := range []int{60, 75, 76, 100} {
		h := start(t, w, 30, func(f *demo.Fake) { f.Body("status/shop.json", body) })
		h.open(app("shop"))
		h.sync()
		var want []string
		h.on(func() {
			ov := h.u.S.Overview("shop", h.now)
			wide, cells := model.DeployTable(ov.Deploys, h.u.w, door.Width)
			var hd []string
			for c, head := range model.DeployCols {
				if wide[c] > 0 {
					hd = append(hd, pad(head, wide[c]))
				}
			}
			want = append(want, strings.TrimRight("  "+strings.Join(hd, " "), " "))
			for i, r := range cells {
				var cs []string
				for c, cell := range r {
					if wide[c] > 0 {
						cs = append(cs, pad(cell.String(), wide[c]))
					}
				}
				want = append(want, strings.TrimRight(pad(ov.Deploys[i].Mark.Glyph(), 1)+" "+strings.Join(cs, " "), " "))
			}
		})
		lines := strings.Split(h.screen(), "\n")
		i := slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, "VERSION") && strings.Contains(l, "RESULT") })
		if i < 0 || i+len(want) > len(lines) {
			t.Fatalf("%d columns: no deploys table:\n%s", w, h.screen())
		}
		for k, l := range want {
			if lines[i+k] != l {
				t.Errorf("%d columns, row %d:\n got %q\nwant %q", w, k, lines[i+k], l)
			}
		}
	}
}

// TestTitleHeldWhoAmIFailedFits: the mark of an answer of whoami held
// whose newest read failed is drawn whole beside the box's name and the
// freshness word, at 60 and at 80 columns, as the simulation screen
// shows them; it names whoami, so the failure is not read as the
// release's beside it (the trial: "5m old, failed: v0.8.0-tui1 · …").
// With alerts firing, their mark goes first: at 80 columns the whoami
// mark is still whole after it; at 60 it is cut, as the host is (the
// mark's place, the owner's decision of 2026-11-20).
func TestTitleHeldWhoAmIFailedFits(t *testing.T) {
	quiet := func(f *demo.Fake) { f.Body("box-alerts.json", `{"monitor":"on","alerts":[],"silences":[]}`) }
	for _, c := range []struct {
		w    int
		set  func(*demo.Fake)
		mark string
	}{{60, quiet, ""}, {80, quiet, ""}, {80, nil, "✖ 2 firing · "}} {
		w := c.w
		h := start(t, w, 25, c.set)
		h.fake.Set("whoami", &model.Failure{Kind: model.FailUnusable, Message: "not moteld's answer"})
		h.now = h.now.Add(21 * time.Minute)
		h.s.Engine.Touch(h.now)
		h.s.Engine.Again(h.now, model.Job{Kind: model.KWhoAmI})
		h.pump()
		h.sync()
		top := strings.SplitN(h.screen(), "\n", 2)[0]
		if !strings.HasPrefix(top, c.mark+"motel · deploy.example.com │ whoami failed") || !strings.HasSuffix(top, " live · 0s ago") {
			t.Errorf("at %d columns the title bar is %q", w, top)
		}
		// Whose age it is, after whose failure, where there is room.
		if w == 80 && c.mark == "" && !strings.HasPrefix(top, "motel · deploy.example.com │ whoami failed; 21m old: v0.7.0 · ") {
			t.Errorf("at %d columns the title bar is %q", w, top)
		}
	}
}
