// An enum pattern in a `match` arm.
//
// The claim under test: `bind_match_pattern` refused `Shape::Circle(r)` as
// "this pattern". The rule is pkg/sema's (checker_calls.go, the EnumPattern
// case and checker_enums.go resolveEnumScrutinee): a variant's payload fields
// bind by position, a unit variant binds nothing, and a pattern whose enum is
// not the scrutinee's type is E-ENUM-012 at the pattern - stage-0 reports it
// and keeps checking, so the arm body's use of the unbound payload name is
// reported as well.
//
// The enum-vs-scrutinee half is the reachable one today: a match whose
// scrutinee *is* a file-declared enum refuses earlier, at the scrutinee rule
// ("a `match` whose exhaustiveness this slice cannot decide"), before any arm
// pattern is bound. That is recorded rather than hidden.
//
// Each program is compared byte for byte against stage-0 by
// runSemaUseTreeFixture and the expected codes are asserted.
package harness

import (
	"strings"
	"testing"
)

// TestSemaEnumPatternAgrees pins the E-ENUM-012 shape and its cascade.
func TestSemaEnumPatternAgrees(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	cases := []struct {
		name  string
		src   string
		codes []string
	}{
		{
			name: "enum_variant_against_a_non_enum_scrutinee",
			src: `enum Shape { Circle(i32), Point }

fn main() {
    let x = 5
    match x {
        Shape::Circle(r) => println(r),
        Shape::Point => println(0),
    }
}
`,
			codes: []string{"E-ENUM-012", "E-TYPE-035"},
		},
		{
			name: "unit_enum_variant_against_a_non_enum_scrutinee",
			src: `enum Shape { Circle(i32), Point }

fn main() {
    let x = 5
    match x {
        Shape::Point => println(0),
        _ => println(1),
    }
}
`,
			codes: []string{"E-ENUM-012"},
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
		})
	}
}
