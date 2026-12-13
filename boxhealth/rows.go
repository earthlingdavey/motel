package boxhealth

import (
	"context"
	"crypto/md5" //nolint:gosec // dpkg records a conffile by its md5
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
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
// in /run/reboot-required, and then nothing else read decides. Otherwise
// a kernel's files changed after the boot (its modules.order's ctime is
// later than the boot, bootSpan) take the ok away: could not tell where
// a verified kernel hook would have written the file; where none would,
// a look when dpkg unpacked the kernel's package after the boot too, and
// could not tell when it did not. It says ok only with the hook
// verified, no kernel changed, dpkg's every install finished, and every
// other kernel's package below the running kernel's in dpkg's order
// (DESIGN-boxhealth.md); else a fact. The kernels' files are compared
// by time, not by name. Which kernel a reboot brings up is not read:
// dpkg's order of the kernels' packages stands in for the boot loader's.
func (h *host) reboot(ctx context.Context) result {
	const row = wire.HealthReboot
	scheduled, schedErr := h.scheduledShutdown()
	// A scheduled reboot first, so that a cut keeps it.
	first := func(r result) result {
		if scheduled != "" {
			r.says = scheduled + "; " + r.says
		}
		return r
	}
	waits := func(why string) result { return first(look("a reboot waits: "+why, doReboot)) }
	unsure := func(says string, err error) result { return first(h.couldNotTell(row, says, err)) }
	asked, err := h.rebootFile()
	if err != nil {
		return unsure("could not read /run/reboot-required", err)
	}
	if asked != "" {
		return waits(asked)
	}
	if schedErr != nil {
		return h.couldNotTell(row, "could not read /run/systemd/shutdown/scheduled", schedErr)
	}
	boot, what, err := h.bootSpan(ctx)
	if err != nil {
		return unsure(what, err)
	}
	kernels, after, within, err := h.kernelsChanged(boot)
	if err != nil {
		return unsure("could not read /lib/modules", err)
	}
	if len(kernels) == 0 {
		return first(fact("/lib/modules holds no kernel, and there is no /run/reboot-required"))
	}
	hook, what, err := h.kernelHook(ctx)
	if err != nil {
		return unsure("could not read "+what, err)
	}
	compare := func(says string) result {
		r := unsure("a reboot may wait: "+says, nil)
		r.do = doCompare
		return r
	}
	unchanged := "none of the " + strconv.Itoa(len(kernels)) + " kernels in /lib/modules changed"
	if len(kernels) == 1 {
		unchanged = "the one kernel in /lib/modules did not change"
	}
	switch {
	case len(after) > 0 && hook.unverified != "":
		unpacked, cause, what, err := h.unpackedSince(ctx, boot, after, hook.packages)
		if err != nil {
			return unsure("could not read "+what, err)
		}
		if len(unpacked) > 0 {
			return waits("dpkg unpacked " + namesOf(unpacked) + " after the boot at " + stamp(boot.said))
		}
		return compare(cause)
	// A kernel's install asks only as it ends, after the hooks sorted
	// before unattended-upgrades' (run-parts --exit-on-error), so one
	// unpacked, or whose earlier hook failed, has not asked yet. Before
	// the kernels changed: its own files changed too, and it is the
	// cause to name.
	case hook.unverified == "" && len(hook.unfinished) > 0:
		r := unsure("a reboot may wait: a kernel asks for one only as its install ends, and dpkg has not finished "+countOf(hook.unfinished, "package"), nil)
		r.do = doAudit
		return r
	// The hook writes the file at each kernel install, so a kernel's
	// files changed without it is a change other than an install (a
	// chmod), or an install the hook did not see. The cause comes
	// first, so that a cut takes names.
	case len(after) > 0:
		return compare("no kernel install asked for one since the boot at " + stamp(boot.said) + ", but in /lib/modules, " + namesOf(after) + " changed after it")
	case len(within) > 0:
		return compare("the wall clock was set by " + span(boot.to.Sub(boot.from)-2*bootMargin) + " since the boot at " + stamp(boot.said) + "; changed within that: " + namesOf(within))
	case hook.unverified != "":
		return first(fact(hook.unverified + "; " + unchanged + " after the boot at " + stamp(boot.said)))
	}
	// A reboot brings up the boot loader's choice, which may not be the
	// kernel running: one chosen once (grub-reboot), or GRUB's fallback.
	later, what, err := h.laterKernel(ctx, kernels, hook.versions)
	if err != nil {
		return unsure("could not read "+what, err)
	}
	if later != "" {
		r := unsure("a reboot may wait: "+later, nil)
		r.do = doKernels
		return r
	}
	if scheduled != "" {
		scheduled = "; " + scheduled
	}
	return ok("no kernel install asked for a reboot since the boot at " + stamp(boot.said) + " (no /run/reboot-required); " + unchanged + " since" + scheduled)
}

// hookFile is unattended-upgrades' kernel hook: a kernel package's
// postinst runs /etc/kernel/postinst.d by run-parts (linux-run-hooks),
// and this one touches /run/reboot-required.
const hookFile = "/etc/kernel/postinst.d/unattended-upgrades"

const doAudit = "on the box, as root: dpkg --audit"

// doKernels shows the kernel running and the kernel packages installed.
const doKernels = "on the box: uname -r; dpkg -l 'linux-image-*'"

// dpkgPackages is each package's state, name, version and
// db-fsys:Last-Modified, and its conffiles after it, each on a line of
// its own beginning with a space. dpkg-query is asked, not
// /var/lib/dpkg/status read: dpkg notes a change in /var/lib/dpkg/updates
// first, and a dpkg killed leaves it there, out of the status file, until
// dpkg next runs (measured).
const dpkgPackages = "-f=${db:Status-Abbrev}|${Package}|${Version}|${db-fsys:Last-Modified}\n${Conffiles}\n"

// packages is what dpkg-query says of the packages it lists.
type packages struct {
	unfinished []string
	// versions are each package's, by its name.
	versions map[string]string
	// unpacked is the mtime of each package's file list, by its name, in
	// whole seconds: dpkg writes the list as it unpacks the package, after
	// its files, and also as it removes it or another package takes one of
	// its files over. None for a package without a list.
	unpacked map[string]time.Time
	// hookMD5 is the md5 unattended-upgrades' Conffiles record for
	// hookFile.
	hookMD5 string
}

func (h *host) packages(ctx context.Context) (p packages, err error) {
	out, err := h.run(ctx, 10*time.Second, dpkgQuery, "-W", dpkgPackages)
	if err != nil {
		return p, err
	}
	p.versions, p.unpacked = map[string]string{}, map[string]time.Time{}
	pkg := ""
	for _, line := range strings.Split(string(out), "\n") {
		// " <path> <md5>", and a flag such as obsolete after it.
		if f := strings.Fields(line); strings.HasPrefix(line, " ") {
			if pkg == "unattended-upgrades" && len(f) >= 2 && f[0] == hookFile {
				p.hookMD5 = f[1]
			}
			continue
		}
		abbrev, rest, ok := strings.Cut(line, "|")
		if !ok {
			continue
		}
		name, rest, _ := strings.Cut(rest, "|")
		version, modified, _ := strings.Cut(rest, "|")
		pkg = name
		p.versions[name] = version
		if sec, err := strconv.ParseInt(modified, 10, 64); err == nil {
			p.unpacked[name] = time.Unix(sec, 0)
		}
		// Want, state and error flag. Half-installed, unpacked and
		// half-configured come before the postinst's end, triggers-awaited
		// and -pending after it; R is reinstreq.
		if len(abbrev) == 3 && (strings.ContainsRune("HUF", rune(abbrev[1])) || abbrev[2] == 'R') {
			p.unfinished = append(p.unfinished, name)
		}
	}
	// A package of two architectures is named once.
	slices.Sort(p.unfinished)
	p.unfinished = slices.Compact(p.unfinished)
	return p, nil
}

// hookState is whether the kernel hook is unattended-upgrades' as
// installed, and dpkg's packages when they were read to tell.
type hookState struct {
	// unverified says why the hook is not verified; "" when it is.
	unverified string
	packages
}

// kernelHook verifies the kernel hook: a regular file, executable
// (run-parts skips one that is not), and of the md5 dpkg records for it
// in unattended-upgrades' Conffiles, which stays when the package is
// removed but not purged. It is compared with what is on disk, not with
// a time. On a failed read, what names what was read.
func (h *host) kernelHook(ctx context.Context) (s hookState, what string, err error) {
	fi, err := h.stat(hookFile)
	switch {
	case isNotExist(err):
		// stat follows a link: a dangling one is nothing to run too.
		return hookState{unverified: "nothing for run-parts at " + hookFile}, "", nil
	case err != nil:
		return s, hookFile, err
	case !fi.Mode().IsRegular():
		return hookState{unverified: hookFile + " is not a regular file"}, "", nil
	case fi.Mode().Perm()&0o111 == 0:
		return hookState{unverified: hookFile + " is not executable"}, "", nil
	}
	b, err := h.readFile(hookFile)
	if err != nil {
		return s, hookFile, err
	}
	if s.packages, err = h.packages(ctx); err != nil {
		return s, "dpkg's packages", err
	}
	sum := md5.Sum(b) //nolint:gosec // dpkg records a conffile by its md5
	switch {
	case s.hookMD5 == "":
		s.unverified = "dpkg records no md5 of " + hookFile
	case hex.EncodeToString(sum[:]) != s.hookMD5:
		s.unverified = hookFile + " differs from dpkg's md5"
	}
	return s, "", nil
}

// unpackedSince names, of the kernels whose files changed after the
// boot, those whose package dpkg unpacked after it too; when none, cause
// says why the change cannot be placed. Without the hook verified, a
// kernel's files changed is not an install by itself: a chmod, a chown or
// a restore that keeps times change them and not the package's file
// list, which an unpack writes in the same second (DESIGN-boxhealth.md).
// The list's time is placed as the files' is.
func (h *host) unpackedSince(ctx context.Context, boot bootSpan, after []string, p packages) (unpacked []string, cause, what string, err error) {
	if p.versions == nil {
		if p, err = h.packages(ctx); err != nil {
			return nil, "", "dpkg's packages", err
		}
	}
	owners, err := h.kernelPackages(ctx)
	if err != nil {
		return nil, "", "the kernels' packages", err
	}
	var unowned, untimed, within, before []string
	for _, k := range after {
		at, ok := p.unpacked[owners[k]]
		switch {
		case owners[k] == "":
			unowned = append(unowned, k)
		case !ok:
			untimed = append(untimed, k)
		case at.After(boot.to):
			unpacked = append(unpacked, k)
		case boot.from.Before(boot.to) && !at.Before(boot.from):
			within = append(within, k)
		default:
			before = append(before, k)
		}
	}
	a := func(ks []string) string {
		if len(ks) == 1 {
			return "a kernel"
		}
		return "kernels"
	}
	if len(unpacked) > 0 {
		return unpacked, "", "", nil
	}
	since := " the boot at " + stamp(boot.said)
	// The cause first, so that a cut takes names.
	switch {
	case len(unowned) > 0:
		cause = "in /lib/modules, " + a(unowned) + " no package holds changed after" + since + ": " + namesOf(unowned)
	case len(untimed) > 0:
		cause = "in /lib/modules, " + a(untimed) + " whose package dpkg gives no unpack time for changed after" + since + ": " + namesOf(untimed)
	case len(within) > 0:
		cause = "the wall clock was set by " + span(boot.to.Sub(boot.from)-2*bootMargin) + " since" + since + ", and dpkg unpacked within that the package of " + a(within) + " changed after it: " + namesOf(within)
	default:
		cause = "dpkg unpacked no kernel's package since" + since + ", but in /lib/modules, " + namesOf(before) + " changed after it"
	}
	return nil, cause, "", nil
}

// laterKernel says why a reboot may not bring up the running kernel
// again: it is not in /lib/modules, a kernel's package is not known, or
// another kernel's package is not below the running kernel's by dpkg's
// order. No kernel names are ordered and the boot loader is not read:
// GRUB orders by name (10_linux's version_sort), so of two packages
// dpkg ranks equal, two flavours of a version, either may be its
// default. "" when every other kernel's package is below.
func (h *host) laterKernel(ctx context.Context, kernels []string, versions map[string]string) (later, what string, err error) {
	b, err := h.readFile("/proc/sys/kernel/osrelease")
	if err != nil {
		return "", "/proc/sys/kernel/osrelease", err
	}
	running := strings.TrimSpace(string(b))
	if !slices.Contains(kernels, running) {
		return "the running kernel, " + running + ", is not in /lib/modules", "", nil
	}
	owners, err := h.kernelPackages(ctx)
	if err != nil {
		return "", "the kernels' packages", err
	}
	version := func(k string) string { return versions[owners[k]] }
	var notBelow []string
	for _, k := range kernels {
		if version(k) == "" {
			return "no package holds " + k + "'s modules.order, so its version is not known", "", nil
		}
	}
	for _, k := range kernels {
		if k == running {
			continue
		}
		below, err := h.versionBelow(ctx, version(k), version(running))
		if err != nil {
			return "", "dpkg's order of the kernels' versions", err
		}
		if !below {
			notBelow = append(notBelow, k+" ("+version(k)+")")
		}
	}
	if len(notBelow) == 0 {
		return "", "", nil
	}
	// The cause first, so that a cut takes names.
	return "the running kernel's package, " + running + " (" + version(running) + "), is not above that of " + namesOf(notBelow), "", nil
}

// kernelPackages are the packages that hold each kernel's
// modules.order, by the kernel's directory: Debian 13's list it under
// /usr/lib/modules, older ones under /lib/modules.
func (h *host) kernelPackages(ctx context.Context) (map[string]string, error) {
	out, err := h.run(ctx, 10*time.Second, dpkgQuery, "-S", "*lib/modules/*/modules.order")
	// No package holds one.
	var exit interface{ ExitCode() int }
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	owners := map[string]string{}
	for _, line := range strings.Split(string(out), "\n") {
		// "pkg: path"; two packages are "a, b: path", and a diversion
		// "diversion by pkg from: path".
		pkg, path, ok := strings.Cut(line, ": ")
		if !ok || strings.ContainsAny(pkg, ", ") {
			continue
		}
		rest, ok := strings.CutPrefix(strings.TrimPrefix(path, "/usr"), "/lib/modules/")
		k, ok2 := strings.CutSuffix(rest, "/modules.order")
		if ok && ok2 && !strings.Contains(k, "/") {
			pkg, _, _ = strings.Cut(pkg, ":")
			owners[k] = pkg
		}
	}
	return owners, nil
}

// rebootFile is what /run/reboot-required says, "" when it is not there.
func (h *host) rebootFile() (string, error) {
	fi, err := h.stat("/run/reboot-required")
	if isNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	// Each package that asks touches the file again, so its time is the
	// last ask, not the first.
	why := "/run/reboot-required (" + stamp(fi.ModTime()) + ")"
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
	return why, nil
}

const doReboot = "on the box, as root: systemctl reboot"

// doCompare shows what the reboot row compared when it could not place a
// kernel: the one running, and when each kernel's files changed.
const doCompare = "on the box: uname -r; TZ=UTC ls -lc --time-style=long-iso /lib/modules/*/modules.order"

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

// bootSpan is the boot as two clocks place it. /proc/stat's btime is the
// wall clock now less the time since the boot, so a step of the clock,
// or a pause of the box that the clock is then set across, moves it.
// systemd's KernelTimestamp is the same sum as it stood when PID 1
// started, kept as a number (systemd's main.c, read); a container's
// systemd leaves it unset. A kernel changed between the two cannot be
// placed.
type bootSpan struct {
	// from and to are the earlier and the later of the two, widened by
	// bootMargin; both btime when the two agree within it, or when
	// systemd's is unset.
	from, to time.Time
	// said is the boot a sentence quotes: systemd's when it is set.
	said time.Time
}

// bootMargin covers btime's whole seconds against systemd's
// microseconds.
const bootMargin = 2 * time.Second

func (h *host) bootSpan(ctx context.Context) (bootSpan, string, error) {
	btime, err := h.booted()
	if err != nil {
		return bootSpan{}, "could not read the boot time in /proc/stat", err
	}
	var kernel time.Time
	sys, err := h.systemd(ctx)
	if err == nil {
		kernel, err = sys.bootTime(ctx)
		sys.close()
	}
	if err != nil {
		return bootSpan{}, "could not read systemd's boot time", err
	}
	b := bootSpan{from: btime, to: btime, said: btime}
	if kernel.IsZero() {
		return b, "", nil
	}
	b.said = kernel
	if d := kernel.Sub(btime); d > bootMargin || d < -bootMargin {
		b.from, b.to = btime, kernel
		if kernel.Before(btime) {
			b.from, b.to = kernel, btime
		}
		b.from, b.to = b.from.Add(-bootMargin), b.to.Add(bootMargin)
	}
	return b, "", nil
}

// booted is /proc/stat's btime.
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

// kernelsChanged names the kernels in /lib/modules, and those
// whose files changed after the boot, and those changed within its span.
// A kernel is a directory, or a link to one, with a modules.order. Its
// ctime is what was read: a package's unpacking sets it, and so do other
// changes (DESIGN-boxhealth.md lists them); a removed kernel's directory
// keeps modules.dep but not modules.order.
func (h *host) kernelsChanged(boot bootSpan) (kernels, after, within []string, err error) {
	entries, err := fs.ReadDir(h.root, "lib/modules")
	if isNotExist(err) {
		return nil, nil, nil, nil
	}
	if err != nil {
		return nil, nil, nil, err
	}
	for _, e := range entries {
		at, err := h.changed("/lib/modules/" + e.Name() + "/modules.order")
		// Not a kernel: an entry that is not a directory, or a link
		// that loops.
		if isNotExist(err) || errors.Is(err, syscall.ENOTDIR) || errors.Is(err, syscall.ELOOP) {
			continue
		}
		if err != nil {
			return nil, nil, nil, err
		}
		kernels = append(kernels, e.Name())
		switch {
		case at.After(boot.to):
			after = append(after, e.Name())
		case boot.from.Before(boot.to) && !at.Before(boot.from):
			within = append(within, e.Name())
		}
	}
	return kernels, after, within, nil
}

// span is a length of time as a row says it, rounded down.
func span(d time.Duration) string {
	switch {
	case d >= 48*time.Hour:
		return strconv.Itoa(int(d.Hours()/24)) + " days"
	case d >= time.Hour:
		return strconv.Itoa(int(d.Hours())) + " h"
	case d >= time.Minute:
		return strconv.Itoa(int(d.Minutes())) + " min"
	}
	return strconv.Itoa(int(d.Seconds())) + " s"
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
