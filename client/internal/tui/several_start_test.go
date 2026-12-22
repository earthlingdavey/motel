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
func TestHooksBeforeTheLoops(t *testing.T) {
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

// noMarkNorWidth fails for a row mark (spec 5.1's cells: ✖ or ▲
// anywhere; ?, … or · after a name, a backtick or a quote; the counts'
// ‹+2 and +3›) or a width (60x16, 60 columns, a 60-column window) in
// text that, by spec 5.5, names keys and rules only: help carries the
// marks, the state words and the widths.
func noMarkNorWidth(t *testing.T, what, text string) {
	t.Helper()
	one := strings.Join(strings.Fields(text), " ")
	for _, re := range []string{`[✖▲]`, `\w\]? (\?|…|·)`, "[`'\"‘’“”](\\?|…|·)", `‹\+\d`, `\+\d+›`, `\b\d{2,3}x\d{2}\b`, `\b\d{2,3}[- ](columns?|cells?|rows?)\b`} {
		if m := regexp.MustCompile(re).FindString(one); m != "" {
			t.Errorf("%s holds %q: a mark or a width, which help carries", what, m)
		}
	}
}

// TestReadmeSeveralBoxes (spec test 32, the README's half; cli's
// TestScreenLongSeveralBoxes holds motel --help's): the README's
// paragraph on a run of several boxes names each binding boxKeys makes
// and :box <name>, and holds no row mark and no width.
func TestReadmeSeveralBoxes(t *testing.T) {
	para := readmeSeveral(t)
	one := strings.Join(strings.Fields(para), " ")
	for _, b := range boxKeys {
		for _, k := range strings.Fields(b.keys) {
			if !strings.Contains(one, "`"+k+"`") {
				t.Errorf("the README's paragraph does not name %q (%s)", k, b.what)
			}
		}
	}
	if !strings.Contains(one, "`:box <name>`") {
		t.Error("the README's paragraph does not name :box <name>")
	}
	noMarkNorWidth(t, "the README's paragraph", para)
}
