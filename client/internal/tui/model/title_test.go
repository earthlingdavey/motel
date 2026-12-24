package model

import (
	"errors"
	"flag"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/smallhoursorg/motel/client/internal/termtext"
	"github.com/smallhoursorg/motel/liveswap/wire"
)

var printTitles = flag.Bool("titles", false, "print every title the walking test lays at 60, 80 and 100 columns")

func oneCell(t termtext.Text) int { return utf8.RuneCountInString(t.String()) }

var titleNow = time.Date(2026, 11, 15, 14, 12, 40, 0, time.UTC)

// titleSession is a session whose whoami answer is held: alice, a
// viewer of the box, on v0.7.0 (or no release).
func titleSession(host, rel string, demo bool, roles ...wire.RoleHeld) *Session {
	if roles == nil {
		roles = []wire.RoleHeld{{Role: "viewer", Scope: "box"}}
	}
	me := wire.WhoAmI{Name: "alice@example.com", Version: rel, Roles: roles}
	return &Session{Host: host, Demo: demo, Me: &Got[wire.WhoAmI]{V: me, At: titleNow.Add(-21 * time.Minute)}}
}

// titleStatus is a status at titleNow: whoami's read, the last answer
// 12 s ago, a token signed for 12 s, and two alerts firing, critical,
// the count read 10 minutes ago.
func titleStatus(l Link, w Who, me Read, a Alerts) BoxStatus {
	b := BoxStatus{Link: l, Who: w, Alerts: a, Now: titleNow, Last: titleNow.Add(-12 * time.Second), BackAt: titleNow.Add(-2 * time.Second),
		SigningAt: titleNow.Add(-12 * time.Second), RetryIn: 30 * time.Second, SlowIn: 25 * time.Second, Waiting: 12 * time.Second}
	b.Me = ReadStatus{State: me, At: titleNow.Add(-21 * time.Minute)}
	if me <= ReadFailedFirst || me >= ReadStaleDeclined && me <= ReadFailing {
		b.Me.Err = errors.New("deploy.example.com answered 409")
	}
	b.Firing = Firing{Why: Known, N: 2, Worst: MarkBroken, At: titleNow.Add(-10 * time.Minute)}
	if a == AlertsQuiet || a == AlertsQuietOld || a == AlertsQuietMore || a == AlertsQuietMoreOld {
		b.Firing.N = 0
	}
	return b
}

// TestTitleExamples: the title's left side at 60 columns in the eight
// cases the spec draws, text and cells.
func TestTitleExamples(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		b     BoxStatus
		left  string
		cells int
	}{
		{"held, firing, live", titleStatus(LinkLive, WhoHeld, ReadFresh, AlertsFiring),
			"✖ 2 · deploy.example.com │ alice@example.com", 59},
		{"held, quiet, live", titleStatus(LinkLive, WhoHeld, ReadFresh, AlertsQuiet),
			"deploy.example.com │ alice@example.com · vie…", 60},
		{"asking", func() BoxStatus {
			b := titleStatus(LinkLive, WhoAsking, ReadAsking, AlertsAsking)
			b.Last = titleNow.Add(-12 * time.Minute)
			return b
		}(), "… · deploy.example.com │ whoami requesting…", 58},
		{"failed first, refused first", titleStatus(LinkRefusedFirst, WhoFailedFirst, ReadFailedFirst, AlertsNotKnown),
			"? · whoami unknown: no answer", 59},
		{"held failing stale, live", func() BoxStatus {
			b := titleStatus(LinkLive, WhoHeldFailing, ReadStaleFailing, AlertsFiring)
			b.Last = titleNow.Add(-12 * time.Minute)
			return b
		}(), "✖ 2 · whoami failed, stale: alice@example.com", 60},
		{"held failing stale, touch", titleStatus(LinkTouch, WhoHeldFailing, ReadStaleFailing, AlertsFiringOld),
			"✖ 2? · whoami failed, stale", 50},
		{"held stale, signing", func() BoxStatus {
			b := titleStatus(LinkSigning, WhoHeld, ReadStale, AlertsFiringOld)
			b.Last = titleNow.Add(-3 * time.Second)
			return b
		}(), "✖2? · deploy.e….com", 60},
		{"silent", func() BoxStatus {
			b := titleStatus(LinkSilent, WhoHeld, ReadFresh, AlertsFiringOld)
			b.Last = titleNow.Add(-2 * time.Minute)
			return b
		}(), "✖ 2?", 59},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := titleSession("deploy.example.com", "v0.7.0", false)
			left, right := s.TitleFit(c.b, nil, 60, oneCell)
			if left.Text() != c.left || left.Width(oneCell)+1+right.Width(oneCell) != c.cells {
				t.Errorf("the title is %q %q, %d cells; want %q, %d", left.Text(), right.Text(), left.Width(oneCell)+1+right.Width(oneCell), c.left, c.cells)
			}
		})
	}
}

