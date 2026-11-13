package e2e

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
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

// `as char` at check time, not only at emission.
//
// The tests above read the IR, which means they can only fail for a program the
// checker accepted. Two sources it accepted had no conversion at all, so they
// never reached a correct module: `let c: char = "x" as char` emitted a
// two-word `{ ptr, i64 }` into the i32 slot of the char and llc rejected the
// store, and `true as char` emitted `store i32 true` ("constant expression type
// mismatch: got type 'i1' but expected 'i32'"). Casts of both were diagnosed
// in sema as E-TYPE-045 instead: a cast to `char` takes an integer of any
// width, a `char` or a float, and nothing else.

// charCastProgram wraps a cast statement in a program that declares one value
// of every type a cast used to accept silently.
func charCastProgram(stmt string) string {
	return `
extern "C" fn malloc(n: usize) -> *u8;
struct S { n: i32 }
fn mk() -> String { let s: String = "x"; return s }
fn main() {
    let p: *u8 = malloc(1)
    let mut v: Vec[i32] = Vec::new[i32]()
    v.push(1)
    let s: String = mk()
    let t: (i32, i32) = (1, 2)
    ` + stmt + `
}
`
}

// TestCharCastRejectsSourcesWithNoConversion pins the check-time half: the
// program is rejected before codegen, with one rule-naming diagnostic that
// names the source type and the accepted set.
func TestCharCastRejectsSourcesWithNoConversion(t *testing.T) {
	cases := []struct {
		name string
		stmt string
		src  string
	}{
		{"string literal", `let c: char = "x" as char; println(c)`, "&str"},
		{"owned String", `let c: char = s as char; println(c)`, "String"},
		{"bool", `let c: char = true as char; println(c)`, "bool"},
		{"unit", `let c: char = () as char; println(c)`, "()"},
		{"pointer", `let c: char = p as char; println(c)`, "*u8"},
		{"struct", `let c: char = S { n: 1 } as char; println(c)`, "S"},
		{"vec", `let c: char = v as char; println(c)`, "Vec<i32>"},
		{"tuple", `let c: char = t as char; println(c)`, "(i32, i32)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := CompileFail(t, charCastProgram(tc.stmt))
			if !HasErrorContaining(r.Bag, "cannot cast "+tc.src+" to char") {
				t.Fatalf("expected a diagnostic naming the source type %s, got: %v", tc.src, r.Bag.All())
			}
			if !HasErrorContaining(r.Bag, "takes an integer of any width, a `char` or a float (f16, f32 or f64)") {
				t.Errorf("the diagnostic must name the accepted set, got: %v", r.Bag.All())
			}
			// One diagnostic, at the cast: the annotation it is written in must
			// not report the consequence a second time.
			if n := len(r.Bag.Errors()); n != 1 {
				t.Errorf("expected exactly 1 error, got %d: %v", n, r.Bag.Errors())
			}
			for _, d := range r.Bag.All() {
				if d.Code != diagnostics.EType045 {
					t.Errorf("unexpected diagnostic %s: %s", d.Code, d.Message)
				}
			}
			if r.HasIR || r.LLVMIR != "" {
				t.Error("a rejected cast still reached codegen")
			}
		})
	}
}

// TestCharCastAcceptedSourcesEmitConsistentStores is the other direction of
// "nothing that passes check can fail in llc": every source a char cast does
// accept is compiled, and the module is put through the store-type resolver
// (the rule llc's verifier applies) so a value of one width can never be stored
// into a slot of another without the test saying so.
func TestCharCastAcceptedSourcesEmitConsistentStores(t *testing.T) {
	r := CompileOK(t, charCastProgram(`
    let c1: char = 65 as char
    let c2: char = 65u8 as char
    let c3: char = 65i8 as char
    let c4: char = 65u16 as char
    let c5: char = 65i16 as char
    let c6: char = 65u32 as char
    let c7: char = 65i32 as char
    let c8: char = 65u64 as char
    let c9: char = 65i64 as char
    let c10: char = 65usize as char
    let c11: char = 65isize as char
    let c12: char = 'A' as char
    let f16v: f16 = 65.0 as f16
    let c13: char = f16v as char
    let f32v: f32 = 65.5 as f32
    let c14: char = f32v as char
    let f64v: f64 = 65.5 as f64
    let c15: char = f64v as char
    println(c1); println(c2); println(c3); println(c4); println(c5)
    println(c6); println(c7); println(c8); println(c9); println(c10)
    println(c11); println(c12); println(c13); println(c14); println(c15)
`), true)
	if r.LLVMIR == "" {
		t.Fatal("no IR was emitted for a program whose casts are all valid")
	}
	mismatches, unknown := irStoreTypeReport(r.LLVMIR)
	for _, m := range mismatches {
		t.Errorf("store type mismatch: %s", m)
	}
	if len(unknown) > 0 {
		t.Logf("%d store value(s) came from an opcode the resolver does not model: %v", len(unknown), unknown)
	}
}
