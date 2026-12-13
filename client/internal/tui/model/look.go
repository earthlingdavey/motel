package model

import (
	"encoding/json"
	"time"

	"github.com/smallhoursorg/motel/liveswap/wire"
)

// Look is the box's mark in the row of boxes, a glyph of the title's,
// from what the session holds and with no read of its own: ✖ when every
// read stopped, when the box answered none of its last reads (STALE) or
// none yet and one got no answer, when a critical alert fires by the
// newest count held, or when the list's summary says an app is stopped
// or throttled; ▲ when a warning fires, or an app's watchdog backs off
// or its newest deploy failed and none is on its way; nil when none
// holds, a box whose first reads are in flight among them. A box at the
// back reads its alerts as a paused run does (Engine.Back), so its count
// is as fresh as a paused run's.
func (s *Session) Look(now time.Time) Line {
	s.seen(now)
	m := s.appsLook()
	if s.Engine.Stopped() != Running || s.Engine.Silent() {
		m = MarkBroken
	}
	if f := s.Firing(now); f.Why == Known && f.N > 0 {
		m = min(m, f.Worst)
	}
	if m > MarkLook {
		return nil
	}
	return Line{ownC(m.Glyph(), m.Class())}
}

// appsLook is the worst of the apps' marks the list's summaries give,
// as the apps screen marks a status (statusRow), MarkNone for none: read
// once for each list answered.
func (s *Session) appsLook() Mark {
	if s.List == nil {
		return MarkNone
	}
	if s.List == s.look.of {
		return s.look.apps
	}
	s.look.of, s.look.apps = s.List, MarkNone
	var list wire.Apps
	if json.Unmarshal(s.List.Body, &list) != nil {
		return MarkNone
	}
	for _, a := range list.Apps {
		sm := a.Summary
		switch {
		case sm == nil || sm.CurrentVersion == "":
		case sm.Watchdog == "throttled" || !sm.Running:
			s.look.apps = MarkBroken
		case sm.Watchdog == "backoff" || sm.Deploying == "" && sm.NewestDeploy != nil && sm.NewestDeploy.Status == "failed":
			s.look.apps = min(s.look.apps, MarkLook)
		}
	}
	return s.look.apps
}

// SigningNote is the title bar's word while a token is being signed for
// this box, naming it: in a run of several boxes the one signing may not
// be the one in front. nil while none is, or while a key that needs no
// touch has waited less than WaitingAfter.
func (s *Session) SigningNote(now time.Time) Line {
	return s.signing(now, " for "+s.Host, "")
}

// signing is the title bar's word while a token is being signed: forBox
// after "to sign", and while a key that needs no touch is waited for,
// ago after that.
func (s *Session) signing(now time.Time, forBox, ago string) Line {
	switch {
	case s.Signing && s.Key.Hardware:
		return Line{ownC("TOUCH YOUR KEY to sign"+forBox, Warn)}
	case s.Signing && !s.SigningAt.IsZero() && now.Sub(s.SigningAt) >= WaitingAfter:
		// A key that needs no touch signs in well under a second; one
		// that takes longer has an agent that asks first, or a stuck
		// one: not live while it waits, and the TUI's signer's deadline
		// (cli's signWithin) ends it.
		return Line{ownC("waiting "+Ago(now.Sub(s.SigningAt))+" for the key to sign"+forBox+ago, Warn)}
	}
	return nil
}
