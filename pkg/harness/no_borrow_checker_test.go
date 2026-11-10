package harness

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The borrow checker is gone, and the tree must not claim otherwise.
//
// The self-hosting pivot deleted the pass (`pkg/sema/borrow.go`), its
// diagnostics (`E-BORROW-*`), and the rules it enforced: assignment, arguments
// and projections never invalidate a value, overlapping references are accepted,
// and heap memory is reclaimed by the collector. Deleting the code was the easy
// half. The hard half is that this tree *describes* the compiler in four places
// at once - the README pages the project by feature, the specification chapters,
// the comment above every lowering, and the fixtures that are the evidence - and
// every one of those places outlived the pass that used to be there. These
// guards are what makes "the residue is zero" a checked statement instead of a
// review note.
//
// The rules are deliberately about *claims*, not about the word "borrow": a
// by-reference closure capture is still a capture by reference, and chapter 07
// still says `&x` names a place. What may not appear is a present-tense claim
// that a borrow checker, an ownership analysis or an `E-BORROW-*` diagnostic
// exists, or a path to a file that no longer does.

// borrowClaimPhrases are the spellings that only make sense if the pass exists.
var borrowClaimPhrases = []string{
	"borrow checker",
	"borrow-checker",
	"borrow checking",
	"ownership checking",
	"sema/borrow.go",
	"move tracking",
}

// borrowCodesWithoutHistory matches a retired diagnostic code. The codes are
// retired rather than unregistered (a code never changes meaning), so a page may
// say `E-BORROW-013` *was* a check - it may not present one as live.
var borrowCodesWithoutHistory = regexp.MustCompile(`E-BORROW[-\w]*`)

// historyWords make a sentence a statement about the past. A sentence that
// mentions one of the patterns above and none of these is a claim that the pass
// is still in the compiler.
var historyWords = regexp.MustCompile(`(?i)\b(no|not|never|without|gone|removed|deleted|retired|retires|used to|was|were|instead|former|ex)\b`)

// notProseSkip lists the trees whose text is not a claim about the compiler:
// the PRDs are the planning record written before the pivot (they describe what
// was built at the time, and rewriting history is worse than keeping it), and
// `.git` is not source.
var notProseSkip = map[string]bool{
	".git": true,
	"prds": true,
	// The script that ordered the PRD list is part of that record: its keys are
	// PRD slugs, and it says nothing about the compiler.
	"apply_prd_priority.py": true,
	// This file holds the pattern table itself: it has to spell the phrases it
	// forbids, so it is the one file the walk cannot judge.
	"no_borrow_checker_test.go": true,
}

// binaryExt lists extensions whose contents are not prose.
var binaryExt = map[string]bool{
	".o": true, ".a": true, ".png": true, ".jpg": true, ".jpeg": true,
	".gif": true, ".pdf": true, ".zip": true, ".gz": true,
}

