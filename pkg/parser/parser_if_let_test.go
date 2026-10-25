package parser

import (
	"testing"

	"github.com/kova/kova-compiler/pkg/ast"
)

// `if let` and `while let` (PRD p2-08).
//
// Both spellings are sugar, and the parser is where the sugar is resolved:
//
//	if let pattern = scrutinee [if guard] { body } [else { other }]
//	  =>  match scrutinee { pattern [if guard] => body, _ => other }
//
//	while let pattern = scrutinee [if guard] { body }
//	  =>  loop { match scrutinee { pattern [if guard] => body, _ => break } }
//
// The tests below pin the *shape* of that desugaring, because that shape is the
// whole contract: the checker, the emitter and the ownership pass already know
// how to lower a match and a loop, so the sugar works exactly when it produces
// those nodes and nothing else. The one thing the sugar adds to them is
// ast.MatchArm.Origin, which is how the exhaustiveness checker tells the arm a
// user wrote from the total arm the compiler contributed.
//
// The checker half is pinned by pkg/sema/checker_if_let_test.go and the
// executable behaviour by tests/integration/test_if_let.kova and
// test_while_let.kova.

// firstStmt returns the first statement of the first function's body.
func firstStmt(t *testing.T, f *ast.File) ast.Stmt {
	t.Helper()
	fn := firstFn(t, f)
	if fn.Body == nil || len(fn.Body.Stmts) == 0 {
		t.Fatalf("function %s has no body statements", fn.Name)
	}
	return fn.Body.Stmts[0]
}

// TestIfLetParsesAsAMatchStatement is the core regression: `if let` in
// statement position must be the match it stands for - the user's pattern first,
// then one total arm for the failure path - rather than a parse error or a new
// node every later stage would have to learn.
func TestIfLetParsesAsAMatchStatement(t *testing.T) {
	f, bag := parse(t, `fn main() {
    if let Some(v) = opt {
        println(v)
    }
}
`)
	requireNoErrors(t, bag)
	ms, ok := firstStmt(t, f).(*ast.MatchStmt)
	if !ok {
		t.Fatalf("statement 0 is %T, want *ast.MatchStmt", firstStmt(t, f))
	}
	if ms.Scrutinee == nil {
		t.Fatalf("the desugared match has no scrutinee")
	}
	if len(ms.Arms) != 2 {
		t.Fatalf("the desugared match has %d arms, want 2 (the pattern and the failure path)", len(ms.Arms))
	}
	if ms.Arms[0].Pattern == nil || ms.Arms[0].Body == nil {
		t.Fatalf("the pattern arm is incomplete: %+v", ms.Arms[0])
	}
	if ms.Arms[0].Origin != ast.ArmWritten {
		t.Fatalf("the pattern arm's origin is %v, want ast.ArmWritten", ms.Arms[0].Origin)
	}
	if _, ok := ms.Arms[1].Pattern.(*ast.WildPattern); !ok {
		t.Fatalf("the failure arm's pattern is %T, want *ast.WildPattern", ms.Arms[1].Pattern)
	}
	// The binding lives in the pattern arm's body, so it ends with that block:
	// the failure arm is the compiler's, and nothing the user wrote can be
	// reported unreachable because of it.
	if ms.Arms[1].Origin != ast.ArmLetFallthrough {
		t.Fatalf("the failure arm's origin is %v, want ast.ArmLetFallthrough (no `else` was written)", ms.Arms[1].Origin)
	}
	if n := len(ms.Arms[1].Body.Stmts); n != 0 {
		t.Fatalf("the implicit failure arm has %d statements, want 0 (an empty block)", n)
	}
}

// TestIfLetElseBecomesTheFailureArm: an `else` the user wrote is the failure
// arm, and it is marked as such so a warning about it names the `else` instead
// of a match arm the user never mentioned.
func TestIfLetElseBecomesTheFailureArm(t *testing.T) {
	f, bag := parse(t, `fn main() {
    if let Some(v) = opt {
        println(v)
    } else {
        println(0)
        println(1)
    }
}
`)
	requireNoErrors(t, bag)
	ms := firstStmt(t, f).(*ast.MatchStmt)
	if len(ms.Arms) != 2 {
		t.Fatalf("the desugared match has %d arms, want 2", len(ms.Arms))
	}
	if ms.Arms[1].Origin != ast.ArmLetElse {
		t.Fatalf("the `else` arm's origin is %v, want ast.ArmLetElse", ms.Arms[1].Origin)
	}
	if n := len(ms.Arms[1].Body.Stmts); n != 2 {
		t.Fatalf("the `else` arm has %d statements, want the 2 the user wrote", n)
	}
}

