package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/smallhoursorg/motel/client/internal/tui/demo"
	"github.com/smallhoursorg/motel/client/internal/tui/hostile"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// away lets d pass with no key pressed, a second at a time, the reads
// made as they come due, each answer applied with its frame, and one
// frame more at the end. The product draws a frame each second too (the
// clock's tick); those between answers are not drawn here: with the
// clock only going forward such a frame changes nothing but whether a
// bell owed has rung (Ring), so a bell held by its floor rings at the
// next answer's frame or the last, not at the next second, and the
// floor counts from then. Under -race a frame a second for these hours
// was most of the package's time.
func (h *harness) away(d time.Duration) {
	for end := h.now.Add(d); h.now.Before(end); {
		h.now = h.now.Add(time.Second)
		h.pump()
	}
	h.sync()
}

// TestPausedStillWatches: a person away for twenty minutes: past the
// pause the title bar says the alerts are
// still read, an alert that fires then is counted, moves the mark and
// rings the bell, and the key that resumes sees it.
func TestPausedStillWatches(t *testing.T) {
	t.Parallel()
	crit := alertRow("cert_failed", "critical", t0.Add(-time.Hour))
	h, tty := bellTTY(t, true, func(f *demo.Fake) { f.Body("box-alerts.json", boxAlerts(crit)) })
	h.away(model.Idle + 5*time.Minute)
	if _, r := h.s.Title(h.now); r.Text() != "PAUSED (idle 10m), alerts still read: any key resumes" {
		t.Fatalf("the title bar's word: %q", r.Text())
	}
	if m := h.s.Mark(h.now); m.Long.Text() != "✖ 1 firing" {
		t.Errorf("paused, the mark: %q (not old: the alerts are read)", m.Long.Text())
	}
	h.fake.Body("box-alerts.json", boxAlerts(alertRow("disk_low", "warning", h.now), crit))
	h.away(model.PausedWatchEvery + time.Second)
	if n := hostile.BareBELs(tty.Bytes()); n != 1 {
		t.Errorf("paused, an alert arrives: %d bells", n)
	}
	if m := h.s.Mark(h.now); m.Long.Text() != "✖ 2 firing, 1 new" {
		t.Errorf("paused, the mark: %q", m.Long.Text())
	}
	h.away(5 * time.Minute)
	if n := hostile.BareBELs(tty.Bytes()); n != 1 {
		t.Errorf("five minutes on, past the floor: %d bells, want still the one", n)
	}
	if m := h.s.Mark(h.now); m.Long[0].C != model.LoudBad {
		t.Errorf("five minutes on, still away: the mark is not held reversed: %v", m.Long[0].C)
	}
	h.press("x")
	if m := h.s.Mark(h.now); m.Long.Text() != "✖ 2 firing" || m.Long[0].C != model.Bad {
		t.Errorf("after the key that resumes: %q (%v)", m.Long.Text(), m.Long[0].C)
	}
	if _, r := h.s.Title(h.now); strings.HasPrefix(r.Text(), "PAUSED") {
		t.Errorf("after the key the title bar still says %q", r.Text())
	}
}

// TestPausedWatchFails: while paused, the watch's read getting no answer
// is not said as alerts still read: the title bar keeps the plain
// PAUSED word, and the mark says its count is old; once it answers
// again, the word says they are read.
func TestPausedWatchFails(t *testing.T) {
	t.Parallel()
	h := start(t, 100, 30, nil)
	h.away(model.Idle + time.Minute)
	h.fake.Set("box-alerts", fiveHundred())
	h.away(10 * time.Minute)
	if _, r := h.s.Title(h.now); r.Text() != "PAUSED (idle 10m): any key resumes" {
		t.Errorf("paused, the alerts reads failing: the title bar says %q", r.Text())
	}
	if m := h.s.Mark(h.now); !strings.HasSuffix(m.Short.Text(), "?") {
		t.Errorf("the mark says %q", m.Short.Text())
	}
	h.fake.Set("box-alerts", nil)
	h.away(2 * time.Minute)
	if _, r := h.s.Title(h.now); r.Text() != "PAUSED (idle 10m), alerts still read: any key resumes" {
		t.Errorf("answered again: the title bar says %q", r.Text())
	}
}

