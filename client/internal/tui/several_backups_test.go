package tui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// backupRows is the list of every box's backups as appRows gives the list of
// their apps, app the first word under BACKUPS.
func (h *several) backupRows() (rows []appRow, on int) {
	return h.rowsBy(model.ScreenAllBackups, "BACKUPS")
}

func (h *several) pickedBackup() appRow { return pickedOf(h.backupRows()) }

// viewer says whether box i's whoami, as held, lists a role on the box.
func (h *several) viewer(i int) (is bool) {
	h.loop(func() { is = h.box(i).S.BoxViewer() })
	return is
}

// TestBackupsEnter: on the list of the six sample boxes' backups, y on each
// row gives that box's answer or says why there is none, and enter opens that
// box on its backups, its list of apps or its stop screen; esc goes back to
// the row, also after answers that change the order. c gives the command, and
// y says old of a row drawn old, as P does what is open. ctrl-r asks a box
// again that had said 404.
func TestBackupsEnter(t *testing.T) {
	t.Parallel()
	h := startAll(t, 80, 24, 6, nil)
	h.press("4")
	for range 4 {
		h.now = h.now.Add(10 * time.Second)
		h.press()
	}
	const (
		backupsFoot = "↑↓ scroll  y json  c command  esc to all  ? more"
		appsFoot    = "enter open  / filter  y json  c cmd  esc to all  ? more"
		stopFoot    = "r ask again  P print person line  esc to all  ? keys  q quit"
	)
	backups, apps, refused := model.View{Screen: model.ScreenBackups}, model.View{Screen: model.ScreenApps}, model.View{Screen: model.ScreenRefused}
	for _, c := range []struct {
		box, word, y string
		stack        []model.View
		foot         string
	}{
		{"prod", "not", `"healthy": false,`, []model.View{backups}, backupsFoot},
		{"staging", "signed", "no answer to show: this box is asked nothing until r", []model.View{apps, refused}, stopFoot},
		{"old", "no", "no answer yet to show", []model.View{apps}, appsFoot},
		{"legacy", "not", "no answer to show: the box answered this read 404", []model.View{backups}, backupsFoot},
		{"dev", "healthy", `"healthy": true,`, []model.View{backups}, backupsFoot},
		{"shop", "not", "no answer to show: nothing is asked without the viewer role on the box", []model.View{apps}, appsFoot},
	} {
		h.press(tcell.KeyDown)
		if got := h.pickedBackup(); got.box != c.box || got.app != c.word {
			t.Fatalf("the cursor is on %+v, want %s's row, %s:\n%s", got, c.box, c.word, h.screen())
		}
		h.press("y")
		if title, text := h.overlay(); title != "the box's answer · "+c.box+".example.com" || !strings.Contains(text, c.y) {
			t.Errorf("y on %s is titled %q and says\n%s\nwant %q", c.box, title, text, c.y)
		}
		h.press(tcell.KeyEscape)
		w := h.entering()
		h.press(tcell.KeyEnter)
		if at := h.box(max(h.at(), 0)); h.at() < 0 || shortName(at) != c.box || !slices.Equal(h.stack(), c.stack) || h.foot() != c.foot {
			t.Errorf("enter on %s opened %v on stop %d with the footer %q, want %v and %q", c.box, h.stack(), h.at(), h.foot(), c.stack, c.foot)
		}
		h.press(tcell.KeyEscape)
		h.isBack(c.box, w)
	}

	order := func(what string, want ...string) {
		t.Helper()
		rows, _ := h.backupRows()
		var got []string
		for _, r := range rows {
			got = append(got, r.box)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: the rows are %q, want %q", what, got, want)
		}
	}
	one := func(healthy bool) string {
		return fmt.Sprintf(`{"at":"@-5s","healthy":%v,"apps":[{"name":"ledger","healthy":%v,"result":"ok","last_complete_backup":"@-20m","fresh":true,"restore_proven":null,"restore_proven_lately":false}],"running":[],"unrecognised_units":[],"lines":[]}`, healthy, healthy)
	}
	order("before", "prod", "staging", "old", "legacy", "dev", "shop")
	h.press(tcell.KeyHome)
	w := h.entering()
	h.press(tcell.KeyEnter)
	h.fakes[0].Body("backups.json", one(false))
	h.fakes[1].Body("backups.json", one(true))
	h.now = h.now.Add(model.AllBackupsEvery)
	h.press()
	h.press(tcell.KeyEscape)
	h.isBack("prod, the order changed", w)
	order("after", "dev", "staging", "old", "legacy", "prod", "shop")

	// The answer held is of the read before.
	h.fakes[1].Set("backups", &model.Failure{Kind: model.FailNoAnswer, Message: "no answer"})
	h.fakes[5].Set("backups", nil)
	h.fakes[5].Body("backups.json", one(true))
	h.now = h.now.Add(model.AgainAfter)
	h.press(tcell.KeyCtrlR)
	if got := h.pickedBackup(); got.box != "prod" || got.app != "healthy?" {
		t.Errorf("a read with no answer: the cursor is on %+v, want prod, healthy?", got)
	}
	order("ctrl-r, legacy answering", "dev", "staging", "old", "prod", "legacy", "shop")
	for _, c := range []struct{ box, old string }{{"prod", "old: "}, {"legacy", ""}} {
		if c.box != "prod" {
			h.press(tcell.KeyDown)
		}
		for _, key := range []string{"c", "y"} {
			h.press(key)
			at := t0.Add(40*time.Second + model.AllBackupsEvery)
			if c.old == "" {
				at = h.now
			}
			title, text := h.overlay()
			if !strings.HasSuffix(title, " · "+c.box+".example.com") || !strings.Contains(text, "\n  motel backup status --box "+c.box+".example.com\n") ||
				!strings.Contains(strings.Join(strings.Fields(text), " "), "B, "+c.old+"fetched "+at.UTC().Format(time.DateTime)+" UTC") || key == "c" != strings.HasPrefix(text, "the same read from a shell:\n") {
				t.Errorf("%s on %s's row is titled %q and says\n%s", key, c.box, title, text)
			}
			h.press(tcell.KeyEscape)
		}
	}
	h.press("c")
	if h.quit('P'); h.u.Print != "motel backup status --box legacy.example.com\n" {
		t.Errorf("P prints %q", h.u.Print)
	}
}
