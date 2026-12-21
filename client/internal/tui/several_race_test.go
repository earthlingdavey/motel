//go:build race

package tui

// Under the race detector TestWrongBox walks 200 steps and
// TestRowGoldens draws nine boxes only: both are the event loop on one
// goroutine with the engines', where a short run is what the detector
// needs, and the whole of each runs without -race
// (several_norace_test.go).
const walkSteps = 200

var rowBoxes = []int{9}
