// An extern declaration is a signature, not a body.
//
// compiler/sema.kova refused every `extern "C" fn ...;` with "an extern
// declaration", and that stopped `MODE sema` on the first declaration of the
// analyzer's own source (compiler/sema.kova line 87). stage-0 registers the
// declaration like any other function and checks no body for it
// (pkg/sema/checker.go checkFunction returns as soon as Decl.Body is nil), so
// the accepting program below must produce the same (empty) @DIAG body on both
// sides - and a call to the declared name is an ordinary call whose arguments
// are compared with the declared parameters, which is what the second program
// exercises.
//
// The refusing case is the other shape of the same grammar: an extern
// declaration *with* a body is legal, and stage-0 checks that body as an
// ordinary function body (measured: an empty @DIAG body for
// `extern "C" fn f(x: i32) -> i32 { return x }`). The slice does not model that
// pair yet, so it refuses by name instead of checking half of it - and a
// refusal is a smaller answer than the silent accept the contract forbids.
package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const externDeclProgram = `extern "C" fn kova_test_strlen(s: &str) -> i64;

fn main() {
    let n: i64 = kova_test_strlen("hi")
    println(n)
}
`

// TestSemaExternDeclarationAgrees holds a bodyless extern declaration to
// stage-0: the declaration itself is accepted, and the call below it resolves
// through the function table with its declared parameter and return types.
func TestSemaExternDeclarationAgrees(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)
	want, got := runSemaScopeFixture(t, root, driver, "extern_decl.kova", externDeclProgram)
	if len(want) != 0 {
		t.Fatalf("stage-0 reports %d diagnostic(s) for a bodyless extern declaration, so this is not the accepting shape the test needs:\n  %s",
			len(want), strings.Join(want, "\n  "))
	}
	if len(got) != 0 {
		t.Fatalf("the analyzer reports %d diagnostic(s) where stage-0 accepts the extern declaration:\n  %s",
			len(got), strings.Join(got, "\n  "))
	}
}

// TestSemaExternWithBodyRefuses pins the boundary: the shape with a body is
// refused by name (stage-0 accepts it, so this is a refusal, not an answer).
func TestSemaExternWithBodyRefuses(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	dir := semaScopeTempDir(t)
	path := filepath.Join(dir, "extern_with_body.kova")
	src := "extern \"C\" fn f(x: i32) -> i32 {\n    return x\n}\n\nfn main() {\n    println(f(1))\n}\n"
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatalf("write the fixture: %v", err)
	}

	drive := runSemaDriver(root, driver, path)
	if drive.err == nil {
		t.Fatalf("an extern declaration with a body should be refused by name, but the analyzer accepted it. stdout:\n%s", drive.stdout)
	}
	if !strings.Contains(drive.stderr, "an extern declaration with a body") {
		t.Fatalf("the refusal should name the shape, said:\n%s", drive.stderr)
	}
	if !strings.Contains(drive.stderr, "PARITY-SEMA.md") {
		t.Fatalf("the refusal should name compiler/PARITY-SEMA.md, said:\n%s", drive.stderr)
	}
}
