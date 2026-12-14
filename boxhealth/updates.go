package boxhealth

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/smallhoursorg/motel/liveswap/wire"
)

const (
	// unattendedUpgrade is the program apt-daily-upgrade.service runs;
	// without it apt.systemd.daily skips the run.
	unattendedUpgrade = "/usr/bin/unattended-upgrade"
	// upgradeStamp is touched by apt.systemd.daily, the service's
	// program, when unattended-upgrade exits 0. A run that fails, or
	// unattended-upgrade run by hand, leaves it.
	upgradeStamp = "/var/lib/apt/periodic/upgrade-stamp"
	upgradeTimer = "apt-daily-upgrade.timer"
	// runWithin lets one day's run be missed, or one run be under way.
	runWithin = 48 * time.Hour
)

// installedArgs asks dpkg-query for each package as its status file
// writes it. dpkg writes a change to /var/lib/dpkg/updates first and
// folds it into the status file later: a dpkg killed in an unpacking
// leaves a package there alone, and dpkg-query reads both.
var installedArgs = []string{"-W", "-f=Package: ${Package}\nArchitecture: ${Architecture}\nVersion: ${Version}\nStatus: ${Status}\nSection: ${Section}\n\n"}

const (
	doInstall = "on the box, as root: apt install unattended-upgrades"
	// unattended-upgrade's log names a failure and a package it held
	// back. The unit cannot read it: root:adm 0750.
	doLog    = "on the box, as root: tail -n 20 /var/log/unattended-upgrades/unattended-upgrades.log"
	doUpdate = "on the box, as root: apt-get update"
	doTimer  = "on the box: systemctl status " + upgradeTimer + " apt-daily-upgrade.service"
	doOn     = "on the box, as root: dpkg-reconfigure -plow unattended-upgrades"
	doList   = "on the box: head -n 12 /var/lib/apt/lists/*-security_*Release"
	doArch   = "on the box: apt-cache policy"
	doEnable = "on the box: apt-config dump APT::Periodic"
)

// waited is each package found older, as name:arch=version, with the
// stamp as it stood when first found; in moteld's memory only.
type waited map[string]time.Time

