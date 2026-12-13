package cli

import (
	"context"
	"errors"

	"github.com/smallhoursorg/motel/client/internal/client"
)

// newest is the newest release's request, started beside a read: line
// waits for it to end, at most client.ReleaseWait after it began.
type newest struct {
	done   chan struct{}
	tag    string
	err    error
	cancel context.CancelFunc
}

// askNewest starts the request for the newest release, or returns nil
// where none is made: under --json, with MOTEL_RELEASE_CHECK off, or
// with no address to ask (a test's Env).
func (r *runner) askNewest(ctx context.Context) *newest {
	if r.json || r.env.Releases == "" || !onUnlessOff(r.env.Getenv("MOTEL_RELEASE_CHECK")) {
		return nil
	}
	ctx, cancel := context.WithCancel(ctx)
	n := &newest{done: make(chan struct{}), cancel: cancel}
	go func() {
		defer close(n.done)
		n.tag, n.err = client.Newest(ctx, r.env.Transport, r.env.Releases)
	}()
	return n
}

// stop ends the request unread: the read beside it failed.
func (n *newest) stop() {
	if n != nil {
		n.cancel()
	}
}

// boxRelease is the box's release as whoami gave it, when read is set;
// "" is a build that links none.
type boxRelease struct {
	version string
	read    bool
}

// line is "" when the command was interrupted; else what the client says of the newest release beside its own,
// and the box's when box is not nil: the tag, held to the release
// grammar, and each release as known, with no verdict. A box's or the
// client's version that is no release (a dev build's) is said as it
// is, and is never the newest.
func (n *newest) line(mine string, box *boxRelease) string {
	<-n.done
	n.cancel()
	if errors.Is(n.err, context.Canceled) {
		return ""
	}
	if n.err != nil {
		return "could not ask github.com for the newest release: " + n.err.Error()
	}
	head := "newest release " + n.tag + " (github.com): "
	same := client.SameRelease(mine, n.tag)
	if box == nil {
		if same {
			return head + "this client runs it"
		}
		return head + "this client runs " + mine
	}
	if same && box.read && client.SameRelease(box.version, n.tag) {
		return head + "this box and this client run it"
	}
	says := "this box runs " + box.version
	switch {
	case !box.read:
		says = "this box's release could not be read"
	case box.version == "":
		says = "this box names no release"
	}
	return head + says + ", this client " + mine
}
