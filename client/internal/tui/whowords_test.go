package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/smallhoursorg/motel/client/internal/tui/demo"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// titleRow is the title bar as drawn.
func titleRow(h *harness) string {
	h.sync()
	return strings.SplitN(h.screen(), "\n", 2)[0]
}

// signedOutFirst makes every read of a first run refused, the stop
// screen up before any answer.
func signedOutFirst(f *demo.Fake) {
	f.Set("whoami", &model.Failure{Kind: model.FailSignedOut, Message: "the box refused the key"})
}

// TestWhoWordsDrawn: the title's words for the states B adds, drawn on
// the screen. With nothing held of whoami and no read of it failed,
// whoami requesting… (V1); signed out, then r with nothing read since,
// asking again after the stop… (V7); with whoami refused after r, asked
// again: whoami failed (V7); a first run refused, then r and no answer, slow · never (V27);
// after a wake, stale: before the release and the person (V3), and
// with whoami's read then failing, its age and stale (V2).
func TestWhoWordsDrawn(t *testing.T) {
	// whoami's read cancelled each time: nothing held, nothing failed.
	h := start(t, 80, 24, func(f *demo.Fake) { f.Set("whoami", context.Canceled) })
	if top := titleRow(h); !strings.Contains(top, " │ whoami requesting… ") {
		t.Errorf("whoami not answered yet: %q", top)
	}

	h = start(t, 80, 24, func(f *demo.Fake) {
		f.Set("apps", &model.Failure{Kind: model.FailSignedOut, Message: "the box refused the key"})
	})
	h.fake.Set("apps", nil)
	h.now = h.now.Add(model.RetryEvery)
	h.on(func() { h.s.Retry(h.now) }) // r, nothing read since
	if top := titleRow(h); !strings.Contains(top, " │ alice@example.com") || !strings.HasSuffix(top, " asking again after the stop…") {
		t.Errorf("signed out, then r: %q", top)
	}

	h = start(t, 80, 24, signedOutFirst)
	h.fake.Set("whoami", &model.Failure{Kind: model.FailForbidden, Message: "forbidden"})
	h.now = h.now.Add(model.RetryEvery)
	h.press("r")
	h.pump()
	if top := titleRow(h); !strings.Contains(top, " │ whoami unknown: forbidden ") || !strings.HasSuffix(top, " asked again: whoami failed") {
		t.Errorf("whoami refused after r: %q", top)
	}

	// One read after r, not the two r's key makes: two reads with no
	// answer said slow · never before V27 too.
	h = start(t, 60, 16, signedOutFirst)
	h.fake.Set("whoami", timedOut())
	h.fake.Set("apps", timedOut())
	h.now = h.now.Add(model.RetryEvery)
	h.on(func() {
		h.s.Retry(h.now)
		j, ok, _ := h.s.Engine.Take(h.now)
		if !ok {
			t.Fatal("r made no read due")
		}
		apply, err := h.s.Fetch(context.Background(), h.fake, j)
		apply()
		h.s.Engine.Done(j, h.now, err)
	})
	if top := titleRow(h); !strings.HasSuffix(top, " slow · never") {
		t.Errorf("a first run refused, r, no answer: %q", top)
	}

	h = start(t, 140, 30, nil)
	h.sleep(t)
	h.pumpUnseen()
	if top := titleRow(h); !strings.Contains(top, " │ stale: v0.7.0 · alice@example.com · viewer of the box") {
		t.Errorf("after a wake: %q", top)
	}
	h.fake.Set("whoami", fiveHundred())
	h.now = h.now.Add(15 * time.Second)
	h.on(func() { h.s.Engine.Again(h.now, model.Job{Kind: model.KWhoAmI}) })
	h.pump()
	if top := titleRow(h); !strings.Contains(top, " │ whoami failed; 46s old, stale: alice@example.com · ") {
		t.Errorf("after a wake, whoami failing: %q", top)
	}
}