// securityUpdates is the security row: a look, a could not tell, an ok
// where nothing is older and the mirror served no newer list when last
// asked, or else a fact (DESIGN-boxhealth.md). A package still older
// after the stamp moved was left by a run that succeeded.
func (h *host) securityUpdates(ctx context.Context, prev waited) (result, waited) {
	const row = wire.HealthSecurityUpdates
	now := h.now()
	if _, err := h.stat(unattendedUpgrade); isNotExist(err) {
		return look("unattended-upgrades is not installed: no "+unattendedUpgrade, doInstall), prev
	}

	// Untold is a state no read settles, not a failed read: not logged.
	var says, looks, untold, unread []string
	do, untoldDo := "", ""
	add := func(list *[]string, d *string) func(string, string) {
		return func(s, first string) {
			*list = append(*list, s)
			if *d == "" {
				*d = first
			}
		}
	}
	lookAt, cannotTell := add(&looks, &do), add(&untold, &untoldDo)
	var firstErr error
	fail := func(what string, err error) {
		unread = append(unread, what)
		if firstErr == nil {
			firstErr = err
		}
	}

	t, err := h.upgradeTimer(ctx)
	if err != nil {
		fail(upgradeTimer, err)
	}
	timerRead := err == nil

	// apt.systemd.daily runs unattended-upgrade at a firing only when
	// this many days have passed since the stamp's: 0 or unset, never;
	// "", at every firing (measured). It passes the value unquoted, so
	// its shell drops the spaces. It does nothing when Enable reads, in
	// its shell, as the integer 0.
	keys, err := h.aptKeys(ctx, periodicKey, enableKey)
	if err != nil {
		fail("apt's configuration", err)
	}
	every, everySet := keys[periodicKey]
	every = strings.TrimSpace(every)
	n, nErr := strconv.Atoi(strings.TrimSpace(keys[enableKey]))
	within := max(runWithin, periodic(every)+24*time.Hour)

	// Read again after the packages for one first found: a run that ends
	// between is never an early look.
	before, stampErr := h.stampAt()
	if stampErr != nil {
		fail(upgradeStamp, stampErr)
	}
	switch {
	case err != nil:
	case !everySet:
		lookAt("apt's configuration does not set "+periodicKey+": unattended-upgrade does not run", doOn)
	case every == "0":
		lookAt("apt's configuration sets "+periodicKey+" to "+strconv.Quote(every)+": unattended-upgrade does not run", doOn)
	case nErr == nil && n == 0:
		lookAt("apt's configuration sets "+enableKey+" to "+strconv.Quote(keys[enableKey])+": apt.systemd.daily does nothing", doEnable)
	case stampErr != nil || !timerRead:
	case t.state != "waiting" && t.state != "running":
		lookAt(upgradeTimer+" does not fire again", doTimer)
	case t.load != "loaded":
		lookAt(t.unit+" is "+t.load+": "+upgradeTimer+" starts no run", doTimer)
	// Short, so that what is older, after it, fits the client's line.
	case before.IsZero():
		cannotTell("no run of unattended-upgrade has succeeded on this box yet", doTimer)
	// A timer an operator set weekly fires, and its run succeeds, a
	// week apart: a stamp is old only once a firing passed it, or when
	// no firing is known.
	case now.Sub(before) > within && (t.fired.IsZero() || before.Before(t.fired)):
		lookAt("unattended-upgrade has not succeeded since "+stamp(before), doLog)
	default:
		says = append(says, "unattended-upgrade last succeeded "+stamp(before))
	}

	l, listErr := h.securityList()
	switch {
	case listErr != nil:
		fail("the security suite's list", listErr)
	case l.date.IsZero():
		lookAt("apt holds no list of the "+l.suite+" suite", doUpdate)
	case l.validUntil.IsZero():
		cannotTell("the "+l.suite+" list apt holds was made "+stamp(l.date)+" and names no date it is valid until", doList)
	case now.After(l.validUntil):
		lookAt("the "+l.suite+" list apt holds was made "+stamp(l.date)+" and was valid until "+stamp(l.validUntil), doUpdate)
	}

	seen, noneOlder, unfinished := prev, false, ""
	if listErr == nil && !l.date.IsZero() {
		pkgs, noList, err := h.olderThanSuite(ctx, l)
		if err != nil {
			fail("the installed packages against the "+l.suite+" list", err)
		} else {
			if len(noList) > 0 {
				cannotTell("apt holds no "+l.suite+" list of "+strings.Join(noList, ", ")+", of which packages are installed", doArch)
			}
			after, afterErr := h.stampAt()
			seen = waited{}
			var left, names []string
			for _, key := range pkgs {
				name, _, _ := strings.Cut(key, ":")
				names = append(names, name)
				at, ok := prev[key]
				switch {
				case ok:
					seen[key] = at
					if stampErr == nil && !before.IsZero() && !at.Equal(before) {
						left = append(left, name)
					}
				case afterErr == nil:
					seen[key] = after
				}
			}
			// A package of two architectures is named once.
			names, left = slices.Compact(names), slices.Compact(left)
			waits := olderThan(len(names), l.suite, true)
			if len(names) > 0 {
				waits += ": " + namesOf(names)
			}
			if len(left) > 0 {
				lookAt("unattended-upgrade succeeded at "+stamp(before)+" and left "+olderThan(len(left), l.suite, false)+": "+namesOf(left), doLog)
			}
			noneOlder = len(names) == 0
			// The client cuts a line at 200 runes: the names come first.
			says, untold = append([]string{waits}, says...), append(untold, waits)
		}
		// A package dpkg has not finished may be a security fix unpacked at
		// its new version, older by no version, its postinst not run: on
		// any box, as the reboot row (rows.go).
		if p, err := h.packages(ctx); err != nil {
			fail("dpkg's packages", err)
		} else if len(p.unfinished) > 0 {
			unfinished = "dpkg has not finished " + countOf(p.unfinished, "package")
			untold = append(untold, unfinished)
		}
	}

	switch {
	case len(looks) > 0:
		return look(strings.Join(looks, "; "), do), seen
	case len(unread) > 0:
		return h.couldNotTell(row, "could not read "+strings.Join(unread, ", "), firstErr), seen
	case untoldDo != "":
		return result{state: wire.HealthCouldNotTell, says: strings.Join(untold, "; "), do: untoldDo}, seen
	}
	// Reached only with the list read, dated and in date, and what is
	// older told: each of those otherwise looks or cannot tell.
	// The client cuts a line at 200 runes: what dpkg has not finished and
	// the names come first, then what the mirror serves, then the stamp.
	// The ok on a stock box fits (TestSecurityOKFits).
	mirror, newest := h.mirror(ctx, l)
	if noneOlder {
		says[0] += " made " + stamp(l.date) + mirror
	} else {
		says = slices.Insert(says, 1, "list made "+stamp(l.date)+mirror)
	}
	if unfinished != "" {
		says = append([]string{unfinished}, says...)
	}
	if newest && noneOlder && unfinished == "" {
		return ok(strings.Join(says, "; ")), seen
	}
	return fact(strings.Join(says, "; ")), seen
}

