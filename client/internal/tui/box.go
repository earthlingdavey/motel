package tui

import (
	"slices"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/smallhoursorg/motel/client/internal/tui/door"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// box is one box of the run: its session, what reads it, and what the
// screens keep of it. The tab, sort, wrap, the metrics window, the
// overlay, the notice, the : and / line and the widgets are the run's
// (UI).
type box struct {
	// S and client are read off the event goroutine (drive, signs,
	// tick), so neither is written after boxOf. client reads it;
	// signing, when set, is given what tells its engine and its title
	// that its token is being signed (Options.Signing).
	S       *model.Session
	client  model.Client
	signing func(func(bool))
	// Resign drops the token last signed, so r signs afresh: a token
	// the box refused for its times is not sent again.
	Resign func()

	// places are each tab's stack and scrolls (tabs.go).
	places map[model.Screen]*place
	kept
	// lastFocused is the app the engine was last told is open (show).
	lastFocused string
	// viewed is which tabs the person may view as roles last saw it.
	viewed viewable
	// st is its status in the frame being drawn, set for every box at
	// the top of render: StatusAt alone asks Engine.Health, which
	// clears what it reports, so it is asked once a frame.
	st model.BoxStatus
}

// kept is what a box's apps tab was left with, beside its place.
type kept struct {
	// filter is the apps screen's filter by name.
	filter string
	// appRows and deployRows are the rows the apps and deploys tables
	// were last drawn with, which their cursors index; appAt and
	// deployAt are the cursors, kept while another box is selected.
	appRows         []model.AppRow
	deployRows      []model.DeployRow
	appAt, deployAt int
}

// boxOf is the box o describes: its session, client and hooks, set
// together, so that no box is read with another's client.
func boxOf(o Options) *box {
	return &box{S: o.Session, client: o.Client, signing: o.Signing, Resign: o.Resign, places: newPlaces()}
}

// boxesOf is every box of o, the first first, each made as boxOf makes
// it.
func boxesOf(o Options) []*box {
	out := []*box{boxOf(o)}
	for _, m := range o.More {
		out = append(out, boxOf(Options{Session: m.Session, Client: m.Client, Signing: m.Signing, Resign: m.Resign}))
	}
	return out
}

// onAll is UI.at at the row's first stop, where no box is selected.
const onAll = -1

// front is the box the screens show, nil under all. Every key, screen
// and surface reaches it through here, so one that acts on a box where
// none is selected stops the run and acts on none.
func (u *UI) front() *box {
	if u.at == onAll {
		return nil
	}
	return u.boxes[u.at]
}

// fresh drops what the screens keep of b, once its session has dropped
// what the box said (Session.forget): its screens, filter and rows.
func (b *box) fresh() {
	b.places, b.filter, b.appRows, b.deployRows = newPlaces(), "", nil, nil
}

// tick tells every box's engine the time. It runs off the event
// goroutine: boxes is not written after newUI.
func (u *UI) tick(now time.Time) {
	for _, b := range u.boxes {
		b.S.Engine.Tick(now)
	}
}

// several says the run holds more than one box: the row of boxes is
// drawn, and ← →, :box <name> and :all move along it.
func (u *UI) several() bool { return len(u.boxes) > 1 }

// toBox selects box i, or all (onAll). The tab is the run's; each box
// keeps its places, its filter, and its tables' rows and cursors, and
// all its places. The box left is read for its mark and what all counts,
// with nothing of it closed: a read in flight runs on. The box arrived
// at shows what its session holds, and a tab it does not open, or a stop
// it met meanwhile, is laid out as it comes, saying nothing of the stop.
// Below the smallest window, where the row is not drawn, nothing moves.
func (u *UI) toBox(i int) {
	if i == u.at || u.tooSmall() {
		return
	}
	u.way = nil
	now := u.now()
	if b := u.front(); b != nil {
		b.appAt, _ = u.apps.GetSelection()
		b.deployAt, _ = u.deploys.GetSelection()
	}
	u.at = i
	u.overlay = 0
	for j, b := range u.boxes {
		seat := model.SeatOther
		switch i {
		case onAll:
			seat = model.SeatAll
		case j:
			seat = model.SeatSelected
		}
		b.S.Engine.Sit(seat, now)
	}
	b := u.front()
	if b == nil {
		u.show()
		return
	}
	// From the top, so a short list's hold on its end does not carry over
	// and the cursor is brought into view.
	u.apps.ScrollToBeginning().Select(b.appAt, 0)
	u.deploys.ScrollToBeginning().Select(b.deployAt, 0)
	if up, why := b.S.StopUp(); up && why == model.NotThisKey {
		// Forgotten while not selected: no screen of it is shown, nor its
		// reads asked, before stopped lays its stop.
		b.places = newPlaces()
	}
	u.roles()
	u.show()
	u.stopped()
	if up, _ := b.S.StopUp(); up {
		u.notice = nil
	}
}

// target is what the cursor of the list in front is on, in the rows as last
// drawn; of the box onAll with no cursor.
func (u *UI) target() model.Thing {
	if on, _ := u.list.GetSelectable(); on {
		row, _ := u.list.GetSelection()
		if at, ok := u.list.GetCell(row, 0).GetReference().(model.Thing); ok {
			return at
		}
	}
	return model.Thing{Box: onAll}
}

// acted is the box and the view that P and an open overlay are of: those in
// front, or under all what overList opened the overlay for, though its row
// may be gone since.
func (u *UI) acted() (*box, model.View) {
	if b := u.front(); b != nil {
		return b, u.top()
	}
	return u.overBox, u.overView
}

// pick is a key that moves the list's cursor. With none it puts one on
// the first row in view, from where the keys that move by more than a row
// go on: the list stays scrolled where a cursor's row went (renderList).
func (u *UI) pick(_ model.View, ev *tcell.EventKey) *tcell.EventKey {
	if on, _ := u.list.GetSelectable(); !on {
		top, _ := u.list.GetOffset()
		u.list.SetSelectable(true, false).Select(top+1, 0)
		switch ev.Key() {
		case tcell.KeyUp, tcell.KeyDown, tcell.KeyRune:
			return nil
		}
	}
	return ev
}

// enterBox is enter on a list under all: the box the cursor is on, at the
// top of a page opened afresh. From the list of boxes that is its box
// screen, from that of every box's apps the app, and from that of their
// alerts the box's alerts, or, for a person who may not view those, the
// alert's app, and from that of their backups the box's backups. Where the
// page is not the person's to view, or the app is not listed now, it is the
// box's list of apps, saying nothing: enter asked for the box, not for a
// tab. A stopped box has it under its stop screen.
func (u *UI) enterBox() {
	at := u.target()
	if at.Box == onAll || u.tooSmall() {
		return
	}
	b := u.boxes[at.Box]
	up, why := b.S.StopUp()
	forgotten := up && why == model.NotThisKey
	tab := u.tab
	if forgotten || !opens(b.S.Access(), tab) {
		tab = model.ScreenApps
	}
	w := &wayBack{list: u.tab, on: at, stack: []model.View{{Screen: tab}}, kept: b.kept}
	w.row, _ = u.list.GetOffset()
	if !forgotten {
		w.place = b.places[tab]
		// A record left there is not wanted now; put back, it is asked for
		// again as it is shown.
		u.cut(b, &place{stack: w.place.stack}, 0)
		if tab == model.ScreenApps && (u.tab == tab || slices.Contains(b.S.Names(), at.App)) {
			w.stack = append(w.stack, model.View{Screen: model.ScreenApp, App: at.App})
			// The cursor of the box's own list is then on the app, with no
			// filter that hides it.
			b.appRows, b.appAt = []model.AppRow{{Name: at.App}}, 1
			if strings.HasPrefix(b.filter, "!") || !strings.Contains(at.App, strings.TrimSpace(b.filter)) {
				b.filter = ""
			}
		}
	}
	// Before the move, so that nothing the box had open in the tab is shown,
	// and asked for, on the way.
	b.places[tab] = &place{stack: w.stack, scrolls: map[int]scrolled{}}
	u.tab = tab
	u.toBox(at.Box)
	u.way, u.notice = w, nil
}

// wayBack is the way from the page enter opened back to the list under all
// it was pressed on: the list's tab, what its cursor was on and how far it
// was scrolled. stack is the page's, its tab first; place and kept are what
// the box had there, place nil once the box is forgotten (fresh).
type wayBack struct {
	list  model.Screen
	on    model.Thing
	row   int
	stack []model.View
	place *place
	kept  kept
}

// atWay says esc now goes back to the list under all: the page enter opened
// is in front, or its box's stop screen.
func (u *UI) atWay() bool {
	return u.way != nil && (u.top().Screen == model.ScreenRefused || slices.Equal(u.stack(), u.way.stack))
}

// toList is esc by the way back: all, with the list as it was, and the box
// left with what it had before enter.
func (u *UI) toList() {
	if u.tooSmall() {
		return
	}
	w, b := u.way, u.front()
	u.way, u.tab = nil, w.list
	u.toBox(onAll)
	if w.place != nil {
		tab := w.stack[0].Screen
		u.cut(b, b.places[tab], 0)
		b.places[tab], b.kept = w.place, w.kept
	}
	// One row, for the cursor, until the list is drawn (renderList).
	u.list.SetCell(1, 0, door.LineCell(nil, false).SetReference(w.on)).
		SetSelectable(true, false).Select(1, 0).SetOffset(w.row, 0)
}

// askAll is ctrl-r under all: of each box, whoami, the list and the
// alerts its watch reads, and its backups where their list is in front.
// Again makes an entry for any read it is given, so another would be kept,
// and made once the box is selected; and what a stopped box is given would
// be made after r.
func (u *UI) askAll() {
	for _, b := range u.boxes {
		if b.S.Engine.Stopped() != model.Running {
			continue
		}
		b.S.Engine.Again(u.now(), model.Job{Kind: model.KWhoAmI}, model.Job{Kind: model.KApps})
		if b.S.BoxViewer() {
			b.S.Engine.Again(u.now(), model.Job{Kind: model.KBoxAlerts})
			if u.top().Screen == model.ScreenAllBackups {
				b.S.Engine.Again(u.now(), model.Job{Kind: model.KBackups})
			}
			continue
		}
		for _, a := range b.S.Names() {
			b.S.Engine.Again(u.now(), model.Job{Kind: model.KAlerts, App: a})
		}
	}
}

// stepBox is ← (-1) and → (1): the stop before or after the one in
// front, round all and the boxes.
func (u *UI) stepBox(by int) {
	n := len(u.boxes) + 1
	u.toBox((u.at+1+by+n)%n - 1)
}

// rowOf is each box's host and its status in the frame, in the row's
// order.
func (u *UI) rowOf() ([]string, []model.BoxStatus) {
	hosts, sts := make([]string, len(u.boxes)), make([]model.BoxStatus, len(u.boxes))
	for i, b := range u.boxes {
		hosts[i], sts[i] = b.S.Host, b.st
	}
	return hosts, sts
}

// boxRow is the row of boxes as this frame draws it.
func (u *UI) boxRow() model.Line {
	hosts, sts := u.rowOf()
	return model.BoxRow(hosts, sts, u.at, u.w, door.Width)
}
