package notify

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/smallhoursorg/motel/liveswap/wire"
)

// seriesStore is a rangeQuerier for the series view: each query's
// answer by the query's head, every call recorded.
type seriesStore struct {
	mu    sync.Mutex
	asked []seriesAsk
	ans   func(q string, start, end time.Time, step time.Duration) []series
	err   error
	block chan struct{}
}

type seriesAsk struct {
	q          string
	start, end time.Time
	step       time.Duration
	deadline   time.Duration // the budget left when asked
	cancelled  bool
}

func (f *seriesStore) queryRange(ctx context.Context, q string, start, end time.Time, step time.Duration) ([]series, error) {
	dl, _ := ctx.Deadline()
	f.mu.Lock()
	f.asked = append(f.asked, seriesAsk{q, start, end, step, time.Until(dl), ctx.Err() != nil})
	block, err, ans := f.block, f.err, f.ans
	f.mu.Unlock()
	if block != nil {
		select {
		case <-block:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if err != nil {
		return nil, err
	}
	if ans == nil {
		return nil, nil
	}
	return ans(q, start, end, step), nil
}

func (f *seriesStore) query(context.Context, string) ([]series, error) {
	return nil, errors.New("the series view asks no instant query")
}

func (f *seriesStore) calls() []seriesAsk {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]seriesAsk(nil), f.asked...)
}

// newSeriesView is a view on a clock the test moves.
func newSeriesView(now *time.Time) *seriesView {
	return &seriesView{now: func() time.Time { return *now }, cache: map[seriesKey]*seriesEntry{}}
}

// TestSeriesViewAsks: for each window, the four queries of the app the
// route named and nothing else, over the window's span ending at the
// last multiple of its step, at its step; and the body's step and end
// say so.
func TestSeriesViewAsks(t *testing.T) {
	now := time.Date(2026, 11, 20, 9, 47, 31, 0, time.UTC)
	for window, want := range map[string]struct {
		span, step time.Duration
		end        time.Time
	}{
		"1h":  {time.Hour, time.Minute, time.Date(2026, 11, 20, 9, 47, 0, 0, time.UTC)},
		"24h": {24 * time.Hour, 5 * time.Minute, time.Date(2026, 11, 20, 9, 45, 0, 0, time.UTC)},
		"7d":  {7 * 24 * time.Hour, 30 * time.Minute, time.Date(2026, 11, 20, 9, 30, 0, 0, time.UTC)},
		"14d": {14 * 24 * time.Hour, time.Hour, time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)},
	} {
		store := &seriesStore{}
		v := newSeriesView(&now)
		got := v.get(context.Background(), store, "sock", "blog", window, zap.NewNop())
		if got.Store != wire.StoreOn || got.Window != window || got.StepSeconds != int(want.step/time.Second) || got.End == nil || !got.End.Equal(want.end) || got.Panels == nil || len(got.Panels) != 0 {
			t.Errorf("%s: %+v", window, got)
		}
		calls := store.calls()
		if len(calls) != 4 {
			t.Fatalf("%s: %d queries, want 4", window, len(calls))
		}
		var qs []string
		for _, c := range calls {
			if !c.end.Equal(want.end) || !c.start.Equal(want.end.Add(-want.span)) || c.step != want.step {
				t.Errorf("%s: %s over %v..%v at %v", window, c.q, c.start, c.end, c.step)
			}
			if c.deadline <= 0 || c.deadline > seriesBudget {
				t.Errorf("%s: asked with %v of budget left", window, c.deadline)
			}
			qs = append(qs, c.q)
		}
		mem, cpu, classes, p95 := seriesQueries(`app="blog"`, seriesWindows[window])
		for _, q := range []string{mem, cpu, classes, p95} {
			if !strings.Contains(strings.Join(qs, "\n"), q) {
				t.Errorf("%s: not asked %s", window, q)
			}
			// Every selector names the app, and only blog.
			if strings.Count(q, `app="blog"`) != strings.Count(q, "app=") {
				t.Errorf("%s: a selector of %s is not the app's", window, q)
			}
		}
		if !strings.HasPrefix(mem, "max(max_over_time(motel_app_memory_bytes{app=\"blog\"}["+promDuration(want.step)+"]))") {
			t.Errorf("%s: memory is %s", window, mem)
		}
	}
	// A step that ended inside the store's latency offset is left for
	// the next answer: at 10:00:02 the hour ends at 09:59, 14 days at
	// 09:00.
	late := time.Date(2026, 11, 20, 10, 0, 2, 0, time.UTC)
	for window, want := range map[string]time.Time{"1h": late.Add(-62 * time.Second), "14d": late.Add(-time.Hour - 2*time.Second)} {
		if got := newSeriesView(&late).get(context.Background(), &seriesStore{}, "sock", "blog", window, zap.NewNop()); got.End == nil || !got.End.Equal(want) {
			t.Errorf("%s at 10:00:02: end %v, want %v", window, got.End, want)
		}
	}
	// A window liveswap does not take: the store is not asked.
	store := &seriesStore{}
	if got := newSeriesView(&now).get(context.Background(), store, "sock", "blog", "2h", zap.NewNop()); got.Store != wire.StoreUnanswered || len(store.calls()) != 0 {
		t.Errorf("2h: %+v, %d calls", got, len(store.calls()))
	}
}

