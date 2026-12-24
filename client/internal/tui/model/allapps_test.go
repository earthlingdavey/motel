package model

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/smallhoursorg/motel/liveswap/wire"
)

// appsBox is a box that answers, its list of entries read 10 s ago, and
// whoami's answer held: a viewer of the box.
func appsBox(host string, entries ...wire.AppEntry) *Session {
	s := titleSession(host, "v0.8.2", false)
	s.Me.V.Box = host
	s.Engine, s.Now, s.apps = NewEngine(rowNow), func() time.Time { return rowNow }, map[string]*appData{}
	s.List = &Got[wire.Apps]{V: wire.Apps{Apps: entries}, At: rowNow.Add(-10 * time.Second)}
	return s
}

// summed is an entry whose summary is st's.
func summed(t *testing.T, name string, st wire.Status) wire.AppEntry {
	t.Helper()
	return wire.AppEntry{Name: name, Summary: boxSummary(t, st)}
}

// oneStateOf is oneStates' status by its name.
func oneStateOf(t *testing.T, name string) wire.Status {
	t.Helper()
	for _, s := range oneStates() {
		if s.name == name {
			return s.st
		}
	}
	t.Fatalf("no state %q", name)
	return wire.Status{}
}

func allApps(ss []*Session, asking bool, width int) AllView {
	sts := make([]BoxStatus, len(ss))
	for i, s := range ss {
		sts[i] = s.StatusAt(rowNow)
	}
	return NewAllApps(ss, sts, asking, "", width, oneCell)
}

// filteredApps is the page of every box's apps with a filter on.
func filteredApps(ss []*Session, filter string, width int) AllView {
	sts := make([]BoxStatus, len(ss))
	for i, s := range ss {
		sts[i] = s.StatusAt(rowNow)
	}
	return AllAppsPage(ss, sts, filter, width, oneCell)
}

// rowTexts is each row's mark and cells, joined by |.
func rowTexts(v AllView) []string {
	var out []string
	for _, r := range v.Rows {
		t := r.Mark.Text()
		for _, c := range r.Cells {
			t += "|" + c.Text()
		}
		out = append(out, t)
	}
	return out
}

func sameLines(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s:\n got %s\nwant %s", what, strings.Join(got, "\n     "), strings.Join(want, "\n     "))
	}
}

// TestAllAppsRowByState: an app whose status, where one is held, says its
// newest deploy failed, and whose summary says it is stopped, for each
// read of the status, answered before and after the list; a summary, one
// with an error in its place, and none; a list that is fresh, old, and
// whose last read failed; a box that runs and one that is stopped.
func TestAllAppsRowByState(t *testing.T) {
	t.Parallel()
	const notKnown = "?|dev.example.com|blog|not known|-|-|-"
	// The status's row where the list has nothing newer, AGE its age, by a
	// fresh list on a box that runs.
	//
	//exhaustive:enforce
	byStatus := map[Read]string{
		ReadNotFound:      notKnown,
		ReadRefused:       notKnown,
		ReadFailedStale:   notKnown,
		ReadFailedFirst:   notKnown,
		ReadAsking:        notKnown,
		ReadStaleDeclined: "▲?|dev.example.com|blog|running?|v1|failed    3m   soaking|AGE",
		ReadDeclined:      "▲?|dev.example.com|blog|running?|v1|failed    3m   soaking|AGE",
		ReadStaleFailing:  "▲?|dev.example.com|blog|running?|v1|failed    3m   soaking|AGE",
		ReadFailing:       "▲?|dev.example.com|blog|running?|v1|failed    3m   soaking|AGE",
		ReadStale:         "▲?|dev.example.com|blog|running?|v1|failed    3m   soaking|AGE",
		ReadFresh:         "▲|dev.example.com|blog|running|v1|failed    3m   soaking|AGE",
	}
	const (
		listKnown = "✖|dev.example.com|blog|stopped|v3|-|AGE"
		listOld   = "✖?|dev.example.com|blog|stopped?|v3|-|AGE"
	)
	const hour = time.Hour
	ages := map[time.Duration]string{5 * time.Second: "5s", 12 * time.Second: "12s", 40 * time.Second: "40s", 70 * time.Second: "1m", 100 * time.Second: "1m", hour: "1h", 2 * hour: "2h"}
	lists := []struct {
		name string
		err  error
		// The list's age and the status's, the list newer and older; a
		// stale status is an hour old, and a list older than it 2 h.
		newer, newerStatus, older time.Duration
	}{
		{"fresh", nil, 5 * time.Second, 12 * time.Second, 40 * time.Second},
		{"old", nil, 70 * time.Second, 100 * time.Second, 2 * hour},
		{"failed", rowNoAnswer, 5 * time.Second, 12 * time.Second, 40 * time.Second},
	}
	failed, stopped := oneStateOf(t, "failed"), oneStateOf(t, "stopped")
	entries := map[string]wire.AppEntry{
		"a summary": summed(t, "blog", stopped),
		"an error":  {Name: "blog", Error: "forbidden", Summary: boxSummary(t, stopped)},
		"none":      {Name: "blog"},
	}
	n := 0
	for read := ReadNotFound; read <= ReadFresh; read++ {
		stale := read == ReadFailedStale || rs(read) == "stale"
		for _, l := range lists {
			for _, newer := range []bool{true, false} {
				age, of := l.newer, l.newerStatus
				if !newer {
					age, of = l.older, 12*time.Second
				}
				if stale {
					of = hour
				}
				if stale && !newer {
					if l.name == "fresh" {
						continue // a list older than an hour is old
					}
					age = 2 * hour
				}
				for has, e := range entries {
					for _, run := range []string{"running", "stopped"} {
						n++
						s := appsBox("dev.example.com", e)
						s.List.At, s.ListErr = rowNow.Add(-age), l.err
						if d := rowFacts[read](failed); d != nil {
							at := rowNow.Add(-of)
							if d.st != nil {
								d.st.At = at
							} else {
								d.errAt = at
							}
							if !d.refused.IsZero() {
								d.refused = at
							}
							s.apps["blog"] = d
						}
						if run == "stopped" {
							s.Engine.stopped = SignedOut
						}
						what := fmt.Sprintf("read %d, a list %s, newer %v, %s, %s", read, l.name, newer, has, run)
						if got := s.ReadOf(Job{Kind: KStatus, App: "blog"}, rowNow).State; got != read {
							t.Fatalf("%s: the facts read as %d", what, got)
						}
						// A read that only failed is no answer, so the summary
						// stands whenever it came.
						failedOnly := read == ReadAsking || read == ReadFailedFirst || read == ReadFailedStale
						want, shown := byStatus[read], of
						if has == "a summary" && (newer || failedOnly) {
							want, shown = listKnown, age
							if l.name != "fresh" {
								want = listOld
							}
						}
						if run == "stopped" || l.name != "fresh" {
							want = strings.NewReplacer("▲|", "▲?|", "✖|", "✖?|", "running|", "running?|", "stopped|", "stopped?|").Replace(want)
						}
						want = strings.Replace(want, "AGE", ages[shown], 1)
						sameLines(t, what, rowTexts(allApps([]*Session{s}, false, 120)), []string{want})
					}
				}
			}
		}
	}
	if n != (11*3*2-4)*3*2 {
		t.Errorf("%d rows", n)
	}
}

