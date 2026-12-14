package boxhealth

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"time"

	sddbus "github.com/coreos/go-systemd/v22/dbus"
	godbus "github.com/godbus/dbus/v5"
)

// probeTimeout is the unit's TimeoutStartSec: past apt's own bounds
// under the probe's options (a silent server 20 s, two connects of 10 s
// and no retry; a resolver that does not answer 4 s), so apt names its
// own failure. apt bounds no server that keeps sending: this does. It
// leaves half the row's minute to its other reads.
const probeTimeout = 30 * time.Second

// probeScript is the unit's: apt-get --print-uris update, apt's own
// list of the releases the box's sources ask for, then apt-get update
// over the same sources, with no other host configuration read, into
// lists in the unit's private /tmp, new and empty for each probe; then
// the answer framed on stdout (framed). APT_CONFIG is read before the
// host's apt.conf.d, so only there can Dir::Etc::Main and Parts point
// away from it, and no hook of the host's runs. Error-Mode any makes a
// fetch or verification that fails exit 100, as it otherwise does not.
// A release's Suite moves at each Debian release; the probe reads Date,
// Codename and Suite. With sources apt cannot all read, nothing is
// fetched. $1 is the host's proxy lines, as apt-config dumps them.
const probeScript = `set -u
umask 077
L=/tmp/lists
mkdir -p /tmp/apt.conf.d "$L/partial" /tmp/cache || exit 1
cat > /tmp/apt.conf <<EOC || exit 1
Dir::Etc::Main "/dev/null";
Dir::Etc::Parts "/tmp/apt.conf.d";
Dir::Etc::SourceList "/etc/apt/sources.list";
Dir::Etc::SourceParts "/etc/apt/sources.list.d";
Dir::State::Lists "$L";
Dir::Cache "/tmp/cache";
Dir::Cache::pkgcache "";
Dir::Cache::srcpkgcache "";
#clear Acquire::IndexTargets;
APT::Update::Error-Mode "any";
Acquire::AllowReleaseInfoChange "true";
Acquire::http::Timeout "10";
Acquire::https::Timeout "10";
Acquire::Retries "0";
EOC
printf '%s\n' "$1" > /tmp/apt.conf.d/50host-proxy.conf || exit 1
export APT_CONFIG=/tmp/apt.conf RES_OPTIONS='timeout:2 attempts:1'
/usr/bin/apt-get --print-uris update >/tmp/uris 2>/tmp/uriserr
p=$?
: >/tmp/stdout; : >/tmp/stderr; u=0
if [ $p = 0 ] && [ ! -s /tmp/uriserr ]; then
	/usr/bin/apt-get update >/tmp/stdout 2>/tmp/stderr
	u=$?
fi
echo "exit $u $p"
for f in /tmp/uris /tmp/uriserr /tmp/stdout /tmp/stderr "$L"/*Release; do
	[ -f "$f" ] || continue
	case $f in "$L"/*) head -c 8192 "$f" > /tmp/frame ;; *) cp "$f" /tmp/frame ;; esac
	echo "file ${f##*/} $(stat -c %s /tmp/frame)"
	cat /tmp/frame
done
`

// probeRun is what the probe's unit gave: its job's result, and its
// stdout and stderr.
type probeRun struct {
	job         string
	out, errOut []byte
}

// unitStarter is the motel user's manager, as the probe uses it.
type unitStarter interface {
	StartTransientUnitContext(ctx context.Context, name, mode string, props []sddbus.Property, ch chan<- string) (int, error)
}

// startProbe runs the probe on the motel user's manager, over its
// private socket. liveswap's connection to it cannot pass the pipes:
// godbus negotiates file descriptors only on its own unix transport.
func startProbe(ctx context.Context, proxy string) (probeRun, error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout+10*time.Second)
	defer cancel()
	dir := cmp.Or(os.Getenv("XDG_RUNTIME_DIR"), "/run/user/"+strconv.Itoa(os.Getuid()))
	m, err := sddbus.NewConnection(func() (*godbus.Conn, error) {
		c, err := godbus.Dial("unix:path="+filepath.Join(dir, "systemd", "private"), godbus.WithContext(ctx))
		if err != nil {
			return nil, err
		}
		if err := c.Auth([]godbus.Auth{godbus.AuthExternal(strconv.Itoa(os.Getuid()))}); err != nil {
			_ = c.Close()
			return nil, err
		}
		return c, nil
	})
	if err != nil {
		return probeRun{}, err
	}
	defer m.Close()
	return runProbe(ctx, m, proxy)
}

