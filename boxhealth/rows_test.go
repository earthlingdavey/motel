package boxhealth

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"syscall"
	"testing"
	"testing/fstest"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/smallhoursorg/motel/liveswap/wire"
)

var now = time.Date(2026, 12, 12, 13, 0, 0, 0, time.UTC)

// boot is the fake's boot, as /proc/stat's btime.
var boot = now.Add(-6 * 24 * time.Hour)

// fakeSystem is the system manager as a test sets it.
type fakeSystem struct {
	failed    []string
	failedErr error
	dialErr   error
	// booted is systemd's KernelTimestamp; nil is the fake's boot.
	booted    *time.Time
	bootedErr error
	// timerState, fired and next are apt-daily-upgrade.timer's, load its
	// service's; no state is waiting, no load loaded.
	timerState, load string
	fired, next      time.Time
	timerErr         error
}

type fakeConn struct{ f *fakeSystem }

func (c fakeConn) failed(context.Context) ([]string, error) { return c.f.failed, c.f.failedErr }
func (c fakeConn) close()                                   {}

func (c fakeConn) timer(_ context.Context, name string) (timerState, error) {
	state, load := cmp.Or(c.f.timerState, "waiting"), cmp.Or(c.f.load, "loaded")
	return timerState{state: state, unit: "apt-daily-upgrade.service", load: load, fired: c.f.fired, next: c.f.next}, c.f.timerErr
}

func (c fakeConn) bootTime(context.Context) (time.Time, error) {
	if c.f.booted != nil {
		return *c.f.booted, c.f.bootedErr
	}
	return boot, c.f.bootedErr
}

// fake is a box whose every read is good: unattended-upgrade last
// succeeded 7 hours ago, nothing is older than the security list, no
// reboot waits, moteld runs the release installed, the clock is
// synchronised, no unit failed.
type fake struct {
	h     *host
	files fstest.MapFS
	sys   *fakeSystem
	runs  map[string]string // program and args, joined by spaces → stdout
	errs  map[string]error
	logs  *observer.ObservedLogs
}

const moteldStatus = "/usr/bin/dpkg-query -W -f=${db:Status-Abbrev} ${Version} moteld"

const clockSynced = "/usr/bin/timedatectl show --property=NTPSynchronized --value"

const (
	aptConfigArgs    = "/usr/bin/apt-config shell K0 Unattended-Upgrade::Automatic-Reboot/b K1 Unattended-Upgrade::Automatic-Reboot-WithUsers/b K2 Unattended-Upgrade::Automatic-Reboot-Time"
	periodicArgs     = "/usr/bin/apt-config shell K0 APT::Periodic::Unattended-Upgrade K1 APT::Periodic::Enable"
	stampFile        = "var/lib/apt/periodic/upgrade-stamp"
	securityListFile = "var/lib/apt/lists/deb.debian.org_debian-security_dists_trixie-security_InRelease"
	securityPackages = "var/lib/apt/lists/deb.debian.org_debian-security_dists_trixie-security_main_binary-arm64_Packages.lz4"
	catPackages      = "/usr/lib/apt/apt-helper cat-file /" + securityPackages
	// suiteOffers is the security suite's list of packages.
	suiteOffers = "Package: libssl3t64\nArchitecture: arm64\nVersion: 3.5.4-1~deb13u1\nDescription: SSL\n continued\n\n" +
		"Package: openssl\nArchitecture: arm64\nVersion: 3.5.4-1~deb13u1\n\nPackage: tzdata\nArchitecture: all\nVersion: 2026a-0+deb13u1\n\n"
)

// installed is dpkg's status of packages, each "name arch version".
func installed(pkgs ...string) []byte {
	var b strings.Builder
	for _, p := range pkgs {
		f := strings.Fields(p)
		fmt.Fprintf(&b, "Package: %s\nStatus: install ok installed\nArchitecture: %s\nVersion: %s\n\n", f[0], f[1], f[2])
	}
	return []byte(b.String())
}

// upToDate is a status with nothing older than the suite's lists.
var upToDate = installed("docker-ce arm64 5:29.10.1-1~debian.13~trixie", "libssl3t64 arm64 3.5.4-1~deb13u1", "openssl arm64 3.5.4-1~deb13u1", "tzdata all 2026a-0+deb13u1")

// hookScript is unattended-upgrades' kernel hook, as Debian 13's 2.12
// ships it (its md5 21f0ac567d9738d1a017fc16e0150a35, measured).
const hookScript = "#!/bin/sh\n\ncase \"$DPKG_MAINTSCRIPT_PACKAGE::$DPKG_MAINTSCRIPT_NAME\" in\n   linux-image-extra*::postrm)\n      exit 0;;\nesac\n\n" +
	"if [ -d /var/run ]; then\n    touch /var/run/reboot-required\n    if ! grep -q \"^$DPKG_MAINTSCRIPT_PACKAGE$\" /var/run/reboot-required.pkgs 2> /dev/null ; then\n" +
	"        echo \"$DPKG_MAINTSCRIPT_PACKAGE\" >> /var/run/reboot-required.pkgs\n    fi\nfi\n"

