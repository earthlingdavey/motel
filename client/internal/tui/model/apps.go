package model

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/smallhoursorg/motel/client/internal/termtext"
	"github.com/smallhoursorg/motel/liveswap/wire"
)

// The apps table's columns; appsSteps is the order they give way in.
const (
	ColName = iota
	ColState
	ColVersion
	ColLast
	ColMem
	ColOfCap
	Col5xx
	ColP95
	ColAge
	NCols
)

// ColHeads are the columns' headings.
var ColHeads = [NCols]string{"NAME", "STATE", "VERSION", "LAST DEPLOY", "MEM", "OF CAP", "5xx", "P95", "AGE"}

// AppRow is one app on the apps screen. Its state is the box's facts
// only: the client judges nothing the box does not (no threshold of
// its own on memory or latency).
type AppRow struct {
	// Name is the app, a token of the box's app grammar.
	Name  string
	Mark  Mark
	Cells [NCols]termtext.Text
	// StateAged is STATE with the row's age after it ("running · 12s"),
	// for a screen too narrow for AGE; a stale row's STATE says stale
	// already, and a row not yet answered has no age.
	StateAged termtext.Text
	Stale     bool
	// Token is what STATE says after its word: stale, failed (rowTokens),
	// "status refused", or none.
	Token string
	// Why is the "needs a look" line, empty when the row needs none.
	Why Line
	// Failed is the newest deploy's version when it failed.
	Failed string
	// state is STATE's word before a stale row's suffix: what the
	// strip counts by. age is how old the answer it is from is, the list's
	// or the status's, and old that answer's token: stale, failed or none.
	// AGE is the status's age, which its numbers go by, or the list's with
	// no status held; "stale" when either is. read is the status read's
	// state, ReadFresh for a row by the list.
	state string
	age   string
	read  Read
	old   string
	mem   float64
	share float64
	// moving is that STATE says a deploy in flight (inFlight's word)
	// where it would say running, or not deployed.
	moving bool
}

// StateLine is the row's STATE as laid, its token failed in the
// warning's colour.
func (r AppRow) StateLine() Line {
	t := r.Cells[ColState].String()
	i := strings.LastIndex(t, " · failed")
	if r.Token != "failed" || i < 0 {
		return Line{{T: r.Cells[ColState]}}
	}
	return Line{{T: termtext.From(t[:i+len(" · ")])}, ownC("failed", Warn), {T: termtext.From(t[i+len(" · failed"):])}}
}

// inFlight is the word for a deploy in flight, and whether one is: its
// phase, or "deploying" while the box names one ("deploying") whose
// phase is still idle (its upload is being received). An older box,
// which sends no "deploying", says one only by its phase.
func inFlight(st wire.Status) (string, bool) {
	switch {
	case st.Phase != "idle":
		return st.Phase, true
	case st.Deploying != nil:
		return "deploying", true
	}
	return "", false
}

// appOf is what st says of an app: its STATE word ("" for a deploy in
// flight, whose word is inFlight's), its mark, and whether it is the
// newest deploy that failed that gives the mark. A deploy in flight is
// said as one over a failed newest record (the usual next deploy after a
// failure): LAST DEPLOY still says the failure, d still opens it, and
// both marks need a look. It reads only what a summary in the apps list
// holds too (StatusOf, TestMarkReadsTheSummary), so an app's row and the
// list's count of the apps that need a look (LookAt) mark it alike.
func appOf(st wire.Status) (state string, m Mark, failed bool) {
	_, flying := inFlight(st)
	watchdog := func(state string) bool { return st.Watchdog != nil && st.Watchdog.State == state }
	switch {
	case st.CurrentVersion == "" && flying:
		// Its first version on its way: no state of a version yet.
		return "", MarkMoving, false
	case st.CurrentVersion == "":
		state, m = "not deployed", MarkNothing
	case watchdog("throttled"):
		return "throttled", MarkBroken, false
	case !st.Running:
		return "stopped", MarkBroken, false
	case watchdog("backoff"):
		return "backoff", MarkLook, false
	case flying:
		return "", MarkMoving, false
	default:
		state, m = "running", MarkNone
	}
	if len(st.Deploys) > 0 && st.Deploys[0].Status == "failed" {
		return state, MarkLook, true
	}
	return state, m, false
}

