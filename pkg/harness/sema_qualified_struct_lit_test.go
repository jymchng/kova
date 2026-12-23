// A struct literal for a module-qualified type is checked against the
// declaration in that module, not refused.
//
// The claim under test: `ast::Span { .. }` used to refuse with "a struct
// literal for a module-qualified type" even though the module tree had already
// been loaded for the type. The literal now resolves its module (a file, or an
// inline `mod name { .. }` body), reads that module's Decls, and checks the
// fields against it - so a well-formed literal is accepted and a bad field is
// reported with stage-0's own message.

package harness

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/semadump"
)

const qualifiedLitMain = `mod types;

fn main() {
    let p = types::P { x: 1 };
    println(0);
}
`

const qualifiedLitModule = `pub struct P {
    pub x: i32,
}
`

// TestSemaQualifiedStructLiteralAgrees pins the accepting half.
func TestSemaQualifiedStructLiteralAgrees(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	path := writeSemaModuleTree(t, map[string]string{
		"main.kova":  qualifiedLitMain,
		"types.kova": qualifiedLitModule,
	})
	reference, err := semadump.Block(path)
	if err != nil {
		t.Fatalf("stage-0 cannot analyze the qualified literal: %v", err)
	}
	if !strings.Contains(reference, "@DIAG\n@@END") {
		t.Fatalf("stage-0 was expected to accept the qualified literal, but its block is not an empty @DIAG body:\n%s",
			reference)
	}

	drive := runSemaDriver(root, driver, path)
	if drive.err != nil {
		t.Fatalf("`types::P { x: 1 }` names a field the module declares, but the analyzer refused: %v\nstderr:\n%s",
			drive.err, drive.stderr)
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
		failSemaDivergence(t, "qualified struct literal", want, got)
	}
}

// TestSemaQualifiedStructLiteralUnknownFieldAgrees pins the checked half: a
// field the module's struct does not declare is stage-0's own E-CALL-095.
func TestSemaQualifiedStructLiteralUnknownFieldAgrees(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	path := writeSemaModuleTree(t, map[string]string{
		"main.kova": `mod types;

fn main() {
    let p = types::P { y: 2 };
    println(0);
}
`,
		"types.kova": qualifiedLitModule,
	})
	reference, err := semadump.Block(path)
	if err != nil {
		t.Fatalf("stage-0 cannot analyze the bad qualified literal: %v", err)
	}
	if !strings.Contains(reference, "E-CALL-095") {
		t.Fatalf("stage-0 was expected to report E-CALL-095, got:\n%s", reference)
	}

	drive := runSemaDriver(root, driver, path)
	if drive.err != nil {
		t.Fatalf("an unknown field is a diagnostic, not a refusal: %v\nstderr:\n%s",
			drive.err, drive.stderr)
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
		failSemaDivergence(t, "qualified struct literal field", want, got)
	}
}
