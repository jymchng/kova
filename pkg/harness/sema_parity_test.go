// Sema parity: stage-0's semantic analysis against the Kova-written analyzer.
//
// compiler/PARITY-SEMA.md fixes the contract (the analyzer must print the same
// diagnostic code, span and message text as stage-0, in the same order, so
// parity is a byte diff of the @DIAG body) and pkg/semadump is the reference
// side - the same library cmd/semadump wraps, so the probe and this test measure
// one implementation. This file is the test that contract exists for: it runs
// pkg/semadump.Block over *every* .kova fixture in tests/integration and
// tests/acceptance, runs the Kova driver in `MODE sema` over the same path, and
// compares the two bodies byte for byte.
//
// Both sides are built inside the test from the tree (frontendDriver builds
// cmd/kova and then `compiler/main.kova` with it), because a sweep that scored
// the analyzer against a driver binary left over from an earlier commit would
// report that commit's state under this one's name.
//
// Why one process per fixture: the driver calls exit(2) at the first construct
// outside its slice, which is what makes a refusal print no partial block. With
// 699 of 872 fixtures refusing today (683 analyzer, 16 parser), a batch run
// would stop at the first one, and the front-end corpus test's "maximal run"
// loop would degenerate into one round per refusal - the same number of parses
// with more machinery. One process per fixture also attributes a refusal to its
// own file instead of to a stream that went wrong earlier.
//
// The staged state is pinned in two directions, so the test is useful at the
// slice it covers today without being rewritten as the analyzer grows:
//
//   - A fixture the driver claims must be byte-identical to stage-0, or named in
//     testdata/sema_parity_divergences.txt. That list is a permit-list measured
//     with the sixteen-code slice in compiler/sema.kova (173 agree, 0 differ,
//     699 refuse - 683 analyzer, 16 parser - and 0 crash), not a wish-list: it
//     may only shrink, a name on it that starts agreeing is reported as progress
//     to prune, and a name on it that stops being analyzed fails as a regression
//     rather than passing as "refused like everything else".
//   - A fixture the driver refuses must be refused cleanly: exit 2, a message
//     naming compiler/PARITY-SEMA.md (a construct the analyzer does not model)
//     or compiler/PARITY.md (grammar outside the Kova parser - such a fixture
//     never reaches semantic analysis), and no block at all on stdout. That is
//     the property goal #12's slice rests on - the analyzer must never print an
//     empty @DIAG body for a program it cannot check, because an empty body is
//     exactly how "stage-0 found nothing" is spelled, so a silent accept would
//     diff clean against a probe it never performed. That direction is bounded
//     from above as well: a refusal has to name one of the two contract
//     documents, and the parser's half of the count has a ceiling
//     (semaParityMaxParserRefused), because a *mis-labelled* analyzer refusal
//     would otherwise move a fixture out of the analyzer count and into the
//     parser's without changing anything else this file asserts.
//
// Two properties matter more than the counts, and both are asserted rather than
// described: it can never pass vacuously (every fixture is accounted for, and
// the number actually compared has a floor, so "the analyzer started refusing
// everything" fails instead of shrinking the comparison to nothing), and the
// whole sweep is held to a wall-clock ceiling.
package harness

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kova/kova-compiler/pkg/semadump"
)

