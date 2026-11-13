// Front-end parity, interpolation half.
//
// An interpolated f-string is the largest single refusal class the corpus ever
// had: 231 of its 284 refused files at 2b61484, 81% of every refusal, all of
// them refused with "the parser does not cover an interpolated f-string" from
// one arm in parse_primary. Nothing else in the corpus came close, and the arm
// was the last thing standing between the parser and two thirds of the language
// the fixtures actually write.
//
// What makes it worth its own pinned fixture is that this production is the only
// one in the parser that *re-enters the lexer*. The body of `{...}` is not a
// token of the file: stage-0 re-lexes it from the file at the body's recorded
// offset so that a diagnostic inside it names the line the reader wrote, and
// this port does the same through lexer::tk_push/lex_range/tk_pop. Three things
// follow, and none of them is visible by parsing the file successfully:
//
//   - every InterpPart.Span is the *whole* token's span, not the part's own, so
//     a part built with the body's span would still parse and would still dump;
//   - an absent format spec carries the zero span 0:0-0:0@0-0 while a present
//     one carries the span of the spec bytes, which are not a token either;
//   - the body's offsets are file offsets, so the expression inside `f"{a}{b}"`
//     has to dump at the column of its own `b`, not at the f-string's quote.
//
// This test therefore compares the whole `MODE both` block byte for byte against
// stage-0 and then asserts the parts of the shape a byte diff of a *different*
// grammar bug would not notice: the node count, both format spellings, the
// collapsed `{{`/`}}` run and the zero format span.
//
// Two guards live in the production rather than here, because they are refusals
// and stage-0 accepts the files: a literal run whose decode spells a brace
// (`\{`, `\x7B`, `\u{7B}`) and a body holding a backslash outside a nested
// quoted literal. stage-0 scans the token's *decoded* value; this scans the
// file's bytes, so in exactly those two cases the body it would re-lex is not
// the body stage-0 re-lexed. A refusal is honest there; a node built from
// different text would not be. The backslash count in the corpus is 7 files of
// 231, and compiler/PARITY.md records what happened to them.
package harness

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/frontdump"
)

// interpGrammarProgram writes one f-string per form the corpus uses, in the
// shapes the acceptance criteria name: a literal run on both sides of a body,
// a real spec (`:08x`, `:>10.2f`), two adjacent bodies with no literal between
// them, a body holding a struct literal (nested braces, so the depth scan and
// not the first `}` finds the end), an escaped `{{`/`}}` pair in a literal run,
// and a body whose `::` must not be mistaken for a format separator.
const interpGrammarProgram = `// f-strings, one per form the corpus writes.
struct Sample {
    id: i32,
}

fn describe(s: Sample) -> String {
    return f"sample {s.id}"
}

fn main() {
    let n: i32 = 7;
    let x: f64 = 3.5;
    let a: i32 = 1;
    let b: i32 = 2;
    println(f"a{n}b")
    println(f"{n:08x}")
    println(f"{x:>10.2f}")
    println(f"{a}{b}")
    println(f"{describe(Sample { id: 9 })}")
    println(f"braces={{n}} is {n}")
    println(f"{io::eof()}")
}
`

func TestFrontendParityInterpStrings(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	dir := t.TempDir()
	src := filepath.Join(dir, "interp.kova")
	if err := os.WriteFile(src, []byte(interpGrammarProgram), 0o644); err != nil {
		t.Fatalf("writing the f-string fixture failed: %v", err)
	}

	want, err := frontdump.Block("both", src)
	if err != nil {
		t.Fatalf("the reference front end cannot render the f-string fixture: %v", err)
	}

	cmd := exec.Command(driver)
	cmd.Stdin = strings.NewReader("MODE both\n" + src + "\n")
	cmd.Env = cleanEnv("KOVA_STD=" + filepath.Join(root, "std"))
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("the Kova parser refused the f-string fixture, which is inside the grammar it claims (%v)\nstderr:\n%s", err, stderr.String())
	}
	got := stdout.String()
	compareParity(t, paritySplitLines(want), paritySplitLines(got), 1)

	// The dump must actually hold the nodes, so a change that quietly turned
	// every f-string back into a plain string literal cannot pass by agreeing
	// with itself. The dump names a node twice (the enum variant, then the
	// payload struct), so the assertion is on the parts, which are unique to an
	// InterpString, and on both halves of a part existing at all.
	if n := strings.Count(got, "InterpPart\n"); n == 0 {
		t.Errorf("the dump holds no InterpPart, so no f-string was built:\n%s", got)
	}
	for _, half := range []string{"IsExpr: true", "IsExpr: false"} {
		if !strings.Contains(got, half) {
			t.Errorf("the dump has no %s part, so the fixture is not exercising that half:\n%s", half, got)
		}
	}
	// A format spec is kept verbatim, after the ':' the separator search found,
	// and the `::` of `io::eof()` is not one.
	for _, spec := range []string{`Format: "08x"`, `Format: ">10.2f"`, `Format: ""`} {
		if !strings.Contains(got, spec) {
			t.Errorf("the dump has no %s, so the fixture is not exercising that split:\n%s", spec, got)
		}
	}
	// `{{`/`}}` collapse to one brace, and the rest of the run survives.
	if !strings.Contains(got, `Text: "braces={n} is "`) {
		t.Errorf("the escaped `{{n}}` run did not decode to `braces={n} is `:\n%s", got)
	}
	// A part with no spec carries the zero span; a part with one carries the
	// span of the spec's own bytes, which is not a token of its own.
	if !strings.Contains(got, "FormatSpan: 0:0-0:0@0-0") {
		t.Errorf("no part carries the zero format span:\n%s", got)
	}
	if strings.Count(got, "FormatSpan: 0:0-0:0@0-0") == strings.Count(got, "FormatSpan: ") {
		t.Errorf("every format span is zero, so the spec's own bytes are not placed:\n%s", got)
	}
}
