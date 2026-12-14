package tui

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/smallhoursorg/motel/client/internal/tui/demo"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// toRowOf moves the cursor of all's list in front down to the first row
// whose first cells are cells, failing when no row is.
func (h *harness) toRowOf(cells ...string) {
	h.t.Helper()
	for range 20 {
		f := strings.Fields(cursorText(h))
		if len(f) > 0 && strings.HasPrefix(cells[0], f[0]+".") {
			f[0] = cells[0]
		}
		if len(f) >= len(cells) && slices.Equal(f[:len(cells)], cells) {
			return
		}
		h.within("j")
	}
	h.t.Fatalf("no row of %q:\n%s", cells, h.screen())
}

// TestAllMergedPrint: c and y on a merged row, apps or alerts, are that
// row's box's, and P prints that box's command or answer.
func TestAllMergedPrint(t *testing.T) {
	for _, c := range []struct {
		tab, key, host, says string
	}{
		{"2", "c", demo.DevHost, "--box " + demo.DevHost}, {"2", "c", demo.ProdHost, "--box " + demo.ProdHost},
		{"2", "y", demo.DevHost, "ledger"}, {"2", "y", demo.ProdHost, "billing"},
		{"3", "c", demo.DevHost, "--box " + demo.DevHost}, {"3", "c", demo.ProdHost, "--box " + demo.ProdHost},
		{"3", "y", demo.DevHost, "queue_depth_high"}, {"3", "y", demo.ProdHost, "cert_failed"},
	} {
		h := startBoxes(t, 100, 30, sampleBoxes(2)...)
		h.within(c.tab)
		h.toRowOf(c.host)
		h.within(c.key)
		h.quit('P')
		if !strings.Contains(h.u.Print, c.says) {
			t.Errorf("%s then P on %s's row of tab %s prints %q", c.key, c.host, c.tab, h.u.Print)
		}
	}
}

// TestAllMergedEnter: enter on a merged app's row puts its box in front,
// the tab kept, on that app's screen, as :box then :status would; esc
// goes back to that box's apps, the row of boxes not moved; :all finds
// the merged list as it was left. Enter on a merged alert's row puts its
// box in front on the alerts tab.
func TestAllMergedEnter(t *testing.T) {
	boxes := sampleBoxes(2)
	devListsBlog(boxes[0].fake)
	h := startBoxes(t, 100, 30, boxes...)
	h.within("2")
	h.toRowOf(demo.DevHost, "blog")
	was := cursorText(h)
	h.within(tcell.KeyEnter)
	if h.u.all || h.u.at != 0 || h.tab() != model.ScreenApps || h.top() != (model.View{Screen: model.ScreenApp, App: "blog"}) {
		t.Fatalf("enter on dev's blog: all %v, box %d, tab %v, %+v", h.u.all, h.u.at, h.tab(), h.top())
	}
	if crumb := screenRows(h)[3].text; !strings.HasPrefix(crumb, "apps › blog ") {
		t.Fatalf("enter on dev's blog: the crumb is %q", crumb)
	}
	h.within(tcell.KeyEscape)
	if h.u.all || h.u.at != 0 || h.top() != (model.View{Screen: model.ScreenApps}) {
		t.Fatalf("esc from dev's blog: all %v, box %d, %+v", h.u.all, h.u.at, h.top())
	}
	h.within(":", "all", tcell.KeyEnter)
	if c := cursorText(h); !h.u.all || h.tab() != model.ScreenApps || c != was {
		t.Fatalf(":all: all %v, tab %v, the cursor on %q, was %q", h.u.all, h.tab(), c, was)
	}
	h.within("3")
	h.toRowOf(demo.DevHost)
	h.within(tcell.KeyEnter)
	if h.u.all || h.u.at != 0 || h.tab() != model.ScreenAlerts || h.top() != (model.View{Screen: model.ScreenAlerts}) {
		t.Fatalf("enter on dev's alert: all %v, box %d, tab %v, %+v", h.u.all, h.u.at, h.tab(), h.top())
	}
	// prod's blog, which dev lists too: prod in front, dev asked nothing
	// of an app.
	h.within(":", "all", tcell.KeyEnter, "2", tcell.KeyHome)
	h.toRowOf(demo.ProdHost, "blog")
	from := len(boxes[0].fake.Calls)
	h.within(tcell.KeyEnter)
	if h.u.all || h.u.at != 1 || h.top() != (model.View{Screen: model.ScreenApp, App: "blog"}) {
		t.Fatalf("enter on prod's blog: all %v, box %d, %+v", h.u.all, h.u.at, h.top())
	}
	for _, c := range boxes[0].fake.Calls[from:] {
		if c.Job.App != "" {
			t.Fatalf("dev asked for %v after enter on prod's blog", c.Job)
		}
	}
}

