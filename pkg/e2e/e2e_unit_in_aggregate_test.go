package e2e

import (
	"strings"
	"testing"
)

// A unit element inside an aggregate needs a representation, not a nil type.
//
// `let t = (1, ())` type-checked clean and then died in llc:
//
//	$ kova build t.kova
//	error[E-CLI-004]: llc: exit status 1
//	llc: error: void type only allowed for function results
//	  %v.1 = alloca {i32, void}
//
// while `let t = (1, 2)` was fine. The tuple's field types came from the element
// expressions, and a unit literal's Type is nil - the HIR's spelling of "carries
// no value" - so the tuple was emitted as `{i32, void}`: the arity agreed with
// sema, the layout did not exist. A struct with a unit field (`struct S { a: i32,
// u: () }`) already worked, because a struct's field types come from its
// declaration.
//
// The fix gives the element the one representation unit has - zero bytes,
// `{}` in IR, which the emitter's llvmType already spelled for a declared unit
// type - and makes the tuple's store use the tuple's own field type, so the
// emitted struct and sema's field list describe the same slots. This test reads
// the module, so a regression is reported as a layout change naming the line
// rather than as an llc invocation with no source.
func TestUnitElementInAggregateGetsALayout(t *testing.T) {
	r := CompileOK(t, `
struct Pair {
    n: i32,
    tag: (),
}

fn main() {
    let t = (1, ())
    println(t.0)
    let p = Pair { n: 2, tag: () }
    println(p.n)
}
`, true)
	if r.EmitErr != nil {
		t.Fatalf("emitting the module failed: %v", r.EmitErr)
	}
	body := mainBody(r.LLVMIR)
	if body == "" {
		t.Fatalf("no __kova_main in the emitted module:\n%s", r.LLVMIR)
	}
	// The tuple's own type has two fields, the second one unit.
	if !strings.Contains(body, "alloca {i32, {}}") {
		t.Errorf("the tuple is not laid out with a unit field; want `alloca {i32, {}}`:\n%s", body)
	}
	// A unit field keeps its slot, so `t.0` still reads field 0.
	if !strings.Contains(body, "extractvalue {i32, {}}") {
		t.Errorf("`t.0` does not read field 0 of the tuple; IR:\n%s", body)
	}
	// The unit slot is written as `{}`, the same store a struct-literal unit
	// field gets.
	if !strings.Contains(body, "store {} undef, {}*") {
		t.Errorf("the unit element is not stored as a `{}` value; IR:\n%s", body)
	}
	// No `void` may appear as a value type: in main's body it is only legal as
	// a call's result. This is the assertion that fails for the broken module
	// (`%v.1 = alloca {i32, void}`), and it names the line instead of leaving
	// the reader to find it.
	for _, line := range strings.Split(body, "\n") {
		if !strings.Contains(line, "void") {
			continue
		}
		if strings.Contains(line, "call void ") || strings.Contains(line, "define void ") {
			continue
		}
		t.Errorf("a `void` type reached a value position: %q", strings.TrimSpace(line))
	}
}

// TestUnitElementAgreesInEveryAggregatePosition pins the sema half: the same
// unit element must be typed in a `let` annotation, a return type, a parameter
// slot, a destructuring pattern, a match pattern and a nested tuple.
//
// Before the fix the tuple's field type was nil, so the tuple's own type printed
// `(i32, ?)` and every position that compares it against a declared `(i32, ())`
// rejected the program - `let t: (i32, ()) = (1, ())` with E-TYPE-014 and
// `fn mk() -> (i32, ()) { return (1, ()) }` with E-TYPE-015 - while the
// unannotated spelling type-checked and then failed in llc. Two wrong answers
// for one nil.
func TestUnitElementAgreesInEveryAggregatePosition(t *testing.T) {
	r := CompileOK(t, `
struct Pair {
    n: i32,
    tag: (),
}

fn mk() -> (i32, ()) {
    return (7, ())
}

fn first(t: (i32, ())) -> i32 {
    return t.0
}

fn main() {
    let annotated: (i32, ()) = (2, ())
    println(annotated.0)
    println(mk().0)
    println(first((9, ())))
    let (a, b) = annotated
    println(a)
    println(b)
    let p = Pair { n: 3, tag: () }
    println(p.n)
    let nested = ((4, ()), (5, ()))
    println(nested.0.0)
    println(nested.1.0)
    match annotated {
        (n, u) => { println(n) },
    }
}
`, true)
	if r.EmitErr != nil {
		t.Fatalf("emitting the module failed: %v", r.EmitErr)
	}
	// Every one of those positions has to be a `{i32, {}}` slot: the return
	// type, the parameter type and the nested tuple are the same aggregate.
	for _, want := range []string{
		"define {i32, {}} @kova___mk()",
		"define i32 @kova___first({i32, {}}",
	} {
		if !strings.Contains(r.LLVMIR, want) {
			t.Errorf("the emitted module does not declare %q", want)
		}
	}
	if !strings.Contains(r.LLVMIR, "{{i32, {}}, {i32, {}}}") {
		t.Errorf("a tuple of tuples with unit elements is not laid out as `{{i32, {}}, {i32, {}}}`")
	}
}
