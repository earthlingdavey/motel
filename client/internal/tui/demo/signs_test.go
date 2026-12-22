package demo

import (
	"slices"
	"testing"
	"time"
)

// TestSigns: prod's sample token is signed 2 s after the hook is given
// its note, for 10 s, and shop's 15 s after; another box's hook, and a
// hook given nil, sign nothing.
func TestSigns(t *testing.T) {
	for _, c := range []struct {
		host  string
		waits []time.Duration
	}{
		{ProdHost, []time.Duration{2 * time.Second, 10 * time.Second}},
		{ShopHost, []time.Duration{15 * time.Second, 10 * time.Second}},
		{DevHost, nil},
	} {
		var waits []time.Duration
		after := func(d time.Duration) <-chan time.Time {
			waits = append(waits, d)
			c := make(chan time.Time, 1)
			c <- time.Time{}
			return c
		}
		notes := make(chan bool, 2)
		Signs(c.host, after)(nil)
		if len(waits) != 0 {
			t.Errorf("%s: a hook given nil waits %v", c.host, waits)
		}
		Signs(c.host, after)(func(on bool) { notes <- on })
		var got []bool
		if c.waits != nil {
			got = []bool{<-notes, <-notes}
		}
		if want := map[bool][]bool{true: {true, false}}[c.waits != nil]; !slices.Equal(got, want) || !slices.Equal(waits, c.waits) || len(notes) != 0 {
			t.Errorf("%s: told %v after %v, want %v after %v", c.host, got, waits, want, c.waits)
		}
	}
}
