package model_test

import (
	"math/rand/v2"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/smallhoursorg/motel/client/internal/termtext"
	"github.com/smallhoursorg/motel/client/internal/tui/demo"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// TestAllot walks Allot over generated columns and give-way orders at
// every width from 1 to 120: the steps are taken in order, and only
// while the row is wider than the width; a column dropped stays
// dropped; the room left goes back to the columns shrunk, the last
// shrunk first, up to their want; no column is shown cut below 3
// cells; and the row fits whenever a step was left untaken.
func TestAllot(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for range 400 {
		n := 1 + rng.IntN(9)
		cols := make([]model.Col, n)
		for i := range cols {
			want := 1 + rng.IntN(40)
			cols[i] = model.Col{Head: "H", Want: want, Floor: 1 + rng.IntN(want)}
		}
		var steps []model.Step
		for _, c := range rng.Perm(n) {
			switch rng.IntN(4) {
			case 0:
				steps = append(steps, model.Step{Col: c, Drop: true})
			case 1:
				steps = append(steps, model.Step{Col: c})
			case 2:
				steps = append(steps, model.Step{Col: c}, model.Step{Col: c, Drop: true})
			}
		}
		gap := 1 + rng.IntN(2)
		for width := 1; width <= 120; width++ {
			got := model.Allot(cols, steps, width, gap)
			fails := func(format string, a ...any) {
				t.Helper()
				t.Errorf("cols %+v steps %+v gap %d width %d: got %v: "+format, append([]any{cols, steps, gap, width, got}, a...)...)
			}
			// The steps the row needed: the first k, k the least after
			// which the row fits.
			w := make([]int, n)
			for i, c := range cols {
				w[i] = c.Want
			}
			k, dropped, shrunk := 0, map[int]bool{}, []int{}
			for ; k < len(steps) && used(w, gap) > width; k++ {
				s := steps[k]
				switch {
				case s.Drop:
					w[s.Col], dropped[s.Col] = 0, true
				case w[s.Col] > cols[s.Col].Floor:
					w[s.Col] = cols[s.Col].Floor
					shrunk = append(shrunk, s.Col)
				}
			}
			for i, c := range cols {
				switch {
				case dropped[i] && got[i] != 0:
					fails("column %d is dropped by step and shown at %d", i, got[i])
				case got[i] != 0 && (got[i] < c.Floor || got[i] > c.Want):
					fails("column %d is %d, outside floor %d and want %d", i, got[i], c.Floor, c.Want)
				case got[i] != 0 && got[i] < c.Want && got[i] < 3:
					fails("column %d is cut to %d cells", i, got[i])
				case !dropped[i] && !slices.Contains(shrunk, i) && got[i] != c.Want:
					fails("column %d took no step and is %d, not its want %d", i, got[i], c.Want)
				}
			}
			if k < len(steps) && used(got, gap) > width {
				fails("a step was left and the row is %d wide", used(got, gap))
			}
			// Room went back to the last shrunk first: once a column
			// shrunk earlier has grown past its floor, every one shrunk
			// later is back at its want; and room is left only when
			// every column shrunk is.
			room := width - used(got, gap)
			for j, c := range shrunk {
				if got[c] == 0 {
					continue
				}
				if room > 0 && got[c] < cols[c].Want {
					fails("column %d is %d under its want with %d cells left", c, got[c], room)
				}
				for _, later := range shrunk[j+1:] {
					if got[c] > cols[c].Floor && got[later] != 0 && got[later] < cols[later].Want {
						fails("column %d grew before column %d, shrunk after it", c, later)
					}
				}
			}
		}
	}
}

func used(w []int, gap int) int {
	n, shown := 0, 0
	for _, x := range w {
		if x > 0 {
			n, shown = n+x, shown+1
		}
	}
	return n + gap*max(shown-1, 0)
}

// cutAt is a name cut to n characters as section 5.3 of the phase 0
// spec writes it: name[:n-1-e] + "…" + name[L-e:], e = 7 + (n-20)/2.
func cutAt(name string, n int) string {
	e := 7 + (n-20)/2
	return name[:n-1-e] + "…" + name[len(name)-e:]
}

// alikeAt says two names read alike in a name column w wide: both are
// longer than w and agree on the cut's head and tail at w.
func alikeAt(a, b string, w int) bool {
	if len(a) <= w || len(b) <= w {
		return false
	}
	e := 7 + (w-20)/2
	h := w - 1 - e
	return a[:h] == b[:h] && a[len(a)-e:] == b[len(b)-e:]
}

// shownAt says cell is how a name column w wide may show name: whole,
// or cut at a width from min(20, w) to w.
func shownAt(name, cell string, w int) bool {
	if cell == name {
		return len(name) <= w
	}
	for n := min(20, w); n <= w; n++ {
		if len(name) > n && cell == cutAt(name, n) {
			return true
		}
	}
	return false
}

// checkNames holds what a name column w wide shows of names: each cell
// fits and is whole or the cut at a width from min(20, w) to w, and two
// names draw the same cell if and only if they read alike at w.
func checkNames(t *testing.T, what string, names []string, shown map[string]string, w int) {
	t.Helper()
	for i, a := range names {
		if !shownAt(a, shown[a], w) {
			t.Errorf("%s, width %d: %q is shown as %q", what, w, a, shown[a])
		}
		for _, b := range names[i+1:] {
			if (shown[a] == shown[b]) != alikeAt(a, b, w) {
				t.Errorf("%s, width %d: %q and %q are shown as %q and %q, alike by the cut: %v", what, w, a, b, shown[a], shown[b], alikeAt(a, b, w))
			}
		}
	}
}

// TestShownNamesKind is the test over the kind "two rows alike": name
// sets over alphabets of two and three letters, so names collide,
// with lengths from 1 to 63, a name a prefix of another, and groups
// alike at different places; at every width from 12 to 63 two names
// draw the same cell if and only if both are longer than the width and
// agree on the cut's head and tail, so any change in what reads alike,
// either way, fails it.
func TestShownNamesKind(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	word := func(alpha string, n int) string {
		b := make([]byte, n)
		for i := range b {
			b[i] = alpha[rng.IntN(len(alpha))]
		}
		return string(b)
	}
	for range 300 {
		alpha := []string{"ab", "ab-", "xyz"}[rng.IntN(3)]
		seen := map[string]bool{}
		var names []string
		add := func(x string) {
			if len(x) >= 1 && len(x) <= 63 && !seen[x] {
				seen[x] = true
				names = append(names, x)
			}
		}
		for range 1 + rng.IntN(4) {
			base := word(alpha, 1+rng.IntN(63))
			add(base)
			add(base[:1+rng.IntN(len(base))])
			for range rng.IntN(4) {
				b := []byte(base)
				b[rng.IntN(len(b))] = alpha[rng.IntN(len(alpha))]
				add(string(b))
			}
			add(base + word(alpha, rng.IntN(8)))
		}
		for w := 12; w <= 63; w++ {
			checkNames(t, strings.Join(names, ","), names, model.ShownNames(names, w), w)
		}
		for w := range 12 {
			for x, cell := range model.ShownNames(names, w) {
				if n := utf8.RuneCountInString(cell); n > max(w, 1) {
					t.Errorf("width %d: %q is shown as %q", w, x, cell)
				}
			}
		}
	}
}

// nameSet is one of the fixed sets of section 5.4 of the phase 0 spec,
// with the widths of its name column at which its names read alike.
type nameSet struct {
	id    string
	names []string
	alike func(w int) bool
}

func nameSets() []nameSet {
	rep := strings.Repeat
	at := func(base string, i int, c byte) string {
		b := []byte(base)
		b[i] = c
		return string(b)
	}
	base := "acme-" + rep("q", 48) + "-frontend1"
	ten := make([]string, 10)
	for i := range ten {
		ten[i] = at(rep("m", 63), 31, byte('0'+i))
	}
	pre, suf := rep("p", 50), rep("s", 10)
	return []nameSet{
		{"N1", []string{rep("a", 30) + "-x-" + rep("b", 30), rep("a", 30) + "-y-" + rep("b", 30)}, func(w int) bool { return w < 59 }},
		{"N2", []string{at(base, 6, 'x'), at(base, 6, 'y')}, func(int) bool { return false }},
		{"N3", []string{at(base, 58, 'x'), at(base, 58, 'y')}, func(int) bool { return false }},
		{"N5", ten, func(w int) bool { return w < 59 }},
		{"N6", []string{pre + "kq" + suf, pre + "kkr" + suf}, func(w int) bool { return w >= 20 && w <= 27 }},
		{"N7", []string{"acme-website-x-stagin", "acme-website-y-stagin"}, func(w int) bool { return w == 20 }},
		{"N9", []string{"acme-web-api-eu-eu-staging", "acme-web-api-eu-eu-eu-staging"}, func(w int) bool { return w >= 20 && w <= 25 }},
		{"N10", []string{"customer-portal-staging", "customer-portal-staging-staging"}, func(w int) bool { return w >= 20 && w <= 22 }},
	}
}

// versionSet is N8: two versions of 64, alike but for character 33.
func versionSet() nameSet {
	v := strings.Repeat("7", 64)
	return nameSet{"N8", []string{v[:33] + "a" + v[34:], v[:33] + "b" + v[34:]}, func(w int) bool { return w < 63 }}
}

// checkSet holds a fixed set in a name column w wide: its pairs read
// alike exactly at the widths the set names, each of them beside the
// plain names, which differ from every name.
func checkSet(t *testing.T, what string, set nameSet, shown map[string]string, w int) {
	t.Helper()
	for i, a := range set.names {
		for _, b := range set.names[i+1:] {
			if (shown[a] == shown[b]) != set.alike(w) {
				t.Errorf("%s %s, name column %d: %q and %q shown as %q and %q; the known limit has them alike: %v", what, set.id, w, a, b, shown[a], shown[b], set.alike(w))
			}
		}
		for _, p := range []string{"blog", "mailer"} {
			if shown[a] == shown[p] {
				t.Errorf("%s %s, name column %d: %q is shown as %s", what, set.id, w, a, p)
			}
		}
	}
}

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("../demo/fixtures/status/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// appsOf is a session that has read the list and every status once:
// names, each with the body status gives it ("" for the demo's own).
func appsOf(t *testing.T, names []string, status func(i int, name string) string) (*model.Session, *demo.Fake, *time.Time) {
	t.Helper()
	now := t0
	f := &demo.Fake{Now: func() time.Time { return now }}
	var list []string
	for i, n := range names {
		list = append(list, `{"name": "`+n+`"}`)
		if b := status(i, n); b != "" {
			f.Body("status/"+n+".json", b)
		}
	}
	f.Body("apps.json", `{"apps": [`+strings.Join(list, ", ")+`]}`)
	s := &model.Session{Host: demo.Host, Now: f.Now, Engine: model.NewEngine(t0)}
	for range len(names) + 4 {
		step(t, s, f, &now)
	}
	return s, f, &now
}

// appsNames is the apps list's NAME cells by name, and NAME's width.
func appsNames(v model.AppsView) (map[string]string, int) {
	shown := map[string]string{}
	for _, r := range v.Rows {
		shown[r.Name] = r.Cells[model.ColName].String()
	}
	return shown, v.Widths[model.ColName]
}

func deployRows(versions []string) []model.DeployRow {
	var rows []model.DeployRow
	for i, v := range versions {
		cells := []string{v, "succeeded", "", "11-15 13:12", "39 s", "github:example/api@refs/heads/main"}
		switch i % 4 {
		case 1:
			cells[1], cells[2], cells[4] = "failed", "stopping_old", "1m 20 s"
		case 2:
			cells[3], cells[4], cells[5] = "(unreadable)", "(unreadable)", "local:bob-laptop"
		case 3:
			cells[5] = "ci:" + strings.Repeat("o", 57)
		}
		r := model.DeployRow{Version: v, Mark: model.MarkNone}
		for _, c := range cells {
			r.Cells = append(r.Cells, termtext.From(c))
		}
		rows = append(rows, r)
	}
	return rows
}

// backupsOf is the backups table at width: the name cells by name, the
// headings shown, APP's width, and the table's lines.
func backupsOf(t *testing.T, names []string, width int) (map[string]string, []string, int, []string) {
	t.Helper()
	var apps []string
	for i, n := range names {
		a := `{"name": "` + n + `", "healthy": true, "result": "ok", "last_complete_backup": "@-42m", "fresh": true, "restore_proven": "@-3d", "restore_proven_lately": true}`
		if i%3 == 1 {
			a = `{"name": "` + n + `", "healthy": false, "result": "not attempted", "last_complete_backup": null, "fresh": false, "restore_proven": null, "restore_proven_lately": false}`
		}
		apps = append(apps, a)
	}
	s, f, now := session(t)
	s.Engine.BackupsOpen(true, *now)
	f.Body("backups.json", `{"at": "@-8s", "healthy": false, "apps": [`+strings.Join(apps, ", ")+`], "lines": []}`)
	for range 4 {
		step(t, s, f, now)
	}
	if s.BackupsSt == nil {
		t.Fatalf("backups not read: %v", s.BackupsErr)
	}
	var table []string
	for _, l := range s.BackupsViewFit(*now, width, runes) {
		if txt := l.Text(); strings.HasPrefix(txt, "  APP ") || len(table) > 0 && len(table) <= len(names) {
			table = append(table, txt)
		}
	}
	if len(table) != len(names)+1 {
		t.Fatalf("at %d the backups table is %q", width, table)
	}
	var heads []string
	for _, h := range model.BackupCols {
		if strings.Contains(table[0], h) {
			heads = append(heads, h)
		}
	}
	w := len(strings.TrimSpace(table[0]))
	if len(heads) > 1 {
		w = strings.Index(table[0], heads[1]) - 4
	}
	shown := map[string]string{}
	for i, n := range names {
		shown[n] = strings.Fields(strings.TrimPrefix(strings.TrimPrefix(table[i+1], "▲ "), "  "))[0]
	}
	return shown, heads, w, table
}

// TestNameSetsInTheLists: each fixed set of section 5.4, beside plain
// names, in the apps list, an app's deploys and the backups table at 60
// and 100 columns: the pairs the set names read alike exactly at the
// widths its known limit gives, at the width the list gives its name
// column, and every other pair differs.
func TestNameSetsInTheLists(t *testing.T) {
	stopped := fixture(t, "mailer")
	for _, set := range nameSets() {
		names := append(append([]string{}, set.names...), "blog", "mailer")
		for _, width := range []int{60, 100} {
			s, _, now := appsOf(t, names, func(_ int, n string) string {
				if n == "blog" {
					return ""
				}
				return stopped
			})
			shown, w := appsNames(s.AppsView(*now, "", 1, width, runes))
			checkSet(t, "apps list at "+strconv.Itoa(width), set, shown, w)

			wide, cells := model.DeployTable(deployRows(names), width, runes)
			shown = map[string]string{}
			for i, n := range names {
				shown[n] = cells[i][0].String()
			}
			checkSet(t, "deploys at "+strconv.Itoa(width), set, shown, wide[0])

			shown, _, w, _ = backupsOf(t, names, width)
			checkSet(t, "backups at "+strconv.Itoa(width), set, shown, w)
		}
	}
	set := versionSet()
	for _, width := range []int{60, 100} {
		names := append(append([]string{}, set.names...), "blog", "mailer")
		wide, cells := model.DeployTable(deployRows(names), width, runes)
		shown := map[string]string{}
		for i, n := range names {
			shown[n] = cells[i][0].String()
		}
		checkSet(t, "deploys at "+strconv.Itoa(width), set, shown, wide[0])
	}
}

// TestListsWalk walks each list over the name sets of section 5.4 and
// plain names, with rows in a mix of states (stopped, in flight, a
// failed newest deploy, not deployed, throttled, running, hostile, a
// phase of 63 characters, stale, refused, unusable), at 60, 80 and 100
// columns: the row fits its width, every cell fits its column, a
// dropped column draws nothing, the columns that never give way are
// shown, two names read alike only where the cut makes them (the known
// limit) and each name cell is the cut at a width from min(20, w) to
// w, a name column keeps the width that tells its names apart while
// any other column can still give way, and the same rows at the same
// width draw the same cells.
func TestListsWalk(t *testing.T) {
	phase63 := strings.Replace(fixture(t, "api"), `"phase": "soaking"`, `"phase": "`+strings.Repeat("p", 63)+`"`, 1)
	bodies := []string{fixture(t, "mailer"), fixture(t, "api"), fixture(t, "shop"), fixture(t, "wiki"), fixture(t, "billing"), fixture(t, "blog"), fixture(t, "hostile"), phase63}
	demoNames := []string{"api", "billing", "blog", "cron-runner", "docs", "hostile", "images", "mailer", "search", "shop", "status-page", "wiki"}
	sets := append(nameSets(), nameSet{"plain", nil, nil}, versionSet())
	for _, set := range sets {
		names := append(append([]string{}, set.names...), demoNames...)
		widths := []int{60, 80, 100}
		if set.id != "N8" {
			s, f, now := appsOf(t, names, func(i int, _ string) string {
				if i < len(set.names) {
					return bodies[i%len(bodies)]
				}
				return ""
			})
			f.Set("search", fail(model.FailForbidden))
			f.Set("cron-runner", fail(model.FailUnusable))
			f.Set("docs", fail(model.FailNoAnswer))
			for i := 0; !row(s, *now, "docs").Stale; i++ {
				if i == 500 {
					t.Fatal("docs is not stale")
				}
				step(t, s, f, now)
			}
			for _, width := range widths {
				walkApps(t, set.id+" apps at "+strconv.Itoa(width), s, *now, names, width)
			}
		}
		versions := append(append([]string{}, set.names...), "3b8812aa0c4f", "4c2d9e7b1a05", "v6")
		for _, width := range widths {
			walkDeploys(t, set.id+" deploys at "+strconv.Itoa(width), versions, width)
			if set.id != "N8" {
				walkBackups(t, set.id+" backups at "+strconv.Itoa(width), names, width)
			}
		}
	}
}

func walkApps(t *testing.T, what string, s *model.Session, now time.Time, names []string, width int) {
	t.Helper()
	v := s.AppsView(now, "", 0, width, runes)
	if again := s.AppsView(now, "", 0, width, runes); !slices.EqualFunc(v.Rows, again.Rows, func(a, b model.AppRow) bool { return a.Cells == b.Cells }) {
		t.Errorf("%s: the same rows draw other cells", what)
	}
	if len(v.Rows) != len(names) {
		t.Fatalf("%s: %d rows of %d", what, len(v.Rows), len(names))
	}
	fits(t, what, v.Widths[:], 1, width)
	for _, c := range []int{model.ColName, model.ColState} {
		if v.Widths[c] == 0 {
			t.Errorf("%s: %s is dropped", what, model.ColHeads[c])
		}
	}
	shown, w := appsNames(v)
	want := 0
	for _, r := range v.Rows {
		for c, cell := range r.Cells {
			if runes(cell) > v.Widths[c] {
				t.Errorf("%s: %s's cell %q is wider than its %d", what, model.ColHeads[c], cell, v.Widths[c])
			}
		}
		// The age beside it, but where the room for "ppppppppppp… · stale"
		// would take NAME's or VERSION's.
		room := 2 + w + 1 + 20
		if v.Widths[model.ColVersion] > 0 {
			room += 1 + 14
		}
		aged := room <= width
		if st := r.Cells[model.ColState].String(); strings.HasPrefix(st, "ppp") && (!strings.HasPrefix(st, strings.Repeat("p", 11)+"…") || strings.Contains(st, " · ") != aged) {
			t.Errorf("%s: a phase of 63 is drawn %q", what, r.Cells[model.ColState])
		}
		want = max(want, utf8.RuneCountInString(model.ShownNames(names, 63)[r.Name]))
	}
	checkNames(t, what, names, shown, w)
	// The age goes into STATE only where VERSION still fits beside it.
	wide := s.AppsView(now, "", 0, 1<<10, runes).Widths
	if v.Widths[model.ColVersion] == 0 && 2+w+1+wide[model.ColState]+1+wide[model.ColVersion] <= width {
		t.Errorf("%s: VERSION is dropped, and fits beside NAME at %d and STATE without the age: %v", what, w, v.Widths)
	}
	if w < want {
		for _, c := range []int{model.ColVersion, model.ColLast, model.ColMem, model.ColOfCap, model.Col5xx, model.ColP95, model.ColAge} {
			if v.Widths[c] > 0 {
				t.Errorf("%s: NAME is %d, under the %d that tells its names apart, beside %s", what, w, want, model.ColHeads[c])
			}
		}
	}
}

func walkDeploys(t *testing.T, what string, versions []string, width int) {
	t.Helper()
	wide, cells := model.DeployTable(deployRows(versions), width, runes)
	if again, _ := model.DeployTable(deployRows(versions), width, runes); !slices.Equal(wide, again) {
		t.Errorf("%s: the same rows laid %v, then %v", what, wide, again)
	}
	fits(t, what, wide, 1, width)
	shown, longest := map[string]string{}, 0
	for i, v := range versions {
		for c, cell := range cells[i] {
			if runes(cell) > wide[c] {
				t.Errorf("%s: %s's cell %q is wider than its %d", what, model.DeployCols[c], cell, wide[c])
			}
		}
		shown[v], longest = cells[i][0].String(), max(longest, len(v))
	}
	for _, c := range []int{0, 1, 3} {
		if wide[c] == 0 {
			t.Errorf("%s: %s is dropped", what, model.DeployCols[c])
		}
	}
	checkNames(t, what, versions, shown, wide[0])
	for _, v := range versions {
		if wide[0] >= longest && shown[v] != v {
			t.Errorf("%s: VERSION is %d wide and %q is drawn %q", what, wide[0], v, shown[v])
		}
	}
	// Cut, VERSION is so only because it would not fit whole beside
	// the columns that never give way; below the width that tells its
	// versions apart, only when every other column has gone; and the
	// room its cut leaves goes back: no column dropped would fit beside
	// its widest cut.
	if wide[0] < longest {
		if 2+longest+1+wide[1]+1+wide[3] <= width {
			t.Errorf("%s: VERSION is cut to %d, and would fit whole: %v", what, wide[0], wide)
		}
		alike := false
		for i, a := range versions {
			for _, b := range versions[i+1:] {
				alike = alike || shown[a] == shown[b]
			}
		}
		if alike && wide[2]+wide[4]+wide[5] > 0 {
			t.Errorf("%s: VERSION is cut to %d, its versions alike, beside a column that could give way: %v", what, wide[0], wide)
		}
		rows := deployRows(versions)
		for _, c := range []int{2, 4, 5} {
			if wide[c] > 0 {
				continue
			}
			floor := len(model.DeployCols[c])
			for _, r := range rows {
				floor = max(floor, runes(r.Cells[c]))
			}
			if c == 5 {
				floor = min(floor, 6)
			}
			back := slices.Clone(wide)
			back[0], back[c] = 0, floor
			for _, v := range versions {
				back[0] = max(back[0], utf8.RuneCountInString(shown[v]))
			}
			if 2+used(back, 1) <= width {
				t.Errorf("%s: %s is dropped, and fits in the room VERSION's cut left: %v", what, model.DeployCols[c], wide)
			}
		}
	}
}

func walkBackups(t *testing.T, what string, names []string, width int) {
	t.Helper()
	shown, heads, w, table := backupsOf(t, names, width)
	longest := 0
	for _, n := range names {
		longest = max(longest, len(n))
	}
	for _, l := range table {
		if len([]rune(l)) > width || strings.HasSuffix(l, "…") {
			t.Errorf("%s: a row wider than its window: %q", what, l)
		}
	}
	if len(heads) < 2 || heads[0] != "APP" || heads[1] != "RESULT" {
		t.Errorf("%s: the headings drawn are %q", what, heads)
	}
	checkNames(t, what, names, shown, w)
	for _, n := range names {
		if w >= longest && shown[n] != n {
			t.Errorf("%s: APP is %d wide and %q is drawn %q", what, w, n, shown[n])
		}
	}
	if w < longest {
		alike := false
		for i, a := range names {
			for _, b := range names[i+1:] {
				alike = alike || shown[a] == shown[b]
			}
		}
		if alike && len(heads) > 2 {
			t.Errorf("%s: APP is cut to %d, its names alike, beside %q", what, w, heads[2:])
		}
		cut := 0
		for _, n := range names {
			cut = max(cut, utf8.RuneCountInString(shown[n]))
		}
		if !alike && len(heads) < 3 && width >= 2+cut+2+len("not attempted")+2+len("LAST COMPLETE BACKUP") {
			t.Errorf("%s: APP is cut to %d and LAST COMPLETE BACKUP, which fits beside it, is dropped", what, w)
		}
	}
}

// fits fails when the columns, the mark's two cells before them and gap
// between two, are wider than width.
func fits(t *testing.T, what string, widths []int, gap, width int) {
	t.Helper()
	if n := 2 + used(widths, gap); n > width {
		t.Errorf("%s: the columns %v take %d cells of %d", what, widths, n, width)
	}
}

// TestAgeFolds: when AGE gives way, STATE takes each row's age only
// while the mark, NAME at its floor, STATE so widened, with the room for
// " · stale", and VERSION fit;
// below that the age goes with AGE.
func TestAgeFolds(t *testing.T) {
	long := strings.Repeat("a", 55) + "-staging"
	flying := strings.Replace(fixture(t, "api"), `"phase": "soaking"`, `"phase": "stopping_old"`, 1)
	s, _, now := appsOf(t, []string{long, "blog"}, func(_ int, n string) string {
		if n == long {
			return flying
		}
		return ""
	})
	for _, c := range []struct {
		width      int
		age, aged  bool
		state, ver string
	}{
		{100, true, false, "stopping_old", "→ 4c2d9e7b1a05"},
		{60, false, true, "stopping_old · ", "→ 4c2d9e7b1a05"},
		{58, false, true, "stopping_old · ", "→ 4c2d9e7b1a05"}, // 2 + 20 + 1 + 20 ("stopping_old · stale") + 1 + 14
		{57, false, false, "stopping_old", "→ 4c2d9e7b1a05"},
		{40, false, false, "stopping_old", ""}, // VERSION gone, the age still needs room for it
	} {
		v := s.AppsView(*now, "", 1, c.width, runes)
		if (v.Widths[model.ColAge] > 0) != c.age {
			t.Errorf("%d columns: AGE is %d wide", c.width, v.Widths[model.ColAge])
		}
		for _, r := range v.Rows {
			if r.Name != long {
				continue
			}
			state := r.Cells[model.ColState].String()
			if strings.Contains(state, " · ") != c.aged || !strings.HasPrefix(state, c.state) || r.Cells[model.ColVersion].String() != c.ver {
				t.Errorf("%d columns: STATE %q, VERSION %q", c.width, state, r.Cells[model.ColVersion])
			}
		}
	}
}

// TestHeadingsWithNoRows: the apps screen lays its headings while the
// list is asked for and when the box lists no app, as it does for a
// filter that matches nothing.
func TestHeadingsWithNoRows(t *testing.T) {
	asking := &model.Session{Host: demo.Host, Now: func() time.Time { return t0 }, Engine: model.NewEngine(t0)}
	none, _, now := appsOf(t, nil, func(int, string) string { return "" })
	for what, v := range map[string]model.AppsView{
		"asking":  asking.AppsView(t0, "", 0, 60, runes),
		"no apps": none.AppsView(*now, "", 0, 60, runes),
	} {
		if v.Empty == nil {
			t.Errorf("%s: no empty line", what)
		}
		for c, w := range v.Widths {
			if w != len(model.ColHeads[c]) {
				t.Errorf("%s: %s is %d wide: %v", what, model.ColHeads[c], w, v.Widths)
			}
		}
	}
}

// TestNamesAlikeFiltered: a filtered table and the strip show a name as
// the whole list does, so a name is not cut shorter for its look-alike
// being filtered out.
func TestNamesAlikeFiltered(t *testing.T) {
	a, b := "acme-web-api-eu-eu-staging", "acme-web-api-eu-eu-eu-staging"
	s, _, now := appsOf(t, []string{a, b, "blog"}, func(int, string) string { return "" })
	all, _ := appsNames(s.AppsView(*now, "", 0, 80, runes))
	got, _ := appsNames(s.AppsView(*now, "eu-eu-eu", 0, 80, runes))
	if len(got) != 1 || got[b] != all[b] {
		t.Errorf("filtered, %s is drawn %q; in the whole list %q", b, got[b], all[b])
	}
}

// TestShownNamesTwice: a name listed twice (a version deployed again
// after a failure) is one name, not two alike, so it is not grown.
func TestShownNamesTwice(t *testing.T) {
	x, y := strings.Repeat("a", 40)+"-x", strings.Repeat("b", 40)+"-y"
	for _, w := range []int{20, 30, 63} {
		once, twice := model.ShownNames([]string{x, y}, w), model.ShownNames([]string{x, y, x}, w)
		if once[x] != twice[x] || once[y] != twice[y] {
			t.Errorf("at %d: %q and %q listed once, %q and %q with %s twice", w, once[x], once[y], twice[x], twice[y], x)
		}
	}
}

// TestAgeFoldsAlike: STATE takes no age that would narrow NAME under
// the width that tells its names apart. These two are apart at 42 and
// alike at 40; at 60, STATE with the age would leave NAME 40.
func TestAgeFoldsAlike(t *testing.T) {
	a := strings.Repeat("a", 45) + "x" + strings.Repeat("b", 17)
	b := strings.Repeat("a", 45) + "y" + strings.Repeat("b", 17)
	flying := strings.Replace(fixture(t, "api"), `"phase": "soaking"`, `"phase": "stopping_old"`, 1)
	s, _, now := appsOf(t, []string{a, b}, func(_ int, n string) string {
		if n == a {
			return flying
		}
		return ""
	})
	v := s.AppsView(*now, "", 1, 60, runes)
	shown, w := appsNames(v)
	if shown[a] == shown[b] {
		t.Errorf("NAME %d draws both as %q: %v", w, shown[a], v.Widths)
	}
}

// TestGiveWayEveryWidth lays the apps list (the demo's apps, and with
// a long name beside them) and an app's deploys at every width from 60
// to 120, against section 5.2's table: a column shrunk is at least its
// floor there (NAME 20, LAST DEPLOY 16, VERSION 12 in the deploys, BY
// 6), and no column was dropped that the row did not need dropped: the
// row as it stood before that column's step, the columns shrunk at
// their floors, was wider than the window.
func TestGiveWayEveryWidth(t *testing.T) {
	type list struct {
		what   string
		heads  []string
		floors map[int]int
		steps  []model.Step
		lay    func(width int) []int
		cells  [][]termtext.Text
	}
	long := strings.Repeat("a", 55) + "-staging"
	var lists []list
	for _, names := range [][]string{nil, {long}} {
		s, _, now := appsOf(t, append(names, "api", "billing", "blog", "hostile", "mailer", "shop", "wiki"), func(int, string) string { return "" })
		v := s.AppsView(*now, "", 0, 0, nil)
		var cells [][]termtext.Text
		for _, r := range v.Rows {
			cells = append(cells, r.Cells[:])
		}
		lists = append(lists, list{"apps " + strconv.Itoa(len(names)), model.ColHeads[:], map[int]int{model.ColName: 20, model.ColLast: 16},
			[]model.Step{{Col: model.ColAge, Drop: true}, {Col: model.ColP95, Drop: true}, {Col: model.Col5xx, Drop: true}, {Col: model.ColOfCap, Drop: true}, {Col: model.ColMem, Drop: true},
				{Col: model.ColLast}, {Col: model.ColLast, Drop: true}, {Col: model.ColVersion, Drop: true}, {Col: model.ColName}},
			func(width int) []int { w := s.AppsView(*now, "", 0, width, runes).Widths; return w[:] }, cells})
	}
	rows := deployRows([]string{"3b8812aa0c4f", "4c2d9e7b1a05", "v6", "e9a0b3f2c118"})
	var cells [][]termtext.Text
	for _, r := range rows {
		cells = append(cells, r.Cells)
	}
	lists = append(lists, list{"deploys", model.DeployCols, map[int]int{0: 12, 5: 6},
		[]model.Step{{Col: 5}, {Col: 4, Drop: true}, {Col: 5, Drop: true}, {Col: 2, Drop: true}, {Col: 0}},
		func(width int) []int { w, _ := model.DeployTable(rows, width, runes); return w }, cells})
	for _, l := range lists {
		want := make([]int, len(l.heads))
		for c, h := range l.heads {
			want[c] = len(h)
			for _, r := range l.cells {
				want[c] = max(want[c], runes(r[c]))
			}
		}
		if l.what != "deploys" {
			// NAME's want is what tells its names apart, and STATE's
			// takes the age the row folds in; read both off the widest
			// window.
			w := l.lay(200)
			want[model.ColName], want[model.ColState] = w[model.ColName], l.lay(60)[model.ColState]
		}
		floor := func(c int) int { return min(want[c], max(l.floors[c], len(l.heads[c]))) }
		for width := 60; width <= 120; width++ {
			got := l.lay(width)
			for c, g := range got {
				if f, ok := l.floors[c]; ok && g > 0 && g < want[c] && g < min(f, want[c]) {
					t.Errorf("%s at %d: %s is %d, under its floor %d", l.what, width, l.heads[c], g, f)
				}
			}
			for k, st := range l.steps {
				if !st.Drop || got[st.Col] != 0 {
					continue
				}
				before := slices.Clone(want)
				if l.what != "deploys" && k > 0 {
					// Without AGE a number has the room for its ?.
					for c := model.ColMem; c < model.ColAge; c++ {
						for _, r := range l.cells {
							before[c] = max(before[c], runes(r[c])+1)
						}
					}
				}
				for _, p := range l.steps[:k] {
					if p.Drop {
						before[p.Col] = 0
					} else if before[p.Col] > 0 {
						before[p.Col] = floor(p.Col)
					}
				}
				if 2+used(before, 1) <= width {
					t.Errorf("%s at %d: %s is dropped, and the row before its step fits: %v", l.what, width, l.heads[st.Col], before)
				}
			}
		}
	}
}

// TestWholeColumnsStayWhole is the test over the kind "a column that
// keeps its cells whole cuts one": every column whose cells section 5.2
// keeps whole, at every width from 60 to 120, over every form its cells
// take (a finish time this year and in an earlier one, none and
// unreadable; ages of one to five characters, past and ahead of the
// laptop's clock; the longest phase), draws each
// cell whole while it is shown; LAST DEPLOY, which may be cut, keeps its
// result and age.
func TestWholeColumnsStayWhole(t *testing.T) {
	// Deploys: every form of FINISHED (UTC), TOOK, RESULT and WHERE.
	var rows []model.DeployRow
	forms := [][]string{
		{"3b8812aa0c4f", "succeeded", "", "11-15 13:12", "39 s", "github:example/api"},
		{"4c2d9e7b1a05", "failed", "stopping_old", "2025-12-30 14:03", "1.2 s", "local:bob-laptop"},
		{"v6", "failed", "downloading", "(none)", "-", "ci:octo-org/hostile"},
		{"v7", "succeeded", "", "(unreadable)", "(unreadable)", "github:" + strings.Repeat("e", 53)},
	}
	for _, f := range forms {
		r := model.DeployRow{Version: f[0]}
		for _, c := range f {
			r.Cells = append(r.Cells, termtext.From(c))
		}
		rows = append(rows, r)
	}
	for width := 60; width <= 120; width++ {
		wide, cells := model.DeployTable(rows, width, runes)
		for i, f := range forms {
			for _, c := range []int{1, 2, 3, 4} {
				if wide[c] > 0 && cells[i][c].String() != f[c] {
					t.Errorf("deploys at %d: %s draws %q as %q", width, model.DeployCols[c], f[c], cells[i][c])
				}
			}
		}
	}
	// The apps list: newest deploys of every age's length, failed in a
	// phase, beside a long name so the columns give way.
	shop := strings.Replace(fixture(t, "shop"), `"phase": "soaking"`, `"phase": "stopping_old"`, 1)
	// "@2m" and "@1199d" finish ahead of the laptop's clock: "2m from now".
	ages := []string{"@-5s", "@-12m", "@-30h", "@-6d", "@-120d", "@-1200d", "@2m", "@1199d"}
	names := []string{strings.Repeat("a", 55) + "-staging"}
	for i := range ages {
		names = append(names, "app"+strconv.Itoa(i))
	}
	s, _, now := appsOf(t, names, func(i int, _ string) string {
		return strings.Replace(shop, `"finished_at": "@-12m"`, `"finished_at": "`+ages[max(i-1, 0)]+`"`, 1)
	})
	whole := s.AppsView(*now, "", 1, 0, nil)
	for i, r := range s.AppsView(*now, "", 1, 200, runes).Rows {
		if r.Cells[model.ColLast] != whole.Rows[i].Cells[model.ColLast] {
			t.Errorf("apps at 200: LAST DEPLOY draws %q as %q", whole.Rows[i].Cells[model.ColLast], r.Cells[model.ColLast])
		}
	}
	for width := 60; width <= 120; width++ {
		v := s.AppsView(*now, "", 1, width, runes)
		for i, r := range v.Rows {
			for _, c := range []int{model.ColVersion, model.ColMem, model.ColOfCap, model.Col5xx, model.ColP95, model.ColAge} {
				if v.Widths[c] > 0 && r.Cells[c] != whole.Rows[i].Cells[c] {
					t.Errorf("apps at %d: %s draws %q as %q", width, model.ColHeads[c], whole.Rows[i].Cells[c], r.Cells[c])
				}
			}
			last := whole.Rows[i].Cells[model.ColLast].String()
			if f := strings.Fields(last); v.Widths[model.ColLast] > 0 && len(f) > 1 {
				if kept := last[:strings.Index(last, f[1])+len(f[1])]; !strings.HasPrefix(r.Cells[model.ColLast].String(), kept) {
					t.Errorf("apps at %d: LAST DEPLOY %d wide draws %q as %q", width, v.Widths[model.ColLast], whole.Rows[i].Cells[model.ColLast], r.Cells[model.ColLast])
				}
			}
		}
	}
	// The backups table: times this year and in an earlier one, none,
	// and both results, every column but APP whole while shown.
	b, f, bnow := session(t)
	b.Engine.BackupsOpen(true, *bnow)
	f.Body("backups.json", `{"at": "@-8s", "healthy": false, "apps": [
	 {"name": "blog", "healthy": true, "result": "ok", "last_complete_backup": "@-42m", "fresh": true, "restore_proven": "@-3d", "restore_proven_lately": true},
	 {"name": "old", "healthy": false, "result": "ok", "last_complete_backup": "@-400d", "fresh": false, "restore_proven": "@-500d", "restore_proven_lately": false},
	 {"name": "wiki", "healthy": false, "result": "not attempted", "last_complete_backup": null, "fresh": false, "restore_proven": null, "restore_proven_lately": false}], "lines": []}`)
	for range 4 {
		step(t, b, f, bnow)
	}
	table := func(width int) []map[string]string {
		var heads []string
		var out []map[string]string
		gap := regexp.MustCompile(`\s{2,}`)
		for _, l := range b.BackupsViewFit(*bnow, width, runes) {
			txt := strings.TrimSpace(strings.TrimPrefix(l.Text(), "▲"))
			switch {
			case strings.HasPrefix(txt, "APP "):
				heads = gap.Split(txt, -1)
			case heads != nil && len(out) < 3:
				row := map[string]string{}
				for j, c := range gap.Split(txt, -1) {
					row[heads[j]] = c
				}
				out = append(out, row)
			}
		}
		return out
	}
	full := table(0)
	if len(full) != 3 || !strings.HasSuffix(full[1]["LAST COMPLETE BACKUP"], " ago)") || !strings.HasSuffix(full[1]["RESTORE PROVEN"], " ago)") {
		t.Fatalf("the backups table of any width is %v", full)
	}
	for width := 60; width <= 120; width++ {
		for i, row := range table(width) {
			for h, c := range row {
				if h != "APP" && c != full[i][h] {
					t.Errorf("backups at %d: %s draws %q as %q", width, h, full[i][h], c)
				}
			}
		}
	}
}
