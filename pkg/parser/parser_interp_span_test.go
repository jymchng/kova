package parser

import (
	"testing"

	"github.com/kova/kova-compiler/pkg/ast"
)

// TestInterpExpressionSpansPointAtTheRealSource is the regression test for a
// lost span: the body of an f-string is re-read from a sub-source, and while
// that sub-source was a detached file named "<interp>" every diagnostic raised
// inside an interpolation reported <interp>:1:1, a location no file has.
//
// The source deliberately puts an escape before the first body. tok.Value is
// escape-processed, so "\n" costs two bytes in the file and one in Value: any
// position derived from an index into Value drifts one column per preceding
// escape, and a single-body test would not notice. Here the second body would
// be reported one column early if the offset came from Value.
func TestInterpExpressionSpansPointAtTheRealSource(t *testing.T) {
	const src = "fn main() {\n" +
		"    let a = 1\n" +
		"    let s = f\"esc\\n{a} and {b}\"\n" +
		"}\n"
	f, bag := parse(t, src)
	requireNoErrors(t, bag)

	is := interpOfStmt(t, f, 1)

	cases := []struct {
		name string
		line int
		col  int
	}{
		// `{a}` is body 1, `{b}` is body 2 on the same line.
		{"a", 3, 21},
		{"b", 3, 29},
	}
	found := map[string]bool{}
	for _, c := range cases {
		id := identPartNamed(t, is, c.name)
		sp := id.Span()
		if sp.Start.File != "<test>" {
			t.Errorf("%s: span file = %q, want the real file <test>", c.name, sp.Start.File)
		}
		if sp.Start.Line != c.line || sp.Start.Column != c.col {
			t.Errorf("%s: span = %d:%d, want %d:%d", c.name,
				sp.Start.Line, sp.Start.Column, c.line, c.col)
		}
		found[c.name] = true
	}
	if !found["a"] || !found["b"] {
		t.Fatalf("did not locate both interpolation bodies in %+v", is.Parts)
	}
}

// interpOfStmt returns the interpolated string initialising the n-th statement
// of the first function's body.
func interpOfStmt(t *testing.T, f *ast.File, n int) *ast.InterpString {
	t.Helper()
	fn, ok := f.Items[0].(*ast.FnDecl)
	if !ok {
		t.Fatalf("item 0 is %T, want *ast.FnDecl", f.Items[0])
	}
	if n >= len(fn.Body.Stmts) {
		t.Fatalf("statement %d out of range (%d statements)", n, len(fn.Body.Stmts))
	}
	ls, ok := fn.Body.Stmts[n].(*ast.LetStmt)
	if !ok {
		t.Fatalf("statement %d is %T, want *ast.LetStmt", n, fn.Body.Stmts[n])
	}
	is, ok := ls.Init.(*ast.InterpString)
	if !ok {
		t.Fatalf("let init is %T, want *ast.InterpString", ls.Init)
	}
	return is
}

// identPartNamed returns the embedded expression of the interpolation part whose
// expression is a bare identifier with the given name.
func identPartNamed(t *testing.T, is *ast.InterpString, name string) *ast.Ident {
	t.Helper()
	for _, p := range is.Parts {
		if !p.IsExpr {
			continue
		}
		id, ok := p.Expr.(*ast.Ident)
		if !ok || len(id.Path) != 1 || id.Path[0] != name {
			continue
		}
		return id
	}
	t.Fatalf("no interpolation part is the identifier %q: %+v", name, is.Parts)
	return nil
}
