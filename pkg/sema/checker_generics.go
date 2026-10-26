package sema

import (
	"strings"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// genericArityOf returns how many explicit type arguments and how many explicit
// compile-time value arguments a generic declaration takes, in the order a
// turbofish supplies them: type arguments fill the type parameters, value
// arguments fill the comptime parameters, each in declaration order.
//
// Parameters are counted by *distinct name*. A method of a generic impl carries
// the impl's parameters merged into its own GenericParams, and the resolver can
// leave a name there twice (`impl[T] Wrapper[T] { fn peek() }` yields
// `[T, T]`). Monomorphization is indifferent to that - it builds the type
// environment by name, so the second binding simply overwrites the first - but
// a raw len() would claim the method takes two type arguments and reject the
// one-argument turbofish that `Wrapper::peek[i32]()` legitimately writes. What a
// turbofish supplies is one argument per parameter *name*, so that is what is
// counted here.
func genericArityOf(fn *Function) (wantTypes, wantValues int, variadic bool) {
	genericParams := fn.GenericParams
	if len(genericParams) == 0 && fn.Decl != nil {
		genericParams = fn.Decl.Generics
	}
	seen := make(map[string]bool, len(genericParams))
	for _, gp := range genericParams {
		if seen[gp.Name] {
			continue
		}
		seen[gp.Name] = true
		// An infer-only parameter cannot be written at a call site at all, so it
		// never occupies a turbofish slot: `fn process[T, infer U](..)` is
		// correctly called as `process[i32](..)`.
		if gp.InferOnly {
			continue
		}
		// A variadic parameter absorbs zero or more type arguments, so it has no
		// fixed slot either; it turns the count into a lower bound.
		if gp.IsVariadic {
			variadic = true
			continue
		}
		if gp.IsComptimeValue {
			wantValues++
			continue
		}
		wantTypes++
	}
	return wantTypes, wantValues, variadic
}

// checkTurbofishArity reports E-GENERIC-ARITY when a generic call supplies the
// wrong number of explicit arguments, and reports whether the call may be
// instantiated.
//
// Before this check the function path had no arity test at all, unlike the
// struct and enum paths (E-CALL-101, E-ENUM-010). Too few type arguments left
// the remaining type parameters unbound, and the instantiated signature was
// then resolved with a `B` still in it, which surfaced as
// `:0:0: error[E-TYPE-039]: unknown type B` - an internal type error at no
// source location, blaming a parameter the caller had written correctly. Too
// many arguments were silently discarded, so `id[i32, i64](1)` type-checked and
// the extra argument disappeared. Both are the same authoring mistake - the
// turbofish does not describe this declaration - so both are answered here,
// once, before monomorphization can turn one mistake into a cascade of
// diagnostics about types the caller never wrote.
func (c *checker) checkTurbofishArity(fn *Function, name string, gotTypes, gotValues int, span diagnostics.Span) bool {
	wantTypes, wantValues, variadic := genericArityOf(fn)
	// A declaration whose parameters cannot be enumerated cannot be judged;
	// monomorphization reports whatever it then finds, as before.
	if wantTypes == 0 && wantValues == 0 && !variadic {
		return true
	}
	// Every ordinary parameter occupies exactly one slot, but `[...T]` absorbs
	// zero or more, which makes the count a lower bound rather than an equality.
	wrongTypes := gotTypes != wantTypes
	if variadic {
		wrongTypes = gotTypes < wantTypes
	}
	if wrongTypes {
		if variadic {
			c.bag.Error(diagnostics.EGenericArity, span,
				"generic function `%s` expects at least %d type argument(s), got %d", name, wantTypes, gotTypes)
		} else {
			c.bag.Error(diagnostics.EGenericArity, span,
				"generic function `%s` expects %d type argument(s), got %d", name, wantTypes, gotTypes)
		}
		return false
	}
	if gotValues != wantValues {
		c.bag.Error(diagnostics.EGenericArity, span,
			"generic function `%s` expects %d compile-time value argument(s), got %d", name, wantValues, gotValues)
		return false
	}
	return true
}

// inferTypeArgs infers the concrete type arguments for a generic function
// by matching the declared param types (which contain TypeTypeParam) against
// the actual argument types. Returns nil if inference fails for any param.
func (c *checker) inferTypeArgs(fn *Function, args []Expr) []*Type {
	// Build the type env with fresh TypeTypeParam entries for each generic
	// param, so resolveType can resolve them.
	// Use GenericParams which works for both free fns and impl methods.
	genericParams := fn.GenericParams
	if len(genericParams) == 0 && fn.Decl != nil {
		genericParams = fn.Decl.Generics
	}
	env := make(map[string]*Type)
	for _, gp := range genericParams {
		// A comptime/const value parameter is not a type: binding it to a
		// TypeTypeParam would make resolveType treat `[T; N]`'s `N` as a
		// type and inference could never satisfy it. Its value is inferred
		// separately (inferComptimeArgs) from the argument's array length.
		if gp.IsComptimeValue {
			continue
		}
		env[gp.Name] = &Type{Kind: TypeTypeParam, Name: gp.Name, Size: 0, Align: 1}
	}
	// Resolve param types from the AST decl using this env.
	c.pushTypeEnv(env)
	defer c.popTypeEnv()
	var paramTypes []*Type
	for _, p := range fn.Decl.Params {
		if p.IsSelf || p.IsRefSelf {
			continue
		}
		pt := c.prog.Types.Unit
		if p.Type != nil {
			pt = c.resolveType(p.Type)
		}
		paramTypes = append(paramTypes, pt)
	}
	// Unify each param type with the corresponding arg type.
	inferred := make(map[string]*Type)
	for i, pt := range paramTypes {
		if i >= len(args) {
			return nil
		}
		argTy := args[i].Type()
		if argTy == nil {
			argTy = c.prog.Types.Unit
		}
		c.unifyTypes(pt, argTy, env, inferred)
	}
	// Collect results in declaration order.
	var result []*Type
	for _, gp := range genericParams {
		// A const value parameter carries no type argument; its value is
		// inferred from the argument's array length instead.
		if gp.IsComptimeValue {
			continue
		}
		if t, ok := inferred[gp.Name]; ok && t != nil && t.Kind != TypeTypeParam {
			result = append(result, t)
		} else {
			return nil // failed to infer this param
		}
	}
	// A function whose only generic parameters are const values has no
	// type argument to report, but inference still succeeded: return an
	// empty non-nil slice so the caller does not read it as failure.
	if result == nil {
		result = []*Type{}
	}
	return result
}

// unifyTypes walks the param type and arg type in parallel, binding any
// TypeTypeParam found in the param type to the corresponding sub-type
// from the arg type. Results are stored in `inferred`.
func (c *checker) unifyTypes(paramTy, argTy *Type, env map[string]*Type, inferred map[string]*Type) {
	if paramTy == nil || argTy == nil {
		return
	}
	if paramTy.Kind == TypeTypeParam {
		// Bind this type param to the arg type (if not already bound).
		name := paramTy.Name
		if existing, ok := inferred[name]; ok {
			// Already bound; verify consistency (v1: just keep the first)
			_ = existing
		} else {
			inferred[name] = argTy
		}
		return
	}
	// Recurse into composite types
	switch paramTy.Kind {
	case TypeRef, TypePtr:
		c.unifyTypes(paramTy.Elem, argTy.Elem, env, inferred)
	case TypeArray:
		c.unifyTypes(paramTy.Elem, argTy.Elem, env, inferred)
	case TypeSlice:
		c.unifyTypes(paramTy.Elem, argTy.Elem, env, inferred)
	case TypeTuple:
		for i, pf := range paramTy.Fields {
			if i < len(argTy.Fields) {
				c.unifyTypes(pf.Type, argTy.Fields[i].Type, env, inferred)
			}
		}
	case TypeStruct:
		// Even when both types share the same Named back-ref, we must
		// recurse into fields to infer type params (the param type's fields
		// may contain TypeTypeParam from a generic struct).
		for i, pf := range paramTy.Fields {
			if i < len(argTy.Fields) {
				c.unifyTypes(pf.Type, argTy.Fields[i].Type, env, inferred)
			}
		}
	case TypeFn:
		for i, pt := range paramTy.Params {
			if i < len(argTy.Params) {
				c.unifyTypes(pt, argTy.Params[i], env, inferred)
			}
		}
		c.unifyTypes(paramTy.Ret, argTy.Ret, env, inferred)
	}
}

// monomorphize creates (or retrieves from cache) a specialized version of
// a generic function with the given concrete type arguments. The resulting
// Function has a mangled name and is added to the program's function list
// for codegen.
func (c *checker) monomorphize(fn *Function, typeArgs []*Type) *Function {
	if len(typeArgs) == 0 && !fn.IsGeneric {
		return fn
	}
	key := monoKey(fn, typeArgs)
	if cached, ok := c.monoCache[key]; ok {
		return cached
	}
	// Build the type env: map each generic param name to its concrete type.
	// Use GenericParams which works for both free fns and impl methods.
	genericParams := fn.GenericParams
	if len(genericParams) == 0 && fn.Decl != nil {
		genericParams = fn.Decl.Generics
	}
	env := make(map[string]*Type)
	for i, gp := range genericParams {
		if i < len(typeArgs) {
			env[gp.Name] = typeArgs[i]
		}
	}
	// The type parameters are bound now, so the declaration's bounds finally have
	// arguments to judge (PRD p3-01 section 8: predicates are checked at
	// instantiation).
	c.checkBoundsAtInstantiation(fn, env)
	// Create a new Function with mangled name.
	mangled := mangleMono(fn, typeArgs)
	spec := &Function{
		Name:       fn.Name,
		Path:       fn.Path + "$" + typeArgSuffix(typeArgs),
		Visibility: fn.Visibility,
		IsAsync:    fn.IsAsync,
		IsMethod:   fn.IsMethod,
		Owner:      fn.Owner,
		Impl:       fn.Impl,
		Attrs:      fn.Attrs,
		Span:       fn.Span,
		Decl:       fn.Decl,
		LLVMName:   mangled,
	}
	// Resolve receiver type with substitution (for methods on generic structs).
	// `curSelfTy` is cleared for the duration of this monomorphization so that
	// `Self` can never leak in from the context that triggered it; a method of
	// an impl re-establishes it below with its own monomorphised owner.
	oldSelfTy := c.curSelfTy
	c.curSelfTy = nil
	if fn.IsMethod && fn.Impl != nil {
		// Build the receiver type from the impl's owner, monomorphized.
		ownerType := c.namedType(fn.Impl.Owner)
		// If the owner is generic, substitute its type params.
		if len(fn.Impl.Owner.Generics) > 0 {
			// Build a monomorphized owner type via substType on the namedType.
			// We use the env directly: the owner's type params have the same
			// names as the impl's generic params (e.g. impl Stack[T] -> T).
			ownerType = c.substNamedType(ownerType, env)
		}
		// `Self` in the declared return or parameter types denotes this
		// monomorphised owner, exactly as it denotes the receiver type.
		c.curSelfTy = ownerType
		// Find the self param in the AST decl
		for _, p := range fn.Decl.Params {
			if p.IsSelf || p.IsRefSelf {
				selfType := ownerType
				if p.IsRefSelf {
					selfType = &Type{Kind: TypeRef, Elem: selfType, IsMut: p.IsMutSelf, Size: 8, Align: 8}
				}
				spec.Receiver = &LocalVar{Name: "self", Type: selfType, IsMut: p.IsMutSelf, Span: p.Span}
				break
			}
		}
	}
	// Resolve param types from the AST decl (with substitution via env).
	c.pushTypeEnv(env)
	for _, p := range fn.Decl.Params {
		if p.IsSelf || p.IsRefSelf {
			// Receiver is handled separately
			continue
		}
		pt := c.prog.Types.Unit
		if p.Type != nil {
			pt = c.resolveType(p.Type)
		}
		spec.Params = append(spec.Params, &LocalVar{
			Name: p.Name,
			Type: pt,
			Span: p.Span,
		})
	}
	c.popTypeEnv()
	// Resolve return type from the AST decl (with substitution via env).
	c.pushTypeEnv(env)
	if fn.Decl.RetType != nil {
		spec.InternalRet = c.resolveType(fn.Decl.RetType)
	} else {
		spec.InternalRet = c.prog.Types.Unit
	}
	c.popTypeEnv()
	if spec.IsAsync {
		spec.RetType = c.prog.Types.makeFuture(spec.InternalRet)
	} else {
		spec.RetType = spec.InternalRet
	}
	// Cache before checking to handle recursive generic calls.
	c.monoCache[key] = spec
	// Check the body with the type env pushed.
	// Save/restore the current scope and function context, since
	// checkFunctionBody overwrites them.
	oldScope := c.scope
	oldFn := c.curFn
	c.pushTypeEnv(env)
	c.checkFunctionBody(spec)
	c.popTypeEnv()
	c.scope = oldScope
	c.curFn = oldFn
	c.curSelfTy = oldSelfTy
	// Re-evaluate HasAwaits now that we have a concrete body.
	if spec.IsAsync {
		spec.HasAwaits = blockHasRealAwait(spec.Body)
		if !spec.HasAwaits {
			spec.RetType = spec.InternalRet
		}
	}
	// Add to program's function list for codegen.
	c.prog.Symbols.Functions[spec.Path] = spec
	if c.cur != nil {
		c.cur.Functions = append(c.cur.Functions, spec)
	}
	return spec
}

// monomorphizeWithComptime is like monomorphize but also pushes comptime
// values into the type env. This is used for functions with comptime value
// parameters (e.g. `fn scale[comptime factor: i32](value: i32) -> i32`).
// The comptimeValues map carries the concrete values for each comptime param.
func (c *checker) monomorphizeWithComptime(fn *Function, typeArgs []*Type, comptimeValues map[string]int64) *Function {
	// For now, if there are no comptime values, fall through to regular monomorphize.
	if len(comptimeValues) == 0 {
		return c.monomorphize(fn, typeArgs)
	}
	// Build a key that includes both type args and comptime values.
	key := monoKey(fn, typeArgs)
	for _, gp := range fn.GenericParams {
		if gp.IsComptimeValue {
			if v, ok := comptimeValues[gp.Name]; ok {
				key += "_" + gp.Name + "_" + itoa(int(v))
			}
		}
	}
	if cached, ok := c.monoCache[key]; ok {
		return cached
	}
	// Build the type env.
	genericParams := fn.GenericParams
	if len(genericParams) == 0 && fn.Decl != nil {
		genericParams = fn.Decl.Generics
	}
	env := make(map[string]*Type)
	typeArgIdx := 0
	for _, gp := range genericParams {
		if gp.IsComptimeValue {
			// Comptime value params don't go in the type env.
			continue
		}
		if typeArgIdx < len(typeArgs) {
			env[gp.Name] = typeArgs[typeArgIdx]
			typeArgIdx++
		}
	}
	// Same bound check as monomorphize: this path also binds the type
	// parameters, to the same arguments, so the same bounds apply.
	c.checkBoundsAtInstantiation(fn, env)
	// Mangled name includes comptime values.
	mangled := mangleMono(fn, typeArgs)
	for _, gp := range genericParams {
		if gp.IsComptimeValue {
			if v, ok := comptimeValues[gp.Name]; ok {
				mangled += "_" + gp.Name + itoa(int(v))
			}
		}
	}
	spec := &Function{
		Name:       fn.Name,
		Path:       fn.Path + "$" + typeArgSuffix(typeArgs),
		Visibility: fn.Visibility,
		IsAsync:    fn.IsAsync,
		IsMethod:   fn.IsMethod,
		Owner:      fn.Owner,
		Impl:       fn.Impl,
		Attrs:      fn.Attrs,
		Span:       fn.Span,
		Decl:       fn.Decl,
		LLVMName:   mangled,
	}
	// Push both type env and comptime env so resolveType can resolve
	// array types that reference comptime params (e.g. Array[T, N]).
	c.pushTypeEnv(env)
	c.pushComptimeEnv(comptimeValues)
	for _, p := range fn.Decl.Params {
		if p.IsSelf || p.IsRefSelf {
			continue
		}
		pt := c.prog.Types.Unit
		if p.Type != nil {
			pt = c.resolveType(p.Type)
		}
		spec.Params = append(spec.Params, &LocalVar{
			Name: p.Name,
			Type: pt,
			Span: p.Span,
		})
	}
	if fn.Decl.RetType != nil {
		spec.InternalRet = c.resolveType(fn.Decl.RetType)
	} else {
		spec.InternalRet = c.prog.Types.Unit
	}
	c.popComptimeEnv()
	c.popTypeEnv()
	if spec.IsAsync {
		spec.RetType = c.prog.Types.makeFuture(spec.InternalRet)
	} else {
		spec.RetType = spec.InternalRet
	}
	c.monoCache[key] = spec
	// Check the body with both envs pushed.
	oldScope := c.scope
	oldFn := c.curFn
	c.pushTypeEnv(env)
	c.pushComptimeEnv(comptimeValues)
	// Evaluate where-clause predicates with the comptime env active.
	if fn.Decl != nil {
		c.checkWherePredicates(fn.Decl.WhereClauses, fn.Name)
	}
	c.checkFunctionBody(spec)
	c.popComptimeEnv()
	c.popTypeEnv()
	c.scope = oldScope
	c.curFn = oldFn
	c.prog.Symbols.Functions[spec.Path] = spec
	if c.cur != nil {
		c.cur.Functions = append(c.cur.Functions, spec)
	}
	return spec
}

// sameNamed reports whether two NamedType references denote the same
// declaration. The resolver reuses a single *NamedType per declaration across
// modules, so identity is the normal case; the path comparison covers a
// NamedType that was rebuilt while a foreign type was resolved.
func sameNamed(a, b *NamedType) bool {
	if a == nil || b == nil {
		return false
	}
	if a == b {
		return true
	}
	return a.Path != "" && a.Path == b.Path
}

// structDeclFor locates the AST declaration backing a struct NamedType by
// scanning every module of the program (the type may be declared in an imported
// module) and returns nil when nt is not a struct declaration of this program.
//
// The generic monomorphizers below need the declaration's field *type
// expressions*: they are what maps the owner's type parameters onto the
// concrete type arguments of an instantiation (`Wrapper[i32]` -> T = i32) and
// what each instantiated field type is resolved from. Looking the declaration
// up in c.cur.Structs alone only worked while the type was declared in the
// module currently being checked; for an imported generic type (`mod wrap3;
// use wrap3::Wrapper`) that list stayed empty, so the owner's type arguments
// were never inferred and the instantiation fell back to unit - a
// `wrap3::Wrapper$unit` receiver with `{}` fields and a `void` result, which
// llc rejects. findEnumDecl solves the same problem for enums.
func (c *checker) structDeclFor(nt *NamedType) *ast.StructDecl {
	if nt == nil || c.prog == nil {
		return nil
	}
	for _, m := range c.prog.Modules {
		if m == nil {
			continue
		}
		for _, st := range m.Structs {
			if st == nil || st.Decl == nil || !sameNamed(st.Named, nt) {
				continue
			}
			return st.Decl
		}
	}
	return nil
}

// monomorphizeMethodForRecv infers the impl's type args from the receiver
// type and monomorphizes the method. The receiver type carries the concrete
// type args (e.g. Stack$i32) so we can extract them by matching against the
// impl owner's generic params.
func (c *checker) monomorphizeMethodForRecv(m *Function, recvType *Type) *Function {
	if m == nil || m.Impl == nil || m.Impl.Owner == nil {
		return nil
	}
	owner := m.Impl.Owner
	if len(owner.Generics) == 0 {
		return m
	}
	// Build the type env by matching the receiver's concrete type against
	// the owner's generic params.
	env := make(map[string]*Type)
	if sameNamed(recvType.Named, owner) {
		// The owner's declaration may live in another module (the impl of an
		// imported generic type is checked from the importing module), so look
		// it up program-wide instead of in c.cur only.
		var astFields []ast.FieldDecl
		if sd := c.structDeclFor(owner); sd != nil {
			astFields = sd.Fields
		}
		for _, gp := range owner.Generics {
			for i, af := range astFields {
				if pt, ok := af.Type.(*ast.PrimitiveType); ok && pt.Name == gp.Name {
					if i < len(recvType.Fields) && recvType.Fields[i].Type != nil {
						env[gp.Name] = recvType.Fields[i].Type
						break
					}
				}
				if nt, ok := af.Type.(*ast.NamedType); ok && len(nt.Path) == 1 && nt.Path[0] == gp.Name {
					if i < len(recvType.Fields) && recvType.Fields[i].Type != nil {
						env[gp.Name] = recvType.Fields[i].Type
						break
					}
				}
			}
		}
	}
	var typeArgs []*Type
	for _, gp := range owner.Generics {
		if ct, ok := env[gp.Name]; ok {
			typeArgs = append(typeArgs, ct)
		} else {
			typeArgs = append(typeArgs, c.prog.Types.Unit)
		}
	}
	return c.monomorphize(m, typeArgs)
}

// substNamedType returns a monomorphized version of a named struct/enum type
// by substituting its generic type params according to env.
func (c *checker) substNamedType(t *Type, env map[string]*Type) *Type {
	if t == nil || t.Named == nil || len(t.Named.Generics) == 0 {
		return t
	}
	// Build the substituted type with resolved field types.
	var fields []Field
	// Find the AST struct decl to get field type expressions. The declaration
	// may live in another module, so the lookup is program-wide.
	var astFields []ast.FieldDecl
	if sd := c.structDeclFor(t.Named); sd != nil {
		astFields = sd.Fields
	}
	c.pushTypeEnv(env)
	for i, f := range t.Named.Fields {
		var ft *Type
		if i < len(astFields) && astFields[i].Type != nil {
			ft = c.resolveType(astFields[i].Type)
		} else if f.Type != nil {
			ft = c.substType(f.Type, env)
		} else {
			ft = c.prog.Types.Unit
		}
		fields = append(fields, Field{
			Name:  f.Name,
			Type:  ft,
			Index: f.Index,
			IsPub: f.IsPub,
		})
	}
	c.popTypeEnv()
	// Collect type args from env in declaration order.
	var typeArgs []*Type
	for _, gp := range t.Named.Generics {
		if ct, ok := env[gp.Name]; ok {
			typeArgs = append(typeArgs, ct)
		} else {
			typeArgs = append(typeArgs, c.prog.Types.Unit)
		}
	}
	ty := &Type{
		Kind:   t.Kind,
		Named:  t.Named,
		Name:   t.Named.Name,
		Path:   t.Named.Path + "$" + typeArgSuffix(typeArgs),
		Fields: fields,
	}
	// Compute size & align
	size, align := 0, 1
	for _, f := range fields {
		if f.Type == nil {
			continue
		}
		size = roundUp(size, f.Type.Align) + f.Type.Size
		if f.Type.Align > align {
			align = f.Type.Align
		}
	}
	size = roundUp(size, align)
	ty.Size = size
	ty.Align = align
	return ty
}

// monoKey builds a cache key for a monomorphization.
func monoKey(fn *Function, typeArgs []*Type) string {
	return fn.Path + "$" + typeArgSuffix(typeArgs)
}

// typeArgSuffix produces a string like "i32_i64" from a list of types.
func typeArgSuffix(typeArgs []*Type) string {
	var parts []string
	for _, t := range typeArgs {
		if t != nil {
			parts = append(parts, sanitizeTypeName(t))
		} else {
			parts = append(parts, "_")
		}
	}
	return strings.Join(parts, "_")
}

// sanitizeTypeName produces a short, identifier-safe name for a type
// suitable for use in mangled symbol names.
func sanitizeTypeName(t *Type) string {
	if t == nil {
		return "void"
	}
	switch t.Kind {
	case TypeUnit:
		return "unit"
	case TypeBool:
		return "bool"
	case TypeI8:
		return "i8"
	case TypeI16:
		return "i16"
	case TypeI32:
		return "i32"
	case TypeI64:
		return "i64"
	case TypeISize:
		return "isize"
	case TypeU8:
		return "u8"
	case TypeU16:
		return "u16"
	case TypeU32:
		return "u32"
	case TypeU64:
		return "u64"
	case TypeUSize:
		return "usize"
	case TypeF32:
		return "f32"
	case TypeF64:
		return "f64"
	case TypeChar:
		return "char"
	case TypeStrRef:
		return "strref"
	case TypeString:
		return "string"
	case TypeArray:
		return "arr_" + sanitizeTypeName(t.Elem) + "_" + itoa(t.Len)
	case TypeSlice:
		return "slice_" + sanitizeTypeName(t.Elem)
	case TypeRef:
		if t.IsMut {
			return "refmut_" + sanitizeTypeName(t.Elem)
		}
		return "ref_" + sanitizeTypeName(t.Elem)
	case TypePtr:
		if t.IsMut {
			return "ptrmut_" + sanitizeTypeName(t.Elem)
		}
		return "ptr_" + sanitizeTypeName(t.Elem)
	case TypeStruct, TypeEnum:
		if t.Named != nil {
			// A monomorphized struct/enum keeps its declaration's name but
			// carries its concrete arguments in Path ("Box$i32"). Dropping
			// them made every instantiation of one generic type mangle
			// identically, so `id[Box[i32]]` and `id[Box[f64]]` both became
			// `id$Box`: the second instantiation was never emitted and the
			// call to it returned the first one's value, which llc rejected
			// ("'%call.12' defined with type '{ i32 }' but expected
			// '{ double }'"). The arguments are part of the symbol because
			// they are part of the type.
			name := sanitize(t.Named.Name)
			if i := strings.LastIndex(t.Path, "$"); i >= 0 && i+1 < len(t.Path) {
				return name + "_" + sanitize(t.Path[i+1:])
			}
			return name
		}
		return "anon"
	case TypeTypeParam:
		if t.Name != "" {
			return "tparam_" + sanitize(t.Name)
		}
		return "tparam"
	case TypeFuture:
		return "future_" + sanitizeTypeName(t.Output)
	case TypeProjection:
		// Only reachable for a projection no instantiation resolved; the name
		// still has to be distinct per associated type, and its qualifier is
		// part of it, exactly as a generic argument is part of a struct's.
		return "proj_" + sanitizeTypeName(t.Elem) + "_" + sanitize(t.Name)
	}
	return "t" + itoa(int(t.Kind))
}

// mangleMono produces the LLVM symbol name for a monomorphized function.
func mangleMono(fn *Function, typeArgs []*Type) string {
	base := fn.LLVMName
	if base == "" {
		base = "kova_" + fn.Name
	}
	return base + "$" + typeArgSuffix(typeArgs)
}

// substType replaces type parameters in t according to env. For non-generic
// types, returns t unchanged.
func (c *checker) substType(t *Type, env map[string]*Type) *Type {
	if t == nil {
		return nil
	}
	switch t.Kind {
	case TypeTypeParam:
		if ct, ok := env[t.Name]; ok {
			return ct
		}
		return t
	case TypeRef, TypePtr:
		inner := c.substType(t.Elem, env)
		return &Type{Kind: t.Kind, Elem: inner, IsMut: t.IsMut, Size: 8, Align: 8}
	case TypeArray:
		elem := c.substType(t.Elem, env)
		return c.prog.Types.makeArray(elem, t.Len)
	case TypeSlice:
		elem := c.substType(t.Elem, env)
		return &Type{Kind: TypeSlice, Elem: elem, Size: 16, Align: 8}
	case TypeTuple:
		var fields []Field
		for _, f := range t.Fields {
			fields = append(fields, Field{Name: f.Name, Type: c.substType(f.Type, env), Index: f.Index, IsPub: f.IsPub})
		}
		return &Type{Kind: TypeTuple, Fields: fields, Size: t.Size, Align: t.Align}
	case TypeStruct, TypeEnum:
		if t.Named != nil && len(t.Named.Generics) > 0 {
			// Re-monomorphize with substituted args if any
			return t
		}
		return t
	case TypeFn:
		t2 := &Type{Kind: TypeFn, IsAsync: t.IsAsync, Size: 8, Align: 8}
		for _, p := range t.Params {
			t2.Params = append(t2.Params, c.substType(p, env))
		}
		t2.Ret = c.substType(t.Ret, env)
		return t2
	case TypeProjection:
		// `T::Item` whose qualifier has just become concrete: this is the point
		// where the impl is finally selectable, so the projection reduces to the
		// type that impl binds (PRD p3-02 section 9, "monomorphization
		// substitutes concrete associated types").
		return c.reduceAfterSubstitution(t, c.substType(t.Elem, env))
	case TypeFuture:
		return c.prog.Types.makeFuture(c.substType(t.Output, env))
	}
	return t
}

// monomorphizeStruct creates (or retrieves from cache) a specialized version
// of a generic struct with the given concrete type arguments.
func (c *checker) monomorphizeStruct(nt *NamedType, args []ast.Type) *Type {
	// Resolve the arg AST types to *Type using the current type env.
	var typeArgs []*Type
	for _, a := range args {
		typeArgs = append(typeArgs, c.resolveType(a))
	}
	// Build env
	env := make(map[string]*Type)
	for i, gp := range nt.Generics {
		if i < len(typeArgs) {
			env[gp.Name] = typeArgs[i]
		}
	}
	return c.monomorphizeStructWithEnv(nt, env, typeArgs)
}

// monomorphizeStructWithComptime is like monomorphizeStructWithEnv but
// also pushes comptime values into the comptime env so resolveType can
// resolve array types that reference comptime params (e.g. Array[T, N]
// where N is a comptime struct param).
func (c *checker) monomorphizeStructWithComptime(nt *NamedType, env map[string]*Type, typeArgs []*Type, comptimeVals map[string]int64) *Type {
	// Find the AST struct decl to get field type expressions. The declaration
	// may live in another module, so the lookup is program-wide.
	var astFields []ast.FieldDecl
	if sd := c.structDeclFor(nt); sd != nil {
		astFields = sd.Fields
	}
	// Build the substituted type with resolved field types.
	var fields []Field
	c.pushTypeEnv(env)
	if comptimeVals != nil {
		c.pushComptimeEnv(comptimeVals)
	}
	for i, af := range astFields {
		var ft *Type
		if af.Type != nil {
			ft = c.resolveType(af.Type)
		} else if i < len(nt.Fields) && nt.Fields[i].Type != nil {
			ft = c.substType(nt.Fields[i].Type, env)
		} else {
			ft = c.prog.Types.Unit
		}
		fields = append(fields, Field{
			Name:    af.Name,
			Type:    ft,
			Index:   i,
			IsPub:   af.IsPub,
			Default: af.Default,
		})
	}
	if comptimeVals != nil {
		c.popComptimeEnv()
	}
	c.popTypeEnv()
	// Build a suffix that includes both type args and comptime values.
	suffix := typeArgSuffix(typeArgs)
	if comptimeVals != nil {
		for _, gp := range nt.Generics {
			if gp.IsComptimeValue {
				if v, ok := comptimeVals[gp.Name]; ok {
					suffix += "_" + gp.Name + itoa(int(v))
				}
			}
		}
	}
	ty := &Type{
		Kind:   TypeStruct,
		Named:  nt,
		Name:   nt.Name,
		Path:   nt.Path + "$" + suffix,
		Fields: fields,
	}
	// Compute size & align
	size, align := 0, 1
	for _, f := range fields {
		if f.Type == nil {
			continue
		}
		size = roundUp(size, f.Type.Align) + f.Type.Size
		if f.Type.Align > align {
			align = f.Type.Align
		}
	}
	size = roundUp(size, align)
	ty.Size = size
	ty.Align = align
	return ty
}

// monomorphizeStructWithEnv builds a monomorphized struct type using the
// given env (mapping generic param names to concrete types) and typeArgs
// (the concrete types in declaration order, for naming).
func (c *checker) monomorphizeStructWithEnv(nt *NamedType, env map[string]*Type, typeArgs []*Type) *Type {
	// Find the AST struct decl to get field type expressions. The declaration
	// may live in another module, so the lookup is program-wide.
	var astFields []ast.FieldDecl
	if sd := c.structDeclFor(nt); sd != nil {
		astFields = sd.Fields
	}
	// Build the substituted type with resolved field types.
	// Use astFields as the source of truth (nt.Fields may be empty for
	// generic structs since resolveStructFields skips them).
	var fields []Field
	c.pushTypeEnv(env)
	for i, af := range astFields {
		var ft *Type
		if af.Type != nil {
			ft = c.resolveType(af.Type)
		} else if i < len(nt.Fields) && nt.Fields[i].Type != nil {
			ft = c.substType(nt.Fields[i].Type, env)
		} else {
			ft = c.prog.Types.Unit
		}
		fields = append(fields, Field{
			Name:    af.Name,
			Type:    ft,
			Index:   i,
			IsPub:   af.IsPub,
			Default: af.Default,
		})
	}
	c.popTypeEnv()
	ty := &Type{
		Kind:   TypeStruct,
		Named:  nt, // back-ref for method lookup
		Name:   nt.Name,
		Path:   nt.Path + "$" + typeArgSuffix(typeArgs),
		Fields: fields,
	}
	// Compute size & align
	size, align := 0, 1
	for _, f := range fields {
		if f.Type == nil {
			continue
		}
		size = roundUp(size, f.Type.Align) + f.Type.Size
		if f.Type.Align > align {
			align = f.Type.Align
		}
	}
	size = roundUp(size, align)
	ty.Size = size
	ty.Align = align
	return ty
}
