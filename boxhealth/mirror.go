package boxhealth

import (
	"bytes"
	"context"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.uber.org/zap"

	"github.com/smallhoursorg/motel/liveswap/wire"
)

// The probe's answer on its stdout: "exit N", then frames, each "file
// NAME SIZE" and SIZE bytes: apt-get update's stdout, its stderr, then
// the start of each list file in the probe's lists. A probe that is not
// apt's can write anything there: these bound what moteld takes of it.
const (
	// answerMax is the whole answer: three stock lists are 25 kB.
	answerMax = 1 << 20
	// frameMax is one frame; the script sends a list's first 8 kB,
	// which hold the fields read.
	frameMax = 64 << 10
	listsMax = 256
)

// probeAnswer is the probe's answer, framed.
type probeAnswer struct {
	exit           int
	stdout, stderr string
	lists          map[string][]byte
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
	n, err := strconv.Atoi(strings.TrimPrefix(head, "exit "))
	if !strings.HasPrefix(head, "exit ") || err != nil || n < 0 || n > 255 {
		return a, fmt.Errorf("the probe's answer begins %q, not with apt-get's exit", cut(head, 40))
	}
	a.exit = n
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
		case i == 0 && f[1] == "stdout":
			a.stdout = string(body)
		case i == 1 && f[1] == "stderr":
			a.stderr = string(body)
		case i >= 2 && i < 2+listsMax && strings.HasSuffix(f[1], "Release") && !strings.Contains(f[1], "/") && !dup:
			a.lists[f[1]] = body
		default:
			return a, fmt.Errorf("the probe's answer holds a frame %q out of place", cut(f[1], 40))
		}
	}
	if i < 2 {
		return a, fmt.Errorf("the probe's answer holds %d of apt-get's two outputs", i)
	}
	return a, nil
}

// apt-get update's lines that name a source: by its URI as written
// less a user and password, and its suite as written. A cdrom's URI
// holds spaces.
const uriPattern = `(cdrom://\[[^\]]*\]\S*|\S+)`

var (
	aptLine     = regexp.MustCompile(`^(Hit|Get|Ign|Err):\d+ ` + uriPattern + ` (\S+) (?:InRelease|Release|Release\.gpg)(?: |$)`)
	namesSource = []*regexp.Regexp{
		regexp.MustCompile(`repository '` + uriPattern + ` (\S+) (?:InRelease|Release)'`),
		regexp.MustCompile(`(?:GPG error|OpenPGP signature verification failed): ` + uriPattern + ` (\S+) (?:InRelease|Release)`),
		regexp.MustCompile(`(?:Failed to fetch|Release file for) (\S+?)/dists/([^/\s]+)/(?:InRelease|Release)`),
		regexp.MustCompile(`(?:Failed to fetch|Release file for) (\S+?/)(\./?)(?:InRelease|Release)`),
	}
	// A warning on a list apt took, such as sqv's "Policy will reject
	// signature within a year": a list it refused has its Err: line.
	warnsSource = regexp.MustCompile(`^W: (\S+?)/dists/([^/\s]+)/(?:InRelease|Release): `)
)

// indexSummary is the line apt adds to any failure; it names nothing.
const indexSummary = "Some index files failed to download. They have been ignored, or old ones used instead."

// mirror asks the box's sources, as apt-get update would, from a unit
// of its own (probeunit.go), and sets what each answered beside the
// lists apt holds. It is a clause for the row's list, and newest when
// every list apt holds of the suite is dated at or after the one its
// source serves (DESIGN-boxhealth.md, "The mirror probe"). A probe that
// fails is said and logged, and is never newest.
func (h *host) mirror(ctx context.Context, l securityList) (string, bool) {
	failed := func(why string, err error, lines ...zap.Field) (string, bool) {
		h.log().Warn("box health: the security mirror could not be asked", append(lines, zap.String("row", wire.HealthSecurityUpdates), zap.Error(err))...)
		return "; its mirror could not be asked: " + cut(why, 60), false
	}
	conf, err := h.run(ctx, 10*time.Second, aptConfig, "dump", "Acquire::http", "Acquire::https")
	if err != nil {
		return failed(err.Error(), err)
	}
	proxy, detect := proxyOf(conf)
	if detect != "" {
		return "; its mirror was not asked, as apt's configuration sets " + detect, false
	}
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
		lines = append(lines, zap.String("apt", cut(a.stdout, 4096)+cut(a.stderr, 4096)))
		h.log().Warn("box health: the security mirror could not be asked", append(lines, zap.String("row", wire.HealthSecurityUpdates), zap.String("says", strings.Join(says, "; ")))...)
	}
	if len(says) > 0 {
		return "; " + strings.Join(says, "; "), false
	}
	mirrors := map[string]bool{}
	for _, r := range l.releases {
		mirrors[stemOfList(r.name)] = true
	}
	if len(mirrors) == 1 {
		return ", and its mirror serves none newer", true
	}
	return ", and its " + strconv.Itoa(len(mirrors)) + " mirrors serve none newer", true
}

