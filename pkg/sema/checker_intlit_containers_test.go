package sema

import (
	"strings"
	"testing"
)

// Tests for integer literals nested inside composite literals.
//
// A literal is typed from its value (i32, or i64 when the value does not fit
// i32) and the position it lands in has to be able to hold that value. The
// first round of this work covered the let, assignment, call-argument,
// return-value and enum-payload positions; the same literal was still
// truncated when it landed in a *struct field* or in an *array element*,
// because checkStructLit stored the field values without ever comparing them
// with the declared field type, and checkArrayLit inferred the element type
// from the first element alone:
//
//	struct P { n: i32 }
//	let p = P { n: 9000000000 }   // accepted, printed 410065408
//	let a = [1, 9000000000]       // [i32; 2], printed 410065408
//
// Both are reported now, and an array literal whose later elements need more
// room is widened instead of truncated.

// TestIntLiteralDoesNotFitStructField is the struct-field regression: the
// literal must not be accepted as the integer constant of an i32 field.
func TestIntLiteralDoesNotFitStructField(t *testing.T) {
	src := `struct P { n: i32 }

fn main() {
    let p = P { n: 9000000000 }
    println(p.n)
}
`
	_, bag := analyze(t, src)
	errs := bag.Errors()
	if len(errs) != 1 {
		t.Fatalf("expected exactly one error, got %d: %v", len(errs), bag.All())
	}
	if want := "integer literal 9000000000 does not fit in i32"; !strings.Contains(errs[0].Message, want) {
		t.Fatalf("error = %q, want it to contain %q", errs[0].Message, want)
	}
}

// TestIntLiteralDoesNotFitStructFieldUnsigned covers a narrow unsigned field,
// which used to truncate 300 to 44.
func TestIntLiteralDoesNotFitStructFieldUnsigned(t *testing.T) {
	src := `struct P { n: u8 }

fn main() {
    let p = P { n: 300 }
    println(p.n)
}
`
	_, bag := analyze(t, src)
	errs := bag.Errors()
	if len(errs) != 1 {
		t.Fatalf("expected exactly one error, got %d: %v", len(errs), bag.All())
	}
	if want := "integer literal 300 does not fit in u8"; !strings.Contains(errs[0].Message, want) {
		t.Fatalf("error = %q, want it to contain %q", errs[0].Message, want)
	}
}

// TestIntLiteralDoesNotFitNestedStructField: the offending literal sits in a
// struct literal that is itself a field value, so the diagnostic has to come
// from the inner literal's own field type.
func TestIntLiteralDoesNotFitNestedStructField(t *testing.T) {
	src := `struct P { n: i32 }
struct O { p: P }

fn main() {
    let o = O { p: P { n: 9000000000 } }
    println(o.p.n)
}
`
	_, bag := analyze(t, src)
	if len(bag.Errors()) != 1 {
		t.Fatalf("expected exactly one error, got: %v", bag.All())
	}
	if !strings.Contains(bag.Errors()[0].Message, "integer literal 9000000000 does not fit in i32") {
		t.Fatalf("error = %q", bag.Errors()[0].Message)
	}
}

// TestStructFieldTypeMismatchIsReported is the non-integer half of the same
// hole: field values are now compared with the field type at all, so a String
// in an i32 field and an integer in a str field are both rejected instead of
// building ill-typed LLVM IR.
func TestStructFieldTypeMismatchIsReported(t *testing.T) {
	src := `struct P { n: i32, s: str }

fn main() {
    let p = P { n: "hello", s: 42 }
    println(p.n)
}
`
	_, bag := analyze(t, src)
	errs := bag.Errors()
	if len(errs) != 2 {
		t.Fatalf("expected two errors, got %d: %v", len(errs), bag.All())
	}
	for _, e := range errs {
		if !strings.Contains(e.Message, "type mismatch in `P`") {
			t.Fatalf("error = %q, want a struct field type mismatch", e.Message)
		}
	}
}

