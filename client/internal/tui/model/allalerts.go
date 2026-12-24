package model

import (
	"slices"
	"strconv"
	"time"

	"github.com/smallhoursorg/motel/liveswap/wire"
)

// The columns of the list of every box's alerts, after its mark.
const (
	AllAlertBox = iota
	AllAlertSeverity
	AllAlertName
	AllAlertOn
	AllAlertSince
	AllAlertSummary
)

var allAlertHeads = []string{"BOX", "SEVERITY", "ALERT", "ON", "SINCE", "SUMMARY"}

// AlertRowState is what is known of an alert in the list of every box's.
type AlertRowState int

// The states of an alert's row.
const (
	// AlertRowKnown: by an answer that is not old.
	AlertRowKnown AlertRowState = iota
	// AlertRowOld: the read it came from is old or its last try failed, or
	// its box's stop screen is up, as it is after r until the box answers.
	AlertRowOld
)

// allAlert is an alert's row with what orders and counts it beside its Own
// mark: held is that nobody is told of it, and start is zero where the box
// gave none.
type allAlert struct {
	AllRow
	state AlertRowState
	held  bool
	start time.Time
}

// order is below 0 where a is listed before b: by the alert's own mark,
// one held after one of info, then the newest start.
func (a allAlert) order(b allAlert) int {
	switch {
	case a.Own != b.Own:
		return int(a.Own) - int(b.Own)
	case a.held && !b.held:
		return 1
	case b.held && !a.held:
		return -1
	}
	return b.start.Compare(a.start)
}

// allAlertRows is the rows of the alerts the watch holds of the box whose
// status is b, uncut, in the box's order. part says that something of the
// box is in none of them: an app's rows are gone while the watch still
// counts one of them as firing, or, beside another app's rows, an app's
// answer is old and gave none, so no ? says it. alertsLack takes the rows'
// number and part. A person with app grants only has a read for each app,
// so a row is as old as the read it came from, whatever b.Firing says of
// them all.
func (s *Session) allAlertRows(box int, b BoxStatus) (rows []allAlert, part bool) {
	at, unsaid := map[string]int{}, false
	for _, n := range s.watched() {
		src := s.watch.srcs[n]
		if src == nil || !src.known {
			continue
		}
		var monitor string
		var alerts []wire.BoxAlert
		switch a := s.apps[n]; {
		case s.watch.mode == WatchBox && s.BoxAlertsSt != nil:
			monitor, alerts = s.BoxAlertsSt.V.Monitor, s.BoxAlertsSt.V.Alerts
		case s.watch.mode == WatchApps && a != nil && a.alerts != nil:
			monitor = a.alerts.V.Monitor
			for _, al := range a.alerts.V.Alerts {
				alerts = append(alerts, wire.BoxAlert{Alert: al, App: n})
			}
		default:
			// The app's status was refused since (readStatus).
			part = part || src.why == Known && src.n > 0
		}
		if monitor != wire.MonitorOn {
			alerts = nil
		}
		st, before := AlertRowKnown, len(rows)
		if b.StopUp || src.why != Known || s.srcOld(n, src, b.Now) {
			st = AlertRowOld
		}
		for _, al := range alerts {
			r := allAlertRow(box, al, st, b.Now)
			if i, two := at[r.Thing.Alert]; !two {
				at[r.Thing.Alert] = len(rows)
				rows = append(rows, r)
			} else if r.order(rows[i]) < 0 {
				rows[i] = r
			}
		}
		unsaid = unsaid || st == AlertRowOld && len(rows) == before
	}
	return rows, part || unsaid && len(rows) > 0
}

func allAlertRow(box int, a wire.BoxAlert, st AlertRowState, now time.Time) allAlert {
	m, held := alertMark(a), a.State == "suppressed"
	severity, name, on, began := SeverityWord(a.Severity), a.Name, a.App, Ago(now.Sub(a.StartsAt))
	if held {
		severity += " · held"
	}
	//exhaustive:enforce
	switch st {
	case AlertRowOld:
		severity += "?"
	case AlertRowKnown:
	}
	if name == "" {
		name = "—"
	}
	switch {
	case on == "" && a.Instance == "":
		on = "—"
	case on == "":
		on = a.Instance
	case a.Instance != "":
		on += " · " + a.Instance
	}
	switch {
	case a.StartsAt.IsZero():
		began = "?"
	case a.StartsAt.Sub(now) >= time.Second:
		began = "ahead"
	}
	return allAlert{AllRow{Thing: Thing{Box: box, App: a.App, Alert: alertKey(a)}, Own: m, Mark: m.drawn(st == AlertRowOld), Cells: []Line{
		AllAlertBox:      nil, // layAll
		AllAlertSeverity: {ownC(severity, m.Class())},
		AllAlertName:     {boxT(name)},
		AllAlertOn:       {boxT(on)},
		AllAlertSince:    {own(began)},
		AllAlertSummary:  {boxT(a.Summary)},
	}}, st, held, a.StartsAt}
}

