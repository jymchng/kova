// Self-front parity: the Kova front end reading its own sources.
//
// The corpus tests cover tests/integration and tests/acceptance, but the
// compiler itself is Kova too, and nothing pinned that it could be read by the
// front end it builds. Measured at adbf3f2, `MODE both` over every
// compiler/*.kova file is byte-identical to stage-0's frontdump (740174 lines
// each side) - so this test only records a fact that was already true, and
// fails the moment a parser change makes the compiler unreadable to itself.
//
// Both sides are built from this tree: the reference is the ./cmd/frontdump
// binary and the subject is compiler/main.kova built with the CLI under test.
// One process renders all the sources in each case, and the comparison is per
// block, so a failure names the file and the line inside its block rather than
// only "outputs differ".
package harness

import (
	"bytes"
	"errors"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// selfFrontMinSources is the floor on compiler sources compared. The compiler
// is more than one file, so a sweep that found fewer than this has lost the
// tree it is meant to cover rather than measuring a smaller one.
const selfFrontMinSources = 10

// TestFrontendParitySelfFront dumps every compiler/*.kova file in `MODE both`
// through frontdump and through the Kova driver and requires the blocks to be
// byte-identical, file by file.
func TestFrontendParitySelfFront(t *testing.T) {
	requireTool(t, "go", "gcc", "llc-19")
	if testing.Short() {
		t.Skip("self-front parity builds the CLI and the driver; skipped in -short mode")
	}
	root := repoRoot(t)

	sources, err := filepath.Glob(filepath.Join(root, "compiler", "*.kova"))
	if err != nil {
		t.Fatalf("glob compiler sources: %v", err)
	}
	sort.Strings(sources)
	if len(sources) < selfFrontMinSources {
		t.Fatalf("found %d compiler sources, below the floor of %d: the sweep would pass over almost nothing",
			len(sources), selfFrontMinSources)
	}

	// The reference side, built from this tree rather than taken in-process, so
	// the two commands compared are the ones a reader would run by hand.
	ref := filepath.Join(t.TempDir(), "frontdump")
	if out, err := runIn(t, root, cleanEnv("GOFLAGS=-buildvcs=false"), "go", "build", "-o", ref, "./cmd/frontdump"); err != nil {
		t.Fatalf("go build ./cmd/frontdump: %v\n%s", err, out)
	}
	driver := frontendDriver(t)

	wantOut, wantStderr, err := runSelfFront(t, ref, root, sources)
	if err != nil {
		t.Fatalf("frontdump cannot render the compiler sources: %v\nstderr:\n%s", err, wantStderr)
	}
	gotOut, gotStderr, err := runSelfFront(t, driver, root, sources)
	if err != nil {
		claimed := countFileBlocks(t, gotOut)
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && signalOf(exitErr) == "" && exitErr.ExitCode() == 2 {
			stopped := "<none: every source printed a block>"
			if claimed < len(sources) {
				stopped = relTo(root, sources[claimed])
			}
			t.Fatalf("the driver refused %s: the Kova front end has to read its own sources\nstderr:\n%s",
				stopped, gotStderr)
		}
		t.Fatalf("the driver failed over %d compiler sources: %v\nstderr:\n%s", len(sources), err, gotStderr)
	}

	wantBlocks := splitParityBlocks(t, wantOut)
	gotBlocks := splitParityBlocks(t, gotOut)
	if len(wantBlocks) != len(sources) || len(gotBlocks) != len(sources) {
		t.Fatalf("frontdump printed %d blocks and the driver %d for %d sources; the sweep would compare the wrong file",
			len(wantBlocks), len(gotBlocks), len(sources))
	}
	for i, abs := range sources {
		rel := relTo(root, abs)
		header := "@@FILE " + abs
		if wantBlocks[i][0] != header {
			t.Fatalf("reference block %d belongs to %q, not to %s", i, wantBlocks[i][0], rel)
		}
		if gotBlocks[i][0] != header {
			t.Fatalf("driver block %d belongs to %q, not to %s: the two streams disagree on order",
				i, gotBlocks[i][0], rel)
		}
		if linesEqual(wantBlocks[i], gotBlocks[i]) {
			continue
		}
		// Names the file, the line in its block and the construct; always fails.
		compareParity(t, wantBlocks[i], gotBlocks[i], 1)
	}
	t.Logf("self-front MODE both: %d compiler sources byte-identical to stage-0", len(sources))
}

// runSelfFront feeds `MODE both` and one path per line to bin, which is either
// the frontdump reference or the Kova driver. KOVA_STD points at this tree for
// the driver and is ignored by the reference.
func runSelfFront(t *testing.T, bin, root string, paths []string) (string, string, error) {
	t.Helper()
	cmd := exec.Command(bin)
	cmd.Dir = t.TempDir()
	cmd.Env = cleanEnv("KOVA_STD=" + filepath.Join(root, "std"))
	cmd.Stdin = strings.NewReader("MODE both\n" + strings.Join(paths, "\n") + "\n")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}
