package signers

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/smallhoursorg/motel/client/internal/local"
)

func TestInsert(t *testing.T) {
	const line = "signer bob ssh-ed25519 AAAA"
	for _, c := range []struct{ name, in, want string }{
		{"the marker's indent", "x {\n\tbox {\n\t\t# signers\n\t}\n}\n", "x {\n\tbox {\n\t\t# signers\n\t\t" + line + "\n\t}\n}\n"},
		{"spaces and a tab", "x {\n  \t# signers  \n}\n", "x {\n  \t# signers  \n  \t" + line + "\n}\n"},
		{"the first marker only", "# signers\n# signers\n", "# signers\n" + line + "\n# signers\n"},
		{"a CRLF file", "x {\r\n\t# signers\r\n}\r\n", "x {\r\n\t# signers\r\n\t" + line + "\n}\r\n"},
		{"no newline at the end", "x {\n\t# signers\n}", "x {\n\t# signers\n\t" + line + "\n}\n"},
		{"the marker last, no newline", "\t# signers", "\t# signers\n\t" + line + "\n"},
		{"not a marker", "\t# signers here\n\tsigner a b c # signers\n", "\t# signers here\n\tsigner a b c # signers\n"},
	} {
		if got := string(insert([]byte(c.in), line)); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
}

func TestListedAs(t *testing.T) {
	f := []byte("\t\tsigner alice ssh-ed25519 KEY1\n  signer\tbob ssh-ed25519 KEY2 \n\tsigner carol ssh-ed25519 KEY3\r\n#signer dan ssh-ed25519 KEY4\n")
	for key, want := range map[string]string{"KEY1": "alice", "KEY2": "bob", "KEY3": "", "KEY3\r": "carol", "KEY4": ""} {
		got, ok := listedAs(f, key)
		if got != want || ok != (want != "") {
			t.Errorf("listedAs(%q) = %q, %v; want %q", key, got, ok, want)
		}
	}
	if !hasSigner(f) || hasSigner([]byte("\t# signers\n\tsigners x\n")) {
		t.Error("hasSigner")
	}
}

func TestPrincipal(t *testing.T) {
	for _, p := range []string{"alice@example.com", "a.b_c+d-e", strings.Repeat("a", MaxPrincipal)} {
		if !ValidPrincipal(p) {
			t.Errorf("%q refused", p)
		}
	}
	for _, p := range []string{"", "alice smith", "a*b", "a,b", "\"a\"", "é", strings.Repeat("a", MaxPrincipal+1)} {
		if ValidPrincipal(p) {
			t.Errorf("%q taken", p)
		}
	}
}

// repo is a box repository made here with real git, its bin/secrets a
// stand-in that writes each call to log, and fails the subcommand named
// by fail.
type repo struct {
	t              *testing.T
	top, home, log string
}

func newRepo(t *testing.T, fail string) *repo {
	t.Helper()
	for _, p := range []string{"git", "ssh-keygen"} {
		if _, err := exec.LookPath(p); err != nil {
			t.Skipf("SKIPPED — NOT TESTED HERE: %s is not installed (the dev container has it)", p)
		}
	}
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	root, err := filepath.EvalSymlinks(t.TempDir())
	// No repository around the test's own directory is found.
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(root))
	if err != nil {
		t.Fatal(err)
	}
	r := &repo{t: t, top: filepath.Join(root, "repo"), home: filepath.Join(root, "home"), log: filepath.Join(root, "secrets.log")}
	r.write("deploy.example.com/Caddyfile", "deploy.example.com {\n\tbox {\n\t\t# signers\n\t}\n}\n", 0o644)
	r.write("bin/secrets", "#!/bin/sh\necho \"$*\" >>'"+r.log+"'\n[ \"$1\" != '"+fail+"' ] || { echo \"signer: $1 says no\" >&2; exit 1; }\n[ \"$1\" != add-reader ] || echo 'signer: a reader now'\n", 0o755)
	if err := os.MkdirAll(filepath.Join(r.home, ".ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	r.git("init", "-q")
	r.git("config", "user.email", "alice@example.com")
	r.git("add", "-A")
	r.git("-c", "user.name=t", "commit", "-q", "-m", "template")
	return r
}

func (r *repo) write(rel, body string, mode os.FileMode) {
	r.t.Helper()
	p := filepath.Join(r.top, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), mode); err != nil {
		r.t.Fatal(err)
	}
}

// caddyfile is the box's Caddyfile as it stands.
func (r *repo) caddyfile() string {
	r.t.Helper()
	b, err := os.ReadFile(filepath.Join(r.top, "deploy.example.com/Caddyfile"))
	if err != nil {
		r.t.Fatal(err)
	}
	return string(b)
}

func (r *repo) git(args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = r.top
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *repo) config(key string) string {
	cmd := exec.Command("git", "config", "--get", key)
	cmd.Dir = r.top
	out, _ := cmd.Output()
	return strings.TrimSpace(string(out))
}

// key makes an ed25519 key in home/.ssh and returns its .pub's path
// and base64.
func (r *repo) key(name string) (string, string) {
	r.t.Helper()
	priv := filepath.Join(r.home, ".ssh", name)
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", name, "-f", priv).CombinedOutput(); err != nil {
		r.t.Fatalf("ssh-keygen: %v\n%s", err, out)
	}
	b, err := os.ReadFile(priv + ".pub")
	if err != nil {
		r.t.Fatal(err)
	}
	return priv + ".pub", strings.Fields(string(b))[1]
}