func (h *host) upgradeTimer(ctx context.Context) (timerState, error) {
	sys, err := h.systemd(ctx)
	if err != nil {
		return timerState{}, err
	}
	defer sys.close()
	return sys.timer(ctx, upgradeTimer)
}

// stampAt is the upgrade stamp's modification time, zero when there is
// none.
func (h *host) stampAt() (time.Time, error) {
	fi, err := h.stat(upgradeStamp)
	if isNotExist(err) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	return fi.ModTime(), nil
}

// olderThan is n installed packages older than their version in the
// suite's list, with the verb when verb is set.
func olderThan(n int, suite string, verb bool) string {
	// The ok's words: short, for it to fit the client's line.
	if n == 0 {
		return "no installed package is behind the " + suite + " list"
	}
	s, be, its := strconv.Itoa(n)+" installed packages", " are", "their"
	if n == 1 {
		s, be, its = "1 installed package", " is", "its"
	}
	if !verb {
		be = ""
	}
	return s + be + " older than " + its + " version in the " + suite + " list"
}

type securityList struct {
	suite            string
	date, validUntil time.Time
	// packages are the suite's Packages files, of every mirror of it;
	// held is each, from its file's name, and published each the
	// Release names not empty: component/binary-arch.
	packages        []string
	held, published map[string]bool
	// releases are the suite's InRelease or Release files, one a mirror,
	// each with its Date; other the stems of apt's other lists, none of
	// the suite (stemOfList).
	releases []heldRelease
	other    map[string]bool
}

// heldRelease is a Release file of apt's lists, by its name under /.
type heldRelease struct {
	name string
	date time.Time
}

// securityList reads the security suite's list, zero when apt holds
// none; its dates, not mtimes, which a failed apt update sets.
func (h *host) securityList() (securityList, error) {
	osr, err := h.readFile("/etc/os-release")
	if err != nil {
		return securityList{}, err
	}
	var codename string
	for _, line := range strings.Split(string(osr), "\n") {
		if v, ok := strings.CutPrefix(line, "VERSION_CODENAME="); ok {
			codename = strings.Trim(v, `"'`)
		}
	}
	if codename == "" {
		return securityList{}, fmt.Errorf("/etc/os-release names no VERSION_CODENAME")
	}
	l := securityList{suite: codename + "-security", held: map[string]bool{}, published: map[string]bool{}, other: map[string]bool{}}
	// A list is named after the suite as sources.list writes it, which
	// may be the alias, stable-security, or any name a mirror gives it:
	// its Codename field says which. A mirror that serves no InRelease
	// leaves its Release.
	names, err := fs.Glob(h.root, "var/lib/apt/lists/*_*Release")
	if err != nil {
		return l, err
	}
	for _, name := range names {
		b, err := fs.ReadFile(h.root, name)
		if err != nil {
			return l, err
		}
		r, err := releaseFields(b, l.suite)
		if err != nil {
			return l, fmt.Errorf("/%s: %w", name, err)
		}
		if r.codename != l.suite {
			l.other[stemOfList(name)] = true
			continue
		}
		prefix := name[:strings.LastIndex(name, "_")+1]
		packages, err := fs.Glob(h.root, prefix+"*_Packages*")
		if err != nil {
			return l, err
		}
		l.packages = append(l.packages, packages...)
		for _, p := range packages {
			comp, arch, _ := strings.Cut(strings.TrimPrefix(p, prefix), "_binary-")
			arch, _, _ = strings.Cut(arch, "_")
			l.held[strings.ReplaceAll(comp, "_", "/")+"/binary-"+arch] = true
		}
		for _, p := range r.published {
			l.published[p] = true
		}
		l.releases = append(l.releases, heldRelease{name, r.date})
		// Of two mirrors of the suite, the newer counts.
		if r.date.After(l.date) {
			l.date, l.validUntil = r.date, r.validUntil
		}
	}
	for _, r := range l.releases {
		delete(l.other, stemOfList(r.name))
	}
	return l, nil
}

type release struct {
	codename         string
	date, validUntil time.Time
	published        []string
}

