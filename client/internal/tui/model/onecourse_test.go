package model_test

import (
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
