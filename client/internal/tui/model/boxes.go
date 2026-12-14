package model

import (
	"strconv"
	"strings"
	"time"
)

// The boxes list's columns, under all on the box tab: a run of several
// boxes opens on it.
const (
	BColState = iota
	BColApps
	BColLook
	BColAlerts
	BColAge
	BColRelease
	BColYou
	NBoxCols
)

// BoxColHeads are the boxes list's heads, after BOX, which the screens
// draw: a box's name there is the row of boxes' name for it.
var BoxColHeads = [NBoxCols]string{"STATE", "APPS", "LOOK", "ALERTS", "AGE", "RELEASE", "YOU"}

// Rank is the box's place in the lists under all, worst first: 3 when
// it cannot be read, 2 and 1 when Look marks it ✖ or ▲, 0 when not.
func (s *Session) Rank(now time.Time) int {
	switch m := s.look(now); {
	case s.down():
		return 3
	case m == MarkBroken:
		return 2
	case m == MarkLook:
		return 1
	}
	return 0
}

// Unsure says the box's need of a look is not known, Rank 0 though it
// may need one: its list sends no summaries, or what fires on it is not
// known, old, or less than it holds (the title's ?); not yet read (the
// title's …) is asking, not unsure.
func (s *Session) Unsure(now time.Time) bool {
	_, _, known := s.appsLook()
	f := s.Firing(now)
	return !known || !f.Nothing && f.Why != NotAsked && (f.Why != Known || f.Old || f.More)
}

// state is the box's STATE in the boxes list, and whether it cannot be
// read, which every list under all says in place of the rest: a stop,
// no answer (since its last), the list's newest read with none, before
// any answer, or live.
func (s *Session) state() (Line, bool) {
	switch s.Engine.Stopped() {
	case SignedOut:
		return Line{ownC("refused (401)", Bad)}, true
	case NotSigned:
		return Line{ownC("not signed", Bad)}, true
	case BadCertificate:
		return Line{ownC("refused: certificate", Bad)}, true
	case NotThisKey:
		return Line{ownC("refused: another key or box", Bad)}, true
	}
	switch {
	case s.Engine.Silent() && s.last.IsZero():
		return Line{ownC("no answer", Bad)}, true
	case s.Engine.Silent():
		return Line{ownC("no answer since "+hms(s.last)+" UTC", Bad)}, true
	case s.Engine.Misses(Job{Kind: KApps}) > 0:
		return Line{ownC("slow", Warn)}, false
	case s.last.IsZero():
		return Line{own("asking…")}, false
	}
	return Line{ownC("live", Good)}, false
}

// BoxRow is the box's row of the boxes list at now, but its name: what
// the session holds of whoami, the list and the watch, which a box at
// the back reads (Engine.Back), and nothing it would read for the row.
// A box that cannot be read shows why alone: what it said before is
// not what it holds now.
func (s *Session) BoxRow(now time.Time) [NBoxCols]Line {
	s.seen(now)
	var r [NBoxCols]Line
	for c := range r {
		r[c] = Line{ownC("—", Dim)}
	}
	var down bool
	if r[BColState], down = s.state(); down {
		return r
	}
	if s.Trusted() {
		r[BColYou] = s.scopes()
		if s.MeErr != nil {
			r[BColYou] = Line{ownC("whoami failed", Warn)}
		}
		if s.Me.V.Version != "" {
			r[BColRelease] = Line{own(s.Me.V.Version)}
		}
	}
	if s.List != nil {
		_, n, known := s.appsLook()
		r[BColApps], r[BColLook], r[BColAge] = Line{own(strconv.Itoa(len(s.List.V)))}, Line{own(strconv.Itoa(n))}, Line{own(Ago(now.Sub(s.List.At)))}
		if !known {
			r[BColLook] = Line{ownC("?", Dim)}
		}
	}
	switch m, f := s.Mark(now), s.Firing(now); {
	case !f.Nothing && f.Why != Known:
		r[BColAlerts] = m.Tiny
	case m.Short != nil:
		r[BColAlerts] = m.Short
	case m.Long != nil:
		r[BColAlerts] = m.Long
	case !f.Nothing && f.Why == Known:
		r[BColAlerts] = Line{own("none")}
	}
	return r
}

