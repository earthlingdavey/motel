package cli

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"strings"
	"testing"
)

// TestSeveralShutTheGateFirst (5.3's start table, stderr): by the
// source of tui.go, the stderr gate is shut in one statement, which
// shuts it at once in a run of several boxes and gives a run of one its
// Started, and that statement stands before the screen's call,
// tui.Run(ctx, o, start). Nothing else in the file shuts the gate or
// sets Started. TestStartSaysNothing holds by behaviour that it is shut
// at all; with it shut by Started alone, ssh-keygen's words reach
// stderr only when the first signature's note is handled before
// Started is, which no test of behaviour can order.
func TestSeveralShutTheGateFirst(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "tui.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	src := func(n ast.Node) string {
		var b bytes.Buffer
		if err := printer.Fprint(&b, fset, n); err != nil {
			t.Fatal(err)
		}
		return strings.Join(strings.Fields(b.String()), " ")
	}
	const want = "if len(o.More) > 0 { gt.Close() } else { o.Started = gt.Close }"
	var at, run token.Pos
	shuts, sets := 0, 0
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.IfStmt:
			if src(n) == want {
				at = n.Pos()
			}
		case *ast.SelectorExpr:
			if src(n) == "gt.Close" {
				shuts++
			}
			if n.Sel.Name == "Started" {
				sets++
			}
		case *ast.CallExpr:
			if src(n.Fun) == "tui.Run" && strings.HasPrefix(src(n), "tui.Run(ctx, o, start)") {
				run = n.Pos()
			}
		}
		return true
	})
	if at == token.NoPos {
		t.Fatalf("tui.go has no %q", want)
	}
	if shuts != 2 || sets != 1 {
		t.Errorf("tui.go names gt.Close %d times and Started %d: want 2 and 1, both in %q", shuts, sets, want)
	}
	if run == token.NoPos || run < at {
		t.Errorf("the gate is shut at %s, not before tui.Run at %s", fset.Position(at), fset.Position(run))
	}
}
