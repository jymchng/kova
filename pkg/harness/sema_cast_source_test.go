// A cast's source type, and the element type an index hands back.
//
// The claim under test: the cast rule already refuses an unknown source by
// name, so the fixtures stopped there while `call_ty` could not type a builtin
// and `index_ty` returned an unknown for an array's element. Both are answered
// now (`len` is usize, `byte_len` i64, an array or slice index is its element),
// so `xs[0] as i64` and `len(xs) as i32` reach `cast_verdict`.
//
// The second program pins the assignment rule behind the same family: a value
// whose integer type is visible and does not fit the target prints stage-0's
// E-TYPE-014 "cannot assign i64 to i32".
//
// Both programs are compared byte for byte against stage-0 by
// runSemaUseTreeFixture.
package harness

import (
	"strings"
	"testing"
)

// TestSemaCastSourceAgrees pins a cast of an index and of a builtin call, and
// the narrowing assignment message.
func TestSemaCastSourceAgrees(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	cases := []struct {
		name  string
		src   string
		codes []string
	}{
		{
			name: "cast_of_index_and_builtin",
			src: `fn width(xs: [i32; 3]) -> i32 {
    let a = xs[0] as i64
    let b = len(xs) as i32
    return a as i32 + b
}

fn main() {
    println(0)
}
`,
		},
		{
			name: "narrowing_assignment_is_reported",
			src: `fn big() -> i64 {
    return 1
}

fn main() {
    let mut x: i32 = 0
    x = big()
    println(x)
}
`,
			codes: []string{"E-TYPE-014"},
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
