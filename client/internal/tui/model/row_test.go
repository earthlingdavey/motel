package model

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// rowStatus is a status at titleNow: link l, alerts a, the stop screen
// up or not, Loud or not, and two alerts firing whose worst is worst
// (none counted in the quiet states); a fresh list, none of whose apps
// needs a look.
func rowStatus(l Link, a Alerts, stop, loud bool, worst Mark) BoxStatus {
	b := BoxStatus{Link: l, Alerts: a, StopUp: stop, Loud: loud, Now: titleNow, Look: BoxLook{Look: LookKnown, Apps: 12, Worst: MarkNone}}
	b.Firing = Firing{Why: Known, N: 2, Worst: worst, At: titleNow.Add(-10 * time.Minute)}
	if a == AlertsQuiet || a == AlertsQuietOld || a == AlertsQuietMore || a == AlertsQuietMoreOld {
		b.Firing.N = 0
	}
	return b
}

// specLinkReasons and specAlertsReasons are section 2.3's two tables
// of the phase 1 spec, as it writes them: the states that give each
// reason.
var specLinkReasons = map[RowMark][]Link{
	RowBroken:     {LinkSignedOut, LinkNotSigned, LinkBadCert, LinkOtherKey, LinkUnheardSilent, LinkSilent, LinkRefusedFirst, LinkRetrying},
	RowLinkUnsure: {LinkSlowed, LinkUnheard, LinkSlow, LinkWaiting, LinkPausedBlind, LinkRefused},
	RowAsking:     {LinkAsking},
	RowQuiet:      {LinkTouch, LinkSigning, LinkPaused, LinkBack, LinkLive},
}

var specAlertsReasons = map[RowMark][]Alerts{
	RowFiring:      {AlertsFiring, AlertsFiringOld},
	RowCountUnsure: {AlertsNotKnown, AlertsQuietOld, AlertsQuietMore, AlertsQuietMoreOld},
	RowAsking:      {AlertsAsking},
	RowUnwatched:   {AlertsNoMonitor, AlertsNothingToWatch},
	RowQuiet:       {AlertsQuiet},
}

func reasons[S comparable](t *testing.T, table map[RowMark][]S, n int) map[S]RowMark {
	t.Helper()
	out := map[S]RowMark{}
	for m, states := range table {
		for _, s := range states {
			if _, ok := out[s]; ok {
				t.Fatalf("%v is in the spec's table twice", s)
			}
			out[s] = m
		}
	}
	if len(out) != n {
		t.Fatalf("the spec's table holds %d states, want %d", len(out), n)
	}
	return out
}

// titleLoud says the title's mark is drawn reversed.
func titleLoud(b BoxStatus) bool {
	for _, s := range b.Mark().Glyph {
		if s.C == LoudBad || s.C == LoudWarn {
			return true
		}
	}
	return false
}

func lineLoud(l Line) bool {
	return slices.ContainsFunc(l, func(s Seg) bool { return s.C == LoudBad || s.C == LoudWarn })
}

// eachRowStatus walks every Link × Alerts × the stop screen × Loud,
// the worst alert critical or a warning in turn; and a pause with nothing
// to watch with whoami's answer old as well.
func eachRowStatus(f func(BoxStatus)) {
	for l := LinkTouch; l <= LinkLive; l++ {
		for a := AlertsNothingToWatch; a <= AlertsFiring; a++ {
			worst := []Mark{MarkBroken, MarkLook}[(int(l)+int(a))%2]
			for _, stop := range []bool{false, true} {
				for _, loud := range []bool{false, true} {
					f(rowStatus(l, a, stop, loud, worst))
				}
			}
		}
	}
	for _, stop := range []bool{false, true} {
		for _, loud := range []bool{false, true} {
			b := rowStatus(LinkPausedBlind, AlertsNothingToWatch, stop, loud, MarkLook)
			b.MeOld = true
			f(b)
		}
	}
}

// specLink is the reason b's link gives: 2.3's, but for a pause with
// nothing to watch, which gives none while whoami's answer is not old
// (phase 2's spec, section 14).
func specLink(links map[Link]RowMark, b BoxStatus) RowMark {
	if b.Link == LinkPausedBlind && b.Alerts == AlertsNothingToWatch && !b.MeOld {
		return RowQuiet
	}
	return links[b.Link]
}

// TestRowMarkOfEveryStatus: every Link × Alerts × the stop screen ×
// Loud (804 statuses) against section 2.3's two tables and 5.1's: the
// mark is the stop screen's, else the worse reason; nothing is drawn
// only when a fresh count of none stands beside a link that gives no
// reason and no stop screen; where the alerts give the mark, the cell
// is the title's glyph form, text and class; the stop screen draws ✖.
// The cell is the RowMark's own: TestRowDrawsTheNeed has the box's.
func TestRowMarkOfEveryStatus(t *testing.T) {
	t.Parallel()
	links := reasons(t, specLinkReasons, int(LinkLive)+1)
	alerts := reasons(t, specAlertsReasons, int(AlertsFiring)+1)
	n := 0
	eachRowStatus(func(b BoxStatus) {
		n++
		what := fmt.Sprintf("link %d alerts %d stop %v loud %v", b.Link, b.Alerts, b.StopUp, b.Loud)
		want := min(specLink(links, b), alerts[b.Alerts])
		if b.StopUp {
			want = RowBroken
		}
		if got := b.Row(); got != want {
			t.Fatalf("%s: the row's mark is %d, want %d", what, got, want)
		}
		cell, g := b.onRow().drawn(), b.Mark().Glyph
		base := Plain
		var text string
		//exhaustive:enforce
		switch want {
		case RowBroken:
			text, base = "✖", Bad
		case RowFiring, RowCountUnsure:
			if cell.Text() != g.Text() || len(cell) != 1 || len(g) != 1 || cell[0].C != g[0].C {
				t.Fatalf("%s: the row draws %q %v where the title's glyph is %q %v", what, cell.Text(), cell, g.Text(), g)
			}
			return
		case RowLinkUnsure:
			text, base = "?", Warn
		case RowAsking:
			text = "…"
		case RowUnwatched:
			text, base = "·", Dim
		case RowQuiet:
		}
		if alerts[b.Alerts] == want && want == RowAsking && cell.Text() != g.Text() {
			t.Fatalf("%s: the row draws %q where the title's glyph is %q", what, cell.Text(), g.Text())
		}
		if text == "" {
			if cell != nil || b.Alerts != AlertsQuiet || b.StopUp || links[b.Link] != RowQuiet {
				t.Fatalf("%s: the row draws %q", what, cell.Text())
			}
			return
		}
		if titleLoud(b) {
			base = loud(base)
		}
		if len(cell) != 1 || cell.Text() != text || cell[0].C != base {
			t.Fatalf("%s: the row draws %q %v, want %q in %d", what, cell.Text(), cell, text, base)
		}
	})
	if n != 804 {
		t.Errorf("walked %d statuses, want 804", n)
	}
}

