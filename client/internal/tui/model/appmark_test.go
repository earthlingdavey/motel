package model

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/smallhoursorg/motel/liveswap/wire"
)

// boxSummary is the summary a box sends with st, by a copy of the box's
// own rule (summaryOf, liveswap/motel_routes.go), as it reads after the
// wire.
func boxSummary(t *testing.T, st wire.Status) *wire.AppSummary {
	t.Helper()
	sum := &wire.AppSummary{Phase: st.Phase, Running: st.Running, CurrentVersion: st.CurrentVersion}
	if st.Watchdog != nil {
		sum.Watchdog = st.Watchdog.State
	}
	if len(st.Deploys) > 0 {
		sum.NewestDeploy = &st.Deploys[0]
	}
	if st.Deploying != nil {
		sum.Deploying = st.Deploying.Version
	}
	b, err := json.Marshal(sum)
	if err != nil {
		t.Fatal(err)
	}
	var out wire.AppSummary
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return &out
}

// fill sets v and every field within it: a text to "failed", a number to
// 9, a list or a map to one entry.
func fill(v reflect.Value) {
	switch v.Interface().(type) {
	case time.Time:
		v.Set(reflect.ValueOf(rowNow.Add(-3 * time.Minute)))
		return
	case json.RawMessage:
		v.SetBytes([]byte(`"failed"`))
		return
	}
	switch v.Kind() {
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		fill(v.Elem())
	case reflect.Struct:
		for i := range v.NumField() {
			fill(v.Field(i))
		}
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		fill(v.Index(0))
	case reflect.Map:
		key, of := reflect.New(v.Type().Key()).Elem(), reflect.New(v.Type().Elem()).Elem()
		fill(key)
		fill(of)
		v.Set(reflect.MakeMap(v.Type()))
		v.SetMapIndex(key, of)
	case reflect.String:
		v.SetString("failed")
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Float64:
		v.SetFloat(9)
	case reflect.Uint64:
		v.SetUint(9)
	default:
		v.SetInt(9)
	}
}

// noSummaryHolds is st with every fact its summary does not hold set, by
// fill, to one that tells of a failure.
func noSummaryHolds(st wire.Status) wire.Status {
	var out wire.Status
	fill(reflect.ValueOf(&out).Elem())
	out.Phase, out.Running, out.CurrentVersion, out.Deploys = st.Phase, st.Running, st.CurrentVersion, st.Deploys
	out.Watchdog.State = ""
	if st.Watchdog != nil {
		out.Watchdog.State = st.Watchdog.State
	}
	if st.Deploying == nil {
		out.Deploying = nil
	} else {
		out.Deploying.Version = st.Deploying.Version
	}
	return out
}

// markStatuses is every status the marks can tell apart: a version or
// none × running or not × every phase, watchdog state and newest deploy
// × a deploy named in flight or none, each twice: with no fact its
// summary does not hold, and with every one (noSummaryHolds).
func markStatuses() []wire.Status {
	var out []wire.Status
	failedBefore := wire.DeploySummary{Version: "v0", Status: "failed"}
	for _, version := range []string{"", "v1"} {
		for _, running := range []bool{false, true} {
			for _, phase := range []string{"idle", "downloading", "extracting", "preparing", "starting", "soaking", "promoting", "draining", "stopping_old"} {
				for _, wd := range []string{"", "disabled", "idle", "grace", "watching", "backoff", "throttled"} {
					for _, deploying := range []string{"", "v3"} {
						for _, newest := range [][]wire.DeploySummary{nil, {{Version: "v1", Status: "succeeded"}, failedBefore}, {{Version: "v2", Status: "failed", Phase: "soaking", FinishedAt: json.RawMessage(`"2026-11-15T14:09:40Z"`)}, failedBefore}} {
							st := wire.Status{Phase: phase, Running: running, CurrentVersion: version, Deploys: newest}
							if wd != "" {
								st.Watchdog = &wire.Watchdog{State: wd}
							}
							if deploying != "" {
								st.Deploying = &wire.DeployInFlight{Version: deploying}
							}
							out = append(out, st, noSummaryHolds(st))
						}
					}
				}
			}
		}
	}
	return out
}

