package sema

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Tests for integer literal magnitudes above i64::MAX.
//
// The parser used to convert every literal's magnitude with an int64 parse, so
// a literal above i64::MAX was rejected before type checking and the upper half
// of u64 was unwritable (`u64::MAX` is 18446744073709551615). The magnitude is
// now carried as a uint64 and range-checked against the type the literal's
// position declares.
//
// Two behaviours are pinned here:
//
//   - a magnitude only u64 (or a 64-bit usize) can represent is accepted, and
//     an unsuffixed literal that wide is typed u64 rather than rejected;
//   - the range check is against the *declared* type, so a magnitude that fits
//     u64 but not i64 is reported as "does not fit in i64", and a magnitude no
//     Kova integer type can hold is rejected by the parser (see
//     pkg/parser/parser_intlit_magnitude_test.go).

// TestLiteralAboveI64MaxIsTypedU64 is the core typing regression: the literal
// keeps its magnitude and gets the widest type that can represent it.
func TestLiteralAboveI64MaxIsTypedU64(t *testing.T) {
	cases := []struct {
		init string
		want string
	}{
		{"9223372036854775808", "u64"},    // i64::MAX + 1, unsuffixed
		{"18446744073709551615", "u64"},   // u64::MAX, unsuffixed
		{"9223372036854775808u64", "u64"}, // same, suffixed
		{"0xFFFFFFFFFFFFFFFFu64", "u64"},  // prefixed spelling
		{"9223372036854775807", "i64"},    // the boundary itself
		{"2147483648", "i64"},             // unchanged: above i32::MAX
	}
	for _, tc := range cases {
		src := "fn f() -> i32 {\n    let v = " + tc.init + "\n    return 0\n}\n"
		prog, bag := analyze(t, src)
		requireNoErrors(t, bag)
		init := firstLetInit(t, prog, "f")
		if init == nil || init.Type() == nil {
			t.Fatalf("%s: no initialiser type", tc.init)
		}
		if got := init.Type().String(); got != tc.want {
			t.Errorf("`let v = %s` typed %s, want %s", tc.init, got, tc.want)
		}
	}
}

// TestLiteralAboveI64MaxKeepsItsMagnitude pins that the extra range is really
// carried: the HIR literal must expose the exact magnitude, which an int64
// field cannot.
func TestLiteralAboveI64MaxKeepsItsMagnitude(t *testing.T) {
	cases := []struct {
		init string
		want uint64
	}{
		{"9223372036854775808", 9223372036854775808},
		{"18446744073709551615u64", 18446744073709551615},
	}
	for _, tc := range cases {
		src := "fn f() -> i32 {\n    let v = " + tc.init + "\n    return 0\n}\n"
		prog, bag := analyze(t, src)
		requireNoErrors(t, bag)
		lit, ok := firstLetInit(t, prog, "f").(*IntLit)
		if !ok {
			t.Fatalf("%s: initialiser is not an integer literal", tc.init)
		}
		if lit.Mag() != tc.want {
			t.Errorf("%s: magnitude = %d, want %d", tc.init, lit.Mag(), tc.want)
		}
		if !lit.Big {
			t.Errorf("%s: Big = false, but the magnitude does not fit int64", tc.init)
		}
	}
}

// TestUnsignedAnnotatedLiteralAboveI64MaxIsAccepted covers the annotation axis:
// the same magnitude is accepted when the position declares u64 or usize, with
// or without a suffix.
func TestUnsignedAnnotatedLiteralAboveI64MaxIsAccepted(t *testing.T) {
	cases := []struct {
		annot string
		init  string
	}{
		{"u64", "9223372036854775808u64"},
		{"u64", "9223372036854775808"},
		{"u64", "18446744073709551615"},
		{"usize", "18446744073709551615"},
	}
	for _, tc := range cases {
		src := "fn f() -> i32 {\n    let v: " + tc.annot + " = " + tc.init + "\n    return 0\n}\n"
		_, bag := analyze(t, src)
		requireNoErrors(t, bag)
	}
}

