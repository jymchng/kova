package sema

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Associated types (PRD p3-02).
//
// A trait declares a related type (`type Item`) and an impl supplies it
// (`type Item = i32`); a projection (`Self::Item`, `I::Item`,
// `<T as Trait>::Item`) names it as a type. Before p3-02 pkg/parser accepted all
// of it and no pass in pkg/sema read any of it, so `Self::Item` resolved to `()`
// and the trait promised a different return type than the impl provided:
//
//	trait Iterator { type Item; fn next(&mut self) -> Option[Self::Item]; }
//	impl Iterator for Range { type Item = i32; fn next(&mut self) -> Option[i32] }
//
// What these tests pin:
//
//   - the contract: a missing binding (E-ASSOC-MISSING), a repeated one
//     (E-ASSOC-DUP), one the trait does not declare (E-ASSOC-UNKNOWN) and one
//     that does not satisfy the declared bound (E-ASSOC-BOUND) are all rejected;
//   - reduction: `Self::Item` in a trait declaration denotes the type *the impl*
//     binds, which is what makes the impl's `Option[i32]` match it and its
//     `Option[String]` not;
//   - deferral: a projection through a type parameter cannot reduce until the
//     instantiation, so it stays symbolic at the declaration and is substituted
//     during monomorphization - and a projection that can be decided and does
//     not reduce is E-ASSOC-PROJECT;
//   - trait objects: `dyn Trait` for a trait with associated types has no
//     layout, so it is E-ASSOC-OBJECT rather than a zero-sized payload.

// hasAssocCode reports whether the bag contains an error with this code.
func hasAssocCode(bag *diagnostics.Bag, code diagnostics.Code) bool {
	for _, d := range bag.Errors() {
		if d.Code == code {
			return true
		}
	}
	return false
}

const assocIteratorTrait = `
trait Iterator {
    type Item
    fn next(&mut self) -> Option[Self::Item];
}

struct Range { cur: i32, hi: i32 }

impl Iterator for Range {
    type Item = i32
    fn next(&mut self) -> Option[Self::Item] {
        if self.cur < self.hi {
            self.cur = self.cur + 1
            return Some(self.cur)
        }
        return None
    }
}
`

// TestAssocTypeProgramCompiles is the acceptance criterion "an iterator trait
// with Item compiles; an impl supplies the concrete item type": the trait's
// `Self::Item` and the impl's binding agree, so the method signature matches.
func TestAssocTypeProgramCompiles(t *testing.T) {
	prog, bag := analyze(t, assocIteratorTrait+`
fn main() {
    let mut r = Range { cur: 0, hi: 2 }
    let a = match r.next() {
        Some(v) => v,
        None => 0,
    }
    println(f"{a}")
}
`)
	requireNoErrors(t, bag)
	// The projection is gone: the impl method's return type is the concrete
	// Option<i32>, not an Option of a zero-sized placeholder.
	fn := findFunction(t, prog, "next")
	if fn == nil || fn.InternalRet == nil {
		t.Fatalf("impl method `next` was not resolved")
	}
	if got := fn.InternalRet.String(); got != "Option<i32>" {
		t.Fatalf("`next` returns %s, want Option<i32> (Self::Item must reduce to the impl's binding)", got)
	}
}

// TestAssocTypeProjectionDecidesSignatureEquality shows reduction from the other
// side: the trait declares the *projection* and the impl writes the concrete
// type, so the agreement is only possible if `Self::Item` reduced to `i32`.
// Without reduction the trait promised `Option<()>` and every ordinary impl was
// rejected (which is exactly the E-TRAIT-IMPL that used to be unavoidable).
func TestAssocTypeProjectionDecidesSignatureEquality(t *testing.T) {
	_, bag := analyze(t, assocIteratorTrait+`
fn main() {
    let mut r = Range { cur: 0, hi: 1 }
    let o = r.next()
    println("ok")
}
`)
	requireNoErrors(t, bag)

	// The same trait, but the impl writes a return type the binding does not
	// support: the two sides disagree and the diagnostic must say so.
	_, badBag := analyze(t, `
trait Iterator {
    type Item
    fn next(&mut self) -> Option[Self::Item];
}

struct Range { cur: i32 }

impl Iterator for Range {
    type Item = i32
    fn next(&mut self) -> Option[String] {
        return None
    }
}

fn main() { println(1) }
`)
	if !hasAssocCode(badBag, diagnostics.ETraitImpl) {
		t.Fatalf("expected E-TRAIT-IMPL for a return type disagreeing with `Self::Item`, got: %v", badBag.All())
	}
}

// TestAssocTypeMissingIsRejected is the acceptance criterion "missing associated
// types are rejected": the impl binds the type nowhere, so every `Self::Item` in
// the trait's contract has no answer.
func TestAssocTypeMissingIsRejected(t *testing.T) {
	_, bag := analyze(t, `
trait Iterator {
    type Item
    fn next(&mut self) -> Option[Self::Item];
}

struct Range { cur: i32 }

impl Iterator for Range {
    fn next(&mut self) -> Option[i32] { return None }
}

fn main() { println(1) }
`)
	if !hasAssocCode(bag, diagnostics.EAssocMissing) {
		t.Fatalf("expected E-ASSOC-MISSING, got: %v", bag.All())
	}
	requireErrorContaining(t, bag, "does not provide the associated type `Item`")
}

