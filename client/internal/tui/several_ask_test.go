package tui

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/smallhoursorg/motel/client/internal/tui/demo"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// stops has box i's whoami fail with err ("another": answer about
// another key), read by its own engine 10 s on, and draws the frame after.
func (h *several) stops(i int, err error) {
	h.t.Helper()
	h.stopsUnseen(i, err)
	h.sync()
}

func (h *several) stopsUnseen(i int, err error) {
	h.t.Helper()
	if err == nil {
		h.fakes[i].Body("whoami.json", otherKey)
	}
	h.fakes[i].Set("whoami", err)
	h.now = h.now.Add(10 * time.Second)
	h.loop(func() { h.box(i).S.Engine.Again(h.now, model.Job{Kind: model.KWhoAmI}) })
	h.pumpUnseen()
	if h.box(i).S.Engine.Stopped() == model.Running {
		h.t.Fatalf("box %d did not stop", i)
	}
}

var refusedKey = &model.Failure{Kind: model.FailSignedOut, Message: "the box did not accept your key"}

// own is a crowd whose boxes each list one app of their own, app-b01 on
// b01.example.com.
func own(n int) func(func() time.Time) []demo.FakeBox {
	return func(now func() time.Time) []demo.FakeBox {
		fbs := crowd(n)(now)
		for i := range fbs {
			fbs[i].Fake.Body("apps.json", ownApps(i, ""))
		}
		return fbs
	}
}

// ownApps is box i's list of apps, after its own app one more named more.
func ownApps(i int, more string) string {
	s := fmt.Sprintf(`{"apps":[{"name":"app-b%02d","summary":{"phase":"idle","running":true}}`, i+1)
	if more != "" {
		s += `,{"name":"` + more + `","summary":{"phase":"idle","running":true}}`
	}
	return s + `]}`
}

// overlay is what the overlay's border says and the rows inside it.
func (h *several) overlay() (title, text string) {
	rows := strings.Split(strings.TrimSuffix(h.screen(), "\n"), "\n")
	for _, r := range rows[5 : len(rows)-2] {
		text += strings.TrimRight(strings.Trim(r, "║"), " ") + "\n"
	}
	return strings.Trim(rows[4], "╔═╗ "), text
}

// TestOverlayKeepsItsBox (phase 2's test 16; 3.1, A8, A9): c and y with
// the cursor on the top row and on the third, of the list of boxes, and on
// the third of that of their backups for what differs there, and each thing that can come between
// the frame and the key, or between the overlay and P. The border, the
// command, the answer and what P prints are of the box whose row was
// reversed when the person put the cursor there; and the cursor is on it
// once the overlay is closed.
func TestOverlayKeepsItsBox(t *testing.T) {
	t.Parallel()
	const n = 4
	size := func(h *several, w, hh int) { h.on(func() { h.scr.(*beeps).SetSize(w, hh) }) }
	// lists says box i lists apps, as its own app and one more, from now on.
	command := map[string]string{"1": "motel apps --box ", "4": "motel backup status --box "}
	ownBackups := func(i int, healthy bool) string {
		return fmt.Sprintf(`{"at":"2026-11-15T14:12:30Z","healthy":%v,"apps":[{"name":"app-b%02d","healthy":%v,"result":"ok","last_complete_backup":"2026-11-15T14:00:00Z","fresh":true,"restore_proven":null,"restore_proven_lately":false}],"running":[],"unrecognised_units":[],"lines":[]}`, healthy, i+1, healthy)
	}
	var tab string
	// worse has box i's row sort to the top.
	worse := func(h *several, i int, drawn bool) {
		if tab == "1" {
			h.says(i, "critical", drawn)
			return
		}
		h.fakes[i].Body("backups.json", ownBackups(i, false))
		h.now = h.now.Add(model.AgainAfter)
		h.loop(func() { h.u.askAll() })
		if h.pumpUnseen(); drawn {
			h.sync()
		}
	}
	lists := func(h *several, i int) {
		h.fakes[i].Body("apps.json", ownApps(i, "new"))
		h.now = h.now.Add(time.Minute)
		h.pumpUnseen()
	}
	events := []struct {
		name string
		// do acts on the cursor's box and another; the answer held after
		// it is the box's with the app new, or none.
		do         func(h *several, box, other int)
		more, none bool
		// on4: pressed on tab 4 too.
		on4 bool
	}{
		{name: "nothing", do: func(*several, int, int) {}},
		{name: "another box sorts to its row", do: func(h *several, _, other int) { worse(h, other, false) }, on4: true},
		{name: "it sorts away, and the frame is drawn", do: func(h *several, box, _ int) { worse(h, box, true) }, on4: true},
		{name: "a new list from every box", do: func(h *several, box, other int) { lists(h, other); lists(h, box) }, more: true},
		{name: "it stops", do: func(h *several, box, _ int) { h.stopsUnseen(box, refusedKey) }},
		{name: "another box stops", do: func(h *several, _, other int) { h.stopsUnseen(other, refusedKey) }},
		{name: "it answers about another key", do: func(h *several, box, _ int) { h.stopsUnseen(box, nil) }, none: true, on4: true},
		{name: "a taller window and back", do: func(h *several, _, _ int) { size(h, 80, 40); size(h, 80, 16) }},
		{name: "a window too small and back", do: func(h *several, _, _ int) { size(h, 59, 16); size(h, 80, 16) }},
		{name: "ctrl-r and r", do: func(h *several, _, _ int) { h.tap(tcell.KeyCtrlR, "r") }},
	}
	cases := 0
	for _, on := range []struct {
		tab string
		box int
	}{{"1", 0}, {"1", 2}, {"4", 2}} {
		tab = on.tab
		box := on.box
		for _, e := range events {
			if tab == "4" && !e.on4 {
				continue
			}
			for _, mode := range []string{"c", "y"} {
				for _, before := range []bool{true, false} {
					cases++
					host := fmt.Sprintf("b%02d.example.com", box+1)
					what := fmt.Sprintf("tab %s, %s, %s, before the key %v, %s", tab, host, e.name, before, mode)
					h := startOver(t, 80, 16, own(n))
					for i, f := range h.fakes {
						f.Body("backups.json", ownBackups(i, true))
					}
					picked := h.picked
					if tab == "4" {
						picked = func() string { return h.pickedBackup().box + ".example.com" }
					}
					h.press(tab)
					for range box + 1 {
						h.press(tcell.KeyDown)
					}
					if got := picked(); got != host {
						t.Fatalf("%s: the cursor is on %q", what, got)
					}
					key := func(k any) { h.loop(func() { h.u.key(event(k)) }) }
					other := (box + 1) % n
					if before {
						e.do(h, box, other)
						key(mode)
					} else {
						h.press(mode)
						e.do(h, box, other)
					}
					h.sync()
					title, text := h.overlay()
					command := command[tab] + host
					want := map[string]string{"c": "command · " + host, "y": "the box's answer · " + host}[mode]
					if title != want {
						t.Errorf("%s: the border says %q, want %q", what, title, want)
					}
					if has := strings.Contains(text, "  "+command+"\n"); has != (mode == "c" || !e.none) || mode == "c" && !strings.Contains(text, "  "+command+" --json\n") || strings.Count(text, "--box ") != strings.Count(text, "--box "+host) {
						t.Errorf("%s: the command drawn is not %q:\n%s", what, command, text)
					}
					if none := strings.Contains(text, "no answer to show: this box is asked nothing until r"); mode == "y" && none != e.none {
						t.Errorf("%s: with an answer held %v, it says\n%s", what, !e.none, text)
					}
					key(tcell.KeyEscape)
					h.sync()
					if got := picked(); got != host {
						t.Errorf("%s: the overlay closed, the cursor is on %q", what, got)
					}
					key(mode)
					if !before && e.name == "another box sorts to its row" {
						// Not drawn before P.
						worse(h, box, false)
					}
					prints := command + "\n"
					if mode == "y" {
						prints = ownApps(box, map[bool]string{true: "new"}[e.more]) + "\n"
						if tab == "4" {
							prints = ownBackups(box, h.fakes[box].Bodies["backups.json"] == ownBackups(box, true)) + "\n"
						}
						if e.none {
							continue
						}
					}
					if h.quit('P'); h.u.Print != prints {
						t.Errorf("%s: P prints %q, want %q", what, h.u.Print, prints)
					}
				}
			}
		}
	}
	t.Logf("%d cases", cases)
}

