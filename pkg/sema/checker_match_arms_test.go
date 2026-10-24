package sema

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Tests for match arm result-type unification (checkMatchArms).

// TestMatchArmResultTypeMismatchRejected covers the negative cases: arms whose
// result types cannot be represented as one type must be rejected instead of
// silently producing ill-typed LLVM IR.
func TestMatchArmResultTypeMismatchRejected(t *testing.T) {
	cases := []struct {
		name   string
		src    string
		want   string
		needle string
	}{
		{
			"integer arm vs string arm in expression position",
			`fn main() {
    let n = 3
    let v = match n {
        0 => 1,
        1 => "one",
        _ => 3,
    }
    println(v)
}`,
			"match arm result type &str does not match the other arms' type i32",
			`1 => "one",`,
		},
		{
			"matched arm order does not matter (string first)",
			`fn main() {
    let n = 3
    let v = match n {
        0 => "zero",
        _ => 1,
    }
    println(v)
}`,
			"match arm result type i32 does not match the other arms' type &str",
			"_ => 1,",
		},
		{
			"two different enum types",
			`enum A {
    X,
}

enum B {
    Y,
}

fn main() {
    let n = 0
    let v = match n {
        0 => A::X,
        _ => B::Y,
    }
    println(1)
}`,
			"does not match the other arms' type",
			"_ => B::Y,",
		},
		{
			"struct arm vs enum arm",
			`struct P {
    x: i32,
}

enum E {
    A,
}

fn main() {
    let n = 0
    let v = match n {
        0 => P { x: 1 },
        _ => E::A,
    }
    println(1)
}`,
			"does not match the other arms' type",
			"_ => E::A,",
		},
		{
			"an arm that yields no value where the others yield one",
			`fn main() {
    let n = 0
    let v = match n {
        0 => { }
        _ => 5,
    }
    println(v)
}`,
			"match arm yields no value, but the other arms yield i32",
			"0 => { }",
		},
		{
			"Result arms with incompatible Ok slots",
			`fn main() {
    let n = 0
    let v = match n {
        0 => Ok(1),
        _ => Ok("one"),
    }
    println(1)
}`,
			"does not match the other arms' type",
			`_ => Ok("one"),`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bag := checkCtorSrc(t, c.src)
			if !bag.HasErrors() {
				t.Fatalf("expected an error containing %q, got none", c.want)
			}
			d, ok := findDiagnostic(bag, diagnostics.SeverityError, c.want)
			if !ok {
				t.Fatalf("expected an error containing %q, got: %v", c.want, bag.Errors())
			}
			assertLocatedOnLine(t, c.src, d, c.needle)
		})
	}
}

// TestMatchArmResultTypeUnified covers the positive cases: the arms a program
// legitimately writes must keep type-checking, and the match's own type must
// be the join of the arm types.
func TestMatchArmResultTypeUnified(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			"Ok and Err arms share the result type through their unresolved slots",
			// `Ok(1)` alone types as Result<i32, ()> and `Err("bad")` alone as
			// Result<(), String>; the match is only accepted where
			// Result<i32, String> is required because the arms are joined.
			`fn f(n: i32) -> Result<i32, String> {
    return match n {
        0 => Ok(1),
        _ => Err("bad"),
    }
}

fn show(r: Result<i32, String>) -> i32 {
    return match r {
        Ok(v) => v,
        Err(e) => 0 - 1,
    }
}

fn main() {
    let r = match 0 {
        0 => Ok(1),
        _ => Err("bad"),
    }
    println(show(r))
    println(show(f(0)))
    println(show(f(1)))
}`,
		},
		{
			"Option arms: Some with a payload and None",
			`fn show(o: Option<i32>) -> i32 {
    return match o {
        Some(v) => v,
        None => 0,
    }
}

fn main() {
    let o = match 0 {
        0 => Some(1),
        _ => None,
    }
    println(show(o))
}`,
		},
		{
			"integer arms of different widths widen to the wider type",
			`fn f(n: i32) -> i64 {
    let v: i64 = 7
    return match n {
        0 => 1,
        _ => v,
    }
}

fn main() {
    println(f(0))
    println(f(9))
}`,
		},
		{
			"all arms the same type",
			`fn main() {
    let n = 3
    let v = match n {
        0 => 1,
        1 => 2,
        _ => 3,
    }
    println(v)
}`,
		},
		{
			"a panicking arm joins with a value arm",
			`fn f(n: i32) -> i32 {
    return match n {
        0 => panic("zero"),
        _ => 5,
    }
}

fn main() {
    println(f(1))
}`,
		},
		{
			"an arm that always returns joins with a value arm",
			`fn f(n: i32) -> i32 {
    return match n {
        0 => return 1,
        _ => 5,
    }
}

fn main() {
    println(f(1))
}`,
		},
		{
			"a match whose every arm diverges is assignable to any type",
			`fn f(n: i32) -> i32 {
    let v: i32 = match n {
        _ => panic("boom"),
    }
    return v
}

fn main() {
    println(f(1))
}`,
		},
		{
			"statement-position match may mix value and value-less arms",
			`fn main() {
    let n = 0
    match n {
        0 => { }
        _ => println(5),
    }
    match n {
        0 => println(1),
        _ => 7,
    }
    println(9)
}`,
		},
		{
			"both arms &str",
			`fn f(n: i32) -> &str {
    return match n {
        0 => "zero",
        _ => "other",
    }
}

fn main() {
    println(f(0))
}`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bag := checkCtorSrc(t, c.src)
			if bag.HasErrors() {
				t.Fatalf("expected no errors, got: %v", bag.Errors())
			}
		})
	}
}

