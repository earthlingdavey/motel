package model

import (
	"encoding/json"
	"fmt"
	"reflect"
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
				a.errAt, a.refused = rowNow.Add(-c.age), rowNow.Add(-c.age)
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

// TestLookCountsAsTheTab: a box counts an app, and has its mark, where its
// apps tab does, for each read, state, summary and age of the list: but for
// an app whose status the client cannot tell, which leaves LOOK ? alone,
// and for a status that is stale with no summary beside it, which marks no
// box.
func TestLookCountsAsTheTab(t *testing.T) {
	for _, run := range oneRuns {
		for read := range rowFacts {
			for _, st := range oneStates() {
				for _, sum := range append(oneStates(), oneState{name: "none"}) {
					for _, age := range []time.Duration{5 * time.Second, 12 * time.Second, 40 * time.Second, 30 * time.Minute, 2 * time.Hour} {
						var from *wire.AppSummary
						if sum.name != "none" {
							from = boxSummary(t, sum.st)
						}
						s := oneSession(t, read, st.st, from, age, run)
						v, l := s.AppsView(rowNow, "", 0, 0, nil), s.LookAt(rowNow)
						need, worst := v.Counts.Need, v.Rows[0].Mark
						if worst == MarkUnknown || from == nil && v.Rows[0].Stale {
							need, worst = 0, MarkNone
						}
						if worst > MarkNone {
							worst = MarkNone
						}
						if l.Need != need || l.Worst != worst {
							t.Errorf("%s, read %d, the status %s, the summary %s, %s old: the box counts %d with %q, the tab %d with %q", run, read, st.name, sum.name, age, l.Need, l.Worst.Glyph(), need, worst.Glyph())
						}
					}
				}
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
// status that is stale is drawn, AGE says stale or the number is signed ?.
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
					if held := read >= ReadStaleDeclined; v.Widths[ColMem] > 0 && held {
						want := "14M"
						if v.Widths[ColAge] == 0 && r.Stale {
							want = "14M?"
							signed++
						} else if rs(read) == "stale" && r.Cells[ColAge].String() != "stale" {
							t.Errorf("%s: AGE is %q", at, r.Cells[ColAge])
						}
						if got := r.Cells[ColMem].String(); got != want {
							t.Errorf("%s: MEM is %q, want %q", at, got, want)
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

// numbered is a status with 14 MiB of a cap of 256 MiB, 0.1% of 5xx and a
// p95 of 38 ms, but for the ones left out.
func numbered(st wire.Status, without string) wire.Status {
	mem, share, p95 := 14.0*(1<<20), 0.001, 38.0
	st.Metrics = &wire.Metrics{Memory: &wire.MemorySummary{Now: &mem}, Requests: &wire.RequestSummary{Share5xx: &share, P95: &p95}}
	st.Caps = &wire.Caps{MemoryMax: 256 << 20}
	switch without {
	case "memory":
		st.Metrics.Memory = nil
	case "cap":
		st.Caps = nil
	case "5xx":
		st.Metrics.Requests.Share5xx = nil
	case "p95":
		st.Metrics.Requests.P95 = nil
	case "all":
		st.Metrics = nil
	}
	return st
}

// TestNumbersSigned: MEM, OF CAP, 5xx, P95 and STATE of a status that is
// fresh, stale beside a newer list, and stale beside an older one, with
// AGE drawn (120 columns) and not (70, or 68 with
// no number), each number there and not: a ?
// after each number of a stale status where AGE is not drawn, none after
// a -, and STATE says nothing of them. A second app, stale, has STATE as
// wide at both, so that every number is drawn there.
func TestNumbersSigned(t *testing.T) {
	st := oneStates()[0].st
	type cells = [4]string
	for _, c := range []struct {
		without       string
		plain, signed cells
	}{
		{"", cells{"14M", "5.5%", "0.1%", "38ms"}, cells{"14M?", "5.5%?", "0.1%?", "38ms?"}},
		{"memory", cells{"-", "-", "0.1%", "38ms"}, cells{"-", "-", "0.1%?", "38ms?"}},
		{"cap", cells{"14M", "-", "0.1%", "38ms"}, cells{"14M?", "-", "0.1%?", "38ms?"}},
		{"5xx", cells{"14M", "5.5%", "-", "38ms"}, cells{"14M?", "5.5%?", "-", "38ms?"}},
		{"p95", cells{"14M", "5.5%", "0.1%", "-"}, cells{"14M?", "5.5%?", "0.1%?", "-"}},
		{"all", cells{"-", "-", "-", "-"}, cells{"-", "-", "-", "-"}},
	} {
		for _, r := range []struct {
			name             string
			read             Read
			list             time.Duration
			wideState, wideA string
			state            string
			old              bool
		}{
			{"fresh", ReadFresh, 5 * time.Second, "running", "12s", "running · 12s", false},
			{"stale, a newer list", ReadStale, 5 * time.Second, "running", "stale", "running", true},
			{"stale, an older list", ReadStale, 2 * time.Hour, "running · stale", "stale", "running · stale", true},
		} {
			s := oneSession(t, r.read, numbered(st, c.without), boxSummary(t, st), r.list, "running")
			s.List.V.Apps = append(s.List.V.Apps, wire.AppEntry{Name: "web"})
			s.apps["web"] = heldRow(st, time.Hour, nil)
			narrow := 70
			if c.without == "all" {
				narrow = 68
			}
			for _, width := range []int{120, narrow} {
				v := s.AppsView(rowNow, "", 0, width, oneCell)
				row := v.Rows[0].Cells
				want, state, age := c.plain, r.wideState, r.wideA
				if width == narrow {
					state, age = r.state, ""
					if r.old {
						want = c.signed
					}
				}
				got := cells{row[ColMem].String(), row[ColOfCap].String(), row[Col5xx].String(), row[ColP95].String()}
				if got != want || row[ColState].String() != state || row[ColAge].String() != age || v.Widths[ColP95] == 0 {
					t.Errorf("without %q, %s, at %d: %q, STATE %q, AGE %q; want %q, %q, %q", c.without, r.name, width, got, row[ColState], row[ColAge], want, state, age)
				}
			}
		}
	}
}

// TestNoColumnMovesAsAStatusTurnsStale: three apps' statuses turn stale one
// by one, two minutes and a second old where the frame before had them two
// seconds younger, beside a newer list and an older one, and failing beside
// a newer one, with every number and with each left out: at every width
// from 60 to 120 the same columns are drawn throughout. Beside an older
// list, and with AGE drawn, STATE gains " · stale", which can take the
// room of others: not held here.
func TestNoColumnMovesAsAStatusTurnsStale(t *testing.T) {
	const every = 30 * time.Second
	drawn := func(v AppsView) (d [NCols]bool) {
		for c, w := range v.Widths {
			d[c] = w > 0
		}
		return d
	}
	dropped := 0
	for _, without := range []string{"", "memory", "cap", "5xx", "p95", "all"} {
		for _, names := range [][]string{{"a", "b", "c"}, {"api", "billing-worker", "a-name-of-twenty-ch"}} {
			for _, state := range oneStates() {
				for _, c := range []struct {
					list time.Duration
					err  error
				}{{5 * time.Second, nil}, {5 * time.Second, rowNoAnswer}, {10 * time.Minute, nil}} {
					s := oneSession(t, ReadAsking, state.st, nil, c.list, "running")
					s.List.V.Apps = nil
					for _, n := range names {
						s.List.V.Apps = append(s.List.V.Apps, wire.AppEntry{Name: n, Summary: boxSummary(t, state.st)})
						s.apps[n] = heldRow(numbered(state.st, without), 4*every-time.Second, c.err)
					}
					for width := 60; width <= 120; width++ {
						for _, n := range names {
							s.apps[n].st.At = rowNow.Add(-4*every + time.Second)
						}
						was := s.AppsView(rowNow, "", 0, width, oneCell)
						if was.Widths[ColAge] == 0 && was.Widths[ColMem] > 0 {
							dropped++
						}
						for i, n := range names {
							s.apps[n].st.At = rowNow.Add(-4*every - time.Second)
							v := s.AppsView(rowNow, "", 0, width, oneCell)
							if got := s.ReadOf(Job{Kind: KStatus, App: n}, rowNow); !got.Stale() {
								t.Fatalf("%s is not stale", n)
							}
							if drawn(v) != drawn(was) && (c.list < 4*every || was.Widths[ColAge] == 0) {
								t.Errorf("without %q, %s, a list %s old, %v, at %d, %d stale: the widths were %v and are %v", without, state.name, c.list, c.err, width, i+1, was.Widths, v.Widths)
							}
						}
					}
				}
			}
		}
	}
	if dropped == 0 {
		t.Error("no width drops AGE and draws MEM")
	}
}

// TestFailedRowKeepsItsColumns: a row that says failed takes no room for a
// stale it cannot say beside it: LAST DEPLOY is drawn from the width of
// the widest row it can be.
func TestFailedRowKeepsItsColumns(t *testing.T) {
	s := oneSession(t, ReadFailing, oneStates()[0].st, nil, 5*time.Second, "running")
	// 2 + 4 + 1 + 22 ("running · failed · 59s") + 1 + 7 + 1 + 14
	for width, want := range map[int]bool{51: false, 52: true} {
		if got := s.AppsView(rowNow, "", 0, width, oneCell).Widths[ColLast] > 0; got != want {
			t.Errorf("at %d LAST DEPLOY is drawn: %v, want %v", width, got, want)
		}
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

// TestAppScreenByItsStatus: an app's screen is drawn from its status
// alone (client/README.md's table has what a pause then shows). Its state
// line and the word's class are written out for each read that leaves an
// answer, and for a deploy in flight, beside a newer list that says the
// app is stopped. And the whole screen is the one drawn with no list, for
// each read and state beside a list with a summary of each state, none,
// or an error.
func TestAppScreenByItsStatus(t *testing.T) {
	running, deploying := oneStates()[0].st, oneStates()[5].st
	for _, c := range []struct {
		read  Read
		st    wire.Status
		want  string
		class Class
	}{
		{ReadFresh, running, "running v1", Plain},
		{ReadStale, running, "running · stale v1", Plain},
		{ReadFailing, running, "running v1", Plain},
		{ReadStaleFailing, running, "running · stale v1", Plain},
		{ReadDeclined, running, "unknown v1", Warn},
		{ReadStaleDeclined, running, "unknown · stale v1", Warn},
		{ReadFresh, deploying, "running v1", Plain},
		{ReadDeclined, deploying, "unknown v1", Warn},
	} {
		c.st.PID, c.st.Unit = 4242, "motel-blog.service"
		l := oneSession(t, c.read, c.st, boxSummary(t, oneStates()[2].st), 5*time.Second, "running").Overview("blog", rowNow).Fields[0]
		if got := l.Text(); got != "state       "+c.want+" · pid 4242 · unit motel-blog.service" || l[1].C != c.class {
			t.Errorf("read %d: %q in class %d, want %q in %d", c.read, got, l[1].C, c.want, c.class)
		}
	}
	for _, run := range oneRuns {
		for read := range rowFacts {
			for _, st := range oneStates() {
				s := oneSession(t, read, st.st, nil, 0, run)
				s.List = nil
				want := s.Overview("blog", rowNow)
				for _, age := range []time.Duration{5 * time.Second, 30 * time.Minute} {
					entries := map[string]wire.AppEntry{"none": {Name: "blog"}, "an error": {Name: "blog", Error: "no"}}
					for _, sum := range oneStates() {
						entries[sum.name] = wire.AppEntry{Name: "blog", Summary: boxSummary(t, sum.st)}
					}
					for name, e := range entries {
						s.List = &Got[wire.Apps]{V: wire.Apps{Apps: []wire.AppEntry{e}}, At: rowNow.Add(-age)}
						if got := s.Overview("blog", rowNow); !reflect.DeepEqual(got, want) {
							t.Errorf("%s, read %d, the status %s, the summary %s, %s old:\n got %v\nwant %v", run, read, st.name, name, age, got, want)
						}
					}
				}
			}
		}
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
