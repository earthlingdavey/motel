package boxhealth

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.uber.org/zap"

	"github.com/smallhoursorg/motel/liveswap/wire"
)

// The probe's answer on its stdout: "exit U P", apt-get update's exit
// and apt-get --print-uris update's, then frames, each "file NAME SIZE"
// and SIZE bytes: --print-uris' stdout and stderr, update's stdout and
// stderr, then the start of each list file at the top of the probe's
// lists. A probe that is not apt's can write anything there: these
// bound what moteld takes of it.
const (
	// answerMax is the whole answer: three stock lists are 25 kB.
	answerMax = 1 << 20
	// frameMax is one frame; the script sends a list's first 8 kB,
	// which hold the fields read.
	frameMax = 64 << 10
	listsMax = 256
)

// probeEvery is how long a probe's answer stands for the row's ok: the
// probe fetches every source's release whole (DESIGN-boxhealth.md, "The
// mirror probe").
const probeEvery = 6 * time.Hour

// probeAnswer is the probe's answer, framed.
type probeAnswer struct {
	exit, urisExit                int
	uris, urisErr, stdout, stderr string
	lists                         map[string][]byte
}

// probeAsked is a probe's answer that failed nothing, when it was
// asked, and what it was asked with.
type probeAsked struct {
	at     time.Time
	with   string
	answer probeAnswer
}

// framed reads the probe's answer, refusing what the script does not
// write.
func framed(b []byte) (probeAnswer, error) {
	a := probeAnswer{lists: map[string][]byte{}}
	line := func() string {
		i := bytes.IndexByte(b, '\n')
		if i < 0 || i > 512 {
			return ""
		}
		s := string(b[:i])
		b = b[i+1:]
		return s
	}
	head := line()
	if _, err := fmt.Sscanf(head, "exit %d %d", &a.exit, &a.urisExit); err != nil || head != fmt.Sprintf("exit %d %d", a.exit, a.urisExit) ||
		a.exit < 0 || a.exit > 255 || a.urisExit < 0 || a.urisExit > 255 {
		return a, fmt.Errorf("the probe's answer begins %q, not with apt-get's exits", cut(head, 40))
	}
	outputs := []struct {
		name string
		to   *string
	}{{"uris", &a.uris}, {"uriserr", &a.urisErr}, {"stdout", &a.stdout}, {"stderr", &a.stderr}}
	i := 0
	for ; len(b) > 0; i++ {
		head = line()
		f := strings.Fields(head)
		size := -1
		if len(f) == 3 && f[0] == "file" {
			size, _ = strconv.Atoi(f[2])
		}
		if size < 0 || size > frameMax || size > len(b) {
			return a, fmt.Errorf("the probe's answer holds %q, not a frame", cut(head, 40))
		}
		body := b[:size]
		b = b[size:]
		_, dup := a.lists[f[1]]
		switch {
		case i < len(outputs) && f[1] == outputs[i].name:
			*outputs[i].to = string(body)
		case i >= len(outputs) && i < len(outputs)+listsMax && strings.HasSuffix(f[1], "Release") && !strings.Contains(f[1], "/") && !dup:
			a.lists[f[1]] = body
		default:
			return a, fmt.Errorf("the probe's answer holds a frame %q out of place", cut(f[1], 40))
		}
	}
	if i < len(outputs) {
		return a, fmt.Errorf("the probe's answer holds %d of apt-get's four outputs", i)
	}
	return a, nil
}

var (
	// printedURI is apt-get --print-uris update's line for each source:
	// the release it fetches first, and the name apt stores it by.
	printedURI = regexp.MustCompile(`^'([^']*)' (\S+)InRelease 0 ?$`)
	// errLine is apt-get update's line for a source that failed: its
	// URI as written less a user and password, and its suite as
	// written. A cdrom's URI holds spaces.
	errLine = regexp.MustCompile(`^Err:\d+ (cdrom://\[[^\]]*\]\S*|\S+) (\S+) (?:InRelease|Release|Release\.gpg)$`)
)