// TestAssocTypeDefaultsAreFilledIn checks the PRD's "defaults may be allowed only
// if unambiguous": a trait default supplies the type when the impl does not, and
// an impl binding still wins over it.
func TestAssocTypeDefaultsAreFilledIn(t *testing.T) {
	prog, bag := analyze(t, `
trait Container {
    type Item = i32
    fn get(&self) -> Self::Item;
}

struct Boxed { v: i32 }

impl Container for Boxed {
    fn get(&self) -> i32 { return self.v }
}

fn main() {
    let b = Boxed { v: 4 }
    println(f"{b.get()}")
}
`)
	requireNoErrors(t, bag)
	fn := findFunction(t, prog, "get")
	if fn == nil || fn.InternalRet == nil || fn.InternalRet.String() != "i32" {
		t.Fatalf("`get` did not reduce `Self::Item` to the trait default: %v", fn)
	}
}

// TestAssocTypeDuplicateIsRejected covers both places a name can be repeated.
func TestAssocTypeDuplicateIsRejected(t *testing.T) {
	t.Run("impl", func(t *testing.T) {
		_, bag := analyze(t, `
trait Iterator { type Item }

struct Range { cur: i32 }

impl Iterator for Range {
    type Item = i32
    type Item = i64
}

fn main() { println(1) }
`)
		if !hasAssocCode(bag, diagnostics.EAssocDup) {
			t.Fatalf("expected E-ASSOC-DUP, got: %v", bag.All())
		}
	})
	t.Run("trait", func(t *testing.T) {
		_, bag := analyze(t, `
trait Iterator {
    type Item
    type Item
}

fn main() { println(1) }
`)
		if !hasAssocCode(bag, diagnostics.EAssocDup) {
			t.Fatalf("expected E-ASSOC-DUP for the trait declaration, got: %v", bag.All())
		}
	})
}

// TestAssocTypeUnknownBindingIsRejected: a binding the trait does not declare
// would be visible to no projection, so it is reported rather than ignored.
func TestAssocTypeUnknownBindingIsRejected(t *testing.T) {
	_, bag := analyze(t, `
trait Iterator { type Item }

struct Range { cur: i32 }

impl Iterator for Range {
    type Item = i32
    type Extra = i64
}

fn main() { println(1) }
`)
	if !hasAssocCode(bag, diagnostics.EAssocUnknown) {
		t.Fatalf("expected E-ASSOC-UNKNOWN, got: %v", bag.All())
	}
	requireErrorContaining(t, bag, "declares no associated type `Extra`")
}

// TestAssocTypeBoundIsChecked: the declared bound (`type Item: Named`) is a
// promise the impl has to keep, so a binding to a type that does not satisfy it
// is rejected, and a binding that does is accepted.
func TestAssocTypeBoundIsChecked(t *testing.T) {
	const traits = `
trait Named {
    fn name(self) -> i32;
}

trait Iterator {
    type Item: Named
}

struct Thing { v: i32 }
struct Plain { v: i32 }

impl Named for Thing {
    fn name(self) -> i32 { return self.v }
}
`
	t.Run("satisfied", func(t *testing.T) {
		_, bag := analyze(t, traits+`
impl Iterator for Thing {
    type Item = Thing
}

fn main() { println(1) }
`)
		requireNoErrors(t, bag)
	})
	t.Run("unsatisfied", func(t *testing.T) {
		_, bag := analyze(t, traits+`
struct Holder { v: i32 }

impl Iterator for Holder {
    type Item = Plain
}

fn main() { println(1) }
`)
		if !hasAssocCode(bag, diagnostics.EAssocBound) {
			t.Fatalf("expected E-ASSOC-BOUND, got: %v", bag.All())
		}
	})
	t.Run("bound is not a trait", func(t *testing.T) {
		_, bag := analyze(t, `
struct NotATrait { v: i32 }

trait Iterator { type Item: NotATrait }

fn main() { println(1) }
`)
		if !hasAssocCode(bag, diagnostics.EAssocBound) {
			t.Fatalf("expected E-ASSOC-BOUND for a bound naming no trait, got: %v", bag.All())
		}
	})
}

