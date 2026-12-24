package model

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/smallhoursorg/motel/liveswap/wire"
)

// backedUp is an app the box calls healthy, whose last complete backup was
// ago before its answer.
func backedUp(name string, ago time.Duration, do ...func(*wire.BackupApp)) wire.BackupApp {
	at := rowNow.Add(-ago)
	a := wire.BackupApp{Name: name, Healthy: true, Result: "ok", LastCompleteBackup: &at, Fresh: true}
	for _, f := range do {
		f(&a)
	}
	return a
}

func unwell(a *wire.BackupApp)      { a.Healthy = false }
func notFresh(a *wire.BackupApp)    { a.Fresh = false }
func neverBacked(a *wire.BackupApp) { a.LastCompleteBackup, a.Fresh = nil, false }

func backupLine(level, app string) wire.BackupLine {
	return wire.BackupLine{Level: level, App: app, Text: "said"}
}

// wellBackups is an answer with nothing against it, decided at rowNow by
// the box's clock.
func wellBackups(do ...func(*wire.Backups)) wire.Backups {
	v := wire.Backups{At: rowNow, Healthy: true, Apps: []wire.BackupApp{backedUp("ledger", 20*time.Minute)}, Lines: []wire.BackupLine{backupLine("info", "")}}
	for _, f := range do {
		f(&v)
	}
	return v
}

func withApps(apps ...wire.BackupApp) func(*wire.Backups) {
	return func(v *wire.Backups) { v.Apps = apps }
}

func withLines(lines ...wire.BackupLine) func(*wire.Backups) {
	return func(v *wire.Backups) { v.Lines = append(v.Lines, lines...) }
}

func notHealthy(v *wire.Backups) { v.Healthy = false }

func couldNot(why string) func(*wire.Backups) {
	return func(v *wire.Backups) { v.Healthy, v.CouldNotTell, v.Apps = false, why, nil }
}

// backupsBox is a box that answers a viewer of the box, its backups' answer
// v come ago before rowNow.
func backupsBox(host string, ago time.Duration, v wire.Backups) *Session {
	s := appsBox(host)
	s.last, s.BackupsSt = rowNow.Add(-5*time.Second), &Got[wire.Backups]{V: v, At: rowNow.Add(-ago)}
	return s
}

// noBackups is a box that answers, of whose backups nothing is held.
func noBackups(host string, err error) *Session {
	s := backupsBox(host, 0, wire.Backups{})
	s.BackupsSt, s.BackupsErr = nil, err
	return s
}

func stoppedBox(host string) *Session {
	s := noBackups(host, nil)
	s.Engine.stopped = SignedOut
	return s
}

func silentBox(host string) *Session {
	s := noBackups(host, nil)
	s.Engine.misses = StaleAfter
	return s
}

func shopViewer(host string) *Session {
	s := noBackups(host, nil)
	s.Me.V.Roles = []wire.RoleHeld{{Role: "viewer", Scope: "app:shop"}}
	return s
}

func allBackups(ss []*Session, width int) AllView {
	sts := make([]BoxStatus, len(ss))
	for i, s := range ss {
		sts[i] = s.StatusAt(rowNow)
	}
	return NewAllBackups(ss, sts, width, oneCell)
}

