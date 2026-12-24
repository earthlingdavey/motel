package model_test

import (
	"math/rand/v2"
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
	return model.NewAllApps(ss, sts, false, "", 80, door.Width)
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
	t.Parallel()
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

// summary is an entry of a list whose app runs, by its summary; bare is
// one as a box older than v0.8.0 sends it.
func summary(app string) string {
	return `{"name":"` + app + `","summary":{"phase":"idle","running":true,"current_version":"v1"}}`
}

func bare(app string) string { return `{"name":"` + app + `"}` }

// open is h's box selected, with app's screen open.
func (h *lookRun) open(app string) {
	h.s.Engine.Sit(model.SeatSelected, *h.now)
	h.s.Engine.Focus(app, *h.now)
}

func (h *lookRun) all() { h.s.Engine.Sit(model.SeatAll, *h.now) }

// second makes the read due, if any, moves the clock on by one, and gives
// the read that answered.
func (h *lookRun) second() (answered model.Job, ok bool) {
	h.t.Helper()
	j, took, _ := h.s.Engine.Take(*h.now)
	if took {
		apply, err := h.s.Fetch(h.t.Context(), h.f, j)
		h.s.Engine.Done(j, *h.now, err)
		apply()
		ok = err == nil
	}
	h.wait(time.Second)
	return j, ok
}

// stateOf is app's STATE under all.
func (h *lookRun) stateOf(app string) string {
	for _, r := range allView(*h.now, h).Rows {
		if r.Thing.App == app {
			return r.Cells[model.AllAppState].Text()
		}
	}
	return ""
}

// TestAllAppsOfAnOldBox: a box that sends no summaries, on which blog was
// opened, and then api, which is left open. Under all api's row is old
// when its status is 21 s old, and any other's at 66 s.
func TestAllAppsOfAnOldBox(t *testing.T) {
	t.Parallel()
	was := map[string]string{"api": "soaking", "blog": "running"}
	h := allRun(t, bare("api")+","+bare("blog"))
	read := map[string]time.Time{}
	for _, app := range []string{"blog", "api"} {
		h.open(app)
		for read[app].IsZero() {
			at := *h.now
			if j, ok := h.second(); ok && j.Kind == model.KStatus {
				read[j.App] = at
			}
		}
	}
	h.all()
	for left := *h.now; h.now.Sub(left) < 3*time.Minute; h.second() {
		for app, state := range was {
			age, after := h.now.Sub(read[app]), 66*time.Second
			if app == "api" {
				after = 21 * time.Second
			}
			want := state
			if age >= after {
				want += "?"
			}
			if got := h.stateOf(app); got != want {
				t.Fatalf("%s's status %s old: STATE is %q, want %q", app, age, got, want)
			}
		}
	}
}

// TestAllAppsAfterASleep: a box that sends no summaries, whose app blog was
// opened, sleeps for 40 s with its machine. blog's row is old at the wake,
// and stays so once the list is read again, since its status is not.
func TestAllAppsAfterASleep(t *testing.T) {
	t.Parallel()
	h := allRun(t, bare("blog"))
	h.open("blog")
	h.read(model.KStatus)
	h.s.Engine.Focus("", *h.now)
	h.all()
	h.s.Engine.Tick(*h.now)
	if got := h.stateOf("blog"); got != "running" {
		t.Errorf("before the sleep: %q", got)
	}
	h.wait(40 * time.Second)
	h.s.Engine.Tick(*h.now)
	if got := h.stateOf("blog"); got != "running?" {
		t.Errorf("at the wake: %q", got)
	}
	h.read(model.KApps)
	if h.s.LookAt(*h.now).Old {
		t.Fatal("the list just read is old")
	}
	if got := h.stateOf("blog"); got != "running?" {
		t.Errorf("after the list: %q", got)
	}
}

// TestAllAppsEnterAndEsc: on a box that answers, an app is opened from the
// list and left again, three times. No row is ever old, though the status
// is newer than the list and not read again under all.
func TestAllAppsEnterAndEsc(t *testing.T) {
	t.Parallel()
	h := allRun(t, summary("api")+","+summary("blog"))
	byStatus := false
	for range 3 {
		h.open("api")
		for range 8 {
			h.second()
		}
		h.all()
		for range 50 {
			v := allView(*h.now, h)
			if got := v.Summary.Text(); strings.Contains(got, "old") {
				t.Fatalf("%q", got)
			}
			byStatus = byStatus || h.stateOf("api") == "soaking"
			h.second()
		}
	}
	if !byStatus {
		t.Error("no row was by the status")
	}
}

// allWalk is a random run of one box of four apps, entry each one's: the
// box selected with an app open, another box or all selected; the list,
// whoami and the alerts failing for a while; a stop and r; a sleep; no
// status fails. see is given each frame, and whether since the last the
// list or a status answered (by app, "" for the list), or any read.
func allWalk(t *testing.T, seed uint64, entry func(string) string, see func(h *lookRun, b model.BoxStatus, v model.AllView, answered map[string]bool, any bool)) {
	t.Helper()
	apps := []string{"api", "blog", "mailer", "shop"}
	var list []string
	for _, a := range apps {
		list = append(list, entry(a))
	}
	h, rng := allRun(t, strings.Join(list, ",")), rand.New(rand.NewPCG(seed, 1))
	left, any, answered := "api", false, map[string]bool{}
	for range 1500 {
		switch n := rng.IntN(100); {
		case n < 6:
			h.open(left)
		case n < 12:
			h.all()
		case n < 16:
			h.s.Engine.Sit(model.SeatOther, *h.now)
		case n < 24:
			var err error
			if rng.IntN(2) == 0 {
				err = &model.Failure{Kind: model.FailNoAnswer, Message: "no answer"}
			}
			for _, k := range [][]string{{"apps"}, {"whoami", "box-alerts"}, {"apps", "whoami", "box-alerts"}}[rng.IntN(3)] {
				h.f.Set(k, err)
			}
		case n < 25:
			h.f.Set("whoami", &model.Failure{Kind: model.FailSignedOut, Message: "signed out"})
		case n < 28:
			h.f.Set("whoami", nil)
			h.s.Retry(*h.now)
		case n < 29:
			h.s.Engine.Tick(*h.now)
			h.wait(40 * time.Second)
			h.s.Engine.Tick(*h.now)
		}
		j, ok := h.second()
		any = any || ok
		if ok && j.Kind == model.KApps {
			answered[""] = true
		} else if ok && j.Kind == model.KStatus {
			answered[j.App] = true
		}
		b := h.s.StatusAt(*h.now)
		see(h, b, model.NewAllApps([]*model.Session{h.s}, []model.BoxStatus{b}, false, "", 80, door.Width), answered, any)
		any, answered = false, map[string]bool{}
	}
}

// TestAllAppsOldAsTabOne: with a summary in every entry and no status that
// failed, each row is old exactly when the box's LOOK on tab 1 is, or the
// box is stopped.
func TestAllAppsOldAsTabOne(t *testing.T) {
	t.Parallel()
	old, known, stopped := 0, 0, 0
	for seed := range uint64(12) {
		allWalk(t, seed, summary, func(h *lookRun, b model.BoxStatus, v model.AllView, _ map[string]bool, _ bool) {
			look := model.NewBoxesView([]*model.Session{h.s}, []model.BoxStatus{b}, 120, door.Width).Rows[0].Cells[model.BoxColLook].Text()
			want := strings.HasSuffix(look, "?") || b.StopUp
			switch {
			case b.StopUp:
				stopped++
			case want:
				old++
			default:
				known++
			}
			for _, r := range v.Rows {
				if got := strings.HasSuffix(r.Cells[model.AllAppState].Text(), "?"); got != want {
					t.Fatalf("seed %d, %s: %s is %q, LOOK is %q, stopped %v", seed, h.now.Format("15:04:05"), r.Thing.App, r.Cells[model.AllAppState].Text(), look, b.StopUp)
				}
			}
		})
	}
	if min(old, known, stopped) < 500 {
		t.Errorf("%d frames old, %d known, %d stopped", old, known, stopped)
	}
}

// TestAllAppsKnownByAnAnswer: no row that was old is known in a later frame
// unless the list or its status was answered between them, or, for a box
// that was stopped, any read. The app left open stays the same one: closing
// it changes the interval its status is judged by on every tab.
func TestAllAppsKnownByAnAnswer(t *testing.T) {
	t.Parallel()
	for name, entry := range map[string]func(string) string{"summaries": summary, "none": bare} {
		turned := 0
		for seed := range uint64(12) {
			was, stop := map[string]string{}, false
			allWalk(t, seed, entry, func(h *lookRun, b model.BoxStatus, v model.AllView, answered map[string]bool, any bool) {
				for _, r := range v.Rows {
					app, now := r.Thing.App, r.Cells[model.AllAppState].Text()
					if strings.HasSuffix(was[app], "?") && !strings.HasSuffix(now, "?") {
						turned++
						if !answered[""] && !answered[app] && (!stop || !any) {
							t.Fatalf("%s, seed %d, %s: %s went from %q to %q with nothing answered", name, seed, h.now.Format("15:04:05"), app, was[app], now)
						}
					}
					was[app] = now
				}
				stop = b.StopUp
			})
		}
		if turned < 20 {
			t.Errorf("%s: %d rows went from old to known", name, turned)
		}
	}
}

// TestAllAppsAfterR: a stopped box's rows are old, and stay so after r
// until the box answers; a box whose list is empty is not said to list no
// app until then.
func TestAllAppsAfterR(t *testing.T) {
	t.Parallel()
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
