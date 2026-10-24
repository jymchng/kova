// Tests for returning/storing a zero-sized (fieldless) struct.
//
// A fieldless struct is `{}` at the LLVM level - the same empty type `()`
// uses - and the emitter treats an empty type as `void` in a function
// *signature*. The expression value, however, still flowed through the IR, so
// a call to a function returning one produced no value token and the enclosing
// `store` was emitted as the invalid line
//
//	store {} , {}* %v.3
//
// which llc rejects with "expected value token": the program could not be
// built. The same line appears for `let x = f()` when `f` returns `()`,
// because the two types share the empty representation, and for an assignment,
// a struct field, an argument slot and an array element.
//
// The value now materialises as `undef` of the empty type (lowerExpr) and a
// trailing-expression body of such a function returns `void` rather than
// `ret void %sval.N` (emitFunction).
package llvm

import (
	"strings"
	"testing"
)

// invalidEmptyStore is the shape llc rejects: a `store` of the empty type with
// no value operand (`store {} , {}* %v.3`). It must not appear in any emitted
// module.
const invalidEmptyStore = "store {} , "

// TestZeroSizedReturnEmitsValidStore covers the free-function spelling from the
// goal: `fn make() -> Empty { return Empty { } }` called from `main`.
func TestZeroSizedReturnEmitsValidStore(t *testing.T) {
	ir, _ := compileToIR(t, `
struct Empty { }
fn make() -> Empty { return Empty { }; }
fn main() { let f = make(); println(1); }
`)
	if strings.Contains(ir, invalidEmptyStore) {
		t.Errorf("the empty-typed store has no value operand; llc rejects it with "+
			"\"expected value token\". IR:\n%s", ir)
	}
	if !strings.Contains(ir, "store {} undef, {}* %") {
		t.Errorf("expected the zero-sized call result to materialise as `undef`, got IR:\n%s", ir)
	}
	// The callee is `void` in the LLVM signature (an empty type has no ABI
	// value), so its result must not be handed back as a value.
	if !strings.Contains(ir, "define void @kova___make()") {
		t.Errorf("expected a void-signature callee, got IR:\n%s", ir)
	}
	if strings.Contains(ir, "ret void %") {
		t.Errorf("`ret void <value>` is not IR; IR:\n%s", ir)
	}
}

// TestZeroSizedTrailingReturnIsVoid pins the trailing-expression body, which
// used to emit `ret void %sval.2`.
func TestZeroSizedTrailingReturnIsVoid(t *testing.T) {
	ir, _ := compileToIR(t, `
struct Empty { }
fn make() -> Empty { Empty { } }
fn main() { let f = make(); println(1); }
`)
	if strings.Contains(ir, "ret void %") {
		t.Errorf("a trailing-expression body of a zero-sized function must `ret void`, got IR:\n%s", ir)
	}
	if strings.Contains(ir, invalidEmptyStore) {
		t.Errorf("invalid empty store in IR:\n%s", ir)
	}
}

// TestZeroSizedMethodReturnEmitsValidStore covers the method spellings: a
// receiver-taking method returning the owner and a static associated function.
func TestZeroSizedMethodReturnEmitsValidStore(t *testing.T) {
	ir, _ := compileToIR(t, `
struct Empty { }
impl Empty {
    fn make(self) -> Empty { return Empty { }; }
    fn make2() -> Empty { return Empty { }; }
}
fn main() {
    let e = Empty { };
    let a = e.make();
    let b = Empty::make2();
    println(1);
}
`)
	if strings.Contains(ir, invalidEmptyStore) {
		t.Errorf("invalid empty store in IR:\n%s", ir)
	}
	if n := strings.Count(ir, "store {} undef, {}* %"); n < 2 {
		t.Errorf("expected both method results to materialise as `undef` (got %d), IR:\n%s", n, ir)
	}
}

// TestUnitReturningCallInLetEmitsValidStore: `()` and a fieldless struct share
// the empty LLVM representation, so `let x = f()` for a unit-returning `f` hit
// exactly the same invalid store.
func TestUnitReturningCallInLetEmitsValidStore(t *testing.T) {
	ir, _ := compileToIR(t, `
fn f() { }
fn main() { let x = f(); println(1); }
`)
	if strings.Contains(ir, invalidEmptyStore) {
		t.Errorf("invalid empty store in IR:\n%s", ir)
	}
	if !strings.Contains(ir, "store {} undef, {}* %") {
		t.Errorf("expected the unit call result to materialise as `undef`, got IR:\n%s", ir)
	}
}

// TestZeroSizedAssignmentAndFieldEmitValidStore covers the other consumers of
// a zero-sized expression value: an assignment target and a struct field.
func TestZeroSizedAssignmentAndFieldEmitValidStore(t *testing.T) {
	ir, _ := compileToIR(t, `
struct Empty { }
struct Holder { e: Empty, n: i32 }
fn make() -> Empty { return Empty { }; }
fn main() {
    let mut m = Empty { };
    m = make();
    let h = Holder { e: make(), n: 5 };
    println(h.n);
}
`)
	if strings.Contains(ir, invalidEmptyStore) {
		t.Errorf("invalid empty store in IR:\n%s", ir)
	}
}