// markName names a status of markStatuses.
func markName(st wire.Status) string {
	return fmt.Sprintf("version %q, running %v, %s, watchdog %+v, deploying %+v, deploys %+v, unit %q", st.CurrentVersion, st.Running, st.Phase, st.Watchdog, st.Deploying, st.Deploys, st.Unit)
}

// TestRowOfEveryStatus: over markStatuses, an app's row says the word,
// the mark and the reason of the first state here that holds. A state
// that is not the deploy's own says the deploy in flight before its
// reason.
func TestRowOfEveryStatus(t *testing.T) {
	for _, st := range markStatuses() {
		watchdog, failures, restarts, cause := "", "0 failed checks", "0 restarts", ""
		if w := st.Watchdog; w != nil {
			watchdog = w.State
			if w.Failures == 9 {
				failures, restarts, cause = "9 failed checks", "9 restarts", `; last cause "failed"`
			}
		}
		deployed, failed := st.CurrentVersion != "", len(st.Deploys) > 0 && st.Deploys[0].Status == "failed"
		word, flight := "", ""
		if st.Deploying != nil {
			word, flight = "deploying", "deploying v3"
		}
		if st.Phase != "idle" {
			word, flight = st.Phase, "deploying"
			if st.Deploying != nil {
				flight += " v3"
			}
			flight += ": " + st.Phase
		}
		over := ""
		if word != "" {
			flight += " (seen 12s ago)"
			over = flight + "; "
		}
		serves := ""
		if deployed {
			serves = "; v1 serves"
		}
		state := map[bool]string{false: "not deployed", true: "running"}[deployed]
		for _, c := range []struct {
			holds bool
			word  string
			mark  Mark
			why   string
		}{
			{!deployed && word != "", word, MarkMoving, flight},
			{deployed && watchdog == "throttled", "throttled", MarkBroken, over + "throttled: " + restarts + " in its window" + cause},
			{deployed && !st.Running, "stopped", MarkBroken, over + "stopped: v1 is not running"},
			{deployed && watchdog == "backoff", "backoff", MarkLook, over + "backoff: the watchdog waits to restart it; " + failures + " in a row"},
			{word != "", word, MarkMoving, flight},
			{failed, state, MarkLook, "newest deploy v2 failed in soaking 3m ago" + serves},
			{!deployed, "not deployed", MarkNothing, ""},
			{true, "running", MarkNone, ""},
		} {
			if !c.holds {
				continue
			}
			s := &Session{Host: "deploy.example.com", Engine: NewEngine(rowNow), apps: map[string]*appData{"blog": heldRow(st, 12*time.Second, nil)}}
			r := s.row("blog", rowNow)
			if got := r.Cells[ColState].String(); got != c.word || r.Mark != c.mark || r.Why.Text() != c.why {
				t.Errorf("%s:\n got %q %q %q\nwant %q %q %q", markName(st), got, r.Mark.Glyph(), r.Why.Text(), c.word, c.mark.Glyph(), c.why)
			}
			break
		}
	}
}

// TestStatusOfASummary: the status StatusOf makes of a summary has every
// field of the summary, whatever fields a summary has.
func TestStatusOfASummary(t *testing.T) {
	var sum wire.AppSummary
	fill(reflect.ValueOf(&sum).Elem())
	if got := boxSummary(t, StatusOf(sum)); !reflect.DeepEqual(*got, sum) {
		t.Errorf("the summary of its status is %+v, want %+v", *got, sum)
	}
}

