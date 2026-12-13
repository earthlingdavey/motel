package boxhealth

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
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
	// The mirror probe's answer, unless run is set: apt-get's outputs,
	// and the lists served, by name; probes is how often it ran, and
	// proxy what it was given.
	apt      probeAnswer
	served   map[string][]byte
	run      *probeRun
	probeErr error
	probes   int
	proxy    string
	// kernelVersions are kernel packages' versions, by the kernel; dpkg
	// answers each kernel in files as linux-image-<kernel> at its own,
	// or defaultVersion's, unless runs answers for it.
	kernelVersions map[string]string
	// unpacked are kernel packages' file lists' mtimes, by the kernel;
	// unset, its modules.order's, as an unpack leaves them.
	unpacked map[string]time.Time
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
	proxyDump        = "/usr/bin/apt-config dump Acquire::http Acquire::https"
	// servedList is the security list's name in the probe's lists.
	servedList = "deb.debian.org_debian-security_dists_trixie-security_InRelease"
	// securityURI is apt-get --print-uris update's line for the
	// security source.
	securityURI = "'http://deb.debian.org/debian-security/dists/trixie-security/InRelease' deb.debian.org_debian-security_dists_trixie-security_InRelease 0 \n"
	// got is apt-get update's stdout when the mirror's list came back.
	got = "Get:1 http://deb.debian.org/debian-security trixie-security InRelease [43.4 kB]\n"
	// suiteOffers is the security suite's list of packages.
	suiteOffers = "Package: libssl3t64\nArchitecture: arm64\nVersion: 3.5.4-1~deb13u1\nDescription: SSL\n continued\n\n" +
		"Package: openssl\nArchitecture: arm64\nVersion: 3.5.4-1~deb13u1\n\nPackage: tzdata\nArchitecture: all\nVersion: 2026a-0+deb13u1\n\n"
)

// installedKey is the security row's question of dpkg-query, which the
// fake answers with var/lib/dpkg/status unless runs holds it.
var installedKey = strings.Join(append([]string{dpkgQuery}, installedArgs...), " ")

// framedAnswer is the probe script's stdout.
func framedAnswer(a probeAnswer, lists map[string][]byte) []byte {
	b := fmt.Appendf(nil, "exit %d %d\n", a.exit, a.urisExit)
	for _, o := range []struct{ name, s string }{{"uris", a.uris}, {"uriserr", a.urisErr}, {"stdout", a.stdout}, {"stderr", a.stderr}} {
		b = fmt.Appendf(b, "file %s %d\n%s", o.name, len(o.s), o.s)
	}
	names := slices.Sorted(maps.Keys(lists))
	for _, n := range names {
		b = fmt.Appendf(b, "file %s %d\n%s", n, len(lists[n]), lists[n])
	}
	return b
}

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

// dpkgSays is dpkg-query's answer of each package's state and name,
// and its conffiles; uuSays is unattended-upgrades', in state.
func dpkgSays(pkgs ...string) string { return strings.Join(pkgs, "\n") + "\n" }

func uuSays(abbrev string) string {
	return abbrev + "|unattended-upgrades\n /etc/init.d/unattended-upgrades 290829a5efc55b7c435de0bb769f217b\n /etc/kernel/postinst.d/unattended-upgrades " + hookMD5 +
		"\n /etc/logrotate.d/unattended-upgrades e45049ee847f069a99e3e6ec39155d4a\n"
}

// packagesArgs is the reboot row's question of dpkg-query.
const (
	packagesArgs = "/usr/bin/dpkg-query -W -f=${db:Status-Abbrev}|${Package}|${Version}|${db-fsys:Last-Modified}\n${Conffiles}\n"
	ownersArgs   = "/usr/bin/dpkg-query -S *lib/modules/*/modules.order"
)

const (
	hookMD5  = "21f0ac567d9738d1a017fc16e0150a35"
	hookPath = "etc/kernel/postinst.d/unattended-upgrades"
)

// versionOrder is the order dpkg gives the versions the tests compare.
var versionOrder = []string{"2025b-0", "2026a-0+deb13u1", "3.5.1-1", "3.5.3-1~deb13u1", "3.5.4-1~deb13u1", "6.12-1", "6.12.117-1", "6.12.118-1", "6.12.121-1"}

