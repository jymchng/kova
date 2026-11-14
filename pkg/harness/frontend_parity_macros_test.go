// Front-end parity, macro-body half.
//
// `parse_macro_def` in compiler/parser.kova had always set `ps_in_macro` around a
// definition's body and the static's own comment had always said that
// parse_primary reads `$name` when it is set -- but parse_primary had no `$` arm
// at all, so every macro *body* fell through to `refuse("this expression")`
// while the declaration and the `name!(...)` invocation both parsed. That is why
// eight corpus fixtures were refused for their bodies alone. The arm that closed
// it is stage-0's OpDollar dispatch, which has three shapes and is therefore what
// this test pins:
//
//	in a body, `$name`             -> Ident (a substitution variable)
//	in a body, `$($name ...)sep*`  -> MacroRepeatExpr, `*` or `+` marker
//	outside,   `$name!(args)`      -> MacroCallExpr
//
// The spans are the reason a dump comparison is needed rather than an exit-code
// check: stage-0 spans a substitution Ident from the `$` to the *start of the
// following token* (`$a + $b` dumps `$a` as 3:5-3:8, not 3:5-3:7), spans a
// repetition from the outer `$` to whatever follows its marker, and spans the
// `$name!(...)` call from the `$` rather than from the name. A parser that read
// the `$` as punctuation and dumped the bare name would exit 0 and differ.
//
// The repetition *template* is stage-0's `parseAddFrom` loop over the captured
// variable (`continuePostfix` -> `continueBinaryFrom` -> `parseAddFrom`), so a
// template may carry `+`/`-` links and nothing looser; `[$($x + 1),*]` is in the
// fixture for exactly that. The two markers are `*` and `+`, and since both build
// the same node (stage-0's MacroRepeatExpr records Var, Separator and Body only)
// the `+` spelling is pinned by the parse succeeding and by the node counts, not
// by a field of its own.
//
// The `$name!(args)` shape is written in the fixture even though it is odd
// source: it is the one place the `$`-start base of a MacroCallExpr can be
// observed, and it shares `parse_macro_call_tail` with the ordinary
// `name!(args)` spelling, so a change that re-started that base at the name
// fails here.
package harness

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/frontdump"
)

// macroBodyProgram is the source both sides parse. It spells every shape the
// `$` arm owns once: `$a + $b`, a `,`-separated `*` repetition, a `,`-separated
// `+` repetition, a repetition whose template carries an addition, a block body
// (which is where `$a` appears twice against a caller-side `tmp`, the hygiene
// shape) and a `$name!(...)` invocation.
const macroBodyProgram = `// Macro bodies: substitution variables and repetition.
macro add_em($a:expr, $b:expr) {
    $a + $b
}

macro tup($($x:expr),*) {
    ($($x),*)
}

macro arr($($x:expr),+) {
    [$($x),+]
}

macro scaled($($x:expr),*) {
    [$($x + 1),*]
}

macro blocky($a:expr) {
    {
        let tmp = $a + $a
        tmp
    }
}

fn main() {
    let s = add_em!(1, 2)
    let t = tup!(10, 20, 30)
    let a = arr!(4, 5)
    let b = scaled!(7, 8)
    let c = blocky!(3)
    let d = $add_em!(9, 10)
    println(f"{s} {t.0} {a[1]} {b[0]} {c} {d}")
}
`