// TestAllAppsRowWords: each state an app can be in, known and old: the
// mark, STATE, VERSION and LAST DEPLOY, and the classes of the mark and of
// STATE.
func TestAllAppsRowWords(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		state, known, old       string
		class, markOld, markNew Class
	}{
		{"running", "|running|v1|succeeded 3m", "?|running?|v1|succeeded 3m", Plain, Warn, Plain},
		{"failed", "▲|running|v1|failed    3m   soaking", "▲?|running?|v1|failed    3m   soaking", Warn, Warn, Warn},
		{"stopped", "✖|stopped|v3|-", "✖?|stopped?|v3|-", Bad, Bad, Bad},
		{"throttled", "✖|throttled|v4|-", "✖?|throttled?|v4|-", Bad, Bad, Bad},
		{"backoff", "▲|backoff|v5|-", "▲?|backoff?|v5|-", Warn, Warn, Warn},
		{"deploying", "⟳|soaking|→ v6|-", "⟳?|soaking?|→ v6|-", Plain, Plain, Plain},
		{"not deployed", "·|not deployed|-|-", "·?|not deployed?|-|-", Dim, Dim, Dim},
	} {
		for _, old := range []bool{false, true} {
			s := appsBox("dev.example.com", summed(t, "blog", oneStateOf(t, c.state)))
			want, mark := c.known, c.markNew
			if old {
				s.ListErr, want, mark = rowNoAnswer, c.old, c.markOld
			}
			r := allApps([]*Session{s}, false, 120).Rows[0]
			got := strings.Join([]string{r.Mark.Text(), r.Cells[AllAppState].Text(), r.Cells[AllAppVersion].Text(), r.Cells[AllAppLast].Text()}, "|")
			if got != want {
				t.Errorf("%s, old %v: %q, want %q", c.state, old, got, want)
			}
			if got := r.Cells[AllAppState][0].C; got != c.class {
				t.Errorf("%s, old %v: STATE is in class %d, want %d", c.state, old, got, c.class)
			}
			if len(r.Mark) > 0 && r.Mark[0].C != mark {
				t.Errorf("%s, old %v: the mark is in class %d, want %d", c.state, old, r.Mark[0].C, mark)
			}
		}
	}
	r := allApps([]*Session{appsBox("dev.example.com", wire.AppEntry{Name: "blog"})}, false, 120).Rows[0]
	if r.Mark[0].C != Warn || r.Cells[AllAppState][0].C != Warn {
		t.Errorf("not known: the mark is in class %d and STATE in %d", r.Mark[0].C, r.Cells[AllAppState][0].C)
	}
	// A phase of more than 12 cells is cut as the box's apps tab cuts it.
	long := wire.Status{Phase: "pre_start_migrations", Running: true, CurrentVersion: "v1"}
	s := appsBox("dev.example.com", summed(t, "blog", long))
	s.ListErr = rowNoAnswer
	if got := allApps([]*Session{s}, false, 120).Rows[0].Cells[AllAppState].Text(); got != "pre_start_m…?" {
		t.Errorf("a long phase, old: STATE is %q", got)
	}
}

