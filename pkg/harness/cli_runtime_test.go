// Black-box tests for the CLI's runtime lookup.
//
// The runtime is `std/runtime/*.kova` now: Kova source that pkg/rtsrc compiles
// into every program, so "finding the runtime" means finding `std/`, which is
// pkg/modloader's job (stdSearchDirs). There is no `runtime/kova.c` to locate,
// no C compiler in the build path and no runtime archive on the link line, so
// what these tests pin is the part that still has to work: a built binary has
// to find its standard library from any working directory, in both layouts a
// compiler can be installed in, and it has to say plainly which directories it
// searched when it cannot.
//
// They build the real `kova` binary and invoke it from a directory that has
// nothing to do with the repository, which is the situation the historical
// cwd-relative lookup could not handle:
//
//	$ cd /tmp && /somewhere/kova run valid.kova
//	error: compile runtime (gcc): exit status 1
//	cc1: fatal error: runtime/kova.c: No such file or directory
//
// The unit-level rules behind the std search are pinned in
// pkg/modloader/std_search_test.go; these tests pin the observable behaviour of
// a built binary (and of `make build`'s -ldflags injection) for a program that
// needs the runtime and nothing else, so the *runtime* source is what has to be
// found. The layouts (beside the binary, installed under share/kova) are pinned
// in cli_std_test.go, which covers the same search with a `use std::` program;
// they are not repeated here.
package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// kovaProg is the program the CLI tests compile and run. It deliberately uses
// no `use std::` line, so the only standard-library file it needs is the
// runtime itself (std/runtime/*.kova, bundled into every program). That keeps
// the runtime lookup the thing under test rather than, say, std::io.
const kovaProg = "fn used() -> i32 { return 1; }\n" +
	"\n" +
	"fn main() -> i32 {\n" +
	"    println(used());\n" +
	"    return 0;\n" +
	"}\n"

// noStdEnv is the process environment with every standard-library override
// removed, so a test sees only the lookup rules it is exercising: the binary's
// own location and the root `make build` baked in. (`KOVA_STD=` is empty rather
// than absent because cleanEnv appends and empty wins.)
func noStdEnv() []string {
	return cleanEnv("KOVA_STD=")
}

// buildCLI builds ./cmd/kova from the repository sources into outPath.
//
// withBakedRoot mirrors what `make build` does (the Makefile passes
// -ldflags -X main.buildRootDir=$(ROOT_DIR)); without it the compiler only has
// the paths it can derive from its own location, which is the layout a
// hand-copied `go build` produces.
func buildCLI(t *testing.T, outPath string, withBakedRoot bool) {
	t.Helper()
	root := repoRoot(t)
	args := []string{"build", "-o", outPath}
	if withBakedRoot {
		args = append(args, "-ldflags", "-X main.buildRootDir="+root)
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
	requireTool(t, "make", "go", "gcc", "llc-19")
	if testing.Short() {
		t.Skip("CLI build test skipped in -short mode")
	}

	root := t.TempDir()
	proj := filepath.Join(root, "proj")
	src := repoRoot(t)
	// `std` is here because it *is* the runtime: the compiled binary has to
	// find it. `runtime` is deliberately absent - it no longer exists.
	for _, entry := range []string{"Makefile", "go.mod", "cmd", "pkg", "std"} {
		copyTree(t, filepath.Join(src, entry), filepath.Join(proj, entry))
	}
	// `make build` must succeed and bake the project root in. That is the only
	// way the relocated copy below can still find std/runtime/*.kova.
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

	// (a) the in-tree binary, run from elsewhere: `<exe-dir>/std` is where the
	// runtime sits, and the compiled program must find it there.
	if out, err := runIn(t, work, noStdEnv(), inTree, "run", "valid.kova"); err != nil {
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
	if out, err := runIn(t, work, noStdEnv(), filepath.Join(relocated, "kova"), "run", "valid.kova"); err != nil {
		t.Fatalf("relocated kova run failed (is -X main.buildRootDir wired into `make build`?): %v\n%s", err, out)
	} else if out != "1\n" {
		t.Errorf("relocated kova run printed %q, want %q", out, "1\n")
	}
}

// TestCLIReportsMissingRuntimeSource is the "clear diagnostic" half of the
// goal: when no candidate exists the user must be told which paths were
// searched (and how to override them), not handed a raw failure about a
// relative path they never wrote.
//
// It is also the guard for the deletion itself: the runtime is std/runtime,
// and nothing else. A compiler that still tried to reach a C runtime would
// either succeed (because a stale runtime/kova.c was found) or fail with a
// compiler-driver error naming it.
func TestCLIReportsMissingRuntimeSource(t *testing.T) {
	requireTool(t, "go", "gcc", "llc-19")
	if testing.Short() {
		t.Skip("CLI build test skipped in -short mode")
	}
	// A system-wide standard library would legitimately satisfy the search and
	// make the "nothing found" case unreachable.
	if _, err := os.Stat("/usr/local/share/kova/std/runtime"); err == nil {
		t.Skip("/usr/local/share/kova/std/runtime exists on this machine")
	}

	root := t.TempDir()
	binDir := filepath.Join(root, "bin")
	bin := filepath.Join(binDir, "kova")
	buildCLI(t, bin, false)

	work := filepath.Join(root, "work")
	mustWrite(t, filepath.Join(work, "valid.kova"), kovaProg)

	out, err := runIn(t, work, noStdEnv(), bin, "run", "valid.kova")
	requireFailure(t, "kova run without any runtime source", err, out)
	if strings.Contains(out, "cc1: fatal error") || strings.Contains(out, "runtime/kova.c") {
		t.Errorf("still trying to reach a C runtime:\n%s", out)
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
