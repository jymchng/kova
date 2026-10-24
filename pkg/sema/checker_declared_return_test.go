package sema

import (
	"strings"
	"testing"
)

// TestDeclaredBoundaryLiteralFits pins the literal-fit check at the declared
// boundaries: a `return` value, a function body's trailing expression, a match
// arm (whose result is the body's value), and the body of a closure annotated
// with `-> T`.
//
// The literal is typed from its value (i32, or i64 when the value does not fit
// in i32), so `fn f() -> i32 { 9000000000 }` used to be accepted and printed 0,
// and `|| -> i32 { 9000000000 }` printed 410065408 (the low 32 bits of
// 0x218711A00) - the same silent truncation `let big: i32 = 9000000000` is
// already rejected for. The negative cases below are that bug; the positive
// ones guard the literal that does fit and the shape of the check itself.
func TestDeclaredBoundaryLiteralFits(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			"trailing literal does not fit the return type",
			"fn f() -> i32 { 9000000000 }\nfn main() { println(f()) }",
			"integer literal 9000000000 does not fit in i32",
		},
		{
			"returned literal does not fit the return type",
			"fn f() -> u8 { return 300 }\nfn main() { println(f()) }",
			"integer literal 300 does not fit in u8",
		},
		{
			"closure annotation rejects a literal that does not fit",
			"fn main() { let g = || -> i32 { 9000000000 }; println(g()) }",
			"integer literal 9000000000 does not fit in i32",
		},
		{
			"match arm literal does not fit the declared result",
			"fn f(n: i32) -> i32 { match n { 0 => 9000000000, _ => 1 } }\nfn main() { println(f(0)) }",
			"integer literal 9000000000 does not fit in i32",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bag := checkCtorSrc(t, c.src)
			if !bag.HasErrors() {
				t.Fatalf("expected the error %q, got none", c.want)
			}
			var found bool
			for _, d := range bag.Errors() {
				if strings.Contains(d.Message, c.want) {
					found = true
				}
			}
			if !found {
				t.Fatalf("expected an error containing %q, got: %v", c.want, bag.Errors())
			}
		})
	}
}

// TestDeclaredBoundaryLiteralsThatFit is the positive control for the test
// above: the check must not fire for a literal the declared type can represent,
// nor for a widening, and it must not turn the deliberately lenient integer
// width/signedness handling at a declared boundary into an error.
//
// The `usize -> i32` and `u64 -> u8` cases are the ones pinned by
// TestReturnIntegerWidthCoercion and tests/integration/test_return_int_coercion.kova:
// `len` and indexing hand out `usize` everywhere, so a `-> i32` function that
// returns `len(s)` stays legal, and the backend truncates or extends the value.
func TestDeclaredBoundaryLiteralsThatFit(t *testing.T) {
	srcs := []struct {
		name string
		src  string
	}{
		{
			"trailing literal that fits",
			"fn f() -> i32 { 7 }\nfn main() { println(f()) }",
		},
		{
			"trailing literal above i32 fits an i64 return",
			"fn f() -> i64 { 9000000000 }\nfn main() { println(f()) }",
		},
		{
			"trailing expression that fits a narrow unsigned return",
			"fn f() -> u8 { 255 }\nfn main() { println(f()) }",
		},
		{
			"closure annotation accepts a literal that fits",
			"fn main() { let g = || -> u8 { 200 }; println(g()) }",
		},
		{
			"match arms whose literals fit",
			"fn f(n: i32) -> i32 { match n { 0 => 1, _ => 2 } }\nfn main() { println(f(0)) }",
		},
		{
			"usize -> i32 return stays legal (pinned)",
			"fn size(s: String) -> i32 { return len(s) }\nfn main() { println(size(\"hi\")) }",
		},
		{
			"u64 -> u8 return stays legal (pinned)",
			"fn f(n: u64) -> u8 { return n }\nfn main() { println(f(3)) }",
		},
		{
			"u8 -> u32 return widens (pinned)",
			"fn f(n: u8) -> u32 { return n }\nfn main() { println(f(3)) }",
		},
		{
			"closure annotation with a &str body coerces to String",
			"fn main() { let g = || -> String { \"x\" }; println(g()) }",
		},
	}
	for _, c := range srcs {
		t.Run(c.name, func(t *testing.T) {
			bag := checkCtorSrc(t, c.src)
			if bag.HasErrors() {
				t.Fatalf("expected no errors, got: %v", bag.Errors())
			}
		})
	}
}

// TestClosureAnnotationIsChecked pins that a closure's `-> T` annotation is not
// ignored: the body has to satisfy the annotated type, exactly like a function
// body satisfies its declared return type. The annotation used to be stored and
// never consulted, so `|| -> String { 42 }` type-checked and the annotation was
// only felt by the backend.
func TestClosureAnnotationIsChecked(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			"integer body against a String annotation",
			"fn main() { let g = || -> String { 42 }; println(g()) }",
			"cannot return i32 from a closure declared to return String",
		},
		{
			"&str body against an i32 annotation",
			"fn main() { let g = || -> i32 { \"hi\" }; println(g()) }",
			"cannot return &str from a closure declared to return i32",
		},
		{
			"trailing &str body against an i32 annotation",
			"fn f() -> i32 { \"hi\" }\nfn main() { println(f()) }",
			"cannot return &str from a function declared to return i32",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bag := checkCtorSrc(t, c.src)
			if !bag.HasErrors() {
				t.Fatalf("expected the error %q, got none", c.want)
			}
			var found bool
			for _, d := range bag.Errors() {
				if strings.Contains(d.Message, c.want) {
					found = true
				}
			}
			if !found {
				t.Fatalf("expected an error containing %q, got: %v", c.want, bag.Errors())
			}
		})
	}
}
