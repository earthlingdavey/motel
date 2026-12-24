package model_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/smallhoursorg/motel/client/internal/tui/demo"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// The derivation: for each state of the five types, a session on the
// fixtures, driven through the fake and a clock to where its facts hold,
// and the state StatusAt (or ReadOf) reads from it. The maps are marked
// so that a state added to a type with no fixture fails lint.

// settle makes every read due now, so each answers or fails once.
func settle(s *model.Session, f *demo.Fake, now *time.Time) {
	for range 100 {
		j, ok, _ := s.Engine.Take(*now)
		if !ok {
			return
		}
		end(s, f, j, *now, nil)
	}
}

// failAll makes every read of the fixtures fail with err.
func failAll(f *demo.Fake, err error) {
	for _, k := range []string{"whoami", "apps", "box", "backups", "box-alerts", "box-rules", "box-series"} {
		f.Set(k, err)
	}
	for _, a := range []string{"api", "billing", "blog", "cron-runner", "docs", "hostile", "images", "mailer", "search", "shop", "status-page", "wiki"} {
		f.Set(a, err)
	}
}

// readOf asks j again and makes the reads due until j is read.
func readOf(t *testing.T, s *model.Session, f *demo.Fake, now *time.Time, j model.Job) {
	t.Helper()
	s.Engine.Again(*now, j)
	for range 200 {
		if step(t, s, f, now) == j {
			return
		}
	}
	t.Fatalf("%+v was not read", j)
}

// stepUntil makes reads until ok says the status holds, the status
// read at each.
func stepUntil(t *testing.T, s *model.Session, f *demo.Fake, now *time.Time, ok func(model.BoxStatus) bool) {
	t.Helper()
	for range 200 {
		step(t, s, f, now)
		if ok(s.StatusAt(*now)) {
			return
		}
	}
	t.Fatal("the status never came")
}

// viewer is the fixtures' whoami with roles.
func viewer(roles string) string {
	return `{"name":"alice@example.com","key":"SHA256:SAMPLE0000000000000000000000000000000000000","roles":[` + roles + `],"box":"deploy.example.com","version":"v0.7.0","protocol":1,"token_expires_at":"@9m"}`
}

// stopped is a session settled on the fixtures, then stopped by a
// refusal that stood, and r pressed.
func stoppedThenR(t *testing.T) (*model.Session, *demo.Fake, *time.Time) {
	t.Helper()
	s, f, now := session(t)
	settle(s, f, now)
	f.Set("whoami", fail(model.FailSignedOut))
	readOf(t, s, f, now, model.Job{Kind: model.KWhoAmI})
	if up, stop := s.StopUp(); !up || stop != model.SignedOut {
		t.Fatalf("the stop screen: up %v for %v", up, stop)
	}
	f.Set("whoami", nil)
	*now = now.Add(model.RetryEvery)
	if !s.Retry(*now) {
		t.Fatal("r did not ask")
	}
	return s, f, now
}

type statusCase func(t *testing.T) (*model.Session, time.Time)

