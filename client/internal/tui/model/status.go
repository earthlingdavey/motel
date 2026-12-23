package model

import "time"

// The box's status, read once from the facts the engine and the session
// hold into closed types: Link, whether the box answers; Who, what
// whoami said; Access, what the person may view; Alerts, what fires
// that the person may see; and Read, one read's answer (ReadOf). Every
// surface that says one of them draws its words from cells.go, keyed by
// the state, so no surface works a state out on its own.

// Link is whether the box answers: the first state, in this order,
// whose facts hold.
type Link int

// The links.
const (
	// LinkTouch: a token is being signed with a hardware key.
	LinkTouch Link = iota
	// LinkSigning: a token has been signed for WaitingAfter or more.
	LinkSigning
	// LinkSignedOut, LinkNotSigned, LinkBadCert and LinkOtherKey are the
	// engine's stops (SignedOut, NotSigned, BadCertificate, NotThisKey).
	LinkSignedOut
	LinkNotSigned
	LinkBadCert
	LinkOtherKey
	// LinkSlowed: a 429's wait runs.
	LinkSlowed
	// LinkUnheardSilent: nothing has come from the box, and StaleAfter
	// or more reads in a run got no answer.
	LinkUnheardSilent
	// LinkSilent: StaleAfter or more reads in a run got no answer.
	LinkSilent
	// LinkUnheard: nothing has come from the box, and a read got no
	// answer.
	LinkUnheard
	// LinkSlow: fewer than StaleAfter reads in a run got no answer.
	LinkSlow
	// LinkWaiting: a read has waited WaitingAfter or more for its answer.
	LinkWaiting
	// LinkPaused: ten idle minutes, and the watch's reads answer.
	LinkPaused
	// LinkPausedBlind: ten idle minutes, and the watch's newest read
	// failed or none answered.
	LinkPausedBlind
	// LinkRetrying: no stop, and the stop screen is still up.
	LinkRetrying
	// LinkBack: less than 5 s since an answer ended a run of no answer.
	LinkBack
	// LinkRefusedFirst: the last read was refused, and none ever answered.
	LinkRefusedFirst
	// LinkRefused: the last read the box answered was refused.
	LinkRefused
	// LinkAsking: no read has answered yet.
	LinkAsking
	// LinkLive: none of the above.
	LinkLive
)

// Who is what whoami said.
type Who int

// The whos.
const (
	// WhoAsking: no answer held, no failure, and the reads run.
	WhoAsking Who = iota
	// WhoFailedFirst: no answer held, the newest read failed, and the
	// reads run.
	WhoFailedFirst
	// WhoHeld: an answer about this key on this box is held, and not
	// WhoHeldFailing (under a stop a held answer is WhoHeld).
	WhoHeld
	// WhoHeldFailing: an answer about this key is held, its newest read
	// failed, and the reads run.
	WhoHeldFailing
	// WhoOther: whoami answered about another key or box.
	WhoOther
	// WhoNone: no answer held, and the reads are stopped.
	WhoNone
)

// Access is what the person may view.
type Access int

// The accesses.
const (
	// AccessUnknown: no answer about this key is held (Who says why).
	AccessUnknown Access = iota
	// AccessBox: whoami lists a role scoped to the box.
	AccessBox
	// AccessApps: whoami lists roles, none scoped to the box.
	AccessApps
	// AccessNone: whoami lists no role.
	AccessNone
)

// Alerts is what fires that the person may see, from the watch's
// Firing: the first state, in this order, whose facts hold.
type Alerts int

// The alerts' states.
const (
	// AlertsNothingToWatch: no grant, or none of the apps listed is one
	// the person's grants name.
	AlertsNothingToWatch Alerts = iota
	// AlertsAsking: no read of the watch has ended yet.
	AlertsAsking
	// AlertsNotKnown: the count is not known (Firing.Why).
	AlertsNotKnown
	// AlertsNoMonitor: the box has no monitor, and the answer is not old.
	AlertsNoMonitor
	// AlertsQuietMoreOld: none counted, the box held more than it sent,
	// and the count is old.
	AlertsQuietMoreOld
	// AlertsQuietMore: none counted, the box held more than it sent.
	AlertsQuietMore
	// AlertsQuiet: none counted, not old.
	AlertsQuiet
	// AlertsQuietOld: none counted, old.
	AlertsQuietOld
	// AlertsFiringOld: some fire, and the count is old.
	AlertsFiringOld
	// AlertsFiring: some fire.
	AlertsFiring
)