// TestAllBackupsRows: BACKUPS-TAB-SPEC, 2: each line of its table, and each
// answer once more when it is old.
func TestAllBackupsRows(t *testing.T) {
	t.Parallel()
	const dev = "dev.example.com"
	for _, c := range []struct {
		name       string
		v          wire.Backups
		known, old string
	}{
		{"could not tell", wellBackups(couldNot("backups are not set up")), `?||could not tell|-|-|40s|"backups are not set up"`, `?||could not tell?|-|-|40s|"backups are not set up"`},
		{"could not tell, with a warning", wellBackups(couldNot("why"), withLines(backupLine("warning", ""))), `?||could not tell|-|-|40s|"why"`, `?||could not tell?|-|-|40s|"why"`},
		{"could not tell, called healthy", wellBackups(couldNot("why"), func(v *wire.Backups) { v.Healthy = true }), `?||could not tell|-|-|40s|"why"`, `?||could not tell?|-|-|40s|"why"`},
		// The box's own screen draws a ▲ on the line.
		{"could not tell, with a problem", wellBackups(couldNot("why"), withLines(backupLine("problem", ""))), "▲||not healthy|-|-|40s|the box", "▲?||not healthy?|-|-|40s|the box"},
		{"not healthy, nothing named", wellBackups(notHealthy), "▲||not healthy|1 of 1|20m|40s|-", "▲?||not healthy?|1 of 1?|20m?|40s|-"},
		{"not healthy, a warning alone", wellBackups(notHealthy, withLines(backupLine("warning", ""))), "▲||not healthy|1 of 1|20m|40s|-", "▲?||not healthy?|1 of 1?|20m?|40s|-"},
		{"the box", wellBackups(notHealthy, withLines(backupLine("problem", ""), backupLine("problem", ""))), "▲||not healthy|1 of 1|20m|40s|the box", "▲?||not healthy?|1 of 1?|20m?|40s|the box"},
		{"an app", wellBackups(notHealthy, withApps(backedUp("blog", time.Hour), backedUp("images", time.Hour, unwell)), withLines(backupLine("problem", "images"))), "▲||not healthy|2 of 2|1h|40s|1 app: images", "▲?||not healthy?|2 of 2?|1h?|40s|1 app: images"},
		{"the box and apps", wellBackups(notHealthy, withApps(backedUp("a", time.Hour, unwell, notFresh), backedUp("b", 25*time.Hour, unwell, notFresh), backedUp("c", time.Hour)), withLines(backupLine("problem", ""))), "▲||not healthy|1 of 3|25h|40s|the box, 2 apps: a, b", "▲?||not healthy?|1 of 3?|25h?|40s|the box, 2 apps: a, b"},
		{"called healthy, an app not", wellBackups(withApps(backedUp("a", time.Hour, unwell))), "▲||not healthy|1 of 1|1h|40s|1 app: a", "▲?||not healthy?|1 of 1?|1h?|40s|1 app: a"},
		{"called healthy, a problem", wellBackups(withLines(backupLine("problem", "gone"))), "▲||not healthy|1 of 1|20m|40s|1 app: gone", "▲?||not healthy?|1 of 1?|20m?|40s|1 app: gone"},
		{"never backed up", wellBackups(withApps(backedUp("a", time.Hour), backedUp("b", 0, neverBacked))), "·||not all fresh|1 of 2|never|40s|-", "·?||not all fresh?|1 of 2?|never?|40s|-"},
		{"not fresh, and a warning", wellBackups(withApps(backedUp("a", 4*time.Hour, notFresh)), withLines(backupLine("warning", ""))), "·||not all fresh|0 of 1|4h|40s|1 warning", "·?||not all fresh?|0 of 1?|4h?|40s|1 warning"},
		{"no app", wellBackups(withApps()), "·||no app in it|-|-|40s|-", "·?||no app in it?|-|-|40s|-"},
		{"no app, and warnings", wellBackups(withApps(), withLines(backupLine("warning", ""), backupLine("warning", ""))), "·||no app in it|-|-|40s|2 warnings", "·?||no app in it?|-|-|40s|2 warnings"},
		{"a warning", wellBackups(withLines(backupLine("warning", ""))), "·||healthy|1 of 1|20m|40s|1 warning", "·?||healthy?|1 of 1?|20m?|40s|1 warning"},
		{"warnings of an app", wellBackups(withLines(backupLine("warning", "ledger"), backupLine("warning", "ledger"))), "·||healthy|1 of 1|20m|40s|2 warnings", "·?||healthy?|1 of 1?|20m?|40s|2 warnings"},
		{"a level not known", wellBackups(withLines(backupLine("critical", ""))), "·||healthy|1 of 1|20m|40s|1 warning", "·?||healthy?|1 of 1?|20m?|40s|1 warning"},
		{"healthy", wellBackups(), "||healthy|1 of 1|20m|40s|none", "?||healthy?|1 of 1?|20m?|40s|none?"},
		// By the box's clock, whatever this machine's says.
		{"decided a day from now", wellBackups(func(v *wire.Backups) { v.At = rowNow.Add(24 * time.Hour) }), "||healthy|1 of 1|24h|40s|none", "?||healthy?|1 of 1?|24h?|40s|none?"},
		{"a backup ahead of the box's clock", wellBackups(withApps(backedUp("a", -time.Hour))), "||healthy|1 of 1|ahead|40s|none", "?||healthy?|1 of 1?|ahead?|40s|none?"},
	} {
		for _, old := range []bool{false, true} {
			s, want := backupsBox(dev, 40*time.Second, c.v), c.known
			if old {
				s.BackupsErr, want = rowNoAnswer, c.old
			}
			view := allBackups([]*Session{s}, 120)
			sameLines(t, fmt.Sprintf("%s, old %v", c.name, old), rowTexts(view), []string{strings.Replace(want, "||", "|"+dev+"|", 1)})
			class := map[bool]Class{true: Plain, false: Warn}[strings.HasPrefix(c.known, "|")]
			if strings.HasPrefix(c.known, "·") {
				class = Dim
			}
			if view.Rows[0].Old != old {
				t.Errorf("%s, old %v: Old is %v", c.name, old, view.Rows[0].Old)
			}
			if got := view.Rows[0].Cells[AllBackupWord][0].C; got != class {
				t.Errorf("%s, old %v: BACKUPS is in class %d, want %d", c.name, old, got, class)
			}
		}
	}

	held := func(do func(*Session)) *Session { s := backupsBox(dev, 40*time.Second, wellBackups()); do(s); return s }
	bare := func(err error, do func(*Session)) *Session { s := noBackups(dev, err); do(s); return s }
	as := func(*Session) {}
	noWho := func(s *Session) { s.Me = nil }
	for _, c := range []struct {
		name string
		s    *Session
		want string
	}{
		{"app grants only", shopViewer(dev), "·||not yours|-|-|-|for a viewer of the box"},
		{"no role", bare(nil, func(s *Session) { s.Me.V.Roles = nil }), "·||not yours|-|-|-|for a viewer of the box"},
		{"app grants since the answer", held(func(s *Session) { s.Me.V.Roles, s.BackupsErr = nil, rowNoAnswer }), "·||not yours|-|-|-|for a viewer of the box"},
		{"404", bare(&Failure{Kind: FailNotFound}, as), "?||not said|-|-|-|404: ctrl-r asks again"},
		{"403", bare(&Failure{Kind: FailForbidden}, as), "?||refused|-|-|-|403: ctrl-r asks again"},
		{"failed", bare(rowDeclined, as), "?||not known|-|-|-|the last read failed"},
		{"asking", bare(nil, as), "…||asking…|-|-|-|-"},
		{"whoami asked", bare(nil, noWho), "…||asking…|-|-|-|-"},
		{"whoami failed", bare(nil, func(s *Session) { noWho(s); s.MeErr = rowDeclined }), "?||not known|-|-|-|whoami failed"},

		{"whoami failed, and silent", bare(nil, func(s *Session) { noWho(s); s.MeErr, s.Engine.misses = rowNoAnswer, StaleAfter }), "?||no answer|-|-|-|-"},
		{"app grants since the answer, and silent", held(func(s *Session) { s.Me.V.Roles, s.Engine.misses = nil, StaleAfter }), "·||not yours|-|-|-|for a viewer of the box"},

		{"65 s", held(func(s *Session) { s.BackupsSt.At = rowNow.Add(-65 * time.Second) }), "||healthy|1 of 1|21m|1m|none"},
		{"66 s", held(func(s *Session) { s.BackupsSt.At = rowNow.Add(-66 * time.Second) }), "?||healthy?|1 of 1?|21m?|1m|none?"},
		{"slept since", held(func(s *Session) { s.Engine.jobs[Job{Kind: KBackups}] = &entry{woke: true} }), "?||healthy?|1 of 1?|20m?|40s|none?"},
		{"stopped", held(func(s *Session) { s.Engine.stopped = SignedOut }), "?||healthy?|1 of 1?|20m?|40s|none?"},
		{"after r", held(func(s *Session) { s.stopUp, s.StopErr = true, rowNoAnswer }), "?||healthy?|1 of 1?|20m?|40s|none?"},
		{"silent, and not old", held(func(s *Session) { s.Engine.misses = StaleAfter }), "||healthy|1 of 1|20m|40s|none"},
	} {
		sameLines(t, c.name, rowTexts(allBackups([]*Session{c.s}, 120)), []string{strings.Replace(c.want, "||", "|"+dev+"|", 1)})
	}

	lackLinks(func(b BoxStatus, silent string) {
		want := "…|" + dev + "|asking…|-|-|-|-"
		if silent != "" {
			want = "?|" + dev + "|" + silent + "|-|-|-|-"
		}
		for _, err := range []error{nil, rowNoAnswer} {
			if silent == "" && err != nil {
				continue
			}
			b.Access, b.Who = AccessBox, WhoHeld
			v := NewAllBackups([]*Session{noBackups(dev, err)}, []BoxStatus{b}, 120, oneCell)
			sameLines(t, fmt.Sprintf("link %d", b.Link), rowTexts(v), []string{want})
		}
	})
}

