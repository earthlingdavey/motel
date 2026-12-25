package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"text/template"
	"time"

	"go.yaml.in/yaml/v3"
)

var update = flag.Bool("update", false, "rewrite testdata/*.golden")

const testStateDir = "/var/lib/motel-notify"

func renderFull(t *testing.T) ([]byte, map[string]string, map[string][]string) {
	t.Helper()
	a := mustParse(t, fullBlock)
	r, err := a.resolve(testTrust(), testSecrets())
	if err != nil {
		t.Fatal(err)
	}
	return render(r, testStateDir)
}

func TestRenderGolden(t *testing.T) {
	cfg, _, _ := renderFull(t)
	golden := filepath.Join("testdata", "alertmanager.golden.yml")
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(golden, cfg, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("%v (run with -update)", err)
	}
	if !bytes.Equal(cfg, want) {
		t.Fatalf("render differs from %s (run with -update and read the diff):\n%s", golden, cfg)
	}
	// Deterministic: the same block renders the same bytes, so an
	// unchanged reload writes nothing and reloads nothing.
	again, _, _ := renderFull(t)
	if !bytes.Equal(cfg, again) {
		t.Fatal("two renders of one block differ")
	}
}

func TestRenderKeepsURLsOutOfTheConfig(t *testing.T) {
	cfg, files, _ := renderFull(t)
	for key, v := range testSecrets() {
		if bytes.Contains(cfg, []byte(v)) {
			t.Errorf("the config holds the value of %s", key)
		}
		if files[urlFileName(key)] != v {
			t.Errorf("url file for %s = %q", key, files[urlFileName(key)])
		}
	}
	if len(files) != len(testSecrets()) {
		t.Errorf("files = %v", files)
	}
}

// TestRenderFollowsNoRedirect: Alertmanager 0.28.1 follows a redirect
// unless told not to, and a receiver's own http_config starts from that
// default rather than the global one (measured: a 307 to loopback
// replayed the POST there). So the global http_config says false, and
// so does every receiver's own, which the test needs at least one of.
func TestRenderFollowsNoRedirect(t *testing.T) {
	cfg, _, _ := renderFull(t)
	var c struct {
		Global struct {
			HTTPConfig map[string]any `yaml:"http_config"`
		} `yaml:"global"`
		Receivers []map[string]any `yaml:"receivers"`
	}
	if err := yaml.Unmarshal(cfg, &c); err != nil {
		t.Fatal(err)
	}
	if v, ok := c.Global.HTTPConfig["follow_redirects"]; !ok || v != false {
		t.Errorf("global http_config = %v, want follow_redirects: false", c.Global.HTTPConfig)
	}
	own, heartbeat := 0, false
	for _, r := range c.Receivers {
		heartbeat = heartbeat || r["name"] == "heartbeat"
		for kind, v := range r {
			list, ok := v.([]any)
			if !ok {
				continue
			}
			for _, ic := range list {
				m, ok := ic.(map[string]any)
				if !ok {
					t.Errorf("receiver %v %s: an entry that is not a map: %v", r["name"], kind, ic)
					continue
				}
				hc, ok := m["http_config"]
				if !ok {
					continue
				}
				own++
				hm, _ := hc.(map[string]any) // nil for an empty http_config: no follow_redirects
				if v, ok := hm["follow_redirects"]; !ok || v != false {
					t.Errorf("receiver %v %s: http_config = %v, want follow_redirects: false", r["name"], kind, hc)
				}
			}
		}
	}
	if own == 0 || !heartbeat {
		t.Fatalf("the full block rendered %d receiver http_configs, heartbeat %v: the test proves nothing", own, heartbeat)
	}
}

// receiverChannels is each receiver's channels, by the secret its URL
// file holds, sorted.
func receiverChannels(t *testing.T, cfg []byte) map[string][]string {
	t.Helper()
	var c amConfig
	if err := yaml.Unmarshal(cfg, &c); err != nil {
		t.Fatal(err)
	}
	out := map[string][]string{}
	strip := func(p string) string { return strings.TrimPrefix(filepath.Base(p), "url-") }
	for _, r := range c.Receivers {
		var keys []string
		for _, w := range r.WebhookConfigs {
			keys = append(keys, strip(w.URLFile))
		}
		for _, s := range r.SlackConfigs {
			keys = append(keys, strip(s.APIURLFile))
		}
		for _, d := range r.DiscordConfigs {
			keys = append(keys, strip(d.WebhookURLFile))
		}
		slices.Sort(keys)
		out[r.Name] = keys
	}
	return out
}

// reach is the receivers Alertmanager's router sends an alert to in a
// rendered tree, one that it sends to twice being there twice. amtool
// says the same (TestRenderRoutesWithAmtool) where it is installed.
func reach(rt amRoute, labels map[string]string) []string {
	var out []string
	for _, p := range pairs(rt, labels, "", "") {
		out = append(out, p.receiver)
	}
	return out
}

// pair is what Alertmanager's notification log knows an alert at a
// receiver by, beside the group's labels: the route's key, which is
// each route's matchers from the root down, and the receiver.
type pair struct{ route, receiver string }

// pairs walks a rendered tree as Alertmanager's router does: each
// route's children in order, the first match ending the walk unless it
// has continue, the route itself when no child matches. Only the
// matchers motel writes: k="v" and k=~".+".
func pairs(rt amRoute, labels map[string]string, inherited, parent string) []pair {
	for _, m := range rt.Matchers {
		if k, v, ok := strings.Cut(m, `=~`); ok {
			if v != `".+"` {
				panic("pairs: matcher " + m)
			}
			if labels[k] == "" {
				return nil
			}
			continue
		}
		k, v, _ := strings.Cut(m, "=")
		if labels[k] != strings.Trim(v, `"`) {
			return nil
		}
	}
	if rt.Receiver != "" {
		inherited = rt.Receiver
	}
	key := parent + "/{" + strings.Join(rt.Matchers, ",") + "}"
	var out []pair
	for _, c := range rt.Routes {
		got := pairs(c, labels, inherited, key)
		out = append(out, got...)
		if got != nil && !c.Continue {
			break
		}
	}
	if len(out) == 0 {
		out = []pair{{key, inherited}}
	}
	return out
}

