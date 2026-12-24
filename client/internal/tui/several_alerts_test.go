package tui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/smallhoursorg/motel/client/internal/tui/demo"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// alertRows is the list of every box's alerts as appRows gives the list of
// their apps.
func (h *several) alertRows() (rows []appRow, on int) {
	return h.rowsBy(model.ScreenAllAlerts, "ALERT")
}

func (h *several) pickedAlert() appRow { return pickedOf(h.alertRows()) }

// toAlert puts the cursor of the list of every box's alerts, brought to the
// front afresh, on box's alert name.
func (h *several) toAlert(box, name string) {
	h.t.Helper()
	h.typeIn(":all")
	h.press("3")
	for range 40 {
		h.tap(tcell.KeyDown)
		if r := h.pickedAlert(); r.box == box && r.app == name {
			return
		}
	}
	h.t.Fatalf("no row for %s on %s:\n%s", name, box, h.screen())
}

// but is what h keeps of b, but for tab's stack and scrolls.
func (h *several) but(b *box, tab model.Screen) (s string) {
	h.loop(func() {
		for _, t := range tabs {
			if t.screen != tab {
				s += fmt.Sprint(b.places[t.screen].stack, b.places[t.screen].scrolls)
			}
		}
		s += fmt.Sprintf(" %q %d %d", b.filter, b.appAt, b.deployAt)
	})
	return s
}

// monitored is an answer of an app's alerts.
func monitored(rows ...string) string {
	return `{"monitor":"on","alerts":[` + strings.Join(rows, ",") + `]}`
}

// TestAlertsEnter: enter on each of the sample's alerts and one of an app
// the person has a grant on alone, on boxes not gone to and on boxes left
// with their alerts scrolled down, a filter on their apps and, for a viewer,
// an app open there. For a viewer the box is selected on its alerts, from
// the top, and its other tabs are as they were; with an app grant the app is
// open on the apps tab. esc goes back to the row, with the box as it was
// left. Enter again, and the way back forgotten by another tab: esc on the
// alerts does nothing, and on the app goes to that box's list with the cursor
// on it. A stopped box that answers has its alerts from the top too, and
// scrolled down again after esc.
func TestAlertsEnter(t *testing.T) {
	t.Parallel()
	h := startAll(t, 60, 16, 6, func(fbs []demo.FakeBox) {
		fbs[2].Fake.Body("alerts/shop.json", monitored(alertRow("deploy_failed", "critical", t0)))
	})
	h.press()
	names := map[string][]string{"dev": {"queue_dep…high"}, "prod": {"cert_failed", "deploy_refused", "watchdog_…tled", "disk_low"}, "shop": {"deploy_failed"}}
	h.press("3")
	rows, on := h.alertRows()
	if on != -1 || len(rows) != 6 {
		t.Fatalf("the list is %v with the cursor on %d, want six alerts and none", rows, on)
	}
	for _, left := range []bool{false, true} {
		for i, box := range []string{"dev", "prod", "shop"} {
			for _, name := range names[box] {
				what := fmt.Sprintf("%s on %s, left %v", name, box, left)
				if left {
					h.typeIn(":box " + box)
					h.press("2", tcell.KeyEscape, tcell.KeyEscape)
					h.loop(func() { h.box(i).filter = "o" })
					h.press(tcell.KeyEnd)
					if box != "shop" {
						if h.press(tcell.KeyEnter); h.top().Screen != model.ScreenApp {
							t.Fatalf("%s: no app is open on the box: %v", what, h.top())
						}
						if h.press("3", tcell.KeyEnd); box == "prod" && h.scrolledTo() == 0 {
							t.Fatalf("%s: the box's alerts do not scroll", what)
						}
						h.press("?")
					}
				}
				h.toAlert(box, name)
				was, own := h.but(h.box(i), model.ScreenAlerts), h.ownPlaces(i)
				h.press(tcell.KeyEnter)
				h.press(tcell.KeyEscape)
				if p := h.pickedAlert(); h.at() != onAll || p.box != box || p.app != name || h.ownPlaces(i) != own {
					t.Fatalf("%s: esc to stop %d with the cursor on %+v, the box\n%s\nwas\n%s", what, h.at(), p, h.ownPlaces(i), own)
				}
				h.press(tcell.KeyEnter)
				var says string
				h.loop(func() { says = h.u.notice.Text() })
				wantTab, wantStack, foot := model.ScreenAlerts, []model.View{{Screen: model.ScreenAlerts}}, "↑↓ scroll  y json  c command  esc to all  ? more"
				if box == "shop" {
					wantTab, wantStack, foot = model.ScreenApps, []model.View{{Screen: model.ScreenApps}, app("shop")}, "enter record  g metrics  y json  c cmd  esc to all  ? more"
				}
				if h.at() != i || h.tab() != wantTab || !slices.Equal(h.stack(), wantStack) || says != "" {
					t.Fatalf("%s: enter to stop %d, tab %v, %v, saying %q", what, h.at(), h.tab(), h.stack(), says)
				}
				if l := strings.Split(h.screen(), "\n")[15]; l != foot {
					t.Errorf("%s: the footer is %q, want %q", what, l, foot)
				}
				if box == "shop" {
					h.press("6", "2", tcell.KeyEscape)
					if l := strings.Fields(strings.Trim(h.reversed(), " ✖▲⟳?·")); h.top().Screen != model.ScreenApps || len(l) == 0 || l[0] != "shop" {
						t.Errorf("%s: esc to %v with the cursor on %q", what, h.top(), l)
					}
					continue
				}
				if h.scrolledTo() != 0 {
					t.Errorf("%s: the box's alerts are scrolled to %d", what, h.scrolledTo())
				}
				if got := h.but(h.box(i), model.ScreenAlerts); got != was {
					t.Errorf("%s: enter changed the box's other tabs:\n%s\n%s", what, was, got)
				}
				h.press("6", "3")
				run := h.runState()
				if h.press(tcell.KeyEscape); h.at() != i || h.runState() != run {
					t.Errorf("%s: esc changed the run", what)
				}
			}
		}
	}

	h.typeIn(":box prod")
	h.press("3", tcell.KeyEnd)
	was := h.scrolledTo()
	h.toAlert("prod", "disk_low")
	h.stopsUnseen(1, refusedKey)
	if h.press(tcell.KeyEnter); was == 0 || h.at() != 1 || h.top().Screen != model.ScreenRefused {
		t.Fatalf("enter on prod stopped: %v on stop %d, its alerts left scrolled to %d", h.top(), h.at(), was)
	}
	h.fakes[1].Set("whoami", nil)
	h.now = h.now.Add(10 * time.Second)
	if h.press("r"); h.top().Screen != model.ScreenAlerts || h.scrolledTo() != 0 {
		t.Errorf("prod answers again: %v scrolled to %d, want its alerts from the top", h.top(), h.scrolledTo())
	}
	h.press(tcell.KeyEscape)
	if h.typeIn(":box prod"); h.top().Screen != model.ScreenAlerts || h.scrolledTo() != was {
		t.Errorf("after esc prod is on %v scrolled to %d, want its alerts at %d", h.top(), h.scrolledTo(), was)
	}
}

