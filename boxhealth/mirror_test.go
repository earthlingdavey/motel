package boxhealth

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"strings"
	"syscall"
	"testing"
	"testing/fstest"
	"time"
	"unicode/utf8"

	sddbus "github.com/coreos/go-systemd/v22/dbus"
	godbus "github.com/godbus/dbus/v5"

	"github.com/smallhoursorg/motel/liveswap/wire"
)

// listOf is a Release of codename, its Suite suite (none when empty),
// made at date.
func listOf(codename, suite string, date time.Time) []byte {
	b := strings.Replace(string(inRelease(date)), "Codename: trixie-security", "Codename: "+codename, 1)
	return []byte(strings.Replace(b, "Suite: stable-security\n", map[bool]string{true: "", false: "Suite: " + suite + "\n"}[suite == ""], 1))
}

// TestSecurityMirror: the security row is ok only where nothing is
// older and, by the probe's rule, every source of the suite answered
// with a list no newer than the one apt holds; anything else is the
// fact with what the probe found. A probe or source that failed is
// logged, and never an ok.
func TestSecurityMirror(t *testing.T) {
	const (
		lists = "var/lib/apt/lists/"
		sec2  = "secmirror2.test:8081_sec2_dists_trixie-security_"
		uri2  = "'http://secmirror2.test:8081/sec2/dists/trixie-security/InRelease' " + sec2 + "InRelease 0 \n"
		other = "vendor.test:8080_vendor_dists_trixie_"
		uriV  = "'http://vendor.test:8080/vendor/dists/trixie/InRelease' " + other + "InRelease 0 \n"
		as    = " at 2026-12-12 13:00 UTC"
	)
	day := now.Add(-24 * time.Hour)
	hold := func(name string, b []byte) func(f *fake) {
		return func(f *fake) { f.files[lists+name] = &fstest.MapFile{Data: b} }
	}
	for _, c := range []struct {
		name   string
		set    []func(f *fake)
		state  string
		says   string
		logged bool
	}{
		{"the list the mirror serves", nil, wire.HealthOK, "no installed package is behind the trixie-security list made 2026-12-11 13:00 UTC; its mirror served none newer" + as, false},
		{"a mirror's Release left beside its InRelease", []func(*fake){
			hold("deb.debian.org_debian-security_dists_trixie-security_Release", listOf("trixie-security", "", day)),
		}, wire.HealthOK, "; its mirror served none newer", false},
		{"the box's list newer than the mirror's, as a lagging node serves", []func(*fake){func(f *fake) { f.served[servedList] = inRelease(now.Add(-30 * time.Hour)) }},
			wire.HealthOK, "; its mirror served none newer", false},
		{"the mirror serves a newer list", []func(*fake){func(f *fake) { f.served[servedList] = inRelease(now.Add(-time.Hour)) }},
			wire.HealthFact, "list made 2026-12-11 13:00 UTC; deb.debian.org/debian-security has served a newer one, made 2026-12-12 12:00 UTC", false},
		{"a list of the same minute, newer", []func(*fake){func(f *fake) { f.served[servedList] = inRelease(day.Add(30 * time.Second)) }},
			wire.HealthFact, "has served a newer one, made 2026-12-11 13:00 UTC", false},
		{"older packages beside the newest list", []func(*fake){func(f *fake) { f.files["var/lib/dpkg/status"].Data = twoOlder }}, wire.HealthFact,
			"2 installed packages are older than their version in the trixie-security list: libssl3t64, openssl; list made 2026-12-11 13:00 UTC; its mirror served none newer", false},
		{"held as InRelease, served as Release", []func(*fake){func(f *fake) {
			f.served = map[string][]byte{strings.Replace(servedList, "InRelease", "Release", 1): inRelease(day)}
		}}, wire.HealthOK, "; its mirror served none newer", false},
		{"both served, Release the newer", []func(*fake){func(f *fake) {
			f.served[strings.Replace(servedList, "InRelease", "Release", 1)] = inRelease(now.Add(-2 * time.Hour))
		}}, wire.HealthFact, "has served a newer one, made 2026-12-12 11:00 UTC", false},
		{"a second mirror, held and serving", []func(*fake){hold(sec2+"InRelease", inRelease(day)), func(f *fake) {
			f.apt.uris += uri2
			f.served[sec2+"InRelease"] = inRelease(day)
		}}, wire.HealthOK, "; its 2 mirrors served none newer", false},
		// A Debian cloud image's source, by its mirror list, named whole.
		{"a mirror+file: source serving a newer list", []func(*fake){hold("_etc_apt_mirrors_debian-security.list_dists_trixie-security_InRelease", inRelease(day)), func(f *fake) {
			f.apt.uris += "'mirror+file:/etc/apt/mirrors/debian-security.list/dists/trixie-security/InRelease' _etc_apt_mirrors_debian-security.list_dists_trixie-security_InRelease 0 \n"
			f.served["_etc_apt_mirrors_debian-security.list_dists_trixie-security_InRelease"] = inRelease(now.Add(-time.Hour))
		}}, wire.HealthFact, "made 2026-12-11 13:00 UTC; mirror+file:/etc/apt/mirrors/debian-security.list has served a newer one, made 2026-12-12 12:00 UTC", false},
		{"a second mirror, down at the host's update, serving at the probe", []func(*fake){func(f *fake) {
			f.apt.uris += uri2
			f.served[sec2+"InRelease"] = inRelease(now.Add(-time.Hour))
		}}, wire.HealthFact, "list made 2026-12-11 13:00 UTC; secmirror2.test:8081/sec2 serves one apt does not hold", false},
		{"a vendor source held, of another suite, failed", []func(*fake){hold(other+"InRelease", listOf("trixie", "", day)), func(f *fake) {
			f.apt.uris += uriV
			f.apt.exit = 100
		}}, wire.HealthOK, "; its mirror served none newer", false},
		{"a vendor source held, of another suite, answering", []func(*fake){hold(other+"InRelease", listOf("trixie", "", day)), func(f *fake) {
			f.apt.uris += uriV
			f.served[other+"InRelease"] = listOf("trixie", "", now)
		}}, wire.HealthOK, "; its mirror served none newer", false},
		{"a vendor source not held, failed", []func(*fake){func(f *fake) { f.apt.uris, f.apt.exit = f.apt.uris+uriV, 100 }},
			wire.HealthFact, "vendor.test:8080/vendor gave no list apt took: no list came back", true},
		{"a held list of the suite no source names", []func(*fake){func(f *fake) { f.apt.uris = "" }}, wire.HealthFact,
			"deb.debian.org/debian-security gave the probe no list", true},
		{"a list served of another suite", []func(*fake){func(f *fake) { f.served[servedList] = listOf("forky-security", "stable-security", now) }},
			wire.HealthFact, "deb.debian.org/debian-security gave the probe no list", true},
		{"a list of the suite served with no Date", []func(*fake){func(f *fake) { f.served[servedList] = []byte("Codename: trixie-security\n\n") }},
			wire.HealthFact, "deb.debian.org/debian-security gave a list not read: no Date field", true},
		{"two sources of one list name", []func(*fake){func(f *fake) {
			f.apt.uris += strings.Replace(securityURI, "http:", "https:", 1)
		}}, wire.HealthFact, "deb.debian.org/debian-security shares its list name with another source", true},
		{"--print-uris printing what is not a target", []func(*fake){func(f *fake) { f.apt.uris += "Reading package lists...\n" }},
			wire.HealthFact, `the probe's apt-get --print-uris update printed "Reading package`, true},
		{"--print-uris failing with nothing said", []func(*fake){func(f *fake) { f.apt.urisExit = 1 }},
			wire.HealthFact, "its mirror could not be asked: apt-get --print-uris update exited 1", true},
		{"apt-get killed", []func(*fake){func(f *fake) { f.apt.exit = 143 }}, wire.HealthFact, "the probe's apt-get update exited 143", true},
		{"exit 100 with every list back", []func(*fake){func(f *fake) { f.apt.exit = 100 }}, wire.HealthFact,
			"the probe's apt-get update exited 100, and every list came back", true},
		{"a job not done: a server that drips, killed", []func(*fake){func(f *fake) {
			f.run = &probeRun{job: "failed", out: framedAnswer(probeAnswer{exit: 143, uris: securityURI}, nil)}
		}}, wire.HealthFact, "its mirror could not be asked: the probe's unit ended failed", true},
		{"the unit not started", []func(*fake){func(f *fake) {
			f.probeErr = errors.New("dial unix /run/user/994/systemd/private: connect: no such file or directory")
		}}, wire.HealthFact, "its mirror could not be asked: dial unix /run/user/994/systemd/private", true},
		{"an answer not framed", []func(*fake){func(f *fake) { f.run = &probeRun{job: "done", out: []byte("Get:1 all is well\n")} }},
			wire.HealthFact, "its mirror could not be asked: the probe's answer begins \"Get:1 all is well\"", true},
		{"a Proxy-Auto-Detect program", []func(*fake){func(f *fake) {
			f.runs[proxyDump] = "Acquire::http \"\";\nAcquire::http::Proxy-Auto-Detect \"/usr/bin/auto-apt-proxy\";\n"
		}}, wire.HealthFact, "no installed package is behind the trixie-security list made 2026-12-11 13:00 UTC; its mirror was not asked, as apt's configuration sets Acquire::http::Proxy-Auto-Detect", true},
		{"the old name of Proxy-Auto-Detect, in another case", []func(*fake){func(f *fake) {
			f.runs[proxyDump] = "Acquire::https::proxyautodetect \"/usr/local/bin/pick\";\n"
		}}, wire.HealthFact, "apt's configuration sets Acquire::https::proxyautodetect", true},
		{"a sources file linked out of /etc/apt", []func(*fake){func(f *fake) {
			f.files["etc/apt/sources.list.d/extra.sources"] = &fstest.MapFile{Data: []byte("/srv/cm/extra.sources"), Mode: fs.ModeSymlink}
			f.files["srv/cm/extra.sources"] = &fstest.MapFile{Data: []byte("Types: deb\n")}
		}}, wire.HealthFact, "no installed package is behind the trixie-security list made 2026-12-11 13:00 UTC; its mirror was not asked: sources.list.d/extra.sources links out to /srv/cm/extra.sources", true},
		{"sources.list linked out, relatively", []func(*fake){func(f *fake) {
			f.files["etc/apt/sources.list"] = &fstest.MapFile{Data: []byte("../../srv/cm/sources.list"), Mode: fs.ModeSymlink}
			f.files["srv/cm/sources.list"] = &fstest.MapFile{Data: []byte("deb http://deb.debian.org/debian trixie main\n")}
		}}, wire.HealthFact, "its mirror was not asked: sources.list links out to /srv/cm/sources.list", true},
		{"a sources file linked to nothing", []func(*fake){func(f *fake) {
			f.files["etc/apt/sources.list.d/extra.sources"] = &fstest.MapFile{Data: []byte("/etc/apt/gone.sources"), Mode: fs.ModeSymlink}
		}}, wire.HealthFact, "its mirror was not asked: sources.list.d/extra.sources links to nothing", true},
		{"a sources file linked to itself", []func(*fake){func(f *fake) {
			f.files["etc/apt/sources.list.d/loop.list"] = &fstest.MapFile{Data: []byte("loop.list"), Mode: fs.ModeSymlink}
		}}, wire.HealthFact, "its mirror was not asked: sources.list.d/loop.list links to nothing", true},
		{"a sources file linked within /etc/apt", []func(*fake){func(f *fake) {
			f.files["etc/apt/sources.list.d/extra.sources"] = &fstest.MapFile{Data: []byte("../sources.available/extra.sources"), Mode: fs.ModeSymlink}
			f.files["etc/apt/sources.available/extra.sources"] = &fstest.MapFile{Data: []byte("Types: deb\n")}
		}}, wire.HealthOK, "; its mirror served none newer", false},
		{"a link out that apt does not read, by its name", []func(*fake){func(f *fake) {
			f.files["etc/apt/sources.list.d/extra.sources.save"] = &fstest.MapFile{Data: []byte("/srv/cm/extra.sources"), Mode: fs.ModeSymlink}
		}}, wire.HealthOK, "; its mirror served none newer", false},
		{"apt-config failed", []func(*fake){func(f *fake) { f.errs[proxyDump] = errors.New("/usr/bin/apt-config: exit status 100") }}, wire.HealthFact,
			"its mirror could not be asked: /usr/bin/apt-config: exit status 100", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFake(t)
			for _, set := range c.set {
				set(f)
			}
			r, _ := f.h.securityUpdates(t.Context(), nil)
			mirrorSays(t, f, r, c.state, c.says, c.logged)
		})
	}
}