// TestAllBackupsAnswer: on a row not yours y shows no answer, one held from
// before the role went included, and says why, though the box is stopped;
// while whoami has not said, y shows the answer held, as the row does.
func TestAllBackupsAnswer(t *testing.T) {
	t.Parallel()
	const notAsked = "no answer to show: nothing is asked without the viewer role on the box"
	v := View{Screen: ScreenAllBackups}
	for _, c := range []struct {
		name string
		do   func(*Session)
		none string
	}{
		{"a viewer", func(*Session) {}, ""},
		{"whoami not answered", func(s *Session) { s.Me = nil }, ""},
		{"app grants only", func(s *Session) { s.Me.V.Roles = shopViewer("a").Me.V.Roles }, notAsked},
		{"no role", func(s *Session) { s.Me.V.Roles = nil }, notAsked},
		{"no role, stopped", func(s *Session) { s.Me.V.Roles, s.Engine.stopped = nil, SignedOut }, notAsked},
	} {
		s := backupsBox("dev.example.com", 40*time.Second, wellBackups())
		s.BackupsSt.Body = []byte("{}")
		c.do(s)
		if _, _, have := s.Body(v); have != (c.none == "") {
			t.Errorf("%s: an answer to show is %v", c.name, have)
		}
		if got := s.NoAnswer(v); c.none != "" && got != c.none {
			t.Errorf("%s: %q, want %q", c.name, got, c.none)
		}
	}
}

