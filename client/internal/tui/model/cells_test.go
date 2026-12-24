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
	t.Parallel()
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

// stateTypes are the five types the status is read into, and the two of
// the list of boxes.
var stateTypes = map[string]bool{"Link": true, "Who": true, "Access": true, "Alerts": true, "Read": true, "Look": true, "BoxNeed": true}

// TestStateMapsEnforced: every map literal keyed by one of the state
// types, in the model and in the screens' tests, and the switch
// over the kinds of read in answer, carry //exhaustive:enforce on the
// line above them, where the linter reads it: a state added with no
// row, or a row or case removed, fails lint, and so would a mark
// taken away here.
func TestStateMapsEnforced(t *testing.T) {
	t.Parallel()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	tui, err := filepath.Glob("../*_test.go")
	if err != nil {
		t.Fatal(err)
	}
	maps, switches := 0, 0
	for _, name := range append(files, tui...) {
		m, sw, bad := stateMarks(t, name, nil)
		maps, switches = maps+m, switches+sw
		for _, b := range bad {
			t.Error(b + ": no //exhaustive:enforce on the line above")
		}
	}
	if maps < 19 || switches != 1 {
		t.Errorf("found %d maps over the state types and %d switches over the kinds: the test reads the wrong files", maps, switches)
	}
	probe := "package model\nvar a = map[Link]int{}\nfunc (s *Session) answer(j Job) {\n\tswitch j.Kind {\n\t}\n}\n"
	if _, _, bad := stateMarks(t, "probe.go", probe); len(bad) != 2 {
		t.Errorf("the test finds %v unmarked in a probe with two", bad)
	}
}

// stateMarks counts the map literals over the state types and the
// switches of answer in a file, and lists those unmarked.
func stateMarks(t *testing.T, name string, src any) (maps, switches int, bad []string) {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	marked := map[int]bool{}
	for _, g := range f.Comments {
		for _, c := range g.List {
			if c.Text == "//exhaustive:enforce" {
				marked[fset.Position(c.Pos()).Line] = true
			}
		}
	}
	check := func(n ast.Node) {
		if p := fset.Position(n.Pos()); !marked[p.Line-1] {
			bad = append(bad, p.String())
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.GenDecl:
			// A var's literal starts on the var's line.
			if n.Tok == token.VAR {
				for _, sp := range n.Specs {
					for _, v := range sp.(*ast.ValueSpec).Values {
						if keyedByState(v) {
							maps++
							check(n)
						}
					}
				}
				return false
			}
		case *ast.AssignStmt:
			for _, v := range n.Rhs {
				if keyedByState(v) {
					maps++
					check(n)
				}
			}
		case *ast.FuncDecl:
			if n.Name.Name == "answer" && n.Body != nil {
				for _, st := range n.Body.List {
					if sw, ok := st.(*ast.SwitchStmt); ok {
						switches++
						check(sw)
					}
				}
			}
		}
		return true
	})
	return maps, switches, bad
}

func keyedByState(e ast.Expr) bool {
	c, ok := e.(*ast.CompositeLit)
	if !ok {
		return false
	}
	m, ok := c.Type.(*ast.MapType)
	if !ok {
		return false
	}
	switch k := m.Key.(type) {
	case *ast.Ident:
		return stateTypes[k.Name]
	case *ast.SelectorExpr:
		return stateTypes[k.Sel.Name]
	}
	return false
}