func event(k any) *tcell.EventKey {
	if k, ok := k.(tcell.Key); ok {
		return tcell.NewEventKey(k, 0, tcell.ModNone)
	}
	return tcell.NewEventKey(tcell.KeyRune, []rune(k.(string))[0], tcell.ModNone)
}

// TestOverlayTakesTheOtherKey: y after c and c after y are the same
// box's; c and y on each row in turn are that row's; and c on that box's own apps, once it is selected, is that
// screen's, with no box in the border.
func TestOverlayTakesTheOtherKey(t *testing.T) {
	t.Parallel()
	h := startOver(t, 80, 24, own(3))
	h.press()
	h.press("j", "j", "c")
	h.says(2, "critical", false)
	h.press("y")
	if title, text := h.overlay(); title != "the box's answer · b02.example.com" || !strings.Contains(text, `"app-b02"`) {
		t.Errorf("y after c: %q\n%s", title, text)
	}
	h.says(2, "", false)
	h.press("c")
	if title, text := h.overlay(); title != "command · b02.example.com" || !strings.Contains(text, "the apps list, which gives this row APPS and LOOK:") || strings.Contains(text, "a row for each app") {
		t.Errorf("c after y: %q\n%s", title, text)
	}
	// Each box's in turn, the answers as long as each other and read at
	// the same time.
	h.press(tcell.KeyEscape, tcell.KeyHome)
	for _, box := range []string{"b01", "b02", "b03"} {
		for _, key := range []string{"c", "y"} {
			h.press(key)
			if _, text := h.overlay(); !strings.Contains(text, "  motel apps --box "+box+".example.com\n") {
				t.Errorf("%s on %s after its neighbour's:\n%s", key, box, text)
			}
			h.press(tcell.KeyEscape)
		}
		h.press("j")
	}
	h.press("k", tcell.KeyEnter, "2", "c")
	if title, text := h.overlay(); h.at() != 1 || title != "command" || !strings.Contains(text, "the same read from a shell:") || !strings.Contains(text, "a row for each app") || !strings.Contains(text, "motel apps --box b02.example.com\n") {
		t.Errorf("c on the box's own apps: stop %d, %q\n%s", h.at(), title, text)
	}
}

// TestOverlayBorder: at 60 columns the border tells 6.8's pair of long
// names apart, each cut in its middle, and holds a name that fits whole.
func TestOverlayBorder(t *testing.T) {
	t.Parallel()
	hosts := []string{"customer-portal-eu-production.example.com", "customer-portal-us-production.example.com", "dev.example.com"}
	h := startOver(t, 60, 16, func(now func() time.Time) (out []demo.FakeBox) {
		for _, host := range hosts {
			f := &demo.Fake{Now: now, Host: host}
			f.Body("whoami.json", strings.Replace(boxWhoami, "@BOX@", host, 1))
			out = append(out, demo.FakeBox{Host: host, Fake: f})
		}
		return out
	})
	h.press()
	for _, want := range []string{
		"╔ the box's answer · customer-portal-eu-pr…ion.example.com ╗",
		"╔ the box's answer · customer-portal-us-pr…ion.example.com ╗",
		"╔═══════════ the box's answer · dev.example.com ═══════════╗",
	} {
		// No box is marked, so the rows are in the run's order.
		h.press("j", "y")
		if got := strings.Split(h.screen(), "\n")[4]; got != want {
			t.Errorf("the border is\n%s, want\n%s", got, want)
		}
		h.press(tcell.KeyEscape)
	}
	h.press(tcell.KeyHome, "c")
	if got := strings.Split(h.screen(), "\n")[4]; got != "╔═══ command · "+hosts[0]+" ══╗" {
		t.Errorf("the command's border is %s", got)
	}
}

