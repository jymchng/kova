// Sema parity, a struct literal of a generic struct.
//
// The field types of `Pair { first: t, second: u }` used to be resolved in the
// current module's empty parameter scope, so `first: T` looked like a type name
// nothing declared. They are now read in the declaration's own parameter scope,
// and a field of the bare parameter type infers that parameter from its value;
// a second field of the same parameter must agree.
//
// The accepting test pins the inference, the refusing one pins the boundary: a
// contradiction is a diagnostic stage-0 prints (E-CALL-110) and this slice does
// not model, so it refuses by name instead of accepting.
package harness

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestSemaGenericStructLitAccepts pins the accepting shape: each field of the
// bare parameter type is inferred from its value.
func TestSemaGenericStructLitAccepts(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `struct Pair[T, U] {
    first: T,
    second: U,
}

fn main() {
    let p = Pair { first: 1, second: "x" }
}
`
	want, got := runSemaScopeFixture(t, root, driver, "generic_struct_lit.kova", src)
	if len(want) != 0 {
		t.Fatalf("stage-0 reports %d diagnostic(s) for this program, so it is not the accepting shape it is meant to be:\n  %s",
			len(want), strings.Join(want, "\n  "))
	}
	if len(got) != 0 {
		t.Fatalf("the analyzer reports %d diagnostic(s) where stage-0 accepts the program:\n  %s",
			len(got), strings.Join(got, "\n  "))
	}
}

// TestSemaGenericStructLitContradictionRefuses pins the boundary: two fields of
// one parameter with different value types is E-CALL-110 on stage-0, refused by
// name here.
func TestSemaGenericStructLitContradictionRefuses(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `struct Same[T] {
    a: T,
    b: T,
}

fn main() {
    let s = Same { a: 1, b: "x" }
}
`
	dir := semaScopeTempDir(t)
	path := filepath.Join(dir, "generic_struct_lit_contradiction.kova")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatalf("write the generic-literal fixture %s: %v", path, err)
	}

	drive := runSemaDriver(root, driver, path)
	if drive.err == nil {
		t.Fatalf("the analyzer accepted a literal whose fields contradict one parameter; @DIAG:\n%s", drive.stdout)
	}
	var exitErr *exec.ExitError
	if !errors.As(drive.err, &exitErr) || exitErr.ExitCode() != 2 {
		t.Fatalf("the analyzer did not refuse with exit 2: %v\nstderr:\n%s", drive.err, drive.stderr)
	}
	if strings.TrimSpace(drive.stdout) != "" {
		t.Fatalf("the refusal printed a block; a refusal must print nothing:\n%s", drive.stdout)
	}
	if !strings.Contains(drive.stderr, "a struct literal field that contradicts an inferred type argument") {
		t.Fatalf("the refusal does not name the construct:\n%s", drive.stderr)
	}
	if !strings.Contains(drive.stderr, "PARITY-SEMA.md") {
		t.Fatalf("the refusal does not name compiler/PARITY-SEMA.md:\n%s", drive.stderr)
	}
}
