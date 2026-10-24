package sema

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Tests for the duplicate/conflicting trait-impl check in resolver.resolveImpl.
//
// A trait may be implemented for a given type at most once. Two blocks such as
//
//	impl Drawable for Circle { fn draw(self) -> i32 { return 1; } }
//	impl Drawable for Circle { fn draw(self) -> i32 { return 2; } }
//
// used to both be registered: the second silently overwrote the first's methods
// in Symbols.Functions, and codegen then emitted a duplicate definition of the
// mangled method symbol, so the user saw
// "llc: invalid redefinition of function 'kova___Circle_draw$vtwrap'" instead
// of a diagnostic. The conflict is now reported at the duplicate declaration,
// naming the trait and the implementing type.
//
// A trait impl and an inherent impl are keyed on the trait reference, and the
// trait's type arguments are part of the key, so legitimately distinct impls of
// one trait for one owner (`impl From<IoErr> for AppErr` alongside
// `impl From<ParseErr> for AppErr`) stay accepted.

// hasMessage reports whether any diagnostic (of any severity) contains want.
func hasMessage(bag *diagnostics.Bag, want string) bool {
	for _, d := range bag.All() {
		if strings.Contains(d.Message, want) {
			return true
		}
	}
	return false
}

// TestDuplicateTraitImplAccepted covers the impls that are legitimately
// distinct and must keep type-checking.
func TestDuplicateTraitImplAccepted(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			"different trait arguments for one owner",
			`struct A { x: i32 }
struct B { x: i32 }
struct E { x: i32 }
trait Conv[T] { fn conv(v: T) -> Self; }
impl Conv<A> for E { fn conv(v: A) -> Self { return E { x: v.x + 1 }; } }
impl Conv<B> for E { fn conv(v: B) -> Self { return E { x: v.x + 2 }; } }
fn main() { let e = E::conv(A { x: 1 }); println(e.x); }`,
		},
		{
			"one trait for two different owners",
			`trait Drawable { fn draw(self) -> i32; }
struct Circle { r: i32 }
struct Square { s: i32 }
impl Drawable for Circle { fn draw(self) -> i32 { return self.r; } }
impl Drawable for Square { fn draw(self) -> i32 { return self.s; } }
fn main() { let c = Circle { r: 1 }; println(c.draw()); }`,
		},
		{
			"two different traits for one owner",
			`trait A { fn a(self) -> i32; }
trait B { fn b(self) -> i32; }
struct S { x: i32 }
impl A for S { fn a(self) -> i32 { return self.x; } }
impl B for S { fn b(self) -> i32 { return self.x + 1; } }
fn main() { let s = S { x: 1 }; println(s.b()); }`,
		},
		{
			"several inherent impl blocks for one type",
			`struct Circle { r: i32 }
impl Circle { fn new(r: i32) -> Self { return Circle { r: r }; } }
impl Circle { fn area(self) -> i32 { return self.r * self.r; } }
fn main() { let c = Circle::new(3); println(c.area()); }`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bag := checkCtorSrc(t, c.src)
			if bag.HasErrors() {
				t.Fatalf("must type-check, got: %v", bag.All())
			}
		})
	}
}

// TestDuplicateTraitImplRejected covers the conflicts that must be rejected at
// their declaration, with a message naming both the trait and the owner type
// and a note pointing at the first implementation.
func TestDuplicateTraitImplRejected(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			"duplicate non-From trait impl",
			`trait Drawable { fn draw(self) -> i32; }
struct Circle { r: i32 }
impl Drawable for Circle { fn draw(self) -> i32 { return 1; } }
impl Drawable for Circle { fn draw(self) -> i32 { return 2; } }
fn main() { let c = Circle { r: 1 }; println(c.draw()); }`,
			"conflicting implementations of trait `Drawable` for type `Circle`",
		},
		{
			"duplicate From impl",
			`struct AppErr { code: i32 }
struct IoErr { code: i32 }
trait From[T] { fn from(v: T) -> Self; }
impl From<IoErr> for AppErr { fn from(v: IoErr) -> Self { return AppErr { code: v.code }; } }
impl From<IoErr> for AppErr { fn from(v: IoErr) -> Self { return AppErr { code: v.code * 2 }; } }
fn main() { println("x"); }`,
			"conflicting implementations of trait `From<IoErr>` for type `AppErr`",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bag := checkCtorSrc(t, c.src)
			if !bag.HasErrors() {
				t.Fatalf("expected an error containing %q, got none", c.want)
			}
			if !hasMessage(bag, c.want) {
				t.Fatalf("expected an error containing %q, got: %v", c.want, bag.All())
			}
			if !hasMessage(bag, "first implementation of trait") {
				t.Fatalf("expected a note pointing at the first implementation, got: %v", bag.All())
			}
		})
	}
}

// TestTripleDuplicateTraitImplReportsEachConflict checks that every duplicate
// after the first is reported, not just the second.
func TestTripleDuplicateTraitImplReportsEachConflict(t *testing.T) {
	const src = `trait Drawable { fn draw(self) -> i32; }
struct Circle { r: i32 }
impl Drawable for Circle { fn draw(self) -> i32 { return 1; } }
impl Drawable for Circle { fn draw(self) -> i32 { return 2; } }
impl Drawable for Circle { fn draw(self) -> i32 { return 3; } }
fn main() { let c = Circle { r: 1 }; println(c.draw()); }`
	bag := checkCtorSrc(t, src)
	n := 0
	for _, d := range bag.Errors() {
		if strings.Contains(d.Message, "conflicting implementations of trait `Drawable` for type `Circle`") {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("expected 2 conflicting-implementation errors (one per duplicate), got %d: %v", n, bag.All())
	}
}