// mirror asks the box's sources, as apt-get update would, from a unit
// of its own (probeunit.go), at most every probeEvery, and sets what
// each served beside the lists apt holds. It is a clause for the row's
// list, and newest when every list apt holds of the suite is dated at
// or after the one its source served (DESIGN-boxhealth.md, "The mirror
// probe"). A probe that fails is said and logged, is never newest, and
// is asked again at the next read.
func (h *host) mirror(ctx context.Context, l securityList) (string, bool) {
	failed := func(why string, err error, lines ...zap.Field) (string, bool) {
		h.log().Warn("box health: the security mirror could not be asked", append(lines, zap.String("row", wire.HealthSecurityUpdates), zap.Error(err))...)
		return "; its mirror could not be asked: " + cut(why, 60), false
	}
	conf, err := h.run(ctx, 10*time.Second, aptConfig, "dump", "Acquire::http", "Acquire::https")
	if err != nil {
		return failed(err.Error(), err)
	}
	notAsked := func(why string, lines ...zap.Field) (string, bool) {
		says := "its mirror was not asked" + why
		h.log().Warn("box health: the security mirror was not asked", append(lines, zap.String("row", wire.HealthSecurityUpdates), zap.String("says", says))...)
		return "; " + says, false
	}
	proxy, detect := proxyOf(conf)
	if detect != "" {
		return notAsked(", as apt's configuration sets "+detect, zap.String("key", detect))
	}
	// The wall clock's: a monotonic reading stands still while the box
	// is suspended.
	now := h.now().Round(0)
	sources, away, unread := h.aptSources()
	if away != nil {
		return notAsked(": "+away.says(), zap.String("entry", "/"+away.entry), zap.String("target", away.target))
	}
	with := proxy + "\n" + sources
	if k := h.asked; k != nil && unread == nil && k.with == with && !k.at.After(now) && now.Sub(k.at) < probeEvery {
		if says, bad := judge(l, k.answer); !bad {
			return mirrorClause(l, says, k.at)
		}
	}
	h.asked = nil
	run, err := h.probe(ctx, proxy)
	if err != nil {
		return failed(err.Error(), err)
	}
	lines := []zap.Field{zap.String("job", run.job), zap.ByteString("stderr", run.errOut)}
	if run.job != "done" {
		err := fmt.Errorf("the probe's unit ended %s", run.job)
		return failed(err.Error(), err, lines...)
	}
	a, err := framed(run.out)
	if err != nil {
		return failed(err.Error(), err, lines...)
	}
	says, bad := judge(l, a)
	if bad {
		lines = append(lines, zap.String("apt", cut(a.urisErr, 2048)+cut(a.stdout, 4096)+cut(a.stderr, 4096)))
		h.log().Warn("box health: the security mirror could not be asked", append(lines, zap.String("row", wire.HealthSecurityUpdates), zap.String("says", strings.Join(says, "; ")))...)
		return "; " + strings.Join(says, "; "), false
	}
	h.asked = &probeAsked{at: now, with: with, answer: a}
	return mirrorClause(l, says, now)
}

// mirrorList is a mirror+file: source's list of mirrors, as written in
// a sources file.
var mirrorList = regexp.MustCompile(`mirror\+file:(/[^\s\]]+)`)

// sourceAway is a sources entry the probe would not read as the host's
// apt does: a link out of /etc/apt, to target, which the probe's unit
// does not see, or, with no target, one that does not resolve, which apt
// skips without a word.
type sourceAway struct{ entry, target string }

// says is the row's words for it, cut to fit the client's line.
func (s *sourceAway) says() string {
	entry := cut(strings.TrimPrefix(s.entry, "etc/apt/"), 40)
	if s.target == "" {
		return entry + " links to nothing"
	}
	return entry + " links out to " + cut(s.target, 32)
}

// aptSources reads what the probe's apt reads of the box's sources:
// sources.list, the .list and .sources entries of sources.list.d, links
// followed, and each mirror+file: list they name. sources is their
// bytes, which a kept answer was asked with; unread is a file not read,
// and no answer is reused. away is an entry the probe would not read as
// the host's apt does.
func (h *host) aptSources() (sources string, away *sourceAway, unread error) {
	var b strings.Builder
	read := func(name string) {
		data, err := h.readSmall(name)
		if err != nil {
			unread = err
		}
		fmt.Fprintf(&b, "%s %d\n%s\n", name, len(data), data)
	}
	names := []string{"etc/apt/sources.list"}
	entries, err := fs.ReadDir(h.root, "etc/apt/sources.list.d")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		unread = err
	}
	for _, e := range entries {
		if n := e.Name(); strings.HasSuffix(n, ".list") || strings.HasSuffix(n, ".sources") {
			names = append(names, "etc/apt/sources.list.d/"+n)
		}
	}
	for _, name := range names {
		real, err := h.resolve(name)
		if _, err := fs.Lstat(h.root, name); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		switch {
		case errors.Is(err, fs.ErrNotExist), errors.Is(err, errLinks):
			return "", &sourceAway{entry: name}, nil
		case err != nil:
			unread = err
			continue
		case !strings.HasPrefix(real, "etc/apt/"):
			return "", &sourceAway{entry: name, target: "/" + real}, nil
		}
		read(real)
	}
	for _, m := range mirrorList.FindAllStringSubmatch(b.String(), -1) {
		name := strings.TrimPrefix(path.Clean(m[1]), "/")
		real, err := h.resolve(name)
		switch {
		// A list named in a line commented out may be long gone.
		case errors.Is(err, fs.ErrNotExist):
			fmt.Fprintf(&b, "%s absent\n", name)
		case err != nil:
			unread = err
		default:
			read(real)
		}
	}
	return b.String(), nil, unread
}

