package model

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/smallhoursorg/motel/client/internal/termtext"
)

// alertsPart is one box's alerts as phase 2's spec's 2.5 adds them up:
// what the box counts, or why it has no count.
type alertsPart struct {
	alerts Alerts
	firing Firing
	loud   bool
	// count says the box has a count: of n, fresh of them new and red the
	// worst critical, of at least so many, or old.
	count             bool
	n, fresh          int
	red, atLeast, old bool
}

var partAt = titleNow.Add(-10 * time.Minute)

// alertsParts is every Alerts state with its values: each reason a count
// is not known, an old answer of no monitor, a critical worst and a
// warning, the box holding more than it sent, new and loud, new and in
// the still half of its second, and new on a box that sent none of what
// it holds, whose own mark is not loud.
var alertsParts = []alertsPart{
	{alerts: AlertsNothingToWatch, firing: Firing{Nothing: true}},
	{alerts: AlertsAsking, firing: Firing{Why: NotAsked}},
	{alerts: AlertsNotKnown, firing: Firing{Why: WasRefused}},
	{alerts: AlertsNotKnown, firing: Firing{Why: Unanswered}},
	{alerts: AlertsNotKnown, firing: Firing{Why: NotAWord}},
	{alerts: AlertsNotKnown, firing: Firing{Why: FailedFirst}},
	{alerts: AlertsNotKnown, firing: Firing{Why: Forgotten}},
	{alerts: AlertsNotKnown, firing: Firing{Why: NoWhoAmI}},
	{alerts: AlertsNoMonitor, firing: Firing{Worst: MarkLook, Off: true, At: partAt}},
	{alerts: AlertsQuiet, firing: Firing{Worst: MarkLook, At: partAt}, count: true},
	{alerts: AlertsQuietOld, firing: Firing{Worst: MarkLook, Old: true, At: partAt}, count: true, old: true},
	{alerts: AlertsQuietOld, firing: Firing{Worst: MarkLook, Off: true, Old: true, At: partAt}, count: true, old: true},
	{alerts: AlertsQuietMore, firing: Firing{Worst: MarkLook, More: true, New: 1, At: partAt}, loud: true, count: true, atLeast: true},
	{alerts: AlertsQuietMoreOld, firing: Firing{Worst: MarkLook, More: true, Old: true, At: partAt}, count: true, atLeast: true, old: true},
	{alerts: AlertsFiring, firing: Firing{N: 1, Worst: MarkLook, At: partAt}, count: true, n: 1},
	{alerts: AlertsFiring, firing: Firing{N: 3, New: 1, Worst: MarkBroken, At: partAt}, loud: true, count: true, n: 3, fresh: 1, red: true},
	{alerts: AlertsFiring, firing: Firing{N: 500, New: 2, More: true, Worst: MarkLook, At: partAt}, count: true, n: 500, fresh: 2, atLeast: true},
	{alerts: AlertsFiringOld, firing: Firing{N: 2, Worst: MarkBroken, Old: true, At: partAt}, count: true, n: 2, red: true, old: true},
	{alerts: AlertsFiringOld, firing: Firing{N: 4, New: 4, Worst: MarkLook, Old: true, At: partAt}, loud: true, count: true, n: 4, fresh: 4, old: true},
}

func (p alertsPart) status() BoxStatus {
	return BoxStatus{Link: LinkLive, Alerts: p.alerts, Firing: p.firing, Loud: p.loud, Now: titleNow, Last: titleNow}
}

func statusesOf(ps []alertsPart) []BoxStatus {
	var sts []BoxStatus
	for _, p := range ps {
		sts = append(sts, p.status())
	}
	return sts
}

