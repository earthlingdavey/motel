package boxhealth

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"
	"unicode/utf8"

	"github.com/smallhoursorg/motel/liveswap/wire"
)

// twoOlder is a status where two packages are older than the suite's.
var twoOlder = installed("libssl3t64 arm64 3.5.1-1", "openssl arm64 3.5.1-1", "tzdata all 2026a-0+deb13u1")

// TestSecurityUpdates: the row says its reads, and looks at a run that
// does not happen or has not succeeded, at a list apt has not renewed,
// and at a package a run left older than the suite's.
func TestSecurityUpdates(t *testing.T) {
	stampAt := now.Add(-7 * time.Hour)
	// before is moteld's memory of twoOlder, found at the stamp as it is.
	before := waited{"libssl3t64:arm64=3.5.1-1": stampAt, "openssl:arm64=3.5.1-1": stampAt}
	earlier := waited{"libssl3t64:arm64=3.5.1-1": now.Add(-31 * time.Hour), "openssl:arm64=3.5.1-1": now.Add(-31 * time.Hour)}
	older := func(f *fake) { f.files["var/lib/dpkg/status"].Data = twoOlder }
	aged := func(d time.Duration, every string) func(*fake) {
		return func(f *fake) { f.files[stampFile].ModTime, f.runs[periodicArgs] = now.Add(-d), "K0='"+every+"'\n" }
	}
	for _, c := range []struct {
		name  string
		set   func(f *fake)
		prev  waited
		state string
		says  string
		do    string
	}{
		{"all good", func(*fake) {}, nil, wire.HealthOK,
			"no installed package is behind the trixie-security list made 2026-12-11 13:00 UTC; its mirror served none newer at 2026-12-12 13:00 UTC; unattended-upgrade last succeeded 2026-12-12 06:00 UTC", ""},
		{"not installed", func(f *fake) { delete(f.files, "usr/bin/unattended-upgrade") }, nil, wire.HealthLook, "unattended-upgrades is not installed", doInstall},
		{"no run yet, and five older", func(f *fake) {
			delete(f.files, stampFile)
			f.files["var/lib/dpkg/status"].Data = append(installed("libc-bin arm64 3.5.1-1", "libc6 arm64 3.5.1-1", "libzstd1 arm64 3.5.1-1"), twoOlder...)
			f.runs[catPackages] = suiteOffers + "Package: libc-bin\nArchitecture: arm64\nVersion: 3.5.4-1~deb13u1\n\nPackage: libc6\nArchitecture: arm64\nVersion: 3.5.4-1~deb13u1\n\n" +
				"Package: libzstd1\nArchitecture: arm64\nVersion: 3.5.4-1~deb13u1\n\n"
		}, nil, wire.HealthCouldNotTell,
			"no run of unattended-upgrade has succeeded on this box yet; 5 installed packages are older than their version in the trixie-security list: libc-bin, libc6 and 3 more", doTimer},
		{"the timer stopped", func(f *fake) { f.sys.timerState = "dead" }, nil, wire.HealthLook, "apt-daily-upgrade.timer does not fire again", doTimer},
		{"a run under way", func(f *fake) {
			f.sys.fired, f.sys.next, f.sys.timerState = now.Add(-time.Minute), time.Time{}, "running"
		}, nil,
			wire.HealthOK, "unattended-upgrade last succeeded 2026-12-12 06:00 UTC", ""},
		{"no success for 3 days", aged(72*time.Hour, "1"), nil, wire.HealthLook, "unattended-upgrade has not succeeded since 2026-12-09 13:00 UTC", doLog},
		{"a weekly timer", func(f *fake) { aged(5*24*time.Hour, "1")(f); f.sys.fired = now.Add(-5*24*time.Hour - 3*time.Minute) }, nil,
			wire.HealthOK, "unattended-upgrade last succeeded 2026-12-07 13:00 UTC", ""},
		{"a run every 7d, 5 days ago", aged(5*24*time.Hour, "7d"), nil, wire.HealthOK, "unattended-upgrade last succeeded 2026-12-07 13:00 UTC", ""},
		{"a run every \" 7\" days, 5 days ago: the shell drops the space", aged(5*24*time.Hour, " 7"), nil, wire.HealthOK, "unattended-upgrade last succeeded 2026-12-07 13:00 UTC", ""},
		{"turned off with a space", func(f *fake) { f.runs[periodicArgs] = "K0=' 0'\n" }, nil, wire.HealthLook, `sets APT::Periodic::Unattended-Upgrade to "0"`, doOn},
		{"a run every 7 days, 9 days ago", aged(9*24*time.Hour, "7"), nil, wire.HealthLook, "unattended-upgrade has not succeeded since 2026-12-03 13:00 UTC", doLog},
		{"no firing known, an old stamp", func(f *fake) { aged(10*24*time.Hour, "1")(f); f.sys.fired = time.Time{} }, nil,
			wire.HealthLook, "unattended-upgrade has not succeeded since 2026-12-02 13:00 UTC", doLog},
		{"turned off", func(f *fake) { f.runs[periodicArgs] = "K0='0'\n" }, nil, wire.HealthLook,
			`apt's configuration sets APT::Periodic::Unattended-Upgrade to "0": unattended-upgrade does not run`, doOn},
		{"not set", func(f *fake) { f.runs[periodicArgs] = "" }, nil, wire.HealthLook,
			"apt's configuration does not set APT::Periodic::Unattended-Upgrade: unattended-upgrade does not run", doOn},
		{"set empty, which runs at every firing", func(f *fake) { f.runs[periodicArgs] = "K0=''\n" }, nil, wire.HealthOK, "last succeeded", ""},
		{"turned off beside a timer unread", func(f *fake) { f.runs[periodicArgs], f.sys.timerErr = "K0='1'\nK1='0'\n", errors.New("no bus") }, nil, wire.HealthLook,
			"apt's configuration sets APT::Periodic::Enable", doEnable},
		{"apt.systemd.daily turned off", func(f *fake) { f.runs[periodicArgs] = "K0='1'\nK1=' 0'\n" }, nil, wire.HealthLook,
			`apt's configuration sets APT::Periodic::Enable to " 0": apt.systemd.daily does nothing`, doEnable},
		{"Enable false, which its shell runs", func(f *fake) { f.runs[periodicArgs] = "K0='1'\nK1='false'\n" }, nil, wire.HealthOK, "last succeeded", ""},
		{"the service masked", func(f *fake) { f.sys.load = "masked" }, nil, wire.HealthLook,
			"apt-daily-upgrade.service is masked: apt-daily-upgrade.timer starts no run", doTimer},
		{"no list", func(f *fake) { delete(f.files, securityListFile) }, nil, wire.HealthLook, "apt holds no list of the trixie-security suite", doUpdate},
		{"a list past its Valid-Until", func(f *fake) { f.files[securityListFile].Data = inRelease(now.Add(-8 * 24 * time.Hour)) }, nil, wire.HealthLook, "the trixie-security list apt holds was made 2026-12-04 13:00 UTC and was valid until 2026-12-11 13:00 UTC", doUpdate},
		{"a list with no Valid-Until, and what is older", func(f *fake) {
			f.files[securityListFile].Data, f.files["var/lib/dpkg/status"].Data = []byte("Codename: trixie-security\nDate: Fri, 30 Oct 2026 13:00:00 UTC\n\n"), twoOlder
		}, nil, wire.HealthCouldNotTell, "the trixie-security list apt holds was made 2026-10-30 13:00 UTC and names no date it is valid until; 2 installed packages are older", doList},
		{"a mirror with no InRelease", func(f *fake) {
			f.files[strings.Replace(securityListFile, "InRelease", "Release", 1)] = f.files[securityListFile]
			delete(f.files, securityListFile)
		}, nil, wire.HealthOK, "list made 2026-12-11 13:00 UTC", ""},
		{"the list named by the suite's alias", func(f *fake) {
			alias := strings.NewReplacer("dists_trixie-security", "dists_stable-security")
			f.files[alias.Replace(securityListFile)], f.files[alias.Replace(securityPackages)] = f.files[securityListFile], f.files[securityPackages]
			delete(f.files, securityListFile)
			delete(f.files, securityPackages)
			f.runs[alias.Replace(catPackages)] = suiteOffers
		}, nil, wire.HealthFact, "list made 2026-12-11 13:00 UTC", ""},
		{"Ubuntu's list: the Suite the pocket, the Codename the release", func(f *fake) {
			f.files[securityListFile].Data = []byte(strings.NewReplacer("Suite: stable-security", "Suite: trixie-security", "Codename: trixie-security", "Codename: trixie").Replace(string(f.files[securityListFile].Data)))
		}, nil, wire.HealthOK, "list made 2026-12-11 13:00 UTC", ""},
		{"an unparsed list of another suite", func(f *fake) {
			f.files["var/lib/apt/lists/example.org_dists_foo-security_InRelease"] = &fstest.MapFile{Data: []byte("Codename: foo-security\nDate: Sat, 12 Dec 2026 09:50:45 +0000\n\n")}
		}, nil, wire.HealthOK, "list made", ""},
		{"one older, first found now; one as the suite's; one removed", func(f *fake) {
			f.files["var/lib/dpkg/status"].Data = append(installed("libssl3t64 arm64 3.5.4-1~deb13u1", "openssl arm64 3.5.1-1"),
				"Package: tzdata\nStatus: deinstall ok config-files\nArchitecture: all\nVersion: 2025b-0\n\n"...)
		}, nil, wire.HealthFact, "1 installed package is older than its version in the trixie-security list: openssl", ""},
		{"two older, found before, no run since", older, before, wire.HealthFact,
			"2 installed packages are older than their version in the trixie-security list: libssl3t64, openssl", ""},
		{"two older before a run that succeeded, and still", older, earlier, wire.HealthLook,
			"unattended-upgrade succeeded at 2026-12-12 06:00 UTC and left 2 installed packages older than their version in the trixie-security list: libssl3t64, openssl", doLog},
		{"one found before at another installed version", older,
			waited{"libssl3t64:arm64=3.5.0-1": now.Add(-31 * time.Hour), "openssl:arm64=3.5.1-1": now.Add(-31 * time.Hour)}, wire.HealthLook,
			"and left 1 installed package older than its version in the trixie-security list: openssl", doLog},
		{"one found before the first run", older, waited{"openssl:arm64=3.5.1-1": {}}, wire.HealthLook,
			"and left 1 installed package older than its version in the trixie-security list: openssl", doLog},
		{"the stamp removed since", func(f *fake) { older(f); delete(f.files, stampFile) }, earlier, wire.HealthCouldNotTell, "no run of unattended-upgrade has succeeded on this box yet", doTimer},
		{"an update that moves to all, and one from all", func(f *fake) {
			f.files["var/lib/dpkg/status"].Data = installed("dpkg arm64 1.22.21", "libssl3t64 arm64 3.5.4-1~deb13u1", "openssl arm64 3.5.1-1", "tzdata arm64 2025b-0")
			f.runs[catPackages] = strings.Replace(suiteOffers, "openssl\nArchitecture: arm64", "openssl\nArchitecture: all", 1)
		}, nil, wire.HealthFact, "2 installed packages are older than their version in the trixie-security list: openssl, tzdata", ""},
		{"an architecture with no list", func(f *fake) {
			f.files["var/lib/dpkg/status"].Data = append(installed("libc6 amd64 2.41-12"), upToDate...)
		}, nil, wire.HealthCouldNotTell,
			"apt holds no trixie-security list of main/binary-amd64, of which packages are installed; no installed package is behind", doArch},
		{"a component the source does not fetch, and one the suite publishes empty", func(f *fake) {
			f.files["var/lib/dpkg/status"].Data = slices.Concat(upToDate, []byte("Package: libnvpair3linux\nStatus: install ok installed\nSection: contrib/libs\nArchitecture: arm64\nVersion: 2.3.2-2\n\n"+
				"Package: unrar\nStatus: install ok installed\nSection: non-free/utils\nArchitecture: arm64\nVersion: 1:7.1.8-1\n\n"))
		}, nil, wire.HealthCouldNotTell, "apt holds no trixie-security list of contrib/binary-arm64, of which packages are installed; no installed package", doArch},
		{"an all package of a component the source does not fetch", func(f *fake) {
			f.files["var/lib/dpkg/status"].Data = slices.Concat(installed("dpkg arm64 1.22.21"), []byte("Package: zfs-dkms\nStatus: install ok installed\nSection: contrib/kernel\nArchitecture: all\nVersion: 2.3.2-2\n\n"))
		}, nil, wire.HealthCouldNotTell, "apt holds no trixie-security list of contrib/binary-arm64", doArch},
		{"a list the Release names only compressed", func(f *fake) {
			f.files[securityListFile].Data = bytes.Replace(f.files[securityListFile].Data, []byte(" abc 2385930 main/binary-amd64/Packages\n"), []byte(" abc 31 main/binary-amd64/Packages.xz\n"), 1)
			f.files["var/lib/dpkg/status"].Data = append(installed("libc6 amd64 2.41-12"), upToDate...)
		}, nil, wire.HealthCouldNotTell, "apt holds no trixie-security list of main/binary-amd64", doArch},
		{"a package of two architectures", func(f *fake) {
			amd64 := strings.Replace(securityPackages, "arm64", "amd64", 1)
			f.files[amd64], f.runs[strings.Replace(catPackages, "arm64", "amd64", 1)] = &fstest.MapFile{}, "Package: libssl3t64\nArchitecture: amd64\nVersion: 3.5.4-1~deb13u1\n\n"
			f.files["var/lib/dpkg/status"].Data = installed("libssl3t64 arm64 3.5.1-1", "libssl3t64 amd64 3.5.1-1")
		}, nil, wire.HealthFact, "1 installed package is older than its version in the trixie-security list: libssl3t64", ""},
		{"of three mirrors, the newest, between the others", func(f *fake) {
			f.files["var/lib/apt/lists/aa.example_debian-security_dists_trixie-security_InRelease"] = &fstest.MapFile{Data: inRelease(now.Add(-48 * time.Hour))}
			f.files["var/lib/apt/lists/zz.example_debian-security_dists_trixie-security_InRelease"] = &fstest.MapFile{Data: inRelease(now.Add(-48 * time.Hour))}
		}, nil, wire.HealthFact, "list made 2026-12-11 13:00 UTC", ""},
		{"a line longer than a read takes", func(f *fake) {
			f.files["var/lib/dpkg/status"].Data = slices.Concat(upToDate, []byte("Description: "+strings.Repeat("x", 1<<20)+"\n"))
		}, nil, wire.HealthCouldNotTell, "could not read the installed packages against the trixie-security list: bufio.Scanner: token too long", journalDo},
		{"apt-helper failed", func(f *fake) { f.errs[catPackages] = errors.New("exit status 100: E: Could not open file") }, nil, wire.HealthCouldNotTell, "could not read the installed packages against the trixie-security list: exit status 100", journalDo},
		{"dpkg's status unread", func(f *fake) { delete(f.files, "var/lib/dpkg/status") }, nil, wire.HealthCouldNotTell, "open var/lib/dpkg/status", journalDo},
		{"a list with no Date", func(f *fake) {
			f.files[securityListFile].Data = []byte("Origin: Debian\nCodename: trixie-security\n\n")
		}, nil, wire.HealthCouldNotTell, "could not read the security suite's list: /" + securityListFile + ": no Date field", journalDo},
		{"no codename", func(f *fake) { f.files["etc/os-release"].Data = []byte("ID=debian\n") }, nil, wire.HealthCouldNotTell, "/etc/os-release names no VERSION_CODENAME", journalDo},
		{"an unreadable stamp", func(f *fake) { f.h.root = failing{files: f.files, name: stampFile} }, nil, wire.HealthCouldNotTell,
			"could not read /var/lib/apt/periodic/upgrade-stamp", journalDo},
		{"apt-config failed", func(f *fake) { f.errs[periodicArgs] = errors.New("exit status 100") }, nil, wire.HealthCouldNotTell, "could not read apt's configuration: exit status 100", journalDo},
		{"a failed read beside no run yet", func(f *fake) { delete(f.files, stampFile); f.errs[catPackages] = errors.New("signal: killed") }, nil, wire.HealthCouldNotTell, "could not read the installed packages against the trixie-security list: signal: killed", journalDo},
		// A fix unpacked at its new version, its postinst not run: older by
		// no version.
		{"a package dpkg has not finished", func(f *fake) { f.runs[packagesArgs] = dpkgSays("ii |docker-ce\n", "iF |openssl\n") }, nil, wire.HealthFact,
			"dpkg has not finished 1 package (openssl); no installed package is behind the trixie-security list made 2026-12-11 13:00 UTC; its mirror served none newer", ""},
		{"three packages dpkg has not finished, beside two older", func(f *fake) {
			older(f)
			f.runs[packagesArgs] = dpkgSays("iU |libssl3t64\n", "iH |tzdata\n", "iiR|zlib1g\n")
		}, nil, wire.HealthFact,
			"dpkg has not finished 3 packages (libssl3t64, tzdata and 1 more); 2 installed packages are older than their version in the trixie-security list: libssl3t64, openssl; list made", ""},
		{"triggers pending are finished", func(f *fake) { f.runs[packagesArgs] = dpkgSays("iW |openssl\n", "it |libc-bin\n") }, nil, wire.HealthOK,
			"no installed package is behind", ""},
		{"a package dpkg has not finished, beside no run yet", func(f *fake) { delete(f.files, stampFile); f.runs[packagesArgs] = dpkgSays("iF |openssl\n") }, nil, wire.HealthCouldNotTell,
			"no run of unattended-upgrade has succeeded on this box yet; no installed package is behind the trixie-security list; dpkg has not finished 1 package (openssl)", doTimer},
		{"dpkg-query failed", func(f *fake) { f.errs[packagesArgs] = errors.New("exit status 2") }, nil, wire.HealthCouldNotTell, "could not read dpkg's packages: exit status 2", journalDo},
		{"a look beside a failure", func(f *fake) { f.sys.timerState, f.errs[catPackages] = "dead", errors.New("signal: killed") }, nil, wire.HealthLook, "apt-daily-upgrade.timer does not fire again", doTimer},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFake(t)
			c.set(f)
			r, _ := f.h.securityUpdates(t.Context(), c.prev)
			want(t, c.name, r, c.state, c.says)
			if r.do != c.do {
				t.Errorf("do %q, want %q", r.do, c.do)
			}
			// The client cuts a line at 200 runes (client/internal/render's
			// LineMax): what is older must fit after a state's reason.
			if r.state == wire.HealthCouldNotTell && r.do != journalDo && utf8.RuneCountInString(r.says) > 200 {
				t.Errorf("%d runes: %q", utf8.RuneCountInString(r.says), r.says)
			}
			// A failed read is in the journal; a state no read settles is not
			// (the mirror probe's are mirror_test.go's).
			if logged := len(f.logs.All()) > f.logs.FilterMessage("box health: the security mirror could not be asked").Len(); logged != (c.do == journalDo) {
				t.Errorf("journal lines %d, do %q", len(f.logs.All()), r.do)
			}
		})
	}
}

