package boxhealth

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.uber.org/zap"

	"github.com/smallhoursorg/motel/liveswap/wire"
)

func ok(says string) result { return result{state: wire.HealthOK, says: says} }

func look(says, do string) result { return result{state: wire.HealthLook, says: says, do: do} }

// couldNotTell is a read that failed: said in the row, and in moteld's
// journal with the error.
func (h *host) couldNotTell(row, says string, err error) result {
	h.log().Warn("box health: could not tell", zap.String("row", row), zap.String("says", says), zap.Error(err))
	if err != nil {
		says += ": " + clip(err.Error())
	}
	return result{state: wire.HealthCouldNotTell, says: says, do: journalDo}
}

// countOf is n things, naming up to two.
func countOf(names []string, thing string) string {
	s := strconv.Itoa(len(names)) + " " + thing
	if len(names) != 1 {
		s += "s"
	}
	return s + " (" + namesOf(names) + ")"
}

// namesOf names up to two of names, and counts the rest.
func namesOf(names []string) string {
	if len(names) <= 2 {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s, %s and %d more", names[0], names[1], len(names)-2)
}

// packageStatus is dpkg's status of a package, as db:Status-Abbrev
// ("ii " installed) and its version.
func (h *host) packageStatus(ctx context.Context, pkg string) (string, error) {
	out, err := h.run(ctx, 10*time.Second, dpkgQuery, "-W", "-f=${db:Status-Abbrev} ${Version}", pkg)
	return string(out), err
}

func isNotExist(err error) bool { return errors.Is(err, fs.ErrNotExist) }

// token is a word another program wrote that a row may carry as it is.
var token = regexp.MustCompile(`^[a-z][a-z-]{0,15}$`)

// reboot is the reboot row: whether a reboot waits and for what, and a
// shutdown already scheduled. A reboot waits when a package asked for one
// in /run/reboot-required, or when a kernel was installed after the boot:
// its modules.order changed after /proc/stat's btime. A kernel package
// writes the file only through unattended-upgrades' hook. No kernel
// names are compared, so the boot loader's order of them does not matter.
func (h *host) reboot() result {
	const row = wire.HealthReboot
	var why string
	fi, err := h.stat("/run/reboot-required")
	switch {
	case err == nil:
		// Each package that asks touches the file again, so its time is
		// the last ask, not the first.
		why = "/run/reboot-required (" + stamp(fi.ModTime()) + ")"
		if b, err := h.readFile("/run/reboot-required.pkgs"); err == nil {
			var pkgs []string
			for _, p := range strings.Fields(string(b)) {
				if !slices.Contains(pkgs, p) {
					pkgs = append(pkgs, p)
				}
			}
			if len(pkgs) > 0 {
				why += " for " + namesOf(pkgs)
			}
		}
	case !isNotExist(err):
		return h.couldNotTell(row, "could not read /run/reboot-required", err)
	}

	boot, err := h.booted()
	if err != nil {
		return h.couldNotTell(row, "could not read the boot time in /proc/stat", err)
	}
	kernels, after, err := h.kernelsAfter(boot)
	if err != nil {
		return h.couldNotTell(row, "could not read /lib/modules", err)
	}
	// Beside the file, which says a reboot waits already, no kernel is
	// named: the row is held under the client's cap.
	if why == "" && len(after) > 0 {
		noun := "kernel "
		if len(after) > 1 {
			noun = "kernels "
		}
		why = noun + namesOf(after) + " installed after the boot at " + stamp(boot)
	}

	scheduled, err := h.scheduledShutdown()
	if err != nil {
		return h.couldNotTell(row, "could not read /run/systemd/shutdown/scheduled", err)
	}
	if why != "" {
		// A scheduled reboot first, so that a cut keeps it.
		if scheduled != "" {
			scheduled += "; "
		}
		return look(scheduled+"a reboot waits: "+why, doReboot)
	}
	if scheduled != "" {
		scheduled = "; " + scheduled
	}
	none := "none waits: no /run/reboot-required, and "
	switch kernels {
	case 0:
		none += "/lib/modules holds no kernel"
	case 1:
		none += "the one kernel in /lib/modules was installed before the boot at " + stamp(boot)
	default:
		none += "the " + strconv.Itoa(kernels) + " kernels in /lib/modules were installed before the boot at " + stamp(boot)
	}
	return ok(none + scheduled)
}

const doReboot = "on the box, as root: systemctl reboot"

// scheduledShutdown is "<mode> scheduled for <time>" when systemd
// holds one (shutdown -r <time>), and "" when none.
func (h *host) scheduledShutdown() (string, error) {
	b, err := h.readFile("/run/systemd/shutdown/scheduled")
	if isNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var when time.Time
	mode := "shutdown"
	for _, line := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(line, "USEC="); ok {
			if us, err := strconv.ParseInt(v, 10, 64); err == nil {
				when = time.UnixMicro(us)
			}
		}
		if v, ok := strings.CutPrefix(line, "MODE="); ok && token.MatchString(v) {
			mode = v
		}
	}
	if when.IsZero() {
		return "", nil
	}
	return mode + " scheduled for " + stamp(when), nil
}

