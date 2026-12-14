package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/smallhoursorg/motel/client/internal/tui/demo"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// TestAllOpensUnread: a run of several boxes asks none of them anything
// before the screen opens, and opens on the boxes list.
func TestAllOpensUnread(t *testing.T) {
	boxes := sampleBoxes(3)
	o := Options{Session: &model.Session{Host: boxes[0].host, Engine: model.NewEngine(t0), Now: func() time.Time { return t0 }}, Client: boxes[0].fake, Clock: fixedClock{&t0}}
	for _, b := range boxes[1:] {
		o.More = append(o.More, Box{Session: &model.Session{Host: b.host, Engine: model.NewEngine(t0), Now: func() time.Time { return t0 }}, Client: b.fake})
	}
	if v := Prime(context.Background(), o); v != (model.View{Screen: model.ScreenBox}) {
		t.Errorf("Prime opens on %v", v)
	}
	for _, b := range boxes {
		if len(b.fake.Calls) != 0 {
			t.Errorf("%s was asked %v before the screen opened", b.host, b.fake.Calls)
		}
	}
}

// allRates is each box's reads, by kind, over a simulated hour of a run
// of n boxes with all's tab in front, a person at the keys or away; for
// n of 1, the box alone on that tab's own screen.
func allRates(t *testing.T, n int, tab string, away bool) []map[model.Kind]int {
	var boxes []testBox
	for i := range n {
		host := fmt.Sprintf("box%d.example.com", i)
		f := quietBox(host)
		boxes = append(boxes, testBox{host: host, fake: f})
	}
	var h *harness
	if n == 1 {
		h = start(t, 100, 30, func(f *demo.Fake) { quietOn(f, boxes[0].host) }, func(s *model.Session) { s.Host = boxes[0].host })
		boxes[0].fake = h.fake
	} else {
		h = startBoxes(t, 100, 30, boxes...)
	}
	h.within(tab)
	from := make([]int, n)
	for i, b := range boxes {
		from[i] = len(b.fake.Calls)
	}
	for sec := 1; sec <= 3600; sec++ {
		h.now = t0.Add(time.Duration(sec) * time.Second)
		if sec%60 == 0 && !away {
			for _, b := range h.u.boxes {
				b.S.Engine.Touch(h.now)
			}
		}
		h.pumpUnseen()
	}
	var out []map[model.Kind]int
	for i, b := range boxes {
		kinds := map[model.Kind]int{}
		for _, c := range b.fake.Calls[from[i]:] {
			kinds[c.Job.Kind]++
		}
		out = append(out, kinds)
	}
	if n > 1 && tab == "1" {
		// Box 0 to the front from all a second after its alerts were read
		// at the back's pace: the next read is due at the front's.
		readAt(h, boxes[0].fake, model.Job{Kind: model.KBoxAlerts})
		if waited := after(h, boxes[0].fake, []model.Job{{Kind: model.KBoxAlerts}}, tcell.KeyRight)[0]; waited >= model.WatchEvery {
			t.Errorf("away %v, %d boxes: box 0, brought to the front from all, read its alerts %s later", away, n, waited)
		}
	}
	return out
}

// TestAllReadRates measures every box's reads over a simulated hour
// under all, on each tab, with a person at the keys and away: each box
// reads what a box at the back reads (whoami every MeAlways, its list
// every AppsEvery, its alerts) and nothing more, its alerts as often as
// one box alone, at the keys and away; but on tab 4 its backups and on
// tab 5 its rules, each as often as one box alone reads them on that
// tab, a person at the keys; away, neither.
// A box that may not view the box's backups or rules reads neither.
// Brought to the front from all, a box reads its alerts at the front's
// pace at once.
func TestAllReadRates(t *testing.T) {
	extra := map[string]model.Kind{"4": model.KBackups, "5": model.KBoxRules}
	var table []string
	for _, away := range []bool{false, true} {
		for _, tab := range []string{"1", "2", "3", "4", "5", "6"} {
			alone := allRates(t, 1, tab, away)[0]
			for _, n := range []int{2, 6} {
				for i, kinds := range allRates(t, n, tab, away) {
					if i == 0 {
						table = append(table, fmt.Sprintf("away %-5v tab %s, %d boxes: each box %v; one box alone on the tab %v", away, tab, n, kinds, alone))
					}
					k, ok := extra[tab]
					want := 3
					if ok && kinds[k] > 0 {
						want = 4
					}
					if len(kinds) > want || kinds[model.KWhoAmI] > 13 || kinds[model.KApps] < 59 || kinds[model.KApps] > 61 || kinds[model.KBoxAlerts] < alone[model.KBoxAlerts]-1 || kinds[model.KBoxAlerts] > alone[model.KBoxAlerts]+1 {
						t.Errorf("away %v, tab %s, %d boxes: box %d read %v in the hour", away, tab, n, i, kinds)
					}
					if ok && (kinds[k] < alone[k]-1 || kinds[k] > alone[k]+1 || !away && kinds[k] == 0) {
						t.Errorf("away %v, tab %s, %d boxes: box %d read %d of kind %d in the hour; one box alone on the tab, %d", away, tab, n, i, kinds[k], k, alone[k])
					}
				}
			}
		}
	}
	for _, l := range table {
		t.Log(l)
	}

	// A person who may not view the box's backups or rules: its row says
	// so, and it is never asked for them.
	boxes := []testBox{{host: "a.example.com", fake: quietBox("a.example.com")}, {host: "b.example.com", fake: quietBox("b.example.com")}}
	boxes[1].fake.Body("whoami.json", whoamiOf("b.example.com", `{"role":"viewer","scope":"app:blog"}`))
	h := startBoxes(t, 100, 30, boxes...)
	for _, tab := range []string{"4", "5"} {
		h.within(tab)
		for range 10 {
			h.now = h.now.Add(time.Minute)
			h.within()
		}
		if s := h.screen(); !strings.Contains(s, "not yours to see: for a viewer of the box") {
			t.Errorf("tab %s, b not a viewer of the box:\n%s", tab, s)
		}
	}
	for _, c := range boxes[1].fake.Calls {
		if c.Job.Kind == model.KBackups || c.Job.Kind == model.KBoxRules {
			t.Errorf("b, not a viewer of the box, was asked for %v", c.Job)
		}
	}
}

// readAt is the clock moved on to f's next read j, and a second after.
func readAt(h *harness, f *demo.Fake, j model.Job) {
	for was := reads(f, j); reads(f, j) == was; {
		h.now = h.now.Add(time.Second)
		h.pumpUnseen()
	}
	h.now = h.now.Add(time.Second)
}

