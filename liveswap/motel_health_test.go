package liveswap

import (
	"encoding/json"
	"net/http"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"github.com/smallhoursorg/motel/liveswap/access"
	"github.com/smallhoursorg/motel/liveswap/access/accesstest"
	"github.com/smallhoursorg/motel/liveswap/wire"
)

// fakeHealth is a source whose rows are fixed; it counts what is asked
// of it.
type fakeHealth struct {
	reads, starts *atomic.Int32
}

func (f fakeHealth) Health() wire.Health {
	if f.reads != nil {
		f.reads.Add(1)
	}
	at := time.Date(2026, 12, 12, 13, 0, 0, 0, time.UTC)
	return wire.Health{At: at, Rows: []wire.HealthRow{
		{ID: wire.HealthReboot, State: wire.HealthLook, ReadAt: &at, Says: "a reboot waits: /run/reboot-required (2026-12-09 06:14 UTC) for linux-image-6.12.121+deb13-cloud-arm64", Do: "on the box, as root: systemctl reboot"},
		{ID: wire.HealthClock, State: wire.HealthOK, ReadAt: &at, Says: "timedatectl says the system clock is synchronised"},
	}}
}

func (f fakeHealth) Start() {
	if f.starts != nil {
		f.starts.Add(1)
	}
}

// TestHealthRoute: GET /_motel/health is a health reader's alone. A
// viewer or a logs reader of the box, of an app, a person with no
// grant and every deploy token are refused before the source is asked,
// a key no line lists and no token get the flat 401; the health
// reader is given the source's rows as stored, 200 whatever they say;
// a query or a path below it is the 404; and a server with no source
// says it does not read the box's health.
func TestHealthRoute(t *testing.T) {
	people := newTestPeople(t)
	h, _ := newTestHandler(t)
	h.people = people.reg
	var reads atomic.Int32
	h.healthSource = fakeHealth{reads: &reads}

	const needsHealth = `{"error":"this needs the health role on the box","needs":"health","scope":"box"}` + "\n"
	const needsKey = `{"error":"this needs a token signed by a declared key","needs":"key","scope":"box"}` + "\n"
	for _, c := range []struct {
		name, auth string
		code       int
		body       string
	}{
		{"a viewer of the box", token(people.carol), http.StatusForbidden, needsHealth},
		{"a viewer of demo", token(people.alice), http.StatusForbidden, needsHealth},
		{"a logs reader of demo", token(people.erin), http.StatusForbidden, needsHealth},
		{"a person with no grant", token(people.dave), http.StatusForbidden, needsHealth},
		{"a key no line lists", token(people.stranger), http.StatusUnauthorized, ""},
		{"a global deploy source", "Bearer " + globalToken(t), http.StatusForbidden, needsKey},
		{"an app's deploy source", "Bearer " + appToken(t), http.StatusUnauthorized, ""},
		{"no token", "", http.StatusUnauthorized, ""},
	} {
		var auth []string
		if c.auth != "" {
			auth = []string{c.auth}
		}
		w := sendTo(t, h, "GET", "/_motel/health", auth...)
		if w.Code != c.code || c.body != "" && w.Body.String() != c.body {
			t.Errorf("%s: %d %q, want %d %q", c.name, w.Code, w.Body, c.code, c.body)
		}
		wantNoMotelHeader(t, w)
	}
	if n := reads.Load(); n != 0 {
		t.Errorf("the refusals read the source %d times, want none", n)
	}

	hana := token(people.hana)
	w := sendTo(t, h, "GET", "/_motel/health", hana)
	var got wire.Health
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusOK || len(got.Rows) != 2 || got.Rows[0].State != wire.HealthLook {
		t.Fatalf("the health reader: %d %s", w.Code, w.Body)
	}
	if cc := w.Header().Get("Cache-Control"); cc != "private, no-store" {
		t.Errorf("the health reader: Cache-Control %q", cc)
	}
	wantNoMotelHeader(t, w)
	// The health reader reads nothing else of the box's, and no app.
	for _, target := range []string{"/_motel/backups", "/_motel/alerts", "/_motel/rules", "/_motel/series", "/demo", "/_motel/apps/demo/logs"} {
		if w := sendTo(t, h, "GET", target, hana); w.Code != http.StatusForbidden {
			t.Errorf("the health reader, %s: %d %s", target, w.Code, w.Body)
		}
	}
	if w := sendTo(t, h, "GET", "/_motel/apps", hana); w.Code != http.StatusOK || w.Body.String() != `{"apps":[]}`+"\n" {
		t.Errorf("the health reader's apps: %d %s", w.Code, w.Body)
	}
	for _, target := range []string{"/_motel/health?x=1", "/_motel/health?", "/_motel/health/clock"} {
		if w := sendTo(t, h, "GET", target, hana); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d %s, want 404", target, w.Code, w.Body)
		}
	}

	h.healthSource = nil
	theHealth.mu.Lock()
	saved := theHealth.src
	theHealth.src = nil
	theHealth.mu.Unlock()
	t.Cleanup(func() { SetHealthSource(saved) })
	if w := sendTo(t, h, "GET", "/_motel/health", hana); w.Code != http.StatusNotFound || w.Body.String() != `{"error":"`+noHealthSource+`"}`+"\n" {
		t.Errorf("no source: %d %s", w.Code, w.Body)
	}
}