// TestNoAnswerOnTheList (6.9's table): y on a box with no list held, in
// each state that gives none, says why; with one held it shows it, though
// the newest read failed or every read has stopped. The rows of apps, alerts
// and backups, whose other states are TestOverlayOfARow's and
// TestBackupsEnter's, say the same of a read
// that got no answer.
func TestNoAnswerOnTheList(t *testing.T) {
	t.Parallel()
	fail := func(k model.Fail) *model.Failure { return &model.Failure{Kind: k, Message: "a failure"} }
	const asking, stopped = "no answer yet to show", "no answer to show: this box is asked nothing until r"
	const refused, notFound, failed = "no answer to show: the box refused this read", "no answer to show: the box answered this read 404", "no answer to show: the last read failed"
	for _, c := range []struct {
		name   string
		whoami error
		apps   error
		want   string
	}{
		{"signed out", fail(model.FailSignedOut), nil, stopped},
		{"not signed", fail(model.FailNotSigned), nil, stopped},
		{"a bad certificate", fail(model.FailCertificate), nil, stopped},
		{"another key or box", nil, fail(model.FailAboutAnother), stopped},
		{"refused", nil, fail(model.FailForbidden), refused},
		{"a 404", nil, fail(model.FailNotFound), notFound},
		{"no answer", nil, fail(model.FailNoAnswer), failed},
		{"not to be used", nil, fail(model.FailUnusable), failed},
		{"a 429", nil, fail(model.FailSlowed), failed},
	} {
		h := startOver(t, 80, 24, own(2))
		h.fakes[0].Set("whoami", c.whoami)
		h.fakes[0].Set("apps", c.apps)
		says := func(when, want string) {
			t.Helper()
			rows := strings.Split(h.screen(), "\n")
			if got := strings.TrimRight(strings.Trim(rows[5], "║"), " "); got != want || !strings.Contains(rows[4], "b01.example.com") {
				t.Errorf("%s, %s: under %s y says %q, want %q", c.name, when, rows[4], got, want)
			}
		}
		h.tap("j", "y")
		says("before any answer", asking)
		h.pump()
		says("after", c.want)
		if c.want != stopped {
			h.fakes[0].Set("apps", nil)
			h.now = h.now.Add(time.Minute)
			h.press(tcell.KeyCtrlR)
			h.fakes[0].Set("apps", c.apps)
			h.now = h.now.Add(2 * time.Minute)
			h.press()
			if _, text := h.overlay(); !strings.Contains(text, `"app-b01"`) {
				t.Errorf("%s with a list held: y shows\n%s", c.name, text)
			}
			continue
		}
		if c.whoami != nil {
			h.tap("r")
			says("r pressed, whoami not answered", asking)
		}
	}
	h := startOver(t, 80, 24, own(2))
	for v, j := range map[model.View]model.Job{
		{Screen: model.ScreenAllApps}:                   {Kind: model.KApps},
		{Screen: model.ScreenAllAlerts}:                 {Kind: model.KBoxAlerts},
		{Screen: model.ScreenAllBackups}:                {Kind: model.KBackups},
		{Screen: model.ScreenAppAlerts, App: "app-b01"}: {Kind: model.KAlerts, App: "app-b01"},
	} {
		b := h.box(0)
		h.fakes[0].Set(map[model.Kind]string{model.KApps: "apps", model.KBoxAlerts: "box-alerts", model.KBackups: "backups", model.KAlerts: "alerts:app-b01"}[j.Kind], fail(model.FailNoAnswer))
		h.loop(func() {
			if got := b.S.NoAnswer(v); got != asking {
				t.Errorf("%v before any answer: y says %q", v, got)
			}
			apply, _ := b.S.Fetch(context.Background(), h.fakes[0], j)
			apply()
			if got := b.S.NoAnswer(v); got != failed {
				t.Errorf("%v after a read with no answer: y says %q, want %q", v, got, failed)
			}
		})
	}
	h = startOver(t, 80, 24, own(2))
	h.press()
	h.press("j", "y")
	h.stops(0, refusedKey)
	if _, text := h.overlay(); !strings.Contains(text, `"app-b01"`) {
		t.Errorf("stopped with a list held: y shows\n%s", text)
	}
}

