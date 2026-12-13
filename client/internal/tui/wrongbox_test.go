package tui

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/smallhoursorg/motel/client/internal/tui/demo"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// walked is the state TestWrongBox's walk keeps by its own count: what
// the row of boxes has in front (-1 for all, else a box), the tab, and
// for each tab of all the box whose view is open over it and the box the
// list's cursor was put on (-1 for none: the first row).
type walked struct {
	row int
	tab int
	of  [6]int
	sel [6]int
}

// flip is a step of TestWrongBox's walk that is no key: a critical alert
// begins to fire on dev, or stops, and the clock moves on to dev's next
// read of its alerts. Firing, dev ranks with prod and comes first.
type flip struct{}

// front is the box whose screen is in front, -1 for all's own screens.
func (w walked) front() int {
	if w.row >= 0 {
		return w.row
	}
	return w.of[w.tab]
}

// TestWrongBox walks two boxes whose every value differs, dev and prod,
// dev listing blog too, a few thousand steps of every key and : word:
// under all, on one box's view opened from all, and on each box in
// front. The walk counts, key by key, where the row of boxes is, the
// tab, the view open over each of all's tabs and the cursor of each of
// all's lists, and which box each key takes: the row's under all, the
// one box listing an app for a word with one (none where two or none
// list it), the box in front otherwise. At each step the screen is that
// count's: the row of boxes, the tab, the cursor, the title naming the
// box in front or all; no value of a box is on the screen but on its
// own row of a list under all or its own view; c names the box it was
// counted for. Every read of an app went to the box counted in front,
// and every other box was asked only for what the back reads (whoami,
// its list, its alerts), its backups or rules while all's tab of them
// is in front, and what ctrl-r there asks every box again for.
func TestWrongBox(t *testing.T) {
	boxes := sampleBoxes(2)
	devListsBlog(boxes[0].fake)
	h := startBoxes(t, 60, 16, boxes...)
	hosts := [2]string{demo.DevHost, demo.ProdHost}
	short := [2]string{"dev", "prod"}
	apps := [2][]string{{"blog", "ledger", "notes", "queue"}, {"api", "billing", "blog", "cron-runner", "docs", "hostile", "images", "mailer", "search", "shop", "status-page", "wiki"}}
	every := slices.Compact(slices.Sorted(slices.Values(append(slices.Clone(apps[0]), apps[1]...))))
	marks := [2][]string{
		{demo.DevHost, "dana@example.org", "ledger", "queue", "1d2e3f4a5b6c", "5e6f7a8b9c0d", "v0.8.2", "9e8d7c6b5a4f", "queue_depth_high"},
		{demo.ProdHost, "alice@example.com", "billing", "hostile", "7c1e55d0a913", "3f9c2a1e8b7d", "watchdog_throttled", "a41c09e2b7d1"},
	}
	alertsTab := map[bool]map[int]string{false: {-1: "3 alerts ✖3", 0: "3 alerts ▲1", 1: "3 alerts ✖2"}, true: {-1: "3 alerts ✖4", 0: "3 alerts ✖2", 1: "3 alerts ✖2"}}
	devAlerts := `{"monitor":"on","alerts":[{"name":"queue_depth_high","severity":"warning","summary":"queue: 4100 jobs waiting for 15m","starts_at":"@-15m","state":"active","app":"queue"}%s],"silences":[]}`
	// order is the lists' order under all: prod, whose throttled app is
	// broken, before dev, which needs a look; dev first while broken too
	// (flip), first among equals in the row.
	order, broken := [2]int{1, 0}, false

	steps := [][]any{
		{tcell.KeyLeft}, {tcell.KeyRight}, {tcell.KeyLeft}, {tcell.KeyRight},
		{tcell.KeyEnter}, {tcell.KeyEnter}, {"d"}, {"g"}, {"t"}, {"l"}, {"r"}, {"/", "e", tcell.KeyEnter}, {"/", "!", tcell.KeyEnter},
		{"s"}, {"w"}, {"p"}, {"n"}, {"j"}, {"k"}, {tcell.KeyUp}, {tcell.KeyDown},
		{tcell.KeyPgUp}, {tcell.KeyPgDn}, {tcell.KeyHome}, {tcell.KeyEnd},
		{"c"}, {"c"}, {"y"}, {"y"}, {tcell.KeyCtrlR},
		{"1"}, {"2"}, {"3"}, {"4"}, {"5"}, {"6"}, {tcell.KeyTab}, {tcell.KeyBacktab},
		{tcell.KeyEscape}, {tcell.KeyEscape}, {"?"}, {"x"}, {flip{}},
	}
	for _, w := range []string{"apps", "whoami", "me", "box", "backups", "alerts", "rules", "metrics", "help", "keys", "metrics 24h",
		"all", "boxes", "box dev", "box p", "box " + demo.ProdHost, "box nosuch", "status nosuch", "status blog", "logs blog"} {
		steps = append(steps, []any{":", w, tcell.KeyEnter})
	}
	// Words naming an app, filled in at each step from the apps of what
	// is in front: every box's under all.
	appWords := []string{"status", "app", "deploys", "logs", "rules", "metrics"}
	for _, w := range appWords {
		steps = append(steps, []any{":", w + " <app>", tcell.KeyEnter}, []any{":", w + " <app>", tcell.KeyEnter})
	}
	// Back to all as often as away from it.
	for range 3 {
		steps = append(steps, []any{":", "all", tcell.KeyEnter})
	}
	// first is walked before the random steps: each case counted below,
	// at least once at a walk's shortest (under the race detector).
	esc := []any{tcell.KeyEscape}
	first := [][]any{
		{"c"}, esc, {"y"}, esc, {"j"}, {flip{}}, {"c"}, esc, {"y"}, esc, {"j"}, {"k"}, {flip{}}, {tcell.KeyCtrlR}, {":", "metrics", tcell.KeyEnter},
		{":", "status blog", tcell.KeyEnter}, {":", "status nosuch", tcell.KeyEnter}, {":", "status ledger", tcell.KeyEnter}, {"d"}, esc, esc,
		{":", "logs billing", tcell.KeyEnter}, esc, {"?"}, esc, esc, {"3"}, {"4"}, {"5"}, {"?"}, esc, {"1"}, {tcell.KeyEnter},
		{":", "all", tcell.KeyEnter}, {"j"}, {tcell.KeyEnter}, {":", "all", tcell.KeyEnter},
	}

	// Every key of a run of several boxes and of all is walked, but q and
	// P, which end it.
	pressed := map[string]bool{":": true}
	for _, s := range steps {
		for _, k := range s {
			switch k := k.(type) {
			case string:
				pressed[strings.Fields(k)[0]] = true
			case tcell.Key:
				pressed[map[tcell.Key]string{tcell.KeyLeft: "←", tcell.KeyRight: "→", tcell.KeyEnter: "enter", tcell.KeyUp: "↑", tcell.KeyDown: "↓",
					tcell.KeyPgUp: "PgUp", tcell.KeyPgDn: "PgDn", tcell.KeyHome: "Home", tcell.KeyEnd: "End", tcell.KeyCtrlR: "ctrl-r",
					tcell.KeyTab: "tab", tcell.KeyBacktab: "shift-tab", tcell.KeyEscape: "esc"}[k]] = true
			}
		}
	}
	for i := range 6 {
		pressed[strconv.Itoa(i+1)] = true
	}
	for _, b := range append(slices.Clone(keyTable(true)), allKeys...) {
		for _, k := range strings.Fields(b.keys) {
			if k != "q" && k != "P" && !pressed[k] {
				t.Errorf("the walk presses no %s (%s)", k, b.what)
			}
		}
	}

	// count is what the walk checked, by name: each must be more than
	// none.
	count := map[string]int{}
	s := walked{row: -1, of: [6]int{-1, -1, -1, -1, -1, -1}, sel: [6]int{-1, -1, -1, -1, -1, -1}}
	rng := rand.New(rand.NewPCG(7, 11))
	var walk []string
	colon := false // the last key pressed began a : word: its notice stands
	for i := range walkSteps {
		keys := slices.Clone(steps[rng.IntN(len(steps))])
		if i < len(first) {
			keys = first[i]
		}
		if w, ok := keys[len(keys)/2].(string); ok && strings.HasSuffix(w, "<app>") {
			from := every
			if s.row >= 0 {
				from = apps[s.row]
			}
			keys[1] = strings.Replace(w, "<app>", from[rng.IntN(len(from))], 1)
		}
		var said []string
		for _, k := range keys {
			switch k := k.(type) {
			case string:
				said = append(said, k)
			case tcell.Key:
				said = append(said, tcell.KeyNames[k])
			default:
				said = append(said, "flip")
			}
		}
		walk = append(walk, strings.Join(said, " "))
		h.now = h.now.Add(time.Duration(rng.IntN(4)) * time.Second)
		seen := [2]int{len(boxes[0].fake.Calls), len(boxes[1].fake.Calls)}
		if _, ok := keys[0].(flip); ok {
			broken = !broken
			body := ""
			order = [2]int{1, 0}
			if broken {
				order, body = [2]int{0, 1}, `,{"name":"disk_full","severity":"critical","summary":"disk 97% full","starts_at":"@-1m","state":"active"}`
			}
			boxes[0].fake.Body("box-alerts.json", fmt.Sprintf(devAlerts, body))
			h.now = h.now.Add(model.PausedWatchEvery + time.Second)
			keys = nil
			count["the order changed"]++
		}
		if len(keys) > 0 {
			colon = keys[0] == ":"
		}
		rowAt := func() int {
			if s.sel[s.tab] >= 0 {
				return s.sel[s.tab]
			}
			return order[0]
		}
		var asked []model.Kind // what ctrl-r under all asks every box for
		cBox := -2             // the box c or y was pressed for, -2 for none
		h.inTime(func() {
			for k := 0; k < len(keys); k++ {
				var allRoot, overlay, prompt bool
				var depth int
				var top model.Screen
				h.loop(func() {
					name, _ := h.u.row2.GetFrontPage()
					prompt = name == "prompt"
					overlay = h.u.overlay != 0
					top, depth = h.u.top().Screen, len(h.u.stack())
					allRoot = h.u.all && h.u.front() == nil && top != model.ScreenHelp
				})
				if prompt {
					// Typed into the : line or the filter, at one frame;
					// its enter runs it.
					word := ""
					if w, ok := keys[k].(string); ok {
						word = w
						h.typed(keys[k])
						k++
					}
					if k < len(keys) {
						h.typed(keys[k])
					}
					s = runWord(s, word, apps, count)
					continue
				}
				key := keys[k]
				h.typed(key)
				switch key {
				case tcell.KeyLeft:
					s.row = map[int]int{-1: 1, 0: -1, 1: 0}[s.row]
				case tcell.KeyRight:
					s.row = map[int]int{-1: 0, 0: 1, 1: -1}[s.row]
				case "1", "2", "3", "4", "5", "6":
					s.tab = int(key.(string)[0] - '1')
				case tcell.KeyTab:
					s.tab = (s.tab + 1) % 6
				case tcell.KeyBacktab:
					s.tab = (s.tab + 5) % 6
				case tcell.KeyEnter:
					if allRoot && !overlay {
						s.row = rowAt()
						count["enter from all, to "+short[s.row]]++
					}
				case "j", tcell.KeyDown, tcell.KeyPgDn, tcell.KeyEnd:
					if r := slices.Index(order[:], rowAt()); allRoot && !overlay && r == 0 {
						s.sel[s.tab] = order[1]
						count["the cursor moved"]++
					}
				case "k", tcell.KeyUp, tcell.KeyPgUp, tcell.KeyHome:
					if r := slices.Index(order[:], rowAt()); allRoot && !overlay && r == 1 {
						s.sel[s.tab] = order[0]
						count["the cursor moved"]++
					}
				case tcell.KeyEscape:
					if s.row < 0 && s.of[s.tab] >= 0 && !overlay && top != model.ScreenHelp && depth == 2 {
						s.of[s.tab] = -1
					}
				case "c", "y":
					switch {
					case allRoot:
						cBox = rowAt()
						s.sel[s.tab] = cBox
					default:
						cBox = s.front()
					}
				case tcell.KeyCtrlR:
					if allRoot {
						count["ctrl-r under all"]++
						for _, j := range allAsked[tabs[s.tab].screen] {
							asked = append(asked, j.Kind)
						}
					}
				}
			}
			h.pumpUnseen()
			h.sync()
		})
		// A : line or a filter left open would take the next step's keys
		// as typing.
		var open bool
		h.loop(func() { name, _ := h.u.row2.GetFrontPage(); open = name == "prompt" })
		if open {
			h.within(tcell.KeyEscape)
		}

		var overlay int
		var top model.Screen
		var depth int
		h.loop(func() { overlay, top, depth = h.u.overlay, h.u.top().Screen, len(h.u.stack()) })
		front := s.front()
		allRoot := s.row < 0 && front < 0 && top != model.ScreenHelp
		fail := func(f string, a ...any) {
			t.Helper()
			t.Fatalf("step %d (%s): "+f+"\nwalk %q", append(append([]any{i, walk[i]}, a...), walk)...)
		}
		rows := screenRows(h)
		if row := rows[1].text; s.row < 0 && !strings.HasPrefix(row, "[all]") || s.row >= 0 && !strings.Contains(row, "["+hosts[s.row]+"]") {
			fail("the row of boxes is %q; the walk says %d", row, s.row)
		}
		if got := strings.NewReplacer("[", "", "]", "").Replace(rows[2].text); !strings.Contains(rows[2].text, "["+strconv.Itoa(s.tab+1)+" ") || !strings.Contains(got, alertsTab[broken][min(s.row, 1)]) {
			fail("the tab row is %q; the walk says tab %d, %q", rows[2].text, s.tab+1, alertsTab[broken][s.row])
		}
		switch {
		case front >= 0 && !strings.Contains(rows[0].text, hosts[front]):
			fail("the title does not name %s: %q", hosts[front], rows[0].text)
		case front < 0 && !strings.Contains(rows[0].text, "· all ·"):
			fail("the title is not all's: %q", rows[0].text)
		}
		// Which rows are a box's: its name at the third cell of a list
		// under all.
		rowOf := func(text string) int {
			r := []rune(text)
			if !allRoot || overlay != 0 || len(r) < 3 {
				return -1
			}
			f := strings.Fields(string(r[2:]))
			for b := range 2 {
				if len(f) > 0 && (f[0] == hosts[b] || f[0] == short[b]) {
					return b
				}
			}
			return -1
		}
		var listed []int
		for y, r := range rows {
			if y == 1 {
				continue
			}
			b := rowOf(r.text)
			if b >= 0 {
				listed = append(listed, b)
			}
			for other := range 2 {
				if other == b || other == front || allRoot && overlay != 0 && other == cBoxOr(cBox, rowAt()) {
					continue
				}
				for _, m := range marks[other] {
					if strings.Contains(r.text, m) {
						fail("%q, of %s, is on row %d, not its own: %q\n%s", m, hosts[other], y, r.text, h.screen())
					}
				}
			}
		}
		if allRoot && overlay == 0 {
			if !slices.Equal(listed, order[:]) {
				fail("the list's rows are %v, not %v:\n%s", listed, order, h.screen())
			}
			if at := cursorRow(h); at != rowAt() {
				fail("the cursor is on %d; the walk says %d:\n%s", at, rowAt(), h.screen())
			}
			count["all, tab "+strconv.Itoa(s.tab+1)]++
			if broken && s.sel[s.tab] >= 0 {
				count["a cursor put on a box, dev first"]++
			}
		}
		on := cBoxOr(cBox, rowAt())
		switch {
		case allRoot && overlay == 1:
			if !strings.Contains(h.screen(), "--box "+hosts[on]) || !strings.Contains(rows[4].text, "command · "+hosts[on]) {
				fail("c under all is not %s's:\n%s", hosts[on], h.screen())
			}
			count["c under all, on "+short[on]]++
		case allRoot && overlay == 2:
			if !strings.Contains(rows[4].text, hosts[on]+"'s answer") {
				fail("y under all is not %s's:\n%s", hosts[on], h.screen())
			}
			count["y under all, on "+short[on]]++
		case overlay == 1 && front >= 0 && !strings.Contains(h.screen(), "--box "+hosts[front]):
			fail("the command does not name %s:\n%s", hosts[front], h.screen())
		case s.row < 0 && front >= 0:
			// A : word's notice stands in the crumb's place.
			if !strings.HasPrefix(rows[3].text, hosts[front]+" › ") && top != model.ScreenHelp && !colon {
				fail("the crumb of %s's view under all is %q", hosts[front], rows[3].text)
			}
			count["a view of "+short[front]+" under all"]++
			if depth > 2 {
				count["deeper than an app under all"]++
			}
		case s.row >= 0:
			count["on "+short[s.row]]++
		case top == model.ScreenHelp:
			count["help under all"]++
		}
		for j, b := range boxes {
			for _, c := range b.fake.Calls[seen[j]:] {
				switch {
				case j == front && (c.Job.App == "" || slices.Contains(apps[j], c.Job.App)):
				case c.Job.App != "":
					fail("%s was asked for %v; the walk has %d in front", hosts[j], c.Job, front)
				case c.Job.Kind == model.KWhoAmI || c.Job.Kind == model.KApps || c.Job.Kind == model.KBoxAlerts || slices.Contains(asked, c.Job.Kind):
				case allRoot && (s.tab == 3 && c.Job.Kind == model.KBackups || s.tab == 4 && c.Job.Kind == model.KBoxRules):
					count["tab "+strconv.Itoa(s.tab+1)+" read at the back under all"]++
				default:
					fail("%s, at the back, was asked for %v", hosts[j], c.Job)
				}
			}
		}
	}
	names := []string{"enter from all, to dev", "enter from all, to prod", "the cursor moved", "ctrl-r under all",
		"c under all, on dev", "c under all, on prod", "y under all, on dev", "y under all, on prod",
		"a view of dev under all", "a view of prod under all", "deeper than an app under all", "on dev", "on prod", "help under all",
		"tab 4 read at the back under all", "tab 5 read at the back under all",
		"a word to dev under all", "a word to prod under all", "a word on two boxes", "a word on no box", ":metrics alone under all",
		"the order changed", "a cursor put on a box, dev first"}
	for tab := range 6 {
		names = append(names, "all, tab "+strconv.Itoa(tab+1))
	}
	for _, n := range names {
		t.Logf("%s: %d", n, count[n])
		if count[n] == 0 {
			t.Errorf("the walk checked no %s", n)
		}
	}
}