// needStatuses walks every status of TestBoxNeedOfEveryStatus.
func needStatuses(f func(BoxStatus)) {
	eachRowStatus(func(b BoxStatus) {
		for _, worst := range []Mark{MarkBroken, MarkLook} {
			b.Firing.Worst = worst
			for _, l := range looks() {
				b.Look = l
				f(b)
			}
		}
	})
}

// marksDrawn is a status for each mark a box can have, by its need and
// its cells, text and class.
func marksDrawn(t *testing.T) []BoxStatus {
	t.Helper()
	seen := map[string]bool{}
	var out []BoxStatus
	needStatuses(func(b BoxStatus) {
		if key := fmt.Sprint(b.marked().need, cellsOfLine(b.RowCell())); !seen[key] {
			seen[key] = true
			out = append(out, b)
		}
	})
	if len(out) != 16 {
		t.Fatalf("%d marks, want 16", len(out))
	}
	return out
}

// TestRowDrawsTheNeed: over the 28,944 statuses of
// TestBoxNeedOfEveryStatus the row draws after a box's name, selected or
// not, the cells the list draws before it, text and class. Help has as
// many words as there are needs, those at each need's place in specNeeds
// led by the mark drawn for it; which words they are TestHelpOfSeveral
// holds. Of every two marks a count of boxes left out, at each side and
// in each order, draws the one whose need specNeeds has first, whatever
// its RowMark, and is loud where either is.
func TestRowDrawsTheNeed(t *testing.T) {
	t.Parallel()
	const ex = ".example.com"
	two := []string{"dev" + ex, "prod" + ex}
	quiet := rowPool[0]
	s := titleSession(two[0], "v0.8.2", false)
	words := strings.Split(RowWords(), "; ")
	n := 0
	needStatuses(func(b BoxStatus) {
		n++
		list := cellsOfLine(NewBoxesView([]*Session{s}, []BoxStatus{b}, 80, oneCell).Rows[0].Mark)
		r, err := readBack(BoxRow(two, []BoxStatus{b, b}, 0, 80, oneCell), 2)
		if err != nil || len(r.slots) != 2 {
			t.Fatalf("%+v: %v, %d marks", b, err, len(r.slots))
		}
		want := append(slices.Clone(list), rowCell{r: ' '}, rowCell{r: ' '})[:2]
		for i, got := range r.slots {
			if !slices.Equal(got, want) {
				t.Fatalf("%+v: box %d's mark on the row is %q %v, the list's %q %v", b, i, cellText(got), got, cellText(want), want)
			}
		}
		says := "no mark"
		if len(list) > 0 {
			says = string(list[0].r)
		}
		at := slices.IndexFunc(specNeeds, func(s specNeed) bool { return s.need == b.marked().need })
		if !strings.HasPrefix(words[at], says) {
			t.Fatalf("%+v draws %q, which help's words for its need do not lead with: %q", b, cellText(list), words[at])
		}
	})
	if n != (20*10+1)*2*2*2*18 || len(words) != len(specNeeds) {
		t.Errorf("walked %d statuses, help has words for %d needs", n, len(words))
	}
	three := hostsOf(strings.Repeat("a", 63), strings.Repeat("b", 63), strings.Repeat("c", 63))
	f := formOf(three, 60)
	marks := marksDrawn(t)
	for _, a := range marks {
		for _, b := range marks {
			for at, sts := range map[int][]BoxStatus{0: {quiet, a, b}, 2: {a, b, quiet}} {
				if l, msg := laidRow(f, sts, at, 60); msg != "" || !strings.Contains(l.Text(), "+2") {
					t.Fatalf("a count of two: %q: %s", l.Text(), msg)
				}
			}
		}
	}

}

// TestMarksMoveNoName: for 2 to 40 boxes (nine of the numbers under
// -race), named whole, short or cut, at every width and all, the
// first, the middle and the last box selected, the row with each mark on
// every box, and with the widest on the selected box alone (under all the
// first), is the row with no mark but for the marks.
func TestMarksMoveNoName(t *testing.T) {
	t.Parallel()
	quiet := rowPool[0]
	texts := map[string]BoxStatus{}
	for _, b := range marksDrawn(t) {
		texts[b.RowCell().Text()] = b
	}
	if len(texts) != 9 {
		t.Errorf("%d texts of marks, want 9", len(texts))
	}
	unmarked := strings.NewReplacer("✖", " ", "▲", " ", "?", " ", "⟳", " ", "…", " ", "·", " ")
	for _, name := range []string{"b%d.io", "box-%02d.example.com", strings.Repeat("a", 25) + "-%02d-" + strings.Repeat("b", 25) + ".example.com"} {
		for n := 2; n <= 40; n++ {
			if !everySelection && n > 7 && n != 9 && n != 20 && n != 40 {
				continue
			}
			hosts, none := make([]string, n), slices.Repeat([]BoxStatus{quiet}, n)
			for i := range hosts {
				hosts[i] = fmt.Sprintf(name, i)
			}
			for _, w := range titleWidths {
				for _, at := range []int{-1, 0, n / 2, n - 1} {
					want := unmarked.Replace(BoxRow(hosts, none, at, w, oneCell).Text())
					hold := func(what string, sts []BoxStatus) {
						if got := BoxRow(hosts, sts, at, w, oneCell).Text(); unmarked.Replace(got) != want {
							t.Fatalf("%d boxes at %d, box %d selected, %s: %q moves %q", n, w, at, what, got, want)
						}
					}
					for text, b := range texts {
						hold("every box "+text, slices.Repeat([]BoxStatus{b}, n))
					}
					one := slices.Clone(none)
					one[max(at, 0)] = texts["✖?"]
					hold("the selected box alone ✖?", one)
				}
			}
		}
	}
}

