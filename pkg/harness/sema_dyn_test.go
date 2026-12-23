// A `dyn Trait` type is a trait object, resolved rather than refused.
//
// compiler/sema.kova refused every `dyn` type with "a `dyn` type", which is a
// nine-fixture arm in the corpus at this tree (eight of them accepted by
// stage-0). stage-0 resolves `dyn Trait` by the trait's LAST path segment,
// program-wide, and renders it `dyn Trait` (pkg/sema/checker_types.go,
// pkg/sema/types.go); a name it cannot find is E-TYPE-038 "unknown trait X for
// dyn" at the type.
//
// The slice knows the traits a file declares and the traits a module file
// declares, so those two spellings resolve; a trait that arrived through a
// `use` is not visible where declaration types are resolved, so that spelling
// refuses rather than printing E-TYPE-038 for a trait stage-0 resolves. The
// accepting program below pins the resolved spelling (a value parameter, a
// `&dyn` reference parameter and a trait object as a return type), and the
// refusing one pins the boundary: `dyn Nope` names no trait, stage-0 rejects
// it, and the analyzer must refuse instead of printing an empty @DIAG body.
package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/semadump"
)

const dynProgram = `trait Shape {
    fn area(self) -> i32;
}

fn take(s: dyn Shape) -> i32 {
    return 0
}

fn peek(s: &dyn Shape) -> i32 {
    return 0
}

struct Holder {
    s: dyn Shape,
}

fn main() {
    println(1)
}
`

// TestSemaDynTypeAgrees holds the resolvable `dyn Trait` spellings to stage-0:
// the program is accepted by both sides, so a diagnostic on either is the
// failure.
func TestSemaDynTypeAgrees(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)
	want, got := runSemaScopeFixture(t, root, driver, "dyn_type.kova", dynProgram)
	if len(want) != 0 {
		t.Fatalf("stage-0 reports %d diagnostic(s) for the dyn program, so it is not the accepting shape this test needs:\n  %s",
			len(want), strings.Join(want, "\n  "))
	}
	if len(got) != 0 {
		t.Fatalf("the analyzer reports %d diagnostic(s) where stage-0 accepts the dyn program:\n  %s",
			len(got), strings.Join(got, "\n  "))
	}
}

// TestSemaDynUnknownTraitRefuses pins the other direction: `dyn Nope` names no
// trait, so stage-0 reports E-TYPE-038 and the analyzer must refuse by name.
func TestSemaDynUnknownTraitRefuses(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	dir := semaScopeTempDir(t)
	path := filepath.Join(dir, "dyn_unknown.kova")
	src := "trait Marker {\n    fn mark(self) -> i32;\n}\n\nfn take(s: dyn Nope) -> i32 {\n    return 0\n}\n\nfn main() {\n    println(1)\n}\n"
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatalf("write the fixture: %v", err)
	}

	reference, err := semadump.Block(path)
	if err != nil {
		t.Fatalf("stage-0 cannot analyze the fixture: %v", err)
	}
	wantBody, ok := semaDiagBody(reference, path)
	if !ok {
		t.Fatalf("stage-0's block is not @@FILE/@DIAG/@@END around a body:\n%s", reference)
	}
	if !strings.Contains(strings.Join(wantBody, "\n"), "E-TYPE-038") {
		t.Fatalf("stage-0 should reject an unknown dyn trait with E-TYPE-038, its block says:\n%s", reference)
	}

	drive := runSemaDriver(root, driver, path)
	if drive.err == nil {
		t.Fatalf("the analyzer accepted a dyn type naming no trait; a refusal is the only honest answer. stdout:\n%s", drive.stdout)
	}
	if !strings.Contains(drive.stderr, "a `dyn` type") {
		t.Fatalf("the refusal should name the dyn type, said:\n%s", drive.stderr)
	}
	if !strings.Contains(drive.stderr, "PARITY-SEMA.md") {
		t.Fatalf("the refusal should name compiler/PARITY-SEMA.md, said:\n%s", drive.stderr)
	}
}
