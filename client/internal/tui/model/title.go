package model

import (
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/smallhoursorg/motel/client/internal/termtext"
)

// The title's left side is laid by parts, each with forms longest
// first, in their order on screen: the mark, `motel · `, SAMPLE DATA,
// the host, a release after the host, and the who part: its words, with
// the release and the person inside them where they lead in, and the
// roles after the person. While the side is wider than its room the
// steps (titleSteps) each take a part to a shorter form, in order; then
// the steps taken are undone, the last first, each only where the side
// still fits, its part is still as the step left it, and no part is
// drawn without the one it qualifies: `motel · ` and a release after
// the host need the host, and the roles and a release inside the who
// words need the person.

// A laying is a form's index, or the cells shown, for each part.
const (
	tMark   = iota // 0 long, 1 short, 2 tiny, 3 glyph, 4 none
	tMotel         // 1 drawn
	tDemo          // SAMPLE DATA: 1 drawn
	tRel           // the release: 1 drawn
	tHost          // cells, 0 gone
	tWho           // 0 long, 1 short, 2 bare (without the person), 3 none
	tPerson        // cells
	tRoles         // cells, 0 gone
	tParts
)

type laying [tParts]int

// The least a cut value is shown at: a host, a person, and the failure
// after `whoami unknown: `. Any value cut below 3 cells goes.
const (
	hostFloor   = 10
	personFloor = 12
	whyFloor    = 12
)

type titleParts struct {
	mark          MarkForms
	demo          bool
	host, rel     string
	who           WhoCell
	person, roles Line
}

type titler struct {
	titleParts
	cells Cells
	room  int
	marks [4]Line
	markW [4]int
	// whoW is the who part's forms' cells, Long with its Why at its
	// floor; relWho, that the release follows the who words.
	whoW                 [3]int
	relW, whyW, dot, bar int
	relWho               bool
	// kept is the steps taken and not undone.
	kept []taken
}

type taken struct {
	step          int
	before, after laying
}

// TitleFit is the title bar laid to w cells: the left side by parts,
// and the right side, the freshness word, never cut for it, but where
// it alone takes the whole row (under 58 cells). A w of 0 leaves the
// left side whole. A prompt, when not nil, is the right side in place
// of the freshness word: the key asked for a box of several (Asked).
func (s *Session) TitleFit(b BoxStatus, prompt Line, w int, cells Cells) (Line, Line) {
	if cells == nil {
		cells = func(t termtext.Text) int { return len([]rune(t.String())) }
	}
	right := prompt
	if right == nil {
		right = linkCells[b.Link](b)
	}
	p := titleParts{mark: b.Mark(), demo: s.Demo, host: s.Host, who: whoCells[b.Who](b)}
	if b.Who == WhoHeld || b.Who == WhoHeldFailing {
		p.rel, p.person, p.roles = s.Me.V.Version, Line{own(s.Me.V.Name)}, s.scopes()
	}
	room := math.MaxInt32
	if w > 0 {
		room = w - 1 - min(right.Width(cells), w-1)
	}
	t := newTitler(p, room, cells)
	return t.line(t.lay()), right
}

// Title is the title bar at now, the left side whole.
func (s *Session) Title(now time.Time) (Line, Line) { return s.TitleFit(s.StatusAt(now), nil, 0, nil) }

// AllTitle is the title bar under all, laid to w cells: the mark of every
// box's alerts (Total) and how many boxes the run has, in the first form
// that fits whole beside the right side, else nothing. The right side is
// prompt when not nil (Asked), else how many of the boxes answer.
func AllTitle(sts []BoxStatus, demo bool, prompt Line, w int, cells Cells) (Line, Line) {
	right := prompt
	if right == nil {
		right = boxesAnswer(sts)
	}
	// No host has a space, so no host is read as these words.
	tail := Line{own("all " + strconv.Itoa(len(sts)) + " boxes")}
	if demo {
		tail = Line{ownC("SAMPLE DATA", Warn), own(" · "), tail[0]}
	}
	named := append(Line{ownC("motel", Strong), own(" · ")}, tail...)
	after := func(mark, rest Line) Line {
		if mark == nil {
			return rest
		}
		return slices.Concat(mark, Line{own(" · ")}, rest)
	}
	m := Total(sts).Mark()
	for _, left := range []Line{after(m.Long, named), after(m.Short, named), after(m.Tiny, tail), m.Glyph} {
		if left.Width(cells)+1+right.Width(cells) <= w {
			return left, right
		}
	}
	return nil, right
}

