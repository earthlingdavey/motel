package demo

import (
	"encoding/json"
	"io/fs"
	"time"

	"github.com/smallhoursorg/motel/client/internal/tui/model"
	"github.com/smallhoursorg/motel/liveswap/wire"
)

// FakeBox is one box of a sample box repository: --demo-boxes.
type FakeBox struct {
	Host string
	Fake *Fake
}

// The sample repository's boxes, in the order Boxes gives them.
const (
	DevHost     = "dev.example.com"
	ProdHost    = "prod.example.com"
	ShopHost    = "shop.example.com"
	StagingHost = "staging.example.com"
	OldHost     = "old.example.com"
	LegacyHost  = "legacy.example.com"
	CertHost    = "cert.example.com"
	MirrorHost  = "mirror.example.com"
	WWWHost     = "www.example.com"
	EdgeHost    = "edge.example.com"
)

// Boxes is a sample box repository of n boxes, 2 to 10, each in its own
// state: dev, three apps of its own and a warning firing; prod, the
// fixtures, where the demo's alerts arrive (Arrivals); shop, whose one
// app is all the person may view; staging, which refuses the key; old,
// whose name is not found; legacy, where nothing fires, of a release
// whose apps list has no summaries; cert, whose certificate does not
// verify; mirror, which answers as another box; www, where something
// that is not motel answers; edge, whose token the key did not sign
// within its minute.
func Boxes(now func() time.Time, n int) []FakeBox {
	mk := func(host string, set func(f *Fake)) FakeBox {
		f := &Fake{Now: now, Host: host}
		f.Body("box.json", `{"commit":"3f9c2a1e8b7d6c5f4e3d2c1b0a9f8e7d6c5b4a39","box_webhook":"`+host+`","sha256":"1f38639fad43624b85cdc2cac1778918713a061084bca6487683ec73f2b29fea","recipient":"age1qyqszqgpqyqszqgpqyqszqgpqyqszqgpqyqszqgpqyqszqgpqyqs3290gq"}`)
		set(f)
		return FakeBox{Host: host, Fake: f}
	}
	fails := func(f *Fake, err error) {
		for _, k := range []string{"whoami", "apps", "box-alerts"} {
			f.Set(k, err)
		}
	}
	quiet := `{"monitor":"on","alerts":[]}`
	all := []FakeBox{
		mk(DevHost, func(f *Fake) {
			f.Body("whoami.json", whoami(DevHost, "dana@example.org", "v0.8.2", "viewer", "box", "logs", "box"))
			for _, a := range [][3]string{{"ledger", "1d2e3f4a5b6c", "301989888"}, {"notes", "9a8b7c6d5e4f", "62914560"}, {"queue", "0f1e2d3c4b5a", "176160768"}} {
				f.Body("status/"+a[0]+".json", status(a[0], a[1], a[2]))
				f.Body("alerts/"+a[0]+".json", quiet)
			}
			f.Body("apps.json", list(f, "ledger", "notes", "queue"))
			f.Body("box-alerts.json", `{"monitor":"on","alerts":[{"name":"queue_depth_high","severity":"warning","summary":"queue: 4100 jobs waiting for 15m","starts_at":"@-15m","state":"active","app":"queue"}],"silences":[]}`)
			f.Body("backups.json", `{"at":"@-5s","healthy":true,"apps":[{"name":"ledger","healthy":true,"result":"ok","last_complete_backup":"@-20m","fresh":true,"restore_proven":"@-1d","restore_proven_lately":true}],"running":[],"unrecognised_units":[],"lines":[{"level":"info","text":"last run of ledger 20m ago"}]}`)
			f.Body("box-rules.json", `{"store":"on","alerts":[]}`)
		}),
		mk(ProdHost, func(f *Fake) {
			f.Body("whoami.json", whoami(ProdHost, "alice@example.com", "v0.8.2", "viewer", "box", "logs", "app:blog", "logs", "app:hostile"))
			f.Body("apps.json", list(f, "api", "billing", "blog", "cron-runner", "docs", "hostile", "images", "mailer", "search", "shop", "status-page", "wiki"))
		}),
		mk(ShopHost, func(f *Fake) {
			f.Body("whoami.json", whoami(ShopHost, "alice@example.com", "v0.8.1", "viewer", "app:shop"))
			f.Body("apps.json", list(f, "shop"))
			f.Body("alerts/shop.json", quiet)
		}),
		mk(StagingHost, func(f *Fake) {
			fails(f, &model.Failure{Kind: model.FailSignedOut, Message: StagingHost + " did not accept your key SHA256:SAMPLE0000000000000000000000000000000000000 (~/.ssh/id_ed25519.pub): no person or signer line on the box lists it, your address is outside the from list on every grant you hold, " + StagingHost + " is not the box's main name, or the box's moteld is too old to take a key's token. Ask the box's operator to add a person line for it."})
		}),
		mk(OldHost, func(f *Fake) {
			fails(f, &model.Failure{Kind: model.FailNoAnswer, Message: OldHost + " was not found (lookup " + OldHost + ": no such host): is the box's name right?"})
		}),
		mk(LegacyHost, func(f *Fake) {
			f.Body("whoami.json", whoami(LegacyHost, "alice@example.com", "v0.7.0", "viewer", "box"))
			f.Body("apps.json", `{"apps":[{"name":"blog"},{"name":"docs"}]}`)
			f.Body("box-alerts.json", `{"monitor":"on","alerts":[],"silences":[]}`)
			f.Set("backups", &model.Failure{Kind: model.FailNotFound, Message: LegacyHost + ` answered 404; the box says: "not found"`})
		}),
		mk(CertHost, func(f *Fake) {
			fails(f, &model.Failure{Kind: model.FailCertificate, Message: `The certificate of ` + CertHost + ` did not verify; the check says: "x509: certificate signed by unknown authority". motel never sends a token over an unverified connection. As root on the box: journalctl -u moteld -g certificate`})
		}),
		mk(MirrorHost, func(f *Fake) {
			f.Body("whoami.json", whoami(ProdHost, "alice@example.com", "v0.8.2", "viewer", "box"))
		}),
		mk(WWWHost, func(f *Fake) {
			fails(f, &model.Failure{Kind: model.FailUnusable, Message: "Something at " + WWWHost + " answered (HTTP 404, not moteld's answer). Is this the box's deploy host?"})
		}),
		mk(EdgeHost, func(f *Fake) {
			fails(f, &model.Failure{Kind: model.FailNotSigned, Message: Key.Shown + " did not sign within 60 s: an agent that asks before each signature (ssh-add -c, a password manager's) may be waiting for an answer, or a hardware key for its touch. r asks again"})
		}),
	}
	return all[:max(2, min(n, len(all)))]
}

