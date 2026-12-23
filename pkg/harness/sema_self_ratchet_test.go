// Self-sema ratchet: how close the Kova analyzer is to checking its own tree.
//
// The self-hosting milestone is "the Kova analyzer checks its own source
// tree", and every card advances past one refusal - but the distance was only
// ever in a report. This test measures it: it runs the driver in `MODE sema`
// over every compiler/*.kova source, one process per file (a refusal ends the
// process, so a single batch could only report the first one), counts the files
// that complete with a block, and holds that count to a floor.
//
// Two properties, because a count alone hides the worse failure:
//
//   - a file that completes must agree with stage-0.  A file that now diverges
//     (stage-0 reports something the analyzer misses, or reports it
//     differently) fails the test by name, not just a refusal count;
//   - the count may not fall below the floor, and when it does the failure
//     names the first non-completing file and its refusal reason, so the next
//     card is obvious.
//
// The floor is a ratchet: raise it when a card makes a file complete, never
// lower it (a lower floor is a regression, which is what it exists to catch).
package harness

import (
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/kova/kova-compiler/pkg/semadump"
)

// semaSelfMinCompleted is the floor on compiler sources that complete a
// `MODE sema` run.  Measured 2026-12-23 at 96be078: 2 of 15 complete in 25.6s,
// and the first refusal is compiler/ast_selftest.kova at "a struct literal for
// a module-qualified type".  Raise it when a card makes another file complete;
// never lower it - a lower floor is the regression this ratchet exists to
// catch.
const semaSelfMinCompleted = 2

// semaSelfBudget is the wall-clock guard for this sweep. The shared
// semaParityBudget constant this used to read was replaced by a per-corpus
// computation for the fixture sweep; the self-sema sweep has a different size,
// so it keeps its own ceiling rather than borrowing one measured elsewhere.
const semaSelfBudget = 10 * time.Minute

// TestSemaParitySelfRatchet measures the self-sema distance and fails on a
// regression or a divergence.
func TestSemaParitySelfRatchet(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)
	sources, err := filepath.Glob(filepath.Join(root, "compiler", "*.kova"))
	if err != nil {
		t.Fatalf("glob compiler sources: %v", err)
	}
	sort.Strings(sources)
	if len(sources) < selfFrontMinSources {
		t.Fatalf("found %d compiler sources, below the floor of %d",
			len(sources), selfFrontMinSources)
	}
	started := time.Now()

	completed := 0
	firstRefusal := ""
	refused := 0
	for _, path := range sources {
		rel := relTo(root, path)
		want, err := semadump.Block(path)
		if err != nil {
			t.Fatalf("stage-0 cannot analyze %s: %v", rel, err)
		}
		drive := runSemaDriver(root, driver, path)
		if drive.err != nil {
			refused++
			if firstRefusal == "" {
				firstRefusal = rel + ": " + firstLine(drive.stderr)
			}
			continue
		}
		wantBody, ok := semaDiagBody(want, path)
		if !ok {
			t.Fatalf("stage-0's block for %s is not well formed:\n%s", rel, want)
		}
		gotBody, ok := semaDiagBody(drive.stdout, path)
		if !ok {
			t.Fatalf("the driver exited 0 without a well-formed block for %s:\n%s", rel, drive.stdout)
		}
		if !semaLinesEqual(wantBody, gotBody) {
			failSemaDivergence(t, rel, wantBody, gotBody)
		}
		completed++
	}

	elapsed := time.Since(started)
	t.Logf("self-sema: %d of %d compiler sources complete (%d refused), %.1fs",
		completed, len(sources), refused, elapsed.Seconds())
	if elapsed > semaSelfBudget {
		t.Fatalf("the self-sema sweep took %s, over the %s budget",
			elapsed, semaSelfBudget)
	}
	if completed < semaSelfMinCompleted {
		t.Fatalf("only %d of %d compiler sources complete a MODE sema run, below the floor of %d; the first refusal is %s",
			completed, len(sources), semaSelfMinCompleted, firstRefusal)
	}
	if completed < len(sources) {
		t.Logf("the first refusal is %s", firstRefusal)
	}
}

// firstLine is the first line of a driver's stderr, or a marker when it is
// empty - the refusal message is what names the construct.
func firstLine(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) != "" {
			return strings.TrimSpace(line)
		}
	}
	return "<empty stderr>"
}
