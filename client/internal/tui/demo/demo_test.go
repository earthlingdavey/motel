package demo

import (
	"context"
	"io/fs"
	"strings"
	"testing"
	"time"

	"github.com/smallhoursorg/motel/client/internal/tui/model"
	"github.com/smallhoursorg/motel/liveswap/wire"
)

// TestSeriesWholeThenStopped: every panel of every fixture app's series,
// and of the box's, has a point at every step of the 1h and 24h windows,
// the site's screen among them; in 7d and 14d the apps' panels miss as
// many steps as the stop, from 72 to 80 hours back, holds (where they
// miss them, the 7d and 14d goldens show), and moteld's and the disk's,
// which the stop is not of, miss none.
func TestSeriesWholeThenStopped(t *testing.T) {
	now := time.Date(2026, 11, 20, 12, 7, 30, 0, time.UTC)
	f := &Fake{Now: func() time.Time { return now }}
	ctx := context.Background()
	stopped := map[string]int{"7d": 15, "14d": 7}
	entries, err := fs.ReadDir(fixtures, "fixtures/status")
	if err != nil {
		t.Fatal(err)
	}
	for _, rng := range []string{"1h", "24h", "7d", "14d"} {
		check := func(of string, s wire.Series) {
			t.Helper()
			all := int(model.SeriesSpan(rng)/(time.Duration(s.StepSeconds)*time.Second)) + 1
			if len(s.Panels) == 0 {
				t.Errorf("%s %s: no panel", of, rng)
			}
			for _, p := range s.Panels {
				want := all - stopped[rng]
				if p.Name == wire.PanelMoteldMemory || p.Name == wire.PanelMoteldCPU || p.Name == wire.PanelDiskFree {
					want = all
				}
				if len(p.Points) != want {
					t.Errorf("%s %s %s: %d points of %d steps, want %d", of, rng, p.Name, len(p.Points), all, want)
				}
			}
		}
		for _, e := range entries {
			app := strings.TrimSuffix(e.Name(), ".json")
			g, err := f.Series(ctx, app, rng)
			if err != nil {
				t.Fatal(err)
			}
			check(app, g.V)
		}
		g, err := f.BoxSeries(ctx, rng)
		if err != nil {
			t.Fatal(err)
		}
		check("the box", g.V)
	}
}
