package sema

import "testing"

// Tests for a *constant integer expression* written in a position whose integer
// type is already declared.
//
// The retyping rule for a bare literal (intLitTakesAnnotation) did not reach a
// composite expression: `let u: u8 = 1 + 2` lowered both operands at the i32
// default and the annotation was then compared with that default by the general
// assignability rule, so it was rejected with "cannot assign i32 to u8" although
// the value fits. The declared type now types a constant integer expression
// whose every leaf is an unsuffixed literal it can represent (see
// checker_constint.go), and a folded result the annotation cannot represent is
// reported instead of being wrapped.
//
// Only constants are retyped: an expression with a non-literal operand, or one
// with a leaf the annotation cannot represent, keeps its ordinary operand typing
// and its ordinary diagnostics, which is what keeps mixed-width promotion and
// the per-literal range messages untouched.

// annotatedExprInit returns the initialiser of the first `let` of the named
// function, asserted to be a *BinaryExpr.
func annotatedExprInit(t *testing.T, src, fn string) *BinaryExpr {
	t.Helper()
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	init := firstLetInit(t, prog, fn)
	be, ok := init.(*BinaryExpr)
	if !ok {
		t.Fatalf("initialiser is %T, want *BinaryExpr", init)
	}
	return be
}

// TestAnnotatedConstIntExprTakesAnnotation is the core regression: a constant
// integer expression in an annotated `let` is accepted and every operand - as
// well as the expression itself - carries the declared type.
func TestAnnotatedConstIntExprTakesAnnotation(t *testing.T) {
	cases := []struct {
		annotation string
		expr       string
		want       TypeKind
	}{
		{"u8", "1 + 2", TypeU8},
		{"u16", "1 + 2", TypeU16},
		{"u32", "1 * 2", TypeU32},
		{"u64", "1 + 2", TypeU64},
		{"usize", "1 + 2", TypeUSize},
		{"i8", "-5 + 2", TypeI8},
		{"i16", "100 + 200", TypeI16},
		{"i32", "1 + 2", TypeI32},
		{"i64", "1 + 2", TypeI64},
	}
	for _, tc := range cases {
		src := "fn f() -> i32 {\n    let v: " + tc.annotation + " = " + tc.expr + "\n    return 0\n}\n"
		be := annotatedExprInit(t, src, "f")
		if be.Ty == nil || be.Ty.Kind != tc.want {
			t.Errorf("`let v: %s = %s` typed the expression %v, want %s", tc.annotation, tc.expr, be.Ty, tc.annotation)
		}
		if lt := be.L.Type(); lt == nil || lt.Kind != tc.want {
			t.Errorf("`let v: %s = %s` typed the left operand %v, want %s", tc.annotation, tc.expr, lt, tc.annotation)
		}
		if rt := be.R.Type(); rt == nil || rt.Kind != tc.want {
			t.Errorf("`let v: %s = %s` typed the right operand %v, want %s", tc.annotation, tc.expr, rt, tc.annotation)
		}
	}
}

// TestAnnotatedConstIntExprPrecedenceNested pins that a nested constant takes
// the annotation at every level: `1 + 2 * 3` is 7 as a u8, and the inner `2 * 3`
// is a u8 too (so the whole expression is computed in the declared type rather
// than widened at the store).
func TestAnnotatedConstIntExprPrecedenceNested(t *testing.T) {
	src := "fn f() -> i32 {\n    let v: u8 = 1 + 2 * 3\n    return 0\n}\n"
	be := annotatedExprInit(t, src, "f")
	if be.Ty == nil || be.Ty.Kind != TypeU8 {
		t.Fatalf("expression type = %v, want u8", be.Ty)
	}
	inner, ok := be.R.(*BinaryExpr)
	if !ok {
		t.Fatalf("right operand is %T, want the nested *BinaryExpr 2 * 3", be.R)
	}
	if inner.Ty == nil || inner.Ty.Kind != TypeU8 {
		t.Fatalf("nested expression type = %v, want u8", inner.Ty)
	}
}

