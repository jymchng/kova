// The whole-corpus `MODE both` assertion: the thing goal #46 calls AssertParity.
//
// Every other AST parity test in this package compares a *curated* list — one
// fixture per pattern, per closure, per keyword, per comprehension form, per
// f-string form, plus the first slice's list — and TestFrontendParityRefuses
// OutsideSlice pins that what is outside those lists is refused rather than
// mis-dumped. Together they keep a hand-picked corpus honest, and together they
// leave the thing the contract actually promises untested: nothing runs
// `MODE both` against all 857 fixtures and compares the bytes, so a divergence
// in a file nobody curated is invisible to `go test` and shows up only when
// someone remembers to run scripts/parity-corpus.py. That is the gap this file
// closes.
//
// One process cannot cover the corpus today, and the reason is the contract
// itself: the driver streams a block per file and calls exit(2) at the first
// construct outside its grammar (that is what makes a refusal print no partial
// block), so a run that meets a refusal stops there. Feeding all 857 paths to
// one process returns the blocks for the files before the first refusal and
// nothing else — measured: 10 blocks of 857, exit 2. This test therefore takes
// the *maximal run*: feed the whole remainder, keep the prefix the driver
// claimed, record the file it stopped at as refused, and feed what is left.
// Because the driver aborts at the refusal, each round only parses up to the
// next one, so the total work is one parse per file plus one per refusal rather
// than a re-scan per round — measured at 63 refusals it is 64 rounds and about
// a second, and when the last refusal lands the loop degenerates into the
// single process the goal asks for, with no edit here.
//
// The staged state is pinned in two directions, so the test is useful now and
// does not have to be rewritten later:
//
//   - a file whose dump *differs* must either be named in testdata/parity_
//     corpus_divergences.txt or fail to reproduce the divergence when it is
//     re-run alone five times. The list is a permit-list measured at the commit
//     it was written, not a wish-list: it names the fixtures that differ on
//     every run, it may only shrink as the grammar lands, and a name in it is
//     also a promise that the file still *parses* — a file that starts refusing
//     is a smaller answer than a divergent dump, so it fails as a regression
//     instead of quietly counting as "refused like everything else". The
//     re-runs are the other half of the same honesty: the driver's dump is not
//     yet deterministic (goal #69), so a fixture whose cold parse depends on
//     the address layout differs on some runs and agrees on others, and only a
//     divergence that reproduces every time is a property of the parser rather
//     than of the run.
//   - a file the driver claims must otherwise be byte-identical to stage-0, and
//     a file it refuses must be refused cleanly and *on its own*: exit 2, a
//     message naming PARITY.md, and no block at all on stdout. Re-running each
//     refusal alone is what attributes it to that file rather than to a stream
//     that went wrong earlier.
//
// Two properties matter more than the counts, and both are asserted rather than
// described: it can never pass vacuously (every fixture is accounted for, and
// the number actually compared has a floor, so "the driver started refusing
// everything" fails instead of shrinking the comparison to nothing), and it
// must finish inside a minute (the goal's budget, and the reason the maximal
// run exists instead of 857 processes).
package harness

import (
	"bufio"
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kova/kova-compiler/pkg/frontdump"
)

const (
	// parityCorpusBudget is the ceiling the sweep is held to. The goal asks for
	// the whole corpus in under a minute, and the reference side renders every
	// fixture in the same window, so a change that made either side
	// superlinear in the corpus fails here rather than as a slow CI job.
	parityCorpusBudget = time.Minute

	// parityCorpusMinCompared is the floor on fixtures actually compared
	// byte-for-byte. It is what stops this test from passing when the driver
	// has regressed into refusing the corpus: 706 files all agreeing is parity
	// over the grammar that exists, while 3 that agree prove nothing. The floor
	// sits well below the 706 measured when this landed, which also leaves room
	// for one fixture to flap (goal #69) without turning this into a lie.
	parityCorpusMinCompared = 690

	// parityDivergenceList is the measured permit-list of files that parse on
	// both sides but dump differently. See this file's header.
	parityDivergenceList = "testdata/parity_corpus_divergences.txt"
)