// TestAllAppsCounts: the crumb of named sets of boxes, and the LOOK cells
// the list of boxes gives them.
func TestAllAppsCounts(t *testing.T) {
	t.Parallel()
	well, stopped, failed := summed(t, "api", oneStateOf(t, "running")), summed(t, "blog", oneStateOf(t, "stopped")), summed(t, "shop", oneStateOf(t, "failed"))
	withheld := wire.AppEntry{Name: "docs", Error: "forbidden"}
	bare := wire.AppEntry{Name: "blog"}
	box := func(i int, entries ...wire.AppEntry) *Session {
		return appsBox([]string{"dev", "prod", "www"}[i]+".example.com", entries...)
	}
	with := func(s *Session, do func(*Session)) *Session { do(s); return s }
	held := func(read Read) func(*Session) {
		return func(s *Session) { s.apps["blog"] = rowFacts[read](oneStateOf(t, "stopped")) }
	}
	for _, c := range []struct {
		name  string
		boxes []*Session
		crumb string
		looks []string
	}{
		{"all well", []*Session{box(0, well), box(1, well)}, "2 apps · 0 need a look · worst first", []string{"0", "0"}},
		{"one app", []*Session{box(0, well), box(1)}, "1 app · 0 need a look · worst first", []string{"0", "0"}},
		{"three of four", []*Session{box(0, stopped, failed), box(1, stopped, well)}, "4 apps · 3 need a look · worst first", []string{"2", "1"}},
		{"one stopped, one with an error", []*Session{box(0, stopped, withheld), box(1, well)}, "3 apps · 1 needs a look · 1 not known · worst first", []string{"?", "0"}},
		{"a stale status and no summary", []*Session{with(box(0, bare), held(ReadStale)), box(1, well)}, "2 apps · 1 old · worst first", []string{"?", "0"}},
		{"a status whose last read failed and no summary", []*Session{with(box(0, bare), held(ReadFailing)), box(1, well)}, "2 apps · 1 needs a look · 1 old · worst first", []string{"?", "0"}},
		{"a fresh status and no summary", []*Session{with(box(0, bare), held(ReadFresh)), box(1, well)}, "2 apps · 1 needs a look · worst first", []string{"?", "0"}},
		{"a status whose last read failed, newer than a summary", []*Session{with(box(0, stopped), func(s *Session) {
			s.apps["blog"] = rowFacts[ReadFailing](oneStateOf(t, "running"))
			s.List.At = rowNow.Add(-40 * time.Second)
		}), box(1, well)}, "2 apps · 1 old · worst first", []string{"0", "0"}},
		{"refused since the list", []*Session{with(box(0, stopped), func(s *Session) {
			s.apps["blog"] = rowFacts[ReadRefused](wire.Status{})
			s.List.At = rowNow.Add(-40 * time.Second)
		}), box(1, well)}, "2 apps · 1 not known · worst first", []string{"?", "0"}},
		{"an old list", []*Session{with(box(0, well, stopped), func(s *Session) { s.ListErr = rowNoAnswer }), box(1, well)}, "3 apps · 1 needs a look · 2 old · worst first", []string{"1?", "0"}},
		{"an old list, all well", []*Session{with(box(0, well), func(s *Session) { s.ListErr = rowNoAnswer }), box(1, well)}, "2 apps · 1 old · worst first", []string{"0?", "0"}},
		{"a list still asked for", []*Session{with(box(0), func(s *Session) { s.List = nil }), box(1, well)}, "1 app · worst first", []string{"…", "0"}},
		{"a list not known", []*Session{with(box(0), func(s *Session) { s.List, s.ListErr = nil, rowNoAnswer }), box(1, well)}, "1 app · worst first", []string{"?", "0"}},
		{"an old list of no app", []*Session{with(box(0), func(s *Session) { s.ListErr = rowNoAnswer }), box(1, well)}, "1 app · worst first", []string{"0?", "0"}},
	} {
		if got := allApps(c.boxes, false, 120).Summary.Text(); got != c.crumb {
			t.Errorf("%s: %q, want %q", c.name, got, c.crumb)
		}
		for i, s := range c.boxes {
			if got := s.boxCells(s.StatusAt(rowNow), oneCell)[BoxColLook].Text(); got != c.looks[i] {
				t.Errorf("%s: LOOK of box %d is %q, want %q", c.name, i, got, c.looks[i])
			}
		}
	}
	// The order goes where it does not fit in the width less one.
	ss := []*Session{box(0, well)}
	for width, want := range map[int]string{37: "1 app · 0 need a look · worst first", 36: "1 app · 0 need a look · worst first", 35: "1 app · 0 need a look"} {
		if got := allApps(ss, false, width).Summary.Text(); got != want {
			t.Errorf("%d columns: %q, want %q", width, got, want)
		}
	}
}

// TestAllAppsOrder: by the app's own mark, whatever the ? of an old row,
// then its name, then the run's order. prod's list is old.
func TestAllAppsOrder(t *testing.T) {
	t.Parallel()
	entries := func(more ...wire.AppEntry) []wire.AppEntry {
		out := []wire.AppEntry{summed(t, "wiki", oneStateOf(t, "not deployed")), summed(t, "jobs", oneStateOf(t, "deploying")),
			summed(t, "blog", oneStateOf(t, "running")), summed(t, "api", oneStateOf(t, "stopped"))}
		return append(out, more...)
	}
	prod := appsBox("prod.example.com", entries(wire.AppEntry{Name: "shop", Error: "forbidden"}, summed(t, "docs", oneStateOf(t, "failed")))...)
	prod.ListErr = rowNoAnswer
	dev := appsBox("dev.example.com", entries(summed(t, "aaa", oneStateOf(t, "running")), summed(t, "zoo", oneStateOf(t, "failed")))...)
	var got []string
	v := allApps([]*Session{prod, dev}, false, 120)
	for _, r := range v.Rows {
		got = append(got, fmt.Sprintf("%s %s %d %s", r.Mark.Text(), r.Cells[AllAppBox].Text(), r.Thing.Box, r.Thing.App))
	}
	sameLines(t, "the rows", got, []string{
		"✖? prod.example.com 0 api", "✖ dev.example.com 1 api",
		"▲? prod.example.com 0 docs", "▲ dev.example.com 1 zoo",
		"? prod.example.com 0 shop",
		"⟳? prod.example.com 0 jobs", "⟳ dev.example.com 1 jobs",
		" dev.example.com 1 aaa", "? prod.example.com 0 blog", " dev.example.com 1 blog",
		"·? prod.example.com 0 wiki", "· dev.example.com 1 wiki",
	})
	things := map[Thing]bool{}
	for _, r := range v.Rows {
		things[r.Thing] = true
	}
	if len(things) != len(v.Rows) || !things[Thing{Box: 1, App: "api"}] {
		t.Errorf("the rows are of %v", things)
	}
}

// allLongHosts are three names that differ in their middle or end, and one
// short.
var allLongHosts = hostsOf("customer-portal-eu-staging", "customer-portal-eu-production", "customer-portal-us-production", "dev")

