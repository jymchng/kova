// Package harness contains regression tests for the *shell test harness*
// (tests/run_integration.sh, and by extension tests/run_acceptance.sh) rather
// than for the compiler. There is deliberately no non-test Go source here.
//
// The behaviour under test is a false-success path: the harness used to ignore
// a failed `make build` (`make build > /dev/null 2>&1`) and then run the suite
// against whatever stale ./kova binary happened to be left in the project
// root, reporting "All tests passed!" for a source tree that does not compile.
// The same blind spot made an extracted release copy unable to build at all
// (VCS stamping aborts when an ancestor directory holds a broken .git), which
// would have made the packaging verification report results from a stale
// binary.
//
// The harness's per-test wall-clock guard is covered here as well: a compiler
// that never returns -- and a compiled program that never exits -- have to fail
// their own case and really be killed (together with anything they spawned)
// instead of stalling the run or being left behind; and the guard must not need
// an external `timeout` per wrapped step, because that wrapper, not the
// compiler, is what used to dominate the suite's wall-clock time.
package harness

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Fragments of the harness output that the assertions key on. Kept as
// constants so a wording change in the harness is a deliberate, visible edit
// here too.
const (
	refuseMsg  = "refusing to run tests"
	successMsg = "All tests passed!"
	// Printed by the fake stale binary below if the harness ever executes it.
	staleRanMarker = "STALE_BINARY_RAN"
	// Printed by the harness when a step had to be killed by the per-test
	// timeout. The wording is asserted so a change to it is a visible edit here.
	hangMsg = "timed out after"
)

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

// repoRoot returns the absolute path of the repository root, i.e. the
// directory that contains go.mod and tests/run_integration.sh.
func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller(0) failed")
	}
	// <root>/pkg/harness/harness_test.go -> <root>
	return filepath.Dir(filepath.Dir(filepath.Dir(file)))
}

// requireTool skips the test when a command it depends on is not installed.
func requireTool(t *testing.T, names ...string) {
	t.Helper()
	for _, name := range names {
		if _, err := exec.LookPath(name); err != nil {
			t.Skipf("required tool %q is not available: %v", name, err)
		}
	}
}

// cleanEnv returns the process environment with GOFLAGS stripped, so that a
// sandbox decides for itself whether VCS stamping is enabled. Extra entries
// are appended and therefore win.
func cleanEnv(extra ...string) []string {
	var env []string
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "GOFLAGS=") {
			continue
		}
		env = append(env, kv)
	}
	return append(env, extra...)
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func copyFile(t *testing.T, src, dst string, mode os.FileMode) {
	t.Helper()
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatalf("read %s: %v", src, err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(dst), err)
	}
	if err := os.WriteFile(dst, data, mode); err != nil {
		t.Fatalf("write %s: %v", dst, err)
	}
}

// copyTree recursively copies a file or directory, preserving permission bits.
func copyTree(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return os.WriteFile(target, data, info.Mode().Perm())
	})
	if err != nil {
		t.Fatalf("copy %s -> %s: %v", src, dst, err)
	}
}

// newFakeProject builds a throw-away project layout the harness can run in: it
// gets the supplied Makefile, a copy of the real harness script, and a single
// trivial case. The harness derives PROJECT_DIR from the script's own location,
// so nothing outside the sandbox is touched.
func newFakeProject(t *testing.T, makefile string) string {
	t.Helper()
	root := t.TempDir()
	mustWrite(t, filepath.Join(root, "Makefile"), makefile)
	mustWrite(t, filepath.Join(root, "tests", "integration", "probe.kova"),
		"fn main() {\n    println(\"probe\")\n}\n")
	mustWrite(t, filepath.Join(root, "tests", "integration", "probe.expected"), "probe\n")
	copyFile(t, filepath.Join(repoRoot(t), "tests", "run_integration.sh"),
		filepath.Join(root, "tests", "run_integration.sh"), 0o755)
	return root
}

