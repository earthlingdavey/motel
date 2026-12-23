package model

import "time"

// Look is what the box's list of apps says of them: the first state, in
// this order, whose facts hold.
type Look int

// The looks.
const (
	// LookAsking: no list held, none failed, and the reads run.
	LookAsking Look = iota
	// LookNotKnown: no list held, and its newest read failed or every
	// read has stopped.
	LookNotKnown
	// LookNoSummary: an app listed has no summary: its box is older than
	// v0.8.0, the entry has an error in its place, or the client left out
	// one it could not take; or its status was refused since.
	LookNoSummary
	// LookOld: every app has a summary, and the list is old (heldOld).
	LookOld
	// LookKnown: every app has a summary, or none is listed, by a list
	// that is not old.
	LookKnown
)

// BoxLook is a Look and the values its words carry.
type BoxLook struct {
	Look Look
	// Apps is how many apps are listed. Need is how many of them have a
	// status (Session.one) whose mark counts as needing a look: of
	// LookNoSummary, not every app that may.
	Apps, Need int
	// Worst is the worst of those marks, MarkNone when there is none.
	Worst Mark
	// Old says the list is old: LookNoSummary holds of an old list and of
	// a fresh one.
	Old bool
}

// LookAt is the box's Look at now.
func (s *Session) LookAt(now time.Time) BoxLook {
	b := BoxLook{Worst: MarkNone}
	if s.List == nil {
		if s.ListErr != nil || s.Engine.Stopped() != Running {
			b.Look = LookNotKnown
		}
		return b
	}
	b.Look, b.Apps, b.Old = LookKnown, len(s.List.V.Apps), s.heldOld(Job{Kind: KApps}, AppsEvery, now)
	if b.Old {
		b.Look = LookOld
	}
	for _, e := range s.List.V.Apps {
		st, held, _ := s.one(e)
		none := e.Summary == nil || e.Error != ""
		if none || !held {
			b.Look = LookNoSummary
		}
		// A status not read since, with no summary beside it, is not known
		// to hold.
		if _, m, _ := appOf(st); held && m < MarkNone && (!none || !s.ReadOf(Job{Kind: KStatus, App: e.Name}, now).Stale()) {
			b.Need++
			b.Worst = min(b.Worst, m)
		}
	}
	return b
}