// TestAllMergedResort: the rows re-sorted after the frame the person
// saw and before their key, enter takes the row the cursor was drawn
// on, on the apps and the alerts tabs.
func TestAllMergedResort(t *testing.T) {
	for _, tab := range []string{"2", "3"} {
		a, b := quietBox("a.example.com"), quietBox("b.example.com")
		a.Body("box-alerts.json", boxAlerts(alertRow("zzz", "warning", t0)))
		h := startBoxes(t, 100, 30, testBox{host: "a.example.com", fake: a}, testBox{host: "b.example.com", fake: b})
		h.within(tab)
		if c := cursorText(h); !strings.HasPrefix(c, "a.example.com") {
			t.Fatalf("tab %s: the cursor drawn on %q", tab, c)
		}
		// b's own rows now sort first: a stopped app, a critical alert.
		h.loop(func() {
			s := h.u.boxes[1].S
			s.List = &model.Got[[]string]{V: []string{"aaa"}, Body: []byte(`{"apps":[{"name":"aaa","summary":{"running":false,"current_version":"v1"}}]}`), At: h.now}
			al := h.u.boxes[0].S.BoxAlertsSt.V.Alerts[0]
			al.Name, al.Severity = "aaa", "critical"
			s.BoxAlertsSt.V.Alerts = append(s.BoxAlertsSt.V.Alerts, al)
		})
		h.send(tcell.KeyEnter)
		if h.u.all || h.u.at != 0 {
			t.Fatalf("tab %s: enter on a's row drawn: all %v, box %d", tab, h.u.all, h.u.at)
		}
	}
}

// TestAllTooSmall: under all, with the window too small to lay out, a
// key acts on the tab in front's own row, or on none: never on a row of
// the tab last drawn.
func TestAllTooSmall(t *testing.T) {
	h := startBoxes(t, 100, 30, sampleBoxes(2)...)
	h.toRowOf(demo.DevHost)
	h.within("2")
	h.on(func() { h.scr.(*sizedSim).SetSize(50, 12) })
	h.within("1", tcell.KeyEnter)
	if !h.u.all && h.u.at != 0 {
		t.Fatalf("enter on tab 1, its cursor on dev, the window too small: box %d", h.u.at)
	}
}

// TestAllNotShown: on all's apps and alerts tabs, the page's first line
// counts and names the boxes whose rows are not all shown and why: one
// that cannot be read, whose list's first read failed, or whose alerts
// are not known or still asked for; it is worked out at each frame,
// so it goes once they are known, and a : line's word beside it is in
// the crumb's row, as on any screen. The other tabs have a row a box,
// and no such line.
func TestAllNotShown(t *testing.T) {
	h := startBoxes(t, 100, 30, sampleBoxes(6)...)
	for tab, want := range map[string]string{"1": "", "2": "2 of 6 boxes' apps not all shown: staging refused (401) · old no answer",
		"3": "2 of 6 boxes' alerts not all shown: staging refused (401) · old no answer", "4": "", "5": "", "6": ""} {
		h.within(tab)
		if got := screenRows(h)[4].text; want == "" && strings.Contains(got, "not shown") || want != "" && got != want {
			t.Errorf("tab %s: the page's first line is %q", tab, got)
		}
	}
	h.within("2", ":", "box nosuch", tcell.KeyEnter)
	if rows := screenRows(h); !strings.HasPrefix(rows[3].text, "no box ") || !strings.HasPrefix(rows[4].text, "2 of 6 boxes' apps not all shown") {
		t.Errorf("a : word's answer beside the line: %q, %q", rows[3].text, rows[4].text)
	}

	a, b := quietBox("a.example.com"), quietBox("b.example.com")
	b.Set("box-alerts", &model.Failure{Kind: model.FailThis, Message: "b.example.com answered 409"})
	h = startBoxes(t, 100, 30, testBox{host: "a.example.com", fake: a}, testBox{host: "b.example.com", fake: b})
	h.within("3")
	if got := screenRows(h)[4].text; got != "1 of 2 boxes' alerts not all shown: b alerts not known" {
		t.Fatalf("b's alerts refused: %q", got)
	}
	h.within("2")
	if got := screenRows(h)[4].text; strings.Contains(got, "not shown") {
		t.Fatalf("b's alerts refused, its apps known: %q", got)
	}
	b.Set("box-alerts", nil)
	h.now = h.now.Add(model.AgainAfter)
	h.within("3", tcell.KeyCtrlR)
	if got := screenRows(h)[4].text; strings.Contains(got, "not all shown") {
		t.Fatalf("b's alerts read again: %q", got)
	}

	a, b = quietBox("a.example.com"), quietBox("b.example.com")
	b.Set("box-alerts", context.Canceled)
	b.Set("apps", fiveHundred())
	h = startBoxes(t, 100, 30, testBox{host: "a.example.com", fake: a}, testBox{host: "b.example.com", fake: b})
	for tab, want := range map[string]string{"3": "1 of 2 boxes' alerts not all shown: b asking…", "2": "1 of 2 boxes' apps not all shown: b "} {
		h.within(tab)
		if got := screenRows(h)[4].text; !strings.HasPrefix(got, want) {
			t.Errorf("tab %s, b's alerts not back, its list's first read failed: %q", tab, got)
		}
	}
}

