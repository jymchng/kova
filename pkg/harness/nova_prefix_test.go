package harness

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The root of the path a program lives in is spelled `nova::`, and nothing may
// still spell it the old way.
//
// A rename that is only applied where it was convenient is worse than no rename:
// half the tree teaches one spelling and half teaches another, and a reader
// cannot tell which one the compiler accepts. The compiler's own answer is one
// rule -- pkg/parser rejects the retired prefix with E-NAME-008 -- but the
// *repository* is what a reader copies from, so the repository is checked too.
//
// The check covers every tracked `.kova` and `.md` file: the language surface
// (fixtures, examples, std) and the prose that documents it (README, the PRDs).
// The one permitted spelling is the negative fixture whose whole purpose is to
// be rejected, and it is listed by name so that a second file joining it has to
// be an explicit decision rather than a quiet fall-through.
const retiredRootPrefix = "crate::"

// retiredPrefixAllowed is the one source file allowed to spell the retired root
// prefix without quoting its diagnostic: the negative fixture, whose whole
// purpose is to be rejected.
const retiredPrefixAllowed = "tests/integration/use_nova_prefix_rejected/main.kova"

// documentationMarker is what makes a *prose* mention of the retired prefix
// legitimate: a line that also names the diagnostic is documenting the
// rejection (and telling the reader what to write instead), not using the old
// spelling. Every doc line that mentions the prefix has to carry the code, so a
// stray example cannot hide behind the allowance.
const documentationMarker = "E-NAME-008"

func TestNoSourceOrDocumentSpellsTheRetiredRootPrefix(t *testing.T) {
	root := repoRoot(t)

	var files, fixtureHits, documentedHits int
	var offenders []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "__pycache__", ".agenthicc":
				return fs.SkipDir
			}
			return nil
		}
		ext := filepath.Ext(path)
		if ext != ".kova" && ext != ".md" {
			return nil
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return relErr
		}
		rel = filepath.ToSlash(rel)
		src, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		files++
		lines := strings.Split(string(src), "\n")
		quoted := quotingBlocks(lines, documentationMarker)
		for i, line := range lines {
			n := strings.Count(line, retiredRootPrefix)
			if n == 0 {
				continue
			}
			if rel == retiredPrefixAllowed {
				fixtureHits += n
				continue
			}
			// Documenting the rejection counts, whether the mention is on a
			// line beside the code or inside a fenced block that renders the
			// diagnostic (whose continuation lines carry no code of their own).
			if strings.Contains(line, documentationMarker) || quoted[i] {
				documentedHits += n
				continue
			}
			offenders = append(offenders, fmt.Sprintf("%s:%d: %s", rel, i+1, strings.TrimSpace(line)))
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk the repository: %v", err)
	}

	// Guard the guard: a scan that found no files, a fixture that no longer
	// contains the prefix, or documentation that stopped quoting the diagnostic
	// would all pass while checking nothing.
	if files < 100 {
		t.Fatalf("scanned only %d .kova/.md files under %s; the guard is looking in the wrong place", files, root)
	}
	if _, statErr := os.Stat(filepath.Join(root, filepath.FromSlash(retiredPrefixAllowed))); statErr != nil {
		t.Fatalf("the allowed negative fixture is missing: %v", statErr)
	}
	if fixtureHits == 0 {
		t.Fatalf("%s no longer spells %q, so this guard is allowing a file that no longer needs it",
			retiredPrefixAllowed, retiredRootPrefix)
	}
	if documentedHits == 0 {
		t.Fatalf("no document quotes the retired root prefix beside %s, so the documentation allowance "+
			"is unused; either the rejection is no longer documented or the allowance can go",
			documentationMarker)
	}

	if len(offenders) > 0 {
		t.Fatalf("%d line(s) still spell the retired root prefix %q (the root is `nova::`):\n  %s\n\n"+
			"Re-spell every `.kova` fixture, example, std module, README passage and PRD example "+
			"with `nova::`. A line may mention the old spelling only to document its rejection, "+
			"and then it has to name %s; the only source file allowed to contain it is %s.",
			len(offenders), retiredRootPrefix, strings.Join(offenders, "\n  "),
			documentationMarker, retiredPrefixAllowed)
	}
}

// TestReadmeDocumentsTheRootPrefixAndTheRejection keeps the two sentences a
// reader needs -- what the root prefix is, and what happens to the old spelling
// -- from quietly disappearing while the rest of the page is edited.
func TestReadmeDocumentsTheRootPrefixAndTheRejection(t *testing.T) {
	root := repoRoot(t)
	src, err := os.ReadFile(filepath.Join(root, "README.md"))
	if err != nil {
		t.Fatalf("read README.md: %v", err)
	}
	readme := string(src)
	for _, want := range []string{"nova::", documentationMarker, "### Terminology: nova, package, module"} {
		if !strings.Contains(readme, want) {
			t.Errorf("README.md never mentions %q; the root prefix, its diagnostic and the nova/package "+
				"terminology have to be documented", want)
		}
	}
}

// quotingBlocks reports, per line, whether the line sits inside a fenced code
// block that also names the diagnostic. A rendered diagnostic is several lines
// (the source line it points at, the caret line) and only its first line
// carries the code, so a same-line rule would reject the very block that
// teaches the reader what the rejection looks like.
func quotingBlocks(lines []string, marker string) []bool {
	out := make([]bool, len(lines))
	inFence := false
	start := 0
	marked := false
	for i, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			if inFence {
				if marked {
					for j := start; j < i; j++ {
						out[j] = true
					}
				}
				inFence = false
				continue
			}
			inFence = true
			start = i + 1
			marked = false
			continue
		}
		if inFence && strings.Contains(line, marker) {
			marked = true
		}
	}
	if inFence && marked {
		for j := start; j < len(lines); j++ {
			out[j] = true
		}
	}
	return out
}
