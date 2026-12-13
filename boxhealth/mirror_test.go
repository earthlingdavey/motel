package boxhealth

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/smallhoursorg/motel/liveswap/wire"
)

// TestSecurityMirror: the security row is ok only where nothing is
// older and the probe, run to the end with no error, found each list
// apt holds dated at or after its mirror's; anything else is the fact
// with what the probe found. A probe that fails is logged, and never
// an ok.
func TestSecurityMirror(t *testing.T) {
	const listsOf = "var/lib/apt/lists/"
	refused := "E: Failed to fetch http://deb.debian.org/debian-security/dists/trixie-security/InRelease  Could not connect to deb.debian.org:80 (151.101.2.132), connection timed out\n" +
		"E: Some index files failed to download. They have been ignored, or old ones used instead.\n"
	for _, c := range []struct {
		name   string
		set    func(f *fake)
		state  string
		says   string
		logged bool
	}{
		{"the list the mirror serves", func(*fake) {}, wire.HealthOK,
			"list made 2026-12-11 13:00 UTC, and its mirror serves none newer", false},
		{"a list fetched now, the same", func(f *fake) {
			f.probeOut = "Get:1 http://deb.debian.org/debian-security trixie-security InRelease [43.4 kB]\nFetched 43.4 kB in 0s\n"
		}, wire.HealthOK, "and its mirror serves none newer", false},
		{"the box's list newer than the mirror's, as a lagging node serves", func(f *fake) {
			f.served[servedList] = inRelease(now.Add(-30 * time.Hour))
		}, wire.HealthOK, "and its mirror serves none newer", false},
		{"the mirror serves a newer list", func(f *fake) {
			f.served[servedList] = inRelease(now.Add(-time.Hour))
		}, wire.HealthFact, "list made 2026-12-11 13:00 UTC; deb.debian.org/debian-security has served a newer one, made 2026-12-12 12:00 UTC", false},
		{"older packages beside the newest list", func(f *fake) { f.files["var/lib/dpkg/status"].Data = twoOlder }, wire.HealthFact,
			"2 installed packages are older than their version in the trixie-security list: libssl3t64, openssl; list made 2026-12-11 13:00 UTC, and its mirror serves none newer", false},
		{"apt-get update failed", func(f *fake) {
			f.probeOut, f.probeErrOut, f.probeErr = "Err:1 http://deb.debian.org/debian-security trixie-security InRelease\n  Could not connect\n", refused, errors.New("/usr/bin/apt-get: exit status 100")
		},
			wire.HealthFact, "list made 2026-12-11 13:00 UTC; deb.debian.org/debian-security could not be asked: Could not connect", true},
		{"a key the host does not trust", func(f *fake) {
			f.probeOut, f.probeErr = "Err:1 http://deb.debian.org/debian-security trixie-security InRelease\n  Sub-process /usr/bin/sqv returned an error code (1), error message is: Missing key B0CAB9266E8C3929798B3EEEBDE6D2B9216EC7A8, which is needed to verify signature.\n", errors.New("/usr/bin/apt-get: exit status 100")
		}, wire.HealthFact, "deb.debian.org/debian-security could not be asked: Missing key", true},
		{"an E: line alone", func(f *fake) {
			f.probeErrOut, f.probeErr = "E: The repository 'http://deb.debian.org/debian-security trixie-security InRelease' is no longer signed.\n", errors.New("/usr/bin/apt-get: exit status 100")
		}, wire.HealthFact, "deb.debian.org/debian-security could not be asked: E: The repository is no longer signed.;", true},
		{"an Err: line, exit 0", func(f *fake) {
			f.probeOut = "Err:1 http://deb.debian.org/debian-security trixie-security InRelease\n  Connection failed [IP: 151.101.2.132 80]\n"
		}, wire.HealthFact, "deb.debian.org/debian-security could not be asked: Connection failed [IP: 151.101.2.132 80]", true},
		{"a W: line, exit 0", func(f *fake) {
			f.probeErrOut = "W: Conflicting distribution: http://deb.debian.org/debian-security trixie-security InRelease\n"
		},
			wire.HealthFact, "its mirror could not be asked: W: Conflicting distribution", true},
		{"apt-get killed at the timeout", func(f *fake) {
			f.probeOut, f.probeErr = "Get:1 http://deb.debian.org/debian-security trixie-security InRelease [43.4 kB]\n", errors.New("/usr/bin/apt-get gave no answer in 30s")
		},
			wire.HealthFact, "its mirror could not be asked: /usr/bin/apt-get gave no answer in 30s", true},
		{"a Proxy-Auto-Detect program", func(f *fake) {
			f.runs[proxyDump] = "Acquire::http \"\";\nAcquire::http::Proxy-Auto-Detect \"/usr/bin/auto-apt-proxy\";\n"
		}, wire.HealthFact, "list made 2026-12-11 13:00 UTC; its mirror was not asked, as apt's configuration sets Acquire::http::Proxy-Auto-Detect", false},
		{"the old name of Proxy-Auto-Detect, in another case", func(f *fake) {
			f.runs[proxyDump] = "Acquire::https::proxyautodetect \"/usr/local/bin/pick\";\n"
		}, wire.HealthFact, "apt's configuration sets Acquire::https::proxyautodetect", false},
		{"no source of the suite", func(f *fake) {
			f.runs[indexTargets] = strings.Split(securityTargets, "\n\n")[0]
			f.runs[allTargets] = noReleaseInfo(f.runs[indexTargets])
		}, wire.HealthFact,
			"its mirror was not asked: apt-get indextargets names no source of the trixie-security suite", false},
		{"apt-config failed", func(f *fake) { f.errs[proxyDump] = errors.New("/usr/bin/apt-config: exit status 100") }, wire.HealthFact,
			"its mirror could not be asked: /usr/bin/apt-config: exit status 100", true},
		{"indextargets failed", func(f *fake) {
			f.errs[indexTargets] = errors.New("/usr/bin/apt-get: exit status 100: E: The list of sources could not be read.")
		},
			wire.HealthFact, "its mirror could not be asked: /usr/bin/apt-get: exit status 100: E: The list of sources co…", true},
		{"no list stored of the held one's name", func(f *fake) {
			f.served = map[string][]byte{"deb.debian.org_debian-security_dists_stable-security_InRelease": inRelease(now.Add(-24 * time.Hour))}
		}, wire.HealthFact, "list made 2026-12-11 13:00 UTC; deb.debian.org/debian-security: the probe stored no list of its name", false},
		{"held as InRelease, served as Release", func(f *fake) {
			f.served = map[string][]byte{strings.Replace(servedList, "InRelease", "Release", 1): inRelease(now.Add(-24 * time.Hour))}
		}, wire.HealthOK, "and its mirror serves none newer", false},
		{"held as Release, served as InRelease", func(f *fake) {
			f.files[listsOf+strings.Replace(servedList, "InRelease", "Release", 1)] = f.files[securityListFile]
			delete(f.files, securityListFile)
		}, wire.HealthOK, "and its mirror serves none newer", false},
		{"both served, Release the newer", func(f *fake) {
			f.served[strings.Replace(servedList, "InRelease", "Release", 1)] = inRelease(now.Add(-2 * time.Hour))
		}, wire.HealthFact, "has served a newer one, made 2026-12-12 11:00 UTC", false},
		{"a list served of another suite", func(f *fake) {
			f.served[servedList] = []byte(strings.Replace(string(inRelease(now.Add(-24*time.Hour))), "Codename: trixie-security", "Codename: bookworm-security", 1))
		}, wire.HealthFact, "its mirror could not be asked: deb.debian.org_debian-security_dists_trixie-security_InRelea…", true},
		{"a list served with no Date", func(f *fake) { f.served[servedList] = []byte("Codename: trixie-security\n\n") }, wire.HealthFact,
			"its mirror could not be asked: deb.debian.org_debian-security_dists_trixie-security_InRelea…", true},
		{"two mirrors, each newest", func(f *fake) {
			f.files[listsOf+"security.example_debian_dists_trixie-security_InRelease"] = f.files[securityListFile]
			f.served["security.example_debian_dists_trixie-security_InRelease"] = inRelease(now.Add(-24 * time.Hour))
		}, wire.HealthOK, "and its 2 mirrors serve none newer", false},
		{"two mirrors, one behind", func(f *fake) {
			f.files[listsOf+"security.example_debian_dists_trixie-security_InRelease"] = f.files[securityListFile]
			f.served["security.example_debian_dists_trixie-security_InRelease"] = inRelease(now.Add(-time.Hour))
		}, wire.HealthFact, "made 2026-12-11 13:00 UTC; security.example/debian has served a newer one, made 2026-12-12 12:00 UTC", false},
		{"a mirror of the suite whose list apt does not hold, its update having failed", func(f *fake) {
			f.runs[allTargets] += "\n\n" + stableB
			f.served["127.0.0.1:8081_good_dists_stable-security_InRelease"] = inRelease(now.Add(-time.Hour))
		}, wire.HealthFact, "list made 2026-12-11 13:00 UTC; 127.0.0.1:8081/good serves one apt does not hold", false},
		{"one apt does not hold, and as old as the held one", func(f *fake) {
			f.runs[allTargets] += "\n\n" + stableB
			f.served["127.0.0.1:8081_good_dists_stable-security_InRelease"] = inRelease(now.Add(-24 * time.Hour))
		}, wire.HealthFact, "127.0.0.1:8081/good serves one apt does not hold", false},
		{"a source of another suite whose list apt does not hold", func(f *fake) {
			f.runs[allTargets] += "\n\n" + stableB
			f.served["127.0.0.1:8081_good_dists_stable-security_InRelease"] = []byte(strings.Replace(string(inRelease(now.Add(-time.Hour))), "Codename: trixie-security", "Codename: trixie", 1))
		}, wire.HealthOK, "and its mirror serves none newer", false},
		{"one apt does not hold, with no Date", func(f *fake) {
			f.runs[allTargets] += "\n\n" + stableB
			f.served["127.0.0.1:8081_good_dists_stable-security_InRelease"] = []byte("Codename: trixie-security\n\n")
		}, wire.HealthFact, "its mirror could not be asked: 127.0.0.1:8081_good_dists_stable-security_InRelease: no Date…", true},
		{"an unparsed list of a mirror apt does not hold", func(f *fake) {
			f.runs[allTargets] += "\n\n" + stableB
			f.served["127.0.0.1:8081_good_dists_stable-security_InRelease"] = []byte("Codename: trixie-security\nX: " + strings.Repeat("x", 1<<21) + "\n\n")
		}, wire.HealthFact, "its mirror could not be asked: 127.0.0.1:8081_good_dists_stable-security_InRelease: bufio", true},
		{"another source apt does not hold, failing", func(f *fake) {
			f.runs[allTargets] += "\n\n" + strings.Replace(stableB, "http://127.0.0.1:8081/good/", "https://vendor.example/apt/", 1)
			f.probeOut, f.probeErr = hit+"Err:2 https://vendor.example/apt stable-security InRelease\n  404  Not Found [IP: 192.0.2.7 443]\n", errors.New("/usr/bin/apt-get: exit status 100")
		}, wire.HealthFact, "list made 2026-12-11 13:00 UTC; vendor.example/apt could not be asked: 404 Not Found [IP: 192.0.2.7 443]", true},
		{"a list of the suite held under a name of the mirror's own", func(f *fake) {
			f.files[listsOf+"mirror.lan_debian_dists_security_InRelease"] = f.files[securityListFile]
			f.served["mirror.lan_debian_dists_security_InRelease"] = inRelease(now.Add(-24 * time.Hour))
		}, wire.HealthOK, "and its 2 mirrors serve none newer", false},
		{"a list of the same minute, newer", func(f *fake) {
			f.served[servedList] = inRelease(now.Add(-24*time.Hour + 30*time.Second))
		}, wire.HealthFact, "list made 2026-12-11 13:00 UTC; deb.debian.org/debian-security has served a newer one, made 2026-12-11 13:00 UTC", false},
		{"a private directory another account could have made", func(f *fake) {
			if err := os.Mkdir(f.h.probeDir, 0o755); err != nil {
				t.Fatal(err)
			}
		}, wire.HealthFact, "its mirror could not be asked: /tmp/", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFake(t)
			c.set(f)
			r, _ := f.h.securityUpdates(t.Context(), nil)
			want(t, c.name, r, c.state, c.says)
			if r.do != "" || strings.Contains(r.says, "apt-get update said") {
				t.Errorf("%q, do %q", r.says, r.do)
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
			// The row cuts the reason; the journal has it whole, with apt's
			// lines.
			if f.probeErrOut != "" {
				if l := f.logs.All(); len(l) != 1 || !strings.Contains(fmt.Sprint(l[0].ContextMap()["error"]), strings.Split(f.probeErrOut, "\n")[0]) {
					t.Errorf("journal %v", l)
				}
			}
		})
	}
}