// renderTree is the route tree of a block under the apps' trust, and
// each receiver's channels.
func renderTree(t *testing.T, block string, trust map[string][]TrustSource) (amRoute, map[string][]string) {
	t.Helper()
	r, err := mustParse(t, block).resolve(trust, testSecrets())
	if err != nil {
		t.Fatal(err)
	}
	cfg, _, receivers := render(r, testStateDir)
	var c amConfig
	if err := yaml.Unmarshal(cfg, &c); err != nil {
		t.Fatal(err)
	}
	return c.Route, receivers
}

// fullWith is the full block with one line changed, which must be in it
// once.
func fullWith(t *testing.T, line, with string) string {
	t.Helper()
	if n := strings.Count(fullBlock, line); n != 1 {
		t.Fatalf("fixture: %q is in the full block %d times, want once", line, n)
	}
	return strings.Replace(fullBlock, line, with, 1)
}

func labelSet(kv ...string) map[string]string {
	m := map[string]string{}
	for _, s := range kv {
		k, v, _ := strings.Cut(s, "=")
		m[k] = v
	}
	return m
}

// TestRenderOneChannelPerReceiver: every receiver holds one channel, so
// that a failure counted by receiver names it alone; an alert reaches
// the operator's channels and its app's, each only at or above its
// floor.
func TestRenderOneChannelPerReceiver(t *testing.T) {
	cfg, _, recv := renderFull(t)
	got := receiverChannels(t, cfg)
	const ops, pager, alice, bob = "NOTIFY_OPS_URL", "NOTIFY_PAGER_URL", "NOTIFY_ALICE_URL", "NOTIFY_BOB_URL"
	secret := map[string]string{"ops": ops, "pager": pager, "alice": alice, "bob": bob}
	for name, keys := range got {
		switch name {
		case "blackhole":
			if len(keys) != 0 {
				t.Errorf("blackhole sends to %v", keys)
			}
		case "heartbeat":
			if !slices.Equal(keys, []string{"NOTIFY_HC_URL"}) || len(recv[name]) != 0 {
				t.Errorf("heartbeat = %v, channels %v", keys, recv[name])
			}
		default:
			if len(keys) != 1 || len(recv[name]) != 1 || secret[recv[name][0]] != keys[0] {
				t.Errorf("receiver %s sends to %v, render says channels %v", name, keys, recv[name])
			}
		}
	}
	if len(recv) != len(got)-1 { // the blackhole names no channel
		t.Errorf("render's receivers %v, the config's %v", recv, got)
	}
	// Each channel's receivers: pager takes criticals alone, bob
	// warnings and up, and neither alice nor bob, a deployer's, is an
	// operator's (no fallback).
	want := map[string][]string{
		"pager": {"ch-pager", "event-critical-pager", "fallback-pager", "state-critical-pager"},
		"bob":   {"ch-bob", "event-critical-bob", "event-warning-bob", "state-critical-bob", "state-warning-bob"},
		"alice": {"ch-alice", "event-critical-alice", "event-info-alice", "event-warning-alice",
			"state-critical-alice", "state-info-alice", "state-warning-alice"},
	}
	w := failWatch{channels: recv}
	for ch, names := range want {
		if g := w.receiversOf([]string{ch}); !slices.Equal(g, names) {
			t.Errorf("%s's receivers = %v, want %v", ch, g, names)
		}
	}

	var c amConfig
	if err := yaml.Unmarshal(cfg, &c); err != nil {
		t.Fatal(err)
	}
	routes := []struct {
		labels map[string]string
		want   []string
	}{
		{labelSet("alertname=Watchdog"), []string{"heartbeat"}},
		{labelSet("alertname=ChannelFailed", "notify_channel=pager", "severity=warning"), []string{"ch-pager"}},
		{labelSet("alertname=deploy_in_progress", "kind=mute", "app=blog"), []string{"blackhole"}},
		{labelSet("alertname=deploy_failed", "kind=event", "app=blog", "severity=warning"), []string{"event-warning-ops", "event-warning-alice"}},
		{labelSet("alertname=deploy_succeeded", "kind=event", "app=shop", "severity=info"), []string{"event-info-ops"}},
		{labelSet("alertname=x_failed", "kind=event", "app=shop", "severity=critical"), []string{"event-critical-ops", "event-critical-pager", "event-critical-bob"}},
		{labelSet("alertname=backup_stale", "kind=event", "subject=box", "severity=critical"), []string{"event-critical-ops", "event-critical-pager"}},
		{labelSet("alertname=relaunch_refused", "kind=state", "app=wiki", "severity=critical"), []string{"state-critical-ops", "state-critical-pager", "state-critical-alice"}},
		{labelSet("alertname=disk_low", "kind=state", "subject=box", "severity=warning"), []string{"state-warning-ops"}},
		{labelSet("alertname=watchdog_throttled", "kind=state", "app=nobody", "severity=critical"), []string{"state-critical-ops", "state-critical-pager"}},
		{labelSet("alertname=x"), []string{"fallback-ops", "fallback-pager"}},
	}
	for _, r := range routes {
		if g := reach(c.Route, r.labels); !slices.Equal(g, r.want) {
			t.Errorf("%v → %v, want %v", r.labels, g, r.want)
		}
	}

	// send_resolved: state receivers announce the recovery, and the
	// fallback's; events and direct ones never do.
	for _, r := range c.Receivers {
		want := strings.HasPrefix(r.Name, "state-") || strings.HasPrefix(r.Name, "fallback-")
		for _, w := range r.WebhookConfigs {
			if w.SendResolved != want {
				t.Errorf("receiver %s send_resolved = %v", r.Name, w.SendResolved)
			}
		}
		for _, s := range r.SlackConfigs {
			if s.SendResolved != want {
				t.Errorf("receiver %s send_resolved = %v", r.Name, s.SendResolved)
			}
		}
		for _, d := range r.DiscordConfigs {
			if d.SendResolved != want {
				t.Errorf("receiver %s send_resolved = %v", r.Name, d.SendResolved)
			}
		}
	}
}

