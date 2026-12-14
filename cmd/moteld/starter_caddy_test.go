package main

import (
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
)

// starterSite is the packaged Caddyfile's starter block, `:80 { … }`,
// as a new box runs it.
func starterSite(t *testing.T) string {
	t.Helper()
	body, err := os.ReadFile("../../packaging/Caddyfile")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(body), "\n:80 {\n")
	site, _, closed := strings.Cut(rest, "\n}\n")
	if !ok || !closed || !strings.Contains(site, "moteld is running") {
		t.Fatalf("packaging/Caddyfile has no :80 starter block naming moteld")
	}
	return site
}

// outsideAddress is an IPv4 address of this machine other than the
// loopback: a request to it comes from it, as a stranger's comes from
// elsewhere.
func outsideAddress(t *testing.T) string {
	t.Helper()
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && !n.IP.IsLoopback() {
			return n.IP.String()
		}
	}
	t.Skip("no IPv4 address but the loopback")
	return ""
}

// TestStarterAnswersOnTheBoxAlone: the packaged starter page, which
// names moteld, answers `curl localhost` on the box and no one else, and
// a site the operator adds beside it keeps its HTTP-to-HTTPS redirect
// on the public port. A bind to the loopback would take the port from
// that site: Caddy counts a specific address and the wildcard on one
// port as one listener, so the redirect would answer on the loopback
// alone, and ACME's HTTP-01 could not reach the box.
func TestStarterAnswersOnTheBoxAlone(t *testing.T) {
	outside := outsideAddress(t)
	initQuiet(t, `
	{
		admin localhost:2999
		http_port 9080
		https_port 9443
		skip_install_trust
	}
	:9080 {`+starterSite(t)+`
	}
	myapp.test {
		tls internal
		respond "myapp"
	}`)

	g := fetch(t, h1Client, "GET", "http://127.0.0.1:9080/", "Host", "localhost")
	if g.status != http.StatusOK || !strings.Contains(g.body, "moteld is running") {
		t.Errorf("curl localhost on the box: %d %q, want the starter page", g.status, g.body)
	}

	g = fetch(t, h1Client, "GET", "http://"+outside+":9080/", "Host", "myapp.test")
	if g.status != http.StatusPermanentRedirect || g.header.Get("Location") != "https://myapp.test/" {
		t.Errorf("the added site from outside, over http: %d %v %q, want its 308 to https", g.status, g.header, g.body)
	}

	// A stranger at port 80 by address: no answer at all (the starter
	// aborts it), or none that names motel.
	if res, err := h1Client.Get("http://" + outside + ":9080/"); err == nil {
		defer func() { _ = res.Body.Close() }()
		buf := new(strings.Builder)
		_, _ = io.Copy(buf, res.Body)
		if strings.Contains(strings.ToLower(buf.String()), "motel") {
			t.Errorf("a stranger at port 80 by address: %d %q names motel", res.StatusCode, buf.String())
		}
	}
}
