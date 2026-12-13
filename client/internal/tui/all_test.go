package tui

import (
	"context"
	"fmt"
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
		alerts := func() int {
			return len(slices.DeleteFunc(slices.Clone(boxes[0].fake.Calls), func(c demo.Call) bool { return c.Job.Kind != model.KBoxAlerts }))
		}
		for was := alerts(); alerts() == was; {
			h.now = h.now.Add(time.Second)
			h.pumpUnseen()
		}
		h.now = h.now.Add(time.Second)
		h.within(tcell.KeyRight)
		was, at := alerts(), h.now
		for alerts() == was && h.now.Sub(at) <= model.PausedWatchEvery {
			h.now = h.now.Add(time.Second)
			h.pumpUnseen()
		}
		if waited := h.now.Sub(at); waited >= model.WatchEvery {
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

// TestAllLeavesTabReads: all's backups tab, then a view of one box from
// all, on all's apps tab, as the backups of the other come due: the
// other box, at the back, is not asked for them, then or after.
func TestAllLeavesTabReads(t *testing.T) {
	boxes := sampleBoxes(2)
	h := startBoxes(t, 100, 30, boxes...)
	h.within("4")
	// Its backups alone due: read first, before an answer of another
	// read could close them.
	h.now = h.now.Add(model.BoxEvery + time.Second)
	from := len(boxes[0].fake.Calls)
	h.within(":", "status billing", tcell.KeyEnter)
	for range 10 {
		h.now = h.now.Add(time.Minute)
		h.within()
	}
	for _, c := range boxes[0].fake.Calls[from:] {
		if c.Job.Kind == model.KBackups {
			t.Fatalf("dev, at the back with prod's billing open from all, was asked for its backups at %s", c.At)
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

// TestAllWords: under all, a word with an app on two boxes, on none, and
// :metrics alone are refused in these words, and nothing moves; a word
// with an app on one box opens that box's view, the row staying on all.
func TestAllWords(t *testing.T) {
	boxes := sampleBoxes(2)
	devListsBlog(boxes[0].fake)
	h := startBoxes(t, 100, 30, boxes...)
	for _, c := range []struct{ word, says string }{
		{"status blog", `"blog" is on 2 boxes, dev and prod: ←→ to one first`},
		{"logs nosuch", `no app "nosuch" that you may view on any box`},
		{"metrics", "metrics alone are one box's: ←→ to one box, then 1 and g"},
	} {
		h.within(":", c.word, tcell.KeyEnter)
		if crumb := screenRows(h)[3].text; crumb != c.says || !h.u.all || h.u.front() != nil || h.tab() != model.ScreenBox {
			t.Errorf(":%s under all: %q, all %v, tab %v", c.word, crumb, h.u.all, h.tab())
		}
	}
	h.within(":", "status ledger", tcell.KeyEnter)
	if rows := screenRows(h); !h.u.all || h.u.front() != h.u.boxes[0] || !strings.HasPrefix(rows[3].text, demo.DevHost+" › apps › ledger") || !strings.Contains(rows[0].text, demo.DevHost) {
		t.Errorf(":status ledger under all: all %v, crumb %q, title %q", h.u.all, rows[3].text, rows[0].text)
	}
	h.within(tcell.KeyEscape)
	if h.u.front() != nil || h.top().Screen != model.ScreenApps {
		t.Errorf("esc from dev's ledger: %v", h.top())
	}

	one := start(t, 100, 30, nil)
	for _, w := range []string{"all", "boxes"} {
		one.within(":", w, tcell.KeyEnter)
		if crumb := screenRows(one)[2].text; crumb != `? lists the : views; no command "`+w+`" here` {
			t.Errorf(":%s in a run of one box: %q", w, crumb)
		}
	}
}

// TestAllViewOfAStoppedBox: a box's view open from all goes when the
// box stops: all's tab is back on its list, and the notice says why.
func TestAllViewOfAStoppedBox(t *testing.T) {
	boxes := sampleBoxes(2)
	h := startBoxes(t, 100, 30, boxes...)
	h.within(":", "status ledger", tcell.KeyEnter)
	refused := &model.Failure{Kind: model.FailSignedOut, Message: demo.DevHost + " did not accept your key"}
	boxes[0].fake.Set("whoami", refused)
	boxes[0].fake.Set("apps", refused)
	boxes[0].fake.Set("ledger", refused)
	h.now = h.now.Add(model.MeAlways)
	h.within()
	if crumb := screenRows(h)[3].text; !h.u.all || h.u.front() != nil || h.top().Screen != model.ScreenApps || !strings.HasPrefix(crumb, demo.DevHost+" stopped") {
		t.Fatalf("dev stopped under its view from all: all %v, %v, %q", h.u.all, h.top(), crumb)
	}
	if row := screenRows(h)[5].text; !strings.Contains(row, demo.DevHost) || !strings.Contains(row, "refused (401)") {
		t.Fatalf("dev's row: %q", row)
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
// does for one box, so a box not yet heard never reads as none firing.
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

// TestAllWordsWaitForEveryList: under all, a word with an app is refused
// while a box's list is not known, whether or not a box that has listed
// its apps lists the app: that box's list may hold it too. The refusal
// names the boxes not known, and no state of theirs, which their rows
// say: the remedy and they first, whole at 60 columns and more.
func TestAllWordsWaitForEveryList(t *testing.T) {
	boxes := sampleBoxes(2)
	devListsBlog(boxes[0].fake)
	boxes[1].fake.Set("apps", &model.Failure{Kind: model.FailNoAnswer, Message: demo.ProdHost + " did not answer"})
	h := startBoxes(t, 100, 30, boxes...)
	for _, c := range []struct{ word, says string }{
		{"status blog", `←→ to one first: apps not known on prod; "blog" is on dev`},
		{"logs billing", `←→ to one first: apps not known on prod; "billing" is on no other box`},
	} {
		h.within(":", c.word, tcell.KeyEnter)
		if crumb := screenRows(h)[3].text; crumb != c.says || h.u.front() != nil {
			t.Errorf(":%s under all: %q, %v in front", c.word, crumb, h.u.front())
		}
	}
	// staging refuses the key, old does not answer: neither list is
	// known for as long as the run lasts.
	for _, w := range []int{60, 100} {
		h = startBoxes(t, w, 30, sampleBoxes(6)...)
		h.within(":", "status blog", tcell.KeyEnter)
		says := `←→ to one first: apps not known on staging and old; "blog" is on prod and legacy`
		if crumb := screenRows(h)[3].text; !strings.HasPrefix(says, strings.TrimSuffix(crumb, "…")) || !strings.HasPrefix(crumb, "←→ to one first: apps not known on staging and old; ") {
			t.Errorf(":status blog at %d columns: %q", w, crumb)
		}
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

// TestAllWordViewKeys: in a box's view a word opened under all, l, d and
// P take that box, not the box last in front: l opened again there reads
// that box's newest lines afresh, not on from its cursor.
func TestAllWordViewKeys(t *testing.T) {
	boxes := sampleBoxes(2)
	h := startBoxes(t, 100, 30, boxes...)
	prod := boxes[1].fake
	asked := func(k model.Kind, from int) bool {
		return slices.ContainsFunc(prod.Calls[from:], func(c demo.Call) bool { return c.Job.Kind == k && c.Job.App == "blog" })
	}
	h.within(":", "status blog", tcell.KeyEnter)
	from := len(prod.Calls)
	h.within("l")
	if crumb := screenRows(h)[3].text; !strings.HasPrefix(crumb, demo.ProdHost+" › ") || !asked(model.KLogs, from) {
		t.Fatalf("l in prod's blog under all: crumb %q, prod asked %v", crumb, prod.Calls[from:])
	}
	h.now = h.now.Add(3 * time.Second)
	h.within()
	h.within(tcell.KeyEscape)
	from = len(prod.Calls)
	h.within("l")
	h.now = h.now.Add(3 * time.Second)
	h.within()
	logs := slices.DeleteFunc(slices.Clone(prod.Calls[from:]), func(c demo.Call) bool { return c.Job.Kind != model.KLogs })
	if len(logs) == 0 || logs[0].After != "" {
		t.Fatalf("l again in prod's blog under all: prod's logs reads %v", logs)
	}
	h.within(tcell.KeyEscape)
	from = len(prod.Calls)
	h.within("d")
	if !asked(model.KDeploy, from) {
		t.Fatalf("d in prod's blog under all: prod asked %v", prod.Calls[from:])
	}
	h.within(tcell.KeyEscape, "c")
	h.quit('P')
	if !strings.Contains(h.u.Print, "--box "+demo.ProdHost) {
		t.Fatalf("P in prod's blog under all leaves %q", h.u.Print)
	}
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

// TestAllRecordOfTheOtherBox: a word's record view under all, opened on
// one box and then, once the app has moved, on the other at the same
// place, is read of the other.
func TestAllRecordOfTheOtherBox(t *testing.T) {
	a, b := quietBox("a.example.com"), quietBox("b.example.com")
	b.Body("apps.json", `{"apps":[{"name":"docs"}]}`)
	h := startBoxes(t, 100, 30, testBox{host: "a.example.com", fake: a}, testBox{host: "b.example.com", fake: b})
	h.within(":", "deploys blog v1", tcell.KeyEnter)
	if f := h.u.front(); f == nil || f.S.Host != "a.example.com" {
		t.Fatalf("blog on a alone: %q", screenRows(h)[3].text)
	}
	a.Body("apps.json", `{"apps":[{"name":"docs"}]}`)
	b.Body("apps.json", `{"apps":[{"name":"blog"},{"name":"docs"}]}`)
	h.now = h.now.Add(model.AppsEvery)
	h.within()
	from := len(b.Calls)
	h.within(":", "deploys blog v1", tcell.KeyEnter)
	if f := h.u.front(); f == nil || f.S.Host != "b.example.com" || !slices.ContainsFunc(b.Calls[from:], func(c demo.Call) bool { return c.Job.Kind == model.KDeploy }) {
		t.Fatalf("blog on b alone: %q; b asked %v", screenRows(h)[3].text, b.Calls[from:])
	}
}

// TestAllScrollOfTheOtherBox: a word's view of one box, scrolled, then,
// once the app has moved, the same word's view of the other box at the
// same place, whose page was read before: it opens at its own top.
func TestAllScrollOfTheOtherBox(t *testing.T) {
	a, b := quietBox("a.example.com"), quietBox("b.example.com")
	moveShop := func(to *demo.Fake, from *demo.Fake) {
		to.Body("apps.json", `{"apps":[{"name":"shop"},{"name":"docs"}]}`)
		from.Body("apps.json", `{"apps":[{"name":"docs"}]}`)
	}
	moveShop(b, a)
	h := startBoxes(t, 60, 16, testBox{host: "a.example.com", fake: a}, testBox{host: "b.example.com", fake: b})
	off := func() (r int) { h.loop(func() { r, _ = h.u.page.GetScrollOffset() }); return r }
	on := func(host string) {
		t.Helper()
		h.now = h.now.Add(model.AppsEvery)
		h.within()
		h.within(":", "rules shop", tcell.KeyEnter)
		if f := h.u.front(); f == nil || f.S.Host != host {
			t.Fatalf("shop on %s alone: %q", host, screenRows(h)[3].text)
		}
	}
	on("b.example.com")
	h.within(tcell.KeyEscape, tcell.KeyEscape)
	moveShop(a, b)
	on("a.example.com")
	h.within(tcell.KeyDown, tcell.KeyDown, tcell.KeyDown)
	if off() != 3 {
		t.Fatalf("a's rules of shop did not scroll: %d", off())
	}
	moveShop(b, a)
	on("b.example.com")
	if o := off(); o != 0 {
		t.Errorf("b's rules of shop open at a's offset %d", o)
	}
}