// TestSeriesViewPanels: the answers as panels, in their fixed order,
// each value rounded so no number is a long run of digits: a step with
// no point is no pair, a point that is no number (a quantile of no
// response) or below zero is none, a time outside the window is none;
// a class with no point at a time another has one counted nothing then;
// the 5xx share leaves aborted out and has no point where nothing was
// sent; an app with no request series has no request panel.
func TestSeriesViewPanels(t *testing.T) {
	now := time.Date(2026, 11, 20, 10, 0, 5, 0, time.UTC)
	end := now.Truncate(time.Minute)
	at := func(min int) time.Time { return end.Add(time.Duration(min) * time.Minute) }
	ts := func(min int) float64 { return float64(at(min).Unix()) }
	answers := func(q string, _, _ time.Time, _ time.Duration) []series {
		switch {
		case strings.HasPrefix(q, "max(max_over_time(motel_app_memory_bytes"):
			return []series{{points: []point{{at(-3), 190840832.4}, {at(-1), 191889408}, {at(0), 12345678901.6}}}}
		case strings.HasPrefix(q, "sum(increase(motel_app_cpu_seconds_total"):
			return []series{{points: []point{{at(-3), 0.00012345678}, {at(-2), math.NaN()}, {at(0), 0.5}, {at(1), 9}}}}
		case strings.HasPrefix(q, "sum by (class)"):
			return []series{
				{labels: map[string]string{"class": "2xx"}, points: []point{{at(-3), 120}, {at(-2), 60}, {at(-1), 0}}},
				{labels: map[string]string{"class": "5xx"}, points: []point{{at(-2), 30}}},
				{labels: map[string]string{"class": "aborted"}, points: []point{{at(-2), 10}, {at(-1), 6}}},
			}
		case strings.HasPrefix(q, "histogram_quantile"):
			return []series{{points: []point{{at(-3), 0.0801234}, {at(-2), math.NaN()}, {at(-1), math.Inf(1)}, {at(0), -1}}}}
		}
		return nil
	}
	v := newSeriesView(&now)
	got := v.get(context.Background(), &seriesStore{ans: answers}, "sock", "blog", "1h", zap.NewNop())
	want := []wire.Panel{
		{Name: "memory_bytes", Unit: "bytes", Points: [][2]float64{{ts(-3), 190840832}, {ts(-1), 191889408}, {ts(0), 12345678902}}},
		{Name: "cpu_cores", Unit: "cores", Points: [][2]float64{{ts(-3), 0.000123}, {ts(0), 0.5}}},
		{Name: "requests_per_second", Unit: "per_second", Points: [][2]float64{{ts(-3), 2}, {ts(-2), 1.666667}, {ts(-1), 0.1}}},
		{Name: "5xx_share", Unit: "share", Points: [][2]float64{{ts(-3), 0}, {ts(-2), 0.3333}}},
		{Name: "p95_ms", Unit: "ms", Points: [][2]float64{{ts(-3), 80.1}}},
	}
	if !reflect.DeepEqual(got.Panels, want) {
		t.Errorf("panels:\n got %v\nwant %v", got.Panels, want)
	}
	// An app no observe names: memory and CPU alone.
	got = v.get(context.Background(), &seriesStore{ans: func(q string, s, e time.Time, st time.Duration) []series {
		if strings.HasPrefix(q, "sum by (class)") || strings.HasPrefix(q, "histogram_quantile") {
			return nil
		}
		return answers(q, s, e, st)
	}}, "sock", "shop", "1h", zap.NewNop())
	if len(got.Panels) != 2 || got.Panels[0].Name != wire.PanelMemory || got.Panels[1].Name != wire.PanelCPU {
		t.Errorf("an app with no observe: %+v", got.Panels)
	}
}

