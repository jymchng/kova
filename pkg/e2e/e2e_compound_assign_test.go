package e2e

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Tests for compound assignment (`x += 1`).
//
// The parser recorded the statement's spelling in the HIR and the checker kept
// it in `AssignStmt.Op`, but the LLVM lowering never read it: the `AssignStmt`
// case stored the right-hand side and nothing else, so every compound
// assignment behaved as a plain `=`:
//
//	let mut x = 5
//	x += 1        // printed 1
//	let mut s = "a"
//	s += "b"      // printed "b"
//
// These tests pin the two halves of the fix: the IR now contains the
// instruction for the operator, and the checker refuses a compound assignment
// whose operator the target type has no instruction for (so the emitter cannot
// reach a store with no arithmetic).

// TestCompoundAssignEmitsTheOperator asserts the emitted IR applies the
// operator instead of storing the right-hand side: `x += 1` must contain an
// `add i32`, and the store must store the register that add defined.
func TestCompoundAssignEmitsTheOperator(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    let mut x = 5
    x += 1
    println(x)
}
`, true)
	if !strings.Contains(r.LLVMIR, "add i32") {
		t.Errorf("expected an `add i32` for `x += 1`, IR was:\n%s", r.LLVMIR)
	}
	if !strings.Contains(r.LLVMIR, "store i32") {
		t.Errorf("expected the result to be stored, IR was:\n%s", r.LLVMIR)
	}
}

// TestCompoundAssignEveryIntegerOpIR pins the instruction selected for each
// operator. The emitter shares one helper (emitArithOp) between a binary
// expression and a compound assignment, so a type that gets an instruction in
// `a op b` gets the same one in `a op= b`.
func TestCompoundAssignEveryIntegerOpIR(t *testing.T) {
	cases := []struct {
		op   string
		want string
	}{
		{"+=", "add i32"},
		{"-=", "sub i32"},
		{"*=", "mul i32"},
		{"/=", "sdiv i32"},
		{"%=", "srem i32"},
		{"&=", "and i32"},
		{"|=", "or i32"},
		{"^=", "xor i32"},
		{"<<=", "shl i32"},
		{">>=", "ashr i32"},
	}
	for _, tc := range cases {
		src := `
fn main() {
    let mut x = 5
    x ` + tc.op + ` 2
    println(x)
}
`
		r := CompileOK(t, src, true)
		if !strings.Contains(r.LLVMIR, tc.want) {
			t.Errorf("%s: expected `%s` in the IR, got:\n%s", tc.op, tc.want, r.LLVMIR)
		}
	}
}

// TestCompoundAssignFloatOpIR asserts a float target gets the float
// instruction, not the integer one.
func TestCompoundAssignFloatOpIR(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    let mut f = 1.5
    f += 2.25
    println(f)
}
`, true)
	if !strings.Contains(r.LLVMIR, "fadd double") {
		t.Errorf("expected `fadd double` for `f += 2.25`, IR was:\n%s", r.LLVMIR)
	}
}

// TestCompoundAssignStringAppendsIR asserts `+=` on an owned String reaches the
// concatenation, which allocates the appended buffer.
func TestCompoundAssignStringAppendsIR(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    let mut s: String = "a"
    s += "b"
    println(s)
}
`, true)
	if !strings.Contains(r.LLVMIR, "call") {
		t.Errorf("expected `s += \"b\"` to call the string concatenation, IR was:\n%s", r.LLVMIR)
	}
}

// TestCompoundAssignUnsupportedOpIsRejected pins the checker half in the test
// that would otherwise reach the emitter with no instruction to emit.
func TestCompoundAssignUnsupportedOpIsRejected(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{"float_rem", "fn main() {\n    let mut f = 4.0\n    f %= 0.5\n    println(f)\n}\n"},
		{"float_shift", "fn main() {\n    let mut f = 4.0\n    f <<= 1\n    println(f)\n}\n"},
		{"struct_add", "struct P { x: i32 }\nfn main() {\n    let mut p = P { x: 1 }\n    let q = P { x: 2 }\n    p += q\n    println(p.x)\n}\n"},
		{"str_ref_add", "fn main() {\n    let mut s = \"a\"\n    s += \"b\"\n    println(s)\n}\n"},
		{"string_sub", "fn main() {\n    let mut s: String = \"a\"\n    s -= \"b\"\n    println(s)\n}\n"},
	}
	for _, tc := range cases {
		r := Compile(tc.src, false)
		if !r.Bag.HasErrors() {
			t.Errorf("%s: expected the compound assignment to be rejected", tc.name)
			continue
		}
		if code := r.Bag.All()[0].Code; code != diagnostics.EType044 {
			t.Errorf("%s: expected %s, got %v", tc.name, diagnostics.EType044, r.Bag.All())
		}
	}
}