// TestIfLetGuardIsTheArmsGuard: `if let p = e if cond` is a guarded arm, so the
// guard is checked (and interpreted) by the matcher's own guard path rather than
// by an `if` nested inside the body.
func TestIfLetGuardIsTheArmsGuard(t *testing.T) {
	f, bag := parse(t, `fn main() {
    if let Some(v) = opt if v > 0 {
        println(v)
    }
}
`)
	requireNoErrors(t, bag)
	ms := firstStmt(t, f).(*ast.MatchStmt)
	if ms.Arms[0].Guard == nil {
		t.Fatalf("the pattern arm has no guard; the guard was probably read as something else")
	}
}

// TestIfLetInValuePositionParsesAsAMatchExpr: where the value is consumed the
// sugar is a match *expression*, so an `if let` on the right of a `let` produces
// a value instead of a nested statement.
func TestIfLetInValuePositionParsesAsAMatchExpr(t *testing.T) {
	f, bag := parse(t, `fn main() {
    let v = if let Some(x) = opt { x } else { 0 }
}
`)
	requireNoErrors(t, bag)
	me, ok := firstLet(t, f).(*ast.MatchExpr)
	if !ok {
		t.Fatalf("the initializer is %T, want *ast.MatchExpr", firstLet(t, f))
	}
	if len(me.Arms) != 2 {
		t.Fatalf("the desugared match expression has %d arms, want 2", len(me.Arms))
	}
	if me.Arms[1].Origin != ast.ArmLetElse {
		t.Fatalf("the `else` arm's origin is %v, want ast.ArmLetElse", me.Arms[1].Origin)
	}
}

// TestIfLetScrutineeIsParsedOnce: the scrutinee is a single expression node, so
// the match evaluates it exactly once. Duplicating it (once for the test, once
// for the body) would run a call twice and is the classic desugaring mistake.
func TestIfLetScrutineeIsParsedOnce(t *testing.T) {
	f, bag := parse(t, `fn main() {
    if let Some(v) = next() {
        println(v)
    }
}
`)
	requireNoErrors(t, bag)
	ms := firstStmt(t, f).(*ast.MatchStmt)
	if _, ok := ms.Scrutinee.(*ast.CallExpr); !ok {
		t.Fatalf("the scrutinee is %T, want the call the user wrote", ms.Scrutinee)
	}
	if n := countCalls(fnBodyStmts(t, f)); n != 2 {
		// next() plus println(v).
		t.Fatalf("the body holds %d calls, want 2 (the scrutinee is evaluated once)", n)
	}
}

// countCalls counts every *ast.CallExpr reachable from the given statements.
func countCalls(stmts []ast.Stmt) int {
	n := 0
	walkStmts(stmts, func(e ast.Expr) {
		if _, ok := e.(*ast.CallExpr); ok {
			n++
		}
	})
	return n
}

// fnBodyStmts returns the first function's body statements.
func fnBodyStmts(t *testing.T, f *ast.File) []ast.Stmt {
	t.Helper()
	fn := firstFn(t, f)
	if fn.Body == nil {
		t.Fatalf("function %s has no body", fn.Name)
	}
	return fn.Body.Stmts
}

// walkStmts visits every expression of the given statements. It covers the node
// kinds the let-sugar desugaring can produce, which is what these tests inspect.
func walkStmts(stmts []ast.Stmt, visit func(ast.Expr)) {
	for _, s := range stmts {
		switch v := s.(type) {
		case *ast.ExprStmt:
			walkExpr(v.X, visit)
		case *ast.LetStmt:
			if v.Init != nil {
				walkExpr(v.Init, visit)
			}
		case *ast.IfStmt:
			walkExpr(v.Cond, visit)
			walkStmts(v.Then.Stmts, visit)
			if eb, ok := v.Else.(*ast.Block); ok {
				walkStmts(eb.Stmts, visit)
			} else if v.Else != nil {
				walkStmts([]ast.Stmt{v.Else}, visit)
			}
		case *ast.MatchStmt:
			if v.Scrutinee != nil {
				walkExpr(v.Scrutinee, visit)
			}
			for _, a := range v.Arms {
				if a.Guard != nil {
					walkExpr(a.Guard, visit)
				}
				if a.Body != nil {
					walkStmts(a.Body.Stmts, visit)
				}
			}
		case *ast.LoopStmt:
			walkStmts(v.Body.Stmts, visit)
		}
	}
}

