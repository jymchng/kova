package sema

import (
	"strings"
	"testing"
)

// Tests for monomorphizing an impl method (and a struct literal) of a generic
// owner that is declared in *another* module.
//
// The generic monomorphizers build the owner's type-argument env from the
// declaring struct's field *type expressions*: those are what maps a generic
// param onto the receiver field that mentions it (`Wrapper[i32]` -> T = i32).
// The lookup used to scan c.cur.Structs only, so for an imported generic type
// (`mod wrap; use wrap::Wrapper`) the list was empty, the owner's type arguments
// were never inferred and the instantiation degraded to `wrap::Wrapper$unit`:
// a `{}` receiver, `{}` fields and a `void` result, which llc rejects with
// "void type only allowed for function results" or
// "'%call.2' defined with type '{ i32 }' but expected '{}'".
//
// The same generic method works while the struct and its impl live in the entry
// module, which is what tests/integration/test_generic_method_self_return
// covers; these tests pin the cross-module direction.

// crossModuleGenericProgram parses an imported `wrap.kova` and a `main.kova`
// that only imports and uses it, then runs the real front end over both. The
// entry module is listed first, so the checker visits the importing module
// before the module holding the generic type.
func crossModuleGenericProgram(t *testing.T, modSrc, mainSrc string) *Program {
	t.Helper()
	bag, prog := analyzeModulePair(t, "wrap", modSrc, mainSrc)
	if bag.HasErrors() {
		t.Fatalf("program must type-check, got: %v", bag.All())
	}
	return prog
}

// TestCrossModuleGenericMethodMonomorphized is the direct regression test for
// the imported generic owner: every impl method must be monomorphized for the
// receiver's concrete type argument (`wrap::Wrapper$i32`), with a real i32 field
// and a real struct result - not a unit-valued owner.
func TestCrossModuleGenericMethodMonomorphized(t *testing.T) {
	modSrc := `
pub struct Wrapper[T] { pub v: T }

impl[T] Wrapper[T] {
    pub fn dupExplicit(self) -> Wrapper[T] { return self; }
    pub fn dupSelf(self) -> Self { return self; }
    pub fn get(self) -> T { return self.v; }
}

pub fn make(v: i32) -> Wrapper[i32] { return Wrapper { v: v }; }
`
	mainSrc := `
mod wrap
use wrap::Wrapper
use wrap::make

fn main() {
    let w: Wrapper[i32] = make(4);
    println(w.v);
    println(w.dupExplicit().v);
    println(w.dupSelf().get());
    println(w.get());
}
`
	prog := crossModuleGenericProgram(t, modSrc, mainSrc)

	const wantOwner = "wrap::Wrapper$i32"
	// Symbols.Functions holds both the uninstantiated generic method templates
	// (registered under `wrap::Wrapper::dupSelf`, no return type resolved yet)
	// and the monomorphized specs (`...$i32`). Only the latter carry the
	// substituted owner type this test is about.
	seen := map[string]bool{}
	for _, spec := range prog.Symbols.Functions {
		if spec == nil || spec.Impl == nil {
			continue
		}
		i := strings.LastIndex(spec.Path, "$")
		if i < 0 {
			continue // the generic template, not a monomorphization
		}
		suffix := spec.Path[i+1:]
		seen[spec.Name+"$"+suffix] = true
		if suffix == "unit" {
			t.Errorf("method %s monomorphized as %q: the owner's type argument was lost",
				spec.Name, spec.Path)
			continue
		}
		if suffix != "i32" {
			t.Errorf("method %s monomorphized as %q, want an $i32 instantiation", spec.Name, spec.Path)
			continue
		}
		if spec.RetType == nil {
			t.Errorf("method %s has no return type", spec.Name)
			continue
		}
		if spec.Name == "get" {
			// `fn get(self) -> T` must return the receiver's type argument.
			if spec.RetType.Kind != TypeI32 {
				t.Errorf("method get returns %v, want i32", spec.RetType)
			}
			continue
		}
		// `-> Self` and `-> Wrapper[T]` must both resolve to the
		// monomorphized owner, with its field substituted.
		if spec.RetType.Kind != TypeStruct || spec.RetType.Path != wantOwner {
			t.Errorf("method %s returns %s (kind %d), want the monomorphised owner %s",
				spec.Name, spec.RetType.Path, spec.RetType.Kind, wantOwner)
			continue
		}
		if len(spec.RetType.Fields) != 1 || spec.RetType.Fields[0].Name != "v" {
			t.Fatalf("method %s returns %s with fields %v, want a single field v",
				spec.Name, wantOwner, spec.RetType.Fields)
		}
		if spec.RetType.Fields[0].Type == nil || spec.RetType.Fields[0].Type.Kind != TypeI32 {
			t.Errorf("method %s: field v has type %v, want i32", spec.Name, spec.RetType.Fields[0].Type)
		}
		if spec.RetType.Size != 4 {
			t.Errorf("method %s: %s has size %d, want 4 (a unit-valued owner would have size 0)",
				spec.Name, wantOwner, spec.RetType.Size)
		}
	}
	for _, want := range []string{"dupExplicit$i32", "dupSelf$i32", "get$i32"} {
		if !seen[want] {
			t.Errorf("no %s instantiation was registered (saw %v)", want, seen)
		}
	}
}

// TestCrossModuleGenericStructLiteralMonomorphized covers the same declaration
// lookup from the construction side: struct literals written in the importing
// module - annotated, inferred and turbofish - must all instantiate the
// imported generic type with the concrete element type instead of a unit-valued
// owner.
func TestCrossModuleGenericStructLiteralMonomorphized(t *testing.T) {
	modSrc := `
pub struct Wrapper[T] { pub v: T }
pub fn make(v: i32) -> Wrapper[i32] { return Wrapper { v: v }; }
`
	mainSrc := `
mod wrap
use wrap::Wrapper
use wrap::make

fn main() {
    let a: Wrapper[i32] = make(4);
    println(a.v);
    let b: Wrapper[i32] = Wrapper { v: 5 };
    println(b.v);
    let c: Wrapper[i32] = Wrapper[i32] { v: 6 };
    println(c.v);
}
`
	prog := crossModuleGenericProgram(t, modSrc, mainSrc)
	fn := findFunction(t, prog, "main")
	if fn == nil || fn.Body == nil {
		t.Fatalf("main body not found")
	}

	const wantOwner = "wrap::Wrapper$i32"
	locals := 0
	for _, st := range fn.Body.Stmts {
		ls, ok := st.(*LetStmt)
		if !ok {
			continue
		}
		locals++
		if ls.Ty == nil || ls.Ty.Path != wantOwner {
			t.Errorf("local %s has type %v, want %s", ls.Name, ls.Ty, wantOwner)
			continue
		}
		if ls.Ty.Size != 4 {
			t.Errorf("local %s: %s has size %d, want 4 (a unit-valued owner would have size 0)",
				ls.Name, wantOwner, ls.Ty.Size)
		}
	}
	if locals != 3 {
		t.Errorf("expected 3 locals in main, found %d", locals)
	}
}