// after runs keys at now, and is how long after it each of f's reads js
// is first made, the clock moved on PausedWatchEvery: that and a second
// for one not made.
func after(h *harness, f *demo.Fake, js []model.Job, keys ...any) []time.Duration {
	from, at := len(f.Calls), h.now
	h.within(keys...)
	for h.now.Sub(at) < model.PausedWatchEvery {
		h.now = h.now.Add(time.Second)
		h.pumpUnseen()
	}
	out := make([]time.Duration, len(js))
	for i, j := range js {
		out[i] = model.PausedWatchEvery + time.Second
		if k := slices.IndexFunc(f.Calls[from:], func(c demo.Call) bool { return c.Job == j }); k >= 0 {
			out[i] = f.Calls[from+k].At.Sub(at)
		}
	}
	return out
}

// reads is f's reads j.
func reads(f *demo.Fake, j model.Job) int {
	return len(slices.DeleteFunc(slices.Clone(f.Calls), func(c demo.Call) bool { return c.Job != j }))
}

// appViewers are two quiet boxes, a and b, each listing apps (blog and
// docs by default), on which the person may view those apps alone: the
// watch reads each app's alerts.
func appViewers(apps ...string) []testBox {
	if len(apps) == 0 {
		apps = []string{"blog", "docs"}
	}
	var list, grants []string
	for _, a := range apps {
		list = append(list, `{"name":"`+a+`"}`)
		grants = append(grants, `{"role":"viewer","scope":"app:`+a+`"}`)
	}
	var boxes []testBox
	for _, host := range []string{"a.example.com", "b.example.com"} {
		f := quietBox(host)
		f.Body("apps.json", `{"apps":[`+strings.Join(list, ",")+`]}`)
		f.Body("whoami.json", whoamiOf(host, strings.Join(grants, ",")))
		for _, a := range apps {
			f.Body("alerts/"+a+".json", `{"monitor":"on","alerts":[]}`)
		}
		boxes = append(boxes, testBox{host: host, fake: f})
	}
	return boxes
}

// TestAllAppAlertsPace: a person who may view apps alone on each box
// reads, under all, each box's apps' alerts at the front's pace, as the
// box's alerts are, not a paused run's.
func TestAllAppAlertsPace(t *testing.T) {
	boxes := appViewers()
	h := startBoxes(t, 100, 30, boxes...)
	span := model.Idle - time.Minute
	for at := h.now; h.now.Sub(at) < span; {
		h.now = h.now.Add(time.Second)
		h.pumpUnseen()
	}
	least := int(span/model.AppWatchEvery) - 2
	for _, b := range boxes {
		for _, app := range []string{"blog", "docs"} {
			if n := reads(b.fake, model.Job{Kind: model.KAlerts, App: app}); n < least {
				t.Errorf("%s read %s's alerts %d times in %s under all; at the front's pace, %d or more", b.host, app, n, span, least)
			}
		}
	}
}

// TestAllAlertsAtOnce: the watch's reads of a box at the back, read at
// the back's pace, are read at the front's at once when the run comes
// to all, and when a key ends a pause under all: the box's alerts for a
// viewer of the box, within WatchEvery, and every app's for a person
// who may view apps alone, within AppWatchEvery, each at its place in
// the cycle, not every one at once.
func TestAllAlertsAtOnce(t *testing.T) {
	var apps []model.Job
	for _, a := range []string{"blog", "docs", "shop", "wiki"} {
		apps = append(apps, model.Job{Kind: model.KAlerts, App: a})
	}
	for _, c := range []struct {
		boxes  []testBox
		js     []model.Job
		within time.Duration
	}{
		{[]testBox{{host: "a.example.com", fake: quietBox("a.example.com")}, {host: "b.example.com", fake: quietBox("b.example.com")}}, []model.Job{{Kind: model.KBoxAlerts}}, model.WatchEvery - time.Second},
		{appViewers("blog", "docs", "shop", "wiki"), apps, model.AppWatchEvery},
	} {
		check := func(when string, ds []time.Duration) {
			t.Helper()
			if slices.Max(ds) > c.within || len(ds) > 1 && slices.Max(ds)-slices.Min(ds) < c.within/4 {
				t.Errorf("b, %s, read %v after %v", when, c.js, ds)
			}
		}
		b := c.boxes[1].fake
		h := startBoxes(t, 100, 30, c.boxes...).first()
		for range 3 {
			readAt(h, b, c.js[0])
		}
		check("the run come to all", after(h, b, c.js, tcell.KeyLeft))
		if !h.u.all {
			t.Fatal("← did not come to all")
		}
		for at := h.now; h.now.Sub(at) < model.Idle+3*model.PausedWatchEvery; {
			h.now = h.now.Add(time.Second)
			h.pumpUnseen()
		}
		readAt(h, b, c.js[0])
		check("a key after a pause under all", after(h, b, c.js, "2"))
	}
}

// TestAllLeavesTabReads: all's backups tab, then prod in front, as dev's
// backups come due: dev, at the back, is not asked for them, then or
// after.
func TestAllLeavesTabReads(t *testing.T) {
	boxes := sampleBoxes(2)
	h := startBoxes(t, 100, 30, boxes...)
	h.within("4")
	// Its backups alone due: read first, before an answer of another
	// read could close them.
	h.now = h.now.Add(model.BoxEvery + time.Second)
	from := len(boxes[0].fake.Calls)
	h.within(":", "box prod", tcell.KeyEnter)
	for range 10 {
		h.now = h.now.Add(time.Minute)
		h.within()
	}
	for _, c := range boxes[0].fake.Calls[from:] {
		if c.Job.Kind == model.KBackups {
			t.Fatalf("dev, at the back with prod in front, was asked for its backups at %s", c.At)
		}
	}
}

// cursorText is the row the list's cursor is on under all, from its
// third cell: the box's name first.
func cursorText(h *harness) string {
	var out string
	h.loop(func() {
		w, hgt := h.scr.Size()
		for y := 4; y < hgt; y++ {
			if _, st, _ := h.scr.Get(2, y); attrOf(st)&tcell.AttrReverse != 0 {
				out = cellRow(h.scr, y, 2, w).text
			}
		}
	})
	return out
}

