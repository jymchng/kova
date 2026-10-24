package sema

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Tests for `if`/`else` used as a value.
//
// An `if` in value position used to be lowered by the parser to a *statement*
// inside a synthetic block, so the if had no value at all: both
//
//	let v: dyn Shape = if n == 0 { Circle { r: 2 } } else { Circle { r: 3 } }
//	let x: i32      = if n == 0 { 1 } else { 2 }
//
// were reported as `cannot assign () to dyn Shape` / `cannot assign () to i32`,
// and the unannotated `let x = if .. { .. } else { .. }` silently typed x as
// `()` and emitted ill-typed LLVM IR. The parser now builds a real
// `*ast.IfExpr` in value position and the checker unifies the branches at the
// declared type, coercing each one with tryCoerce before the phi (see
// pkg/sema/checker_ifs.go). Pinned executably by
// tests/integration/test_if_value_dyn_trait.kova,
// test_if_value_dyn_trait_mismatch.kova, test_if_value_int.kova and
// test_if_value_no_else.kova.

const ifShapePrelude = `
trait Shape { fn area(self) -> i32; }
struct Circle { r: i32 }
struct Square { s: i32 }
impl Shape for Circle { fn area(self) -> i32 { return self.r * self.r * 3; } }
impl Shape for Square { fn area(self) -> i32 { return self.s * self.s; } }
`

// findFn returns the analysed function with the given name (searching every
// module), so a test can inspect its lowered body.
func findFn(t *testing.T, prog *Program, name string) *Function {
	t.Helper()
	if prog == nil {
		t.Fatalf("no program")
	}
	for _, m := range prog.Modules {
		for _, fn := range m.Functions {
			if fn.Name == name {
				return fn
			}
		}
	}
	t.Fatalf("function %q not found", name)
	return nil
}

// letExpr returns the HIR initialiser and type of the n-th `let` in the body of
// the function named fnName, so a test can assert the expression's type.
func letExpr(t *testing.T, prog *Program, fnName string, n int) (Expr, *Type) {
	t.Helper()
	fn := findFn(t, prog, fnName)
	if fn.Body == nil {
		t.Fatalf("function %q has no body", fn.Name)
	}
	var seen int
	for _, st := range fn.Body.Stmts {
		ls, ok := st.(*LetStmt)
		if !ok {
			continue
		}
		if seen == n {
			return ls.Init, ls.Ty
		}
		seen++
	}
	t.Fatalf("no let statement #%d in %q", n, fnName)
	return nil, nil
}

// TestIfValueIntIsAnExpression: an annotated if is typed as the annotation and
// both branches yield that type, so the value can be used.
func TestIfValueIntIsAnExpression(t *testing.T) {
	src := `fn main() {
    let n = 0
    let x: i32 = if n == 0 { 1 } else { 2 }
    println(x + 1)
}
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	init, ty := letExpr(t, prog, "main", 1)
	if ty == nil || ty.Kind != TypeI32 {
		t.Fatalf("let type = %s, want i32", ty)
	}
	ie, ok := init.(*IfExpr)
	if !ok {
		t.Fatalf("initialiser is %T, want *IfExpr", init)
	}
	if ie.Ty == nil || ie.Ty.Kind != TypeI32 {
		t.Fatalf("if type = %s, want i32", ie.Ty)
	}
}

// TestIfValueUnannotatedInfersBranchType: without an annotation the branches
// still determine the value rather than leaving it `()`.
func TestIfValueUnannotatedInfersBranchType(t *testing.T) {
	src := `fn main() {
    let n = 1
    let x = if n == 0 { 1 } else { 2 }
    println(x + 1)
}
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	_, ty := letExpr(t, prog, "main", 1)
	if ty == nil || ty.Kind != TypeI32 {
		t.Fatalf("let type = %s, want i32 (unannotated if expressions must infer)", ty)
	}
}

