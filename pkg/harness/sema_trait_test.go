// A `trait` declaration is modeled in the slice's terms - the trait name and
// its member signatures - instead of being refused wholesale.
//
// The claim under test: before this landing the analyzer refused at the first
// `trait` item, so a file that declared nothing but a trait was never analyzed
// at all. It now records the trait name beside the file's other type
// declarations and resolves the types of every member signature (each non-self
// parameter and the return type), and refuses any part of a trait it cannot
// decide by name - a generic trait, a supertrait, an associated type, a
// `const` member, a default body, a generic method, a typed self.
//
// The accepting program below declares only plain method signatures, so both
// sides reach the end of the file: stage-0's body is empty and the analyzer's
// must be too. The refusing program adds a generic parameter, which needs
// generic instantiation the slice does not model, so the analyzer must refuse
// by name rather than accept it unchecked.

package harness

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/semadump"
)

const plainTrait = `pub trait Shape {
    fn area(self) -> i32;
    fn name(&self) -> String;
    fn scaled(self, k: i32) -> i32;
}
`

// TestSemaTraitDeclarationAccepted pins the accepting half: a trait whose
// members are plain signatures is analyzed end to end, and the analyzer's
// `@DIAG` body is stage-0's (empty).
func TestSemaTraitDeclarationAccepted(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	path := writeSemaUseTreeFixture(t, "trait_plain.kova", plainTrait)
	reference, err := semadump.Block(path)
	if err != nil {
		t.Fatalf("stage-0 cannot analyze the trait: %v", err)
	}
	if !strings.Contains(reference, "@DIAG\n@@END") {
		t.Fatalf("stage-0 was expected to accept the trait, but its block is not an empty @DIAG body:\n%s", reference)
	}

	drive := runSemaDriver(root, driver, path)
	if drive.err != nil {
		t.Fatalf("a trait with plain signatures must be accepted, but the analyzer refused: %v\nstderr:\n%s", drive.err, drive.stderr)
	}
	want, ok := semaDiagBody(reference, path)
	if !ok {
		t.Fatalf("stage-0's block is not @@FILE/@DIAG/@@END around a body:\n%s", reference)
	}
	got, ok := semaDiagBody(drive.stdout, path)
	if !ok {
		t.Fatalf("the driver exited 0 without a well-formed block:\n%s", drive.stdout)
	}
	if !semaLinesEqual(want, got) {
		failSemaDivergence(t, "trait declaration", want, got)
	}
}

// TestSemaGenericTraitRefuses pins the guard: a generic trait needs generic
// instantiation, so it refuses by name instead of being accepted unchecked.
func TestSemaGenericTraitRefuses(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `trait Convert[T] {
    fn convert(self, v: T) -> i32;
}
`
	path := writeSemaUseTreeFixture(t, "trait_generic.kova", src)
	drive := runSemaDriver(root, driver, path)
	if drive.err == nil {
		t.Fatalf("a generic trait must refuse, but the driver exited 0:\n%s", drive.stdout)
	}
	if strings.TrimSpace(drive.stdout) != "" {
		t.Fatalf("a refusal must print no block on stdout, got:\n%s", drive.stdout)
	}
	if !strings.Contains(drive.stderr, "compiler/PARITY-SEMA.md") {
		t.Fatalf("a refusal must name compiler/PARITY-SEMA.md, got stderr:\n%s", drive.stderr)
	}
	if !strings.Contains(drive.stderr, "a generic `trait` declaration") {
		t.Fatalf("the refusal should name the arm, got stderr:\n%s", drive.stderr)
	}
}