const (
	// semaParityMinCompared is the floor on fixtures actually compared
	// byte-for-byte against stage-0. 173 agree today, so a floor of 169 fails when
	// the analyzer regresses into refusing the corpus it used to check, and
	// leaves room for four fixtures to move without turning this into a lie.
	// It is the only guard against that direction: a fixture that was compared
	// and is now refused is not in the permit list (that list only fails a name
	// that was compared and now diverges, or stops being claimed), so without
	// the floor a regression that turned compared fixtures back into refusals
	// would shrink the sweep silently. A higher floor would be a stronger
	// assertion and a worse test: the honest count is a property of the commit,
	// and the permit-list measures the rest.
	semaParityMinCompared = 169

	// semaParityMaxParserRefused is the ceiling on fixtures the *Kova parser*
	// refused: exit 2 naming compiler/PARITY.md, the honest "grammar outside
	// compiler/parser.kova's slice" case, which never reaches semantic analysis
	// at all. It is a ceiling rather than a floor because that count is monotone
	// in one direction only - grammar lands, so a file the parser refused
	// yesterday parses today and the number may only shrink.
	//
	// A rise means one of two things, and this constant is the only place either
	// becomes visible. Either the parser regressed and now refuses a file it used
	// to parse (the front-end sweeps in frontend_parity_*.go drive the same
	// corpus and would see that too), or an analyzer refusal site started naming
	// compiler/PARITY.md where it used to name compiler/PARITY-SEMA.md. The
	// second is the dangerous one: the fixture still exits 2 and still prints no
	// block, so `compared` does not move, no permit-list name is involved and the
	// message itself is still one of the two honest spellings the assertion at
	// :221-226 accepts - the fixture would just quietly leave the analyzer count
	// and join the parser count, with a log line as the only trace. The count
	// was 24 at `97a071e` (the only commit whose counts this file's header
	// quotes), and 23 after the parse-diagnostic landing in `MODE sema`:
	// tests/integration/test_const_item_local.kova now parses, so its refusal
	// is gone (compiler/PARITY-SEMA.md records the sweep). On the merged
	// twenty-six-branch tree the same sweep measures 16 refused by the parser
	// (173 agree, 0 differ, 683 analyzer refusals), and the ceiling sits at that
	// measured count instead of above it.
	semaParityMaxParserRefused = 16

	// semaDivergenceList is the measured permit-list of fixtures the analyzer
	// claims but reports differently from stage-0. See this file's header.
	semaDivergenceList = "testdata/sema_parity_divergences.txt"

	// semaParityPerFixtureAllowance and semaParityMinBudget are what the sweep's
	// wall-clock ceiling is computed from (semaParityBudgetFor): the reference
	// side loads each fixture's module through pkg/modloader and runs sema over
	// it, so the sweep is bound by stage-0's own analysis cost, not by the
	// driver. Measured on the shared machine the sweep costs ~0.27s per fixture
	// (3m51s for 872), so the allowance is a bit under twice that and a loaded
	// run still fits. The number is a guard against a *hung* driver - a sweep
	// that never finishes - and not a performance assertion: a machine under
	// load is not a failure, and a budget that treats it as one only flakes.
	semaParityPerFixtureAllowance = 500 * time.Millisecond
	semaParityMinBudget           = 2 * time.Minute

	// semaParityBudgetEnv overrides the computed ceiling with a Go duration
	// ("10m", "600s") for a corpus or a machine the allowance does not fit.
	semaParityBudgetEnv = "KOVA_SEMA_PARITY_BUDGET"

	// semaParityWorkers is how many driver processes run at once. The driver
	// side is a process spawn per fixture and the reference side is serial
	// (pkg/modloader and sema are not written for concurrent module loads, and a
	// race here would be a fixture flapping rather than a failure), so the pool
	// exists only to hide the spawn cost behind the analysis.
	semaParityWorkers = 8
)

// semaParityBudgetFor is the wall-clock ceiling for a sweep over n fixtures:
// n * semaParityPerFixtureAllowance, floored at semaParityMinBudget, unless
// KOVA_SEMA_PARITY_BUDGET names a positive duration instead. The ceiling
// guards against a hung driver, not a slow machine (see the constant).
func semaParityBudgetFor(n int) (time.Duration, error) {
	if raw := os.Getenv(semaParityBudgetEnv); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil {
			return 0, fmt.Errorf("%s=%q is not a duration (write e.g. \"10m\" or \"600s\"): %w",
				semaParityBudgetEnv, raw, err)
		}
		if d <= 0 {
			return 0, fmt.Errorf("%s=%q must be positive", semaParityBudgetEnv, raw)
		}
		return d, nil
	}
	budget := time.Duration(n) * semaParityPerFixtureAllowance
	if budget < semaParityMinBudget {
		return semaParityMinBudget, nil
	}
	return budget, nil
}

// semaDrive is the driver's half of one comparison.
type semaDrive struct {
	stdout string
	stderr string
	err    error
}

