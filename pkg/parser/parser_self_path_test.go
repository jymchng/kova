package parser

// Tests for `Self::assoc` - the `Self` keyword as the head of a qualified path
// in expression position. Before this change the `Self` case of parsePrimary
// returned a one-segment identifier and never consumed a following `::`, so
// `Self::make()` was rejected with "expected expression, found ::".
//
// The parser cannot know which type an impl's owner is, so it keeps the
// literal head segment "Self" and the checker rewrites it to the owner
// (checker.selfQualifiedPath); these tests pin that parse.

import (
	"testing"

	"github.com/kova/kova-compiler/pkg/ast"
)

// firstImplExpr returns the expression in the first statement of the method at
// index methodIdx of the first impl in src, unwrapping a `return`.
func firstImplExpr(t *testing.T, src string, methodIdx int) ast.Expr {
	t.Helper()
	f, bag := parse(t, src)
	requireNoErrors(t, bag)
	fn := firstImpl(t, f).Methods[methodIdx]
	switch st := fn.Body.Stmts[0].(type) {
	case *ast.ReturnStmt:
		return st.Value
	case *ast.ExprStmt:
		return st.X
	case *ast.LetStmt:
		return st.Init
	default:
		t.Fatalf("unexpected first statement %T", fn.Body.Stmts[0])
		return nil
	}
}

func TestParseSelfQualifiedCall(t *testing.T) {
	expr := firstImplExpr(t, `struct P { x: i32 }
impl P {
    fn make() -> P { return P { x: 9 }; }
    fn other() -> i32 {
        return Self::make();
    }
}`, 1)
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		t.Fatalf("expected *ast.CallExpr, got %T", expr)
	}
	id, ok := call.Callee.(*ast.Ident)
	if !ok {
		t.Fatalf("callee = %T, want *ast.Ident", call.Callee)
	}
	if len(id.Path) != 2 || id.Path[0] != "Self" || id.Path[1] != "make" {
		t.Errorf("callee path = %v, want [Self make]", id.Path)
	}
}

// A `Self::assoc` used as a value (no call) must parse as a two-segment
// identifier too.
func TestParseSelfQualifiedValue(t *testing.T) {
	expr := firstImplExpr(t, `struct P { x: i32 }
impl P {
    fn make() -> P { return P { x: 9 }; }
    fn other() -> i32 {
        let f = Self::make;
        return 0;
    }
}`, 1)
	id, ok := expr.(*ast.Ident)
	if !ok {
		t.Fatalf("init = %T, want *ast.Ident", expr)
	}
	if len(id.Path) != 2 || id.Path[0] != "Self" || id.Path[1] != "make" {
		t.Errorf("value path = %v, want [Self make]", id.Path)
	}
}

// A bare `Self` (no `::`) must keep parsing as a one-segment identifier, so the
// `Self { .. }` literal and value/type positions are unaffected.
func TestParseBareSelfStillSingleSegment(t *testing.T) {
	expr := firstImplExpr(t, `struct P { x: i32 }
impl P {
    fn peek(self) -> i32 {
        let a = Self;
        return 0;
    }
}`, 0)
	id, ok := expr.(*ast.Ident)
	if !ok {
		t.Fatalf("init = %T, want *ast.Ident", expr)
	}
	if len(id.Path) != 1 || id.Path[0] != "Self" {
		t.Errorf("path = %v, want [Self]", id.Path)
	}
}
