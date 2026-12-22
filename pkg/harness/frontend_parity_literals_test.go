// Front-end parity, literal half.
//
// compiler/parser.kova used to carry its own literal decoder beside
// compiler/lexer.kova's: `int_magnitude`, `float_value`, `decode_string` and
// `rune_value`, which resolved the four named escapes and refused `\xNN`,
// `\u{...}` and `\0` with "this escape sequence in a string literal". A file
// stage-0 read happily therefore made the driver refuse the whole file, and the
// second copy was free to disagree with pkg/lexer about everything else.
//
// The decoding now lives in compiler/litdec.kova, which pkg/harness/litdec_test.go
// already holds byte for byte against stage-0 through compiler/litmap.kova for
// every literal token of three fixtures. What that comparison cannot see is the
// *node*: whether parse_lit puts the decoded bytes in a StringLit, a ByteStringLit
// or a CharLit with the right widths and the right Big flag, and whether the
// mirror's UTF-8 limit is the only thing still refused. This test therefore
// compares `MODE both` for one program holding every escape the reference
// resolves, then asserts the dump holds the decoded values - so a regression that
// went back to refusing, or that silently substituted a replacement character,
// cannot pass by agreeing with itself.
//
// One literal is deliberately *not* here: a rune escape (`'\x41'`). The lexer
// ends that token at the backslash and reports E-LEX-010 "unterminated rune
// literal", so stage-0 emits diagnostics while this front end emits none - a
// difference in the diagnostics half (goal #47's @DIAG section), not in the
// decoding this test is about.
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

// literalGrammarProgram is one literal per escape the reference resolves, plus
// the spellings that must *not* be resolved: an integer with a base prefix and
// one with a separator, a float with its type suffix, and a raw string whose
// backslash survives. The decoder is shared, so the byte strings are the half
// that proves the buffer still holds bytes a String cannot (`b"\xFF"`).
const literalGrammarProgram = `// One literal per escape the reference resolves.
fn main() {
    let hex: String = "\x41"
    let uni: String = "\u{1F600}"
    let nul: String = "\0"
    let raw: String = r"\x41"
    let plain: char = 'A'
    let bytes = b"\xFF\x00A"
    let rawbytes = br"\xFFA"
    let n: i32 = 0x1f
    let f: f32 = 1.5f32
    println(hex)
    println(uni)
    println(nul)
    println(raw)
    println(plain)
    println(bytes)
    println(rawbytes)
    println(n)
    println(f)
}
`

// trimmedLines is the dump as a list of indent-free lines, so an assertion can
// talk about "the line after `Bytes: [3]`" without counting spaces.
func trimmedLines(s string) []string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// linesAfter returns the n trimmed lines that follow the first line equal to
// marker, and fails the test when there is no such line.
func linesAfter(t *testing.T, lines []string, marker string, n int) []string {
	t.Helper()
	for i, line := range lines {
		if line != marker {
			continue
		}
		if i+n >= len(lines) {
			t.Fatalf("the dump ends after %q, so the %d lines it should head are missing", marker, n)
		}
		return lines[i+1 : i+1+n]
	}
	t.Fatalf("the dump has no %q line, so the decode did not build that node", marker)
	return nil
}