// widestApps is a box with two apps of 63 cells that differ in their last,
// one of them never deployed, the other with a phase and a version of more
// than 12.
func widestApps(t *testing.T, host string) *Session {
	t.Helper()
	bad := []wire.DeploySummary{{Version: "v2", Status: "failed", Phase: "pre_start_migrations", FinishedAt: []byte(`"2026-01-01T14:12:40Z"`)}}
	return appsBox(host,
		summed(t, strings.Repeat("w", 62)+"a", wire.Status{Phase: "pre_start_migrations", Running: true, CurrentVersion: strings.Repeat("v", 60), Deploys: bad, Deploying: &wire.DeployInFlight{Version: strings.Repeat("v", 60)}}),
		summed(t, strings.Repeat("w", 62)+"b", wire.Status{Phase: "idle", Deploys: bad}))
}

// TestAllAppsFits lays the list at every width from 60 to 120, of short
// hosts, hosts of 40 cells and hosts of 64, with the narrowest cells and
// the widest, fresh and old: the row fits, each heading is whole, STATE is
// whole, no cell is wider than its column, and BOX and NAME are not cut
// below 16 and 20.
func TestAllAppsFits(t *testing.T) {
	t.Parallel()
	hostSets := map[string][]string{
		"short": hostsOf("dev", "prod"),
		"40":    {strings.Repeat("a", 27) + "x.example.com", strings.Repeat("a", 27) + "y.example.com"},
		"64":    {strings.Repeat("a", 51) + "x.example.com", strings.Repeat("a", 51) + "y.example.com"},
	}
	// BOX, NAME, STATE, VERSION, LAST DEPLOY and AGE at 60, of 57 cells
	// with one between two. The names of each long pair are apart at 20, so
	// stay cut there, and a column comes back where that leaves its room.
	at60 := map[string][]int{
		"short narrow false": {16, 4, 7, 7, 12, 3}, "short narrow true": {16, 4, 8, 7, 12, 3},
		"short widest false": {4, 20, 12, 0, 18, 0}, "short widest true": {4, 20, 13, 0, 17, 0},
		"40 narrow false": {28, 4, 7, 0, 12, 0}, "40 narrow true": {28, 4, 8, 0, 12, 0},
		"40 widest false": {20, 20, 12, 0, 0, 0}, "40 widest true": {20, 20, 13, 0, 0, 0},
		"64 narrow false": {20, 4, 7, 7, 12, 0}, "64 narrow true": {20, 4, 8, 7, 12, 0},
		"64 widest false": {20, 20, 12, 0, 0, 0}, "64 widest true": {20, 20, 13, 0, 0, 0},
	}
	for id, hosts := range hostSets {
		if n := len(hosts[0]); id != "short" && fmt.Sprint(n) != id {
			t.Fatalf("a host of %d cells, want %s", n, id)
		}
		for _, fill := range []string{"narrow", "widest"} {
			for _, old := range []bool{false, true} {
				var ss []*Session
				states := map[string]bool{"running": true}
				if fill == "widest" {
					states = map[string]bool{"pre_start_m…": true, "not deployed": true}
				}
				for _, h := range hosts {
					s := appsBox(h, summed(t, "blog", oneStateOf(t, "running")))
					if fill == "widest" {
						s = widestApps(t, h)
					}
					if old {
						s.ListErr = rowNoAnswer
					}
					ss = append(ss, s)
				}
				for w := 60; w <= 120; w++ {
					what := fmt.Sprintf("%s %s %v", id, fill, old)
					v := allApps(ss, false, w)
					if w == 60 && !slices.Equal(v.Widths, at60[what]) {
						t.Errorf("%s: the widths at 60 are %v, want %v", what, v.Widths, at60[what])
					}
					used := 2
					for c, x := range v.Widths {
						if x > 0 {
							used += 1 + x
						}
						if x > 0 && x < len([]string{"BOX", "NAME", "STATE", "VERSION", "LAST DEPLOY", "AGE"}[c]) {
							t.Errorf("%s at %d: %s is cut to %d", what, w, v.Heads[c], x)
						}
					}
					if used > w || v.Widths[AllAppBox] < min(16, len("dev")) || v.Widths[AllAppName] < min(20, len("blog")) {
						t.Errorf("%s at %d: %d cells, the widths %v", what, w, used, v.Widths)
					}
					if fill == "widest" && v.Widths[AllAppName] < 20 || id != "short" && v.Widths[AllAppBox] < 16 {
						t.Errorf("%s at %d: the widths are %v", what, w, v.Widths)
					}
					for _, r := range v.Rows {
						state := r.Cells[AllAppState].Text()
						if strings.HasSuffix(state, "?") != old || !states[strings.TrimSuffix(state, "?")] {
							t.Errorf("%s at %d: STATE is %q", what, w, state)
						}
						for c, l := range r.Cells {
							if l.Width(oneCell) > v.Widths[c] {
								t.Errorf("%s at %d: %s is %q in %d cells", what, w, v.Heads[c], l.Text(), v.Widths[c])
							}
						}
					}
				}
			}
		}
	}
}

