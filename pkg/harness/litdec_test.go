// The literal decoder against stage-0.
//
// compiler/lexer.kova records a token's kind and span but not its value, so
// compiler/parser.kova decodes a literal from the source slice at the token's
// offsets, through compiler/litdec.kova. That makes the decoded value a second
// description of the same bytes - the shape of thing that drifts a byte at a
// time and then dumps a StringLit whose text is almost right.
//
// compiler/litmap.kova decodes every INT, FLOAT, STRING, RAWSTRING and RUNE
// token of a path through litdec and prints the result. This test holds that
// output to the values stage-0 puts in the *same literals*: it dumps each
// fixture through pkg/frontdump, reads the `Raw`/`Value`/`UVal`/`Big` fields of
// the IntLit, FloatLit, StringLit and CharLit nodes in dump order, and compares
// them one for one. Nothing here recomputes an escape or an integer: the only
// question asked is whether the two front ends agree.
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

// litdecDriverPath is the program that prints litdec's decoded values.
const litdecDriverPath = "compiler/litmap.kova"

// literalFixtures is the curated list. Every literal *expression* in these files
// becomes a literal node in stage-0's AST, so the two streams line up one for
// one. A file is left out when a numeric token is not a literal expression - the
// `0` of a tuple field `t.0` is an INT token that no IntLit node corresponds to -
// because the order comparison below would then be comparing different things.
var literalFixtures = []struct {
	Path string
	Why  string
}{
	{"tests/integration/test_raw_and_byte_strings.kova",
		"raw strings with `#` delimiters, a raw string holding an escape sequence verbatim, a byte string's `\\xNN` escapes, and the empty string"},
	{"tests/integration/test_string_chars.kova",
		"plain string literals, the empty string, and char literals decoded from a single character"},
	{"tests/integration/test_utf8_validation.kova",
		"string literals whose `\\xNN` escapes are deliberately not valid UTF-8"},
	{"tests/integration/test_runtime_str_order_in_kova.kova",
		"every named escape, `\\xNN` for control bytes, and `\\u{...}` - the escapes the decoder used to refuse"},
	{"tests/integration/test_int_lit_u64_into_i64.kova",
		"integer literals above i64::MAX, where the AST keeps the magnitude unsigned and sets the Big flag"},
	{"tests/integration/e2e_binary_io.kova",
		"a string literal with an embedded NUL (`AB\\x00CD`)"},
	{"tests/integration/test_int_suffix_types.kova",
		"decimal, hex, octal and binary integer literals each carrying a type suffix"},
	{"tests/integration/test_float_literal_whole_number.kova",
		"float literals in every spelling the lexer accepts - whole numbers, `f32`/`f64` suffixes, exponent range, and a non-representable f32 value - with no f-string in the file, so every FLOAT token is a literal node"},
}

// litdecDriver builds the Kova CLI and then compiler/litmap.kova with it.
func litdecDriver(t *testing.T) string {
	t.Helper()
	requireTool(t, "go", "gcc", "llc-19")
	if testing.Short() {
		t.Skip("the literal-decoder comparison builds the CLI and the driver; skipped in -short mode")
	}
	root := repoRoot(t)
	bin := filepath.Join(t.TempDir(), "kova")
	buildCLI(t, bin, true)
	src := filepath.Join(root, litdecDriverPath)
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("driver %s is missing: %v", litdecDriverPath, err)
	}
	driver := filepath.Join(t.TempDir(), "litmap")
	out, err := runIn(t, t.TempDir(), cleanEnv("KOVA_STD="), bin, "build", src, "-o", driver)
	if err != nil {
		t.Fatalf("building %s failed: %v\n%s", litdecDriverPath, err, out)
	}
	return driver
}

// dumpLiteral is one literal node read back out of stage-0's dump: the fields
// the dump prints for it, by name, plus a byte string's element list.
type dumpLiteral struct {
	Kind   string
	Fields map[string]string
	Bytes  []byte
}

