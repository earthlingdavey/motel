//go:build race

package model

// titleWidths are the widths TestTitleWalk lays each title at under the
// race detector: each printed width (60, 80, 100), the widths either
// side of it, and the walk's edges. The walk is layout on one
// goroutine, so the race detector finds nothing in it, and the whole
// walk takes most of CI's time limit under it; every width from 60 to
// 120 is walked only without -race (titlewalk_norace_test.go).
var titleWidths = []int{60, 61, 79, 80, 81, 99, 100, 101, 119, 120}
