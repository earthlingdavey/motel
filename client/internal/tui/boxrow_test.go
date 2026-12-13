package tui

import (
	"context"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/smallhoursorg/motel/client/internal/tui/demo"
	"github.com/smallhoursorg/motel/client/internal/tui/door"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
	"github.com/smallhoursorg/motel/liveswap/wire"
)

// sampleBoxes is --demo-boxes's first n boxes, as the harness takes
// them: dev, prod, shop, staging, old, legacy.
func sampleBoxes(n int) []testBox {
	var out []testBox
	for _, b := range demo.Boxes(nil, n) {
		out = append(out, testBox{host: b.Host, fake: b.Fake})
	}
	return out
}

// whoamiOf is the fixtures' whoami about host, with roles in place of
// the fixtures'.
func whoamiOf(host, roles string) string {
	return `{"name":"alice@example.com","key":"` + demo.Key.Fingerprint + `","roles":[` + roles + `],"box":"` + host + `","version":"v0.7.0","protocol":1,"token_expires_at":"@9m"}`
}

// boxRowOf is the row of boxes of hosts at w columns, box at in front,
// all for -1.
func boxRowOf(hosts []string, at, w int) string {
	u := &UI{w: w, at: max(at, 0), all: at < 0}
	for _, h := range hosts {
		u.boxes = append(u.boxes, &box{S: &model.Session{Host: h, Now: func() time.Time { return t0 }, Engine: model.NewEngine(t0)}})
	}
	return u.boxRowLine(t0).Text()
}

func TestShortNames(t *testing.T) {
	for _, c := range []struct{ hosts, want []string }{
		{[]string{"dev.example.com", "prod.example.com"}, []string{"dev", "prod"}},
		{[]string{"a.eu.example.com", "a.us.example.com", "b.example.com"}, []string{"a.eu", "a.us", "b"}},
		{[]string{"prod.example.com", "prod.example.org"}, []string{"prod.example.com", "prod.example.org"}},
		{[]string{"example.com", "example.com.au"}, []string{"example.com", "example.com.au"}},
		{[]string{"db.example.com", "db2.example.com"}, []string{"db", "db2"}},
	} {
		if got := shortNames(c.hosts); !slices.Equal(got, c.want) {
			t.Errorf("shortNames(%q) = %q, want %q", c.hosts, got, c.want)
		}
	}
}

// TestBoxRowWidths: the row is whole, all and every box named and none
// left out, at 60 columns for 2 to 6 boxes: short names where the hosts
// do not fit, whole hosts where they do. Boxes whose names do not fit
// even short are a window round the one in front, with how many are
// left out at each side, never wider than the window.
func TestBoxRowWidths(t *testing.T) {
	var hosts []string
	for _, b := range demo.Boxes(nil, 6) {
		hosts = append(hosts, b.Host)
	}
	for n := 2; n <= 6; n++ {
		for at := -1; at < n; at++ {
			row := boxRowOf(hosts[:n], at, 60)
			if at < 0 && !strings.HasPrefix(row, "[all] ") || at >= 0 && !strings.HasPrefix(row, "all ") {
				t.Errorf("%d boxes, %d in front, at 60: %q does not begin with all", n, at, row)
			}
			if w := ownLine(row).Width(door.Width); w > 60 || strings.ContainsAny(row, "‹›") || !strings.HasSuffix(row, "←→ box") {
				t.Errorf("%d boxes, %d in front, at 60: %q (%d cells)", n, at, row, w)
			}
			short := shortNames(hosts[:n])
			for i, host := range hosts[:n] {
				name := short[i]
				if strings.Contains(row, demo.DevHost) {
					name = host
				}
				if i == at {
					name = "[" + name + "]"
				}
				if !strings.Contains(row, name+" ") {
					t.Errorf("%d boxes at 60: %q has no %q", n, row, name)
				}
			}
		}
	}
	if row := boxRowOf(hosts[:2], 0, 100); !strings.HasPrefix(row, "all  [dev.example.com]  prod.example.com  ") {
		t.Errorf("two boxes at 100: %q", row)
	}
	if row := boxRowOf(hosts[:2], -1, 100); !strings.HasPrefix(row, "[all]  dev.example.com  prod.example.com  ") {
		t.Errorf("two boxes under all at 100: %q", row)
	}

	long := []string{"alpha-eu-west.example.com", "bravo-eu-west.example.com", "charlie-us-east.example.com",
		"delta-us-east.example.com", "echo-ap-south.example.com", "foxtrot-ap-south.example.com", "golf-sa-east.example.com"}
	for _, c := range []struct {
		at          int
		left, right bool
	}{{0, false, true}, {3, true, true}, {6, true, false}} {
		row := boxRowOf(long, c.at, 60)
		w := ownLine(row).Width(door.Width)
		if w > 60 || strings.Contains(row, "‹+") != c.left || strings.Contains(row, "›") != c.right ||
			!strings.Contains(row, "["+shortNames(long)[c.at]+"]") {
			t.Errorf("seven long names, %d in front, at 60: %q (%d cells)", c.at, row, w)
		}
		shown := 0
		if strings.HasPrefix(row, "all ") {
			shown++
		}
		for _, name := range shortNames(long) {
			if strings.Contains(row, name) {
				shown++
			}
		}
		left, right := 0, 0
		if i := strings.Index(row, "‹+"); i >= 0 {
			left, _ = strconv.Atoi(strings.Fields(row[i+len("‹+"):])[0])
		}
		if i := strings.Index(row, "›"); i >= 0 {
			f := strings.Fields(row[:i])
			right, _ = strconv.Atoi(strings.TrimPrefix(f[len(f)-1], "+"))
		}
		if left+shown+right != len(long)+1 {
			t.Errorf("seven long names, %d in front: %d shown and %d, %d left out: %q", c.at, shown, left, right, row)
		}
	}
}