//exhaustive:enforce
var linkCases = map[model.Link]statusCase{
	model.LinkTouch: func(t *testing.T) (*model.Session, time.Time) {
		s, _, now := session(t)
		s.Key.Hardware, s.Signing, s.SigningAt = true, true, *now
		return s, *now
	},
	model.LinkSigning: func(t *testing.T) (*model.Session, time.Time) {
		s, _, now := session(t)
		s.Signing, s.SigningAt = true, *now
		return s, now.Add(model.WaitingAfter)
	},
	model.LinkSignedOut: stopBy(model.FailSignedOut),
	model.LinkNotSigned: stopBy(model.FailNotSigned),
	model.LinkBadCert:   stopBy(model.FailCertificate),
	model.LinkOtherKey:  stopBy(model.FailAboutAnother),
	model.LinkSlowed: func(t *testing.T) (*model.Session, time.Time) {
		s, f, now := session(t)
		settle(s, f, now)
		failAll(f, fail(model.FailSlowed))
		step(t, s, f, now)
		return s, *now
	},
	model.LinkUnheardSilent: func(t *testing.T) (*model.Session, time.Time) {
		s, f, now := session(t)
		failAll(f, fail(model.FailNoAnswer))
		misses(t, s, f, now, model.StaleAfter)
		return s, *now
	},
	model.LinkSilent: func(t *testing.T) (*model.Session, time.Time) {
		s, f, now := session(t)
		settle(s, f, now)
		failAll(f, fail(model.FailNoAnswer))
		misses(t, s, f, now, model.StaleAfter)
		return s, *now
	},
	model.LinkUnheard: func(t *testing.T) (*model.Session, time.Time) {
		s, f, now := session(t)
		failAll(f, fail(model.FailNoAnswer))
		step(t, s, f, now)
		return s, *now
	},
	model.LinkSlow: func(t *testing.T) (*model.Session, time.Time) {
		s, f, now := session(t)
		settle(s, f, now)
		failAll(f, fail(model.FailNoAnswer))
		misses(t, s, f, now, 1)
		return s, *now
	},
	model.LinkWaiting: func(t *testing.T) (*model.Session, time.Time) {
		s, f, now := session(t)
		settle(s, f, now)
		next(t, s, now)
		return s, now.Add(model.WaitingAfter)
	},
	model.LinkPaused:      paused(nil),
	model.LinkPausedBlind: paused(fail(model.FailNoAnswer)),
	model.LinkRetrying: func(t *testing.T) (*model.Session, time.Time) {
		s, _, now := stoppedThenR(t)
		return s, *now
	},
	model.LinkBack: func(t *testing.T) (*model.Session, time.Time) {
		s, f, now := session(t)
		settle(s, f, now)
		failAll(f, fail(model.FailNoAnswer))
		misses(t, s, f, now, 1)
		failAll(f, nil)
		stepUntil(t, s, f, now, func(b model.BoxStatus) bool { return b.Link != model.LinkSlow })
		return s, *now
	},
	model.LinkRefusedFirst: func(t *testing.T) (*model.Session, time.Time) {
		s, f, now := session(t)
		failAll(f, fail(model.FailThis))
		step(t, s, f, now)
		return s, *now
	},
	model.LinkRefused: func(t *testing.T) (*model.Session, time.Time) {
		s, f, now := session(t)
		settle(s, f, now)
		failAll(f, fail(model.FailThis))
		readOf(t, s, f, now, appsJob)
		return s, *now
	},
	model.LinkAsking: func(t *testing.T) (*model.Session, time.Time) {
		s, _, now := session(t)
		return s, *now
	},
	model.LinkLive: answered,
}

// answered is a session whose every read has answered once.
func answered(t *testing.T) (*model.Session, time.Time) {
	s, f, now := session(t)
	settle(s, f, now)
	return s, *now
}

// stopBy is a session whose first read was refused with k.
func stopBy(k model.Fail) statusCase {
	return func(t *testing.T) (*model.Session, time.Time) {
		s, f, now := session(t)
		failAll(f, fail(k))
		step(t, s, f, now)
		return s, *now
	}
}

// misses makes reads until n or more in the run have got no answer.
func misses(t *testing.T, s *model.Session, f *demo.Fake, now *time.Time, n int) {
	t.Helper()
	for range 200 {
		step(t, s, f, now)
		if s.Engine.Health(*now).Misses >= n {
			return
		}
	}
	t.Fatalf("never %d reads with no answer", n)
}

// paused is a settled session left with no key past Idle, its watch's
// reads failing with err (none when nil).
func paused(err error) statusCase {
	return func(t *testing.T) (*model.Session, time.Time) {
		s, f, now := session(t)
		settle(s, f, now)
		f.Set("box-alerts", err)
		for until := now.Add(model.Idle + 2*model.PausedWatchEvery); now.Before(until); {
			j, ok, wait := s.Engine.Take(*now)
			if !ok {
				*now = now.Add(max(wait, time.Second))
				continue
			}
			end(s, f, j, *now, nil)
		}
		return s, *now
	}
}