// rowCell is one cell of a drawn row.
type rowCell struct {
	r rune
	c Class
}

func cellsOfLine(l Line) []rowCell {
	var out []rowCell
	for _, s := range l {
		for _, r := range s.T.String() {
			out = append(out, rowCell{r, s.C})
		}
	}
	return out
}

func cellText(cs []rowCell) string {
	var b strings.Builder
	for _, c := range cs {
		b.WriteRune(c.r)
	}
	return b.String()
}

// readRow is a drawn row read back by section 6's rules 1 to 3: all or
// [all], then items gap apart, each a word, a space and two cells for
// its mark; the first may be a count ‹+N, the last +N›. end is the items'
// last cell, counted from the first item.
type readRow struct {
	all         []rowCell
	left, right int
	leftSlot    []rowCell
	rightSlot   []rowCell
	counts      []rowCell
	names       [][]rowCell
	slots       [][]rowCell
	end         int
}

func readBack(l Line, gap int) (readRow, error) {
	cs := cellsOfLine(l)
	var r readRow
	n := slices.IndexFunc(cs, func(c rowCell) bool { return c.r == ' ' })
	if n < 0 || strings.Trim(cellText(cs[:n]), "[]") != "all" || cellText(cs[n:n+gap]) != strings.Repeat(" ", gap) {
		return r, fmt.Errorf("the row does not begin with all and %d blank cells", gap)
	}
	r.all, cs = cs[:n], cs[n+gap:]
	pos := 0
	for first := true; ; first = false {
		start := pos
		for pos < len(cs) && cs[pos].r != ' ' {
			pos++
		}
		word := cellText(cs[start:pos])
		if word == "" || pos+3 > len(cs) {
			return r, fmt.Errorf("no item at cell %d", start)
		}
		slot := cs[pos+1 : pos+3]
		pos += 3
		r.end = pos
		switch {
		case strings.HasPrefix(word, "‹+"):
			n, err := strconv.Atoi(strings.TrimPrefix(word, "‹+"))
			if !first || err != nil || n < 1 {
				return r, fmt.Errorf("count %q at cell %d", word, start)
			}
			r.left, r.leftSlot = n, slot
			r.counts = append(r.counts, cs[start:start+len([]rune(word))]...)
		case strings.HasSuffix(word, "›"):
			n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(word, "+"), "›"))
			if err != nil || n < 1 {
				return r, fmt.Errorf("count %q at cell %d", word, start)
			}
			r.right, r.rightSlot = n, slot
			r.counts = append(r.counts, cs[start:start+len([]rune(word))]...)
		default:
			if r.right > 0 {
				return r, fmt.Errorf("%q after the right count", word)
			}
			r.names, r.slots = append(r.names, cs[start:start+len([]rune(word))]), append(r.slots, slot)
		}
		next := pos + gap
		if next >= len(cs)-6 || strings.TrimSpace(cellText(cs[pos:next])) != "" || cs[next].r == ' ' {
			break
		}
		if r.right > 0 {
			return r, fmt.Errorf("an item after the right count at cell %d", next)
		}
		pos = next
	}
	return r, nil
}

// rowForm is what section 6 gives a row of hosts at width w: the gap,
// the room, n, and each form's names (short names by shortNames, which
// TestRowNames holds to rule 6).
type rowForm struct {
	gap, room, n int
	forms        [3][]string
}

func formOf(hosts []string, w int) rowForm {
	f := rowForm{gap: 1, room: w - 13}
	if w >= 80 {
		f.gap, f.room = 2, w-14
	}
	digits := len(strconv.Itoa(max(len(hosts)-1, 0)))
	f.n = f.room - 5 - 2*(2+digits+3+f.gap)
	short := shortNames(hosts)
	shown := ShownNames(short, f.n)
	cols := make([]string, len(short))
	for i, s := range short {
		cols[i] = shown[s]
	}
	f.forms = [3][]string{hosts, short, cols}
	return f
}

// width is the cells of the boxes from to to of names, at in [ ], with
// their counts: each item its word, a space and two cells. Under all
// (at -1) the brackets' two cells are counted too (phase 2's 6.2).
func (f rowForm) width(names []string, at, from, to int) int {
	n, items := 0, 0
	if at < 0 {
		n = 2
	}
	if from > 0 {
		n, items = n+2+len(strconv.Itoa(from))+3, items+1
	}
	for i := from; i < to; i++ {
		n, items = n+len([]rune(names[i]))+3, items+1
		if i == at {
			n += 2
		}
	}
	if to < len(names) {
		n, items = n+2+len(strconv.Itoa(len(names)-to))+3, items+1
	}
	return n + f.gap*(items-1)
}

// rank orders marks as section 6's rule 5 does, by phase 2's BoxNeed:
// by the need's place in specNeeds, then Bad, Warn, Plain, then the old
// form before the fresh.
func rank(b BoxStatus) [3]int {
	q := b
	q.Loud = false
	c := q.RowCell()
	need := slices.IndexFunc(specNeeds, func(s specNeed) bool { return s.need == b.marked().need })
	if c == nil {
		return [3]int{need, 0, 0}
	}
	return [3]int{need, slices.Index([]Class{Bad, Warn, Plain, Dim}, c[0].C), -len([]rune(c.Text()))}
}

func lessRank(a, b [3]int) bool { return slices.Compare(a[:], b[:]) < 0 }

// wantSlot is a mark's two cells as the row draws them.
func wantSlot(l Line) string { return l.Text() + strings.Repeat(" ", 2-len([]rune(l.Text()))) }

func slotLoud(cs []rowCell) bool {
	return slices.ContainsFunc(cs, func(c rowCell) bool { return c.c == LoudBad || c.c == LoudWarn })
}

// checkRow lays the row and holds it to section 6's rules 1 to 10 and
// 5.1's loud rule; it says what is wrong, "" for nothing.
func checkRow(hosts []string, sts []BoxStatus, at, w int) string {
	_, msg := laidRow(formOf(hosts, w), sts, at, w)
	return msg
}