// StatusOf is the part of an app's status that its summary in the apps
// list holds.
func StatusOf(s wire.AppSummary) wire.Status {
	st := wire.Status{Phase: s.Phase, Running: s.Running, CurrentVersion: s.CurrentVersion, Watchdog: &wire.Watchdog{State: s.Watchdog}}
	if d := s.NewestDeploy; d != nil {
		st.Deploys = []wire.DeploySummary{*d}
	}
	if s.Deploying != "" {
		st.Deploying = &wire.DeployInFlight{Version: s.Deploying}
	}
	return st
}

// one is the newest usable answer about the app of e, its entry in the
// list: its status, with the facts a summary holds taken from e's where
// the list was read after it, which list says. A refusal of the status is
// an answer that leaves none (held), whatever failed after it; a read that
// failed otherwise is no answer. The watchdog's numbers are the status's where it gives the
// state the list does, else none.
func (s *Session) one(e wire.AppEntry) (st wire.Status, held, list bool) {
	at, held, _ := s.answer(Job{Kind: KStatus, App: e.Name})
	if held {
		st = s.apps[e.Name].st.V
	} else if a := s.apps[e.Name]; a != nil {
		at = a.refused
	}
	if e.Summary == nil || e.Error != "" || !s.List.At.After(at) {
		return st, held, false
	}
	of := StatusOf(*e.Summary)
	of.Metrics, of.Caps = st.Metrics, st.Caps
	if w := st.Watchdog; w != nil && w.State == e.Summary.Watchdog {
		of.Watchdog = w
	}
	return of, true, true
}

// Sorts are the apps screen's orders, which s cycles.
var Sorts = []string{"attention", "name", "memory", "5xx"}

// AppsView is the apps screen.
type AppsView struct {
	Rows []AppRow
	// Strip is every row's reason, in the rows' order; AllWell the lines
	// said when none has one. StripLead is how many of each line's
	// segments come before its reason: the mark, the name, and a stale
	// or failed row's age.
	Strip     []Line
	StripLead []int
	AllWell   []Line
	// Summary is the crumb's right side, and Counts its counts.
	Summary Line
	Counts  AppsCounts
	// Empty is said in place of the table when the box lists no app.
	Empty Line
	// ListFailed says, above the strip, how old the list held is and
	// why the last read of it failed; nil while it reads.
	ListFailed Line
	// Widths is each column's width, 0 for one dropped (all 0 for a
	// width of 0, which lays nothing; the headings' with no row to
	// draw); the rows' cells are cut to it.
	Widths [NCols]int
}

