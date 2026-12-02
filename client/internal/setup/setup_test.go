package setup

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/smallhoursorg/motel/client/internal/local"
	"github.com/smallhoursorg/motel/client/internal/template"
	"github.com/smallhoursorg/motel/examples/box"
)

// The tests run setup against a fake box and a fake GitHub, in the
// test's own process when setup runs ssh or gh itself. init's block
// runs ssh from sh, so the box is also a program named ssh, first on
// PATH: this test binary run again (TestMain). Both keep their state
// in JSON files. GitHub's repositories are bare ones on disk, which git
// reaches through an insteadOf for github.com. git, sh and ssh-keygen
// are the real ones, in temporary directories; DNS, the starter page
// and HTTPS are the test's.

func TestMain(m *testing.M) {
	if filepath.Base(os.Args[0]) == "ssh" {
		os.Exit(fakeSSH(os.Args[1:]))
	}
	os.Exit(m.Run())
}

// fakeBox is the box's state, in $FAKE_BOX/box.json.
type fakeBox struct {
	OS          string   `json:"os"`
	Systemd     string   `json:"systemd"`
	Arch        string   `json:"arch"`
	Virt        string   `json:"virt"`
	Version     string   `json:"version"` // dpkg's, "" when not installed
	Active      bool     `json:"active"`
	Addresses   string   `json:"addresses"`
	Listen      []string `json:"listen"`
	Applied     *applied `json:"applied"`
	AppliedRaw  string   `json:"applied_raw"`
	FailInstall bool     `json:"fail_install"`
	FailInit    bool     `json:"fail_init"`
	UID         string   `json:"uid"`
	Status      string   `json:"status"` // dpkg's two letters, ii by default
	NoCurl      bool     `json:"no_curl"`
	Libatomic   bool     `json:"libatomic"`
}

type sshCall struct {
	Args  []string `json:"args"`
	Stdin string   `json:"stdin"`
}

// fakeSSH is ssh as a program, which init's block runs from sh.
func fakeSSH(args []string) int { return theBox(args, os.Stdin, os.Stdout, os.Stderr) }