// TestSeriesViewShares: one set of queries per app and window per
// seriesEvery, whatever the number of callers, those at once waiting
// for the one in flight; another app or window is its own; a failure
// is kept as long, journalled once, and told as "unanswered", never
// with the store's words; a caller that goes away does not end the
// queries, which fill the entry for the next; and an entry past
// seriesEvery is dropped when the next is made.
func TestSeriesViewShares(t *testing.T) {
	now := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	v := newSeriesView(&now)
	store := &seriesStore{block: make(chan struct{})}
	var wg sync.WaitGroup
	got := make([]wire.Series, 8)
	for i := range got {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got[i] = v.get(context.Background(), store, "sock", "blog", "24h", zap.NewNop())
		}()
	}
	// The first is in flight (its four queries asked) before the store
	// answers; the rest wait on it.
	for len(store.calls()) < 4 {
		time.Sleep(time.Millisecond)
	}
	close(store.block)
	wg.Wait()
	if n := len(store.calls()); n != 4 {
		t.Errorf("eight callers at once: %d queries, want 4", n)
	}
	for _, g := range got {
		if g.Store != wire.StoreOn {
			t.Errorf("a caller got %+v", g)
		}
	}
	store.block = nil
	v.get(context.Background(), store, "sock", "blog", "24h", zap.NewNop())
	v.get(context.Background(), store, "sock", "blog", "7d", zap.NewNop())
	v.get(context.Background(), store, "sock", "shop", "24h", zap.NewNop())
	if n := len(store.calls()); n != 12 {
		t.Errorf("the same app and window, and two others: %d queries, want 12", n)
	}
	now = now.Add(seriesEvery)
	v.get(context.Background(), store, "sock", "blog", "24h", zap.NewNop())
	if n := len(store.calls()); n != 16 {
		t.Errorf("after seriesEvery: %d queries, want 16", n)
	}
	v.mu.Lock()
	held := len(v.cache)
	v.mu.Unlock()
	if held != 1 {
		t.Errorf("the cache holds %d entries after the others' time, want 1", held)
	}

	// Two configs' clients of one socket share the answers: a reload
	// asks the store no sooner; another socket is another store.
	other := &seriesStore{}
	v.get(context.Background(), other, "sock", "blog", "24h", zap.NewNop())
	v.get(context.Background(), other, "another.sock", "blog", "24h", zap.NewNop())
	if n := len(other.calls()); n != 4 {
		t.Errorf("another client of the same socket asked %d queries, another socket's 4: want 4 in all", n)
	}

	// A failure: unanswered, kept, journalled once, the store's words in
	// the journal alone.
	core, logs := observer.New(zap.WarnLevel)
	logger := zap.New(core)
	bad := &seriesStore{err: errors.New("the metrics store answered 503 to /api/v1/query_range: secret-ish words")}
	for range 3 {
		g := v.get(context.Background(), bad, "sock", "blog", "1h", logger)
		if g.Store != wire.StoreUnanswered || g.Window != "1h" || len(g.Panels) != 0 || g.Panels == nil || g.End != nil || g.StepSeconds != 0 {
			t.Errorf("a failure: %+v", g)
		}
	}
	if n := len(bad.calls()); n != 4 {
		t.Errorf("a failure was asked again within seriesEvery: %d queries", n)
	}
	if logs.Len() != 1 || !strings.Contains(logs.All()[0].ContextMap()["error"].(string), "secret-ish") {
		t.Errorf("journal: %v", logs.All())
	}

	// A caller that goes away is told unanswered; the queries go on
	// past it, with their own budget, and fill the entry.
	slow := &seriesStore{block: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan wire.Series)
	go func() { done <- v.get(ctx, slow, "sock", "blog", "14d", zap.NewNop()) }()
	for len(slow.calls()) < 4 {
		time.Sleep(time.Millisecond)
	}
	// A second caller waits on the first's queries; it goes away too.
	ctx2, cancel2 := context.WithCancel(context.Background())
	done2 := make(chan wire.Series)
	go func() { done2 <- v.get(ctx2, slow, "sock", "blog", "14d", zap.NewNop()) }()
	cancel2()
	if g := <-done2; g.Store != wire.StoreUnanswered {
		t.Errorf("a waiter gone: %+v", g)
	}
	cancel()
	close(slow.block)
	if g := <-done; g.Store != wire.StoreOn {
		t.Errorf("the caller gone first still got its own fetch's answer? %+v", g)
	}
	for _, c := range slow.calls() {
		if c.cancelled {
			t.Errorf("a query was asked with the caller's context: %+v", c)
		}
	}
	if g := v.get(context.Background(), slow, "sock", "blog", "14d", zap.NewNop()); g.Store != wire.StoreOn || len(slow.calls()) != 4 {
		t.Errorf("the next caller: %+v, %d queries", g, len(slow.calls()))
	}
}