// writeStaleBinary plants an executable ./kova that pretends to be a working
// compiler: if the harness ever runs it, it prints a marker instead of doing
// anything useful. It is backdated so that the harness's freshness check sees
// an unambiguously old file even on filesystems with coarse timestamps.
func writeStaleBinary(t *testing.T, root string) {
	t.Helper()
	path := filepath.Join(root, "kova")
	mustWrite(t, path, "#!/bin/sh\necho "+staleRanMarker+"\nexit 0\n")
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatalf("chmod %s: %v", path, err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatalf("chtimes %s: %v", path, err)
	}
}

func runHarness(t *testing.T, root, caseName string) (string, error) {
	t.Helper()
	args := []string{filepath.Join(root, "tests", "run_integration.sh")}
	if caseName != "" {
		args = append(args, caseName)
	}
	cmd := exec.Command("bash", args...)
	cmd.Dir = root
	cmd.Env = cleanEnv()
	out, err := cmd.CombinedOutput()
	t.Logf("harness output (err=%v):\n%s", err, out)
	return string(out), err
}

// runHarnessBounded runs the harness under a wall-clock bound of its own. That
// bound is the test's safety net: if the harness ever loses its per-test
// timeout, the case hangs and this reports a stalled run instead of hanging
// `go test` forever. The third result says whether the outer bound expired.
func runHarnessBounded(t *testing.T, root string, limit time.Duration, env ...string) (string, error, bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", filepath.Join(root, "tests", "run_integration.sh"))
	cmd.Dir = root
	cmd.Env = cleanEnv(env...)
	out, err := cmd.CombinedOutput()
	stalled := ctx.Err() == context.DeadlineExceeded
	t.Logf("harness output (err=%v, stalled=%v):\n%s", err, stalled, out)
	return string(out), err, stalled
}

// newHangingCompilerProject is like newRunnableFakeProject, but its `make
// build` produces a compiler that never returns -- the shape of the pre-fix
// module loader, whose import-cycle cases never came back. The compiler records
// its own pid in hang.pids, ignores SIGTERM and then `exec`s `sleep`, so a guard
// that signals it only once cannot pass the test: the hang really has to be
// killed, and the caller can check that afterwards.
func newHangingCompilerProject(t *testing.T, caseFiles map[string]string) string {
	t.Helper()
	root := t.TempDir()
	mustWrite(t, filepath.Join(root, "Makefile"),
		"# probe Makefile: builds a compiler that hangs forever.\n"+
			".PHONY: build\n"+
			"build:\n"+
			"\t@cp hang-compiler.sh kova\n"+
			"\t@chmod +x kova\n")
	mustWrite(t, filepath.Join(root, "hang-compiler.sh"),
		"#!/bin/sh\n"+
			"# A compiler that never returns and refuses SIGTERM. It records its\n"+
			"# pid so the test can verify that the guard really killed it.\n"+
			"d=$(CDPATH= cd -- \"$(dirname -- \"$0\")\" && pwd)\n"+
			"echo $$ >> \"$d/hang.pids\"\n"+
			"trap '' TERM\n"+
			"exec sleep 600\n")
	repo := repoRoot(t)
	writeFixtureRuntime(t, root)
	copyFile(t, filepath.Join(repo, "tests", "run_integration.sh"),
		filepath.Join(root, "tests", "run_integration.sh"), 0o755)
	for rel, content := range caseFiles {
		mustWrite(t, filepath.Join(root, "tests", "integration", rel), content)
	}
	return root
}

// writeFixtureRuntime writes the runtime/kova.c that tests/run_integration.sh
// compiles unconditionally. The projects below all run a *fake* program -- hand
// written IR, or a compiler that never gets that far -- so the runtime is never
// called: it only has to exist and compile. Writing a stub instead of copying the
// real runtime/kova.c keeps these fixtures independent of how far the runtime
// port has got, which matters because a program built by the real compiler
// carries std/runtime and these hand-built ones do not.
func writeFixtureRuntime(t *testing.T, root string) {
	t.Helper()
	mustWrite(t, filepath.Join(root, "runtime", "kova.c"),
		"/* Stub runtime: the fake program these fixtures build calls libc only. */\n"+
			"typedef long long kova_i64;\n"+
			"kova_i64 kova_fixture_stub(void) { return 0; }\n")
}