// TestOverlayOfARow: c and y on a row of the lists of every box's apps and
// alerts, on a box viewed and on one by app grants on two apps, with each
// thing that can come between the frame and the key, or while the overlay is
// open. The border, the command and what P prints are those of the box, and of
// the app where its alerts are read alone, whose row was drawn reversed. The
// answer is the newest the box gave, with when it came, and one refused is
// not shown. The overlay closed, the cursor is on the row, or gone with it.
func TestOverlayOfARow(t *testing.T) {
	t.Parallel()
	alerts := func(of, name string) string {
		return boxAlerts(strings.Replace(alertRow(name, "critical", t0), `{`, `{"app":"a00","instance":"`+of+`",`, 1))
	}
	apps := func(names ...string) string {
		return `{"apps":[{"name":"` + strings.Join(names, `","summary":{"phase":"idle","running":true}},{"name":"`) + `","summary":{"phase":"idle","running":true}}]}`
	}
	fail := func(k model.Fail) error { return &model.Failure{Kind: k, Message: "a failure"} }
	const stopped, refused, notFound = "no answer to show: this box is asked nothing until r", "no answer to show: the box refused this read", "no answer to show: the box answered this read 404"
	rows := []struct {
		tab, box, command, file, key, held, newer string
	}{
		{"2", "prod", "motel apps --box prod.example.com", "apps.json", "apps", apps("a00", "of-prod"), apps("b", "of-prod")},
		{"2", "www", "motel apps --box www.example.com", "apps.json", "apps", apps("a00", "a01"), apps("a01")},
		{"3", "prod", "motel monitor alerts --box prod.example.com", "box-alerts.json", "box-alerts", alerts("of-prod", "disk"), alerts("of-prod", "cert")},
		{"3", "www", "motel monitor alerts --app a00 --box www.example.com", "alerts/a00.json", "alerts:a00", alerts("of-www", "disk"), alerts("of-www", "cert")},
	}
	both, tab3 := [2]bool{true, true}, [2]bool{false, true}
	events := []struct {
		name string
		do   func(h *several, i int, file, key, newer string)
		// On tabs 2 and 3: newer says the newer answer is held after it, old
		// that the one held is the first, gone that the row is gone; says is
		// what y says with none held.
		newer, old, gone [2]bool
		says             [2]string
	}{
		{name: "nothing", do: func(*several, int, string, string, string) {}},
		{name: "the other boxes' answers", do: func(h *several, i int, file, _, newer string) {
			for j, f := range h.fakes {
				if j != i {
					f.Body(file, strings.ReplaceAll(newer, "of-", "not-"))
				}
			}
		}},
		{name: "its row goes", do: func(h *several, i int, file, _, newer string) { h.fakes[i].Body(file, newer) }, newer: both, gone: both},
		{name: "no answer", do: func(h *several, i int, _, key, _ string) { h.fakes[i].Set(key, fail(model.FailNoAnswer)) }, old: both},
		{name: "refused", do: func(h *several, i int, _, key, _ string) { h.fakes[i].Set(key, fail(model.FailForbidden)) }, old: both, gone: tab3, says: [2]string{"", refused}},
		{name: "a 404", do: func(h *several, i int, _, key, _ string) { h.fakes[i].Set(key, fail(model.FailNotFound)) }, old: both, gone: tab3, says: [2]string{"", notFound}},
		{name: "it stops", do: func(h *several, i int, _, _, _ string) { h.fakes[i].Set("whoami", refusedKey) }, old: both},
		{name: "it answers about another key", do: func(h *several, i int, _, _, _ string) { h.fakes[i].Body("whoami.json", otherKey) }, gone: both, says: [2]string{stopped, stopped}},
		{name: "the role is another", do: func(h *several, i int, _, _, _ string) {
			h.fakes[i].Body("whoami.json", strings.Replace(h.fakes[3-i].Bodies["whoami.json"], h.box(3-i).S.Host, h.box(i).S.Host, 1))
		}, old: tab3, gone: tab3},
	}
	const before, after = "2026-11-15 14:12:40", "2026-11-15 14:13:40"
	if got := t0.UTC().Format(time.DateTime); got != before {
		t.Fatalf("the run starts at %s", got)
	}
	boxes := func(now func() time.Time) []demo.FakeBox {
		fbs := []demo.FakeBox{grants(now, "dev.example.com", -1), grants(now, "prod.example.com", -1), grants(now, "www.example.com", 2)}
		for _, fb := range fbs {
			name, _, _ := strings.Cut(fb.Host, ".")
			list := apps("a00", "of-"+name)
			if name == "www" {
				list = apps("a00", "a01")
			}
			fb.Fake.Body("apps.json", list)
			fb.Fake.Body("box-alerts.json", alerts("of-"+name, "disk"))
			fb.Fake.Body("alerts/a00.json", alerts("of-"+name, "disk"))
			fb.Fake.Body("alerts/a01.json", alerts("not-a00", "cron"))
		}
		return fbs
	}
	for _, row := range rows {
		for n, e := range events {
			for _, first := range []bool{true, false} {
				what := fmt.Sprintf("tab %s, %s, %s, before the key %v", row.tab, row.box, e.name, first)
				h := startOver(t, 80, 26, boxes)
				h.press()
				i, at := slices.Index([]string{"dev", "prod", "www"}, row.box), 0
				if row.tab == "3" {
					at = 1
				}
				picked := h.pickedApp
				if at == 1 {
					picked = h.pickedAlert
				}
				for h.press(row.tab); picked().box != row.box || picked().app != []string{"a00", "disk"}[at]; h.tap(tcell.KeyDown) {
				}
				was := picked()
				happens := func() {
					e.do(h, i, row.file, row.key, row.newer)
					h.now = h.now.Add(time.Minute)
					h.loop(func() { h.u.askAll() })
					h.pumpUnseen()
				}
				modes := []string{"c", "y"}
				if n%2 == 0 {
					modes = []string{"y", "c"}
				}
				if first {
					happens()
				}
				h.tap(modes[0])
				if !first {
					happens()
				}
				h.sync()
				held, came := row.held, after
				if e.newer[at] {
					held = row.newer
				}
				if e.old[at] {
					came = before
				}
				for _, mode := range modes {
					if mode != modes[0] {
						h.tap(mode)
					}
					title, text := h.overlay()
					if want := map[string]string{"c": "command · ", "y": "the box's answer · "}[mode] + row.box + ".example.com"; title != want {
						t.Errorf("%s: %s is titled %q, want %q", what, mode, title, want)
					}
					if mode == "y" && e.says[at] != "" {
						if strings.TrimSpace(text) != e.says[at] || strings.Contains(h.foot(), "P quit") {
							t.Errorf("%s: y says\n%s\nwant %q", what, text, e.says[at])
						}
						continue
					}
					if !strings.Contains(text, "\n  "+row.command+"\n") || strings.Count(text, "--box ") != strings.Count(text, row.command) {
						t.Errorf("%s: %s does not give %q alone:\n%s", what, mode, row.command, text)
					}
					if mode == "c" && at == 0 != strings.HasPrefix(text, "the box's list of apps:\n") || mode == "y" && at == 0 != strings.HasPrefix(text, "the box's list of apps, from\n") {
						t.Errorf("%s: %s begins\n%s", what, mode, text)
					}
					if e.says[at] == "" && !strings.Contains(text, ", fetched "+came+" UTC)") {
						t.Errorf("%s: %s does not say the answer came at %s:\n%s", what, mode, came, text)
					}
					if mark := `"` + map[bool]string{true: "of-" + row.box, false: "a01"}[at == 1 || row.box == "prod"] + `"`; mode == "y" && (!strings.Contains(text, mark) || strings.Contains(text, "not-")) {
						t.Errorf("%s: y is not the box's answer:\n%s", what, text)
					}
				}
				h.tap(tcell.KeyEscape)
				if now := picked(); e.gone[at] && now.app != "" || !e.gone[at] && (now.app != was.app || now.box != was.box) {
					t.Errorf("%s: the overlay closed, the cursor is on %+v, from %+v:\n%s", what, now, was, h.screen())
				}
				if e.gone[at] {
					continue
				}
				h.tap(modes[0])
				want := row.command + "\n"
				if modes[0] == "y" {
					want = held + "\n"
				}
				if h.quit('P'); h.u.Print != want {
					t.Errorf("%s: P after %s prints %q, want %q", what, modes[0], h.u.Print, want)
				}
			}
		}
	}
}

// TestOverlayOfTheRowsApp: with app grants only, y on each app's alert is that
// app's answer and not the other's, the first app listed or the second.
func TestOverlayOfTheRowsApp(t *testing.T) {
	t.Parallel()
	h := startOver(t, 80, 26, func(now func() time.Time) []demo.FakeBox {
		fbs := []demo.FakeBox{grants(now, "prod.example.com", 0), grants(now, "www.example.com", 2)}
		for _, app := range []string{"a00", "a01"} {
			fbs[1].Fake.Body("alerts/"+app+".json", monitored(alertRow("by-"+app, "critical", t0)))
		}
		return fbs
	})
	h.press()
	h.press("3")
	for _, c := range [][2]string{{"a00", "a01"}, {"a01", "a00"}} {
		h.press(tcell.KeyHome)
		if h.pickedAlert().app != "by-"+c[0] {
			h.press(tcell.KeyDown)
		}
		h.press("y")
		if _, text := h.overlay(); !strings.Contains(text, "--app "+c[0]+" ") || !strings.Contains(text, `"by-`+c[0]+`"`) || strings.Contains(text, "by-"+c[1]) {
			t.Errorf("y on %s's alert shows\n%s", c[0], text)
		}
		h.press(tcell.KeyEscape)
	}
}

