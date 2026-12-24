package model

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/smallhoursorg/motel/client/internal/termtext"
	"github.com/smallhoursorg/motel/liveswap/wire"
)

// specNeeds is phase 2's spec's 2.4 as it writes it: the needs, worst
// first, each with the RowMarks and the Looks that give it (a firing
// RowMark's is by its worst alert, and an app's mark's is in specApps).
// The tests take the order from here (worseOf), not from the constants.
var specNeeds = []specNeed{
	{NeedBroken, []RowMark{RowBroken}, nil},
	{NeedCritical, nil, nil},
	{NeedWarning, nil, nil},
	{NeedUnsure, []RowMark{RowLinkUnsure, RowCountUnsure}, []Look{LookNotKnown, LookNoSummary, LookOld}},
	{NeedMoving, nil, nil},
	{NeedAsking, []RowMark{RowAsking}, []Look{LookAsking}},
	{NeedUnwatched, []RowMark{RowUnwatched}, nil},
	{NeedNone, []RowMark{RowQuiet}, []Look{LookKnown}},
}

type specNeed struct {
	need  BoxNeed
	row   []RowMark
	looks []Look
}

// worseOf is the one of a and b that specNeeds has first.
func worseOf(a, b BoxNeed) BoxNeed {
	for _, s := range specNeeds {
		if s.need == a || s.need == b {
			return s.need
		}
	}
	return NeedNone
}

// specApps is the need each worst app's mark gives.
var specApps = []struct {
	mark  Mark
	need  BoxNeed
	glyph string
	class Class
}{{MarkBroken, NeedCritical, "✖", Bad}, {MarkLook, NeedWarning, "▲", Warn}, {MarkMoving, NeedMoving, "⟳", Plain}, {MarkNone, NeedNone, "", Plain}}

// specRowMarks is the RowMarks as phase 1's spec orders them, worst
// first.
var specRowMarks = []RowMark{RowBroken, RowFiring, RowLinkUnsure, RowCountUnsure, RowAsking, RowUnwatched, RowQuiet}

// specRowCell is the cell of a RowMark in the row of boxes: a firing
// alert's glyph by the worst, with ? when the count is old.
func specRowCell(m RowMark, b BoxStatus) Line {
	loud := b.Loud && (b.Alerts == AlertsFiring || b.Alerts == AlertsFiringOld)
	red, yellow := Bad, Warn
	if loud {
		red, yellow = LoudBad, LoudWarn
	}
	//exhaustive:enforce
	switch m {
	case RowBroken:
		return Line{ownC("✖", red)}
	case RowFiring:
		l := Line{ownC("▲", yellow)}
		if b.Firing.Worst == MarkBroken {
			l = Line{ownC("✖", red)}
		}
		if b.Alerts == AlertsFiringOld {
			l = append(l, ownC("?", l[0].C))
		}
		return l
	case RowLinkUnsure:
		return Line{ownC("?", yellow)}
	case RowCountUnsure:
		if b.Alerts == AlertsNotKnown {
			return Line{ownC("?", Warn)}
		}
		return Line{own("?")}
	case RowAsking:
		return Line{own("…")}
	case RowUnwatched:
		return Line{ownC("·", Dim)}
	case RowQuiet:
	}
	return nil
}

// looks is every BoxLook LookAt gives, by its state, the worst mark
// among its apps and its age.
func looks() []BoxLook {
	out := []BoxLook{{Look: LookAsking, Worst: MarkNone}, {Look: LookNotKnown, Worst: MarkNone}}
	for _, a := range specApps {
		n := 0
		if a.mark != MarkNone {
			n = 1
		}
		l := BoxLook{Apps: 12, Need: n, Worst: a.mark}
		for _, x := range []struct {
			look Look
			old  bool
		}{{LookNoSummary, false}, {LookNoSummary, true}, {LookOld, true}, {LookKnown, false}} {
			l.Look, l.Old = x.look, x.old
			out = append(out, l)
		}
	}
	return out
}

