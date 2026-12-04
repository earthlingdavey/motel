package cli

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/smallhoursorg/motel/client/internal/client"
	"github.com/smallhoursorg/motel/client/internal/render"
	"github.com/smallhoursorg/motel/client/internal/termtext"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
	"github.com/smallhoursorg/motel/liveswap/wire"
)

// metrics is `motel metrics <app> [--range]`, the motelctl spec's
// command (row 18, `motelctl metrics <app> --range <r>`): the read the
// metrics screen draws, its JSON for a script, and its numbers in
// words for a person.
func (r *runner) metrics() *cobra.Command {
	var t target
	var rng string
	c := &cobra.Command{
		Use:   "metrics <app>",
		Short: "An app's numbers over time: memory, cpu, requests, 5xx share, p95 (experimental)",
		Long: "metrics reads GET /_motel/apps/<app>/series, for a viewer of the app or of the\n" +
			"box: the app's numbers over a window, as the box's metrics store holds them,\n" +
			"a point a step (1h: a minute; 24h: 5 minutes; 7d: 30; 14d: an hour), the newest\n" +
			"of the last whole step. It prints each one's lowest, highest and newest value\n" +
			"and when (a rate under 0.001/s an hour's, 1.0/h), and how many steps have a\n" +
			"point; for the 5xx share and the p95, beside a requests panel, how many steps\n" +
			"had requests, and how many of those have a point when that differs. motel\n" +
			"alone draws them (g on an app's screen), and --json prints the points. The\n" +
			"request numbers are there only for an app behind observe. <app> is a name,\n" +
			"or the app's URL\n" +
			"(https://deploy.example.com/blog), which names the box too. The box asks its\n" +
			"store at most every 30 s for an app and window, so an answer can be that old.\n" +
			"It exits 0 when it read them, and when the box keeps no numbers (it has no\n" +
			"metrics line); 3 when the box could not ask its store, or said a word for it\n" +
			"this client does not know: --json then prints the client's own sentence. It is\n" +
			"asked with your own key only: with MOTEL_TOKEN set, name the key with --key.\n" +
			"motel box metrics reads the box's own numbers.\n\n" + experimental,
		Args: usageArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			app, err := client.ParseApp(args[0])
			if err != nil {
				return err
			}
			return r.series(cmd, &t, rng, app)
		},
	}
	t.flags(c)
	rangeFlag(c, &rng)
	return c
}

// boxMetrics is `motel box metrics [--range]`: the box's own numbers,
// GET /_motel/series, read and printed as an app's are, the read the
// box's metrics screen draws.
func (r *runner) boxMetrics() *cobra.Command {
	var t target
	var rng string
	c := &cobra.Command{
		Use:   "metrics",
		Short: "The box's numbers over time: every app's memory and cpu, moteld's, requests, disk free (experimental)",
		Long: "box metrics reads GET /_motel/series, for a viewer of the box: the box's own\n" +
			"numbers over a window, as the box's metrics store holds them, a point a step\n" +
			"(1h: a minute; 24h: 5 minutes; 7d: 30; 14d: an hour), the newest of the last\n" +
			"whole step: every app's memory and cpu added up, moteld's own, the requests and\n" +
			"5xx share of every app behind observe together, and the least free space of\n" +
			"the filesystems motel measures. Not the machine's own memory or cpu, which\n" +
			"motel does not measure. It prints each one's lowest, highest and newest value\n" +
			"and when, and how many steps have a point; the apps', moteld's or the disks'\n" +
			"with none, that it has none, unless the box sent one this client does not\n" +
			"know. motel alone draws them (g on the box screen), and --json\n" +
			"prints the points. The box asks its store at most every 30 s for a window, so\n" +
			"an answer can be that old. It exits 0 when it read them, and when the box\n" +
			"keeps no numbers (it has no metrics line); 3 when the box could not ask its\n" +
			"store, or said a word for it this client does not know: --json then prints\n" +
			"the client's own sentence. It is asked with your own key only: with\n" +
			"MOTEL_TOKEN set, name the key with --key.\n\n" + experimental,
		Args: usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return r.series(cmd, &t, rng, client.App{})
		},
	}
	t.flags(c)
	rangeFlag(c, &rng)
	return c
}

func rangeFlag(c *cobra.Command, rng *string) {
	c.Flags().StringVar(rng, "range", "", "the window: "+strings.Join(wire.SeriesRanges, ", ")+" (the box's default is "+wire.SeriesRanges[0]+")")
}

// series reads and prints app's series, or with app's Name "" the
// box's.
func (r *runner) series(cmd *cobra.Command, t *target, rng string, app client.App) error {
	// The window is refused before the box is looked for, as every
	// argument is.
	if cmd.Flags().Changed("range") && !slices.Contains(wire.SeriesRanges, rng) {
		return &client.Failure{Exit: client.ExitUsage, Message: fmt.Sprintf("--range %q is not one of %s", termtext.From(rng), strings.Join(wire.SeriesRanges, ", "))}
	}
	keyOnly := "metrics"
	if app.Name == "" {
		keyOnly = "box metrics"
	}
	c, err := r.client(cmd.Context(), t, app.Box, "", keyOnly)
	if err != nil {
		return err
	}
	var s wire.Series
	var ans *client.Answer
	of := app.Name + "'s"
	if app.Name == "" {
		of = "the box's"
		s, ans, err = c.BoxSeries(cmd.Context(), rng)
	} else {
		s, ans, err = c.Series(cmd.Context(), app, rng)
	}
	if err != nil {
		return fail(err)
	}
	switch s.Store {
	case wire.StoreOn, wire.StoreOff:
	case wire.StoreUnanswered:
		return &client.Failure{Exit: client.ExitUnknown, Message: fmt.Sprintf(
			"%s could not tell %s numbers: its metrics store did not answer it", c.Box.Host, of)}
	default:
		return &client.Failure{Exit: client.ExitUnknown, Message: fmt.Sprintf(
			"%s answered about %s numbers in a word for its store this client does not know (%s): it cannot tell what the store holds", c.Box.Host, of, s.Store)}
	}
	if r.json {
		return r.emit(ans.Body)
	}
	return render.WriteSeries(r.env.Stdout, seriesView(s, app.Name, c.Box.Host))
}

