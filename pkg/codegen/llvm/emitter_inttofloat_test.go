// Tests for lowering an integer-to-float conversion.
//
// The two directions are not interchangeable: `uitofp` reads its operand as
// 0..2^n and `sitofp` reads it as -2^(n-1)..2^(n-1). The emitter used `sitofp`
// for every integer source, so `200u8 as f64` produced -56.0 - the same bits as
// the correct answer, a different number, and nothing in the IR looked wrong
// until a program summed its values and printed a total that was off by 256.
//
// The tests below pin both halves of the rule, because a fix that always emits
// `uitofp` is just the same bug with the sign flipped: a signed source must keep
// its sign.
package llvm

import (
	"strings"
	"testing"
)

// TestUnsignedIntegerToFloatZeroExtends pins the unsigned case: a `u8` payload
// above 127 has to reach f64 as the positive number it denotes.
func TestUnsignedIntegerToFloatZeroExtends(t *testing.T) {
	ir, _ := compileToIR(t, `
fn main() {
    let n: u8 = 200
    let big = n as f64
    println(big)
}
`)
	if !strings.Contains(ir, "uitofp i8") {
		t.Errorf("expected an unsigned conversion for a u8 source in:\n%s", ir)
	}
	if strings.Contains(ir, "sitofp") {
		t.Errorf("a u8 source must not be converted with sitofp in:\n%s", ir)
	}
}

// TestSignedIntegerToFloatSignExtends is the control: an `i8` source keeps its
// sign, so `-5 as f64` is -5.0 and the opcode stays `sitofp`.
func TestSignedIntegerToFloatSignExtends(t *testing.T) {
	ir, _ := compileToIR(t, `
fn main() {
    let n: i8 = -5
    let small = n as f64
    println(small)
}
`)
	if !strings.Contains(ir, "sitofp i8") {
		t.Errorf("expected a signed conversion for an i8 source in:\n%s", ir)
	}
	if strings.Contains(ir, "uitofp") {
		t.Errorf("an i8 source must not be converted with uitofp in:\n%s", ir)
	}
}

// TestUnsignedToFloatAtEveryWidth catches the narrower version of the same bug:
// the opcode is chosen per source type, so it must not be special-cased for one
// width. `usize` and `u64` are the ones an indexing helper reaches for.
func TestUnsignedToFloatAtEveryWidth(t *testing.T) {
	ir, _ := compileToIR(t, `
fn main() {
    let a: u16 = 40000
    let b: u32 = 4000000000
    let c: u64 = 12345678901
    let d: usize = 42
    println(a as f64)
    println(b as f64)
    println(c as f64)
    println(d as f64)
}
`)
	for _, want := range []string{"uitofp i16", "uitofp i32", "uitofp i64"} {
		if !strings.Contains(ir, want) {
			t.Errorf("expected %q in:\n%s", want, ir)
		}
	}
	if strings.Contains(ir, "sitofp") {
		t.Errorf("no signed conversion belongs in this program:\n%s", ir)
	}
}