func (r *repo) add(dir, key, principal string) (string, string, error) {
	var out, errOut bytes.Buffer
	err := Add{Key: key, Principal: principal, Dir: dir, Home: r.home, Run: local.Exec{}, Stdout: &out, Stderr: &errOut}.Do(context.Background())
	return out.String(), errOut.String(), err
}

func (r *repo) calls() string {
	b, _ := os.ReadFile(r.log)
	return string(b)
}

// From a box's directory, with a key named relative to it: the line
// under the marker, staged; bin/secrets asked to guard, then to add the
// reader; the checkout signing with the private file, by its full path.
func TestAddFromASubdirectory(t *testing.T) {
	r := newRepo(t, "")
	pub, b64 := r.key("id_bob")
	dir := filepath.Join(r.top, "deploy.example.com")
	rel, err := filepath.Rel(dir, pub)
	if err != nil {
		t.Fatal(err)
	}
	out, _, err := r.add(dir, rel, "bob")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	want := "deploy.example.com {\n\tbox {\n\t\t# signers\n\t\tsigner bob ssh-ed25519 " + b64 + "\n\t}\n}\n"
	if got := r.caddyfile(); got != want {
		t.Errorf("Caddyfile:\n%s\nwant:\n%s", got, want)
	}
	if got := r.git("diff", "--cached", "--name-only"); got != "deploy.example.com/Caddyfile" {
		t.Errorf("staged: %q", got)
	}
	if got, want := r.calls(), "guard-readers\nadd-reader bob ssh-ed25519 "+b64+" file\n"; got != want {
		t.Errorf("bin/secrets was asked:\n%s\nwant:\n%s", got, want)
	}
	for k, v := range map[string]string{"gpg.format": "ssh", "user.signingkey": strings.TrimSuffix(pub, ".pub"), "commit.gpgsign": "true"} {
		if got := r.config(k); got != v {
			t.Errorf("git config %s = %q, want %q", k, got, v)
		}
	}
	for _, s := range []string{"signer: added bob (ssh-ed25519) to deploy.example.com/Caddyfile\n", "signer: a reader now\n", "signer: commits from this checkout are signed with " + strings.TrimSuffix(pub, ".pub") + "\n"} {
		if !strings.Contains(out, s) {
			t.Errorf("no %q in:\n%s", s, out)
		}
	}
	if strings.Contains(out, "already runs") {
		t.Errorf("the first signer told to hand the branch to one:\n%s", out)
	}
}

