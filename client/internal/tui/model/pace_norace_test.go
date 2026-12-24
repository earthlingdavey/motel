//go:build !race

package model_test

import (
	"time"

	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// paceCheckEvery is how often TestSeatPace reads the box's status
// between reads: every second. Under the race detector it reads fewer
// (pace_race_test.go).
const paceCheckEvery = time.Second

// returnWalk is the numbers of apps TestReturnAcrossTheListsMinute walks
// for each screen open: each from 16 to 22, and 40.
// Under the race detector it walks fewer (pace_race_test.go).
var returnWalk = map[string][]int{
	"app":  {16, 17, 18, 19, 20, 21, 22, 40},
	"logs": {16, 17, 18, 19, 20, 21, 22, 40},
}

// awayStep is the step of the times away TestReturnAfterAMinuteCountNotOld
// walks (pace_race_test.go walks fewer).
const awayStep = 5 * time.Second

// seatHours is TestSeatHour's cases. Under the race detector it runs
// fewer (pace_race_test.go).
var seatHours = []seatHour{
	{model.SeatSelected, 0, 240, 1440, 15 * time.Second},
	{model.SeatSelected, 20, 2270, 2270, 32 * time.Second},
	{model.SeatAll, 0, 240, 0, 15 * time.Second},
	{model.SeatAll, 1, 240, 0, 15 * time.Second},
	{model.SeatAll, 18, 4320, 0, 15 * time.Second},
	{model.SeatAll, 20, 4539, 0, 16 * time.Second},
	{model.SeatAll, 28, 4539, 0, 22 * time.Second},
	{model.SeatAll, 40, 4539, 0, 32 * time.Second},
	{model.SeatOther, 20, 1200, 0, 60 * time.Second},
}

// pauseGrants is the numbers of apps granted TestPauseReads walks. Under
// the race detector it walks fewer (pace_race_test.go).
var pauseGrants = []int{1, 20, 28, 40}

// changeApps and changeMoments are the numbers of apps and the moments
// TestSeatChange walks. Under the race detector it walks fewer
// (pace_race_test.go).
var (
	changeApps    = []int{0, 1, 18, 20, 28}
	changeMoments = []time.Duration{0, 7 * time.Second, 22 * time.Second, 41 * time.Second}
)

// cycleApps is the numbers of apps TestCycleUnderAll walks. Under the
// race detector it walks fewer (pace_race_test.go).
var cycleApps = []int{2, 18, 20, 28, 33, 38, 40}
