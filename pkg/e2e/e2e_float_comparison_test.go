package e2e

import (
	"strings"
	"testing"
)

// Float equality and inequality, at the IR level.
//
// `==` and `!=` used to fall through to `icmp` for every type that was not an
// integer or a bool, which includes all three float widths. `icmp` on a float is
// not a misleading comparison, it is invalid IR, so a program that compared two
// floats never linked:
//
//	llc: error: icmp requires integer operands
//	     %tmp.8 = icmp eq double %ld.7, 1.5
//
// The predicates matter as much as the instruction. `==` on floats is `oeq`
// (ordered equal) and `!=` is `une` (unordered or unequal), which is what makes
// NaN compare false to itself under `==` and true under `!=`; `one` would answer
// false for `NaN != NaN` and quietly disagree with IEEE-754 and with every other
// language.
//
// The executable half is tests/integration/test_float_comparison.kova.

// TestFloatEqualityUsesTheFloatDomain pins the instruction and both predicates,
// and that the integer path is untouched.
func TestFloatEqualityUsesTheFloatDomain(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    let a: f64 = 1.5
    let b: f16 = 0.5 as f16
    let c: f32 = 0.5 as f32
    let i: i32 = 1
    let n: f64 = 0.0 / 0.0
    if a == 1.5 { println(1) }
    if a != 2.5 { println(2) }
    if b == 0.5 as f16 { println(3) }
    if b != 1.0 as f16 { println(4) }
    if n != n { println(5) }
    if i == 1 { println(6) }
    if i != 2 { println(7) }
    if c == 0.5 as f32 { println(8) }
    if c != 1.0 as f32 { println(9) }
}
`, true)
	body := functionBody(t, r.LLVMIR, "i32 @__kova_main()")

	// The float comparisons are fcmp, with the ordered predicate for `==` and the
	// unordered-or-unequal one for `!=`. All three widths are required: the
	// predicate is chosen from the operand type, so a fix that only special-cased
	// `double` (the width the original error message named) would leave `half` and
	// `float` unasserted and still look green.
	for _, want := range []string{
		"fcmp oeq double",
		"fcmp une double",
		"fcmp oeq float",
		"fcmp une float",
		"fcmp oeq half",
		"fcmp une half",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("no `%s` in the emitted IR, so that comparison is not being "+
				"made in the float domain:\n%s", want, body)
		}
	}
	// An `icmp` on a float operand is invalid IR; llc rejects the module, so this
	// is the assertion that would have caught the original bug at the IR level
	// rather than at link time.
	for _, bad := range []string{
		"icmp eq double", "icmp ne double",
		"icmp eq half", "icmp ne half",
		"icmp eq float", "icmp ne float",
	} {
		if strings.Contains(body, bad) {
			t.Errorf("`%s` is emitted: an integer comparison on a float operand, "+
				"which llc rejects:\n%s", bad, body)
		}
	}
	// The integer path keeps its integer comparison.
	if !strings.Contains(body, "icmp eq i32") || !strings.Contains(body, "icmp ne i32") {
		t.Errorf("integer equality is no longer an icmp, so the fix reached the "+
			"integer path too:\n%s", body)
	}
}