// TestAllBackupsProved: over random answers, each fresh, over 65 s old and
// with its last read failed: healthy with none and no mark, and 0 need a
// look, are said only of a fresh answer with nothing against it; ▲ is drawn
// exactly when the box's own backups screen says not healthy or draws one;
// and LOOK AT names what that screen marks.
func TestAllBackupsProved(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(11, 12))
	in := func(n int) bool { return rng.IntN(n) == 0 }
	names := []string{"api", "blog", "docs", "shop"}
	seen := map[string]int{}
	for n := range 2000 {
		v := wire.Backups{At: rowNow, Healthy: !in(4)}
		if in(8) {
			v.CouldNotTell = "why"
		}
		for _, name := range names[:rng.IntN(len(names))] {
			a := backedUp(name, time.Duration(rng.IntN(300))*time.Minute)
			a.Healthy, a.Fresh = !in(8), !in(8)
			if in(8) {
				a.LastCompleteBackup = nil
			}
			v.Apps = append(v.Apps, a)
		}
		for range rng.IntN(4) {
			l := wire.BackupLine{Level: "info", Text: "of the box"}
			if in(6) {
				l.Level = "warning"
			} else if in(6) {
				l.Level = "problem"
			}
			if in(2) {
				l.App = names[rng.IntN(len(names))]
				l.Text = "of " + l.App
			}
			v.Lines = append(v.Lines, l)
		}
		proof := v.CouldNotTell == "" && v.Healthy && len(v.Apps) > 0
		for _, a := range v.Apps {
			proof = proof && a.Healthy && a.Fresh
		}
		for _, l := range v.Lines {
			proof = proof && l.Level == "info"
		}
		for _, state := range []string{"fresh", "old", "failed"} {
			s := backupsBox("dev.example.com", 40*time.Second, v)
			switch state {
			case "old":
				s.BackupsSt.At = rowNow.Add(-2 * time.Minute)
			case "failed":
				s.BackupsErr = rowNoAnswer
			}
			what := fmt.Sprintf("answer %d, %s: %+v", n, state, v)
			view := allBackups([]*Session{s}, 200)
			row := view.Rows[0]
			mark, word, look := row.Mark.Text(), row.Cells[AllBackupWord].Text(), row.Cells[AllBackupLook].Text()
			good := proof && state == "fresh"
			for _, said := range []struct {
				what     string
				is, want bool
			}{
				{"no mark", mark == "", good},
				{"healthy with none", word == "healthy" && look == "none", good},
				{"none", look == "none", good},
				{"none?", look == "none?", proof && !good},
				{"0 need a look", strings.Contains(view.Summary.Text(), " 0 need a look"), good},
				{"a word with no ?", !strings.HasSuffix(word, "?"), state == "fresh"},
			} {
				if said.is != said.want {
					t.Fatalf("%s: %s is %v: %q, %q", what, said.what, said.is, rowTexts(view), view.Summary.Text())
				}
			}
			bad, marked := ownScreenMarks(s)
			if strings.HasPrefix(mark, "▲") != bad || (row.Own == MarkLook) != bad || strings.HasPrefix(word, "not healthy") != bad {
				t.Fatalf("%s: the box's own screen marks it: %v; the row is %q", what, bad, rowTexts(view))
			}
			if bad && look != marked {
				t.Fatalf("%s: LOOK AT is %q, and the box's own screen marks %q", what, look, marked)
			}
			seen[fmt.Sprintf("%s, good %v, bad %v", state, proof, bad)]++
		}
	}
	if len(seen) != 9 || slices.Min([]int{seen["fresh, good true, bad false"], seen["old, good false, bad true"], seen["failed, good false, bad false"]}) < 100 {
		t.Errorf("the answers were %v", seen)
	}
}

