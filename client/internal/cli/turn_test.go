package cli

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/smallhoursorg/motel/client/internal/client"
	"github.com/smallhoursorg/motel/client/internal/sshkey"
	"github.com/smallhoursorg/motel/client/internal/tui/demo"
	"github.com/smallhoursorg/motel/client/internal/tui/model"
)

// signedIn is a signature begun in handSigner: whose, its deadline,
// and what ends it.
type signedIn struct {
	box      string
	deadline time.Time
	end      chan error
}

// errWaitCtx, sent to end a signature in handSigner, has it wait for its
// context: cut by the test, or out of its minute.
var errWaitCtx = errors.New("wait out the context")

// handSigner is the key: each signature waits for the test's word, nil
// to sign, errWaitCtx to wait for its context, any other error to fail.
// Before the word it does not watch its context, so no signature ends
// by a timer before the test asks.
type handSigner struct {
	entered chan signedIn
	mu      sync.Mutex
	in      int
	most    int
}

func (h *handSigner) Sign(ctx context.Context, k sshkey.Key, ns string, m []byte) ([]byte, error) {
	h.mu.Lock()
	h.in++
	h.most = max(h.most, h.in)
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		h.in--
		h.mu.Unlock()
	}()
	dl, _ := ctx.Deadline()
	e := signedIn{k.Shown, dl, make(chan error, 1)}
	h.entered <- e
	switch err := <-e.end; {
	case err == nil:
		return (&fixedSigner{}).Sign(ctx, k, ns, m)
	case errors.Is(err, errWaitCtx):
		<-ctx.Done()
		return nil, ctx.Err()
	default:
		return nil, err
	}
}

// The ends a box's signature is given in TestBoxesSignOneAtATime.
const (
	fateSigned      = "signs"
	fateFailed      = "fails"
	fateMinute      = "ends at its minute"
	fateCutSigning  = "is cut while it signs"
	fateCutWaiting  = "is cut while it waits its turn"
	fateSignedAgain = "signs, last"
)

