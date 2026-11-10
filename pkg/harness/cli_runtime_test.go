// Black-box tests for the CLI's C-runtime lookup. They build the real `kova`
// binary and invoke it from directories that have nothing to do with the
// repository, which is the situation the historical cwd-relative lookup could
// not handle:
//
//	$ cd /tmp && /somewhere/kova run valid.kova
//	error: compile runtime (gcc): exit status 1
//	cc1: fatal error: runtime/kova.c: No such file or directory
//
// The unit-level rules behind the lookup are pinned in
// cmd/kova/runtime_lookup_test.go; these tests pin the observable behaviour of
// a built binary (and of `make build`'s -ldflags injection).
package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// kovaProg is the program the CLI tests compile and run. It is deliberately
// standard-library-free: the std search in pkg/modloader has its own,
// separately tracked, cwd-relative candidate list, so keeping this program free
// of `use std::...` keeps the runtime lookup the only thing under test.
const kovaProg = "fn used() -> i32 { return 1; }\n" +
	"\n" +
	"fn main() -> i32 {\n" +
	"    println(used());\n" +
	"    return 0;\n" +
	"}\n"

// runtimeLookupEnv hides any ambient runtime override so a test sees only the
// lookup rules it is exercising.
func runtimeLookupEnv(extra ...string) []string {
	return cleanEnv(append([]string{"KOVA_RUNTIME=", "KOVA_RUNTIME_DIR="}, extra...)...)
}

// kovaStdEnv is runtimeLookupEnv plus KOVA_STD pointing at this repository's
// std/, so the Kova runtime (std/runtime/*.kova, compiled into every program -
// pkg/rtsrc) is found while the test varies only the C-runtime lookup. The
// binary these tests build is deliberately bare: it has no std/ beside it, so
// without this the *runtime source* would be the thing reported missing.
func kovaStdEnv(t *testing.T, extra ...string) []string {
	t.Helper()
	withStd := append([]string{"KOVA_STD=" + filepath.Join(repoRoot(t), "std")}, extra...)
	return runtimeLookupEnv(withStd...)
}

// buildCLI builds ./cmd/kova from the repository sources into outPath.
//
// withBakedRoot mirrors what `make build` does (the Makefile passes
// -ldflags -X main.buildRuntimeDir=$(ROOT_DIR)); without it the compiler only
// has the paths it can derive from its own location, which is the layout a
// hand-copied `go build` produces.
func buildCLI(t *testing.T, outPath string, withBakedRoot bool) {
	t.Helper()
	root := repoRoot(t)
	args := []string{"build", "-o", outPath}
	if withBakedRoot {
		args = append(args, "-ldflags", "-X main.buildRuntimeDir="+root)
	}
	args = append(args, "./cmd/kova")
	if out, err := runIn(t, root, cleanEnv("GOFLAGS=-buildvcs=false"), "go", args...); err != nil {
		t.Fatalf("go build ./cmd/kova: %v\n%s", err, out)
	}
}