// theBox is the fake box: ssh's args, its input and output, and its exit
// status. The rig runs it in process for the ssh setup runs itself.
func theBox(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	dir := os.Getenv("FAKE_BOX")
	in, _ := io.ReadAll(stdin)
	logf, err := os.OpenFile(filepath.Join(dir, "log.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "fake ssh:", err)
		return 255
	}
	line, _ := json.Marshal(sshCall{Args: args, Stdin: string(in)})
	_, _ = logf.Write(append(line, '\n'))
	_ = logf.Close()
	if len(args) == 1 && args[0] == "-V" {
		_, _ = fmt.Fprintln(stderr, "OpenSSH_9.9p1, fake")
		return 0
	}
	// An alias's HostName, as ~/.ssh/config would give it.
	if len(args) == 2 && args[0] == "-G" {
		h := strings.TrimPrefix(args[1], "root@")
		if a, ok := strings.CutPrefix(os.Getenv("FAKE_ALIAS"), h+"="); ok {
			h = a
		}
		_, _ = fmt.Fprintf(stdout, "user root\nhostname %s\nport 22\n", h)
		return 0
	}
	if len(args) < 2 || args[0] != "root@"+os.Getenv("FAKE_TARGET") && args[0] != "root@"+os.Getenv("FAKE_NAME") {
		_, _ = fmt.Fprintf(stderr, "ssh: Could not resolve hostname %v\n", args)
		return 255
	}
	var b fakeBox
	raw, _ := os.ReadFile(filepath.Join(dir, "box.json"))
	_ = json.Unmarshal(raw, &b)
	save := func() {
		raw, _ := json.Marshal(b)
		_ = os.WriteFile(filepath.Join(dir, "box.json"), raw, 0o600)
	}
	remote := strings.Join(args[1:], " ")
	switch {
	case remote == "sh -s":
		if string(in) != preflight {
			_, _ = fmt.Fprintln(stderr, "fake ssh: not the preflight")
			return 1
		}
		status := ""
		if b.Version != "" {
			st := "ii"
			if b.Status != "" {
				st = b.Status
			}
			status = st + " " + b.Version
		}
		active := "inactive"
		if b.Active {
			active = "active"
		}
		ap := b.AppliedRaw
		if b.Applied != nil {
			j, _ := json.Marshal(b.Applied)
			ap = string(j)
		}
		uid, curl := "0", "/usr/bin/curl"
		if b.UID != "" {
			uid = b.UID
		}
		if b.NoCurl {
			curl = ""
		}
		_, _ = fmt.Fprintf(stdout, "uid=%s\nos=%s\nsystemd=%s\narch=%s\nvirt=%s\ncurl=%s\nmoteld=%s\nactive=%s\naddresses=%s\n", uid, b.OS, b.Systemd, b.Arch, b.Virt, curl, status, active, b.Addresses)
		for _, l := range b.Listen {
			_, _ = fmt.Fprintf(stdout, "listen=%s\n", l)
		}
		_, _ = fmt.Fprintf(stdout, "applied=%s\n", ap)
		if b.Libatomic {
			_, _ = fmt.Fprintln(stdout, "libatomic=ii ")
		} else {
			_, _ = fmt.Fprintln(stdout, "libatomic=")
		}
		return 0
	case remote == "apt install -y libatomic1":
		b.Libatomic = true
		save()
		_, _ = fmt.Fprintln(stdout, "Setting up libatomic1:arm64 ...")
		return 0
	case strings.HasPrefix(remote, "v=") && strings.HasSuffix(remote, " sh -s"):
		if string(in) != install {
			_, _ = fmt.Fprintln(stderr, "fake ssh: not the install block")
			return 1
		}
		if b.FailInstall {
			_, _ = fmt.Fprintln(stderr, "E: Unable to locate package")
			return 100
		}
		_, _ = fmt.Fprintln(stdout, "Setting up moteld ...")
		b.Version = strings.ReplaceAll(strings.TrimSuffix(strings.TrimPrefix(remote, "v="), " sh -s"), "-", "~")
		b.Active = true
		save()
		return 0
	case remote == "tar -xf -":
		tr := tar.NewReader(bytes.NewReader(in))
		for {
			h, err := tr.Next()
			if errors.Is(err, io.EOF) {
				return 0
			}
			if err != nil {
				_, _ = fmt.Fprintln(stderr, "tar:", err)
				return 2
			}
			to := filepath.Join(dir, "root", filepath.FromSlash(h.Name))
			if h.Typeflag == tar.TypeDir {
				_ = os.MkdirAll(to, 0o700)
				continue
			}
			body, _ := io.ReadAll(tr)
			_ = os.MkdirAll(filepath.Dir(to), 0o700)
			_ = os.WriteFile(to, body, 0o600)
		}
	case strings.HasPrefix(remote, "cd ") && strings.Contains(remote, " && moteld init "):
		host, sha, _ := strings.Cut(strings.TrimPrefix(remote, "cd "), " && moteld init ")
		if _, err := os.Stat(filepath.Join(dir, "root", host, "Caddyfile")); err != nil {
			_, _ = fmt.Fprintln(stderr, "init: no Caddyfile here")
			return 1
		}
		if b.FailInit {
			_, _ = fmt.Fprintln(stderr, "init: the reload failed")
			return 1
		}
		b.Applied = &applied{SHA: sha, Path: host + "/Caddyfile", Signer: "init"}
		save()
		_, _ = fmt.Fprintf(stdout, "init: box_webhook on %s\ninit: installed /etc/motel/Caddyfile\n", host)
		return 0
	}
	_, _ = fmt.Fprintf(stderr, "fake ssh: no such command here: %q\n", remote)
	return 127
}

// rig is one test's laptop and box.
type rig struct {
	t                *testing.T
	dir, home, box   string
	key              string
	dns              map[string][]string
	calls            []local.Cmd
	starter, refused bool
	// target is what follows root@, the box's address by default.
	target string
	// fail, when it says so, fails a command before it runs.
	fail func(local.Cmd) bool
	// answer, when it says so, answers a command in its place.
	answer func(local.Cmd) ([]byte, bool)
	// starterAfter is how many fetches of the starter page fail first.
	starterAfter int
	// starterNot is a name that answers something else on port 80.
	starterNot string
	// ctx, when set, is the run's.
	ctx context.Context
	// version is the client's, v0.9.0 by default.
	version string
	// httpsDown is how many HTTPS requests fail first, as before the
	// box has its certificates.
	httpsDown int
	// starterStatus, when set, is the starter page's status.
	starterStatus int
	// stdin, when set, is read after the answers run gives.
	stdin io.Reader
	// ghDefaultHost, when set, is the host gh goes to with no GH_HOST:
	// the one it is logged in to, when that is the only one.
	ghDefaultHost string
	// webhookFailsAfter, when set, is how many 401s the deploy webhook
	// answers before it answers 502.
	webhookFailsAfter int
	// appAnswer, when set, is what the app's site answers over HTTPS.
	appAnswer string
}

const (
	boxAddr = "203.0.113.7"
	target  = "203.0.113.7"
	app     = "shop.alice.dev"
	host    = "deploy.shop.alice.dev"
)

func needTools(t *testing.T) {
	t.Helper()
	for _, p := range []string{"git", "sh", "ssh-keygen"} {
		if _, err := exec.LookPath(p); err != nil {
			t.Skipf("SKIPPED — NOT TESTED HERE: %s is not installed (the dev container has it)", p)
		}
	}
}

func newRig(t *testing.T) *rig {
	t.Helper()
	needTools(t)
	r := &rig{t: t, dir: t.TempDir(), home: t.TempDir(), box: t.TempDir(), target: target, version: "v0.9.0"}
	r.dns = map[string][]string{app: {boxAddr}, host: {boxAddr}}
	bin := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(self, filepath.Join(bin, "ssh")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_BOX", r.box)
	t.Setenv("FAKE_TARGET", target)
	global := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(global, []byte("[user]\n\temail = alice@alice.dev\n\tname = Alice\n"+githubInsteadOf(r.box)), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(r.dir))
	if err := os.Mkdir(filepath.Join(r.home, ".ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	r.key = filepath.Join(r.home, ".ssh", "id_ed25519")
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "alice", "-f", r.key).CombinedOutput(); err != nil {
		t.Fatalf("ssh-keygen: %v\n%s", err, out)
	}
	r.setBox(fakeBox{OS: "debian 13", Systemd: "257", Arch: "arm64", Virt: "none", Addresses: boxAddr + " 2001:db8::7"})
	r.setGitHub(fakeGitHub{Login: "alice", Scopes: ptr("gist, read:org, repo, workflow"), Protocol: "https"})
	return r
}

func (r *rig) setBox(b fakeBox) {
	raw, _ := json.Marshal(b)
	if err := os.WriteFile(filepath.Join(r.box, "box.json"), raw, 0o600); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) state() fakeBox {
	var b fakeBox
	raw, _ := os.ReadFile(filepath.Join(r.box, "box.json"))
	_ = json.Unmarshal(raw, &b)
	return b
}

// sshLog is every ssh the fake box was asked, in order, the ones the
// init block runs included.
func (r *rig) sshLog() []sshCall {
	raw, _ := os.ReadFile(filepath.Join(r.box, "log.jsonl"))
	var calls []sshCall
	for _, l := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if l == "" {
			continue
		}
		var c sshCall
		_ = json.Unmarshal([]byte(l), &c)
		calls = append(calls, c)
	}
	_ = os.Remove(filepath.Join(r.box, "log.jsonl"))
	return calls
}

func (r *rig) Output(ctx context.Context, c local.Cmd) ([]byte, error) {
	r.calls = append(r.calls, c)
	if r.fail != nil && r.fail(c) {
		return nil, &exec.ExitError{}
	}
	if r.answer != nil {
		if out, ok := r.answer(c); ok {
			return out, nil
		}
	}
	// ssh as setup runs it, in process: a program of its own would
	// start the race detector's runtime on every call.
	if c.Name == "ssh" {
		var out bytes.Buffer
		w, e := io.Writer(&out), c.Stderr
		if c.Stdout != nil {
			w = c.Stdout
		}
		if e == nil {
			e = io.Discard
		}
		if theBox(c.Args, bytes.NewReader(c.Stdin), w, e) != 0 {
			return out.Bytes(), &exec.ExitError{}
		}
		return out.Bytes(), nil
	}
	if c.Name == "gh" {
		// gh's host: GH_HOST in the call's environment, else in the
		// process's, else github.com. The fake GitHub is github.com's.
		host := os.Getenv("GH_HOST")
		if host == "" {
			host = r.ghDefaultHost
		}
		for _, e := range c.Env {
			if h, ok := strings.CutPrefix(e, "GH_HOST="); ok {
				host = h
			}
		}
		if host != "" && host != "github.com" {
			if c.Stderr != nil {
				_, _ = fmt.Fprintf(c.Stderr, "fake gh: %s is not github.com: %s\n", host, strings.Join(c.Args, " "))
			}
			return nil, &exec.ExitError{}
		}
		var out bytes.Buffer
		w, e := io.Writer(&out), c.Stderr
		if c.Stdout != nil {
			w = c.Stdout
		}
		if e == nil {
			e = io.Discard
		}
		if fakeGH(c.Args, c.Dir, w, e) != 0 {
			return out.Bytes(), &exec.ExitError{}
		}
		return out.Bytes(), nil
	}
	return local.Exec{}.Output(ctx, c)
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(q *http.Request) (*http.Response, error) { return f(q) }

// run is one motel setup, with stdin as the answers.
func (r *rig) run(stdin string, dryRun bool) (string, error) {
	r.t.Helper()
	r.calls = nil
	var out, errOut bytes.Buffer
	s := &Setup{
		Target: "root@" + r.target, DryRun: dryRun, Version: r.version,
		Dir: r.dir, Home: r.home, Run: r,
		Stdin: stdinOf(stdin, r.stdin), Stdout: &out, Stderr: &errOut,
		LookupHost: func(_ context.Context, h string) ([]string, error) {
			if a, ok := r.dns[h]; ok {
				return a, nil
			}
			return nil, errors.New("no such host")
		},
		HTTP: &http.Client{Transport: roundTrip(func(q *http.Request) (*http.Response, error) {
			b := r.state()
			if q.URL.Scheme == "https" && !r.refused {
				return r.https(q, b)
			}
			body := "moteld is running. To serve your apps: moteld init from your box's repository, or edit /etc/motel/Caddyfile."
			switch {
			case r.refused:
				return nil, errors.New("connection refused")
			case r.starterAfter > 0:
				r.starterAfter--
				return nil, errors.New("connection refused")
			case q.URL.Host == r.starterNot:
				body = "a site of its own"
			case b.Version == "" || !b.Active:
				return nil, errors.New("connection refused")
			case b.Applied != nil || !r.starterOK():
				body = "a site of its own"
			}
			status := 200
			if r.starterStatus != 0 {
				status = r.starterStatus
			}
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Request: q}, nil
		})},
		Sleep: func(context.Context, time.Duration) error { return nil },
	}
	ctx := r.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	err := s.Do(ctx)
	return out.String() + errOut.String(), err
}

func (r *rig) starterOK() bool { return !r.starter }

func stdinOf(answers string, more io.Reader) io.Reader {
	if more == nil {
		return strings.NewReader(answers)
	}
	return io.MultiReader(strings.NewReader(answers), more)
}

func (r *rig) head() string {
	r.t.Helper()
	out, err := exec.Command("git", "-C", filepath.Join(r.dir, checkout), "rev-parse", "HEAD").Output()
	if err != nil {
		r.t.Fatalf("git rev-parse HEAD: %v", err)
	}
	return strings.TrimSpace(string(out))
}

// answers: the app's address, then Enter for the deploy host's default,
// the owner, Enter for the key's default.
const answers = app + "\n\nalice\n\n"

// shown are the commands a run printed: each block as it was shown.
func shown(out string) []string {
	var blocks []string
	open := false
	for _, l := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(l, "  $ "):
			blocks = append(blocks, l[4:])
			open = true
		case open && strings.HasPrefix(l, "    "):
			blocks[len(blocks)-1] += "\n" + l[4:]
		default:
			open = false
		}
	}
	return blocks
}

// ranAsShown checks that each ssh and sh the run started is a command
// it showed, in the order it showed them, and that sh ran with the host
// line shown before it.
func (r *rig) ranAsShown(out string) {
	r.t.Helper()
	blocks := shown(out)
	at := 0
	hostLine := ""
	for _, c := range r.calls {
		var want, hl string
		switch {
		case c.Name == "gh" && len(c.Args) > 1 && (c.Args[0] == "repo" || c.Args[0] == "variable" && c.Args[1] == "set" || c.Args[0] == "run" && c.Args[1] == "watch"),
			c.Name == "git" && len(c.Args) > 0 && c.Args[0] == "push":
			want = c.Name + " " + strings.Join(c.Args, " ")
		case c.Name == "ssh" && len(c.Stdin) == 0:
			want = "ssh " + strings.Join(c.Args, " ")
		case c.Name == "ssh":
			want = "ssh " + strings.Join(c.Args, " ") + " <<'EOF'\n" + string(c.Stdin) + "EOF"
		case c.Name == "sh":
			hl, want, _ = strings.Cut(c.Args[1], "\n")
		default:
			continue
		}
		found := false
		for ; at < len(blocks) && !found; at++ {
			b := blocks[at]
			if strings.HasPrefix(b, "host=") {
				var rest string
				hostLine, rest, _ = strings.Cut(b, "\n")
				b = rest
			}
			found = b == want
		}
		if !found {
			r.t.Errorf("ran %q, which the run did not show (in order); shown:\n%s", want, strings.Join(blocks, "\n--\n"))
			return
		}
		if c.Name == "sh" && hl != hostLine {
			r.t.Errorf("sh ran %q after %q, and the run showed %q", want, hl, hostLine)
		}
	}
}

