// Front-end parity, `while`/`loop` in value position.
//
// A loop may run zero times, so it has no value to deliver where one is
// consumed. stage-0 still parses it - the body has to be checked - wraps it in a
// block expression and reports E-EXPR-EMPTY at the keyword. compiler/parser.kova
// reproduced the shape but not the diagnostic, so tests/integration/
// test_for_expr_loop_position.kova parsed identically on both sides and differed
// only in the @DIAG half of its block. That is the kind of divergence an exit
// code or an AST-only check cannot see, which is why this test compares the
// whole block.
//
// The boundary is pinned too: the same loops in *statement* position must not
// carry the diagnostic. A `while` there discards its body values, so a sink that
// reported every loop it saw would be wrong in the other direction.
package harness

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/frontdump"
)

// loopStatementProgram is the control: both loops as statements, where neither
// has a value to deliver and stage-0 reports nothing.
const loopStatementProgram = `fn main() -> i32 {
    while false {
        println(1)
    }
    loop {
        break
    }
    return 0
}
`

func TestFrontendParityLoopExpressionPosition(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	// The integration fixture is the pinned case: a `while` bound to a `let`.
	fixture := filepath.Join(root, "tests", "integration", "test_for_expr_loop_position.kova")
	want, err := frontdump.Block("both", fixture)
	if err != nil {
		t.Fatalf("the reference front end cannot render %s: %v", fixture, err)
	}
	got := runFrontendDriver(t, driver, root, fixture)
	compareParity(t, paritySplitLines(want), paritySplitLines(got), 1)

	// The diagnostic is the thing that used to be missing, so name it rather
	// than trusting the byte comparison alone to keep covering it.
	const wantDiag = `d E-EXPR-EMPTY 6:13-6:18@307-312 "a ` + "`while`" + ` may run zero times, so it has no value here; a ` + "`for`" + ` expression collects one element per iteration"`
	if !strings.Contains(got, wantDiag) {
		t.Errorf("the block has no %q line; the parser is not reproducing stage-0's diagnostic:\n%s", wantDiag, got)
	}

	// Statement position: same loops, no value expected, no diagnostic.
	stmt := filepath.Join(t.TempDir(), "loop_statement.kova")
	if err := os.WriteFile(stmt, []byte(loopStatementProgram), 0o644); err != nil {
		t.Fatalf("writing the statement-position fixture failed: %v", err)
	}
	want, err = frontdump.Block("both", stmt)
	if err != nil {
		t.Fatalf("the reference front end cannot render the statement-position fixture: %v", err)
	}
	got = runFrontendDriver(t, driver, root, stmt)
	compareParity(t, paritySplitLines(want), paritySplitLines(got), 1)
	if strings.Contains(got, "d E-EXPR-EMPTY") {
		t.Errorf("a loop in statement position carries E-EXPR-EMPTY; only a loop in value position should:\n%s", got)
	}
}

// runFrontendDriver feeds one fixture to the Kova driver in `MODE both`.
func runFrontendDriver(t *testing.T, driver, root, src string) string {
	t.Helper()
	cmd := exec.Command(driver)
	cmd.Stdin = strings.NewReader("MODE both\n" + src + "\n")
	cmd.Env = cleanEnv("KOVA_STD=" + filepath.Join(root, "std"))
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("the Kova driver refused %s, which is inside the grammar it claims (%v)\nstderr:\n%s", src, err, stderr.String())
	}
	return stdout.String()
}
