package sema

import (
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Tests for E-GENERIC-ARITY (PRD p1-03 section 12, p3-05 section 12).
//
// The struct and enum turbofish paths had arity checks (E-CALL-101,
// E-ENUM-010); the function path had none. Because monomorphize binds only the
// arguments it is handed, too few left the remaining parameters unbound and the
// instantiated signature was resolved with a `B` still in it -- which surfaced
// as `:0:0: error[E-TYPE-039]: unknown type B`, an internal type error at no
// source location naming a parameter the caller wrote correctly. Too many were
// ignored outright, so a call that did not describe its declaration was
// accepted.
//
// The tests pin three things: the wrong count is reported with the new code (in
// both directions), the message tells the reader the counts rather than naming
// a type parameter, and a correct turbofish still instantiates.

func TestTurbofishWithTooFewTypeArgumentsIsReported(t *testing.T) {
	_, bag := analyze(t, `
fn pair[A, B](a: A, b: B) -> A { return a }

fn main() {
    println(pair[i32](1, 2))
}
`)
	if !hasCode(bag, diagnostics.EGenericArity) {
		t.Fatalf("a turbofish naming 1 of 2 type parameters must report E-GENERIC-ARITY, got: %v", bag.All())
	}
}

func TestTurbofishWithTooManyTypeArgumentsIsReported(t *testing.T) {
	_, bag := analyze(t, `
fn id[A](a: A) -> A { return a }

fn main() {
    println(id[i32, i64](1))
}
`)
	if !hasCode(bag, diagnostics.EGenericArity) {
		t.Fatalf("a turbofish naming 2 of 1 type parameters must report E-GENERIC-ARITY, got: %v", bag.All())
	}
}

// The message must describe the arity, not leak the unbound parameter the old
// path blamed. `unknown type B` is exactly the diagnostic this code replaces.
func TestTurbofishArityMessageStatesBothCounts(t *testing.T) {
	_, bag := analyze(t, `
fn pair[A, B](a: A, b: B) -> A { return a }

fn main() {
    println(pair[i32](1, 2))
}
`)
	msg := messageOfCode(bag, diagnostics.EGenericArity)
	if msg == "" {
		t.Fatalf("no E-GENERIC-ARITY was produced: %v", bag.All())
	}
	for _, want := range []string{"pair", "2", "1"} {
		if !contains(msg, want) {
			t.Errorf("E-GENERIC-ARITY must name %q, got %q", want, msg)
		}
	}
	if contains(msg, "unknown type") {
		t.Errorf("the arity diagnostic must not read like E-TYPE-039, got %q", msg)
	}
}

// One mistake, one diagnostic: the check runs before monomorphization so the
// unbound parameters it used to expose are never resolved and cannot cascade.
func TestTurbofishArityIsReportedOnce(t *testing.T) {
	_, bag := analyze(t, `
fn pair[A, B](a: A, b: B) -> A { return a }

fn main() {
    println(pair[i32](1, 2))
}
`)
	n := 0
	for _, d := range bag.All() {
		if d.Code == diagnostics.EGenericArity {
			n++
		}
	}
	if n != 1 {
		t.Errorf("one wrong turbofish must report E-GENERIC-ARITY once, got %d: %v", n, bag.All())
	}
}

// A count that matches still instantiates, in every spelling.
func TestCorrectTurbofishArityIsAccepted(t *testing.T) {
	_, bag := analyze(t, `
fn pair[A, B](a: A, b: B) -> A { return a }

fn scaled[const N: i32](x: i32) -> i32 { return x * N }

fn main() {
    println(pair[i32, i64](1, 2))
    println(pair(1, 2))
    println(scaled[3](4))
}
`)
	if bag.HasErrors() {
		t.Fatalf("a turbofish of the right length must be accepted, got: %v", bag.All())
	}
}

// A method of a generic impl inherits the impl's type parameters, so a turbofish
// on it names them (`Wrapper::peek[i32]()` fills the impl's `T`). The resolver
// merges the impl's parameters into the method's GenericParams and can leave a
// name there twice -- `impl[T] Wrapper[T] { fn peek() }` yields [T, T] -- so the
// count must be by distinct name. Counting the raw list claimed `peek` took two
// type arguments and rejected the one-argument spelling below, which is correct
// and monomorphises cleanly.
func TestTurbofishArityCountsInheritedImplParamsOnce(t *testing.T) {
	_, bag := analyze(t, `
struct Wrapper[T] { v: T }

impl[T] Wrapper[T] {
    fn make(v: T) -> Wrapper[T] { return Wrapper { v: v }; }
    fn peek() -> i32 { return Self::make(7).v; }
}

fn main() {
    println(Wrapper::peek[i32]());
}
`)
	if hasCode(bag, diagnostics.EGenericArity) {
		t.Fatalf("`Wrapper::peek[i32]()` names the impl's one type parameter and must be accepted, got: %v", bag.All())
	}
	if bag.HasErrors() {
		t.Fatalf("expected no errors, got: %v", bag.All())
	}
}

// `infer U` marks a parameter the caller must not supply, so it takes no
// turbofish slot. Counting it would reject the correct call below, and this is
// the shape tests/integration/test_infer_only_param.kova exercises end to end.
func TestInferOnlyParamTakesNoTurbofishSlot(t *testing.T) {
	_, bag := analyze(t, `
fn process[T, infer U: i32](value: T) -> T { return value }

fn main() {
    println(process[i32](42))
}
`)
	if bag.HasErrors() {
		t.Fatalf("an infer-only parameter must not be required at the call site, got: %v", bag.All())
	}
}

// `...T` absorbs zero or more type arguments, so it makes the count a lower
// bound: naming the fixed prefix is legal, and naming more is legal too.
func TestVariadicParamMakesTheCountALowerBound(t *testing.T) {
	_, bag := analyze(t, `
fn first[...T](a: i32) -> i32 { return a }

fn main() {
    println(first[i32](7))
    println(first[i32, i64](7))
}
`)
	if bag.HasErrors() {
		t.Fatalf("a variadic type parameter must accept any number of arguments, got: %v", bag.All())
	}
}