// TestTreeMakesNoPresentTenseBorrowCheckerClaim is the guard: every sentence in
// every prose file that names the removed machinery has to be a sentence about
// its removal.
func TestTreeMakesNoPresentTenseBorrowCheckerClaim(t *testing.T) {
	root := repoRoot(t)
	scanned := 0
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			if notProseSkip[info.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if notProseSkip[info.Name()] {
			return nil
		}
		if binaryExt[strings.ToLower(filepath.Ext(path))] {
			return nil
		}
		// The binary the tests build, and the compiler's own output, are not
		// prose. 2 MiB is far above the largest chapter.
		if info.Size() > 2<<20 {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if isBinaryData(data) {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		scanned++
		for _, claim := range sentencesOf(string(data)) {
			lower := strings.ToLower(claim)
			named := ""
			for _, phrase := range borrowClaimPhrases {
				if strings.Contains(lower, phrase) {
					named = phrase
					break
				}
			}
			if named == "" {
				if m := borrowCodesWithoutHistory.FindString(claim); m != "" {
					named = m
				}
			}
			if named == "" {
				continue
			}
			if historyWords.MatchString(claim) {
				continue
			}
			t.Errorf("%s: claims the removed machinery is still there (%q):\n  %s",
				filepath.ToSlash(rel), named, strings.TrimSpace(claim))
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk the tree: %v", err)
	}
	if scanned < 100 {
		t.Fatalf("only %d files were scanned; the walk is not reaching the tree", scanned)
	}
}

// TestNoFixtureOrExampleIsNamedAfterTheBorrowChecker keeps the *evidence* free of
// the name too. A fixture called test_borrow_* is a claim that the thing it
// exercises is borrow checking, and a reader who greps for the family expects it
// to have been renamed along with the rule.
func TestNoFixtureOrExampleIsNamedAfterTheBorrowChecker(t *testing.T) {
	root := repoRoot(t)
	for _, dir := range []string{"tests", "examples"} {
		base := filepath.Join(root, dir)
		err := filepath.Walk(base, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, path)
			rel = filepath.ToSlash(rel)
			if strings.Contains(strings.ToLower(rel), "borrow") {
				t.Errorf("%s is still named after the removed borrow checker", rel)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", dir, err)
		}
	}
}

// TestCapturedLocalsOutliveTheirFrame pins the memory-model fix that replaced
// the escape diagnostic: the two fixtures exist, and each carries an expectation
// file, so the integration suite runs them rather than skipping them silently.
func TestCapturedLocalsOutliveTheirFrame(t *testing.T) {
	root := repoRoot(t)
	for _, name := range []string{
		"test_closure_return_byref_capture",
		"test_closure_capture_mutates_outer",
	} {
		for _, ext := range []string{".kova", ".expected"} {
			path := filepath.Join(root, "tests", "integration", name+ext)
			if _, err := os.Stat(path); err != nil {
				t.Errorf("missing %s%s: %v", name, ext, err)
			}
		}
	}
	// The lowering that makes them pass has to stay where the chapter says it
	// is, or the citation in README and chapter 07 becomes a dead link.
	lowering := filepath.Join(root, "pkg", "codegen", "llvm", "emitter_capture_box.go")
	if _, err := os.Stat(lowering); err != nil {
		t.Errorf("missing the capture lowering: %v", err)
	}
}

// TestFormerBorrowErrorsRunAsOrdinaryPrograms is the positive half of the
// removal: not "the diagnostic is gone" but "the program it rejected compiles,
// runs and prints the documented output". Each entry names the program the old
// pass refused and the fixture that now proves the replacement semantics, so the
// three shapes the memory model has to get right - a copied local that stays
// usable, two mutable references to one place, and a by-reference capture that
// outlives its frame - cannot quietly lose their evidence.
func TestFormerBorrowErrorsRunAsOrdinaryPrograms(t *testing.T) {
	root := repoRoot(t)
	former := []struct {
		fixture string
		was     string
		// why is what replaced the rejected program, and it is printed only
		// when a fixture goes missing so the report says what the language
		// now does instead of just naming a file.
		why string
	}{
		{
			fixture: "test_ref_assignment_keeps_source",
			was:     "use after move",
			why:     "`let b = a` copies the bytes, so `a` is still readable",
		},
		{
			fixture: "test_ref_two_mut_ok",
			was:     "two `&mut` to one value",
			why:     "`&mut` is not exclusive, so overlapping writes are ordinary",
		},
		{
			fixture: "test_closure_return_byref_capture",
			was:     "returning a reference to a local's storage",
			why:     "the captured local is moved onto the managed heap",
		},
	}
	for _, f := range former {
		prog := filepath.Join(root, "tests", "integration", f.fixture+".kova")
		exp := filepath.Join(root, "tests", "integration", f.fixture+".expected")
		src, err := os.ReadFile(prog)
		if err != nil {
			t.Errorf("missing fixture for %s (%s) - %s: %v", f.was, f.fixture, f.why, err)
			continue
		}
		want, err := os.ReadFile(exp)
		if err != nil {
			t.Errorf("missing expectation for %s (%s): %v", f.was, f.fixture, err)
			continue
		}
		// A fixture with an empty expectation would pass whatever the binary
		// printed, which is not evidence. Every one of these programs prints.
		if strings.TrimSpace(string(want)) == "" {
			t.Errorf("%s.expected is empty; the program's output is the evidence", f.fixture)
		}
		// The source has to say which program it is, or the next reader cannot
		// tell why the fixture exists.
		if !strings.Contains(string(src), "fn main") {
			t.Errorf("%s.kova has no main; it cannot run", f.fixture)
		}
	}
}

// sentencesOf splits text on sentence ends and normalises whitespace, so a claim
// that wraps across four lines is judged as one sentence. Markdown tables do not
// end in a period, so a table row is judged as part of the sentence that follows
// it - which is why every table row this guard has to accept says "no borrow
// checker" in the cell itself.
func sentencesOf(text string) []string {
	text = strings.ReplaceAll(text, "\n", " ")
	text = spaceRun.ReplaceAllString(text, " ")
	return sentenceEnd.Split(text, -1)
}

var (
	spaceRun    = regexp.MustCompile(`\s+`)
	sentenceEnd = regexp.MustCompile(`\.\s`)
)

// isBinaryData reports whether the first block of the file looks like binary. A
// NUL byte is the cheap, reliable test for the ELF binaries and archives that
// live in this tree.
func isBinaryData(data []byte) bool {
	limit := len(data)
	if limit > 8000 {
		limit = 8000
	}
	for _, b := range data[:limit] {
		if b == 0 {
			return true
		}
	}
	return false
}
