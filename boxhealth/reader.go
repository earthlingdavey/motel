// Package boxhealth is moteld's reader of the box it runs on: facts
// about the host, each read on the reader's own tick as moteld's account
// under its unit's sandbox, kept in memory, and served as GET /_motel/health to a
// person with a health grant (liveswap's HealthSource). It reads the
// host's state and never writes it. DESIGN-boxhealth.md says what each
// row reads.
package boxhealth

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/smallhoursorg/motel/liveswap/wire"
)

// result is one read of a row, before it is stamped.
type result struct {
	state, says, do string
}

// stored is a row as last read.
type stored struct {
	result
	at time.Time
}

// pace is how often a row is read, and how old its result may be before
// it is no longer known.
type pace struct {
	every, bound time.Duration
}

const (
	// firstRead is how long after the start the rows are first read.
	firstRead = 30 * time.Second
	// tick is how often the reader then wakes to read the rows due.
	tick = time.Minute
	// lookAgain is how often a row is read while it says look: a look
	// may be a moment's, such as a clock not yet synchronised after a
	// boot or a package mid-install.
	lookAgain = 5 * time.Minute
)

// The rows' paces. Every read is of files, the bus, or dpkg's, apt's or
// timedatectl's answer; a bound lets two reads be missed.
var paces = map[string]pace{
	wire.HealthSecurityUpdates: {every: time.Hour, bound: 3 * time.Hour},
	wire.HealthReboot:          {every: time.Hour, bound: 3 * time.Hour},
	wire.HealthWindow:          {every: time.Hour, bound: 3 * time.Hour},
	wire.HealthMoteldRelease:   {every: time.Hour, bound: 3 * time.Hour},
	wire.HealthClock:           {every: time.Hour, bound: 3 * time.Hour},
	wire.HealthFailedUnits:     {every: time.Hour, bound: 3 * time.Hour},
}

// Reader reads the box's health on its own tick and holds what it
// found. Health is safe from any goroutine.
type Reader struct {
	h *host

	mu   sync.Mutex
	rows map[string]stored
	// waited is the security row's memory between its reads.
	waited waited
}

// New is a Reader of this box for a moteld of release (its own,
// caddy.CustomVersion).
func New(release string) *Reader {
	return &Reader{h: realHost(release), rows: map[string]stored{}}
}

// Start starts the reader's tick. liveswap calls it once a process
// (liveswap.HealthSource).
func (r *Reader) Start() { go r.loop() }

func (r *Reader) loop() {
	time.Sleep(firstRead)
	for {
		r.readDue()
		time.Sleep(tick)
	}
}

// readDue reads each row due. No due time is kept: each tick asks the
// wall clock afresh, so a step of it, or a pause of the box, is met at
// the next tick.
func (r *Reader) readDue() {
	for _, id := range wire.HealthRows {
		if r.due(id) {
			r.check(id)
		}
	}
}

// due is whether a row is to be read now: never read, read later than
// now (the wall clock stepped back past it), or read longer ago than its
// pace, lookAgain while it says look.
func (r *Reader) due(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.rows[id]
	if !ok {
		return true
	}
	every := paces[id].every
	if s.state == wire.HealthLook {
		every = lookAgain
	}
	now := r.h.now().Round(0)
	return s.at.After(now) || now.Sub(s.at) >= every
}

// check reads one row and keeps the result.
func (r *Reader) check(id string) {
	res := r.read(id)
	r.mu.Lock()
	r.rows[id] = stored{result: res, at: r.h.now().Round(0)}
	r.mu.Unlock()
}

// read reads one row. A read that panics is the row's could not tell,
// not moteld's end: the reader runs in moteld's process, beside the
// sites.
func (r *Reader) read(id string) (res result) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	defer func() {
		if p := recover(); p != nil {
			res = r.h.couldNotTell(id, "the read failed", errors.New("panic: "+clip(fmt.Sprint(p))))
		}
	}()
	switch id {
	case wire.HealthSecurityUpdates:
		r.mu.Lock()
		prev := r.waited
		r.mu.Unlock()
		var seen waited
		res, seen = r.h.securityUpdates(ctx, prev)
		r.mu.Lock()
		r.waited = seen
		r.mu.Unlock()
	case wire.HealthWindow:
		res = r.h.window(ctx)
	case wire.HealthReboot:
		res = r.h.reboot(ctx)
	case wire.HealthMoteldRelease:
		res = r.h.moteldRelease(ctx)
	case wire.HealthClock:
		res = r.h.clock(ctx)
	case wire.HealthFailedUnits:
		res = r.h.failedUnits(ctx)
	}
	return res
}

// Health is what the reader last found, row by row, at the time it is
// asked: a row not read yet, or read longer ago than its bound, could
// not be told. It reads nothing of the host.
func (r *Reader) Health() wire.Health {
	r.mu.Lock()
	defer r.mu.Unlock()
	// On the wall clock, as read_at is: after a pause or a clock step a
	// row's age is the one its read_at shows.
	now := r.h.now().Round(0)
	out := wire.Health{At: now.UTC().Truncate(time.Second), Rows: make([]wire.HealthRow, 0, len(wire.HealthRows))}
	for _, id := range wire.HealthRows {
		s, ok := r.rows[id]
		if !ok {
			out.Rows = append(out.Rows, wire.HealthRow{ID: id, State: wire.HealthCouldNotTell, Says: "not read yet since moteld started"})
			continue
		}
		at := s.at.UTC().Truncate(time.Second)
		row := wire.HealthRow{ID: id, State: s.state, ReadAt: &at, Says: s.says, Do: s.do}
		if bound := paces[id].bound; now.Sub(s.at) > bound {
			row.State = wire.HealthCouldNotTell
			row.Says = "last read " + stamp(s.at) + ", more than " + hours(bound) + " ago"
			row.Do = journalDo
		}
		out.Rows = append(out.Rows, row)
	}
	return out
}

// journalDo is a could not tell's do: the reader names its failure in
// moteld's journal.
const journalDo = "on the box: journalctl -u moteld"

// stamp is a time as a row says it.
func stamp(t time.Time) string { return t.UTC().Format("2006-01-02 15:04 UTC") }

// hours is a bound as a row says it.
func hours(d time.Duration) string { return strconv.Itoa(int(d.Hours())) + " hours" }
