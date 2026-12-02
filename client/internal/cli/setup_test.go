package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/smallhoursorg/motel/client/internal/local"
)

// fakeLaptop answers the commands setup reads with, as a fresh Debian
// 13 box and a laptop with git would; anything else is not installed.
type fakeLaptop struct{ ran []local.Cmd }

func (f *fakeLaptop) Output(_ context.Context, c local.Cmd) ([]byte, error) {
	f.ran = append(f.ran, c)
	switch strings.Join(append([]string{c.Name}, c.Args...), " ") {
	case "git --version":
		return []byte("git version 2.47.1\n"), nil
	case "git config --get user.email":
		return []byte("alice@alice.dev\n"), nil
	case "ssh -G root@box.example.com":
		return []byte("user root\nhostname box.example.com\nport 22\n"), nil
	case "ssh -V":
		return nil, nil
	case "ssh root@box.example.com sh -s":
		return []byte("uid=0\nos=debian 13\nsystemd=257\narch=arm64\nvirt=none\ncurl=/usr/bin/curl\nmoteld=\nactive=inactive\naddresses=203.0.113.7\napplied=\n"), nil
	}
	return nil, exec.ErrNotFound
}

// setupDryRun is motel setup --dry-run for the page's names: the box
// as box.example.com, and the deploy host as deploy.yourdomain.com,
// which the page's block that names the directory uses. The app's
// address and the owner reach no block the page shows.
func setupDryRun(t *testing.T) (string, *fakeLaptop) {
	t.Helper()
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".ssh", "id_ed25519.pub"), []byte("ssh-ed25519 AAAA alice\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run := &fakeLaptop{}
	var out, errOut bytes.Buffer
	code := Main(context.Background(), []string{"setup", "root@box.example.com", "--dry-run"}, Env{
		Getenv: func(string) string { return "" }, Stdout: &out, Stderr: &errOut,
		Stdin: strings.NewReader("yourdomain.com\n\nalice\n\n"),
		Dir:   t.TempDir(), Home: home, Run: run, Version: "v0.9.0",
		LookupHost: func(_ context.Context, h string) ([]string, error) {
			if h == "yourdomain.com" || h == "deploy.yourdomain.com" || h == "box.example.com" {
				return []string{"203.0.113.7"}, nil
			}
			return nil, errors.New("no such host")
		},
	})
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out.String(), errOut.String())
	}
	return out.String(), run
}

// shownBlocks are the commands a run of setup showed, each as shown:
// "  $ " before its first line, four spaces before the rest.
func shownBlocks(out string) []string {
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

var shFence = regexp.MustCompile("(?ms)^```sh\n(.*?)\n```$")

// The page and setup must not drift: every command setup shows that
// changes something is one of docs/first-deploy.md's sh blocks, byte
// for byte, a box's script as the block the page runs as root. The
// commands that only read are setup's own.
func TestPageHoldsTheCommands(t *testing.T) {
	page, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "first-deploy.md"))
	if err != nil {
		t.Fatal(err)
	}
	var pageBlocks []string
	for _, m := range shFence.FindAllStringSubmatch(string(page), -1) {
		pageBlocks = append(pageBlocks, m[1])
	}
	out, _ := setupDryRun(t)
	checked := 0
	for _, b := range shownBlocks(out) {
		first, rest, _ := strings.Cut(b, "\n")
		switch {
		case b == "git --version", b == "git config --get user.email", b == "ssh -V", b == "ssh -G root@box.example.com":
			continue
		case first == "ssh root@box.example.com sh -s <<'EOF'":
			continue
		case strings.HasPrefix(first, "ssh ") && strings.HasSuffix(first, " <<'EOF'"):
			b = strings.TrimSuffix(rest, "\nEOF")
		}
		checked++
		if !slices.Contains(pageBlocks, b) {
			t.Errorf("docs/first-deploy.md has no sh block that is, byte for byte:\n%s", b)
		}
	}
	// install, the template, signer add, the directory, the commit, init
	if checked != 6 {
		t.Errorf("checked %d of setup's commands against the page, want 6:\n%s", checked, out)
	}
}

func TestSetupExits(t *testing.T) {
	for _, tc := range []struct {
		args []string
		code int
		say  string
	}{
		{[]string{"setup"}, 2, "accepts 1 arg(s), received 0"},
		{[]string{"setup", "box.example.com"}, 2, "setup logs in to the box as root"},
		{[]string{"setup", "root@box.example.com", "--json"}, 2, "setup prints no JSON"},
	} {
		var out, errOut bytes.Buffer
		code := Main(context.Background(), tc.args, Env{Getenv: func(string) string { return "" }, Stdout: &out, Stderr: &errOut, Run: &fakeLaptop{}, Version: "v0.9.0"})
		if code != tc.code || !strings.Contains(errOut.String(), tc.say) {
			t.Errorf("%v: exit %d, %q; want %d, %q", tc.args, code, errOut.String(), tc.code, tc.say)
		}
	}
	// The input ending at a question stops setup: exit 1.
	var out, errOut bytes.Buffer
	code := Main(context.Background(), []string{"setup", "root@box.example.com"}, Env{Getenv: func(string) string { return "" }, Stdout: &out, Stderr: &errOut, Dir: t.TempDir(), Home: t.TempDir(), Run: &fakeLaptop{}, Version: "v0.9.0"})
	if code != 1 || !strings.Contains(errOut.String(), "no answer: the input ended") {
		t.Errorf("no input: exit %d, %q", code, errOut.String())
	}
}

// setup's help fits an 80-column terminal, as the other commands' do.
func TestSetupHelpWidth(t *testing.T) {
	var out bytes.Buffer
	if code := Main(context.Background(), []string{"setup", "--help"}, Env{Getenv: func(string) string { return "" }, Stdout: &out, Stderr: &out, Run: &fakeLaptop{}, Version: "v0.9.0"}); code != 0 {
		t.Fatalf("exit %d\n%s", code, out.String())
	}
	long, _, _ := strings.Cut(out.String(), "Every command is experimental")
	for _, l := range strings.Split(long, "\n") {
		if len(l) > 80 {
			t.Errorf("%d columns: %s", len(l), l)
		}
	}
}
