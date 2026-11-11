// Front-end parity, binary-expression span half.
//
// stage-0 does not build a binary expression's base from the first token of its
// left operand's *text*. It builds it with spanFromExpr(left), which reads
// left.Span().Start, and every postfix node's own span starts at its operator
// token: a CallExpr at its `(`, a FieldExpr at its `.`, an IndexExpr at its `[`
// (pkg/parser's applyPostfix uses spanFrom(the operator token)). So
//
//	fc() + 1     the BinaryExpr base starts at `(`, not at `f`
//	p.n + 1      at `.`, not at `p`
//	a[0] + 2     at `[`, not at `a`
//
// and for a chain `a + b + 4` the inner node starts at `a` while the outer one
// starts where the inner one does.
//
// compiler/parser.kova used to take that start from the position of the token it
// had recorded last (an `lstart()` helper), which agrees with the node only for
// the productions that pass through mk/mkp. It now reads the node itself through
// expr_start (span_of_expr(e).start), so this test pins two things at once: the
// byte diff against stage-0 for a program that spells each postfix-left shape,
// and the span property itself, read out of the dump, so a change that went back
// to the ambient position cannot pass by agreeing with itself.
package harness

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/frontdump"
)

// binarySpanProgram spells each shape whose base start the rule decides: a call,
// a field access, an indexing, a plain identifier and a chain on the left of a
// binary operator -- plus the two shapes that decide whether the start comes from
// the left *node* rather than from the position of the last token the parser
// consumed: a `match` and an `if` on the left. Those two build their node with a
// plain `base_from(start)` after the body has been parsed, so an ambient-position
// rule lands *inside* the body while a node-reading rule lands on the keyword.
const binarySpanProgram = `fn fc() -> i32 { return 1 }

struct P { n: i32 }

fn over_call() -> i32 { return fc() + 1 }

fn over_field(p: P) -> i32 { return p.n + 1 }

fn over_index(a: [i32; 2]) -> i32 { return a[0] + 2 }

fn over_ident(a: i32) -> i32 { return a + 3 }

fn chained(a: i32, b: i32) -> i32 { return a + b + 4 }

fn over_match(a: i32) -> i32 {
    return match a {
        1 => 2,
        _ => 3,
    } + 10
}

fn over_if(a: i32) -> i32 { return if a > 0 { 1 } else { 2 } + 20 }

fn main() -> i32 {
    let xs: [i32; 2] = [5, 6]
    let p = P { n: 7 }
    return over_call() + over_field(p) + over_index(xs) + over_ident(1) + chained(2, 3) + over_match(1) + over_if(2)
}
`

// binaryBaseStarts collects the source offset each BinaryExpr base starts at, by
// reading the three lines a dump emits for a node's base:
//
//	BinaryExpr
//	    Base:
//	            Base
//	                S: 5:34-5:41@83-90
func binaryBaseStarts(t *testing.T, dump string) []int {
	t.Helper()
	lines := strings.Split(dump, "\n")
	var starts []int
	for i, line := range lines {
		if strings.TrimSpace(line) != "BinaryExpr" {
			continue
		}
		for j := i + 1; j < len(lines) && j <= i+4; j++ {
			l := strings.TrimSpace(lines[j])
			at := strings.Index(l, "@")
			if !strings.HasPrefix(l, "S: ") || at < 0 {
				continue
			}
			rest := l[at+1:]
			dash := strings.Index(rest, "-")
			if dash < 0 {
				t.Fatalf("unparsable span line %q", l)
			}
			n, err := strconv.Atoi(rest[:dash])
			if err != nil {
				t.Fatalf("unparsable span offset in %q: %v", l, err)
			}
			starts = append(starts, n)
			break
		}
	}
	return starts
}

func TestFrontendParityBinarySpans(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	dir := t.TempDir()
	src := filepath.Join(dir, "binspans.kova")
	if err := os.WriteFile(src, []byte(binarySpanProgram), 0o644); err != nil {
		t.Fatalf("writing the binary-span fixture failed: %v", err)
	}

	dumpFor := func(mode string) string {
		t.Helper()
		want, err := frontdump.Block(mode, src)
		if err != nil {
			t.Fatalf("the reference front end cannot render the fixture in mode %q: %v", mode, err)
		}
		cmd := exec.Command(driver)
		cmd.Stdin = strings.NewReader("MODE " + mode + "\n" + src + "\n")
		cmd.Env = cleanEnv("KOVA_STD=" + filepath.Join(root, "std"))
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("the Kova parser refused a program it claims (mode %q): %v\nstderr:\n%s",
				mode, err, stderr.String())
		}
		compareParity(t, paritySplitLines(want), paritySplitLines(stdout.String()), 1)
		return stdout.String()
	}

	both := dumpFor("both")
	dumpFor("ast")

	// The offsets come from the fixture's own text, so editing the program moves
	// the expectation with it instead of leaving a stale literal behind.
	offsetOf := func(s string) int {
		t.Helper()
		i := strings.Index(binarySpanProgram, s)
		if i < 0 {
			t.Fatalf("the fixture no longer contains %q", s)
		}
		return i
	}

	cases := []struct {
		shape    string
		want     int
		notStart int // the left operand's first token: never a binary base start
	}{
		{"a call: `fc() + 1` starts at its `(`", offsetOf("fc() + 1") + 2, offsetOf("fc() + 1")},
		{"a field access: `p.n + 1` starts at its `.`", offsetOf("p.n + 1") + 1, offsetOf("p.n + 1")},
		{"an index: `a[0] + 2` starts at its `[`", offsetOf("a[0] + 2") + 1, offsetOf("a[0] + 2")},
		{"a plain identifier: `a + 3` starts at the identifier", offsetOf("a + 3"), -1},
		// These two are the shapes that tell the two rules apart. `match` and `if`
		// build their node after parsing the body, so a rule that reads the last
		// consumed token's position anchors the binary expression *inside* the body
		// (`1 => 2`'s `1`, the then-block's `1`) while stage-0 anchors it on the
		// keyword -- which is what the left node's own span start is.
		{"a match: `match a { .. } + 10` starts at `match`", offsetOf("match a {"), offsetOf("1 => 2")},
		{"an if: `if a > 0 { 1 } else { 2 } + 20` starts at `if`", offsetOf("if a > 0"), offsetOf("{ 1 } else") + 2},
	}

	starts := binaryBaseStarts(t, both)
	if len(starts) < 6 {
		t.Fatalf("the dump holds %d BinaryExpr nodes, want at least 6: the span assertions would be vacuous", len(starts))
	}
	has := func(off int) bool {
		for _, s := range starts {
			if s == off {
				return true
			}
		}
		return false
	}

	for _, c := range cases {
		if !has(c.want) {
			t.Errorf("%s -- no BinaryExpr base starts at offset %d; the dump's bases start at %v",
				c.shape, c.want, starts)
		}
		if c.notStart >= 0 && has(c.notStart) {
			t.Errorf("%s -- but a BinaryExpr base also starts at the left operand's first token (offset %d), which is the ambient-position bug this pins",
				c.shape, c.notStart)
		}
	}

	// A chain: `a + b + 4` has one node starting at `a` (the inner one) and the
	// outer node starting there too, so the offset must be present and the
	// operators must not have become the start of either.
	chain := offsetOf("a + b + 4")
	if !has(chain) {
		t.Errorf("the chained `a + b + 4` produced no BinaryExpr base at the chain's start (offset %d); bases start at %v",
			chain, starts)
	}
}
