package model

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/smallhoursorg/motel/client/internal/termtext"
	"github.com/smallhoursorg/motel/liveswap/wire"
)

// The apps rows, their strip reasons, the summary and the all-well line
// over the status read's states: each on one row, and on rows of mixed
// states, at every width from 60 to 120.

var rowNow = time.Date(2026, 11, 15, 14, 12, 40, 0, time.UTC)

var (
	rowNoAnswer = &Failure{Kind: FailNoAnswer, Message: "deploy.example.com did not answer"}
	rowDeclined = &Failure{Kind: FailThis, Message: "deploy.example.com answered 409"}
)

// rowFacts is what the session holds of an app's status for each read
// state at rowNow, its answer (when one is held) the status st: an
// answer 12 s old, or an hour old (stale: past four intervals).
//
//exhaustive:enforce
var rowFacts = map[Read]func(st wire.Status) *appData{
	ReadNotFound: func(wire.Status) *appData {
		return &appData{err: &Failure{Kind: FailNotFound, Message: "deploy.example.com answered 404"}, errAt: rowNow.Add(-12 * time.Second)}
	},
	ReadRefused: func(wire.Status) *appData {
		return &appData{err: &Failure{Kind: FailForbidden, Message: "deploy.example.com answered 403"}, errAt: rowNow.Add(-12 * time.Second)}
	},
	ReadFailedStale:   func(wire.Status) *appData { return &appData{err: rowNoAnswer, errAt: rowNow.Add(-time.Hour)} },
	ReadFailedFirst:   func(wire.Status) *appData { return &appData{err: rowNoAnswer, errAt: rowNow.Add(-12 * time.Second)} },
	ReadAsking:        func(wire.Status) *appData { return nil },
	ReadStaleDeclined: func(st wire.Status) *appData { return heldRow(st, time.Hour, rowDeclined) },
	ReadDeclined:      func(st wire.Status) *appData { return heldRow(st, 12*time.Second, rowDeclined) },
	ReadStaleFailing:  func(st wire.Status) *appData { return heldRow(st, time.Hour, rowNoAnswer) },
	ReadFailing:       func(st wire.Status) *appData { return heldRow(st, 12*time.Second, rowNoAnswer) },
	ReadStale:         func(st wire.Status) *appData { return heldRow(st, time.Hour, nil) },
	ReadFresh:         func(st wire.Status) *appData { return heldRow(st, 12*time.Second, nil) },
}

func heldRow(st wire.Status, age time.Duration, err error) *appData {
	a := &appData{st: &Got[wire.Status]{V: st, At: rowNow.Add(-age)}, err: err}
	if err != nil {
		a.errAt = rowNow
	}
	return a
}

// rowWords are the app's own states, from its answer: running, one
// with a reason in the strip, one not deployed, one in flight under a
// phase of 12 cells.
var rowWords = map[string]wire.Status{
	"running":      {Phase: "idle", CurrentVersion: "7c1e55d0a913", Running: true},
	"stopped":      {Phase: "idle", CurrentVersion: "7c1e55d0a913"},
	"not deployed": {Phase: "idle"},
	"activatingxy": {Phase: "activatingxy", CurrentVersion: "7c1e55d0a913", Running: true},
}

// app is one row's facts: its name, read state and the app's word.
type rowApp struct {
	name, word string
	read       Read
}

// rowSession is a session whose apps list holds apps, each with its
// facts, checked to give its read state.
func rowSession(t *testing.T, apps []rowApp) *Session {
	t.Helper()
	s := &Session{Host: "deploy.example.com", Engine: NewEngine(rowNow), apps: map[string]*appData{}}
	var list wire.Apps
	for _, a := range apps {
		list.Apps = append(list.Apps, wire.AppEntry{Name: a.name})
		if d := rowFacts[a.read](rowWords[a.word]); d != nil {
			s.apps[a.name] = d
		}
	}
	s.List = &Got[wire.Apps]{V: list, At: rowNow}
	for _, a := range apps {
		if got := s.ReadOf(Job{Kind: KStatus, App: a.name}, rowNow).State; got != a.read {
			t.Fatalf("%s's facts read as %d, want %d", a.name, got, a.read)
		}
	}
	return s
}