// ownScreenMarks reads the box's own backups screen, its text: whether it
// says not healthy or draws a ▲, and what the marks are on, as LOOK AT is
// to say it.
func ownScreenMarks(s *Session) (bad bool, marked string) {
	box, apps, lines := false, []string{}, false
	for _, l := range s.BackupsView(rowNow) {
		text := l.Text()
		bad = bad || strings.Contains(text, "not healthy, the box says")
		lines = lines || text == "what the box says"
		if !strings.HasPrefix(text, "▲") {
			continue
		}
		bad = true
		words := strings.Fields(text)
		switch {
		case !lines:
			apps = append(apps, words[1])
		case words[len(words)-1] == "box":
			box = true
		default:
			apps = append(apps, words[len(words)-1])
		}
	}
	slices.Sort(apps)
	apps = slices.Compact(apps)
	of := strings.Join(apps, ", ")
	switch {
	case len(apps) == 1:
		of = "1 app: " + of
	case len(apps) > 1:
		of = fmt.Sprintf("%d apps: %s", len(apps), of)
	}
	switch {
	case box && of != "":
		return bad, "the box, " + of
	case box:
		return bad, "the box"
	case of == "":
		return bad, "-"
	}
	return bad, of
}

// listText is the list as a screen draws it: the crumb, the headings, and
// the rows, each mark in two cells.
func listText(v AllView) string {
	out := v.Summary.Text() + "\n"
	row := func(mark string, cell func(int) string) {
		l := pad(mark, 2)
		for c, w := range v.Widths {
			if w > 0 {
				l += " " + pad(cell(c), w)
			}
		}
		out += strings.TrimRight(l, " ") + "\n"
	}
	row("", func(c int) string { return v.Heads[c] })
	for _, r := range v.Rows {
		row(r.Mark.Text(), func(c int) string { return r.Cells[c].Text() })
	}
	return out
}

