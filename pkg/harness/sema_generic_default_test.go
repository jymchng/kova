// A generic parameter may carry a default, and a written argument list
// shorter than the parameter count is completed from it.
//
// The claim under test: `struct Entry[K, V = i32]` used to refuse at the
// declaration ("a generic parameter with a default"), and `Entry[bool]` used
// to refuse at the type ("a type argument list on a declared type"). The slice
// now records each parameter (name and default) so `Entry[bool]` resolves as
// `Entry<bool, i32>`, while the shapes it cannot decide refuse by name: a
// required parameter after a defaulted one, a list longer than the count, and a
// list that omits a parameter with no default.

package harness

import (
	"strings"
	"testing"
)

// TestSemaGenericDefaultAgrees pins the accepting half: the declaration and a
// shorter argument list are analyzed by both sides.
func TestSemaGenericDefaultAgrees(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `struct Entry[K, V = i32] {
    key: K,
    value: V,
}

fn first(e: Entry[bool]) -> i32 {
    return 0;
}

fn main() {
    println(0);
}
`
	want, got := runSemaUseTreeFixture(t, root, driver, "generic_default", src)
	if len(want) != 0 {
		t.Fatalf("stage-0 reports %d diagnostic(s) for a defaulted parameter, so this is not the accepting shape it is meant to be:\n  %s",
			len(want), strings.Join(want, "\n  "))
	}
	if len(got) != 0 {
		t.Fatalf("a defaulted parameter is modelled, but the analyzer reports %d diagnostic(s):\n  %s",
			len(got), strings.Join(got, "\n  "))
	}
}

// TestSemaGenericArgumentListRefusals pins the guard: each shape the slice
// cannot decide refuses by name, with no block on stdout.
func TestSemaGenericArgumentListRefusals(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	cases := []struct {
		name string
		src  string
		arm  string
	}{
		{
			name: "too_many",
			src: `struct P[T = i32] {
    v: T,
}

fn f(p: P[i32, bool]) -> i32 {
    return 0;
}

fn main() {
    println(0);
}
`,
			arm: "a type argument list longer than the declaration's parameters",
		},
		{
			name: "missing_required",
			src: `struct Pair[A, B] {
    a: A,
    b: B,
}

fn f(p: Pair[i32]) -> i32 {
    return 0;
}

fn main() {
    println(0);
}
`,
			arm: "a type argument list missing a required parameter",
		},
		{
			name: "required_after_default",
			src: `struct Bad[K = i32, V] {
    key: K,
}

fn main() {
    println(0);
}
`,
			arm: "a required generic parameter after a defaulted one",
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			path := writeSemaUseTreeFixture(t,
				"generic_default_"+tc.name+".kova", tc.src)
			drive := runSemaDriver(root, driver, path)
			if drive.err == nil {
				t.Fatalf("%s must refuse, but the driver exited 0:\n%s",
					tc.name, drive.stdout)
			}
			if strings.TrimSpace(drive.stdout) != "" {
				t.Fatalf("a refusal must print no block on stdout, got:\n%s",
					drive.stdout)
			}
			if !strings.Contains(drive.stderr, "compiler/PARITY-SEMA.md") {
				t.Fatalf("a refusal must name compiler/PARITY-SEMA.md, got stderr:\n%s",
					drive.stderr)
			}
			if !strings.Contains(drive.stderr, tc.arm) {
				t.Fatalf("the refusal should name the arm %q, got stderr:\n%s",
					tc.arm, drive.stderr)
			}
		})
	}
}
