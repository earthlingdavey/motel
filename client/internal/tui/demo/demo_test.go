package demo

import (
	"context"
	"testing"
	"time"

	"github.com/smallhoursorg/motel/client/internal/tui/model"
	"github.com/smallhoursorg/motel/liveswap/wire"
)

// TestSeriesWholeThenStopped: the series Series and BoxSeries make have
// a point at every step of the 1h and 24h windows, the site's screen
// among them, and miss some in 7d and 14d, where the stop is.
func TestSeriesWholeThenStopped(t *testing.T) {
	now := time.Date(2026, 11, 20, 12, 7, 30, 0, time.UTC)
	f := &Fake{Now: func() time.Time { return now }}
	ctx := context.Background()
	for _, rng := range []string{"1h", "24h", "7d", "14d"} {
		app, err := f.Series(ctx, "blog", rng)
		if err != nil {
			t.Fatal(err)
		}
		box, err := f.BoxSeries(ctx, rng)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range []struct {
			s    wire.Series
			name string
		}{{app.V, wire.PanelMemory}, {app.V, wire.PanelRequests}, {box.V, wire.PanelAppsMemory}, {box.V, wire.PanelRequests}} {
			steps := 0
			for _, p := range c.s.Panels {
				if p.Name == c.name {
					steps = len(p.Points)
				}
			}
			all := int(model.SeriesSpan(rng)/(time.Duration(c.s.StepSeconds)*time.Second)) + 1
			if whole := rng == "1h" || rng == "24h"; whole != (steps == all) || steps == 0 {
				t.Errorf("%s %s: %d points of %d steps", rng, c.name, steps, all)
			}
		}
	}
}