// TestSecurityMirrorNotAsked: a state that asks no mirror is logged
// with what the row cuts: the entry and its target, whole, or the key.
func TestSecurityMirrorNotAsked(t *testing.T) {
	const entry, target = "etc/apt/sources.list.d/a-vendor-with-a-long-name.sources", "/srv/configuration-management/apt/a-vendor-with-a-long-name.sources"
	for _, c := range []struct {
		name   string
		set    func(f *fake)
		fields map[string]any
	}{
		{"a link out", func(f *fake) {
			f.files[entry] = &fstest.MapFile{Data: []byte(target), Mode: fs.ModeSymlink}
			f.files[strings.TrimPrefix(target, "/")] = &fstest.MapFile{Data: []byte("Types: deb\n")}
		}, map[string]any{"entry": "/" + entry, "target": target}},
		{"a link to nothing", func(f *fake) {
			f.files[entry] = &fstest.MapFile{Data: []byte(target), Mode: fs.ModeSymlink}
		}, map[string]any{"entry": "/" + entry, "target": ""}},
		{"Proxy-Auto-Detect", func(f *fake) {
			f.runs[proxyDump] = "Acquire::http::Proxy-Auto-Detect \"/usr/bin/auto-apt-proxy\";\n"
		}, map[string]any{"key": "Acquire::http::Proxy-Auto-Detect"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFake(t)
			c.set(f)
			r, _ := f.h.securityUpdates(t.Context(), nil)
			lines := f.logs.FilterMessage("box health: the security mirror was not asked").All()
			if r.state != wire.HealthFact || len(lines) != 1 || f.probes != 0 {
				t.Fatalf("%s %q, %d probes, logged %v", r.state, r.says, f.probes, lines)
			}
			got := lines[0].ContextMap()
			for k, v := range c.fields {
				if got[k] != v {
					t.Errorf("%s %q, want %q", k, got[k], v)
				}
			}
			said := got["says"].(string)
			if i := strings.Index(r.says, said); i < 0 || utf8.RuneCountInString(r.says[:i+len(said)]) > 200 {
				t.Errorf("logged %q, said %q", said, r.says)
			}
		})
	}
}

