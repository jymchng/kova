// An attribute on a function is decided, never ignored.
//
// The claim under test: `walk_fn` in compiler/sema.kova refused every
// attributed function (`an attributed function`). Stage-0's decorator pass
// (pkg/sema/decorators.go) decides each attribute: a builtin attribute, an
// `@annotation` type's name and a macro's name are not decorators, a
// namespaced name is one only when it resolves to an impl method, and any
// other name is a decorator - one that resolves to no function is
// E-DEC-UNKNOWN. The slice models none of the rules behind a resolved
// decorator, so it reproduces E-DEC-UNKNOWN (the one case it can decide) and
// refuses the rest by name.
//
// The two programs below are the two outcomes:
//
//   - `@nope` names nothing: both sides print stage-0's E-DEC-UNKNOWN line;
//   - `@inline` is a builtin attribute (the metaprogramming surface): the
//     analyzer refuses by name instead of silently dropping it.

package harness

import (
	"strings"
	"testing"
)

// TestSemaUnknownAttributeAgrees pins the one case the slice can decide.
func TestSemaUnknownAttributeAgrees(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `@nope
fn f(x: i32) -> i32 {
    return x
}

fn main() {
    println(f(1))
}
`
	want, got := runSemaUseTreeFixture(t, root, driver, "attr_unknown", src)
	if len(want) != 1 || !strings.Contains(want[0], "E-DEC-UNKNOWN") {
		t.Fatalf("stage-0 was expected to report exactly one E-DEC-UNKNOWN, got:\n  %s",
			strings.Join(want, "\n  "))
	}
	if !strings.Contains(got[0], "unknown decorator `nope`") {
		t.Fatalf("the analyzer's line is not stage-0's unknown-decorator message:\n  %s", got[0])
	}
}

// TestSemaInlineAttributeAccepted pins the one builtin attribute the slice
// decides: @inline is a codegen hint, stage-0 reports nothing for it, and no
// sema rule reads it.
func TestSemaInlineAttributeAccepted(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `@inline
fn f(x: i32) -> i32 {
    return x
}

fn main() {
    println(f(1))
}
`
	want, got := runSemaUseTreeFixture(t, root, driver, "attr_inline", src)
	if len(want) != 0 || len(got) != 0 {
		t.Fatalf("stage-0 and the analyzer should both accept @inline, got %d and %d diagnostic(s):\n  %s",
			len(want), len(got), strings.Join(append(want, got...), "\n  "))
	}
}

// TestSemaMacroAttributeRefused pins the guard: a macro marker names a
// compile-time-only function whose calls are macro expansions this slice does
// not model, so it refuses by name rather than being ignored.
func TestSemaMacroAttributeRefused(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `@proc_macro
fn make(s: &str) -> &str {
    return s
}

fn main() {
    println(1)
}
`
	path := writeSemaUseTreeFixture(t, "attr_macro.kova", src)
	drive := runSemaDriver(root, driver, path)
	if drive.err == nil {
		t.Fatalf("the macro surface is not modelled, so @proc_macro must refuse, but the driver exited 0:\n%s", drive.stdout)
	}
	if strings.TrimSpace(drive.stdout) != "" {
		t.Fatalf("a refusal must print no block on stdout, got:\n%s", drive.stdout)
	}
	if !strings.Contains(drive.stderr, "a macro attribute") {
		t.Fatalf("the refusal should name the arm, got stderr:\n%s", drive.stderr)
	}
}
