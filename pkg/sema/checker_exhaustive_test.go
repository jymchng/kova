package sema

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// findDiagnostic returns the first diagnostic of the given severity whose
// message contains substr.
func findDiagnostic(bag *diagnostics.Bag, sev diagnostics.Severity, substr string) (diagnostics.Diagnostic, bool) {
	for _, d := range bag.All() {
		if d.Severity == sev && strings.Contains(d.Message, substr) {
			return d, true
		}
	}
	return diagnostics.Diagnostic{}, false
}

// assertLocatedOnLine fails when the diagnostic does not point at a real
// source line containing needle, i.e. when the reported source location is
// missing or wrong.
func assertLocatedOnLine(t *testing.T, src string, d diagnostics.Diagnostic, needle string) {
	t.Helper()
	line := d.Span.Start.Line
	lines := strings.Split(src, "\n")
	if line < 1 || line > len(lines) {
		t.Fatalf("diagnostic %q has no usable source location (line %d)", d.Message, line)
	}
	if !strings.Contains(lines[line-1], needle) {
		t.Fatalf("diagnostic %q points at line %d (%q), which does not contain %q",
			d.Message, line, strings.TrimSpace(lines[line-1]), needle)
	}
}

// TestMatchExhaustiveMissingVariantRejected covers the hard error for a match
// on a finite enum/Option/Result scrutinee that ignores a variant and has no
// catch-all.
func TestMatchExhaustiveMissingVariantRejected(t *testing.T) {
	cases := []struct {
		name   string
		src    string
		want   string
		needle string
	}{
		{
			"enum: one missing variant, qualified patterns",
			`enum Shape {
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
}`,
			"non-exhaustive match on Shape: missing variant `Empty`",
			"match",
		},
		{
			"enum: one missing variant, bare patterns",
			`enum Color {
    Red,
    Green,
    Blue,
}

fn main() {
    let c = Color::Red
    match c {
        Red => println(1),
        Green => println(2),
    }
}`,
			"non-exhaustive match on Color: missing variant `Blue`",
			"match",
		},
		{
			"enum: several missing variants are all listed",
			`enum Flag {
    A,
    B,
    C,
    D,
}

fn main() {
    let f = Flag::A
    match f {
        Flag::A => println(1),
        Flag::C => println(3),
    }
}`,
			"non-exhaustive match on Flag: missing variants `B`, `D`",
			"match",
		},
		{
			"option: missing None",
			`fn main() {
    let o: Option<i32> = Some(1)
    let v = match o {
        Some(x) => x,
    }
    println(v)
}`,
			"non-exhaustive match on Option: missing variant `None`",
			"match",
		},
		{
			"result: missing Err",
			`fn main() {
    let r: Result<i32, String> = Ok(1)
    match r {
        Ok(v) => println(v),
    }
}`,
			"non-exhaustive match on Result: missing variant `Err`",
			"match",
		},
		{
			"generic enum instance: missing variant",
			`enum Maybe[T] {
    Nothing,
    Just(T),
}

fn main() {
    let m = Maybe[i32]::Just(1)
    let v = match m {
        Maybe::Just(x) => x,
    }
    println(v)
}`,
			"non-exhaustive match on Maybe: missing variant `Nothing`",
			"match",
		},
		{
			"or-pattern alternatives do not hide a gap",
			`enum E {
    A,
    B,
    C,
}

fn main() {
    let e = E::A
    let v = match e {
        A | B => 1,
    }
    println(v)
}`,
			"non-exhaustive match on E: missing variant `C`",
			"match",
		},
		{
			"a guarded arm does not count as coverage (neither variant is covered)",
			`fn main() {
    let o: Option<i32> = Some(1)
    let v = match o {
        Some(x) if x > 0 => x,
    }
    println(v)
}`,
			"non-exhaustive match on Option: missing variants `Some`, `None`",
			"match",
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

// TestMatchExhaustiveAccepted covers the matches that must stay legal: full
// coverage, a wildcard or binding catch-all, and scrutinee types without an
// enumerable set of constructors.
func TestMatchExhaustiveAccepted(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			"enum: all variants, qualified",
			`enum Shape {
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
}`,
		},
		{
			"enum: all variants, bare names",
			`enum Shape {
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
}`,
		},
		{
			"enum: partial coverage with wildcard",
			`enum Shape {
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
}`,
		},
		{
			"enum: partial coverage with binding catch-all",
			`enum Shape {
    Circle,
    Rect,
}

fn name(s: Shape) -> i32 {
    return match s {
        Shape::Circle => 1,
        other => 0,
    }
}

fn main() {
    println(name(Shape::Rect))
}`,
		},
		{
			"enum: or-pattern covers the remaining variants",
			`enum E {
    A,
    B,
    C,
}

fn main() {
    let e = E::A
    let v = match e {
        A | B => 1,
        C => 3,
    }
    println(v)
}`,
		},
		{
			"option + result: full coverage",
			`fn main() {
    let o: Option<i32> = Some(1)
    let v = match o {
        Some(x) => x,
        None => 0,
    }
    let r: Result<i32, String> = Ok(v)
    let w = match r {
        Ok(n) => n,
        Err(e) => 0,
    }
    println(w)
}`,
		},
		{
			"option: wildcard catch-all",
			`fn main() {
    let o: Option<i32> = Some(1)
    let v = match o {
        Some(x) => x,
        _ => 0,
    }
    println(v)
}`,
		},
		{
			"non-enumerable scrutinee: integer match without wildcard",
			`fn classify(n: i32) -> &str {
    return match n {
        0 => "zero",
        1 => "one",
    }
}

fn main() {
    println(classify(7))
}`,
		},
		{
			"non-enumerable scrutinee: string match",
			`fn classify(s: &str) -> i32 {
    return match s {
        "a" => 1,
    }
}

fn main() {
    println(classify("b"))
}`,
		},
		{
			"nested enum patterns are exhaustive at the top level",
			`enum Inner {
    One(i32),
    Two(i32),
}

enum Outer {
    Wrap(Inner),
    Plain(i32),
}

fn read(o: Outer) -> i32 {
    return match o {
        Outer::Wrap(Inner::One(n)) => n,
        Outer::Wrap(Inner::Two(n)) => n * 2,
        Outer::Wrap(other) => 0 - 1,
        Outer::Plain(n) => n + n,
    }
}

fn main() {
    println(read(Outer::Wrap(Inner::One(3))))
}`,
		},
		{
			"bare name for a payload variant matches the variant (payload ignored)",
			`enum Shape {
    Circle(i32),
    Empty,
}

fn area(s: Shape) -> i32 {
    return match s {
        Circle => 1,
        Empty => 0,
    }
}

fn main() {
    println(area(Shape::Circle(5)))
}`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bag := checkCtorSrc(t, c.src)
			if bag.HasErrors() {
				t.Fatalf("expected no errors, got: %v", bag.Errors())
			}
			for _, w := range bag.Warnings() {
				if strings.Contains(w.Message, "unreachable match arm") {
					t.Fatalf("expected no unreachable-arm warning, got: %v", w.Message)
				}
			}
		})
	}
}

