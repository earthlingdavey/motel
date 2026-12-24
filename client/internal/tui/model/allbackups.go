package model

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/smallhoursorg/motel/liveswap/wire"
)

// The columns of the list of every box's backups, after its mark.
const (
	AllBackupBox = iota
	AllBackupWord
	AllBackupFresh
	AllBackupOldest
	AllBackupAge
	AllBackupLook
)

var allBackupHeads = []string{"BOX", "BACKUPS", "FRESH", "OLDEST", "AGE", "LOOK AT"}

// backupsState is what is known of a box's backups in the list of every
// box's, in the list's order.
type backupsState int

const (
	// backupsBad: for the answer held the box's own backups screen says not
	// healthy, or draws a ▲.
	backupsBad backupsState = iota
	backupsCannotTell
	// backupsNoLink to backupsAsking: no answer is held, and the box does
	// not answer (BoxStatus.noAnswer), whoami failed, so nothing is asked,
	// or the read was answered 404 or 403, failed, or has not ended.
	backupsNoLink
	backupsNoWho
	backupsNotSaid
	backupsRefused
	backupsFailed
	backupsAsking
	// backupsNotAllFresh to backupsHealthy: the box says healthy. Only
	// backupsHealthy, with nothing against it, is drawn as that.
	backupsNotAllFresh
	backupsNoApp
	backupsWarned
	backupsHealthy
	// backupsNotYours: nothing is asked without a role on the box.
	backupsNotYours
)

// backupsCells is each state's own mark, BACKUPS, and LOOK AT where no
// answer gives it.
//
//exhaustive:enforce
var backupsCells = map[backupsState]struct {
	mark       Mark
	word, look string
}{
	backupsBad:         {MarkLook, "not healthy", ""},
	backupsCannotTell:  {MarkUnknown, "could not tell", ""},
	backupsNoLink:      {MarkUnknown, "", "-"}, // STATE's in the list of boxes
	backupsNoWho:       {MarkUnknown, "not known", "whoami failed"},
	backupsNotSaid:     {MarkUnknown, "not said", "404: ctrl-r asks again"},
	backupsRefused:     {MarkUnknown, "refused", "403: ctrl-r asks again"},
	backupsFailed:      {MarkUnknown, "not known", "the last read failed"},
	backupsAsking:      {MarkNone, "asking…", "-"},
	backupsNotAllFresh: {MarkNothing, "not all fresh", ""},
	backupsNoApp:       {MarkNothing, "no app in it", ""},
	backupsWarned:      {MarkNothing, "healthy", ""},
	backupsHealthy:     {MarkNone, "healthy", ""},
	backupsNotYours:    {MarkNothing, "not yours", "for a viewer of the box"},
}

// backupsState is the box's state, and its LOOK AT.
func (s *Session) backupsState(b BoxStatus) (backupsState, Seg) {
	st, err := backupsAsking, s.BackupsErr
	switch {
	case b.Access == AccessApps || b.Access == AccessNone:
		st = backupsNotYours
	case s.BackupsSt != nil:
		return backupsSaid(s.BackupsSt.V)
	case b.noAnswer():
		st = backupsNoLink
	case b.Who == WhoFailedFirst:
		st = backupsNoWho
	case NotFound(err):
		st = backupsNotSaid
	case Forbidden(err):
		st = backupsRefused
	case err != nil:
		st = backupsFailed
	}
	return st, own(backupsCells[st].look)
}

// backupsSaid is the state of a box by its answer v, and its LOOK AT: what
// the box's own backups screen marks, a count before the names, so that a
// cut keeps it.
func backupsSaid(v wire.Backups) (backupsState, Seg) {
	var marked, apps []string
	warnings, look := 0, "-"
	for _, a := range v.Apps {
		if backupAppMark(a) == MarkLook {
			apps = append(apps, a.Name)
		}
	}
	for _, l := range v.Lines {
		switch {
		case backupLineMark(l) == MarkLook && l.App != "":
			apps = append(apps, l.App)
		case backupLineMark(l) == MarkLook:
			marked = []string{"the box"}
		case l.Level != "info":
			warnings++
		}
	}
	slices.Sort(apps)
	if apps = slices.Compact(apps); len(apps) > 0 {
		marked = append(marked, some(len(apps), "app")+": "+strings.Join(apps, ", "))
	}
	if warnings > 0 {
		look = some(warnings, "warning")
	}
	switch {
	case len(marked) > 0:
		return backupsBad, own(strings.Join(marked, ", "))
	case v.CouldNotTell != "":
		return backupsCannotTell, quoted(v.CouldNotTell)
	case !v.Healthy:
		return backupsBad, own("-")
	case slices.ContainsFunc(v.Apps, func(a wire.BackupApp) bool { return !a.Fresh }):
		return backupsNotAllFresh, own(look)
	case len(v.Apps) == 0:
		return backupsNoApp, own(look)
	case warnings > 0:
		return backupsWarned, own(look)
	}
	return backupsHealthy, own("none")
}