// laidRow is checkRow with the form f of the hosts at w worked out once
// for many rows.
func laidRow(f rowForm, sts []BoxStatus, at, w int) (Line, string) {
	l := BoxRow(f.forms[0], sts, at, w, oneCell)
	return l, rowFault(l, f, sts, at, w)
}

func rowFault(l Line, f rowForm, sts []BoxStatus, at, w int) string {
	hosts := f.forms[0]
	text := l.Text()
	if l.Width(oneCell) != w || !strings.HasSuffix(text, " ←→ box") || l[len(l)-1].C != Dim || l[len(l)-1].T.String() != "←→ box" {
		return fmt.Sprintf("%q is %d cells, or does not end in ←→ box", text, l.Width(oneCell))
	}
	r, err := readBack(l, f.gap)
	if err != nil {
		return fmt.Sprintf("%q: %v", text, err)
	}
	if slices.ContainsFunc(cellsOfLine(l[:len(l)-1]), func(x rowCell) bool { return x.r == ' ' && x.c != Plain }) {
		return fmt.Sprintf("%q draws a blank cell in a class", text)
	}
	if slices.ContainsFunc(r.counts, func(x rowCell) bool { return x.c != Dim }) {
		return fmt.Sprintf("%q draws a count in a class other than Dim", text)
	}
	if r.end > f.room {
		return fmt.Sprintf("%q takes %d cells of the room's %d", text, r.end, f.room)
	}
	wantAll, allC := "all", Plain
	if at < 0 {
		wantAll, allC = "[all]", Chosen
	}
	if cellText(r.all) != wantAll || slices.ContainsFunc(r.all, func(x rowCell) bool { return x.c != allC }) {
		return fmt.Sprintf("%q begins %q, want %q in class %d", text, cellText(r.all), wantAll, allC)
	}
	form := 3
	for i, names := range f.forms {
		if f.width(names, at, 0, len(names)) <= f.room {
			form = i
			break
		}
	}
	from, to := r.left, len(hosts)-r.right
	names := f.forms[min(form, 2)]
	switch {
	case form < 3 && (from != 0 || to != len(hosts)):
		return fmt.Sprintf("%q is form %d, which fits, and counts boxes left out", text, form+1)
	case to-from != len(r.names) || at >= 0 && (at < from || at >= to) || at < 0 && from != 0:
		return fmt.Sprintf("%q draws %d names for boxes %d to %d, box %d selected", text, len(r.names), from, to, at)
	case form == 3 && from > 0 && f.width(names, at, from-1, to) <= f.room:
		return fmt.Sprintf("%q leaves out box %d, which fits", text, from-1)
	case form == 3 && to < len(hosts) && f.width(names, at, from, to+1) <= f.room:
		return fmt.Sprintf("%q leaves out box %d, which fits", text, to)
	}
	for k, cs := range r.names {
		i := from + k
		want, c := names[i], Plain
		if i == at {
			want, c = "["+names[i]+"]", Chosen
		}
		if cellText(cs) != want || slices.ContainsFunc(cs, func(x rowCell) bool { return x.c != c }) {
			return fmt.Sprintf("%q draws box %d as %q, want %q in form %d", text, i, cellText(cs), want, form+1)
		}
		mark := sts[i].RowCell()
		if cellText(r.slots[k]) != wantSlot(mark) || slotLoud(r.slots[k]) != titleLoud(sts[i]) {
			return fmt.Sprintf("%q draws box %d's mark as %q, want %q, loud %v", text, i, cellText(r.slots[k]), mark.Text(), titleLoud(sts[i]))
		}
		for j, x := range r.slots[k][:len(cellsOfLine(mark))] {
			if x.c != cellsOfLine(mark)[j].c {
				return fmt.Sprintf("%q draws box %d's mark in %d, want %d", text, i, x.c, cellsOfLine(mark)[j].c)
			}
		}
	}
	for _, c := range []struct {
		slot   []rowCell
		counts []BoxStatus
	}{{r.leftSlot, sts[:from]}, {r.rightSlot, sts[to:]}} {
		if len(c.counts) == 0 {
			continue
		}
		worst, loudAny := c.counts[0], false
		top := rank(worst)
		for _, b := range c.counts {
			if r := rank(b); lessRank(r, top) {
				worst, top = b, r
			}
			loudAny = loudAny || titleLoud(b)
		}
		q := worst
		q.Loud = false
		if cellText(c.slot) != wantSlot(q.RowCell()) || slotLoud(c.slot) != loudAny {
			return fmt.Sprintf("%q: a count of %d draws %q, loud %v; the worst it counts is %q, loud %v", text, len(c.counts), cellText(c.slot), slotLoud(c.slot), q.RowCell().Text(), loudAny)
		}
		for j, x := range cellsOfLine(q.RowCell()) {
			want := x.c
			if loudAny {
				want = loud(want)
			}
			if c.slot[j].c != want {
				return fmt.Sprintf("%q: a count of %d draws its mark in %d, want %d", text, len(c.counts), c.slot[j].c, want)
			}
		}
	}
	return ""
}

// rowPool is a status for each cell the row draws, loud among them.
var rowPool = []BoxStatus{
	rowStatus(LinkLive, AlertsQuiet, false, false, MarkBroken),
	rowStatus(LinkLive, AlertsFiring, true, false, MarkLook),
	rowStatus(LinkSilent, AlertsQuiet, false, false, MarkBroken),
	rowStatus(LinkLive, AlertsFiring, false, false, MarkBroken),
	rowStatus(LinkLive, AlertsFiringOld, false, false, MarkLook),
	rowStatus(LinkUnheard, AlertsQuiet, false, false, MarkBroken),
	rowStatus(LinkLive, AlertsNotKnown, false, false, MarkBroken),
	rowStatus(LinkLive, AlertsQuietOld, false, false, MarkBroken),
	rowStatus(LinkAsking, AlertsAsking, false, false, MarkBroken),
	rowStatus(LinkLive, AlertsNoMonitor, false, false, MarkBroken),
	rowStatus(LinkLive, AlertsFiringOld, false, true, MarkBroken),
	rowStatus(LinkPausedBlind, AlertsFiring, false, true, MarkLook),
	rowStatus(LinkLive, AlertsFiring, true, true, MarkBroken),
	lookStatus(rowStatus(LinkLive, AlertsQuiet, false, false, MarkBroken), LookKnown, MarkBroken),
	lookStatus(rowStatus(LinkLive, AlertsQuiet, false, false, MarkBroken), LookOld, MarkBroken),
	lookStatus(rowStatus(LinkLive, AlertsQuiet, false, false, MarkBroken), LookKnown, MarkLook),
	lookStatus(rowStatus(LinkLive, AlertsNoMonitor, false, false, MarkBroken), LookOld, MarkLook),
	lookStatus(rowStatus(LinkLive, AlertsQuiet, false, false, MarkBroken), LookKnown, MarkMoving),
	lookStatus(rowStatus(LinkLive, AlertsQuiet, false, false, MarkBroken), LookNoSummary, MarkNone),
	lookStatus(rowStatus(LinkLive, AlertsQuiet, false, false, MarkBroken), LookAsking, MarkNone),
	lookStatus(rowStatus(LinkLive, AlertsFiring, false, true, MarkLook), LookKnown, MarkBroken),
}

