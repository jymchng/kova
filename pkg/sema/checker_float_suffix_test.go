package sema

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Tests for the float literal suffix.
//
// The checker read the suffix of a float literal, found no type for it, and
// kept the f64 default *silently*: `1.5f16` and `1.5f128` type-checked as
// unsuffixed f64 with no diagnostic, so the suffix the reader wrote was
// discarded without a word. It was then blamed on whatever the literal was
// written beside:
//
//	let b: f16 = 1.5f16
//	// error[E-TYPE-014]: cannot assign f64 to <unknown>
//
// `<unknown>` was a second bug: `Type.String` had no case for TypeF16, so the
// annotation the message was about printed as the fallback spelling. The
// reader was told that f64 - the type they never asked for - does not fit a
// type with no name.
//
// A float literal's suffix is a closed set - `f32` and `f64` - because `f16`
// and `f128` are type *names* reachable through `as` and through an annotation
// (chapter 03 section 2.4), not literal suffixes. Naming a type without a
// suffix is a mistake in the literal, so it is reported at the literal
// (E-TYPE-043), once, and the positions the literal is written in do not
// report the consequences of the type it would otherwise have had.

// TestFloatBadSuffixIsReportedAtTheLiteral pins the diagnostic itself:
// `1.5f16` is one error, at the literal, and it names the suffix that is wrong
// and the type the value therefore has.
func TestFloatBadSuffixIsReportedAtTheLiteral(t *testing.T) {
	_, bag := analyze(t, `fn main() {
    let x = 1.5f16
    println(x)
}
`)
	requireErrorCode(t, bag, diagnostics.EType043)
	requireErrorContaining(t, bag, `"f16" is not a float literal suffix`)
	requireErrorContaining(t, bag, "so the literal has type f64")
	if n := len(bag.Errors()); n != 1 {
		t.Fatalf("expected exactly 1 error for one bad suffix, got %d: %v", n, bag.Errors())
	}
}

// TestFloatBadSuffixDoesNotCascadeIntoTheAnnotation: the annotation is not at
// fault in `let b: f16 = 1.5f16`, so the only diagnostic is the one at the
// suffix. The literal adopts the adjacent float type instead of keeping f64,
// which is also what makes the comparison below check - and run - in f16
// rather than comparing an f16 with an f64.
func TestFloatBadSuffixDoesNotCascadeIntoTheAnnotation(t *testing.T) {
	_, bag := analyze(t, `fn main() {
    let b: f16 = 1.5f16
    println(b == 1.5f16)
}
`)
	if !bag.HasErrors() {
		t.Fatal("expected the two bad suffixes to be reported")
	}
	for _, d := range bag.Errors() {
		if d.Code != diagnostics.EType043 {
			t.Errorf("bad suffix cascaded into %s: %s", d.Code, d.Message)
		}
	}
	if n := len(bag.Errors()); n != 2 {
		t.Fatalf("expected one error per bad suffix (2), got %d: %v", n, bag.Errors())
	}
}

// TestFloatValidSuffixesStillTypeCheck: the fix must not turn the suffixes the
// language does have into errors.
func TestFloatValidSuffixesStillTypeCheck(t *testing.T) {
	_, bag := analyze(t, `fn main() {
    let a: f32 = 1.5f32
    let b: f64 = 2.5f64
    let c = 1.5e3
    println(a)
    println(b)
    println(c)
}
`)
	requireNoErrors(t, bag)
}

// TestF16IsNamedInTypeErrors: `f16` is a real type, so a diagnostic that has to
// name it must print `f16`, not the `<unknown>` fallback. The value reaches f16
// through `as`, which is the spelling chapter 03 section 2.4 allows.
func TestF16IsNamedInTypeErrors(t *testing.T) {
	_, bag := analyze(t, `fn main() {
    let h: f16 = 2.5 as f16
    let x: f32 = h
    println(x)
}
`)
	requireErrorContaining(t, bag, "cannot assign f16 to f32")
	requireErrorContaining(t, bag, "f16")
	for _, d := range bag.Errors() {
		if strings.Contains(d.Message, "<unknown>") {
			t.Errorf("message names no type: %s", d.Message)
		}
	}
}

// TestF128IsNamedInTypeErrors covers the other spelling chapter 03 section 2.4
// recognizes. `f128` resolves to `()`, so no value of that type should exist;
// if the checker ever produces one, the message must still name it rather than
// print the fallback spelling. This is a render-only guard: it asserts the
// Type.String case, not that f128 is usable.
func TestF128IsNamedInTypeErrors(t *testing.T) {
	tt := NewTypeTable()
	if got := (&Type{Kind: TypeF128}).String(); got != "f128" {
		t.Fatalf("f128 renders as %q, want \"f128\"", got)
	}
	if got := tt.F16.String(); got != "f16" {
		t.Fatalf("f16 renders as %q, want \"f16\"", got)
	}
}