// TestAllAppsGiveWay: which columns go, and what is cut, as the window
// narrows.
func TestAllAppsGiveWay(t *testing.T) {
	t.Parallel()
	bad := []wire.DeploySummary{{Version: "v2", Status: "failed", Phase: "soaking", FinishedAt: []byte(`"2026-11-15T14:00:40Z"`)}}
	st := wire.Status{Phase: "idle", Running: true, CurrentVersion: "7c1e55d0a913", Deploys: bad}
	ss := []*Session{appsBox("dev.example.com", summed(t, "api", st)), appsBox("prod.example.com", summed(t, "shop", st))}
	for _, c := range []struct {
		width int
		row   string
	}{
		{72, "▲|prod.example.com|shop|running|7c1e55d0a913|failed    12m  soaking|10s"},
		{71, "▲|prod.example.com|shop|running|7c1e55d0a913|failed    12m  soaki…|10s"},
		{66, "▲|prod.example.com|shop|running|7c1e55d0a913|failed    12m  …|10s"},
		{65, "▲|prod|shop|running|7c1e55d0a913|failed    12m  soaking|10s"},
		{60, "▲|prod|shop|running|7c1e55d0a913|failed    12m  soaking|10s"},
	} {
		if got := rowTexts(allApps(ss, false, c.width))[1]; got != c.row {
			t.Errorf("%d columns: %q, want %q", c.width, got, c.row)
		}
	}
	long := []*Session{}
	for _, h := range allLongHosts[:3] {
		long = append(long, appsBox(h, summed(t, "invoice-renderer-worker-europe-primary", st)))
	}
	for _, c := range []struct {
		width int
		row   string
	}{
		{120, "▲|customer-portal-eu-staging|invoice-renderer-worker-europe-primary|running|7c1e55d0a913|failed    12m  soaking|10s"},
		{115, "▲|customer-portal-eu-staging|invoice-renderer-worker-europe-primary|running|7c1e55d0a913|failed    12m  so…|10s"},
		{113, "▲|customer-portal-eu-staging|invoice-renderer-worker-europe-primary|running|7c1e55d0a913|failed    12m  …|10s"},
		{112, "▲|customer-portal-eu-staging|invoice-renderer-worker-europe-primary|running|7c1e55d0a913|failed    12m  soa…|"},
		{106, "▲|customer-portal-eu-staging|invoice-renderer-worker-europe-primary|running||failed    12m  soaking|"},
		{93, "▲|customer-portal-eu-staging|invoice-renderer-worker-europe-primary|running|||"},
		{70, "▲|customer-portal-eu-staging|invoice-rend…primary|running|||"},
	} {
		if got := rowTexts(allApps(long, false, c.width))[0]; got != c.row {
			t.Errorf("%d columns: %q, want %q", c.width, got, c.row)
		}
	}
}

// TestAllAppsReadAlike: with the widest cells beside them,
// customer-portal-eu-production and customer-portal-us-production read
// alike up to 66 columns, and apart from 67.
func TestAllAppsReadAlike(t *testing.T) {
	t.Parallel()
	var ss []*Session
	for _, h := range allLongHosts {
		s := widestApps(t, h)
		s.ListErr = rowNoAnswer
		ss = append(ss, s)
	}
	for w := 60; w <= 120; w++ {
		box, name := map[int]string{}, map[string]bool{}
		for _, r := range allApps(ss, false, w).Rows {
			box[r.Thing.Box] = r.Cells[AllAppBox].Text()
			name[r.Cells[AllAppName].Text()] = true
		}
		if alike := box[1] == box[2]; alike != (w < 67) || box[0] == box[1] {
			t.Errorf("%d columns: the boxes are %v", w, box)
		}
		if len(name) != 2 {
			t.Errorf("%d columns: the apps are %v", w, name)
		}
	}
}

// TestAllAppsNamesHold: BOX is as wide, and a name cut the same, with every
// box's rows and with one box's.
func TestAllAppsNamesHold(t *testing.T) {
	t.Parallel()
	names := func(only int) (int, string) {
		var ss []*Session
		for i, h := range allLongHosts {
			s := widestApps(t, h)
			if only >= 0 && i != only {
				s.List.V.Apps = nil
			}
			ss = append(ss, s)
		}
		v := allApps(ss, false, 60)
		i := slices.IndexFunc(v.Rows, func(r AllRow) bool { return r.Thing.Box == max(only, 0) })
		return v.Widths[AllAppBox], v.Rows[i].Cells[AllAppBox].Text()
	}
	if w, n := names(-1); w != 23 || n != "customer-por…staging" {
		t.Errorf("every box's rows: %q in %d cells", n, w)
	}
	for only, want := range []string{"customer-por…staging", "customer-porta…oduction", "customer-porta…oduction", "dev"} {
		if w, n := names(only); w != 23 || n != want {
			t.Errorf("box %d's rows alone: %q in %d cells, want %q in 23", only, n, w, want)
		}
	}
}

// TestAllAppsEmpty: what is said in place of the rows, and that no width
// and no count comes with it. A row beside a box still asked for is no
// empty list.
func TestAllAppsEmpty(t *testing.T) {
	t.Parallel()
	const (
		asking = "asking every box for the apps you may view…"
		none   = "no box lists an app"
		grant  = "no box lists an app you may view: ask an operator for a grant line"
		other  = "no app to show"
	)
	box := func(do func(*Session)) *Session {
		s := appsBox("prod.example.com")
		if do != nil {
			do(s)
		}
		return s
	}
	roles := func(r ...wire.RoleHeld) func(*Session) { return func(s *Session) { s.Me.V.Roles = r } }
	logs := wire.RoleHeld{Role: "logs", Scope: "app:blog"}
	unread := func(s *Session) { s.List = nil }
	for _, c := range []struct {
		name   string
		asking bool
		boxes  []*Session
		want   string
	}{
		{"nothing read yet", true, []*Session{box(unread), box(unread)}, asking},
		{"nothing read yet, one box does not answer", false, []*Session{box(unread), box(unread)}, other},
		{"every list empty", false, []*Session{box(nil), box(nil)}, none},
		{"every list empty, no role on a box", false, []*Session{box(roles()), box(roles(logs))}, grant},
		{"every list empty, a role on one box", false, []*Session{box(roles()), box(nil)}, none},
		{"every list empty, one whoami not answered", false, []*Session{box(roles()), box(func(s *Session) { s.Me = nil })}, none},
		{"one list not read", false, []*Session{box(nil), box(unread)}, other},
		{"one list failed", false, []*Session{box(nil), box(func(s *Session) { s.List, s.ListErr = nil, rowNoAnswer })}, other},
		{"one list old", false, []*Session{box(nil), box(func(s *Session) { s.List.At = rowNow.Add(-66 * time.Second) })}, other},
		{"one box stopped", false, []*Session{box(nil), box(func(s *Session) { s.Engine.stopped = SignedOut })}, other},
	} {
		v := allApps(c.boxes, c.asking, 120)
		if got := v.Empty.Text(); got != c.want || len(v.Rows) > 0 || v.Widths != nil || v.Summary != nil {
			t.Errorf("%s: %q, with %+v, want %q", c.name, got, v, c.want)
		}
	}
	v := allApps([]*Session{box(unread), appsBox("dev.example.com", summed(t, "blog", oneStateOf(t, "running")))}, true, 120)
	if v.Empty != nil || len(v.Rows) != 1 {
		t.Errorf("with one row: %+v", v)
	}
}

