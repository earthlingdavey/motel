package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/smallhoursorg/motel/client/internal/local"
	"github.com/smallhoursorg/motel/client/internal/template"
	"github.com/smallhoursorg/motel/client/internal/termtext"
)

// exampleApp is the app the template's Caddyfile names, as the box
// knows it: the path of its deploy webhook.
const exampleApp = "example"

// appCheckout is the app's repository on GitHub, under the owner, and
// its checkout beside ./motel-boxes, as the template's deploy_trust
// names it.
const appCheckout = "motel-example"

// armRunner is the runner the Node example builds on for an arm64 box:
// its executable is the runner's own Node.
const armRunner = "ubuntu-24.04-arm"

// githubOnly runs gh against github.com, whatever gh's default host
// (GH_HOST, or the one host it is logged in to): the box's Caddyfile
// trusts github.com's repositories, so those are the ones setup reads
// and makes.
type githubOnly struct{ local.Runner }

func (r githubOnly) Output(ctx context.Context, c local.Cmd) ([]byte, error) {
	if c.Name == "gh" {
		c.Env = append(slices.Clip(c.Env), "GH_HOST=github.com")
	}
	return r.Runner.Output(ctx, c)
}

// The scopes gh's token needs: repo to make the two private
// repositories, set their Actions variables and read their runs; and
// workflow when git pushes over HTTPS with gh's token, since both
// repositories hold .github/workflows files. An ssh push carries no
// token, so it needs no scope.
func neededScopes(protocol string) []string {
	if protocol == "ssh" {
		return []string{"repo"}
	}
	return []string{"repo", "workflow"}
}

// github reads gh on the laptop: installed, logged in to github.com,
// its token's scopes, and the protocol git pushes with. A scope missing
// is refused here, before anything is created.
func (s *Setup) github(ctx context.Context) error {
	// githubOnly pins the calls setup makes; the lines it shows, and the
	// operator pastes, follow GH_HOST.
	getenv := s.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	if h := getenv("GH_HOST"); h != "" && h != "github.com" {
		return &Refused{Message: "GH_HOST is " + termtext.Quote(h).String() + ", and the box trusts github.com's repositories, which setup makes and whose gh lines it shows you to paste. Run it without: env -u GH_HOST motel setup root@" + s.host}
	}
	_, err := s.output(ctx, local.Cmd{Name: "gh", Args: []string{"--version"}, Dir: s.Dir, Stderr: io.Discard})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return &Refused{Message: "gh is not installed here, or does not run: setup makes the box's and the app's repositories on GitHub with it. Install it (https://cli.github.com), gh auth login, then run setup again"}
	}
	out, err := s.output(ctx, local.Cmd{Name: "gh", Args: []string{"api", "-i", "user"}, Dir: s.Dir})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return &Refused{Message: "gh could not read your account on github.com (it says why above): gh auth login --hostname github.com, then run setup again"}
	}
	scopes, scoped, login := readUser(string(out))
	// A managed account's login has an underscore: gh may be logged in
	// as one, though it is not offered as the owner (loginRE).
	if !loginRE.MatchString(strings.ReplaceAll(login, "_", "-")) {
		return &Refused{Message: "gh api user named no GitHub account: gh auth status says which gh is logged in as"}
	}
	s.login = login
	s.ok("gh, logged in to github.com as %s", login)

	out, err = s.output(ctx, local.Cmd{Name: "gh", Args: []string{"config", "get", "git_protocol", "-h", "github.com"}, Dir: s.Dir, Stderr: io.Discard})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	s.protocol = "https"
	if p := strings.TrimSpace(string(out)); err == nil && p == "ssh" {
		s.protocol = p
	}
	need := neededScopes(s.protocol)
	if !scoped {
		s.skip("gh's token has no scopes to read (a fine-grained token, or an app's): it needs to make private")
		s.say("      repositories, push workflow files, set Actions variables and read runs")
		return nil
	}
	var missing []string
	for _, sc := range need {
		if !slices.Contains(scopes, sc) {
			missing = append(missing, sc)
		}
	}
	if len(missing) > 0 {
		why := "repo makes the two private repositories, sets their variables and reads their runs"
		if slices.Contains(missing, "workflow") {
			why += "; workflow pushes their .github/workflows files, as git pushes over HTTPS with gh's token (gh config get git_protocol)"
		}
		return &Refused{Message: "gh's token lacks the scope " + strings.Join(missing, " and ") + " (" + why + "). Nothing was changed. Add it, then run setup again:\n  gh auth refresh -h github.com -s " + strings.Join(missing, ",")}
	}
	s.ok("gh's token has the scopes %s, and git pushes over %s", strings.Join(need, " and "), s.protocol)
	return nil
}

