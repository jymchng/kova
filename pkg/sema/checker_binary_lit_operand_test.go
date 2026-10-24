package sema

import "testing"

// Tests for a *bare integer literal operand* beside a non-literal operand of the
// type the position declares.
//
// Goal #80 taught a constant integer expression to take the annotation, but only
// when every leaf was an unsuffixed literal. A *mixed* expression kept the
// ordinary operand typing, so the two spellings of one sum disagreed:
//
//	fn f(x: u8) -> i32 { let v: u8 = x + 1  ... }   // accepted: x is u8
//	fn f(x: u8) -> i32 { let v: u8 = 1 + x  ... }   // "cannot assign i32 to u8"
//
// `x + 1` was accepted because operandType(u8, i32) is nil and the expression is
// then typed as its *left* operand (u8); the mirrored `1 + x` was typed as its
// left operand too, which is the literal's i32 default, and the annotation was
// compared against that. The printed value therefore depended on the operand
// order.
//
// The rule now pinned here: when the position declares the integer type T and
// one operand is a bare unsuffixed integer literal whose sibling has exactly T,
// the literal is typed T. The sibling must be exactly T - a sibling of another
// type keeps the ordinary typing and the ordinary diagnostic - and a literal
// that does not fit T keeps its default so the precise range message is still
// produced. See checkBinaryOperands in checker_exprs.go.

// binaryLitExprInit returns the initialiser of the first `let` of the named
// function, asserted to be a *BinaryExpr.
func binaryLitExprInit(t *testing.T, src, fn string) *BinaryExpr {
	t.Helper()
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	be, ok := firstLetInit(t, prog, fn).(*BinaryExpr)
	if !ok {
		t.Fatalf("initialiser is not a *BinaryExpr")
	}
	return be
}

// TestBinaryLitOperandOrderSymmetric is the core regression: with `x: u8`, the
// two spellings `x + 1` and `1 + x` are both accepted and produce the *same*
// typing - the expression, both operands and the operand type are u8 - so the
// result no longer depends on the order the operands are written in.
func TestBinaryLitOperandOrderSymmetric(t *testing.T) {
	type shape struct {
		expr  TypeKind
		left  TypeKind
		right TypeKind
		oper  TypeKind
	}
	seen := map[string]shape{}
	for _, spelling := range []string{"x + 1", "1 + x"} {
		src := "fn f(x: u8) -> i32 {\n    let v: u8 = " + spelling + "\n    return 0\n}\n"
		be := binaryLitExprInit(t, src, "f")
		if be.Ty == nil || be.Ty.Kind != TypeU8 {
			t.Fatalf("`%s` typed the expression %v, want u8", spelling, be.Ty)
		}
		if lt := be.L.Type(); lt == nil || lt.Kind != TypeU8 {
			t.Fatalf("`%s` typed the left operand %v, want u8", spelling, lt)
		}
		if rt := be.R.Type(); rt == nil || rt.Kind != TypeU8 {
			t.Fatalf("`%s` typed the right operand %v, want u8", spelling, rt)
		}
		if be.OperandTy == nil || be.OperandTy.Kind != TypeU8 {
			t.Fatalf("`%s` computes its operands in %v, want u8", spelling, be.OperandTy)
		}
		seen[spelling] = shape{be.Ty.Kind, be.L.Type().Kind, be.R.Type().Kind, be.OperandTy.Kind}
	}
	if seen["x + 1"] != seen["1 + x"] {
		t.Errorf("`x + 1` types as %+v but `1 + x` types as %+v; the two spellings must agree",
			seen["x + 1"], seen["1 + x"])
	}
}

