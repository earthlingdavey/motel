package boxhealth

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/smallhoursorg/motel/liveswap/wire"
)

func newReader(f *fake, clock *time.Time) *Reader {
	f.h.now = func() time.Time { return *clock }
	return &Reader{h: f.h, rows: map[string]stored{}}
}

// readAt is when each row was last read.
func readAt(r *Reader) map[string]time.Time {
	at := map[string]time.Time{}
	for id, s := range r.rows {
		at[id] = s.at
	}
	return at
}

// allAt is every row read at t.
func allAt(t time.Time) map[string]time.Time {
	at := map[string]time.Time{}
	for _, id := range wire.HealthRows {
		at[id] = t
	}
	return at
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

	r.readDue()
	for _, row := range r.Health().Rows {
		if row.ReadAt == nil || !row.ReadAt.Equal(now) || row.State != settled(row.ID) {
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

// TestSchedule: a tick reads every row not read yet, then each an hour
// after its read, or 5 minutes while it says look; a request reads
// nothing.
func TestSchedule(t *testing.T) {
	f := newFake(t)
	clock := now
	r := newReader(f, &clock)
	f.errs[clockSynced] = errors.New("a request read the clock")
	r.Health()
	if len(f.logs.All()) != 0 {
		t.Fatalf("a request read: %v", f.logs.All())
	}
	f.errs[clockSynced] = nil
	f.runs[clockSynced] = "no"
	r.readDue()
	want := allAt(now)
	for _, c := range []struct {
		after time.Duration
		read  []string
		then  func()
	}{
		{4 * time.Minute, nil, nil},
		// The clock still says look, then not.
		{5 * time.Minute, []string{wire.HealthClock}, func() { f.runs[clockSynced] = "yes" }},
		{10 * time.Minute, []string{wire.HealthClock}, nil},
		{15 * time.Minute, nil, nil},
		{59 * time.Minute, nil, nil},
		{time.Hour, []string{wire.HealthSecurityUpdates, wire.HealthReboot, wire.HealthWindow, wire.HealthMoteldRelease, wire.HealthFailedUnits}, nil},
		{70 * time.Minute, []string{wire.HealthClock}, nil},
	} {
		clock = now.Add(c.after)
		r.readDue()
		for _, id := range c.read {
			want[id] = clock
		}
		if got := readAt(r); !maps.Equal(got, want) {
			t.Fatalf("at +%v: read %v, want %v", c.after, got, want)
		}
		if c.then != nil {
			c.then()
		}
	}
}

// TestClockSteps: after the wall clock steps, back or forward, before
// the first read or after it, the next tick reads what the step made
// due, and a row is never left stale or not read.
func TestClockSteps(t *testing.T) {
	f := newFake(t)
	clock := now
	r := newReader(f, &clock)
	// Back before the first read.
	clock = now.Add(-2 * time.Hour)
	r.readDue()
	if got := readAt(r); !maps.Equal(got, allAt(clock)) {
		t.Errorf("stepped back before the first read: %v", got)
	}

	// Back after a read: each row was read later than now.
	clock = now
	r = newReader(f, &clock)
	r.readDue()
	clock = now.Add(-2 * time.Hour)
	r.readDue()
	if got := readAt(r); !maps.Equal(got, allAt(clock)) {
		t.Errorf("stepped back: %v", got)
	}
	clock = clock.Add(tick)
	r.readDue()
	if got := readAt(r); !maps.Equal(got, allAt(now.Add(-2*time.Hour))) {
		t.Errorf("a tick after: %v", got)
	}

	// Forward past the bound: stale until the next tick reads it.
	clock = now
	r = newReader(f, &clock)
	r.readDue()
	clock = now.Add(4 * time.Hour)
	if row := rowOf(t, r.Health(), wire.HealthReboot); row.State != wire.HealthCouldNotTell {
		t.Errorf("past the bound: %+v", row)
	}
	r.readDue()
	for _, row := range r.Health().Rows {
		if row.State != settled(row.ID) || !row.ReadAt.Equal(clock) {
			t.Errorf("a tick after the step: %+v", row)
		}
	}
}

// TestWallClock: a row's age is judged on the wall clock, as its
// read_at: the monotonic reading time.Now carries, which a VM's pause
// or a clock step leaves behind the wall, is not kept.
func TestWallClock(t *testing.T) {
	f := newFake(t)
	f.h.now = time.Now
	r := &Reader{h: f.h, rows: map[string]stored{}}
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

// TestAPanicIsARow: a read that panics leaves moteld up, and says so in
// its row and the journal; the other rows are read as before.
func TestAPanicIsARow(t *testing.T) {
	f := newFake(t)
	changed := f.h.changed
	f.h.changed = func(name string) (time.Time, error) {
		if strings.HasPrefix(name, "/lib/modules/") {
			panic("index out of range" + strings.Repeat(" and more", 100000))
		}
		return changed(name)
	}
	clock := now
	r := newReader(f, &clock)
	r.readDue()
	h := r.Health()
	if row := rowOf(t, h, wire.HealthReboot); row.State != wire.HealthCouldNotTell || !strings.HasPrefix(row.Says, "the read failed: panic: index out of range and more") || len(row.Says) > 200 {
		t.Errorf("reboot row %+v", row)
	}
	if row := rowOf(t, h, wire.HealthClock); row.State != wire.HealthOK {
		t.Errorf("clock row %+v", row)
	}
	said := f.logs.FilterMessage("box health: could not tell").All()
	if len(said) != 1 || said[0].ContextMap()["row"] != wire.HealthReboot || len(fmt.Sprint(said[0].ContextMap()["error"])) > 200 {
		t.Errorf("logs %d", len(fmt.Sprint(f.logs.All())))
	}
}

// settled is a row's state on the fake box: the window and the security
// row are facts.
func settled(id string) string {
	if id == wire.HealthWindow || id == wire.HealthSecurityUpdates {
		return wire.HealthFact
	}
	return wire.HealthOK
}