// TestArrayLiteralWidensForLargeLiteral: the element type is inferred from
// every element, so `[1, 9000000000]` is a [i64; 2] and keeps the 64-bit
// value. It used to be a [i32; 2] whose second element printed 410065408.
func TestArrayLiteralWidensForLargeLiteral(t *testing.T) {
	src := `fn main() {
    let a = [1, 9000000000]
    println(a[1])
}
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	init := firstLetInit(t, prog, "main")
	al, ok := init.(*ArrayLit)
	if !ok {
		t.Fatalf("expected an *ArrayLit initialiser, got %T", init)
	}
	if al.Ty == nil || al.Ty.Elem == nil || al.Ty.Elem.Kind != TypeI64 {
		t.Fatalf("array element type = %v, want i64", al.Ty)
	}
	// The first element stays an i32 literal; codegen widens it to the
	// element type when it stores the array.
	if len(al.Elems) != 2 || al.Elems[0].Type() == nil || al.Elems[0].Type().Kind != TypeI32 {
		t.Fatalf("first element type = %v, want i32", al.Elems[0].Type())
	}
}

// TestIntLiteralDoesNotFitArrayElement: with an explicit annotation the element
// type is i32, so the large literal is reported against it - and the generic
// "cannot assign [i64; 2] to [i32; 2]" message does not repeat the diagnostic.
func TestIntLiteralDoesNotFitArrayElement(t *testing.T) {
	src := `fn main() {
    let a: [i32; 2] = [1, 9000000000]
    println(a[1])
}
`
	_, bag := analyze(t, src)
	errs := bag.Errors()
	if len(errs) != 1 {
		t.Fatalf("expected exactly one error, got %d: %v", len(errs), bag.All())
	}
	if want := "integer literal 9000000000 does not fit in i32"; !strings.Contains(errs[0].Message, want) {
		t.Fatalf("error = %q, want it to contain %q", errs[0].Message, want)
	}
}

// TestIntLiteralDoesNotFitArrayElementUnsigned covers the same walk for a
// narrow unsigned element type, which used to be reported with the much less
// useful "cannot assign [i32; 2] to [u8; 2]".
func TestIntLiteralDoesNotFitArrayElementUnsigned(t *testing.T) {
	src := `fn main() {
    let a: [u8; 2] = [1, 300]
    println(a[1])
}
`
	_, bag := analyze(t, src)
	errs := bag.Errors()
	if len(errs) != 1 {
		t.Fatalf("expected exactly one error, got %d: %v", len(errs), bag.All())
	}
	if want := "integer literal 300 does not fit in u8"; !strings.Contains(errs[0].Message, want) {
		t.Fatalf("error = %q, want it to contain %q", errs[0].Message, want)
	}
}

// TestIntLiteralDoesNotFitTupleElement covers the tuple position. Before, the
// tuple was built from the element types and the mismatch only surfaced as an
// llc failure on the { i64, i32 } vs { i32, i32 } store.
func TestIntLiteralDoesNotFitTupleElement(t *testing.T) {
	src := `fn main() {
    let t: (i32, i32) = (9000000000, 1)
    println(t.0)
}
`
	_, bag := analyze(t, src)
	errs := bag.Errors()
	if len(errs) != 1 {
		t.Fatalf("expected exactly one error, got %d: %v", len(errs), bag.All())
	}
	if want := "integer literal 9000000000 does not fit in i32"; !strings.Contains(errs[0].Message, want) {
		t.Fatalf("error = %q, want it to contain %q", errs[0].Message, want)
	}
}

// TestContainerLiteralsStayAccepted is the control: composite literals whose
// values do fit (including an i64 field, an i64 array element and a nested,
// named-typed field) must stay accepted.
func TestContainerLiteralsStayAccepted(t *testing.T) {
	src := `struct P { n: i64, s: str }
struct O { p: P, m: i64 }

fn main() {
    let p = P { n: 42, s: "hi" }
    let o = O { p: p, m: 9000000000 }
    let a: [i64; 2] = [1, 9000000000]
    let x: i64 = 9000000000
    let b = [1, x]
    println(p.n)
    println(o.m)
    println(a[1])
    println(b[1])
}
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	// `let b = [1, x]` must widen to i64 as well: a wider integer element
	// used to be truncated into the first element's i32 slot.
	found := false
	for _, f := range prog.Modules[0].Functions {
		if f.Name != "main" || f.Body == nil {
			continue
		}
		for _, st := range f.Body.Stmts {
			ls, ok := st.(*LetStmt)
			if !ok {
				continue
			}
			if al, ok := ls.Init.(*ArrayLit); ok && len(al.Elems) == 2 {
				if al.Ty == nil || al.Ty.Elem == nil || al.Ty.Elem.Kind != TypeI64 {
					t.Fatalf("widened array element type = %v, want i64", al.Ty)
				}
				found = true
			}
		}
	}
	if !found {
		t.Fatal("the two-element array literal was not found in main")
	}
}

