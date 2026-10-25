package parser

import (
	"testing"

	"github.com/kova/kova-compiler/pkg/ast"
)

// Tests for the surface syntax of const generic parameters (PRD p3-07).
//
// The PRD writes the parameter as `const N: usize` (section 7). Kova already
// had `comptime N: usize` for the same thing, and the two must denote the same
// parameter rather than two features: sema and monomorphization key on
// IsComptimeValue, so a `const` spelling that parsed as an ordinary type
// parameter named `const` — or that quietly failed — would break `[T; N]`
// silently rather than loudly. What is pinned here is exactly that: both
// spellings set IsComptimeValue, keep the declared ValueType, and keep their
// position relative to type parameters in the same list.

// constParamOf asserts gp is a compile-time value parameter with the given
// name and declared value type, and returns it.
func constParamOf(t *testing.T, gp ast.GenericParam, name, valueType string) ast.GenericParam {
	t.Helper()
	if !gp.IsComptimeValue {
		t.Fatalf("parameter %q is not marked IsComptimeValue", gp.Name)
	}
	if gp.Name != name {
		t.Errorf("parameter name = %q, want %q", gp.Name, name)
	}
	pt, ok := gp.ValueType.(*ast.PrimitiveType)
	if !ok {
		t.Fatalf("value type of %q is %T, want *ast.PrimitiveType", gp.Name, gp.ValueType)
	}
	if pt.Name != valueType {
		t.Errorf("value type of %q = %q, want %q", gp.Name, pt.Name, valueType)
	}
	return gp
}

// TestParseConstGenericFnParam pins the PRD's own spelling on a function, with
// the parameter used as an array length.
func TestParseConstGenericFnParam(t *testing.T) {
	f, bag := parse(t, `
fn dot[const N: usize](a: [f64; N], b: [f64; N]) -> f64 {
    return 0.0
}`)
	requireNoErrors(t, bag)
	fn, ok := f.Items[0].(*ast.FnDecl)
	if !ok {
		t.Fatalf("item is %T, want *ast.FnDecl", f.Items[0])
	}
	if len(fn.Generics) != 1 {
		t.Fatalf("expected 1 generic param, got %d", len(fn.Generics))
	}
	constParamOf(t, fn.Generics[0], "N", "usize")

	// `N` sizes the array, so it must survive as a plain identifier and not be
	// folded away at parse time: the value is only known at instantiation.
	at, ok := fn.Params[0].Type.(*ast.ArrayType)
	if !ok {
		t.Fatalf("parameter type is %T, want *ast.ArrayType", fn.Params[0].Type)
	}
	id, ok := at.Len.(*ast.Ident)
	if !ok {
		t.Fatalf("array length is %T, want *ast.Ident", at.Len)
	}
	if len(id.Path) != 1 || id.Path[0] != "N" {
		t.Errorf("array length = %v, want [N]", id.Path)
	}
}

// TestParseConstAndComptimeSpellingsAgree pins that `const N: usize` and
// `comptime N: usize` produce the same parameter, so the older spelling keeps
// working and the new one is not a second, divergent parse.
func TestParseConstAndComptimeSpellingsAgree(t *testing.T) {
	srcs := map[string]string{
		"const":    `fn f[const N: usize](a: [i32; N]) -> i32 { return N }`,
		"comptime": `fn f[comptime N: usize](a: [i32; N]) -> i32 { return N }`,
	}
	for spelling, src := range srcs {
		t.Run(spelling, func(t *testing.T) {
			f, bag := parse(t, src)
			requireNoErrors(t, bag)
			fn, ok := f.Items[0].(*ast.FnDecl)
			if !ok {
				t.Fatalf("item is %T, want *ast.FnDecl", f.Items[0])
			}
			if len(fn.Generics) != 1 {
				t.Fatalf("expected 1 generic param, got %d", len(fn.Generics))
			}
			constParamOf(t, fn.Generics[0], "N", "usize")
		})
	}
}

// TestParseConstGenericMixedWithTypeParam pins the ordering: a list can hold
// type parameters and const value parameters, and sema positional argument
// matching depends on each keeping its place.
func TestParseConstGenericMixedWithTypeParam(t *testing.T) {
	f, bag := parse(t, `struct Buffer[T, const N: usize] {
    data: [T; N],
    len: usize,
}`)
	requireNoErrors(t, bag)
	sd, ok := f.Items[0].(*ast.StructDecl)
	if !ok {
		t.Fatalf("item is %T, want *ast.StructDecl", f.Items[0])
	}
	if len(sd.Generics) != 2 {
		t.Fatalf("expected 2 generic params, got %d", len(sd.Generics))
	}
	if sd.Generics[0].IsComptimeValue {
		t.Error("the first parameter is a type parameter, not a const value")
	}
	if sd.Generics[0].Name != "T" {
		t.Errorf("first parameter name = %q, want %q", sd.Generics[0].Name, "T")
	}
	constParamOf(t, sd.Generics[1], "N", "usize")

	// The field's length still names the parameter.
	at, ok := sd.Fields[0].Type.(*ast.ArrayType)
	if !ok {
		t.Fatalf("field type is %T, want *ast.ArrayType", sd.Fields[0].Type)
	}
	id, ok := at.Len.(*ast.Ident)
	if !ok || len(id.Path) != 1 || id.Path[0] != "N" {
		t.Errorf("field array length = %v, want [N]", at.Len)
	}
}

// TestParseConstGenericDefault pins the optional default, which is the
// spelling a caller may omit: `[const N: usize = 4]`.
func TestParseConstGenericDefault(t *testing.T) {
	f, bag := parse(t, `fn f[const N: usize = 4](a: [i32; N]) -> i32 { return N }`)
	requireNoErrors(t, bag)
	fn, ok := f.Items[0].(*ast.FnDecl)
	if !ok {
		t.Fatalf("item is %T, want *ast.FnDecl", f.Items[0])
	}
	if len(fn.Generics) != 1 {
		t.Fatalf("expected 1 generic param, got %d", len(fn.Generics))
	}
	gp := constParamOf(t, fn.Generics[0], "N", "usize")
	if gp.DefaultExpr == nil {
		t.Fatal("const generic parameter has no default expression")
	}
	lit, ok := gp.DefaultExpr.(*ast.IntLit)
	if !ok {
		t.Fatalf("default expression is %T, want *ast.IntLit", gp.DefaultExpr)
	}
	if lit.Raw != "4" {
		t.Errorf("default expression = %q, want %q", lit.Raw, "4")
	}
}
