package parser

import (
	"testing"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Associated types and projections (PRD p3-02).
//
// Section 7's grammar has three pieces the parser has to accept, and they are
// pinned here because a spelling that does not parse cannot be checked at all:
//
//	type Item                  a trait declares an associated type
//	type Item: Bound = Default the same, with a bound and a default
//	type Item = i32            an impl supplies the concrete type
//
// plus the two projection spellings in type position: `Self::Item` (the shape a
// trait's own signatures use) and the explicit `<T as Trait>::Item`. `T::Item`
// is deliberately parsed as an ordinary path - the parser cannot tell a type
// parameter from a module, and pkg/sema resolves it, because it is the only
// layer that knows which names are type parameters in scope.

// traitDeclOf returns the single trait declaration a source parses to.
func traitDeclOf(t *testing.T, src string) (*ast.TraitDecl, *ast.File, *diagnostics.Bag) {
	t.Helper()
	f, bag := parse(t, src)
	for _, item := range f.Items {
		if td, ok := item.(*ast.TraitDecl); ok {
			return td, f, bag
		}
	}
	t.Fatalf("no trait declaration among %d item(s)", len(f.Items))
	return nil, f, bag
}

// implDeclOf returns the single impl declaration a source parses to.
func implDeclOf(t *testing.T, src string) (*ast.ImplDecl, *ast.File, *diagnostics.Bag) {
	t.Helper()
	f, bag := parse(t, src)
	for _, item := range f.Items {
		if id, ok := item.(*ast.ImplDecl); ok {
			return id, f, bag
		}
	}
	t.Fatalf("no impl declaration among %d item(s)", len(f.Items))
	return nil, f, bag
}

// TestParseTraitAssocTypeDeclarations parses the three trait-side shapes and
// checks that each is recorded on the trait, not as a member method.
func TestParseTraitAssocTypeDeclarations(t *testing.T) {
	td, _, bag := traitDeclOf(t, `trait Iterator {
    type Item
    type Error: Clone
    type Code: Clone = i32
    fn next(&mut self) -> Option[Self::Item];
}`)
	requireNoErrors(t, bag)
	if len(td.AssocTypes) != 3 {
		t.Fatalf("expected 3 associated types, got %d", len(td.AssocTypes))
	}
	if td.AssocTypes[0].Name != "Item" || td.AssocTypes[0].Type != nil {
		t.Errorf("`type Item` = %+v, want name Item and no default", td.AssocTypes[0])
	}
	if len(td.AssocTypes[0].Bounds) != 0 {
		t.Errorf("`type Item` should have no bounds, got %d", len(td.AssocTypes[0].Bounds))
	}
	if got := td.AssocTypes[1].Name; got != "Error" {
		t.Errorf("second associated type = %q, want Error", got)
	}
	if len(td.AssocTypes[1].Bounds) != 1 || typeNameOf(td.AssocTypes[1].Bounds[0]) != "Clone" {
		t.Errorf("`type Error: Clone` bounds = %v, want [Clone]", td.AssocTypes[1].Bounds)
	}
	if td.AssocTypes[2].Type == nil {
		t.Errorf("`type Code: Clone = i32` lost its default")
	}
	// The associated types are not methods: the trait still declares exactly one.
	if len(td.Members) != 1 {
		t.Errorf("expected 1 trait member (the method), got %d", len(td.Members))
	}
	if _, ok := td.Members[0].Node.(*ast.FnDecl); !ok {
		t.Errorf("the single member is not the method declaration: %T", td.Members[0].Node)
	}
}

// TestParseImplAssocTypeBindings parses the impl side, where the `=` is what
// makes the member a binding rather than a declaration.
func TestParseImplAssocTypeBindings(t *testing.T) {
	id, _, bag := implDeclOf(t, `struct Range { cur: i32 }
impl Iterator for Range {
    type Item = i32
    type Error = String
    fn next(&mut self) -> Option[i32] { return None }
}`)
	requireNoErrors(t, bag)
	if len(id.AssocTypes) != 2 {
		t.Fatalf("expected 2 associated type bindings, got %d", len(id.AssocTypes))
	}
	for i, want := range []string{"Item", "Error"} {
		if id.AssocTypes[i].Name != want {
			t.Errorf("binding %d = %q, want %q", i, id.AssocTypes[i].Name, want)
		}
		if id.AssocTypes[i].Type == nil {
			t.Errorf("binding %q has no type", want)
		}
	}
	if len(id.Methods) != 1 {
		t.Errorf("expected 1 impl method, got %d", len(id.Methods))
	}
}

// TestParseSelfProjectionInReturnType is the shape every trait with an
// associated type writes: the projection appears in the declared return type, so
// the parser has to build a projection node rather than the fallback `Self`.
func TestParseSelfProjectionInReturnType(t *testing.T) {
	td, _, bag := traitDeclOf(t, `trait Iterator {
    type Item
    fn next(&mut self) -> Option[Self::Item];
}`)
	requireNoErrors(t, bag)
	fn, ok := td.Members[0].Node.(*ast.FnDecl)
	if !ok {
		t.Fatalf("member is not a function declaration: %T", td.Members[0].Node)
	}
	opt, ok := fn.RetType.(*ast.NamedType)
	if !ok || len(opt.Path) != 1 || opt.Path[0] != "Option" || len(opt.Args) != 1 {
		t.Fatalf("return type = %#v, want Option[<projection>]", fn.RetType)
	}
	proj, ok := opt.Args[0].(*ast.ProjectionType)
	if !ok {
		t.Fatalf("type argument = %T, want *ast.ProjectionType", opt.Args[0])
	}
	if proj.QualifierName != "Self" || proj.Name != "Item" {
		t.Errorf("projection = %+v, want Self::Item", proj)
	}
	if proj.Trait != "" {
		t.Errorf("`Self::Item` should not name a trait, got %q", proj.Trait)
	}
}

// TestParseExplicitProjection parses `<T as Iterator>::Item`, the spelling that
// removes the ambiguity a bare `T::Item` can have when two bounds declare the
// same associated type name.
func TestParseExplicitProjection(t *testing.T) {
	td, _, bag := traitDeclOf(t, `trait Collect {
    fn first[I: Iterator](it: I) -> <I as Iterator>::Item;
}`)
	requireNoErrors(t, bag)
	fn, ok := td.Members[0].Node.(*ast.FnDecl)
	if !ok {
		t.Fatalf("member is not a function declaration: %T", td.Members[0].Node)
	}
	proj, ok := fn.RetType.(*ast.ProjectionType)
	if !ok {
		t.Fatalf("return type = %T, want *ast.ProjectionType", fn.RetType)
	}
	if proj.Trait != "Iterator" || proj.Name != "Item" {
		t.Errorf("projection = %+v, want <.. as Iterator>::Item", proj)
	}
	if _, ok := proj.Qualifier.(*ast.NamedType); !ok {
		t.Errorf("qualifier = %T, want the parsed type parameter `I`", proj.Qualifier)
	}
}

// TestParseBareProjectionIsAPath pins the decision that `T::Item` stays an
// ordinary path at this layer: the parser cannot know whether `T` is a type
// parameter or a module, so pkg/sema decides (see resolveType). Pinning it here
// keeps a later "simplification" from guessing in the wrong layer.
func TestParseBareProjectionIsAPath(t *testing.T) {
	fn, bag := fnDeclOf(t, `fn first[I](it: I) -> I::Item { return it }`)
	requireNoErrors(t, bag)
	nt, ok := fn.RetType.(*ast.NamedType)
	if !ok {
		t.Fatalf("return type = %T, want the path *ast.NamedType (sema decides)", fn.RetType)
	}
	if len(nt.Path) != 2 || nt.Path[0] != "I" || nt.Path[1] != "Item" {
		t.Fatalf("path = %v, want [I Item]", nt.Path)
	}
}