// TestSecurityOKFits: the ok of a stock box at its longest, a suite of
// 16 letters and two mirrors, fits the client's line whole (200 runes,
// client/internal/render's LineMax).
func TestSecurityOKFits(t *testing.T) {
	f := newFake(t)
	suite := func(s string) string { return strings.ReplaceAll(s, "trixie", "abcdefg") }
	files := fstest.MapFS{}
	for name, file := range f.files {
		file.Data = []byte(suite(string(file.Data)))
		files[suite(name)] = file
	}
	f.files, f.h.root = files, files
	runs := map[string]string{}
	for k, v := range f.runs {
		runs[suite(k)] = suite(v)
	}
	f.runs = runs
	served := map[string][]byte{}
	for k, v := range f.served {
		served[suite(k)] = []byte(suite(string(v)))
	}
	f.served = served
	sec2 := "secmirror2.test:8081_sec2_dists_abcdefg-security_InRelease"
	f.files["var/lib/apt/lists/"+sec2] = &fstest.MapFile{Data: listOf("abcdefg-security", "", now.Add(-24*time.Hour))}
	f.served[sec2] = listOf("abcdefg-security", "", now.Add(-24*time.Hour))
	f.apt.uris = suite(f.apt.uris) + "'http://secmirror2.test:8081/sec2/dists/abcdefg-security/InRelease' " + sec2 + " 0 \n"

	r, _ := f.h.securityUpdates(t.Context(), nil)
	says := "no installed package is behind the abcdefg-security list made 2026-12-11 13:00 UTC; its 2 mirrors served none newer at 2026-12-12 13:00 UTC; unattended-upgrade last succeeded 2026-12-12 06:00 UTC"
	if r.state != wire.HealthOK || r.says != says {
		t.Fatalf("%s %q, want ok %q", r.state, r.says, says)
	}
	if n := utf8.RuneCountInString(r.says); n > 200 {
		t.Errorf("%d runes", n)
	}
}

// mirrorSays checks the row against what the probe should have found.
func mirrorSays(t *testing.T, f *fake, r result, state, says string, logged bool) {
	t.Helper()
	want(t, "", r, state, says)
	if r.do != "" {
		t.Errorf("do %q", r.do)
	}
	// The client cuts a line at 200 runes (client/internal/render's
	// LineMax): what the probe found must be in it.
	if i := strings.Index(r.says, says); i < 0 || utf8.RuneCountInString(r.says[:i+len(says)]) > 200 {
		t.Errorf("past 200 runes: %q", r.says)
	}
	if got := len(f.logs.All()) > 0; got != logged {
		t.Errorf("journal lines %d, want logged %t", len(f.logs.All()), logged)
	}
}

