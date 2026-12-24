package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/smallhoursorg/motel/client/internal/tui/demo"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// TestWideSummaryShort: the apps crumb's summary wider than the window
// (a filter, 200 apps that each need a look, all of them stale, at 60
// columns: 60 cells) takes a shorter form, its counts whole, read from
// the screen's cells, and nothing is drawn past the window.
func TestWideSummaryShort(t *testing.T) {
	t.Parallel()
	var apps []string
	h := start(t, 60, 16, func(f *demo.Fake) {
		for i := range 200 {
			apps = append(apps, fmt.Sprintf(`{"name":"app-%03d"}`, i))
			f.Set(fmt.Sprintf("app-%03d", i), &model.Failure{Kind: model.FailThis, Message: "no"})
		}
		f.Body("apps.json", `{"apps":[`+strings.Join(apps, ",")+`]}`)
	})
	// Every app's read is set to fail, so none is ever answered: after
	// the walk and ten minutes with none answered, all 200 rows are
	// stale. (A wake through the screen is TestRunNoticesASleep's.)
	h.walk(6*time.Minute, model.Job{})
	h.now = h.now.Add(10 * time.Minute)
	h.press("/", "app", tcell.KeyEnter)
	crumb := frameRows(h).crumb
	if !strings.HasSuffix(crumb.text, " 200 of 200 apps · 200 need a look · 200 stale") || crumb.end > 60 {
		t.Errorf("the crumb is drawn %q, to cell %d", crumb.text, crumb.end)
	}
}
