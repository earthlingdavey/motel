package setup

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/smallhoursorg/motel/client/internal/local"
)

// The template's names (examples/box), which docs/first-deploy.md's
// table names too.
const (
	templateHost  = "deploy.example.com"
	templateApp   = "example.com"
	templateOwner = "your-org"
	// checkout is the box repository's directory, under the one setup
	// runs in.
	checkout = "motel-boxes"
)

// placeholder is docs/first-deploy.md's check for a name left from the
// template, comments aside: grep -En with the same expression.
var placeholder = regexp.MustCompile(`^([^#]*[^#A-Za-z0-9-])?(your-org|example\.com)([^A-Za-z0-9.-]|$)`)

// placeholders are the lines of a Caddyfile that still hold one.
func placeholders(b []byte) []string {
	var left []string
	for _, l := range strings.Split(string(b), "\n") {
		if placeholder.MatchString(l) {
			left = append(left, strings.TrimSpace(l))
		}
	}
	return left
}

// names are the operator's answers.
type names struct {
	app, host, owner string
	// key is the public key file, its full path.
	key string
}

// fill puts the names in the template's place: one pass, so a name
// that holds a template's name (example.com.au) is not filled again.
// It replaces names, not lines, so a line the template adds with the
// same names needs nothing here. The template names its repositories
// as setup does, motel-boxes and motel-example, under your-org/.
func (n names) fill(b []byte) []byte {
	return []byte(strings.NewReplacer(
		templateOwner+"/", n.owner+"/",
		templateHost, n.host,
		templateApp, n.app,
	).Replace(string(b)))
}

// holds says whether a filled Caddyfile names n: a checkout filled on
// an earlier run with other answers does not. Each name is matched
// whole: the box block's and the app's repository claims, and the two
// sites' lines.
func (n names) holds(b []byte) bool {
	s := string(b)
	return strings.Contains(s, " "+n.owner+"/"+checkout+"\n") && strings.Contains(s, " "+n.owner+"/"+appCheckout+"\n") && strings.Contains(s, "\n"+n.host+" {\n") && strings.Contains(s, "\n"+n.app+" {\n")
}

// otherSigner is the first signer line of file whose key is not the
// one in pub, by its principal: "" when there is none, or a file cannot
// be read (signer add then says why).
func otherSigner(file, pub string) string {
	b, err := os.ReadFile(file) //nolint:gosec // G304: the box's Caddyfile in ./motel-boxes
	if err != nil {
		return ""
	}
	k, err := os.ReadFile(pub) //nolint:gosec // G304: the key the operator named
	if err != nil {
		return ""
	}
	key := strings.Fields(string(k))
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Fields(l)
		if len(f) >= 4 && f[0] == "signer" && (len(key) < 2 || f[3] != key[1]) {
			return f[1]
		}
	}
	return ""
}

// tree is the checkout as setup finds it.
type tree struct {
	dir string
	// exists and empty: an empty directory is written into, as motel
	// template writes into one.
	exists, empty bool
	// git: the directory is a repository of its own.
	git bool
	// box is the one directory at the top that holds a Caddyfile, ""
	// when there is none; boxes counts them.
	box   string
	boxes int
}

func readTree(dir string) (tree, error) {
	t := tree{dir: dir}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return t, nil
	}
	if err != nil {
		return t, err
	}
	t.exists, t.empty = true, len(entries) == 0
	for _, e := range entries {
		name := e.Name()
		if name == ".git" {
			t.git = true
			continue
		}
		if !local.IsHostname(name) || !strings.Contains(name, ".") {
			continue
		}
		if fi, err := os.Stat(filepath.Join(dir, name, "Caddyfile")); err == nil && fi.Mode().IsRegular() {
			t.box = name
			t.boxes++
		}
	}
	return t, nil
}

// siteLine is a site block's first line at the left margin, as the
// template's app site is.
var siteLine = regexp.MustCompile(`(?m)^([a-z0-9.-]+) \{$`)

// ownerLine is the box block's repository claim.
var ownerLine = regexp.MustCompile(`(?m)claim repository ([A-Za-z0-9-]+)/` + checkout + `$`)

// audienceLine is a deploy_trust audience: the app's is the deploy
// host.
var audienceLine = regexp.MustCompile(`(?m)^\s*audience ([a-z0-9.-]+)$`)

// defaults are the answers an earlier run left in the checkout, read
// back so a run again asks with them: from a file filled, whether or
// not its directory was named for the deploy host yet.
func (t tree) defaults() (app, host, owner string) {
	if t.box == "" {
		return "", "", ""
	}
	if t.box != templateHost {
		host = t.box
	}
	b, err := os.ReadFile(filepath.Join(t.dir, t.box, "Caddyfile"))
	if err != nil || len(placeholders(b)) > 0 {
		return "", host, ""
	}
	for _, m := range audienceLine.FindAllStringSubmatch(string(b), -1) {
		// The box block's own audience is a word, motel.
		if t.box == templateHost && strings.Contains(m[1], ".") {
			host = m[1]
		}
	}
	for _, m := range siteLine.FindAllStringSubmatch(string(b), -1) {
		if m[1] != host {
			app = m[1]
			break
		}
	}
	if m := ownerLine.FindStringSubmatch(string(b)); m != nil {
		owner = m[1]
	}
	return app, host, owner
}