// TestAllCursorFollowsTheBox: each of all's tabs keeps its own cursor;
// one moved stays on its box when the order changes under it, one never
// moved stays on the first row, the worst box; and a key moving the
// cursor before a frame shows a change of order moves it from the row
// drawn.
func TestAllCursorFollowsTheBox(t *testing.T) {
	a, b := quietBox("a.example.com"), quietBox("b.example.com")
	h := startBoxes(t, 100, 30, testBox{host: "a.example.com", fake: a}, testBox{host: "b.example.com", fake: b})
	h.within("j")
	if c := cursorText(h); !strings.HasPrefix(c, "b.example.com") {
		t.Fatalf("j on tab 1: the cursor is on %q", c)
	}
	h.within("2")
	if c := cursorText(h); !strings.HasPrefix(c, "a.example.com") {
		t.Fatalf("tab 2, its cursor not moved: on %q", c)
	}
	h.within("1")
	if c := cursorText(h); !strings.HasPrefix(c, "b.example.com") {
		t.Fatalf("back on tab 1: the cursor is on %q", c)
	}
	// b breaks: it comes first, and the cursor stays on b.
	b.Body("box-alerts.json", boxAlerts(alertRow("disk_full", "critical", h.now)))
	h.now = h.now.Add(model.PausedWatchEvery)
	h.within()
	if c, first := cursorText(h), screenRows(h)[5].text; !strings.HasPrefix(c, "b.example.com") || !strings.Contains(first, "b.example.com") {
		t.Fatalf("b broken: the first row is %q, the cursor on %q", first, c)
	}
	h.within(tcell.KeyEnter)
	if h.u.all || h.u.at != 1 || h.tab() != model.ScreenBox {
		t.Fatalf("enter on b's row: all %v, box %d, tab %v", h.u.all, h.u.at, h.tab())
	}
	h.within(":", "all", tcell.KeyEnter, "2")
	if c := cursorText(h); !strings.HasPrefix(c, "b.example.com") {
		t.Fatalf("tab 2, its cursor not moved, b first: on %q", c)
	}
	// a's list breaks, with no frame drawn: a comes first in
	// the order, but j moves from b, the first row drawn, to a.
	h.loop(func() {
		h.u.boxes[0].S.List = &model.Got[[]string]{V: []string{"x"}, Body: []byte(`{"apps":[{"name":"x","summary":{"running":false,"current_version":"v1"}}]}`), At: h.now}
	})
	h.send("j")
	var sel *box
	h.loop(func() { sel = h.u.here().sel })
	if sel != h.u.boxes[0] {
		t.Fatalf("j from b's row drawn first: the cursor's box is %v, not a", sel.S.Host)
	}
}

// TestAllPrint: P with c open under all prints the command of the box
// of the cursor's row: prod's, the first row, not the run's first box.
func TestAllPrint(t *testing.T) {
	h := startBoxes(t, 100, 30, sampleBoxes(2)...)
	h.within("c")
	h.quit('P')
	if h.u.Print != "motel apps --box "+demo.ProdHost+"\n" {
		t.Fatalf("P leaves %q", h.u.Print)
	}
}

// TestAllEnterOnAShutBox: enter on the row of a box whose box screen
// the person may not view puts it in front on its apps, and says why.
func TestAllEnterOnAShutBox(t *testing.T) {
	h := startBoxes(t, 100, 30, sampleBoxes(3)...)
	h.within("j", "j")
	if c := cursorText(h); !strings.HasPrefix(c, demo.ShopHost) {
		t.Fatalf("the cursor is on %q, not shop", c)
	}
	h.within(tcell.KeyEnter)
	var says string
	h.loop(func() { says = h.u.shutSays(model.ScreenBox).Text() })
	if crumb := screenRows(h)[3].text; h.u.all || h.u.at != 2 || h.tab() != model.ScreenApps || !strings.Contains(crumb, says) {
		t.Fatalf("enter on shop: all %v, box %d, tab %v, %q", h.u.all, h.u.at, h.tab(), crumb)
	}
}

// TestAllWords: under all, every : word of one box's view, an app's on
// one box, on two or on none, or the box's metrics, says one sentence,
// whole at 60 columns, and nothing moves or is read; nor are app names
// offered. On a box, the word opens its view.
func TestAllWords(t *testing.T) {
	boxes := sampleBoxes(2)
	h := startBoxes(t, 60, 16, boxes...)
	from := [2]int{len(boxes[0].fake.Calls), len(boxes[1].fake.Calls)}
	for _, w := range []string{"status ledger", "app blog", "deploys ledger v0.8.2", "logs blog", "rules billing", "metrics ledger 24h", "status nosuch", "status", "metrics"} {
		h.within(":", w, tcell.KeyEnter)
		if crumb := screenRows(h)[3].text; crumb != "←→ to one box first: this view is one box's" || !h.u.all || len(h.u.stack()) != 1 || h.tab() != model.ScreenBox {
			t.Errorf(":%s under all: %q, all %v, %v on tab %v", w, crumb, h.u.all, h.u.stack(), h.tab())
		}
	}
	for i, b := range boxes {
		for _, c := range b.fake.Calls[from[i]:] {
			if c.Job.App != "" {
				t.Errorf("%s was asked for %v under all", b.host, c.Job)
			}
		}
	}
	h.loop(func() {
		if got := h.u.complete("s"); slices.ContainsFunc(got, func(c string) bool { return strings.HasPrefix(c, "status ") }) {
			t.Errorf("under all, s completes to %q", got)
		}
	})
	h.within(tcell.KeyRight, ":", "status ledger", tcell.KeyEnter)
	if rows := screenRows(h); h.u.all || h.top() != (model.View{Screen: model.ScreenApp, App: "ledger"}) || !strings.Contains(rows[0].text, demo.DevHost) {
		t.Errorf(":status ledger on dev: all %v, %v, title %q", h.u.all, h.top(), rows[0].text)
	}
	// :all and :boxes take no word in a run of several boxes either, on
	// a box or under all: one more moves nothing, and is said.
	for _, all := range []bool{false, true} {
		for _, w := range [][2]string{{"all", "prod"}, {"boxes", "x"}} {
			top, tab := h.top(), h.tab()
			h.within(":", w[0]+" "+w[1], tcell.KeyEnter)
			if s := h.screen(); !strings.Contains(s, `one word too many: "`+w[1]+`" is more than :`+w[0]+` takes`) || h.u.all != all || h.top() != top || h.tab() != tab {
				t.Errorf(":%s %s, under all %v: all %v, %v on tab %v\n%s", w[0], w[1], all, h.u.all, h.top(), h.tab(), s)
			}
		}
		h.within(tcell.KeyEscape, ":", "all", tcell.KeyEnter)
	}

	one := start(t, 100, 30, nil)
	for _, w := range []string{"all", "boxes"} {
		one.within(":", w, tcell.KeyEnter)
		if crumb := screenRows(one)[2].text; crumb != `? lists the : views; no command "`+w+`" here` {
			t.Errorf(":%s in a run of one box: %q", w, crumb)
		}
	}
}

// TestAllAskAgain: ctrl-r under all asks every box again for what its
// row on the tab in front shows.
func TestAllAskAgain(t *testing.T) {
	boxes := sampleBoxes(3)
	h := startBoxes(t, 100, 30, boxes...)
	h.within("4")
	h.now = h.now.Add(model.AgainAfter)
	h.within()
	from := make([]int, len(boxes))
	for i, b := range boxes {
		from[i] = len(b.fake.Calls)
	}
	h.within(tcell.KeyCtrlR)
	for i, b := range boxes[:2] {
		var asked []model.Kind
		for _, c := range b.fake.Calls[from[i]:] {
			asked = append(asked, c.Job.Kind)
		}
		if !slices.Contains(asked, model.KBackups) {
			t.Errorf("ctrl-r on all's backups tab: %s was asked %v", b.host, asked)
		}
	}
}

