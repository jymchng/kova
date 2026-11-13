// The interpolation body offsets against stage-0.
//
// An f-string token is opaque: its text is escape-processed, so an index into it
// is not an offset into the file, and pkg/parser re-lexes each `{...}` body from
// the file at the offset pkg/lexer records in `Token.BodyOffsets`. compiler/
// lexer.kova now records the same table (bg_pend/bg_commit, read through
// tk_body_count/tk_body_off), and compiler/bodymap.kova prints it: the bodies of
// every f-string token, and the tokens each body lexes to when re-read in place.
//
// Two things can go wrong here and neither shows up in `MODE tokens`:
//
//   - a body offset one byte off. The body still lexes - to a token stream whose
//     every span has silently moved - so `MODE tokens` is byte-identical to
//     stage-0 while `MODE both` dumps an `InterpPart` whose expression is not the
//     one the reader wrote. TestFrontendParityTokens cannot see this because it
//     never reads the table.
//   - a body offset recorded for the wrong token, or a count that rolls one
//     token's bodies into its neighbour's.
//
// So this test asks stage-0 directly, twice: pkg/lexer's `Token.BodyOffsets` for
// the offsets, and pkg/lexer over a sub-source (source.NewSub, the same
// constructor pkg/parser uses) for the body's own token kinds and spans.
package harness

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
	"github.com/kova/kova-compiler/pkg/lexer"
	"github.com/kova/kova-compiler/pkg/source"
)

// interpBodyDriverPath is the Kova side: it lexes each path from stdin and
// prints the recorded bodies plus each body re-lexed in place.
const interpBodyDriverPath = "compiler/bodymap.kova"

// interpBodyFixtures is the curated list, and the three shapes the goal names
// each have to be in it: a nested brace (a struct literal or a call inside the
// body), a `:` format spec, and an escaped `{{` / `}}` brace. The test measures
// that coverage from stage-0's own answer below rather than trusting this list.
var interpBodyFixtures = []struct {
	Path string
	Why  string
}{
	{"tests/integration/test_interp_format_spec.kova",
		"twelve f-strings carrying every format-spec shape (`{n:02x}`, `{n:>8}`, `{f:>10.3f}`, `{n:>}`, a `::` path in `{io::eof()}`-style bodies) plus `{{n}}` escaped braces, so one token has four bodies and the bodies contain `:` tokens that must not be mistaken for the end of the expression"},
	{"tests/integration/test_interp_nested_string_literal.kova",
		"bodies holding quoted literals with braces and colons inside them (`{byte_len(\"{k}\")}`, `{is_colon('}')}`), which is the case where a scan that does not skip a quoted region ends the body at the wrong `}`"},
	{"tests/acceptance/ergonomics_where_clauses.kova",
		"a body holding a nested brace: a struct literal `{describe(Sample { id: 9, w: 4 })}`, so the body's closing brace is not the first `}` after its opening one"},
}

// interpDriver builds the Kova CLI and then compiler/bodymap.kova with it.
func interpDriver(t *testing.T) string {
	t.Helper()
	requireTool(t, "go", "gcc", "llc-19")
	if testing.Short() {
		t.Skip("the interpolation-body comparison builds the CLI and the driver; skipped in -short mode")
	}
	root := repoRoot(t)
	bin := filepath.Join(t.TempDir(), "kova")
	buildCLI(t, bin, true)
	src := filepath.Join(root, interpBodyDriverPath)
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("driver %s is missing: %v", interpBodyDriverPath, err)
	}
	driver := filepath.Join(t.TempDir(), "bodymap")
	out, err := runIn(t, t.TempDir(), cleanEnv("KOVA_STD="), bin, "build", src, "-o", driver)
	if err != nil {
		t.Fatalf("building %s failed: %v\n%s", interpBodyDriverPath, err, out)
	}
	return driver
}

// tokenLine renders one token the way both sides print it: the protocol's
// `t <span> <KIND>`, with the six span fields stage-0 puts in Span.
func tokenLine(kind string, sp diagnostics.Span) string {
	return fmt.Sprintf("t %d:%d-%d:%d@%d-%d %s",
		sp.Start.Line, sp.Start.Column, sp.End.Line, sp.End.Column,
		sp.Start.Offset, sp.End.Offset, kind)
}

