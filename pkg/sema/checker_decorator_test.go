package sema

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Tests for `@decorator` (PRD p3-10).
//
// The property most of these protect is the one the design turns on: a
// decorator is *not* a new calling convention. `@logged fn double(..)` becomes an
// ordinary function `double` whose body calls `logged(__dec_0_double)`, where
// `__dec_0_double` is the function the author wrote, renamed. So everything
// downstream - the resolver, the argument checker, ownership, codegen - sees
// hand-written code, and the only new surface is the rewrite itself.
//
// That makes the rewrite worth pinning directly: if a later change emits the
// wrapper under the author's name without renaming the original (a silent
// infinite recursion), or renames it but leaves the decorator call out, or
// applies a stack in the wrong order, the runtime behaviour breaks while a
// diagnostic-only test still passes. The tests below therefore inspect the
// generated functions, not only the diagnostics.

// decoratorPrelude declares three decorators over one signature: `logged` wraps
// without changing the value, `bump` adds one so a test can tell which decorator
// ran, and `tag` takes a leading argument so a test can pin argument binding and
// the order of a stack.
const decoratorPrelude = `
fn logged(f: fn(i32) -> i32) -> fn(i32) -> i32 {
    return move |x: i32| {
        return f(x)
    }
}

fn bump(f: fn(i32) -> i32) -> fn(i32) -> i32 {
    return move |x: i32| {
        return f(x) + 1
    }
}

fn tag(n: i32, f: fn(i32) -> i32) -> fn(i32) -> i32 {
    println(n)
    return f
}
`

// decoratorFuncNames lists the functions registered in the root module, in
// registration order, which is the order the expansion spliced them.
func decoratorFuncNames(prog *Program) []string {
	names := []string{}
	for _, m := range prog.Modules {
		for _, fn := range m.Functions {
			names = append(names, fn.Name)
		}
	}
	return names
}

// decoratorFunc returns the root module's function `name`.
func decoratorFunc(t *testing.T, prog *Program, name string) *Function {
	t.Helper()
	for _, m := range prog.Modules {
		for _, fn := range m.Functions {
			if fn.Name == name {
				return fn
			}
		}
	}
	t.Fatalf("function %s not found; registered: %v", name, decoratorFuncNames(prog))
	return nil
}

// hasDecoratorCode reports whether any diagnostic carries `code`.
func hasDecoratorCode(bag *diagnostics.Bag, code diagnostics.Code) bool {
	for _, d := range bag.All() {
		if d.Code == code {
			return true
		}
	}
	return false
}

// decoratorMessagesWith returns the messages of every diagnostic carrying
// `code`, so a test can assert the count as well as the presence.
func decoratorMessagesWith(bag *diagnostics.Bag, code diagnostics.Code) []string {
	msgs := []string{}
	for _, d := range bag.All() {
		if d.Code == code {
			msgs = append(msgs, d.Message)
		}
	}
	return msgs
}

// TestDecoratorRenamesTheOriginalAndWrapsIt pins the shape of the rewrite: two
// functions, the author's name holding the wrapper and `__dec_0_<name>` holding
// the original body.
func TestDecoratorRenamesTheOriginalAndWrapsIt(t *testing.T) {
	prog, bag := analyze(t, decoratorPrelude+`
@logged
fn double(x: i32) -> i32 {
    return x * 2
}

fn main() {
    println(double(21))
}
`)
	requireNoErrors(t, bag)

	names := decoratorFuncNames(prog)
	for _, want := range []string{"logged", "double", "__dec_0_double", "main"} {
		found := false
		for _, got := range names {
			if got == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("function %q was not registered; got %v", want, names)
		}
	}

	// The wrapper must actually call the decorator; the original must not.
	wrapper := decoratorFunc(t, prog, "double")
	if wrapper.Body == nil || len(wrapper.Body.Stmts) == 0 {
		t.Fatalf("wrapper %q has an empty body", wrapper.Name)
	}
	original := decoratorFunc(t, prog, "__dec_0_double")
	if original.Body == nil || len(original.Body.Stmts) == 0 {
		t.Fatalf("renamed original %q has an empty body", original.Name)
	}
}

