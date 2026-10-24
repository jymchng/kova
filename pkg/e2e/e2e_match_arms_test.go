package e2e

import (
	"strings"
	"testing"
)

// Tests for match arm result-type unification: the arms of a match must be
// unified and coerced, so the value the code generator selects with a phi has
// one well-defined LLVM type. Before unification the match adopted its *first*
// arm's type, which produced invalid IR for the cases below.

// TestMatchArmMismatchIsRejectedNotMiscompiled pins the negative case: an
// integer arm next to a string arm used to be accepted by the checker and then
// failed in llc with `phi i32 ... [ { ptr, i64 } ]`. It must be a type error.
func TestMatchArmMismatchIsRejectedNotMiscompiled(t *testing.T) {
	r := CompileFail(t, `
fn main() {
    let n = 3
    let v = match n {
        0 => 1,
        1 => "one",
        _ => 3,
    }
    println(v)
}
`)
	if !HasErrorContaining(r.Bag, "match arm result type &str does not match the other arms' type i32") {
		t.Fatalf("expected a match arm type mismatch error, got: %v", r.Bag.All())
	}
}

// TestMatchArmMismatchLeavesNoOptionalNoneUntyped is the negative counterpart
// for constructors with unresolved slots: two Ok arms whose payload types
// disagree have no joined type.
func TestMatchArmMismatchLeavesNoOptionalNoneUntyped(t *testing.T) {
	r := CompileFail(t, `
fn main() {
    let n = 0
    let v = match n {
        0 => Ok(1),
        _ => Ok("one"),
    }
    println(1)
}
`)
	if !HasErrorContaining(r.Bag, "does not match the other arms' type") {
		t.Fatalf("expected a match arm type mismatch error, got: %v", r.Bag.All())
	}
}

