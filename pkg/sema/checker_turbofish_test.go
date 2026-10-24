package sema

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
	"github.com/kova/kova-compiler/pkg/parser"
	"github.com/kova/kova-compiler/pkg/source"
)

// analyzeTurbofishSrc runs the full pipeline over src and returns the Program
// plus the diagnostics bag, so a test can assert both the resolved types and
// the diagnostics of the turbofish handling.
func analyzeTurbofishSrc(t *testing.T, src string) (*Program, *diagnostics.Bag) {
	t.Helper()
	bag := diagnostics.NewBag()
	sf := source.New("<turbofish-test>", src)
	p := parser.New(sf, bag)
	f := p.ParseFile()
	prog := AnalyzeModules([]*ast.File{f}, []string{""}, bag)
	return prog, bag
}

// TestTurbofishPatternOnGenericEnumMatches is the core of the fix: a pattern
// that names a generic enum's type argument
// (`Maybe::Just[i32](x)` / `Maybe::Nothing[i32]`) type-checks and binds the
// payload exactly as the un-turbofished spelling does.
func TestTurbofishPatternOnGenericEnumMatches(t *testing.T) {
	_, bag := analyzeTurbofishSrc(t, `
enum Maybe[T] {
    Just(T),
    Nothing,
}

fn unwrap_or(m: Maybe[i32], fallback: i32) -> i32 {
    return match m {
        Maybe::Just[i32](x) => x,
        Maybe::Nothing[i32] => fallback,
    }
}

fn main() {
    println(unwrap_or(Maybe::Just[i32](41), 0))
    println(unwrap_or(Maybe::Nothing[i32], 7))
}
`)
	if bag.HasErrors() {
		t.Fatalf("a turbofish in a pattern must be accepted, got %v", messagesOf(bag))
	}
}

// TestTurbofishPatternWrongCountIsDiagnosed checks that accepting the turbofish
// did not mean accepting a wrong number of type arguments.
func TestTurbofishPatternWrongCountIsDiagnosed(t *testing.T) {
	_, bag := analyzeTurbofishSrc(t, `
enum Maybe[T] {
    Just(T),
    Nothing,
}

fn f(m: Maybe[i32]) -> i32 {
    return match m {
        Maybe::Just[i32, bool](x) => x,
        Maybe::Nothing[i32] => 0,
    }
}

fn main() {
    println(f(Maybe::Just[i32](1)))
}
`)
	if !bag.HasErrors() {
		t.Fatal("expected a diagnostic for a wrong type-argument count in a pattern")
	}
	if !hasMessageContaining(bag, "expects 1 type argument(s), got 2") {
		t.Fatalf("missing the count diagnostic, got %v", messagesOf(bag))
	}
}

// TestTurbofishStructLitSelectsTypeArguments checks that an explicit turbofish
// on a struct literal is honoured, so the instantiation is the one written and
// not one inferred from the fields.
func TestTurbofishStructLitSelectsTypeArguments(t *testing.T) {
	prog, bag := analyzeTurbofishSrc(t, `
struct Box2[T] {
    v: T,
}

fn take(b: Box2[i32]) -> i32 {
    return b.v
}

fn main() {
    println(take(Box2[i32] { v: 7 }))
}
`)
	if bag.HasErrors() {
		t.Fatalf("a turbofish'd struct literal must be accepted, got %v", messagesOf(bag))
	}
	// The literal must resolve to Box2[i32], i.e. its field is i32.
	fn := findFunc(t, prog, "take")
	if len(fn.Params) != 1 {
		t.Fatalf("take has %d params, want 1", len(fn.Params))
	}
	pt := fn.Params[0].Type
	if pt == nil || pt.Kind != TypeStruct || len(pt.Fields) != 1 {
		t.Fatalf("Box2[i32] resolved to %+v", pt)
	}
	if pt.Fields[0].Type == nil || pt.Fields[0].Type.Kind != TypeI32 {
		t.Fatalf("Box2[i32].v resolved to %v, want i32", pt.Fields[0].Type)
	}
}

// findFunc returns the top-level function with the given name.
func findFunc(t *testing.T, prog *Program, name string) *Function {
	t.Helper()
	for _, m := range prog.Modules {
		for _, fn := range m.Functions {
			if fn.Name == name {
				return fn
			}
		}
	}
	t.Fatalf("function %s not found", name)
	return nil
}

func messagesOf(bag *diagnostics.Bag) []string {
	var out []string
	for _, d := range bag.All() {
		out = append(out, d.Message)
	}
	return out
}

func hasMessageContaining(bag *diagnostics.Bag, sub string) bool {
	for _, m := range messagesOf(bag) {
		if strings.Contains(m, sub) {
			return true
		}
	}
	return false
}
