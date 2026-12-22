// A default parameter is checked where stage-0 checks it - at the call site -
// and the analyzer reproduces stage-0's two declaration-time diagnostics.
//
// The claim under test: `check_call_defaults` in compiler/sema.kova applies
// validateParamDefaults when a call to a known function is walked - a required
// parameter after a defaulted one is E-CALL-098 at the parameter, and a default
// whose type is not usable at the parameter's declared type is E-CALL-120 at
// the default, typed in the scope of the parameters before it. Before this
// landing every such program refused with "a default parameter" (15 corpus
// fixtures).
//
// The rule deliberately does not fire on a function nobody calls: stage-0
// validates defaults from the call rule, not from resolution, so an uncalled
// `fn f(x: i32 = "not an int")` is silent. That case is pinned below, because a
// declaration-time check would look right on every fixture that calls the
// function and be wrong on this one.
//
// Each program is compared byte for byte against stage-0, so a message that is
// merely similar fails here.

package harness

import (
	"strings"
	"testing"
)

// TestSemaDefaultParameterAgrees pins the default-parameter rule on the
// accepting shapes and on both diagnostics.
func TestSemaDefaultParameterAgrees(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	cases := []struct {
		name  string
		src   string
		count int      // how many diagnostics stage-0 reports
		want  []string // substrings the diagnostic text must hold
	}{
		{
			name: "default_param_ok",
			src: `fn f(x: i32 = 1, y: i32 = 2) -> i32 {
    return x + y
}

fn main() {
    println(f());
    println(f(10));
}
`,
			count: 0,
		},
		{
			name: "default_param_ref_earlier",
			src: `fn configure(base: i32, doubled: i32 = base * 2) -> i32 {
    return doubled
}

fn main() {
    println(configure(10));
}
`,
			count: 0,
		},
		{
			name: "default_param_uncalled_is_silent",
			src: `fn f(x: i32 = "not an int") -> i32 {
    return x
}

fn main() {
    println(0);
}
`,
			count: 0,
		},
		{
			name: "default_param_bad_type",
			src: `fn f(x: i32 = "not an int") -> i32 {
    return x
}

fn main() {
    println(f());
}
`,
			count: 1,
			want: []string{
				"E-CALL-120",
				"the default value for parameter `x` has type &str, but the parameter has type i32",
			},
		},
		{
			name: "default_param_bad_order",
			src: `fn f(a: i32 = 1, b: i32) -> i32 {
    return a + b
}

fn main() {
    println(f(1, 2));
}
`,
			count: 1,
			want: []string{
				"E-CALL-098",
				"parameter `b` has no default, but follows a parameter with a default",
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