// TestRowCells: each read state's row, written out word for word, beside
// a running app and a stopped one (which has a reason): the mark,
// STATE, AGE, the dimming and the strip's line.
func TestRowCells(t *testing.T) {
	const why = "cannot tell: "
	for _, c := range []struct {
		read                   Read
		word, mark, state, age string
		dim                    bool
		strip                  string
	}{
		{ReadNotFound, "running", "?", "unknown", "12s", false, "? blog         " + why + "deploy.example.com answered 404"},
		{ReadRefused, "running", "·", "no access", "12s", false, ""},
		{ReadFailedStale, "running", "?", "unknown · stale", "stale", true, "? blog         1h old, stale: " + why + rowNoAnswer.Message},
		{ReadFailedFirst, "running", "?", "unknown", "12s", false, "? blog         " + why + rowNoAnswer.Message},
		{ReadAsking, "running", " ", "asking…", "", false, ""},
		{ReadStaleDeclined, "running", "?", "unknown · stale", "stale", true, "? blog         1h old, stale: " + why + rowDeclined.Message},
		{ReadDeclined, "running", "?", "unknown", "12s", false, "? blog         " + why + rowDeclined.Message},
		{ReadStaleFailing, "running", " ", "running · stale", "stale", true, ""},
		{ReadFailing, "running", " ", "running · failed", "12s", false, ""},
		{ReadStale, "running", " ", "running · stale", "stale", true, ""},
		{ReadFresh, "running", " ", "running", "12s", false, ""},
		{ReadStaleFailing, "stopped", "✖", "stopped · stale", "stale", true, "✖ blog         1h old, stale: stopped: 7c1e55d0a913 is not running"},
		{ReadFailing, "stopped", "✖", "stopped · failed", "12s", false, "✖ blog         12s old, failed: stopped: 7c1e55d0a913 is not running"},
		{ReadStale, "stopped", "✖", "stopped · stale", "stale", true, "✖ blog         1h old, stale: stopped: 7c1e55d0a913 is not running"},
		{ReadFresh, "stopped", "✖", "stopped", "12s", false, "✖ blog         stopped: 7c1e55d0a913 is not running"},
		{ReadFailing, "not deployed", "·", "not deployed · failed", "12s", false, ""},
	} {
		s := rowSession(t, []rowApp{{"blog", c.word, c.read}})
		v := s.AppsView(rowNow, "", 1, 0, nil)
		r := v.Rows[0]
		strip := ""
		if len(v.Strip) > 0 {
			strip = v.Strip[0].Text()
		}
		got := []any{r.Mark.Glyph(), r.Cells[ColState].String(), r.Cells[ColAge].String(), r.Stale, strip}
		if want := []any{c.mark, c.state, c.age, c.dim, c.strip}; fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%d, %s:\n got %q\nwant %q", c.read, c.word, got, want)
		}
	}
}

// walkRows is the rows the walk lays: each read state on one row beside
// each word, the eleven states on one list, and lists of mixed states
// and words drawn at random (seeded), up to 150 rows, so that counts
// run from one digit to three.
func walkRows() [][]rowApp {
	var out [][]rowApp
	words := slices.Sorted(maps.Keys(rowWords))
	all := []rowApp{}
	for st := range rowFacts {
		for _, w := range words {
			out = append(out, []rowApp{{"blog", w, st}})
		}
		all = append(all, rowApp{"app-" + strconv.Itoa(int(st)), words[int(st)%len(words)], st})
	}
	out = append(out, all)
	r := rand.New(rand.NewPCG(7, 7))
	for range 40 {
		var apps []rowApp
		n := []int{2, 5, 12, 150}[r.IntN(4)]
		states := []Read{Read(r.IntN(int(ReadFresh) + 1)), Read(r.IntN(int(ReadFresh) + 1)), ReadFresh}
		for i := range n {
			apps = append(apps, rowApp{fmt.Sprintf("app-%03d", i), words[r.IntN(len(words))], states[r.IntN(len(states))]})
		}
		out = append(out, apps)
	}
	return out
}

