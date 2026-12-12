package boxhealth

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/smallhoursorg/motel/liveswap/wire"
)

func newReader(f *fake, clock *time.Time) *Reader {
	f.h.now = func() time.Time { return *clock }
	return &Reader{h: f.h, rows: map[string]stored{}, started: *clock}
}

func rowOf(t *testing.T, h wire.Health, id string) wire.HealthRow {
	t.Helper()
	for _, row := range h.Rows {
		if row.ID == id {
			return row
		}
	}
	t.Fatalf("no row %s", id)
	return wire.HealthRow{}
}

// TestHealthStates: every row is there, in the wire's order, from the
// start; one not read yet, or read longer ago than its bound, could
// not be told, never ok; a read row carries when.
func TestHealthStates(t *testing.T) {
	f := newFake(t)
	clock := now
	r := newReader(f, &clock)
	h := r.Health()
	var ids []string
	for _, row := range h.Rows {
		ids = append(ids, row.ID)
		if row.State != wire.HealthCouldNotTell || row.ReadAt != nil || row.Do != "" || row.Says != "not read yet since moteld started" {
			t.Errorf("before a read: %+v", row)
		}
	}
	if !slices.Equal(ids, wire.HealthRows) || !h.At.Equal(now) {
		t.Errorf("rows %v at %v", ids, h.At)
	}

	for _, id := range wire.HealthRows {
		r.check(id)
	}
	for _, row := range r.Health().Rows {
		if row.ReadAt == nil || !row.ReadAt.Equal(now) || row.State != wire.HealthOK {
			t.Errorf("%s: %s %q read at %v", row.ID, row.State, row.Says, row.ReadAt)
		}
	}

	// Within the bound the row is as read; past it, not known.
	clock = now.Add(3 * time.Hour)
	if row := rowOf(t, r.Health(), wire.HealthClock); row.State != wire.HealthOK {
		t.Errorf("at the bound: %+v", row)
	}
	clock = now.Add(3*time.Hour + time.Second)
	if row := rowOf(t, r.Health(), wire.HealthClock); row.State != wire.HealthCouldNotTell ||
		row.Says != "last read 2026-12-12 13:00 UTC, more than 3 hours ago" || row.Do != journalDo || !row.ReadAt.Equal(now) {
		t.Errorf("stale: %+v", row)
	}
}

// TestSchedule: each row is first read 30 s after the start, then
// hourly; a request reads nothing.
func TestSchedule(t *testing.T) {
	f := newFake(t)
	clock := now
	r := newReader(f, &clock)
	if id, at := r.next(); at.Sub(now) != 30*time.Second || id != wire.HealthRows[0] {
		t.Errorf("first: %s at %v", id, at)
	}
	f.errs[clockSynced] = errors.New("a request read the clock")
	r.Health()
	if len(f.logs.All()) != 0 {
		t.Fatalf("a request read: %v", f.logs.All())
	}
	f.errs[clockSynced] = nil
	f.runs[clockSynced] = "no"
	for _, id := range wire.HealthRows {
		r.check(id)
	}
	// The clock's look is read again in 5 minutes, the rest hourly.
	if id, at := r.next(); at.Sub(now) != 5*time.Minute || id != wire.HealthClock {
		t.Errorf("next: %s at %v", id, at)
	}
	f.runs[clockSynced] = "yes"
	clock = now.Add(5 * time.Minute)
	r.check(wire.HealthClock)
	if _, at := r.next(); at.Sub(now) != time.Hour {
		t.Errorf("next at %v", at)
	}
}

// TestClockStepsBack: after the wall clock steps back, every row read
// later than the new now is read again at once, not when the clock
// catches up with it.
func TestClockStepsBack(t *testing.T) {
	f := newFake(t)
	clock := now
	r := newReader(f, &clock)
	for _, id := range wire.HealthRows {
		r.check(id)
	}
	clock = now.Add(-2 * time.Hour)
	read := map[string]bool{}
	for range wire.HealthRows {
		id, at := r.next()
		if !at.Equal(clock) {
			t.Fatalf("%s due at %v, want at once (%v)", id, at, clock)
		}
		r.check(id)
		read[id] = true
	}
	if len(read) != len(wire.HealthRows) {
		t.Errorf("read again: %v", read)
	}
	if _, at := r.next(); !at.Equal(clock.Add(time.Hour)) {
		t.Errorf("then due at %v", at)
	}
}

// TestWallClock: a row's age is judged on the wall clock, as its
// read_at: the monotonic reading time.Now carries, which a VM's pause
// or a clock step leaves behind the wall, is not kept.
func TestWallClock(t *testing.T) {
	f := newFake(t)
	f.h.now = time.Now
	r := &Reader{h: f.h, rows: map[string]stored{}, started: time.Now()}
	r.check(wire.HealthClock)
	if s := r.rows[wire.HealthClock]; s.at != s.at.Round(0) {
		t.Errorf("kept a monotonic reading: %v", s.at)
	}
}

// TestCouldNotTellIsSaid: a read that fails says so in the journal
// with the error, and the row carries the error clipped.
func TestCouldNotTellIsSaid(t *testing.T) {
	f := newFake(t)
	f.errs[clockSynced] = errorString(strings.Repeat("x", 500))
	r := f.h.clock(context.Background())
	if len(r.says) > 200 || !strings.HasSuffix(r.says, "…") {
		t.Errorf("not clipped: %d", len(r.says))
	}
	said := f.logs.FilterMessage("box health: could not tell").All()
	if len(said) != 1 || said[0].ContextMap()["row"] != wire.HealthClock {
		t.Errorf("logs %v", f.logs.All())
	}
}

type errorString string

func (e errorString) Error() string { return string(e) }
