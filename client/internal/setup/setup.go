// Package setup is `motel setup root@<address>`: a fresh Debian 13 box
// made a motel box, its config repository written on the laptop and
// pushed to GitHub, and the example app deployed to it, as
// docs/first-deploy.md's steps 2 to 4 do by hand. It runs the
// operator's own ssh, git and gh, shows each command before it runs
// it, and keeps no state: every run reads what the box, the laptop and
// GitHub hold, and skips what is done.
//
// The commands are the page's: the blocks it shows are on the page
// byte for byte (TestPageHoldsTheCommands), and what runs is what it
// shows: a box's script goes to ssh's sh -s, a laptop's block to sh -c.
// The template and the signer line are the client's own, in process:
// motel template box and motel signer add.
package setup

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/smallhoursorg/motel/client/internal/local"
	"github.com/smallhoursorg/motel/client/internal/signers"
	"github.com/smallhoursorg/motel/client/internal/template"
	"github.com/smallhoursorg/motel/client/internal/termtext"
)

// Refused is a check that said no, or a name or answer that cannot be
// used: nothing after it ran.
type Refused struct{ Message string }

func (e *Refused) Error() string { return e.Message }

// Stopped is a command that failed, or the operator's answer to stop:
// what ran before it stays done, and a run again goes on from there.
type Stopped struct{ Message string }

func (e *Stopped) Error() string { return e.Message }

// Setup is one run of motel setup.
type Setup struct {
	// Target is root@<address> as typed.
	Target string
	// DryRun shows every command and runs only those that read.
	DryRun bool
	// Version is the client's release, whose moteld it installs.
	Version string
	// Dir is the working directory: the checkout is Dir/motel-boxes. Home
	// is the home directory.
	Dir, Home string
	Run       local.Runner
	Stdin     io.Reader
	Stdout    io.Writer
	Stderr    io.Writer
	// LookupHost resolves a name to its addresses.
	LookupHost func(ctx context.Context, host string) ([]string, error)
	// HTTP fetches the starter page.
	HTTP  *http.Client
	Sleep func(context.Context, time.Duration) error
	// Getenv reads the environment; nil is the process's.
	Getenv func(string) string

	in   *bufio.Reader
	host string // the target's address or name, after root@
	// login is the GitHub account gh is logged in as; protocol the one
	// git pushes to GitHub with, https or ssh, as gh is set.
	login, protocol string
}

// releaseRE is a release's version, as the box template's
// bin/install-moteld reads one.
var releaseRE = regexp.MustCompile(`^v?([0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?)$`)