// TestSemaParityWholeCorpus compares `MODE sema` with stage-0 over every
// fixture, holding each path to "equal, permitted by the measured list, or
// refused cleanly and on its own".
func TestSemaParityWholeCorpus(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)
	rels := parityCorpus(t, root)
	if len(rels) < 800 {
		t.Fatalf("corpus shrank to %d files; this sweep is meant to cover the whole fixture tree", len(rels))
	}
	permitted := semaDivergences(t)
	budget, err := semaParityBudgetFor(len(rels))
	if err != nil {
		t.Fatalf("%v", err)
	}

	// Absolute paths, because both sides print the path in their @@FILE header
	// and the driver is not run from the repository root: a relative path would
	// be resolved against the driver's working directory.
	abs := make([]string, len(rels))
	for i, rel := range rels {
		abs[i] = filepath.Join(root, rel)
	}

	started := time.Now()

	// The driver side runs in the background while this goroutine computes the
	// reference bodies, so the sweep costs one stage-0 analysis per fixture
	// rather than that plus one process spawn.
	drives := make([]semaDrive, len(abs))
	queue := make(chan int, len(abs))
	for i := range abs {
		queue <- i
	}
	close(queue)
	var wg sync.WaitGroup
	for w := 0; w < semaParityWorkers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range queue {
				drives[i] = runSemaDriver(root, driver, abs[i])
			}
		}()
	}

	wants := make([]string, len(abs))
	wantErrs := make([]error, len(abs))
	for i := range abs {
		wants[i], wantErrs[i] = semadump.Block(abs[i])
	}
	wg.Wait()

	classifySemaSweep(t, root, rels, abs, wants, wantErrs, drives, permitted, started, budget)
}

// runSemaDriver feeds one path to the driver in `MODE sema`.
//
// Stdout and stderr are kept apart on purpose: "exit 2 with a block on stdout"
// and "exit 2 with a message naming PARITY-SEMA.md" are different failures, and
// CombinedOutput could not tell them apart.
func runSemaDriver(root, driver, abs string) semaDrive {
	cmd := exec.Command(driver)
	cmd.Dir = root
	cmd.Env = cleanEnv("KOVA_STD=" + filepath.Join(root, "std"))
	cmd.Stdin = strings.NewReader("MODE sema\n" + abs + "\n")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return semaDrive{stdout: stdout.String(), stderr: stderr.String(), err: err}
}

