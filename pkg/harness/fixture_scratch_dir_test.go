package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A fixture that touches the filesystem names its files relative to the current
// directory, because the integration harness runs the compiled program *inside*
// the case's private scratch directory (tests/run_integration.sh, "Where a
// program may write").
//
// The rule exists because the alternative is a suite whose verdict depends on
// the machine. Nine fixtures used to write under /tmp; on this project's CI host
// /tmp is a normal filesystem and they passed, but on a host whose /tmp is a
// full or read-only tmpfs they wrote nothing, read back nothing, and reported
// nine content diffs - which reads exactly like a compiler regression and cost a
// close-out report's worth of misleading evidence before the cause was found.
//
// Two guards, in the same spirit as the borrow-check residue guard: fixtures may
// not reintroduce an absolute writable path, and the harness must keep providing
// the base and the working directory the relative paths depend on.

// fixtureAbsolutePathMarkers are the spellings a fixture would use to name an
// absolute writable location. Only a *quoted* path counts: the prose in these
// fixtures legitimately mentions /tmp while explaining why they no longer use
// it, and a guard that cannot tell a sentence from a string literal makes the
// explanation impossible to write.
var fixtureAbsolutePathMarkers = []string{
	`"/tmp`,
	`"/var/tmp`,
	`"/dev/shm`,
}

// TestIntegrationFixturesDoNotHardcodeAnAbsoluteWritablePath fails when a
// fixture names /tmp (or another machine-specific writable directory) instead of
// a path relative to its working directory.
func TestIntegrationFixturesDoNotHardcodeAnAbsoluteWritablePath(t *testing.T) {
	root := repoRoot(t)
	scanned := 0
	for _, dir := range []string{"tests/integration", "tests/acceptance"} {
		base := filepath.Join(root, dir)
		err := filepath.WalkDir(base, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(path, ".kova") {
				return nil
			}
			body, readErr := os.ReadFile(path)
			if readErr != nil {
				return readErr
			}
			scanned++
			rel, _ := filepath.Rel(root, path)
			for i, line := range strings.Split(string(body), "\n") {
				for _, marker := range fixtureAbsolutePathMarkers {
					if !strings.Contains(line, marker) {
						continue
					}
					t.Errorf("%s:%d names an absolute writable path (%s):\n  %s\n\n"+
						"The harness runs this program inside a private scratch directory, so write "+
						"\"note.txt\", not \"/tmp/note.txt\" - otherwise the case fails on any host "+
						"whose /tmp is full or read-only, which is an environment fault reported as a "+
						"compiler regression (tests/run_integration.sh, \"Where a program may write\").",
						filepath.ToSlash(rel), i+1, strings.TrimSpace(marker), strings.TrimSpace(line))
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", dir, err)
		}
	}
	if scanned < 600 {
		t.Fatalf("only %d fixtures were scanned; the walk is not reaching tests/", scanned)
	}
}

// TestHarnessProvidesAWritableScratchDirectory is the other half: the fixtures'
// relative paths are only correct while the harness runs them in the scratch
// directory and creates it under a base the caller can redirect. A guard on the
// fixtures alone would be satisfied by deleting both behaviours and rewriting
// the fixtures back to absolute paths.
func TestHarnessProvidesAWritableScratchDirectory(t *testing.T) {
	root := repoRoot(t)
	path := filepath.Join(root, "tests", "run_integration.sh")
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read tests/run_integration.sh: %v", err)
	}
	text := string(body)
	required := map[string]string{
		`KOVA_TEST_TMPDIR`:       "the variable that redirects the scratch base",
		`SCRATCH_BASE`:           "the resolved base every case directory is created under",
		`PROGRAM_CWD`:            "the case's scratch directory the program runs in",
		`run_program_in_scratch`: "the cd+exec wrapper that makes the program's working directory the case's",
		`scratch_base_failure`:   "the environment failure reported when the base cannot be written",
	}
	for needle, why := range required {
		if !strings.Contains(text, needle) {
			t.Errorf("tests/run_integration.sh never mentions %s (%s).\n"+
				"The integration fixtures write relative paths; that is only sound while the harness "+
				"creates a per-case scratch directory under a redirectable base and runs the program "+
				"inside it.", needle, why)
		}
	}
	// An unwritable base must be an environment failure (exit 2), not a test
	// failure: the run cannot be trusted, so it must not report pass or fail.
	if !strings.Contains(text, "export TMPDIR=\"$SCRATCH_BASE\"") {
		t.Errorf("tests/run_integration.sh does not export TMPDIR as the scratch base, so the " +
			"compiler's temporary IR, llc's object files and gcc's intermediates would still go to " +
			"the machine's default temporary directory.")
	}
	if !strings.Contains(text, "exit 2") {
		t.Errorf("tests/run_integration.sh never exits with status 2, the documented " +
			"'the run could not be trusted' status an unusable scratch base must report.")
	}
}