// TestAllNotShownAt60: the line of boxes not all shown is whole at 60
// columns: their count, and their names and why when all fit whole,
// else that each box in front (←→) says why; and dev's does.
func TestAllNotShownAt60(t *testing.T) {
	for w, want := range map[int]string{
		60:  "3 of 6 boxes' alerts not all shown: ←→ to each says why",
		100: "3 of 6 boxes' alerts not all shown: dev no monitor · staging refused (401) · old no answer",
	} {
		boxes := sampleBoxes(6)
		boxes[0].fake.Body("box-alerts.json", `{"monitor":"off","alerts":[],"silences":[]}`)
		h := startBoxes(t, w, 16, boxes...)
		h.within("3")
		if got := screenRows(h)[4].text; got != want {
			t.Errorf("at %d columns: %q", w, got)
		}
		h.within(tcell.KeyRight)
		if s := h.screen(); !strings.Contains(s, "this box raises no alerts") {
			t.Errorf("at %d columns, dev in front does not say it has no monitor:\n%s", w, s)
		}
	}
}

// TestAllMergedFilter: / on all's merged apps keeps every box's rows
// whose names hold it, so an app on two boxes is two rows together; the
// crumb's row says the filter while it holds; esc on it clears it.
func TestAllMergedFilter(t *testing.T) {
	boxes := sampleBoxes(2)
	devListsBlog(boxes[0].fake)
	h := startBoxes(t, 100, 30, boxes...)
	h.within("2", "/", "blog", tcell.KeyEnter)
	rows := screenRows(h)
	cells := func(y, n int) string { f := strings.Fields(rows[y].text); return strings.Join(f[:min(n, len(f))], " ") }
	if !strings.Contains(rows[3].text, "/blog · 2 boxes") || cells(5, 3) != "? "+demo.ProdHost+" blog" ||
		cells(6, 2) != demo.DevHost+" blog" || cells(7, 1) != "" {
		t.Fatalf("/blog:\n%s", h.screen())
	}
	h.within("/", tcell.KeyEscape)
	if rows := screenRows(h); strings.Contains(rows[3].text, "/blog") || !strings.Contains(rows[5].text, "billing") {
		t.Fatalf("/ then esc:\n%s", h.screen())
	}
}

// TestAllMergedEmpty: a merged list with no row (no alert on any box)
// takes the keys that move or act on a row and does nothing: none
// freezes, none puts a box in front or opens an overlay.
func TestAllMergedEmpty(t *testing.T) {
	h := startBoxes(t, 100, 30, testBox{host: "a.example.com", fake: quietBox("a.example.com")}, testBox{host: "b.example.com", fake: quietBox("b.example.com")})
	h.within("3")
	for _, k := range []any{"j", "k", tcell.KeyDown, tcell.KeyUp, tcell.KeyPgDn, tcell.KeyPgUp, tcell.KeyEnd, tcell.KeyHome, tcell.KeyEnter, "c", "y"} {
		h.within(k)
		if !h.u.all || h.u.overlay != 0 || cursorText(h) != "" {
			t.Fatalf("%v on an empty list: all %v, overlay %d, the cursor on %q", k, h.u.all, h.u.overlay, cursorText(h))
		}
	}
}

