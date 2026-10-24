package sema

import "testing"

// Tests for `dyn Trait` resolution across module boundaries (goal #50).
//
// An impl block is registered on the program-global NamedTypes of its trait and
// its owner: the resolver looks the trait up by the LAST path segment of the
// impl's trait reference in Symbols.Types, and resolveImplMethods attaches the
// method to `im.Trait.Methods` / `im.Owner.Methods`. The *use* sites of a trait
// object, however, are not necessarily in the declaring module: a
// `let d: dyn Shape = Circle { .. }`, a `dyn Shape` parameter and a `d.area()`
// call all live in the importing module, whose `c.cur.Impls` holds only its own
// impl blocks. Scanning `c.cur.Impls` made every cross-module trait-object
// coercion and dispatch fail, even though the trait's NamedType did carry the
// impl's method and a program-wide scan found the impl (verified with a probe:
// `traitMethods=1 globalTraitImpls=1 curImpls=0`). The qualified spelling
// `dyn shape::Shape` was a second defect: the lookup used Path[1] (the module
// segment) instead of the last segment (the trait).

const dynXmodShapeSrc = `
pub trait Shape { fn area(self) -> i32; }
pub struct Circle { pub r: i32 }
impl Shape for Circle { fn area(self) -> i32 { return self.r * self.r * 3; } }
`

// TestCrossModuleDynTraitCoercionInImportingModule: the concrete -> dyn Trait
// coercion for a local annotated in the *importing* module must type-check, and
// the local must really be a trait object (not unit, which is what the failed
// lookup produced: "cannot assign shape::Circle to dyn Shape").
func TestCrossModuleDynTraitCoercionInImportingModule(t *testing.T) {
	mainSrc := `
mod shape
use shape::Shape
use shape::Circle

fn main() {
    let c = Circle { r: 2 };
    let d: dyn Shape = c;
    println(d.area());
}
`
	bag, prog := analyzeModulePair(t, "shape", dynXmodShapeSrc, mainSrc)
	requireNoErrors(t, bag)

	init, ty := letExpr(t, prog, "main", 1) // let #0 is `let c`
	if ty == nil || ty.Kind != TypeTraitObj || ty.Trait == nil {
		t.Fatalf("`let d` type = %v, want a dyn trait object", ty)
	}
	if ty.Trait.Name != "Shape" {
		t.Errorf("`let d` trait = %q, want Shape", ty.Trait.Name)
	}
	if _, ok := init.(*CoerceExpr); !ok {
		t.Errorf("`let d` initialiser is %T, want *CoerceExpr", init)
	}
}

// TestQualifiedDynTraitSpellingResolves: `dyn shape::Shape` must resolve to the
// same NamedTrait `dyn Shape` does (the impls are linked to the trait's short
// name in Symbols.Types), instead of reporting
// `unknown trait shape for dyn` and cascading into `to ()`.
func TestQualifiedDynTraitSpellingResolves(t *testing.T) {
	mainSrc := `
mod shape
use shape::Shape
use shape::Circle

fn main() {
    let c = Circle { r: 2 };
    let d: dyn shape::Shape = c;
    println(d.area());
}
`
	bag, prog := analyzeModulePair(t, "shape", dynXmodShapeSrc, mainSrc)
	requireNoErrors(t, bag)

	init, ty := letExpr(t, prog, "main", 1)
	if ty == nil || ty.Kind != TypeTraitObj || ty.Trait == nil {
		t.Fatalf("`let d` type = %v, want a dyn trait object", ty)
	}
	if ty.Trait.Name != "Shape" {
		t.Errorf("`let d` trait = %q, want Shape (the last path segment)", ty.Trait.Name)
	}
	if _, ok := init.(*CoerceExpr); !ok {
		t.Errorf("`let d` initialiser is %T, want *CoerceExpr", init)
	}
}

// TestCrossModuleDynTraitDispatchUsesImplMethod: `d.area()` on a trait object
// whose implementor is declared in another module must bind an actual impl
// method (with resolved parameter/return types), not the trait's declaration
// stub.
func TestCrossModuleDynTraitDispatchUsesImplMethod(t *testing.T) {
	mainSrc := `
mod shape
use shape::Shape
use shape::Circle

fn main() {
    let c = Circle { r: 2 };
    let d: dyn Shape = c;
    println(d.area());
}
`
	_, prog := analyzeModulePair(t, "shape", dynXmodShapeSrc, mainSrc)
	fn := findFn(t, prog, "main")
	var call *MethodCallExpr
	for _, st := range fn.Body.Stmts {
		es, ok := st.(*ExprStmt)
		if !ok {
			continue
		}
		if b, ok := es.X.(*BuiltinExpr); ok {
			for _, a := range b.Args {
				if mc, ok := a.(*MethodCallExpr); ok {
					call = mc
				}
			}
		}
	}
	if call == nil {
		t.Fatal("no `d.area()` call in main")
	}
	if call.Method == nil {
		t.Fatal("the dyn call has no impl method")
	}
	if call.Method.Impl == nil || call.Method.Impl.Trait == nil {
		t.Fatalf("the dyn call bound %q, which is not a trait impl method", call.Method.Name)
	}
	if call.Method.Owner == nil || call.Method.Owner.Name != "Circle" {
		t.Errorf("the dyn call bound %s::%s, want an impl method of Circle",
			call.Method.Owner.Name, call.Method.Name)
	}
	if call.Ty == nil || call.Ty.Kind != TypeI32 {
		t.Errorf("the dyn call type = %v, want i32", call.Ty)
	}
}

// TestUnknownTraitInDynIsReported: a `dyn` type naming no declared trait is
// rejected with a source-spanned diagnostic at the type, not silently typed as
// unit.
func TestUnknownTraitInDynIsReported(t *testing.T) {
	mainSrc := `
fn main() {
    let d: dyn Nope = 1;
    println(d.nope());
}
`
	bag, _ := analyzeModulePair(t, "shape", dynXmodShapeSrc, mainSrc)
	requireErrorContaining(t, bag, "unknown trait Nope for dyn")
}
