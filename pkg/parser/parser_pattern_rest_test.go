package parser

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/ast"
)

// TestTuplePatternRestParses pins the parse of a `..` rest element in a tuple
// pattern: the AST records where the rest sits, so the checker and the emitter
// can map the written elements to the fields they bind.
func TestTuplePatternRestParses(t *testing.T) {
	cases := []struct {
		name      string
		pattern   string
		wantSubs  int
		wantRest  bool
		wantIndex int
	}{
		{"no rest", "(a, b)", 2, false, -1},
		{"trailing rest", "(first, ..)", 1, true, 1},
		{"leading rest", "(.., last)", 1, true, 0},
		{"middle rest", "(a, .., c)", 2, true, 1},
		{"rest only", "(..)", 0, true, 0},
		{"nested rest", "((a, ..), rest)", 2, false, -1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := "fn f(t: (i32, i32, i32)) -> i32 { match t { " + tc.pattern + " => 0 } }"
			f, bag := parse(t, src)
			requireNoErrors(t, bag)
			fn, ok := firstItem(t, f).(*ast.FnDecl)
			if !ok {
				t.Fatalf("expected a function declaration, got %T", firstItem(t, f))
			}
			ms, ok := fn.Body.Stmts[0].(*ast.MatchStmt)
			if !ok {
				t.Fatalf("expected a match statement, got %T", fn.Body.Stmts[0])
			}
			tp, ok := ms.Arms[0].Pattern.(*ast.TuplePattern)
			if !ok {
				t.Fatalf("expected a tuple pattern, got %T", ms.Arms[0].Pattern)
			}
			if len(tp.Subs) != tc.wantSubs {
				t.Errorf("Subs = %d, want %d", len(tp.Subs), tc.wantSubs)
			}
			if tp.HasRest != tc.wantRest {
				t.Errorf("HasRest = %v, want %v", tp.HasRest, tc.wantRest)
			}
			if tc.wantRest && tp.RestIndex != tc.wantIndex {
				t.Errorf("RestIndex = %d, want %d", tp.RestIndex, tc.wantIndex)
			}
			if tc.name == "nested rest" {
				inner, ok := tp.Subs[0].(*ast.TuplePattern)
				if !ok {
					t.Fatalf("expected a nested tuple pattern, got %T", tp.Subs[0])
				}
				if !inner.HasRest || inner.RestIndex != 1 || len(inner.Subs) != 1 {
					t.Errorf("inner = {subs:%d rest:%v idx:%d}, want {1 true 1}",
						len(inner.Subs), inner.HasRest, inner.RestIndex)
				}
			}
		})
	}
}

// TestEnumPayloadRestParses pins the same rest support on an enum payload
// pattern, e.g. `Shape::Rect(w, ..)`.
func TestEnumPayloadRestParses(t *testing.T) {
	src := "enum S { R(i32, i32, i32) } fn f(s: S) -> i32 { match s { S::R(w, ..) => w, _ => 0 } }"
	f, bag := parse(t, src)
	requireNoErrors(t, bag)
	if len(f.Items) != 2 {
		t.Fatalf("expected 2 items, got %d", len(f.Items))
	}
	fn := f.Items[1].(*ast.FnDecl)
	ms := fn.Body.Stmts[0].(*ast.MatchStmt)
	ep, ok := ms.Arms[0].Pattern.(*ast.EnumPattern)
	if !ok {
		t.Fatalf("expected an enum pattern, got %T", ms.Arms[0].Pattern)
	}
	if !ep.HasRest || ep.RestIndex != 1 || len(ep.Subs) != 1 {
		t.Fatalf("enum payload rest = {subs:%d rest:%v idx:%d}, want {1 true 1}",
			len(ep.Subs), ep.HasRest, ep.RestIndex)
	}
}

// TestRestOutsideTuplePatternDiagnostic pins the diagnostic for a `..` that has
// no tuple or enum payload to stand for. It used to be the generic
// "expected pattern, found ..".
func TestRestOutsideTuplePatternDiagnostic(t *testing.T) {
	_, bag := parse(t, "fn f(t: (i32, i32)) -> i32 { match t { .. => 0 } }")
	if !bag.HasErrors() {
		t.Fatal("expected a bare `..` pattern to be rejected")
	}
	found := false
	for _, d := range bag.All() {
		if strings.Contains(d.Message, "rest pattern is only allowed inside a tuple") {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected a rest-pattern diagnostic, got: %v", bag.All())
	}
}

// TestDoubleRestDiagnostic pins that a second `..` in one tuple pattern is
// rejected rather than silently ignored.
func TestDoubleRestDiagnostic(t *testing.T) {
	_, bag := parse(t, "fn f(t: (i32, i32, i32)) -> i32 { match t { (a, .., ..) => 0 } }")
	if !bag.HasErrors() {
		t.Fatal("expected two `..` in one tuple pattern to be rejected")
	}
	found := false
	for _, d := range bag.All() {
		if strings.Contains(d.Message, "at most one `..` rest element") {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected a duplicate-rest diagnostic, got: %v", bag.All())
	}
}