func TestFreshBox(t *testing.T) {
	r := newRig(t)
	out, err := r.run(answers+enters, false)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	b := r.state()
	if b.Version != "0.9.0" || !b.Active {
		t.Errorf("box: moteld %q active %v, want 0.9.0 running", b.Version, b.Active)
	}
	head := r.head()
	if b.Applied == nil || b.Applied.SHA != head || b.Applied.Path != host+"/Caddyfile" {
		t.Errorf("box: applied %+v, want %s at %s/Caddyfile", b.Applied, head, host)
	}
	file, err := os.ReadFile(filepath.Join(r.dir, checkout, host, "Caddyfile"))
	if err != nil {
		t.Fatal(err)
	}
	if left := placeholders(file); len(left) > 0 {
		t.Errorf("placeholders left: %q", left)
	}
	pub, _ := os.ReadFile(r.key + ".pub")
	for _, want := range []string{
		"claim repository alice/motel-boxes",
		"claim workflow_ref alice/motel-boxes/.github/workflows/apply.yml@refs/heads/main",
		"artifact_allowlist api.github.com/repos/alice/",
		"audience " + host,
		"claim repository alice/motel-example",
		"claim workflow_ref alice/motel-example/.github/workflows/deploy.yml@refs/heads/main",
		"\n" + app + " {",
		"\n" + host + " {",
		"signer alice@alice.dev " + strings.Join(strings.Fields(string(pub))[:2], " "),
	} {
		if !bytes.Contains(file, []byte(want)) {
			t.Errorf("the Caddyfile lacks %q", want)
		}
	}
	commit, _ := exec.Command("git", "-C", filepath.Join(r.dir, checkout), "cat-file", "commit", "HEAD").Output()
	if !bytes.Contains(commit, []byte("-----BEGIN SSH SIGNATURE-----")) {
		t.Errorf("the commit is not signed:\n%s", commit)
	}
	if ref, _ := exec.Command("git", "-C", filepath.Join(r.dir, checkout), "symbolic-ref", "HEAD").Output(); string(ref) != "refs/heads/main\n" {
		t.Errorf("the branch is %q, want main", ref)
	}
	if _, err := os.Stat(filepath.Join(r.dir, checkout, templateHost)); err == nil {
		t.Errorf("%s/ is still there beside %s/", templateHost, host)
	}
	r.ranAsShown(out)
	var remote []string
	for _, c := range r.sshLog() {
		remote = append(remote, strings.Join(c.Args, " "))
	}
	want := []string{"-V", "root@" + target + " sh -s", "-G root@" + target, "root@" + target + " v=0.9.0 sh -s", "root@" + target + " tar -xf -", "root@" + target + " cd " + host + " && moteld init " + head, "root@" + target + " apt install -y libatomic1"}
	if !slices.Equal(remote, want) {
		t.Errorf("ssh ran\n%q\nwant\n%q", remote, want)
	}
	for _, s := range []string{"Enter runs it", "init: installed /etc/motel/Caddyfile", "gh repo create alice/motel-boxes --private --source . --remote origin"} {
		if !strings.Contains(out, s) {
			t.Errorf("output lacks %q:\n%s", s, out)
		}
	}
	if got := strings.Count(out, "Enter runs"); got != 5 {
		t.Errorf("asked for Enter %d times, want 5 (install, the repositories, init, the push, the app)", got)
	}

	// A run again finds it all done: the names come back from ./motel-boxes
	// as defaults, and nothing is installed or run on the box.
	out, err = r.run("\n\n\n\n", false)
	if err != nil {
		t.Fatalf("again: %v\n%s", err, out)
	}
	for _, s := range []string{
		"The app's address [" + app + "]",
		"[" + host + "]",
		"[alice]",
		"moteld 0.9.0 is installed and running",
		"./motel-boxes has its first commit",
		"the box runs " + head[:7] + ", this checkout's commit, from init",
	} {
		if !strings.Contains(out, s) {
			t.Errorf("again: output lacks %q:\n%s", s, out)
		}
	}
	if strings.Contains(out, "Enter runs") {
		t.Errorf("again: asked for Enter:\n%s", out)
	}
	if log := r.sshLog(); len(log) != 3 {
		t.Errorf("again: ssh ran %d times, want 3 (-V, the read, -G): %+v", len(log), log)
	}
	if r.head() != head {
		t.Errorf("again: a new commit")
	}
}

func TestDryRunChangesNothing(t *testing.T) {
	r := newRig(t)
	before := r.state()
	out, err := r.run(answers, true)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(r.dir, checkout)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("./motel-boxes was written: %v", err)
	}
	if got := r.state(); fmt.Sprint(got) != fmt.Sprint(before) {
		t.Errorf("the box changed: %+v", got)
	}
	for _, c := range r.calls {
		if c.Name == "sh" || c.Name == "ssh" && len(c.Args) > 1 && c.Args[0] != "-G" && string(c.Stdin) != preflight {
			t.Errorf("ran %s %q", c.Name, c.Args)
		}
	}
	if w := ghWrites(r.ghLog()); len(w) > 0 {
		t.Errorf("gh changed %q", w)
	}
	if n := strings.Count(out, "(--dry-run: not run)"); n != 11 {
		t.Errorf("%d commands marked not run, want 11 (install, template, signer, mv, commit, the app's template, its commit, the repositories, init, the push, the rest of the app):\n%s", n, out)
	}
	for _, s := range []string{"v=0.9.0 sh -s <<'EOF'", "motel template box motel-boxes", "motel signer add", "mv deploy.example.com $host", "moteld init $(git rev-parse HEAD)"} {
		if !strings.Contains(out, s) {
			t.Errorf("output lacks %q:\n%s", s, out)
		}
	}
	if strings.Contains(out, "Enter runs it") {
		t.Errorf("asked for Enter under --dry-run")
	}
}

func TestDNSFailureChangesNothing(t *testing.T) {
	for _, tc := range []struct {
		name, say string
		dns       []string
	}{
		{"no address", host + " does not resolve. At your DNS provider, add an A record for it, " + boxAddr, nil},
		{"the app's name", app + " points at 198.51.100.9, which is not this box", []string{"app:198.51.100.9"}},
		{"another box", host + " points at 198.51.100.9, which is not this box", []string{"198.51.100.9"}},
		{"a stale AAAA", host + " points at 2001:db8::99, which is not this box", []string{boxAddr, "2001:db8::99"}},
		// The box holds 10.0.0.2 too, which Let's Encrypt cannot reach.
		{"a private address of the box's", host + " points at 10.0.0.2, which is not this box. At your DNS provider, point it at " + boxAddr + " alone", []string{"10.0.0.2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			switch {
			case tc.dns == nil:
				delete(r.dns, host)
			case strings.HasPrefix(tc.dns[0], "app:"):
				r.dns[app] = []string{strings.TrimPrefix(tc.dns[0], "app:")}
			default:
				r.dns[host] = tc.dns
			}
			b := r.state()
			b.Addresses += " 10.0.0.2 172.17.0.1"
			r.setBox(b)
			before := r.state()
			out, err := r.run(answers+enters, false)
			var refused *Refused
			if !errors.As(err, &refused) || !strings.Contains(err.Error(), tc.say) || !strings.HasSuffix(err.Error(), "This run changed nothing") {
				t.Fatalf("err %v, want a refusal saying %q\n%s", err, tc.say, out)
			}
			if got := r.state(); fmt.Sprint(got) != fmt.Sprint(before) {
				t.Errorf("the box changed: %+v", got)
			}
			if _, err := os.Stat(filepath.Join(r.dir, checkout)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("./motel-boxes was written")
			}
			if log := r.sshLog(); len(log) != 3 {
				t.Errorf("ssh ran %d times, want 3 (-V, the read, -G): %+v", len(log), log)
			}
		})
	}
}

