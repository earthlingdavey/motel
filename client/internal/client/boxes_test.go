package client

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/smallhoursorg/motel/client/internal/local"
)

// hostsOf is each box's address, in order.
func hostsOf(boxes []Box) []string {
	var out []string
	for _, b := range boxes {
		out = append(out, b.Addr())
	}
	return out
}

// TestResolveBoxes (spec test 24): in repositories of one, two, six and
// ten boxes, made out of name order, the screen's lookup gives every
// box only at the top with nothing naming one, in local.BoxRepo's
// order; an app URL, --box, MOTEL_BOX, MOTEL_URL, each box's directory
// (and one inside it) give that one box; elsewhere in the repository
// it says to name the box. ResolveBox there gives the one box of a
// repository of one and refuses several, naming them in that order.
func TestResolveBoxes(t *testing.T) {
	letters := strings.Split("jcahfbeigd", "")
	for _, n := range []int{1, 2, 6, 10} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			var made []string
			for _, l := range letters[:n] {
				made = append(made, l+".example.com")
			}
			top := boxRepo(t, made...)
			repo, ok := local.BoxRepo(context.Background(), gitAt(top), top)
			want := slices.Sorted(slices.Values(made))
			if !ok || !slices.Equal(repo.Boxes, want) {
				t.Fatalf("BoxRepo lists %q, want %q", repo.Boxes, want)
			}
			lookup := func(l BoxLookup, env map[string]string) ([]string, error) {
				l.Getenv = func(k string) string { return env[k] }
				if l.Run == nil {
					l.Run = gitAt(top)
				}
				boxes, err := ResolveBoxes(context.Background(), l)
				return hostsOf(boxes), err
			}
			all, err := lookup(BoxLookup{Dir: top}, nil)
			if err != nil || !slices.Equal(all, repo.Boxes) {
				t.Errorf("at the top: %q, %v; want %q, BoxRepo's order", all, err, repo.Boxes)
			}
			for _, c := range []struct {
				name string
				l    BoxLookup
				env  map[string]string
				want string
			}{
				{"an app URL", BoxLookup{FromApp: &Box{Host: "app.example.net", Port: "8443"}, Dir: top}, nil, "app.example.net:8443"},
				{"--box", BoxLookup{Flag: "flag.example.net", Dir: top}, nil, "flag.example.net"},
				{"MOTEL_BOX", BoxLookup{Dir: top}, map[string]string{"MOTEL_BOX": "env.example.net"}, "env.example.net"},
				{"MOTEL_URL", BoxLookup{Dir: top}, map[string]string{"MOTEL_URL": "https://url.example.net/blog"}, "url.example.net"},
			} {
				if got, err := lookup(c.l, c.env); err != nil || !slices.Equal(got, []string{c.want}) {
					t.Errorf("%s at the top: %q, %v; want %q alone", c.name, got, err, c.want)
				}
			}
			for _, h := range made {
				for _, dir := range []string{filepath.Join(top, h), filepath.Join(top, h, "apps")} {
					if got, err := lookup(BoxLookup{Dir: dir}, nil); err != nil || !slices.Equal(got, []string{h}) {
						t.Errorf("in %s: %q, %v; want %q alone", dir, got, err, h)
					}
				}
			}
			if got, err := lookup(BoxLookup{Dir: filepath.Join(top, "docs")}, nil); err == nil || failure(t, err).Exit != ExitUsage {
				t.Errorf("elsewhere in the repository: %q, %v; want a refusal", got, err)
			}
			b, err := ResolveBox(context.Background(), BoxLookup{Dir: top, Run: gitAt(top), Getenv: func(string) string { return "" }})
			switch {
			case n == 1 && (err != nil || b.Host != made[0]):
				t.Errorf("ResolveBox at the top of one box: %q, %v", b.Host, err)
			case n > 1:
				msg := fmt.Sprintf("this repository has %d boxes (%s): name one with --box, or run inside its directory", n, strings.Join(repo.Boxes, ", "))
				if err == nil || failure(t, err).Message != msg {
					t.Errorf("ResolveBox at the top of %d boxes: %q, %v; want %q", n, b.Host, err, msg)
				}
			}
		})
	}
}

// askedRuns is a machine that answers git's top level with top and
// records each program run.
type askedRuns struct {
	top  string
	runs []string
}

func (a *askedRuns) Output(ctx context.Context, c local.Cmd) ([]byte, error) {
	a.runs = append(a.runs, c.Name+" "+strings.Join(c.Args, " "))
	return gitAt(a.top).Output(ctx, c)
}

// TestResolveBoxesOnlyThroughBoxRepo (spec test 25, beside local's
// TestBoxRepoAsksGitOnlyTheTop): at the top the screen's boxes are
// local.BoxRepo's, whatever else the top holds, and git is asked only
// for the top level.
func TestResolveBoxesOnlyThroughBoxRepo(t *testing.T) {
	top := boxRepo(t, "b.example.com", "a.example.com")
	// Not boxes to BoxRepo: a Caddyfile that is a directory, and a host
	// directory with none; a box: a link to a box directory elsewhere.
	if err := os.MkdirAll(filepath.Join(top, "c.example.com", "Caddyfile"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(top, "d.example.com"), 0o755); err != nil {
		t.Fatal(err)
	}
	away := boxRepo(t, "elsewhere.example.com")
	if err := os.Symlink(filepath.Join(away, "elsewhere.example.com"), filepath.Join(top, "e.example.com")); err != nil {
		t.Fatal(err)
	}
	run := &askedRuns{top: top}
	boxes, err := ResolveBoxes(context.Background(), BoxLookup{Dir: top, Run: run, Getenv: func(string) string { return "" }})
	repo, _ := local.BoxRepo(context.Background(), gitAt(top), top)
	if got := hostsOf(boxes); err != nil || !slices.Equal(got, repo.Boxes) || !slices.Equal(got, []string{"a.example.com", "b.example.com", "e.example.com"}) {
		t.Errorf("ResolveBoxes %q, %v; BoxRepo %q", got, err, repo.Boxes)
	}
	if want := []string{"git rev-parse --show-toplevel"}; !slices.Equal(run.runs, want) {
		t.Errorf("ResolveBoxes ran %q, want %q alone", run.runs, want)
	}
}

// TestLinkedDirectory (spec test 28; the owner's decision 3 of
// 2026-12-20): a box directory at the top that is a link, to a box
// directory outside the repository or to another box's inside it, is
// a box of the run under the link's name, as BoxRepo lists it.
func TestLinkedDirectory(t *testing.T) {
	top := boxRepo(t, "a.example.com")
	away := boxRepo(t, "real.example.com")
	if err := os.Symlink(filepath.Join(away, "real.example.com"), filepath.Join(top, "b.example.com")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("a.example.com", filepath.Join(top, "c.example.com")); err != nil {
		t.Fatal(err)
	}
	boxes, err := ResolveBoxes(context.Background(), BoxLookup{Dir: top, Run: gitAt(top), Getenv: func(string) string { return "" }})
	if got, want := hostsOf(boxes), []string{"a.example.com", "b.example.com", "c.example.com"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("boxes %q, %v; want %q", got, err, want)
	}
}
