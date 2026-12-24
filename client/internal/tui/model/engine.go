package model

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"
)

// Kind is what a job reads.
type Kind int

// The kinds, one a command.
const (
	KWhoAmI Kind = iota
	KApps
	KStatus
	KDeploy
	KBox
	KBackups
	KAlerts
	KBoxAlerts
	// KRules is an app's rules (Job.App), KBoxRules the box's.
	KRules
	KBoxRules
	KSeries
	// KLogs is an app's own lines, followed while the logs screen shows
	// them.
	KLogs
	// KBoxSeries is the box's own series over a window (Job.Range).
	KBoxSeries
)

// Job is one read: of an app, a record's version, a series' window.
type Job struct {
	Kind         Kind
	App, Version string
	Range        string
}

// The box's limit for a person (liveswap/access's limiter): 2 requests
// a second, with a burst of 60.
const (
	BoxRate  = 2.0
	BoxBurst = 60
)

// The cadence. The engine keeps well inside the box's limit: its own
// bucket refills at Rate and holds Burst, half the box's, so the first
// paint of 30 apps is quick and a person's other `motel` command, or
// the client's one retry of a refusal, still has room.
const (
	Rate  = 1.5
	Burst = BoxBurst / 2
	// FocusEvery is the open app's refresh: one read per 5 s.
	FocusEvery = 5 * time.Second
	// BackgroundEvery is the shortest refresh of every other app; with
	// more apps than the rest of the budget reads in it, the interval
	// grows with their number (background).
	BackgroundEvery = 30 * time.Second
	AppsEvery       = 60 * time.Second
	BoxEvery        = 30 * time.Second
	// AllBackupsEvery is each box's backups' refresh under all: they run
	// hourly, and every box is read, not one.
	AllBackupsEvery = 60 * time.Second
	// AlertsEvery is the open app's alerts' refresh while its screen is
	// open: the box asks its Alertmanager at most every 5 s for everyone,
	// and an alert stands for minutes.
	AlertsEvery = 15 * time.Second
	// SeriesEvery is the open metrics screen's refresh: the box asks its
	// store at most every 30 s per app and window for everyone, and the
	// store's newest point is a whole step, a minute at the least.
	SeriesEvery = 30 * time.Second
	// MeEvery is who am I's refresh while its screen is open: a slow one,
	// since a person's grants change by a push, and the open app's 5 s
	// share is not spent while no app is open.
	MeEvery = 60 * time.Second
	// MeAlways is whoami's refresh otherwise, so a grant removed in a
	// push is seen in the title bar; a 403 asks it sooner, at most once
	// in MeEvery.
	MeAlways = 5 * time.Minute
	// Idle pauses polling when no key was pressed for this long, so an
	// unattended TUI does not spend the rate: every read stops but the
	// watch's (watch.go), which go on every PausedWatchEvery, whoami's and,
	// in a run of several boxes, the list's, and the backups' while their
	// list under all is in front. Their token is signed again as at the
	// keys: a key that cannot sign with nobody there (a hardware key's
	// touch, an agent that asks) stops every read at its next signature.
	Idle = 10 * time.Minute
	// StaleAfter missed reads make a value stale.
	StaleAfter = 3
	// NoRetryAfter is the wait for a 429 that names none: 30 s refills
	// the box's whole burst of 60 at 2 a second, so the next read
	// cannot be refused for a burst this session spent.
	NoRetryAfter = time.Duration(BoxBurst/BoxRate) * time.Second
	maxBackoff   = 60 * time.Second
	// ListAgainAfter is the least time between two reads of the list:
	// ctrl-r held on the apps screen asks for it at each key repeat, and
	// the statuses must still have their turn.
	ListAgainAfter = 5 * time.Second
	// RecordAgainAfter is the least time between two reads of a record:
	// enter and esc held, or p and n, open it at each key repeat, and a
	// held ctrl-r asks it at each one.
	RecordAgainAfter = 5 * time.Second
	// AgainAfter is the least time after whoami, or the box, was last
	// read that ctrl-r asks it again: held on who am I or on the box
	// screen, it asks at each key repeat, and the rest must still have
	// their turn.
	AgainAfter = 5 * time.Second
	// RetryEvery is the least time between two r: each may be a touch
	// of a hardware key, and a signature that fails fast must not be
	// asked for as fast as a key repeats.
	RetryEvery = 5 * time.Second
	// WaitingAfter is how long a read waits for its answer before the
	// title bar says so (Health.Waiting): the open app's whole interval,
	// so its next answer is already late. An answer from a box that
	// answers takes well under a second; a slow link's new connection a
	// few round trips; the client gives up at 30 s.
	WaitingAfter = 5 * time.Second
	// share is the part of what is left of the rate after the open app
	// and the list that the other apps are given: the rest is room for
	// a record the person opens and for whoami.
	share = 0.85
)

// Engine decides what to read next and when. It is the only caller of
// the Client: one read at a time, never faster than its bucket, a 429
// waited out for every read, a refusal, an unsigned token or an unverified
// certificate stopping every read until the person asks again (r). It
// keeps no box value; the Session does. Its methods may be called from
// any goroutine.
type Engine struct {
	mu     sync.Mutex
	rate   float64
	tokens float64
	filled time.Time
	jobs   map[Job]*entry
	apps   []string
	focus  string
	// boxOpen is the box screen open: GET / is read only then; meOpen,
	// who am I's, whose whoami is then read every MeEvery; backupsOpen,
	// the backups screen or the box screen, which shows a line of them:
	// GET /_motel/backups is read only then, or under all (backupsAll);
	// boxAlertsOpen, the alerts screen or the box screen, likewise for
	// GET /_motel/alerts.
	boxOpen, meOpen, backupsOpen, boxAlertsOpen bool
	// backupsAll is the list of every box's backups in front
	// (BackupsUnderAll). It is apart from backupsOpen, which a box keeps
	// when it is left on its own backups.
	backupsAll bool
	// boxRulesOpen is the box's rules screen open: GET /_motel/rules is
	// read only then; rulesApp is the app whose rules screen is open,
	// whose GET /_motel/apps/<app>/rules is read only then, "" when none
	// is. Each every BoxEvery: the box evaluates the store's numbers at
	// most every 30 s for everyone.
	boxRulesOpen bool
	rulesApp     string
	// alertsApp is the app whose screen is open, whose alerts are read
	// only then, every AlertsEvery; "" when none is.
	alertsApp string
	// series is the read the metrics screen shows, an app's window or
	// the box's, read only then, every SeriesEvery; the zero Job when
	// none is.
	series Job
	// logs is the read the logs screen follows, an app's lines, made only
	// while it is shown and whoami lists a logs grant on the app
	// (Session.logsAsk), every LogsEvery; the zero Job when none is.
	logs Job
	// meAnswered is when whoami last answered; me403 when a 403 last
	// asked it again.
	meAnswered, me403 time.Time
	// misses counts the reads in a run of no answer from the box at all,
	// and retryAt is when the next read is tried. The run begins only
	// when a read gets no answer while a read of another job had got none
	// and no read was answered since (none is that other job, whose read
	// is the run's first): one read the box does not answer, while it
	// answers the rest (a 5xx on one route), backs off alone and slows
	// nothing else. A job's first read in a row with no answer brings
	// the next-due read of another job forward to now, once (Done), so
	// the run begins at once when the box answers nothing. In a run one
	// read is tried at each retry, and it goes round the jobs (next), so
	// one whose own route fails is not tried at every retry. Any answer
	// from the box ends the run, and a run that had begun ends with
	// whoami asked again.
	misses     int
	none       *Job
	retryAt    time.Time
	slowUntil  time.Time
	stopped    Stop
	touched    time.Time
	left       time.Time // when the box was last left: SeatSelected for another seat (Sit)
	inflight   *Job
	taken      *entry // the entry the read in flight was taken from
	cancel     context.CancelFunc
	recovering bool
	// noneAsked is when none's read began to wait for the box, when it
	// waited WaitingAfter or longer for no answer: the box has been
	// waited for since then (Health).
	noneAsked time.Time
	// waitFrom is when the read in flight began to wait for the box:
	// when it was taken, when its token was signed, or the wake from a
	// sleep it was in flight through, since the box is not waited for
	// while a key is touched or the machine sleeps; zero while its token
	// is being signed (Signing).
	waitFrom time.Time
	// dropped is the read in flight cancelled (Drop): no longer waited
	// for.
	dropped bool
	// lastFocus is when the open app was last read: focus reads, the
	// ones opening an app causes among them, come out of its share.
	lastFocus time.Time
	// lastList is when the list was last read: not again within
	// ListAgainAfter, whatever asks.
	lastList  time.Time
	lastRetry time.Time
	ticked    time.Time
	// latest is the latest time a caller gave: one before it is the
	// wall clock set back (seen).
	latest time.Time
	wake   chan struct{}
	// watch is the watch's reads (Session.follow): the box's alerts
	// every WatchEvery whatever screen is open, each listed app's
	// alerts in the background, or none. listed is the list's names.
	watch  Watch
	listed map[string]bool
	// unasked: a status was never asked yet (next), so the apps screen
	// fills before the watch reads each app's alerts.
	unasked bool
	// seat is what of the run is selected, as this box sees it (Sit).
	seat Seat
	// several: the run has several boxes, and draws a row of them.
	several bool
}

