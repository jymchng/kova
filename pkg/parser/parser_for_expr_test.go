package parser

import (
	"testing"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// `for` in expression position (PRD p2-06).
//
// A `for` used where a value is consumed collects one element per iteration:
//
//	let doubled = for x in scores { x * 2 }
//
// The grammar is the statement's - parseForExpr wraps the same parseFor - so the
// two spellings cannot drift apart; only the node differs, and that node is what
// tells the checker the body values are consumed rather than discarded.
//
// `while` and `loop` have no expression spelling: either may run zero times, so
// there is no body value to deliver and nothing to collect. The parser still
// parses the loop (so its body is checked and a syntax error inside it is still
// reported) but says what the problem is, at the keyword, with E-EXPR-EMPTY,
// rather than leaving the reader with "expected expression" or handing them a
// unit.
//
// The checker half is pinned by pkg/sema/checker_for_expr_test.go, the emitted
// IR by pkg/e2e/e2e_for_expr_test.go, and the executable behaviour by
// tests/integration/test_for_expr.kova.

// firstFn returns the first top-level function of a parsed file.
func firstFn(t *testing.T, f *ast.File) *ast.FnDecl {
	t.Helper()
	fn, ok := firstItem(t, f).(*ast.FnDecl)
	if !ok {
		t.Fatalf("item 0 is %T, want *ast.FnDecl", firstItem(t, f))
	}
	return fn
}

// firstLet returns the initializer of the first `let` in the first function.
func firstLet(t *testing.T, f *ast.File) ast.Expr {
	t.Helper()
	fn := firstFn(t, f)
	if fn.Body == nil || len(fn.Body.Stmts) == 0 {
		t.Fatalf("function %s has no body statements", fn.Name)
	}
	ls, ok := fn.Body.Stmts[0].(*ast.LetStmt)
	if !ok {
		t.Fatalf("statement 0 is %T, want *ast.LetStmt", fn.Body.Stmts[0])
	}
	if ls.Init == nil {
		t.Fatalf("the `let` has no initializer")
	}
	return ls.Init
}

// requireCode fails the test unless the bag holds an error with the given code.
func requireCode(t *testing.T, bag *diagnostics.Bag, code diagnostics.Code) diagnostics.Diagnostic {
	t.Helper()
	for _, d := range bag.Errors() {
		if d.Code == code {
			return d
		}
	}
	t.Fatalf("expected an error with code %s, got: %v", code, bag.All())
	return diagnostics.Diagnostic{}
}

// TestForInExpressionPositionParsesAsForExpr is the core regression: `for` on
// the right of a `let` must parse to a *ast.ForExpr carrying the same pattern,
// iterable and body the statement form would have - not to a *ast.ForStmt, and
// not to a parse error.
func TestForInExpressionPositionParsesAsForExpr(t *testing.T) {
	f, bag := parse(t, `fn main() {
    let doubled = for x in scores { x * 2 }
}
`)
	requireNoErrors(t, bag)
	fe, ok := firstLet(t, f).(*ast.ForExpr)
	if !ok {
		t.Fatalf("the initializer is %T, want *ast.ForExpr", firstLet(t, f))
	}
	if fe.Pattern == nil {
		t.Fatalf("the for expression has no pattern")
	}
	if fe.Iter == nil {
		t.Fatalf("the for expression has no iterable")
	}
	if fe.Body == nil || len(fe.Body.Stmts) == 0 {
		t.Fatalf("the for expression has no body statements")
	}
}

// TestStatementForStaysAStatement is the other side: a `for` in statement
// position is still a *ast.ForStmt whose body values are discarded, so the
// additive spelling did not change what a bare loop means.
func TestStatementForStaysAStatement(t *testing.T) {
	f, bag := parse(t, `fn main() {
    for x in scores {
        println(x * 2)
    }
}
`)
	requireNoErrors(t, bag)
	fn := firstFn(t, f)
	if len(fn.Body.Stmts) != 1 {
		t.Fatalf("body has %d statements, want 1", len(fn.Body.Stmts))
	}
	if _, ok := fn.Body.Stmts[0].(*ast.ForStmt); !ok {
		t.Fatalf("statement 0 is %T, want *ast.ForStmt (a statement `for`)", fn.Body.Stmts[0])
	}
}

// TestWhileInExpressionPositionIsRejected pins E-EXPR-EMPTY for `while`: it may
// run zero times, so it has no value to deliver here.
func TestWhileInExpressionPositionIsRejected(t *testing.T) {
	_, bag := parse(t, `fn main() {
    let v = while false { println(1) }
}
`)
	d := requireCode(t, bag, diagnostics.EExprEmpty)
	if d.Span.Start.Line != 2 {
		t.Fatalf("the diagnostic is at line %d, want line 2 (the `while` keyword)", d.Span.Start.Line)
	}
}

// TestLoopInExpressionPositionIsRejected is the same for `loop`: it only ends
// by `break`, which carries no value (E-EXPR-BREAK), so it produces nothing
// either.
func TestLoopInExpressionPositionIsRejected(t *testing.T) {
	_, bag := parse(t, `fn main() {
    let v = loop { break }
}
`)
	requireCode(t, bag, diagnostics.EExprEmpty)
}