// TestBinaryLitOperandTakesSiblingType walks every built-in integer type: the
// bare literal beside a value of the declared type takes that type, in both
// operand orders.
func TestBinaryLitOperandTakesSiblingType(t *testing.T) {
	cases := []struct {
		ty   string
		kind TypeKind
	}{
		{"u8", TypeU8},
		{"u16", TypeU16},
		{"u32", TypeU32},
		{"u64", TypeU64},
		{"usize", TypeUSize},
		{"i8", TypeI8},
		{"i16", TypeI16},
		{"i32", TypeI32},
		{"i64", TypeI64},
	}
	for _, tc := range cases {
		for _, spelling := range []string{"x + 1", "1 + x"} {
			src := "fn f(x: " + tc.ty + ") -> i32 {\n    let v: " + tc.ty + " = " + spelling + "\n    return 0\n}\n"
			be := binaryLitExprInit(t, src, "f")
			if be.Ty == nil || be.Ty.Kind != tc.kind {
				t.Errorf("`let v: %s = %s` typed the expression %v, want %s", tc.ty, spelling, be.Ty, tc.ty)
			}
			if rt := be.R.Type(); rt == nil || rt.Kind != tc.kind {
				t.Errorf("`let v: %s = %s` typed the right operand %v, want %s", tc.ty, spelling, rt, tc.ty)
			}
		}
	}
}

// TestBinaryLitOperandDifferentSiblingKeepsDiagnostic is the first negative half:
// the literal takes the annotation only when its sibling already *has* that type.
// A sibling of another type keeps its own type, so the expression is still typed
// by the ordinary rules and the diagnostic names the real types - in both
// operand orders, so the rejection is symmetric too.
//
// The narrower-than-i32 sibling cases below are rejected in both operand orders
// with the *same* message: the literal takes the sibling's type in both orders
// (see binaryLitOperand), so `1 + x` and `x + 1` with `x: u16` both compute in
// u16 and both report "cannot assign u16 to u8". Only the source type the
// message names for a *wider* sibling still differs per order, because there the
// sibling is not the declared type at all.
func TestBinaryLitOperandDifferentSiblingKeepsDiagnostic(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			"literal first, i64 sibling",
			"fn f(y: i64) -> i32 {\n    let v: u8 = 1 + y\n    return 0\n}\n",
			"cannot assign i64 to u8",
		},
		{
			"literal second, i64 sibling",
			"fn f(y: i64) -> i32 {\n    let v: u8 = y + 1\n    return 0\n}\n",
			"cannot assign i64 to u8",
		},
		{
			"literal first, u16 sibling",
			"fn f(x: u16) -> i32 {\n    let v: u8 = 1 + x\n    return 0\n}\n",
			"cannot assign u16 to u8",
		},
		{
			"literal second, u16 sibling",
			"fn f(x: u16) -> i32 {\n    let v: u8 = x + 1\n    return 0\n}\n",
			"cannot assign u16 to u8",
		},
		{
			"suffixed sibling stays the sibling's type",
			"fn f() -> i32 {\n    let v: u8 = 1u32 + 2\n    return 0\n}\n",
			"cannot assign u32 to u8",
		},
	}
	for _, tc := range cases {
		_, bag := analyze(t, tc.src)
		requireErrorContaining(t, bag, tc.want)
	}
}

// TestBinaryLitOperandDoesNotFitKeepsRangeMessage is the second negative half:
// the literal is *offered* the annotation, and its own rule declines it when the
// value is not representable, so the precise range diagnostic survives in both
// operand orders instead of being replaced by "cannot assign i32 to u8".
func TestBinaryLitOperandDoesNotFitKeepsRangeMessage(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			"literal first",
			"fn f(x: u8) -> i32 {\n    let v: u8 = 300 + x\n    return 0\n}\n",
			"integer literal 300 does not fit in u8",
		},
		{
			"literal second",
			"fn f(x: u8) -> i32 {\n    let v: u8 = x + 300\n    return 0\n}\n",
			"integer literal 300 does not fit in u8",
		},
		{
			"negated literal cannot fit an unsigned target",
			"fn f(x: u8) -> i32 {\n    let v: u8 = -1 + x\n    return 0\n}\n",
			"integer literal -1 does not fit in u8",
		},
	}
	for _, tc := range cases {
		_, bag := analyze(t, tc.src)
		requireErrorContaining(t, bag, tc.want)
	}
}

// TestBinaryLitOperandNegatedLiteral pins that a literal written under a unary
// minus takes the annotation too, so `-5 + x` and `x + -5` agree with `x: i8`.
func TestBinaryLitOperandNegatedLiteral(t *testing.T) {
	for _, spelling := range []string{"-5 + x", "x + -5"} {
		src := "fn f(x: i8) -> i32 {\n    let v: i8 = " + spelling + "\n    return 0\n}\n"
		be := binaryLitExprInit(t, src, "f")
		if be.Ty == nil || be.Ty.Kind != TypeI8 {
			t.Errorf("`let v: i8 = %s` typed the expression %v, want i8", spelling, be.Ty)
		}
	}
}

