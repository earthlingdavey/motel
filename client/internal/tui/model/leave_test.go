package model

import (
	"fmt"
	"testing"
	"time"
)

// TestLeaveLaysTheAlertsPlacesAlone: for a person with app grants only,
// a box left with the logs open has its apps' alerts' places laid for
// the cycle they are read in while another is selected, and nothing
// else moved: when each read is due, and the statuses' places, stay as
// they were.
func TestLeaveLaysTheAlertsPlacesAlone(t *testing.T) {
	now := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	e := NewEngine(now)
	apps := make([]string, 40)
	for i := range apps {
		apps[i] = fmt.Sprintf("app-%d", i)
	}
	e.SetWatch(WatchApps, now)
	e.LogsOpen("app-0", now)
	e.SetApps(apps, now)
	for end := now.Add(3 * time.Minute); now.Before(end); {
		e.Touch(now)
		j, ok, wait := e.Take(now)
		if !ok {
			now = now.Add(min(max(wait, 10*time.Millisecond), time.Second))
			continue
		}
		e.Done(j, now, nil)
	}
	before := map[Job]entry{}
	for j, en := range e.jobs {
		before[j] = *en
	}
	e.Selected(false, now)
	moved := 0
	for j, en := range e.jobs {
		if !en.due.Equal(before[j].due) {
			t.Errorf("%v: due %s after the leave, %s before", j, en.due.Sub(now), before[j].due.Sub(now))
		}
		switch {
		case en.phase == before[j].phase:
		case j.Kind == KAlerts:
			moved++
		default:
			t.Errorf("%v: its place is %s after the leave, %s before", j, en.phase, before[j].phase)
		}
	}
	if moved < len(apps)-1 {
		t.Errorf("%d of %d apps' alerts given another place at the leave", moved, len(apps))
	}
}
