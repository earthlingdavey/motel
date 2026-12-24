package model

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/smallhoursorg/motel/client/internal/termtext"
	"github.com/smallhoursorg/motel/liveswap/wire"
)

// firedAlert is an active alert of the app shop that began 6 minutes before
// rowNow, with do's changes.
func firedAlert(name, severity string, do ...func(*wire.BoxAlert)) wire.BoxAlert {
	a := wire.BoxAlert{App: "shop", Alert: wire.Alert{Name: name, Severity: severity, Summary: "s", State: "active", StartsAt: rowNow.Add(-6 * time.Minute)}}
	for _, f := range do {
		f(&a)
	}
	return a
}

func heldQuiet(a *wire.BoxAlert) { a.State = "suppressed" }

func startedAgo(d time.Duration) func(*wire.BoxAlert) {
	return func(a *wire.BoxAlert) { a.StartsAt = rowNow.Add(-d) }
}

func firesOn(app, instance string) func(*wire.BoxAlert) {
	return func(a *wire.BoxAlert) { a.App, a.Instance = app, instance }
}

// watchedRead is the watch's part of a read of alerts answered 5 s ago.
func watchedRead(more bool, alerts ...wire.BoxAlert) *watchSrc {
	w := &watchSrc{every: WatchEvery}
	w.take(alerts, more, false, rowNow.Add(-5*time.Second))
	return w
}

// alertsBox is a box that answers, its alerts read 5 s ago by a viewer of
// the box.
func alertsBox(host string, alerts ...wire.BoxAlert) *Session {
	s := appsBox(host)
	s.watch = watchState{mode: WatchBox, srcs: map[string]*watchSrc{"": watchedRead(false, alerts...)}}
	s.BoxAlertsSt = &Got[wire.BoxAlerts]{V: wire.BoxAlerts{Monitor: wire.MonitorOn, Alerts: alerts}, At: rowNow.Add(-5 * time.Second)}
	s.last = rowNow.Add(-5 * time.Second)
	return s
}

// grantsBox is a box where the person has grants on apps only, each app's
// alerts read 5 s ago: those of alerts that are its own.
func grantsBox(host string, apps []string, alerts ...wire.BoxAlert) *Session {
	s := appsBox(host)
	s.Me.V.Roles, s.watch = nil, watchState{mode: WatchApps, srcs: map[string]*watchSrc{}}
	for _, app := range apps {
		s.Me.V.Roles = append(s.Me.V.Roles, wire.RoleHeld{Role: "viewer", Scope: "app:" + app})
		s.List.V.Apps = append(s.List.V.Apps, wire.AppEntry{Name: app})
		var of []wire.BoxAlert
		var own []wire.Alert
		for _, a := range alerts {
			if a.App == app {
				of, own = append(of, a), append(own, a.Alert)
			}
		}
		s.watch.srcs[app] = watchedRead(false, of...)
		s.app(app).alerts = &Got[wire.Alerts]{V: wire.Alerts{Monitor: wire.MonitorOn, Alerts: own}, At: rowNow.Add(-5 * time.Second)}
	}
	s.last = rowNow.Add(-5 * time.Second)
	return s
}

func allAlerts(ss []*Session, width int) AllView {
	sts := make([]BoxStatus, len(ss))
	for i, s := range ss {
		sts[i] = s.StatusAt(rowNow)
	}
	return NewAllAlerts(ss, sts, width, oneCell)
}

