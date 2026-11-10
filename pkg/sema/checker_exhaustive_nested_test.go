package sema

import (
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Nested payload coverage: a variant that an arm names is not automatically
// covered, because the arm's payload pattern can be refutable.
//
// The shape that motivated the pass is the one below. It used to be accepted
// and then exit 255 with no output when the missing payload reached the
// emitter's fall-off-the-end trap, so the assertion is not only "an error is
// reported" but "the error names the case that was missing".
func TestMatchNestedPayloadCoverageRejected(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			"Option<Option<T>>: the inner None is missing",
			`fn f(o: Option<Option<i32>>) -> i32 {
    match o {
        Some(Some(v)) => return v,
        None => return 0 - 2,
    }
}

fn main() {
    println(f(Some(None)))
}`,
			"non-exhaustive match on Option: missing variant `Some(None)`",
		},
		{
			"Option<Option<T>>: the inner Some is missing",
			`fn f(o: Option<Option<i32>>) -> i32 {
    match o {
        Some(None) => return 0 - 1,
        None => return 0 - 2,
    }
}

fn main() {
    println(f(Some(Some(1))))
}`,
			"non-exhaustive match on Option: missing variant `Some(Some)`",
		},
		{
			"Result<Result<T, E>, E>: the inner Err is missing",
			`fn f(r: Result[Result[i32, String], String]) -> i32 {
    match r {
        Ok(Ok(v)) => return v,
        Err(_m) => return 0 - 2,
    }
}

fn main() {
    println(f(Ok(Ok(1))))
}`,
			"missing variant `Ok(Err)`",
		},
		{
			"user enum payload: one inner variant is missing",
			`enum Inner {
    One(i32),
    Two(i32),
}

enum Outer {
    Wrap(Inner),
    Plain,
}

fn f(o: Outer) -> i32 {
    match o {
        Outer::Wrap(Inner::One(n)) => return n,
        Outer::Plain => return 0 - 1,
    }
}

fn main() {
    println(f(Outer::Wrap(Inner::Two(2))))
}`,
			"missing variant `Wrap(Two)`",
		},
		{
			"a guarded nested arm covers nothing",
			`fn f(o: Option<Option<i32>>) -> i32 {
    match o {
        Some(Some(v)) if v > 0 => return v,
        Some(None) => return 0 - 1,
        None => return 0 - 2,
    }
}

fn main() {
    println(f(Some(Some(1))))
}`,
			"non-exhaustive match on Option",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bag := checkCtorSrc(t, c.src)
			if !bag.HasErrors() {
				t.Fatalf("expected an error containing %q, got none", c.want)
			}
			if _, ok := findDiagnostic(bag, diagnostics.SeverityError, c.want); !ok {
				t.Fatalf("expected an error containing %q, got: %v", c.want, bag.Errors())
			}
		})
	}
}

// The same shapes, written out in full, must stay accepted - the new recursion
// must not turn complete programs into rejections.
func TestMatchNestedPayloadCoverageAccepted(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			"Option<Option<T>>, all three paths",
			`fn f(o: Option<Option<i32>>) -> i32 {
    match o {
        Some(Some(v)) => return v,
        Some(None) => return 0 - 1,
        None => return 0 - 2,
    }
}

fn main() {
    println(f(Some(None)))
}`,
		},
		{
			"a binding covers the whole inner payload",
			`fn f(o: Option[Option[i32]]) -> i32 {
    match o {
        Some(inner) => return 1,
        None => return 0,
    }
}

fn main() {
    println(f(Some(None)))
}`,
		},
		{
			"a deep binding inside a nested pattern",
			`enum Inner {
    One(i32),
    Two(i32),
}

enum Outer {
    Wrap(Inner),
    Plain,
}

fn f(o: Outer) -> i32 {
    match o {
        Outer::Wrap(inner) => return 1,
        Outer::Plain => return 0,
    }
}

fn main() {
    println(f(Outer::Wrap(Inner::Two(2))))
}`,
		},
		{
			"a user enum payload covered variant by variant",
			`enum Inner {
    One(i32),
    Two(i32),
}

enum Outer {
    Wrap(Inner),
    Plain,
}

fn f(o: Outer) -> i32 {
    match o {
        Outer::Wrap(Inner::One(n)) => return n,
        Outer::Wrap(Inner::Two(n)) => return n * 2,
        Outer::Plain => return 0 - 1,
    }
}

fn main() {
    println(f(Outer::Wrap(Inner::Two(2))))
}`,
		},
		{
			"a non-enumerable payload stays at the constructor level",
			`fn f(o: Option[i32]) -> i32 {
    match o {
        Some(0) => return 0,
        Some(_v) => return 1,
        None => return 0 - 1,
    }
}

fn main() {
    println(f(Some(0)))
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

// A program may declare a type called `Value`. It is not a keyword-like
// built-in name, so the declaration shadows the compiler's own `Value`, and a
// match on it must resolve the annotation, the constructor and the patterns to
// the same type.
func TestUserTypeNamedValueShadowsBuiltin(t *testing.T) {
	src := `struct Point {
    x: i32,
    y: i32,
}

enum Value {
    Point(Point),
    Empty,
}

fn describe(v: Value) -> i32 {
    match v {
        Value::Point(p) => return p.x,
        Value::Empty => return 0,
    }
}

fn main() {
    println(describe(Value::Point(Point { x: 1, y: 2 })))
}`
	bag := checkCtorSrc(t, src)
	if bag.HasErrors() {
		t.Fatalf("a user enum named Value must be usable as a type; got: %v", bag.Errors())
	}
}