// dumpLiterals pulls every *distinct* literal node out of a structural dump, in
// document order.
//
// The dump renders a struct as its type name on one line and each field one
// level deeper as `Name: value`, so a node is found by its type-name line and
// its fields are the following lines that are indented further.
//
// A node is deduplicated by its span, because the dump prints a call's resolved
// arguments and its `RawArgs` (the unresolved spelling), so `request[0]` appears
// twice - once under `Args` and once under `RawArgs` - with the same span. Taking
// each span once leaves exactly the literals the lexer produced, in source order,
// which is what the driver's token-order output can be compared against.
func dumpLiterals(block string) []dumpLiteral {
	kinds := map[string]bool{
		"IntLit": true, "FloatLit": true, "StringLit": true, "CharLit": true,
		"ByteStringLit": true,
	}
	var out []dumpLiteral
	seen := map[string]bool{}
	lines := strings.Split(block, "\n")
	for i := 0; i < len(lines); i++ {
		name := strings.TrimSpace(lines[i])
		if !kinds[name] {
			continue
		}
		indent := len(lines[i]) - len(strings.TrimLeft(lines[i], " "))
		lit := dumpLiteral{Kind: name, Fields: map[string]string{}}
		moreBytes := 0
		for j := i + 1; j < len(lines); j++ {
			if strings.TrimSpace(lines[j]) == "" {
				continue
			}
			ind := len(lines[j]) - len(strings.TrimLeft(lines[j], " "))
			if ind <= indent {
				break
			}
			text := strings.TrimSpace(lines[j])
			if moreBytes > 0 {
				// The numbers after `Bytes: [N]` are the element list, one
				// byte per line.
				v, err := strconv.Atoi(text)
				if err == nil {
					lit.Bytes = append(lit.Bytes, byte(v))
					moreBytes--
					continue
				}
			}
			f := strings.SplitN(text, ": ", 2)
			if len(f) != 2 {
				continue
			}
			lit.Fields[f[0]] = f[1]
			if f[0] == "Bytes" {
				// `Bytes: [16]` is the length; the elements follow.
				n := strings.TrimSuffix(strings.TrimPrefix(f[1], "["), "]")
				if count, err := strconv.Atoi(n); err == nil {
					moreBytes = count
				}
			}
		}
		span := lit.Fields["S"]
		if span == "" {
			continue
		}
		if seen[span] {
			continue
		}
		seen[span] = true
		out = append(out, lit)
	}
	return out
}

// litmapLine is one decoded literal from the driver.
type litmapLine struct {
	Kind   string // N, F, S, C
	Token  int
	Text   string // the quoted, escaped text for F and S
	Number uint64 // the magnitude for N, the code point for C
	Signed int64  // the AST's signed value for N
	Big    bool
}

// parseLitmap reads the driver's `N`/`F`/`S`/`C` lines for one file.
func parseLitmap(t *testing.T, lines []string, path string) []litmapLine {
	t.Helper()
	var out []litmapLine
	for _, l := range lines {
		f := strings.SplitN(l, " ", 3)
		if len(f) < 3 {
			t.Fatalf("%s: malformed litdec line %q", path, l)
		}
		tok, err := strconv.Atoi(f[1])
		if err != nil {
			t.Fatalf("%s: litdec line %q has a non-numeric token index", path, l)
		}
		e := litmapLine{Kind: f[0], Token: tok}
		switch f[0] {
		case "N":
			// N <tok> <magnitude> <big> <value>
			nf := strings.SplitN(f[2], " ", 3)
			if len(nf) != 3 {
				t.Fatalf("%s: malformed integer line %q", path, l)
			}
			e.Number, err = strconv.ParseUint(nf[0], 10, 64)
			if err != nil {
				t.Fatalf("%s: integer magnitude %q: %v", path, nf[0], err)
			}
			e.Big = nf[1] == "1"
			e.Signed, err = strconv.ParseInt(nf[2], 10, 64)
			if err != nil {
				t.Fatalf("%s: integer value %q: %v", path, nf[2], err)
			}
		case "C":
			e.Number, err = strconv.ParseUint(f[2], 10, 64)
			if err != nil {
				t.Fatalf("%s: rune value %q: %v", path, f[2], err)
			}
		default:
			// F/S/B: <len> "<escaped text>"
			nf := strings.SplitN(f[2], " ", 2)
			if len(nf) != 2 {
				t.Fatalf("%s: malformed literal line %q", path, l)
			}
			e.Text = strings.TrimSuffix(strings.TrimPrefix(nf[1], "\""), "\"")
		}
		out = append(out, e)
	}
	return out
}

