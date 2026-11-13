package e2e

import (
	"strings"
	"testing"
)

// A `Vec[String]` element is the three-word owned handle `{ i8*, i64, i64 }`,
// while a string literal (and any `&str` value) is the two-word view
// `{ i8*, i64 }`. Every position that materialises a value *as* an element has
// to convert one into the other, and only one layer does it: the checker
// inserts a `&str -> String` CoerceExpr when the argument's type is not the
// element type (the `case "push"` arm of checkMethodCall in
// pkg/sema/checker_calls.go), and codegen's `lowerCoerceExpr` is the sole place
// that builds the owned copy. Nothing converts on the store side - `vec_push`
// stores whatever `lowerExpr` produced into an alloca of the element type, so a
// missing coercion is a two-word store into a three-word slot.
//
// That last shape is invisible to a text assertion, because the emitter prints
// the *destination* type in a store instruction either way:
//
//	%bs.3.17   = insertvalue { i8*, i64, i64 } ...        ; well typed
//	store { i8*, i64, i64 } %bs.3.17, { i8*, i64, i64 }* %vp.elem.18
//
//	%sval2.12  = insertvalue { i8*, i64 } ...             ; the two-word view
//	store { i8*, i64, i64 } %sval2.12, { i8*, i64, i64 }* %vp.elem.13
//
// The second module is what `./kova ir` emits with sema's coercion deleted, and
// llc-19 rejects it ("'%sval2.12' defined with type '{ ptr, i64 }' but expected
// '{ ptr, i64, i64 }'"). ir_store_types.go resolves each store against the
// definition of the value it stores, so these tests fail when the coercion is
// removed instead of passing on the store's text alone.

const (
	// irVecStringElem is the owned `String` handle: pointer, length, capacity.
	irVecStringElem = "{i8*,i64,i64}"
	// irStrRef is the borrowed `&str` view: pointer, length.
	irStrRef = "{i8*,i64}"
)

// assertStoreTypesAgree runs the module-wide sweep: every `store` whose value
// is an SSA register must store a value whose own type is exactly the type the
// store declares (llc's verifier rule), and the resolver must understand every
// producing opcode - an unmodelled opcode is reported, so the sweep cannot stop
// covering the stores it exists to check.
func assertStoreTypesAgree(t *testing.T, ir string) {
	t.Helper()
	mismatches, unknown := irStoreTypeReport(ir)
	if len(unknown) != 0 {
		t.Errorf("irStoreTypeReport could not type these defining opcodes, so a store may have been skipped: %v", unknown)
	}
	if len(mismatches) != 0 {
		t.Errorf("%d store(s) declare a type their value does not have:\n%s",
			len(mismatches), strings.Join(mismatches, "\n"))
	}
}

// assertElemStores checks every store into a `vp.elem` slot: the declared type
// must be wantElem, the stored value's own type must equal the declared type,
// and at least one such store must exist (a program that never reaches the
// element slot must not pass by vacuum).
func assertElemStores(t *testing.T, ir, wantElem string) {
	t.Helper()
	stores := irStoresInto(ir, "vp.elem")
	if len(stores) == 0 {
		t.Fatalf("no store into a vp.elem slot was found, so nothing was pinned")
	}
	for _, s := range stores {
		if s.DeclTy != wantElem {
			t.Errorf("element slot %s holds %s, want %s\n%s", s.Slot, s.DeclTy, wantElem, s.Line)
		}
		if s.ValueTy != s.DeclTy {
			t.Errorf("a %s value (%s) was stored into the %s element slot %s\n%s",
				s.ValueTy, s.ValueReg, s.DeclTy, s.Slot, s.Line)
		}
	}
}

// TestVecStringPushStoresOwnedString pins `v.push("lit")` on a `Vec[String]`:
// the pushed value must itself be the three-word String, not a two-word view
// the store's text hides. Deleting the checker's coercion makes this fail.
func TestVecStringPushStoresOwnedString(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    let mut v: Vec[String] = Vec::new[String]()
    v.push("lit")
    println(v.get(0))
}
`, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	if !strings.Contains(r.LLVMIR, "alloca { i8*, i64, i64 }") {
		t.Error("expected the Vec[String] element slot to be allocated as a three-word String")
	}
	assertElemStores(t, r.LLVMIR, irVecStringElem)
	assertStoreTypesAgree(t, r.LLVMIR)
}

// TestVecStringPushCoercesStrParam pins the same rule for a `&str` parameter,
// which is the shape a caller cannot turn into a literal: with `name: &str`,
// `v.push(name)` used to store the two-word view.
func TestVecStringPushCoercesStrParam(t *testing.T) {
	r := CompileOK(t, `
fn add(v: &mut Vec[String], name: &str) {
    v.push(name)
}

fn main() {
    let mut v: Vec[String] = Vec::new[String]()
    add(&mut v, "yo")
    println(v.get(0))
}
`, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	assertElemStores(t, r.LLVMIR, irVecStringElem)
	// A view that names an owner's bytes has to be copied: the literal case
	// names the global directly, so the copy path is what says the coercion
	// went through the allocator rather than being skipped.
	if !strings.Contains(r.LLVMIR, "@kova_str_concat") {
		t.Error("expected the &str parameter to be copied into an owned String")
	}
	assertStoreTypesAgree(t, r.LLVMIR)
}

// TestVecStringPushOfTemporaries pins the same slot for values that no local
// names: a call returning String, a concatenation and an interpolated string
// are already owned, so they reach the slot without a coercion - and the slot
// must still be three words with a three-word value.
func TestVecStringPushOfTemporaries(t *testing.T) {
	r := CompileOK(t, `
