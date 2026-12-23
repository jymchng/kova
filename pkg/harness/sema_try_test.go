// The `?` operator: its operand is walked, and a non-Result operand is
// stage-0's E-TYPE-002 at the expression.
//
// The claim under test: `walk_try` in compiler/sema.kova checks `e?` the way
// stage-0 does as far as this slice can decide - the operand is walked and
// typed, and when the type is known and is not a `Result<T, E>` the analyzer
// emits E-TYPE-002 with stage-0's own span (the whole `e?`, ending at the next
// token) and message. Before this landing the form refused with "a `try`
// expression".
//
// The program below is compared byte for byte against stage-0. It stops at the
// first rule on purpose: an operand that *is* a Result needs the catch-clause
// and function-return compatibility rules, which compare trait-level types this
// slice does not model, so that case refuses by name.

package harness

import (
	"strings"
	"testing"
)

// TestSemaTryExpressionAgrees pins the one diagnostic the slice can decide.
func TestSemaTryExpressionAgrees(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn main() {
    let x: i32 = 1
    let v = x?
    println(0)
}
`
	want, got := runSemaUseTreeFixture(t, root, driver, "try_non_result", src)
	if len(want) != 1 || !strings.Contains(want[0], "E-TYPE-002") {
		t.Fatalf("stage-0 was expected to report exactly one E-TYPE-002 for `x?` on an i32, got:\n  %s",
			strings.Join(want, "\n  "))
	}
	if !strings.Contains(got[0], "? operator requires a Result<T, E> value, got i32") {
		t.Fatalf("the analyzer's line is not stage-0's message:\n  %s", got[0])
	}
}
