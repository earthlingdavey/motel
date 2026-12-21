package tui

import (
	"time"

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
	// were last drawn with, which their cursors index.
	appRows    []model.AppRow
	deployRows []model.DeployRow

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
