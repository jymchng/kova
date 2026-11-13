// Front-end parity, float literals: the driver has to parse them, not abort.
//
// `float_value` (compiler/parser.kova) reads a float literal's value with strtod
// over a NUL-terminated copy of the number. Handing strtod the copy *as its own*
// `char **endptr` out-parameter made glibc write the address of the first
// unparsed character through the bytes it was still reading, which aborted the
// whole driver inside `____strtod_l_internal`:
//
//	Fatal glibc error: strtod_l.c:1499 (____strtod_l_internal):
//	    assertion failed: numsize == 1 && n < d
//
// on *every* file holding a float literal, before one byte of the block was
// printed. The fix is a single argument (`strtod(buf, 0 as *u8)`), and this file
// is the guard for it, because nothing else in the suite would notice the
// argument going back: the token half of the parity contract never calls
// `float_value` (the lexer only classifies the literal), most fixtures hold no
// float at all, and scripts/parity-corpus.py reports a dead driver as a
// classified `crash` count rather than as a failure.
//
// Two layers, because they catch different regressions:
//
//   - TestFrontendParityFloatLiterals: real corpus fixtures whose float
//     spellings are what a program actually writes (whole numbers, fractions,
//     `f32`/`f64` suffixes, exponent forms, a value that needs 17 significant
//     digits), compared byte for byte with stage-0 in both emitting modes.
//   - TestDriverParsesEveryFloatSpelling: one synthetic file that covers the
//     spellings the corpus does not, including a 30-digit mantissa and a
//     200-digit one. Those are the inputs that take strtod's slow bignum path,
//     which is where the glibc assertion above lives, so a reintroduced
//     out-parameter cannot hide behind "the corpus has no such literal".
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

// floatLiteralFixtures are corpus files that carry float literals and that the
// parser slice covers today, so the whole block can be compared and not merely
// "not crash".
var floatLiteralFixtures = []parityASTFixture{
	{"tests/integration/test_float_literal_whole_number.kova",
		"twelve distinct spellings in one file: `1.0`, `0.0`, fractions, `f32`/`f64` suffixes, an exponent (`1.0e+06`) and a value that only 17 significant digits spell exactly (`0.10000000149011612`)"},
	{"tests/integration/test_return_float_widening.kova",
		"`f32` literals widened to `f64` across a return type, so the same literal is read for two destination types"},
	{"tests/integration/compound_assign_ops.kova",
		"fractions in arithmetic position (`1.5`, `2.25`, `3.75`), which is where a misread value changes the AST's `Value` without changing the `Raw` text"},
	{"tests/integration/test_array_literal_mixed_float_elements.kova",
		"`f32` and unsuffixed float literals side by side in one array literal, so a suffix that leaked into the parsed value would show up"},
}

// glibcAbortMarkers are the two strings a dead driver leaves on stderr. They are
// checked by name so the failure says "glibc aborted" instead of "exit status
// 134", which is what a bare cmd.Run error reports.
var glibcAbortMarkers = []string{
	"Fatal glibc error",
	"assertion failed",
	"____strtod_l_internal",
}

// assertNoGlibcAbort fails the test when stderr holds a glibc abort. A signal
// death is already an error from cmd.Run; this names the cause.
func assertNoGlibcAbort(t *testing.T, what, stderr string) {
	t.Helper()
	for _, marker := range glibcAbortMarkers {
		if strings.Contains(stderr, marker) {
			t.Fatalf("%s aborted inside glibc (%q). `float_value` in compiler/parser.kova must call strtod with a null `char **endptr`: passing the buffer itself makes glibc write through the bytes it is still reading.\nstderr:\n%s", what, marker, stderr)
		}
	}
}

// TestFrontendParityFloatLiterals proves the driver renders a float-bearing file
// rather than dying inside strtod, and that what it renders is stage-0's block.
func TestFrontendParityFloatLiterals(t *testing.T) {
	for _, mode := range []string{"both", "ast"} {
		t.Run(mode, func(t *testing.T) {
			root := repoRoot(t)
			driver := frontendDriver(t)

			var want strings.Builder
			abs := make([]string, 0, len(floatLiteralFixtures))
			for _, f := range floatLiteralFixtures {
				if strings.TrimSpace(f.Why) == "" {
					t.Fatalf("fixture %s is listed without a reason; the list is meant to say what each file proves", f.Path)
				}
				p := filepath.Join(root, f.Path)
				if _, err := os.Stat(p); err != nil {
					t.Fatalf("curated float fixture %s is missing: %v", f.Path, err)
				}
				block, err := frontdump.Block(mode, p)
				if err != nil {
					t.Fatalf("the reference front end cannot render %s: %v", f.Path, err)
				}
				if !strings.Contains(block, "FloatLit") || !strings.Contains(block, "Value: ") {
					t.Fatalf("%s has no FloatLit with a Value in its %s block; the fixture would not exercise float_value", f.Path, mode)
				}
				want.WriteString(block)
				abs = append(abs, p)
			}

			cmd := exec.Command(driver)
			cmd.Stdin = strings.NewReader("MODE " + mode + "\n" + strings.Join(abs, "\n") + "\n")
			cmd.Env = cleanEnv("KOVA_STD=" + filepath.Join(root, "std"))
			var stdout, stderr bytes.Buffer
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
			runErr := cmd.Run()
			assertNoGlibcAbort(t, "the Kova parser on a float-literal fixture", stderr.String())
			if runErr != nil {
				t.Fatalf("the Kova parser died on a float-literal fixture (%v). A file holding a float literal must parse; it used to abort inside glibc strtod.\nstderr:\n%s", runErr, stderr.String())
			}
			if strings.TrimSpace(stderr.String()) != "" {
				t.Fatalf("the Kova parser wrote to stderr on a clean float-literal run:\n%s", stderr.String())
			}
			if strings.TrimSpace(stdout.String()) == "" {
				t.Fatal("the Kova parser printed nothing for the float-literal fixtures, so the block comparison below would be vacuous")
			}

			compareParity(t, paritySplitLines(want.String()), paritySplitLines(stdout.String()), len(abs))
		})
	}
}

