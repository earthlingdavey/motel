package boxhealth

import (
	"context"
	"errors"
	"fmt"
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
// older and, by the probe's rule over apt's lines, every source of the
// suite answered with a list no newer than the one apt holds; anything
// else is the fact with what the probe found. A probe or source that
// failed is logged, and never an ok. The apt lines are Debian 13's
// (apt 3.0.4), measured for each case.
func TestSecurityMirror(t *testing.T) {
	const (
		lists   = "var/lib/apt/lists/"
		summary = "E: Some index files failed to download. They have been ignored, or old ones used instead.\n"
		sec2    = "secmirror2.test:8081_sec2_dists_trixie-security_InRelease"
		trusted = "secmirror.test:8082_debian-security_dists_trixie-security_Release"
	)
	day := now.Add(-24 * time.Hour)
	hold := func(name string, b []byte) func(f *fake) {
		return func(f *fake) { f.files[lists+name] = &fstest.MapFile{Data: b} }
	}
	apt := func(exit int, out, errs string, served ...string) func(f *fake) {
		return func(f *fake) {
			f.aptExit, f.aptOut, f.aptErr = exit, out, errs
			for _, name := range served {
				f.served[name] = listOf("trixie", "", day)
			}
		}
	}
	const (
		sec = "http://secmirror.test:8080/sec trixie-security InRelease"
		inl = "vendor.test:8080_inl_dists_trixie_InRelease"
	)
	for _, c := range []struct {
		name   string
		set    []func(f *fake)
		state  string
		says   string
		logged bool
	}{
		{"the list the mirror serves", nil, wire.HealthOK, "list made 2026-12-11 13:00 UTC, and its mirror serves none newer", false},
		{"a warning on a list apt took", []func(*fake){func(f *fake) {
			f.aptErr = "W: http://deb.debian.org/debian-security/dists/trixie-security/InRelease: Policy will reject signature within a year, see --audit for details\n"
		}}, wire.HealthOK, "and its mirror serves none newer", false},
		{"a mirror's Release left beside its InRelease", []func(*fake){
			hold("deb.debian.org_debian-security_dists_trixie-security_Release", listOf("trixie-security", "", day)),
		}, wire.HealthOK, "list made 2026-12-11 13:00 UTC, and its mirror serves none newer", false},
		{"a list fetched now, the same", []func(*fake){func(f *fake) {
			f.aptOut = "Get:1 http://deb.debian.org/debian-security trixie-security InRelease [43.4 kB]\nFetched 43.4 kB in 0s\n"
		}}, wire.HealthOK, "and its mirror serves none newer", false},
		{"the box's list newer than the mirror's, as a lagging node serves", []func(*fake){func(f *fake) { f.served[servedList] = inRelease(now.Add(-30 * time.Hour)) }},
			wire.HealthOK, "and its mirror serves none newer", false},
		{"the mirror serves a newer list", []func(*fake){func(f *fake) { f.served[servedList] = inRelease(now.Add(-time.Hour)) }},
			wire.HealthFact, "list made 2026-12-11 13:00 UTC; deb.debian.org/debian-security has served a newer one, made 2026-12-12 12:00 UTC", false},
		{"a list of the same minute, newer", []func(*fake){func(f *fake) { f.served[servedList] = inRelease(day.Add(30 * time.Second)) }},
			wire.HealthFact, "has served a newer one, made 2026-12-11 13:00 UTC", false},
		{"older packages beside the newest list", []func(*fake){func(f *fake) { f.files["var/lib/dpkg/status"].Data = twoOlder }}, wire.HealthFact,
			"2 installed packages are older than their version in the trixie-security list: libssl3t64, openssl; list made 2026-12-11 13:00 UTC, and its mirror serves none newer", false},
		{"held as InRelease, served as Release", []func(*fake){func(f *fake) {
			f.served = map[string][]byte{strings.Replace(servedList, "InRelease", "Release", 1): inRelease(day)}
		}}, wire.HealthOK, "and its mirror serves none newer", false},
		{"both served, Release the newer", []func(*fake){func(f *fake) {
			f.served[strings.Replace(servedList, "InRelease", "Release", 1)] = inRelease(now.Add(-2 * time.Hour))
		}}, wire.HealthFact, "has served a newer one, made 2026-12-12 11:00 UTC", false},
		{"other suites answered, held and served", []func(*fake){
			hold("deb.debian.org_debian_dists_trixie_InRelease", listOf("trixie", "stable", now.Add(-40*24*time.Hour))),
			func(f *fake) {
				f.aptOut = "Hit:1 http://deb.debian.org/debian trixie InRelease\n" + hit
				f.served["deb.debian.org_debian_dists_trixie_InRelease"] = listOf("trixie", "stable", now.Add(-time.Hour))
			}}, wire.HealthOK, "and its mirror serves none newer", false},
		{"a second mirror at a path of its own, written stable-security", []func(*fake){
			hold("secmirror.test:8080_mirror_dists_stable-security_InRelease", inRelease(day)),
			func(f *fake) {
				f.aptOut += "Hit:2 http://secmirror.test:8080/mirror stable-security InRelease\n"
				f.served["secmirror.test:8080_mirror_dists_stable-security_InRelease"] = inRelease(day)
			}}, wire.HealthOK, "and its 2 mirrors serve none newer", false},
		{"a second mirror, down at the host's update, serving at the probe", []func(*fake){func(f *fake) {
			f.aptOut += "Get:2 http://secmirror2.test:8081/sec2 trixie-security InRelease [849 B]\n"
			f.served[sec2] = inRelease(now.Add(-time.Hour))
		}}, wire.HealthFact, "list made 2026-12-11 13:00 UTC; secmirror2.test:8081/sec2 serves one apt does not hold", false},
		{"a second mirror, down at both", []func(*fake){func(f *fake) {
			f.aptExit, f.aptOut = 100, hit+"Err:2 http://secmirror2.test:8081/sec2 trixie-security InRelease\n  Could not connect to secmirror2.test:8081 (127.0.0.1). - connect (111: Connection refused)\n"
			f.aptErr = "E: Failed to fetch http://secmirror2.test:8081/sec2/dists/trixie-security/InRelease  Could not connect to secmirror2.test:8081 (127.0.0.1). - connect (111: Connection refused)\n" + summary
		}}, wire.HealthFact, "list made 2026-12-11 13:00 UTC; secmirror2.test:8081/sec2 could not be asked: Could not connect to secmirror2.test", true},
		{"a vendor source answering 404", []func(*fake){func(f *fake) {
			f.aptExit, f.aptOut = 100, hit+"Ign:2 http://vendor.test:8080/nothing trixie InRelease\n  404  File not found\nErr:3 http://vendor.test:8080/nothing trixie Release\n  404  File not found\n"
			f.aptErr = "E: The repository 'http://vendor.test:8080/nothing trixie Release' does not have a Release file.\n"
		}}, wire.HealthFact, "vendor.test:8080/nothing could not be asked: 404 File not found", true},
		{"a vendor host that does not resolve", []func(*fake){func(f *fake) {
			f.aptExit, f.aptOut = 100, hit+"Err:2 http://nohost.invalid/vendor trixie InRelease\n  Could not resolve 'nohost.invalid'\n"
			f.aptErr = "E: Failed to fetch http://nohost.invalid/vendor/dists/trixie/InRelease  Could not resolve 'nohost.invalid'\n" + summary
		}}, wire.HealthFact, "nohost.invalid/vendor could not be asked: Could not resolve", true},
		{"a cdrom line", []func(*fake){func(f *fake) {
			disc := "cdrom://[Debian GNU/Linux 13.8.0 _Trixie_ - Official arm64 DVD Binary-1 with firmware 20261115-10:00]"
			f.aptExit, f.aptOut = 100, "Ign:1 "+disc+" trixie InRelease\nErr:2 "+disc+" trixie Release\n  Please use apt-cdrom to make this CD-ROM recognized by APT. apt-get update cannot be used to add new CD-ROMs\n"+hit
			f.aptErr = "E: The repository '" + disc + " trixie Release' does not have a Release file.\n"
		}}, wire.HealthFact, "[Debian GNU/Linux 13.8.0 _Trixie_ - … could not be asked: Please use apt-cdrom", true},
		{"a file: source out of the unit's view, held, of another suite", []func(*fake){
			hold("_srv_filerepo_dists_trixie_InRelease", listOf("trixie", "", day)),
			func(f *fake) {
				f.aptExit, f.aptOut = 100, "Ign:1 file:/srv/filerepo trixie InRelease\nErr:2 file:/srv/filerepo trixie Release\n  File not found - /srv/filerepo/dists/trixie/Release\n"+hit
				f.aptErr = "E: The repository 'file:/srv/filerepo trixie Release' no longer has a Release file.\n"
			}}, wire.HealthOK, "and its mirror serves none newer", false},
		{"a trusted=yes source with Release alone, as one with a user and password in its URI is written", []func(*fake){
			hold("local.test:8080_trusted_dists_trixie_Release", listOf("trixie", "", day)),
			func(f *fake) {
				f.aptOut += "Ign:2 http://local.test:8080/trusted trixie InRelease\nHit:3 http://local.test:8080/trusted trixie Release\nIgn:4 http://local.test:8080/trusted trixie Release.gpg\n"
				f.served["local.test:8080_trusted_dists_trixie_Release"] = listOf("trixie", "", day)
			}}, wire.HealthOK, "and its mirror serves none newer", false},
		{"a flat trusted=yes file: source out of the view", []func(*fake){
			hold("_srv_flat_._Release", []byte("Origin: local\n\n")),
			func(f *fake) { f.aptOut = "Ign:1 file:/srv/flat ./ InRelease\nIgn:2 file:/srv/flat ./ Release\n" + hit }}, wire.HealthOK, "serves none newer", false},
		{"a trusted=yes mirror of the suite, held, refused at the probe", []func(*fake){
			hold(trusted, inRelease(day)),
			func(f *fake) {
				f.aptExit, f.aptOut = 100, hit+"Err:2 http://secmirror.test:8082/debian-security trixie-security InRelease\n  Could not connect to secmirror.test:8082 (127.0.0.1). - connect (111: Connection refused)\n"
				f.aptErr = "E: Failed to fetch http://secmirror.test:8082/debian-security/dists/trixie-security/InRelease  Could not connect to secmirror.test:8082 (127.0.0.1). - connect (111: Connection refused)\n" + summary
			}}, wire.HealthFact, "secmirror.test:8082/debian-security could not be asked: Could not connect", true},
		{"a trusted=yes mirror of the suite, held, 404 at the probe: Ign alone, exit 0", []func(*fake){
			hold(trusted, inRelease(day)),
			func(f *fake) {
				f.aptOut += "Ign:2 http://secmirror.test:8082/debian-security trixie-security InRelease\n  404  File not found\nIgn:3 http://secmirror.test:8082/debian-security trixie-security Release\n  404  File not found\n"
			}}, wire.HealthFact, "secmirror.test:8082/debian-security gave the probe no list", false},
		{"a key the host lacks", []func(*fake){func(f *fake) {
			f.aptExit = 100
			f.aptOut += "Get:2 http://vendor.test:8080/keyless trixie InRelease [849 B]\nErr:2 http://vendor.test:8080/keyless trixie InRelease\n  Sub-process /usr/bin/sqv returned an error code (1), error message is: Missing key 1B74FB554AB9D14931D7255CEFFD61320174C8C8, which is needed to verify signature.\n"
			f.aptErr = "W: OpenPGP signature verification failed: http://vendor.test:8080/keyless trixie InRelease: Sub-process /usr/bin/sqv returned an error code (1), error message is: Missing key 1B74FB554AB9D14931D7255CEFFD61320174C8C8, which is needed to verify signature.\nE: The repository 'http://vendor.test:8080/keyless trixie InRelease' is not signed.\n"
		}}, wire.HealthFact, "vendor.test:8080/keyless could not be asked: Missing key 1B74FB554AB9D14931D7255C", true},
		{"the security mirror's key out of the view, after a Hit", []func(*fake){func(f *fake) {
			f.aptExit = 100
			f.aptOut += "Err:1 http://deb.debian.org/debian-security trixie-security InRelease\n  Sub-process /usr/bin/sqv returned an error code (1), error message is: Error: Failed to parse keyring \"/opt/key.pgp\"\n"
			f.aptErr = "W: An error occurred during the signature verification. The repository is not updated and the previous index files will be used. OpenPGP signature verification failed: http://deb.debian.org/debian-security trixie-security InRelease: Sub-process /usr/bin/sqv returned an error code (1)\n"
		}}, wire.HealthFact, "deb.debian.org/debian-security could not be asked: Error: Failed to parse keyring", true},
		{"a vendor source held, of another suite, down at the probe", []func(*fake){
			hold("vendor.test:8082_vendor_dists_trixie_InRelease", listOf("trixie", "", day)),
			func(f *fake) {
				f.aptExit, f.aptOut = 100, hit+"Err:2 http://vendor.test:8082/vendor trixie InRelease\n  Could not connect to vendor.test:8082 (127.0.0.1). - connect (111: Connection refused)\n"
				f.aptErr = "E: Failed to fetch http://vendor.test:8082/vendor/dists/trixie/InRelease  Could not connect to vendor.test:8082 (127.0.0.1). - connect (111: Connection refused)\n" + summary
			}}, wire.HealthOK, "and its mirror serves none newer", false},
		// The rest are the lines of each case measured for #737's rule,
		// as the probe got them.
		{"the resolver never answers", []func(*fake){apt(100, "Err:1 http://deb.debian.org/debian-security trixie-security InRelease\n  Temporary failure resolving 'deb.debian.org'\n",
			"E: Failed to fetch http://deb.debian.org/debian-security/dists/trixie-security/InRelease  Temporary failure resolving 'deb.debian.org'\n"+summary)},
			wire.HealthFact, "deb.debian.org/debian-security could not be asked: Temporary failure resolving", true},
		{"404 for InRelease, a signed Release", []func(*fake){
			hold("secmirror.test:8080_rel_dists_trixie-security_Release", inRelease(day)),
			apt(0, hit+"Ign:1 http://secmirror.test:8080/rel trixie-security InRelease\nGet:2 http://secmirror.test:8080/rel trixie-security Release [1142 B]\nGet:3 http://secmirror.test:8080/rel trixie-security Release.gpg [248 B]\n", ""),
			func(f *fake) { f.served["secmirror.test:8080_rel_dists_trixie-security_Release"] = inRelease(day) },
		}, wire.HealthOK, "and its 2 mirrors serve none newer", false},
		{"a tampered InRelease", []func(*fake){apt(100, hit+"Get:2 "+sec+" [1439 B]\nErr:2 "+sec+"\n  Sub-process /usr/bin/sqv returned an error code (1), error message is: Verifying signature:            Message has been manipulated\n",
			"W: OpenPGP signature verification failed: "+sec+": Sub-process /usr/bin/sqv returned an error code (1), error message is: Verifying signature:            Message has been manipulated\nE: The repository '"+sec+"' is not signed.\n")},
			wire.HealthFact, "secmirror.test:8080/sec could not be asked: Verifying signature: Message has bee", true},
		{"an unsigned Release: an E: line, no Err:", []func(*fake){apt(100, hit+"Ign:2 http://secmirror.test:8080/uns trixie-security InRelease\nGet:3 http://secmirror.test:8080/uns trixie-security Release [1142 B]\nIgn:4 http://secmirror.test:8080/uns trixie-security Release.gpg\n",
			"E: The repository 'http://secmirror.test:8080/uns trixie-security Release' is not signed.\n")},
			wire.HealthFact, "secmirror.test:8080/uns could not be asked: The repository is not signed.", true},
		{"an expired list served", []func(*fake){apt(100, hit+"Get:2 http://secmirror.test:8080/exp trixie-security InRelease [1439 B]\n",
			"E: Release file for http://secmirror.test:8080/exp/dists/trixie-security/InRelease is expired (invalid since 3d 0h 0min 0s). Updates for this repository will not be applied.\n")},
			wire.HealthFact, "secmirror.test:8080/exp could not be asked: Release file for is expired (invalid", true},
		{"the held list past its Valid-Until, a Hit", []func(*fake){apt(100, "Hit:1 http://deb.debian.org/debian-security trixie-security InRelease\n",
			"E: Release file for http://deb.debian.org/debian-security/dists/trixie-security/InRelease is expired (invalid since 5s). Updates for this repository will not be applied.\n")},
			wire.HealthFact, "deb.debian.org/debian-security could not be asked: Release file for is expired (invalid", true},
		{"a server that never answers", []func(*fake){apt(100, hit+"Err:2 http://127.0.0.1:8081/sec trixie-security InRelease\n  Connection failed [IP: 127.0.0.1 8081]\n",
			"E: Failed to fetch http://127.0.0.1:8081/sec/dists/trixie-security/InRelease  Connection failed [IP: 127.0.0.1 8081]\n"+summary)},
			wire.HealthFact, "127.0.0.1:8081/sec could not be asked: Connection failed [IP: 127.0.0.1 808", true},
		{"a 302 to another port: lines name the target", []func(*fake){
			hold("127.0.0.1:8083_sec_dists_trixie-security_InRelease", inRelease(day)),
			apt(0, hit+"Get:2 http://127.0.0.1:8080/sec trixie-security InRelease [1439 B]\n", ""),
			func(f *fake) { f.served["127.0.0.1:8083_sec_dists_trixie-security_InRelease"] = inRelease(day) },
		}, wire.HealthFact, "127.0.0.1:8080/sec gave the probe no list; 127.0.0.1:8083/sec gave the probe no list", false},
		{"two sources, one refused, one not valid yet", []func(*fake){apt(100, hit+"Err:2 http://127.0.0.1:8099/sec trixie-security InRelease\n  Could not connect to 127.0.0.1:8099 (127.0.0.1). - connect (111: Connection refused)\nGet:3 "+sec+" [1439 B]\n",
			"E: Release file for http://secmirror.test:8080/sec/dists/trixie-security/InRelease is not valid yet (invalid for another 1min 50s). Updates for this repository will not be applied.\n")},
			wire.HealthFact, "secmirror.test:8080/sec could not be asked: Release file for is not valid yet", true},
		{"a proxy that refuses", []func(*fake){apt(100, "Err:1 http://deb.debian.org/debian-security trixie-security InRelease\n  Could not connect to 127.0.0.1:9 (127.0.0.1). - connect (111: Connection refused)\n",
			"E: Failed to fetch http://deb.debian.org/debian-security/dists/trixie-security/InRelease  Could not connect to 127.0.0.1:9 (127.0.0.1). - connect (111: Connection refused)\n"+summary)},
			wire.HealthFact, "deb.debian.org/debian-security could not be asked: Could not connect to 127.0.0.1:9", true},
		{"an inline Signed-By key", []func(*fake){apt(0, hit+"Get:2 http://vendor.test:8080/inl trixie InRelease [1421 B]\n", "", inl)}, wire.HealthOK, "and its mirror serves none newer", false},
		{"no Packages for this architecture", []func(*fake){apt(0, hit+"Get:2 http://vendor.test:8080/a64 trixie InRelease [1421 B]\n", "", "vendor.test:8080_a64_dists_trixie_InRelease")},
			wire.HealthOK, "and its mirror serves none newer", false},
		{"a deb-src source alone", []func(*fake){apt(0, hit+"Get:2 http://vendor.test:8080/inl trixie InRelease [1421 B]\n", "", inl)}, wire.HealthOK, "and its mirror serves none newer", false},
		{"an Enabled: no entry: no line", []func(*fake){apt(0, hit, "")}, wire.HealthOK, "and its mirror serves none newer", false},
		{"the host's sqv policy refuses", []func(*fake){apt(100, "Get:1 http://deb.debian.org/debian-security trixie-security InRelease [43.4 kB]\nErr:1 http://deb.debian.org/debian-security trixie-security InRelease\n  Sub-process /usr/bin/sqv returned an error code (1), error message is: Signing key on 05AB90340C0C5E797F44A8C8254CF3B5AEC0A8F0 is not bound:            primary key   because: Policy rejected non-revocation signature (DirectKey)\n",
			"W: An error occurred during the signature verification. The repository is not updated and the previous index files will be used. OpenPGP signature verification failed: http://deb.debian.org/debian-security trixie-security InRelease: Sub-process /usr/bin/sqv returned an error code (1)\n")},
			wire.HealthFact, "deb.debian.org/debian-security could not be asked: Signing key on 05AB90340C0C5E797F44A", true},
		{"Conflicting distribution, at exit 0", []func(*fake){
			hold("secmirror.test:8080_sec_dists_my-security_InRelease", inRelease(day)),
			apt(0, hit+"Get:2 http://secmirror.test:8080/sec my-security InRelease [1439 B]\n",
				"W: http://secmirror.test:8080/sec/dists/my-security/InRelease: Policy will reject signature within a year, see --audit for details\nW: Conflicting distribution: http://secmirror.test:8080/sec my-security InRelease (expected my-security but got trixie-security)\n"),
			func(f *fake) { f.served["secmirror.test:8080_sec_dists_my-security_InRelease"] = inRelease(day) },
		}, wire.HealthOK, "and its 2 mirrors serve none newer", false},
		{"a W: line on a URI no line of the run named", []func(*fake){apt(0, hit, "W: http://other.test/x/dists/trixie-security/InRelease: Policy will reject signature within a year, see --audit for details\n")},
			wire.HealthFact, "its mirror could not be asked: W: Policy will reject signature within a year", true},
		{"a sources file apt could not read: exit 0", []func(*fake){func(f *fake) {
			f.aptErr = "W: Unable to read /etc/apt/sources.list.d/vendor.list - open (13: Permission denied)\n"
		}}, wire.HealthFact, "its mirror could not be asked: W: Unable to read /etc/apt/sources.list.d/vendor.list", true},
		{"two sources of one list name", []func(*fake){func(f *fake) {
			f.aptOut += "Hit:2 https://deb.debian.org/debian-security trixie-security InRelease\n"
		}}, wire.HealthFact, "https://deb.debian.org/debian-security shares its list name with another source", true},
		{"exit 100 naming no source", []func(*fake){func(f *fake) { f.aptExit, f.aptErr = 100, summary }}, wire.HealthFact,
			"its mirror could not be asked: apt-get update exited 100 and named no source", true},
		{"apt-get killed", []func(*fake){func(f *fake) { f.aptExit = 143 }}, wire.HealthFact, "its mirror could not be asked: apt-get update exited 143", true},
		{"a job not done: a server that drips, killed", []func(*fake){func(f *fake) {
			f.run = &probeRun{job: "failed", out: framedAnswer(143, hit+"Get:2 http://127.0.0.1:8082/sec trixie-security InRelease [100 kB]\n", "Terminated\n", f.served)}
		}}, wire.HealthFact, "its mirror could not be asked: the probe's unit ended failed", true},
		{"the unit not started", []func(*fake){func(f *fake) {
			f.probeErr = errors.New("dial unix /run/user/994/systemd/private: connect: no such file or directory")
		}}, wire.HealthFact, "its mirror could not be asked: dial unix /run/user/994/systemd/private", true},
		{"an answer not framed", []func(*fake){func(f *fake) { f.run = &probeRun{job: "done", out: []byte("Hit:1 all is well\n")} }},
			wire.HealthFact, "its mirror could not be asked: the probe's answer begins \"Hit:1 all is well\"", true},
		{"a Hit with no list", []func(*fake){func(f *fake) { f.served = nil }}, wire.HealthFact,
			"deb.debian.org/debian-security gave the probe no list", false},
		{"no line for the held list", []func(*fake){func(f *fake) { f.aptOut = "" }}, wire.HealthFact,
			"deb.debian.org/debian-security gave the probe no list", false},
		{"a list served of another suite", []func(*fake){func(f *fake) { f.served[servedList] = listOf("forky-security", "stable-security", now) }},
			wire.HealthFact, "deb.debian.org/debian-security gave the probe no list", false},
		{"a list of the suite served with no Date", []func(*fake){func(f *fake) { f.served[servedList] = []byte("Codename: trixie-security\n\n") }},
			wire.HealthFact, "deb.debian.org/debian-security could not be asked: its list no Date field", true},
		{"a Proxy-Auto-Detect program", []func(*fake){func(f *fake) {
			f.runs[proxyDump] = "Acquire::http \"\";\nAcquire::http::Proxy-Auto-Detect \"/usr/bin/auto-apt-proxy\";\n"
		}}, wire.HealthFact, "list made 2026-12-11 13:00 UTC; its mirror was not asked, as apt's configuration sets Acquire::http::Proxy-Auto-Detect", false},
		{"the old name of Proxy-Auto-Detect, in another case", []func(*fake){func(f *fake) {
			f.runs[proxyDump] = "Acquire::https::proxyautodetect \"/usr/local/bin/pick\";\n"
		}}, wire.HealthFact, "apt's configuration sets Acquire::https::proxyautodetect", false},
		{"apt-config failed", []func(*fake){func(f *fake) { f.errs[proxyDump] = errors.New("/usr/bin/apt-config: exit status 100") }}, wire.HealthFact,
			"its mirror could not be asked: /usr/bin/apt-config: exit status 100", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFake(t)
			for _, set := range c.set {
				set(f)
			}
			r, _ := f.h.securityUpdates(t.Context(), nil)
			want(t, c.name, r, c.state, c.says)
			if r.do != "" {
				t.Errorf("do %q", r.do)
			}
			// The client cuts a line at 200 runes (client/internal/render's
			// LineMax): what the probe found must be in it.
			if i := strings.Index(r.says, c.says); i < 0 || utf8.RuneCountInString(r.says[:i+len(c.says)]) > 200 {
				t.Errorf("past 200 runes: %q", r.says)
			}
			if r.state == wire.HealthOK && utf8.RuneCountInString(r.says) > 200 {
				t.Errorf("an ok of %d runes", utf8.RuneCountInString(r.says))
			}
			if logged := len(f.logs.All()) > 0; logged != c.logged {
				t.Errorf("journal lines %d, want logged %t", len(f.logs.All()), c.logged)
			}
		})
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
	good := framedAnswer(100, hit, "E: x\n", map[string][]byte{servedList: []byte("Codename: trixie-security\n")})
	a, err := framed(good)
	if err != nil || a.exit != 100 || a.stdout != hit || a.stderr != "E: x\n" || len(a.lists) != 1 || string(a.lists[servedList]) != "Codename: trixie-security\n" {
		t.Fatalf("%+v, %v", a, err)
	}
	many := map[string][]byte{}
	for i := range listsMax + 1 {
		many[fmt.Sprintf("l%03d_Release", i)] = nil
	}
	for name, b := range map[string]string{
		"empty":                   "",
		"no exit":                 "file stdout 0\nfile stderr 0\n",
		"an exit not a number":    "exit x\nfile stdout 0\nfile stderr 0\n",
		"an exit past 255":        "exit 256\nfile stdout 0\nfile stderr 0\n",
		"no outputs":              "exit 0\n",
		"stderr alone":            "exit 0\nfile stderr 0\n",
		"stdout twice":            "exit 0\nfile stdout 0\nfile stdout 0\n",
		"a size past the end":     "exit 0\nfile stdout 9\nHit:1\n",
		"a negative size":         "exit 0\nfile stdout -1\n",
		"a frame past its bound":  "exit 0\nfile stdout " + fmt.Sprint(frameMax+1) + "\n" + strings.Repeat("x", frameMax+1) + "file stderr 0\n",
		"a header past 512 bytes": "exit 0\nfile stdout 0\nfile stderr 0\nfile " + strings.Repeat("a", 520) + "_Release 0\n",
		"a list named with a /":   string(framedAnswer(0, "", "", map[string][]byte{"../x_Release": nil})),
		"a list not a Release":    string(framedAnswer(0, "", "", map[string][]byte{"x_Packages": nil})),
		"a list twice":            string(good) + "file " + servedList + " 0\n",
		"bytes after the frames":  string(good) + "x",
		"too many lists":          string(framedAnswer(0, "", "", many)),
	} {
		if _, err := framed([]byte(b)); err == nil {
			t.Errorf("%s: taken", name)
		}
	}
}

// TestStemOf: apt's names of a source's lists (URItoFileName), as
// measured on Debian 13.
func TestStemOf(t *testing.T) {
	for _, c := range [][3]string{
		{"http://deb.debian.org/debian-security", "trixie-security", "deb.debian.org_debian-security_dists_trixie-security_"},
		{"http://secmirror.test:8080/mirror/", "stable-security", "secmirror.test:8080_mirror_dists_stable-security_"},
		{"https://user:pass@local.test:8080/trusted", "trixie", "local.test:8080_trusted_dists_trixie_"},
		{"file:/srv/filerepo", "trixie", "_srv_filerepo_dists_trixie_"},
		{"file:/srv/flat", "./", "_srv_flat_._"},
		{"http://example.org/a_b~c", "x", "example.org_a%5fb%7ec_dists_x_"},
	} {
		if got := stemOf(c[0], c[1]); got != c[2] {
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
	answer := framedAnswer(0, hit, "", map[string][]byte{servedList: inRelease(now)})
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
		"StateDirectory":               "[motel-apt-probe]",
		"RestrictAddressFamilies":      "{true [AF_INET AF_INET6]}",
		"TemporaryFileSystem":          "[{/ ro} {/dev/shm ro}]",
		"PrivateUsers":                 "true",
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
	for _, p := range []string{"/var", "/run", "/home", "/root", "/etc/motel", "/proc", "/sys"} {
		if strings.Contains(got["BindReadOnlyPaths"], "{"+p+" ") || strings.Contains(got["BindPaths"], p) {
			t.Errorf("%s is in the probe's view: %s", p, got["BindReadOnlyPaths"])
		}
	}
}
