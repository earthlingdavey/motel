package model_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/smallhoursorg/motel/client/internal/tui/demo"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// lookEntry is one app of a list: what stands beside its name, the mark
// it gives, and whether it says nothing of the app.
type lookEntry struct {
	json   string
	mark   model.Mark
	silent bool
}

var (
	lookWell     = lookEntry{json: `,"summary":{"phase":"idle","running":true,"current_version":"v1","newest_deploy":{"version":"v1","status":"succeeded"}}`, mark: model.MarkNone}
	lookNone     = lookEntry{json: `,"summary":{"phase":"idle","running":false}`, mark: model.MarkNothing}
	lookMoving   = lookEntry{json: `,"summary":{"phase":"idle","running":true,"current_version":"v1","deploying":"v2"}`, mark: model.MarkMoving}
	lookFailed   = lookEntry{json: `,"summary":{"phase":"idle","running":true,"current_version":"v1","newest_deploy":{"version":"v2","status":"failed"}}`, mark: model.MarkLook}
	lookStopped  = lookEntry{json: `,"summary":{"phase":"idle","running":false,"current_version":"v1"}`, mark: model.MarkBroken}
	lookAbsent   = lookEntry{silent: true}
	lookWithheld = lookEntry{json: `,"error":"forbidden"`, silent: true}
	// lookBoth is no released box's: an error is why there is no summary.
	lookBoth = lookEntry{json: `,"error":"forbidden"` + lookStopped.json, silent: true}
)

// lookLists is lists of 0, 1 and 12 apps, of which none, some or all
// have a summary, with no app that needs a look, one of each mark, and
// several.
func lookLists() [][]lookEntry {
	twelve := func(with lookEntry, first ...lookEntry) []lookEntry {
		return append(first, slices.Repeat([]lookEntry{with}, 12-len(first))...)
	}
	out := [][]lookEntry{{}, twelve(lookAbsent), twelve(lookWithheld), twelve(lookWell), twelve(lookNone),
		twelve(lookWell, lookMoving, lookFailed, lookStopped, lookFailed)}
	for _, e := range []lookEntry{lookWell, lookNone, lookMoving, lookFailed, lookStopped, lookAbsent, lookWithheld, lookBoth} {
		out = append(out, []lookEntry{e}, twelve(lookWell, e), twelve(lookAbsent, e), twelve(e, lookAbsent), twelve(lookWell, lookAbsent, e))
	}
	return out
}

// lookWay is a way the list is held or not, from a session that has read
// whoami and the list once, or nothing (first). want is the state with a
// summary for every app: LookKnown and LookOld hold the list, the others
// hold none.
type lookWay struct {
	name  string
	first bool
	do    func(h *lookRun)
	want  model.Look
}

// lookRun is a session, its fake box and its clock.
type lookRun struct {
	t   *testing.T
	s   *model.Session
	f   *demo.Fake
	now *time.Time
}

// read makes the reads due, the clock moved to each, until k's is made.
func (h *lookRun) read(k model.Kind) {
	h.t.Helper()
	for range 100 {
		j, ok, wait := h.s.Engine.Take(*h.now)
		if !ok {
			h.wait(max(wait, 100*time.Millisecond))
			continue
		}
		apply, err := h.s.Fetch(context.Background(), h.f, j)
		h.s.Engine.Done(j, *h.now, err)
		apply()
		if j.Kind == k {
			return
		}
	}
	h.t.Fatalf("no read of %d", k)
}

// ask is ctrl-r for k, and its read.
func (h *lookRun) ask(k model.Kind) {
	h.t.Helper()
	h.s.Engine.Again(*h.now, model.Job{Kind: k})
	h.read(k)
}

// fail has k's next read, asked for 5 s on, fail as kind.
func (h *lookRun) fail(k model.Kind, kind model.Fail) {
	h.t.Helper()
	key := map[model.Kind]string{model.KApps: "apps", model.KWhoAmI: "whoami"}[k]
	h.f.Set(key, &model.Failure{Kind: kind, Message: "a failure"})
	h.wait(model.AgainAfter)
	h.ask(k)
	h.f.Set(key, nil)
}

// retry is r, which asks.
func (h *lookRun) retry() {
	h.t.Helper()
	if !h.s.Retry(*h.now) {
		h.t.Fatal("r asked nothing")
	}
}

func (h *lookRun) wait(d time.Duration) { *h.now = h.now.Add(d) }

