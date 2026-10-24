package sema

import "testing"

// Tests for the *widening* half of the binary literal-operand rule: a bare
// unsuffixed integer literal beside a *wider* non-literal operand takes that
// operand's type, even when no annotation declares it.
//
// Goal #100 pinned the annotation-directed half - `let a: u8 = 1 + x` takes u8
// because the position declares it. That rule needs an annotation, so the
// natural spelling of a boundary comparison had none: in
// `println(i64::MAX > 0)` the wide operand typed as i64 while the `0` kept its
// i32 default, and checkBinary's sibling rule then rejected the *wide* operand
// with `integer literal 9223372036854775807 does not fit in i32` - a misleading
// message, since the wide operand's own type already had room for both values.
// The literal spelling `9223372036854775807 > 0` was rejected identically, so
// the defect was the sibling rule, not the constant resolution.
//
// The rule now pinned here: with no usable declared type, the literal takes the
// sibling operand's own integer type - wider or narrower alike - so the two
// spellings of one operation agree whichever side the literal is written on. A
// literal that genuinely does not fit the sibling keeps its default, so the
// precise range diagnostic survives. See checkBinaryOperands and
// binaryLitOperand in checker_exprs.go.

// widenBinaryInit returns the initialiser of the first `let` of the named
// function, asserted to be a *BinaryExpr, for a source with no diagnostics.
func widenBinaryInit(t *testing.T, src, fn string) *BinaryExpr {
	t.Helper()
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	be, ok := firstLetInit(t, prog, fn).(*BinaryExpr)
	if !ok {
		t.Fatalf("initialiser is not a *BinaryExpr")
	}
	return be
}

// operandIntKind asserts that e is an *IntLit and returns its type kind.
func operandIntKind(t *testing.T, e Expr) TypeKind {
	t.Helper()
	lit, ok := e.(*IntLit)
	if !ok {
		t.Fatalf("operand is %T, want an *IntLit", e)
	}
	if lit.Ty == nil {
		t.Fatalf("literal operand has no type")
	}
	return lit.Ty.Kind
}

// TestWideOperandWidensLiteralSibling is the core regression: `i64::MAX > 0` and
// `0 < i64::MAX` type-check with no annotation at all, the comparison is bool,
// and the small literal is i64 - the wide operand's type - in both operand
// orders. Before the rule the `0` was an i32 and the wide operand was rejected
// as `integer literal 9223372036854775807 does not fit in i32`.
func TestWideOperandWidensLiteralSibling(t *testing.T) {
	for _, spelling := range []string{"i64::MAX > 0", "0 < i64::MAX"} {
		src := "fn f() -> bool {\n    let b = " + spelling + "\n    return b\n}\n"
		be := widenBinaryInit(t, src, "f")
		if be.Ty == nil || !be.Ty.IsBool() {
			t.Errorf("`%s` typed the comparison %v, want bool", spelling, be.Ty)
		}
		if k := operandIntKind(t, be.L); k != TypeI64 {
			t.Errorf("`%s` typed the left operand %v, want i64", spelling, k)
		}
		if k := operandIntKind(t, be.R); k != TypeI64 {
			t.Errorf("`%s` typed the right operand %v, want i64", spelling, k)
		}
	}
}

// TestWideOperandWidensLiteralSiblingWithoutAnnotation pins the exact positions
// the reported spelling lands in, which carry no annotation of their own: a
// `println` call argument and an `if` condition. Neither may report anything.
func TestWideOperandWidensLiteralSiblingWithoutAnnotation(t *testing.T) {
	cases := []string{
		"fn main() { println(i64::MAX > 0) }\n",
		"fn main() { println(0 < i64::MAX) }\n",
		"fn main() { if i64::MAX > 0 { println(1) } else { println(0) } }\n",
		"fn main() { println(i64::MIN < 0) }\n",
	}
	for _, src := range cases {
		if _, bag := analyze(t, src); len(bag.All()) != 0 {
			t.Errorf("%s reported %v, want no diagnostics", src, allMessages(bag))
		}
	}
}