// seriesView is what the command says of s, app's or, with app "", the
// box's: the store's word and the window were held to their grammars
// (client's holdSeries), a panel's name and unit to a word's; every
// value is the client's own writing of a number.
func seriesView(s wire.Series, app, host string) render.Series {
	v := render.Series{Host: tx(host), App: tx(app), Window: tx(s.Window), Store: tx(s.Store), Step: time.Duration(s.StepSeconds) * time.Second}
	labelOf, memory, cpu := model.SeriesLabel, wire.PanelMemory, wire.PanelCPU
	if app == "" {
		labelOf, memory, cpu = model.BoxSeriesLabel, wire.PanelAppsMemory, wire.PanelAppsCPU
	}
	// The request panels' absence is said as observe's only beside the
	// app's memory or cpu (every app's, for the box), every panel known:
	// with no point of the app at all, or a panel this client does not
	// know, no cause is.
	ran := false
	for _, p := range s.Panels {
		if (p.Name == memory || p.Name == cpu) && len(p.Points) > 0 {
			ran = true
		}
	}
	v.NoRequests = s.Store == wire.StoreOn && ran
	if s.End != nil {
		v.End = *s.End
	}
	steps := 0
	if v.Step > 0 && s.End != nil {
		steps = int(model.SeriesSpan(s.Window)/v.Step) + 1
	}
	at := func(pt [2]float64) time.Time { return time.Unix(int64(pt[0]), 0) }
	// Beside a requests panel with a point, the 5xx share's and the p95's
	// count is of the steps that had requests (a rate above 0), as the
	// screen's.
	requests, requested := false, 0
	for _, p := range s.Panels {
		if p.Name == wire.PanelRequests && p.Unit == wire.UnitPerSecond {
			requests = len(p.Points) > 0
			for _, pt := range p.Points {
				if pt[1] != 0 {
					requested++
				}
			}
		}
	}
	allKnown := true
	for _, p := range s.Panels {
		label, known := labelOf(p.Name, p.Unit)
		// A panel this client does not know may be the requests' under a
		// newer box's name: no cause is said for one absent then.
		if p.Name == wire.PanelRequests && known || !known {
			v.NoRequests = false
		}
		allKnown = allKnown && known
		pn := render.SeriesPanel{Label: label, Name: tx(p.Name), Unit: tx(p.Unit), Known: known, Points: len(p.Points), Steps: steps,
			HadRequests: known && requests && (p.Name == wire.Panel5xx || p.Name == wire.PanelP95), Requested: requested}
		if known && len(p.Points) > 0 {
			lo, hi := p.Points[0], p.Points[0]
			for _, pt := range p.Points {
				if pt[1] < lo[1] {
					lo = pt
				}
				if pt[1] > hi[1] {
					hi = pt
				}
			}
			newest := p.Points[len(p.Points)-1]
			// The two written alike until they differ, as the screen's.
			maxV, minV := model.SeriesExtremes(p.Name, hi[1], lo[1], false)
			pn.Min = render.SeriesPoint{V: minV, T: at(lo)}
			pn.Max = render.SeriesPoint{V: maxV, T: at(hi)}
			pn.Newest = render.SeriesPoint{V: model.SeriesNewest(p.Name, newest[1], hi[1], lo[1]), T: at(newest)}
		}
		v.Panels = append(v.Panels, pn)
	}
	// The box leaves a panel with no point out. With no apps panel no app
	// ran, or the store kept none; moteld's own numbers and the disks'
	// are the box's whatever its apps do, so one absent is a gap in what
	// the store kept. Beside a panel this client does not know, which may
	// be one of them under a newer box's name, none is said absent.
	if app == "" && s.Store == wire.StoreOn && len(s.Panels) > 0 && allKnown {
		v.NoApps = !slices.ContainsFunc(s.Panels, func(sp wire.Panel) bool {
			return sp.Name == wire.PanelAppsMemory || sp.Name == wire.PanelAppsCPU
		})
		for _, p := range []struct{ name, unit string }{
			{wire.PanelMoteldMemory, wire.UnitBytes}, {wire.PanelMoteldCPU, wire.UnitCores}, {wire.PanelDiskFree, wire.UnitBytes},
		} {
			if !slices.ContainsFunc(s.Panels, func(sp wire.Panel) bool { return sp.Name == p.name }) {
				label, _ := model.BoxSeriesLabel(p.name, p.unit)
				v.Panels = append(v.Panels, render.SeriesPanel{Label: label, Name: tx(p.name), Unit: tx(p.unit), Known: true})
			}
		}
	}
	return v
}
