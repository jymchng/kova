package sema

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
	"github.com/kova/kova-compiler/pkg/parser"
	"github.com/kova/kova-compiler/pkg/source"
)

// Tests for cross-module enum payload patterns.
//
// When a payload-carrying enum is exported by one module and matched in another
// one, the pattern checker reads the variant's declared fields
// (`variant.Fields[i].Type`) to type the payload bindings and to check the
// arity. Those fields are resolved lazily, and for a *generic* enum they are
// only built per instantiation, so an imported enum could still look field-less
// at that point: the match was rejected with "enum variant Shape::Circle binds
// 0 field(s), but the pattern has 1" and every binding was additionally
// reported as an undefined name, even though the identical match inside the
// declaring module compiled.

// analyzeModulePair parses `main.kova` and an imported `modName.kova` and runs
// the real front end over both, exactly like `kova check main.kova` does for a
// single-file entry point. The entry module is listed first so the checker
// visits the importing module before the module holding the enum.
func analyzeModulePair(t *testing.T, modName, modSrc, mainSrc string) (*diagnostics.Bag, *Program) {
	t.Helper()
	bag := diagnostics.NewBag()
	modFile := source.New(modName+".kova", modSrc)
	mainFile := source.New("main.kova", mainSrc)
	modAST := parser.New(modFile, bag).ParseFile()
	mainAST := parser.New(mainFile, bag).ParseFile()
	prog := AnalyzeModules([]*ast.File{mainAST, modAST}, []string{"", modName}, bag)
	return bag, prog
}

// TestCrossModuleEnumPayloadPatternFieldsResolved is the direct regression test
// for the imported-enum payload pattern: the match lives in the *importing*
// module and binds payloads, which must type-check with no diagnostics at all.
func TestCrossModuleEnumPayloadPatternFieldsResolved(t *testing.T) {
	modSrc := `
pub enum Shape {
    Circle(i32),
    Rect(i32, i32),
    Point,
}

pub fn mk_circle(r: i32) -> Shape { return Shape::Circle(r); }
`
	mainSrc := `
mod shape use Shape
use shape::mk_circle

fn area(s: Shape) -> i32 {
    match s {
        Shape::Circle(r) => r * r,
        Shape::Rect(w, h) => w * h,
        Shape::Point => 0,
    }
}

fn main() {
    println(area(mk_circle(6)));
    println(area(Shape::Rect(2, 5)));
    println(area(Shape::Point));
}
`
	bag, prog := analyzeModulePair(t, "shape", modSrc, mainSrc)
	if bag.HasErrors() {
		t.Fatalf("cross-module payload patterns must type-check, got: %v", bag.All())
	}

	// The binding types must be the declared payload types, not Unit: an
	// unresolved variant would have bound `r`, `w` and `h` to Unit.
	// findFunction (sema_test.go) walks the entry module, which is the module
	// the match under test lives in.
	fn := findFunction(t, prog, "area")
	if fn.Body == nil {
		t.Fatalf("area() has no checked body")
	}
	// The trailing match of `area` is rewritten into a returned MatchExpr by
	// checkBlock, so reuse the helper the exhaustiveness tests use and require
	// the arms to carry payload patterns typed from the imported enum's
	// declared fields.
	me := matchExprInBody(t, fn)
	arms := me.Arms
	if len(arms) != 3 {
		t.Fatalf("expected 3 arms, got %d", len(arms))
	}
	ep, ok := arms[0].Pattern.(*EnumPat)
	if !ok {
		t.Fatalf("first arm should be an enum pattern, got %T", arms[0].Pattern)
	}
	if len(ep.Subs) != 1 {
		t.Fatalf("Shape::Circle(r) should bind 1 payload field, got %d", len(ep.Subs))
	}
	bind, ok := ep.Subs[0].(*IdentPat)
	if !ok || bind.Var == nil {
		t.Fatalf("payload should be bound by an identifier pattern, got %T", ep.Subs[0])
	}
	if bind.Var.Type == nil || bind.Var.Type.Kind != TypeI32 {
		t.Fatalf("payload binding r should have the declared type i32, got %v", bind.Var.Type)
	}
}

// TestCrossModuleGenericEnumPayloadPatternArity covers the path this bug was
// reported on for a *generic* enum: resolveEnumFields skips generic
// declarations, so the declaration-level fallback has to supply the variant
// field lists. The program below has an unrelated error (the scrutinee is
// undefined), and the only diagnostic must be that error - no bogus
// "binds 0 field(s)" arity complaint for the imported generic enum's variants.
func TestCrossModuleGenericEnumPayloadPatternArity(t *testing.T) {
	modSrc := `
pub enum Shape[T] {
    Circle(T),
    Rect(T, T),
    Point,
}
`
	mainSrc := `
mod shape use Shape

fn area() -> i32 {
    match nosuchvalue {
        Shape::Circle(r) => 1,
        Shape::Rect(w, h) => 2,
        Shape::Point => 0,
    }
}

fn main() { println(area()); }
`
	bag, _ := analyzeModulePair(t, "shape", modSrc, mainSrc)
	if !bag.HasErrors() {
		t.Fatalf("the undefined scrutinee must still be reported")
	}
	for _, d := range bag.All() {
		if strings.Contains(d.Message, "binds 0 field(s)") {
			t.Fatalf("imported generic enum variants must expose their fields to the pattern checker, got: %v", bag.All())
		}
		if strings.Contains(d.Message, "undefined name r") || strings.Contains(d.Message, "undefined name w") {
			t.Fatalf("payload bindings must be defined from the declared field list, got: %v", bag.All())
		}
	}
	if !strings.Contains(firstError(bag), "undefined name nosuchvalue") {
		t.Fatalf("expected the real scrutinee error, got: %v", bag.All())
	}
}

// TestCrossModuleEnumExhaustivenessSeesPayloadVariants pins the other consumer
// of the variant list: the exhaustiveness pass. A match in the importing module
// that omits `Point` must name the missing variant, which is only possible when
// the pass sees the same variant list the pattern checker does.
func TestCrossModuleEnumExhaustivenessSeesPayloadVariants(t *testing.T) {
	modSrc := `
pub enum Shape {
    Circle(i32),
    Rect(i32, i32),
    Point,
}
`
	mainSrc := `
mod shape use Shape

fn area(s: Shape) -> i32 {
    match s {
        Shape::Circle(r) => r * r,
        Shape::Rect(w, h) => w * h,
    }
}

fn main() { println(area(Shape::Point)); }
`
	bag, _ := analyzeModulePair(t, "shape", modSrc, mainSrc)
	if !bag.HasErrors() {
		t.Fatalf("a cross-module match that omits Point must be rejected, got: %v", bag.All())
	}
	msg := firstError(bag)
	if !strings.Contains(msg, "Point") || !strings.Contains(msg, "Shape") {
		t.Fatalf("expected a missing-variant diagnostic naming Shape::Point, got: %v", bag.All())
	}
}
