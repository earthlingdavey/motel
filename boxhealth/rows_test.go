package boxhealth

import (
	"context"
	"errors"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/smallhoursorg/motel/liveswap/wire"
)

var now = time.Date(2026, 12, 12, 13, 0, 0, 0, time.UTC)

// fakeSystem is the system manager as a test sets it.
type fakeSystem struct {
	failed    []string
	failedErr error
	dialErr   error
}

type fakeConn struct{ f *fakeSystem }

func (c fakeConn) failed(context.Context) ([]string, error) { return c.f.failed, c.f.failedErr }
func (c fakeConn) close()                                   {}

// fake is a box whose every read is good: no reboot waits, moteld runs
// the release installed, the clock is synchronised, no unit failed.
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

func newFake(t *testing.T) *fake {
	t.Helper()
	core, logs := observer.New(zap.InfoLevel)
	f := &fake{
		files: fstest.MapFS{
			"lib/modules/6.12.118+deb13-cloud-arm64/modules.dep": {},
		},
		sys:  &fakeSystem{},
		runs: map[string]string{moteldStatus: "ii  0.9.0", clockSynced: "yes\n"},
		errs: map[string]error{},
		logs: logs,
	}
	f.h = &host{
		now:  func() time.Time { return now },
		root: f.files,
		run: func(_ context.Context, _ time.Duration, name string, args ...string) ([]byte, error) {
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
		kernel:     func() (string, error) { return "6.12.118+deb13-cloud-arm64", nil },
		release:    "v0.9.0",
		logger:     func() *zap.Logger { return zap.New(core) },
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
	const none = "none waits; kernel 6.12.118+deb13-cloud-arm64 runs, and none in /lib/modules sorts after it"
	for _, c := range []struct {
		name  string
		set   func(f *fake)
		state string
		says  string
	}{
		{"none", func(*fake) {}, wire.HealthOK, none},
		{"asked for", func(f *fake) {
			f.files["run/reboot-required"] = &fstest.MapFile{ModTime: now.Add(-50 * time.Hour)}
			f.files["run/reboot-required.pkgs"] = &fstest.MapFile{Data: []byte("libc6\nlibc6\nsystemd\n")}
		}, wire.HealthLook, "a reboot waits: /run/reboot-required, last written 2026-12-10 11:00 UTC, names 2 packages (libc6, systemd)"},
		{"asked for, no list", func(f *fake) {
			f.files["run/reboot-required"] = &fstest.MapFile{ModTime: now.Add(-time.Hour)}
		}, wire.HealthLook, "a reboot waits: /run/reboot-required, last written 2026-12-12 12:00 UTC"},
		{"a newer kernel", func(f *fake) {
			f.files["lib/modules/6.12.121+deb13-cloud-arm64/modules.dep"] = &fstest.MapFile{}
		}, wire.HealthLook, "a reboot waits: kernel 6.12.121+deb13-cloud-arm64 is installed, 6.12.118+deb13-cloud-arm64 runs"},
		{"an older kernel, and a removed one's leftovers", func(f *fake) {
			f.files["lib/modules/6.12.100+deb13-cloud-arm64/modules.dep"] = &fstest.MapFile{}
			f.files["lib/modules/6.12.122+deb13-cloud-arm64/updates/dkms/x.ko"] = &fstest.MapFile{}
		}, wire.HealthOK, none},
		// With no kernel to compare, the row does not say none waits.
		{"no kernel in /lib/modules", func(f *fake) {
			delete(f.files, "lib/modules/6.12.118+deb13-cloud-arm64/modules.dep")
		}, wire.HealthCouldNotTell, "kernel 6.12.118+deb13-cloud-arm64 runs, and /lib/modules holds no kernel to compare it with"},
		{"asked for, no kernel in /lib/modules", func(f *fake) {
			delete(f.files, "lib/modules/6.12.118+deb13-cloud-arm64/modules.dep")
			f.files["run/reboot-required"] = &fstest.MapFile{ModTime: now.Add(-time.Hour)}
		}, wire.HealthLook, "a reboot waits: /run/reboot-required, last written 2026-12-12 12:00 UTC"},
		{"a reboot scheduled", func(f *fake) {
			f.files["run/systemd/shutdown/scheduled"] = &fstest.MapFile{Data: []byte("USEC=1797150000000000\nWARN_WALL=1\nMODE=reboot\n")}
		}, wire.HealthOK, none + "; a reboot is scheduled for 2026-12-13 08:20 UTC"},
		{"waiting, and scheduled", func(f *fake) {
			f.files["run/reboot-required"] = &fstest.MapFile{ModTime: now.Add(-time.Hour)}
			f.files["run/systemd/shutdown/scheduled"] = &fstest.MapFile{Data: []byte("USEC=1797150000000000\nMODE=reboot\n")}
		}, wire.HealthLook, "a reboot is scheduled for 2026-12-13 08:20 UTC; a reboot waits: /run/reboot-required, last written 2026-12-12 12:00 UTC"},
		{"a mode no word", func(f *fake) {
			f.files["run/systemd/shutdown/scheduled"] = &fstest.MapFile{Data: []byte("USEC=1797150000000000\nMODE=\x1b[2J\n")}
		}, wire.HealthOK, "a shutdown is scheduled"},
		{"the kernel unread", func(f *fake) { f.h.kernel = func() (string, error) { return "", errors.New("uname") } }, wire.HealthCouldNotTell, "could not read the running kernel: uname"},
		{"/run unreadable", func(f *fake) { f.h.root = failing{f.files, "run/reboot-required"} }, wire.HealthCouldNotTell, "could not read /run/reboot-required: open run/reboot-required: permission denied"},
		{"the schedule unreadable", func(f *fake) { f.h.root = failing{f.files, "run/systemd/shutdown/scheduled"} }, wire.HealthCouldNotTell, "could not read /run/systemd/shutdown/scheduled"},
		{"/lib/modules unreadable", func(f *fake) { f.h.root = failing{f.files, "lib/modules"} }, wire.HealthCouldNotTell, "could not read /lib/modules: open lib/modules: permission denied"},
	} {
		f := newFake(t)
		c.set(f)
		want(t, c.name, f.h.reboot(), c.state, c.says)
	}
}

// TestRebootFitsTheCap: the client cuts a row's sentence at 200
// characters; a box with everything to say, on amd64's longer names,
// says it within them, the schedule first.
func TestRebootFitsTheCap(t *testing.T) {
	f := newFake(t)
	f.h.kernel = func() (string, error) { return "6.12.118+deb13-cloud-amd64", nil }
	f.files["lib/modules/6.12.118+deb13-cloud-amd64/modules.dep"] = &fstest.MapFile{}
	f.files["lib/modules/6.12.121+deb13-cloud-amd64/modules.dep"] = &fstest.MapFile{}
	f.files["run/reboot-required"] = &fstest.MapFile{ModTime: now.Add(-time.Hour)}
	f.files["run/reboot-required.pkgs"] = &fstest.MapFile{Data: []byte("linux-image-6.12.121+deb13-cloud-amd64\ndbus\n")}
	f.files["run/systemd/shutdown/scheduled"] = &fstest.MapFile{Data: []byte("USEC=1797150000000000\nMODE=reboot\n")}
	r := f.h.reboot()
	if r.state != wire.HealthLook || len([]rune(r.says)) > 200 || !strings.HasPrefix(r.says, "a reboot is scheduled") {
		t.Errorf("%d characters: %q", len([]rune(r.says)), r.says)
	}
}

// TestNewerKernel: the kernel that sorts last, as dpkg orders versions,
// whatever the shape of the names; a running kernel newer than every
// one installed is no reboot.
func TestNewerKernel(t *testing.T) {
	for _, c := range []struct {
		running   string
		installed []string
		want      string
	}{
		{"6.12.118+deb13-cloud-arm64", []string{"6.12.121+deb13-cloud-arm64", "6.12.100+deb13-cloud-arm64"}, "6.12.121+deb13-cloud-arm64"},
		// Debian 13's second upload of one upstream release.
		{"6.12.115+deb13-arm64", []string{"6.12.115+deb13.1-arm64"}, "6.12.115+deb13.1-arm64"},
		{"6.12.74+deb13-arm64", []string{"6.12.74+deb13+1-arm64"}, "6.12.74+deb13+1-arm64"},
		{"6.1.0-28-amd64", []string{"6.1.0-29-amd64"}, "6.1.0-29-amd64"},
		{"6.14.0-24-generic", []string{"6.14.0-27-generic"}, "6.14.0-27-generic"},
		{"6.8.0-45-generic-64k", []string{"6.8.0-47-generic-64k"}, "6.8.0-47-generic-64k"},
		{"6.16+deb14-amd64", []string{"6.16.3+deb14-amd64"}, "6.16.3+deb14-amd64"},
		{"6.13-rc7-amd64", []string{"6.14.0-1-amd64"}, "6.14.0-1-amd64"},
		{"6.12.38+deb13-amd64", []string{"6.13-amd64"}, "6.13-amd64"},
		{"6.16.3+deb14-amd64", []string{"6.16+deb14-amd64", "6.15.9+deb14-amd64"}, ""},
		{"my-own-kernel", []string{"extramodules"}, ""},
	} {
		f := newFake(t)
		delete(f.files, "lib/modules/6.12.118+deb13-cloud-arm64/modules.dep")
		for _, k := range append(c.installed, c.running) {
			f.files["lib/modules/"+k+"/modules.dep"] = &fstest.MapFile{}
		}
		got, kernels, err := f.h.newerKernel(c.running)
		if err != nil || got != c.want || kernels != len(c.installed)+1 {
			t.Errorf("%s: %q of %d %v, want %q", c.running, got, kernels, err, c.want)
		}
	}
}

// TestVersionCompare: dpkg --compare-versions's order.
func TestVersionCompare(t *testing.T) {
	for _, c := range [][2]string{
		{"1.0~rc1", "1.0"}, {"1.0", "1.0+b1"}, {"1.0", "1.0.1"}, {"1.0", "1.0a"},
		{"1.0-1", "1.0.1"}, {"1.9", "1.10"}, {"1.01", "1.2"}, {"6.16+deb14", "6.16.3+deb14"},
		{"6.12.74+deb13-arm64", "6.12.74+deb13+1-arm64"}, {"1.0-1", "1.0-2"},
	} {
		if versionCompare(c[0], c[1]) >= 0 || versionCompare(c[1], c[0]) <= 0 {
			t.Errorf("%s is not before %s", c[0], c[1])
		}
	}
	if versionCompare("1.002", "1.2") != 0 {
		t.Error("1.002 and 1.2 differ")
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
		{"many", []string{"a1", "a2", "a3", "a4", "a5", "a6", "a7"}, nil, nil, nil, wire.HealthLook, "a5 and 2 more", "systemctl --failed"},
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