// uuStatus is unattended-upgrades' paragraph of dpkg's status, in state,
// recording the hook at its stock md5.
func uuStatus(state string) []byte {
	return []byte("Package: unattended-upgrades\nStatus: " + state + "\nPriority: optional\nSection: admin\nArchitecture: all\nVersion: 2.12\n" +
		"Conffiles:\n /etc/init.d/unattended-upgrades 290829a5efc55b7c435de0bb769f217b\n /etc/kernel/postinst.d/unattended-upgrades " + hookMD5 + "\n" +
		" /etc/logrotate.d/unattended-upgrades e45049ee847f069a99e3e6ec39155d4a\nDescription: automatic installation of security upgrades\n This package can download and install security upgrades automatically\n\n")
}

const (
	hookMD5  = "21f0ac567d9738d1a017fc16e0150a35"
	hookPath = "etc/kernel/postinst.d/unattended-upgrades"
)

// versionOrder is the order dpkg gives the versions the tests compare.
var versionOrder = []string{"2025b-0", "2026a-0+deb13u1", "3.5.1-1", "3.5.3-1~deb13u1", "3.5.4-1~deb13u1"}

type exitCode int

func (e exitCode) Error() string { return fmt.Sprintf("exit status %d", int(e)) }
func (e exitCode) ExitCode() int { return int(e) }

func inRelease(date time.Time) []byte {
	return []byte("-----BEGIN PGP SIGNED MESSAGE-----\nHash: SHA256\n\nOrigin: Debian\nSuite: stable-security\nCodename: trixie-security\n" +
		"Date: " + date.Format(time.RFC1123) + "\nValid-Until: " + date.Add(7*24*time.Hour).Format(time.RFC1123) + "\nSHA256:\n abc 1 main/Release\n abc 2387012 main/binary-arm64/Packages\n abc 330060 main/binary-arm64/Packages.xz\n" +
		" abc 2385930 main/binary-amd64/Packages\n abc 12939 contrib/binary-arm64/Packages\n abc 0 non-free/binary-arm64/Packages\n\n-----BEGIN PGP SIGNATURE-----\n")
}

func newFake(t *testing.T) *fake {
	t.Helper()
	core, logs := observer.New(zap.InfoLevel)
	f := &fake{
		files: fstest.MapFS{
			"lib/modules/6.12.118+deb13-cloud-arm64/modules.order": {ModTime: boot.Add(-13 * 24 * time.Hour)},
			"proc/stat":                          {Data: []byte(fmt.Sprintf("cpu  10 0 20 3000\nbtime %d\nprocesses 900\n", boot.Unix()))},
			"usr/bin/unattended-upgrade":         {},
			"var/lib/apt/periodic/upgrade-stamp": {ModTime: now.Add(-7 * time.Hour)},
			"etc/os-release":                     {Data: []byte("PRETTY_NAME=\"Debian GNU/Linux 13 (trixie)\"\nVERSION_CODENAME=trixie\nID=debian\n")},
			securityListFile:                     {Data: inRelease(now.Add(-24 * time.Hour))},
			securityPackages:                     {},
			"var/lib/dpkg/status":                {Data: slices.Concat(upToDate, uuStatus("install ok installed"))},
			hookPath:                             {Data: []byte(hookScript), Mode: 0o755},
		},
		sys: &fakeSystem{fired: now.Add(-7*time.Hour - 2*time.Minute), next: time.Date(2026, 12, 13, 6, 41, 0, 0, time.UTC)},
		runs: map[string]string{
			moteldStatus:  "ii  0.9.0",
			clockSynced:   "yes\n",
			catPackages:   suiteOffers,
			aptConfigArgs: "",
			periodicArgs:  "K0='1'\n",
		},
		errs: map[string]error{},
		logs: logs,
	}
	f.h = &host{
		now:  func() time.Time { return now },
		root: f.files,
		run: func(_ context.Context, _ time.Duration, name string, args ...string) ([]byte, error) {
			if name == dpkg {
				a, b := slices.Index(versionOrder, args[1]), slices.Index(versionOrder, args[3])
				if a < 0 || b < 0 {
					t.Fatalf("compared %q, which versionOrder does not place", args)
				}
				if a < b {
					return nil, nil
				}
				return nil, exitCode(1)
			}
			key := strings.Join(append([]string{name}, args...), " ")
			if err := f.errs[key]; err != nil {
				return nil, err
			}
			out, ok := f.runs[key]
			if !ok {
				t.Fatalf("ran %q, which the test does not answer", key)
			}
			return []byte(out), nil
		},
		systemd: func(context.Context) (systemManager, error) {
			if f.sys.dialErr != nil {
				return nil, f.sys.dialErr
			}
			return fakeConn{f.sys}, nil
		},
		appsFailed: func(context.Context) ([]string, error) { return nil, nil },
		changed: func(name string) (time.Time, error) {
			fi, err := fs.Stat(f.files, strings.TrimPrefix(name, "/"))
			if err != nil {
				return time.Time{}, err
			}
			return fi.ModTime(), nil
		},
		release: "v0.9.0",
		logger:  func() *zap.Logger { return zap.New(core) },
	}
	return f
}

func want(t *testing.T, what string, r result, state, says string) {
	t.Helper()
	if r.state != state || !strings.Contains(r.says, says) {
		t.Errorf("%s: %s %q, want %s with %q", what, r.state, r.says, state, says)
	}
	if (r.state == wire.HealthLook || r.state == wire.HealthCouldNotTell) && r.do == "" {
		t.Errorf("%s: a %s with nothing to do", what, r.state)
	}
	if r.state == wire.HealthOK && r.do != "" {
		t.Errorf("%s: an ok with something to do: %q", what, r.do)
	}
}