// TestBoxRowMarks: a box that needs a look carries the title's tiny
// mark after its name, ✖ or ▲, from what its session holds: the list's
// summaries (a throttled app, a failed newest deploy), what fires, a
// stop, no answer; a box that needs none carries none.
func TestBoxRowMarks(t *testing.T) {
	h := startBoxes(t, 100, 30, sampleBoxes(5)...)
	// old answers nothing: it is STALE, as its title would say, at its
	// third read with no answer.
	for range 3 {
		h.now = h.now.Add(model.AppsEvery)
		h.within()
	}
	row := screenRows(h)[1].text
	for _, want := range []string{"[all] ", "dev ▲", "prod ✖", "shop ▲", "staging ✖", "old ✖"} {
		if !strings.Contains(row, want) {
			t.Errorf("the row has no %q: %q", want, row)
		}
	}
	h = startBoxes(t, 100, 30, testBox{host: "a.example.com", fake: quietBox("a.example.com")}, testBox{host: "b.example.com", fake: quietBox("b.example.com")})
	if row := screenRows(h)[1].text; strings.ContainsAny(row, "✖▲") {
		t.Errorf("boxes that need no look are marked: %q", row)
	}
}

// butRow is the row of boxes, and the screen without it: the row alone
// shows the boxes at the back.
func (h *harness) butRow() (row, rest string) {
	var page []string
	for y, r := range screenRows(h) {
		if y == 1 {
			row = r.text
			continue
		}
		page = append(page, r.text)
	}
	return row, strings.Join(page, "\n")
}

// quietBox is a box that answers, about host, with one app that is
// well and nothing firing.
func quietBox(host string) *demo.Fake {
	f := &demo.Fake{}
	quietOn(f, host)
	return f
}

// quietOn makes f quietBox's.
func quietOn(f *demo.Fake, host string) {
	f.Body("whoami.json", whoamiOf(host, `{"role":"viewer","scope":"box"}`))
	f.Body("apps.json", `{"apps":[{"name":"blog","summary":{"phase":"idle","running":true,"current_version":"7c1e55d0a913","watchdog":"watching"}},{"name":"docs"}]}`)
	f.Body("box-alerts.json", `{"monitor":"on","alerts":[],"silences":[]}`)
}

// TestBackReadRates measures the reads of a run of several boxes over a
// simulated hour, the box's alerts watched, the apps screen in front,
// with a person at the keys and away (the box in front then paused):
// the box in front reads as one box alone does, kind by kind; each box
// at the back reads whoami every MeAlways, its list every AppsEvery and
// its alerts every PausedWatchEvery, and nothing else; brought to the
// front, its alerts are read at the front's pace at once.
func TestBackReadRates(t *testing.T) {
	for _, away := range []bool{false, true} {
		alone := backRates(t, 1, away)[0]
		for _, n := range []int{2, 6} {
			for i, kinds := range backRates(t, n, away) {
				if i == 0 {
					if !maps.Equal(kinds, alone) {
						t.Errorf("away %v, %d boxes: the box in front read %v in the hour, one box alone %v", away, n, kinds, alone)
					}
					continue
				}
				if len(kinds) > 3 || kinds[model.KWhoAmI] > 13 || kinds[model.KApps] < 59 || kinds[model.KApps] > 61 || kinds[model.KBoxAlerts] < 59 || kinds[model.KBoxAlerts] > 61 {
					t.Errorf("away %v, %d boxes: box %d at the back read %v in the hour", away, n, i, kinds)
				}
			}
		}
	}
}

// backRates is each box's reads of a run of n boxes over the hour, by
// kind.
func backRates(t *testing.T, n int, away bool) []map[model.Kind]int {
	var boxes []testBox
	for i := range n {
		host := "box" + strconv.Itoa(i) + ".example.com"
		f := &demo.Fake{}
		f.Body("whoami.json", whoamiOf(host, `{"role":"viewer","scope":"box"}`))
		boxes = append(boxes, testBox{host: host, fake: f})
	}
	h := startBoxes(t, 100, 30, boxes...)
	if n > 1 {
		h.within("2")
		h.first()
	}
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
	var all []map[model.Kind]int
	for i, b := range boxes {
		calls := slices.Clone(b.fake.Calls[from[i]:])
		kinds := map[model.Kind]int{}
		for _, c := range calls {
			kinds[c.Job.Kind]++
		}
		t.Logf("away %v, %d boxes, box %d: %d reads in the hour, %.3f a second (whoami %d, list %d, box alerts %d)", away, n, i, len(calls), float64(len(calls))/3600, kinds[model.KWhoAmI], kinds[model.KApps], kinds[model.KBoxAlerts])
		all = append(all, kinds)
	}
	if n > 1 {
		// Box 1 to the front a second after its alerts were read at the
		// back's pace: the next read is due at the front's.
		alerts := func() int {
			return len(slices.DeleteFunc(slices.Clone(boxes[1].fake.Calls), func(c demo.Call) bool { return c.Job.Kind != model.KBoxAlerts }))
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
			t.Errorf("away %v, %d boxes: box 1, brought to the front, read its alerts %s later", away, n, waited)
		}
	}
	return all
}

