package e2e

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

const exhaustiveShapeProgram = `
enum Shape {
    Circle,
    Rect,
    Empty,
}

fn area(s: Shape) -> i32 {
    return match s {
        Shape::Circle => 1,
        Shape::Rect => 2,
        Shape::Empty => 0,
    }
}

fn main() {
    println(area(Shape::Circle))
    println(area(Shape::Rect))
    println(area(Shape::Empty))
}
`

// TestMatchBareVariantPatternsCompareTags pins the pattern semantics that the
// exhaustiveness pass relies on: a bare identifier naming a variant of the
// scrutinee enum is a variant test, not a binding. Before this, every bare arm
// matched and the first arm always won.
func TestMatchBareVariantPatternsCompareTags(t *testing.T) {
	r := CompileOK(t, `
enum Shape {
    Circle,
    Rect,
    Empty,
}

fn area(s: Shape) -> i32 {
    return match s {
        Circle => 1,
        Rect => 2,
        Empty => 0,
    }
}

fn main() {
    println(area(Shape::Circle))
    println(area(Shape::Rect))
    println(area(Shape::Empty))
}
`, true)
	if !r.HasIR {
		t.Fatal("expected LLVM IR to be emitted")
	}
	// Three variants need at least two tag comparisons (the last arm may be
	// the fall-through), so a single comparison means the arms collapsed into
	// one always-matching binding.
	if got := strings.Count(r.LLVMIR, "icmp eq i32"); got < 2 {
		t.Errorf("expected the bare variant arms to compare the enum tag (>=2 icmp eq i32), got %d\n%s",
			got, r.LLVMIR)
	}
}

// TestMatchExhaustiveMissingVariantIsError is the negative counterpart: a
// match that ignores a variant and has no catch-all must be rejected, and the
// diagnostic must name the missing variant and point at the match.
func TestMatchExhaustiveMissingVariantIsError(t *testing.T) {
	r := CompileFail(t, `
enum Shape {
    Circle,
    Rect,
    Empty,
}

fn main() {
    let s = Shape::Circle
    match s {
        Shape::Circle => println(1),
        Shape::Rect => println(2),
    }
}
`)
	d, ok := firstDiagnostic(r.Bag, diagnostics.SeverityError, "non-exhaustive match on Shape: missing variant `Empty`")
	if !ok {
		t.Fatalf("expected the missing-variant error, got: %v", r.Bag.All())
	}
	if d.Span.Start.Line != 10 {
		t.Errorf("expected the error at the `match` line (10), got line %d", d.Span.Start.Line)
	}
}

// TestMatchExhaustiveOptionMissingNone covers the built-in Option domain.
func TestMatchExhaustiveOptionMissingNone(t *testing.T) {
	r := CompileFail(t, `
fn main() {
    let o: Option<i32> = Some(1)
    let v = match o {
        Some(x) => x,
    }
    println(v)
}
`)
	if !HasErrorContaining(r.Bag, "non-exhaustive match on Option: missing variant `None`") {
		t.Fatalf("expected the missing-None error, got: %v", r.Bag.All())
	}
}

// TestMatchExhaustiveResultMissingErr covers the built-in Result domain.
func TestMatchExhaustiveResultMissingErr(t *testing.T) {
	r := CompileFail(t, `
fn main() {
    let r: Result<i32, String> = Ok(1)
    match r {
        Ok(v) => println(v),
    }
}
`)
	if !HasErrorContaining(r.Bag, "non-exhaustive match on Result: missing variant `Err`") {
		t.Fatalf("expected the missing-Err error, got: %v", r.Bag.All())
	}
}

// TestMatchExhaustiveWildcardSatisfiesCheck shows that a wildcard or binding
// catch-all keeps a partial match legal.
func TestMatchExhaustiveWildcardSatisfiesCheck(t *testing.T) {
	CompileOK(t, `
enum Shape {
    Circle,
    Rect,
    Empty,
}

fn area(s: Shape) -> i32 {
    return match s {
        Shape::Circle => 1,
        _ => 0,
    }
}

fn main() {
    println(area(Shape::Empty))
}
`, false)

	CompileOK(t, `
fn main() {
    let o: Option<i32> = Some(1)
    let v = match o {
        Some(x) => x,
        other => 0,
    }
    println(v)
}
`, false)
}