// TestAllAppsPage: the list with the line of the boxes not all shown, and
// what is said in place of the rows, together. With no box's list read
// there is no line; a box with a row is in none, however old its list.
func TestAllAppsPage(t *testing.T) {
	t.Parallel()
	const (
		asking = "asking every box for the apps you may view…"
		other  = "no app to show"
	)
	blog := summed(t, "blog", oneStateOf(t, "running"))
	box := func(host string, do func(*Session), entries ...wire.AppEntry) *Session {
		s := appsBox(host, entries...)
		if do != nil {
			do(s)
		}
		return s
	}
	unread := func(s *Session) { s.List = nil }
	failed := func(s *Session) { s.List, s.ListErr = nil, rowNoAnswer }
	refused := func(s *Session) { s.List, s.ListErr = nil, &Failure{Kind: FailForbidden, Message: "no"} }
	old := func(s *Session) { s.List.At = rowNow.Add(-66 * time.Second) }
	stopped := func(do func(*Session)) func(*Session) {
		return func(s *Session) { do(s); s.Engine.stopped = SignedOut }
	}
	const dev, prod, www = "dev.example.com", "prod.example.com", "www.example.com"
	for _, c := range []struct {
		name        string
		boxes       []*Session
		line, empty string
		rows        int
	}{
		{"nothing read", []*Session{box(dev, unread), box(prod, unread)}, "", asking, 0},
		{"nothing read, one box stopped", []*Session{box(dev, unread), box(prod, stopped(unread))}, "not all shown: prod signed out · dev not read yet", other, 0},
		{"nothing read, one list failed", []*Session{box(dev, unread), box(prod, failed)}, "not all shown: prod list failed · dev not read yet", other, 0},
		{"one list read and empty, one not read", []*Session{box(dev, nil), box(prod, unread)}, "not all shown: prod not read yet", other, 0},
		{"one box read", []*Session{box(dev, nil, blog), box(prod, unread)}, "not all shown: prod not read yet", "", 1},
		{"one list refused", []*Session{box(dev, nil, blog, summed(t, "shop", oneStateOf(t, "running"))), box(prod, refused)}, "not all shown: prod list refused", "", 2},
		{"an old list of no app", []*Session{box(dev, nil, blog), box(prod, old)}, "not all shown: prod had no app", "", 1},
		{"old lists, and a stopped box with a row", []*Session{box(dev, old, blog), box(prod, stopped(old), blog)}, "", "", 2},
		{"every list read, one empty", []*Session{box(dev, nil, blog), box(prod, nil)}, "", "", 1},
		{"every list empty", []*Session{box(dev, nil), box(prod, nil)}, "", "no box lists an app", 0},
		{"too many to name", []*Session{box(dev, unread), box(prod, stopped(unread)), box(www, refused)}, "not all shown: prod signed out · www list refused · 1 more", other, 0},
	} {
		sts := make([]BoxStatus, len(c.boxes))
		for i, s := range c.boxes {
			sts[i] = s.StatusAt(rowNow)
		}
		v := AllAppsPage(c.boxes, sts, "", 60, oneCell)
		if v.NotAllShown.Text() != c.line || v.Empty.Text() != c.empty || len(v.Rows) != c.rows {
			t.Errorf("%s: the line %q, in place of the rows %q, %d rows; want %q, %q, %d", c.name, v.NotAllShown.Text(), v.Empty.Text(), len(v.Rows), c.line, c.empty, c.rows)
		}
	}
}