// The default key and principal: ~/.ssh/id_ed25519.pub, git's
// user.email. A second key joins a box that lists one already, which
// runs: the commit that adds it is unsigned and handed to a signer. An
// agent's key (no private file beside the .pub) signs as its .pub.
func TestAddDefaultsAndASecondSigner(t *testing.T) {
	r := newRepo(t, "")
	_, alice := r.key("id_ed25519")
	if out, _, err := r.add(r.top, "", ""); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(r.caddyfile(), "\t\tsigner alice@example.com ssh-ed25519 "+alice+"\n") {
		t.Fatalf("defaults:\n%s", r.caddyfile())
	}
	r.git("-c", "commit.gpgsign=false", "-c", "user.name=t", "commit", "-q", "-m", "alice")
	pub, bob := r.key("bob")
	if err := os.Remove(strings.TrimSuffix(pub, ".pub")); err != nil {
		t.Fatal(err)
	}
	out, _, err := r.add(r.top, "~/.ssh/bob.pub", "bob")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, "commit what this staged with git commit --no-gpg-sign and hand the branch to one") {
		t.Errorf("no hand-off said:\n%s", out)
	}
	if !strings.HasSuffix(r.calls(), "add-reader bob ssh-ed25519 "+bob+" agent\n") {
		t.Errorf("bin/secrets was asked:\n%s", r.calls())
	}
	if got := r.config("user.signingkey"); got != pub {
		t.Errorf("user.signingkey = %q, want the .pub %q", got, pub)
	}
	// Again: the box lists the key, and is left as it is.
	before := r.caddyfile()
	out, _, err = r.add(r.top, pub, "robert")
	if err != nil || !strings.Contains(out, "signer: deploy.example.com/Caddyfile already lists this key, as bob\n") || r.caddyfile() != before {
		t.Errorf("again: %v\n%s", err, out)
	}
}

// What bin/secrets refuses before the Caddyfiles are written stops
// everything: nothing written, nothing configured, a Refusal.
func TestAddGuardRefused(t *testing.T) {
	r := newRepo(t, "guard-readers")
	pub, _ := r.key("bob")
	before := r.caddyfile()
	out, errOut, err := r.add(r.top, pub, "bob")
	var refused *Refusal
	if !errors.As(err, &refused) || !strings.Contains(err.Error(), "bin/secrets guard-readers stopped, saying why above; nothing is written") {
		t.Fatalf("err = %v, want a refusal\n%s", err, out)
	}
	if !strings.Contains(errOut, "signer: guard-readers says no") {
		t.Errorf("bin/secrets' words not passed on: %q", errOut)
	}
	if r.caddyfile() != before || r.config("gpg.format") != "" {
		t.Error("a refusal wrote")
	}
}

