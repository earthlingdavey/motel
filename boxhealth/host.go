package boxhealth

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	sddbus "github.com/coreos/go-systemd/v22/dbus"
	"go.uber.org/zap"
)

// host is what the reader reads, each read a seam the tests fake.
type host struct {
	now func() time.Time
	// root is the host's file system at "/".
	root fs.FS
	// run runs a fixed program, by absolute path, with LC_ALL=C and its
	// own timeout; it returns stdout, and on failure an error holding
	// the program's last line of stderr.
	run func(ctx context.Context, timeout time.Duration, name string, args ...string) ([]byte, error)
	// update runs the mirror probe's apt-get update as run does, with
	// env added, and gives its stdout and stderr whatever its exit.
	update func(ctx context.Context, timeout time.Duration, env []string, name string, args ...string) (stdout, stderr []byte, err error)
	// probeDir is the mirror probe's own apt directory.
	probeDir string
	// systemd is the system manager.
	systemd func(ctx context.Context) (systemManager, error)
	// appsFailed are the apps' manager's failed units
	// (liveswap.FailedAppUnits).
	appsFailed func(ctx context.Context) ([]string, error)
	// changed is when a host file, by its absolute path, last changed:
	// its ctime, which a package's unpacking sets and a later touch of
	// its mtime does not hide.
	changed func(name string) (time.Time, error)
	// release is the running moteld's.
	release string
	logger  func() *zap.Logger
}

// systemManager is what the reader asks of systemd: the failed units,
// the boot's wall-clock time as PID 1 took it (zero when unset), and a
// timer's state.
type systemManager interface {
	failed(ctx context.Context) ([]string, error)
	bootTime(ctx context.Context) (time.Time, error)
	timer(ctx context.Context, name string) (timerState, error)
	close()
}

// timerState is a timer's SubState, and when it last fired and fires
// next, each zero when it has not or will not: while it runs, systemd
// gives no next firing (measured). unit is what it starts, and load
// that unit's LoadState: masked, a timer still waits (measured).
type timerState struct {
	state, unit, load string
	fired, next       time.Time
}

// The fixed programs the reader runs.
const (
	aptConfig   = "/usr/bin/apt-config"
	aptGet      = "/usr/bin/apt-get"
	aptHelper   = "/usr/lib/apt/apt-helper"
	dpkg        = "/usr/bin/dpkg"
	dpkgQuery   = "/usr/bin/dpkg-query"
	timedatectl = "/usr/bin/timedatectl"
)

func (h *host) log() *zap.Logger {
	if h.logger == nil {
		return zap.NewNop()
	}
	return h.logger()
}

// SetLogger is where the reader writes its journal lines: each read
// that could not tell, with why. It is asked at each line, so a
// reload's logging is followed.
func (r *Reader) SetLogger(l func() *zap.Logger) { r.h.logger = l }

// SetAppsFailed is the apps' manager's failed units, which only
// liveswap can ask.
func (r *Reader) SetAppsFailed(f func(ctx context.Context) ([]string, error)) { r.h.appsFailed = f }

func realHost(release string) *host {
	return &host{
		now:      time.Now,
		root:     os.DirFS("/"),
		run:      runProgram,
		update:   runOutput,
		probeDir: probeDir,
		systemd:  dialSystem,
		changed:  changeTime,
		release:  release,
		appsFailed: func(context.Context) ([]string, error) {
			return nil, errors.New("no reader of the apps' manager is installed")
		},
	}
}

func runProgram(ctx context.Context, timeout time.Duration, name string, args ...string) ([]byte, error) {
	out, stderr, err := runOutput(ctx, timeout, nil, name, args...)
	if err != nil {
		if line := lastLine(stderr); line != "" {
			return nil, fmt.Errorf("%w: %s", err, line)
		}
		return nil, err
	}
	return out, nil
}