// TestCLIRunsFromForeignWorkingDirectory is the regression test for the goal:
// a compiler built the way `make build` builds it must run a valid program from
// an unrelated working directory, both when it sits in its own tree and when
// only the binary is carried elsewhere (the `make install` shape, where the
// baked-in build-time root is the thing that saves it).
func TestCLIRunsFromForeignWorkingDirectory(t *testing.T) {
	requireTool(t, "bash", "make", "go", "gcc", "llc-19")
	if testing.Short() {
		t.Skip("CLI build test skipped in -short mode")
	}

	root := t.TempDir()
	proj := filepath.Join(root, "proj")
	src := repoRoot(t)
	for _, entry := range []string{"Makefile", "go.mod", "cmd", "pkg", "runtime"} {
		copyTree(t, filepath.Join(src, entry), filepath.Join(proj, entry))
	}
	// `make build` must succeed and bake the project root in. That is the only
	// way the relocated copy below can still find runtime/kova.c.
	if out, err := runIn(t, proj, cleanEnv(), "make", "build"); err != nil {
		t.Fatalf("make build in a copied tree: %v\n%s", err, out)
	}
	inTree := filepath.Join(proj, "kova")
	if _, err := os.Stat(inTree); err != nil {
		t.Fatalf("make build did not produce %s: %v", inTree, err)
	}

	// The program lives outside the project, and the compiler is invoked from
	// that directory (cwd = work), exactly like the reported repro.
	work := filepath.Join(root, "somewhere", "else")
	mustWrite(t, filepath.Join(work, "valid.kova"), kovaProg)

	// (a) the in-tree binary, run from elsewhere.
	if out, err := runIn(t, work, kovaStdEnv(t), inTree, "run", "valid.kova"); err != nil {
		t.Fatalf("in-tree kova run from %s failed: %v\n%s", work, err, out)
	} else if out != "1\n" {
		t.Errorf("in-tree kova run printed %q, want %q", out, "1\n")
	}

	// (b) only the binary is carried elsewhere: nothing sits beside it, so the
	// build-time root baked in by the Makefile has to be used.
	relocated := filepath.Join(root, "relocated")
	if err := os.MkdirAll(relocated, 0o755); err != nil {
		t.Fatal(err)
	}
	copyFile(t, inTree, filepath.Join(relocated, "kova"), 0o755)
	if out, err := runIn(t, work, kovaStdEnv(t), filepath.Join(relocated, "kova"), "run", "valid.kova"); err != nil {
		t.Fatalf("relocated kova run failed (is -X main.buildRuntimeDir wired into `make build`?): %v\n%s", err, out)
	} else if out != "1\n" {
		t.Errorf("relocated kova run printed %q, want %q", out, "1\n")
	}
}

// TestCLIFindsRuntimeBesideItsOwnBinary covers the layout `make build` produces:
// the binary at the project root next to runtime/kova.c, with no build-time path
// baked in at all. Resolution here must come from the executable's own location,
// never from the working directory.
func TestCLIFindsRuntimeBesideItsOwnBinary(t *testing.T) {
	requireTool(t, "go", "gcc", "llc-19")
	if testing.Short() {
		t.Skip("CLI build test skipped in -short mode")
	}

	root := t.TempDir()
	binDir := filepath.Join(root, "bin")
	bin := filepath.Join(binDir, "kova")
	buildCLI(t, bin, false)
	copyFile(t, filepath.Join(repoRoot(t), "runtime", "kova.c"),
		filepath.Join(binDir, "runtime", "kova.c"), 0o644)

	work := filepath.Join(root, "work")
	mustWrite(t, filepath.Join(work, "valid.kova"), kovaProg)
	out, err := runIn(t, work, kovaStdEnv(t), bin, "run", "valid.kova")
	if err != nil {
		t.Fatalf("kova run failed although runtime/kova.c sits beside the binary: %v\n%s", err, out)
	}
	if out != "1\n" {
		t.Errorf("output = %q, want %q", out, "1\n")
	}
}

// TestCLIFindsInstalledRuntimeLayout covers the layout `make install` produces:
// <prefix>/bin/kova with the runtime under <prefix>/share/kova/runtime/kova.c.
func TestCLIFindsInstalledRuntimeLayout(t *testing.T) {
	requireTool(t, "go", "gcc", "llc-19")
	if testing.Short() {
		t.Skip("CLI build test skipped in -short mode")
	}

	root := t.TempDir()
	prefix := filepath.Join(root, "prefix")
	bin := filepath.Join(prefix, "bin", "kova")
	buildCLI(t, bin, false)
	copyFile(t, filepath.Join(repoRoot(t), "runtime", "kova.c"),
		filepath.Join(prefix, "share", "kova", "runtime", "kova.c"), 0o644)

	work := filepath.Join(root, "work")
	mustWrite(t, filepath.Join(work, "valid.kova"), kovaProg)
	out, err := runIn(t, work, kovaStdEnv(t), bin, "run", "valid.kova")
	if err != nil {
		t.Fatalf("kova run failed for the installed layout: %v\n%s", err, out)
	}
	if out != "1\n" {
		t.Errorf("output = %q, want %q", out, "1\n")
	}
}

