package sema

import "testing"

// Tests for the *modular-negation* half of the annotated constant integer
// expression rule (see checker_constint.go).
//
// The annotated-expression rule types a constant integer expression whose every
// leaf the annotation can represent. A negated leaf is the one leaf an unsigned
// annotation cannot represent as a value: -2 is not a u8. The expression is
// computed modulo the type's width, so -2 + 3 is 1 as a u8 (254 + 3 = 257 = 1
// mod 256) - exactly the folded value - and the annotation therefore types the
// negated leaf too (checkUnary), instead of leaving both operands at the i32
// default and blaming the assignment ("cannot assign i32 to u8", the pre-fix
// behaviour). Only operators congruent modulo the width take part: /, % and >>
// keep the ordinary typing and the ordinary diagnostic, because there the value
// the backend computes can differ from the folded value.
//
// The same equivalence is what lets a nested operand's own value go unchecked:
// only the folded value of the *annotated position* is range-checked, so the
// -2 intermediate of `let v: u32 = -1 - 1 + 4` (whose result 2 fits) is not an
// error. A non-modular expression keeps the strict per-intermediate check,
// because there the intermediate really is observable.

// TestAnnotatedConstIntExprUnsignedNegatedLeafAccepted is the core regression:
// an expression with a negated leaf under an unsigned annotation is accepted
// and every operand takes the declared type.
func TestAnnotatedConstIntExprUnsignedNegatedLeafAccepted(t *testing.T) {
	cases := []struct {
		annotation string
		expr       string
		want       TypeKind
	}{
		{"u8", "-2 + 3", TypeU8},
		{"u8", "3 + -2", TypeU8},
		{"u8", "-1 + (1 << 3)", TypeU8},
		{"u16", "2 * -3 + 10", TypeU16},
		{"u32", "-1 - 1 + 4", TypeU32},
		{"u64", "-1 + 2", TypeU64},
		{"usize", "-1 + 1", TypeUSize},
		{"i8", "100 * 2 - 100", TypeI8},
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

// TestAnnotatedConstIntExprNegatedLeafCarriesTargetBitPattern pins *how* the
// negated leaf is typed: the unary minus is a value of the annotation and its
// inner literal is typed there too, so the backend emits `sub i8 0, 2` (the u8
// 254) rather than a negated i32 that would be re-interpreted at the store.
func TestAnnotatedConstIntExprNegatedLeafCarriesTargetBitPattern(t *testing.T) {
	src := "fn f() -> i32 {\n    let v: u8 = -2 + 3\n    return 0\n}\n"
	be := annotatedExprInit(t, src, "f")
	neg, ok := be.L.(*UnaryExpr)
	if !ok {
		t.Fatalf("left operand is %T, want the *UnaryExpr -2", be.L)
	}
	if neg.Op != "-" {
		t.Fatalf("left operand operator is %q, want '-'", neg.Op)
	}
	if neg.Ty == nil || neg.Ty.Kind != TypeU8 {
		t.Fatalf("negated leaf type = %v, want u8", neg.Ty)
	}
	inner, ok := neg.X.(*IntLit)
	if !ok {
		t.Fatalf("negated leaf operand is %T, want *IntLit", neg.X)
	}
	if inner.Ty == nil || inner.Ty.Kind != TypeU8 {
		t.Fatalf("inner literal type = %v, want u8", inner.Ty)
	}
	if inner.Mag() != 2 {
		t.Fatalf("inner literal magnitude = %d, want 2", inner.Mag())
	}
}

// TestAnnotatedConstIntExprNegatedResultOutOfRange is the negative half: the
// negated leaf takes the annotation, but a folded value the annotation cannot
// represent is still reported - naming the value - instead of falling back to
// the assignability diagnostic the unfolded path produced.
func TestAnnotatedConstIntExprNegatedResultOutOfRange(t *testing.T) {
	cases := []struct {
		expr string
		want string
	}{
		{"let v: u8 = -2 + 1", "integer expression evaluates to -1, which does not fit in u8"},
		{"let v: u16 = 2 * -3", "integer expression evaluates to -6, which does not fit in u16"},
		{"let v: u8 = 2 * -1", "integer expression evaluates to -2, which does not fit in u8"},
	}
	for _, tc := range cases {
		src := "fn f() -> i32 {\n    " + tc.expr + "\n    return 0\n}\n"
		_, bag := analyze(t, src)
		requireErrorContaining(t, bag, tc.want)
	}
}

// TestAnnotatedConstIntExprNegatedSingleLiteralUnchanged keeps the leaf rule: a
// *bare* negated literal is not a constant expression, so it is not retyped at
// an unsigned annotation and keeps the precise per-literal diagnostic.
func TestAnnotatedConstIntExprNegatedSingleLiteralUnchanged(t *testing.T) {
	src := "fn f() -> i32 {\n    let v: u8 = -1\n    return 0\n}\n"
	_, bag := analyze(t, src)
	requireErrorContaining(t, bag, "integer literal -1 does not fit in u8")
}

// TestAnnotatedConstIntExprNonModularNegationUnchanged pins that /, % and >>
// keep the ordinary typing and diagnostic: as a u8 the operands of `-4 / -1`
// are 252 and 255, so the computed value is 0, not the folded 4.
func TestAnnotatedConstIntExprNonModularNegationUnchanged(t *testing.T) {
	cases := []string{
		"let v: u8 = -4 / -1",
		"let v: u8 = -4 % 3",
		"let v: u8 = (-8 >> 1) + 9",
	}
	for _, expr := range cases {
		src := "fn f() -> i32 {\n    " + expr + "\n    return 0\n}\n"
		_, bag := analyze(t, src)
		requireErrorContaining(t, bag, "cannot assign i32 to u8")
	}
}

// TestAnnotatedConstIntExprNestedIntermediateNotChecked is the regression for a
// multi-operator expression with a negative intermediate: the annotated
// position's folded value is what has to fit, and a nested operand of a
// modular expression is an unobservable intermediate, so `-1 - 1 + 4` (2) is
// accepted although its nested `-1 - 1` folds to -2.
func TestAnnotatedConstIntExprNestedIntermediateNotChecked(t *testing.T) {
	cases := []struct {
		annotation string
		expr       string
	}{
		{"u32", "-1 - 1 + 4"},
		{"u16", "2 * -3 + 10"},
		{"u8", "250 + 10 - 5"},
		{"i8", "100 * 2 - 100"},
	}
	for _, tc := range cases {
		src := "fn f() -> i32 {\n    let v: " + tc.annotation + " = " + tc.expr + "\n    return 0\n}\n"
		prog, bag := analyze(t, src)
		requireNoErrors(t, bag)
		be, ok := firstLetInit(t, prog, "f").(*BinaryExpr)
		if !ok {
			t.Fatalf("`let v: %s = %s` initialiser is not a *BinaryExpr", tc.annotation, tc.expr)
		}
		if be.Ty == nil {
			t.Errorf("`let v: %s = %s` left the expression untyped", tc.annotation, tc.expr)
		}
	}
}

// TestAnnotatedConstIntExprNestedIntermediateCheckedWhenNonModular keeps the
// strict check where the intermediate *is* observable: `(200 + 100) / 3`
// computes 44 / 3 = 14 in a u8, not the folded 100, so the nested 300 is still
// reported.
func TestAnnotatedConstIntExprNestedIntermediateCheckedWhenNonModular(t *testing.T) {
	src := "fn f() -> i32 {\n    let v: u8 = (200 + 100) / 3\n    return 0\n}\n"
	_, bag := analyze(t, src)
	requireErrorContaining(t, bag, "integer expression evaluates to 300, which does not fit in u8")
}
