package model_test

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/smallhoursorg/motel/client/internal/termtext"
	"github.com/smallhoursorg/motel/client/internal/tui/demo"
	"github.com/smallhoursorg/motel/client/internal/tui/hostile"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
	"github.com/smallhoursorg/motel/liveswap/wire"
)

// boxesRun is a run of sample boxes under all, on one fake clock.
type boxesRun struct {
	ss  []*model.Session
	f   map[string]*demo.Fake
	now time.Time
	// asleep says no key is pressed.
	asleep bool
}

func sampleBoxes(t *testing.T, hosts ...string) *boxesRun {
	t.Helper()
	r := &boxesRun{now: t0, f: map[string]*demo.Fake{}}
	clock := func() time.Time { return r.now }
	all := demo.Boxes(clock, 10)
	for _, h := range hosts {
		for _, b := range all {
			if strings.HasPrefix(b.Host, h+".") {
				s := &model.Session{Host: b.Host, Key: demo.Key, Now: clock, Engine: model.NewEngine(r.now)}
				s.Engine.Sit(model.SeatAll, r.now)
				r.ss, r.f[h] = append(r.ss, s), b.Fake
			}
		}
	}
	return r
}

// run makes every read due for d, each answered at once.
func (r *boxesRun) run(d time.Duration) {
	for end := r.now.Add(d); ; r.now = r.now.Add(100 * time.Millisecond) {
		for _, s := range r.ss {
			if !r.asleep {
				s.Engine.Touch(r.now)
			}
			for j, ok, _ := s.Engine.Take(r.now); ok; j, ok, _ = s.Engine.Take(r.now) {
				var f *demo.Fake
				for h, x := range r.f {
					if strings.HasPrefix(s.Host, h+".") {
						f = x
					}
				}
				apply, err := s.Fetch(context.Background(), f, j)
				s.Engine.Done(j, r.now, err)
				apply()
			}
		}
		if !r.now.Before(end) {
			return
		}
	}
}

// view is the list at w, and its text as a screen would draw it.
func (r *boxesRun) view(w int) (model.BoxesView, string) {
	var sts []model.BoxStatus
	for _, s := range r.ss {
		sts = append(sts, s.StatusAt(r.now))
	}
	v := model.NewBoxesView(r.ss, sts, w, runes)
	return v, drawBoxes(v)
}

// title is the title under all at w, as a screen would draw it.
func (r *boxesRun) title(w int) string {
	var sts []model.BoxStatus
	for _, s := range r.ss {
		sts = append(sts, s.StatusAt(r.now))
	}
	left, right := model.AllTitle(sts, false, nil, w, runes)
	return left.Text() + strings.Repeat(" ", w-runes(termtext.From(left.Text()+right.Text()))) + right.Text()
}

func drawBoxes(v model.BoxesView) string {
	pad := func(s string, n int) string { return s + strings.Repeat(" ", max(0, n-len([]rune(s)))) }
	row := func(mark string, cell func(c int) string) string {
		l := pad(mark, 2)
		for c, n := range v.Widths {
			if n > 0 {
				l += " " + pad(cell(c), n)
			}
		}
		return strings.TrimRight(l, " ") + "\n"
	}
	out := v.Summary.Text() + "\n" + row("", func(c int) string { return model.BoxColHeads[c] })
	for _, r := range v.Rows {
		out += row(r.Mark.Text(), func(c int) string { return r.Cells[c].Text() })
	}
	return out
}

// ages is each age in a laid list, and the blanks after it: the moment a
// frame was laid at decides them, and TestBoxCells holds AGE.
var ages = regexp.MustCompile(`\b\d+[smhd]\b *`)

