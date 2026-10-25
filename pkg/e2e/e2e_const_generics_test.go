package e2e

import (
	"strings"
	"testing"
)

// PRD p3-07 section 8 makes two claims that only the emitted IR can settle:
// "each distinct `N` produces a distinct monomorphized type", and "`N` is
// substituted before layout and codegen". A type-checking test can see neither
// - it sees one function symbol with a parameter - so the checks below compile
// a program that instantiates the same generic at two values and read the
// definitions back.
//
// The failure mode this pins is not hypothetical: before the const parameter
// was threaded through monomorphization, an unresolved length reached llc as
// `[-1 x T]` or as a unit-valued field, and the program either failed to build
// with "void type only allowed for function results" or read the wrong slot.
const constGenericProgram = `
fn size[const N: i32](a: [i32; N]) -> i32 {
    return N
}

fn main() {
    println(size([1, 2]))
    println(size([1, 2, 3, 4]))
}
`

// TestConstGenericIRHasOneDefinitionPerValue: two calls with different array
// lengths must lower to two definitions whose parameter is the fixed-size array
// the caller passes, and the compiler must not reuse one definition for both.
func TestConstGenericIRHasOneDefinitionPerValue(t *testing.T) {
	r := CompileOK(t, constGenericProgram, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	ir := r.LLVMIR
	// The value is part of the instance's identity: the same source function
	// specialises to a symbol per N.
	for _, want := range []string{
		"@kova___size$_N2(",
		"@kova___size$_N4(",
	} {
		if !strings.Contains(ir, want) {
			t.Fatalf("missing const-generic instantiation %s; defines:\n%s",
				want, defineLines(ir))
		}
	}
	// ... and each definition carries the width it was instantiated at, which
	// is what makes the two symbols different types rather than different names.
	for _, want := range []string{
		"@kova___size$_N2([2 x i32]",
		"@kova___size$_N4([4 x i32]",
	} {
		if !strings.Contains(ir, want) {
			t.Errorf("missing definition %s with its fixed-size parameter; defines:\n%s",
				want, defineLines(ir))
		}
	}
	// Both call sites pass an array *value* of the matching width: a call that
	// passed a differently sized value would be a caller/callee mismatch llc
	// rejects, so this also proves the call was rewritten, not just the callee.
	for _, want := range []string{
		"call i32 @kova___size$_N2([2 x i32]",
		"call i32 @kova___size$_N4([4 x i32]",
	} {
		if !strings.Contains(ir, want) {
			t.Errorf("missing call %s", want)
		}
	}
	// An unresolved length is the signature of the bug this feature fixes: the
	// value was inferred from the argument, so no `-1` length may survive.
	if strings.Contains(ir, "-1 x i32") {
		t.Errorf("an unresolved array length reached codegen; IR:\n%s", firstLines(ir, 60))
	}
}

// TestConstGenericIRInferredWithoutTurbofish: the value must come from the
// argument, so the spelling the PRD uses at its call sites (`dot(a, b)`, no
// explicit `[3]`) instantiates exactly like the explicit form. If inference
// silently fell back to one instantiation, the second call would print the
// first length and the IR would contain a single `_N2` definition used twice.
func TestConstGenericIRInferredWithoutTurbofish(t *testing.T) {
	r := CompileOK(t, constGenericProgram, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	ir := r.LLVMIR
	if got := strings.Count(ir, "= call i32 @kova___size$_N2("); got != 1 {
		t.Errorf("expected exactly one call to the N=2 instance, got %d", got)
	}
	if got := strings.Count(ir, "= call i32 @kova___size$_N4("); got != 1 {
		t.Errorf("expected exactly one call to the N=4 instance, got %d", got)
	}
	// No generic definition may survive alongside the specialised ones.
	if strings.Contains(ir, "@kova___size$(") {
		t.Errorf("the uninstantiated generic was emitted; defines:\n%s", defineLines(ir))
	}
}

// constGenericStructProgram is the fixed-size buffer of PRD p3-07 section 7:
// the const parameter is a field's array length, so the value decides the
// struct's layout.
const constGenericStructProgram = `
struct Buffer[const N: i32] {
    data: [i32; N],
    len: i32,
}

fn main() {
    let b = Buffer { data: [10, 20, 30], len: 3 }
    println(b.len)
    println(b.data[2])
}
`

// TestConstGenericIRDecidesLayout: "N is substituted before layout and codegen"
// means the field's LLVM type is the array the literal supplied - three i32
// words - not an unresolved length and not a unit-valued field.
func TestConstGenericIRDecidesLayout(t *testing.T) {
	r := CompileOK(t, constGenericStructProgram, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	ir := r.LLVMIR
	if !strings.Contains(ir, "{[3 x i32], i32}") {
		t.Fatalf("expected the buffer to be laid out as {[3 x i32], i32}; IR:\n%s",
			firstLines(ir, 60))
	}
	for _, bad := range []string{"-1 x i32", "{void", "[void"} {
		if strings.Contains(ir, bad) {
			t.Errorf("layout contains %q, so the const value never reached the type", bad)
		}
	}
	if got := strings.Count(ir, "[3 x i32]"); got < 2 {
		t.Errorf("expected the field's array type at both the literal and the store, saw %d occurrences", got)
	}
}

// defineLines returns just the `define` lines, which is what a mangling
// assertion needs to be readable when it fails.
func defineLines(ir string) string {
	var b strings.Builder
	for _, line := range strings.Split(ir, "\n") {
		if strings.HasPrefix(line, "define ") {
			b.WriteString(line)
			b.WriteString("\n")
		}
	}
	return b.String()
}