// TestMatchUnreachableArmsWarned covers the unreachable-arm diagnostics. They
// are warnings (not errors) so that programs compiling today keep compiling,
// but they must be reported with the offending arm's source location.
func TestMatchUnreachableArmsWarned(t *testing.T) {
	cases := []struct {
		name   string
		src    string
		want   string
		needle string
	}{
		{
			"duplicate variant arm",
			`enum E {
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
}`,
			"unreachable match arm: variant `A` is already matched by an earlier arm",
			"E::A => println(3)",
		},
		{
			"arm after wildcard catch-all",
			`enum E {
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
}`,
			"unreachable match arm: an earlier arm already matches every value",
			"E::B => println(3)",
		},
		{
			"duplicate wildcard arm",
			`fn main() {
    let o: Option<i32> = Some(1)
    match o {
        _ => println(0),
        _ => println(1),
    }
}`,
			"unreachable match arm: an earlier arm already matches every value",
			"_ => println(1)",
		},
		{
			"arm after binding catch-all",
			`enum E {
    A,
    B,
}

fn main() {
    let e = E::A
    match e {
        any => println(0),
        E::B => println(2),
    }
}`,
			"unreachable match arm: an earlier arm already matches every value",
			"E::B => println(2)",
		},
		{
			"duplicate builtin variant arm (Ok twice)",
			`fn main() {
    let r: Result<i32, String> = Ok(1)
    match r {
        Ok(v) => println(v),
        Err(e) => println(e),
        Ok(v) => println(v),
    }
}`,
			"unreachable match arm: variant `Ok` is already matched by an earlier arm",
			"Ok(v) => println(v),",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bag := checkCtorSrc(t, c.src)
			if bag.HasErrors() {
				t.Fatalf("unreachable arms must not be hard errors, got: %v", bag.Errors())
			}
			d, ok := findDiagnostic(bag, diagnostics.SeverityWarning, c.want)
			if !ok {
				t.Fatalf("expected a warning containing %q, got: %v", c.want, bag.All())
			}
			assertLocatedOnLine(t, c.src, d, c.needle)
		})
	}
}