// newFakeCompilerProgramProject builds a project whose fake compiler succeeds --
// it reports success for `check` and hands out IR for `ir -o <file>` -- so the
// harness reaches its program step and runs whatever that IR does. It is the
// shared shape behind the hanging-program projects below, which differ only in
// the IR (and therefore in *how* the program refuses to end). buildIR is called
// with the project root so the IR can name files inside it (a pid file).
func newFakeCompilerProgramProject(t *testing.T, buildIR func(root string) string, caseFiles map[string]string) string {
	t.Helper()
	root := t.TempDir()
	mustWrite(t, filepath.Join(root, "prog.ll"), buildIR(root))
	mustWrite(t, filepath.Join(root, "hang-program.sh"),
		"#!/bin/sh\n"+
			"# A compiler that accepts anything and hands out IR for a program that\n"+
			"# never finishes (see prog.ll).\n"+
			"d=$(CDPATH= cd -- \"$(dirname -- \"$0\")\" && pwd)\n"+
			"if [ \"$1\" = \"ir\" ]; then\n"+
			"    out=\"\"\n"+
			"    prev=\"\"\n"+
			"    for a in \"$@\"; do\n"+
			"        if [ \"$prev\" = \"-o\" ]; then out=\"$a\"; fi\n"+
			"        prev=\"$a\"\n"+
			"    done\n"+
			"    cp \"$d/prog.ll\" \"$out\"\n"+
			"fi\n"+
			"exit 0\n")
	mustWrite(t, filepath.Join(root, "Makefile"),
		"# probe Makefile: builds a compiler that never lets the program end.\n"+
			".PHONY: build\n"+
			"build:\n"+
			"\t@cp hang-program.sh kova\n"+
			"\t@chmod +x kova\n")
	repo := repoRoot(t)
	writeFixtureRuntime(t, root)
	copyFile(t, filepath.Join(repo, "tests", "run_integration.sh"),
		filepath.Join(root, "tests", "run_integration.sh"), 0o755)
	for rel, content := range caseFiles {
		mustWrite(t, filepath.Join(root, "tests", "integration", rel), content)
	}
	return root
}

// hangingProgramIR is the IR of a program that records its own pid -- and that of
// the shell `system(3)` runs for it -- and then sleeps forever, so the guard has
// to stop a whole tree rather than one process.
//
// shellPrefix is prepended to the shell command: a prefix that makes the child
// shell ignore SIGTERM also makes the `sleep` it execs ignore it. ignoreTerm
// makes the *program itself* ignore SIGTERM, by calling
// `signal(SIGTERM, SIG_IGN)` before it blocks in system(3). With ignoreTerm set,
// nothing in the step's tree reacts to a TERM at all, which is the case a guard
// that re-walks /proc before its KILL gets wrong.
func hangingProgramIR(t *testing.T, pidFile, shellPrefix string, ignoreTerm bool) string {
	t.Helper()
	cmd := fmt.Sprintf("%secho $PPID $$ > %s; exec sleep 600", shellPrefix, pidFile)
	// LLVM escapes: \0A is the newline that ends the shell command, \00 the
	// terminator, so the constant is len(cmd)+2 bytes.
	size := len(cmd) + 2
	ignore := ""
	if ignoreTerm {
		// 15 is SIGTERM and 1 is SIG_IGN.
		ignore = "  %ign.0 = call i8* @signal(i32 15, i8* inttoptr (i64 1 to i8*))\n"
	}
	return fmt.Sprintf(`@.cmd = private unnamed_addr constant [%[1]d x i8] c"%[2]s\0A\00"
declare i32 @system(i8*)
declare i8* @signal(i32, i8*)

define i32 @main() {
entry:
%[3]s  %%cptr.1 = getelementptr [%[1]d x i8], [%[1]d x i8]* @.cmd, i32 0, i32 0
  %%r.2 = call i32 @system(i8* %%cptr.1)
  ret i32 0
}
`, size, cmd, ignore)
}

// newHangingProgramProject builds a project whose compiled program never exits and
// that answers SIGTERM normally (the `sleep` it execs dies on TERM).
func newHangingProgramProject(t *testing.T, caseFiles map[string]string) string {
	t.Helper()
	return newFakeCompilerProgramProject(t, func(root string) string {
		return hangingProgramIR(t, filepath.Join(root, "prog.pids"), "", false)
	}, caseFiles)
}