// Transcript 2b: the commit's signature fails (a hardware key's touch
// timed out), after the install; the run again goes on from there.
func TestMidwayFailureAndRunAgain(t *testing.T) {
	r := newRig(t)
	global := os.Getenv("GIT_CONFIG_GLOBAL")
	good, _ := os.ReadFile(global)
	if err := os.WriteFile(global, append(slices.Clone(good), "[gpg \"ssh\"]\n\tprogram = false\n"...), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := r.run(answers+enters, false)
	var stopped *Stopped
	if !errors.As(err, &stopped) || !strings.Contains(err.Error(), "the command above failed: what it printed says why. Run motel setup root@"+target+" again") {
		t.Fatalf("err %v, want the commit stopped\n%s", err, out)
	}
	if b := r.state(); b.Version != "0.9.0" || b.Applied != nil {
		t.Fatalf("box after the first run: %+v", b)
	}
	if _, err := exec.Command("git", "-C", filepath.Join(r.dir, checkout), "rev-parse", "-q", "--verify", "HEAD").Output(); err == nil {
		t.Fatal("a commit was made")
	}
	r.sshLog()

	if err := os.WriteFile(global, good, 0o600); err != nil {
		t.Fatal(err)
	}
	// Every name comes back from ./motel-boxes; Enter for init and the
	// GitHub half.
	out, err = r.run("\n\n\n\n\n\n\n\n", false)
	if err != nil {
		t.Fatalf("again: %v\n%s", err, out)
	}
	head := r.head()
	if b := r.state(); b.Applied == nil || b.Applied.SHA != head {
		t.Errorf("again: box %+v, want init at %s", b.Applied, head)
	}
	if got := strings.Count(out, "Enter runs"); got != 4 {
		t.Errorf("again: asked for Enter %d times, want 4 (the repositories, init, the push, the app)", got)
	}
	for _, s := range []string{"moteld 0.9.0 is installed and running", "already lists this key"} {
		if !strings.Contains(out, s) {
			t.Errorf("again: output lacks %q:\n%s", s, out)
		}
	}
	if strings.Contains(out, "motel template box") || strings.Contains(out, "cd boxes\n    git init") || strings.Contains(out, "mv deploy.example.com") {
		t.Errorf("again: wrote the template, made the repository or moved the box again:\n%s", out)
	}
	r.ranAsShown(out)
	file, _ := os.ReadFile(filepath.Join(r.dir, checkout, host, "Caddyfile"))
	if n := bytes.Count(file, []byte("\n\t\tsigner ")); n != 1 {
		t.Errorf("%d signer lines, want 1", n)
	}
}

// An init that fails leaves the commit; the run again sends it.
func TestInitFailsThenRunAgain(t *testing.T) {
	r := newRig(t)
	b := r.state()
	b.FailInit = true
	r.setBox(b)
	out, err := r.run(answers+enters, false)
	var stopped *Stopped
	if !errors.As(err, &stopped) || !strings.Contains(err.Error(), "init did not finish") {
		t.Fatalf("err %v\n%s", err, out)
	}
	b = r.state()
	b.FailInit = false
	r.setBox(b)
	out, err = r.run("\n\n\n\n\n\n\n\n", false)
	if err != nil {
		t.Fatalf("again: %v\n%s", err, out)
	}
	if b := r.state(); b.Applied == nil || b.Applied.SHA != r.head() {
		t.Errorf("again: box %+v", b.Applied)
	}
	r.ranAsShown(out)
}

func TestStopAtEnter(t *testing.T) {
	for _, tc := range []struct {
		name, stdin, say string
		installed        bool
	}{
		{"n at the install", answers + "n\n", "stopped before installing moteld, at your answer", false},
		{"no input at the install", answers, "stopped before installing moteld: the input ended", false},
		{"n at init", answers + "\n\nn\n", "stopped before moteld init, at your answer", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			out, err := r.run(tc.stdin, false)
			var stopped *Stopped
			if !errors.As(err, &stopped) || !strings.Contains(err.Error(), tc.say) || !strings.Contains(err.Error(), "Run motel setup root@"+target+" again to go on") {
				t.Fatalf("err %v, want %q\n%s", err, tc.say, out)
			}
			b := r.state()
			if b.Applied != nil || (b.Version != "") != tc.installed {
				t.Errorf("box: %+v", b)
			}
			_, statErr := os.Stat(filepath.Join(r.dir, checkout))
			if tc.installed == errors.Is(statErr, os.ErrNotExist) {
				t.Errorf("./motel-boxes written: %v, want %v", statErr == nil, tc.installed)
			}
		})
	}
}

func TestBoxChecks(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*fakeBox)
		say  string
	}{
		{"Debian 12", func(b *fakeBox) { b.OS = "debian 12" }, `the box runs "debian 12", and motel needs Debian 13`},
		{"Ubuntu", func(b *fakeBox) { b.OS = "ubuntu 24.04" }, `the box runs "ubuntu 24.04"`},
		{"old systemd", func(b *fakeBox) { b.Systemd = "256" }, "the box's systemd is 256"},
		{"i386", func(b *fakeBox) { b.Arch = "i386" }, `the box is "i386"`},
		{"a container", func(b *fakeBox) { b.Virt = "lxc" }, "the box is a container (lxc)"},
		{"nginx", func(b *fakeBox) {
			b.Listen = []string{`LISTEN 0      511          0.0.0.0:80        0.0.0.0:*    users:(("nginx",pid=700,fd=6))`}
		}, `something other than moteld listens on 80 or 443, which motel serves: LISTEN 0 511 0.0.0.0:80 0.0.0.0:* users:(("nginx",pid=700,fd=6))`},
		{"another moteld", func(b *fakeBox) { b.Version, b.Active = "0.8.1", true }, "the box has moteld 0.8.1, and this motel installs 0.9.0"},
		{"an applied.json not read", func(b *fakeBox) { b.Version, b.Active, b.AppliedRaw = "0.9.0", true, "{" }, "applied.json is not one setup can read"},
		{"not root", func(b *fakeBox) { b.UID = "1000" }, "the session on the box is not root's (uid 1000)"},
		{"an applied.json with no commit", func(b *fakeBox) { b.Version, b.Active, b.AppliedRaw = "0.9.0", true, `{"sha":"","signer":"init"}` }, "applied.json is not one setup can read"},
		{"held at another release", func(b *fakeBox) { b.Version, b.Active, b.Status = "0.8.1", true, "hi" }, "the box has moteld 0.8.1, and this motel installs 0.9.0"},
		{"no curl", func(b *fakeBox) { b.NoCurl = true }, "curl is not installed on the box"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			b := r.state()
			tc.edit(&b)
			r.setBox(b)
			out, err := r.run(answers+enters, false)
			var refused *Refused
			if !errors.As(err, &refused) || !strings.Contains(err.Error(), tc.say) {
				t.Fatalf("err %v, want %q\n%s", err, tc.say, out)
			}
			if got := r.state(); fmt.Sprint(got) != fmt.Sprint(b) {
				t.Errorf("the box changed: %+v", got)
			}
			if strings.Contains(out, "Names") {
				t.Errorf("asked the names before refusing")
			}
		})
	}
}

func TestBoxPushedTo(t *testing.T) {
	r := newRig(t)
	b := r.state()
	b.Version, b.Active = "0.9.0", true
	b.Applied = &applied{SHA: "4f1c2a9b8e7d", Path: host + "/Caddyfile", Signer: "alice@alice.dev"}
	r.setBox(b)
	out, err := r.run("", false)
	if err != nil || !strings.Contains(out, "step 3's app files and repositories, then step 4") || !strings.Contains(out, "is set up already: it runs commit 4f1c2a9, from a signed push or moteld box baseline, not init") {
		t.Fatalf("err %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(r.dir, checkout)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("./motel-boxes was written")
	}
}

// A box that answers port 80 with something else than the starter
// page serves a config of its own, or cannot be reached there: init is
// not run.
func TestStarterPage(t *testing.T) {
	for _, tc := range []struct {
		name    string
		refused bool
		say     string
	}{
		{"a config of its own", false, "http://" + app + "/ does not answer moteld's starter page (it answered 200)"},
		{"80 closed", true, "http://" + app + "/ does not answer moteld's starter page (no answer). TCP 80 must be open"},
		{"the deploy host's own", false, "http://" + host + "/ does not answer moteld's starter page (it answered 200)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			if tc.name == "the deploy host's own" {
				r.starterNot = host
			} else {
				r.starter, r.refused = true, tc.refused
			}
			out, err := r.run(answers+enters, false)
			var refused *Refused
			if !errors.As(err, &refused) || !strings.Contains(err.Error(), tc.say) {
				t.Fatalf("err %v, want %q\n%s", err, tc.say, out)
			}
			if _, err := os.Stat(filepath.Join(r.dir, checkout)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("./motel-boxes was written")
			}
		})
	}
}

func TestRefusedBeforeAnything(t *testing.T) {
	for _, tc := range []struct {
		target, version, say string
	}{
		{"203.0.113.7", "v0.9.0", "setup logs in to the box as root"},
		{"alice@203.0.113.7", "v0.9.0", "setup logs in to the box as root"},
		{"root@-oProxyCommand=x", "v0.9.0", "is not an address or a host name"},
		{"root@box;reboot", "v0.9.0", "is not an address or a host name"},
		{"root@203.0.113.7", "(devel)", "this motel is (devel), not a release"},
	} {
		var out bytes.Buffer
		s := &Setup{Target: tc.target, Version: tc.version, Run: failRunner{}, Stdout: &out, Stderr: &out}
		err := s.Do(context.Background())
		var refused *Refused
		if !errors.As(err, &refused) || !strings.Contains(err.Error(), tc.say) {
			t.Errorf("%s %s: err %v, want %q", tc.target, tc.version, err, tc.say)
		}
	}
}

type failRunner struct{}

func (failRunner) Output(context.Context, local.Cmd) ([]byte, error) {
	return nil, errors.New("ran a program")
}

func TestAnswersAskedAgain(t *testing.T) {
	r := newRig(t)
	// A placeholder, a bad name, then good ones; the deploy host the
	// app's; an owner with a space; a key that is not there.
	stdin := "example.com\nShop_Alice\nshop_alice.dev\n" + app + "\n" + app + "\ndeploy_shop.alice.dev\n\nyour-org\nal ice\nalice\n~/.ssh/none.pub\n~/.ssh/id_ed25519\n\n"
	out, err := r.run(stdin, true)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, s := range []string{
		"example.com is the template's own placeholder",
		"a host name, such as shop.example.org",
		"the deploy host is a name of its own",
		"your-org is the template's own placeholder",
		"a GitHub name is letters",
		"no key at " + filepath.Join(r.home, ".ssh", "none.pub"),
		"the public half, the .pub file",
	} {
		if !strings.Contains(out, s) {
			t.Errorf("output lacks %q", s)
		}
	}
	if n := strings.Count(out, "a host name, such as shop.example.org"); n != 3 {
		t.Errorf("%d names refused as host names, want 3 (Shop_Alice, shop_alice.dev, deploy_shop.alice.dev)", n)
	}
}

