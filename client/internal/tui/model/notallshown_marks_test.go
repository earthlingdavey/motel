package model_test

import "testing"

// TestLackMapsEnforced: every map in notallshown.go is held to have a row
// for each of its keys, as those in cells.go are.
func TestLackMapsEnforced(t *testing.T) {
	t.Parallel()
	if bad := unenforced(t, "notallshown.go", nil); len(bad) > 0 {
		t.Errorf("map literals without //exhaustive:enforce: %v", bad)
	}
}
