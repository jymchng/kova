package sema

import (
	"strings"
	"testing"
)

// Tests for a closure's own return type: a `return` inside a closure body is
// checked against the *closure's* return type (not the enclosing function's),
// and an unannotated block-bodied closure infers its return type from its
// returned expressions.
//
// Two pre-existing symptoms are pinned here:
//
//  1. the checker read the enclosing function's return type while lowering a
//     `return` inside a closure body, so
//     `fn main() { let f = |n: i32| -> i32 { return n } }` was rejected with
//     "cannot return i32 from a function declared to return ()" even though the
//     closure is annotated `-> i32` - the annotation was ignored, and the
//     identical closure inside `fn main() -> i32` was accepted only because the
//     enclosing return type happened to be i32;
//  2. a block-bodied closure with no `-> T` annotation whose body is only a
//     `return` was typed unit (`void (i32)*`), so codegen emitted `ret void`
//     and the call yielded garbage.
//
// See checker.closureReturn / closureReturnCtx and checkClosureReturnValue in
// checker_exprs.go.

// closureFunctions returns the generated HIR functions for the closures
// registered in prog, keyed by their generated name.
func closureFunctions(t *testing.T, prog *Program) map[string]*Function {
	t.Helper()
	out := make(map[string]*Function)
	for name, fn := range prog.Symbols.Functions {
		if strings.HasPrefix(name, "__kova_closure_") && fn != nil {
			out[name] = fn
		}
	}
	return out
}

// TestClosureReturnTypeIsTheClosureOwn pins that a closure's return type is
// installed as the expected type while its body is checked, so a `return`
// inside the body is checked against `-> T` and the closure is typed by its own
// annotation - not by the enclosing function.
//
// Every case is a unit-returning `main`, where the enclosing return type is `()`
// and can only disagree with the closure: before the fix the annotated spellings
// were all rejected with "cannot return i32 from a function declared to return
// ()".
func TestClosureReturnTypeIsTheClosureOwn(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			"annotated single-param closure inside a unit-returning main",
			"fn main() { let f = |n: i32| -> i32 { return n }; println(f(7)) }",
		},
		{
			"annotated zero-param closure inside a unit-returning main",
			"fn main() { let f = || -> i32 { return 5 }; println(f()) }",
		},
		{
			"annotated closure with both if/else branches returning",
			"fn main() { let f = |n: i32| -> i32 { if n > 100 { return 1 } else { return 2 } }; println(f(5)) }",
		},
		{
			"annotated closure nested in another closure",
			"fn main() { let f = |n: i32| -> i32 { let g = |k: i32| -> i32 { return k + 1 }; return g(n) * 2 }; println(f(20)) }",
		},
		{
			"annotated closure passed to a fn-typed parameter",
			"fn apply(g: fn(i32) -> i32, v: i32) -> i32 { return g(v) }\n" +
				"fn main() { let f = |n: i32| -> i32 { return n * 2 }; println(apply(f, 21)) }",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			prog, bag := analyze(t, c.src)
			requireNoErrors(t, bag)
			fns := closureFunctions(t, prog)
			if len(fns) == 0 {
				t.Fatalf("no closure function was registered")
			}
			for name, fn := range fns {
				if fn.RetType == nil || fn.RetType.Kind != TypeI32 {
					t.Errorf("%s: RetType = %v, want i32 (the closure's own annotation)", name, fn.RetType)
				}
				if fn.InternalRet == nil || fn.InternalRet.Kind != TypeI32 {
					t.Errorf("%s: InternalRet = %v, want i32", name, fn.InternalRet)
				}
			}
		})
	}
}

// TestUnannotatedClosureInfersItsReturnTypeFromReturn pins the inference half:
// a block-bodied closure with no `-> T` annotation whose value comes from
// `return` statements is typed by those returned expressions, so the closure is
// `fn(i32) -> i32` (and not `fn(i32) -> ()`).
//
// Before the fix the block's own unit type was used, codegen emitted
// `define void @__kova_closure_1(i32)` with `ret void`, and the call produced
// garbage (`println(g(3))` printed an empty line; returning `g(3)` gave a wrong
// exit status).
func TestUnannotatedClosureInfersItsReturnTypeFromReturn(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			"return-only block body",
			"fn main() -> i32 { let g = |x: i32| { return x }; return g(3) }",
		},
		{
			"if/else whose branches both return",
			"fn main() -> i32 { let p = |c: bool| { if c { return 10 } else { return 20 } }; return p(true) }",
		},
		{
			"zero-parameter return-only body",
			"fn main() -> i32 { let z = || { return 5 }; return z() }",
		},
		{
			"return-only body passed to a fn-typed parameter",
			"fn apply(g: fn(i32) -> i32, v: i32) -> i32 { return g(v) }\n" +
				"fn main() -> i32 { let g = |x: i32| { return x }; return apply(g, 21) }",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			prog, bag := analyze(t, c.src)
			requireNoErrors(t, bag)
			fns := closureFunctions(t, prog)
			if len(fns) == 0 {
				t.Fatalf("no closure function was registered")
			}
			for name, fn := range fns {
				if fn.RetType == nil || fn.RetType.Kind != TypeI32 {
					t.Errorf("%s: RetType = %v, want i32 (inferred from the returned expression)", name, fn.RetType)
				}
			}
		})
	}
}

// TestClosureReturnMismatchIsReported pins the diagnostics: a returned value the
// closure cannot accept is reported against the closure, with the same rules the
// annotated and the inferred spellings share. An unannotated closure whose two
// returned values disagree is now reported too (before, the unit-typed block hid
// the disagreement entirely).
func TestClosureReturnMismatchIsReported(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			"annotated closure returns a &str where i32 was declared",
			"fn main() { let f = |n: i32| -> i32 { return \"x\" }; println(f(1)) }",
			"cannot return &str from a closure declared to return i32",
		},
		{
			"annotated closure returns an integer literal that does not fit",
			"fn main() { let f = |n: i32| -> u8 { return 300 }; println(f(1)) }",
			"integer literal 300 does not fit in u8",
		},
		{
			"unannotated closure returns two values that disagree",
			"fn main() { let p = |c: bool| { if c { return 1 } else { return \"x\" } }; println(p(true)) }",
			"cannot return &str from a closure declared to return i32",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, bag := analyze(t, c.src)
			requireErrorContaining(t, bag, c.want)
		})
	}
}