// interpBodyEnd returns the offset of the `}` that closes the body whose text
// starts at `from`, or -1 when the body is unterminated.
//
// This is the same scan compiler/bodymap.kova's body_end does, and it is the
// only thing in this test that is not pure stage-0: the reference records where
// each body *starts* (Token.BodyOffsets) but not where it ends, so the range to
// re-lex has to be found. It is written from the file's bytes - escapes and
// quoted regions skipped - because that is what the lexer sees when it scans the
// f-string itself.
func interpBodyEnd(content string, from int) int {
	depth := 1
	i := from
	for i < len(content) {
		switch content[i] {
		case '\\':
			// An escape outside a quoted region: the escaped byte cannot open
			// one (`f"q={f(\"a:b\")}"`).
			i += 2
			continue
		case '"', '\'':
			quote := content[i]
			i++
			for i < len(content) {
				if content[i] == '\\' {
					i += 2
					continue
				}
				c := content[i]
				i++
				if c == quote {
					break
				}
			}
			continue
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		}
		i++
	}
	return -1
}

// interpBodiesOfFile is stage-0's answer for one file: the body offsets of every
// f-string token, in token order, and the tokens each body re-lexes to.
type interpBodiesOfFile struct {
	// Lines is the whole expected block for the file, in the driver's order:
	// every `B`/`O` line first, then every `R` and its `t` lines.
	Lines []string
	// Bodies is the number of bodies recorded across the file.
	Bodies int
	// TokensWithBodies is how many tokens carry at least one body.
	TokensWithBodies int
}

// interpBodiesOf computes stage-0's answer for one file.
//
// `want` is built in the driver's own order - all B/O lines, then all R/t lines -
// so a divergence is reported against the line that produced it rather than
// against a re-sorted view of both sides.
func interpBodiesOf(t *testing.T, path string) (interpBodiesOfFile, string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	content := string(data)
	sf := source.New(path, content)
	toks := lexer.New(sf, diagnostics.NewBag()).Lex()

	var out interpBodiesOfFile
	for i, tk := range toks {
		if len(tk.BodyOffsets) == 0 {
			continue
		}
		out.TokensWithBodies++
		out.Bodies += len(tk.BodyOffsets)
		out.Lines = append(out.Lines, fmt.Sprintf("B %d %d", i, len(tk.BodyOffsets)))
		for k, off := range tk.BodyOffsets {
			// The recorded offset is the body's opening `{`, which is the one
			// thing about it this test can check without trusting the driver.
			if off < 0 || off >= len(content) || content[off] != '{' {
				t.Fatalf("%s: stage-0 recorded body %d of token %d at offset %d, which is not a `{`", path, k, i, off)
			}
			out.Lines = append(out.Lines, fmt.Sprintf("O %d %d %d", i, k, off))
		}
	}

	for i, tk := range toks {
		for k, off := range tk.BodyOffsets {
			end := interpBodyEnd(content, off+1)
			var body []string
			if end > off+1 {
				// The body is a range of *this* file, not a compilation unit of
				// its own, so it is re-read through a sub-source exactly as
				// pkg/parser does: the tokens then carry the line and column the
				// reader sees, not positions in a detached copy.
				sub := source.NewSub(sf, off+1, content[off+1:end])
				for _, bt := range lexer.New(sub, diagnostics.NewBag()).Lex() {
					body = append(body, tokenLine(bt.Kind.String(), bt.Span))
				}
			}
			out.Lines = append(out.Lines, fmt.Sprintf("R %d %d %d", i, k, len(body)))
			out.Lines = append(out.Lines, body...)
		}
	}
	return out, content
}

