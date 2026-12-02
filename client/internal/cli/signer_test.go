package cli

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/smallhoursorg/motel/client/internal/local"
)

// signer add through Main: a refusal is exit 2, said on stderr, and
// --json is refused as any usage is; the work itself is signers'
// tests'.
func TestSignerAddExits(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("SKIPPED — NOT TESTED HERE: git is not installed (the dev container has it)")
	}
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	// git's own words are matched below, in its untranslated English.
	t.Setenv("LC_ALL", "C")
	top := t.TempDir()
	// No repository around the test's own directory is found.
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(top))
	home := t.TempDir()
	run := func(args ...string) (string, int) {
		var out, errOut bytes.Buffer
		code := Main(context.Background(), args, Env{Getenv: func(string) string { return "" }, Stdout: &out, Stderr: &errOut, Dir: top, Home: home, Run: local.Exec{}, Version: "test"})
		want := ""
		if slices.Contains(args, "--json") {
			want = `{"error":"signer add prints no JSON"}` + "\n"
		}
		if out.String() != want {
			t.Errorf("%v: stdout %q, want %q", args, out.String(), want)
		}
		return errOut.String(), code
	}
	if errOut, code := run("signer", "add", "--json"); code != 2 || errOut != "motel: signer add prints no JSON\n" {
		t.Errorf("--json: exit %d, %q", code, errOut)
	}
	if errOut, code := run("signer"); code != 2 || !strings.Contains(errOut, "signer needs a command: motel signer add") {
		t.Errorf("signer alone: exit %d, %q", code, errOut)
	}
	if errOut, code := run("signer", "add"); code != 2 || !strings.Contains(errOut, "motel: not in a git repository") || !strings.Contains(errOut, "fatal: not a git repository") {
		t.Errorf("outside a repository: exit %d, %q", code, errOut)
	}
	for _, args := range [][]string{{"init", "-q"}, {"config", "user.email", "alice@example.com"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = top
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if errOut, code := run("signer", "add"); code != 2 || !strings.Contains(errOut, "motel: no key at "+filepath.Join(home, ".ssh", "id_ed25519.pub")) {
		t.Errorf("no key: exit %d, %q", code, errOut)
	}
}

// A failure after signer add began to write is exit 1, saying what is
// written; an interrupt that reached a program it ran first is 130, as
// the client's own is.
func TestSignerAddFailedAfterWriting(t *testing.T) {
	for _, p := range []string{"git", "ssh-keygen"} {
		if _, err := exec.LookPath(p); err != nil {
			t.Skipf("SKIPPED — NOT TESTED HERE: %s is not installed (the dev container has it)", p)
		}
	}
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	for _, c := range []struct {
		name, addReader string
		code            int
		said            string
	}{
		{name: "add-reader failed", addReader: "exit 1", code: 1, said: "motel: the signer lines are written, but this checkout does not sign with the key yet"},
		{name: "add-reader interrupted", addReader: "kill -INT $$", code: 130},
	} {
		t.Run(c.name, func(t *testing.T) {
			top, home := t.TempDir(), t.TempDir()
			t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(top))
			write := func(rel, body string, mode os.FileMode) {
				p := filepath.Join(top, rel)
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte(body), mode); err != nil {
					t.Fatal(err)
				}
			}
			write("deploy.example.com/Caddyfile", "x {\n\t# signers\n}\n", 0o644)
			write("bin/secrets", "#!/bin/sh\n[ \"$1\" != add-reader ] || { "+c.addReader+"; }\n", 0o755)
			key := filepath.Join(home, "bob")
			if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", key).CombinedOutput(); err != nil {
				t.Fatalf("ssh-keygen: %v\n%s", err, out)
			}
			cmd := exec.Command("git", "init", "-q")
			cmd.Dir = top
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git init: %v\n%s", err, out)
			}
			var out, errOut bytes.Buffer
			code := Main(context.Background(), []string{"signer", "add", "--key", key + ".pub", "--principal", "bob"}, Env{Getenv: func(string) string { return "" }, Stdout: &out, Stderr: &errOut, Dir: top, Home: home, Run: local.Exec{}, Version: "test"})
			if code != c.code || !strings.HasPrefix(errOut.String(), c.said) || (c.said == "" && errOut.Len() != 0) {
				t.Errorf("exit %d, stderr %q; want %d, %q", code, errOut.String(), c.code, c.said)
			}
			if !strings.Contains(out.String(), "signer: added bob (ssh-ed25519) to deploy.example.com/Caddyfile\n") {
				t.Errorf("stdout %q", out.String())
			}
		})
	}
}