func TestFrontendParityLiterals(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	dir := t.TempDir()
	src := filepath.Join(dir, "literals.kova")
	if err := os.WriteFile(src, []byte(literalGrammarProgram), 0o644); err != nil {
		t.Fatalf("writing the literal fixture failed: %v", err)
	}

	want, err := frontdump.Block("both", src)
	if err != nil {
		t.Fatalf("the reference front end cannot render the literal fixture: %v", err)
	}

	cmd := exec.Command(driver)
	cmd.Stdin = strings.NewReader("MODE both\n" + src + "\n")
	cmd.Env = cleanEnv("KOVA_STD=" + filepath.Join(root, "std"))
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("the Kova parser refused the literal fixture, which is inside the grammar it claims (%v)\nstderr:\n%s", err, stderr.String())
	}
	got := stdout.String()
	compareParity(t, paritySplitLines(want), paritySplitLines(got), 1)

	lines := trimmedLines(got)

	// The escapes the old local decoder refused, now decoded by litdec and
	// carried in the mirror's field. The dump escapes a non-printable byte as
	// `\xNN`, so these spellings are the decoded bytes, not the source text.
	for _, value := range []string{
		`Value: "A"`,                // "\x41"
		`Value: "\xf0\x9f\x98\x80"`, // "\u{1F600}", the four UTF-8 bytes
		`Value: "\x00"`,             // "\0"
		`Value: "\\x41"`,            // r"\x41", a raw string resolves nothing
		`Value: 65`,                 // 'A' as a char
	} {
		if !strings.Contains(got, value) {
			t.Errorf("the dump has no %s, so that literal did not decode to the reference's value:\n%s", value, got)
		}
	}

	// A byte string keeps every byte, including the ones no String can hold:
	// `b"\xFF\x00A"` and `br"\xFFA"`, whose backslashes are content.
	if got, want := linesAfter(t, lines, "Bytes: [3]", 3), []string{"255", "0", "65"}; !equalStrings(got, want) {
		t.Errorf(`b"\xFF\x00A" decoded to %v, want %v`, got, want)
	}
	if got, want := linesAfter(t, lines, "Bytes: [5]", 5), []string{"92", "120", "70", "70", "65"}; !equalStrings(got, want) {
		t.Errorf(`br"\xFFA" decoded to %v, want %v (backslash, x, F, F, A)`, got, want)
	}

	// The numbers are litdec's too: a base prefix, a separator and a suffix are
	// spelled in `Raw` and must not reach the value.
	if !strings.Contains(got, `Raw: "0x1f"`) || !strings.Contains(got, "Value: 31") {
		t.Errorf("`0x1f` did not decode to 31 with its own raw text kept:\n%s", got)
	}
	if !strings.Contains(got, `Raw: "1.5f32"`) || !strings.Contains(got, "Value: 1.5") {
		t.Errorf("`1.5f32` did not decode to 1.5 with its suffix kept in raw text:\n%s", got)
	}
	if strings.Contains(got, "Big: true") {
		t.Errorf("a fixture literal set Big, so the magnitude rule changed:\n%s", got)
	}
}

// TestFrontendParityNonUTF8StringLiterals pins the byte-string half of the
// mirror. A StringLit's value is a String and a String in this language is
// UTF-8, while stage-0's Go string holds any bytes, so `"\xff"` used to be
// refused by name. Stage-0 accepts it and dumps its bytes, so the front end
// does too: litdec::to_string_raw copies the decoded bytes into the String one
// byte at a time. The assertion is the same byte-for-byte comparison as every
// other parity test plus the escaped value lines, because a dump that
// substituted U+FFFD or truncated at the bad byte would still parse and still
// exit 0 - only the bytes say which value was built.
func TestFrontendParityNonUTF8StringLiterals(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	dir := t.TempDir()
	src := filepath.Join(dir, "non_utf8.kova")
	// A lone continuation byte, a truncated lead, a surrogate spelled in bytes,
	// invalid bytes around the table separator 0x7C, and a valid pair as the
	// control: "\xc2\x80" is U+0080 and must still take the code-point path.
	const program = `fn main() {
    let lone: String = "\xff"
    let truncated: String = "\xc2"
    let surrogate: String = "\xed\xa0\x80"
    let mixed: String = "a\xff\x7c\x80z"
    let valid: String = "\xc2\x80"
}
`
	if err := os.WriteFile(src, []byte(program), 0o644); err != nil {
		t.Fatalf("writing the non-UTF-8 fixture failed: %v", err)
	}

	want, err := frontdump.Block("both", src)
	if err != nil {
		t.Fatalf("the reference front end cannot render the non-UTF-8 fixture: %v", err)
	}

	cmd := exec.Command(driver)
	cmd.Stdin = strings.NewReader("MODE both\n" + src + "\n")
	cmd.Env = cleanEnv("KOVA_STD=" + filepath.Join(root, "std"))
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("the driver refused a literal whose decoded value is not valid UTF-8, which stage-0 accepts (%v)\nstderr:\n%s",
			err, stderr.String())
	}
	got := stdout.String()
	compareParity(t, paritySplitLines(want), paritySplitLines(got), 1)

	for _, value := range []string{
		`Value: "\xff"`,         // "\xff", a byte that starts no sequence
		`Value: "\xc2"`,         // "\xc2", a lead byte with nothing after it
		`Value: "\xed\xa0\x80"`, // "\xed\xa0\x80", a surrogate in bytes
		`Value: "a\xff|\x80z"`,  // "\x7c" is the table separator and prints as '|'
		`Value: "\xc2\x80"`,     // the valid control, still U+0080
	} {
		if !strings.Contains(got, value) {
			t.Errorf("the dump has no %s, so that literal did not decode to the reference's bytes:\n%s", value, got)
		}
	}
}

// equalStrings is a small helper so the byte-string assertions read as the
// expected list rather than as a loop.
func equalStrings(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}
