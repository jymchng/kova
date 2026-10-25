package sema

import (
	"fmt"
	"strings"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Program-wide lookup of trait implementations.
//
// A trait impl is registered on the program-global NamedTypes of its trait and
// of its owner: `resolver.resolveImpl`/`linkImplTraits` look the trait up by the
// LAST path segment of the impl's trait reference in `Symbols.Types`, the same
// table `resolveTrait` registers the trait in, and `resolveImplMethods` appends
// each impl method to `im.Trait.Methods` / `im.Owner.Methods`.
//
// The *use* sites of a trait impl, however, are not necessarily in the module
// that declares it. `let d: dyn Shape = Circle { .. }`, a call passing a
// concrete value to a `dyn Shape` parameter, and `d.area()` on a trait object
// can all live in an importing module, whose `c.cur.Impls` holds only that
// module's own impl blocks. Scanning `c.cur.Impls` therefore made the
// concrete -> `dyn Trait` coercion (and vtable dispatch) fail for every
// cross-module trait:
//
//	shape.kova: pub trait Shape { fn area(self) -> i32; }
//	            pub struct Circle { pub r: i32 }
//	            impl Shape for Circle { fn area(self) -> i32 { .. } }
//	main.kova:  mod shape  use shape::Shape  use shape::Circle
//	            let d: dyn Shape = Circle { r: 2 };   // error: cannot assign ..
//
// The helpers below look an impl up across every module of the program, the
// same way `buildFromImpls` (checker_from.go) already does for `?`
// conversions. Because a trait may be implemented for a given type only once
// (a duplicate `impl` is rejected at its declaration, see
// `findConflictingImpl`), the first match is the impl.

// traitImplFor returns the impl block of `trait` for the concrete owner type
// `owner`, searching every module of the program. It returns nil when no such
// impl exists. Both arguments are compared by identity, which is well-defined
// because a program has exactly one NamedType per declared type name.
func (c *checker) traitImplFor(owner, trait *NamedType) *Impl {
	if owner == nil || trait == nil {
		return nil
	}
	for _, m := range c.prog.Modules {
		if m == nil {
			continue
		}
		for _, im := range m.Impls {
			if im != nil && im.Owner == owner && im.Trait == trait {
				return im
			}
		}
	}
	return nil
}

// traitImplOwner returns the concrete type of some impl of `trait` anywhere in
// the program, or nil when the trait has no impl at all. It is used for trait
// upcasting (`dyn SubTrait` -> `dyn SuperTrait`), which needs a representative
// concrete type to build the fat pointer, and for vtable dispatch, which needs
// the method signature of any implementor.
func (c *checker) traitImplOwner(trait *NamedType) *NamedType {
	if trait == nil {
		return nil
	}
	for _, m := range c.prog.Modules {
		if m == nil {
			continue
		}
		for _, im := range m.Impls {
			if im != nil && im.Trait == trait && im.Owner != nil {
				return im.Owner
			}
		}
	}
	return nil
}

// traitImplMethod returns an impl method named `method` contributed by any impl
// of `trait` in the program, or nil when no impl of the trait declares it.
//
// Trait-object dispatch uses the *trait method's* index in the vtable, not the
// impl method's, so any implementor supplies the same signature; what the call
// site needs from the returned function is its resolved parameter and return
// types. The trait's own `Methods` list holds declaration *stubs* (see
// buildTraitMethodList), whose types are not resolved, so a stub is not a
// usable substitute when the lookup fails.
func (c *checker) traitImplMethod(trait *NamedType, method string) *Function {
	if trait == nil {
		return nil
	}
	for _, m := range c.prog.Modules {
		if m == nil {
			continue
		}
		for _, im := range m.Impls {
			if im == nil || im.Trait != trait {
				continue
			}
			for _, f := range im.Methods {
				if f != nil && f.Name == method {
					return f
				}
			}
		}
	}
	return nil
}

// Validating an impl against the trait it names.
//
// PRD p1-08 section 13 asks that "missing methods are rejected" and section 16
// that "vtable slots must match declarations". Neither held: the vtable is built
// from the trait *declaration* (buildTraitMethodList), so an impl that omits a
// method leaves a `null` slot, and an impl method whose signature disagrees with
// the declaration was accepted too - the dyn call site then took its type from
// the impl, so one trait object had two disagreeing types:
//
//	trait Shape { fn area(self) -> i32; }
//	impl Shape for Circle { fn area(self) -> String { return "wrong" } }
//	let s: dyn Shape = Circle { r: 3 }
//	println(s.area())      // printed `wrong` for a call typed i32
//
// and, for the missing method, `s.name()` compiled and printed a blank line.
// Both programs are rejected now, at the impl, before codegen can emit a hole.

// validateTraitImpls checks every impl block of the current module against the
// trait it names. It runs after impl method signatures are resolved
// (checkModule), because the comparison needs both sides resolved.
func (c *checker) validateTraitImpls() {
	if c.cur == nil {
		return
	}
	for _, im := range c.cur.Impls {
		// The associated types are part of the same contract the methods are: an
		// impl that omits one, binds an undeclared one, or binds it to a type
		// that does not satisfy the declared bound is incomplete for the same
		// reason a missing method is (PRD p3-02). This runs before the method
		// comparison so that `Self::Item` in the trait's signatures has an
		// answer to reduce to.
		c.validateImplAssocTypes(im)
		c.validateTraitImpl(im)
	}
}

// validateTraitImpl reports the two ways an impl can fail to match its trait:
// a declared method that the impl does not implement, and an implemented method
// whose signature is not the declared one.
func (c *checker) validateTraitImpl(im *Impl) {
	if im == nil || im.Trait == nil || im.Decl == nil {
		return
	}
	// The associated types are part of the same contract the methods are: an
	// impl that omits one, binds an undeclared one, or binds it to a type that
	// does not satisfy the declared bound is incomplete for the same reason a
	// missing method is (PRD p3-02). It is checked by validateImplAssocTypes,
	// which validateTraitImpls runs first so that `Self::Item` in the trait's
	// signatures has an answer to reduce to.
	decls := c.traitMethodDecls(im.Trait)
	if len(decls) == 0 {
		// The trait body is not available (declared in a module that has not
		// been checked yet, or an imported trait whose declaration was dropped).
		// Saying nothing is the only safe choice: a missing-method error here
		// would be a guess.
		return
	}
	implemented := make(map[string]*ast.FnDecl, len(im.Decl.Methods))
	for _, m := range im.Decl.Methods {
		if m != nil && m.Name != "" {
			implemented[m.Name] = m
		}
	}
	for _, decl := range decls {
		if decl.Body != nil {
			// A body in a trait declaration is a default method, which PRD
			// section 20 leaves as an open question and which this ABI does not
			// dispatch: an impl that omits it would get a null vtable slot.
			// Rejecting the body keeps that hole from being reachable; silently
			// ignoring it is what produced a blank line at the call.
			c.bag.Error(diagnostics.ETraitDefault, decl.S,
				"trait `%s` declares a body for `%s`: default method bodies are not dispatched yet, declare the signature (`fn %s(self, ...) -> T;`) and implement it in every impl",
				im.Trait.Name, decl.Name, decl.Name)
			continue
		}
		if _, ok := implemented[decl.Name]; !ok {
			c.bag.Error(diagnostics.ETraitMethod, im.Span,
				"`impl %s for %s` does not implement `%s`: the trait declares `fn %s` and every declared method needs an implementation (a missing one would leave a null vtable slot)",
				im.Trait.Name, implOwnerName(im), decl.Name, decl.Name)
		}
	}
	for _, m := range im.Decl.Methods {
		if m == nil || m.Name == "" {
			continue
		}
		decl, ok := c.traitMethodDecl(im.Trait, m.Name)
		if !ok {
			// A method the trait does not declare is an extra, inherent-style
			// method on the owner type. It is reachable by static dispatch and
			// cannot become a vtable slot (the vtable is built from the
			// declaration), so it is accepted here - recorded as a deviation
			// from Rust in the p1-08 audit.
			continue
		}
		c.checkTraitImplMethodSignature(im, decl, m)
	}
}

// checkTraitImplMethodSignature compares an impl method with the trait's
// declaration of it: same parameter count, same parameter types, same return
// type. Generic traits and generic impls are skipped: their declared types
// mention type parameters that would have to be substituted first, and a
// half-substituted comparison would report mismatches that are not there.
func (c *checker) checkTraitImplMethodSignature(im *Impl, decl, got *ast.FnDecl) {
	if len(im.Decl.Generics) > 0 || len(im.Owner.Generics) > 0 || len(im.Trait.Generics) > 0 {
		return
	}
	if nt, ok := im.Decl.Trait.(*ast.NamedType); ok && len(nt.Args) > 0 {
		return
	}
	if len(decl.Generics) > 0 || len(got.Generics) > 0 {
		// A generic method's parameters mention its own type parameters, which
		// would have to be substituted before the two sides are comparable.
		return
	}
	// Both sides are resolved from their *declarations*, with Self bound to the
	// impl's owner so `fn dup(self) -> Self` compares equal to an impl returning
	// the owner type. The impl's registered *Function is not usable for the
	// comparison: resolveImplMethods records only the receiver for a non-generic
	// impl method, and the params arrive when the body is checked - which
	// happens after this pass has run.
	want := c.implSignatureStub(im, decl)
	have := c.implSignatureStub(im, got)
	if want == nil || have == nil {
		return
	}
	if len(want.Params) != len(have.Params) {
		c.bag.Error(diagnostics.ETraitImpl, got.S,
			"`%s::%s` does not match the signature trait `%s` declares for it: the trait takes %d parameter(s), the impl takes %d",
			implOwnerName(im), got.Name, im.Trait.Name, len(want.Params), len(have.Params))
		return
	}
	for i := range want.Params {
		if !sameSigType(want.Params[i].Type, have.Params[i].Type) {
			c.bag.Error(diagnostics.ETraitImpl, got.S,
				"`%s::%s` does not match the signature trait `%s` declares for it: parameter %d is `%s`, the impl declares `%s`",
				implOwnerName(im), got.Name, im.Trait.Name, i+1,
				want.Params[i].Type.String(), have.Params[i].Type.String())
			return
		}
	}
	if !sameSigType(want.InternalRet, have.InternalRet) {
		c.bag.Error(diagnostics.ETraitImpl, got.S,
			"`%s::%s` does not match the signature trait `%s` declares for it: the trait returns `%s`, the impl returns `%s`",
			implOwnerName(im), got.Name, im.Trait.Name,
			want.InternalRet.String(), have.InternalRet.String())
	}
}

// implSignatureStub resolves a method declaration's signature as if it were a
// method of the impl's owner, without disturbing the checker's current function
// and self type. The returned stub has Params (receiver excluded) and
// InternalRet resolved; a nil declaration returns nil.
func (c *checker) implSignatureStub(im *Impl, decl *ast.FnDecl) *Function {
	if decl == nil {
		return nil
	}
	stub := &Function{Name: decl.Name, Owner: im.Owner, IsMethod: true, Decl: decl, Impl: im}
	oldFn, oldSelf := c.curFn, c.curSelfTy
	c.curFn, c.curSelfTy = stub, nil
	c.resolveFunctionSignature(stub)
	c.curFn, c.curSelfTy = oldFn, oldSelf
	return stub
}

// Object safety.
//
// PRD p1-08 section 10 puts object safety in sema and section 12 names
// E-TRAIT-OBJECT for it, and section 16 requires that it "must be enforced".
// The rule this ABI can state without guessing is the one that actually breaks:
// a trait method with its own type parameters has no single instantiation, so
// there is no function pointer a vtable slot could hold. `dyn Mapper` for
// `trait Mapper { fn map_it[T](self, v: T) -> i32; }` used to be accepted, and
// the failure surfaced from codegen at no source location:
//
//	:0:0: error[E-TYPE-039]: unknown type T (env depth=0)
//
// The check runs where `dyn Trait` is resolved (checker_types.go), so the
// diagnostic points at the spelling the program has to change.

// traitObjectSafetyViolation returns the offending method name and the reason a
// trait cannot back a `dyn Trait` trait object, or "" when the trait is
// object-safe. A trait whose declaration cannot be found is treated as safe: a
// guess here would reject a working program.
func (c *checker) traitObjectSafetyViolation(trait *NamedType) (string, string) {
	for _, fn := range c.traitMethodDecls(trait) {
		if len(fn.Generics) == 0 {
			continue
		}
		return fn.Name, fmt.Sprintf("`fn %s` declares its own type parameters (`%s`), and a vtable slot is one fixed function pointer",
			fn.Name, genericParamNames(fn.Generics))
	}
	return "", ""
}

// genericParamNames renders a declaration's generic parameter names for a
// diagnostic: `T`, or `T, U`.
func genericParamNames(generics []ast.GenericParam) string {
	names := make([]string, 0, len(generics))
	for _, g := range generics {
		names = append(names, g.Name)
	}
	return strings.Join(names, ", ")
}

// implOwnerName names an impl's owner type for a diagnostic.
func implOwnerName(im *Impl) string {
	if im == nil || im.Owner == nil {
		return "<unknown>"
	}
	return im.Owner.Name
}

// traitDeclFor returns the AST declaration of a trait, searched across every
// module of the program: an impl may name a trait imported from another module,
// whose Trait HIR lives in that module's list, exactly as traitImplFor has to
// search every module for the impl itself.
func (c *checker) traitDeclFor(trait *NamedType) *ast.TraitDecl {
	if trait == nil || c.prog == nil {
		return nil
	}
	for _, m := range c.prog.Modules {
		for _, tr := range m.Traits {
			if tr != nil && tr.Named == trait {
				return tr.Decl
			}
		}
	}
	return nil
}

// traitMethodDecls returns the trait's declared method declarations in
// declaration order, which is also vtable slot order.
func (c *checker) traitMethodDecls(trait *NamedType) []*ast.FnDecl {
	decl := c.traitDeclFor(trait)
	if decl == nil {
		return nil
	}
	var out []*ast.FnDecl
	for _, member := range decl.Members {
		if fn, ok := member.Node.(*ast.FnDecl); ok && fn != nil {
			out = append(out, fn)
		}
	}
	return out
}

// traitMethodDecl returns the declaration of `name` in the trait, if any.
func (c *checker) traitMethodDecl(trait *NamedType, name string) (*ast.FnDecl, bool) {
	for _, fn := range c.traitMethodDecls(trait) {
		if fn.Name == name {
			return fn, true
		}
	}
	return nil, false
}

// sameSigType reports whether two resolved types are the same type. Named types
// are compared by their NamedType identity (a program has one NamedType per
// declared type), references and containers structurally, and anything else by
// its rendered form, which is the same text the diagnostic prints. A nil side is
// "unknown" and never a mismatch: guessing here would reject working programs.
func sameSigType(a, b *Type) bool {
	if a == nil || b == nil {
		return true
	}
	if a == b {
		return true
	}
	if a.Kind != b.Kind {
		return false
	}
	switch a.Kind {
	case TypeStruct, TypeEnum, TypeTraitObj, TypeTypeParam, TypeClosure, TypeFuture:
		if a.Named != nil || b.Named != nil {
			return a.Named != nil && b.Named != nil && a.Named == b.Named
		}
	case TypeRef, TypePtr, TypeVec, TypeArray, TypeSlice, TypeOption, TypeResult:
		if a.Len != b.Len || a.IsMut != b.IsMut {
			return false
		}
		return sameSigType(a.Elem, b.Elem)
	case TypeTuple, TypeFn:
		if len(a.Fields) != len(b.Fields) || len(a.Params) != len(b.Params) {
			return false
		}
		for i := range a.Fields {
			if !sameSigType(a.Fields[i].Type, b.Fields[i].Type) {
				return false
			}
		}
		for i := range a.Params {
			if !sameSigType(a.Params[i], b.Params[i]) {
				return false
			}
		}
		return sameSigType(a.Ret, b.Ret)
	}
	return a.String() == b.String()
}