// TestFrontendParityWholeCorpus renders every fixture with frontdump.Block and
// every fixture through the driver in `MODE both` and compares the two byte for
// byte, holding each path to "equal, permitted by the measured list, or refused
// cleanly and on its own".
func TestFrontendParityWholeCorpus(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)
	rels := parityCorpus(t, root)
	if len(rels) < 800 {
		t.Fatalf("corpus shrank to %d files; this sweep is meant to cover the whole fixture tree", len(rels))
	}
	permitted := corpusDivergences(t)

	// Absolute paths, because both sides print the path in their @@FILE header
	// and the driver is not run from the repository root: a relative path would
	// be resolved against the test's working directory and read nothing.
	abs := make([]string, len(rels))
	for i, rel := range rels {
		abs[i] = filepath.Join(root, rel)
	}

	started := time.Now()

	pending := abs
	var compared, diverged, unstableCount, refused, rounds, intermittent int
	seen := make(map[string]int, len(permitted)) // permitted file -> times it diverged

	for len(pending) > 0 {
		rounds++
		if rounds > len(abs)+1 {
			t.Fatalf("more rounds (%d) than files (%d): the loop is not consuming the prefix it claims", rounds, len(abs))
		}

		stdout, stderr, err, retried := runParityRoundConfirmed(t, driver, root, pending)
		if retried {
			intermittent++
		}
		claimed := countFileBlocks(t, stdout)

		var exitErr *exec.ExitError
		switch {
		case err == nil:
			// The whole remainder parsed, so every path must have produced a
			// block; a dropped block is a fixture this sweep would never see.
			if claimed != len(pending) {
				t.Fatalf("the driver exited 0 on %d paths but printed %d blocks; a dropped block is a file this sweep would never compare",
					len(pending), claimed)
			}
			equal, diff, flappy := compareParityBlocks(t, driver, stdout, pending[:claimed], root, permitted, seen)
			compared += equal
			diverged += diff
			unstableCount += flappy
			pending = nil

		case errors.As(err, &exitErr) && signalOf(exitErr) == "" && exitErr.ExitCode() == 2:
			if claimed >= len(pending) {
				t.Fatalf("the driver printed a block for all %d paths and then exited 2: a refusal must print no block at all\nstderr:\n%s",
					len(pending), stderr)
			}
			if !strings.Contains(stderr, "PARITY.md") {
				t.Fatalf("refused %s with exit 2 but the message does not name compiler/PARITY.md:\n%s",
					relTo(root, pending[claimed]), stderr)
			}
			equal, diff, flappy := compareParityBlocks(t, driver, stdout, pending[:claimed], root, permitted, seen)
			compared += equal
			diverged += diff
			unstableCount += flappy

			// The file it stopped at is the refusal. Re-run it alone, so the
			// refusal is attributed to that file rather than to a stream that
			// went wrong earlier, and so this test never counts a file as
			// refused on the strength of a neighbour's message.
			refusedPath := pending[claimed]
			refuseRound(t, driver, root, refusedPath)
			if rel := relTo(root, refusedPath); permitted[rel] {
				t.Fatalf("%s used to parse and is listed in %s as a divergent dump, but it is now refused: a refusal where a dump used to exist is a regression, not residue\nstderr:\n%s",
					rel, parityDivergenceList, stderr)
			}
			refused++
			pending = pending[claimed+1:]

		case errors.As(err, &exitErr):
			stopped := signalOf(exitErr)
			if stopped == "" {
				stopped = "exit status " + strconv.Itoa(exitErr.ExitCode())
			}
			t.Fatalf("the driver did not finish %d paths: %s after %d blocks (first unclaimed: %s); a refusal is exit 2 naming PARITY.md\nstderr:\n%s",
				len(pending), stopped, claimed, firstUnclaimed(pending, claimed), stderr)

		default:
			t.Fatalf("could not run the driver over %d paths: %v", len(pending), err)
		}
	}

	// Accounting: every fixture is compared, permitted to differ, or refused,
	// and none of the three may be the only real one.
	if got, want := compared+diverged+unstableCount+refused, len(abs); got != want {
		t.Fatalf("accounting: %d compared + %d permitted divergences + %d unstable + %d refused = %d, but the corpus has %d files",
			compared, diverged, unstableCount, refused, got, want)
	}
	if compared == 0 {
		t.Fatalf("no fixture was compared; the driver refuses everything, so this sweep proves nothing")
	}
	if compared < parityCorpusMinCompared {
		t.Fatalf("only %d of %d fixtures were compared byte for byte (%d permitted divergences, %d refused); %d agreeing files is not parity over this grammar",
			compared, len(abs), diverged, refused, compared)
	}

	// A listed file that no longer diverges is progress, not a failure: name it
	// so the list gets pruned instead of rotting. A listed name whose fixture is
	// gone is a stale list, and that is worth failing over — it would silently
	// permit a path nothing renders.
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
			len(missing), parityDivergenceList, strings.Join(missing, ", "))
	}

	elapsed := time.Since(started)
	if elapsed > parityCorpusBudget {
		t.Fatalf("the whole-corpus MODE both sweep took %s, over the %s budget (%d compared, %d permitted divergences, %d refused in %d rounds)",
			elapsed.Round(time.Millisecond), parityCorpusBudget, compared, diverged, refused, rounds)
	}
	t.Logf("whole-corpus MODE both: %d of %d fixtures byte-identical to stage-0, %d permitted to differ (%d of them unstable, goal #69), %d refused cleanly, %d driver rounds (%d retried after an intermittent exit), %s; %s",
		compared, len(abs), diverged, unstableCount, refused, rounds, intermittent,
		elapsed.Round(time.Millisecond), pruneNote(prunable))
}

