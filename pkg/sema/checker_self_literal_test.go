package sema

import (
	"strings"
	"testing"
)

// Tests for `Self { field: value }`, the struct-literal spelling of an impl's
// owner type. The parser accepts the spelling everywhere (it cannot know
// whether an owner exists) and emits the literal path "Self"; the checker
// resolves that path to the current owner - the monomorphised owner while a
// generic method's body is checked, else the enclosing function's impl owner -
// and reports a clear diagnostic when there is no owner at all.

// TestSelfStructLiteralResolvesToOwner checks that the literal path "Self"
// resolves to the impl's owner: without the resolution the literal would be
// reported as `unknown type Self`.
func TestSelfStructLiteralResolvesToOwner(t *testing.T) {
	src := `struct P { x: i32 }

impl P {
    fn bump(self) -> Self {
        return Self { x: self.x + 1 };
    }
}

fn main() {
    let p = P { x: 1 };
    println(p.bump().x);
}
`
	_, bag := analyze(t, src)
	requireNoErrors(t, bag)
}

// TestSelfStructLiteralGenericOwner checks the monomorphised-owner path: the
// literal must monomorphise like the explicit `Wrapper[T] { .. }` spelling,
// i.e. the field value must be accepted and no `unknown type Self` reported.
func TestSelfStructLiteralGenericOwner(t *testing.T) {
	src := `struct Wrapper[T] { v: T }

impl[T] Wrapper[T] {
    fn dup(self) -> Self {
        return Self { v: self.v };
    }
}

fn main() {
    let w: Wrapper[i32] = Wrapper { v: 5 };
    println(w.dup().v);
    let ws: Wrapper[str] = Wrapper { v: "hi" };
    println(ws.dup().v);
}
`
	_, bag := analyze(t, src)
	requireNoErrors(t, bag)
}

// TestSelfStructLiteralOutsideImplIsDiagnosed is the negative case: outside an
// impl there is no owner, so the literal is rejected with one clear diagnostic
// naming the restriction rather than the misleading `unknown type Self`.
func TestSelfStructLiteralOutsideImplIsDiagnosed(t *testing.T) {
	src := `struct P { x: i32 }

fn main() {
    let p = Self { x: 1 };
    println(0);
}
`
	_, bag := analyze(t, src)
	errs := bag.Errors()
	if len(errs) != 1 {
		t.Fatalf("expected exactly one error, got %d: %v", len(errs), bag.All())
	}
	if want := "`Self { .. }` is only valid inside an impl block"; !strings.Contains(errs[0].Message, want) {
		t.Fatalf("error = %q, want it to contain %q", errs[0].Message, want)
	}
}

// TestSelfStructLiteralFieldTypeIsChecked checks that the resolved owner's
// fields are really used: a field that does not exist is reported against the
// owner type, which proves the literal was resolved to `P` and not accepted as
// an opaque `Self`.
func TestSelfStructLiteralFieldTypeIsChecked(t *testing.T) {
	src := `struct P { x: i32 }

impl P {
    fn bump(self) -> Self {
        return Self { nope: 1 };
    }
}

fn main() {
    let p = P { x: 1 };
    println(p.bump().x);
}
`
	_, bag := analyze(t, src)
	errs := bag.Errors()
	if len(errs) != 1 {
		t.Fatalf("expected exactly one error, got %d: %v", len(errs), bag.All())
	}
	if want := "no field nope on P"; !strings.Contains(errs[0].Message, want) {
		t.Fatalf("error = %q, want it to contain %q", errs[0].Message, want)
	}
}