//exhaustive:enforce
var whoCases = map[model.Who]statusCase{
	model.WhoAsking: func(t *testing.T) (*model.Session, time.Time) {
		s, _, now := session(t)
		return s, *now
	},
	model.WhoFailedFirst: func(t *testing.T) (*model.Session, time.Time) {
		s, f, now := session(t)
		f.Set("whoami", fail(model.FailNoAnswer))
		settle(s, f, now)
		return s, *now
	},
	model.WhoHeld: answered,
	model.WhoHeldFailing: func(t *testing.T) (*model.Session, time.Time) {
		s, f, now := session(t)
		settle(s, f, now)
		f.Set("whoami", fail(model.FailNoAnswer))
		readOf(t, s, f, now, model.Job{Kind: model.KWhoAmI})
		return s, *now
	},
	model.WhoOther: stopBy(model.FailAboutAnother),
	model.WhoNone:  stopBy(model.FailSignedOut),
}

//exhaustive:enforce
var accessCases = map[model.Access]statusCase{
	model.AccessUnknown: func(t *testing.T) (*model.Session, time.Time) {
		s, _, now := session(t)
		return s, *now
	},
	model.AccessBox:  withWhoAmI(viewer(`{"role":"viewer","scope":"box"}`)),
	model.AccessApps: withWhoAmI(viewer(`{"role":"viewer","scope":"app:blog"}`)),
	model.AccessNone: withWhoAmI(viewer(``)),
}

// withWhoAmI is a settled session whose whoami answered body.
func withWhoAmI(body string) statusCase {
	return func(t *testing.T) (*model.Session, time.Time) {
		s, f, now := session(t)
		f.Body("whoami.json", body)
		settle(s, f, now)
		return s, *now
	}
}

// withAlerts is a settled session whose box's alerts answered body, at
// age past its reading.
func withAlerts(body string, age time.Duration) statusCase {
	return func(t *testing.T) (*model.Session, time.Time) {
		s, f, now := session(t)
		if body != "" {
			f.Body("box-alerts.json", body)
		}
		settle(s, f, now)
		return s, now.Add(age)
	}
}

// old is an age past the watch's interval and its wait.
const old = time.Minute

//exhaustive:enforce
var alertsCases = map[model.Alerts]statusCase{
	model.AlertsNothingToWatch: withWhoAmI(viewer(``)),
	model.AlertsAsking: func(t *testing.T) (*model.Session, time.Time) {
		s, f, now := session(t)
		step(t, s, f, now)
		return s, *now
	},
	model.AlertsNotKnown: func(t *testing.T) (*model.Session, time.Time) {
		s, f, now := session(t)
		f.Set("box-alerts", fail(model.FailNoAnswer))
		settle(s, f, now)
		return s, *now
	},
	model.AlertsNoMonitor:    withAlerts(`{"monitor":"off","alerts":[],"silences":[]}`, 0),
	model.AlertsQuietMoreOld: withAlerts(alerts(true), old),
	model.AlertsQuietMore:    withAlerts(alerts(true), 0),
	model.AlertsQuiet:        withAlerts(alerts(false), 0),
	model.AlertsQuietOld:     withAlerts(alerts(false), old),
	model.AlertsFiringOld:    withAlerts("", old),
	model.AlertsFiring:       withAlerts("", 0),
}

// readCase is a session and the read whose state is read.
type readCase func(t *testing.T) (*model.Session, time.Time, model.Job)

var (
	appsJob = model.Job{Kind: model.KApps}
	blogJob = model.Job{Kind: model.KStatus, App: "blog"}
)

// failedAfter is a settled session whose read j then failed with err,
// read then or after a sleep (wake).
func failedAfter(j model.Job, key string, err error, age time.Duration) readCase {
	return func(t *testing.T) (*model.Session, time.Time, model.Job) {
		s, f, now := session(t)
		settle(s, f, now)
		readOf(t, s, f, now, j)
		f.Set(key, err)
		readOf(t, s, f, now, j)
		if age == wake {
			return s, slept(s, *now), j
		}
		return s, *now, j
	}
}