// TestAllAlertsCells: each alert's mark and cells, known and old.
func TestAllAlertsCells(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name       string
		alert      wire.BoxAlert
		known, old string
		class      Class
	}{
		{"critical", firedAlert("a", "critical"), "✖|dev.example.com|critical|a|shop|6m|s", "✖?|dev.example.com|critical?|a|shop|6m|s", Bad},
		{"warning", firedAlert("a", "warning"), "▲|dev.example.com|warning|a|shop|6m|s", "▲?|dev.example.com|warning?|a|shop|6m|s", Warn},
		{"info", firedAlert("a", "info"), "|dev.example.com|info|a|shop|6m|s", "?|dev.example.com|info?|a|shop|6m|s", Plain},
		{"a severity not known", firedAlert("a", "page"), "?|dev.example.com|other|a|shop|6m|s", "?|dev.example.com|other?|a|shop|6m|s", Warn},
		{"not yet judged", firedAlert("a", "critical", func(a *wire.BoxAlert) { a.State = "unprocessed" }), "✖|dev.example.com|critical|a|shop|6m|s", "✖?|dev.example.com|critical?|a|shop|6m|s", Bad},
		{"a state not known", firedAlert("a", "info", func(a *wire.BoxAlert) { a.State = "pending" }), "?|dev.example.com|info|a|shop|6m|s", "?|dev.example.com|info?|a|shop|6m|s", Warn},
		{"held critical", firedAlert("a", "critical", heldQuiet), "|dev.example.com|critical · held|a|shop|6m|s", "?|dev.example.com|critical · held?|a|shop|6m|s", Plain},
		{"held warning", firedAlert("a", "warning", heldQuiet), "|dev.example.com|warning · held|a|shop|6m|s", "?|dev.example.com|warning · held?|a|shop|6m|s", Plain},
		{"held info", firedAlert("a", "info", heldQuiet), "|dev.example.com|info · held|a|shop|6m|s", "?|dev.example.com|info · held?|a|shop|6m|s", Plain},
		{"held, a severity not known", firedAlert("a", "page", heldQuiet), "|dev.example.com|other · held|a|shop|6m|s", "?|dev.example.com|other · held?|a|shop|6m|s", Plain},
		{"withheld", firedAlert("", "warning"), "▲|dev.example.com|warning|—|shop|6m|s", "▲?|dev.example.com|warning?|—|shop|6m|s", Warn},
		{"an app's instance", firedAlert("a", "warning", firesOn("blog", "/data")), "▲|dev.example.com|warning|a|blog · /data|6m|s", "▲?|dev.example.com|warning?|a|blog · /data|6m|s", Warn},
		{"an instance", firedAlert("a", "warning", firesOn("", "/srv")), "▲|dev.example.com|warning|a|/srv|6m|s", "▲?|dev.example.com|warning?|a|/srv|6m|s", Warn},
		{"neither", firedAlert("a", "warning", firesOn("", "")), "▲|dev.example.com|warning|a|—|6m|s", "▲?|dev.example.com|warning?|a|—|6m|s", Warn},
		{"no start", firedAlert("a", "warning", func(a *wire.BoxAlert) { a.StartsAt = time.Time{} }), "▲|dev.example.com|warning|a|shop|?|s", "▲?|dev.example.com|warning?|a|shop|?|s", Warn},
		{"1 s ahead", firedAlert("a", "warning", startedAgo(-time.Second)), "▲|dev.example.com|warning|a|shop|ahead|s", "▲?|dev.example.com|warning?|a|shop|ahead|s", Warn},
		{"0.5 s ahead", firedAlert("a", "warning", startedAgo(-time.Second/2)), "▲|dev.example.com|warning|a|shop|0s|s", "▲?|dev.example.com|warning?|a|shop|0s|s", Warn},
		{"just now", firedAlert("a", "warning", startedAgo(0)), "▲|dev.example.com|warning|a|shop|0s|s", "▲?|dev.example.com|warning?|a|shop|0s|s", Warn},
		{"318 days", firedAlert("a", "warning", startedAgo(318*24*time.Hour)), "▲|dev.example.com|warning|a|shop|318d|s", "▲?|dev.example.com|warning?|a|shop|318d|s", Warn},
	} {
		s := alertsBox("dev.example.com", c.alert)
		for _, want := range []string{c.known, c.old} {
			v := allAlerts([]*Session{s}, 120)
			sameLines(t, c.name, rowTexts(v), []string{want})
			if got := v.Rows[0].Cells[AllAlertSeverity][0].C; got != c.class {
				t.Errorf("%s: SEVERITY is in class %d, want %d", c.name, got, c.class)
			}
			s.watch.srcs[""].failed = true
		}
	}
}

// TestAllAlertsOld: when a row is old, by the read it came from: at the
// watch's age, and after a failure, a refusal that keeps the answer, a stop,
// and r until the box answers.
func TestAllAlertsOld(t *testing.T) {
	t.Parallel()
	aged := func(d time.Duration) func(*Session) {
		return func(s *Session) { s.watch.srcs[""].at = rowNow.Add(-d) }
	}
	for _, c := range []struct {
		name string
		do   func(*Session)
		old  bool
	}{
		{"just read", func(*Session) {}, false},
		// WatchEvery and WaitingAfter.
		{"20 s", aged(20 * time.Second), false},
		{"21 s", aged(21 * time.Second), true},
		{"failed", func(s *Session) { s.watch.srcs[""].failed = true }, true},
		{"declined", func(s *Session) { s.watch.srcs[""].why = WasRefused }, true},
		{"stopped", func(s *Session) { s.Engine.stopped = SignedOut }, true},
		{"after r", func(s *Session) { s.stopUp, s.StopErr = true, rowNoAnswer }, true},
	} {
		s := alertsBox("dev.example.com", firedAlert("a", "critical"))
		c.do(s)
		want, crumb := "✖|dev.example.com|critical|a|shop|6m|s", "1 alert · 1 firing · worst first"
		if c.old {
			want, crumb = "✖?|dev.example.com|critical?|a|shop|6m|s", "1 alert · 1 firing · 1 old · worst first"
		}
		v := allAlerts([]*Session{s}, 120)
		sameLines(t, c.name, rowTexts(v), []string{want})
		if got := v.Summary.Text(); got != crumb {
			t.Errorf("%s: %q, want %q", c.name, got, crumb)
		}
	}
	// An answer from before the watch started afresh, whose first read then
	// failed: the watch has taken none, so there is no row, old or not.
	s := grantsBox("www.example.com", []string{"shop"}, firedAlert("a", "critical"))
	s.watch.srcs["shop"] = &watchSrc{why: FailedFirst, failed: true}
	if v := allAlerts([]*Session{s}, 120); len(v.Rows) > 0 || v.Empty.Text() != "no alert to show" {
		t.Errorf("an answer the watch has not taken: %q, %q", rowTexts(v), v.Empty.Text())
	}
}