// TestBoxesFrames: the titles, lists and summaries of phase 2's spec's
// 6.12, as it draws them, from the sample boxes' answers. The ages are
// left out of the comparison. Then two titles 6.13 has no frame of: two
// minutes after the last answer, and in a pause of boxes that have all
// stopped.
func TestBoxesFrames(t *testing.T) {
	t.Parallel()
	six := []string{"dev", "prod", "shop", "staging", "old", "legacy"}
	titles := func(r *boxesRun, what string, want map[int]string) {
		t.Helper()
		for w, want := range want {
			if got := r.title(w); got != want {
				t.Errorf("%s at %d: the title is\n%q\nwant\n%q", what, w, got, want)
			}
		}
	}
	hold := func(r *boxesRun, what string, frames map[int]string) {
		t.Helper()
		for w, want := range frames {
			_, got := r.view(w)
			got = r.title(w) + "\n" + got
			if ages.ReplaceAllString(got, "AGE ") != ages.ReplaceAllString(strings.TrimPrefix(want, "\n"), "AGE ") {
				t.Errorf("%s at %d:\n%s\nwant:%s", what, w, got, want)
			}
		}
	}
	r := sampleBoxes(t, six...)
	hold(r, "the first frame", map[int]string{60: `
alerts… · motel · all 6 boxes                        asking…
6 boxes · 6 asking · worst first
   BOX                 STATE   APPS LOOK ALERTS AGE RELEASE
…  dev.example.com     asking… …    …    …      —   —
…  prod.example.com    asking… …    …    …      —   —
…  shop.example.com    asking… …    …    …      —   —
…  staging.example.com asking… …    …    …      —   —
…  old.example.com     asking… …    …    …      —   —
…  legacy.example.com  asking… …    …    …      —   —
`, 100: `
alerts… · motel · all 6 boxes                                                                asking…
6 boxes · 6 asking · worst first
   BOX                 STATE   APPS LOOK ALERTS AGE RELEASE YOU
…  dev.example.com     asking… …    …    …      —   —       …
…  prod.example.com    asking… …    …    …      —   —       …
…  shop.example.com    asking… …    …    …      —   —       …
…  staging.example.com asking… …    …    …      —   —       …
…  old.example.com     asking… …    …    …      —   —       …
…  legacy.example.com  asking… …    …    …      —   —       …
`})
	r.run(40 * time.Second)
	hold(r, "six boxes", map[int]string{60: `
✖ 3+ firing · motel · all 6 boxes        4 of 6 boxes answer
6 boxes · 5 need a look · 1 not known · worst first
   BOX                 STATE      APPS LOOK ALERTS AGE
✖  staging.example.com signed out ?    ?    ?      —
✖  old.example.com     no answer  ?    ?    ?      —
✖  prod.example.com    live       12   5    ✖2     10s
▲  dev.example.com     live       3    0    ▲1     10s
▲  shop.example.com    live       1    1    0      2s
?  legacy.example.com  live       2    ?    0      10s
`, 80: `
✖ 3+ firing · motel · all 6 boxes                            4 of 6 boxes answer
6 boxes · 5 need a look · 1 not known · worst first
   BOX                 STATE      APPS LOOK ALERTS AGE RELEASE YOU
✖  staging.example.com signed out ?    ?    ?      —   —       not known
✖  old.example.com     no answer  ?    ?    ?      —   —       whoami failed
✖  prod.example.com    live       12   5    ✖2     10s v0.8.2  viewer of the bo…
▲  dev.example.com     live       3    0    ▲1     10s v0.8.2  viewer of the bo…
▲  shop.example.com    live       1    1    0      2s  v0.8.1  viewer of shop
?  legacy.example.com  live       2    ?    0      10s v0.7.0  viewer of the box
`, 100: `
✖ 3+ firing · motel · all 6 boxes                                                4 of 6 boxes answer
6 boxes · 5 need a look · 1 not known · worst first
   BOX                 STATE      APPS LOOK ALERTS AGE RELEASE YOU
✖  staging.example.com signed out ?    ?    ?      —   —       not known
✖  old.example.com     no answer  ?    ?    ?      —   —       whoami failed
✖  prod.example.com    live       12   5    ✖2     10s v0.8.2  viewer of the box; logs of blog, hos…
▲  dev.example.com     live       3    0    ▲1     10s v0.8.2  viewer of the box; logs of the box
▲  shop.example.com    live       1    1    0      2s  v0.8.1  viewer of shop
?  legacy.example.com  live       2    ?    0      10s v0.7.0  viewer of the box
`, 120: `
✖ 3+ firing · motel · all 6 boxes                                                                    4 of 6 boxes answer
6 boxes · 5 need a look · 1 not known · worst first
   BOX                 STATE      APPS LOOK ALERTS AGE RELEASE YOU
✖  staging.example.com signed out ?    ?    ?      —   —       not known
✖  old.example.com     no answer  ?    ?    ?      —   —       whoami failed
✖  prod.example.com    live       12   5    ✖2     10s v0.8.2  viewer of the box; logs of blog, hostile
▲  dev.example.com     live       3    0    ▲1     10s v0.8.2  viewer of the box; logs of the box
▲  shop.example.com    live       1    1    0      2s  v0.8.1  viewer of shop
?  legacy.example.com  live       2    ?    0      10s v0.7.0  viewer of the box
`})
	r.asleep = true
	r.run(10*time.Minute + 40*time.Second)
	hold(r, "paused", map[int]string{60: `
✖3+ · all 6 boxes         PAUSED (idle 10m): any key resumes
6 boxes · 5 need a look · 1 not known · worst first
   BOX                 STATE      APPS LOOK ALERTS AGE
✖  staging.example.com signed out ?    ?    ?      —
✖  old.example.com     no answer  ?    ?    ?      —
✖  prod.example.com    paused     12   5    ✖2     40s
▲  dev.example.com     paused     3    0    ▲1     40s
▲  shop.example.com    paused     1    1    0      10s
?  legacy.example.com  paused     2    ?    0      40s
`, 80: `
✖ 3+ firing · motel · all 6 boxes             PAUSED (idle 10m): any key resumes
6 boxes · 5 need a look · 1 not known · worst first
   BOX                 STATE      APPS LOOK ALERTS AGE RELEASE YOU
✖  staging.example.com signed out ?    ?    ?      —   —       not known
✖  old.example.com     no answer  ?    ?    ?      —   —       whoami failed
✖  prod.example.com    paused     12   5    ✖2     40s v0.8.2  viewer of the bo…
▲  dev.example.com     paused     3    0    ▲1     40s v0.8.2  viewer of the bo…
▲  shop.example.com    paused     1    1    0      10s v0.8.1  viewer of shop
?  legacy.example.com  paused     2    ?    0      40s v0.7.0  viewer of the box
`})
	r = sampleBoxes(t, "dev", "prod")
	r.run(time.Second)
	r.asleep = true
	r.run(10*time.Minute + 40*time.Second)
	hold(r, "two paused", map[int]string{60: `
✖      PAUSED (idle 10m), alerts still read: any key resumes
2 boxes · 2 need a look · worst first
   BOX              STATE  APPS LOOK ALERTS AGE RELEASE
✖  prod.example.com paused 12   5    ✖2     40s v0.8.2
▲  dev.example.com  paused 3    0    ▲1     40s v0.8.2
`})

	r = sampleBoxes(t, "dev", "prod")
	for _, h := range []string{"dev", "prod"} {
		r.f[h].Body("whoami.json", strings.ReplaceAll(viewer(`{"role":"viewer","scope":"box"},{"role":"logs","scope":"box"}`), `"box":"deploy.`, `"box":"`+h+`.`))
		r.f[h].Body("whoami.json", strings.Replace(r.f[h].Bodies["whoami.json"], "v0.7.0", "v0.8.2", 1))
		r.f[h].Body("apps.json", `{"apps":[{"name":"blog"`+lookWell.json+`}]}`)
		r.f[h].Body("box-alerts.json", alerts(false))
	}
	r.run(40 * time.Second)
	hold(r, "two quiet", map[int]string{60: `
motel · all 2 boxes                      2 of 2 boxes answer
2 boxes · 0 need a look · worst first
   BOX              STATE APPS LOOK ALERTS AGE RELEASE
   dev.example.com  live  1    0    0      10s v0.8.2
   prod.example.com live  1    0    0      10s v0.8.2
`, 80: `
motel · all 2 boxes                                          2 of 2 boxes answer
2 boxes · 0 need a look · worst first
   BOX              STATE APPS LOOK ALERTS AGE RELEASE YOU
   dev.example.com  live  1    0    0      10s v0.8.2  viewer of the box; logs …
   prod.example.com live  1    0    0      10s v0.8.2  viewer of the box; logs …
`})

	r = sampleBoxes(t, "dev", "prod", "shop")
	r.run(40 * time.Second)
	r.f["dev"].Set("whoami", fail(model.FailNotSigned))
	r.ss[0].Engine.Again(r.now, model.Job{Kind: model.KWhoAmI})
	for _, k := range []string{"whoami", "apps", "box-alerts"} {
		r.f["prod"].Set(k, fail(model.FailNoAnswer))
	}
	r.run(17 * time.Second)
	hold(r, "one not signed, one slow", map[int]string{60: `
✖ 3? firing · motel · all 3 boxes        1 of 3 boxes answer
3 boxes · 3 need a look · worst first
   BOX              STATE      APPS LOOK ALERTS AGE RELEASE
✖  dev.example.com  not signed 3?   0?   ▲1?    30s v0.8.2?
✖? prod.example.com slow       12?  5?   ✖2?    30s v0.8.2
▲  shop.example.com live       1    1    0      7s  v0.8.1
`})
	r.run(223 * time.Second)
	hold(r, "the same, four minutes later", map[int]string{100: `
✖ 3? firing · motel · all 3 boxes                                                1 of 3 boxes answer
3 boxes · 3 need a look · worst first
   BOX              STATE      APPS LOOK ALERTS AGE RELEASE YOU
✖  dev.example.com  not signed 3?   0?   ▲1?    4m  v0.8.2? stale: viewer of the box; logs of the b…
✖  prod.example.com no answer  12?  5?   ✖2?    4m  v0.8.2  viewer of the box; logs of blog, hostile
▲  shop.example.com live       1    1    0      7s  v0.8.1  viewer of shop
`})

	r = sampleBoxes(t, "dev", "prod", "shop", "staging", "old", "legacy", "cert", "mirror", "www")
	r.run(40 * time.Second)
	hold(r, "nine boxes", map[int]string{60: `
✖ 3+ firing · motel · all 9 boxes        4 of 9 boxes answer
9 boxes · 7 need a look · 2 not known · worst first
   BOX     STATE              APPS LOOK ALERTS AGE RELEASE
✖  staging signed out         ?    ?    ?      —   —
✖  old     no answer          ?    ?    ?      —   —
✖  cert    bad certificate    ?    ?    ?      —   —
✖  mirror  another key or box ?    ?    ?      —   —
✖  prod    live               12   5    ✖2     10s v0.8.2
▲  dev     live               3    0    ▲1     10s v0.8.2
▲  shop    live               1    1    0      2s  v0.8.1
?  legacy  live               2    ?    0      10s v0.7.0
?  www     unusable answer    ?    ?    ?      40s —
`})

	r = sampleBoxes(t, "dev", "prod")
	r.run(40 * time.Second)
	r.now = r.now.Add(2 * time.Minute)
	titles(r, "two minutes after the last answer", map[int]string{
		60: "✖ 3? firing · motel · all 2 boxes        0 of 2 boxes answer",
	})

	r = sampleBoxes(t, "dev", "prod")
	r.run(40 * time.Second)
	for i, h := range []string{"dev", "prod"} {
		r.f[h].Set("whoami", fail(model.FailNotSigned))
		r.ss[i].Engine.Again(r.now, model.Job{Kind: model.KWhoAmI})
	}
	r.asleep = true
	r.run(11 * time.Minute)
	titles(r, "a pause of boxes that stopped", map[int]string{
		60: "✖ 3? firing · motel · all 2 boxes        0 of 2 boxes answer",
	})
}

