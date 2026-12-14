package model

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/smallhoursorg/motel/client/internal/termtext"
	"github.com/smallhoursorg/motel/liveswap/wire"
)

// The merged lists under all: every box's apps on the apps tab and
// every box's alerts on the alerts tab, each row naming its box. A row
// is made of what a box at the back reads (Engine.Back) and nothing
// more: the apps list with its summaries, and the watch's alerts.

// ListRows is the list's apps as its summaries give them, in its order:
// MarkUnknown and ? for an app the list carries no summary of (a box
// older than summaries), MarkNothing for one it withholds; nil while no
// list is held. Names that cut alike are shown longer (shownNames), up
// to the 32 cells all's lists cut a column to, and a list whose last
// read failed, or from before a wake from sleep, says stale in STATE,
// which no width drops.
func (s *Session) ListRows(now time.Time) []AppRow {
	s.seen(now)
	if s.List == nil {
		return nil
	}
	var list wire.Apps
	if json.Unmarshal(s.List.Body, &list) != nil {
		return nil
	}
	names := make([]string, len(list.Apps))
	for i, a := range list.Apps {
		names[i] = a.Name
	}
	shown := shownNames(names, 32)
	stale := s.ListErr != nil || s.Engine.Woke(Job{Kind: KApps})
	var out []AppRow
	for _, a := range list.Apps {
		r := AppRow{Name: a.Name, Mark: MarkNone}
		for c := range r.Cells {
			r.Cells[c] = termtext.From("-")
		}
		switch sm := a.Summary; {
		case sm == nil && a.Error == "forbidden":
			r.Mark, r.Cells[ColState] = MarkNothing, termtext.From("no access")
		case sm == nil:
			r.Mark, r.Cells[ColState] = MarkUnknown, termtext.From("?")
		default:
			st := wire.Status{Phase: sm.Phase, Running: sm.Running, CurrentVersion: sm.CurrentVersion, Watchdog: &wire.Watchdog{State: sm.Watchdog}}
			if sm.Deploying != "" {
				st.Deploying = &wire.DeployInFlight{Version: sm.Deploying}
			}
			if sm.NewestDeploy != nil {
				st.Deploys = []wire.DeploySummary{*sm.NewestDeploy}
			}
			r.fill(st, s.List.At, now)
		}
		r.Cells[ColName] = termtext.From(shown[a.Name])
		r.Cells[ColAge] = termtext.From(Ago(now.Sub(s.List.At)))
		if stale {
			r.Cells[ColState] = termtext.From(r.Cells[ColState].String() + " · stale")
		}
		out = append(out, r)
	}
	return out
}

// Filter is the / filter's words: a name to hold rows to, and whether
// only marked rows are kept ("!" or "!ok" first).
func Filter(f string) (name string, marked bool) {
	if rest, ok := strings.CutPrefix(f, "!"); ok {
		marked, f = true, strings.TrimPrefix(rest, "ok")
	}
	return strings.TrimSpace(f), marked
}

// The merged alerts' columns, after BOX.
const (
	AColSeverity = iota
	AColAlert
	AColOn
	AColSince
	AColSummary
	NAlertCols
)

// AlertColHeads are the merged alerts' heads, after BOX.
var AlertColHeads = [NAlertCols]string{"SEVERITY", "ALERT", "ON", "SINCE", "SUMMARY"}

// AlertRow is one alert of the merged alerts: Key tells it from the
// box's others across answers (alertKey, then its place among rows
// alike), Name is what it sorts by.
type AlertRow struct {
	Key, Name string
	Mark      Mark
	Cells     [NAlertCols]Line
}

// AlertRows is what the watch read fires or is held on the box, each
// alert a row, in the box's order: its alerts for a viewer of the box,
// each watched app's for a person with app grants alone; nil while the
// watch's count is not known (Firing) or there is nothing to watch.
func (s *Session) AlertRows(now time.Time) []AlertRow {
	if f := s.Firing(now); f.Why != Known || f.Nothing {
		return nil
	}
	var rows []wire.BoxAlert
	for _, n := range s.watched() {
		switch a := s.apps[n]; {
		case n == "" && s.BoxAlertsSt != nil:
			rows = append(rows, s.BoxAlertsSt.V.Alerts...)
		case n != "" && a != nil && a.alerts != nil:
			for _, al := range a.alerts.V.Alerts {
				rows = append(rows, wire.BoxAlert{Alert: al, App: n})
			}
		}
	}
	var out []AlertRow
	seen := map[string]int{}
	for _, a := range rows {
		k := alertKey(a)
		seen[k]++
		m := alertMark(a)
		on := a.App
		if on == "" {
			on = a.Instance
		}
		ago := strings.TrimSuffix(since(a.StartsAt, now), " ago")
		if a.State == "suppressed" {
			ago += " · held"
		}
		out = append(out, AlertRow{Key: k + strconv.Itoa(seen[k]), Name: a.Name, Mark: m, Cells: [NAlertCols]Line{
			{ownC(SeverityWord(a.Severity), m.Class())}, orDash(a.Name), orDash(on), {own(ago)}, orDash(a.Summary),
		}})
	}
	return out
}

// orDash is the box's value v in a cell, or - for none.
func orDash(v string) Line {
	if v == "" {
		return Line{ownC("-", Dim)}
	}
	return Line{boxT(v)}
}

// AlertsInPart is what the watch says of the box's rows on the merged
// alerts when they may not be all that fires there, as the title bar's
// mark says it: an old count (`as of 10m ago`), more held than sent
// (`0+`), no monitor; nil when they are, or not shown (Unshown).
func (s *Session) AlertsInPart(now time.Time) Line {
	if f := s.Firing(now); f.Why == Known && !f.Nothing && (f.Old || f.More || f.Off) {
		return s.Mark(now).Long
	}
	return nil
}

// Unshown is why the box has no rows on tab's merged list under all:
// it cannot be read (state), or its apps or what fires on it are not
// known; nil when its rows are what it holds, none among them.
func (s *Session) Unshown(tab Screen, now time.Time) Line {
	if l, down := s.state(); down {
		return l
	}
	switch f := s.Firing(now); {
	case tab == ScreenApps && s.List == nil:
		return s.BoxSays(tab, now)
	case tab != ScreenAlerts, f.Nothing, f.Why == Known:
		return nil
	case f.Why == NotAsked:
		return Line{own("asking…")}
	}
	return Line{ownC("alerts not known", Warn)}
}
