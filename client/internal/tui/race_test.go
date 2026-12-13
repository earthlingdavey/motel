//go:build race

package tui

// walkSteps is how long TestWrongBox walks: under the race detector,
// which makes each frame about ten times slower and is how make test
// runs, a tenth of its length without.
const walkSteps = 200