// TestBoxSeriesViewAsks: the box's six queries and nothing else, over
// each window's span at its step as an app's are, none naming an app;
// moteld's own read under the push's job alone, so no scraped job's
// process series joins it. An app's read and the box's are separate
// answers, each shared for seriesEvery; a failure of the box's is
// journalled as the box's. The source's app read of "" is no read.
func TestBoxSeriesViewAsks(t *testing.T) {
	now := time.Date(2026, 11, 20, 9, 47, 31, 0, time.UTC)
	for window, w := range seriesWindows {
		store := &seriesStore{}
		got := newSeriesView(&now).get(context.Background(), store, "sock", "", window, zap.NewNop())
		if got.Store != wire.StoreOn || got.Window != window || got.StepSeconds != int(w.step/time.Second) || got.End == nil || len(got.Panels) != 0 {
			t.Errorf("%s: %+v", window, got)
		}
		appsMem, appsCPU, moteldMem, moteldCPU, classes, disk := boxSeriesQueries(w)
		want := []string{appsMem, appsCPU, moteldMem, moteldCPU, classes, disk}
		var asked []string
		for _, c := range store.calls() {
			if !c.end.Equal(*got.End) || !c.start.Equal(got.End.Add(-w.span)) || c.step != w.step {
				t.Errorf("%s: %s over %v..%v at %v", window, c.q, c.start, c.end, c.step)
			}
			asked = append(asked, c.q)
		}
		slices.Sort(asked)
		slices.Sort(want)
		if !slices.Equal(asked, want) {
			t.Errorf("%s: asked\n%q\nwant\n%q", window, asked, want)
		}
		for _, q := range want {
			if strings.Contains(q, "app=") {
				t.Errorf("%s: %s names an app", window, q)
			}
		}
		for _, q := range []string{moteldMem, moteldCPU} {
			if strings.Count(q, "process_") != strings.Count(q, `{job="moteld"}`) {
				t.Errorf("%s: %s reads a process series of another job", window, q)
			}
		}
	}

	v := newSeriesView(&now)
	store := &seriesStore{}
	v.get(context.Background(), store, "sock", "", "24h", zap.NewNop())
	v.get(context.Background(), store, "sock", "", "24h", zap.NewNop())
	if n := len(store.calls()); n != 6 {
		t.Errorf("the box's read twice: %d queries, want 6", n)
	}
	v.get(context.Background(), store, "sock", "blog", "24h", zap.NewNop())
	if n := len(store.calls()); n != 10 {
		t.Errorf("the box's read, then an app's: %d queries, want 10", n)
	}

	core, logs := observer.New(zap.WarnLevel)
	bad := &seriesStore{err: errors.New("the metrics store answered 503")}
	for range 2 {
		if g := v.get(context.Background(), bad, "sock", "", "1h", zap.New(core)); g.Store != wire.StoreUnanswered || len(g.Panels) != 0 {
			t.Errorf("a failure: %+v", g)
		}
	}
	if logs.Len() != 1 || !strings.Contains(logs.All()[0].Message, "the box's series") || logs.All()[0].ContextMap()["app"] != nil {
		t.Errorf("journal: %v", logs.All())
	}

	src := seriesSource{view: v, store: store, socket: "sock", logger: zap.NewNop()}
	before := len(store.calls())
	if g := src.AppSeries(context.Background(), "", "24h"); g.Store != wire.StoreUnanswered || len(store.calls()) != before {
		t.Errorf("an app read of no name: %+v, %d queries", g, len(store.calls())-before)
	}
	if g := src.BoxSeries(context.Background(), "24h"); g.Store != wire.StoreOn || len(store.calls()) != before {
		t.Errorf("the box's read through the source, from the view's answer: %+v, %d queries", g, len(store.calls())-before)
	}
}

