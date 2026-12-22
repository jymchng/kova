// A comprehension: the iterable is walked, the binding is in scope for that
// clause's filters and for the element expression, and the diagnostics stage-0
// reports for the decidable cases are reproduced.
//
// The claim under test: `walk_comprehension` in compiler/sema.kova checks a
// comprehension the way `checkComprehension` does - a non-iterable domain is
// E-CALL-079 at the iterable, a non-bool filter is E-TYPE-021 at the filter,
// and the element expression sees the clause variable. Before this landing the
// whole form refused with "a comprehension".
//
// The accepted program iterates a string, because that is the one iterable this
// slice can both type and walk (`&str` binds a `char`): an array literal is
// refused by its own arm, so a comprehension over `[1, 2, 3]` stops there.
//
// Each program is compared byte for byte against stage-0.

package harness

import (
	"strings"
	"testing"
)

// TestSemaComprehensionAgrees pins the rule: the accepting shape and the two
// diagnostics it can decide.
func TestSemaComprehensionAgrees(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	cases := []struct {
		name  string
		src   string
		count int      // how many diagnostics stage-0 reports
		want  []string // substrings the diagnostic text must hold
	}{
		{
			name: "comprehension_ok",
			src: `fn main() {
    let cs = [c for c in "abc"];
    println(0);
}
`,
			count: 0,
		},
		{
			name: "comprehension_filter_ok",
			src: `fn main() {
    let cs = [c for c in "abc" if true];
    println(0);
}
`,
			count: 0,
		},
		{
			name: "comprehension_not_iterable",
			src: `fn main() {
    let xs = [x for x in 5];
    println(0);
}
`,
			count: 1,
			want: []string{
				"E-CALL-079",
				"a comprehension needs an iterable type (an array, a slice, a `Vec` or a string), but this is i32",
			},
		},
		{
			name: "comprehension_filter_not_bool",
			src: `fn main() {
    let xs = [c for c in "abc" if 1];
    println(0);
}
`,
			count: 1,
			want: []string{
				"E-TYPE-021",
				"comprehension filter must be bool, got i32",
			},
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
