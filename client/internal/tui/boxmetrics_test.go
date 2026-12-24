package tui

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/smallhoursorg/motel/client/internal/tui/demo"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// boxSeriesReads is the windows of the box's series read so far, in
// order.
func (h *harness) boxSeriesReads() []string {
	var out []string
	h.on(func() {
		for _, c := range h.fake.Calls {
			if c.Job.Kind == model.KBoxSeries {
				out = append(out, c.Job.Range)
			}
		}
	})
	return out
}

// readsOf counts the reads of kind k made so far.
func (h *harness) readsOf(k model.Kind) int {
	n := 0
	h.on(func() {
		for _, c := range h.fake.Calls {
			if c.Job.Kind == k {
				n++
			}
		}
	})
	return n
}

// TestBoxMetricsScreen: g on the box screen opens the box's metrics over
// the hour; t steps through the windows, each read when shown, and back
// to the hour; the crumb names the box and the window; no app's series
// is read, and the box's has no deploy marks; c is the command that
// makes the same read, with no app; esc goes back to the box screen,
// and the box's series is read no more; at 60x16 the first plot is
// whole.
func TestBoxMetricsScreen(t *testing.T) {
	t.Parallel()
	h := start(t, 60, 16, nil)
	h.open(model.View{Screen: model.ScreenBox})
	h.press("g")
	if v := h.top(); v.Screen != model.ScreenBoxMetrics || v.App != "" || v.Range != "1h" {
		t.Fatalf("g opened %+v", v)
	}
	for _, rng := range []string{"24h", "7d", "14d", "1h"} {
		h.press("t")
		if v := h.top(); v.Screen != model.ScreenBoxMetrics || v.Range != rng {
			t.Fatalf("t showed %+v, want %s", v, rng)
		}
		if crumb := frameRows(h).crumb.text; !strings.HasPrefix(crumb, "box › metrics "+rng) {
			t.Errorf("the crumb is %q", crumb)
		}
	}
	if got := h.boxSeriesReads(); strings.Join(got, " ") != "1h 24h 7d 14d" {
		t.Errorf("the windows read: %v", got)
	}
	if n := h.readsOf(model.KSeries); n != 0 {
		t.Errorf("%d reads of an app's series", n)
	}
	h.press("t")
	golden(t, "box-metrics-24h-60x16", h.screen())
	// The plot is fitted to the page: its axis is the page's last row but
	// one, the times under it.
	page := frameRows(h).page
	if !strings.HasPrefix(page[2].text, "apps mem") || !strings.HasPrefix(page[len(page)-2].text, "        +") || strings.Contains(h.screen(), "^") || strings.Contains(h.screen(), "deploy marks") {
		t.Errorf("the first plot is not whole at 60x16, or has deploy marks:\n%s", h.screen())
	}
	h.press("c")
	if s := h.screen(); !strings.Contains(s, "motel box metrics --range 24h --box deploy.example.com") || strings.Contains(s, " -- ") {
		t.Errorf("c on the box's metrics screen:\n%s", s)
	}
	h.press(tcell.KeyEscape, tcell.KeyEscape)
	if v := h.top(); v.Screen != model.ScreenBox {
		t.Fatalf("esc went to %+v", v)
	}
	n := len(h.boxSeriesReads())
	h.now = h.now.Add(2 * model.SeriesEvery)
	h.pump()
	if got := h.boxSeriesReads(); len(got) != n {
		t.Errorf("read on the box screen: %v", got[n:])
	}
	h.press("g")
	if v := h.top(); v.Range != "24h" {
		t.Errorf("g opened %+v, want the 24h shown last", v)
	}
}