// TestBoxSeriesViewPanels: the box's answers as its panels, in their
// fixed order, rounded as an app's; the request panels from the
// responses of every app together; a panel with no point is absent.
func TestBoxSeriesViewPanels(t *testing.T) {
	now := time.Date(2026, 11, 20, 10, 0, 5, 0, time.UTC)
	end := now.Truncate(time.Minute)
	at := func(min int) time.Time { return end.Add(time.Duration(min) * time.Minute) }
	ts := func(min int) float64 { return float64(at(min).Unix()) }
	answers := func(q string, _, _ time.Time, _ time.Duration) []series {
		switch {
		case strings.HasPrefix(q, "sum(max by (app) (max_over_time(motel_app_memory_bytes"):
			return []series{{points: []point{{at(-2), 300000000.4}, {at(0), 310000000}}}}
		case strings.HasPrefix(q, "sum(increase(motel_app_cpu_seconds_total"):
			return []series{{points: []point{{at(-2), 1.23456789}, {at(0), 0.5}}}}
		case strings.HasPrefix(q, "max(max_over_time(process_resident_memory_bytes"):
			return []series{{points: []point{{at(-1), 81234567.8}}}}
		case strings.HasPrefix(q, "sum(increase(process_cpu_seconds_total"):
			return []series{{points: []point{{at(-1), 0.0123456789}}}}
		case strings.HasPrefix(q, "sum by (class)"):
			return []series{
				{labels: map[string]string{"class": "2xx"}, points: []point{{at(-2), 90}, {at(-1), 60}}},
				{labels: map[string]string{"class": "5xx"}, points: []point{{at(-2), 30}}},
			}
		case strings.HasPrefix(q, "min(min_over_time(motel_disk_avail_bytes"):
			return []series{{points: []point{{at(-2), 12345678901.2}, {at(-1), 12345000000}}}}
		}
		return nil
	}
	got := newSeriesView(&now).get(context.Background(), &seriesStore{ans: answers}, "sock", "", "1h", zap.NewNop())
	want := []wire.Panel{
		{Name: "apps_memory_bytes", Unit: "bytes", Points: [][2]float64{{ts(-2), 300000000}, {ts(0), 310000000}}},
		{Name: "apps_cpu_cores", Unit: "cores", Points: [][2]float64{{ts(-2), 1.234568}, {ts(0), 0.5}}},
		{Name: "moteld_memory_bytes", Unit: "bytes", Points: [][2]float64{{ts(-1), 81234568}}},
		{Name: "moteld_cpu_cores", Unit: "cores", Points: [][2]float64{{ts(-1), 0.012346}}},
		{Name: "requests_per_second", Unit: "per_second", Points: [][2]float64{{ts(-2), 2}, {ts(-1), 1}}},
		{Name: "5xx_share", Unit: "share", Points: [][2]float64{{ts(-2), 0.25}, {ts(-1), 0}}},
		{Name: "disk_free_bytes", Unit: "bytes", Points: [][2]float64{{ts(-2), 12345678901}, {ts(-1), 12345000000}}},
	}
	if !reflect.DeepEqual(got.Panels, want) {
		t.Errorf("panels:\n got %v\nwant %v", got.Panels, want)
	}
	// No app behind observe, and no app running: moteld and the disks.
	got = newSeriesView(&now).get(context.Background(), &seriesStore{ans: func(q string, s, e time.Time, st time.Duration) []series {
		if strings.Contains(q, "motel_app_") {
			return nil
		}
		return answers(q, s, e, st)
	}}, "sock", "", "1h", zap.NewNop())
	var names []string
	for _, p := range got.Panels {
		names = append(names, p.Name)
	}
	if !slices.Equal(names, []string{wire.PanelMoteldMemory, wire.PanelMoteldCPU, wire.PanelDiskFree}) {
		t.Errorf("no app's numbers: %v", names)
	}
}