// Signs is a sample box's signing hook (tui.Box's Signing), by host:
// prod's token is signed from 2 s after the screen opens and shop's
// from 15 s, each for 10 s, as by an agent that asks before each
// signature, so that the title's prompt for a box can be seen with no
// key. The other boxes' tokens are signed at once, and say nothing.
func Signs(host string, after func(time.Duration) <-chan time.Time) func(func(bool)) {
	from := map[string]time.Duration{ProdHost: 2 * time.Second, ShopHost: 15 * time.Second}[host]
	return func(note func(bool)) {
		if note == nil || from == 0 {
			return
		}
		wait := after(from)
		go func() {
			<-wait
			note(true)
			<-after(10 * time.Second)
			note(false)
		}()
	}
}

// whoami is whoami's answer for host, about the fixtures' key: roles
// are each a role and a scope.
func whoami(host, name, version string, roles ...string) string {
	rs := ""
	for i := 0; i+1 < len(roles); i += 2 {
		if rs != "" {
			rs += ","
		}
		rs += `{"role":"` + roles[i] + `","scope":"` + roles[i+1] + `"}`
	}
	return `{"name":"` + name + `","key":"` + Key.Fingerprint + `","roles":[` + rs +
		`],"box":"` + host + `","version":"` + version + `","protocol":1,"token_expires_at":"@9m"}`
}

// list is the apps list of a box that sends summaries: each app with the
// part of its status in f that the box's summary holds.
func list(f *Fake, apps ...string) string {
	var l wire.Apps
	for _, app := range apps {
		body, ok := f.Bodies["status/"+app+".json"]
		if !ok {
			b, _ := fs.ReadFile(fixtures, "fixtures/status/"+app+".json")
			body = string(b)
		}
		var st struct {
			wire.AppSummary
			Watchdog  struct{ State string }   `json:"watchdog"`
			Deploying struct{ Version string } `json:"deploying"`
			Deploys   []wire.DeploySummary     `json:"deploys"`
		}
		if err := json.Unmarshal([]byte(body), &st); err != nil {
			panic("the sample status of " + app + ": " + err.Error())
		}
		sum := st.AppSummary
		sum.Watchdog, sum.Deploying = st.Watchdog.State, st.Deploying.Version
		if len(st.Deploys) > 0 {
			sum.NewestDeploy = &st.Deploys[0]
		}
		l.Apps = append(l.Apps, wire.AppEntry{Name: app, Summary: &sum})
	}
	b, _ := json.Marshal(l)
	return string(b)
}

// status is an app's status, running version and well, with one deploy
// and its memory.
func status(app, version, mem string) string {
	return `{"app":"` + app + `","phase":"idle","running":true,"current_version":"` + version + `","caps":{"memory_max":536870912},` +
		`"watchdog":{"state":"watching"},"deploys":[{"version":"` + version + `","status":"succeeded","deployed_by":"github:example-dev/` + app +
		`@refs/heads/trunk","started_at":"@-3h","finished_at":"@-3h"}],"metrics":{"window":"1h","at":"@-30s","memory_bytes":{"now":` + mem +
		`},"requests":{"total":100,"5xx_share":0.002,"p95_ms":90}}}`
}