// defaultVersion is a kernel package's version the fake's dpkg gives
// when a test sets none: the running kernel's above every other's.
func defaultVersion(kernel string) string {
	if kernel == "6.12.118+deb13-cloud-arm64" {
		return "6.12.118-1"
	}
	return "6.12-1"
}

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
			"var/lib/dpkg/status":                {Data: upToDate},
			hookPath:                             {Data: []byte(hookScript), Mode: 0o755},
			"proc/sys/kernel/osrelease":          {Data: []byte("6.12.118+deb13-cloud-arm64\n")},
		},
		sys: &fakeSystem{fired: now.Add(-7*time.Hour - 2*time.Minute), next: time.Date(2026, 12, 13, 6, 41, 0, 0, time.UTC)},
		runs: map[string]string{
			moteldStatus:  "ii  0.9.0",
			packagesArgs:  dpkgSays("ii |docker-ce\n", uuSays("ii "), "ii |openssl\n"),
			clockSynced:   "yes\n",
			catPackages:   suiteOffers,
			aptConfigArgs: "",
			periodicArgs:  "K0='1'\n",
			proxyDump:     "Acquire::http \"\";\nAcquire::https \"\";\n",
		},
		errs:   map[string]error{},
		logs:   logs,
		served: map[string][]byte{servedList: inRelease(now.Add(-24 * time.Hour))},
		apt:    probeAnswer{uris: securityURI, stdout: got},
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
			if !ok && key == installedKey {
				return fs.ReadFile(f.files, "var/lib/dpkg/status")
			}
			if !ok && key == ownersArgs || key == packagesArgs {
				ok = true
				// The map's names, not a glob: a test's link that loops
				// would not end.
				var kernels []string
				for name := range f.files {
					if p := strings.Split(name, "/"); len(p) == 4 && p[0] == "lib" && p[1] == "modules" && p[3] == "modules.order" {
						kernels = append(kernels, p[2])
					}
				}
				slices.Sort(kernels)
				for _, k := range kernels {
					if key == ownersArgs {
						out += "linux-image-" + k + ": /usr/lib/modules/" + k + "/modules.order\n"
					} else {
						at, ok := f.unpacked[k]
						if !ok {
							at = f.files["lib/modules/"+k+"/modules.order"].ModTime
						}
						out += fmt.Sprintf("ii |linux-image-%s|%s|%d\n\n", k, cmp.Or(f.kernelVersions[k], defaultVersion(k)), at.Unix())
					}
				}
			}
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
		probe: func(_ context.Context, proxy string) (probeRun, error) {
			f.probes++
			f.proxy = proxy
			if f.run != nil {
				return *f.run, f.probeErr
			}
			return probeRun{job: "done", out: framedAnswer(f.apt, f.served)}, f.probeErr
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
		none      = "there is no /run/reboot-required, and in /lib/modules the one kernel did not change since the boot at 2026-12-06 13:00 UTC"
		unchanged = "the one kernel did not change after the boot at 2026-12-06 13:00 UTC"
		unpacked  = "a reboot waits: dpkg unpacked 6.12.121+deb13-cloud-arm64 after the boot at 2026-12-06 13:00 UTC"
		noUnpack  = "a reboot may wait: dpkg unpacked no kernel's package since the boot at 2026-12-06 13:00 UTC, but in /lib/modules, 6.12.121+deb13-cloud-arm64 changed after it"
		noAsk     = "a reboot may wait: there is no /run/reboot-required, but after the boot at 2026-12-06 13:00 UTC, in /lib/modules, 6.12.121+deb13-cloud-arm64 changed"
		kernel    = "|linux-image-6.12.121+deb13-cloud-arm64\n"
	)
	changed := func(f *fake, name string, at time.Time) {
		f.files["lib/modules/"+name+"/modules.order"] = &fstest.MapFile{ModTime: at}
	}
	kernelAfter := func(f *fake) { changed(f, "6.12.121+deb13-cloud-arm64", boot.Add(time.Hour)) }
	noHook := func(f *fake) { delete(f.files, hookPath) }
	says := func(pkgs ...string) func(*fake) {
		return func(f *fake) { f.runs[packagesArgs] = dpkgSays(pkgs...) }
	}
	// dpkg-query's answer with a kernel package in a state, beside the
	// hook's.
	kernelIn := func(abbrev string) func(*fake) { return says(uuSays("ii "), abbrev+kernel) }
	// unpackedAt sets 6.12.121's package's file list's mtime.
	// paused is a VM paused 55 hours since its boot, and its clock set.
	paused := func(f *fake) {
		at := boot.Add(-55 * time.Hour)
		f.sys.booted = &at
	}
	unpackedAt := func(at time.Time) func(*fake) {
		return func(f *fake) { f.unpacked = map[string]time.Time{"6.12.121+deb13-cloud-arm64": at} }
	}
	// The box booted 6.12.118 with 6.12.121 installed before the boot:
	// a one-time choice, or GRUB's fallback.
	laterKernel := func(f *fake) {
		changed(f, "6.12.121+deb13-cloud-arm64", boot.Add(-time.Hour))
		f.kernelVersions = map[string]string{"6.12.118+deb13-cloud-arm64": "6.12.118-1", "6.12.121+deb13-cloud-arm64": "6.12.121-1"}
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
		{"a kernel changed after the boot, with no hook", both(noHook, kernelAfter), wire.HealthLook, unpacked, doReboot},
		{"a kernel changed after the boot, the hook not executable", both(kernelAfter, func(f *fake) { f.files[hookPath].Mode = 0o644 }), wire.HealthLook, unpacked, doReboot},
		// Whatever its name: an older release, or the running one's
		// package upgraded under its own name.
		{"two changed after the boot", func(f *fake) {
			noHook(f)
			changed(f, "6.12.100+deb13-cloud-arm64", boot.Add(time.Hour))
			changed(f, "6.12.118+deb13-cloud-arm64", boot.Add(2*time.Hour))
		}, wire.HealthLook, "a reboot waits: dpkg unpacked 6.12.100+deb13-cloud-arm64, 6.12.118+deb13-cloud-arm64 after the boot", doReboot},
		// A removed kernel keeps its directory and modules.dep.
		{"one before, and a removed one's leftovers", func(f *fake) {
			changed(f, "6.12.117+deb13-cloud-arm64", boot.Add(-time.Hour))
			f.files["lib/modules/6.12.122+deb13-cloud-arm64/modules.dep"] = &fstest.MapFile{ModTime: now}
		}, wire.HealthOK, "there is no /run/reboot-required, and in /lib/modules none of the 2 kernels changed since the boot at 2026-12-06 13:00 UTC", ""},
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
		{"no kernel, and dpkg unread", func(f *fake) {
			delete(f.files, "lib/modules/6.12.118+deb13-cloud-arm64/modules.order")
			f.errs[packagesArgs] = errors.New("exit status 2")
		}, wire.HealthFact, "/lib/modules holds no kernel", ""},
		{"asked for, and a kernel after the boot", func(f *fake) {
			kernelAfter(f)
			f.files["run/reboot-required"] = &fstest.MapFile{ModTime: now.Add(-time.Hour)}
		}, wire.HealthLook, "a reboot waits: /run/reboot-required (2026-12-12 12:00 UTC)", doReboot},

		// The hook, verified against dpkg's record of it.
		// Without the hook, a kernel's files changed after the boot is a
		// look only with its package's file list written after it too,
		// which dpkg does as it unpacks the package, and a chmod, a chown,
		// a hard link, a read that puts the atime back, or a restore that
		// keeps times does not (measured).
		{"a kernel's files changed and not its package, with no hook", both(noHook, kernelAfter, unpackedAt(boot.Add(-time.Hour))), wire.HealthCouldNotTell, noUnpack, doCompare},
		{"a kernel's files changed and not its package, the hook edited", both(kernelAfter, unpackedAt(boot.Add(-time.Hour)), func(f *fake) { f.files[hookPath].Data = []byte("#!/bin/sh\n") }),
			wire.HealthCouldNotTell, noUnpack, doCompare},
		// With the hook, nothing changes: the list's time is not read.
		{"a kernel's files changed and not its package", both(kernelAfter, unpackedAt(boot.Add(-time.Hour))), wire.HealthCouldNotTell, noAsk, doCompare},
		// A configure, triggers, update-initramfs and depmod change
		// neither; a touch of the list, or another package taking a file
		// over (Replaces), the list alone.
		{"a package's list written, its kernel's files not, with no hook", both(noHook, unpackedAt(boot.Add(time.Hour))), wire.HealthFact,
			"nothing for run-parts at /etc/kernel/postinst.d/unattended-upgrades; " + unchanged, ""},
		// In whole seconds: one in the boot's own is not after it.
		{"a package's list written in the boot's second", both(noHook, kernelAfter, unpackedAt(boot)), wire.HealthCouldNotTell, noUnpack, doCompare},
		{"a package's list written the second after the boot", both(noHook, kernelAfter, unpackedAt(boot.Add(time.Second))), wire.HealthLook, unpacked, doReboot},
		// One unpacked is enough; the other's change is not named.
		{"one kernel unpacked and one changed alone, with no hook", func(f *fake) {
			noHook(f)
			kernelAfter(f)
			changed(f, "6.12.118+deb13-cloud-arm64", boot.Add(time.Hour))
			f.unpacked = map[string]time.Time{"6.12.118+deb13-cloud-arm64": boot.Add(-time.Hour)}
		}, wire.HealthLook, unpacked, doReboot},
		// A kernel installed with no package (make modules_install, a
		// tarball), or dpkg's database restored from before its install.
		{"a kernel no package holds changed, with no hook", both(noHook, kernelAfter, func(f *fake) {
			f.runs[ownersArgs] = "linux-image-6.12.118+deb13-cloud-arm64: /usr/lib/modules/6.12.118+deb13-cloud-arm64/modules.order\n"
		}), wire.HealthCouldNotTell, "a reboot may wait: in /lib/modules, a kernel no package holds changed after the boot at 2026-12-06 13:00 UTC: 6.12.121+deb13-cloud-arm64", doCompare},
		{"no package holds a kernel, two changed, with no hook", func(f *fake) {
			noHook(f)
			kernelAfter(f)
			changed(f, "6.12.118+deb13-cloud-arm64", boot.Add(time.Hour))
			f.errs[ownersArgs] = exitCode(1)
		}, wire.HealthCouldNotTell, "a reboot may wait: in /lib/modules, kernels no package holds changed after the boot at 2026-12-06 13:00 UTC: 6.12.118+deb13-cloud-arm64, 6.12.121+deb13-cloud-arm64", doCompare},
		// Named before one whose package dpkg did not unpack.
		{"one no package holds, and one changed alone, with no hook", func(f *fake) {
			noHook(f)
			kernelAfter(f)
			changed(f, "6.12.118+deb13-cloud-arm64", boot.Add(time.Hour))
			f.unpacked = map[string]time.Time{"6.12.118+deb13-cloud-arm64": boot.Add(-time.Hour)}
			f.runs[ownersArgs] = "linux-image-6.12.118+deb13-cloud-arm64: /usr/lib/modules/6.12.118+deb13-cloud-arm64/modules.order\n"
		}, wire.HealthCouldNotTell, "a kernel no package holds changed after the boot at 2026-12-06 13:00 UTC: 6.12.121+deb13-cloud-arm64", doCompare},
		// Of three causes, the kernel no package holds is named, then the
		// package with no time, then the unpack within a clock step.
		{"one no package holds, one with no time, one unpacked within a clock step, with no hook", func(f *fake) {
			noHook(f)
			paused(f)
			changed(f, "6.12.117+deb13-cloud-arm64", boot.Add(time.Hour))
			changed(f, "6.12.118+deb13-cloud-arm64", boot.Add(time.Hour))
			kernelAfter(f)
			f.runs[ownersArgs] = "linux-custom: /usr/lib/modules/6.12.117+deb13-cloud-arm64/modules.order\n" +
				"linux-image-6.12.118+deb13-cloud-arm64: /usr/lib/modules/6.12.118+deb13-cloud-arm64/modules.order\n"
			f.runs[packagesArgs] = dpkgSays("ii |linux-custom|1|\n")
			f.unpacked = map[string]time.Time{"6.12.118+deb13-cloud-arm64": boot}
		}, wire.HealthCouldNotTell, "a reboot may wait: in /lib/modules, a kernel no package holds changed after the boot at 2026-12-04 06:00 UTC: 6.12.121+deb13-cloud-arm64", doCompare},
		{"one with no time, one unpacked within a clock step, with no hook", func(f *fake) {
			noHook(f)
			paused(f)
			changed(f, "6.12.117+deb13-cloud-arm64", boot.Add(time.Hour))
			changed(f, "6.12.118+deb13-cloud-arm64", boot.Add(time.Hour))
			f.runs[ownersArgs] = "linux-custom: /usr/lib/modules/6.12.117+deb13-cloud-arm64/modules.order\n" +
				"linux-image-6.12.118+deb13-cloud-arm64: /usr/lib/modules/6.12.118+deb13-cloud-arm64/modules.order\n"
			f.runs[packagesArgs] = dpkgSays("ii |linux-custom|1|\n")
			f.unpacked = map[string]time.Time{"6.12.118+deb13-cloud-arm64": boot}
		}, wire.HealthCouldNotTell, "a reboot may wait: in /lib/modules, a kernel whose package dpkg gives no unpack time for changed after the boot at 2026-12-04 06:00 UTC: 6.12.117+deb13-cloud-arm64", doCompare},
		// A package whose file list is gone has no time.
		{"a kernel's package with no time, with no hook", both(noHook, kernelAfter, func(f *fake) {
			f.runs[packagesArgs] = dpkgSays("ii |linux-custom|1|\n")
			f.runs[ownersArgs] = "linux-custom: /usr/lib/modules/6.12.121+deb13-cloud-arm64/modules.order\n"
		}), wire.HealthCouldNotTell, "a reboot may wait: in /lib/modules, a kernel whose package dpkg gives no unpack time for changed after the boot at 2026-12-06 13:00 UTC: 6.12.121+deb13-cloud-arm64", doCompare},
		{"dpkg-query failed, a kernel changed, with no hook", both(noHook, kernelAfter, func(f *fake) { f.errs[packagesArgs] = errors.New("exit status 2") }), wire.HealthCouldNotTell,
			"could not read dpkg's packages: exit status 2", journalDo},
		{"dpkg-query -S failed, a kernel changed, with no hook", both(noHook, kernelAfter, func(f *fake) { f.errs[ownersArgs] = errors.New("signal: killed") }), wire.HealthCouldNotTell,
			"could not read the kernels' packages: signal: killed", journalDo},
		// The list's time is placed as the files' is: within the span of
		// a clock set since the boot, it cannot be.
		{"a kernel's package unpacked at the edge of a clock step, with no hook", both(noHook, kernelAfter, paused, unpackedAt(boot.Add(bootMargin))), wire.HealthCouldNotTell,
			"a reboot may wait: the wall clock was set by 2 days since the boot at 2026-12-04 06:00 UTC; unpacked within that: 6.12.121+deb13-cloud-arm64", doCompare},
		{"a kernel's package unpacked at the start of a clock step, with no hook", both(noHook, kernelAfter, paused, unpackedAt(boot.Add(-55*time.Hour-bootMargin))), wire.HealthCouldNotTell,
			"; unpacked within that: 6.12.121+deb13-cloud-arm64", doCompare},
		{"a kernel's package unpacked after a clock step, with no hook", both(noHook, kernelAfter, paused, unpackedAt(boot.Add(bootMargin+time.Second))), wire.HealthLook,
			"a reboot waits: dpkg unpacked 6.12.121+deb13-cloud-arm64 after the boot at 2026-12-04 06:00 UTC", doReboot},
		{"a kernel's package unpacked before a clock step, with no hook", both(noHook, kernelAfter, paused, unpackedAt(boot.Add(-55*time.Hour-bootMargin-time.Second))), wire.HealthCouldNotTell,
			"a reboot may wait: dpkg unpacked no kernel's package since the boot at 2026-12-04 06:00 UTC, but in /lib/modules, 6.12.121+deb13-cloud-arm64 changed after it", doCompare},
		{"no hook", noHook, wire.HealthFact, "nothing for run-parts at /etc/kernel/postinst.d/unattended-upgrades; " + unchanged, ""},
		// A link to nothing is nothing to run, and the sentence holds for it.
		{"the hook a link to nothing", func(f *fake) { f.files[hookPath] = &fstest.MapFile{Data: []byte("missing"), Mode: fs.ModeSymlink} }, wire.HealthFact,
			"nothing for run-parts at /etc/kernel/postinst.d/unattended-upgrades; " + unchanged, ""},
		{"the hook not executable", func(f *fake) { f.files[hookPath].Mode = 0o644 }, wire.HealthFact,
			"/etc/kernel/postinst.d/unattended-upgrades is not executable; " + unchanged, ""},
		{"the hook executable by its group alone", func(f *fake) { f.files[hookPath].Mode = 0o650 }, wire.HealthOK, none, ""},
		{"the hook edited", func(f *fake) { f.files[hookPath].Data = []byte(hookScript + "# local\n") }, wire.HealthFact,
			"/etc/kernel/postinst.d/unattended-upgrades differs from dpkg's md5; " + unchanged, ""},
		{"the hook a directory", func(f *fake) { f.files[hookPath] = &fstest.MapFile{Mode: fs.ModeDir | 0o755} }, wire.HealthFact,
			"/etc/kernel/postinst.d/unattended-upgrades is not a regular file; " + unchanged, ""},
		{"no record of the hook", says("ii |docker-ce\n"), wire.HealthFact, "dpkg records no md5 of /etc/kernel/postinst.d/unattended-upgrades; " + unchanged, ""},
		{"another package's record of the hook", says(strings.Replace(uuSays("ii "), "|unattended-upgrades", "|my-hooks", 1), "ii |unattended-upgrades\n"),
			wire.HealthFact, "dpkg records no md5 of", ""},
		// Removed, not purged: the hook stays, and runs (measured).
		{"unattended-upgrades removed, not purged", says(uuSays("rc ")), wire.HealthOK, none, ""},
		{"the record marked obsolete", says(strings.Replace(uuSays("ii "), hookMD5, hookMD5+" obsolete", 1)), wire.HealthOK, none, ""},
		{"the hook unreadable", func(f *fake) { f.h.root = failing{f.files, hookPath} }, wire.HealthCouldNotTell,
			"could not read /etc/kernel/postinst.d/unattended-upgrades: open etc/kernel/postinst.d/unattended-upgrades: permission denied", journalDo},
		{"dpkg-query failed", func(f *fake) {
			f.errs[packagesArgs] = errors.New("/usr/bin/dpkg-query: exit status 2: dpkg-query: error: parsing file")
		}, wire.HealthCouldNotTell,
			"could not read dpkg's packages: /usr/bin/dpkg-query: exit status 2", journalDo},
		{"dpkg-query failed, with no hook", func(f *fake) { noHook(f); f.errs[packagesArgs] = errors.New("exit status 2") }, wire.HealthCouldNotTell,
			"could not read dpkg's packages: exit status 2", journalDo},

		// An install dpkg has not finished may not have reached the hook:
		// an earlier hook failed, or dpkg stopped after the unpacking or
		// in it (measured: iF, iU, iHR, the last in dpkg's journal alone).
		{"a kernel half-configured", kernelIn("iF "), wire.HealthCouldNotTell,
			"a reboot may wait: dpkg has not finished 1 package (linux-image-6.12.121+deb13-cloud-arm64)", doAudit},
		{"a kernel unpacked", kernelIn("iU "), wire.HealthCouldNotTell, "dpkg has not finished 1 package", doAudit},
		{"a kernel killed in its unpacking", kernelIn("iHR"), wire.HealthCouldNotTell, "dpkg has not finished 1 package", doAudit},
		{"a kernel half-installed", kernelIn("iH "), wire.HealthCouldNotTell, "dpkg has not finished 1 package", doAudit},
		{"a package to reinstall", kernelIn("iiR"), wire.HealthCouldNotTell, "dpkg has not finished 1 package", doAudit},
		{"a package of two architectures, and another", says(uuSays("ii "), "iF "+kernel, "iU |libc6\n", "iU |libc6\n"),
			wire.HealthCouldNotTell, "dpkg has not finished 2 packages (libc6, linux-image-6.12.121+deb13-cloud-arm64)", doAudit},
		// Its postinst has run, the hook with it.
		{"a kernel awaiting a trigger", kernelIn("iW "), wire.HealthOK, none, ""},
		{"a package with its triggers pending", kernelIn("it "), wire.HealthOK, none, ""},
		{"a package removed, and one purged", says(uuSays("ii "), "rc "+kernel, "un |linux-image-6.12.100+deb13-cloud-arm64\n"), wire.HealthOK, none, ""},
		// With the hook or without: after a reboot, too, nothing else
		// names it.
		{"unfinished, with no hook", both(kernelIn("iU "), noHook), wire.HealthCouldNotTell, "a reboot may wait: dpkg has not finished 1 package (linux-image-6.12.121+deb13-cloud-arm64)", doAudit},
		{"unfinished, with the hook edited", both(kernelIn("iF "), func(f *fake) { f.files[hookPath].Data = []byte("#!/bin/sh\n") }), wire.HealthCouldNotTell,
			"a reboot may wait: dpkg has not finished 1 package (linux-image-6.12.121+deb13-cloud-arm64)", doAudit},
		// The unfinished install is the cause, and named, though its
		// kernel's files changed after the boot too.
		{"unfinished, and a kernel after the boot", both(kernelIn("iF "), kernelAfter), wire.HealthCouldNotTell,
			"a reboot may wait: dpkg has not finished 1 package (linux-image-6.12.121+deb13-cloud-arm64)", doAudit},
		{"unfinished, a kernel after the boot, and the hook edited", both(kernelIn("iF "), kernelAfter, func(f *fake) { f.files[hookPath].Data = []byte("#!/bin/sh\n") }),
			wire.HealthCouldNotTell, "a reboot may wait: dpkg has not finished 1 package (linux-image-6.12.121+deb13-cloud-arm64)", doAudit},
		{"unfinished, a kernel after the boot, with no hook", both(kernelIn("iU "), kernelAfter, noHook), wire.HealthCouldNotTell, "a reboot may wait: dpkg has not finished 1 package (linux-image-6.12.121+deb13-cloud-arm64)", doAudit},
		// dpkg killed between the kernel's files and its file list: not
		// "not unpacked since", but unfinished.
		{"killed in its unpacking, the files after the boot, the list before, with no hook", both(kernelIn("iHR"), kernelAfter, unpackedAt(boot.Add(-time.Hour)), noHook),
			wire.HealthCouldNotTell, "a reboot may wait: dpkg has not finished 1 package (linux-image-6.12.121+deb13-cloud-arm64)", doAudit},

		// A reboot brings up the boot loader's choice: by default the
		// kernel of the latest package, by dpkg's order.
		{"booted an older kernel than one installed", laterKernel, wire.HealthCouldNotTell,
			"a reboot may wait: the running kernel's package, 6.12.118+deb13-cloud-arm64 (6.12.118-1), is not above that of 6.12.121+deb13-cloud-arm64 (6.12.121-1)", doKernels},
		{"booted an older kernel than one installed, with no hook", both(laterKernel, noHook), wire.HealthFact, "none of the 2 kernels changed after the boot", ""},
		{"an older kernel beside the running one", func(f *fake) {
			changed(f, "6.12.117+deb13-cloud-arm64", boot.Add(-time.Hour))
			f.kernelVersions = map[string]string{"6.12.117+deb13-cloud-arm64": "6.12.117-1", "6.12.118+deb13-cloud-arm64": "6.12.118-1"}
		}, wire.HealthOK, "in /lib/modules none of the 2 kernels changed since", ""},
		// dpkg ranks two flavours of a version equal; GRUB orders them by
		// name, and either may be its default.
		{"another flavour of the same version", func(f *fake) {
			changed(f, "6.12.118+deb13-rt-arm64", boot.Add(-time.Hour))
			f.kernelVersions = map[string]string{"6.12.118+deb13-rt-arm64": "6.12.118-1"}
		}, wire.HealthCouldNotTell, "a reboot may wait: the running kernel's package, 6.12.118+deb13-cloud-arm64 (6.12.118-1), is not above that of 6.12.118+deb13-rt-arm64 (6.12.118-1)", doKernels},
		// dpkg-query -S names a package of a foreign architecture with it.
		{"a kernel of another architecture", func(f *fake) {
			changed(f, "6.12.118+deb13-armmp", boot.Add(-time.Hour))
			f.kernelVersions = map[string]string{"6.12.118+deb13-armmp": "6.12.117-1"}
			f.runs[ownersArgs] = "linux-image-6.12.118+deb13-cloud-arm64: /usr/lib/modules/6.12.118+deb13-cloud-arm64/modules.order\n" +
				"linux-image-6.12.118+deb13-armmp:armhf: /usr/lib/modules/6.12.118+deb13-armmp/modules.order\n"
		}, wire.HealthOK, "none of the 2 kernels", ""},
		{"the running kernel not in /lib/modules", func(f *fake) { f.files["proc/sys/kernel/osrelease"].Data = []byte("6.12.0-host\n") }, wire.HealthCouldNotTell,
			"a reboot may wait: the running kernel, 6.12.0-host, is not in /lib/modules", doKernels},
		{"a kernel no package holds", func(f *fake) {
			changed(f, "6.12.121-custom", boot.Add(-time.Hour))
			f.runs[ownersArgs] = "linux-image-6.12.118+deb13-cloud-arm64: /usr/lib/modules/6.12.118+deb13-cloud-arm64/modules.order\n"
		}, wire.HealthCouldNotTell, "a reboot may wait: no package holds 6.12.121-custom's modules.order, so its version is not known", doKernels},
		{"dpkg-query -S exited 2", func(f *fake) { f.errs[ownersArgs] = exitCode(2) }, wire.HealthCouldNotTell,
			"could not read the kernels' packages: exit status 2", journalDo},
		{"no package holds a kernel", func(f *fake) { f.errs[ownersArgs] = exitCode(1) }, wire.HealthCouldNotTell,
			"no package holds 6.12.118+deb13-cloud-arm64's modules.order", doKernels},
		// Debian 12's packages list /lib, Debian 13's /usr/lib; a debug
		// package's copy, a diversion and a path held by two are not a
		// kernel's package.
		{"the owners as dpkg-query prints them", func(f *fake) {
			laterKernel(f)
			f.runs[ownersArgs] = "linux-image-6.12.118+deb13-cloud-arm64: /lib/modules/6.12.118+deb13-cloud-arm64/modules.order\n" +
				"linux-image-6.12.121+deb13-cloud-arm64: /usr/lib/modules/6.12.121+deb13-cloud-arm64/modules.order\n" +
				"linux-image-6.12.121+deb13-cloud-arm64-dbg: /usr/lib/debug/lib/modules/6.12.121+deb13-cloud-arm64/modules.order\n" +
				"diversion by x from: /usr/lib/modules/6.12.118+deb13-cloud-arm64/modules.order\n" +
				"a, b: /usr/lib/modules/6.12.121+deb13-cloud-arm64/modules.order\n"
		}, wire.HealthCouldNotTell, "is not above that of 6.12.121+deb13-cloud-arm64 (6.12.121-1)", doKernels},
		{"dpkg-query -S failed", func(f *fake) { f.errs[ownersArgs] = errors.New("signal: killed") }, wire.HealthCouldNotTell,
			"could not read the kernels' packages: signal: killed", journalDo},
		{"the running kernel unread", func(f *fake) { f.h.root = failing{f.files, "proc/sys/kernel/osrelease"} }, wire.HealthCouldNotTell,
			"could not read /proc/sys/kernel/osrelease", journalDo},
		{"a reboot scheduled", func(f *fake) {
			f.files["run/systemd/shutdown/scheduled"] = &fstest.MapFile{Data: []byte("USEC=1797150000000000\nWARN_WALL=1\nMODE=reboot\n")}
		}, wire.HealthOK, none + "; reboot scheduled for 2026-12-13 08:20 UTC", ""},
		{"a reboot scheduled, with no hook", func(f *fake) {
			noHook(f)
			f.files["run/systemd/shutdown/scheduled"] = &fstest.MapFile{Data: []byte("USEC=1797150000000000\nMODE=reboot\n")}
		}, wire.HealthFact, "reboot scheduled for 2026-12-13 08:20 UTC; nothing for run-parts at /etc/kernel/postinst.d/unattended-upgrades; " + unchanged, ""},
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
		{"agreeing within the margin", boot.Add(-bootMargin), boot.Add(time.Second), wire.HealthLook, "6.12.121+deb13-cloud-arm64"},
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
	// Nor with dpkg unpacking none of their packages since, or no package
	// holding them: the cause first again.
	f.unpacked = map[string]time.Time{}
	for _, k := range []string{"121", "122", "123"} {
		f.unpacked["6.12."+k+"+deb13-cloud-amd64"] = boot
	}
	if r := f.h.reboot(context.Background()); r.state != wire.HealthCouldNotTell || !strings.HasPrefix(r.says, "poweroff scheduled") || strings.Index(r.says, "in /lib/modules, ") > 180 {
		t.Errorf("%d characters: %q", len([]rune(r.says)), r.says)
	}
	f.errs[ownersArgs] = exitCode(1)
	if r := f.h.reboot(context.Background()); r.state != wire.HealthCouldNotTell || !strings.HasPrefix(r.says, "poweroff scheduled") || strings.Index(r.says, "changed after the boot at 2026-12-06 13:00 UTC: ") > 160 {
		t.Errorf("%d characters: %q", len([]rune(r.says)), r.says)
	}
	delete(f.errs, ownersArgs)
	f.unpacked = nil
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

// TestRebootUnpackedWithinFitsTheCap: without the hook, a package
// unpacked within a clock step says its cause, then the kernel, within
// the cut with the longest mode; with three kernels the names are cut,
// the cause is not.
func TestRebootUnpackedWithinFitsTheCap(t *testing.T) {
	paused := boot.Add(-400 * 24 * time.Hour)
	for _, kernels := range [][]string{{"6.12.121+deb13-powerpc64le-64k"}, {"6.12.121+deb13-cloud-amd64", "6.12.122+deb13-cloud-amd64", "6.12.123+deb13-cloud-amd64"}} {
		f := newFake(t)
		delete(f.files, hookPath)
		f.sys.booted = &paused
		f.files["run/systemd/shutdown/scheduled"] = &fstest.MapFile{Data: []byte("USEC=1797150000000000\nMODE=abcdefghijklmnop\n")}
		f.unpacked = map[string]time.Time{}
		for _, k := range kernels {
			f.files["lib/modules/"+k+"/modules.order"] = &fstest.MapFile{ModTime: boot.Add(time.Hour)}
			f.unpacked[k] = boot.Add(-time.Hour)
		}
		r := f.h.reboot(context.Background())
		fits := strings.HasPrefix(r.says, "abcdefghijklmnop scheduled") && strings.Index(r.says, "; unpacked within that: ") < 170
		if len(kernels) == 1 {
			fits = fits && len([]rune(r.says)) <= 200 && strings.HasSuffix(r.says, kernels[0])
		}
		if r.state != wire.HealthCouldNotTell || !fits {
			t.Errorf("%d characters: %q", len([]rune(r.says)), r.says)
		}
	}
}

// TestRebootOkFitsTheCap: the ok, whose schedule comes last, and the
// facts say it all within the client's 200 characters, with a hundred
// kernels and the longest mode; a could not tell naming packages says its cause before the
// cut.
func TestRebootOkFitsTheCap(t *testing.T) {
	// soft-reboot is systemd's longest mode; the row takes a word of up
	// to 16.
	for _, mode := range []string{"poweroff", "soft-reboot", "abcdefghijklmnop"} {
		testRebootOkFitsTheCap(t, mode)
	}
}

func testRebootOkFitsTheCap(t *testing.T, mode string) {
	schedule := &fstest.MapFile{Data: []byte("USEC=1797150000000000\nMODE=" + mode + "\n")}
	for _, c := range []struct {
		name  string
		set   func(f *fake)
		state string
		ends  string
	}{
		{"ok", func(*fake) {}, wire.HealthOK, "; " + mode + " scheduled for 2026-12-13 08:20 UTC"},
		{"no record of the hook", func(f *fake) { f.runs[packagesArgs] = dpkgSays("ii |openssl") }, wire.HealthFact, "changed after the boot at 2026-12-06 13:00 UTC"},
		{"the hook edited", func(f *fake) { f.files[hookPath].Data = []byte("#!/bin/sh\n") }, wire.HealthFact, "changed after the boot at 2026-12-06 13:00 UTC"},
		{"no hook", func(f *fake) { delete(f.files, hookPath) }, wire.HealthFact, "changed after the boot at 2026-12-06 13:00 UTC"},
		{"two kernels not below the running one", func(f *fake) {
			f.files["lib/modules/6.12.121+deb13-arm64-16k/modules.order"] = &fstest.MapFile{ModTime: boot.Add(-time.Hour)}
			f.files["lib/modules/6.12.121+deb13-cloud-arm64/modules.order"] = &fstest.MapFile{ModTime: boot.Add(-time.Hour)}
			f.kernelVersions = map[string]string{"6.12.121+deb13-arm64-16k": "6.12.121-1", "6.12.121+deb13-cloud-arm64": "6.12.121-1"}
		}, wire.HealthCouldNotTell, "is not above that of "},
		{"two unfinished", func(f *fake) {
			f.runs[packagesArgs] = dpkgSays(uuSays("ii "), "iF |linux-image-6.12.121+deb13-cloud-amd64", "iU |linux-image-6.12.121+deb13-cloud-amd64-dbg")
		}, wire.HealthCouldNotTell, "dpkg has not finished 2 packages ("},
	} {
		f := newFake(t)
		f.files["run/systemd/shutdown/scheduled"] = schedule
		for i := range 100 {
			f.files[fmt.Sprintf("lib/modules/6.12.%d+deb13-cloud-amd64/modules.order", 100+i)] = &fstest.MapFile{ModTime: boot.Add(-time.Hour)}
		}
		c.set(f)
		r := f.h.reboot(t.Context())
		fits := len([]rune(r.says)) <= 200 && strings.HasSuffix(r.says, c.ends)
		if c.state == wire.HealthCouldNotTell {
			fits = strings.HasPrefix(r.says, mode+" scheduled") && strings.Index(r.says, c.ends) < 200-len(c.ends)
		}
		if r.state != c.state || !fits {
			t.Errorf("%s, %s: %s, %d characters: %q", c.name, mode, r.state, len([]rune(r.says)), r.says)
		}
	}
}