// TestAllBackupsFrames: the frames of BACKUPS-TAB-SPEC, 1: the crumb, the
// order and the columns.
func TestAllBackupsFrames(t *testing.T) {
	t.Parallel()
	hosts := hostsOf("dev", "prod", "shop", "staging", "old", "legacy")
	six := func(dev, prod, legacy *Session) []*Session {
		return []*Session{dev, prod, shopViewer(hosts[2]), stoppedBox(hosts[3]), silentBox(hosts[4]), legacy}
	}
	box := func(i int, ago time.Duration, v wire.Backups) *Session { return backupsBox(hosts[i], ago, v) }
	images := wellBackups(notHealthy, withApps(backedUp("blog", 42*time.Minute), backedUp("images", 42*time.Minute, unwell), backedUp("shop", 42*time.Minute), backedUp("wiki", 0, neverBacked)))
	behind := func(ago time.Duration) wire.Backups {
		return wellBackups(notHealthy, withApps(backedUp("billing", time.Hour, unwell), backedUp("customer-portal-eu", time.Hour, unwell), backedUp("images", time.Hour, unwell), backedUp("mailer", ago, unwell, notFresh), backedUp("shop", time.Hour)), withLines(backupLine("problem", "")))
	}
	three := wellBackups(withApps(backedUp("ledger", 49*time.Minute), backedUp("notes", 49*time.Minute), backedUp("queue", 49*time.Minute)))
	failed := box(1, time.Minute, images)
	failed.BackupsErr = rowNoAnswer
	for _, c := range []struct {
		name  string
		ss    []*Session
		width int
		want  string
	}{
		{"80", six(box(0, 40*time.Second, wellBackups()), box(1, 40*time.Second, images), noBackups(hosts[5], &Failure{Kind: FailNotFound})), 80, `
6 boxes · 1 needs a look · 3 not known · worst first
   BOX                 BACKUPS     FRESH  OLDEST AGE LOOK AT
▲  prod.example.com    not healthy 3 of 4 never  40s 1 app: images
?  staging.example.com signed out  -      -      -   -
?  old.example.com     no answer   -      -      -   -
?  legacy.example.com  not said    -      -      -   404: ctrl-r asks again
   dev.example.com     healthy     1 of 1 20m    40s none
·  shop.example.com    not yours   -      -      -   for a viewer of the box
`},
		{"120", six(box(0, 0, three), box(1, 0, behind(25*time.Hour)), box(5, 10*time.Second, wellBackups(couldNot("backups are not set up: /etc/motel-backup/repository.env is not there")))), 120, `
6 boxes · 1 needs a look · 3 not known · worst first
   BOX                 BACKUPS        FRESH  OLDEST AGE LOOK AT
▲  prod.example.com    not healthy    4 of 5 25h    0s  the box, 4 apps: billing, customer-portal-eu, images, mailer
?  legacy.example.com  could not tell -      -      10s "backups are not set up: /etc/motel-backup/repository.env is no…
?  staging.example.com signed out     -      -      -   -
?  old.example.com     no answer      -      -      -   -
   dev.example.com     healthy        3 of 3 49m    0s  none
·  shop.example.com    not yours      -      -      -   for a viewer of the box
`},
		{"no app in it", six(box(0, 10*time.Second, wellBackups(withApps(backedUp("ledger", time.Hour), backedUp("notes", 0, neverBacked)))), box(1, 10*time.Second, behind(26*time.Hour)), box(5, 10*time.Second, wellBackups(withApps()))), 80, `
6 boxes · 1 needs a look · 2 not known · worst first
   BOX                 BACKUPS       FRESH  OLDEST AGE LOOK AT
▲  prod.example.com    not healthy   4 of 5 26h    10s the box, 4 apps: billing…
?  staging.example.com signed out    -      -      -   -
?  old.example.com     no answer     -      -      -   -
·  dev.example.com     not all fresh 1 of 2 never  10s -
·  legacy.example.com  no app in it  -      -      10s -
·  shop.example.com    not yours     -      -      -   for a viewer of the box
`},
		{"a warning, and an old row", []*Session{box(0, 40*time.Second, wellBackups(withLines(backupLine("warning", "")))), failed}, 80, `
2 boxes · 1 needs a look · 1 old · worst first
   BOX              BACKUPS      FRESH   OLDEST AGE LOOK AT
▲? prod.example.com not healthy? 3 of 4? never? 1m  1 app: images
·  dev.example.com  healthy      1 of 1  20m    40s 1 warning
`},
	} {
		if got := "\n" + listText(allBackups(c.ss, c.width)); got != c.want {
			t.Errorf("%s:\n%s\nwant\n%s", c.name, got, c.want)
		}
	}
}