// A failure after the Caddyfiles are written is no refusal, and leaves
// the checkout's signing unset.
func TestAddReaderFailed(t *testing.T) {
	r := newRepo(t, "add-reader")
	pub, b64 := r.key("bob")
	_, _, err := r.add(r.top, pub, "bob")
	var refused *Refusal
	if err == nil || errors.As(err, &refused) || !strings.Contains(err.Error(), "the signer lines are written, but this checkout does not sign with the key yet") {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(r.caddyfile(), b64) || r.config("gpg.format") != "" {
		t.Error("want the line written and no git config")
	}
	// Again, the boxes listing the key: no line is said to be written.
	_, _, err = r.add(r.top, pub, "bob")
	if err == nil || !strings.HasPrefix(err.Error(), "the boxes list the key, but this checkout does not sign with the key yet") {
		t.Errorf("again: err = %v", err)
	}
}

// git's own reason for a failed write reaches the person: here a lock
// left by another git.
func TestAddGitSaysWhy(t *testing.T) {
	r := newRepo(t, "")
	pub, _ := r.key("bob")
	if err := os.WriteFile(filepath.Join(r.top, ".git", "index.lock"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	_, errOut, err := r.add(r.top, pub, "bob")
	if err == nil || !strings.Contains(errOut, "index.lock") {
		t.Errorf("err = %v, stderr %q: want git's words on the lock", err, errOut)
	}
}

// A bin/secrets that is there but cannot start is said as such, not as
// missing.
func TestAddSecretsCannotStart(t *testing.T) {
	r := newRepo(t, "")
	r.write("bin/secrets", "#!/nonexistent/sh\n", 0o755)
	pub, _ := r.key("bob")
	_, _, err := r.add(r.top, pub, "bob")
	if err == nil || strings.Contains(err.Error(), "has no bin/secrets") || !strings.Contains(err.Error(), "bin/secrets guard-readers: ") {
		t.Errorf("err = %v", err)
	}
}

// cancelAt cancels the run's context when git is asked with at among
// its arguments, as ctrl-c does.
type cancelAt struct {
	local.Exec
	at     string
	cancel func()
}

func (c cancelAt) Output(ctx context.Context, cmd local.Cmd) ([]byte, error) {
	if cmd.Name == "git" && slices.Contains(cmd.Args, c.at) {
		c.cancel()
	}
	return c.Exec.Output(ctx, cmd)
}

// An interrupt while a box is looked at stops before its line is
// written: the git that failed with it is no edit.
func TestAddInterrupted(t *testing.T) {
	r := newRepo(t, "")
	pub, _ := r.key("bob")
	before := r.caddyfile()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var out bytes.Buffer
	err := Add{Key: pub, Principal: "bob", Dir: r.top, Home: r.home, Run: cancelAt{at: "--error-unmatch", cancel: cancel}, Stdout: &out, Stderr: &out}.Do(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want the interrupt\n%s", err, out.String())
	}
	if r.caddyfile() != before || r.config("gpg.format") != "" || strings.Contains(out.String(), "has other edits") {
		t.Errorf("an interrupted run went on:\n%s", out.String())
	}
	// Interrupted at the staging: the line is written, and said unstaged.
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	out.Reset()
	err = Add{Key: pub, Principal: "bob", Dir: r.top, Home: r.home, Run: cancelAt{at: "add", cancel: cancel}, Stdout: &out, Stderr: &out}.Do(ctx)
	if !errors.Is(err, context.Canceled) || !strings.Contains(out.String(), "signer: deploy.example.com/Caddyfile is not staged: git add it\n") {
		t.Errorf("interrupted at the staging: %v\n%s", err, out.String())
	}
}

// Every box git lists deleted here: none to list the key in, refused.
func TestAddOnlyDeletedBoxes(t *testing.T) {
	r := newRepo(t, "")
	pub, _ := r.key("bob")
	if err := os.RemoveAll(filepath.Join(r.top, "deploy.example.com")); err != nil {
		t.Fatal(err)
	}
	_, _, err := r.add(r.top, pub, "bob")
	var refused *Refusal
	if !errors.As(err, &refused) || !strings.Contains(err.Error(), "no box here") || r.config("commit.gpgsign") != "" {
		t.Errorf("err = %v, signing %q", err, r.config("commit.gpgsign"))
	}
}

// The boxes are each <host>/Caddyfile git lists at the top, tracked or
// not ignored, and here: a new box gains the line unstaged, and nothing
// else is staged.
func TestAddWhichBoxes(t *testing.T) {
	r := newRepo(t, "")
	for _, f := range []string{"gone.example.com/Caddyfile", "ignored.example.com/Caddyfile"} {
		r.write(f, "x {\n\t# signers\n}\n", 0o644)
	}
	r.write(".gitignore", "ignored.example.com/\n", 0o644)
	r.git("add", "gone.example.com/Caddyfile", ".gitignore")
	r.git("-c", "user.name=t", "commit", "-q", "-m", "more")
	if err := os.RemoveAll(filepath.Join(r.top, "gone.example.com")); err != nil {
		t.Fatal(err)
	}
	nested := "x {\n\t# signers\n}\n"
	r.write("new.example.com/Caddyfile", nested, 0o644)
	r.write("a/b/Caddyfile", nested, 0o644)
	r.write("notes.txt", "mine\n", 0o644)
	pub, b64 := r.key("bob")
	out, _, err := r.add(r.top, pub, "bob")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	line := "signer bob ssh-ed25519 " + b64
	for f, want := range map[string]bool{"deploy.example.com/Caddyfile": true, "new.example.com/Caddyfile": true, "ignored.example.com/Caddyfile": false, "a/b/Caddyfile": false} {
		b, err := os.ReadFile(filepath.Join(r.top, f))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), line) != want {
			t.Errorf("%s: the line there is %v, want %v", f, !want, want)
		}
	}
	if _, err := os.Stat(filepath.Join(r.top, "gone.example.com")); err == nil {
		t.Error("a deleted box was written again")
	}
	if got := r.git("diff", "--cached", "--name-only"); got != "deploy.example.com/Caddyfile" {
		t.Errorf("staged: %q, want the committed box alone", got)
	}
	if !strings.Contains(out, "signer: new.example.com/Caddyfile has other edits, or is not committed yet, so it is not staged") {
		t.Errorf("the new box not said unstaged:\n%s", out)
	}
}

// endAt runs sh -c script in place of the git asked with at among its
// arguments: a git ended by a signal, or by an exit of its own.
type endAt struct {
	local.Exec
	at, script string
	// also, when set, must be among the arguments too.
	also string
}

func (e endAt) Output(ctx context.Context, cmd local.Cmd) ([]byte, error) {
	if cmd.Name == e.name() && slices.Contains(cmd.Args, e.at) && (e.also == "" || slices.Contains(cmd.Args, e.also)) {
		cmd = local.Cmd{Name: "sh", Args: []string{"-c", e.script}, Dir: cmd.Dir, Stderr: cmd.Stderr}
	}
	return e.Exec.Output(ctx, cmd)
}

// name is the program endAt stands in for: ssh-keygen when at is its
// -l, else git.
func (e endAt) name() string {
	if e.at == "-l" {
		return "ssh-keygen"
	}
	return "git"
}

// A ctrl-c reaches git as well as the client, and git may end before the
// client's context does: a git ended by a signal is an interrupt, never
// an edit, and nothing more is written. A git that fails otherwise says
// nothing of the file either, and stops the run.
func TestAddGitEnded(t *testing.T) {
	for _, c := range []struct {
		name, at, script           string
		interrupt, staged, refused bool
	}{
		{name: "killed at the first look", at: "--error-unmatch", script: "kill -INT $$", interrupt: true},
		{name: "killed at the listing", at: "--others", script: "kill -TERM $$", interrupt: true},
		{name: "killed at the diff", at: "--quiet", script: "kill -TERM $$", interrupt: true},
		{name: "failed at the first look", at: "--error-unmatch", script: "echo 'fatal: index file corrupt' >&2; exit 128", refused: true},
		{name: "hung up at the diff", at: "--quiet", script: "kill -HUP $$", interrupt: true},
		{name: "killed by another signal", at: "--quiet", script: "kill -KILL $$", refused: true},
		{name: "killed by another signal at the staging", at: "add", script: "kill -KILL $$", staged: true},
		{name: "killed at the staging", at: "add", script: "kill -INT $$", interrupt: true, staged: true},
		{name: "killed at the config", at: "commit.gpgsign", script: "kill -INT $$", interrupt: true, staged: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRepo(t, "")
			pub, _ := r.key("bob")
			before := r.caddyfile()
			var out bytes.Buffer
			err := Add{Key: pub, Principal: "bob", Dir: r.top, Home: r.home, Run: endAt{at: c.at, script: c.script}, Stdout: &out, Stderr: &out}.Do(context.Background())
			var refused *Refusal
			if err == nil || errors.As(err, &refused) != c.refused || errors.Is(err, context.Canceled) != c.interrupt {
				t.Fatalf("err = %v, want an interrupt %v\n%s", err, c.interrupt, out.String())
			}
			if c.refused && c.at == "--error-unmatch" && !strings.Contains(err.Error(), "git ls-files: exit status 128: fatal: index file corrupt; nothing is written") {
				t.Errorf("git's words not passed on: %v", err)
			}
			if strings.Contains(out.String(), "has other edits") {
				t.Errorf("an end of git taken for an edit:\n%s", out.String())
			}
			if (r.caddyfile() != before) != c.staged {
				t.Errorf("the Caddyfile written: %v, want %v", r.caddyfile() != before, c.staged)
			}
			if r.config("commit.gpgsign") != "" {
				t.Error("signing set up")
			}
		})
	}
}

