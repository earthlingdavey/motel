package setup

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/smallhoursorg/motel/client/internal/local"
	"github.com/smallhoursorg/motel/client/internal/template"
)

// fakeGitHub is GitHub's state, in $FAKE_BOX/github.json; a repository's
// commits are in the bare repository $FAKE_BOX/github/<owner>/<name>.git.
type fakeGitHub struct {
	Login string `json:"login"`
	// Scopes is the X-OAuth-Scopes header; nil sends none.
	Scopes   *string `json:"scopes"`
	Protocol string  `json:"protocol"`
	// LoggedOut: gh has no token.
	LoggedOut bool                 `json:"logged_out"`
	Repos     map[string]*fakeRepo `json:"repos"`
	// NoActions: a push starts no run.
	NoActions bool `json:"no_actions"`
	// FailRun names the repositories whose runs end red.
	FailRun map[string]bool `json:"fail_run"`
	// Deployed is the version the app runs, once its run is green.
	Deployed string `json:"deployed"`
	NextRun  int64  `json:"next_run"`
	// Orgs are the organizations on GitHub, with their members, and
	// Users other people's accounts; any other name but Login's is an
	// organization Login is a member of.
	Orgs  map[string][]string `json:"orgs"`
	Users []string            `json:"users"`
	// Nobody names accounts GitHub does not have.
	Nobody []string `json:"nobody"`
	// Renamed are repositories renamed away: the old name answers with
	// the new one's.
	Renamed map[string]string `json:"renamed"`
	// LateWorkflow is how many run lists answer 404 first, as before
	// GitHub has read a pushed workflow file.
	LateWorkflow int `json:"late_workflow"`
	// Cancel cancels the next run watched.
	Cancel bool `json:"cancel"`
	// Held are names someone else holds, which gh cannot see (a token
	// not given them): reads answer 404, and a create is refused.
	Held []string `json:"held"`
}

type fakeRepo struct {
	Private bool              `json:"private"`
	Vars    map[string]string `json:"vars"`
	Runs    []fakeRun         `json:"runs"`
}