// The series' queries over the store's own MetricsQL (vmalert-tool,
// as the summary's are tested): a point of a range query is the query
// at its step. A push every 30 s; at 20m the pushes stop for ten
// minutes (moteld down, say) and come back at 30m30s.
//
//   - memory: one push of 500 between two steps is the step's point
//     (the push at the step alone, a plain selector's, is 100); no
//     point inside the gap at the hour's step; the day's hour step
//     over the gap has its point, of the pushes it holds.
//   - requests: 10 responses a push is 20 a step; none inside the gap;
//     the first step after it counts its own push alone (the store
//     keeps no sample from before the gap as the step's base), so the
//     gap is no spike; over an hour the gap's counts are in (1200,
//     from 0 at the hour's start).
//   - p95: the step's responses, interpolated in the buckets.
//   - cpu: as the comment above its cases says.
//   - the box's: every app's memory, each app's step peak added (a's
//     500 and b's 200), an app pushed under job="motel" and then
//     job="moteld" in one step (an upgrade across the push's rename)
//     counted once; every app's CPU together; moteld's own peak and
//     CPU; every app's responses by class, a's 2xx beside b's 5xx; the
//     lowest of two filesystems at its lowest in the step.
func TestSeriesViewOverTheStore(t *testing.T) {
	tool := vmTool(t, "vmalert-tool")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, RulesName), renderRules(nil), 0o600); err != nil {
		t.Fatal(err)
	}
	hour, day := seriesWindows["1h"], seriesWindows["14d"]
	mem1, _, classes1, p951 := seriesQueries(`app="a"`, hour)
	mem14, _, classes14, _ := seriesQueries(`app="a"`, day)
	cpu := func(app string, w seriesWindow) string {
		_, q, _, _ := seriesQueries(`app="`+app+`"`, w)
		return "round(" + q + ", 0.0001)"
	}
	const gap = "_x20"
	// Buckets: 0.1 s, 1 s, +Inf; each push 10 responses, 9 under 0.1 s.
	bucket := func(le string, per int) string {
		return fmt.Sprintf(`      - series: 'motel_app_response_seconds_bucket{app="a",release="v1",le="%s",job="moteld"}'
        values: '0+%dx40 %s %d+%dx99'
`, le, per, gap, 41*per+20*per, per)
	}
	test := `rule_files: [` + RulesName + `]
evaluation_interval: 30s
tests:
  - interval: 30s
    input_series:
      - series: 'process_start_time_seconds{job="moteld"}'
        values: '1x40 ` + gap + ` 1x99'
      - series: 'motel_app_memory_bytes{app="a",job="moteld"}'
        values: '100x20 500 100x19 ` + gap + ` 100x99'
      - series: 'motel_app_requests_total{app="a",release="v1",class="2xx",job="moteld"}'
        values: '0+10x40 ` + gap + ` 610+10x99'
` + bucket("0.1", 9) + bucket("1", 10) + bucket("+Inf", 10) + `      - series: 'motel_app_response_seconds_count{app="a",release="v1",job="moteld"}'
        values: '0+10x40 ` + gap + ` 610+10x99'
      - series: 'motel_app_cpu_seconds_total{app="cut",unit="u1",job="moteld"}'
        values: '0+15x200'
      - series: 'motel_app_cpu_seconds_total{app="cut",unit="u2",job="moteld"}'
        values: '_x201 7.5+7.5x38'
      - series: 'motel_app_cpu_seconds_total{app="stop",unit="s1",job="moteld"}'
        values: '0+15x100'
      - series: 'motel_app_cpu_seconds_total{app="late",unit="l1",job="moteld"}'
        values: '_x60 5000+15x60'
      - series: 'motel_app_memory_bytes{app="b",job="moteld"}'
        values: '200x200'
      - series: 'motel_app_memory_bytes{app="c",job="motel"}'
        values: '300x5'
      - series: 'motel_app_memory_bytes{app="c",job="moteld"}'
        values: '_x6 300x4'
      - series: 'motel_app_requests_total{app="b",release="v1",class="5xx",job="moteld"}'
        values: '0+5x200'
      - series: 'process_resident_memory_bytes{job="moteld"}'
        values: '1000x20 3000 1000x99'
      - series: 'process_resident_memory_bytes{job="vmalert"}'
        values: '99999x200'
      - series: 'process_cpu_seconds_total{job="moteld"}'
        values: '0+3x200'
      - series: 'motel_disk_avail_bytes{path="/a",job="moteld"}'
        values: '900x200'
      - series: 'motel_disk_avail_bytes{path="/b",job="moteld"}'
        values: '800x10 700 800x200'
    metricsql_expr_test:
`
	expect := func(expr, at, samples string) {
		test += fmt.Sprintf("      - expr: '%s'\n        eval_time: %s\n        exp_samples: %s\n", strings.ReplaceAll(expr, "'", "''"), at, samples)
	}
	expect(mem1, "11m", `[{labels: '{}', value: 500}]`)
	expect(`max(motel_app_memory_bytes{app="a"})`, "11m", `[{labels: '{}', value: 100}]`)
	expect(mem1, "25m", `[]`)
	expect(mem14, "60m", `[{labels: '{}', value: 500}]`)
	expect(classes1, "10m", `[{labels: '{class="2xx"}', value: 20}]`)
	expect(classes1, "25m", `[]`)
	expect(classes1, "31m", `[{labels: '{class="2xx"}', value: 10}]`)
	expect(classes1, "32m", `[{labels: '{class="2xx"}', value: 20}]`)
	expect(classes14, "60m", `[{labels: '{class="2xx"}', value: 1200}]`)
	expect("round("+p951+", 0.001)", "10m", `[{labels: '{}', value: 0.55}]`)
	expect("round("+p951+", 0.001)", "25m", `[]`)
	// CPU: an app at 0.5 cores that stops at 50m has its hour's point at
	// 60m, 50 minutes of it (the summary's running unit gives none
	// there); none two minutes after it stopped. A cutover at 100m (u1
	// at 0.5 cores, u2 at 0.25 from 100m30s) is the two units' CPU
	// together, not each one's rate added. A unit first pushed at 5000 s
	// (the line loaded after it ran for hours) is no spike.
	expect(cpu("stop", day), "60m", `[{labels: '{}', value: 0.4167}]`)
	expect("round("+cpuQuery(`app="stop"`, "1h")+", 0.0001)", "60m", `[]`)
	expect(cpu("stop", hour), "52m", `[]`)
	expect(cpu("cut", day), "120m", `[{labels: '{}', value: 0.4146}]`)
	expect(cpu("late", hour), "31m", `[{labels: '{}', value: 0.5}]`)
	appsMem, appsCPU, moteldMem, moteldCPU, classes, disk := boxSeriesQueries(hour)
	expect(appsMem, "11m", `[{labels: '{}', value: 700}]`)
	expect(appsMem, "3m", `[{labels: '{}', value: 600}]`)
	expect("round("+appsCPU+", 0.0001)", "10m", `[{labels: '{}', value: 1}]`)
	expect(moteldMem, "11m", `[{labels: '{}', value: 3000}]`)
	expect(moteldMem, "12m", `[{labels: '{}', value: 1000}]`)
	expect("round("+moteldCPU+", 0.0001)", "10m", `[{labels: '{}', value: 0.1}]`)
	expect(classes, "10m", `[{labels: '{class="2xx"}', value: 20}, {labels: '{class="5xx"}', value: 10}]`)
	expect(disk, "6m", `[{labels: '{}', value: 700}]`)
	expect(disk, "10m", `[{labels: '{}', value: 800}]`)
	runUnittest(t, tool, dir, test)
}
