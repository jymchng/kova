// Tests for lowering a float literal to an LLVM floating-point constant.
//
// `fmt.Sprintf("%v", v.Val)` printed a whole-number value without a fractional
// part ("0", "1"), and LLVM lexes that as an *integer* constant, so
// `store double 0, double* %v.1` made llc reject the whole module with
// "integer constant must have integer type" - a `0.0` / `1.0` / `0.0f32` /
// `1.0f32` literal could not be built at all. The same formatter also printed
// an f32 value with float64 precision ("0.1"), which LLVM rejects for a `float`
// target ("floating point constant invalid for type"), because the decimal has
// to be exactly representable as a float32.
//
// llvmFloatConst renders the literal for LLVM instead: it always keeps a '.'
// (LLVM only lexes a floating-point literal that contains one), and for an f32
// literal it emits the shortest decimal that round-trips as a *double* for the
// float32 value, so LLVM's double -> float conversion is exact.
package llvm

import (
	"math"
	"strings"
	"testing"
)

// TestLLVMFloatConst pins the formatter contract for the spellings the goal
// names (0.0 / 1.0 / 0.0f32 / 1.0f32) plus the shapes that used to be rejected
// for other reasons: a whole number in exponent range (no '.' in `%v`'s
// output), an f32 value that is not exactly representable (needs the float32
// rounding), and the non-finite values `1e400` reaches.
func TestLLVMFloatConst(t *testing.T) {
	cases := []struct {
		name string
		val  float64
		f32  bool
		want string
	}{
		{"f64 zero", 0, false, "0.0"},
		{"f64 one", 1, false, "1.0"},
		{"f32 zero", 0, true, "0.0"},
		{"f32 one", 1, true, "1.0"},
		{"f64 half", 0.5, false, "0.5"},
		{"f64 negative whole", -2, false, "-2.0"},
		{"f64 whole in exponent range", 1e6, false, "1.0e+06"},
		{"f64 small exponent", 1e-10, false, "1.0e-10"},
		{"f64 large exponent", 1e100, false, "1.0e+100"},
		{"f64 tenth keeps double precision", 0.1, false, "0.1"},
		{"f32 tenth rounds to float32", 0.1, true, "0.10000000149011612"},
		{"f32 fifth rounds to float32", 0.2, true, "0.20000000298023224"},
		{"f32 max stays float32", 3.4028234663852886e+38, true, "3.4028234663852886e+38"},
		{"f64 +Inf", math.Inf(1), false, "0x7FF0000000000000"},
		{"f64 -Inf", math.Inf(-1), false, "0xFFF0000000000000"},
		{"f64 NaN", math.NaN(), false, "0x7FF8000000000000"},
		{"f32 +Inf", math.Inf(1), true, "0x7FF0000000000000"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := llvmFloatConst(tc.val, tc.f32)
			if got != tc.want {
				t.Fatalf("llvmFloatConst(%v, f32=%v) = %q, want %q", tc.val, tc.f32, got, tc.want)
			}
			// The property that actually keeps llc happy: a finite constant
			// must contain a '.', or LLVM lexes it as an integer constant.
			if !math.IsInf(tc.val, 0) && !math.IsNaN(tc.val) && !strings.Contains(got, ".") {
				t.Errorf("finite constant %q has no '.': LLVM would lex it as an integer", got)
			}
		})
	}
}

// TestFloatLiteralLowersToFloatConstant is the IR-level half: the four
// spellings from the goal must reach the module as constants a float type
// accepts, not as the bare integer tokens `%v` produced.
func TestFloatLiteralLowersToFloatConstant(t *testing.T) {
	ir, _ := compileToIR(t, `
fn main() {
    let a: f64 = 0.0
    let b: f64 = 1.0
    let c: f32 = 0.0f32
    let d: f32 = 1.0f32
    print(a)
    print(b)
    print(c)
    print(d)
}
`)
	main := functionBody(t, ir, "define i32 @__kova_main()")
	for _, want := range []string{
		"store double 0.0,",
		"store double 1.0,",
		"store float 0.0,",
		"store float 1.0,",
	} {
		if !strings.Contains(main, want) {
			t.Errorf("expected %q in main; got:\n%s", want, main)
		}
	}
	// The pre-fix output: a bare integer constant for a float type. Match the
	// exact token so `store double 0.0,` cannot satisfy the check.
	for _, bad := range []string{
		"store double 0,", "store double 1,",
		"store float 0,", "store float 1,",
	} {
		if strings.Contains(main, bad) {
			t.Errorf("float literal lowered to an integer constant (%q); got:\n%s", bad, main)
		}
	}
}

// TestFloatLiteralLoweringMatchesWidth covers the width half of the fix: an f32
// literal must be exactly representable as a float32, so it is emitted with the
// float32 value's double precision (`0.10000000149011612`, not `0.1`), while an
// f64 literal keeps the double spelling.
func TestFloatLiteralLoweringMatchesWidth(t *testing.T) {
	ir, _ := compileToIR(t, `
fn main() {
    let narrow: f32 = 0.1f32
    let wide: f64 = 0.1
    print(narrow)
    print(wide)
}
`)
	main := functionBody(t, ir, "define i32 @__kova_main()")
	if !strings.Contains(main, "store float 0.10000000149011612,") {
		t.Errorf("f32 literal 0.1 must be emitted as its float32 value; got:\n%s", main)
	}
	if !strings.Contains(main, "store double 0.1,") {
		t.Errorf("f64 literal 0.1 must keep the double spelling; got:\n%s", main)
	}
}
