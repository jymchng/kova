package sema

import (
	"strings"
	"testing"
)

// TestImplMethodLLVMNamesIncludeTraitArgs pins the fix for the duplicate-symbol
// bug: two legitimately distinct impls of one trait for one owner type (for
// example `impl From<IoErr> for AppErr` and `impl From<ParseErr> for AppErr`,
// or `impl Conv<A> for C` and `impl Conv<B> for C`) used to mangle their
// methods to the same LLVM symbol, so codegen emitted a duplicate definition and
// llc rejected the module with "invalid redefinition of function". The
// implemented trait's source spelling, including its type arguments, is now part
// of each method's symbol (see Impl.TraitKey / implMethodLLVMBase).
func TestImplMethodLLVMNamesIncludeTraitArgs(t *testing.T) {
	const src = `struct A { x: i32 }
struct B { x: i32 }
struct C { x: i32 }
trait Conv[T] { fn conv(v: T) -> Self; }
impl Conv<A> for C { fn conv(v: A) -> Self { return C { x: v.x }; } }
impl Conv<B> for C { fn conv(v: B) -> Self { return C { x: v.x }; } }
fn main() { println(1); }`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)

	names := map[string]bool{}
	for _, im := range prog.Modules[0].Impls {
		for _, f := range im.Methods {
			names[f.LLVMName] = true
		}
	}
	if len(names) != 2 {
		t.Fatalf("expected 2 distinct impl-method symbols, got %d: %v", len(names), names)
	}
	var io, parse bool
	for name := range names {
		if strings.Contains(name, "Conv_A_") {
			io = true
		}
		if strings.Contains(name, "Conv_B_") {
			parse = true
		}
	}
	if !io || !parse {
		t.Fatalf("expected both symbols to name the trait's type arguments, got: %v", names)
	}
}

// TestInherentImplMethodSymbolSpellingUnchanged guards the other half of the
// change: only trait-impl methods gained the trait suffix, so an inherent method
// keeps its historical "Owner_method" symbol.
func TestInherentImplMethodSymbolSpellingUnchanged(t *testing.T) {
	const src = `struct C { x: i32 }
impl C { fn new(x: i32) -> Self { return C { x: x }; } }
fn main() { let c = C::new(1); println(c.x); }`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)

	var got []string
	for _, im := range prog.Modules[0].Impls {
		for _, f := range im.Methods {
			got = append(got, f.LLVMName)
		}
	}
	if len(got) != 1 {
		t.Fatalf("expected 1 inherent impl method, got %v", got)
	}
	if !strings.HasSuffix(got[0], "C_new") || strings.Contains(got[0], "Conv") {
		t.Fatalf("inherent method symbol = %q, want the historical C_new spelling", got[0])
	}
}
