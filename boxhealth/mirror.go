package boxhealth

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.uber.org/zap"

	"github.com/smallhoursorg/motel/liveswap/wire"
)

const (
	// probeDir is the mirror probe's own apt directory, under the unit's
	// private /tmp (PrivateTmp=true): the reader writes nothing outside
	// it. It goes with each restart, and the next probe fetches the list
	// whole.
	probeDir = "/tmp/motel-apt-probe"
	// probeTimeout is past apt's own bounds under the probe's options: a
	// silent server is 20 s (two connects of 10 s, no retry), a resolver
	// that does not answer 4 s. apt bounds no server that keeps sending:
	// this kill does. It leaves half the row's minute to its other reads.
	probeTimeout = 30 * time.Second
)

// probeConf is the probe's APT_CONFIG. Read before any of the host's
// configuration, it points apt away from all of it, so no hook of the
// host's (APT::Update::*-Invoke, a Proxy-Auto-Detect program) runs as
// moteld's account; it fetches only each source's InRelease, and exits
// 100 on any fetch or verification that fails, which it otherwise does
// not. A release's Suite moves at each Debian release: apt would refuse
// the change at every probe until the lists were removed, and the probe
// reads no field but Date and Codename.
const probeConf = `Dir::Etc::Main "/dev/null";
Dir::Etc::Parts "%[1]s/apt.conf.d";
Dir::Etc::SourceList "/dev/null";
Dir::Etc::SourceParts "%[1]s/sources";
Dir::State::Lists "%[1]s/lists";
Dir::Cache "%[1]s/cache";
Dir::Cache::pkgcache "";
Dir::Cache::srcpkgcache "";
#clear Acquire::IndexTargets;
APT::Update::Error-Mode "any";
Acquire::AllowReleaseInfoChange "true";
Acquire::http::Timeout "10";
Acquire::https::Timeout "10";
Acquire::Retries "0";
`

// mirror asks the suite's mirrors for their list, as apt-get update
// would, into the probe's own directory, and sets each beside the one
// apt holds of the same name. It is a clause for the row's list, and
// newest when every list apt holds is dated at or after the one its
// mirror serves, and apt holds a list of each mirror of the suite the
// probe got one from. A probe that fails is said and logged, and is
// never newest.
func (h *host) mirror(ctx context.Context, l securityList) (string, bool) {
	// The row says why, short, so that it fits the client's line after
	// the names; the journal has err whole.
	said := func(source, why string, err error) (string, bool) {
		h.log().Warn("box health: the security mirror could not be asked", zap.String("row", wire.HealthSecurityUpdates), zap.Error(err))
		if source == "" {
			source = "its mirror"
		}
		return "; " + cut(source, 40) + " could not be asked: " + cut(why, 60), false
	}
	failed := func(err error) (string, bool) { return said("", err.Error(), err) }
	conf, err := h.run(ctx, 10*time.Second, aptConfig, "dump", "Acquire::http", "Acquire::https")
	if err != nil {
		return failed(err)
	}
	proxy, detect := proxyOf(conf)
	if detect != "" {
		return "; its mirror was not asked, as apt's configuration sets " + detect, false
	}
	targets, err := h.run(ctx, 10*time.Second, aptGet, "indextargets")
	if err != nil {
		return failed(err)
	}
	all, err := h.run(ctx, 10*time.Second, aptGet, "indextargets", "--no-release-info")
	if err != nil {
		return failed(err)
	}
	sources := sourcesOf(targets, all, l.suite)
	if sources == "" {
		return "; its mirror was not asked: apt-get indextargets names no source of the " + l.suite + " suite", false
	}
	if err := h.privateApt(sources, proxy); err != nil {
		return failed(err)
	}
	out, errOut, err := h.update(ctx, probeTimeout, []string{"RES_OPTIONS=timeout:2 attempts:1", "APT_CONFIG=" + h.probeDir + "/apt.conf"}, aptGet, "update")
	if source, why, whole := updateFailed(out, errOut, err); whole != "" {
		// The journal has apt's lines whole.
		var lines []string
		for _, line := range strings.Split(string(out)+"\n"+string(errOut), "\n") {
			if line = strings.TrimSpace(line); line != "" {
				lines = append(lines, line)
			}
		}
		return said(source, why, fmt.Errorf("%s; apt-get update said: %s", whole, strings.Join(lines, " | ")))
	}

	var behind []string
	probed := os.DirFS(h.probeDir)
	pairs := map[string]bool{}
	for _, held := range l.releases {
		// apt names a list after its source's URI and suite as written:
		// held and fetched pair by that stem, whichever of InRelease or
		// Release each mirror serves.
		stem := path.Base(held.name[:strings.LastIndex(held.name, "_")+1])
		pairs[stem] = true
		mirror := mirrorOf(stem)
		var served time.Time
		for _, name := range []string{stem + "InRelease", stem + "Release"} {
			b, err := fs.ReadFile(probed, "lists/"+name)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return failed(err)
			}
			r, err := releaseFields(b, l.suite)
			if err == nil && r.codename != l.suite {
				err = errors.New("names no " + l.suite)
			}
			if err != nil {
				return failed(fmt.Errorf("%s: %w", name, err))
			}
			if r.date.After(served) {
				served = r.date
			}
		}
		switch {
		case served.IsZero():
			return "; " + mirror + ": the probe stored no list of its name", false
		// apt keeps the newer list it holds when a mirror serves an older
		// one: this one was served, perhaps not at this read.
		case served.After(held.date):
			behind = append(behind, mirror+" has served a newer one, made "+stamp(served))
		}
	}
	// A list of the suite from a source whose Release apt does not hold:
	// the host's update of it failed.
	names, err := fs.Glob(probed, "lists/*Release")
	if err != nil {
		return failed(err)
	}
	for _, name := range names {
		b, err := fs.ReadFile(probed, name)
		if err != nil {
			return failed(err)
		}
		stem := path.Base(name[:strings.LastIndex(name, "_")+1])
		r, err := releaseFields(b, l.suite)
		switch {
		case pairs[stem]:
		case err != nil:
			return failed(fmt.Errorf("%s: %w", path.Base(name), err))
		case r.codename != l.suite:
		default:
			behind = append(behind, mirrorOf(stem)+" serves one apt does not hold")
		}
	}
	switch {
	case len(behind) > 0:
		return "; " + strings.Join(behind, "; "), false
	case len(l.releases) == 1:
		return ", and its mirror serves none newer", true
	}
	return ", and its " + strconv.Itoa(len(l.releases)) + " mirrors serve none newer", true
}