// readUser reads gh api -i user: the token's scopes from GitHub's
// X-OAuth-Scopes header, which a fine-grained token or an app's does
// not have (scoped false), and the account from the body.
func readUser(out string) (scopes []string, scoped bool, login string) {
	head, body, _ := strings.Cut(strings.ReplaceAll(out, "\r\n", "\n"), "\n\n")
	for _, l := range strings.Split(head, "\n") {
		k, v, ok := strings.Cut(l, ":")
		if !ok || !strings.EqualFold(strings.TrimSpace(k), "X-OAuth-Scopes") {
			continue
		}
		scoped = true
		for _, sc := range strings.Split(v, ",") {
			if sc = strings.TrimSpace(sc); sc != "" {
				scopes = append(scopes, sc)
			}
		}
	}
	var u struct {
		Login string `json:"login"`
	}
	_ = json.Unmarshal([]byte(body), &u)
	return scopes, scoped, u.Login
}

// repo is a repository on GitHub as setup finds it, and the checkout
// that pushes to it.
type repo struct {
	// name is owner/name; dir the checkout's directory under Dir.
	name, dir string
	// exists, and private, on GitHub.
	exists, private bool
	// main is the commit its main branch is at, "" when it has none.
	main string
	// behind: the checkout's commit follows main, as a fix committed
	// and not pushed yet does.
	behind bool
	// origin is the checkout's remote.origin.url, "" when it has none.
	origin string
}

// ghRead runs a gh command that only reads. GitHub's 404 (and 409, an
// empty repository's answer to a branch) is found false, with no
// error; any other failure stops, with gh's words printed.
func (s *Setup) ghRead(ctx context.Context, args ...string) (string, bool, error) {
	var errb bytes.Buffer
	out, err := s.output(ctx, local.Cmd{Name: "gh", Args: args, Dir: s.Dir, Stderr: &errb})
	if ctx.Err() != nil {
		return "", false, ctx.Err()
	}
	if err != nil {
		if e := errb.String(); strings.Contains(e, "HTTP 404") || strings.Contains(e, "HTTP 409") {
			return "", false, nil
		}
		_, _ = s.Stderr.Write(errb.Bytes())
		return "", false, &Stopped{Message: "gh " + args[0] + " failed: what it printed says why. Run motel setup root@" + s.host + " again once that is fixed: it goes on from what it finds"}
	}
	return strings.TrimSpace(string(out)), true, nil
}

// readRepo reads name on GitHub, and the origin of the checkout dir,
// which may not be there yet.
func (s *Setup) readRepo(ctx context.Context, name, dir string, git bool) (repo, error) {
	r := repo{name: name, dir: dir}
	if git {
		r.origin = s.gitConfig(ctx, "remote.origin.url", "-C", dir, "config")
		if ctx.Err() != nil {
			return r, ctx.Err()
		}
	}
	// A repository renamed away answers for its old name too, by
	// redirect: that name is free.
	out, found, err := s.ghRead(ctx, "api", "repos/"+name, "--jq", `.full_name + " " + (.private | tostring)`)
	full, private, _ := strings.Cut(out, " ")
	if err != nil || !found || !strings.EqualFold(full, name) {
		return r, err
	}
	r.exists, r.private = true, private == "true"
	out, found, err = s.ghRead(ctx, "api", "repos/"+name+"/branches/main", "--jq", ".commit.sha")
	if found {
		r.main = out
	}
	return r, err
}

// githubURL is a remote on github.com, by https or ssh: its owner/name.
var githubURL = regexp.MustCompile(`^(?:https://github\.com/|git@github\.com:|ssh://git@github\.com/)([A-Za-z0-9-]+/[A-Za-z0-9._-]+?)(?:\.git)?/?$`)

// remoteURL is the address gh gives a new repository's remote, by the
// protocol it is set to.
func (s *Setup) remoteURL(name string) string {
	if s.protocol == "ssh" {
		return "git@github.com:" + name + ".git"
	}
	return "https://github.com/" + name + ".git"
}