// releaseFields are a Release's Codename, Date and Valid-Until, from
// its first paragraph naming a suite; dates parsed only for suite's:
// another release's dates are not this row's to fail on.
func releaseFields(b []byte, suite string) (release, error) {
	var r release
	ps, err := paragraphs(b, "Codename", "Suite", "Date", "Valid-Until")
	if err != nil {
		return r, err
	}
	for _, p := range ps {
		if p["Codename"] == "" && p["Suite"] == "" {
			continue
		}
		r.codename = p["Codename"]
		// Ubuntu's Codename is the release's, its Suite the pocket's.
		if p["Suite"] == suite {
			r.codename = suite
		}
		if r.codename != suite {
			return r, nil
		}
		// A Packages file the Release lists at size 0, as trixie-security
		// lists non-free's, apt does not store (measured); one listed
		// only compressed counts.
		plain, packed := map[string]bool{}, map[string]bool{}
		for _, line := range strings.Split(string(b), "\n") {
			f := strings.Fields(line)
			if len(f) != 3 || !strings.HasPrefix(line, " ") {
				continue
			}
			if dir, ext, ok := strings.Cut(f[2], "/Packages"); ok && ext == "" {
				plain[dir] = f[1] != "0"
			} else if ok && slices.Contains([]string{".xz", ".gz", ".bz2", ".lzma", ".lz4", ".zst"}, ext) {
				packed[dir] = true
			}
		}
		for dir := range packed {
			if _, ok := plain[dir]; !ok {
				plain[dir] = true
			}
		}
		for dir, listed := range plain {
			if listed {
				r.published = append(r.published, dir)
			}
		}
		if p["Date"] == "" {
			return r, fmt.Errorf("no Date field")
		}
		if r.date, err = time.Parse(time.RFC1123, p["Date"]); err != nil {
			return r, err
		}
		if v := p["Valid-Until"]; v != "" {
			r.validUntil, err = time.Parse(time.RFC1123, v)
		}
		return r, err
	}
	return r, nil
}

// olderThanSuite are the installed packages, as name:arch=version,
// whose version in the suite's lists dpkg orders above the installed
// one, and the lists the suite publishes that apt does not hold, of
// installed packages' component (their Section's prefix, or main) and
// architecture. apt's resolver is not asked: a hold, a pin, another
// source or a dependency changes what apt would install, not what is
// older. dpkg's status is read first, so a package a run installs
// before the stamp is read again is found still older, not left.
func (h *host) olderThanSuite(ctx context.Context, l securityList) ([]string, []string, error) {
	status, err := h.run(ctx, 10*time.Second, dpkgQuery, installedArgs...)
	if err != nil {
		return nil, nil, err
	}
	offered := map[string][]string{}
	for _, list := range l.packages {
		// apt-helper reads a list however apt stored it: plain, or .lz4
		// under Acquire::GzipIndexes (measured).
		out, err := h.run(ctx, 30*time.Second, aptHelper, "cat-file", "/"+list)
		if err != nil {
			return nil, nil, err
		}
		ps, err := paragraphs(out, "Package", "Architecture", "Version")
		if err != nil {
			return nil, nil, err
		}
		for _, p := range ps {
			k := p["Package"] + ":" + p["Architecture"]
			offered[k] = append(offered[k], p["Version"])
		}
	}
	var pkgs, noList []string
	installed, err := paragraphs(status, "Package", "Architecture", "Version", "Status", "Section")
	if err != nil {
		return nil, nil, err
	}
	native := ""
	for _, p := range installed {
		if p["Package"] == "dpkg" {
			native = p["Architecture"]
		}
	}
	for _, p := range installed {
		if st := strings.Fields(p["Status"]); len(st) != 3 || st[2] == "not-installed" || st[2] == "config-files" {
			continue
		}
		name, arch, v := p["Package"], p["Architecture"], p["Version"]
		comp, _, ok := strings.Cut(p["Section"], "/")
		if !ok {
			comp = "main"
		}
		k := comp + "/binary-" + arch
		if arch == "all" {
			k = comp + "/binary-" + native
		}
		if l.published[k] && !l.held[k] {
			noList = append(noList, k)
			continue
		}
		offers := offered[name+":"+arch]
		// An update may move a package between the native architecture
		// and all; apt takes either.
		if arch == native || arch == "all" {
			offers = slices.Concat(offered[name+":"+native], offered[name+":all"])
		}
		for _, o := range offers {
			if o == v {
				continue
			}
			below, err := h.versionBelow(ctx, v, o)
			if err != nil {
				return nil, nil, err
			}
			if below {
				pkgs = append(pkgs, name+":"+arch+"="+v)
				break
			}
		}
	}
	slices.Sort(pkgs)
	slices.Sort(noList)
	return pkgs, slices.Compact(noList), nil
}