// mirrorOf is a mirror's name from its list's stem.
func mirrorOf(stem string) string {
	m, _, _ := strings.Cut(stem, "_dists_")
	return strings.ReplaceAll(m, "_", "/")
}

// rowReason is apt's reason without what the row says by other words: a
// sub-process's preamble, a URI, a quoted repository and runs of spaces.
func rowReason(s string) string {
	if _, after, ok := strings.Cut(s, "error message is: "); ok {
		s = after
	}
	var kept []string
	quoted := false
	for _, w := range strings.Fields(s) {
		quoted = quoted || strings.HasPrefix(w, "'")
		if !quoted && !strings.Contains(w, "://") {
			kept = append(kept, w)
		}
		quoted = quoted && !strings.HasSuffix(w, "'")
	}
	return strings.Join(kept, " ")
}

// proxyOf is, of apt-config dump's lines, the host's Acquire::http(s)
// proxies, to carry into the probe's configuration, and a
// Proxy-Auto-Detect key set, which names a program the probe does not
// run. apt's keys are of any case.
func proxyOf(dump []byte) (proxy, detect string) {
	var keep []string
	for _, line := range strings.Split(string(dump), "\n") {
		key, value, _ := strings.Cut(line, " ")
		k := strings.ToLower(key)
		for _, scheme := range []string{"acquire::http::", "acquire::https::"} {
			name, ok := strings.CutPrefix(k, scheme)
			switch {
			case !ok:
			case name == "proxy" || strings.HasPrefix(name, "proxy::"):
				keep = append(keep, line)
			case (name == "proxy-auto-detect" || name == "proxyautodetect") && value != `"";` && detect == "":
				detect = key
			}
		}
	}
	if len(keep) == 0 {
		return "", detect
	}
	return strings.Join(keep, "\n") + "\n", detect
}