// TestMatchArmJoinIsTheConcreteResultType pins the *joined* type of the arms.
// The arms of this match are `Ok(1)` (Result<i32, ()> on its own) and
// `Err("bad")` (Result<(), String> on its own), so the match can only be used
// where Result<i32, String> is required if the join really produced that type.
func TestMatchArmJoinIsTheConcreteResultType(t *testing.T) {
	src := `fn show(r: Result<i32, String>) -> i32 {
    return match r {
        Ok(v) => v,
        Err(e) => 0 - 1,
    }
}

fn main() {
    let r = match 0 {
        0 => Ok(1),
        _ => Err("bad"),
    }
    println(show(r))
}`
	bag := checkCtorSrc(t, src)
	if bag.HasErrors() {
		t.Fatalf("expected no errors, got: %v", bag.Errors())
	}
	if !strings.Contains(src, `Err("bad")`) {
		t.Fatal("test program no longer contains the Err arm")
	}
}

// TestMatchArmTypeMismatchReportsFirstSourceLine pins the reported location:
// the diagnostic must point at the offending arm, not at the whole match.
func TestMatchArmTypeMismatchReportsFirstSourceLine(t *testing.T) {
	src := `fn main() {
    let n = 3
    let v = match n {
        0 => 1,
        1 => "one",
        _ => 3,
    }
    println(v)
}`
	bag := checkCtorSrc(t, src)
	d, ok := findDiagnostic(bag, diagnostics.SeverityError, "does not match the other arms' type")
	if !ok {
		t.Fatalf("expected a match arm type mismatch error, got: %v", bag.All())
	}
	if d.Span.Start.Line != 5 {
		t.Errorf("expected the diagnostic at line 5 (the &str arm), got line %d", d.Span.Start.Line)
	}
}