// TestRenderSeverityNoChannelTakesEndsThere: an alert whose severity no
// channel takes ends at the blackhole, and does not fall through to the
// info route's channels.
func TestRenderSeverityNoChannelTakesEndsThere(t *testing.T) {
	a := mustParse(t, `monitor {
	channel ops ntfy {secret.NOTIFY_OPS_URL} severity critical
	operator ops
	heartbeat {secret.NOTIFY_HC_URL}
}`)
	r, err := a.resolve(testTrust(), testSecrets())
	if err != nil {
		t.Fatal(err)
	}
	cfg, _, _ := render(r, testStateDir)
	var c amConfig
	if err := yaml.Unmarshal(cfg, &c); err != nil {
		t.Fatal(err)
	}
	for _, sev := range []string{SeverityWarning, SeverityInfo} {
		if g := reach(c.Route, labelSet("alertname=x_failed", "kind=event", "severity="+sev)); !slices.Equal(g, []string{"blackhole"}) {
			t.Errorf("a %s → %v", sev, g)
		}
	}
	if g := reach(c.Route, labelSet("alertname=x_failed", "kind=event", "severity=critical")); !slices.Equal(g, []string{"event-critical-ops"}) {
		t.Errorf("a critical → %v", g)
	}
}

// blogBoundTwice is the full block and trust with blog bound to bob
// too, by a second key.
func blogBoundTwice(t *testing.T) (string, map[string][]TrustSource) {
	t.Helper()
	const aliceBind = "\tbind local:/etc/motel/alice.pub alice\n"
	trust := testTrust()
	trust["blog"] = append(trust["blog"], fakeSource{label: "local:/etc/motel/carl.pub"})
	return fullWith(t, aliceBind, aliceBind+"\tbind local:/etc/motel/carl.pub bob\n"), trust
}

// TestRenderReachesEachChannelOnce: three cases the full block does not
// have. An app with two channels of its own is told at both; a bound
// channel that is also the operator's is sent an alert once; a severity
// that an app's channel takes and none of the operator's does reaches
// that channel for that app and no one else.
func TestRenderReachesEachChannelOnce(t *testing.T) {
	both := fullWith(t, "operator ops pager\n", "operator ops pager alice\n")
	appOnly := `monitor {
	channel ops ntfy {secret.NOTIFY_OPS_URL} severity critical
	channel alice json {secret.NOTIFY_ALICE_URL}
	operator ops
	bind local:/etc/motel/alice.pub alice
}`
	two, trust := blogBoundTwice(t)
	for _, c := range []struct {
		name, block, app, severity string
		want                       []string // channels, "" the blackhole
	}{
		{"two of its own", two, "blog", SeverityCritical, []string{"ops", "pager", "alice", "bob"}},
		{"two of its own", two, "blog", SeverityWarning, []string{"ops", "alice", "bob"}},
		{"two of its own", two, "blog", SeverityInfo, []string{"ops", "alice"}},
		{"two of its own", two, "wiki", SeverityWarning, []string{"ops", "alice"}},
		{"both", both, "blog", SeverityCritical, []string{"ops", "pager", "alice"}},
		{"both", both, "blog", SeverityWarning, []string{"ops", "alice"}},
		{"both", both, "wiki", SeverityInfo, []string{"ops", "alice"}},
		{"both", both, "shop", SeverityCritical, []string{"ops", "pager", "alice", "bob"}},
		{"both", both, "", SeverityCritical, []string{"ops", "pager", "alice"}},
		{"app only", appOnly, "blog", SeverityCritical, []string{"ops", "alice"}},
		{"app only", appOnly, "blog", SeverityWarning, []string{"alice"}},
		{"app only", appOnly, "blog", SeverityInfo, []string{"alice"}},
		{"app only", appOnly, "shop", SeverityWarning, []string{""}},
		{"app only", appOnly, "", SeverityWarning, []string{""}},
		{"app only", appOnly, "", SeverityInfo, []string{""}},
	} {
		tree, _ := renderTree(t, c.block, trust)
		for _, kind := range []string{kindEvent, kindState} {
			var want []string
			for _, ch := range c.want {
				if ch == "" {
					want = append(want, "blackhole")
				} else {
					want = append(want, kind+"-"+c.severity+"-"+ch)
				}
			}
			if got := reach(tree, labelSet("alertname=x", "kind="+kind, "app="+c.app, "severity="+c.severity)); !slices.Equal(got, want) {
				t.Errorf("%s: a %s %s of app %q → %v, want %v", c.name, c.severity, kind, c.app, got, want)
			}
		}
	}
}

// pairsAt is an alert's pairs at the receivers of the channels named.
func pairsAt(tree amRoute, receivers map[string][]string, labels map[string]string, channels ...string) []pair {
	return slices.DeleteFunc(pairs(tree, labels, "", ""), func(p pair) bool {
		return !slices.ContainsFunc(receivers[p.receiver], func(ch string) bool { return slices.Contains(channels, ch) })
	})
}

// TestRenderOperatorRoutesStayAcrossAppsAndBindings: an alert's pairs
// at the operator's channels are the same whichever apps and bindings
// the block has. At another route Alertmanager's notification log can
// be without an entry for the alert, which can then be sent again if it
// fires, and lose its recovery if it has ended (#629;
// TestAlertmanagerTellsTheRecoveryOfADroppedApp runs it).
func TestRenderOperatorRoutesStayAcrossAppsAndBindings(t *testing.T) {
	noBlog := testTrust()
	delete(noBlog, "blog")
	two, twoTrust := blogBoundTwice(t)
	full, receivers := renderTree(t, fullBlock, testTrust())
	for _, c := range []struct {
		name, block string
		trust       map[string][]TrustSource
	}{
		{"blog dropped", fullBlock, noBlog},
		{"blog's only binding taken", fullWith(t, "\tbind local:/etc/motel/alice.pub alice\n", ""), testTrust()},
		{"a second binding of blog's given", two, twoTrust},
	} {
		tree, recv := renderTree(t, c.block, c.trust)
		for _, app := range []string{"", "blog", "shop", "wiki", "nobody"} {
			for _, kind := range []string{kindEvent, kindState} {
				for sev, n := range map[string]int{SeverityCritical: 2, SeverityWarning: 1, SeverityInfo: 1} {
					labels := labelSet("alertname=x", "kind="+kind, "app="+app, "severity="+sev)
					was, is := pairsAt(full, receivers, labels, "ops", "pager"), pairsAt(tree, recv, labels, "ops", "pager")
					if len(was) != n || !slices.Equal(was, is) {
						t.Errorf("%s: a %s %s of app %q at the operator's channels: %v, was %v (want %d, unchanged)", c.name, sev, kind, app, is, was, n)
					}
				}
			}
		}
	}
}

