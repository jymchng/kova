// A range expression in value position: stage-0 reports E-TYPE-005 at the
// range and does not check its bounds.
//
// The claim under test: `range_as_value` in compiler/sema.kova reproduces
// pkg/sema's RangeExpr case - the `..` form is only meaningful as a `for`
// iterable, so as a value it is one E-TYPE-005 with stage-0's wording, at the
// range's span, and the bounds are *not* walked: `nope..5` names no
// E-TYPE-035 for `nope`. Before this landing the form refused with "a range
// expression".
//
// The iterable form (checkForRange, where the bounds are checked as integers
// and the loop variable gets their common numeric type) is reached through the
// `for` statement, which this slice refuses as a whole, so it is not pinned
// here.

package harness

import (
	"strings"
	"testing"
)

// TestSemaRangeExpressionAgrees pins the value-position rule byte for byte
// against stage-0, for the open and inclusive spellings. (Two spellings are
// left out because the front end cannot parse them: `..=2` has no lower bound,
// and an open-ended `1..` followed by another statement swallows it.)
func TestSemaRangeExpressionAgrees(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn main() {
    let a = nope..5
    let b = 1..=2
    println(0)
}
`
	want, got := runSemaUseTreeFixture(t, root, driver, "range_value", src)
	if len(want) != 2 {
		t.Fatalf("stage-0 was expected to report one E-TYPE-005 per range, got %d:\n  %s",
			len(want), strings.Join(want, "\n  "))
	}
	for i := range want {
		if !strings.Contains(want[i], "E-TYPE-005") {
			t.Fatalf("stage-0's diagnostic %d is not E-TYPE-005:\n  %s", i, want[i])
		}
		if !strings.Contains(got[i], "a range expression (`..`) is only supported as the iterable of a `for` loop") {
			t.Fatalf("the analyzer's line %d is not stage-0's message:\n  %s", i, got[i])
		}
	}
	text := strings.Join(got, "\n")
	if strings.Contains(text, "E-TYPE-035") {
		t.Errorf("the bounds of a range are not checked by stage-0, but the analyzer reported an undefined name:\n  %s", text)
	}
}
