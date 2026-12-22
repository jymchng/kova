// A type path into a module (`mod::Type`) is resolved through the module tree
// the analyzer already loads for `mod` declarations, not refused.
//
// The claim under test: before this landing `resolve_type` refused every
// `NamedType` with more than one path segment ("a module-qualified type"), so a
// file that typed anything as `types::Point` was never analyzed past that
// parameter. It now checks that the head names a module of the crate, finds the
// module's file the way the loader does (beside the declaring file, `name.kova`
// before `name/mod.kova`) and looks the item up in it - a struct or enum is a
// named type, an alias is followed.
//
// The qualifying program below is analyzed end to end by both sides: `types` is
// a real module, `Point` is a struct it declares, and nothing else in the file
// is outside the slice. The refusing program drops the `mod types;`
// declaration, and the analyzer must refuse by name rather than accept a type
// whose module the program never imported.

package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/semadump"
)

// writeSemaModuleTree writes files into one scratch directory and returns the
// path of main.kova. KOVA_TEST_TMPDIR redirects the scratch base when the suite
// sets it, as in writeSemaUseTreeFixture.
func writeSemaModuleTree(t *testing.T, files map[string]string) string {
	t.Helper()

	dir := os.Getenv("KOVA_TEST_TMPDIR")
	if dir == "" {
		dir = t.TempDir()
	} else {
		if err := os.MkdirAll(dir, 0o777); err != nil {
			t.Fatalf("create KOVA_TEST_TMPDIR=%q: %v", dir, err)
		}
		var err error
		dir, err = os.MkdirTemp(dir, "sema-mod-")
		if err != nil {
			t.Fatalf("create a scratch directory: %v", err)
		}
		t.Cleanup(func() { os.RemoveAll(dir) })
	}
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	return filepath.Join(dir, "main.kova")
}

const qualifiedTypeMain = `mod types;

fn describe(p: types::Point) -> i32 {
    return 1;
}

fn main() {
    println(1);
}
`

const qualifiedTypeModule = `pub struct Point {
    pub x: i32,
    pub y: i32,
}
`

// TestSemaQualifiedTypeResolves pins the accepting half: the qualified type is
// a struct of a module the file declares, so the analyzer's `@DIAG` body must
// be stage-0's (empty) rather than a refusal.
func TestSemaQualifiedTypeResolves(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	path := writeSemaModuleTree(t, map[string]string{
		"main.kova":  qualifiedTypeMain,
		"types.kova": qualifiedTypeModule,
	})
	reference, err := semadump.Block(path)
	if err != nil {
		t.Fatalf("stage-0 cannot analyze the qualifying program: %v", err)
	}
	if !strings.Contains(reference, "@DIAG\n@@END") {
		t.Fatalf("stage-0 was expected to accept the qualifying program, but its block is not an empty @DIAG body:\n%s", reference)
	}

	drive := runSemaDriver(root, driver, path)
	if drive.err != nil {
		t.Fatalf("`types::Point` names a struct of a declared module, but the analyzer refused: %v\nstderr:\n%s", drive.err, drive.stderr)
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
		failSemaDivergence(t, "qualified type", want, got)
	}
}

// TestSemaQualifiedTypeWithoutModuleRefuses pins the guard: `types::Point`
// without `mod types;` is not a type this slice can accept, because the module
// it names is not part of the program.
func TestSemaQualifiedTypeWithoutModuleRefuses(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn describe(p: types::Point) -> i32 {
    return 1;
}

fn main() {
    println(1);
}
`
	path := writeSemaUseTreeFixture(t, "qualified_no_module.kova", src)
	drive := runSemaDriver(root, driver, path)
	if drive.err == nil {
		t.Fatalf("`types::Point` with no `mod types;` must refuse, but the driver exited 0:\n%s", drive.stdout)
	}
	if strings.TrimSpace(drive.stdout) != "" {
		t.Fatalf("a refusal must print no block on stdout, got:\n%s", drive.stdout)
	}
	if !strings.Contains(drive.stderr, "compiler/PARITY-SEMA.md") {
		t.Fatalf("a refusal must name compiler/PARITY-SEMA.md, got stderr:\n%s", drive.stderr)
	}
	if !strings.Contains(drive.stderr, "a qualified type that names no module") {
		t.Fatalf("the refusal should name the arm, got stderr:\n%s", drive.stderr)
	}
}