// TestBackReadRatesAppViewer: a person with app grants alone, an app's
// screen open on a box that then goes to the back: over the hour that
// box reads whoami, the list and each watched app's alerts at a paused
// run's pace, the open app's among them (a read or two at its own pace
// already due as it left), and nothing else.
func TestBackReadRatesAppViewer(t *testing.T) {
	var boxes []testBox
	for _, host := range []string{"a.example.com", "b.example.com"} {
		f := quietBox(host)
		f.Body("whoami.json", whoamiOf(host, `{"role":"viewer","scope":"app:blog"},{"role":"viewer","scope":"app:docs"}`))
		boxes = append(boxes, testBox{host: host, fake: f})
	}
	h := startBoxes(t, 100, 30, boxes...).first()
	h.within(":", "status blog", tcell.KeyEnter)
	if h.top().Screen != model.ScreenApp {
		t.Fatalf("blog's screen not open: %v", h.top())
	}
	h.within(tcell.KeyRight)
	start, from := h.now, len(boxes[0].fake.Calls)
	for sec := 1; sec <= 3600; sec++ {
		h.now = start.Add(time.Duration(sec) * time.Second)
		if sec%60 == 0 {
			for _, b := range h.u.boxes {
				b.S.Engine.Touch(h.now)
			}
		}
		h.pumpUnseen()
	}
	kinds, apps := map[model.Kind]int{}, map[string]int{}
	for _, c := range boxes[0].fake.Calls[from:] {
		kinds[c.Job.Kind]++
		if c.Job.Kind == model.KAlerts {
			apps[c.Job.App]++
		}
	}
	t.Logf("a at the back: %v, alerts %v", kinds, apps)
	if len(kinds) > 3 || kinds[model.KWhoAmI] > 13 || kinds[model.KApps] < 59 || kinds[model.KApps] > 61 || apps["blog"] < 59 || apps["blog"] > 63 || apps["docs"] < 59 || apps["docs"] > 63 {
		t.Errorf("a at the back read %v, alerts %v, in the hour", kinds, apps)
	}
}

// TestBackBoxLeavesFront: a stop, a role taken away and an answer about
// another key, each on the box at the back, leave the screen of the box
// in front byte for byte as a run without them draws it, but for the
// row of boxes; there the box at the back is marked for a stop.
func TestBackBoxLeavesFront(t *testing.T) {
	refused := &model.Failure{Kind: model.FailSignedOut, Message: demo.ProdHost + " did not accept your key"}
	for _, c := range []struct {
		name   string
		fault  func(*demo.Fake)
		marked bool
	}{
		{"a stop", func(f *demo.Fake) { f.Set("whoami", refused); f.Set("apps", refused) }, true},
		{"a role taken away", func(f *demo.Fake) {
			f.Body("whoami.json", whoamiOf(demo.ProdHost, `{"role":"viewer","scope":"app:blog"}`))
		}, false},
		{"another key", func(f *demo.Fake) {
			f.Body("whoami.json", strings.Replace(otherKey, demo.Host, demo.ProdHost, 1))
		}, true},
	} {
		run := func(fault func(*demo.Fake)) (*harness, []drawnRow) {
			boxes := sampleBoxes(2)
			boxes[1].fake.Body("box-alerts.json", `{"monitor":"on","alerts":[],"silences":[]}`)
			boxes[1].fake.Body("apps.json", `{"apps":[{"name":"blog"}]}`)
			h := startBoxes(t, 100, 30, boxes...).first()
			h.within("1")
			if fault != nil {
				fault(boxes[1].fake)
			}
			for range 6 {
				h.now = h.now.Add(time.Minute)
				h.within()
			}
			return h, screenRows(h)
		}
		_, want := run(nil)
		h, got := run(c.fault)
		for y := range want {
			if y != 1 && got[y].text != want[y].text {
				t.Errorf("%s at the back: row %d of the screen is\n%q, not\n%q", c.name, y, got[y].text, want[y].text)
			}
		}
		if marked := strings.Contains(got[1].text, demo.ProdHost+" ✖"); marked != c.marked {
			t.Errorf("%s at the back: the row is %q", c.name, got[1].text)
		}
		if c.marked && h.u.boxes[1].S.Engine.Stopped() == model.Running {
			t.Errorf("%s at the back: the box did not stop", c.name)
		}
	}
}

// TestArrivingOnAShutTab: ← → keep the tab; on a box where the person
// may not view it, apps comes to the front and the : line's row says
// why, as a role taken away does. The box left keeps its tab's screens.
func TestArrivingOnAShutTab(t *testing.T) {
	boxes := sampleBoxes(3)
	h := startBoxes(t, 100, 30, boxes[0], boxes[2]).first()
	h.within("1")
	h.within(tcell.KeyRight)
	var says string
	h.loop(func() { says = h.u.shutSays(model.ScreenBox).Text() })
	if crumb := screenRows(h)[3].text; h.tab() != model.ScreenApps || !strings.Contains(crumb, says) {
		t.Fatalf("on shop, where the box tab is shut: tab %v, %q", h.tab(), crumb)
	}
	h.within(tcell.KeyLeft, "1")
	if h.top().Screen != model.ScreenBox {
		t.Fatalf("back on dev, 1 opens %v", h.top())
	}
	h.within(tcell.KeyRight, "4")
	if h.tab() != model.ScreenApps {
		t.Fatalf("on shop, 4 opens %v", h.tab())
	}
}