// TestBoxMetricsFromTheLine: :metrics alone opens the box tab on the
// box's metrics, the box screen under it for esc, never shown on the
// way (which would ask the box's status); typed again on it, it changes
// nothing, a window shown since on an app's metrics too; a bare
// window after it is an app's name; for a viewer of apps alone it opens
// nothing, asks nothing, and says what is.
func TestBoxMetricsFromTheLine(t *testing.T) {
	t.Parallel()
	h := start(t, 80, 24, nil)
	before := h.readsOf(model.KBox)
	h.press(":", "metrics", tcell.KeyEnter)
	var stack []model.View
	var tab model.Screen
	h.on(func() { stack, tab = append(stack, h.u.stack()...), h.u.tab })
	if tab != model.ScreenBox || !slices.Equal(stack, []model.View{{Screen: model.ScreenBox}, {Screen: model.ScreenBoxMetrics, Range: "1h"}}) || h.readsOf(model.KBox) != before {
		t.Errorf(":metrics: stack %+v, %d box status reads", stack, h.readsOf(model.KBox)-before)
	}
	h.press(":", "metrics blog 7d", tcell.KeyEnter, "1", ":", "metrics", tcell.KeyEnter)
	h.on(func() { stack = append([]model.View(nil), h.u.stack()...) })
	if !slices.Equal(stack, []model.View{{Screen: model.ScreenBox}, {Screen: model.ScreenBoxMetrics, Range: "1h"}}) {
		t.Errorf("on the box's metrics screen, :metrics: stack %+v", stack)
	}
	h.press(":", "metrics 24h", tcell.KeyEnter)
	if s := h.screen(); !strings.Contains(s, `no app "24h" that you may view here`) {
		t.Errorf(":metrics 24h says:\n%s", s)
	}
	h.press("j", tcell.KeyEscape)
	if v := h.top(); v.Screen != model.ScreenBox {
		t.Errorf("esc went to %+v", v)
	}

	h2 := start(t, 100, 30, func(f *demo.Fake) {
		f.Body("whoami.json", `{"name":"bob@example.com","key":"SHA256:SAMPLE0000000000000000000000000000000000000","roles":[{"role":"viewer","scope":"app:blog"}],"box":"deploy.example.com","version":"v0.7.0","protocol":1,"token_expires_at":"@9m"}`)
	})
	h2.press(":", "metrics", tcell.KeyEnter)
	if v := h2.top(); v.Screen == model.ScreenBoxMetrics || v.Screen == model.ScreenBox {
		t.Errorf(":metrics opened %+v for a viewer of an app alone", v)
	}
	if s := h2.screen(); !strings.Contains(s, "1 box is for a viewer of the box; 6 me lists your roles") {
		t.Errorf(":metrics for a viewer of apps says:\n%s", s)
	}
	if n := h2.readsOf(model.KBoxSeries); n != 0 {
		t.Errorf(":metrics for a viewer of apps read the box's series %d times", n)
	}

	// While whoami's first read has failed, who views the box is not
	// known, and not said as a refusal.
	h3 := start(t, 100, 30, func(f *demo.Fake) {
		f.Set("whoami", &model.Failure{Kind: model.FailNoAnswer, Message: "deploy.example.com did not answer"})
	})
	h3.press(":", "metrics", tcell.KeyEnter)
	if s := h3.screen(); h3.top().Screen == model.ScreenBoxMetrics || !strings.Contains(s, "not known whether you view the box: whoami failed") || strings.Contains(s, "are for a viewer of the box") {
		t.Errorf(":metrics before whoami answered:\n%s", s)
	}
	// whoami answered as another box: every read stops, and no : line
	// is open to say anything of the box's metrics.
	h4 := start(t, 160, 30, func(f *demo.Fake) {
		f.Body("whoami.json", `{"name":"bob@example.com","key":"SHA256:SAMPLE0000000000000000000000000000000000000","roles":[{"role":"viewer","scope":"box"}],"box":"other.example.com","version":"v0.7.0","protocol":1,"token_expires_at":"@9m"}`)
	})
	h4.press(":", "metrics", tcell.KeyEnter)
	if s := h4.screen(); h4.top().Screen != model.ScreenRefused || strings.Contains(s, "whether you view the box") || h4.readsOf(model.KBoxSeries) != 0 {
		t.Errorf(":metrics after whoami answered as another box:\n%s", s)
	}
}

