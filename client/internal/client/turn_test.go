package client

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/smallhoursorg/motel/client/internal/sshkey"
)

type failingSigner struct{}

func (failingSigner) Sign(context.Context, sshkey.Key, string, []byte) ([]byte, error) {
	return nil, errors.New("the key did not sign")
}

// iatOf is the iat a token's header carries.
func iatOf(t *testing.T, header string) time.Time {
	t.Helper()
	rest, _ := strings.CutPrefix(header, sshkey.Scheme+" "+sshkey.Envelope)
	claims64, _, _ := strings.Cut(rest, ".")
	raw, err := base64.RawURLEncoding.DecodeString(claims64)
	var c struct{ Iat int64 }
	if err == nil {
		err = json.Unmarshal(raw, &c)
	}
	if err != nil {
		t.Fatalf("the header %q: %v", header, err)
	}
	return time.Unix(c.Iat, 0).UTC()
}

// TestPersonTokenTurn: a token reused takes no turn. A token signed
// takes one, and is timed when it comes, in the claims it carries and
// in the life kept for its reuse, so a wait behind another box neither
// shortens the token nor brings the next signature (a hardware key's
// next touch) forward. The turn is given back once the token is signed
// and once its signature fails, and a turn not had signs nothing.
func TestPersonTokenTurn(t *testing.T) {
	p, s := personCred(t)
	now := time.Date(2026, 12, 13, 14, 0, 0, 0, time.UTC)
	p.Now = func() time.Time { return now }
	p.Life = sshkey.MaxLife
	turns, given := 0, 0
	var turnAt time.Time
	p.Turn = func(context.Context) (func(), error) {
		turns++
		// Five minutes behind another box's signature.
		now = now.Add(5 * time.Minute)
		turnAt = now
		return func() { given++ }, nil
	}
	first, err := p.Authorization(context.Background())
	if err != nil || turns != 1 || s.n != 1 || given != 1 {
		t.Fatalf("the first token: %d turns, %d signatures, %d given back (%v); want one of each", turns, s.n, given, err)
	}
	if iat, want := iatOf(t, first), turnAt.Add(-30*time.Second); !iat.Equal(want) {
		t.Errorf("the token's iat is %v, want %v: 30 s before the turn", iat, want)
	}
	// 90 s left of a token timed at the turn, past the minute a token
	// must have left to be sent again; none left of one timed before.
	now = now.Add(8 * time.Minute)
	again, err := p.Authorization(context.Background())
	if err != nil || again != first || turns != 1 || s.n != 1 {
		t.Errorf("8 minutes after the turn: %d turns, %d signatures, the token reused %v (%v); want it reused, with no turn taken", turns, s.n, again == first, err)
	}
	p.Forget()
	p.Signer = failingSigner{}
	if _, err := p.Authorization(context.Background()); err == nil || turns != 2 || given != 2 {
		t.Errorf("a signature that fails: %d turns, %d given back (%v); want 2 and 2, and its failure", turns, given, err)
	}
	p.Signer = s
	p.Turn = func(context.Context) (func(), error) { return nil, context.Canceled }
	if _, err := p.Authorization(context.Background()); !errors.Is(err, context.Canceled) || s.n != 1 {
		t.Errorf("a turn not had: %d signatures (%v); want none more, and the turn's error", s.n, err)
	}
}