// TestEachBoxKeepsItsPlaces: each (box, tab) keeps its own stack and
// table cursor; ← → bring each back as it was left.
func TestEachBoxKeepsItsPlaces(t *testing.T) {
	h := startBoxes(t, 100, 30, sampleBoxes(2)...).first()
	h.within("2", tcell.KeyDown, tcell.KeyDown)
	h.within(tcell.KeyRight, ":", "status blog", tcell.KeyEnter)
	h.within(tcell.KeyLeft)
	if h.top().Screen != model.ScreenApps {
		t.Fatalf("back on dev: %v", h.top())
	}
	h.within(tcell.KeyEnter)
	if v := h.top(); v.Screen != model.ScreenApp || v.App != "queue" {
		t.Fatalf("enter on dev's list, its cursor kept on the third row: %v", v)
	}
	h.within(tcell.KeyRight)
	if v := h.top(); v.Screen != model.ScreenApp || v.App != "blog" {
		t.Fatalf("back on prod: %v", v)
	}
	h.within(tcell.KeyEscape, ":", "box d", tcell.KeyEnter)
	if v := h.top(); v.App != "queue" || h.u.at != 0 {
		t.Fatalf(":box d: box %d, %v", h.u.at, v)
	}
}

// TestBoxWord: :box takes a whole name (example.com beside
// example.com.au), the leading labels the row shows (dev beside dev2),
// or a leading part that begins no other name;
// one that begins several, or none, moves nothing and says so.
func TestBoxWord(t *testing.T) {
	hosts := []string{"dev.example.com", "dev2.example.com", "prod.example.com", "example.com", "example.com.au"}
	var boxes []testBox
	for _, host := range hosts {
		boxes = append(boxes, testBox{host: host, fake: quietBox(host)})
	}
	h := startBoxes(t, 100, 30, boxes...)
	for _, c := range []struct {
		word string
		at   int
		says string
	}{
		{"dev2", 1, ""}, {"dev", 0, ""}, {"p", 2, ""}, {"dev.example.com", 0, ""}, {"example.com", 3, ""}, {"example.com.", 4, ""}, {"de", 4, `"de" begins 2 boxes' names`}, {"x", 4, `no box "x"`},
	} {
		h.within(":", "box "+c.word, tcell.KeyEnter)
		h.within()
		if h.u.at != c.at {
			t.Errorf(":box %s: box %d in front, want %d", c.word, h.u.at, c.at)
		}
		if c.says != "" && !strings.Contains(screenRows(h)[3].text, c.says) {
			t.Errorf(":box %s says %q", c.word, screenRows(h)[3].text)
		}
		h.within(tcell.KeyEscape)
	}
}

// TestStopsAreTheBoxs: r and the reset after another key act on the box
// in front alone. r on a refusing box signs afresh for it, not for the
// other; another key on the box in front empties its tabs and keeps the
// run's tab, and the other box's screens are as they were left.
func TestStopsAreTheBoxs(t *testing.T) {
	boxes := sampleBoxes(4)
	resigned := [2]int{}
	dev, staging := boxes[0], boxes[3]
	dev.resign, staging.resign = func() { resigned[0]++ }, func() { resigned[1]++ }
	h := startBoxes(t, 100, 30, dev, staging).first()
	h.within(":", "status ledger", tcell.KeyEnter)
	h.within("6", tcell.KeyRight)
	if h.top().Screen != model.ScreenRefused {
		t.Fatalf("on staging: %v", h.top())
	}
	h.now = h.now.Add(10 * time.Second)
	h.within("r")
	if resigned != [2]int{0, 1} {
		t.Fatalf("r on staging signed afresh %v times (dev, staging)", resigned)
	}
	staging.fake.Set("whoami", nil)
	staging.fake.Set("apps", nil)
	staging.fake.Body("whoami.json", strings.Replace(otherKey, demo.Host, demo.StagingHost, 1))
	h.now = h.now.Add(10 * time.Second)
	h.within("r")
	if h.u.front().S.Engine.Stopped() != model.NotThisKey || h.top().Screen != model.ScreenRefused || h.tab() != model.ScreenMe {
		t.Fatalf("staging, answering about another key: %v, %v, tab %v", h.u.front().S.Engine.Stopped(), h.top(), h.tab())
	}
	h.within(tcell.KeyLeft, "2")
	if v := h.top(); v.Screen != model.ScreenApp || v.App != "ledger" {
		t.Fatalf("dev after another key on staging: %v", v)
	}

	// On a tab the forgotten roles do not let the person view, the
	// refusal comes on apps, not the shut tab's sentence over an empty
	// list.
	h.within("1", tcell.KeyRight)
	if h.top().Screen != model.ScreenRefused || h.tab() != model.ScreenApps {
		t.Fatalf("staging from dev's box tab: %v, tab %v", h.top(), h.tab())
	}
	h.within(tcell.KeyLeft)
	staging.fake.Body("whoami.json", whoamiOf(demo.StagingHost, `{"role":"viewer","scope":"box"}`))
	h.within("1")
	dev.fake.Body("whoami.json", strings.Replace(otherKey, demo.Host, demo.DevHost, 1))
	h.now = h.now.Add(model.MeAlways)
	h.within()
	if h.top().Screen != model.ScreenRefused || h.tab() != model.ScreenApps {
		t.Fatalf("another key on dev, its box tab in front: %v, tab %v", h.top(), h.tab())
	}
}

