package sema

import (
	"strings"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Static impl-method overload resolution.
//
// `Symbols.Functions[Owner::method]` is a single, name-keyed slot, so when
// several impls of one trait for one owner type declare a method of the same
// name -- for example
//
//	impl Conv[A] for C { fn conv(v: A) -> i32 { ... } }
//	impl Conv[B] for C { fn conv(v: B) -> i32 { ... } }
//
// the last-registered impl overwrote the earlier one and every static call
// `C::conv(x)` was dispatched to it, regardless of `x`'s type. That made
// `C::conv(A { x: 10 })` silently run the `Conv[B]` conversion. The impl
// mangling fix (each impl method's LLVM symbol now includes the trait's type
// arguments) made the program *build*, so the wrong dispatch was observable
// rather than merely being unreachable behind an llc error.
//
// resolveImplMethods now also records every candidate method under
// Symbols.MethodImpls. When a static call site names a method that has more
// than one candidate, this file selects the candidate whose declared parameter
// types accept the argument types, and reports a real source-spanned diagnostic
// when that selection is ambiguous or matches nothing -- instead of silently
// running whichever impl was registered last.

// registerImplMethodCandidate records f as a candidate for the static-call keys
// `Owner::method` (path) and `method`'s short owner form (shortPath). The two
// keys coincide for a root-module owner; the pointer-equality guard keeps f
// from being recorded twice in that case.
func (c *checker) registerImplMethodCandidate(path, shortPath string, f *Function) {
	if c.prog.Symbols.MethodImpls == nil {
		c.prog.Symbols.MethodImpls = make(map[string][]*Function)
	}
	for _, key := range []string{path, shortPath} {
		if key == "" {
			continue
		}
		dup := false
		for _, g := range c.prog.Symbols.MethodImpls[key] {
			if g == f {
				dup = true
				break
			}
		}
		if !dup {
			c.prog.Symbols.MethodImpls[key] = append(c.prog.Symbols.MethodImpls[key], f)
		}
	}
}

// inherentImplMethods returns the candidates that come from an inherent impl
// (an `impl Owner { ... }` block, which implements no trait), in order. An
// inherent method of a given name on an owner takes priority over any
// trait-impl method of the same name at a static call site (see
// tryResolveOverloadedStaticCall).
func inherentImplMethods(cands []*Function) []*Function {
	var out []*Function
	for _, fn := range cands {
		if fn != nil && fn.Impl != nil && fn.Impl.Decl != nil && fn.Impl.Decl.Trait == nil {
			out = append(out, fn)
		}
	}
	return out
}

// implMethodParamTypes resolves the declared, non-self parameter types of a
// non-generic impl method. A nil result means the signature cannot be resolved
// without diagnostics (for instance an unbound generic parameter of a generic
// impl), so the method cannot take part in argument-directed resolution; the
// speculative resolve in that case is rewound.
func (c *checker) implMethodParamTypes(fn *Function) []*Type {
	params := nonSelfParams(fn.Decl)
	out := make([]*Type, len(params))
	for i, p := range params {
		if p.Type == nil {
			return nil
		}
		snap := len(c.bag.All())
		t := c.resolveType(p.Type)
		if len(c.bag.All()) != snap {
			c.bag.DiscardAfter(snap)
			return nil
		}
		out[i] = t
	}
	return out
}

// implCandidateName renders a candidate's signature for diagnostics, e.g.
// "C::conv(A)". implLabel identifies which impl the candidate comes from (see
// implCandidateLabel); it is appended in brackets so that two candidates whose
// declared parameter types render identically - `impl Conv[A] for C` and
// `impl Conv[B] for C` both declaring `fn conv(v: A)` - are still
// distinguishable in the diagnostic.
func implCandidateName(fullPath string, paramTypes []*Type, implLabel string) string {
	parts := make([]string, len(paramTypes))
	for i, t := range paramTypes {
		if t == nil {
			parts[i] = "?"
		} else {
			parts[i] = t.String()
		}
	}
	name := fullPath + "(" + strings.Join(parts, ", ") + ")"
	if implLabel != "" {
		name += " [" + implLabel + "]"
	}
	return name
}

// implCandidateLabel renders which impl a static-call candidate comes from, as
// the source spelling of the implemented trait with its type arguments
// ("Conv[A]" for `impl Conv[A] for C`, "From[IoErr]" for `impl From<IoErr> for
// AppErr`).
//
// The declared parameter types alone do not always identify a candidate: two
// impls of one trait for one owner type may declare the same method with the
// same parameter type and differ only in the trait's type arguments, in which
// case their rendered signatures are byte-identical. A duplicate (trait, owner)
// pair is rejected as a conflicting impl, so this label is what tells the user
// which two impl methods collide. An inherent impl implements no trait, so it
// is labelled "inherent".
func implCandidateLabel(fn *Function) string {
	if fn == nil || fn.Impl == nil || fn.Impl.Decl == nil {
		return ""
	}
	if fn.Impl.Decl.Trait == nil {
		return "inherent"
	}
	if key := astTypeKey(fn.Impl.Decl.Trait, 0); key != "" && key != "?" {
		return key
	}
	return "inherent"
}

// argsMatchImplParams reports whether every argument type is assignable to the
// matching declared parameter type. A nil argument type (its expression could
// not be typed) never matches.
func (c *checker) argsMatchImplParams(argTys, params []*Type) bool {
	if len(argTys) != len(params) {
		return false
	}
	for i := range argTys {
		if argTys[i] == nil {
			return false
		}
		if !c.assignable(argTys[i], params[i]) {
			return false
		}
	}
	return true
}

// tryResolveOverloadedStaticCall resolves a static call `Owner::method(args)`
// whose `Owner::method` key names more than one impl method, by matching the
// argument types against each candidate's declared parameter types.
//
// It returns (expr, true) when it produced a call or reported an error, and
// (nil, false) when the overload is out of scope (fewer than two candidates,
// named arguments, no arity-compatible non-generic candidate, or an argument
// that does not type-check) so the caller can fall back to the ordinary
// single-symbol resolution.
func (c *checker) tryResolveOverloadedStaticCall(v *ast.CallExpr, id *ast.Ident, name, fullPath string) (Expr, bool) {
	cands := c.prog.Symbols.MethodImpls[fullPath]
	if len(cands) < 2 {
		return nil, false
	}
	// An inherent (non-trait) method of this name on the owner takes priority
	// over any trait-impl method of the same name, matching Rust: with both
	// `impl C { fn conv(v: A) -> i32 }` and
	// `impl Conv[A] for C { fn conv(v: A) -> i32 }`, `C::conv(A { x: 10 })`
	// runs the inherent method. Both declare the same parameter type, so
	// argument-type matching alone would reject the call as ambiguous.
	//
	// The inherent method is selected here rather than by declining the
	// overload (returning false), because Symbols.Functions[fullPath] holds
	// whichever impl was registered last - which may be the trait impl - so
	// falling back to it would dispatch by declaration order.
	if inherent := inherentImplMethods(cands); len(inherent) > 0 {
		if len(inherent) == 1 {
			fn := inherent[0]
			c.validateParamDefaults(fn, fn.Decl)
			params := nonSelfParams(fn.Decl)
			var args []Expr
			if len(v.RawArgs) > 0 {
				args = c.bindCallArgs(v.RawArgs, params, v.S, name)
			} else {
				args = c.checkArgs(v.Args, fn.Decl)
			}
			return &CallExpr{SpanV: v.S, Callee: fn, Args: args, Ty: fn.RetType}, true
		}
		// Several inherent methods of one name: select among them by argument
		// type, never falling back to a trait impl.
		cands = inherent
	}
	// Named arguments bind by parameter name, not position, so a positional
	// source-order comparison is not meaningful for them.
	for _, a := range v.RawArgs {
		if a.Name != "" {
			return nil, false
		}
	}
	nargs := len(v.Args)

	// Learn the argument types with a read-only probe. Any diagnostic the probe
	// produces is discarded, because the real argument binding below reports it
	// exactly once against the selected signature.
	snap := len(c.bag.All())
	argTys := make([]*Type, nargs)
	for i, a := range v.Args {
		e := c.checkExpr(a)
		if e != nil {
			argTys[i] = e.Type()
		}
	}
	if len(c.bag.All()) != snap {
		c.bag.DiscardAfter(snap)
		return nil, false
	}

	type candInfo struct {
		fn     *Function
		params []*Type
	}
	// Candidates that can in principle bind this call: non-generic (their
	// signature can be compared without instantiation) with a resolvable
	// parameter list of the same arity.
	var arityOK []candInfo
	for _, fn := range cands {
		if fn.IsGeneric {
			continue
		}
		pts := c.implMethodParamTypes(fn)
		if pts == nil || len(pts) != nargs {
			continue
		}
		arityOK = append(arityOK, candInfo{fn: fn, params: pts})
	}
	if len(arityOK) == 0 {
		return nil, false
	}

	var matches []candInfo
	for _, ci := range arityOK {
		if c.argsMatchImplParams(argTys, ci.params) {
			matches = append(matches, ci)
		}
	}

	if len(matches) == 1 {
		fn := matches[0].fn
		c.validateParamDefaults(fn, fn.Decl)
		params := nonSelfParams(fn.Decl)
		var args []Expr
		if len(v.RawArgs) > 0 {
			args = c.bindCallArgs(v.RawArgs, params, v.S, name)
		} else {
			args = c.checkArgs(v.Args, fn.Decl)
		}
		return &CallExpr{SpanV: v.S, Callee: fn, Args: args, Ty: fn.RetType}, true
	}

	if len(matches) > 1 {
		names := make([]string, len(matches))
		for i, m := range matches {
			names[i] = implCandidateName(fullPath, m.params, implCandidateLabel(m.fn))
		}
		c.bag.Error(diagnostics.ECall068, v.S,
			"ambiguous call to %s: %d impl methods accept the argument types (%s); the arguments do not select one",
			fullPath, len(matches), strings.Join(names, ", "))
		return &UnitLit{SpanV: v.S}, true
	}

	// No candidate accepts the arguments. Name the argument types and the
	// signatures that were considered, so the fix (pass the right type, or add
	// the missing impl) is clear.
	argNames := make([]string, len(argTys))
	for i, t := range argTys {
		if t == nil {
			argNames[i] = "?"
		} else {
			argNames[i] = t.String()
		}
	}
	names := make([]string, len(arityOK))
	for i, ci := range arityOK {
		names[i] = implCandidateName(fullPath, ci.params, implCandidateLabel(ci.fn))
	}
	c.bag.Error(diagnostics.ECall097, v.S,
		"no impl method %s matches the argument types (%s); candidates are %s",
		fullPath, strings.Join(argNames, ", "), strings.Join(names, ", "))
	return &UnitLit{SpanV: v.S}, true
}
