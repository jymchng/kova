package e2e

import (
	"strings"
	"testing"
)

// End-to-end tests for integer literal magnitudes above i64::MAX.
//
// The parser converted a literal's magnitude with strconv.ParseInt(..., 64), so
// `let d: u64 = 9223372036854775808u64` was rejected before type checking and
// u64's own upper half was unwritable (`u64::MAX` is 18446744073709551615). The
// magnitude is now carried as a uint64 and emitted from its exact digits.
//
// These tests pin the emitted IR rather than the runtime, because the two ways
// the value could go wrong both show up there: a magnitude formatted through
// int64 would appear as a negative constant, and a u64 value printed through
// the signed helper (@kova_print_int) would print as a negative number.
//
// The runtime's declarations are emitted unconditionally, so every assertion
// about printing looks at the *call* sites, not at the declare block.

// TestU64MaxLiteralEmitsExactConstant is the core regression: the literal's
// digits must reach the IR unchanged, and no wrapped negative spelling may
// appear.
func TestU64MaxLiteralEmitsExactConstant(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    let d: u64 = 9223372036854775808u64
    println(d)
}
`, true)
	if !strings.Contains(r.LLVMIR, "9223372036854775808") {
		t.Errorf("IR does not contain the exact magnitude 9223372036854775808:\n%s", r.LLVMIR)
	}
	if strings.Contains(r.LLVMIR, "-9223372036854775808") {
		t.Errorf("IR contains a negative spelling of the magnitude (wrapped int64):\n%s", r.LLVMIR)
	}
}

// TestU64LiteralPrintingIsUnsigned pins the printing half: an unsigned value
// must go through the unsigned helper, since the signed one formats with %lld
// and would print u64::MAX as -1.
func TestU64LiteralPrintingIsUnsigned(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    let a: u64 = 18446744073709551615u64
    println(a)
    let b: u32 = 7u32
    println(b)
}
`, true)
	if !strings.Contains(r.LLVMIR, "call void @kova_print_u64") {
		t.Errorf("an unsigned value was not printed through @kova_print_u64:\n%s", r.LLVMIR)
	}
	if !strings.Contains(r.LLVMIR, "18446744073709551615") {
		t.Errorf("IR does not contain u64::MAX's digits:\n%s", r.LLVMIR)
	}
}

// TestSignedLiteralPrintingIsUnchanged is the guard rail for the printing
// change: signed values must keep using the signed helper (their output would
// differ for a negative value otherwise).
func TestSignedLiteralPrintingIsUnchanged(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    let a: i32 = 5
    println(a)
    let b: i64 = -9223372036854775808
    println(b)
}
`, true)
	if !strings.Contains(r.LLVMIR, "call void @kova_print_int") {
		t.Errorf("a signed value was not printed through @kova_print_int:\n%s", r.LLVMIR)
	}
	if strings.Contains(r.LLVMIR, "call void @kova_print_u64") {
		t.Errorf("a signed value was printed through the unsigned helper:\n%s", r.LLVMIR)
	}
}

// TestU64InterpolationAndToStringAreUnsigned pins the other two formatting
// paths. Both used the signed helper (koa_int_to_str formats with %lld), so a
// u64::MAX value interpolated into an f-string or converted with to_string()
// printed as -1.
func TestU64InterpolationAndToStringAreUnsigned(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    let a: u64 = 18446744073709551615u64
    println(f"v={a}")
    println(a.to_string())
}
`, true)
	if !strings.Contains(r.LLVMIR, "call void @kova_u64_to_str") {
		t.Errorf("an interpolated u64 value did not use @kova_u64_to_str:\n%s", r.LLVMIR)
	}
	if strings.Contains(r.LLVMIR, "call void @kova_int_to_str") {
		t.Errorf("an unsigned value was formatted through the signed helper:\n%s", r.LLVMIR)
	}
}

// TestLiteralAboveU64IsRejected pins the remaining boundary: one more than
// u64::MAX has no Kova integer type, so it is still an error - and the message
// names u64, the widest type, instead of i64.
func TestLiteralAboveU64IsRejected(t *testing.T) {
	r := CompileFail(t, `
fn main() {
    let x: u64 = 18446744073709551616
    println(x)
}
`)
	if !HasErrorContaining(r.Bag, "out of range for u64") {
		t.Errorf("expected an 'out of range for u64' diagnostic, got: %v", r.Bag.All())
	}
}

// TestLiteralAboveI64MaxIntoI64IsRejected pins that the wider parse did not
// disable the range check: a magnitude u64 holds but i64 does not is reported
// against the declared type.
func TestLiteralAboveI64MaxIntoI64IsRejected(t *testing.T) {
	r := CompileFail(t, `
fn main() {
    let x: i64 = 9223372036854775808
    println(x)
}
`)
	if !HasErrorContaining(r.Bag, "integer literal 9223372036854775808 does not fit in i64") {
		t.Errorf("expected the i64 range diagnostic, got: %v", r.Bag.All())
	}
}
