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
	if errOut, code := run("signer", "add"); code != 2 || !strings.Contains(errOut, "motel: not in a git repository") {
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
