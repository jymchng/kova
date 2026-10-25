package sema

import (
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Generic bounds and where clauses (PRD p3-01).
//
// One constraint has two spellings: on the parameter (`fn f[T: Named]`) and
// after the signature (`fn f[T](..) where T: Named`). Section 8 says they are
// equivalent, and the implementation makes that literally true by flattening
// both into one list of traitBound (checker_bounds.go) checked by one function at
// one place - monomorphization, where a type parameter finally has a type
// argument.
//
// Before p3-01 neither spelling was read by any pass. These tests pin the three
// things that follow from the equivalence:
//
//   - the two spellings produce the same normalised list, so a bound cannot be
//     enforced in one spelling and ignored in the other;
//   - the two spellings produce the same *diagnostic* when the argument does not
//     satisfy the bound, which is the observable half of the same claim;
//   - a bound that is satisfied - by an impl in the same module or another, by a
//     generic impl, by a supertrait, or by a bound the caller restates while
//     forwarding its own parameter - is accepted, so the check cannot pass by
//     rejecting everything.
//
// The parser half is pkg/parser/parser_where_clause_test.go, the executable half
// is tests/integration/test_where_clause.kova (both spellings, a list, an impl, a
// forwarded bound) and tests/acceptance/ergonomics_where_clauses.kova.

const whereNamedTraits = `
trait Named {
    fn name(self) -> i32;
}
`

// TestBoundsFromBothSpellingsNormaliseTheSame checks that the inline and the
// where spelling of one constraint produce the same (parameter, trait) pair.
// This is the mechanical form of section 8's "equivalent": the checker has one
// list, and both spellings feed it.
func TestBoundsFromBothSpellingsNormaliseTheSame(t *testing.T) {
	inlineProg, inlineBag := analyze(t, whereNamedTraits+`
fn describe[T: Named](x: T) -> i32 { return x.name() }
fn main() { println(1) }
`)
	requireNoErrors(t, inlineBag)
	whereProg, whereBag := analyze(t, whereNamedTraits+`
fn describe[T](x: T) -> i32 where T: Named { return x.name() }
fn main() { println(1) }
`)
	requireNoErrors(t, whereBag)

	pairs := func(prog *Program) [][2]string {
		fn := findFunction(t, prog, "describe")
		if fn == nil {
			t.Fatal("describe not found")
		}
		c := newChecker(prog)
		var out [][2]string
		for _, b := range c.collectTraitBounds(fn.GenericParams, fn.Decl.WhereClauses) {
			name := ""
			if b.Trait != nil {
				name = b.Trait.Name
			}
			out = append(out, [2]string{b.Param, name})
		}
		return out
	}

	fromInline := pairs(inlineProg)
	fromWhere := pairs(whereProg)
	if len(fromInline) != 1 || len(fromWhere) != 1 {
		t.Fatalf("inline bounds = %v, where bounds = %v, want one each", fromInline, fromWhere)
	}
	if fromInline[0] != fromWhere[0] {
		t.Fatalf("inline bound %v != where bound %v: the two spellings disagree", fromInline[0], fromWhere[0])
	}
	if fromInline[0] != [2]string{"T", "Named"} {
		t.Fatalf("normalised bound = %v, want [T Named]", fromInline[0])
	}
}

// TestWhereBoundOnAListKeepsEveryPredicate checks that a two-predicate list
// normalises to two bounds. Reading only the first would accept a call whose
// argument implements the first trait and not the second.
func TestWhereBoundOnAListKeepsEveryPredicate(t *testing.T) {
	prog, bag := analyze(t, `
trait Named { fn name(self) -> i32; }
trait Tagged { fn tag(self) -> i32; }
fn both[T](x: T) -> i32 where T: Named, T: Tagged { return x.name() + x.tag() }
fn main() { println(1) }
`)
	requireNoErrors(t, bag)
	fn := findFunction(t, prog, "both")
	if fn == nil {
		t.Fatal("both not found")
	}
	c := newChecker(prog)
	bounds := c.collectTraitBounds(fn.GenericParams, fn.Decl.WhereClauses)
	if len(bounds) != 2 {
		t.Fatalf("normalised %d bounds, want 2: %+v", len(bounds), bounds)
	}
}

// TestWhereBoundUnsatisfiedIsReported is the acceptance criterion "unsatisfied
// bounds are reported clearly".
func TestWhereBoundUnsatisfiedIsReported(t *testing.T) {
	_, bag := analyze(t, whereNamedTraits+`
fn describe[T](x: T) -> i32 where T: Named { return 1 }
fn main() {
    let n = 5
    println(describe(n))
}
`)
	if !hasCode(bag, diagnostics.EWhereBound) {
		t.Fatalf("expected %s, got %v", diagnostics.EWhereBound, bag.All())
	}
}

// TestInlineBoundUnsatisfiedIsTheSameDiagnostic pins the equivalence from the
// other side: the inline spelling must produce the same code for the same call.
// A pass that read only where clauses would leave this shape silent.
func TestInlineBoundUnsatisfiedIsTheSameDiagnostic(t *testing.T) {
	_, bag := analyze(t, whereNamedTraits+`
fn describe[T: Named](x: T) -> i32 { return 1 }
fn main() {
    let n = 5
    println(describe(n))
}
`)
	if !hasCode(bag, diagnostics.EWhereBound) {
		t.Fatalf("expected %s, got %v", diagnostics.EWhereBound, bag.All())
	}
}

// TestSatisfiedBoundIsAccepted is the counterweight: a struct that implements
// the trait satisfies the bound, in either spelling.
func TestSatisfiedBoundIsAccepted(t *testing.T) {
	_, bag := analyze(t, whereNamedTraits+`
struct Thing { v: i32 }
impl Named for Thing {
    fn name(self) -> i32 { return self.v }
}
fn where_form[T](x: T) -> i32 where T: Named { return x.name() }
fn inline_form[T: Named](x: T) -> i32 { return x.name() }
fn main() {
    let t = Thing { v: 3 }
    println(where_form(t) + inline_form(t))
}
`)
	requireNoErrors(t, bag)
}

// TestSupertraitBoundImplicationIsAccepted: a `Sub : Super` bound satisfies a
// `Super` bound, which is what makes forwarding to a function with the weaker
// bound legal without restating it.
func TestSupertraitBoundImplicationIsAccepted(t *testing.T) {
	_, bag := analyze(t, `
trait Super { fn supers(self) -> i32; }
trait Sub : Super { fn subs(self) -> i32; }
struct Thing { v: i32 }
impl Super for Thing { fn supers(self) -> i32 { return self.v } }
impl Sub for Thing { fn subs(self) -> i32 { return self.v + 1 } }
fn needs_super[T](x: T) -> i32 where T: Super { return x.supers() }
fn needs_sub[T](x: T) -> i32 where T: Sub { return needs_super(x) }
fn main() {
    let t = Thing { v: 1 }
    println(needs_sub(t))
}
`)
	requireNoErrors(t, bag)
}

// TestGenericImplWhereBoundIsChecked: the bound on an impl block is checked when
// the impl is instantiated, so `Box[i32]` cannot be Named merely because *some*
// Box is.
func TestGenericImplWhereBoundIsChecked(t *testing.T) {
	_, badBag := analyze(t, whereNamedTraits+`
struct Box[T] { v: T }
impl[T] Named for Box[T] where T: Named {
    fn name(self) -> i32 { return self.v.name() }
}
fn main() {
    let b = Box { v: 3 }
    println(b.name())
}
`)
	if !hasCode(badBag, diagnostics.EWhereBound) {
		t.Fatalf("expected %s for Box[i32], got %v", diagnostics.EWhereBound, badBag.All())
	}

	_, goodBag := analyze(t, whereNamedTraits+`
struct Thing { v: i32 }
impl Named for Thing {
    fn name(self) -> i32 { return self.v }
}
struct Box[T] { v: T }
impl[T] Named for Box[T] where T: Named {
    fn name(self) -> i32 { return self.v.name() * 2 }
}
fn main() {
    let b = Box { v: Thing { v: 3 } }
    println(b.name())
}
`)
	requireNoErrors(t, goodBag)
}

// TestWhereNamesAnUnknownParameter covers E-WHERE-UNKNOWN for a predicate whose
// target is not a parameter of the declaration.
func TestWhereNamesAnUnknownParameter(t *testing.T) {
	_, bag := analyze(t, whereNamedTraits+`
fn f[T](x: T) -> i32 where U: Named { return 1 }
fn main() { println(f(1)) }
`)
	if !hasCode(bag, diagnostics.EWhereUnknown) {
		t.Fatalf("expected %s, got %v", diagnostics.EWhereUnknown, bag.All())
	}
}

// TestWhereBoundMustNameATrait covers the other half of E-WHERE-UNKNOWN: a bound
// that names a struct constrains nothing, so it cannot be accepted as a
// constraint that simply happens to hold.
func TestWhereBoundMustNameATrait(t *testing.T) {
	_, bag := analyze(t, `
struct Thing { v: i32 }
fn f[T](x: T) -> i32 where T: Thing { return 1 }
fn main() { println(f(Thing { v: 1 })) }
`)
	if !hasCode(bag, diagnostics.EWhereUnknown) {
		t.Fatalf("expected %s, got %v", diagnostics.EWhereUnknown, bag.All())
	}
}

// TestDuplicateWherePredicateIsReported covers E-WHERE-DUP.
func TestDuplicateWherePredicateIsReported(t *testing.T) {
	_, bag := analyze(t, whereNamedTraits+`
fn f[T](x: T) -> i32 where T: Named, T: Named { return 1 }
fn main() { println(f(1)) }
`)
	if !hasCode(bag, diagnostics.EWhereDup) {
		t.Fatalf("expected %s, got %v", diagnostics.EWhereDup, bag.All())
	}
}

// TestOneUnsatisfiedPredicateOfAListIsEnough pins that the *second* predicate of
// a list is enforced: an implementation that read only the first would accept
// this call.
func TestOneUnsatisfiedPredicateOfAListIsEnough(t *testing.T) {
	_, bag := analyze(t, `
trait Named { fn name(self) -> i32; }
trait Tagged { fn tag(self) -> i32; }
struct Thing { v: i32 }
impl Named for Thing { fn name(self) -> i32 { return self.v } }
fn both[T](x: T) -> i32 where T: Named, T: Tagged { return x.name() }
fn main() {
    let t = Thing { v: 1 }
    println(both(t))
}
`)
	if !hasCode(bag, diagnostics.EWhereBound) {
		t.Fatalf("expected %s for the Tagged predicate, got %v", diagnostics.EWhereBound, bag.All())
	}
}

// TestTypeMeetsBoundMatchesAPrimitiveImplByName pins the fallback that makes a
// bound satisfiable by `impl Trait for i32`: a primitive type carries no
// NamedType back-reference, so the impl's owner is matched by name. The shape
// cannot be pinned end to end yet because `impl Trait for i32` crashes the
// checker before any bound is consulted (recorded as follow-up work), so the
// decision is pinned here rather than left untested.
func TestTypeMeetsBoundMatchesAPrimitiveImplByName(t *testing.T) {
	prog := &Program{Types: NewTypeTable(), Symbols: NewSymbolTable()}
	traitNT := &NamedType{Name: "Named", Path: "Named", Kind: NamedTrait}
	otherNT := &NamedType{Name: "Other", Path: "Other", Kind: NamedTrait}
	prog.Modules = []*Module{{
		Impls: []*Impl{{
			Trait: traitNT,
			Owner: &NamedType{Name: "i32", Path: "i32", Kind: NamedStruct},
		}},
	}}
	c := newChecker(prog)
	if !c.typeMeetsBound(prog.Types.I32, traitNT) {
		t.Error("i32 should satisfy the bound: an impl of the trait exists for it")
	}
	if c.typeMeetsBound(prog.Types.I32, otherNT) {
		t.Error("i32 must not satisfy a trait no impl names")
	}
}

// TestTypeMeetsBoundUsesImplIdentityForADeclaredType is the other half: a
// declared type is matched by NamedType identity, so an impl for a *different*
// struct with the same field layout cannot satisfy the bound.
func TestTypeMeetsBoundUsesImplIdentityForADeclaredType(t *testing.T) {
	prog := &Program{Types: NewTypeTable(), Symbols: NewSymbolTable()}
	traitNT := &NamedType{Name: "Named", Path: "Named", Kind: NamedTrait}
	thingNT := &NamedType{Name: "Thing", Path: "Thing", Kind: NamedStruct}
	otherNT := &NamedType{Name: "Other", Path: "Other", Kind: NamedStruct}
	prog.Modules = []*Module{{
		Impls: []*Impl{{Trait: traitNT, Owner: thingNT}},
	}}
	c := newChecker(prog)
	if !c.typeMeetsBound(&Type{Kind: TypeStruct, Named: thingNT, Name: "Thing"}, traitNT) {
		t.Error("Thing should satisfy the bound")
	}
	if c.typeMeetsBound(&Type{Kind: TypeStruct, Named: otherNT, Name: "Other"}, traitNT) {
		t.Error("Other must not satisfy a bound implemented for Thing")
	}
}