// TestBoxNeedOfEveryStatus: every Link × Alerts × the stop screen × Loud
// × the worst alert's severity × what the list of apps says, against
// 2.4's table. The need is the worst the three give. The cell is the
// RowMark's where that is the worse or they are equal, else the app's
// mark, with ? when the list is old, or the Look's. It is loud exactly
// where the title's mark is. Nothing is drawn only by a fresh count of
// none beside a link that gives no reason, no stop screen, and a fresh
// list with a summary for every app and none that needs a look.
func TestBoxNeedOfEveryStatus(t *testing.T) {
	t.Parallel()
	links, alerts := reasons(t, specLinkReasons, int(LinkLive)+1), reasons(t, specAlertsReasons, int(AlertsFiring)+1)
	n := 0
	eachRowStatus(func(b BoxStatus) {
		for _, worst := range []Mark{MarkBroken, MarkLook} {
			b.Firing.Worst = worst
			row := specRowMarks[slices.IndexFunc(specRowMarks, func(m RowMark) bool { return m == specLink(links, b) || m == alerts[b.Alerts] })]
			if b.StopUp {
				row = RowBroken
			}
			for _, l := range looks() {
				n++
				b.Look = l
				what := fmt.Sprintf("link %d alerts %d stop %v loud %v worst %q look %+v", b.Link, b.Alerts, b.StopUp, b.Loud, worst.Glyph(), l)
				ofRow, ofLook := NeedNone, NeedNone
				for _, s := range specNeeds {
					if slices.Contains(s.row, row) {
						ofRow = s.need
					}
					if slices.Contains(s.looks, l.Look) {
						ofLook = s.need
					}
				}
				if row == RowFiring {
					ofRow = map[bool]BoxNeed{true: NeedCritical, false: NeedWarning}[worst == MarkBroken]
				}
				cell, class := map[BoxNeed]string{NeedUnsure: "?", NeedAsking: "…"}[ofLook], map[BoxNeed]Class{NeedUnsure: Warn}[ofLook]
				for _, a := range specApps {
					if a.mark == l.Worst && a.need != ofLook && worseOf(a.need, ofLook) == a.need {
						ofLook, cell, class = a.need, a.glyph, a.class
						if l.Old {
							cell += "?"
						}
					}
				}
				if got, want := b.marked().need, worseOf(ofRow, ofLook); got != want {
					t.Fatalf("%s: the need is %d, want %d", what, got, want)
				}
				want := specRowCell(row, b)
				if ofLook != ofRow && worseOf(ofLook, ofRow) == ofLook {
					if b.Loud && (b.Alerts == AlertsFiring || b.Alerts == AlertsFiringOld) {
						class = map[Class]Class{Bad: LoudBad, Warn: LoudWarn}[class]
					}
					want = Line{ownC(cell, class)}
				}
				got := b.marked().drawn()
				if !slices.Equal(cellsOfLine(got), cellsOfLine(want)) {
					t.Fatalf("%s: the cell is %q %v, want %q %v", what, got.Text(), got, want.Text(), want)
				}
				if lineLoud(got) != titleLoud(b) {
					t.Fatalf("%s: the cell %v is loud where the title's mark is not, or the other way", what, got)
				}
				blank := b.Alerts == AlertsQuiet && !b.StopUp && links[b.Link] == RowQuiet && l.Look == LookKnown && l.Need == 0
				if (got.Text() == "") != blank {
					t.Fatalf("%s: the cell is %q", what, got.Text())
				}
			}
		}
	})
	if n != (20*10+1)*2*2*2*18 {
		t.Errorf("walked %d statuses", n)
	}
}

// specHeads are 6.8's columns, in its order.
var specHeads = [NBoxCols]string{"BOX", "STATE", "APPS", "LOOK", "ALERTS", "AGE", "RELEASE", "YOU"}

// specStates is 6.6's STATE words, each in the class of the title's words
// for that Link.
//
//exhaustive:enforce
var specStates = map[Link]Seg{
	LinkTouch: ownC("touch your key", Warn), LinkSigning: ownC("waiting for key", Warn),
	LinkSignedOut: ownC("signed out", Bad), LinkNotSigned: ownC("not signed", Bad),
	LinkBadCert: ownC("bad certificate", Bad), LinkOtherKey: ownC("another key or box", Bad),
	LinkSlowed: ownC("slowed (429)", Warn), LinkUnheardSilent: ownC("no answer", Bad), LinkSilent: ownC("no answer", Bad),
	LinkUnheard: ownC("slow", Warn), LinkSlow: ownC("slow", Warn), LinkWaiting: ownC("waiting", Warn),
	LinkPaused: ownC("paused", Warn), LinkPausedBlind: ownC("paused", Warn), LinkRetrying: own("asking again"),
	LinkBack: ownC("back", Good), LinkRefusedFirst: ownC("refused", Bad), LinkRefused: ownC("refused", Warn),
	LinkAsking: own("asking…"), LinkLive: own("live"),
}

// specAlerts is 6.6's ALERTS words, of two alerts firing whose worst is
// critical, not loud.
//
//exhaustive:enforce
var specAlerts = map[Alerts]Seg{
	AlertsNothingToWatch: ownC("not watched", Dim), AlertsAsking: own("…"), AlertsNotKnown: ownC("?", Warn),
	AlertsNoMonitor: ownC("no monitor", Dim), AlertsQuietMoreOld: own("0+?"), AlertsQuietMore: own("0+"),
	AlertsQuiet: own("0"), AlertsQuietOld: own("0?"), AlertsFiringOld: ownC("✖2?", Bad), AlertsFiring: ownC("✖2", Bad),
}

// specLook is 2.3's APPS and LOOK.
func specLook(l BoxLook) (apps, look Seg) {
	old := map[bool]string{true: "?"}[l.Old]
	apps, look = own(strconv.Itoa(l.Apps)+old), own(strconv.Itoa(l.Need)+old)
	//exhaustive:enforce
	switch l.Look {
	case LookAsking:
		return own("…"), own("…")
	case LookNotKnown:
		return ownC("?", Warn), ownC("?", Warn)
	case LookNoSummary:
		return apps, ownC("?", Warn)
	case LookOld, LookKnown:
	}
	return apps, look
}

// specLead is 6.6's YOU by Who, and whether the roles follow.
func specLead(b BoxStatus) (Line, bool) {
	//exhaustive:enforce
	switch b.Who {
	case WhoAsking:
		return Line{own("…")}, false
	case WhoFailedFirst:
		return Line{ownC("whoami failed", Warn)}, false
	case WhoHeld:
		if b.MeOld {
			return Line{ownC("stale: ", Warn)}, true
		}
		return nil, true
	case WhoHeldFailing:
		return Line{ownC("whoami failed: ", Warn)}, true
	case WhoOther:
		return Line{ownC("not known", Warn)}, false
	case WhoNone:
	}
	return Line{own("not known")}, false
}

// specRoles is the title's words for the roles the lists here hold, by
// how many there are and the first.
var specRoles = map[string]string{
	"1 viewer box":      "viewer of the box",
	"1 logs app:abcdef": "logs of abcdef",
	"1 logs app:a":      "logs of a",
	"3 viewer box":      "viewer of the box; logs of " + strings.Repeat("a", 63) + ", " + strings.Repeat("b", 63),
}

