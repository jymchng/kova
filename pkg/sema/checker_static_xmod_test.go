package sema

import (
	"testing"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
	"github.com/kova/kova-compiler/pkg/parser"
	"github.com/kova/kova-compiler/pkg/source"
)

// Tests for two modules declaring a static with the same unqualified name.
//
// A static used to be registered by its bare name only, so the second module's
// `static x` overwrote the first's entry in Symbols.Statics and a read inside
// the first module resolved to the other module's *Static. Nothing filled that
// *Static's Type until its own module was checked, so the read lowered to a
// load of `void` - llc rejected the module with "void type only allowed for
// function results" while the branch condition became the undefined value
// `%un`.
//
// The two halves of the fix are what these tests pin: a static is resolved
// through its own module's symbol table (distinct Path/LLVMName per module) and
// its *declared* type is filled in for every module before any body is checked,
// so a qualified read from a third module carries the real type.

const staticSameNameLeft = `
pub static x: bool = false
pub static n: i32 = 1

pub fn set_x(v: bool) {
    x = v
}

pub fn get_x() -> bool {
    return x
}
`

const staticSameNameRight = `
pub static x: bool = false
pub static n: i32 = 2

pub fn set_x(v: bool) {
    x = v
}

pub fn get_x() -> bool {
    return x
}
`

const staticSameNameMain = `
mod left
mod right

fn main() {
    let p: bool = left::x
    let q: bool = right::x
    left::set_x(true)
    println(left::get_x())
    println(right::get_x())
}
`

// analyzeTriple checks main.kova plus two child modules in one program.
func analyzeTriple(t *testing.T, leftSrc, rightSrc, mainSrc string) (*diagnostics.Bag, *Program) {
	t.Helper()
	bag := diagnostics.NewBag()
	parse := func(name, src string) *ast.File {
		return parser.New(source.New(name, src), bag).ParseFile()
	}
	mainAST := parse("main.kova", mainSrc)
	leftAST := parse("left.kova", leftSrc)
	rightAST := parse("right.kova", rightSrc)
	prog := AnalyzeModules([]*ast.File{mainAST, leftAST, rightAST}, []string{"", "left", "right"}, bag)
	return bag, prog
}

// staticsByName returns every static called name, keyed by its mangled path.
func staticsByName(prog *Program, name string) map[string]*Static {
	out := map[string]*Static{}
	for _, m := range prog.Modules {
		for _, s := range m.Statics {
			if s.Name == name {
				out[s.Path] = s
			}
		}
	}
	return out
}

// TestSameNamedStaticsKeepTheirOwnStorage: `left::x` and `right::x` are two
// statics, each typed bool from its own declaration, each with its own symbol.
func TestSameNamedStaticsKeepTheirOwnStorage(t *testing.T) {
	bag, prog := analyzeTriple(t, staticSameNameLeft, staticSameNameRight, staticSameNameMain)
	requireNoErrors(t, bag)

	xs := staticsByName(prog, "x")
	if len(xs) != 2 {
		t.Fatalf("found %d statics named x (%v), want 2 - one per module", len(xs), xs)
	}
	names := map[string]bool{}
	for path, s := range xs {
		if s.Type == nil || s.Type.Kind != TypeBool {
			t.Errorf("static %s has type %v, want bool (a nil type is what lowered to `void`)", path, s.Type)
		}
		if s.LLVMName == "" {
			t.Errorf("static %s has no LLVM symbol", path)
		}
		if names[s.LLVMName] {
			t.Errorf("two statics share the LLVM symbol %q; one module's read would reach the other's storage", s.LLVMName)
		}
		names[s.LLVMName] = true
	}

	ns := staticsByName(prog, "n")
	if len(ns) != 2 {
		t.Fatalf("found %d statics named n, want 2", len(ns))
	}
	for path, s := range ns {
		if s.Type == nil || s.Type.Kind != TypeI32 {
			t.Errorf("static %s has type %v, want i32", path, s.Type)
		}
	}
}

// TestQualifiedStaticReadIsTyped: a read of another module's static in a body
// that is checked before that module has been checked still has the static's
// declared type, because every static's declared type is resolved up front.
func TestQualifiedStaticReadIsTyped(t *testing.T) {
	bag, prog := analyzeTriple(t, staticSameNameLeft, staticSameNameRight, staticSameNameMain)
	requireNoErrors(t, bag)

	for i, mod := range []string{"left", "right"} {
		// The *initialiser's* type, not the annotation: an annotation is `bool`
		// whether or not the read resolved, so only the lowered expression shows
		// whether the static's declared type was known when the body was checked.
		init, _ := letExpr(t, prog, "main", i)
		if init == nil {
			t.Fatalf("`let` #%d reading %s::x has no initialiser", i, mod)
		}
		if ty := init.Type(); ty == nil || ty.Kind != TypeBool {
			t.Errorf("`let` reading %s::x lowered to type %v, want bool (nil is what printed nothing and emitted `void`)", mod, ty)
		}
	}
}