// runProbe starts the probe's unit with the write ends of two pipes as
// its stdout and stderr, and reads them to their end, each to its
// bound, then the job's result. Its children see nothing of moteld's:
// what the unit can reach is its properties.
func runProbe(ctx context.Context, m unitStarter, proxy string) (probeRun, error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout+10*time.Second)
	defer cancel()
	var run probeRun
	var pipes [2][2]*os.File
	for i := range pipes {
		r, w, err := os.Pipe()
		if err != nil {
			return run, err
		}
		defer r.Close() //nolint:errcheck // a pipe's end
		defer w.Close() //nolint:errcheck // a pipe's end, closed early when the start is sent
		pipes[i] = [2]*os.File{r, w}
	}
	nonce := make([]byte, 8)
	_, _ = rand.Read(nonce)
	ch := make(chan string, 1)
	_, err := m.StartTransientUnitContext(ctx, "motel-aptprobe_"+hex.EncodeToString(nonce)+".service", "fail",
		probeProperties(proxy, fdOf(pipes[0][1]), fdOf(pipes[1][1])), ch)
	// The manager holds its own: with these open the pipes never end.
	_ = pipes[0][1].Close()
	_ = pipes[1][1].Close()
	if err != nil {
		return run, err
	}
	deadline, _ := ctx.Deadline()
	read := func(r *os.File, max int) ([]byte, error) {
		if err := r.SetReadDeadline(deadline); err != nil {
			return nil, err
		}
		b, err := io.ReadAll(io.LimitReader(r, int64(max)+1))
		switch {
		case err != nil:
			return nil, fmt.Errorf("the probe's output did not end: %w", err)
		case len(b) > max:
			return nil, fmt.Errorf("the probe wrote more than %d bytes", max)
		}
		return b, nil
	}
	var errOutErr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		run.errOut, errOutErr = read(pipes[1][0], 4<<10)
	}()
	run.out, err = read(pipes[0][0], answerMax)
	if err != nil {
		// Its end makes the unit's write fail, and the read beside it end.
		_ = pipes[0][0].Close()
		_ = pipes[1][0].Close()
		<-done
		return run, err
	}
	<-done
	if errOutErr != nil {
		return run, errOutErr
	}
	select {
	case run.job = <-ch:
		return run, nil
	case <-ctx.Done():
		return run, fmt.Errorf("the probe's unit gave no result: %w", ctx.Err())
	}
}

func fdOf(f *os.File) godbus.UnixFD {
	return godbus.UnixFD(f.Fd()) //nolint:gosec // a descriptor os.Pipe just opened
}

