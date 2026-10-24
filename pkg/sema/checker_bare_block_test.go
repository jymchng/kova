package sema

import (
	"strings"
	"testing"
)

// Tests for a bare block statement `{ ... }`.
//
// A bare block used to be type-checked and then thrown away: checkStmt's
// `case *ast.Block` called checkBlock and returned nil, so the block never
// reached the HIR and the emitter never saw it. Every statement inside it was
// silently skipped - `fn main() { println(1) { println(2) } println(4) }`
// printed `1` and `4` - and a trailing `{ 5 }` made the enclosing function
// return 0 with no diagnostic at all.
//
// The statement is now checked into an ExprStmt wrapping the block's BlockExpr:
// its body is lowered in order, it keeps its own scope, and in trailing
// position checkBlockExpecting promotes it to the enclosing block's value,
// exactly like a trailing expression statement or match statement.

// TestBareBlockStatementIsKeptInTheHIR pins the fix: a bare block statement is
// a statement in the HIR (an ExprStmt wrapping a BlockExpr), not a nil entry,
// and it keeps the statements of its body.
func TestBareBlockStatementIsKeptInTheHIR(t *testing.T) {
	src := `fn main() {
    println(1);
    {
        println(2);
        println(3);
    }
    println(4);
}
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	fn := findFunction(t, prog, "main")
	if fn == nil || fn.Body == nil {
		t.Fatalf("function main not found")
	}
	if len(fn.Body.Stmts) != 3 {
		t.Fatalf("body has %d statements, want 3 (the bare block must not be dropped)", len(fn.Body.Stmts))
	}
	es, ok := fn.Body.Stmts[1].(*ExprStmt)
	if !ok {
		t.Fatalf("statement 2 is %T, want *ExprStmt (the bare block)", fn.Body.Stmts[1])
	}
	be, ok := es.X.(*BlockExpr)
	if !ok {
		t.Fatalf("the statement's expression is %T, want *BlockExpr", es.X)
	}
	if be.Block == nil || len(be.Block.Stmts) != 2 {
		t.Fatalf("the bare block holds %v, want its own 2 statements", be.Block)
	}
}

// TestTrailingBareBlockDeliversItsValue covers the value half: a trailing
// `{ 5 }` is the enclosing block's value, exactly like a trailing expression
// statement, so a function whose body is one bare block returns what the block
// evaluates to instead of silently returning 0.
func TestTrailingBareBlockDeliversItsValue(t *testing.T) {
	src := `fn f() -> i32 {
    {
        5
    }
}
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	fn := findFunction(t, prog, "f")
	if fn == nil || fn.Body == nil {
		t.Fatalf("function f not found")
	}
	if _, ok := fn.Body.Expr.(*BlockExpr); !ok {
		t.Fatalf("f's body value is %T, want the trailing *BlockExpr", fn.Body.Expr)
	}
	if len(fn.Body.Stmts) != 0 {
		t.Fatalf("f's body still holds %d statements, want the block promoted to its value", len(fn.Body.Stmts))
	}
	if fn.Body.Type == nil || fn.Body.Type.Kind != TypeI32 {
		t.Fatalf("f's body type = %v, want i32 (the block's value)", fn.Body.Type)
	}
}

// TestBareBlockValueIsDiscardedWhenNotTrailing is the other side: a bare block
// that is not the last statement keeps running its body, and its value is
// discarded - it stays an ordinary statement, it is not promoted.
func TestBareBlockValueIsDiscardedWhenNotTrailing(t *testing.T) {
	src := `fn main() {
    {
        1 + 2
    }
    println(3);
}
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	fn := findFunction(t, prog, "main")
	if fn == nil || fn.Body == nil {
		t.Fatalf("function main not found")
	}
	if len(fn.Body.Stmts) != 2 {
		t.Fatalf("body has %d statements, want 2 (the block statement and the trailing call)", len(fn.Body.Stmts))
	}
	es, ok := fn.Body.Stmts[0].(*ExprStmt)
	if !ok {
		t.Fatalf("statement 1 is %T, want *ExprStmt (the bare block)", fn.Body.Stmts[0])
	}
	if _, ok := es.X.(*BlockExpr); !ok {
		t.Fatalf("statement 1's expression is %T, want *BlockExpr", es.X)
	}
	if fn.Body.Expr != nil {
		t.Fatalf("the body value is %T, want none (the block's value is discarded)", fn.Body.Expr)
	}
}

// TestBareBlockKeepsItsOwnScope pins that the body is checked in its own scope:
// a `let` inside a bare block does not escape it.
func TestBareBlockKeepsItsOwnScope(t *testing.T) {
	src := `fn main() {
    {
        let x = 1
        println(x)
    }
    println(x)
}
`
	_, bag := analyze(t, src)
	errs := bag.Errors()
	if len(errs) != 1 {
		t.Fatalf("expected exactly one error, got %d: %v", len(errs), bag.All())
	}
	if want := "undefined name x"; !strings.Contains(errs[0].Message, want) {
		t.Fatalf("error = %q, want it to contain %q", errs[0].Message, want)
	}
}
