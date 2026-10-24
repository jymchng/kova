package e2e

import (
	"regexp"
	"strings"
	"testing"
)

// Coercing a reference to a whole array - or to a `Vec` - into a slice `&[T]`.
//
// A slice is the fat pointer `{ i8*, i64 }` (data, length), while a reference
// to an array or to a `Vec` is a bare pointer to the aggregate, so the
// conversion cannot happen in the backend by itself: the caller has to build
// the fat pointer. It used to be omitted entirely - the bare pointer was passed
// where the callee's signature declared a slice - and the callee then read the
// length from an argument register the caller never filled (`count(&a)` for
// `a = [10, 20, 30]` printed -886764008, `var(&a, 1)` printed 31518).
//
// The tests below pin the emitted IR of that conversion: the callee's slice
// parameter really is a `{ i8*, i64 }` value, the call site builds one, the
// data word comes from the array/Vec the reference points at, and the length
// word is the array's static length or the Vec's own `len` field. The
// executable half is tests/integration/test_slice_from_ref.kova.

// sliceCallArgRe captures a call to the slice-taking function `name`, with the
// register holding the argument (a `{ i8*, i64 }` value).
func sliceCallArgRe(name string) *regexp.Regexp {
	return regexp.MustCompile(`call i32 @` + name + `\(\{ i8\*, i64 \} (%[A-Za-z0-9_.$]+)\)`)
}

// sliceLenRe captures the length word inserted into a fat pointer (group 1 is
// the register holding it, or the literal it was written as).
var sliceLenRe = regexp.MustCompile(`insertvalue \{ i8\*, i64 \} %[A-Za-z0-9_.$]+, i64 (%[A-Za-z0-9_.$]+|[0-9]+), 1`)

// sliceDataRe captures the data word inserted into a fat pointer: the first
// `insertvalue { i8*, i64 } undef, i8* %x, 0` (group 1 is `%x`).
var sliceDataRe = regexp.MustCompile(`insertvalue \{ i8\*, i64 \} undef, i8\* (%[A-Za-z0-9_.$]+), 0`)

// sliceBaseRe captures the fat pointer a length word is inserted into:
// `insertvalue { i8*, i64 } %base, i64 ..., 1` (group 1 is `%base`).
var sliceBaseRe = regexp.MustCompile(`insertvalue \{ i8\*, i64 \} (%[A-Za-z0-9_.$]+), i64 .*, 1`)

// sliceFatPointerOf resolves the two words of the `{ i8*, i64 }` value defined
// by reg: the register holding the data word and the text of the length operand
// (a `%register` or a literal). The value is built by two `insertvalue`s, so
// the data word sits in the definition of the register the second one extends.
func sliceFatPointerOf(t *testing.T, ir, reg string) (dataReg, lenOperand string) {
	t.Helper()
	defs := defsOf(ir)
	def, ok := defs[reg]
	if !ok {
		t.Fatalf("the slice value %s is not defined in the IR:\n%s", reg, ir)
	}
	lenM := sliceLenRe.FindStringSubmatch(def)
	if lenM == nil {
		t.Fatalf("the slice value %s = %q does not insert a length word", reg, def)
	}
	lenOperand = lenM[1]
	baseM := sliceBaseRe.FindStringSubmatch(def)
	if baseM == nil {
		t.Fatalf("the slice value %s = %q does not extend a fat pointer", reg, def)
	}
	baseDef, ok := defs[baseM[1]]
	if !ok {
		t.Fatalf("the fat pointer %s the length is inserted into is not defined in the IR:\n%s", baseM[1], ir)
	}
	dataM := sliceDataRe.FindStringSubmatch(baseDef)
	if dataM == nil {
		t.Fatalf("the slice value %s does not insert a data word (base %s = %q)", reg, baseM[1], baseDef)
	}
	return dataM[1], lenOperand
}

// TestSliceFromArrayArgumentBuildsFatPointer is the core regression for an
// array argument: `count(&a)` with `a = [10, 20, 30]` must pass a fat pointer
// whose data word is the address of the array and whose length word is the
// array's static length, and the callee must be declared to take that fat
// pointer - not a `[3 x i32]*`.
func TestSliceFromArrayArgumentBuildsFatPointer(t *testing.T) {
	r := CompileOK(t, `
fn count(s: &[i32]) -> i32 {
    return len(s)
}
fn main() {
    let a = [10, 20, 30]
    println(count(&a))
}
`, true)

	// The callee takes a slice, i.e. the fat pointer.
	if !strings.Contains(r.LLVMIR, "define i32 @kova___count({ i8*, i64 } %arg.0)") {
		t.Fatalf("count's slice parameter is not a { i8*, i64 } value:\n%s", r.LLVMIR)
	}

	body := functionBody(t, r.LLVMIR, "i32 @__kova_main")
	call := sliceCallArgRe("kova___count").FindStringSubmatch(body)
	if call == nil {
		t.Fatalf("no call passing a { i8*, i64 } value to count (the bare array pointer was passed instead?):\n%s", body)
	}
	dataReg, lenOperand := sliceFatPointerOf(t, r.LLVMIR, call[1])
	if lenOperand != "3" {
		t.Fatalf("the length word of `count(&a)` is %q, want the array's static length 3", lenOperand)
	}
	dataDef, ok := defsOf(r.LLVMIR)[dataReg]
	if !ok {
		t.Fatalf("data word %s is not defined in the IR:\n%s", dataReg, r.LLVMIR)
	}
	// The data word must be the address of the array the reference points at
	// (`bitcast [3 x i32]* %slot to i8*`), not a copy of its elements and not
	// the address of the reference slot itself.
	if !strings.Contains(dataDef, "bitcast [3 x i32]* ") || !strings.Contains(dataDef, " to i8*") {
		t.Fatalf("data word %s = %q, want a bitcast of the array's address to i8*", dataReg, dataDef)
	}
}

