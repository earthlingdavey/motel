package tui

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/smallhoursorg/motel/client/internal/tui/demo"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// fourWell is an apps list of four apps that run, each newest deploy
// succeeded.
func fourWell(f *demo.Fake) {
	f.Body("apps.json", `{"apps": [{"name": "blog"}, {"name": "docs"}, {"name": "images"}, {"name": "search"}]}`)
}

// failNext makes the next read of each app get no answer, read at once.
func failNext(h *harness, apps ...string) {
	h.t.Helper()
	for _, a := range apps {
		h.fake.Set(a, &model.Failure{Kind: model.FailNoAnswer, Message: "no answer from " + demo.Host})
		h.on(func() { h.s.Engine.Again(h.now, model.Job{Kind: model.KStatus, App: a}) })
	}
	h.pump()
}

// TestRowsSayFailed (V18): a row whose status read got no answer after
// an answer says failed in STATE, and its strip reason leads with the
// answer's age and failed (at 100x30, where the strip shows mailer's);
// the summary counts it.
func TestRowsSayFailed(t *testing.T) {
	t.Parallel()
	for _, sz := range [][2]int{{60, 16}, {100, 30}} {
		h := start(t, sz[0], sz[1], nil)
		failNext(h, "blog", "mailer")
		name := "apps-failed-" + strconv.Itoa(sz[0]) + "x" + strconv.Itoa(sz[1])
		golden(t, name, h.screen())
		screen := h.screen()
		wants := []string{"running · failed", "stopped · failed", " · 2 failed"}
		if sz[0] == 100 {
			wants = append(wants, "✖ mailer       0s old, failed: stopped: 9f02bb1c4e7a is not running")
		}
		for _, want := range wants {
			if !strings.Contains(screen, want) {
				t.Errorf("%s: no %q:\n%s", name, want, screen)
			}
		}
	}
}

// TestFailedInColour: a row's failed is drawn in the warning's colour,
// the app's word before it in its mark's; with colour off, neither is
// coloured. (docs, not the first row, which is drawn in the selection's
// style.)
func TestFailedInColour(t *testing.T) {
	t.Parallel()
	for _, colour := range []bool{true, false} {
		h := start(t, 80, 24, fourWell)
		h.on(func() { h.u.Colour = colour })
		failNext(h, "docs")
		word, token, found := tcell.ColorDefault, tcell.ColorDefault, false
		for y, r := range screenRows(h) {
			x := strings.Index(r.text, "running · failed")
			if x < 0 {
				continue
			}
			x, found = len([]rune(r.text[:x])), true
			h.on(func() {
				_, st, _ := h.scr.Get(x, y)
				word, _, _ = st.Decompose()
				_, st, _ = h.scr.Get(x+len([]rune("running · ")), y)
				token, _, _ = st.Decompose()
			})
			break
		}
		switch {
		case !found:
			t.Fatalf("no row says running · failed:\n%s", h.screen())
		case colour && (token != tcell.ColorYellow || word == tcell.ColorYellow):
			t.Errorf("in colour: running in %v, failed in %v; want failed alone in yellow", word, token)
		case !colour && (token != tcell.ColorDefault || word != tcell.ColorDefault):
			t.Errorf("colour off: running in %v, failed in %v; want neither coloured", word, token)
		}
	}
}

// TestAllWellFailed (V26): with no row to look at and one whose last
// read failed, the strip says so in place of every app running, and
// the summary counts it; at 60 the line fits whole.
func TestAllWellFailed(t *testing.T) {
	t.Parallel()
	for _, sz := range [][2]int{{60, 16}, {100, 30}} {
		h := start(t, sz[0], sz[1], fourWell)
		failNext(h, "blog")
		name := "apps-all-well-failed-" + strconv.Itoa(sz[0]) + "x" + strconv.Itoa(sz[1])
		golden(t, name, h.screen())
		f := frameRows(h)
		if got := f.page[0].text; got != "the last read failed for 1 of 4 apps" {
			t.Errorf("%s: the strip says %q", name, got)
		}
		if got := f.crumb.text; !strings.HasSuffix(got, " 4 apps · 1 failed · by attention") {
			t.Errorf("%s: the crumb says %q", name, got)
		}
	}
}

