package cli

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/smallhoursorg/motel/client/internal/termtext"
	"github.com/smallhoursorg/motel/liveswap/wire"
)

// hostileHealth is a box's health with every free-text value carrying
// a hostile string, and a row and a state a later box may send.
func hostileHealth() wire.Health {
	at := time.Date(2026, 12, 12, 13, 0, 5, 0, time.UTC)
	read := at.Add(-20 * time.Minute)
	rows := []wire.HealthRow{
		{ID: wire.HealthReboot, State: wire.HealthLook, ReadAt: &read, Says: "a reboot waits: /run/reboot-required (2026-12-09 06:14 UTC) for " + hostile[0],
			Do: "on the box, as root: systemctl reboot " + hostile[1]},
		{ID: wire.HealthMoteldRelease, State: wire.HealthOK, ReadAt: &read, Says: "running 0.9.0; installed 0.9.0 " + hostile[3]},
		{ID: wire.HealthClock, State: wire.HealthCouldNotTell, Says: "not read yet " + hostile[5] + hostile[6], Do: hostile[7]},
		{ID: wire.HealthFailedUnits, State: "fine", ReadAt: &read, Says: "none " + hostile[8] + hostile[9]},
		{ID: "uptime", State: wire.HealthFact, ReadAt: &read, Says: "up 3 days"},
		{ID: "disk_space", State: wire.HealthOK, ReadAt: &read, Says: strings.Repeat("s", 300) + strings.Repeat(" ", 60) + "ok  forged " + hostile[2] + hostile[4]},
	}
	return wire.Health{At: at, Rows: rows}
}

// box health: --json is the box's body; the human output holds nothing
// a box could use on a terminal, says a state or a row the client does
// not know as not known, never as ok, and is what the golden says. It
// exits 0 whatever the rows say; a box that refuses, or one older than
// the route, is told as every read's 403 and 404 are; a row outside the
// grammar is not moteld's answer; and it is asked with a person's key
// alone.
func TestBoxHealth(t *testing.T) {
	fb := newFakeBox(t)
	h := hostileHealth()
	fb.health = &h
	r := runKey(t, fb, nil, "box", "health", "--json")
	if r.code != 0 || r.stdout != string(withNewline(termtext.JSON(fb.bodies["/_motel/health"]))) {
		t.Fatalf("--json: exit %d, stdout %q, stderr %q", r.code, r.stdout, r.stderr)
	}
	if !strings.HasPrefix(fb.auth[len(fb.auth)-1], "Motel m1.") {
		t.Errorf("Authorization %q, want a person's token", fb.auth[len(fb.auth)-1])
	}
	r = runKey(t, fb, nil, "box", "health")
	if r.code != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
	}
	if bad := unsafeOutput.FindString(r.stdout); bad != "" || !utf8.ValidString(r.stdout) {
		t.Errorf("the output holds %q, or is not UTF-8:\n%s", bad, r.stdout)
	}
	for _, want := range []string{
		"127.0.0.1 says of itself (at 2026-12-12 13:00:05 UTC):\n",
		"\nfailed units      not known: \"fine\" read",
		"\n\"uptime\"          fact            read",
		"\n\"disk_space\"      ok",
		"\nclock             could not tell  not read yet\n",
		"This is the box's own claim",
	} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("the output has no %q:\n%s", want, r.stdout)
		}
	}
	if strings.Contains(r.stdout, "\n                    ok  forged") {
		t.Errorf("a long sentence ran on:\n%s", r.stdout)
	}
	golden(t, "hostile-health", r.stdout)

	fb.forbidHealth = true
	if r := runKey(t, fb, nil, "box", "health"); r.code != 5 || r.stdout != "" || !strings.Contains(r.stderr, "127.0.0.1 does not allow your key this: it needs the health role on the box.") {
		t.Errorf("refused: exit %d, stdout %q, stderr %q", r.code, r.stdout, r.stderr)
	}
	fb.forbidHealth = false

	fb.health = nil
	if r := runKey(t, fb, nil, "box", "health"); r.code != 6 || r.stdout != "" || !strings.Contains(r.stderr, "answered 404") || !strings.Contains(r.stderr, `the box says: "not found"`) {
		t.Errorf("an older box: exit %d, stdout %q, stderr %q", r.code, r.stdout, r.stderr)
	}

	for _, bad := range []wire.HealthRow{{ID: "Clock " + hostile[0], State: wire.HealthOK}, {ID: wire.HealthClock, State: "ok " + hostile[1]}, {ID: "", State: wire.HealthOK}} {
		h := wire.Health{At: time.Now(), Rows: []wire.HealthRow{bad}}
		fb.health = &h
		if r := runKey(t, fb, nil, "box", "health"); r.code != 3 || r.stdout != "" || !strings.Contains(r.stderr, "not moteld's answer: a row's id or state in it is not a word") {
			t.Errorf("%q %q: exit %d, stdout %q, stderr %q", bad.ID, bad.State, r.code, r.stdout, r.stderr)
		}
	}
	fb.health = &h
	asked := len(fb.auth)
	if r := runKey(t, fb, map[string]string{"MOTEL_TOKEN": "a.deploy.token", "MOTEL_KEY": ""}, "box", "health"); r.code != 2 || len(fb.auth) != asked {
		t.Errorf("with MOTEL_TOKEN: exit %d, %d requests, stderr %q", r.code, len(fb.auth)-asked, r.stderr)
	}
}
