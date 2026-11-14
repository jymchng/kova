package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/codegen/llvm"
	"github.com/kova/kova-compiler/pkg/diagnostics"
	"github.com/kova/kova-compiler/pkg/modloader"
)

// A module that lost a value must never reach llc.
//
// The emitter refuses an expression whose type the checker left unresolved and
// reports it through Err (see pkg/codegen/llvm/emitter_failures.go), but that
// only binds if the *driver* acts on the answer: the first version reported it
// with fail(), which os.Exit'd three lines deep in compileToIR, and deleting
// those three lines left `go test ./...` entirely green - cmd/kova had no test
// file and no other test runs the driver, so the one guarantee the fix exists
// for was the one thing nothing checked.
//
// Reaching this path for real needs a checker that leaves a type unresolved,
// which is a bug rather than a fixture, so the emitter offers a documented
// fault injection (llvm.FailNextLoweringForTest) that reports through the same
// record a real failure uses. That makes the assertion below honest: it drives
// the production path - compileToIR, the bag, the "no IR to return" answer -
// and fails if the driver ever drops the answer again.

// repoRoot resolves the repository root from cmd/kova, where `go test` runs.
func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "std", "runtime")); err != nil {
		t.Fatalf("repo root %q has no std/runtime: %v", root, err)
	}
	return root
}

// compileOne compiles a single-file program the way the CLI does.
func compileOne(t *testing.T, src string) (string, *diagnostics.Bag) {
	t.Helper()
	root := repoRoot(t)
	// The std search is a property of the built binary (build-time root) or of
	// $KOVA_STD; a test binary has neither, so it supplies both.
	t.Setenv("KOVA_STD", filepath.Join(root, "std"))
	buildRootDir = root

	file := filepath.Join(t.TempDir(), "main.kova")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	return compileToIR([]string{file}, &opts{})
}

// TestCodegenFailureYieldsNoIR is the guard for the whole chain: an expression
// the emitter refused must come back as an error and no IR, so buildExe - which
// exits on bag.HasErrors() before it ever looks at llc - cannot compile it.
func TestCodegenFailureYieldsNoIR(t *testing.T) {
	llvm.FailNextLoweringForTest(1)
	defer llvm.ClearLoweringFaultForTest()

	ir, bag := compileOne(t, "fn main() { println(7) }\n")
	if ir != "" {
		t.Fatalf("compileToIR returned an IR path %q for a module the emitter refused: it would be handed to llc", ir)
	}
	errs := bag.Errors()
	if len(errs) != 1 {
		t.Fatalf("got %d error(s), want exactly 1: %v", len(errs), errs)
	}
	if errs[0].Code != diagnostics.ECodegenUnresolved {
		t.Errorf("error code is %s, want %s: a codegen failure is not a tool failure", errs[0].Code, diagnostics.ECodegenUnresolved)
	}
	// The message is the report's whole value: "some expression had no type"
	// would leave a reader nowhere to look.
	for _, want := range []string{"has no type", "an expression"} {
		if !strings.Contains(errs[0].Message, want) {
			t.Errorf("diagnostic does not name %q: %s", want, errs[0].Message)
		}
	}
}

// TestCleanProgramStillProducesIR is the control: the injection is what made the
// previous test fail, so a driver that refused everything would not pass both.
func TestCleanProgramStillProducesIR(t *testing.T) {
	ir, bag := compileOne(t, "fn main() { println(7) }\n")
	if bag.HasErrors() {
		t.Fatalf("a clean program was rejected: %v", bag.Errors())
	}
	if ir == "" {
		t.Fatal("a clean program produced no IR path")
	}
	defer os.Remove(ir)
	body, err := os.ReadFile(ir)
	if err != nil {
		t.Fatalf("read emitted IR: %v", err)
	}
	if !strings.Contains(string(body), "define i32 @main") {
		t.Error("emitted IR has no @main")
	}
}

// TestUnitProgramIsNotACodegenFailure is the same boundary as pkg/e2e's unit
// test, asserted through the driver: `println(())` builds, because a unit has no
// value to lose and the diagnostic must not claim otherwise.
func TestUnitProgramIsNotACodegenFailure(t *testing.T) {
	ir, bag := compileOne(t, "fn main() { println(()) }\n")
	if bag.HasErrors() {
		t.Fatalf("println(()) was rejected as a codegen bug: %v", bag.Errors())
	}
	if ir == "" {
		t.Fatal("println(()) produced no IR path")
	}
	os.Remove(ir)
}

