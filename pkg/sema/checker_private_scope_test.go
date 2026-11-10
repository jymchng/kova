package sema

import (
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Tests for the rule that `pub` governs *cross-module* access only: inside the
// module that declares an item, every item is visible.
//
// The resolver registers a function under its short name only when it is `pub`
// or belongs to the root module, so a private helper of a child module used to be
// reachable only by its module-qualified path -- even from inside that module:
//
//	mod m {
//	    fn helper(n: i32) -> i32 { return n + 1 }      // private helper
//	    pub fn caller() -> i32 { return helper(1) }    // E-CALL-114
//	}
//
// reported `E-CALL-114 unknown function helper` for the function declared eight
// lines above the call. This is not a hypothetical: every internal helper of
// std/runtime/*.kova had to be marked `pub` before its own module could call it,
// which is what discovering it in the runtime port looked like.
//
// The fix mirrors lookupConstName: the module's own declaration list
// (Module.Functions, which the resolver fills whatever the visibility) is
// consulted before the program-wide short-name slot, and the slot keeps exactly
// the reach it had, so a private function of *another* module is still not a
// candidate for a bare name and its qualified spelling still trips
// E-USE-PRIVATE.

// TestPrivateHelperIsVisibleInItsOwnModule is the direct regression test: a
// private helper called by a private function of the same module type-checks, and
// the call resolves to that module's own declaration (not to some other module's
// function of the same short name).
func TestPrivateHelperIsVisibleInItsOwnModule(t *testing.T) {
	prog, bag := analyzeModFiles(t,
		[]string{""},
		[]string{`mod m {
    fn helper(n: i32) -> i32 { return n + 1 }

    fn caller() -> i32 { return helper(41) }

    pub fn entry() -> i32 { return caller() }
}

fn main() {
    println(m::entry())
}`})
	requireNoErrors(t, bag)

	helper := fnByMangledPath(prog, "m::helper")
	caller := fnByMangledPath(prog, "m::caller")
	if helper == nil || caller == nil {
		t.Fatalf("expected `m::helper` and `m::caller` to be registered; have helper=%v caller=%v",
			helper != nil, caller != nil)
	}
	calls := bodyCallsOf(t, caller)
	if len(calls) != 1 {
		t.Fatalf("`m::caller` body has %d calls, want 1", len(calls))
	}
	if got := llvmName(calls[0]); got != helper.LLVMName {
		t.Fatalf("`helper(41)` in module m resolved to %s, want %s (the module's own private helper)",
			got, helper.LLVMName)
	}
}

// TestPrivateHelperIsVisibleInItsFileModule pins the same rule for a module that
// is a *file* (`mod m;`), which is the shape the runtime port hit:
// std/runtime/gc.kova is one module and its helpers are all private to it.
func TestPrivateHelperIsVisibleInItsFileModule(t *testing.T) {
	bag, prog := analyzeUseProject(t, map[string]string{
		"main": `mod m;
fn main() {
    println(m::total())
}`,
		"m": `const STEP: i32 = 3

fn twice(n: i32) -> i32 { return n + n }

fn add_step(n: i32) -> i32 { return twice(n) + STEP }

pub fn total() -> i32 { return add_step(20) }`,
	})
	requireNoErrors(t, bag)
	if fnByMangledPath(prog, "m::twice") == nil || fnByMangledPath(prog, "m::add_step") == nil {
		t.Fatalf("the private helpers of m were not registered by path")
	}
}

// TestPrivateExternIsVisibleInItsOwnModule covers the other half the goal names:
// a non-`pub` `extern "C" fn ...;` declaration is a module item like any other,
// so the module that declares it can call it, and the call keeps the unmangled
// C symbol (a mangled one would declare a function nothing implements).
func TestPrivateExternIsVisibleInItsOwnModule(t *testing.T) {
	prog, bag := analyzeModFiles(t,
		[]string{""},
		[]string{`mod io {
    extern "C" fn write(fd: i32, buf: *u8, n: usize) -> isize;
    extern "C" fn malloc(n: usize) -> *u8;

    fn alloc(n: usize) -> *u8 { return malloc(n) }

    fn say(n: usize) -> isize { return write(1, alloc(n), n) }

    pub fn hi() -> isize { return say(2) }
}

fn main() {
    println(io::hi())
}`})
	requireNoErrors(t, bag)

	say := fnByMangledPath(prog, "io::say")
	alloc := fnByMangledPath(prog, "io::alloc")
	if say == nil || alloc == nil {
		t.Fatalf("expected `io::say` and `io::alloc` to be registered; have say=%v alloc=%v",
			say != nil, alloc != nil)
	}
	calls := bodyCallsOf(t, say)
	if len(calls) != 2 {
		t.Fatalf("`io::say` body has %d calls, want 2 (write and alloc)", len(calls))
	}
	for i, want := range []string{"write", alloc.LLVMName} {
		if got := llvmName(calls[i]); got != want {
			t.Errorf("call %d in `io::say` resolved to %q, want %q", i, got, want)
		}
	}
	// The private extern declaration itself: a call to it keeps the unmangled C
	// symbol, and it stays marked extern so the emitter declares it rather than
	// defining it.
	inner := bodyCallsOf(t, alloc)
	if len(inner) != 1 {
		t.Fatalf("`io::alloc` body has %d calls, want 1 (malloc)", len(inner))
	}
	if got := llvmName(inner[0]); got != "malloc" {
		t.Errorf("`malloc(n)` resolved to %q, want the C symbol \"malloc\"", got)
	}
	if c := inner[0].Callee; c == nil || !c.IsExtern {
		t.Errorf("`malloc(n)` did not resolve to an extern declaration")
	}
}

// TestPrivateTopLevelFunctionIsNotVisibleFromAnotherModule is the other side of
// the rule: `pub` still governs cross-module access. A bare call to another
// module's private helper is `unknown function` (it is not in the program-wide
// short-name slot), and the qualified spelling names the real problem with
// E-USE-PRIVATE.
func TestPrivateTopLevelFunctionIsNotVisibleFromAnotherModule(t *testing.T) {
	bare := `mod m {
    fn helper(n: i32) -> i32 { return n + 1 }
}

fn main() {
    println(helper(1))
}`
	_, bag := analyzeModFiles(t, []string{""}, []string{bare})
	requireErrorCode(t, bag, diagnostics.ECall114)
	requireErrorContaining(t, bag, "unknown function helper")

	qualified := `mod m {
    fn helper(n: i32) -> i32 { return n + 1 }
}

fn main() {
    println(m::helper(1))
}`
	_, bag = analyzeModFiles(t, []string{""}, []string{qualified})
	requireErrorCode(t, bag, diagnostics.EUsePrivate)
	requireErrorContaining(t, bag, "function m::helper is private")

	// The same rule for an extern declaration: it is a module item, so its
	// visibility is checked the same way.
	externQualified := `mod io {
    extern "C" fn write(fd: i32, buf: *u8, n: usize) -> isize;
}

fn main() {
    println(io::write(1, 0 as *u8, 0))
}`
	_, bag = analyzeModFiles(t, []string{""}, []string{externQualified})
	requireErrorCode(t, bag, diagnostics.EUsePrivate)
	requireErrorContaining(t, bag, "function io::write is private")
}

// TestPrivateHelpersDoNotShadowEachOtherAcrossModules pins the reason the fix
// consults each module's own list instead of registering short names globally:
// two modules may each declare a private `helper`, and each module's own call must
// reach its own declaration. A global short-name slot can hold only one of them.
func TestPrivateHelpersDoNotShadowEachOtherAcrossModules(t *testing.T) {
	prog, bag := analyzeModFiles(t,
		[]string{""},
		[]string{`mod a {
    fn helper() -> i32 { return 1 }
    pub fn get() -> i32 { return helper() }
}

mod b {
    fn helper() -> i32 { return 2 }
    pub fn get() -> i32 { return helper() }
}

fn main() {
    println(a::get() + b::get())
}`})
	requireNoErrors(t, bag)

	for _, mod := range []string{"a", "b"} {
		helper := fnByMangledPath(prog, mod+"::helper")
		get := fnByMangledPath(prog, mod+"::get")
		if helper == nil || get == nil {
			t.Fatalf("expected `%s::helper` and `%s::get` to be registered", mod, mod)
		}
		calls := bodyCallsOf(t, get)
		if len(calls) != 1 {
			t.Fatalf("`%s::get` body has %d calls, want 1", mod, len(calls))
		}
		if got := llvmName(calls[0]); got != helper.LLVMName {
			t.Fatalf("`helper()` in module %s resolved to %s, want %s (its own private helper)",
				mod, got, helper.LLVMName)
		}
	}
}

// TestPrivateHelperIsUsableAsAFunctionValue covers the same rule in value
// position: `let f: fn(i32) -> i32 = helper` must name the module's own private
// helper, exactly as the equivalent call `helper(1)` does. A name in value
// position and the same name in call position cannot mean two different things.
func TestPrivateHelperIsUsableAsAFunctionValue(t *testing.T) {
	prog, bag := analyzeModFiles(t,
		[]string{""},
		[]string{`mod m {
    fn helper(n: i32) -> i32 { return n + 1 }

    pub fn via_value() -> i32 {
        let f: fn(i32) -> i32 = helper
        return f(41)
    }
}

fn main() {
    println(m::via_value())
}`})
	requireNoErrors(t, bag)
	if fnByMangledPath(prog, "m::helper") == nil {
		t.Fatalf("`m::helper` was not registered")
	}
}