// Seat is where a box sits in the run, which sets how it is read. A
// run of one box is always SeatSelected.
type Seat int

// The seats.
const (
	// SeatSelected: the box is the one selected.
	SeatSelected Seat = iota
	// SeatAll: every box at once is selected.
	SeatAll
	// SeatOther: another box is selected.
	SeatOther
)

// opened is what the screens have open: the open calls' fields.
type opened struct {
	focus, alertsApp, rulesApp            string
	series, logs                          Job
	me, box, backups, boxAlerts, boxRules bool
}

// open is what the reads are worked out from: the fields as the open
// calls left them, or nothing open in any seat but SeatSelected, save a
// viewer of the box's backups in SeatAll (BackupsUnderAll). Only the
// functions that write the fields, decide which entries are kept, or
// draw the selected box's apps table read the fields themselves
// (TestPaceRuleInTwoFunctions).
func (e *Engine) open() opened {
	if e.seat != SeatSelected {
		return opened{backups: e.seat == SeatAll && e.watch == WatchBox && e.backupsAll}
	}
	return opened{e.focus, e.alertsApp, e.rulesApp, e.series, e.logs, e.meOpen, e.boxOpen, e.backupsOpen, e.boxAlertsOpen, e.boxRulesOpen}
}

// watchSlow says whether the watch is at its slow pace at t: the run
// paused, or another box selected. Health and Idle read the pause
// itself.
func (e *Engine) watchSlow(t time.Time) bool { return e.seat == SeatOther || e.idleAt(t) }

// Several says whether the run has several boxes (Sit).
func (e *Engine) Several() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.several
}

// Sit says what of a run of several boxes is selected. A run of one box
// never calls it: once told, the list is read through a pause too, for
// the box's mark on the row. In any seat but SeatSelected only whoami,
// the list and the watch, and in SeatAll the backups (BackupsUnderAll),
// are read, whatever is open, whoami and the list at their pace with
// nothing open; nothing open is closed. The watch is at a paused run's
// pace in SeatOther, and in SeatAll every WatchEvery, or longer when the
// budget needs it or the run is paused. On a change to SeatSelected or
// SeatAll, by a key, what came due meanwhile is due, the apps' places in
// their cycle are laid again for the seat, and the watch, and for
// SeatSelected the open app and who am I, are read at their own pace.
// Under WatchApps the alerts' places are laid again on a change to
// SeatOther too: those laid for the longer cycle of a screen open would
// bunch the alerts read in the shorter one.
func (e *Engine) Sit(seat Seat, now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.seen(now)
	from := e.seat
	to := seat != from && seat != SeatOther
	if from == SeatSelected && seat != SeatSelected {
		e.left = now
	}
	e.seat, e.several = seat, true
	if to {
		e.touched = now
		e.setApps(e.apps, now)
		e.pullIn(now, now.Sub(e.left))
	} else if seat != from && e.watch == WatchApps {
		e.watchApps(now)
	}
	e.poke()
}

// pullIn is the end of a pause or of a time in another seat: the reads
// whose pace either slowed come due no later than their own interval
// after their last answer, each listed app's alerts under WatchApps
// among them, the open app's at its own. away is how long the box was
// not SeatSelected, or paused in it, and is left out of what each read
// has waited since it was due (next); in any other seat the statuses and
// the logs are not read, so their time away goes on (Sit). What a read
// waited before still counts: with slow reads, a box left and selected
// again every minute would otherwise have no status read. Under
// WatchApps the logs screen's first read is made as when it is opened,
// not behind the alerts, as one for lines left is (rank).
func (e *Engine) pullIn(now time.Time, away time.Duration) {
	o := e.open()
	every := map[Job]time.Duration{{Kind: KStatus, App: o.focus}: FocusEvery}
	if o.me {
		every[Job{Kind: KWhoAmI}] = MeEvery
	}
	if !e.watchSlow(now) {
		for i := 0; e.watch == WatchApps && i < len(e.apps); i++ {
			every[Job{Kind: KAlerts, App: e.apps[i]}] = e.appAlertsEvery()
		}
		every[Job{Kind: KBoxAlerts}], every[Job{Kind: KAlerts, App: o.alertsApp}] = WatchEvery, AlertsEvery
		for _, en := range e.jobs {
			if e.seat == SeatSelected {
				en.waits = minTime(now, maxTime(en.due, en.waits).Add(away))
				en.again = en.again && e.watch != WatchApps
			}
		}
	}
	for j, d := range every {
		if en, ok := e.jobs[j]; ok && !en.held && en.misses == 0 && !en.answered.IsZero() {
			en.due = minTime(en.due, en.answered.Add(d))
		}
	}
}

type entry struct {
	due time.Time
	// waits is when the read's wait began, when that is after due: moved
	// on by a pause or a time in other seats (pullIn), for next.
	waits time.Time
	// phase is a background app's place in its cycle, so a pass is
	// spread over it rather than every app coming due at once.
	phase  time.Duration
	misses int
	// held is a read not asked again until the person asks (a 403, a
	// 404, a record read, whatever its read ended in); failed says its
	// last read failed, so asking again (ctrl-r, opening it again)
	// reads it.
	held, failed bool
	once         bool
	// slowed is the read a 429 answered: the first after the wait.
	slowed bool
	// again is a logs read due at once, after one that stopped with lines
	// left after the last it sent (logsMore): it takes its turn among the
	// other apps' reads, not ahead of them, but for the first after a
	// time away under WatchApps (pullIn).
	again bool
	// woke is an answer not read again since the machine slept: stale,
	// whatever its kind (Woke).
	woke bool
	// every is the interval the read after the last answer was due by,
	// against which the row's age is judged; answered is when that
	// answer came.
	every    time.Duration
	answered time.Time
	// asked is when the read was last taken (Take): a record's, whoami's
	// and the box's floors are measured from it, and in a run of no
	// answer the retry goes to the one tried longest ago (next).
	asked time.Time
}

// Stop is why every read stopped, and zero while they run.
type Stop int

// The stops.
const (
	Running Stop = iota
	SignedOut
	NotSigned
	BadCertificate
	// NotThisKey: whoami answered about another key or box.
	NotThisKey
)

// NewEngine starts at now, with whoami due at once, and then the apps
// list.
func NewEngine(now time.Time) *Engine {
	e := &Engine{rate: Rate, tokens: Burst, filled: now, touched: now, latest: now, jobs: map[Job]*entry{}, wake: make(chan struct{}, 1)}
	e.askMe(now)
	e.jobs[Job{Kind: KApps}] = &entry{due: now}
	return e
}

// background is each other app's status's interval: BackgroundEvery, or
// longer (spread).
func (e *Engine) background() time.Duration { return e.spread(BackgroundEvery) }