// A program killed by a signal that is no interrupt is said as killed,
// by that signal, never read as its own answer: not "not in a git
// repository", not a key ssh-keygen cannot read, not bin/secrets'
// words, which it never wrote.
func TestAddKilledSaysSo(t *testing.T) {
	for _, c := range []struct {
		name, at, secrets, want string
		refused                 bool
	}{
		{name: "git rev-parse", at: "--show-toplevel", want: "git rev-parse was killed by signal 9 (killed)", refused: true},
		{name: "ssh-keygen", at: "-l", want: "ssh-keygen was killed by signal 11 (segmentation fault)", refused: true},
		{name: "guard-readers", secrets: "guard-readers", want: "bin/secrets guard-readers was killed by signal 13 (broken pipe); nothing is written", refused: true},
		{name: "add-reader", secrets: "add-reader", want: "bin/secrets add-reader was killed by signal 13 (broken pipe)"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRepo(t, "")
			if c.secrets != "" {
				r.write("bin/secrets", "#!/bin/sh\n[ \"$1\" != "+c.secrets+" ] || kill -PIPE $$\n", 0o755)
			}
			pub, _ := r.key("bob")
			run := local.Runner(local.Exec{})
			if c.at != "" {
				sig := "KILL"
				if c.at == "-l" {
					sig = "SEGV"
				}
				run = endAt{at: c.at, script: "kill -" + sig + " $$"}
			}
			var out bytes.Buffer
			err := Add{Key: pub, Principal: "bob", Dir: r.top, Home: r.home, Run: run, Stdout: &out, Stderr: &out}.Do(context.Background())
			var refused *Refusal
			if err == nil || !strings.Contains(err.Error(), c.want) || errors.As(err, &refused) != c.refused || errors.Is(err, context.Canceled) {
				t.Errorf("err = %v, want %q, refused %v\n%s", err, c.want, c.refused, out.String())
			}
		})
	}
}

