package e2e

import (
	"strings"
	"testing"
)

// Tests for `@decorator` (PRD p3-10), exercising the whole front end.
//
// The sema tests in pkg/sema pin the rewrite itself. These tests pin what the
// rewrite is *for*: the emitted program still has one function under the
// author's name, the original is a separate symbol, and the two are joined by a
// real call to the decorator, so a future emitter change that drops the wrapper
// (or the rename) shows up as a missing symbol instead of a passing unit test.

const decoratorLoggedProgram = `
fn logged(f: fn(i32) -> i32) -> fn(i32) -> i32 {
    return move |x: i32| {
        println("enter")
        let r = f(x)
        println("leave")
        return r
    }
}

@logged
fn double(x: i32) -> i32 {
    return x * 2
}

fn main() {
    println(double(21))
}
`

// TestDecoratorEmitsWrapperAndRenamedOriginal is the IR check: the wrapper keeps
// the author's name, the original body moves to `__dec_0_`, and the wrapper
// calls the decorator with the renamed original as its argument.
func TestDecoratorEmitsWrapperAndRenamedOriginal(t *testing.T) {
	r := CompileOK(t, decoratorLoggedProgram, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	for _, want := range []string{
		"define i32 @kova___double",
		"define i32 @kova_____dec_0_double",
		"call i32 (i32)* @kova___logged(",
	} {
		if !strings.Contains(r.LLVMIR, want) {
			t.Fatalf("emitted IR does not contain %q", want)
		}
	}
	// The renamed original must not call the decorator: it is the body the
	// author wrote, and letting the decorator into it would recurse.
	original := r.LLVMIR[strings.Index(r.LLVMIR, "define i32 @kova_____dec_0_double"):]
	if end := strings.Index(original, "\n}"); end >= 0 {
		original = original[:end]
	}
	if strings.Contains(original, "@kova___logged(") {
		t.Fatal("the renamed original calls the decorator, which would recurse")
	}
}

// TestDecoratorAcceptsLeadingArguments: a decorator that takes its own
// parameters is called with them ahead of the wrapped function.
func TestDecoratorAcceptsLeadingArguments(t *testing.T) {
	r := CompileOK(t, `
fn tag(n: i32, f: fn(i32) -> i32) -> fn(i32) -> i32 {
    println(n)
    return f
}

@tag(7)
fn val(x: i32) -> i32 {
    return x
}

fn main() {
    println(val(1))
}
`, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	if !strings.Contains(r.LLVMIR, "call i32 (i32)* @kova___tag(i32 7, i32 (i32)* @kova_____dec_0_val)") {
		t.Fatal("the decorator was not called with its argument ahead of the wrapped function")
	}
}

// TestDecoratorKeepsTheDecoratedSignature: a decorated function is called with
// its own parameter list, so the call site is unchanged by the expansion.
func TestDecoratorKeepsTheDecoratedSignature(t *testing.T) {
	r := CompileOK(t, `
fn logged(f: fn(i32, i32) -> i32) -> fn(i32, i32) -> i32 {
    return f
}

@logged
fn add(a: i32, b: i32) -> i32 {
    return a + b
}

fn main() {
    println(add(20, 22))
}
`, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	if !strings.Contains(r.LLVMIR, "define i32 @kova___add(i32 %arg.0, i32 %arg.1)") {
		t.Fatal("the wrapper does not have the decorated function's signature")
	}
}

// TestDecoratorUnknownName: E-DEC-UNKNOWN.
func TestDecoratorUnknownName(t *testing.T) {
	r := CompileFail(t, `
@nope
fn f(x: i32) -> i32 {
    return x
}

fn main() {
    println(f(1))
}
`)
	if !HasErrorContaining(r.Bag, "unknown decorator") {
		t.Fatalf("expected an unknown-decorator diagnostic, got %v", r.Bag.All())
	}
}

// TestDecoratorOnTypeIsRejected: an attribute on a struct is not silently
// accepted (goal: a decorator that does nothing is a defect, not a no-op).
func TestDecoratorOnTypeIsRejected(t *testing.T) {
	r := CompileFail(t, `
fn logged(f: fn(i32) -> i32) -> fn(i32) -> i32 {
    return f
}

@logged
struct S {
    v: i32
}

fn main() {
    println(S { v: 1 }.v)
}
`)
	if !HasErrorContaining(r.Bag, "cannot decorate a struct") {
		t.Fatalf("expected a type-decoration diagnostic, got %v", r.Bag.All())
	}
}

// TestDecoratorCycleIsRejected: E-DEC-CYCLE stops an expansion that would not
// terminate.
func TestDecoratorCycleIsRejected(t *testing.T) {
	r := CompileFail(t, `
@selfdec
fn selfdec(f: fn(i32) -> i32) -> fn(i32) -> i32 {
    return f
}

fn main() {
    println(selfdec(1))
}
`)
	if !HasErrorContaining(r.Bag, "cyclic decoration") {
		t.Fatalf("expected a cycle diagnostic, got %v", r.Bag.All())
	}
}