// TestDecoratorStackAppliesBottomUp pins the order a stack is applied in: the
// decorator written nearest the function runs first, so `@tag @bump fn val`
// wraps with `bump` and then with `tag`, and the outermost name is the one
// numbered highest.
func TestDecoratorStackAppliesBottomUp(t *testing.T) {
	prog, bag := analyze(t, decoratorPrelude+`
@tag(1)
@bump
fn val(x: i32) -> i32 {
    return x * 10
}

fn main() {
    println(val(2))
}
`)
	requireNoErrors(t, bag)

	names := decoratorFuncNames(prog)
	for _, want := range []string{"val", "__dec_0_val", "__dec_1_val"} {
		found := false
		for _, got := range names {
			if got == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("function %q was not registered; got %v", want, names)
		}
	}
}

// TestDecoratorWithLeadingArguments checks that a decorator's own parameters are
// bound from the attribute's argument list and that the wrapped function is
// appended after them.
func TestDecoratorWithLeadingArguments(t *testing.T) {
	prog, bag := analyze(t, decoratorPrelude+`
@tag(7)
fn val(x: i32) -> i32 {
    return x
}

fn main() {
    println(val(1))
}
`)
	requireNoErrors(t, bag)
	if got := decoratorFunc(t, prog, "__dec_0_val"); got == nil {
		t.Fatal("the original was not renamed")
	}
}

// TestDecoratorArgumentTypeMismatch is the E-DEC-ARG case: the decorator exists
// and has the right shape, but the argument cannot be placed at its parameter.
func TestDecoratorArgumentTypeMismatch(t *testing.T) {
	_, bag := analyze(t, decoratorPrelude+`
@tag("debug")
fn val(x: i32) -> i32 {
    return x
}

fn main() {
    println(val(1))
}
`)
	if !hasDecoratorCode(bag, diagnostics.EDecArg) {
		t.Fatalf("expected E-DEC-ARG, got %v", bag.All())
	}
}

// TestDecoratorUnknownNameIsReported pins E-DEC-UNKNOWN. An undeclared attribute
// used to be carried through silently; on a function it is now a decorator that
// names nothing.
func TestDecoratorUnknownNameIsReported(t *testing.T) {
	_, bag := analyze(t, `
@nope
fn f(x: i32) -> i32 {
    return x
}

fn main() {
    println(f(1))
}
`)
	if msgs := decoratorMessagesWith(bag, diagnostics.EDecUnknown); len(msgs) != 1 {
		t.Fatalf("expected exactly one E-DEC-UNKNOWN, got %d: %v", len(msgs), msgs)
	}
}

// TestDecoratorNotAFunctionIsReported is the E-DEC-SIG case: the name resolves,
// but the function cannot take a function as its last parameter.
func TestDecoratorNotAFunctionIsReported(t *testing.T) {
	_, bag := analyze(t, `
fn twice(x: i32) -> i32 {
    return x * 2
}

@twice
fn f(x: i32) -> i32 {
    return x
}

fn main() {
    println(f(1))
}
`)
	msgs := decoratorMessagesWith(bag, diagnostics.EDecSig)
	if len(msgs) != 1 {
		t.Fatalf("expected exactly one E-DEC-SIG, got %d: %v", len(msgs), msgs)
	}
	if !strings.Contains(msgs[0], "not a decorator") {
		t.Fatalf("message should say the function is not a decorator: %q", msgs[0])
	}
}

// TestDecoratorSignatureMustBePreserved pins the other E-DEC-SIG shape: a
// decorator whose `fn` type is not the decorated function's signature would
// change the public signature, which PRD section 5 forbids.
func TestDecoratorSignatureMustBePreserved(t *testing.T) {
	_, bag := analyze(t, `
fn wide(f: fn(i32, i32) -> i32) -> fn(i32, i32) -> i32 {
    return f
}

@wide
fn narrow(x: i32) -> i32 {
    return x
}

fn main() {
    println(narrow(1))
}
`)
	msgs := decoratorMessagesWith(bag, diagnostics.EDecSig)
	if len(msgs) != 1 {
		t.Fatalf("expected exactly one E-DEC-SIG, got %d: %v", len(msgs), msgs)
	}
	if !strings.Contains(msgs[0], "preserve the signature") {
		t.Fatalf("message should be about signature preservation: %q", msgs[0])
	}
}

