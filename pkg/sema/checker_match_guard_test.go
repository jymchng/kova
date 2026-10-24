package sema

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// TestMatchGuardMustBeBool pins PRD p1-05 section 12's E-MATCH-GUARD: an arm's
// `if` guard is a run-time condition, so it must have type bool, exactly like
// an `if` condition (which has been checked since E-TYPE-021).
//
// Before this check the guard's type was never verified, and the failure mode
// was worse than a missing diagnostic:
//
//   - an integer guard (`x if 42`) compiled and evaluated as false, so the arm
//     was silently skipped for every value - no error anywhere;
//   - a string guard reached the backend and failed there with a raw LLVM
//     error wrapped in E-CLI-004:
//     `'%sval' defined with type '{ ptr, i64 }' but expected 'i1'`;
//   - a float guard emitted `br i1 1.5`, which llc rejected with
//     "floating point constant invalid for type".
//
// In the last two cases the compiler reported a broken toolchain rather than a
// bug in the user's program. Each case below fails if the check is removed.
func TestMatchGuardMustBeBool(t *testing.T) {
	cases := []struct {
		name string
		src  string
		// ty is the type the diagnostic must name, so the test proves the
		// guard's own type was inspected rather than a fixed string emitted.
		ty     string
		needle string
	}{
		{
			"integer literal guard (expression form)",
			`fn main() {
    let n = 5
    let v = match n {
        x if 42 => 1,
        _ => 0,
    }
    println(v)
}`,
			"i32", "x if 42",
		},
		{
			"string literal guard",
			`fn main() {
    let n = 5
    let v = match n {
        x if "yes" => 1,
        _ => 0,
    }
    println(v)
}`,
			"&str", `x if "yes"`,
		},
		{
			"float literal guard",
			`fn main() {
    let n = 5
    let v = match n {
        x if 1.5 => 1,
        _ => 0,
    }
    println(v)
}`,
			"f64", "x if 1.5",
		},
		{
			// A non-bool guard on an enum arm is the same bug; this also
			// proves the check runs for the payload-binding arm shape.
			"integer payload used as the guard",
			`enum Shape {
    Circle(i32),
    Point,
}

fn main() {
    let s = Shape::Circle(3)
    let v = match s {
        Shape::Circle(r) if r => 1,
        Shape::Circle(r) => r,
        Shape::Point => 0,
    }
    println(v)
}`,
			"i32", "if r",
		},
		{
			// The statement form of `match` lowers its arms through the same
			// function, so it must be diagnosed identically. Without this case
			// a future split of the two lowerings could regress one silently.
			"integer guard in the statement form",
			`fn main() {
    let n = 5
    match n {
        x if 7 => { println(1) },
        _ => { println(0) },
    }
}`,
			"i32", "x if 7",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bag := checkCtorSrc(t, c.src)
			want := "match guard must be bool, got " + c.ty
			d, ok := findDiagnostic(bag, diagnostics.SeverityError, want)
			if !ok {
				t.Fatalf("expected an error containing %q, got: %v", want, bag.Errors())
			}
			if d.Code != diagnostics.EMatch004 {
				t.Errorf("diagnostic code = %s, want %s", d.Code, diagnostics.EMatch004)
			}
			// The span must point at the guard, not at the match or the arm,
			// so the user is shown the expression whose type is wrong.
			assertLocatedOnLine(t, c.src, d, c.needle)
		})
	}
}

// TestMatchBoolGuardIsAccepted is the counterpart that keeps the new check from
// over-firing: a bool-typed guard must stay legal however it is spelled.
func TestMatchBoolGuardIsAccepted(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			"comparison guard over a bound payload",
			`enum Shape {
    Circle(i32),
    Rect(i32, i32),
    Point,
}

fn classify(s: Shape) -> i32 {
    return match s {
        Shape::Circle(r) if r > 10 => 1,
        Shape::Circle(r) => 2,
        Shape::Rect(w, h) if w > h => 3,
        Shape::Rect(w, h) => 4,
        Shape::Point => 5,
    }
}

fn main() {
    println(classify(Shape::Circle(30)))
}`,
		},
		{
			"guard that is a bool variable",
			`fn main() {
    let n = 5
    let flag = n > 1
    let v = match n {
        x if flag => 1,
        _ => 0,
    }
    println(v)
}`,
		},
		{
			"guard that is a nested match yielding bool",
			`fn main() {
    let n = 5
    let b = true
    let v = match n {
        x if match b { true => true, false => false } => 1,
        _ => 0,
    }
    println(v)
}`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bag := checkCtorSrc(t, c.src)
			for _, d := range bag.All() {
				if strings.Contains(d.Message, "match guard must be bool") {
					t.Errorf("bool guard was wrongly rejected: %q", d.Message)
				}
			}
			if bag.HasErrors() {
				t.Fatalf("expected no errors, got: %v", bag.Errors())
			}
		})
	}
}