// AppsView is the apps screen at now, filtered and sorted, for a screen
// width wide as cells measures it (0: of any width). A filter of "!" or
// "!ok", with or without a name after it, keeps only marked rows.
func (s *Session) AppsView(now time.Time, filter string, sort int, width int, cells Cells) AppsView {
	s.seen(now)
	var v AppsView
	v.Widths = layApps(nil, nil, width, cells)
	switch {
	case s.List == nil && s.ListErr != nil:
		v.Empty = append(Line{own("no apps list: "), Seg{T: Capped(failureText(s.ListErr), 2*LineMax)}}, s.askAgain(now)...)
		return v
	case s.List == nil && s.Engine.Stopped() != Running:
		v.Empty = Line{own("not asking " + s.Host + " for the apps you may view: every read has stopped (above).")}
		return v
	case s.List == nil:
		v.Empty = Line{own("asking " + s.Host + " for the apps you may view…")}
		return v
	}
	if s.ListErr != nil {
		said := "list as of " + hms(s.List.At) + " UTC, " + Ago(now.Sub(s.List.At)) + " ago · "
		if s.Engine.Woke(Job{Kind: KApps}) {
			// From before a wake from sleep (stale), as a crumb says it.
			said += "stale · "
		}
		v.ListFailed = append(Line{ownC(said+"the last read failed: ", Warn),
			Seg{T: Capped(failureText(s.ListErr), 2*LineMax)}}, s.askAgain(now)...)
	}
	names := s.Names()
	if len(names) == 0 {
		v.Empty = Line{own("You may view no app on " + s.Host + ". "), own("Ask the operator for a grant line.")}
		return v
	}
	marked := false
	if rest, ok := strings.CutPrefix(filter, "!"); ok {
		marked, filter = true, strings.TrimPrefix(rest, "ok")
	}
	filter = strings.TrimSpace(filter)
	c, notRunning := &v.Counts, 0
	for i, n := range names {
		r := s.row(s.List.V.Apps[i], now)
		r.StateAged = r.Cells[ColState]
		if age := r.Cells[ColAge].String(); age != "" && !r.Stale {
			r.StateAged = termtext.From(r.Cells[ColState].String() + " · " + age)
		}
		if r.Mark < MarkNone {
			c.Need++
		}
		switch {
		case r.old == "stale":
			c.Stale++
		case r.old == "failed":
			c.Failed++
		case r.read == ReadFresh:
			c.Settled++
		case r.read == ReadRefused:
			c.Settled++
			c.Refused++
		}
		switch {
		case r.state == "not read":
			c.NotRead++
		case r.read == ReadAsking:
			c.Asking++
		case r.state != "running":
			notRunning++
		}
		c.All++
		if marked && r.Mark >= MarkNone || filter != "" && !strings.Contains(n, filter) {
			continue
		}
		v.Rows = append(v.Rows, r)
	}
	v.Widths = layApps(v.Rows, names, width, cells)
	switch Sorts[sort%len(Sorts)] {
	case "attention":
		slices.SortStableFunc(v.Rows, func(a, b AppRow) int { return int(a.Mark) - int(b.Mark) })
	case "memory":
		slices.SortStableFunc(v.Rows, func(a, b AppRow) int { return cmpDesc(a.mem, b.mem) })
	case "5xx":
		slices.SortStableFunc(v.Rows, func(a, b AppRow) int { return cmpDesc(a.share, b.share) })
	}
	for _, r := range v.Rows {
		if len(r.Why) > 0 {
			l := Line{ownC(r.Mark.Glyph()+" ", r.Mark.Class()), own(pad(r.Cells[ColName].String(), 12) + " ")}
			if r.old != "" {
				// Its reason is what the box said last, not known to hold
				// now: said with its age before it, as the title bar says
				// a failed whoami's answer.
				l = append(l, ownC(r.age+" old, "+r.old+": ", Warn))
			}
			v.Strip, v.StripLead = append(v.Strip, append(l, r.Why...)), append(v.StripLead, len(l))
		}
	}
	c.Shown = len(v.Rows)
	v.AllWell = c.allWell(notRunning, width, cells)
	v.Summary = c.summary(Sorts[sort%len(Sorts)], filter != "" || marked, width-1, cells)
	return v
}

// AppsCounts are the apps summary's counts: the rows shown, and of
// every app, all, those that need a look, those of which nothing is
// held, while the reads run (asking) and in a pause or a stop (not read),
// those by an answer stale, or failed (the last read got none), settled
// (fresh, or refused: no access, which is the box's last word on it) and,
// of those, refused.
type AppsCounts struct{ Shown, All, Need, Asking, NotRead, Stale, Failed, Settled, Refused int }

// summary is the crumb's right side: the first of its forms that fits
// in room cells (any, at 0 or less), else the shortest. A count is
// whole or not drawn, and none needing a look is said only when every
// row is settled and one at least is fresh.
func (c AppsCounts) summary(by string, filtered bool, room int, cells Cells) Line {
	long, apps, short := some(c.All, "app"), some(c.All, "app"), strconv.Itoa(c.All)
	if filtered {
		n := strconv.Itoa(c.Shown)
		long, apps, short = n+" of "+long, n+"/"+apps, n+"/"+short
	}
	need, look := "", ""
	if c.Need > 0 || c.Settled == c.All && c.Refused < c.All {
		need, look = " · "+strconv.Itoa(c.Need)+" need a look", " · "+strconv.Itoa(c.Need)+" look"
		if c.Need == 1 {
			need = " · 1 needs a look"
		}
	}
	rest := ""
	for _, k := range []struct {
		n    int
		word string
	}{{c.Asking, "asking"}, {c.NotRead, "not read"}, {c.Stale, "stale"}, {c.Failed, "failed"}} {
		if k.n > 0 {
			rest += " · " + strconv.Itoa(k.n) + " " + k.word
		}
	}
	forms := []string{long + need + rest + " · by " + by, long + need + rest, apps + need + rest, short + look + rest}
	for _, f := range forms {
		if room <= 0 || (Line{own(f)}).Width(cells) <= room {
			return Line{own(f)}
		}
	}
	return Line{own(forms[3])}
}

