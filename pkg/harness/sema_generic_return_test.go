// Sema parity, a generic type in declared return position.
//
// The return boundary carries the written type, so `-> Pair[T, U]` used to
// collapse to an unknown scalar id and refuse. A declared generic application
// is now resolved there: its arguments are resolved (an impl's opaque parameter
// is counted but skipped), the count is checked against the declaration, and
// the returned value is compared with the declaration's type. A scalar returned
// where a declared type is expected reproduces stage-0's E-TYPE-015.
package harness

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestSemaGenericReturnAccepts pins the two accepting shapes: a concrete
// application and one written through an impl's parameters.
func TestSemaGenericReturnAccepts(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	cases := []struct {
		name string
		src  string
	}{
		{"generic_return_concrete.kova", `struct Pair[T, U] {
    first: T,
    second: U,
}

fn make() -> Pair[i32, i64] {
    return Pair { first: 1, second: 2 }
}

fn main() {
}
`},
		{"generic_return_impl_params.kova", `struct Pair[T, U] {
    first: T,
    second: U,
}

impl Pair[T, U] {
    fn make(a: T, b: U) -> Pair[T, U] {
        return Pair { first: a, second: b }
    }
}
`},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			want, got := runSemaScopeFixture(t, root, driver, tc.name, tc.src)
			if len(want) != 0 {
				t.Fatalf("stage-0 reports %d diagnostic(s) for this program, so it is not the accepting shape it is meant to be:\n  %s",
					len(want), strings.Join(want, "\n  "))
			}
			if len(got) != 0 {
				t.Fatalf("the analyzer reports %d diagnostic(s) where stage-0 accepts the program:\n  %s",
					len(got), strings.Join(got, "\n  "))
			}
		})
	}
}

// TestSemaGenericReturnMismatchReports pins the exact E-TYPE-015 line stage-0
// prints for a scalar returned from a declared generic type.
func TestSemaGenericReturnMismatchReports(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `struct Pair[T, U] {
    first: T,
    second: U,
}

fn bad() -> Pair[i32, i64] {
    return 1
}
`
	want, got := runSemaScopeFixture(t, root, driver, "generic_return_mismatch.kova", src)
	const line = `d error E-TYPE-015 7:5-8:1@85-94 "cannot return i32 from a function declared to return Pair"`
	if len(want) != 1 || want[0] != line {
		t.Fatalf("stage-0's diagnostic is not the one pinned here\n  want: %s\n  got:  %s",
			line, strings.Join(want, "\n        "))
	}
	if len(got) != 1 || got[0] != line {
		t.Fatalf("the analyzer's diagnostic is not the one pinned here\n  want: %s\n  got:  %s",
			line, strings.Join(got, "\n        "))
	}
}

// TestSemaGenericReturnWrongCountRefuses pins the count check: one argument
// for a two-parameter declaration refuses by name.
func TestSemaGenericReturnWrongCountRefuses(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `struct Pair[T, U] {
    first: T,
    second: U,
}

fn bad() -> Pair[i32] {
    return Pair { first: 1, second: 2 }
}
`
	dir := semaScopeTempDir(t)
	path := filepath.Join(dir, "generic_return_wrong_count.kova")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatalf("write the return fixture %s: %v", path, err)
	}

	drive := runSemaDriver(root, driver, path)
	if drive.err == nil {
		t.Fatalf("the analyzer accepted a return type with the wrong number of type arguments; @DIAG:\n%s", drive.stdout)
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
