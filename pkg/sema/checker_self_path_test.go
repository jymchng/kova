package sema

import (
	"strings"
	"testing"
)

// Tests for `Self::assoc` in expression position. The parser keeps the literal
// head segment "Self" (it cannot know the impl owner) and the checker rewrites
// it to the current owner (checker.selfQualifiedPath), so `Self::make()` reaches
// the same `Symbols.Functions["Owner::make"]` entry as `Owner::make()`. Before
// the fix the spelling was rejected at parse time with
// "expected expression, found ::".

// TestSelfAssocCallResolvesToOwner checks that `Self::make()` type-checks and
// resolves: an unresolved path would be reported as `unknown function make`.
func TestSelfAssocCallResolvesToOwner(t *testing.T) {
	src := `struct P { x: i32 }

impl P {
    fn make() -> Self { return P { x: 9 }; }
    fn other() -> i32 { return Self::make().x; }
}

fn main() {
    println(P::other());
}
`
	_, bag := analyze(t, src)
	requireNoErrors(t, bag)
}

// TestSelfAssocCallGenericOwner checks the generic-owner path: the rewrite uses
// the *declaration* owner name (`Wrapper`), so the generic associated function
// is found and monomorphised like the explicit `Wrapper::make(...)` spelling.
func TestSelfAssocCallGenericOwner(t *testing.T) {
	src := `struct Wrapper[T] { v: T }

impl[T] Wrapper[T] {
    fn make(v: T) -> Wrapper[T] { return Wrapper { v: v }; }
    fn peek() -> i32 { return Self::make(7).v; }
}

fn main() {
    println(Wrapper::peek[i32]());
}
`
	_, bag := analyze(t, src)
	requireNoErrors(t, bag)
}

// TestSelfAssocInTraitImplResolvesToOwner checks that a `Self::assoc` written in
// a trait-impl method resolves to the owner's associated function (the owner is
// the implementing type, not the trait).
func TestSelfAssocInTraitImplResolvesToOwner(t *testing.T) {
	src := `trait Named { fn name() -> i32; }

struct P { x: i32 }

impl Named for P {
    fn name() -> i32 { return Self::base() + 1; }
}

impl P {
    fn base() -> i32 { return 40; }
}

fn main() {
    println(P::name());
}
`
	_, bag := analyze(t, src)
	requireNoErrors(t, bag)
}

// TestSelfAssocOutsideImplIsDiagnosed is the negative case: outside an impl
// there is no owner, so `Self::assoc` cannot be rewritten. It must produce a
// real diagnostic (not a parse error and not a panic).
func TestSelfAssocOutsideImplIsDiagnosed(t *testing.T) {
	src := `struct P { x: i32 }

impl P { fn make() -> i32 { return 1; } }

fn main() {
    println(Self::make());
}
`
	_, bag := analyze(t, src)
	errs := bag.Errors()
	if len(errs) == 0 {
		t.Fatalf("expected a diagnostic for `Self::make()` outside an impl, got none")
	}
	for _, e := range errs {
		if strings.Contains(e.Message, "expected expression") {
			t.Fatalf("parse-style diagnostic leaked through: %q", e.Message)
		}
	}
}