// TestSecurityMirrorCases: each case apt-status-fd.md measured on Debian
// 13 (research_notes/box-health-spike, its table), with apt's output as
// recorded, beside the box's own security source. Each case's source is
// a mirror of the suite the host holds a list of, so it answered when
// the row is ok. apt's lines word a reason; the files decide.
func TestSecurityMirrorCases(t *testing.T) {
	day := now.Add(-24 * time.Hour)
	for _, c := range []struct {
		name           string
		exit           int
		uris, urisErr  string
		urisExit       int
		stdout, stderr string
		files          []string
		says           string
	}{
		{"1 Get, 200 (2, a Hit, is a Get in fresh lists)", 0, `'http://secmirror.test:8080/good/dists/trixie-security/InRelease' secmirror.test:8080_good_dists_trixie-security_InRelease 0 
`, "", 0, `Get:1 http://secmirror.test:8080/good trixie-security InRelease [575 B]
`, "", []string{"secmirror.test:8080_good_dists_trixie-security_InRelease"}, "; its 2 mirrors served none newer at 2026-12-12 13:00 UTC"},
		{"3 InRelease 404, a signed Release", 0, `'http://secmirror.test:8080/relonly/dists/trixie-security/InRelease' secmirror.test:8080_relonly_dists_trixie-security_InRelease 0 
`, "", 0, `Ign:1 http://secmirror.test:8080/relonly trixie-security InRelease
Get:2 http://secmirror.test:8080/relonly trixie-security Release [298 B]
Get:3 http://secmirror.test:8080/relonly trixie-security Release.gpg [228 B]
`, "", []string{"secmirror.test:8080_relonly_dists_trixie-security_Release"}, "; its 2 mirrors served none newer at 2026-12-12 13:00 UTC"},
		{"4 connection refused", 100, `'http://secmirror.test:8099/x/dists/trixie-security/InRelease' secmirror.test:8099_x_dists_trixie-security_InRelease 0 
`, "", 0, `Err:1 http://secmirror.test:8099/x trixie-security InRelease
  Could not connect to secmirror.test:8099 (127.0.0.1). - connect (111: Connection refused)
`, `E: Failed to fetch http://secmirror.test:8099/x/dists/trixie-security/InRelease  Could not connect to secmirror.test:8099 (127.0.0.1). - connect (111: Connection refused)
E: Some index files failed to download. They have been ignored, or old ones used instead.
`, nil, "secmirror.test:8099/x gave no list apt took: Could not connect to secmirror.test:…"},
		{"5 a name that does not resolve", 100, `'http://nohost.invalid/x/dists/trixie-security/InRelease' nohost.invalid_x_dists_trixie-security_InRelease 0 
`, "", 0, `Err:1 http://nohost.invalid/x trixie-security InRelease
  Could not resolve 'nohost.invalid'
`, `E: Failed to fetch http://nohost.invalid/x/dists/trixie-security/InRelease  Could not resolve 'nohost.invalid'
E: Some index files failed to download. They have been ignored, or old ones used instead.
`, nil, "nohost.invalid/x gave no list apt took: Could not resolve"},
		{"6 accepts, never answers", 100, `'http://secmirror.test:8090/x/dists/trixie-security/InRelease' secmirror.test:8090_x_dists_trixie-security_InRelease 0 
`, "", 0, `Err:1 http://secmirror.test:8090/x trixie-security InRelease
  Connection failed [IP: 127.0.0.1 8090]
`, `E: Failed to fetch http://secmirror.test:8090/x/dists/trixie-security/InRelease  Connection failed [IP: 127.0.0.1 8090]
E: Some index files failed to download. They have been ignored, or old ones used instead.
`, nil, "secmirror.test:8090/x gave no list apt took: Connection failed [IP: 127.0.0.1 809…"},
		{"7 404 for InRelease and Release", 100, `'http://secmirror.test:8080/none/dists/trixie-security/InRelease' secmirror.test:8080_none_dists_trixie-security_InRelease 0 
`, "", 0, `Ign:1 http://secmirror.test:8080/none trixie-security InRelease
Err:2 http://secmirror.test:8080/none trixie-security Release
  404  File not found [IP: 127.0.0.1 8080]
`, `E: The repository 'http://secmirror.test:8080/none trixie-security Release' does not have a Release file.
`, nil, "secmirror.test:8080/none gave no list apt took: 404 File not found [IP: 127.0.0.1 80…"},
		{"8 a tampered InRelease", 100, `'http://secmirror.test:8080/tamper/dists/trixie-security/InRelease' secmirror.test:8080_tamper_dists_trixie-security_InRelease 0 
`, "", 0, `Get:1 http://secmirror.test:8080/tamper trixie-security InRelease [575 B]
Err:1 http://secmirror.test:8080/tamper trixie-security InRelease
  Sub-process /usr/bin/sqv returned an error code (1), error message is: Verifying signature:            Message has been manipulated
`, `W: OpenPGP signature verification failed: http://secmirror.test:8080/tamper trixie-security InRelease: Sub-process /usr/bin/sqv returned an error code (1), error message is: Verifying signature:            Message has been manipulated
E: The repository 'http://secmirror.test:8080/tamper trixie-security InRelease' is not signed.
`, nil, "secmirror.test:8080/tamper gave no list apt took: Verifying signature: Message has bee…"},
		{"9 signed by a key not in Signed-By", 100, `'http://secmirror.test:8080/otherkey/dists/trixie-security/InRelease' secmirror.test:8080_otherkey_dists_trixie-security_InRelease 0 
`, "", 0, `Get:1 http://secmirror.test:8080/otherkey trixie-security InRelease [575 B]
Err:1 http://secmirror.test:8080/otherkey trixie-security InRelease
  Sub-process /usr/bin/sqv returned an error code (1), error message is: Missing key 0302D61461C048E1C546C06D9C07C7DBF0FEB735, which is needed to verify signature.
`, `W: OpenPGP signature verification failed: http://secmirror.test:8080/otherkey trixie-security InRelease: Sub-process /usr/bin/sqv returned an error code (1), error message is: Missing key 0302D61461C048E1C546C06D9C07C7DBF0FEB735, which is needed to verify signature.
E: The repository 'http://secmirror.test:8080/otherkey trixie-security InRelease' is not signed.
`, nil, "secmirror.test:8080/otherkey gave no list apt took: Missing key 0302D61461C048E1C546C06D…"},
		{"11 the mirror serves an expired list", 100, `'http://secmirror.test:8080/expired/dists/trixie-security/InRelease' secmirror.test:8080_expired_dists_trixie-security_InRelease 0 
`, "", 0, `Get:1 http://secmirror.test:8080/expired trixie-security InRelease [575 B]
`, `E: Release file for http://secmirror.test:8080/expired/dists/trixie-security/InRelease is expired (invalid since 3d 0h 1min 51s). Updates for this repository will not be applied.
`, nil, "secmirror.test:8080/expired gave no list apt took: Release file for is expired (invalid…"},
		{"12 a list past its Valid-Until", 100, `'http://secmirror.test:8080/soon/dists/trixie-security/InRelease' secmirror.test:8080_soon_dists_trixie-security_InRelease 0 
`, "", 0, `Get:1 http://secmirror.test:8080/soon trixie-security InRelease [575 B]
`, `E: Release file for http://secmirror.test:8080/soon/dists/trixie-security/InRelease is expired (invalid since 10s). Updates for this repository will not be applied.
`, nil, "secmirror.test:8080/soon gave no list apt took: Release file for is expired (invalid…"},
		{"13 unsigned, Release alone", 100, `'http://secmirror.test:8080/unsigned/dists/trixie-security/InRelease' secmirror.test:8080_unsigned_dists_trixie-security_InRelease 0 
`, "", 0, `Ign:1 http://secmirror.test:8080/unsigned trixie-security InRelease
Get:2 http://secmirror.test:8080/unsigned trixie-security Release [298 B]
Ign:3 http://secmirror.test:8080/unsigned trixie-security Release.gpg
`, `E: The repository 'http://secmirror.test:8080/unsigned trixie-security Release' is not signed.
`, nil, "secmirror.test:8080/unsigned gave no list apt took: no list came back"},
		{"14 Date 2 h ahead", 100, `'http://secmirror.test:8080/future/dists/trixie-security/InRelease' secmirror.test:8080_future_dists_trixie-security_InRelease 0 
`, "", 0, `Get:1 http://secmirror.test:8080/future trixie-security InRelease [575 B]
`, `E: Release file for http://secmirror.test:8080/future/dists/trixie-security/InRelease is not valid yet (invalid for another 1h 57min 59s). Updates for this repository will not be applied.
`, nil, "secmirror.test:8080/future gave no list apt took: Release file for is not valid yet (i…"},
		{"15 sqv policy refusal, a SHA-1 digest", 100, `'http://secmirror.test:8080/sha1/dists/trixie-security/InRelease' secmirror.test:8080_sha1_dists_trixie-security_InRelease 0 
`, "", 0, `Get:1 http://secmirror.test:8080/sha1 trixie-security InRelease [573 B]
Err:1 http://secmirror.test:8080/sha1 trixie-security InRelease
  Sub-process /usr/bin/sqv returned an error code (1), error message is: Verifying signature:            Policy rejected non-revocation signature (Text) requiring collision resistance   because: SHA1 is not considered secure since 2013-02-01T00:00:00Z
`, `W: OpenPGP signature verification failed: http://secmirror.test:8080/sha1 trixie-security InRelease: Sub-process /usr/bin/sqv returned an error code (1), error message is: Verifying signature:            Policy rejected non-revocation signature (Text) requiring collision resistance   because: SHA1 is not considered secure since 2013-02-01T00:00:00Z
E: The repository 'http://secmirror.test:8080/sha1 trixie-security InRelease' is not signed.
`, nil, "secmirror.test:8080/sha1 gave no list apt took: Verifying signature: Policy rejected…"},
		{"16 sqv policy refusal, the host's apt-sequoia.config", 100, `'http://secmirror.test:8080/good/dists/trixie-security/InRelease' secmirror.test:8080_good_dists_trixie-security_InRelease 0 
`, "", 0, `Get:1 http://secmirror.test:8080/good trixie-security InRelease [575 B]
Err:1 http://secmirror.test:8080/good trixie-security InRelease
  Sub-process /usr/bin/sqv returned an error code (1), error message is: Signing key on 51307D05802C919B2696C2732D71A8AFEA057E5C is not bound:            No binding signature at time 2026-12-13T21:04:15Z   because: Policy rejected non-revocation signature (PositiveCertification) requiring second pre-image resistance   because: SHA512 is not considered secure since 2026-01-01T00:00:00Z
`, `W: OpenPGP signature verification failed: http://secmirror.test:8080/good trixie-security InRelease: Sub-process /usr/bin/sqv returned an error code (1), error message is: Signing key on 51307D05802C919B2696C2732D71A8AFEA057E5C is not bound:            No binding signature at time 2026-12-13T21:04:15Z   because: Policy rejected non-revocation signature (PositiveCertification) requiring second pre-image resistance   because: SHA512 is not considered secure since 2026-01-01T00:00:00Z
E: The repository 'http://secmirror.test:8080/good trixie-security InRelease' is not signed.
`, nil, "secmirror.test:8080/good gave no list apt took: Signing key on 51307D05802C919B2696C…"},
		{"17 Policy will reject within a year, exit 0", 0, `'http://secmirror.test:8080/good/dists/trixie-security/InRelease' secmirror.test:8080_good_dists_trixie-security_InRelease 0 
`, "", 0, `Get:1 http://secmirror.test:8080/good trixie-security InRelease [575 B]
`, `W: http://secmirror.test:8080/good/dists/trixie-security/InRelease: Policy will reject signature within a year, see --audit for details
`, []string{"secmirror.test:8080_good_dists_trixie-security_InRelease"}, "; its 2 mirrors served none newer at 2026-12-12 13:00 UTC"},
		{"18 Conflicting distribution, exit 0", 0, `'http://secmirror.test:8080/conflict/dists/my-security/InRelease' secmirror.test:8080_conflict_dists_my-security_InRelease 0 
`, "", 0, `Get:1 http://secmirror.test:8080/conflict my-security InRelease [575 B]
`, `W: Conflicting distribution: http://secmirror.test:8080/conflict my-security InRelease (expected my-security but got trixie-security)
`, []string{"secmirror.test:8080_conflict_dists_my-security_InRelease"}, "; its 2 mirrors served none newer at 2026-12-12 13:00 UTC"},
		{"19 a flat source", 0, `'http://secmirror.test:8080/flat/./InRelease' secmirror.test:8080_flat_._InRelease 0 
`, "", 0, `Get:1 http://secmirror.test:8080/flat ./ InRelease [514 B]
`, "", []string{"secmirror.test:8080_flat_._InRelease"}, "; its 2 mirrors served none newer at 2026-12-12 13:00 UTC"},
		{"20 a flat source, 404", 100, `'http://secmirror.test:8080/noflat/./InRelease' secmirror.test:8080_noflat_._InRelease 0 
`, "", 0, `Ign:1 http://secmirror.test:8080/noflat ./ InRelease
Err:2 http://secmirror.test:8080/noflat ./ Release
  404  File not found [IP: 127.0.0.1 8080]
`, `E: The repository 'http://secmirror.test:8080/noflat ./ Release' does not have a Release file.
`, nil, "secmirror.test:8080/noflat gave no list apt took: 404 File not found [IP: 127.0.0.1 80…"},
		{"21 trusted=yes, 404 for both, Ign: alone, exit 0", 0, `'http://secmirror.test:8080/none/dists/trixie-security/InRelease' secmirror.test:8080_none_dists_trixie-security_InRelease 0 
`, "", 0, `Ign:1 http://secmirror.test:8080/none trixie-security InRelease
Ign:2 http://secmirror.test:8080/none trixie-security Release
`, "", nil, "secmirror.test:8080/none gave no list apt took: no list came back"},
		{"22 trusted=yes, Release alone", 0, `'http://secmirror.test:8080/unsigned/dists/trixie-security/InRelease' secmirror.test:8080_unsigned_dists_trixie-security_InRelease 0 
`, "", 0, `Ign:1 http://secmirror.test:8080/unsigned trixie-security InRelease
Get:2 http://secmirror.test:8080/unsigned trixie-security Release [298 B]
Ign:3 http://secmirror.test:8080/unsigned trixie-security Release.gpg
`, "", []string{"secmirror.test:8080_unsigned_dists_trixie-security_Release"}, "; its 2 mirrors served none newer at 2026-12-12 13:00 UTC"},
		{"23 a sources file root alone may read, exit 0", 0, "", `W: Unable to read /home/probe/w/unreadable-fresh/sources/root.list - open (13: Permission denied)
`, 0, "", `W: Unable to read /home/probe/w/unreadable-fresh/sources/root.list - open (13: Permission denied)
`, nil, "its mirror could not be asked: W: Unable to read /home/probe/w/unreadable-fresh/sources/roo…"},
		{"24 a cdrom: line, no disc", 100, `'cdrom://[Debian GNU/Linux 13.8.0 _Trixie_ - Official arm64 DVD Binary-1 20261123-11:00]/dists/trixie/InRelease' Debian%20GNU_Linux%2013.8.0%20%5fTrixie%5f%20-%20Official%20arm64%20DVD%20Binary-1%2020261123-11:00_dists_trixie_InRelease 0 
`, "", 0, `Ign:1 cdrom://[Debian GNU/Linux 13.8.0 _Trixie_ - Official arm64 DVD Binary-1 20261123-11:00] trixie InRelease
Err:2 cdrom://[Debian GNU/Linux 13.8.0 _Trixie_ - Official arm64 DVD Binary-1 20261123-11:00] trixie Release
  Please use apt-cdrom to make this CD-ROM recognized by APT. apt-get update cannot be used to add new CD-ROMs
`, `E: The repository 'cdrom://[Debian GNU/Linux 13.8.0 _Trixie_ - Official arm64 DVD Binary-1 20261123-11:00] trixie Release' does not have a Release file.
`, nil, "[Debian GNU/Linux 13.8.0 _Trixie_ - Official arm64… gave no list apt took: Please use apt-cdrom to make this CD…"},
		{"25 a file: source", 0, `'file:/srv/www/good/dists/trixie-security/InRelease' _srv_www_good_dists_trixie-security_InRelease 0 
`, "", 0, `Get:1 file:/srv/www/good trixie-security InRelease [575 B]
Get:1 file:/srv/www/good trixie-security InRelease [575 B]
`, "", []string{"_srv_www_good_dists_trixie-security_InRelease"}, "; its 2 mirrors served none newer at 2026-12-12 13:00 UTC"},
		{"26 a file: source missing", 100, `'file:/srv/nothere/dists/trixie-security/InRelease' _srv_nothere_dists_trixie-security_InRelease 0 
`, "", 0, `Ign:1 file:/srv/nothere trixie-security InRelease
Err:2 file:/srv/nothere trixie-security Release
  File not found - /srv/nothere/dists/trixie-security/Release (2: No such file or directory)
`, `E: The repository 'file:/srv/nothere trixie-security Release' does not have a Release file.
`, nil, "file:/srv/nothere gave no list apt took: File not found - /srv/nothere/dists/…"},
		{"27 Enabled: no", 0, "", "", 0, "", "", nil, "; its mirror served none newer at 2026-12-12 13:00 UTC"},
		{"28 two sources, one refused", 100, `'http://secmirror.test:8080/good/dists/trixie-security/InRelease' secmirror.test:8080_good_dists_trixie-security_InRelease 0 
'http://secmirror.test:8099/x/dists/trixie-security/InRelease' secmirror.test:8099_x_dists_trixie-security_InRelease 0 
`, "", 0, `Get:1 http://secmirror.test:8080/good trixie-security InRelease [575 B]
Err:2 http://secmirror.test:8099/x trixie-security InRelease
  Could not connect to secmirror.test:8099 (127.0.0.1). - connect (111: Connection refused) [IP: 127.0.0.1 8080]
`, `E: Failed to fetch http://secmirror.test:8099/x/dists/trixie-security/InRelease  Could not connect to secmirror.test:8099 (127.0.0.1). - connect (111: Connection refused) [IP: 127.0.0.1 8080]
E: Some index files failed to download. They have been ignored, or old ones used instead.
`, []string{"secmirror.test:8080_good_dists_trixie-security_InRelease"}, "secmirror.test:8099/x gave no list apt took: Could not connect to secmirror.test:…"},
		{"29 a mirror+file: list", 0, `'mirror+file:/srv/mirrorlist.txt/dists/trixie-security/InRelease' _srv_mirrorlist.txt_dists_trixie-security_InRelease 0 
`, "", 0, `Get:1 file:/srv/mirrorlist.txt Mirrorlist [32 B]
Get:2 http://secmirror.test:8080/good trixie-security InRelease [575 B]
`, "", []string{"_srv_mirrorlist.txt_dists_trixie-security_InRelease"}, "; its 2 mirrors served none newer at 2026-12-12 13:00 UTC"},
		{"10 a Signed-By path missing (its lines from #737's kept lists)", 100, "'http://secmirror.test:8080/good/dists/trixie-security/InRelease' secmirror.test:8080_good_dists_trixie-security_InRelease 0 \n", "", 0,
			"Get:1 http://secmirror.test:8080/good trixie-security InRelease [575 B]\nErr:1 http://secmirror.test:8080/good trixie-security InRelease\n  Sub-process /usr/bin/sqv returned an error code (1), error message is: Error: Failed to parse keyring \"/opt/k/key.gpg\"\n",
			"E: Failed to fetch http://secmirror.test:8080/good/dists/trixie-security/InRelease  Sub-process /usr/bin/sqv returned an error code (1)\n", nil, "secmirror.test:8080/good gave no list apt took: Error: Failed to parse keyring \"/opt…"},
		{"30 a malformed entry", 0, "", "E: Malformed entry 1 in list file /etc/apt/sources.list.d/bad.list (Suite)\nE: The list of sources could not be read.\n", 100, "", "", nil, "its mirror could not be asked: E: Malformed entry 1 in list file /etc/apt/sources.list.d/ba…"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFake(t)
			f.apt = probeAnswer{exit: c.exit, urisExit: c.urisExit, uris: securityURI + c.uris, urisErr: c.urisErr, stdout: got + c.stdout, stderr: c.stderr}
			for _, line := range strings.Split(c.uris, "\n") {
				if m := printedURI.FindStringSubmatch(line); m != nil {
					f.files["var/lib/apt/lists/"+m[2]+"InRelease"] = &fstest.MapFile{Data: inRelease(day)}
				}
			}
			for _, name := range c.files {
				f.served[name] = inRelease(day)
			}
			r, _ := f.h.securityUpdates(t.Context(), nil)
			state, logged := wire.HealthFact, true
			if strings.Contains(c.says, "served none newer") {
				state, logged = wire.HealthOK, false
			}
			mirrorSays(t, f, r, state, c.says, logged)
		})
	}
}

