package examples

import (
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// TestSignerCompat gives bin/signer and `motel signer add` the same
// repository, keys and arguments, and compares what each leaves: every
// file of the work tree, git's index and the checkout's git config.

type compatCase struct {
	name  string
	setup func(r *boxRepo)
	key   string // "" for the default
	princ string // "" for the default
	ok    bool
}

func compatSnapshot(r *boxRepo) map[string]string {
	r.t.Helper()
	snap := map[string]string{}
	err := filepath.WalkDir(r.dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(r.dir, p)
		if rel == ".git" {
			return filepath.SkipDir
		}
		if d.IsDir() {
			return nil
		}
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			target, _ := os.Readlink(p)
			snap["link "+rel] = target
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		snap["file "+rel] = info.Mode().String() + "\n" + string(b)
		return nil
	})
	if err != nil {
		r.t.Fatal(err)
	}
	snap["index"] = r.git("ls-files", "-s")
	snap["config"] = r.git("config", "--local", "--list")
	return snap
}

func (r *boxRepo) client(args ...string) (string, int) {
	r.t.Helper()
	cmd := exec.Command(clientBinary(r.t), args...)
	cmd.Dir, cmd.Env = r.dir, r.env
	out, err := cmd.CombinedOutput()
	if exit, ok := err.(*exec.ExitError); ok {
		return string(out), exit.ExitCode()
	}
	if err != nil {
		r.t.Fatalf("motel: %v\n%s", err, out)
	}
	return string(out), 0
}