// TestIfValueDynTraitMixedBranches: two *different* concrete implementors of the
// declared trait object unify at `dyn Shape` and each branch is boxed, which is
// the reported reproduction.
func TestIfValueDynTraitMixedBranches(t *testing.T) {
	src := ifShapePrelude + `
fn pick(n: i32) -> dyn Shape {
    let v: dyn Shape = if n == 0 { Circle { r: 2 } } else { Square { s: 3 } }
    return v
}
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	init, ty := letExpr(t, prog, "pick", 0)
	if ty == nil || ty.Kind != TypeTraitObj {
		t.Fatalf("let type = %s, want dyn Shape", ty)
	}
	ie, ok := init.(*IfExpr)
	if !ok {
		t.Fatalf("initialiser is %T, want *IfExpr", init)
	}
	if ie.Ty == nil || ie.Ty.Kind != TypeTraitObj || ie.Ty.Trait == nil || ie.Ty.Trait.Name != "Shape" {
		t.Fatalf("if type = %s, want dyn Shape", ie.Ty)
	}
	// Both branches must carry the boxing conversion, otherwise the emitter
	// stores a bare struct into the fat-pointer slot.
	if _, ok := ie.Then.Expr.(*CoerceExpr); !ok {
		t.Fatalf("then branch is %T, want *CoerceExpr (concrete -> dyn Trait)", ie.Then.Expr)
	}
	if _, ok := ie.Else.Expr.(*CoerceExpr); !ok {
		t.Fatalf("else branch is %T, want *CoerceExpr (concrete -> dyn Trait)", ie.Else.Expr)
	}
}

// TestIfValueDynTraitSameBranchType: branches of the same concrete type are
// still delivered as the declared trait object, so the value can be used as
// `dyn Shape` (the goal's first reproduction).
func TestIfValueDynTraitSameBranchType(t *testing.T) {
	src := ifShapePrelude + `
fn make(n: i32) -> dyn Shape {
    let v: dyn Shape = if n == 0 { Circle { r: 2 } } else { Circle { r: 3 } }
    return v
}
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	init, ty := letExpr(t, prog, "make", 0)
	if ty == nil || ty.Kind != TypeTraitObj {
		t.Fatalf("let type = %s, want dyn Shape", ty)
	}
	if got := init.Type(); got == nil || got.Kind != TypeTraitObj {
		t.Fatalf("initialiser type = %s, want dyn Shape", got)
	}
}