// failing is a file system one of whose names cannot be read. It has
// Open alone, so every read goes through it.
type failing struct {
	files fstest.MapFS
	name  string
}

func (f failing) Open(name string) (fs.File, error) {
	if name == f.name {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrPermission}
	}
	return f.files.Open(name)
}

func TestReboot(t *testing.T) {
	const (
		none      = "no kernel install asked for a reboot since the boot at 2026-12-06 13:00 UTC (no /run/reboot-required); the one kernel in /lib/modules did not change since"
		unchanged = "the one kernel in /lib/modules did not change after the boot at 2026-12-06 13:00 UTC"
		after     = "in /lib/modules, 6.12.121+deb13-cloud-arm64 changed after the boot at 2026-12-06 13:00 UTC"
		noAsk     = "a reboot may wait: no kernel install asked for one since the boot at 2026-12-06 13:00 UTC, but in /lib/modules, 6.12.121+deb13-cloud-arm64 changed after it"
		halfDone  = "Package: linux-image-6.12.121+deb13-cloud-arm64\nStatus: install ok half-configured\nArchitecture: arm64\nVersion: 6.12.121-1\n\n"
	)
	changed := func(f *fake, name string, at time.Time) {
		f.files["lib/modules/"+name+"/modules.order"] = &fstest.MapFile{ModTime: at}
	}
	kernelAfter := func(f *fake) { changed(f, "6.12.121+deb13-cloud-arm64", boot.Add(time.Hour)) }
	noHook := func(f *fake) { delete(f.files, hookPath) }
	status := func(b ...[]byte) func(*fake) {
		return func(f *fake) { f.files["var/lib/dpkg/status"].Data = slices.Concat(b...) }
	}
	// dpkg's status with a kernel package in state, beside the hook's.
	kernelIn := func(state string) func(*fake) {
		return status(upToDate, uuStatus("install ok installed"), []byte(strings.Replace(halfDone, "install ok half-configured", state, 1)))
	}
	both := func(sets ...func(*fake)) func(*fake) {
		return func(f *fake) {
			for _, set := range sets {
				set(f)
			}
		}
	}
	for _, c := range []struct {
		name  string
		set   func(f *fake)
		state string
		says  string
		do    string
	}{
		{"none", func(*fake) {}, wire.HealthOK, none, ""},
		{"asked for", func(f *fake) {
			f.files["run/reboot-required"] = &fstest.MapFile{ModTime: now.Add(-50 * time.Hour)}
			f.files["run/reboot-required.pkgs"] = &fstest.MapFile{Data: []byte("libc6\nlibc6\nsystemd\n")}
		}, wire.HealthLook, "a reboot waits: /run/reboot-required (2026-12-10 11:00 UTC) for libc6, systemd", doReboot},
		{"asked for by many", func(f *fake) {
			f.files["run/reboot-required"] = &fstest.MapFile{ModTime: now.Add(-time.Hour)}
			f.files["run/reboot-required.pkgs"] = &fstest.MapFile{Data: []byte("libc6\nsystemd\ndbus\nlibssl3t64\n")}
		}, wire.HealthLook, "for libc6, systemd and 2 more", doReboot},
		{"asked for, no list", func(f *fake) {
			f.files["run/reboot-required"] = &fstest.MapFile{ModTime: now.Add(-time.Hour)}
		}, wire.HealthLook, "a reboot waits: /run/reboot-required (2026-12-12 12:00 UTC)", doReboot},
		{"asked for, with no hook", func(f *fake) {
			noHook(f)
			f.files["run/reboot-required"] = &fstest.MapFile{ModTime: now.Add(-time.Hour)}
		}, wire.HealthLook, "a reboot waits: /run/reboot-required (2026-12-12 12:00 UTC)", doReboot},
		// With the hook, a kernel's files changed and no file is not an
		// install the hook saw: a no-op chmod, or one it did not see.
		{"a kernel changed after the boot", kernelAfter, wire.HealthCouldNotTell, noAsk, doCompare},
		{"a kernel changed after the boot, with no hook", both(noHook, kernelAfter), wire.HealthLook, "a reboot waits: " + after, doReboot},
		{"a kernel changed after the boot, the hook not executable", both(kernelAfter, func(f *fake) { f.files[hookPath].Mode = 0o644 }), wire.HealthLook, "a reboot waits: " + after, doReboot},
		// Whatever its name: an older release, or the running one's
		// package upgraded under its own name.
		{"two changed after the boot", func(f *fake) {
			noHook(f)
			changed(f, "6.12.100+deb13-cloud-arm64", boot.Add(time.Hour))
			changed(f, "6.12.118+deb13-cloud-arm64", boot.Add(2*time.Hour))
		}, wire.HealthLook, "a reboot waits: in /lib/modules, 6.12.100+deb13-cloud-arm64, 6.12.118+deb13-cloud-arm64 changed after the boot", doReboot},
		// A removed kernel keeps its directory and modules.dep.
		{"one before, and a removed one's leftovers", func(f *fake) {
			changed(f, "6.12.117+deb13-cloud-arm64", boot.Add(-time.Hour))
			f.files["lib/modules/6.12.122+deb13-cloud-arm64/modules.dep"] = &fstest.MapFile{ModTime: now}
		}, wire.HealthOK, "no kernel install asked for a reboot since the boot at 2026-12-06 13:00 UTC (no /run/reboot-required); none of the 2 kernels in /lib/modules changed since", ""},
		{"a file in /lib/modules", func(f *fake) {
			f.files["lib/modules/README"] = &fstest.MapFile{}
			changed := f.h.changed
			f.h.changed = func(name string) (time.Time, error) {
				if name == "/lib/modules/README/modules.order" {
					return time.Time{}, &fs.PathError{Op: "stat", Path: name, Err: syscall.ENOTDIR}
				}
				return changed(name)
			}
		}, wire.HealthOK, none, ""},
		{"a link that loops in /lib/modules", func(f *fake) {
			f.files["lib/modules/loop"] = &fstest.MapFile{Data: []byte("loop"), Mode: fs.ModeSymlink}
			changed := f.h.changed
			f.h.changed = func(name string) (time.Time, error) {
				if name == "/lib/modules/loop/modules.order" {
					return time.Time{}, &fs.PathError{Op: "stat", Path: name, Err: syscall.ELOOP}
				}
				return changed(name)
			}
		}, wire.HealthOK, none, ""},
		// A kernel's directory that is a link to one is a kernel.
		{"a link to a kernel", func(f *fake) {
			f.files["lib/modules/6.12.121+deb13-cloud-arm64"] = &fstest.MapFile{Data: []byte("/opt/k"), Mode: fs.ModeSymlink}
			changed := f.h.changed
			f.h.changed = func(name string) (time.Time, error) {
				if name == "/lib/modules/6.12.121+deb13-cloud-arm64/modules.order" {
					return boot.Add(time.Hour), nil
				}
				return changed(name)
			}
		}, wire.HealthCouldNotTell, noAsk, doCompare},
		// A container, or a kernel booted directly: nothing to compare.
		{"no kernel in /lib/modules", func(f *fake) {
			delete(f.files, "lib/modules/6.12.118+deb13-cloud-arm64/modules.order")
		}, wire.HealthFact, "/lib/modules holds no kernel, and there is no /run/reboot-required", ""},
		{"no kernel, no hook, and the status unread", func(f *fake) {
			noHook(f)
			delete(f.files, "lib/modules/6.12.118+deb13-cloud-arm64/modules.order")
			delete(f.files, "var/lib/dpkg/status")
		}, wire.HealthFact, "/lib/modules holds no kernel", ""},
		{"asked for, and a kernel after the boot", func(f *fake) {
			kernelAfter(f)
			f.files["run/reboot-required"] = &fstest.MapFile{ModTime: now.Add(-time.Hour)}
		}, wire.HealthLook, "a reboot waits: /run/reboot-required (2026-12-12 12:00 UTC)", doReboot},

		// The hook, verified against dpkg's record of it.
		{"no hook", noHook, wire.HealthFact, "no /etc/kernel/postinst.d/unattended-upgrades; " + unchanged, ""},
		{"the hook not executable", func(f *fake) { f.files[hookPath].Mode = 0o644 }, wire.HealthFact,
			"/etc/kernel/postinst.d/unattended-upgrades is not executable; " + unchanged, ""},
		{"the hook executable by its group alone", func(f *fake) { f.files[hookPath].Mode = 0o650 }, wire.HealthOK, none, ""},
		{"the hook edited", func(f *fake) { f.files[hookPath].Data = []byte(hookScript + "# local\n") }, wire.HealthFact,
			"/etc/kernel/postinst.d/unattended-upgrades differs from dpkg's md5; " + unchanged, ""},
		{"the hook a directory", func(f *fake) { f.files[hookPath] = &fstest.MapFile{Mode: fs.ModeDir | 0o755} }, wire.HealthFact,
			"/etc/kernel/postinst.d/unattended-upgrades is not a regular file; " + unchanged, ""},
		{"no record of the hook", status(upToDate), wire.HealthFact, "dpkg records no md5 of /etc/kernel/postinst.d/unattended-upgrades; " + unchanged, ""},
		{"another package's record of the hook", status(upToDate, bytes.Replace(uuStatus("install ok installed"), []byte("Package: unattended-upgrades"), []byte("Package: my-hooks"), 1)),
			wire.HealthFact, "dpkg records no md5 of", ""},
		// Removed, not purged: the hook stays, and runs (measured).
		{"unattended-upgrades removed, not purged", status(upToDate, uuStatus("deinstall ok config-files")), wire.HealthOK, none, ""},
		{"the record marked obsolete", status(upToDate, bytes.Replace(uuStatus("install ok installed"), []byte(hookMD5), []byte(hookMD5+" obsolete"), 1)), wire.HealthOK, none, ""},
		{"the hook unreadable", func(f *fake) { f.h.root = failing{f.files, hookPath} }, wire.HealthCouldNotTell,
			"could not read /etc/kernel/postinst.d/unattended-upgrades: open etc/kernel/postinst.d/unattended-upgrades: permission denied", journalDo},
		{"dpkg's status unreadable", func(f *fake) { f.h.root = failing{f.files, "var/lib/dpkg/status"} }, wire.HealthCouldNotTell,
			"could not read /var/lib/dpkg/status: open var/lib/dpkg/status: permission denied", journalDo},
		{"dpkg's status unreadable, with no hook", func(f *fake) { noHook(f); f.h.root = failing{f.files, "var/lib/dpkg/status"} }, wire.HealthFact,
			"no /etc/kernel/postinst.d/unattended-upgrades; " + unchanged, ""},

		// An install dpkg has not finished may not have reached the hook:
		// an earlier hook failed, or dpkg stopped after the unpacking
		// (measured: half-configured, unpacked).
		{"a kernel half-configured", kernelIn("install ok half-configured"), wire.HealthCouldNotTell,
			"a reboot may wait: a kernel asks for one only as its install ends, and dpkg has not finished 1 package (linux-image-6.12.121+deb13-cloud-arm64)", doAudit},
		{"a kernel unpacked", kernelIn("install ok unpacked"), wire.HealthCouldNotTell, "dpkg has not finished 1 package", doAudit},
		{"a kernel half-installed", kernelIn("install ok half-installed"), wire.HealthCouldNotTell, "dpkg has not finished 1 package", doAudit},
		{"a package to reinstall", kernelIn("install reinstreq installed"), wire.HealthCouldNotTell, "dpkg has not finished 1 package", doAudit},
		{"a package of two architectures, and another", status(upToDate, uuStatus("install ok installed"), []byte(halfDone),
			[]byte("Package: libc6\nStatus: install ok unpacked\nArchitecture: arm64\n\nPackage: libc6\nStatus: install ok unpacked\nArchitecture: armhf\n\n")),
			wire.HealthCouldNotTell, "dpkg has not finished 2 packages (libc6, linux-image-6.12.121+deb13-cloud-arm64)", doAudit},
		// Its postinst has run, the hook with it.
		{"a kernel awaiting a trigger", kernelIn("install ok triggers-awaited"), wire.HealthOK, none, ""},
		{"a package with its triggers pending", kernelIn("install ok triggers-pending"), wire.HealthOK, none, ""},
		{"unfinished, with no hook", both(kernelIn("install ok half-configured"), noHook), wire.HealthFact, "no /etc/kernel/postinst.d/unattended-upgrades", ""},
		{"unfinished, and a kernel after the boot", both(kernelIn("install ok half-configured"), kernelAfter), wire.HealthCouldNotTell, noAsk, doCompare},

		{"a reboot scheduled", func(f *fake) {
			f.files["run/systemd/shutdown/scheduled"] = &fstest.MapFile{Data: []byte("USEC=1797150000000000\nWARN_WALL=1\nMODE=reboot\n")}
		}, wire.HealthOK, none + "; reboot scheduled for 2026-12-13 08:20 UTC", ""},
		{"a reboot scheduled, with no hook", func(f *fake) {
			noHook(f)
			f.files["run/systemd/shutdown/scheduled"] = &fstest.MapFile{Data: []byte("USEC=1797150000000000\nMODE=reboot\n")}
		}, wire.HealthFact, "reboot scheduled for 2026-12-13 08:20 UTC; no /etc/kernel/postinst.d/unattended-upgrades; " + unchanged, ""},
		{"waiting, and scheduled", func(f *fake) {
			f.files["run/reboot-required"] = &fstest.MapFile{ModTime: now.Add(-time.Hour)}
			f.files["run/systemd/shutdown/scheduled"] = &fstest.MapFile{Data: []byte("USEC=1797150000000000\nMODE=reboot\n")}
		}, wire.HealthLook, "reboot scheduled for 2026-12-13 08:20 UTC; a reboot waits: /run/reboot-required (2026-12-12 12:00 UTC)", doReboot},
		{"a mode no word", func(f *fake) {
			f.files["run/systemd/shutdown/scheduled"] = &fstest.MapFile{Data: []byte("USEC=1797150000000000\nMODE=\x1b[2J\n")}
		}, wire.HealthOK, "; shutdown scheduled", ""},
		{"no btime", func(f *fake) {
			f.files["proc/stat"] = &fstest.MapFile{Data: []byte("cpu  10 0 20 3000\n")}
		}, wire.HealthCouldNotTell, "could not read the boot time in /proc/stat: no btime line", journalDo},
		{"systemd's boot time unread", func(f *fake) { f.sys.bootedErr = errors.New("bus") }, wire.HealthCouldNotTell, "could not read systemd's boot time: bus", journalDo},
		{"scheduled, and the boot time unread", func(f *fake) {
			f.sys.bootedErr = errors.New("bus")
			f.files["run/systemd/shutdown/scheduled"] = &fstest.MapFile{Data: []byte("USEC=1797150000000000\nMODE=reboot\n")}
		}, wire.HealthCouldNotTell, "reboot scheduled for 2026-12-13 08:20 UTC; could not read systemd's boot time: bus", journalDo},
		{"/run unreadable", func(f *fake) { f.h.root = failing{f.files, "run/reboot-required"} }, wire.HealthCouldNotTell, "could not read /run/reboot-required: open run/reboot-required: permission denied", journalDo},
		{"scheduled, and /run/reboot-required unreadable", func(f *fake) {
			f.files["run/systemd/shutdown/scheduled"] = &fstest.MapFile{Data: []byte("USEC=1797150000000000\nMODE=reboot\n")}
			f.h.root = failing{f.files, "run/reboot-required"}
		}, wire.HealthCouldNotTell, "reboot scheduled for 2026-12-13 08:20 UTC; could not read /run/reboot-required", journalDo},
		{"the schedule unreadable", func(f *fake) { f.h.root = failing{f.files, "run/systemd/shutdown/scheduled"} }, wire.HealthCouldNotTell, "could not read /run/systemd/shutdown/scheduled", journalDo},
		{"/lib/modules unreadable", func(f *fake) { f.h.root = failing{f.files, "lib/modules"} }, wire.HealthCouldNotTell, "could not read /lib/modules: open lib/modules: permission denied", journalDo},
		{"a modules.order unreadable", func(f *fake) {
			f.h.changed = func(name string) (time.Time, error) {
				return time.Time{}, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrPermission}
			}
		}, wire.HealthCouldNotTell, "could not read /lib/modules: stat /lib/modules/6.12.118+deb13-cloud-arm64/modules.order: permission denied", journalDo},
		// The file wins: what else fails does not hide it.
		{"asked for, and the rest unread", func(f *fake) {
			f.files["run/reboot-required"] = &fstest.MapFile{ModTime: now.Add(-time.Hour)}
			f.files["proc/stat"] = &fstest.MapFile{}
			f.sys.bootedErr = errors.New("bus")
			f.h.root = failing{f.files, "run/systemd/shutdown/scheduled"}
		}, wire.HealthLook, "a reboot waits: /run/reboot-required (2026-12-12 12:00 UTC)", doReboot},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFake(t)
			c.set(f)
			r := f.h.reboot(t.Context())
			want(t, c.name, r, c.state, c.says)
			if r.do != c.do {
				t.Errorf("do %q, want %q", r.do, c.do)
			}
		})
	}
}

