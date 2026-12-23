// A match arm's result type, and the arm whose pattern was rejected.
//
// The claim under test: a rejected pattern is stage-0's `WildPat{Rejected:
// true}` - its body is walked, but it constrains no result type. This slice
// kept the body's `()` for a rejected `[a, b]` arm, so the join `() vs i32`
// failed and the sequence arity error was replaced by an arm-result refusal.
// `bind_match_pattern` now records the rejection and both `walk_match` and
// `match_ty` type that arm as never, which the join skips.
//
// The program is the corpus shape (`[a, b]` over a 3-array) and is compared
// byte for byte with stage-0 by runSemaUseTreeFixture: stage-0 prints only the
// arity error, and so must the analyzer.
package harness

import "testing"

// TestSemaArmResultRejectedArmAgrees pins the one real diagnostic of a
// mismatched sequence arm, with no follow-on arm-result refusal.
func TestSemaArmResultRejectedArmAgrees(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn sum(xs: [i32; 3]) -> i32 {
    let r = match xs {
        [a, b] => a + b,
        _ => -1,
    }
    return r
}
`
	runSemaUseTreeFixture(t, root, driver, "arm_result_rejected", src)
}
