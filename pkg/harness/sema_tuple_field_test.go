// A tuple field access `t.0` resolves to that member, and its two errors are
// stage-0's.
//
// The claim under test: the expression walker refused `ast::Expr::TupleFieldExpr`
// outright ("a tuple-field access"), so a program that read a tuple member was
// never analysed past it. stage-0 (pkg/sema/checker_exprs.go, the
// TupleFieldExpr case) dereferences the receiver, answers the member for an
// index inside the tuple, and reports E-TYPE-028 "tuple index out of range" or
// E-TYPE-030 "type X is not a tuple, so it has no field N" at the access.
//
// Each program is compared byte for byte against stage-0 by
// runSemaUseTreeFixture, and the expected codes are asserted so an
// agreeing-but-empty pair cannot pass.
package harness

import (
	"strings"
	"testing"
)

// TestSemaTupleFieldAccessAgrees pins the accepted member reads and the two
// rejections.
func TestSemaTupleFieldAccessAgrees(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	cases := []struct {
		name  string
		src   string
		codes []string
	}{
		{
			name: "members_read",
			src: `fn main() {
    let t = (1, true)
    println(t.0)
    println(t.1)
}
`,
		},
		{
			name: "nested_member",
			src: `fn main() {
    let u = ((3, 4), 5)
    println(u.0.1)
}
`,
		},
		{
			name: "reference_receiver",
			src: `fn first(r: &(i32, i32)) -> i32 {
    return r.0
}

fn main() {
    println(0)
}
`,
		},
		{
			name: "index_out_of_range",
			src: `fn main() {
    let t = (1, 2)
    println(t.5)
}
`,
			codes: []string{"E-TYPE-028"},
		},
		{
			name: "receiver_is_not_a_tuple",
			src: `fn main() {
    let x = 1
    println(x.0)
}
`,
			codes: []string{"E-TYPE-030"},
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