// backupsFresh is FRESH and OLDEST for the answer v, held for since. Its
// times are the box's, so they are aged by the box's clock.
func backupsFresh(v wire.Backups, since time.Duration) (fresh, oldest string) {
	if len(v.Apps) == 0 {
		return "-", "-"
	}
	n, never, now := 0, false, v.At.Add(since)
	first := now
	for i, a := range v.Apps {
		if a.Fresh {
			n++
		}
		if at := a.LastCompleteBackup; at == nil {
			never = true
		} else if i == 0 || at.Before(first) {
			first = *at
		}
	}
	oldest = Ago(now.Sub(first))
	switch {
	case never:
		oldest = "never"
	case first.Sub(now) >= time.Second:
		oldest = "ahead"
	}
	return strconv.Itoa(n) + " of " + strconv.Itoa(len(v.Apps)), oldest
}

type allBackup struct {
	AllRow
	state backupsState
}

// allBackupRow is the row of the box whose status is b, uncut.
func (s *Session) allBackupRow(box int, b BoxStatus) allBackup {
	st, look := s.backupsState(b)
	c, fresh, oldest, age, old := backupsCells[st], "-", "-", "-", false
	switch {
	case st == backupsNoLink:
		c.word = b.state().Text()
	case st != backupsNotYours && s.BackupsSt != nil:
		v, since := s.BackupsSt.V, b.Now.Sub(s.BackupsSt.At)
		old, age = b.StopUp || s.backupsLate || s.heldOld(Job{Kind: KBackups}, AllBackupsEvery, b.Now), Ago(since)
		fresh, oldest = backupsFresh(v, since)
	}
	if old {
		c.word += "?"
		if fresh != "-" {
			fresh, oldest = fresh+"?", oldest+"?"
		}
		if st == backupsHealthy {
			look = own("none?")
		}
	}
	mark := c.mark.drawn(old)
	if st == backupsAsking {
		mark = rowCells[RowAsking](b)
	}
	return allBackup{AllRow{Thing: Thing{Box: box}, Own: c.mark, Mark: mark, Old: old, Cells: []Line{ // BOX: layAll
		AllBackupWord:   {ownC(c.word, c.mark.Class())},
		AllBackupFresh:  {own(fresh)},
		AllBackupOldest: {own(oldest)},
		AllBackupAge:    {own(age)},
		AllBackupLook:   {look},
	}}, st}
}

// NewAllBackups is the list of what the boxes ss, whose statuses at the
// frame's time are sts, say of their backups, for a screen width wide as
// cells measures it. Every box has a row, so there is no line of the boxes
// not all shown, and never no row.
func NewAllBackups(ss []*Session, sts []BoxStatus, width int, cells Cells) AllView {
	v := AllView{Heads: allBackupHeads}
	hosts, rows := make([]string, len(ss)), make([]allBackup, len(ss))
	for i, s := range ss {
		hosts[i], rows[i] = s.Host, s.allBackupRow(i, sts[i])
	}
	slices.SortStableFunc(rows, func(a, b allBackup) int { return int(a.state) - int(b.state) })
	n, old, well := map[Mark]int{}, 0, true
	for _, r := range rows {
		v.Rows = append(v.Rows, r.AllRow)
		well = well && r.state == backupsHealthy && !r.Old
		if n[r.Own]++; r.Old {
			old++
		}
	}
	v.Widths = layAll(v.Rows, v.Heads, allBackupLays(hosts), width-boxMarkW, cells)
	parts := []string{strconv.Itoa(len(rows)) + " boxes"}
	switch need := n[MarkLook]; {
	case need == 1:
		parts = append(parts, "1 needs a look")
	case need > 1 || well:
		parts = append(parts, strconv.Itoa(need)+" need a look")
	}
	if k := n[MarkUnknown]; k > 0 {
		parts = append(parts, strconv.Itoa(k)+" not known")
	}
	if old > 0 {
		parts = append(parts, strconv.Itoa(old)+" old")
	}
	v.Summary = allSummary(parts, width-1, cells)
	return v
}

// allBackupLays are the list of backups' ways: with whole hosts, with short
// names, and with LOOK AT cut below the client's own words there, which
// still holds its count. BACKUPS has no step, so is whole.
func allBackupLays(hosts []string) []allLay {
	cols := func(cut Cut, look int) []Col {
		c := make([]Col, len(allBackupHeads))
		c[AllBackupBox], c[AllBackupLook] = Col{Floor: boxNameMin, Cut: cut}, Col{Floor: look}
		return c
	}
	steps := []Step{{AllBackupLook, false}, {AllBackupAge, true}, {AllBackupOldest, true}, {AllBackupBox, false}, {AllBackupFresh, true}}
	return []allLay{
		{hosts, cols(CutEnd, 23), steps[:1]},
		{shortNames(hosts), cols(CutMiddle, 23), steps},
		{shortNames(hosts), cols(CutMiddle, 20), steps},
	}
}