// walkExpr visits an expression and the sub-expressions these tests inspect.
func walkExpr(e ast.Expr, visit func(ast.Expr)) {
	if e == nil {
		return
	}
	visit(e)
	switch v := e.(type) {
	case *ast.CallExpr:
		for _, a := range v.Args {
			walkExpr(a, visit)
		}
	case *ast.MatchExpr:
		walkExpr(v.Scrutinee, visit)
		for _, a := range v.Arms {
			if a.Body != nil {
				walkStmts(a.Body.Stmts, visit)
			}
		}
	case *ast.BinaryExpr:
		walkExpr(v.L, visit)
		walkExpr(v.R, visit)
	}
}

// TestWhileLetIsALoopAroundAMatch: `while let` repeats until the pattern fails,
// which is an unbounded loop whose body is the match and whose failure arm
// leaves the loop. Nothing else can express "test, bind, run, repeat" without
// evaluating the scrutinee at the wrong time.
func TestWhileLetIsALoopAroundAMatch(t *testing.T) {
	f, bag := parse(t, `fn main() {
    while let Some(item) = next() {
        println(item)
    }
}
`)
	requireNoErrors(t, bag)
	loop, ok := firstStmt(t, f).(*ast.LoopStmt)
	if !ok {
		t.Fatalf("statement 0 is %T, want *ast.LoopStmt", firstStmt(t, f))
	}
	if len(loop.Body.Stmts) != 1 {
		t.Fatalf("the loop body has %d statements, want 1 (the match)", len(loop.Body.Stmts))
	}
	ms, ok := loop.Body.Stmts[0].(*ast.MatchStmt)
	if !ok {
		t.Fatalf("the loop body's statement is %T, want *ast.MatchStmt", loop.Body.Stmts[0])
	}
	if len(ms.Arms) != 2 {
		t.Fatalf("the desugared match has %d arms, want 2", len(ms.Arms))
	}
	// The scrutinee sits inside the loop body, so it is evaluated once per
	// iteration - the property `while let` exists for.
	if ms.Scrutinee == nil {
		t.Fatalf("the desugared match has no scrutinee")
	}
	fail := ms.Arms[1]
	if fail.Origin != ast.ArmLetFallthrough {
		t.Fatalf("the failure arm's origin is %v, want ast.ArmLetFallthrough", fail.Origin)
	}
	if len(fail.Body.Stmts) != 1 {
		t.Fatalf("the failure arm has %d statements, want 1 (the `break`)", len(fail.Body.Stmts))
	}
	if _, ok := fail.Body.Stmts[0].(*ast.BreakStmt); !ok {
		t.Fatalf("the failure arm's statement is %T, want *ast.BreakStmt", fail.Body.Stmts[0])
	}
}

// TestWhileLetGuardIsTheArmsGuard: a guard is allowed on `while let` too, and is
// the arm's guard, so a failing guard keeps looping instead of exiting.
func TestWhileLetGuardIsTheArmsGuard(t *testing.T) {
	f, bag := parse(t, `fn main() {
    while let Some(item) = next() if item > 0 {
        println(item)
    }
}
`)
	requireNoErrors(t, bag)
	loop := firstStmt(t, f).(*ast.LoopStmt)
	ms := loop.Body.Stmts[0].(*ast.MatchStmt)
	if ms.Arms[0].Guard == nil {
		t.Fatalf("the pattern arm has no guard")
	}
}

// TestPlainIfIsStillAnIfStatement: the sugar is additive. A bare `if` keeps
// producing an if statement, so nothing about the existing spelling moved.
func TestPlainIfIsStillAnIfStatement(t *testing.T) {
	f, bag := parse(t, `fn main() {
    if flag {
        println(1)
    }
}
`)
	requireNoErrors(t, bag)
	if _, ok := firstStmt(t, f).(*ast.IfStmt); !ok {
		t.Fatalf("statement 0 is %T, want *ast.IfStmt", firstStmt(t, f))
	}
}

// TestElseIfLetInsideAPlainIf: the chain may mix the spellings, and the
// destructuring leg is a match in the else position - the shape the checker's
// block lowering already delivers as a value.
func TestElseIfLetInsideAPlainIf(t *testing.T) {
	f, bag := parse(t, `fn main() {
    if flag {
        println(1)
    } else if let Some(v) = opt {
        println(v)
    }
}
`)
	requireNoErrors(t, bag)
	is, ok := firstStmt(t, f).(*ast.IfStmt)
	if !ok {
		t.Fatalf("statement 0 is %T, want *ast.IfStmt", firstStmt(t, f))
	}
	if _, ok := is.Else.(*ast.MatchStmt); !ok {
		t.Fatalf("the else part is %T, want *ast.MatchStmt (the `else if let`)", is.Else)
	}
}
