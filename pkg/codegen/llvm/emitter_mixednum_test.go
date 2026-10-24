package llvm

import (
	"strings"
	"testing"
)

// Tests for the LLVM IR of mixed-width numeric arithmetic.
//
// The checker now records the type both operands must be computed in
// (sema.BinaryExpr.OperandTy) and this emitter converts both operands to it
// before emitting. Before that, the right operand was converted to the *left*
// operand's type and the result kept that type, so `let a = 1; let b: i64 = 2;
// c = a + b` emitted `add i32` and llc rejected the module:
//
//	'%tmp.8' defined with type 'i32' but expected 'i64'
//
// The same truncation silently corrupted mixed comparisons: `small: i32 < big:
// i64` compared the low 32 bits of big.

// TestMixedWidthAddEmitsWidenedOperation is the core IR regression for the
// addition: the instruction is an i64 add of two i64 operands, and the narrow
// side is sign-extended to get there.
func TestMixedWidthAddEmitsWidenedOperation(t *testing.T) {
	ir, _ := compileToIR(t, `
fn main() {
    let a = 1
    let b: i64 = 2
    println(a + b)
}
`)
	if !strings.Contains(ir, "add i64") {
		t.Errorf("expected an i64 add in:\n%s", ir)
	}
	if strings.Contains(ir, "add i32") {
		t.Errorf("the operands must be computed in i64, but the IR contains an i32 add:\n%s", ir)
	}
	if !strings.Contains(ir, "sext i32") {
		t.Errorf("expected the i32 operand to be sign-extended to i64 in:\n%s", ir)
	}
}

// TestMixedWidthAddWithI64OnTheLeft covers the mirrored operand order, where the
// same rule has to widen the right operand instead.
func TestMixedWidthAddWithI64OnTheLeft(t *testing.T) {
	ir, _ := compileToIR(t, `
fn main() {
    let a: i64 = 3
    let b = 2
    println(a + b)
}
`)
	if !strings.Contains(ir, "add i64") {
		t.Errorf("expected an i64 add in:\n%s", ir)
	}
	if strings.Contains(ir, "add i32") {
		t.Errorf("the operands must be computed in i64, but the IR contains an i32 add:\n%s", ir)
	}
}

// TestMixedWidthComparisonEmitsWidenedComparison is the comparison regression:
// the i64 side must not be truncated to i32 for the compare.
func TestMixedWidthComparisonEmitsWidenedComparison(t *testing.T) {
	ir, _ := compileToIR(t, `
fn f(small: i32, big: i64) -> bool {
    return small < big
}
fn main() {
    println("x")
}
`)
	if !strings.Contains(ir, "icmp slt i64") {
		t.Errorf("expected an i64 comparison in:\n%s", ir)
	}
	if strings.Contains(ir, "icmp slt i32") {
		t.Errorf("the comparison operands must be computed in i64, but the IR compares i32:\n%s", ir)
	}
}

// TestMixedFloatArithmeticEmitsFPExt covers float promotion, which the emitter
// used to get wrong in the other direction: the operands were not converted at
// all, so `f32 + f64` emitted an fadd whose operand type did not match
// ("'%ld.3' defined with type 'float' but expected 'double'"). The conversion
// now lives in numericConvert, which coerce and an explicit cast share.
func TestMixedFloatArithmeticEmitsFPExt(t *testing.T) {
	ir, _ := compileToIR(t, `
fn main() {
    let x: f32 = 1.5f32
    let y: f64 = 2.5
    println(x + y)
}
`)
	if !strings.Contains(ir, "fpext float") {
		t.Errorf("expected the f32 operand to be extended to double in:\n%s", ir)
	}
	if !strings.Contains(ir, "fadd double") {
		t.Errorf("expected a double add in:\n%s", ir)
	}
	if strings.Contains(ir, "fadd float") {
		t.Errorf("the operands must be computed in double, but the IR contains a float add:\n%s", ir)
	}
}

// TestSameTypeArithmeticIsUnchanged is the control: two i32 operands still take
// the i32 path, with no conversion inserted between them.
func TestSameTypeArithmeticIsUnchanged(t *testing.T) {
	ir, _ := compileToIR(t, `
fn main() {
    let a = 1
    let b = 2
    println(a + b)
}
`)
	if !strings.Contains(ir, "add i32") {
		t.Errorf("expected an i32 add for two i32 operands in:\n%s", ir)
	}
}

// TestSameWidthSignMixKeepsTheNarrowInstruction pins the pair that shares an LLVM
// width: `i32 + u32` has no lossless common type, so it keeps the historical rule
// (compute in the left operand's type) and must emit one plain i32 add.
func TestSameWidthSignMixKeepsTheNarrowInstruction(t *testing.T) {
	ir, _ := compileToIR(t, `
fn f(a: i32, b: u32) -> i32 {
    return a + b
}
fn main() {
    println("x")
}
`)
	if !strings.Contains(ir, "add i32") {
		t.Errorf("expected an i32 add in:\n%s", ir)
	}
	if strings.Contains(ir, "add i64") {
		t.Errorf("no conversion is needed for i32 + u32, but the IR contains an i64 add:\n%s", ir)
	}
}

// TestExplicitCastStillUsesTheCastRegister guards the shared conversion helper:
// an explicit `as` conversion must keep emitting (and naming) its own
// instruction.
func TestExplicitCastStillUsesTheCastRegister(t *testing.T) {
	ir, _ := compileToIR(t, `
fn main() {
    let n: i32 = 65
    println(n as i64)
}
`)
	if !strings.Contains(ir, "%cast") {
		t.Errorf("expected the explicit cast to keep its own register prefix in:\n%s", ir)
	}
	if !strings.Contains(ir, "sext i32") {
		t.Errorf("expected a sign extension in:\n%s", ir)
	}
}
