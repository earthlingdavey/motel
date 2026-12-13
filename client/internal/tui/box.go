package tui

import (
	"slices"
	"strings"
	"time"

	"github.com/smallhoursorg/motel/client/internal/termtext"
	"github.com/smallhoursorg/motel/client/internal/tui/door"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// box is one box of the run: what the session knows of it, and what the
// screens keep of it. The widgets, the tab in front and the : line are
// the run's (UI).
type box struct {
	S *model.Session
	// client is what reads it (drive); signing, when set, is given what
	// tells the title bar its token is being signed (Options.Signing).
	client  model.Client
	signing func(func(bool))
	// Resign drops the token last signed, so r signs afresh: a token
	// the box refused for its times is not sent again.
	Resign func()
	// places are each tab's stack and scrolls (tabs.go).
	places map[model.Screen]*place
	// lastFocused is the app the engine was last told is open (show).
	lastFocused string
	// filter is the apps screen's filter by name.
	filter string
	// viewed is which tabs the person may view as roles last saw it.
	viewed viewable
	// The apps and deploys tables are the run's: while the box is at the
	// back, the rows they last drew of it and their cursors are kept
	// here (toBox).
	appRows    []model.AppRow
	appAt      int
	deployRows []model.DeployRow
	deployAt   int
	// back says the box's engine was told it is at the back (toBack);
	// reads, which tab under all opened its backups or rules there
	// (allReads), ScreenApps for neither.
	back  bool
	reads model.Screen
}

func newBox(b Box) *box {
	return &box{S: b.Session, client: b.Client, signing: b.Signing, Resign: b.Resign, places: newPlaces()}
}

// boxOf is the box o describes first: its session, client, signing
// hook and Resign, set together, so that no box is read with another's
// client.
func boxOf(o Options) *box { return newBox(o.boxes()[0]) }

// boxesOf is every box of o, each made as boxOf makes the first.
func boxesOf(o Options) []*box {
	var out []*box
	for _, b := range o.boxes() {
		out = append(out, newBox(b))
	}
	return out
}

// front is the box whose screen is in front: the row of boxes' choice,
// or under all the box whose view is open over all's tab (place.of),
// and nil on all's own screens, which show every box.
func (u *UI) front() *box {
	if u.all {
		return u.allPlaces[u.tab].of
	}
	return u.boxes[u.at]
}

// several says the run holds more than one box: the row of boxes is
// drawn, and ← → and :box <name> move the box in front.
func (u *UI) several() bool { return len(u.boxes) > 1 }

// toBox puts box i in front, the tab kept, each box's views in it as
// they were left. The box left is told that nothing of it is open, and
// is read only for the row (Engine.Back, show); the tables' rows and
// cursors go with it. The box brought in shows what it held, and asks
// again for what its screen shows; a stop it met at the back, or a tab
// its roles no longer let the person view, is laid out as it comes.
func (u *UI) toBox(i int) {
	if !u.all && i == u.at {
		return
	}
	u.leave()
	u.all, u.at = false, i
	b := u.front()
	u.appRows, u.deployRows = b.appRows, b.deployRows
	u.apps.Select(b.appAt, 0)
	u.deploys.Select(b.deployAt, 0)
	u.overlay = 0
	// A tab the box brought in does not let the person view moves to
	// apps first: shown, it would ask that box for it.
	u.roles()
	u.show()
	u.stopped()
}

// toAll puts all in front, the tab kept, all's views in it as they
// were left.
func (u *UI) toAll() {
	if u.all {
		return
	}
	u.leave()
	u.all, u.overlay = true, 0
	u.roles()
	u.show()
	u.stopped()
}

// leave keeps the tables' rows and cursors with the box in front as the
// row of boxes moves off it: under all, a box's view over all's tab
// does not keep them.
func (u *UI) leave() {
	if b := u.front(); !u.all {
		b.appRows, b.deployRows = u.appRows, u.deployRows
		b.appAt, _ = u.apps.GetSelection()
		b.deployAt, _ = u.deploys.GetSelection()
	}
}

// stepBox is ← (-1) and → (1): the box before or after the one in
// front, round the row, all first.
func (u *UI) stepBox(by int) {
	n, at := len(u.boxes)+1, 0
	if !u.all {
		at = u.at + 1
	}
	if at = ((at+by)%n + n) % n; at == 0 {
		u.toAll()
		return
	}
	u.toBox(at - 1)
}

// boxRowLine is the row of boxes at the window's width: all, then every
// box's name, the choice in [ ] and reversed, so it reads without
// colour or reverse video, each that needs a look followed by its mark
// (Session.Look), and ←→ box at the row's end. The names are the whole
// hosts when they fit, else the shortest leading labels that tell them
// apart (shortNames); when those do not fit either, as many as fit
// round the one in front, with how many are left out at each side
// (‹+2, +3›). One space apart under 80 columns, two from 80, as the
// tabs are. The title bar names the box in front, as far as its width
// lets it.
func (u *UI) boxRowLine(now time.Time) model.Line {
	sep := " "
	if u.w >= 80 {
		sep = "  "
	}
	right := ownLine("←→ box")
	room := u.w - right.Width(door.Width) - 1
	hosts, marks := []string{"all"}, []model.Line{nil}
	for _, b := range u.boxes {
		hosts, marks = append(hosts, b.S.Host), append(marks, b.S.Look(now))
	}
	at := 0
	if !u.all {
		at = u.at + 1
	}
	fits := func(from, to int, names []string) bool {
		return boxItems(names, marks, at, from, to, sep).Width(door.Width) <= room
	}
	names := hosts
	if !fits(0, len(names), names) {
		names = shortNames(hosts)
	}
	from, to := 0, len(names)
	if !fits(from, to, names) {
		from, to = at, at+1
		for grew := true; grew; {
			grew = false
			if to < len(names) && fits(from, to+1, names) {
				to, grew = to+1, true
			}
			if from > 0 && fits(from-1, to, names) {
				from, grew = from-1, true
			}
		}
	}
	return spread(boxItems(names, marks, at, from, to, sep), right, u.w)
}

// boxItems is the row's names from from to to, sep apart: the one at
// front in [ ] and reversed, a mark after each that has one, and how
// many are left out before and after.
func boxItems(names []string, marks []model.Line, front, from, to int, sep string) model.Line {
	var out model.Line
	add := func(s string, c model.Class) {
		if len(out) > 0 {
			out = append(out, model.Seg{T: termtext.From(sep)})
		}
		out = append(out, model.Seg{T: termtext.From(s), C: c})
	}
	if from > 0 {
		add("‹+"+itoa(from), model.Dim)
	}
	for i := from; i < to; i++ {
		if i == front {
			add("["+names[i]+"]", model.Chosen)
		} else {
			add(names[i], model.Plain)
		}
		if marks[i] != nil {
			out = append(append(out, model.Seg{T: termtext.From(" ")}), marks[i]...)
		}
	}
	if to < len(names) {
		add("+"+itoa(len(names)-to)+"›", model.Dim)
	}
	return out
}

// shortNames is each host's shortest run of leading labels that begins
// no other host (dev for dev.example.com beside prod.example.com), the
// whole host where every shorter run does.
func shortNames(hosts []string) []string {
	out := slices.Clone(hosts)
	for i, h := range hosts {
		labels := strings.Split(h, ".")
		for k := 1; k < len(labels); k++ {
			p := strings.Join(labels[:k], ".")
			if !slices.ContainsFunc(hosts, func(o string) bool { return o != h && (o == p || strings.HasPrefix(o, p+".")) }) {
				out[i] = p
				break
			}
		}
	}
	return out
}

// signingNote is the title bar's word while a token is being signed for
// any box of a run of several, naming the box (the one in front's
// first); right, the box in front's own word, when none is.
func (u *UI) signingNote(now time.Time, right model.Line) model.Line {
	bs := u.boxes
	if f := u.front(); f != nil {
		bs = append([]*box{f}, bs...)
	}
	for _, b := range bs {
		if l := b.S.SigningNote(now); l != nil {
			return l
		}
	}
	return right
}

// toBack tells b's engine that no screen of it is open, and to read
// only what the row of boxes shows.
func (b *box) toBack(now time.Time) {
	e := b.S.Engine
	e.Focus("", now)
	e.BoxOpen(false, now)
	e.BackupsOpen(false, now)
	e.AlertsOpen("", now)
	e.SeriesOpen("", "", now)
	e.BoxAlertsOpen(false, now)
	e.BoxRulesOpen(false, now)
	e.RulesOpen("", now)
	e.MeOpen(false, now)
	b.S.LogsShown("", now)
	b.lastFocused, b.back, b.reads = "", true, model.ScreenApps
	e.Back(true, now)
}