// spread is the interval of the background reads that share the budget,
// the other apps' statuses and, under WatchApps, their alerts: least, or
// longer when the rate left over after the open app and the list cannot
// read them all in it. In SeatAll no status is read, so none is counted.
func (e *Engine) spread(least time.Duration) time.Duration {
	o, left := e.open(), e.rate-1/AppsEvery.Seconds()
	if o.focus != "" {
		left -= 1 / FocusEvery.Seconds()
	}
	if en, ok := e.jobs[Job{Kind: KAlerts, App: o.alertsApp}]; o.alertsApp != "" && ok && !en.held {
		left -= 1 / AlertsEvery.Seconds()
	}
	if en, ok := e.jobs[o.series]; isSeries(o.series.Kind) && ok && !en.held {
		left -= 1 / SeriesEvery.Seconds()
	}
	if en, ok := e.jobs[o.logs]; o.logs.Kind == KLogs && ok && !en.held {
		left -= 1 / LogsEvery.Seconds()
	}
	if en, ok := e.jobs[Job{Kind: KBoxAlerts}]; e.watch == WatchBox && ok && !en.held {
		left -= 1 / WatchEvery.Seconds()
	}
	n := len(e.apps)
	if o.focus != "" && slices.Contains(e.apps, o.focus) {
		n--
	}
	if e.seat == SeatAll {
		n = 0
	}
	if e.watch == WatchApps {
		// Each app's alerts are read beside the statuses, at their
		// interval but for its least (appAlertsEvery): the open app's at
		// its own, counted above; one held (a 403, a 404) is not read.
		for _, a := range e.apps {
			if en, ok := e.jobs[Job{Kind: KAlerts, App: a}]; ok && !en.held && a != o.alertsApp {
				n++
			}
		}
	}
	if n <= 0 || left <= 0 {
		return least
	}
	need := time.Duration(float64(n) / (left * share) * float64(time.Second))
	return max(least, need)
}

// Interval is how often app is read now: the open app every FocusEvery,
// every other one as background says. A row is stale only against its
// own interval.
func (e *Engine) Interval(app string) time.Duration {
	e.mu.Lock()
	defer e.mu.Unlock()
	if app == e.focus {
		return FocusEvery
	}
	return e.background()
}

// SetApps is the box's list: a new app's status comes due now, and each
// is given its place in the cycle.
func (e *Engine) SetApps(names []string, now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.seen(now)
	e.setApps(names, now)
	e.poke()
}

// setApps is SetApps under the lock. The places it lays are for the
// seat and what is open, so Sit lays them again.
func (e *Engine) setApps(names []string, now time.Time) {
	e.apps = slices.Clone(names)
	e.listed = map[string]bool{}
	for _, n := range names {
		e.listed[n] = true
	}
	keep := map[Job]bool{}
	every := e.background()
	for i, n := range names {
		j := Job{Kind: KStatus, App: n}
		keep[j] = true
		en, ok := e.jobs[j]
		if !ok {
			en = &entry{due: now}
			e.jobs[j] = en
		}
		en.phase = time.Duration(i) * every / time.Duration(len(names))
	}
	for j := range e.jobs {
		if j.Kind == KStatus && !keep[j] && j.App != e.focus {
			delete(e.jobs, j)
			e.dropLocked(j)
		}
	}
	if e.watch == WatchApps {
		e.watchApps(now)
	}
}

// Focus is the app whose screen is open, read every FocusEvery; ""
// when none is. The app left goes back to its place in the cycle.
func (e *Engine) Focus(app string, now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.seen(now)
	if app == e.focus {
		return
	}
	old := e.focus
	e.focus = app
	if en, ok := e.jobs[Job{Kind: KStatus, App: old}]; ok && old != "" {
		// Closed: back to its place in the cycle, and judged by the
		// background interval from now, not the open app's.
		en.due, en.every = e.nextSlot(en, now), e.background()
	}
	if app != "" {
		// Read at once only when its last answer is older than the open
		// app's interval; and never sooner than the open app's share
		// allows (next).
		j := Job{Kind: KStatus, App: app}
		if en, ok := e.jobs[j]; !ok {
			e.jobs[j] = &entry{due: now}
		} else if en.answered.IsZero() || now.Sub(en.answered) >= FocusEvery {
			en.due = now
		} else {
			en.due = en.answered.Add(FocusEvery)
		}
	}
	e.poke()
}

// nextSlot is a background app's next read after now: its phase, plus
// whole intervals from the start of time, so every app keeps its place.
func (e *Engine) nextSlot(en *entry, now time.Time) time.Time {
	return slot(en, now, e.background())
}

// slot is the next time after now at en's phase in a cycle of every:
// a phase laid for a longer cycle (the pause's) is taken within this one.
func slot(en *entry, now time.Time, every time.Duration) time.Time {
	base := now.Truncate(every).Add(en.phase % every)
	for !base.After(now) {
		base = base.Add(every)
	}
	return base
}

// BoxOpen says whether the box screen is open: GET / is read only then.
func (e *Engine) BoxOpen(open bool, now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.seen(now)
	e.boxOpen = open
	if _, ok := e.jobs[Job{Kind: KBox}]; open && !ok {
		e.jobs[Job{Kind: KBox}] = &entry{due: now}
	}
	e.poke()
}

// BackupsOpen says whether a screen that shows the box's backups is
// open (the backups screen, the box screen): GET /_motel/backups is
// read only then, every BoxEvery, as the box's status is, or under all
// (BackupsUnderAll).
func (e *Engine) BackupsOpen(open bool, now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.seen(now)
	e.backupsOpen = open
	if _, ok := e.jobs[Job{Kind: KBackups}]; open && !ok {
		e.jobs[Job{Kind: KBackups}] = &entry{due: now}
	}
	e.poke()
}

// BackupsUnderAll says whether the list of every box's backups is in
// front: in SeatAll GET /_motel/backups is then read every
// AllBackupsEvery, through a pause too, so no row turns old in one; and
// only for a viewer of the box, since the box refuses it to anyone else.
func (e *Engine) BackupsUnderAll(shown bool, now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.seen(now)
	e.backupsAll = shown
	if _, ok := e.jobs[Job{Kind: KBackups}]; shown && !ok {
		e.jobs[Job{Kind: KBackups}] = &entry{due: now}
	}
	e.poke()
}

// backupsEvery is the backups' interval: AllBackupsEvery while they are
// read under all, else BoxEvery. The seat alone does not say it: a read
// in flight when a box is left for all ends in SeatAll, and is still the
// box's own screen's.
func (e *Engine) backupsEvery() time.Duration {
	if e.seat == SeatAll && e.open().backups {
		return AllBackupsEvery
	}
	return BoxEvery
}

// AlertsOpen says whose app screen is open, "" for none: that app's
// alerts are read only then, every AlertsEvery, and on opening it at
// once when they were never answered or their answer is older than
// that, else when it is that old. Another app's read in flight is
// cancelled; its entry is kept, so one refused (a 403, a box older
// than the read's 404) is asked again only by ctrl-r, as a status is.
func (e *Engine) AlertsOpen(app string, now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.seen(now)
	if _, ok := e.jobs[Job{Kind: KAlerts, App: app}]; app == e.alertsApp && (ok || app == "") {
		return
	}
	if old := e.alertsApp; old != "" && old != app && (e.watch != WatchApps || !e.listed[old]) {
		// Under the watch of each app's alerts the read goes on.
		e.dropLocked(Job{Kind: KAlerts, App: old})
	}
	e.alertsApp = app
	if app != "" {
		j := Job{Kind: KAlerts, App: app}
		switch en, ok := e.jobs[j]; {
		case !ok:
			e.jobs[j] = &entry{due: now}
		case en.held, en.misses > 0:
			// Refused, or waiting out its backoff: opening the screen does
			// not ask sooner (ctrl-r asks a refused one).
		case en.answered.IsZero() || now.Sub(en.answered) >= AlertsEvery:
			en.due = minTime(en.due, now)
		default:
			en.due = en.answered.Add(AlertsEvery)
		}
	}
	e.poke()
}

// SeriesOpen says which app's window the metrics screen shows, "" for
// none: that read is made only then, every SeriesEvery, and on opening
// it at once when it was never answered or its answer is older than
// that, else when it is that old; refused, or waiting out a backoff,
// opening it asks no sooner. Another window's read in flight, or
// another app's or the box's, is cancelled; its entry is kept, as an
// app's alerts' is (AlertsOpen), so one refused is asked again only by
// ctrl-r.
func (e *Engine) SeriesOpen(app, rng string, now time.Time) {
	j := Job{}
	if app != "" {
		j = Job{Kind: KSeries, App: app, Range: rng}
	}
	e.openSeries(j, now)
}

