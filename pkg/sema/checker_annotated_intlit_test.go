package sema

import "testing"

// Tests for an unsuffixed integer literal written in a position whose integer
// type is already declared.
//
// The literal defaulted to i32 and was then compared with the annotation by the
// general assignability rule, which only widens within one signedness
// (i32 -> i64). A narrowing annotation of the *same* signedness
// (`let x: i8 = 5`) and every unsigned annotation (`let u: u8 = 42`,
// `let w: u32 = 1`, `let n: usize = 10`) were therefore rejected with
// "cannot assign i32 to u8" even though the value fits the target exactly.
// The literal now takes the declared type whenever the value is representable
// (intLitTakesAnnotation), so the annotation is honoured and the literal is a
// genuine value of that type rather than an i32 stored into a narrower slot.
//
// A value that really does not fit keeps the precise range diagnostic
// ("integer literal 256 does not fit in u8") instead of being narrowed.

// annotatedIntLitType returns the type of the initialiser of the first `let`
// statement of the named function.
func annotatedIntLitType(t *testing.T, src, fn string) *Type {
	t.Helper()
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	init := firstLetInit(t, prog, fn)
	if init == nil || init.Type() == nil {
		t.Fatalf("no initialiser type for %s: %v", fn, init)
	}
	return init.Type()
}

// TestUnsignedAnnotatedIntLiteralTakesAnnotation is the core regression: an
// unsuffixed literal in an annotated `let` of an unsigned type is accepted and
// carries the declared type.
func TestUnsignedAnnotatedIntLiteralTakesAnnotation(t *testing.T) {
	cases := []struct {
		annotation string
		want       TypeKind
	}{
		{"u8", TypeU8},
		{"u16", TypeU16},
		{"u32", TypeU32},
		{"u64", TypeU64},
		{"usize", TypeUSize},
	}
	for _, tc := range cases {
		src := "fn f() -> i32 {\n    let v: " + tc.annotation + " = 42\n    return 0\n}\n"
		got := annotatedIntLitType(t, src, "f")
		if got.Kind != tc.want {
			t.Errorf("`let v: %s = 42` typed the literal %s, want %s", tc.annotation, got, tc.annotation)
		}
	}
}

// TestNarrowSignedAnnotatedIntLiteralTakesAnnotation covers the same defect on
// the signed side: narrowing to i8/i16 is not a widening conversion, so the i32
// default was rejected there too.
func TestNarrowSignedAnnotatedIntLiteralTakesAnnotation(t *testing.T) {
	cases := []struct {
		annotation string
		value      string
		want       TypeKind
	}{
		{"i8", "5", TypeI8},
		{"i8", "-5", TypeI8},
		{"i16", "300", TypeI16},
		{"i16", "-300", TypeI16},
	}
	for _, tc := range cases {
		src := "fn f() -> i32 {\n    let v: " + tc.annotation + " = " + tc.value + "\n    return 0\n}\n"
		got := annotatedIntLitType(t, src, "f")
		if got.Kind != tc.want {
			t.Errorf("`let v: %s = %s` typed the literal %s, want %s", tc.annotation, tc.value, got, tc.annotation)
		}
	}
}

// TestUnsignedAnnotatedIntLiteralKeepsValue pins that taking the annotation does
// does not change the value the literal carries (nothing is wrapped to the
// smaller width).
func TestUnsignedAnnotatedIntLiteralKeepsValue(t *testing.T) {
	src := "fn f() -> i32 {\n    let v: u8 = 200\n    return 0\n}\n"
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	lit, ok := firstLetInit(t, prog, "f").(*IntLit)
	if !ok {
		t.Fatalf("expected an *IntLit initialiser, got %T", firstLetInit(t, prog, "f"))
	}
	if lit.Val != 200 {
		t.Fatalf("literal value = %d, want 200", lit.Val)
	}
	if lit.Ty == nil || lit.Ty.Kind != TypeU8 {
		t.Fatalf("literal type = %v, want u8", lit.Ty)
	}
}

// TestAnnotatedIntLiteralOutOfRangeIsReported keeps the negative: a value the
// declared type cannot represent is still rejected with the precise message and
// is not silently truncated to the target width.
func TestAnnotatedIntLiteralOutOfRangeIsReported(t *testing.T) {
	cases := []struct {
		src  string
		want string
	}{
		{"fn f() -> i32 {\n    let v: u8 = 256\n    return 0\n}\n", "integer literal 256 does not fit in u8"},
		{"fn f() -> i32 {\n    let v: u8 = -1\n    return 0\n}\n", "integer literal -1 does not fit in u8"},
		{"fn f() -> i32 {\n    let v: i8 = 200\n    return 0\n}\n", "integer literal 200 does not fit in i8"},
		{"fn f() -> i32 {\n    let v: u32 = 9000000000\n    return 0\n}\n", "integer literal 9000000000 does not fit in u32"},
	}
	for _, tc := range cases {
		_, bag := analyze(t, tc.src)
		requireErrorContaining(t, bag, tc.want)
	}
}

// TestAnnotatedIntLiteralNonLiteralTargetStillRejected keeps the ordinary
// assignability rule for a *value* of the wrong width: only literals are
// retyped from the annotation.
func TestAnnotatedIntLiteralNonLiteralTargetStillRejected(t *testing.T) {
	src := "fn f() -> i32 {\n    let y: u32 = 1\n    let v: u8 = y\n    return 0\n}\n"
	_, bag := analyze(t, src)
	requireErrorContaining(t, bag, "cannot assign u32 to u8")
}

// TestAnnotatedIntLiteralSuffixStillWins keeps the explicit suffix authoritative:
// `let v: u8 = 42u32` keeps u32 and is therefore an assignability error, not a
// silent retype from the annotation.
func TestAnnotatedIntLiteralSuffixStillWins(t *testing.T) {
	src := "fn f() -> i32 {\n    let v: u8 = 42u32\n    return 0\n}\n"
	_, bag := analyze(t, src)
	requireErrorContaining(t, bag, "cannot assign u32 to u8")
}