// oneBox is a session on the fixtures as a list of one box at w.
func oneBox(s *model.Session, now time.Time, w int) model.BoxesView {
	return model.NewBoxesView([]*model.Session{s}, []model.BoxStatus{s.StatusAt(now)}, w, runes)
}

// TestLookInTheList: over the lists and ways of TestLookOfEveryList, APPS
// and LOOK say 2.3's words, and a number alone in LOOK is said only by a
// fresh list with a summary for every app. An app known to need a look
// beside one with no summary leaves LOOK ? and gives the box its mark.
func TestLookInTheList(t *testing.T) {
	t.Parallel()
	for _, l := range lookLists() {
		var rows []string
		need, silent := 0, false
		for i, e := range l {
			rows = append(rows, fmt.Sprintf(`{"name":"app-%d"%s}`, i, e.json))
			silent = silent || e.silent
			if !e.silent && e.mark != model.MarkNone && e.mark != model.MarkNothing {
				need++
			}
		}
		body := `{"apps":[` + strings.Join(rows, ",") + `]}`
		for _, w := range lookWays() {
			apps, look := strconv.Itoa(len(l)), strconv.Itoa(need)
			if silent {
				look = "?"
			}
			switch w.want {
			case model.LookAsking:
				apps, look = "…", "…"
			case model.LookNotKnown:
				apps, look = "?", "?"
			case model.LookOld:
				apps, look = apps+"?", strings.TrimSuffix(look, "?")+"?"
			}
			s, f, now := watcher(t)
			h := &lookRun{t, s, f, now}
			f.Body("apps.json", body)
			if !w.first {
				h.read(model.KWhoAmI)
				h.read(model.KApps)
			}
			w.do(h)
			c := oneBox(s, *now, 80).Rows[0].Cells
			if a, k := c[model.BoxColApps].Text(), c[model.BoxColLook].Text(); a != apps || k != look {
				t.Errorf("%s: %q and %q, want %q and %q, of %.200s", w.name, a, k, apps, look, body)
			}
		}
	}
	s, f, now := watcher(t)
	f.Body("apps.json", `{"apps":[{"name":"blog"},{"name":"shop"`+lookStopped.json+`}]}`)
	h := &lookRun{t, s, f, now}
	h.read(model.KWhoAmI)
	h.read(model.KApps)
	r := oneBox(s, *now, 80).Rows[0]
	if a, k := r.Cells[model.BoxColApps].Text(), r.Cells[model.BoxColLook].Text(); a != "2" || k != "?" || r.Need != model.NeedCritical || r.Mark.Text() != "✖" {
		t.Errorf("an app stopped beside one with no summary: %q, %q, need %d, %q", a, k, r.Need, r.Mark.Text())
	}
}