// TestAppMarkOnce: over markStatuses, an app's row, its status and the
// status's own summary give one mark; and with every status fresh, the
// list's count of the apps that need a look is the apps tab's, and its
// worst mark the first of the rows by attention, for each app alone and
// for all of them in one list.
func TestAppMarkOnce(t *testing.T) {
	all := &Session{Host: "deploy.example.com", Engine: NewEngine(rowNow), apps: map[string]*appData{}, List: &Got[wire.Apps]{At: rowNow}}
	same := func(s *Session, at string) {
		t.Helper()
		v, l := s.AppsView(rowNow, "", 0, 0, nil), s.LookAt(rowNow)
		want := BoxLook{Look: LookKnown, Apps: v.Counts.All, Need: v.Counts.Need, Worst: min(v.Rows[0].Mark, MarkNone)}
		if l != want {
			t.Errorf("%s: the list says %+v, the apps tab %+v", at, l, want)
		}
	}
	for i, st := range markStatuses() {
		name, sum := fmt.Sprintf("app-%d", i), boxSummary(t, st)
		at := markName(st)
		entry := wire.AppEntry{Name: name, Summary: sum}
		all.List.V.Apps, all.apps[name] = append(all.List.V.Apps, entry), heldRow(st, 12*time.Second, nil)
		row := all.row(name, rowNow).Mark
		_, ofStatus, _ := appOf(st)
		_, ofSummary, _ := appOf(StatusOf(*sum))
		if row != ofStatus || row != ofSummary {
			t.Errorf("%s: the row is %q, the status %q, the summary %q", at, row.Glyph(), ofStatus.Glyph(), ofSummary.Glyph())
		}
		same(&Session{Host: all.Host, Engine: NewEngine(rowNow), apps: map[string]*appData{name: all.apps[name]},
			List: &Got[wire.Apps]{V: wire.Apps{Apps: []wire.AppEntry{entry}}, At: rowNow}}, at)
	}
	same(all, "all of them")
}

// TestAppNeedsALook: which apps the list counts, and by which mark, in
// the words of phase 2's spec, 2.3.
func TestAppNeedsALook(t *testing.T) {
	failed := &wire.DeploySummary{Version: "v2", Status: "failed"}
	for _, c := range []struct {
		name string
		sum  wire.AppSummary
		mark Mark
	}{
		{"running", wire.AppSummary{Phase: "idle", Running: true, CurrentVersion: "v1", Watchdog: "watching"}, MarkNone},
		{"not deployed", wire.AppSummary{Phase: "idle"}, MarkNothing},
		{"stopped", wire.AppSummary{Phase: "idle", CurrentVersion: "v1", Watchdog: "watching"}, MarkBroken},
		{"throttled", wire.AppSummary{Phase: "idle", Running: true, CurrentVersion: "v1", Watchdog: "throttled"}, MarkBroken},
		{"in backoff", wire.AppSummary{Phase: "idle", Running: true, CurrentVersion: "v1", Watchdog: "backoff"}, MarkLook},
		{"stopped, in backoff", wire.AppSummary{Phase: "idle", CurrentVersion: "v1", Watchdog: "backoff"}, MarkBroken},
		{"the newest deploy failed", wire.AppSummary{Phase: "idle", Running: true, CurrentVersion: "v1", NewestDeploy: failed}, MarkLook},
		{"the first deploy failed", wire.AppSummary{Phase: "idle", NewestDeploy: failed}, MarkLook},
		{"a deploy on its way, by its phase", wire.AppSummary{Phase: "soaking", Running: true, CurrentVersion: "v1"}, MarkMoving},
		{"a deploy on its way, by its version", wire.AppSummary{Phase: "idle", Running: true, CurrentVersion: "v1", Deploying: "v2"}, MarkMoving},
		{"the first deploy on its way", wire.AppSummary{Phase: "downloading", Deploying: "v1"}, MarkMoving},
		{"a deploy on its way over a failed one", wire.AppSummary{Phase: "idle", Running: true, CurrentVersion: "v1", Deploying: "v3", NewestDeploy: failed}, MarkMoving},
		{"a deploy on its way, stopped", wire.AppSummary{Phase: "starting", CurrentVersion: "v1", Deploying: "v2"}, MarkBroken},
	} {
		if _, m, _ := appOf(StatusOf(c.sum)); m != c.mark {
			t.Errorf("%s: %q, want %q", c.name, m.Glyph(), c.mark.Glyph())
		}
	}
}
