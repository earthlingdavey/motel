package demo

import (
	"context"
	"encoding/json"
	"io/fs"
	"reflect"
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

// TestSampleSummaries: each sample box that sends summaries says in them
// what its statuses say, each value and the count of the apps that need
// a look; legacy, of a release before summaries, sends none.
func TestSampleSummaries(t *testing.T) {
	now := time.Date(2026, 11, 20, 12, 7, 30, 0, time.UTC)
	want := map[string]model.BoxLook{
		DevHost:    {Look: model.LookKnown, Apps: 3, Worst: model.MarkNone},
		ProdHost:   {Look: model.LookKnown, Apps: 12, Need: 5, Worst: model.MarkBroken},
		ShopHost:   {Look: model.LookKnown, Apps: 1, Need: 1, Worst: model.MarkLook},
		LegacyHost: {Look: model.LookNoSummary, Apps: 2, Worst: model.MarkNone},
	}
	for _, b := range Boxes(func() time.Time { return now }, 10) {
		s := &model.Session{Host: b.Host, Key: Key, Now: b.Fake.Now, Engine: model.NewEngine(now)}
		w, listed := want[b.Host]
		if !listed {
			continue
		}
		read := func(j model.Job) {
			apply, err := s.Fetch(context.Background(), b.Fake, j)
			if err != nil {
				t.Fatal(err)
			}
			apply()
		}
		read(model.Job{Kind: model.KApps})
		for _, e := range s.List.V.Apps {
			read(model.Job{Kind: model.KStatus, App: e.Name})
			g, err := b.Fake.Status(context.Background(), e.Name)
			if err != nil {
				t.Fatal(err)
			}
			if e.Summary == nil {
				continue
			}
			of := wire.AppSummary{Phase: g.V.Phase, Running: g.V.Running, CurrentVersion: g.V.CurrentVersion}
			if w := g.V.Watchdog; w != nil {
				of.Watchdog = w.State
			}
			if d := g.V.Deploying; d != nil {
				of.Deploying = d.Version
			}
			if len(g.V.Deploys) > 0 {
				of.NewestDeploy = &g.V.Deploys[0]
			}
			if !reflect.DeepEqual(*e.Summary, of) {
				says, err := json.Marshal([]wire.AppSummary{*e.Summary, of})
				if err != nil {
					t.Fatal(err)
				}
				t.Errorf("%s: %s's summary, then its status's: %s", b.Host, e.Name, says)
			}
		}
		got := s.LookAt(now)
		if got != w {
			t.Errorf("%s: %+v, want %+v", b.Host, got, w)
		}
		if need := s.AppsView(now, "", 0, 0, nil).Counts.Need; got.Look == model.LookKnown && got.Need != need {
			t.Errorf("%s: %d in the list, %d on the apps tab", b.Host, got.Need, need)
		}
	}
}
