package tui

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/smallhoursorg/motel/client/internal/tui/demo"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// moves are the keys the apps list and an app's deploys hand their
// table, as typed.
var moves = []struct {
	name string
	key  any
}{
	{"down", tcell.KeyDown}, {"up", tcell.KeyUp}, {"j", "j"}, {"k", "k"},
	{"pgdn", tcell.KeyPgDn}, {"pgup", tcell.KeyPgUp}, {"home", tcell.KeyHome}, {"end", tcell.KeyEnd},
	{"enter", tcell.KeyEnter},
}

// noGrant is whoami for a person with no role left.
const noGrant = `{"name":"alice@example.com","key":"SHA256:SAMPLE0000000000000000000000000000000000000","roles":[],"box":"deploy.example.com","version":"v0.7.0","protocol":1,"token_expires_at":"@9m"}`

// statusWith is app's status fixture with its first n deploys.
func statusWith(t *testing.T, app string, n int) string {
	t.Helper()
	b, err := os.ReadFile("demo/fixtures/status/" + app + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var st map[string]any
	if err := json.Unmarshal(b, &st); err != nil {
		t.Fatal(err)
	}
	ds, _ := st["deploys"].([]any)
	st["deploys"] = ds[:min(n, len(ds))]
	out, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// noRow is a way for a selectable table to come to have no row: setup
// on the fake, then to on the screens, from the apps list.
type noRow struct {
	name  string
	setup func(*demo.Fake)
	to    func(*harness)
	// screen is where it leaves the person.
	screen model.Screen
}

// noRows are every way the apps list and an app's deploys come to show
// no row that the screens have. The apps list keeps its headings, a
// state tview's moves do not return from: most cases select a row below the
// first before, so that the selection held is one the table no longer
// has. An app's deploys are cleared of their headings too, a table tview
// returns from by itself: those cases hold that a move there still
// returns, and TestOneDoor that the table is a door.Table.
var noRows = []noRow{
	{"a filter matching none", nil, func(h *harness) { h.press("/", "zzz", tcell.KeyEnter) }, model.ScreenApps},
	{"a filter matching none, the third row selected", nil, func(h *harness) {
		h.press(tcell.KeyDown, tcell.KeyDown, "/", "zzz", tcell.KeyEnter)
	}, model.ScreenApps},
	{"a filter of the marked rows with none marked", func(f *demo.Fake) { f.Body("apps.json", `{"apps": [{"name": "docs"}, {"name": "search"}]}`) }, func(h *harness) {
		h.press(tcell.KeyDown, "/", "!", tcell.KeyEnter)
	}, model.ScreenApps},
	{"sorted with no row shown", nil, func(h *harness) { h.press(tcell.KeyDown, tcell.KeyDown, "/", "zzz", tcell.KeyEnter, "s") }, model.ScreenApps},
	{"resized to the smallest with no row shown", nil, func(h *harness) {
		h.press(tcell.KeyDown, tcell.KeyDown, "/", "zzz", tcell.KeyEnter)
		h.on(func() { h.scr.(*sizedSim).SetSize(minW, minH) })
	}, model.ScreenApps},
	{"a box that lists no app", func(f *demo.Fake) { f.Body("apps.json", `{"apps": []}`) }, nil, model.ScreenApps},
	{"the list's first read failed", func(f *demo.Fake) { f.Set("apps", fiveHundred()) }, nil, model.ScreenApps},
	{"a read of the list that lists none, the third row selected", nil, func(h *harness) {
		h.press(tcell.KeyDown, tcell.KeyDown)
		h.fake.Body("apps.json", `{"apps": []}`)
		h.now = h.now.Add(model.AppsEvery)
		h.pump()
	}, model.ScreenApps},
	{"every grant taken away, the third row selected", nil, func(h *harness) {
		h.press(tcell.KeyDown, tcell.KeyDown)
		h.fake.Body("whoami.json", noGrant)
		h.fake.Body("apps.json", `{"apps": []}`)
		h.now = t0.Add(model.MeAlways)
		h.pump()
	}, model.ScreenApps},
	{"another key's answer dropped the list, then r with the list failing, the third row selected", nil, func(h *harness) {
		h.press(tcell.KeyDown, tcell.KeyDown)
		h.fake.Body("whoami.json", otherKey)
		h.now = t0.Add(model.MeAlways)
		h.pump()
		delete(h.fake.Bodies, "whoami.json")
		h.fake.Set("apps", fiveHundred())
		h.press("r")
	}, model.ScreenApps},
	{"an app with no deploy", nil, func(h *harness) { h.open(app("wiki")) }, model.ScreenApp},
	{"a read of an app's status that lists no deploy, the third selected", nil, func(h *harness) {
		h.open(app("blog"))
		h.press(tcell.KeyDown, tcell.KeyDown)
		h.fake.Body("status/blog.json", statusWith(h.t, "blog", 0))
		h.now = h.now.Add(model.FocusEvery)
		h.pump()
	}, model.ScreenApp},
}

// TestNoRowTakesNoMove: on a table with no row to select, each key the
// table takes comes back at once and changes nothing on screen, and q
// then quits, however the table came to have none.
func TestNoRowTakesNoMove(t *testing.T) {
	t.Parallel()
	for _, c := range noRows {
		for _, m := range moves {
			t.Run(c.name+"/"+m.name, func(t *testing.T) {
				h := start(t, 100, 30, c.setup)
				if c.to != nil {
					c.to(h)
				}
				st := h.stack()
				if top := st[len(st)-1]; top.Screen != c.screen {
					t.Fatalf("left on %+v", top)
				}
				switch c.screen {
				case model.ScreenApps:
					if len(h.u.front().appRows) != 0 {
						t.Fatalf("the list shows %d rows", len(h.u.front().appRows))
					}
				case model.ScreenApp:
					if len(h.u.front().deployRows) != 0 {
						t.Fatalf("the app's screen shows %d deploys", len(h.u.front().deployRows))
					}
				}
				before := h.screen()
				h.within(m.key)
				if after := h.screen(); after != before {
					t.Errorf("the frame changed:\n%s\nwas:\n%s", after, before)
				}
				if got := h.stack(); !slices.Equal(got, st) {
					t.Errorf("the stack went from %+v to %+v", st, got)
				}
				h.quit('q')
				select {
				case <-h.done:
				case <-time.After(keyBack):
					t.Fatal("q did not end the event loop")
				}
			})
		}
	}
}

// selectedRow is the row the table's selection is on, and the rows
// under its headings, read between two frames as a key would.
func (h *harness) selectedRow(deploys bool) (row, rows int) {
	h.loop(func() {
		t := h.u.apps
		if deploys {
			t = h.u.deploys
		}
		row, _ = t.GetSelection()
		rows = t.GetRowCount() - 1
	})
	return row, rows
}

// TestFewerRowsThanTheSelection: when a read leaves a table fewer rows
// than the row selected, the selection is on one of them: on the apps
// list the first, its app being gone; on an app's deploys the last, the
// nearest to where it was. Each key the table takes then comes back.
func TestFewerRowsThanTheSelection(t *testing.T) {
	t.Parallel()
	for _, m := range moves {
		t.Run("apps/"+m.name, func(t *testing.T) {
			h := start(t, 100, 30, nil)
			h.press(tcell.KeyEnd)
			if row, rows := h.selectedRow(false); row != 12 || rows != 12 {
				t.Fatalf("End selects row %d of %d", row, rows)
			}
			h.fake.Body("apps.json", `{"apps": [{"name": "blog"}, {"name": "shop"}]}`)
			h.now = h.now.Add(model.AppsEvery)
			h.pump()
			if row, rows := h.selectedRow(false); row != 1 || rows != 2 {
				t.Fatalf("after the read, row %d of %d is selected", row, rows)
			}
			h.within(m.key)
			if row, rows := h.selectedRow(false); m.key != tcell.KeyEnter && (row < 1 || row > rows) {
				t.Errorf("after the key, row %d of %d is selected", row, rows)
			}
		})
		t.Run("deploys/"+m.name, func(t *testing.T) {
			h := start(t, 100, 30, nil)
			h.open(app("blog"))
			h.press(tcell.KeyEnd)
			if row, rows := h.selectedRow(true); row != 6 || rows != 6 {
				t.Fatalf("End selects row %d of %d", row, rows)
			}
			h.fake.Body("status/blog.json", statusWith(t, "blog", 2))
			h.now = h.now.Add(model.FocusEvery)
			h.pump()
			if row, rows := h.selectedRow(true); row != 2 || rows != 2 {
				t.Fatalf("after the read, row %d of %d is selected", row, rows)
			}
			h.within(m.key)
			if h.top().Screen == model.ScreenApp {
				if row, rows := h.selectedRow(true); row < 1 || row > rows {
					t.Errorf("after the key, row %d of %d is selected", row, rows)
				}
			}
		})
	}
}

// TestRowsComeBack: when rows come back to a table that had none, the
// selection is on one: on the apps list the first, as when the app
// selected before is not listed; on an app's deploys the row it was on,
// as when its deploy is gone.
func TestRowsComeBack(t *testing.T) {
	t.Parallel()
	h := start(t, 100, 30, nil)
	h.press(tcell.KeyDown, tcell.KeyDown, "/", "zzz", tcell.KeyEnter)
	h.within(tcell.KeyDown)
	h.press("/", tcell.KeyEscape)
	if row, rows := h.selectedRow(false); row != 1 || rows != 12 {
		t.Errorf("the filter cleared, row %d of %d is selected", row, rows)
	}

	h.open(app("blog"))
	h.press(tcell.KeyDown, tcell.KeyDown)
	h.fake.Body("status/blog.json", statusWith(t, "blog", 0))
	h.now = h.now.Add(model.FocusEvery)
	h.pump()
	h.within(tcell.KeyDown)
	delete(h.fake.Bodies, "status/blog.json")
	h.now = h.now.Add(model.FocusEvery)
	h.pump()
	if row, rows := h.selectedRow(true); row != 3 || rows != 6 {
		t.Errorf("the deploys back, row %d of %d is selected", row, rows)
	}
}

// TestNoRowOpensNothing: d on the apps list, which opens the selected
// app (and its failed deploy), opens nothing when no row is shown, as
// enter does not (TestNoRowTakesNoMove).
func TestNoRowOpensNothing(t *testing.T) {
	t.Parallel()
	for _, c := range noRows {
		if c.screen != model.ScreenApps {
			continue
		}
		t.Run(c.name, func(t *testing.T) {
			h := start(t, 100, 30, c.setup)
			if c.to != nil {
				c.to(h)
			}
			st := h.stack()
			h.within("d")
			if got := h.stack(); !slices.Equal(got, st) {
				t.Errorf("d took the stack from %+v to %+v", st, got)
			}
		})
	}
}