// TestWideLiteralPairWidensTheSmallOne covers the same rule written with two
// literals: the pair has no annotation, so the operand whose own default is
// wider (i64 for a value above i32::MAX) supplies the type and the small literal
// widens to it, in either order. Both spellings of one comparison therefore agree
// instead of the wide one being rejected.
func TestWideLiteralPairWidensTheSmallOne(t *testing.T) {
	for _, spelling := range []string{
		"9223372036854775807 > 0",
		"0 < 9223372036854775807",
		"i64::MAX > 0i64", // the suffixed workaround, which already worked
	} {
		src := "fn f() -> bool {\n    let b = " + spelling + "\n    return b\n}\n"
		be := widenBinaryInit(t, src, "f")
		if be.Ty == nil || !be.Ty.IsBool() {
			t.Errorf("`%s` typed the comparison %v, want bool", spelling, be.Ty)
		}
		if k := operandIntKind(t, be.L); k != TypeI64 {
			t.Errorf("`%s` typed the left operand %v, want i64", spelling, k)
		}
		if k := operandIntKind(t, be.R); k != TypeI64 {
			t.Errorf("`%s` typed the right operand %v, want i64", spelling, k)
		}
	}
}

// TestWideOperandWidensForEveryWideIntegerType walks the types that are wider
// than the literal's i32 default: i64, u64 and the 64-bit usize/isize. The
// narrow constants are the other half of the same rule and are pinned below.
func TestWideOperandWidensForEveryWideIntegerType(t *testing.T) {
	cases := []struct {
		spelling string
		kind     TypeKind
	}{
		{"i64::MAX > 0", TypeI64},
		{"isize::MAX > 0", TypeISize},
		{"u64::MAX > 0", TypeU64},
		{"usize::MAX > 0", TypeUSize},
	}
	for _, tc := range cases {
		src := "fn f() -> bool {\n    let b = " + tc.spelling + "\n    return b\n}\n"
		be := widenBinaryInit(t, src, "f")
		if k := operandIntKind(t, be.R); k != tc.kind {
			t.Errorf("`%s` typed the small literal %v, want %v", tc.spelling, k, tc.kind)
		}
	}
}

// TestWideOperandWidensBesideTypedLocal pins the typed-local workaround: a
// non-literal sibling of a wide type supplies that type, so `x > 0` with
// `x: i64` types the `0` i64 rather than leaving it an i32 that the wide local
// could not be compared with.
func TestWideOperandWidensBesideTypedLocal(t *testing.T) {
	src := "fn f(x: i64) -> bool {\n    let b = x > 0\n    return b\n}\n"
	be := widenBinaryInit(t, src, "f")
	if k := operandIntKind(t, be.R); k != TypeI64 {
		t.Errorf("the literal beside an i64 local kept %v, want i64", k)
	}
	// The mirrored spelling with an unannotated local: the widening is what the
	// inferred type depends on, so it must not need a declared type.
	src = "fn f() -> i64 {\n    let x: i64 = 9223372036854775807\n    return x\n}\n"
	if _, bag := analyze(t, src); len(bag.All()) != 0 {
		t.Errorf("`let x: i64 = 9223372036854775807` reported %v, want no diagnostics", allMessages(bag))
	}
}