// TestAllOverlayKeepsItsGoneRow: c opened on a merged alert's row stays
// that box's when the alert ends under it, the cursor then drawn on the
// first row, another box's, and so does y pressed over it; P prints
// what that box answered.
func TestAllOverlayKeepsItsGoneRow(t *testing.T) {
	boxes := sampleBoxes(2)
	h := startBoxes(t, 100, 30, boxes...)
	h.within("3")
	h.toRowOf(demo.DevHost, "warning", "queue_depth_high")
	h.within("c")
	boxes[0].fake.Body("box-alerts.json", boxAlerts())
	h.now = h.now.Add(model.PausedWatchEvery)
	h.within()
	if title := screenRows(h)[4].text; !strings.Contains(title, "command · "+demo.DevHost) {
		t.Fatalf("dev's alert ended under c's overlay: %q", title)
	}
	h.within("y")
	if title := screenRows(h)[4].text; !strings.Contains(title, demo.DevHost+"'s answer") {
		t.Fatalf("y over c's overlay, its row gone: %q", title)
	}
	h.quit('P')
	if !strings.Contains(h.u.Print, `"alerts":[]`) {
		t.Fatalf("P prints %q, not dev's answer", h.u.Print)
	}
}

// TestAllAlertsInPart: a box whose merged alerts may not be all that
// fires there keeps its rows, and the page's first line counts it and
// names it and why, beside a box not shown: its watch's read failed
// after an answer, or it has no monitor.
func TestAllAlertsInPart(t *testing.T) {
	a, b := quietBox("a.example.com"), quietBox("b.example.com")
	a.Body("box-alerts.json", boxAlerts(alertRow("disk_full", "critical", t0)))
	b.Body("box-alerts.json", `{"monitor":"off","alerts":[],"silences":[]}`)
	h := startBoxes(t, 100, 30, testBox{host: "a.example.com", fake: a}, testBox{host: "b.example.com", fake: b})
	h.within("3")
	if got := screenRows(h)[4].text; got != "1 of 2 boxes' alerts not all shown: b no monitor" {
		t.Fatalf("b has no monitor: %q", got)
	}
	a.Set("box-alerts", fiveHundred())
	h.watchNext()
	h.within()
	rows := screenRows(h)
	if got := rows[4].text; !strings.HasPrefix(got, "2 of 2 boxes' alerts not all shown: a ✖ 1 firing as of ") || !strings.HasSuffix(got, " · b no monitor") {
		t.Fatalf("a's watch read failed: %q", got)
	}
	if !strings.Contains(rows[6].text, "disk_full") {
		t.Fatalf("a's alert kept:\n%s", h.screen())
	}

	a, b = quietBox("a.example.com"), quietBox("b.example.com")
	a.Body("box-alerts.json", `{"monitor":"off","alerts":[],"silences":[]}`)
	b.Set("whoami", &model.Failure{Kind: model.FailSignedOut, Message: "b.example.com did not accept your key"})
	h = startBoxes(t, 100, 30, testBox{host: "a.example.com", fake: a}, testBox{host: "b.example.com", fake: b})
	h.within("3")
	if got := screenRows(h)[4].text; !strings.HasPrefix(got, "2 of 2 boxes' alerts not all shown: a no monitor · b ") {
		t.Fatalf("b not shown, a in part: %q", got)
	}
}

// TestAllMergedListStale: names that cut alike show longer on the
// merged apps, and a box's apps say stale while its list's read fails.
func TestAllMergedListStale(t *testing.T) {
	a, b := quietBox("a.example.com"), quietBox("b.example.com")
	sum := `"summary":{"phase":"idle","running":true,"current_version":"7c1e55d0a913","watchdog":"watching"}`
	a.Body("apps.json", `{"apps":[{"name":"billing-reports-eu-backend",`+sum+`},{"name":"billing-reports-us-backend",`+sum+`}]}`)
	h := startBoxes(t, 100, 30, testBox{host: "a.example.com", fake: a}, testBox{host: "b.example.com", fake: b})
	h.within("2")
	if n1, n2 := strings.Fields(screenRows(h)[6].text)[1], strings.Fields(screenRows(h)[7].text)[1]; n1 == n2 {
		t.Fatalf("names that cut alike:\n%s", h.screen())
	}
	b.Set("apps", fiveHundred())
	h.now = h.now.Add(model.AppsEvery)
	h.within()
	h.within()
	for _, r := range screenRows(h)[6:10] {
		if f := strings.Fields(r.text); len(f) > 3 && f[0] == "b.example.com" != strings.Contains(r.text, "running · stale") {
			t.Fatalf("b's list read failed:\n%s", h.screen())
		}
	}
}

