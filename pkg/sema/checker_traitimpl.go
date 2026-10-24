package sema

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