// BoxSeriesOpen is SeriesOpen for the box's own metrics screen, over
// rng.
func (e *Engine) BoxSeriesOpen(rng string, now time.Time) {
	e.openSeries(Job{Kind: KBoxSeries, Range: rng}, now)
}

// openSeries is SeriesOpen's, for j, a series read, or the zero Job for
// none: one series read is made at a time, an app's or the box's.
func (e *Engine) openSeries(j Job, now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.seen(now)
	if _, ok := e.jobs[j]; j == e.series && (ok || j == Job{}) {
		return
	}
	if old := e.series; isSeries(old.Kind) && old != j {
		e.dropLocked(old)
	}
	e.series = j
	if j != (Job{}) {
		switch en, ok := e.jobs[j]; {
		case !ok:
			e.jobs[j] = &entry{due: now}
		case en.held, en.misses > 0:
		case en.answered.IsZero() || now.Sub(en.answered) >= SeriesEvery:
			en.due = minTime(en.due, now)
		default:
			en.due = en.answered.Add(SeriesEvery)
		}
	}
	e.poke()
}

// LogsOpen says which app's lines the logs screen follows, "" for none
// (no logs screen, or no logs grant on the app): that read is made only
// then, every LogsEvery, as a series is (SeriesOpen). Another app's read
// in flight is cancelled; its entry is kept.
func (e *Engine) LogsOpen(app string, now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.seen(now)
	j := Job{}
	if app != "" {
		j = Job{Kind: KLogs, App: app}
	}
	if _, ok := e.jobs[j]; j == e.logs && (ok || app == "") {
		return
	}
	if old := e.logs; old.Kind == KLogs && old != j {
		e.dropLocked(old)
	}
	e.logs = j
	if app != "" {
		switch en, ok := e.jobs[j]; {
		case !ok:
			e.jobs[j] = &entry{due: now}
		case en.held, en.misses > 0:
		case en.answered.IsZero() || now.Sub(en.answered) >= LogsEvery:
			en.due, en.again = minTime(en.due, now), false
		default:
			en.due, en.again = en.answered.Add(LogsEvery), false
		}
	}
	e.poke()
}

// logsMore is how a logs read ended, said by the read (readLogs) before
// Done records it: more, it stopped with lines left after the last one
// it sent, and Done makes the next read due at once, within the rate and
// in its turn among the other apps' reads (rank); else at its interval.
func (e *Engine) logsMore(j Job, more bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if en, ok := e.jobs[j]; ok {
		en.again = more
	}
}

// shownOnly says the reads of k are made only while a screen shows
// them, so one whose screen closed keeps its entry, and its backoff,
// for when it opens again: an app's alerts, a series, an app's lines.
func shownOnly(k Kind) bool { return k == KAlerts || isSeries(k) || k == KLogs }

// isSeries says k is a series read, an app's or the box's.
func isSeries(k Kind) bool { return k == KSeries || k == KBoxSeries }

// BoxAlertsOpen says whether a screen that shows the box's alerts is open
// (the alerts screen, the box screen): GET /_motel/alerts is read only
// then, every BoxEvery, as the box's status is; for a viewer of the box
// it is the watch's read too, made on every screen (SetWatch).
func (e *Engine) BoxAlertsOpen(open bool, now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.seen(now)
	e.boxAlertsOpen = open
	if _, ok := e.jobs[Job{Kind: KBoxAlerts}]; open && !ok {
		e.jobs[Job{Kind: KBoxAlerts}] = &entry{due: now}
	}
	e.poke()
}

// SetWatch is the watch's reads, by whoami's roles (Session.follow):
// WatchBox reads the box's alerts every WatchEvery whatever screen is
// open, merged with the alerts and box screens' own read of them;
// WatchApps each listed app's alerts in the background, at
// appAlertsEvery, each half a cycle from its status. The reads of a
// watch left are made again only while a screen shows them.
func (e *Engine) SetWatch(w Watch, now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.seen(now)
	if w == e.watch {
		return
	}
	e.watch = w
	switch w {
	case WatchBox:
		j := Job{Kind: KBoxAlerts}
		if en, ok := e.jobs[j]; !ok {
			e.jobs[j] = &entry{due: now}
		} else if !en.held && en.misses == 0 {
			en.due = minTime(en.due, en.answered.Add(WatchEvery))
		}
	case WatchApps:
		e.watchApps(now)
	}
	e.poke()
}

// watchApps gives every listed app an alerts read, due now when it has
// none, at its place in the cycle half a cycle from its status's; and
// forgets one of an app no longer listed whose screen is not open.
func (e *Engine) watchApps(now time.Time) {
	every := e.appAlertsEvery()
	for _, n := range e.apps {
		if j := (Job{Kind: KAlerts, App: n}); e.jobs[j] == nil {
			e.jobs[j] = &entry{due: now}
		}
	}
	if e.seat == SeatAll {
		// The entries just made count too. A selected box's first places
		// are laid without them (#764).
		every = e.appAlertsEvery()
	}
	for i, n := range e.apps {
		en := e.jobs[Job{Kind: KAlerts, App: n}]
		en.phase = (time.Duration(i)*every/time.Duration(len(e.apps)) + every/2) % every
	}
	for j := range e.jobs {
		if j.Kind == KAlerts && !e.listed[j.App] && j.App != e.alertsApp {
			delete(e.jobs, j)
			e.dropLocked(j)
		}
	}
}

// appAlertsEvery is a background app's alerts' interval under
// WatchApps: AppWatchEvery, WatchEvery in SeatAll, PausedWatchEvery
// while the watch is slow (paused, or another box selected), or longer
// (spread).
func (e *Engine) appAlertsEvery() time.Duration {
	switch {
	case e.watchSlow(e.latest):
		return e.spread(PausedWatchEvery)
	case e.seat == SeatAll:
		return e.spread(WatchEvery)
	}
	return e.spread(AppWatchEvery)
}

// boxWatchEvery is a viewer of the box's watch's interval at now:
// WatchEvery, PausedWatchEvery while the watch is slow.
func (e *Engine) boxWatchEvery(now time.Time) time.Duration {
	if e.watchSlow(now) {
		return PausedWatchEvery
	}
	return WatchEvery
}

// WatchInterval is how often the watch's read j is made at now: the
// box's alerts every WatchEvery, the open app's every AlertsEvery,
// another app's at appAlertsEvery; each PausedWatchEvery or more while
// the watch is slow.
// It notes no time: it is asked from the UI's goroutine with an
// answer's time, which may be before one the reads' goroutine gave, and
// would be taken for the clock set back.
func (e *Engine) WatchInterval(j Job, now time.Time) time.Duration {
	e.mu.Lock()
	defer e.mu.Unlock()
	switch {
	case j.Kind == KBoxAlerts:
		return e.boxWatchEvery(now)
	case j.App == e.open().alertsApp && !e.watchSlow(now):
		return AlertsEvery
	}
	return e.appAlertsEvery()
}

// Idle says whether the reads are paused at now: no key for Idle.
func (e *Engine) Idle(now time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.idleAt(now)
}

// idleAt says whether no key was pressed for Idle at t.
func (e *Engine) idleAt(t time.Time) bool { return t.Sub(e.touched) >= Idle }

// watchAnswers says whether the watch's alerts reads are made and
// answer: one at least has answered and is not held (a refusal), and
// the newest read of none failed.
func (e *Engine) watchAnswers() bool {
	n := 0
	for j, en := range e.jobs {
		switch {
		case !e.watchJob(j) || en.held || j.Kind == KApps || j.Kind == KWhoAmI:
		case en.misses > 0:
			return false
		case !en.answered.IsZero():
			n++
		}
	}
	return n > 0
}

// watchJob says whether j is the watch's read now, which goes on while
// paused: a person with app grants only also reads the list and whoami
// at their own pace, which say which apps are watched (an app added or
// granted while paused).
func (e *Engine) watchJob(j Job) bool {
	switch {
	case j.Kind == KWhoAmI, e.several && j.Kind == KApps:
		// At its own pace, whatever the watch: whoami says which grants
		// hold (one back while away, Session.follow), and releases a read
		// a 403 held once it lists the role again. With several boxes the
		// box's mark on the row is from the list.
		return true
	case e.watch == WatchBox:
		return j.Kind == KBoxAlerts
	case e.watch == WatchApps:
		return j.Kind == KAlerts && e.listed[j.App] || j.Kind == KApps
	}
	return false
}