// TestIntLiteralTakesStructFieldType: an unsuffixed integer literal takes the
// declared type of the struct field it fills, exactly as it does in a `let`
// annotation, a call argument or an array element. `Box { v: 7 }` with a `u8`
// field used to be rejected with "type mismatch in `Box`: field `v` has type
// u8, but the value has type i32" although the suffixed `Box { v: 7u8 }` was
// accepted - a disagreement with the documented literal-typing rule.
func TestIntLiteralTakesStructFieldType(t *testing.T) {
	src := `struct Box { v: u8 }
struct Wide { w: u32 }

fn main() {
    let b = Box { v: 7 }
    let w = Wide { w: 70000 }
    println(b.v)
    println(w.w)
}
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	init := firstLetInit(t, prog, "main")
	sl, ok := init.(*StructLit)
	if !ok {
		t.Fatalf("expected a *StructLit initialiser, got %T", init)
	}
	if len(sl.Fields) != 1 || sl.Fields[0].Value.Type() == nil || sl.Fields[0].Value.Type().Kind != TypeU8 {
		t.Fatalf("field value type = %v, want u8", sl.Fields[0].Value.Type())
	}
}

// TestIntLiteralTakesEnumPayloadType is the enum-payload half: `E::A(7)` with a
// `u8` payload used to be rejected with "type mismatch in `E::A`: field 1 has
// type u8, but the argument has type i32" although `E::A(7u8)` worked.
func TestIntLiteralTakesEnumPayloadType(t *testing.T) {
	src := `enum E { A(u8), B(u32) }

fn main() {
    let a = E::A(7)
    match a { E::A(x) => println(x), E::B(y) => println(y) }
    let b = E::B(70000)
    match b { E::A(x) => println(x), E::B(y) => println(y) }
}
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	init := firstLetInit(t, prog, "main")
	el, ok := init.(*EnumLit)
	if !ok {
		t.Fatalf("expected an *EnumLit initialiser, got %T", init)
	}
	if len(el.Args) != 1 || el.Args[0].Type() == nil || el.Args[0].Type().Kind != TypeU8 {
		t.Fatalf("payload argument type = %v, want u8", el.Args[0].Type())
	}
}

// TestIntLiteralOutOfRangeStructFieldAnnotated: retyping the literal from the
// field type must not swallow the range check - a literal that genuinely does
// not fit the narrow field is still reported against that field.
func TestIntLiteralOutOfRangeStructFieldAnnotated(t *testing.T) {
	src := `struct Box { v: u8 }

fn main() {
    let b = Box { v: 300 }
    println(b.v)
}
`
	_, bag := analyze(t, src)
	errs := bag.Errors()
	if len(errs) != 1 {
		t.Fatalf("expected exactly one error, got %d: %v", len(errs), bag.All())
	}
	if want := "integer literal 300 does not fit in u8"; !strings.Contains(errs[0].Message, want) {
		t.Fatalf("error = %q, want it to contain %q", errs[0].Message, want)
	}
}

// TestIntLiteralOutOfRangeEnumPayloadAnnotated is the enum-payload counterpart
// of the range check.
func TestIntLiteralOutOfRangeEnumPayloadAnnotated(t *testing.T) {
	src := `enum E { A(u8) }

fn main() {
    let e = E::A(300)
    match e { E::A(x) => println(x) }
}
`
	_, bag := analyze(t, src)
	errs := bag.Errors()
	if len(errs) != 1 {
		t.Fatalf("expected exactly one error, got %d: %v", len(errs), bag.All())
	}
	if want := "integer literal 300 does not fit in u8"; !strings.Contains(errs[0].Message, want) {
		t.Fatalf("error = %q, want it to contain %q", errs[0].Message, want)
	}
}

// TestStructFieldValueMismatchAnnotated: a value of another type is still a
// genuine mismatch and keeps its diagnostic rather than being silently
// retyped.
func TestStructFieldValueMismatchAnnotated(t *testing.T) {
	src := `struct Box { v: u8 }

fn main() {
    let x: i32 = 5
    let b = Box { v: x }
    println(b.v)
}
`
	_, bag := analyze(t, src)
	errs := bag.Errors()
	if len(errs) != 1 {
		t.Fatalf("expected exactly one error, got %d: %v", len(errs), bag.All())
	}
	if want := "type mismatch in `Box`: field `v` has type u8, but the value has type i32"; !strings.Contains(errs[0].Message, want) {
		t.Fatalf("error = %q, want it to contain %q", errs[0].Message, want)
	}
}

// TestEnumPayloadValueMismatchAnnotated is the enum-payload counterpart.
func TestEnumPayloadValueMismatchAnnotated(t *testing.T) {
	src := `enum E { A(u8) }

fn main() {
    let x: i32 = 5
    let e = E::A(x)
    match e { E::A(y) => println(y) }
}
`
	_, bag := analyze(t, src)
	errs := bag.Errors()
	if len(errs) != 1 {
		t.Fatalf("expected exactly one error, got %d: %v", len(errs), bag.All())
	}
	if want := "type mismatch in `E::A`: field 1 has type u8, but the argument has type i32"; !strings.Contains(errs[0].Message, want) {
		t.Fatalf("error = %q, want it to contain %q", errs[0].Message, want)
	}
}
