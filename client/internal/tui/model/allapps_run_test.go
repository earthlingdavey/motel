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

// TestAllAppsOfAnOldBox: a box that sends no summaries, whose app blog was
// opened while it was selected. Under all blog's row is by that status
// until it is stale, then old; the other app is not known.
func TestAllAppsOfAnOldBox(t *testing.T) {
	h := allRun(t, `{"name":"blog"},{"name":"shop"}`)
	h.s.Engine.Sit(model.SeatSelected, *h.now)
	h.s.Engine.Focus("blog", *h.now)
	h.read(model.KStatus)
	h.s.Engine.Focus("", *h.now)
	h.s.Engine.Sit(model.SeatAll, *h.now)
	var states []string
	for range 400 {
		if j, ok, _ := h.s.Engine.Take(*h.now); ok {
			if j.Kind == model.KStatus {
				t.Fatalf("%v is read under all", j)
			}
			apply, err := h.s.Fetch(t.Context(), h.f, j)
			h.s.Engine.Done(j, *h.now, err)
			apply()
		}
		h.wait(time.Second)
		var of []string
		for _, r := range allView(*h.now, h).Rows {
			of = append(of, r.Thing.App+" "+r.Cells[model.AllAppState].Text())
		}
		slices.Sort(of)
		if got := strings.Join(of, ", "); len(states) == 0 || states[len(states)-1] != got {
			states = append(states, got)
		}
	}
	if want := []string{"blog running, shop not known", "blog running?, shop not known"}; !slices.Equal(states, want) {
		t.Errorf("the rows were %q, want %q", states, want)
	}
}
