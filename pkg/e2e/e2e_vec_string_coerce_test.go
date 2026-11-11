package e2e

import (
	"regexp"
	"strings"
	"testing"
)

// A `Vec[String]` element is the three-word owned handle `{ i8*, i64, i64 }`,
// while a string literal (and any `&str` value) is the two-word view
// `{ i8*, i64 }`. Every position that materialises a value *as* an element has
// to convert one into the other; where it did not, `./kova check` accepted the
// program and llc rejected the module:
//
//	'%sval2.12' defined with type '{ ptr, i64 }' but expected '{ ptr, i64, i64 }'
//	store { i8*, i64, i64 } %sval2.12, { i8*, i64, i64 }* %vp.elem.13
//
// The let/return/parameter positions learned the coercion first; these tests
// pin the container positions - `push`, `contains` and `index_of` - at the IR
// level, so a fixture cannot pass by never reaching the store.

// vecElemStoreMatchesSlot reports whether the module stores a value of the same
// type as the `vp.elem` alloca it stores into, and whether it ever stores a
// two-word value into a three-word slot.
var (
	vecElemStore    = regexp.MustCompile(`store \{ i8\*, i64, i64 \} %[^,]+, \{ i8\*, i64, i64 \}\* %vp\.elem`)
	vecElemBadStore = regexp.MustCompile(`store \{ i8\*, i64 \} %[^,]+, \{ i8\*, i64, i64 \}\*`)
)

// TestVecStringPushStoresOwnedString pins `v.push("lit")` on a `Vec[String]`:
// the pushed value must be the three-word String, built from the literal, and
// the element slot must be three words wide.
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
	if !vecElemStore.MatchString(r.LLVMIR) {
		t.Errorf("expected a store of the three-word String into the element slot\n%s",
			vecElemStore.String())
	}
	if vecElemBadStore.MatchString(r.LLVMIR) {
		t.Error("a two-word &str value was stored into a three-word String element slot")
	}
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
	if !vecElemStore.MatchString(r.LLVMIR) {
		t.Error("expected a three-word String to be stored into the element slot for a &str parameter")
	}
	if vecElemBadStore.MatchString(r.LLVMIR) {
		t.Error("a two-word &str parameter was stored into a three-word String element slot")
	}
	// A view that names an owner's bytes has to be copied: the literal case
	// names the global directly, so the copy path is what says the coercion
	// went through the allocator rather than being skipped.
	if !strings.Contains(r.LLVMIR, "@kova_str_concat") {
		t.Error("expected the &str parameter to be copied into an owned String")
	}
}

// TestVecStringSearchComparesText pins the probe of `contains`/`index_of` on a
// text element: the argument is coerced into the element type (the same store
// as `push`), and the comparison goes to the `_str` entry point, which compares
// the bytes the handle points at. Two independently built "abc" strings live at
// different addresses, so the blob compare found neither of them.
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
	if vecElemBadStore.MatchString(r.LLVMIR) {
		t.Error("the probe argument was stored as a two-word &str into a three-word slot")
	}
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
}