// specCells is a box's cells but its name's by 2.3 and 6.6, uncut,
// written out here from its status and answer and not by the code's
// boxCells. Its last answer is 0 s, 12 s or 318 days old, or none.
func specCells(s *Session, b BoxStatus) [NBoxCols]Line {
	c := [NBoxCols]Line{BoxColState: {specStates[b.Link]}, BoxColAlerts: {specAlerts[b.Alerts]}, BoxColRelease: {own("—")}}
	if b.Link == LinkRetrying && b.MeFailedAfterR {
		c[BoxColState] = Line{ownC("whoami failed", Warn)}
	}
	if b.Unusable {
		c[BoxColState] = Line{ownC("unusable answer", Warn)}
	}
	apps, look := specLook(b.Look)
	c[BoxColApps], c[BoxColLook] = Line{apps}, Line{look}
	c[BoxColAge] = Line{own(map[time.Duration]string{0: "0s", 12 * time.Second: "12s", 318 * 24 * time.Hour: "318d"}[titleNow.Sub(b.Last)])}
	if b.Last.IsZero() {
		c[BoxColAge] = Line{own("—")}
	}
	you, held := specLead(b)
	if held {
		rel, roles := s.Me.V.Version, s.Me.V.Roles
		if len(rel) >= 13 {
			rel = rel[:11] + "…"
		}
		if b.MeOld {
			rel += "?"
		}
		c[BoxColRelease] = Line{own(rel)}
		you = append(you, own(specRoles[strconv.Itoa(len(roles))+" "+roles[0].Role+" "+roles[0].Scope]))
	}
	c[BoxColYou] = you
	return c
}

// TestBoxCells: 6.6's cells, each with the class of each of its parts.
// STATE's words, both of LinkRetrying's among them, are in the class of
// the title's for that Link; ALERTS is in the class of the title's mark,
// loud where it is; APPS and LOOK are 2.3's for every Look, 0, 1 and 12
// apps and none, one and all needing a look, and a number alone is said
// only by a fresh list, LOOK's only with every app's summary; AGE is the
// last answer's of any read; RELEASE and YOU are whoami's, ? after an old
// release, and the words before the roles in a class of their own. A
// release of 12 cells is whole, and a longer one is its first 11 and `…`.
func TestBoxCells(t *testing.T) {
	t.Parallel()
	s := titleSession("dev.example.com", "v0.8.2", false)
	hold := func(what string, b BoxStatus, col int, want Line) {
		t.Helper()
		if got := s.boxCells(b, oneCell)[col]; !slices.Equal(cellsOfLine(got), cellsOfLine(want)) {
			t.Errorf("%s: %s is %q %v, want %q %v", what, specHeads[col], got.Text(), got, want.Text(), want)
		}
	}
	base := func() BoxStatus {
		b := titleStatus(LinkLive, WhoHeld, ReadFresh, AlertsFiring)
		b.Look = BoxLook{Look: LookKnown, Worst: MarkNone}
		return b
	}
	for l, word := range specStates {
		b := base()
		b.Link = l
		hold(fmt.Sprintf("link %d", l), b, BoxColState, Line{word})
		b.MeFailedAfterR = true
		if l == LinkRetrying {
			word = ownC("whoami failed", Warn)
		}
		hold(fmt.Sprintf("link %d, whoami failed after r", l), b, BoxColState, Line{word})
		b.Unusable = true
		hold(fmt.Sprintf("link %d, unusable", l), b, BoxColState, Line{ownC("unusable answer", Warn)})
	}
	for a, word := range specAlerts {
		b := titleStatus(LinkLive, WhoHeld, ReadFresh, a)
		hold(fmt.Sprintf("alerts %d", a), b, BoxColAlerts, Line{word})
		b.Loud = true
		if word.C == Bad {
			word.C = LoudBad
		}
		hold(fmt.Sprintf("alerts %d, loud", a), b, BoxColAlerts, Line{word})
	}
	for a, word := range map[Alerts]string{AlertsFiring: "▲2", AlertsFiringOld: "▲2?"} {
		b := titleStatus(LinkLive, WhoHeld, ReadFresh, a)
		b.Firing.Worst = MarkLook
		hold(fmt.Sprintf("alerts %d, a warning", a), b, BoxColAlerts, Line{ownC(word, Warn)})
		b.Loud = true
		hold(fmt.Sprintf("alerts %d, a warning, loud", a), b, BoxColAlerts, Line{ownC(word, LoudWarn)})
	}
	for l := LookAsking; l <= LookKnown; l++ {
		for _, apps := range []int{0, 1, 12} {
			for _, need := range []int{0, min(1, apps), apps} {
				for _, old := range []bool{false, true} {
					if l == LookOld && !old || l == LookKnown && old || l == LookNoSummary && apps == 0 {
						continue // no list is so (LookAt)
					}
					b := base()
					b.Look = BoxLook{Look: l, Apps: apps, Need: need, Worst: MarkNone, Old: old}
					wantApps, wantLook := specLook(b.Look)
					what := fmt.Sprintf("%+v", b.Look)
					hold(what, b, BoxColApps, Line{wantApps})
					hold(what, b, BoxColLook, Line{wantLook})
				}
			}
		}
	}
	for _, c := range []struct {
		ago  time.Duration
		want string
	}{{0, "0s"}, {59 * time.Second, "59s"}, {4 * time.Minute, "4m"}, {318 * 24 * time.Hour, "318d"}, {-time.Minute, "0s"}} {
		b := base()
		b.Last = titleNow.Add(-c.ago)
		hold("the last answer "+c.ago.String()+" ago", b, BoxColAge, Line{own(c.want)})
	}
	never := base()
	never.Last = time.Time{}
	hold("never answered", never, BoxColAge, Line{own("—")})
	roles := own("viewer of the box")
	for _, c := range []struct {
		who      Who
		old      bool
		rel, you Line
	}{
		{WhoAsking, true, Line{own("—")}, Line{own("…")}},
		{WhoFailedFirst, true, Line{own("—")}, Line{ownC("whoami failed", Warn)}},
		{WhoHeld, false, Line{own("v0.8.2")}, Line{roles}},
		{WhoHeld, true, Line{own("v0.8.2?")}, Line{ownC("stale: ", Warn), roles}},
		{WhoHeldFailing, true, Line{own("v0.8.2?")}, Line{ownC("whoami failed: ", Warn), roles}},
		{WhoOther, true, Line{own("—")}, Line{ownC("not known", Warn)}},
		{WhoNone, true, Line{own("—")}, Line{own("not known")}},
	} {
		b := base()
		b.Who, b.MeOld = c.who, c.old
		what := fmt.Sprintf("who %d, old %v", c.who, c.old)
		hold(what, b, BoxColRelease, c.rel)
		hold(what, b, BoxColYou, c.you)
	}
	for _, c := range []struct{ sent, want string }{
		{"", ""}, {"v0.10.0-rc10", "v0.10.0-rc10"}, {"v0.10.0-rc.10", "v0.10.0-rc.…"}, {"v0.9.0-fix-tui", "v0.9.0-fix-…"}, {longestRelease, "v999999999.…"},
	} {
		s.Me.V.Version = c.sent
		for _, who := range []Who{WhoHeld, WhoHeldFailing} {
			for _, old := range []bool{false, true} {
				b := base()
				b.Who, b.MeOld = who, old
				hold(fmt.Sprintf("a release of %d cells, who %d, old %v", len(c.sent), who, old), b, BoxColRelease, Line{own(c.want + map[bool]string{true: "?"}[old])})
			}
		}
	}
	s.Me.V.Roles = []wire.RoleHeld{{Role: "viewer", Scope: "box"}, {Role: "logs", Scope: "app:blog"}, {Role: "logs", Scope: "app:shop"}}
	hold("three roles", base(), BoxColYou, Line{own("viewer of the box; logs of blog, shop")})
	s.Me.V.Roles = nil
	hold("no role", base(), BoxColYou, Line{own("no grant here")})
}