// unescapeProtocol inverts the token protocol's value escaping, which is what
// compiler/litmap.kova writes for a decoded string: `\\`, `\"`, `\n`, `\r`,
// `\t`, printable ASCII as itself, and `\xNN` (lowercase hex) for every other
// byte. Comparing the unescaped bytes - not the escaped spellings - is what
// makes the check about the decoder rather than about two escapers agreeing.
func unescapeProtocol(t *testing.T, s, path string, idx int) []byte {
	t.Helper()
	var out []byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '\\' {
			out = append(out, c)
			continue
		}
		i++
		if i >= len(s) {
			t.Fatalf("%s: literal %d: trailing backslash in %q", path, idx, s)
		}
		switch s[i] {
		case '\\':
			out = append(out, '\\')
		case '"':
			out = append(out, '"')
		case 'n':
			out = append(out, '\n')
		case 'r':
			out = append(out, '\r')
		case 't':
			out = append(out, '\t')
		case 'x':
			if i+2 >= len(s) {
				t.Fatalf("%s: literal %d: truncated \\x escape in %q", path, idx, s)
			}
			v, err := strconv.ParseUint(s[i+1:i+3], 16, 8)
			if err != nil {
				t.Fatalf("%s: literal %d: bad \\x escape in %q: %v", path, idx, s, err)
			}
			out = append(out, byte(v))
			i += 2
		default:
			t.Fatalf("%s: literal %d: unknown escape \\%c in %q", path, idx, s[i], s)
		}
	}
	return out
}

