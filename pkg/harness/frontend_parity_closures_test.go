// Front-end parity, closure half.
//
// compiler/parser.kova now carries the closure productions stage-0 does:
// `|a, b: T| expr`, `|| expr`, an optional `-> T` return type, a block body
// (wrapped in a BlockExpr whose base is the block's own span), `move |..|`
// (a ClosureExpr with IsMove: true, not a MoveExpr wrapper) and `async |..|` /
// `async { .. }`. The same slice also covers the function type `fn(T) -> R`,
// because a closure cannot be written down without it in every position the
// corpus uses.
//
// This pins the grammar the way frontend_parity_patterns_test.go pins patterns:
// a standalone program that spells each form once, compared byte for byte with
// stage-0 through `MODE both`, plus assertions that the dump really contains the
// nodes, so a change that flattened every closure cannot pass by agreeing with
// itself. `fn(T) -> R` is in the program for a second reason: it was the shape
// whose dump used to segfault the driver (a conditionally reassigned `let mut`
// Vec in the type production, the language defect tracked as the generics goal),
// so a regression there fails here rather than as a crashed corpus file.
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

// closureGrammarProgram is the source both sides parse.
const closureGrammarProgram = `fn inc(x: i32) -> i32 { return x + 1 }

fn twice(g: fn(i32) -> i32, v: i32) -> i32 {
    return g(g(v))
}

fn make() -> fn() -> i32 {
    let n = 5
    let z = move || n
    return z
}

fn main() -> i32 {
    let one = |x: i32| x + 1
    let zero = || 7
    let blk = |x: i32| -> i32 { return x * 2 }
    let mv = move |x: i32| x
    let asy = async |x: i32| x
    let ablk = async { 1 }
    let f = make()
    return one(1) + zero() + blk(2) + mv(3) + twice(inc, 4) + asy(5) + f()
}
`

func TestFrontendParityClosures(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	dir := t.TempDir()
	src := filepath.Join(dir, "closures.kova")
	if err := os.WriteFile(src, []byte(closureGrammarProgram), 0o644); err != nil {
		t.Fatalf("writing the closure fixture failed: %v", err)
	}

	want, err := frontdump.Block("both", src)
	if err != nil {
		t.Fatalf("the reference front end cannot render the closure fixture: %v", err)
	}

	cmd := exec.Command(driver)
	cmd.Stdin = strings.NewReader("MODE both\n" + src + "\n")
	cmd.Env = cleanEnv("KOVA_STD=" + filepath.Join(root, "std"))
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("the Kova parser did not parse the closure fixture, which is inside the grammar it claims (%v)\nstderr:\n%s", err, stderr.String())
	}
	compareParity(t, paritySplitLines(want), paritySplitLines(stdout.String()), 1)

	got := stdout.String()
	if n := strings.Count(got, "ClosureExpr"); n < 5 {
		t.Errorf("the dump has %d ClosureExpr nodes, want at least 5 (one, zero, blk, mv and asy):\n%s", n, got)
	}
	if n := strings.Count(got, "FnType"); n < 2 {
		t.Errorf("the dump has %d FnType nodes, want at least 2 (twice's parameter and make's return type):\n%s", n, got)
	}
	// A block body is a BlockExpr, and `move |..|` is a MoveExpr wrapping the
	// closure, because stage-0's unary arm for `move` runs before its primary
	// dispatcher ever sees the `|`.
	if !strings.Contains(got, "BlockExpr") {
		t.Errorf("the block-bodied closure dumped no BlockExpr:\n%s", got)
	}
	if !strings.Contains(got, "MoveExpr") {
		t.Errorf("`move || n` dumped no MoveExpr:\n%s", got)
	}
	if !strings.Contains(got, "IsAsync: true") {
		t.Errorf("no closure records `async`:\n%s", got)
	}
}