// TestRenderAnAppsOwnRouteNamesItAlone: another app's coming or going
// moves nothing at an app's own channel, one the two share included.
func TestRenderAnAppsOwnRouteNamesItAlone(t *testing.T) {
	noWiki := testTrust()
	delete(noWiki, "wiki")
	another := testTrust()
	another["about"] = []TrustSource{fakeSource{label: "local:/etc/motel/alice.pub"}}
	for name, trust := range map[string]map[string][]TrustSource{"the full block": testTrust(), "wiki dropped": noWiki, "an app added": another} {
		tree, receivers := renderTree(t, fullBlock, trust)
		for _, kind := range []string{kindEvent, kindState} {
			for sev, matcher := range map[string]string{SeverityCritical: `severity="critical"`, SeverityWarning: `severity="warning"`, SeverityInfo: ""} {
				want := []pair{{fmt.Sprintf(`/{}/{kind=%q}/{%s}/{app="blog"}`, kind, matcher), kind + "-" + sev + "-alice"}}
				got := pairsAt(tree, receivers, labelSet("alertname=x", "kind="+kind, "app=blog", "severity="+sev), "alice")
				if !slices.Equal(got, want) {
					t.Errorf("%s: blog's %s %s at alice: %v, want %v", name, sev, kind, got, want)
				}
			}
		}
	}
}

// TestRenderABoundChannelMovesWithTheOperatorLine is an accepted
// residual (DESIGN-notify.md): put on the operator line or taken off
// it, a bound channel hears its apps' alerts at another route, so what
// fires is told again there.
func TestRenderABoundChannelMovesWithTheOperatorLine(t *testing.T) {
	off, offRecv := renderTree(t, fullBlock, testTrust())
	on, onRecv := renderTree(t, fullWith(t, "operator ops pager\n", "operator ops pager alice\n"), testTrust())
	for _, app := range []string{"blog", "wiki"} {
		for _, kind := range []string{kindEvent, kindState} {
			labels := labelSet("alertname=x", "kind="+kind, "app="+app, "severity=warning")
			was, is := pairsAt(off, offRecv, labels, "alice"), pairsAt(on, onRecv, labels, "alice")
			if len(was) != 1 || len(is) != 1 || was[0].receiver != is[0].receiver || was[0].route == is[0].route {
				t.Errorf("%s's %s at alice: %v off the operator line, %v on it, want one receiver under two routes", app, kind, was, is)
			}
		}
	}
}

// TestRenderMarksResolvedAlertsInText: Slack and Discord get motel's
// text, not the payload; a grouped notification names which alerts in
// it have resolved.
func TestRenderMarksResolvedAlertsInText(t *testing.T) {
	if !strings.Contains(msgText, `if eq .Status "resolved"`) || !strings.Contains(msgText, "[RESOLVED]") {
		t.Fatalf("msgText = %s", msgText)
	}
	cfg, _, _ := renderFull(t)
	if !bytes.Contains(cfg, []byte("[RESOLVED]")) {
		t.Fatal("the rendered config does not carry it")
	}
}

// TestRenderSlackColourAndNoDeadLink: Slack's colour follows the
// severity, not danger for everything firing; neither its title nor
// its fallback links to Alertmanager's external URL, where nothing
// listens.
func TestRenderSlackColourAndNoDeadLink(t *testing.T) {
	tmpl := template.Must(template.New("c").Parse(slackColor))
	for _, c := range []struct{ status, sev, want string }{
		{"firing", SeverityCritical, "danger"},
		{"firing", SeverityWarning, "warning"},
		{"firing", SeverityInfo, "#439FE0"},
		{"firing", "", "#439FE0"},
		{"resolved", SeverityCritical, "good"},
	} {
		var b strings.Builder
		data := struct {
			Status       string
			CommonLabels map[string]string
		}{c.status, map[string]string{"severity": c.sev}}
		if err := tmpl.Execute(&b, data); err != nil || b.String() != c.want {
			t.Errorf("%s %s: %q, %v; want %q", c.status, c.sev, b.String(), err, c.want)
		}
	}
	cfg, _, _ := renderFull(t)
	var c amConfig
	if err := yaml.Unmarshal(cfg, &c); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, r := range c.Receivers {
		for _, s := range r.SlackConfigs {
			n++
			if s.TitleLink != "" || s.Fallback != msgTitle || s.Color != slackColor {
				t.Errorf("%s: %+v", r.Name, s)
			}
		}
	}
	if n == 0 || !bytes.Contains(cfg, []byte(`title_link: ""`)) {
		t.Fatal("no slack config with an empty title_link: Alertmanager's default would link to :9093")
	}
}

// TestRenderNtfyPriority: an ntfy channel's message carries the
// receiver's severity as ntfy's priority, so a critical pages; json
// channels, the same integration, carry no header.
func TestRenderNtfyPriority(t *testing.T) {
	cfg, _, _ := renderFull(t)
	var c amConfig
	if err := yaml.Unmarshal(cfg, &c); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		// pager is ntfy, critical alone; bob is json.
		"event-critical-pager": "5",
		"state-critical-pager": "5",
		"ch-pager":             "4", // ChannelFailed's warning, and a test at it
		"fallback-pager":       "",
		"event-critical-bob":   "",
		"state-critical-bob":   "",
		"state-warning-bob":    "",
	}
	got := map[string]string{}
	for _, r := range c.Receivers {
		for _, w := range r.WebhookConfigs {
			p := ""
			if w.HTTPConfig != nil {
				p = strings.Join(w.HTTPConfig.Headers["X-Priority"].Values, ",")
			}
			got[r.Name] = p
		}
	}
	for k, p := range want {
		if g, ok := got[k]; !ok || g != p {
			t.Errorf("%s: X-Priority %q (present %v), want %q", k, g, ok, p)
		}
	}
	for k, p := range got {
		if strings.HasSuffix(k, "-bob") && p != "" {
			t.Errorf("a json channel carries X-Priority %q (%s)", p, k)
		}
	}
	if ntfyPriority[SeverityWarning] != "4" || ntfyPriority[SeverityInfo] != "" {
		t.Errorf("priorities = %v", ntfyPriority)
	}
}