// allWell is the strip's line when no row has a reason, nil while a row
// needs a look; its clauses, when they do not fit width cells together
// (any, at 0), are laid one a line. A row stale or whose last read
// failed is not known to be as it was: not said to run, nor to need no
// look. That is said by summary's rule, every row settled and one fresh.
func (c AppsCounts) allWell(notRunning, width int, cells Cells) []Line {
	var cl []string
	switch {
	case c.Need > 0:
		return nil
	case c.Asking > 0:
		cl = []string{"asking the box for " + strconv.Itoa(c.Asking) + " of " + some(c.All, "app") + "…"}
	case notRunning == 0 && c.Settled == c.All && c.All == 1:
		return []Line{{own("1 app running; its newest deploy succeeded")}}
	case notRunning == 0 && c.Settled == c.All:
		return []Line{{own("all " + some(c.All, "app") + " running; every newest deploy succeeded")}}
	case c.Refused == c.All:
		cl = []string{ofApps(notRunning, c.All) + " not deployed or not yours to view"}
	case notRunning > 0:
		cl = []string{"nothing needs a look", ofApps(notRunning, c.All) + " not deployed or not yours to view"}
	default:
		cl = []string{"nothing needs a look"}
	}
	if c.Asking == 0 && c.Settled < c.All {
		cl = cl[1:]
	}
	if c.NotRead > 0 {
		cl = append(cl, ofApps(c.NotRead, c.All)+" not read")
	}
	if c.Stale > 0 {
		cl = append(cl, ofApps(c.Stale, c.All)+" stale")
	}
	if c.Failed > 0 {
		cl = append(cl, "the last read failed for "+strconv.Itoa(c.Failed)+" of "+some(c.All, "app"))
	}
	if l := (Line{own(strings.Join(cl, "; "))}); width <= 0 || l.Width(cells) <= width {
		return []Line{l}
	}
	out := make([]Line, len(cl))
	for i, x := range cl {
		if i < len(cl)-1 {
			x += ";"
		}
		out[i] = Line{own(x)}
	}
	return out
}

// appsSteps is the apps table's give-way order: AGE (into STATE, as
// StateAged, when layApps finds room), P95, 5xx, OF CAP and MEM; LAST
// DEPLOY to its result and age (16 cells: 10, an age of up to 5, and
// the cut's mark), then dropped; then VERSION. Only then does NAME shrink below the width at
// which its names differ.
var appsSteps = []Step{{ColAge, true}, {ColP95, true}, {Col5xx, true}, {ColOfCap, true}, {ColMem, true},
	{ColLast, false}, {ColLast, true}, {ColVersion, true}, {ColName, false}}

