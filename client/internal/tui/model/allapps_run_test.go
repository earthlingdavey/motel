package model_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/smallhoursorg/motel/client/internal/tui/door"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// allRun is a session of a run of several, under all, with whoami and
// this list read.
func allRun(t *testing.T, apps string) *lookRun {
	t.Helper()
	s, f, now := session(t)
	h := &lookRun{t, s, f, now}
	s.Engine.Sit(model.SeatAll, *now)
	f.Body("apps.json", `{"apps":[`+apps+`]}`)
	h.read(model.KWhoAmI)
	h.read(model.KApps)
	return h
}

func allView(now time.Time, hs ...*lookRun) model.AllView {
	var ss []*model.Session
	var sts []model.BoxStatus
	for _, h := range hs {
		ss, sts = append(ss, h.s), append(sts, h.s.StatusAt(now))
	}
	return model.NewAllApps(ss, sts, false, 80, door.Width)
}

func allRows(v model.AllView) []string {
	var out []string
	for _, r := range v.Rows {
		t := r.Mark.Text()
		for _, c := range r.Cells[1:] {
			t += "|" + c.Text()
		}
		out = append(out, t)
	}
	return out
}

// TestAllAppsAfterAWake: a machine wakes after 20 minutes, and nothing is
// read yet. A box's app is old, and a box whose list was empty has no row:
// its list is held and old, and was not refused.
func TestAllAppsAfterAWake(t *testing.T) {
	const api = `{"name":"api","summary":{"phase":"idle","running":true,"current_version":"v1","newest_deploy":{"version":"v1","status":"succeeded"}}}`
	one, none := allRun(t, api), allRun(t, "")
	now := *one.now
	if later := *none.now; later.After(now) {
		now = later
	}
	for _, h := range []*lookRun{one, none} {
		h.s.Engine.Tick(now)
	}
	now = now.Add(20 * time.Minute)
	for _, h := range []*lookRun{one, none} {
		h.s.Engine.Tick(now)
	}
	v := allView(now, one, none)
	if got := allRows(v); !slices.Equal(got, []string{"?|api|running?|v1|succeeded -|20m"}) {
		t.Errorf("the rows are %q", got)
	}
	if got := v.Summary.Text(); got != "1 app · 1 old · worst first" {
		t.Errorf("the crumb is %q", got)
	}
	if b := none.s.LookAt(now); b.Look != model.LookOld || b.Apps != 0 || none.s.ListRefused() {
		t.Errorf("the empty box is %+v, refused %v", b, none.s.ListRefused())
	}
	if v := allView(now, none); v.Empty.Text() != "no app to show" {
		t.Errorf("the empty box alone: %q", v.Empty.Text())
	}
}

// opened is h's box selected with app open, its status read, and then all.
func (h *lookRun) opened(app string) {
	h.t.Helper()
	h.s.Engine.Sit(model.SeatSelected, *h.now)
	h.s.Engine.Focus(app, *h.now)
	h.read(model.KStatus)
	h.s.Engine.Sit(model.SeatAll, *h.now)
}

// second makes the read due, if any, and moves the clock on by one.
func (h *lookRun) second() {
	h.t.Helper()
	if j, ok, _ := h.s.Engine.Take(*h.now); ok {
		if j.Kind == model.KStatus {
			h.t.Fatalf("%v is read under all", j)
		}
		apply, err := h.s.Fetch(h.t.Context(), h.f, j)
		h.s.Engine.Done(j, *h.now, err)
		apply()
	}
	h.wait(time.Second)
}