type fakeRun struct {
	ID         int64  `json:"databaseId"`
	SHA        string `json:"sha"`
	Workflow   string `json:"workflow"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
}

func ptr(s string) *string { return &s }

// githubInsteadOf sends git's github.com addresses, by either protocol,
// to the bare repositories under box.
func githubInsteadOf(box string) string {
	return "[url \"file://" + filepath.Join(box, "github") + "/\"]\n\tinsteadOf = https://github.com/\n\tinsteadOf = git@github.com:\n"
}

func (r *rig) setGitHub(g fakeGitHub) {
	raw, _ := json.Marshal(g)
	if err := os.WriteFile(filepath.Join(r.box, "github.json"), raw, 0o600); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) github() fakeGitHub {
	var g fakeGitHub
	raw, _ := os.ReadFile(filepath.Join(r.box, "github.json"))
	_ = json.Unmarshal(raw, &g)
	return g
}

// ghLog is every gh the fake GitHub was asked, in order.
func (r *rig) ghLog() []string {
	raw, _ := os.ReadFile(filepath.Join(r.box, "gh.log"))
	_ = os.Remove(filepath.Join(r.box, "gh.log"))
	return slices.DeleteFunc(strings.Split(string(raw), "\n"), func(l string) bool { return l == "" })
}

// ghWrites are the gh commands of a log that change GitHub.
func ghWrites(log []string) []string {
	return slices.DeleteFunc(slices.Clone(log), func(l string) bool {
		return !strings.HasPrefix(l, "repo create") && !strings.HasPrefix(l, "variable set") && !strings.HasPrefix(l, "run watch")
	})
}

// mainOf is the commit a repository's main is at on the fake GitHub.
func mainOf(box, name string) string {
	out, err := exec.Command("git", "--git-dir", filepath.Join(box, "github", name+".git"), "rev-parse", "-q", "--verify", "refs/heads/main").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// https answers as the box does once init has reloaded it: the deploy
// webhook 401 to no token, the app's site 503 until the app's run
// deployed it, then the app's own answer.
func (r *rig) https(q *http.Request, b fakeBox) (*http.Response, error) {
	if r.httpsDown > 0 {
		r.httpsDown--
		return nil, errors.New("tls: failed to verify certificate: x509: certificate is not valid")
	}
	if b.Applied == nil || !b.Active {
		return nil, errors.New("connection refused")
	}
	code, body := 404, ""
	switch {
	case strings.HasPrefix(q.URL.Host, "deploy.") && q.URL.Path == "/example" && r.webhookFailsAfter < 0:
		code, body = 502, "bad gateway"
	case strings.HasPrefix(q.URL.Host, "deploy.") && q.URL.Path == "/example":
		code, body = 401, `{"error":"invalid or missing deploy token"}`
		if r.webhookFailsAfter > 0 {
			if r.webhookFailsAfter--; r.webhookFailsAfter == 0 {
				r.webhookFailsAfter = -1
			}
		}
	case strings.HasPrefix(q.URL.Host, "deploy."):
	case r.appAnswer != "":
		code, body = 200, r.appAnswer
	case r.github().Deployed != "":
		code, body = 200, "hello from "+r.github().Deployed+" (schema v1)\n"
	default:
		code, body = 503, "example is not running: nothing has been deployed yet, or its last deploy failed\n"
	}
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body)), Request: q}, nil
}

// fakeGH is gh, run in the test's own process (a program of its own
// would start the race detector's runtime on every call): args as gh's,
// cwd the directory it runs in, and its exit status.
func fakeGH(args []string, cwd string, stdout, stderr io.Writer) int {
	dir := os.Getenv("FAKE_BOX")
	if f, err := os.OpenFile(filepath.Join(dir, "gh.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		_, _ = f.WriteString(strings.Join(args, " ") + "\n")
		_ = f.Close()
	}
	var g fakeGitHub
	raw, _ := os.ReadFile(filepath.Join(dir, "github.json"))
	_ = json.Unmarshal(raw, &g)
	if g.Repos == nil {
		g.Repos = map[string]*fakeRepo{}
	}
	save := func() {
		raw, _ := json.Marshal(g)
		_ = os.WriteFile(filepath.Join(dir, "github.json"), raw, 0o600)
	}
	notFound := func() int {
		_, _ = fmt.Fprintln(stdout, `{"message":"Not Found","status":"404"}`)
		_, _ = fmt.Fprintln(stderr, "gh: Not Found (HTTP 404)")
		return 1
	}
	flag := func(name string) string {
		if i := slices.Index(args, name); i >= 0 && i+1 < len(args) {
			return args[i+1]
		}
		return ""
	}
	cmd := strings.Join(args, " ")
	if cmd == "--version" {
		_, _ = fmt.Fprintln(stdout, "gh version 2.83.0 (fake)")
		return 0
	}
	if g.LoggedOut {
		_, _ = fmt.Fprintln(stderr, "To get started with GitHub CLI, please run:  gh auth login")
		return 4
	}
	switch {
	case cmd == "api -i user":
		_, _ = fmt.Fprint(stdout, "HTTP/2.0 200 OK\r\nAccess-Control-Expose-Headers: ETag, Link, Location, Retry-After, X-GitHub-OTP, X-OAuth-Scopes, X-Accepted-OAuth-Scopes\r\nContent-Type: application/json; charset=utf-8\r\n")
		if g.Scopes != nil {
			_, _ = fmt.Fprintf(stdout, "X-Oauth-Scopes: %s\r\n", *g.Scopes)
		}
		_, _ = fmt.Fprintf(stdout, "\r\n{\"login\":%q,\"id\":1}", g.Login)
		return 0
	case len(args) == 4 && args[0] == "api" && strings.HasPrefix(args[1], "users/") && args[3] == `.type + " " + .login`:
		name := strings.TrimPrefix(args[1], "users/")
		for org := range g.Orgs {
			if strings.EqualFold(org, name) {
				_, _ = fmt.Fprintln(stdout, "Organization "+org)
				return 0
			}
		}
		switch {
		case slices.Contains(g.Nobody, name):
			return notFound()
		case strings.EqualFold(name, g.Login):
			_, _ = fmt.Fprintln(stdout, "User "+g.Login)
		case slices.Contains(g.Users, name):
			_, _ = fmt.Fprintln(stdout, "User "+name)
		default:
			_, _ = fmt.Fprintln(stdout, "Organization "+name)
		}
		return 0
	case len(args) == 2 && args[0] == "api" && strings.HasPrefix(args[1], "orgs/"):
		org, login, _ := strings.Cut(strings.TrimPrefix(args[1], "orgs/"), "/members/")
		if members, ok := g.Orgs[org]; ok && !slices.Contains(members, login) || !ok && login != g.Login {
			return notFound()
		}
		return 0
	case cmd == "config get git_protocol -h github.com":
		_, _ = fmt.Fprintln(stdout, g.Protocol)
		return 0
	case len(args) == 4 && args[0] == "api" && args[2] == "--jq" && args[3] == `.full_name + " " + (.private | tostring)`:
		name := strings.TrimPrefix(args[1], "repos/")
		if to, ok := g.Renamed[name]; ok {
			name = to
		}
		rp := g.Repos[name]
		if rp == nil {
			return notFound()
		}
		_, _ = fmt.Fprintln(stdout, name, rp.Private)
		return 0
	case len(args) == 4 && args[0] == "api" && strings.HasSuffix(args[1], "/branches/main"):
		name := strings.TrimSuffix(strings.TrimPrefix(args[1], "repos/"), "/branches/main")
		m := mainOf(dir, name)
		if g.Repos[name] == nil || m == "" {
			return notFound()
		}
		_, _ = fmt.Fprintln(stdout, m)
		return 0
	case len(args) == 8 && args[0] == "repo" && args[1] == "create" && cmd == "repo create "+args[2]+" --private --source . --remote origin":
		name := args[2]
		if g.Repos[name] != nil || slices.Contains(g.Held, name) {
			_, _ = fmt.Fprintln(stderr, "GraphQL: Name already exists on this account (createRepository)")
			return 1
		}
		bare := filepath.Join(dir, "github", name+".git")
		if out, err := exec.Command("git", "init", "-q", "--bare", "-b", "main", bare).CombinedOutput(); err != nil {
			_, _ = fmt.Fprintf(stderr, "%v %s", err, out)
			return 1
		}
		url := "https://github.com/" + name + ".git"
		if g.Protocol == "ssh" {
			url = "git@github.com:" + name + ".git"
		}
		add := exec.Command("git", "remote", "add", "origin", url)
		add.Dir = cwd
		if out, err := add.CombinedOutput(); err != nil {
			_, _ = fmt.Fprintf(stderr, "%v %s", err, out)
			return 1
		}
		g.Repos[name] = &fakeRepo{Private: true, Vars: map[string]string{}}
		save()
		_, _ = fmt.Fprintf(stdout, "✓ Created repository %s on GitHub\n✓ Added remote %s\n", name, url)
		return 0
	case len(args) == 7 && args[0] == "variable" && args[1] == "set" && args[3] == "-R" && args[5] == "--body":
		rp := g.Repos[args[4]]
		if rp == nil {
			return notFound()
		}
		rp.Vars[args[2]] = args[6]
		save()
		_, _ = fmt.Fprintf(stdout, "✓ Set Actions variable %s for %s\n", args[2], args[4])
		return 0
	case len(args) == 6 && args[0] == "variable" && args[1] == "list":
		rp := g.Repos[flag("-R")]
		if rp == nil {
			return notFound()
		}
		var list []map[string]string
		for k, v := range rp.Vars {
			list = append(list, map[string]string{"name": k, "value": v, "updatedAt": "2026-12-01T00:00:00Z"})
		}
		out, _ := json.Marshal(list)
		if list == nil {
			out = []byte("[]")
		}
		_, _ = fmt.Fprintln(stdout, string(out))
		return 0
	case len(args) > 2 && args[0] == "run" && args[1] == "list":
		name, sha, wf := flag("-R"), flag("--commit"), flag("--workflow")
		rp := g.Repos[name]
		if rp == nil {
			return notFound()
		}
		if g.LateWorkflow > 0 {
			g.LateWorkflow--
			save()
			_, _ = fmt.Fprintf(stderr, "HTTP 404: Not Found (https://api.github.com/repos/%s/actions/workflows/%s)\n", name, wf)
			return 1
		}
		if !g.NoActions && mainOf(dir, name) == sha && !slices.ContainsFunc(rp.Runs, func(r fakeRun) bool { return r.SHA == sha }) {
			g.NextRun++
			rp.Runs = append([]fakeRun{{ID: 9000 + g.NextRun, SHA: sha, Workflow: wf, Status: "in_progress"}}, rp.Runs...)
			save()
		}
		runs := []fakeRun{}
		for _, r := range rp.Runs {
			if r.SHA == sha && r.Workflow == wf {
				runs = append(runs, r)
			}
		}
		out, _ := json.Marshal(runs)
		_, _ = fmt.Fprintln(stdout, string(out))
		return 0
	case len(args) == 6 && args[0] == "run" && args[1] == "watch" && args[3] == "-R" && args[5] == "--exit-status":
		name := args[4]
		rp := g.Repos[name]
		if rp == nil {
			return notFound()
		}
		for i := range rp.Runs {
			run := &rp.Runs[i]
			if fmt.Sprint(run.ID) != args[2] {
				continue
			}
			run.Status, run.Conclusion = "completed", "success"
			if g.Cancel {
				g.Cancel, run.Conclusion = false, "cancelled"
			}
			if g.FailRun[name] || run.Workflow == "deploy.yml" && !appDeploys(dir, rp) {
				run.Conclusion = "failure"
			}
			if run.Workflow == "deploy.yml" && run.Conclusion == "success" {
				g.Deployed = run.SHA[:12]
			}
			save()
			_, _ = fmt.Fprintf(stdout, "✓ main %s · %d\n", run.Workflow, run.ID)
			if run.Conclusion != "success" {
				save()
				_, _ = fmt.Fprintf(stdout, "X main %s · %d: failure\n", run.Workflow, run.ID)
				return 1
			}
			return 0
		}
		return notFound()
	}
	_, _ = fmt.Fprintf(stderr, "fake gh: no such command here: %q\n", cmd)
	return 127
}

// appDeploys is whether the app's run deploys: its webhook set, and on
// an arm64 box, the runner and libatomic1 that box needs.
func appDeploys(dir string, rp *fakeRepo) bool {
	var b fakeBox
	raw, _ := os.ReadFile(filepath.Join(dir, "box.json"))
	_ = json.Unmarshal(raw, &b)
	if u := rp.Vars["MOTEL_URL"]; !strings.HasPrefix(u, "https://deploy.") || !strings.HasSuffix(u, "/example") {
		return false
	}
	return b.Arch != "arm64" || b.Libatomic && rp.Vars["MOTEL_RUNS_ON"] == armRunner
}

// enters are the Enters a fresh run asks for: the install, the
// repositories, init, the box's push, the app.
const enters = "\n\n\n\n\n"

// fullRun is a fresh run, every name answered and every Enter given.
func (r *rig) fullRun() string {
	r.t.Helper()
	out, err := r.run(answers+enters, false)
	if err != nil {
		r.t.Fatalf("%v\n%s", err, out)
	}
	return out
}

// The owner is read before anything changes: a name GitHub does not
// have, another person's, or an organization gh's account is not in.
func TestOwnerRefused(t *testing.T) {
	for _, tc := range []struct {
		owner, say string
	}{
		{"alcie", "alcie is no account or organization on GitHub"},
		{"bob", "bob is another person's account on GitHub, and gh is logged in as alice"},
		{"shop-co", "alice, whom gh is logged in as, is not a member of the organization shop-co on GitHub, or is a private one and gh's token lacks read:org"},
	} {
		r := newRig(t)
		g := r.github()
		g.Nobody, g.Orgs, g.Users = []string{"alcie"}, map[string][]string{"shop-co": {"carol"}, "alice-co": {"alice"}}, []string{"bob"}
		r.setGitHub(g)
		before := r.state()
		out, err := r.run(app+"\n\n"+tc.owner+"\n\n"+enters, false)
		var refused *Refused
		if !errors.As(err, &refused) || !strings.Contains(err.Error(), tc.say) || !strings.HasSuffix(err.Error(), "This run changed nothing") {
			t.Errorf("%s: err %v, want %q\n%s", tc.owner, err, tc.say, out)
		}
		if jsonOf(r.state()) != jsonOf(before) {
			t.Errorf("%s: the box changed", tc.owner)
		}
	}
	// An organization of the account's own goes on.
	r := newRig(t)
	g := r.github()
	g.Orgs = map[string][]string{"alice-co": {"alice"}}
	r.setGitHub(g)
	if out, err := r.run(app+"\n\nalice-co\n\n", true); err != nil || !strings.Contains(out, "ok  alice-co, organization on GitHub") {
		t.Errorf("an organization of alice's: err %v\n%s", err, out)
	}
}

// An owner typed in another case than GitHub's is refused: the box
// compares the repository claim exactly.
func TestOwnerSpelling(t *testing.T) {
	r := newRig(t)
	g := r.github()
	g.Orgs = map[string][]string{"Acme": {"alice"}}
	r.setGitHub(g)
	for _, owner := range []string{"acme", "Alice"} {
		out, err := r.run(app+"\n\n"+owner+"\n\n", true)
		var refused *Refused
		if !errors.As(err, &refused) || !strings.Contains(err.Error(), "GitHub spells "+owner+" as") {
			t.Errorf("%s: err %v\n%s", owner, err, out)
		}
	}
}

// A repository renamed away answers for its old name, by redirect: the
// name is free, and setup makes it.
func TestRenamedAway(t *testing.T) {
	r := newRig(t)
	g := r.github()
	g.Repos = map[string]*fakeRepo{"alice/old-boxes": {Private: true}}
	g.Renamed = map[string]string{"alice/motel-boxes": "alice/old-boxes"}
	r.setGitHub(g)
	out, err := r.run(answers, true)
	if err != nil || !strings.Contains(out, "alice/motel-boxes is not on GitHub yet") {
		t.Fatalf("err %v\n%s", err, out)
	}
}

// Just after a push, GitHub may not have read the workflow file yet,
// and answers 404 for it: setup asks again. A run cancelled is red.
func TestRunListBeforeTheWorkflow(t *testing.T) {
	r := newRig(t)
	g := r.github()
	g.LateWorkflow = 3
	r.setGitHub(g)
	r.fullRun()
	if r.github().LateWorkflow != 0 {
		t.Errorf("the 404s were not asked past")
	}
	r = newRig(t)
	g = r.github()
	g.Cancel = true
	r.setGitHub(g)
	if out, err := r.run(answers+enters, false); err == nil || !strings.Contains(err.Error(), "apply.yml run for") {
		t.Errorf("a cancelled run: err %v\n%s", err, out)
	}
}

// What setup takes for each answer over HTTPS.
func TestAnswers(t *testing.T) {
	for _, tc := range []struct {
		want  func(int, string) bool
		code  int
		body  string
		takes bool
	}{
		{unsigned, 401, "", true},
		{unsigned, 200, "", false},
		{notDeployed, 503, "example is not running: nothing has been deployed yet, or …", true},
		{notDeployed, 503, "service unavailable", false},
		{deployed, 200, "hello from 0123456789ab (schema v1)", true},
		{deployed, 200, "a site of its own", false},
		{deployed, 404, "hello from 0123456789ab", false},
	} {
		if got := tc.want(tc.code, tc.body); got != tc.takes {
			t.Errorf("%d %q: %v", tc.code, tc.body, got)
		}
	}
	for v, want := range map[string]bool{"ii ": true, "rc ": false, "un ": false, "": false} {
		if got := readFacts("libatomic=" + v + "\n").libatomic; got != want {
			t.Errorf("libatomic=%q: %v", v, got)
		}
	}
}

// A gh read that fails other than by a 404 stops: it is not taken for
// a repository not there.
func TestGitHubReadFails(t *testing.T) {
	r := newRig(t)
	r.answer = nil
	r.fail = func(c local.Cmd) bool {
		return c.Name == "gh" && len(c.Args) > 1 && c.Args[1] == "repos/alice/motel-boxes"
	}
	out, err := r.run(answers, true)
	var stopped *Stopped
	if !errors.As(err, &stopped) || !strings.HasPrefix(err.Error(), "gh api failed") {
		t.Fatalf("err %v\n%s", err, out)
	}
}

// A fix committed in ./motel-example after a red run, and not pushed, is
// pushed by a run again: GitHub's main is its parent.
func TestAppFixNotPushed(t *testing.T) {
	r := newRig(t)
	g := r.github()
	g.FailRun = map[string]bool{"alice/motel-example": true}
	r.setGitHub(g)
	if _, err := r.run(answers+enters, false); err == nil {
		t.Fatal("the red run went on")
	}
	g = r.github()
	g.FailRun = nil
	r.setGitHub(g)
	dir := filepath.Join(r.dir, appCheckout)
	gitOut(t, dir, "commit", "-q", "--allow-empty", "-m", "the fix")
	out, err := r.run("\n\n\n\n\n", false)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if head := strings.TrimSpace(gitOut(t, dir, "rev-parse", "HEAD")); mainOf(r.box, "alice/motel-example") != head || r.github().Deployed != head[:12] {
		t.Errorf("the fix was not pushed and deployed:\n%s", out)
	}
	// A fix on another branch is not main's, and is not pushed for it.
	gitOut(t, dir, "switch", "-q", "-c", "fix")
	gitOut(t, dir, "commit", "-q", "--allow-empty", "-m", "on a branch")
	g = r.github()
	r.setGitHub(g)
	out, err = r.run("\n\n\n\n", false)
	if err != nil || !strings.Contains(out, "alice/motel-example on GitHub holds ./motel-example's commit") {
		t.Fatalf("a branch: err %v\n%s", err, out)
	}
	gitOut(t, dir, "switch", "-q", "main")
	// One that does not follow GitHub's main is refused, with no word of
	// removing anything.
	gitOut(t, dir, "reset", "-q", "--hard", "HEAD~1")
	gitOut(t, dir, "commit", "-q", "--allow-empty", "-m", "elsewhere")
	out, err = r.run("\n\n\n\n\n", false)
	var refused *Refused
	if !errors.As(err, &refused) || !strings.Contains(err.Error(), "which ./motel-example's commit does not follow") || strings.Contains(err.Error(), "emove") {
		t.Errorf("err %v\n%s", err, out)
	}
}

// A run again while the box's workflow runs, with the app deployed,
// takes the app's own answer for the site.
func TestBoxRunAgainWithTheAppDeployed(t *testing.T) {
	r := newRig(t)
	r.fullRun()
	g := r.github()
	for i := range g.Repos["alice/motel-boxes"].Runs {
		g.Repos["alice/motel-boxes"].Runs[i].Status = "in_progress"
	}
	r.setGitHub(g)
	out, err := r.run("\n\n\n\n", false)
	if err != nil || !strings.Contains(out, "ok  https://"+app+"/ answers: hello from") {
		t.Fatalf("err %v\n%s", err, out)
	}
}

// The app's site answering something else after the box's run stops
// setup there.
func TestSiteAfterTheBoxRun(t *testing.T) {
	r := newRig(t)
	r.appAnswer = "a site of its own"
	out, err := r.run(answers+enters, false)
	var stopped *Stopped
	if !errors.As(err, &stopped) || !strings.Contains(err.Error(), "https://"+app+"/ did not answer as it should") || !strings.Contains(err.Error(), "answers 503 until the app is deployed") {
		t.Fatalf("err %v\n%s", err, out)
	}
	if e := r.github().Repos["alice/motel-example"]; e == nil || mainOf(r.box, "alice/motel-example") != "" || len(e.Vars) > 0 || r.state().Libatomic {
		t.Errorf("went on to the app, or made no app repository")
	}
}

// A box made again in the same directory after a full run: the app's
// run is green, the app is not on the new box, and setup names the line
// that deploys it again.
func TestRebuiltBox(t *testing.T) {
	r := newRig(t)
	r.fullRun()
	r.setBox(fakeBox{OS: "debian 13", Systemd: "257", Arch: "arm64", Virt: "none", Addresses: boxAddr + " 2001:db8::7"})
	g := r.github()
	g.Deployed = ""
	r.setGitHub(g)
	// The names, then the install, init and libatomic1.
	out, err := r.run("\n\n\n\n\n\n\n", false)
	var stopped *Stopped
	if !errors.As(err, &stopped) || !strings.Contains(err.Error(), "A box made again since that run has no app until a deploy: gh run rerun 9002 -R alice/motel-example deploys it again") {
		t.Fatalf("err %v\n%s", err, out)
	}
}

// gh logged in as an account an enterprise manages, its login with an
// underscore: it is not offered as the owner, and the question says
// why. The reads are shown so that they paste.
func TestManagedAccountAndQuoting(t *testing.T) {
	r := newRig(t)
	r.setGitHub(fakeGitHub{Login: "alice_acme", Scopes: ptr("repo, workflow"), Protocol: "https"})
	out, err := r.run(app+"\n\nacme-corp\n\n", true)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, s := range []string{
		"ok  gh, logged in to github.com as alice_acme",
		"gh is logged in as alice_acme, a managed account, whose own repositories get no GitHub-hosted runners: answer an organization.\n  The GitHub account or organization both repositories will be in: ",
		"$ gh api users/acme-corp --jq '.type + \" \" + .login'\n",
		"$ gh api repos/acme-corp/motel-boxes --jq '.full_name + \" \" + (.private | tostring)'\n",
	} {
		if !strings.Contains(out, s) {
			t.Errorf("output lacks %q:\n%s", s, out)
		}
	}
}

// A repository setup cannot make (a name someone else holds) stops it
// before init, so the box trusts neither; once the name is free, a run
// again makes only the missing one and goes on.
func TestRepositoryNotMadeBeforeInit(t *testing.T) {
	r := newRig(t)
	g := r.github()
	g.Held = []string{"alice/motel-example"}
	r.setGitHub(g)
	out, err := r.run(answers+enters, false)
	var stopped *Stopped
	if !errors.As(err, &stopped) || !strings.HasPrefix(err.Error(), "gh repo create alice/motel-example --private --source . --remote origin failed") {
		t.Fatalf("err %v\n%s", err, out)
	}
	if r.state().Applied != nil || strings.Contains(out, "moteld init $(") {
		t.Errorf("init was shown or ran: the box trusts alice/motel-example:\n%s", out)
	}
	if r.github().Repos["alice/motel-boxes"] == nil {
		t.Errorf("alice/motel-boxes not made")
	}
	g = r.github()
	g.Held = nil
	r.setGitHub(g)
	r.ghLog()
	// The names, then the repositories, init, the push and the app.
	out, err = r.run("\n\n\n\n"+"\n\n\n\n", false)
	if err != nil {
		t.Fatalf("again: %v\n%s", err, out)
	}
	if w := ghWrites(r.ghLog()); len(w) == 0 || w[0] != "repo create alice/motel-example --private --source . --remote origin" || slices.Contains(w, "repo create alice/motel-boxes --private --source . --remote origin") {
		t.Errorf("again: gh changed %q", w)
	}
	if !strings.Contains(out, "alice/motel-boxes is on GitHub, and ./motel-boxes's origin") || !strings.Contains(out, "  from ./motel-example:\n  $ gh repo create alice/motel-example") || r.github().Deployed == "" {
		t.Errorf("again: did not go on to the app:\n%s", out)
	}
}

// The app's repository there and the box's not, as a hand on GitHub
// may leave them: only the box's is made, before init.
func TestOnlyTheBoxRepositoryMissing(t *testing.T) {
	r := newRig(t)
	if out, err := r.run(answers+"\n\nn\n", false); err == nil {
		t.Fatalf("went on past init:\n%s", out)
	}
	g := r.github()
	delete(g.Repos, "alice/motel-boxes")
	r.setGitHub(g)
	gitOut(t, filepath.Join(r.dir, checkout), "remote", "remove", "origin")
	r.ghLog()
	out, err := r.run("\n\n\n\n"+"\n\n\n\n", false)
	if err != nil {
		t.Fatalf("again: %v\n%s", err, out)
	}
	if w := ghWrites(r.ghLog()); len(w) == 0 || w[0] != "repo create alice/motel-boxes --private --source . --remote origin" || slices.Contains(w, "repo create alice/motel-example --private --source . --remote origin") {
		t.Errorf("again: gh changed %q", w)
	}
	if !strings.Contains(out, "  from ./motel-boxes:\n  $ gh repo create alice/motel-boxes") || strings.Index(out, "repo create alice/motel-boxes") > strings.Index(out, "moteld init $(") || strings.Contains(out, "from ./motel-example:\n  $ gh repo create") {
		t.Errorf("again: the box's repository not made from ./motel-boxes before init:\n%s", out)
	}
}

// An ./motel-example whose commits are on another branch than main is
// refused before anything changes, naming the rename.
func TestExampleOnAnotherBranch(t *testing.T) {
	r := newRig(t)
	dir := filepath.Join(r.dir, appCheckout)
	if _, err := template.Write("node", dir); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "init", "-q", "-b", "master", dir).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	gitOut(t, dir, "add", "-A")
	gitOut(t, dir, "commit", "-q", "--no-gpg-sign", "-m", "mine")
	before := r.state()
	out, err := r.run(answers+enters, false)
	var refused *Refused
	if !errors.As(err, &refused) || !strings.Contains(err.Error(), "./motel-example is not on main, which setup commits to and pushes, and has no main: git -C motel-example switch -c main, or git -C motel-example branch -m main, then") {
		t.Fatalf("err %v\n%s", err, out)
	}
	if jsonOf(r.state()) != jsonOf(before) {
		t.Errorf("the box changed")
	}
	// Made by git init on master, with no commit yet: the same.
	r = newRig(t)
	dir = filepath.Join(r.dir, appCheckout)
	if _, err := template.Write("node", dir); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "init", "-q", "-b", "master", dir).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	before = r.state()
	out, err = r.run(answers+enters, false)
	if !errors.As(err, &refused) || !strings.Contains(err.Error(), "./motel-example is not on main") || jsonOf(r.state()) != jsonOf(before) {
		t.Fatalf("unborn: err %v\n%s", err, out)
	}
	// A HEAD on no branch, with no main: -q's exit 1, said as a branch.
	gitOut(t, dir, "add", "-A")
	gitOut(t, dir, "commit", "-q", "--no-gpg-sign", "-m", "mine")
	gitOut(t, dir, "checkout", "-q", "--detach")
	gitOut(t, dir, "branch", "-q", "-D", "master")
	out, err = r.run(answers+enters, false)
	if !errors.As(err, &refused) || !strings.Contains(err.Error(), "./motel-example is not on main") || jsonOf(r.state()) != jsonOf(before) {
		t.Fatalf("detached: err %v\n%s", err, out)
	}
	// A HEAD git cannot read is said as git's failure, not as a branch.
	if err := os.WriteFile(filepath.Join(dir, ".git", "HEAD"), []byte("garbage\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stopped *Stopped
	out, err = r.run(answers+enters, false)
	if !errors.As(err, &stopped) || !strings.HasPrefix(err.Error(), "git -C motel-example symbolic-ref HEAD failed") {
		t.Fatalf("a HEAD git cannot read: err %v\n%s", err, out)
	}
}

// gh logged in as a managed account, answering its organization: a run
// stopped at init's Enter goes on from the origins it left.
func TestManagedAccountResumes(t *testing.T) {
	r := newRig(t)
	r.setGitHub(fakeGitHub{Login: "alice_acme", Scopes: ptr("repo, workflow"), Protocol: "https"})
	if out, err := r.run(app+"\n\nacme-corp\n\n"+"\n\nn\n", false); err == nil {
		t.Fatalf("went on past init:\n%s", out)
	}
	if o := gitOut(t, filepath.Join(r.dir, checkout), "config", "--get", "remote.origin.url"); o != "https://github.com/acme-corp/motel-boxes.git\n" {
		t.Fatalf("origin %q", o)
	}
	out, err := r.run("\n\n\n\n"+"\n\n\n", false)
	if err != nil {
		t.Fatalf("again: %v\n%s", err, out)
	}
	if r.github().Deployed == "" {
		t.Errorf("again: not deployed")
	}
}

// ./motel-boxes made by git init on master, as init.defaultBranch
// leaves it: init would send master's commit and the push main, so it is
// refused before anything changes. ./motel-example as an empty git
// repository is refused by name.
func TestCheckoutsNotOnMain(t *testing.T) {
	r := newRig(t)
	dir := filepath.Join(r.dir, checkout)
	if _, err := template.Write("box", dir); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "init", "-q", "-b", "master", dir).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	before := r.state()
	out, err := r.run(answers+enters, false)
	var refused *Refused
	if !errors.As(err, &refused) || !strings.Contains(err.Error(), "./motel-boxes is not on main, which setup commits to, sends to the box and pushes: git -C motel-boxes switch main, or with no main, git -C motel-boxes switch -c main") || jsonOf(r.state()) != jsonOf(before) {
		t.Fatalf("err %v\n%s", err, out)
	}

	r = newRig(t)
	if out, err := exec.Command("git", "init", "-q", "-b", "main", filepath.Join(r.dir, appCheckout)).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	out, err = r.run(answers+enters, false)
	if !errors.As(err, &refused) || !strings.Contains(err.Error(), "./motel-example is a git repository with no files") {
		t.Fatalf("an empty repository: err %v\n%s", err, out)
	}
}

// GH_HOST naming another host is refused with the laptop's checks,
// before any read of the box or GitHub: the gh lines setup shows, and
// the page's, would go there. gh's default host another without it (the
// one host it is logged in to): every gh call setup makes still goes to
// github.com, whose repositories the box trusts.
func TestGitHubComWhateverGHHost(t *testing.T) {
	r := newRig(t)
	t.Setenv("GH_HOST", "ghes.example")
	before := r.state()
	out, err := r.run(answers+enters, false)
	var refused *Refused
	if !errors.As(err, &refused) || !strings.Contains(err.Error(), `GH_HOST is "ghes.example"`) || !strings.Contains(err.Error(), "env -u GH_HOST motel setup root@"+target) {
		t.Fatalf("err %v\n%s", err, out)
	}
	if log := r.sshLog(); len(log) != 1 || log[0].Args[0] != "-V" || len(r.ghLog()) > 0 || jsonOf(r.state()) != jsonOf(before) {
		t.Errorf("the box or GitHub was read before the refusal: ssh %+v", log)
	}

	t.Setenv("GH_HOST", "")
	r = newRig(t)
	r.ghDefaultHost = "ghes.example"
	r.fullRun()
	if r.github().Deployed == "" {
		t.Errorf("not deployed")
	}
}

// What a run again does with what it finds, each held by a test: a run
// found cancelled is red; gh naming no account is refused; the webhook
// failing its 401 after the box's run stops setup; a public app
// repository goes on, as only the box's must be private; --dry-run over
// a committed ./motel-example watches nothing; a repository there with
// a checkout that has no origin is refused, naming the remote to add.
func TestWhatARunFinds(t *testing.T) {
	var stopped *Stopped
	var refused *Refused

	r := newRig(t)
	r.fullRun()
	g := r.github()
	for i := range g.Repos["alice/motel-boxes"].Runs {
		g.Repos["alice/motel-boxes"].Runs[i].Conclusion = "cancelled"
	}
	r.setGitHub(g)
	if out, err := r.run("\n\n\n\n", false); !errors.As(err, &stopped) || !strings.Contains(err.Error(), "apply.yml run for") {
		t.Errorf("a cancelled run: err %v\n%s", err, out)
	}

	r = newRig(t)
	r.setGitHub(fakeGitHub{Login: "", Scopes: ptr("repo, workflow"), Protocol: "https"})
	if out, err := r.run(answers, true); !errors.As(err, &refused) || !strings.Contains(err.Error(), "gh api user named no GitHub account") {
		t.Errorf("no login: err %v\n%s", err, out)
	}

	r = newRig(t)
	r.webhookFailsAfter = 1
	if out, err := r.run(answers+enters, false); !errors.As(err, &stopped) || !strings.Contains(err.Error(), "where the deploy webhook answers 401 to a request with no token") {
		t.Errorf("the webhook after the box's run: err %v\n%s", err, out)
	}

	r = newRig(t)
	if out, err := r.run(answers+"\n\n\nn\n", false); err == nil {
		t.Fatalf("went on past the push:\n%s", out)
	}
	g = r.github()
	g.Repos["alice/motel-example"].Private = false
	r.setGitHub(g)
	r.ghLog()
	out, err := r.run("\n\n\n\n", true)
	if err != nil {
		t.Errorf("a public app repository: err %v\n%s", err, out)
	}
	if w := ghWrites(r.ghLog()); len(w) > 0 || !strings.Contains(out, "Then the run is followed, and https://"+app+"/ waited for") {
		t.Errorf("--dry-run over a committed ./motel-example: gh changed %q\n%s", w, out)
	}

	r = newRig(t)
	if out, err := r.run(answers+"\n\nn\n", false); err == nil {
		t.Fatalf("went on past init:\n%s", out)
	}
	gitOut(t, filepath.Join(r.dir, appCheckout), "remote", "remove", "origin")
	if out, err := r.run("\n\n\n\n"+enters, false); !errors.As(err, &refused) || !strings.Contains(err.Error(), "alice/motel-example exists on GitHub, and ./motel-example has no origin: if it is this checkout's, empty or holding its commit, git -C motel-example remote add origin https://github.com/alice/motel-example.git") {
		t.Errorf("no origin: err %v\n%s", err, out)
	}
}

func TestFirstLine(t *testing.T) {
	if got := firstLine(strings.Repeat("a", 119) + "é and more"); got != strings.Repeat("a", 119)+"…" {
		t.Errorf("cut inside a character: %q", got)
	}
	if got := firstLine("short\nsecond"); got != "short" {
		t.Errorf("%q", got)
	}
}

func TestReadUser(t *testing.T) {
	scopes, scoped, login := readUser("HTTP/2.0 200 OK\r\nX-Accepted-Oauth-Scopes: \r\nX-Oauth-Scopes: gist, read:org, repo\r\n\r\n{\"login\":\"alice\"}")
	if !scoped || !slices.Equal(scopes, []string{"gist", "read:org", "repo"}) || login != "alice" {
		t.Errorf("scopes %q %v, login %q", scopes, scoped, login)
	}
	if scopes, scoped, login := readUser("HTTP/2.0 200 OK\r\nX-Oauth-Scopes: \r\n\r\n{\"login\":\"bob\"}"); !scoped || len(scopes) != 0 || login != "bob" {
		t.Errorf("no scopes: %q %v %q", scopes, scoped, login)
	}
	if _, scoped, _ := readUser("HTTP/2.0 200 OK\r\nAccess-Control-Expose-Headers: ETag, X-OAuth-Scopes, X-Accepted-OAuth-Scopes\r\nContent-Type: application/json\r\n\r\n{\"login\":\"bob\"}"); scoped {
		t.Errorf("a fine-grained token's answer read as scoped")
	}
}

// The whole of a fresh run's GitHub half and the app, and a run again
// that finds them done.
func TestFreshBoxToTheApp(t *testing.T) {
	r := newRig(t)
	out := r.fullRun()
	g := r.github()
	boxHead := r.head()
	appHead := strings.TrimSpace(gitOut(t, filepath.Join(r.dir, appCheckout), "rev-parse", "HEAD"))
	if b := g.Repos["alice/motel-boxes"]; b == nil || !b.Private || mainOf(r.box, "alice/motel-boxes") != boxHead {
		t.Errorf("alice/motel-boxes: %+v at %q, want private at %s", b, mainOf(r.box, "alice/motel-boxes"), boxHead)
	}
	e := g.Repos["alice/motel-example"]
	if e == nil || mainOf(r.box, "alice/motel-example") != appHead {
		t.Fatalf("alice/motel-example: %+v", e)
	}
	if !maps(e.Vars, map[string]string{"MOTEL_URL": "https://" + host + "/example", "MOTEL_RUNS_ON": armRunner}) {
		t.Errorf("variables %v", e.Vars)
	}
	if _, ok := g.Repos["alice/motel-boxes"].Vars["MOTEL_VERSION"]; ok {
		t.Errorf("MOTEL_VERSION set for a stable release")
	}
	if !r.state().Libatomic {
		t.Errorf("libatomic1 not installed on the arm64 box")
	}
	if g.Deployed != appHead[:12] {
		t.Errorf("deployed %q, want %s", g.Deployed, appHead[:12])
	}
	for _, s := range []string{
		"ok  gh, logged in to github.com as alice",
		"gh's token has the scopes repo and workflow, and git pushes over https",
		"$ gh repo create alice/motel-boxes --private --source . --remote origin\n",
		"ok  https://" + host + "/example answers 401 over HTTPS",
		"Tell the box which repository it belongs to, as root, from ./motel-boxes",
		"The box repository's push, from ./motel-boxes",
		"  from ./motel-example:\n  $ gh variable set MOTEL_URL -R alice/motel-example",
		"ok  the apply.yml run for " + boxHead[:7] + " is green",
		"ok  https://" + host + "/example answers 401: the deploy webhook works",
		"ok  https://" + app + "/ answers 503: nothing has been deployed yet",
		"$ motel template node motel-example\n    cd motel-example\n    git init -b main\n",
		"$ gh variable set MOTEL_URL -R alice/motel-example --body https://" + host + "/example\n",
		"$ gh variable set MOTEL_RUNS_ON -R alice/motel-example --body ubuntu-24.04-arm\n",
		"  on the box, as root:\n  $ ssh root@" + target + " apt install -y libatomic1\n  from ./motel-example:\n  $ git push -u origin main\n",
		"ok  https://" + app + "/ answers: hello from " + appHead[:12] + " (schema v1)",
		"Done. https://" + app + "/ runs the example app.",
	} {
		if !strings.Contains(out, s) {
			t.Errorf("output lacks %q:\n%s", s, out)
		}
	}
	if n := strings.Count(out, "Enter runs"); n != 5 {
		t.Errorf("asked for Enter %d times, want 5 (install, the repositories, init, the push, the app)", n)
	}
	r.ranAsShown(out)
	// The box's repository is checked with the box answering over
	// HTTPS before its push; the variables are set before the app's.
	log := r.ghLog()
	if w := ghWrites(log); !slices.Equal(w[:3], []string{"repo create alice/motel-boxes --private --source . --remote origin", "repo create alice/motel-example --private --source . --remote origin", "run watch 9001 -R alice/motel-boxes --exit-status"}) {
		t.Errorf("gh changed, in order: %q", w)
	}

	out, err := r.run("\n\n\n\n", false)
	if err != nil {
		t.Fatalf("again: %v\n%s", err, out)
	}
	if w := ghWrites(r.ghLog()); len(w) > 0 {
		t.Errorf("again: gh changed %q", w)
	}
	for _, s := range []string{
		"[alice]",
		"alice/motel-boxes on GitHub holds ./motel-boxes's commit " + boxHead[:7],
		"the apply.yml run for " + boxHead[:7] + " is green",
		"./motel-example has its first commit, " + appHead[:7],
		"its variable MOTEL_URL is https://" + host + "/example",
		"libatomic1 is installed on the box",
		"the deploy.yml run for " + appHead[:7] + " is green",
		"answers: hello from " + appHead[:12],
	} {
		if !strings.Contains(out, s) {
			t.Errorf("again: output lacks %q:\n%s", s, out)
		}
	}
	if strings.Contains(out, "Enter runs") || strings.Contains(out, "$ git push") {
		t.Errorf("again: asked for Enter, or pushed:\n%s", out)
	}
}

func jsonOf(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func maps(a, b map[string]string) bool { return fmt.Sprint(a) == fmt.Sprint(b) }

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return string(out)
}

// A scope missing stops the run before anything on the box or GitHub,
// with the line that adds it.
func TestGitHubScopes(t *testing.T) {
	for _, tc := range []struct {
		name, scopes, protocol, say string
	}{
		{"no workflow over https", "gist, read:org, repo", "https", "gh's token lacks the scope workflow"},
		{"no repo", "workflow", "ssh", "gh's token lacks the scope repo"},
		{"neither", "read:org", "https", "gh auth refresh -h github.com -s repo,workflow"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			r.setGitHub(fakeGitHub{Login: "alice", Scopes: ptr(tc.scopes), Protocol: tc.protocol})
			before := r.state()
			out, err := r.run(answers+enters, false)
			var refused *Refused
			if !errors.As(err, &refused) || !strings.Contains(err.Error(), tc.say) || !strings.Contains(err.Error(), "Nothing was changed") {
				t.Fatalf("err %v, want %q\n%s", err, tc.say, out)
			}
			if fmt.Sprint(r.state()) != fmt.Sprint(before) || len(r.sshLog()) != 1 {
				t.Errorf("the box was read or changed")
			}
			if w := ghWrites(r.ghLog()); len(w) > 0 {
				t.Errorf("gh changed %q", w)
			}
		})
	}
	// Over ssh, repo alone does; a token with no scopes to read goes on,
	// saying so.
	for _, g := range []fakeGitHub{
		{Login: "alice", Scopes: ptr("repo"), Protocol: "ssh"},
		{Login: "alice", Protocol: "https"},
	} {
		r := newRig(t)
		r.setGitHub(g)
		out, err := r.run(answers, true)
		if err != nil {
			t.Fatalf("%+v: %v\n%s", g, err, out)
		}
		if g.Scopes == nil && !strings.Contains(out, "gh's token has no scopes to read") {
			t.Errorf("no scopes said:\n%s", out)
		}
	}
	r := newRig(t)
	r.setGitHub(fakeGitHub{LoggedOut: true})
	before := r.state()
	if out, err := r.run(answers+enters, false); err == nil || !strings.Contains(err.Error(), "gh could not read your account on github.com (it says why above): gh auth login --hostname github.com") || jsonOf(r.state()) != jsonOf(before) {
		t.Errorf("logged out: err %v\n%s", err, out)
	}
}

// Over ssh, the remotes are ssh's, and the push needs no workflow scope.
func TestPushOverSSH(t *testing.T) {
	r := newRig(t)
	r.setGitHub(fakeGitHub{Login: "alice", Scopes: ptr("repo"), Protocol: "ssh"})
	r.fullRun()
	if o := gitOut(t, filepath.Join(r.dir, checkout), "config", "--get", "remote.origin.url"); o != "git@github.com:alice/motel-boxes.git\n" {
		t.Errorf("origin %q", o)
	}
	if r.github().Deployed == "" {
		t.Errorf("not deployed")
	}
}

// Before the push, the deploy host must answer over HTTPS: waited for,
// and past the bound the run stops with nothing pushed; a run again
// goes on from there.
func TestHTTPSBeforeThePush(t *testing.T) {
	r := newRig(t)
	r.httpsDown = 10
	r.fullRun()
	if r.httpsDown != 0 {
		t.Errorf("HTTPS was not waited for")
	}

	r = newRig(t)
	r.httpsDown = httpsTries
	out, err := r.run(answers+enters, false)
	var stopped *Stopped
	if !errors.As(err, &stopped) || !strings.Contains(out, "It is asked every 5s, 36 times at most.") || !strings.Contains(err.Error(), "https://"+host+"/example did not answer as it should after 36 tries, 5s apart (no answer: tls: failed to verify certificate") || !strings.Contains(err.Error(), "Nothing was pushed") {
		t.Fatalf("err %v\n%s", err, out)
	}
	if g := r.github(); g.Repos["alice/motel-boxes"] == nil || mainOf(r.box, "alice/motel-boxes") != "" {
		t.Errorf("repository %+v, main %q: want made, and nothing pushed", g.Repos["alice/motel-boxes"], mainOf(r.box, "alice/motel-boxes"))
	}
	r.ghLog()
	// Names, then the push and the app.
	out, err = r.run("\n\n\n\n\n\n", false)
	if err != nil {
		t.Fatalf("again: %v\n%s", err, out)
	}
	if !strings.Contains(out, "alice/motel-boxes is on GitHub, and ./motel-boxes's origin") || strings.Contains(out, "$ gh repo create") {
		t.Errorf("again: made the repository again:\n%s", out)
	}
	if mainOf(r.box, "alice/motel-boxes") != r.head() || r.github().Deployed == "" {
		t.Errorf("again: not pushed, or the app not deployed")
	}
}

// Enter declined at each boundary of the GitHub half stops there, and
// leaves GitHub as the boundary before it did.
func TestStopAtGitHubsEnters(t *testing.T) {
	for _, tc := range []struct {
		name, stdin, say    string
		repos, init, pushed bool
	}{
		{"at the repositories", answers + "\nn\n", "stopped before the repositories on GitHub, at your answer", false, false, false},
		{"at init", answers + "\n\nn\n", "stopped before moteld init, at your answer", true, false, false},
		{"at the push", answers + "\n\n\nn\n", "stopped before the push, at your answer", true, true, false},
		{"at the app", answers + "\n\n\n\nn\n", "stopped before the app's variables and its push, at your answer", true, true, true},
		{"input ends at the app", answers + "\n\n\n\n", "stopped before the app's variables and its push: the input ended", true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			out, err := r.run(tc.stdin, false)
			var stopped *Stopped
			if !errors.As(err, &stopped) || !strings.Contains(err.Error(), tc.say) {
				t.Fatalf("err %v, want %q\n%s", err, tc.say, out)
			}
			g := r.github()
			if (g.Repos["alice/motel-boxes"] != nil) != tc.repos || (g.Repos["alice/motel-example"] != nil) != tc.repos {
				t.Errorf("alice/motel-boxes made %v, alice/motel-example made %v, want %v", g.Repos["alice/motel-boxes"] != nil, g.Repos["alice/motel-example"] != nil, tc.repos)
			}
			// The box trusts the two repositories only once both are made.
			if (r.state().Applied != nil) != tc.init {
				t.Errorf("init ran %v, want %v", r.state().Applied != nil, tc.init)
			}
			if (mainOf(r.box, "alice/motel-boxes") != "") != tc.pushed {
				t.Errorf("alice/motel-boxes pushed %v", mainOf(r.box, "alice/motel-boxes") != "")
			}
			if e := g.Repos["alice/motel-example"]; mainOf(r.box, "alice/motel-example") != "" || r.state().Libatomic || e != nil && len(e.Vars) > 0 {
				t.Errorf("the app's step ran")
			}
		})
	}
}

// The app's push fails after its repository and variables are made; a
// run again makes nothing twice and pushes.
func TestAppPushFailsThenRunAgain(t *testing.T) {
	r := newRig(t)
	r.fail = func(c local.Cmd) bool {
		return c.Name == "git" && len(c.Args) > 0 && c.Args[0] == "push" && filepath.Base(c.Dir) == appCheckout
	}
	out, err := r.run(answers+enters, false)
	var stopped *Stopped
	if !errors.As(err, &stopped) || !strings.HasPrefix(err.Error(), "git push -u origin main failed") {
		t.Fatalf("err %v\n%s", err, out)
	}
	if !r.state().Libatomic || r.github().Repos["alice/motel-example"] == nil || len(r.github().Repos["alice/motel-example"].Vars) != 2 {
		t.Fatalf("before the push: %+v", r.github().Repos["alice/motel-example"])
	}
	r.ghLog()
	r.sshLog()
	r.fail = nil
	// A variable changed on GitHub since is set again.
	g := r.github()
	g.Repos["alice/motel-example"].Vars["MOTEL_URL"] = "https://deploy.elsewhere.dev/example"
	r.setGitHub(g)
	out, err = r.run("\n\n\n\n\n", false)
	if err != nil {
		t.Fatalf("again: %v\n%s", err, out)
	}
	if w := ghWrites(r.ghLog()); len(w) != 2 || w[0] != "variable set MOTEL_URL -R alice/motel-example --body https://"+host+"/example" || !strings.HasPrefix(w[1], "run watch") {
		t.Errorf("again: gh changed %q, want MOTEL_URL set again and the run watched", w)
	}
	for _, c := range r.sshLog() {
		if strings.Contains(strings.Join(c.Args, " "), "libatomic1") {
			t.Errorf("again: libatomic1 installed again")
		}
	}
	if n := strings.Count(out, "Enter runs them;"); n != 1 || !strings.Contains(out, "$ git push -u origin main\nEnter runs them") {
		t.Errorf("again: want one Enter, for the variable and the push:\n%s", out)
	}
	if r.github().Deployed == "" {
		t.Errorf("again: not deployed")
	}
	r.ranAsShown(out)
}

// A run that goes red stops setup, naming the run; once it is green, a
// run again goes on.
func TestRedRuns(t *testing.T) {
	for _, repo := range []string{"alice/motel-boxes", "alice/motel-example"} {
		t.Run(repo, func(t *testing.T) {
			r := newRig(t)
			g := r.github()
			g.FailRun = map[string]bool{repo: true}
			r.setGitHub(g)
			out, err := r.run(answers+enters, false)
			var stopped *Stopped
			if !errors.As(err, &stopped) || !strings.Contains(err.Error(), "run for ") || !strings.Contains(err.Error(), "on "+repo+" failed: gh run view 9") || !strings.Contains(err.Error(), "--log-failed shows why, and gh run rerun 9") || repo == "alice/motel-boxes" && !strings.Contains(err.Error(), "A fault in the config is a fix committed, signed, in ./motel-boxes, which you push by hand (git -C motel-boxes push -u origin main); the app is then by hand too: docs/first-deploy.md, step 3's app files and repositories, then step 4") {
				t.Fatalf("err %v\n%s", err, out)
			}
			// Still red: the same stop, and nothing pushed again.
			if _, err := r.run("\n\n\n\n\n", false); !errors.As(err, &stopped) || !strings.Contains(err.Error(), "failed: gh run view") {
				t.Fatalf("again: err %v", err)
			}
			// Re-run green on GitHub.
			g = r.github()
			g.FailRun = nil
			for i := range g.Repos[repo].Runs {
				g.Repos[repo].Runs[i].Conclusion = "success"
			}
			if repo == "alice/motel-example" {
				g.Deployed = "0123456789ab"
			}
			r.setGitHub(g)
			out, err = r.run("\n\n\n\n\n", false)
			if err != nil || !strings.Contains(out, "answers: hello from") {
				t.Fatalf("green: err %v\n%s", err, out)
			}
		})
	}
}

// No run starts for a push (Actions off): setup says where to turn it on.
func TestNoRunStarts(t *testing.T) {
	r := newRig(t)
	g := r.github()
	g.NoActions = true
	r.setGitHub(g)
	out, err := r.run(answers+enters, false)
	if err == nil || !strings.Contains(err.Error(), "GitHub has started no apply.yml run for") || !strings.Contains(err.Error(), "Is Actions on?") || !strings.Contains(err.Error(), "the next push does, and the rest is then by hand") {
		t.Fatalf("err %v\n%s", err, out)
	}
	lists := 0
	for _, l := range r.ghLog() {
		if strings.HasPrefix(l, "run list") {
			lists++
		}
	}
	if lists != runTries {
		t.Errorf("asked for the run %d times, want %d", lists, runTries)
	}
}

// An amd64 box: no runner variable, no libatomic1.
func TestAmd64(t *testing.T) {
	r := newRig(t)
	b := r.state()
	b.Arch = "amd64"
	r.setBox(b)
	out := r.fullRun()
	if v := r.github().Repos["alice/motel-example"].Vars; len(v) != 1 || r.state().Libatomic || strings.Contains(out, "apt install -y libatomic1") || strings.Contains(out, "MOTEL_RUNS_ON") {
		t.Errorf("amd64: variables %v, libatomic1 %v:\n%s", v, r.state().Libatomic, out)
	}
}

// A release candidate's client sets MOTEL_VERSION on the box's
// repository before its push, so its first run checks with that release.
func TestReleaseCandidate(t *testing.T) {
	r := newRig(t)
	r.version = "v0.9.0-rc1"
	r.fullRun()
	if v := r.github().Repos["alice/motel-boxes"].Vars["MOTEL_VERSION"]; v != "0.9.0-rc1" {
		t.Errorf("MOTEL_VERSION %q", v)
	}
	if r.state().Version != "0.9.0~rc1" {
		t.Errorf("box: moteld %q", r.state().Version)
	}
	at := slices.IndexFunc(r.calls, func(c local.Cmd) bool { return c.Name == "gh" && slices.Contains(c.Args, "MOTEL_VERSION") })
	push := slices.IndexFunc(r.calls, func(c local.Cmd) bool { return c.Name == "git" && len(c.Args) > 0 && c.Args[0] == "push" })
	if at < 0 || push < at {
		t.Errorf("MOTEL_VERSION set at %d, the push at %d", at, push)
	}
	// Set as it should be, a run again leaves it.
	r.ghLog()
	if out, err := r.run("\n\n\n\n", false); err != nil {
		t.Fatalf("again: %v\n%s", err, out)
	}
	if w := ghWrites(r.ghLog()); len(w) > 0 {
		t.Errorf("again: gh changed %q", w)
	}
	// Changed on GitHub since, it is set again.
	g := r.github()
	g.Repos["alice/motel-boxes"].Vars["MOTEL_VERSION"] = "0.8.1"
	r.setGitHub(g)
	r.ghLog()
	if out, err := r.run("\n\n\n\n\n", false); err != nil {
		t.Fatalf("again: %v\n%s", err, out)
	}
	if v := r.github().Repos["alice/motel-boxes"].Vars["MOTEL_VERSION"]; v != "0.9.0-rc1" {
		t.Errorf("again: MOTEL_VERSION %q", v)
	}
}

// What GitHub or the checkouts hold that setup does not push into is
// refused before anything is installed.
func TestRepositoriesRefused(t *testing.T) {
	// stopAtPush leaves ./motel-boxes committed, and its repository made.
	stopAtPush := func(r *rig) {
		if out, err := r.run(answers+"\n\n\nn\n", false); err == nil {
			r.t.Fatalf("went on past the push:\n%s", out)
		}
	}
	for _, tc := range []struct {
		name string
		make func(r *rig)
		say  string
		// again: ./motel-boxes holds the answers, and a run asks only Enter.
		again bool
	}{
		{"a box repository there already", func(r *rig) {
			g := r.github()
			g.Repos = map[string]*fakeRepo{"alice/motel-boxes": {Private: true}}
			r.setGitHub(g)
		}, "alice/motel-boxes exists on GitHub already, and setup makes it new", false},
		{"a public box repository", func(r *rig) {
			stopAtPush(r)
			g := r.github()
			g.Repos["alice/motel-boxes"].Private = false
			r.setGitHub(g)
		}, "alice/motel-boxes is public on GitHub, and a box's repository is private", true},
		{"another app repository", func(r *rig) {
			bare := filepath.Join(r.box, "github", "alice", "motel-example.git")
			src := r.t.TempDir()
			for _, args := range [][]string{{"init", "-q", "-b", "main", src}, {"-C", src, "commit", "-q", "--allow-empty", "--no-gpg-sign", "-m", "mine"}, {"init", "-q", "--bare", "-b", "main", bare}, {"-C", src, "push", "-q", bare, "main"}} {
				if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
					r.t.Fatalf("git %v: %v %s", args, err, out)
				}
			}
			g := r.github()
			g.Repos = map[string]*fakeRepo{"alice/motel-example": {Private: true}}
			r.setGitHub(g)
		}, "alice/motel-example exists on GitHub already", false},
		{"./motel-example of its own", func(r *rig) {
			_ = os.MkdirAll(filepath.Join(r.dir, appCheckout), 0o700)
			_ = os.WriteFile(filepath.Join(r.dir, appCheckout, "index.php"), []byte("<?php"), 0o600)
		}, "./motel-example holds something other than motel's Node example", false},
		{"an origin elsewhere", func(r *rig) {
			if out, err := r.run(answers+"\nn\n", false); err == nil {
				r.t.Fatalf("went on past the repository:\n%s", out)
			}
			gitOut(r.t, filepath.Join(r.dir, checkout), "remote", "add", "origin", "https://gitlab.com/alice/motel-boxes.git")
		}, `./motel-boxes's origin is "https://gitlab.com/alice/motel-boxes.git", and setup pushes it to github.com's alice/motel-boxes`, true},
		{"an origin of another owner's on GitHub", func(r *rig) {
			stopAtPush(r)
			gitOut(r.t, filepath.Join(r.dir, checkout), "remote", "set-url", "origin", "git@github.com:bob/motel-boxes.git")
		}, `./motel-boxes's origin is "git@github.com:bob/motel-boxes.git", and setup pushes it to github.com's alice/motel-boxes`, true},
		{"an origin GitHub does not have", func(r *rig) {
			if out, err := r.run(answers+"\nn\n", false); err == nil {
				r.t.Fatalf("went on past the repository:\n%s", out)
			}
			gitOut(r.t, filepath.Join(r.dir, checkout), "remote", "add", "origin", "git@github.com:alice/motel-boxes.git")
		}, "./motel-boxes's origin names alice/motel-boxes, which GitHub does not have", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			tc.make(r)
			before := r.state()
			r.ghLog()
			stdin := answers + enters
			if tc.again {
				stdin = "\n\n\n\n" + enters
			}
			out, err := r.run(stdin, false)
			var refused *Refused
			if !errors.As(err, &refused) || !strings.Contains(err.Error(), tc.say) {
				t.Fatalf("err %v, want %q\n%s", err, tc.say, out)
			}
			if got := r.state(); jsonOf(got) != jsonOf(before) {
				t.Errorf("the box changed: %+v, was %+v", got, before)
			}
			if w := ghWrites(r.ghLog()); len(w) > 0 {
				t.Errorf("gh changed %q", w)
			}
		})
	}
}

// The box's own repository's main at another commit is refused.
func TestBoxRepositoryElsewhere(t *testing.T) {
	r := newRig(t)
	bare := filepath.Join(r.box, "github", "alice", "motel-boxes.git")
	// ./motel-boxes stopped before the push, with its repository made; then
	// someone pushed another commit there.
	if out, err := r.run(answers+"\n\n\nn\n", false); err == nil {
		t.Fatalf("went on:\n%s", out)
	}
	src := t.TempDir()
	for _, args := range [][]string{{"init", "-q", "-b", "main", src}, {"-C", src, "commit", "-q", "--allow-empty", "--no-gpg-sign", "-m", "other"}, {"-C", src, "push", "-q", bare, "main"}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	out, err := r.run("\n\n\n\n"+enters, false)
	var refused *Refused
	if !errors.As(err, &refused) || !strings.Contains(err.Error(), "alice/motel-boxes's main on GitHub is at") {
		t.Fatalf("err %v\n%s", err, out)
	}
}

// --dry-run over the GitHub half changes nothing there either, and shows
// every command a run would.
func TestDryRunShowsGitHub(t *testing.T) {
	r := newRig(t)
	out, err := r.run(answers, true)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if w := ghWrites(r.ghLog()); len(w) > 0 {
		t.Errorf("gh changed %q", w)
	}
	for _, c := range r.calls {
		if c.Name == "git" && len(c.Args) > 0 && c.Args[0] == "push" {
			t.Errorf("pushed")
		}
	}
	if _, err := os.Stat(filepath.Join(r.dir, appCheckout)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("./motel-example written")
	}
	var shownCmds []string
	for _, b := range shown(out) {
		if strings.HasPrefix(b, "gh repo") || strings.HasPrefix(b, "gh variable set") || strings.HasPrefix(b, "git push") || strings.HasPrefix(b, "ssh root@"+target+" apt") || strings.HasPrefix(b, "motel template node") {
			shownCmds = append(shownCmds, b)
		}
	}
	want := []string{
		"motel template node motel-example\ncd motel-example\ngit init -b main",
		"gh repo create alice/motel-boxes --private --source . --remote origin",
		"gh repo create alice/motel-example --private --source . --remote origin",
		"git push -u origin main",
		"gh variable set MOTEL_URL -R alice/motel-example --body https://" + host + "/example",
		"gh variable set MOTEL_RUNS_ON -R alice/motel-example --body ubuntu-24.04-arm",
		"ssh root@" + target + " apt install -y libatomic1",
		"git push -u origin main",
	}
	if !slices.Equal(shownCmds, want) {
		t.Errorf("shown %q\nwant %q", shownCmds, want)
	}
	if !strings.HasSuffix(out, "--dry-run: nothing was changed.\n") {
		t.Errorf("the end:\n%s", out)
	}
}