func TestFill(t *testing.T) {
	tmpl, err := fs.ReadFile(box.Files, templateHost+"/Caddyfile")
	if err != nil {
		t.Fatal(err)
	}
	if len(placeholders(tmpl)) != 8 {
		t.Fatalf("the template has %d lines with a placeholder, and docs/first-deploy.md says eight: %q", len(placeholders(tmpl)), placeholders(tmpl))
	}
	for _, n := range []names{
		{app: "shop.alice.dev", host: "deploy.shop.alice.dev", owner: "alice"},
		// Names that hold the template's are filled once.
		{app: "example.com.au", host: "deploy.example.com.au", owner: "your-org-ltd"},
		{app: "a.dev", host: "box.b.dev", owner: "A-1"},
		{app: "myexample.com", host: "deploy.myexample.com", owner: "alice"},
	} {
		got := n.fill(tmpl)
		if left := placeholders(got); len(left) > 0 {
			t.Errorf("%+v: placeholders left %q", n, left)
		}
		if !n.holds(got) {
			t.Errorf("%+v: does not hold its names", n)
		}
		if bytes.Contains(got, []byte("deploy.deploy")) || bytes.Contains(got, []byte(".au.au")) {
			t.Errorf("%+v: filled twice", n)
		}
		// Another answer that one of these holds is not taken for it.
		for _, other := range []names{
			{app: n.app, host: n.host, owner: n.owner[1:]},
			{app: n.app[1:], host: n.host, owner: n.owner},
			{app: n.app, host: n.host[1:], owner: n.owner},
		} {
			if other.holds(got) {
				t.Errorf("%+v is taken for %+v", other, n)
			}
		}

	}
}

// The preflight under sh, with the box's programs replaced: what
// readFacts reads from it is what they said.
func TestPreflightScript(t *testing.T) {
	needTools(t)
	bin := t.TempDir()
	stub := func(name, body string) {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	stub("id", "echo 0")
	stub("systemctl", `case $1 in --version) printf 'systemd 257 (257.9-1~deb13u1)\n+PAM +AUDIT\n' ;; is-active) echo active ;; esac`)
	stub("dpkg", "echo arm64")
	// Without --container it would name the VM's hypervisor.
	stub("systemd-detect-virt", `[ "$*" = --container ] && { echo none; exit 1; }; echo kvm`)
	stub("dpkg-query", `printf '%s' 'ii 0.9.0~rc1'`)
	stub("hostname", "echo '203.0.113.7 10.0.0.2 2001:db8::7 '")
	// Without its filter, ss would list sshd on 22 too.
	stub("ss", `[ "$*" = "-Hltnp ( sport = :80 or sport = :443 )" ] || echo 'LISTEN 0 128 0.0.0.0:22 0.0.0.0:* users:(("sshd",pid=600,fd=3))'
printf 'LISTEN 0 4096 *:443 *:* users:(("moteld",pid=812,fd=9))\nLISTEN 0 511 0.0.0.0:80 0.0.0.0:* users:(("nginx",pid=700,fd=6))\n'`)
	stub("curl", "true")
	// applied.json as the box writes it, by its path; indented, as a
	// hand-written one may be.
	stub("cat", `[ "$1" = /var/lib/motel-box/applied.json ] && printf '{\n  "sha": "4f1c2a9b8e7d4f1c2a9b8e7d4f1c2a9b8e7d4f1c",\n  "path": "deploy.a.dev/Caddyfile",\n  "signer": "init"\n}\n'`)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, err := exec.Command("sh", "-c", preflight).Output()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	f := readFacts(string(out))
	if f.uid != "0" || f.systemd != 257 || f.arch != "arm64" || f.virt != "none" || f.status != "ii" || f.version != "0.9.0~rc1" || !f.active || !f.runs("0.9.0-rc1") {
		t.Errorf("facts %+v from:\n%s", f, out)
	}
	if !slices.Equal(f.addresses, []string{"203.0.113.7", "10.0.0.2", "2001:db8::7"}) {
		t.Errorf("addresses %q", f.addresses)
	}
	if len(f.others) != 1 || !strings.Contains(f.others[0], `"nginx"`) {
		t.Errorf("others %q", f.others)
	}
	if f.applied == nil || f.applied.SHA != "4f1c2a9b8e7d4f1c2a9b8e7d4f1c2a9b8e7d4f1c" || f.applied.Signer != "init" {
		t.Errorf("applied %+v, bad %v", f.applied, f.appliedBad)
	}
	if !regexp.MustCompile(`(?m)^curl=.+/curl$`).MatchString(string(out)) {
		t.Errorf("no curl line:\n%s", out)
	}
}

// An ssh alias for a box behind NAT: the box holds only a private
// address, and its public one is the alias's HostName.
func TestAliasBehindNAT(t *testing.T) {
	r := newRig(t)
	r.target = "mybox"
	t.Setenv("FAKE_NAME", "mybox")
	t.Setenv("FAKE_ALIAS", "mybox="+boxAddr)
	b := r.state()
	b.Addresses = "172.31.5.6"
	r.setBox(b)
	out, err := r.run(answers, true)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, "$ ssh -G root@mybox") || !strings.Contains(out, "ok  "+host+" → "+boxAddr) {
		t.Errorf("output:\n%s", out)
	}
}

