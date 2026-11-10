// Proves the generated AST mirror (compiler/ast.kova) is *usable*, not merely
// generated.
//
// astgen writes the mirror from stage-0's Go AST, and nothing in the Go test
// suite ever compiled it -- so it drifted until `finally: Vec<Block>` (a
// keyword, since `finally` is one) made the whole file unparseable, and behind
// that sat two more defects: directly interface-typed fields (`ArrayLit.
// repeat_val: Expr`) were mirrored inline, closing a size cycle the language
// rejects, and the named types pkg/diagnostics contributes (`Code`,
// `Severity`) were referenced without ever being declared.
//
// A generated file that no test reads is not a deliverable, so these tests read
// it the only way that counts: through the real compiler. `compiler/
// ast_selftest.kova` imports the mirror, builds a nested tree, reads it back by
// pattern matching and prints a fixed report; the tests check that the module
// type-checks and that the report is byte-identical to what is expected, which
// is what makes a dropped, reordered or silently retyped field a failure.
package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// astSelfTestPath is the driver that imports the mirror. It lives beside
// compiler/ast.kova because a Kova `mod ast;` resolves relative to the file.
const astSelfTestPath = "compiler/ast_selftest.kova"

// astSelfTestReport is the exact stdout of compiler/ast_selftest.kova.
//
// Every line is a value that crossed a boundary the mirror has to get right:
// an `Expr` reached through an enum payload and a Vec, an enum variant matched
// by hand, a tuple's element order and arity, an absent child read as an empty
// Vec (the mirror's spelling of nil), and the two named diagnostics types
// printed from constants.
const astSelfTestReport = `op=+
l.len=1
l.name=a
r.value=2
tuple.len=2
tuple.0=7
tuple.1=b
param.type.len=0
diag.code=E-CALL-001
diag.severity=1
ast mirror ok
`

// astMirrorDriver builds the compiler into a temporary directory and returns
// its path together with the source file to run.
func astMirrorDriver(t *testing.T) (bin, prog string) {
	t.Helper()
	requireTool(t, "go", "gcc", "llc-19")
	if testing.Short() {
		t.Skip("ast mirror test builds the CLI and is skipped in -short mode")
	}
	root := repoRoot(t)
	bin = filepath.Join(t.TempDir(), "kova")
	buildCLI(t, bin, true)
	prog = filepath.Join(root, astSelfTestPath)
	if _, err := os.Stat(prog); err != nil {
		t.Fatalf("driver %s is missing: %v", astSelfTestPath, err)
	}
	// The driver imports the mirror, so compiling it from a foreign working
	// directory also pins that module resolution follows the file and not the
	// caller's cwd.
	return bin, prog
}

// TestASTMirrorTypeChecks is the goal's stated pin: the generated mirror has to
// pass the real type checker. `check` on the driver covers both files, because
// a Kova module is checked together with what it imports.
func TestASTMirrorTypeChecks(t *testing.T) {
	bin, prog := astMirrorDriver(t)
	out, err := runIn(t, t.TempDir(), cleanEnv("KOVA_STD="), bin, "check", prog)
	if err != nil {
		t.Fatalf("kova check %s failed: %v\n%s", astSelfTestPath, err, out)
	}
	if !strings.Contains(out, "OK") {
		t.Fatalf("kova check %s printed no success line:\n%s", astSelfTestPath, out)
	}
}

// TestASTMirrorRoundTripsNestedNodes compiles and runs the driver, so the
// mirror is proven to survive construction, matching and printing at run time
// rather than only to type-check.
func TestASTMirrorRoundTripsNestedNodes(t *testing.T) {
	bin, prog := astMirrorDriver(t)
	out, err := runIn(t, t.TempDir(), cleanEnv("KOVA_STD="), bin, "run", prog)
	if err != nil {
		t.Fatalf("kova run %s failed: %v\n%s", astSelfTestPath, err, out)
	}
	if out != astSelfTestReport {
		t.Fatalf("ast mirror report changed.\ngot:\n%s\nwant:\n%s", out, astSelfTestReport)
	}
}