// problem says why setup cannot push the checkout's commit head to r:
// "" when it can. A box's repository must be private.
func (s *Setup) problem(r repo, head string, private bool) string {
	m := githubURL.FindStringSubmatch(r.origin)
	switch {
	case r.origin != "" && (m == nil || !strings.EqualFold(m[1], r.name)):
		return "./" + r.dir + "'s origin is " + termtext.Quote(r.origin).String() + ", and setup pushes it to github.com's " + r.name + ", which the box's Caddyfile names. Point origin there (git -C " + r.dir + " remote set-url origin " + s.remoteURL(r.name) + "), or go on by hand: docs/first-deploy.md, and docs/outside-github.md for another host"
	case r.origin != "" && !r.exists:
		return "./" + r.dir + "'s origin names " + r.name + ", which GitHub does not have, or gh cannot see: make it there, private and empty, or remove the origin (git -C " + r.dir + " remote remove origin), then run setup again"
	case r.exists && r.origin == "" && head != "":
		return r.name + " exists on GitHub, and ./" + r.dir + " has no origin: if it is this checkout's, empty or holding its commit, git -C " + r.dir + " remote add origin " + s.remoteURL(r.name) + "; else remove or rename it on GitHub. Then run setup again"
	case r.exists && r.origin == "":
		return r.name + " exists on GitHub already, and setup makes it new, from ./" + r.dir + ": remove or rename it on GitHub, then run setup again"
	case private && r.exists && !r.private:
		return r.name + " is public on GitHub, and a box's repository is private (examples/box/README.md says why): make it private in its Settings, then run setup again"
	case r.main != "" && r.main != head && !r.behind:
		return r.name + "'s main on GitHub is at " + short(termtext.From(r.main).String()) + ", which ./" + r.dir + "'s commit does not follow: setup pushes only into a new, empty repository, or one whose main its commit follows. Bring the two together by hand (docs/first-deploy.md), then run setup again"
	}
	return ""
}

// appTree is ./motel-example as setup finds it.
type appTree struct {
	exists, empty, git bool
	// template: it holds the Node example's own files.
	template bool
	head     string
}

func (s *Setup) readApp(ctx context.Context) (appTree, error) {
	var a appTree
	dir := filepath.Join(s.Dir, appCheckout)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return a, nil
	}
	if err != nil {
		return a, &Refused{Message: "./" + appCheckout + ": " + termtext.From(err.Error()).String()}
	}
	a.exists, a.empty = true, len(entries) == 0
	for _, e := range entries {
		if e.Name() == ".git" {
			a.git = true
		}
	}
	if a.git && len(entries) == 1 {
		return a, &Refused{Message: "./" + appCheckout + " is a git repository with no files, and setup writes the Node example into a directory of its own: remove it, then run setup again"}
	}
	a.template = true
	for _, f := range []string{"server.js", "motel.caddy", ".github/workflows/deploy.yml"} {
		if fi, err := os.Stat(filepath.Join(dir, f)); err != nil || !fi.Mode().IsRegular() {
			a.template = false
		}
	}
	if !a.empty && !a.template {
		return a, &Refused{Message: "./" + appCheckout + " holds something other than motel's Node example, which setup writes there: move it away, or run setup from another directory"}
	}
	if a.git {
		// main's, which the push sends, whatever branch is checked out.
		out, err := s.output(ctx, local.Cmd{Name: "git", Args: []string{"-C", appCheckout, "rev-parse", "-q", "--verify", "refs/heads/main"}, Dir: s.Dir, Stderr: io.Discard})
		if ctx.Err() != nil {
			return a, ctx.Err()
		}
		if err == nil {
			a.head = strings.TrimSpace(string(out))
		}
		// With no main yet, the checkout must be on main for setup's
		// commit to make it.
		if a.head == "" {
			if err := s.onMain(ctx, appCheckout, "commits to and pushes, and has no main", "git -C "+appCheckout+" switch -c main, or git -C "+appCheckout+" branch -m main"); err != nil {
				return a, err
			}
		}
	}
	return a, nil
}

