// Rest patterns in a binding: `let [first, ..rest] = xs` and `let (a, ..) = t`.
//
// The claim under test: `bind_pattern` handled only tuple members, so an array
// pattern refused ("this pattern") and a tuple pattern with a `..` refused too,
// even though the corpus writes both. The rules are pkg/sema's
// (checker_unpack.go, `collectUnpackBindings`):
//
//   - a fixed array's length decides the arity; a slice or a `Vec` has no
//     compile-time length, so it needs a rest and the rest must be last;
//   - a named rest in an array pattern binds the remaining elements as a
//     `&[T]` view;
//   - a tuple's `..` binds no name at all - stage-0 rejects `..name` there
//     ("the remaining fields may have different types") - it only ignores the
//     members the pattern does not name.
//
// Each program is compared byte for byte against stage-0 by
// runSemaUseTreeFixture and the expected codes are asserted, so an
// agreeing-but-empty pair cannot pass.
package harness

import (
	"strings"
	"testing"
)

// TestSemaRestPatternAgrees pins the accepted rest forms and the rejections.
func TestSemaRestPatternAgrees(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	cases := []struct {
		name  string
		src   string
		codes []string
	}{
		{
			name: "array_rest_binds_a_slice",
			src: `fn main() {
    let xs: [i32; 3] = [1, 2, 3]
    let [first, ..rest] = xs
    println(first)
    println(rest[0])
}
`,
		},
		{
			name: "vec_rest_binds_a_slice",
			src: `fn take(xs: Vec[i32]) -> i32 {
    let [first, ..rest] = xs
    println(first)
    println(rest)
    return 0
}

fn main() {
    println(0)
}
`,
		},
		{
			name: "tuple_rest_ignores_the_tail",
			src: `fn main() {
    let t = (1, 2, 3)
    let (a, ..) = t
    println(a)
}
`,
		},
		{
			name: "tuple_rest_in_the_middle",
			src: `fn main() {
    let t = (1, 2, 3, 4)
    let (a, .., z) = t
    println(a)
    println(z)
}
`,
		},
		{
			name: "array_arity_mismatch",
			src: `fn main() {
    let xs: [i32; 3] = [1, 2, 3]
    let [a, b] = xs
}
`,
			codes: []string{"E-UNPACK-ARITY"},
		},
		{
			name: "slice_without_rest",
			src: `fn take(xs: &[i32]) -> i32 {
    let [a, b] = xs
    return a
}

fn main() {
    println(0)
}
`,
			codes: []string{"E-UNPACK-REST"},
		},
		{
			name: "not_a_sequence",
			src: `fn main() {
    let x = 1
    let [a, ..] = x
}
`,
			codes: []string{"E-UNPACK-ARITY"},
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
