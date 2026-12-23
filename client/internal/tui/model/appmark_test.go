package model

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/smallhoursorg/motel/liveswap/wire"
)

// boxSummary is the summary a box sends with st, by the box's own rule
// (summaryOf, liveswap/motel_routes.go), as it reads after the wire.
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

// markStatuses is every status the marks can tell apart: a version or
// none × running or not × every phase, watchdog state and newest deploy
// × a deploy named in flight or none.
func markStatuses() []wire.Status {
	var out []wire.Status
	failedBefore := wire.DeploySummary{Version: "v0", Status: "failed"}
	for _, version := range []string{"", "v1"} {
		for _, running := range []bool{false, true} {
			for _, phase := range []string{"idle", "downloading", "extracting", "preparing", "starting", "soaking", "promoting", "draining", "stopping_old"} {
				for _, wd := range []string{"", "disabled", "idle", "grace", "watching", "backoff", "throttled"} {
					for _, deploying := range []string{"", "v3"} {
						for _, newest := range [][]wire.DeploySummary{nil, {{Version: "v1", Status: "succeeded"}, failedBefore}, {{Version: "v2", Status: "failed", Phase: "soaking"}, failedBefore}} {
							st := wire.Status{Phase: phase, Running: running, CurrentVersion: version, Deploys: newest}
							if wd != "" {
								st.Watchdog = &wire.Watchdog{State: wd}
							}
							if deploying != "" {
								st.Deploying = &wire.DeployInFlight{Version: deploying}
							}
							out = append(out, st)
						}
					}
				}
			}
		}
	}
	return out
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
		at := fmt.Sprintf("version %q, running %v, %s, watchdog %q, deploying %q, newest %+v", st.CurrentVersion, st.Running, st.Phase, sum.Watchdog, sum.Deploying, sum.NewestDeploy)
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