// TestSecurityMirrorPace: an answer that failed nothing stands for
// probeEvery, in memory only, judged at each read against the lists apt
// then holds; a probe that failed is asked again at the next read.
func TestSecurityMirrorPace(t *testing.T) {
	f := newFake(t)
	clock := now
	f.h.now = func() time.Time { return clock }
	read := func(at time.Duration, probes int, state, says string) {
		t.Helper()
		clock = now.Add(at)
		r, _ := f.h.securityUpdates(t.Context(), nil)
		if f.probes != probes || r.state != state || !strings.Contains(r.says, says) {
			t.Errorf("at +%s: %d probes, %s %q; want %d, %s %q", at, f.probes, r.state, r.says, probes, state, says)
		}
	}
	// The mirror's list is newer than the host's: a fact, and an answer
	// that failed nothing, kept.
	f.served[servedList] = inRelease(now.Add(-time.Hour))
	read(0, 1, wire.HealthFact, "has served a newer one, made 2026-12-12 12:00 UTC")
	// The host updates: the kept answer now proves its list.
	f.files[securityListFile].Data = inRelease(now.Add(-time.Hour))
	read(time.Hour, 1, wire.HealthOK, "served none newer at 2026-12-12 13:00 UTC")
	read(probeEvery-time.Second, 1, wire.HealthOK, "served none newer at 2026-12-12 13:00 UTC")
	// Past probeEvery it is asked again; that failing, there is no ok,
	// and it is asked at each read until one does not.
	f.probeErr = errors.New("dial unix: no such file or directory")
	read(probeEvery, 2, wire.HealthFact, "its mirror could not be asked: dial unix")
	read(probeEvery+time.Hour, 3, wire.HealthFact, "its mirror could not be asked: dial unix")
	f.probeErr = nil
	read(probeEvery+2*time.Hour, 4, wire.HealthOK, "served none newer at 2026-12-12 21:00 UTC")
	read(probeEvery+3*time.Hour, 4, wire.HealthOK, "served none newer at 2026-12-12 21:00 UTC")
	// A clock set back before the answer does not keep it.
	read(probeEvery+time.Hour, 5, wire.HealthOK, "served none newer at 2026-12-12 20:00 UTC")
	// A kept answer that now fails something is asked again: a source
	// added since that apt holds a list of the suite from. That probe
	// failing, the kept answer is gone, though the source goes too.
	sec2 := "var/lib/apt/lists/secmirror2.test:8081_sec2_dists_trixie-security_InRelease"
	f.files[sec2] = &fstest.MapFile{Data: inRelease(now.Add(-time.Hour))}
	f.probeErr = errors.New("dial unix: no such file or directory")
	read(probeEvery+2*time.Hour, 6, wire.HealthFact, "its mirror could not be asked: dial unix")
	delete(f.files, sec2)
	f.probeErr = nil
	read(probeEvery+3*time.Hour, 7, wire.HealthOK, "served none newer at 2026-12-12 22:00 UTC")
	// A change to what apt's sources files say, or to its proxy, is
	// asked again; a file's time alone is not a change.
	f.files["etc/apt/sources.list.d/debian.sources"] = &fstest.MapFile{Data: []byte("Types: deb\n"), ModTime: now}
	read(probeEvery+4*time.Hour, 8, wire.HealthOK, "served none newer at 2026-12-12 23:00 UTC")
	f.files["etc/apt/sources.list.d/debian.sources"].ModTime = now.Add(time.Second)
	read(probeEvery+5*time.Hour, 8, wire.HealthOK, "served none newer at 2026-12-12 23:00 UTC")
	f.files["etc/apt/sources.list.d/debian.sources"].Data = []byte("Types: deb deb-src\n")
	read(probeEvery+6*time.Hour, 9, wire.HealthOK, "served none newer at 2026-12-13 01:00 UTC")
	f.files["etc/apt/sources.list.d/vendor.sources"] = &fstest.MapFile{Data: []byte("Types: deb\n"), ModTime: now}
	read(probeEvery+7*time.Hour, 10, wire.HealthOK, "served none newer at 2026-12-13 02:00 UTC")
	f.runs[proxyDump] = "Acquire::http::Proxy \"http://proxy.example:3128/\";\n"
	read(probeEvery+8*time.Hour, 11, wire.HealthOK, "served none newer at 2026-12-13 03:00 UTC")
	// The age is the wall clock's: a monotonic reading stands still while
	// the box is suspended.
	f.h.now = func() time.Time {
		m := time.Now()
		return m.Add(clock.Sub(m))
	}
	read(probeEvery+15*time.Hour, 12, wire.HealthOK, "served none newer at 2026-12-13 10:00 UTC")
	if k := f.h.asked; k == nil || strings.Contains(k.at.String(), "m=") {
		t.Errorf("kept %v: want an answer with no monotonic reading", k)
	}
	// Memory only: a new reader asks at its first read.
	if g := newFake(t); g.h.asked != nil {
		t.Errorf("a new host holds an answer")
	}
}