// BoxRulesOpen says whether the box's rules screen is open: GET
// /_motel/rules is read only then, every BoxEvery, as the box's alerts
// are.
func (e *Engine) BoxRulesOpen(open bool, now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.seen(now)
	e.boxRulesOpen = open
	if _, ok := e.jobs[Job{Kind: KBoxRules}]; open && !ok {
		e.jobs[Job{Kind: KBoxRules}] = &entry{due: now}
	}
	e.poke()
}

// RulesOpen says whose rules screen is open, "" for none: that app's
// rules are read only then, every BoxEvery, as the box's are. Each
// app's entry is kept when its screen closes, so one refused (a 403, a
// box older than the read's 404) is asked again only by ctrl-r, and one
// answered is read again when its turn comes; a read in flight for an
// app whose screen closed ends as it would, its answer kept for it.
func (e *Engine) RulesOpen(app string, now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.seen(now)
	e.rulesApp = app
	if j := (Job{Kind: KRules, App: app}); app != "" {
		if _, ok := e.jobs[j]; !ok {
			e.jobs[j] = &entry{due: now}
		}
	}
	e.poke()
}

func minTime(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

// MeOpen says whether who am I's screen is open. whoami is always
// read, every MeAlways; while who am I is open, every MeEvery, and at
// once on opening it if its answer is older than that.
func (e *Engine) MeOpen(open bool, now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.seen(now)
	if open == e.meOpen {
		return
	}
	e.meOpen = open
	en := e.me()
	switch {
	case open && (e.meAnswered.IsZero() || now.Sub(e.meAnswered) >= MeEvery):
		en.due = now
	case !e.meAnswered.IsZero() && en.misses == 0:
		// Closed: back to its turn, but a whoami whose newest read
		// failed keeps the time that failure gave it (its backoff).
		en.due = e.meAnswered.Add(e.meEvery())
	}
	e.poke()
}

// me is whoami's entry, which is always there.
func (e *Engine) me() *entry {
	j := Job{Kind: KWhoAmI}
	en, ok := e.jobs[j]
	if !ok {
		en = &entry{}
		e.jobs[j] = en
	}
	return en
}

// askMe makes whoami due now.
func (e *Engine) askMe(now time.Time) {
	en := e.me()
	en.due, en.held, en.failed = now, false, false
}

func (e *Engine) meEvery() time.Duration {
	if e.open().me {
		return MeEvery
	}
	return MeAlways
}

// Once is a deploy's record opened: read now, and read again each time
// it is opened, since a rollback or a redeploy rewrites a version's
// record on the box. Not while a read of it is due or in flight (one
// left and cancelled is not); opened within RecordAgainAfter of the
// last asked, it is read once that has passed (next), as ctrl-r's is,
// while it is still open.
func (e *Engine) Once(j Job, now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.seen(now)
	en, ok := e.jobs[j]
	switch {
	case !ok:
		e.jobs[j] = &entry{due: now, once: true}
	case !en.held:
		return // due, or in flight (the same entry, which a read in flight is for)
	default:
		en.held, en.due = false, now
	}
	e.poke()
}

// Drop is a record left: a read of it not yet answered is not wanted,
// and is cancelled when it is in flight. A record never read is
// forgotten; one read before is held as its last read left it.
func (e *Engine) Drop(j Job) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if en, ok := e.jobs[j]; ok && en.once && !en.held {
		if en.answered.IsZero() && !en.failed {
			delete(e.jobs, j)
		} else {
			en.held = true
		}
	}
	e.dropLocked(j)
}

func (e *Engine) dropLocked(j Job) {
	if e.inflight != nil && *e.inflight == j && e.cancel != nil {
		e.cancel()
		e.dropped = true
	}
}

// Again is ctrl-r: the reads of what the screen shows, and nothing
// else, come due now, a held one too (a 403 is asked again only so),
// and a record. A read already due keeps its time, so a held ctrl-r (a
// press at each key repeat) never puts a read that waits behind one
// just asked; the list is held to ListAgainAfter, a record to
// RecordAgainAfter, the open app to FocusEvery (next), whoami and the
// box to AgainAfter (here, so a whoami that r or a 403 asks is not held
// back). A record's read in flight is the one asked for.
func (e *Engine) Again(now time.Time, shown ...Job) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.seen(now)
	for _, j := range shown {
		en, ok := e.jobs[j]
		if !ok {
			en = &entry{once: j.Kind == KDeploy, due: now}
			e.jobs[j] = en
		}
		held := en.held
		en.held, en.failed = false, false
		due := now
		if j.Kind == KWhoAmI || j.Kind == KBox || j.Kind == KBackups || j.Kind == KAlerts || j.Kind == KBoxAlerts || j.Kind == KRules || j.Kind == KBoxRules || isSeries(j.Kind) || j.Kind == KLogs {
			due = maxTime(now, en.asked.Add(AgainAfter))
		}
		if en.due.After(due) || j.Kind == KLogs && held {
			// A logs read's interval (2 s) is shorter than AgainAfter: a hold
			// lifted is asked no sooner than AgainAfter after the last read,
			// so ctrl-r held on a refused read asks once in 5 s.
			en.due = due
		}
		if j.Kind == KAlerts && e.seat == SeatAll {
			// A refused one is counted in the cycle again, with no read
			// of the list to lay the places.
			e.setApps(e.apps, now)
		}
	}
	e.poke()
}

// Retry is r after a stop: one whoami, as a new start, then the reads
// as they were. It is the only way out of a stop, so a refused key is
// asked again once a press, and no more than once in RetryEvery: each
// may sign, and a signature may be a touch. It says whether it asks.
func (e *Engine) Retry(now time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.seen(now)
	if e.stopped == Running || e.inflight != nil || !e.lastRetry.IsZero() && now.Sub(e.lastRetry) < RetryEvery {
		return false
	}
	e.lastRetry = now
	e.stopped = Running
	// A new start: no read before the stop counts toward a run of no
	// answer after it, nor toward a job's own reads failed in a row, nor
	// keeps a job that failed waiting out its backoff: it is due now.
	e.misses, e.none = 0, nil
	for _, en := range e.jobs {
		if en.misses > 0 && en.due.After(now) {
			en.due = now
		}
		en.misses = 0
	}
	e.askMe(now)
	e.poke()
	return true
}

// RetryReady says whether r would ask now: stopped, and RetryEvery
// since the last. The screen forgets the token first, then retries, so
// no read can go out with the refused token between the two.
func (e *Engine) RetryReady(now time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.seen(now)
	return e.stopped != Running && e.inflight == nil && (e.lastRetry.IsZero() || now.Sub(e.lastRetry) >= RetryEvery)
}

// Touch is a key pressed: polling resumes when it had paused.
func (e *Engine) Touch(now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.seen(now)
	slow, away := e.watchSlow(now), now.Sub(e.touched)-Idle
	e.touched = now
	if slow {
		if e.seat == SeatAll {
			// The list's reads laid the places for the pause's longer cycle.
			e.setApps(e.apps, now)
		}
		e.pullIn(now, away)
	}
	e.poke()
}

// Signing is a token being signed inside the read in flight (on), and
// signed: a hardware key's touch is not the box waited for, so the read
// waits for it from when signing ends (Health).
func (e *Engine) Signing(on bool, now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.seen(now)
	e.waitFrom = now
	if on {
		e.waitFrom = time.Time{}
	}
}

