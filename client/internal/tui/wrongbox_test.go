package tui

import (
	"cmp"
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
// the row of boxes has in front (-1 for all, else a box), the tab, for
// each tab of all the row the list's cursor was put on ("" for none: the
// first row), the box c's or y's overlay under all was opened on, and
// all's / filter.
type walked struct {
	row    int
	tab    int
	sel    [6]string
	over   int
	filter string
}

// flip is a step of TestWrongBox's walk that is no key: a critical alert
// begins to fire on dev and its ledger stops, or both end, and the clock
// moves on to dev's next read of its alerts and its list. Firing, dev
// ranks with prod and comes first.
type flip struct{}

// walkRow is a row of a merged list in TestWrongBox's count: its box, its
// app's or alert's name and its mark.
type walkRow struct {
	box  int
	name string
	mark model.Mark
}

// TestWrongBox walks two boxes whose every value differs, dev and prod,
// dev listing blog too, a few thousand steps of every key and : word:
// under all and on each box in front. The walk counts, key by key, where
// the row of boxes is, the tab, the rows of all's merged apps and alerts
// and the cursor of each of all's lists, and which box each key takes:
// the row's under all, where every word of one box's view is refused,
// the box in front otherwise. At each step the screen is that count's:
// the row of boxes, the tab, the rows in sight and the cursor, the title
// naming the box in front or all, a refused word's sentence, the app
// enter opened from a merged row; no value of a box is on the screen but
// on its own row of a list under all or its own screens; c and y name
// the box they were counted for. Every read of an app went to the box
// counted in front, and every other box was asked only for what the back
// reads (whoami, its list, its alerts), its backups or rules while all's
// tab of them is in front, and what ctrl-r there asks every box again
// for.
func TestWrongBox(t *testing.T) {
	boxes := sampleBoxes(2)
	devListsBlog(boxes[0].fake)
	// An alert keeps its start across reads, as Alertmanager holds it:
	// queue_depth_high is one alert all the walk long.
	devAlerts := `{"monitor":"on","alerts":[{"name":"queue_depth_high","severity":"warning","summary":"queue: 4100 jobs waiting for 15m","starts_at":"` +
		t0.Add(-15*time.Minute).Format(time.RFC3339) + `","state":"active","app":"queue"}%s],"silences":[]}`
	boxes[0].fake.Body("box-alerts.json", fmt.Sprintf(devAlerts, ""))
	h := startBoxes(t, 60, 16, boxes...)
	hosts := [2]string{demo.DevHost, demo.ProdHost}
	short := [2]string{"dev", "prod"}
	apps := [2][]string{{"blog", "ledger", "notes", "queue"}, {"api", "billing", "blog", "cron-runner", "docs", "hostile", "images", "mailer", "search", "shop", "status-page", "wiki"}}
	every := slices.Compact(slices.Sorted(slices.Values(append(slices.Clone(apps[0]), apps[1]...))))
	marks := [2][]string{
		{demo.DevHost, "dana@example.org", "ledger", "queue", "1d2e3f4a5b6c", "5e6f7a8b9c0d", "v0.8.2", "9e8d7c6b5a4f", "queue_depth_high", "disk_full"},
		{demo.ProdHost, "alice@example.com", "billing", "hostile", "7c1e55d0a913", "3f9c2a1e8b7d", "watchdog_throttled", "a41c09e2b7d1", "cert_failed"},
	}
	alertsTab := map[bool]map[int]string{false: {-1: "3 alerts ✖3", 0: "3 alerts ▲1", 1: "3 alerts ✖2"}, true: {-1: "3 alerts ✖4", 0: "3 alerts ✖2", 1: "3 alerts ✖2"}}
	// order is the lists' order under all on tabs 1, 4, 5 and 6: prod,
	// whose throttled app is broken, before dev, which needs a look; dev
	// first while broken too (flip), first among equals in the row.
	order, broken := [2]int{1, 0}, false
	// merged is the rows of all's merged apps (tab 2, filtered as s
	// says) and alerts (tab 3), as the walk counts them from the
	// fixtures: the row's mark first, then its name, then dev before prod.
	merged := func(tab int, s walked) []walkRow {
		var rows []walkRow
		if tab == 1 {
			for _, a := range apps[1] {
				m := map[string]model.Mark{"billing": model.MarkBroken, "mailer": model.MarkBroken, "hostile": model.MarkLook}[a]
				if _, ok := map[string]bool{"billing": true, "mailer": true, "hostile": true}[a]; !ok {
					m = model.MarkUnknown
				}
				rows = append(rows, walkRow{1, a, m})
			}
			ledger := model.MarkNone
			if broken {
				ledger = model.MarkBroken
			}
			rows = append(rows, walkRow{0, "blog", model.MarkNone}, walkRow{0, "ledger", ledger}, walkRow{0, "notes", model.MarkUnknown}, walkRow{0, "queue", model.MarkUnknown})
			name, marked := model.Filter(s.filter)
			rows = slices.DeleteFunc(rows, func(r walkRow) bool { return marked && r.mark >= model.MarkNone || !strings.Contains(r.name, name) })
		} else {
			rows = []walkRow{{1, "cert_failed", model.MarkBroken}, {1, "deploy_refused", model.MarkLook}, {1, "disk_low", model.MarkNone},
				{1, "watchdog_throttled", model.MarkNone}, {0, "queue_depth_high", model.MarkLook}}
			if broken {
				rows = append(rows, walkRow{0, "disk_full", model.MarkBroken})
			}
		}
		slices.SortFunc(rows, func(a, b walkRow) int {
			return cmp.Or(cmp.Compare(a.mark, b.mark), cmp.Compare(a.name, b.name), cmp.Compare(a.box, b.box))
		})
		return rows
	}
	// ids is the rows of all's list on tab, each as the walk names it:
	// its box, and on the merged lists its name after a slash.
	ids := func(tab int, s walked) []string {
		var out []string
		if tab != 1 && tab != 2 {
			for _, b := range order {
				out = append(out, strconv.Itoa(b))
			}
			return out
		}
		for _, r := range merged(tab, s) {
			out = append(out, strconv.Itoa(r.box)+"/"+r.name)
		}
		return out
	}
	boxOf := func(id string) int { return int(id[0] - '0') }
	// page is how many rows of a list are in sight at 60x16, and what
	// PgUp and PgDn move by.
	const page = 10

	steps := [][]any{
		{tcell.KeyLeft}, {tcell.KeyRight}, {tcell.KeyLeft}, {tcell.KeyRight},
		{tcell.KeyEnter}, {tcell.KeyEnter}, {"d"}, {"g"}, {"t"}, {"l"}, {"r"}, {"/", "e", tcell.KeyEnter}, {"/", "!", tcell.KeyEnter}, {"/", tcell.KeyEscape},
		{"s"}, {"w"}, {"p"}, {"n"}, {"j"}, {"k"}, {tcell.KeyUp}, {tcell.KeyDown}, {"j"}, {"j"}, {tcell.KeyDown},
		{tcell.KeyPgUp}, {tcell.KeyPgDn}, {tcell.KeyHome}, {tcell.KeyEnd},
		{"c"}, {"c"}, {"y"}, {"y"}, {tcell.KeyCtrlR},
		{"1"}, {"2"}, {"3"}, {"4"}, {"5"}, {"6"}, {"2"}, {"3"}, {tcell.KeyTab}, {tcell.KeyBacktab},
		{tcell.KeyEscape}, {tcell.KeyEscape}, {"?"}, {"x"}, {flip{}},
	}
	for _, w := range []string{"apps", "whoami", "me", "box", "backups", "alerts", "rules", "metrics", "help", "keys", "metrics 24h",
		"all", "boxes", "box dev", "box p", "box " + demo.ProdHost, "box nosuch", "status", "status nosuch", "status blog", "logs blog"} {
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
	enter := []any{tcell.KeyEnter}
	toAll := []any{":", "all", tcell.KeyEnter}
	first := [][]any{
		{"c"}, esc, {"y"}, esc, {"j"}, {flip{}}, {"c"}, esc, {"y"}, esc, {"j"}, {"k"}, {flip{}}, {tcell.KeyCtrlR}, {":", "metrics", tcell.KeyEnter},
		{":", "status ledger", tcell.KeyEnter}, {"?"}, esc, {"3"}, {"4"}, {"5"}, {"?"}, esc, {"1"}, enter,
		toAll, {"j"}, enter, toAll,
		// The merged apps: prod's first row, dev's last; dev's ledger
		// moved up under the cursor as it stops, and opened.
		{"2"}, {"c"}, esc, {"y"}, esc, {tcell.KeyEnd}, {"c"}, esc, {"y"}, esc, {flip{}}, enter, toAll,
		{tcell.KeyHome}, enter, toAll,
		// The merged alerts: dev's disk_full ends under the cursor and y's
		// overlay of it.
		{"3"}, {"c"}, esc, {"y"}, esc, {"j"}, {"c"}, esc, {"y"}, {flip{}}, esc, {"c"}, esc,
		{"j"}, {"j"}, enter, toAll, {tcell.KeyHome}, enter, toAll,
		// An empty merged list, then marked rows alone.
		{"2"}, {"/", "nosuch", tcell.KeyEnter}, {"j"}, {"k"}, {tcell.KeyEnd}, enter, {"c"}, {"y"}, {"/", tcell.KeyEscape}, {"/", "!", tcell.KeyEnter}, {"j"}, {"/", tcell.KeyEscape},
		// blog, which both boxes list: each box's row entered.
		{"/", "blog", tcell.KeyEnter}, {tcell.KeyHome}, enter, toAll, {tcell.KeyEnd}, enter, toAll, {"/", tcell.KeyEscape},
		// The last alert moved under the cursor as disk_full fires and ends.
		{"3"}, {tcell.KeyEnd}, {flip{}}, {flip{}},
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
	s := walked{row: -1, over: -1}
	rng := rand.New(rand.NewPCG(7, 11))
	var walk []string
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
		// rowAt is the row the cursor of all's tab in front is on: the one
		// put on, while it is drawn, else the first; false with none.
		rowAt := func() (string, bool) {
			rows := ids(s.tab, s)
			if slices.Contains(rows, s.sel[s.tab]) {
				return s.sel[s.tab], true
			}
			if len(rows) == 0 {
				return "", false
			}
			return rows[0], true
		}
		if _, ok := keys[0].(flip); ok {
			var was [6]int
			for tab := range 6 {
				was[tab] = slices.Index(ids(tab, s), s.sel[tab])
			}
			broken = !broken
			body, ledger := "", "true"
			order = [2]int{1, 0}
			if broken {
				order, body, ledger = [2]int{0, 1}, `,{"name":"disk_full","severity":"critical","summary":"disk 97% full","starts_at":"@-1m","state":"active"}`, "false"
			}
			boxes[0].fake.Body("box-alerts.json", fmt.Sprintf(devAlerts, body))
			boxes[0].fake.Body("apps.json", devApps(ledger))
			h.now = h.now.Add(model.PausedWatchEvery + time.Second)
			keys = nil
			count["the order changed"]++
			for _, tab := range []int{1, 2} {
				switch now := slices.Index(ids(tab, s), s.sel[tab]); {
				case was[tab] >= 0 && now < 0:
					count["the cursor's row went away"]++
				case was[tab] >= 0 && now != was[tab]:
					count["a merged row moved under the cursor, tab "+strconv.Itoa(tab+1)]++
				}
			}
			// disk_full fires again with a start of its own: another
			// alert, never the one the cursor was put on.
			if !broken && s.sel[2] == "0/disk_full" {
				s.sel[2] = "gone"
			}
		}
		var asked []model.Kind // what ctrl-r under all asks every box for
		cKey := ""             // c or y, pressed this step under all with a row
		opened := ""           // the app enter opened from a merged row
		refused := false       // a word of one box's view under all
		h.inTime(func() {
			for k := 0; k < len(keys); k++ {
				var allRoot, overlay, prompt bool
				var mode rune
				h.loop(func() {
					name, _ := h.u.row2.GetFrontPage()
					prompt = name == "prompt"
					mode = h.u.promptMode
					overlay = h.u.overlay != 0
					allRoot = h.u.all && h.u.top().Screen != model.ScreenHelp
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
					if mode == '/' {
						switch {
						case s.row >= 0:
						case k < len(keys) && keys[k] == tcell.KeyEnter:
							s.filter += word
						default:
							s.filter = ""
						}
						continue
					}
					var no bool
					s, no = runWord(s, word, apps)
					refused = refused || no
					continue
				}
				key := keys[k]
				h.typed(key)
				rows := ids(s.tab, s)
				at, ok := rowAt()
				move := func(to int) {
					if allRoot && !overlay && ok {
						// tview tells of a move only when the row changes.
						if to = min(max(to, 0), len(rows)-1); rows[to] != at {
							count["the cursor moved"]++
							s.sel[s.tab] = rows[to]
						}
					}
				}
				i := slices.Index(rows, at)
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
					if allRoot && !overlay && ok {
						s.row = boxOf(at)
						count["enter from all, to "+short[s.row]]++
						switch s.tab {
						case 1:
							opened = at[2:]
							count["enter on a merged app, to "+short[s.row]]++
							if opened == "blog" {
								count["enter on blog, which both boxes list, to "+short[s.row]]++
							}
						case 2:
							count["enter on a merged alert, to "+short[s.row]]++
						}
					}
				case "j", tcell.KeyDown:
					move(i + 1)
				case "k", tcell.KeyUp:
					move(i - 1)
				case tcell.KeyPgDn:
					move(i + page)
				case tcell.KeyPgUp:
					move(i - page)
				case tcell.KeyHome:
					move(0)
				case tcell.KeyEnd:
					move(len(rows) - 1)
				case "c", "y":
					switch {
					case allRoot && !overlay && ok:
						s.over, s.sel[s.tab] = boxOf(at), at
						cKey = key.(string)
					case allRoot && overlay:
						cKey = key.(string)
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
		// as typing; esc on all's filter clears it.
		var open bool
		var mode rune
		h.loop(func() { name, _ := h.u.row2.GetFrontPage(); open, mode = name == "prompt", h.u.promptMode })
		if open {
			h.within(tcell.KeyEscape)
			if mode == '/' && s.row < 0 {
				s.filter = ""
			}
		}

		var overlay int
		var top model.Screen
		h.loop(func() { overlay, top = h.u.overlay, h.u.top().Screen })
		front := s.row
		allRoot := s.row < 0 && top != model.ScreenHelp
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
		rowOf := func(text string) (int, string) {
			r := []rune(text)
			if !allRoot || overlay != 0 || len(r) < 3 {
				return -1, ""
			}
			f := strings.Fields(string(r[2:]))
			for b := range 2 {
				if len(f) > 2 && (f[0] == hosts[b] || f[0] == short[b]) {
					return b, strconv.Itoa(b) + map[int]string{1: "/" + f[1], 2: "/" + f[min(2, len(f)-1)]}[s.tab]
				}
				if len(f) > 0 && (f[0] == hosts[b] || f[0] == short[b]) {
					return b, strconv.Itoa(b)
				}
			}
			return -1, ""
		}
		var listed []string
		for y, r := range rows {
			if y == 1 {
				continue
			}
			b, id := rowOf(r.text)
			if b >= 0 {
				listed = append(listed, id)
			}
			for other := range 2 {
				if other == b || other == front || allRoot && overlay != 0 && other == s.over {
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
			want := ids(s.tab, s)
			from := 0
			if len(listed) > 0 {
				from = max(slices.Index(want, listed[0]), 0)
			}
			if len(listed) != min(len(want), page) || !slices.Equal(listed, want[from:min(from+len(listed), len(want))]) {
				fail("the list's rows are %v, not in %v:\n%s", listed, want, h.screen())
			}
			at, _ := rowAt()
			if got := cursorRow(h, s.tab); got != at {
				fail("the cursor is on %q; the walk says %q:\n%s", got, at, h.screen())
			}
			count["all, tab "+strconv.Itoa(s.tab+1)]++
			switch {
			case len(want) == 0:
				count["an empty merged list"]++
			case s.filter != "" && s.tab == 1:
				count["a filter under all"]++
			}
			if broken && s.sel[s.tab] != "" && s.tab != 1 && s.tab != 2 {
				count["a cursor put on a box, dev first"]++
			}
		}
		merge := map[int]string{1: "a merged app", 2: "a merged alert"}[s.tab]
		switch {
		case allRoot && overlay == 1:
			if !strings.Contains(h.screen(), "--box "+hosts[s.over]) || !strings.Contains(rows[4].text, "command · "+hosts[s.over]) {
				fail("c under all is not %s's:\n%s", hosts[s.over], h.screen())
			}
			count["c under all, on "+short[s.over]]++
			if cKey != "" && merge != "" {
				count["c on "+merge+", of "+short[s.over]]++
			}
		case allRoot && overlay == 2:
			if !strings.Contains(rows[4].text, hosts[s.over]+"'s answer") {
				fail("y under all is not %s's:\n%s", hosts[s.over], h.screen())
			}
			count["y under all, on "+short[s.over]]++
			if cKey != "" && merge != "" {
				count["y on "+merge+", of "+short[s.over]]++
			}
		case allRoot && cKey != "":
			fail("%s under all opened no overlay:\n%s", cKey, h.screen())
		case overlay == 1 && front >= 0 && !strings.Contains(h.screen(), "--box "+hosts[front]):
			fail("the command does not name %s:\n%s", hosts[front], h.screen())
		case opened != "":
			if !strings.HasPrefix(rows[3].text, "apps › "+opened+" ") {
				fail("enter on %s's %s: the crumb is %q:\n%s", hosts[front], opened, rows[3].text, h.screen())
			}
		case refused:
			if rows[3].text != "←→ to one box first: this view is one box's" {
				fail("a word refused under all says %q:\n%s", rows[3].text, h.screen())
			}
			count["a word refused under all"]++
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
		"on dev", "on prod", "help under all", "tab 4 read at the back under all", "tab 5 read at the back under all",
		"a word refused under all", "the order changed", "a cursor put on a box, dev first",
		"the cursor's row went away", "a merged row moved under the cursor, tab 2", "a merged row moved under the cursor, tab 3",
		"an empty merged list", "a filter under all"}
	for _, b := range short {
		names = append(names, "enter on blog, which both boxes list, to "+b)
		for _, m := range []string{"a merged app", "a merged alert"} {
			names = append(names, "enter on "+m+", to "+b, "c on "+m+", of "+b, "y on "+m+", of "+b)
		}
	}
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

// runWord is the walk's count of a : word run: where it moves the row
// of boxes and the tab, and whether it is refused as one box's under all.
func runWord(s walked, word string, apps [2][]string) (walked, bool) {
	f := strings.Fields(word)
	if len(f) == 0 {
		return s, false
	}
	tabOf := map[string]int{"box": 0, "apps": 1, "alerts": 2, "backups": 3, "rules": 4, "whoami": 5, "me": 5}
	if tab, ok := tabOf[f[0]]; ok && len(f) == 1 {
		s.tab = tab
		return s, false
	}
	switch {
	case f[0] == "all":
		s.row = -1
	case f[0] == "boxes":
		s.row, s.tab = -1, 0
	case f[0] == "box" && f[1] == "dev":
		s.row = 0
	case f[0] == "box" && f[1] != "nosuch":
		s.row = 1
	case slices.Contains([]string{"status", "app", "deploys", "logs", "rules", "metrics"}, f[0]) && s.row < 0:
		return s, true
	case f[0] == "metrics" && len(f) == 1:
		s.tab = 0
	case len(f) > 1 && slices.Contains([]string{"status", "app", "deploys", "logs", "rules", "metrics"}, f[0]) && slices.Contains(apps[s.row], f[1]):
		s.tab = 1
	}
	return s, false
}

// cursorRow is the row the list's cursor is on under all, as
// TestWrongBox names it (0 dev, 1 prod, and on the merged lists of tab
// /, the app's or the alert's name after a slash): the reversed row, by
// its cells.
func cursorRow(h *harness, tab int) string {
	at := ""
	h.loop(func() {
		w, hgt := h.scr.Size()
		for y := 4; y < hgt; y++ {
			if _, st, _ := h.scr.Get(2, y); attrOf(st)&tcell.AttrReverse != 0 {
				f := strings.Fields(cellRow(h.scr, y, 2, w).text)
				for b, names := range [2][2]string{{demo.DevHost, "dev"}, {demo.ProdHost, "prod"}} {
					if len(f) > 1 && (f[0] == names[0] || f[0] == names[1]) {
						at = strconv.Itoa(b) + map[int]string{1: "/" + f[1], 2: "/" + f[min(2, len(f)-1)]}[tab]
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
	dev.Body("apps.json", devApps("true"))
	dev.Body("status/blog.json", `{"app":"blog","phase":"idle","running":true,"current_version":"5e6f7a8b9c0d","caps":{"memory_max":536870912},"watchdog":{"state":"watching"},`+
		`"deploys":[{"version":"5e6f7a8b9c0d","status":"succeeded","deployed_by":"github:example-dev/blog@refs/heads/trunk","started_at":"@-2h","finished_at":"@-2h"}]}`)
	dev.Body("alerts/blog.json", `{"monitor":"on","alerts":[]}`)
	dev.Set("logs:blog", &model.Failure{Kind: model.FailForbidden, Message: demo.DevHost + " refused: you hold no logs grant on blog"})
}

// devApps is devListsBlog's list, its ledger running as running says.
func devApps(running string) string {
	return `{"apps":[{"name":"blog","summary":{"phase":"idle","running":true,"current_version":"5e6f7a8b9c0d","watchdog":"watching"}},` +
		`{"name":"ledger","summary":{"phase":"idle","running":` + running + `,"current_version":"1d2e3f4a5b6c","watchdog":"watching"}},{"name":"notes"},{"name":"queue"}]}`
}
