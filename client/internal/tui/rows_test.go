package tui

import (
	"context"
	"strconv"
	"strings"
	"testing"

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
	for _, sz := range [][2]int{{60, 16}, {100, 30}} {
		h := start(t, sz[0], sz[1], fourWell)
		failNext(h, "blog")
		name := "apps-all-well-failed-" + strconv.Itoa(sz[0]) + "x" + strconv.Itoa(sz[1])
		golden(t, name, h.screen())
		f := frameRows(h)
		if got := f.page[0].text; got != "nothing needs a look; the last read failed for 1 of 4 apps" {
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
	h := start(t, 60, 16, func(f *demo.Fake) {
		f.Body("apps.json", `{"apps": [{"name": "blog"}, {"name": "docs"}, {"name": "images"}, {"name": "wiki"}]}`)
	})
	failNext(h, "blog")
	golden(t, "apps-all-well-laid-60x16", h.screen())
	f := frameRows(h)
	var got []string
	for _, r := range f.page[:3] {
		got = append(got, r.text)
	}
	if want := "nothing needs a look;|1 of 4 apps is not deployed or not yours to view;|the last read failed for 1 of 4 apps"; strings.Join(got, "|") != want {
		t.Errorf("the strip's rows are %q", got)
	}
}

// TestAskingRowsCounted (V19): while rows are still asking, the summary
// counts them and says none needs a look only once every row has a
// fresh answer.
func TestAskingRowsCounted(t *testing.T) {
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
