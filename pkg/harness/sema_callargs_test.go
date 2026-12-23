// A call argument of a declared type is compared with its parameter type.
//
// The claim under test: `lenient_arg` in compiler/sema.kova decides the two
// pairs the corpus measured as refusals - a struct or enum at a scalar
// parameter, and a declared type at another declared type - as stage-0's
// E-CALL-112 mismatch, because its argument matrix has no conversion between
// them (the coercions it does have all take a container parameter, which stays
// undecided). Each case is compared byte for byte against stage-0.

package harness

import (
	"strings"
	"testing"
)

// TestSemaCallArgDeclaredTypeAgrees pins the decided pairs and one accepted
// argument of the same declared type.
func TestSemaCallArgDeclaredTypeAgrees(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	cases := []struct {
		name  string
		src   string
		count int      // how many diagnostics stage-0 reports
		want  []string // substrings the diagnostic text must hold
	}{
		{
			name: "declared_at_scalar",
			src: `struct P { a: i32 }

fn f(x: i64) { println(x) }

fn main() {
    let p = P { a: 7 }
    f(p)
}
`,
			count: 1,
			want: []string{
				"E-CALL-112",
				"type mismatch in call to `f`",
				"argument 1 has type P, but the parameter has type i64",
			},
		},
		{
			name: "declared_at_other_declared",
			src: `struct A { x: i32 }
struct B { y: i32 }

fn take(a: A) -> i32 { return a.x }

fn main() -> i32 {
    println(take(B { y: 10 }))
    return 0
}
`,
			count: 1,
			want: []string{
				"E-CALL-112",
				"type mismatch in call to `take`",
				"argument 1 has type B, but the parameter has type A",
			},
		},
		{
			name: "declared_at_same_declared",
			src: `struct A { x: i32 }

fn take(a: A) -> i32 { return a.x }

fn main() -> i32 {
    println(take(A { x: 1 }))
    return 0
}
`,
			count: 0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			want, got := runSemaUseTreeFixture(t, root, driver, tc.name, tc.src)
			if len(want) != tc.count {
				t.Fatalf("stage-0 reports %d diagnostic(s), want %d:\n  %s",
					len(want), tc.count, strings.Join(want, "\n  "))
			}
			text := strings.Join(got, "\n")
			for _, needle := range tc.want {
				if !strings.Contains(text, needle) {
					t.Errorf("the analyzer's diagnostics do not hold %q:\n  %s",
						needle, text)
				}
			}
		})
	}
}