// TestRowsWalk: on every list of walkRows, with no filter, one that
// shows every row or none, and one that shows some, at every width
// from 60 to 120, the rows, their strip reasons, the summary and the
// all-well line hold these properties: the table, the summary and the
// all-well rows fit (the screen cuts a strip reason), every state word
// and count is whole, a row's token is the same in
// STATE, its strip reason and the summary's count, and nothing says all
// is well without a fresh answer to prove it, or the token beside it.
func TestRowsWalk(t *testing.T) {
	for _, apps := range walkRows() {
		s := rowSession(t, apps)
		for _, filter := range []string{"", "app", "app-00"} {
			for width := 60; width <= 120; width++ {
				v := s.AppsView(rowNow, filter, 0, width, oneCell)
				checkRows(t, apps, v, filter, width)
			}
		}
	}
}

func checkRows(t *testing.T, apps []rowApp, v AppsView, filter string, width int) {
	t.Helper()
	at := fmt.Sprintf("%d rows, filter %q, at %d", len(apps), filter, width)
	tokens := map[string]int{}
	fresh, refused, shown := 0, 0, 0
	reads := map[string]Read{}
	for _, a := range apps {
		reads[a.name] = a.read
		tokens[rowTokens[a.read].Token]++
		switch a.read {
		case ReadFresh:
			fresh++
		case ReadRefused:
			refused++
		}
		if strings.Contains(a.name, filter) {
			shown++
		}
	}
	every := fresh == len(apps)
	// None needing a look is proved by every row settled, fresh or
	// refused, and one at least fresh.
	settled := fresh+refused == len(apps) && fresh > 0
	if len(v.Rows) != shown {
		t.Errorf("%s: %d rows shown, want %d", at, len(v.Rows), shown)
	}
	laid := 2
	for c, w := range v.Widths {
		if w > 0 {
			laid += w + 1
			for _, r := range v.Rows {
				if oneCell(r.Cells[c]) > w {
					t.Errorf("%s: %s's %s %q is wider than its %d cells", at, r.Name, ColHeads[c], r.Cells[c], w)
				}
			}
		}
	}
	if laid-1 > width {
		t.Errorf("%s: the table is laid in %d cells", at, laid-1)
	}
	strips := map[string]string{}
	for _, l := range v.Strip {
		strips[strings.TrimSpace(l[1].T.String())] = l.Text()
	}
	for _, r := range v.Rows {
		read := reads[r.Name]
		tok := rowTokens[read].Token
		state := r.Cells[ColState].String()
		// Same words: the token in STATE, and leading the strip reason.
		if tok != "" && !strings.HasSuffix(state, " · "+tok) && !strings.HasSuffix(state, " · "+tok+" · "+r.age) {
			t.Errorf("%s: %s (%d) says %q, without %q", at, r.Name, read, state, tok)
		}
		if l, ok := strips[shownName(v, r.Name)]; ok && tok != "" && !strings.Contains(l, " old, "+tok+": ") {
			t.Errorf("%s: %s's reason %q does not say %q", at, r.Name, l, tok)
		}
		// No ok without proof: running only fresh, or with its token.
		if strings.HasPrefix(state, "running") && read != ReadFresh && tok == "" {
			t.Errorf("%s: %s (%d) says %q", at, r.Name, read, state)
		}
		if strings.HasSuffix(state, "…") && state != "asking…" {
			t.Errorf("%s: %s's STATE is cut: %q", at, r.Name, state)
		}
	}
	sum := v.Summary.Text()
	if oneCell(v.Summary[0].T) > width-1 {
		t.Errorf("%s: the summary %q is %d cells", at, sum, oneCell(v.Summary[0].T))
	}
	c := v.Counts
	if c.Stale != tokens["stale"] || c.Failed != tokens["failed"] || c.All != len(apps) || c.Settled != fresh+refused || c.Refused != refused || c.Shown != shown {
		t.Errorf("%s: counts %+v, tokens %v, %d fresh, %d refused, %d shown", at, c, tokens, fresh, refused, shown)
	}
	for _, k := range []struct {
		n    int
		word string
	}{{c.Asking, "asking"}, {c.Stale, "stale"}, {c.Failed, "failed"}} {
		if said := strings.Contains(sum, " · "+strconv.Itoa(k.n)+" "+k.word); said != (k.n > 0) {
			t.Errorf("%s: the summary %q, with %d %s", at, sum, k.n, k.word)
		}
	}
	if c.Need > 0 && !strings.Contains(sum, " · "+strconv.Itoa(c.Need)+" ") {
		t.Errorf("%s: the summary %q, with %d needing a look", at, sum, c.Need)
	}
	if (strings.Contains(sum, " · 0 need") || strings.Contains(sum, " · 0 look")) != (c.Need == 0 && settled) {
		t.Errorf("%s: the summary %q, every row settled and one fresh: %v", at, sum, settled)
	}
	if filter != "" && !strings.HasPrefix(sum, strconv.Itoa(c.Shown)+" of ") && !strings.HasPrefix(sum, strconv.Itoa(c.Shown)+"/") {
		t.Errorf("%s: the summary %q does not count the %d shown", at, sum, c.Shown)
	}
	if !strings.HasPrefix(sum, strconv.Itoa(c.All)) && !strings.HasPrefix(sum, strconv.Itoa(c.Shown)) {
		t.Errorf("%s: the summary %q does not begin with its count", at, sum)
	}
	well := linesOf(v.AllWell)
	if (v.AllWell != nil) != (c.Need == 0) {
		t.Errorf("%s: all-well %q with %d needing a look", at, well, c.Need)
	}
	for _, l := range v.AllWell {
		if oneCell(termtext.From(l.Text())) > width {
			t.Errorf("%s: the all-well line %q is wider than %d", at, l.Text(), width)
		}
	}
	if (strings.Contains(well, "apps running") || strings.Contains(well, "app running")) && !every {
		t.Errorf("%s: %q, not every row fresh", at, well)
	}
	if strings.Contains(well, "nothing needs a look") {
		for _, k := range []struct {
			n      int
			clause string
		}{{c.Stale, " stale"}, {c.Failed, "the last read failed for " + strconv.Itoa(c.Failed) + " of "}, {tokens[""] - fresh - c.Asking, " not deployed or not yours to view"}} {
			if k.n > 0 && !strings.Contains(well, k.clause) {
				t.Errorf("%s: %q without %q", at, well, k.clause)
			}
		}
		if c.Asking > 0 {
			t.Errorf("%s: %q while %d rows ask", at, well, c.Asking)
		}
		if fresh == 0 && c.Stale+c.Failed == 0 {
			t.Errorf("%s: %q, with no row fresh and no token", at, well)
		}
	}
	if c.Failed > 0 && v.AllWell != nil && !strings.Contains(well, "the last read failed for "+strconv.Itoa(c.Failed)+" of") {
		t.Errorf("%s: %q, with %d failed", at, well, c.Failed)
	}
}

