// Black-box tests for the standard-library search of a *built* `kova` binary.
//
// They are the std counterpart of cli_runtime_test.go, and they cover the goal
// that the runtime lookup fix left open:
//
//	$ cd /tmp && /somewhere/kova run /tmp/x/s.kova     # s.kova: use std::string;
//	error: standard-library module 'std::string' not found: no std/string.kova ...
//
// The std search used to be `$KOVA_STD`, then a walk up from the current working
// directory, so it only worked while the cwd happened to sit inside the source
// tree. The unit-level rules are pinned in pkg/modloader/std_search_test.go;
// these tests pin the observable behaviour: a program that imports the standard
// library builds and runs from a foreign working directory, both when the
// compiler sits in its own tree and when only the binary was carried elsewhere
// (the `make install` shape, where the build-time root baked in by
// `make build` is what saves it), and the "not found" diagnostic names every
// path that was searched.
package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// stdProg imports the standard library, so running it exercises the std search
// (and nothing else about the CLI).
const stdProg = "use std::string;\n" +
	"\n" +
	"fn main() -> i32 {\n" +
	"    println(string::is_valid_utf8(\"ok\"));\n" +
	"    return 0;\n" +
	"}\n"

// stdLookupEnv hides any ambient standard-library override so a test sees only
// the lookup rules it is exercising.
func stdLookupEnv(extra ...string) []string {
	return cleanEnv(append([]string{"KOVA_STD="}, extra...)...)
}

// buildProject copies the parts of the repository a compiler needs (sources,
// runtime and standard library) into a fresh directory and runs `make build`
// there, returning the project root and the built binary.
func buildProject(t *testing.T) (proj, bin string) {
	t.Helper()
	proj = filepath.Join(t.TempDir(), "proj")
	src := repoRoot(t)
	for _, entry := range []string{"Makefile", "go.mod", "cmd", "pkg", "runtime", "std"} {
		copyTree(t, filepath.Join(src, entry), filepath.Join(proj, entry))
	}
	if out, err := runIn(t, proj, cleanEnv(), "make", "build"); err != nil {
		t.Fatalf("make build in a copied tree: %v\n%s", err, out)
	}
	bin = filepath.Join(proj, "kova")
	if _, err := os.Stat(bin); err != nil {
		t.Fatalf("make build did not produce %s: %v", bin, err)
	}
	return proj, bin
}

// TestCLIRunsStdProgramFromForeignWorkingDirectory is the regression test for
// the goal: a compiler built the way `make build` builds it must compile and run
// a program that imports the standard library from an unrelated working
// directory -- with the binary in its own tree (the `std/` directory sits beside
// it) and after the binary alone has been copied elsewhere (only the build-time
// root baked in by the Makefile can find `std/`).
func TestCLIRunsStdProgramFromForeignWorkingDirectory(t *testing.T) {
	requireTool(t, "bash", "make", "go", "gcc", "llc-19")
	if testing.Short() {
		t.Skip("CLI build test skipped in -short mode")
	}

	root := t.TempDir()
	proj, inTree := buildProject(t)

	// The program lives outside the project, and the compiler is invoked from
	// that directory (cwd = work), exactly like the reported repro.
	work := filepath.Join(root, "somewhere", "else")
	mustWrite(t, filepath.Join(work, "s.kova"), stdProg)

	// (a) the in-tree binary, run from elsewhere: the `std/` directory next to
	// the executable is what resolves the import.
	if out, err := runIn(t, work, stdLookupEnv(), inTree, "run", "s.kova"); err != nil {
		t.Fatalf("in-tree kova run from %s failed: %v\n%s", work, err, out)
	} else if out != "true\n" {
		t.Errorf("in-tree kova run printed %q, want %q", out, "true\n")
	}

	// (b) only the binary is carried elsewhere: nothing sits beside it, so the
	// build-time root baked in by `make build` has to be used.
	relocated := filepath.Join(root, "relocated")
	if err := os.MkdirAll(relocated, 0o755); err != nil {
		t.Fatal(err)
	}
	copyFile(t, inTree, filepath.Join(relocated, "kova"), 0o755)
	if out, err := runIn(t, work, stdLookupEnv(), filepath.Join(relocated, "kova"), "run", "s.kova"); err != nil {
		t.Fatalf("relocated kova run failed (is the build-time root forwarded to the std search?): %v\n%s", err, out)
	} else if out != "true\n" {
		t.Errorf("relocated kova run printed %q, want %q", out, "true\n")
	}

	// Sanity: the copied tree really is the one that resolved it.
	if _, err := os.Stat(filepath.Join(proj, "std", "string.kova")); err != nil {
		t.Fatalf("the copied project has no std/string.kova: %v", err)
	}
}