func TestSignerCompat(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	keygen := func(name string, args ...string) string {
		priv := filepath.Join(home, ".ssh", name)
		a := append([]string{"-q", "-N", "", "-C", name, "-f", priv}, args...)
		if out, err := exec.Command("ssh-keygen", a...).CombinedOutput(); err != nil {
			t.Fatalf("ssh-keygen: %v\n%s", err, out)
		}
		return priv + ".pub"
	}
	keygen("id_ed25519", "-t", "ed25519")
	bob := keygen("bob", "-t", "ed25519")
	carol := keygen("carol", "-t", "rsa", "-b", "2048")
	dan := keygen("dan", "-t", "rsa", "-b", "1024")
	ec := keygen("ec", "-t", "ecdsa")
	// A key an agent holds: the .pub alone.
	erin := keygen("erin", "-t", "ed25519")
	if err := os.Remove(strings.TrimSuffix(erin, ".pub")); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) string {
		p := filepath.Join(home, ".ssh", name)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	malformed := write("malformed.pub", "ssh-ed25519 AA!A x\n")
	unreadable := write("short.pub", "ssh-ed25519 AAAA x\n")
	bobB64 := strings.Fields(mustRead(t, bob))[1]
	crlfKey := write("crlf.pub", "ssh-ed25519 "+bobB64+"\r\n")
	crlfCommented := write("crlfc.pub", "ssh-ed25519 "+bobB64+" bob\r\n")

	recipients := "# Who can read the secrets in this directory: every key below.\n# deploy.example.com (the box)\nage1qyqszqgpqyqszqgpqyqszqgpqyqszqgpqyqszqgpqyqszqgpqyqs3290gq\n"
	signed := func(r *boxRepo) {
		f := r.read(boxFile)
		r.write(boxFile, strings.Replace(f, "\t\t# signers\n", "\t\t# signers\n\t\tsigner alice@example.com ssh-ed25519 "+r.b64(filepath.Join(home, ".ssh", "id_ed25519.pub"))+"\n", 1))
	}
	cases := []compatCase{
		{name: "fresh, defaults", ok: true},
		{name: "second signer, ~, more boxes", key: "~/.ssh/bob.pub", princ: "bob", ok: true, setup: func(r *boxRepo) {
			signed(r)
			r.write("deploy2.example.com/Caddyfile", "deploy2.example.com {\r\n    box {\r\n        # signers   \r\n        signer alice ssh-ed25519 AAAA\r\n    }\r\n    # signers\r\n}\r\n")
			r.write("café/Caddyfile", "café {\n\tbox {\n \t# signers\n\t}\n}")
			r.write("docs/Caddyfile", "x {\n\t# signers\n}\n")
			r.write("a/b/Caddyfile", "x {\n\t# signers\n}\n")
			r.commit("boxes", "-c", "commit.gpgsign=false")
		}},
		{name: "dirty, untracked and deleted boxes", key: bob, princ: "bob", ok: true, setup: func(r *boxRepo) {
			signed(r)
			r.write("deploy2.example.com/Caddyfile", "deploy2.example.com {\n\t# signers\n}\n")
			r.write("deploy4.example.com/Caddyfile", "deploy4.example.com {\n\t# signers\n}\n")
			r.commit("boxes", "-c", "commit.gpgsign=false")
			r.write(boxFile, r.read(boxFile)+"# an edit\n")
			r.write("deploy3.example.com/Caddyfile", "deploy3.example.com {\n\t# signers\n}\n")
			r.remove("deploy4.example.com")
		}},
		{name: "staged edit", key: bob, princ: "bob", ok: true, setup: func(r *boxRepo) {
			r.write(boxFile, r.read(boxFile)+"# an edit\n")
			r.git("add", boxFile)
		}},
		{name: "already listed in one", key: bob, princ: "bob", ok: true, setup: func(r *boxRepo) {
			r.write(boxFile, strings.Replace(r.read(boxFile), "\t\t# signers\n", "\t\t# signers\n\t\tsigner robert ssh-ed25519 "+bobB64+" \n", 1))
			r.write("deploy2.example.com/Caddyfile", "deploy2.example.com {\n\t# signers\n}\n")
			r.commit("boxes", "-c", "commit.gpgsign=false")
		}},
		{name: "a linked Caddyfile", key: bob, princ: "bob", ok: true, setup: func(r *boxRepo) {
			r.write("shared/Caddyfile.real", "x {\n\t# signers\n}\n")
			if err := os.MkdirAll(filepath.Join(r.dir, "deploy2.example.com"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("../shared/Caddyfile.real", filepath.Join(r.dir, "deploy2.example.com/Caddyfile")); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "a reader, ed25519 with a file", key: bob, princ: "bob", ok: true, setup: func(r *boxRepo) {
			r.write("deploy.example.com/secrets/recipients", recipients)
			r.commit("secrets", "-c", "commit.gpgsign=false")
		}},
		{name: "a reader, no newline at the end", key: bob, princ: "bob", ok: true, setup: func(r *boxRepo) {
			r.write("deploy.example.com/secrets/recipients", strings.TrimSuffix(recipients, "\n"))
		}},
		{name: "a reader, held by an agent", key: erin, princ: "erin", ok: true, setup: func(r *boxRepo) {
			r.write("deploy.example.com/secrets/recipients", recipients)
		}},
		{name: "a reader, rsa 2048", key: carol, princ: "carol", ok: true, setup: func(r *boxRepo) {
			r.write("deploy.example.com/secrets/recipients", recipients)
		}},
		{name: "rsa 1024, no reader", key: dan, princ: "dan", ok: true, setup: func(r *boxRepo) {
			r.write("deploy.example.com/secrets/recipients", recipients)
		}},
		{name: "a key file with CRLF", key: crlfKey, princ: "bob"},
		{name: "a key file with CRLF after a comment", key: crlfCommented, princ: "bob", ok: true},
		{name: "already a reader", key: bob, princ: "bob", ok: true, setup: func(r *boxRepo) {
			r.write("deploy.example.com/secrets/recipients", recipients+"# bob\nssh-ed25519 "+bobB64+"\n")
		}},
		{name: "no key", key: filepath.Join(home, ".ssh", "none.pub")},
		{name: "the private half", key: strings.TrimSuffix(bob, ".pub")},
		{name: "ecdsa", key: ec},
		{name: "malformed base64", key: malformed},
		{name: "ssh-keygen cannot read it", key: unreadable},
		{name: "principal with a space", princ: "alice smith"},
		{name: "principal too long", princ: strings.Repeat("a", 257)},
		{name: "principal at the limit", princ: strings.Repeat("a", 256), ok: true},
		{name: "no principal", setup: func(r *boxRepo) { r.git("config", "--unset", "user.email") }},
		{name: "a box with no marker", key: bob, princ: "bob", setup: func(r *boxRepo) {
			r.write("deploy2.example.com/Caddyfile", "deploy2.example.com {\n}\n")
		}},
		{name: "a linked recipients file", key: bob, princ: "bob", setup: func(r *boxRepo) {
			r.write("elsewhere", recipients)
			if err := os.MkdirAll(filepath.Join(r.dir, "deploy.example.com/secrets"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("../../elsewhere", filepath.Join(r.dir, "deploy.example.com/secrets/recipients")); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "only a deleted box", ok: true, setup: func(r *boxRepo) { r.remove("deploy.example.com") }},
		{name: "no box", setup: func(r *boxRepo) { r.git("rm", "-rq", "deploy.example.com") }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a, b := newBoxRepo(t), newBoxRepo(t)
			for _, r := range []*boxRepo{a, b} {
				r.home = home
				r.env = append(r.env, "HOME="+home)
				if c.setup != nil {
					c.setup(r)
				}
			}
			var env, args []string
			args = []string{"signer", "add"}
			if c.key != "" {
				env = append(env, "KEY="+c.key)
				args = append(args, "--key", c.key)
			}
			if c.princ != "" {
				env = append(env, "PRINCIPAL="+c.princ)
				args = append(args, "--principal", c.princ)
			}
			before := compatSnapshot(b)
			shOut, shCode := a.run("signer", env...)
			goOut, goCode := b.client(args...)
			t.Logf("bin/signer, exit %d:\n%s", shCode, shOut)
			t.Logf("motel signer add, exit %d:\n%s", goCode, goOut)
			if (shCode == 0) != c.ok || (goCode == 0) != c.ok {
				t.Fatalf("exit %d and %d, want success %v", shCode, goCode, c.ok)
			}
			sa, sb := compatSnapshot(a), compatSnapshot(b)
			if !c.ok && !maps.Equal(before, sb) {
				t.Errorf("a refusal changed the repository")
			}
			keys := map[string]bool{}
			for k := range sa {
				keys[k] = true
			}
			for k := range sb {
				keys[k] = true
			}
			var names []string
			for k := range keys {
				names = append(names, k)
			}
			sort.Strings(names)
			for _, k := range names {
				if sa[k] != sb[k] {
					t.Errorf("%s differs:\nbin/signer:\n%q\nmotel:\n%q", k, sa[k], sb[k])
				}
			}
		})
	}
}

func mustRead(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