// TestBoxMetricsOldBox: against a moteld older than the read (a 404),
// the screen says so in the words of the box's other reads, and the
// title bar does not call it a refusal.
func TestBoxMetricsOldBox(t *testing.T) {
	t.Parallel()
	h := start(t, 80, 24, nil)
	h.fake.Set("box-series", &model.Failure{Kind: model.FailNotFound, Message: `deploy.example.com answered 404; the box says: "not found"`})
	h.open(model.View{Screen: model.ScreenBox})
	h.press("g")
	rows := screenRows(h)
	if strings.Contains(rows[0].text, "refused") || !strings.Contains(h.screen(), "Not said here: the box answered 404, so its moteld is older than this read (GET") {
		t.Errorf("an older box's 404:\n%s", h.screen())
	}
}

// TestBoxMetricsRefused: a 403 (a viewer of the box no more) is said as
// the box's words, with ctrl-r, and nothing held is drawn, of that
// window or of another read before it.
func TestBoxMetricsRefused(t *testing.T) {
	t.Parallel()
	h := start(t, 80, 24, nil)
	h.open(model.View{Screen: model.ScreenBox})
	h.press("g")
	if !strings.Contains(h.screen(), "apps mem") {
		t.Fatalf("no plot:\n%s", h.screen())
	}
	h.fake.Set("box-series", &model.Failure{Kind: model.FailForbidden, Message: `deploy.example.com refused this read: "this needs the viewer role on the box"`})
	h.now = h.now.Add(model.SeriesEvery)
	h.pump()
	if s := h.screen(); strings.Contains(s, "apps mem") || !strings.Contains(s, "this needs the viewer role on the box") {
		t.Errorf("a refusal:\n%s", s)
	}

	h = start(t, 80, 24, nil)
	h.open(model.View{Screen: model.ScreenBox})
	h.press("g")
	if !strings.Contains(h.screen(), "apps mem") {
		t.Fatalf("no plot at 1h:\n%s", h.screen())
	}
	h.press("t")
	if v := h.top(); v.Range != "24h" || !strings.Contains(h.screen(), "apps mem") {
		t.Fatalf("no plot at %q:\n%s", v.Range, h.screen())
	}
	h.fake.Set("box-series", &model.Failure{Kind: model.FailForbidden, Message: `deploy.example.com refused this read: "this needs the viewer role on the box"`})
	h.now = h.now.Add(model.SeriesEvery)
	h.pump()
	h.fake.Set("box-series", &model.Failure{Kind: model.FailNoAnswer, Message: "deploy.example.com did not answer"})
	h.press("t", "t", "t")
	if s := h.screen(); h.top().Range != "1h" || strings.Contains(s, "apps mem") {
		t.Errorf("1h, read before 24h was refused:\n%s", s)
	}
}

// TestBoxMetricsAbsent: a panel of moteld's or the disks' absent is a
// gap in what the store kept; beside a panel this client does not know,
// which may be it under a newer box's name, it is only not drawn.
func TestBoxMetricsAbsent(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, panels, says string
	}{
		{"every panel known", `[]`, "no point in this window: the box kept none"},
		{"a panel not known", `[{"name":"disk_free_v2","unit":"bytes","points":[[@0,1]]}]`, "none drawn in this window"},
	} {
		h := start(t, 100, 40, func(f *demo.Fake) {
			end := f.Now().Truncate(time.Minute).UTC()
			body := `{"store":"on","window":"1h","step_seconds":60,"end":"` + end.Format(time.RFC3339) + `","panels":` +
				strings.ReplaceAll(c.panels, "@0", strconv.FormatInt(end.Unix(), 10)) + `}`
			f.Body("box-series/1h.json", body)
		})
		h.open(model.View{Screen: model.ScreenBox})
		h.press("g")
		s := h.screen()
		for _, label := range []string{"moteld mem", "moteld cpu", "disk free"} {
			said := false
			for _, l := range strings.Split(s, "\n") {
				said = said || strings.HasPrefix(l, label) && strings.HasSuffix(strings.TrimSpace(l), c.says)
			}
			if !said {
				t.Errorf("%s: %s is not said as %q:\n%s", c.name, label, c.says, s)
			}
		}
	}
}