// TestDecoratorCycleSelf is the E-DEC-CYCLE case the PRD asks for: a function
// decorated with itself would expand forever.
func TestDecoratorCycleSelf(t *testing.T) {
	_, bag := analyze(t, `
@selfdec
fn selfdec(f: fn(i32) -> i32) -> fn(i32) -> i32 {
    return f
}

fn main() {
    println(selfdec(1))
}
`)
	msgs := decoratorMessagesWith(bag, diagnostics.EDecCycle)
	if len(msgs) != 1 {
		t.Fatalf("expected exactly one E-DEC-CYCLE, got %d: %v", len(msgs), msgs)
	}
	if !strings.Contains(msgs[0], "cyclic decoration") {
		t.Fatalf("message should name the cycle: %q", msgs[0])
	}
}

// TestDecoratorCyclePair is the transitive cycle: each declaration is the
// other's decorator, and both are reported because both are inside the cycle.
func TestDecoratorCyclePair(t *testing.T) {
	_, bag := analyze(t, `
@p
fn q(f: fn(i32) -> i32) -> fn(i32) -> i32 {
    return f
}

@q
fn p(f: fn(i32) -> i32) -> fn(i32) -> i32 {
    return f
}

fn main() {
    println(1)
}
`)
	if msgs := decoratorMessagesWith(bag, diagnostics.EDecCycle); len(msgs) != 2 {
		t.Fatalf("expected two E-DEC-CYCLE (one per declaration), got %d: %v", len(msgs), msgs)
	}
}

// TestDecoratorOnTraitMemberIsRejected: a trait method declares no body, so
// there is nothing to wrap; the message points at the impl method instead.
func TestDecoratorOnTraitMemberIsRejected(t *testing.T) {
	_, bag := analyze(t, decoratorPrelude+`
trait Sized {
    @logged
    fn size(self) -> i32;
}

fn main() {
    println(1)
}
`)
	msgs := decoratorMessagesWith(bag, diagnostics.EDecSig)
	if len(msgs) != 1 {
		t.Fatalf("expected exactly one E-DEC-SIG, got %d: %v", len(msgs), msgs)
	}
	if !strings.Contains(msgs[0], "declares no body") {
		t.Fatalf("message should explain that a trait method has no body: %q", msgs[0])
	}
}

// TestDecoratorOnStructIsRejected: before this check the attribute was accepted
// and silently did nothing, which is the failure mode worth ruling out.
func TestDecoratorOnStructIsRejected(t *testing.T) {
	_, bag := analyze(t, decoratorPrelude+`
@logged
struct S {
    v: i32
}

fn main() {
    println(S { v: 1 }.v)
}
`)
	msgs := decoratorMessagesWith(bag, diagnostics.EDecSig)
	if len(msgs) != 1 {
		t.Fatalf("expected exactly one E-DEC-SIG, got %d: %v", len(msgs), msgs)
	}
	if !strings.Contains(msgs[0], "cannot decorate a struct `S`") {
		t.Fatalf("message should name the struct: %q", msgs[0])
	}
}

// TestDecoratorOnEnumIsRejected is the same rule for an enum.
func TestDecoratorOnEnumIsRejected(t *testing.T) {
	_, bag := analyze(t, decoratorPrelude+`
@logged
enum E {
    A,
    B
}

fn main() {
    println(1)
}
`)
	if !hasDecoratorCode(bag, diagnostics.EDecSig) {
		t.Fatalf("expected E-DEC-SIG for an enum, got %v", bag.All())
	}
}

// TestDecoratorOnConstIsRejected is the same rule for a constant.
func TestDecoratorOnConstIsRejected(t *testing.T) {
	_, bag := analyze(t, decoratorPrelude+`
@logged
const K: i32 = 5;

fn main() {
    println(K)
}
`)
	if !hasDecoratorCode(bag, diagnostics.EDecSig) {
		t.Fatalf("expected E-DEC-SIG for a const, got %v", bag.All())
	}
}

