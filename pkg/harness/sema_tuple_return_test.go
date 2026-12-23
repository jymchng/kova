// A tuple type in return position is resolved, and a returned tuple literal is
// checked element-wise against it.
//
// The claim under test: the declared-return boundary carried one scalar id, so
// `fn pair() -> (i32, bool)` was "a declared return type the slice cannot
// resolve" and every body behind it was refused. `resolve_type` already builds
// a tuple type from its members; the boundary now carries the written type and
// compares a tuple literal member by member, reporting stage-0's E-TYPE-015
// with both whole tuple types rendered.
//
// Each program below is compared byte for byte against stage-0 by
// runSemaUseTreeFixture - including the three rejection messages, which are
// the point: an accepted program and a program whose diagnostic was not
// reproduced are different results.
package harness

import (
	"strings"
	"testing"
)

// TestSemaTupleReturnAgrees pins the accepted tuple return and the three ways
// stage-0 rejects one (an element mismatch, a wrong arity, a non-tuple value).
func TestSemaTupleReturnAgrees(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	cases := []struct {
		name  string
		src   string
		codes []string
	}{
		{
			name: "accepted",
			src: `fn pair() -> (i32, bool) {
    return (1, true)
}

fn main() {
    println(0)
}
`,
		},
		{
			name: "element_mismatch",
			src: `fn pair() -> (i32, bool) {
    return (true, 1)
}

fn main() {
    println(0)
}
`,
			codes: []string{"E-TYPE-015"},
		},
		{
			name: "arity_mismatch",
			src: `fn pair() -> (i32, bool) {
    return (1, true, 2)
}

fn main() {
    println(0)
}
`,
			codes: []string{"E-TYPE-015"},
		},
		{
			name: "not_a_tuple",
			src: `fn pair() -> (i32, bool) {
    return 1
}

fn main() {
    println(0)
}
`,
			codes: []string{"E-TYPE-015"},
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