// onMain refuses a checkout dir whose HEAD is not on main, as git init
// leaves it under init.defaultBranch master, with or without commits;
// what says what setup does with main there, and remedy how to get there.
func (s *Setup) onMain(ctx context.Context, dir, what, remedy string) error {
	out, err := s.output(ctx, local.Cmd{Name: "git", Args: []string{"-C", dir, "symbolic-ref", "-q", "HEAD"}, Dir: s.Dir})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// -q exits 1, saying nothing, for a HEAD on no branch; any other
	// failure is git's own, which it printed.
	var exit *exec.ExitError
	if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
		return &Stopped{Message: "git -C " + dir + " symbolic-ref HEAD failed: what it printed says why. Run motel setup root@" + s.host + " again once that is fixed"}
	}
	if strings.TrimSpace(string(out)) != "refs/heads/main" {
		return &Refused{Message: "./" + dir + " is not on main, which setup " + what + ": " + remedy + ", then run setup again"}
	}
	return nil
}

// repositories reads both repositories on GitHub and their checkouts,
// before anything is created, and refuses what setup cannot push to.
func (s *Setup) repositories(ctx context.Context, n names, t tree, boxHead string, a appTree) (box, example repo, err error) {
	s.say("")
	s.say("GitHub, read only")
	// A name mistyped here would be in init's commit by the time gh repo
	// create refused it, and a run again cannot change that commit.
	// The box compares the token's repository claim with the
	// Caddyfile's exactly, and GitHub's claim spells the owner as
	// GitHub does.
	out, found, err := s.ghRead(ctx, "api", "users/"+n.owner, "--jq", `.type + " " + .login`)
	kind, login, _ := strings.Cut(out, " ")
	switch {
	case err != nil:
		return box, example, err
	case !found:
		return box, example, &Refused{Message: n.owner + " is no account or organization on GitHub: answer yours, or an organization of yours. This run changed nothing"}
	case login != n.owner:
		return box, example, &Refused{Message: "GitHub spells " + n.owner + " as " + termtext.Quote(login).String() + ", and the box holds a repository's name to its exact spelling: answer it so. This run changed nothing"}
	case kind == "Organization":
		if _, member, err := s.ghRead(ctx, "api", "orgs/"+n.owner+"/members/"+s.login); err != nil || !member {
			if err == nil {
				err = &Refused{Message: s.login + ", whom gh is logged in as, is not a member of the organization " + n.owner + " on GitHub, or is a private one and gh's token lacks read:org, which shows that (gh auth refresh -h github.com -s read:org): answer yours, or an organization you make repositories in. This run changed nothing"}
			}
			return box, example, err
		}
	case !strings.EqualFold(n.owner, s.login):
		return box, example, &Refused{Message: n.owner + " is another person's account on GitHub, and gh is logged in as " + s.login + ": answer yours, or an organization you make repositories in. This run changed nothing"}
	}
	s.ok("%s, %s on GitHub", n.owner, strings.ToLower(kind))
	box, err = s.readRepo(ctx, n.owner+"/"+checkout, checkout, t.git)
	if err != nil {
		return box, example, err
	}
	if p := s.problem(box, boxHead, true); p != "" {
		return box, example, &Refused{Message: p}
	}
	example, err = s.readRepo(ctx, n.owner+"/"+appCheckout, appCheckout, a.git)
	if err != nil {
		return box, example, err
	}
	if example.main != "" && a.head != "" && example.main != a.head && shaRE.MatchString(example.main) {
		_, err := s.output(ctx, local.Cmd{Name: "git", Args: []string{"-C", appCheckout, "merge-base", "--is-ancestor", example.main, "refs/heads/main"}, Dir: s.Dir, Stderr: io.Discard})
		if ctx.Err() != nil {
			return box, example, ctx.Err()
		}
		example.behind = err == nil
	}
	if p := s.problem(example, a.head, false); p != "" {
		return box, example, &Refused{Message: p}
	}
	for _, r := range []repo{box, example} {
		switch {
		case !r.exists:
			s.skip("%s is not on GitHub yet", r.name)
		case r.main == "":
			s.skip("%s is on GitHub, empty, and ./%s's origin", r.name, r.dir)
		default:
			s.skip("%s is on GitHub, at ./%s's commit %s", r.name, r.dir, short(r.main))
		}
	}
	return box, example, nil
}

// variables reads a repository's Actions variables.
func (s *Setup) variables(ctx context.Context, r repo) (map[string]string, error) {
	vars := map[string]string{}
	if !r.exists {
		return vars, nil
	}
	out, found, err := s.ghRead(ctx, "variable", "list", "-R", r.name, "--json", "name,value")
	if err != nil || !found {
		return vars, err
	}
	var list []struct{ Name, Value string }
	if err := json.Unmarshal([]byte(out), &list); err != nil {
		return vars, &Stopped{Message: "gh variable list -R " + r.name + " printed what setup cannot read: " + termtext.From(err.Error()).String()}
	}
	for _, v := range list {
		vars[v.Name] = v.Value
	}
	return vars, nil
}