// TestAllPrintsTheRowDrawn: with the cursor not moved, P prints the box
// of the first row drawn, though the ranks moved since that frame.
func TestAllPrintsTheRowDrawn(t *testing.T) {
	h := startBoxes(t, 100, 30, sampleBoxes(2)...)
	h.within("c")
	h.loop(func() {
		dev, prod := h.u.boxes[0], h.u.boxes[1]
		if h.u.listOrder[0] != prod {
			t.Fatalf("prod is not the first row drawn")
		}
		dev.S.List = prod.S.List
	})
	h.quit('P')
	if h.u.Print != "motel apps --box "+demo.ProdHost+"\n" {
		t.Fatalf("P leaves %q", h.u.Print)
	}
}

// TestAllAskAgainAppAlerts: ctrl-r on all's alerts tab asks a box that
// watches its apps for those apps' alerts, which its row is made of.
func TestAllAskAgainAppAlerts(t *testing.T) {
	boxes := sampleBoxes(3)
	h := startBoxes(t, 100, 30, boxes...)
	h.within("3")
	h.now = h.now.Add(model.AgainAfter)
	h.within()
	// Its alerts read at the front's pace, a while before ctrl-r.
	h.now = h.now.Add(model.AgainAfter)
	shop := boxes[2]
	from := len(shop.fake.Calls)
	h.within(tcell.KeyCtrlR)
	if !slices.ContainsFunc(shop.fake.Calls[from:], func(c demo.Call) bool { return c.Job == model.Job{Kind: model.KAlerts, App: "shop"} }) {
		t.Fatalf("ctrl-r on all's alerts tab: shop was asked %v", shop.fake.Calls[from:])
	}
}

// TestAllAppsUnsummed: a box that sends no summaries says on all's apps
// tab that it does not say which apps need a look.
func TestAllAppsUnsummed(t *testing.T) {
	h := startBoxes(t, 140, 30, sampleBoxes(6)...)
	h.within("2")
	for _, r := range screenRows(h) {
		if strings.HasPrefix(strings.TrimSpace(r.text), "legacy") {
			if !strings.Contains(r.text, "2 apps · ? need a look: no summaries · ") {
				t.Fatalf("legacy's row: %q", r.text)
			}
			return
		}
	}
	t.Fatalf("no row of legacy")
}

// TestAllTitleUnanswered: all's mark says … for a box whose alerts no
// read has answered yet, alone or beside the boxes it counts, as Mark
// does for one box, so a box not yet heard never reads as none firing;
// beside a box whose count is not known (?) too.
func TestAllTitleUnanswered(t *testing.T) {
	fresh := func(host string) *model.Session {
		return &model.Session{Host: host, Engine: model.NewEngine(t0), Now: func() time.Time { return t0 }}
	}
	if _, _, m := model.AllTitle([]*model.Session{fresh("a.example.com"), fresh("b.example.com")}, []string{"a", "b"}, t0); m.Long.Text() != "alerts…" {
		t.Errorf("no box answered: the mark is %q", m.Long.Text())
	}
	h := startBoxes(t, 100, 30, sampleBoxes(2)...)
	h.loop(func() {
		now := h.u.now()
		ss := []*model.Session{h.u.boxes[0].S, h.u.boxes[1].S, fresh("new.example.com")}
		if _, _, m := model.AllTitle(ss, []string{"dev", "prod", "new"}, now); m.Long.Text() != "✖ 3 firing on dev 1, prod 2; … on 1 box" || m.Tiny.Text() != "✖3…" {
			t.Errorf("a box not answered beside two that fire: %q, %q", m.Long.Text(), m.Tiny.Text())
		}
		failed := fresh("bad.example.com")
		failed.MeErr = errors.New("bad.example.com answered 500")
		ss = append(ss, failed)
		if _, _, m := model.AllTitle(ss, []string{"dev", "prod", "new", "bad"}, now); m.Long.Text() != "✖ 3 firing on dev 1, prod 2; ? on 1 box; … on 1 box" || m.Tiny.Text() != "✖3?…" {
			t.Errorf("a box not answered and one not known beside two that fire: %q, %q", m.Long.Text(), m.Tiny.Text())
		}
		if _, _, m := model.AllTitle(ss[2:], []string{"new", "bad"}, now); m.Long.Text() != "alerts ? on 1 box; … on 1 box" || m.Short.Text() != "alerts ?…" || m.Tiny.Text() != "?…" {
			t.Errorf("a box not answered beside one not known: %q, %q, %q", m.Long.Text(), m.Short.Text(), m.Tiny.Text())
		}
	})
}

// TestAllOverlayStaysOnItsBox: c's overlay, opened with the cursor never
// moved, stays the box it was opened on when the order changes under it,
// and P prints that box's command.
func TestAllOverlayStaysOnItsBox(t *testing.T) {
	a, b := quietBox("a.example.com"), quietBox("b.example.com")
	h := startBoxes(t, 100, 30, testBox{host: "a.example.com", fake: a}, testBox{host: "b.example.com", fake: b})
	h.within("c")
	if title := screenRows(h)[4].text; !strings.Contains(title, "command · a.example.com") {
		t.Fatalf("c: %q", title)
	}
	b.Body("box-alerts.json", boxAlerts(alertRow("disk_full", "critical", h.now)))
	h.now = h.now.Add(model.PausedWatchEvery)
	h.within()
	if title := screenRows(h)[4].text; !strings.Contains(title, "command · a.example.com") {
		t.Fatalf("b broken, c's overlay is now %q", title)
	}
	h.quit('P')
	if h.u.Print != "motel apps --box a.example.com\n" {
		t.Fatalf("P leaves %q", h.u.Print)
	}
}