func TestRenderPlumbingFirstAndInhibition(t *testing.T) {
	cfg, _, _ := renderFull(t)
	var c amConfig
	if err := yaml.Unmarshal(cfg, &c); err != nil {
		t.Fatal(err)
	}
	var first []string
	for _, r := range c.Route.Routes {
		first = append(first, strings.Join(r.Matchers, ","))
	}
	want := []string{`alertname="Watchdog"`, `notify_channel=~".+"`, `alertname="deploy_in_progress"`,
		`kind="state",alertname="disk_low"`, `kind="event"`, `kind="state"`, ``}
	if !slices.Equal(first, want) {
		t.Fatalf("top-level routes = %q\nwant %q", first, want)
	}
	// continue is a channel's leaf's alone: on any other route an alert
	// would reach a second route's channels too. A leaf has no matcher,
	// or an app's own channel's has the app's.
	var walk func(rt amRoute, depth int)
	walk = func(rt amRoute, depth int) {
		leaf := len(rt.Matchers) == 0 || len(rt.Matchers) == 1 && strings.HasPrefix(rt.Matchers[0], `app="`)
		if rt.Continue && (len(rt.Routes) > 0 || !leaf || rt.Receiver == "") {
			t.Errorf("continue on a route that is not a channel's leaf: %+v", rt)
		}
		for _, c := range rt.Routes {
			walk(c, depth+1)
		}
	}
	walk(c.Route, 0)
	if c.Route.Receiver != "blackhole" {
		t.Errorf("root receiver %q", c.Route.Receiver)
	}
	ev := c.Route.Routes[4]
	if !slices.Equal(ev.GroupBy, []string{"..."}) || ev.GroupWait != "0s" {
		t.Errorf("event route group_by %v group_wait %s", ev.GroupBy, ev.GroupWait)
	}
	if len(c.InhibitRules) != 1 || strings.Contains(strings.Join(c.InhibitRules[0].TargetMatchers, ""), "severity") {
		t.Errorf("inhibit rules = %+v", c.InhibitRules)
	}
}

// amtool is Debian's prometheus-alertmanager's; the tests that need it
// skip without it. `make test` runs in golang:trixie, which lacks it;
// e2e's image has it, and so does a dev container after
// `apt-get install prometheus-alertmanager`.
func amtool(t *testing.T) string {
	t.Helper()
	p, err := exec.LookPath("amtool")
	if err != nil {
		t.Skip("amtool is not installed (Debian: prometheus-alertmanager)")
	}
	return p
}

func writeRendered(t *testing.T) string {
	t.Helper()
	a := mustParse(t, fullBlock)
	r, err := a.resolve(testTrust(), testSecrets())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	cfg, files, _ := render(r, dir)
	if _, _, err := writeState(dir, cfg, files); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, ConfigName)
}

func TestRenderPassesAmtoolCheckConfig(t *testing.T) {
	tool := amtool(t)
	cfg := writeRendered(t)
	out, err := exec.Command(tool, "check-config", cfg).CombinedOutput()
	if err != nil {
		t.Fatalf("amtool check-config: %v\n%s", err, out)
	}
	if !bytes.Contains(out, []byte("SUCCESS")) {
		t.Fatalf("amtool check-config said:\n%s", out)
	}
}

// TestRenderRoutesWithAmtool asks Alertmanager's own router where each
// alert motel posts goes, which is the route tree's whole contract:
// plumbing to its own receivers, an app alert to one receiver for each
// channel of the operator's and the app's, a box alert to one for each
// of the operator's, nothing to the fallback.
func TestRenderRoutesWithAmtool(t *testing.T) {
	tool := amtool(t)
	cfg := writeRendered(t)
	cases := []struct {
		labels []string
		want   string
	}{
		{[]string{"alertname=Watchdog", "severity=none"}, "heartbeat"},
		{[]string{"alertname=ChannelFailed", "notify_channel=pager", "severity=warning"}, "ch-pager"},
		// The read-only copy: route 2, no leaf, its blackhole.
		{[]string{"alertname=ChannelFailed", "notify_channel=-", "severity=warning", "subject=box", "integration=slack", "suspects=ops"}, "blackhole"},
		{[]string{"alertname=NotifyTest", "notify_channel=alice", "severity=info"}, "ch-alice"},
		{[]string{"alertname=deploy_in_progress", "kind=mute", "app=blog", "severity=none"}, "blackhole"},
		{[]string{"alertname=deploy_failed", "kind=event", "app=blog", "severity=warning"}, "event-warning-ops,event-warning-alice"},
		{[]string{"alertname=deploy_succeeded", "kind=event", "app=shop", "severity=info"}, "event-info-ops"},
		{[]string{"alertname=backup_stale", "kind=event", "subject=box", "severity=critical"}, "event-critical-ops,event-critical-pager"},
		{[]string{"alertname=watchdog_throttled", "kind=state", "app=blog", "severity=critical"}, "state-critical-ops,state-critical-pager,state-critical-alice"},
		{[]string{"alertname=relaunch_refused", "kind=state", "app=wiki", "severity=critical"}, "state-critical-ops,state-critical-pager,state-critical-alice"},
		{[]string{"alertname=disk_low", "kind=state", "subject=box", "severity=warning"}, "state-warning-ops"},
		{[]string{"alertname=cert_failed", "kind=state", "subject=box", "severity=warning"}, "state-warning-ops"},
		{[]string{"alertname=x_failed", "kind=event", "app=shop", "severity=critical"}, "event-critical-ops,event-critical-pager,event-critical-bob"},
		// bob, shop's, takes warnings and up: shop's info is ops' alone.
		{[]string{"alertname=x_done", "kind=state", "app=shop", "severity=info"}, "state-info-ops"},
		// An app with no bindings of its own (none here) or a name no
		// route knows: the operator's, on the kind's own receivers.
		{[]string{"alertname=watchdog_throttled", "kind=state", "app=nobody", "severity=critical"}, "state-critical-ops,state-critical-pager"},
		{[]string{"alertname=x"}, "fallback-ops,fallback-pager"},
	}
	for _, c := range cases {
		args := append([]string{"config", "routes", "test", "--config.file=" + cfg}, c.labels...)
		out, err := exec.Command(tool, args...).Output() // stdout: a warning about --alertmanager.url goes to stderr
		got := strings.TrimSpace(string(out))
		if err != nil || got != c.want {
			t.Errorf("%v → %q (%v), want %q", c.labels, got, err, c.want)
		}
	}
}

