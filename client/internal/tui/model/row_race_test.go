//go:build race

package model

// everySelection: under the race detector the row's walks select five
// boxes of each set (selections). They are layout on one goroutine, so
// the race detector finds nothing in them; every box of a set is
// selected only without -race (row_norace_test.go).
const everySelection = false