// TestOneBellForTheRun: the bell rings once for a new alert on any box,
// and no box's within RingFloor of the last any box rang: one owed is
// rung when the floor ends.
func TestOneBellForTheRun(t *testing.T) {
	scr := &beeps{sizedSim: sizedSim{tcell.NewSimulationScreen("UTF-8"), 100, 30}}
	boxes := sampleBoxes(2)
	h := startBoxesOn(t, scr, boxes...).first()
	h.on(func() { h.u.Bell = true })
	bells := func() (n int) { h.on(func() { n = scr.n }); return n }
	h.within(tcell.KeyRight)
	start := h.now
	boxes[0].fake.Body("box-alerts.json", boxAlerts(alertRow("disk_low", "critical", h.now)))
	boxes[1].fake.Body("box-alerts.json", boxAlerts(alertRow("disk_full", "critical", h.now)))
	h.watchNext()
	if n := bells(); n != 1 {
		t.Fatalf("a new alert on prod rang %d bells", n)
	}
	h.within(tcell.KeyLeft)
	if n := bells(); n != 1 {
		t.Fatalf("dev's new alert, %s after prod's bell, rang %d bells in all", h.now.Sub(start), n)
	}
	h.now = start.Add(model.RingFloor + model.WatchEvery)
	h.within()
	if n := bells(); n != 2 {
		t.Fatalf("after the floor, %d bells in all", n)
	}
}

// TestSeveralBoxesHelp: help in a run of several boxes lists ← →,
// :box <name>, :all and :boxes, and the row with all; over all's own
// screens, all's keys, each as allKeys says it; help in a run of one
// lists none of them.
func TestSeveralBoxesHelp(t *testing.T) {
	h := startBoxes(t, 60, 16, sampleBoxes(2)...)
	var help string
	h.within("?")
	h.loop(func() { help = h.u.help() })
	h.within(tcell.KeyEscape)
	for _, want := range []string{"\n ← →", "\n box <name>", "\n all ", "\n boxes ", "\nBOXES   all, then every box", "on the row under the boxes",
		"KEYS OF THE SCREEN BELOW\n" + listKeys(allKeys, model.ScreenBox) + "\n", " c                   the motel command for the row's box",
		"with its backups or rules while all's tab 4 or 5 is", "ctrl-r asks every box again, and the other keys of a box do nothing", "a : word that takes an app, or metrics alone, says ←→ to one box first"} {
		if !strings.Contains(help, want) {
			t.Errorf("help of a run of several boxes, over all, has no %q", want)
		}
	}
	h.within(tcell.KeyRight)
	h.loop(func() { help = h.u.help() })
	if !strings.Contains(help, "KEYS OF THE SCREEN BELOW\n"+listKeys(keyTable(true), model.ScreenApps)+"\n") {
		t.Errorf("help over dev does not list its keys:\n%s", help)
	}
	one := start(t, 60, 16, nil)
	one.loop(func() { help = one.u.help() })
	for _, not := range []string{"← →", "box <name>", "BOXES", "\n all ", "\n boxes "} {
		if strings.Contains(help, not) {
			t.Errorf("help of a run of one box has %q", not)
		}
	}
	if !strings.Contains(listKeys(keyTable(true), model.ScreenRefused), "← →") {
		t.Error("a stop's help does not list ← →")
	}
}

