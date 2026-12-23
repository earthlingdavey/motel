package model

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/smallhoursorg/motel/liveswap/wire"
)

// oneState is a state an app can be in, and the row drawn from it: the
// mark, STATE's word, VERSION and LAST DEPLOY.
type oneState struct {
	name                       string
	st                         wire.Status
	mark, state, version, last string
}

// oneStates has no two states of the same row.
func oneStates() []oneState {
	ago := json.RawMessage(`"2026-11-15T14:09:40Z"`)
	ok := []wire.DeploySummary{{Version: "v1", Status: "succeeded", FinishedAt: ago}}
	bad := []wire.DeploySummary{{Version: "v2", Status: "failed", Phase: "soaking", FinishedAt: ago}}
	return []oneState{
		{"running", wire.Status{Phase: "idle", Running: true, CurrentVersion: "v1", Deploys: ok}, " ", "running", "v1", "succeeded 3m  "},
		{"failed", wire.Status{Phase: "idle", Running: true, CurrentVersion: "v1", Deploys: bad}, "▲", "running", "v1", "failed    3m   soaking"},
		{"stopped", wire.Status{Phase: "idle", CurrentVersion: "v3"}, "✖", "stopped", "v3", "-"},
		{"throttled", wire.Status{Phase: "idle", Running: true, CurrentVersion: "v4", Watchdog: &wire.Watchdog{State: "throttled"}}, "✖", "throttled", "v4", "-"},
		{"backoff", wire.Status{Phase: "idle", Running: true, CurrentVersion: "v5", Watchdog: &wire.Watchdog{State: "backoff"}}, "▲", "backoff", "v5", "-"},
		{"deploying", wire.Status{Phase: "soaking", Running: true, CurrentVersion: "v1", Deploying: &wire.DeployInFlight{Version: "v6"}}, "⟳", "soaking", "→ v6", "-"},
		{"not deployed", wire.Status{Phase: "idle"}, "·", "not deployed", "-", "-"},
	}
}

// oneSession holds one app, blog: what the read state holds of the
// status st, and a list whose entry has the summary sum (none for nil),
// listAge old. The run is at the keys, ten minutes into a pause, or
// stopped.
func oneSession(t *testing.T, read Read, st wire.Status, sum *wire.AppSummary, listAge time.Duration, run string) *Session {
	t.Helper()
	from := rowNow
	if run == "paused" {
		from = rowNow.Add(-Idle)
	}
	s := &Session{Host: "deploy.example.com", Engine: NewEngine(from), apps: map[string]*appData{}}
	if d := rowFacts[read](st); d != nil {
		s.apps["blog"] = d
	}
	s.List = &Got[wire.Apps]{V: wire.Apps{Apps: []wire.AppEntry{{Name: "blog", Summary: sum}}}, At: rowNow.Add(-listAge)}
	if run == "stopped" {
		s.Engine.stopped = SignedOut
	}
	if got := s.ReadOf(Job{Kind: KStatus, App: "blog"}, rowNow).State; got != read {
		t.Fatalf("the facts read as %d, want %d", got, read)
	}
	return s
}

var oneRuns = []string{"running", "paused", "stopped"}

// TestOneStatusOfAnApp: a status 12 s old in each state, beside a summary
// of each state read 7 s after it, 28 s before it and at the same
// moment, and beside none: the row and the list's worst mark are the
// newer one's, the status's at the same moment, whether the run is at
// the keys, paused or stopped.
func TestOneStatusOfAnApp(t *testing.T) {
	for _, run := range oneRuns {
		for _, st := range oneStates() {
			for _, sum := range oneStates() {
				for _, c := range []struct {
					name    string
					listAge time.Duration
					want    oneState
				}{{"newer", 5 * time.Second, sum}, {"older", 40 * time.Second, st}, {"as old", 12 * time.Second, st}, {"absent", 5 * time.Second, st}} {
					from := boxSummary(t, sum.st)
					if c.name == "absent" {
						from = nil
					}
					s := oneSession(t, ReadFresh, st.st, from, c.listAge, run)
					r, l := s.AppsView(rowNow, "", 0, 0, nil).Rows[0], s.LookAt(rowNow)
					at := run + ", the status " + st.name + ", the summary " + sum.name + ", " + c.name
					got := [4]string{r.Mark.Glyph(), r.Cells[ColState].String(), r.Cells[ColVersion].String(), r.Cells[ColLast].String()}
					if want := [4]string{c.want.mark, c.want.state, c.want.version, c.want.last}; got != want {
						t.Errorf("%s: the row is %q, want %q", at, got, want)
					}
					if r.Cells[ColAge].String() != "12s" {
						t.Errorf("%s: AGE is %q, want the status's 12s", at, r.Cells[ColAge])
					}
					look := c.want.mark
					if look == "·" {
						look = " "
					}
					if l.Worst.Glyph() != look {
						t.Errorf("%s: the list's worst mark is %q, want %q", at, l.Worst.Glyph(), look)
					}
				}
			}
		}
	}
}

// TestAskingOnlyWhileRead: an app with no status and no summary is asking
// while its status will be read, and not read in a pause or with every
// read stopped, in STATE, the crumb and the strip.
func TestAskingOnlyWhileRead(t *testing.T) {
	for run, want := range map[string][3]string{
		"running": {"asking…", "1 app · 1 asking · by attention", "asking the box for 1 of 1 app…"},
		"paused":  {"not read", "1 app · 1 not read · by attention", "1 of 1 app is not read"},
		"stopped": {"not read", "1 app · 1 not read · by attention", "1 of 1 app is not read"},
	} {
		v := oneSession(t, ReadAsking, wire.Status{}, nil, 5*time.Second, run).AppsView(rowNow, "", 0, 0, nil)
		if got := [3]string{v.Rows[0].Cells[ColState].String(), v.Summary.Text(), linesOf(v.AllWell)}; got != want {
			t.Errorf("%s: %q, want %q", run, got, want)
		}
	}
}
