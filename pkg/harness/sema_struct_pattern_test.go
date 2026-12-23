// Struct patterns in a `let` binding: `let Point { x, .. } = p`.
//
// The claim under test: `bind_pattern` refused every struct pattern
// ("this pattern"), so the fixtures that unpack a struct were never analysed
// past their own line. The rule is pkg/sema's `checker_unpack.go`
// (StructPattern): each named field binds against its declared type, an
// unknown field is E-UNPACK-FIELD at the field, and a field omitted without
// `..` is E-UNPACK-FIELD at the pattern.
//
// Each program is compared byte for byte against stage-0 by
// runSemaUseTreeFixture and the expected codes are asserted, so an
// agreeing-but-empty pair cannot pass.
package harness

import (
	"strings"
	"testing"
)

// TestSemaStructPatternAgrees pins shorthand and explicit fields, the rest, and
// the two E-UNPACK-FIELD rejections.
func TestSemaStructPatternAgrees(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	cases := []struct {
		name  string
		src   string
		codes []string
	}{
		{
			name: "all_fields_bound",
			src: `struct Point { x: i32, y: i32 }

fn main() {
    let p = Point { x: 1, y: 2 }
    let Point { x, y } = p
    println(x)
    println(y)
}
`,
		},
		{
			name: "rest_ignores_the_remaining_fields",
			src: `struct Point { x: i32, y: i32 }

fn main() {
    let p = Point { x: 1, y: 2 }
    let Point { x, .. } = p
    println(x)
}
`,
		},
		{
			name: "explicit_sub_pattern",
			src: `struct Point { x: i32, y: i32 }

fn main() {
    let p = Point { x: 1, y: 2 }
    let Point { x: mx, .. } = p
    println(mx)
}
`,
		},
		{
			name: "unknown_field",
			src: `struct Point { x: i32, y: i32 }

fn main() {
    let p = Point { x: 1, y: 2 }
    let Point { z } = p
}
`,
			codes: []string{"E-UNPACK-FIELD"},
		},
		{
			name: "omitted_field_without_rest",
			src: `struct Point { x: i32, y: i32 }

fn main() {
    let p = Point { x: 1, y: 2 }
    let Point { x } = p
}
`,
			codes: []string{"E-UNPACK-FIELD"},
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