// versionBelow is dpkg's answer to whether version a is below b.
func (h *host) versionBelow(ctx context.Context, a, b string) (bool, error) {
	_, err := h.run(ctx, 10*time.Second, dpkg, "--compare-versions", a, "lt", b)
	var exit interface{ ExitCode() int }
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return false, nil
	}
	return err == nil, err
}

// paragraphs are the keys' fields of each paragraph of a deb822 file.
func paragraphs(b []byte, keys ...string) ([]map[string]string, error) {
	var ps []map[string]string
	p := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		if sc.Text() == "" {
			if len(p) > 0 {
				ps = append(ps, p)
				p = map[string]string{}
			}
			continue
		}
		if k, v, ok := strings.Cut(sc.Text(), ": "); ok && slices.Contains(keys, k) {
			p[k] = v
		}
	}
	return append(ps, p), sc.Err()
}

// window is the window row, a fact.
func (h *host) window(ctx context.Context) result {
	const row = wire.HealthWindow
	t, err := h.upgradeTimer(ctx)
	if err != nil {
		return h.couldNotTell(row, "could not read "+upgradeTimer, err)
	}
	says := upgradeTimer + " does not fire again"
	switch {
	case t.state == "running":
		says = upgradeTimer + " fired at " + stamp(t.fired) + ", and its run is under way"
	case t.state == "waiting" && !t.next.IsZero():
		says = upgradeTimer + " fires next at " + stamp(t.next)
	case t.state == "waiting":
		says = upgradeTimer + " waits to fire, at no time of day"
	}
	keys, err := h.aptKeys(ctx, rebootKey+"/b", withUsersKey+"/b", rebootTimeKey)
	if err != nil {
		return h.couldNotTell(row, "could not read apt's configuration", err)
	}
	if keys[rebootKey+"/b"] != "true" {
		return fact(says + "; Automatic-Reboot is off")
	}
	says += "; Automatic-Reboot is on"
	// unattended-upgrade reads it as true when unset.
	if keys[withUsersKey+"/b"] == "false" {
		says += ", not while a user is logged in"
	}
	// unattended-upgrade gives it to shutdown -r, which reads hh:mm in
	// the box's zone, or +m as minutes from then.
	if at := keys[rebootTimeKey]; at != "" && at != "now" {
		says += ", at shutdown's time " + strconv.Quote(clip(at))
		if strings.Contains(at, ":") {
			says += ", in the box's zone"
		}
		return fact(says)
	}
	return fact(says + ", with no time: as a run that needs one ends")
}

// periodic is an APT::Periodic interval as check_stamp in
// apt.systemd.daily reads it: a number with s, m, h or d (days when
// none), counted in whole days from the stamp's midnight. 0 for
// "always" and for what it cannot read.
func periodic(v string) time.Duration {
	unit := 24 * time.Hour
	for suffix, d := range map[string]time.Duration{"s": time.Second, "m": time.Minute, "h": time.Hour, "d": 24 * time.Hour} {
		if n, ok := strings.CutSuffix(v, suffix); ok {
			v, unit = n, d
			break
		}
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0
	}
	days := (time.Duration(n)*unit + 24*time.Hour - 1) / (24 * time.Hour)
	return days * 24 * time.Hour
}

// aptKeys asks apt for keys as apt reads them: whatever their case, and
// one ending /b as apt's boolean, "true" or "false" (as apt_pkg's
// find_b, measured). A key not set is absent.
func (h *host) aptKeys(ctx context.Context, keys ...string) (map[string]string, error) {
	args := []string{"shell"}
	for i, k := range keys {
		args = append(args, "K"+strconv.Itoa(i), k)
	}
	out, err := h.run(ctx, 10*time.Second, aptConfig, args...)
	if err != nil {
		return nil, err
	}
	got := map[string]string{}
	for _, line := range strings.Split(string(out), "\n") {
		name, v, ok := strings.Cut(line, "=")
		i, err := strconv.Atoi(strings.TrimPrefix(name, "K"))
		if ok && err == nil && i >= 0 && i < len(keys) && len(v) >= 2 {
			got[keys[i]] = strings.ReplaceAll(v[1:len(v)-1], `'\''`, "'")
		}
	}
	return got, nil
}

const (
	periodicKey   = "APT::Periodic::Unattended-Upgrade"
	enableKey     = "APT::Periodic::Enable"
	rebootKey     = "Unattended-Upgrade::Automatic-Reboot"
	rebootTimeKey = "Unattended-Upgrade::Automatic-Reboot-Time"
	withUsersKey  = "Unattended-Upgrade::Automatic-Reboot-WithUsers"
)

func fact(says string) result { return result{state: wire.HealthFact, says: says} }
