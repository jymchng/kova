// Sema parity, the local-callable half.
//
// A `let` binding can hold a function value, and stage-0 checks a call through
// it against the value's signature (`checkIndirectCallArgs`,
// pkg/sema/checker_calls.go). compiler/sema.kova carries the part it can read
// exactly: an annotated closure binds its rendered `fn(..) -> ..` signature, a
// call through it is compared with that signature, and a call through a
// binding that is not a function refuses by name instead of being accepted.
//
// Both directions are pinned, because either alone is passable by a broken
// analyzer: an analyzer that refused every local call would pass the refusal
// test, and one that accepted every local call would pass the accepting test.
package harness

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestSemaCallThroughLocalBindingAccepts pins the accepting shape: an
// annotated closure local is called directly and passed to a function-typed
// parameter, which is then called inside the callee.
func TestSemaCallThroughLocalBindingAccepts(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn apply(f: fn(i32) -> i32, v: i32) -> i32 {
    return f(v)
}

fn main() {
    let inc = |x: i32| -> i32 { x + 1 }
    println(inc(41))
    println(apply(inc, 1))
}
`
	want, got := runSemaScopeFixture(t, root, driver, "local_call_accepts.kova", src)
	if len(want) != 0 {
		t.Fatalf("stage-0 reports %d diagnostic(s) for this program, so it is not the accepting shape it is meant to be:\n  %s",
			len(want), strings.Join(want, "\n  "))
	}
	if len(got) != 0 {
		t.Fatalf("the analyzer reports %d diagnostic(s) where stage-0 accepts the program:\n  %s",
			len(got), strings.Join(got, "\n  "))
	}
}

// TestSemaCallThroughNonFunctionRefuses pins the boundary: calling a name bound
// to a value is not accepted silently, and the refusal names the construct.
func TestSemaCallThroughNonFunctionRefuses(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn main() {
    let x = 1
    x()
}
`
	dir := semaScopeTempDir(t)
	path := filepath.Join(dir, "local_call_non_function.kova")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatalf("write the local-call fixture %s: %v", path, err)
	}

	drive := runSemaDriver(root, driver, path)
	if drive.err == nil {
		t.Fatalf("the analyzer accepted a call through a binding of an integer; @DIAG:\n%s", drive.stdout)
	}
	var exitErr *exec.ExitError
	if !errors.As(drive.err, &exitErr) || exitErr.ExitCode() != 2 {
		t.Fatalf("the analyzer did not refuse with exit 2: %v\nstderr:\n%s", drive.err, drive.stderr)
	}
	if strings.TrimSpace(drive.stdout) != "" {
		t.Fatalf("the refusal printed a block; a refusal must print nothing:\n%s", drive.stdout)
	}
	if !strings.Contains(drive.stderr, "a call to a local binding that is not a function") {
		t.Fatalf("the refusal does not name the construct:\n%s", drive.stderr)
	}
	if !strings.Contains(drive.stderr, "PARITY-SEMA.md") {
		t.Fatalf("the refusal does not name compiler/PARITY-SEMA.md:\n%s", drive.stderr)
	}
}
