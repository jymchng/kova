// An `impl` block: the analyzer walks its methods and refuses the parts of the
// declaration it cannot decide by name.
//
// The claim under test: `impl` used to be one refusal arm, so no method body in
// the corpus was ever analyzed. `walk_impl` now resolves the target type once
// and walks every method as an ordinary function whose receiver binds `self`
// to that type; a trait impl, generics, a where clause, an attribute or an
// associated type still refuses by name, because each carries rules this slice
// does not model (stage-0 can report E-NAME-005 for an undeclared trait, for
// example).
//
// The accepting program is an inherent impl whose method the slice can check
// end to end, so both sides must print an empty @DIAG body. The refusing one is
// a trait impl: stage-0 accepts it, and the analyzer must refuse with the named
// arm rather than accept a declaration half of which it never looked at.

package harness

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/semadump"
)

const semaImplAccepted = `struct Counter {
    n: i32,
}

impl Counter {
    fn one(self) -> i32 {
        return 1;
    }
}

fn main() {
    println(1)
}
`

const semaImplTraitRefused = `struct S {
    n: i32,
}

impl Clone for S {
    fn clone(self) -> S {
        return S { n: 1 };
    }
}

fn main() {
    println(1)
}
`

// TestSemaInherentImplIsAnalyzed pins the accepting half: the method is walked
// (its `self` receiver bound to `Counter`) and the body is clean, so the
// analyzer's body is stage-0's empty one.
func TestSemaInherentImplIsAnalyzed(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	path := writeSemaUseTreeFixture(t, "impl_inherent.kova", semaImplAccepted)
	reference, err := semadump.Block(path)
	if err != nil {
		t.Fatalf("stage-0 cannot analyze the inherent-impl program: %v", err)
	}
	want, ok := semaDiagBody(reference, path)
	if !ok || len(want) != 0 {
		t.Fatalf("stage-0 was expected to accept the inherent-impl program, but its body is not empty:\n%s", reference)
	}

	drive := runSemaDriver(root, driver, path)
	if drive.err != nil {
		t.Fatalf("an inherent impl is inside the slice, but the analyzer refused: %v\nstderr:\n%s", drive.err, drive.stderr)
	}
	got, ok := semaDiagBody(drive.stdout, path)
	if !ok {
		t.Fatalf("the driver exited 0 without a well-formed block:\n%s", drive.stdout)
	}
	if !semaLinesEqual(want, got) {
		failSemaDivergence(t, "inherent impl", want, got)
	}
}

// TestSemaTraitImplRefuses pins the guard: a trait impl is not modelled, so it
// must refuse naming compiler/PARITY-SEMA.md and the arm, printing no block -
// not silently accept the declaration and skip the method.
func TestSemaTraitImplRefuses(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	path := writeSemaUseTreeFixture(t, "impl_trait.kova", semaImplTraitRefused)
	drive := runSemaDriver(root, driver, path)
	if drive.err == nil {
		t.Fatalf("a trait impl must refuse, but the driver exited 0:\n%s", drive.stdout)
	}
	if strings.TrimSpace(drive.stdout) != "" {
		t.Fatalf("a refusal must print no block on stdout, got:\n%s", drive.stdout)
	}
	if !strings.Contains(drive.stderr, "compiler/PARITY-SEMA.md") {
		t.Fatalf("a refusal must name compiler/PARITY-SEMA.md, got stderr:\n%s", drive.stderr)
	}
	if !strings.Contains(drive.stderr, "an `impl` block for a trait") {
		t.Fatalf("the refusal should name the arm, got stderr:\n%s", drive.stderr)
	}
}
