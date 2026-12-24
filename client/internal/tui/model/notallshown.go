package model

import (
	"math"
	"slices"
	"strconv"
	"strings"
)

// Lack is why a box may have more than its rows in a list of every box's
// apps or alerts show.
type Lack int

// The lacks.
const (
	// LackNone: its rows are all it has, or say themselves that they are
	// old.
	LackNone Lack = iota
	// LackLink: no row, and the box does not answer (BoxStatus.noAnswer).
	LackLink
	// LackNotRead: no read of its list of apps has ended.
	LackNotRead
	// LackNotAllRead: no row, and no read of its alerts has ended, or not
	// each app's.
	LackNotAllRead
	// LackListRefused and LackListFailed: no list of its apps is held, and
	// the last read was answered 403 or 404, or failed.
	LackListRefused
	LackListFailed
	// LackHadNoApp: the last list was empty, and is old.
	LackHadNoApp
	// LackNotWatched: the person has no grant there that shows alerts.
	LackNotWatched
	// LackNoMonitor: the box has no monitor.
	LackNoMonitor
	// LackAlertsNotKnown: no row, and its alerts are not known.
	LackAlertsNotKnown
	// LackHadNoAlert: the last answer held no alert, and is old.
	LackHadNoAlert
	// LackPart: the box holds more alerts than are in, or some apps' are
	// not in.
	LackPart
)

// lackWords is each Lack's words after the box's name.
//
//exhaustive:enforce
var lackWords = map[Lack]string{
	LackNone:           "",
	LackLink:           "", // STATE's in the list of boxes (Lack.words)
	LackNotRead:        "not read yet",
	LackNotAllRead:     "not all read yet",
	LackListRefused:    "list refused",
	LackListFailed:     "list failed",
	LackHadNoApp:       "had no app",
	LackNotWatched:     "not watched",
	LackNoMonitor:      "no monitor",
	LackAlertsNotKnown: "alerts not known",
	LackHadNoAlert:     "had no alert",
	LackPart:           "in part",
}

func (l Lack) words(b BoxStatus) string {
	if l == LackLink {
		return b.state().Text()
	}
	return lackWords[l]
}

// stateLack is the Lack a state gives a box with no row and with some.
// link: with no row, a box that does not answer is LackLink instead.
type stateLack struct {
	link       bool
	none, some Lack
}

func (l stateLack) of(b BoxStatus, rows int) Lack {
	switch {
	case rows > 0:
		return l.some
	case l.link && b.noAnswer():
		return LackLink
	}
	return l.none
}

// lookLacks is each Look's in the list of apps. LookNotKnown's is
// LackListRefused where the last read was refused (appsLack).
//
//exhaustive:enforce
var lookLacks = map[Look]stateLack{
	LookAsking:    {true, LackNotRead, LackNone},
	LookNotKnown:  {true, LackListFailed, LackNone},
	LookNoSummary: {false, LackNone, LackNone},
	LookOld:       {true, LackHadNoApp, LackNone},
	LookKnown:     {false, LackNone, LackNone},
}

// alertsLacks is each Alerts' in the list of alerts. One that fires with
// no row had its rows dropped.
//
//exhaustive:enforce
var alertsLacks = map[Alerts]stateLack{
	AlertsNothingToWatch: {false, LackNotWatched, LackNone},
	AlertsAsking:         {true, LackNotAllRead, LackPart},
	AlertsNotKnown:       {true, LackAlertsNotKnown, LackPart},
	AlertsNoMonitor:      {false, LackNoMonitor, LackNone},
	AlertsQuietMoreOld:   {true, LackPart, LackPart},
	AlertsQuietMore:      {false, LackPart, LackPart},
	AlertsQuiet:          {false, LackNone, LackNone},
	AlertsQuietOld:       {true, LackHadNoAlert, LackNone},
	AlertsFiringOld:      {true, LackPart, LackNone},
	AlertsFiring:         {false, LackPart, LackNone},
}

// appsLack is the Lack of a box with rows rows in the list of apps, before
// any filter. refused: the last read of its list was answered 403 or 404.
func appsLack(b BoxStatus, rows int, refused bool) Lack {
	l := lookLacks[b.Look.Look].of(b, rows)
	if l == LackListFailed && refused {
		return LackListRefused
	}
	return l
}

// alertsLack is the Lack of a box with rows rows in the list of alerts.
// dropped: an alert the watch still counts as firing has no row, its app's
// status having been refused or answered 404 since.
func alertsLack(b BoxStatus, rows int, dropped bool) Lack {
	l := alertsLacks[b.Alerts].of(b, rows)
	if l == LackNone && (b.Firing.More || dropped) {
		return LackPart
	}
	return l
}

// notAllShown is the line above such a list that names each box with a
// Lack and says why, nil where none has one: worst BoxNeed first, then in
// the run's order. It names the first boxes, as many as fit in width, and
// counts the rest. A name is the box's short name, whole where as many are
// named so, else cut to NameMax, and longer where two would read alike and
// as many still fit.
func notAllShown(lacks []Lack, hosts []string, sts []BoxStatus, width int, cells Cells) Line {
	var at []int
	for i, l := range lacks {
		if l != LackNone {
			at = append(at, i)
		}
	}
	if len(at) == 0 {
		return nil
	}
	slices.SortStableFunc(at, func(a, b int) int { return int(sts[a].marked().need) - int(sts[b].marked().need) })
	short := shortNames(hosts)
	apart, cut := ShownNames(short, math.MaxInt), ShownNames(short, NameMax)
	const lead = "not all shown: "
	// Each box named takes a cell at least.
	for n := min(len(at), width); n > 0; n-- {
		for _, name := range []func(string) string{
			func(s string) string { return s },
			func(s string) string { return apart[s] },
			func(s string) string { return cut[s] },
		} {
			var items []string
			for _, i := range at[:n] {
				items = append(items, name(short[i])+" "+lacks[i].words(sts[i]))
			}
			if n < len(at) {
				items = append(items, strconv.Itoa(len(at)-n)+" more")
			}
			if l := (Line{own(lead + strings.Join(items, " · "))}); l.Width(cells) <= width {
				return l
			}
		}
	}
	return Line{own(lead + strconv.Itoa(len(at)) + " boxes")}
}
