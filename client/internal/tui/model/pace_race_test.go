//go:build race

package model_test

import "time"

// paceCheckEvery is how often TestUnselectedPace reads the box's status
// under the race detector. The test runs on one goroutine, so the race
// detector finds nothing in it, and a read every second of its 48 hours
// is most of its time there; every second is read only without -race
// (pace_norace_test.go).
const paceCheckEvery = 5 * time.Second
