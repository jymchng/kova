package sema

import (
	"strings"
	"testing"
)

// TestRestFieldIndex pins the mapping between a written sub-pattern and the
// field it binds in a rest-aware tuple / enum-payload pattern. It is the
// arithmetic that makes `(first, ..)` bind field 0 and `(.., last)` bind the
// last field of any arity; getting it wrong silently bound `undef`.
func TestRestFieldIndex(t *testing.T) {
	cases := []struct {
		name    string
		i       int
		nSubs   int
		nFields int
		hasRest bool
		restIdx int
		want    int
	}{
		{"identity no rest", 1, 3, 3, false, -1, 1},
		{"leading rest first", 0, 2, 3, true, 0, 1},
		{"leading rest second", 1, 2, 3, true, 0, 2},
		{"trailing rest first", 0, 1, 3, true, 1, 0},
		{"trailing rest middle", 0, 2, 3, true, 1, 0},
		{"both sides", 1, 2, 3, true, 1, 2},
		{"both sides wide", 1, 2, 5, true, 1, 4},
		{"rest only", 0, 0, 4, true, 0, -1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := RestFieldIndex(tc.i, tc.nSubs, tc.nFields, tc.hasRest, tc.restIdx)
			if tc.name == "rest only" {
				// No sub-patterns at all: the loop never calls the helper, so
				// the value is irrelevant; only assert it is out of range.
				if got >= 0 && got < tc.nFields {
					t.Fatalf("RestFieldIndex(%d,%d,%d,%v,%d) = %d, want out of range",
						tc.i, tc.nSubs, tc.nFields, tc.hasRest, tc.restIdx, got)
				}
				return
			}
			if got != tc.want {
				t.Fatalf("RestFieldIndex(%d,%d,%d,%v,%d) = %d, want %d",
					tc.i, tc.nSubs, tc.nFields, tc.hasRest, tc.restIdx, got, tc.want)
			}
		})
	}
}

// TestRestArityOK pins when a rest-aware sequence pattern binds a representable
// number of fields.
func TestRestArityOK(t *testing.T) {
	cases := []struct {
		nSubs, nFields int
		hasRest        bool
		want           bool
	}{
		{2, 2, false, true},
		{1, 2, false, false},
		{3, 2, false, false},
		{1, 3, true, true}, // (first, ..)
		{2, 3, true, true}, // (a, .., c)
		{3, 3, true, true}, // (a, b, ..) with the rest empty
		{4, 3, true, true},  // (a, b, c, ..) - the rest stands for none
		{5, 3, true, false}, // (a, b, c, d, ..) - one element too many
		{0, 3, true, true}, // (..)
	}
	for _, tc := range cases {
		if got := restArityOK(tc.nSubs, tc.nFields, tc.hasRest); got != tc.want {
			t.Fatalf("restArityOK(%d,%d,%v) = %v, want %v", tc.nSubs, tc.nFields, tc.hasRest, got, tc.want)
		}
	}
}

// TestTuplePatternRestTypeChecks is a positive test: every supported tuple
// pattern spelling, including the `..` rest, must type-check. Before the fix,
// the rest was not parsed at all (`error: expected pattern, found ..`).
func TestTuplePatternRestTypeChecks(t *testing.T) {
	srcs := []string{
		`fn main() { let t = (1, 2) match t { (a, b) => println(a) } }`,
		`fn main() { let t = (1, 2, 3) match t { (a, ..) => println(a) } }`,
		`fn main() { let t = (1, 2, 3) match t { (.., b) => println(b) } }`,
		`fn main() { let t = (1, 2, 3) match t { (a, .., c) => { println(a); println(c); } } }`,
		`fn main() { let t = (1, 2, 3) match t { (..) => println(0) } }`,
		`fn main() { let t = ((1, 2), 3) match t { ((a, ..), rest) => { println(a); println(rest); } } }`,
		`struct P { a: i32, b: i32 } fn main() { let p = P { a: 1, b: 2 } match p { P { a: x, .. } => println(x) } }`,
		`struct P { a: i32, b: i32 } fn main() { let p = P { a: 1, b: 2 } match p { P { a: x, b: y } => println(x + y) } }`,
		`enum S { R(i32, i32, i32) } fn main() { let s = S::R(1, 2, 3) match s { S::R(w, ..) => println(w) } }`,
	}
	for _, src := range srcs {
		if bag := checkCtorSrc(t, src); bag.HasErrors() {
			t.Errorf("expected %q to type-check, got: %s", src, firstError(bag))
		}
	}
}

// TestTuplePatternArityDiagnostic is a negative test: a tuple pattern that
// spells fewer elements than the scrutinee has, without a `..` rest, must be
// rejected with a diagnostic that names both counts and the fix.
func TestTuplePatternArityDiagnostic(t *testing.T) {
	bag := checkCtorSrc(t, `fn main() { let t = (1, 2, 3) match t { (a, b) => println(a) } }`)
	if !bag.HasErrors() {
		t.Fatal("expected a 2-element pattern against a 3-tuple to be rejected")
	}
	msg := firstError(bag)
	if !strings.Contains(msg, "tuple pattern binds 2 element(s), but the scrutinee is a 3-tuple") ||
		!strings.Contains(msg, "..") {
		t.Fatalf("unexpected diagnostic: %q", msg)
	}
}

// TestTuplePatternNonTupleDiagnostic is a negative test: a tuple pattern against
// a non-tuple scrutinee names the scrutinee's type.
func TestTuplePatternNonTupleDiagnostic(t *testing.T) {
	bag := checkCtorSrc(t, `fn main() { let x = 5 match x { (a, b) => println(a) } }`)
	if !bag.HasErrors() {
		t.Fatal("expected a tuple pattern against an i32 to be rejected")
	}
	if msg := firstError(bag); !strings.Contains(msg, "tuple pattern requires a tuple scrutinee, got i32") {
		t.Fatalf("unexpected diagnostic: %q", msg)
	}
}

// TestStructPatternMissingFieldDiagnostic is a negative test: a struct pattern
// that names some fields and does not say `..` is rejected.
func TestStructPatternMissingFieldDiagnostic(t *testing.T) {
	bag := checkCtorSrc(t, `struct P { a: i32, b: i32 } fn main() { let p = P { a: 1, b: 2 } match p { P { a: x } => println(x) } }`)
	if !bag.HasErrors() {
		t.Fatal("expected a partial struct pattern without `..` to be rejected")
	}
	if msg := firstError(bag); !strings.Contains(msg, "struct pattern P binds 1 field(s), but P has 2") {
		t.Fatalf("unexpected diagnostic: %q", msg)
	}
}

// TestTuplePatternSubTypesAreElements pins that each sub-pattern is typed at its
// own element type rather than at the whole tuple: `(a, b)` used to type `a` as
// the tuple itself, so `println(a)` was accepted with the wrong type.
func TestTuplePatternSubTypesAreElements(t *testing.T) {
	// `a` is an i32 element, so `a + 1` is valid. With the old (whole-tuple)
	// typing this was a type error, or silently wrong in codegen.
	bag := checkCtorSrc(t, `fn main() { let t = (1, 2) match t { (a, b) => println(a + 1) } }`)
	if bag.HasErrors() {
		t.Fatalf("expected element typing to accept `a + 1`, got: %s", firstError(bag))
	}
}