func TestFrontendParityMacroBodies(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	dir := t.TempDir()
	src := filepath.Join(dir, "macro_bodies.kova")
	if err := os.WriteFile(src, []byte(macroBodyProgram), 0o644); err != nil {
		t.Fatalf("writing the macro-body fixture failed: %v", err)
	}

	want, err := frontdump.Block("both", src)
	if err != nil {
		t.Fatalf("the reference front end cannot render the macro-body fixture: %v", err)
	}

	cmd := exec.Command(driver)
	cmd.Stdin = strings.NewReader("MODE both\n" + src + "\n")
	cmd.Env = cleanEnv("KOVA_STD=" + filepath.Join(root, "std"))
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("the Kova parser did not parse a macro body, which is inside the grammar it claims (%v)\nstderr:\n%s", err, stderr.String())
	}
	compareParity(t, paritySplitLines(want), paritySplitLines(stdout.String()), 1)

	got := stdout.String()

	// Node counts first: a body read as something else (a path, a block, a
	// flattening that drops the repetition) can only pass the dump comparison
	// above by agreeing with stage-0, but asserting the counts names the defect
	// when it fails instead of printing a 600-line diff.
	counts := []struct {
		node string
		want int
		why  string
	}{
		{"MacroDef", 5, "one per `macro` declaration (add_em, tup, arr, scaled, blocky)"},
		{"MacroRepeatExpr", 3, "one per `$( ... )` repetition (tup, arr, scaled)"},
		{"MacroCallExpr", 6, "five invocations plus the `$add_em!(...)` spelling"},
		{"MacroParam", 6, "two for add_em, one for each of the other four declarations"},
		{`Separator: ","`, 6, "three repetition params and three repetition bodies"},
	}
	for _, c := range counts {
		if n := strings.Count(got, c.node); n != c.want {
			t.Errorf("the dump has %d %q, want %d (%s):\n%s", n, c.node, c.want, c.why, got)
		}
	}

	// The substitution variable is an Ident spanning from the `$` to the start of
	// the token that follows the name, which is the span rule no exit code can
	// see: `$a` in add_em's body is 3:5-3:8 because `+` starts at 3:8.
	if span := macroSpanAt(t, macroBodyProgram, "$a + $b"); !strings.Contains(got, span) {
		t.Errorf("`$a` in add_em's body is not the Ident stage-0 dumps (%s):\n%s", span, got)
	}
	// Both operands of `$a + $b` are substitutions, so the body is one
	// BinaryExpr with Op "+" and no remaining `$` anywhere in the AST section
	// (the token section prints kind names, so `$` may legitimately appear
	// there).
	if !strings.Contains(got, `Op: "+"`) {
		t.Errorf("add_em's body dumped no `Op: \"+\"` BinaryExpr:\n%s", got)
	}
	if ast := macroASTSection(got); strings.Contains(ast, "${") || strings.Contains(ast, `"$`) {
		t.Errorf("a `$` survived into a dumped name, so a substitution was not read:\n%s", got)
	}

	// The `$name!(...)` call's base starts at the `$`, not at the name: line 31
	// column 13 is the `$` of `$add_em!(9, 10)` and column 14 is the `a`.
	if span := macroStartAt(t, macroBodyProgram, "$add_em!(9, 10)"); !strings.Contains(got, span) {
		t.Errorf("the `$add_em!(...)` call does not start at its `$` (%s):\n%s", span, got)
	}
}

// macroASTSection is the `@AST` part of a driver block, or "" when the block has
// none, so a `$` check can be scoped away from the token section.
func macroASTSection(block string) string {
	if i := strings.Index(block, "@AST"); i >= 0 {
		return block[i:]
	}
	return ""
}

// macroLineCol returns the 1-based line and column of byte offset off in src.
func macroLineCol(t *testing.T, src string, off int) (int, int) {
	t.Helper()
	if off < 0 || off > len(src) {
		t.Fatalf("offset %d is outside a %d-byte program", off, len(src))
	}
	line, start := 1, 0
	for i := 0; i < off; i++ {
		if src[i] == '\n' {
			line++
			start = i + 1
		}
	}
	return line, off - start + 1
}

// macroSpanAt renders the span stage-0 prints for the `$name` substitution at
// the front of needle: it starts at the `$` and ends where the token after the
// name starts, so for "$a + $b" that is the position of the `+`.
func macroSpanAt(t *testing.T, src, needle string) string {
	t.Helper()
	off := strings.Index(src, needle)
	if off < 0 {
		t.Fatalf("the fixture no longer contains %q", needle)
	}
	rel := strings.Index(needle, "+")
	if rel < 0 {
		t.Fatalf("%q has no following `+` to end the substitution span", needle)
	}
	end := off + rel
	sl, sc := macroLineCol(t, src, off)
	el, ec := macroLineCol(t, src, end)
	return fmt.Sprintf("S: %d:%d-%d:%d@%d-%d", sl, sc, el, ec, off, end)
}

// macroStartAt renders the `<line>:<col>-` prefix stage-0 prints for a node that
// begins at the front of needle, so a base that started one byte later (at the
// macro's name instead of its `$`) cannot match.
func macroStartAt(t *testing.T, src, needle string) string {
	t.Helper()
	off := strings.Index(src, needle)
	if off < 0 {
		t.Fatalf("the fixture no longer contains %q", needle)
	}
	line, col := macroLineCol(t, src, off)
	return fmt.Sprintf("S: %d:%d-", line, col)
}