// TestSecurityLeftAcrossReads: a package a run left is a look until it
// is no longer older; a run that ends during a read is never an early
// look; a read that fails keeps what was found.
func TestSecurityLeftAcrossReads(t *testing.T) {
	f := newFake(t)
	stamped, status := f.files[stampFile], f.files["var/lib/dpkg/status"]
	read := func(prev waited) (result, waited) { return f.h.securityUpdates(t.Context(), prev) }
	// during moves the stamp after dpkg's status is read.
	during := func(to time.Time) {
		run := f.h.run
		f.h.run = func(ctx context.Context, d time.Duration, name string, args ...string) ([]byte, error) {
			if name == aptHelper {
				stamped.ModTime = to
				f.h.run = run
			}
			return run(ctx, d, name, args...)
		}
	}

	status.Data = twoOlder
	r, seen := read(nil)
	if r.state != wire.HealthFact || len(seen) != 2 {
		t.Fatalf("first found: %s %q, %v", r.state, r.says, seen)
	}
	// A run ends during a read, having installed openssl but not yet as
	// the status was read: no look at that read, one at the next.
	during(now.Add(-time.Minute))
	if r, seen = read(seen); r.state != wire.HealthFact {
		t.Fatalf("a run ended under the read: %s %q", r.state, r.says)
	}
	status.Data = installed("libssl3t64 arm64 3.5.1-1", "openssl arm64 3.5.4-1~deb13u1")
	if r, seen = read(seen); r.state != wire.HealthLook || !strings.Contains(r.says, "left 1 installed package older than its version in the trixie-security list: libssl3t64") {
		t.Fatalf("after the run: %s %q", r.state, r.says)
	}
	f.errs[catPackages] = errors.New("signal: killed")
	if _, kept := read(seen); len(kept) != 1 {
		t.Fatalf("a failed read kept %v", kept)
	}
	delete(f.errs, catPackages)
	// It is no longer older: forgotten.
	status.Data = upToDate
	if r, seen = read(seen); r.state != wire.HealthOK || len(seen) != 0 {
		t.Errorf("installed: %s %q, %v", r.state, r.says, seen)
	}

	// The stamp moves during the read that first finds a package: it is
	// held to the stamp after, so it is not taken for one the run left.
	status.Data = twoOlder
	during(now)
	r, seen = read(seen)
	if r, _ = read(seen); r.state != wire.HealthFact {
		t.Errorf("first found as a run ended: %s %q", r.state, r.says)
	}
}

