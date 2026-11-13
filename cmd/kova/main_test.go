package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/codegen/llvm"
	"github.com/kova/kova-compiler/pkg/diagnostics"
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
