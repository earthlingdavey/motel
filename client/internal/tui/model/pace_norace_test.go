//go:build !race

package model_test

import "time"

// paceCheckEvery is how often TestUnselectedPace reads the box's status
// between reads: every second. Under the race detector it reads fewer
// (pace_race_test.go).
const paceCheckEvery = time.Second

// returnWalk is the numbers of apps TestReturnAcrossTheListsMinute walks
// for each screen open: each from 16 to 22, then every third to 40.
// Under the race detector it walks fewer (pace_race_test.go).
var returnWalk = map[string][]int{
	"app":  {16, 17, 18, 19, 20, 21, 22, 25, 28, 31, 34, 37, 40},
	"logs": {16, 17, 18, 19, 20, 21, 22, 25, 28, 31, 34, 37, 40},
}