// TestAllAppsOfAnOldBox: a box that sends no summaries, whose app blog was
// opened while it was selected. Under all blog's row is by that status
// until it is two minutes old, then old; the other app is not known.
func TestAllAppsOfAnOldBox(t *testing.T) {
	h := allRun(t, `{"name":"blog"},{"name":"shop"}`)
	h.opened("blog")
	read := *h.now
	var states []string
	for range 400 {
		h.second()
		var of []string
		for _, r := range allView(*h.now, h).Rows {
			of = append(of, r.Thing.App+" "+r.Cells[model.AllAppState].Text())
		}
		slices.Sort(of)
		if got := strings.Join(of, ", "); len(states) == 0 || states[len(states)-1] != got {
			if len(states) == 1 && h.now.Sub(read) != 121*time.Second {
				t.Errorf("%q %s after the status", got, h.now.Sub(read))
			}
			states = append(states, got)
		}
	}
	if want := []string{"blog running, shop not known", "blog running?, shop not known"}; !slices.Equal(states, want) {
		t.Errorf("the rows were %q, want %q", states, want)
	}
}

// TestAllAppsAfterAnAppIsLeft: an app is left open for all while its box
// answers. Its status, newer than the list, is not read again there, and
// its row is known until the list is read and after it.
func TestAllAppsAfterAnAppIsLeft(t *testing.T) {
	h := allRun(t, `{"name":"api","summary":{"phase":"idle","running":true,"current_version":"v1"}},{"name":"blog","summary":{"phase":"idle","running":true,"current_version":"v1"}}`)
	h.wait(5 * time.Second)
	h.opened("api")
	left := *h.now
	for h.now.Sub(left) < 3*time.Minute {
		h.second()
		if got := allView(*h.now, h).Summary.Text(); strings.Contains(got, "old") {
			t.Fatalf("%s after all: %q", h.now.Sub(left), got)
		}
	}
}

// TestLeftAppsMarkGoesOnce: a box that sends no summaries is left with its
// stopped app mailer open. Its mark is by that status until that is two
// minutes old and then goes, and going to all or to another box brings no
// mark back.
func TestLeftAppsMarkGoesOnce(t *testing.T) {
	for _, seats := range [][2]model.Seat{{model.SeatOther, model.SeatAll}, {model.SeatAll, model.SeatOther}} {
		h := allRun(t, `{"name":"mailer"}`)
		h.opened("mailer")
		read := *h.now
		for h.now.Sub(read) < 4*time.Minute {
			h.s.Engine.Sit(seats[int(h.now.Sub(read)/(25*time.Second))%2], *h.now)
			h.second()
			want := model.MarkBroken
			if h.now.Sub(read) > 2*time.Minute {
				want = model.MarkNone
			}
			if got := h.s.LookAt(*h.now).Worst; got != want {
				t.Fatalf("seats %v, %s after the status: the mark is %q, want %q", seats, h.now.Sub(read), got.Glyph(), want.Glyph())
			}
		}
	}
}

// TestAllAppsAfterR: a stopped box's rows are old, and stay so after r
// until the box answers; a box whose list is empty is not said to list no
// app until then.
func TestAllAppsAfterR(t *testing.T) {
	const old, known = "1 app · 1 old · worst first", "1 app · 0 need a look · worst first"
	one := allRun(t, `{"name":"api","summary":{"phase":"idle","running":true,"current_version":"v1"}}`)
	none := allRun(t, "")
	says := func(when, crumb, state, empty string) {
		t.Helper()
		v := allView(*one.now, one)
		if v.Summary.Text() != crumb || v.Rows[0].Cells[model.AllAppState].Text() != state {
			t.Errorf("%s: %q, STATE %q, want %q and %q", when, v.Summary.Text(), v.Rows[0].Cells[model.AllAppState].Text(), crumb, state)
		}
		if got := allView(*none.now, none).Empty.Text(); got != empty {
			t.Errorf("%s: %q, want %q", when, got, empty)
		}
	}
	both := func(do func(*lookRun)) { do(one); do(none) }
	says("before", known, "running", "no box lists an app")
	both(func(h *lookRun) { h.fail(model.KWhoAmI, model.FailSignedOut) })
	says("stopped", old, "running?", "no app to show")
	both((*lookRun).retry)
	says("after r", old, "running?", "no app to show")
	both(func(h *lookRun) { h.read(model.KWhoAmI) })
	says("answered", known, "running", "no box lists an app")
}
