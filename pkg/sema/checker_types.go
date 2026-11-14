package sema

import (
	"strconv"
	"strings"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// resolveType converts an AST type expression into a *Type, looking up
// named types in the symbol table.
func (c *checker) resolveType(t ast.Type) *Type {
	if t == nil {
		return c.prog.Types.Unit
	}
	switch v := t.(type) {
	case *ast.PrimitiveType:
		return c.resolvePrimitive(v.Name)
	case *ast.NamedType:
		// Handle dyn Trait — trait object (fat pointer).
		//
		// The trait name is the LAST path segment: `dyn Shape` and the qualified
		// `dyn shape::Shape` must both resolve to the same program-global
		// NamedTrait that the impls are linked to (the impl resolver looks a
		// trait up by its last segment in Symbols.Types, see
		// resolver.linkImplTraits). Using Path[1] instead took the *module*
		// segment of a qualified spelling, so `dyn shape::Shape` was reported as
		// `unknown trait shape for dyn` and then cascaded into
		// `cannot assign shape::Circle to ()` / `unknown method area on type ()`.
		if len(v.Path) >= 2 && v.Path[0] == "dyn" {
			traitName := v.Path[len(v.Path)-1]
			if nt, ok := c.prog.Symbols.Types[traitName]; ok && nt.Kind == NamedTrait {
				// A trait a vtable cannot describe cannot back a trait object:
				// `dyn Mapper` for a trait with a generic method used to be
				// accepted and failed in codegen at no source location
				// (`:0:0: error[E-TYPE-039]: unknown type T`). Reported here, at
				// the `dyn` spelling the program has to change.
				if method, reason := c.traitObjectSafetyViolation(nt); method != "" {
					c.bag.Error(diagnostics.ETraitObject, v.Span(),
						"trait `%s` is not object-safe: %s, so `dyn %s` cannot be built from it",
						traitName, reason, traitName)
				}
				// A trait that declares associated types names no concrete type
				// for them, so `dyn Trait` has no layout a fat pointer could
				// describe (PRD p3-02 section 8). Reported here, at the `dyn`
				// spelling the program has to change, rather than from codegen
				// with a zero-sized payload.
				if names, has := c.traitDeclaresAssocTypes(nt); has {
					c.bag.Error(diagnostics.EAssocObject, v.Span(),
						"trait `%s` declares associated type(s) (`%s`), so `dyn %s` cannot name a concrete layout: use a generic parameter with the trait as a bound",
						traitName, strings.Join(names, ", "), traitName)
				}
				return &Type{
					Kind:  TypeTraitObj,
					Trait: nt,
					Name:  "dyn " + traitName,
					Path:  "dyn::" + traitName,
					Size:  16,
					Align: 8,
				}
			}
			c.bag.Error(diagnostics.EType038, v.Span(), "unknown trait %s for dyn", traitName)
			return c.prog.Types.Unit
		}
		if len(v.Path) == 1 {
			return c.resolveNamed(v.Path[0], v.Args, v.Span())
		}
		// `T::Item` - a projection through a type parameter, written as a path
		// (PRD p3-02). The first segment is checked against the type-parameter
		// scope first, because a name that is a type parameter in scope can only
		// be a projection here: `Iterator::Item` with no `Iterator` type
		// parameter is a module-qualified path and keeps the resolution below,
		// which is what makes the two spellings distinguishable without a
		// separate syntax.
		if len(v.Args) == 0 {
			if t := c.lookupTypeParam(v.Path[0]); t != nil {
				return c.resolveProjection(t, nil, v.Path[len(v.Path)-1], v.Span(), astTypePretty(v))
			}
		}
		// Multi-segment path: a qualified spelling names one specific
		// declaration, so resolve it module-aware before falling back to a
		// last-segment match.
		if nt := c.lookupNamedType(v.Path); nt != nil {
			// A qualified path reaches into another module's namespace, which
			// is exactly what a private declaration forbids: `m::Secret` must
			// be rejected when `Secret` is not `pub`, the same rule the
			// function and constant paths already apply.
			if !c.typeAccessible(nt, v.Span()) {
				return c.prog.Types.Unit
			}
			return c.namedWithArgs(nt, v.Args)
		}
		// `Range::Item` - a projection whose qualifier is a declared type (PRD
		// p3-02). Reached only when the full path names no type, so a
		// module-qualified `m::Thing` keeps the resolution above, and only when
		// the prefix does name a type, so `m::MissingType` still reports the
		// unknown type rather than an unresolvable projection.
		if len(v.Args) == 0 && len(v.Path) >= 2 {
			if nt := c.lookupNamedType(v.Path[:len(v.Path)-1]); nt != nil {
				qualifier := c.namedType(nt)
				return c.resolveProjection(qualifier, nil, v.Path[len(v.Path)-1], v.Span(), astTypePretty(v))
			}
		}
		return c.resolveNamed(v.Path[len(v.Path)-1], v.Args, v.Span())
	case *ast.RefType:
		// Special-case: &str is itself a {ptr, len} struct, not a pointer to one.
		if pt, ok := v.Inner.(*ast.PrimitiveType); ok && pt.Name == "str" {
			return c.prog.Types.Str
		}
		inner := c.resolveType(v.Inner)
		// A reference to a slice *is* the slice. TypeSlice already denotes a
		// borrowed view (`&[T]`, { i8*, usize }), so wrapping it in a TypeRef
		// modelled the source spelling `&[T]` as a reference *to a slice value*
		// - a `&&[T]`, which is what the diagnostics printed.
		//
		// This is a *type* decision only; it does not by itself make a
		// `&[T; N]` or `&Vec[T]` value usable where a `&[T]` is expected. The
		// representation of the two differs (a slice is the fat pointer
		// { i8*, i64 }, a reference to an array or a Vec is a bare pointer to
		// the aggregate), so tryCoerce inserts an explicit
		// CoerceExpr{IsSliceFromRef: true} at every site that declares a slice
		// - a call argument, a `let` annotation, an assignment and a return -
		// and pkg/codegen/llvm's lowerSliceFromRefCoerce builds the real fat
		// pointer there. Accepting the spelling without that conversion is
		// exactly the bug this comment used to claim was already handled: the
		// array/Vec pointer was reinterpreted as a slice struct, so
		// `fn count(s: &[i32]) -> i32 { return len(s) }` called as
		// `count(&a)` printed -886764008 and `var(&a, 1)` printed 31518.
		if inner != nil && inner.Kind == TypeSlice {
			return &Type{Kind: TypeSlice, Elem: inner.Elem, IsMut: v.IsMut, Size: inner.Size, Align: inner.Align}
		}
		return &Type{Kind: TypeRef, Elem: inner, IsMut: v.IsMut, Size: 8, Align: 8}
	case *ast.PtrType:
		inner := c.resolveType(v.Inner)
		return &Type{Kind: TypePtr, Elem: inner, IsMut: v.IsMut, Size: 8, Align: 8}
	case *ast.ArrayType:
		elem := c.resolveType(v.Elem)
		// Resolve length: must be a compile-time integer.
		// Supports: integer literals (42), comptime param refs (N),
		// and simple arithmetic on comptime values (N * 2).
		n := c.resolveComptimeInt(v.Len)
		if n >= 0 {
			return c.prog.Types.makeArray(elem, int(n))
		}
		// Fallback: if the length expression is an IntLit directly.
		if il, ok := v.Len.(*ast.IntLit); ok {
			n, _, _ := parseIntRaw(il.Raw)
			return c.prog.Types.makeArray(elem, int(n))
		}
		// The length could not be folded. An identifier or arithmetic on one
		// may be a const generic parameter that is only bound at
		// instantiation, so those are left unresolved on purpose
		// (PRD p3-07 section 8). Any other shape can never size an array.
		switch v.Len.(type) {
		case *ast.Ident, *ast.BinaryExpr, *ast.UnaryExpr, *ast.IntLit, nil:
		default:
			c.bag.Error(diagnostics.EConstUnsupported, v.Len.Span(),
				"unsupported const expression in an array length: %s", "only an integer literal, a constant, a const generic parameter or arithmetic on those may size an array")
		}
		return &Type{Kind: TypeArray, Elem: elem, Len: -1, Size: 0, Align: elem.Align}
	case *ast.SliceType:
		elem := c.resolveType(v.Elem)
		return &Type{Kind: TypeSlice, Elem: elem, Size: 16, Align: 8}
	case *ast.TupleType:
		var fields []Field
		size, align := 0, 1
		for i, m := range v.Members {
			mt := c.resolveType(m)
			fields = append(fields, Field{Name: strconv.Itoa(i), Type: mt, Index: i})
			size = roundUp(size, mt.Align) + mt.Size
			if mt.Align > align {
				align = mt.Align
			}
		}
		size = roundUp(size, align)
		return &Type{Kind: TypeTuple, Fields: fields, Size: size, Align: align}
	case *ast.FnType:
		t := &Type{Kind: TypeFn, Size: 8, Align: 8}
		for _, p := range v.Params {
			t.Params = append(t.Params, c.resolveType(p))
		}
		t.Ret = c.resolveType(v.Ret)
		t.IsAsync = v.IsAsync
		return t
	case *ast.FnTraitType:
		// Fn(params...) -> Ret, FnMut(...), FnOnce(...): built-in callable
		// trait objects. We model them as TypeTraitObj with a synthetic
		// NamedType whose Name is "Fn"/"FnMut"/"FnOnce". Codegen
		// recognizes these names and emits appropriate vtables + dispatch.
		var params []*Type
		for _, p := range v.Params {
			params = append(params, c.resolveType(p))
		}
		ret := c.resolveType(v.Ret)
		trait := c.getOrRegisterFnTrait(v.Kind, params, ret)
		return &Type{
			Kind:   TypeTraitObj,
			Trait:  trait,
			Params: params,
			Ret:    ret,
			Name:   v.Kind,
			Path:   v.Kind,
			Size:   16,
			Align:  8,
		}
	case *ast.ProjectionType:
		// An associated-type projection (PRD p3-02): `Self::Item` in a trait or
		// impl, and the explicit `<T as Trait>::Item`. `T::Item` is written as a
		// path in the source and is caught in the NamedType case above, which is
		// the only way the two spellings can be told apart.
		if v.QualifierName == "Self" || (v.Qualifier == nil && v.Trait == "") {
			owner, _ := c.selfProjectionOwner()
			return c.resolveProjection(owner, nil, v.Name, v.Span(), "Self::"+v.Name)
		}
		if v.Qualifier == nil {
			// Not `Self` and not a resolved type expression: the qualifier is a
			// bare name, which can only be a type parameter in scope.
			owner := c.lookupTypeParam(v.QualifierName)
			return c.resolveProjection(owner, nil, v.Name, v.Span(), v.QualifierName+"::"+v.Name)
		}
		qualifier := c.resolveType(v.Qualifier)
		var trait *NamedType
		if v.Trait != "" {
			if t, ok := c.prog.Symbols.Types[v.Trait]; ok && t != nil && t.Kind == NamedTrait {
				trait = t
			} else {
				c.bag.Error(diagnostics.EAssocProject, v.Span(),
					"cannot resolve the projection `%s`: `%s` does not name a declared trait", v.Trait+"::"+v.Name, v.Trait)
				return c.prog.Types.Unit
			}
		}
		return c.resolveProjection(qualifier, trait, v.Name, v.Span(), astTypePretty(v.Qualifier)+"::"+v.Name)
	case *ast.SelfType:
		// Self is only valid inside impl blocks; resolve to current owner.
		// Monomorphization of a method on a generic owner sets curSelfTy to
		// the substituted owner type, so `Self` denotes the concrete
		// instantiation (e.g. `Wrapper$i32`) rather than the generic template.
		if c.curSelfTy != nil {
			return c.curSelfTy
		}
		if c.curFn != nil && c.curFn.Owner != nil {
			return c.namedType(c.curFn.Owner)
		}
		return c.prog.Types.Unit
	case *ast.UnitType:
		return c.prog.Types.Unit
	case *ast.ComptimeTypeArg:
		// A comptime value used as a type arg — not a type itself.
		// This case is handled by resolveNamed which separates
		// type args from comptime value args. If we reach here,
		// it means the comptime arg was used outside a generic
		// type context — return Unit as a fallback.
		return c.prog.Types.Unit
	}
	return c.prog.Types.Unit
}

// namedType returns the runtime *Type for a *NamedType, building fields lazily.
func (c *checker) namedType(nt *NamedType) *Type {
	if nt == nil {
		return c.prog.Types.Unit
	}
	// An alias is never a nominal type of its own: it denotes the type on the
	// right-hand side of its declaration, so expand it here too. resolveNamed
	// is the main entry point, but several paths call namedType directly with a
	// *NamedType (for example a generic parameter's default type), and those
	// must see the underlying type as well.
	if nt.Kind == NamedAlias {
		if t := c.expandAlias(nt, nil); t != nil {
			return t
		}
	}
	t := &Type{
		Kind:   TypeStruct,
		Named:  nt,
		Name:   nt.Name,
		Path:   nt.Path,
		Fields: nt.Fields,
	}
	if nt.Kind == NamedEnum {
		t.Kind = TypeEnum
		t.Variants = nt.Variants
	}
	// Compute size & alignment
	size, align := 0, 1
	if nt.Kind == NamedEnum {
		// enums: tag (i32) + payload (max of variant field sizes)
		maxSz, maxAl := 4, 4
		for _, v := range nt.Variants {
			vsz, val := 0, 1
			for _, f := range v.Fields {
				if f.Type == nil {
					continue
				}
				vsz = roundUp(vsz, f.Type.Align) + f.Type.Size
				if f.Type.Align > val {
					val = f.Type.Align
				}
			}
			if vsz > maxSz {
				maxSz = vsz
			}
			if val > maxAl {
				maxAl = val
			}
		}
		size = 4 + roundUp(maxSz, maxAl)
		align = maxAl
	} else if nt.Kind == NamedStruct {
		for _, f := range nt.Fields {
			if f.Type == nil {
				continue
			}
			size = roundUp(size, f.Type.Align) + f.Type.Size
			if f.Type.Align > align {
				align = f.Type.Align
			}
		}
	}
	size = roundUp(size, align)
	t.Size = size
	t.Align = align
	return t
}

func roundUp(n, align int) int {
	if align <= 1 {
		return n
	}
	return (n + align - 1) &^ (align - 1)
}

func (c *checker) resolvePrimitive(name string) *Type {
	tt := c.prog.Types
	switch name {
	case "bool":
		return tt.Bool
	case "i8":
		return tt.I8
	case "i16":
		return tt.I16
	case "i32":
		return tt.I32
	case "i64":
		return tt.I64
	case "isize":
		return tt.ISize
	case "u8":
		return tt.U8
	case "u16":
		return tt.U16
	case "u32":
		return tt.U32
	case "u64":
		return tt.U64
	case "usize":
		return tt.USize
	case "f16":
		return tt.F16
	case "f32":
		return tt.F32
	case "f64":
		return tt.F64
	case "char":
		return tt.Char
	case "str":
		return tt.Str
	case "String":
		return tt.String
	case "unit":
		return tt.Unit
	case "Value":
		// heterogeneous Value type - represented as a tagged union
		// { i32 tag, [16 x i8] payload }
		return &Type{Kind: TypeStruct, Name: "Value", Path: "Value",
			Size: 4 + 16, Align: 4, Fields: []Field{
				{Name: "tag", Type: tt.I32, Index: 0},
				{Name: "payload", Type: &Type{Kind: TypeArray, Elem: tt.U8, Len: 16, Size: 16, Align: 1}, Index: 1},
			}}
	}
	return tt.Unit
}

func (c *checker) resolveNamed(name string, args []ast.Type, span diagnostics.Span) *Type {
	// First, check if the name is a primitive name (String, str, bool, i32, etc.).
	// This handles cases where a NamedType AST node has a single-segment path
	// that happens to be a primitive name (e.g., user-generated derive code
	// that returns "fn foo(self) -> String { ... }" produces a NamedType
	// for the return type rather than a PrimitiveType).
	if isPrimitiveTypeName(name) {
		return c.resolvePrimitive(name)
	}
	// Never is the bottom type. It's a built-in primitive but is exposed
	// as a normal type name (the user writes `Never`, not a keyword).
	if name == "Never" {
		return c.prog.Types.Never
	}
	// Handle dyn Trait — trait object (fat pointer)
	if name == "dyn" {
		return c.prog.Types.Unit
	}
	// Handle Vec<T> — builtin growable array type
	if name == "Vec" {
		if len(args) > 0 {
			elem := c.resolveType(args[0])
			return c.prog.Types.makeVec(elem)
		}
		return c.prog.Types.makeVec(c.prog.Types.I32) // default
	}
	// Handle HashMap<K,V> — builtin hash table
	if name == "HashMap" {
		if len(args) >= 2 {
			key := c.resolveType(args[0])
			val := c.resolveType(args[1])
			return c.prog.Types.makeHashMap(key, val)
		}
		return c.prog.Types.makeHashMap(c.prog.Types.I32, c.prog.Types.I32)
	}
	// Handle Set<T> — builtin hash set
	if name == "Set" {
		if len(args) > 0 {
			elem := c.resolveType(args[0])
			return c.prog.Types.makeSet(elem)
		}
		return c.prog.Types.makeSet(c.prog.Types.I32)
	}
	// Handle Option<T> — builtin optional value
	if name == "Option" {
		if len(args) > 0 {
			elem := c.resolveType(args[0])
			return c.prog.Types.makeOption(elem)
		}
		return c.prog.Types.makeOption(c.prog.Types.Unit)
	}
	// Handle Result<T,E> — builtin fallible result
	if name == "Result" {
		if len(args) >= 2 {
			ok := c.resolveType(args[0])
			err := c.resolveType(args[1])
			return c.prog.Types.makeResult(ok, err)
		}
		return c.prog.Types.makeResult(c.prog.Types.Unit, c.prog.Types.Unit)
	}
	// Check the type environment first — this lets generic type params
	// resolve to their concrete (or TypeTypeParam) bindings.
	if t := c.lookupTypeParam(name); t != nil {
		// If there are generic args applied to a type param, that's an error
		// (type params aren't parameterized themselves).
		if len(args) > 0 {
			c.bag.Error(diagnostics.EType034, diagnostics.Span{}, "type parameter %s does not take generic arguments", name)
		}
		return t
	}
	if nt := c.lookupNamedType([]string{name}); nt != nil {
		return c.namedWithArgs(nt, args)
	}
	// `Value` is the one built-in type a program may also declare: a user
	// `enum Value` or `struct Value` shadows it, and the built-in is only the
	// fallback when nothing declares the name. Every other built-in name is a
	// keyword-like name that cannot be declared (isPrimitiveTypeName, Never).
	if name == "Value" {
		return c.resolvePrimitive("Value")
	}
	// Unknown type - error but recover
	c.bag.Error(diagnostics.EType039, span, "unknown type %s (env depth=%d)", name, len(c.typeEnv))
	return c.prog.Types.Unit
}


// moduleOfTypePath returns the module-path prefix of a fully qualified type
// path ("m::inner::Secret" -> "m::inner"); a type declared in the root module
// has no prefix and yields "".
func moduleOfTypePath(path string) string {
	if i := strings.LastIndex(path, "::"); i >= 0 {
		return path[:i]
	}
	return ""
}

// typeAccessible reports whether a *qualified* use of nt from the module being
// checked is allowed, and reports E-USE-PRIVATE at span when it is not.
//
// The rule is the one private functions and constants already follow: a private
// declaration is unreachable from a different module, and reachable inside its
// own module. An unqualified use is not routed through here: the bare name of a
// type is shared across modules by design (see resolver.resolveStruct), so only
// an explicit `m::T` claims the right to cross a module boundary.
func (c *checker) typeAccessible(nt *NamedType, span diagnostics.Span) bool {
	if nt == nil || nt.Visibility == ast.VisPub || c.cur == nil {
		return true
	}
	if moduleOfTypePath(nt.Path) == c.cur.FullPath {
		return true
	}
	c.bag.Error(diagnostics.EUsePrivate, span,
		"type %s is private and cannot be accessed from module %s", displayTypePath(nt.Path), c.cur.FullPath)
	return false
}
// lookupNamedType resolves a (possibly module-qualified) type name against the
// symbol table, preferring the innermost module scope.
//
// Two modules may each declare a type with the same short name -- `a::P` and
// `a::wrap::P`, say -- and both are real, distinct types. The bare-name slot
// can hold only one of them, so a single-segment name is first tried as
// `<current module>::name` and then as `<ancestor module>::name` before the
// bare slot, exactly as a local item shadows an outer one. A multi-segment
// path is resolved relative to the current module before the nova-root
// spelling, the same order qualifiedCandidates uses for functions and
// constants.
func (c *checker) lookupNamedType(path []string) *NamedType {
	if len(path) == 0 {
		return nil
	}
	// `nova::A` names `A` at the nova root, so the module-relative search a
	// bare name gets must not run: the prefix is dropped and the rest is looked
	// up root-relative, exactly as qualifiedCandidates does for functions and
	// constants.
	if len(path) > 1 && path[0] == novaRootHead {
		for _, cand := range c.qualifiedCandidates(path) {
			if nt, ok := c.prog.Symbols.Types[cand]; ok {
				return nt
			}
		}
		return nil
	}
	if len(path) == 1 {
		name := path[0]
		if c.cur != nil && c.cur.FullPath != "" {
			segs := strings.Split(c.cur.FullPath, "::")
			for i := len(segs); i >= 1; i-- {
				cand := strings.Join(segs[:i], "::") + "::" + name
				if nt, ok := c.prog.Symbols.Types[cand]; ok {
					return nt
				}
			}
		}
		// A type the module imported, possibly under an alias:
		// `use utils::Widget as W;` makes `W` name utils' `Widget`. This is
		// consulted before the bare-name slot because an import *selects*:
		// `use nova::right::Item;` must name right's Item even when a
		// different module's Item is the one the nova-wide slot holds. The
		// bare slot is the fallback for a name the module did not import, so
		// it cannot be allowed to answer first -- that made an explicit
		// import silently resolve to an unrelated type.
		if nt := c.importedType(name); nt != nil {
			return nt
		}
		if nt, ok := c.prog.Symbols.Types[name]; ok {
			return nt
		}
		return nil
	}
	for _, cand := range c.qualifiedCandidates(path) {
		if nt, ok := c.prog.Symbols.Types[cand]; ok {
			return nt
		}
	}
	return nil
}

// namedWithArgs turns a resolved named type plus the type arguments written at
// the use site into a *Type: it substitutes a `type A = B` alias, monomorphizes
// a generic type and applies omitted defaults. It is the tail of resolveNamed
// once the name has been resolved, split out so that a module-qualified
// spelling can supply the NamedType directly (resolveNamed only ever sees a
// bare name).
func (c *checker) namedWithArgs(nt *NamedType, args []ast.Type) *Type {
	// A `type A = B` alias is transparent: substitute the type it denotes
	// (following alias chains and applying the alias's own type arguments)
	// so that the name behaves exactly as if `B` had been written here.
	// Without this the alias name is an opaque nominal type, so a scrutinee
	// declared as `type ShapeAlias = Shape` cannot be matched with
	// `Shape::Circle(r)` patterns and `let a: ShapeAlias = Shape::Circle(2)`
	// does not even assign.
	if nt.Kind == NamedAlias {
		if t := c.expandAlias(nt, args); t != nil {
			return t
		}
	}
	// If the named type has generic params and args are supplied,
	// resolve the args and monomorphize.
	if len(nt.Generics) > 0 && len(args) > 0 {
		// Separate type args from comptime value args.
		var typeArgs []*Type
		var comptimeVals map[string]int64
		typeArgIdx := 0
		for i, gp := range nt.Generics {
			if i >= len(args) {
				break
			}
			if gp.IsComptimeValue {
				// This is a comptime value arg.
				if ctArg, ok := args[i].(*ast.ComptimeTypeArg); ok {
					n := c.resolveComptimeInt(ctArg.Expr)
					if n >= 0 {
						if comptimeVals == nil {
							comptimeVals = make(map[string]int64)
						}
						comptimeVals[gp.Name] = n
					}
				}
				// Skip — comptime values don't go in typeArgs.
			} else {
				typeArgs = append(typeArgs, c.resolveType(args[i]))
				typeArgIdx++
			}
		}
		// Apply default type args for omitted trailing params.
		for i := len(args); i < len(nt.Generics); i++ {
			gp := nt.Generics[i]
			if gp.IsComptimeValue {
				// Apply default comptime value.
				if gp.DefaultValue != nil {
					if comptimeVals == nil {
						comptimeVals = make(map[string]int64)
					}
					comptimeVals[gp.Name] = *gp.DefaultValue
				}
			} else if gp.Default != nil {
				if isPrimitiveTypeName(gp.Default.Name) {
					typeArgs = append(typeArgs, c.resolvePrimitive(gp.Default.Name))
				} else {
					typeArgs = append(typeArgs, c.namedType(gp.Default))
				}
			} else if !gp.IsVariadic {
				// Missing required type arg — error (unless variadic).
				c.bag.Error(diagnostics.EType025, diagnostics.Span{},
					"missing type argument for generic parameter `%s` of %s",
					gp.Name, nt.Name)
				typeArgs = append(typeArgs, c.prog.Types.Unit)
			}
			_ = typeArgIdx
		}
		// Build env (type params only).
		env := make(map[string]*Type)
		ti := 0
		for _, gp := range nt.Generics {
			if !gp.IsComptimeValue {
				if ti < len(typeArgs) {
					env[gp.Name] = typeArgs[ti]
					ti++
				}
			}
		}
		if nt.Kind == NamedEnum {
			return c.monomorphizeEnum(nt, env, typeArgs)
		}
		return c.monomorphizeStructWithComptime(nt, env, typeArgs, comptimeVals)
	}
	// No explicit args supplied. If the type has defaults for
	// all generic params, fill them in. If the type has generic
	// params but no defaults and we're inside a type env where
	// they're bound, monomorphize automatically.
	if len(nt.Generics) > 0 {
		// First try the type env (existing inference path).
		allBound := true
		var typeArgs []*Type
		for _, gp := range nt.Generics {
			t := c.lookupTypeParam(gp.Name)
			if t == nil || t.Kind == TypeTypeParam {
				allBound = false
				break
			}
			typeArgs = append(typeArgs, t)
		}
		if allBound && len(typeArgs) == len(nt.Generics) {
			env := make(map[string]*Type)
			for i, gp := range nt.Generics {
				env[gp.Name] = typeArgs[i]
			}
			if nt.Kind == NamedEnum {
				return c.monomorphizeEnum(nt, env, typeArgs)
			}
			return c.monomorphizeStructWithEnv(nt, env, typeArgs)
		}
		// If every generic param has a default, apply them.
		// Resolve each default through the normal type
		// resolution path (so primitive names like "String"
		// and "i32" produce the correct *Type).
		allDefaulted := true
		var defArgs []*Type
		for _, gp := range nt.Generics {
			if gp.Default == nil {
				allDefaulted = false
				break
			}
			// Resolve the default type. If it's a
			// primitive name (String, i32, bool), use
			// resolvePrimitive; otherwise use
			// namedType on the user-defined type.
			if isPrimitiveTypeName(gp.Default.Name) {
				defArgs = append(defArgs, c.resolvePrimitive(gp.Default.Name))
			} else {
				defArgs = append(defArgs, c.namedType(gp.Default))
			}
		}
		if allDefaulted {
			env := make(map[string]*Type)
			for i, gp := range nt.Generics {
				env[gp.Name] = defArgs[i]
			}
			if nt.Kind == NamedEnum {
				return c.monomorphizeEnum(nt, env, defArgs)
			}
			return c.monomorphizeStructWithEnv(nt, env, defArgs)
		}
		// The type has generic params without defaults,
		// and they couldn't be resolved by inference.
		// Report the first missing required param.
		for _, gp := range nt.Generics {
			if gp.Default == nil && !gp.IsVariadic && !gp.IsComptimeValue {
				c.bag.Error(diagnostics.EType025, diagnostics.Span{},
					"missing type argument for generic parameter `%s` of %s",
					gp.Name, nt.Name)
				break
			}
		}
		return c.namedType(nt)
	}
	return c.namedType(nt)
}

// expandAlias resolves the declared right-hand side of the `type A = B` alias
// nt and returns the *Type it denotes, so the alias is transparent to the rest
// of type checking. args are the type arguments of this use (`Pair[i32]`,
// possibly empty); they are bound to the alias's own generic parameters while
// its target is resolved.
//
// A nil result means nt is not an expandable alias - it is not an alias at all,
// or it has no recorded target - and the caller must fall back to treating the
// name as a nominal type. A cyclic alias chain (`type A = B` / `type B = A`) is
// reported once and resolves to Unit, which keeps the recursion bounded.
//
// Because the target is resolved through the normal resolveType path, alias
// chains (`type A = B` where `B = Shape`), generic aliases
// (`type Pair[T] = (T, T)` used as `Pair[i32]`) and aliases to primitives
// (`type MyInt = i32`) all work: each name is replaced by the type it denotes,
// so pattern matching, exhaustiveness, construction, field access and
// assignment see the underlying type.
func (c *checker) expandAlias(nt *NamedType, args []ast.Type) *Type {
	if nt == nil || nt.Kind != NamedAlias || nt.AliasTarget == nil {
		return nil
	}
	if c.aliasExpanding == nil {
		c.aliasExpanding = make(map[*NamedType]bool)
	}
	if c.aliasExpanding[nt] {
		if c.aliasCyclesReported == nil {
			c.aliasCyclesReported = make(map[*NamedType]bool)
		}
		if !c.aliasCyclesReported[nt] {
			c.aliasCyclesReported[nt] = true
			c.bag.Error(diagnostics.EType032, nt.Span, "type alias `%s` is cyclic and cannot be expanded", nt.Name)
		}
		return c.prog.Types.Unit
	}
	// Bind the alias's own generic parameters. Only non-comptime parameters
	// take type arguments; a comptime parameter of an alias has no value here.
	var params []*TypeParam
	for _, gp := range nt.Generics {
		if !gp.IsComptimeValue {
			params = append(params, gp)
		}
	}
	var env map[string]*Type
	if len(params) > 0 {
		env = make(map[string]*Type)
		for i, gp := range params {
			switch {
			case i < len(args):
				env[gp.Name] = c.resolveType(args[i])
			case gp.Default != nil:
				if isPrimitiveTypeName(gp.Default.Name) {
					env[gp.Name] = c.resolvePrimitive(gp.Default.Name)
				} else {
					env[gp.Name] = c.namedType(gp.Default)
				}
			default:
				c.bag.Error(diagnostics.EType026, nt.Span, "missing type argument for generic parameter `%s` of type alias `%s`", gp.Name, nt.Name)
				env[gp.Name] = c.prog.Types.Unit
			}
		}
		if len(args) > len(params) {
			c.bag.Error(diagnostics.EType033, nt.Span, "type alias `%s` takes %d type argument(s), got %d", nt.Name, len(params), len(args))
		}
	} else if len(args) > 0 {
		c.bag.Error(diagnostics.EType031, nt.Span, "type alias `%s` does not take generic arguments", nt.Name)
		return c.prog.Types.Unit
	}

	c.aliasExpanding[nt] = true
	if env != nil {
		c.pushTypeEnv(env)
	}
	t := c.resolveType(nt.AliasTarget)
	if env != nil {
		c.popTypeEnv()
	}
	delete(c.aliasExpanding, nt)
	return t
}

// aliasExpandingType resolves an alias-typed value to the type it denotes, so a
// `match` on a value whose declared type is `type SA = Shape` behaves exactly
// like a match on `Shape`. This is belt-and-braces: resolveNamed already
// substitutes aliases, but pattern checking and exhaustiveness also run over
// types that may have been built before (or without) that substitution, and a
// scrutinee that is still the alias would otherwise reject every arm with
// "pattern `Shape::Circle` is an enum variant, but the scrutinee has type
// .::SA" plus one "undefined name" per bound payload.
func (c *checker) aliasExpandingType(ty *Type) *Type {
	if ty == nil || ty.Named == nil || ty.Named.Kind != NamedAlias {
		return ty
	}
	if t := c.expandAlias(ty.Named, nil); t != nil {
		return t
	}
	return ty
}

// resolveStructFields fully resolves field types for a struct.
// Generic structs are skipped — their fields are resolved at monomorphization
// time when the type parameters are bound to concrete types.
func (c *checker) resolveStructFields(s *Struct) {
	if len(s.Named.Generics) > 0 {
		return // generic; fields resolved during monomorphization
	}
	for i := range s.Named.Fields {
		// Find the AST field decl
		if i < len(s.Decl.Fields) {
			s.Named.Fields[i].Type = c.resolveType(s.Decl.Fields[i].Type)
		} else {
			s.Named.Fields[i].Type = c.prog.Types.Unit
		}
	}
}

// resolveEnumFields fully resolves field types for enum variants.
func (c *checker) resolveEnumFields(e *Enum) {
	if c.resolvedEnums == nil {
		c.resolvedEnums = make(map[*NamedType]bool)
	}
	if e == nil || e.Named == nil {
		return
	}
	c.resolvedEnums[e.Named] = true
	// Generic enums are resolved per instantiation in monomorphizeEnum, where
	// the type parameters are bound. Resolving them here would report false
	// "unknown type T" errors.
	if len(e.Named.Generics) > 0 {
		return
	}
	for vi := range e.Named.Variants {
		if vi >= len(e.Decl.Variants) {
			break
		}
		ev := e.Decl.Variants[vi]
		var fields []Field
		for fi, f := range ev.Fields {
			fields = append(fields, Field{
				Name:  f.Name,
				Type:  c.resolveType(f.Type),
				Index: fi,
			})
		}
		e.Named.Variants[vi].Fields = fields
	}
}

// resolveImplMethods registers methods from impl blocks onto their owner type.
//
// It is idempotent: prepareModuleTypes runs it for every module before body
// checking (so that impl signatures are available to the `From` registry and
// to cross-module calls), and checkModule runs it again for its own module.
// Without the guard below the second run would register every method twice.
func (c *checker) resolveImplMethods(im *Impl) {
	if im.Owner == nil {
		return
	}
	if im.MethodsResolved {
		return
	}
	im.MethodsResolved = true
	// Determine whether this impl is generic (has its own type params, or
	// the owner struct is generic).
	// The impl's generic params come from two sources:
	//   1. impl[T] Foo — explicit impl-level generics (im.Decl.Generics)
	//   2. impl Foo[T] — the type args of the impl target (im.Decl.Type)
	// Both should be treated as the impl's generic params.
	implGenerics := implGenericParams(im.Decl)
	implIsGeneric := len(implGenerics) > 0 || len(im.Owner.Generics) > 0
	for _, m := range im.Decl.Methods {
		// Build a HIR Function for this method
		path := im.Owner.Path + "::" + m.Name
		shortPath := im.Owner.Name + "::" + m.Name
		// A method with its own type parameters is generic even when its impl
		// is not (`fn map_it[T](self, v: T)`). Before this was part of the
		// gate, such a method was resolved and its body checked with `T`
		// unbound, which reported `:0:0: error[E-TYPE-039]: unknown type T`
		// - an internal error at no source location - for any program that
		// used one. Top-level functions already take the same flag from their
		// own params (resolver.go), so this is the spelling that was missing.
		methodIsGeneric := implIsGeneric || len(m.Generics) > 0
		f := &Function{
			Name:       m.Name,
			Path:       path,
			Visibility: m.Visibility,
			IsAsync:    m.IsAsync,
			IsComptime: m.IsComptime,
			IsMethod:   true,
			IsGeneric:  methodIsGeneric,
			Impl:       im,
			Owner:      im.Owner,
			Attrs:      m.Attrs,
			Span:       m.S,
			Decl:       m,
			LLVMName:   mangleLLVM(c.cur, implMethodLLVMBase(im, m.Name)),
		}
		// Collect generic params: impl-level params (from both sources above)
		// first, then any method-level ones.
		f.GenericParams = append(f.GenericParams, implGenerics...)
		f.GenericParams = append(f.GenericParams, m.Generics...)

		// For generic impls (and generic methods): we don't resolve types now
		// (T isn't bound). The body will be checked at monomorphization time.
		// For non-generic impls: resolve types immediately.
		if !methodIsGeneric {
			// Add `self` parameter as first
			for _, p := range m.Params {
				if p.IsSelf || p.IsRefSelf {
					selfType := c.namedType(im.Owner)
					if p.IsRefSelf {
						selfType = &Type{Kind: TypeRef, Elem: selfType, IsMut: p.IsMutSelf, Size: 8, Align: 8}
					}
					f.Receiver = &LocalVar{Name: "self", Type: selfType, IsMut: p.IsMutSelf, Span: p.Span}
					continue
				}
			}
			// Resolve return type (with async wrapping if applicable).
			// Set curFn temporarily so SelfType resolves to im.Owner.
			oldFn := c.curFn
			c.curFn = f
			if m.RetType != nil {
				f.InternalRet = c.resolveType(m.RetType)
			} else {
				f.InternalRet = c.prog.Types.Unit
			}
			c.curFn = oldFn
			if f.IsAsync {
				f.RetType = c.prog.Types.makeFuture(f.InternalRet)
			} else {
				f.RetType = f.InternalRet
			}
		}
		im.Methods = append(im.Methods, f)
		im.Owner.Methods = append(im.Owner.Methods, f)
		// If this is a trait impl, also register the method on the trait's
		// NamedType so dyn dispatch can find it.
		if im.Trait != nil {
			im.Trait.Methods = append(im.Trait.Methods, f)
		}
		c.prog.Symbols.Functions[path] = f
		c.prog.Symbols.Functions[shortPath] = f // also register short form
		// Keep every candidate for this Owner::method key, so a static call
		// site can select by argument type when several impls of one trait
		// for one owner declare a method of the same name (the single-entry
		// Functions slot above would otherwise silently keep only the last).
		c.registerImplMethodCandidate(path, shortPath, f)
	}
}

// implMethodLLVMBase builds the name (before mangleLLVM sanitizes it) of an
// impl method's LLVM symbol. An inherent method keeps the historical
// "Owner_method" spelling; a trait-impl method appends the trait's sanitized
// source spelling, including its type arguments, so that distinct impls of one
// trait for one owner type do not collide.
func implMethodLLVMBase(im *Impl, method string) string {
	base := im.Owner.Name + "_" + method
	if im.TraitKey != "" {
		base += "_" + im.TraitKey
	}
	return base
}

// isPrimitiveTypeName returns true if name is a recognized primitive type.
// Used by resolveNamed to handle NamedType AST nodes whose single-segment
// path happens to be a primitive name (which can happen when source code
// is generated by macros rather than parsed from user input).
func isPrimitiveTypeName(name string) bool {
	switch name {
	case "bool", "char", "str", "String", "unit",
		"i8", "i16", "i32", "i64", "i128", "isize",
		"u8", "u16", "u32", "u64", "u128", "usize",
		"f16", "f32", "f64", "f128":
		return true
	}
	return false
}

// nameDenotesType reports whether a written path names a *type* in this scope,
// without reporting anything when it does not. It is the counter-question to
// typeNameInValuePosition, so it must stay side-effect free: every lookup below
// is a table read, and no accessibility diagnostic is raised here (a private
// `m::S` written as a value is reported by the ordinary undefined-name path,
// not by this predicate).
func (c *checker) nameDenotesType(path []string) bool {
	if len(path) == 0 {
		return false
	}
	// A qualified spelling must name a declaration, which lookupNamedType does
	// module-aware and relative to the module the use is written in.
	if len(path) > 1 {
		return c.lookupNamedType(path) != nil
	}
	switch path[0] {
	case "Vec", "HashMap", "Set", "Option", "Result", "Never", "Value":
		// The builtin container and constructor types resolve before any table
		// (resolveNamed), so they are types even when nothing declares them.
		return true
	}
	if isPrimitiveTypeName(path[0]) {
		return true
	}
	if c.lookupTypeParam(path[0]) != nil {
		return true
	}
	return c.lookupNamedType(path) != nil
}

// typeNameInValuePosition reports whether e is an identifier path that names a
// type rather than a value, and returns the identifier so the caller can quote
// it and point at it.
//
// The shape it exists for is `Type.member` in expression position. A type name
// is not a value, so a dot after one is neither a field access nor a method
// call: the member is an associated item and is reached with `::`
// (`Vec::new[String]()`, not `Vec.new[String]()`). Without this check the
// program is reported twice and neither message names the rule - `E-TYPE-035:
// undefined name Vec` for the receiver, then `E-CALL-109: type ? has no field
// new` for a receiver that never resolved.
//
// A value of the same spelling wins, exactly as it does in checkIdent: a local,
// comptime parameter, static, function or constant named `Vec` makes
// `Vec.member` an ordinary field access again, so the resolution order here
// mirrors that function's rather than guessing from capitalisation.
func (c *checker) typeNameInValuePosition(e ast.Expr) (*ast.Ident, bool) {
	id, ok := e.(*ast.Ident)
	if !ok || len(id.Path) == 0 {
		return nil, false
	}
	name := id.Path[len(id.Path)-1]
	if c.scope != nil && c.scope.Lookup(name) != nil {
		return nil, false
	}
	if _, isComptime := c.lookupComptimeValue(name); isComptime {
		return nil, false
	}
	if c.lookupStatic(id.Path) != nil || c.lookupFunctionName(name) != nil {
		return nil, false
	}
	if len(id.Path) > 1 && c.lookupQualifiedFunction(id.Path) != nil {
		return nil, false
	}
	if len(id.Path) == 1 {
		if c.lookupConstName(name) != nil {
			return nil, false
		}
	} else if c.lookupQualifiedConst(id.Path) != nil {
		return nil, false
	}
	if !c.nameDenotesType(id.Path) {
		return nil, false
	}
	return id, true
}