// sourcesOf is a deb822 sources file of the host's sources of suite,
// from apt-get indextargets' own deb822 output: --format prints a field
// apt has no value for as its placeholder, and an inline key's lines
// apart. One entry for each URI, suite as written and Signed-By, with
// its components. indextargets names a source with its Release's fields
// only once apt holds that Release.
func sourcesOf(targets, all []byte, suite string) string {
	type entry struct{ uri, release, signedBy string }
	var order []entry
	comps := map[entry][]string{}
	held := map[[2]string]bool{}
	for _, p := range stanzas(targets) {
		held[[2]string{p["Repo-URI"], p["Release"]}] = true
	}
	// A source whose Release apt does not hold could be of any suite:
	// asked too, with what its key is not known (--no-release-info gives
	// none), so that a mirror of the suite apt failed to update is seen.
	for _, p := range slices.Concat(stanzas(targets), stanzas(all)) {
		// A flat source (its suite a path) is never the suite: one with no
		// Release file apt never holds one of.
		if p["Target-Of"] != "deb" || strings.HasSuffix(p["Release"], "/") || (p["Codename"] != suite && p["Suite"] != suite && held[[2]string{p["Repo-URI"], p["Release"]}]) {
			continue
		}
		e := entry{p["Repo-URI"], p["Release"], p["Signed-By"]}
		if _, ok := comps[e]; !ok {
			order = append(order, e)
		}
		if c := p["Component"]; c != "" && !slices.Contains(comps[e], c) {
			comps[e] = append(comps[e], c)
		}
	}
	var b strings.Builder
	for _, e := range order {
		fmt.Fprintf(&b, "Types: deb\nURIs: %s\nSuites: %s\n", e.uri, e.release)
		if len(comps[e]) > 0 {
			fmt.Fprintf(&b, "Components: %s\n", strings.Join(comps[e], " "))
		}
		if e.signedBy != "" {
			fmt.Fprintf(&b, "Signed-By: %s\n", e.signedBy)
		}
		b.WriteString("\n")
	}
	return b.String()
}

// stanzas are a deb822 file's paragraphs, each field's value whole: a
// line that starts with a space or tab goes on the field before it,
// as it stands.
func stanzas(b []byte) []map[string]string {
	var ps []map[string]string
	p, last := map[string]string{}, ""
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "":
			if len(p) > 0 {
				ps = append(ps, p)
			}
			p, last = map[string]string{}, ""
		case line[0] == ' ' || line[0] == '\t':
			if last != "" {
				p[last] += "\n" + line
			}
		default:
			k, v, _ := strings.Cut(line, ":")
			last, p[k] = k, strings.TrimSpace(v)
		}
	}
	if len(p) > 0 {
		ps = append(ps, p)
	}
	return ps
}

// privateApt makes the probe's directory, moteld's alone, and writes its
// configuration and sources. A list there is the probe's answer only
// for the sources it was asked of: when they change, the lists go.
func (h *host) privateApt(sources, proxy string) error {
	dir := h.probeDir
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	// Without the unit's private /tmp another account could make it.
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !fi.IsDir() || fi.Mode().Perm() != 0o700 || !ownedBySelf(fi) {
		return fmt.Errorf("%s is not a directory of moteld's own, mode 0700", dir)
	}
	if was, err := fs.ReadFile(os.DirFS(dir), "sources/security.sources"); err != nil || string(was) != sources {
		if err := os.RemoveAll(filepath.Join(dir, "lists")); err != nil {
			return err
		}
	}
	for _, d := range []string{"lists/partial", "cache", "sources", "apt.conf.d"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o700); err != nil {
			return err
		}
	}
	for name, data := range map[string]string{
		"apt.conf":                     fmt.Sprintf(probeConf, dir),
		"apt.conf.d/50host-proxy.conf": proxy,
		"sources/security.sources":     sources,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
			return err
		}
	}
	return nil
}

// updateFailed is why apt-get update failed, whole empty when it did
// not: its first Err: line, else its first E: line, else the run's
// error, else its first W: line. source is the source it names, its URI
// without the scheme, and why the reason, without what names the
// source: the line under Err:, or rowReason's.
func updateFailed(stdout, stderr []byte, err error) (source, why, whole string) {
	first := func(b []byte, prefix string) (string, string) {
		lines := strings.Split(string(b), "\n")
		for i, line := range lines {
			if !strings.HasPrefix(line, prefix) {
				continue
			}
			if i+1 < len(lines) && strings.HasPrefix(lines[i+1], " ") {
				return line, strings.TrimSpace(lines[i+1])
			}
			return line, ""
		}
		return "", ""
	}
	// Err:1 http://deb.debian.org/debian-security trixie-security InRelease
	if line, under := first(stdout, "Err:"); line != "" {
		f := strings.Fields(line)
		if len(f) >= 3 {
			source = noScheme(f[1])
		}
		return source, rowReason(cmp.Or(under, line)), line + " " + under
	}
	line, _ := first(stderr, "E: ")
	if line == "" && err != nil {
		return "", err.Error(), err.Error()
	}
	if line == "" {
		if line, _ = first(stderr, "W: "); line == "" {
			return "", "", ""
		}
	}
	// E: The repository 'http://… trixie-security Release' is not signed.
	if _, q, ok := strings.Cut(line, "'"); ok {
		q, _, _ = strings.Cut(q, "'")
		if f := strings.Fields(q); len(f) >= 1 {
			source = noScheme(f[0])
		}
	}
	return source, rowReason(line), line
}

// noScheme is a URI without its scheme.
func noScheme(uri string) string {
	if _, rest, ok := strings.Cut(uri, "://"); ok {
		return rest
	}
	return uri
}
