package demo

import (
	"time"

	"github.com/smallhoursorg/motel/client/internal/tui/model"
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
)

// Boxes is a sample box repository of n boxes, 2 to 6: dev, three
// apps, each value its own (no app, version, person or commit of it is
// prod's), and a warning firing; prod, the fixtures, its apps needing a
// look and two alerts firing; shop, where the person views one app and
// not the box; staging, which refuses the key; old, which does not
// answer; legacy, a release older than the list's summaries.
func Boxes(now func() time.Time, n int) []FakeBox {
	mk := func(host string, set func(f *Fake)) FakeBox {
		f := &Fake{Now: now, Host: host}
		f.Body("box.json", `{"commit":"3f9c2a1e8b7d6c5f4e3d2c1b0a9f8e7d6c5b4a39","box_webhook":"`+host+`","sha256":"1f38639fad43624b85cdc2cac1778918713a061084bca6487683ec73f2b29fea","recipient":"age1qyqszqgpqyqszqgpqyqszqgpqyqszqgpqyqszqgpqyqszqgpqyqs3290gq"}`)
		set(f)
		return FakeBox{Host: host, Fake: f}
	}
	stops := func(f *Fake, err error) {
		for _, k := range []string{"whoami", "apps"} {
			f.Set(k, err)
		}
	}
	all := []FakeBox{
		mk(DevHost, func(f *Fake) {
			f.Body("whoami.json", whoami(DevHost, "dana@example.org", "v0.8.2", "viewer", "box", "logs", "box"))
			f.Body("box.json", `{"commit":"9e8d7c6b5a4f3e2d1c0b9a8f7e6d5c4b3a2f1e0d","box_webhook":"`+DevHost+`","sha256":"5d41402abc4b2a76b9719d911017c592ae2f5b1e7c3d9a8f6e4b2c0d1a3f5e7b","recipient":"age1dev9xq3w7l5k2m8n4p6r0t1v3y5z7a9c2e4g6j8l0n2q4s6u8w0yqsdevx"}`)
			f.Body("apps.json", `{"apps":[{"name":"ledger","summary":{"phase":"idle","running":true,"current_version":"1d2e3f4a5b6c","watchdog":"watching"}},{"name":"notes","summary":{"phase":"idle","running":true,"current_version":"9a8b7c6d5e4f","watchdog":"watching"}},{"name":"queue","summary":{"phase":"idle","running":true,"current_version":"0f1e2d3c4b5a","watchdog":"watching"}}]}`)
			for _, a := range [][3]string{{"ledger", "1d2e3f4a5b6c", "301989888"}, {"notes", "9a8b7c6d5e4f", "62914560"}, {"queue", "0f1e2d3c4b5a", "176160768"}} {
				f.Body("status/"+a[0]+".json", status(a[0], a[1], a[2]))
				f.Body("alerts/"+a[0]+".json", `{"monitor":"on","alerts":[]}`)
			}
			f.Body("box-alerts.json", `{"monitor":"on","alerts":[{"name":"queue_depth_high","severity":"warning","summary":"queue: 4100 jobs waiting for 15m","starts_at":"@-15m","state":"active","app":"queue"}],"silences":[]}`)
			f.Body("backups.json", `{"at":"@-5s","healthy":true,"apps":[{"name":"ledger","healthy":true,"result":"ok","last_complete_backup":"@-20m","fresh":true,"restore_proven":"@-1d","restore_proven_lately":true}],"running":[],"unrecognised_units":[],"lines":[{"level":"info","text":"last run of ledger 20m ago"}]}`)
			f.Body("box-rules.json", `{"store":"on","alerts":[]}`)
		}),
		mk(ProdHost, func(f *Fake) {
			f.Body("whoami.json", whoami(ProdHost, "alice@example.com", "v0.7.0", "viewer", "box", "logs", "app:blog", "logs", "app:hostile"))
			// The fixtures' list, with the summaries a box of v0.8.0 on sends
			// of the apps that need a look.
			f.Body("apps.json", `{"apps":[{"name":"api"},{"name":"billing","summary":{"phase":"idle","running":true,"current_version":"a41c09e2b7d1","watchdog":"throttled"}},{"name":"blog"},{"name":"cron-runner"},{"name":"docs"},`+
				`{"name":"hostile","summary":{"phase":"idle","running":true,"current_version":"v6","watchdog":"watching","newest_deploy":{"version":"v7","status":"failed"}}},{"name":"images"},`+
				`{"name":"mailer","summary":{"phase":"idle","running":false,"current_version":"9f02bb1c4e7a","watchdog":"watching"}},{"name":"search"},{"name":"shop"},{"name":"status-page"},{"name":"wiki"}]}`)
		}),
		mk(ShopHost, func(f *Fake) {
			f.Body("whoami.json", whoami(ShopHost, "alice@example.com", "v0.8.1", "viewer", "app:shop"))
			f.Body("apps.json", `{"apps":[{"name":"shop","summary":{"phase":"idle","running":true,"current_version":"7c1e55d0a913","watchdog":"watching","newest_deploy":{"version":"4c2d9e7b1a05","status":"failed"}}}]}`)
			f.Set("box-alerts", &model.Failure{Kind: model.FailForbidden, Message: ShopHost + " refused: you are not a viewer of the box"})
		}),
		mk(StagingHost, func(f *Fake) {
			stops(f, &model.Failure{Kind: model.FailSignedOut, Message: StagingHost + " did not accept your key SHA256:SAMPLE0000000000000000000000000000000000000 (~/.ssh/id_ed25519.pub): no person or signer line on the box lists it, your address is outside the from list on every grant you hold, " + StagingHost + " is not the box's main name, or the box's moteld is too old to take a key's token. Ask the box's operator to add a person line for it."})
		}),
		mk(OldHost, func(f *Fake) {
			stops(f, &model.Failure{Kind: model.FailNoAnswer, Message: OldHost + " was not found (lookup " + OldHost + ": no such host): is the box's name right?"})
		}),
		mk(LegacyHost, func(f *Fake) {
			f.Body("whoami.json", whoami(LegacyHost, "alice@example.com", "v0.5.0", "viewer", "box"))
			f.Body("apps.json", `{"apps":[{"name":"blog"},{"name":"docs"}]}`)
			f.Body("box-alerts.json", `{"monitor":"on","alerts":[],"silences":[]}`)
		}),
	}
	return all[:max(2, min(n, len(all)))]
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

// status is an app's status, running version and well, with one deploy
// and its memory.
func status(app, version, mem string) string {
	return `{"app":"` + app + `","phase":"idle","running":true,"current_version":"` + version + `","caps":{"memory_max":536870912},` +
		`"watchdog":{"state":"watching"},"deploys":[{"version":"` + version + `","status":"succeeded","deployed_by":"github:example-dev/` + app +
		`@refs/heads/trunk","started_at":"@-3h","finished_at":"@-3h"}],"metrics":{"window":"1h","at":"@-30s","memory_bytes":{"now":` + mem +
		`},"requests":{"total":100,"5xx_share":0.002,"p95_ms":90}}}`
}