// TestAllWellLaidOnRows: the all-well line's clauses that do not fit
// one row together are laid one a row.
func TestAllWellLaidOnRows(t *testing.T) {
	t.Parallel()
	h := start(t, 60, 16, func(f *demo.Fake) {
		f.Body("apps.json", `{"apps": [{"name": "blog"}, {"name": "docs"}, {"name": "images"}, {"name": "wiki"}]}`)
	})
	failNext(h, "blog")
	golden(t, "apps-all-well-laid-60x16", h.screen())
	f := frameRows(h)
	var got []string
	for _, r := range f.page[:2] {
		got = append(got, r.text)
	}
	if want := "1 of 4 apps is not deployed or not yours to view;|the last read failed for 1 of 4 apps"; strings.Join(got, "|") != want {
		t.Errorf("the strip's rows are %q", got)
	}
}

// TestAskingRowsCounted (V19): while rows are still asking, the summary
// counts them and says none needs a look only once every row has a
// fresh answer.
func TestAskingRowsCounted(t *testing.T) {
	t.Parallel()
	h := start(t, 80, 24, func(f *demo.Fake) {
		fourWell(f)
		// A read cancelled stores nothing: the row is still asking.
		f.Set("blog", context.Canceled)
		f.Set("docs", context.Canceled)
	})
	h.open(model.View{Screen: model.ScreenApps})
	golden(t, "apps-asking-80x24", h.screen())
	f := frameRows(h)
	if got := f.crumb.text; !strings.HasSuffix(got, " 4 apps · 2 asking · by attention") {
		t.Errorf("the crumb says %q", got)
	}
	if got := f.page[0].text; got != "asking the box for 2 of 4 apps…" {
		t.Errorf("the strip says %q", got)
	}
}

// TestNewestFailedByTheList: d on a row whose failed deploy only the list
// knows, in a pause, opens that deploy's record, read from the box, over
// the app's screen. The key has the status read, so esc shows an app whose
// deploys have it; and where the box refuses the status and the record,
// each says so.
func TestNewestFailedByTheList(t *testing.T) {
	t.Parallel()
	const well = `{"app":"blog","phase":"idle","running":true,"current_version":"v1","deploys":[{"version":"v1","status":"succeeded"}]}`
	const bad = `{"app":"blog","phase":"idle","running":true,"current_version":"v1","deploys":[{"version":"v6","status":"failed","phase":"soaking"},{"version":"v1","status":"succeeded"}]}`
	list := func(newest string) string {
		return `{"apps":[{"name":"blog","summary":{"phase":"idle","running":true,"current_version":"v1","newest_deploy":` + newest + `}}]}`
	}
	for _, refused := range []bool{false, true} {
		h := start(t, 80, 24, func(f *demo.Fake) {
			f.Body("whoami.json", `{"name":"lee@example.net","key":"`+demo.Key.Fingerprint+`","roles":[{"role":"viewer","scope":"app:blog"}],"box":"deploy.example.com","version":"v0.8.2","protocol":1}`)
			f.Body("apps.json", list(`{"version":"v1","status":"succeeded"}`))
			f.Body("status/blog.json", well)
			f.Body("alerts/blog.json", `{"monitor":"on","alerts":[],"silences":[]}`)
			f.Body("deploys/blog/v6.json", `{"version":"v6","status":"failed","phase":"soaking","error":"the probe failed"}`)
		})
		// One app's own screen is what the run opens on.
		h.open(model.View{Screen: model.ScreenApps})
		h.away(model.Idle)
		h.fake.Body("apps.json", list(`{"version":"v6","status":"failed","phase":"soaking"}`))
		h.fake.Body("status/blog.json", bad)
		h.away(2 * time.Minute)
		if got := h.s.Overview("blog", h.now).Deploys; len(got) != 1 {
			t.Fatalf("the status was read in the pause: %v", got)
		}
		record, app := "the probe failed", "v6"
		if refused {
			no := &model.Failure{Kind: model.FailForbidden, Message: "deploy.example.com answered 403"}
			h.fake.Set("blog", no)
			h.fake.Set("blog@v6", no)
			record, app = no.Message, no.Message
		}
		h.press("d")
		if got := h.top(); got != (model.View{Screen: model.ScreenRecord, App: "blog", Version: "v6"}) {
			t.Fatalf("refused %v: d opens %+v", refused, got)
		}
		h.away(10 * time.Second)
		if got := h.screen(); !strings.Contains(got, record) {
			t.Errorf("refused %v: the record does not say %q:\n%s", refused, record, got)
		}
		h.press(tcell.KeyEscape)
		if got := h.screen(); h.top().Screen != model.ScreenApp || !strings.Contains(got, app) {
			t.Errorf("refused %v: the app's screen does not say %q:\n%s", refused, app, got)
		}
	}
}