// TestMeSaysThePause: who am I's token sentence says what is read while
// paused: who you are and the alerts, soon each at most once a minute;
// with no grant here, who you are alone.
func TestMeSaysThePause(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, want string
		setup      func(*demo.Fake)
	}{
		{"a viewer of the box", "only who you are and the alerts are read, soon each at most once a minute, and it is signed for them", nil},
		{"no grant", "only who you are is read, and it is signed for it", func(f *demo.Fake) {
			f.Body("whoami.json", `{"name":"alice@example.com","key":"`+demo.Key.Fingerprint+`","roles":[],"box":"deploy.example.com","version":"v0.7.0","protocol":1}`)
		}},
	} {
		h := start(t, 100, 30, c.setup)
		var me strings.Builder
		for _, l := range h.s.MeView(h.now) {
			me.WriteString(l.Text() + " ")
		}
		if got := strings.Join(strings.Fields(me.String()), " "); !strings.Contains(got, c.want) {
			t.Errorf("%s: who am I says:\n%s", c.name, got)
		}
	}
}

// TestPausedHardwareKeyAsAnyKey: a hardware key is read for through the
// pause as any key is (the owner's decision of 2026-11-21: no case of
// its own): when the token needs signing again the title bar asks for a
// touch, and when none comes the signature fails, every read stops, and
// the person comes back to NOT SIGNED, r signing again; a key resumes
// nothing then.
func TestPausedHardwareKeyAsAnyKey(t *testing.T) {
	t.Parallel()
	h := start(t, 100, 30, nil, func(s *model.Session) { s.Key.Hardware = true })
	h.away(model.Idle + time.Second)
	before := len(h.fake.Calls)
	h.away(2 * time.Minute)
	if len(h.fake.Calls) == before {
		t.Fatal("a hardware key, paused: nothing read")
	}
	if _, r := h.s.Title(h.now); r.Text() != "PAUSED (idle 10m), alerts still read: any key resumes" {
		t.Errorf("paused, a hardware key: %q", r.Text())
	}
	h.on(func() { h.s.Signing, h.s.SigningAt = true, h.now })
	if _, r := h.s.Title(h.now); r.Text() != "TOUCH YOUR KEY to sign" {
		t.Errorf("signing again while paused: %q", r.Text())
	}
	// No touch: the signature fails (the authenticator's own timeout, or
	// the TUI's signer's minute: cli's TestSignWithin), and the client
	// says a key that did not sign as FailNotSigned (client.read's usage
	// failure, which cli's failure maps so: its tests in tui_test.go).
	// Here that failure is given at the read.
	h.on(func() { h.s.Signing = false })
	h.fake.Set("box-alerts", &model.Failure{Kind: model.FailNotSigned, Message: "~/.ssh/id_ed25519_sk.pub did not sign"})
	h.away(model.PausedWatchEvery + time.Second)
	if _, r := h.s.Title(h.now); r.Text() != "NOT SIGNED: r signs again" {
		t.Errorf("no touch: %q", r.Text())
	}
	h.press("x")
	if _, r := h.s.Title(h.now); r.Text() != "NOT SIGNED: r signs again" {
		t.Errorf("a key after it: %q", r.Text())
	}
}

// TestPausedRefusalReleased: a viewer of the box whose alerts are
// refused (a 403) while paused has them read again, with no key, once
// whoami lists the box again: whoami is read through the pause too.
func TestPausedRefusalReleased(t *testing.T) {
	t.Parallel()
	h := start(t, 100, 30, nil)
	h.away(model.Idle + time.Minute)
	h.fake.Set("box-alerts", &model.Failure{Kind: model.FailForbidden, Message: "no"})
	h.away(2 * time.Minute)
	if f := h.s.Firing(h.now); f.Why != model.WasRefused {
		t.Fatalf("refused: %+v", f)
	}
	h.fake.Set("box-alerts", nil)
	h.away(model.MeAlways + time.Minute)
	if f := h.s.Firing(h.now); f.Why != model.Known {
		t.Errorf("the box's grant back, still paused: %+v", f)
	}
}

// TestPausedGrantBack: a viewer of the box whose grant drops out of
// whoami while paused (removed by a push, the key still let in) and
// comes back has the box's alerts watched again with no key: whoami is
// read through the pause whatever the watch. (With no grant left at
// all the box refuses the key, 401, and every read stops until r.)
func TestPausedGrantBack(t *testing.T) {
	t.Parallel()
	h := start(t, 100, 30, nil)
	h.away(model.Idle + time.Minute)
	h.fake.Body("whoami.json", `{"name":"alice@example.com","key":"`+demo.Key.Fingerprint+`","roles":[],"box":"deploy.example.com","version":"v0.7.0","protocol":1}`)
	h.away(model.MeAlways + time.Minute)
	if f := h.s.Firing(h.now); !f.Nothing {
		t.Fatalf("no grant: %+v", f)
	}
	delete(h.fake.Bodies, "whoami.json")
	h.away(model.MeAlways + time.Minute)
	if f := h.s.Firing(h.now); f.Why != model.Known || f.N != 2 || f.Old {
		t.Errorf("the grant back, still paused: %+v", f)
	}
}