// layApps lays rows in width cells, after the mark's two, and cuts
// their cells to it: NAME by ShownNames over every name at its width,
// so the strip and a filtered table show a name alike. When AGE goes,
// STATE takes each row's age only if the columns no step drops at 60
// (NAME at its floor, STATE so widened, VERSION) fit, and the row so
// laid still shows VERSION and as many names apart as without the age:
// VERSION gives way before NAME narrows, so fitting beside NAME at its
// floor does not keep it. Otherwise the age goes with AGE. A width of
// 0 lays nothing.
func layApps(rows []AppRow, names []string, width int, cells Cells) (w [NCols]int) {
	shown := ShownNames(names, 63)
	for i := range rows {
		rows[i].Cells[ColName] = termtext.From(shown[rows[i].Name])
	}
	if width <= 0 {
		return w
	}
	// tab is the rows' cells, STATE aged where AGE is to go, each number of a
	// stale row signed ? then. After them it has each row once more as wide as
	// it is when stale, for the widths alone: so no column comes or goes as a
	// status turns stale.
	tab := func(aged bool) [][]termtext.Text {
		t := make([][]termtext.Text, len(rows))
		for i, r := range rows {
			t[i] = append([]termtext.Text(nil), r.Cells[:]...)
			r.Cells[ColAge] = termtext.From("stale")
			if aged {
				t[i][ColState] = r.StateAged
				// Stale takes the place of failed, or leaves it with no age.
				fresh, stale := strings.TrimSuffix(r.Cells[ColState].String(), " · stale")+" · 59s", r.state+" · stale"
				r.Cells[ColState] = termtext.From(strings.Repeat(" ", max(cells(termtext.From(fresh)), cells(termtext.From(stale)))))
				for c := ColMem; c < ColAge; c++ {
					r.Cells[c] = termtext.From(r.Cells[c].String() + "?")
					if r.Stale && t[i][c].String() != "-" {
						t[i][c] = r.Cells[c]
					}
				}
			}
			t = append(t, r.Cells[:])
		}
		return t
	}
	cols := func() []Col {
		cs := make([]Col, NCols)
		for c := range cs {
			cs[c] = Col{Head: ColHeads[c], Want: 64}
		}
		cs[ColName] = Col{Head: ColHeads[ColName], Want: 63, Floor: NameMax}
		cs[ColVersion].Want = 14
		cs[ColLast] = Col{Head: ColHeads[ColLast], Want: 37, Floor: 16}
		return cs
	}
	want := func(t [][]termtext.Text, c int) int { return max(widest(t, c, cells), len(ColHeads[c])) }
	apart := func(w int) int {
		seen := map[string]bool{}
		for _, n := range ShownNames(names, w) {
			seen[n] = true
		}
		return len(seen)
	}
	t := tab(true)
	ws, out := layList(cols(), appsSteps, tab(false), width-2, 1, cells)
	if ws[ColAge] == 0 && 2+min(want(t, ColName), NameMax)+1+want(t, ColState)+1+want(t, ColVersion) <= width {
		aw, aout := layList(cols(), appsSteps, t, width-2, 1, cells)
		if (aw[ColVersion] > 0 || ws[ColVersion] == 0) && apart(aw[ColName]) == apart(ws[ColName]) {
			ws, out = aw, aout
		}
	}
	if ws[ColName] < want(t, ColName) {
		// Shrunk only from past NameMax: no name is cut shorter.
		shown = ShownNames(names, ws[ColName])
	}
	for i := range rows {
		copy(rows[i].Cells[:], out[i])
		rows[i].Cells[ColName] = termtext.From(shown[rows[i].Name])
	}
	copy(w[:], ws)
	return w
}

// some is n of a noun, as English counts it: "1 app", "3 apps".
func some(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return strconv.Itoa(n) + " " + noun + "s"
}

// ofApps is "n of all apps" and the verb that agrees with n.
func ofApps(n, all int) string {
	if n == 1 {
		return "1 of " + some(all, "app") + " is"
	}
	return strconv.Itoa(n) + " of " + some(all, "app") + " are"
}

// NameMax is the most of an app's name the apps table and its strip
// show, but for names that would be shown alike (ShownNames). A longer
// one (63 characters are allowed) is cut in the middle, its start and
// its end kept, so that names which share a start still differ on
// screen; the whole name is what is opened, filtered and completed.
const NameMax = 20

// cutName is name cut in its middle to n runes, the cut marked: 12 of
// its start and 7 of its end at NameMax, one more of each in turn for
// each rune n is longer, one fewer for each it is shorter, down to its
// start alone.
func cutName(name string, n int) string {
	r := []rune(name)
	if len(r) <= n {
		return name
	}
	end := max(0, 7+(n-NameMax)/2)
	return string(r[:max(0, n-1-end)]) + "…" + string(r[len(r)-end:])
}

// ShownNames is each of names as a name column w cells wide shows it:
// cut to NameMax (w when it is less), and those that would then be
// shown alike shown longer, alike, until they differ or are whole, but
// never longer than w. A name is never shown as another is: a cut holds
// "…", which no name does, and once two cuts differ, longer ones of
// them do. Two long names alike but for what the cut at w leaves out
// are shown alike.
func ShownNames(names []string, w int) map[string]string {
	start := min(NameMax, w)
	n := make(map[string]int, len(names))
	out := make(map[string]string, len(names))
	var uniq []string
	for _, x := range names {
		if _, ok := n[x]; !ok {
			uniq = append(uniq, x)
			n[x], out[x] = start, cutName(x, start)
		}
	}
	for {
		alike := map[string][]string{}
		for _, x := range uniq {
			alike[out[x]] = append(alike[out[x]], x)
		}
		grew := false
		for _, xs := range alike {
			for _, x := range xs {
				if len(xs) > 1 && n[x] < w && n[x] < len([]rune(x)) {
					n[x]++
					out[x] = cutName(x, n[x])
					grew = true
				}
			}
		}
		if !grew {
			return out
		}
	}
}