// TestAllMergedSinceAhead: an alert whose start is after the client's
// clock (the box's clock ahead) says so in SINCE, as the box's own
// alerts screen does, not that it began just now.
func TestAllMergedSinceAhead(t *testing.T) {
	a, b := quietBox("a.example.com"), quietBox("b.example.com")
	a.Body("box-alerts.json", boxAlerts(alertRow("disk_full", "critical", t0.Add(5*time.Minute))))
	h := startBoxes(t, 100, 30, testBox{host: "a.example.com", fake: a}, testBox{host: "b.example.com", fake: b})
	h.within("3")
	h.toRowOf("a.example.com", "critical", "disk_full")
	if c := cursorText(h); !strings.Contains(c, " from now ") {
		t.Fatalf("an alert starting after the client's clock: %q", c)
	}
}

// TestAllMergedSinceWhole: at 60 columns, two long box names and a held
// alert with long names, ON and ALERT give way so that SINCE says it is
// held, whole.
func TestAllMergedSinceWhole(t *testing.T) {
	var boxes []testBox
	for _, host := range []string{"billing-reports-eu-west-1.example.com", "billing-reports-eu-east-1.example.com"} {
		f := quietBox(host)
		f.Body("box-alerts.json", boxAlerts(`{"name":"filesystem_almost_full","severity":"critical","summary":"s","state":"suppressed","instance":"node-exporter-primary","starts_at":"2026-01-01T00:00:00Z"}`))
		boxes = append(boxes, testBox{host: host, fake: f})
	}
	h := startBoxes(t, 60, 16, boxes...)
	h.within("3")
	n := 0
	for _, r := range screenRows(h) {
		if strings.Contains(r.text, " critical ") {
			if n++; !strings.HasSuffix(r.text, " · held") {
				t.Fatalf("a held alert's SINCE at 60 columns:\n%s", h.screen())
			}
		}
	}
	if n != 2 {
		t.Fatalf("%d rows of the held alerts:\n%s", n, h.screen())
	}
}

// TestAllMergedOverlayBoxGoesDown: y open on a merged alert's row of a
// person who may view apps alone, its box then refusing the key, says
// the box's state as its row would, not the sentence of a box that
// answers.
func TestAllMergedOverlayBoxGoesDown(t *testing.T) {
	boxes := appViewers()
	a := boxes[0].fake
	a.Body("alerts/blog.json", boxAlerts(`{"name":"AppDown","severity":"critical","summary":"s","state":"active","app":"blog","starts_at":"2026-01-01T00:00:00Z"}`))
	h := startBoxes(t, 100, 30, boxes...)
	h.within("3")
	h.now = h.now.Add(time.Minute)
	h.within("y")
	if s := h.screen(); !strings.Contains(s, "║not yours to see: the box's own alerts") {
		t.Fatalf("y on a's row, a up:\n%s", s)
	}
	a.Set("apps", &model.Failure{Kind: model.FailSignedOut, Message: "a.example.com did not accept your key"})
	for at := h.now; h.now.Sub(at) <= 2*time.Minute && h.u.boxes[0].S.Engine.Stopped() == model.Running; {
		h.now = h.now.Add(15 * time.Second)
		h.within()
	}
	if s := h.screen(); !strings.Contains(s, "║refused (401)") || strings.Contains(s, "each app's are on its screen") {
		t.Errorf("y open on a's row, a then refused:\n%s", s)
	}
}