// TestNarrowSiblingRetypesTheLiteralInBothOrders pins the narrowing half of the
// rule: with no annotation at all, a bare literal beside a *narrower* sibling
// takes the sibling's type, so `1 + x` and `x + 1` have the same inferred type.
//
// Before this the two spellings disagreed whenever the sibling was narrower than
// the literal's i32 default: `x + 1` with `x: u16` computed in u16 (the left
// operand's type wins the operandType fallback) while the mirrored `1 + x`
// computed in i32, because operandType(i32, u16) is nil and the expression was
// then typed as its left operand - the literal's i32 default. `let c = 1 + x`
// was therefore accepted where `let c = x + 1` was rejected by `let d: u16 = c`,
// and the other way round for `let d: i32 = c`.
func TestNarrowSiblingRetypesTheLiteralInBothOrders(t *testing.T) {
	cases := []struct {
		ty   string
		kind TypeKind
	}{
		{"u8", TypeU8},
		{"u16", TypeU16},
		{"i8", TypeI8},
		{"i16", TypeI16},
		{"usize", TypeUSize},
	}
	for _, tc := range cases {
		seen := map[string]TypeKind{}
		for _, spelling := range []string{"x + 1", "1 + x"} {
			src := "fn f(x: " + tc.ty + ") -> i32 {\n    let c = " + spelling + "\n    return 0\n}\n"
			be := widenBinaryInit(t, src, "f")
			if be.Ty == nil || be.Ty.Kind != tc.kind {
				t.Errorf("`let c = %s` with `x: %s` typed the expression %v, want %s",
					spelling, tc.ty, be.Ty, tc.ty)
				continue
			}
			if be.OperandTy == nil || be.OperandTy.Kind != tc.kind {
				t.Errorf("`let c = %s` with `x: %s` computes its operands in %v, want %s",
					spelling, tc.ty, be.OperandTy, tc.ty)
			}
			if lt := be.L.Type(); lt == nil || lt.Kind != tc.kind {
				t.Errorf("`let c = %s` with `x: %s` typed the left operand %v, want %s",
					spelling, tc.ty, lt, tc.ty)
			}
			if rt := be.R.Type(); rt == nil || rt.Kind != tc.kind {
				t.Errorf("`let c = %s` with `x: %s` typed the right operand %v, want %s",
					spelling, tc.ty, rt, tc.ty)
			}
			// The literal operand is a genuine literal of the sibling's type,
			// not an i32 the emitter would have to convert.
			lit := be.R
			if _, ok := be.R.(*IntLit); !ok {
				lit = be.L
			}
			if k := operandIntKind(t, lit); k != tc.kind {
				t.Errorf("`let c = %s` with `x: %s` typed the literal operand %v, want %s",
					spelling, tc.ty, k, tc.ty)
			}
			seen[spelling] = be.Ty.Kind
		}
		if len(seen) == 2 && seen["x + 1"] != seen["1 + x"] {
			t.Errorf("with `x: %s`, `x + 1` types as %v but `1 + x` types as %v; the two spellings must agree",
				tc.ty, seen["x + 1"], seen["1 + x"])
		}
	}
}

// TestNarrowSiblingOutOfRangeKeepsRangeMessage is the negative half of the
// narrowing rule: the literal is only retyped when its value is representable,
// so a value the narrow sibling cannot hold keeps its default and the precise
// range diagnostic survives - in both operand orders, so the rejection is
// symmetric too.
func TestNarrowSiblingOutOfRangeKeepsRangeMessage(t *testing.T) {
	for _, spelling := range []string{"300 + x", "x + 300"} {
		src := "fn f(x: u8) -> i32 {\n    let c = " + spelling + "\n    return 0\n}\n"
		_, bag := analyze(t, src)
		requireErrorContaining(t, bag, "integer literal 300 does not fit in u8")
	}
}