// TestAllAlertsOldByApp: with app grants a row is as old as its own app's
// read: one app's failed, or is 40 s old, and the others' rows are known.
func TestAllAlertsOldByApp(t *testing.T) {
	t.Parallel()
	for name, do := range map[string]func(*watchSrc){
		"failed": func(w *watchSrc) { w.failed = true },
		"aged":   func(w *watchSrc) { w.at = rowNow.Add(-time.Hour) },
	} {
		apps := []string{"a00", "a01", "a02"}
		var fires []wire.BoxAlert
		for _, a := range apps {
			fires = append(fires, firedAlert("deploy_refused", "critical", firesOn(a, "")))
		}
		s := grantsBox("www.example.com", apps, fires...)
		do(s.watch.srcs["a01"])
		v := allAlerts([]*Session{s}, 120)
		sameLines(t, name, rowTexts(v), []string{
			"✖|www.example.com|critical|deploy_refused|a00|6m|s",
			"✖?|www.example.com|critical?|deploy_refused|a01|6m|s",
			"✖|www.example.com|critical|deploy_refused|a02|6m|s",
		})
		if got := v.Summary.Text(); got != "3 alerts · 3 firing · 1 old · worst first" {
			t.Errorf("%s: %q", name, got)
		}
	}
}

// TestAllAlertsOfOneKey: entries with one name, app, instance, severity and
// start are one row, the worst of them, whichever comes first; one that
// differs in any of the five is a row of its own.
func TestAllAlertsOfOneKey(t *testing.T) {
	t.Parallel()
	state := func(w string) func(*wire.BoxAlert) { return func(a *wire.BoxAlert) { a.State = w } }
	for _, c := range []struct {
		name   string
		alerts []wire.BoxAlert
		want   string
		crumb  string
	}{
		{"one held", []wire.BoxAlert{firedAlert("a", "critical"), firedAlert("a", "critical", heldQuiet)}, "✖|dev.example.com|critical|a|shop|6m|s", "1 alert · 1 firing"},
		{"one of info held", []wire.BoxAlert{firedAlert("a", "info"), firedAlert("a", "info", heldQuiet)}, "|dev.example.com|info|a|shop|6m|s", "1 alert · 1 info"},
		{"one in a state not known", []wire.BoxAlert{firedAlert("a", "warning"), firedAlert("a", "warning", state("odd"))}, "▲|dev.example.com|warning|a|shop|6m|s", "1 alert · 1 firing"},
		{"two alike", []wire.BoxAlert{firedAlert("a", "warning"), firedAlert("a", "warning")}, "▲|dev.example.com|warning|a|shop|6m|s", "1 alert · 1 firing"},
	} {
		for range 2 {
			v := allAlerts([]*Session{alertsBox("dev.example.com", c.alerts...)}, 120)
			sameLines(t, c.name, rowTexts(v), []string{c.want})
			if got := v.Summary.Text(); got != c.crumb+" · worst first" {
				t.Errorf("%s: %q, want %q", c.name, got, c.crumb)
			}
			slices.Reverse(c.alerts)
		}
	}
	apart := []wire.BoxAlert{firedAlert("a", "warning"), firedAlert("b", "warning"), firedAlert("a", "critical"),
		firedAlert("a", "warning", firesOn("blog", "")), firedAlert("a", "warning", firesOn("shop", "/data")), firedAlert("a", "warning", startedAgo(7*time.Minute))}
	ss := []*Session{alertsBox("dev.example.com", apart...), alertsBox("prod.example.com", apart...)}
	things := map[Thing]bool{}
	for _, r := range allAlerts(ss, 120).Rows {
		things[r.Thing] = true
	}
	if len(things) != 12 || !things[Thing{Box: 1, App: "blog", Alert: `["a","blog","","warning","2026-11-15T14:06:40Z"]`}] {
		t.Errorf("the rows are of %v", things)
	}
}

// TestAllAlertsCounts: the crumb of named sets of boxes.
func TestAllAlertsCounts(t *testing.T) {
	t.Parallel()
	crit, warn, info := firedAlert("a", "critical"), firedAlert("b", "warning"), firedAlert("c", "info")
	other, held := firedAlert("d", "page"), firedAlert("e", "critical", heldQuiet)
	old := func(s *Session) *Session { s.watch.srcs[""].failed = true; return s }
	const dev, prod = "dev.example.com", "prod.example.com"
	for _, c := range []struct {
		boxes []*Session
		want  string
	}{
		{[]*Session{alertsBox(dev, crit, warn, other), alertsBox(prod, held)}, "4 alerts · 3 firing · 1 held quiet · worst first"},
		{[]*Session{alertsBox(dev, crit), alertsBox(prod)}, "1 alert · 1 firing · worst first"},
		{[]*Session{alertsBox(dev, info), alertsBox(prod)}, "1 alert · 1 info · worst first"},
		{[]*Session{alertsBox(dev, held), alertsBox(prod, held)}, "2 alerts · 2 held quiet · worst first"},
		{[]*Session{alertsBox(dev, warn), old(alertsBox(prod, crit, info, held))}, "4 alerts · 2 firing · 1 info · 1 held quiet · 3 old · worst first"},
	} {
		if got := allAlerts(c.boxes, 120).Summary.Text(); got != c.want {
			t.Errorf("%q, want %q", got, c.want)
		}
	}
	ss := []*Session{alertsBox(dev, crit)}
	for width, want := range map[int]string{33: "1 alert · 1 firing · worst first", 32: "1 alert · 1 firing"} {
		if got := allAlerts(ss, width).Summary.Text(); got != want {
			t.Errorf("%d columns: %q, want %q", width, got, want)
		}
	}
}

