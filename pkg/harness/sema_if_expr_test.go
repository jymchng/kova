// An `if` expression in value position is modelled instead of refused: the
// condition is checked with stage-0's own rule and both branches are walked
// in their own scope.
//
// The claim under test: before this landing `ast::Expr::IfExpr` hit a blanket
// refusal in `walk_expr` (and `ty_of_expr` knew no type for it), so a program
// as ordinary as `let x: i32 = if c { 1 } else { 2 }` was never analyzed past
// its first if. The three programs below pin the three outcomes the model can
// produce, each compared byte for byte against stage-0:
//
//   - a plain value if: both sides accept it (empty @DIAG);
//   - a non-bool condition: both sides report the same E-TYPE-021 at the
//     condition span;
//   - an else-less if in value position: refused by name, because the slice
//     cannot tell a consumed value from a discarded one and stage-0's `()`
//     type would be accepted by its assignment matrix.

package harness

import (
	"strings"
	"testing"
)

// TestSemaIfExpressionAgrees pins the accepting half.
func TestSemaIfExpressionAgrees(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn pick(c: bool) -> i32 {
    let x: i32 = if c { 1 } else { 2 }
    if c { return x; } else { return 3; }
}

fn main() {
    let y = if true { 4 } else { 5 };
    println(y);
}
`
	want, got := runSemaUseTreeFixture(t, root, driver, "if_value", src)
	if len(want) != 0 {
		t.Fatalf("stage-0 reports %d diagnostic(s) for a value if, so this is not the accepting shape it is meant to be:\n  %s",
			len(want), strings.Join(want, "\n  "))
	}
	if len(got) != 0 {
		t.Fatalf("an `if` expression is modelled, but the analyzer reports %d diagnostic(s):\n  %s",
			len(got), strings.Join(got, "\n  "))
	}
}

// TestSemaIfConditionNotBoolAgrees pins stage-0's condition rule: a non-bool
// condition is E-TYPE-021 at the condition, with the offending type named.
func TestSemaIfConditionNotBoolAgrees(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn main() {
    let x: i32 = if 1 { 2 } else { 3 };
    println(x);
}
`
	want, got := runSemaUseTreeFixture(t, root, driver, "if_cond_not_bool", src)
	if len(want) != 1 || !strings.Contains(want[0], "E-TYPE-021") {
		t.Fatalf("stage-0 was expected to report exactly one E-TYPE-021, got:\n  %s",
			strings.Join(want, "\n  "))
	}
	if !strings.Contains(want[0], "if condition must be bool, got i32") {
		t.Fatalf("stage-0's condition message changed:\n  %s", want[0])
	}
	if len(got) != len(want) {
		t.Fatalf("the analyzer reports %d diagnostic(s), stage-0 %d:\n  %s",
			len(got), len(want), strings.Join(got, "\n  "))
	}
}

// TestSemaIfValueWithoutElseRefuses pins the boundary: an else-less if in
// value position has no decidable value here, so it refuses by name.
func TestSemaIfValueWithoutElseRefuses(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn main() {
    let n = 3;
    let x: i32 = if n == 5 { 1 };
    println(x);
}
`
	path := writeSemaUseTreeFixture(t, "if_no_else.kova", src)
	drive := runSemaDriver(root, driver, path)
	if drive.err == nil {
		t.Fatalf("an else-less if in value position must refuse, but the driver exited 0:\n%s",
			drive.stdout)
	}
	if strings.TrimSpace(drive.stdout) != "" {
		t.Fatalf("a refusal must print no block on stdout, got:\n%s", drive.stdout)
	}
	if !strings.Contains(drive.stderr, "an `if` expression without an `else`") {
		t.Fatalf("the refusal should name the arm, got stderr:\n%s", drive.stderr)
	}
}