// RowMark is what a box's link and alerts give its mark, worst first;
// its apps may give a worse (BoxNeed).
type RowMark uint8

// The row's marks.
const (
	// RowBroken: the stop screen is up, or the box does not answer.
	RowBroken RowMark = iota + 1
	// RowFiring: alerts fire, by the count held.
	RowFiring
	// RowLinkUnsure: the box answers badly.
	RowLinkUnsure
	// RowCountUnsure: the count is not known, old, or not whole.
	RowCountUnsure
	// RowAsking: the first answers are not in yet.
	RowAsking
	// RowUnwatched: no alerts are watched for this person here.
	RowUnwatched
	// RowQuiet: none fires, by a fresh read.
	RowQuiet
)

// Row is the box's RowMark, from the status alone: the stop
// screen, else the worse of what the link and the alerts give
// (linkRow, alertsRow). With nothing to watch a pause has no count to
// read, and its link gives no reason while whoami's answer, which says
// so, is not old.
func (b BoxStatus) Row() RowMark {
	if b.StopUp {
		return RowBroken
	}
	link := linkRow[b.Link]
	if b.Link == LinkPausedBlind && b.Alerts == AlertsNothingToWatch && !b.MeOld {
		link = RowQuiet
	}
	return min(link, alertsRow[b.Alerts])
}

// Read is one read's answer: the first state, in this order, whose
// facts hold. Stale is a wake's mark (Engine.Woke), and for an app's
// status also its row's rule (three missed reads, or an answer older
// than four of its intervals). "Declined" is an answer with an error
// (Classify's Refused: a 409, a 403 or 404 on a read that keeps its
// answer, a body the client cannot use); "failing" is no answer (a 5xx
// among them), a 429, or a stop.
type Read int

// The reads' states.
const (
	// ReadNotFound: nothing held, and the newest read was answered 404.
	ReadNotFound Read = iota
	// ReadRefused: nothing held, and the newest read was answered 403.
	ReadRefused
	// ReadFailedStale: an app's status, nothing held, the newest read
	// failed, and stale.
	ReadFailedStale
	// ReadFailedFirst: nothing held, and the newest read failed.
	ReadFailedFirst
	// ReadAsking: nothing held, and no read has failed.
	ReadAsking
	// ReadStaleDeclined: an answer held, stale, and the newest read declined.
	ReadStaleDeclined
	// ReadDeclined: an answer held, and the newest read declined.
	ReadDeclined
	// ReadStaleFailing: an answer held, stale, and the newest read failing.
	ReadStaleFailing
	// ReadFailing: an answer held, and the newest read failing.
	ReadFailing
	// ReadStale: an answer held, and stale.
	ReadStale
	// ReadFresh: an answer held, and none of the above.
	ReadFresh
)

// ReadStatus is one read's state, with the held answer's time (for an
// app's status with none, its failure's) and the newest read's failure
// (for a read gated by its app's status, the status's).
type ReadStatus struct {
	State Read
	At    time.Time
	Err   error
}

// Stale says the state carries the token stale.
func (r ReadStatus) Stale() bool {
	return r.State == ReadFailedStale || r.State == ReadStaleDeclined || r.State == ReadStaleFailing || r.State == ReadStale
}

// BoxStatus is the box's status at one frame, and the values its words
// carry.
type BoxStatus struct {
	Link Link
	// Stop is the engine's, and CanAskAgain says ctrl-r would ask: no
	// stop and no 429's wait. A key's hint follows them, not Link.
	Stop        Stop
	CanAskAgain bool
	// StopUp says the stop screen is up, and LastStop the stop it went
	// up for (Session.StopUp).
	StopUp   bool
	LastStop Stop
	Who      Who
	Access   Access
	Alerts   Alerts
	// Me is whoami's read.
	Me     ReadStatus
	Firing Firing
	// Look is what the apps list says (LookAt), and MeOld that whoami's
	// answer is old, by the list's rule (heldOld).
	Look  BoxLook
	MeOld bool
	// Unusable: whoami's and the list's newest answers were both ones the
	// client could not use, where Link says the box answers (LinkLive,
	// LinkBack): something else than motel, most likely.
	Unusable bool
	// Loud: the mark is drawn reversed, for what is new and not seen.
	Loud bool
	// The values: the frame's time, the last answer, the end of a run of
	// no answer, when the token began to be signed, the next retry, a
	// 429's wait left, how long the box has been waited for, and whether
	// whoami failed after r.
	Now, Last, BackAt, SigningAt time.Time
	RetryIn, SlowIn, Waiting     time.Duration
	MeFailedAfterR               bool
}