// TestOverlaySaysOld: c and y on a row drawn old say so of the answer, with
// the date it came: with its box silent or stopped, or its read failed or
// refused. On a row not old they give the date alone, and an overlay keeps
// what it said as the row turns old. A newer answer is not said to be old.
// The second box's app is read from a list that is filtered.
func TestOverlaySaysOld(t *testing.T) {
	t.Parallel()
	fail := func(k model.Fail) error { return &model.Failure{Kind: k, Message: "a failure"} }
	const day = 24 * time.Hour
	all := []string{"whoami", "apps", "box-alerts", "alerts:a00", "alerts:a01"}
	for _, c := range []struct {
		name  string
		fails []string
		by    error
		after time.Duration
		// old is on tabs 1, 2 and 3.
		old [3]bool
	}{
		{name: "answering", after: 10 * time.Second},
		{name: "silent for 26 hours", fails: all, by: fail(model.FailNoAnswer), after: day + 2*time.Hour, old: [3]bool{true, true, true}},
		{name: "signed out", fails: all, by: refusedKey, after: 2 * time.Minute, old: [3]bool{true, true, true}},
		{name: "its list refused", fails: []string{"apps"}, by: fail(model.FailForbidden), after: 2 * time.Minute, old: [3]bool{true, true, false}},
		{name: "its list failed", fails: []string{"apps"}, by: fail(model.FailUnusable), after: 2 * time.Minute, old: [3]bool{true, true, false}},
		{name: "its alerts failed", fails: []string{"box-alerts", "alerts:a00"}, by: fail(model.FailUnusable), after: 2 * time.Minute, old: [3]bool{false, false, true}},
	} {
		for i, box := range []string{"prod", "www"} {
			for tab, old := range c.old {
				what := fmt.Sprintf("%s, tab %d, %s", c.name, tab+1, box)
				h := startOver(t, 80, 24, func(now func() time.Time) []demo.FakeBox {
					fbs := []demo.FakeBox{grants(now, "prod.example.com", -1), grants(now, "www.example.com", 2)}
					for _, fb := range fbs {
						// Of no severity motel has: its mark is a ? of its own.
						alert := strings.Replace(alertRow("disk", "odd", t0), "{", `{"app":"a00",`, 1)
						fb.Fake.Body("apps.json", `{"apps":[{"name":"a00","summary":{"phase":"idle","running":true}},{"name":"a01","summary":{"phase":"idle","running":true}}]}`)
						fb.Fake.Body("box-alerts.json", boxAlerts(alert))
						fb.Fake.Body("alerts/a00.json", monitored(alert))
						fb.Fake.Body("alerts/a01.json", monitored())
					}
					return fbs
				})
				h.press()
				if tab == 1 && box == "www" {
					h.press("2", "/", "a01", tcell.KeyEnter)
				}
				row := func() bool {
					h.press(fmt.Sprint(tab+1), tcell.KeyHome)
					for range 6 {
						if at := h.list().on; at.Box == i {
							return true
						}
						h.press(tcell.KeyDown)
					}
					return false
				}
				says := func(when, want string) {
					t.Helper()
					for _, mode := range []string{"c", "y"} {
						h.press(mode)
						if _, text := h.overlay(); !strings.Contains(strings.Join(strings.Fields(text), " "), "B, "+want+" UTC)") {
							t.Errorf("%s, %s: %s does not say %q:\n%s", what, when, mode, want, h.screen())
						}
					}
				}
				if !row() {
					t.Fatalf("%s: no row", what)
				}
				says("before", "fetched 2026-11-15 14:12:40")
				turn := func(by error, d time.Duration) {
					for _, f := range c.fails {
						h.fakes[i].Set(f, by)
					}
					h.now = h.now.Add(d)
					h.press()
					h.loop(func() { h.u.askAll() })
					h.press()
				}
				if turn(c.by, c.after); old {
					says("open as it turned old", "fetched 2026-11-15 14:12:40")
				}
				h.press(tcell.KeyEscape)
				if !row() {
					t.Fatalf("%s: no row", what)
				}
				if old {
					says("opened again", "old: fetched 2026-11-15 14:12:40")
				} else {
					says("opened again", "fetched "+t0.Add(c.after).UTC().Format(time.DateTime))
				}
				if turn(nil, time.Minute); c.name == "its alerts failed" || c.name == "its list failed" {
					says("answered since", "fetched "+t0.Add(c.after+time.Minute).UTC().Format(time.DateTime))
				}
			}
		}
	}
}

// TestOverlaySaysOldAfterR: with the stop screen still up after r, a list
// read 10 s ago is old, and stays so where the clock is then set back.
func TestOverlaySaysOldAfterR(t *testing.T) {
	t.Parallel()
	h := startOver(t, 80, 24, own(2))
	h.press()
	h.fakes[0].Set("whoami", refusedKey)
	h.now = h.now.Add(10 * time.Second)
	h.loop(func() { h.u.boxes[0].S.Engine.Again(h.now, model.Job{Kind: model.KWhoAmI}) })
	h.press()
	h.tap("r", tcell.KeyHome, "y")
	if _, text := h.overlay(); !strings.Contains(text, "old: fetched 2026-11-15 14:12:40 UTC") {
		t.Errorf("y says\n%s\n%s", text, h.screen())
	}
	h.now = h.now.Add(-3 * time.Second)
	h.sync()
	if _, text := h.overlay(); !strings.Contains(text, "old: fetched 2026-11-15 14:12:37 UTC") {
		t.Errorf("the clock set back 3 s: y says\n%s", text)
	}
}

// noApp is grants' n for a box viewed that lists no app.
const noApp = -2