// TestAllAlertsOrder: by the alert's own mark, whatever the ? of an old
// row, then info, then held; within each the newest start, none last, then
// the run's order, then the box's. prod's alerts are old.
func TestAllAlertsOrder(t *testing.T) {
	t.Parallel()
	alerts := []wire.BoxAlert{
		firedAlert("h1", "critical", heldQuiet), firedAlert("i1", "info"), firedAlert("o1", "page"),
		firedAlert("w1", "warning"), firedAlert("w2", "warning", func(a *wire.BoxAlert) { a.StartsAt = time.Time{} }),
		firedAlert("w3", "warning", startedAgo(time.Minute)), firedAlert("w4", "warning"), firedAlert("c1", "critical", startedAgo(time.Hour)),
		firedAlert("h2", "info", heldQuiet, startedAgo(time.Minute)), firedAlert("w5", "warning", startedAgo(-time.Hour)),
	}
	prod := alertsBox("prod.example.com", alerts...)
	prod.watch.srcs[""].failed = true
	var got []string
	for _, r := range allAlerts([]*Session{prod, alertsBox("dev.example.com", alerts...)}, 120).Rows {
		got = append(got, fmt.Sprintf("%s %d %s", r.Mark.Text(), r.Thing.Box, r.Cells[AllAlertName].Text()))
	}
	sameLines(t, "the rows", got, []string{
		"✖? 0 c1", "✖ 1 c1",
		"▲? 0 w5", "▲ 1 w5", "▲? 0 w3", "▲ 1 w3", "▲? 0 w1", "▲? 0 w4", "▲ 1 w1", "▲ 1 w4", "▲? 0 w2", "▲ 1 w2",
		"? 0 o1", "? 1 o1",
		"? 0 i1", " 1 i1",
		"? 0 h2", " 1 h2", "? 0 h1", " 1 h1",
	})
}

// widestAlerts are two alerts whose cells are all as wide as they come and
// that differ in the last of ALERT.
func widestAlerts() []wire.BoxAlert {
	wide := func(a *wire.BoxAlert) {
		a.App, a.Instance = strings.Repeat("p", 63), "/data"
		a.StartsAt, a.Summary = rowNow.Add(-20440*24*time.Hour), strings.Repeat("s", 300)
	}
	return []wire.BoxAlert{firedAlert(strings.Repeat("n", 63)+"a", "critical", heldQuiet, wide), firedAlert(strings.Repeat("n", 63)+"b", "critical", heldQuiet, wide)}
}

// TestAllAlertsFits lays the list at every width from 60 to 120, of short
// hosts, hosts of 40 cells and hosts of 64, with the narrowest cells and
// the widest, fresh and old: the row fits, each heading, SEVERITY and SINCE
// are whole, no cell is wider than its column, and BOX, ALERT and ON are
// not cut below 16, 8 and 7.
func TestAllAlertsFits(t *testing.T) {
	t.Parallel()
	hostSets := map[string][]string{
		"short": hostsOf("dev", "prod"),
		"40":    {strings.Repeat("a", 27) + "x.example.com", strings.Repeat("a", 27) + "y.example.com"},
		"64":    {strings.Repeat("a", 51) + "x.example.com", strings.Repeat("a", 51) + "y.example.com"},
	}
	// BOX, SEVERITY, ALERT, ON, SINCE and SUMMARY at 60, of 57 cells with
	// one between two.
	at60 := map[string][]int{
		"short narrow false": {16, 8, 5, 4, 5, 7}, "short narrow true": {16, 9, 5, 4, 5, 7},
		"short widest false": {4, 15, 16, 12, 6, 0}, "short widest true": {4, 16, 15, 12, 6, 0},
		"40 narrow false": {28, 8, 5, 4, 5, 0}, "40 narrow true": {28, 9, 5, 4, 5, 0},
		"40 widest false": {17, 15, 8, 7, 6, 0}, "40 widest true": {16, 16, 8, 7, 6, 0},
		"64 narrow false": {20, 8, 5, 4, 5, 7}, "64 narrow true": {20, 9, 5, 4, 5, 7},
		"64 widest false": {17, 15, 8, 7, 6, 0}, "64 widest true": {16, 16, 8, 7, 6, 0},
	}
	for id, hosts := range hostSets {
		for _, fill := range []string{"narrow", "widest"} {
			for _, old := range []bool{false, true} {
				var ss []*Session
				severity, began, alerts := "critical", "0s", []wire.BoxAlert{firedAlert("n", "critical", startedAgo(0))}
				if fill == "widest" {
					severity, began, alerts = "critical · held", "20440d", widestAlerts()
				}
				if old {
					severity += "?"
				}
				for _, h := range hosts {
					s := alertsBox(h, alerts...)
					s.watch.srcs[""].failed = old
					ss = append(ss, s)
				}
				for w := 60; w <= 120; w++ {
					what := fmt.Sprintf("%s %s %v", id, fill, old)
					v := allAlerts(ss, w)
					if w == 60 && !slices.Equal(v.Widths, at60[what]) {
						t.Errorf("%s: the widths at 60 are %v, want %v", what, v.Widths, at60[what])
					}
					used := 2
					for c, x := range v.Widths {
						if x > 0 {
							used += 1 + x
						}
						if x > 0 && x < len([]string{"BOX", "SEVERITY", "ALERT", "ON", "SINCE", "SUMMARY"}[c]) || x == 0 && c != AllAlertSummary {
							t.Errorf("%s at %d: %s has %d cells", what, w, v.Heads[c], x)
						}
					}
					if used > w || id != "short" && v.Widths[AllAlertBox] < 16 || fill == "widest" && (v.Widths[AllAlertName] < 8 || v.Widths[AllAlertOn] < 7) {
						t.Errorf("%s at %d: %d cells, the widths %v", what, w, used, v.Widths)
					}
					for _, r := range v.Rows {
						if got := r.Cells[AllAlertSeverity].Text(); got != severity {
							t.Errorf("%s at %d: SEVERITY is %q, want %q", what, w, got, severity)
						}
						if got := r.Cells[AllAlertSince].Text(); got != began {
							t.Errorf("%s at %d: SINCE is %q, want %q", what, w, got, began)
						}
						for c, l := range r.Cells {
							if l.Width(oneCell) > v.Widths[c] {
								t.Errorf("%s at %d: %s is %q in %d cells", what, w, v.Heads[c], l.Text(), v.Widths[c])
							}
						}
					}
				}
			}
		}
	}
}