// TestSecurityMirrorSourcesRead: a kept answer stands only while what
// the probe's apt reads of the sources is byte for byte the same: links
// followed within /etc/apt (config management's), and the lists of
// mirror+file: sources. A file not read is no reuse.
func TestSecurityMirrorSourcesRead(t *testing.T) {
	for name, c := range map[string]struct {
		files  map[string]*fstest.MapFile
		change func(f *fake)
	}{
		"a link's target rewritten": {map[string]*fstest.MapFile{
			"etc/apt/sources.available/extra.sources": {Data: []byte("Types: deb\n")},
			"etc/apt/sources.list.d/extra.sources":    {Data: []byte("../sources.available/extra.sources"), Mode: fs.ModeSymlink},
		}, func(f *fake) {
			f.files["etc/apt/sources.available/extra.sources"] = &fstest.MapFile{Data: []byte("Types: deb\nURIs: http://secmirror2.test:8081/sec2\n")}
		}},
		"a link through a linked directory": {map[string]*fstest.MapFile{
			"etc/apt/cm/v1/extra.sources":          {Data: []byte("Types: deb\n")},
			"etc/apt/cm/v2/extra.sources":          {Data: []byte("Types: deb\nURIs: http://secmirror2.test:8081/sec2\n")},
			"etc/apt/cm/current":                   {Data: []byte("v1"), Mode: fs.ModeSymlink},
			"etc/apt/sources.list.d/extra.sources": {Data: []byte("/etc/apt/cm/current/extra.sources"), Mode: fs.ModeSymlink},
		}, func(f *fake) { f.files["etc/apt/cm/current"].Data = []byte("v2") }},
		"a mirror+file: list rewritten": {map[string]*fstest.MapFile{
			"etc/apt/mirrors.txt":                    {Data: []byte("http://deb.debian.org/debian-security\n")},
			"etc/apt/sources.list.d/mirrors.sources": {Data: []byte("Types: deb\nURIs: mirror+file:/etc/apt/mirrors.txt\nSuites: trixie-security\n")},
		}, func(f *fake) {
			f.files["etc/apt/mirrors.txt"].Data = []byte("http://secmirror2.test:8081/sec2\n")
		}},
		// A Debian cloud image's, as its config_space writes it.
		"a mirror+file:/// list rewritten": {map[string]*fstest.MapFile{
			"etc/apt/mirrors/debian-security.list": {Data: []byte("https://deb.debian.org/debian-security\n")},
			"etc/apt/sources.list.d/debian.sources": {Data: []byte("Types: deb deb-src\nURIs: mirror+file:///etc/apt/mirrors/debian-security.list\nSuites: trixie-security\n" +
				"Components: main\nSigned-By: /usr/share/keyrings/debian-archive-keyring.gpg\n")},
		}, func(f *fake) {
			f.files["etc/apt/mirrors/debian-security.list"].Data = []byte("http://secmirror2.test:8081/sec2\n")
		}},
		"sources.list.d not read": {nil, func(f *fake) {
			f.files["etc/apt/sources.list.d"] = &fstest.MapFile{Data: []byte("not a directory")}
		}},
	} {
		f := newFake(t)
		clock := now
		f.h.now = func() time.Time { return clock }
		maps.Copy(f.files, c.files)
		f.h.securityUpdates(t.Context(), nil)
		clock = now.Add(time.Hour)
		f.h.securityUpdates(t.Context(), nil)
		if f.probes != 1 {
			t.Errorf("%s: %d probes before the change, want the answer kept", name, f.probes)
		}
		c.change(f)
		clock = now.Add(2 * time.Hour)
		if r, _ := f.h.securityUpdates(t.Context(), nil); f.probes != 2 || r.state != wire.HealthOK {
			t.Errorf("%s: %d probes, %s %q; want the change asked again", name, f.probes, r.state, r.says)
		}
	}
}

