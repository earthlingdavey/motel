package main

import (
	"errors"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/caddy/v2/caddyconfig/caddyfile"
	"github.com/caddyserver/caddy/v2/modules/caddyhttp/reverseproxy"
)

func init() { caddy.RegisterModule(noUpstream{}) }

// noUpstream stands where liveswap's upstream source stands: it has no
// running version, and says so with an error, as liveswap's
// GetUpstreams does before an app's first deploy or while it is down.
// liveswap's own needs a systemd manager this lane does not have.
type noUpstream struct{}

func (noUpstream) CaddyModule() caddy.ModuleInfo {
	return caddy.ModuleInfo{
		ID:  "http.reverse_proxy.upstreams.test_no_upstream",
		New: func() caddy.Module { return new(noUpstream) },
	}
}

func (noUpstream) UnmarshalCaddyfile(d *caddyfile.Dispenser) error {
	d.Next()
	if d.NextArg() {
		return d.ArgErr()
	}
	return nil
}

func (noUpstream) GetUpstreams(*http.Request) ([]*reverseproxy.Upstream, error) {
	return nil, errors.New(`liveswap app "example" has no running version yet (deploy one via the webhook)`)
}

// templateAppSite is the box template's app site, example.com's block,
// as an operator's new box has it.
func templateAppSite(t *testing.T) string {
	t.Helper()
	body, err := os.ReadFile("../../examples/box/deploy.example.com/Caddyfile")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(body), "\nexample.com {\n")
	site, _, closed := strings.Cut(rest, "\n}\n")
	if !ok || !closed || !strings.Contains(site, "dynamic liveswap example") {
		t.Fatalf("examples/box/deploy.example.com/Caddyfile has no example.com site proxying to dynamic liveswap example")
	}
	return site
}

// TestTemplateAppSiteDownNamesNothing: the box template's app site,
// with nothing deployed (liveswap's upstream source has none: 503) and
// with its app's socket dead (502), answers the status alone, an empty
// body and no header that names motel, Caddy or Souin: a stranger at an
// app that is down learns nothing of what serves it.
func TestTemplateAppSiteDownNamesNothing(t *testing.T) {
	site := templateAppSite(t)
	initQuiet(t, `
	{
		admin localhost:2999
		http_port 9080
		https_port 9443
		auto_https off
	}
	http://localhost:9080 {`+strings.Replace(site, "dynamic liveswap example", "dynamic test_no_upstream", 1)+`
	}
	http://127.0.0.1:9080 {`+strings.Replace(site, "dynamic liveswap example", "to 127.0.0.1:1", 1)+`
	}`)
	for _, c := range []struct {
		what, url string
		status    int
	}{
		{"nothing deployed", "http://localhost:9080/", http.StatusServiceUnavailable},
		{"the app's socket dead", "http://127.0.0.1:9080/", http.StatusBadGateway},
	} {
		g := fetch(t, h1Client, "GET", c.url)
		if g.status != c.status || g.body != "" {
			t.Errorf("%s: %d %q, want %d and an empty body", c.what, g.status, g.body, c.status)
		}
		assertQuiet(t, c.what, g, "")
		for name, vs := range g.header {
			for _, v := range vs {
				if strings.Contains(strings.ToLower(name+": "+v), "motel") {
					t.Errorf("%s: %s: %s", c.what, name, v)
				}
			}
		}
	}
}