// TestInterpBodyOffsetsMatchStage0 is the goal's test: the bodies the Kova lexer
// records are stage-0's bodies, and each one re-lexes to stage-0's tokens.
func TestInterpBodyOffsetsMatchStage0(t *testing.T) {
	root := repoRoot(t)
	driver := interpDriver(t)

	type fileCase struct {
		rel  string
		abs  string
		want interpBodiesOfFile
		body string // for the coverage accounting below
	}
	cases := make([]fileCase, 0, len(interpBodyFixtures))
	for _, f := range interpBodyFixtures {
		if strings.TrimSpace(f.Why) == "" {
			t.Fatalf("fixture %s is listed without a reason; the list is meant to say what each file proves", f.Path)
		}
		abs := filepath.Join(root, f.Path)
		if _, err := os.Stat(abs); err != nil {
			t.Fatalf("curated fixture %s is missing: %v", f.Path, err)
		}
		want, content := interpBodiesOf(t, abs)
		cases = append(cases, fileCase{rel: f.Path, abs: abs, want: want, body: content})
	}

	// The three shapes the goal names have to be covered by the list, measured
	// rather than asserted by the fixture names: an escaped `{{`, a body with a
	// `:` in it (a format spec), and a body with a nested `{`.
	var escaped, spec, nested int
	for _, c := range cases {
		if strings.Contains(c.body, "{{") {
			escaped++
		}
		for _, l := range c.want.Lines {
			if !strings.HasPrefix(l, "t ") {
				continue
			}
			fields := strings.Fields(l)
			if len(fields) < 3 {
				continue
			}
			switch fields[2] {
			case ":":
				spec++
			case "{":
				nested++
			}
		}
	}
	total := 0
	withBodies := 0
	for _, c := range cases {
		total += c.want.Bodies
		withBodies += c.want.TokensWithBodies
	}
	if total < 20 || withBodies < 10 {
		t.Fatalf("only %d bodies over %d tokens in the curated list; the comparison would be vacuous", total, withBodies)
	}
	if escaped == 0 {
		t.Fatalf("no curated fixture contains an escaped `{{` brace: the escape case is not covered")
	}
	if spec == 0 {
		t.Fatalf("no re-lexed body contains a `:` token: the format-spec case is not covered")
	}
	if nested == 0 {
		t.Fatalf("no re-lexed body contains a `{` token: the nested-brace case is not covered")
	}

	// The Kova front end's answer, one block per path.
	abs := make([]string, len(cases))
	for i, c := range cases {
		abs[i] = c.abs
	}
	cmd := exec.Command(driver)
	cmd.Stdin = strings.NewReader(strings.Join(abs, "\n") + "\n")
	cmd.Env = cleanEnv("KOVA_STD=" + filepath.Join(root, "std"))
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("the interpolation-body driver failed: %v\nstderr:\n%s", err, stderr.String())
	}

	blocks := map[string][]string{}
	var order []string
	cur := ""
	for _, l := range strings.Split(stdout.String(), "\n") {
		if strings.HasPrefix(l, "@@FILE ") {
			cur = strings.TrimPrefix(l, "@@FILE ")
			order = append(order, cur)
			continue
		}
		if cur != "" && l != "" {
			blocks[cur] = append(blocks[cur], l)
		}
	}
	if len(order) != len(abs) {
		t.Fatalf("the driver reported %d files, expected %d", len(order), len(abs))
	}

	for _, c := range cases {
		got := blocks[c.abs]
		want := c.want.Lines
		limit := len(want)
		if len(got) < limit {
			limit = len(got)
		}
		for j := 0; j < limit; j++ {
			if want[j] == got[j] {
				continue
			}
			file, bodyLine := parityBlockOf(want, j)
			_ = file
			t.Fatalf("%s: the recorded interpolation bodies diverge from stage-0\n  line:      %d of that file's block%s\n  stage-0:   %q\n  stage-1:   %q",
				c.rel, bodyLine, interpBodyContext(want[j]), want[j], got[j])
		}
		if len(want) != len(got) {
			short, other := "stage-1", "stage-0"
			shortLines, otherLines := got, want
			if len(got) > len(want) {
				short, other = "stage-0", "stage-1"
				shortLines, otherLines = want, got
			}
			t.Fatalf("%s: %s stops after %d lines, %s has %d: the body tables differ from line %d on\n  %s has nothing; %s has %q",
				c.rel, short, len(shortLines), other, len(otherLines), limit, short, other, otherLines[limit])
		}
	}
	t.Logf("compared %d bodies over %d f-string tokens of %d fixtures", total, withBodies, len(cases))
}

// interpBodyContext names the token and body a diverging line belongs to, so a
// failure says which body moved rather than which line number of the block.
func interpBodyContext(line string) string {
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return ""
	}
	switch fields[0] {
	case "B":
		return fmt.Sprintf(" (token %s: %s bodies)", fields[1], fields[2])
	case "O":
		if len(fields) >= 4 {
			return fmt.Sprintf(" (token %s, body %s, offset %s)", fields[1], fields[2], fields[3])
		}
	case "R":
		if len(fields) >= 4 {
			n, _ := strconv.Atoi(fields[3])
			return fmt.Sprintf(" (token %s, body %s: %d tokens)", fields[1], fields[2], n)
		}
	case "t":
		return " (a token of a re-lexed body)"
	}
	return ""
}
