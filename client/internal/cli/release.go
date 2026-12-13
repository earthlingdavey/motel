package cli

import (
	"context"
	"errors"

	"github.com/smallhoursorg/motel/client/internal/client"
)

// latest is the latest release's request, started beside a read: line
// waits for it to end, at most client.ReleaseWait after it began.
type latest struct {
	done   chan struct{}
	tag    string
	err    error
	cancel context.CancelFunc
}

// askLatest starts the request for the latest release, or returns nil
// where none is made: under --json, with MOTEL_RELEASE_CHECK off, or
// with no address to ask (a test's Env).
func (r *runner) askLatest(ctx context.Context) *latest {
	if r.json || r.env.Releases == "" || !onUnlessOff(r.env.Getenv("MOTEL_RELEASE_CHECK")) {
		return nil
	}
	ctx, cancel := context.WithCancel(ctx)
	l := &latest{done: make(chan struct{}), cancel: cancel}
	go func() {
		defer close(l.done)
		l.tag, l.err = client.Latest(ctx, r.env.Transport, r.env.Releases)
	}()
	return l
}

// stop ends the request unread: the read beside it failed.
func (l *latest) stop() {
	if l != nil {
		l.cancel()
	}
}

// boxRelease is the box's release as whoami gave it, when read is set;
// "" is a build that links none. other is a whoami about another key or
// box, whose release is not this box's.
type boxRelease struct {
	version     string
	read, other bool
}

// line is "" when the command was interrupted; else what the client
// says of the latest release beside its own, and the box's when box is
// not nil: the tag, held to the release grammar, and each release as
// known, with no verdict. A version that is no release (a dev build's)
// is said as it is, and is never the latest. When GitHub did not
// answer, the releases read are still said.
func (l *latest) line(mine string, box *boxRelease) string {
	<-l.done
	l.cancel()
	if errors.Is(l.err, context.Canceled) {
		return ""
	}
	if l.err != nil {
		return "could not ask github.com for the latest release: " + l.err.Error() + "; " + releases(mine, box)
	}
	head := "latest release " + l.tag + " (github.com): "
	same := client.SameRelease(mine, l.tag)
	switch {
	case box == nil && same:
		return head + "this client runs it"
	case box != nil && same && box.read && !box.other && client.SameRelease(box.version, l.tag):
		return head + "this box and this client run it"
	}
	return head + releases(mine, box)
}

// releases says the client's release, and the box's when box is not
// nil, as read.
func releases(mine string, box *boxRelease) string {
	if box == nil {
		return "this client runs " + mine
	}
	says := "this box runs " + box.version
	switch {
	case box.other:
		says = "whoami answered about another key or box"
	case !box.read:
		says = "this box's release could not be read"
	case box.version == "":
		says = "this box names no release"
	}
	return says + ", this client " + mine
}