// TestAllSummaryAsking: all's summary counts the boxes not yet heard and
// those whose need of a look is not known (no summaries, alerts not
// known or old), and says no 0 of boxes needing a look beside one; a box
// that lists no apps is a known 0.
func TestAllSummaryAsking(t *testing.T) {
	fresh := func(host string) *box {
		return &box{S: &model.Session{Host: host, Engine: model.NewEngine(t0), Now: func() time.Time { return t0 }}}
	}
	u := &UI{boxes: []*box{fresh("a.example.com"), fresh("b.example.com")}}
	if got := u.allSummary(t0).Text(); got != "2 boxes · 2 asking… · worst first" {
		t.Errorf("no box answered: %q", got)
	}
	for _, unsure := range []func(*demo.Fake){
		func(f *demo.Fake) { f.Body("apps.json", `{"apps":[{"name":"blog"},{"name":"docs"}]}`) },
		func(f *demo.Fake) {
			f.Set("box-alerts", &model.Failure{Kind: model.FailThis, Message: "b.example.com answered 409"})
		},
	} {
		a, b := quietBox("a.example.com"), quietBox("b.example.com")
		unsure(b)
		h := startBoxes(t, 100, 30, testBox{host: "a.example.com", fake: a}, testBox{host: "b.example.com", fake: b})
		if got := screenRows(h)[3].text; !strings.HasSuffix(got, " 2 boxes · 1 not known · worst first") {
			t.Errorf("b's need of a look not known: %q", got)
		}
	}
	a, b := quietBox("a.example.com"), quietBox("b.example.com")
	h := startBoxes(t, 100, 30, testBox{host: "a.example.com", fake: a}, testBox{host: "b.example.com", fake: b})
	b.Set("box-alerts", &model.Failure{Kind: model.FailNoAnswer, Message: "b.example.com did not answer"})
	h.now = h.now.Add(model.PausedWatchEvery)
	h.within()
	if got := screenRows(h)[3].text; !strings.HasSuffix(got, " 2 boxes · 1 not known · worst first") {
		t.Errorf("b's alerts old: %q", got)
	}
	b = quietBox("b.example.com")
	b.Body("apps.json", `{"apps":[]}`)
	h = startBoxes(t, 100, 30, testBox{host: "a.example.com", fake: quietBox("a.example.com")}, testBox{host: "b.example.com", fake: b})
	h.within("2")
	if got := screenRows(h); !strings.HasSuffix(got[3].text, " 2 boxes · 0 need a look · worst first") || !strings.Contains(h.screen(), "0 apps · 0 need a look") {
		t.Errorf("b lists no apps: %q\n%s", got[3].text, h.screen())
	}
	h = startBoxes(t, 100, 30, sampleBoxes(2)...)
	h.loop(func() {
		h.u.boxes = append(h.u.boxes, fresh("new.example.com"))
		if got := h.u.allSummary(h.u.now()).Text(); got != "3 boxes · 2 need a look · 1 asking… · worst first" {
			t.Errorf("one box not answered beside two that need a look: %q", got)
		}
		h.u.boxes = h.u.boxes[:2]
	})
}

// TestAllEnterTakesTheRowDrawn: enter, with the cursor never moved, puts
// in front the box of the first row drawn, though the ranks moved since
// that frame.
func TestAllEnterTakesTheRowDrawn(t *testing.T) {
	h := startBoxes(t, 100, 30, sampleBoxes(2)...)
	h.loop(func() {
		dev, prod := h.u.boxes[0], h.u.boxes[1]
		if h.u.listOrder[0] != prod {
			t.Fatalf("prod is not the first row drawn")
		}
		dev.S.List = prod.S.List
	})
	h.within(tcell.KeyEnter)
	if h.u.all || h.u.at != 1 {
		t.Fatalf("enter on prod's row drawn: all %v, box %d", h.u.all, h.u.at)
	}
}

// TestAllNamedAll: a box whose host begins all. is named in all's title
// (whole at 100 columns) and its list (shortened at 60) as the row of
// boxes shortens it beside all, never all.
func TestAllNamedAll(t *testing.T) {
	hosts := []string{"all.first-of-two-boxes-in-a-run.example.com", "prod.second-of-two-boxes-in-a-run.example.com"}
	for _, w := range []int{60, 100} {
		a, p := quietBox(hosts[0]), quietBox(hosts[1])
		a.Body("box-alerts.json", boxAlerts(alertRow("disk_full", "critical", t0)))
		h := startBoxes(t, w, 30, testBox{host: hosts[0], fake: a}, testBox{host: hosts[1], fake: p})
		rows := screenRows(h)
		if w == 100 && !strings.HasPrefix(rows[0].text, "✖ 1 firing on all.first-of-two-boxes-in-a-run · ") || w == 60 && !strings.HasPrefix(rows[5].text, "✖ all.first-of-two-boxes-in-a-run ") {
			t.Errorf("at %d columns, the box all.… is named:\n%s", w, h.screen())
		}
	}
}

// TestRecordOfEachBox: a record open on two boxes at once, ← → from one
// to the other reads it again of the box brought in front.
func TestRecordOfEachBox(t *testing.T) {
	body, err := os.ReadFile("demo/fixtures/deploys/blog/7c1e55d0a913.json")
	if err != nil {
		t.Fatal(err)
	}
	a, b := quietBox("a.example.com"), quietBox("b.example.com")
	a.Body("deploys/blog/7c1e55d0a913.json", string(body))
	b.Body("deploys/blog/7c1e55d0a913.json", string(body))
	h := startBoxes(t, 100, 30, testBox{host: "a.example.com", fake: a}, testBox{host: "b.example.com", fake: b}).first()
	rec := model.Job{Kind: model.KDeploy, App: "blog", Version: "7c1e55d0a913"}
	// Each box's first read of it made before the move off it.
	for i, f := range []*demo.Fake{a, b} {
		if i > 0 {
			h.within(tcell.KeyRight)
		}
		h.within(":", "deploys blog 7c1e55d0a913", tcell.KeyEnter)
		for range 3 {
			h.now = h.now.Add(time.Second)
			h.within()
		}
		if reads(f, rec) == 0 {
			t.Fatalf("box %d never read blog's record", i)
		}
	}
	for _, c := range []struct {
		key  tcell.Key
		f    *demo.Fake
		host string
	}{{tcell.KeyLeft, a, "a"}, {tcell.KeyRight, b, "b"}} {
		h.now = h.now.Add(model.RecordAgainAfter)
		was := reads(c.f, rec)
		h.within(c.key)
		if reads(c.f, rec) == was {
			t.Errorf("%s brought in front on blog's record: not read again", c.host)
		}
	}
}

// TestAllRowOverlayShut: for a person who may view apps alone, c and y
// on a row of tab 3, 4 or 5 say that the box's alerts, backups or rules
// are not theirs to see (on tab 3, whose row is their apps' alerts, that
// each app's are on its screen): no command they cannot run, no answer
// waited for that is never read, nothing for P to print.
func TestAllRowOverlayShut(t *testing.T) {
	h := startBoxes(t, 100, 30, appViewers()...)
	says := map[string]string{
		"3": "║not yours to see: the box's own alerts are for a viewer of the box; each app's are on its screen",
		"4": "║not yours to see: for a viewer of the box", "5": "║not yours to see: for a viewer of the box",
	}
	for _, tab := range []string{"3", "4", "5"} {
		h.within(tab)
		h.now = h.now.Add(time.Minute)
		h.within()
		for _, k := range []string{"c", "y"} {
			h.within(k)
			if s := h.screen(); !strings.Contains(s, says[tab]) || strings.Contains(s, "--box") || strings.Contains(s, "P quit and print") {
				t.Errorf("tab %s, %s on a's row:\n%s", tab, k, s)
			}
			h.within(tcell.KeyEscape)
		}
	}
}