// TestMatchArmTraitObjectDeclaredTypeIsTheJoin covers the expected-type-aware
// arm join: when the surrounding context declares a trait object, arms of
// different concrete types that both implement the trait are joined at the
// declared type instead of being reported as a mismatch.
func TestMatchArmTraitObjectDeclaredTypeIsTheJoin(t *testing.T) {
	prefix := `trait Shape {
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

// A same-type match: this one worked before the declared type was threaded
// into the arm join (the match's own type is Circle and the enclosing return
// boxes the single joined value), so it is the control for the cases below.
fn other(n: i32) -> dyn Shape {
    return match n { 0 => Circle { r: 2 }, _ => Circle { r: 3 } };
}
`
	cases := []struct {
		name string
		body string
	}{
		{
			"return position",
			`fn pick(n: i32) -> dyn Shape {
    return match n { 0 => Circle { r: 2 }, _ => Square { s: 3 } };
}`,
		},
		{
			"function body tail expression",
			`fn pick(n: i32) -> dyn Shape {
    match n { 0 => Circle { r: 2 }, _ => Square { s: 3 } }
}`,
		},
		{
			"let annotation",
			`fn pick(n: i32) -> dyn Shape {
    let v: dyn Shape = match n { 0 => Circle { r: 2 }, _ => Square { s: 3 } };
    return v;
}`,
		},
		{
			"call argument (positional)",
			`fn area_of(s: dyn Shape) -> i32 { return s.area(); }
fn pick(n: i32) -> i32 {
    return area_of(match n { 0 => Circle { r: 2 }, _ => Square { s: 3 } });
}`,
		},
		{
			"call argument (named)",
			`fn area_of(s: dyn Shape) -> i32 { return s.area(); }
fn pick(n: i32) -> i32 {
    return area_of(s: match n { 0 => Circle { r: 2 }, _ => Square { s: 3 } });
}`,
		},
		{
			"assignment to an annotated local",
			`fn pick(n: i32) -> dyn Shape {
    let mut v: dyn Shape = Circle { r: 1 };
    v = match n { 0 => Circle { r: 2 }, _ => Square { s: 3 } };
    return v;
}`,
		},
		{
			"nested match as the whole arm body",
			`fn pick(n: i32) -> dyn Shape {
    return match n {
        0 => match n { 0 => Circle { r: 2 }, _ => Square { s: 3 } },
        _ => Square { s: 4 },
    };
}`,
		},
		{
			"one arm already a dyn Shape, one concrete",
			`fn pick(n: i32) -> dyn Shape {
    return match n { 0 => other(1), _ => Circle { r: 2 } };
}`,
		},
		{
			"a diverging arm joins with the concrete arm",
			`fn pick(n: i32) -> dyn Shape {
    return match n { 0 => Circle { r: 2 }, _ => panic("no") };
}`,
		},
		{
			"control: both arms the same concrete type",
			`fn pick(n: i32) -> dyn Shape {
    return match n { 0 => Circle { r: 2 }, _ => Circle { r: 3 } };
}`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bag := checkCtorSrc(t, prefix+c.body+"\nfn main() { println(1) }\n")
			if bag.HasErrors() {
				t.Fatalf("expected no errors, got: %v", bag.Errors())
			}
		})
	}
}

// TestMatchArmDeclaredTypeKeepsMismatchDiagnostics pins the other half of the
// contract: the declared result type only unifies arms that really coerce to
// it. Arms that share no representable type keep the ordinary mismatch
// diagnostic, worded exactly as before.
func TestMatchArmDeclaredTypeKeepsMismatchDiagnostics(t *testing.T) {
	cases := []struct {
		name   string
		src    string
		want   string
		needle string
	}{
		{
			"declared i32 cannot represent two different structs",
			`trait Shape {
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
}`,
			"match arm result type .::Square does not match the other arms' type .::Circle",
			"0 => Circle { r: 2 },",
		},
		{
			"a struct that does not implement the trait is still a mismatch",
			`trait Shape {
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
}`,
			"match arm result type .::Cube does not match the other arms' type .::Circle",
			"return match n { 0 => Circle { r: 2 }, _ => Cube { c: 3 } };",
		},
		{
			"statement position without a declared type is a mismatch",
			`struct Circle {
    r: i32,
}

struct Square {
    s: i32,
}

fn main() {
    let n = 1
    match n { 0 => Circle { r: 2 }, _ => Square { s: 3 } }
    println(1)
}`,
			"match arm result type .::Square does not match the other arms' type .::Circle",
			"_ => Square { s: 3 } }",
		},
		{
			"let annotation of an unrelated type is a mismatch",
			`struct Circle {
    r: i32,
}

struct Square {
    s: i32,
}

fn f(n: i32) -> i32 {
    let x: i32 = match n { 0 => Circle { r: 2 }, _ => Square { s: 3 } };
    return x;
}

fn main() {
    println(f(0))
}`,
			"match arm result type .::Square does not match the other arms' type .::Circle",
			"_ => Square { s: 3 } };",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bag := checkCtorSrc(t, c.src)
			if !bag.HasErrors() {
				t.Fatalf("expected an error containing %q, got none", c.want)
			}
			d, ok := findDiagnostic(bag, diagnostics.SeverityError, c.want)
			if !ok {
				t.Fatalf("expected an error containing %q, got: %v", c.want, bag.Errors())
			}
			assertLocatedOnLine(t, c.src, d, c.needle)
		})
	}
}