// slept is the clock's ticks across a machine's sleep from now.
func slept(s *model.Session, now time.Time) time.Time {
	s.Engine.Tick(now)
	s.Engine.Tick(now.Add(wake))
	return now.Add(wake)
}

// firstFailed is a session whose first read of j failed with err.
func firstFailed(j model.Job, key string, err error, reads int) readCase {
	return func(t *testing.T) (*model.Session, time.Time, model.Job) {
		s, f, now := session(t)
		f.Set(key, err)
		settle(s, f, now)
		for range reads {
			readOf(t, s, f, now, j)
		}
		return s, *now, j
	}
}

// wake is a gap in the clock's ticks past WakeAfter: the machine slept.
const wake = time.Hour

//exhaustive:enforce
var readCases = map[model.Read]readCase{
	model.ReadNotFound:    firstFailed(blogJob, "blog", fail(model.FailNotFound), 1),
	model.ReadRefused:     firstFailed(blogJob, "blog", fail(model.FailForbidden), 1),
	model.ReadFailedStale: firstFailed(blogJob, "blog", fail(model.FailUnusable), model.StaleAfter),
	model.ReadFailedFirst: firstFailed(appsJob, "apps", fail(model.FailNoAnswer), 1),
	model.ReadAsking: func(t *testing.T) (*model.Session, time.Time, model.Job) {
		s, _, now := session(t)
		return s, *now, appsJob
	},
	model.ReadStaleDeclined: failedAfter(appsJob, "apps", fail(model.FailThis), wake),
	model.ReadDeclined:      failedAfter(blogJob, "blog", fail(model.FailThis), 0),
	model.ReadStaleFailing:  failedAfter(appsJob, "apps", fail(model.FailNoAnswer), wake),
	model.ReadFailing:       failedAfter(blogJob, "blog", fail(model.FailNoAnswer), 0),
	model.ReadStale: func(t *testing.T) (*model.Session, time.Time, model.Job) {
		s, now := answered(t)
		return s, slept(s, now), appsJob
	},
	model.ReadFresh: func(t *testing.T) (*model.Session, time.Time, model.Job) {
		s, now := answered(t)
		return s, now, appsJob
	},
}

// TestStatusDerived: each state of Link, Who, Access and Alerts is
// read from a session in which its facts hold, and each Read state of
// the read it is about.
func TestStatusDerived(t *testing.T) {
	t.Parallel()
	for want, c := range linkCases {
		s, now := c(t)
		if got := s.StatusAt(now).Link; got != want {
			t.Errorf("link: got %d, want %d", got, want)
		}
	}
	for want, c := range whoCases {
		s, now := c(t)
		if got := s.StatusAt(now).Who; got != want {
			t.Errorf("who: got %d, want %d", got, want)
		}
	}
	for want, c := range accessCases {
		s, now := c(t)
		if got := s.StatusAt(now).Access; got != want {
			t.Errorf("access: got %d, want %d", got, want)
		}
	}
	for want, c := range alertsCases {
		s, now := c(t)
		if got := s.StatusAt(now).Alerts; got != want {
			t.Errorf("alerts: got %d, want %d", got, want)
		}
	}
	for want, c := range readCases {
		s, now, j := c(t)
		if got := s.ReadOf(j, now).State; got != want {
			t.Errorf("read %+v: got %d, want %d", j, got, want)
		}
	}
}