func gh(args ...string) local.Cmd { return local.Cmd{Name: "gh", Args: args} }

// line is a command as it is shown, and run: its words joined, each one
// a shell would split or read quoted, so the line pastes.
func line(c local.Cmd) string {
	words := []string{c.Name}
	for _, a := range c.Args {
		if a == "" || strings.ContainsAny(a, " \t\n\"'$\\|&;()<>*?`#~") {
			a = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
		}
		words = append(words, a)
	}
	return strings.Join(words, " ")
}

// runAll shows cmds, asks for Enter before what, and runs them in order,
// each in its checkout, Dir under the directory setup runs in. Under
// --dry-run, or with nothing to run, it runs nothing and says false.
func (s *Setup) runAll(ctx context.Context, cmds []local.Cmd, what string) (bool, error) {
	if len(cmds) == 0 {
		return false, nil
	}
	from := ""
	for _, c := range cmds {
		where := "from ./" + c.Dir
		if c.Name == "ssh" {
			where = "on the box, as root"
		}
		if where != from {
			s.say("  %s:", where)
			from = where
		}
		s.show(line(c))
	}
	if run, err := s.confirm(ctx, what, len(cmds)); !run {
		return false, err
	}
	for _, c := range cmds {
		c.Dir, c.Stdout, c.Stderr = filepath.Join(s.Dir, c.Dir), s.Stdout, s.Stderr
		_, err := s.Run.Output(ctx, c)
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if err != nil {
			return false, &Stopped{Message: line(c) + " failed: what it printed says why. Run motel setup root@" + s.host + " again once that is fixed: it goes on from what it finds"}
		}
	}
	return true, nil
}

// create makes both repositories on GitHub, private, from ./motel-boxes
// and ./motel-example, under one Enter and before init: the box's Caddyfile names
// both as the ones it takes config and deploys from, so a repository
// setup cannot make (a name someone else holds) stops setup before the
// box trusts it. Each is skipped when GitHub has it.
func (s *Setup) create(ctx context.Context, box, example repo) error {
	s.say("")
	s.say("Both repositories on GitHub, made before init so that the box trusts only these (docs/first-deploy.md, step 3)")
	var cmds []local.Cmd
	for _, r := range []repo{box, example} {
		if r.exists {
			s.skip("%s is on GitHub, and ./%s's origin", r.name, r.dir)
			continue
		}
		c := gh("repo", "create", r.name, "--private", "--source", ".", "--remote", "origin")
		c.Dir = r.dir
		cmds = append(cmds, c)
	}
	// A release candidate's run checks with the candidate, not with the
	// latest stable release (docs/first-deploy.md, step 2).
	if rel := strings.TrimPrefix(s.Version, "v"); strings.Contains(rel, "-") {
		vars, err := s.variables(ctx, box)
		if err != nil {
			return err
		}
		if vars["MOTEL_VERSION"] == rel {
			s.skip("%s's variable MOTEL_VERSION is %s", box.name, rel)
		} else {
			c := gh("variable", "set", "MOTEL_VERSION", "-R", box.name, "--body", rel)
			c.Dir = box.dir
			cmds = append(cmds, c)
		}
	}
	_, err := s.runAll(ctx, cmds, "the repositories on GitHub")
	return err
}

