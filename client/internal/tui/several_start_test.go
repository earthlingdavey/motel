package tui

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/smallhoursorg/motel/client/internal/tui/demo"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// goid is the calling goroutine's id, as its stack names it.
func goid() string {
	buf := make([]byte, 64)
	buf = buf[:runtime.Stack(buf, false)]
	return string(bytes.Fields(buf)[1])
}

// TestHooksBeforeTheLoops (D's final reading 1, R4): Run gives each
// box its signing hook before it starts any goroutine, a read loop
// among them. A signer reads what it tells once, as it begins, so a
// box whose first signature began before its hook was given would sign
// with no prompt in the title and its engine would count the touch as
// waiting for the box: E's start has no Prime to sign first. Once the
// screen has started, the same reading finds Run's goroutines, so a
// stack whose text no longer matches fails rather than passes.
func TestHooksBeforeTheLoops(t *testing.T) { //nolint:paralleltest // drives the real Run, and reads the stack of every goroutine in the process
	now := t0
	clock := fixedClock{&now}
	var o Options
	given := make(chan string, 6)
	started := make(chan struct{})
	run := make(chan string, 4)
	ofRun := func(id string) int {
		buf := make([]byte, 1<<20)
		buf = buf[:runtime.Stack(buf, true)]
		return len(regexp.MustCompile(`created by \S+/tui\.Run in goroutine `+id+`\n`).FindAll(buf, -1))
	}
	for i, fb := range demo.Boxes(clock.Now, 3) {
		s := &model.Session{Host: fb.Host, Key: demo.Key, Now: clock.Now, Engine: model.NewEngine(t0)}
		hook := func(note func(bool)) {
			if note == nil {
				return
			}
			given <- fmt.Sprintf("%s: %d goroutines of Run's running", fb.Host, ofRun(<-run))
		}
		if i == 0 {
			o = Options{Session: s, Client: fb.Fake, Clock: clock, Screen: tcell.NewSimulationScreen("UTF-8"), Tick: time.Hour, Signing: hook, Started: func() { close(started) }}
			continue
		}
		o.More = append(o.More, Box{Session: s, Client: fb.Fake, Signing: hook})
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		id := goid()
		for range 4 {
			run <- id
		}
		_, err := Run(ctx, o, model.View{Screen: model.ScreenApps})
		done <- err
	}()
	for range 3 {
		select {
		case g := <-given:
			if !strings.HasSuffix(g, ": 0 goroutines of Run's running") {
				t.Error(g)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("a box's signing hook was given nothing in 10 s")
		}
	}
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("the screen did not start in 10 s")
	}
	if n := ofRun(<-run); n == 0 {
		t.Error("with the screen started, no goroutine of Run's found in the stack: the reading no longer matches Go's text")
	}
	cancel()
	if err := <-done; err != nil {
		t.Errorf("Run ended with %v", err)
	}
}

// readmeSeveral is client/README.md's paragraph on a run of several
// boxes: from its lead to the next blank line.
func readmeSeveral(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	const lead = "**Several boxes.**"
	_, after, ok := strings.Cut(string(b), lead)
	if !ok {
		t.Fatalf("the README has no paragraph led %q", lead)
	}
	para, _, _ := strings.Cut(after, "\n\n")
	return lead + para
}

// noMarkNorWidth fails for any digit or any rune of a row mark (spec
// 5.1's cells, and phase 2's: ✖ ▲ ? ⟳ … · and the counts' ‹ ›) in text that, by spec
// 5.5, names keys and rules only: help carries the marks, the state
// words and the widths. Any digit is refused, not a list of forms: a
// width or a count can be written in figures in more ways than a list
// holds.
func noMarkNorWidth(t *testing.T, what, text string) {
	t.Helper()
	if m := regexp.MustCompile(`[✖▲?⟳…·‹›]|\d+`).FindString(text); m != "" {
		t.Errorf("%s holds %q: a mark or a figure, which help carries", what, m)
	}
}

// TestReadmeSeveralBoxes (spec test 32, the README's half; cli's
// TestScreenLongSeveralBoxes holds motel --help's): the README's
// paragraph on a run of several boxes names each binding boxKeys makes
// :box <name>, :all and the stop all, that the run starts there, and the
// keys that pick a row on the three lists, what enter does on each, and the
// tabs where the lists' keys do nothing; and holds no row mark and no width.
func TestReadmeSeveralBoxes(t *testing.T) {
	t.Parallel()
	para := readmeSeveral(t)
	one := strings.Join(strings.Fields(para), " ")
	for _, b := range boxKeys {
		for _, k := range strings.Fields(b.keys) {
			if !strings.Contains(one, "`"+k+"`") {
				t.Errorf("the README's paragraph does not name %q (%s)", k, b.what)
			}
		}
	}
	for _, w := range []string{"`esc` from it, or from the box's stop screen, goes back to the list under `all`, with the cursor on the row `enter` was pressed on", "the footer says `esc to all`", "`:box <name>`", "`:all`", "`all`", "is in front at the start", "`↓` or `↑` puts one on the first row in view", "On the list of boxes `enter` selects the box", "On the list of apps it selects the row's box and opens the app", "On the lists of boxes and of apps `c` gives the command that reads the apps of the box the cursor is on, and `y` what that box said of them", "On the list of alerts they are of that box's alerts, or, where you have app grants only, of the alerts of the row's app", "`P` prints what is shown", "On the list of apps `/` filters by name over every box, and `/!` keeps only the apps with a mark of their own", "it changes no box's filter, no box's changes it", "On the list of alerts it selects the row's box and shows that box's alerts, from the top; where you have app grants only, it opens the alert's app", "That nothing is firing is said only when every box has just said so", "every tab but the first four says to go to one box first", "On the list of backups it selects the row's box and shows that box's backups, from the top", "On the list of backups they are of that box's backups", "A row says `healthy` with `none` to look at, and has no mark, only while the box's answer is fresh and holds nothing against it", "ctrl-r on any of the four asks every box again", "on the list of backups also for its backups where they are yours to view", "`r` there asks every stopped box again, with a token signed afresh for each, so a hardware key is touched once for each", "on those tabs `enter`, `r` and ctrl-r do nothing, nor do `c`, `y` and `P`; any key"} {
		if !strings.Contains(one, w) {
			t.Errorf("the README's paragraph does not name %s", w)
		}
	}
	noMarkNorWidth(t, "the README's paragraph", para)
}