func TestGitEmailOfThePlaceholders(t *testing.T) {
	r := newRig(t)
	global := os.Getenv("GIT_CONFIG_GLOBAL")
	if err := os.WriteFile(global, []byte("[user]\n\temail = alice@example.com\n\tname = Alice\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := r.run(answers+enters, false)
	var refused *Refused
	if !errors.As(err, &refused) || !strings.Contains(err.Error(), "git config user.email in ./motel-boxes is alice@example.com, which names example.com or your-org") {
		t.Fatalf("err %v\n%s", err, out)
	}
	if file, _ := os.ReadFile(filepath.Join(r.dir, checkout, host, "Caddyfile")); bytes.Contains(file, []byte("\tsigner ")) {
		t.Errorf("a signer line was written")
	}
	if r.state().Applied != nil {
		t.Errorf("init ran")
	}
}

// The names are filled before the signer line is written: a git email
// that holds a template's name in a word of its own is left whole.
func TestSignerLineKeepsItsEmail(t *testing.T) {
	r := newRig(t)
	global := os.Getenv("GIT_CONFIG_GLOBAL")
	if err := os.WriteFile(global, []byte("[user]\n\temail = dev@corp-example.com\n\tname = Dev\n"+githubInsteadOf(r.box)), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := r.run(answers+enters, false)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	file, _ := os.ReadFile(filepath.Join(r.dir, checkout, host, "Caddyfile"))
	if !bytes.Contains(file, []byte("\t\tsigner dev@corp-example.com ssh-ed25519 ")) {
		t.Errorf("the signer line is not dev@corp-example.com's:\n%s", file)
	}
}

// The key offered again is the checkout's own, not one git's global
// config names.
func TestKeyDefaultIsTheCheckouts(t *testing.T) {
	r := newRig(t)
	other := filepath.Join(r.home, ".ssh", "other.pub")
	if err := os.WriteFile(other, []byte("ssh-ed25519 AAAA other\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	global := os.Getenv("GIT_CONFIG_GLOBAL")
	good, _ := os.ReadFile(global)
	if err := os.WriteFile(global, append(slices.Clone(good), "\tsigningkey = "+other+"\n"...), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(r.dir, checkout)
	if out, err := exec.Command("git", "init", "-q", "-b", "main", dir).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if err := os.MkdirAll(filepath.Join(dir, templateHost), 0o700); err != nil {
		t.Fatal(err)
	}
	tmpl, _ := fs.ReadFile(box.Files, templateHost+"/Caddyfile")
	if err := os.WriteFile(filepath.Join(dir, templateHost, "Caddyfile"), tmpl, 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := r.run(answers, true)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, "its .pub [~/.ssh/id_ed25519.pub]") {
		t.Errorf("the key offered is not the default:\n%s", out)
	}
}

// git status failing is said as itself, not as edits not committed.
func TestGitStatusFails(t *testing.T) {
	r := newRig(t)
	if out, err := r.run(answers+enters, false); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	r.fail = func(c local.Cmd) bool { return c.Name == "git" && slices.Contains(c.Args, "status") }
	out, err := r.run("\n\n\n\n", false)
	var stopped *Stopped
	if !errors.As(err, &stopped) || !strings.HasPrefix(err.Error(), "git status failed") {
		t.Fatalf("err %v\n%s", err, out)
	}
}

// tree hashes every file under dir, .git included: what a run that
// writes nothing leaves as it was.
func treeOf(t *testing.T, dir string) map[string]string {
	t.Helper()
	got := map[string]string{}
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, _ := os.ReadFile(p)
		got[p] = string(b)
		return nil
	})
	return got
}

// A box that init set up from another checkout may have taken pushes
// since (a push of the commit it runs records nothing): setup leaves it.
func TestBoxRunsAnotherCommit(t *testing.T) {
	r := newRig(t)
	if out, err := r.run(answers+enters, false); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	before := r.state()
	first := r.dir
	for _, dir := range []string{t.TempDir(), filepath.Join(first, checkout)} {
		r.dir = dir
		out, err := r.run(answers+enters, false)
		var refused *Refused
		if !errors.As(err, &refused) || !strings.Contains(err.Error(), "the box runs commit "+before.Applied.SHA[:7]+" ("+host+"/Caddyfile), set up by init, and ./motel-boxes here has no commit: setup does not replace a box's config") {
			t.Fatalf("from %s: err %v\n%s", dir, err, out)
		}
		if _, err := os.Stat(filepath.Join(dir, checkout)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("from %s: ./motel-boxes was written", dir)
		}
	}
	if got := r.state(); got.Applied.SHA != before.Applied.SHA {
		t.Errorf("the box moved to %s", got.Applied.SHA)
	}
}

// Another key answered on a run again, before the commit, is refused:
// the box would list both.
func TestSecondKeyRefused(t *testing.T) {
	r := newRig(t)
	global := os.Getenv("GIT_CONFIG_GLOBAL")
	good, _ := os.ReadFile(global)
	if err := os.WriteFile(global, append(slices.Clone(good), "[gpg \"ssh\"]\n\tprogram = false\n"...), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := r.run(answers+enters, false); err == nil {
		t.Fatal("the commit was made")
	}
	if err := os.WriteFile(global, good, 0o600); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(r.home, ".ssh", "other")
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", other).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	out, err := r.run("\n\n\n~/.ssh/other.pub\n\n", false)
	var refused *Refused
	if !errors.As(err, &refused) || !strings.Contains(err.Error(), "lists alice@alice.dev as a signer already") {
		t.Fatalf("err %v\n%s", err, out)
	}
}

// What ./motel-boxes holds that setup does not go on from.
func TestCheckoutRefused(t *testing.T) {
	for _, tc := range []struct {
		name string
		make func(t *testing.T, dir string)
		say  string
	}{
		{"no box", func(t *testing.T, dir string) {
			_ = os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o600)
		}, "./motel-boxes holds no box"},
		{"two boxes", func(t *testing.T, dir string) {
			for _, b := range []string{"deploy.a.dev", "deploy.b.dev"} {
				_ = os.MkdirAll(filepath.Join(dir, b), 0o700)
				_ = os.WriteFile(filepath.Join(dir, b, "Caddyfile"), []byte("{}\n"), 0o600)
			}
		}, "./motel-boxes holds more than one box"},
		{"another box's", func(t *testing.T, dir string) {
			_ = os.MkdirAll(filepath.Join(dir, "deploy.other.dev"), 0o700)
			_ = os.WriteFile(filepath.Join(dir, "deploy.other.dev", "Caddyfile"), []byte("{}\n"), 0o600)
		}, "./motel-boxes is the repository of deploy.other.dev, not " + host},
		{"a clone of the template", func(t *testing.T, dir string) {
			if _, err := template.Write("box", dir); err != nil {
				t.Fatal(err)
			}
			for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "-A"}, {"-c", "commit.gpgsign=false", "commit", "-qm", "template"}} {
				if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
					t.Fatalf("git %v: %v\n%s", args, err, out)
				}
			}
		}, "./motel-boxes has a commit that still names the template's deploy.example.com"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			dir := filepath.Join(r.dir, checkout)
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			tc.make(t, dir)
			before := treeOf(t, dir)
			out, err := r.run(app+"\n"+host+"\nalice\n\n\n\n", false)
			var refused *Refused
			if !errors.As(err, &refused) || !strings.Contains(err.Error(), tc.say) {
				t.Fatalf("err %v, want %q\n%s", err, tc.say, out)
			}
			if fmt.Sprint(treeOf(t, dir)) != fmt.Sprint(before) {
				t.Errorf("./motel-boxes changed")
			}
		})
	}
}