// boxesAnswer is the right side under all with no prompt. What it says of
// every box holds of each.
func boxesAnswer(sts []BoxStatus) Line {
	n := map[answering]int{}
	for _, b := range sts {
		n[b.answering()]++
	}
	c := Plain
	switch {
	case n[pausedRead] == len(sts):
		return linkCells[LinkPaused](BoxStatus{})
	case n[pausedRead]+n[pausedBlind] > 0:
		return linkCells[LinkPausedBlind](BoxStatus{})
	case n[stillAsked] == len(sts):
		return linkCells[LinkAsking](BoxStatus{})
	case n[answersNot] > 0:
		c = Warn
	}
	return Line{ownC(strconv.Itoa(n[answers])+" of "+strconv.Itoa(len(sts))+" boxes answer", c)}
}

// answering is the box's part in the count: a box whose last answer is
// older than the list of apps' may be (heldOld), or whose answers the
// client cannot use, does not answer, whatever its Link.
func (b BoxStatus) answering() answering {
	a := linkAnswering[b.Link]
	if b.noAnswer() || a == answers && overdue(b.Last, AppsEvery, b.Now) {
		return answersNot
	}
	return a
}

// noAnswer says the box does not answer, by its Link and what its answers
// are, however old the last one is.
func (b BoxStatus) noAnswer() bool {
	a := linkAnswering[b.Link]
	return a == answersNot || a == answers && b.Unusable || b.Link == LinkRetrying && b.MeFailedAfterR
}

func newTitler(p titleParts, room int, cells Cells) *titler {
	t := &titler{titleParts: p, cells: cells, room: room, marks: [4]Line{p.mark.Long, p.mark.Short, p.mark.Tiny, p.mark.Glyph}}
	for i, m := range t.marks {
		t.markW[i] = m.Width(cells)
	}
	t.whyW = p.who.Why.Width(cells)
	t.whoW = [3]int{p.who.Long.Width(cells) + min(t.whyW, whyFloor), p.who.Short.Width(cells), p.who.Bare.Width(cells)}
	t.relW, t.dot, t.bar = cells(termtext.From(p.rel)), cells(termtext.From(" · ")), cells(termtext.From(" │ "))
	t.relWho = p.who.Lead && len(p.who.Long) > 0
	return t
}

// titleSteps are the steps, in order, each given the laying and the
// cells it is too wide by. A step on a part with no such form changes
// nothing, and is not taken.
var titleSteps = [...]func(t *titler, l laying, over int) laying{
	func(t *titler, l laying, _ int) laying { // 1: the mark's short form
		if l[tMark] == 0 && t.marks[1] != nil {
			l[tMark] = 1
		}
		return l
	},
	func(_ *titler, l laying, _ int) laying { l[tRel] = 0; return l },   // 2: the release goes
	func(_ *titler, l laying, _ int) laying { l[tMotel] = 0; return l }, // 3: `motel · ` goes
	func(_ *titler, l laying, over int) laying { // 4: the roles cut, down to nothing
		if l[tRoles] -= over; l[tRoles] < 3 {
			l[tRoles] = 0
		}
		return l
	},
	func(t *titler, l laying, _ int) laying { // 5: the mark's tiny form
		if l[tMark] <= 1 && t.marks[2] != nil {
			l[tMark] = 2
		}
		return l
	},
	func(t *titler, l laying, _ int) laying { // 6: the short who words
		if l[tWho] == 0 && t.who.Short != nil {
			l[tWho] = 1
		}
		return l
	},
	func(_ *titler, l laying, over int) laying { // 7: the host cut in its middle
		if l[tHost] > hostFloor {
			l[tHost] = max(hostFloor, l[tHost]-over)
		}
		return l
	},
	func(t *titler, l laying, _ int) laying { // 8: the mark's glyph; `no monitor` goes
		if l[tMark] <= 2 {
			l[tMark] = 4
			if t.marks[3] != nil {
				l[tMark] = 3
			}
		}
		return l
	},
	func(t *titler, l laying, over int) laying { // 9: the person cut at its end
		if t.personDrawn(l) && l[tPerson] > personFloor {
			l[tPerson] = max(personFloor, l[tPerson]-over)
		}
		return l
	},
	func(_ *titler, l laying, _ int) laying { l[tHost] = 0; return l }, // 10: the host goes
	func(t *titler, l laying, _ int) laying { // 11: the who part without the person
		if t.personDrawn(l) {
			l[tWho] = 2
		}
		return l
	},
	func(_ *titler, l laying, _ int) laying { l[tWho], l[tDemo] = 3, 0; return l }, // 12: the left keeps the mark
}

