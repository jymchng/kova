package sema

import (
	"strings"
	"testing"
)

// TestBoundaryValueConversionMatrix pins the *decided* conversion rule for an
// integer-shaped value at a declared return boundary, op by op.
//
// The rule is deliberately more permissive than the `let`/assignment rule next
// door (see TestDeclaredBoundaryValueConversionsAccepted for why), so the exact
// matrix - which pairs are accepted and which instruction the backend inserts -
// is pinned here rather than only through the diagnostics of a few programs:
//
//   - an integer of any width/signedness is accepted; the backend narrows with
//     `trunc`, widens a signed source with `sext` and an unsigned one with
//     `zext`, and emits nothing when the register widths already match (a
//     same-width signedness change such as `i32 -> u32` is a register-level
//     identity);
//   - the char/i32 pair is the same identity, because `char` is one `i32`
//     register in this backend (see isCharI32Identity), which is why the
//     codepoint a `for ch in s.chars()` loop reads can be returned from a
//     `-> i32` function;
//   - a float is accepted only when the conversion preserves the value:
//     `f32 -> f64` is the widening CanBeLosslesslyConverted already declares
//     lossless - the predicate CommonNumericType uses to promote
//     `1.5f32 + 2.5` and to join the elements of `[1.5f32, 2.5]` - so it is
//     accepted here too and converted with `fpext`. The opposite direction,
//     `f64 -> f32`, rounds the value to a different real number, is granted
//     nowhere else in the language (`let x: f32 = 1.5` is already
//     `cannot assign f64 to f32`) and is not forced by any std API, so it
//     keeps the diagnostic and has to be written `x as f32`;
//   - everything else (bool, string, struct, a float against a non-float, ...)
//     is not a conversion at all and must keep the
//     "cannot return X from a function declared to return Y" diagnostic.
//
// The table also covers the two `char` pairs that are *not* the identity
// (`char -> u8`, `u8 -> char`): widening a `char` to (or narrowing an integer
// into) a different width is a real mismatch, not a no-op.
func TestBoundaryValueConversionMatrix(t *testing.T) {
	tt := NewTypeTable()
	cases := []struct {
		name     string
		src, dst *Type
		wantOp   string
		wantOK   bool
	}{
		{"i64 -> i32 narrows (trunc)", tt.I64, tt.I32, "trunc", true},
		{"u64 -> u8 narrows (trunc)", tt.U64, tt.U8, "trunc", true},
		{"i64 -> u8 narrows (trunc)", tt.I64, tt.U8, "trunc", true},
		{"usize -> i32 narrows (trunc, the len idiom)", tt.USize, tt.I32, "trunc", true},
		{"isize -> i16 narrows (trunc)", tt.ISize, tt.I16, "trunc", true},
		{"u8 -> u32 widens unsigned (zext)", tt.U8, tt.U32, "zext", true},
		{"u16 -> u64 widens unsigned (zext)", tt.U16, tt.U64, "zext", true},
		{"usize -> i64 same width (usize is an i64 register)", tt.USize, tt.I64, "none", true},
		{"usize -> u64 same width", tt.USize, tt.U64, "none", true},
		{"i32 -> i64 widens signed (sext)", tt.I32, tt.I64, "sext", true},
		{"i8 -> i64 widens signed (sext)", tt.I8, tt.I64, "sext", true},
		{"i32 -> u32 same width (no instruction)", tt.I32, tt.U32, "none", true},
		{"i8 -> u8 same width (no instruction)", tt.I8, tt.U8, "none", true},
		{"char -> i32 is the backend identity", tt.Char, tt.I32, "none", true},
		{"i32 -> char is the backend identity", tt.I32, tt.Char, "none", true},
		{"char -> u8 is not the identity", tt.Char, tt.U8, "", false},
		{"u8 -> char is not the identity", tt.U8, tt.Char, "", false},
		{"char -> i64 is not the identity", tt.Char, tt.I64, "", false},
		{"bool is not an integer", tt.Bool, tt.I32, "", false},
		{"i32 -> bool is not a conversion", tt.I32, tt.Bool, "", false},
		{"f32 -> f64 is the value-preserving widening (fpext)", tt.F32, tt.F64, "fpext", true},
		{"f32 -> f32 is the float identity", tt.F32, tt.F32, "none", true},
		{"f64 -> f64 is the float identity", tt.F64, tt.F64, "none", true},
		{"f64 -> f32 rounds the value (no implicit conversion)", tt.F64, tt.F32, "", false},
		{"f32 -> i32 is not a conversion of this rule", tt.F32, tt.I32, "", false},
		{"i32 -> f64 is not a conversion of this rule", tt.I32, tt.F64, "", false},
		{"&str -> i32 is not a conversion", tt.Str, tt.I32, "", false},
		{"i32 -> &str is not a conversion", tt.I32, tt.Str, "", false},
		{"nil source", nil, tt.I32, "", false},
		{"nil target", tt.I32, nil, "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			op, ok := boundaryValueConversion(c.src, c.dst)
			if ok != c.wantOK || op != c.wantOp {
				t.Fatalf("boundaryValueConversion = (%q, %v), want (%q, %v)",
					op, ok, c.wantOp, c.wantOK)
			}
		})
	}
}