// StatusAt is the box's status at now. It alone asks Engine.Health,
// which clears its Back when asked: the frame asks it once. (Not named
// Status: TestReadsOnlyThroughActions finds a read by the name of
// Client's methods.)
func (s *Session) StatusAt(now time.Time) BoxStatus {
	b := s.alerting(now)
	h := s.Engine.Health(now)
	if h.Back {
		s.backAt = now
	}
	b.StopUp, b.LastStop = s.StopUp()
	b.Stop, b.CanAskAgain = h.Stop, h.Stop == Running && h.SlowIn == 0
	b.Who, b.Access, b.Me = s.Who(), s.Access(), s.ReadOf(Job{Kind: KWhoAmI}, now)
	b.Last, b.BackAt, b.SigningAt, b.MeFailedAfterR = s.last, s.backAt, s.SigningAt, s.meFailedAfterR
	b.RetryIn, b.SlowIn, b.Waiting = h.RetryIn, h.SlowIn, h.Waiting
	b.Link = s.link(h, now)
	b.Look, b.MeOld = s.LookAt(now), s.heldOld(Job{Kind: KWhoAmI}, MeAlways, now)
	b.Unusable = (b.Link == LinkLive || b.Link == LinkBack) && unusable(s.MeErr) && unusable(s.ListErr)
	return b
}

func (s *Session) link(h Health, now time.Time) Link {
	switch {
	case s.Signing && s.Key.Hardware:
		return LinkTouch
	case s.Signing && !s.SigningAt.IsZero() && now.Sub(s.SigningAt) >= WaitingAfter:
		// A key that needs no touch signs in well under a second; one
		// that takes longer has an agent that asks first, or a stuck
		// one, which the TUI's signer's deadline (cli's signWithin) ends.
		return LinkSigning
	case h.Stop == SignedOut:
		return LinkSignedOut
	case h.Stop == NotSigned:
		return LinkNotSigned
	case h.Stop == BadCertificate:
		return LinkBadCert
	case h.Stop == NotThisKey:
		return LinkOtherKey
	case h.SlowIn > 0:
		return LinkSlowed
	case h.Misses >= StaleAfter && s.unheard:
		return LinkUnheardSilent
	case h.Misses >= StaleAfter:
		return LinkSilent
	case s.unheard:
		return LinkUnheard
	case h.Misses > 0:
		return LinkSlow
	case h.Waiting >= WaitingAfter:
		return LinkWaiting
	case h.Paused && h.WatchRead:
		return LinkPaused
	case h.Paused:
		return LinkPausedBlind
	case s.stopUp:
		// The stop screen is still up after r: the words below it (live
		// and an age from before the stop) would be untrue.
		return LinkRetrying
	case !s.backAt.IsZero() && now.Sub(s.backAt) < 5*time.Second:
		return LinkBack
	case s.refused && s.last.IsZero():
		return LinkRefusedFirst
	case s.refused:
		return LinkRefused
	case s.last.IsZero():
		return LinkAsking
	}
	return LinkLive
}

// alerting is the part of the status the mark draws: the watch's
// Firing, its state, and whether what is new is drawn reversed now: on
// alternate seconds of the wall clock for MoveFor, then still until
// seen.
func (s *Session) alerting(now time.Time) BoxStatus {
	b := s.Firing(now).alerting()
	b.Now, b.Loud = now, b.Firing.New > 0 && (now.Sub(s.alarm.newAt) >= MoveFor || now.Unix()%2 == 0)
	return b
}