// cBoxOr is c, unless it is -2 (no c or y this step): then or.
func cBoxOr(c, or int) int {
	if c == -2 {
		return or
	}
	return c
}

// runWord is the walk's count of a : word run: where it moves the row
// of boxes, the tab and all's views.
func runWord(s walked, word string, apps [2][]string, count map[string]int) walked {
	f := strings.Fields(word)
	if len(f) == 0 {
		return s
	}
	tabOf := map[string]int{"box": 0, "apps": 1, "alerts": 2, "backups": 3, "rules": 4, "whoami": 5, "me": 5}
	if tab, ok := tabOf[f[0]]; ok && len(f) == 1 {
		s.tab = tab
		if s.row < 0 {
			s.of[tab] = -1
		}
		return s
	}
	switch {
	case f[0] == "all":
		s.row = -1
	case f[0] == "boxes":
		s.row, s.tab, s.of[0] = -1, 0, -1
	case f[0] == "box" && f[1] == "dev":
		s.row = 0
	case f[0] == "box" && f[1] != "nosuch":
		s.row = 1
	case f[0] == "metrics" && len(f) == 1 && s.row < 0:
		count[":metrics alone under all"]++
	case f[0] == "metrics" && len(f) == 1:
		s.tab = 0
	case slices.Contains([]string{"status", "app", "deploys", "logs", "rules", "metrics"}, f[0]):
		var on []int
		for b := range 2 {
			if slices.Contains(apps[b], f[1]) {
				on = append(on, b)
			}
		}
		switch {
		case s.row >= 0 && slices.Contains(on, s.row):
			s.tab = 1
		case s.row >= 0:
		case len(on) == 1:
			s.tab, s.of[1] = 1, on[0]
			count["a word to "+[]string{"dev", "prod"}[on[0]]+" under all"]++
		case len(on) == 2:
			count["a word on two boxes"]++
		default:
			count["a word on no box"]++
		}
	}
	return s
}