// BoxSays is the box's row on tab under all, but the box tab's (BoxRow):
// the apps the list holds, what fires, its backups, its rules or who
// you are there, with their age; why it cannot be read, when it cannot.
func (s *Session) BoxSays(tab Screen, now time.Time) Line {
	s.seen(now)
	if l, down := s.state(); down {
		return l
	}
	switch {
	case tab == ScreenApps && s.List != nil:
		_, n, known := s.appsLook()
		needs := strconv.Itoa(n) + " need a look · "
		switch {
		case !known:
			needs = "? need a look: no summaries · "
		case n == 1:
			needs = "1 needs a look · "
		}
		return failedSince(append(Line{own(some(len(s.List.V), "app") + " · " + needs)}, append(s.asOf(s.List.At, now), s.stale(Job{Kind: KApps})...)...), s.ListErr)
	case tab == ScreenAlerts:
		if l := s.Mark(now).Long; l != nil {
			return l
		}
		return Line{own("none firing that you may see")}
	case tab == ScreenMe && s.Trusted():
		return failedSince(append(append(Line{own(s.Me.V.Name + " · ")}, s.scopes()...), append(Line{own(" · ")}, s.MeAsOf(now)...)...), s.MeErr)
	case tab == ScreenApps && s.ListErr != nil, tab == ScreenMe && s.MeErr != nil:
		return Line{ownC("the last read failed", Warn)}
	case tab == ScreenApps, tab == ScreenMe:
		return Line{own("asking…")}
	case s.BoxShut() != nil:
		return s.BoxShut()
	case tab == ScreenBackups:
		return s.backupsSays(now, "")
	case s.BoxRulesSt != nil:
		return append(Line{own(nOf(len(s.BoxRulesSt.V.Alerts), "rule") + " · ")}, s.RulesAsOf("", now)...)
	case NotFound(s.BoxRulesErr):
		return Line{own("not said here (it answered 404: a moteld older than this read)")}
	case s.BoxRulesErr != nil:
		return Line{ownC("the last read failed", Warn)}
	}
	return Line{own("asking…")}
}

// failedSince is l, a row of an answer held, saying first that the last
// read failed when it did (err), as tab 4's does: a row is cut at the
// window's edge, and these words are never what is cut.
func failedSince(l Line, err error) Line {
	if err != nil {
		l = append(Line{ownC("the last read failed · ", Warn)}, l...)
	}
	return l
}

// AllTitle is the title bar under all over ss, labels their names in
// the row of boxes: the mark of what fires on any of them, naming the
// boxes it fires on, ? for those whose count is not known, and … for
// those not yet answered, as Mark says each; then
// motel, all and how many boxes; and on the right whether each answers.
func AllTitle(ss []*Session, labels []string, now time.Time) (Line, Line, MarkForms) {
	left := Line{ownC("motel", Strong)}
	if ss[0].Demo {
		left = append(left, ownC(" · SAMPLE DATA", Warn))
	}
	left = append(left, own(" · all · "+strconv.Itoa(len(ss))+" boxes"))
	boxes := func(n int) string {
		if n == 1 {
			return "1 box"
		}
		return strconv.Itoa(n) + " boxes"
	}
	n, unknown, pending, fresh, answer, asking := 0, 0, 0, 0, 0, 0
	worst := MarkLook
	var on, counts []string
	for i, s := range ss {
		switch {
		case s.down():
		case s.Answered():
			answer++
		default:
			asking++
		}
		f := s.Firing(now)
		if f.Why == NotAsked {
			pending++
		}
		if f.Nothing || f.Why == NotAsked {
			continue
		}
		if f.Why != Known || f.Old || f.More {
			unknown++
		}
		if f.Why == Known && f.N > 0 {
			n, fresh, worst = n+f.N, fresh+f.New, min(worst, f.Worst)
			on, counts = append(on, labels[i]), append(counts, labels[i]+" "+strconv.Itoa(f.N))
		}
	}
	right := Line{ownC(strconv.Itoa(answer)+" of "+boxes(len(ss))+" answer", Warn)}
	switch {
	case answer == len(ss):
		right = Line{ownC("live", Good), own(" · every box answers")}
	case answer+asking == len(ss):
		right = Line{own("asking…")}
	}
	if n == 0 && unknown == 0 {
		if pending > 0 {
			return left, right, marks(Plain, "alerts…", "alerts…", "…", "…")
		}
		return left, right, MarkForms{}
	}
	if n == 0 {
		long, tiny := "alerts ? on "+boxes(unknown), "?"
		if pending > 0 {
			long, tiny = long+"; … on "+boxes(pending), "?…"
		}
		return left, right, marks(Warn, long, "alerts "+tiny, tiny, "?")
	}
	c, g, firing := worst.Class(), worst.Glyph(), strconv.Itoa(n)
	if fresh > 0 {
		c = loud(c)
	}
	long, short, tiny := g+" "+firing+" firing on "+on[0], g+" "+firing+" on "+on[0], g+firing
	if len(on) > 1 {
		long, short = g+" "+firing+" firing on "+strings.Join(counts, ", "), g+" "+firing+" on "+boxes(len(on))
	}
	if unknown > 0 {
		long, short, tiny = long+"; ? on "+boxes(unknown), short+"; ?", tiny+"?"
	}
	if pending > 0 {
		long, short, tiny = long+"; … on "+boxes(pending), short+"; …", tiny+"…"
	}
	return left, right, marks(c, long, short, tiny, g)
}