// Take returns the read to make now, or false and how long to wait
// before asking again (zero: until woken).
func (e *Engine) Take(now time.Time) (Job, bool, time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.seen(now)
	if e.inflight != nil || e.stopped != Running {
		return Job{}, false, 0
	}
	e.refill(now)
	gate := now
	if e.slowUntil.After(gate) {
		gate = e.slowUntil
	}
	if e.misses > 0 && e.retryAt.After(gate) {
		gate = e.retryAt
	}
	j, due, ok := e.next(gate, nil)
	if !ok {
		return Job{}, false, 0
	}
	if due.After(gate) {
		gate = due
	}
	if e.tokens < 1 {
		if t := now.Add(time.Duration((1 - e.tokens) / e.rate * float64(time.Second))); t.After(gate) {
			gate = t
		}
	}
	if gate.After(now) {
		return Job{}, false, gate.Sub(now)
	}
	e.tokens--
	e.inflight, e.taken, e.dropped = &j, e.jobs[j], false
	e.taken.asked, e.waitFrom = now, now
	if j.Kind == KStatus && j.App == e.open().focus {
		e.lastFocus = now
	}
	if j.Kind == KApps {
		e.lastList = now
	}
	return j, true, 0
}

func maxTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// next is the job to run first of those due by at: a one-off the
// person asked for, then whoami, the open app, the list, and the rest
// by rank, then by when each shows late (key). In a run of no answer, a
// due job whose last read failed goes after every due job whose last
// read did not, and among those that failed the one tried longest ago
// goes first: the run's one read a retry goes round them, so within as
// many retries as there are jobs each due one has had its try, and a
// job whose own route fails cannot take every retry while the box would
// answer another. With none due, it is the one due soonest. skip, when
// not nil, is a job left out.
func (e *Engine) next(at time.Time, skip *Job) (Job, time.Time, bool) {
	var best Job
	var bestDue, bestKey time.Time
	bestRank, found := 99, false
	e.unasked = false
	for j, en := range e.jobs {
		if j.Kind == KStatus && en.asked.IsZero() {
			e.unasked = true
			break
		}
	}
	slow, every, o := e.watchSlow(at), e.background(), e.open()
	for j, en := range e.jobs {
		if (slow || e.seat != SeatSelected) && !e.watchJob(j) && (e.seat != SeatAll || j.Kind != KBackups) {
			// Paused, or in any seat but SeatSelected: watchJob's reads
			// alone go on, and the backups in SeatAll (open, below).
			continue
		}
		if en.held || j.Kind == KBox && !o.box || j.Kind == KBackups && !o.backups || j.Kind == KBoxAlerts && !o.boxAlerts && e.watch != WatchBox || j.Kind == KAlerts && j.App != o.alertsApp && (e.watch != WatchApps || !e.listed[j.App]) ||
			j.Kind == KBoxRules && !o.boxRules || j.Kind == KRules && j.App != o.rulesApp || isSeries(j.Kind) && j != o.series || j.Kind == KLogs && j != o.logs || skip != nil && j == *skip {
			continue
		}
		r := e.rank(j, en)
		due := en.due
		if j.Kind == KStatus && j.App == o.focus && !e.lastFocus.IsZero() {
			due = maxTime(due, e.lastFocus.Add(FocusEvery))
		}
		if j.Kind == KApps && !e.lastList.IsZero() {
			due = maxTime(due, e.lastList.Add(ListAgainAfter))
		}
		if en.once && !en.asked.IsZero() {
			due = maxTime(due, en.asked.Add(RecordAgainAfter))
		}
		if due.After(at) {
			// Not yet due: after every job that is, and among the rest the
			// soonest first, whatever its kind, so the wait it gives is
			// the wait for the next read of any kind.
			r = 100
		}
		key := due
		if r == 5 && e.watch == WatchApps {
			// The title bar's count is old WaitingAfter past the interval
			// of an app's alerts, a row stale only after StaleAfter
			// intervals and one more: a status, or a logs read for lines
			// left, lets the alerts go ahead until it has waited two (the
			// time away left out, pullIn), so it is read before its row is
			// stale, and slow reads that keep alerts due starve none. The
			// interval is the longer of the cycle's now, which a screen
			// opened has just made longer, and its own, which its row is
			// judged by and which is the longer once a screen is closed: by
			// the shorter it would go ahead of alerts already late. One
			// whose last read failed shows that already, and lets none
			// ahead; one never asked, which holds every app's alerts back
			// (rank), is first.
			if j.Kind != KAlerts && en.misses == 0 {
				key = maxTime(due, en.waits).Add((StaleAfter - 1) * max(en.every, every))
				if en.asked.IsZero() {
					key = time.Time{}
				}
			}
			// After a read with no answer, one of another kind: with one
			// route down, two of its reads in a row would be taken for a
			// box that answers nothing.
			if e.none != nil && j.Kind == e.none.Kind {
				r = 6
			}
		}
		if r < 100 && e.misses > 0 && en.misses > 0 {
			r, key = 50, en.asked
		}
		if !found || r < bestRank || r == bestRank && key.Before(bestKey) || r == bestRank && key.Equal(bestKey) && (due.Before(bestDue) || due.Equal(bestDue) && (j.App < best.App || j.App == best.App && j.Kind < best.Kind)) {
			best, bestDue, bestKey, bestRank, found = j, due, key, r, true
		}
	}
	return best, bestDue, found
}

func (e *Engine) rank(j Job, en *entry) int {
	o := e.open()
	switch {
	case en.slowed:
		return -3
	case j.Kind == KWhoAmI:
		// Before any one-off: after a stop it is r's new start, which no
		// record the person had open may go ahead of.
		return -2
	case en.once:
		return 0
	case j.Kind == KStatus && j.App == o.focus:
		return 2
	case j.Kind == KApps:
		return 3
	case j.Kind == KAlerts && j.App != o.alertsApp:
		// The watch's read of a background app's alerts: after every
		// status while one was never asked, so the apps screen fills
		// first; then beside the statuses, by when each shows late
		// (next), so slow reads that keep statuses due starve no app's
		// alerts.
		if e.unasked {
			return 6
		}
		return 5
	case j.Kind == KLogs && en.again:
		// Read at once for lines left: beside the other apps' reads, as
		// their statuses are, so a chatty app's run of them starves none.
		return 5
	case j.Kind == KBox, j.Kind == KBackups, j.Kind == KAlerts, j.Kind == KBoxAlerts, j.Kind == KRules, j.Kind == KBoxRules, isSeries(j.Kind), j.Kind == KLogs:
		return 4
	}
	return 5
}

func (e *Engine) refill(now time.Time) {
	if now.After(e.filled) {
		e.tokens = min(Burst, e.tokens+now.Sub(e.filled).Seconds()*e.rate)
		e.filled = now
	}
}

// Started gives the in-flight read the cancel function of its context,
// so Drop can end it.
func (e *Engine) Started(cancel context.CancelFunc) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.cancel = cancel
}

// Outcome is what a read's error means to the engine.
type Outcome int

// The outcomes.
const (
	Answered Outcome = iota
	// Cancelled: the person left; nothing is counted.
	Cancelled
	// NoAnswer: the box did not answer at all: that read backs off, and
	// every read once reads of two jobs got none (Engine.misses).
	NoAnswer
	// Refused: this read alone failed; the rest carry on.
	Refused
	// Slowed: a 429.
	Slowed
	// Stopped: every read stops until r.
	Stopped
)

// Classify says what err means.
func Classify(err error) (Outcome, Stop) {
	var f *Failure
	switch {
	case err == nil:
		return Answered, Running
	case errors.Is(err, context.Canceled):
		return Cancelled, Running
	case !errors.As(err, &f):
		return NoAnswer, Running
	}
	switch f.Kind {
	case FailSignedOut:
		return Stopped, SignedOut
	case FailNotSigned:
		return Stopped, NotSigned
	case FailCertificate:
		return Stopped, BadCertificate
	case FailAboutAnother:
		return Stopped, NotThisKey
	case FailSlowed:
		return Slowed, Running
	case FailNoAnswer:
		return NoAnswer, Running
	}
	return Refused, Running
}