// newTermIgnoringProgramProject is newHangingProgramProject with every process in
// the step's tree ignoring SIGTERM: the program installs SIG_IGN itself and the
// shell it spawns traps TERM, so the `sleep` inherits an ignored disposition.
func newTermIgnoringProgramProject(t *testing.T, caseFiles map[string]string) string {
	t.Helper()
	return newFakeCompilerProgramProject(t, func(root string) string {
		return hangingProgramIR(t, filepath.Join(root, "prog.pids"), "trap '' TERM; ", true)
	}, caseFiles)
}

// TestHarnessKillsHangingProgramInsteadOfLeakingIt pins the half of the per-test
// timeout that a process-group kill does not cover. The program step is the one
// step the harness runs from inside a command substitution (`actual=$(run_program
// 2>&1)`), and bash gives neither that step nor its wrapper a process group of
// its own there. A guard that killed the wrapper was therefore reported
// correctly -- "program timed out ... possible infinite loop" -- while the
// program kept spinning at 100% CPU behind it, which is worse than the external
// `timeout(1)` this guard replaced. The program records its pid (and its child's)
// so the test can check that both are really gone.
func TestHarnessKillsHangingProgramInsteadOfLeakingIt(t *testing.T) {
	requireTool(t, "bash", "make", "gcc", "cp")

	root := newHangingProgramProject(t, map[string]string{
		"loophole.kova":     "fn main() {\n}\n",
		"loophole.expected": "never\n",
	})

	// A 2s limit keeps the test quick; the outer bound is what fails if the
	// harness itself stops returning.
	out, err, stalled := runHarnessBounded(t, root, 60*time.Second, "KOVA_TEST_TIMEOUT=2")

	if stalled {
		t.Fatalf("harness did not finish: the per-test timeout did not fire; output:\n%s", out)
	}
	requireFailure(t, "harness with a program that never exits", err, out)
	if !strings.Contains(out, "FAIL: loophole (program timed out after 2s -- possible infinite loop)") {
		t.Errorf("harness did not report the runaway program as a timed-out step; output:\n%s", out)
	}
	if strings.Contains(out, "PASS:") {
		t.Errorf("harness passed a case whose program never returned; output:\n%s", out)
	}
	if !strings.Contains(out, "0 passed, 1 failed") {
		t.Errorf("harness did not report the runaway program as the run's only failure; output:\n%s", out)
	}

	// What was timed out has to be gone. A pid counts only while /proc still
	// shows the program or the sleep it started, so a recycled pid cannot make
	// this flaky; a host without /proc simply skips the check.
	pidData, err := os.ReadFile(filepath.Join(root, "prog.pids"))
	if err != nil {
		t.Fatalf("the hanging program never recorded its pid: %v", err)
	}
	pids := strings.Fields(string(pidData))
	if len(pids) != 2 {
		t.Fatalf("expected the program and its sleep to record a pid, got %q", pidData)
	}
	for _, pid := range pids {
		cmdline, err := os.ReadFile(filepath.Join("/proc", pid, "cmdline"))
		if err != nil {
			continue // not running any more -- what the guard has to ensure
		}
		text := string(cmdline)
		if strings.Contains(text, "sleep") || strings.Contains(text, "exe") {
			t.Errorf("the timed-out program tree (pid %s, cmdline %q) outlived its timeout; output:\n%s",
				pid, text, out)
		}
	}
}

