package e2e

import (
	"regexp"
	"strings"
	"testing"
)

// Indexing through a reference receiver: `r[i]` on a `&[i32; 3]`.
//
// The checker used to accept only a bare array/slice receiver, so an array one
// dereference away was rejected (`cannot index type &[i32; 3]`). It now inserts
// the same `DerefExpr` the explicit spelling `(*r)[i]` names - one per
// reference level - and these tests pin what the emitter does with it: an
// index into a reference must load the pointer from the reference and GEP
// through *that*, never through an `alloca` of the array value itself.
//
// The tests below pin the value path (`r[0]`), the address path behind an
// assignment (`r[i] = x`, which stores through the loaded pointer) and the
// equivalence with the explicit `(*r)[i]` spelling. The executable halves are
// covered by tests/integration/test_index_ref.kova (positive) and
// test_index_ref_non_indexable.kova (negative), the checker half by
// pkg/sema/checker_index_test.go.

var (
	// refIndexLoadRe captures `%dst = load [N x T]*, [N x T]** %slot`: the load
	// of a reference to an array, which is what a dereferenced receiver lowers
	// to. Group 1 is the pointed-to type (with its `*`), group 2 the register.
	refIndexLoadRe = regexp.MustCompile(`(%[A-Za-z0-9_.$]+) = load (\[[^\]]+\]\*), \[[^\]]+\]\*\* %[A-Za-z0-9_.$]+`)
	// refIndexStoreRe captures `store i32 99, i32* %dst`.
	refIndexStoreRe = regexp.MustCompile(`store i32 99, i32\* (%[A-Za-z0-9_.$]+)`)
)

// functionBody returns the text of one emitted function, from its `define` line
// up to the closing brace of its body.
func functionBody(t *testing.T, ir, symbol string) string {
	t.Helper()
	start := strings.Index(ir, "define "+symbol)
	if start < 0 {
		t.Fatalf("no definition of %s in the emitted IR:\n%s", symbol, ir)
	}
	body := ir[start:]
	if end := strings.Index(body, "\n}"); end >= 0 {
		body = body[:end]
	}
	return body
}

// refIndexDerefGep returns the array GEP of a dereferenced receiver in body:
// the one whose base register is defined by a `load [N x T]*, [N x T]**` (the
// dereference of the reference). It fails the test when no such GEP exists -
// i.e. when the index GEPs through an `alloca` of the array instead of through
// the pointer the reference holds.
func refIndexDerefGep(t *testing.T, ir, body string) (reg, elemTy, elemPtr string) {
	t.Helper()
	load := refIndexLoadRe.FindStringSubmatch(body)
	if load == nil {
		t.Fatalf("no load of an array reference in:\n%s", body)
	}
	reg, elemPtr = load[1], load[2]
	elemTy = strings.TrimSuffix(elemPtr, "*")
	want := "getelementptr inbounds " + elemTy + ", " + elemPtr + " " + reg + ","
	if !strings.Contains(body, want) {
		t.Fatalf("the pointer %s loaded from the reference is not the base of an index GEP; want a line containing %q in:\n%s", reg, want, body)
	}
	return reg, elemTy, elemPtr
}

// TestIndexReferenceValuePathLoadsThePointer is the core regression: `r[0]` on
// a `&[i32; 3]` receiver (here a parameter) must GEP through a register defined
// by a `load [3 x i32]*, [3 x i32]**` - the dereference - and not through an
// alloca of the array.
func TestIndexReferenceValuePathLoadsThePointer(t *testing.T) {
	r := CompileOK(t, `
fn first(r: &[i32; 3]) -> i32 {
    return r[0]
}
fn main() {
    let a = [1, 2, 3]
    println(first(&a))
}
`, true)
	refIndexDerefGep(t, r.LLVMIR, functionBody(t, r.LLVMIR, "i32 @kova___first"))
}

// TestIndexReferenceAddressPathStoresThroughThePointer covers the assignment
// path: `r[i] = x` on a `&mut [i32; 3]` receiver must store through the GEP
// whose base is the loaded pointer, so the write lands in the pointed-to array
// rather than in a copy of it.
func TestIndexReferenceAddressPathStoresThroughThePointer(t *testing.T) {
	r := CompileOK(t, `
fn write(r: &mut [i32; 3], i: i32) {
    r[i] = 99
}
fn main() {
    let mut m = [7, 8, 9]
    write(&mut m, 1)
}
`, true)
	body := functionBody(t, r.LLVMIR, "void @kova___write")
	reg, elemTy, elemPtr := refIndexDerefGep(t, r.LLVMIR, body)
	store := refIndexStoreRe.FindStringSubmatch(body)
	if store == nil {
		t.Fatalf("no `store i32 99` in the body of write:\n%s", body)
	}
	addr := store[1]
	addrDef, ok := defsOf(r.LLVMIR)[addr]
	if !ok {
		t.Fatalf("store address %s is not defined in the IR:\n%s", addr, r.LLVMIR)
	}
	want := "getelementptr inbounds " + elemTy + ", " + elemPtr + " " + reg + ","
	if !strings.Contains(addrDef, want) {
		t.Fatalf("store address %s = %q, want the write to go through the loaded pointer (%q)", addr, addrDef, want)
	}
}