// stableB is indextargets --no-release-info of a second mirror, whose
// Release apt does not hold.
const stableB = "MetaKey: main/binary-arm64/Packages\nComponent: main\nRelease: stable-security\nRepo-URI: http://127.0.0.1:8081/good/\nTarget-Of: deb"

// TestSourcesOfNotHeld: a source whose Release apt does not hold is
// asked whatever its suite, with no Signed-By; a flat one is not.
func TestSourcesOfNotHeld(t *testing.T) {
	flat := "MetaKey: Packages\nRelease: ./\nRepo-URI: file:/srv/repo/\nTarget-Of: deb"
	got := sourcesOf([]byte(securityTargets), []byte(noReleaseInfo(securityTargets)+"\n\n"+flat+"\n\n"+stableB), "trixie-security")
	if !strings.HasSuffix(got, "Types: deb\nURIs: http://127.0.0.1:8081/good/\nSuites: stable-security\nComponents: main\n\n") || strings.Contains(got, "/srv/repo") || strings.Count(got, "Types:") != 2 {
		t.Errorf("%q", got)
	}
}

// TestRowReason: the row keeps apt's reason, not the URIs and preambles
// before it (measured on Debian 13's apt 3.0.4).
func TestRowReason(t *testing.T) {
	for in, want := range map[string]string{
		"Sub-process /usr/bin/sqv returned an error code (1), error message is: Verifying signature:            Message has been manipulated Verifying signature:            Message has been manipulated": "Verifying signature: Message has been manipulated Verifying …",
		"Sub-process /usr/bin/sqv returned an error code (1), error message is: Missing key B0CAB9266E8C3929798B3EEEBDE6D2B9216EC7A8, which is needed to verify signature.":                                "Missing key B0CAB9266E8C3929798B3EEEBDE6D2B9216EC7A8, which …",
		"E: The repository 'http://127.0.0.1:8080/unsigned trixie-security Release' is not signed.":                                                                                                        "E: The repository is not signed.",
		"E: Release file for http://127.0.0.1:8080/dists/trixie-security/InRelease is not valid yet (invalid for another 1h 59min 50s). Updates for this repository will not be applied.":                  "E: Release file for is not valid yet (invalid for another 1h…",
		"Could not connect to 127.0.0.1:8099 (127.0.0.1). - connect (111: Connection refused)":                                                                                                             "Could not connect to 127.0.0.1:8099 (127.0.0.1). - connect (…",
	} {
		if got := cut(rowReason(in), 60); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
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

// TestSecurityMirrorFiles: the probe runs apt-get update with the
// private configuration, carries the host's proxies, and asks only the
// security source; a list from sources it no longer asks is gone.
func TestSecurityMirrorFiles(t *testing.T) {
	f := newFake(t)
	f.runs[proxyDump] = "Acquire::http \"\";\nAcquire::http::Proxy \"http://proxy.example:3128/\";\nAcquire::http::Proxy::deb.debian.org \"DIRECT\";\n" +
		"Acquire::http::Pipeline-Depth \"0\";\nAcquire::http::Proxy-Auto-Detect \"\";\nAcquire::HTTPS::PROXY \"http://proxy.example:3128/\";\n"
	if r, _ := f.h.securityUpdates(t.Context(), nil); r.state != wire.HealthOK || f.probes != 1 {
		t.Fatalf("%s %q, %d probes", r.state, r.says, f.probes)
	}
	dir := f.h.probeDir
	if fi, err := os.Stat(dir); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("%s: %v %v", dir, fi, err)
	}
	if want := []string{"RES_OPTIONS=timeout:2 attempts:1", "APT_CONFIG=" + dir + "/apt.conf"}; strings.Join(f.probeEnv, "|") != strings.Join(want, "|") {
		t.Errorf("env %q", f.probeEnv)
	}
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	conf := read("apt.conf")
	for _, line := range []string{`Dir::Etc::Main "/dev/null";`, `Dir::Etc::Parts "` + dir + `/apt.conf.d";`, `Dir::Etc::SourceList "/dev/null";`,
		`Dir::Etc::SourceParts "` + dir + `/sources";`, `Dir::State::Lists "` + dir + `/lists";`, "#clear Acquire::IndexTargets;", `APT::Update::Error-Mode "any";`, `Acquire::AllowReleaseInfoChange "true";`, `Acquire::Retries "0";`} {
		if !strings.Contains(conf, line+"\n") {
			t.Errorf("apt.conf has no %s:\n%s", line, conf)
		}
	}
	if got, want := read("apt.conf.d/50host-proxy.conf"), "Acquire::http::Proxy \"http://proxy.example:3128/\";\nAcquire::http::Proxy::deb.debian.org \"DIRECT\";\nAcquire::HTTPS::PROXY \"http://proxy.example:3128/\";\n"; got != want {
		t.Errorf("proxy %q, want %q", got, want)
	}
	if got, want := read("sources/security.sources"), "Types: deb\nURIs: http://deb.debian.org/debian-security/\nSuites: trixie-security\nComponents: main\nSigned-By: /usr/share/keyrings/debian-archive-keyring.pgp\n\n"; got != want {
		t.Errorf("sources %q, want %q", got, want)
	}

	// A source whose Release apt does not hold is asked too, with no
	// Signed-By: indextargets gives none without the Release.
	f.runs[allTargets] += "\n\n" + stableB
	f.h.securityUpdates(t.Context(), nil)
	if got, want := read("sources/security.sources"), "\nTypes: deb\nURIs: http://127.0.0.1:8081/good/\nSuites: stable-security\nComponents: main\n\n"; !strings.HasSuffix(got, want) {
		t.Errorf("sources %q, want them to end %q", got, want)
	}
	f.runs[allTargets] = noReleaseInfo(securityTargets)

	// The host's source moves to another mirror, its old list still held:
	// the old mirror's answer is not this probe's.
	f.runs[indexTargets] = strings.ReplaceAll(securityTargets, "deb.debian.org/debian-security", "security.example/debian")
	f.served = nil
	if r, _ := f.h.securityUpdates(t.Context(), nil); r.state != wire.HealthFact || !strings.Contains(r.says, "the probe stored no list of its name") {
		t.Errorf("after the sources changed: %s %q", r.state, r.says)
	}
	if _, err := os.Stat(filepath.Join(dir, "lists", servedList)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the old mirror's list: %v", err)
	}
}

// TestSourcesOf: the security sources from apt-get indextargets' deb822
// output, with its traps.
func TestSourcesOf(t *testing.T) {
	inline := "Signed-By: -----BEGIN PGP PUBLIC KEY BLOCK-----\n .\n mQINBGAEHQwBEAC7\n =UqDn\n -----END PGP PUBLIC KEY BLOCK-----\n"
	target := func(release, codename, suite, comp, uri, signedBy string) string {
		return "MetaKey: " + comp + "/binary-arm64/Packages\nCodename: " + codename + "\n" + signedBy + "Suite: " + suite + "\nTrusted: yes\nComponent: " + comp +
			"\nRelease: " + release + "\nRepo-URI: " + uri + "\nTarget-Of: deb\n\n"
	}
	const debian = "http://deb.debian.org/debian-security/"
	for _, c := range []struct {
		name, targets, want string
	}{
		{"no Signed-By: no line, not $(SIGNED_BY)", target("trixie-security", "trixie-security", "stable-security", "main", debian, ""),
			"Types: deb\nURIs: " + debian + "\nSuites: trixie-security\nComponents: main\n\n"},
		{"an inline key, its lines kept", target("trixie-security", "trixie-security", "stable-security", "main", debian, inline),
			"Types: deb\nURIs: " + debian + "\nSuites: trixie-security\nComponents: main\n" + inline + "\n"},
		{"the suite as written, stable-security", target("stable-security", "trixie-security", "stable-security", "main", debian, ""), "Suites: stable-security\n"},
		{"Ubuntu: the Suite is the pocket", target("noble-security", "noble", "trixie-security", "main", "http://security.ubuntu.com/ubuntu/", ""), "Suites: noble-security\n"},
		{"components of one source together", target("trixie-security", "trixie-security", "stable-security", "main", debian, "") +
			target("trixie-security", "trixie-security", "stable-security", "contrib", debian, "") + target("trixie-security", "trixie-security", "stable-security", "main", debian, ""),
			"Components: main contrib\n\n"},
		{"two mirrors", target("trixie-security", "trixie-security", "stable-security", "main", debian, "") + target("trixie-security", "trixie-security", "stable-security", "main", "https://security.example/debian/", ""),
			"URIs: " + debian + "\nSuites: trixie-security\nComponents: main\n\nTypes: deb\nURIs: https://security.example/debian/\n"},
		{"another suite, and deb-src", target("trixie", "trixie", "stable", "main", "http://deb.debian.org/debian/", "") +
			strings.Replace(target("trixie-security", "trixie-security", "stable-security", "main", debian, ""), "Target-Of: deb", "Target-Of: deb-src", 1), ""},
	} {
		got := sourcesOf([]byte(c.targets), []byte(noReleaseInfo(c.targets)), "trixie-security")
		if !strings.Contains(got, c.want) || (c.want == "") != (got == "") || strings.Contains(got, "$(") {
			t.Errorf("%s: %q, want it to hold %q", c.name, got, c.want)
		}
	}
}

// TestSecurityMirrorDirNotItsOwn: a probe directory that is a link, or
// another account's at mode 0700, is refused, never written through.
func TestSecurityMirrorDirNotItsOwn(t *testing.T) {
	for name, set := range map[string]func(t *testing.T, dir string){
		"a link to a directory of moteld's": func(t *testing.T, dir string) {
			target := filepath.Join(t.TempDir(), "elsewhere")
			if err := os.Mkdir(target, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, dir); err != nil {
				t.Fatal(err)
			}
		},
		"another account's": func(t *testing.T, dir string) {
			if os.Getuid() != 0 {
				t.Skip("giving the directory to another account needs root; make test runs as root")
			}
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Chown(dir, 65534, 65534); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			set(t, f.h.probeDir)
			r, _ := f.h.securityUpdates(t.Context(), nil)
			want(t, name, r, wire.HealthFact, "its mirror could not be asked: ")
			l := f.logs.All()
			if f.probes != 0 || len(l) != 1 || !strings.Contains(fmt.Sprint(l[0].ContextMap()["error"]), "is not a directory of moteld's own, mode 0700") {
				t.Errorf("%d probes, journal %v", f.probes, l)
			}
		})
	}
}
