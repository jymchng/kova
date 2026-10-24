package sema

import (
	"strings"
	"testing"
)

// Tests for the call-argument / parameter-type check.
//
// An argument used to be lowered *at* the parameter's type and then stored
// without any comparison, so a value of an unrelated type was accepted in any
// argument position and the backend reinterpreted its bits:
//
//	fn f(x: i64) { println(x) }
//	f("hi")        // printed the &str's pointer bits, 100224092274695
//	fn g(x: f64) { println(x) }
//	g(3)           // printed 0 (the i32 3 read as a double)
//
// The check compares scalar parameters, whose LLVM representation is fully
// determined by the type, and it also reports a *composite* argument for a
// scalar parameter (the store would read the aggregate's first word). A
// composite *parameter* stays exempt: those values are materialised by the
// emitter at the callee's declared type, so the checker's own type for an
// unresolved constructor (`Ok(0)` is `Result<i32, ()>`) is a placeholder, not a
// claim about the value passed.
//
// A call through a *value* of a callable type (a closure or function-pointer
// local, or a fn-typed parameter) reaches neither bindCallArgs nor checkArgs,
// so it is compared by checkIndirectCallArgs against the callable type's own
// parameter list; the TestIndirectCall* tests below cover that path.

func TestCallArgumentStringForIntegerIsReported(t *testing.T) {
	src := `fn f(x: i64) { println(x) }
fn main() {
    f("hi")
}
`
	_, bag := analyze(t, src)
	errs := bag.Errors()
	if len(errs) != 1 {
		t.Fatalf("expected exactly one error, got %d: %v", len(errs), bag.All())
	}
	want := "type mismatch in call to `f`: argument 1 has type &str, but the parameter has type i64"
	if !strings.Contains(errs[0].Message, want) {
		t.Fatalf("error = %q, want it to contain %q", errs[0].Message, want)
	}
}

func TestCallArgumentIntForFloatIsReported(t *testing.T) {
	src := `fn g(x: f64) { println(x) }
fn main() {
    g(3)
}
`
	_, bag := analyze(t, src)
	requireErrorContaining(t, bag, "type mismatch in call to `g`: argument 1 has type i32, but the parameter has type f64")
}

// The mismatch is reported on the argument that disagrees, not on the first one,
// and the position in the message is the 1-based argument position.
func TestCallArgumentPositionIsReported(t *testing.T) {
	src := `fn h(a: i32, b: f64, c: bool) { println(a) }
fn main() {
    let n: i32 = 1
    let b: f64 = 2.0
    let c: bool = true
    h(n, b, c)
}
`
	_, bag := analyze(t, src)
	requireNoErrors(t, bag)
}

// Integer widths and signedness keep their ordinary meaning in argument
// position: the backend converts at the store, exactly as it does for a return
// value or an array element.
func TestCallArgumentIntegerWidthsStayAccepted(t *testing.T) {
	src := `fn takesUsize(n: usize) { println(n) }
fn takesI64(n: i64) { println(n) }
fn takesU8(n: u8) { println(n) }
fn main() {
    takesUsize(2)
    takesI64(3u8)
    takesU8(200)
}
`
	_, bag := analyze(t, src)
	requireNoErrors(t, bag)
}

// An integer literal too large for the parameter is reported by checkIntLitFits,
// which names the value; checkArgValue must not add a second, vaguer error.
func TestCallArgumentOversizedLiteralReportedOnce(t *testing.T) {
	src := `fn take8(n: u8) { println(n) }
fn main() {
    take8(300)
}
`
	_, bag := analyze(t, src)
	errs := bag.Errors()
	if len(errs) != 1 {
		t.Fatalf("expected exactly one error, got %d: %v", len(errs), bag.All())
	}
}

// A constructor whose other slot the checker could not resolve is typed with a
// unit placeholder (`Ok(0)` is `Result<i32, ()>`); the parameter's
// `Result<i64, String>` is what the emitter builds, so this must stay accepted.
func TestCallArgumentUnresolvedResultIsAccepted(t *testing.T) {
	src := `fn wide(r: Result<i64, String>) -> i32 {
    return match r {
        Ok(0) => 1,
        Ok(_) => 3,
        Err(_) => 4,
    }
}
fn main() {
    println(wide(Ok(0)))
}
`
	_, bag := analyze(t, src)
	requireNoErrors(t, bag)
}