// Done records how the read taken last ended, at now.
func (e *Engine) Done(j Job, now time.Time, err error) Outcome {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.seen(now)
	taken, waited := e.taken, e.waitFrom
	e.inflight, e.taken, e.cancel = nil, nil, nil
	if taken != nil {
		taken.slowed = false
	}
	out, stop := Classify(err)
	en := e.jobs[j]
	if en == nil || en != taken {
		// Dropped while in flight, and perhaps asked for again since:
		// what is in the table now is not what this read was for.
		e.poke()
		return out
	}
	if fromBox := out == Answered || out == Slowed || out == Refused && !notSent(err) && busyWait(err) == 0; fromBox {
		// A failure the client made without sending anything says
		// nothing of the box, and a run of no answer goes on; nor does a
		// logs read's busy 503, which a starting moteld sends too
		// (FailBusy).
		e.none = nil
		if e.misses > 0 {
			// Back after a run of no answer, whatever the box said: whoami
			// again, since the box may have been upgraded while it did not
			// answer.
			e.misses, e.recovering = 0, true
			if j.Kind != KWhoAmI {
				e.askMe(now)
			}
		}
	}
	if e.dropped && shownOnly(j.Kind) && (out == Answered || out == Refused) {
		// An app's alerts (or a series) whose screen closed while the box
		// answered them:
		// the session does not apply the answer (drive drops it with the
		// read's context), so nothing of it is kept on the entry either,
		// which stays as it was, due again if the screen opens once more.
		// That the box answered is kept, above.
		e.poke()
		return out
	}
	alone := false
	switch out {
	case Answered:
		en.misses, en.failed, en.answered, en.woke = 0, false, now, false
		if j.Kind == KWhoAmI {
			e.meAnswered = now
		}
	case Cancelled:
		// A record read before stays as Drop left it, or as opening it
		// again since asks. An app's alerts are never forgotten so: their
		// entry keeps its backoff, and is due again when their screen is
		// open once more.
		if en.answered.IsZero() && !en.failed && !shownOnly(j.Kind) {
			delete(e.jobs, j)
		}
		e.poke()
		return out
	case NoAnswer:
		en.misses++
		if e.misses > 0 || e.none != nil && *e.none != j {
			// The box answers nothing: every read backs off, by the reads
			// in the run, none's among them.
			e.misses = max(e.misses, 1) + 1
			e.retryAt = now.Add(backoff(e.misses))
		} else {
			// This read alone, so far: it backs off by itself (below), and
			// the run begins if another job's read gets no answer too
			// before any is answered.
			jj := j
			e.none, alone = &jj, true
			// Waited for and not answered: the box goes on being waited
			// for since this read began to wait for it, through the read
			// made next (brought forward, below), so the title bar does not
			// say live between the two. A quick failure (a 5xx on one
			// route) is not carried on.
			e.noneAsked = time.Time{}
			if !waited.IsZero() && now.Sub(waited) >= WaitingAfter {
				e.noneAsked = waited
			}
		}
		// A record is held as a refused one is: a 5xx is no answer too,
		// and a record asked again after each backoff, ahead of every
		// other read, would be the only read made while its screen is
		// open. Opening it again or ctrl-r asks it again.
		if en.once {
			en.failed = true
		}
	case Refused:
		en.misses++
		en.failed = true
		en.held = en.once || Forbidden(err) || NotFound(err)
		// A 403 may be a grant removed in a push: whoami again, so the
		// title bar says what this key now holds; at most once in
		// MeEvery.
		if Forbidden(err) && j.Kind != KWhoAmI && (e.meAnswered.IsZero() || now.Sub(e.meAnswered) >= MeEvery) && now.Sub(e.me403) >= MeEvery {
			e.me403 = now
			e.askMe(now)
		}
	case Slowed:
		var f *Failure
		_ = errors.As(err, &f)
		wait := f.RetryAfter
		if wait <= 0 {
			wait = NoRetryAfter
		}
		// The wait stands in for the backoff of a run of no answer, which
		// the 429, an answer, ended.
		e.slowUntil = now.Add(wait)
		// The bucket is spent and does not fill during the wait, so the
		// reads resume at the rate, not in a burst.
		e.tokens, e.filled = 0, e.slowUntil
		// The rest of the session runs slower, so it is not asked again.
		e.rate = max(0.5, e.rate*0.75)
		// First of all once the wait ends, whatever else came due in it.
		en.due, en.slowed = time.Time{}, true
		e.poke()
		return out
	case Stopped:
		e.stopped = stop
		if stop == NotThisKey {
			e.forgetBox(now)
		}
		return out
	}
	switch {
	case en.once:
		// Answered, refused or not answered: not asked again until the
		// person asks.
		en.held = true

	case j.Kind == KStatus && j.App == e.open().focus:
		en.due, en.every = now.Add(FocusEvery), FocusEvery
	case j.Kind == KStatus:
		en.due, en.every = e.nextSlot(en, now), e.background()
	case j.Kind == KApps:
		en.due = now.Add(AppsEvery)
	case j.Kind == KBoxAlerts && e.watch == WatchBox:
		en.due = now.Add(e.boxWatchEvery(now))
	case j.Kind == KBackups:
		en.due = now.Add(e.backupsEvery())
	case j.Kind == KBox, j.Kind == KBoxAlerts, j.Kind == KRules, j.Kind == KBoxRules:
		en.due = now.Add(BoxEvery)
	case j.Kind == KAlerts && (j.App != e.open().alertsApp || e.watchSlow(now)) && e.watch == WatchApps:
		// A background app's, and while the watch is slow the open one's
		// too.
		en.due = slot(en, now, e.appAlertsEvery())
	case j.Kind == KAlerts:
		en.due = now.Add(AlertsEvery)
	case isSeries(j.Kind):
		en.due = now.Add(SeriesEvery)
	case j.Kind == KLogs && en.again:
		// Lines left after the last one sent (logsMore): at once.
		en.due = now
	case j.Kind == KLogs:
		// A busy box's wait, when it is longer than the interval.
		en.due = now.Add(max(LogsEvery, busyWait(err)))
	case j.Kind == KWhoAmI && out == NoAnswer:
		// Who this key is stays unknown until whoami answers: it is asked
		// again at its own backoff, not at its turn.
		en.due = now.Add(backoff(en.misses))
	case j.Kind == KWhoAmI:
		en.due = now.Add(e.meEvery())
	}
	if alone {
		en.due = maxTime(en.due, now.Add(backoff(en.misses)))
		if en.misses == 1 {
			// Its first in a row: the read of another job that next comes
			// due is made now, once, so a box that answers nothing is not
			// taken for one route for as long as the others wait their
			// turn (a minute for the list, with one app). Answered, the box
			// is up; not, two jobs got none and the run begins (above).
			if k, _, ok := e.next(now, &j); ok && e.jobs[k].due.After(now) {
				e.jobs[k].due = now
			}
		}
	}
	e.poke()
	return out
}

// busyWait is the wait a FailBusy names, zero for any other err.
func busyWait(err error) time.Duration {
	var f *Failure
	if errors.As(err, &f) && f.Kind == FailBusy {
		return f.RetryAfter
	}
	return 0
}

// backoff is the wait after n reads in a row that got no answer: 2 s,
// doubling, to maxBackoff.
func backoff(n int) time.Duration { return min(maxBackoff, time.Second<<min(n, 6)) }

// forgetBox drops every read but whoami's after an answer about another
// key or box: the apps it listed and what was due for them. After r,
// whoami first, then the list, as at the start.
func (e *Engine) forgetBox(now time.Time) {
	e.apps, e.lastFocus, e.lastList, e.alertsApp, e.rulesApp, e.series, e.logs = nil, time.Time{}, time.Time{}, "", "", Job{}, Job{}
	e.watch, e.listed = WatchNone, nil
	for j := range e.jobs {
		if j.Kind != KWhoAmI {
			delete(e.jobs, j)
		}
	}
	e.jobs[Job{Kind: KApps}] = &entry{due: now}
	if e.backupsAll {
		// Under all no screen opens again after r to ask for them.
		e.jobs[Job{Kind: KBackups}] = &entry{due: now}
	}
}

// Health is what the title bar says of the reads.
type Health struct {
	Stop    Stop
	Paused  bool
	Misses  int
	RetryIn time.Duration
	SlowIn  time.Duration
	// Back is set once, on the first answer after a run of none.
	Back bool
	// WatchRead: paused, and the watch's reads answer, the newest of
	// each answered (one refused aside; one at least is read). While
	// paused they are the only reads, so one that fails alone begins no
	// run of no answer: this is what says it.
	WatchRead bool
	// Waiting is how long the box has been waited for: since the read in
	// flight began to wait for it (not one cancelled); or, when a read
	// waited WaitingAfter or longer and got no answer, none answered
	// since, since that one began to. A wake from sleep starts it again.
	Waiting time.Duration
}