// TestLinkPrecedence: where the facts of two links hold at once, the
// one earlier in Link's order is read. (A 429's wait and a run of no
// answer never hold at once: the 429 ends the run, and no read is made
// during its wait.)
func TestLinkPrecedence(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		want model.Link
		set  statusCase
	}{
		{"a touch over a stop", model.LinkTouch, func(t *testing.T) (*model.Session, time.Time) {
			s, now := stopBy(model.FailSignedOut)(t)
			s.Key.Hardware, s.Signing = true, true
			return s, now
		}},
		{"a stop over no answer", model.LinkSignedOut, func(t *testing.T) (*model.Session, time.Time) {
			s, f, now := session(t)
			settle(s, f, now)
			failAll(f, fail(model.FailNoAnswer))
			misses(t, s, f, now, 1)
			failAll(f, fail(model.FailSignedOut))
			step(t, s, f, now)
			return s, *now
		}},
		{"a stop over the stop screen up", model.LinkSignedOut, stopBy(model.FailSignedOut)},
		{"unheard over silent", model.LinkUnheardSilent, linkCases[model.LinkUnheardSilent]},
		{"no answer over a wait", model.LinkSlow, func(t *testing.T) (*model.Session, time.Time) {
			s, f, now := session(t)
			settle(s, f, now)
			failAll(f, fail(model.FailNoAnswer))
			misses(t, s, f, now, 1)
			next(t, s, now)
			return s, now.Add(model.WaitingAfter)
		}},
		{"the stop screen up over a refusal", model.LinkRetrying, func(t *testing.T) (*model.Session, time.Time) {
			s, f, now := stoppedThenR(t)
			f.Set("whoami", fail(model.FailForbidden))
			step(t, s, f, now)
			return s, *now
		}},
		{"a refusal over asking", model.LinkRefusedFirst, func(t *testing.T) (*model.Session, time.Time) {
			return linkCases[model.LinkRefusedFirst](t)
		}},
	} {
		s, now := c.set(t)
		if got := s.StatusAt(now).Link; got != c.want {
			t.Errorf("%s: got %d, want %d", c.name, got, c.want)
		}
	}
}

// TestRetryingWords: after r the title's word says what the stop
// screen still up waits for: whoami's answer, or that it failed since
// r; and an r that does not ask records nothing.
func TestRetryingWords(t *testing.T) {
	t.Parallel()
	word := func(s *model.Session, now time.Time) string {
		_, r := s.Title(now)
		return r.Text()
	}
	s, f, now := stoppedThenR(t)
	if got := word(s, *now); got != "asking again after the stop…" {
		t.Errorf("after r: %q", got)
	}
	f.Set("whoami", fail(model.FailForbidden))
	readOf(t, s, f, now, model.Job{Kind: model.KWhoAmI})
	if b := s.StatusAt(*now); b.Link != model.LinkRetrying || word(s, *now) != "asked again: whoami failed" {
		t.Errorf("whoami 403 after r: link %d, %q", b.Link, word(s, *now))
	}
	if s.Retry(*now) {
		t.Fatal("r with no stop asked")
	}
	if got := word(s, *now); got != "asked again: whoami failed" {
		t.Errorf("an r that did not ask: %q", got)
	}
	f.Set("whoami", nil)
	readOf(t, s, f, now, model.Job{Kind: model.KWhoAmI})
	if b := s.StatusAt(*now); b.StopUp || b.Link == model.LinkRetrying {
		t.Errorf("whoami answered after r: the stop screen up %v, link %d", b.StopUp, b.Link)
	}

	// A first run's refusal, then r: whoami has never answered.
	s, f, now = session(t)
	f.Set("whoami", fail(model.FailSignedOut))
	step(t, s, f, now)
	f.Set("whoami", nil)
	if !s.Retry(*now) {
		t.Fatal("r did not ask")
	}
	if got := word(s, *now); got != "asking again after the stop…" {
		t.Errorf("a first run's refusal, then r: %q", got)
	}
}