// TestAllAlertsFitsWideCharacters: names and paths of characters of two cells
// each, at every width from 60 to 120: the row fits, no cell is wider than
// its column, and SEVERITY and SINCE are whole.
func TestAllAlertsFitsWideCharacters(t *testing.T) {
	t.Parallel()
	two := func(x termtext.Text) int {
		n := 0
		for _, r := range x.String() {
			if n++; r >= 0x3000 {
				n++
			}
		}
		return n
	}
	alert := firedAlert(strings.Repeat("容量", 20), "critical", heldQuiet, firesOn("", "/"+strings.Repeat("写真保管庫", 10)), startedAgo(318*24*time.Hour),
		func(a *wire.BoxAlert) { a.Summary = strings.Repeat("空き容量", 40) })
	var ss []*Session
	var sts []BoxStatus
	for _, h := range allLongHosts {
		s := alertsBox(h, alert)
		ss, sts = append(ss, s), append(sts, s.StatusAt(rowNow))
	}
	for w := 60; w <= 120; w++ {
		v := NewAllAlerts(ss, sts, w, two)
		used := 2
		for _, x := range v.Widths {
			if x > 0 {
				used += 1 + x
			}
		}
		if used > w {
			t.Errorf("%d columns: %d cells, the widths %v", w, used, v.Widths)
		}
		for _, r := range v.Rows {
			if r.Cells[AllAlertSeverity].Text() != "critical · held" || r.Cells[AllAlertSince].Text() != "318d" {
				t.Errorf("%d columns: %q", w, rowTexts(v))
			}
			for c, l := range r.Cells {
				if l.Width(two) > v.Widths[c] {
					t.Errorf("%d columns: %s is %q in %d cells", w, v.Heads[c], l.Text(), v.Widths[c])
				}
			}
		}
	}
}

// TestAllAlertsNamesHold: BOX is as wide, and a name cut the same, with
// every box's rows and with one box's.
func TestAllAlertsNamesHold(t *testing.T) {
	t.Parallel()
	for only := -1; only < len(allLongHosts); only++ {
		var ss []*Session
		for i, h := range allLongHosts {
			s := alertsBox(h)
			if only < 0 || i == only {
				s = alertsBox(h, widestAlerts()...)
			}
			ss = append(ss, s)
		}
		v := allAlerts(ss, 80)
		if v.Widths[AllAlertBox] != 28 {
			t.Errorf("box %d's rows: BOX has %d cells", only, v.Widths[AllAlertBox])
		}
		for _, r := range v.Rows {
			want := []string{"customer-por…staging", "customer-portal-…-production", "customer-portal-…-production", "dev"}[r.Thing.Box]
			if got := r.Cells[AllAlertBox].Text(); got != want {
				t.Errorf("box %d's rows: %q, want %q", only, got, want)
			}
		}
	}
}

// TestAllAlertsReadAlike: with the widest cells beside them,
// customer-portal-eu-production and customer-portal-us-production read
// alike up to 81 columns, and apart from 82.
func TestAllAlertsReadAlike(t *testing.T) {
	t.Parallel()
	var ss []*Session
	for _, h := range allLongHosts {
		s := alertsBox(h, widestAlerts()...)
		s.watch.srcs[""].failed = true
		ss = append(ss, s)
	}
	for w := 60; w <= 120; w++ {
		box, name := map[int]string{}, map[string]bool{}
		for _, r := range allAlerts(ss, w).Rows {
			box[r.Thing.Box] = r.Cells[AllAlertBox].Text()
			name[r.Cells[AllAlertName].Text()] = true
		}
		if alike := box[1] == box[2]; alike != (w < 82) || box[0] == box[1] {
			t.Errorf("%d columns: the boxes are %v", w, box)
		}
		if len(name) != 2 {
			t.Errorf("%d columns: the alerts are %v", w, name)
		}
	}
}

