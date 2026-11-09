package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The Standard Library -> "Use trees" section of README.md shows two programs,
// and both are files the acceptance suite compiles, links and runs:
//
//   - the entry module is `tests/acceptance/program5_use_tree/main.kova`;
//   - the `pub use` line it depends on is `tests/acceptance/program5_use_tree/facade.kova`.
//
// Claiming the page is the shipped code is only worth anything if something
// checks it: the example that shipped with the first cut of p2-01 was
//
//	use std::{io::{self, Read}, collections::HashMap as Map};
//
// which the compiler *rejects* -- `std::io` has no `Read` item, and `HashMap`
// is a built-in the same page says is not importable. A reader following the
// documentation got two E-USE-UNRESOLVED errors, and no test noticed because
// nothing compared the page to anything executable.
//
// So: every fenced `kova` block under "### Use trees:" must be one of those
// files, in order. Comments and blank lines are ignored on both sides -- the
// README annotates lines, the fixtures have header comments -- but every
// statement has to match.
func TestReadmeUseTreeExampleIsTheAcceptanceProgram(t *testing.T) {
	blocks := useTreeBlocks(t)
	requireBlockIs(t, "first", blocks[0], filepath.Join("tests", "acceptance",
		"program5_use_tree", "main.kova"))
}

// TestReadmeUseTreeFacadeSnippetIsTheAcceptanceModule pins the *second* block:
// the one-line `facade.kova` the page says "is what makes the second line
// work". It was unguarded, so it could have drifted to a path that does not
// re-export anything while the entry-module guard stayed green.
func TestReadmeUseTreeFacadeSnippetIsTheAcceptanceModule(t *testing.T) {
	blocks := useTreeBlocks(t)
	requireBlockIs(t, "second", blocks[1], filepath.Join("tests", "acceptance",
		"program5_use_tree", "facade.kova"))
}

// useTreeBlocks returns the code lines of every fenced `kova` block in README's
// "### Use trees:" section. The count is checked rather than assumed: a new
// snippet is a new claim about what compiles, so adding one has to add a guard
// instead of quietly joining the page.
func useTreeBlocks(t *testing.T) [][]string {
	t.Helper()
	root := repoRoot(t)
	readme, err := os.ReadFile(filepath.Join(root, "README.md"))
	if err != nil {
		t.Fatalf("read README.md: %v", err)
	}
	section := sectionAfter(t, string(readme), "### Use trees:")
	blocks := fencedKovaBlocks(section)
	const want = 2
	if len(blocks) != want {
		t.Fatalf("README's \"### Use trees:\" section has %d ```kova blocks, want %d.\n"+
			"Each block is a claim that the documented code compiles: make the new one a "+
			"fixture the suites run and add a guard for it beside the two that exist "+
			"(tests/acceptance/program5_use_tree/main.kova, .../facade.kova).",
			len(blocks), want)
	}
	return blocks
}

// requireBlockIs fails unless the README block is the file at rel, statement by
// statement.
func requireBlockIs(t *testing.T, which string, block []string, rel string) {
	t.Helper()
	if len(block) == 0 {
		t.Fatalf("README's %s Use-trees ```kova block is empty", which)
	}
	root := repoRoot(t)
	src, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	want := codeLines(string(src))
	if strings.Join(block, "\n") != strings.Join(want, "\n") {
		t.Fatalf("README's %s Use-trees block is not %s.\n"+
			"README block:\n%s\n\nfixture:\n%s\n\n"+
			"Update both together: the example is only documentation if it is the code the suite runs.",
			which, filepath.ToSlash(rel), strings.Join(block, "\n"), strings.Join(want, "\n"))
	}
}

// sectionAfter returns md from marker up to the next heading of the same or a
// higher level, so a block belonging to the *following* subsection is never
// mistaken for one of this section's.
func sectionAfter(t *testing.T, md, marker string) string {
	t.Helper()
	i := strings.Index(md, marker)
	if i < 0 {
		t.Fatalf("README.md has no %q heading", marker)
	}
	rest := md[i+len(marker):]
	for _, next := range []string{"\n## ", "\n### "} {
		if j := strings.Index(rest, next); j >= 0 {
			rest = rest[:j]
		}
	}
	return rest
}

// fencedKovaBlocks returns the code lines of each ```kova block in s, in order.
func fencedKovaBlocks(s string) [][]string {
	var out [][]string
	for {
		open := strings.Index(s, "```kova\n")
		if open < 0 {
			return out
		}
		s = s[open+len("```kova\n"):]
		end := strings.Index(s, "```")
		if end < 0 {
			return out
		}
		out = append(out, codeLines(s[:end]))
		s = s[end+len("```"):]
	}
}

// codeLines drops blank lines and comments, and the trailing annotation a
// documentation line may carry after "//". A `//` inside a string literal is a
// comment only if it is preceded by whitespace, which is the spelling the
// README uses ("...;   // note"), so string contents survive.
func codeLines(s string) []string {
	out := make([]string, 0, 32)
	for _, raw := range strings.Split(s, "\n") {
		line := strings.TrimRight(raw, " \t")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "//") {
			continue
		}
		for _, sep := range []string{" // ", "\t// "} {
			if j := strings.Index(line, sep); j >= 0 {
				line = strings.TrimRight(line[:j], " \t")
				break
			}
		}
		out = append(out, line)
	}
	return out
}