// TestIndexReferenceLocalLoadsThePointer is the same value path for a reference
// *local* (`let r = &a`), whose pointer sits in an alloca of its own: the index
// must load it and GEP through the loaded pointer.
func TestIndexReferenceLocalLoadsThePointer(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    let a = [1, 2, 3]
    let r = &a
    println(r[1])
}
`, true)
	refIndexDerefGep(t, r.LLVMIR, functionBody(t, r.LLVMIR, "i32 @__kova_main"))
}

// ssaNumberRe matches a register name with its SSA suffix (`%ld.7`); the first
// group is the name itself (`%ld`), so the numbering can be dropped before two
// emissions are compared.
var ssaNumberRe = regexp.MustCompile(`(%[A-Za-z0-9_$]+)(?:\.\d+)+`)

// TestIndexReferenceMatchesExplicitDereference pins that the inserted
// dereference is exactly the node the user would have written: `r[0]` and
// `(*r)[0]` must emit the same instructions (only the SSA numbering, which
// depends on nothing but emission order, is normalized away).
func TestIndexReferenceMatchesExplicitDereference(t *testing.T) {
	src := func(body string) string {
		return "fn f(r: &[i32; 3]) -> i32 {\n    return " + body + "\n}\n" +
			"fn main() {\n    let a = [1, 2, 3]\n    println(f(&a))\n}\n"
	}
	normalize := func(ir string) string {
		var b strings.Builder
		for _, line := range strings.Split(ir, "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "define ") ||
				strings.HasPrefix(strings.TrimSpace(line), "declare ") {
				continue
			}
			b.WriteString(ssaNumberRe.ReplaceAllString(line, "$1"))
			b.WriteString("\n")
		}
		return b.String()
	}
	implicit := normalize(CompileOK(t, src("r[0]"), true).LLVMIR)
	explicit := normalize(CompileOK(t, src("(*r)[0]"), true).LLVMIR)
	if implicit != explicit {
		t.Fatalf("`r[0]` and `(*r)[0]` emit different IR:\n--- r[0] ---\n%s\n--- (*r)[0] ---\n%s", implicit, explicit)
	}
}

// TestIndexSliceAddressPathStoresThroughTheSlicePointer covers the address path
// of a *slice* receiver: `s[i] = x` on a `&mut [T]` parameter must store through
// a GEP whose base is the data pointer extracted from the slice value. A slice
// receiver used to lower to `store i32 99, i32* undef` - the write went nowhere
// and the backend accepted the invalid IR - which became reachable once
// indexing follows a reference receiver (a `&mut [T]` parameter is the natural
// way to obtain one).
func TestIndexSliceAddressPathStoresThroughTheSlicePointer(t *testing.T) {
	r := CompileOK(t, `
fn write(s: &mut [i32], i: i32) {
    s[i] = 99
}
fn main() {
    let mut a = [1, 2, 3]
    write(&mut a, 1)
}
`, true)
	body := functionBody(t, r.LLVMIR, "void @kova___write")
	store := refIndexStoreRe.FindStringSubmatch(body)
	if store == nil {
		t.Fatalf("no `store i32 99` in the body of write:\n%s", body)
	}
	addr := store[1]
	if addr == "undef" {
		t.Fatalf("the slice element store went to `undef`:\n%s", body)
	}
	addrDef, ok := defsOf(r.LLVMIR)[addr]
	if !ok {
		t.Fatalf("store address %s is not defined in the IR:\n%s", addr, r.LLVMIR)
	}
	if !strings.Contains(addrDef, "getelementptr inbounds i32, i32* ") {
		t.Fatalf("store address %s = %q, want a GEP into the slice's data pointer", addr, addrDef)
	}
	if !strings.Contains(body, "extractvalue { i8*, i64 }") {
		t.Fatalf("the slice's data pointer is never extracted:\n%s", body)
	}
}