// TestBootSpan: with systemd's boot time and btime apart, a kernel
// changed between them, by the margin, cannot be placed, whichever way
// the clock was set; one after the later is a look (could not tell with
// the hook, which asked for no reboot), one before the earlier is not
// (ok with the hook, a fact without); and the sentences quote systemd's
// boot. Unset (a container), btime alone judges.
func TestBootSpan(t *testing.T) {
	systemd := boot.Add(-55 * time.Hour) // a paused VM: btime moved on
	setBack := boot.Add(3 * time.Hour)   // a clock set back: btime moved back
	unset := time.Time{}
	for _, c := range []struct {
		name    string
		booted  time.Time
		changed time.Time
		state   string
		says    string
	}{
		{"paused, changed between", systemd, boot.Add(-time.Hour), wire.HealthCouldNotTell,
			"a reboot may wait: the wall clock was set by 2 days since the boot at 2026-12-04 06:00 UTC; changed within that: 6.12.121+deb13-cloud-arm64"},
		{"paused, changed within the margin of btime", systemd, boot.Add(bootMargin), wire.HealthCouldNotTell, "changed within that: 6.12.121"},
		{"paused, changed after", systemd, boot.Add(bootMargin + time.Second), wire.HealthLook, "the boot at 2026-12-04 06:00 UTC"},
		{"paused, changed before", systemd, systemd.Add(-bootMargin - time.Second), wire.HealthOK, "the boot at 2026-12-04 06:00 UTC"},
		{"set back, changed between", setBack, boot.Add(time.Hour), wire.HealthCouldNotTell,
			"a reboot may wait: the wall clock was set by 3 h since the boot at 2026-12-06 16:00 UTC; changed within that: 6.12.121+deb13-cloud-arm64"},
		{"set back, changed after", setBack, setBack.Add(bootMargin + time.Second), wire.HealthLook, "the boot at 2026-12-06 16:00 UTC"},
		{"set back, changed before", setBack, boot.Add(-bootMargin - time.Second), wire.HealthOK, "none of the 2 kernels"},
		{"agreeing within the margin", boot.Add(-bootMargin), boot.Add(time.Second), wire.HealthLook, "6.12.121+deb13-cloud-arm64 changed after"},
		{"agreeing, changed before", boot.Add(bootMargin), boot.Add(-time.Second), wire.HealthOK, "none of the 2 kernels"},
		{"unset, changed after btime", unset, boot.Add(time.Second), wire.HealthLook, "the boot at 2026-12-06 13:00 UTC"},
		{"unset, changed before btime", unset, boot.Add(-time.Second), wire.HealthOK, "none of the 2 kernels"},
	} {
		for _, hooked := range []bool{true, false} {
			f := newFake(t)
			if !hooked {
				delete(f.files, hookPath)
			}
			f.sys.booted = &c.booted
			f.files["lib/modules/6.12.121+deb13-cloud-arm64/modules.order"] = &fstest.MapFile{ModTime: c.changed}
			r := f.h.reboot(context.Background())
			state := c.state
			switch {
			case hooked && state == wire.HealthLook:
				state = wire.HealthCouldNotTell
			case !hooked && state == wire.HealthOK:
				state = wire.HealthFact
			}
			name := fmt.Sprintf("%s, hook %t", c.name, hooked)
			want(t, name, r, state, c.says)
			if state == wire.HealthCouldNotTell && r.do != "on the box: uname -r; TZ=UTC ls -lc --time-style=long-iso /lib/modules/*/modules.order" {
				t.Errorf("%s: do %q", name, r.do)
			}
		}
	}
}

