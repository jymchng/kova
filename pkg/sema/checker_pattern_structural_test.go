package sema

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Tests for structural pattern matching (PRD p2-07): the sequence pattern in a
// `match` arm, or-pattern binding unification, and the per-pattern binding rules.
//
// The arm form is the part of the matcher that had to become *refutable*: a `let`
// pattern must match by construction (p2-05 rejects anything that cannot be proven
// to match), while an arm may fail and its failure is what the next arm is for.
// That difference is where the cases below live.

// TestSeqPatternArityMustEqualAFixedArrayLength pins the dead-arm hole: the
// emitted test compares the pattern's element count against an array's static
// length, so a rest-less pattern with a different count can never match. It used
// to type-check and the arm silently never ran - dead code that exhaustiveness
// still counted as live.
func TestSeqPatternArityMustEqualAFixedArrayLength(t *testing.T) {
	_, bag := analyze(t, `fn main() {
    let xs = [1, 2, 3]
    match xs {
        [a, b] => println(a + b)
        _ => println(0)
    }
}
`)
	errs := bag.Errors()
	if len(errs) != 1 {
		t.Fatalf("expected exactly one diagnostic, got %d: %v", len(errs), errs)
	}
	if errs[0].Code != diagnostics.EUnpackArity {
		t.Fatalf("code = %s, want %s", errs[0].Code, diagnostics.EUnpackArity)
	}
	if !strings.Contains(errs[0].Message, "this arm can never match") {
		t.Fatalf("message does not say the arm is dead: %q", errs[0].Message)
	}
	if !strings.Contains(errs[0].Message, "binds 2 element(s), but the array has 3") {
		t.Fatalf("message does not name both lengths: %q", errs[0].Message)
	}
}

// TestSeqPatternOnAFixedArrayAcceptsEqualArityAndAnyRest: the two spellings that
// can match keep working - exactly as many elements as the array, or a rest.
func TestSeqPatternOnAFixedArrayAcceptsEqualArityAndAnyRest(t *testing.T) {
	_, bag := analyze(t, `fn main() {
    let xs = [1, 2, 3]
    match xs {
        [a, b, c] => println(a + b + c)
        [only, ..rest] => println(only + len(rest))
        [.., last] => println(last)
        _ => println(0)
    }
}
`)
	if errs := bag.Errors(); len(errs) != 0 {
		t.Fatalf("a sequence pattern whose arity can match an array was rejected: %v", errs)
	}
}

// TestSeqPatternArityIsOnlyATestForRuntimeLengths: a slice has no compile-time
// length, so every arity is legal there and becomes the arm's run-time test. Only
// a fixed-length scrutinee can be told apart.
func TestSeqPatternArityIsOnlyATestForRuntimeLengths(t *testing.T) {
	_, bag := analyze(t, `fn main() {
    let xs = [1, 2, 3]
    let s = xs[..]
    match s {
        [a, b] => println(a + b)
        [a, b, c, d] => println(a + d)
        _ => println(0)
    }
}
`)
	if errs := bag.Errors(); len(errs) != 0 {
		t.Fatalf("a sequence pattern over a slice was rejected: %v", errs)
	}
}

// TestOrPatternSharesOneVariablePerName: the alternatives of an or-pattern must
// write the *same* variables, because the arm body is compiled once. Before
// unification each alternative bound its own `y`, and the emitter's "always match"
// default meant the body read a slot nobody had written.
func TestOrPatternSharesOneVariablePerName(t *testing.T) {
	prog, bag := analyze(t, `fn corner(p: (i32, i32)) -> i32 {
    return match p {
        (0, y) | (y, 0) => y,
        (x, y) => x + y,
    }
}
fn main() { println(corner((0, 5))) }
`)
	requireNoErrors(t, bag)
	fn := findFunction(t, prog, "corner")
	if fn == nil || fn.Body == nil || len(fn.Body.Stmts) == 0 {
		t.Fatalf("corner was not lowered")
	}
	ret, ok := fn.Body.Stmts[0].(*ReturnStmt)
	if !ok {
		t.Fatalf("expected a return statement, got %T", fn.Body.Stmts[0])
	}
	m, ok := ret.Value.(*MatchExpr)
	if !ok {
		t.Fatalf("expected a match expression, got %T", ret.Value)
	}
	or, ok := m.Arms[0].Pattern.(*OrPat)
	if !ok {
		t.Fatalf("first arm pattern is %T, want an or-pattern", m.Arms[0].Pattern)
	}
	if len(or.Alts) != 2 {
		t.Fatalf("or-pattern has %d alternatives, want 2", len(or.Alts))
	}
	first := patternBindings(or.Alts[0])
	second := patternBindings(or.Alts[1])
	if len(first) != 1 || len(second) != 1 {
		t.Fatalf("alternatives bind %v and %v, want one `y` each", first, second)
	}
	if first[0].name != "y" || second[0].name != "y" {
		t.Fatalf("alternatives bind %q and %q, want `y` twice", first[0].name, second[0].name)
	}
	if first[0].v != second[0].v {
		t.Fatalf("the alternatives bind different variables: the arm body would read the one that did not match")
	}
}