// TestAllRowOverlayFollowsWhoami: c and y on tab 4 while a box's whoami
// read fails say what the row says, that whether the person views the
// box is not known; once whoami says apps alone, the open overlay says
// the backups are not theirs to see. Neither has a command or anything
// for P to print.
func TestAllRowOverlayFollowsWhoami(t *testing.T) {
	boxes := appViewers()
	a := boxes[0].fake
	a.Set("whoami", &model.Failure{Kind: model.FailNoAnswer, Message: "a.example.com did not answer"})
	h := startBoxes(t, 100, 30, boxes...)
	h.within("4")
	failed := "whoami failed: not known whether you view the box"
	if s := h.screen(); !strings.Contains(s, "a.example.com "+failed) {
		t.Fatalf("a's row, its whoami failed:\n%s", s)
	}
	for _, k := range []string{"y", "c"} {
		h.within(tcell.KeyEscape, k)
		if s := h.screen(); !strings.Contains(s, "║"+failed) || strings.Contains(s, "--box") || strings.Contains(s, "P quit and print") {
			t.Fatalf("%s on a's row, its whoami failed:\n%s", k, s)
		}
	}
	a.Set("whoami", nil)
	for at := h.now; h.now.Sub(at) <= 2*time.Minute && !h.u.boxes[0].S.Trusted(); {
		h.now = h.now.Add(5 * time.Second)
		h.within()
	}
	if s := h.screen(); !strings.Contains(s, "║not yours to see: for a viewer of the box") || strings.Contains(s, "--box") || strings.Contains(s, "P quit and print") {
		t.Errorf("c on a's row, whoami since answered apps alone:\n%s", s)
	}
}

// TestAllRowOverlayApps: c on a row of tab 1 or 2 gives the box's apps
// command alone: the screen behind is a row a box, not the apps list,
// and an app's command is not the row's read.
func TestAllRowOverlayApps(t *testing.T) {
	h := startBoxes(t, 100, 30, testBox{host: "a.example.com", fake: quietBox("a.example.com")}, testBox{host: "b.example.com", fake: quietBox("b.example.com")})
	for _, tab := range []string{"1", "2"} {
		h.within(tab, "c")
		if s := h.screen(); strings.Contains(s, "This screen is that list") || !strings.Contains(s, "motel apps --box a.example.com") || strings.Contains(s, "<app>") {
			t.Errorf("tab %s, c on a's row:\n%s", tab, s)
		}
		h.within(tcell.KeyEscape)
	}
}

// TestAllLongRelease: on the boxes list, a RELEASE wider than 12 cells
// is left out before the names are shortened, not cut.
func TestAllLongRelease(t *testing.T) {
	var boxes []testBox
	for _, host := range []string{"prod.a-long-box-name.example.com", "dev.a-long-box-name.example.com"} {
		f := quietBox(host)
		f.Body("whoami.json", strings.Replace(whoamiOf(host, `{"role":"viewer","scope":"box"}`), `"version":"v0.7.0"`, `"version":"v0.8.1-12-gabcdef01"`, 1))
		boxes = append(boxes, testBox{host: host, fake: f})
	}
	h := startBoxes(t, 80, 30, boxes...)
	if s := h.screen(); strings.Contains(s, "RELEASE") || strings.Contains(s, "v0.8") || !strings.Contains(s, "  prod.a-long-box-name.example.com live") {
		t.Errorf("at 80 columns:\n%s", s)
	}
}

// TestAllRowOverlayAfterOwn: c on a box's own apps tab names its list,
// and c on the box's row under all does not, as the screen behind is a
// row a box: each made afresh after the other, either way round.
func TestAllRowOverlayAfterOwn(t *testing.T) {
	for _, way := range [][][]any{{{tcell.KeyRight, "c"}, {tcell.KeyEscape, tcell.KeyLeft, "c"}}, {{"c"}, {tcell.KeyEscape, tcell.KeyRight, "c"}}} {
		h := startBoxes(t, 100, 30, testBox{host: "a.example.com", fake: quietBox("a.example.com")}, testBox{host: "b.example.com", fake: quietBox("b.example.com")})
		h.within("2")
		for _, keys := range way {
			h.within(keys...)
			says := !h.u.all
			if s := h.screen(); strings.Contains(s, "This screen is that list") != says || !strings.Contains(s, "motel apps --box a.example.com") {
				t.Errorf("under all %v, c names the apps list %v:\n%s", h.u.all, !says, s)
			}
		}
	}
}

// TestAllWhoamiFailed: a box whose whoami fails at every read, its other
// reads answering, says on tabs 4 and 5 that the read failed, not that
// whoami has not said yet; tab 6 says the last read failed. Enter on
// its row of tab 4 brings it to the front, on its apps, and the crumb
// says as the row did.
func TestAllWhoamiFailed(t *testing.T) {
	a := quietBox("a.example.com")
	a.Set("whoami", &model.Failure{Kind: model.FailThis, Message: "a.example.com answered 500"})
	h := startBoxes(t, 100, 30, testBox{host: "a.example.com", fake: a}, testBox{host: "b.example.com", fake: quietBox("b.example.com")})
	h.now = h.now.Add(3 * time.Minute)
	h.within()
	failed := "whoami failed: not known whether you view the box"
	if l := h.u.boxes[0].S.BoxShut(); len(l) != 1 || l[0].C != model.Warn {
		t.Errorf("the failed whoami's sentence is not a warning: %+v", l)
	}
	for tab, says := range map[string]string{"4": "a.example.com " + failed, "5": "a.example.com " + failed, "6": "a.example.com the last read failed"} {
		h.within(tab)
		if s := h.screen(); !strings.Contains(s, says) {
			t.Errorf("tab %s:\n%s", tab, s)
		}
	}
	h.within("4")
	var on *model.Session
	for range 2 {
		if h.on(func() { on = h.u.rowBox().S }); on == h.u.boxes[0].S {
			break
		}
		h.within(tcell.KeyDown)
	}
	h.within(tcell.KeyEnter)
	if s := h.screen(); h.u.all || !strings.Contains(s, failed) || strings.Contains(s, "has not said") {
		t.Errorf("enter on a's row of tab 4:\n%s", s)
	}
}