// alertsBoxIn is a box in the state a with no row, as the session's facts
// give it.
//
//exhaustive:enforce
var alertsBoxIn = map[Alerts]func(*Session){
	AlertsNothingToWatch: func(s *Session) { s.watch.mode = WatchNone },
	AlertsAsking:         func(s *Session) { s.watch.srcs, s.BoxAlertsSt = nil, nil },
	AlertsNotKnown:       func(s *Session) { s.watch.srcs[""].why, s.BoxAlertsSt = WasRefused, nil },
	AlertsNoMonitor:      func(s *Session) { s.watch.srcs[""].off, s.BoxAlertsSt.V.Monitor = true, wire.MonitorOff },
	AlertsQuietMoreOld:   func(s *Session) { s.watch.srcs[""].more, s.watch.srcs[""].failed = true, true },
	AlertsQuietMore:      func(s *Session) { s.watch.srcs[""].more = true },
	AlertsQuiet:          func(*Session) {},
	AlertsQuietOld:       func(s *Session) { s.watch.srcs[""].failed = true },
	AlertsFiringOld:      func(s *Session) { s.watch.srcs[""].n, s.watch.srcs[""].failed, s.BoxAlertsSt = 1, true, nil },
	AlertsFiring:         func(s *Session) { s.watch.srcs[""].n, s.BoxAlertsSt = 1, nil },
}

// TestAllAlertsEmpty: what is said in place of the rows, and that no width
// and no count comes with it. That nothing fires is said only of boxes that
// are all AlertsQuiet, with no stop screen up, that each answer by the
// title's count, and with no box in the line of those not all shown; that
// every box is asked, only with no box's alerts read and no other line.
func TestAllAlertsEmpty(t *testing.T) {
	t.Parallel()
	const (
		quiet = "nothing is firing that you may see, on any of 3 boxes"
		other = "no alert to show"
	)
	check := func(what string, ss []*Session, want, line string) {
		t.Helper()
		if v := allAlerts(ss, 120); v.NotAllShown.Text() != line || v.Empty.Text() != want || len(v.Rows) > 0 || v.Widths != nil || v.Summary != nil {
			t.Errorf("%s: the line %q and %q, with %+v, want %q and %q", what, v.NotAllShown.Text(), v.Empty.Text(), v, line, want)
		}
	}
	three := func() []*Session {
		return []*Session{alertsBox("dev.example.com"), alertsBox("prod.example.com"), grantsBox("www.example.com", []string{"a00", "a01"})}
	}
	check("every box quiet", three(), quiet, "")
	//exhaustive:enforce
	says := map[Alerts]string{
		AlertsQuiet: "", AlertsNothingToWatch: "not watched", AlertsAsking: "not all read yet", AlertsNotKnown: "alerts not known", AlertsNoMonitor: "no monitor",
		AlertsQuietOld: "had no alert", AlertsQuietMore: "in part", AlertsQuietMoreOld: "in part", AlertsFiring: "in part", AlertsFiringOld: "in part",
	}
	for a := AlertsNothingToWatch; a <= AlertsFiring; a++ {
		for i := range 3 {
			ss := three()
			ss[i] = alertsBox(ss[i].Host)
			alertsBoxIn[a](ss[i])
			if got := ss[i].StatusAt(rowNow).Alerts; got != a {
				t.Fatalf("the facts of %d read as %d", a, got)
			}
			want, line := quiet, says[a]
			if a != AlertsQuiet {
				want, line = other, "not all shown: "+[]string{"dev", "prod", "www"}[i]+" "+line
			}
			check(fmt.Sprintf("box %d in %d", i, a), ss, want, line)
		}
	}
	for i := range 3 {
		ss := three()
		ss[i].stopUp, ss[i].StopErr = true, rowNoAnswer
		if got := ss[i].StatusAt(rowNow).Alerts; got != AlertsQuiet {
			t.Fatalf("after r the box is %d", got)
		}
		check(fmt.Sprintf("box %d after r", i), ss, other, "")
		ss = three()
		ss[i].Signing, ss[i].Key.Hardware = true, true
		check(fmt.Sprintf("box %d, its key asked for", i), ss, other, "")
	}
	// On so many apps that each one's alerts are read every 75 s, a box whose
	// last answer is 70 s old does not answer by the title's count.
	ss := three()
	ss[2].last = rowNow.Add(-70 * time.Second)
	for _, src := range ss[2].watch.srcs {
		src.every, src.at = 75*time.Second, ss[2].last
	}
	if b := ss[2].StatusAt(rowNow); b.Alerts != AlertsQuiet || boxesAnswer([]BoxStatus{b}).Text() != "0 of 1 boxes answer" {
		t.Fatalf("70 s after its last answer the box is %d, %q", b.Alerts, boxesAnswer([]BoxStatus{b}).Text())
	}
	check("70 s after the last answer", ss, other, "")
	ss = three()
	for _, s := range ss {
		s.watch.srcs = nil
	}
	check("nothing read yet", ss, "asking every box for its alerts…", "")
	ss[1].Engine.stopped = SignedOut
	check("nothing read yet, one box stopped", ss, other, "not all shown: prod signed out · www not all read yet · dev not all read yet")
	ss[0] = alertsBox("dev.example.com", firedAlert("a", "info"))
	if v := allAlerts(ss, 120); v.Empty != nil || len(v.Rows) != 1 || v.NotAllShown.Text() != "not all shown: prod signed out · www not all read yet" {
		t.Errorf("with one row: %+v", v)
	}
}