// TestDeclaredBoundaryValueConversionsAccepted is the positive half of the
// decided rule: every accepted pair has to type-check at each declared boundary
// (a `return`, a body's trailing expression and a closure annotated `-> T`),
// including the goal's own reproduction `fn f(b: i64) -> i32 { return b }`.
func TestDeclaredBoundaryValueConversionsAccepted(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			"i64 value narrowed at a return (the goal's repro)",
			"fn f(b: i64) -> i32 { return b }\nfn main() { println(f(9000000000)) }",
		},
		{
			"i64 value narrowed at the body's trailing expression",
			"fn f(b: i64) -> i32 { b }\nfn main() { println(f(1)) }",
		},
		{
			"u64 value narrowed to u8",
			"fn f(b: u64) -> u8 { return b }\nfn main() { println(f(3)) }",
		},
		{
			"usize from len narrowed to i32",
			"fn f(s: String) -> i32 { return len(s) }\nfn main() { println(f(\"hi\")) }",
		},
		{
			"u8 value widened to u32",
			"fn f(b: u8) -> u32 { return b }\nfn main() { println(f(1)) }",
		},
		{
			"i32 value widened to i64",
			"fn f(b: i32) -> i64 { return b }\nfn main() { println(f(1)) }",
		},
		{
			"same-width signedness change",
			"fn f(b: i32) -> u32 { return b }\nfn main() { println(f(1)) }",
		},
		{
			"closure annotation narrowing a captured value",
			"fn main() { let b: i64 = 1; let g = || -> i32 { b }; println(g()) }",
		},
		{
			"char codepoint returned from a -> i32 function",
			"fn f(s: String) -> i32 { for ch in s.chars() { return ch } return 0 }\nfn main() { println(f(\"A\")) }",
		},
		{
			"i32 codepoint returned from a -> char function",
			"fn f(n: i32) -> char { return n }\nfn main() { let c = f(65); println(c == 'A') }",
		},
		{
			"char returned from a -> char function (no width involved)",
			"fn f(s: String) -> char { for ch in s.chars() { return ch } return 'x' }\nfn main() { let c = f(\"hi\"); println(c == 'h') }",
		},
		{
			"f32 value widened at a return (fpext)",
			"fn f(b: f32) -> f64 { return b }\nfn main() { println(f(1.5f32)) }",
		},
		{
			"f32 value widened at the body's trailing expression",
			"fn f(b: f32) -> f64 { b }\nfn main() { println(f(1.5f32)) }",
		},
		{
			"f32 widened in a match arm that is the body's value",
			"fn f(n: i32) -> f64 { match n { 0 => 1.5f32, _ => 2.5f32 } }\nfn main() { println(f(0)) }",
		},
		{
			"closure annotation widening a captured f32",
			"fn main() { let b: f32 = 1.5f32; let g = || -> f64 { b }; println(g()) }",
		},
		{
			"closure annotation widening a captured u8 into i64",
			"fn main() { let b: u8 = 7; let g = || -> i64 { b }; println(g()) }",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bag := checkCtorSrc(t, c.src)
			if bag.HasErrors() {
				t.Fatalf("expected no errors, got: %v", bag.Errors())
			}
		})
	}
}

// TestDeclaredBoundaryNonIntegerStillRejected is the negative control for the
// rule above: accepting every integer width and the char/i32 identity must not
// turn the declared-return check off for values that share no representation
// with the declared type.
func TestDeclaredBoundaryNonIntegerStillRejected(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			"bool returned as i32",
			"fn f(b: bool) -> i32 { return b }\nfn main() { println(f(true)) }",
			"cannot return bool from a function declared to return i32",
		},
		{
			"f64 returned as f32 (the lossy narrowing is not granted)",
			"fn f(b: f64) -> f32 { return b }\nfn main() { println(f(1.5)) }",
			"cannot return f64 from a function declared to return f32",
		},
		{
			"char returned as u8 (different width, not the identity)",
			"fn f(s: String) -> u8 { for ch in s.chars() { return ch } return 0 }\nfn main() { println(f(\"A\")) }",
			"cannot return char from a function declared to return u8",
		},
		{
			"&str returned as i32",
			"fn f() -> i32 { return \"hi\" }\nfn main() { println(f()) }",
			"cannot return &str from a function declared to return i32",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bag := checkCtorSrc(t, c.src)
			if !bag.HasErrors() {
				t.Fatalf("expected the error %q, got none", c.want)
			}
			var found bool
			for _, d := range bag.Errors() {
				if strings.Contains(d.Message, c.want) {
					found = true
				}
			}
			if !found {
				t.Fatalf("expected an error containing %q, got: %v", c.want, bag.Errors())
			}
		})
	}
}

// TestDeclaredBoundaryLiteralRuleUnchanged guards the other half of the decided
// rule: the leniency is for *values*, not for literals. A literal that the
// declared type cannot represent is still reported by the literal-fit check,
// which runs before the conversion rule is consulted.
func TestDeclaredBoundaryLiteralRuleUnchanged(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			"trailing literal above i32::MAX",
			"fn f() -> i32 { 9000000000 }\nfn main() { println(f()) }",
			"integer literal 9000000000 does not fit in i32",
		},
		{
			"returned literal above u8::MAX",
			"fn f() -> u8 { return 300 }\nfn main() { println(f()) }",
			"integer literal 300 does not fit in u8",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bag := checkCtorSrc(t, c.src)
			if !bag.HasErrors() {
				t.Fatalf("expected the error %q, got none", c.want)
			}
			var found bool
			for _, d := range bag.Errors() {
				if strings.Contains(d.Message, c.want) {
					found = true
				}
			}
			if !found {
				t.Fatalf("expected an error containing %q, got: %v", c.want, bag.Errors())
			}
		})
	}
}