// whoReads is each Who with the whoami reads it can stand beside.
//
//exhaustive:enforce
var whoReads = map[Who][]Read{
	WhoAsking:      {ReadAsking},
	WhoFailedFirst: {ReadFailedFirst, ReadRefused, ReadNotFound},
	WhoHeld:        {ReadFresh, ReadStale, ReadFailing, ReadDeclined, ReadStaleFailing, ReadStaleDeclined},
	WhoHeldFailing: {ReadFailing, ReadDeclined, ReadStaleFailing, ReadStaleDeclined},
	WhoOther:       {ReadFresh, ReadAsking},
	WhoNone:        {ReadAsking, ReadFailedFirst},
}

// TestTitleWalk lays the title for every Link, Who and whoami's read,
// Alerts, a host of 18 or 60 characters, a release or none, the demo or
// not, at every width of titleWidths (60 to 120, fewer under -race),
// and holds each to the title's properties: it fits; no part is drawn
// without what it qualifies; the who words and the right side are
// whole or not drawn; and no step still taken could be undone in the
// room left.
func TestTitleWalk(t *testing.T) {
	t.Parallel()
	hosts := []string{"deploy.example.com", "a-very-long-box-name-for-the-deploys.region-one.example.com"}
	roles := []wire.RoleHeld{{Role: "viewer", Scope: "box"}, {Role: "logs", Scope: "app:blog"}, {Role: "logs", Scope: "app:hostile"}}
	printed := make([]strings.Builder, LinkLive+1)
	for l := LinkTouch; l <= LinkLive; l++ {
		t.Run(fmt.Sprint(l), func(t *testing.T) {
			t.Parallel()
			for w := WhoAsking; w <= WhoNone; w++ {
				for _, me := range whoReads[w] {
					for a, big := AlertsNothingToWatch, false; a <= AlertsFiring; a, big = nextAlerts(a, big) {
						for _, host := range hosts {
							for _, rel := range []string{"v0.7.0", ""} {
								for _, demo := range []bool{false, true} {
									b := titleStatus(l, w, me, a)
									if big {
										b.Firing.N, b.Firing.More, b.Firing.New, b.Firing.Worst = 500, true, 3, MarkLook
									}
									s := titleSession(host, rel, demo, roles...)
									for _, width := range titleWidths {
										if msg := checkTitle(s, b, width); msg != "" {
											t.Fatalf("%s at %d, %v %v %v %v %v %q %q demo %v", msg, width, l, w, me, a, big, host, rel, demo)
										}
										if width == 60 || width == 80 || width == 100 {
											left, right := s.TitleFit(b, nil, width, oneCell)
											fmt.Fprintf(&printed[l], "%3d link %2d who %d read %2d alerts %d %-5v host %2d rel %-8q demo %-5v │%s│\n", width, l, w, me, a, big, len(host), rel, demo, spreadTo(left, right, width))
										}
									}
								}
							}
						}
					}
				}
			}
		})
	}
	t.Cleanup(func() {
		if *printTitles {
			for i := range printed {
				fmt.Print(printed[i].String())
			}
		}
	})
}

// nextAlerts walks every Alerts, and the firing ones twice: two
// critical, and 500 or more warnings, 3 of them new.
func nextAlerts(a Alerts, big bool) (Alerts, bool) {
	if (a == AlertsFiringOld || a == AlertsFiring) && !big {
		return a, true
	}
	return a + 1, false
}

