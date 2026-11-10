package e2e

// The byte-level, UTF-8 and string-predicate runtime functions are the tranches
// of the runtime port that have landed:
// they used to be C functions in runtime/kova.c and are now Kova functions in
// std/runtime/runtime.kova, compiled into every program. These tests assert the
// emitted module really carries the Kova definition and not the old
// declaration, because that is the difference between "the C file happens to be
// linked" and "the port happened".

import (
	"strings"
	"testing"
)

// TestRuntimeByteOpcodesAreDefinedInKova checks the six ported symbols. A
// `declare` line would mean the emitter still expects an outside implementation
// (the C runtime); a `define` line with the C signature means the Kova source in
// std/runtime/runtime.kova is what the emitted module calls - and llc rejects a
// module that does both, so the two cannot coexist.
func TestRuntimeByteOpcodesAreDefinedInKova(t *testing.T) {
	res := CompileOK(t, `
fn main() {
    let s = "banana"
    println(bytes_equal(s, "banana"))
    println(find_byte(s, 110))
    println(count_byte(s, 97))
}
`, true)

	definitions := []string{
		"define i64 @kova_char_to_utf8(i32 %arg.0, i8* %arg.1) {",
		"define i32 @kova_str_is_ascii(i8* %arg.0, i64 %arg.1) {",
		"define i32 @kova_is_valid_utf8(i8* %arg.0, i64 %arg.1) {",
		"define i64 @kova_utf8_decode_at(i8* %arg.0, i64 %arg.1, i64 %arg.2, i32* %arg.3) {",
		"define i64 @kova_utf8_char_count(i8* %arg.0, i64 %arg.1) {",
		"define i32 @kova_bytes_cmp(i8* %arg.0, i64 %arg.1, i8* %arg.2, i64 %arg.3) {",
		"define i32 @kova_bytes_eq(i8* %arg.0, i64 %arg.1, i8* %arg.2, i64 %arg.3) {",
		"define void @kova_bytes_copy(i8* %arg.0, i8* %arg.1, i64 %arg.2) {",
		"define void @kova_bytes_fill(i8* %arg.0, i64 %arg.1, i32 %arg.2) {",
		"define i64 @kova_bytes_find_byte(i8* %arg.0, i64 %arg.1, i32 %arg.2) {",
		"define i64 @kova_bytes_count_byte(i8* %arg.0, i64 %arg.1, i32 %arg.2) {",
		"define i64 @kova_str_len(i8* %arg.0, i64 %arg.1) {",
		"define i32 @kova_str_cmp(i8* %arg.0, i64 %arg.1, i8* %arg.2, i64 %arg.3) {",
		"define i64 @kova_str_trim_start(i8* %arg.0, i64 %arg.1) {",
		"define i64 @kova_str_trim_end(i8* %arg.0, i64 %arg.1) {",
	}
	for _, d := range definitions {
		if !strings.Contains(res.LLVMIR, d) {
			t.Errorf("emitted IR has no Kova definition:\n  %s", d)
		}
	}

	// And no leftover `declare` for those symbols: the module must be
	// assemblable, and a declare next to a define is not.
	for _, name := range []string{
		"kova_bytes_cmp", "kova_bytes_eq", "kova_bytes_copy",
		"kova_bytes_fill", "kova_bytes_find_byte", "kova_bytes_count_byte",
		"kova_char_to_utf8", "kova_str_is_ascii", "kova_is_valid_utf8",
		"kova_utf8_decode_at", "kova_utf8_char_count",
	} {
		if strings.Contains(res.LLVMIR, "declare "+"i32 @"+name+"(") ||
			strings.Contains(res.LLVMIR, "declare "+"i64 @"+name+"(") ||
			strings.Contains(res.LLVMIR, "declare "+"void @"+name+"(") {
			t.Errorf("%s is still declared in the emitted IR; the Kova definition replaces the declaration", name)
		}
	}
}

// TestRuntimeSourceIsCompiledIn checks the plumbing rather than one symbol: a
// program that never mentions bytes still gets the runtime definitions, because
// the module is part of every compilation, and those definitions are the only
// place those symbols come from.
func TestRuntimeSourceIsCompiledIn(t *testing.T) {
	res := CompileOK(t, `
fn main() {
    println(1)
}
`, true)
	if !strings.Contains(res.LLVMIR, "define i32 @kova_bytes_eq(") {
		t.Error("the runtime module is not part of the emitted IR")
	}
}