// shownName is the name as the strip shows it, cut to its column.
func shownName(v AppsView, name string) string {
	for _, r := range v.Rows {
		if r.Name == name {
			return r.Cells[ColName].String()
		}
	}
	return name
}

func linesOf(ls []Line) string {
	var out []string
	for _, l := range ls {
		out = append(out, l.Text())
	}
	return strings.Join(out, "\n")
}

// TestSummaryForms: the summary's four forms, longest first, with and
// without a filter, for counts of one to three digits, at every width
// from 60 to 120: the first that fits, whole.
func TestSummaryForms(t *testing.T) {
	for _, c := range []struct {
		c        AppsCounts
		filtered bool
		forms    []string
	}{
		{AppsCounts{Shown: 2, All: 12, Need: 1, Asking: 1, Stale: 1, Failed: 1}, true, []string{
			"2 of 12 apps · 1 needs a look · 1 asking · 1 stale · 1 failed · by attention",
			"2 of 12 apps · 1 needs a look · 1 asking · 1 stale · 1 failed",
			"2/12 apps · 1 needs a look · 1 asking · 1 stale · 1 failed",
			"2/12 · 1 look · 1 asking · 1 stale · 1 failed",
		}},
		{AppsCounts{Shown: 312, All: 400, Need: 120, Asking: 300, Stale: 200, Failed: 100}, true, []string{
			"312 of 400 apps · 120 need a look · 300 asking · 200 stale · 100 failed · by attention",
			"312 of 400 apps · 120 need a look · 300 asking · 200 stale · 100 failed",
			"312/400 apps · 120 need a look · 300 asking · 200 stale · 100 failed",
			"312/400 · 120 look · 300 asking · 200 stale · 100 failed",
		}},
		{AppsCounts{Shown: 4, All: 4, Asking: 2}, false, []string{
			"4 apps · 2 asking · by attention",
		}},
		{AppsCounts{Shown: 4, All: 4, Settled: 4}, false, []string{
			"4 apps · 0 need a look · by attention",
		}},
		{AppsCounts{Shown: 4, All: 4, Settled: 4, Refused: 1}, false, []string{
			"4 apps · 0 need a look · by attention",
		}},
		{AppsCounts{Shown: 4, All: 4, Settled: 4, Refused: 4}, false, []string{
			"4 apps · by attention",
		}},
		{AppsCounts{Shown: 4, All: 4, Settled: 3, Failed: 1}, false, []string{
			"4 apps · 1 failed · by attention",
		}},
		{AppsCounts{Shown: 999, All: 999, Need: 999, Asking: 999, Stale: 999, Failed: 999}, false, []string{
			"999 apps · 999 need a look · 999 asking · 999 stale · 999 failed · by attention",
			"999 apps · 999 need a look · 999 asking · 999 stale · 999 failed",
			"999 apps · 999 need a look · 999 asking · 999 stale · 999 failed",
			"999 · 999 look · 999 asking · 999 stale · 999 failed",
		}},
	} {
		for room := 59; room <= 119; room++ {
			want := c.forms[len(c.forms)-1]
			for _, f := range c.forms {
				if oneCell(termtext.From(f)) <= room {
					want = f
					break
				}
			}
			if got := c.c.summary("attention", c.filtered, room, oneCell).Text(); got != want {
				t.Errorf("%+v in %d: %q, want %q", c.c, room, got, want)
			}
		}
	}
}