// TestStopUpWithoutApply: a stop the engine recorded whose answer was
// never applied (the TUI's drive drops an apply the frame has moved
// past) puts the stop screen up all the same.
func TestStopUpWithoutApply(t *testing.T) {
	t.Parallel()
	s, f, now := session(t)
	settle(s, f, now)
	f.Set("apps", fail(model.FailSignedOut))
	s.Engine.Again(*now, appsJob)
	j := next(t, s, now)
	for ; j != appsJob; j = next(t, s, now) {
		end(s, f, j, *now, nil)
	}
	_, err := s.Fetch(context.Background(), f, j)
	s.Engine.Done(j, *now, err)
	if b := s.StatusAt(*now); !b.StopUp || b.LastStop != model.SignedOut || b.Link != model.LinkSignedOut {
		t.Errorf("the stop unapplied: up %v for %v, link %d", b.StopUp, b.LastStop, b.Link)
	}
}

// TestUnheardThenSlowed: a 429 is the box's answer, so silence after
// it is not unheard: the word is slow, with no answer to age.
func TestUnheardThenSlowed(t *testing.T) {
	t.Parallel()
	s, f, now := session(t)
	failAll(f, fail(model.FailSlowed))
	step(t, s, f, now)
	failAll(f, fail(model.FailNoAnswer))
	*now = now.Add(time.Minute)
	misses(t, s, f, now, 1)
	b := s.StatusAt(*now)
	if _, r := s.Title(*now); b.Link != model.LinkSlow || !strings.HasPrefix(r.Text(), "slow · never") {
		t.Errorf("silence after a 429: link %d, %q", b.Link, r.Text())
	}
}

// TestHeldUnderAStop: whoami's answer held, its newest read failed,
// then a stop: who is held, not failing, and not stale, so the release
// stays after the host.
func TestHeldUnderAStop(t *testing.T) {
	t.Parallel()
	s, f, now := session(t)
	settle(s, f, now)
	f.Set("whoami", fail(model.FailNoAnswer))
	readOf(t, s, f, now, model.Job{Kind: model.KWhoAmI})
	f.Set("apps", fail(model.FailSignedOut))
	readOf(t, s, f, now, appsJob)
	b := s.StatusAt(*now)
	left, _ := s.Title(*now)
	if b.Who != model.WhoHeld || b.Me.Stale() || !strings.Contains(left.Text(), "deploy.example.com · v0.7.0 │ ") {
		t.Errorf("held under a stop: who %d, stale %v, %q", b.Who, b.Me.Stale(), left.Text())
	}
}

// TestReadUnderAStop: a held status whose read was then stopped by a
// 401 is failing, not declined; a 409 after it is declined.
func TestReadUnderAStop(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		err  error
		want model.Read
	}{{fail(model.FailSignedOut), model.ReadFailing}, {fail(model.FailThis), model.ReadDeclined}} {
		s, now, j := failedAfter(blogJob, "blog", c.err, 0)(t)
		if got := s.ReadOf(j, now).State; got != c.want {
			t.Errorf("%v after a held status: %d, want %d", c.err, got, c.want)
		}
	}
}

// TestUnheardEndsAtR: a read with no answer, then a refusal that
// stood, then r: r is a new start, so the title says it asks again,
// not that the box is slow; a read after r with no answer says it.
func TestUnheardEndsAtR(t *testing.T) {
	t.Parallel()
	s, f, now := session(t)
	failAll(f, fail(model.FailNoAnswer))
	step(t, s, f, now)
	failAll(f, fail(model.FailSignedOut))
	step(t, s, f, now)
	if l := s.StatusAt(*now).Link; l != model.LinkSignedOut {
		t.Fatalf("the stop: link %d", l)
	}
	failAll(f, fail(model.FailNoAnswer))
	*now = now.Add(model.RetryEvery)
	if !s.Retry(*now) {
		t.Fatal("r did not ask")
	}
	if l := s.StatusAt(*now).Link; l != model.LinkRetrying {
		t.Errorf("after r: link %d, want %d (asking again)", l, model.LinkRetrying)
	}
	step(t, s, f, now)
	if l := s.StatusAt(*now).Link; l != model.LinkUnheard {
		t.Errorf("a read with no answer after r: link %d, want %d", l, model.LinkUnheard)
	}
}

