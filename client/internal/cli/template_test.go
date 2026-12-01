package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/smallhoursorg/motel/client/internal/template"
)

// runIn runs the client with dir as its working directory, nothing
// else set.
func runIn(dir string, args ...string) result {
	var out, errOut bytes.Buffer
	code := Main(context.Background(), args, Env{
		Getenv: func(string) string { return "" }, Stdout: &out, Stderr: &errOut,
		Dir: dir, Run: noPrograms{}, Version: "v0.0.0-test",
	})
	return result{code, out.String(), errOut.String()}
}

func TestTemplate(t *testing.T) {
	wd := t.TempDir()
	r := runIn(wd, "template", "box", "boxes")
	if r.code != 0 || !strings.HasPrefix(r.stdout, "Wrote the box template of motel v0.0.0-test into boxes: ") || r.stderr != "" {
		t.Fatalf("%+v", r)
	}
	if _, err := os.Stat(filepath.Join(wd, "boxes", "bin", "apply")); err != nil {
		t.Fatalf("a relative <dir> is the working directory's: %v", err)
	}

	r = runIn(wd, "template", "node", "app", "--json")
	if r.code != 0 || r.stdout != `{"template":"node","dir":"app"}`+"\n" {
		t.Fatalf("--json: %+v", r)
	}
	files, err := template.Write("node", filepath.Join(t.TempDir(), "count"))
	if err != nil {
		t.Fatal(err)
	}
	abs := filepath.Join(wd, "abs")
	if r = runIn(t.TempDir(), "template", "node", abs); r.code != 0 || !strings.HasSuffix(r.stdout, fmt.Sprintf(" into %s: %d files.\n", abs, len(files))) {
		t.Fatalf("an absolute <dir>: %+v", r)
	}
	if _, err := os.Stat(filepath.Join(abs, "scripts", "deploy.sh")); err != nil {
		t.Fatal(err)
	}

	r = runIn(wd, "template", "box", "e\x1b]0;t\x07x")
	if r.code != 0 || strings.ContainsRune(r.stdout, '\x1b') || !strings.Contains(r.stdout, `into e\x1b]0;t\x07x:`) {
		t.Fatalf("a <dir> with control characters is shown, not acted on: %+v", r)
	}

	var errOut bytes.Buffer
	if code := Main(context.Background(), []string{"template", "box", filepath.Join(wd, "closed")}, Env{
		Getenv: func(string) string { return "" }, Stdout: failingWriter{}, Stderr: &errOut, Run: noPrograms{},
	}); code != 0 || errOut.Len() != 0 {
		t.Fatalf("written, with a stdout that takes nothing: exit %d, %q", code, errOut.String())
	}

	if r = runIn(wd, "template", "box", ""); r.code != 2 || r.stderr != "motel: <dir> is empty: name a directory, . for this one\n" {
		t.Fatalf("an empty <dir>: %+v", r)
	}

	r = runIn(wd, "template", "node", "boxes")
	if r.code != 2 || r.stdout != "" || r.stderr != "motel: boxes is not empty: name a new directory, or an empty one\n" {
		t.Fatalf("into a directory not empty: %+v", r)
	}
	r = runIn(wd, "template", "node", "boxes", "--json")
	if r.code != 2 || r.stdout != `{"error":"boxes is not empty: name a new directory, or an empty one"}`+"\n" {
		t.Fatalf("into a directory not empty, --json: %+v", r)
	}

	if err := os.WriteFile(filepath.Join(wd, "file"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	r = runIn(wd, "template", "box", "file")
	if r.code != 2 || !strings.HasPrefix(r.stderr, "motel: writing the box template into file: ") || strings.Contains(r.stderr, "part of") {
		t.Fatalf("into a file: %+v", r)
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("closed") }