// targetHost is what may follow root@: an address, or a name ssh
// resolves (its config's Host aliases included). It goes into a shell
// line, so nothing a shell reads as anything but a word.
var targetHost = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.:-]*$`)

// loginRE is a GitHub account's or organization's name. An account an
// enterprise manages has an underscore, and no GitHub-hosted runner
// for the repositories it owns, which the box repository's workflow
// needs: it is not one.
var loginRE = regexp.MustCompile(`^[A-Za-z0-9](-?[A-Za-z0-9])*$`)

// starter is the sentence moteld's packaged Caddyfile answers on :80
// until init (packaging/Caddyfile).
const starter = "moteld is running."

// Do runs it. A *Refused or *Stopped says why it ended early.
func (s *Setup) Do(ctx context.Context) error {
	m := releaseRE.FindStringSubmatch(s.Version)
	if m == nil {
		return &Refused{Message: "this motel is " + termtext.From(s.Version).String() + ", not a release: setup installs the moteld of motel's own release, so it runs from a released motel (client/README.md, Getting it)"}
	}
	rel := m[1]
	user, host, ok := strings.Cut(s.Target, "@")
	if !ok || user != "root" {
		return &Refused{Message: "setup logs in to the box as root: motel setup root@<the box's address>"}
	}
	if !targetHost.MatchString(host) {
		return &Refused{Message: "root@" + termtext.Quote(host).String() + " is not an address or a host name"}
	}
	s.host = host
	s.Run = githubOnly{s.Run}
	if s.Stdin == nil {
		s.Stdin = strings.NewReader("")
	}
	s.in = bufio.NewReader(s.Stdin)

	s.say("motel setup (experimental): a fresh Debian 13 box, its config repository on GitHub, and an app.")
	s.say("Each command is shown before it runs. Nothing is stored: if it stops, run it again,")
	s.say("and it goes on from what it finds.")
	if s.DryRun {
		s.say("--dry-run: the commands that change something are shown, not run.")
	}

	if err := s.laptop(ctx); err != nil {
		return err
	}
	f, err := s.box(ctx, rel)
	if err != nil {
		return err
	}
	if f.pushed() {
		s.say("")
		s.say("%s is set up already: it runs commit %s, from a signed push or moteld box baseline, not init. Its config moves", s.host, short(termtext.From(f.applied.SHA).String()))
		s.say("by signed commits pushed to its repository now (docs/after-first-deploy.md), not by setup.")
		s.say("If its app is not deployed yet, docs/first-deploy.md deploys it by hand: step 3's app files and repositories, then step 4.")
		return nil
	}

	dir := filepath.Join(s.Dir, checkout)
	t, err := readTree(dir)
	if err != nil {
		return &Refused{Message: "./" + checkout + ": " + termtext.From(err.Error()).String()}
	}
	if t.exists && !t.empty && t.box == "" {
		return &Refused{Message: "./" + checkout + " holds no box: setup writes the box repository there. Move it away, or run setup from another directory"}
	}
	if t.boxes > 1 {
		return &Refused{Message: "./" + checkout + " holds more than one box: adding a box to a repository is by hand (its README, More than one box)"}
	}
	head := ""
	if t.git {
		// init sends HEAD, and the push sends main: they must be one.
		if err := s.onMain(ctx, checkout, "commits to, sends to the box and pushes", "git -C "+checkout+" switch main, or with no main, git -C "+checkout+" switch -c main"); err != nil {
			return err
		}
		out, err := s.output(ctx, local.Cmd{Name: "git", Args: []string{"-C", checkout, "rev-parse", "-q", "--verify", "HEAD"}, Dir: s.Dir, Stderr: io.Discard})
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil {
			head = strings.TrimSpace(string(out))
		}
	}
	if head != "" && t.box == templateHost {
		return &Refused{Message: "./" + checkout + " has a commit that still names the template's deploy.example.com, as a clone of the template repository does: setup writes a repository of its own. Move ./" + checkout + " away, or go on by hand from docs/first-deploy.md, step 3"}
	}
	// A box set up by init may have taken a push since: a push of the
	// commit it runs changes nothing it records, so applied.json cannot
	// tell. Only the checkout whose commit it runs goes on.
	if f.applied != nil && f.applied.SHA != head && head != "" && s.follows(ctx, f.applied.SHA) {
		s.say("")
		s.say("The box runs commit %s, and ./%s's commit %s follows it: the box is set up, and a push", short(f.applied.SHA), checkout, short(head))
		s.say("sends the new commit to it (docs/after-first-deploy.md), not setup: git -C %s push -u origin main.", checkout)
		s.say("If its app is not deployed yet, docs/first-deploy.md deploys it by hand: step 3's app files and repositories, then step 4.")
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if f.applied != nil && f.applied.SHA != head {
		has := "has no commit"
		if head != "" {
			has = "is at " + short(head)
		}
		return &Refused{Message: "the box runs commit " + short(termtext.From(f.applied.SHA).String()) + " (" + termtext.From(f.applied.Path).String() + "), set up by init, and ./" + checkout + " here " + has + ": setup does not replace a box's config, which pushes may have kept since. Run setup again from the directory whose ./" + checkout + " made that commit; to replace the config on purpose, run docs/first-deploy.md's init block by hand"}
	}
	a, err := s.readApp(ctx)
	if err != nil {
		return err
	}
	n, err := s.ask(ctx, t)
	if err != nil {
		return err
	}
	if t.box != "" && t.box != templateHost && t.box != n.host {
		return &Refused{Message: "./" + checkout + " is the repository of " + t.box + ", not " + n.host + ": answer " + t.box + ", or move ./" + checkout + " away to start a new one"}
	}
	// Before GitHub is read for the owner's repositories: an owner
	// answered otherwise than the commit's is the answer to fix.
	if head != "" {
		// The commit's file: an edit not committed is said as itself, later.
		b, err := s.output(ctx, local.Cmd{Name: "git", Args: []string{"-C", checkout, "show", "HEAD:" + n.host + "/Caddyfile"}, Dir: s.Dir, Stderr: io.Discard})
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil || !n.holds(b) {
			return &Refused{Message: "./" + checkout + "'s commit does not hold " + n.host + "/Caddyfile with the names you gave: answer as you did before, or move ./" + checkout + " away to start a new one"}
		}
	}
	if err := s.names(ctx, f, n); err != nil {
		return err
	}
	boxRepo, appRepo, err := s.repositories(ctx, n, t, head, a)
	if err != nil {
		return err
	}

	if !f.runs(rel) {
		if err := s.install(ctx, rel); err != nil {
			return err
		}
	} else {
		s.skip("moteld %s is installed and running", rel)
	}
	// Until init the box answers on :80 with the starter page; a box
	// that answers otherwise serves a config of its own, which init
	// would replace.
	if f.applied == nil && (f.runs(rel) || !s.DryRun) {
		if err := s.starterPage(ctx, n); err != nil {
			return err
		}
	}

	head, err = s.repository(ctx, t, n, head)
	if err != nil {
		return err
	}
	appHead, err := s.appFiles(ctx, a, "host="+n.host)
	if err != nil {
		return err
	}
	if err := s.create(ctx, boxRepo, appRepo); err != nil {
		return err
	}
	if err := s.init(ctx, f, n, head); err != nil {
		return err
	}
	if err := s.publish(ctx, n, head, boxRepo); err != nil {
		return err
	}
	if err := s.deployApp(ctx, f, n, appHead, appRepo); err != nil {
		return err
	}
	s.say("")
	if s.DryRun {
		s.say("--dry-run: nothing was changed.")
		return nil
	}
	s.say("Done. https://%s/ runs the example app. Each push to %s/%s's main deploys it again,", n.app, n.owner, appCheckout)
	s.say("and each signed push to %s/%s's main changes the box's config (docs/after-first-deploy.md).", n.owner, checkout)
	return nil
}

func (s *Setup) say(format string, a ...any) { _, _ = fmt.Fprintf(s.Stdout, format+"\n", a...) }
func (s *Setup) ok(format string, a ...any)  { s.say("  ok  "+format, a...) }
func (s *Setup) skip(format string, a ...any) {
	s.say("  --  "+format, a...)
}

// show prints a command as it runs: its first line after "$ ", the
// rest under it.
func (s *Setup) show(block string) {
	for i, l := range strings.Split(strings.TrimSuffix(block, "\n"), "\n") {
		if i == 0 {
			s.say("  $ %s", l)
		} else {
			s.say("    %s", l)
		}
	}
}

// boxScript is how a script for the box is shown: ssh's command line,
// and the script as a here-document, which is what ssh is given.
func boxScript(args []string, script string) string {
	return "ssh " + strings.Join(args, " ") + " <<'EOF'\n" + script + "EOF"
}

// output runs a command that only reads, and returns what it printed.
func (s *Setup) output(ctx context.Context, c local.Cmd) ([]byte, error) {
	s.show(line(c))
	if c.Stderr == nil {
		c.Stderr = s.Stderr
	}
	return s.Run.Output(ctx, c)
}

func (s *Setup) laptop(ctx context.Context) error {
	s.say("")
	s.say("The laptop")
	out, err := s.output(ctx, local.Cmd{Name: "git", Args: []string{"--version"}, Dir: s.Dir})
	if local.NotInstalled(err) {
		return &Refused{Message: "git is not installed here: the box's config is a git repository"}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return &Refused{Message: "git --version: " + termtext.From(err.Error()).String()}
	}
	v := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(out)), "git version "))
	if !atLeast(v, 2, 34) {
		return &Refused{Message: "git " + termtext.From(v).String() + " cannot sign commits with an ssh key: it takes git 2.34 or later"}
	}
	s.ok("git %s", termtext.From(v))
	// ./motel-boxes, a repository of its own, may read another: checkEmail
	// reads that one before signer add.
	email := s.gitConfig(ctx, "user.email")
	if email == "" {
		return &Refused{Message: "git config user.email is not set: it names you on the box's signer line. Set it with git config --global user.email you@example.com"}
	}
	s.ok("git config user.email is set")
	if _, err := s.output(ctx, local.Cmd{Name: "ssh", Args: []string{"-V"}, Dir: s.Dir, Stderr: io.Discard}); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &Refused{Message: "ssh is not installed here, or does not run: setup logs in to the box with it"}
	}
	s.ok("ssh")
	return s.github(ctx)
}

// gitConfig reads one key of git's config: git config --get, or the
// command given before --get.
func (s *Setup) gitConfig(ctx context.Context, key string, cmd ...string) string {
	if len(cmd) == 0 {
		cmd = []string{"config"}
	}
	out, err := s.output(ctx, local.Cmd{Name: "git", Args: append(cmd, "--get", key), Dir: s.Dir, Stderr: io.Discard})
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// checkEmail checks the email signer add will name the signer by, as
// ./motel-boxes reads it: an email the init check reads as a placeholder
// left would stop the commit at init.
func (s *Setup) checkEmail(ctx context.Context) error {
	email := s.gitConfig(ctx, "user.email", "-C", checkout, "config")
	if ctx.Err() != nil {
		return ctx.Err()
	}
	switch {
	case email == "":
		return &Refused{Message: "git config user.email is not set in ./" + checkout + ": it names you on the box's signer line. Set it with git config --global user.email you@example.com"}
	case !signers.ValidPrincipal(email):
		return &Refused{Message: "git config user.email in ./" + checkout + " is " + termtext.Quote(email).String() + ", and a box takes letters, digits and . _ @ + - in a signer's name"}
	case placeholder.MatchString("signer " + email):
		return &Refused{Message: "git config user.email in ./" + checkout + " is " + email + ", which names example.com or your-org as the template's placeholders do: its signer line would read as a placeholder left, and init would not send it. Set your own with git config --global user.email"}
	}
	s.ok("%s, your name on the box's signer line", email)
	return nil
}

// signingKey is the .pub of the key an earlier run set the checkout to
// sign with, so a run again offers the same key.
func (s *Setup) signingKey(ctx context.Context) string {
	k := s.gitConfig(ctx, "user.signingkey", "-C", checkout, "config", "--local")
	if k == "" {
		return ""
	}
	k = s.expand(k)
	if !strings.HasSuffix(k, ".pub") {
		k += ".pub"
	}
	if fi, err := os.Stat(k); err != nil || !fi.Mode().IsRegular() {
		return ""
	}
	return k
}

// atLeast says whether version v is major.minor or later.
func atLeast(v string, major, minor int) bool {
	parts := strings.SplitN(v, ".", 3)
	if len(parts) < 2 {
		return false
	}
	a, err1 := strconv.Atoi(parts[0])
	b, err2 := strconv.Atoi(strings.TrimLeftFunc(parts[1], func(r rune) bool { return r < '0' || r > '9' }))
	if err1 != nil || err2 != nil {
		return false
	}
	return a > major || a == major && b >= minor
}

func (s *Setup) box(ctx context.Context, rel string) (facts, error) {
	s.say("")
	s.say("The box, read only")
	args := []string{"root@" + s.host, "sh", "-s"}
	s.show(boxScript(args, preflight))
	out, err := s.Run.Output(ctx, local.Cmd{Name: "ssh", Args: args, Stdin: []byte(preflight), Stderr: s.Stderr})
	if ctx.Err() != nil {
		return facts{}, ctx.Err()
	}
	if err != nil {
		return facts{}, &Refused{Message: "could not read the box over ssh as root@" + s.host + ": ssh says why above"}
	}
	f := readFacts(string(out))
	switch {
	case f.uid != "0":
		return f, &Refused{Message: "the session on the box is not root's (uid " + termtext.From(f.uid).String() + "): setup installs moteld as root"}
	case f.os != "debian 13":
		return f, &Refused{Message: "the box runs " + termtext.Quote(f.os).String() + ", and motel needs Debian 13 (docs/first-deploy.md, step 1): make the server again from a Debian 13 image"}
	case f.systemd < 257:
		return f, &Refused{Message: "the box's systemd is " + strconv.Itoa(f.systemd) + ", and each app's sandbox needs 257 or later, which Debian 13 has"}
	case f.arch != "amd64" && f.arch != "arm64":
		return f, &Refused{Message: "the box is " + termtext.Quote(f.arch).String() + ", and motel's releases are for amd64 and arm64"}
	case f.virt != "none":
		return f, &Refused{Message: "the box is a container (" + termtext.From(f.virt).String() + "), which cannot give each app the sandbox motel runs it in: make it a virtual machine, KVM for one (docs/first-deploy.md, step 1)"}
	}
	s.ok("root, Debian 13, systemd %d, %s, not a container", f.systemd, f.arch)
	if len(f.others) > 0 {
		return f, &Refused{Message: "something other than moteld listens on 80 or 443, which motel serves: " + termtext.From(strings.Join(f.others, "; ")).String() + ". Remove it, then run setup again"}
	}
	s.ok("80 and 443 free, or moteld's")
	if f.installed() && !f.runs(rel) && strings.ReplaceAll(f.version, "~", "-") != rel {
		return f, &Refused{Message: "the box has moteld " + termtext.From(f.version).String() + ", and this motel installs " + rel + ": a box on another release is upgraded by docs/upgrading.md, and set up with a motel of its release"}
	}
	if f.curl == "" && !f.runs(rel) {
		return f, &Refused{Message: "curl is not installed on the box, and the install fetches the release with it: apt-get install curl, as root there, then run setup again"}
	}
	if f.appliedBad {
		return f, &Refused{Message: "the box's /var/lib/motel-box/applied.json is not one setup can read: setup is for a box that init has not set up, or set up from this laptop"}
	}
	switch {
	case f.applied == nil && f.installed():
		s.skip("moteld %s installed; no box config yet", termtext.From(f.version))
	case f.applied == nil:
		s.skip("moteld not installed")
	case f.pushed():
		s.skip("the box runs commit %s, from a signed push", short(termtext.From(f.applied.SHA).String()))
	default:
		s.skip("the box runs commit %s, from init", short(termtext.From(f.applied.SHA).String()))
	}
	return f, nil
}

// follows says whether ./motel-boxes's HEAD descends from sha.
func (s *Setup) follows(ctx context.Context, sha string) bool {
	if !shaRE.MatchString(sha) {
		return false
	}
	_, err := s.output(ctx, local.Cmd{Name: "git", Args: []string{"-C", checkout, "merge-base", "--is-ancestor", sha, "HEAD"}, Dir: s.Dir, Stderr: io.Discard})
	return err == nil
}

// shaRE is a commit's full id, as applied.json holds it.
var shaRE = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

// ask asks for the names, with the answers an earlier run left in the
// checkout as defaults.
func (s *Setup) ask(ctx context.Context, t tree) (names, error) {
	app, host, owner := t.defaults()
	managed := strings.Contains(s.login, "_")
	if owner == "" && !managed {
		owner = s.login
	}
	s.say("")
	s.say("Names (Enter takes the one in brackets)")
	key := ""
	if t.git {
		key = s.signingKey(ctx)
	}
	var n names
	var err error
	n.app, err = s.question(ctx, "The app's address", app, hostProblem)
	if err != nil {
		return n, err
	}
	if host == "" {
		host = "deploy." + n.app
	}
	n.host, err = s.question(ctx, "The deploy host, where the box takes deploys and its config", host, func(a string) string {
		if p := hostProblem(a); p != "" {
			return p
		}
		if a == n.app {
			return "the deploy host is a name of its own, beside the app's"
		}
		return ""
	})
	if err != nil {
		return n, err
	}
	if owner == "" && managed {
		s.say("  gh is logged in as %s, a managed account, whose own repositories get no GitHub-hosted runners: answer an organization.", s.login)
	}
	n.owner, err = s.question(ctx, "The GitHub account or organization both repositories will be in", owner, func(a string) string {
		switch {
		case placeholder.MatchString(" " + a + "/"):
			return "your-org is the template's own placeholder: name yours"
		case strings.Contains(a, "_"):
			return "an account an enterprise manages gets no GitHub-hosted runners for its own repositories: answer an organization it can create repositories in"
		case len(a) > 39 || !loginRE.MatchString(a):
			return "a GitHub name is letters, digits and single hyphens inside, at most 39"
		}
		return ""
	})
	if err != nil {
		return n, err
	}
	if key == "" {
		key = filepath.Join(s.Home, ".ssh", "id_ed25519.pub")
	}
	shown, err := s.question(ctx, "The ssh key that signs the box's config, its .pub", s.tilde(key), func(a string) string {
		p := s.expand(a)
		if fi, err := os.Stat(p); err != nil || !fi.Mode().IsRegular() {
			return "no key at " + termtext.From(p).String() + ": make one with ssh-keygen -t ed25519 (or -t ed25519-sk for a hardware key), or name yours"
		}
		if !strings.HasSuffix(p, ".pub") {
			return "the public half, the .pub file"
		}
		return ""
	})
	if err != nil {
		return n, err
	}
	n.key = s.expand(shown)
	s.say("")
	return n, nil
}

func hostProblem(a string) string {
	switch {
	case !local.IsHostname(a) || !strings.Contains(a, "."):
		return "a host name, such as shop.example.org: lowercase letters, digits, hyphens and dots"
	case a == templateApp || strings.HasSuffix(a, "."+templateApp):
		return "example.com is the template's own placeholder: name your domain"
	}
	return ""
}

func (s *Setup) tilde(p string) string {
	if s.Home != "" && strings.HasPrefix(p, s.Home+string(filepath.Separator)) {
		return "~" + p[len(s.Home):]
	}
	return p
}

func (s *Setup) expand(p string) string {
	if strings.HasPrefix(p, "~/") {
		p = filepath.Join(s.Home, p[2:])
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(s.Dir, p)
	}
	return filepath.Clean(p)
}

// question asks until problem has none to say of the answer, or the
// input ends.
func (s *Setup) question(ctx context.Context, q, def string, problem func(string) string) (string, error) {
	for {
		if def != "" {
			_, _ = fmt.Fprintf(s.Stdout, "  %s [%s]: ", q, termtext.From(def))
		} else {
			_, _ = fmt.Fprintf(s.Stdout, "  %s: ", q)
		}
		a, err := s.line(ctx)
		if err != nil {
			s.say("")
			return "", err
		}
		if a == "" {
			a = def
		}
		if a == "" {
			continue
		}
		p := problem(a)
		if p == "" {
			return a, nil
		}
		s.say("    %s", p)
	}
}

// line reads one answer. The input ending is a stop: there is no one
// to answer.
func (s *Setup) line(ctx context.Context) (string, error) {
	type read struct {
		l   string
		err error
	}
	ch := make(chan read, 1)
	go func() {
		l, err := s.in.ReadString('\n')
		ch <- read{l, err}
	}()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case r := <-ch:
		if r.err != nil && (r.l == "" || !errors.Is(r.err, io.EOF)) {
			return "", &Stopped{Message: "no answer: the input ended"}
		}
		return strings.TrimSpace(r.l), nil
	}
}

// confirm asks for Enter before n commands shown that change the box or
// GitHub. Under --dry-run it asks nothing and says false.
func (s *Setup) confirm(ctx context.Context, what string, n int) (bool, error) {
	if s.DryRun {
		s.say("  (--dry-run: not run)")
		return false, nil
	}
	flushInput(s.Stdin)
	them := "it"
	if n > 1 {
		them = "them"
	}
	_, _ = fmt.Fprintf(s.Stdout, "Enter runs %s; anything else stops here: ", them)
	a, err := s.line(ctx)
	if err != nil {
		var stopped *Stopped
		if errors.As(err, &stopped) {
			s.say("")
			return false, &Stopped{Message: "stopped before " + what + ": the input ended. Run motel setup root@" + s.host + " again to go on"}
		}
		return false, err
	}
	if a != "" {
		return false, &Stopped{Message: "stopped before " + what + ", at your answer. Run motel setup root@" + s.host + " again to go on"}
	}
	return true, nil
}

// names checks that both names point at the box, and only at it, as
// Let's Encrypt will look them up: an address elsewhere would answer
// its challenge instead.
func (s *Setup) names(ctx context.Context, f facts, n names) error {
	// The box's addresses: the one ssh reaches, which for an alias is
	// its config's HostName, and those the box holds that the internet
	// can reach (a private or bridge address cannot answer Let's
	// Encrypt; behind NAT the box holds only those).
	reach := s.host
	out, err := s.output(ctx, local.Cmd{Name: "ssh", Args: []string{"-G", "root@" + s.host}, Dir: s.Dir, Stderr: io.Discard})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err == nil {
		for _, l := range strings.Split(string(out), "\n") {
			if h, ok := strings.CutPrefix(l, "hostname "); ok {
				reach = strings.TrimSpace(h)
				break
			}
		}
	}
	var all []netip.Addr
	add := func(a string) {
		if ip, err := netip.ParseAddr(a); err == nil && public(ip.Unmap()) {
			all = append(all, ip.Unmap())
		}
	}
	if _, err := netip.ParseAddr(reach); err == nil {
		add(reach)
	} else if addrs, err := s.LookupHost(ctx, reach); err == nil {
		for _, a := range addrs {
			add(a)
		}
	}
	for _, a := range f.addresses {
		add(a)
	}
	box := map[netip.Addr]bool{}
	for _, ip := range all {
		box[ip] = true
	}
	record, to := "a record for it, the box's public address", "the box's public address"
	if i := slices.IndexFunc(all, netip.Addr.Is4); i >= 0 {
		record, to = "an A record for it, "+all[i].String(), all[i].String()
	} else if len(all) > 0 {
		record, to = "an AAAA record for it, "+all[0].String(), all[0].String()
	}
	for _, name := range []string{n.app, n.host} {
		addrs, err := s.LookupHost(ctx, name)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil || len(addrs) == 0 {
			return &Refused{Message: name + " does not resolve. At your DNS provider, add " + record + ", then run motel setup root@" + s.host + " again. This run changed nothing"}
		}
		var wrong []string
		for _, a := range addrs {
			ip, err := netip.ParseAddr(a)
			if err != nil || !box[ip.Unmap()] {
				wrong = append(wrong, termtext.From(a).String())
			}
		}
		if len(wrong) > 0 {
			return &Refused{Message: name + " points at " + strings.Join(wrong, ", ") + ", which is not this box. At your DNS provider, point it at " + to + " alone (a proxy in front of the box, such as Cloudflare's, stays off until the box has its certificates), then run motel setup root@" + s.host + " again. This run changed nothing"}
		}
		s.ok("%s → %s", name, strings.Join(addrs, ", "))
	}
	return nil
}

// sharedNAT is the carrier-grade NAT range, which tailnets use too:
// Go counts it global, and Let's Encrypt cannot reach it.
var sharedNAT = netip.MustParsePrefix("100.64.0.0/10")

// public says whether the internet can reach ip.
func public(ip netip.Addr) bool {
	return ip.IsGlobalUnicast() && !ip.IsPrivate() && !sharedNAT.Contains(ip)
}

func (s *Setup) install(ctx context.Context, rel string) error {
	s.say("")
	s.say("Install moteld %s on the box, as root (docs/first-deploy.md, step 2)", rel)
	args := []string{"root@" + s.host, "v=" + rel, "sh", "-s"}
	s.show(boxScript(args, install))
	if run, err := s.confirm(ctx, "installing moteld", 1); !run {
		return err
	}
	_, err := s.Run.Output(ctx, local.Cmd{Name: "ssh", Args: args, Stdin: []byte(install), Stdout: s.Stdout, Stderr: s.Stderr})
	if ctx.Err() != nil {
		// Measured on Debian 13 over sshd: the ssh that ends here signals
		// nothing on the box; apt and dpkg, if they had started, finish,
		// then the chain stops before systemctl enable. Whether they had
		// is not known here.
		_, _ = fmt.Fprintf(s.Stderr, "motel: %s\n", installStopped(s.host))
		return ctx.Err()
	}
	if err != nil {
		// A ctrl-c may reach ssh before the context ends.
		return &Stopped{Message: "the install stopped: what it printed above says why. If a ctrl-c stopped it, an apt that had started may finish on the box. Run motel setup root@" + s.host + " again once that is fixed, or in a minute or two after a ctrl-c: it carries on from what it finds"}
	}
	return nil
}

// installStopped is what an install interrupted before its end leaves:
// it may go on, on the box.
func installStopped(host string) string {
	return "Stopping here may not stop the install on the box: if apt had started, it finishes there, and leaves moteld installed but not started. Run motel setup root@" + host + " again, in a minute or two once anything else it printed is fixed: it carries on from what it finds."
}

// starterPage checks that both names reach the box on port 80, the
// port Let's Encrypt's challenge comes to.
func (s *Setup) starterPage(ctx context.Context, n names) error {
	for _, name := range []string{n.app, n.host} {
		url := "http://" + name + "/"
		var got string
		for try := 0; ; try++ {
			got = s.fetch(ctx, url)
			if got == "" || ctx.Err() != nil {
				break
			}
			// moteld may still be starting, the first seconds after
			// the install.
			if try == 5 {
				break
			}
			if err := s.Sleep(ctx, 2*time.Second); err != nil {
				return err
			}
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if got != "" {
			return &Refused{Message: url + " does not answer moteld's starter page (" + got + "). TCP 80 must be open at the provider's firewall, from anywhere: Let's Encrypt checks the name there. If the box already serves a config of its own, setup is not for it"}
		}
		s.ok("%s answers moteld's starter page", url)
	}
	return nil
}

// fetch is "" when url answers the starter page, else what it did.
func (s *Setup) fetch(ctx context.Context, url string) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return termtext.From(err.Error()).String()
	}
	resp, err := s.HTTP.Do(req)
	if err != nil {
		return "no answer"
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode == http.StatusOK && strings.HasPrefix(string(b), starter) {
		return ""
	}
	return "it answered " + strconv.Itoa(resp.StatusCode)
}

// repository writes the box repository, signs its first commit, and
// returns that commit: each part skipped when the checkout has it. Under
// --dry-run it shows them and returns "".
func (s *Setup) repository(ctx context.Context, t tree, n names, head string) (string, error) {
	s.say("")
	s.say("The box repository, in ./%s (docs/first-deploy.md, step 3)", checkout)
	dir := t.dir
	var first []string
	if !t.exists || t.empty {
		first = append(first, "motel template box "+checkout)
	}
	first = append(first, "cd "+checkout)
	if !t.git {
		first = append(first, "git init -b main")
	}
	s.show(strings.Join(first, "\n"))
	if s.DryRun && len(first) > 1 {
		s.say("  (--dry-run: not run)")
	}
	if !s.DryRun {
		if !t.exists || t.empty {
			if _, err := template.Write("box", dir); err != nil {
				return "", &Stopped{Message: "writing the box template into ./" + checkout + ": " + termtext.From(err.Error()).String() + "; empty or remove it, and run setup again"}
			}
		}
		if !t.git {
			if _, err := s.Run.Output(ctx, local.Cmd{Name: "git", Args: []string{"init", "-b", "main"}, Dir: dir, Stdout: s.Stdout, Stderr: s.Stderr}); err != nil {
				return "", s.failed(ctx, "git init")
			}
		}
	}

	hostLine := "host=" + n.host
	if head != "" {
		s.skip("./%s has its first commit, %s", checkout, short(head))
		// No optional locks: --dry-run writes nothing, git's index
		// included.
		out, err := s.output(ctx, local.Cmd{Name: "git", Args: []string{"--no-optional-locks", "status", "--porcelain"}, Dir: dir})
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if err != nil {
			return "", s.failed(ctx, "git status")
		}
		if len(out) > 0 {
			return "", &Refused{Message: "./" + checkout + " has changes not committed, which init would not send: commit them, signed, or undo them, then run setup again"}
		}
		if other := otherSigner(filepath.Join(dir, n.host, "Caddyfile"), n.key); other != "" {
			return "", &Refused{Message: "./" + checkout + "'s commit lists " + other + " as a signer by another key than the one you gave: answer that key, or move ./" + checkout + " away to start a new one"}
		}
		s.show(hostLine)
		return head, nil
	}

	from := templateHost
	if t.box != "" {
		from = t.box
	}
	file := filepath.Join(dir, from, "Caddyfile")
	s.say("  your names into %s/Caddyfile, where the template has its own: %s/ → %s/, %s → %s, %s → %s", from, templateOwner, n.owner, templateHost, n.host, templateApp, n.app)
	if !s.DryRun {
		b, err := os.ReadFile(file) //nolint:gosec // G304: the box's Caddyfile in ./motel-boxes
		if err != nil {
			return "", &Stopped{Message: termtext.From(err.Error()).String()}
		}
		// A file filled already is left as it is: a name that holds
		// the template's (myexample.com) would be filled again.
		filled := b
		if len(placeholders(b)) > 0 {
			filled = n.fill(b)
		}
		if left := placeholders(filled); len(left) > 0 {
			return "", &Refused{Message: from + "/Caddyfile still names the template's placeholders on these lines, which setup does not know how to fill: " + termtext.From(strings.Join(left, " | ")).String()}
		}
		if !n.holds(filled) {
			return "", &Refused{Message: "./" + checkout + "/" + from + "/Caddyfile holds other names than you gave: answer as you did before, or move ./" + checkout + " away to start a new one"}
		}
		if string(filled) != string(b) {
			if err := os.WriteFile(file, filled, 0o666); err != nil { //nolint:gosec // G306: a Caddyfile is no secret; the umask decides
				return "", &Stopped{Message: termtext.From(err.Error()).String()}
			}
		}
	}

	if from == templateHost {
		s.show(hostLine + "\nmv " + templateHost + " $host")
		if err := s.sh(ctx, dir, hostLine, "mv "+templateHost+" $host"); err != nil {
			return "", err
		}
	} else {
		s.show(hostLine)
	}
	signer := "motel signer add"
	if n.key != filepath.Join(s.Home, ".ssh", "id_ed25519.pub") {
		signer += " --key " + termtext.From(shellWord(s.tilde(n.key))).String()
	}
	s.show(signer)
	if s.DryRun {
		s.say("  (--dry-run: not run)")
	} else {
		if err := s.checkEmail(ctx); err != nil {
			return "", err
		}
		if other := otherSigner(filepath.Join(dir, n.host, "Caddyfile"), n.key); other != "" {
			return "", &Refused{Message: n.host + "/Caddyfile lists " + other + " as a signer already, from an earlier run with another key: answer that key, or move ./" + checkout + " away to start a new one"}
		}
		err := signers.Add{Key: n.key, Dir: dir, Home: s.Home, Run: s.Run, Stdout: s.Stdout, Stderr: s.Stderr}.Do(ctx)
		var refused *signers.Refusal
		switch {
		case ctx.Err() != nil, errors.Is(err, context.Canceled):
			return "", err
		case errors.As(err, &refused):
			return "", &Refused{Message: refused.Message}
		case err != nil:
			return "", &Stopped{Message: termtext.From(err.Error()).String()}
		}
		s.say("  (the commit below stages every file, this one too)")
	}

	const commit = `git add -A && git commit -m "$host: the box's config"`
	s.show(commit)
	if err := s.sh(ctx, dir, hostLine, commit); err != nil {
		return "", err
	}
	if s.DryRun {
		return "", nil
	}
	out, err := s.output(ctx, local.Cmd{Name: "git", Args: []string{"rev-parse", "HEAD"}, Dir: dir})
	if err != nil {
		return "", s.failed(ctx, "git rev-parse HEAD")
	}
	return strings.TrimSpace(string(out)), nil
}

// sh runs a block of the page's, shown already, in the checkout, with
// host set as the line shown before it sets it. Under --dry-run it says
// so and runs nothing.
func (s *Setup) sh(ctx context.Context, dir, hostLine, block string) error {
	if s.DryRun {
		s.say("  (--dry-run: not run)")
		return nil
	}
	_, err := s.Run.Output(ctx, local.Cmd{Name: "sh", Args: []string{"-c", hostLine + "\n" + block}, Dir: dir, Stdout: s.Stdout, Stderr: s.Stderr})
	if err != nil {
		return s.failed(ctx, "the command above")
	}
	return nil
}

func (s *Setup) failed(ctx context.Context, what string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return &Stopped{Message: what + " failed: what it printed says why. Run motel setup root@" + s.host + " again once that is fixed: it goes on from what it finds"}
}

// initBlock is docs/first-deploy.md's, which the page holds byte for
// byte: the commit checked, the box's directory copied over, then init
// as root.
func initBlock(target string) string {
	return "git cat-file -e HEAD:${host%/}/Caddyfile &&\n" +
		"  ! git show HEAD:${host%/}/Caddyfile | grep -En '" + placeholder.String() + "' &&\n" +
		"  git archive HEAD $host | ssh " + target + " tar -xf - &&\n" +
		"  ssh " + target + ` "cd $host && moteld init $(git rev-parse HEAD)"`
}

func (s *Setup) init(ctx context.Context, f facts, n names, head string) error {
	s.say("")
	s.say("Tell the box which repository it belongs to, as root, from ./%s (docs/first-deploy.md, step 3)", checkout)
	if f.applied != nil && head != "" && f.applied.SHA == head {
		s.skip("the box runs %s, this checkout's commit, from init", short(head))
		return nil
	}
	block := initBlock("root@" + s.host)
	s.show(block)
	if run, err := s.confirm(ctx, "moteld init", 1); !run {
		return err
	}
	_, err := s.Run.Output(ctx, local.Cmd{Name: "sh", Args: []string{"-c", "host=" + n.host + "\n" + block}, Dir: filepath.Join(s.Dir, checkout), Stdout: s.Stdout, Stderr: s.Stderr})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return &Stopped{Message: "init did not finish, saying why above. Run motel setup root@" + s.host + " again once that is fixed: init is safe to run again"}
	}
	return nil
}

func short(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

// shellWord is p as one word to a shell: as it is when it holds
// nothing a shell reads, else single-quoted.
func shellWord(p string) string {
	plain := func(r rune) bool {
		return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("~/._-+@", r)
	}
	if p != "" && strings.IndexFunc(p, func(r rune) bool { return !plain(r) }) < 0 {
		return p
	}
	return "'" + strings.ReplaceAll(p, "'", `'\''`) + "'"
}
