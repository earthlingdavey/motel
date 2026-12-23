package model

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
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
// the keys, paused or stopped. With every read stopped STATE says a fact
// of the list is stale.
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
					want, age := [4]string{c.want.mark, c.want.state, c.want.version, c.want.last}, "12s"
					if run == "stopped" && c.name == "newer" {
						want[1], age = want[1]+" · stale", "stale"
					}
					if got != want {
						t.Errorf("%s: the row is %q, want %q", at, got, want)
					}
					if r.Cells[ColAge].String() != age {
						t.Errorf("%s: AGE is %q, want %q", at, r.Cells[ColAge], age)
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

// TestOneStatusHalfKnown: the cells of spec 2.3's "Where one of the two is
// missing, old, failed or refused", word for word, for one app whose
// status, where one is held, says it runs, with 14 MiB of memory, and
// whose summary says its newest deploy failed.
func TestOneStatusHalfKnown(t *testing.T) {
	const (
		reason  = "newest deploy v2 failed in soaking 3m ago; v1 serves"
		need    = "1 app · 1 needs a look · by attention"
		look    = "▲ blog         "
		refused = "1 of 1 app is not deployed or not yours to view"
	)
	noList := &Failure{Kind: FailNoAnswer, Message: "deploy.example.com did not answer"}
	well, failed := oneStates()[0].st, oneStates()[1].st
	mem := 14.0 * (1 << 20)
	well.Metrics = &wire.Metrics{Memory: &wire.MemorySummary{Now: &mem}}
	for _, c := range []struct {
		name string
		read Read
		// age is the status's or its failure's, 0 for rowFacts' own.
		age, list        time.Duration
		listErr          error
		mark, state, old string
		dim              bool
		mem              string
		crumb, strip     string
		look             Look
		worst            string
	}{
		{"no status", ReadAsking, 0, 5 * time.Second, nil, "▲", "running", "5s", false, "-", need, look + reason, LookKnown, "▲"},
		{"no status, an old list", ReadAsking, 0, 30 * time.Minute, nil, "▲", "running · stale", "stale", true, "-",
			"1 app · 1 needs a look · 1 stale · by attention", look + "30m old, stale: " + reason, LookOld, "▲"},
		{"no status, the list failed", ReadAsking, 0, 5 * time.Second, noList, "▲", "running · failed", "5s", false, "-",
			"1 app · 1 needs a look · 1 failed · by attention", look + "5s old, failed: " + reason, LookOld, "▲"},
		{"no status, the list failed for long", ReadAsking, 0, 30 * time.Minute, noList, "▲", "running · failed", "30m", false, "-",
			"1 app · 1 needs a look · 1 failed · by attention", look + "30m old, failed: " + reason, LookOld, "▲"},
		{"refused, then the list", ReadRefused, 0, 5 * time.Second, nil, "▲", "running · status refused", "5s", false, "-", need, look + reason, LookKnown, "▲"},
		{"not found, then the list", ReadNotFound, 0, 5 * time.Second, nil, "▲", "running · status refused", "5s", false, "-", need, look + reason, LookKnown, "▲"},
		{"refused, then the list, now old", ReadRefused, time.Hour, 30 * time.Minute, nil, "▲", "running · status refused · stale", "stale", true, "-",
			"1 app · 1 needs a look · 1 stale · by attention", look + "30m old, stale: " + reason, LookOld, "▲"},
		{"the list, then refused", ReadRefused, 0, 40 * time.Second, nil, "·", "no access", "12s", false, "-", "1 app · by attention", refused, LookNoSummary, " "},
		{"the list, then not found", ReadNotFound, 0, 40 * time.Second, nil, "?", "unknown", "12s", false, "-", need,
			"? blog         cannot tell: deploy.example.com answered 404", LookNoSummary, " "},
		{"the list and a refusal at once", ReadRefused, 0, 12 * time.Second, nil, "·", "no access", "12s", false, "-", "1 app · by attention", refused, LookNoSummary, " "},
		{"no answer, then the list", ReadFailedFirst, 0, 5 * time.Second, nil, "▲", "running · failed", "5s", false, "-", need, look + reason, LookKnown, "▲"},
		{"the list, then no answer", ReadFailedFirst, 0, 40 * time.Second, nil, "▲", "running · failed", "40s", false, "-", need, look + reason, LookKnown, "▲"},
		{"no answer for an hour", ReadFailedStale, 0, 5 * time.Second, nil, "▲", "running · failed", "5s", false, "-", need, look + reason, LookKnown, "▲"},
		{"a status, one unusable, the list", ReadDeclined, 0, 5 * time.Second, nil, "▲", "running · failed", "12s", false, "14M", need, look + reason, LookKnown, "▲"},
		{"the list, a status, one unusable", ReadDeclined, 0, 40 * time.Second, nil, " ", "running · failed", "12s", false, "14M",
			"1 app · 1 failed · by attention", "the last read failed for 1 of 1 app", LookKnown, " "},
		{"an old status, one unusable, the list", ReadStaleDeclined, 0, 5 * time.Second, nil, "▲", "running · failed", "stale", true, "14M", need, look + reason, LookKnown, "▲"},
		{"a status, one failed, the list", ReadFailing, 0, 5 * time.Second, nil, "▲", "running · failed", "12s", false, "14M", need, look + reason, LookKnown, "▲"},
		{"an old status, one failed, the list", ReadStaleFailing, 0, 5 * time.Second, nil, "▲", "running · failed", "stale", true, "14M", need, look + reason, LookKnown, "▲"},
		{"an old status, the list", ReadStale, 0, 5 * time.Second, nil, "▲", "running", "stale", true, "14M", need, look + reason, LookKnown, "▲"},
		{"an old status, the list, now old", ReadStale, 0, 30 * time.Minute, nil, "▲", "running · stale", "stale", true, "14M",
			"1 app · 1 needs a look · 1 stale · by attention", look + "30m old, stale: " + reason, LookOld, "▲"},
		{"the list, a status, both old", ReadStale, 0, 2 * time.Hour, nil, " ", "running · stale", "stale", true, "14M",
			"1 app · 1 stale · by attention", "1 of 1 app is stale", LookOld, " "},
		{"a status not yet stale, the list just old", ReadFresh, 100 * time.Second, 66 * time.Second, nil, "▲", "running · stale", "stale", true, "14M",
			"1 app · 1 needs a look · 1 stale · by attention", look + "1m old, stale: " + reason, LookOld, "▲"},
	} {
		for _, run := range []string{"running", "paused"} {
			s := oneSession(t, c.read, well, boxSummary(t, failed), c.list, run)
			s.ListErr = c.listErr
			if a := s.apps["blog"]; c.age > 0 && a.st != nil {
				a.st.At = rowNow.Add(-c.age)
			} else if c.age > 0 {
				a.errAt = rowNow.Add(-c.age)
			}
			v, l := s.AppsView(rowNow, "", 0, 0, nil), s.LookAt(rowNow)
			r, strip := v.Rows[0], linesOf(v.AllWell)
			if len(v.Strip) > 0 {
				strip = v.Strip[0].Text()
			}
			got := []any{r.Mark.Glyph(), r.Cells[ColState].String(), r.Cells[ColAge].String(), r.Stale, r.Cells[ColMem].String(), v.Summary.Text(), strip, l.Look, l.Worst.Glyph()}
			if want := []any{c.mark, c.state, c.old, c.dim, c.mem, c.crumb, c.strip, c.look, c.worst}; !slices.Equal(got, want) {
				t.Errorf("%s, %s:\n got %q\nwant %q", run, c.name, got, want)
			}
		}
	}
}

// TestAllWellByTheList: with every status old, a newer list in which every
// app runs proves that all is well, and an older one does not.
func TestAllWellByTheList(t *testing.T) {
	well := oneStates()[0].st
	for _, c := range []struct {
		list        time.Duration
		crumb, says string
	}{
		{5 * time.Second, "1 app · 0 need a look · by attention", "1 app running; its newest deploy succeeded"},
		{2 * time.Hour, "1 app · 1 stale · by attention", "1 of 1 app is stale"},
	} {
		v := oneSession(t, ReadStale, well, boxSummary(t, well), c.list, "paused").AppsView(rowNow, "", 0, 0, nil)
		if v.Summary.Text() != c.crumb || linesOf(v.AllWell) != c.says {
			t.Errorf("a list %s old: %q, %q; want %q, %q", c.list, v.Summary.Text(), linesOf(v.AllWell), c.crumb, c.says)
		}
	}
}

// TestReasonsByTheList: a reason taken from the list gives no number the
// list does not have, and the age of the list; with a status of the same
// state, the status's number.
func TestReasonsByTheList(t *testing.T) {
	wd := func(state string) wire.Status {
		return wire.Status{Phase: "idle", Running: true, CurrentVersion: "v1", Watchdog: &wire.Watchdog{State: state, Failures: 4, RestartsInWindow: 3, LastRestartCause: "probe"}}
	}
	flying := wire.Status{Phase: "soaking", Running: true, CurrentVersion: "v1", Deploying: &wire.DeployInFlight{Version: "v6"}}
	for _, c := range []struct {
		name    string
		read    Read
		st, sum wire.Status
		want    string
	}{
		{"throttled in both", ReadFresh, wd("throttled"), wd("throttled"), `throttled: 3 restarts in its window; last cause "probe"`},
		{"throttled in the list", ReadFresh, wd("backoff"), wd("throttled"), "throttled: no restart is left in its window"},
		{"throttled, no status", ReadAsking, wire.Status{}, wd("throttled"), "throttled: no restart is left in its window"},
		{"backoff in both", ReadFresh, wd("backoff"), wd("backoff"), "backoff: the watchdog waits to restart it; 4 failed checks in a row"},
		{"backoff in the list", ReadFresh, wd("throttled"), wd("backoff"), "backoff: the watchdog waits to restart it"},
		{"backoff, no status", ReadAsking, wire.Status{}, wd("backoff"), "backoff: the watchdog waits to restart it"},
		{"a deploy in the list", ReadFresh, wd("idle"), flying, "deploying v6: soaking (seen 5s ago)"},
	} {
		r := oneSession(t, c.read, c.st, boxSummary(t, c.sum), 5*time.Second, "running").AppsView(rowNow, "", 0, 0, nil).Rows[0]
		if got := r.Why.Text(); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// TestOldNumbersSaySo: rows of every read state, of an older or a newer
// list that is fresh, old or failed, lay whole at each width from 60 to
// 120: STATE is not cut, no line is too wide, and wherever a number of a
// status that is stale is drawn, the row says stale beside it.
func TestOldNumbersSaySo(t *testing.T) {
	mem := 14.0 * (1 << 20)
	signed := 0
	for read := ReadNotFound; read <= ReadFresh; read++ {
		for _, state := range oneStates() {
			for _, c := range []struct {
				list time.Duration
				err  error
			}{{5 * time.Second, nil}, {5 * time.Second, rowNoAnswer}, {30 * time.Minute, nil}, {2 * time.Hour, nil}} {
				st := oneStates()[0].st
				st.Metrics = &wire.Metrics{Memory: &wire.MemorySummary{Now: &mem}}
				s := oneSession(t, read, st, boxSummary(t, state.st), c.list, "running")
				s.ListErr = c.err
				state := s.AppsView(rowNow, "", 0, 0, nil).Rows[0].Cells[ColState].String()
				for width := 60; width <= 120; width++ {
					v := s.AppsView(rowNow, "", 0, width, oneCell)
					r, at := v.Rows[0], fmt.Sprintf("read %d, %s, a list %s old, %v, at %d", read, state, c.list, c.err, width)
					laid := 1
					for col, w := range v.Widths {
						if w > 0 {
							laid += w + 1
							if n := oneCell(r.Cells[col]); n > w {
								t.Errorf("%s: %s is %d cells in %d", at, ColHeads[col], n, w)
							}
						}
					}
					if laid > width {
						t.Errorf("%s: the table is laid in %d cells", at, laid)
					}
					if got := r.Cells[ColState].String(); !strings.HasPrefix(got, state) {
						t.Errorf("%s: STATE is %q", at, got)
					}
					if v.Widths[ColMem] > 0 && r.Cells[ColMem].String() == "14M" && rs(read) == "stale" {
						said := r.Cells[ColState].String() + " " + r.Cells[ColAge].String()
						if v.Widths[ColAge] == 0 {
							said = r.Cells[ColState].String()
							signed++
						}
						if !strings.Contains(said, "stale") {
							t.Errorf("%s: 14M beside %q", at, said)
						}
					}
				}
			}
		}
	}
	if signed == 0 {
		t.Error("no width drops AGE and draws MEM")
	}
}

// rs is what a status in the read state says of its age.
func rs(read Read) string {
	switch read {
	case ReadStaleDeclined, ReadStaleFailing, ReadStale:
		return "stale"
	}
	return ""
}

// TestStateLineOfOneStatus: the state line of an app's screen is the
// status's, whole, while the list says nothing newer of the state, the
// version or the mark; else the list's, with its own age and without the
// status's pid and unit. The screen's other lines are the status's.
func TestStateLineOfOneStatus(t *testing.T) {
	st := wire.Status{Phase: "idle", Running: true, CurrentVersion: "v1", PID: 4242, Unit: "motel-blog.service", LastDeploy: &wire.DeployResult{Version: "v1", Status: "succeeded"}}
	with := func(f func(*wire.Status)) *wire.AppSummary {
		of := st
		f(&of)
		return boxSummary(t, of)
	}
	const own = "state       running v1 · pid 4242 · unit motel-blog.service"
	for _, c := range []struct {
		name string
		read Read
		sum  *wire.AppSummary
		list time.Duration
		want string
	}{
		{"no summary", ReadFresh, nil, 5 * time.Second, own},
		{"the same", ReadFresh, with(func(*wire.Status) {}), 5 * time.Second, own},
		{"another state, older", ReadFresh, with(func(s *wire.Status) { s.Running = false }), 40 * time.Second, own},
		{"another state", ReadFresh, with(func(s *wire.Status) { s.Running = false }), 5 * time.Second, "state       stopped v1 · by the apps list, 5s ago"},
		{"another version", ReadFresh, with(func(s *wire.Status) { s.CurrentVersion = "v2" }), 5 * time.Second, "state       running v2 · by the apps list, 5s ago"},
		{"another mark", ReadFresh, with(func(s *wire.Status) { s.Deploys = []wire.DeploySummary{{Version: "v2", Status: "failed"}} }), 5 * time.Second, "state       running v1 · by the apps list, 5s ago"},
		{"no version", ReadFresh, with(func(s *wire.Status) { s.CurrentVersion = "" }), 5 * time.Second, "state       not deployed · by the apps list, 5s ago"},
		{"the status old", ReadStale, with(func(*wire.Status) {}), 5 * time.Second, "state       running v1 · by the apps list, 5s ago"},
		{"both old", ReadStale, with(func(*wire.Status) {}), 30 * time.Minute, "state       running · stale v1 · pid 4242 · unit motel-blog.service"},
		{"both old, another state", ReadStale, with(func(s *wire.Status) { s.Running = false }), 30 * time.Minute, "state       stopped · stale v1 · by the apps list, 30m ago"},
	} {
		v := oneSession(t, c.read, st, c.sum, c.list, "running").Overview("blog", rowNow)
		if got := v.Fields[0].Text(); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
		if got := linesOf(v.Fields[1:]); !strings.Contains(got, "deployed    succeeded") {
			t.Errorf("%s: the other lines are\n%s", c.name, got)
		}
	}
	// Two states of one mark.
	stopped := st
	stopped.Running = false
	throttled := with(func(s *wire.Status) { s.Watchdog = &wire.Watchdog{State: "throttled"} })
	if got := oneSession(t, ReadFresh, stopped, throttled, 5*time.Second, "running").Overview("blog", rowNow).Fields[0].Text(); got != "state       throttled v1 · by the apps list, 5s ago" {
		t.Errorf("stopped, then throttled by the list: %q", got)
	}
	s := oneSession(t, ReadFresh, st, nil, 0, "running")
	s.List = nil
	if got := s.Overview("blog", rowNow).Fields[0].Text(); got != own {
		t.Errorf("no list: %q", got)
	}
}

// TestOldStatusWithNoSummary: an app with no summary marks its box by its
// status until that is stale; then nothing is known of it, and LOOK is ?
// either way.
func TestOldStatusWithNoSummary(t *testing.T) {
	for read, want := range map[Read]string{ReadFresh: "▲", ReadFailing: "▲", ReadStale: " ", ReadStaleFailing: " ", ReadStaleDeclined: " "} {
		l := oneSession(t, read, oneStates()[1].st, nil, 5*time.Second, "running").LookAt(rowNow)
		if l.Worst.Glyph() != want || l.Look != LookNoSummary {
			t.Errorf("read %d: the mark is %q in look %d, want %q", read, l.Worst.Glyph(), l.Look, want)
		}
	}
}
