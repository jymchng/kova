// Sema parity, `impl` targets with type arguments.
//
// `impl Pair[i32, i64]` used to resolve its target with an empty generics
// list, so a concrete argument list was refused and `impl Pair[T, U]` did not
// even have `T`/`U` in scope for the target or the methods. The target's bare
// name arguments are now the impl's generics, the target is resolved through
// them, and the list length is checked against the declaration's parameters.
//
// The accepting tests pin both spellings; the refusing one pins the count
// check. stage-0 accepts the first two (it reports nothing) and rejects the
// third with E-TYPE-025, which this slice answers with its own by-name refusal.
package harness

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSemaImplTargetWithConcreteTypeArgs(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `struct Pair[T, U] {
    first: T,
    second: U,
}

impl Pair[i32, i64] {
    fn zero() -> i32 {
        return 0
    }
}

fn main() {
}
`
	want, got := runSemaScopeFixture(t, root, driver, "impl_target_concrete.kova", src)
	if len(want) != 0 {
		t.Fatalf("stage-0 reports %d diagnostic(s) for this program, so it is not the accepting shape it is meant to be:\n  %s",
			len(want), strings.Join(want, "\n  "))
	}
	if len(got) != 0 {
		t.Fatalf("the analyzer reports %d diagnostic(s) where stage-0 accepts the program:\n  %s",
			len(got), strings.Join(got, "\n  "))
	}
}

func TestSemaImplTargetWithGenericTypeArgs(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	// `T` and `U` are only names of the target's argument list, and they are
	// what a method signature may refer to.
	src := `struct Pair[T, U] {
    first: T,
    second: U,
}

impl Pair[T, U] {
    fn nothing(a: T) {
    }
}

fn main() {
}
`
	want, got := runSemaScopeFixture(t, root, driver, "impl_target_generic.kova", src)
	if len(want) != 0 {
		t.Fatalf("stage-0 reports %d diagnostic(s) for this program, so it is not the accepting shape it is meant to be:\n  %s",
			len(want), strings.Join(want, "\n  "))
	}
	if len(got) != 0 {
		t.Fatalf("the analyzer reports %d diagnostic(s) where stage-0 accepts the program:\n  %s",
			len(got), strings.Join(got, "\n  "))
	}
}

func TestSemaImplTargetWithWrongTypeArgCountRefuses(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `struct Pair[T, U] {
    first: T,
    second: U,
}

impl Pair[i32] {
}

fn main() {
}
`
	dir := semaScopeTempDir(t)
	path := filepath.Join(dir, "impl_target_wrong_count.kova")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatalf("write the impl fixture %s: %v", path, err)
	}

	drive := runSemaDriver(root, driver, path)
	if drive.err == nil {
		t.Fatalf("the analyzer accepted an impl target with the wrong number of type arguments; @DIAG:\n%s", drive.stdout)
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