// specTotal is the mark's four forms, long to glyph, by 2.5's rules.
func specTotal(ps []alertsPart) [4]Line {
	same := func(c Class, forms ...string) (out [4]Line) {
		for i, f := range forms {
			if f != "" {
				out[i] = Line{ownC(f, c)}
			}
		}
		return out
	}
	var sum alertsPart
	has, monitors := make(map[Alerts]bool), 0
	for _, p := range ps {
		has[p.alerts] = true
		if p.alerts != AlertsNoMonitor {
			monitors++
		}
		sum.count, sum.n, sum.fresh, sum.red = sum.count || p.count, sum.n+p.n, sum.fresh+p.fresh, sum.red || p.red
		sum.atLeast, sum.old, sum.loud = sum.atLeast || p.atLeast, sum.old || p.old, sum.loud || p.loud && p.n > 0
	}
	switch {
	case !sum.count && has[AlertsNotKnown]:
		return same(Warn, "alerts not known", "alerts ?", "?", "?")
	case !sum.count && has[AlertsAsking]:
		return same(Plain, "alerts…", "alerts…", "…", "…")
	case !sum.count && monitors == 0:
		return same(Dim, "no monitor", "", "", "")
	case !sum.count:
		return [4]Line{}
	}
	n, old, news := strconv.Itoa(sum.n), "", ""
	if sum.atLeast || has[AlertsAsking] || has[AlertsNotKnown] {
		n += "+"
	}
	if sum.old {
		old = "?"
	}
	if sum.fresh > 0 {
		news = ", " + strconv.Itoa(sum.fresh) + " new"
	}
	switch {
	case sum.n == 0 && n == "0" && !sum.old:
		return [4]Line{}
	case sum.n == 0:
		return same(Plain, n+old+" firing", n+old, n+old, "?")
	}
	g, c := "▲", Warn
	if sum.red {
		g, c = "✖", Bad
	}
	if sum.loud {
		c = map[Class]Class{Bad: LoudBad, Warn: LoudWarn}[c]
	}
	return same(c, g+" "+n+old+" firing"+news, g+" "+n+old, g+n+old, g+old)
}

func sameLine(a, b Line) bool { return slices.Equal(cellsOfLine(a), cellsOfLine(b)) }