// classifySemaSweep does the accounting and reports the first real divergence.
// It takes the collected raw strings so a failure here is a statement about the
// analyzer, never about the goroutine that happened to run it.
func classifySemaSweep(t *testing.T, root string, rels, abs []string, wants []string, wantErrs []error, drives []semaDrive, permitted map[string]bool, started time.Time, budget time.Duration) {
	t.Helper()

	var compared, diverged, refused, parserRefused int
	seen := make(map[string]int, len(permitted))

	for i, rel := range rels {
		if wantErrs[i] != nil {
			t.Fatalf("stage-0 cannot analyze %s: %v", rel, wantErrs[i])
		}
		wantBody, ok := semaDiagBody(wants[i], abs[i])
		if !ok {
			t.Fatalf("stage-0's block for %s is not @@FILE/@DIAG/@@END around a body:\n%s", rel, wants[i])
		}

		d := drives[i]
		var exitErr *exec.ExitError
		switch {
		case d.err == nil:
			gotBody, ok := semaDiagBody(d.stdout, abs[i])
			if !ok {
				t.Fatalf("%s: the driver exited 0 without a well-formed block; a claimed fixture must print @@FILE/@DIAG/@@END:\n%s", rel, d.stdout)
			}
			if semaLinesEqual(wantBody, gotBody) {
				compared++
				continue
			}
			if permitted[rel] {
				diverged++
				seen[rel]++
				continue
			}
			failSemaDivergence(t, rel, wantBody, gotBody)

		case errors.As(d.err, &exitErr) && signalOf(exitErr) == "" && exitErr.ExitCode() == 2:
			if strings.TrimSpace(d.stdout) != "" {
				t.Fatalf("%s: the driver refused with exit 2 but still printed a block; a refusal must print nothing, or a partial @DIAG body could diff clean against nothing\nstdout:\n%s",
					rel, d.stdout)
			}
			// Two honest refusals exist and they must stay tellable apart: the
			// parser does not cover the grammar (compiler/PARITY.md), or the
			// analyzer does not cover the construct (compiler/PARITY-SEMA.md).
			// Anything else is a crash wearing a refusal's exit code.
			analyzerRefusal := strings.Contains(d.stderr, "PARITY-SEMA.md")
			parserRefusal := strings.Contains(d.stderr, "PARITY.md")
			if !analyzerRefusal && !parserRefusal {
				t.Fatalf("%s: refused with exit 2 but the message names neither compiler/PARITY.md nor compiler/PARITY-SEMA.md, so a reader cannot tell an unimplemented construct from a crash\nstderr:\n%s",
					rel, d.stderr)
			}
			if permitted[rel] {
				t.Fatalf("%s is listed in %s as a fixture the analyzer claims but reports differently, and it is now refused: a refusal where a comparison used to exist is a regression, not residue\nstderr:\n%s",
					rel, semaDivergenceList, d.stderr)
			}
			if analyzerRefusal {
				refused++
			} else {
				parserRefused++
			}

		case errors.As(d.err, &exitErr):
			stopped := signalOf(exitErr)
			if stopped == "" {
				stopped = "exit status " + strconv.Itoa(exitErr.ExitCode())
			}
			t.Fatalf("%s: the driver did not finish: %s; a refusal is exit 2 naming PARITY-SEMA.md\nstderr:\n%s",
				rel, stopped, d.stderr)

		default:
			t.Fatalf("could not run the driver on %s: %v", rel, d.err)
		}
	}

	// Accounting: every fixture is compared, permitted to differ, or refused,
	// and none of the three may be the only real one.
	if got, want := compared+diverged+refused+parserRefused, len(rels); got != want {
		t.Fatalf("accounting: %d compared + %d permitted divergences + %d analyzer refusals + %d parser refusals = %d, but the corpus has %d files",
			compared, diverged, refused, parserRefused, got, want)
	}
	if compared == 0 {
		t.Fatalf("no fixture was compared; the analyzer refuses everything, so this sweep proves nothing")
	}
	if compared < semaParityMinCompared {
		t.Fatalf("only %d of %d fixtures matched stage-0 byte for byte (%d permitted divergences, %d analyzer refusals, %d parser refusals); %d agreeing files is not parity over this slice",
			compared, len(rels), diverged, refused, parserRefused, compared)
	}
	if parserRefused > semaParityMaxParserRefused {
		t.Fatalf("%d of %d fixtures were refused by the Kova parser (exit 2 naming compiler/PARITY.md) against a ceiling of %d: the parser only gains grammar, so that count may only shrink. Either a file the parser used to parse is refused now - a front-end regression the sweeps in frontend_parity_*.go would see on the same corpus - or an analyzer refusal is naming compiler/PARITY.md where it used to name compiler/PARITY-SEMA.md, which moves the fixture out of the analyzer count without changing the %d compared or any name in %s. The two documents are what keep the two refusals apart; a refusal may name either, but the parser's count may not grow",
			parserRefused, len(rels), semaParityMaxParserRefused, compared, semaDivergenceList)
	}

	// A listed file that no longer diverges is progress, not a failure: name it
	// so the list gets pruned instead of rotting. A listed name whose fixture is
	// gone is a stale list, and that would silently permit a path nothing renders.
	var prunable, missing []string
	for rel := range permitted {
		if seen[rel] != 0 {
			continue
		}
		if fileMissing(filepath.Join(root, rel)) {
			missing = append(missing, rel)
			continue
		}
		prunable = append(prunable, rel)
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		t.Fatalf("%d names in %s are not fixtures any more (renamed or deleted?): %s",
			len(missing), semaDivergenceList, strings.Join(missing, ", "))
	}

	elapsed := time.Since(started)
	if elapsed > budget {
		// This is a wall-clock guard, not a correctness assertion: say so, and
		// say how to raise it, so a loaded machine does not read as a bug.
		raise := (2 * elapsed).Round(time.Second)
		t.Fatalf("BUDGET EXCEEDED (not a divergence): the %s sweep took %s, over the %s budget for %d fixtures (%d compared, %d permitted divergences, %d refused). The budget guards against a hung driver, not a slow machine; raise it with %s=%q and re-run.",
			semaDivergenceList, elapsed.Round(time.Millisecond), budget.Round(time.Second),
			len(rels), compared, diverged, refused, semaParityBudgetEnv, raise.String())
	}
	t.Logf("whole-corpus MODE sema: %d of %d fixtures byte-identical to stage-0, %d permitted to differ, %d refused by the analyzer, %d refused by the parser, %s; %s",
		compared, len(rels), diverged, refused, parserRefused, elapsed.Round(time.Millisecond),
		semaSweepNote(prunable, parserRefused))
}

// semaSweepNote collects the two progress notes - a permit-list entry that no
// longer diverges and slack under the parser-refusal ceiling - so the sweep's
// log line says what to lower as well as what to prune.
func semaSweepNote(prunable []string, parserRefused int) string {
	note := semaPruneNote(prunable)
	if slack := semaParserRefusalNote(parserRefused); slack != "" {
		note += "; " + slack
	}
	return note
}