// TestSliceFromVecArgumentBuildsFatPointer covers the `Vec` source: both words
// come from the Vec's `{ i8*, i64, i64 }` struct, so the slice sees the Vec's
// current length rather than its capacity.
func TestSliceFromVecArgumentBuildsFatPointer(t *testing.T) {
	r := CompileOK(t, `
fn count(s: &[i32]) -> i32 {
    return len(s)
}
fn main() {
    let v = Vec::new[i32]()
    v.push(4)
    v.push(5)
    println(count(&v))
}
`, true)

	if !strings.Contains(r.LLVMIR, "define i32 @kova___count({ i8*, i64 } %arg.0)") {
		t.Fatalf("count's slice parameter is not a { i8*, i64 } value:\n%s", r.LLVMIR)
	}

	body := functionBody(t, r.LLVMIR, "i32 @__kova_main")
	call := sliceCallArgRe("kova___count").FindStringSubmatch(body)
	if call == nil {
		t.Fatalf("no call passing a { i8*, i64 } value to count:\n%s", body)
	}
	dataReg, lenOperand := sliceFatPointerOf(t, r.LLVMIR, call[1])
	defs := defsOf(r.LLVMIR)

	// The length word must be loaded from the Vec, not a constant.
	if !strings.HasPrefix(lenOperand, "%") {
		t.Fatalf("the length word of `count(&v)` is %q, want a register loaded from the Vec's len field", lenOperand)
	}
	// Both words must be loads through GEPs into the Vec struct
	// (`{ i8*, i64, i64 }`), at fields 0 (data) and 1 (len) - that is what
	// makes the slice track the Vec rather than a copy of it.
	for _, tc := range []struct{ name, reg, load, wantGep string }{
		{"data", dataReg, "load i8*, i8** ", "i32 0, i32 0"},
		{"len", lenOperand, "load i64, i64* ", "i32 0, i32 1"},
	} {
		def, ok := defs[tc.reg]
		if !ok {
			t.Fatalf("%s word %s is not defined in the IR:\n%s", tc.name, tc.reg, r.LLVMIR)
		}
		if !strings.HasPrefix(def, tc.load) {
			t.Fatalf("%s word %s = %q, want %q", tc.name, tc.reg, def, tc.load)
		}
		ptr := strings.TrimPrefix(def, tc.load)
		ptrDef, ok := defs[ptr]
		if !ok {
			t.Fatalf("%s pointer %s is not defined in the IR:\n%s", tc.name, ptr, r.LLVMIR)
		}
		if !strings.Contains(ptrDef, "{ i8*, i64, i64 }*") || !strings.Contains(ptrDef, tc.wantGep) {
			t.Fatalf("%s pointer %s = %q, want a GEP into the Vec struct at %s", tc.name, ptr, ptrDef, tc.wantGep)
		}
	}
}

// TestSliceFromRefReturnBuildsFatPointer covers the `return` position: a
// function declared `-> &[i32]` that returns its `&[i32; 3]` parameter must
// build the same fat pointer, so the caller's `len` and index both see the
// array the parameter points at.
func TestSliceFromRefReturnBuildsFatPointer(t *testing.T) {
	r := CompileOK(t, `
fn widen(a: &[i32; 3]) -> &[i32] {
    return a
}
fn main() {
    let a = [10, 20, 30]
    println(widen(&a)[2])
}
`, true)

	body := functionBody(t, r.LLVMIR, "{ i8*, i64 } @kova___widen")
	if !strings.Contains(body, "insertvalue { i8*, i64 } undef, i8* ") ||
		!strings.Contains(body, ", i64 3, 1") {
		t.Fatalf("widen does not build the fat pointer for its &[i32; 3] parameter:\n%s", body)
	}
}

// TestSliceFromRefLetAnnotationBuildsFatPointer covers the `let` annotation:
// `let s: &[i32] = &a` used to be rejected outright
// (`cannot assign &[i32; 3] to &[i32]`) and now stores the same fat pointer.
func TestSliceFromRefLetAnnotationBuildsFatPointer(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    let a = [10, 20, 30]
    let s: &[i32] = &a
    println(len(s))
}
`, true)

	body := functionBody(t, r.LLVMIR, "i32 @__kova_main")
	if !strings.Contains(body, "insertvalue { i8*, i64 } undef, i8* ") ||
		!strings.Contains(body, ", i64 3, 1") {
		t.Fatalf("`let s: &[i32] = &a` does not build the fat pointer:\n%s", body)
	}
}
