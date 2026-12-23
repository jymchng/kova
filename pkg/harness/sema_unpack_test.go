// An unpack binding `let (a, b) = t` binds each name to its tuple member.
//
// The claim under test: `bind_pattern` handled only a plain identifier, so a
// tuple pattern refused ("this pattern") and a destructuring `let` was never
// analysed past its own line. The rule is pkg/sema's (checker_unpack.go): the
// initialiser's tuple type decides each member, a nested tuple pattern applies
// the same rule to a member, and a pattern whose arity cannot hold or whose
// value is not a tuple is E-UNPACK-ARITY at the pattern.
//
// Each program is compared byte for byte against stage-0 by
// runSemaUseTreeFixture and the expected codes are asserted, so an
// agreeing-but-empty pair cannot pass.
package harness

import (
	"strings"
	"testing"
)

// TestSemaUnpackBindingAgrees pins the accepted bindings and the two arity
// rejections.
func TestSemaUnpackBindingAgrees(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	cases := []struct {
		name  string
		src   string
		codes []string
	}{
		{
			name: "tuple_members_bound",
			src: `fn main() {
    let t = (1, true)
    let (a, b) = t
    println(a)
    println(b)
}
`,
		},
		{
			name: "nested_tuple_bound",
			src: `fn main() {
    let t = ((1, 2), (3, 4))
    let (a, (b, c)) = t
    println(a)
    println(b)
    println(c)
}
`,
		},
		{
			name: "nested_failure_leaves_inner_names_unbound",
			src: `fn main() {
    let t = ((1, 2), 3)
    let (a, (b, c)) = t
    println(b)
}
`,
			codes: []string{"E-UNPACK-ARITY", "E-TYPE-035"},
		},
		{
			name: "wildcard_member_binds_nothing",
			src: `fn main() {
    let t = (1, true, 2)
    let (a, _, c) = t
    println(a)
    println(c)
}
`,
		},
		{
			name: "arity_mismatch",
			src: `fn main() {
    let t = (1, true)
    let (a, b, c) = t
}
`,
			codes: []string{"E-UNPACK-ARITY"},
		},
		{
			name: "value_is_not_a_tuple",
			src: `fn main() {
    let x = 1
    let (a, b) = x
}
`,
			codes: []string{"E-UNPACK-ARITY"},
		},
		{
			name: "nested_arity_mismatch",
			src: `fn main() {
    let t = ((1, 2), true)
    let (a, (b, c)) = t
}
`,
			codes: []string{"E-UNPACK-ARITY"},
		},
		{
			name: "duplicate_binding",
			src: `fn main() {
    let (a, a) = (1, 2)
    println(a)
}
`,
			codes: []string{"E-UNPACK-DUP"},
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