// $KOVA_STD is an instruction, not a hint: a value that names no std sources
// must fail the compilation instead of falling back to the repository's tree.
//
// The fallback was invisible, which is what made it dangerous. Measured at
// 8ca90e6 with a compiler built from the tree,
// `KOVA_STD=/nonexistent/xyz kova run tests/integration/test_gc_vec_pop_transfer.kova`
// printed the fixture's three lines with rc=0 - byte-identical to the real std
// tree - so a measurement recipe that prefixed absolute paths with $PWD "ran"
// four columns of a table without reverting a single file. Each of the three
// tests below pins one arm of the new rule: a bogus explicit tree is refused,
// an unset variable keeps resolving the compiler's own std/, and a valid
// explicit tree is still accepted (otherwise "refuse everything" would pass).
func TestExplicitStdThatNamesNoSourcesIsRefused(t *testing.T) {
	bogus := filepath.Join(t.TempDir(), "nonexistent", "xyz")
	t.Setenv(modloader.StdEnvVar, bogus)

	err := checkStdEnv()
	if err == nil {
		t.Fatalf("%s=%s was accepted; the search would have fallen back to another candidate and reported a result measured against a tree the caller never named", modloader.StdEnvVar, bogus)
	}
	// The message is the whole value of the diagnostic: it has to name the
	// variable and the path the caller wrote, or the reader cannot tell which
	// setting was wrong.
	for _, want := range []string{modloader.StdEnvVar, bogus} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the rejection does not name %q: %s", want, err.Error())
		}
	}
	if !strings.Contains(err.Error(), "standard-library") {
		t.Errorf("the rejection does not say what the path failed to be: %s", err.Error())
	}
}

// TestUnsetStdEnvKeepsTheCompilerOwnTree is the control for the rejection: with
// no override the search is unchanged, and the default candidate still resolves
// this repository's std/runtime sources - the thing every fixture build needs.
func TestUnsetStdEnvKeepsTheCompilerOwnTree(t *testing.T) {
	root := repoRoot(t)
	// An empty value is how the shell harness and the tests spell "no
	// override", and it must keep meaning that.
	t.Setenv(modloader.StdEnvVar, "")

	if err := checkStdEnv(); err != nil {
		t.Fatalf("an unset %s was refused: %v", modloader.StdEnvVar, err)
	}

	// The default resolution has to keep working, not merely stay unrejected:
	// the build root is what a relocated binary falls back to.
	prev := buildRootDir
	buildRootDir = root
	t.Cleanup(func() { buildRootDir = prev })

	files, err := modloader.RuntimeSources()
	if err != nil {
		t.Fatalf("the unset default no longer resolves the repository's runtime sources: %v", err)
	}
	found := false
	for _, f := range files {
		if filepath.Dir(f) == filepath.Join(root, "std", "runtime") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("the default search resolved %v, not this repository's std/runtime", files)
	}
}

// TestValidExplicitStdTreeIsAccepted is the other control: the check has to be
// a check, not a refusal of the mechanism. A copied std/ tree - the shape every
// measurement recipe uses, and one whose directory name is not "std" - must be
// accepted and returned verbatim.
func TestValidExplicitStdTreeIsAccepted(t *testing.T) {
	root := repoRoot(t)
	// A copy under a different name is exactly what
	// `cp -r std "$TMPDIR/std_gc_at_HEAD"` produces.
	copied := filepath.Join(t.TempDir(), "std_gc_at_HEAD")
	if err := os.MkdirAll(filepath.Join(copied, "runtime"), 0o755); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(root, "std", "runtime", "gc.kova"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(copied, "runtime", "gc.kova"), body, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(modloader.StdEnvVar, copied)

	if err := checkStdEnv(); err != nil {
		t.Fatalf("%s=%s was refused, so no measurement recipe could select a tree: %v", modloader.StdEnvVar, copied, err)
	}
	dir, err := modloader.ExplicitStdDir()
	if err != nil {
		t.Fatalf("ExplicitStdDir: %v", err)
	}
	if dir != copied {
		t.Fatalf("ExplicitStdDir = %q, want the directory that was named, %q", dir, copied)
	}
}