// grants is a box this person holds an app grant on for each of n apps,
// or, where n is under 0, one viewed.
func grants(now func() time.Time, host string, n int) demo.FakeBox {
	f := &demo.Fake{Now: now, Host: host}
	var roles, apps []string
	if n < 0 {
		roles = []string{`{"role":"viewer","scope":"box"}`}
		apps = []string{`{"name":"blog","summary":{"phase":"idle","running":true}}`}
	}
	if n == noApp {
		apps = nil
	}
	for i := range max(n, 0) {
		roles = append(roles, fmt.Sprintf(`{"role":"viewer","scope":"app:a%02d"}`, i))
		apps = append(apps, fmt.Sprintf(`{"name":"a%02d","summary":{"phase":"idle","running":true}}`, i))
	}
	f.Body("whoami.json", `{"name":"lee@example.net","key":"`+demo.Key.Fingerprint+`","roles":[`+strings.Join(roles, ",")+`],"box":"`+host+`","version":"v0.8.2","protocol":1,"token_expires_at":"@9m"}`)
	f.Body("apps.json", `{"apps":[`+strings.Join(apps, ",")+`]}`)
	f.Body("box-alerts.json", boxAlerts())
	return demo.FakeBox{Host: host, Fake: f}
}

// tally is how often each read was made of f from its nth call on, and
// the least time between two of one read, the apps' alerts and statuses
// left out: their own turn in the cycle can come soon after a ctrl-r.
func tally(f *demo.Fake, n int) (map[model.Job]int, time.Duration) {
	by, last, least := map[model.Job]int{}, map[model.Job]time.Time{}, time.Hour
	for _, c := range f.Calls[n:] {
		if at, ok := last[c.Job]; ok && c.Job.App == "" {
			least = min(least, c.At.Sub(at))
		}
		by[c.Job]++
		last[c.Job] = c.At
	}
	return by, least
}

// TestAskEveryBox (phase 2's test 17, ctrl-r): on seven boxes, for a
// viewer, for app grants on 1, 20 and 40 apps, for no grant, for a viewer
// of a box that lists no app and for one of a box that is stopped. Pressed once, each box is asked for whoami, its
// list and its watch's alerts, all within half a minute, and for nothing
// else; with 1 app or none, at once and once each; and the stopped box for
// nothing. Held for a minute, no box is asked for more than 30 reads and
// 1.5 a second, nor for whoami, its list or its box's alerts twice in 5 s,
// nor for more than its own apps tab asks with ctrl-r held there. That tab
// asks a box with no grant, or no app, for its list and little else: such
// a box's list, whoami and alerts are each asked for no more than on the
// tab that shows them, and with no grant whoami is the one read the list's
// ctrl-r adds. A box then selected is asked for no app's alerts its watch
// does not hold, nor the box's.
func TestAskEveryBox(t *testing.T) {
	t.Parallel()
	boxes := []struct {
		name string
		apps int // as grants takes it
	}{{"a viewer", -1}, {"1 app", 1}, {"20 apps", 20}, {"40 apps", 40}, {"no grant", 0}, {"a viewer, no app listed", noApp}, {"stopped", -1}}
	h := startOver(t, 80, 24, func(now func() time.Time) (out []demo.FakeBox) {
		for i, b := range boxes {
			out = append(out, grants(now, fmt.Sprintf("b%02d.example.com", i+1), b.apps))
		}
		return out
	})
	h.stops(6, refusedKey)
	seconds := func(n int, key any) {
		for range 2 * n {
			if key != nil {
				h.loop(func() { h.u.key(event(key)) })
			}
			h.pumpUnseen()
			h.now = h.now.Add(500 * time.Millisecond)
		}
	}
	marks := func() (out []int) {
		for _, f := range h.fakes {
			out = append(out, len(f.Calls))
		}
		return out
	}
	row := func(apps int) []model.Job {
		w := []model.Job{{Kind: model.KWhoAmI}, {Kind: model.KApps}}
		if apps < 0 {
			w = append(w, model.Job{Kind: model.KBoxAlerts})
		}
		for i := range max(apps, 0) {
			w = append(w, model.Job{Kind: model.KAlerts, App: fmt.Sprintf("a%02d", i)})
		}
		return w
	}
	// Between the reads of a cycle: none made in the last 5 s.
	seconds(115, nil)
	from := marks()
	h.loop(func() { h.u.key(event(tcell.KeyCtrlR)) })
	h.pumpUnseen()
	for i, b := range boxes[:6] {
		if got := readsOf(h.fakes[i], from[i]); b.apps < 2 && !sameJobs(got, row(b.apps)) {
			t.Errorf("ctrl-r, %s: asked at once for %+v, want %+v", b.name, got, row(b.apps))
		}
	}
	seconds(30, nil)
	for i, b := range boxes[:6] {
		got, _ := tally(h.fakes[i], from[i])
		if len(got) != len(row(b.apps)) || slices.ContainsFunc(row(b.apps), func(j model.Job) bool { return got[j] == 0 }) {
			t.Errorf("30 s after ctrl-r, %s: asked for %v, want each of %+v and no other", b.name, got, row(b.apps))
		}
	}
	seconds(120, nil)
	held := marks()
	seconds(60, tcell.KeyCtrlR)
	var most [6]int
	var onList [6]map[model.Job]int
	for i, b := range boxes[:6] {
		got, least := tally(h.fakes[i], held[i])
		most[i], onList[i] = len(h.fakes[i].Calls)-held[i], got
		if len(got) != len(row(b.apps)) || slices.ContainsFunc(row(b.apps), func(j model.Job) bool { return got[j] == 0 }) || least != 5*time.Second || most[i] > 30+90 {
			t.Errorf("ctrl-r held for a minute, %s: %d reads, one twice within %v: %v", b.name, most[i], least, got)
		}
	}
	// Three reads every 5 s, and two.
	if most[0] != 36 || most[4] != 24 || most[5] != 36 {
		t.Errorf("ctrl-r held for a minute asked a viewer's box for %d reads, one with no grant for %d and one with no app for %d, want 36, 24 and 36", most[0], most[4], most[5])
	}
	if got := readsOf(h.fakes[6], from[6]); len(got) != 0 {
		t.Errorf("ctrl-r asked the stopped box for %+v", got)
	}
	for i, b := range boxes[:4] {
		mark := len(h.fakes[i].Calls)
		h.on(func() { h.u.toBox(i); h.u.toTab(model.ScreenApps) })
		seconds(120, nil)
		for _, j := range readsOf(h.fakes[i], mark) {
			if (j.Kind == model.KAlerts || j.Kind == model.KBoxAlerts) && !slices.Contains(row(b.apps), j) {
				t.Errorf("%s, selected after ctrl-r: asked for %+v", b.name, j)
			}
		}
		mark = len(h.fakes[i].Calls)
		seconds(60, tcell.KeyCtrlR)
		if n := len(h.fakes[i].Calls) - mark; most[i] > n {
			t.Errorf("ctrl-r held for a minute, %s: %d reads on the list, %d on the box's own apps tab", b.name, most[i], n)
		}
		h.on(func() { h.u.toBox(onAll) })
	}
	for i, b := range boxes[4:6] {
		i += 4
		for screen, j := range map[model.Screen]model.Job{model.ScreenApps: {Kind: model.KApps}, model.ScreenMe: {Kind: model.KWhoAmI}, model.ScreenAlerts: {Kind: model.KBoxAlerts}} {
			if b.apps == 0 && screen == model.ScreenAlerts {
				continue
			}
			h.on(func() { h.u.toBox(i); h.u.toTab(screen) })
			seconds(20, nil)
			mark := len(h.fakes[i].Calls)
			seconds(60, tcell.KeyCtrlR)
			own, _ := tally(h.fakes[i], mark)
			if own[j] < onList[i][j] {
				t.Errorf("ctrl-r held for a minute, %s: %+v asked for %d times on the list, %d on the tab that shows it", b.name, j, onList[i][j], own[j])
			}
			if b.apps == 0 && screen == model.ScreenApps {
				own[model.Job{Kind: model.KWhoAmI}] = onList[i][model.Job{Kind: model.KWhoAmI}]
				if !maps.Equal(own, onList[i]) {
					t.Errorf("ctrl-r held for a minute, %s: %v on the list, but for whoami %v on its own apps tab", b.name, onList[i], own)
				}
			}
			h.on(func() { h.u.toBox(onAll) })
		}
	}
	t.Logf("held for a minute: %v reads", most)
}