// publish pushes ./motel-boxes's commit head to its repository, once the
// deploy host answers over HTTPS: the workflow's first request to the
// box is not tried again (examples/box/bin/apply). Then it follows the
// run, and checks what docs/first-deploy.md checks. Each part is skipped
// when GitHub has it.
func (s *Setup) publish(ctx context.Context, n names, head string, r repo) error {
	s.say("")
	s.say("The box repository's push, from ./%s (docs/first-deploy.md, step 3)", checkout)
	webhook := "https://" + n.host + "/" + exampleApp
	pushed := false
	if r.main != "" {
		s.skip("%s on GitHub holds ./%s's commit %s", r.name, checkout, short(head))
	} else {
		s.say("  Before the push: %s must answer over HTTPS, since the run's first", webhook)
		s.say("  request to the box is not tried again. It is asked every %s, %d times at most.", tryEvery, httpsTries)
		if !s.DryRun {
			if _, err := s.waitFor(ctx, webhook, httpsTries, unsigned); err != nil {
				return &Stopped{Message: err.Error() + ". The box gets its certificates from Let's Encrypt once init has reloaded it, with TCP 80 and 443 open at the provider's firewall; journalctl -u moteld -n 50 --no-pager, on the box, says why it has none. Nothing was pushed: run motel setup root@" + s.host + " again to go on"}
			}
			s.ok("%s answers 401 over HTTPS", webhook)
		}
		var err error
		pushed, err = s.runAll(ctx, []local.Cmd{{Name: "git", Args: []string{"push", "-u", "origin", "main"}, Dir: checkout}}, "the push")
		if err != nil {
			return err
		}
		if !pushed {
			s.say("  Then the run is followed, and https://%s/ and %s checked.", n.app, webhook)
			return nil
		}
	}
	watched, _, err := s.watch(ctx, r.name, "apply.yml", head, "A fault of GitHub's (Actions, a runner) is fixed by running it again, then motel setup root@"+s.host+" again. A fault in the config is a fix committed, signed, in ./"+checkout+", which you push by hand (git -C "+checkout+" push -u origin main); the app is then by hand too: docs/first-deploy.md, step 3's app files and repositories, then step 4")
	if err != nil || !watched && !pushed {
		return err
	}
	if _, err := s.waitFor(ctx, webhook, checkTries, unsigned); err != nil {
		return &Stopped{Message: err.Error() + ", where the deploy webhook answers 401 to a request with no token: journalctl -u moteld -n 50 --no-pager, on the box, says why"}
	}
	s.ok("%s answers 401: the deploy webhook works", webhook)
	site := "https://" + n.app + "/"
	// The app may be deployed already, when a run again follows a run
	// of the box's workflow started since.
	body, err := s.waitFor(ctx, site, checkTries, func(code int, body string) bool { return notDeployed(code, body) || deployed(code, body) })
	if err != nil {
		return &Stopped{Message: err.Error() + ", where the app's site answers 503 until the app is deployed: journalctl -u moteld -n 50 --no-pager, on the box, says why"}
	}
	if strings.HasPrefix(body, "hello from ") {
		s.ok("%s answers: %s", site, termtext.From(strings.TrimSpace(firstLine(body))))
	} else {
		s.ok("%s answers 503: nothing has been deployed yet", site)
	}
	return nil
}

// How long setup waits for HTTPS: the certificates before the push, and
// each check after a run.
const (
	httpsTries = 36
	checkTries = 12
	tryEvery   = 5 * time.Second
)

// unsigned is the deploy webhook's answer to a request with no token.
func unsigned(code int, _ string) bool { return code == http.StatusUnauthorized }

// notDeployed is an app's site before its first deploy.
func notDeployed(code int, body string) bool {
	return code == http.StatusServiceUnavailable && strings.Contains(body, "nothing has been deployed yet")
}

// deployed is the Node example's answer.
func deployed(code int, body string) bool {
	return code == http.StatusOK && strings.HasPrefix(body, "hello from ")
}

// waitFor asks url until want takes its answer, at most tries times, and
// returns that answer's body; the error says what it answered last.
func (s *Setup) waitFor(ctx context.Context, u string, tries int, want func(int, string) bool) (string, error) {
	last := ""
	for try := 1; ; try++ {
		code, body, err := s.get(ctx, u)
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		switch {
		case err != nil:
			last = "no answer: " + err.Error()
		case want(code, body):
			return body, nil
		default:
			last = "it answered " + strconv.Itoa(code)
			if b := strings.TrimSpace(firstLine(body)); b != "" {
				last += ", " + termtext.Quote(b).String()
			}
		}
		if try == tries {
			return "", errors.New(u + " did not answer as it should after " + strconv.Itoa(tries) + " tries, " + tryEvery.String() + " apart (" + last + ")")
		}
		if err := s.Sleep(ctx, tryEvery); err != nil {
			return "", err
		}
	}
}

// get fetches u: its status and the start of its body. An error is
// the request's own, without the URL.
func (s *Setup) get(ctx context.Context, u string) (int, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return 0, "", err
	}
	resp, err := s.HTTP.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return 0, "", errors.New(termtext.From(err.Error()).String())
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	return resp.StatusCode, string(b), nil
}

