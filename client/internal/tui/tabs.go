package tui

import (
	"slices"
	"strconv"
	"time"

	"github.com/smallhoursorg/motel/client/internal/termtext"
	"github.com/smallhoursorg/motel/client/internal/tui/door"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// tabs are the tab row's tabs, in its order: each its first screen and
// its word. The box's metrics open over the box screen, in its tab; an
// app's screens open in the apps tab.
var tabs = []tabEntry{
	{model.ScreenBox, "box"},
	{model.ScreenApps, "apps"},
	{model.ScreenAlerts, "alerts"},
	{model.ScreenBackups, "backups"},
	{model.ScreenRules, "rules"},
	{model.ScreenMe, "me"},
}

type tabEntry struct {
	screen model.Screen
	word   string
}

// place is what a tab keeps while another is in front: its stack of
// views, the first its tab's own screen, and where each page view on it
// was left scrolled, by its place in the stack and its box. Under all, of is the
// box whose views are above the first (a : word with an app opens one
// box's), nil for none; sel, the box the list's cursor is on.
type place struct {
	stack   []model.View
	scrolls map[int]scrolled
	of, sel *box
}

type scrolled struct {
	v   model.View
	of  *box
	row int
}

// tabAt is the index in tabs of the tab whose first screen is s; -1 for
// none.
func tabAt(s model.Screen) int {
	return slices.IndexFunc(tabs, func(t tabEntry) bool { return t.screen == s })
}

// newPlaces is every tab on its first screen alone.
func newPlaces() map[model.Screen]*place {
	ps := map[model.Screen]*place{}
	for _, t := range tabs {
		ps[t.screen] = &place{stack: []model.View{{Screen: t.screen}}, scrolls: map[int]scrolled{}}
	}
	return ps
}

// here is the tab in front's place.
func (u *UI) here() *place { return u.place(u.tab) }

// place is tab's place in what the row of boxes has in front: all, or a
// box.
func (u *UI) place(tab model.Screen) *place {
	if u.all {
		return u.allPlaces[tab]
	}
	return u.boxes[u.at].places[tab]
}

// stack is the tab in front's stack.
func (u *UI) stack() []model.View { return u.here().stack }

// atFirst says the view in front is its tab's first screen, which the
// tab row already names.
func (u *UI) atFirst() bool {
	st := u.stack()
	return len(st) == 1 && st[0].Screen == u.tab
}

// mayView says the person may view tab: apps and me anyone, the rest a
// viewer of the box; under all, every tab, each box's row saying what it
// holds.
func (u *UI) mayView(tab model.Screen) bool {
	return u.all || tab == model.ScreenApps || tab == model.ScreenMe || u.front().S.BoxViewer()
}

// toTab is a digit, Tab or Shift-Tab: tab as it was left. One the
// person may not view opens nothing, and the : line's row says why.
func (u *UI) toTab(tab model.Screen) {
	if !u.mayView(tab) {
		u.notice = u.shutSays(tab)
		return
	}
	if tab == u.tab {
		return
	}
	u.tab = tab
	u.overlay = 0
	u.show()
}

// shutSays is why tab, one the person may not view, does not open.
func (u *UI) shutSays(tab model.Screen) model.Line {
	says := tabName(tab) + " is for a viewer of the box; " + tabName(model.ScreenMe) + " lists your roles"
	if !u.front().S.Trusted() {
		says = "not known yet whether you view the box: whoami has not said"
	}
	return model.Line{{T: termtext.From(says), C: model.Warn}}
}

// viewable is which tabs the person may view, by their place in tabs,
// and whether whoami has said: not known yet is a state of its own.
type viewable struct {
	known bool
	tabs  uint8
}

func (u *UI) viewable() viewable {
	v := viewable{known: u.front().S.Trusted()}
	for i, t := range tabs {
		if u.mayView(t.screen) {
			v.tabs |= 1 << i
		}
	}
	return v
}

// roles keeps the screen true to whoami's newest answer; it runs where
// stopped does. An answer that changes which tabs the person may view
// clears the notice, whatever it says: it may speak of a tab, or of
// what was typed, as things no longer stand. A tab the person may no
// longer view (a role on the box taken away) then leaves the front: the
// apps tab comes to it, a : line or an overlay open is closed as a stop
// closes them, and the : line's row says why; the tab's screens are
// kept, for a role that returns.
func (u *UI) roles() {
	u.allReads(u.now())
	if u.all {
		// Every tab of all may be viewed, each row saying what its box
		// lets the person see.
		return
	}
	if v := u.viewable(); v != u.front().viewed {
		u.front().viewed = v
		u.notice = nil
	}
	if u.mayView(u.tab) {
		return
	}
	u.closeLine()
	u.notice = u.shutSays(u.tab)
	u.tab = model.ScreenApps
	u.show()
}

// wordTab is a : word of the box's (me, box, backups, alerts, rules):
// its tab afresh, on its first screen. A tab the person may not view
// opens nothing, and the : line's row says what its digit says.
func (u *UI) wordTab(tab model.Screen) {
	if !u.mayView(tab) {
		u.notice = u.shutSays(tab)
		return
	}
	u.goTo(tab, model.View{Screen: tab})
}

// tabName is tab's digit and word, as the tab row has them.
func tabName(tab model.Screen) string {
	return strconv.Itoa(tabAt(tab)+1) + " " + tabs[tabAt(tab)].word
}

// stepTab is Tab (1) and Shift-Tab (-1): the next tab the person may view,
// round the row.
func (u *UI) stepTab(by int) {
	n := len(tabs)
	at := tabAt(u.tab)
	for k := 1; k < n; k++ {
		if t := tabs[((at+by*k)%n+n)%n].screen; u.mayView(t) {
			u.toTab(t)
			return
		}
	}
}

// goTo is a : word: tab afresh, on vs, its views left as esc leaves
// them; typed where it would change nothing, the tab in front on vs as
// it stands, it changes nothing.
func (u *UI) goTo(tab model.Screen, vs ...model.View) { u.goToOf(tab, nil, vs...) }

// goToOf is goTo with the views after the first of's, under all.
func (u *UI) goToOf(tab model.Screen, of *box, vs ...model.View) {
	p := u.place(tab)
	if tab == u.tab && slices.Equal(p.stack, vs) && p.of == of {
		return
	}
	u.cut(p, 0)
	p.stack, p.of = vs, of
	u.tab = tab
	u.overlay = 0
	u.show()
}

// tabLine is the tab row at w cells: each tab's digit and word, the one
// in front (front, an index in tabs) in [ ] and reversed, so it reads
// without colour or reverse video, one the person may not view (shut)
// dim, and the alerts tab's count after its word (mark, nil for none)
// unless that tab is dim. On a stop screen (inert) every tab is dim.
// Under 80 columns the tabs are one space apart, two from 80; with the
// widest mark the row is whole at 60 columns, the smallest window
// (TestTabRowWholeAt60). Under all the box tab is the boxes list's, and
// says boxes.
func tabLine(front int, shut func(int) bool, inert, all bool, mark model.Line, w int) model.Line {
	sep := " "
	if w >= 80 {
		sep = "  "
	}
	var out model.Line
	for i, t := range tabs {
		c := model.Plain
		switch {
		case inert || shut(i):
			c = model.Dim
		case i == front:
			c = model.Chosen
		}
		word := strconv.Itoa(i+1) + " " + t.word
		if all && t.screen == model.ScreenBox {
			word += "es"
		}
		if i == front {
			word = "[" + word + "]"
		}
		if i > 0 {
			out = append(out, model.Seg{T: termtext.From(sep)})
		}
		out = append(out, model.Seg{T: termtext.From(word), C: c})
		if t.screen == model.ScreenAlerts && mark != nil && c != model.Dim {
			out = append(append(out, model.Seg{T: termtext.From(" ")}), mark...)
		}
	}
	return out.Cut(w, door.Width)
}

// tabRow is the tab row as this frame draws it. The alerts tab's count
// is the title bar's, from the reads already made, under all the sum of
// every box's; the tab is dim for anyone who may not view the box's
// alerts, whose title bar counts their apps' alerts.
func (u *UI) tabRow(now time.Time) model.Line {
	top := u.top().Screen
	inert := top == model.ScreenRefused || top == model.ScreenStopHelp
	shut := func(i int) bool { return !u.mayView(tabs[i].screen) }
	mark := func() model.Line {
		if u.all {
			_, _, m := u.allTitle(now)
			return m.Tiny
		}
		return u.front().S.Mark(now).Tiny
	}
	return tabLine(tabAt(u.tab), shut, inert, u.all, mark(), u.w)
}
