package parser

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/ast"
)

// Tests for nested tuple field access, `t.0.0`.
//
// The lexer scans digits after a dot as a float, so the second index of `t.0.0`
// is never a separate token: the parser sees `t` `.` FLOAT("0.0") and used to
// reject the whole expression with "expected field or method name, found FLOAT"
// plus two cascading errors. splitTupleIndexFloat reinterprets such a FLOAT as
// two consecutive tuple indexes when both sides of its dot are decimal digit
// runs, which is exactly what a nested tuple access looks like.

// nestedFieldOf parses `fn main() { let v = <expr> }` and returns the
// initialiser expression, failing if it is not a chain of tuple-field accesses.
func nestedFieldOf(t *testing.T, expr string) []int {
	t.Helper()
	f, bag := parse(t, "fn main() {\n    let v = "+expr+"\n}")
	requireNoErrors(t, bag)
	fn := fnDecl(t, f, "main")
	ls, ok := fn.Body.Stmts[0].(*ast.LetStmt)
	if !ok {
		t.Fatalf("stmt 0 is %T, want *ast.LetStmt", fn.Body.Stmts[0])
	}
	var idxs []int
	for cur := ls.Init; ; {
		tf, ok := cur.(*ast.TupleFieldExpr)
		if !ok {
			t.Fatalf("%s: %T is not a *ast.TupleFieldExpr", expr, cur)
		}
		idxs = append([]int{tf.Idx}, idxs...)
		next, ok := tf.Recv.(*ast.TupleFieldExpr)
		if !ok {
			break
		}
		cur = next
	}
	return idxs
}

// fnDecl returns the named function declaration from a parsed file.
func fnDecl(t *testing.T, f *ast.File, name string) *ast.FnDecl {
	t.Helper()
	for _, it := range f.Items {
		if fn, ok := it.(*ast.FnDecl); ok && fn.Name == name {
			return fn
		}
	}
	t.Fatalf("function %q not found", name)
	return nil
}

// TestParseNestedTupleFieldAccess covers the reported failure: `t.0.0` and
// `t.1.0` must parse into two chained tuple-field accesses instead of producing
// a parse diagnostic.
func TestParseNestedTupleFieldAccess(t *testing.T) {
	for _, tc := range []struct {
		expr string
		want []int
	}{
		{"c.0.0", []int{0, 0}},
		{"c.0.1", []int{0, 1}},
		{"c.1.0", []int{1, 0}},
		{"c.1.1", []int{1, 1}},
		{"c.0", []int{0}},           // single index still works
		{"c.0.0.0", []int{0, 0, 0}}, // the split is followed by an ordinary index
		{"c.1.0.1", []int{1, 0, 1}},
		{"pair().1.0", []int{1, 0}},
	} {
		got := nestedFieldOf(t, tc.expr)
		if len(got) != len(tc.want) {
			t.Errorf("%s: parsed %d field accesses %v, want %v", tc.expr, len(got), got, tc.want)
			continue
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("%s: indexes %v, want %v", tc.expr, got, tc.want)
				break
			}
		}
	}
}

// TestParseSplitTupleIndexSpans: each index decoded from the FLOAT token gets
// its own span inside the token, so a checker diagnostic underlines the
// offending index instead of the whole `0.1`.
func TestParseSplitTupleIndexSpans(t *testing.T) {
	f, bag := parse(t, "fn main() {\n    let v = c.0.1\n}")
	requireNoErrors(t, bag)
	fn := fnDecl(t, f, "main")
	ls := fn.Body.Stmts[0].(*ast.LetStmt)
	outer, ok := ls.Init.(*ast.TupleFieldExpr)
	if !ok {
		t.Fatalf("init is %T, want *ast.TupleFieldExpr", ls.Init)
	}
	inner, ok := outer.Recv.(*ast.TupleFieldExpr)
	if !ok {
		t.Fatalf("receiver is %T, want *ast.TupleFieldExpr", outer.Recv)
	}
	// The token is `0.1`: the inner access covers the leading `0`, the outer one
	// the trailing `1`, and the dot between them belongs to neither.
	if got := inner.Span().End.Column - inner.Span().Start.Column; got != 1 {
		t.Errorf("inner index spans %d columns, want 1 (just the `0`)", got)
	}
	if got := outer.Span().End.Column - outer.Span().Start.Column; got != 1 {
		t.Errorf("outer index spans %d columns, want 1 (just the `1`)", got)
	}
	if got := outer.Span().Start.Column - inner.Span().End.Column; got != 1 {
		t.Errorf("the two indexes are %d columns apart, want 1 (the dot between them)", got)
	}
}

// TestParseNestedTupleFieldRejectsGenuineFloat is the guard rail: only
// `<digits>.<digits>` is split, so a real float in field position still produces
// the field-access diagnostic rather than being silently reinterpreted.
func TestParseNestedTupleFieldRejectsGenuineFloat(t *testing.T) {
	for _, expr := range []string{"x.0.5f32", "x.0.0e3", "x.1.5e-3", "x.0.5F32"} {
		_, bag := parse(t, "fn main() {\n    let v = "+expr+"\n}")
		if !bag.HasErrors() {
			t.Errorf("%s: expected a diagnostic for a float literal in field position, got none", expr)
			continue
		}
		if !strings.Contains(bag.All()[0].Message, "field or method name") {
			t.Errorf("%s: first diagnostic = %q, want it to mention the field name", expr, bag.All()[0].Message)
		}
	}
}
