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
	"github.com/smallhoursorg/motel/examples/box"
)

// The tests run setup against a fake box: a program named ssh, first on
// PATH, which is this test binary run again (TestMain), keeping the
// box's state in a JSON file. git, sh and ssh-keygen are the real ones,
// in temporary directories; DNS and the starter page are the test's.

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
}

type sshCall struct {
	Args  []string `json:"args"`
	Stdin string   `json:"stdin"`
}

func fakeSSH(args []string) int {
	dir := os.Getenv("FAKE_BOX")
	in, _ := io.ReadAll(os.Stdin)
	logf, err := os.OpenFile(filepath.Join(dir, "log.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		fmt.Fprintln(os.Stderr, "fake ssh:", err)
		return 255
	}
	line, _ := json.Marshal(sshCall{Args: args, Stdin: string(in)})
	_, _ = logf.Write(append(line, '\n'))
	_ = logf.Close()
	if len(args) == 1 && args[0] == "-V" {
		fmt.Fprintln(os.Stderr, "OpenSSH_9.9p1, fake")
		return 0
	}
	if len(args) < 2 || args[0] != "root@"+os.Getenv("FAKE_TARGET") {
		fmt.Fprintf(os.Stderr, "ssh: Could not resolve hostname %v\n", args)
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
			fmt.Fprintln(os.Stderr, "fake ssh: not the preflight")
			return 1
		}
		status := ""
		if b.Version != "" {
			status = "ii " + b.Version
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
		fmt.Printf("uid=0\nos=%s\nsystemd=%s\narch=%s\nvirt=%s\ncurl=/usr/bin/curl\nmoteld=%s\nactive=%s\naddresses=%s\n", b.OS, b.Systemd, b.Arch, b.Virt, status, active, b.Addresses)
		for _, l := range b.Listen {
			fmt.Printf("listen=%s\n", l)
		}
		fmt.Printf("applied=%s\n", ap)
		return 0
	case strings.HasPrefix(remote, "v=") && strings.HasSuffix(remote, " sh -s"):
		if string(in) != install {
			fmt.Fprintln(os.Stderr, "fake ssh: not the install block")
			return 1
		}
		if b.FailInstall {
			fmt.Fprintln(os.Stderr, "E: Unable to locate package")
			return 100
		}
		fmt.Println("Setting up moteld ...")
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
				fmt.Fprintln(os.Stderr, "tar:", err)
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
			fmt.Fprintln(os.Stderr, "init: no Caddyfile here")
			return 1
		}
		if b.FailInit {
			fmt.Fprintln(os.Stderr, "init: the reload failed")
			return 1
		}
		b.Applied = &applied{SHA: sha, Path: host + "/Caddyfile", Signer: "init"}
		save()
		fmt.Printf("init: box_webhook on %s\ninit: installed /etc/motel/Caddyfile\n", host)
		return 0
	}
	fmt.Fprintf(os.Stderr, "fake ssh: no such command here: %q\n", remote)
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
	r := &rig{t: t, dir: t.TempDir(), home: t.TempDir(), box: t.TempDir()}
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
	if err := os.WriteFile(global, []byte("[user]\n\temail = alice@alice.dev\n\tname = Alice\n"), 0o600); err != nil {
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
		Target: "root@" + target, DryRun: dryRun, Version: "v0.9.0",
		Dir: r.dir, Home: r.home, Run: r,
		Stdin: strings.NewReader(stdin), Stdout: &out, Stderr: &errOut,
		LookupHost: func(_ context.Context, h string) ([]string, error) {
			if a, ok := r.dns[h]; ok {
				return a, nil
			}
			return nil, errors.New("no such host")
		},
		HTTP: &http.Client{Transport: roundTrip(func(q *http.Request) (*http.Response, error) {
			b := r.state()
			body := "moteld is running. To serve your apps: moteld init from your box's repository, or edit /etc/motel/Caddyfile."
			switch {
			case r.refused:
				return nil, errors.New("connection refused")
			case b.Version == "" || !b.Active:
				return nil, errors.New("connection refused")
			case b.Applied != nil || !r.starterOK():
				body = "a site of its own"
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Request: q}, nil
		})},
		Sleep: func(context.Context, time.Duration) error { return nil },
	}
	err := s.Do(context.Background())
	return out.String() + errOut.String(), err
}