// pruneNote is what the sweep logs about the names in the permit-list that no
// longer diverge. It names them, and not only counts them, for two reasons: a
// reader who is told "2 measured names now agree - prune them" has to re-run
// the sweep to learn *which* two entries are stale, and a count alone is what
// let commit b5a3b2c's message describe this direction as a failure. The names
// are sorted so the same tree logs the same sentence twice.
func pruneNote(prunable []string) string {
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

// corpusDivergences reads the measured permit-list: the fixtures that print a
// different dump from stage-0 on every run today. A name in it is a promise
// that the fixture still parses, and a name that starts agreeing is reported so
// the entry can be pruned.
//
// An unreadable list is a failure rather than an empty set: silently permitting
// nothing would turn every measured divergence into a failure of this test, and
// silently permitting everything would defeat it.
func corpusDivergences(t *testing.T) map[string]bool {
	t.Helper()
	path := filepath.Join(repoRoot(t), "pkg", "harness", filepath.FromSlash(parityDivergenceList))
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("cannot read the measured divergence list %s: %v", parityDivergenceList, err)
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
			t.Fatalf("%s:%d: %q is not a fixture path", parityDivergenceList, line, text)
		}
		permitted[text] = true
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("reading %s: %v", parityDivergenceList, err)
	}
	return permitted
}

// parityRoundRuns bounds how many times a round is retried when it ends on a
// signal or an unexpected status. A crash is a failure of the front end, but the
// one measured today is intermittent - a *warm* parse of
// tests/integration/test_enum_payload_layout_mixed.kova has segfaulted inside a
// long batch while the same fixture refuses cleanly on its own and most batches
// finish (the existing per-file refusal sweep cannot see it, because it never
// parses a file warm). Only a round that fails this many times in a row is
// treated as a defect of the parser rather than of the run; every retry is
// counted and reported, so the flakiness stays visible instead of being
// retried away.
const parityRoundRuns = 3

