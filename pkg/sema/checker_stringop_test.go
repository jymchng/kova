package sema

import (
	"strings"
	"testing"
)

// Tests for binary operators with string operands.
//
// `+` on two strings and `==`/`!=` on two strings used to type-check and then
// lower to invalid LLVM IR: checkBinary fell through to the numeric paths
// (reportNoCommonOperandType deliberately stays silent when neither operand is
// numeric), so `a + b` emitted no instruction at all and `a == b` emitted
// `icmp` on a struct. `kova check` printed "OK: 1 file(s) type-checked" and
// the program failed inside llc:
//
//	error: use of undefined value '%tmp.11'
//	  %sptr.13 = extractvalue { i8*, i64 } %tmp.11, 0
//	error: icmp requires integer operands
//	  %tmp.9 = icmp eq { i8*, i64 } %ld.5, %sval2.8
//
// The checker now has an explicit string rule (checkStringBinary): `+` yields
// an owned String, the six comparison operators yield Bool, and every other
// operator applied to a string is rejected at the source location.

// TestStringPlusIsOwnedString pins the result type of concatenation. The
// `String` annotation only accepts the concatenation if `+` really produced an
// owned String: there is no implicit &str -> String conversion in this
// direction, so a &str-typed result would be rejected here.
func TestStringPlusIsOwnedString(t *testing.T) {
	_, bag := analyze(t, `fn main() {
    let a = "x"
    let b = "y"
    let s: String = a + b
    println(s)
}
`)
	requireNoErrors(t, bag)
}

// TestStringPlusWithOwnedAndBorrowedOperands covers the three operand
// spellings of a concatenation: both borrowed, owned + borrowed, and
// borrowed + owned. Each operand is extracted by its own struct shape later,
// so all three have to type-check.
func TestStringPlusWithOwnedAndBorrowedOperands(t *testing.T) {
	_, bag := analyze(t, `fn main() {
    let owned: String = "o"
    let borrowed = "b"
    let a: String = owned + borrowed
    let b: String = borrowed + owned
    let c: String = owned + owned
    println(a)
    println(b)
    println(c)
}
`)
	requireNoErrors(t, bag)
}

// TestStringComparisonsAreBool: a string comparison produces a real Bool, so
// it can be used as an `if` condition instead of only being printed.
func TestStringComparisonsAreBool(t *testing.T) {
	_, bag := analyze(t, `fn main() {
    let a = "x"
    if a == "x" {
        println("eq")
    }
    let ordered = a < "y"
    println(ordered)
}
`)
	requireNoErrors(t, bag)
}

// TestStringPlusNonStringIsReported: adding a number to a string cannot mean
// anything, so it is a check-time error rather than a broken module.
func TestStringPlusNonStringIsReported(t *testing.T) {
	_, bag := analyze(t, `fn main() {
    let a = "x"
    println(a + 1)
}
`)
	requireErrorContaining(t, bag, "cannot apply '+' to &str and i32")
}

// TestStringArithmeticOperatorsAreReported: the other arithmetic operators
// have no meaning for strings either, and used to be accepted silently (the
// emitter produced no instruction for them, so the value was undefined).
func TestStringArithmeticOperatorsAreReported(t *testing.T) {
	for _, op := range []string{"-", "*", "/", "%", "&", "|", "^"} {
		_, bag := analyze(t, `fn main() {
    let a = "x"
    let b = "y"
    println(a `+op+` b)
}
`)
		if !bag.HasErrors() {
			t.Errorf("operator %q on two strings was accepted; want a diagnostic", op)
			continue
		}
		found := false
		for _, d := range bag.Errors() {
			if strings.Contains(d.Message, "a string supports concatenation with '+'") {
				found = true
			}
		}
		if !found {
			t.Errorf("operator %q: want the string-operand diagnostic, got %v", op, bag.Errors())
		}
	}
}

// TestStringCompareWithNonStringIsReported keeps the long-standing "cannot
// compare" diagnostic for a string against a value of another type.
func TestStringCompareWithNonStringIsReported(t *testing.T) {
	_, bag := analyze(t, `fn main() {
    let a = "x"
    println(a == 1)
}
`)
	requireErrorContaining(t, bag, "cannot compare &str with i32")
}