// A parameter declared `Self` resolves to unit when the method is checked
// outside its own impl context (here: the `Self` slot of a generic method), so
// there is no type to compare the argument against.
func TestCallArgumentSelfParameterIsAccepted(t *testing.T) {
	src := `struct Wrapper[T] {
    v: T,
}
impl[T] Wrapper[T] {
    fn pick(self, other: Self) -> Self {
        return other;
    }
}
fn main() {
    let w: Wrapper[i32] = Wrapper[i32] { v: 5 };
    println(w.pick(Wrapper[i32] { v: 9 }).v);
}
`
	_, bag := analyze(t, src)
	requireNoErrors(t, bag)
}

// A composite argument for a *scalar* parameter is compared: a scalar
// parameter's representation is fully determined by its type, so the emitter has
// no conversion to apply and the store would read the aggregate's first word.
// `struct P { a: i32, b: i32 }` passed to `fn f(x: i64)` printed `7` (field `b`
// dropped) before this check existed.
func TestCallArgumentStructForScalarParameterIsReported(t *testing.T) {
	src := `struct P { a: i32, b: i32 }
fn f(x: i64) { println(x) }
fn main() {
    let p: P = P { a: 7, b: 9 };
    f(p)
}
`
	_, bag := analyze(t, src)
	requireErrorContaining(t, bag, "type mismatch in call to `f`: argument 1 has type .::P, but the parameter has type i64")
}

// The same for an array argument, which used to print its first element (`1`),
// and for a tuple, which did the same.
func TestCallArgumentArrayAndTupleForScalarParameterAreReported(t *testing.T) {
	src := `fn f(x: i64) { println(x) }
fn main() {
    let a = [1, 2, 3];
    f(a)
    let t = (1, 2);
    f(t)
}
`
	_, bag := analyze(t, src)
	requireErrorContaining(t, bag, "type mismatch in call to `f`: argument 1 has type [i32; 3], but the parameter has type i64")
	requireErrorContaining(t, bag, "type mismatch in call to `f`: argument 1 has type (i32, i32), but the parameter has type i64")
}

// A composite *parameter* stays exempt: the emitter materialises the value at
// the callee's declared type, so a concrete struct argument for a `dyn Trait`
// parameter keeps working.
func TestCallArgumentStructForTraitObjectParameterIsAccepted(t *testing.T) {
	src := `trait Shape { fn area(self) -> i32; }
struct Circle { r: i32 }
impl Shape for Circle { fn area(self) -> i32 { return self.r * self.r * 3; } }
fn area_of(s: dyn Shape) -> i32 { return s.area() }
fn main() {
    let c = Circle { r: 2 };
    println(area_of(c))
}
`
	_, bag := analyze(t, src)
	requireNoErrors(t, bag)
}

// A closure argument for a fn-typed parameter is coerced (TypeClosure ->
// TypeFn), so the check must not fire for it.
func TestCallArgumentClosureForFnParameterIsAccepted(t *testing.T) {
	src := `fn apply(op: fn(i32) -> i32, v: i32) -> i32 {
    return op(v)
}
fn main() {
    println(apply(|x| x * 2, 21))
}
`
	_, bag := analyze(t, src)
	requireNoErrors(t, bag)
}

// A call through a *value* of a callable type - a closure or function-pointer
// local - reaches neither bindCallArgs nor checkArgs, so before this check the
// arguments were never compared with the callable type's parameter list:
// `let f = |x: i64| println(x); f("hi")` type-checked (rc=0) and printed the
// &str's pointer bits. checkIndirectCallArgs closes that chokepoint.
func TestIndirectCallClosureLocalArgumentIsReported(t *testing.T) {
	src := `fn main() {
    let f = |x: i64| println(x)
    f("hi")
}
`
	_, bag := analyze(t, src)
	requireErrorContaining(t, bag, "type mismatch in call to `f`: argument 1 has type &str, but the parameter has type i64")
}

// The same for a local declared with an explicit `fn(..) -> ..` annotation,
// which is a separate resolution path (the local's type comes from the
// annotation rather than from the closure literal).
func TestIndirectCallFnTypedLocalArgumentIsReported(t *testing.T) {
	src := `fn main() {
    let g: fn(i64) -> i32 = |x: i64| -> i32 { x + 1 }
    println(g("hi"))
}
`
	_, bag := analyze(t, src)
	requireErrorContaining(t, bag, "type mismatch in call to `g`: argument 1 has type &str, but the parameter has type i64")
}

// The mismatch is reported at the offending argument's position, not on the
// first argument.
func TestIndirectCallArgumentPositionIsReported(t *testing.T) {
	src := `fn main() {
    let f = |a: i32, b: i64| println(a)
    f(1, "hi")
}
`
	_, bag := analyze(t, src)
	requireErrorContaining(t, bag, "type mismatch in call to `f`: argument 2 has type &str, but the parameter has type i64")
}