// TestAllWhoamiFailedAfterAnswer: a box whose whoami answered, the person
// a viewer of the box, and whose later whoami reads fail, shows its
// backups on tab 4 from the answer it holds, and its command on c.
func TestAllWhoamiFailedAfterAnswer(t *testing.T) {
	a := quietBox("a.example.com")
	h := startBoxes(t, 100, 30, testBox{host: "a.example.com", fake: a}, testBox{host: "b.example.com", fake: quietBox("b.example.com")})
	h.within("4")
	a.Set("whoami", &model.Failure{Kind: model.FailThis, Message: "a.example.com answered 500"})
	h.now = h.now.Add(model.MeAlways + time.Minute)
	h.pump()
	h.within()
	if h.u.boxes[0].S.MeErr == nil {
		t.Fatal("a's later whoami read has not failed")
	}
	if s := h.screen(); !strings.Contains(s, "a.example.com 0s ago · not healthy, the box says") || strings.Contains(s, "whoami") {
		t.Errorf("tab 4, a's whoami failed after it answered:\n%s", s)
	}
	h.within("c")
	if s := h.screen(); !strings.Contains(s, "motel backup status --box a.example.com") {
		t.Errorf("c on a's row, its whoami failed after it answered:\n%s", s)
	}
}

// TestAllRowOverlayNextBox: c on b's row after c on a's, the two boxes'
// apps lists the same bytes read at the same moment, gives b's command:
// the overlay is made afresh for another box.
func TestAllRowOverlayNextBox(t *testing.T) {
	h := startBoxes(t, 100, 30, testBox{host: "a.example.com", fake: quietBox("a.example.com")}, testBox{host: "b.example.com", fake: quietBox("b.example.com")})
	h.within("2", "c", tcell.KeyEscape, tcell.KeyDown, "c")
	if s := h.screen(); !strings.Contains(s, "command · b.example.com") || !strings.Contains(s, "motel apps --box b.example.com") || strings.Contains(s, "--box a.example.com") {
		t.Errorf("c on b's row after c on a's:\n%s", s)
	}
}

// TestAllRowOverlayStates: on tabs 3 to 5 under all, for each state of
// the box and each answer of whoami, c and y on the box's row give a
// viewer of the box the view's command, as one box's screens do; for
// anyone else, no command and nothing for P to print, and the row's
// own words where the box cannot be read, and on tabs 4 and 5; on tab
// 3, whose row is then the alerts of their apps, that the box's alerts
// are a viewer's, or else what whoami has not said.
func TestAllRowOverlayStates(t *testing.T) {
	tab3 := map[string]string{
		"apps alone": "not yours to see: the box's own alerts", "failed": "whoami failed: not known whether you view the box",
		"not yet said": "not known yet whether you view the box: whoami has not said",
	}
	apps := whoamiOf("a.example.com", `{"role":"viewer","scope":"app:blog"}`)
	commands := map[string]string{"3": "motel monitor alerts --box a.example.com", "4": "motel backup status --box a.example.com", "5": "motel monitor rules --box a.example.com"}
	for _, who := range []string{"viewer of the box", "apps alone", "failed", "not yet said"} {
		for _, state := range []string{"up", "refused (401)", "another key", "no answer"} {
			a := quietBox("a.example.com")
			switch who {
			case "apps alone":
				a.Body("whoami.json", apps)
			case "failed":
				a.Set("whoami", &model.Failure{Kind: model.FailThis, Message: "a.example.com answered 500"})
			}
			h := startBoxes(t, 100, 30, testBox{host: "a.example.com", fake: a}, testBox{host: "b.example.com", fake: quietBox("b.example.com")})
			switch state {
			case "refused (401)":
				a.Set("apps", &model.Failure{Kind: model.FailSignedOut, Message: "a.example.com did not accept your key"})
			case "another key":
				a.Set("whoami", nil)
				a.Body("whoami.json", strings.Replace(otherKey, demo.Host, "a.example.com", 1))
			case "no answer":
				for _, k := range []string{"whoami", "apps", "backups", "box-alerts", "box-rules", "box", "alerts:blog"} {
					a.Set(k, &model.Failure{Kind: model.FailNoAnswer, Message: "a.example.com did not answer"})
				}
			}
			for at := h.now; h.now.Sub(at) <= model.MeAlways+time.Minute; {
				h.now = h.now.Add(15 * time.Second)
				h.within()
			}
			s := h.u.boxes[0].S
			if who == "not yet said" {
				h.on(func() { s.Me, s.MeErr = nil, nil })
			}
			var down bool
			h.on(func() { down = s.Engine.Stopped() != model.Running || s.Engine.Silent() })
			if down != (state != "up") {
				t.Errorf("%s, %s: the box is down %v", who, state, down)
			}
			for _, tab := range []string{"3", "4", "5"} {
				h.within(tab)
				for range 2 {
					var on *model.Session
					if h.on(func() { on = h.u.rowBox().S }); on == s {
						break
					}
					h.within(tcell.KeyDown)
				}
				var row string
				for _, l := range strings.Split(h.screen(), "\n") {
					if _, cell, ok := strings.Cut(l, " a.example.com "); ok && !strings.Contains(l, "←→") {
						row = strings.TrimSpace(cell)
					}
				}
				if row == "" {
					t.Fatalf("%s, %s, tab %s: no row of a:\n%s", who, state, tab, h.screen())
				}
				for _, k := range []string{"c", "y"} {
					h.within(k)
					o := h.screen()
					h.within(tcell.KeyEscape)
					switch {
					case s.BoxViewer():
						if k == "c" && (!strings.Contains(o, commands[tab]) || !strings.Contains(o, "P quit and print")) {
							t.Errorf("%s, %s, tab %s, c:\n%s", who, state, tab, o)
						}
					case strings.Contains(o, "--box") || strings.Contains(o, "P quit and print"):
						t.Errorf("%s, %s, tab %s, %s gives a command:\n%s", who, state, tab, k, o)
					case (down || tab != "3") && !strings.Contains(o, "║"+row):
						t.Errorf("%s, %s, tab %s, %s does not say the row's %q:\n%s", who, state, tab, k, row, o)
					case !down && tab == "3" && !strings.Contains(o, "║"+tab3[who]):
						t.Errorf("%s, %s, tab 3, %s does not say %q:\n%s", who, state, k, tab3[who], o)
					}
				}
			}
		}
	}
}

// TestAllEmptyRelease: a whoami with no version leaves tab 1's RELEASE
// cell a dash, as any cell with nothing to say.
func TestAllEmptyRelease(t *testing.T) {
	a := quietBox("a.example.com")
	a.Body("whoami.json", strings.Replace(whoamiOf("a.example.com", `{"role":"viewer","scope":"box"}`), `"version":"v0.7.0"`, `"version":""`, 1))
	h := startBoxes(t, 100, 30, testBox{host: "a.example.com", fake: a}, testBox{host: "b.example.com", fake: quietBox("b.example.com")})
	var release string
	h.on(func() { release = h.u.boxes[0].S.BoxRow(h.u.now())[model.BColRelease].Text() })
	if release != "—" || !h.u.boxes[0].S.Trusted() {
		t.Errorf("a's RELEASE with no version: %q", release)
	}
}