// TestIfValueElseIfChain: an `else if` chain is a single value, with each link
// unified at the declared type.
func TestIfValueElseIfChain(t *testing.T) {
	src := `fn main() {
    let n = 2
    let x: i32 = if n == 0 { 1 } else if n == 1 { 2 } else { 3 }
    println(x)
}
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	_, ty := letExpr(t, prog, "main", 1)
	if ty == nil || ty.Kind != TypeI32 {
		t.Fatalf("let type = %s, want i32", ty)
	}
}

// TestIfValueMismatchedBranchesReported: two branches that share no type and
// cannot be delivered at the declared one are reported at the offending branch
// with a real diagnostic instead of `cannot assign () to <unknown>`.
func TestIfValueMismatchedBranchesReported(t *testing.T) {
	src := `fn main() {
    let n = 0
    let x: i32 = if n == 0 { 1 } else { "s" }
    println(x)
}
`
	_, bag := analyze(t, src)
	errs := bag.Errors()
	if len(errs) == 0 {
		t.Fatalf("expected an error, got none: %v", bag.All())
	}
	if want := "if/else branches have mismatched types"; !strings.Contains(errs[0].Message, want) {
		t.Fatalf("error = %q, want it to contain %q", errs[0].Message, want)
	}
	if errs[0].Span.Start.Line == 0 {
		t.Fatalf("diagnostic has no source span: %+v", errs[0])
	}
}

// TestIfValueDynTraitRejectsNonImplementor: a branch that neither is nor
// converts to the declared trait object is reported, naming both sides.
func TestIfValueDynTraitRejectsNonImplementor(t *testing.T) {
	src := ifShapePrelude + `
fn main() {
    let n = 0
    let v: dyn Shape = if n == 0 { Circle { r: 2 } } else { 5 }
    println(v.area())
}
`
	_, bag := analyze(t, src)
	if want := "if/else branches have mismatched types"; !containsError(bag, want) {
		t.Fatalf("expected an error containing %q, got: %v", want, bag.All())
	}
}

// TestIfWithoutElseHasNoValue: `if c { 1 }` is `()` in value position, so it is
// reported at the declaration instead of silently becoming an i32.
func TestIfWithoutElseHasNoValue(t *testing.T) {
	src := `fn main() {
    let n = 3
    let x: i32 = if n == 5 { 1 }
    println(x)
}
`
	_, bag := analyze(t, src)
	if want := "cannot assign () to i32"; !containsError(bag, want) {
		t.Fatalf("expected an error containing %q, got: %v", want, bag.All())
	}
}

// TestIfStatementStillDiscardsValue: an `if` used as a statement keeps its old
// behaviour - the branches are still checked but their values are discarded, so
// a `()`-returning function body ending in one stays accepted.
func TestIfStatementStillDiscardsValue(t *testing.T) {
	src := `fn f() {
    let n = 1
    if n == 1 { 7 } else { 8 }
}
fn main() {
    f()
    println(0)
}
`
	if _, bag := analyze(t, src); len(bag.Errors()) != 0 {
		t.Fatalf("expected no errors, got: %v", bag.All())
	}
}

// TestIfValueTrailingInFnBody: a function body that *ends* in an if/else
// delivers the if's value, so the branches unify at the declared return type
// (the if is a statement there, not an expression).
func TestIfValueTrailingInFnBody(t *testing.T) {
	src := ifShapePrelude + `
fn make(n: i32) -> dyn Shape {
    if n == 0 { Circle { r: 2 } } else { Square { s: 3 } }
}
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	fn := findFn(t, prog, "make")
	if fn.Body == nil || fn.Body.Expr == nil {
		t.Fatalf("trailing if was not lowered to the body's value: %+v", fn.Body)
	}
	ie, ok := fn.Body.Expr.(*IfExpr)
	if !ok {
		t.Fatalf("body value is %T, want *IfExpr", fn.Body.Expr)
	}
	if ie.Ty == nil || ie.Ty.Kind != TypeTraitObj {
		t.Fatalf("trailing if type = %s, want dyn Shape", ie.Ty)
	}
}

// TestIfValueTrailingInReturningFnBody: a body whose trailing if diverges in
// both branches keeps the statement form (no value to deliver).
func TestIfValueTrailingInReturningFnBody(t *testing.T) {
	src := ifShapePrelude + `
fn make(n: i32) -> dyn Shape {
    if n == 0 { return Circle { r: 2 }; } else { return Square { s: 3 }; }
}
`
	if _, bag := analyze(t, src); len(bag.Errors()) != 0 {
		t.Fatalf("expected no errors, got: %v", bag.All())
	}
}