// TestTotal: every pair and triple of alertsParts, in every order,
// against 2.5's rules: how many fire and how many are new are summed, the
// worst is the worst, one box loud makes it loud; a box asking or not
// known leaves no count without its +, an old one none without its ?, and
// no form gives a time. With no count, not known goes before asking, and
// no monitor is said only where no box has one. Then the spec's own
// examples, as text.
func TestTotal(t *testing.T) {
	t.Parallel()
	seen := make(map[Alerts]bool)
	for i, p := range alertsParts {
		seen[p.alerts] = true
		if got := p.firing.alerting().Alerts; got != p.alerts {
			t.Fatalf("part %d: its Firing is state %d, want %d", i, got, p.alerts)
		}
	}
	if len(seen) != 10 {
		t.Fatalf("the parts have %d Alerts states, want 10", len(seen))
	}
	cases := 0
	check := func(ps ...alertsPart) {
		cases++
		m := Total(statusesOf(ps)).Mark()
		want := specTotal(ps)
		for i, got := range []Line{m.Long, m.Short, m.Tiny, m.Glyph} {
			if !sameLine(got, want[i]) {
				t.Fatalf("%+v: form %d is %q %v, want %q %v", ps, i, got.Text(), got, want[i].Text(), want[i])
			}
			if strings.Contains(got.Text(), "ago") {
				t.Fatalf("%+v: %q gives a time", ps, got.Text())
			}
		}
	}
	for _, a := range alertsParts {
		for _, b := range alertsParts {
			check(a, b)
			for _, c := range alertsParts {
				check(a, b, c)
			}
		}
	}
	if cases != 19*19+19*19*19 {
		t.Errorf("%d cases", cases)
	}

	fires := func(n, fresh int, worst Mark, old bool) BoxStatus {
		return Firing{N: n, New: fresh, Worst: worst, Old: old, At: partAt}.alerting()
	}
	none := func(f Firing) BoxStatus { return f.alerting() }
	asking, unknown, off := none(Firing{Why: NotAsked}), none(Firing{Why: WasRefused}), none(Firing{Off: true, At: partAt})
	quiet, nothing := none(Firing{At: partAt}), none(Firing{Nothing: true})
	for _, c := range []struct {
		name string
		sts  []BoxStatus
		want [4]string
	}{
		{"6.12's six", []BoxStatus{fires(1, 0, MarkLook, false), fires(2, 0, MarkBroken, false), quiet, unknown}, [4]string{"✖ 3+ firing", "✖ 3+", "✖3+", "✖"}},
		{"6.12's two that stopped", []BoxStatus{fires(1, 0, MarkLook, true), fires(2, 0, MarkBroken, true), quiet}, [4]string{"✖ 3? firing", "✖ 3?", "✖3?", "✖?"}},
		{"some answered", []BoxStatus{fires(1, 0, MarkLook, false), asking}, [4]string{"▲ 1+ firing", "▲ 1+", "▲1+", "▲"}},
		{"none firing beside one asking", []BoxStatus{quiet, asking}, [4]string{"0+ firing", "0+", "0+", "?"}},
		{"one new, one old, one asking", []BoxStatus{fires(1, 1, MarkLook, false), fires(1, 0, MarkLook, true), asking}, [4]string{"▲ 2+? firing, 1 new", "▲ 2+?", "▲2+?", "▲?"}},
		{"not known beside asking", []BoxStatus{asking, unknown, off}, [4]string{"alerts not known", "alerts ?", "?", "?"}},
		{"asking beside no monitor", []BoxStatus{off, asking}, [4]string{"alerts…", "alerts…", "…", "…"}},
		{"no box has a monitor", []BoxStatus{off, off}, [4]string{"no monitor", "", "", ""}},
		{"a monitor not known of", []BoxStatus{off, nothing}, [4]string{}},
		{"all quiet", []BoxStatus{quiet, off, nothing}, [4]string{}},
	} {
		m := Total(c.sts).Mark()
		if got := [4]string{m.Long.Text(), m.Short.Text(), m.Tiny.Text(), m.Glyph.Text()}; got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// allSide is a right side under all: what each box's status is for it,
// the prompt, and its words for n boxes.
type allSide struct {
	name   string
	box    func(i int, b *BoxStatus)
	prompt Line
	want   func(n int) Seg
}

// wideCells counts the marks, and one letter of each right side, as two
// cells: a rune is not a cell. The widest prompt still fits 60.
func wideCells(t termtext.Text) int {
	n := oneCell(t)
	for _, r := range t.String() {
		if strings.ContainsRune("✖▲xkK", r) {
			n++
		}
	}
	return n
}

var allSides = []allSide{
	{"every box live", func(int, *BoxStatus) {}, nil, func(n int) Seg { return own(fmt.Sprintf("%d of %d boxes answer", n, n)) }},
	{"the first silent", func(i int, b *BoxStatus) { b.Link = firstLink(i, LinkSilent, LinkLive) }, nil,
		func(n int) Seg { return ownC(fmt.Sprintf("%d of %d boxes answer", n-1, n), Warn) }},
	{"the first asked", func(i int, b *BoxStatus) { b.Link = firstLink(i, LinkAsking, LinkLive) }, nil,
		func(n int) Seg { return own(fmt.Sprintf("%d of %d boxes answer", n-1, n)) }},
	{"every box asked", func(_ int, b *BoxStatus) { b.Link = LinkAsking }, nil, func(int) Seg { return own("asking…") }},
	{"every box paused, its alerts read", func(_ int, b *BoxStatus) { b.Link = LinkPaused }, nil,
		func(int) Seg { return ownC("PAUSED (idle 10m), alerts still read: any key resumes", Warn) }},
	{"paused, the first silent", func(i int, b *BoxStatus) { b.Link = firstLink(i, LinkSilent, LinkPaused) }, nil,
		func(int) Seg { return ownC("PAUSED (idle 10m): any key resumes", Warn) }},
	{"the widest prompt", func(i int, b *BoxStatus) { b.Link = firstLink(i, LinkSigning, LinkPaused) },
		Line{ownC("waiting 59s for the key to sign for acme-web-api-…staging", Warn)},
		func(int) Seg { return ownC("waiting 59s for the key to sign for acme-web-api-…staging", Warn) }},
	{"a short prompt", func(int, *BoxStatus) {}, Line{ownC("TOUCH YOUR KEY to sign for dev", Warn)},
		func(int) Seg { return ownC("TOUCH YOUR KEY to sign for dev", Warn) }},
}

func firstLink(i int, first, rest Link) Link {
	if i == 0 {
		return first
	}
	return rest
}

// specLefts are 6.1's forms of the left side, in its order.
func specLefts(mark [4]Line, n int, demo bool) []Line {
	line := func(parts ...Line) (out Line) {
		for _, p := range parts {
			if len(out) > 0 && len(p) > 0 {
				out = append(out, own(" · "))
			}
			out = append(out, p...)
		}
		return out
	}
	motel, sample, all := Line{ownC("motel", Strong)}, Line(nil), Line{own(fmt.Sprintf("all %d boxes", n))}
	if demo {
		sample = Line{ownC("SAMPLE DATA", Warn)}
	}
	return []Line{line(mark[0], motel, sample, all), line(mark[1], motel, sample, all), line(mark[2], sample, all), mark[3], nil}
}

// TestAllTitle: every form of the mark × every right side × 2, 6 and 40
// boxes, sample data or not, at titleWidths, and 1,000 boxes at 60 and
// 120, each measured by one cell a rune and by wideCells: the right side is
// whole, and the left is the first of 6.1's forms that fits beside it, text
// and class, so no part is ever cut. At 60, by one cell a rune, the number
// of boxes is left out only beside a pause's words or a prompt.
func TestAllTitle(t *testing.T) {
	t.Parallel()
	marks := [][]alertsPart{}
	for _, p := range alertsParts {
		marks = append(marks, []alertsPart{p})
	}
	marks = append(marks, []alertsPart{alertsParts[16], alertsParts[18]}, // ▲504+?, 6 new
		slices.Repeat([]alertsPart{alertsParts[16], alertsParts[17]}, 500)) // the widest tiny form: ✖10040+? of 40 boxes
	quiet := alertsParts[9]
	for _, s := range allSides {
		if s.name == "the widest prompt" && s.prompt.Width(oneCell) != 57 {
			t.Errorf("the widest prompt is %d cells, want 57", s.prompt.Width(oneCell))
		}
		if l := (Line{s.want(2)}); l.Width(wideCells) != l.Width(oneCell)+1 {
			t.Errorf("%s: the right side is %d cells by wideCells, %d by oneCell", s.name, l.Width(wideCells), l.Width(oneCell))
		}
	}
	cases := 0
	for _, n := range []int{2, 6, 40, 1000} {
		widths := titleWidths
		if n == 1000 {
			widths = []int{60, 120}
		}
		for _, side := range allSides {
			for _, ps := range marks {
				ps = slices.Clone(ps[:min(n, len(ps))])
				for len(ps) < n {
					ps = append(ps, quiet)
				}
				sts := statusesOf(ps)
				for i := range sts {
					side.box(i, &sts[i])
				}
				for _, demo := range []bool{false, true} {
					lefts, wantRight := specLefts(specTotal(ps), n, demo), Line{side.want(n)}
					for _, wide := range []bool{false, true} {
						cells := oneCell
						if wide {
							cells = wideCells
						}
						for _, w := range widths {
							cases++
							what := fmt.Sprintf("%s, %d boxes, demo %v, the first box's alerts %d, at %d, wide %v", side.name, n, demo, ps[0].alerts, w, wide)
							left, right := AllTitle(sts, demo, side.prompt, w, cells)
							if !sameLine(right, wantRight) {
								t.Fatalf("%s: the right side is %q %v, want %q", what, right.Text(), right, wantRight.Text())
							}
							at := slices.IndexFunc(lefts, func(l Line) bool { return l.Width(cells)+1+right.Width(cells) <= w })
							if !sameLine(left, lefts[at]) {
								t.Fatalf("%s: the left side is %q %v, want %q", what, left.Text(), left, lefts[at].Text())
							}
							if w == 60 && !wide && at > 2 && n <= 40 && side.prompt == nil && !strings.HasPrefix(right.Text(), "PAUSED") {
								t.Fatalf("%s: %q does not say how many boxes", what, left.Text())
							}
						}
					}
				}
			}
		}
	}
	if want := 8 * 21 * 2 * 2 * (3*len(titleWidths) + 2); cases != want {
		t.Errorf("%d cases, want %d", cases, want)
	}
}

// specAnswering is 6.1's table of what each Link is in the count.
//
//exhaustive:enforce
var specAnswering = map[Link]string{
	LinkLive: "answers", LinkBack: "answers", LinkRefused: "answers",
	LinkAsking: "asked", LinkTouch: "asked", LinkSigning: "asked", LinkRetrying: "asked",
	LinkSignedOut: "neither", LinkNotSigned: "neither", LinkBadCert: "neither", LinkOtherKey: "neither", LinkSlowed: "neither",
	LinkUnheardSilent: "neither", LinkSilent: "neither", LinkUnheard: "neither", LinkSlow: "neither", LinkWaiting: "neither", LinkRefusedFirst: "neither",
	LinkPaused: "paused", LinkPausedBlind: "paused blind",
}

// linkStatus is a box's Link with what the count reads beside it, and
// what 6.1 says the box is in the count.
type linkStatus struct {
	b    BoxStatus
	part string
}

// linkStatuses is every Link with its last answer 65 s old, just older,
// 66 s old and never; whoami failed after r or not; and, for the Links
// 6.6 names, with answers that are not usable.
func linkStatuses() []linkStatus {
	var out []linkStatus
	for l := LinkTouch; l <= LinkLive; l++ {
		for _, last := range []time.Time{titleNow.Add(-65 * time.Second), titleNow.Add(-65*time.Second - 1), titleNow.Add(-66 * time.Second), {}} {
			for _, failed := range []bool{false, true} {
				for _, unusable := range []bool{false, true} {
					if unusable && l != LinkLive && l != LinkBack {
						continue
					}
					part := specAnswering[l]
					if part == "answers" && (unusable || last.Before(titleNow.Add(-65*time.Second))) || l == LinkRetrying && failed {
						part = "neither"
					}
					b := BoxStatus{Link: l, Now: titleNow, Last: last, MeFailedAfterR: failed, Unusable: unusable, Alerts: AlertsQuiet}
					out = append(out, linkStatus{b, part})
				}
			}
		}
	}
	return out
}

// TestAllTitleCount: 6.1's count for each of linkStatuses, first, second
// or last beside two boxes that answer, and beside one that answers and
// one still asked: its words, a warning only where a box is neither. Then
// three boxes stopped: the count, for each of the four stops.
func TestAllTitleCount(t *testing.T) {
	t.Parallel()
	live := BoxStatus{Link: LinkLive, Now: titleNow, Last: titleNow}
	asked := BoxStatus{Link: LinkAsking, Now: titleNow}
	all := linkStatuses()
	if len(all) != 20*4*2+2*4*2 {
		t.Fatalf("%d statuses", len(all))
	}
	for _, s := range all {
		for at := range 3 {
			for _, second := range []BoxStatus{live, asked} {
				sts := slices.Insert([]BoxStatus{live, second}, at, s.b)
				n := 1
				if second.Link == LinkLive {
					n++
				}
				want := ownC("PAUSED (idle 10m): any key resumes", Warn)
				switch s.part {
				case "answers":
					want = own(fmt.Sprintf("%d of 3 boxes answer", n+1))
				case "asked":
					want = own(fmt.Sprintf("%d of 3 boxes answer", n))
				case "neither":
					want = ownC(fmt.Sprintf("%d of 3 boxes answer", n), Warn)
				}
				if _, got := AllTitle(sts, false, nil, 120, oneCell); !sameLine(got, Line{want}) {
					t.Errorf("link %d, last %v, failed after r %v, unusable %v: %q %v, want %q", s.b.Link, titleNow.Sub(s.b.Last), s.b.MeFailedAfterR, s.b.Unusable, got.Text(), got, want.T.String())
				}
			}
		}
	}
	for _, l := range []Link{LinkSignedOut, LinkNotSigned, LinkBadCert, LinkOtherKey} {
		b := BoxStatus{Link: l, Now: titleNow, Last: titleNow}
		if _, got := AllTitle([]BoxStatus{b, b, b}, false, nil, 120, oneCell); !sameLine(got, Line{ownC("0 of 3 boxes answer", Warn)}) {
			t.Errorf("every box at link %d: %q %v", l, got.Text(), got)
		}
	}
}

// TestNoHostReadsAsAll: the title of a box whose host begins all. never
// has the words that name every box, at any Link, Alerts and width.
func TestNoHostReadsAsAll(t *testing.T) {
	t.Parallel()
	words := regexp.MustCompile(`all \d+ boxes`)
	for _, host := range []string{"all.example.com", "all.6.boxes", "all-6-boxes.example.com", "all.6-boxes-and-a-very-long-name-that-is-cut.example.com"} {
		s := titleSession(host, "v0.8.2", false)
		for l := LinkTouch; l <= LinkLive; l++ {
			for a := AlertsNothingToWatch; a <= AlertsFiring; a++ {
				b := titleStatus(l, WhoHeld, ReadFresh, a)
				for _, w := range titleWidths {
					if left, right := s.TitleFit(b, nil, w, oneCell); words.MatchString(left.Text() + right.Text()) {
						t.Fatalf("%q at link %d, alerts %d, %d: %q %q", host, l, a, w, left.Text(), right.Text())
					}
				}
			}
		}
	}
}

// TestAllSpeaksForAll: three boxes in one state, then one of them, in
// each place, in every other: linkStatuses × alertsParts, the parts by
// turns. Each sentence of the title is held to what must be true, and of
// which boxes, whether it is drawn or not.
func TestAllSpeaksForAll(t *testing.T) {
	t.Parallel()
	type box struct {
		linkStatus
		alertsPart
	}
	every := func(bs []box, f func(box) bool) bool {
		return !slices.ContainsFunc(bs, func(b box) bool { return !f(b) })
	}
	some := slices.ContainsFunc[[]box]
	// number is the number before after in s, -1 for none.
	number := func(s, after string) int {
		before, _, ok := strings.Cut(s, after)
		if !ok {
			return -1
		}
		f := strings.Fields(before)
		n, err := strconv.Atoi(strings.TrimRight(f[len(f)-1], "+?"))
		if err != nil {
			t.Fatalf("no number before %q in %q", after, s)
		}
		return n
	}
	counted := func(b box) bool { return b.count }
	is := func(a Alerts) func(box) bool { return func(b box) bool { return b.alerts == a } }
	part := func(p string) func(box) bool { return func(b box) bool { return b.part == p } }
	paused := func(b box) bool { return b.part == "paused" || b.part == "paused blind" }
	unread := func(b box) bool { return b.alerts == AlertsAsking || b.alerts == AlertsNotKnown }
	fires := func(b box) bool { return b.n > 0 }
	sentences := []struct {
		name  string
		drawn func(left, right string) bool
		holds func(bs []box) bool
	}{
		{"no mark: every box is quiet, without a monitor or with nothing to watch, and not all without a monitor",
			func(l, _ string) bool { return l == "motel · all 3 boxes" },
			func(bs []box) bool {
				return !every(bs, is(AlertsNoMonitor)) && every(bs, func(b box) bool {
					return b.alerts == AlertsQuiet || b.alerts == AlertsNoMonitor || b.alerts == AlertsNothingToWatch
				})
			}},
		{"no monitor: every box", func(l, _ string) bool { return strings.HasPrefix(l, "no monitor · ") },
			func(bs []box) bool { return every(bs, is(AlertsNoMonitor)) }},
		{"alerts not known: one is, and none has a count", func(l, _ string) bool { return strings.HasPrefix(l, "alerts not known · ") },
			func(bs []box) bool { return some(bs, is(AlertsNotKnown)) && !some(bs, counted) }},
		{"alerts…: one is asking, none is not known, and none has a count", func(l, _ string) bool { return strings.HasPrefix(l, "alerts… · ") },
			func(bs []box) bool {
				return some(bs, is(AlertsAsking)) && !some(bs, is(AlertsNotKnown)) && !some(bs, counted)
			}},
		{"a count of none: none fires, and one is not known to be all", func(l, _ string) bool { return strings.HasPrefix(l, "0") },
			func(bs []box) bool {
				return some(bs, counted) && !some(bs, fires) && some(bs, func(b box) bool { return unread(b) || b.atLeast || b.old })
			}},
		{"+: a count, and a box asking, not known, or holding more than it sent", func(l, _ string) bool { return strings.Contains(l, "+") },
			func(bs []box) bool {
				return some(bs, counted) && some(bs, func(b box) bool { return unread(b) || b.atLeast })
			}},
		{"? after a count: a box's is old", func(l, _ string) bool { return strings.Contains(l, "? firing") },
			func(bs []box) bool { return some(bs, func(b box) bool { return b.old }) }},
		{"✖: a critical alert fires on a box", func(l, _ string) bool { return strings.HasPrefix(l, "✖ ") },
			func(bs []box) bool { return some(bs, func(b box) bool { return b.red }) }},
		{"▲: some fire, none of them critical", func(l, _ string) bool { return strings.HasPrefix(l, "▲ ") },
			func(bs []box) bool { return some(bs, fires) && !some(bs, func(b box) bool { return b.red }) }},
		{"PAUSED, alerts still read: every box", func(_, r string) bool { return r == "PAUSED (idle 10m), alerts still read: any key resumes" },
			func(bs []box) bool { return every(bs, part("paused")) }},
		{"PAUSED: a box is, and not every one with its alerts read", func(_, r string) bool { return r == "PAUSED (idle 10m): any key resumes" },
			func(bs []box) bool { return some(bs, paused) && !every(bs, part("paused")) }},
		{"asking…: every box", func(_, r string) bool { return r == "asking…" },
			func(bs []box) bool { return every(bs, part("asked")) }},
		{"3 of 3 boxes answer: every box", func(_, r string) bool { return r == "3 of 3 boxes answer" },
			func(bs []box) bool { return every(bs, part("answers")) }},
	}
	drawn := make([]int, len(sentences))
	hold := func(bs ...box) {
		sts := make([]BoxStatus, len(bs))
		for i, b := range bs {
			sts[i] = b.b
			sts[i].Alerts, sts[i].Firing, sts[i].Loud = b.alerts, b.firing, b.loud
		}
		l, r := AllTitle(sts, false, nil, 200, oneCell)
		left, right := l.Text(), r.Text()
		for i, s := range sentences {
			said := s.drawn(left, right)
			if said != s.holds(bs) {
				t.Fatalf("%q %q of %+v: %q is drawn %v", left, right, bs, s.name, said)
			}
			if said {
				drawn[i]++
			}
		}
		firing, news, answer := 0, 0, 0
		for _, b := range bs {
			firing, news = firing+b.n, news+b.fresh
			if b.part == "answers" {
				answer++
			}
		}
		if n := number(left, " firing"); n >= 0 && n != firing {
			t.Fatalf("%q of %+v: %d fire", left, bs, firing)
		}
		if n := max(number(left, " new"), 0); n != news {
			t.Fatalf("%q of %+v: %d are new", left, bs, news)
		}
		if n := number(right, " of 3 boxes answer"); n >= 0 && n != answer {
			t.Fatalf("%q of %+v: %d answer", right, bs, answer)
		}
	}
	links, cases := linkStatuses(), 0
	for i, base := range links {
		for j, other := range links {
			a, b := box{base, alertsParts[(i+j)%19]}, box{other, alertsParts[j%19]}
			hold(slices.Insert([]box{a, a}, (i+j)%3, b)...)
			hold(a, a, a)
			cases += 2
		}
	}
	for i, base := range alertsParts {
		for j, other := range alertsParts {
			for at := range 3 {
				a, b := box{links[(i*7+j)%len(links)], base}, box{links[(j*5+at)%len(links)], other}
				hold(slices.Insert([]box{a, a}, at, b)...)
				cases++
			}
		}
	}
	if cases != 2*176*176+3*19*19 {
		t.Errorf("%d cases", cases)
	}
	for i, s := range sentences {
		if drawn[i] == 0 {
			t.Errorf("no case draws %q", s.name)
		}
	}
}
