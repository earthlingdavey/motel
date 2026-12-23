//go:build race

package model_test

import (
	"time"

	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// paceCheckEvery is how often TestUnselectedPace reads the box's status
// between reads under the race detector: at the pause's start, where
// the status changes between two reads. The test runs on one
// goroutine, so the race detector finds nothing in it, and a read every
// second of its 48 hours is most of its time there. The status is read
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
