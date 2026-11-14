// The depth half of the refusal contract: a file nested past this parser's
// stack must be refused, not killed.
//
// compiler/parser.kova is recursive descent and the driver runs on the machine
// stack, so a pathologically nested file exhausts it and the process dies with
// SIGSEGV. Measured before the guard, with a driver built from feb128a, and
// recorded the one way round this file means it everywhere below - the *deepest
// depth that finished*, with a signal at one level more:
//
//	156 nested parenthesised expressions   (a signal at 157)
//	309 nested `!`                         (a signal at 310)
//	361 nested `Vec[..]`                   (a signal at 362)
//	597 nested `match`                     (a signal at 598)
//	627 nested `if`                        (a signal at 628)
//	669 nested blocks                      (a signal at 670)
//
// The death is silent - empty stdout, empty stderr - so
// `scripts/parity-corpus.py` could only report such a file as an unclassified
// `crash`. compiler/PARITY.md and the message of 2b61484 (the commit that added
// the guard) quote the other spelling of the same measurement, the first depth
// that dies (157/310/362/598/628/670); the pairs above are what keeps the two
// from reading as a disagreement, and they are also why every shape in this file
// is built far past its number (2000, or 20 000 chain links) rather than one
// level past it. The boundary belongs to the spelling as much as to the machine:
// re-measured here, a nested `match` finishes at 594 and dies at 595 inside a
// braced arm but dies at 133 as a bare arm expression, an `if` expression in a
// `let` finishes at 624 and dies at 625, and that last level moves by one
// between runs, so a recorded number is a shape-and-headroom-dependent pair
// rather than a constant.
//
// The twenty-thousand-link chains are worse in kind: `a.b.b...` and `1+1+...`
// are parsed by recursions that build one node per link, so a file with a single
// expression depth way past the limit died too.
//
// stage-0 is a Go program with a growable stack and renders all of those files,
// so refusing them is a limitation of the port, not of the grammar - but a
// refusal is a verdict (exit 2 naming PARITY.md, no block on stdout) and a
// SIGSEGV is not. compiler/parser.kova's `deepen` charges one level per
// recursive descent and per chain link and refuses past ps_max_depth; this file
// pins both halves: every deep shape refuses cleanly, and input that is wide
// rather than deep - and moderately nested input - still parses and still
// matches stage-0 byte for byte.
package harness

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/frontdump"
)

// deepNestingCases are the shapes whose recursion the guard has to catch, each
// with the reason it is in the list. The depth is far past every measured
// failure point, so a guard that fires late would die instead of refusing.
var deepNestingCases = []struct {
	Name string
	Why  string
	// Source builds the fixture at the given nesting depth.
	Source func(n int) string
	Depth  int
}{
	{
		Name:  "parens",
		Why:   "the tightest shape measured: 156 nested `(...)` finished and 157 killed the driver, and each level charges two counted levels (expression and unary)",
		Depth: 2000,
		Source: func(n int) string {
			return "fn main() { " + strings.Repeat("(", n) + "1" + strings.Repeat(")", n) + " }\n"
		},
	},
	{
		Name:   "unary",
		Why:    "`!` recurses through parse_unary alone, so a guard placed only on parse_expr would miss it (309 finished, a signal at 310)",
		Depth:  2000,
		Source: func(n int) string { return "fn main() { let x = " + strings.Repeat("!", n) + "true }\n" },
	},
	{
		Name:   "blocks",
		Why:    "nested blocks recurse parse_block into parse_stmt (669 finished, a signal at 670)",
		Depth:  2000,
		Source: func(n int) string { return "fn main() " + strings.Repeat("{", n) + strings.Repeat("}", n) + "\n" },
	},
	{
		Name:  "generic-type",
		Why:   "type arguments recurse parse_type (361 nested `Vec[..]` finished, a signal at 362)",
		Depth: 2000,
		Source: func(n int) string {
			return "fn f(x: " + strings.Repeat("Vec[", n) + "i32" + strings.Repeat("]", n) + ") {}\n"
		},
	},
	{
		Name:   "field-chain",
		Why:    "a postfix chain is one recursive apply_postfix call per link, so depth grows without any nesting in the source; 20 000 links crashed",
		Depth:  20000,
		Source: func(n int) string { return "fn main() { let x = a" + strings.Repeat(".b", n) + " }\n" },
	},
	{
		Name:   "binary-chain",
		Why:    "a binary chain is one `*_tail` recursion per link for the same reason; 20 000 terms crashed",
		Depth:  20000,
		Source: func(n int) string { return "fn main() { let x = " + strings.Repeat("1+", n) + "1 }\n" },
	},
}