// lookStatus is b with the list of apps saying l, the worst of its apps
// marked worst.
func lookStatus(b BoxStatus, l Look, worst Mark) BoxStatus {
	b.Look = BoxLook{Look: l, Apps: 12, Worst: worst, Old: l == LookOld}
	if worst != MarkNone {
		b.Look.Need = 1
	}
	return b
}

// markSets are the marks test 2 lays each row under: none, the widest
// (✖?) on every box, and every cell of rowPool in turn from two starts.
func markSets(n int) [][]BoxStatus {
	sets := make([][]BoxStatus, 4)
	for i := range n {
		sets[0] = append(sets[0], rowPool[0])
		sets[1] = append(sets[1], rowStatus(LinkLive, AlertsFiringOld, false, false, MarkBroken))
		sets[2] = append(sets[2], rowPool[i%len(rowPool)])
		sets[3] = append(sets[3], rowPool[(i*5+3)%len(rowPool)])
	}
	return sets
}

// selections are the stops selected: all (-1), and every box, or under
// -race (and for the largest set) the first, the last, the middle, and
// one in from each end, where a window has a count of one on that side.
func selections(n int) []int {
	if everySelection && n <= 40 {
		all := []int{-1}
		for i := range n {
			all = append(all, i)
		}
		return all
	}
	out := []int{-1}
	for _, i := range []int{0, n - 1, n / 2, 1, n - 2} {
		if i >= 0 && i < n && !slices.Contains(out, i) {
			out = append(out, i)
		}
	}
	return out
}

// hostsOf is each label under example.com.
func hostsOf(labels ...string) []string {
	var out []string
	for _, l := range labels {
		out = append(out, l+".example.com")
	}
	return out
}

// rowSets are test 2's hosts: phase 0's name sets (its section 5.4) as
// first labels beside two plain names, labels of 63 cells, hosts under
// all., and 1, 2, 6, 40 and 3,000 boxes.
func rowSets() map[string][]string {
	rep, ex := strings.Repeat, ".example.com"
	at := func(base string, i int, c byte) string {
		b := []byte(base)
		b[i] = c
		return string(b)
	}
	base := "acme-" + rep("q", 48) + "-frontend1"
	ten := make([]string, 10)
	for i := range ten {
		ten[i] = at(rep("m", 63), 31, byte('0'+i))
	}
	pre, suf := rep("p", 50), rep("s", 10)
	plain := []string{"blog", "mailer"}
	sets := map[string][]string{
		"N1":  hostsOf(append([]string{rep("a", 30) + "-x-" + rep("b", 30), rep("a", 30) + "-y-" + rep("b", 30)}, plain...)...),
		"N2":  hostsOf(append([]string{at(base, 6, 'x'), at(base, 6, 'y')}, plain...)...),
		"N3":  hostsOf(append([]string{at(base, 58, 'x'), at(base, 58, 'y')}, plain...)...),
		"N5":  hostsOf(append(ten, plain...)...),
		"N6":  hostsOf(append([]string{pre + "kq" + suf, pre + "kkr" + suf}, plain...)...),
		"N7":  hostsOf(append([]string{"acme-website-x-stagin", "acme-website-y-stagin"}, plain...)...),
		"N9":  hostsOf(append([]string{"acme-web-api-eu-eu-staging", "acme-web-api-eu-eu-eu-staging"}, plain...)...),
		"N10": hostsOf(append([]string{"customer-portal-staging", "customer-portal-staging-staging"}, plain...)...),
		"63":  append(hostsOf(rep("a", 63), rep("b", 63), rep("c", 63)), rep("a", 55)+".one"+ex, rep("a", 55)+".two"+ex),
		"all": {"all.example.com", "all.one.example.com", "allegro.example.com", "dev.example.com"},
		"1":   {"dev.example.com"},
		"2":   {"dev.example.com", "prod.example.com"},
		"6":   hostsOf("dev", "legacy", "old", "prod", "shop", "staging"),
	}
	for i := range 40 {
		sets["40"] = append(sets["40"], fmt.Sprintf("app-%02d.%s.example.com", i/2, []string{"eu", "us"}[i%2]))
	}
	sets["3000"] = []string{rep("x", 63) + ex}
	for i := range 2999 {
		sets["3000"] = append(sets["3000"], fmt.Sprintf("box-%04d.example.com", i))
	}
	return sets
}

// TestRowFitsEveryWidth lays the row over rowSets at every width from
// 60 to 120 (ten under -race), each selection of selections, under
// each of markSets, and holds it to section 6's rules 3 to 10: it
// fits, in the room the reserve leaves; the first form that fits is
// drawn, or the window, which grows until neither neighbour fits, from
// the first box under all; the selected stop is in [ ], and all has no
// mark; ←→ box is whole; no mark is cut; the counts
// add up to the boxes left out and draw the worst of them; and the
// same names stand in the same columns under any marks.
func TestRowFitsEveryWidth(t *testing.T) {
	t.Parallel()
	for id, hosts := range rowSets() {
		t.Run(id, func(t *testing.T) {
			t.Parallel()
			marks := markSets(len(hosts))
			for _, w := range titleWidths {
				f := formOf(hosts, w)
				for _, at := range selections(len(hosts)) {
					quiet := cellsOfLine(BoxRow(hosts, marks[0], at, w, oneCell))
					for k, sts := range marks {
						l, msg := laidRow(f, sts, at, w)
						if msg != "" {
							t.Fatalf("width %d, box %d, marks %d: %s", w, at, k, msg)
						}
						drawn := cellsOfLine(l)
						for i, c := range quiet {
							if c.r != ' ' && drawn[i].r != c.r {
								t.Fatalf("width %d, box %d: marks %d move %q to %q", w, at, k, cellText(quiet), cellText(drawn))
							}
						}
					}
				}
			}
		})
	}
}