// TestRebootFitsTheCap: the client cuts a row's sentence at 200
// characters; a box with everything to say, on amd64's longer names,
// says it within them, the schedule first.
func TestRebootFitsTheCap(t *testing.T) {
	for _, pkgs := range []string{
		"linux-image-6.12.121+deb13-cloud-amd64\nlinux-image-6.12.121+deb13-cloud-amd64-dbg\n",
		"linux-image-6.12.121+deb13-cloud-amd64\nlinux-image-6.12.122+deb13-cloud-amd64\nlibc6\nsystemd\n",
	} {
		f := newFake(t)
		f.files["run/reboot-required"] = &fstest.MapFile{ModTime: now.Add(-time.Hour)}
		f.files["run/reboot-required.pkgs"] = &fstest.MapFile{Data: []byte(pkgs)}
		f.files["run/systemd/shutdown/scheduled"] = &fstest.MapFile{Data: []byte("USEC=1797150000000000\nMODE=poweroff\n")}
		r := f.h.reboot(context.Background())
		if r.state != wire.HealthLook || len([]rune(r.says)) > 200 || !strings.HasPrefix(r.says, "poweroff scheduled") {
			t.Errorf("%d characters: %q", len([]rune(r.says)), r.says)
		}
	}
	f := newFake(t)
	f.files["lib/modules/6.12.121+deb13-cloud-amd64/modules.order"] = &fstest.MapFile{ModTime: now}
	f.files["lib/modules/6.12.122+deb13-cloud-amd64/modules.order"] = &fstest.MapFile{ModTime: now}
	f.files["lib/modules/6.12.123+deb13-cloud-amd64/modules.order"] = &fstest.MapFile{ModTime: now}
	f.files["run/systemd/shutdown/scheduled"] = &fstest.MapFile{Data: []byte("USEC=1797150000000000\nMODE=poweroff\n")}
	// With the hook, the cause comes first, and the names are cut.
	if r := f.h.reboot(context.Background()); r.state != wire.HealthCouldNotTell || !strings.HasPrefix(r.says, "poweroff scheduled") || strings.Index(r.says, "in /lib/modules, ") > 180 {
		t.Errorf("%d characters: %q", len([]rune(r.says)), r.says)
	}
	hook := f.files[hookPath]
	delete(f.files, hookPath)
	if r := f.h.reboot(context.Background()); r.state != wire.HealthLook || len([]rune(r.says)) > 200 {
		t.Errorf("%d characters: %q", len([]rune(r.says)), r.says)
	}
	f.files[hookPath] = hook
	paused := boot.Add(-400 * 24 * time.Hour)
	// One kernel of 30 characters, between the two clocks, with a
	// schedule: the whole sentence, its name included, is under the cut.
	one := newFake(t)
	one.sys.booted = &paused
	one.files["lib/modules/6.12.121+deb13-powerpc64le-64k/modules.order"] = &fstest.MapFile{ModTime: boot.Add(-time.Hour)}
	delete(one.files, "lib/modules/6.12.118+deb13-cloud-arm64/modules.order")
	one.files["run/systemd/shutdown/scheduled"] = &fstest.MapFile{Data: []byte("USEC=1797150000000000\nMODE=poweroff\n")}
	if r := one.h.reboot(context.Background()); r.state != wire.HealthCouldNotTell || len([]rune(r.says)) >= 200 || !strings.HasSuffix(r.says, "6.12.121+deb13-powerpc64le-64k") {
		t.Errorf("%d characters: %q", len([]rune(r.says)), r.says)
	}
	f.sys.booted = &paused
	for _, k := range []string{"121", "122", "123"} {
		f.files["lib/modules/6.12."+k+"+deb13-cloud-amd64/modules.order"] = &fstest.MapFile{ModTime: boot.Add(-time.Hour)}
	}
	// With a schedule, a clock step and three kernels changed within it,
	// the names are past the cut; the schedule and the cause are not.
	if r := f.h.reboot(context.Background()); r.state != wire.HealthCouldNotTell || !strings.HasPrefix(r.says, "poweroff scheduled") || strings.Index(r.says, "changed within that: ") > 180 {
		t.Errorf("%d characters: %q", len([]rune(r.says)), r.says)
	}
}