// TestSecurityMirrorSourcesUnread: a sources file moteld does not read
// whole is no reuse, and a pipe or a large file does not hold the read; a
// mirror list named in a line commented out, and gone, is not one.
func TestSecurityMirrorSourcesUnread(t *testing.T) {
	for name, c := range map[string]struct {
		file   *fstest.MapFile
		probes int
	}{
		"a pipe":                            {&fstest.MapFile{Mode: fs.ModeNamedPipe}, 2},
		"a file past bound":                 {&fstest.MapFile{Data: make([]byte, sourcesMax+1)}, 2},
		"a gone mirror list, commented out": {&fstest.MapFile{Data: []byte("# deb mirror+file:/etc/apt/old-mirrors.txt trixie-security main\n")}, 1},
	} {
		f := newFake(t)
		clock := now
		f.h.now = func() time.Time { return clock }
		f.files["etc/apt/sources.list.d/x.list"] = c.file
		f.h.securityUpdates(t.Context(), nil)
		clock = now.Add(time.Hour)
		if f.h.securityUpdates(t.Context(), nil); f.probes != c.probes {
			t.Errorf("%s: %d probes, want %d", name, f.probes, c.probes)
		}
	}
}

// TestSecurityMirrorRunsOnlyForAFact: a row that looks or cannot tell
// asks no mirror: the probe can only take an ok away, and there is none.
func TestSecurityMirrorRunsOnlyForAFact(t *testing.T) {
	for name, set := range map[string]func(f *fake){
		"a look":           func(f *fake) { f.sys.timerState = "dead" },
		"a could not tell": func(f *fake) { f.errs[catPackages] = errors.New("signal: killed") },
		"no run yet":       func(f *fake) { delete(f.files, stampFile) },
	} {
		f := newFake(t)
		set(f)
		if r, _ := f.h.securityUpdates(t.Context(), nil); r.state == wire.HealthOK || r.state == wire.HealthFact || f.probes != 0 {
			t.Errorf("%s: %s %q, %d probes", name, r.state, r.says, f.probes)
		}
	}
}

// TestSecurityMirrorProxy: the host's proxies go to the probe, and
// nothing else of apt's configuration.
func TestSecurityMirrorProxy(t *testing.T) {
	f := newFake(t)
	f.runs[proxyDump] = "Acquire::http \"\";\nAcquire::http::Proxy \"http://proxy.example:3128/\";\nAcquire::http::Proxy::deb.debian.org \"DIRECT\";\n" +
		"Acquire::http::Pipeline-Depth \"0\";\nAcquire::http::Proxy-Auto-Detect \"\";\nAcquire::HTTPS::PROXY \"http://proxy.example:3128/\";\n"
	if r, _ := f.h.securityUpdates(t.Context(), nil); r.state != wire.HealthOK || f.probes != 1 {
		t.Fatalf("%s %q, %d probes", r.state, r.says, f.probes)
	}
	if want := "Acquire::http::Proxy \"http://proxy.example:3128/\";\nAcquire::http::Proxy::deb.debian.org \"DIRECT\";\nAcquire::HTTPS::PROXY \"http://proxy.example:3128/\";"; f.proxy != want {
		t.Errorf("proxy %q, want %q", f.proxy, want)
	}
}

// TestFramed: the probe's answer is taken only as its script writes it,
// each frame and the files bounded.
func TestFramed(t *testing.T) {
	answer := probeAnswer{exit: 100, uris: securityURI, urisErr: "W: x\n", stdout: got, stderr: "E: x\n"}
	good := framedAnswer(answer, map[string][]byte{servedList: []byte("Codename: trixie-security\n")})
	a, err := framed(good)
	if err != nil || a.exit != 100 || a.urisExit != 0 || a.uris != securityURI || a.urisErr != "W: x\n" || a.stdout != got || a.stderr != "E: x\n" ||
		len(a.lists) != 1 || string(a.lists[servedList]) != "Codename: trixie-security\n" {
		t.Fatalf("%+v, %v", a, err)
	}
	many := map[string][]byte{}
	for i := range listsMax + 1 {
		many[fmt.Sprintf("l%03d_Release", i)] = nil
	}
	outputs := "file uris 0\nfile uriserr 0\nfile stdout 0\nfile stderr 0\n"
	for name, b := range map[string]string{
		"empty":                   "",
		"no exit":                 outputs,
		"one exit":                "exit 0\n" + outputs,
		"an exit not a number":    "exit x 0\n" + outputs,
		"an exit signed":          "exit +1 0\n" + outputs,
		"an exit past 255":        "exit 0 256\n" + outputs,
		"no outputs":              "exit 0 0\n",
		"three outputs":           "exit 0 0\nfile uris 0\nfile uriserr 0\nfile stdout 0\n",
		"outputs out of order":    "exit 0 0\nfile uriserr 0\nfile uris 0\nfile stdout 0\nfile stderr 0\n",
		"a size past the end":     "exit 0 0\nfile uris 9\nx\n",
		"a negative size":         "exit 0 0\nfile uris -1\n",
		"a frame past its bound":  "exit 0 0\nfile uris " + fmt.Sprint(frameMax+1) + "\n" + strings.Repeat("x", frameMax+1) + "file uriserr 0\nfile stdout 0\nfile stderr 0\n",
		"a header past 512 bytes": "exit 0 0\n" + outputs + "file " + strings.Repeat("a", 520) + "_Release 0\n",
		"a list named with a /":   string(framedAnswer(probeAnswer{}, map[string][]byte{"../x_Release": nil})),
		"a list not a Release":    string(framedAnswer(probeAnswer{}, map[string][]byte{"x_Packages": nil})),
		"a list twice":            string(good) + "file " + servedList + " 0\n",
		"bytes after the frames":  string(good) + "x",
		"too many lists":          string(framedAnswer(probeAnswer{}, many)),
	} {
		if _, err := framed([]byte(b)); err == nil {
			t.Errorf("%s: taken", name)
		}
	}
}