// alerting is a Firing, one box's or every box's (Total), and its state.
func (f Firing) alerting() BoxStatus {
	b := BoxStatus{Firing: f, Alerts: AlertsFiring}
	switch {
	case f.Nothing:
		b.Alerts = AlertsNothingToWatch
	case f.Why == NotAsked:
		b.Alerts = AlertsAsking
	case f.Why != Known:
		b.Alerts = AlertsNotKnown
	case f.Off && !f.Old:
		// An old answer of no monitor is an old count of none, below: a
		// monitor may have been added since.
		b.Alerts = AlertsNoMonitor
	case f.N == 0 && f.More && f.Old:
		b.Alerts = AlertsQuietMoreOld
	case f.N == 0 && f.More:
		b.Alerts = AlertsQuietMore
	case f.N == 0 && !f.Old:
		b.Alerts = AlertsQuiet
	case f.N == 0:
		b.Alerts = AlertsQuietOld
	case f.Old:
		b.Alerts = AlertsFiringOld
	}
	return b
}

// Total is every box's alerts as one box's, for the mark under all: its
// Alerts, Firing and Loud, and no other field. A box still asking or not
// known makes the count one of at least so many. An old part makes the
// count old, with no time: one box down for days would date every other
// box's. With no count at all it is not known where any box is, else
// asking where any is, else no monitor where no box has one.
func Total(sts []BoxStatus) BoxStatus {
	f, loud, n := Firing{Worst: MarkLook}, false, [AlertsFiring + 1]int{}
	for _, b := range sts {
		n[b.Alerts]++
		f.More, f.Old = f.More || b.Firing.More, f.Old || b.Firing.Old
		// A box that sent none of the alerts it holds can have new ones:
		// its own mark does not say so, and nor does this.
		if alertsRow[b.Alerts] == RowFiring {
			f.N, f.New, f.Worst = f.N+b.Firing.N, f.New+b.Firing.New, min(f.Worst, b.Firing.Worst)
			loud = loud || b.Loud
		}
	}
	unread, none := n[AlertsAsking]+n[AlertsNotKnown], n[AlertsNoMonitor]+n[AlertsNothingToWatch]
	switch {
	case unread+none < len(sts):
		f.More = f.More || unread > 0
	case n[AlertsNotKnown] > 0:
		f.Why = FailedFirst
	case unread > 0:
		f.Why = NotAsked
	default:
		f.Off, f.Nothing = true, n[AlertsNoMonitor] < len(sts)
	}
	t := f.alerting()
	t.Loud = loud
	return t
}

// Who is what whoami said, by the whoami command's rule: an answer
// about another key or box names no one here.
func (s *Session) Who() Who {
	stop := s.Engine.Stopped()
	switch {
	case stop == NotThisKey || s.Me != nil && !s.Trusted():
		return WhoOther
	case s.Me != nil && s.MeErr != nil && stop == Running:
		return WhoHeldFailing
	case s.Me != nil:
		return WhoHeld
	case s.MeErr != nil && stop == Running:
		return WhoFailedFirst
	case stop == Running:
		return WhoAsking
	}
	return WhoNone
}

// Access is what the person may view, by whoami's answer held: a
// failing read keeps the held answer's.
func (s *Session) Access() Access {
	switch w := s.Who(); {
	case w != WhoHeld && w != WhoHeldFailing:
		return AccessUnknown
	case s.BoxViewer():
		return AccessBox
	case len(s.Me.V.Roles) > 0:
		return AccessApps
	}
	return AccessNone
}

// StopUp says whether the stop screen is up, and the stop it went up
// for. It goes up at a read that stopped every read (Fetch, before the
// engine records it when Prime applies it) or when the engine is seen
// stopped (an apply drive dropped), and comes down once the reads run,
// whoami's answer is held and no stop's failure stands: after r, at the
// answer that clears StopErr.
func (s *Session) StopUp() (bool, Stop) {
	switch stop := s.Engine.Stopped(); {
	case stop != Running:
		s.stopUp, s.lastStop = true, stop
	case s.Me != nil && s.StopErr == nil:
		s.stopUp = false
	}
	return s.stopUp, s.lastStop
}

// Retry is r on a stop screen (Engine.Retry), and says whether it asks:
// only then is whoami's failure since r forgotten, and a read with no
// answer before the stop, since r is a new start.
func (s *Session) Retry(now time.Time) bool {
	if !s.Engine.Retry(now) {
		return false
	}
	s.meFailedAfterR, s.unheard = false, false
	return true
}

