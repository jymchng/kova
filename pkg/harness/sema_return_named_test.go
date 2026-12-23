// A declared return type of a module-qualified type is resolved and compared.
//
// The claim under test: `fn pos() -> ast::Position` used to refuse at the
// first `return` ("a declared return type the slice cannot resolve"), because
// the return boundary knew only the scalar ids `ret_id` maps. `Fns` now carries
// the rendered declared type and a named type gets `sn_ret_named`, so a
// returned value of that type is accepted (and a call to the function has that
// type too), while a value of another type refuses by name.

package harness

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/semadump"
)

// TestSemaNamedReturnAgrees pins the accepting half: a function returning a
// module's struct, called and bound, analyzes clean on both sides.
func TestSemaNamedReturnAgrees(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	path := writeSemaModuleTree(t, map[string]string{
		"main.kova": `mod types;

fn make() -> types::P {
    return types::P { x: 1 };
}

fn main() {
    let p = make();
    println(0);
}
`,
		"types.kova": `pub struct P {
    pub x: i32,
}
`,
	})
	reference, err := semadump.Block(path)
	if err != nil {
		t.Fatalf("stage-0 cannot analyze the named return: %v", err)
	}
	if !strings.Contains(reference, "@DIAG\n@@END") {
		t.Fatalf("stage-0 was expected to accept the named return, but its block is not an empty @DIAG body:\n%s",
			reference)
	}

	drive := runSemaDriver(root, driver, path)
	if drive.err != nil {
		t.Fatalf("returning `types::P { x: 1 }` from `-> types::P` must be accepted, but the analyzer refused: %v\nstderr:\n%s",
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
		failSemaDivergence(t, "named return", want, got)
	}
}

// TestSemaNamedReturnMismatchRefuses pins the guard: a value of another type at
// a named boundary refuses by name rather than printing a message whose
// rendering the slice cannot vouch for.
func TestSemaNamedReturnMismatchRefuses(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	path := writeSemaModuleTree(t, map[string]string{
		"main.kova": `mod types;

fn make() -> types::P {
    return 1;
}

fn main() {
    println(0);
}
`,
		"types.kova": `pub struct P {
    pub x: i32,
}
`,
	})
	drive := runSemaDriver(root, driver, path)
	if drive.err == nil {
		t.Fatalf("returning i32 from `-> types::P` must refuse, but the driver exited 0:\n%s",
			drive.stdout)
	}
	if strings.TrimSpace(drive.stdout) != "" {
		t.Fatalf("a refusal must print no block on stdout, got:\n%s", drive.stdout)
	}
	if !strings.Contains(drive.stderr,
		"a return value at a declared named type this slice cannot compare") {
		t.Fatalf("the refusal should name the arm, got stderr:\n%s", drive.stderr)
	}
}