// boxFill is what each box of a list says: its session and status.
type boxFill struct {
	name string
	of   func(i int, host string) (*Session, BoxStatus)
}

var longRoles = []wire.RoleHeld{{Role: "viewer", Scope: "box"}, {Role: "logs", Scope: "app:" + strings.Repeat("a", 63)}, {Role: "logs", Scope: "app:" + strings.Repeat("b", 63)}}

// longestRelease is the longest the client's releaseRe takes, 95 cells.
var longestRelease = "v999999999.999999999.999999999-" + strings.Repeat("r", 64)

// boxFills are the widest cell a box of 300 apps gives in every column,
// the narrowest, the first frame's, every state in turn, the longest
// release drawn whole, of 12 cells, and the longest the client takes, of
// 95.
func boxFills() []boxFill {
	widest := func(rel string) func(int, string) (*Session, BoxStatus) {
		return func(_ int, h string) (*Session, BoxStatus) {
			b := titleStatus(LinkOtherKey, WhoHeldFailing, ReadFailing, AlertsNothingToWatch)
			b.Look, b.MeOld, b.Last = BoxLook{Look: LookOld, Apps: 300, Need: 120, Worst: MarkBroken, Old: true}, true, titleNow.Add(-318*24*time.Hour)
			return titleSession(h, rel, false, longRoles...), b
		}
	}
	return []boxFill{
		{"widest", widest("v0.8.2")},
		{"narrowest", func(_ int, h string) (*Session, BoxStatus) {
			b := titleStatus(LinkLive, WhoAsking, ReadAsking, AlertsQuiet)
			b.Look, b.Last = BoxLook{Look: LookKnown, Worst: MarkNone}, titleNow
			return titleSession(h, "", false), b
		}},
		{"first frame", func(_ int, h string) (*Session, BoxStatus) {
			b := BoxStatus{Link: LinkAsking, Who: WhoAsking, Alerts: AlertsAsking, Now: titleNow, Look: BoxLook{Worst: MarkNone}}
			return &Session{Host: h}, b
		}},
		{"every state", func(i int, h string) (*Session, BoxStatus) {
			b := titleStatus(Link(i%int(LinkLive+1)), Who(i%int(WhoNone+1)), ReadFresh, Alerts(i%int(AlertsFiring+1)))
			b.Look = looks()[i%len(looks())]
			return titleSession(h, "v0.8.2", false), b
		}},
		{"a release of 12 cells", widest("v0.10.0-rc10")},
		{"a release of 95 cells", widest(longestRelease)},
	}
}

func filled(hosts []string, f boxFill) (ss []*Session, sts []BoxStatus) {
	for i, h := range hosts {
		s, b := f.of(i, h)
		ss, sts = append(ss, s), append(sts, b)
	}
	return ss, sts
}