// TestAllWellLaid: the all-well line's clauses, together while they fit
// the width, else one a line.
func TestAllWellLaid(t *testing.T) {
	c := AppsCounts{Shown: 5, All: 5, Settled: 3, Stale: 1, Failed: 1}
	together := "nothing needs a look; 1 of 5 apps is not deployed or not yours to view; 1 of 5 apps is stale; the last read failed for 1 of 5 apps"
	if got := linesOf(c.allWell(1, oneCell(termtext.From(together)), oneCell)); got != together {
		t.Errorf("at its width: %q", got)
	}
	want := "nothing needs a look;\n1 of 5 apps is not deployed or not yours to view;\n1 of 5 apps is stale;\nthe last read failed for 1 of 5 apps"
	if got := linesOf(c.allWell(1, 60, oneCell)); got != want {
		t.Errorf("at 60: %q", got)
	}
	if got := linesOf((AppsCounts{Shown: 4, All: 4, Settled: 3, Failed: 1}).allWell(0, 60, oneCell)); got != "nothing needs a look; the last read failed for 1 of 4 apps" {
		t.Errorf("V26 at 60: %q", got)
	}
}

// TestStateLine: a failed row's STATE, as laid with or without its age,
// has its token alone in the warning's class; another row's is one
// segment.
func TestStateLine(t *testing.T) {
	for _, c := range []struct {
		state, token string
		want         []string
	}{
		{"running · failed", "failed", []string{"running · ", "failed", ""}},
		{"activatingxy · failed · 12s", "failed", []string{"activatingxy · ", "failed", " · 12s"}},
		// A box's phase word that holds the token: the client's, the
		// last, is the one coloured.
		{"a · failed · failed", "failed", []string{"a · failed · ", "failed", ""}},
		{"running · stale", "stale", []string{"running · stale"}},
		{"running · 12s", "", []string{"running · 12s"}},
	} {
		r := AppRow{Token: c.token}
		r.Cells[ColState] = termtext.From(c.state)
		var got []string
		for _, s := range r.StateLine() {
			got = append(got, s.T.String())
			if (s.C == Warn) != (s.T.String() == "failed") {
				t.Errorf("%q: %q in class %d", c.state, s.T.String(), s.C)
			}
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%q: %q, want %q", c.state, got, c.want)
		}
	}
}

