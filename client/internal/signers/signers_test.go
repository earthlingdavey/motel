package signers

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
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

func (r *repo) read(rel string) string {
	r.t.Helper()
	b, err := os.ReadFile(filepath.Join(r.top, rel))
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
	if got := r.read("deploy.example.com/Caddyfile"); got != want {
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
	if !strings.Contains(r.read("deploy.example.com/Caddyfile"), "\t\tsigner alice@example.com ssh-ed25519 "+alice+"\n") {
		t.Fatalf("defaults:\n%s", r.read("deploy.example.com/Caddyfile"))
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
	before := r.read("deploy.example.com/Caddyfile")
	out, _, err = r.add(r.top, pub, "robert")
	if err != nil || !strings.Contains(out, "signer: deploy.example.com/Caddyfile already lists this key, as bob\n") || r.read("deploy.example.com/Caddyfile") != before {
		t.Errorf("again: %v\n%s", err, out)
	}
}

// What bin/secrets refuses before the Caddyfiles are written stops
// everything: nothing written, nothing configured, a Refusal.
func TestAddGuardRefused(t *testing.T) {
	r := newRepo(t, "guard-readers")
	pub, _ := r.key("bob")
	before := r.read("deploy.example.com/Caddyfile")
	out, errOut, err := r.add(r.top, pub, "bob")
	var refused *Refusal
	if !errors.As(err, &refused) || !strings.Contains(err.Error(), "bin/secrets guard-readers stopped, saying why above; nothing is written") {
		t.Fatalf("err = %v, want a refusal\n%s", err, out)
	}
	if !strings.Contains(errOut, "signer: guard-readers says no") {
		t.Errorf("bin/secrets' words not passed on: %q", errOut)
	}
	if r.read("deploy.example.com/Caddyfile") != before || r.config("gpg.format") != "" {
		t.Error("a refusal wrote")
	}
}

// A failure after the Caddyfiles are written is no refusal, and leaves
// the checkout's signing unset, as bin/signer's set -e did.
func TestAddReaderFailed(t *testing.T) {
	r := newRepo(t, "add-reader")
	pub, b64 := r.key("bob")
	_, _, err := r.add(r.top, pub, "bob")
	var refused *Refusal
	if err == nil || errors.As(err, &refused) || !strings.Contains(err.Error(), "the signer lines are written, but this checkout does not sign with the key yet") {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(r.read("deploy.example.com/Caddyfile"), b64) || r.config("gpg.format") != "" {
		t.Error("want the line written and no git config")
	}
}

func TestAddRefusals(t *testing.T) {
	r := newRepo(t, "")
	pub, _ := r.key("bob")
	outside, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, dir, key, principal, want string
		setup                            func()
	}{
		{name: "outside a repository", dir: outside, key: pub, want: "not in a git repository"},
		{name: "no key", key: filepath.Join(r.home, "none.pub"), want: "no key at " + filepath.Join(r.home, "none.pub")},
		{name: "the private half", key: strings.TrimSuffix(pub, ".pub"), want: "--key is the public half"},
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
		before := r.read("deploy.example.com/Caddyfile")
		_, _, err := r.add(dir, c.key, c.principal)
		var refused *Refusal
		if !errors.As(err, &refused) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want a refusal with %q", c.name, err, c.want)
		}
		if r.read("deploy.example.com/Caddyfile") != before || r.config("gpg.format") != "" {
			t.Errorf("%s: a refusal wrote", c.name)
		}
	}
}
