package sema

import (
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// `for` used as a value (PRD p2-06).
//
// A `for` whose body values are consumed is an expression of type `Vec<T>`,
// where `T` is the body's own value type: one element per iteration. It is
// lowered by reusing the loop - the checker builds the ordinary ForStmt, hands
// it a hidden Collect binding, and the emitter's existing `for` path pushes the
// body's value into that binding's vector - so an array, a slice, a `Vec`, a
// string and a numeric range all collect with the iteration and bounds rules
// they already had.
//
// Two consequences are pinned here because they are the semantics:
//
//   - A loop that runs zero times collects zero elements, so there is no
//     default to invent and no value to lose: the type is still `Vec<T>`.
//   - A `for` whose body yields nothing has no element type at all, so it is
//     rejected with E-EXPR-EMPTY rather than quietly producing an empty vector.
//
// The parser half is pinned by pkg/parser/parser_for_expr_test.go, the emitted
// IR by pkg/e2e/e2e_for_expr_test.go, and the executable behaviour by
// tests/integration/test_for_expr.kova and its negative siblings.

// mainBodyLet returns the first `let` statement of `fn main` in the program.
func mainBodyLet(t *testing.T, prog *Program) *LetStmt {
	t.Helper()
	fn := findFunction(t, prog, "main")
	if fn == nil || fn.Body == nil || len(fn.Body.Stmts) == 0 {
		t.Fatalf("function main has no body statements")
	}
	ls, ok := fn.Body.Stmts[0].(*LetStmt)
	if !ok {
		t.Fatalf("statement 0 is %T, want *LetStmt", fn.Body.Stmts[0])
	}
	return ls
}

// mainForExpr checks the first `let` of `fn main` and returns its `for`
// expression, unwrapping the coercion a declared type may have introduced.
func mainForExpr(t *testing.T, prog *Program) *ForExpr {
	t.Helper()
	init := mainBodyLet(t, prog).Init
	if ce, ok := init.(*CoerceExpr); ok {
		init = ce.Inner
	}
	fe, ok := init.(*ForExpr)
	if !ok {
		t.Fatalf("main's first `let` initializes to %T, want *ForExpr", init)
	}
	return fe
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

// TestForExpressionCollectsVecOfBodyValueType is the core regression: the
// expression's type is `Vec<i32>` because the body yields an `i32`, and the
// loop carries a Collect binding for exactly that element type.
func TestForExpressionCollectsVecOfBodyValueType(t *testing.T) {
	src := `fn main() {
    let doubled = for x in [10, 20, 30] { x * 2 }
    println(len(doubled))
}
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	fe := mainForExpr(t, prog)
	if fe.Ty == nil || !fe.Ty.IsVec() {
		t.Fatalf("the for expression's type is %v, want Vec<i32>", fe.Ty)
	}
	if fe.Ty.Elem == nil || fe.Ty.Elem.Kind != TypeI32 {
		t.Fatalf("the vector's element type is %v, want i32 (the body's value type)", fe.Ty.Elem)
	}
	if fe.Loop == nil {
		t.Fatalf("the for expression has no loop")
	}
	if fe.Loop.Collect == nil {
		t.Fatalf("the loop has no Collect binding, so nothing would be collected")
	}
	if fe.Loop.CollectElem == nil || fe.Loop.CollectElem.Kind != TypeI32 {
		t.Fatalf("the collected element type is %v, want i32", fe.Loop.CollectElem)
	}
	// The binding is hidden: it is not the `let`'s own variable.
	if name := mainBodyLet(t, prog).Name; name == fe.Loop.Collect.Name {
		t.Fatalf("the collection binding is named %q, the same as the `let`", name)
	}
}

// TestForExpressionOverRangeUsesTheLoopVariableType pins that a range domain
// collects the induction variable's type, since that is what the body sees.
func TestForExpressionOverRangeUsesTheLoopVariableType(t *testing.T) {
	src := `fn main() {
    let limit: i64 = 3
    let squares = for i in 0..limit { i * i }
    println(len(squares))
}
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	fn := findFunction(t, prog, "main")
	ls, ok := fn.Body.Stmts[1].(*LetStmt)
	if !ok {
		t.Fatalf("statement 1 is %T, want *LetStmt", fn.Body.Stmts[1])
	}
	fe, ok := ls.Init.(*ForExpr)
	if !ok {
		t.Fatalf("the initializer is %T, want *ForExpr", ls.Init)
	}
	if fe.Loop == nil || fe.Loop.Range == nil {
		t.Fatalf("the loop has no range domain: %+v", fe.Loop)
	}
	if fe.Ty == nil || !fe.Ty.IsVec() || fe.Ty.Elem == nil || fe.Ty.Elem.Kind != TypeI64 {
		t.Fatalf("the for expression's type is %v, want Vec<i64> (the widened bound's type)", fe.Ty)
	}
}

// TestForExpressionZeroIterationsIsStillTyped is what makes a `for` usable where
// a collection is expected: a domain that never iterates still has a type, so
// there is no "may produce no value" default to invent (PRD section 12).
func TestForExpressionZeroIterationsIsStillTyped(t *testing.T) {
	src := `fn main() {
    let none = for n in 0..0 { n }
    println(len(none))
}
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	fe := mainForExpr(t, prog)
	if fe.Ty == nil || !fe.Ty.IsVec() {
		t.Fatalf("the for expression's type is %v, want Vec<i32> even though it iterates zero times", fe.Ty)
	}
}

// TestForExpressionBodyWithoutValueIsRejected covers PRD section 12's "an empty
// value-producing loop ... is rejected": a body whose value is a unit has no
// element to collect, and a `for` has no default to fall back on.
func TestForExpressionBodyWithoutValueIsRejected(t *testing.T) {
	src := `fn main() {
    let v = for x in [1, 2] { println(x) }
    println(len(v))
}
`
	_, bag := analyze(t, src)
	requireCode(t, bag, diagnostics.EExprEmpty)
}

// TestForExpressionOverNonIterableIsRejected pins that a value-producing loop
// says so instead of collecting nothing: a *statement* `for` over a non-iterable
// runs zero times, which would turn the expression into a silently empty vector.
func TestForExpressionOverNonIterableIsRejected(t *testing.T) {
	src := `fn main() {
    let v = for x in 5 { x }
    println(len(v))
}
`
	_, bag := analyze(t, src)
	requireCode(t, bag, diagnostics.ECall079)
}

// TestBreakWithValueIsRejected covers E-EXPR-BREAK. A `break` leaves the loop
// and has no channel to deliver a value through - a `for` expression's value is
// the vector its body yields, and a statement loop produces nothing - so a value
// written after `break` used to be checked and then dropped, reading like a
// break-with-value while meaning a plain `break`.
func TestBreakWithValueIsRejected(t *testing.T) {
	src := `fn main() {
    for x in [1, 2, 3] {
        if x == 2 { break 99 }
        println(x)
    }
}
`
	prog, bag := analyze(t, src)
	requireCode(t, bag, diagnostics.EExprBreak)
	// The loop itself is still checked into the HIR, and the break keeps no
	// value: the mistake is reported, not propagated as a half-lowered node.
	fn := findFunction(t, prog, "main")
	if fn == nil || fn.Body == nil || len(fn.Body.Stmts) != 1 {
		t.Fatalf("main's body does not hold the loop: %v", fn)
	}
	loop, ok := fn.Body.Stmts[0].(*ForStmt)
	if !ok {
		t.Fatalf("statement 0 is %T, want *ForStmt", fn.Body.Stmts[0])
	}
	if loop.Collect != nil {
		t.Fatalf("a statement `for` has a Collect binding, so it would collect values")
	}
}

// TestTrailingForDeliversABlocksValue pins the second spelling that consumes a
// loop's value: a `for` in *trailing* position inside a block whose value is a
// `Vec<T>` is promoted to the block's value, exactly as a trailing `match` and a
// trailing `if` already were. That is what makes a nested collection read
// naturally:
//
//	let rows = for i in 0..3 { for j in 0..=i { i * 10 + j } }
//
// The inner `for` is written in statement position (the parser cannot know the
// body's value is consumed) and is promoted here.
func TestTrailingForDeliversABlocksValue(t *testing.T) {
	src := `fn rows() -> Vec<i32> {
    for i in 0..3 { i * 2 }
}
fn main() {
    let rows = for i in 0..3 { for j in 0..=i { i * 10 + j } }
    println(len(rows))
}
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	// The declared spelling: the function body's value is the collecting loop.
	fn := findFunction(t, prog, "rows")
	if fn == nil || fn.Body == nil {
		t.Fatalf("function rows not found")
	}
	if _, ok := fn.Body.Expr.(*ForExpr); !ok {
		t.Fatalf("rows' body value is %T, want the promoted *ForExpr", fn.Body.Expr)
	}
	// The nested spelling: the outer loop's body value is the inner collecting
	// loop, so the outer loop collects a `Vec<i32>` per iteration.
	fe := mainForExpr(t, prog)
	if fe.Loop == nil || fe.Loop.Body == nil {
		t.Fatalf("the outer loop has no body")
	}
	if _, ok := fe.Loop.Body.Expr.(*ForExpr); !ok {
		t.Fatalf("the outer body's value is %T, want the inner *ForExpr", fe.Loop.Body.Expr)
	}
}

// TestTrailingForInANonVecBlockStaysAStatement is the near-miss: the promotion is
// gated on the block's declared value being a `Vec<T>`, so a `for` at the end of
// an `i32`-returning body keeps the diagnostic it had before this PRD (a
// return-type mismatch) instead of being read as a collection that yields
// nothing.
func TestTrailingForInANonVecBlockStaysAStatement(t *testing.T) {
	src := `fn f() -> i32 {
    for i in 0..3 { println(i) }
}
fn main() {
    println(f())
}
`
	prog, bag := analyze(t, src)
	for _, d := range bag.Errors() {
		if d.Code == diagnostics.EExprEmpty {
			t.Fatalf("a trailing statement `for` in an `i32` body was read as a collecting loop: %v", bag.Errors())
		}
	}
	fn := findFunction(t, prog, "f")
	if fn == nil || fn.Body == nil {
		t.Fatalf("function f not found")
	}
	if fn.Body.Expr != nil {
		t.Fatalf("f's body value is %T, want none (the loop stayed a statement)", fn.Body.Expr)
	}
	if len(fn.Body.Stmts) != 1 {
		t.Fatalf("f's body holds %d statements, want the one loop", len(fn.Body.Stmts))
	}
	loop, ok := fn.Body.Stmts[0].(*ForStmt)
	if !ok {
		t.Fatalf("f's statement 0 is %T, want *ForStmt", fn.Body.Stmts[0])
	}
	if loop.Collect != nil {
		t.Fatalf("the loop collects values in an `i32` body")
	}
}

// TestBlockExpressionInValuePositionDeliversATrailingIf pins the other half of
// "a block yields its last expression": a block that stands where a value is
// consumed delivers the value of a trailing `if` even though nothing declares the
// block's type. Without it `let pick = { if c { 1 } else { 2 } }` bound a `()`.
func TestBlockExpressionInValuePositionDeliversATrailingIf(t *testing.T) {
	src := `fn main() {
    let pick = { if 1 > 0 { 7 } else { 9 } }
    println(pick)
}
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	init := mainBodyLet(t, prog).Init
	be, ok := init.(*BlockExpr)
	if !ok {
		t.Fatalf("main's first `let` initializes to %T, want *BlockExpr", init)
	}
	if be.Block == nil || be.Block.Expr == nil {
		t.Fatalf("the block has no value, so the trailing `if` stayed a statement")
	}
	if _, ok := be.Block.Expr.(*IfExpr); !ok {
		t.Fatalf("the block's value is %T, want the trailing *IfExpr", be.Block.Expr)
	}
	if be.Ty == nil || be.Ty.Kind != TypeI32 {
		t.Fatalf("the block's type is %v, want i32 (the if's branch value)", be.Ty)
	}
}
