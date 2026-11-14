// Black-box guard for an *environment* fault that used to read as a result.
//
// Every measurement recipe in this project that compares two standard-library
// trees sets `KOVA_STD`. The search ignored a value it could not find and fell
// through to the next candidate, so a recipe that named a path which did not
// exist compiled against the repository's own `std/` instead - with rc=0 and
// byte-identical output to a run that really selected that tree. Measured at
// 8ca90e6 with a compiler built from the tree,
//
//	KOVA_STD=/nonexistent/xyz ./kova run tests/integration/test_gc_vec_pop_transfer.kova
//	popped-value
//	12
//	true                              # rc=0, exactly as the real std tree
//
// so a loop written `for t in std "$TMPDIR/std_x_at_HEAD"; do KOVA_STD=$PWD/$t ...`
// prefixed every absolute path with $PWD, found nothing at those paths, fell
// back four times, and would have "confirmed" four columns of a table without
// reverting a single file.
//
// The unit tests in cmd/kova pin the decision (checkStdEnv). This pins the
// observable behaviour of the built binary, which is what a recipe actually
// invokes: a bogus override must fail *loudly and before compilation*, and the
// two controls - unset, and a valid explicit tree - must still run the same
// program and print the same three lines, so "refuse everything" cannot pass.
//
// It is the same shape as fixture_scratch_dir_test.go's rule that an unwritable
// scratch base is an environment failure rather than a content diff: an
// environment fault must never be reported as a measurement.
package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// stdTreeFixture is the fixture the reported repro used: its output depends on
// the standard library (Vec[String], String, println), so a run that printed
// those three lines really did compile against *some* std tree.
const stdTreeFixture = "tests/integration/test_gc_vec_pop_transfer.kova"

// stdTreeOutput is that fixture's expected stdout, read from the repository
// rather than remembered: the point of the control runs is "the same lines",
// and a hardcoded copy would silently stop meaning that.
func stdTreeOutput(t *testing.T) string {
	t.Helper()
	expected := strings.TrimSuffix(filepath.Join(repoRoot(t), stdTreeFixture), ".kova") + ".expected"
	body, err := os.ReadFile(expected)
	if err != nil {
		t.Fatalf("read the fixture's expectation: %v", err)
	}
	return string(body)
}

// TestBogusKovaStdBuildIsRefused is the guard: the override names a path that
// holds no std sources, so the compiler must exit non-zero, name the variable
// and the path, and produce no program output. Before the fix it compiled,
// linked, printed the fixture's lines and exited 0.
func TestBogusKovaStdBuildIsRefused(t *testing.T) {
	requireTool(t, "go", "gcc", "llc-19")
	if testing.Short() {
		t.Skip("CLI build test skipped in -short mode")
	}

	root := repoRoot(t)
	bin := filepath.Join(t.TempDir(), "kova")
	buildCLI(t, bin, true)

	bogus := filepath.Join(t.TempDir(), "nonexistent", "xyz")
	// Keep the build-time root in play: the fallback that made this silent was
	// exactly the `<build-root>/std` candidate, so a test without it would not
	// be reproducing the reported shape.
	out, err := runIn(t, root, cleanEnv("KOVA_STD="+bogus), bin, "run", stdTreeFixture)

	if err == nil {
		t.Fatalf("KOVA_STD=%s was accepted: the compiler fell back to another candidate and reported a result measured against a tree the caller never named. Output:\n%s", bogus, out)
	}
	for _, want := range []string{"E-CLI-007", "KOVA_STD", bogus} {
		if !strings.Contains(out, want) {
			t.Errorf("the refusal does not name %q; output:\n%s", want, out)
		}
	}
	// No part of the program's output may appear: a diagnostic on stderr plus
	// the program's own lines on stdout would mean it compiled anyway. The
	// marker is the fixture's first printed line, which can only come from
	// running it (the numeric lines are too short to search for without
	// matching digits in a temporary path).
	if strings.Contains(out, "popped-value") {
		t.Errorf("the refused run still printed the program's output; output:\n%s", out)
	}
}

// TestUnsetKovaStdBuildRuns is the control the guard needs: with no override
// the same program still builds and prints the same lines, so the refusal above
// is caused by the bogus path and not by the test's environment.
func TestUnsetKovaStdBuildRuns(t *testing.T) {
	requireTool(t, "go", "gcc", "llc-19")
	if testing.Short() {
		t.Skip("CLI build test skipped in -short mode")
	}

	root := repoRoot(t)
	bin := filepath.Join(t.TempDir(), "kova")
	buildCLI(t, bin, true)

	want := stdTreeOutput(t)
	// `KOVA_STD=` (empty) is how every other harness test spells "no
	// override"; it must keep meaning exactly that.
	if out, err := runIn(t, root, noStdEnv(), bin, "run", stdTreeFixture); err != nil {
		t.Fatalf("the default std search no longer runs a std-dependent program: %v\n%s", err, out)
	} else if out != want {
		t.Errorf("default run printed %q, want the fixture's expectation %q", out, want)
	}
}

// TestValidExplicitStdTreeBuildRuns is the other control, and the one that
// keeps the check honest: a copied std/ tree under a name that is not "std" -
// the shape `cp -r std "$TMPDIR/std_gc_at_HEAD"` produces, and the only shape
// a two-column measurement can use - must still be accepted and used.
func TestValidExplicitStdTreeBuildRuns(t *testing.T) {
	requireTool(t, "go", "gcc", "llc-19")
	if testing.Short() {
		t.Skip("CLI build test skipped in -short mode")
	}

	root := repoRoot(t)
	bin := filepath.Join(t.TempDir(), "kova")
	buildCLI(t, bin, true)

	// A real copy of std/, because the run compiles the runtime sources out of
	// the tree it selects.
	copied := filepath.Join(t.TempDir(), "std_gc_at_HEAD")
	copyTree(t, filepath.Join(root, "std"), copied)

	want := stdTreeOutput(t)
	if out, err := runIn(t, root, cleanEnv("KOVA_STD="+copied), bin, "run", stdTreeFixture); err != nil {
		t.Fatalf("a valid explicit std tree (%s) was refused or failed to run: %v\n%s", copied, err, out)
	} else if out != want {
		t.Errorf("run against %s printed %q, want the fixture's expectation %q", copied, out, want)
	}
}