// TestMatchArmResultSlotsAreRebuilt checks the emitted IR for the case that
// used to produce `phi { i8, i32, {} }` with a `{ i8, {}, { ptr, i64 } }`
// incoming value: the Ok slot must be widened to the joined i32/String pair.
func TestMatchArmResultSlotsAreRebuilt(t *testing.T) {
	r := CompileOK(t, `
fn f(n: i32) -> Result<i32, String> {
    return match n {
        0 => Ok(1),
        _ => Err("bad"),
    }
}

fn main() {
    let r = f(0)
    match r {
        Ok(v) => println(v),
        Err(e) => println(e),
    }
}
`, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	// The phi selects the arm values; its type must mention both the Ok slot
	// (i32) and the Err slot ({ ptr, i64 } = String) of the joined type, and
	// it must not be the un-joined Result<i32, ()>.
	if !strings.Contains(r.LLVMIR, "mexpr.phi") {
		t.Fatal("expected a phi for the match value")
	}
	if strings.Contains(r.LLVMIR, "phi void") {
		t.Error("the match phi must not have void type")
	}
	if strings.Contains(r.LLVMIR, "phi { i8, i32, {} }") {
		t.Error("the match phi must use the joined error slot, not the unit placeholder")
	}
}

// TestMatchArmIntegerWideningCoercesAtPhi pins the widening case: arms of
// different integer widths unify at the wider type, and the narrower arm value
// is sign-extended before it reaches the phi.
//
// The narrower arm is a *value* (`a: i32`), not a literal: an integer literal in
// arm position takes the match's declared type (here i64) directly, so the
// widening that still needs a `sext` is the one between two differently-typed
// values.
func TestMatchArmIntegerWideningCoercesAtPhi(t *testing.T) {
	r := CompileOK(t, `
fn f(n: i32) -> i64 {
    let a: i32 = 1
    let v: i64 = 7
    return match n {
        0 => a,
        _ => v,
    }
}

fn main() {
    println(f(0))
}
`, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	if !strings.Contains(r.LLVMIR, "sext i32") {
		t.Error("expected the narrower arm to be sign-extended to the wider arm type")
	}
}

// TestMatchArmDivergingArmGetsNoPhiEntry pins the diverging-arm case: an arm
// that returns or panics never reaches the end of the match, so it must not
// contribute a phi entry (a phi needs exactly one entry per predecessor).
// Before this the match was typed `void` when its first arm diverged.
func TestMatchArmDivergingArmGetsNoPhiEntry(t *testing.T) {
	r := CompileOK(t, `
fn f(n: i32) -> i32 {
    return match n {
        0 => panic("zero"),
        _ => 5,
    }
}

fn main() {
    println(f(1))
}
`, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	if strings.Contains(r.LLVMIR, "phi void") {
		t.Error("a match with a diverging arm must not be typed void")
	}
	if !strings.Contains(r.LLVMIR, "phi i32") {
		t.Error("expected an i32 phi selecting the non-diverging arm")
	}
}

// TestMatchAllArmsDivergeIsUntyped closes the last hole: when every arm
// diverges the match never completes, so no value is selected and the
// enclosing binding must not be stored.
func TestMatchAllArmsDivergeIsUntyped(t *testing.T) {
	r := CompileOK(t, `
fn f(n: i32) -> i32 {
    let v: i32 = match n {
        _ => panic("boom"),
    }
    return v
}

fn main() {
    println(f(1))
}
`, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	if strings.Contains(r.LLVMIR, "phi void") {
		t.Error("a match whose arms all diverge must not be typed void")
	}
}

// TestMatchArmTraitObjectArmsAreBoxedBeforeThePhi pins the IR of the
// expected-type-aware arm join. `Circle` and `Square` have no common type, so
// before this fix the program was rejected outright; the older compiler
// accepted it and built a phi out of a Circle and a Square (the selected value
// then dispatched to the wrong impl - the pristine binary printed 27 instead of
// 9 for `pick(1).area()`). With the declared `dyn Shape` threaded into the arm
// join, each arm is boxed into a `{ i8*, i8* }` fat pointer and the phi selects
// between two values of the *same* LLVM type.
func TestMatchArmTraitObjectArmsAreBoxedBeforeThePhi(t *testing.T) {
	r := CompileOK(t, `
trait Shape {
    fn area(self) -> i32;
}

struct Circle {
    r: i32,
}

struct Square {
    s: i32,
}

impl Shape for Circle {
    fn area(self) -> i32 { return self.r * self.r * 3; }
}

impl Shape for Square {
    fn area(self) -> i32 { return self.s * self.s; }
}

fn pick(n: i32) -> dyn Shape {
    return match n { 0 => Circle { r: 2 }, _ => Square { s: 3 } };
}

fn main() {
    println(pick(0).area())
}
`, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	// Both arms must be boxed, each against its own vtable.
	for _, want := range []string{"vtable_Shape_Circle", "vtable_Shape_Square"} {
		if !strings.Contains(r.LLVMIR, want) {
			t.Errorf("expected the IR to reference %s", want)
		}
	}
	if !strings.Contains(r.LLVMIR, "co.fat") {
		t.Error("expected each arm to be boxed into a trait object fat pointer")
	}
	// The phi must select between two fat pointers, not between a Circle and a
	// Square.
	if !strings.Contains(r.LLVMIR, "phi { i8*, i8* }") {
		t.Error("expected the match phi to be typed as a `{ i8*, i8* }` fat pointer")
	}
	if strings.Contains(r.LLVMIR, "phi ") && strings.Contains(r.LLVMIR, "phi %struct") {
		t.Error("the match phi must not be built from two different struct types")
	}
}

// TestMatchArmTraitObjectDeclaredTypeEverywhere checks that every position
// which carries a declared type lets the arms of a match be joined at it.
func TestMatchArmTraitObjectDeclaredTypeEverywhere(t *testing.T) {
	r := CompileOK(t, `
trait Shape {
    fn area(self) -> i32;
}

struct Circle {
    r: i32,
}

struct Square {
    s: i32,
}

impl Shape for Circle {
    fn area(self) -> i32 { return self.r * self.r * 3; }
}

impl Shape for Square {
    fn area(self) -> i32 { return self.s * self.s; }
}

fn area_of(s: dyn Shape) -> i32 { return s.area(); }

fn tail(n: i32) -> dyn Shape {
    match n { 0 => Circle { r: 2 }, _ => Square { s: 3 } }
}

fn vialet(n: i32) -> dyn Shape {
    let v: dyn Shape = match n { 0 => Circle { r: 2 }, _ => Square { s: 3 } };
    return v
}

fn viaarg(n: i32) -> i32 {
    return area_of(match n { 0 => Circle { r: 2 }, _ => Square { s: 3 } })
}

fn viaassign(n: i32) -> i32 {
    let mut v: dyn Shape = Circle { r: 1 }
    v = match n { 0 => Circle { r: 2 }, _ => Square { s: 3 } }
    return v.area()
}

fn main() {
    println(tail(0).area())
    println(tail(1).area())
    println(vialet(0).area())
    println(vialet(1).area())
    println(viaarg(0))
    println(viaarg(1))
    println(viaassign(0))
    println(viaassign(1))
}
`, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
}

// TestMatchArmDeclaredTraitObjectStillRejectsNonImplementors is the negative
// counterpart: a declared `dyn Shape` return type only joins arms that really
// coerce to it, so an arm whose type does not implement the trait keeps the
// ordinary mismatch diagnostic.
func TestMatchArmDeclaredTraitObjectStillRejectsNonImplementors(t *testing.T) {
	r := CompileFail(t, `
trait Shape {
    fn area(self) -> i32;
}

struct Circle {
    r: i32,
}

struct Cube {
    c: i32,
}

impl Shape for Circle {
    fn area(self) -> i32 { return self.r * self.r * 3; }
}

fn f(n: i32) -> dyn Shape {
    return match n { 0 => Circle { r: 2 }, _ => Cube { c: 3 } };
}

fn main() {
    println(f(0).area())
}
`)
	if !HasErrorContaining(r.Bag, "match arm result type .::Cube does not match the other arms' type .::Circle") {
		t.Fatalf("expected a match arm type mismatch error, got: %v", r.Bag.All())
	}
}

// TestMatchArmDeclaredConcreteTypeStillRejectsDifferentStructs checks that the
// declared type does not turn a genuine mismatch into an accepted program: an
// `i32` function cannot return either a Circle or a Square.
func TestMatchArmDeclaredConcreteTypeStillRejectsDifferentStructs(t *testing.T) {
	r := CompileFail(t, `
trait Shape {
    fn area(self) -> i32;
}

struct Circle {
    r: i32,
}

struct Square {
    s: i32,
}

impl Shape for Circle {
    fn area(self) -> i32 { return self.r * self.r * 3; }
}

impl Shape for Square {
    fn area(self) -> i32 { return self.s * self.s; }
}

fn f(n: i32) -> i32 {
    return match n { 0 => Circle { r: 2 }, _ => Square { s: 3 } };
}

fn main() {
    println(f(0))
}
`)
	if !HasErrorContaining(r.Bag, "match arm result type .::Square does not match the other arms' type .::Circle") {
		t.Fatalf("expected a match arm type mismatch error, got: %v", r.Bag.All())
	}
}