// TestAllAppsFilter: which apps each filter keeps, with an app of each own
// mark on a box whose list is fresh and on one whose list is old: by a part
// of the name, and with ! those that have a mark but for the ? of an old
// row. The count of apps gives those left of all. The other counts, the line
// of the boxes not all shown and the columns are as with no filter, where a
// box has no row left too. With no app on any box a filter changes nothing.
func TestAllAppsFilter(t *testing.T) {
	t.Parallel()
	apps := func() []wire.AppEntry {
		return []wire.AppEntry{
			summed(t, "api", oneStateOf(t, "stopped")), summed(t, "blog", oneStateOf(t, "failed")), {Name: "cron", Error: "forbidden"},
			summed(t, "jobs", oneStateOf(t, "deploying")), summed(t, "shop", oneStateOf(t, "running")), summed(t, "wiki-of-the-team", oneStateOf(t, "not deployed")),
		}
	}
	dev, prod, www := appsBox("dev.example.com", apps()...), appsBox("prod.example.com", apps()...), appsBox("www.example.com")
	prod.ListErr, www.List = rowNoAnswer, nil
	solo := appsBox("solo.example.com", summed(t, "only", oneStateOf(t, "running")))
	// Its list is old and each app's summary is known: with no row it would
	// be in the line.
	last := appsBox("last.example.com", summed(t, "db", oneStateOf(t, "running")))
	last.ListErr = rowNoAnswer
	ss := []*Session{dev, prod, www, solo, last}
	const (
		rest = " · 6 need a look · 2 not known · 6 old · worst first"
		line = "not all shown: www not read yet"
	)
	whole := filteredApps(ss, "", 120)
	for _, c := range []struct{ filter, rows, apps string }{
		{"", "✖ api ✖? api ▲ blog ▲? blog ? cron ? cron ⟳ jobs ⟳? jobs ? db only shop ? shop · wiki-of-the-team ·? wiki-of-the-team", "14 apps"},
		{"  ", "✖ api ✖? api ▲ blog ▲? blog ? cron ? cron ⟳ jobs ⟳? jobs ? db only shop ? shop · wiki-of-the-team ·? wiki-of-the-team", "14 apps"},
		{"!", "✖ api ✖? api ▲ blog ▲? blog ? cron ? cron ⟳ jobs ⟳? jobs", "8 of 14 apps"},
		{"!ok", "✖ api ✖? api ▲ blog ▲? blog ? cron ? cron ⟳ jobs ⟳? jobs", "8 of 14 apps"},
		{"!ok blog", "▲ blog ▲? blog", "2 of 14 apps"},
		{"!o", "▲ blog ▲? blog ? cron ? cron ⟳ jobs ⟳? jobs", "6 of 14 apps"},
		{"!shop", "", "0 of 14 apps"},
		{"!wiki", "", "0 of 14 apps"},
		{"shop", "shop ? shop", "2 of 14 apps"},
		{" ho ", "shop ? shop", "2 of 14 apps"},
		{"only", "only", "1 of 14 apps"},
		{"dev", "", "0 of 14 apps"},
		{"Shop", "", "0 of 14 apps"},
	} {
		v := filteredApps(ss, c.filter, 120)
		var rows []string
		for _, r := range v.Rows {
			rows = append(rows, strings.TrimSpace(r.Mark.Text()+" "+r.Cells[AllAppName].Text()))
		}
		empty := ""
		if c.rows == "" {
			empty = "no app matches the filter"
		}
		if got := strings.Join(rows, " "); got != c.rows || v.Empty.Text() != empty {
			t.Errorf("/%s leaves %q and says %q, want %q and %q", c.filter, got, v.Empty.Text(), c.rows, empty)
		}
		if v.Summary.Text() != c.apps+rest || v.NotAllShown.Text() != line {
			t.Errorf("/%s: the crumb %q and the line %q, want %q and %q", c.filter, v.Summary.Text(), v.NotAllShown.Text(), c.apps+rest, line)
		}
		if !slices.Equal(v.Widths, whole.Widths) {
			t.Errorf("/%s: the columns are %v, with no filter %v", c.filter, v.Widths, whole.Widths)
		}
	}
	if got := filteredApps(ss, "shop", 60).Summary.Text(); got != "2 of 14 apps · 6 need a look · 2 not known · 6 old" {
		t.Errorf("at 60 the crumb is %q", got)
	}
	none := []*Session{appsBox("dev.example.com"), appsBox("prod.example.com")}
	if v := filteredApps(none, "shop", 120); v.Empty.Text() != "no box lists an app" || v.Summary != nil {
		t.Errorf("no app on any box: %q, the crumb %q", v.Empty.Text(), v.Summary.Text())
	}
}

// TestListRefused: a last read of the list answered 403 or 404, and no
// other, with a list held and with none.
func TestListRefused(t *testing.T) {
	t.Parallel()
	for kind := FailNoAnswer; kind <= FailBusy; kind++ {
		for _, held := range []bool{false, true} {
			s := appsBox("dev.example.com")
			if !held {
				s.List = nil
			}
			s.ListErr = &Failure{Kind: kind, Message: "a failure"}
			if got, want := s.ListRefused(), kind == FailForbidden || kind == FailNotFound; got != want {
				t.Errorf("failure %d, a list held %v: %v", kind, held, got)
			}
		}
	}
	if appsBox("dev.example.com").ListRefused() {
		t.Error("a list that answered is refused")
	}
}

// drawnApps is the list as a screen draws it: the headings, then each row,
// its mark in two cells, a cell between two columns.
func drawnApps(v AllView) string {
	var b strings.Builder
	line := func(mark string, cell func(int) string) {
		t := pad(mark, 2)
		for c, w := range v.Widths {
			if w > 0 {
				t += " " + pad(cell(c), w)
			}
		}
		b.WriteString(strings.TrimRight(t, " ") + "\n")
	}
	line("", func(c int) string { return v.Heads[c] })
	for _, r := range v.Rows {
		line(r.Mark.Text(), func(c int) string { return r.Cells[c].Text() })
	}
	return b.String()
}