// TestUnusableInTheList: STATE says `unusable answer` only where the
// box answers (LinkLive, LinkBack) and the newest whoami and the
// newest list both failed as answers the client could not use, a list
// held from before or none; a list not read yet is no failure. Link
// stays. A box that stops being motel says live until its next whoami,
// its mark ? from the first list that fails.
func TestUnusableInTheList(t *testing.T) {
	t.Parallel()
	for l, c := range linkCases {
		s, now := c(t)
		s.StatusAt(now) // which reads LinkBack's time from the engine
		fails := []error{nil}
		unusable := 0
		for k := model.FailNoAnswer; k <= model.FailBusy; k++ {
			if k == model.FailUnusable {
				unusable = len(fails)
			}
			fails = append(fails, &model.Failure{Kind: k, Message: fmt.Sprintf("of kind %d", k)})
		}
		for _, held := range []*model.Got[wire.Apps]{nil, {At: now}} {
			s.List = held
			for i, me := range fails {
				for j, list := range fails {
					s.MeErr, s.ListErr = me, list
					b := s.StatusAt(now)
					want := (l == model.LinkLive || l == model.LinkBack) && i == unusable && j == unusable
					got := model.NewBoxesView([]*model.Session{s}, []model.BoxStatus{b}, 80, runes).Rows[0].Cells[model.BoxColState].Text()
					if b.Link != l || b.Unusable != want || (got == "unusable answer") != want {
						t.Errorf("link %d, a list held %v, whoami's failure %v and the list's %v: link %d, unusable %v, %q", l, held != nil, me, list, b.Link, b.Unusable, got)
					}
				}
			}
		}
	}
	r := sampleBoxes(t, "legacy")
	r.f["legacy"].Body("apps.json", `{"apps":[{"name":"blog"`+lookWell.json+`}]}`)
	r.run(40 * time.Second)
	for _, k := range []string{"whoami", "apps", "box-alerts"} {
		r.f["legacy"].Set(k, fail(model.FailUnusable))
	}
	for _, c := range []struct {
		at          time.Duration
		mark, state string
	}{{40 * time.Second, "", "live"}, {62 * time.Second, "?", "live"}, {4 * time.Minute, "?", "live"}, {302 * time.Second, "?", "unusable answer"}} {
		r.run(c.at - r.now.Sub(t0))
		v, _ := r.view(80)
		if m, st := v.Rows[0].Mark.Text(), v.Rows[0].Cells[model.BoxColState].Text(); m != c.mark || st != c.state {
			t.Errorf("%s after the start: %q %q, want %q %q", c.at, m, st, c.mark, c.state)
		}
	}
}