// TestBoxesSignOneAtATime: one, two, three and six boxes, sharing a
// turn, ask for a token at once, through PersonToken, the TUI's signer
// and a key the test answers by hand. Never two are inside the key's
// Sign. Each signature's minute starts at its turn. A signature that
// signs, fails, ends at its minute or is cut while it signs passes the
// turn, the last one too; a box whose read ends while it waits leaves
// at once, with nothing asked of the key. No sleep, and no order rests
// on real time: every order the test claims is one it waits for, and
// the signature whose minute is 1 ms ends only on the test's word.
func TestBoxesSignOneAtATime(t *testing.T) {
	pk, err := sshkey.ParsePublic("ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIMuTYJV40qpZ7rH7T4/BJP6ERoj5JgqFQwHIEBTe5wrn") // gitleaks:allow — made up for this test
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{1, 2, 3, 6} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			fates := []string{fateSigned, fateFailed, fateMinute, fateCutSigning, fateCutWaiting, fateSignedAgain}
			key := &handSigner{entered: make(chan signedIn)}
			turn := make(chan struct{}, 1)
			// told carries a box's index each time its engine is told it
			// waits its turn or has it: twice for a box that waited.
			told := make(chan int, 2*n)
			type result struct {
				header string
				err    error
			}
			within, cancel, results, waits := map[string]time.Duration{}, make([]context.CancelFunc, n), make([]chan result, n), make([]int, n)
			byHost := map[string]int{}
			start := time.Now()
			for i := range n {
				host := fmt.Sprintf("box%d.example.com", i)
				byHost[host] = i
				within[host] = signWithin
				if fates[i] == fateMinute {
					within[host] = time.Millisecond
				}
				s := &model.Session{Engine: model.NewEngine(time.Now())}
				p := &client.PersonToken{Key: sshkey.Key{Public: pk, Shown: host}, Box: client.Box{Host: host}, Now: time.Now, Life: sshkey.MaxLife,
					Signer: &signer{inner: key, now: time.Now, within: within[host]},
					Turn:   oneAtATime(turn, s, func() time.Time { told <- i; return time.Now() })}
				var ctx context.Context
				ctx, cancel[i] = context.WithCancel(context.Background())
				results[i] = make(chan result, 1)
				go func() {
					h, err := p.Authorization(ctx)
					results[i] <- result{h, err}
				}()
			}
			t.Cleanup(func() {
				for _, c := range cancel {
					c()
				}
			})
			guard := func() <-chan time.Time { return time.After(10 * time.Second) }
			pending := map[int]bool{}
			for i := range n {
				pending[i] = true
			}
			waiting := func(holder int) int {
				w := 0
				for i := range pending {
					if i != holder && waits[i] == 1 {
						w++
					}
				}
				return w
			}
			end := func(i int, want string) {
				t.Helper()
				var r result
				select {
				case r = <-results[i]:
				case <-guard():
					t.Fatalf("box %d, which %s, has no token or failure in 10 s", i, fates[i])
				}
				switch {
				case want == "signed" && (r.err != nil || !strings.HasPrefix(r.header, sshkey.Scheme+" ")),
					want == "canceled" && !errors.Is(r.err, context.Canceled),
					want == "failed" && (r.err == nil || errors.Is(r.err, context.Canceled)),
					want == "minute" && (r.err == nil || !strings.Contains(r.err.Error(), "did not sign within")):
					t.Errorf("box %d, which %s: %q %v, want it %s", i, fates[i], r.header, r.err, want)
				}
				delete(pending, i)
			}
			turnFrom, last, lastFate := start, -1, ""
			for len(pending) > 0 {
				// One box has the turn and is inside Sign; every other box
				// still asking waits its turn, its engine told.
				holder := -1
				var in signedIn
				for holder < 0 || waiting(holder) < len(pending)-1 {
					select {
					case e := <-key.entered:
						if holder >= 0 {
							t.Fatalf("%s is inside Sign while box %d signs", e.box, holder)
						}
						holder, in = byHost[e.box], e
					case i := <-told:
						waits[i]++
					case <-guard():
						t.Fatalf("after 10 s: box %d holds the turn, %d of %d others wait it, %v", holder, waiting(holder), len(pending)-1, waits)
					}
				}
				if !pending[holder] {
					t.Fatalf("box %d, which has its token or failure, signs again", holder)
				}
				if at := in.deadline.Add(-within[in.box]); at.Before(turnFrom) {
					t.Errorf("box %d's minute started %v before its turn", holder, turnFrom.Sub(at))
				}
				if fates[holder] == fateCutWaiting {
					// The order of turns is not promised: the box to be cut while
					// it waits had the first, so another waiting box is.
					for i := range pending {
						if i != holder && fates[i] != fateMinute {
							fates[holder], fates[i] = fates[i], fateCutWaiting
							break
						}
					}
				}
				for i := range pending {
					if fates[i] == fateCutWaiting && i != holder {
						cancel[i]()
						end(i, "canceled")
						for waits[i] < 2 {
							select {
							case j := <-told:
								waits[j]++
							case <-guard():
								t.Fatalf("box %d left its wait and its engine was not told", i)
							}
						}
					}
				}
				turnFrom = time.Now()
				last, lastFate = holder, fates[holder]
				switch fates[holder] {
				case fateSigned, fateSignedAgain:
					in.end <- nil
					end(holder, "signed")
				case fateFailed:
					in.end <- errors.New("the key refused")
					end(holder, "failed")
				case fateMinute:
					in.end <- errWaitCtx
					end(holder, "minute")
				case fateCutSigning:
					cancel[holder]()
					in.end <- errWaitCtx
					end(holder, "canceled")
				}
			}
			// The last box to sign gave the turn back too, whatever its fate.
			select {
			case turn <- struct{}{}:
			default:
				t.Errorf("box %d, the last to sign, which %s, kept the turn", last, lastFate)
			}
			key.mu.Lock()
			defer key.mu.Unlock()
			if key.most != 1 {
				t.Errorf("%d boxes were inside Sign at once", key.most)
			}
		})
	}
}

