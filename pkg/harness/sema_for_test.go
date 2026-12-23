// A `for` statement binds its pattern and walks its iterable and body.
//
// compiler/sema.kova refused every `for` with "a `for` loop" - seven fixtures
// at this tree. It now walks the iterable as an ordinary expression, binds the
// loop pattern for the body, and walks the body, so a `for` over an iterable
// the slice can name is accepted exactly when stage-0 accepts it.
//
// The element type is deliberately not invented: an integer range yields the
// bound's type, a `Vec[T]` yields `T` and a `String` yields `char`, and this
// slice has no structured type for a container, so the pattern is bound as an
// unknown and every later rule refuses on it rather than printing a diagnostic
// stage-0 would not. The accepting program below therefore only reads the loop
// variable in a position that accepts an unknown (a `println` argument); the
// refusing ones pin that the `for` arm itself is gone - the range iterable now
// stops at the range arm, a wildcard pattern at the pattern arm.
package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const forProgram = `fn each(s: &str) {
    for ch in s {
        println(ch)
    }
}
`

// TestSemaForAgrees: a `for` over a parameter whose type the slice knows, with a
// body that only reads the loop variable. Both sides accept it.
func TestSemaForAgrees(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)
	want, got := runSemaScopeFixture(t, root, driver, "for_loop.kova", forProgram)
	if len(want) != 0 {
		t.Fatalf("stage-0 reports %d diagnostic(s) for the for program, so it is not the accepting shape this test needs:\n  %s",
			len(want), strings.Join(want, "\n  "))
	}
	if len(got) != 0 {
		t.Fatalf("the analyzer reports %d diagnostic(s) where stage-0 accepts the for program:\n  %s",
			len(got), strings.Join(got, "\n  "))
	}
}

// TestSemaForRefusals pins what is behind the for arm now: the iterable and the
// pattern are decided by their own rules, and each refusal names that rule
// instead of the statement.
func TestSemaForRefusals(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)
	dir := semaScopeTempDir(t)

	cases := []struct {
		name     string
		src      string
		wantSays string
	}{
		// A range iterable used to refuse here ("a range expression"); the
		// range-iterable landing models it (the loop variable is bound to the
		// bounds' type), so it is no longer a refusal and the case is gone
		// rather than expecting a message the analyzer no longer prints.
		{
			name: "wildcard_pattern",
			src: `fn each(s: &str) {
    for _ in s {
        println(1)
    }
}
`,
			wantSays: "a wildcard binding",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(dir, tc.name+".kova")
			if err := os.WriteFile(path, []byte(tc.src), 0o644); err != nil {
				t.Fatalf("write the fixture: %v", err)
			}
			drive := runSemaDriver(root, driver, path)
			if drive.err == nil {
				t.Fatalf("the analyzer accepted a for loop the slice cannot decide; a refusal is the only honest answer. stdout:\n%s", drive.stdout)
			}
			if !strings.Contains(drive.stderr, tc.wantSays) {
				t.Fatalf("the refusal should name %q, said:\n%s", tc.wantSays, drive.stderr)
			}
			if !strings.Contains(drive.stderr, "PARITY-SEMA.md") {
				t.Fatalf("the refusal should name compiler/PARITY-SEMA.md, said:\n%s", drive.stderr)
			}
		})
	}
}