// TestFrontendRefusesDeepNesting holds every deep shape to the refusal contract.
func TestFrontendRefusesDeepNesting(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)
	dir := t.TempDir()

	for _, c := range deepNestingCases {
		t.Run(c.Name, func(t *testing.T) {
			if strings.TrimSpace(c.Why) == "" {
				t.Fatalf("shape %s is listed without a reason; the list is meant to say what each one proves", c.Name)
			}
			p := filepath.Join(dir, c.Name+".kova")
			if err := os.WriteFile(p, []byte(c.Source(c.Depth)), 0o644); err != nil {
				t.Fatalf("cannot write the %s fixture: %v", c.Name, err)
			}

			cmd := exec.Command(driver)
			cmd.Stdin = strings.NewReader("MODE both\n" + p + "\n")
			cmd.Env = cleanEnv("KOVA_STD=" + filepath.Join(root, "std"))
			var stdout, stderr bytes.Buffer
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
			err := cmd.Run()

			var exitErr *exec.ExitError
			if err == nil {
				t.Fatalf("%s at depth %d exited 0. It is nested past the limit, so either it parsed - and the limit is too high to protect the stack - or the guard is not reached at all.\nstdout:\n%s",
					c.Name, c.Depth, stdout.String())
			}
			if !errors.As(err, &exitErr) {
				t.Fatalf("%s at depth %d could not be run: %v", c.Name, c.Depth, err)
			}
			if sig := signalOf(exitErr); sig != "" {
				t.Fatalf("%s at depth %d died on %s with empty stdout instead of refusing. `deepen` in compiler/parser.kova has to charge this shape on the way down; a signal is not a verdict.\nstderr:\n%s",
					c.Name, c.Depth, sig, stderr.String())
			}
			if got := exitErr.ExitCode(); got != 2 {
				t.Fatalf("%s at depth %d exited %d; a refusal is exit 2 naming PARITY.md\nstderr:\n%s", c.Name, c.Depth, got, stderr.String())
			}
			if !strings.Contains(stderr.String(), "PARITY.md") {
				t.Fatalf("%s at depth %d refused without naming compiler/PARITY.md:\n%s", c.Name, c.Depth, stderr.String())
			}
			if !strings.Contains(stderr.String(), "nesting deeper than") {
				t.Fatalf("%s at depth %d was refused for some other reason; the message should say the file is nested past the limit:\n%s",
					c.Name, c.Depth, stderr.String())
			}
			if stdout.Len() != 0 {
				t.Fatalf("%s at depth %d printed %d bytes on stdout; a refused file must print nothing, or a partial block could be mistaken for a dump:\n%.400s",
					c.Name, c.Depth, stdout.Len(), stdout.String())
			}
		})
	}
}

// TestFrontendParsesWideAndModeratelyNestedInput is the other half: the depth
// counter is charged per path, not per file, so it must not refuse input that is
// wide (many siblings) or merely nested as deeply as real code goes. Both cases
// are compared with stage-0 byte for byte, so a guard that fired early - or that
// accumulated across siblings - fails here rather than in the corpus, where it
// would look like a parser regression.
func TestFrontendParsesWideAndModeratelyNestedInput(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)
	dir := t.TempDir()

	cases := []struct {
		Name   string
		Why    string
		Source string
	}{
		{
			Name:   "wide_siblings",
			Why:    "20 000 sibling statements in one block: deep in tokens, one level deep in the tree, so the counter must stay flat across siblings",
			Source: "fn main() {\n" + strings.Repeat("x;\n", 20000) + "}\n",
		},
		{
			Name:   "wide_array",
			Why:    "4 000 array elements are siblings too, and each one is its own expression",
			Source: "fn main() { let a = [" + strings.Repeat("1, ", 4000) + "1] }\n",
		},
		{
			Name:   "moderately_nested",
			Why:    "40 nested parenthesised expressions and 40 nested blocks are past anything the corpus writes and well under the limit, so they must still parse exactly as stage-0 renders them",
			Source: "fn main() { " + strings.Repeat("(", 40) + "1" + strings.Repeat(")", 40) + " }\nfn g() " + strings.Repeat("{", 40) + strings.Repeat("}", 40) + "\n",
		},
	}

	var want strings.Builder
	abs := make([]string, 0, len(cases))
	for _, c := range cases {
		if strings.TrimSpace(c.Why) == "" {
			t.Fatalf("case %s is listed without a reason", c.Name)
		}
		p := filepath.Join(dir, c.Name+".kova")
		if err := os.WriteFile(p, []byte(c.Source), 0o644); err != nil {
			t.Fatalf("cannot write %s: %v", c.Name, err)
		}
		block, err := frontdump.Block("both", p)
		if err != nil {
			t.Fatalf("the reference front end cannot render %s: %v", c.Name, err)
		}
		want.WriteString(block)
		abs = append(abs, p)
	}

	cmd := exec.Command(driver)
	cmd.Stdin = strings.NewReader("MODE both\n" + strings.Join(abs, "\n") + "\n")
	cmd.Env = cleanEnv("KOVA_STD=" + filepath.Join(root, "std"))
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("the driver refused wide or moderately nested input (%v), which is inside the limit and must parse.\nstderr:\n%s", err, stderr.String())
	}
	if strings.TrimSpace(stderr.String()) != "" {
		t.Fatalf("the driver wrote to stderr on a clean run:\n%s", stderr.String())
	}
	compareParity(t, paritySplitLines(want.String()), paritySplitLines(stdout.String()), len(abs))
}