// TestSecurityMemoryKept: the Reader keeps the row's memory between
// reads, so the look at a package a run left lasts past its first read.
func TestSecurityMemoryKept(t *testing.T) {
	f := newFake(t)
	clock := now
	r := newReader(f, &clock)
	f.files["var/lib/dpkg/status"].Data = twoOlder
	for _, c := range []struct {
		after time.Duration
		state string
	}{{0, wire.HealthFact}, {time.Hour, wire.HealthLook}, {time.Hour + lookAgain, wire.HealthLook}} {
		clock = now.Add(c.after)
		if c.after == time.Hour {
			f.files[stampFile].ModTime = now.Add(30 * time.Minute)
		}
		r.readDue()
		if row := rowOf(t, r.Health(), wire.HealthSecurityUpdates); row.State != c.state || !row.ReadAt.Equal(clock) {
			t.Errorf("+%v: %s %q, read %v", c.after, row.State, row.Says, row.ReadAt)
		}
	}
}

func TestWindow(t *testing.T) {
	for _, c := range []struct {
		name  string
		set   func(f *fake)
		state string
		says  string
	}{
		{"the default", func(*fake) {}, wire.HealthFact, "apt-daily-upgrade.timer fires next at 2026-12-13 06:41 UTC; Automatic-Reboot is off"},
		{"no next run", func(f *fake) { f.sys.next, f.sys.timerState = time.Time{}, "dead" }, wire.HealthFact, "apt-daily-upgrade.timer does not fire again; Automatic-Reboot is off"},
		{"a monotonic timer", func(f *fake) { f.sys.next = time.Time{} }, wire.HealthFact, "apt-daily-upgrade.timer waits to fire, at no time of day; Automatic-Reboot is off"},
		{"on, no time", func(f *fake) { f.runs[aptConfigArgs] = "K0='true'\n" }, wire.HealthFact,
			"Automatic-Reboot is on, with no time: as a run that needs one ends"},
		{"on at a time", func(f *fake) { f.runs[aptConfigArgs] = "K0='true'\nK1='true'\nK2='02:00'\n" }, wire.HealthFact, `Automatic-Reboot is on, at shutdown's time "02:00", in the box's zone`},
		{"its run under way", func(f *fake) {
			f.sys.fired, f.sys.next, f.sys.timerState = now.Add(-10*time.Minute), time.Time{}, "running"
		}, wire.HealthFact, "apt-daily-upgrade.timer fired at 2026-12-12 12:50 UTC, and its run is under way; Automatic-Reboot is off"},
		{"on, but not with users logged in", func(f *fake) { f.runs[aptConfigArgs] = "K0='true'\nK1='false'\n" }, wire.HealthFact, "Automatic-Reboot is on, not while a user is logged in, with no time: as a run that needs one ends"},
		{"apt's false", func(f *fake) { f.runs[aptConfigArgs] = "K0='false'\nK2='02:00'\n" }, wire.HealthFact, "Automatic-Reboot is off"},
		{"a time with a quote", func(f *fake) { f.runs[aptConfigArgs] = "K0='true'\nK2='a:'\\''b'\n" }, wire.HealthFact, `at shutdown's time "a:'b", in the box's zone`},
		{"minutes from then", func(f *fake) { f.runs[aptConfigArgs] = "K0='true'\nK2='+30'\n" }, wire.HealthFact, `Automatic-Reboot is on, at shutdown's time "+30"`},
		{"the timer unread", func(f *fake) { f.sys.timerErr = errors.New("Unit apt-daily-upgrade.timer not loaded.") }, wire.HealthCouldNotTell,
			"could not read apt-daily-upgrade.timer: Unit apt-daily-upgrade.timer not loaded."},
		{"apt-config failed", func(f *fake) { f.errs[aptConfigArgs] = errors.New("exit status 100") }, wire.HealthCouldNotTell,
			"could not read apt's configuration: exit status 100"},
	} {
		f := newFake(t)
		c.set(f)
		r := f.h.window(t.Context())
		want(t, c.name, r, c.state, c.says)
		if !strings.HasSuffix(r.says, c.says) {
			t.Errorf("%s: %q does not end %q", c.name, r.says, c.says)
		}
		if r.state == wire.HealthFact && r.do != "" {
			t.Errorf("%s: a fact with something to do: %q", c.name, r.do)
		}
	}
}