// TestHarnessKillsTermIgnoringProgramStepInsteadOfLeakingIt pins the KILL phase of
// the per-test timeout. The guard has to signal the step's whole *tree*, and it
// used to re-walk /proc between its TERM and its KILL. That is not equivalent:
// bash runs a step's `case` compound through an intermediate subshell, that
// subshell does not ignore TERM, so the TERM phase killed it and reparented the
// real step to init -- where a fresh sweep, rooted at the now-dead wrapper, could
// no longer name it. A program that ignores SIGTERM therefore outlived the guard
// entirely (measured: the harness reported `program timed out` while the program
// and the `sleep` it started kept running with ppid 1), which is the leak the
// guard's own comments and the README claim cannot happen. The fix is to freeze
// the descendant set before the first signal and signal that same list in both
// phases.
//
// This is the program-side, SIGTERM-ignoring counterpart of
// TestHarnessKillsHangingProgramInsteadOfLeakingIt, which exercises a program that
// does answer TERM: that test passed even while this leak existed, because TERM
// alone reached every process in the tree.
func TestHarnessKillsTermIgnoringProgramStepInsteadOfLeakingIt(t *testing.T) {
	requireTool(t, "bash", "make", "gcc", "cp")

	root := newTermIgnoringProgramProject(t, map[string]string{
		"stubborn.kova":     "fn main() {\n}\n",
		"stubborn.expected": "never\n",
	})

	// A 2s limit keeps the test quick; the outer bound is what fails if the
	// harness itself stops returning.
	out, err, stalled := runHarnessBounded(t, root, 60*time.Second, "KOVA_TEST_TIMEOUT=2")

	if stalled {
		t.Fatalf("harness did not finish: the per-test timeout did not fire; output:\n%s", out)
	}
	requireFailure(t, "harness with a program that ignores SIGTERM", err, out)
	if !strings.Contains(out, "FAIL: stubborn (program timed out after 2s -- possible infinite loop)") {
		t.Errorf("harness did not report the runaway program as a timed-out step; output:\n%s", out)
	}
	if strings.Contains(out, "PASS:") {
		t.Errorf("harness passed a case whose program never returned; output:\n%s", out)
	}

	// What was timed out has to be gone -- including the process that ignores
	// TERM. A pid counts only while /proc still shows the program or the sleep it
	// started, so a recycled pid cannot make this flaky; a host without /proc
	// simply skips the check.
	pidData, err := os.ReadFile(filepath.Join(root, "prog.pids"))
	if err != nil {
		t.Fatalf("the hanging program never recorded its pid: %v", err)
	}
	pids := strings.Fields(string(pidData))
	if len(pids) != 2 {
		t.Fatalf("expected the program and its sleep to record a pid, got %q", pidData)
	}
	for _, pid := range pids {
		cmdline, err := os.ReadFile(filepath.Join("/proc", pid, "cmdline"))
		if err != nil {
			continue // not running any more -- what the guard has to ensure
		}
		text := string(cmdline)
		if strings.Contains(text, "sleep") || strings.Contains(text, "exe") {
			t.Errorf("the timed-out program tree (pid %s, cmdline %q) outlived its timeout; output:\n%s",
				pid, text, out)
		}
	}
}

func runIn(t *testing.T, dir string, env []string, name string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	t.Logf("%s %s (err=%v):\n%s", name, strings.Join(args, " "), err, out)
	return string(out), err
}

// requireFailure asserts the command failed with a non-zero exit status.
func requireFailure(t *testing.T, what string, err error, out string) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: expected a non-zero exit status, got success; output:\n%s", what, out)
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("%s: command did not run to completion: %v", what, err)
	}
	if exit.ExitCode() == 0 {
		t.Fatalf("%s: expected a non-zero exit status, got 0", what)
	}
}

// ---------------------------------------------------------------------------
// tests
// ---------------------------------------------------------------------------

// TestHarnessAbortsWhenCompilerBuildFails is the regression test for the
// false-success path: a failing `make build` must abort the run loudly instead
// of silently testing a stale ./kova.
func TestHarnessAbortsWhenCompilerBuildFails(t *testing.T) {
	requireTool(t, "bash", "make")

	root := newFakeProject(t, "# probe Makefile whose build target always fails.\n"+
		".PHONY: build\n"+
		"build:\n"+
		"\t@echo 'probe: the compiler sources are broken' >&2\n"+
		"\t@exit 1\n")
	writeStaleBinary(t, root)

	out, err := runHarness(t, root, "probe")

	requireFailure(t, "harness with a failing build", err, out)
	if !strings.Contains(out, refuseMsg) {
		t.Errorf("harness aborted but did not say it refused to run tests; output:\n%s", out)
	}
	if !strings.Contains(out, "the compiler sources are broken") {
		t.Errorf("harness hid the build failure output; output:\n%s", out)
	}
	if strings.Contains(out, successMsg) {
		t.Errorf("harness reported success even though the compiler did not build; output:\n%s", out)
	}
	if strings.Contains(out, staleRanMarker) {
		t.Errorf("harness executed the stale ./kova binary; output:\n%s", out)
	}
}

