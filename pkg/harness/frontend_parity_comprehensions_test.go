// Front-end parity, comprehension half.
//
// compiler/parser.kova now carries the four comprehension forms and the array
// repeat form, all of which stage-0 builds in parsePrimary:
//
//      [val; count]              ArrayLit{RepeatVal, RepeatCnt}
//      [expr for x in xs if p]   ComprehensionExpr{Kind: CompList}
//      {expr for x in xs}        ComprehensionExpr{Kind: CompSet}
//      {key: val for x in xs}    ComprehensionExpr{Kind: CompMap}
//      (expr for x in xs)        ComprehensionExpr{Kind: CompTuple}
//
// They share one clause parser (stage-0's parseComprehensionClauses): one
// `for pattern in iter` clause per `for`, each carrying the `if` filters written
// after it, so a clause's iterable is an ordinary expression that stops in front
// of `for`/`if` because neither is an infix operator.
//
// This pins the grammar the way frontend_parity_patterns_test.go pins patterns:
// a standalone program that spells each form once, compared byte for byte with
// stage-0 through `MODE both`, plus assertions that the dump really contains the
// four kinds and a repeat initialiser, so a change that flattened every
// comprehension into a list literal could not pass by agreeing with itself.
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

// comprehensionGrammarProgram is the source both sides parse. Nothing in it
// strays outside the grammar this parser claims: no f-string, no byte string, no
// `if let`, and no index applied to a capitalised name.
const comprehensionGrammarProgram = `fn main() {
    let zeros = [0; 8]
    let squares = [x * x for x in zeros]
    let evens = [x for x in squares if x % 2 == 0 if x > 0]
    let cross = [x + y for x in zeros for y in zeros if x == 0]
    let st = {x % 3 for x in zeros}
    let mp = {x: x * 2 for x in zeros}
    let trip = (x for x in [1, 2, 3])
    println(len(zeros) + len(squares) + len(evens) + len(cross))
    println(len(st) + len(mp))
}
`

func TestFrontendParityComprehensions(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	dir := t.TempDir()
	src := filepath.Join(dir, "comprehensions.kova")
	if err := os.WriteFile(src, []byte(comprehensionGrammarProgram), 0o644); err != nil {
		t.Fatalf("writing the comprehension fixture failed: %v", err)
	}

	want, err := frontdump.Block("both", src)
	if err != nil {
		t.Fatalf("the reference front end cannot render the comprehension fixture: %v", err)
	}

	cmd := exec.Command(driver)
	cmd.Stdin = strings.NewReader("MODE both\n" + src + "\n")
	cmd.Env = cleanEnv("KOVA_STD=" + filepath.Join(root, "std"))
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("the Kova parser did not parse the comprehension fixture, which is inside the grammar it claims (%v)\nstderr:\n%s", err, stderr.String())
	}
	compareParity(t, paritySplitLines(want), paritySplitLines(stdout.String()), 1)

	got := stdout.String()
	if n := strings.Count(got, "ComprehensionExpr"); n < 6 {
		t.Errorf("the dump has %d ComprehensionExpr nodes, want at least 6 (squares, evens, cross, st, mp and trip):\n%s", n, got)
	}
	// The four kinds travel with the node, because the bracket that opens the
	// form decides the collection and every later stage switches on the kind.
	for kind, name := range map[string]string{
		"Kind: 0": "list  ([expr for ..])",
		"Kind: 1": "set   ({expr for ..})",
		"Kind: 2": "map   ({key: val for ..})",
		"Kind: 3": "tuple ((expr for ..))",
	} {
		if !strings.Contains(got, kind) {
			t.Errorf("no %s comprehension in the dump:\n%s", name, got)
		}
	}
	// A repeat initialiser is the array form's two children, not an element list.
	if !strings.Contains(got, "RepeatVal:") || !strings.Contains(got, "RepeatCnt:") {
		t.Errorf("the `[0; 8]` repeat form dumped no RepeatVal/RepeatCnt:\n%s", got)
	}
	// One clause per `for`: `cross` has two, so the program has at least seven.
	if n := strings.Count(got, "ComprehensionClause"); n < 7 {
		t.Errorf("the dump has %d ComprehensionClause nodes, want at least 7 (one per `for`):\n%s", n, got)
	}
	// Each trailing `if` is its own filter expression.
	if n := strings.Count(got, "Filters: [2]"); n < 1 {
		t.Errorf("`evens` carries two filters and the dump records no `Filters: [2]`:\n%s", got)
	}
}