// TestZeroNeedBesideRefused: a row refused (no access) is settled, so
// beside fresh rows the crumb and the strip say none needs a look; a
// list of refused rows only never says it.
func TestZeroNeedBesideRefused(t *testing.T) {
	for _, c := range []struct {
		reads      []Read
		want, well string
	}{
		{[]Read{ReadRefused, ReadFresh, ReadFresh}, "3 apps · 0 need a look · by attention",
			"nothing needs a look; 1 of 3 apps is not deployed or not yours to view"},
		{[]Read{ReadRefused, ReadRefused, ReadFresh}, "3 apps · 0 need a look · by attention",
			"nothing needs a look; 2 of 3 apps are not deployed or not yours to view"},
		{[]Read{ReadRefused, ReadRefused}, "2 apps · by attention", "2 of 2 apps are not deployed or not yours to view"},
	} {
		var apps []rowApp
		for i, r := range c.reads {
			apps = append(apps, rowApp{"app-" + strconv.Itoa(i), "running", r})
		}
		v := rowSession(t, apps).AppsView(rowNow, "", 0, 0, nil)
		if got := v.Summary.Text(); got != c.want {
			t.Errorf("%v: %q, want %q", c.reads, got, c.want)
		}
		if got := linesOf(v.AllWell); got != c.well {
			t.Errorf("%v: the strip says %q, want %q", c.reads, got, c.well)
		}
	}
}

// TestAllWellCombinations: the all-well line for four apps, one each of
// asking, stale, failed and not deployed, in every combination, at 80
// columns (rows joined by |): the asking clause or nothing needs a
// look with the not-deployed clause, then the stale clause, then the
// failed one.
func TestAllWellCombinations(t *testing.T) {
	const (
		nothing = "nothing needs a look"
		asking  = "asking the box for 1 of 4 apps…"
		idle    = "1 of 4 apps is not deployed or not yours to view"
		stale   = "1 of 4 apps is stale"
		failed  = "the last read failed for 1 of 4 apps"
	)
	for _, c := range []struct {
		asking, stale, failed, notRunning int
		want                              string
	}{
		{0, 0, 0, 0, "all 4 apps running; every newest deploy succeeded"},
		{0, 0, 0, 1, nothing + "; " + idle},
		{0, 0, 1, 0, nothing + "; " + failed},
		{0, 0, 1, 1, nothing + ";|" + idle + ";|" + failed},
		{0, 1, 0, 0, nothing + "; " + stale},
		{0, 1, 0, 1, nothing + ";|" + idle + ";|" + stale},
		{0, 1, 1, 0, nothing + "; " + stale + "; " + failed},
		{0, 1, 1, 1, nothing + ";|" + idle + ";|" + stale + ";|" + failed},
		{1, 0, 0, 0, asking},
		{1, 0, 0, 1, asking},
		{1, 0, 1, 0, asking + "; " + failed},
		{1, 0, 1, 1, asking + "; " + failed},
		{1, 1, 0, 0, asking + "; " + stale},
		{1, 1, 0, 1, asking + "; " + stale},
		{1, 1, 1, 0, asking + ";|" + stale + ";|" + failed},
		{1, 1, 1, 1, asking + ";|" + stale + ";|" + failed},
	} {
		n := AppsCounts{Shown: 4, All: 4, Asking: c.asking, Stale: c.stale, Failed: c.failed, Settled: 4 - c.asking - c.stale - c.failed}
		if got := strings.ReplaceAll(linesOf(n.allWell(c.notRunning, 80, oneCell)), "\n", "|"); got != c.want {
			t.Errorf("%+v, %d not deployed: %q, want %q", n, c.notRunning, got, c.want)
		}
	}
}