// TestCLIFindsStdBesideItsOwnBinary covers the layout `make build` produces,
// with no build-time root baked in at all: resolution must come from the
// executable's own location, never from the working directory.
func TestCLIFindsStdBesideItsOwnBinary(t *testing.T) {
	requireTool(t, "go", "gcc", "llc-19")
	if testing.Short() {
		t.Skip("CLI build test skipped in -short mode")
	}

	root := t.TempDir()
	binDir := filepath.Join(root, "bin")
	bin := filepath.Join(binDir, "kova")
	buildCLI(t, bin, false)
	// The compiler needs both halves of its tree: the C runtime and std/.
	copyTree(t, filepath.Join(repoRoot(t), "runtime"), filepath.Join(binDir, "runtime"))
	copyTree(t, filepath.Join(repoRoot(t), "std"), filepath.Join(binDir, "std"))

	work := filepath.Join(root, "work")
	mustWrite(t, filepath.Join(work, "s.kova"), stdProg)
	out, err := runIn(t, work, stdLookupEnv(), bin, "run", "s.kova")
	if err != nil {
		t.Fatalf("kova run failed although std/ sits beside the binary: %v\n%s", err, out)
	}
	if out != "true\n" {
		t.Errorf("output = %q, want %q", out, "true\n")
	}
}

// TestCLIReportsMissingStdInsteadOfBareNotFound is the "clear diagnostic" half:
// when no candidate exists the user must be told which paths were searched (and
// how to override them), not just "no std/<name>.kova found".
func TestCLIReportsMissingStdInsteadOfBareNotFound(t *testing.T) {
	requireTool(t, "go", "gcc", "llc-19")
	if testing.Short() {
		t.Skip("CLI build test skipped in -short mode")
	}
	// A system-wide standard library would legitimately satisfy the search and
	// make the "nothing found" case unreachable.
	if _, err := os.Stat("/usr/local/share/kova/std"); err == nil {
		t.Skip("/usr/local/share/kova/std exists on this machine")
	}

	root := t.TempDir()
	binDir := filepath.Join(root, "bin")
	bin := filepath.Join(binDir, "kova")
	buildCLI(t, bin, false)

	work := filepath.Join(root, "work")
	mustWrite(t, filepath.Join(work, "s.kova"), stdProg)

	out, err := runIn(t, work, stdLookupEnv(), bin, "check", "s.kova")
	requireFailure(t, "kova check without any standard library", err, out)
	if !strings.Contains(out, "standard-library module 'std::string' not found") {
		t.Errorf("missing the standard-library headline:\n%s", out)
	}
	// Every directory the search considered must be listed, including the ones
	// derived from the executable's own directory.
	for _, p := range []string{
		filepath.Join(binDir, "std", "string.kova"),
		filepath.Join(root, "std", "string.kova"),
		filepath.Join(work, "std", "string.kova"),
		filepath.Join("/usr/local/share/kova", "std", "string.kova"),
	} {
		if !strings.Contains(out, p) {
			t.Errorf("diagnostic does not list searched path %q:\n%s", p, out)
		}
	}
	if !strings.Contains(out, "hint: set KOVA_STD=") {
		t.Errorf("diagnostic does not mention the KOVA_STD override:\n%s", out)
	}
}