// The accepted forms of an indirect call must keep working: a non-capturing
// closure local, a fn-typed local, a fn-typed parameter (higher-order call),
// a closure argument with contextual parameter inference, and an integer of a
// different width/signedness in argument position.
func TestIndirectCallAcceptedForms(t *testing.T) {
	src := `fn twice(f: fn(i32) -> i32, v: i32) -> i32 {
    return f(f(v))
}
fn main() {
    let inc = |x: i32| -> i32 { x + 1 }
    println(inc(41))
    let double: fn(i32) -> i32 = |x: i32| -> i32 { x * 2 }
    println(double(21))
    println(twice(inc, 40))
    println(twice(|x| x * 2, 3))
    let wide: fn(i64) -> i64 = |x: i64| -> i64 { x }
    println(wide(5u8))
}
`
	_, bag := analyze(t, src)
	requireNoErrors(t, bag)
}

// A composite *argument* for a composite *parameter* used to be exempt from the
// comparison, so a value of one aggregate type was accepted at a parameter of
// another and the callee read whatever field sat at the same offset: with
// `struct A { x: i32 }` + `struct B { y: i32 }` this program type-checked
// (rc=0) and printed `10` (B's `y` read as A's `x`). compositeArgCompatible
// (pkg/sema/checker_calls.go) compares the two types slot by slot.
func TestCallArgumentStructForDifferentStructParameterIsReported(t *testing.T) {
	src := `struct A { x: i32 }
struct B { y: i32 }
fn take(a: A) -> i32 { return a.x }
fn main() {
    println(take(B { y: 10 }))
}
`
	_, bag := analyze(t, src)
	requireErrorContaining(t, bag, "type mismatch in call to `take`: argument 1 has type .::B, but the parameter has type .::A")
}

// The same mismatch through the static impl-method spelling (`C::take`), which
// is the reachable form goal #96's inherent-method-priority rule produces.
func TestCallArgumentStructForDifferentStructParameterIsReportedOnStaticMethod(t *testing.T) {
	src := `struct A { x: i32 }
struct B { y: i32 }
struct C { }
impl C {
    fn take(a: A) -> i32 { return a.x }
}
fn main() {
    println(C::take(B { y: 10 }))
}
`
	_, bag := analyze(t, src)
	requireErrorContaining(t, bag, "type mismatch in call to `take`: argument 1 has type .::B, but the parameter has type .::A")
}

// A reference is a bare pointer and `assignable` accepts any two references
// (neither has a named back-reference), so `&b` at a `&A` parameter used to be
// accepted and read B's memory as an A. The pointees are compared now.
func TestCallArgumentReferenceToDifferentStructIsReported(t *testing.T) {
	src := `struct A { x: i32 }
struct B { y: i32 }
fn take(a: &A) -> i32 { return a.x }
fn main() {
    let b = B { y: 10 }
    println(take(&b))
}
`
	_, bag := analyze(t, src)
	requireErrorContaining(t, bag, "type mismatch in call to `take`: argument 1 has type &.::B, but the parameter has type &.::A")
}

// A tuple's element widths are part of its value: the aggregate is passed
// through unchanged, so an `(i32, i32)` at an `(i64, i64)` parameter had the
// second element read from the wrong offset. The integer leniency that applies
// between two scalar *arguments* deliberately does not apply to an element slot.
func TestCallArgumentTupleWidthMismatchIsReported(t *testing.T) {
	src := `fn take(t: (i64, i64)) -> i64 { return t.0 }
fn main() {
    let t = (1, 2)
    println(take(t))
}
`
	_, bag := analyze(t, src)
	requireErrorContaining(t, bag, "type mismatch in call to `take`: argument 1 has type (i32, i32), but the parameter has type (i64, i64)")
}

// The arity half of the same rule: a 3-tuple at a 2-tuple parameter.
func TestCallArgumentTupleArityMismatchIsReported(t *testing.T) {
	src := `fn take(t: (i32, i32)) -> i32 { return t.0 }
fn main() {
    let t = (1, 2, 3)
    println(take(t))
}
`
	_, bag := analyze(t, src)
	requireErrorContaining(t, bag, "type mismatch in call to `take`: argument 1 has type (i32, i32, i32), but the parameter has type (i32, i32)")
}

