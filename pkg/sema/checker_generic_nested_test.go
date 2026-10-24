package sema

import (
	"strings"
	"testing"
)

// The three tests in this file are the proof PRD p1-03 sections 8, 13 and 14
// ask for and the earlier suite did not have: a generic *type argument that is
// itself built from the caller's type parameter*, used through a turbofish.
//
// Before the fix, `id[Box[T]](...)` written inside `fn wrap[T]` was checked
// against `wrap`'s own `T` instead of `Box[T]`'s instantiation, so the program
// below was rejected with
//
//	error[E-CALL-112]: type mismatch in call to `id`:
//	    argument 1 has type .::Box, but the parameter has type i32
//
// and the two instantiations of one generic function at two different
// *composite* type arguments mangled to one symbol (`id$Box`), so the second
// was never emitted and llc rejected the module:
//
//	'%call.12' defined with type '{ i32 }' but expected '{ double }'

// nestedGenericSrc instantiates `id` at a composite type argument from inside a
// generic function, i.e. at two different instantiations of `wrap`.
const nestedGenericSrc = `
struct Box[T] {
    v: T,
}

fn id[T](x: T) -> T {
    return x
}

fn wrap[T](x: T) -> Box[T] {
    return id[Box[T]](Box[T] { v: x })
}

fn main() {
    let a = wrap[i32](7)
    println(a.v)
}
`

// TestTurbofishCompositeTypeArgumentIsCheckedAtTheInstantiation is acceptance
// criterion "turbofish resolves ambiguity" applied to a type argument that is
// built from the caller's type parameter: the argument must be compared with the
// *instantiated* parameter type (`Box[i32]`), not with the caller's `T` (i32).
func TestTurbofishCompositeTypeArgumentIsCheckedAtTheInstantiation(t *testing.T) {
	prog, bag := analyzeTurbofishSrc(t, nestedGenericSrc)
	if bag.HasErrors() {
		t.Fatalf("a composite turbofish type argument must be accepted, got %v", messagesOf(bag))
	}
	// `id` must really be instantiated at Box[i32]: one instantiation, with the
	// field type substituted, not one at unit and not one at the caller's T.
	var insts []*Function
	for _, fn := range prog.Symbols.Functions {
		// Only instantiations carry the "$<type args>" suffix; the generic
		// declaration itself is registered under its plain name.
		if fn.Name == "id" && strings.Contains(fn.LLVMName, "$") {
			insts = append(insts, fn)
		}
	}
	if len(insts) != 1 {
		t.Fatalf("id was instantiated %d times, want 1", len(insts))
	}
	inst := insts[0]
	if len(inst.Params) != 1 || inst.Params[0].Type == nil {
		t.Fatalf("id instance has params %+v", inst.Params)
	}
	pt := inst.Params[0].Type
	if pt.Kind != TypeStruct || len(pt.Fields) != 1 {
		t.Fatalf("id's parameter type resolved to %+v, want Box[i32]", pt)
	}
	if ft := pt.Fields[0].Type; ft == nil || ft.Kind != TypeI32 {
		t.Fatalf("Box[i32].v resolved to %v, want i32", ft)
	}
}

// TestGenericArgumentMismatchNamesTheInstantiatedParameter checks the other
// direction of the same rule: a genuine mismatch is still reported, and it names
// the type the argument had to be usable at. With the argument checked against
// the declaration, the diagnostic claimed `i32` (the caller's `T`) for a call
// instantiated at `i64`.
func TestGenericArgumentMismatchNamesTheInstantiatedParameter(t *testing.T) {
	_, bag := analyzeTurbofishSrc(t, `
fn pick[T](a: T, b: T) -> T {
    return a
}

fn g[T](x: i64) -> i64 {
    return pick[i64](x, "s")
}

fn main() {
    println(g[i32](1))
}
`)
	if !bag.HasErrors() {
		t.Fatal("expected a diagnostic for the &str argument")
	}
	if !hasMessageContaining(bag, "has type i64") {
		t.Fatalf("the mismatch must name the instantiated parameter type i64, got %v", messagesOf(bag))
	}
}

// TestCompositeTypeArgumentsGetDistinctSymbols is PRD p1-03 sections 8 and 14:
// "each concrete instantiation has a unique mangled symbol". Two instantiations
// of one generic function at two different instantiations of one generic struct
// are two different functions, so they cannot share a symbol - sharing one meant
// the second body was never emitted and the call to it returned the first
// instantiation's value, which llc rejects outright.
func TestCompositeTypeArgumentsGetDistinctSymbols(t *testing.T) {
	prog, bag := analyzeTurbofishSrc(t, `
struct Box[T] {
    v: T,
}

fn id[T](x: T) -> T {
    return x
}

fn asi32(x: i32) -> Box[i32] {
    return id[Box[i32]](Box[i32] { v: x })
}

fn asf64(x: f64) -> Box[f64] {
    return id[Box[f64]](Box[f64] { v: x })
}

fn main() {
    println(asi32(4).v)
    println(asf64(2.5).v)
}
`)
	if bag.HasErrors() {
		t.Fatalf("both instantiations must be accepted, got %v", messagesOf(bag))
	}
	syms := map[string]string{}
	for _, fn := range prog.Symbols.Functions {
		if fn.Name != "id" || !strings.Contains(fn.LLVMName, "$") {
			continue
		}
		if prev, dup := syms[fn.LLVMName]; dup {
			t.Fatalf("instantiations %s and %s share the symbol %s", prev, fn.Path, fn.LLVMName)
		}
		syms[fn.LLVMName] = fn.Path
	}
	if len(syms) != 2 {
		t.Fatalf("got %d instantiations of id, want 2 (%v)", len(syms), syms)
	}
	var names []string
	for name := range syms {
		names = append(names, name)
	}
	joined := strings.Join(names, " ")
	if !strings.Contains(joined, "Box_i32") || !strings.Contains(joined, "Box_f64") {
		t.Fatalf("the type arguments are missing from the mangled symbols: %v", names)
	}
}
