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
// TestOrPatternStructShorthandBindsOneVariable pins the third shape of the
// or-pattern fix: a *shorthand* field (`Reply { status: 200, body }`) carries the
// variable twice - once on the field and once on the `IdentPat` the checker built
// for it - and both must be re-pointed at the alternative's shared variable.
//
// Rebinding only the field left the sub-pattern writing a slot of its own, so the
// arm body read the slot belonging to the alternative that did not match and
// printed 0 instead of the payload. Nothing about that is visible in the HIR
// unless the two are compared, which is what this test does.
func TestOrPatternStructShorthandBindsOneVariable(t *testing.T) {
	prog, bag := analyze(t, `struct Reply { status: i32, body: i32 }

fn payload(r: Reply) -> i32 {
    return match r {
        Reply { status: 500, body } | Reply { status: 200, body } => body,
        _ => -1,
    }
}

fn main() { println(payload(Reply { status: 200, body: 42 })) }
`)
	requireNoErrors(t, bag)
	fn := findFunction(t, prog, "payload")
	if fn == nil || fn.Body == nil || len(fn.Body.Stmts) == 0 {
		t.Fatalf("payload was not lowered")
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

	fieldVars := make([]*LocalVar, 0, 2)
	for i, alt := range or.Alts {
		sp, ok := alt.(*StructPat)
		if !ok {
			t.Fatalf("alternative %d is %T, want a struct pattern", i+1, alt)
		}
		if len(sp.Fields) != 2 {
			t.Fatalf("alternative %d has %d fields, want 2", i+1, len(sp.Fields))
		}
		body := sp.Fields[1]
		if body.Name != "body" {
			t.Fatalf("alternative %d's second field is %q, want `body`", i+1, body.Name)
		}
		if body.Var == nil {
			t.Fatalf("alternative %d's shorthand field `body` binds no variable", i+1)
		}
		// The shorthand field's own sub-pattern is the `IdentPat` the checker
		// built for it; it must write the *same* variable as the field, or the
		// arm body reads a slot this alternative never stores to.
		ip, ok := body.Sub.(*IdentPat)
		if !ok {
			t.Fatalf("alternative %d's shorthand field has sub-pattern %T, want an identifier", i+1, body.Sub)
		}
		if ip.Var == nil {
			t.Fatalf("alternative %d's shorthand sub-pattern binds no variable", i+1)
		}
		if ip.Var != body.Var {
			t.Fatalf("alternative %d's shorthand field and its sub-pattern bind different variables: "+
				"the arm body would read the slot this alternative never writes", i+1)
		}
		fieldVars = append(fieldVars, body.Var)
	}
	if fieldVars[0] != fieldVars[1] {
		t.Fatalf("the two alternatives bind different variables for `body`: "+
			"the arm body would read the alternative that did not match")
	}
}
