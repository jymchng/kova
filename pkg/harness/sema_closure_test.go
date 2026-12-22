// The analyzer's closure slice, pinned one shape at a time.
//
// A closure is an expression with its own parameters, its own scope (which
// still sees the enclosing one, because a closure captures) and its own return
// boundary: a `return` inside it, or the value of an annotated body, is checked
// against the closure's `-> T` and reported with stage-0's "closure" wording,
// not the enclosing function's. Before this slice the whole arm was a refusal
// (`a closure`), so the corpus could only ever say that the construct was
// unmodelled - nothing said which part of it the analyzer could decide.
//
// The tests below pin both halves, because either alone is passable by a broken
// analyzer: the accepting half would also pass if the walker never looked at a
// body at all, and the reporting half would also pass if it reported
// everything. Every case is compared with stage-0's own body through
// runSemaScopeFixture (sema_scope_test.go), never with an expectation written
// here twice.
//
// The refusal half is as load-bearing as the rest: a closure this slice cannot
// decide must exit 2 naming compiler/PARITY-SEMA.md with no block at all, so it
// can never print an empty @DIAG body that reads like stage-0's acceptance.
package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSemaClosureExpressionBody is the plainest accepting shape: a typed
// parameter is bound for the body, the body is walked, and the call through the
// binding is checked against the parameter list recorded beside it.
func TestSemaClosureExpressionBody(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn main() {
    let double = |x: i32| x * 2;
    let r = double(21);
    println(r);
}
`
	want, got := runSemaScopeFixture(t, root, driver, "closure_expr_body.kova", src)
	if len(want) != 0 || len(got) != 0 {
		t.Fatalf("a closure with a typed parameter and a matching call must be accepted by both sides; stage-0: %v, analyzer: %v",
			want, got)
	}
}

// TestSemaClosureBlockBodyAnnotated covers the annotated block body: the body's
// value is checked at the closure's declared `-> String`, where a `&str` is the
// coercion stage-0 accepts, and the binding's call has no arguments to check.
func TestSemaClosureBlockBodyAnnotated(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn main() {
    let g = || -> String { "x" };
    let s = g();
    println(s);
}
`
	want, got := runSemaScopeFixture(t, root, driver, "closure_block_annotated.kova", src)
	if len(want) != 0 || len(got) != 0 {
		t.Fatalf("an annotated block-bodied closure returning &str where String is declared is accepted by stage-0; stage-0: %v, analyzer: %v",
			want, got)
	}
}

// TestSemaClosureAnnotatedReturnMismatch is the reporting half for the body
// boundary: a body value the annotation cannot accept is E-TYPE-015, underlines
// the closure body's own span (the block, not the literal inside it) and says
// "closure" rather than "function".
func TestSemaClosureAnnotatedReturnMismatch(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn main() {
    let g = || -> i32 { "hi" };
    println(g());
}
`
	want, got := runSemaScopeFixture(t, root, driver, "closure_ret_mismatch.kova", src)
	if len(got) != 1 || len(want) != 1 {
		t.Fatalf("expected exactly one diagnostic on both sides, got stage-0 %d and analyzer %d:\n  stage-0: %v\n  analyzer: %v",
			len(want), len(got), want, got)
	}
	if !strings.Contains(got[0], "E-TYPE-015") ||
		!strings.Contains(got[0], "from a closure declared to return i32") {
		t.Fatalf("the mismatch is not reported as a closure's E-TYPE-015:\n  %s", got[0])
	}
}

// TestSemaClosureIndirectCallArgument is the call half: an argument the
// closure's parameter cannot accept is E-CALL-112 at the argument's own span,
// with the same message a declared function would get.
func TestSemaClosureIndirectCallArgument(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn main() {
    let f = |x: i64| println(x);
    f("hi");
}
`
	want, got := runSemaScopeFixture(t, root, driver, "closure_call_mismatch.kova", src)
	if len(got) != 1 || len(want) != 1 {
		t.Fatalf("expected exactly one diagnostic on both sides, got stage-0 %d and analyzer %d:\n  stage-0: %v\n  analyzer: %v",
			len(want), len(got), want, got)
	}
	if !strings.Contains(got[0], "E-CALL-112") ||
		!strings.Contains(got[0], "argument 1 has type &str, but the parameter has type i64") {
		t.Fatalf("the argument mismatch is not reported as E-CALL-112:\n  %s", got[0])
	}
}

// TestSemaClosureRefusesWhatItCannotDecide holds the refusal half: stage-0
// accepts both programs, and this slice does not model them yet, so the driver
// must refuse cleanly - exit 2, a message naming compiler/PARITY-SEMA.md, and no
// block on stdout - rather than print an empty @DIAG body that reads exactly
// like stage-0's acceptance.
func TestSemaClosureRefusesWhatItCannotDecide(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	cases := []struct {
		name string
		src  string
		why  string
	}{
		{
			name: "move_closure.kova",
			src: `fn main() {
    let x = 1;
    let f = move || x;
    println(f());
}
`,
			why: "`move` is the MoveExpr wrapper, outside this slice",
		},
		{
			name: "unannotated_block_body.kova",
			src: `fn main() {
    let f = || { 1 };
    println(f());
}
`,
			why: "stage-0 infers an unannotated block body's return type from every `return` value, and this slice does not infer",
		},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			path := writeSemaClosureFixture(t, tc.name, tc.src)
			drive := runSemaDriver(root, driver, path)
			if drive.err == nil {
				t.Fatalf("%s is accepted by this slice, but %s; an accepted program has to be stage-0's answer, not an empty body:\n%s",
					tc.name, tc.why, drive.stdout)
			}
			if drive.stdout != "" {
				t.Fatalf("%s refused but still printed a block; a refusal must print nothing:\n%s",
					tc.name, drive.stdout)
			}
			if !strings.Contains(drive.stderr, "PARITY-SEMA.md") {
				t.Fatalf("%s refused without naming compiler/PARITY-SEMA.md (%s):\n%s",
					tc.name, tc.why, drive.stderr)
			}
		})
	}
}

// writeSemaClosureFixture writes src to a scratch file and returns its path.
func writeSemaClosureFixture(t *testing.T, name, src string) string {
	t.Helper()
	dir := semaScopeTempDir(t)
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatalf("write the closure fixture %s: %v", path, err)
	}
	return path
}
