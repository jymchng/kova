// Front-end parity, `with` statement half.
//
// pkg/parser's parseWith accepts a `with` with no bindings, reports E-WITH-PARSE
// at the token it stopped on and parses the block anyway -- so stage-0 prints a
// WithStmt with an empty Bindings slice *and* one `d` line. compiler/parser.kova
// used to build the same node but had no way to print the diagnostic, so the
// file diverged on the @DIAG line alone while both ASTs were byte-identical
// (tests/integration/test_with_no_binding.kova, the permit-list entry this
// pins).
//
// A byte comparison alone would not say which half was reproduced: an empty
// @DIAG matching an empty @DIAG passes while the parser drops the diagnostic
// and stage-0 has none to print. The shape assertions below are the other half
// -- two WithStmt nodes, one holding two bindings and one holding none, and the
// E-WITH-PARSE line in the dump.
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

const withGrammarProgram = `fn main() {
    with a = 1, mut b = 2 {
        let x = a
    }
    with {
        let y = 1
    }
}
`

func TestFrontendParityWithNoBinding(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	dir := t.TempDir()
	src := filepath.Join(dir, "with.kova")
	if err := os.WriteFile(src, []byte(withGrammarProgram), 0o644); err != nil {
		t.Fatalf("writing the `with` fixture failed: %v", err)
	}

	want, err := frontdump.Block("both", src)
	if err != nil {
		t.Fatalf("the reference front end cannot render the `with` fixture: %v", err)
	}

	cmd := exec.Command(driver)
	cmd.Stdin = strings.NewReader("MODE both\n" + src + "\n")
	cmd.Env = cleanEnv("KOVA_STD=" + filepath.Join(root, "std"))
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("the Kova parser refused the `with` fixture (%v)\nstderr:\n%s", err, stderr.String())
	}
	compareParity(t, paritySplitLines(want), paritySplitLines(stdout.String()), 1)

	// The AST half: a binding-less `with` is still a WithStmt whose Bindings is
	// empty, not a BlockStmt and not a dropped statement.
	if got := strings.Count(stdout.String(), "WithStmt"); got != 2 {
		t.Errorf("the dump has %d WithStmt nodes, want 2 (one per written `with`)", got)
	}
	for _, want := range []string{"Bindings: [2]", "Bindings: [0]", "IsMut: true", "IsMut: false"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("the dump has no %q, so a binding was lost or rebuilt:\n%s", want, stdout.String())
		}
	}

	// The @DIAG half: stage-0 reports the empty binding list, so agreeing with
	// it means printing the same line rather than printing nothing.
	if !strings.Contains(stdout.String(), "d E-WITH-PARSE ") {
		t.Errorf("the dump has no E-WITH-PARSE line for the binding-less `with`:\n%s", stdout.String())
	}
}