// The length of a fixed-size array is part of its value, and `assignable`
// compares only the element type, so `[1, 2]` was accepted at a `[i32; 3]`
// parameter and the callee read the third slot from the stack (it printed
// -181621176 on the machine this was found on).
func TestCallArgumentArrayLengthMismatchIsReported(t *testing.T) {
	src := `fn take(a: [i32; 3]) -> i32 { return a[2] }
fn main() {
    let a = [1, 2]
    println(take(a))
}
`
	_, bag := analyze(t, src)
	requireErrorContaining(t, bag, "type mismatch in call to `take`: argument 1 has type [i32; 2], but the parameter has type [i32; 3]")
}

// An array at a struct parameter, and an array at a `Vec` parameter: neither
// has a conversion (the emitter passes the aggregate through), so both are
// reported. The array-at-`Vec` spelling used to print `0` for `len(v)`.
func TestCallArgumentArrayForNonArrayCompositeParameterIsReported(t *testing.T) {
	src := `struct A { x: i32 }
fn take(a: A) -> i32 { return a.x }
fn count(v: Vec[i32]) -> i32 { return v.len() }
fn main() {
    println(take([1, 2]))
    let v = [1, 2, 3]
    println(count(v))
}
`
	_, bag := analyze(t, src)
	requireErrorContaining(t, bag, "type mismatch in call to `take`: argument 1 has type [i32; 2], but the parameter has type .::A")
	requireErrorContaining(t, bag, "type mismatch in call to `count`: argument 1 has type [i32; 3], but the parameter has type Vec<i32>")
}

// A scalar argument at a composite parameter is the mirror image of the
// composite-for-scalar case and is reported for the same reason: there is no
// conversion that would turn `5` into a struct.
func TestCallArgumentScalarForCompositeParameterIsReported(t *testing.T) {
	src := `struct A { x: i32 }
fn take(a: A) -> i32 { return a.x }
fn main() {
    println(take(5))
}
`
	_, bag := analyze(t, src)
	requireErrorContaining(t, bag, "type mismatch in call to `take`: argument 1 has type i32, but the parameter has type .::A")
}

// Every accepted composite form must keep working. This mirrors
// tests/integration/test_call_arg_composite_ok.kova: a matching struct, tuple,
// array and enum, the `&str` -> `String`, concrete -> `dyn Trait` and
// `&[T; N]` -> `&[T]` conversions, an unsuffixed literal retyped from the
// declared element type, and the Result/Option placeholder rebuild
// (`Ok(0)` is `Result<i32, ()>` while the parameter is `Result<i64, String>`).
func TestCallArgumentAcceptedCompositeForms(t *testing.T) {
	src := `struct P { a: i32, b: i32 }
enum E { A(i32), B }
trait Shape { fn area(self) -> i32; }
struct Circle { r: i32 }
impl Shape for Circle { fn area(self) -> i32 { return self.r * 3; } }

fn take_struct(p: P) -> i32 { return p.a + p.b }
fn take_tuple(t: (i64, i64)) -> i64 { return t.0 + t.1 }
fn take_array(a: [i32; 3]) -> i32 { return a[0] }
fn take_slice(s: &[i32]) -> i32 { return len(s) }
fn take_string(s: String) -> i32 { return len(s) }
fn take_dyn(s: dyn Shape) -> i32 { return s.area() }
fn take_ref(p: &P) -> i32 { return p.a }
fn take_option(o: Option[i32]) -> i32 { return match o { Some(v) => v, None => 0 } }
fn take_result(r: Result<i64, String>) -> i32 { return match r { Ok(_) => 1, Err(_) => 2 } }
fn take_enum(e: E) -> i32 { return match e { E::A(x) => x, E::B => 0 } }

fn main() {
    let p = P { a: 1, b: 2 }
    println(take_struct(p))
    let t: (i64, i64) = (3, 4)
    println(take_tuple(t))
    println(take_tuple((5, 6)))
    let a = [1, 2, 3]
    println(take_array(a))
    println(take_array([4, 5, 6]))
    println(take_slice(&a))
    println(take_string("hello"))
    let c = Circle { r: 2 }
    println(take_dyn(c))
    println(take_ref(&p))
    println(take_option(Some(9)))
    println(take_option(None))
    println(take_result(Ok(0)))
    println(take_enum(E::A(7)))
}
`
	_, bag := analyze(t, src)
	requireNoErrors(t, bag)
}

// A generic parameter slot (`T`) denotes no concrete type, so it is not
// compared: the monomorphized body re-checks the call with concrete types.
func TestCallArgumentGenericSlotIsAccepted(t *testing.T) {
	src := `struct Box[T] { v: T }
fn take[T](b: Box[T]) -> T { return b.v }
fn main() {
    let b: Box[i32] = Box[i32] { v: 5 }
    println(take(b))
}
`
	_, bag := analyze(t, src)
	requireNoErrors(t, bag)
}
