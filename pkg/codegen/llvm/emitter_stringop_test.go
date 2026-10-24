package llvm

import (
	"strings"
	"testing"
)

// Tests for the LLVM IR of binary operators on string operands.
//
// A string is a struct at the LLVM level ({ i8*, i64 } for `&str` and
// { i8*, i64, i64 } for `String`), so the numeric lowering used to emit either
// nothing at all (`a + b` left its result register undefined: "use of
// undefined value '%tmp.11'") or an `icmp` on a struct ("icmp requires
// integer operands"). `+` now calls kova_str_concat and the comparison
// operators call the runtime byte-comparison helpers, which is what the
// literal-pattern path (emitLitPatternCond) already did.

// TestStringConcatLowersToRuntimeCall: the concatenation is a kova_str_concat
// call and the result is built as the owned String shape.
func TestStringConcatLowersToRuntimeCall(t *testing.T) {
	ir, _ := compileToIR(t, `
fn main() {
    let a = "x"
    let b = "y"
    println(a + b)
}
`)
	if !strings.Contains(ir, "call i8* @kova_str_concat") {
		t.Errorf("expected a kova_str_concat call in:\n%s", ir)
	}
	if !strings.Contains(ir, "insertvalue { i8*, i64, i64 }") {
		t.Errorf("expected the concatenation to build a String value in:\n%s", ir)
	}
}

// TestStringEqualityLowersToByteComparison: `==` is a call to kova_str_eq, and
// the struct is never handed to `icmp`.
func TestStringEqualityLowersToByteComparison(t *testing.T) {
	ir, _ := compileToIR(t, `
fn main() {
    let a = "x"
    if a == "x" {
        println("eq")
    }
}
`)
	if !strings.Contains(ir, "call i32 @kova_str_eq") {
		t.Errorf("expected a kova_str_eq call in:\n%s", ir)
	}
	if strings.Contains(ir, "icmp eq { i8*, i64 }") {
		t.Errorf("string equality must not compare the struct with icmp:\n%s", ir)
	}
}

// TestStringInequalityLowersToInvertedByteComparison: `!=` reuses the equality
// helper and negates the i1.
func TestStringInequalityLowersToInvertedByteComparison(t *testing.T) {
	ir, _ := compileToIR(t, `
fn main() {
    let a = "x"
    if a != "y" {
        println("ne")
    }
}
`)
	if !strings.Contains(ir, "call i32 @kova_str_eq") {
		t.Errorf("expected a kova_str_eq call for != in:\n%s", ir)
	}
	if !strings.Contains(ir, "xor i1") {
		t.Errorf("expected the != result to be the inverted comparison in:\n%s", ir)
	}
}

// TestStringOrderingLowersToCmp: the ordering operators compare the
// kova_str_cmp result against zero.
func TestStringOrderingLowersToCmp(t *testing.T) {
	ir, _ := compileToIR(t, `
fn main() {
    let a = "x"
    let b = "y"
    println(a < b)
    println(a >= b)
    println(a > b)
    println(a <= b)
}
`)
	if !strings.Contains(ir, "call i32 @kova_str_cmp") {
		t.Errorf("expected kova_str_cmp for string ordering in:\n%s", ir)
	}
	for _, pred := range []string{"icmp slt i32", "icmp sgt i32", "icmp sle i32", "icmp sge i32"} {
		if !strings.Contains(ir, pred) {
			t.Errorf("expected %q on the comparison result in:\n%s", pred, ir)
		}
	}
}

// TestStringConcatWithOwnedOperandExtractsByShape: an owned String and a
// borrowed &str operand are extracted by their own struct shapes, in both
// operand orders.
func TestStringConcatWithOwnedOperandExtractsByShape(t *testing.T) {
	ir, _ := compileToIR(t, `
fn main() {
    let owned: String = "o"
    let borrowed = "b"
    println(owned + borrowed)
    println(borrowed + owned)
}
`)
	if !strings.Contains(ir, "call i8* @kova_str_concat") {
		t.Errorf("expected a kova_str_concat call in:\n%s", ir)
	}
	if !strings.Contains(ir, "extractvalue { i8*, i64, i64 }") || !strings.Contains(ir, "extractvalue { i8*, i64 }") {
		t.Errorf("expected both string shapes to be extracted in:\n%s", ir)
	}
}
