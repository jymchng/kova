package sema

import "testing"

// Tests for the *promoted-type* half of the binary literal-operand rule: a
// literal operand is range-checked against the type the two operands are
// actually computed in - `operandType(lt, rt)` - and not against the raw type of
// the sibling operand.
//
// Goal #101 pinned the widening rule that types a bare literal beside a
// non-literal sibling, and at the time deliberately had checkBinary reject a
// literal that did not fit the *sibling's* raw type. That is too strict once
// promotion exists: `let small: i32 = 5; println(small < i64::MAX)` promotes the
// comparison to i64 (goal #29) and compares correctly, yet the raw-sibling check
// named `small`'s i32 and rejected the boundary constant with a range message
// about a value nothing truncates. The same held for the arithmetic spelling
// `small + 9000000000`, which promotes to i64 and keeps the full magnitude.
//
// The check now follows the promoted type and falls back to the raw sibling type
// only when there is no lossless common type - the case where the arithmetic
// falls back to the left operand's type and a too-big literal really is
// truncated. See checkBinary in checker_exprs.go, and
// TestLiteralOperandIsCheckedAgainstThePromotedType in
// checker_binary_lit_widen_test.go for the surviving rejections.

// TestLiteralBesideWiderLocalUsesThePromotedType pins the positive half: with
// `small: i32`, both the comparison and the arithmetic spelling beside a wide
// operand are accepted, and both are computed in i64 - the promoted operand type
// - rather than being rejected against `small`'s raw i32. Before the change each
// was `integer literal 9223372036854775807 does not fit in i32` /
// `integer literal 9000000000 does not fit in i32`.
func TestLiteralBesideWiderLocalUsesThePromotedType(t *testing.T) {
	// The comparison promotes to i64 and is a bool.
	for _, spelling := range []string{"small < i64::MAX", "small < 9223372036854775807"} {
		src := "fn f(small: i32) -> bool {\n    let b = " + spelling + "\n    return b\n}\n"
		be := widenBinaryInit(t, src, "f")
		if be.Ty == nil || !be.Ty.IsBool() {
			t.Errorf("`%s` typed %v, want bool", spelling, be.Ty)
		}
		if be.OperandTy == nil || be.OperandTy.Kind != TypeI64 {
			t.Errorf("`%s` computed in %v, want i64", spelling, be.OperandTy)
		}
	}

	// The arithmetic promotes to i64 too, so the sum keeps its full magnitude.
	for _, spelling := range []string{"small + 9000000000", "9000000000 + small"} {
		src := "fn f(small: i32) -> i64 {\n    let b = " + spelling + "\n    return b\n}\n"
		be := widenBinaryInit(t, src, "f")
		if be.Ty == nil || be.Ty.Kind != TypeI64 {
			t.Errorf("`%s` typed %v, want i64", spelling, be.Ty)
		}
	}
}
