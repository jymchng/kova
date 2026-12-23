// Sema parity, array-literal half.
//
// compiler/sema.kova types `[...]` and `[v; n]` for the slice it can decide:
// every element's type must be known, the elements must agree (equal types, two
// integer widths, or two float widths), and a repeat count must be a
// non-negative integer literal over an element that is Copy by inspection.
// Everything else refuses by name - a mismatched element pair is never printed as
// stage-0's E-CALL-111, because a wrong diagnostic is worse than no answer.
//
// The accepting test keeps the array out of index/slice position so it measures
// the literal itself; the refusal tests pin the two boundary shapes.
package harness

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestSemaArrayLiteralAccepts pins the accepting shapes: a mixed integer
// literal, the repeat form and a nested literal, each read with len() so the
// array's type is used without an index expression (a later arm).
func TestSemaArrayLiteralAccepts(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn main() {
    let a = [1, 2u8]
    println(len(a))

    let b = [7; 3]
    println(len(b))

    let nested = [[1, 2], [3, 4]]
    println(len(nested))
}
`
	want, got := runSemaScopeFixture(t, root, driver, "array_lit_accepts.kova", src)
	if len(want) != 0 {
		t.Fatalf("stage-0 reports %d diagnostic(s) for this program, so it is not the accepting shape it is meant to be:\n  %s",
			len(want), strings.Join(want, "\n  "))
	}
	if len(got) != 0 {
		t.Fatalf("the analyzer reports %d diagnostic(s) where stage-0 accepts the program:\n  %s",
			len(got), strings.Join(got, "\n  "))
	}
}

// TestSemaArrayLiteralRefusesByBoundary pins the two refusals: an element pair
// the slice cannot unify, and a repeat count that is not a literal.
func TestSemaArrayLiteralRefusesByBoundary(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	cases := []struct {
		name string
		src  string
		msg  string
	}{
		{
			"array_lit_mismatched_elements.kova",
			"fn main() {\n    let a = [1, \"x\"]\n}\n",
			"array elements of different types",
		},
		{
			"array_lit_variable_repeat.kova",
			"fn main() {\n    let k = 3\n    let r = [7; k]\n}\n",
			"a repeat count that is not an integer literal",
		},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			dir := semaScopeTempDir(t)
			path := filepath.Join(dir, tc.name)
			if err := os.WriteFile(path, []byte(tc.src), 0o644); err != nil {
				t.Fatalf("write the array fixture %s: %v", path, err)
			}

			drive := runSemaDriver(root, driver, path)
			if drive.err == nil {
				t.Fatalf("the analyzer accepted a program outside its slice; @DIAG:\n%s", drive.stdout)
			}
			var exitErr *exec.ExitError
			if !errors.As(drive.err, &exitErr) || exitErr.ExitCode() != 2 {
				t.Fatalf("the analyzer did not refuse with exit 2: %v\nstderr:\n%s", drive.err, drive.stderr)
			}
			if strings.TrimSpace(drive.stdout) != "" {
				t.Fatalf("the refusal printed a block; a refusal must print nothing:\n%s", drive.stdout)
			}
			if !strings.Contains(drive.stderr, tc.msg) {
				t.Fatalf("the refusal does not name %q:\n%s", tc.msg, drive.stderr)
			}
			if !strings.Contains(drive.stderr, "PARITY-SEMA.md") {
				t.Fatalf("the refusal does not name compiler/PARITY-SEMA.md:\n%s", drive.stderr)
			}
		})
	}
}