// TestAskLeavesNoRead: ctrl-r on the list makes no read beside its row's,
// then or later: with its box and app screens seen before, each box once
// selected is asked for what it is asked with no ctrl-r, but for the reads
// ctrl-r has just made; and a stopped box, asked again by r, for exactly
// what it is asked with none.
func TestAskLeavesNoRead(t *testing.T) {
	t.Parallel()
	boxes := []int{-1, 1, 2, 0, -1}
	const stopped = 4
	reads := func(ctrlR bool) (selected [stopped][]model.Job, again []model.Job) {
		h := startOver(t, 80, 24, func(now func() time.Time) (out []demo.FakeBox) {
			for i, n := range boxes {
				out = append(out, grants(now, fmt.Sprintf("b%02d.example.com", i+1), n))
			}
			return out
		})
		h.press()
		visit := func(i int) {
			h.on(func() { h.u.toBox(i); h.u.toTab(model.ScreenApps) })
			h.press()
			if len(h.box(i).S.Names()) > 0 {
				h.press("j", tcell.KeyEnter)
				h.press(tcell.KeyEscape)
			}
			h.press("1")
			h.press("2")
		}
		h.stops(stopped, refusedKey)
		h.fakes[stopped].Set("whoami", nil)
		for i := range stopped {
			visit(i)
		}
		h.on(func() { h.u.toBox(onAll) })
		h.press("1")
		h.now = h.now.Add(6 * time.Second)
		if ctrlR {
			h.tap(tcell.KeyCtrlR)
		}
		h.pump()
		from := len(h.fakes[stopped].Calls)
		h.press("r")
		again = readsOf(h.fakes[stopped], from)
		for i := range stopped {
			from := len(h.fakes[i].Calls)
			visit(i)
			selected[i] = readsOf(h.fakes[i], from)
		}
		return selected, again
	}
	without, againW := reads(false)
	with, again := reads(true)
	for i := range stopped {
		row := []model.Job{{Kind: model.KWhoAmI}, {Kind: model.KApps}, {Kind: model.KBoxAlerts}, {Kind: model.KAlerts, App: "a00"}, {Kind: model.KAlerts, App: "a01"}}
		if boxes[i] < 0 {
			row = row[:3]
		}
		for _, j := range with[i] {
			if !slices.Contains(without[i], j) {
				t.Errorf("box %d, selected after ctrl-r, is asked for %+v; with none, for %+v", i, j, without[i])
			}
		}
		for _, j := range without[i] {
			if !slices.Contains(row, j) && !slices.Contains(with[i], j) {
				t.Errorf("box %d, selected after ctrl-r, is not asked for %+v", i, j)
			}
		}
	}
	if !sameJobs(again, againW) || len(again) == 0 {
		t.Errorf("after r, a stopped box that ctrl-r passed over is asked for %+v; with no ctrl-r, for %+v", again, againW)
	}
	t.Logf("selected: %+v; after r: %+v", without, againW)
}

// TestAskWaits: ctrl-r asks nothing of a box inside a 429's wait until it
// ends, then each of its row's reads once; and of a box that answers
// nothing, one read at its next retry and no sooner, however long the key
// is held.
func TestAskWaits(t *testing.T) {
	t.Parallel()
	h := startOver(t, 80, 24, own(3))
	h.press()
	h.fakes[0].Set("box-alerts", &model.Failure{Kind: model.FailSlowed, RetryAfter: 20 * time.Second, Message: "slow down"})
	down := &model.Failure{Kind: model.FailNoAnswer, Message: "b02.example.com did not answer"}
	for _, k := range []string{"whoami", "apps", "box-alerts"} {
		h.fakes[1].Set(k, down)
	}
	for n := 0; h.box(0).S.Engine.SlowUntil(h.now).IsZero() || h.box(1).S.Engine.Misses(model.Job{Kind: model.KBoxAlerts}) == 0; n++ {
		if n == 60 {
			t.Fatal("no 429, or the box down answered")
		}
		h.now = h.now.Add(time.Second)
		h.pumpUnseen()
	}
	h.fakes[0].Set("box-alerts", nil)
	ends := h.box(0).S.Engine.SlowUntil(h.now)
	from, down1 := len(h.fakes[0].Calls), len(h.fakes[1].Calls)
	for h.now.Before(ends) {
		h.loop(func() { h.u.key(event(tcell.KeyCtrlR)) })
		h.pumpUnseen()
		if got := readsOf(h.fakes[0], from); len(got) > 0 {
			t.Fatalf("%v before the 429's wait ends, ctrl-r asked for %+v", ends.Sub(h.now), got)
		}
		h.now = h.now.Add(500 * time.Millisecond)
	}
	for range 10 {
		h.pumpUnseen()
		h.now = h.now.Add(time.Second)
	}
	if got := readsOf(h.fakes[0], from); !sameJobs(got, rowReads[0]) {
		t.Errorf("after the 429's wait: asked for %+v, want each of the row's reads once", got)
	}
	// The run of no answer backs off 4, 8, 16, 32 s.
	if n := len(h.fakes[1].Calls) - down1; n > 5 {
		t.Errorf("the box that answers nothing was asked %d times in 30 s of ctrl-r: %v", n, h.fakes[1].Calls[down1:])
	}
}

