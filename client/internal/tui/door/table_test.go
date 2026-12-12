package door

import (
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/smallhoursorg/motel/client/internal/termtext"
)

// TestTableUnderNoRow: a Table with its headings and no row under them,
// drawn, as the screens draw one before each key, takes every key and
// comes back, the selection left where it was, on a row past the
// headings; with a row under them, a move selects it.
func TestTableUnderNoRow(t *testing.T) {
	scr := tcell.NewSimulationScreen("UTF-8")
	if err := scr.Init(); err != nil {
		t.Fatal(err)
	}
	defer scr.Fini()
	scr.SetSize(40, 5)
	for _, k := range []tcell.Key{tcell.KeyDown, tcell.KeyUp, tcell.KeyPgDn, tcell.KeyPgUp, tcell.KeyHome, tcell.KeyEnd, tcell.KeyEnter} {
		tb := Table(tcell.StyleDefault)
		tb.SetRect(0, 0, 40, 5)
		tb.SetCell(0, 0, Head("NAME"))
		tb.SetCell(0, 1, Head("STATE"))
		tb.Select(3, 0)
		tb.Draw(scr)
		back := make(chan struct{})
		go func() {
			defer close(back)
			tb.InputHandler()(tcell.NewEventKey(k, 0, tcell.ModNone), func(tview.Primitive) {})
		}()
		select {
		case <-back:
		case <-time.After(5 * time.Second):
			// The goroutine spins on: the test binary ends it.
			t.Fatalf("%s did not come back in 5 s", tcell.KeyNames[k])
		}
		if row, _ := tb.GetSelection(); row != 3 {
			t.Errorf("%s moved the selection to row %d", tcell.KeyNames[k], row)
		}
		tb.SetCell(1, 0, Cell(termtext.From("blog")))
		tb.InputHandler()(tcell.NewEventKey(tcell.KeyDown, 0, tcell.ModNone), func(tview.Primitive) {})
		if row, _ := tb.GetSelection(); row != 1 {
			t.Errorf("after %s, a row under the headings: down selects row %d", tcell.KeyNames[k], row)
		}
	}
}