// TestOrPatternDivergenceIsOneDiagnostic: an alternative that binds a different
// set of names is E-PAT-OR, and the arm body naming those names must not add a
// second `undefined name` on top of it.
func TestOrPatternDivergenceIsOneDiagnostic(t *testing.T) {
	_, bag := analyze(t, `fn main() {
    let p = (1, 2)
    match p {
        (a, b) | (c, d) => println(a + b + c + d)
    }
}
`)
	errs := bag.Errors()
	if len(errs) != 1 {
		t.Fatalf("expected exactly one diagnostic, got %d: %v", len(errs), errs)
	}
	if errs[0].Code != diagnostics.EPatOr {
		t.Fatalf("code = %s, want %s", errs[0].Code, diagnostics.EPatOr)
	}
	for _, want := range []string{"does not bind `a`, `b`", "it binds `c`, `d`"} {
		if !strings.Contains(errs[0].Message, want) {
			t.Fatalf("message does not contain %q: %q", want, errs[0].Message)
		}
	}
}

// TestOrPatternTypeMismatchIsReported: "the same names with the same types" (PRD
// section 8) covers types as well as names, so two variants whose payloads differ
// cannot share one binding name.
func TestOrPatternTypeMismatchIsReported(t *testing.T) {
	_, bag := analyze(t, `enum E { A(i32), B(bool) }
fn main() {
    let e = E::A(1)
    match e {
        E::A(x) | E::B(x) => println(x)
    }
}
`)
	errs := bag.Errors()
	if len(errs) != 1 {
		t.Fatalf("expected exactly one diagnostic, got %d: %v", len(errs), errs)
	}
	if errs[0].Code != diagnostics.EPatOr {
		t.Fatalf("code = %s, want %s", errs[0].Code, diagnostics.EPatOr)
	}
	if !strings.Contains(errs[0].Message, "`x` is i32 in alternative 1 and bool in alternative 2") {
		t.Fatalf("message does not name both types: %q", errs[0].Message)
	}
}

// TestStructPatternUnknownFieldIsOneDiagnostic: the invented field is reported
// once, with the real field list, instead of also reporting the body's use of the
// name it bound.
func TestStructPatternUnknownFieldIsOneDiagnostic(t *testing.T) {
	_, bag := analyze(t, `struct Resp { status: i32, body: i32 }
fn main() {
    let r = Resp { status: 200, body: 7 }
    match r {
        Resp { nope, .. } => println(nope)
        _ => println(0)
    }
}
`)
	errs := bag.Errors()
	if len(errs) != 1 {
		t.Fatalf("expected exactly one diagnostic, got %d: %v", len(errs), errs)
	}
	if errs[0].Code != diagnostics.EUnpackField {
		t.Fatalf("code = %s, want %s", errs[0].Code, diagnostics.EUnpackField)
	}
	if !strings.Contains(errs[0].Message, "its fields are status, body") {
		t.Fatalf("message does not list the real fields: %q", errs[0].Message)
	}
}

// TestArmPatternDuplicateBindingIsReported: `(x, x)` reads as "these two are
// equal", but nothing tested it and the second binding silently overwrote the
// first.
func TestArmPatternDuplicateBindingIsReported(t *testing.T) {
	_, bag := analyze(t, `fn main() {
    let p = (1, 2)
    match p {
        (x, x) => println(x)
        _ => println(0)
    }
}
`)
	errs := bag.Errors()
	if len(errs) != 1 {
		t.Fatalf("expected exactly one diagnostic, got %d: %v", len(errs), errs)
	}
	if errs[0].Code != diagnostics.EUnpackDup {
		t.Fatalf("code = %s, want %s", errs[0].Code, diagnostics.EUnpackDup)
	}
}

// TestSeqPatternOverTupleIsRefused records a decision rather than a gap: a
// bracketed pattern names positions in a *sequence*, and a tuple already has a
// positional spelling - `(a, b)`. Accepting `[a, b]` over a tuple as well would
// give one shape two spellings with different refutability rules.
func TestSeqPatternOverTupleIsRefused(t *testing.T) {
	_, bag := analyze(t, `fn main() {
    let t = (1, 2)
    match t {
        [a, b] => println(a + b)
        _ => println(0)
    }
}
`)
	requireErrorContaining(t, bag, "array pattern requires an array, a slice or a `Vec`")
}