// judge is the probe's rule over its answer and the lists apt holds:
// none said, the lists are the newest. bad is a source, or the probe,
// that failed. Only apt's lines say which source answered: a failed
// run leaves its lists as they were.
func judge(l securityList, a probeAnswer) (says []string, bad bool) {
	asked := func(source, why string) ([]string, bool) {
		return []string{source + " could not be asked: " + cut(why, 60)}, true
	}
	if a.exit != 0 && a.exit != 100 {
		return asked("its mirror", "apt-get update exited "+strconv.Itoa(a.exit))
	}
	type source struct {
		uri, suite, why  string
		answered, failed bool
	}
	sources := map[string]*source{}
	var order []string
	var shared string
	note := func(uri, suite string) *source {
		uri = strings.TrimSuffix(uri, "/")
		stem := stemOf(uri, suite)
		s := sources[stem]
		switch {
		case s == nil:
			s = &source{uri: uri, suite: suite}
			sources[stem] = s
			order = append(order, stem)
		// apt's name drops the scheme, user and password: two sources
		// of one name write one list.
		case s.uri != uri || s.suite != suite:
			shared = uri
		}
		return s
	}
	out := strings.Split(a.stdout, "\n")
	for i, line := range out {
		m := aptLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		s := note(m[2], m[3])
		switch m[1] {
		case "Hit", "Get":
			s.answered = true
		case "Err":
			s.failed = true
			if i+1 < len(out) && strings.HasPrefix(out[i+1], " ") && s.why == "" {
				s.why = rowReason(out[i+1])
			}
		}
	}
	for _, line := range strings.Split(a.stderr, "\n") {
		if !strings.HasPrefix(line, "E: ") && !strings.HasPrefix(line, "W: ") || line[3:] == indexSummary {
			continue
		}
		if m := warnsSource.FindStringSubmatch(line); m != nil {
			note(m[1], m[2])
			continue
		}
		var m []string
		for _, re := range namesSource {
			if m = re.FindStringSubmatch(line); m != nil {
				break
			}
		}
		if m == nil {
			return asked("its mirror", rowReason(line))
		}
		s := note(m[1], m[2])
		s.failed = true
		if s.why == "" {
			s.why = rowReason(line)
		}
	}
	if shared != "" {
		return []string{cut(shared, 50) + " shares its list name with another source"}, true
	}
	failures := false
	for _, s := range sources {
		failures = failures || s.failed
	}
	if a.exit == 100 && !failures {
		return asked("its mirror", "apt-get update exited 100 and named no source")
	}

	held := map[string]time.Time{}
	for _, r := range l.releases {
		stem := stemOfList(r.name)
		if r.date.After(held[stem]) {
			held[stem] = r.date
		}
	}
	paired := map[string]bool{}
	for _, stem := range order {
		s := sources[stem]
		name := noScheme(s.uri)
		served, ofSuite, found, err := servedOf(a.lists, stem, l.suite)
		switch {
		// A source apt holds a list of, not of the suite, is no mirror of
		// it; without that list nothing tells.
		case s.failed && l.other[stem]:
		case s.failed:
			says, bad = append(says, cut(name, 36)+" could not be asked: "+cut(s.why, 36)), true
		case !s.answered:
		case err != nil:
			paired[stem] = true
			says, bad = append(says, cut(name, 36)+" could not be asked: its list "+cut(err.Error(), 30)), true
		case !found:
			paired[stem] = true
			says = append(says, cut(name, 36)+" gave the probe no list")
		case !ofSuite:
		case held[stem].IsZero():
			paired[stem] = true
			says = append(says, cut(name, 36)+" serves one apt does not hold")
		// apt keeps the newer list it holds when a mirror serves an older
		// one: this one was served, perhaps not at this read.
		case served.After(held[stem]):
			paired[stem] = true
			says = append(says, cut(name, 36)+" has served a newer one, made "+stamp(served))
		default:
			paired[stem] = true
		}
	}
	for _, r := range l.releases {
		stem := stemOfList(r.name)
		if s := sources[stem]; !paired[stem] && (s == nil || !s.failed) {
			paired[stem] = true
			says = append(says, cut(mirrorOf(stem), 36)+" gave the probe no list")
		}
	}
	return says, bad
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

// stemOf is apt's name of a source's lists before InRelease or Release
// (URItoFileName): its URI and suite as written, a flat one's suite a
// path, with no scheme, user or password, odd bytes quoted, and _ for /.
func stemOf(uri, suite string) string {
	base := strings.TrimSuffix(uri, "/") + "/"
	if !strings.HasSuffix(suite, "/") {
		suite = "dists/" + suite + "/"
	}
	base += suite
	if scheme, rest, ok := strings.Cut(base, ":"); ok && !strings.ContainsAny(scheme, "/[") {
		base = strings.TrimPrefix(rest, "//")
		if host, _, ok := strings.Cut(base, "/"); ok {
			if i := strings.LastIndexByte(host, '@'); i >= 0 {
				base = base[i+1:]
			}
		}
	}
	var b strings.Builder
	for i := 0; i < len(base); i++ {
		c := base[i]
		switch {
		case c == '/':
			b.WriteByte('_')
		case c <= 0x20 || c >= 0x7f || strings.IndexByte(`\|{}[]<>"^~_=!@#$%&*`, c) >= 0:
			fmt.Fprintf(&b, "%%%02x", c)
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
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
