package tui

import "github.com/smallhoursorg/motel/client/internal/tui/model"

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
}

// boxOf is the box o describes: its session, client, signing hook and
// Resign, set together, so that no box is read with another's client.
func boxOf(o Options) *box {
	return &box{S: o.Session, client: o.Client, signing: o.Signing, Resign: o.Resign, places: newPlaces()}
}

// front is the box in front: every screen shown is of it.
func (u *UI) front() *box { return u.boxes[u.at] }