// booted is the boot time, /proc/stat's btime: the wall clock now less
// the time since the boot, so a step of the wall clock moves it with the
// times files are stamped with from then on.
func (h *host) booted() (time.Time, error) {
	b, err := h.readFile("/proc/stat")
	if err != nil {
		return time.Time{}, err
	}
	for _, line := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(line, "btime "); ok {
			sec, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
			if err != nil {
				return time.Time{}, fmt.Errorf("btime %q: %w", v, err)
			}
			return time.Unix(sec, 0), nil
		}
	}
	return time.Time{}, errors.New("no btime line")
}

// kernelsAfter counts the kernels in /lib/modules, and names those
// installed after boot. A kernel is a directory with a modules.order:
// its package ships the file, dpkg's unpacking sets its ctime, and
// depmod, update-initramfs and DKMS leave it be; a removed kernel's
// directory keeps modules.dep but not modules.order.
func (h *host) kernelsAfter(boot time.Time) (int, []string, error) {
	entries, err := fs.ReadDir(h.root, "lib/modules")
	if isNotExist(err) {
		return 0, nil, nil
	}
	if err != nil {
		return 0, nil, err
	}
	var kernels int
	var after []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		at, err := h.changed("/lib/modules/" + e.Name() + "/modules.order")
		if isNotExist(err) {
			continue
		}
		if err != nil {
			return 0, nil, err
		}
		kernels++
		if at.After(boot) {
			after = append(after, e.Name())
		}
	}
	return kernels, after, nil
}

// moteldRelease is the moteld release row: the one running against the
// one installed.
func (h *host) moteldRelease(ctx context.Context) result {
	const row = wire.HealthMoteldRelease
	running := strings.TrimPrefix(h.release, "v")
	out, err := h.packageStatus(ctx, "moteld")
	if err != nil {
		return h.couldNotTell(row, "running "+running+"; could not read the installed package", err)
	}
	st, installed, _ := strings.Cut(out, " ")
	installed = strings.TrimSpace(installed)
	// The abbreviation is the wanted state, the state and an error flag:
	// a hold ("hi") is installed, and "iiR" needs reinstalling.
	if len(st) != 2 || st[1] != 'i' {
		return look("running "+running+"; dpkg says the package is "+strconv.Quote(strings.TrimSpace(st)), "on the box, as root: dpkg --audit")
	}
	// The package spells a pre-release with a tilde, which dpkg sorts
	// before the release (packaging/nfpm.yaml); moteld with a hyphen.
	if strings.Replace(installed, "~", "-", 1) != running {
		return look("running "+running+"; installed "+installed, "on the box, as root: systemctl restart moteld")
	}
	return ok("running " + running + "; installed " + installed)
}

// clock is the clock row: timedated's "System clock synchronized", which
// systemd's ntp_synced() judges by the kernel's maximum error alone.
// timedated is asked, not the kernel: adjtimex(2) is in systemd's @clock
// set, so under SystemCallFilter=@system-service, which an operator may
// add to moteld's unit, the call would kill moteld.
func (h *host) clock(ctx context.Context) result {
	const row = wire.HealthClock
	out, err := h.run(ctx, 10*time.Second, timedatectl, "show", "--property=NTPSynchronized", "--value")
	if err != nil {
		return h.couldNotTell(row, "could not ask timedated", err)
	}
	switch said := strings.TrimSpace(string(out)); said {
	case "yes":
		return ok("timedatectl says the system clock is synchronised")
	case "no":
		return look("timedatectl says the system clock is not synchronised", "on the box: timedatectl")
	default:
		return h.couldNotTell(row, "timedatectl answered "+strconv.Quote(clip(said)), nil)
	}
}

// doAppsFailed reaches the apps' manager by its private socket, as
// liveswap does, so it needs no user bus (dbus-user-session).
const doAppsFailed = "on the box, as root: runuser -u motel -- env XDG_RUNTIME_DIR=/run/user/$(id -u motel) systemctl --user --failed"

// failedUnits is the failed units row: the system manager's, and the
// apps' manager's.
func (h *host) failedUnits(ctx context.Context) result {
	const row = wire.HealthFailedUnits
	var system []string
	sys, err := h.systemd(ctx)
	if err == nil {
		system, err = sys.failed(ctx)
		sys.close()
	}
	apps, appsErr := h.appsFailed(ctx)
	switch {
	case len(system) > 0 || len(apps) > 0:
		var parts []string
		do := "on the box: systemctl --failed"
		if len(system) > 0 {
			slices.Sort(system)
			parts = append(parts, "the system's "+countOf(system, "unit"))
		} else {
			do = doAppsFailed
		}
		if len(apps) > 0 {
			parts = append(parts, "the apps' "+countOf(apps, "unit"))
		}
		if err != nil {
			parts = append(parts, "the system's could not be read")
		}
		if appsErr != nil {
			parts = append(parts, "the apps' could not be read")
		}
		return look("failed: "+strings.Join(parts, "; "), do)
	case err != nil:
		return h.couldNotTell(row, "could not read the system's failed units", err)
	case appsErr != nil:
		return h.couldNotTell(row, "could not read the apps' failed units", appsErr)
	}
	return ok("none, of the system's or the apps'")
}
