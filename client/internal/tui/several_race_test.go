//go:build race

package tui

// walkSteps is how many steps TestWrongBox takes under the race
// detector: the walk is the event loop on one goroutine with the
// engines', where a short walk is what the detector needs. Without
// -race it takes 2,000 (several_norace_test.go).
const walkSteps = 200