func TestMoteldRelease(t *testing.T) {
	for _, c := range []struct {
		name, release, dpkg string
		err                 error
		state, says         string
	}{
		{"as installed", "v0.9.0", "ii  0.9.0", nil, wire.HealthOK, "running 0.9.0; installed 0.9.0"},
		{"a pre-release", "v0.0.0-dev", "ii  0.0.0~dev", nil, wire.HealthOK, "running 0.0.0-dev; installed 0.0.0~dev"},
		{"not restarted", "v0.8.1", "ii  0.9.0", nil, wire.HealthLook, "running 0.8.1; installed 0.9.0"},
		{"half installed", "v0.9.0", "iU  0.9.0", nil, wire.HealthLook, `dpkg says the package is "iU"`},
		{"held", "v0.9.0", "hi  0.9.0", nil, wire.HealthOK, "running 0.9.0; installed 0.9.0"},
		{"reinstall required", "v0.9.0", "iiR 0.9.0", nil, wire.HealthLook, `dpkg says the package is "iiR"`},
		{"no package", "v0.9.0", "", errors.New("dpkg-query: no packages found matching moteld"), wire.HealthCouldNotTell, "running 0.9.0; could not read the installed package: dpkg-query: no packages found"},
	} {
		f := newFake(t)
		f.h.release = c.release
		f.runs[moteldStatus] = c.dpkg
		if c.err != nil {
			f.errs[moteldStatus] = c.err
		}
		want(t, c.name, f.h.moteldRelease(context.Background()), c.state, c.says)
	}
}