// TestReleaseURI: apt's line's URI and suite, as the probe's
// --print-uris writes the release's, as measured on Debian 13.
func TestReleaseURI(t *testing.T) {
	for _, c := range [][3]string{
		{"http://deb.debian.org/debian-security", "trixie-security", "http://deb.debian.org/debian-security/dists/trixie-security/InRelease"},
		{"http://secmirror.test:8080/noflat", "./", "http://secmirror.test:8080/noflat/./InRelease"},
		{"cdrom://[Debian GNU/Linux 13.8.0 _Trixie_ - Official arm64 DVD Binary-1 20261123-11:00]", "trixie", "cdrom://[Debian GNU/Linux 13.8.0 _Trixie_ - Official arm64 DVD Binary-1 20261123-11:00]/dists/trixie/InRelease"},
	} {
		if got := releaseURI(c[0], c[1]); got != c[2] {
			t.Errorf("%s %s: %q, want %q", c[0], c[1], got, c[2])
		}
	}
}

// TestSecurityJournal: the installed packages are dpkg-query's, which
// reads dpkg's journal: a package a killed dpkg left there alone, older
// than the suite's, takes the ok away (measured: an install killed in
// its unpacking is in /var/lib/dpkg/updates and not in the status file).
func TestSecurityJournal(t *testing.T) {
	f := newFake(t)
	f.files["var/lib/dpkg/status"].Data = installed("libssl3t64 arm64 3.5.4-1~deb13u1", "tzdata all 2026a-0+deb13u1")
	f.runs[installedKey] = string(f.files["var/lib/dpkg/status"].Data) + "Package: openssl\nArchitecture: arm64\nVersion: 3.5.1-1\nStatus: install reinstreq half-installed\nSection: utils\n\n"
	r, _ := f.h.securityUpdates(t.Context(), nil)
	want(t, "half-installed in the journal", r, wire.HealthFact, "1 installed package is older than its version in the trixie-security list: openssl")
}

// fakeManager is the user manager as the probe uses it: it writes out
// and errOut to the unit's stdout and stderr, from copies of the
// descriptors it is given, and ends the job as job.
type fakeManager struct {
	out, errOut []byte
	job         string
	hold        bool
	err         error
	name        string
	props       []sddbus.Property
}

func (m *fakeManager) StartTransientUnitContext(_ context.Context, name, _ string, props []sddbus.Property, ch chan<- string) (int, error) {
	m.name, m.props = name, props
	if m.err != nil {
		return 0, m.err
	}
	var files []*os.File
	for _, p := range props {
		if fd, ok := p.Value.Value().(godbus.UnixFD); ok {
			n, err := syscall.Dup(int(fd))
			if err != nil {
				return 0, err
			}
			files = append(files, os.NewFile(uintptr(n), p.Name))
		}
	}
	go func() {
		_, _ = files[0].Write(m.out)
		_, _ = files[1].Write(m.errOut)
		if m.hold {
			time.Sleep(2 * time.Second)
		}
		_ = files[0].Close()
		_ = files[1].Close()
		if m.job != "" {
			ch <- m.job
		}
	}()
	return 1, nil
}

// TestRunProbe: the unit's output is read through the pipes it was
// given, to their end and bounds, then the job's result.
func TestRunProbe(t *testing.T) {
	answer := framedAnswer(probeAnswer{uris: securityURI, stdout: got}, map[string][]byte{servedList: inRelease(now)})
	m := &fakeManager{out: answer, errOut: []byte("sh: note\n"), job: "done"}
	run, err := runProbe(t.Context(), m, "Acquire::http::Proxy \"http://proxy.example:3128/\";")
	if err != nil || run.job != "done" || string(run.out) != string(answer) || string(run.errOut) != "sh: note\n" {
		t.Fatalf("%q, %v", run, err)
	}
	if !strings.HasPrefix(m.name, "motel-aptprobe_") || !strings.HasSuffix(m.name, ".service") {
		t.Errorf("unit %q: liveswap's sweeps take a motel-<app>. name for an app's", m.name)
	}
	for name, c := range map[string]struct {
		within time.Duration
		m      *fakeManager
		says   string
	}{
		"more than the answer's bound": {time.Minute, &fakeManager{out: make([]byte, answerMax+1), job: "done"}, "the probe wrote more than 1048576 bytes"},
		"stderr past its bound":        {time.Minute, &fakeManager{errOut: make([]byte, 5<<10), job: "done"}, "the probe wrote more than 4096 bytes"},
		"output that does not end":     {300 * time.Millisecond, &fakeManager{out: answer, hold: true, job: "done"}, "the probe's output did not end"},
		"no job result":                {300 * time.Millisecond, &fakeManager{out: answer}, "the probe's unit gave no result"},
		"the start refused":            {time.Minute, &fakeManager{err: errors.New("Unit motel-aptprobe_x.service already exists.")}, "already exists"},
	} {
		ctx, cancel := context.WithTimeout(t.Context(), c.within)
		_, err := runProbe(ctx, c.m, "")
		cancel()
		if err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestProbeProperties: what confines the probe's unit (DESIGN-boxhealth.md,
// "The mirror probe").
func TestProbeProperties(t *testing.T) {
	got := map[string]string{}
	for _, p := range probeProperties("PROXY", 7, 8) {
		got[p.Name] += fmt.Sprint(p.Value.Value())
	}
	for name, v := range map[string]string{
		"Type":                         "oneshot",
		"ExecStartEx":                  "[{/bin/sh [/bin/sh -c " + probeScript + " motel-apt-probe PROXY] [no-env-expand]}]",
		"TimeoutStartUSec":             "30000000",
		"StandardOutputFileDescriptor": "7",
		"StandardErrorFileDescriptor":  "8",
		"RestrictAddressFamilies":      "{true [AF_INET AF_INET6]}",
		"TemporaryFileSystem":          "[{/ ro} {/dev/shm ro}]",
		"PrivateUsers":                 "true",
		"PrivateTmpEx":                 "disconnected",
		"PrivateTmp":                   "",
		"PrivatePIDs":                  "yes",
		"ProtectProc":                  "invisible",
		"CapabilityBoundingSet":        "0",
		"NoNewPrivileges":              "true",
		"MemoryMax":                    "134217728",
		"TasksMax":                     "16",
		"CollectMode":                  "inactive-or-failed",
	} {
		if got[name] != v {
			t.Errorf("%s = %q, want %q", name, got[name], v)
		}
	}
	if !strings.Contains(got["BindReadOnlyPaths"], "{/etc/crypto-policies /etc/crypto-policies true") {
		t.Errorf("sqv's policy is not in the probe's view: %s", got["BindReadOnlyPaths"])
	}
	if got["StateDirectory"] != "" {
		t.Errorf("the probe keeps state: %s", got["StateDirectory"])
	}
	for _, p := range []string{"/var", "/run", "/home", "/root", "/etc/motel", "/proc", "/sys"} {
		if strings.Contains(got["BindReadOnlyPaths"], "{"+p+" ") || strings.Contains(got["BindPaths"], p) {
			t.Errorf("%s is in the probe's view: %s", p, got["BindReadOnlyPaths"])
		}
	}
}
