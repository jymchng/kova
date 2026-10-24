package sema

import (
	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// User-defined error conversion (`From`).
//
// Kova programs may declare their own error types and their own conversions
// between them:
//
//	trait From[T] { fn from(v: T) -> Self; }
//
//	struct IoErr  { code: i32 }
//	struct AppErr { code: i32 }
//
//	impl From<IoErr> for AppErr {
//	    fn from(v: IoErr) -> Self { return AppErr { code: v.code + 100 }; }
//	}
//
// The `?` operator uses those declarations: when the inner Result's error type
// differs from the enclosing function's declared error type, the registered
// conversion is what the checker selects and what codegen actually calls, so
// the converted value really reaches the caller.
//
// This file owns the registry itself, its validation, and the lookup used by
// the checker. Codegen only needs the *Function to call plus the source and
// destination types (carried on TryExpr.Conv).

// fromTraitName is the name of the conversion trait recognised by the `?`
// operator.
const fromTraitName = "From"

// fromMethodName is the method an `impl From<X> for Y` must provide.
const fromMethodName = "from"

// FromImpl is one registered, well-formed
// `impl From<Src> for Dst { fn from(v: Src) -> Self }` conversion.
type FromImpl struct {
	// Src is the type of the value the conversion consumes (X).
	Src *Type
	// Dst is the type the conversion produces (Y, the impl's owner type).
	Dst *Type
	// Fn is the HIR function that performs the conversion. Codegen emits a
	// direct call to it, so its LLVMName must be set by resolveImplMethods.
	Fn *Function
	// Span is the source location of the impl's trait reference, used for
	// diagnostics.
	Span diagnostics.Span
	// Generic is true when the conversion was instantiated from a generic
	// `impl[T] From<T] for Dst` block by monomorphization at the `?` site,
	// rather than registered directly from a non-generic impl. Fn is then the
	// specialised `from` (its LLVMName carries the concrete source type).
	Generic bool
}

// genericFromImpl is one `impl[T] From<..> for ..` conversion whose source (or
// destination) mentions the impl's own type parameters, so it has no concrete
// source type to register up front:
//
//	impl[T] From<T> for AppErr { fn from(v: T) -> Self { .. } }
//
// Such a block is recorded here instead of in c.fromImpls. The `?` operator
// instantiates it with the concrete source type it actually sees (see
// instantiateGenericFrom), so `?` from an i32 error really calls a
// monomorphised AppErr::from(i32) instead of reporting that no conversion is
// declared.
type genericFromImpl struct {
	// Impl is the impl block the conversion comes from.
	Impl *Impl
	// Fn is the impl's un-instantiated `from` method.
	Fn *Function
	// SrcPat and DstPat are the conversion's source and destination patterns
	// with every type parameter of the impl bound to an opaque placeholder:
	// `T` and `.::AppErr` for `impl[T] From<T> for AppErr`, or `Vec<T>` and
	// `.::AppErr` for `impl[T] From<Vec<T>> for AppErr`. They are what the
	// concrete types at the `?` site are unified against.
	SrcPat *Type
	DstPat *Type
	// TraitArg and OwnerAST are the AST of the source type pattern and of the
	// implementing type, kept so the patterns can be *re-resolved* under the
	// concrete bindings found at the `?` site (`substType` alone does not
	// substitute inside a generic named type such as `Vec<T>`).
	TraitArg ast.Type
	OwnerAST ast.Type
	// ParamNames lists the impl's generic type parameters in the order
	// `from`'s GenericParams expects them, i.e. the order of the type
	// arguments handed to monomorphize.
	ParamNames []string
	// Mod is the module the impl was declared in; patterns are resolved with
	// that module current so its declarations are visible.
	Mod *Module
	// Span is the source location of the impl's trait reference, used for
	// diagnostics.
	Span diagnostics.Span
}

// buildFromImpls scans every module once for `impl From<...>` blocks, records
// the well-formed ones, and reports a compile-time error for each malformed
// one. Building the registry up front (rather than lazily on the first `?`)
// means a wrong `from` signature is diagnosed even in a program that never
// uses the `?` operator, and it means the `?` checker never has to guess.
//
// It must run after every module's struct/enum fields and impl methods have
// been resolved (see prepareModuleTypes), because it inspects resolved HIR
// types.
func (c *checker) buildFromImpls() {
	if c.fromImplsBuilt {
		return
	}
	c.fromImplsBuilt = true
	old := c.cur
	defer func() { c.cur = old }()
	for _, m := range c.prog.Modules {
		if m == nil {
			continue
		}
		c.cur = m
		for _, im := range m.Impls {
			c.registerFromImpl(im)
		}
	}
}

// registerFromImpl validates one impl block and, when it is well formed,
// appends it to c.fromImpls.
func (c *checker) registerFromImpl(im *Impl) {
	if im == nil || im.Decl == nil || im.Trait == nil || im.Trait.Name != fromTraitName {
		return
	}
	traitRef, _ := im.Decl.Trait.(*ast.NamedType)
	if traitRef == nil || im.Owner == nil {
		return
	}
	mod := c.cur
	// `From` takes exactly one type parameter: the type being converted from.
	if len(traitRef.Args) != 1 {
		c.bag.Error(diagnostics.EConv009, traitRef.Span(),
			"the `From` trait takes exactly 1 type argument, but this impl provides %d",
			len(traitRef.Args))
		return
	}
	// Generic impls (`impl[T] From<T> for AppErr`) have no concrete source
	// type before monomorphization, so they cannot go into c.fromImpls. They
	// are still usable by the `?` operator: the block is recorded - with its
	// source/destination patterns and its `from` signature checked - and the
	// conversion is instantiated for the concrete source type the `?` site
	// actually sees (see instantiateGenericFrom).
	if len(im.Owner.Generics) > 0 || len(im.Decl.Generics) > 0 {
		fn := c.findImplMethod(im, fromMethodName)
		if fn == nil {
			c.bag.Error(diagnostics.EConv007, traitRef.Span(),
				"`impl %s` must define a method `fn from(v: %s) -> %s` for the `?` operator to use it",
				astTypePretty(im.Decl.Trait), astTypePretty(traitRef.Args[0]), astTypePretty(im.Decl.Type))
			return
		}
		c.registerGenericFromImpl(mod, im, traitRef, fn)
		return
	}

	srcTy := c.resolveType(traitRef.Args[0])

	dstTy := c.namedType(im.Owner)
	if srcTy == nil || dstTy == nil {
		return
	}

	fn := c.findImplMethod(im, fromMethodName)
	if fn == nil {
		c.bag.Error(diagnostics.EConv008, traitRef.Span(),
			"`impl From<%s> for %s` must define a method `fn from(v: %s) -> %s`",
			srcTy, dstTy, srcTy, dstTy)
		return
	}
	if fn.Decl == nil {
		return
	}
	// The conversion must be a plain synchronous function: `?` calls it
	// directly, so anything else cannot be selected.
	if fn.IsAsync {
		c.bag.Error(diagnostics.EConv003, fn.Span, "`from` must not be an async function: the `?` operator calls it synchronously")
		return
	}
	params := nonSelfParams(fn.Decl)
	if len(params) != 1 {
		c.bag.Error(diagnostics.EConv005, fn.Span,
			"`from` must take exactly one parameter, but this impl's `from` takes %d",
			len(params))
		return
	}
	paramTy := c.resolveType(params[0].Type)
	if !typesIdentical(paramTy, srcTy) {
		c.bag.Error(diagnostics.EConv006, params[0].Span,
			"`from` takes %s, but this impl declares `From<%s>`",
			paramTy, srcTy)
		return
	}
	retTy := fn.InternalRet
	if retTy == nil {
		retTy = fn.RetType
	}
	if !typesIdentical(retTy, dstTy) {
		c.bag.Error(diagnostics.EConv004, fn.Span,
			"`from` must return the implementing type %s, but it returns %s",
			dstTy, retTy)
		return
	}
	if fn.LLVMName == "" {
		// Nothing to call at codegen time.
		return
	}
	c.fromImpls = append(c.fromImpls, &FromImpl{Src: srcTy, Dst: dstTy, Fn: fn, Span: traitRef.Span()})
}

// registerGenericFromImpl records an `impl[T] From<..> for ..` conversion so
// the `?` operator can instantiate it for the concrete source type it sees.
//
// A generic impl has no concrete source type before monomorphization, so it
// cannot be registered directly. Instead the block's source and destination
// *patterns* are resolved with each of the impl's type parameters bound to an
// opaque placeholder (`T` staying `T`, `Vec<T>` becoming `Vec<T>`), and the
// `from` signature is checked against those patterns right away - so a
// `from` that does not take the type the impl declares `From<..>` is still
// reported even in a program that never uses `?`, exactly like the
// non-generic path.
//
// The `?` site then unifies the source pattern with the concrete error type
// and re-resolves both patterns under those bindings
// (instantiateGenericFrom), which is what makes
//
//	impl[T] From[T] for AppErr { fn from(v: T) -> Self { .. } }
//
// usable from `?` with, say, an i32 error.
func (c *checker) registerGenericFromImpl(mod *Module, im *Impl, traitRef *ast.NamedType, fn *Function) {
	if fn.Decl == nil {
		return
	}
	params := nonSelfParams(fn.Decl)
	if len(params) != 1 {
		c.bag.Error(diagnostics.EConv005, fn.Span,
			"`from` must take exactly one parameter, but this impl's `from` takes %d",
			len(params))
		return
	}
	// Every generic parameter involved must be a type parameter: the
	// conversion is instantiated by deriving them from the concrete source
	// type, and a comptime value can never be derived from a type. Those
	// blocks keep the pre-existing behaviour (the `?` site reports that no
	// conversion is declared).
	env := make(map[string]*Type)
	var names []string
	for _, gp := range fn.GenericParams {
		if gp.IsComptimeValue {
			return
		}
		if _, seen := env[gp.Name]; seen {
			continue
		}
		env[gp.Name] = &Type{Kind: TypeTypeParam, Name: gp.Name, Size: 0, Align: 1}
		names = append(names, gp.Name)
	}
	if len(names) == 0 {
		return
	}
	oldCur, oldFn := c.cur, c.curFn
	c.cur, c.curFn = mod, fn
	c.pushTypeEnv(env)
	srcPat := c.resolveType(traitRef.Args[0])
	paramPat := c.resolveType(params[0].Type)
	c.popTypeEnv()
	c.cur, c.curFn = oldCur, oldFn
	if srcPat == nil || paramPat == nil {
		return
	}
	if !typesIdentical(paramPat, srcPat) {
		c.bag.Error(diagnostics.EConv006, params[0].Span,
			"`from` takes %s, but this impl declares `From<%s>`",
			astTypePretty(params[0].Type), astTypePretty(traitRef.Args[0]))
		return
	}
	gi := &genericFromImpl{
		Impl:       im,
		Fn:         fn,
		SrcPat:     srcPat,
		DstPat:     c.namedType(im.Owner),
		TraitArg:   traitRef.Args[0],
		OwnerAST:   im.Decl.Type,
		ParamNames: names,
		Mod:        mod,
		Span:       traitRef.Span(),
	}
	c.genericFromImpls = append(c.genericFromImpls, gi)
}

// instantiateGenericFrom tries to use one generic conversion for a concrete
// (src, dst) pair - one `?` operator with an inner error type `src` inside a
// function whose error type is `dst`.
//
// It reports:
//
//	conv     the conversion to call, when the impl applies and could be
//	         monomorphised;
//	srcOk    whether the impl's source pattern denotes exactly `src` (so the
//	         caller can tell "the program declares no conversion for this
//	         pair" from "the program declares a generic conversion that is
//	         not about this pair");
//	dstInst  the type the impl would produce, for the same diagnostic use.
//
// Instantiation failures are reported here, once per impl, because they are
// real declaration errors (a `from` that does not take, or does not return,
// the types the impl promises). The caller must not pile a second,
// misleading "no conversion is declared" message on top.
func (c *checker) instantiateGenericFrom(gi *genericFromImpl, src, dst *Type) (conv *FromImpl, srcOk bool, dstInst *Type) {
	if gi == nil || gi.SrcPat == nil || gi.DstPat == nil || src == nil || dst == nil {
		return nil, false, nil
	}
	// Bind the impl's type parameters by matching the source pattern against
	// the concrete source type: `T` := i32 for `From<T>`, T := i32 for
	// `From<Vec<T>>` against a `Vec<i32>` source.
	inferred := make(map[string]*Type)
	if !bindGenericPattern(gi.SrcPat, src, inferred) {
		return nil, false, nil
	}
	typeArgs := make([]*Type, 0, len(gi.ParamNames))
	for _, n := range gi.ParamNames {
		t := inferred[n]
		if t == nil || t.Kind == TypeTypeParam {
			// Not every parameter is determined by the source type (e.g.
			// `impl[T] From<i32> for Wrapper[T]`): nothing to instantiate.
			return nil, false, nil
		}
		typeArgs = append(typeArgs, t)
	}
	// Re-resolve both patterns with the concrete bindings. Substituting into
	// the resolved patterns is not enough - a generic named type such as
	// `Vec<T>` keeps its unresolved argument - so the AST is resolved again
	// with the binding in the type env, in the module that declared the impl.
	oldCur, oldFn := c.cur, c.curFn
	c.cur, c.curFn = gi.Mod, gi.Fn
	c.pushTypeEnv(inferred)
	srcInst := c.resolveType(gi.TraitArg)
	dstInst = c.resolveType(gi.OwnerAST)
	c.popTypeEnv()
	c.cur, c.curFn = oldCur, oldFn
	if !typesIdentical(srcInst, src) {
		// The pattern does not denote this source type (e.g. the unification
		// bound `T` inconsistently through a composite pattern).
		return nil, false, nil
	}
	if !typesIdentical(dstInst, dst) {
		// A generic conversion exists for this source type, but it produces a
		// different destination type.
		return nil, true, dstInst
	}
	// Monomorphise the `from` for these type arguments. `Self` in its
	// signature must resolve to the implementing type, which is what the
	// temporary c.curFn provides.
	savedFn := c.curFn
	c.curFn = gi.Fn
	spec := c.monomorphize(gi.Fn, typeArgs)
	c.curFn = savedFn
	if spec == nil {
		c.reportGenericFromFailure(gi, diagnostics.EConv010,
			"the generic conversion `impl %s` cannot be instantiated for the source type %s",
			astTypePretty(gi.Impl.Decl.Trait), src)
		return nil, true, dstInst
	}
	if len(spec.Params) != 1 || !typesIdentical(spec.Params[0].Type, src) {
		c.reportGenericFromFailure(gi, diagnostics.EConv011,
			"`from` must take %s, but this impl's `from` takes %s",
			src, firstParamType(spec))
		return nil, true, dstInst
	}
	retTy := spec.InternalRet
	if retTy == nil {
		retTy = spec.RetType
	}
	if !typesIdentical(retTy, dst) {
		c.reportGenericFromFailure(gi, diagnostics.EConv012,
			"`from` must return the implementing type %s, but it returns %s",
			dst, retTy)
		return nil, true, dstInst
	}
	if spec.LLVMName == "" {
		c.reportGenericFromFailure(gi, diagnostics.EConv013,
			"the generic conversion `impl %s` could not be given a callable symbol",
			astTypePretty(gi.Impl.Decl.Trait))
		return nil, true, dstInst
	}
	return &FromImpl{Src: src, Dst: dst, Fn: spec, Span: gi.Span, Generic: true}, true, dstInst
}

// bindGenericPattern binds the type parameters inside a conversion's source
// pattern to the parts of the concrete source type they stand for: `T` := i32
// for `From<T>`, and T := i32 for `From<Vec<T>>` given a `Vec<i32>` source.
// It reports false when the pattern and the type do not have the same shape, or
// when one parameter would need two different bindings.
func bindGenericPattern(pat, arg *Type, bind map[string]*Type) bool {
	if pat == nil || arg == nil {
		return pat == arg
	}
	if pat.Kind == TypeTypeParam {
		if prev, ok := bind[pat.Name]; ok {
			return typesIdentical(prev, arg)
		}
		bind[pat.Name] = arg
		return true
	}
	if pat.Kind != arg.Kind {
		return false
	}
	switch pat.Kind {
	case TypeRef, TypePtr:
		return bindGenericPattern(pat.Elem, arg.Elem, bind)
	case TypeArray, TypeSlice, TypeVec, TypeOption:
		return bindGenericPattern(pat.Elem, arg.Elem, bind)
	case TypeResult, TypeHashMap, TypeSet:
		return bindGenericPattern(pat.Elem, arg.Elem, bind) &&
			bindGenericPattern(pat.Output, arg.Output, bind)
	case TypeTuple:
		if len(pat.Fields) != len(arg.Fields) {
			return false
		}
		for i := range pat.Fields {
			if !bindGenericPattern(pat.Fields[i].Type, arg.Fields[i].Type, bind) {
				return false
			}
		}
		return true
	case TypeStruct, TypeEnum:
		if pat.Named == nil || arg.Named == nil || pat.Named != arg.Named {
			return false
		}
		if len(pat.Fields) != len(arg.Fields) {
			return false
		}
		for i := range pat.Fields {
			if !bindGenericPattern(pat.Fields[i].Type, arg.Fields[i].Type, bind) {
				return false
			}
		}
		return true
	case TypeFn, TypeClosure:
		if len(pat.Params) != len(arg.Params) {
			return false
		}
		for i := range pat.Params {
			if !bindGenericPattern(pat.Params[i], arg.Params[i], bind) {
				return false
			}
		}
		return bindGenericPattern(pat.Ret, arg.Ret, bind)
	}
	return typesIdentical(pat, arg)
}

// reportGenericFromFailure emits one diagnostic per generic conversion, so a
// declaration error found while instantiating a conversion is reported once
// even when several `?` operators need it.
func (c *checker) reportGenericFromFailure(gi *genericFromImpl, code diagnostics.Code, format string, args ...any) {
	if gi == nil || gi.Impl == nil {
		return
	}
	if c.genericFromReported == nil {
		c.genericFromReported = make(map[*Impl]bool)
	}
	if c.genericFromReported[gi.Impl] {
		return
	}
	c.genericFromReported[gi.Impl] = true
	c.bag.Error(code, gi.Span, format, args...)
}

// firstParamType renders a specialised function's first parameter type for a
// diagnostic, tolerating a signature the instantiation could not build.
func firstParamType(fn *Function) any {
	if fn == nil || len(fn.Params) == 0 || fn.Params[0] == nil {
		return "(none)"
	}
	return fn.Params[0].Type
}

// findImplMethod returns the impl's HIR method with the given name, if any.
func (c *checker) findImplMethod(im *Impl, name string) *Function {
	for _, f := range im.Methods {
		if f != nil && f.Name == name {
			return f
		}
	}
	return nil
}

// findFromConversions returns every registered conversion that converts
// exactly `src` into exactly `dst`. A result with more than one entry means
// the user declared conflicting conversions and the `?` site is ambiguous.
func (c *checker) findFromConversions(src, dst *Type) []*FromImpl {
	var out []*FromImpl
	for _, fi := range c.fromImpls {
		if typesIdentical(fi.Src, src) && typesIdentical(fi.Dst, dst) {
			out = append(out, fi)
		}
	}
	return out
}

// selectFromConversion picks the conversion the `?` operator must call to turn
// an inner error of type `src` into the enclosing function's error type `dst`,
// and reports the diagnostic when there is none (or when several match).
//
// A directly declared `impl From<src> for dst` always wins. Only when the
// program declares no such conversion are the generic impls tried: each
// `impl[T] From[..] for ..` whose source pattern denotes `src` is instantiated
// (monomorphised) and, if it really produces `dst`, used. This is what makes
//
//	impl[T] From[T] for AppErr { fn from(v: T) -> Self { .. } }
//
// a working conversion for every concrete source type instead of leaving the
// `?` operator to claim that no conversion is declared.
func (c *checker) selectFromConversion(src, dst *Type, at diagnostics.Span) *FromImpl {
	matches := c.findFromConversions(src, dst)
	// rejected is set when a generic conversion really does describe this
	// (src, dst) pair but could not be instantiated; the specific reason is
	// reported by instantiateGenericFrom, so the generic message below would
	// only be misleading noise.
	rejected := false
	// hintDst/hintCount describe a generic conversion that consumes exactly
	// this source type but produces a different error type: worth a note,
	// because the user's impl looks like it was meant to apply.
	var hintDst *Type
	hintCount := 0
	if len(matches) == 0 {
		for _, gi := range c.genericFromImpls {
			conv, srcOk, dstInst := c.instantiateGenericFrom(gi, src, dst)
			if !srcOk {
				continue
			}
			if conv != nil {
				matches = append(matches, conv)
				continue
			}
			if dstInst != nil && typesIdentical(dstInst, dst) {
				rejected = true
				continue
			}
			hintDst = dstInst
			hintCount++
		}
	}
	switch len(matches) {
	case 0:
		if rejected {
			return nil
		}
		c.bag.Error(diagnostics.EConv002, at,
			"? operator error type %s does not match the enclosing function's error type %s and no `impl From<%s> for %s` conversion is declared",
			src, dst, src, dst)
		if hintCount == 1 && hintDst != nil {
			c.bag.Note(at,
				"the generic conversion declared for %s converts it into %s, not into %s",
				src, hintDst, dst)
		}
		return nil
	case 1:
		return matches[0]
	default:
		c.bag.Error(diagnostics.EConv001, at,
			"? operator error conversion from %s to %s is ambiguous: %d `impl From` conversions match",
			src, dst, len(matches))
		return nil
	}
}

// typesIdentical reports whether two types denote the same type. Unlike plain
// pointer identity it compares named types by their mangled path, because the
// checker materialises a fresh *Type wrapper every time it resolves a named
// type (`c.namedType`). Composite built-ins are compared recursively so that
// `Option<T>`/`Result<T, E>`/`Vec<T>` arguments are matched structurally.
func typesIdentical(a, b *Type) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a == b {
		return true
	}
	if a.Kind != b.Kind {
		return false
	}
	switch a.Kind {
	case TypeResult:
		return typesIdentical(a.Elem, b.Elem) && typesIdentical(a.Output, b.Output)
	case TypeOption, TypeVec, TypeSlice, TypeArray:
		return typesIdentical(a.Elem, b.Elem)
	case TypeHashMap, TypeSet:
		return typesIdentical(a.Elem, b.Elem) && typesIdentical(a.Output, b.Output)
	case TypeRef, TypePtr:
		return a.IsMut == b.IsMut && typesIdentical(a.Elem, b.Elem)
	case TypeTuple:
		if len(a.Fields) != len(b.Fields) {
			return false
		}
		for i := range a.Fields {
			if !typesIdentical(a.Fields[i].Type, b.Fields[i].Type) {
				return false
			}
		}
		return true
	case TypeFn, TypeClosure:
		if len(a.Params) != len(b.Params) {
			return false
		}
		for i := range a.Params {
			if !typesIdentical(a.Params[i], b.Params[i]) {
				return false
			}
		}
		return typesIdentical(a.Ret, b.Ret)
	case TypeTraitObj:
		return a.Trait == b.Trait
	}
	if a.Named != nil && b.Named != nil {
		if a.Named == b.Named {
			return true
		}
		// Two instantiations of the same generic type carry the same Path only
		// when their type arguments match, because monomorphization appends a
		// `$<args>` suffix to the path.
		return a.Path != "" && a.Path == b.Path
	}
	return a == b
}