// semaParserRefusalNote reports slack under semaParityMaxParserRefused for the
// same reason semaPruneNote reports a prunable permit-list name: a ceiling the
// count has dropped below is progress, and it is also a constant that has
// stopped measuring anything until somebody lowers it.
func semaParserRefusalNote(parserRefused int) string {
	slack := semaParityMaxParserRefused - parserRefused
	if slack <= 0 {
		return ""
	}
	refusals := "refusals"
	if slack == 1 {
		refusals = "refusal"
	}
	return strconv.Itoa(slack) + " fewer parser " + refusals + " than the ceiling of " +
		strconv.Itoa(semaParityMaxParserRefused) + " - progress, not a failure - lower semaParityMaxParserRefused to " +
		strconv.Itoa(parserRefused)
}

// semaDiagBody takes the lines between @DIAG and @@END out of a block, or
// reports that the block is not shaped the way the contract says.
func semaDiagBody(block, abs string) ([]string, bool) {
	lines := paritySplitLines(block)
	if len(lines) < 3 {
		return nil, false
	}
	if lines[0] != "@@FILE "+abs {
		return nil, false
	}
	if lines[1] != "@DIAG" {
		return nil, false
	}
	if lines[len(lines)-1] != "@@END" {
		return nil, false
	}
	return lines[2 : len(lines)-1], true
}

// semaLinesEqual compares two diagnostic bodies line for line. Kept separate
// from linesEqual (the front-end helper) because the bodies are already split
// and the comparison must not re-trim a message that ends in a space.
func semaLinesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// failSemaDivergence reports the first @DIAG line that differs, which is the
// first divergence in bag order - the same line a reader would find by eyeballing
// the two blocks.
func failSemaDivergence(t *testing.T, rel string, want, got []string) {
	t.Helper()
	n := len(want)
	if len(got) > n {
		n = len(got)
	}
	for i := 0; i < n; i++ {
		w, g := "<missing>", "<missing>"
		if i < len(want) {
			w = want[i]
		}
		if i < len(got) {
			g = got[i]
		}
		if w != g {
			t.Fatalf("%s: the analyzer's diagnostic on @DIAG line %d differs from stage-0\n  stage-0: %s\n  kova:    %s\n(the body has %d stage-0 lines and %d analyzer lines; add the fixture to pkg/harness/%s only if the divergence is measured, reproduces every run, and is tracked by a pending goal)",
				rel, i+1, w, g, len(want), len(got), semaDivergenceList)
		}
	}
	t.Fatalf("%s: the bodies agree line for line but differ in length (%d stage-0 lines, %d analyzer lines)", rel, len(want), len(got))
}

// semaPruneNote names the permit-list entries that no longer diverge, for the
// same reason pruneNote does: a count alone leaves the reader to re-run the
// sweep to learn which entries are stale.
func semaPruneNote(prunable []string) string {
	if len(prunable) == 0 {
		return "every listed name still diverges"
	}
	names := append([]string(nil), prunable...)
	sort.Strings(names)
	if len(names) == 1 {
		return "1 measured name now agrees - progress, not a failure - prune it: " + names[0]
	}
	return strconv.Itoa(len(names)) + " measured names now agree - progress, not a failure - prune them: " +
		strings.Join(names, ", ")
}

// semaDivergences reads the measured permit-list. An unreadable list is a
// failure rather than an empty set: silently permitting nothing would turn every
// measured divergence into a failure here, and silently permitting everything
// would defeat the test.
func semaDivergences(t *testing.T) map[string]bool {
	t.Helper()
	path := filepath.Join(repoRoot(t), "pkg", "harness", filepath.FromSlash(semaDivergenceList))
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("cannot read the measured divergence list %s: %v", semaDivergenceList, err)
	}
	defer f.Close()

	permitted := make(map[string]bool)
	sc := bufio.NewScanner(f)
	for line := 1; sc.Scan(); line++ {
		text := strings.TrimSpace(sc.Text())
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		if !strings.HasSuffix(text, ".kova") {
			t.Fatalf("%s:%d: %q is not a fixture path", semaDivergenceList, line, text)
		}
		permitted[text] = true
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("reading %s: %v", semaDivergenceList, err)
	}
	return permitted
}
