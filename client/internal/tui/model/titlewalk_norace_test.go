//go:build !race

package model

// titleWidths are the widths TestTitleWalk lays each title at: every
// one from 60 to 120. Under the race detector it walks fewer
// (titlewalk_race_test.go).
var titleWidths = func() []int {
	var w []int
	for i := 60; i <= 120; i++ {
		w = append(w, i)
	}
	return w
}()
