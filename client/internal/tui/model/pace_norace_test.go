//go:build !race

package model_test

import "time"

// paceCheckEvery is how often TestUnselectedPace reads the box's status
// between reads: every second. Under the race detector it reads fewer
// (pace_race_test.go).
const paceCheckEvery = time.Second