func firstLine(s string) string {
	l, _, _ := strings.Cut(s, "\n")
	if len(l) > 120 {
		n := 120
		for n > 0 && !utf8.RuneStart(l[n]) {
			n--
		}
		l = l[:n] + "…"
	}
	return l
}

// run is a workflow run, as gh run list says it.
type run struct {
	ID         int64  `json:"databaseId"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
}

// watch follows the run of workflow for sha on name to its end, says
// whether there was one to follow (a run already green is said and
// skipped), and returns its id. fix is what to do when it is red.
func (s *Setup) watch(ctx context.Context, name, workflow, sha, fix string) (bool, string, error) {
	args := []string{"run", "list", "-R", name, "--commit", sha, "--workflow", workflow, "--json", "databaseId,status,conclusion"}
	var r *run
	for try := 1; ; try++ {
		var out []byte
		var err error
		// GitHub may take some seconds to start a run for a push: the
		// same read again, shown once.
		var errb bytes.Buffer
		if try == 1 {
			out, err = s.output(ctx, local.Cmd{Name: "gh", Args: args, Stderr: &errb})
		} else {
			out, err = s.Run.Output(ctx, local.Cmd{Name: "gh", Args: args, Stderr: &errb})
		}
		if ctx.Err() != nil {
			return false, "", ctx.Err()
		}
		// A workflow file GitHub has not read yet, just after the push
		// that brought it, is a 404 until it has.
		if err != nil && strings.Contains(errb.String(), "HTTP 404") && strings.Contains(errb.String(), "/actions/workflows/") {
			out, err = []byte("[]"), nil
		}
		if err != nil {
			_, _ = s.Stderr.Write(errb.Bytes())
			return false, "", &Stopped{Message: "gh run list failed: what it printed says why. Run motel setup root@" + s.host + " again once that is fixed: it goes on from what it finds"}
		}
		var runs []run
		if err := json.Unmarshal(out, &runs); err != nil {
			return false, "", &Stopped{Message: "gh run list printed what setup cannot read: " + termtext.From(err.Error()).String()}
		}
		if len(runs) > 0 {
			r = &runs[0]
			break
		}
		if try == runTries {
			return false, "", &Stopped{Message: "GitHub has started no " + workflow + " run for " + short(sha) + " on " + name + ", which a push to main starts. Is Actions on? Its Settings → Actions → General, or its organization's. A push made while it was off starts none once it is on: the next push does, and the rest is then by hand, from docs/first-deploy.md"}
		}
		if try == 1 {
			s.say("  waiting for GitHub to start the run")
		}
		if err := s.Sleep(ctx, 3*time.Second); err != nil {
			return false, "", err
		}
	}
	id := strconv.FormatInt(r.ID, 10)
	failed := &Stopped{Message: "the " + workflow + " run for " + short(sha) + " on " + name + " failed: gh run view " + id + " -R " + name + " --log-failed shows why, and gh run rerun " + id + " -R " + name + " runs it again. " + fix}
	if r.Status == "completed" {
		if r.Conclusion != "success" {
			return false, "", failed
		}
		s.skip("the %s run for %s is green", workflow, short(sha))
		return false, id, nil
	}
	c := gh("run", "watch", id, "-R", name, "--exit-status")
	s.show(line(c))
	c.Stdout, c.Stderr = s.Stdout, s.Stderr
	_, err := s.Run.Output(ctx, c)
	if ctx.Err() != nil {
		return false, "", ctx.Err()
	}
	if err != nil {
		return false, "", failed
	}
	s.ok("the %s run for %s is green", workflow, short(sha))
	return true, id, nil
}

// runTries is how often a run is looked for, 3 s apart, after a push.
const runTries = 20

// appFiles writes the Node example into ./motel-example and commits it, each
// skipped when it is done, and returns main's commit: "" under
// --dry-run before there is one.
func (s *Setup) appFiles(ctx context.Context, a appTree, hostLine string) (string, error) {
	s.say("")
	s.say("The app's files, in ./%s (docs/first-deploy.md, step 3)", appCheckout)
	dir := filepath.Join(s.Dir, appCheckout)
	if !a.exists || a.empty || !a.git {
		var first []string
		if !a.exists || a.empty {
			first = append(first, "motel template node "+appCheckout)
		}
		first = append(first, "cd "+appCheckout)
		if !a.git {
			first = append(first, "git init -b main")
		}
		s.show(strings.Join(first, "\n"))
		if s.DryRun {
			s.say("  (--dry-run: not run)")
		} else {
			if !a.exists || a.empty {
				if _, err := template.Write("node", dir); err != nil {
					return "", &Stopped{Message: "writing the Node example into ./" + appCheckout + ": " + termtext.From(err.Error()).String() + "; empty or remove it, and run setup again"}
				}
			}
			if !a.git {
				if _, err := s.Run.Output(ctx, local.Cmd{Name: "git", Args: []string{"init", "-b", "main"}, Dir: dir, Stdout: s.Stdout, Stderr: s.Stderr}); err != nil {
					return "", s.failed(ctx, "git init")
				}
			}
		}
	}
	head := a.head
	if head != "" {
		s.skip("./%s has its first commit, %s", appCheckout, short(head))
	} else {
		const commit = `git add -A && git commit -m "motel's example Node app"`
		s.show(commit)
		if err := s.sh(ctx, dir, hostLine, commit); err != nil {
			return "", err
		}
		if !s.DryRun {
			out, err := s.output(ctx, local.Cmd{Name: "git", Args: []string{"rev-parse", "refs/heads/main"}, Dir: dir})
			if err != nil {
				return "", s.failed(ctx, "git rev-parse refs/heads/main")
			}
			head = strings.TrimSpace(string(out))
		}
	}

	return head, nil
}

// deployApp sets the app repository's variables, installs the library
// its executable needs on an arm64 box, and pushes ./motel-example's commit
// head, which deploys it: each skipped when it is done. Then it follows
// the run, and waits for the app to answer.
func (s *Setup) deployApp(ctx context.Context, f facts, n names, head string, r repo) error {
	s.say("")
	s.say("The app's variables, and its push (docs/first-deploy.md, step 4)")
	var cmds []local.Cmd
	vars, err := s.variables(ctx, r)
	if err != nil {
		return err
	}
	want := [][2]string{{"MOTEL_URL", "https://" + n.host + "/" + exampleApp}}
	if f.arch == "arm64" {
		want = append(want, [2]string{"MOTEL_RUNS_ON", armRunner})
	}
	for _, v := range want {
		if vars[v[0]] == v[1] {
			s.skip("its variable %s is %s", v[0], v[1])
			continue
		}
		c := gh("variable", "set", v[0], "-R", r.name, "--body", v[1])
		c.Dir = appCheckout
		cmds = append(cmds, c)
	}
	// The executable is a copy of Node, whose arm64 build links a
	// library a stock Debian 13 does not ship.
	if f.arch == "arm64" {
		if f.libatomic {
			s.skip("libatomic1 is installed on the box")
		} else {
			cmds = append(cmds, local.Cmd{Name: "ssh", Args: []string{"root@" + s.host, "apt", "install", "-y", "libatomic1"}, Dir: appCheckout})
		}
	}
	if r.main == "" || r.main != head {
		cmds = append(cmds, local.Cmd{Name: "git", Args: []string{"push", "-u", "origin", "main"}, Dir: appCheckout})
	} else {
		s.skip("%s on GitHub holds ./%s's commit %s", r.name, appCheckout, short(head))
	}
	ran, err := s.runAll(ctx, cmds, "the app's variables and its push")
	if err != nil {
		return err
	}
	site := "https://" + n.app + "/"
	if head == "" || !ran && len(cmds) > 0 {
		s.say("  Then the run is followed, and %s waited for: \"hello from …\".", site)
		return nil
	}
	_, id, err := s.watch(ctx, r.name, "deploy.yml", head, "What it lacked on GitHub or the box (a variable, libatomic1), setup has set by now: run it again. A fault of the app's is a commit on ./"+appCheckout+"'s main, which a run of motel setup root@"+s.host+" again pushes (docs/first-deploy.md, step 4, says what each failure means)")
	if err != nil {
		return err
	}
	body, err := s.waitFor(ctx, site, checkTries, deployed)
	if err != nil {
		return &Stopped{Message: err.Error() + ", where the app answers \"hello from …\" once deployed: the run's deploy step says what the box did, and journalctl -t motel-example on the box what the app wrote. A box made again since that run has no app until a deploy: gh run rerun " + id + " -R " + r.name + " deploys it again, then run motel setup root@" + s.host + " again"}
	}
	s.ok("%s answers: %s", site, termtext.From(strings.TrimSpace(firstLine(body))))
	return nil
}