// TestAlertsEnterAsKnown: enter goes to the box of the row last drawn by
// what is known of the box then: an app that its list no longer has opens
// that list, with the filter and cursor it was left with; a person whose
// role on the box went, or came, gets the app, or the box's alerts; a
// stopped box shows its stop screen and, once it answers, the app.
// In a window too small nothing moves.
func TestAlertsEnterAsKnown(t *testing.T) {
	t.Parallel()
	const a02 = "a02"
	begin := func(n int) *several {
		h := startOver(t, 60, 16, func(now func() time.Time) []demo.FakeBox {
			fbs := []demo.FakeBox{grants(now, "dev.example.com", -1), grants(now, "www.example.com", n)}
			fbs[1].Fake.Body("alerts/a01.json", monitored(alertRow("disk", "critical", t0)))
			fbs[1].Fake.Body("box-alerts.json", boxAlerts(strings.Replace(alertRow("disk", "critical", t0), "{", `{"app":"a01",`, 1)))
			for _, a := range []string{"a00", "a01", a02} {
				fbs[1].Fake.Body("status/"+a+".json", `{"app":"`+a+`","phase":"idle","running":true}`)
			}
			if n < 0 {
				fbs[1].Fake.Body("apps.json", `{"apps":[{"name":"a01"},{"name":"a02"}]}`)
			}
			return fbs
		})
		h.press()
		h.typeIn(":box www")
		h.press("2", "/", "a", tcell.KeyEnter, tcell.KeyEnd)
		h.open(app(a02))
		h.toAlert("www", "disk")
		return h
	}
	// unseen has the answers of the next two minutes come with no frame drawn.
	unseen := func(h *several) {
		for range 4 {
			h.now = h.now.Add(30 * time.Second)
			h.pumpUnseen()
		}
	}
	cursor := func(h *several) string { return strings.TrimSpace(strings.Trim(h.reversed(), " ✖▲⟳?·")) }
	roles := func(h *several, of string) {
		h.fakes[1].Body("whoami.json", `{"name":"lee@example.net","key":"`+demo.Key.Fingerprint+`","roles":[`+of+`],"box":"www.example.com","version":"v0.8.2","protocol":1,"token_expires_at":"@9m"}`)
		h.now = h.now.Add(10 * time.Second)
		h.loop(func() { h.box(1).S.Engine.Again(h.now, model.Job{Kind: model.KWhoAmI}) })
		h.pumpUnseen()
	}
	at := func(h *several, what string, tab model.Screen, stack ...model.View) {
		t.Helper()
		if h.at() != 1 || h.tab() != tab || !slices.Equal(h.stack(), stack) {
			t.Errorf("%s: stop %d, tab %v, %v; want tab %v, %v", what, h.at(), h.tab(), h.stack(), tab, stack)
		}
	}

	h := begin(3)
	h.fakes[1].Body("apps.json", `{"apps":[{"name":"a00"},{"name":"a02"}]}`)
	unseen(h)
	h.press(tcell.KeyEnter)
	at(h, "the app not listed", model.ScreenApps, model.View{Screen: model.ScreenApps})
	if k := h.kept(); k.filter != "a" || !strings.HasPrefix(cursor(h), a02) {
		t.Errorf("the app not listed: the filter %q, the cursor on %q", k.filter, cursor(h))
	}

	h = begin(-1)
	h.scr.(*beeps).SetSize(59, 16)
	h.sync()
	was := h.boxesState()
	if h.tap(tcell.KeyEnter); h.at() != onAll || h.boxesState() != was {
		t.Errorf("enter in a window too small moved to stop %d, or changed a box", h.at())
	}
	h.scr.(*beeps).SetSize(60, 16)
	h.sync()
	if r := h.pickedAlert(); r.box != "www" {
		t.Errorf("the window as it was, the cursor is on %+v", r)
	}
	roles(h, `{"role":"viewer","scope":"app:a01"}`)
	h.press(tcell.KeyEnter)
	at(h, "the role on the box gone", model.ScreenApps, model.View{Screen: model.ScreenApps}, app("a01"))

	h = begin(3)
	roles(h, `{"role":"viewer","scope":"box"}`)
	h.press(tcell.KeyEnter)
	at(h, "a role on the box", model.ScreenAlerts, model.View{Screen: model.ScreenAlerts})

	h = begin(3)
	h.stopsUnseen(1, refusedKey)
	if h.press(tcell.KeyEnter); h.at() != 1 || h.top().Screen != model.ScreenRefused {
		t.Fatalf("enter on a stopped box shows %v on stop %d", h.top(), h.at())
	}
	h.fakes[1].Set("whoami", nil)
	h.now = h.now.Add(10 * time.Second)
	h.press("r")
	at(h, "the box answers again", model.ScreenApps, model.View{Screen: model.ScreenApps}, app("a01"))

	h = begin(3)
	h.loop(func() { h.box(1).filter = "02" })
	h.press(tcell.KeyEnter, "6", "2", tcell.KeyEscape)
	at(h, "a filter that hides the app", model.ScreenApps, model.View{Screen: model.ScreenApps})
	if k := h.kept(); k.filter != "" || !strings.HasPrefix(cursor(h), "a01") {
		t.Errorf("a filter that hides the app: the filter %q, the cursor on %q", k.filter, cursor(h))
	}
}