// TestMatchNonEnumerableScrutineeNotForced shows that matches over types
// without an enumerable set of constructors are not required to be
// exhaustive.
func TestMatchNonEnumerableScrutineeNotForced(t *testing.T) {
	CompileOK(t, `
fn classify(n: i32) -> &str {
    return match n {
        0 => "zero",
        1 => "one",
    }
}

fn classify_str(s: &str) -> i32 {
    return match s {
        "a" => 1,
    }
}

fn main() {
    println(classify(7))
    println(classify_str("b"))
}
`, true)
}

// TestMatchUnreachableArmWarns verifies the diagnostic for dead arms: it must
// be reported (with the arm's location) but must not fail the build.
func TestMatchUnreachableArmWarns(t *testing.T) {
	r := Compile(`
enum E {
    A,
    B,
}

fn main() {
    let e = E::A
    match e {
        E::A => println(1),
        _ => println(2),
        E::B => println(3),
    }
}
`, false)
	if r.Bag.HasErrors() {
		t.Fatalf("unreachable arms must be warnings, not errors: %v", r.Bag.Errors())
	}
	d, ok := firstDiagnostic(r.Bag, diagnostics.SeverityWarning,
		"unreachable match arm: an earlier arm already matches every value")
	if !ok {
		t.Fatalf("expected the unreachable-arm warning, got: %v", r.Bag.All())
	}
	if d.Span.Start.Line != 12 {
		t.Errorf("expected the warning at the dead arm (line 12), got line %d", d.Span.Start.Line)
	}

	r2 := Compile(`
enum E {
    A,
    B,
}

fn main() {
    let e = E::A
    match e {
        E::A => println(1),
        E::B => println(2),
        E::A => println(3),
    }
}
`, false)
	if r2.Bag.HasErrors() {
		t.Fatalf("duplicate arms must be warnings, not errors: %v", r2.Bag.Errors())
	}
	if !hasWarningContaining(r2.Bag, "unreachable match arm: variant `A` is already matched by an earlier arm") {
		t.Fatalf("expected the duplicate-arm warning, got: %v", r2.Bag.All())
	}
}

// TestMatchGuardedArmDoesNotCover documents that a guard makes an arm
// refutable: it can never be the arm that completes an exhaustive match.
func TestMatchGuardedArmDoesNotCover(t *testing.T) {
	r := CompileFail(t, `
fn main() {
    let o: Option<i32> = Some(1)
    let v = match o {
        Some(x) if x > 0 => x,
        None => 0,
    }
    println(v)
}
`)
	if !HasErrorContaining(r.Bag, "non-exhaustive match on Option: missing variant `Some`") {
		t.Fatalf("expected the missing-Some error, got: %v", r.Bag.All())
	}
}

// TestMatchExhaustiveGenericEnumInstance checks the check also runs on
// monomorphized generic enum instances.
func TestMatchExhaustiveGenericEnumInstance(t *testing.T) {
	r := CompileFail(t, `
enum Maybe[T] {
    Nothing,
    Just(T),
}

fn main() {
    let m = Maybe[i32]::Just(1)
    let v = match m {
        Maybe::Just(x) => x,
    }
    println(v)
}
`)
	if !HasErrorContaining(r.Bag, "non-exhaustive match on Maybe: missing variant `Nothing`") {
		t.Fatalf("expected the missing-Nothing error, got: %v", r.Bag.All())
	}

	CompileOK(t, `
enum Maybe[T] {
    Nothing,
    Just(T),
}

fn value(m: Maybe[i32]) -> i32 {
    return match m {
        Maybe::Just(v) => v,
        Maybe::Nothing => 0 - 1,
    }
}

fn main() {
    println(value(Maybe[i32]::Just(21)))
    println(value(Maybe[i32]::Nothing))
}
`, true)
}

// firstDiagnostic returns the first diagnostic of the given severity whose
// message contains substr.
func firstDiagnostic(bag *diagnostics.Bag, sev diagnostics.Severity, substr string) (diagnostics.Diagnostic, bool) {
	for _, d := range bag.All() {
		if d.Severity == sev && strings.Contains(d.Message, substr) {
			return d, true
		}
	}
	return diagnostics.Diagnostic{}, false
}

// hasWarningContaining reports whether the bag carries a matching warning.
func hasWarningContaining(bag *diagnostics.Bag, substr string) bool {
	_, ok := firstDiagnostic(bag, diagnostics.SeverityWarning, substr)
	return ok
}