// TestHarnessAbortsOnStaleBinary covers the second half of the guard: a build
// that "succeeds" without refreshing ./kova still must not be trusted, or the
// results would describe the wrong compiler.
func TestHarnessAbortsOnStaleBinary(t *testing.T) {
	requireTool(t, "bash", "make")

	root := newFakeProject(t, "# probe Makefile whose build target succeeds without producing a binary.\n"+
		".PHONY: build\n"+
		"build:\n"+
		"\t@true\n")
	writeStaleBinary(t, root)

	out, err := runHarness(t, root, "probe")

	requireFailure(t, "harness with a stale binary", err, out)
	if !strings.Contains(out, "stale") {
		t.Errorf("harness aborted without explaining that ./kova is stale; output:\n%s", out)
	}
	if strings.Contains(out, successMsg) {
		t.Errorf("harness reported success while using a stale binary; output:\n%s", out)
	}
	if strings.Contains(out, staleRanMarker) {
		t.Errorf("harness executed the stale ./kova binary; output:\n%s", out)
	}
}

// TestHarnessBuildsAndRunsFromExtractedCopy reproduces the packaging scenario:
// a copy of the project unpacked into a directory whose *ancestor* contains a
// broken .git (exactly the situation when extracting under /tmp, where an empty
// /tmp/.git exists). A plain `go build` aborts there with "error obtaining VCS
// status"; `make build` and the harness must work anyway.
func TestHarnessBuildsAndRunsFromExtractedCopy(t *testing.T) {
	requireTool(t, "bash", "make", "go", "gcc", "llc-19")
	if testing.Short() {
		t.Skip("extracted-copy build test skipped in -short mode")
	}

	root := t.TempDir()
	// Create the broken ancestor .git explicitly so the test does not depend on
	// the ambient machine having /tmp/.git.
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatalf("mkdir broken .git: %v", err)
	}
	proj := filepath.Join(root, "proj")
	src := repoRoot(t)
	for _, entry := range []string{"Makefile", "go.mod", "cmd", "pkg", "runtime", "std", "tests"} {
		copyTree(t, filepath.Join(src, entry), filepath.Join(proj, entry))
	}

	// Control: with VCS stamping left on, the very same build must fail. This
	// proves the sandbox really reproduces the situation the fix exists for
	// (otherwise the test could pass for the wrong reason).
	controlOut, controlErr := runIn(t, proj, cleanEnv("GOFLAGS="), "go", "build", "-o", "kova.control", "./cmd/kova")
	if controlErr == nil {
		t.Fatalf("control: plain `go build` unexpectedly succeeded, so the broken-.git sandbox is not reproducing the bug; output:\n%s", controlOut)
	}
	if !strings.Contains(controlOut, "VCS status") {
		t.Logf("note: control build failed with an unexpected message:\n%s", controlOut)
	}

	// The Makefile's default flags must make `make build` succeed regardless.
	if out, err := runIn(t, proj, cleanEnv(), "make", "build"); err != nil {
		t.Fatalf("`make build` failed in an extracted copy (VCS stamping not disabled?): %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(proj, "kova")); err != nil {
		t.Fatalf("`make build` did not produce ./kova: %v", err)
	}

	// And the harness must run a real case against the freshly built binary.
	out, err := runHarness(t, proj, "e2e_io_eof")
	requireSuccess(t, "harness in an extracted copy", err, out)
	if !strings.Contains(out, "PASS: e2e_io_eof") || !strings.Contains(out, successMsg) {
		t.Fatalf("harness did not report the case as passing in the extracted copy; output:\n%s", out)
	}
}