// TestBoxScreens renders a run of several boxes at the three sizes:
// opening on all, the row marked; apps on prod, the second box; a stop
// in front (staging); names too long for the row, a window of them. Who
// am I, the box screen, an app and help over all at the smallest; and
// each tab under all, c's command of a row's box and an app one box
// lists opened from all, at the smallest and the largest.
func TestBoxScreens(t *testing.T) {
	long := func() []testBox {
		var out []testBox
		for _, n := range []string{"alpha-eu-west", "bravo-eu-west", "charlie-us-east", "delta-us-east", "echo-ap-south", "foxtrot-ap-south"} {
			out = append(out, testBox{host: n + ".example.com", fake: quietBox(n + ".example.com")})
		}
		return out
	}
	// prod's alerts the hostile app's: box text in the merged cells.
	hostileAlerts := func() []testBox {
		boxes := sampleBoxes(2)
		body, err := os.ReadFile("demo/fixtures/alerts/hostile.json")
		if err != nil {
			t.Fatal(err)
		}
		boxes[1].fake.Body("box-alerts.json", string(body))
		return boxes
	}
	cases := []struct {
		name  string
		boxes func() []testBox
		keys  []any
		sizes [][2]int
	}{
		{"boxes-start", func() []testBox { return sampleBoxes(6) }, nil, nil},
		{"boxes-prod-apps", func() []testBox { return sampleBoxes(6) }, []any{"2", tcell.KeyRight, tcell.KeyRight}, nil},
		{"boxes-stop", func() []testBox { return sampleBoxes(6) }, []any{"2", tcell.KeyRight, tcell.KeyRight, tcell.KeyRight, tcell.KeyRight}, nil},
		{"boxes-window", long, []any{"2", tcell.KeyRight, tcell.KeyRight, tcell.KeyRight, tcell.KeyRight}, nil},
		{"boxes-me", func() []testBox { return sampleBoxes(2) }, []any{tcell.KeyRight, tcell.KeyRight, "6"}, [][2]int{{60, 16}}},
		{"boxes-box", func() []testBox { return sampleBoxes(2) }, []any{tcell.KeyRight, tcell.KeyRight, "1"}, [][2]int{{60, 16}}},
		{"boxes-help", func() []testBox { return sampleBoxes(2) }, []any{"?"}, [][2]int{{60, 16}}},
		{"boxes-app", func() []testBox { return sampleBoxes(2) }, []any{"2", tcell.KeyRight, tcell.KeyRight, tcell.KeyEnter}, [][2]int{{60, 16}}},
		{"boxes-all-apps", func() []testBox { return sampleBoxes(6) }, []any{"2"}, [][2]int{{60, 16}, {100, 30}}},
		{"boxes-all-alerts", func() []testBox { return sampleBoxes(6) }, []any{"3"}, [][2]int{{60, 16}, {100, 30}}},
		{"boxes-all-alerts-hostile", hostileAlerts, []any{"3"}, [][2]int{{60, 16}, {100, 30}}},
		{"boxes-all-backups", func() []testBox { return sampleBoxes(6) }, []any{"4"}, [][2]int{{60, 16}, {100, 30}}},
		{"boxes-all-rules", func() []testBox { return sampleBoxes(6) }, []any{"5"}, [][2]int{{60, 16}, {100, 30}}},
		{"boxes-all-me", func() []testBox { return sampleBoxes(6) }, []any{"6"}, [][2]int{{60, 16}, {100, 30}}},
		{"boxes-all-command", func() []testBox { return sampleBoxes(6) }, []any{"j", "c"}, [][2]int{{60, 16}, {100, 30}}},
	}
	for _, c := range cases {
		szs := c.sizes
		if szs == nil {
			szs = [][2]int{{60, 16}, {80, 24}, {100, 30}}
		}
		for _, sz := range szs {
			name := c.name + "-" + strconv.Itoa(sz[0]) + "x" + strconv.Itoa(sz[1])
			t.Run(name, func(t *testing.T) {
				h := startBoxes(t, sz[0], sz[1], c.boxes()...)
				// Every box's first reads, then the keys.
				h.within()
				h.within(c.keys...)
				golden(t, name, h.screen())
			})
		}
	}
}

// typed is send, with each string of more than one rune typed at one
// frame, as a paste is.
func (h *harness) typed(keys ...any) {
	for _, k := range keys {
		w, ok := k.(string)
		if !ok || len(w) < 2 {
			h.send(k)
			continue
		}
		h.on(func() {
			for _, r := range w {
				if ev := h.u.key(tcell.NewEventKey(tcell.KeyRune, r, tcell.ModNone)); ev != nil {
					if p := h.u.App.GetFocus(); p != nil {
						p.InputHandler()(ev, func(p2 tview.Primitive) { h.u.App.SetFocus(p2) })
					}
				}
			}
		})
	}
}

// TestAlertAtTheBack: an alert that begins on the box at the back marks
// it in the row and rings the run's bell, once; the box in front's
// screen is as it is in a twin run where nothing begins there.
func TestAlertAtTheBack(t *testing.T) {
	run := func(begins bool) (rows []string, rest string, bells int) {
		scr := &beeps{sizedSim: sizedSim{tcell.NewSimulationScreen("UTF-8"), 100, 30}}
		a, b := quietBox("a.example.com"), quietBox("b.example.com")
		h := startBoxesOn(t, scr, testBox{host: "a.example.com", fake: a}, testBox{host: "b.example.com", fake: b}).first()
		h.on(func() { h.u.Bell = true })
		h.within()
		if begins {
			b.Body("box-alerts.json", boxAlerts(alertRow("disk_full", "critical", h.now)))
		}
		for range 3 {
			h.now = h.now.Add(model.PausedWatchEvery)
			h.within()
			row, _ := h.butRow()
			rows = append(rows, strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(row), "←→ box")))
		}
		_, rest = h.butRow()
		h.on(func() { bells = scr.n })
		return rows, rest, bells
	}
	rows, rest, bells := run(true)
	twinRows, twin, twinBells := run(false)
	if rows[0] != "all  [a.example.com]  b.example.com ✖" || bells != 1 {
		t.Errorf("an alert begun at the back: rows %q, %d bells; want b marked ✖ and one bell", rows, bells)
	}
	if twinRows[2] != "all  [a.example.com]  b.example.com" || twinBells != 0 {
		t.Errorf("nothing begun at the back: rows %q, %d bells", twinRows, twinBells)
	}
	if rest != twin {
		t.Errorf("the screen in front changed for an alert at the back:\n%s\nnot\n%s", rest, twin)
	}
}

// never is a box that never answers: its reads wait until the run ends.
type never struct{ model.Client }

func (never) WhoAmI(ctx context.Context) (model.Got[wire.WhoAmI], error) {
	<-ctx.Done()
	return model.Got[wire.WhoAmI]{}, ctx.Err()
}

func (never) Apps(ctx context.Context) (model.Got[[]string], error) {
	<-ctx.Done()
	return model.Got[[]string]{}, ctx.Err()
}