// Health is the engine's state at now.
func (e *Engine) Health(now time.Time) Health {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.seen(now)
	h := Health{Stop: e.stopped, Paused: e.idleAt(now), Misses: e.misses, Back: e.recovering}
	h.WatchRead = h.Paused && e.watchAnswers()
	e.recovering = false
	if e.misses > 0 {
		// The next read, as Take would make it: the retry, or the first
		// read due after it, which may be long after it (the list's 60 s).
		at := maxTime(now, e.retryAt)
		if _, due, ok := e.next(at, nil); ok {
			at = maxTime(at, due)
		}
		h.RetryIn = at.Sub(now)
	}
	if e.slowUntil.After(now) {
		h.SlowIn = e.slowUntil.Sub(now)
	}
	switch {
	case e.none != nil && !e.noneAsked.IsZero():
		// From the read that got none, between it and the next too: the
		// frame after its failure is drawn before the next is taken.
		h.Waiting = now.Sub(e.noneAsked)
	case e.inflight != nil && !e.dropped && !e.waitFrom.IsZero():
		h.Waiting = now.Sub(e.waitFrom)
	}
	return h
}

// Row is what the apps table needs of an app's reads: misses in a
// row, whether it is held (not asked until ctrl-r), and the interval
// its age is judged by: the one its next read was due by when its last
// answer came, so an app just opened is not judged by the new one.
func (e *Engine) Row(app string) (misses int, held bool, every time.Duration, woke bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	en, ok := e.jobs[Job{Kind: KStatus, App: app}]
	switch {
	case !ok:
		return 0, false, e.background(), false
	case en.every == 0:
		every = e.background()
		if app == e.focus {
			every = FocusEvery
		}
		return en.misses, en.held, every, en.woke
	}
	return en.misses, en.held, en.every, en.woke
}

// Woke says whether the answer j's read last gave is from before a wake
// from sleep, not read again since: the screen says it is stale. A read
// held (a 403, a 404, a record, which is read once) is not being asked
// again, so it is not marked while it is held, as the apps table's rows
// say none (Row); once ctrl-r lifts the hold it is, until the read
// answers. A record's crumb never says it (RecordAsOf). A read with no
// entry is not marked.
func (e *Engine) Woke(j Job) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	en, ok := e.jobs[j]
	return ok && en.woke && !en.held
}

// WakeAfter is a gap between two ticks of the clock that only a
// machine asleep makes: the TUI's clock ticks every second.
const WakeAfter = 30 * time.Second

// Tick is the clock's tick, every second while the screen is up. A gap
// past WakeAfter is a laptop that slept: every answer kept, of any kind,
// is stale until read again (Woke), the reads are spread over the cycle
// again rather than all due at once, whoami is asked again (the box may
// have changed meanwhile), and the bucket starts empty. now is wall-clock time: a monotonic
// reading stops while the machine sleeps. A step of the clock back is
// seen at whatever call gives the first time after it (seen); the tick
// only makes sure one comes within a second.
func (e *Engine) Tick(now time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.seen(now) {
		e.ticked = now
		return true
	}
	last := e.ticked
	e.ticked = now
	if last.IsZero() || now.Sub(last) <= WakeAfter {
		return false
	}
	e.wakeLocked(now)
	return true
}

// seen is the first thing each call given a time does with it. A time
// before the latest given is the wall clock set back: every time the
// engine keeps is moved back by the step then, before anything is
// recorded at the new time, so none is moved twice; without it no read
// would be due, and the bucket would not fill, for the length of the
// step. Run is woken, since the wait it sleeps on was given before the
// step. A step back past WakeAfter is a wake too (it says whether it
// was one): the clock may have been set back while the machine slept,
// and how old each row is is then not known.
func (e *Engine) seen(now time.Time) bool {
	if !now.Before(e.latest) {
		e.latest = now
		return false
	}
	d := now.Sub(e.latest)
	e.shift(d)
	e.latest = now
	e.poke()
	if -d > WakeAfter {
		e.wakeLocked(now)
		return true
	}
	return false
}

// wakeLocked is a wake from sleep at now (Tick): every read's answer is
// marked stale until it is read again (Woke); the statuses, and the
// watch's reads of the apps' alerts, are spread over their cycle again,
// the open app's status, the list and whoami are due at once, and every
// other read keeps the due time it had.
func (e *Engine) wakeLocked(now time.Time) {
	every, o := e.background(), e.open()
	for j, en := range e.jobs {
		en.woke = true
		if j.Kind == KAlerts && j.App != o.alertsApp && e.watch == WatchApps {
			// Spread over the cycle again, as the statuses are.
			en.due = now.Add(en.phase % e.appAlertsEvery())
			continue
		}
		if j.Kind != KStatus {
			continue
		}
		if j.App == o.focus {
			en.due = now
		} else {
			en.due = now.Add(en.phase % every)
		}
	}
	if en, ok := e.jobs[Job{Kind: KApps}]; ok {
		en.due = now
	}
	e.askMe(now)
	// The box was not waited for while the machine slept: a read in
	// flight through the sleep waits for it from now, and a read that
	// waited and got none before the sleep is not carried on past it
	// (Health), as nothing has been asked since the wake.
	if !e.waitFrom.IsZero() {
		e.waitFrom = now
	}
	e.noneAsked = time.Time{}
	// Empty, and filling from now, or from the end of a 429's wait that
	// still runs, as the 429 left it.
	e.tokens, e.filled = 0, maxTime(now, e.slowUntil)
	e.poke()
}

// shift moves every time the engine keeps by d: due times, answers,
// waits, the bucket's fill time and the last tick.
func (e *Engine) shift(d time.Duration) {
	move := func(ts ...*time.Time) {
		for _, t := range ts {
			if !t.IsZero() {
				*t = t.Add(d)
			}
		}
	}
	move(&e.filled, &e.meAnswered, &e.me403, &e.retryAt, &e.slowUntil, &e.touched, &e.left, &e.lastFocus, &e.lastList, &e.lastRetry, &e.ticked, &e.noneAsked, &e.waitFrom)
	for _, en := range e.jobs {
		move(&en.due, &en.waits, &en.answered, &en.asked)
	}
}

// CanAskAgain says whether ctrl-r would ask now: not while every read
// is stopped, nor while a 429's wait runs.
func (e *Engine) CanAskAgain(now time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.seen(now)
	return e.stopped == Running && !e.slowUntil.After(now)
}

// SlowUntil is the end of a 429's wait, zero when none runs.
func (e *Engine) SlowUntil(now time.Time) time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.seen(now)
	if e.slowUntil.After(now) {
		return e.slowUntil
	}
	return time.Time{}
}

// Stopped is why every read stopped, Running while they run.
func (e *Engine) Stopped() Stop {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.stopped
}

// RateNow is the engine's rate now: Rate, less after a 429.
func (e *Engine) RateNow() float64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.rate
}

// Misses is how many reads of j in a row failed.
func (e *Engine) Misses(j Job) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	if en, ok := e.jobs[j]; ok {
		return en.misses
	}
	return 0
}

// Woken is signalled when something changed what Take would say.
func (e *Engine) Woken() <-chan struct{} { return e.wake }

func (e *Engine) poke() {
	select {
	case e.wake <- struct{}{}:
	default:
	}
}

// Clock is time for the driver: the real one, or a test's.
type Clock interface {
	Now() time.Time
	After(d time.Duration) <-chan time.Time
}

// Run drives the engine until ctx ends: take a read, make it with do,
// record how it ended, then call after (when not nil), so that what
// after does (apply the answer, on the UI's goroutine) sees the engine
// as the read left it: a stop it caused is already a stop.
func (e *Engine) Run(ctx context.Context, clock Clock, do func(ctx context.Context, j Job) error, after func()) {
	for ctx.Err() == nil {
		j, ok, wait := e.Take(clock.Now())
		if !ok {
			var timer <-chan time.Time
			if wait > 0 {
				timer = clock.After(wait)
			}
			select {
			case <-ctx.Done():
			case <-e.wake:
			case <-timer:
			}
			continue
		}
		jctx, cancel := context.WithCancel(ctx)
		e.Started(cancel)
		err := do(jctx, j)
		cancel()
		e.Done(j, clock.Now(), err)
		if after != nil {
			after()
		}
	}
}
