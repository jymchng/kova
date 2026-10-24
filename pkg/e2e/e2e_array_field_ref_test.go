package e2e

import (
	"regexp"
	"strings"
	"testing"
)

// Reading and writing an array field through a reference: `b.items[i]` on a
// `&Buf`.
//
// The address path behind a field access (`lowerAddr`) used to start from
// `lowerAddr(recv)`. For a reference-typed receiver that is the address of the
// reference *variable* - a `T**` - which was then GEP'd as if that slot were the
// struct itself, so
//
//	struct Buf { items: [i32; 3] }
//	fn read(b: &Buf) -> i32 { return b.items[1] }
//	let x = Buf { items: [10, 20, 30] }
//	println(read(&x))                   // printed stack garbage, not 20
//
// emitted `getelementptr inbounds {[3 x i32]}, {[3 x i32]}* %p.1` where `%p.1`
// is the `alloca` of the reference. A reference receiver now loads the pointer
// it holds and GEPs the field through the loaded register, which is what the
// value path (`lowerExpr`) already did for a bare `b.items`.
//
// These tests pin the emitted IR for all three shapes - a read, the address
// path behind an assignment, and the `&b.items` -> `&[i32]` slice coercion -
// by requiring the base of the field GEP (the address of the array field) to be
// the pointer loaded from the reference. An `alloca` there is exactly the
// defect. The executable halves are covered by
// tests/integration/test_array_field_through_ref.kova.

var (
	// arrayFieldGepRe captures the field GEP of a struct whose field is an
	// array: `getelementptr inbounds {[3 x i32]}, {[3 x i32]}* %base, i32 0,
	// i32 0`. Group 1 is the field type, group 2 the base register.
	arrayFieldGepRe = regexp.MustCompile(
		`getelementptr inbounds (\{[^}]*\}), \{[^}]*\}\* (%[A-Za-z0-9_.$]+), i32 0, i32 \d+`)

	// arrayElemGepRe captures a GEP into an array value:
	// `getelementptr inbounds [3 x i32], [3 x i32]* %base, i64 0, i64 %idx`.
	// Group 1 is the array type, group 2 the base register.
	arrayElemGepRe = regexp.MustCompile(
		`getelementptr inbounds (\[[^\]]+\]), \[[^\]]+\]\* (%[A-Za-z0-9_.$]+), i64 0, i64 `)

	// arrayFieldStoreRe captures `store i32 42, i32* %dst`.
	arrayFieldStoreRe = regexp.MustCompile(`store i32 42, i32\* (%[A-Za-z0-9_.$]+)`)

	// arrayFieldBitcastRe captures the cast that builds a slice's data pointer
	// from a reference to the array field:
	// `bitcast [3 x i32]* %base to i8*`. Group 1 is the array type, group 2 the
	// base register.
	arrayFieldBitcastRe = regexp.MustCompile(
		`bitcast (\[[^\]]+\])\* (%[A-Za-z0-9_.$]+) to i8\*`)

	// sliceLenInsertRe captures the length word of a slice value built from an
	// array field: `insertvalue { i8*, i64 } %v, i64 3, 1`.
	sliceLenInsertRe = regexp.MustCompile(`insertvalue \{ i8\*, i64 \} %[A-Za-z0-9_.$]+, i64 (\d+), 1`)
)

// defOf returns the definition text of reg, failing the test when reg is not
// defined in the IR.
func defOf(t *testing.T, ir, reg string) string {
	t.Helper()
	def, ok := defsOf(ir)[reg]
	if !ok {
		t.Fatalf("register %s is not defined in the IR:\n%s", reg, ir)
	}
	return def
}

// assertLoadedPointer asserts that reg is defined by a load of a pointer to a
// reference slot (`%reg = load T*, T** %slot`) - the dereference of a reference
// - rather than by an `alloca`, which is the address of the reference variable
// itself and therefore the wrong base for a field GEP.
func assertLoadedPointer(t *testing.T, ir, reg, ty string) {
	t.Helper()
	def := defOf(t, ir, reg)
	want := "load " + ty + "*, " + ty + "** "
	if !strings.Contains(def, want) {
		t.Fatalf("register %s = %q, want a load of the reference pointer (%q); an `alloca` here means the field GEP went through the reference variable instead of the pointer it holds",
			reg, def, want)
	}
}

