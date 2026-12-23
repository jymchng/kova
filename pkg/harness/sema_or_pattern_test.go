// An or-pattern in a `match` arm: `(0, y) | (y, 0) => y`.
//
// The claim under test: `bind_match_pattern` bound every alternative into one
// scope and refused when any name was added, so an or-pattern that binds could
// not be analyzed. The rule is pkg/sema's `unifyOrAlternatives`
// (checker_pattern_structural.go): each alternative binds in its own scope and
// the arm body sees the names every alternative binds, at the first
// alternative's types. A disagreement is `E-PAT-OR`, whose message names both
// alternatives' bindings.
//
// Each program is compared byte for byte against stage-0 by
// runSemaUseTreeFixture and the expected codes are asserted.
package harness

import (
	"strings"
	"testing"
)

// TestSemaOrPatternAgrees pins the agreeing alternatives and the two ways they
// can disagree (a different name set, and a different type for one name).
func TestSemaOrPatternAgrees(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	cases := []struct {
		name  string
		src   string
		codes []string
	}{
		{
			name: "same_name_in_each_alternative",
			src: `fn main() {
    let p = (0, 5)
    let y = match p {
        (0, y) | (y, 0) => y,
        _ => -1,
    }
    println(y)
}
`,
		},
		{
			name: "different_names",
			src: `fn main() {
    let p = (0, 5)
    let sum = match p {
        (a, b) | (c, d) => 0,
        _ => 0,
    }
    println(sum)
}
`,
			codes: []string{"E-PAT-OR"},
		},
		{
			name: "one_name_with_two_types",
			src: `fn main() {
    let p = (0, true)
    let x = match p {
        (v, _) | (_, v) => 0,
        _ => 1,
    }
    println(x)
}
`,
			codes: []string{"E-PAT-OR"},
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			want, _ := runSemaUseTreeFixture(t, root, driver, tc.name, tc.src)
			body := strings.Join(want, "\n")
			for _, code := range tc.codes {
				if !strings.Contains(body, code) {
					t.Errorf("stage-0's body has no %s, so this case is not the evidence it is meant to be:\n  %s",
						code, body)
				}
			}
			if len(tc.codes) == 0 && len(want) != 0 {
				t.Errorf("stage-0 reports %d diagnostic(s) where this case is meant to be accepted:\n  %s",
					len(want), body)
			}
		})
	}
}