// cursorRow is the box of the row the list's cursor is on under all:
// the reversed row, by its name.
func cursorRow(h *harness) int {
	at := -1
	h.loop(func() {
		w, hgt := h.scr.Size()
		for y := 4; y < hgt; y++ {
			if _, st, _ := h.scr.Get(2, y); attrOf(st)&tcell.AttrReverse != 0 {
				r := cellRow(h.scr, y, 2, w).text
				for b, names := range [2][2]string{{demo.DevHost, "dev "}, {demo.ProdHost, "prod "}} {
					if strings.HasPrefix(r, names[0]) || strings.HasPrefix(r+" ", names[1]) {
						at = b
					}
				}
			}
		}
	})
	return at
}

func attrOf(st tcell.Style) tcell.AttrMask {
	_, _, a := st.Decompose()
	return a
}

// devListsBlog is the sample dev listing blog too, as prod does, with
// values of its own and its logs refused.
func devListsBlog(dev *demo.Fake) {
	dev.Body("apps.json", `{"apps":[{"name":"blog","summary":{"phase":"idle","running":true,"current_version":"5e6f7a8b9c0d","watchdog":"watching"}},`+
		`{"name":"ledger","summary":{"phase":"idle","running":true,"current_version":"1d2e3f4a5b6c","watchdog":"watching"}},{"name":"notes"},{"name":"queue"}]}`)
	dev.Body("status/blog.json", `{"app":"blog","phase":"idle","running":true,"current_version":"5e6f7a8b9c0d","caps":{"memory_max":536870912},"watchdog":{"state":"watching"},`+
		`"deploys":[{"version":"5e6f7a8b9c0d","status":"succeeded","deployed_by":"github:example-dev/blog@refs/heads/trunk","started_at":"@-2h","finished_at":"@-2h"}]}`)
	dev.Body("alerts/blog.json", `{"monitor":"on","alerts":[]}`)
	dev.Set("logs:blog", &model.Failure{Kind: model.FailForbidden, Message: demo.DevHost + " refused: you hold no logs grant on blog"})
}
