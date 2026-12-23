// Sema parity, type arguments in type position.
//
// compiler/sema.kova resolves `T[i32]` when `T` is a type this file declares:
// every argument is resolved (its own errors come first) and the list length is
// checked against the declaration's type-parameter count. The count is the
// boundary: stage-0 monomorphizes the type and renders it by its declaration
// path, so a right count keeps the plain name, and a wrong one refuses by name
// rather than printing a diagnostic this slice has not measured.
package harness

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestSemaGenericTypeArgsInTypePosition pins the accepting shape: a parameter
// of `Box[i32]` for a declared `struct Box[T]`.
func TestSemaGenericTypeArgsInTypePosition(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `struct Box[T] {
    v: T
}

fn take(b: Box[i32]) -> i32 {
    return 0
}

fn main() {
}
`
	want, got := runSemaScopeFixture(t, root, driver, "generic_type_args.kova", src)
	if len(want) != 0 {
		t.Fatalf("stage-0 reports %d diagnostic(s) for this program, so it is not the accepting shape it is meant to be:\n  %s",
			len(want), strings.Join(want, "\n  "))
	}
	if len(got) != 0 {
		t.Fatalf("the analyzer reports %d diagnostic(s) where stage-0 accepts the program:\n  %s",
			len(got), strings.Join(got, "\n  "))
	}
}

// TestSemaGenericTypeArgsWrongCountRefuses pins the count check: `Box[i32, i64]`
// for a one-parameter `Box` is refused by name.
func TestSemaGenericTypeArgsWrongCountRefuses(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `struct Box[T] {
    v: T
}

fn take(b: Box[i32, i64]) -> i32 {
    return 0
}

fn main() {
}
`
	dir := semaScopeTempDir(t)
	path := filepath.Join(dir, "generic_type_args_wrong_count.kova")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatalf("write the generic fixture %s: %v", path, err)
	}

	drive := runSemaDriver(root, driver, path)
	if drive.err == nil {
		t.Fatalf("the analyzer accepted a type-argument list of the wrong length; @DIAG:\n%s", drive.stdout)
	}
	var exitErr *exec.ExitError
	if !errors.As(drive.err, &exitErr) || exitErr.ExitCode() != 2 {
		t.Fatalf("the analyzer did not refuse with exit 2: %v\nstderr:\n%s", drive.err, drive.stderr)
	}
	if strings.TrimSpace(drive.stdout) != "" {
		t.Fatalf("the refusal printed a block; a refusal must print nothing:\n%s", drive.stdout)
	}
	if !strings.Contains(drive.stderr, "a type argument list of the wrong length") {
		t.Fatalf("the refusal does not name the construct:\n%s", drive.stderr)
	}
	if !strings.Contains(drive.stderr, "PARITY-SEMA.md") {
		t.Fatalf("the refusal does not name compiler/PARITY-SEMA.md:\n%s", drive.stderr)
	}
}
