package e2e

import (
	"regexp"
	"strings"
	"testing"
)

// A bare block statement `{ ... }`.
//
// The checker used to type-check a bare block and then drop it (checkStmt's
// `case *ast.Block` returned nil), so the emitter never saw it and every
// statement inside was silently skipped: the program below printed `1` and `4`,
// and a trailing `{ 5 }` made the enclosing function return 0. These tests pin
// the emitted IR: the block's body is emitted in order, and a trailing bare
// block's value reaches the function's return.
//
// The checker half is pinned by pkg/sema/checker_bare_block_test.go, the
// executable half by tests/integration/test_bare_block.kova (positive) and
// test_bare_block_scope.kova (negative).

var (
	// bareBlockPrintRe captures `call void @kova_print_int(...)`.
	bareBlockPrintRe = regexp.MustCompile(`call void @kova_print_int\(`)
	// bareBlockRetRe captures the operand of `ret i32 %reg`.
	bareBlockRetRe = regexp.MustCompile(`ret i32 (%[A-Za-z0-9_.$]+)`)
)

// TestBareBlockBodyIsEmitted is the core regression: the three statements
// around and inside the block must all be emitted, so the IR carries four
// print calls rather than the two the dropped block produced.
func TestBareBlockBodyIsEmitted(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    println(1);
    {
        println(2);
        println(3);
    }
    println(4);
}
`, true)
	got := len(bareBlockPrintRe.FindAllString(r.LLVMIR, -1))
	if got != 4 {
		t.Fatalf("the IR carries %d print calls, want 4 (the bare block's two statements must be emitted):\n%s", got, r.LLVMIR)
	}
}

// TestTrailingBareBlockValueIsReturned pins the value half: a trailing bare
// block is the enclosing block's value, so the `ret` operand must be the
// register the block's own expression produced - here the `add`, not a
// constant 0.
func TestTrailingBareBlockValueIsReturned(t *testing.T) {
	r := CompileOK(t, `
fn f(n: i32) -> i32 {
    {
        n + 1
    }
}
fn main() {
    println(f(41))
}
`, true)
	body := functionBody(t, r.LLVMIR, "i32 @kova___f")
	ret := bareBlockRetRe.FindStringSubmatch(body)
	if ret == nil {
		t.Fatalf("no `ret i32 %%reg` in f:\n%s", body)
	}
	def, ok := defsOf(r.LLVMIR)[ret[1]]
	if !ok {
		t.Fatalf("the returned register %s is not defined in the IR:\n%s", ret[1], r.LLVMIR)
	}
	if !strings.HasPrefix(def, "add i32 ") {
		t.Fatalf("f returns %s = %q, want the value the bare block computed (an `add i32`)", ret[1], def)
	}
}
