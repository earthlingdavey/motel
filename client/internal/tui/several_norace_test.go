//go:build !race

package tui

// walkSteps is how many steps TestWrongBox takes. Under the race
// detector it takes fewer (several_race_test.go).
const walkSteps = 2000