// TestHealthGrantOutsideItsList: a health grant whose from list does
// not hold the request's address is no grant there: a person who holds
// only it is refused as a stranger is, and from inside the list reads.
func TestHealthGrantOutsideItsList(t *testing.T) {
	hana := accesstest.Ed25519()
	key, err := access.ParsePerson([]string{"hana", hana.Type(), hana.B64()})
	if err != nil {
		t.Fatal(err)
	}
	g, err := access.ParseGrant([]string{"hana", "health", "box", "from", "203.0.113.0/24"})
	if err != nil {
		t.Fatal(err)
	}
	reg := access.NewRegistry(personBox, access.Lines{Keys: []access.Key{key}, Grants: []access.Grant{g}})
	h, _ := newTestHandler(t)
	h.people = reg
	h.healthSource = fakeHealth{}
	// httptest's requests come from 192.0.2.1.
	if v, _ := reg.Views("hana", netip.MustParseAddr("192.0.2.1")); !v.Empty() {
		t.Fatalf("views outside the list: %+v", v)
	}
	if w := sendTo(t, h, "GET", "/_motel/health", token(hana)); w.Code != http.StatusUnauthorized {
		t.Errorf("outside the list: %d %s", w.Code, w.Body)
	}
	if v, _ := reg.Views("hana", netip.MustParseAddr("203.0.113.9")); !v.ReadsHealth() {
		t.Errorf("inside the list: %+v", v)
	}
}

// TestHealthStartsOnce: the source's reader is started by the first
// Start of liveswap's app in the process and by no later one, nor by a
// read.
func TestHealthStartsOnce(t *testing.T) {
	theHealth.mu.Lock()
	saved, savedStarted := theHealth.src, theHealth.started
	theHealth.mu.Unlock()
	t.Cleanup(func() {
		theHealth.mu.Lock()
		theHealth.src, theHealth.started = saved, savedStarted
		theHealth.mu.Unlock()
	})
	var starts, reads atomic.Int32
	SetHealthSource(fakeHealth{reads: &reads, starts: &starts})
	theHealth.mu.Lock()
	theHealth.started = false
	theHealth.mu.Unlock()
	healthSource().Health()
	if starts.Load() != 0 {
		t.Fatal("a read started the reader")
	}
	startHealth()
	startHealth()
	if starts.Load() != 1 {
		t.Errorf("started %d times, want once", starts.Load())
	}
}

// TestWireHealthEveryField: the health body's keys in their order, as
// a client reads them (testdata/wire).
func TestWireHealthEveryField(t *testing.T) {
	b, err := json.Marshal(fakeHealth{}.Health())
	if err != nil {
		t.Fatal(err)
	}
	checkWireGolden(t, "health-every-field.json", string(b)+"\n")
}