// TestBoxNotAnswering: the screen opens on all, before any box
// answers. A box that has never answered is not marked while its first
// read waits, its row asking, is marked ✖ once it ends with no answer,
// and is not once the box answers. Under Run, with a box whose reads
// never end, keys work meanwhile.
func TestBoxNotAnswering(t *testing.T) {
	down := quietBox("b.example.com")
	down.Set("whoami", &model.Failure{Kind: model.FailNoAnswer, Message: "b.example.com did not answer"})
	down.Set("apps", &model.Failure{Kind: model.FailNoAnswer, Message: "b.example.com did not answer"})
	h := startBoxes(t, 80, 24, testBox{host: "a.example.com", fake: quietBox("a.example.com")}, testBox{host: "b.example.com", fake: down})
	if row, _ := h.butRow(); !strings.Contains(row, "b.example.com ✖") {
		t.Errorf("after its first read got no answer: %q", row)
	}
	down.Set("whoami", nil)
	down.Set("apps", nil)
	h.now = h.now.Add(time.Minute)
	h.within()
	if row, _ := h.butRow(); strings.Contains(row, "✖") || len(down.Calls) < 2 {
		t.Errorf("once b answers (%d reads): %q", len(down.Calls), row)
	}

	now := t0
	var mu sync.Mutex
	clock := lockedClock{&mu, &now}
	up := quietBox("a.example.com")
	up.Now = clock.Now
	mk := func(host string) *model.Session {
		return &model.Session{Host: host, Version: "v0.7.0", Key: demo.Key, Now: clock.Now, Engine: model.NewEngine(t0),
			TokenExpires: func() time.Time { return t0.Add(9 * time.Minute) }}
	}
	scr := &shownSim{sizedSim: &sizedSim{tcell.NewSimulationScreen("UTF-8"), 80, 24}, shown: make(chan struct{}, 1)}
	started := make(chan struct{})
	o := Options{Session: mk("a.example.com"), Client: up, More: []Box{{Session: mk("b.example.com"), Client: never{}}},
		Clock: clock, Screen: scr, Started: func() { close(started) }}
	v := Prime(context.Background(), o)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	go func() { _, err := Run(ctx, o, v); done <- err }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	<-started
	shows := func(what string, want ...string) {
		t.Helper()
		var got string
		for range 500 {
			got = scr.frame()
			if !slices.ContainsFunc(want, func(w string) bool { return !strings.Contains(got, w) }) {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("%s: no %q on\n%s", what, want, got)
	}
	shows("the screen open", "[all]  a.example.com  b.example.com  ", "b.example.com asking…", "a.example.com live")
	scr.InjectKey(tcell.KeyRune, '6', tcell.ModNone)
	shows("6 under all", "[6 me]", "alice@example.com")
	scr.InjectKey(tcell.KeyRight, 0, tcell.ModNone)
	shows("→ to a", "all  [a.example.com]  b.example.com  ", "[6 me]")
	scr.InjectKey(tcell.KeyRight, 0, tcell.ModNone)
	shows("→ to b", "a.example.com  [b.example.com]")
	scr.InjectKey(tcell.KeyLeft, 0, tcell.ModNone)
	scr.InjectKey(tcell.KeyLeft, 0, tcell.ModNone)
	shows("← ← to all", "[all]  a.example.com  b.example.com  ", "[6 me]")
}

// lockedClock is fixedClock for a test whose clock is read by Run's
// goroutines.
type lockedClock struct {
	mu *sync.Mutex
	t  *time.Time
}

func (c lockedClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return *c.t
}

func (c lockedClock) After(time.Duration) <-chan time.Time { return nil }

// TestShutTabNeverAsked: under Run, its reads on their own goroutines,
// 1 on dev, → to shop, where the box tab is shut, and ← back, many
// times: shop is never asked for what that tab reads.
func TestShutTabNeverAsked(t *testing.T) {
	sb := sampleBoxes(3)
	dev, shop := sb[0], sb[2]
	now := t0
	var mu sync.Mutex
	clock := lockedClock{&mu, &now}
	dev.fake.Now, shop.fake.Now = clock.Now, clock.Now
	mk := func(host string) *model.Session {
		return &model.Session{Host: host, Version: "v0.7.0", Key: demo.Key, Now: clock.Now, Engine: model.NewEngine(t0),
			TokenExpires: func() time.Time { return t0.Add(9 * time.Minute) }}
	}
	scr := &shownSim{sizedSim: &sizedSim{tcell.NewSimulationScreen("UTF-8"), 100, 30}, shown: make(chan struct{}, 1)}
	started := make(chan struct{})
	o := Options{Session: mk(dev.host), Client: dev.fake, More: []Box{{Session: mk(shop.host), Client: shop.fake}},
		Clock: clock, Screen: scr, Started: func() { close(started) }}
	v := Prime(context.Background(), o)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	go func() { _, err := Run(ctx, o, v); done <- err }()
	<-started
	for range 300 {
		scr.InjectKey(tcell.KeyRune, '1', tcell.ModNone)
		scr.InjectKey(tcell.KeyRight, 0, tcell.ModNone)
		time.Sleep(time.Millisecond)
		scr.InjectKey(tcell.KeyLeft, 0, tcell.ModNone)
		time.Sleep(time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	for _, c := range shop.fake.Calls {
		switch c.Job.Kind {
		case model.KBox, model.KBackups, model.KBoxRules, model.KBoxSeries:
			t.Errorf("shop, where the box tab is shut, was asked for %v", c.Job)
		}
	}
}

// TestScrollPerBox: each box keeps its own scroll of a paged view.
func TestScrollPerBox(t *testing.T) {
	h := startBoxes(t, 60, 16, sampleBoxes(2)...).first()
	h.within("6", tcell.KeyDown, tcell.KeyDown, tcell.KeyDown)
	off := func() (r int) { h.loop(func() { r, _ = h.u.page.GetScrollOffset() }); return r }
	dev := off()
	h.within(tcell.KeyRight)
	prod := off()
	h.within(tcell.KeyLeft)
	if again := off(); dev == 0 || prod != 0 || again != dev {
		t.Errorf("scrolled: dev %d, prod %d, dev again %d", dev, prod, again)
	}
}

// TestFilterPerBox: the / filter is the box's it was typed on.
func TestFilterPerBox(t *testing.T) {
	h := startBoxes(t, 80, 24, sampleBoxes(2)...).first()
	h.within("2", "/", "qu", tcell.KeyEnter, tcell.KeyRight)
	if s := h.screen(); !strings.Contains(s, "billing") {
		t.Errorf("prod's list filtered by dev's filter:\n%s", s)
	}
	h.within(tcell.KeyLeft)
	if s := h.screen(); strings.Contains(s, "ledger") || !strings.Contains(s, "queue") {
		t.Errorf("dev's filter lost:\n%s", s)
	}
}

// TestSigningNamesTheBox: a token signed for the box at the back is
// said in the title bar, naming that box.
func TestSigningNamesTheBox(t *testing.T) {
	h := startBoxes(t, 100, 30, testBox{host: "a.example.com", fake: quietBox("a.example.com")}, testBox{host: "b.example.com", fake: quietBox("b.example.com")})
	h.on(func() { h.u.boxes[1].S.Signing, h.u.boxes[1].S.SigningAt = true, h.now.Add(-model.WaitingAfter) })
	if top := screenRows(h)[0].text; !strings.Contains(top, "for the key to sign for b.example.com") {
		t.Errorf("the title bar while b signs: %q", top)
	}
}

// TestKeyTouchesEveryBox: a key is a key for every box: one brought to
// the front after ten minutes of keys on another is not paused.
func TestKeyTouchesEveryBox(t *testing.T) {
	h := startBoxes(t, 100, 30, testBox{host: "a.example.com", fake: quietBox("a.example.com")}, testBox{host: "b.example.com", fake: quietBox("b.example.com")}).first()
	for range 11 {
		h.now = h.now.Add(time.Minute)
		h.within("j")
	}
	h.within(tcell.KeyRight)
	if top := screenRows(h)[0].text; strings.Contains(top, "PAUSED") {
		t.Errorf("b, after ten minutes of keys on a: %q", top)
	}
}

// TestOverlayOfTheBox: c on one box, then on another alike but for its
// name, shows the other's command.
func TestOverlayOfTheBox(t *testing.T) {
	h := startBoxes(t, 100, 30, testBox{host: "a.example.com", fake: quietBox("a.example.com")}, testBox{host: "b.example.com", fake: quietBox("b.example.com")}).first()
	h.within("c", tcell.KeyEscape, tcell.KeyRight, "c")
	if s := h.screen(); !strings.Contains(s, "--box b.example.com") || strings.Contains(s, "--box a.example.com") {
		t.Errorf("c on b:\n%s", s)
	}
}

// signsFirst is a box whose first read signs a token with a hardware
// key and waits there: it says so to whatever Run gave its Signing, and
// counts a signature nothing was told of.
type signsFirst struct {
	never
	note   atomic.Pointer[func(bool)]
	untold atomic.Int32
}

func (s *signsFirst) WhoAmI(ctx context.Context) (model.Got[wire.WhoAmI], error) {
	if f := s.note.Load(); f != nil {
		(*f)(true)
	} else {
		s.untold.Add(1)
	}
	return s.never.WhoAmI(ctx)
}

// TestBackSigningSaid: a box of a run of several, as every one, signs
// its first token as Run starts, and the title bar asks for the touch,
// naming it.
func TestBackSigningSaid(t *testing.T) {
	now := t0
	var mu sync.Mutex
	clock := lockedClock{&mu, &now}
	up := quietBox("a.example.com")
	up.Now = clock.Now
	key := demo.Key
	key.Hardware = true
	mk := func(host string) *model.Session {
		return &model.Session{Host: host, Version: "v0.7.0", Key: key, Now: clock.Now, Engine: model.NewEngine(t0),
			TokenExpires: func() time.Time { return t0.Add(9 * time.Minute) }}
	}
	b := &signsFirst{}
	scr := &shownSim{sizedSim: &sizedSim{tcell.NewSimulationScreen("UTF-8"), 100, 30}, shown: make(chan struct{}, 1)}
	started := make(chan struct{})
	o := Options{Session: mk("a.example.com"), Client: up, Clock: clock, Screen: scr, Started: func() { close(started) },
		More: []Box{{Session: mk("b.example.com"), Client: b, Signing: func(f func(bool)) {
			if f == nil {
				b.note.Store(nil)
				return
			}
			b.note.Store(&f)
		}}}}
	v := Prime(context.Background(), o)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	go func() { _, err := Run(ctx, o, v); done <- err }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	<-started
	var got string
	for range 500 {
		if got = scr.frame(); strings.Contains(got, "TOUCH YOUR KEY to sign for b.example.com") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(got, "TOUCH YOUR KEY to sign for b.example.com") || b.untold.Load() != 0 {
		t.Errorf("b signing as Run starts (%d signatures not told):\n%s", b.untold.Load(), got)
	}
}
