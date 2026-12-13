package tui

import (
	"context"

	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// box is one box of the run: what the session knows of it, and what the
// screens keep of it. The widgets, the tab in front and the : line are
// the run's (UI).
type box struct {
	S *model.Session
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

func newBox(s *model.Session) *box {
	return &box{S: s, places: newPlaces()}
}

// front is the box in front: every screen shown is of it.
func (u *UI) front() *box { return u.boxes[u.at] }

// answer is a read's change to its box's session, with the box it is
// for: fetch alone makes one, so it is never applied to another.
type answer struct {
	b     *box
	apply func()
}

// fetch makes the read j of b with c, b's client.
func (b *box) fetch(ctx context.Context, c model.Client, j model.Job) (answer, error) {
	apply, err := b.S.Fetch(ctx, c, j)
	return answer{b, apply}, err
}

// take applies a on the event goroutine, to its own box's session. The
// screens, the box in front's, then look for a stop or a change of
// roles; an answer for another box changes that box's session alone.
func (u *UI) take(a answer) {
	a.apply()
	if a.b == u.front() {
		u.stopped()
	}
}