func TestClock(t *testing.T) {
	f := newFake(t)
	ctx := context.Background()
	want(t, "synchronised", f.h.clock(ctx), wire.HealthOK, "timedatectl says the system clock is synchronised")
	f.runs[clockSynced] = "no\n"
	r := f.h.clock(ctx)
	want(t, "not synchronised", r, wire.HealthLook, "timedatectl says the system clock is not synchronised")
	if r.do != "on the box: timedatectl" {
		t.Errorf("do: %q", r.do)
	}
	f.runs[clockSynced] = ""
	want(t, "no answer", f.h.clock(ctx), wire.HealthCouldNotTell, `timedatectl answered ""`)
	f.errs[clockSynced] = errors.New("/usr/bin/timedatectl: exit status 1: Failed to connect to bus: No such file or directory")
	want(t, "unread", f.h.clock(ctx), wire.HealthCouldNotTell, "could not ask timedated: /usr/bin/timedatectl: exit status 1")
}

func TestFailedUnits(t *testing.T) {
	appsErr := errors.New("no user manager")
	for _, c := range []struct {
		name    string
		system  []string
		sysErr  error
		apps    []string
		appsErr error
		state   string
		says    string
		do      string
	}{
		{"none", nil, nil, nil, nil, wire.HealthOK, "none", ""},
		{"the system's", []string{"motel-backup.service", "a.service"}, nil, nil, nil, wire.HealthLook, "failed: the system's 2 units (a.service, motel-backup.service)", "systemctl --failed"},
		{"many", []string{"a1", "a2", "a3", "a4", "a5", "a6", "a7"}, nil, nil, nil, wire.HealthLook, "7 units (a1, a2 and 5 more)", "systemctl --failed"},
		{"the apps'", nil, nil, []string{"motel-app-blog-v3.service"}, nil, wire.HealthLook, "the apps' 1 unit (motel-app-blog-v3.service)", "runuser -u motel -- env XDG_RUNTIME_DIR=/run/user/$(id -u motel) systemctl --user --failed"},
		{"the system unread, an app failed", nil, errors.New("bus"), []string{"x.service"}, nil, wire.HealthLook, "(x.service); the system's could not be read", "systemctl --user --failed"},
		{"the system unread", nil, errors.New("bus"), nil, nil, wire.HealthCouldNotTell, "could not read the system's failed units: bus", "journalctl"},
		{"the apps unread", nil, nil, nil, appsErr, wire.HealthCouldNotTell, "could not read the apps' failed units: no user manager", "journalctl"},
	} {
		f := newFake(t)
		f.sys.failed, f.sys.failedErr = c.system, c.sysErr
		f.h.appsFailed = func(context.Context) ([]string, error) { return c.apps, c.appsErr }
		r := f.h.failedUnits(context.Background())
		want(t, c.name, r, c.state, c.says)
		if !strings.Contains(r.do, c.do) {
			t.Errorf("%s: do %q", c.name, r.do)
		}
	}
}