// TestAllAlertsFrames: frames of the spec, the rows and the headings.
func TestAllAlertsFrames(t *testing.T) {
	t.Parallel()
	const min, hour, day = time.Minute, time.Hour, 24 * time.Hour
	says := func(w string) func(*wire.BoxAlert) { return func(a *wire.BoxAlert) { a.Summary = w } }
	sample := []*Session{
		alertsBox("dev.example.com", firedAlert("queue_depth_high", "warning", firesOn("queue", ""), startedAgo(15*min), says("queue: 4100 jobs waiting for 15m"))),
		alertsBox("prod.example.com",
			firedAlert("deploy_refused", "warning", says("deploy of 4c2d9e7b1a05 refused: the archive holds no index.html")),
			firedAlert("watchdog_throttled", "critical", heldQuiet, firesOn("images", ""), startedAgo(2*hour), says("images: the watchdog spent its restarts")),
			firedAlert("cert_failed", "critical", firesOn("", "wiki.example.com"), startedAgo(day), says("the certificate for wiki.example.com could not be renewed; it expires in 120h0m0s")),
			firedAlert("disk_low", "warning", heldQuiet, firesOn("", "/var/lib/liveswap"), startedAgo(3*hour), says("the filesystem holding /var/lib/liveswap is 91% full"))),
	}
	for _, h := range []string{"shop", "staging", "old", "legacy"} {
		sample = append(sample, alertsBox(h+".example.com"))
	}
	var long []*Session
	for _, h := range allLongHosts {
		s := alertsBox(h)
		if !strings.HasPrefix(h, "dev") {
			s = alertsBox(h,
				firedAlert("watchdog_throttled", "critical", heldQuiet, firesOn("invoice-renderer-worker-europe-primary", ""), startedAgo(318*day)),
				firedAlert("watchdog_backoff", "warning", heldQuiet, firesOn("invoice-renderer-worker-europe-primary", ""), startedAgo(318*day)),
				firedAlert("certificate_expires_soon", "critical", firesOn("", "customer-portal-eu-production.example.com"), startedAgo(-5*min)),
				firedAlert("disk_low", "warning", firesOn("", "/var/lib/liveswap"), func(a *wire.BoxAlert) { a.StartsAt = time.Time{} }))
			for i := range s.BoxAlertsSt.V.Alerts {
				a := &s.BoxAlertsSt.V.Alerts[i]
				a.Summary = a.Name + ": a sentence about it, longer than the window"
			}
		}
		long = append(long, s)
	}
	refused := []*Session{alertsBox("dev.example.com"), alertsBox("prod.example.com", firedAlert("deploy_refused", "warning", firesOn("api", ""), says("deploy of v2 refused: the archive holds no index.html")))}
	refused[1].Engine.stopped = SignedOut
	grants := func(host string, apps ...string) *Session {
		var fires []wire.BoxAlert
		for _, a := range apps {
			fires = append(fires, firedAlert("deploy_refused", "critical", firesOn(a, "")))
		}
		return grantsBox(host, apps, fires...)
	}
	three := []*Session{grants("dev.example.com"), grants("www.example.com", "a00", "a01", "a02")}
	three[1].watch.srcs["a01"].failed = true
	var four []*Session
	for _, h := range hostsOf("dev", "www", "customer-portal-eu-production", "customer-portal-us-production") {
		four = append(four, grants(h, "a00"))
	}
	for _, c := range []struct {
		name  string
		ss    []*Session
		width int
		crumb string
		want  string
	}{
		{"six boxes", sample, 60, "5 alerts · 3 firing · 2 held quiet · worst first", `
   BOX     SEVERITY        ALERT          ON           SINCE
✖  prod    critical        cert_failed    wiki.exa…com 24h
▲  prod    warning         deploy_refused shop         6m
▲  dev     warning         queue_dep…high queue        15m
   prod    critical · held watchdog_…tled images       2h
   prod    warning · held  disk_low       /var/lib…wap 3h
`},
		{"six boxes", sample, 80, "5 alerts · 3 firing · 2 held quiet · worst first", `
   BOX     SEVERITY        ALERT              ON                SINCE
✖  prod    critical        cert_failed        wiki.example.com  24h
▲  prod    warning         deploy_refused     shop              6m
▲  dev     warning         queue_depth_high   queue             15m
   prod    critical · held watchdog_throttled images            2h
   prod    warning · held  disk_low           /var/lib/liveswap 3h
`},
		{"six boxes", sample, 100, "5 alerts · 3 firing · 2 held quiet · worst first", `
   BOX     SEVERITY        ALERT              ON                SINCE SUMMARY
✖  prod    critical        cert_failed        wiki.example.com  24h   the certificate for wiki.exam…
▲  prod    warning         deploy_refused     shop              6m    deploy of 4c2d9e7b1a05 refuse…
▲  dev     warning         queue_depth_high   queue             15m   queue: 4100 jobs waiting for …
   prod    critical · held watchdog_throttled images            2h    images: the watchdog spent it…
   prod    warning · held  disk_low           /var/lib/liveswap 3h    the filesystem holding /var/l…
`},
		{"six boxes", sample, 120, "5 alerts · 3 firing · 2 held quiet · worst first", `
   BOX                 SEVERITY        ALERT              ON                SINCE SUMMARY
✖  prod.example.com    critical        cert_failed        wiki.example.com  24h   the certificate for wiki.example.com …
▲  prod.example.com    warning         deploy_refused     shop              6m    deploy of 4c2d9e7b1a05 refused: the a…
▲  dev.example.com     warning         queue_depth_high   queue             15m   queue: 4100 jobs waiting for 15m
   prod.example.com    critical · held watchdog_throttled images            2h    images: the watchdog spent its restar…
   prod.example.com    warning · held  disk_low           /var/lib/liveswap 3h    the filesystem holding /var/lib/lives…
`},
		{"a refused key", refused, 60, "1 alert · 1 firing · 1 old · worst first", `
   BOX  SEVERITY ALERT          ON  SINCE
▲? prod warning? deploy_refused api 6m
`},
		{"three apps, one read failed", three, 80, "3 alerts · 3 firing · 1 old · worst first", `
   BOX             SEVERITY  ALERT          ON  SINCE SUMMARY
✖  www.example.com critical  deploy_refused a00 6m    s
✖? www.example.com critical? deploy_refused a01 6m    s
✖  www.example.com critical  deploy_refused a02 6m    s
`},
		{"one app on each of four boxes", four, 60, "4 alerts · 4 firing · worst first", `
   BOX                       SEVERITY ALERT        ON  SINCE
✖  dev                       critical deploy_r…sed a00 6m
✖  www                       critical deploy_r…sed a00 6m
✖  customer-portal…roduction critical deploy_r…sed a00 6m
✖  customer-portal…roduction critical deploy_r…sed a00 6m
`},
		{"long names", long, 60, "12 alerts · 6 firing · 6 held quiet · worst first", `
   BOX                SEVERITY        ALERT    ON      SINCE
✖  customer-po…taging critical        certif…n custo…m ahead
✖  customer-po…uction critical        certif…n custo…m ahead
✖  customer-po…uction critical        certif…n custo…m ahead
▲  customer-po…taging warning         disk_low /var/…p ?
▲  customer-po…uction warning         disk_low /var/…p ?
▲  customer-po…uction warning         disk_low /var/…p ?
   customer-po…taging critical · held watchd…d invoi…y 318d
   customer-po…taging warning · held  watchd…f invoi…y 318d
   customer-po…uction critical · held watchd…d invoi…y 318d
   customer-po…uction warning · held  watchd…f invoi…y 318d
   customer-po…uction critical · held watchd…d invoi…y 318d
   customer-po…uction warning · held  watchd…f invoi…y 318d
`},
		{"long names", long, 80, "12 alerts · 6 firing · 6 held quiet · worst first", `
   BOX                           SEVERITY        ALERT        ON           SINCE
✖  customer-portal-eu-staging    critical        certific…oon customer…com ahead
✖  customer-portal-eu-production critical        certific…oon customer…com ahead
✖  customer-portal-us-production critical        certific…oon customer…com ahead
▲  customer-portal-eu-staging    warning         disk_low     /var/lib…wap ?
▲  customer-portal-eu-production warning         disk_low     /var/lib…wap ?
▲  customer-portal-us-production warning         disk_low     /var/lib…wap ?
   customer-portal-eu-staging    critical · held watchdog…led invoice-…ary 318d
   customer-portal-eu-staging    warning · held  watchdog…off invoice-…ary 318d
   customer-portal-eu-production critical · held watchdog…led invoice-…ary 318d
   customer-portal-eu-production warning · held  watchdog…off invoice-…ary 318d
   customer-portal-us-production critical · held watchdog…led invoice-…ary 318d
   customer-portal-us-production warning · held  watchdog…off invoice-…ary 318d
`},
	} {
		v := allAlerts(c.ss, c.width)
		if got := "\n" + drawnApps(v); got != c.want {
			t.Errorf("%s at %d:%s\nwant:%s", c.name, c.width, got, c.want)
		}
		if got := v.Summary.Text(); got != c.crumb {
			t.Errorf("%s at %d: the crumb is %q, want %q", c.name, c.width, got, c.crumb)
		}
	}
	lines := strings.Split(drawnApps(allAlerts(long, 100)), "\n")
	sameLines(t, "long names at 100", lines[:5], []string{
		"   BOX                           SEVERITY        ALERT                    ON                   SINCE",
		"✖  customer-portal-eu-staging    critical        certificate_expires_soon customer-por…ple.com ahead",
		"✖  customer-portal-eu-production critical        certificate_expires_soon customer-por…ple.com ahead",
		"✖  customer-portal-us-production critical        certificate_expires_soon customer-por…ple.com ahead",
		"▲  customer-portal-eu-staging    warning         disk_low                 /var/lib/liveswap    ?",
	})
}