// floatSpellingCases is the synthetic source of TestDriverParsesEveryFloatSpelling:
// one `let` per spelling, each annotated with why the spelling is in the file.
// Every entry must stay inside the parser slice (a declaration with a type and a
// literal initializer), or the driver would refuse the file for a reason that has
// nothing to do with floats.
var floatSpellingCases = []struct {
	Literal string
	Why     string
}{
	{"0.5", "the short fraction in the original repro"},
	{"1.0", "a whole number written with a fractional part"},
	{"0.1", "a value with no exact binary spelling"},
	{"0.10000000149011612", "the `f32` 0.1 widened to f64: 17 significant digits, the most any double needs"},
	{"3.141592653589793", "the double nearest pi"},
	{"100000.0", "a plain decimal large enough to be printed in exponent form"},
	{"0.000001", "a small plain decimal just inside `%g`'s plain range"},
	{"1.0e10", "an exponent with no sign"},
	{"1.0e+06", "an exponent with an explicit plus"},
	{"1.0e-7", "an exponent that forces `%g` into exponent form"},
	{"1.7976931348623157e308", "the largest finite double, which overflows a careless conversion"},
	{"2.2250738585072014e-308", "the smallest normal double, which underflows one"},
	{"123456789012345678901234567890.0", "a 30-digit mantissa: strtod's slow bignum path, where the glibc assertion lived"},
	{"1.2345678901234567890123456789012345678901234567890123456789012345678901234567890123456789012345678901234567890123456789012345678901234567890123456789012345678901234567890123456789012345678901234567890123456789", "a 200-digit mantissa, the input that made the old out-parameter abort deterministically"},
	{"1.5f32", "an `f32` suffix, which is not part of the number strtod reads"},
	{"2.5f64", "an `f64` suffix"},
	{"0.0", "zero, where a sign or a stray exponent would go unnoticed"},
}

// TestDriverParsesEveryFloatSpelling runs the driver over one synthetic file that
// holds every spelling above and compares the block with stage-0 byte for byte.
//
// The comparison is the real assertion: `Raw` and `Value` are both in the dump, so
// a value read from the wrong buffer, a suffix that leaked into the number, or a
// mantissa truncated to 15 digits all show up as a diff. The exit status and the
// stderr check in front of it name the abort case that has no block to compare.
func TestDriverParsesEveryFloatSpelling(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	var src strings.Builder
	src.WriteString("fn main() {\n")
	for i, c := range floatSpellingCases {
		if strings.TrimSpace(c.Why) == "" {
			t.Fatalf("spelling %q is listed without a reason; the list is meant to say what each spelling covers", c.Literal)
		}
		src.WriteString("    let v")
		src.WriteString(strconv.Itoa(i))
		src.WriteString(": f64 = ")
		src.WriteString(c.Literal)
		src.WriteString("\n")
	}
	src.WriteString("}\n")

	p := filepath.Join(t.TempDir(), "float_spellings.kova")
	if err := os.WriteFile(p, []byte(src.String()), 0o644); err != nil {
		t.Fatalf("cannot write the synthetic float fixture: %v", err)
	}

	want, err := frontdump.Block("both", p)
	if err != nil {
		t.Fatalf("the reference front end cannot render the synthetic float fixture: %v", err)
	}
	if got := strings.Count(want, "FloatLit"); got != len(floatSpellingCases) {
		t.Fatalf("stage-0 rendered %d FloatLit nodes for %d spellings; the fixture is malformed", got, len(floatSpellingCases))
	}

	cmd := exec.Command(driver)
	cmd.Stdin = strings.NewReader("MODE both\n" + p + "\n")
	cmd.Env = cleanEnv("KOVA_STD=" + filepath.Join(root, "std"))
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	runErr := cmd.Run()
	assertNoGlibcAbort(t, "the Kova parser on the synthetic float spellings", stderr.String())
	if runErr != nil {
		t.Fatalf("the Kova parser died on the synthetic float spellings (%v). Every one of these is a spelling the lexer accepts, so the driver has to read a value for it.\nstderr:\n%s", runErr, stderr.String())
	}
	if got := strings.Count(stdout.String(), "FloatLit"); got != len(floatSpellingCases) {
		t.Fatalf("the driver printed %d FloatLit nodes for %d spellings", got, len(floatSpellingCases))
	}

	compareParity(t, paritySplitLines(want), paritySplitLines(stdout.String()), 1)
}