// TestAllMergedSinceLongNames: on tab 3 at 60 columns ON, then ALERT,
// give way to a held alert's SINCE, each down to exactly its head's
// width: with box names that shorten to 25 cells, an app that fits
// under ON stays whole and SINCE ends "· held"; with names that
// shorten to 36, BOX stays whole and SINCE is cut; and two boxes whose
// names share a long start keep rows that differ.
func TestAllMergedSinceLongNames(t *testing.T) {
	rows := func(w int, hosts []string, alert, app string) []string {
		var boxes []testBox
		for _, host := range hosts {
			f := quietBox(host)
			f.Body("box-alerts.json", boxAlerts(`{"name":"`+alert+`","severity":"critical","summary":"s","state":"suppressed","app":"`+app+`","starts_at":"2026-01-01T00:00:00Z"}`))
			boxes = append(boxes, testBox{host: host, fake: f})
		}
		h := startBoxes(t, w, 16, boxes...)
		h.within("3")
		var out []string
		for _, r := range screenRows(h) {
			if strings.Contains(r.text, " critical ") {
				out = append(out, r.text)
			}
		}
		if len(out) != 2 {
			t.Fatalf("at %d columns, %s: %d rows of the held alerts:\n%s", w, hosts[0], len(out), h.screen())
		}
		h.u.App.Stop()
		return out
	}
	for _, w := range []int{60, 80} {
		for _, r := range rows(w, []string{"billing-reports-eu-west-1.example.com", "billing-reports-eu-east-1.example.com"}, "filesystem_almost_full_on_the_root_volume", "bl") {
			if !strings.HasSuffix(r, " · held") || !strings.Contains(r, " bl ") {
				t.Errorf("at %d columns, 25-cell names: %q", w, r)
			}
		}
	}
	for _, r := range rows(60, []string{"billing-reports-eu-west-1-production.example.com", "billing-reports-eu-east-1-production.example.com"}, "filesystem_almost_full", "blog") {
		if !strings.Contains(r, "-production critical file… b… ") || strings.HasSuffix(r, " · held") {
			t.Errorf("at 60 columns, 36-cell names, ALERT and ON at their heads' width: %q", r)
		}
	}
	if r := rows(60, []string{"customer-portal-production-eu1.example.com", "customer-portal-production-eu2.example.com"}, "disk_full", "blog"); r[0] == r[1] {
		t.Errorf("two boxes' rows read the same: %q", r[0])
	}
}

// TestAllBoxesReleaseWhole: the 32-cell cap on a middle column is the
// merged tabs' alone, so tab 1's RELEASE in a wide window is whole.
func TestAllBoxesReleaseWhole(t *testing.T) {
	const release = "v0.8.3-rc.1+build.20261214.abcdef0123456789"
	a := quietBox("a.example.com")
	a.Body("whoami.json", strings.Replace(whoamiOf("a.example.com", `{"role":"viewer","scope":"box"}`), `"v0.7.0"`, `"`+release+`"`, 1))
	h := startBoxes(t, 200, 16, testBox{host: "a.example.com", fake: a}, testBox{host: "b.example.com", fake: quietBox("b.example.com")})
	if s := h.screen(); !strings.Contains(s, " "+release+" ") {
		t.Errorf("at 200 columns, a's RELEASE:\n%s", s)
	}
}

// TestAllMergedCut32: on tabs 2 and 3 a column but BOX and the last is
// cut to 32 cells in a wide window, so LAST DEPLOY leaves AGE in view
// and ALERT and ON leave SUMMARY.
func TestAllMergedCut32(t *testing.T) {
	const phase, alert, app = "health_check_of_the_new_version_past_its_window", "a_very_long_alert_name_past_thirty_two_cells", "an-app-name-that-is-past-thirty-two-cells"
	a := quietBox("a.example.com")
	a.Body("apps.json", `{"apps":[{"name":"shop","summary":{"phase":"idle","running":true,"current_version":"7c1e55d0a913","watchdog":"watching","newest_deploy":{"version":"4c2d9e7b1a05","status":"failed","phase":"`+phase+`"}}}]}`)
	a.Body("box-alerts.json", boxAlerts(`{"name":"`+alert+`","severity":"warning","summary":"a summary","state":"active","app":"`+app+`","starts_at":"2026-01-01T00:00:00Z"}`))
	for _, w := range []int{100, 200} {
		h := startBoxes(t, w, 16, testBox{host: "a.example.com", fake: a}, testBox{host: "b.example.com", fake: quietBox("b.example.com")})
		h.within("2")
		if s := h.screen(); strings.Contains(s, phase) || !strings.Contains(s, "failed    -    health_check_of_… ") || !strings.Contains(s, " AGE") {
			t.Errorf("tab 2 at %d columns, LAST DEPLOY not cut to 32 cells:\n%s", w, s)
		}
		h.within("3")
		if s := h.screen(); strings.Contains(s, alert) || strings.Contains(s, app) || !strings.Contains(s, "a_very_long_alert_name_past_thi… an-app-name-that-is-past-thirty… ") || !strings.Contains(s, "a summary") {
			t.Errorf("tab 3 at %d columns, ALERT and ON not cut to 32 cells:\n%s", w, s)
		}
		h.u.App.Stop()
	}
}