// TestAllOnTheRow (phase 2's 6.2): over rowSets at every width, the row
// has one form for the hosts and the width, whichever stop is selected:
// every box drawn at each stop or at none, and a box drawn at two stops
// by one name.
func TestAllOnTheRow(t *testing.T) {
	t.Parallel()
	brackets := strings.NewReplacer("[", "", "]", "")
	rows := 0
	for id, hosts := range rowSets() {
		if len(hosts) < 2 {
			continue
		}
		sts := markSets(len(hosts))[2]
		for _, w := range titleWidths {
			gap := 1
			if w >= 80 {
				gap = 2
			}
			names, whole := map[int]string{}, -1
			for _, at := range selections(len(hosts)) {
				rows++
				r, err := readBack(BoxRow(hosts, sts, at, w, oneCell), gap)
				if err != nil {
					t.Fatalf("%s at %d, stop %d: %v", id, w, at, err)
				}
				all := 0
				if r.left == 0 && r.right == 0 {
					all = 1
				}
				if whole >= 0 && all != whole {
					t.Fatalf("%s at %d: every box is drawn at one stop, and not at stop %d", id, w, at)
				}
				whole = all
				for k, cs := range r.names {
					i, name := r.left+k, brackets.Replace(cellText(cs))
					if was, ok := names[i]; ok && was != name {
						t.Fatalf("%s at %d: box %d is %q at one stop and %q at stop %d", id, w, i, was, name, at)
					}
					names[i] = name
				}
			}
		}
	}
	t.Logf("%d rows", rows)
}

// TestNewAlertIsLoudOnTheRow: 5.1's rule that a box whose title mark
// is loud has a loud mark on the row. Over test 1's 804 statuses the
// cell is loud exactly when the title's mark is; over test 2's
// layouts, with each box alone loud and then all of them, each loud
// box's own item is loud where it is drawn, the count that holds it is
// loud where it is left out, and nothing else is (checkRow). For the
// 3,000 boxes the loud box is the first, the last, the selected and
// its neighbours. Every pair of rowPool is laid as a count of two at
// each side, so rule 5's order holds between marks drawn alike but for
// their class.
func TestNewAlertIsLoudOnTheRow(t *testing.T) {
	t.Parallel()
	eachRowStatus(func(b BoxStatus) {
		if lineLoud(b.RowCell()) != titleLoud(b) {
			t.Fatalf("link %d alerts %d stop %v loud %v: the row draws %v, the title's loud %v", b.Link, b.Alerts, b.StopUp, b.Loud, b.RowCell(), titleLoud(b))
		}
	})
	three := hostsOf(strings.Repeat("a", 63), strings.Repeat("b", 63), strings.Repeat("c", 63))
	for _, a := range rowPool {
		for _, b := range rowPool {
			if l, msg := laidRow(formOf(three, 60), []BoxStatus{rowPool[0], a, b}, 0, 60); msg != "" || !strings.Contains(l.Text(), "+2›") {
				t.Fatalf("a count of two: %q: %s", l.Text(), msg)
			}
			if l, msg := laidRow(formOf(three, 60), []BoxStatus{a, b, rowPool[0]}, 2, 60); msg != "" || !strings.Contains(l.Text(), "‹+2") {
				t.Fatalf("a count of two at the left: %q: %s", l.Text(), msg)
			}
		}
	}
	louds := []BoxStatus{rowPool[10], rowPool[11], rowPool[12]}
	for id, hosts := range rowSets() {
		t.Run(id, func(t *testing.T) {
			t.Parallel()
			base := markSets(len(hosts))[2]
			for _, w := range titleWidths {
				f := formOf(hosts, w)
				for _, at := range selections(len(hosts)) {
					which := []int{-1}
					for i := range hosts {
						if len(hosts) <= 40 || i == 0 || i == len(hosts)-1 || i >= at-1 && i <= at+1 {
							which = append(which, i)
						}
					}
					for _, k := range which {
						sts := slices.Clone(base)
						for i := range sts {
							if i == k || k == -1 {
								sts[i] = louds[i%3]
							} else if titleLoud(sts[i]) {
								sts[i] = rowPool[3]
							}
						}
						if _, msg := laidRow(f, sts, at, w); msg != "" {
							t.Fatalf("width %d, box %d, box %d loud: %s", w, at, k, msg)
						}
					}
				}
			}
		})
	}
}