func runOutput(ctx context.Context, timeout time.Duration, env []string, name string, args ...string) ([]byte, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // a fixed program by absolute path, with constant arguments
	cmd.Env = append([]string{"LC_ALL=C", "PATH=/usr/bin:/bin"}, env...)
	cmd.WaitDelay = time.Second
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	err := cmd.Run()
	switch {
	case err == nil:
	case ctx.Err() != nil:
		err = fmt.Errorf("%s gave no answer in %s", name, timeout)
	default:
		err = fmt.Errorf("%s: %w", name, err)
	}
	return out.Bytes(), stderr.Bytes(), err
}

// lastLine is the last line of b that holds anything.
func lastLine(b []byte) string {
	var last string
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		if s := strings.TrimSpace(sc.Text()); s != "" {
			last = s
		}
	}
	return clip(last)
}

// clip keeps a line another program wrote to a length a row can carry.
func clip(s string) string { return cut(s, 160) }

// cut is s to most bytes, the cut marked.
func cut(s string, most int) string {
	if len(s) > most {
		return s[:most] + "…"
	}
	return s
}

type systemBus struct{ c *sddbus.Conn }

func dialSystem(ctx context.Context) (systemManager, error) {
	c, err := sddbus.NewSystemConnectionContext(ctx)
	if err != nil {
		return nil, err
	}
	return systemBus{c}, nil
}

func (s systemBus) close() { s.c.Close() }

func (s systemBus) failed(ctx context.Context) ([]string, error) {
	units, err := s.c.ListUnitsFilteredContext(ctx, []string{"failed"})
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(units))
	for _, u := range units {
		names = append(names, u.Name)
	}
	return names, nil
}

func (s systemBus) timer(ctx context.Context, name string) (timerState, error) {
	var t timerState
	sub, err := s.c.GetUnitPropertyContext(ctx, name, "SubState")
	if err != nil {
		return t, err
	}
	t.state, _ = sub.Value.Value().(string)
	props, err := s.c.GetUnitTypePropertiesContext(ctx, name, "Timer")
	if err != nil {
		return t, err
	}
	t.unit, _ = props["Unit"].(string)
	load, err := s.c.GetUnitPropertyContext(ctx, t.unit, "LoadState")
	if err != nil {
		return t, err
	}
	t.load, _ = load.Value.Value().(string)
	at := func(prop string) (time.Time, error) {
		us, ok := props[prop].(uint64)
		if !ok {
			return time.Time{}, fmt.Errorf("%s: %s is %v", name, prop, props[prop])
		}
		// 0 is never; the most a uint64 holds, infinity.
		if us == 0 || us > math.MaxInt64 {
			return time.Time{}, nil
		}
		return time.UnixMicro(int64(us)), nil
	}
	if t.fired, err = at("LastTriggerUSec"); err != nil {
		return t, err
	}
	t.next, err = at("NextElapseUSecRealtime")
	return t, err
}

func (s systemBus) bootTime(ctx context.Context) (time.Time, error) {
	v, err := s.c.GetManagerPropertyContext(ctx, "KernelTimestamp")
	if err != nil {
		return time.Time{}, err
	}
	return kernelTimestamp(v)
}

// kernelTimestamp parses the property, microseconds in GVariant's text
// ("@t 1796317661328784"); 0, unset, is the zero time.
func kernelTimestamp(v string) (time.Time, error) {
	us, err := strconv.ParseInt(strings.TrimPrefix(v, "@t "), 10, 64)
	if err != nil || us < 0 {
		return time.Time{}, fmt.Errorf("KernelTimestamp %q: not microseconds", v)
	}
	if us == 0 {
		return time.Time{}, nil
	}
	return time.UnixMicro(us), nil
}

// readFile reads a file of the host, by its absolute path.
func (h *host) readFile(name string) ([]byte, error) {
	return fs.ReadFile(h.root, strings.TrimPrefix(name, "/"))
}

func (h *host) stat(name string) (fs.FileInfo, error) {
	return fs.Stat(h.root, strings.TrimPrefix(name, "/"))
}