func cmpDesc(a, b float64) int {
	switch {
	case a > b:
		return -1
	case a < b:
		return 1
	}
	return 0
}

func pad(s string, n int) string {
	if r := len([]rune(s)); r < n {
		return s + strings.Repeat(" ", n-r)
	}
	return s
}

// row derives the row of an app, e its entry in the list, from its one
// status, the first rule that holds giving its state. A status read that
// failed or was refused is said beside a newer fact of the list.
func (s *Session) row(e wire.AppEntry, now time.Time) (r AppRow) {
	s.seen(now)
	name := e.Name
	r = AppRow{Name: name, Mark: MarkNone}
	r.Cells[ColName] = termtext.From(cutName(name, NameMax))
	for c := ColVersion; c < ColAge; c++ {
		r.Cells[c] = termtext.From("-")
	}
	rs := s.ReadOf(Job{Kind: KStatus, App: name}, now)
	tok := rowTokens[rs.State]
	if rs.State == ReadAsking && (s.Engine.Idle(now) || s.Engine.Stopped() != Running) {
		tok.Word = "not read"
	}
	r.read, r.old, r.Stale = rs.State, tok.Token, tok.Token == "stale"
	at, aged := rs.At, rs.At
	st, _, list := s.one(e)
	if list {
		switch at, r.old, r.read, tok = s.List.At, "", ReadFresh, rowTokens[ReadFresh]; {
		case s.ListErr != nil:
			r.old = "failed"
		case s.heldOld(Job{Kind: KApps}, AppsEvery, now):
			r.old = "stale"
		}
		if rs.State < ReadStaleDeclined {
			// No status is held.
			aged, r.Stale = at, false
		}
		r.Stale, tok.Token = r.Stale || r.old == "stale", r.old
		if rs.State == ReadRefused || rs.State == ReadNotFound {
			tok.Token = strings.TrimSuffix("status refused · "+r.old, " · ")
		} else if r.old == "" && rs.Err != nil {
			tok.Token = "failed"
		}
	}
	r.Token = tok.Token
	if tok.Aged {
		r.age = Ago(now.Sub(at))
		r.Cells[ColAge] = termtext.From(Ago(now.Sub(aged)))
	}
	if r.Stale {
		r.Cells[ColAge] = termtext.From("stale")
	}
	if tok.Token != "" {
		// The word goes in STATE, which no width drops: a dimmed row
		// alone would say stale by style only.
		defer func() { r.Cells[ColState] = termtext.From(r.Cells[ColState].String() + " · " + tok.Token) }()
	}
	set := func(m Mark, state string, why ...Seg) {
		r.Mark, r.state, r.Cells[ColState], r.Why = m, state, termtext.From(state), why
	}
	if tok.Word != "" {
		set(tok.Mark, tok.Word)
		if tok.Why {
			r.Why = Line{own("cannot tell: "), Seg{T: Capped(failureText(rs.Err), LineMax)}}
		}
		return r
	}
	r.Cells[ColVersion] = termtext.From(short(st.CurrentVersion))
	if st.CurrentVersion == "" {
		r.Cells[ColVersion] = termtext.From("-")
	}
	var wd wire.Watchdog
	if st.Watchdog != nil {
		wd = *st.Watchdog
	}
	flight, flying := inFlight(st)
	state, mark, failed := appOf(st)
	// A row in flight says the version in flight in VERSION, marked as
	// one on its way ("→ 4c2d9e7b1a05"), so its phase is not read as the
	// running version's (the app's screen says that one); an older box
	// names none, and VERSION stays the running one. deploy is the
	// strip's words for it.
	deploy := func() Seg {
		why := "deploying"
		if d := st.Deploying; d != nil && d.Version != "" {
			why += " " + short(d.Version)
			r.Cells[ColVersion] = termtext.From("→ " + short(d.Version))
		}
		if flight != "deploying" {
			why += ": " + flight
		}
		return own(why + " (seen " + Ago(now.Sub(at)) + " ago)")
	}
	setFlight := func() {
		set(mark, short(flight), deploy())
		r.moving = true
	}
	// A row stopped, throttled or in backoff keeps that state and its
	// mark while a deploy that may mend it is in flight (it is what
	// holds until the deploy ends, and the row sorts by it), and says
	// the deploy before its reason: the strip is cut at the screen's
	// width, and at 80 columns a reason (backoff's is 68 characters)
	// leaves no room after it. It is not moving: STATE does not say the
	// deploy, and the app's screen says the state it names.
	broken := func(why ...Seg) {
		if flying {
			why = append(Line{deploy(), own("; ")}, why...)
		}
		set(mark, state, why...)
	}
	switch state {
	case "":
		setFlight()
	case "throttled":
		why := Line{own("throttled: " + some(wd.RestartsInWindow, "restart") + " in its window")}
		if list && wd.RestartsInWindow == 0 {
			why = Line{own("throttled: no restart is left in its window")}
		}
		if wd.LastRestartCause != "" {
			why = append(why, own("; last cause "), quoted(wd.LastRestartCause))
		}
		broken(why...)
	case "stopped":
		broken(own("stopped: " + short(st.CurrentVersion) + " is not running"))
	case "backoff":
		if list && wd.Failures == 0 {
			broken(own("backoff: the watchdog waits to restart it"))
			break
		}
		broken(own("backoff: the watchdog waits to restart it; " + some(wd.Failures, "failed check") + " in a row"))
	default:
		set(mark, state)
	}
	if len(st.Deploys) > 0 {
		d := st.Deploys[0]
		// The box's own word: a status is a token of its grammar.
		word := d.Status
		if d.Status == "failed" {
			r.Failed = d.Version
		}
		// How long ago it finished; "-" when the box gives no time, and
		// "?" for one that does not read.
		ago, said := "?", ""
		switch t, ok := rawTime(d.FinishedAt); {
		case noTime(d.FinishedAt) || ok && t.IsZero():
			ago = "-"
		case ok:
			said = since(t, now)
			ago = strings.TrimSuffix(said, " ago")
		}
		last := pad(word, 10) + pad(ago, 4)
		if d.Phase != "" {
			last += " " + d.Phase
		}
		r.Cells[ColLast] = termtext.From(last)
		if failed {
			why := Line{own("newest deploy " + short(d.Version) + " failed")}
			if d.Phase != "" {
				why[0] = own(why[0].T.String() + " in " + d.Phase)
			}
			if said != "" {
				why = append(why, own(" "+said))
			}
			if st.CurrentVersion != "" && st.Running {
				why = append(why, own("; "+short(st.CurrentVersion)+" serves"))
			}
			r.Why = why
		}
	}
	if m := st.Metrics; m != nil && m.Error == "" {
		if m.Memory != nil && m.Memory.Now != nil {
			r.mem = *m.Memory.Now
			r.Cells[ColMem] = termtext.From(num(r.mem/(1<<20), 0) + "M")
			if c := memCap(st); c > 0 {
				r.Cells[ColOfCap] = termtext.From(pct(r.mem / c))
			}
		}
		if q := m.Requests; q != nil {
			if q.Share5xx != nil {
				r.share = *q.Share5xx
				r.Cells[Col5xx] = termtext.From(pct(r.share))
			}
			if q.P95 != nil {
				r.Cells[ColP95] = termtext.From(num(*q.P95, 0) + "ms")
			}
		}
	}
	return r
}

// Stale says whether an answer this old is stale for a row read every
// every: older than StaleAfter intervals and one of grace.
func Stale(age, every time.Duration) bool { return age > (StaleAfter+1)*every }

// memCap is the memory cap in bytes: the unit's, else the store's.
func memCap(st wire.Status) float64 {
	if st.Caps != nil && st.Caps.MemoryMax > 0 {
		return float64(st.Caps.MemoryMax)
	}
	if m := st.Metrics; m != nil && m.MemoryMax != nil {
		return *m.MemoryMax
	}
	return 0
}

// failureText is what the client says of err: its own sentence, with
// what the box sent in it already made safe or quoted.
func failureText(err error) string {
	var f *Failure
	if errors.As(err, &f) {
		return f.Message
	}
	return "no answer"
}
