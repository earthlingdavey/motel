package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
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

	r = runIn(wd, "template", "node", filepath.Join(wd, "app"), "--json")
	if r.code != 0 || r.stdout != `{"template":"node","dir":"`+filepath.Join(wd, "app")+`"}`+"\n" {
		t.Fatalf("--json: %+v", r)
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