// TestLiteralAboveI64MaxIntoI64IsReported is the range-check regression: a
// magnitude that u64 holds but i64 does not is reported against the declared
// type instead of being accepted (the parser's old message blamed i64 for every
// magnitude above i64::MAX, whatever the position declared).
func TestLiteralAboveI64MaxIntoI64IsReported(t *testing.T) {
	src := "fn f() -> i32 {\n    let v: i64 = 9223372036854775808\n    return 0\n}\n"
	_, bag := analyze(t, src)
	if !bag.HasErrors() {
		t.Fatal("`let v: i64 = 9223372036854775808` was accepted")
	}
	if !hasErrorContaining(bag, "integer literal 9223372036854775808 does not fit in i64") {
		t.Errorf("expected the i64 range diagnostic, got: %v", bag.All())
	}
}

// TestI64MinLiteralIsAccepted pins the symmetric case the magnitude
// representation makes reachable: i64::MIN's magnitude (2^63) does not fit i64,
// so the sign has to be part of the range check for the annotation to be
// honoured.
func TestI64MinLiteralIsAccepted(t *testing.T) {
	src := "fn f() -> i32 {\n    let v: i64 = -9223372036854775808\n    return 0\n}\n"
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	init := firstLetInit(t, prog, "f")
	if init == nil || init.Type() == nil || init.Type().Kind != TypeI64 {
		t.Fatalf("`let v: i64 = -9223372036854775808` typed %v, want i64", deinitType(init))
	}
}

func deinitType(e Expr) string {
	if e == nil || e.Type() == nil {
		return "<none>"
	}
	return e.Type().String()
}

// hasErrorContaining reports whether any error diagnostic contains substr.
func hasErrorContaining(bag *diagnostics.Bag, substr string) bool {
	for _, d := range bag.Errors() {
		if strings.Contains(d.Message, substr) {
			return true
		}
	}
	return false
}

// TestLitMagFitsIn spans the magnitude/sign range check directly: it is the
// single rule every literal-fit diagnostic goes through, so u64::MAX must fit
// u64 (and not i64), and the largest signed value must fit i64 while one more
// must not.
func TestLitMagFitsIn(t *testing.T) {
	tys := NewTypeTable()
	cases := []struct {
		mag  uint64
		neg  bool
		ty   *Type
		want bool
	}{
		{9223372036854775807, false, tys.I64, true},    // i64::MAX
		{9223372036854775808, false, tys.I64, false},   // i64::MAX + 1
		{9223372036854775808, false, tys.U64, true},    // 2^63
		{18446744073709551615, false, tys.U64, true},   // u64::MAX
		{18446744073709551615, false, tys.U32, false},  // u64::MAX in u32
		{18446744073709551615, false, tys.USize, true}, // usize is 64-bit
		{9223372036854775808, true, tys.I64, true},     // i64::MIN
		{9223372036854775809, true, tys.I64, false},    // i64::MIN - 1
		{9223372036854775808, true, tys.U64, false},    // unsigned has no negatives
		{255, false, tys.U8, true},
		{256, false, tys.U8, false},
	}
	for _, tc := range cases {
		got := (litMag{M: tc.mag, Neg: tc.neg}).fitsIn(tc.ty)
		if got != tc.want {
			t.Errorf("litMag{%d, neg:%v}.fitsIn(%s) = %v, want %v", tc.mag, tc.neg, tc.ty, got, tc.want)
		}
	}
}

// TestIntLitMagOfLooksThroughSign pins that the magnitude of a negated literal
// is read from the literal itself: the old code negated an int64 value, which
// cannot represent -9223372036854775808's magnitude.
func TestIntLitMagOfLooksThroughSign(t *testing.T) {
	cases := []struct {
		mag  uint64
		neg  bool
		expr Expr
	}{
		{9000000000, false, &IntLit{Val: 9000000000}},
		{9000000000, true, &UnaryExpr{Op: "-", X: &IntLit{Val: 9000000000}}},
		{9223372036854775808, true, &UnaryExpr{Op: "-", X: &IntLit{Big: true, UVal: 9223372036854775808}}},
		{18446744073709551615, false, &IntLit{Big: true, UVal: 18446744073709551615}},
	}
	for _, tc := range cases {
		got, ok := intLitMagOf(tc.expr)
		if !ok {
			t.Errorf("intLitMagOf(%v) reported no literal", tc.expr)
			continue
		}
		if got.M != tc.mag || got.Neg != tc.neg {
			t.Errorf("intLitMagOf(%v) = %d/%v, want %d/%v", tc.expr, got.M, got.Neg, tc.mag, tc.neg)
		}
		if _, ok := intLitMagOf(&UnitLit{}); ok {
			t.Error("intLitMagOf(unit) reported a literal")
		}
	}
}