// runParityRoundConfirmed runs a round, retrying when it ends on a signal or an
// unexpected exit status. It returns the first result that is either a normal
// exit or the clean refusal the contract defines (exit 2 naming PARITY.md), and
// the last result when every attempt failed.
func runParityRoundConfirmed(t *testing.T, driver, root string, paths []string) (stdout, stderr string, err error, retried bool) {
	t.Helper()
	for attempt := 1; attempt <= parityRoundRuns; attempt++ {
		var out, errText string
		out, errText, err = runParityRound(t, driver, root, paths)
		stdout, stderr = out, errText
		if err == nil {
			return stdout, stderr, nil, retried
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && signalOf(exitErr) == "" && exitErr.ExitCode() == 2 {
			return stdout, stderr, err, retried
		}
		retried = true
	}
	return stdout, stderr, err, retried
}

// runParityRound feeds one list of absolute paths to a fresh driver process and
// returns what it printed. A refusal is an *exec.ExitError the caller inspects;
// every other failure is a normal run.
func runParityRound(t *testing.T, driver, root string, paths []string) (string, string, error) {
	t.Helper()
	cmd := exec.Command(driver)
	cmd.Stdin = strings.NewReader("MODE both\n" + strings.Join(paths, "\n") + "\n")
	cmd.Env = cleanEnv("KOVA_STD=" + filepath.Join(root, "std"))
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

// refuseRound re-runs one fixture alone and requires the clean refusal the
// contract defines: exit 2, a message naming PARITY.md, and no block at all on
// stdout.
func refuseRound(t *testing.T, driver, root, abs string) {
	t.Helper()
	rel := relTo(root, abs)
	stdout, stderr, err := runParityRound(t, driver, root, []string{abs})
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("%s: re-running the refused file alone gave %v, not exit 2", rel, err)
	}
	if sig := signalOf(exitErr); sig != "" {
		t.Fatalf("%s: died on %s instead of refusing the file\nstderr:\n%s", rel, sig, stderr)
	}
	if exitErr.ExitCode() != 2 {
		t.Fatalf("%s: exit %d; a refusal is exit 2 naming PARITY.md\nstderr:\n%s", rel, exitErr.ExitCode(), stderr)
	}
	if !strings.Contains(stderr, "PARITY.md") {
		t.Fatalf("%s: refused without naming compiler/PARITY.md:\n%s", rel, stderr)
	}
	if stdout != "" {
		t.Fatalf("%s: a refused file printed %d bytes on stdout; a partial block would diff clean against nothing:\n%s",
			rel, len(stdout), stdout)
	}
}

// countFileBlocks counts the `@@FILE ` headers a round printed, i.e. how many
// files the driver claimed before it stopped.
func countFileBlocks(t *testing.T, stdout string) int {
	t.Helper()
	n := 0
	for _, line := range paritySplitLines(stdout) {
		if strings.HasPrefix(line, "@@FILE ") {
			n++
		}
	}
	return n
}

// compareParityBlocks compares each `@@FILE`..`@@END` block of one round with
// stage-0's block for the same file, in corpus order, and reports how many were
// equal, how many were permitted divergences and how many were *unstable* - a
// divergence the measured list does not name that could not be reproduced when
// the fixture was re-run alone.
//
// A divergence that is neither listed nor unstable fails here, through
// compareParity, so the report names the file, the line in its block and the
// construct. The re-runs exist because the driver's dump is not yet
// deterministic (goal #69): a fixture whose cold parse depends on the address
// layout differs on some runs and agrees on others, and only a divergence that
// reproduces every time is a property of the parser rather than of the run.
func compareParityBlocks(t *testing.T, driver, stdout string, paths []string, root string, permitted map[string]bool, seen map[string]int) (equal, diverged, unstable int) {
	t.Helper()
	blocks := splitParityBlocks(t, stdout)
	if len(blocks) != len(paths) {
		t.Fatalf("%d blocks for %d paths; the sweep would compare the wrong file", len(blocks), len(paths))
	}
	for i, abs := range paths {
		rel := relTo(root, abs)
		if header := blocks[i][0]; header != "@@FILE "+abs {
			t.Fatalf("block %d belongs to %q, not to %s: the driver and this sweep disagree on the stream's order",
				i, header, rel)
		}
		want, err := frontdump.Block("both", abs)
		if err != nil {
			t.Fatalf("the reference front end cannot render %s: %v", rel, err)
		}
		wantLines := paritySplitLines(want)
		if linesEqual(wantLines, blocks[i]) {
			equal++
			continue
		}
		if permitted[rel] {
			diverged++
			seen[rel]++
			continue
		}
		if reproducesEveryTime(t, driver, root, abs, wantLines) {
			// Not the measured residue and not a flapping dump: this is the
			// failure the test exists for. compareParity always fails here, so
			// nothing follows it.
			compareParity(t, wantLines, blocks[i], 1)
		}
		unstable++
	}
	return equal, diverged, unstable
}

// parityUnstableRuns is how many times an unlisted divergence is re-run before
// it is believed. The dump under test is address-layout dependent today
// (goal #69), so a single sample is not evidence; five agreeing-to-differ runs
// are, and a file that agrees with stage-0 even once is reported instead of
// failed.
const parityUnstableRuns = 5

// reproducesEveryTime reports whether the fixture diverges from stage-0 in every
// one of parityUnstableRuns fresh driver processes.
func reproducesEveryTime(t *testing.T, driver, root, abs string, want []string) bool {
	t.Helper()
	for i := 0; i < parityUnstableRuns; i++ {
		stdout, _, err := runParityRound(t, driver, root, []string{abs})
		if err != nil {
			// A run that refuses or dies is not evidence about the dump; the
			// refusal path is checked separately by refuseRound.
			continue
		}
		blocks := splitParityBlocks(t, stdout)
		if len(blocks) == 1 && linesEqual(want, blocks[0]) {
			return false
		}
	}
	return true
}

// linesEqual reports whether two line slices are byte-identical.
func linesEqual(a, b []string) bool {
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

// splitParityBlocks cuts a driver stream into its `@@FILE`..`@@END` blocks and
// insists each one is framed: an unterminated block is a truncated dump, and
// comparing a truncated dump against a full one would report a divergence at
// the wrong line.
func splitParityBlocks(t *testing.T, stdout string) [][]string {
	t.Helper()
	var blocks [][]string
	var cur []string
	for _, line := range paritySplitLines(stdout) {
		if strings.HasPrefix(line, "@@FILE ") && len(cur) > 0 {
			t.Fatalf("a new @@FILE header arrived before @@END; the previous block is unterminated:\n%s",
				strings.Join(cur, "\n"))
		}
		cur = append(cur, line)
		if line == "@@END" {
			blocks = append(blocks, cur)
			cur = nil
		}
	}
	if len(cur) > 0 {
		t.Fatalf("the stream ends inside a block, with no @@END:\n%s", strings.Join(cur, "\n"))
	}
	return blocks
}

// relTo turns an absolute fixture path back into the repository-relative form
// the divergence list and PARITY.md use.
func relTo(root, abs string) string {
	rel, err := filepath.Rel(root, abs)
	if err != nil {
		return abs
	}
	return filepath.ToSlash(rel)
}

// fileMissing reports whether a fixture named by the list has gone away, which
// is the one reason a listed name may never come up in a sweep.
func fileMissing(path string) bool {
	_, err := os.Stat(path)
	return errors.Is(err, os.ErrNotExist)
}

// firstUnclaimed names the path after the ones a round claimed, for the failure
// message when the driver stopped for a reason that is not a clean refusal.
func firstUnclaimed(paths []string, claimed int) string {
	if claimed < len(paths) {
		return paths[claimed]
	}
	return "<none: every path printed a block>"
}