// TestAllWordOneBox: in a run of one box, :all and :boxes, with a word
// after them or without, say there is no such command here, not that
// the word is one too many.
func TestAllWordOneBox(t *testing.T) {
	h := start(t, 100, 30, nil)
	for _, w := range []string{"all", "all prod", "boxes", "boxes x"} {
		h.within(":", w, tcell.KeyEnter)
		word, _, _ := strings.Cut(w, " ")
		if got := screenRows(h)[2].text; got != `? lists the : views; no command "`+word+`" here` {
			t.Errorf(":%s in a run of one box says %q", w, got)
		}
	}
}

// TestAllSummaryNotYetRead: a box whose whoami and list, with summaries,
// have answered and whose first alerts read has not ended is not unsure:
// all's crumb counts it asking, as the title's … says, not not known.
func TestAllSummaryNotYetRead(t *testing.T) {
	now := t0
	f := &demo.Fake{Now: func() time.Time { return now }}
	f.Body("apps.json", `{"apps":[{"name":"blog","summary":{"phase":"idle","running":true,"current_version":"7c1e55d0a913","watchdog":"watching"}}]}`)
	f.Body("box-alerts.json", `{"monitor":"on","alerts":[],"silences":[]}`)
	s := &model.Session{Host: demo.Host, Key: demo.Key, Now: f.Now, Engine: model.NewEngine(t0)}
	s.Engine.Touch(now)
	for i := 0; s.Me == nil || s.List == nil || !s.Answered(); i++ {
		j, ok, wait := s.Engine.Take(now)
		switch {
		case i > 2000:
			t.Fatal("whoami and the list not read in 2000 tries")
		case !ok:
			now = now.Add(max(wait, 100*time.Millisecond))
			continue
		case j.Kind == model.KBoxAlerts:
			t.Fatal("the alerts were read before whoami and the list")
		}
		apply, err := s.Fetch(context.Background(), f, j)
		apply()
		s.Engine.Done(j, now, err)
	}
	if fi := s.Firing(now); fi.Why != model.NotAsked || s.Rank(now) != 0 {
		t.Fatalf("the fixture: alerts %v, rank %d", fi.Why, s.Rank(now))
	}
	u := &UI{boxes: []*box{{S: s}}}
	if got := u.allSummary(now).Text(); s.Unsure(now) || got != "1 boxes · 1 asking… · worst first" {
		t.Errorf("a box whose alerts are not yet read: unsure %v, the crumb %q", s.Unsure(now), got)
	}
}

// TestAllHeldReadFailed: under all, tab 2's row of a box whose list read
// has failed since it answered, and tab 6's of one whose whoami has,
// say first that the last read failed, before the answer held, as the
// box's own screens say it, for a refusal, an answer the client cannot
// use and no answer alike: in sight at 60 columns, and beside several
// grants. Tab 1's YOU says whoami failed in place of the roles held.
func TestAllHeldReadFailed(t *testing.T) {
	failed := "the last read failed · "
	for _, c := range []struct {
		w             int
		tab, key, who string
		held          string
	}{
		{60, "2", "apps", "", ""}, {60, "6", "whoami", "", ""},
		{100, "2", "apps", "", "2 apps · 0 need a look · as of "}, {100, "6", "whoami", "", "alice@example.com · viewer of the box · as of "},
		{80, "6", "whoami", `{"role":"viewer","scope":"box"},{"role":"logs","scope":"app:blog"},{"role":"logs","scope":"app:docs"}`, "alice@example.com · "},
	} {
		for _, k := range []model.Fail{model.FailThis, model.FailUnusable, model.FailNoAnswer} {
			a := quietBox("a.example.com")
			if c.who != "" {
				a.Body("whoami.json", whoamiOf("a.example.com", c.who))
			}
			h := startBoxes(t, c.w, 20, testBox{host: "a.example.com", fake: a}, testBox{host: "b.example.com", fake: quietBox("b.example.com")})
			a.Set(c.key, &model.Failure{Kind: k, Message: "a.example.com: the read failed"})
			for at := h.now; h.now.Sub(at) <= model.MeAlways+time.Minute; {
				h.now = h.now.Add(15 * time.Second)
				h.within()
			}
			row := func() string {
				for _, l := range strings.Split(h.screen(), "\n") {
					// The row's name is shortened where the row is wide (tab 6).
					if f := strings.Fields(l); len(f) > 1 && (f[0] == "a" || f[0] == "a.example.com") {
						return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(l), f[0]))
					}
				}
				return ""
			}
			h.within(c.tab)
			if r := row(); !strings.HasPrefix(r, failed+c.held) {
				t.Errorf("%d columns, tab %s, %s failing (%d) since it answered: %q\n%s", c.w, c.tab, c.key, k, r, h.screen())
			}
			if h.within("1"); c.w > 60 && c.key == "whoami" && (!strings.HasSuffix(row(), " whoami failed") || strings.Contains(row(), "viewer")) {
				t.Errorf("%d columns, tab 1, whoami failing (%d) since it answered: %q", c.w, k, row())
			}
		}
	}
}

// TestAllTab2StaleAfterWake: under all, after a wake and before the list
// answers again, tab 2's row says stale, as tabs 4, 5 and 6 do.
func TestAllTab2StaleAfterWake(t *testing.T) {
	h := startBoxes(t, 120, 20, testBox{host: "a.example.com", fake: quietBox("a.example.com")}, testBox{host: "b.example.com", fake: quietBox("b.example.com")})
	h.within("4")
	h.within("5")
	h.now = h.now.Add(30 * time.Second)
	h.within()
	h.sleep(t)
	for tab, s := range map[string]model.Screen{"2": model.ScreenApps, "4": model.ScreenBackups, "5": model.ScreenRules, "6": model.ScreenMe} {
		// The tab is set, not keyed, so no read answers before the frame.
		h.on(func() { h.u.tab = s; h.u.render(h.now) })
		var row string
		for _, l := range strings.Split(h.screen(), "\n") {
			if f := strings.Fields(l); len(f) > 1 && (f[0] == "a" || f[0] == "a.example.com") {
				row = l
			}
		}
		if !strings.Contains(row, "stale") {
			t.Errorf("tab %s after a wake: %q", tab, row)
		}
	}
}

// TestAllNamesBeforeAge: on the boxes list, the names are shortened
// before AGE is left out: at 60 columns two 32-character names fit
// whole only without AGE, and are shortened with it.
func TestAllNamesBeforeAge(t *testing.T) {
	hosts := []string{"prod.a-long-box-name.example.com", "dev.a-long-box-name.example.com"}
	h := startBoxes(t, 60, 20, testBox{host: hosts[0], fake: quietBox(hosts[0])}, testBox{host: hosts[1], fake: quietBox(hosts[1])})
	if s := h.screen(); !strings.Contains(s, "AGE") || strings.Contains(s, "prod.a-long-box-name") {
		t.Errorf("at 60 columns, AGE left out before the names were shortened:\n%s", s)
	}
}
