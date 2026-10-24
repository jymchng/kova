package sema

import (
	"strings"
	"testing"
)

// Tests for the assignment path's declared-type handling.
//
// `*ast.AssignStmt` used to run only checkIntLitFits: it never called
// tryCoerce, so a concrete value assigned to a `dyn Trait` local was stored
// unwrapped in the fat-pointer slot (`./kova check` was clean and llc reported
// "'%sval.15' defined with type '{ i32 }' but expected '{ ptr, ptr }'"), and it
// never compared the value with the target type, so `x = big()` for an i32 `x`
// and `big() -> i64` silently truncated. The assignment target is now treated
// exactly like a `let` annotation (checkDeclaredValue), which is pinned here at
// the unit level and executably by
// tests/integration/test_assign_dyn_trait.kova,
// test_assign_dyn_trait_mismatch.kova, test_assign_narrowing_int.kova and
// test_assign_int_value_ok.kova.

const assignShapePrelude = `
trait Shape { fn area(self) -> i32; }
struct Circle { r: i32 }
struct Square { s: i32 }
impl Shape for Circle { fn area(self) -> i32 { return self.r * self.r * 3; } }
impl Shape for Square { fn area(self) -> i32 { return self.s * self.s; } }
`

// TestAssignDynTraitTargetCoerces: assigning a different concrete implementor
// to a `dyn Trait` local is clean, and the assigned value is really boxed (the
// `let` spelling of the same statement always was).
func TestAssignDynTraitTargetCoerces(t *testing.T) {
	src := assignShapePrelude + `
fn main() {
    let mut v: dyn Shape = Circle { r: 1 }
    v = Square { s: 3 }
    println(v.area())
}
`
	if _, bag := analyze(t, src); len(bag.Errors()) != 0 {
		t.Fatalf("expected no errors, got: %v", bag.All())
	}
}

// TestAssignDynTraitTargetRejectsUnrelatedValue: a value with no conversion to
// the declared trait-object type is reported at the assignment, naming the
// declared type (`dyn Shape`; the type used to render as `<unknown>`).
func TestAssignDynTraitTargetRejectsUnrelatedValue(t *testing.T) {
	src := assignShapePrelude + `
fn main() {
    let mut v: dyn Shape = Circle { r: 1 }
    v = 5
    println(v.area())
}
`
	_, bag := analyze(t, src)
	errs := bag.Errors()
	if len(errs) != 1 {
		t.Fatalf("expected exactly one error, got %d: %v", len(errs), bag.All())
	}
	if want := "cannot assign i32 to dyn Shape"; !strings.Contains(errs[0].Message, want) {
		t.Fatalf("error = %q, want it to contain %q", errs[0].Message, want)
	}
}

// TestAssignNarrowingIntegerIsReported: a *value* of a different integer width
// at an assignment target is reported, matching the `let` initialiser
// (`cannot assign i64 to i32`) instead of being truncated by the backend.
func TestAssignNarrowingIntegerIsReported(t *testing.T) {
	src := `fn big() -> i64 { return 9000000000 }
fn main() {
    let mut x: i32 = 0
    x = big()
    println(x)
}
`
	_, bag := analyze(t, src)
	errs := bag.Errors()
	if len(errs) != 1 {
		t.Fatalf("expected exactly one error, got %d: %v", len(errs), bag.All())
	}
	if want := "cannot assign i64 to i32"; !strings.Contains(errs[0].Message, want) {
		t.Fatalf("error = %q, want it to contain %q", errs[0].Message, want)
	}
}

// TestAssignIntegerLiteralOutOfRangeIsReported: a literal that does not fit the
// assignment target keeps the precise literal diagnostic (and is not reported a
// second time by the generic assignability message).
func TestAssignIntegerLiteralOutOfRangeIsReported(t *testing.T) {
	src := `fn main() {
    let mut x: i32 = 0
    x = 9000000000
    println(x)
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

// TestAssignWideningIntegerIsAccepted: the same value widened the other way is
// accepted, so the check does not reject the std-shaped counter written with a
// matching annotation.
func TestAssignWideningIntegerIsAccepted(t *testing.T) {
	src := `fn wide() -> i64 { return 9000000000 }
fn main() {
    let mut x: i64 = 0
    x = wide()
    let mut y: i64 = 0
    y = x
    println(y)
}
`
	if _, bag := analyze(t, src); len(bag.Errors()) != 0 {
		t.Fatalf("expected no errors, got: %v", bag.All())
	}
}

// TestAssignCharToI32IsAccepted: a char and an i32 share one LLVM
// representation, so the `.chars()` accumulator shape
// (`let last = 0; ... last = ch`) stays accepted in both directions instead of
// being rejected as an assignment type error.
func TestAssignCharToI32IsAccepted(t *testing.T) {
	src := `fn main() {
    let last = 0
    for ch in "café".chars() {
        last = ch
    }
    println(last)
    let mut c: char = 'a'
    c = 'b'
    println(c)
}
`
	if _, bag := analyze(t, src); len(bag.Errors()) != 0 {
		t.Fatalf("expected no errors, got: %v", bag.All())
	}
}