// A failure at a box's look after another box was written is no
// refusal: it says the boxes above have the line, and leaves the box it
// failed at as it was.
func TestAddFailedAfterAWrite(t *testing.T) {
	r := newRepo(t, "")
	second := "z.example.com/Caddyfile"
	r.write(second, "z.example.com {\n\t# signers\n}\n", 0o644)
	r.git("add", second)
	r.git("-c", "user.name=t", "commit", "-q", "-m", "second")
	pub, b64 := r.key("bob")
	var out bytes.Buffer
	err := Add{Key: pub, Principal: "bob", Dir: r.top, Home: r.home, Run: endAt{at: "--error-unmatch", also: second, script: "exit 128"}, Stdout: &out, Stderr: &out}.Do(context.Background())
	var refused *Refusal
	if err == nil || errors.As(err, &refused) || !strings.HasSuffix(err.Error(), "; each box said above to be added has the line") {
		t.Fatalf("err = %v\n%s", err, out.String())
	}
	if !strings.Contains(r.caddyfile(), b64) || r.git("diff", "--cached", "--name-only") != "deploy.example.com/Caddyfile" {
		t.Error("the first box not written and staged")
	}
	b, err := os.ReadFile(filepath.Join(r.top, second))
	if err != nil || strings.Contains(string(b), b64) {
		t.Errorf("the box it failed at: %v\n%s", err, b)
	}
}

// A write that fails leaves no temporary file in the box: here the
// Caddyfile became a directory after it was read, and the rename over it
// fails.
func TestAddWriteFailedLeavesNoTemp(t *testing.T) {
	r := newRepo(t, "")
	r.write("bin/secrets", "#!/bin/sh\n[ \"$1\" != guard-readers ] || { rm deploy.example.com/Caddyfile && mkdir -p deploy.example.com/Caddyfile/x; }\n", 0o755)
	pub, _ := r.key("bob")
	_, _, err := r.add(r.top, pub, "bob")
	if err == nil {
		t.Fatal("a rename over a directory went through")
	}
	if !strings.HasSuffix(err.Error(), "; no box is written") {
		t.Errorf("err %v: the only box failed, so none is written", err)
	}
	if _, serr := os.Lstat(filepath.Join(r.top, "deploy.example.com/Caddyfile.signer-tmp")); serr == nil {
		t.Errorf("the temporary file is left (err %v)", err)
	}
}