func (r *rig) starterOK() bool { return !r.starter }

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
		case c.Name == "ssh" && len(c.Args) == 1:
			want = "ssh " + c.Args[0]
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
	out, err := r.run(answers+"\n\n", false)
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
		"claim repository alice/boxes",
		"claim workflow_ref alice/boxes/.github/workflows/apply.yml@refs/heads/main",
		"artifact_allowlist api.github.com/repos/alice/",
		"audience " + host,
		"claim repository alice/example",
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
	if _, err := os.Stat(filepath.Join(r.dir, checkout, templateHost)); err == nil {
		t.Errorf("%s/ is still there beside %s/", templateHost, host)
	}
	r.ranAsShown(out)
	var remote []string
	for _, c := range r.sshLog() {
		remote = append(remote, strings.Join(c.Args, " "))
	}
	want := []string{"-V", "root@" + target + " sh -s", "root@" + target + " v=0.9.0 sh -s", "root@" + target + " tar -xf -", "root@" + target + " cd " + host + " && moteld init " + head}
	if !slices.Equal(remote, want) {
		t.Errorf("ssh ran\n%q\nwant\n%q", remote, want)
	}
	for _, s := range []string{"Enter runs it", "init: installed /etc/motel/Caddyfile", "gh repo create alice/boxes --private --source . --remote origin"} {
		if !strings.Contains(out, s) {
			t.Errorf("output lacks %q:\n%s", s, out)
		}
	}
	if got := strings.Count(out, "Enter runs it"); got != 2 {
		t.Errorf("asked for Enter %d times, want 2 (install, init)", got)
	}

	// A run again finds it all done: the names come back from ./boxes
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
		"./boxes has its first commit",
		"the box runs " + head[:7] + ", this checkout's commit, from init",
	} {
		if !strings.Contains(out, s) {
			t.Errorf("again: output lacks %q:\n%s", s, out)
		}
	}
	if strings.Contains(out, "Enter runs it") {
		t.Errorf("again: asked for Enter:\n%s", out)
	}
	if log := r.sshLog(); len(log) != 2 {
		t.Errorf("again: ssh ran %d times, want 2 (-V, the read): %+v", len(log), log)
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
		t.Errorf("./boxes was written: %v", err)
	}
	if got := r.state(); fmt.Sprint(got) != fmt.Sprint(before) {
		t.Errorf("the box changed: %+v", got)
	}
	for _, c := range r.calls {
		if c.Name == "sh" || c.Name == "ssh" && len(c.Args) > 1 && string(c.Stdin) != preflight {
			t.Errorf("ran %s %q", c.Name, c.Args)
		}
	}
	if n := strings.Count(out, "(--dry-run: not run)"); n != 6 {
		t.Errorf("%d commands marked not run, want 6 (install, template, signer, mv, commit, init):\n%s", n, out)
	}
	for _, s := range []string{"v=0.9.0 sh -s <<'EOF'", "motel template box boxes", "motel signer add", "mv deploy.example.com $host", "moteld init $(git rev-parse HEAD)"} {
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
		{"another box", host + " points at 198.51.100.9, which is not this box", []string{"198.51.100.9"}},
		{"a stale AAAA", host + " points at 2001:db8::99, which is not this box", []string{boxAddr, "2001:db8::99"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			if tc.dns == nil {
				delete(r.dns, host)
			} else {
				r.dns[host] = tc.dns
			}
			before := r.state()
			out, err := r.run(answers+"\n\n", false)
			var refused *Refused
			if !errors.As(err, &refused) || !strings.Contains(err.Error(), tc.say) || !strings.HasSuffix(err.Error(), "This run changed nothing") {
				t.Fatalf("err %v, want a refusal saying %q\n%s", err, tc.say, out)
			}
			if got := r.state(); fmt.Sprint(got) != fmt.Sprint(before) {
				t.Errorf("the box changed: %+v", got)
			}
			if _, err := os.Stat(filepath.Join(r.dir, checkout)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("./boxes was written")
			}
			if log := r.sshLog(); len(log) != 2 {
				t.Errorf("ssh ran %d times, want 2 (-V, the read): %+v", len(log), log)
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
	out, err := r.run(answers+"\n\n", false)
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
	// Every name comes back from ./boxes; Enter for init alone.
	out, err = r.run("\n\n\n\n\n", false)
	if err != nil {
		t.Fatalf("again: %v\n%s", err, out)
	}
	head := r.head()
	if b := r.state(); b.Applied == nil || b.Applied.SHA != head {
		t.Errorf("again: box %+v, want init at %s", b.Applied, head)
	}
	if got := strings.Count(out, "Enter runs it"); got != 1 {
		t.Errorf("again: asked for Enter %d times, want 1 (init)", got)
	}
	for _, s := range []string{"moteld 0.9.0 is installed and running", "already lists this key"} {
		if !strings.Contains(out, s) {
			t.Errorf("again: output lacks %q:\n%s", s, out)
		}
	}
	if strings.Contains(out, "motel template box") || strings.Contains(out, "git init") || strings.Contains(out, "mv deploy.example.com") {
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
	out, err := r.run(answers+"\n\n", false)
	var stopped *Stopped
	if !errors.As(err, &stopped) || !strings.Contains(err.Error(), "init did not finish") {
		t.Fatalf("err %v\n%s", err, out)
	}
	b = r.state()
	b.FailInit = false
	r.setBox(b)
	out, err = r.run("\n\n\n\n\n", false)
	if err != nil {
		t.Fatalf("again: %v\n%s", err, out)
	}
	if b := r.state(); b.Applied == nil || b.Applied.SHA != r.head() {
		t.Errorf("again: box %+v", b.Applied)
	}
}

func TestStopAtEnter(t *testing.T) {
	for _, tc := range []struct {
		name, stdin, say string
		installed        bool
	}{
		{"n at the install", answers + "n\n", "stopped before installing moteld, at your answer", false},
		{"no input at the install", answers, "stopped before installing moteld: the input ended", false},
		{"n at init", answers + "\nn\n", "stopped before moteld init, at your answer", true},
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
				t.Errorf("./boxes written: %v, want %v", statErr == nil, tc.installed)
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
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			b := r.state()
			tc.edit(&b)
			r.setBox(b)
			out, err := r.run(answers+"\n\n", false)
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
	if err != nil || !strings.Contains(out, "is set up already: it runs commit 4f1c2a9, which a signed push sent") {
		t.Fatalf("err %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(r.dir, checkout)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("./boxes was written")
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
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			r.starter, r.refused = true, tc.refused
			out, err := r.run(answers+"\n\n", false)
			var refused *Refused
			if !errors.As(err, &refused) || !strings.Contains(err.Error(), tc.say) {
				t.Fatalf("err %v, want %q\n%s", err, tc.say, out)
			}
			if _, err := os.Stat(filepath.Join(r.dir, checkout)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("./boxes was written")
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
	stdin := "example.com\nShop_Alice\n" + app + "\n" + app + "\n\nyour-org\nal ice\nalice\n~/.ssh/none.pub\n~/.ssh/id_ed25519\n\n"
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
	stub("systemd-detect-virt", "echo none; exit 1")
	stub("dpkg-query", `printf '%s' 'ii 0.9.0~rc1'`)
	stub("hostname", "echo '203.0.113.7 10.0.0.2 2001:db8::7 '")
	stub("ss", `printf 'LISTEN 0 4096 *:443 *:* users:(("moteld",pid=812,fd=9))\nLISTEN 0 511 0.0.0.0:80 0.0.0.0:* users:(("nginx",pid=700,fd=6))\n'`)
	stub("curl", "true")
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
	if f.applied != nil || f.appliedBad {
		t.Errorf("applied %+v, bad %v, on a box with no applied.json", f.applied, f.appliedBad)
	}
	if !regexp.MustCompile(`(?m)^curl=.+/curl$`).MatchString(string(out)) {
		t.Errorf("no curl line:\n%s", out)
	}
}
