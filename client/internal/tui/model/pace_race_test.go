//go:build race

package model_test

import (
	"time"

	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// paceCheckEvery is how often TestSeatPace reads the box's status
// between reads under the race detector: at the pause's start, where
// the status changes between two reads. The test runs on one
// goroutine, so the race detector finds nothing in it, and a read every
// second of its 96 hours is most of its time there. The status is read
// as each read is taken too, where the count is oldest; every second is
// read only without -race (pace_norace_test.go).
const paceCheckEvery = model.Idle

// returnWalk is the numbers of apps TestReturnAcrossTheListsMinute walks
// for each screen open under the race detector: the logs alone, at two
// of the numbers, where a return that does not lay the apps' places
// again reads a status late, and one whose list is due half a minute
// after its last answer reads the list too soon. As above, the race detector finds
// nothing in it (pace_norace_test.go walks every case).
var returnWalk = map[string][]int{"logs": {18, 20}}

// awayStep is the step of the times away TestReturnAfterAMinuteCountNotOld
// walks under the race detector.
const awayStep = 35 * time.Second

// seatHours is TestSeatHour's cases under the race detector: a selected
// box, and all at its shortest interval and at one the budget sets.
var seatHours = []seatHour{
	{model.SeatSelected, 0, 240, 1440, 15 * time.Second},
	{model.SeatAll, 0, 240, 0, 15 * time.Second},
	{model.SeatAll, 1, 240, 0, 15 * time.Second},
	{model.SeatAll, 20, 4539, 0, 16 * time.Second},
}

// pauseGrants is the numbers of apps granted TestPauseReads walks
// under the race detector.
var pauseGrants = []int{3}

// changeApps and changeMoments are what TestSeatChange walks under the
// race detector: at 41 s, alerts whose places a move did not lay again
// are not spread over the cycle.
var (
	changeApps    = []int{0, 20, 28}
	changeMoments = []time.Duration{41 * time.Second}
)

// cycleApps is the numbers of apps TestCycleUnderAll walks under the
// race detector: 38 is where a cycle laid too short reads old longest.
var cycleApps = []int{28, 38}
