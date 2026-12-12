package main

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/caddyserver/caddy/v2/caddyconfig"

	"github.com/smallhoursorg/motel/box/proof"
)

// adapted is a Caddyfile adapted as the gate reads it.
func adapted(t *testing.T, caddyfile string) []byte {
	t.Helper()
	cfg, _, err := caddyconfig.GetAdapter("caddyfile").Adapt([]byte(caddyfile), map[string]any{"filename": "Caddyfile"})
	if err != nil {
		t.Fatalf("adapt: %v\n%s", err, caddyfile)
	}
	return cfg
}

// TestACacheBesideAWebhookIsRefused: a `cache` handler in a site that
// holds either webhook is refused, however it got there and whatever
// its knobs; one in an app's site, and the global options alone, are
// not.
func TestACacheBesideAWebhookIsRefused(t *testing.T) {
	const app = "\nblog.example.com {\n\tcache\n\treverse_proxy localhost:9\n}\n"
	for _, c := range []struct {
		name, caddyfile, want string
	}{
		{"in the site", "deploy.example.com {\n\tcache\n\tliveswap_webhook\n}\n",
			"`cache` stands beside liveswap_webhook, whose"},
		{"mode bypass", "deploy.example.com {\n\tcache {\n\t\tmode bypass\n\t}\n\tliveswap_webhook\n}\n",
			"`cache` stands beside liveswap_webhook, whose"},
		{"default_cache_control", "deploy.example.com {\n\tcache {\n\t\tdefault_cache_control \"public, max-age=60\"\n\t}\n\tliveswap_webhook\n}\n",
			"beside liveswap_webhook,"},
		{"a key", "deploy.example.com {\n\tcache {\n\t\tkey {\n\t\t\tdisable_query\n\t\t}\n\t}\n\tliveswap_webhook\n}\n",
			"beside liveswap_webhook,"},
		{"allowed_http_verbs", "deploy.example.com {\n\tcache {\n\t\tallowed_http_verbs GET POST\n\t}\n\tliveswap_webhook\n}\n",
			"beside liveswap_webhook,"},
		{"both webhooks", "deploy.example.com {\n\tcache\n\tliveswap_webhook\n\tbox_webhook\n}\n",
			"beside liveswap_webhook and box_webhook,"},
		{"the box channel's alone", "deploy.example.com {\n\tcache\n\tbox_webhook\n}\n",
			"beside box_webhook,"},
		{"in a route", "deploy.example.com {\n\troute {\n\t\tcache\n\t\tliveswap_webhook\n\t}\n}\n",
			"beside liveswap_webhook,"},
		{"in a handle", "deploy.example.com {\n\thandle /* {\n\t\tcache\n\t\tliveswap_webhook\n\t}\n}\n",
			"beside liveswap_webhook,"},
		{"beside the handle that holds the webhook", "deploy.example.com {\n\thandle /static/* {\n\t\tcache\n\t\tfile_server\n\t}\n\thandle {\n\t\tliveswap_webhook\n\t}\n}\n",
			"beside liveswap_webhook,"},
		{"from a snippet", "(cached) {\n\tcache\n}\ndeploy.example.com {\n\timport cached\n\tliveswap_webhook\n}\n",
			"beside liveswap_webhook,"},
		{"ordered first", "{\n\torder cache first\n}\ndeploy.example.com {\n\tcache\n\tbox_webhook\n\tliveswap_webhook\n}\n",
			"beside liveswap_webhook and box_webhook,"},
		{"through a named route", "&(cached) {\n\tcache\n\trespond ok\n}\ndeploy.example.com {\n\tinvoke cached\n\tliveswap_webhook\n}\n",
			"beside liveswap_webhook,"},
		{"a site with no host", ":8081 {\n\tcache\n\tliveswap_webhook\n}\n",
			"out of the site on :8081 (an app"},
		{"the one site of a listener with no host, a matcher on the webhook", ":8081 {\n\tcache {\n\t\tmode bypass\n\t}\n\t@hooks path /*\n\tliveswap_webhook @hooks\n}\n",
			"out of the site on :8081 (an app"},
		{"the one site of a listener with no host, an app's", ":8081 {\n\tcache\n\treverse_proxy localhost:9\n}\ndeploy.example.com {\n\tliveswap_webhook\n}\n", ""},
		{"two hosts", "deploy.example.com, hooks.example.com {\n\tcache\n\tliveswap_webhook\n}\n",
			"out of the site deploy.example.com and 1 other host (an app"},
		{"in handle_errors", ":9002 {\n\terror * 418\n\thandle_errors {\n\t\tcache {\n\t\t\tmode bypass\n\t\t}\n\t\tliveswap_webhook\n\t}\n}\n",
			"out of the site on :9002 (an app"},
		{"in a host's handle_errors", "deploy.example.com {\n\terror * 418\n\thandle_errors {\n\t\tcache\n\t\tliveswap_webhook\n\t}\n}\n",
			"out of the site deploy.example.com (an app"},
		{"an app's site", "deploy.example.com {\n\tliveswap_webhook\n\tbox_webhook\n}\n" + app, ""},
		{"an app's handle_errors", "deploy.example.com {\n\tliveswap_webhook\n}\nblog.example.com {\n\treverse_proxy localhost:9\n\thandle_errors {\n\t\tcache\n\t\trespond \"down\"\n\t}\n}\n", ""},
		{"the global options alone", "{\n\tcache {\n\t\tmode bypass\n\t\tdefault_cache_control \"public, max-age=60\"\n\t}\n}\ndeploy.example.com {\n\tliveswap_webhook\n}\n", ""},
		{"no cache", "deploy.example.com {\n\tliveswap_webhook\n}\n", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := checkCache(adapted(t, c.caddyfile))
			switch {
			case c.want == "" && err != nil:
				t.Errorf("refused: %v", err)
			case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
				t.Errorf("got %v, want %q", err, c.want)
			}
		})
	}
	// JSON no Caddyfile makes: a cache in a route that is not terminal
	// wraps the routes after it, not those before.
	for name, c := range map[string]struct {
		routes  string
		refused bool
	}{
		"a cache before the webhook":                    {`[{"handle":[{"handler":"cache"}]},{"handle":[{"handler":"liveswap_webhook"}],"terminal":true}]`, true},
		"a cache after the webhook":                     {`[{"match":[{"host":["deploy.example.com"]}],"handle":[{"handler":"liveswap_webhook"}],"terminal":true},{"handle":[{"handler":"cache"}]}]`, false},
		"a cache in a terminal site before the webhook": {`[{"match":[{"host":["blog.example.com"]}],"handle":[{"handler":"cache"}],"terminal":true},{"handle":[{"handler":"liveswap_webhook"}],"terminal":true}]`, false},
	} {
		if err := checkCache([]byte(`{"apps":{"http":{"servers":{"s":{"listen":[":443"],"routes":` + c.routes + `}}}}}`)); (err != nil) != c.refused {
			t.Errorf("%s: %v, want refused %v", name, err, c.refused)
		}
	}
	// A push's refusal keeps the end of a line past 300 bytes (box's
	// proof.BoundTail): what it keeps still says what, beside what, and
	// where, for a site of many hosts and for one long host.
	var many []string
	for i := range 12 {
		many = append(many, fmt.Sprintf("deploy%02d.hooks.example.com", i))
	}
	for name, c := range map[string]struct{ site, where string }{
		"twelve hosts": {strings.Join(many, ", "), "deploy00.hooks.example.com and 11 other hosts"},
		"a long host":  {strings.Repeat("a", 48) + ".deploy.example.com", strings.Repeat("a", 48) + ".deploy.example.com"},
	} {
		err := checkCache(adapted(t, c.site+" {\n\tcache\n\tliveswap_webhook\n\tbox_webhook\n}\n"))
		kept := proof.BoundTail(fmt.Sprint(err)) // box's errorLine takes "Error: " off first
		for _, want := range []string{"`cache` stands beside liveswap_webhook and box_webhook", "take `cache` out of the site " + c.where + " ("} {
			if !strings.Contains(kept, want) {
				t.Errorf("%s, as a push's refusal keeps it: %q, want %q in it", name, kept, want)
			}
		}
	}
	if err := checkCache([]byte("{")); err != nil {
		t.Errorf("not JSON: %v", err)
	}
}

// TestTheGateRefusesACacheBesideAWebhook: through the gate, from a
// Caddyfile, validate and reload refuse it and run serves it, each
// saying why, as for the gate's other refusals.
func TestTheGateRefusesACacheBesideAWebhook(t *testing.T) {
	config, _ := dirs(t)
	write(t, config+"/Caddyfile", "{\n\tadmin off\n}\ndeploy.example.com {\n\tcache\n\tliveswap_webhook\n}\n", 0o644)
	for cmd, stops := range map[string]bool{"validate": true, "reload": true, "run": false} {
		var stderr bytes.Buffer
		if got := gate([]string{cmd, "--config", config + "/Caddyfile"}, &stderr); got != stops || !strings.Contains(stderr.String(), "take `cache` out of the site deploy.example.com") {
			t.Errorf("%s: stop = %v, want %v; said %q", cmd, got, stops, stderr.String())
		}
	}
}