// lookWays is every way: ages, a wake, a clock set back, and each failure
// and stop, on the list's own read and on whoami's.
func lookWays() []lookWay {
	out := []lookWay{
		{"nothing read yet", true, func(*lookRun) {}, model.LookAsking},
		{"whoami alone answered", true, func(h *lookRun) { h.read(model.KWhoAmI) }, model.LookAsking},
		{"whoami alone failed", true, func(h *lookRun) { h.fail(model.KWhoAmI, model.FailNoAnswer) }, model.LookAsking},
		{"no list for an hour", true, func(h *lookRun) { h.wait(time.Hour) }, model.LookAsking},
		{"just read", false, func(*lookRun) {}, model.LookKnown},
		{"65 s old", false, func(h *lookRun) { h.wait(65 * time.Second) }, model.LookKnown},
		{"66 s old", false, func(h *lookRun) { h.wait(66 * time.Second) }, model.LookOld},
		{"66 s old, whoami answering", false, func(h *lookRun) { h.wait(66 * time.Second); h.ask(model.KWhoAmI) }, model.LookOld},
		{"66 s old, then read", false, func(h *lookRun) { h.wait(66 * time.Second); h.read(model.KApps) }, model.LookKnown},
		{"failed, then read", false, func(h *lookRun) { h.fail(model.KApps, model.FailNoAnswer); h.read(model.KApps) }, model.LookKnown},
		{"whoami failed", false, func(h *lookRun) { h.fail(model.KWhoAmI, model.FailNoAnswer) }, model.LookKnown},
		{"a wake", false, func(h *lookRun) {
			h.s.Engine.Tick(*h.now)
			h.wait(model.WakeAfter + time.Second)
			h.s.Engine.Tick(*h.now)
		}, model.LookOld},
		{"65 s old by a clock then set back 20 s", false, func(h *lookRun) {
			h.wait(65 * time.Second)
			h.s.LookAt(*h.now)
			h.wait(-20 * time.Second)
		}, model.LookKnown},
		{"66 s old by a clock set back 20 s on the way", false, func(h *lookRun) {
			h.wait(65 * time.Second)
			h.s.LookAt(*h.now)
			h.wait(-20 * time.Second)
			h.s.LookAt(*h.now)
			h.wait(time.Second)
		}, model.LookOld},
		{"an answer about another key", false, func(h *lookRun) { h.fail(model.KWhoAmI, model.FailAboutAnother) }, model.LookNotKnown},
		{"an answer about another key, then r", false, func(h *lookRun) { h.fail(model.KWhoAmI, model.FailAboutAnother); h.retry() }, model.LookAsking},
	}
	for kind := model.FailNoAnswer; kind <= model.FailBusy; kind++ {
		if kind == model.FailAboutAnother {
			continue
		}
		out = append(out,
			lookWay{fmt.Sprintf("the first list failed as %d", kind), true, func(h *lookRun) { h.fail(model.KApps, kind) }, model.LookNotKnown},
			lookWay{fmt.Sprintf("a later list failed as %d", kind), false, func(h *lookRun) { h.fail(model.KApps, kind) }, model.LookOld})
	}
	for _, kind := range []model.Fail{model.FailSignedOut, model.FailNotSigned, model.FailCertificate} {
		out = append(out,
			lookWay{fmt.Sprintf("whoami's stop %d before a list", kind), true, func(h *lookRun) { h.fail(model.KWhoAmI, kind) }, model.LookNotKnown},
			lookWay{fmt.Sprintf("whoami's stop %d before a list, then r", kind), true, func(h *lookRun) { h.fail(model.KWhoAmI, kind); h.retry() }, model.LookAsking},
			lookWay{fmt.Sprintf("whoami's stop %d just after the list", kind), false, func(h *lookRun) { h.fail(model.KWhoAmI, kind) }, model.LookOld})
	}
	return out
}

// TestLookOfEveryList: over every list of lookLists held or not in every
// way of lookWays, the state and values are those of phase 2's spec,
// 2.3. None needing a look is said (LookKnown, with 0) only by a list
// not old in which every app has a summary, and an app known to need one
// is counted and gives its mark beside one that is not known.
func TestLookOfEveryList(t *testing.T) {
	t.Parallel()
	for _, l := range lookLists() {
		var rows []string
		read := model.BoxLook{Apps: len(l), Worst: model.MarkNone}
		silent := false
		for i, e := range l {
			rows = append(rows, fmt.Sprintf(`{"name":"app-%d"%s}`, i, e.json))
			silent = silent || e.silent
			if !e.silent && (e.mark == model.MarkBroken || e.mark == model.MarkLook || e.mark == model.MarkMoving) {
				read.Need++
				read.Worst = min(read.Worst, e.mark)
			}
		}
		body := `{"apps":[` + strings.Join(rows, ",") + `]}`
		for _, w := range lookWays() {
			want := model.BoxLook{Look: w.want, Worst: model.MarkNone}
			if w.want == model.LookOld || w.want == model.LookKnown {
				want = read
				want.Look, want.Old = w.want, w.want == model.LookOld
				if silent {
					want.Look = model.LookNoSummary
				}
			}
			s, f, now := session(t)
			h := &lookRun{t, s, f, now}
			f.Body("apps.json", body)
			if !w.first {
				h.read(model.KWhoAmI)
				h.read(model.KApps)
			}
			w.do(h)
			if got := s.LookAt(*now); got != want {
				t.Errorf("%s: %+v, want %+v, of %.200s", w.name, got, want, body)
			}
		}
	}
}
