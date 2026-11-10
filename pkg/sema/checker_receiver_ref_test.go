package sema

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// The receiver argument a method call passes must match the receiver kind the
// method *declares*, pinned at the HIR level.
//
// PRD p1-08 section 16 says a call site must agree with the declaration. It did
// not: the emitter always passed the receiver by value, while a callee declared
// `fn get(&self)` - whose signature is built from the declared receiver type -
// expected a pointer. llc accepted the type-mismatched call, so `./kova check`
// reported OK and the built binary dereferenced a field value as an address
// (SIGSEGV, exit 139). These tests pin the contract that fixes it: an
// auto-reference for `&self` / `&mut self`, the plain value for `self`.
func TestReceiverArgForMatchesDeclaredReceiverKind(t *testing.T) {
	c := &checker{}
	owner := &Type{Kind: TypeStruct, Name: "S"}
	local := &LocalVar{Name: "s", Type: owner}
	recv := &VarExpr{Var: local}

	t.Run("by value", func(t *testing.T) {
		declared := &LocalVar{Name: "self", Type: owner}
		got := c.receiverArgFor(recv, declared)
		if got != Expr(recv) {
			t.Fatalf("a `self` receiver must be passed as written, got %T", got)
		}
	})

	t.Run("shared reference", func(t *testing.T) {
		declared := &LocalVar{Name: "self", Type: &Type{Kind: TypeRef, Elem: owner, Size: 8, Align: 8}}
		got := c.receiverArgFor(recv, declared)
		ref, ok := got.(*RefExpr)
		if !ok {
			t.Fatalf("a `&self` receiver must be passed by reference, got %T", got)
		}
		if !ref.IsAutoRef {
			t.Error("the inserted reference must be marked IsAutoRef, so a later pass can tell it from one the user wrote")
		}
		if ref.IsMut {
			t.Error("a `&self` receiver must not take a mutable reference")
		}
		if ref.Inner != Expr(recv) {
			t.Error("the reference must wrap the receiver itself, not a copy of it")
		}
		if ref.Ty == nil || ref.Ty.Kind != TypeRef || ref.Ty.Elem != owner {
			t.Fatalf("reference type = %v, want &S", ref.Ty)
		}
	})

	t.Run("mutable reference", func(t *testing.T) {
		declared := &LocalVar{Name: "self", Type: &Type{Kind: TypeRef, Elem: owner, Size: 8, Align: 8, IsMut: true}}
		got := c.receiverArgFor(recv, declared)
		ref, ok := got.(*RefExpr)
		if !ok {
			t.Fatalf("a `&mut self` receiver must be passed by reference, got %T", got)
		}
		if !ref.IsMut || !ref.Ty.IsMut {
			t.Error("a `&mut self` receiver must take a mutable reference")
		}
		if !ref.IsAutoRef {
			t.Error("the inserted reference must be marked IsAutoRef")
		}
	})

	t.Run("already a reference", func(t *testing.T) {
		// Lookup dereferences a reference receiver first, so a `&S` receiver for
		// a by-value method is passed as the loaded value.
		refTy := &Type{Kind: TypeRef, Elem: owner, Size: 8, Align: 8}
		deref := &DerefExpr{Inner: &VarExpr{Var: &LocalVar{Name: "r", Type: refTy}}, Ty: owner}
		got := c.receiverArgFor(deref, &LocalVar{Name: "self", Type: owner})
		if got != Expr(deref) {
			t.Fatalf("a receiver that already denotes the owner value must be passed as written, got %T", got)
		}
	})
}

// TestRefReceiverMethodLookup pins both halves of the PRD section 7 spelling:
// the receiver is dereferenced for lookup (so `&S` and `&dyn Shape` find their
// method) and the diagnostic still names the type the program wrote.
func TestRefReceiverMethodLookup(t *testing.T) {
	t.Run("through a reference", func(t *testing.T) {
		bag := checkCtorSrc(t, `struct S { v: i32 }

impl S {
    fn get(&self) -> i32 { return self.v }
}

fn main() {
    let s = S { v: 3 }
    let r = &s
    println(r.get())
}
`)
		if bag.HasErrors() {
			t.Fatalf("expected a `&S` receiver to find `S::get`, got: %v", bag.All())
		}
	})

	t.Run("through a dyn reference, the PRD's own example", func(t *testing.T) {
		bag := checkCtorSrc(t, `trait Shape {
    fn area(self) -> i32;
}

struct Circle { r: i32 }

impl Shape for Circle {
    fn area(self) -> i32 { return self.r * self.r }
}

fn print_area(s: &dyn Shape) {
    println(s.area())
}

fn main() {
    let shape: dyn Shape = Circle { r: 3 }
    print_area(&shape)
}
`)
		if bag.HasErrors() {
			t.Fatalf("expected a `&dyn Shape` receiver to dispatch, got: %v", bag.All())
		}
	})

	t.Run("through two references", func(t *testing.T) {
		// lookup follows every reference level, like the explicit `(**r).get()`
		// spelling - it is not a one-shot unwrap. Pinned because the negative
		// fixture's prose used to claim a single level.
		bag := checkCtorSrc(t, `struct S { v: i32 }

impl S {
    fn get(&self) -> i32 { return self.v }
}

fn main() {
    let s = S { v: 3 }
    let r = &s
    let rr = &r
    println(rr.get())
}
`)
		if bag.HasErrors() {
			t.Fatalf("expected a `&&S` receiver to find `S::get`, got: %v", bag.All())
		}
	})

	t.Run("unknown method names the written type", func(t *testing.T) {
		bag := checkCtorSrc(t, `struct S { v: i32 }

impl S {
    fn get(&self) -> i32 { return self.v }
}

fn main() {
    let s = S { v: 3 }
    let r = &s
    println(r.missing())
}
`)
		d, ok := findDiagnostic(bag, diagnostics.SeverityError, "unknown method missing")
		if !ok {
			t.Fatalf("expected an unknown-method error, got: %v", bag.All())
		}
		if d.Code != diagnostics.ECall116 {
			t.Errorf("diagnostic code = %s, want %s", d.Code, diagnostics.ECall116)
		}
		// The lookup dereferenced the receiver, but the message must describe the
		// program: `&...S`, not `...S`.
		if !strings.HasPrefix(strings.TrimSpace(strings.TrimPrefix(d.Message, "unknown method missing on type")), "&") {
			t.Errorf("message %q must name the reference type the program wrote", d.Message)
		}
	})
}