// TestAllAppsFrames: frames of the spec, the rows and the headings: one
// app on two boxes at 60 columns, fresh rows beside a stopped box.s at 80,
// and long names at 60, 100 and 120.
func TestAllAppsFrames(t *testing.T) {
	t.Parallel()
	at := func(ago time.Duration) []byte { return []byte(`"` + rowNow.Add(-ago).Format(time.RFC3339) + `"`) }
	st := func(version, status, phase string, ago time.Duration) wire.Status {
		return wire.Status{Phase: "idle", Running: true, CurrentVersion: version, Deploys: []wire.DeploySummary{{Version: version, Status: status, Phase: phase, FinishedAt: at(ago)}}}
	}
	aged := func(age time.Duration, ss ...*Session) []*Session {
		for _, s := range ss {
			s.List.At = rowNow.Add(-age)
		}
		return ss
	}
	const min, hour = time.Minute, time.Hour
	two := aged(20*time.Second,
		appsBox("dev.example.com", summed(t, "api", st("4c2d9e7b1a05", "succeeded", "", 3*hour)), summed(t, "blog", st("d1e2f3a4b5c6", "succeeded", "", 20*min)), summed(t, "shop", st("e9a0b3f2c118", "succeeded", "", hour))),
		appsBox("prod.example.com", summed(t, "api", st("4c2d9e7b1a05", "succeeded", "", 48*hour)), summed(t, "blog", st("7c1e55d0a913", "succeeded", "", 2*hour)), summed(t, "shop", st("7c1e55d0a913", "failed", "soaking", 12*min))))

	stopped, soaking := st("v1", "succeeded", "", 3*hour), st("v1", "succeeded", "", 3*hour)
	stopped.Running, soaking.Phase, soaking.Deploying = false, "soaking", &wire.DeployInFlight{Version: "v2"}
	order := aged(10*time.Second,
		appsBox("dev.example.com", summed(t, "api", st("v1", "succeeded", "", 3*hour)), summed(t, "jobs", soaking)),
		appsBox("prod.example.com", summed(t, "api", stopped), summed(t, "blog", st("v1", "succeeded", "", 2*hour)), summed(t, "jobs", soaking), wire.AppEntry{Name: "shop", Error: "forbidden"}))
	order[1].Engine.stopped = SignedOut

	primary, standby := st("2026-12-01T10-22-31Z-7c1e55d0a913", "failed", "soaking", 12*min), st("", "failed", "soaking", 318*24*hour)
	primary.Phase, primary.Deploying = "pre_start_migrations", &wire.DeployInFlight{Version: "2026-12-02T10-22-31Z-7c1e55d0a913"}
	standby.Running = false
	var long []*Session
	for _, h := range allLongHosts[:3] {
		long = append(long, appsBox(h, summed(t, "invoice-renderer-worker-europe-primary", primary), summed(t, "invoice-renderer-worker-europe-standby", standby)))
	}
	long = aged(20*time.Second, append(long, appsBox(allLongHosts[3], summed(t, "blog", st("v1", "succeeded", "", 3*hour))))...)

	for _, c := range []struct {
		name  string
		ss    []*Session
		width int
		crumb string
		want  string
	}{
		{"one app on two boxes", two, 60, "6 apps · 1 needs a look · worst first", `
   BOX  NAME STATE   VERSION      LAST DEPLOY            AGE
▲  prod shop running 7c1e55d0a913 failed    12m  soaking 20s
   dev  api  running 4c2d9e7b1a05 succeeded 3h           20s
   prod api  running 4c2d9e7b1a05 succeeded 2d           20s
   dev  blog running d1e2f3a4b5c6 succeeded 20m          20s
   prod blog running 7c1e55d0a913 succeeded 2h           20s
   dev  shop running e9a0b3f2c118 succeeded 1h           20s
`},
		{"order with old rows", order, 80, "6 apps · 3 need a look · 1 not known · 3 old · worst first", `
   BOX              NAME STATE     VERSION LAST DEPLOY  AGE
✖? prod.example.com api  stopped?  v1      succeeded 3h 10s
?  prod.example.com shop not known -       -            -
⟳  dev.example.com  jobs soaking   → v2    succeeded 3h 10s
⟳? prod.example.com jobs soaking?  → v2    succeeded 3h 10s
   dev.example.com  api  running   v1      succeeded 3h 10s
?  prod.example.com blog running?  v1      succeeded 2h 10s
`},
		{"long names", long, 60, "7 apps · 6 need a look · worst first", `
   BOX                     NAME                 STATE
▲  customer-por…staging    invoice-rend…standby not deployed
▲  customer-porta…oduction invoice-rend…standby not deployed
▲  customer-porta…oduction invoice-rend…standby not deployed
⟳  customer-por…staging    invoice-rend…primary pre_start_m…
⟳  customer-porta…oduction invoice-rend…primary pre_start_m…
⟳  customer-porta…oduction invoice-rend…primary pre_start_m…
   dev                     blog                 running
`},
		{"long names", long, 100, "7 apps · 6 need a look · worst first", `
   BOX                           NAME                                   STATE
▲  customer-portal-eu-staging    invoice-renderer-worker-europe-standby not deployed
▲  customer-portal-eu-production invoice-renderer-worker-europe-standby not deployed
▲  customer-portal-us-production invoice-renderer-worker-europe-standby not deployed
⟳  customer-portal-eu-staging    invoice-renderer-worker-europe-primary pre_start_m…
⟳  customer-portal-eu-production invoice-renderer-worker-europe-primary pre_start_m…
⟳  customer-portal-us-production invoice-renderer-worker-europe-primary pre_start_m…
   dev                           blog                                   running
`},
		{"long names", long, 120, "7 apps · 6 need a look · worst first", `
   BOX                           NAME                                   STATE        VERSION        LAST DEPLOY      AGE
▲  customer-portal-eu-staging    invoice-renderer-worker-europe-standby not deployed -              failed    318d … 20s
▲  customer-portal-eu-production invoice-renderer-worker-europe-standby not deployed -              failed    318d … 20s
▲  customer-portal-us-production invoice-renderer-worker-europe-standby not deployed -              failed    318d … 20s
⟳  customer-portal-eu-staging    invoice-renderer-worker-europe-primary pre_start_m… → 2026-12-02T… failed    12m  … 20s
⟳  customer-portal-eu-production invoice-renderer-worker-europe-primary pre_start_m… → 2026-12-02T… failed    12m  … 20s
⟳  customer-portal-us-production invoice-renderer-worker-europe-primary pre_start_m… → 2026-12-02T… failed    12m  … 20s
   dev                           blog                                   running      v1             succeeded 3h     20s
`},
	} {
		v := allApps(c.ss, false, c.width)
		if got := "\n" + drawnApps(v); got != c.want {
			t.Errorf("%s at %d:%s\nwant:%s", c.name, c.width, got, c.want)
		}
		if got := v.Summary.Text(); got != c.crumb {
			t.Errorf("%s at %d: the crumb is %q, want %q", c.name, c.width, got, c.crumb)
		}
	}
}
