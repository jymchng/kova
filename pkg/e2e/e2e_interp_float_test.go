package e2e

import (
	"strings"
	"testing"
)

// An f-string part whose value is a float must render that value. The emitter's
// interp lowering is a chain of `else if` arms over the part's type, and a float
// had no arm at all: an unmatched part hit the chain's `else { continue }`, so it
// contributed no text and the surrounding literals ran together. `let b = 2.5;
// println(f"b = {b}")` therefore printed `b = ` while `println(b)` printed
// `2.5` -- one value, two spellings, the second one empty.
//
// README states the rule the fix restores: "No spec is the default rendering.
// `f"{n}"` and `println(n)` agree, and for a float both write `%g` (`3.14159`)".
// The rendered text is asserted by the integration fixtures
// (test_interp_default_matches_println compares interpolation against println,
// test_interp_format_spec records the float specs). This test pins the lowering,
// so a refactor that drops the float arm again fails with a readable reason
// instead of only as a text diff -- the same guard e2e_interp_char_test.go puts
// on the char arm, which regressed the same way.
//
// The fields are decoded by the checker and passed numerically, so the assertion
// can name them: prec -1 (none), ftype 0 (`%g`), width 0, align 1 (right), fill
// 32 (' '), zero 0.
func TestInterpFloatFormatsThroughTheF64Helper(t *testing.T) {
	const src = `fn main() {
    let b = 2.5
    println(f"b = {b}")
}
`
	r := CompileOK(t, src, true)
	if !r.HasIR {
		t.Fatal("no IR emitted")
	}
	if !strings.Contains(r.LLVMIR, "call i8* @kova_fmt_f64(") {
		t.Fatalf("a float interpolation does not call kova_fmt_f64, so the part "+
			"contributes no text (the `b = ` failure):\n%s", r.LLVMIR)
	}
	const defaultFields = ", i64 -1, i64 0, i64 0, i64 1, i64 32, i64 0, i64*"
	if !strings.Contains(r.LLVMIR, defaultFields) {
		t.Errorf("the default float part does not pass the `%%g` fields %q, so it "+
			"cannot print what println prints:\n%s", defaultFields, r.LLVMIR)
	}
	// The value must not also be rendered as an integer: `2.5` would become `2`.
	if strings.Contains(r.LLVMIR, "call void @kova_int_to_str(") {
		t.Errorf("a float part is still rendered through the integer helper:\n%s", r.LLVMIR)
	}
}

// An `f32` part is widened before it reaches the helper, because
// kova_fmt_f64 takes a `double`. Without the fpext the call would pass an i32-
// shaped `float` to a `double` parameter -- llc rejects the module, which is a
// build failure rather than the empty-part failure above.
func TestInterpF32IsWidenedBeforeFormatting(t *testing.T) {
	const src = `fn main() {
    let d = 1.25f32
    println(f"d = {d}")
}
`
	r := CompileOK(t, src, true)
	if !strings.Contains(r.LLVMIR, "call i8* @kova_fmt_f64(") {
		t.Fatalf("an f32 interpolation does not call kova_fmt_f64:\n%s", r.LLVMIR)
	}
	if !strings.Contains(r.LLVMIR, "fpext float") {
		t.Errorf("an f32 part is passed to the f64 helper without widening, so the "+
			"call's operand type does not match its parameter:\n%s", r.LLVMIR)
	}
}

// The shape the bug was found in: the f64 comes out of a struct field of a
// *monomorphised* generic, so its type at the interp site is the substituted one
// (`f64`), not the generic parameter. Every other interpolation fixture
// interpolates a plain local, so this is the one place where the part type has
// to follow the instantiation for a float.
//
// test_generic_nested_type_arg used to print the field directly to avoid this
// path; it interpolates now, and this test pins the lowering underneath it.
func TestInterpFloatFieldOfMonomorphisedGenericFormats(t *testing.T) {
	const src = `struct Box[T] {
    v: T,
}

fn wrap[T](x: T) -> Box[T] {
    return Box[T] { v: x }
}

fn main() {
    let b = wrap[f64](2.5)
    println(f"b = {b.v}")
}
`
	r := CompileOK(t, src, true)
	if !strings.Contains(r.LLVMIR, "call i8* @kova_fmt_f64(") {
		t.Errorf("the float field of a monomorphised generic contributes no text "+
			"to its f-string:\n%s", r.LLVMIR)
	}
	// Both instantiations of the same generic must not collapse into one: the
	// f64 field and the i32 field have to be lowered for their own types.
	const both = `struct Box[T] {
    v: T,
}

fn wrap[T](x: T) -> Box[T] {
    return Box[T] { v: x }
}

fn main() {
    let a = wrap[i32](7)
    let b = wrap[f64](2.5)
    println(f"a = {a.v}")
    println(f"b = {b.v}")
}
`
	r2 := CompileOK(t, both, true)
	if !strings.Contains(r2.LLVMIR, "call i8* @kova_fmt_f64(") {
		t.Errorf("the f64 instantiation lost its float formatting beside an i32 "+
			"instantiation of the same generic:\n%s", r2.LLVMIR)
	}
	if !strings.Contains(r2.LLVMIR, "call void @kova_int_to_str(") {
		t.Errorf("the i32 instantiation lost its integer formatting beside an f64 "+
			"instantiation of the same generic:\n%s", r2.LLVMIR)
	}
}