// bin/secrets ended by a signal at its guard is an interrupt, not its
// refusal.
func TestAddSecretsKilled(t *testing.T) {
	r := newRepo(t, "")
	r.write("bin/secrets", "#!/bin/sh\nkill -INT $$\n", 0o755)
	pub, _ := r.key("bob")
	_, _, err := r.add(r.top, pub, "bob")
	var refused *Refusal
	if !errors.Is(err, context.Canceled) || errors.As(err, &refused) {
		t.Errorf("err = %v, want an interrupt", err)
	}
}

func TestAddRefusals(t *testing.T) {
	r := newRepo(t, "")
	pub, _ := r.key("bob")
	pubLine, err := os.ReadFile(pub)
	if err != nil {
		t.Fatal(err)
	}
	b64 := strings.Fields(string(pubLine))[1]
	keyFile := func(name, body string) string {
		p := filepath.Join(r.home, ".ssh", name)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	nistp := keyFile("p192.pub", "ecdsa-sha2-nistp192 AAAA x\n")
	dss := keyFile("dss.pub", "ssh-dss "+b64+" x\n")
	escaped := keyFile("esc.pub", "ecdsa-sha2-nistp\x1b[2J AAAA x\n")
	p256 := keyFile("p256.pub", "ecdsa-sha2-nistp256 AAAA x\n")
	skp256 := keyFile("skp256.pub", "sk-ecdsa-sha2-nistp256@openssh.com AAAA x\n")
	crlf := keyFile("crlf.pub", "ssh-ed25519 "+b64+"\r\n")
	outside, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, dir, key, principal, want string
		setup                           func()
	}{
		{name: "outside a repository", dir: outside, key: pub, want: "not in a git repository"},
		{name: "no key", key: filepath.Join(r.home, "none.pub"), want: "no key at " + filepath.Join(r.home, "none.pub")},
		{name: "the private half", key: strings.TrimSuffix(pub, ".pub"), want: "--key is the public half"},
		{name: "any nistp curve", key: nistp, want: "is an ecdsa-sha2-nistp192 key, which a box no longer takes"},
		{name: "P-256", key: p256, want: "is an ecdsa-sha2-nistp256 key, which a box no longer takes"},
		{name: "a hardware P-256", key: skp256, want: "is an sk-ecdsa-sha2-nistp256@openssh.com key, which a box no longer takes"},
		{name: "a terminal escape in the type", key: escaped, want: `is an ecdsa-sha2-nistp\x1b[2J key`},
		{name: "a type a box does not take", key: dss, want: "is not an SSH public key of a type a box takes"},
		{name: "a CR after the base64", key: crlf, want: "the key's base64 is malformed"},
		{name: "a principal with a #", key: pub, principal: "a#b", want: "letters, digits and . _ @ + - only"},
		{name: "a principal past 256 bytes", key: pub, principal: strings.Repeat("a", MaxPrincipal+1), want: "principal: at most 256 bytes"},
		{name: "a principal with a space", key: pub, principal: "bob smith", want: "letters, digits and . _ @ + - only"},
		{name: "no marker", key: pub, principal: "bob", want: "deploy2.example.com/Caddyfile has no '# signers' line", setup: func() {
			r.write("deploy2.example.com/Caddyfile", "deploy2.example.com {\n}\n", 0o644)
		}},
		{name: "no bin/secrets", key: pub, principal: "bob", want: "this repository has no bin/secrets", setup: func() {
			if err := os.RemoveAll(filepath.Join(r.top, "deploy2.example.com")); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(filepath.Join(r.top, "bin/secrets")); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		if c.setup != nil {
			c.setup()
		}
		dir := c.dir
		if dir == "" {
			dir = r.top
		}
		before := r.caddyfile()
		_, _, err := r.add(dir, c.key, c.principal)
		var refused *Refusal
		if !errors.As(err, &refused) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want a refusal with %q", c.name, err, c.want)
		}
		if r.caddyfile() != before || r.config("gpg.format") != "" {
			t.Errorf("%s: a refusal wrote", c.name)
		}
	}
}
