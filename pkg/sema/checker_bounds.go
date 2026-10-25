package sema

import (
	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Where clauses and generic bounds (PRD p3-01).
//
// Kova spells one constraint two ways: a bound on the parameter
// (`fn f[T: Named]`) and a predicate after the signature (`fn f[T](..) where T:
// Named`). PRD section 8 says the two are equivalent, and the cheapest way to
// make that true is to make them *the same list*: every bound, from either
// spelling, is flattened into one []traitBound and checked by one function.
// Nothing downstream asks which spelling produced a bound, so the two cannot
// drift apart, and a bound cannot be enforced in one place and ignored in the
// other.
//
// Before p3-01 neither spelling was checked at all. pkg/parser wrote gp.Bounds
// and the where-clause predicates onto the AST, and no pass in pkg/sema read
// either of them: `fn f[T: Named](x: T) -> i32 { return x.name() }` type-checked,
// and so did `f(5)` with an i32 that implements nothing. The constraint a
// signature advertised was decoration. What follows turns it into a promise, and
// the check runs where the promise is actually consumed - at the instantiation,
// against the concrete type arguments.

// traitBound is one `T: Trait` constraint, from either spelling.
type traitBound struct {
	// Param is the type parameter the bound constrains.
	Param string
	// Trait is the resolved trait. It is nil when the bound does not name a
	// declared trait; validateWhereClauses reports that once, at the
	// declaration, so the instantiation path skips it rather than repeating it
	// for every call.
	Trait *NamedType
	// Written is the bound as the user wrote it, used in messages.
	Written string
	// Span points at the bound itself rather than at the `where` keyword.
	Span diagnostics.Span
}

// typeParamName returns the type parameter a predicate target names, or "" when
// the target is not a plain single-segment name. `where T: Clone` names one;
// `where Vec[T]: Clone` names no type parameter of the declaration and is
// reported as E-WHERE-UNKNOWN by validateWhereClauses.
func typeParamName(t ast.Type) string {
	nt, ok := t.(*ast.NamedType)
	if !ok || len(nt.Path) != 1 || len(nt.Args) > 0 {
		return ""
	}
	return nt.Path[0]
}

// boundTrait resolves a written bound to the trait it names, or nil when it
// names no declared trait.
//
// Resolution is by the bound's last path segment, which is how the resolver
// links an impl's trait reference (resolveImpl) and how trait impls are looked
// up program-wide afterwards: a program has one NamedType per declared type
// name, and the bare name is the shared key. A name that resolves to a struct or
// an enum is not a trait and is reported rather than silently accepted.
func (c *checker) boundTrait(t ast.Type) *NamedType {
	if t == nil || c.prog == nil || c.prog.Symbols == nil {
		return nil
	}
	var name string
	switch v := t.(type) {
	case *ast.NamedType:
		if len(v.Path) == 0 || len(v.Args) > 0 {
			return nil
		}
		name = v.Path[len(v.Path)-1]
	case *ast.PrimitiveType:
		name = v.Name
	default:
		return nil
	}
	nt := c.prog.Symbols.Types[name]
	if nt == nil || nt.Kind != NamedTrait {
		return nil
	}
	return nt
}

// collectTraitBounds flattens the two spellings into one list: the bounds on the
// parameter list and the trait-constraint predicates of every `where` clause.
// Compile-time predicates (`where N > 0`) are not bounds and are left to
// checkWherePredicates, which evaluates them.
func (c *checker) collectTraitBounds(generics []ast.GenericParam, where []ast.WhereClause) []traitBound {
	var out []traitBound
	for _, gp := range generics {
		if gp.IsComptimeValue {
			continue
		}
		for _, b := range gp.Bounds {
			out = append(out, traitBound{
				Param:   gp.Name,
				Trait:   c.boundTrait(b),
				Written: astTypePretty(b),
				Span:    gp.Span,
			})
		}
	}
	for _, wc := range where {
		if wc.IsPredicate || wc.Predicate != nil {
			continue
		}
		name := typeParamName(wc.Target)
		if name == "" {
			continue
		}
		for _, b := range wc.Bounds {
			out = append(out, traitBound{
				Param:   name,
				Trait:   c.boundTrait(b),
				Written: astTypePretty(b),
				Span:    wc.Span,
			})
		}
	}
	return out
}

// functionBounds returns every trait bound written on a function or method,
// including the ones written on the impl block that owns a method: a bound on
// `impl[T] Show for Box[T] where T: Named` constrains `Show::show` exactly as a
// bound written on the method would, so the two are collected into one list.
//
// fn.GenericParams already carries the inline bounds of both the impl's
// parameters and the method's own (resolveImplMethods merges them), so inline
// bounds are read from there; where clauses live on the two AST nodes and are
// read from both.
func (c *checker) functionBounds(fn *Function) []traitBound {
	if fn == nil {
		return nil
	}
	out := c.collectTraitBounds(fn.GenericParams, nil)
	if fn.Decl != nil {
		out = append(out, c.collectTraitBounds(fn.Decl.Generics, fn.Decl.WhereClauses)...)
	}
	if fn.Impl != nil && fn.Impl.Decl != nil {
		out = append(out, c.collectTraitBounds(fn.Impl.Decl.Generics, fn.Impl.Decl.WhereClauses)...)
	}
	return out
}

// checkBoundsAtInstantiation reports every bound that the instantiation's type
// arguments do not satisfy.
//
// This is the point PRD section 8 means by "where predicates are checked at
// instantiation": monomorphization is where a type parameter stops being
// abstract, so it is the first - and only - place where "does this argument
// implement that trait?" is a question with an answer. The reported span is the
// bound, not the argument, because the fix is usually in the constraint rather
// than at the call.
func (c *checker) checkBoundsAtInstantiation(fn *Function, env map[string]*Type) {
	if fn == nil || len(env) == 0 {
		return
	}
	// A bound may be reached twice for one declaration (a free function's
	// generics are visible both as fn.GenericParams and as fn.Decl.Generics), so
	// the same (parameter, trait) pair is reported once.
	seen := make(map[string]bool)
	for _, b := range c.functionBounds(fn) {
		arg, ok := env[b.Param]
		if !ok || arg == nil || b.Trait == nil {
			continue
		}
		key := b.Param + ": " + b.Trait.Path
		if seen[key] {
			continue
		}
		seen[key] = true
		if c.typeMeetsBound(arg, b.Trait) {
			continue
		}
		c.bag.Error(diagnostics.EWhereBound, b.Span,
			"type `%s` does not satisfy the `%s` bound on type parameter `%s` of `%s`",
			arg.String(), b.Trait.Name, b.Param, fn.Name)
	}
}

// typeMeetsBound reports whether the concrete type t satisfies trait.
//
// A type parameter as the argument (the caller forwarding its own parameter) is
// decided by the caller's declaration: the bound holds when the caller states it
// too, which is the propagation rule that makes inline and where bounds
// interchangeable through a chain of generic functions. A `dyn Trait` satisfies
// the bounds of the trait it names and of its supertraits. Everything else is a
// concrete type, and it satisfies the bound when an impl of the trait exists for
// it - an impl anywhere in the program, because the impl and the use of the
// bound need not be in the same module.
func (c *checker) typeMeetsBound(t *Type, trait *NamedType) bool {
	if t == nil || trait == nil {
		return true
	}
	switch t.Kind {
	case TypeTypeParam:
		return c.enclosingParamMeetsBound(t.Name, trait)
	case TypeTraitObj:
		return c.traitImplements(t.Trait, trait)
	}
	if c.prog == nil {
		return true
	}
	for _, m := range c.prog.Modules {
		if m == nil {
			continue
		}
		for _, im := range m.Impls {
			if im == nil || im.Trait == nil || im.Owner == nil {
				continue
			}
			if !c.traitImplements(im.Trait, trait) {
				continue
			}
			if t.Named != nil {
				if im.Owner == t.Named {
					return true
				}
				continue
			}
			// A type with no NamedType back-reference - a primitive such as
			// `i32` - is matched by name, the same identity the impl's owner was
			// declared under.
			if im.Owner.Name == t.String() {
				return true
			}
		}
	}
	return false
}

// enclosingParamMeetsBound reports whether the function currently being checked
// states the bound for its own type parameter `name`.
//
// It answers "cannot tell" (true) when the enclosing function does not declare
// that parameter at all: the instantiation that will bind it is checked when it
// happens, and inventing a diagnostic here would report a bound that is about to
// be met.
func (c *checker) enclosingParamMeetsBound(name string, trait *NamedType) bool {
	fn := c.curFn
	if fn == nil || !declaresTypeParam(fn, name) {
		return true
	}
	for _, b := range c.functionBounds(fn) {
		if b.Param != name || b.Trait == nil {
			continue
		}
		if c.traitImplements(b.Trait, trait) {
			return true
		}
	}
	return false
}

// declaresTypeParam reports whether fn declares a type parameter of this name.
func declaresTypeParam(fn *Function, name string) bool {
	if fn == nil {
		return false
	}
	for _, gp := range fn.GenericParams {
		if gp.Name == name {
			return true
		}
	}
	if fn.Decl != nil {
		for _, gp := range fn.Decl.Generics {
			if gp.Name == name {
				return true
			}
		}
	}
	if fn.Impl != nil && fn.Impl.Decl != nil {
		for _, gp := range fn.Impl.Decl.Generics {
			if gp.Name == name {
				return true
			}
		}
	}
	return false
}

// implGenericParams returns the generic parameters an impl block introduces: the
// ones it declares (`impl[T]`) plus the type arguments of its owner type
// (`impl Box[T]`), which are parameters of the block in exactly the same sense.
// Both the method registration and the where-clause validation ask this
// question, so they ask it in one place.
func implGenericParams(decl *ast.ImplDecl) []ast.GenericParam {
	if decl == nil {
		return nil
	}
	out := append([]ast.GenericParam{}, decl.Generics...)
	if nt, ok := decl.Type.(*ast.NamedType); ok {
		for _, arg := range nt.Args {
			if pt, ok := arg.(*ast.PrimitiveType); ok {
				out = append(out, ast.GenericParam{Name: pt.Name})
			} else if nt2, ok := arg.(*ast.NamedType); ok && len(nt2.Path) == 1 {
				out = append(out, ast.GenericParam{Name: nt2.Path[0]})
			}
		}
	}
	return out
}

// validateWhereClauses checks every declaration's where clauses for the two
// conditions that are decidable from the declaration alone: a predicate that
// names something the declaration does not have (E-WHERE-UNKNOWN), and the same
// predicate stated twice (E-WHERE-DUP). Whether a bound is *satisfied* is not
// decidable here - it depends on the type arguments of each instantiation, which
// is what checkBoundsAtInstantiation is for - so this pass never claims to have
// checked that.
//
// Every declaration kind that can carry a `where` is covered, because the parser
// accepts the syntax on all of them: a clause that parsed but was never looked at
// would be exactly the silence this PRD exists to remove.
func (c *checker) validateWhereClauses(m *Module) {
	if m == nil {
		return
	}
	for _, f := range m.Functions {
		if f == nil || f.Decl == nil {
			continue
		}
		c.checkWhereDecl("fn "+f.Name, f.Decl.Generics, f.Decl.WhereClauses)
	}
	for _, im := range m.Impls {
		if im == nil || im.Decl == nil {
			continue
		}
		generics := implGenericParams(im.Decl)
		what := "impl"
		if im.Trait != nil {
			what = "impl " + im.Trait.Name
		}
		c.checkWhereDecl(what, generics, im.Decl.WhereClauses)
		for _, meth := range im.Decl.Methods {
			merged := append(append([]ast.GenericParam{}, generics...), meth.Generics...)
			c.checkWhereDecl("fn "+meth.Name, merged, meth.WhereClauses)
		}
	}
	for _, td := range m.Traits {
		if td != nil && td.Decl != nil {
			c.checkWhereDecl("trait "+td.Decl.Name, td.Decl.Generics, td.Decl.WhereClauses)
		}
	}
	for _, sd := range m.Structs {
		if sd != nil && sd.Decl != nil {
			c.checkWhereDecl("struct "+sd.Decl.Name, sd.Decl.Generics, sd.Decl.WhereClauses)
		}
	}
	for _, ed := range m.Enums {
		if ed != nil && ed.Decl != nil {
			c.checkWhereDecl("enum "+ed.Decl.Name, ed.Decl.Generics, ed.Decl.WhereClauses)
		}
	}
}

// checkWhereDecl validates the where clauses of one declaration against its own
// generic parameters.
func (c *checker) checkWhereDecl(declName string, generics []ast.GenericParam, where []ast.WhereClause) {
	if len(where) == 0 {
		return
	}
	params := make(map[string]bool, len(generics))
	for _, gp := range generics {
		params[gp.Name] = true
	}
	seen := make(map[string]diagnostics.Span)
	for _, wc := range where {
		if wc.IsPredicate || wc.Predicate != nil {
			continue // a compile-time predicate: evaluated by checkWherePredicates
		}
		name := typeParamName(wc.Target)
		if name == "" {
			c.bag.Error(diagnostics.EWhereUnknown, wc.Span,
				"a where predicate must name a type parameter of `%s`, not `%s`",
				declName, astTypePretty(wc.Target))
			continue
		}
		if !params[name] {
			c.bag.Error(diagnostics.EWhereUnknown, wc.Span,
				"`%s` is not a type parameter of `%s`", name, declName)
			continue
		}
		for _, b := range wc.Bounds {
			written := astTypePretty(b)
			nt := c.boundTrait(b)
			if nt == nil {
				c.bag.Error(diagnostics.EWhereUnknown, wc.Span,
					"the bound `%s` on `%s` in `%s` does not name a declared trait",
					written, name, declName)
				continue
			}
			key := name + ":" + nt.Name
			if prev, dup := seen[key]; dup {
				c.bag.Error(diagnostics.EWhereDup, wc.Span,
					"duplicate where predicate `%s: %s` in `%s`", name, nt.Name, declName)
				c.bag.Note(prev, "the same predicate is written here")
				continue
			}
			seen[key] = wc.Span
		}
	}
}
