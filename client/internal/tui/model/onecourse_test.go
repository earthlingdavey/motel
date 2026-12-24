package model_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// TestRowAndTabAgree: the mark of the box in front on the row of boxes and
// the apps tab under it, second for second, over an app that fails and is
// mended, for a viewer of the box and for app grants on 1 and 8 apps, at
// the keys and in a pause, each change at several places in the reads'
// cycle: where the tab counts an app the row has its mark, and where it
// counts none the row has none.
func TestRowAndTabAgree(t *testing.T) {
	t.Parallel()
	const bad = `,"current_version":"v1","deploys":[{"version":"v2","status":"failed"}]`
	const well = `,"current_version":"v1","deploys":[{"version":"v1","status":"succeeded"}]`
	for _, grants := range []bool{false, true} {
		for _, n := range []int{1, 8} {
			for _, keys := range []bool{true, false} {
				for off := time.Duration(0); off < time.Minute; off += 13 * time.Second {
					s, f, now := watchedBy(t, map[bool]int{true: n}[grants])
					put := func(failed bool) {
						var l []string
						for i, a := range names(n) {
							st, e := well, lookWell
							if failed && i == n-1 {
								st, e = bad, lookFailed
							}
							f.Body("status/"+a+".json", `{"app":"`+a+`","phase":"idle","running":true`+st+`}`)
							l = append(l, `{"name":"`+a+`"`+e.json+`}`)
						}
						f.Body("apps.json", `{"apps":[`+strings.Join(l, ",")+`]}`)
					}
					at := fmt.Sprintf("grants %v, %d apps, keys %v, +%s", grants, n, keys, off)
					put(false)
					s.Engine.Sit(model.SeatSelected, t0)
					var marks []string
					each := func() {
						mark, need := s.StatusAt(*now).RowCell().Text(), s.AppsView(*now, "", 0, 80, runes).Counts.Need
						if want := map[int]string{0: "", 1: "▲"}[need]; mark != want || need > 1 {
							t.Errorf("%s, %s: the row is %q and the tab counts %d", at, now.Sub(t0), mark, need)
						}
						if marks = append(marks, mark); len(marks) > 1 && marks[len(marks)-2] == mark {
							marks = marks[:len(marks)-1]
						}
					}
					on := func(d time.Duration, keys bool, each func()) {
						paced(s, f, now, now.Add(d), keys, nil, func(model.Job) {}, each)
					}
					on(2*time.Minute+off, true, func() {})
					if !keys {
						on(model.Idle+time.Minute, false, func() {})
					}
					each()
					put(true)
					on(2*time.Minute, keys, each)
					put(false)
					on(2*time.Minute, keys, each)
					if want := []string{"", "▲", ""}; !slices.Equal(marks, want) {
						t.Errorf("%s: the marks are %q, want %q", at, marks, want)
					}
				}
			}
		}
	}
}

// TestWordsHold: the words of a row over ten minutes at the keys and ten
// of a pause, second for second, each change of them named: of an app that
// is well; of one whose status gets no answer, a refusal or an answer the
// client cannot use from the start or after one that it could; and beside
// one failed read of the list, after which every word is as it was.
func TestWordsHold(t *testing.T) {
	t.Parallel()
	const st = `{"app":"app-0","phase":"idle","running":true,"current_version":"v1","deploys":[{"version":"v1","status":"succeeded"}]}`
	for _, c := range []struct {
		name  string
		first bool
		err   error
		list  bool
		want  []string
	}{
		{"well", false, nil, false, []string{"running"}},
		{"no answer from the start", true, fail(model.FailNoAnswer), false, []string{"running", "running · failed"}},
		{"no answer", false, fail(model.FailNoAnswer), false, []string{"running", "running · failed"}},
		{"unusable", false, fail(model.FailUnusable), false, []string{"running", "running · failed"}},
		{"refused from the start", true, fail(model.FailForbidden), false, []string{"running", "no access", "running · status refused"}},
		{"refused", false, fail(model.FailForbidden), false, []string{"running", "no access", "running · status refused"}},
		{"not found", false, fail(model.FailNotFound), false, []string{"running", "unknown", "running · status refused"}},
		{"one list failed", false, nil, true, []string{"running"}},
	} {
		s, f, now := watchedBy(t, 1)
		f.Body("status/app-0.json", st)
		f.Body("apps.json", `{"apps":[{"name":"app-0"`+lookWell.json+`}]}`)
		s.Engine.Sit(model.SeatSelected, t0)
		var words []string
		on := func(d time.Duration, keys bool) {
			paced(s, f, now, now.Add(d), keys, nil, func(model.Job) {}, func() {
				if v := s.AppsView(*now, "", 0, 0, nil); len(v.Rows) == 1 {
					if w := v.Rows[0].Cells[model.ColState].String(); len(words) == 0 || words[len(words)-1] != w {
						words = append(words, w)
					}
				}
			})
		}
		h := &lookRun{t, s, f, now}
		h.read(model.KApps)
		words = append(words, s.AppsView(*now, "", 0, 0, nil).Rows[0].Cells[model.ColState].String())
		if !c.first {
			on(2*time.Minute, true)
		}
		f.Set("app-0", c.err)
		if c.list {
			h.fail(model.KApps, model.FailNoAnswer)
		}
		on(10*time.Minute, true)
		on(20*time.Minute, false)
		if !slices.Equal(words, c.want) {
			t.Errorf("%s: the words are %q, want %q", c.name, words, c.want)
		}
	}
}