// TestMatchExhaustiveReachableArmsAreNotWarned guards against false positives:
// a guarded arm after a catch-all, and duplicate literal arms on a
// non-enumerable scrutinee, must not be reported.
func TestMatchExhaustiveReachableArmsAreNotWarned(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			"guarded arm after catch-all is still reachable",
			`enum E {
    A,
    B,
}

fn main() {
    let e = E::A
    let v = match e {
        _ => 0,
        E::A if false => 1,
    }
    println(v)
}`,
		},
		{
			"integer match arms are never judged unreachable",
			`fn main() {
    let n = 3
    let v = match n {
        0 => 0,
        0 => 1,
    }
    println(v)
}`,
		},
		{
			// Regression: an arm covering a variant with a refutable
			// sub-pattern does not make a later, wider arm for the same
			// variant dead code. Only *fully covered* variants make a
			// duplicate arm unreachable.
			"partially covering nested arms keep a later wide arm reachable",
			`enum Inner {
    One(i32),
    Two(i32),
    Three(i32),
}

enum Outer {
    Wrap(Inner),
    Plain(i32),
}

fn read(o: Outer) -> i32 {
    return match o {
        Outer::Wrap(Inner::One(n)) => n,
        Outer::Wrap(other) => 0 - 1,
        Outer::Plain(n) => n + n,
    }
}

fn main() {
    println(read(Outer::Wrap(Inner::Two(3))))
}`,
		},
		{
			// Same shape, but every payload of `Wrap` is enumerated by
			// refutable arms first: the trailing wide arm is still not
			// reported, because nested exhaustiveness is not required and
			// dead-code analysis must not depend on it.
			"nested arms covering every payload are not reported",
			`enum Inner {
    One(i32),
    Two(i32),
}

enum Outer {
    Wrap(Inner),
    Plain(i32),
}

fn read(o: Outer) -> i32 {
    return match o {
        Outer::Wrap(Inner::One(n)) => n,
        Outer::Wrap(Inner::Two(n)) => n * 2,
        Outer::Wrap(other) => 0 - 1,
        Outer::Plain(n) => n + n,
    }
}

fn main() {
    println(read(Outer::Wrap(Inner::One(3))))
}`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bag := checkCtorSrc(t, c.src)
			if bag.HasErrors() {
				t.Fatalf("expected no errors, got: %v", bag.Errors())
			}
			for _, w := range bag.Warnings() {
				if strings.Contains(w.Message, "unreachable match arm") {
					t.Fatalf("unexpected unreachable-arm warning: %v", w.Message)
				}
			}
		})
	}
}