// TestRowExamples: section 6's examples, text and cells. prod has a
// critical alert, shop a warning on an old count, staging is stopped,
// old unheard, legacy has no monitor.
func TestRowExamples(t *testing.T) {
	t.Parallel()
	ex := ".example.com"
	quiet := rowStatus(LinkLive, AlertsQuiet, false, false, MarkBroken)
	mk := map[string]BoxStatus{
		"prod":    rowStatus(LinkLive, AlertsFiring, false, false, MarkBroken),
		"shop":    rowStatus(LinkLive, AlertsFiringOld, false, false, MarkLook),
		"staging": rowStatus(LinkLive, AlertsQuiet, true, false, MarkBroken),
		"old":     rowStatus(LinkUnheard, AlertsQuiet, false, false, MarkBroken),
		"legacy":  rowStatus(LinkLive, AlertsNoMonitor, false, false, MarkBroken),
		"alpha":   rowStatus(LinkLive, AlertsFiring, false, false, MarkBroken),
		"delta":   rowStatus(LinkLive, AlertsFiring, false, false, MarkLook),
		"foxtrot": rowStatus(LinkUnheard, AlertsQuiet, false, false, MarkBroken),
	}
	sts := func(hosts []string) []BoxStatus {
		var out []BoxStatus
		for _, h := range hosts {
			b, ok := mk[strings.Split(strings.Split(h, ".")[0], "-")[0]]
			if !ok {
				b = quiet
			}
			out = append(out, b)
		}
		return out
	}
	old := rowStatus(LinkLive, AlertsFiringOld, false, false, MarkBroken)
	asking := rowStatus(LinkAsking, AlertsAsking, false, false, MarkBroken)
	six := hostsOf("dev", "prod", "shop", "staging", "old", "legacy")
	eight := hostsOf("alpha-us-east", "bravo-us-east", "charlie-us-east", "delta-us-east", "echo-ap-south", "foxtrot-ap-south", "golf-ap-south", "hotel-ap-south")
	a55 := []string{strings.Repeat("a", 55) + ".one" + ex, strings.Repeat("a", 55) + ".two" + ex}
	xy := hostsOf(strings.Repeat("a", 30)+"-x-"+strings.Repeat("b", 30), strings.Repeat("a", 30)+"-y-"+strings.Repeat("b", 30), "dev")
	many := []string{strings.Repeat("x", 63) + ex}
	for i := range 1200 {
		many = append(many, "b"+strconv.Itoa(i)+ex)
	}
	allOld := make([]BoxStatus, len(many))
	for i := range allOld {
		allOld[i] = old
	}
	pad := func(s string, w int) string { return s + strings.Repeat(" ", w-len([]rune(s))-6) + "←→ box" }
	need := func(m Mark) BoxStatus { return lookStatus(quiet, LookKnown, m) }
	// The phase 2 spec's 6.12: six sample boxes answered, then none; two
	// quiet boxes.
	sample := []BoxStatus{mk["delta"], mk["prod"], need(MarkLook), mk["staging"], rowStatus(LinkSilent, AlertsNotKnown, false, false, MarkBroken), lookStatus(quiet, LookNoSummary, MarkNone)}
	none := slices.Repeat([]BoxStatus{asking}, 6)
	for _, c := range []struct {
		name  string
		hosts []string
		sts   []BoxStatus
		at    int
		rows  map[int]string
	}{
		{"two boxes", hostsOf("dev", "prod"), nil, 0, map[int]string{60: "[dev.example.com]    prod.example.com ✖"}},
		{"two boxes at start", hostsOf("dev", "prod"), []BoxStatus{asking, asking}, 0, map[int]string{60: "[dev.example.com] …  prod.example.com …"}},
		{"three boxes", hostsOf("dev", "prod", "shop"), nil, 1, map[int]string{
			60: "dev    [prod] ✖  shop ▲?",
			80: "dev.example.com     [prod.example.com] ✖   shop.example.com ▲?", 100: "dev.example.com     [prod.example.com] ✖   shop.example.com ▲?", 120: "dev.example.com     [prod.example.com] ✖   shop.example.com ▲?"}},
		{"six boxes", six, nil, 0, map[int]string{
			60: "[dev]    prod ✖  shop ▲? staging ✖  +2› ?",
			80: "[dev]     prod ✖   shop ▲?  staging ✖   old ?   legacy ·", 100: "[dev]     prod ✖   shop ▲?  staging ✖   old ?   legacy ·", 120: "[dev]     prod ✖   shop ▲?  staging ✖   old ?   legacy ·"}},
		{"six boxes, staging selected", six, nil, 3, map[int]string{60: "‹+2 ✖  shop ▲? [staging] ✖  old ?  legacy ·"}},
		{"eight boxes", eight, nil, 3, map[int]string{
			60:  "‹+3 ✖  [delta-us-east] ▲  +4› ?",
			80:  "‹+3 ✖   [delta-us-east] ▲   echo-ap-south     +3› ?",
			100: "‹+2 ✖   charlie-us-east     [delta-us-east] ▲   echo-ap-south     +3› ?",
			120: "‹+2 ✖   charlie-us-east     [delta-us-east] ▲   echo-ap-south     foxtrot-ap-south ?   +2›"}},
		{"two hosts of 55 a", a55, []BoxStatus{old, quiet}, 0, map[int]string{
			60: "[aaaaaaaaaaaa…aaa.one] ✖? +1›",
			80: "[aaaaaaaaaaaa…aaa.one] ✖?  aaaaaaaaaaaa…aaa.two"}},
		{"-x- and -y-", xy, []BoxStatus{old, quiet, mk["old"]}, 0, map[int]string{
			60:  "[aaaaaaaaaaaaaaaa…bbbbbbbbbbb] ✖? +2› ?",
			100: "[aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-x…bbbbbbbbbbbbbbbbbbbbbbbbbb] ✖?  +2› ?"}},
		{"1,201 boxes", many, allOld, 0, map[int]string{60: "[xxxxxxxxxxxx…xxxxxxx] ✖? b0 ✖? b1 ✖? +1198› ✖?"}},
		{"six sample boxes, prod selected", six, sample, 1, map[int]string{
			60: "dev ▲  [prod] ✖  shop ▲  staging ✖  +2› ✖",
			80: "dev ▲   [prod] ✖   shop ▲   staging ✖   old ✖   legacy ?"}},
		{"six sample boxes, legacy selected", six, sample, 5, map[int]string{60: "‹+2 ✖  shop ▲  staging ✖  old ✖  [legacy] ?"}},
		{"six sample boxes, all selected", six, sample, -1, map[int]string{
			60: "dev ▲  prod ✖  shop ▲  staging ✖  +2› ✖",
			80: "dev ▲   prod ✖   shop ▲   staging ✖   old ✖   legacy ?", 100: "dev ▲   prod ✖   shop ▲   staging ✖   old ✖   legacy ?", 120: "dev ▲   prod ✖   shop ▲   staging ✖   old ✖   legacy ?"}},
		{"six boxes at the start, all selected", six, none, -1, map[int]string{
			60:  "dev …  prod …  shop …  staging …  +2› …",
			100: "dev …   prod …   shop …   staging …   old …   legacy …"}},
		{"two quiet boxes, all selected", hostsOf("dev", "prod"), []BoxStatus{quiet, quiet}, -1, map[int]string{
			60: "dev.example.com    prod.example.com",
			80: "dev.example.com     prod.example.com"}},
		{"-x- and -y-, all selected", xy, []BoxStatus{old, quiet, mk["old"]}, -1, map[int]string{60: "aaaaaaaaaaaaaaaa…bbbbbbbbbbb ✖? +2› ?"}},
	} {
		if c.sts == nil {
			c.sts = sts(c.hosts)
		}
		for w, want := range c.rows {
			first, gap := "all", " "
			if c.at < 0 {
				first = "[all]"
			}
			if w >= 80 {
				gap = "  "
			}
			want = first + gap + want
			if got := BoxRow(c.hosts, c.sts, c.at, w, oneCell); got.Text() != pad(want, w) || got.Width(oneCell) != w {
				t.Errorf("%s at %d:\n got %q\nwant %q", c.name, w, got.Text(), pad(want, w))
			}
		}
	}
}

