package sema

import (
	"strings"
	"testing"
)

// Tests for the associated constants MAX/MIN on the primitive integer types.
//
// `i64::MAX` and friends used to be rejected with `undefined name MAX`: a
// two-segment path was only ever resolved as a function, an enum variant or a
// module path, so a boundary value had to be written as a literal. The
// primitive integer types now define MAX and MIN, resolved to an ordinary
// integer literal of the named type.

// letInitsOf returns the initialisers of every `let` statement of the named
// function, in source order.
func letInitsOf(t *testing.T, prog *Program, fn string) []Expr {
	t.Helper()
	f := findFunction(t, prog, fn)
	if f == nil || f.Body == nil {
		t.Fatalf("function %s with a body not found", fn)
	}
	var inits []Expr
	for _, st := range f.Body.Stmts {
		if ls, ok := st.(*LetStmt); ok {
			inits = append(inits, ls.Init)
		}
	}
	return inits
}

// TestAssocConstEveryPrimitiveIntegerType pins the whole matrix: MAX and MIN on
// every primitive integer type resolve to a literal of that type holding the
// type's exact boundary value.
func TestAssocConstEveryPrimitiveIntegerType(t *testing.T) {
	src := `fn f() {
    let a = i8::MAX
    let b = i8::MIN
    let c = i16::MAX
    let d = i16::MIN
    let e = i32::MAX
    let g = i32::MIN
    let h = i64::MAX
    let i = i64::MIN
    let j = isize::MAX
    let k = isize::MIN
    let l = u8::MAX
    let m = u8::MIN
    let n = u16::MAX
    let o = u16::MIN
    let p = u32::MAX
    let q = u32::MIN
    let r = u64::MAX
    let s = u64::MIN
    let u = usize::MAX
    let v = usize::MIN
}
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)

	want := []struct {
		expr string
		kind TypeKind
		mag  uint64
		neg  bool
	}{
		{"i8::MAX", TypeI8, 127, false},
		{"i8::MIN", TypeI8, 128, true},
		{"i16::MAX", TypeI16, 32767, false},
		{"i16::MIN", TypeI16, 32768, true},
		{"i32::MAX", TypeI32, 2147483647, false},
		{"i32::MIN", TypeI32, 2147483648, true},
		{"i64::MAX", TypeI64, 9223372036854775807, false},
		{"i64::MIN", TypeI64, 9223372036854775808, true},
		{"isize::MAX", TypeISize, 9223372036854775807, false},
		{"isize::MIN", TypeISize, 9223372036854775808, true},
		{"u8::MAX", TypeU8, 255, false},
		{"u8::MIN", TypeU8, 0, false},
		{"u16::MAX", TypeU16, 65535, false},
		{"u16::MIN", TypeU16, 0, false},
		{"u32::MAX", TypeU32, 4294967295, false},
		{"u32::MIN", TypeU32, 0, false},
		{"u64::MAX", TypeU64, 18446744073709551615, false},
		{"u64::MIN", TypeU64, 0, false},
		{"usize::MAX", TypeUSize, 18446744073709551615, false},
		{"usize::MIN", TypeUSize, 0, false},
	}

	inits := letInitsOf(t, prog, "f")
	if len(inits) != len(want) {
		t.Fatalf("got %d let initialisers, want %d", len(inits), len(want))
	}
	for i, w := range want {
		lit, ok := inits[i].(*IntLit)
		if !ok {
			t.Errorf("%s: initialiser is %T, want an *IntLit", w.expr, inits[i])
			continue
		}
		if lit.Ty == nil || lit.Ty.Kind != w.kind {
			t.Errorf("%s: type = %v, want %v", w.expr, lit.Ty, w.kind)
		}
		mag, ok := intLitMagOf(lit)
		if !ok {
			t.Errorf("%s: intLitMagOf did not recognise the literal", w.expr)
			continue
		}
		if mag.M != w.mag || mag.Neg != w.neg {
			t.Errorf("%s: magnitude = %+v, want {M:%d Neg:%v}", w.expr, mag, w.mag, w.neg)
		}
	}
}

// TestAssocConstTakesItsDeclaredType pins that the constant is not merely a
// value: its type is the named type, so an annotated local of a different width
// is rejected (rather than silently truncated) and an annotated local of the
// same width is accepted. This is the README spelling `let x: u64 = u64::MAX`.
func TestAssocConstTakesItsDeclaredType(t *testing.T) {
	ok := `fn f() {
    let a: u64 = u64::MAX
    let b: i32 = i32::MIN
    let c: usize = usize::MAX
    let d: i8 = i8::MIN
}
`
	if _, bag := analyze(t, ok); len(bag.Errors()) != 0 {
		t.Fatalf("well-typed annotated locals reported errors: %v", bag.All())
	}

	// i64::MAX does not fit an i32, so the annotation is a real range error.
	bad := `fn f() {
    let x: i32 = i64::MAX
}
`
	_, bag := analyze(t, bad)
	if len(bag.Errors()) == 0 {
		t.Fatalf("i64::MAX assigned to an i32 was accepted")
	}
	requireErrorContaining(t, bag, "does not fit in i32")
}

// TestAssocConstUnknownMemberDiagnosed pins the precise diagnostic for a member
// that is not MAX or MIN: it names the member and the two constants that exist,
// instead of the generic `undefined name` the fallback used to produce.
func TestAssocConstUnknownMemberDiagnosed(t *testing.T) {
	src := `fn f() {
    let x = i64::FOO
}
`
	_, bag := analyze(t, src)
	requireErrorContaining(t, bag, "type i64 has no associated constant FOO")
	requireErrorContaining(t, bag, "define MAX and MIN")
	if strings.Contains(firstError(bag), "undefined name") {
		t.Fatalf("unknown member still reported as an undefined name: %s", firstError(bag))
	}
}

// TestAssocConstUsesTheTypePathSegment pins that only a two-segment path whose
// first segment names a primitive integer type is intercepted: a user function
// of the same name still wins, and a bare `MAX` identifier is still undefined.
func TestAssocConstUsesTheTypePathSegment(t *testing.T) {
	src := `fn MAX() -> i32 {
    return 5
}

fn f() {
    let a = MAX()
    let b = i64::MAX
}
`
	if _, bag := analyze(t, src); len(bag.Errors()) != 0 {
		t.Fatalf("a user function named MAX or i64::MAX reported errors: %v", bag.All())
	}

	bare := `fn f() {
    let x = MAX
}
`
	_, bag := analyze(t, bare)
	requireErrorContaining(t, bag, "undefined name MAX")
}