// boxesFault lays the list of ss at width w and holds it to 6.8: the
// columns' widths are those its steps give, worked out here from the
// cells of specCells; STATE, APPS, LOOK and ALERTS are whole, RELEASE
// and AGE whole or not drawn, YOU whole, not drawn, or cut at its end to
// 14 cells or more with the words before the roles whole; BOX is the
// host, the short name, or that cut to 16 cells or more. The names are
// phase 1's shortNames and ShownNames, as 6.8 says, with tests of their
// own. It says what is wrong, "" for nothing.
func boxesFault(ss []*Session, sts []BoxStatus, w int) string {
	v := NewBoxesView(ss, sts, w, oneCell)
	hosts := make([]string, len(ss))
	uncut := make([][NBoxCols]Line, len(ss))
	var nat [NBoxCols]int
	for i, s := range ss {
		hosts[i], uncut[i] = s.Host, specCells(s, sts[i])
		for c, l := range uncut[i] {
			nat[c] = max(nat[c], len(specHeads[c]), len(cellsOfLine(l)))
		}
	}
	// steps is 6.8's order over a BOX name cells wide.
	steps := func(name int) (u [NBoxCols]int, fits bool) {
		u = nat
		u[BoxColName] = name
		room := func() int {
			n := w - 2
			for _, x := range u {
				if x > 0 {
					n -= x + 1
				}
			}
			return n
		}
		if over := -room(); over > 0 && nat[BoxColYou]-over >= 14 {
			u[BoxColYou] -= over
		} else if over > 0 {
			u[BoxColYou] = 0
		}
		if room() < 0 {
			u[BoxColRelease] = 0
			if you := min(nat[BoxColYou], room()-1); u[BoxColYou] == 0 && you >= min(nat[BoxColYou], 14) {
				u[BoxColYou] = you
			}
		}
		return u, room() >= 0
	}
	widestOf := func(names []string) int {
		n := len("BOX")
		for _, x := range names {
			n = max(n, len([]rune(x)))
		}
		return n
	}
	names := hosts
	want, fits := steps(widestOf(hosts))
	if !fits {
		names = shortNames(hosts)
		if want, fits = steps(widestOf(names)); !fits {
			want[BoxColAge] = 0
			left := w - 2
			for c, x := range want {
				if c != BoxColName && x > 0 {
					left -= x + 1
				}
			}
			if want[BoxColName] = widestOf(names); want[BoxColName] > left-1 {
				shown := ShownNames(names, left-1)
				cut := make([]string, len(names))
				for i, x := range names {
					cut[i] = shown[x]
				}
				names = cut
				if left-1 < 16 {
					return fmt.Sprintf("BOX has %d cells", left-1)
				}
				if want, fits = steps(widestOf(cut)); !fits {
					want[BoxColAge] = 0
				}
			}
		}
	}
	if v.Widths != want {
		return fmt.Sprintf("the widths are %v, want %v", v.Widths, want)
	}
	total := 2
	for c, x := range v.Widths {
		if x > 0 {
			total += x + 1
		}
		if x > 0 && x < len(specHeads[c]) {
			return fmt.Sprintf("the heading %s is cut to %d", specHeads[c], x)
		}
	}
	if total > w {
		return fmt.Sprintf("the row is %d cells", total)
	}
	for _, r := range v.Rows {
		for c, got := range r.Cells {
			all, cells := cellsOfLine(uncut[r.Box][c]), cellsOfLine(got)
			whole := slices.Equal(all, cells)
			switch {
			case c == BoxColName:
				if !slices.Equal(cells, cellsOfLine(Line{own(names[r.Box])})) {
					return fmt.Sprintf("box %d is %q, want %q", r.Box, got.Text(), names[r.Box])
				}
			case c != BoxColYou && v.Widths[c] > 0 && !whole:
				return fmt.Sprintf("%s is %q, want %q", specHeads[c], got.Text(), uncut[r.Box][c].Text())
			case v.Widths[c] == 0 && len(cells) > 0:
				return fmt.Sprintf("%s is not drawn and holds %q", specHeads[c], got.Text())
			case v.Widths[c] == 0 || whole:
			default:
				words, _ := specLead(sts[r.Box])
				lead := len(cellsOfLine(words))
				n := len(cells) - 1
				if n+1 != v.Widths[c] || n+1 < 14 || cells[n].r != '…' || !slices.Equal(all[:n], cells[:n]) || n < len(strings.TrimRight(cellText(all[:lead]), ": ")) {
					return fmt.Sprintf("YOU is %q, of %q", got.Text(), uncut[r.Box][c].Text())
				}
			}
		}
	}
	return ""
}

// TestBoxesListFits lays the list of boxes over rowSets at every width
// from 60 to 120 (ten under -race; 3,000 boxes at 60 and 120), each of
// boxFills in every row, and holds it to 6.8 (boxesFault); and for five
// long names, every STATE word beside every ALERTS word and YOU state. So
// the row fits with the widest cell in every column at once, and in a
// wide window a long YOU has all the room there is.
func TestBoxesListFits(t *testing.T) {
	t.Parallel()
	for id, hosts := range rowSets() {
		t.Run(id, func(t *testing.T) {
			t.Parallel()
			widths := titleWidths
			if len(hosts) > 40 {
				widths = []int{60, 120}
			}
			for _, f := range boxFills() {
				ss, sts := filled(hosts, f)
				for _, w := range widths {
					if msg := boxesFault(ss, sts, w); msg != "" {
						t.Fatalf("%s, width %d: %s", f.name, w, msg)
					}
				}
			}
		})
	}
	// Four digits in APPS and in LOOK beside the widest words are past what
	// 60 cells hold: BOX keeps its 16, and the row is wider.
	ss, sts := filled(hostsOf("customer-portal-eu-staging", "customer-portal-us-production"), boxFills()[0])
	sts[0].Look.Apps, sts[0].Look.Need = 1000, 1000
	if got, want := NewBoxesView(ss, sts, 60, oneCell).Widths, [NBoxCols]int{16, 18, 5, 5, 11}; got != want {
		t.Errorf("a thousand apps: the widths are %v, want %v", got, want)
	}
	t.Run("every word", func(t *testing.T) {
		t.Parallel()
		hosts := hostsOf("customer-portal-eu-staging", "customer-portal-eu-production", "customer-portal-us-production", "dev", "prod")
		ss, sts := filled(hosts, boxFills()[0])
		n := 0
		for l := LinkTouch; l <= LinkLive+2; l++ {
			for a := AlertsNothingToWatch; a <= AlertsFiring; a++ {
				for who := WhoAsking; who <= WhoNone+1; who++ {
					for i := range sts {
						b := titleStatus(min(l, LinkLive), min(who, WhoNone), ReadFresh, a)
						b.Look, b.Last = sts[i].Look, sts[i].Last
						b.MeOld, b.Unusable = true, l == LinkLive+1
						if l == LinkLive+2 {
							b.Link, b.MeFailedAfterR = LinkRetrying, true
						}
						if who == WhoNone+1 {
							b.Who, b.MeOld = WhoHeld, false
						}
						sts[i] = b
					}
					for _, w := range titleWidths {
						n++
						if msg := boxesFault(ss, sts, w); msg != "" {
							t.Fatalf("link %d, alerts %d, who %d, width %d: %s", l, a, who, w, msg)
						}
					}
				}
			}
		}
		if n != 22*10*7*len(titleWidths) {
			t.Errorf("laid %d lists", n)
		}
	})
}

