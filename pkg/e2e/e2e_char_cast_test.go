package e2e

import (
	"strings"
	"testing"
)

// `as char`, at the IR level.
//
// A char is the 32-bit code point stored as `i32` (llvmType(sema.TypeChar) is
// "i32"), but sema models char as its own kind, so Type.IsInteger() is false
// for it. numericConvert keyed its integer conversions on IsInteger() alone, so
// an `as char` cast from any other integer width was emitted at the source
// width: `./kova check` accepted the program and llc rejected the module.
//
//	let b: u8 = 65u8; let c: char = b as char; println(c)
//	llc: error: '%ld.3' defined with type 'i8' but expected 'i32'
//	     store i32 %ld.3, i32* %v.2
//
// and `println(67i64 as char)` failed the same way on
// `call void @kova_print_char(i32)`. Only the i32 case worked, because there the
// widths happen to match. These tests read the register definitions, since a
// call line writes the parameter type it declares and so looks identical in the
// broken and the fixed module.

// printCharOperand returns the type and value a kova_print_char call received,
// e.g. ("i32", "%cast.5") or ("i32", "10") for a literal.
func printCharOperand(line string) (string, string) {
	const marker = "call void @kova_print_char("
	i := strings.Index(line, marker)
	if i < 0 {
		return "", ""
	}
	rest := line[i+len(marker):]
	end := strings.Index(rest, ")")
	if end < 0 {
		return "", ""
	}
	fields := strings.Fields(strings.TrimSpace(rest[:end]))
	if len(fields) != 2 {
		return "", ""
	}
	return fields[0], fields[1]
}

// TestCharCastNarrowsToCharWidth pins the cast site: every value handed to
// kova_print_char after an `as char` cast must be defined as an i32, and the
// conversions from the narrower and wider sources must be present.
func TestCharCastNarrowsToCharWidth(t *testing.T) {
	r := CompileOK(t, `
extern "C" fn malloc(n: usize) -> *u8;

fn main() {
    let b: u8 = 65u8
    let c: char = b as char
    println(c)
    println(67i64 as char)
    println(68u32 as char)
    let p: *u8 = malloc(4)
    *p = 72u8
    println((*p) as char)
    let w: u8 = 73u8
    println(w as char)
}
`, true)
	body := functionBody(t, r.LLVMIR, "i32 @__kova_main()")
	defs := definitionsOf(body)

	if !strings.Contains(body, "zext i8") || !strings.Contains(body, " to i32") {
		t.Errorf("expected an i8 source to be zero-extended to the i32 char width:\n%s", body)
	}
	if !strings.Contains(body, "trunc i64") || !strings.Contains(body, "to i32") {
		t.Errorf("expected an i64 source to be truncated to the i32 char width:\n%s", body)
	}

	prints := 0
	for _, line := range strings.Split(body, "\n") {
		opTy, op := printCharOperand(line)
		if op == "" {
			continue
		}
		// The newline printed by println is an i32 literal and needs no
		// definition.
		if !strings.HasPrefix(op, "%") {
			prints++
			continue
		}
		def, ok := defs[op]
		if !ok {
			t.Errorf("`%s` reaches kova_print_char from a register this function never defines:\n%s", op, line)
			continue
		}
		prints++
		if opTy != "i32" {
			t.Errorf("print_char operand `%s` is declared %s, not i32:\n%s", op, opTy, line)
		}
		got := resultTypeOf(def.rhs)
		if got == "" {
			t.Errorf("cannot read the type `%s` is defined with, so the width cannot be checked here:\n%s",
				op, def.rhs)
			continue
		}
		if got != "i32" {
			t.Errorf("`%s` is defined as %s but handed to a char parameter of i32:\n%s\n%s",
				op, got, def.rhs, line)
		}
	}
	if prints == 0 {
		t.Fatal("the module contains no kova_print_char call, so nothing was checked")
	}
}

// TestCharCastToIntegerWidens pins the other direction, which numericConvert's
// IsInteger() test also skipped: `c as i64` handed an i32 char register to an
// i64 slot, and `c as f64` handed it to a double parameter.
func TestCharCastToIntegerWidens(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    let c: char = 'A'
    let n: i64 = c as i64
    let f: f64 = c as f64
    println(n)
    println(f)
}
`, true)
	body := functionBody(t, r.LLVMIR, "i32 @__kova_main()")
	if !strings.Contains(body, "zext i32") || !strings.Contains(body, " to i64") {
		t.Errorf("expected a char widened to i64 as an integer:\n%s", body)
	}
	if !strings.Contains(body, "uitofp i32") || !strings.Contains(body, "to double") {
		t.Errorf("expected a char converted to f64 through uitofp:\n%s", body)
	}
}