func TestKernelTimestamp(t *testing.T) {
	for _, c := range []struct {
		v    string
		want time.Time
		err  bool
	}{
		{"@t 1796317661328784", time.UnixMicro(1796317661328784), false},
		{"@t 0", time.Time{}, false},
		{"@t 18446744073709551615", time.Time{}, true},
		{"@s 'x'", time.Time{}, true},
	} {
		got, err := kernelTimestamp(c.v)
		if !got.Equal(c.want) || (err != nil) != c.err {
			t.Errorf("%s: %v, %v", c.v, got, err)
		}
	}
}

// TestRebootOkFitsTheCap: the ok, whose schedule comes last, and the
// facts say it all within the client's 200 characters, with a dozen
// kernels; a could not tell naming packages says its cause before the
// cut.
func TestRebootOkFitsTheCap(t *testing.T) {
	schedule := &fstest.MapFile{Data: []byte("USEC=1797150000000000\nMODE=poweroff\n")}
	for _, c := range []struct {
		name  string
		set   func(f *fake)
		state string
		ends  string
	}{
		{"ok", func(*fake) {}, wire.HealthOK, "; poweroff scheduled for 2026-12-13 08:20 UTC"},
		{"no record of the hook", func(f *fake) { f.files["var/lib/dpkg/status"].Data = upToDate }, wire.HealthFact, "changed after the boot at 2026-12-06 13:00 UTC"},
		{"the hook edited", func(f *fake) { f.files[hookPath].Data = []byte("#!/bin/sh\n") }, wire.HealthFact, "changed after the boot at 2026-12-06 13:00 UTC"},
		{"two unfinished", func(f *fake) {
			f.files["var/lib/dpkg/status"].Data = slices.Concat(f.files["var/lib/dpkg/status"].Data,
				[]byte("Package: linux-image-6.12.121+deb13-cloud-amd64\nStatus: install ok half-configured\n\nPackage: linux-image-6.12.121+deb13-cloud-amd64-dbg\nStatus: install ok unpacked\n\n"))
		}, wire.HealthCouldNotTell, "dpkg has not finished 2 packages ("},
	} {
		f := newFake(t)
		f.files["run/systemd/shutdown/scheduled"] = schedule
		for i := range 12 {
			f.files[fmt.Sprintf("lib/modules/6.12.%d+deb13-cloud-amd64/modules.order", 100+i)] = &fstest.MapFile{ModTime: boot.Add(-time.Hour)}
		}
		c.set(f)
		r := f.h.reboot(t.Context())
		fits := len([]rune(r.says)) <= 200 && strings.HasSuffix(r.says, c.ends)
		if c.state == wire.HealthCouldNotTell {
			fits = strings.HasPrefix(r.says, "poweroff scheduled") && strings.Index(r.says, c.ends) < 200-len(c.ends)
		}
		if r.state != c.state || !fits {
			t.Errorf("%s: %s, %d characters: %q", c.name, r.state, len([]rune(r.says)), r.says)
		}
	}
}
