//go:build !race

package tui

// walkSteps is how many steps TestWrongBox takes, and rowBoxes the runs
// TestRowGoldens draws. Under the race detector both are fewer
// (several_race_test.go).
const walkSteps = 2000

var rowBoxes = []int{2, 3, 6, 9}