fn dup(s: &str) -> String {
    let out: String = s
    out
}

fn main() {
    let mut v: Vec[String] = Vec::new[String]()
    v.push(dup("call"))
    v.push("a" + "b")
    v.push(f"n{1}")
    println(v.get(0))
    println(v.get(1))
    println(v.get(2))
}
`, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	assertElemStores(t, r.LLVMIR, irVecStringElem)
	assertStoreTypesAgree(t, r.LLVMIR)
}

// TestVecStringPushOfIfExpr pins the shape whose two arms disagree in *source*
// spelling - a literal and an owned String local - because the if-expression is
// where the checker unifies the arms and then coerces the literal one, and the
// push then sees a value that is already a String. Both the arm store into the
// if-result slot and the element store must be three words wide.
func TestVecStringPushOfIfExpr(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    let mut v: Vec[String] = Vec::new[String]()
    let owned: String = "owned"
    let n: i32 = 1
    v.push(if n > 0 { "lit" } else { owned })
    println(v.get(0))
}
`, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	assertElemStores(t, r.LLVMIR, irVecStringElem)
	// The if-expression's result slot is what the element store reads, so it
	// must be the owned String as well; a two-word slot here would make the
	// push store two words that look like three.
	stores := irStoresInto(r.LLVMIR, "ifres")
	if len(stores) == 0 {
		t.Fatal("no store into the if-expression result slot was found")
	}
	for _, s := range stores {
		if s.DeclTy != irVecStringElem {
			t.Errorf("the if-result slot holds %s, want %s\n%s", s.DeclTy, irVecStringElem, s.Line)
		}
	}
	assertStoreTypesAgree(t, r.LLVMIR)
}

// TestVecBorrowedStrPushStaysTwoWord is the other side of the same switch, and
// the reason a single "always materialise an owned String on insert" rule in
// the emitter would be wrong: for a `Vec[&str]` the element slot is the
// two-word view, the coercion is an identity, and the stored value must stay
// two words. The conversion is driven by the *declared element type*, not by
// the instruction that stores it.
func TestVecBorrowedStrPushStaysTwoWord(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    let mut v: Vec[&str] = Vec::new[&str]()
    v.push("lit")
    println(v.get(0))
}
`, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	stores := irStoresInto(r.LLVMIR, "vp.elem")
	if len(stores) == 0 {
		t.Fatal("no store into a vp.elem slot was found, so nothing was pinned")
	}
	for _, s := range stores {
		if s.DeclTy != irStrRef {
			t.Errorf("a Vec[&str] element slot holds %s, want %s\n%s", s.DeclTy, irStrRef, s.Line)
		}
		if s.ValueTy == irVecStringElem {
			t.Errorf("a literal pushed into a Vec[&str] was materialised as an owned String\n%s", s.Line)
		}
		if s.ValueTy != s.DeclTy {
			t.Errorf("the stored value is %s but the slot declares %s\n%s", s.ValueTy, s.DeclTy, s.Line)
		}
	}
	assertStoreTypesAgree(t, r.LLVMIR)
}

// TestVecStringSearchComparesText pins the probe of `contains`/`index_of` on a
// text element: the argument is coerced into the element type (the same
// coercion `push` uses, into a temporary of that type), and the comparison goes
// to the `_str` entry point, which compares the bytes the handle points at. Two
// independently built "abc" strings live at different addresses, so the blob
// compare found neither of them.
func TestVecStringSearchComparesText(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    let mut v: Vec[String] = Vec::new[String]()
    v.push("abc")
    println(v.contains("abc"))
    println(v.index_of("abc"))
}
`, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	// The runtime module is part of the emitted IR, and it defines both entry
	// points; what distinguishes the cases is the *call site*, so the
	// assertions name the call instruction rather than a mention of the name.
	if !strings.Contains(r.LLVMIR, "call i32 @kova_vec_contains_str(") {
		t.Error("expected a String-element Vec to probe with kova_vec_contains_str")
	}
	if !strings.Contains(r.LLVMIR, "call i64 @kova_vec_index_of_str(") {
		t.Error("expected a String-element Vec to probe with kova_vec_index_of_str")
	}
	if strings.Contains(r.LLVMIR, "call i32 @kova_vec_contains(") {
		t.Error("the blob-compare entry point was used for a text element")
	}
	assertStoreTypesAgree(t, r.LLVMIR)
}

// TestVecIntSearchKeepsBlobCompare is the other side of the same switch: an
// i32 element has no text, so it keeps the generic entry point and the blob
// compare, which is exactly right for a scalar.
func TestVecIntSearchKeepsBlobCompare(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    let mut v: Vec[i32] = Vec::new[i32]()
    v.push(1)
    println(v.contains(1))
    println(v.index_of(1))
}
`, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	if !strings.Contains(r.LLVMIR, "call i32 @kova_vec_contains(") {
		t.Error("expected an i32-element Vec to use the generic kova_vec_contains")
	}
	if !strings.Contains(r.LLVMIR, "call i64 @kova_vec_index_of(") {
		t.Error("expected an i32-element Vec to use the generic kova_vec_index_of")
	}
	// kova_vec_index_of_str is called by the runtime's own
	// kova_vec_contains_str body, so only the contains entry point
	// distinguishes a scalar call site from a text one.
	if strings.Contains(r.LLVMIR, "call i32 @kova_vec_contains_str(") {
		t.Error("a scalar element must not use a text-compare entry point")
	}
	assertStoreTypesAgree(t, r.LLVMIR)
}
