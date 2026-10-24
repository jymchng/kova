package e2e

import (
	"strings"
	"testing"
)

// Tests for the implicit tail-expression return: a function body is an
// expression, so a body that ends in a trailing expression yields that
// expression. The trailing value must be coerced to the declared return type
// exactly as an explicit `return` would be. Before this the code generator
// ignored the trailing value entirely (it emitted `ret <type> zeroinitializer`),
// so `fn f() -> String { "hi" }` silently returned an empty string and
// `fn f() -> i64 { x }` returned 0; once the value was returned, an
// uncoerced `&str` payload produced ill-typed IR that only failed inside llc.

// TestTrailingStringIsReturnedAndCoerced pins the case that used to emit
// `ret { i8*, i64, i64 } %sval` — a two-field `&str` value returned from a
// function whose signature says three-field `String`.
func TestTrailingStringIsReturnedAndCoerced(t *testing.T) {
	r := CompileOK(t, `
fn f() -> String {
    "hi"
}

fn main() {
    println(f())
}
`, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	if strings.Contains(r.LLVMIR, "ret { i8*, i64, i64 } zeroinitializer") {
		t.Error("the trailing String literal must not be dropped in favour of zeroinitializer")
	}
	if strings.Contains(r.LLVMIR, "ret { i8*, i64, i64 } %sval") {
		t.Error("a two-field &str value must be copied into an owned String before the ret")
	}
	// The owned String is built from ptr/len/capacity, so the conversion goes
	// through kova_str_concat and produces a three-field insertvalue chain.
	if !strings.Contains(r.LLVMIR, "@kova_str_concat") {
		t.Error("expected the &str trailing value to be copied via kova_str_concat")
	}
	if !strings.Contains(r.LLVMIR, "insertvalue { i8*, i64, i64 }") {
		t.Error("expected a three-field String value to be constructed")
	}
}

// TestTrailingResultConstructorIsRebuilt pins the case that used to emit the
// constructor's own un-rebuilt type: `fn f() -> Result<i32, String> { Ok(1) }`
// must return a Result whose error slot is the declared String, not the `()`
// placeholder the constructor leaves behind.
func TestTrailingResultConstructorIsRebuilt(t *testing.T) {
	r := CompileOK(t, `
fn f() -> Result<i32, String> {
    Ok(1)
}

fn main() {
    match f() {
        Ok(v) => println(v),
        Err(e) => println(e),
    }
}
`, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	if !strings.Contains(r.LLVMIR, "define { i8, i32, { i8*, i64, i64 } } @kova___f") {
		t.Error("expected f to be declared as Result<i32, String>")
	}
	if strings.Contains(r.LLVMIR, "ret { i8, i32, {} }") {
		t.Error("the trailing Ok(1) must be rebuilt into Result<i32, String>, not returned as Result<i32, ()>")
	}
	if strings.Contains(r.LLVMIR, "ret { i8, i32, { i8*, i64, i64 } } zeroinitializer") {
		t.Error("the trailing constructor value must not be dropped in favour of zeroinitializer")
	}
	// Returning the constructor's own value (`%ok.2`, typed `{ i8, i32, {} }`)
	// where the signature says `{ i8, i32, { i8*, i64, i64 } }` is exactly the
	// ill-typed IR this test exists to prevent.
	if strings.Contains(r.LLVMIR, "ret { i8, i32, { i8*, i64, i64 } } %ok") {
		t.Error("the constructor value must be rebuilt into the declared Result type before the ret")
	}
	// The rebuild extracts the constructor fields and re-inserts them into the
	// declared Result type.
	if !strings.Contains(r.LLVMIR, "insertvalue { i8, i32, { i8*, i64, i64 } }") {
		t.Error("expected the Result<i32, String> value to be rebuilt with insertvalue before the ret")
	}
	if !strings.Contains(r.LLVMIR, "ret { i8, i32, { i8*, i64, i64 } } %rb") {
		t.Error("expected the rebuilt Result<i32, String> value to be returned")
	}
}

// TestTrailingConcreteValueIsCoercedToDynTrait covers a trailing concrete value
// returned from a function declared to return a trait object. The value must be
// wrapped as a { vtable, data } fat pointer; returning the bare struct produced
// invalid IR (and a crash on the previous implementation).
func TestTrailingConcreteValueIsCoercedToDynTrait(t *testing.T) {
	r := CompileOK(t, `
trait Shape {
    fn area(self) -> i32;
}

struct Circle {
    r: i32,
}

impl Shape for Circle {
    fn area(self) -> i32 {
        return self.r * self.r;
    }
}

fn f() -> dyn Shape {
    Circle { r: 3 }
}

fn main() {
    println(f().area())
}
`, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	if !strings.Contains(r.LLVMIR, "define { i8*, i8* } @kova___f") {
		t.Error("expected f to be declared as a { vtable, data } trait object")
	}
	if !strings.Contains(r.LLVMIR, "vtable_Shape_Circle") {
		t.Error("expected the trailing struct to be wrapped with the Circle vtable")
	}
	if strings.Contains(r.LLVMIR, "ret { i8*, i8* } %sval") {
		t.Error("the bare struct must not be returned where a fat pointer is expected")
	}
}

// TestTrailingMatchValueIsReturned covers the most common implicit return: a
// match used as the function's tail expression. Both the arm join and the
// trailing coercion must apply, so the message payload of the Err arm is an
// owned String (the declared error type) rather than a borrowed &str.
func TestTrailingMatchValueIsReturned(t *testing.T) {
	r := CompileOK(t, `
fn f(n: i32) -> Result<i32, String> {
    match n {
        0 => Ok(1),
        _ => Err("bad"),
    }
}

fn main() {
    match f(0) {
        Ok(v) => println(v),
        Err(e) => println(e),
    }
}
`, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	// The arms join at Result<i32, &str> (the Err arm's payload is a string
	// literal), so the phi itself is the two-field form; the trailing coercion
	// must then rebuild the whole value into the declared Result<i32, String>
	// before the return. Returning the phi directly hands the caller a value
	// whose LLVM type contradicts the function signature.
	if strings.Contains(r.LLVMIR, "ret { i8, i32, { i8*, i64, i64 } } %mexpr.phi") {
		t.Error("the joined match value must be rebuilt as the declared Result type before the ret")
	}
	if !strings.Contains(r.LLVMIR, "insertvalue { i8, i32, { i8*, i64, i64 } }") {
		t.Error("expected the match value to be rebuilt into Result<i32, String> with insertvalue")
	}
	if !strings.Contains(r.LLVMIR, "ret { i8, i32, { i8*, i64, i64 } } %rb") {
		t.Error("expected the rebuilt match value to be returned as Result<i32, String>")
	}
}

// TestTrailingReturnTypeMismatchIsRejected is the negative counterpart: a
// trailing expression that cannot be represented as the declared return type
// must be a compile-time error rather than ill-typed IR.
func TestTrailingReturnTypeMismatchIsRejected(t *testing.T) {
	cases := []struct {
		name   string
		src    string
		needle string
	}{
		{
			"string literal returned from an i32 function",
			`fn f() -> i32 {
    "hi"
}

fn main() {
    println(f())
}`,
			"cannot return &str from a function declared to return i32",
		},
		{
			"struct returned from an i32 function",
			`struct P {
    x: i32,
}

fn f() -> i32 {
    P { x: 1 }
}

fn main() {
    println(f())
}`,
			"cannot return",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := CompileFail(t, tc.src)
			if !HasErrorContaining(r.Bag, tc.needle) {
				t.Fatalf("expected %q, got: %v", tc.needle, r.Bag.All())
			}
		})
	}
}

// TestTrailingUnitBodyIsUnchanged guards the conservative side of the change: a
// non-unit function whose body merely performs a unit-typed side effect must
// keep its previous behaviour (the trailing value is not treated as a value to
// return, so no spurious "cannot return ()" diagnostic appears).
func TestTrailingUnitBodyIsUnchanged(t *testing.T) {
	r := CompileOK(t, `
fn f() -> i32 {
    println("side effect")
}

fn main() {
    println(f())
}
`, false)
	if r.Bag.HasErrors() {
		t.Fatalf("expected no errors, got: %v", r.Bag.All())
	}
}