// TestCLIRuntimeEnvOverride pins the two explicit overrides, including that a
// bogus one is reported rather than silently ignored.
func TestCLIRuntimeEnvOverride(t *testing.T) {
	requireTool(t, "go", "gcc", "llc-19")
	if testing.Short() {
		t.Skip("CLI build test skipped in -short mode")
	}

	root := t.TempDir()
	bin := filepath.Join(root, "bin", "kova")
	buildCLI(t, bin, false)

	work := filepath.Join(root, "work")
	mustWrite(t, filepath.Join(work, "valid.kova"), kovaProg)
	repoRuntime := filepath.Join(repoRoot(t), "runtime", "kova.c")

	out, err := runIn(t, work, kovaStdEnv(t, "KOVA_RUNTIME="+repoRuntime), bin, "run", "valid.kova")
	if err != nil {
		t.Fatalf("KOVA_RUNTIME override failed: %v\n%s", err, out)
	}
	if out != "1\n" {
		t.Errorf("KOVA_RUNTIME run printed %q, want %q", out, "1\n")
	}

	out, err = runIn(t, work, kovaStdEnv(t, "KOVA_RUNTIME_DIR="+repoRoot(t)), bin, "run", "valid.kova")
	if err != nil {
		t.Fatalf("KOVA_RUNTIME_DIR override failed: %v\n%s", err, out)
	}
	if out != "1\n" {
		t.Errorf("KOVA_RUNTIME_DIR run printed %q, want %q", out, "1\n")
	}

	bogus := filepath.Join(root, "no-such-dir", "kova.c")
	out, err = runIn(t, work, kovaStdEnv(t, "KOVA_RUNTIME="+bogus), bin, "run", "valid.kova")
	requireFailure(t, "KOVA_RUNTIME pointing at a missing file", err, out)
	if !strings.Contains(out, "KOVA_RUNTIME") || !strings.Contains(out, bogus) {
		t.Errorf("diagnostic for a bogus KOVA_RUNTIME should name the variable and the path; got:\n%s", out)
	}
}

// TestCLIReportsMissingRuntimeInsteadOfGccError is the "clear diagnostic" half
// of the goal: when no candidate exists the user must be told which paths were
// searched (and how to override them), not handed a raw gcc failure about a
// relative path they never wrote.
func TestCLIReportsMissingRuntimeInsteadOfGccError(t *testing.T) {
	requireTool(t, "go", "gcc", "llc-19")
	if testing.Short() {
		t.Skip("CLI build test skipped in -short mode")
	}
	// A system-wide runtime would legitimately satisfy the search and make the
	// "nothing found" case unreachable.
	//
	// The runtime the compiler looks for first is the Kova one: std/runtime/*.kova
	// is compiled into every program (pkg/rtsrc), so a tree with no std/ at all
	// reports the missing Kova source - naming every directory considered and
	// the KOVA_STD override - before the C-runtime lookup (still needed for the
	// symbols not yet ported) is reached.
	if _, err := os.Stat("/usr/local/share/kova/std/runtime"); err == nil {
		t.Skip("/usr/local/share/kova/std/runtime exists on this machine")
	}

	root := t.TempDir()
	binDir := filepath.Join(root, "bin")
	bin := filepath.Join(binDir, "kova")
	buildCLI(t, bin, false)

	work := filepath.Join(root, "work")
	mustWrite(t, filepath.Join(work, "valid.kova"), kovaProg)

	out, err := runIn(t, work, runtimeLookupEnv(), bin, "run", "valid.kova")
	requireFailure(t, "kova run without any runtime", err, out)
	if strings.Contains(out, "cc1: fatal error") {
		t.Errorf("still surfacing the raw gcc failure:\n%s", out)
	}
	if !strings.Contains(out, "no Kova runtime source found") {
		t.Errorf("missing the runtime headline:\n%s", out)
	}
	// Every path the search considered must be listed, including the ones
	// derived from the executable's own directory.
	for _, p := range []string{
		filepath.Join(binDir, "std", "runtime"),
		filepath.Join(root, "std", "runtime"),
		filepath.Join(work, "std", "runtime"),
	} {
		if !strings.Contains(out, p) {
			t.Errorf("diagnostic does not list searched path %q:\n%s", p, out)
		}
	}
	if !strings.Contains(out, "KOVA_STD") {
		t.Errorf("diagnostic does not mention the KOVA_STD override:\n%s", out)
	}
}
