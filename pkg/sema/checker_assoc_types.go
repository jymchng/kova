package sema

import (
	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Associated types (PRD p3-02).
//
// A trait names a related type (`type Item`) and every impl of that trait
// supplies it (`type Item = i32`). A *projection* is the use of that name as a
// type: `Self::Item` inside the trait or an impl, `I::Item` in generic code, and
// the unambiguous `<T as Trait>::Item`. pkg/parser accepts all of the spellings
// and records them on the AST; nothing in pkg/sema read any of them, so the
// declaration was decoration exactly as where clauses were before p3-01:
//
//	trait Iterator { type Item; fn next(&mut self) -> Option[Self::Item]; }
//	impl Iterator for Range { type Item = i32; fn next(&mut self) -> Option[i32] }
//
// was accepted with `Self::Item` silently resolved to `()`, so the trait
// promised `Option[()]` and the impl returned `Option[i32]` - the same
// signature disagreement validateTraitImpls exists to catch, hidden behind a
// projection that reduced to nothing.
//
// What follows does the two jobs the PRD asks of sema:
//
//   - Checking the contract of an impl against its trait: an associated type the
//     trait declares is bound exactly once (E-ASSOC-MISSING, E-ASSOC-DUP), a
//     binding names an associated type the trait declares (E-ASSOC-UNKNOWN) and
//     its concrete type satisfies the declared bound (E-ASSOC-BOUND).
//   - Reducing a projection to the concrete type of the impl that trait
//     resolution selects (reduceProjection), which is what makes `Self::Item` in
//     a trait declaration and `I::Item` in generic code denote the same type as
//     the impl's binding.
//
// A projection whose qualifier is still a type parameter cannot be reduced yet -
// there is no impl to select until the argument is known - so it stays a
// symbolic TypeProjection and is reduced during monomorphization (substType),
// which is exactly where the type argument stops being abstract. A projection
// that *can* be decided and does not reduce - a qualifier that is a concrete
// declared type but has no impl of a trait declaring that name - is
// E-ASSOC-PROJECT.

// traitAssocDecls returns the associated-type declarations of a trait in
// declaration order. An associated type the impl does not have to bind has a
// default (`type Item = i32`), and one that has neither a default nor an impl
// binding leaves the trait's contract unmet.
func (c *checker) traitAssocDecls(trait *NamedType) []*ast.TypeAliasDecl {
	decl := c.traitDeclFor(trait)
	if decl == nil {
		return nil
	}
	return decl.AssocTypes
}

// assocDeclNamed returns the trait's declaration of one associated type.
func (c *checker) assocDeclNamed(trait *NamedType, name string) (*ast.TypeAliasDecl, bool) {
	for _, at := range c.traitAssocDecls(trait) {
		if at != nil && at.Name == name {
			return at, true
		}
	}
	return nil, false
}

// resolveAssocBindings resolves the concrete type of every associated type an
// impl binds, and seeds the trait's defaults for the ones it leaves to them, so
// a projection taken through this impl always has an answer.
//
// It runs before the impl's method signatures are resolved, because a signature
// spelled `fn next(&mut self) -> Option[Self::Item]` needs the binding to be
// known when it is resolved. The guard makes the two call sites (the up-front
// prepare pass and checkModule's revisit) idempotent, the same way
// MethodsResolved does for method registration.
func (c *checker) resolveAssocBindings(im *Impl) {
	if im == nil || im.Decl == nil || im.AssocResolved {
		return
	}
	im.AssocResolved = true
	if im.Trait == nil {
		// An inherent impl binds no associated type; validateImplAssocTypes
		// reports a `type X = Y` written there.
		return
	}
	im.AssocTypes = make(map[string]*Type, len(im.Decl.AssocTypes))
	// The impl's own bindings first, so a default cannot override them.
	seen := make(map[string]bool, len(im.Decl.AssocTypes))
	for _, at := range im.Decl.AssocTypes {
		if at == nil || at.Name == "" {
			continue
		}
		if seen[at.Name] {
			// Reported once by validateImplAssocTypes; keeping the first
			// binding here means a projection still reduces to something
			// well-defined.
			continue
		}
		seen[at.Name] = true
		if at.Type == nil {
			continue
		}
		im.AssocTypes[at.Name] = c.resolveImplAssocType(im, at.Type)
	}
	// Then the trait's defaults, for the names the impl left out. A default is
	// a concrete type written in the trait, so it is resolved in the trait's
	// own environment; `Self` there still means the impl's owner, which is why
	// the resolution runs against this impl rather than the trait alone.
	for _, at := range c.traitAssocDecls(im.Trait) {
		if at == nil || at.Name == "" || at.Type == nil {
			continue
		}
		if _, bound := im.AssocTypes[at.Name]; bound {
			continue
		}
		im.AssocTypes[at.Name] = c.resolveImplAssocType(im, at.Type)
	}
}

// resolveImplAssocType resolves one bound type in the context of the impl that
// binds it: the impl's generic parameters (from `impl[T]` and from the owner's
// arguments) are in scope as type parameters, exactly as they are for the
// impl's methods, so `impl[T] Iterator for Range[T] { type Item = T }` resolves.
func (c *checker) resolveImplAssocType(im *Impl, t ast.Type) *Type {
	env := make(map[string]*Type)
	for _, gp := range implGenericParams(im.Decl) {
		if gp.IsComptimeValue {
			continue
		}
		env[gp.Name] = &Type{Kind: TypeTypeParam, Name: gp.Name, Size: 0, Align: 1}
	}
	if len(env) == 0 {
		return c.resolveType(t)
	}
	c.pushTypeEnv(env)
	defer c.popTypeEnv()
	return c.resolveType(t)
}

// validateTraitAssocDecls checks the two conditions a trait's own associated-type
// declarations can break without any impl: the same name declared twice
// (E-ASSOC-DUP) and a bound that names no declared trait (E-ASSOC-BOUND).
func (c *checker) validateTraitAssocDecls(m *Module) {
	if m == nil {
		return
	}
	for _, tr := range m.Traits {
		if tr == nil || tr.Decl == nil {
			continue
		}
		seen := make(map[string]diagnostics.Span, len(tr.Decl.AssocTypes))
		for _, at := range tr.Decl.AssocTypes {
			if at == nil || at.Name == "" {
				continue
			}
			if prev, dup := seen[at.Name]; dup {
				c.bag.Error(diagnostics.EAssocDup, at.S,
					"duplicate associated type `%s` in trait `%s`", at.Name, tr.Decl.Name)
				c.bag.Note(prev, "the same associated type is declared here")
				continue
			}
			seen[at.Name] = at.S
			for _, b := range at.Bounds {
				if c.boundTrait(b) == nil {
					c.bag.Error(diagnostics.EAssocBound, at.S,
						"the bound `%s` on associated type `%s` of trait `%s` does not name a declared trait",
						astTypePretty(b), at.Name, tr.Decl.Name)
				}
			}
		}
	}
}

// validateImplAssocTypes checks one impl against the associated types its trait
// declares. It is called from validateTraitImpl, where the impl's methods are
// already compared with the declarations, because an associated type is part of
// the same contract.
func (c *checker) validateImplAssocTypes(im *Impl) {
	if im == nil || im.Decl == nil {
		return
	}
	if im.Trait == nil {
		for _, at := range im.Decl.AssocTypes {
			if at == nil {
				continue
			}
			c.bag.Error(diagnostics.EAssocUnknown, at.S,
				"`type %s = ..` in an inherent impl binds an associated type, but `%s` implements no trait that declares one",
				at.Name, implOwnerName(im))
		}
		return
	}
	decls := c.traitAssocDecls(im.Trait)
	if len(decls) == 0 && len(im.Decl.AssocTypes) == 0 {
		return
	}
	// Duplicates in the impl body.
	seen := make(map[string]diagnostics.Span, len(im.Decl.AssocTypes))
	for _, at := range im.Decl.AssocTypes {
		if at == nil || at.Name == "" {
			continue
		}
		if prev, dup := seen[at.Name]; dup {
			c.bag.Error(diagnostics.EAssocDup, at.S,
				"duplicate associated type `%s` in `impl %s for %s`", at.Name, im.Trait.Name, implOwnerName(im))
			c.bag.Note(prev, "the same associated type is bound here")
			continue
		}
		seen[at.Name] = at.S
	}
	// A binding the trait does not declare has nowhere to go: the trait's
	// projections name the associated types it declares, so this type would be
	// visible to no code.
	for _, at := range im.Decl.AssocTypes {
		if at == nil || at.Name == "" {
			continue
		}
		if _, ok := c.assocDeclNamed(im.Trait, at.Name); !ok {
			c.bag.Error(diagnostics.EAssocUnknown, at.S,
				"trait `%s` declares no associated type `%s`, so `impl %s for %s` cannot bind it",
				im.Trait.Name, at.Name, im.Trait.Name, implOwnerName(im))
		}
	}
	// Every declared associated type needs a type: the impl's own binding, a
	// default in the trait, or the impl is incomplete. A missing one would leave
	// every `Self::Item` in the trait's signatures reduced to nothing.
	for _, at := range decls {
		if at == nil || at.Name == "" {
			continue
		}
		if _, bound := im.AssocTypes[at.Name]; !bound {
			c.bag.Error(diagnostics.EAssocMissing, im.Span,
				"`impl %s for %s` does not provide the associated type `%s` that trait `%s` declares",
				im.Trait.Name, implOwnerName(im), at.Name, im.Trait.Name)
			continue
		}
		c.checkAssocBound(im, at)
	}
}

// checkAssocBound reports a concrete binding that does not satisfy the bound the
// trait puts on the associated type (`type Item: Named` bound to a type with no
// `Named` impl). The binding is resolved, so this is decided against the real
// type rather than the written spelling; a binding that is still a type
// parameter (`impl[T] ... { type Item = T }`) is not decided here, exactly as a
// where predicate on an impl is not (see checkBoundsAtInstantiation).
func (c *checker) checkAssocBound(im *Impl, at *ast.TypeAliasDecl) {
	if len(at.Bounds) == 0 {
		return
	}
	bound, ok := im.AssocTypes[at.Name]
	if !ok || bound == nil || bound.Kind == TypeTypeParam || bound.Kind == TypeProjection {
		return
	}
	for _, b := range at.Bounds {
		trait := c.boundTrait(b)
		if trait == nil {
			continue // already reported at the trait declaration
		}
		if c.typeMeetsBound(bound, trait) {
			continue
		}
		c.bag.Error(diagnostics.EAssocBound, at.S,
			"associated type `%s` of `impl %s for %s` is bound to `%s`, which does not satisfy its declared bound `%s`",
			at.Name, im.Trait.Name, implOwnerName(im), assocTypeName(bound), trait.Name)
	}
}

// assocTypeName renders a type for an associated-type diagnostic. A declared
// type prints as its bare name: Type.String renders a named struct through
// NamedType.Path, which is module-qualified, and in a message about "which type
// did you bind" the module prefix is noise (`\.::Plain`).
func assocTypeName(t *Type) string {
	if t == nil {
		return "?"
	}
	if t.Named != nil && t.Named.Name != "" {
		return t.Named.Name
	}
	return t.String()
}

// selfProjectionOwner returns the type `Self` denotes in the declaration
// currently being resolved, together with the impl whose bindings a `Self::Item`
// projection reduces through. Both are nil outside an impl.
func (c *checker) selfProjectionOwner() (*Type, *Impl) {
	if c.curFn == nil {
		return c.curSelfTy, nil
	}
	if c.curSelfTy != nil {
		return c.curSelfTy, c.curFn.Impl
	}
	if c.curFn.Impl != nil && c.curFn.Impl.Owner != nil {
		return c.namedType(c.curFn.Impl.Owner), c.curFn.Impl
	}
	if c.curFn.Owner != nil {
		return c.namedType(c.curFn.Owner), c.curFn.Impl
	}
	return nil, c.curFn.Impl
}

// projectionResult is what resolving one projection produced: either a concrete
// type, or a symbolic TypeProjection that monomorphization will reduce.
//
// unreduced is true when the qualifier was still a type parameter, which is the
// one case where "cannot reduce yet" is not an error: `fn collect[I: Iterator]
// (it: I) -> Vec[I::Item]` is well-formed before any I is known, and the
// instantiation that binds I is what supplies the impl. Every other failed
// reduction is a real error, reported at the projection's span.

// resolveProjection reduces one associated-type projection to the type the
// selected impl supplies.
//
// qualifier is the resolved type the projection is taken through (nil when the
// spelling named `Self`, whose type comes from the enclosing impl), trait is the
// trait named in the explicit `<T as Trait>::Item` spelling (nil when the trait
// is to be deduced), and name is the associated type.
func (c *checker) resolveProjection(qualifier *Type, trait *NamedType, name string, span diagnostics.Span, written string) *Type {
	if name == "" {
		return c.prog.Types.Unit
	}
	impl := c.curImpl()
	if qualifier != nil && qualifier.Kind == TypeTypeParam {
		// The type argument is not known yet: keep the projection symbolic. The
		// bounds of the parameter tell us which trait it comes from, so the
		// reduced form at monomorphization is checked against the right trait.
		if trait == nil {
			trait = c.paramProjectionTrait(qualifier.Name, name)
		}
		return &Type{
			Kind:  TypeProjection,
			Elem:  qualifier,
			Trait: trait,
			Name:  name,
			Size:  0,
			Align: 1,
		}
	}
	if resolved, ok := c.reduceProjection(qualifier, trait, name, impl); ok {
		return resolved
	}
	// A qualifier that is not a resolved type at all ("unknown type T") has
	// already produced its own diagnostic; adding a projection one on top would
	// report the same line twice.
	if qualifier == nil || qualifier.Kind == TypeUnit {
		return c.prog.Types.Unit
	}
	c.bag.Error(diagnostics.EAssocProject, span,
		"cannot resolve the projection `%s`: %s", written, c.projectionHint(qualifier, trait, name))
	return c.prog.Types.Unit
}

// curImpl returns the impl block whose declaration is currently being resolved,
// if any.
func (c *checker) curImpl() *Impl {
	if c.curFn == nil {
		return nil
	}
	return c.curFn.Impl
}

// reduceProjection looks the projection up in the impl that trait resolution
// selects: the enclosing impl when the qualifier is its owner (`Self::Item` in a
// trait or impl signature), otherwise the program-wide impl of the trait for the
// concrete owner type.
func (c *checker) reduceProjection(qualifier *Type, trait *NamedType, name string, enclosing *Impl) (*Type, bool) {
	if qualifier == nil {
		return nil, false
	}
	owner := qualifier.Named
	if owner == nil {
		// A built-in type (`i32::Item`) has no NamedType to key an impl on. The
		// program-wide impl lookup keys on NamedType identity, and a primitive
		// impl leaves Impl.Owner nil (see the p3-01 deviation note), so there is
		// nothing to select.
		return nil, false
	}
	if trait == nil && enclosing != nil && enclosing.Owner == owner && enclosing.Trait != nil {
		// Inside the impl itself the trait is the one being implemented, so a
		// `Self::Item` in a signature means this impl's binding.
		trait = enclosing.Trait
	}
	if trait != nil {
		impl := c.traitImplFor(owner, trait)
		if impl == nil {
			return nil, false
		}
		if t, ok := impl.AssocTypes[name]; ok && t != nil {
			return t, true
		}
		return nil, false
	}
	// No trait in the spelling: deduce it from the associated type the owner's
	// impls declare. Exactly one is a reduction; several are ambiguous and no
	// projection can choose between them (PRD section 16: normalization "must
	// not select ambiguous impls").
	var found *Type
	for _, m := range c.prog.Modules {
		if m == nil {
			continue
		}
		for _, im := range m.Impls {
			if im == nil || im.Owner != owner || im.Trait == nil {
				continue
			}
			if _, ok := c.assocDeclNamed(im.Trait, name); !ok {
				continue
			}
			t, ok := im.AssocTypes[name]
			if !ok || t == nil {
				continue
			}
			if found != nil && found != t {
				return nil, false
			}
			found = t
		}
	}
	if found != nil {
		return found, true
	}
	return nil, false
}

// projectionHint explains, in one clause, why a projection did not reduce, so
// the diagnostic says what the program has to change rather than only that the
// name is unknown.
func (c *checker) projectionHint(qualifier *Type, trait *NamedType, name string) string {
	if qualifier.Named == nil {
		return "`" + assocTypeName(qualifier) + "` is not a declared type with impls"
	}
	if trait != nil {
		if c.traitImplFor(qualifier.Named, trait) == nil {
			return "`" + assocTypeName(qualifier) + "` does not implement `" + trait.Name + "`"
		}
		if _, ok := c.assocDeclNamed(trait, name); !ok {
			return "trait `" + trait.Name + "` declares no associated type `" + name + "`"
		}
		return "no impl of `" + trait.Name + "` for `" + assocTypeName(qualifier) + "` binds `" + name + "`"
	}
	for _, m := range c.prog.Modules {
		if m == nil {
			continue
		}
		for _, im := range m.Impls {
			if im != nil && im.Owner == qualifier.Named && im.Trait != nil {
				if _, ok := c.assocDeclNamed(im.Trait, name); ok {
					return "the associated type `" + name + "` of `" + assocTypeName(qualifier) + "` is ambiguous: several impls declare it, so write `<" + assocTypeName(qualifier) + " as Trait>::" + name + "`"
				}
			}
		}
	}
	return "no impl of any trait declaring `" + name + "` exists for `" + assocTypeName(qualifier) + "`"
}

// paramProjectionTrait deduces the trait a projection through type parameter
// `param` comes from: the bound of the enclosing function that declares a trait
// declaring an associated type of that name. It is a deduction only, used to
// keep the symbolic projection pointing at the right trait; a parameter with two
// such bounds yields nil, and the deduction falls back to the associated type's
// name.
func (c *checker) paramProjectionTrait(param, name string) *NamedType {
	var found *NamedType
	for _, b := range c.functionBounds(c.curFn) {
		if b.Param != param || b.Trait == nil {
			continue
		}
		if _, ok := c.assocDeclNamed(b.Trait, name); !ok {
			continue
		}
		if found != nil && found != b.Trait {
			return nil
		}
		found = b.Trait
	}
	return found
}

// reduceAfterSubstitution reduces a symbolic projection whose qualifier has just
// been substituted. It is called from substType, i.e. at monomorphization, where
// the qualifier is finally concrete; a projection that still cannot be reduced
// there stays symbolic, and the diagnostic is reported by resolveProjection at
// the declaration instead of being duplicated per instantiation.
func (c *checker) reduceAfterSubstitution(t *Type, qualifier *Type) *Type {
	if qualifier == nil {
		return t
	}
	if resolved, ok := c.reduceProjection(qualifier, t.Trait, t.Name, nil); ok {
		return resolved
	}
	return &Type{Kind: TypeProjection, Elem: qualifier, Trait: t.Trait, Name: t.Name, Size: 0, Align: 1}
}

// traitDeclaresAssocTypes reports the associated types a trait object would have
// to bind, for the E-ASSOC-OBJECT diagnostic: `dyn Iterator` names no concrete
// `Item`, so it has no layout a fat pointer could describe.
func (c *checker) traitDeclaresAssocTypes(trait *NamedType) ([]string, bool) {
	decls := c.traitAssocDecls(trait)
	if len(decls) == 0 {
		return nil, false
	}
	names := make([]string, 0, len(decls))
	for _, at := range decls {
		if at != nil && at.Name != "" {
			names = append(names, at.Name)
		}
	}
	if len(names) == 0 {
		return nil, false
	}
	return names, true
}
