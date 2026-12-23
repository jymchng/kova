// A reference expression has a type, and it is compared with the parameter.
//
// `&e` / `&mut e` used to be an unsupported arm, which kept growing as other
// rules landed. Its type is a reference to e's type (the same spelling a
// written `&T` resolves to), so a shared reborrow at a `&T` parameter agrees
// with stage-0, and a reference at a value parameter is stage-0's E-CALL-112
// mismatch, message included. A reference-level coercion the slice does not
// model (`&mut T` at `&T`) still refuses by name.

package harness

import (
	"errors"
	"os/exec"
	"strings"
	"testing"
)

// TestSemaReferenceExpressionAgrees pins the accepted reborrow, the annotated
// binding, and the mismatch stage-0 reports for a reference at a value
// parameter.
func TestSemaReferenceExpressionAgrees(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	cases := []struct {
		name  string
		src   string
		count int
		want  []string
	}{
		{
			name: "shared_reborrow",
			src: `fn take_ref(r: &i32) -> i32 {
    return 0
}

fn main() -> i32 {
    let y: i32 = 5
    let r: &i32 = &y
    println(take_ref(&y))
    println(take_ref(r))
    return 0
}
`,
			count: 0,
		},
		{
			name: "reference_at_value_parameter",
			src: `fn take_val(v: i32) -> i32 {
    return v
}

fn main() -> i32 {
    let y: i32 = 5
    println(take_val(&y))
    return 0
}
`,
			count: 1,
			want: []string{
				"E-CALL-112",
				"argument 1 has type &i32, but the parameter has type i32",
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

// TestSemaReferenceMutAtSharedRefuses pins the coercion the slice does not
// model: `&mut T` is assignable to `&T` in stage-0, so the analyzer refuses
// rather than inventing a mismatch.
func TestSemaReferenceMutAtSharedRefuses(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn take_ref(r: &i32) -> i32 {
    return 0
}

fn main() -> i32 {
    let mut y: i32 = 5
    println(take_ref(&mut y))
    return 0
}
`
	path := writeSemaUseTreeFixture(t, "use_ref_mut_shared.kova", src)
	drive := runSemaDriver(root, driver, path)
	var exitErr *exec.ExitError
	if !errors.As(drive.err, &exitErr) || exitErr.ExitCode() != 2 {
		t.Fatalf("a `&mut T` at a `&T` parameter must refuse with exit 2, got %v (stdout: %s)", drive.err, drive.stdout)
	}
	for _, want := range []string{"compiler/PARITY-SEMA.md", "a call argument this slice has not measured"} {
		if !strings.Contains(drive.stderr, want) {
			t.Fatalf("the refusal should name %q, got stderr:\n%s", want, drive.stderr)
		}
	}
}
