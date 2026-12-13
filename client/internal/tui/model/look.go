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
// is as fresh as a paused run's; under all, as the box in front does
// (Engine.AtPace).
func (s *Session) Look(now time.Time) Line {
	if m := s.look(now); m <= MarkLook {
		return Line{ownC(m.Glyph(), m.Class())}
	}
	return nil
}

// look is Look's mark, MarkNone for none.
func (s *Session) look(now time.Time) Mark {
	s.seen(now)
	m, _, _ := s.appsLook()
	if s.down() {
		m = MarkBroken
	}
	if f := s.Firing(now); f.Why == Known && f.N > 0 {
		m = min(m, f.Worst)
	}
	return m
}

// down says the box cannot be read: every read stopped, or it answers
// none (Engine.Silent).
func (s *Session) down() bool { return s.Engine.Stopped() != Running || s.Engine.Silent() }

// appsLook is the worst of the apps' marks the list's summaries give,
// as the apps screen marks a status (statusRow), MarkNone for none; how
// many apps they mark; and whether they are known: any app carries a
// summary (a box older than them sends names alone), or none is listed;
// read once for each list answered.
func (s *Session) appsLook() (Mark, int, bool) {
	if s.List == nil {
		return MarkNone, 0, false
	}
	if s.List == s.looked.of {
		return s.looked.apps, s.looked.n, s.looked.known
	}
	s.looked.of, s.looked.apps, s.looked.n, s.looked.known = s.List, MarkNone, 0, false
	var list wire.Apps
	if json.Unmarshal(s.List.Body, &list) != nil {
		return MarkNone, 0, false
	}
	s.looked.known = len(list.Apps) == 0
	for _, a := range list.Apps {
		sm := a.Summary
		s.looked.known = s.looked.known || sm != nil
		switch {
		case sm == nil || sm.CurrentVersion == "":
			continue
		case sm.Watchdog == "throttled" || !sm.Running:
			s.looked.apps = MarkBroken
		case sm.Watchdog == "backoff" || sm.Deploying == "" && sm.NewestDeploy != nil && sm.NewestDeploy.Status == "failed":
			s.looked.apps = min(s.looked.apps, MarkLook)
		default:
			continue
		}
		s.looked.n++
	}
	return s.looked.apps, s.looked.n, s.looked.known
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
