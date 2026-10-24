package sema

import (
	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// User-defined enum payloads — construction side.
//
// Kova enums may carry payloads:
//
//	enum Message {
//	    Quit,                 // unit variant
//	    Number(i32),          // single-field variant
//	    Text(String),
//	    Pair(i32, String),    // multi-field variant
//	}
//
// Before this file, the checker only ever produced a payload-less `EnumLit`
// for a bare variant name (the variant lookup in checkIdent scanned every enum
// and ignored field lists entirely), and a call such as `Message::Number(42)`
// fell through to normal function resolution and produced "unknown function
// Number". This file implements the real construction rules:
//
//   - `Enum::Variant(args)` and the unqualified `Variant(args)` are resolved
//     against the enum declarations;
//   - the number of arguments is checked against the variant's field list;
//   - each argument is checked against the declared field type and coerced
//     with the supported conversions (&str -> String);
//   - a payload-carrying variant used as a bare value (`Message::Number`
//     without an argument list) is a compile error rather than a silently
//     payload-less value;
//   - generic enums are monomorphized from explicit turbofish arguments, and
//     the absence of those arguments is reported instead of guessing;
//   - the resulting `EnumLit` carries the real argument list and the concrete
//     enum instance type, which the code generator turns into a real
//     tag + payload value.

// variantIndexByName returns the index of a named variant in nt, or -1.
func variantIndexByName(nt *NamedType, name string) int {
	if nt == nil {
		return -1
	}
	for i := range nt.Variants {
		if nt.Variants[i].Name == name {
			return i
		}
	}
	return -1
}

// findEnumForVariant locates enums declaring a variant with the given name.
// It returns the unique match when there is exactly one, and reports
// ambiguity otherwise (the unqualified `Variant(args)` form is only usable
// when the variant name is unambiguous).
func (c *checker) findEnumForVariant(name string) (nt *NamedType, idx int, found, ambiguous bool) {
	seen := map[*NamedType]bool{}
	for _, t := range c.prog.Symbols.Types {
		if t == nil || t.Kind != NamedEnum || seen[t] {
			continue
		}
		seen[t] = true
		if i := variantIndexByName(t, name); i >= 0 {
			if found {
				ambiguous = true
				return nil, -1, true, true
			}
			nt, idx, found = t, i, true
		}
	}
	return nt, idx, found, ambiguous
}

// lookupEnumType resolves an enum by its (possibly module-qualified) name. A
// type alias is followed, so `type SA = Shape` resolves to `Shape` and
// `SA::Circle(..)`, `SA::Point` and `SA::Circle(r)` patterns behave exactly
// like the underlying enum.
func (c *checker) lookupEnumType(name string) *NamedType {
	if nt, ok := c.prog.Symbols.Types[name]; ok && c.enumBehindNamedType(nt) != nil {
		return c.enumBehindNamedType(nt)
	}
	// Fall back to a qualified match (e.g. `shapes::Shape`): compare the last
	// path segment of every registered enum.
	for _, nt := range c.prog.Symbols.Types {
		if nt == nil || pathTail(nt.Path) != name {
			continue
		}
		if e := c.enumBehindNamedType(nt); e != nil {
			return e
		}
	}
	return nil
}

// enumBehindNamedType returns nt itself when it is an enum, or the enum an
// alias resolves to (`type SA = Shape`), and nil for any other named type. It
// is the single place where an enum lookup crosses an alias, so construction,
// unit-variant values and patterns cannot disagree about what an alias means.
func (c *checker) enumBehindNamedType(nt *NamedType) *NamedType {
	if nt == nil {
		return nil
	}
	switch nt.Kind {
	case NamedEnum:
		return nt
	case NamedAlias:
		if t := c.expandAlias(nt, nil); t != nil && t.Kind == TypeEnum && t.Named != nil {
			return t.Named
		}
	}
	return nil
}

// pathTail returns the last `::`-separated segment of a qualified path.
func pathTail(p string) string {
	for i := len(p) - 1; i >= 0; i-- {
		if p[i] == ':' {
			return p[i+1:]
		}
	}
	return p
}

// findEnumDecl locates the AST declaration backing an enum NamedType by
// scanning every module (the enum may be declared in an imported module).
func (c *checker) findEnumDecl(nt *NamedType) *ast.EnumDecl {
	if nt == nil {
		return nil
	}
	for _, m := range c.prog.Modules {
		if m == nil {
			continue
		}
		for _, en := range m.Enums {
			if en != nil && en.Named == nt && en.Decl != nil {
				return en.Decl
			}
		}
	}
	return nil
}

// moduleOfEnum returns the module that declares nt, or nil when nt is not a
// declaration of this program. The declaration-level fallback below resolves
// field types in the declaring module's context, so that imported field types
// keep resolving even when the pattern is checked from another module.
func (c *checker) moduleOfEnum(nt *NamedType) *Module {
	if nt == nil {
		return nil
	}
	for _, m := range c.prog.Modules {
		if m == nil {
			continue
		}
		for _, e := range m.Enums {
			if e != nil && e.Named == nt {
				return m
			}
		}
	}
	return nil
}

// enumVariantFieldsMissing reports whether `variants` is an unfinished view of
// nt's variant list, i.e. the declaration declares fields for some variant but
// the list does not carry them. That is exactly the state an imported or
// generic enum is in when its fields have not been resolved yet.
func (c *checker) enumVariantFieldsMissing(variants []Variant, nt *NamedType) bool {
	decl := c.findEnumDecl(nt)
	if decl == nil {
		return false
	}
	if len(variants) == 0 {
		for _, dv := range decl.Variants {
			if len(dv.Fields) > 0 {
				return true
			}
		}
		return false
	}
	for vi, dv := range decl.Variants {
		if len(dv.Fields) == 0 {
			continue
		}
		if vi >= len(variants) || len(variants[vi].Fields) == 0 {
			return true
		}
	}
	return false
}

// enumDeclVariants resolves nt's variant field lists straight from its AST
// declaration. It is the fallback used when a pattern is checked before the
// enum's fields have been resolved:
//
//   - an enum declared in a module that has not been type-checked yet, and
//   - a *generic* enum declaration, whose fields resolveEnumFields deliberately
//     leaves alone because they are resolved per instantiation.
//
// Generic parameters are bound to opaque TypeTypeParam placeholders, which is
// all the pattern checker needs: the variant arity comes from the declaration
// and a payload binding such as `Shape::Circle(r)` is typed `T` instead of
// being rejected with "binds 0 field(s)".
func (c *checker) enumDeclVariants(nt *NamedType) []Variant {
	if nt == nil {
		return nil
	}
	decl := c.findEnumDecl(nt)
	if decl == nil || len(decl.Variants) == 0 {
		return nt.Variants
	}
	env := make(map[string]*Type, len(nt.Generics))
	for _, gp := range nt.Generics {
		env[gp.Name] = &Type{Kind: TypeTypeParam, Name: gp.Name, Size: 0, Align: 1}
	}
	oldCur, oldFn := c.cur, c.curFn
	if m := c.moduleOfEnum(nt); m != nil {
		c.cur, c.curFn = m, nil
	}
	c.pushTypeEnv(env)
	variants := make([]Variant, 0, len(decl.Variants))
	for vi := range decl.Variants {
		dv := decl.Variants[vi]
		name, isTuple, disc := dv.Name, dv.IsTuple, int64(0)
		if vi < len(nt.Variants) {
			nv := nt.Variants[vi]
			if nv.Name != "" {
				name = nv.Name
			}
			isTuple, disc = nv.IsTuple, nv.Disc
		}
		var fields []Field
		for fi, f := range dv.Fields {
			fields = append(fields, Field{Name: f.Name, Type: c.resolveType(f.Type), Index: fi, IsPub: f.IsPub})
		}
		variants = append(variants, Variant{
			Name:    name,
			Fields:  fields,
			IsUnit:  len(fields) == 0,
			IsTuple: isTuple,
			Disc:    disc,
		})
	}
	c.popTypeEnv()
	c.cur, c.curFn = oldCur, oldFn
	return variants
}

// patternEnumVariants returns the variant list to use when checking a pattern
// against the enum named by nt. `inst` is the concrete enum type the pattern is
// matched against, when one is known.
//
// An imported enum - and in particular a generic one, whose field lists are
// only built per instantiation - can still look field-less at this point, which
// used to reject matches with "enum variant Shape::Circle binds 0 field(s), but
// the pattern has 1" plus "undefined name r" for every payload binding. Resolve
// the fields before the pattern checker reads them.
func (c *checker) patternEnumVariants(nt *NamedType, inst *Type) []Variant {
	if nt == nil {
		return nil
	}
	c.ensureEnumFieldsResolved(nt)
	if inst != nil && len(inst.Variants) > 0 && !c.enumVariantFieldsMissing(inst.Variants, nt) {
		return inst.Variants
	}
	if !c.enumVariantFieldsMissing(nt.Variants, nt) {
		return nt.Variants
	}
	return c.enumDeclVariants(nt)
}

// ensureEnumFieldsResolved makes sure the variant field types of nt have been
// resolved even when the enum is declared in a module that has not been
// checked yet. Modules can be checked in an order that puts the module
// containing `main` before the modules it imports, in which case an imported
// enum would otherwise still look like it had field-less variants when
// constructed from the importing module. Resolution is idempotent.
func (c *checker) ensureEnumFieldsResolved(nt *NamedType) {
	if nt == nil || nt.Kind != NamedEnum {
		return
	}
	if c.resolvedEnums == nil {
		c.resolvedEnums = make(map[*NamedType]bool)
	}
	if c.resolvedEnums[nt] {
		return
	}
	for _, m := range c.prog.Modules {
		if m == nil {
			continue
		}
		for _, e := range m.Enums {
			if e != nil && e.Named == nt && e.Decl != nil {
				c.resolveEnumFields(e)
				return
			}
		}
	}
}

// monomorphizeEnum builds (or re-uses) a concrete instance of a generic enum
// with the given type arguments. Variant field types are substituted through
// env, so `enum Maybe<T> { Nothing, Just(T) }` instantiated at `i32` yields a
// `Just(i32)` variant.
func (c *checker) monomorphizeEnum(nt *NamedType, env map[string]*Type, typeArgs []*Type) *Type {
	decl := c.findEnumDecl(nt)
	key := nt.Path + "$" + typeArgSuffix(typeArgs)
	if c.monoEnumCache == nil {
		c.monoEnumCache = make(map[string]*Type)
	}
	// The instance is registered *before* its variant fields are resolved. A
	// recursive payload such as `enum List<T> { Nil, Cons(T, List<T>) }` then
	// resolves back to this very *Type instead of allocating a new instantiation
	// at every level, which used to make the compiler recurse without bound.
	// Repeated references to one instantiation also share a single identity,
	// which is what the type comparisons in the assignability rules expect.
	if cached, ok := c.monoEnumCache[key]; ok {
		return cached
	}
	ty := &Type{
		Kind:  TypeEnum,
		Named: nt,
		Name:  nt.Name,
		Path:  key,
	}
	c.monoEnumCache[key] = ty
	// Backstop: an instantiation chain that grows a new type argument at every
	// step (`enum W<T> { A(W<Vec<T>>) }`) would otherwise never terminate. The
	// declaration-level pass reports the real error for such programs, so only
	// speak up when it did not.
	if c.enumMonoDepth >= maxEnumMonoDepth {
		if c.rectypeErrors == 0 && !c.enumMonoDepthReported {
			c.enumMonoDepthReported = true
			c.bag.Error(diagnostics.EEnum004, nt.Span,
				"cannot compute the layout of enum `%s`: its variants contain it without indirection, so it has infinite size",
				nt.Name)
			c.rectypeErrors++
		}
		return ty
	}
	c.enumMonoDepth++
	defer func() { c.enumMonoDepth-- }()
	c.pushTypeEnv(env)
	defer c.popTypeEnv()
	for vi := range nt.Variants {
		nv := nt.Variants[vi]
		var fields []Field
		if decl != nil && vi < len(decl.Variants) && len(decl.Variants[vi].Fields) > 0 {
			for fi, f := range decl.Variants[vi].Fields {
				ft := c.prog.Types.Unit
				if f.Type != nil {
					ft = c.resolveType(f.Type)
				}
				fields = append(fields, Field{Name: f.Name, Type: ft, Index: fi, IsPub: f.IsPub})
			}
		} else {
			for fi, f := range nv.Fields {
				fields = append(fields, Field{Name: f.Name, Type: c.substType(f.Type, env), Index: fi, IsPub: f.IsPub})
			}
		}
		ty.Variants = append(ty.Variants, Variant{
			Name:    nv.Name,
			Fields:  fields,
			IsUnit:  len(fields) == 0,
			IsTuple: nv.IsTuple,
			Disc:    nv.Disc,
		})
	}
	// Lay the enum out exactly like a non-generic one: an i32 tag followed by
	// the largest variant payload.
	// Size/align follow the same rule as namedType(): an i32 tag followed by
	// the largest (aligned) variant payload.
	maxSz, maxAl := 0, 1
	for _, v := range ty.Variants {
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
	ty.Align = maxAl
	if ty.Align < 4 {
		ty.Align = 4
	}
	ty.Size = 4 + roundUp(maxSz, ty.Align)
	return ty
}

// enumInstanceType returns the concrete enum type to use for a construction
// site, validating any turbofish type arguments. It reports an error and
// returns nil when the type arguments are missing, wrong, or unknown.
// `what` is a human-readable constructor description such as
// "Message::Number" used in diagnostics.
func (c *checker) enumInstanceType(span diagnostics.Span, turbofish []ast.Type, nt *NamedType, what string) *Type {
	c.ensureEnumFieldsResolved(nt)
	if len(nt.Generics) == 0 {
		if len(turbofish) > 0 {
			c.bag.Error(diagnostics.EEnum007, span, "enum `%s` is not generic and takes no type arguments", nt.Name)
			return nil
		}
		return c.namedType(nt)
	}
	if len(turbofish) == 0 {
		c.bag.Error(diagnostics.EEnum005, span,
			"cannot infer type arguments for generic enum `%s`; use the turbofish form `%s[types]`",
			what, what)
		return nil
	}
	if len(turbofish) != len(nt.Generics) {
		c.bag.Error(diagnostics.EEnum010, span, "generic enum `%s` expects %d type argument(s), got %d",
			nt.Name, len(nt.Generics), len(turbofish))
		return nil
	}
	errsBefore := len(c.bag.Errors())
	var typeArgs []*Type
	for _, t := range turbofish {
		typeArgs = append(typeArgs, c.resolveType(t))
	}
	if len(c.bag.Errors()) > errsBefore {
		return nil
	}
	env := make(map[string]*Type)
	ti := 0
	for _, gp := range nt.Generics {
		if gp.IsComptimeValue {
			continue
		}
		if ti < len(typeArgs) {
			env[gp.Name] = typeArgs[ti]
			ti++
		}
	}
	return c.monomorphizeEnum(nt, env, typeArgs)
}

// checkEnumVariantCtor type-checks `Enum::Variant(args)` (and the unqualified
// `Variant(args)` form when the name is unambiguous). It returns the lowered
// expression and true when the callee really is an enum variant constructor.
func (c *checker) checkEnumVariantCtor(v *ast.CallExpr, id *ast.Ident) (Expr, bool) {
	name := id.Path[len(id.Path)-1]

	var nt *NamedType
	var idx int
	qualified := len(id.Path) >= 2
	if qualified {
		nt = c.lookupEnumType(id.Path[len(id.Path)-2])
		if nt == nil {
			return nil, false
		}
		idx = variantIndexByName(nt, name)
		if idx < 0 {
			c.bag.Error(diagnostics.EEnum006, v.S, "enum `%s` has no variant `%s`", nt.Name, name)
			return &UnitLit{SpanV: v.S}, true
		}
	} else {
		found, i, ok, ambiguous := c.findEnumForVariant(name)
		if ambiguous {
			c.bag.Error(diagnostics.EEnum001, v.S, "ambiguous enum variant `%s`: it is declared by more than one enum; qualify it as `Enum::%s(...)`", name, name)
			return &UnitLit{SpanV: v.S}, true
		}
		if !ok {
			return nil, false
		}
		nt, idx = found, i
	}

	enumTy := c.enumInstanceType(v.S, id.TurbofishTypeArgs, nt, nt.Name+"::"+name)
	if enumTy == nil {
		return &UnitLit{SpanV: v.S}, true
	}
	if idx >= len(enumTy.Variants) {
		c.bag.Error(diagnostics.EEnum006, v.S, "enum `%s` has no variant `%s`", nt.Name, name)
		return &UnitLit{SpanV: v.S}, true
	}
	variant := enumTy.Variants[idx]

	if len(v.Args) != len(variant.Fields) {
		c.bag.Error(diagnostics.EEnum008, v.S, "enum variant `%s::%s` takes %d field argument(s), got %d",
			nt.Name, variant.Name, len(variant.Fields), len(v.Args))
		return &UnitLit{SpanV: v.S}, true
	}

	args := make([]Expr, len(v.Args))
	for i, a := range v.Args {
		ft := variant.Fields[i].Type
		if ft == nil {
			args[i] = c.checkExpr(a)
			continue
		}
		// The variant field's declared type is the type the argument must
		// have, so it is threaded into the argument the way a `let` annotation
		// is (see expectExpr). Without it an unsuffixed integer literal kept
		// its i32 default, so `E::A(7)` with a `u8` payload was rejected with
		// "type mismatch in `E::A`: field 1 has type u8, but the argument has
		// type i32" although the same literal is accepted in every other
		// annotated position; the suffixed `E::A(7u8)` worked. The comparison
		// below is unchanged and still reports a value that genuinely does not
		// fit (an out-of-range literal through checkIntLitFits inside
		// tryCoerce, a value of another type through the generic mismatch).
		args[i] = c.expectExpr(a, ft)
		c.checkIntLitFits(args[i], ft)
		at := args[i].Type()
		switch {
		case at == nil:
			// error recovery: accept
		case c.assignable(at, ft):
			args[i] = c.tryCoerce(args[i], ft)
		case c.payloadConvertible(at, ft):
			args[i] = c.tryCoerce(args[i], ft)
		case c.intLitDoesNotFit(args[i], ft):
			// checkIntLitFits already reported this literal against this
			// field type; the generic message would only repeat it.
		default:
			c.bag.Error(diagnostics.EEnum013, a.Span(), "type mismatch in `%s::%s`: field %d has type %s, but the argument has type %s",
				nt.Name, variant.Name, i+1, ft, at)
		}
	}
	return &EnumLit{SpanV: v.S, Named: nt, Variant: idx, Args: args, Ty: enumTy}, true
}

// payloadConvertible reports whether a value of type `from` may be passed
// where a payload field of type `to` is expected using a supported implicit
// conversion. Like innerCoercible, but without the "unresolved placeholder"
// and "target unit" rules, which only make sense for rebuilt Result/Option
// slots.
func (c *checker) payloadConvertible(from, to *Type) bool {
	if from == nil || to == nil {
		return true
	}
	if from == to {
		return true
	}
	if from.Kind == TypeStrRef && to.Kind == TypeString {
		return true
	}
	if from.Kind == TypeString && to.Kind == TypeStrRef {
		return true
	}
	if from.Kind == TypeResult && to.Kind == TypeResult {
		return c.innerCoercible(from.Elem, to.Elem) && c.innerCoercible(from.Output, to.Output)
	}
	if from.Kind == TypeOption && to.Kind == TypeOption {
		return c.innerCoercible(from.Elem, to.Elem)
	}
	return false
}

// checkEnumVariantValue lowers a bare variant reference (no argument list),
// e.g. `Message::Quit`. A variant that declares fields must be called.
func (c *checker) checkEnumVariantValue(v *ast.Ident) (Expr, bool) {
	name := v.Path[len(v.Path)-1]
	var nt *NamedType
	var idx int
	if len(v.Path) >= 2 {
		nt = c.lookupEnumType(v.Path[len(v.Path)-2])
		if nt == nil {
			return nil, false
		}
		idx = variantIndexByName(nt, name)
		if idx < 0 {
			return nil, false
		}
	} else {
		found, i, ok, ambiguous := c.findEnumForVariant(name)
		if ambiguous {
			c.bag.Error(diagnostics.EEnum002, v.S, "ambiguous enum variant `%s`: it is declared by more than one enum; qualify it as `Enum::%s`", name, name)
			return &UnitLit{SpanV: v.S}, true
		}
		if !ok {
			return nil, false
		}
		nt, idx = found, i
	}

	enumTy := c.enumInstanceType(v.S, v.TurbofishTypeArgs, nt, nt.Name+"::"+name)
	if enumTy == nil {
		return &UnitLit{SpanV: v.S}, true
	}
	if idx >= len(enumTy.Variants) {
		return nil, false
	}
	variant := enumTy.Variants[idx]
	if len(variant.Fields) > 0 {
		c.bag.Error(diagnostics.EEnum009, v.S, "enum variant `%s::%s` takes %d field argument(s); write `%s::%s(...)`",
			nt.Name, variant.Name, len(variant.Fields), nt.Name, variant.Name)
		return &UnitLit{SpanV: v.S}, true
	}
	return &EnumLit{SpanV: v.S, Named: nt, Variant: idx, Ty: enumTy}, true
}

// enumScrutineeInfo describes the enum a pattern is being matched against.
type enumScrutineeInfo struct {
	nt       *NamedType
	variants []Variant
}

// resolveEnumScrutinee determines which enum a pattern belongs to, based on
// the scrutinee type when known. Returns ok=false when the pattern cannot be
// matched against the scrutinee (a diagnostic is emitted in that case).
func (c *checker) resolveEnumScrutinee(span diagnostics.Span, patPath []string, ty *Type) (enumScrutineeInfo, bool) {
	// A scrutinee whose declared type is an alias denotes the aliased type, so
	// resolve `type SA = Shape` before deciding what the patterns match. Every
	// diagnostic below then describes the real type, which is also the type the
	// user would have written.
	ty = c.aliasExpandingType(ty)
	name := patPath[len(patPath)-1]
	wantEnum := ""
	if len(patPath) >= 2 {
		wantEnum = patPath[len(patPath)-2]
	}
	if ty != nil && ty.Kind == TypeEnum && ty.Named != nil {
		if wantEnum != "" && wantEnum != ty.Named.Name && pathTail(ty.Named.Path) != wantEnum {
			c.bag.Error(diagnostics.EEnum011, span, "pattern `%s` does not match scrutinee of type %s", joinPath(patPath), ty)
			return enumScrutineeInfo{}, false
		}
		return enumScrutineeInfo{nt: ty.Named, variants: c.patternEnumVariants(ty.Named, ty)}, true
	}
	if ty != nil && ty.Kind != TypeEnum && wantEnum == "" {
		// An unqualified variant name against a non-enum scrutinee: not ours.
		if _, _, ok, _ := c.findEnumForVariant(name); !ok {
			return enumScrutineeInfo{}, false
		}
	}
	if ty != nil && ty.Kind != TypeEnum && ty.Kind != TypeUnit && wantEnum != "" {
		c.bag.Error(diagnostics.EEnum012, span, "pattern `%s` is an enum variant, but the scrutinee has type %s", joinPath(patPath), ty)
		return enumScrutineeInfo{}, false
	}
	nt := c.lookupEnumType(wantEnum)
	if nt == nil {
		found, _, ok, ambiguous := c.findEnumForVariant(name)
		if ambiguous {
			c.bag.Error(diagnostics.EEnum003, span, "ambiguous enum variant `%s`; qualify it as `Enum::%s`", name, name)
			return enumScrutineeInfo{}, false
		}
		if !ok {
			return enumScrutineeInfo{}, false
		}
		nt = found
	}
	return enumScrutineeInfo{nt: nt, variants: c.patternEnumVariants(nt, nil)}, true
}

// joinPath renders a `A::B` path for diagnostics.
func joinPath(path []string) string {
	out := ""
	for i, p := range path {
		if i > 0 {
			out += "::"
		}
		out += p
	}
	return out
}