// heldRead is a read whose answer a column of the list draws: its key in
// the fake, and how old its answer may be.
type heldRead struct {
	k     model.Kind
	key   string
	limit time.Duration
}

var (
	heldList   = heldRead{model.KApps, "apps", 65 * time.Second}
	heldWhoAmI = heldRead{model.KWhoAmI, "whoami", 305 * time.Second}
	heldAlerts = heldRead{model.KBoxAlerts, "box-alerts", 20 * time.Second}
)

// TestHeldValuesSayOld: each column that draws a held answer, and an
// app's mark, for a box of one app with a failed deploy: at the answer's
// limit the cell is as it was when it was read; it differs, or is not
// drawn, 1 s past the limit, after a wake, after a read that failed in
// each way, and with every read stopped in each way. Read again, it is as
// it was. The columns are the list's headings: one with no entry here
// fails.
func TestHeldValuesSayOld(t *testing.T) {
	t.Parallel()
	// nil: the column holds no answer. AGE is itself an age, and STATE is
	// the link's.
	reads := map[string]*heldRead{"BOX": nil, "STATE": nil, "AGE": nil,
		"APPS": &heldList, "LOOK": &heldList, "ALERTS": &heldAlerts, "RELEASE": &heldWhoAmI, "YOU": &heldWhoAmI}
	type column struct {
		name string
		read *heldRead
		cell func(r model.BoxesRow) string
	}
	cols := []column{{"the mark", &heldList, func(r model.BoxesRow) string { return r.Mark.Text() }}}
	for c, head := range model.BoxColHeads {
		read, ok := reads[head]
		if !ok {
			t.Errorf("%s: how does it age?", head)
		}
		if read != nil {
			cols = append(cols, column{head, read, func(r model.BoxesRow) string { return r.Cells[c].Text() }})
		}
	}
	firing, _ := json.Marshal(t0.Add(-time.Hour))
	bodies := []string{alerts(false), alerts(true), `{"monitor":"off","alerts":[],"silences":[]}`,
		`{"monitor":"on","alerts":[{"name":"a","severity":"critical","summary":"s","starts_at":` + string(firing) + `,"state":"active"}],"silences":[]}`}
	type way struct {
		name string
		old  bool
		do   func(h *lookRun, r heldRead)
	}
	failAs := func(h *lookRun, r heldRead, kind model.Fail) {
		h.f.Set(r.key, fail(kind))
		h.wait(model.AgainAfter)
		h.ask(r.k)
	}
	ways := []way{
		{"at its limit", false, func(h *lookRun, r heldRead) { h.wait(r.limit) }},
		{"1 s past its limit", true, func(h *lookRun, r heldRead) { h.wait(r.limit + time.Second) }},
		{"1 s past its limit, then read", false, func(h *lookRun, r heldRead) { h.wait(r.limit + time.Second); h.ask(r.k) }},
		{"failed, then read", false, func(h *lookRun, r heldRead) {
			failAs(h, r, model.FailNoAnswer)
			h.f.Set(r.key, nil)
			h.wait(model.AgainAfter)
			h.ask(r.k)
		}},
		{"a wake", true, func(h *lookRun, _ heldRead) {
			h.s.Engine.Tick(*h.now)
			h.wait(model.WakeAfter + time.Second)
			h.s.Engine.Tick(*h.now)
		}},
	}
	for kind := model.FailNoAnswer; kind <= model.FailBusy; kind++ {
		ways = append(ways, way{fmt.Sprintf("failed as %d", kind), true, func(h *lookRun, r heldRead) { failAs(h, r, kind) }})
	}
	for _, kind := range []model.Fail{model.FailSignedOut, model.FailNotSigned, model.FailCertificate, model.FailAboutAnother} {
		ways = append(ways, way{fmt.Sprintf("every read stopped by %d", kind), true, func(h *lookRun, _ heldRead) {
			failAs(h, heldWhoAmI, kind)
			if h.s.Engine.Stopped() == model.Running {
				t.Errorf("whoami failed as %d stops no read", kind)
			}
		}})
	}
	// words is each cell as its answer gives it, ALERTS' by body.
	words := map[string]string{"the mark": "▲", "APPS": "1", "LOOK": "1", "RELEASE": "v0.7.0", "YOU": "viewer of the box; logs of blog, hostile"}
	alertsWords := []string{"0", "0+", "no monitor", "✖1"}
	for i, body := range bodies {
		words["ALERTS"] = alertsWords[i]
		for _, col := range cols {
			if col.name == "the mark" && body != bodies[0] {
				continue
			}
			for _, w := range ways {
				s, f, now := session(t)
				f.Body("box-alerts.json", body)
				f.Body("apps.json", `{"apps":[{"name":"blog"`+lookFailed.json+`}]}`)
				f.Body("status/blog.json", `{"app":"blog","phase":"idle","running":true,"current_version":"v1","deploys":[{"version":"v2","status":"failed"}]}`)
				settle(s, f, now)
				widths := []int{60, 80, 100, 120, 200}
				var fresh []string
				for _, x := range widths {
					fresh = append(fresh, col.cell(oneBox(s, *now, x).Rows[0]))
				}
				if got := fresh[len(fresh)-1]; got != words[col.name] {
					t.Errorf("%s is %q when read, want %q; alerts %.80s", col.name, got, words[col.name], body)
				}
				w.do(&lookRun{t, s, f, now}, *col.read)
				for i, x := range widths {
					got := col.cell(oneBox(s, *now, x).Rows[0])
					// Below 200 another column's change can give YOU more room.
					if w.old && got == fresh[i] && got != "" || !w.old && x == 200 && got != fresh[i] {
						t.Errorf("%s, %s, at %d: %q, and %q when read; alerts %.80s", col.name, w.name, x, got, fresh[i], body)
					}
				}
			}
		}
	}
}

