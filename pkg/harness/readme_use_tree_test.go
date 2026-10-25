package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The Standard Library -> "Use trees" section of README.md shows a program, and
// that program is `tests/acceptance/program5_use_tree/main.kova`, which the
// acceptance suite compiles, links and runs. Claiming the two are the same code
// is only worth anything if something checks it: the example that shipped with
// the first cut of p2-01 was
//
//	use std::{io::{self, Read}, collections::HashMap as Map};
//
// which the compiler *rejects* -- `std::io` has no `Read` item, and `HashMap`
// is a built-in the same page says is not importable. A reader following the
// documentation got two E-USE-UNRESOLVED errors, and no test noticed because
// nothing compared the page to anything executable.
//
// So: the fenced `kova` block under "### Use trees:" must be the acceptance
// program's code. Comments and blank lines are ignored on both sides -- the
// README annotates lines, the fixture has a header comment -- but every
// statement has to match, in order.
func TestReadmeUseTreeExampleIsTheAcceptanceProgram(t *testing.T) {
	root := repoRoot(t)
	readme, err := os.ReadFile(filepath.Join(root, "README.md"))
	if err != nil {
		t.Fatalf("read README.md: %v", err)
	}
	block := fencedKovaBlockAfter(t, string(readme), "### Use trees:")
	if len(block) == 0 {
		t.Fatal("README's \"### Use trees:\" section has no ```kova block")
	}

	src, err := os.ReadFile(filepath.Join(root, "tests", "acceptance",
		"program5_use_tree", "main.kova"))
	if err != nil {
		t.Fatalf("read the acceptance fixture: %v", err)
	}
	want := codeLines(string(src))

	if strings.Join(block, "\n") != strings.Join(want, "\n") {
		t.Fatalf("README's Use-trees example is not the acceptance program.\n"+
			"README block:\n%s\n\nacceptance fixture (tests/acceptance/program5_use_tree/main.kova):\n%s\n\n"+
			"Update both together: the example is only documentation if it is the program the suite runs.",
			strings.Join(block, "\n"), strings.Join(want, "\n"))
	}
}

// fencedKovaBlockAfter returns the code lines of the first ```kova fenced block
// that appears after marker in md.
func fencedKovaBlockAfter(t *testing.T, md, marker string) []string {
	t.Helper()
	i := strings.Index(md, marker)
	if i < 0 {
		t.Fatalf("README.md has no %q heading", marker)
	}
	rest := md[i:]
	open := strings.Index(rest, "```kova\n")
	if open < 0 {
		return nil
	}
	rest = rest[open+len("```kova\n"):]
	end := strings.Index(rest, "```")
	if end < 0 {
		t.Fatalf("README.md: unterminated ```kova block after %q", marker)
	}
	return codeLines(rest[:end])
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
