//go:build !race

package model

// everySelection: without the race detector TestRowFitsEveryWidth and
// TestNewAlertIsLoudOnTheRow select every box of a set up to 40; under
// it, five (row_race_test.go).
const everySelection = true