// TestRetryEveryStoppedBox (phase 2's test 17, r): one r on the list drops
// the token of each stopped box, then asks it for whoami alone, whatever
// stopped it, and touches no other box; pressed again before whoami
// answers it does nothing, and held it asks each once in 5 s. A box that
// stops 2 s after an r is asked by the next one, those before it waiting
// out their 5 s. With a stopped box selected, r asks that box alone.
func TestRetryEveryStoppedBox(t *testing.T) {
	t.Parallel()
	h := startOver(t, 80, 24, own(7))
	var did []string
	h.loop(func() {
		for i, b := range h.u.boxes {
			b.Resign = func() { did = append(did, fmt.Sprintf("b%d drops its token after %d reads", i, len(h.fakes[i].Calls))) }
		}
	})
	h.press()
	stopped := []int{1, 2, 4, 5}
	for i, err := range []error{refusedKey, &model.Failure{Kind: model.FailNotSigned, Message: "did not sign"}, &model.Failure{Kind: model.FailCertificate, Message: "did not verify"}, nil} {
		h.stops(stopped[i], err)
	}
	var from []int
	for _, f := range h.fakes {
		from = append(from, len(f.Calls))
	}
	h.loop(func() { h.u.key(event("r")); h.u.key(event("r")) })
	var want []string
	for _, i := range stopped {
		want = append(want, fmt.Sprintf("b%d drops its token after %d reads", i, from[i]))
	}
	if !slices.Equal(did, want) {
		t.Errorf("r, twice before any answer: %q, want %q", did, want)
	}
	h.pumpUnseen()
	for i, f := range h.fakes {
		var asked []model.Job
		if slices.Contains(stopped, i) {
			asked = []model.Job{{Kind: model.KWhoAmI}}
		}
		if got := readsOf(f, from[i]); !slices.Equal(got, asked) {
			t.Errorf("r asked box %d for %+v, want %+v", i, got, asked)
		}
	}
	for range 40 {
		h.loop(func() { h.u.key(event("r")) })
		h.pumpUnseen()
		h.now = h.now.Add(500 * time.Millisecond)
	}
	for _, i := range stopped {
		// At 0, 5, 10 and 15 s.
		if by, least := tally(h.fakes[i], from[i]); by[model.Job{Kind: model.KWhoAmI}] != 4 || len(by) != 1 || least != 5*time.Second {
			t.Errorf("r held for 20 s asked box %d for %v, %v apart at the least; want whoami 4 times, 5 s apart", i, by, least)
		}
	}
	if n := len(did); n != 16 {
		t.Errorf("r held for 20 s dropped %d tokens, want one before each of the 16 reads", n)
	}
	marks := func() {
		for i, f := range h.fakes {
			from[i] = len(f.Calls)
		}
	}
	only := func(what string, box int) {
		t.Helper()
		for i, f := range h.fakes {
			if got := readsOf(f, from[i]); i == box && !slices.Equal(got, []model.Job{{Kind: model.KWhoAmI}}) || i != box && len(got) > 0 {
				t.Errorf("%s: box %d is asked for %+v", what, i, got)
			}
		}
	}
	h.now = h.now.Add(10 * time.Second)
	h.press()
	h.press("r")
	h.fakes[6].Set("whoami", refusedKey)
	h.now = h.now.Add(2 * time.Second)
	h.loop(func() { h.box(6).S.Engine.Again(h.now, model.Job{Kind: model.KWhoAmI}) })
	h.press()
	marks()
	h.press("r")
	only("r 2 s after r, box 6 stopped since", 6)
	h.now = h.now.Add(10 * time.Second)
	h.press()
	h.on(func() { h.u.toBox(4) })
	marks()
	h.press("r")
	only("r on box 4's stop screen", 4)
	h.on(func() { h.u.toBox(5) })
	h.press("?")
	marks()
	h.press("r")
	only("r on the help of box 5's stop screen", 5)
	if h.top().Screen != model.ScreenStopHelp {
		t.Errorf("r on the help of a stop screen left %v in front", h.top())
	}
}

// TestRetryFromTheListForgets: a box left on an app's screen, its apps
// filtered, that then answers about another key while the list is in
// front, asked again there by r: gone to, it shows its apps list with no
// filter, and nothing of what it kept; its neighbour, stopped by a refused
// key, shows the app it was left on.
func TestRetryFromTheListForgets(t *testing.T) {
	t.Parallel()
	h := startBoxes(t, 80, 24, 2, twins)
	h.press()
	for range 2 {
		h.press("2", "/", "l", tcell.KeyEnter, "j")
		h.open(app("blog"))
		h.press("4", tcell.KeyRight)
	}
	good := h.fakes[0].Bodies["whoami.json"]
	h.stops(0, nil)
	h.stops(1, refusedKey)
	h.fakes[0].Body("whoami.json", good)
	h.fakes[1].Set("whoami", nil)
	h.press("1", "r")
	h.now = h.now.Add(time.Second)
	h.press()
	h.typeIn(":box " + h.box(0).S.Host)
	h.press("2")
	h.loop(func() {
		b := h.box(0)
		if !slices.Equal(appsStack(b), []model.View{{Screen: model.ScreenApps}}) || b.filter != "" || len(b.places[model.ScreenBackups].stack) != 1 || h.u.at != 0 {
			t.Errorf("the box that answered about another key: stop %d, %v, filter %q", h.u.at, appsStack(b), b.filter)
		}
	})
	if len(h.box(0).appRows) != 12 {
		t.Errorf("its apps draw %d rows, want all 12", len(h.box(0).appRows))
	}
	h.typeIn(":box " + h.box(1).S.Host)
	h.press("2")
	if h.top() != app("blog") || h.box(1).filter != "l" {
		t.Errorf("the box whose key was refused: %v, filter %q, want blog's screen and the filter l", h.top(), h.box(1).filter)
	}
}

func appsStack(b *box) []model.View { return b.places[model.ScreenApps].stack }
