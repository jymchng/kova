package sema

import (
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Tests for the rule an import *selects*: a name the module imported with
// `use` means the item that import names, even when some other module declares
// an item of the same short name that the nova-wide symbol slot happens to
// hold.
//
// This was wrong in the first cut of p2-01, and wrong silently. The read side
// of the import binding was consulted *after* the nova-wide slot
// (`c.prog.Symbols.Functions[name]`, `c.prog.Symbols.Types[name]`), so with
//
//	left.kova   pub fn value() -> i32 { return 1; }
//	right.kova  pub fn value() -> String { return "right"; }
//	main.kova   use nova::right::value;
//
// `value()` called *left's* function: a program that named one function and
// ran another. Constants were already right -- lookupConstName asks
// importedConst before Symbols.Consts -- which is what made the inconsistency
// visible instead of looking like the intended short-name rule.
//
// Every test below compiles a nova in which the two same-named items differ in
// a way only one of them can satisfy, so "the import won" is observable in the
// checker's own output rather than merely in the recorded binding.

const precedenceLeftSrc = `
pub fn value() -> i32 { return 1; }
pub struct Item { pub n: i32 }
pub const K: i32 = 1;
`

const precedenceRightSrc = `
pub fn value() -> String { return "right"; }
pub struct Item { pub m: i32 }
pub const K: bool = true;
`

// TestImportSelectsOverNovaWideFunction pins the value-position rule: the
// call returns the imported function's type. Left's `value` returns i32 and
// right's returns String, so `let s: String = value();` type-checks only when
// the import is what answered; with the nova-wide slot answering first it was
// `E-TYPE-008 cannot apply ... i32 and String`.
func TestImportSelectsOverNovaWideFunction(t *testing.T) {
	mainSrc := `
mod left;
mod right;
use nova::right::value;

fn main() {
    let s: String = value();
    println(s);
}
`
	bag, _ := analyzeUseProject(t, map[string]string{
		"main": mainSrc, "left": precedenceLeftSrc, "right": precedenceRightSrc,
	})
	if bag.HasErrors() {
		t.Fatalf("`use nova::right::value` must bind right's function, got: %v", bag.All())
	}
}

// TestImportSelectsOverNovaWideType is the same rule in type position: `Item`
// names right's struct, so the literal must use right's field `m`. With the
// nova-wide slot winning, `Item` was left's struct and this was `no field m`.
func TestImportSelectsOverNovaWideType(t *testing.T) {
	mainSrc := `
mod left;
mod right;
use nova::right::Item;

fn main() {
    let i: Item = Item { m: 1 };
    println(i.m);
}
`
	bag, _ := analyzeUseProject(t, map[string]string{
		"main": mainSrc, "left": precedenceLeftSrc, "right": precedenceRightSrc,
	})
	if bag.HasErrors() {
		t.Fatalf("`use nova::right::Item` must bind right's struct, got: %v", bag.All())
	}
}

// TestImportedTypeFieldOfOtherModuleIsRejected is the negative half: the type
// the import did *not* name is genuinely not bound, so left's field `n` is not
// a field of the `Item` this module imported. Without it, "the import won"
// could be satisfied by a checker that accepts either struct.
func TestImportedTypeFieldOfOtherModuleIsRejected(t *testing.T) {
	mainSrc := `
mod left;
mod right;
use nova::right::Item;

fn main() {
    let i: Item = Item { n: 1 };
    println(i.n);
}
`
	bag, _ := analyzeUseProject(t, map[string]string{
		"main": mainSrc, "left": precedenceLeftSrc, "right": precedenceRightSrc,
	})
	if !hasCode(bag, diagnostics.ECall095) {
		t.Fatalf("want E-CALL-095 (no field n on the imported Item), got: %v", codes(bag))
	}
}

// TestImportSelectsOverNovaWideConst pins the constant path, which was already
// right: `K` is imported from right and is a bool there, an i32 in left.
func TestImportSelectsOverNovaWideConst(t *testing.T) {
	mainSrc := `
mod left;
mod right;
use nova::right::K;

fn main() {
    let b: bool = K;
    if b { println("right"); }
}
`
	bag, _ := analyzeUseProject(t, map[string]string{
		"main": mainSrc, "left": precedenceLeftSrc, "right": precedenceRightSrc,
	})
	if bag.HasErrors() {
		t.Fatalf("`use nova::right::K` must bind right's constant, got: %v", bag.All())
	}
}

// TestNovaWideShortNameStillResolves is the other side of the rule, and the
// reason the import lookup may not simply replace the fallback: a name the
// module did *not* import keeps the nova-wide reach a `pub` item has always
// had, so an existing program that relies on it must still compile.
func TestNovaWideShortNameStillResolves(t *testing.T) {
	mainSrc := `
mod left;
mod right;

fn main() {
    let n: i32 = value();
    println(n);
}
`
	bag, _ := analyzeUseProject(t, map[string]string{
		"main": mainSrc, "left": precedenceLeftSrc, "right": precedenceRightSrc,
	})
	if bag.HasErrors() {
		t.Fatalf("an unimported `pub` item must stay reachable by its short name, got: %v", bag.All())
	}
}

// TestAliasedImportSelectsOverNovaWideName is the aliased spelling of the same
// rule: the alias is the module's own name for right's `value`, and left's
// `value` is not reachable under it.
func TestAliasedImportSelectsOverNovaWideName(t *testing.T) {
	mainSrc := `
mod left;
mod right;
use nova::right::value as pick;

fn main() {
    let s: String = pick();
    println(s);
}
`
	bag, _ := analyzeUseProject(t, map[string]string{
		"main": mainSrc, "left": precedenceLeftSrc, "right": precedenceRightSrc,
	})
	if bag.HasErrors() {
		t.Fatalf("the alias must name right's function, got: %v", bag.All())
	}
}