// newRunnableFakeProject is like newFakeProject but complete enough for the
// harness to get *past* the build guards: its `make build` writes a fresh
// executable ./kova on every invocation, and the real C runtime is present. Use
// it to exercise the case-selection guards that run after the build.
func newRunnableFakeProject(t *testing.T, caseFiles map[string]string) string {
	t.Helper()
	root := t.TempDir()
	mustWrite(t, filepath.Join(root, "Makefile"),
		"# probe Makefile: writes a fresh (fake) ./kova on every build.\n"+
			".PHONY: build\n"+
			"build:\n"+
			"\t@printf '#!/bin/sh\\nexit 0\\n' > kova\n"+
			"\t@chmod +x kova\n")
	mustWrite(t, filepath.Join(root, "hang-compiler.sh"),
		"#!/bin/sh\n"+
			"# A compiler that never returns and refuses SIGTERM. It records its\n"+
			"# pid so the test can verify that the guard really killed it.\n"+
			"d=$(CDPATH= cd -- \"$(dirname -- \"$0\")\" && pwd)\n"+
			"echo $$ >> \"$d/hang.pids\"\n"+
			"trap '' TERM\n"+
			"exec sleep 600\n")
	repo := repoRoot(t)
	writeFixtureRuntime(t, root)
	copyFile(t, filepath.Join(repo, "tests", "run_integration.sh"),
		filepath.Join(root, "tests", "run_integration.sh"), 0o755)
	for rel, content := range caseFiles {
		mustWrite(t, filepath.Join(root, "tests", "integration", rel), content)
	}
	return root
}

func TestHarnessRejectsUnknownCaseName(t *testing.T) {
	requireTool(t, "bash", "make", "gcc")

	root := newRunnableFakeProject(t, map[string]string{
		"probe.kova":     "fn main() {\n}\n",
		"probe.expected": "probe\n",
	})

	out, err := runHarness(t, root, "no_such_case")

	requireFailure(t, "harness with an unknown case name", err, out)
	if !strings.Contains(out, "no such test case") {
		t.Errorf("harness did not report the unknown case name; output:\n%s", out)
	}
	if strings.Contains(out, successMsg) {
		t.Errorf("harness reported success for a case that does not exist; output:\n%s", out)
	}
}

func TestHarnessRefusesSuccessWhenNothingRan(t *testing.T) {
	requireTool(t, "bash", "make", "gcc")

	// A case with no .expected file is skipped, so the whole run executes
	// nothing. That must not be reported as "All tests passed!".
	root := newRunnableFakeProject(t, map[string]string{
		"probe.kova": "fn main() {\n}\n",
	})

	out, err := runHarness(t, root, "")

	requireFailure(t, "harness that executed no test", err, out)
	if !strings.Contains(out, "no tests were run") {
		t.Errorf("harness did not explain that no test was executed; output:\n%s", out)
	}
	if strings.Contains(out, successMsg) {
		t.Errorf("harness reported success although no test ran; output:\n%s", out)
	}
}

func requireSuccess(t *testing.T, what string, err error, out string) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: expected success, got %v; output:\n%s", what, err, out)
	}
}