// TestWideningKeepsMixedWidthPromotion pins that goal #29 is untouched: with
// `x: i32` the sibling is not wider than the literal's i32 default, so the
// literal keeps its own type and `i32 + i64` is still promoted to i64 by the
// ordinary operand rules rather than by this one.
func TestWideningKeepsMixedWidthPromotion(t *testing.T) {
	src := "fn f(a: i32, b: i64) -> i64 {\n    let c = a + b\n    return c\n}\n"
	be := widenBinaryInit(t, src, "f")
	if be.Ty == nil || be.Ty.Kind != TypeI64 {
		t.Errorf("`a + b` (i32 + i64) typed %v, want i64", be.Ty)
	}

	// The literal beside an i64 sibling *is* widened (i64 is wider than i32),
	// and the expression is i64 either way.
	src = "fn f(x: i64) -> i64 {\n    let c = 1 + x\n    return c\n}\n"
	be = widenBinaryInit(t, src, "f")
	if k := operandIntKind(t, be.L); k != TypeI64 {
		t.Errorf("the literal beside an i64 sibling kept %v, want i64", k)
	}
	if be.Ty == nil || be.Ty.Kind != TypeI64 {
		t.Errorf("`1 + x` with `x: i64` typed %v, want i64", be.Ty)
	}
}

// TestLiteralOperandIsCheckedAgainstThePromotedType is the negative half of the
// rule pinned here, and the boundary of checkBinary's literal-operand check: a
// literal operand is range-checked against the type the two operands are
// actually *computed in* - `operandType(lt, rt)` - and only against the raw
// sibling type when there is no lossless common type at all, which is the one
// case where the sibling really truncates.
//
// `i32` and `u64` share no lossless common type, nor do the same-size
// mixed-signedness pair `i32`/`u32` or the narrower-than-`i32` siblings
// (`u8`/`i32` included). There the arithmetic below falls back to the left
// operand's type and converts the right operand into it, so a literal the
// sibling cannot hold would really be truncated: the precise range diagnostic
// survives, in both operand orders, and for a narrower non-literal sibling
// (`x: u8` + `300`) - the same rejection
// test_int_lit_narrow_sibling_out_of_range.kova pins.
//
// The wide-but-representable case is deliberately *not* here: `small: i32`
// beside `i64::MAX` promotes to i64 and is accepted, pinned by
// TestLiteralBesideWiderLocalUsesThePromotedType.
func TestLiteralOperandIsCheckedAgainstThePromotedType(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			"u64 literal beside an i32 local",
			"fn f(small: i32) -> i64 {\n    let b = small + 18446744073709551615\n    return b\n}\n",
			"integer literal 18446744073709551615 does not fit in i32",
		},
		{
			"u64 literal on the left of an i32 local",
			"fn f(small: i32) -> i64 {\n    let b = 18446744073709551615 + small\n    return b\n}\n",
			"integer literal 18446744073709551615 does not fit in i32",
		},
		{
			"u32-suffixed literal beside an i32 local",
			"fn f(small: i32) -> i32 {\n    let b = small + 3000000000u32\n    return b\n}\n",
			"integer literal 3000000000 does not fit in i32",
		},
		{
			"literal too big for a u8 local",
			"fn f(x: u8) -> i32 {\n    let b = x + 300\n    return b\n}\n",
			"integer literal 300 does not fit in u8",
		},
	}
	for _, tc := range cases {
		if _, bag := analyze(t, tc.src); bag == nil {
			t.Errorf("%s: no diagnostics bag", tc.name)
		} else {
			requireErrorContaining(t, bag, tc.want)
		}
	}
}

// TestWideningOfSmallLiteralBesideNarrowConstant pins the narrow half of the
// wide/narrow split: a constant that is *not* wider than the literal's i32
// default (i32, u8, u16) does not widen it, and the comparison is still well
// typed through the ordinary operand rules.
func TestWideningOfSmallLiteralBesideNarrowConstant(t *testing.T) {
	for _, spelling := range []string{"i32::MAX > 0", "i32::MIN < 0", "u8::MAX > 0", "u16::MAX > 0"} {
		src := "fn f() -> bool {\n    let b = " + spelling + "\n    return b\n}\n"
		be := widenBinaryInit(t, src, "f")
		if be.Ty == nil || !be.Ty.IsBool() {
			t.Errorf("`%s` typed the comparison %v, want bool", spelling, be.Ty)
		}
	}
}