// TestBinaryLitOperandSuffixedSiblingRetypesTheBareOne pins the direction of the
// rule: a *suffixed* literal is never re-typed from the annotation (it states its
// own type), but it can be the sibling a bare literal takes its type from, so
// `1u8 + 2` and `1 + 2u8` both compute in u8.
func TestBinaryLitOperandSuffixedSiblingRetypesTheBareOne(t *testing.T) {
	for _, spelling := range []string{"1u8 + 2", "1 + 2u8"} {
		src := "fn f() -> i32 {\n    let v: u8 = " + spelling + "\n    return 0\n}\n"
		be := binaryLitExprInit(t, src, "f")
		if be.Ty == nil || be.Ty.Kind != TypeU8 {
			t.Errorf("`let v: u8 = %s` typed the expression %v, want u8", spelling, be.Ty)
		}
	}
}

// TestBinaryLitOperandKeepsMixedWidthPromotion pins that goal #29's promotion is
// untouched and that the new rule does not invent a wider annotation: with
// `x: i32` and an `i64` annotation the sibling is *not* the declared type, so the
// literal keeps its i32 default, the expression is i32 and the value is widened
// at the boundary exactly as before. `i32 + i64` is still i64.
func TestBinaryLitOperandKeepsMixedWidthPromotion(t *testing.T) {
	src := "fn f(x: i32) -> i64 {\n    let v: i64 = 1 + x\n    return v\n}\n"
	be := binaryLitExprInit(t, src, "f")
	if be.Ty == nil || be.Ty.Kind != TypeI32 {
		t.Errorf("`let v: i64 = 1 + x` with `x: i32` typed the expression %v, want i32 (the ordinary rules)", be.Ty)
	}
	if rt := be.R.Type(); rt == nil || rt.Kind != TypeI32 {
		t.Errorf("the literal operand kept %v, want i32 (the annotation must not retype it here)", rt)
	}

	promoted := binaryLitExprInit(t, "fn f(a: i32, b: i64) -> i64 {\n    let c = a + b\n    return c\n}\n", "f")
	if promoted.Ty == nil || promoted.Ty.Kind != TypeI64 {
		t.Errorf("`a + b` (i32 + i64) typed %v, want i64", promoted.Ty)
	}
}

// TestBinaryLitOperandAnnotatedPositions pins that the rule is the *declared
// type's* rule and therefore reaches every annotated position that threads a
// type into the expression: a call argument, a declared return type and an
// annotated array element.
func TestBinaryLitOperandAnnotatedPositions(t *testing.T) {
	argSrc := "fn take(u: u8) -> i32 {\n    return 0\n}\n\nfn f(x: u8) -> i32 {\n    return take(1 + x)\n}\n"
	if _, bag := analyze(t, argSrc); len(bag.All()) != 0 {
		t.Errorf("`take(1 + x)` with `x: u8` reported %v, want no diagnostics", allMessages(bag))
	}

	retSrc := "fn g(x: u8) -> u8 {\n    1 + x\n}\n"
	prog, bag := analyze(t, retSrc)
	requireNoErrors(t, bag)
	var body *Block
	for _, f := range prog.Modules[0].Functions {
		if f.Name == "g" {
			body = f.Body
		}
	}
	if body == nil || body.Expr == nil || body.Expr.Type() == nil || body.Expr.Type().Kind != TypeU8 {
		t.Fatalf("the trailing `1 + x` of a `-> u8` function is not typed u8")
	}

	arrSrc := "fn f(x: u8) -> i32 {\n    let a: [u8; 2] = [1 + x, 2]\n    return 0\n}\n"
	prog, bag = analyze(t, arrSrc)
	requireNoErrors(t, bag)
	arr, ok := firstLetInit(t, prog, "f").(*ArrayLit)
	if !ok {
		t.Fatalf("initialiser is not an *ArrayLit")
	}
	if arr.Ty == nil || arr.Ty.Elem == nil || arr.Ty.Elem.Kind != TypeU8 {
		t.Fatalf("array element type = %v, want u8", arr.Ty)
	}
}
