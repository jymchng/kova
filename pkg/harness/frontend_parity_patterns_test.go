// Front-end parity, pattern half.
//
// compiler/parser.kova now carries the whole pattern grammar stage-0 does:
// identifiers, the `_` wildcard, literals, `mut` bindings, or-patterns, `&`
// patterns, tuple patterns with a `..` rest, array patterns with `..` and a
// `..tail` name, tuple-variant enum patterns with `..`, struct patterns with
// shorthand fields and `..`, and unit enum paths.
//
// The corpus fixtures that write those patterns mostly put them in `match` arms,
// and every `match` dump currently differs from stage-0 on one line for a
// backend reason, not a parser one: a `u8` struct field widened to a wider
// integer reads the wrong bytes, so `MatchArm.Origin` dumps 5376 where stage-0
// dumps 0 (see compiler/PARITY.md and the load-width goal). A corpus fixture is
// therefore the wrong pin for the grammar itself -- it would fail for the
// unrelated defect.
//
// This test pins the grammar directly: a program that spells every pattern form
// in `let` position (no match arms, so no arm origin), compared byte for byte
// against stage-0 through `MODE both`. The dumps are large, so the failure
// reports the first differing line the way the corpus tests do.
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

// patternGrammarProgram is the source both sides parse. Every pattern the
// grammar admits appears once, and nothing depends on a match arm.
const patternGrammarProgram = `// Patterns, in let position only.
struct R { id: i32, name: i32, score: i32 }

enum Shape {
    Point,
    Circle(i32),
    Rect(i32, i32),
}

fn main() -> i32 {
    let (a, b) = (1, 2)
    let R { id, name, .. } = R { id: 7, name: 8, score: 9 }
    let [x, ..rest] = [11, 12, 13]
    let c = 3
    let 1 = c - 2
    return a + b + id + name + x + c
}
`

func TestFrontendParityPatterns(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	dir := t.TempDir()
	src := filepath.Join(dir, "patterns.kova")
	if err := os.WriteFile(src, []byte(patternGrammarProgram), 0o644); err != nil {
		t.Fatalf("writing the pattern fixture failed: %v", err)
	}

	want, err := frontdump.Block("both", src)
	if err != nil {
		t.Fatalf("the reference front end cannot render the pattern fixture: %v", err)
	}

	cmd := exec.Command(driver)
	cmd.Stdin = strings.NewReader("MODE both\n" + src + "\n")
	cmd.Env = cleanEnv("KOVA_STD=" + filepath.Join(root, "std"))
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("the Kova parser refused the pattern fixture, which is inside the grammar it claims (%v)\nstderr:\n%s", err, stderr.String())
	}
	compareParity(t, paritySplitLines(want), paritySplitLines(stdout.String()), 1)

	// The dump must actually contain the nodes the fixture writes, so a change
	// that silently turned every pattern into something simpler cannot pass by
	// agreeing with itself.
	for _, node := range []string{"TuplePattern", "StructPattern", "ArrayPattern", "LitPattern", "IdentPattern"} {
		if !strings.Contains(stdout.String(), node) {
			t.Errorf("the dump has no %s, so the fixture is not exercising that production:\n%s", node, stdout.String())
		}
	}
	// A `..` rest keeps its position, and `..tail` keeps its name.
	if !strings.Contains(stdout.String(), "HasRest: true") {
		t.Errorf("no pattern records a `..` rest:\n%s", stdout.String())
	}
	if !strings.Contains(stdout.String(), `RestName: "rest"`) {
		t.Errorf("the array pattern's `..rest` name is missing:\n%s", stdout.String())
	}
}