// lay takes the steps until the side fits, then undoes them, the last
// first, where it can.
func (t *titler) lay() laying {
	l := laying{tMark: 4, tMotel: 1, tHost: len([]rune(t.host)), tPerson: t.person.Width(t.cells), tRoles: t.roles.Width(t.cells)}
	if t.marks[0] != nil {
		l[tMark] = 0
	}
	if t.demo {
		l[tDemo] = 1
	}
	if t.rel != "" {
		l[tRel] = 1
	}
	for i, step := range titleSteps {
		over := t.width(l) - t.room
		if over <= 0 {
			break
		}
		if next := step(t, l, over); next != l {
			t.kept, l = append(t.kept, taken{i, l, next}), next
		}
	}
	for k := len(t.kept) - 1; k >= 0; k-- {
		if u, ok := t.undo(l, t.kept[k]); ok {
			l = u
			t.kept = append(t.kept[:k], t.kept[k+1:]...)
		}
	}
	return l
}

// undo is the step s undone in l: whole, or for a cut (steps 4, 7 and
// 9) as far toward the part's width before it as fits.
func (t *titler) undo(l laying, s taken) (laying, bool) {
	u, f := l, 0
	for k := range l {
		if s.before[k] != s.after[k] {
			if l[k] != s.after[k] {
				return l, false
			}
			u[k], f = s.before[k], k
		}
	}
	ok := func() bool { return t.valid(u) && t.width(u) <= t.room }
	if s.step != 3 && s.step != 6 && s.step != 8 {
		return u, ok()
	}
	for ; u[f] > s.after[f] && u[f] >= 3; u[f]-- {
		if ok() {
			return u, true
		}
	}
	return l, false
}

func (t *titler) personDrawn(l laying) bool { return t.who.Lead && l[tWho] <= 1 }

// valid says no part is drawn without the one it qualifies.
func (t *titler) valid(l laying) bool {
	host, person := l[tHost] > 0, t.personDrawn(l)
	rel := l[tRel] == 0 || t.relWho && person || !t.relWho && host
	return (l[tMotel] == 0 || host) && rel && (l[tRoles] == 0 || person)
}

func (t *titler) width(l laying) int {
	n, any := 0, false
	put := func(w, join int) {
		if any {
			n += join
		}
		n, any = n+w, true
	}
	if l[tMark] < 4 {
		put(t.markW[l[tMark]], 0)
	}
	if l[tMotel] == 1 {
		put(len("motel"), t.dot)
	}
	if l[tDemo] == 1 {
		put(len("SAMPLE DATA"), t.dot)
	}
	if l[tHost] > 0 {
		put(l[tHost], t.dot)
		if l[tRel] == 1 && !t.relWho {
			n += t.dot + t.relW
		}
	}
	if l[tWho] < 3 {
		w := t.whoW[l[tWho]]
		if t.personDrawn(l) {
			if l[tRel] == 1 && t.relWho {
				w += t.relW + t.dot
			}
			if w += l[tPerson]; l[tRoles] > 0 {
				w += t.dot + l[tRoles]
			}
		}
		join := t.dot
		if l[tHost] > 0 || l[tDemo] == 1 {
			join = t.bar
		}
		if w > 0 {
			put(w, join)
		}
	}
	return n
}

func (t *titler) line(l laying) Line {
	var out, who Line
	put := func(join string, segs ...Seg) {
		if len(out) > 0 {
			out = append(out, own(join))
		}
		out = append(out, segs...)
	}
	if l[tMark] < 4 {
		out = append(out, t.marks[l[tMark]]...)
	}
	if l[tMotel] == 1 {
		put(" · ", ownC("motel", Strong))
	}
	if l[tDemo] == 1 {
		put(" · ", ownC("SAMPLE DATA", Warn))
	}
	if l[tHost] > 0 {
		put(" · ", own(cutName(t.host, l[tHost])))
		if l[tRel] == 1 && !t.relWho {
			out = append(out, own(" · "+t.rel))
		}
	}
	switch l[tWho] {
	case 0:
		who = append(append(who, t.who.Long...), t.who.Why.Cut(min(t.whyW, whyFloor+t.room-t.width(l)), t.cells)...)
	case 1:
		who = append(who, t.who.Short...)
	case 2:
		who = append(who, t.who.Bare...)
	}
	if t.personDrawn(l) {
		if l[tRel] == 1 && t.relWho {
			who = append(who, own(t.rel+" · "))
		}
		if who = append(who, t.person.Cut(l[tPerson], t.cells)...); l[tRoles] > 0 {
			who = append(append(who, own(" · ")), t.roles.Cut(l[tRoles], t.cells)...)
		}
	}
	if len(who) > 0 {
		join := " · "
		if l[tHost] > 0 || l[tDemo] == 1 {
			join = " │ "
		}
		put(join, who...)
	}
	return out
}