var errLinks = errors.New("too many links")

// sourcesMax bounds each file aptSources reads.
const sourcesMax = 1 << 20

// readSmall reads a regular file of at most sourcesMax bytes: a pipe
// would hold the reader, and a device or a large file fill its memory.
func (h *host) readSmall(name string) ([]byte, error) {
	if fi, err := fs.Stat(h.root, name); err != nil {
		return nil, err
	} else if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("/%s is not a regular file", name)
	}
	f, err := h.root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close() //nolint:errcheck // read only
	data, err := io.ReadAll(io.LimitReader(f, sourcesMax+1))
	if err == nil && len(data) > sourcesMax {
		err = fmt.Errorf("/%s is larger than %d bytes", name, sourcesMax)
	}
	return data, err
}

// resolve is name, relative to the host's root, with every link in it
// followed, as the kernel follows them.
func (h *host) resolve(name string) (string, error) {
	done, rest := "", strings.Split(name, "/")
	for hops := 0; len(rest) > 0; {
		c := rest[0]
		rest = rest[1:]
		switch c {
		case "", ".":
			continue
		case "..":
			if done = path.Dir(done); done == "." {
				done = ""
			}
			continue
		}
		p := path.Join(done, c)
		fi, err := fs.Lstat(h.root, p)
		if err != nil {
			return "", err
		}
		if fi.Mode()&fs.ModeSymlink == 0 {
			done = p
			continue
		}
		if hops++; hops > 40 {
			return "", errLinks
		}
		target, err := fs.ReadLink(h.root, p)
		if err != nil {
			return "", err
		}
		if path.IsAbs(target) {
			done = ""
		}
		rest = append(strings.Split(strings.TrimPrefix(target, "/"), "/"), rest...)
	}
	return done, nil
}

// mirrorClause is the row's clause of what the probe asked at at found.
func mirrorClause(l securityList, says []string, at time.Time) (string, bool) {
	if len(says) > 0 {
		return "; " + strings.Join(says, "; "), false
	}
	mirrors := map[string]bool{}
	for _, r := range l.releases {
		mirrors[stemOfList(r.name)] = true
	}
	if len(mirrors) == 1 {
		return "; its mirror served none newer at " + stamp(at), true
	}
	return "; its " + strconv.Itoa(len(mirrors)) + " mirrors served none newer at " + stamp(at), true
}

// judge is the probe's rule over its answer and the lists apt holds:
// none said, the lists are the newest. bad is a source, or the probe,
// that failed. A source answered when its release is at the top of the
// probe's lists, which are empty before each probe: apt leaves a release
// it refused in partial/ alone. apt's lines only word a reason.
func judge(l securityList, a probeAnswer) (says []string, bad bool) {
	// The script runs apt-get update only after a clean --print-uris:
	// then a source may have answered.
	failed := func(why string) ([]string, bool) {
		return []string{"the probe's " + cut(why, 60)}, true
	}
	switch {
	// An unreadable sources file is only this: its sources are asked
	// for nothing.
	case a.urisExit != 0 || a.urisErr != "":
		first, _, _ := strings.Cut(strings.TrimSpace(a.urisErr), "\n")
		return []string{"its mirror could not be asked: " + cut(cmp.Or(rowReason(first), "apt-get --print-uris update exited "+strconv.Itoa(a.urisExit)), 60)}, true
	case a.exit != 0 && a.exit != 100:
		return failed("apt-get update exited " + strconv.Itoa(a.exit))
	}
	type target struct{ stem, uri string }
	var targets []target
	seen := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSuffix(a.uris, "\n"), "\n") {
		m := printedURI.FindStringSubmatch(line)
		switch {
		case line == "":
		case m == nil:
			return failed("apt-get --print-uris update printed " + strconv.Quote(cut(line, 30)))
		// apt's name drops the scheme, user and password: two sources
		// of one name would write one list.
		case seen[m[2]]:
			return []string{cut(sourceName(m[1]), 50) + " shares its list name with another source"}, true
		default:
			seen[m[2]] = true
			targets = append(targets, target{m[2], m[1]})
		}
	}
	held := map[string]time.Time{}
	for _, r := range l.releases {
		stem := stemOfList(r.name)
		if r.date.After(held[stem]) {
			held[stem] = r.date
		}
	}
	paired := map[string]bool{}
	missing := false
	for _, t := range targets {
		name := cut(sourceName(t.uri), 50)
		served, ofSuite, found, err := servedOf(a.lists, t.stem, l.suite)
		missing = missing || !found
		switch {
		// A source apt holds a list of, not of the suite, is no mirror of
		// it; without that list nothing tells.
		case !found && l.other[t.stem]:
		case !found:
			paired[t.stem] = true
			says, bad = append(says, name+" gave no list apt took: "+cut(reasonOf(a, t.uri), 36)), true
		case err != nil:
			paired[t.stem] = true
			says, bad = append(says, name+" gave a list not read: "+cut(err.Error(), 30)), true
		case !ofSuite:
		case held[t.stem].IsZero():
			paired[t.stem] = true
			says = append(says, name+" serves one apt does not hold")
		// apt keeps the newer list it holds when a mirror serves an older
		// one: this one was served, perhaps not at this read.
		case served.After(held[t.stem]):
			paired[t.stem] = true
			says = append(says, name+" has served a newer one, made "+stamp(served))
		default:
			paired[t.stem] = true
		}
	}
	// Under Error-Mode any apt exits 100 for a release it did not take:
	// one that came back explains none of it.
	if a.exit == 100 && !missing {
		return failed("apt-get update exited 100, and every list came back")
	}
	for _, r := range l.releases {
		if stem := stemOfList(r.name); !paired[stem] {
			paired[stem] = true
			says, bad = append(says, cut(mirrorOf(stem), 50)+" gave the probe no list"), true
		}
	}
	return says, bad
}

