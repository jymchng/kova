// Sema parity, assignment-place half.
//
// An assignment target may be a field, an element or a dereference, and
// stage-0 checks the target as an expression before checking the value against
// its type (pkg/sema/checker_exprs.go's AssignStmt case). compiler/sema.kova
// resolves that chain from the declarations it carries - the file's field
// table for `p.x`, the receiver's sequence type for `xs[i]`, the pointer or
// reference type for `*p` - and refuses a chain it cannot follow by name.
//
// The accepting test covers all three links; the refusal test is the control
// that a bad chain is not silently accepted.
package harness

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestSemaAssignPlaceAccepts pins a field store through `&mut`, an element
// store through a mutable slice and a store through a raw pointer.
func TestSemaAssignPlaceAccepts(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `struct P { x: i32 }

fn bump(p: &mut P) {
    p.x = 2
}

fn set_at(xs: &mut [i32], i: i64) {
    xs[i] = 7
}

fn write(p: *i32) {
    *p = 5
}
`
	want, got := runSemaScopeFixture(t, root, driver, "assign_place_accepts.kova", src)
	if len(want) != 0 {
		t.Fatalf("stage-0 reports %d diagnostic(s) for this program, so it is not the accepting shape it is meant to be:\n  %s",
			len(want), strings.Join(want, "\n  "))
	}
	if len(got) != 0 {
		t.Fatalf("the analyzer reports %d diagnostic(s) where stage-0 accepts the program:\n  %s",
			len(got), strings.Join(got, "\n  "))
	}
}

// TestSemaAssignPlaceRefuses pins the boundary: a field of a scalar is not a
// place, and the refusal names it.
func TestSemaAssignPlaceRefuses(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn main() {
    let n = 5
    n.x = 1
}
`
	dir := semaScopeTempDir(t)
	path := filepath.Join(dir, "assign_place_non_struct.kova")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatalf("write the place fixture %s: %v", path, err)
	}

	drive := runSemaDriver(root, driver, path)
	if drive.err == nil {
		t.Fatalf("the analyzer accepted a field store on a scalar; @DIAG:\n%s", drive.stdout)
	}
	var exitErr *exec.ExitError
	if !errors.As(drive.err, &exitErr) || exitErr.ExitCode() != 2 {
		t.Fatalf("the analyzer did not refuse with exit 2: %v\nstderr:\n%s", drive.err, drive.stderr)
	}
	if strings.TrimSpace(drive.stdout) != "" {
		t.Fatalf("the refusal printed a block; a refusal must print nothing:\n%s", drive.stdout)
	}
	if !strings.Contains(drive.stderr, "an assignment to a field this slice cannot resolve") {
		t.Fatalf("the refusal does not name the construct:\n%s", drive.stderr)
	}
	if !strings.Contains(drive.stderr, "PARITY-SEMA.md") {
		t.Fatalf("the refusal does not name compiler/PARITY-SEMA.md:\n%s", drive.stderr)
	}
}