// TestAlertsSaid: what tab 3 says above its rows and in their place, on the
// page's first rows, its crumb and its footer, as each of three boxes, two
// viewed and one by app grants, becomes one that may have an alert not
// shown, or that does not answer, and is quiet again. That nothing is firing
// is said with every box answering and quiet by a fresh read, and no other
// time. With no row the keys of a list do nothing.
func TestAlertsSaid(t *testing.T) {
	t.Parallel()
	const (
		quiet  = "nothing is firing that you may see, on any of 3 boxes"
		none   = "no alert to show"
		goTo   = "←→ a box  1 boxes  : go to  ? more  q quit"
		rAgain = "r ask again  ←→ a box  1 boxes  ? more  q quit"
	)
	h := startOver(t, 60, 16, func(now func() time.Time) []demo.FakeBox {
		return []demo.FakeBox{grants(now, "dev.example.com", -1), grants(now, "prod.example.com", -1), grants(now, "www.example.com", 2)}
	})
	// all has every read made that ctrl-r on the list asks for.
	all := func() {
		h.now = h.now.Add(model.AgainAfter)
		h.press(tcell.KeyCtrlR)
		h.press()
	}
	keys := map[string]bool{}
	page := func(what, foot string, want ...string) {
		t.Helper()
		l := strings.Split(h.screen(), "\n")
		if l[3] != "" || !slices.Equal(l[4:4+len(want)], want) || strings.Join(l[4+len(want):15], "") != "" || l[15] != foot {
			t.Errorf("%s: want %q and the footer %q:\n%s", what, want, foot, h.screen())
		}
		if keys[foot+want[len(want)-1]] {
			return
		}
		keys[foot+want[len(want)-1]] = true
		was, scr := h.runState()+h.boxesState(), h.screen()
		for _, k := range []any{tcell.KeyDown, tcell.KeyUp, "j", "k", tcell.KeyEnd, tcell.KeyPgDn, tcell.KeyPgUp, tcell.KeyHome, tcell.KeyEnter} {
			if h.tap(k); h.runState()+h.boxesState() != was || h.screen() != scr {
				t.Errorf("%s: %v changed the run, a box or the screen:\n%s", what, k, h.screen())
			}
		}
	}
	h.tap("3")
	page("nothing read", goTo, "asking every box for its alerts…")
	h.press()
	page("every box quiet", goTo, quiet)

	noAnswer := &model.Failure{Kind: model.FailNoAnswer, Message: "no answer"}
	forbidden := &model.Failure{Kind: model.FailForbidden, Message: "no"}
	for i, name := range []string{"dev", "prod", "www"} {
		f := h.fakes[i]
		file, key := "box-alerts.json", "box-alerts"
		if name == "www" {
			file, key = "alerts/a01.json", "alerts:a01"
		}
		set := func(body string) func() { return func() { f.Body(file, body); all() } }
		fails := func(key string, err error) func() { return func() { f.Set(key, err); all() } }
		for _, c := range []struct {
			name string
			do   func()
			says string
		}{
			{"its last try failed", fails(key, noAnswer), "had no alert"},
			{"refused", fails(key, forbidden), "alerts not known"},
			{"no monitor", set(`{"monitor":"off","alerts":[]}`), "no monitor"},
			{"a monitor that does not answer", set(`{"monitor":"unanswered","alerts":[]}`), "alerts not known"},
			{"more than it sent", set(`{"monitor":"on","alerts":[],"more_alerts":true}`), "in part"},
			{"its key refused", fails("whoami", refusedKey), "signed out"},
		} {
			if name == "www" && (c.name == "more than it sent" || c.name == "no monitor") {
				continue // the box's answer alone says there is more, and one app's monitor off is not the box's
			}
			c.do()
			foot := goTo
			if c.name == "its key refused" {
				foot = rAgain
			}
			page(name+", "+c.name, foot, "not all shown: "+name+" "+c.says, none)
			f.Set(key, nil)
			f.Set("whoami", nil)
			f.Body(file, monitored())
			if foot == rAgain {
				h.now = h.now.Add(10 * time.Second)
				h.tap("r")
				page(name+", r pressed and not answered", goTo, none)
				h.press()
			}
			all()
			page(name+", quiet again", goTo, quiet)
		}
	}

	for i, name := range []string{"dev", "prod", "www"} {
		h.fakes[i].Set("whoami", noAnswer)
		h.fakes[i].Set("apps", noAnswer)
		h.now = h.now.Add(model.AgainAfter)
		h.loop(func() { h.box(i).S.Engine.Again(h.now, model.Job{Kind: model.KWhoAmI}, model.Job{Kind: model.KApps}) })
		h.press()
		page(name+" stops answering, its alerts just read", goTo, none)
		if l, _, _ := strings.Cut(h.screen(), "\n"); !strings.HasSuffix(l, "2 of 3 boxes answer") {
			t.Errorf("%s stops answering: the title is %q", name, l)
		}
		h.fakes[i].Set("whoami", nil)
		h.fakes[i].Set("apps", nil)
		h.now = h.now.Add(time.Minute)
		h.press()
		all()
		page(name+" answers again", goTo, quiet)
	}

	h.now = h.now.Add(20 * time.Minute)
	h.loop(func() { h.u.tick(h.now) })
	h.sync()
	page("a wake with nothing read", goTo, "not all shown: dev had no alert · prod had no alert · 1 more", none)
	all()
	page("read after the wake", goTo, quiet)
	h.fakes[1].Body("whoami.json", `{"name":"lee@example.net","key":"`+demo.Key.Fingerprint+`","roles":[],"box":"prod.example.com","version":"v0.8.2","protocol":1,"token_expires_at":"@9m"}`)
	all()
	page("no grant on prod", goTo, "not all shown: prod not watched", none)
}