// runAlertmanager starts Alertmanager on the config in dir, on a
// loopback port and with no gossip, and stops it at the test's end.
// fail stops it and fails the test with what it said.
func runAlertmanager(t *testing.T, bin, dir string) (base string, fail func(format string, args ...any)) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	ctx, cancel := context.WithCancel(context.Background())
	var out bytes.Buffer
	cmd := exec.CommandContext(ctx, bin, "--config.file="+filepath.Join(dir, ConfigName),
		"--storage.path="+t.TempDir(), "--web.listen-address="+addr, "--cluster.listen-address=")
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	stop := sync.OnceFunc(func() {
		cancel()
		_ = cmd.Wait()
	})
	t.Cleanup(stop)
	return "http://" + addr, func(format string, args ...any) {
		t.Helper()
		stop()
		t.Fatalf(format+"\nAlertmanager said:\n%s", append(args, out.String())...)
	}
}

// postUntilTaken posts a JSON list of alerts until Alertmanager answers
// 200, for 15 s: it may still be starting.
func postUntilTaken(base, alerts string) error {
	for deadline := time.Now().Add(15 * time.Second); ; {
		resp, err := http.Post(base+"/api/v2/alerts", "application/json", strings.NewReader(alerts))
		if err == nil {
			var b bytes.Buffer
			_, _ = b.ReadFrom(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
			err = fmt.Errorf("%s: %s", resp.Status, b.String())
		}
		if time.Now().After(deadline) {
			return err
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// TestAlertmanagerFollowsNoRedirect runs Debian's Alertmanager on the
// full block's render with every URL pointed at a stub that answers 307
// to a second one on loopback, and posts one alert to each receiver
// kind: the heartbeat's and bob's webhooks, ops' Slack, alice's
// Discord, and pager's ntfy, which has an http_config of its own. Each
// must fail at the stub and none reach the second: what
// TestRenderFollowsNoRedirect reads in the YAML, asked of Alertmanager,
// whose next release could merge http_config differently.
func TestAlertmanagerFollowsNoRedirect(t *testing.T) {
	// Debian ships both in one package; it skips without either, and
	// e2e/metrics/run.sh fails a skip.
	amtool(t)
	bin, err := exec.LookPath("prometheus-alertmanager")
	if err != nil {
		t.Skip("prometheus-alertmanager is not installed (Debian: prometheus-alertmanager)")
	}
	var mu sync.Mutex
	hit, landed := map[string]bool{}, []string{}
	land := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		landed = append(landed, r.URL.Path)
		mu.Unlock()
	}))
	defer land.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hit[strings.TrimPrefix(r.URL.Path, "/")] = true
		mu.Unlock()
		http.Redirect(w, r, land.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()

	a := mustParse(t, fullBlock)
	r, err := a.resolve(testTrust(), testSecrets())
	if err != nil {
		t.Fatal(err)
	}
	for key := range r.urls {
		r.urls[key] = redirect.URL + "/" + key
	}
	dir := t.TempDir()
	cfg, files, _ := render(r, dir)
	if _, _, err := writeState(dir, cfg, files); err != nil {
		t.Fatal(err)
	}

	base, fail := runAlertmanager(t, bin, dir)

	alerts := `{"labels":{"alertname":"Watchdog","severity":"none"}}`
	for _, ch := range r.order {
		alerts += `,{"labels":{"alertname":"NotifyTest","notify_channel":"` + ch + `","severity":"info"}}`
	}
	if err := postUntilTaken(base, "["+alerts+"]"); err != nil {
		fail("Alertmanager took no alerts: %v", err)
	}

	// Every receiver's notification counted failed: none is in flight,
	// so one that followed would have landed by now. One that lands ends
	// the wait at once.
	followed := func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(landed) > 0
	}
	failed := func() float64 {
		resp, err := http.Get(base + "/metrics")
		if err != nil {
			return 0
		}
		defer func() { _ = resp.Body.Close() }()
		var b bytes.Buffer
		_, _ = b.ReadFrom(resp.Body)
		n := 0.0
		for _, line := range strings.Split(b.String(), "\n") {
			if strings.HasPrefix(line, "alertmanager_notifications_failed_total{") {
				var v float64
				if _, err := fmt.Sscan(line[strings.LastIndex(line, " ")+1:], &v); err == nil {
					n += v
				}
			}
		}
		return n
	}
	// One notification for each alert posted; the Watchdog's only with
	// a heartbeat, which the full block has.
	want := float64(len(r.order))
	if r.heartbeat != "" {
		want++
	}
	for deadline := time.Now().Add(30 * time.Second); failed() < want && !followed(); {
		if time.Now().After(deadline) {
			mu.Lock()
			h, ld := len(hit), slices.Clone(landed)
			mu.Unlock()
			fail("after 30 s: %v failed notifications, want %v; %d of %d URLs reached, %v followed to the second stub", failed(), want, h, len(r.urls), ld)
		}
		time.Sleep(200 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	for key := range r.urls {
		if !hit[key] {
			t.Errorf("nothing was sent to %s's URL", key)
		}
	}
	if len(landed) != 0 {
		t.Errorf("Alertmanager followed the redirect to %v", landed)
	}
}

// TestAlertmanagerTellsTheRecoveryOfADroppedApp runs Debian's
// Alertmanager through a reload that drops an app one of whose state
// alerts was told as firing (#629): the operator's channel is told the
// recovery, and not the alert a second time. moteld posts the end just
// after the reload and races the new groups' first flush. Here the end
// is posted first, the order in which an alert under a new route is
// never told ended.
func TestAlertmanagerTellsTheRecoveryOfADroppedApp(t *testing.T) {
	// It skips without the package, and e2e/metrics/run.sh, which lists
	// every test that calls amtool, fails a skip.
	amtool(t)
	bin, err := exec.LookPath("prometheus-alertmanager")
	if err != nil {
		t.Skip("prometheus-alertmanager is not installed (Debian: prometheus-alertmanager)")
	}
	var mu sync.Mutex
	sent := map[string][]string{} // a channel's secret → the status of each alert it was sent
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Alerts []struct {
				Status string `json:"status"`
			} `json:"alerts"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("a notification that is not JSON: %v", err)
		}
		mu.Lock()
		defer mu.Unlock()
		key := strings.TrimPrefix(r.URL.Path, "/")
		for _, a := range body.Alerts {
			sent[key] = append(sent[key], a.Status)
		}
	}))
	defer sink.Close()

	dir := t.TempDir()
	write := func(trust map[string][]TrustSource) {
		t.Helper()
		r, err := mustParse(t, `monitor {
	channel ops json {secret.NOTIFY_OPS_URL}
	channel alice json {secret.NOTIFY_ALICE_URL}
	operator ops
	bind local:/etc/motel/alice.pub alice
}`).resolve(trust, testSecrets())
		if err != nil {
			t.Fatal(err)
		}
		for key := range r.urls {
			r.urls[key] = sink.URL + "/" + key
		}
		cfg, files, _ := render(r, dir)
		if _, _, err := writeState(dir, cfg, files); err != nil {
			t.Fatal(err)
		}
	}
	write(testTrust())
	base, fail := runAlertmanager(t, bin, dir)

	// Older than the state routes' group_wait, so a new group flushes it
	// at once.
	began := time.Now().Add(-time.Minute)
	post := func(endsAt time.Time) {
		t.Helper()
		ev := Event{Name: "relaunch_refused", Kind: kindState, Severity: SeverityCritical, App: "blog", Source: "liveswap", Summary: "blog is down"}
		b, err := json.Marshal([]amAlert{stateAlertFor(ev, began, endsAt)})
		if err != nil {
			t.Fatal(err)
		}
		if err := postUntilTaken(base, string(b)); err != nil {
			fail("Alertmanager took no alert: %v", err)
		}
	}
	wait := func(when, key string, want ...string) {
		t.Helper()
		for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(100 * time.Millisecond) {
			mu.Lock()
			got := slices.Clone(sent[key])
			mu.Unlock()
			if slices.Equal(got, want) {
				return
			}
			if time.Now().After(deadline) {
				fail("%s: %s was sent %v, want %v", when, key, got, want)
			}
		}
	}
	post(time.Time{})
	wait("blog's alert fires", "NOTIFY_OPS_URL", "firing")
	wait("blog's alert fires", "NOTIFY_ALICE_URL", "firing")
	// Alertmanager logs a notification once its answer is back, and a
	// reload before that would leave no entry under any route.
	time.Sleep(time.Second)

	post(time.Now())
	noBlog := testTrust()
	delete(noBlog, "blog")
	write(noBlog)
	resp, err := http.Post(base+"/-/reload", "", nil)
	if err != nil {
		fail("the reload: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fail("the reload: %s", resp.Status)
	}
	wait("the reload dropped blog", "NOTIFY_OPS_URL", "firing", "resolved")
}

func TestWriteStateNotSetUp(t *testing.T) {
	_, _, err := writeState(filepath.Join(t.TempDir(), "missing"), []byte("x"), nil)
	if !errors.Is(err, errNotSetUp) {
		t.Fatalf("err = %v", err)
	}
}

func TestWriteStateModesStaleFilesAndNoChange(t *testing.T) {
	dir := t.TempDir()
	// A URL file from a channel since removed, and an operator's own
	// file, which is not motel's to remove.
	for _, n := range []string{"url-NOTIFY_GONE_URL", "README"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("old"), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{"url-NOTIFY_OPS_URL": "https://ntfy.sh/ops"}
	changed, prev, err := writeState(dir, []byte("cfg-1\n"), files)
	if err != nil || !changed || prev != nil {
		t.Fatalf("first write: changed %v prev %q err %v", changed, prev, err)
	}
	for _, n := range []string{ConfigName, "url-NOTIFY_OPS_URL"} {
		st, err := os.Stat(filepath.Join(dir, n))
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != 0o640 {
			t.Errorf("%s mode %v", n, st.Mode().Perm())
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "url-NOTIFY_GONE_URL")); !os.IsNotExist(err) {
		t.Errorf("a stale URL file was kept: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "README")); err != nil {
		t.Errorf("a file that is not motel's was removed: %v", err)
	}
	changed, prev, err = writeState(dir, []byte("cfg-1\n"), files)
	if err != nil || changed || string(prev) != "cfg-1\n" {
		t.Fatalf("unchanged write: changed %v prev %q err %v", changed, prev, err)
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp-") {
			t.Errorf("a temporary was left: %s", e.Name())
		}
	}
}

// fakeAM is an Alertmanager stand-in on a unix socket.
type fakeAM struct {
	mu       sync.Mutex
	reloads  int
	posts    [][]byte
	status   int // for /-/reload and /api/v2/alerts; 0 = 200
	metrics  string
	listener net.Listener
}

func startFakeAM(t *testing.T) (*fakeAM, string) {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "am.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeAM{listener: l}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		code := f.status
		if code == 0 {
			code = http.StatusOK
		}
		switch r.URL.Path {
		case "/-/reload":
			f.reloads++
			w.WriteHeader(code)
			if code != http.StatusOK {
				_, _ = w.Write([]byte("failed to reload config: yaml: bad"))
			}
		case "/api/v2/alerts":
			var b bytes.Buffer
			_, _ = b.ReadFrom(r.Body)
			f.posts = append(f.posts, b.Bytes())
			w.WriteHeader(code)
		case "/metrics":
			_, _ = w.Write([]byte(f.metrics))
		default:
			http.NotFound(w, r)
		}
	})}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })
	return f, sock
}

func TestApplyReloadsAndRollsBack(t *testing.T) {
	f, sock := startFakeAM(t)
	am := newAMClient(sock)
	dir := t.TempDir()
	ctx := context.Background()
	reloaded, err := apply(ctx, dir, []byte("good\n"), nil, am)
	if err != nil || !reloaded || f.reloads != 1 {
		t.Fatalf("first apply: reloaded %v err %v reloads %d", reloaded, err, f.reloads)
	}
	// Nothing changed: no write, no reload.
	if reloaded, err := apply(ctx, dir, []byte("good\n"), nil, am); err != nil || reloaded || f.reloads != 1 {
		t.Fatalf("unchanged apply: reloaded %v err %v reloads %d", reloaded, err, f.reloads)
	}
	// Refused: the previous file is put back for Alertmanager's next start.
	f.mu.Lock()
	f.status = http.StatusBadRequest
	f.mu.Unlock()
	_, err = apply(ctx, dir, []byte("bad\n"), nil, am)
	var refused *amStatusError
	if !errors.As(err, &refused) || !strings.Contains(err.Error(), "failed to reload config") {
		t.Fatalf("refused apply: err = %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, ConfigName)); string(got) != "good\n" {
		t.Fatalf("after a refused reload the file is %q", got)
	}
}

func TestApplyWithoutAlertmanagerRunning(t *testing.T) {
	dir := t.TempDir()
	am := newAMClient(filepath.Join(t.TempDir(), "no.sock"))
	reloaded, err := apply(context.Background(), dir, []byte("cfg\n"), nil, am)
	if err != nil || reloaded {
		t.Fatalf("reloaded %v err %v", reloaded, err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, ConfigName)); string(got) != "cfg\n" {
		t.Fatalf("file = %q: written for Alertmanager's next start", got)
	}
}

// TestApplyRetriesAnUnansweredReload: a reload Alertmanager did not
// answer is an error, and the next load asks again though the file has
// not changed since.
func TestApplyRetriesAnUnansweredReload(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(t.TempDir(), "hung.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { _ = c.Close() })
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if _, err := apply(ctx, dir, []byte("cfg\n"), nil, newAMClient(sock)); !errors.Is(err, errUnanswered) {
		t.Fatalf("a hung Alertmanager: err = %v", err)
	}
	f, good := startFakeAM(t)
	reloaded, err := apply(context.Background(), dir, []byte("cfg\n"), nil, newAMClient(good))
	if err != nil || !reloaded || f.reloads != 1 {
		t.Fatalf("the next load: reloaded %v err %v reloads %d", reloaded, err, f.reloads)
	}
}

// TestRenderHeartbeatRepeatsEveryFlush: Alertmanager re-sends at a flush
// only when the last send was more than repeat_interval ago, stamped
// after the send returned; a repeat equal to the group interval skips
// every other flush.
func TestRenderHeartbeatRepeatsEveryFlush(t *testing.T) {
	cfg, _, _ := renderFull(t)
	var c amConfig
	if err := yaml.Unmarshal(cfg, &c); err != nil {
		t.Fatal(err)
	}
	hb := c.Route.Routes[0]
	if hb.Receiver != "heartbeat" {
		t.Fatalf("first route = %+v", hb)
	}
	interval, err1 := time.ParseDuration(hb.GroupInterval)
	repeat, err2 := time.ParseDuration(hb.RepeatInterval)
	if err1 != nil || err2 != nil {
		t.Fatalf("durations %q %q", hb.GroupInterval, hb.RepeatInterval)
	}
	if interval != 5*time.Minute || repeat >= interval {
		t.Fatalf("group_interval %v, repeat_interval %v: want a 5m interval and a repeat under it", interval, repeat)
	}
}

// routeOf is where Alertmanager's routing sends labels on the rendered
// tree cfg: a route's children in order, the first that matches taken
// and the next ones too while each matched one says continue, and the
// route's own receiver (or the one it inherits) when no child matches.
// The matchers are the forms render writes: name="v" and name=~"re".
func routeOf(t *testing.T, cfg []byte, labels map[string]string) []string {
	t.Helper()
	var c amConfig
	if err := yaml.Unmarshal(cfg, &c); err != nil {
		t.Fatal(err)
	}
	matchRe := regexp.MustCompile(`^([a-z_]+)(=~|=)(".*")$`)
	matches := func(ms []string) bool {
		for _, m := range ms {
			p := matchRe.FindStringSubmatch(m)
			if p == nil {
				t.Fatalf("a matcher render does not write: %s", m)
			}
			v, err := strconv.Unquote(p[3])
			if err != nil {
				t.Fatalf("matcher %s: %v", m, err)
			}
			got := labels[p[1]]
			if p[2] == "=" && got != v || p[2] == "=~" && !regexp.MustCompile("^(?:"+v+")$").MatchString(got) {
				return false
			}
		}
		return true
	}
	var walk func(r amRoute, inherited string) []string
	walk = func(r amRoute, inherited string) []string {
		recv := r.Receiver
		if recv == "" {
			recv = inherited
		}
		var out []string
		for _, ch := range r.Routes {
			if !matches(ch.Matchers) {
				continue
			}
			out = append(out, walk(ch, recv)...)
			if !ch.Continue {
				break
			}
		}
		if len(out) == 0 {
			out = []string{recv}
		}
		return out
	}
	return walk(c.Route, "")
}

// TestRenderReadOnlyCopyReachesNoChannel: on every tree render writes,
// the one-channel box's, four channels', one with apps and bindings, one
// with no heartbeat line, the read-only ChannelFailed (any integration,
// any suspects) reaches the blackhole alone, a receiver with no
// integration: no channel is told it, and no counter moves for it. The
// walk is checked against what amtool says of the same tree
// (TestRenderRoutesWithAmtool) on the addressed copies.
func TestRenderReadOnlyCopyReachesNoChannel(t *testing.T) {
	noHeartbeat := strings.Replace(oneChannelBlock, "\theartbeat {secret.NOTIFY_HC_URL}\n", "", 1)
	for name, block := range map[string]string{"full": fullBlock, "one channel": oneChannelBlock, "four channels": fourChannelBlock, "no heartbeat": noHeartbeat} {
		a := mustParse(t, block)
		r, err := a.resolve(testTrust(), testSecrets())
		if err != nil {
			t.Fatal(err)
		}
		cfg, _, receivers := render(r, testStateDir)
		var c amConfig
		if err := yaml.Unmarshal(cfg, &c); err != nil {
			t.Fatal(err)
		}
		for _, rc := range c.Receivers {
			if rc.Name == "blackhole" && (len(rc.WebhookConfigs)+len(rc.SlackConfigs)+len(rc.DiscordConfigs) != 0) {
				t.Fatalf("%s: the blackhole has an integration: %+v", name, rc)
			}
		}
		if _, ok := receivers["blackhole"]; ok {
			t.Fatalf("%s: the blackhole is a channel's receiver, whose deliveries would end a hold", name)
		}
		for _, n := range r.order {
			got := routeOf(t, cfg, map[string]string{"alertname": alertChannelFailed, labelChannel: n, "severity": SeverityWarning, "subject": "box"})
			if !slices.Equal(got, []string{"ch-" + n}) {
				t.Fatalf("%s: the copy addressed to %s goes to %v", name, n, got)
			}
			for _, in := range []string{"webhook", "slack", "discord"} {
				for _, sus := range []string{n, "", n + ",other"} {
					l := map[string]string{"alertname": alertChannelFailed, labelChannel: readOnlyChannel, "severity": SeverityWarning,
						"subject": "box", "integration": in, "suspects": sus}
					if got := routeOf(t, cfg, l); !slices.Equal(got, []string{"blackhole"}) {
						t.Fatalf("%s: the read-only copy %v goes to %v", name, l, got)
					}
				}
			}
		}
	}
}
