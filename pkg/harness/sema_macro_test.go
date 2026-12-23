// A macro definition is not a semantic construct.
//
// compiler/sema.kova refused every `macro name(..) { .. }` with "a macro
// definition" - eight fixtures at this tree, all accepted by stage-0. stage-0
// registers a declarative macro in pkg/meta's macro table before its analyzer
// runs, and the analyzer never looks at the definition: the body is a token
// tree, not typed expressions, so there is no semantic rule to check.
//
// The slice now accepts the definition and still refuses the *call*: stage-0
// expands a macro before sema sees the program, while this driver reads the
// unexpanded AST, where a `name!(..)` is a MacroCallExpr. The first test pins
// the accepting half (a definition with no call is byte-identical to stage-0),
// the second that the refusal is the call and not the definition.
package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const macroDefProgram = `macro twice($x:expr) {
    $x + $x
}

fn main() {
    println(1)
}
`

const macroCallProgram = `macro twice($x:expr) {
    $x + $x
}

fn main() {
    println(twice!(2))
}
`

// TestSemaMacroDefinitionAgrees: a macro definition alone is accepted by both
// sides, so a diagnostic on either is the failure.
func TestSemaMacroDefinitionAgrees(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)
	want, got := runSemaScopeFixture(t, root, driver, "macro_def.kova", macroDefProgram)
	if len(want) != 0 {
		t.Fatalf("stage-0 reports %d diagnostic(s) for a macro definition, so this is not the accepting shape the test needs:\n  %s",
			len(want), strings.Join(want, "\n  "))
	}
	if len(got) != 0 {
		t.Fatalf("the analyzer reports %d diagnostic(s) where stage-0 accepts a macro definition:\n  %s",
			len(got), strings.Join(got, "\n  "))
	}
}

// TestSemaMacroCallStillRefuses pins where the refusal moved to: the call, which
// stage-0 expands away before sema, and which this unexpanded AST can only
// refuse.
func TestSemaMacroCallStillRefuses(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	dir := semaScopeTempDir(t)
	path := filepath.Join(dir, "macro_call.kova")
	if err := os.WriteFile(path, []byte(macroCallProgram), 0o644); err != nil {
		t.Fatalf("write the fixture: %v", err)
	}

	drive := runSemaDriver(root, driver, path)
	if drive.err == nil {
		t.Fatalf("a macro call should still be refused (expansion happens before stage-0's analyzer), but the analyzer accepted it. stdout:\n%s", drive.stdout)
	}
	if !strings.Contains(drive.stderr, "a macro call") {
		t.Fatalf("the refusal should name the macro call, said:\n%s", drive.stderr)
	}
	if !strings.Contains(drive.stderr, "PARITY-SEMA.md") {
		t.Fatalf("the refusal should name compiler/PARITY-SEMA.md, said:\n%s", drive.stderr)
	}
}