// TestHostileBoxInTheList: a release, a role, an app's name and a
// person's name that hold each attack reach the list as safe text, a
// role that is not one of the box's two quoted, and the person's name
// nowhere. An attack whose safe text is 12 cells or less is in RELEASE
// whole, and a longer one is cut to 11 and `…`: there are some of each.
func TestHostileBoxInTheList(t *testing.T) {
	t.Parallel()
	attacks := map[string]string{"short bel": "v1\a", "short tag": "[red]v1[-]", "short bidi": "\u202ev1", "short c1": "\u009b2J"}
	drawn := map[string]string{"short bel": `v1\x07`, "short tag": "[red]v1[-]", "short bidi": `\u202ev1`, "short c1": `\u009b2J`,
		"clear": `\x1b[2J\x1b…`, "title": `\x1b]0;mote…`, "tags": "[red]FAKE[-…"}
	maps.Copy(attacks, hostile.Payloads)
	whole, cut := 0, 0
	for id, attack := range attacks {
		s, f, now := session(t)
		q, _ := json.Marshal(attack)
		app, _ := json.Marshal("app:" + attack)
		name, _ := json.Marshal("person " + attack)
		f.Body("whoami.json", `{"name":`+string(name)+`,"key":"`+demo.Key.Fingerprint+`","roles":[{"role":`+string(q)+`,"scope":"box"},{"role":"viewer","scope":`+string(app)+`}],"box":"`+demo.Host+`","version":`+string(q)+`,"protocol":1,"token_expires_at":"@9m"}`)
		f.Body("apps.json", `{"apps":[{"name":`+string(q)+`,"error":`+string(q)+`}]}`)
		settle(s, f, now)
		sent := s.Me.V.Version // as the JSON carries it
		r := oneBox(s, *now, 2000).Rows[0]
		want := termtext.From(sent).String()
		if safe := []rune(want); len(safe) > 12 {
			want = string(safe[:11]) + "…"
			cut++
		} else {
			whole++
		}
		if x, ok := drawn[id]; ok && x != want {
			t.Errorf("%s: a safe text is %q, want %q", id, want, x)
		}
		if got := r.Cells[model.BoxColRelease].Text(); got != want {
			t.Errorf("%s: RELEASE is %q, want %q", id, got, want)
		}
		if got, want := r.Cells[model.BoxColYou].Text(), termtext.Quote(sent).String()+" of the box; viewer of "+termtext.From(sent).String(); got != want {
			t.Errorf("%s: YOU is %q, want %q", id, got, want)
		}
		for c, l := range r.Cells {
			if strings.ContainsFunc(l.Text(), func(x rune) bool { return x < ' ' || x >= 0x7f && x < 0xa0 || x == 0x202e || x == 0x202c }) || strings.Contains(l.Text(), "person") {
				t.Errorf("%s: %s is %q", id, model.BoxColHeads[c], l.Text())
			}
		}
	}
	if whole < 4 || cut < 4 {
		t.Errorf("%d attacks drawn whole and %d cut", whole, cut)
	}
}
