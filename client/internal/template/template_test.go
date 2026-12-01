package template

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// tracked is what git holds of examples/<name> in this checkout: each
// file, relative to the example, and whether git keeps it executable.
func tracked(t *testing.T, name string) map[string]bool {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Fatal("this test needs git on PATH: it compares each template with what git holds")
	}
	dir := filepath.Join("..", "..", "..", "examples", name)
	cmd := exec.Command("git", "-c", "safe.directory=*", "ls-files", "-s", "-z", "--", ".")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git ls-files in %s: %v", cmd.Dir, err)
	}
	files := map[string]bool{}
	for _, entry := range strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00") {
		meta, path, ok := strings.Cut(entry, "\t")
		if !ok {
			t.Fatalf("git ls-files: %q", entry)
		}
		files[path] = strings.HasPrefix(meta, "100755 ")
	}
	return files
}

// Each template is its example as git holds it, but for the two files
// that make it a module: every file, byte for byte, executable exactly
// where git has it so, and nothing more. So a file the embed patterns
// miss, or a script missing from Executable, fails here by name. Go's
// test cache sees no file outside the client's module, so this runs
// again only when the build changes: a file new to an example that no
// pattern names is examples/templates_test.go's to find.
func TestTemplatesAreTheExamples(t *testing.T) {
	// Not the usual 022, under which git's modes and 0644/0755 written
	// whole are alike.
	defer syscall.Umask(syscall.Umask(0o002))
	for name := range templates {
		t.Run(name, func(t *testing.T) {
			want := tracked(t, name)
			for _, module := range []string{"go.mod", "embed.go"} {
				if _, ok := want[module]; !ok {
					t.Fatalf("git holds no %s in examples/%s", module, name)
				}
				delete(want, module)
			}
			// What the process's umask makes of git's two modes.
			plainMode, execMode := modeAfterUmask(t, 0o666), modeAfterUmask(t, 0o777)
			for _, path := range templates[name].executable {
				if !want[path] {
					t.Errorf("%s is in examples/%s/embed.go's Executable, and git has no such executable", path, name)
				}
			}
			dir := filepath.Join(t.TempDir(), "new")
			written, err := Write(name, dir)
			if err != nil {
				t.Fatal(err)
			}
			if len(written) != len(want) {
				t.Errorf("wrote %d files, git holds %d", len(written), len(want))
			}
			got := map[string]bool{}
			err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if d.IsDir() {
					if info, err := d.Info(); err != nil || info.Mode().Perm() != execMode {
						t.Errorf("directory %s: %v %v, want %s", path, info.Mode(), err, execMode)
					}
					return nil
				}
				rel, err := filepath.Rel(dir, path)
				if err != nil {
					return err
				}
				info, err := d.Info()
				if err != nil {
					return err
				}
				if !info.Mode().IsRegular() {
					t.Errorf("%s is not a regular file: %s", rel, info.Mode())
				}
				switch info.Mode().Perm() {
				case plainMode:
					got[filepath.ToSlash(rel)] = false
				case execMode:
					got[filepath.ToSlash(rel)] = true
				default:
					t.Errorf("%s is written %s, neither %s nor %s", rel, info.Mode().Perm(), plainMode, execMode)
				}
				b, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				src, err := os.ReadFile(filepath.Join("..", "..", "..", "examples", name, rel))
				if err != nil {
					return err
				}
				if !bytes.Equal(b, src) {
					t.Errorf("%s is not examples/%s/%s byte for byte", rel, name, rel)
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			for path, x := range want {
				switch g, ok := got[path]; {
				case !ok:
					t.Errorf("%s is in git and not written: name it in examples/%s/embed.go's patterns", path, name)
				case g != x:
					t.Errorf("%s is written executable %v, git has it %v: examples/%s/embed.go's Executable", path, g, x, name)
				}
			}
			for path := range got {
				if _, ok := want[path]; !ok {
					t.Errorf("%s is written and not in git", path)
				}
			}
		})
	}
}

// modeAfterUmask is the mode a file made with perm has here.
func modeAfterUmask(t *testing.T, perm os.FileMode) os.FileMode {
	t.Helper()
	path := filepath.Join(t.TempDir(), "probe")
	if err := os.WriteFile(path, nil, perm); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

func TestWriteMakesTheDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a", "b")
	written, err := Write("box", dir)
	if err != nil || !slices.Contains(written, "bin/apply") {
		t.Fatalf("%v %v", written, err)
	}
}

func TestWriteRefusesADirectoryNotEmpty(t *testing.T) {
	for _, held := range []string{"README.md", ".git"} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, held), []byte("mine\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if written, err := Write("box", dir); !errors.Is(err, ErrNotEmpty) || written != nil {
			t.Fatalf("holding %s: %v %v", held, written, err)
		}
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != 1 {
			t.Fatalf("holding %s, it holds now %v %v", held, entries, err)
		}
		if b, _ := os.ReadFile(filepath.Join(dir, held)); string(b) != "mine\n" {
			t.Fatalf("%s was changed: %q", held, b)
		}
	}
}

func TestWriteRefusesAFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Write("node", path); err == nil || errors.Is(err, ErrNotEmpty) {
		t.Fatalf("a file in place of the directory: %v", err)
	}
}