// markForms is each state's mark in its four forms, long to glyph, for
// three alerts firing, one new, a critical the worst, counted 10m ago.
//
//exhaustive:enforce
var markForms = map[model.Alerts][4]string{
	model.AlertsNothingToWatch: {},
	model.AlertsAsking:         {"alerts…", "alerts…", "…", "…"},
	model.AlertsNotKnown:       {"alerts not known", "alerts ?", "?", "?"},
	model.AlertsNoMonitor:      {"no monitor", "", "", ""},
	model.AlertsQuietMoreOld:   {"0+ firing as of 10m ago", "0+?", "0+?", "?"},
	model.AlertsQuietMore:      {"0+ firing", "0+", "0+", "?"},
	model.AlertsQuiet:          {},
	model.AlertsQuietOld:       {"0 firing as of 10m ago", "0?", "0?", "?"},
	model.AlertsFiringOld:      {"✖ 3 firing, 1 new as of 10m ago", "✖ 3?", "✖3?", "✖?"},
	model.AlertsFiring:         {"✖ 3 firing, 1 new", "✖ 3", "✖3", "✖"},
}

// TestMarkFormsEveryState: the mark's words, every form of every
// state, as the title and the tab row draw them.
func TestMarkFormsEveryState(t *testing.T) {
	t.Parallel()
	for st, want := range markForms {
		f := model.Firing{Why: model.Known, N: 3, New: 1, Worst: model.MarkBroken, At: t0.Add(-10 * time.Minute)}
		m := model.BoxStatus{Alerts: st, Firing: f, Now: t0}.Mark()
		if got := [4]string{m.Long.Text(), m.Short.Text(), m.Tiny.Text(), m.Glyph.Text()}; got != want {
			t.Errorf("alerts %d: %q, want %q", st, got, want)
		}
	}
}

// TestStopScreenWaitsForWhoAmI: after an answer about another key and
// r, the stop screen stays up while whoami has not answered about this
// key, though other reads answer and no stop's failure stands: the box
// has not said who you are, so none of its answers is shown as yours.
func TestStopScreenWaitsForWhoAmI(t *testing.T) {
	t.Parallel()
	s, f, now := session(t)
	settle(s, f, now)
	f.Body("whoami.json", `{"name":"mallory@example.com","key":"SHA256:OTHER00000000000000000000000000000000000000","roles":[],"box":"deploy.example.com","version":"v0.7.0","protocol":1,"token_expires_at":"@9m"}`)
	*now = now.Add(model.AgainAfter)
	readOf(t, s, f, now, model.Job{Kind: model.KWhoAmI})
	if up, stop := s.StopUp(); !up || stop != model.NotThisKey {
		t.Fatalf("another key: the stop screen up %v for %v", up, stop)
	}
	f.Body("whoami.json", viewer(`{"role":"viewer","scope":"box"}`))
	f.Set("whoami", fail(model.FailForbidden))
	*now = now.Add(model.RetryEvery)
	if !s.Retry(*now) {
		t.Fatal("r did not ask")
	}
	readOf(t, s, f, now, model.Job{Kind: model.KWhoAmI})
	readOf(t, s, f, now, appsJob)
	if b := s.StatusAt(*now); !b.StopUp || b.Link != model.LinkRetrying || s.Me != nil {
		t.Errorf("whoami refused, the list answered: the stop screen up %v, link %d, whoami held %v", b.StopUp, b.Link, s.Me != nil)
	}
}

// TestFailingWhoAmIKeepsTheTabs: a viewer of the box whose newest
// whoami read failed keeps the box's tabs: what is held still says so.
func TestFailingWhoAmIKeepsTheTabs(t *testing.T) {
	t.Parallel()
	s, f, now := session(t)
	settle(s, f, now)
	f.Set("whoami", fail(model.FailNoAnswer))
	readOf(t, s, f, now, model.Job{Kind: model.KWhoAmI})
	if b := s.StatusAt(*now); b.Who != model.WhoHeldFailing || b.Access != model.AccessBox || !model.BoxTabs(b.Access) {
		t.Errorf("whoami failing: who %d, access %d", b.Who, b.Access)
	}
}