// TestQueuedIsNotWaiting (spec 2.2): a box whose read waits its turn 30
// s behind another box's signature keeps the Link it had, LinkLive,
// never LinkWaiting or LinkSlow: oneAtATime tells its engine, not its
// session. Its count goes old by Firing's rule, its interval and
// WaitingAfter after the watch's last answer, and its mark follows:
// AlertsQuiet to AlertsQuietOld, and ? on the row. Once it has the
// turn, its read is waited for from then. Once its read answers, the
// count is fresh again.
func TestQueuedIsNotWaiting(t *testing.T) {
	var mu sync.Mutex
	at := time.Date(2026, 12, 22, 14, 0, 0, 0, time.UTC)
	now := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return at
	}
	step := func(d time.Duration) time.Time {
		mu.Lock()
		defer mu.Unlock()
		at = at.Add(d)
		return at
	}
	fb := demo.Boxes(now, 2)[0]
	fb.Fake.Body("box-alerts.json", `{"monitor":"on","alerts":[],"silences":[]}`)
	s := &model.Session{Host: fb.Host, Key: demo.Key, Now: now, Engine: model.NewEngine(now())}
	read := func(j model.Job) {
		apply, err := s.Fetch(context.Background(), fb.Fake, j)
		s.Engine.Done(j, now(), err)
		apply()
	}
	for range 3 {
		for {
			j, ok, _ := s.Engine.Take(now())
			if !ok {
				break
			}
			read(j)
		}
		step(time.Second)
	}
	if b := s.StatusAt(now()); b.Link != model.LinkLive || b.Alerts != model.AlertsQuiet {
		t.Fatalf("before the wait: %v, %v; want LinkLive, AlertsQuiet", b.Link, b.Alerts)
	}
	var j model.Job
	for ok := false; !ok; {
		j, ok, _ = s.Engine.Take(step(time.Second))
	}
	turn := make(chan struct{}, 1)
	turn <- struct{}{}
	told := make(chan bool, 2)
	wait := oneAtATime(turn, s, func() time.Time { told <- true; return now() })
	had := make(chan error, 1)
	go func() {
		done, err := wait(context.Background())
		if done != nil {
			defer done()
		}
		had <- err
	}()
	toldOf := func(what string) {
		t.Helper()
		select {
		case <-told:
		case <-time.After(10 * time.Second):
			t.Fatalf("the engine was not told %s in 10 s", what)
		}
	}
	toldOf("of the wait")
	// Told is sent as the engine is about to be told: the read has waited
	// a second, and is waited for no longer once it is.
	from := step(time.Second)
	for deadline := time.Now().Add(10 * time.Second); s.StatusAt(from).Waiting != 0; runtime.Gosched() {
		if time.Now().After(deadline) {
			t.Fatal("the read waiting its turn is still waited for 10 s after its engine was told")
		}
	}
	old := false
	for range 30 {
		b := s.StatusAt(step(time.Second))
		age := b.Now.Sub(b.Firing.At)
		if b.Link != model.LinkLive {
			t.Fatalf("%s into the wait: the Link is %v, want LinkLive", b.Now.Sub(from), b.Link)
		}
		wantOld := age > model.WatchEvery+model.WaitingAfter
		old = old || wantOld
		want, mark, cell := model.AlertsQuiet, model.RowQuiet, ""
		if wantOld {
			want, mark, cell = model.AlertsQuietOld, model.RowCountUnsure, "?"
		}
		if b.Alerts != want || b.Row() != mark || b.RowCell().Text() != cell {
			t.Fatalf("the count %s old: %v, %v %q; want %v, %v %q", age, b.Alerts, b.Row(), b.RowCell().Text(), want, mark, cell)
		}
	}
	if !old {
		t.Fatal("the count never went old in 30 s of waiting")
	}
	<-turn
	select {
	case err := <-had:
		if err != nil {
			t.Fatalf("the turn: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the turn was not had 10 s after it was free")
	}
	toldOf("that the wait ended")
	if w := s.StatusAt(step(2 * time.Second)).Waiting; w != 2*time.Second {
		t.Fatalf("2 s after its turn, the read is waited for %v; want 2s, from the turn", w)
	}
	read(j)
	for {
		j, ok, _ := s.Engine.Take(now())
		if !ok {
			break
		}
		read(j)
	}
	if b := s.StatusAt(now()); b.Link != model.LinkLive || b.Alerts != model.AlertsQuiet {
		t.Errorf("after the wait: %v, %v; want LinkLive, AlertsQuiet", b.Link, b.Alerts)
	}
}