// TestHarnessFailsHangingCompilerInsteadOfStalling is the regression test for
// the per-invocation timeout: a compiler that never returns must fail its own
// case with an explicit hang message instead of stalling the whole run with no
// output. Before the guard, the harness invoked `./kova check` directly, so one
// hang wedged CI — exactly the situation the import-cycle fixtures
// (test_import_cycle_*) were written to catch on the pre-fix module loader.
//
// Two cases are checked, because the distinction matters: the positive case
// must fail because the compiler never produced a verdict, and the *negative*
// case must fail too, rather than count the killed compiler's (partial) output
// as the diagnostic it expected.
//
// The test also pins the two properties the guard itself has to keep now that it
// is implemented in bash instead of by spawning `timeout(1)` per step: what it
// timed out must be dead afterwards (the probe compiler ignores SIGTERM, so this
// only holds if the guard escalates to SIGKILL on the whole process group), and it
// must not call an external `timeout` at all -- that wrapper, not the compiler,
// is what used to dominate the suite's wall-clock time.
func TestHarnessFailsHangingCompilerInsteadOfStalling(t *testing.T) {
	requireTool(t, "bash", "make", "gcc")

	// A `timeout` that fails loudly and leaves a trace, early on PATH: the guard
	// must never call it, because an external `timeout` per wrapped step is exactly
	// the ~110 ms per-invocation overhead the shell-native guard removes.
	sabotage := t.TempDir()
	timeoutMarker := filepath.Join(sabotage, "timeout-was-called")
	mustWrite(t, filepath.Join(sabotage, "timeout"),
		"#!/bin/sh\n"+
			"echo \"$*\" >> "+timeoutMarker+"\n"+
			"exit 7\n")
	if err := os.Chmod(filepath.Join(sabotage, "timeout"), 0o755); err != nil {
		t.Fatalf("chmod sabotaged timeout: %v", err)
	}

	root := newHangingCompilerProject(t, map[string]string{
		"hang.kova":        "fn main() {\n}\n",
		"hang.expected":    "hang\n",
		"hangneg.kova":     "fn main() {\n}\n",
		"hangneg.expected": "error: undefined name nope\n",
	})

	// A 2s limit keeps the test quick; the outer 60s bound is what fails if the
	// harness itself stops returning.
	out, err, stalled := runHarnessBounded(t, root, 60*time.Second,
		"KOVA_TEST_TIMEOUT=2", "PATH="+sabotage+string(os.PathListSeparator)+os.Getenv("PATH"))

	if stalled {
		t.Fatalf("harness did not finish: the per-test timeout did not fire; output:\n%s", out)
	}
	requireFailure(t, "harness with a hanging compiler", err, out)
	if !strings.Contains(out, hangMsg) || !strings.Contains(out, "possible hang") {
		t.Errorf("harness did not report the hang as a timed-out step; output:\n%s", out)
	}
	if !strings.Contains(out, "FAIL: hang (type-check "+hangMsg) {
		t.Errorf("harness did not name the positive case and the step that hung; output:\n%s", out)
	}
	if !strings.Contains(out, "FAIL: hangneg (negative: compiler "+hangMsg) {
		t.Errorf("harness did not fail the negative case whose compiler hung; output:\n%s", out)
	}
	if strings.Contains(out, "PASS:") {
		t.Errorf("harness passed a case whose compiler never returned; output:\n%s", out)
	}
	if strings.Contains(out, successMsg) {
		t.Errorf("harness reported success although the compiler hung; output:\n%s", out)
	}

	// The guard must not shell out to an external `timeout`.
	if data, err := os.ReadFile(timeoutMarker); err == nil {
		t.Errorf("harness called an external timeout(1) (args %q); output:\n%s", strings.TrimSpace(string(data)), out)
	}

	// ...and what it timed out must really be gone. A pid counts only while /proc
	// still shows the sleeping compiler, so a recycled pid cannot make this flaky;
	// a host without /proc simply skips the check.
	pids, err := os.ReadFile(filepath.Join(root, "hang.pids"))
	if err != nil {
		t.Fatalf("the hanging compiler never recorded its pid: %v", err)
	}
	for _, pid := range strings.Fields(string(pids)) {
		cmdline, err := os.ReadFile(filepath.Join("/proc", pid, "cmdline"))
		if err != nil {
			continue // not running any more -- what the guard has to ensure
		}
		if strings.Contains(string(cmdline), "sleep") {
			t.Errorf("the hanging compiler (pid %s) outlived its timeout; output:\n%s", pid, out)
		}
	}
}

// TestHarnessRejectsInvalidTimeoutValue covers the guard on the guard: a typo in
// KOVA_TEST_TIMEOUT must abort the run (exit 2, "cannot be trusted") instead of
// silently disabling the per-test timeouts.
func TestHarnessRejectsInvalidTimeoutValue(t *testing.T) {
	requireTool(t, "bash", "make")

	root := newRunnableFakeProject(t, map[string]string{
		"probe.kova":     "fn main() {\n}\n",
		"probe.expected": "probe\n",
	})

	out, err, stalled := runHarnessBounded(t, root, 60*time.Second, "KOVA_TEST_TIMEOUT=soon")

	if stalled {
		t.Fatalf("harness did not finish for an invalid timeout value; output:\n%s", out)
	}
	requireFailure(t, "harness with an invalid timeout value", err, out)
	if !strings.Contains(out, "KOVA_TEST_TIMEOUT") {
		t.Errorf("harness did not explain which setting is invalid; output:\n%s", out)
	}
	if strings.Contains(out, successMsg) {
		t.Errorf("harness reported success although the timeout value was invalid; output:\n%s", out)
	}
}