// A run again with the commit made refuses edits not committed, and
// answers other than those the commit holds.
func TestCommittedCheckout(t *testing.T) {
	r := newRig(t)
	if out, err := r.run(answers+enters, false); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	out, err := r.run("\n\nbob\n\n", false)
	var refused *Refused
	if !errors.As(err, &refused) || !strings.Contains(err.Error(), "./motel-boxes's commit does not hold "+host+"/Caddyfile with the names you gave") {
		t.Errorf("another owner: err %v\n%s", err, out)
	}
	// An edit of the Caddyfile not committed is said as itself.
	caddyfile := filepath.Join(r.dir, checkout, host, "Caddyfile")
	b, _ := os.ReadFile(caddyfile)
	if err := os.WriteFile(caddyfile, bytes.ReplaceAll(b, []byte("alice/motel-boxes"), []byte("alice/motel-boxen")), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err = r.run("\n\n\n\n", false)
	if !errors.As(err, &refused) || !strings.Contains(err.Error(), "./motel-boxes has changes not committed") {
		t.Errorf("a Caddyfile edit: err %v\n%s", err, out)
	}
	if err := os.WriteFile(caddyfile, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.dir, checkout, "README.md"), []byte("edited\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err = r.run("\n\n\n\n", false)
	if !errors.As(err, &refused) || !strings.Contains(err.Error(), "./motel-boxes has changes not committed") {
		t.Errorf("an edit: err %v\n%s", err, out)
	}
}

// --dry-run over a checkout writes nothing in it, git's index included.
func TestDryRunOverACheckout(t *testing.T) {
	r := newRig(t)
	global := os.Getenv("GIT_CONFIG_GLOBAL")
	good, _ := os.ReadFile(global)
	if err := os.WriteFile(global, append(slices.Clone(good), "[gpg \"ssh\"]\n\tprogram = false\n"...), 0o600); err != nil {
		t.Fatal(err)
	}
	// The template written and the repository made, nothing filled.
	r.fail = func(c local.Cmd) bool { return c.Name == "ssh" && slices.Contains(c.Args, "v=0.9.0") }
	if _, err := r.run(answers+"\n", false); err == nil {
		t.Fatal("the install ran")
	}
	r.fail = nil
	dir := filepath.Join(r.dir, checkout)
	if _, err := template.Write("box", dir); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "init", "-q", "-b", "main", dir).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	before := treeOf(t, dir)
	if out, err := r.run(answers, true); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if fmt.Sprint(treeOf(t, dir)) != fmt.Sprint(before) {
		t.Errorf("--dry-run changed ./motel-boxes before its commit")
	}

	// With the commit made, a file touched since leaves the index as
	// it was.
	if err := os.WriteFile(global, good, 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := r.run(answers+enters, false); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(dir, "README.md"), later, later); err != nil {
		t.Fatal(err)
	}
	before = treeOf(t, dir)
	if out, err := r.run("\n\n\n\n", true); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if fmt.Sprint(treeOf(t, dir)) != fmt.Sprint(before) {
		t.Errorf("--dry-run changed ./motel-boxes, its index perhaps")
	}
}

func TestOldGit(t *testing.T) {
	r := newRig(t)
	r.answer = func(c local.Cmd) ([]byte, bool) {
		return []byte("git version 2.33.8\n"), c.Name == "git" && slices.Equal(c.Args, []string{"--version"})
	}
	out, err := r.run(answers, true)
	var refused *Refused
	if !errors.As(err, &refused) || !strings.Contains(err.Error(), "git 2.33.8 cannot sign commits with an ssh key") {
		t.Fatalf("err %v\n%s", err, out)
	}
}

// The box's own addresses count, and a name the target is resolves.
func TestTheBoxsAddresses(t *testing.T) {
	// ssh reaches the box at a second address of its own; the names
	// point at the one it holds.
	r := newRig(t)
	r.target = "198.51.100.1"
	t.Setenv("FAKE_NAME", "198.51.100.1")
	if out, err := r.run(answers, true); err != nil {
		t.Fatalf("held: %v\n%s", err, out)
	}
	// The target is a name in DNS; the box holds only a private address.
	r = newRig(t)
	r.target = "box.alice.dev"
	t.Setenv("FAKE_NAME", "box.alice.dev")
	r.dns["box.alice.dev"] = []string{boxAddr}
	b := r.state()
	b.Addresses = "10.0.0.5"
	r.setBox(b)
	if out, err := r.run(answers, true); err != nil {
		t.Fatalf("named: %v\n%s", err, out)
	}
}

func TestStarterPageWhileMoteldStarts(t *testing.T) {
	r := newRig(t)
	r.starterAfter = 3
	if out, err := r.run(answers+enters, false); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestKeyShown(t *testing.T) {
	r := newRig(t)
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", filepath.Join(r.home, ".ssh", "signing")).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	out, err := r.run(app+"\n\nalice\n~/.ssh/signing.pub\n", true)
	if err != nil || !strings.Contains(out, "$ motel signer add --key ~/.ssh/signing.pub\n") {
		t.Fatalf("err %v\n%s", err, out)
	}
}

// An address the internet cannot reach is not the box's, the one ssh
// reaches included: a tailnet's, for one.
func TestTailnetAddress(t *testing.T) {
	r := newRig(t)
	r.target = "mybox"
	t.Setenv("FAKE_NAME", "mybox")
	t.Setenv("FAKE_ALIAS", "mybox=100.101.2.3")
	b := r.state()
	b.Addresses = boxAddr + " 100.101.2.3"
	r.setBox(b)
	r.dns[host] = []string{"100.101.2.3"}
	out, err := r.run(answers, true)
	var refused *Refused
	if !errors.As(err, &refused) || !strings.Contains(err.Error(), host+" points at 100.101.2.3, which is not this box. At your DNS provider, point it at "+boxAddr+" alone") {
		t.Fatalf("err %v\n%s", err, out)
	}
}

// --dry-run over a box whose moteld is installed but stopped shows the
// install, and fetches no starter page the install would start.
func TestDryRunMoteldStopped(t *testing.T) {
	r := newRig(t)
	b := r.state()
	b.Version = "0.9.0"
	r.setBox(b)
	if out, err := r.run(answers, true); err != nil || !strings.Contains(out, "v=0.9.0 sh -s") {
		t.Fatalf("err %v\n%s", err, out)
	}
}

// The email checked is the one ./motel-boxes will sign under, not that of a
// repository the run starts in.
func TestEmailAsTheCheckoutReadsIt(t *testing.T) {
	r := newRig(t)
	global := os.Getenv("GIT_CONFIG_GLOBAL")
	if err := os.WriteFile(global, []byte("[user]\n\temail = alice@example.com\n\tname = Alice\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q"}, {"config", "user.email", "alice@alice.dev"}} {
		if out, err := exec.Command("git", append([]string{"-C", r.dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	}
	out, err := r.run(answers+enters, false)
	var refused *Refused
	if !errors.As(err, &refused) || !strings.Contains(err.Error(), "user.email in ./motel-boxes is alice@example.com") {
		t.Fatalf("err %v\n%s", err, out)
	}
}

// A run that stopped after the fill, before the directory was named,
// still offers its answers.
func TestDefaultsBeforeTheDirectoryIsNamed(t *testing.T) {
	r := newRig(t)
	dir := filepath.Join(r.dir, checkout)
	if _, err := template.Write("box", dir); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "init", "-q", "-b", "main", dir).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	file := filepath.Join(dir, templateHost, "Caddyfile")
	b, _ := os.ReadFile(file)
	if err := os.WriteFile(file, names{app: app, host: host, owner: "alice"}.fill(b), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := r.run("\n\n\n\n", true)
	if err != nil || !strings.Contains(out, "The app's address ["+app+"]") || !strings.Contains(out, "["+host+"]") {
		t.Fatalf("err %v\n%s", err, out)
	}
}

// A commit made in ./motel-boxes after init is the box's next push, not
// another checkout's.
func TestCommitAfterInit(t *testing.T) {
	r := newRig(t)
	if out, err := r.run(answers+enters, false); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	dir := filepath.Join(r.dir, checkout)
	if err := os.WriteFile(filepath.Join(dir, host, "MOTEL_VERSION"), []byte("0.9.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-qm", "pin"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	}
	out, err := r.run("", false)
	if err != nil || !strings.Contains(out, "follows it: the box is set up, and a push") || !strings.Contains(out, "not setup: git -C motel-boxes push -u origin main.") || !strings.Contains(out, "If its app is not deployed yet, docs/first-deploy.md deploys it by hand: step 3's app files and repositories, then step 4.") {
		t.Fatalf("err %v\n%s", err, out)
	}

	// An interrupt while git says whether it follows is one.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r.ctx = ctx
	r.answer = func(c local.Cmd) ([]byte, bool) {
		if slices.Contains(c.Args, "merge-base") {
			cancel()
			return nil, false
		}
		return nil, false
	}
	if out, err := r.run("", false); !errors.Is(err, context.Canceled) {
		t.Errorf("interrupted: err %v\n%s", err, out)
	}
}

// The deploy host's default stays the directory's while the file has a
// placeholder line; a filled file under the template's directory with
// no app audience offers none of the template's.
func TestHostDefaults(t *testing.T) {
	r := newRig(t)
	dir := filepath.Join(r.dir, checkout)
	if _, err := template.Write("box", dir); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, templateHost, "Caddyfile")
	b, _ := os.ReadFile(file)
	filled := names{app: app, host: host, owner: "alice"}.fill(b)
	noAudience := regexp.MustCompile(`(?m)^\s*audience `+regexp.QuoteMeta(host)+`\n`).ReplaceAll(filled, nil)
	if err := os.WriteFile(file, noAudience, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := (tree{dir: dir, box: templateHost}).defaults; true {
		a, h, _ := got()
		if a != app || h != "" {
			t.Errorf("no audience: defaults %q, %q", a, h)
		}
	}
	if err := os.Rename(filepath.Join(dir, templateHost), filepath.Join(dir, host)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, host, "Caddyfile"), append(filled, "# your-org/x\nx your-org/x\n"...), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, h, _ := (tree{dir: dir, box: host}).defaults(); h != host {
		t.Errorf("a placeholder line: host default %q, want %q", h, host)
	}
}

// failCommit makes the next run's signed commit fail, as a hardware
// key's touch that timed out does; the function undoes it.
func failCommit(t *testing.T) func() {
	t.Helper()
	global := os.Getenv("GIT_CONFIG_GLOBAL")
	good, _ := os.ReadFile(global)
	if err := os.WriteFile(global, append(slices.Clone(good), "[gpg \"ssh\"]\n\tprogram = false\n"...), 0o600); err != nil {
		t.Fatal(err)
	}
	return func() {
		if err := os.WriteFile(global, good, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// The checkout's commit amended after init is not the box's: setup
// leaves the box as it is.
func TestAmendedAfterInit(t *testing.T) {
	r := newRig(t)
	if out, err := r.run(answers+enters, false); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	before := r.state().Applied.SHA
	if out, err := exec.Command("git", "-C", filepath.Join(r.dir, checkout), "commit", "-q", "--amend", "-m", "amended").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	out, err := r.run("\n\n\n\n\n", false)
	var refused *Refused
	if !errors.As(err, &refused) || !strings.Contains(err.Error(), "./motel-boxes here is at "+r.head()[:7]+": setup does not replace a box's config") {
		t.Fatalf("err %v\n%s", err, out)
	}
	if got := r.state().Applied.SHA; got != before {
		t.Errorf("the box moved to %s", got)
	}
}

// A key named in a run that writes is the one listed and signed with.
func TestNamedKeyRun(t *testing.T) {
	r := newRig(t)
	key := filepath.Join(r.home, ".ssh", "signing")
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", key).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	out, err := r.run(app+"\n\nalice\n~/.ssh/signing.pub\n"+enters, false)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	pub, _ := os.ReadFile(key + ".pub")
	file, _ := os.ReadFile(filepath.Join(r.dir, checkout, host, "Caddyfile"))
	if !bytes.Contains(file, []byte(strings.Join(strings.Fields(string(pub))[:2], " "))) {
		t.Errorf("the signer line is not the named key's:\n%s", file)
	}
	if got, _ := exec.Command("git", "-C", filepath.Join(r.dir, checkout), "config", "user.signingkey").Output(); strings.TrimSpace(string(got)) != key {
		t.Errorf("the checkout signs with %q, want %q", got, key)
	}
}

// Another key answered once the commit is made is refused: the commit
// lists the first.
func TestSecondKeyAfterTheCommit(t *testing.T) {
	r := newRig(t)
	if out, err := r.run(answers+enters, false); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", filepath.Join(r.home, ".ssh", "other")).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	out, err := r.run("\n\n\n~/.ssh/other.pub\n", false)
	var refused *Refused
	if !errors.As(err, &refused) || !strings.Contains(err.Error(), "./motel-boxes's commit lists alice@alice.dev as a signer by another key than the one you gave") {
		t.Fatalf("err %v\n%s", err, out)
	}
}

// A run again before the commit leaves a filled file as it is: a name
// that holds the template's own is not filled twice.
func TestRunAgainDoesNotFillTwice(t *testing.T) {
	r := newRig(t)
	const app, host = "myexample.com", "deploy.myexample.com"
	r.dns = map[string][]string{app: {boxAddr}, host: {boxAddr}}
	undo := failCommit(t)
	if _, err := r.run(app+"\n\nalice\n\n\n", false); err == nil {
		t.Fatal("the commit was made")
	}
	undo()
	out, err := r.run("\n\n\n\n\n\n\n\n", false)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if file, _ := os.ReadFile(filepath.Join(r.dir, checkout, host, "Caddyfile")); bytes.Contains(file, []byte("mymy")) {
		t.Errorf("filled twice")
	}
}

// A placeholder the fill does not know is named, and nothing commits.
func TestPlaceholderSetupCannotFill(t *testing.T) {
	r := newRig(t)
	dir := filepath.Join(r.dir, checkout)
	if _, err := template.Write("box", dir); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, templateHost, "Caddyfile")
	b, _ := os.ReadFile(file)
	if err := os.WriteFile(file, append(b, "# a line the template may gain\n(x) {\n\tclaim owner your-org\n}\n"...), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := r.run(answers+enters, false)
	var refused *Refused
	if !errors.As(err, &refused) || !strings.Contains(err.Error(), "still names the template's placeholders on these lines") {
		t.Fatalf("err %v\n%s", err, out)
	}
}

// Other answers than a filled, uncommitted file holds are refused.
func TestOtherNamesBeforeTheCommit(t *testing.T) {
	r := newRig(t)
	undo := failCommit(t)
	if _, err := r.run(answers+enters, false); err == nil {
		t.Fatal("the commit was made")
	}
	undo()
	// bob is an organization alice may make repositories in.
	g := r.github()
	g.Orgs = map[string][]string{"bob": {"alice"}}
	r.setGitHub(g)
	out, err := r.run("\n\nbob\n\n\n", false)
	var refused *Refused
	if !errors.As(err, &refused) || !strings.Contains(err.Error(), "holds other names than you gave") {
		t.Fatalf("err %v\n%s", err, out)
	}
}

// The starter page's sentence under another status is not the page.
func TestStarterPageStatus(t *testing.T) {
	r := newRig(t)
	r.starterStatus = 503
	out, err := r.run(answers+enters, false)
	var refused *Refused
	if !errors.As(err, &refused) || !strings.Contains(err.Error(), "(it answered 503)") {
		t.Fatalf("err %v\n%s", err, out)
	}
}

// A commit id from the box that is not one is never handed to git as
// a revision.
func TestAppliedShaNotACommitID(t *testing.T) {
	r := newRig(t)
	if out, err := r.run(answers+enters, false); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	dir := filepath.Join(r.dir, checkout)
	if err := os.WriteFile(filepath.Join(dir, host, "MOTEL_VERSION"), []byte("0.9.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-qm", "pin"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	}
	b := r.state()
	b.Applied.SHA = "HEAD~1"
	r.setBox(b)
	out, err := r.run("", false)
	var refused *Refused
	if !errors.As(err, &refused) || !strings.Contains(err.Error(), "setup does not replace a box's config") {
		t.Fatalf("err %v\n%s", err, out)
	}
}

// An account an enterprise manages (its name has an underscore) gets no
// GitHub-hosted runner for its own repositories: refused, saying so, and
// a run that answers an organization instead sets the box up.
func TestManagedAccount(t *testing.T) {
	r := newRig(t)
	out, err := r.run(app+"\n\nalice_acme\nacme-corp\n\n"+enters, false)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, "an account an enterprise manages gets no GitHub-hosted runners for its own repositories: answer an organization it can create repositories in") {
		t.Errorf("alice_acme was not refused as a managed account:\n%s", out)
	}
	file, _ := os.ReadFile(filepath.Join(r.dir, checkout, host, "Caddyfile"))
	for _, want := range []string{"claim repository acme-corp/motel-boxes\n", "claim repository acme-corp/motel-example\n"} {
		if !bytes.Contains(file, []byte(want)) {
			t.Errorf("the Caddyfile lacks %q", want)
		}
	}
	if !strings.Contains(out, "gh repo create acme-corp/motel-boxes --private") || r.state().Applied == nil {
		t.Errorf("not set up:\n%s", out)
	}
	if _, _, owner := (tree{dir: filepath.Join(r.dir, checkout), box: host}).defaults(); owner != "acme-corp" {
		t.Errorf("the owner read back is %q, want acme-corp", owner)
	}
}

// The owner offered again is the one a box repository's claim names
// whole, not a prefix of another repository's.
func TestOwnerLineWhole(t *testing.T) {
	for _, tc := range []struct{ line, owner string }{
		{"\t\t\tclaim repository alice/motel-boxes\n", "alice"},
		{"\t\t\tclaim repository alice/motel-boxes-staging\n", ""},
		{"\t\t\tclaim repository alice/motel-boxes.old\n", ""},
		// A managed account's: never offered, as the question refuses it.
		{"\t\t\tclaim repository alice_acme/motel-boxes\n", ""},
	} {
		got := ""
		if m := ownerLine.FindStringSubmatch(tc.line); m != nil {
			got = m[1]
		}
		if got != tc.owner {
			t.Errorf("%q: owner %q, want %q", tc.line, got, tc.owner)
		}
	}
	// holds() reads the box repository's claim whole too.
	tmpl, _ := fs.ReadFile(box.Files, templateHost+"/Caddyfile")
	n := names{app: app, host: host, owner: "alice"}
	staging := strings.ReplaceAll(string(n.fill(tmpl)), "alice/motel-boxes", "alice/motel-boxes-staging")
	if n.holds([]byte(staging)) {
		t.Errorf("a claim of alice/motel-boxes-staging is taken for alice/motel-boxes")
	}
	// The app's claim is read too: another owner's app is not n's.
	other := strings.ReplaceAll(string(n.fill(tmpl)), "alice/motel-example\n", "bob/motel-example\n")
	if other == string(n.fill(tmpl)) || n.holds([]byte(other)) {
		t.Errorf("an app claim of bob/motel-example is taken for alice's")
	}
	if !n.holds(n.fill(tmpl)) {
		t.Errorf("the filled template does not hold its own names")
	}
}

// GitHub's names: letters, digits and single hyphens inside, at most 39;
// an underscore is a managed account's, refused with its reason; the
// template's placeholder in any form refused at the question.
func TestOwnerAnswers(t *testing.T) {
	r := newRig(t)
	stdin := app + "\n\nalice_\n_alice\nyour-org_acme\n-alice\nalice-\na--b\n" + strings.Repeat("a", 40) + "\n" + strings.Repeat("a", 39) + "\n\n"
	out, err := r.run(stdin, true)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if n := strings.Count(out, "an account an enterprise manages"); n != 2 {
		t.Errorf("%d names refused as a managed account's, want 2 (alice_, _alice)", n)
	}
	if n := strings.Count(out, "your-org is the template's own placeholder"); n != 1 {
		t.Errorf("your-org_acme refused %d times as the placeholder, want 1", n)
	}
	if n := strings.Count(out, "a GitHub name is letters"); n != 4 {
		t.Errorf("%d names refused as GitHub's, want 4 (-alice, alice-, a--b, 40 letters)", n)
	}
	if !strings.Contains(out, "gh repo create "+strings.Repeat("a", 39)+"/motel-boxes") {
		t.Errorf("39 letters were not taken:\n%s", out)
	}
}

// An interrupt while the install runs says the box may finish it, and a
// run again over what apt left (moteld installed, not started) carries
// on: the install again, then the rest. A failed install says a ctrl-c
// may have stopped it, as one may reach ssh first, without saying apt
// finishes; an interrupt at the install's Enter, before it, says
// nothing of the kind.
func TestInterruptedInstall(t *testing.T) {
	r := newRig(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r.ctx = ctx
	r.answer = func(c local.Cmd) ([]byte, bool) {
		if c.Name == "ssh" && slices.Contains(c.Args, "v=0.9.0") {
			cancel()
			return nil, false
		}
		return nil, false
	}
	out, err := r.run(answers+"\n", false)
	const mayGoOn = "Stopping here may not stop the install on the box: if apt had started, it finishes there"
	if !errors.Is(err, context.Canceled) || !strings.Contains(out, mayGoOn) || !strings.Contains(out, "Run motel setup root@"+target+" again, in a minute or two once anything else it printed is fixed: it carries on from what it finds.") {
		t.Fatalf("err %v\n%s", err, out)
	}
	if r.state().Version == "" {
		t.Fatalf("the install did not run")
	}

	// What apt and dpkg leave: moteld installed, never enabled.
	b := r.state()
	b.Version, b.Active = "0.9.0", false
	r.setBox(b)
	r.ctx, r.answer = nil, nil
	out, err = r.run(answers+enters, false)
	if err != nil {
		t.Fatalf("again: %v\n%s", err, out)
	}
	if b := r.state(); !b.Active || b.Applied == nil {
		t.Errorf("again: box %+v", b)
	}
	if !strings.Contains(out, "v=0.9.0 sh -s <<'EOF'") {
		t.Errorf("again: the install did not run again:\n%s", out)
	}

	r = newRig(t)
	b = r.state()
	b.FailInstall = true
	r.setBox(b)
	out, err = r.run(answers+enters, false)
	var stopped *Stopped
	if !errors.As(err, &stopped) || err.Error() != "the install stopped: what it printed above says why. If a ctrl-c stopped it, an apt that had started may finish on the box. Run motel setup root@"+target+" again once that is fixed, or in a minute or two after a ctrl-c: it carries on from what it finds" {
		t.Errorf("a failed install: err %v\n%s", err, out)
	}

	r = newRig(t)
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	r.ctx = ctx
	block := make(chan struct{})
	defer close(block)
	r.stdin = &cancelAtEnd{cancel: cancel, block: block}
	out, err = r.run(answers, false)
	if !errors.Is(err, context.Canceled) || strings.Contains(out, mayGoOn) || r.state().Version != "" || !strings.Contains(out, "Enter runs it") {
		t.Errorf("an interrupt at the install's Enter: err %v\n%s", err, out)
	}
}

// cancelAtEnd is the operator's input running out and a ctrl-c while
// setup waits for more: its context ends, and the read never returns.
type cancelAtEnd struct {
	cancel context.CancelFunc
	block  chan struct{}
}

func (c *cancelAtEnd) Read([]byte) (int, error) {
	c.cancel()
	<-c.block
	return 0, io.EOF
}
