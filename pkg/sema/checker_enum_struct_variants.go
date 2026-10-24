package sema

import (
	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Struct-variant support: `Enum::Variant { field: value }` construction and
// `Enum::Variant { field, other }` patterns.
//
// PRD p1-04 section 7 writes exactly this shape (an `enum Shape` with a
// `Rect { w: f64, h: f64 }` variant, constructed and matched by field name) and
// section 13 lists "struct-variant fields bind by name" as an acceptance
// criterion. The parser has produced `ast.StructLit`/`ast.StructPattern` for
// these spellings all along, but the checker only ever looked the path up as a
// *struct* name, so both spellings failed with `unknown type Rect` — the last
// path segment of `Shape::Rect` — and the PRD's own example did not compile.
//
// A variant's payload is stored positionally (tag, then the variant's fields in
// declaration order), so nothing about the layout or the emitter has to change:
// construction reorders the named initializers into declaration order and
// reuses EnumLit, and a pattern reorders its bindings into declaration order and
// reuses EnumPat. Field-name mistakes are the only new diagnostics.

// structVariantOfPath resolves the `Enum::Variant` prefix of a struct-variant
// literal or pattern: the enum declaration and the variant's index within it.
// It reports nothing and returns (nil, -1) when the path does not name a
// variant, so the struct paths keep working exactly as before (a
// module-qualified struct literal such as `m::Point { .. }` resolves `m` to a
// module, not to an enum).
func (c *checker) structVariantOfPath(path []string) (*NamedType, int) {
	if len(path) < 2 {
		return nil, -1
	}
	nt := c.lookupEnumType(path[len(path)-2])
	if nt == nil {
		return nil, -1
	}
	idx := variantIndexByName(nt, path[len(path)-1])
	if idx < 0 {
		return nil, -1
	}
	return nt, idx
}

// checkStructVariantLit type-checks `Enum::Variant { field: value, ... }` and
// lowers it to the same EnumLit a positional `Enum::Variant(value, ...)` builds.
func (c *checker) checkStructVariantLit(v *ast.StructLit, nt *NamedType, idx int) Expr {
	c.ensureEnumFieldsResolved(nt)
	name := nt.Name + "::" + v.Path[len(v.Path)-1]
	enumTy := c.enumInstanceType(v.S, v.TurbofishTypeArgs, nt, name)
	if enumTy == nil {
		return &UnitLit{SpanV: v.S}
	}
	if idx >= len(enumTy.Variants) {
		c.bag.Error(diagnostics.EEnum006, v.S, "enum `%s` has no variant `%s`", nt.Name, v.Path[len(v.Path)-1])
		return &UnitLit{SpanV: v.S}
	}
	variant := enumTy.Variants[idx]
	args := make([]Expr, len(variant.Fields))
	filled := make([]bool, len(variant.Fields))
	for _, f := range v.Fields {
		fi := variantFieldIndex(variant, f.Name)
		if fi < 0 {
			c.bag.Error(diagnostics.EEnum014, f.Span,
				"enum variant `%s::%s` has no field `%s`", nt.Name, variant.Name, f.Name)
			continue
		}
		if filled[fi] {
			c.bag.Error(diagnostics.EEnum015, f.Span,
				"field `%s` is initialized more than once in `%s::%s`", f.Name, nt.Name, variant.Name)
			continue
		}
		fld := variant.Fields[fi]
		val := c.expectExpr(f.Value, fld.Type)
		args[fi] = c.checkStructFieldValue(name, f.Span, &fld, val)
		filled[fi] = true
	}
	for i := range variant.Fields {
		if filled[i] {
			continue
		}
		c.bag.Error(diagnostics.EEnum016, v.S,
			"missing field `%s` in `%s`; a struct-variant literal must initialize every field",
			variant.Fields[i].Name, name)
		args[i] = &UnitLit{SpanV: v.S}
	}
	return &EnumLit{SpanV: v.S, Named: nt, Variant: idx, Args: args, Ty: enumTy}
}

// checkStructVariantPattern type-checks `Enum::Variant { field, other }` and
// lowers it to the same EnumPat a positional `Enum::Variant(field, other)`
// builds. Named bindings are re-ordered into declaration order, so the payload
// is bound by name and not by the order the fields happen to be written in.
func (c *checker) checkStructVariantPattern(v *ast.StructPattern, nt *NamedType, scrutTy *Type, idx int) Pattern {
	c.ensureEnumFieldsResolved(nt)
	what := nt.Name + "::" + v.Path[len(v.Path)-1]
	// The scrutinee decides the field types; a pattern is only ever checked
	// against the value being matched. A scrutinee that is some other type is
	// the same mistake the positional form reports.
	enumTy := scrutTy
	for enumTy != nil && enumTy.Kind == TypeRef {
		enumTy = enumTy.Elem
	}
	if enumTy == nil || enumTy.Kind != TypeEnum || !sameNamed(enumTy.Named, nt) {
		if scrutTy != nil {
			c.bag.Error(diagnostics.EEnum012, v.S,
				"pattern `%s` is an enum variant, but the scrutinee has type %s", what, scrutTy)
			return &WildPat{Rejected: true}
		}
		enumTy = c.namedType(nt)
	}
	if idx >= len(enumTy.Variants) {
		c.bag.Error(diagnostics.EEnum006, v.S, "enum `%s` has no variant `%s`", nt.Name, v.Path[len(v.Path)-1])
		return &WildPat{Rejected: true}
	}
	variant := enumTy.Variants[idx]
	subs := make([]Pattern, len(variant.Fields))
	filled := make([]bool, len(variant.Fields))
	for _, f := range v.Fields {
		fi := variantFieldIndex(variant, f.Name)
		if fi < 0 {
			c.bag.Error(diagnostics.EEnum014, f.Span,
				"enum variant `%s::%s` has no field `%s`", nt.Name, variant.Name, f.Name)
			continue
		}
		if filled[fi] {
			c.bag.Error(diagnostics.EEnum015, f.Span,
				"field `%s` is bound more than once in `%s`", f.Name, what)
			continue
		}
		ft := variant.Fields[fi].Type
		if ft == nil {
			ft = c.prog.Types.Unit
		}
		if f.IsShorthand {
			// `Shape::Rect { w, h }` binds the field itself.
			lv := &LocalVar{Name: f.Name, Type: ft, Index: c.scope.NewSlot(), Span: f.Span}
			c.scope.Define(f.Name, &Symbol{Kind: SymLocal, Name: f.Name, Typ: ft, Var: lv, Span: f.Span})
			subs[fi] = &IdentPat{Name: f.Name, Var: lv}
		} else {
			subs[fi] = c.checkPattern(f.Sub, ft)
		}
		filled[fi] = true
	}
	if !v.HasRest {
		for i := range variant.Fields {
			if filled[i] {
				continue
			}
			c.bag.Error(diagnostics.EEnum016, v.S,
				"missing field `%s` in `%s`; bind every field or write `..` to ignore the rest",
				variant.Fields[i].Name, what)
		}
	}
	return &EnumPat{Named: nt, Variant: idx, Subs: subs}
}

// variantFieldIndex returns the index of the named field within a variant's
// payload, or -1 when the variant has no such field.
func variantFieldIndex(v Variant, name string) int {
	for i := range v.Fields {
		if v.Fields[i].Name == name {
			return i
		}
	}
	return -1
}