// TestAnnotatedConstIntExprArrayElement pins the same rule reached through an
// annotated array literal, whose element is an expression rather than a literal.
func TestAnnotatedConstIntExprArrayElement(t *testing.T) {
	src := "fn f() -> i32 {\n    let b: [u8; 2] = [1 + 1, 2]\n    return 0\n}\n"
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	arr, ok := firstLetInit(t, prog, "f").(*ArrayLit)
	if !ok {
		t.Fatalf("initialiser is not an *ArrayLit")
	}
	if arr.Ty == nil || arr.Ty.Elem == nil || arr.Ty.Elem.Kind != TypeU8 {
		t.Fatalf("array element type = %v, want u8", arr.Ty)
	}
}

// TestAnnotatedConstIntExprReturnPosition pins the rule in a function whose
// declared return type is the annotation and whose body is the constant.
func TestAnnotatedConstIntExprReturnPosition(t *testing.T) {
	src := "fn g() -> u8 {\n    1 + 2\n}\n"
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	var body *Block
	for _, f := range prog.Modules[0].Functions {
		if f.Name == "g" {
			body = f.Body
		}
	}
	if body == nil || body.Expr == nil {
		t.Fatalf("no trailing expression for g")
	}
	if body.Expr.Type() == nil || body.Expr.Type().Kind != TypeU8 {
		t.Fatalf("trailing expression type = %v, want u8", body.Expr.Type())
	}
}

// TestAnnotatedConstIntExprOverflowReported is the negative half: a folded value
// the annotation cannot represent is reported - naming the value - rather than
// being wrapped to the target width (200 + 100 as a u8 would store 44).
func TestAnnotatedConstIntExprOverflowReported(t *testing.T) {
	cases := []struct {
		expr string
		want string
	}{
		{"let v: u8 = 200 + 100", "integer expression evaluates to 300, which does not fit in u8"},
		{"let v: u8 = 1 << 8", "integer expression evaluates to 256, which does not fit in u8"},
		{"let v: i8 = 100 + 100", "integer expression evaluates to 200, which does not fit in i8"},
		{"let v: u32 = 4000000000 + 400000000", "integer expression evaluates to 4400000000, which does not fit in u32"},
	}
	for _, tc := range cases {
		src := "fn f() -> i32 {\n    " + tc.expr + "\n    return 0\n}\n"
		_, bag := analyze(t, src)
		requireErrorContaining(t, bag, tc.want)
	}
}

// TestAnnotatedConstIntExprLeafOutOfRangeUnchanged keeps the per-literal rule: a
// leaf the annotation cannot represent is *not* retyped (only the value of the
// whole constant is checked), so the expression keeps its ordinary typing and
// the ordinary assignability diagnostic rather than being silently narrowed.
func TestAnnotatedConstIntExprLeafOutOfRangeUnchanged(t *testing.T) {
	src := "fn f() -> i32 {\n    let v: u8 = 300 - 100\n    return 0\n}\n"
	_, bag := analyze(t, src)
	requireErrorContaining(t, bag, "cannot assign i32 to u8")
}

// TestAnnotatedConstIntExprKeepsMixedWidthPromotion pins that goal #29's
// promotion rules are untouched: an expression with a non-literal operand keeps
// its own typing, so `i32 + i64` is still i64 and no annotation is invented.
func TestAnnotatedConstIntExprKeepsMixedWidthPromotion(t *testing.T) {
	src := "fn f(a: i32, b: i64) -> i64 {\n    let c = a + b\n    return c\n}\n"
	be := annotatedExprInit(t, src, "f")
	if be.Ty == nil || be.Ty.Kind != TypeI64 {
		t.Fatalf("`a + b` (i32 + i64) typed %v, want i64", be.Ty)
	}
}

// TestAnnotatedConstIntExprSuffixedLeafNotRetyped pins that an explicit suffix
// still wins: `let v: u8 = 1u32 + 2` is not a constant the annotation may type,
// so it stays the ordinary assignability error.
func TestAnnotatedConstIntExprSuffixedLeafNotRetyped(t *testing.T) {
	src := "fn f() -> i32 {\n    let v: u8 = 1u32 + 2\n    return 0\n}\n"
	_, bag := analyze(t, src)
	requireErrorContaining(t, bag, "cannot assign u32 to u8")
}
