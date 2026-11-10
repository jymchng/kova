package e2e

import (
	"strings"
	"testing"
)

// An f-string part must render a char as the character, because that is what
// `println(c)` prints: README's rule is "No spec is the default rendering.
// `f"{n}"` and `println(n)` agree". The interp arm used to zext the code point
// and call kova_int_to_str, so `f"{'e'}"` rendered `101` and `f"before{nl}"`
// with a newline rendered `before10` -- a newline replaced by two characters
// that only look like a number. Both spellings now go through the one encoder,
// kova_char_to_utf8 (see runtime/kova.c).
//
// The integration fixture test_interp_default_matches_println compares the
// rendered text against what println writes; this test pins the lowering, so a
// future refactor that reintroduces a numeric path fails here with a readable
// reason instead of only as a text diff in a fixture.
func TestInterpCharFormatsThroughTheUtf8Encoder(t *testing.T) {
	const src = `fn main() {
    let c = 'e'
    println(f"c = {c}")
}
`
	r := CompileOK(t, src, true)
	if !r.HasIR {
		t.Fatal("no IR emitted")
	}
	if !strings.Contains(r.LLVMIR, "call i64 @kova_char_to_utf8(") {
		t.Errorf("char interpolation does not call kova_char_to_utf8, so it cannot produce "+
			"the bytes println(c) writes:\n%s", r.LLVMIR)
	}
	// The numeric path is what regressed: a char part must not be formatted as
	// an integer. No other expression in this program is an integer. (The
	// declaration of every runtime helper is emitted unconditionally, so the
	// assertion is on the *call*, not on the name.)
	if strings.Contains(r.LLVMIR, "call void @kova_int_to_str(") {
		t.Errorf("char interpolation still renders through kova_int_to_str:\n%s", r.LLVMIR)
	}
	// The buffer the encoder writes into must have room for four bytes, the
	// longest UTF-8 sequence: a one-byte buffer would overflow on a non-ASCII
	// char.
	if !strings.Contains(r.LLVMIR, "alloca [4 x i8]") {
		t.Errorf("no four-byte encoding buffer in the char path:\n%s", r.LLVMIR)
	}
}

// TestInterpIntStillFormatsThroughIntToString keeps the guard above from
// passing vacuously: the integer path must keep using the integer helper, so
// "no kova_int_to_str" in the char test means something.
func TestInterpIntStillFormatsThroughIntToString(t *testing.T) {
	const src = `fn main() {
    let n = 42
    println(f"n = {n}")
}
`
	r := CompileOK(t, src, true)
	// The runtime is Kova source compiled into the same module now, so the
	// module as a whole always contains its own char-encoder call (from
	// kova_print_char in std/runtime/format.kova). The interpolation this test
	// is about is lowered into the program's main, so that is the body to look
	// at - scoping it here keeps the assertion about the *program's* path.
	main := functionBody(t, r.LLVMIR, "i32 @__kova_main")
	if !strings.Contains(main, "call void @kova_int_to_str(") {
		t.Errorf("integer interpolation no longer uses kova_int_to_str:\n%s", main)
	}
	if strings.Contains(main, "call i64 @kova_char_to_utf8(") {
		t.Errorf("integer interpolation calls the char encoder:\n%s", main)
	}
}

// A char part that carries a spec keeps its text form and is padded as text:
// the spec changes the layout, never the bytes of the character. This is the
// half of the same bug that the numeric path made self-contradictory -- the
// checker classifies a char as text (it accepts `s`, rejects `x`) while codegen
// padded the digits of its code point.
func TestInterpCharWithSpecPadsTheCharacter(t *testing.T) {
	const src = `fn main() {
    let c = 'e'
    println(f"[{c:>4}]")
}
`
	r := CompileOK(t, src, true)
	if !strings.Contains(r.LLVMIR, "call i64 @kova_char_to_utf8(") {
		t.Errorf("a spec on a char dropped the character encoding:\n%s", r.LLVMIR)
	}
	// The padding of text goes through kova_fmt_str, which takes the text's
	// pointer and length; the char's encoded length is what it is given.
	if !strings.Contains(r.LLVMIR, "@kova_fmt_str") {
		t.Errorf("a width on a char did not pad it:\n%s", r.LLVMIR)
	}
}