// reasonOf words why a source's release, at uri, did not come back:
// the line under apt's Err: line for it, else an E: line naming uri,
// else none. It never judges.
func reasonOf(a probeAnswer, uri string) string {
	out := strings.Split(a.stdout, "\n")
	for i, line := range out {
		if m := errLine.FindStringSubmatch(line); m != nil && releaseURI(m[1], m[2]) == uri && i+1 < len(out) && strings.HasPrefix(out[i+1], " ") {
			return rowReason(out[i+1])
		}
	}
	for _, line := range strings.Split(a.stderr, "\n") {
		if strings.HasPrefix(line, "E: ") && strings.Contains(line, uri) {
			return rowReason(line[3:])
		}
	}
	return "no list came back"
}

// releaseURI is where apt fetches a source's release, from its URI and
// suite as apt's lines write them: a flat source's suite is a path.
func releaseURI(uri, suite string) string {
	uri = strings.TrimSuffix(uri, "/") + "/"
	if strings.HasSuffix(suite, "/") {
		return uri + suite + "InRelease"
	}
	return uri + "dists/" + suite + "/InRelease"
}

// sourceName is a source's name in the row, from the URI of its
// release: no scheme, user, password or path from dists/ on.
func sourceName(uri string) string {
	// A flat source's release is at <URI>/./InRelease.
	uri = strings.TrimSuffix(strings.TrimSuffix(uri, "InRelease"), "./")
	if i := strings.LastIndex(uri, "/dists/"); i >= 0 {
		uri = uri[:i]
	}
	uri = strings.TrimSuffix(noScheme(uri), "/")
	if host, _, _ := strings.Cut(uri, "/"); !strings.HasPrefix(uri, "[") {
		if i := strings.LastIndexByte(host, '@'); i >= 0 {
			uri = uri[i+1:]
		}
	}
	return uri
}

// servedOf is the Date of the probe's list of a source, by its stem:
// the newer of InRelease and Release, of the suite or not.
func servedOf(lists map[string][]byte, stem, suite string) (date time.Time, ofSuite, found bool, err error) {
	for _, name := range []string{stem + "InRelease", stem + "Release"} {
		b, ok := lists[name]
		if !ok {
			continue
		}
		found = true
		r, err := releaseFields(b, suite)
		if err != nil {
			return date, false, true, err
		}
		if r.codename == suite {
			ofSuite = true
			if r.date.After(date) {
				date = r.date
			}
		}
	}
	return date, ofSuite, found, nil
}

// stemOfList is a list file's stem: its name to its last _.
func stemOfList(name string) string {
	name = path.Base(name)
	return name[:strings.LastIndex(name, "_")+1]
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
	return strings.Join(keep, "\n"), detect
}

// noScheme is a URI without its scheme.
func noScheme(uri string) string {
	if _, rest, ok := strings.Cut(uri, "://"); ok {
		return rest
	}
	return uri
}