// ReadOf is the read j's state at now. An app's alerts, rules and
// series are shown only while its status is not refused, so for those
// a status refused or answered 404 is their state.
func (s *Session) ReadOf(j Job, now time.Time) ReadStatus {
	s.seen(now)
	if j.Kind == KAlerts || j.Kind == KRules || j.Kind == KSeries {
		if st := s.ReadOf(Job{Kind: KStatus, App: j.App}, now); st.State == ReadRefused || st.State == ReadNotFound {
			return st
		}
	}
	at, held, err := s.answer(j)
	stale := held && s.Engine.Woke(j) && j.Kind != KDeploy
	if j.Kind == KStatus && (held || err != nil) {
		misses, onHold, every, woke := s.Engine.Row(j.App)
		stale = !onHold && (woke || misses >= StaleAfter || Stale(now.Sub(at), every))
	}
	out, _ := Classify(err)
	declined := err != nil && out == Refused
	r := ReadStatus{At: at, Err: err}
	switch {
	case !held && NotFound(err):
		r.State = ReadNotFound
	case !held && Forbidden(err):
		r.State = ReadRefused
	case !held && err != nil && stale:
		r.State = ReadFailedStale
	case !held && err != nil:
		r.State = ReadFailedFirst
	case !held:
		r.State = ReadAsking
	case declined && stale:
		r.State = ReadStaleDeclined
	case declined:
		r.State = ReadDeclined
	case err != nil && stale:
		r.State = ReadStaleFailing
	case err != nil:
		r.State = ReadFailing
	case stale:
		r.State = ReadStale
	default:
		r.State = ReadFresh
	}
	return r
}

// heldOld says whether the answer held of the read j, whose interval is
// every, may no longer hold at now: every read has stopped, j is not
// ReadFresh, or the answer is older than every and WaitingAfter. ReadOf
// alone says ReadFresh of an answer nothing asks for again, and of one
// kept while a silent box is tried with another read.
func (s *Session) heldOld(j Job, every time.Duration, now time.Time) bool {
	r := s.ReadOf(j, now)
	return s.Engine.Stopped() != Running || r.State != ReadFresh || overdue(r.At, every, now)
}

// overdue says whether an answer that came at at, to a read made each
// every, is older than that and WaitingAfter.
func overdue(at time.Time, every time.Duration, now time.Time) bool {
	return now.Sub(at) > every+WaitingAfter
}

// answer is what the session holds of the read j: its answer's time,
// whether one is held, and its newest read's failure. An app's status
// with no answer held is timed by its failure, as its row is.
func (s *Session) answer(j Job) (time.Time, bool, error) {
	a := s.apps[j.App]
	if a == nil {
		a = &appData{}
	}
	//exhaustive:enforce
	switch j.Kind {
	case KWhoAmI:
		return held(s.Me, s.MeErr)
	case KApps:
		return held(s.List, s.ListErr)
	case KStatus:
		if a.st == nil {
			return a.errAt, false, a.err
		}
		return held(a.st, a.err)
	case KDeploy:
		r := s.records[j]
		if r == nil {
			return time.Time{}, false, nil
		}
		return held(r.d, r.err)
	case KBox:
		return held(s.BoxSt, s.BoxErr)
	case KBackups:
		return held(s.BackupsSt, s.BackupsErr)
	case KAlerts:
		return held(a.alerts, a.alertsErr)
	case KBoxAlerts:
		return held(s.BoxAlertsSt, s.BoxAlertsErr)
	case KRules:
		return held(a.rules, a.rulesErr)
	case KBoxRules:
		return held(s.BoxRulesSt, s.BoxRulesErr)
	case KSeries, KBoxSeries:
		return held(s.seriesOf(j))
	case KLogs:
		if d := s.logs; d != nil && d.app == j.App {
			return held(d.got, d.err)
		}
		return time.Time{}, false, s.logsFailed[j.App]
	}
	return time.Time{}, false, nil
}

func held[T any](g *Got[T], err error) (time.Time, bool, error) {
	if g == nil {
		return time.Time{}, false, err
	}
	return g.At, true, err
}