// TestNoColumnGoneWithRoom: three boxes, one of them with a release of
// 0 to 95 cells, with one short role or three long ones, or every box
// with roles of 9 cells, and a host of 15 cells, 40, 75 or 252, at every
// width from 60 to 120 (ten under -race). A column is absent only where
// the cells left over cannot hold it, and BOX has short names only where
// whole hosts cannot fit beside STATE, APPS, LOOK, ALERTS and AGE. The
// long roles take no other column: the rest are as wide as with roles of
// 14 cells. No release takes more columns than one of 12 cells does, and
// with a longer one every column is as wide as with one of 12. Which
// column goes is 6.8's (boxesFault).
func TestNoColumnGoneWithRoom(t *testing.T) {
	t.Parallel()
	label := strings.Repeat("h", 63)
	for _, host := range []string{"dev.example.com", "customer-portal-eu-staging.example.co.uk", label + ".example.com", label + "." + label + "." + label + "." + label[:60]} {
		hosts := []string{"shop.example.com", host, "prod.example.com"}
		type at struct{ n, w, roles int }
		all := map[at][NBoxCols]int{}
		for n := range 96 {
			for _, w := range titleWidths {
				var by [3][NBoxCols]int
				for i, roles := range [][]wire.RoleHeld{{{Role: "logs", Scope: "app:abcdef"}}, longRoles, {{Role: "logs", Scope: "app:a"}}} {
					var ss []*Session
					var sts []BoxStatus
					for j, h := range hosts {
						rel, held := "v0.8.2", []wire.RoleHeld(nil)
						if j == 1 {
							rel = strings.Repeat("r", n)
						}
						if j == 1 || i == 2 {
							held = roles
						}
						b := titleStatus(LinkLive, WhoHeld, ReadFresh, AlertsQuiet)
						b.Look = BoxLook{Look: LookKnown, Worst: MarkNone}
						ss, sts = append(ss, titleSession(h, rel, false, held...)), append(sts, b)
					}
					if msg := boxesFault(ss, sts, w); msg != "" {
						t.Fatalf("a host of %d, a release of %d, roles %d, width %d: %s", len(host), n, i, w, msg)
					}
					v := NewBoxesView(ss, sts, w, oneCell)
					by[i], all[at{n, w, i}] = v.Widths, v.Widths
					least, left := v.Widths, w-2
					least[BoxColRelease], least[BoxColYou], least[BoxColAge] = max(min(n, 12), len("RELEASE")), []int{14, 14, 9}[i], len("10s")
					for _, x := range v.Widths {
						if x > 0 {
							left -= x + 1
						}
					}
					for c, x := range v.Widths {
						if x == 0 && left > least[c] {
							t.Fatalf("a host of %d, a release of %d, roles %d, width %d: %s is absent with %d cells left, the widths %v", len(host), n, i, w, specHeads[c], left, v.Widths)
						}
					}
					fixed := 2
					for _, x := range v.Widths[BoxColState : BoxColAge+1] {
						fixed += max(x, len("10s")) + 1
					}
					for _, r := range v.Rows {
						if whole := r.Cells[BoxColName].Text() == hosts[r.Box]; whole != (fixed+max(len(host), 16)+1 <= w) {
							t.Fatalf("a host of %d, a release of %d, width %d: BOX is %q", len(host), n, w, r.Cells[BoxColName].Text())
						}
					}
				}
				a, b := by[0], by[1]
				a[BoxColYou], b[BoxColYou] = 0, 0
				if a != b {
					t.Fatalf("a host of %d, a release of %d, width %d: %v with short roles, %v with long", len(host), n, w, by[0], by[1])
				}
			}
		}
		gone := func(w [NBoxCols]int) (n int) {
			for _, x := range w {
				if x == 0 {
					n++
				}
			}
			return n
		}
		for k, got := range all {
			most := all[at{12, k.w, k.roles}]
			if gone(got) > gone(most) || k.n > 12 && got != most {
				t.Fatalf("a host of %d, %+v: the widths are %v, and %v with a release of 12", len(host), k, got, most)
			}
		}
	}
}