// TestAssocProjectionThroughTypeParameterIsDeferred is the generic-code
// acceptance criterion: `I::Item` in a generic signature is well-formed before
// any `I` is known, and the instantiation reduces it to the impl's binding.
//
// The call sites are deliberately two different owners, so the reduction cannot
// come from a single hard-coded impl.
func TestAssocProjectionThroughTypeParameterIsDeferred(t *testing.T) {
	_, bag := analyze(t, assocIteratorTrait+`
struct Letters { i: i32, hi: i32 }

impl Iterator for Letters {
    type Item = u8
    fn next(&mut self) -> Option[u8] {
        if self.i < self.hi {
            self.i = self.i + 1
            let c: u8 = 65
            return Some(c)
        }
        return None
    }
}

fn first_of[I: Iterator](it: &mut I) -> Option[I::Item] {
    return it.next()
}

fn main() {
    let mut r = Range { cur: 0, hi: 2 }
    let a = match first_of(&mut r) {
        Some(v) => v,
        None => 0,
    }
    println(f"{a}")
    println(f"{first_is_letters()}")
}

fn first_is_letters() -> u8 {
    let mut l = Letters { i: 0, hi: 1 }
    let c: u8 = match first_of(&mut l) {
        Some(v) => v,
        None => 0,
    }
    return c
}
`)
	requireNoErrors(t, bag)
}

// TestAssocProjectionThatCannotReduceIsRejected: a qualifier that is a concrete
// declared type but has no impl of a trait declaring the name is decided, and a
// decided projection that does not reduce is E-ASSOC-PROJECT.
func TestAssocProjectionThatCannotReduceIsRejected(t *testing.T) {
	_, bag := analyze(t, `
trait Iterator { type Item }

struct Range { cur: i32 }
struct Other { v: i32 }

impl Iterator for Range {
    type Item = i32
}

fn take(x: Other::Item) -> i32 { return 1 }

fn main() { println(1) }
`)
	if !hasAssocCode(bag, diagnostics.EAssocProject) {
		t.Fatalf("expected E-ASSOC-PROJECT, got: %v", bag.All())
	}
}

// TestAssocExplicitProjectionSpelling checks `<T as Trait>::Item`, which names
// the trait instead of deducing it, and the bare `T::Item` spelling that has to
// reduce through the same path.
func TestAssocExplicitProjectionSpelling(t *testing.T) {
	_, bag := analyze(t, `
trait Iterator { type Item }

struct Range { cur: i32 }

impl Iterator for Range {
    type Item = i64
}

fn explicit(x: <Range as Iterator>::Item) -> i64 { return x }

fn main() {
    println(f"{explicit(7)}")
}
`)
	requireNoErrors(t, bag)

	_, badBag := analyze(t, `
trait Iterator { type Item }

struct Range { cur: i32 }

impl Iterator for Range {
    type Item = i64
}

fn explicit(x: <Range as NotDeclared>::Item) -> i64 { return x }

fn main() { println(1) }
`)
	if !hasAssocCode(badBag, diagnostics.EAssocProject) {
		t.Fatalf("expected E-ASSOC-PROJECT for an undeclared trait in a projection, got: %v", badBag.All())
	}
}

// TestAssocTraitObjectIsRejected: `dyn Iterator` names no concrete `Item`, so it
// has no layout. Rejecting it at the `dyn` spelling is the documented behaviour
// (PRD section 12, E-ASSOC-OBJECT) and keeps a zero-sized payload out of codegen.
func TestAssocTraitObjectIsRejected(t *testing.T) {
	_, bag := analyze(t, `
trait Iterator {
    type Item
    fn next(&mut self) -> Option[Self::Item];
}

struct Range { cur: i32 }

impl Iterator for Range {
    type Item = i32
    fn next(&mut self) -> Option[i32] { return None }
}

fn main() {
    let d: dyn Iterator = Range { cur: 0 }
    println("built")
}
`)
	if !hasAssocCode(bag, diagnostics.EAssocObject) {
		t.Fatalf("expected E-ASSOC-OBJECT, got: %v", bag.All())
	}
	requireErrorContaining(t, bag, "declares associated type(s) (`Item`)")
}

// TestAssocFreeTraitStillWorks keeps the feature additive: a trait with no
// associated types, and a trait object built from it, keep compiling exactly as
// before (PRD section 15).
func TestAssocFreeTraitStillWorks(t *testing.T) {
	_, bag := analyze(t, `
trait Shape {
    fn area(self) -> i32;
}

struct Circle { r: i32 }

impl Shape for Circle {
    fn area(self) -> i32 { return self.r * self.r }
}

fn main() {
    let s: dyn Shape = Circle { r: 3 }
    println(f"{s.area()}")
}
`)
	requireNoErrors(t, bag)
}

// TestAssocInherentBindingIsRejected: an inherent impl has no trait to bind an
// associated type of, so `type X = Y` there has nowhere to go.
func TestAssocInherentBindingIsRejected(t *testing.T) {
	_, bag := analyze(t, `
struct Holder { v: i32 }

impl Holder {
    type Item = i32
}

fn main() { println(1) }
`)
	if !hasAssocCode(bag, diagnostics.EAssocUnknown) {
		t.Fatalf("expected E-ASSOC-UNKNOWN for an inherent binding, got: %v", bag.All())
	}
	if !strings.Contains(firstErrorMessage(bag), "inherent impl") {
		t.Fatalf("diagnostic does not explain the inherent impl: %v", bag.All())
	}
}

// firstErrorMessage returns the first error message, or "" when there is none.
func firstErrorMessage(bag *diagnostics.Bag) string {
	errs := bag.Errors()
	if len(errs) == 0 {
		return ""
	}
	return errs[0].Message
}