// probeProperties are the probe unit's. Its view is a read-only tmpfs
// with what apt needs named back in, as liveswap's apps' (sandbox.go
// there): nothing of motel's, no socket and no host list. It has no
// AF_UNIX, so no bus, manager or journal even were one named. It may
// open any IPv4 or IPv6 connection the host can, write its own /tmp,
// which goes with the unit, and lie in its answer. On the user manager
// CapabilityBoundingSet= needs PrivateUsers=, ProtectProc= and
// ProcSubset= need PrivatePIDs=, and RuntimeMaxSec= and IPAddressDeny=
// do nothing (measured, systemd 257).
func probeProperties(proxy string, stdout, stderr godbus.UnixFD) []sddbus.Property {
	type (
		bindMount struct {
			Source, Destination string
			IgnoreENOENT        bool
			Flags               uint64
		}
		tmpfsMount struct{ Path, Options string }
		allowList  struct {
			AllowList bool
			Names     []string
		}
		execCommandEx struct {
			Path  string
			Args  []string
			Flags []string
		}
	)
	var view []bindMount
	for _, p := range []string{"/usr", "/bin", "/sbin", "/lib", "/lib64", "/etc/apt", "/etc/ssl/certs", "/etc/ca-certificates",
		"/etc/resolv.conf", "/etc/hosts", "/etc/nsswitch.conf", "/etc/passwd", "/etc/group", "/etc/ld.so.cache",
		"/etc/ld.so.conf", "/etc/ld.so.conf.d", "/etc/gai.conf", "/etc/host.conf",
		// sqv's policy, so the probe takes and refuses what the host's apt does
		"/etc/crypto-policies", "/var/lib/crypto-config"} {
		view = append(view, bindMount{p, p, true, 0x4000})
	}
	usec := func(d time.Duration) uint64 { return uint64(d / time.Microsecond) } //nolint:gosec // the constants below
	v := godbus.MakeVariant
	return []sddbus.Property{
		sddbus.PropDescription("motel's security mirror probe"),
		sddbus.PropType("oneshot"),
		// no-env-expand: the manager would put its environment into ${f##*/}.
		{Name: "ExecStartEx", Value: v([]execCommandEx{{"/bin/sh", []string{"/bin/sh", "-c", probeScript, "motel-apt-probe", proxy}, []string{"no-env-expand"}}})},
		{Name: "WorkingDirectory", Value: v("/")},
		{Name: "Environment", Value: v([]string{"LC_ALL=C", "PATH=/usr/bin:/bin"})},
		{Name: "UnsetEnvironment", Value: v([]string{"XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS", "GPG_AGENT_INFO"})},
		{Name: "StandardInput", Value: v("null")},
		{Name: "StandardOutputFileDescriptor", Value: v(stdout)},
		{Name: "StandardErrorFileDescriptor", Value: v(stderr)},
		{Name: "TimeoutStartUSec", Value: v(usec(probeTimeout))},
		{Name: "TimeoutStopUSec", Value: v(usec(5 * time.Second))},
		{Name: "CollectMode", Value: v("inactive-or-failed")},
		{Name: "KillMode", Value: v("control-group")},
		{Name: "LimitCORE", Value: v(uint64(0))},
		{Name: "LimitCORESoft", Value: v(uint64(0))},
		// A tmpfs's pages count against it: a full /tmp is an OOM kill.
		{Name: "MemoryMax", Value: v(uint64(128 << 20))},
		{Name: "MemorySwapMax", Value: v(uint64(0))},
		{Name: "TasksMax", Value: v(uint64(16))},
		{Name: "NoNewPrivileges", Value: v(true)},
		{Name: "CapabilityBoundingSet", Value: v(uint64(0))},
		{Name: "AmbientCapabilities", Value: v(uint64(0))},
		{Name: "PrivateUsers", Value: v(true)},
		// disconnected: true would make /tmp and /var/tmp directories on
		// the host's disk, outside MemoryMax= (measured, systemd 257).
		{Name: "PrivateTmpEx", Value: v("disconnected")},
		{Name: "PrivateDevices", Value: v(true)},
		{Name: "PrivateIPC", Value: v(true)},
		{Name: "ProtectHostname", Value: v(true)},
		{Name: "ProtectClock", Value: v(true)},
		{Name: "ProtectControlGroups", Value: v(true)},
		{Name: "ProtectKernelTunables", Value: v(true)},
		{Name: "ProtectKernelModules", Value: v(true)},
		{Name: "ProtectKernelLogs", Value: v(true)},
		{Name: "ProtectProc", Value: v("invisible")},
		{Name: "ProcSubset", Value: v("pid")},
		{Name: "RestrictNamespaces", Value: v(uint64(0))},
		{Name: "RestrictRealtime", Value: v(true)},
		{Name: "RestrictSUIDSGID", Value: v(true)},
		{Name: "LockPersonality", Value: v(true)},
		{Name: "MemoryDenyWriteExecute", Value: v(true)},
		{Name: "RestrictAddressFamilies", Value: v(allowList{true, []string{"AF_INET", "AF_INET6"}})},
		{Name: "SystemCallFilter", Value: v(allowList{true, []string{"@system-service"}})},
		{Name: "SystemCallFilter", Value: v(allowList{false, []string{"io_uring_setup"}})},
		{Name: "SystemCallErrorNumber", Value: v(int32(1))},
		{Name: "SystemCallArchitectures", Value: v([]string{"native"})},
		// PrivateDevices= binds the host's /dev/shm, which every process
		// of the motel user shares.
		{Name: "TemporaryFileSystem", Value: v([]tmpfsMount{{"/", "ro"}, {"/dev/shm", "ro"}})},
		{Name: "BindReadOnlyPaths", Value: v(view)},
		{Name: "PrivatePIDs", Value: v("yes")},
	}
}