// TestLiteralDecodingMatchesStage0 is the verification: for every fixture in the
// curated list, the literals litdec decodes are the literals stage-0 built, value
// for value.
func TestLiteralDecodingMatchesStage0(t *testing.T) {
	root := repoRoot(t)
	driver := litdecDriver(t)

	var abs []string
	var want [][]dumpLiteral
	total := 0
	for _, f := range literalFixtures {
		if strings.TrimSpace(f.Why) == "" {
			t.Fatalf("fixture %s is listed without a reason; the list is meant to say what each file proves", f.Path)
		}
		p := filepath.Join(root, f.Path)
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("curated fixture %s is missing: %v", f.Path, err)
		}
		block, err := frontdump.Block("ast", p)
		if err != nil {
			t.Fatalf("the reference front end cannot render %s: %v", f.Path, err)
		}
		lits := dumpLiterals(block)
		want = append(want, lits)
		abs = append(abs, p)
		total += len(lits)
	}
	if total < 40 {
		t.Fatalf("only %d literals in the curated list; the comparison would be vacuous", total)
	}

	cmd := exec.Command(driver)
	cmd.Stdin = strings.NewReader(strings.Join(abs, "\n") + "\n")
	cmd.Env = cleanEnv("KOVA_STD=" + filepath.Join(root, "std"))
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("the litdec driver failed: %v\nstderr:\n%s", err, stderr.String())
	}

	// Split the driver's output into blocks, one per path, in input order.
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

	for i, rel := range literalFixtures {
		got := parseLitmap(t, blocks[abs[i]], rel.Path)
		wantLits := want[i]
		if len(got) != len(wantLits) {
			t.Fatalf("%s: litdec decoded %d literals, stage-0's AST has %d", rel.Path, len(got), len(wantLits))
		}
		for j := range wantLits {
			w := wantLits[j]
			g := got[j]
			switch w.Kind {
			case "IntLit":
				val, _ := strconv.ParseInt(w.Fields["Value"], 10, 64)
				uval, err := strconv.ParseUint(w.Fields["UVal"], 10, 64)
				if err != nil {
					t.Fatalf("%s: stage-0's UVal %q is not a u64", rel.Path, w.Fields["UVal"])
				}
				if g.Kind != "N" {
					t.Fatalf("%s: literal %d is an IntLit in stage-0 but kind %q here", rel.Path, j+1, g.Kind)
				}
				if g.Number != uval || g.Signed != val || g.Big != (w.Fields["Big"] == "true") {
					t.Fatalf("%s: integer literal %d differs\n  stage-0: raw %s value %d u_val %d big %s\n  litdec:  magnitude %d value %d big %v",
						rel.Path, j+1, w.Fields["Raw"], val, uval, w.Fields["Big"], g.Number, g.Signed, g.Big)
				}
			case "FloatLit":
				if g.Kind != "F" {
					t.Fatalf("%s: literal %d is a FloatLit in stage-0 but kind %q here", rel.Path, j+1, g.Kind)
				}
				// The AST keeps the token's raw text; litdec produces the
				// number with the type suffix cut, so the two agree once the
				// suffix is dropped - and the *value* must agree exactly.
				// The dump prints a string field quoted, so unquote first.
				raw := strings.TrimPrefix(w.Fields["Raw"], `"`)
				raw = strings.TrimSuffix(raw, `"`)
				raw = strings.TrimSuffix(strings.TrimSuffix(raw, "f32"), "f64")
				if g.Text != raw {
					t.Fatalf("%s: float literal %d text differs\n  stage-0: %q\n  litdec:  %q", rel.Path, j+1, raw, g.Text)
				}
				wantVal, _ := strconv.ParseFloat(w.Fields["Value"], 64)
				gotVal, err := strconv.ParseFloat(g.Text, 64)
				if err != nil || gotVal != wantVal {
					t.Fatalf("%s: float literal %d value differs\n  stage-0: %v\n  litdec:  %v (%v)", rel.Path, j+1, wantVal, gotVal, err)
				}
			case "StringLit":
				if g.Kind != "S" {
					t.Fatalf("%s: literal %d is a StringLit in stage-0 but kind %q here", rel.Path, j+1, g.Kind)
				}
				wantText := strings.TrimSuffix(strings.TrimPrefix(w.Fields["Value"], "\""), "\"")
				if g.Text != wantText {
					t.Fatalf("%s: string literal %d differs\n  stage-0: %q\n  litdec:  %q", rel.Path, j+1, wantText, g.Text)
				}
			case "CharLit":
				if g.Kind != "C" {
					t.Fatalf("%s: literal %d is a CharLit in stage-0 but kind %q here", rel.Path, j+1, g.Kind)
				}
				wantCode, _ := strconv.ParseUint(w.Fields["Value"], 10, 32)
				if g.Number != wantCode {
					t.Fatalf("%s: rune literal %d differs\n  stage-0: %d\n  litdec:  %d", rel.Path, j+1, wantCode, g.Number)
				}
			case "ByteStringLit":
				if g.Kind != "B" {
					t.Fatalf("%s: literal %d is a ByteStringLit in stage-0 but kind %q here", rel.Path, j+1, g.Kind)
				}
				// The dump prints the decoded bytes, not a quoted value, so the
				// driver re-escapes them the way the token protocol does; undo
				// that and compare the bytes themselves.
				gotBytes := unescapeProtocol(t, g.Text, rel.Path, j+1)
				if !bytes.Equal(gotBytes, w.Bytes) {
					t.Fatalf("%s: byte string literal %d differs\n  stage-0: %v\n  litdec:  %v", rel.Path, j+1, w.Bytes, gotBytes)
				}
			}
		}
	}
}
