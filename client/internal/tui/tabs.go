package tui

import (
	"slices"
	"strconv"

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
// was left scrolled, by its place in the stack.
type place struct {
	stack   []model.View
	scrolls map[int]scrolled
}

type scrolled struct {
	v   model.View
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

// newAllPlaces is every tab under all, each on its first screen alone.
func newAllPlaces() map[model.Screen]*place {
	ps := newPlaces()
	for tab, p := range ps {
		p.stack[0] = allFirst(tab)
	}
	return ps
}

// allFirst is tab's one screen under all.
func allFirst(tab model.Screen) model.View {
	switch tab {
	case model.ScreenBox:
		return model.View{Screen: model.ScreenBoxes}
	case model.ScreenApps:
		return model.View{Screen: model.ScreenAllApps}
	case model.ScreenAlerts:
		return model.View{Screen: model.ScreenAllAlerts}
	case model.ScreenBackups:
		return model.View{Screen: model.ScreenAllBackups}
	}
	return model.View{Screen: model.ScreenOneBox}
}

// placesOf is b's places, all's where b is nil.
func (u *UI) placesOf(b *box) map[model.Screen]*place {
	if b == nil {
		return u.allPlaces
	}
	return b.places
}

// here is the tab in front's place.
func (u *UI) here() *place { return u.placesOf(u.front())[u.tab] }

// first is the first screen of tab where the run is: tab's own on a box.
func (u *UI) first(tab model.Screen) model.View {
	if u.front() == nil {
		return allFirst(tab)
	}
	return model.View{Screen: tab}
}

// stack is the tab in front's stack.
func (u *UI) stack() []model.View { return u.here().stack }

// atFirst says the view in front is its tab's first screen, which the
// tab row already names.
func (u *UI) atFirst() bool {
	st := u.stack()
	return len(st) == 1 && st[0] == u.first(u.tab)
}

// opens says a person with access a may view tab: apps and me anyone,
// the rest by Access.
func opens(a model.Access, tab model.Screen) bool {
	return tab == model.ScreenApps || tab == model.ScreenMe || model.BoxTabs(a)
}

// mayView says the person may view tab on the box in front; under all
// every tab opens.
func (u *UI) mayView(tab model.Screen) bool {
	b := u.front()
	return b == nil || opens(b.S.Access(), tab)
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
	u.way = nil
	u.tab = tab
	u.overlay = 0
	u.show()
}

// shutSays is why tab, one the person may not view, does not open.
func (u *UI) shutSays(tab model.Screen) model.Line {
	return model.Notice(u.front().S.Access(), u.front().S.Who(), tabName(tab), tabName(model.ScreenMe))
}

// viewable is which tabs the person may view, by their place in tabs,
// and whether whoami has said: not known yet is a state of its own.
type viewable struct {
	known bool
	tabs  uint8
}

func (u *UI) viewable() viewable {
	v := viewable{known: u.front().S.Access() != model.AccessUnknown}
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
	if v := u.viewable(); v != u.front().viewed {
		u.front().viewed = v
		u.notice = nil
	}
	if u.mayView(u.tab) {
		return
	}
	u.way = nil
	u.closeLine()
	u.notice = u.shutSays(u.tab)
	u.tab = model.ScreenApps
	u.show()
}

// wordTab is a : word of a tab's (apps, me, box, backups, alerts,
// rules): its tab afresh, on its first screen. A tab the person may not
// view opens nothing, and the : line's row says what its digit says.
func (u *UI) wordTab(tab model.Screen) {
	if !u.mayView(tab) {
		u.notice = u.shutSays(tab)
		return
	}
	u.goTo(tab, u.first(tab))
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
func (u *UI) goTo(tab model.Screen, vs ...model.View) {
	p := u.placesOf(u.front())[tab]
	if tab == u.tab && slices.Equal(p.stack, vs) {
		return
	}
	u.way = nil
	u.cut(u.front(), p, 0)
	p.stack = vs
	u.tab = tab
	u.overlay = 0
	u.show()
}

// tabLine is the tab row at w cells: each tab's digit and word (the
// first's is boxes under all), the one in front (front, an index in
// tabs) in [ ] and reversed, so it reads without colour or reverse
// video, one the person may not view (shut) dim, and the alerts tab's
// count after its word (mark, nil for none) unless that tab is dim. On a
// stop screen (inert) every tab is dim. Under 80 columns the tabs are
// one space apart, two from 80; with the widest mark the row is whole at
// 60 columns, the smallest window (TestTabRowWholeAt60).
func tabLine(all bool, front int, shut func(int) bool, inert bool, mark model.Line, w int) model.Line {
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
		if all && i == 0 {
			word = "1 boxes"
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

// tabRow is the tab row as this frame draws it, inert while the stop
// screen is up. The alerts tab's count is the title bar's, from the
// reads already made; the tab is dim for anyone who may not view the
// box's alerts, whose title bar counts their apps' alerts. Under all b
// is every box's alerts (model.Total) and no tab is dim.
func (u *UI) tabRow(b model.BoxStatus) model.Line {
	shut := func(i int) bool { return u.front() != nil && !opens(b.Access, tabs[i].screen) }
	return tabLine(u.front() == nil, tabAt(u.tab), shut, b.StopUp, b.Mark().Tiny, u.w)
}