// TestIfValueWidensIntegerBranches: the emitter widens at the phi, so branches
// of a narrower width are accepted for a wider declared type (and the literal
// keeps its own type).
func TestIfValueWidensIntegerBranches(t *testing.T) {
	src := `fn main() {
    let n = 0
    let x: i64 = if n == 0 { 1 } else { 2 }
    println(x + 1)
}
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	init, ty := letExpr(t, prog, "main", 1)
	if ty == nil || ty.Kind != TypeI64 {
		t.Fatalf("let type = %s, want i64", ty)
	}
	if got := init.Type(); got == nil || got.Kind != TypeI64 {
		t.Fatalf("if type = %s, want i64", got)
	}
}

// TestIfValueConditionMustBeBool: the condition of an if used as a value is
// checked like the statement spelling's.
func TestIfValueConditionMustBeBool(t *testing.T) {
	src := `fn main() {
    let x: i32 = if 1 { 1 } else { 2 }
    println(x)
}
`
	_, bag := analyze(t, src)
	if !containsError(bag, "if condition must be bool") {
		t.Fatalf("expected an if-condition error, got: %v", bag.All())
	}
}

// TestIfValueLiteralFitReachable: an `if` used as a value lands its branch's
// value in the slot the whole if lands in - exactly like a match arm's body -
// so the *literal*-fit rule applies to a branch too.
//
// This was the last unreachable piece of the value form (goal #67): the parser
// built the `*ast.IfExpr` and the branches were typed and joined, but
// `forEachLitMisfit` did not walk into the branches, so a branch literal was
// never compared with the declared type. The two spellings were then wrong in
// different ways - the `let` reported the generic `cannot assign i64 to i32`
// (naming no literal, because the branches join at the wider i64) and the
// `-> i32` return *accepted* the if and let the backend truncate the literal
// silently, while the `match` spelling of the same program already reported the
// literal.
func TestIfValueLiteralFitReachable(t *testing.T) {
	positive := []struct {
		name string
		src  string
	}{
		{"fitting branch literals in an annotated let",
			"fn main() {\n    let c = true\n    let x: i32 = if c { 1 } else { 2 }\n    println(x)\n}\n"},
		{"wide literal fits the wide annotation",
			"fn main() {\n    let c = true\n    let x: i64 = if c { 9000000000 } else { 1 }\n    println(x)\n}\n"},
		{"block spelling with fitting literals",
			"fn main() {\n    let x: i32 = { if true { 1 } else { 2 } }\n    println(x)\n}\n"},
	}
	for _, c := range positive {
		t.Run(c.name, func(t *testing.T) {
			_, bag := analyze(t, c.src)
			requireNoErrors(t, bag)
		})
	}

	negative := []struct {
		name string
		src  string
		want string
	}{
		{"annotated let names the literal",
			"fn main() {\n    let c = true\n    let x: i32 = if c { 9000000000 } else { 1 }\n    println(x)\n}\n",
			"integer literal 9000000000 does not fit in i32"},
		{"declared return names the literal (used to be silently truncated)",
			"fn f(c: bool) -> i32 {\n    return if c { 9000000000 } else { 1 }\n}\nfn main() { println(f(true)) }\n",
			"integer literal 9000000000 does not fit in i32"},
		{"narrower annotation names the literal",
			"fn main() {\n    let c = true\n    let x: i8 = if c { 9000000000 } else { 1 }\n    println(x)\n}\n",
			"integer literal 9000000000 does not fit in i8"},
		{"block expression names the literal",
			"fn main() {\n    let x: i8 = { 9000000000 }\n    println(x)\n}\n",
			"integer literal 9000000000 does not fit in i8"},
	}
	for _, c := range negative {
		t.Run(c.name, func(t *testing.T) {
			_, bag := analyze(t, c.src)
			if !containsError(bag, c.want) {
				t.Fatalf("expected an error containing %q, got: %v", c.want, bag.All())
			}
		})
	}
}

// TestIfValueWithoutElseStillHasNoValue pins the boundary of the walk above: an
// `if` with no else branch has no value of its own (its then-branch value is
// discarded, exactly as in statement position), so there is no slot for the
// branch literal to land in and the literal rule must not fire. The program
// keeps the old "the declaration cannot take a unit" diagnostic.
func TestIfValueWithoutElseStillHasNoValue(t *testing.T) {
	src := "fn main() {\n    let c = true\n    let x: i32 = if c { 9000000000 }\n    println(x)\n}\n"
	_, bag := analyze(t, src)
	if !containsError(bag, "cannot assign () to i32") {
		t.Fatalf("expected \"cannot assign () to i32\", got: %v", bag.All())
	}
	if containsError(bag, "does not fit") {
		t.Fatalf("a valueless if must not report a literal-fit error, got: %v", bag.All())
	}
}

// containsError reports whether the bag holds an error containing substr.
func containsError(bag *diagnostics.Bag, substr string) bool {
	for _, d := range bag.Errors() {
		if strings.Contains(d.Message, substr) {
			return true
		}
	}
	return false
}
