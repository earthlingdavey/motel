package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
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
// 13 box, a laptop with git and gh, and a GitHub account with neither
// repository yet would; anything else is not installed.
type fakeLaptop struct{ ran []local.Cmd }

func (f *fakeLaptop) Output(_ context.Context, c local.Cmd) ([]byte, error) {
	f.ran = append(f.ran, c)
	cmd := strings.Join(append([]string{c.Name}, c.Args...), " ")
	if strings.HasPrefix(cmd, "gh api repos/") {
		if c.Stderr != nil {
			_, _ = io.WriteString(c.Stderr, "gh: Not Found (HTTP 404)\n")
		}
		return nil, errors.New("exit status 1")
	}
	switch cmd {
	case "gh --version":
		return []byte("gh version 2.83.0\n"), nil
	case "gh api -i user":
		return []byte("HTTP/2.0 200 OK\r\nX-Oauth-Scopes: gist, read:org, repo, workflow\r\n\r\n{\"login\":\"your-account\"}"), nil
	case `gh api users/your-account --jq .type + " " + .login`:
		return []byte("User your-account\n"), nil
	case "gh config get git_protocol -h github.com":
		return []byte("https\n"), nil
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

// setupDryRun is motel setup --dry-run of a client at version for the
// page's names: the box as box.example.com, the deploy host as
// deploy.yourdomain.com, which the page's block that names the
// directory uses, and the owner as your-account, which its GitHub
// blocks use. The app's address reaches no block the page shows.
func setupDryRun(t *testing.T, version string) (string, *fakeLaptop) {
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
		Stdin: strings.NewReader("yourdomain.com\n\n\n\n"),
		Dir:   t.TempDir(), Home: home, Run: run, Version: version,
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
	reads := []string{"git --version", "git config --get user.email", "ssh -V", "ssh -G root@box.example.com", "gh --version", "gh api ", "gh config get "}
	for _, tc := range []struct {
		version string
		want    int
	}{
		// install, the template, signer add, the directory, the commit;
		// the app's template, its commit; the two repositories; init;
		// the box's push; the app's two variables, libatomic1, its push
		{"v0.9.0", 15},
		// and the box repository's MOTEL_VERSION
		{"v0.9.0-rc1", 16},
	} {
		out, _ := setupDryRun(t, tc.version)
		checked, at := 0, 0
		for _, b := range shownBlocks(out) {
			first, rest, _ := strings.Cut(b, "\n")
			switch {
			case slices.ContainsFunc(reads, func(r string) bool { return strings.HasPrefix(b, r) }):
				continue
			case first == "ssh root@box.example.com sh -s <<'EOF'":
				continue
			case strings.HasPrefix(first, "ssh ") && strings.HasSuffix(first, " <<'EOF'"):
				b = strings.TrimSuffix(rest, "\nEOF")
			}
			checked++
			i := slices.Index(pageBlocks, b)
			if i < 0 {
				t.Errorf("%s: docs/first-deploy.md has no sh block that is, byte for byte:\n%s", tc.version, b)
				continue
			}
			// In the page's order too, from the last block found on: the
			// page adds the signer before naming the directory, and setup
			// after, so signer add is held to the page alone.
			if b == "motel signer add" {
				continue
			}
			if j := slices.Index(pageBlocks[at:], b); j < 0 {
				t.Errorf("%s: docs/first-deploy.md has this block before the one setup shows before it:\n%s", tc.version, b)
			} else {
				// A block setup shows twice (each repository's push) is
				// two blocks on the page.
				at += j + 1
			}
		}
		if checked != tc.want {
			t.Errorf("%s: checked %d of setup's commands against the page, want %d:\n%s", tc.version, checked, tc.want, out)
		}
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
