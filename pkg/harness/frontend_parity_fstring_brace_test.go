// Front-end parity: a lone `}` in an f-string.
//
// stage-0 does not accept it as text: pkg/parser's brace scan reports
// E-FMT-BRACE at the whole f-string token and *drops* the brace from the literal
// run, so `f"a}b"` is the text "a" + "b" with one diagnostic and no `}` in the
// AST at all. This parser used to refuse the file ("a `}` outside an
// interpolation in an f-string") because it had no diagnostic sink; the sink
// now exists (parser::diag), so the case is reproduced instead.
//
// The test compares the whole `MODE both` block byte for byte against stage-0
// for the corpus fixture that pins this (test_interp_brace_neg.kova) and for a
// program mixing a lone brace, a real interpolation and the escaped `}}`, and
// then asserts the shape a byte diff of a different bug would not notice: the
// FSTRING token is in the token block, the lone brace is gone from the text
// run, and the escaped `}}` still collapses to one brace.

package harness

import (
	"bytes"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/frontdump"
)

// braceFixture is the corpus fixture: one lone `}` in an f-string.
const braceFixture = "tests/integration/test_interp_brace_neg.kova"

// braceMixedProgram puts a lone brace between a literal, a real interpolation
// and the escaped spelling, so the scan has to resume correctly after it.
const braceMixedProgram = `fn main() {
    let n: i32 = 7;
    println(f"a}b")
    println(f"x } y {n} z")
    println(f"p }} q")
}
`

// runFrontendBoth runs the driver in MODE both on one path.
func runFrontendBoth(t *testing.T, root, driver, path string) string {
	t.Helper()
	cmd := exec.Command(driver)
	cmd.Stdin = strings.NewReader("MODE both\n" + path + "\n")
	cmd.Env = cleanEnv("KOVA_STD=" + filepath.Join(root, "std"))
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("the Kova parser failed on %s (%v)\nstderr:\n%s", path, err, stderr.String())
	}
	return stdout.String()
}

// assertBraceBlock compares one path with stage-0 and checks the dump's shape.
func assertBraceBlock(t *testing.T, root, driver, path, loneText, escapedText string) {
	t.Helper()
	want, err := frontdump.Block("both", path)
	if err != nil {
		t.Fatalf("the reference front end cannot render %s: %v", path, err)
	}
	got := runFrontendBoth(t, root, driver, path)
	compareParity(t, paritySplitLines(want), paritySplitLines(got), 1)

	if n := strings.Count(got, "E-FMT-BRACE"); n == 0 {
		t.Errorf("the dump holds no E-FMT-BRACE, so the lone brace was not reported:\n%s", got)
	}
	// The token half: the f-string is one FSTRING token, and the byte diff above
	// already holds its span and value to stage-0's.
	if !strings.Contains(got, "FSTRING") {
		t.Errorf("the token block holds no FSTRING token:\n%s", got)
	}
	if loneText != "" && !strings.Contains(got, `Text: "`+loneText+`"`) {
		t.Errorf("the lone brace was not dropped from the literal run (want Text: %q):\n%s", loneText, got)
	}
	if escapedText != "" && !strings.Contains(got, `Text: "`+escapedText+`"`) {
		t.Errorf("the escaped `}}` run is not %q:\n%s", escapedText, got)
	}
}

func TestFrontendParityFStringLoneBrace(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	t.Run("corpus fixture", func(t *testing.T) {
		// f"a}b": the brace is dropped, so the run is exactly "ab".
		assertBraceBlock(t, root, driver, filepath.Join(root, braceFixture), "ab", "")
	})

	t.Run("mixed", func(t *testing.T) {
		path := writeSemaUseTreeFixture(t, "interp_brace_mixed.kova", braceMixedProgram)
		// f"a}b" -> "ab", f"x } y {n} z" -> "x  y " then an expr part,
		// f"p }} q" -> "p } q".
		assertBraceBlock(t, root, driver, path, "ab", "p } q")
	})
}
