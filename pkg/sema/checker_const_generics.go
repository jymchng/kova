package sema

import (
	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// This file implements const generic parameters (PRD p3-07): a generic
// parameter whose argument is a compile-time integer rather than a type,
// written `[const N: usize]` (the Rust-style spelling the PRD uses) or
// `[comptime N: usize]` (the spelling that predates it). Both are stored as
// ast.GenericParam with IsComptimeValue set, so the monomorphization machinery
// that already keys instances by comptime value (checker_generics.go,
// monomorphizeWithComptime) is reused unchanged.
//
// What this file adds is the part monomorphization could not do on its own:
// inferring the value of a const parameter from the argument types at a call
// site, so `dot(a, b)` works for `fn dot[const N: usize](a: [f64; N], ...)`
// without an explicit turbofish, and reporting the section-12 diagnostics when
// the arguments cannot supply a value.

// constParamsOf returns the comptime/const value parameters of fn in
// declaration order. GenericParams works for both free functions and impl
// methods; Decl.Generics is the fallback used elsewhere in the package.
func constParamsOf(fn *Function) []ast.GenericParam {
	if fn == nil {
		return nil
	}
	params := fn.GenericParams
	if len(params) == 0 && fn.Decl != nil {
		params = fn.Decl.Generics
	}
	var out []ast.GenericParam
	for _, gp := range params {
		if gp.IsComptimeValue {
			out = append(out, gp)
		}
	}
	return out
}

// intPrimName returns the name of an integer primitive type, and whether t is
// one. A const generic parameter must be an integer: it names a length, a
// dimension or another count.
func intPrimName(t ast.Type) (string, bool) {
	pt, ok := t.(*ast.PrimitiveType)
	if !ok {
		return "", false
	}
	switch pt.Name {
	case "i8", "i16", "i32", "i64", "i128", "isize",
		"u8", "u16", "u32", "u64", "u128", "usize":
		return pt.Name, true
	}
	return "", false
}

// constFits reports whether v is representable in the named integer type.
// Const evaluation must not overflow silently (PRD p3-07 section 16).
func constFits(name string, v int64) bool {
	switch name {
	case "u8":
		return v >= 0 && v <= 255
	case "u16":
		return v >= 0 && v <= 65535
	case "u32":
		return v >= 0 && v <= 4294967295
	case "u64", "u128", "usize":
		return v >= 0
	case "i8":
		return v >= -128 && v <= 127
	case "i16":
		return v >= -32768 && v <= 32767
	case "i32":
		return v >= -2147483648 && v <= 2147483647
	case "i64", "i128", "isize":
		return true
	}
	return true
}

// inferComptimeArgs derives a value for each const generic parameter from the
// types of the arguments at a call site. A const parameter is bound by an
// array parameter whose length names it: in
//
//	fn dot[const N: usize](a: [f64; N], b: [f64; N]) -> f64
//
// the length of `a` (and of `b`) is N. Two parameters naming the same N must
// agree, which is what rejects a call whose arrays have different lengths
// (PRD p3-07 section 8 and criterion "Mismatched array lengths are rejected").
//
// Returns nil when nothing was bound, so a call that supplies no const
// argument keeps whatever the declaration says (including a default).
func (c *checker) inferComptimeArgs(fn *Function, args []Expr, callSpan diagnostics.Span) map[string]int64 {
	cps := constParamsOf(fn)
	if len(cps) == 0 || fn.Decl == nil {
		return nil
	}
	isConst := make(map[string]bool, len(cps))
	valueType := make(map[string]string, len(cps))
	for _, gp := range cps {
		isConst[gp.Name] = true
		name, ok := intPrimName(gp.ValueType)
		if !ok {
			// E-CONST-TYPE: the declared type is not an integer.
			c.bag.Error(diagnostics.EConstType, gp.Span,
				"const generic parameter %s must have an integer type, not %s",
				gp.Name, astTypePretty(gp.ValueType))
			continue
		}
		valueType[gp.Name] = name
	}

	out := make(map[string]int64)
	pi := 0
	for _, p := range fn.Decl.Params {
		if p.IsSelf || p.IsRefSelf {
			continue
		}
		if pi >= len(args) {
			break
		}
		argTy := args[pi].Type()
		pi++
		if argTy == nil || p.Type == nil {
			continue
		}
		c.bindConstFromType(p.Type, argTy, isConst, valueType, out, callSpan)
	}
	// A const parameter the arguments could not supply, and which carries no
	// default, has no value to monomorphize with: say so instead of letting an
	// unresolved length reach codegen as `[-1 x T]`.
	for _, gp := range cps {
		if _, ok := out[gp.Name]; ok {
			continue
		}
		if gp.DefaultExpr != nil {
			if v, ok := c.resolveComptimeIntOk(gp.DefaultExpr); ok {
				out[gp.Name] = v
				continue
			}
		}
		c.bag.Error(diagnostics.EConstEval, callSpan,
			"could not infer const generic argument %s; name it explicitly, as in f[%s](...)",
			gp.Name, "N")
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// bindConstFromType walks one declared parameter type alongside the actual
// argument type, binding every array length that names a const parameter.
func (c *checker) bindConstFromType(decl ast.Type, actual *Type, isConst map[string]bool, valueType map[string]string, out map[string]int64, span diagnostics.Span) {
	if decl == nil || actual == nil {
		return
	}
	at, ok := decl.(*ast.ArrayType)
	if !ok {
		return
	}
	if id, ok := at.Len.(*ast.Ident); ok && len(id.Path) == 1 && isConst[id.Path[0]] {
		name := id.Path[0]
		if actual.Kind == TypeArray && actual.Len >= 0 {
			v := int64(actual.Len)
			if prev, seen := out[name]; seen && prev != v {
				c.bag.Error(diagnostics.EConstMismatch, span,
					"const generic arguments disagree for %s: %d and %d", name, prev, v)
				return
			}
			if vt, ok := valueType[name]; ok && !constFits(vt, v) {
				c.bag.Error(diagnostics.EConstRange, span,
					"const generic value %d is out of range for %s", v, vt)
				return
			}
			out[name] = v
		}
	}
	// Recurse through element types so a nested `[[f64; N]; M]` binds both
	// parameters, and a slice's element type still binds.
	if actual.Kind == TypeArray || actual.Kind == TypeSlice {
		c.bindConstFromType(at.Elem, actual.Elem, isConst, valueType, out, span)
	}
}
