// Package boxhealth is moteld's reader of the box it runs on: facts
// about the host, each read on a timer as moteld's account under its
// unit's sandbox, kept in memory, and served as GET /_motel/health to a
// person with a health grant (liveswap's HealthSource). It reads the
// host's state and never writes it. DESIGN-boxhealth.md says what each
// row reads.
package boxhealth

import (
	"context"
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
	// first is how long after the start a row is first read.
	first, every, bound time.Duration
}

// lookAgain is when a row read as look is read again: a look may be a
// moment's, such as a clock not yet synchronised after a boot or a
// package mid-install.
const lookAgain = 5 * time.Minute

// The rows' paces. Every read is of files, the bus, dpkg-query or the
// kernel's clock; a bound lets two reads be missed.
var paces = map[string]pace{
	wire.HealthReboot:        {first: 30 * time.Second, every: time.Hour, bound: 3 * time.Hour},
	wire.HealthMoteldRelease: {first: 30 * time.Second, every: time.Hour, bound: 3 * time.Hour},
	wire.HealthClock:         {first: 30 * time.Second, every: time.Hour, bound: 3 * time.Hour},
	wire.HealthFailedUnits:   {first: 30 * time.Second, every: time.Hour, bound: 3 * time.Hour},
}

// Reader reads the box's health on its own timers and holds what it
// found. Health is safe from any goroutine.
type Reader struct {
	h *host

	mu      sync.Mutex
	started time.Time
	rows    map[string]stored
}

// New is a Reader of this box for a moteld of release (its own,
// caddy.CustomVersion).
func New(release string) *Reader {
	return &Reader{h: realHost(release), rows: map[string]stored{}}
}

// Start starts the timers. liveswap calls it once a process
// (liveswap.HealthSource).
func (r *Reader) Start() {
	r.mu.Lock()
	r.started = r.h.now()
	r.mu.Unlock()
	go r.loop()
}

func (r *Reader) loop() {
	for {
		id, at := r.next()
		if d := at.Sub(r.h.now()); d > 0 {
			time.Sleep(d)
		}
		r.check(id)
	}
}

// next is the row due soonest and when.
func (r *Reader) next() (string, time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.h.now().Round(0)
	var first string
	var at time.Time
	for _, id := range wire.HealthRows {
		due := r.dueLocked(id, now)
		if first == "" || due.Before(at) {
			first, at = id, due
		}
	}
	return first, at
}

func (r *Reader) dueLocked(id string, now time.Time) time.Time {
	p := paces[id]
	if s, ok := r.rows[id]; ok {
		// A read later than now is one the wall clock has stepped back
		// past: it is read again at once.
		if s.at.After(now) {
			return now
		}
		if s.state == wire.HealthLook {
			return s.at.Add(lookAgain)
		}
		return s.at.Add(p.every)
	}
	return r.started.Add(p.first)
}

// check reads one row and keeps the result.
func (r *Reader) check(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	var res result
	switch id {
	case wire.HealthReboot:
		res = r.h.reboot()
	case wire.HealthMoteldRelease:
		res = r.h.moteldRelease(ctx)
	case wire.HealthClock:
		res = r.h.clock(ctx)
	case wire.HealthFailedUnits:
		res = r.h.failedUnits(ctx)
	}
	r.mu.Lock()
	r.rows[id] = stored{result: res, at: r.h.now().Round(0)}
	r.mu.Unlock()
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