// NewAllAlerts is the list of the alerts of the boxes ss, whose statuses at
// the frame's time are sts, for a screen width wide as cells measures it.
// While no box's alerts have been read there is no line of the boxes not all
// shown: Empty says it of every box.
func NewAllAlerts(ss []*Session, sts []BoxStatus, width int, cells Cells) AllView {
	v := AllView{Heads: allAlertHeads}
	hosts, lacks, asking, quiet := make([]string, len(ss)), make([]Lack, len(ss)), true, true
	var rows []allAlert
	for i, s := range ss {
		b := sts[i]
		// A box can still be AlertsQuiet, by its last answer, when it does not
		// answer, after r, and while its key is asked for, which hides from
		// the Link that it does not answer.
		a := b.answering()
		hosts[i], quiet = s.Host, quiet && b.Alerts == AlertsQuiet && !b.StopUp && (a == answers || a == pausedRead)
		of, part := s.allAlertRows(i, b)
		lacks[i] = alertsLack(b, len(of), part)
		asking = asking && lacks[i] == LackNotAllRead
		rows = append(rows, of...)
	}
	v.NotAllShown = notAllShown(lacks, hosts, sts, width, cells)
	if len(rows) == 0 {
		switch {
		case asking:
			v.NotAllShown, v.Empty = nil, Line{own("asking every box for its alerts…")}
		case quiet:
			v.Empty = Line{own("nothing is firing that you may see, on any of " + strconv.Itoa(len(ss)) + " boxes")}
		default:
			v.Empty = Line{own("no alert to show")}
		}
		return v
	}
	// The rows are in the run's order, and each box's in its own, which
	// stand between two of one start.
	slices.SortStableFunc(rows, allAlert.order)
	firing, info, held, old := 0, 0, 0, 0
	for _, r := range rows {
		v.Rows = append(v.Rows, r.AllRow)
		switch {
		case r.held:
			held++
		case r.Own == MarkNone:
			info++
		default:
			firing++
		}
		if r.state == AlertRowOld {
			old++
		}
	}
	v.Widths = layAll(v.Rows, v.Heads, allAlertLays(hosts), width-boxMarkW, cells)
	parts := []string{some(len(rows), "alert")}
	for _, c := range []struct {
		n    int
		word string
	}{{firing, "firing"}, {info, "info"}, {held, "held quiet"}, {old, "old"}} {
		if c.n > 0 {
			parts = append(parts, strconv.Itoa(c.n)+" "+c.word)
		}
	}
	v.Summary = allSummary(parts, width-1, cells)
	return v
}

// allAlertLays are the list of alerts' ways: with whole hosts, with short
// names, and with ALERT and ON cut further. SEVERITY and SINCE have no
// step, so are whole.
func allAlertLays(hosts []string) []allLay {
	cols := func(cut Cut, name, on int) []Col {
		return []Col{
			AllAlertBox:      {Floor: boxNameMin, Cut: cut},
			AllAlertSeverity: {},
			AllAlertName:     {Floor: name, Cut: CutMiddle},
			AllAlertOn:       {Floor: on, Cut: CutMiddle},
			AllAlertSince:    {},
			AllAlertSummary:  {Floor: 20},
		}
	}
	steps := []Step{{AllAlertSummary, false}, {AllAlertSummary, true}, {AllAlertOn, false}, {AllAlertName, false}, {AllAlertBox, false}}
	return []allLay{
		{hosts, cols(CutEnd, 12, 12), steps[:1]},
		{shortNames(hosts), cols(CutMiddle, 12, 12), steps},
		{shortNames(hosts), cols(CutMiddle, 8, 7), steps},
	}
}