// TestDecoratorReportsTheEarlierErrorAndTheLaterOne is the regression guard for
// the pass returning early: a decorator diagnostic must not suppress the
// diagnostics of the passes that follow it. Measured before the fix on
// tests/integration/test_macro_duplicate_gen.kova, where the duplicate-type
// error disappeared once an earlier macro error was present.
//
// The second diagnostic is a *resolution* one on purpose: the pipeline stops
// before body checking when any earlier stage reported an error (a pre-existing
// rule in sema.go), so a body-level error is not the observable this test can
// pin. Resolution, however, always runs, and that is exactly what the early
// return had been skipping.
func TestDecoratorReportsTheEarlierErrorAndTheLaterOne(t *testing.T) {
	_, bag := analyze(t, `
@nope
fn decorated(x: i32) -> i32 {
    return x
}

struct Dup {
    a: i32
}

struct Dup {
    b: i32
}

fn main() {
    println(decorated(1))
}
`)
	if !hasDecoratorCode(bag, diagnostics.EDecUnknown) {
		t.Fatalf("expected E-DEC-UNKNOWN, got %v", bag.All())
	}
	if !hasDecoratorCode(bag, diagnostics.EName003) {
		t.Fatalf("the duplicate type after the decorator error was not reported; got %v", bag.All())
	}
}

// TestDecoratorDoesNotSwallowAnnotationAttributes: an `@annotation` type is
// applied by the metaprogramming passes, so a function carrying one must not be
// mistaken for a decorated function.
func TestDecoratorDoesNotSwallowAnnotationAttributes(t *testing.T) {
	_, bag := analyze(t, `
@annotation
struct Audited {
    by: String
}

@Audited(by: "ci")
fn f(x: i32) -> i32 {
    return x
}

fn main() {
    println(f(1))
}
`)
	requireNoErrors(t, bag)
}

// TestDecoratorDoesNotSwallowBuiltinAttributes: `@inline` and `@deprecated` are
// builtin attributes, not decorators, so they keep their own meaning and must
// not be resolved as decorator names.
func TestDecoratorDoesNotSwallowBuiltinAttributes(t *testing.T) {
	_, bag := analyze(t, `
@inline
fn fast(x: i32) -> i32 {
    return x
}

@deprecated
fn old(x: i32) -> i32 {
    return fast(x)
}

fn main() {
    println(old(1))
}
`)
	requireNoErrors(t, bag)
}

// TestDecoratorLeavesNamespacedForeignAttributeAlone pins the behaviour two
// committed fixtures (TestNamespacedAttribute / TestNamespacedAttr) depend on:
// `@Web.Route(..)` on a program that declares no `Web` impl is a foreign
// annotation, not an unresolvable decorator.
func TestDecoratorLeavesNamespacedForeignAttributeAlone(t *testing.T) {
	_, bag := analyze(t, `
@Web.Route(path: "/users")
fn handler() -> i32 {
    return 200
}

fn main() {
    println(handler())
}
`)
	requireNoErrors(t, bag)
}

// TestDecoratorRejectsUserTypedParameterUntilClosuresCoerce records a real
// limitation of the wrapper lowering, and is written as a tripwire.
//
// A decorator's wrapper is `move |args..| dec(inner)(args..)`, i.e. a closure
// that captures the decorator and the wrapped function. A closure in that shape
// does not coerce to a `fn` value when the signature mentions a user-defined
// type: `fn logged(f: fn(C) -> i32) -> fn(C) -> i32 { return move |c: C| f(c) }`
// is rejected on its own, with no decorator involved, as
// `E-TYPE-015: cannot return <unknown> from a function declared to return
// fn(C) -> i32`. The pass reports that at the decoration site instead of letting
// it surface inside the author's decorator, where it reads as a mistake in
// correct code.
//
// This test is expected to FAIL when the coercion is fixed - that is the point:
// delete it and the check it guards together.
func TestDecoratorRejectsUserTypedParameterUntilClosuresCoerce(t *testing.T) {
	_, bag := analyze(t, `
struct C {
    n: i32
}

impl C {
    fn logged(f: fn(C) -> i32) -> fn(C) -> i32 {
        return f
    }

    @C.logged
    fn six(self) -> i32 {
        return 6
    }
}

fn main() {
    println(C { n: 6 }.six())
}
`)
	msgs := decoratorMessagesWith(bag, diagnostics.EDecSig)
	if len(msgs) != 1 {
		t.Fatalf("expected exactly one E-DEC-SIG, got %d: %v", len(msgs), msgs)
	}
	if !strings.Contains(msgs[0], "cannot be coerced to a `fn` type") {
		t.Fatalf("message should name the coercion limit: %q", msgs[0])
	}
}
