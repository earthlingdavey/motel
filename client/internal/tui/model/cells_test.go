package model_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestCellsAreEnforced: every map literal in cells.go, the state ×
// surface table, is a var whose doc comment carries
// //exhaustive:enforce, so `make lint` fails when a state has no row
// (the linter checks only the literals so marked, and reads the mark
// there alone: on the literal's own line it is not seen).
func TestCellsAreEnforced(t *testing.T) {
	if bad := unenforced(t, "cells.go", nil); len(bad) > 0 {
		t.Errorf("map literals without //exhaustive:enforce: %v", bad)
	}
	// A mark after code on its line is never read: none in the package.
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for i, l := range strings.Split(string(b), "\n") {
			if before, _, ok := strings.Cut(l, "//exhaustive:enforce"); ok && strings.TrimSpace(before) != "" && !strings.HasPrefix(strings.TrimSpace(before), "//") && !strings.Contains(before, `"`) {
				t.Errorf("%s:%d: //exhaustive:enforce after code is not read by the linter", name, i+1)
			}
		}
	}
	probe := "package model\n//exhaustive:enforce\nvar a = map[Link]int{}\nvar b = map[Who]int{ //exhaustive:enforce\n}\nvar c = map[Who]int{}\n"
	if bad := unenforced(t, "probe.go", probe); len(bad) != 2 {
		t.Errorf("the test finds %v unmarked in a probe with two", bad)
	}
}

func unenforced(t *testing.T, name string, src any) []string {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	marked := map[ast.Expr]bool{}
	for _, d := range f.Decls {
		g, ok := d.(*ast.GenDecl)
		if !ok || g.Doc == nil || !slices.ContainsFunc(g.Doc.List, func(c *ast.Comment) bool { return c.Text == "//exhaustive:enforce" }) {
			continue
		}
		for _, sp := range g.Specs {
			if v, ok := sp.(*ast.ValueSpec); ok {
				for _, e := range v.Values {
					marked[e] = true
				}
			}
		}
	}
	var out []string
	maps := 0
	ast.Inspect(f, func(n ast.Node) bool {
		if c, ok := n.(*ast.CompositeLit); ok {
			if _, isMap := c.Type.(*ast.MapType); isMap {
				maps++
				if !marked[c] {
					out = append(out, fset.Position(c.Lbrace).String())
				}
			}
		}
		return true
	})
	if maps == 0 {
		t.Errorf("%s holds no map literal: the test reads the wrong file", name)
	}
	return out
}