// TestBoxesListWideRunes: by a measure that counts 宽 as two cells, a
// release and a scope of 宽 lay the list as ones of two letters for each
// do, no cell is wider than its column, and a longer release of 宽 is cut
// to 12 cells.
func TestBoxesListWideRunes(t *testing.T) {
	t.Parallel()
	twoCells := func(l termtext.Text) int { return oneCell(l) + strings.Count(l.String(), "宽") }
	for w := 60; w <= 120; w++ {
		var views []BoxesView
		for _, two := range []string{"宽", "ab"} {
			hosts := hostsOf("dev", "customer-portal-eu-staging")
			var ss []*Session
			var sts []BoxStatus
			for _, h := range hosts {
				ss = append(ss, titleSession(h, strings.Repeat(two, 5), false, wire.RoleHeld{Role: "viewer", Scope: "app:" + strings.Repeat(two, 9)}))
				sts = append(sts, titleStatus(LinkLive, WhoHeld, ReadFresh, AlertsQuiet))
			}
			views = append(views, NewBoxesView(ss, sts, w, twoCells))
		}
		if views[0].Widths != views[1].Widths {
			t.Errorf("width %d: the widths are %v with 宽, %v with two letters", w, views[0].Widths, views[1].Widths)
		}
		long := titleSession("dev.example.com", strings.Repeat("宽", 9), false)
		rel := NewBoxesView([]*Session{long}, []BoxStatus{titleStatus(LinkLive, WhoHeld, ReadFresh, AlertsQuiet)}, w, twoCells).Rows[0].Cells[BoxColRelease]
		if got := rel.Text(); got != "" && got != "宽宽宽宽宽…" || w == 120 && got == "" {
			t.Errorf("width %d: a release of nine 宽 is drawn %q", w, got)
		}
		for _, r := range views[0].Rows {
			for c, l := range r.Cells {
				if got := twoCells(termtext.From(l.Text())); got > views[0].Widths[c] {
					t.Errorf("width %d: %s is %d cells in a column of %d: %q", w, specHeads[c], got, views[0].Widths[c], l.Text())
				}
			}
		}
	}
}

// TestBoxNamesApart: over generated hosts and rowSets, with the widest
// cells beside them and the narrowest, at every width from 60 to 120
// (ten under -race): two boxes are named alike in BOX only when both
// short names are longer than the column and agree in the head and tail
// the cut keeps, and then BOX has all the cells the other columns can
// give. 6.8's pair reads alike at 60 and is whole at 80.
func TestBoxNamesApart(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(7, 8))
	sets := [][]string{}
	for range 200 {
		sets = append(sets, hostGen(rng))
	}
	for id, hosts := range rowSets() {
		if id != "3000" {
			sets = append(sets, hosts)
		}
	}
	alike := 0
	for _, hosts := range sets {
		short := shortNames(hosts)
		for _, f := range boxFills()[:2] {
			ss, sts := filled(hosts, f)
			for _, w := range titleWidths {
				v := NewBoxesView(ss, sts, w, oneCell)
				n, total := v.Widths[BoxColName], 2
				for _, x := range v.Widths {
					if x > 0 {
						total += x + 1
					}
				}
				for i, a := range v.Rows {
					for _, b := range v.Rows[i+1:] {
						if a.Cells[BoxColName].Text() != b.Cells[BoxColName].Text() {
							continue
						}
						alike++
						if x, y := short[a.Box], short[b.Box]; !alikeHT(x, y, n) || total != w || v.Widths[BoxColAge]+v.Widths[BoxColRelease]+v.Widths[BoxColYou] > 0 {
							t.Fatalf("%s, width %d: %q and %q are both %q, the widths %v", f.name, w, x, y, a.Cells[BoxColName].Text(), v.Widths)
						}
					}
				}
			}
		}
	}
	if alike == 0 {
		t.Error("no two names read alike: the sets are too short")
	}
	ss, sts := filled(hostsOf("customer-portal-eu-staging", "customer-portal-eu-production", "customer-portal-us-production", "dev"), boxFills()[0])
	for w, want := range map[int][]string{
		60: {"customer-p…aging", "customer-p…ction", "customer-p…ction", "dev"},
		80: {"customer-portal-eu-staging", "customer-portal-eu-production", "customer-portal-us-production", "dev"},
	} {
		var got []string
		for _, r := range NewBoxesView(ss, sts, w, oneCell).Rows {
			got = append(got, r.Cells[BoxColName].Text())
		}
		if !slices.Equal(got, want) {
			t.Errorf("width %d: the names are %q, want %q", w, got, want)
		}
	}
}

// needStatus is a status of each BoxNeed, the critical one's mark loud.
//
//exhaustive:enforce
var needStatus = map[BoxNeed]BoxStatus{
	NeedBroken:    needBox(LinkSilent, AlertsQuiet, LookKnown, MarkNone),
	NeedCritical:  needBox(LinkLive, AlertsFiring, LookKnown, MarkNone),
	NeedWarning:   needBox(LinkLive, AlertsQuiet, LookKnown, MarkLook),
	NeedUnsure:    needBox(LinkLive, AlertsNotKnown, LookKnown, MarkNone),
	NeedMoving:    needBox(LinkLive, AlertsQuiet, LookKnown, MarkMoving),
	NeedAsking:    needBox(LinkAsking, AlertsAsking, LookAsking, MarkNone),
	NeedUnwatched: needBox(LinkLive, AlertsNoMonitor, LookKnown, MarkNone),
	NeedNone:      needBox(LinkLive, AlertsQuiet, LookKnown, MarkNone),
}

// needMarks is the mark of each of needStatus.
//
//exhaustive:enforce
var needMarks = map[BoxNeed]Line{
	NeedBroken: {ownC("✖", Bad)}, NeedCritical: {ownC("✖", LoudBad)}, NeedWarning: {ownC("▲", Warn)}, NeedUnsure: {ownC("?", Warn)},
	NeedMoving: {own("⟳")}, NeedAsking: {own("…")}, NeedUnwatched: {ownC("·", Dim)}, NeedNone: nil,
}