// TestFailingStatusKeepsTheMark: with a stopped app's screen open, its
// status read every 5 s, the box keeps the app's mark through three
// minutes in which that status alone gives no usable answer, or none.
func TestFailingStatusKeepsTheMark(t *testing.T) {
	t.Parallel()
	for _, k := range []model.Fail{model.FailUnusable, model.FailNoAnswer} {
		s, f, now := watchedBy(t, 1)
		f.Body("status/app-0.json", `{"app":"app-0","phase":"idle","running":false,"current_version":"v1"}`)
		f.Body("apps.json", `{"apps":[{"name":"app-0"`+lookStopped.json+`}]}`)
		s.Engine.Sit(model.SeatSelected, t0)
		s.Engine.Focus("app-0", t0)
		on := func(d time.Duration, each func()) {
			paced(s, f, now, now.Add(d), true, nil, func(model.Job) {}, each)
		}
		on(70*time.Second, func() {})
		f.Set("app-0", fail(k))
		stale := false
		on(3*time.Minute, func() {
			r := s.AppsView(*now, "", 0, 0, nil).Rows[0]
			stale = stale || r.Stale && s.List.At.Before(s.ReadOf(model.Job{Kind: model.KStatus, App: "app-0"}, *now).At)
			if l := s.LookAt(*now); l.Need != 1 || l.Worst != model.MarkBroken || r.Mark != model.MarkBroken {
				t.Errorf("failure %d, +%s: the box counts %d with %q, the tab has %q", k, now.Sub(t0), l.Need, l.Worst.Glyph(), r.Mark.Glyph())
			}
		})
		if !stale {
			t.Errorf("failure %d: the status was never stale and newer than the list", k)
		}
	}
}

// TestNewestAnswerOfEachOrder: an app's version and its box's LOOK after
// every order of four answers a second apart: a list, a status, a refusal,
// a 404, no answer, or an unusable one, each version its own. The version
// is the newest list's or status's since the last refusal, a read that
// failed otherwise changes nothing, and with neither LOOK is ?.
func TestNewestAnswerOfEachOrder(t *testing.T) {
	t.Parallel()
	answers := []string{"list", "status", "refused", "not found", "no answer", "unusable"}
	fails := map[string]model.Fail{"refused": model.FailForbidden, "not found": model.FailNotFound, "no answer": model.FailNoAnswer, "unusable": model.FailUnusable}
	for n := range len(answers) * len(answers) * len(answers) * len(answers) {
		s, f, now := session(t)
		read := func(k model.Kind, app string) {
			*now = now.Add(time.Second)
			apply, _ := s.Fetch(context.Background(), f, model.Job{Kind: k, App: app})
			apply()
		}
		list := func(v string) {
			f.Body("apps.json", `{"apps":[{"name":"blog","summary":{"phase":"idle","running":true,"current_version":"`+v+`"}}]}`)
			read(model.KApps, "")
		}
		list("v0")
		want, order := "v0", []string{}
		for i := range 4 {
			a, v := answers[n%len(answers)], fmt.Sprintf("v%d", i+1)
			n /= len(answers)
			order = append(order, a)
			f.Set("blog", nil)
			switch a {
			case "list":
				list(v)
				want = v
				continue
			case "status":
				f.Body("status/blog.json", `{"app":"blog","phase":"idle","running":true,"current_version":"`+v+`"}`)
				want = v
			case "refused", "not found":
				want = "-"
				fallthrough
			default:
				f.Set("blog", fail(fails[a]))
			}
			read(model.KStatus, "blog")
		}
		r, look := s.AppsView(*now, "", 0, 0, nil).Rows[0], s.LookAt(*now).Look
		if got := r.Cells[model.ColVersion].String(); got != want || (look == model.LookNoSummary) != (want == "-") {
			t.Errorf("%v: %q with VERSION %q in look %d, want %q", order, r.Cells[model.ColState], got, look, want)
		}
	}
}

// TestRefusalAcrossAStepBack: a list read after a refusal is the newer of
// the two though this machine's clock was set back an hour between them.
func TestRefusalAcrossAStepBack(t *testing.T) {
	t.Parallel()
	s, f, now := session(t)
	f.Body("apps.json", `{"apps":[{"name":"blog","summary":{"phase":"idle","running":true,"current_version":"v1"}}]}`)
	f.Set("blog", fail(model.FailForbidden))
	for _, j := range []model.Job{{Kind: model.KApps}, {Kind: model.KStatus, App: "blog"}, {Kind: model.KApps}} {
		if j.Kind == model.KApps && s.List != nil {
			*now = now.Add(-time.Hour)
			if got := s.AppsView(*now, "", 0, 0, nil).Rows[0].Cells[model.ColVersion].String(); got != "-" {
				t.Errorf("after the step VERSION is %q", got)
			}
		}
		*now = now.Add(time.Second)
		apply, _ := s.Fetch(context.Background(), f, j)
		apply()
	}
	if got := s.AppsView(*now, "", 0, 0, nil).Rows[0].Cells[model.ColVersion].String(); got != "v1" {
		t.Errorf("after the list VERSION is %q", got)
	}
}
