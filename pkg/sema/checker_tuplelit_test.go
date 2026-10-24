package sema

import (
	"strings"
	"testing"
)

// Tests for the element types of a tuple literal.
//
// A tuple literal used to be typed from its elements alone: checkTupleLit never
// looked at the tuple type of the position the literal landed in, and the
// assignability check between two tuples fell through to the pointer comparison
// of two nil `Named` back-references and returned true for *any* tuple pair.
// The result was that a tuple whose elements disagreed with the declared tuple
// type was accepted by the checker and only failed later, inside llc, on
// ill-typed LLVM IR:
//
//	let x: i64 = 5
//	let t: (i32, i32) = (x, 1)   // llc: '%tupval.8' defined with type
//	                             //      '{ i64, i32 }' but expected '{ i32, i32 }'
//	let u: (i64, String) = (1, "x")   // '{ i32, { ptr, i64 } }' vs
//	                                  // '{ i64, { ptr, i64, i64 } }'
//
// The elements are now lowered at the declared element type (so a &str element
// of a `String` slot is still allocated as a String, exactly like a struct
// field) and a tuple whose element types genuinely disagree is reported at
// check time with a source-spanned "cannot assign ..." diagnostic.

// TestTupleElementTypeMismatchIsReported: the elements are compared with the
// declared element types, so an i64 value in an i32 slot is rejected here
// instead of reaching the backend.
func TestTupleElementTypeMismatchIsReported(t *testing.T) {
	src := `fn main() {
    let x: i64 = 5
    let t: (i32, i32) = (x, 1)
    println(t.0)
}
`
	_, bag := analyze(t, src)
	errs := bag.Errors()
	if len(errs) != 1 {
		t.Fatalf("expected exactly one error, got %d: %v", len(errs), bag.All())
	}
	if want := "cannot assign (i64, i32) to (i32, i32)"; !strings.Contains(errs[0].Message, want) {
		t.Fatalf("error = %q, want it to contain %q", errs[0].Message, want)
	}
}

// TestTupleElementStringMismatchIsReported covers the same hole one element
// over: the second slot is a String, so the &str literal is coerced (and the
// tuple really does hold a String), while the first slot reports the i32/i64
// disagreement that used to break llc.
//
// The first element is a *value* (`n: i32`) rather than a literal: an integer
// literal in an element position takes the declared element type (i64) directly,
// so `(1, "x")` is now a well-typed `(i64, String)` and the mismatch has to be
// spelled with a value whose type really is i32.
func TestTupleElementStringMismatchIsReported(t *testing.T) {
	src := `fn main() {
    let n: i32 = 1
    let t: (i64, String) = (n, "x")
    println(t.1)
}
`
	_, bag := analyze(t, src)
	errs := bag.Errors()
	if len(errs) != 1 {
		t.Fatalf("expected exactly one error, got %d: %v", len(errs), bag.All())
	}
	if want := "cannot assign (i32, String) to (i64, String)"; !strings.Contains(errs[0].Message, want) {
		t.Fatalf("error = %q, want it to contain %q", errs[0].Message, want)
	}
}

// TestTupleLiteralElementCountMismatchIsReported: a tuple literal of the wrong
// arity is a type error too, not a backend failure.
func TestTupleLiteralElementCountMismatchIsReported(t *testing.T) {
	src := `fn main() {
    let t: (i32, i32) = (1, 2, 3)
    println(t.0)
}
`
	_, bag := analyze(t, src)
	if len(bag.Errors()) == 0 {
		t.Fatalf("expected an error for the 3-element literal in a 2-element slot, got none")
	}
}