func needBox(l Link, a Alerts, k Look, worst Mark) BoxStatus {
	b := rowStatus(l, a, false, true, MarkBroken)
	b.Look = BoxLook{Look: k, Worst: worst}
	return b
}

// TestBoxesSummary: every mix of 0, 1 and 2 boxes of each BoxNeed (6,560
// lists), its boxes in an order of its own. The rows are the needs worst
// first, and within one the run's order, each with its own box's cells.
// The summary is 6.4's: each box counted once; `0 need a look` only when
// every box is NeedNone; and the first form that fits in the width less
// one, else the last. A warning that fires gives its row ▲, loud while it
// is new.
func TestBoxesSummary(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(9, 10))
	lists := 0
	for mix := 1; mix < 6561; mix++ {
		var needs []BoxNeed
		n := make(map[BoxNeed]int)
		for m, need := mix, NeedBroken; need <= NeedNone; m, need = m/3, need+1 {
			n[need] = m % 3
			needs = append(needs, slices.Repeat([]BoxNeed{need}, m%3)...)
		}
		rng.Shuffle(len(needs), func(i, j int) { needs[i], needs[j] = needs[j], needs[i] })
		var ss []*Session
		var sts []BoxStatus
		for i, need := range needs {
			b := needStatus[need]
			b.Look.Apps = i
			ss, sts = append(ss, &Session{Host: "box-" + strconv.Itoa(i) + ".example.com"}), append(sts, b)
		}
		look := n[NeedBroken] + n[NeedCritical] + n[NeedWarning] + n[NeedMoving]
		long, short := "", ""
		switch {
		case look == 1:
			long, short = " · 1 needs a look", " · 1 look"
		case look > 1 || n[NeedNone] == len(needs):
			long, short = fmt.Sprintf(" · %d need a look", look), fmt.Sprintf(" · %d look", look)
		}
		rest := ""
		for _, k := range []struct {
			need BoxNeed
			word string
		}{{NeedUnsure, "not known"}, {NeedAsking, "asking"}, {NeedUnwatched, "not watched"}} {
			if n[k.need] > 0 {
				rest += fmt.Sprintf(" · %d %s", n[k.need], k.word)
			}
		}
		full := fmt.Sprintf("%d boxes%s%s · worst first", len(needs), long, rest)
		mid := strings.TrimSuffix(full, " · worst first")
		last := fmt.Sprintf("%d%s%s", len(needs), short, rest)
		for _, w := range []int{60, 120, len([]rune(full)) + 1, len([]rune(full)), len([]rune(mid)) + 1, len([]rune(mid))} {
			want := last
			for _, f := range []string{mid, full} {
				if len([]rune(f)) <= w-1 {
					want = f
				}
			}
			v := NewBoxesView(ss, sts, w, oneCell)
			if !slices.Equal(cellsOfLine(v.Summary), cellsOfLine(Line{own(want)})) {
				t.Fatalf("%v at %d: %q %v, want %q", needs, w, v.Summary.Text(), v.Summary, want)
			}
			lists++
			if w != 60 {
				continue
			}
			for i, r := range v.Rows {
				if r.Need != needs[r.Box] || i > 0 && (worseOf(v.Rows[i-1].Need, r.Need) != v.Rows[i-1].Need || r.Need == v.Rows[i-1].Need && r.Box < v.Rows[i-1].Box) {
					t.Fatalf("%v: row %d is box %d, need %d, after %+v", needs, i, r.Box, r.Need, v.Rows[max(i-1, 0)])
				}
				if h := r.Cells[BoxColName].Text(); h != ss[r.Box].Host && h != "box-"+strconv.Itoa(r.Box) || r.Cells[BoxColApps].Text() != map[bool]string{true: "…", false: strconv.Itoa(r.Box)}[r.Need == NeedAsking] {
					t.Fatalf("%v: box %d's row is %q with %q apps", needs, r.Box, h, r.Cells[BoxColApps].Text())
				}
				if want := needMarks[needs[r.Box]]; !slices.Equal(cellsOfLine(r.Mark), cellsOfLine(want)) {
					t.Fatalf("%v: box %d's mark is %v, want %v", needs, r.Box, r.Mark, want)
				}
			}
		}
	}
	if lists != 6560*6 {
		t.Errorf("laid %d lists", lists)
	}
	for _, c := range []struct {
		loud  bool
		class Class
	}{{false, Warn}, {true, LoudWarn}} {
		b := rowStatus(LinkLive, AlertsFiring, false, c.loud, MarkLook)
		b.Look = BoxLook{Look: LookKnown, Worst: MarkNone}
		r := NewBoxesView([]*Session{{Host: "dev.example.com"}}, []BoxStatus{b}, 80, oneCell).Rows[0]
		if want := (Line{ownC("▲", c.class)}); !slices.Equal(cellsOfLine(r.Mark), cellsOfLine(want)) {
			t.Errorf("a warning fires, loud %v: the mark is %v, want %v", c.loud, r.Mark, want)
		}
	}
	forty := make([]BoxesRow, 40)
	for i := range forty {
		forty[i].Need = []BoxNeed{NeedBroken, NeedUnsure, NeedAsking, NeedUnwatched}[i%4]
	}
	if got := boxesSummary(forty, 59, oneCell).Text(); got != "40 · 10 look · 10 not known · 10 asking · 10 not watched" || len([]rune(got)) != 56 {
		t.Errorf("forty boxes of four kinds: %q", got)
	}
}
