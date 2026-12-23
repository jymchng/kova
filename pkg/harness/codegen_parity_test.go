// Codegen parity: stage-0's LLVM emitter against the Kova-written back end.
//
// compiler/PARITY-CODEGEN.md fixes the contract: the IR the Kova back end
// prints for a fixture is byte-identical to stage-0's, and anything outside the
// slice is refused (exit 2 naming the document) rather than approximated. The
// compared unit is the fixture's own IR - the functions its source defines plus
// the fixed @main wrapper - because the rest of stage-0's module is the runtime
// prelude compiled from std/runtime/*.kova, which is not the program and which
// the Kova slice does not emit.
//
// Both sides are built from the working tree: `kova ir` is stage-0's textual
// IR path, and the driver is `compiler/main.kova` built by that same CLI. The
// test extracts the program's function blocks from stage-0's module and diffs
// them against the driver's MODE codegen block. A construct the slice does not
// cover must refuse - no block on stdout, exit 2, the document named - never a
// partial IR section that could diff clean against a shorter module.
package harness

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// programIR selects the fixture's own function blocks from stage-0's whole
// module: the user's `main` (emitted as `__kova_main`) and the platform
// `@main` wrapper, in file order, with the blank line stage-0 writes after
// each.
func programIR(t *testing.T, ir string) string {
	t.Helper()
	lines := strings.Split(ir, "\n")
	var out strings.Builder
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if !strings.HasPrefix(line, "define ") {
			continue
		}
		if !strings.Contains(line, "@__kova_main(") &&
			!strings.Contains(line, "@main(") {
			continue
		}
		for ; i < len(lines); i++ {
			out.WriteString(lines[i])
			out.WriteString("\n")
			if lines[i] == "}" {
				out.WriteString("\n")
				break
			}
		}
	}
	if out.Len() == 0 {
		t.Fatalf("stage-0's module has no @__kova_main/@main block:\n%s", ir)
	}
	return out.String()
}

// runCodegenDriver feeds one path to the driver in `MODE codegen` and returns
// stdout, stderr and the error (a refusal is an *exec.ExitError).
func runCodegenDriver(root, driver, abs string) (string, string, error) {
	cmd := exec.Command(driver)
	cmd.Dir = root
	cmd.Env = cleanEnv("KOVA_STD=" + filepath.Join(root, "std"))
	cmd.Stdin = strings.NewReader("MODE codegen\n" + abs + "\n")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

// codegenDriver builds the `kova` CLI and the Kova IR driver from the tree.
func codegenDriver(t *testing.T) (string, string) {
	t.Helper()
	root := repoRoot(t)
	bin := filepath.Join(t.TempDir(), "kova")
	buildCLI(t, bin, true)
	driver := filepath.Join(t.TempDir(), "kfront")
	out, err := runIn(t, t.TempDir(), cleanEnv("KOVA_STD="), bin, "build",
		filepath.Join(root, "compiler/main.kova"), "-o", driver)
	if err != nil {
		t.Fatalf("building compiler/main.kova failed: %v\n%s", err, out)
	}
	return bin, driver
}

// irBlock takes the IR lines out of the driver's @@FILE/@IR/@@END block.
func irBlock(t *testing.T, stdout, abs string) string {
	t.Helper()
	lines := paritySplitLines(stdout)
	if len(lines) < 3 {
		t.Fatalf("the driver printed no well-formed block:\n%s", stdout)
	}
	if lines[0] != "@@FILE "+abs {
		t.Fatalf("the block's header is %q, want %q", lines[0], "@@FILE "+abs)
	}
	if lines[1] != "@IR" {
		t.Fatalf("the block's second line is %q, want @IR", lines[1])
	}
	if lines[len(lines)-1] != "@@END" {
		t.Fatalf("the block does not end with @@END:\n%s", stdout)
	}
	return strings.Join(lines[2:len(lines)-1], "\n") + "\n"
}

// TestCodegenParityMainReturnZero is the one fixture the first slice covers:
// the IR of `fn main() -> i32 { return 0 }` must be stage-0's byte for byte.
func TestCodegenParityMainReturnZero(t *testing.T) {
	root := repoRoot(t)
	bin, driver := codegenDriver(t)

	abs := filepath.Join(root, "pkg/harness/testdata/codegen/main_return_zero.kova")
	ll := filepath.Join(t.TempDir(), "out.ll")
	if out, err := runIn(t, root, cleanEnv("KOVA_STD="+filepath.Join(root, "std")),
		bin, "ir", abs, "-o", ll); err != nil {
		t.Fatalf("stage-0 could not emit IR: %v\n%s", err, out)
	}
	raw, err := os.ReadFile(ll)
	if err != nil {
		t.Fatalf("reading stage-0's IR: %v", err)
	}
	want := programIR(t, string(raw))

	stdout, stderr, err := runCodegenDriver(root, driver, abs)
	if err != nil {
		t.Fatalf("the code generator refused a covered fixture: %v\nstderr:\n%s", err, stderr)
	}
	got := irBlock(t, stdout, abs)
	if got != want {
		t.Fatalf("the IR differs from stage-0\n--- stage-0 ---\n%s\n--- kova ---\n%s", want, got)
	}
}

// TestCodegenRefusesOutsideTheSlice pins the other direction: a program the
// slice does not cover refuses cleanly, with no partial IR on stdout.
func TestCodegenRefusesOutsideTheSlice(t *testing.T) {
	root := repoRoot(t)
	_, driver := codegenDriver(t)

	dir := t.TempDir()
	src := filepath.Join(dir, "other.kova")
	if err := os.WriteFile(src, []byte("fn main() -> i32 {\n    return 1\n}\n"), 0o644); err != nil {
		t.Fatalf("writing the fixture: %v", err)
	}
	stdout, stderr, err := runCodegenDriver(root, driver, src)
	if err == nil {
		t.Fatalf("a return value other than 0 must refuse, but the driver exited 0:\n%s", stdout)
	}
	if strings.TrimSpace(stdout) != "" {
		t.Fatalf("a refusal must print no block on stdout, got:\n%s", stdout)
	}
	if !strings.Contains(stderr, "compiler/PARITY-CODEGEN.md") {
		t.Fatalf("a refusal must name compiler/PARITY-CODEGEN.md, got stderr:\n%s", stderr)
	}
	if !strings.Contains(stderr, "a return value other than the literal 0") {
		t.Fatalf("the refusal should name the construct, got stderr:\n%s", stderr)
	}
}