// TestTupleLiteralStaysAccepted is the control: tuple literals whose elements
// do match the declared tuple type - including the &str -> String coercion of
// a String slot and a literal that only fits i64 - must stay accepted, and the
// elements must be lowered at the declared type.
func TestTupleLiteralStaysAccepted(t *testing.T) {
	src := `fn main() {
    let a: (i32, String) = (1, "x")
    let b: (i64, i64) = (9000000000, 9000000001)
    let c: (i32, i64) = (a.0, b.1)
    println(a.0)
    println(a.1)
    println(b.0)
    println(b.1)
    println(c.0)
    println(c.1)
}
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	var found int
	for _, f := range prog.Modules[0].Functions {
		if f.Name != "main" || f.Body == nil {
			continue
		}
		for _, st := range f.Body.Stmts {
			ls, ok := st.(*LetStmt)
			if !ok {
				continue
			}
			tl, ok := ls.Init.(*TupleLit)
			if !ok {
				continue
			}
			for _, el := range tl.Elems {
				// The &str element of the String slot is stored through a
				// real &str -> String coercion, not as a bare &str view.
				if ls.Name == "a" && el.Type().Kind == TypeStrRef {
					t.Fatalf("element of a String slot is still a &str: %v", el.Type())
				}
			}
			found++
		}
	}
	if found != 3 {
		t.Fatalf("found %d tuple-literal initialisers in main, want 3", found)
	}
}

// TestTupleLiteralElementTakesDeclaredElementType: an unsuffixed integer literal
// in an element position takes the declared element type, so
// `let t: (i64, String) = (1, "x")` is accepted and really holds an i64 (this
// used to be rejected with "cannot assign (i32, String) to (i64, String)"
// because the element kept the i32 default of all integer literals).
func TestTupleLiteralElementTakesDeclaredElementType(t *testing.T) {
	src := `fn main() {
    let t: (i64, String) = (1, "x")
    let u: (u8, u32) = (255, 1)
    println(t.1)
    println(u.0)
}
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	seen := map[string]bool{}
	for _, f := range prog.Modules[0].Functions {
		if f.Name != "main" || f.Body == nil {
			continue
		}
		for _, st := range f.Body.Stmts {
			ls, ok := st.(*LetStmt)
			if !ok {
				continue
			}
			tl, ok := ls.Init.(*TupleLit)
			if !ok {
				continue
			}
			seen[ls.Name] = true
			for i, el := range tl.Elems {
				want := ls.Ty.Fields[i].Type
				if el.Type() != want {
					t.Errorf("%s.%d has type %s, want the declared element type %s", ls.Name, i, el.Type(), want)
				}
			}
		}
	}
	for _, name := range []string{"t", "u"} {
		if !seen[name] {
			t.Errorf("no tuple-literal initialiser for %s was found", name)
		}
	}
}

// TestNestedTupleFieldAccessIsTyped covers the spelling the earlier tests in
// this file had to avoid: `c.0.0` was rejected by the *parser* (the lexer scans
// the digits after the second dot as one FLOAT token), so a nested tuple could
// not be indexed at all. The two accesses are now chained and typed through both
// levels, which is what makes an inner element reachable.
func TestNestedTupleFieldAccessIsTyped(t *testing.T) {
	src := `fn main() {
    let c = ((1, 2), 3)
    let x: i32 = c.0.0
    let d = (((5, 6), 7), 8)
    let y: i32 = d.0.0.1
    let s = ((1, 2), "hi")
    let z: String = s.1
    println(x)
    println(y)
    println(z)
}
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	// The initialiser of `x` must be a field access on a field access, and the
	// outer access must carry the inner tuple's element type (i32).
	var checked int
	for _, f := range prog.Modules[0].Functions {
		if f.Name != "main" || f.Body == nil {
			continue
		}
		for _, st := range f.Body.Stmts {
			ls, ok := st.(*LetStmt)
			if !ok || (ls.Name != "x" && ls.Name != "y") {
				continue
			}
			outer, ok := ls.Init.(*FieldExpr)
			if !ok {
				t.Fatalf("%s: initialiser is %T, want *FieldExpr", ls.Name, ls.Init)
			}
			inner, ok := outer.Recv.(*FieldExpr)
			if !ok {
				t.Fatalf("%s: receiver is %T, want the *FieldExpr* of the nested access", ls.Name, outer.Recv)
			}
			if inner.Recv == nil {
				t.Fatalf("%s: the inner field access has no receiver", ls.Name)
			}
			if outer.Ty == nil || outer.Ty.Kind != TypeI32 {
				t.Errorf("%s: nested access has type %v, want i32", ls.Name, outer.Ty)
			}
			checked++
		}
	}
	if checked != 2 {
		t.Errorf("checked %d nested initialisers, want 2", checked)
	}
}

// TestNestedTupleFieldOutOfRangeIsReported is the negative half: the second
// index is checked against the *inner* tuple's arity, so `c.0.5` is rejected
// instead of being accepted (or dying in the backend).
func TestNestedTupleFieldOutOfRangeIsReported(t *testing.T) {
	src := `fn main() {
    let c = ((1, 2), 3)
    println(c.0.5)
}
`
	_, bag := analyze(t, src)
	errs := bag.Errors()
	if len(errs) == 0 {
		t.Fatalf("expected a diagnostic for the out-of-range nested index, got none")
	}
	if want := "tuple index out of range"; !strings.Contains(errs[0].Message, want) {
		t.Fatalf("error = %q, want it to contain %q", errs[0].Message, want)
	}
}
