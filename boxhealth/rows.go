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

// countOf is n things, naming up to five.
func countOf(names []string, thing string) string {
	s := strconv.Itoa(len(names)) + " " + thing
	if len(names) != 1 {
		s += "s"
	}
	shown := names
	if len(shown) > 5 {
		shown = shown[:5]
	}
	s += " (" + strings.Join(shown, ", ")
	if len(names) > len(shown) {
		s += fmt.Sprintf(" and %d more", len(names)-len(shown))
	}
	return s + ")"
}

// packageStatus is dpkg's status of a package, as db:Status-Abbrev
// ("ii " installed) and its version.
func (h *host) packageStatus(ctx context.Context, pkg string) (string, error) {
	out, err := h.run(ctx, 10*time.Second, dpkgQuery, "-W", "-f=${db:Status-Abbrev} ${Version}", pkg)
	return string(out), err
}

func isNotExist(err error) bool { return errors.Is(err, fs.ErrNotExist) }

// versionCompare orders two kernel releases as dpkg --compare-versions
// orders them, as Debian's GRUB picks the kernel it boots: the part
// before the last "-" first, then the part after it (a release holds no
// epoch).
func versionCompare(a, b string) int {
	cut := func(v string) (string, string) {
		if i := strings.LastIndexByte(v, '-'); i >= 0 {
			return v[:i], v[i+1:]
		}
		return v, ""
	}
	ua, ra := cut(a)
	ub, rb := cut(b)
	if c := verrevcmp(ua, ub); c != 0 {
		return c
	}
	return verrevcmp(ra, rb)
}

// verrevcmp is dpkg's (lib/dpkg/version.c): runs of digits by value,
// and between them each character, a letter before any other, ~ before
// all and the end.
func verrevcmp(a, b string) int {
	at := func(s string, i int) byte {
		if i < len(s) {
			return s[i]
		}
		return 0
	}
	digit := func(c byte) bool { return c >= '0' && c <= '9' }
	order := func(c byte) int {
		switch {
		case digit(c), c == 0:
			return 0
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
			return int(c)
		case c == '~':
			return -1
		}
		return int(c) + 256
	}
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		for (i < len(a) && !digit(a[i])) || (j < len(b) && !digit(b[j])) {
			if ac, bc := order(at(a, i)), order(at(b, j)); ac != bc {
				return ac - bc
			}
			i, j = i+1, j+1
		}
		for at(a, i) == '0' {
			i++
		}
		for at(b, j) == '0' {
			j++
		}
		first := 0
		for digit(at(a, i)) && digit(at(b, j)) {
			if first == 0 {
				first = int(a[i]) - int(b[j])
			}
			i, j = i+1, j+1
		}
		if digit(at(a, i)) {
			return 1
		}
		if digit(at(b, j)) {
			return -1
		}
		if first != 0 {
			return first
		}
	}
	return 0
}

// token is a word another program wrote that a row may carry as it is.
var token = regexp.MustCompile(`^[a-z][a-z-]{0,15}$`)

// reboot is the reboot row: whether a reboot waits and for what, and a
// shutdown already scheduled. /run/reboot-required is written by the
// packages that need one; a kernel in /lib/modules that sorts after the
// running one is read too, since a kernel installed by hand writes no
// file.
func (h *host) reboot() result {
	const row = wire.HealthReboot
	var why []string
	fi, err := h.stat("/run/reboot-required")
	switch {
	case err == nil:
		// Each package that asks touches the file again, so its time is
		// the last ask, not the first.
		w := "/run/reboot-required, last written " + stamp(fi.ModTime())
		if b, err := h.readFile("/run/reboot-required.pkgs"); err == nil {
			var pkgs []string
			for _, p := range strings.Fields(string(b)) {
				if !slices.Contains(pkgs, p) {
					pkgs = append(pkgs, p)
				}
			}
			if len(pkgs) > 0 {
				w += ", names " + countOf(pkgs, "package")
			}
		}
		why = append(why, w)
	case !isNotExist(err):
		return h.couldNotTell(row, "could not read /run/reboot-required", err)
	}

	running, err := h.kernel()
	if err != nil {
		return h.couldNotTell(row, "could not read the running kernel", err)
	}
	newer, kernels, err := h.newerKernel(running)
	if err != nil {
		return h.couldNotTell(row, "could not read /lib/modules", err)
	}
	// Beside the file, which says a reboot waits already, a kernel is not
	// named: the row is held under the client's cap.
	switch {
	case len(why) > 0:
	case newer != "":
		why = append(why, "kernel "+newer+" is installed, "+running+" runs")
	case kernels == 0:
		return h.couldNotTell(row, "kernel "+running+" runs, and /lib/modules holds no kernel to compare it with", nil)
	}

	scheduled, err := h.scheduledShutdown()
	if err != nil {
		return h.couldNotTell(row, "could not read /run/systemd/shutdown/scheduled", err)
	}
	if len(why) > 0 {
		// A scheduled reboot first, so that a cut keeps it.
		if scheduled != "" {
			scheduled += "; "
		}
		return look(scheduled+"a reboot waits: "+strings.Join(why, "; "), doReboot)
	}
	if scheduled != "" {
		scheduled = "; " + scheduled
	}
	return ok("none waits; kernel " + running + " runs, and none in /lib/modules sorts after it" + scheduled)
}

const doReboot = "on the box, as root: systemctl reboot"

// scheduledShutdown is "a <mode> is scheduled for <time>" when systemd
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
	return "a " + mode + " is scheduled for " + stamp(when), nil
}

// newerKernel is the kernel in /lib/modules that sorts last when it
// sorts after the running one, and how many kernels it compared. A
// kernel counts when its modules.dep is there: a kernel package's
// removal deletes it, and may leave the directory.
func (h *host) newerKernel(running string) (string, int, error) {
	entries, err := fs.ReadDir(h.root, "lib/modules")
	if isNotExist(err) {
		return "", 0, nil
	}
	if err != nil {
		return "", 0, err
	}
	newest, kernels := running, 0
	for _, e := range entries {
		if _, err := fs.Stat(h.root, "lib/modules/"+e.Name()+"/modules.dep"); err != nil {
			continue
		}
		kernels++
		if versionCompare(e.Name(), newest) > 0 {
			newest = e.Name()
		}
	}
	if newest == running {
		return "", kernels, nil
	}
	return newest, kernels, nil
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