// hostGen is a host set with shared first labels and shared ends: phase
// 0's name generator (its section 5.4) for the first labels, over small
// alphabets so they collide, each label under one or two of a few
// ends, a host the leading labels of another, and hosts under all.
func hostGen(rng *rand.Rand) []string {
	word := func(alpha string, n int) string {
		b := make([]byte, n)
		for i := range b {
			b[i] = alpha[rng.IntN(len(alpha))]
		}
		return string(b)
	}
	ends := []string{"example.com", "eu.example.com", "us.example.com", "eu", "example.org"}
	seen := map[string]bool{}
	var hosts []string
	add := func(label string) {
		for range 1 + rng.IntN(2) {
			h := label + "." + ends[rng.IntN(len(ends))]
			if label != "" && len(label) <= 63 && !seen[h] {
				seen[h] = true
				hosts = append(hosts, h)
			}
		}
	}
	alpha := []string{"ab", "ab-", "xyz"}[rng.IntN(3)]
	for range 1 + rng.IntN(4) {
		base := word(alpha, 1+rng.IntN(63))
		add(base)
		add(base[:1+rng.IntN(len(base))])
		for range rng.IntN(4) {
			b := []byte(base)
			b[rng.IntN(len(b))] = alpha[rng.IntN(len(alpha))]
			add(string(b))
		}
		add(base + word(alpha, rng.IntN(8)))
	}
	if rng.IntN(3) == 0 {
		add("all")
		add("all" + word(alpha, 1+rng.IntN(5)))
	}
	return hosts
}

// alikeHT says two names read alike in w cells: both longer than w,
// alike in the head and tail the cut at w keeps (cutName).
func alikeHT(a, b string, w int) bool {
	if len(a) <= w || len(b) <= w {
		return false
	}
	e := max(0, 7+(w-20)/2)
	h := max(0, w-1-e)
	return a[:h] == b[:h] && a[len(a)-e:] == b[len(b)-e:]
}

func begins(p, h string) bool { return h == p || strings.HasPrefix(h, p+".") }

// TestRowNames holds rules 6, 7 and 11 over generated host sets at
// every width from 60 to 120 (ten under -race). Short names are
// distinct, never all, the shortest run of leading labels that begins
// no other host, and the whole host where none does. Column names
// (ShownNames over the short names in n cells) and prompt names (in
// 21) are equal exactly when both are longer than their cells and
// agree in the head and tail the cut keeps. The rows laid over each set
// pass test 2's checks. Section 6's known pairs read alike.
func TestRowNames(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(5, 6))
	for range 200 {
		hosts := hostGen(rng)
		short := shortNames(hosts)
		for i, h := range hosts {
			s := short[i]
			if s == "all" || !begins(s, h) {
				t.Fatalf("%v: %q's short name is %q", hosts, h, s)
			}
			for j, o := range hosts {
				if j != i && (short[j] == s || s != h && begins(s, o)) {
					t.Fatalf("%v: %q's short name %q begins %q, or is its short name %q", hosts, h, s, o, short[j])
				}
			}
			labels := strings.Split(h, ".")
			for k := 1; k < len(labels); k++ {
				p := strings.Join(labels[:k], ".")
				if len(p) >= len(s) {
					break
				}
				if p != "all" && !slices.ContainsFunc(hosts, func(o string) bool { return o != h && begins(p, o) }) {
					t.Fatalf("%v: %q's short name is %q where %q begins no other host", hosts, h, s, p)
				}
			}
		}
		check := func(what string, n int) {
			shown := ShownNames(short, n)
			for i, a := range short {
				for _, b := range short[i+1:] {
					if (shown[a] == shown[b]) != alikeHT(a, b, n) {
						t.Fatalf("%v: %s names %q and %q are %q and %q in %d", hosts, what, a, b, shown[a], shown[b], n)
					}
				}
			}
		}
		check("prompt", 21)
		sts := markSets(len(hosts))[2]
		for _, w := range titleWidths {
			check("column", formOf(hosts, w).n)
			if msg := checkRow(hosts, sts, 0, w); msg != "" {
				t.Fatalf("%v at %d: %s", hosts, w, msg)
			}
		}
	}

	xy := hostsOf(strings.Repeat("a", 30)+"-x-"+strings.Repeat("b", 30), strings.Repeat("a", 30)+"-y-"+strings.Repeat("b", 30), "dev")
	for w, alike := range map[int]bool{60: true, 100: false} {
		if f := formOf(xy, w); (f.forms[2][0] == f.forms[2][1]) != alike {
			t.Errorf("the -x- pair at %d: %q and %q, alike %v", w, f.forms[2][0], f.forms[2][1], alike)
		}
	}
	n9 := hostsOf("acme-web-api-eu-eu-staging", "acme-web-api-eu-eu-eu-staging")
	if p := ShownNames(shortNames(n9), 21); p[shortNames(n9)[0]] != "acme-web-api-…staging" || p[shortNames(n9)[1]] != "acme-web-api-…staging" {
		t.Errorf("N9's prompt names are %v", p)
	}
	if f := formOf(n9, 60); f.forms[2][0] == f.forms[2][1] {
		t.Errorf("N9 reads alike on the row at 60: %v", f.forms[2])
	}
	cp := hostsOf("customer-portal-eu", "customer-portal-us")
	if p := ShownNames(shortNames(cp), 21); p["customer-portal-eu"] != "customer-portal-eu" || p["customer-portal-us"] != "customer-portal-us" {
		t.Errorf("rule 11's prompt names are %v", p)
	}
}