// assertFieldGepThroughLoadedPointer asserts that reg is the address of an array
// field (a field GEP) whose own base is the pointer loaded from a reference.
// This is the property that makes `b.items[i]` read the pointed-to struct's
// array rather than the reference's stack slot.
func assertFieldGepThroughLoadedPointer(t *testing.T, ir, reg string) {
	t.Helper()
	m := arrayFieldGepRe.FindStringSubmatch(defOf(t, ir, reg))
	if m == nil {
		t.Fatalf("register %s = %q, want a field GEP (`getelementptr inbounds {..}, {..}* %%base, i32 0, i32 N`)",
			reg, defOf(t, ir, reg))
	}
	assertLoadedPointer(t, ir, m[2], m[1])
}

// TestArrayFieldThroughRefReadLoadsThePointer is the core regression: the field
// GEP of `b.items` on a `&Buf` parameter must be based on the pointer loaded
// from the reference, not on an alloca of the reference.
func TestArrayFieldThroughRefReadLoadsThePointer(t *testing.T) {
	r := CompileOK(t, `
struct Buf {
    items: [i32; 3],
}
fn read(b: &Buf) -> i32 {
    return b.items[1]
}
fn main() {
    let x = Buf { items: [10, 20, 30] }
    println(read(&x))
}
`, true)
	body := functionBody(t, r.LLVMIR, "i32 @kova___read")
	m := arrayFieldGepRe.FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("no field GEP in the body of read:\n%s", body)
	}
	assertLoadedPointer(t, r.LLVMIR, m[2], m[1])
}

// TestArrayFieldThroughRefWriteStoresThroughThePointer covers the address path
// behind an assignment: `b.items[0] = 42` on a `&mut Buf` must store through a
// GEP whose base is the field address, and that field address must itself be
// based on the loaded pointer - so the write lands in the pointed-to struct's
// array.
func TestArrayFieldThroughRefWriteStoresThroughThePointer(t *testing.T) {
	r := CompileOK(t, `
struct Buf {
    items: [i32; 3],
}
fn write(b: &mut Buf) {
    b.items[0] = 42
}
fn main() {
    let mut m = Buf { items: [1, 2, 3] }
    write(&mut m)
}
`, true)
	body := functionBody(t, r.LLVMIR, "void @kova___write")
	st := arrayFieldStoreRe.FindStringSubmatch(body)
	if st == nil {
		t.Fatalf("no `store i32 42` in the body of write:\n%s", body)
	}
	dst := st[1]
	if dst == "undef" {
		t.Fatalf("the element store went to `undef`:\n%s", body)
	}
	dstDef := defOf(t, r.LLVMIR, dst)
	elem := arrayElemGepRe.FindStringSubmatch(dstDef)
	if elem == nil {
		t.Fatalf("store address %s = %q, want a GEP into the array field", dst, dstDef)
	}
	assertFieldGepThroughLoadedPointer(t, r.LLVMIR, elem[2])
}

// TestArrayFieldThroughRefSliceCoercionUsesThePointer covers the `&b.items` ->
// `&[i32]` slice coercion: the fat pointer's data word is a bitcast of the
// field address, so it too has to be based on the loaded pointer, and its
// length word must be the array's static length (3), not a garbage register.
func TestArrayFieldThroughRefSliceCoercionUsesThePointer(t *testing.T) {
	r := CompileOK(t, `
struct Buf {
    items: [i32; 3],
}
fn sum(s: &[i32]) -> i32 {
    return s[0]
}
fn via(b: &Buf) -> i32 {
    return sum(&b.items)
}
fn main() {
    let x = Buf { items: [10, 20, 30] }
    println(via(&x))
}
`, true)
	body := functionBody(t, r.LLVMIR, "i32 @kova___via")
	m := arrayFieldBitcastRe.FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("no bitcast of the array field in the body of via:\n%s", body)
	}
	assertFieldGepThroughLoadedPointer(t, r.LLVMIR, m[2])
	lenM := sliceLenInsertRe.FindStringSubmatch(body)
	if lenM == nil {
		t.Fatalf("no slice length word in the body of via:\n%s", body)
	}
	if lenM[1] != "3" {
		t.Fatalf("the slice length word is %s, want 3 (the array's static length):\n%s", lenM[1], body)
	}
}
