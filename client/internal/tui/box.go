package tui

import (
	"time"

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
	// filter is the apps screen's filter by name.
	filter string
	// lastFocused is the app the engine was last told is open (show).
	lastFocused string
	// viewed is which tabs the person may view as roles last saw it.
	viewed viewable
	// appRows and deployRows are the rows the apps and deploys tables
	// were last drawn with, which their cursors index; appAt and
	// deployAt are the cursors, kept while another box is selected.
	appRows         []model.AppRow
	deployRows      []model.DeployRow
	appAt, deployAt int

	// st is its status in the frame being drawn, set for every box at
	// the top of render: StatusAt alone asks Engine.Health, which
	// clears what it reports, so it is asked once a frame.
	st model.BoxStatus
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

// front is the box the screens show. Every key, screen and surface
// reaches it through here.
func (u *UI) front() *box { return u.boxes[u.at] }

// tick tells every box's engine the time. It runs off the event
// goroutine: boxes is not written after newUI.
func (u *UI) tick(now time.Time) {
	for _, b := range u.boxes {
		b.S.Engine.Tick(now)
	}
}

// several says the run holds more than one box: the row of boxes is
// drawn, and ← → and :box <name> select a box.
func (u *UI) several() bool { return len(u.boxes) > 1 }

// toBox selects box i. The tab is the run's; each box keeps its places,
// its filter, and its tables' rows and cursors. The box left is read
// only for its mark (model.SeatOther), with nothing of it closed: a
// read in flight runs on. The box arrived at shows what its session
// holds, and a tab it does not open, or a stop it met meanwhile, is
// laid out as it comes, saying nothing of the stop. Below the smallest
// window, where the row is not drawn, nothing moves.
func (u *UI) toBox(i int) {
	if i == u.at || u.w < minW || u.h < minH {
		return
	}
	now := u.now()
	b := u.front()
	b.appAt, _ = u.apps.GetSelection()
	b.deployAt, _ = u.deploys.GetSelection()
	b.S.Engine.Sit(model.SeatOther, now)
	u.at = i
	b = u.front()
	b.S.Engine.Sit(model.SeatSelected, now)
	// From the top, so a short list's hold on its end does not carry over
	// and the cursor is brought into view.
	u.apps.ScrollToBeginning().Select(b.appAt, 0)
	u.deploys.ScrollToBeginning().Select(b.deployAt, 0)
	u.overlay = 0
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

// stepBox is ← (-1) and → (1): the box before or after the selected
// one, round the ends.
func (u *UI) stepBox(by int) {
	n := len(u.boxes)
	u.toBox(((u.at+by)%n + n) % n)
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