// TestAllBackupsCounts: the crumb of named sets of boxes.
func TestAllBackupsCounts(t *testing.T) {
	t.Parallel()
	box := func(do ...func(*wire.Backups)) *Session {
		return backupsBox("dev.example.com", 40*time.Second, wellBackups(do...))
	}
	old := func(s *Session) *Session { s.BackupsErr = rowNoAnswer; return s }
	well, bad, warned := box(), box(notHealthy), box(withLines(backupLine("warning", "")))
	asking := noBackups("dev.example.com", nil)
	for _, c := range []struct {
		name  string
		boxes []*Session
		want  string
	}{
		{"all healthy", []*Session{well, well}, "2 boxes · 0 need a look"},
		{"two of three", []*Session{bad, well, bad}, "3 boxes · 2 need a look"},
		{"one old, healthy", []*Session{well, old(box())}, "2 boxes · 1 old"},
		{"one old, not healthy", []*Session{old(box(notHealthy)), well}, "2 boxes · 1 needs a look · 1 old"},
		{"old and could not tell", []*Session{old(box(couldNot("why"))), bad}, "2 boxes · 1 needs a look · 1 not known · 1 old"},
		{"a warning", []*Session{well, warned}, "2 boxes"},
		{"no app", []*Session{well, box(withApps())}, "2 boxes"},
		{"not all fresh", []*Session{well, box(withApps(backedUp("a", 0, neverBacked)))}, "2 boxes"},
		{"not yours", []*Session{well, shopViewer("shop.example.com")}, "2 boxes"},
		{"asking", []*Session{well, asking}, "2 boxes"},
		{"signed out", []*Session{well, stoppedBox("old.example.com")}, "2 boxes · 1 not known"},
	} {
		if got := allBackups(c.boxes, 120).Summary.Text(); got != c.want+" · worst first" {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	for width, want := range map[int]string{39: "2 boxes · 0 need a look · worst first", 38: "2 boxes · 0 need a look · worst first", 37: "2 boxes · 0 need a look"} {
		if got := allBackups([]*Session{well, well}, width).Summary.Text(); got != want {
			t.Errorf("%d columns: %q, want %q", width, got, want)
		}
	}
}

// TestAllBackupsOrder: by what is known of the box, whatever the ? of an old
// row, then in the run's order.
func TestAllBackupsOrder(t *testing.T) {
	t.Parallel()
	const h = "dev.example.com"
	box := func(do ...func(*wire.Backups)) *Session { return backupsBox(h, 40*time.Second, wellBackups(do...)) }
	worst := func() []*Session {
		noWho := noBackups(h, nil)
		noWho.Me, noWho.MeErr = nil, rowDeclined
		return []*Session{box(notHealthy), box(couldNot("why")), silentBox(h), noWho, noBackups(h, &Failure{Kind: FailNotFound}), noBackups(h, &Failure{Kind: FailForbidden}), noBackups(h, rowDeclined),
			noBackups(h, nil), box(withApps(backedUp("a", 0, neverBacked))), box(withApps()), box(withLines(backupLine("warning", ""))), box(), shopViewer(h)}
	}
	want := []string{"not healthy", "could not tell", "no answer", "not known", "not said", "refused", "not known", "asking…", "not all fresh", "no app in it", "healthy", "healthy", "not yours"}
	n := len(want)
	// The best first, then again with every answer old.
	ss, old := worst(), worst()
	for _, s := range old {
		if s.BackupsSt != nil {
			s.BackupsErr = rowNoAnswer
		}
	}
	slices.Reverse(ss)
	slices.Reverse(old)
	ss = append(ss, old...)
	for i, r := range allBackups(ss, 120).Rows {
		at := n - 1 - i/2 + i%2*n
		if word := strings.TrimSuffix(r.Cells[AllBackupWord].Text(), "?"); r.Thing != (Thing{Box: at}) || word != want[i/2] {
			t.Errorf("row %d is of box %d, %q; want box %d, %q", i, r.Thing.Box, word, at, want[i/2])
		}
	}
}

// TestAllBackupsWidths lays the list at every width from 60 to 120, of
// hosts short, of 40 cells and of 64, with the widest cells: the row fits,
// BACKUPS and the count in LOOK AT are whole, no cell is wider than its
// column, and AGE goes before OLDEST, and OLDEST before FRESH.
func TestAllBackupsWidths(t *testing.T) {
	t.Parallel()
	many := make([]wire.BackupApp, 120)
	for i := range many {
		many[i] = backedUp(fmt.Sprintf("app-%03d", i), 20440*24*time.Hour, unwell)
	}
	for id, long := range map[string]int{"short": 0, "40": 26, "64": 50} {
		for _, link := range []bool{false, true} {
			var ss []*Session
			host := func() string { return strings.Repeat("a", long) + fmt.Sprintf("x%d.example.com", len(ss)) }
			add := func(s *Session) { ss = append(ss, s) }
			whole := []string{"not healthy?", "could not tell", "healthy", "not said", "not yours"}
			add(backupsBox(host(), 2*time.Minute, wellBackups(notHealthy, withApps(many...), withLines(backupLine("problem", "")))))
			add(backupsBox(host(), 0, wellBackups(couldNot(strings.Repeat("why ", 100)))))
			add(backupsBox(host(), 0, wellBackups()))
			add(noBackups(host(), &Failure{Kind: FailNotFound}))
			add(shopViewer(host()))
			if link {
				// The widest BACKUPS there is.
				whole = append(whole, "another key or box")
				s := stoppedBox(host())
				s.Engine.stopped = NotThisKey
				add(s)
			}
			slices.Sort(whole)
			sts := make([]BoxStatus, len(ss))
			for i, s := range ss {
				sts[i] = s.StatusAt(rowNow)
			}
			for w := 60; w <= 120; w++ {
				what := fmt.Sprintf("%s, link %v, at %d", id, link, w)
				v := NewAllBackups(ss, sts, w, oneCell)
				used := 2
				for c, x := range v.Widths {
					if x > 0 {
						used += 1 + x
					}
					if x > 0 && x < len(v.Heads[c]) {
						t.Errorf("%s: %s has %d cells", what, v.Heads[c], x)
					}
				}
				if used > w || v.Widths[AllBackupBox] == 0 || long > 0 && v.Widths[AllBackupBox] < 16 || v.Summary.Width(oneCell) > w-1 {
					t.Errorf("%s: %d cells, the widths %v, the crumb %q", what, used, v.Widths, v.Summary.Text())
				}
				if a, o, f := v.Widths[AllBackupAge] > 0, v.Widths[AllBackupOldest] > 0, v.Widths[AllBackupFresh] > 0; a && !o || o && !f {
					t.Errorf("%s: the widths are %v", what, v.Widths)
				}
				var words, looks []string
				for _, r := range v.Rows {
					words, looks = append(words, r.Cells[AllBackupWord].Text()), append(looks, r.Cells[AllBackupLook].Text())
					for c, l := range r.Cells {
						if l.Width(oneCell) > v.Widths[c] {
							t.Errorf("%s: %s is %q in %d cells", what, v.Heads[c], l.Text(), v.Widths[c])
						}
					}
				}
				slices.Sort(words)
				if !slices.Equal(words, whole) {
					t.Errorf("%s: BACKUPS is %q", what, words)
				}
				if !strings.HasPrefix(looks[0], "the box, 120 apps:") || !link && (!slices.Contains(looks, "404: ctrl-r asks again") || !slices.Contains(looks, "for a viewer of the box")) {
					t.Errorf("%s: LOOK AT is %q", what, looks)
				}
			}
		}
	}
}

// TestAllBackupsGiveWay: which columns go, and what is cut, as the window
// narrows.
func TestAllBackupsGiveWay(t *testing.T) {
	t.Parallel()
	v := wellBackups(notHealthy, withApps(backedUp("customer-portal", time.Hour, unwell), backedUp("images", time.Hour, unwell), backedUp("mailer", time.Hour)), withLines(backupLine("problem", "")))
	for _, c := range []struct {
		hosts []string
		width int
		row   string
	}{
		{hostsOf("dev", "prod"), 90, "▲|dev.example.com|not healthy|3 of 3|1h|40s|the box, 2 apps: customer-portal, images"},
		{hostsOf("dev", "prod"), 73, "▲|dev.example.com|not healthy|3 of 3|1h|40s|the box, 2 apps: custo…"},
		{hostsOf("dev", "prod"), 72, "▲|dev|not healthy|3 of 3|1h|40s|the box, 2 apps: customer-portal,…"},
		{hostsOf("dev", "prod"), 60, "▲|dev|not healthy|3 of 3|1h||the box, 2 apps: customer…"},
		{allLongHosts[:3], 98, "▲|customer-portal-eu-staging.example.com|not healthy|3 of 3|1h|40s|the box, 2 apps: custo…"},
		{allLongHosts[:3], 86, "▲|customer-portal-eu-staging|not healthy|3 of 3|1h|40s|the box, 2 apps: custo…"},
		{allLongHosts[:3], 85, "▲|customer-portal-eu-staging|not healthy|3 of 3|1h||the box, 2 apps: customer…"},
		{allLongHosts[:3], 81, "▲|customer-portal-eu-staging|not healthy|3 of 3|||the box, 2 apps: customer-po…"},
		{allLongHosts[:3], 74, "▲|customer-por…staging|not healthy|3 of 3|||the box, 2 apps: custo…"},
		{allLongHosts[:3], 62, "▲|customer-p…aging|not healthy|3 of 3|||the box, 2 apps: custo…"},
		{allLongHosts[:3], 60, "▲|customer-por…staging|not healthy||||the box, 2 apps: custo…"},
	} {
		var ss []*Session
		for _, h := range c.hosts {
			ss = append(ss, backupsBox(h, 40*time.Second, v))
		}
		if got := rowTexts(allBackups(ss, c.width))[0]; got != c.row {
			t.Errorf("%d columns: %q, want %q", c.width, got, c.row)
		}
	}
}
