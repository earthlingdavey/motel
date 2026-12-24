package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/smallhoursorg/motel/client/internal/tui/door"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// inFlight takes b's next read off its engine, as drive does, and
// returns it with the context it is read in.
func (h *several) inFlight(b *box) (model.Job, context.Context) {
	h.t.Helper()
	for range 120 {
		if j, ok, _ := b.S.Engine.Take(h.now); ok {
			ctx, cancel := context.WithCancel(context.Background())
			h.t.Cleanup(cancel)
			b.S.Engine.Started(cancel)
			return j, ctx
		}
		h.now = h.now.Add(time.Second)
	}
	h.t.Fatalf("%s's engine gave no read in 2 minutes", b.S.Host)
	return model.Job{}, nil
}

// title is the title bar as drawn.
func (h *several) title() string { return strings.Split(h.screen(), "\n")[0] }

// TestMoveCutsNoSignature (spec T6, T7), on the sample boxes, prod
// selected, its token being signed with a hardware key for a read in
// flight, and a third box's read waiting its turn (its engine told, as
// cli's oneAtATime tells it). A move, → or ←, leaves the read prod
// signs for alive, the prompt naming prod and prod's Link LinkTouch,
// under all too. Moves while the third box waits, 10 s in all, change
// nothing of it: its read alive, its Link LinkLive, not waited for, its
// session not told. Once prod's signature ends and its read answers, no
// prompt names prod, its Link is its own, and the title's right side is
// the selected box's own. The third box then signs, and the prompt
// names it.
func TestMoveCutsNoSignature(t *testing.T) {
	t.Parallel()
	for _, key := range []tcell.Key{tcell.KeyRight, tcell.KeyLeft} {
		name := map[tcell.Key]string{tcell.KeyRight: "→", tcell.KeyLeft: "←"}[key]
		h := startBoxes(t, 100, 30, 3, nil)
		h.press()
		h.press(tcell.KeyRight)
		by := 1
		if key == tcell.KeyLeft {
			by = 2
		}
		signer, arrived, waiter := h.box(1), h.box((1+by)%3), h.box((1+2*by)%3)
		h.loop(func() { signer.S.Key.Hardware, waiter.S.Key.Hardware = true, true })
		js, sctx := h.inFlight(signer)
		signs := h.u.signs(signer, h.clock)
		signs(true)
		jw, wctx := h.inFlight(waiter)
		waiter.S.Engine.Signing(true, h.now)
		h.sync()
		const prompt = "TOUCH YOUR KEY to sign for prod"
		if l := h.title(); !strings.HasSuffix(l, prompt) {
			t.Fatalf("%s, prod selected and signing: the title is %q", name, l)
		}
		// nil is all, between the last box and the first.
		for i, at := range []*box{arrived, nil, waiter, signer, arrived} {
			// Past WaitingAfter in all, so a wait counted as the box's shows.
			h.now = h.now.Add(2 * time.Second)
			h.press(key)
			var sl, wl model.Link
			var ws bool
			var waited time.Duration
			h.loop(func() { sl, wl, ws, waited = signer.st.Link, waiter.st.Link, waiter.S.Signing, waiter.st.Waiting })
			switch l := h.title(); {
			case h.u.front() != at:
				t.Fatalf("%s, move %d: box %d selected", name, i+1, h.at())
			case sctx.Err() != nil:
				t.Errorf("%s, move %d: the read prod signs for was cancelled", name, i+1)
			case wctx.Err() != nil:
				t.Errorf("%s, move %d: the read waiting its turn was cancelled", name, i+1)
			case !strings.HasSuffix(l, prompt):
				t.Errorf("%s, move %d: the title is %q, want the prompt naming prod", name, i+1, l)
			case sl != model.LinkTouch:
				t.Errorf("%s, move %d: prod's Link is %v, want LinkTouch", name, i+1, sl)
			case wl != model.LinkLive || ws || waited != 0:
				t.Errorf("%s, move %d: the box waiting its turn is %v, its session signing %v, waited for %v; want LinkLive, not signing, not waited for", name, i+1, wl, ws, waited)
			}
		}
		h.now = h.now.Add(time.Second)
		signs(false)
		h.answer(signer, js, sctx)
		var sl model.Link
		var own string
		h.loop(func() {
			sl = signer.st.Link
			_, r := arrived.S.TitleFit(arrived.st, nil, h.u.w, door.Width)
			own = r.Text()
		})
		if l := h.title(); strings.Contains(l, "TOUCH YOUR KEY") || !strings.HasSuffix(l, own) || sl != model.LinkLive {
			t.Errorf("%s, prod's signature ended: the title is %q, want it to end in the selected box's own %q; prod's Link %v, want LinkLive", name, l, own, sl)
		}
		waiter.S.Engine.Signing(false, h.now)
		wsigns := h.u.signs(waiter, h.clock)
		wsigns(true)
		if l, want := h.title(), "TOUCH YOUR KEY to sign for "+strings.TrimSuffix(waiter.S.Host, ".example.com"); !strings.HasSuffix(l, want) {
			t.Errorf("%s, the third box's turn: the title is %q, want it to end in %q", name, l, want)
		}
		wsigns(false)
		h.answer(waiter, jw, wctx)
		if l := h.title(); strings.Contains(l, "TOUCH YOUR KEY") {
			t.Errorf("%s, every signature ended: the title is %q", name, l)
		}
	}
}

// TestPromptOverAStop (spec 5.2): with staging selected, its stop
// screen up for a refused key, the title's right side is the prompt
// while prod's token is being signed, and staging's own once it is
// signed.
func TestPromptOverAStop(t *testing.T) {
	t.Parallel()
	h := startBoxes(t, 80, 24, 4, nil)
	h.press()
	for range 3 {
		h.press(tcell.KeyRight)
	}
	prod, staging := h.box(1), h.box(3)
	var stop bool
	var own string
	h.loop(func() {
		prod.S.Key.Hardware = true
		stop = staging.st.StopUp
		_, r := staging.S.TitleFit(staging.st, nil, h.u.w, door.Width)
		own = r.Text()
	})
	if h.u.front() != staging || !stop || !strings.HasPrefix(own, "SIGNED OUT") {
		t.Fatalf("staging selected %v, its stop up %v, its own right side %q", h.u.front() == staging, stop, own)
	}
	js, sctx := h.inFlight(prod)
	signs := h.u.signs(prod, h.clock)
	signs(true)
	if l := h.title(); !strings.HasSuffix(l, "TOUCH YOUR KEY to sign for prod") {
		t.Errorf("prod's token being signed: the title is %q, want the prompt naming prod", l)
	}
	signs(false)
	h.answer(prod, js, sctx)
	if l := h.title(); !strings.HasSuffix(l, own) {
		t.Errorf("prod's token signed: the title is %q, want staging's own %q", l, own)
	}
}