func spreadTo(left, right Line, w int) string {
	return left.Text() + strings.Repeat(" ", max(w-left.Width(oneCell)-right.Width(oneCell), 1)) + right.Text()
}

// checkTitle lays one title and says what is wrong with it, "" for
// nothing.
func checkTitle(s *Session, b BoxStatus, w int) string { return checkTitleBeside(s, b, nil, w) }

// checkTitleBeside is checkTitle for a title laid beside prompt, the
// box's own right side when it is nil.
func checkTitleBeside(s *Session, b BoxStatus, prompt Line, w int) string {
	right := prompt
	if right == nil {
		right = linkCells[b.Link](b)
	}
	p := titleParts{mark: b.Mark(), demo: s.Demo, host: s.Host, who: whoCells[b.Who](b)}
	if b.Who == WhoHeld || b.Who == WhoHeldFailing {
		p.rel, p.person, p.roles = s.Me.V.Version, Line{own(s.Me.V.Name)}, s.scopes()
	}
	room := w - 1 - right.Width(oneCell)
	tl := newTitler(p, room, oneCell)
	l := tl.lay()
	left := tl.line(l)
	text := left.Text()
	if got, gotR := s.TitleFit(b, prompt, w, oneCell); got.Text() != text || gotR.Text() != right.Text() {
		return fmt.Sprintf("TitleFit draws %q %q, the walk %q %q", got.Text(), gotR.Text(), text, right.Text())
	}
	// Fits.
	if c := left.Width(oneCell); c > room || c+1+right.Width(oneCell) > w {
		return fmt.Sprintf("%q is %d cells in %d", text, c, room)
	}
	if strings.HasPrefix(text, " ") || strings.HasSuffix(text, " ") || strings.Contains(text, "  ") {
		return fmt.Sprintf("%q has a joiner with nothing on one side", text)
	}
	// The mark is one of its forms, first.
	if l[tMark] < 4 && !strings.HasPrefix(text, tl.marks[l[tMark]].Text()) {
		return fmt.Sprintf("%q does not begin with its mark", text)
	}
	// No qualifier without what it qualifies.
	host := cutName(s.Host, l[tHost])
	if strings.Contains(text, "motel") && !strings.Contains(text, "motel · "+host) && !strings.Contains(text, "motel · SAMPLE DATA · "+host) {
		return fmt.Sprintf("%q draws motel without the host after it", text)
	}
	person := ""
	if p.person != nil {
		person = p.person.Cut(l[tPerson], oneCell).Text()
	}
	if p.rel != "" && strings.Contains(text, p.rel) && !strings.Contains(text, host+" · "+p.rel) && !strings.Contains(text, ": "+p.rel+" · "+person) {
		return fmt.Sprintf("%q draws the release neither after the host nor before the person", text)
	}
	if p.roles != nil && strings.Contains(text, "viewer of") && !strings.Contains(text, person+" · viewer of") {
		return fmt.Sprintf("%q draws the roles without the person before them", text)
	}
	for _, lead := range []Line{p.who.Long, p.who.Short} {
		if p.who.Lead && lead != nil && strings.HasSuffix(text, lead.Text()) {
			return fmt.Sprintf("%q draws %q with nothing after it", text, lead.Text())
		}
	}
	// The who words whole, or not at all.
	words := map[string]bool{p.who.Long.Text(): true, p.who.Short.Text(): true, p.who.Bare.Text(): true}
	drawn := ""
	for wd := range words {
		if wd != "" && strings.Contains(text, wd) && len(wd) > len(drawn) {
			drawn = wd
		}
	}
	if long := []rune(p.who.Long.Text()); len(long) >= 6 && strings.Contains(text, string(long[:6])) && drawn == "" {
		return fmt.Sprintf("%q draws part of the who words", text)
	}
	// Room given back.
	for _, k := range tl.kept {
		if _, ok := tl.undo(l, k); ok {
			return fmt.Sprintf("%q keeps step %d, which fits undone", text, k.step+1)
		}
	}
	return ""
}
