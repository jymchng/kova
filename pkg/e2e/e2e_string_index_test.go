package e2e

import (
	"regexp"
	"strings"
	"testing"
)

// Tests for string indexing `s[i]` on a `&str`/`String` receiver.
//
// `s[i]` is a *byte* offset whose declared result type is `char` (i32), but the
// lowering used to set `elemTy = "i8"` for the string branch, load one byte and
// return that `i8` register unchanged, so a program that type-checked
// ("OK: 1 file(s) type-checked") died in llc:
//
//	'%elem.8' defined with type 'i8' but expected 'i32'
//	  call void @kova_print_char(i32 %elem.8)
//
// The string path now does two things the tests below pin in the emitted IR:
//
//  1. the offset is checked against the string's byte length (`icmp uge i64`,
//     i.e. an unsigned comparison, so a negative offset fails it too) and an
//     offset that is not a valid byte offset branches to a block that calls
//     `kova_panic` and exits, instead of reading whatever follows the buffer;
//  2. the loaded byte is zero-extended to the declared `char`
//     (`zext i8 ... to i32`), so the value the rest of the program sees has the
//     type the checker gave the expression.
//
// Both halves are pinned for the literal, i32, i64 and usize index spellings
// and for `&str` and `String` receivers. The executable halves - including the
// panic - are covered by tests/integration/test_string_index.kova,
// test_string_index_multibyte.kova, test_string_index_out_of_range.kova,
// test_string_index_negative.kova and
// test_string_index_literal_out_of_range.kova.

var (
	// strIndexPrintCharRe captures the operand of a
	// `call void @kova_print_char(i32 %reg)`.
	strIndexPrintCharRe = regexp.MustCompile(`call void @kova_print_char\(i32 (%[A-Za-z0-9_.$]+)\)`)
	// strIndexZextRe captures `%dst = zext i8 %src to i32`.
	strIndexZextRe = regexp.MustCompile(`(%[A-Za-z0-9_.$]+) = zext i8 (%[A-Za-z0-9_.$]+) to i32`)
	// strIndexIcmpRe captures the bounds comparison
	// `%oob = icmp uge i64 %idx, %len`.
	strIndexIcmpRe = regexp.MustCompile(`(%[A-Za-z0-9_.$]+) = icmp uge i64 (%[A-Za-z0-9_.$]+), (%[A-Za-z0-9_.$]+)`)
	// strIndexBrRe captures the bounds branch together with its fail/ok labels.
	strIndexBrRe = regexp.MustCompile(`br i1 (%[A-Za-z0-9_.$]+), label %(sidx_fail[0-9]+), label %(sidx_ok[0-9]+)`)
	// strIndexLoadI8Re captures the raw byte load `%dst = load i8, i8* %src`.
	strIndexLoadI8Re = regexp.MustCompile(`(%[A-Za-z0-9_.$]+) = load i8, i8\* (%[A-Za-z0-9_.$]+)`)
)

// strIndexBlock returns the body of the basic block labelled `label` (the lines
// following the label, up to the next label). It returns "" when the label is
// not defined, which is itself a failure for the callers below.
func strIndexBlock(ir, label string) string {
	lines := strings.Split(ir, "\n")
	start := -1
	for i, l := range lines {
		if strings.TrimSpace(l) == label+":" {
			start = i
			break
		}
	}
	if start < 0 {
		return ""
	}
	var body []string
	for _, l := range lines[start+1:] {
		t := strings.TrimSpace(l)
		if t == "}" || (strings.HasSuffix(t, ":") && !strings.HasPrefix(t, "label ")) {
			break
		}
		body = append(body, l)
	}
	return strings.Join(body, "\n")
}

// TestStringIndexByteIsZeroExtendedToChar is the core regression: the byte a
// string index produces must be zero-extended to the declared `char` (i32)
// before it is used, never passed on as a raw `i8`.
func TestStringIndexByteIsZeroExtendedToChar(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    let s = "hello"
    println(s[1])
}
`, true)

	operands := strIndexPrintCharRe.FindAllStringSubmatch(r.LLVMIR, -1)
	if len(operands) != 1 {
		t.Fatalf("expected exactly one kova_print_char call, got %d; IR:\n%s", len(operands), r.LLVMIR)
	}

	defs := defsOf(r.LLVMIR)
	operand := operands[0][1]
	def := defs[operand]
	if strings.HasPrefix(def, "load i8") {
		t.Fatalf("the value passed to kova_print_char is %s = %q: a raw i8 load, the pre-fix shape; want a `zext i8 ... to i32`", operand, def)
	}
	if !strings.HasPrefix(def, "zext i8") || !strings.HasSuffix(def, "to i32") {
		t.Fatalf("the value passed to kova_print_char is %s = %q; want a `zext i8 <byte> to i32`", operand, def)
	}

	// The zero-extended register must be the loaded byte, so the widening is
	// really applied to the byte the index read.
	src := ""
	for _, m := range strIndexZextRe.FindAllStringSubmatch(r.LLVMIR, -1) {
		if m[1] == operand {
			src = m[2]
		}
	}
	if src == "" {
		t.Fatalf("no `zext i8 ... to i32` defines %s; IR:\n%s", operand, r.LLVMIR)
	}
	if byteDef := defs[src]; !strings.HasPrefix(byteDef, "load i8") {
		t.Fatalf("the zero-extended value %s is defined by %q, want the `load i8` of the indexed byte", src, byteDef)
	}
}

// TestStringIndexEmitsABoundsCheckThatTraps pins the second half: an offset
// that is not a valid byte offset must fail loudly at run time. The check is an
// unsigned comparison against the string's byte length, and the failure block
// calls the runtime panic helper and does not fall through into the load.
func TestStringIndexEmitsABoundsCheckThatTraps(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    let s = "hello"
    let k = 1
    println(s[k])
}
`, true)

	branches := strIndexBrRe.FindAllStringSubmatch(r.LLVMIR, -1)
	if len(branches) != 1 {
		t.Fatalf("expected exactly one string-index bounds branch, got %d; IR:\n%s", len(branches), r.LLVMIR)
	}
	cond, failLabel, okLabel := branches[0][1], branches[0][2], branches[0][3]

	// The branch condition must be the unsigned bounds comparison.
	condOK := false
	for _, m := range strIndexIcmpRe.FindAllStringSubmatch(r.LLVMIR, -1) {
		if m[1] == cond {
			condOK = true
			if m[2] == "" || m[3] == "" {
				t.Errorf("bounds comparison %s has an empty operand: %v", cond, m)
			}
		}
	}
	if !condOK {
		t.Fatalf("branch condition %s is not an `icmp uge i64 <index>, <byte_len>`; IR:\n%s", cond, r.LLVMIR)
	}

	failBody := strIndexBlock(r.LLVMIR, failLabel)
	if failBody == "" {
		t.Fatalf("the failure label %s is not a defined block; IR:\n%s", failLabel, r.LLVMIR)
	}
	if !strings.Contains(failBody, "call void @kova_panic(i8*") {
		t.Errorf("failure block %s does not call kova_panic; body:\n%s", failLabel, failBody)
	}
	if !strings.Contains(failBody, "unreachable") {
		t.Errorf("failure block %s does not end in `unreachable`, so it could fall through to the load; body:\n%s", failLabel, failBody)
	}
	if strings.Contains(failBody, "load i8") {
		t.Errorf("failure block %s performs the byte load; body:\n%s", failLabel, failBody)
	}

	okBody := strIndexBlock(r.LLVMIR, okLabel)
	if okBody == "" {
		t.Fatalf("the continuation label %s is not a defined block; IR:\n%s", okLabel, r.LLVMIR)
	}
	if !strings.Contains(okBody, "load i8") || !strings.Contains(okBody, "zext i8") {
		t.Errorf("continuation block %s does not load and zero-extend the byte; body:\n%s", okLabel, okBody)
	}

	// The interned trap message states the contract the check enforces.
	if !strings.Contains(r.LLVMIR, "string index out of range at") ||
		!strings.Contains(r.LLVMIR, "the index is not a valid byte offset into the string") {
		t.Errorf("expected the panic text to name the byte-offset contract; IR:\n%s", r.LLVMIR)
	}
}

// TestStringIndexBoundsCheckIsEmittedForEverySpelling covers the index widths a
// user can name and both string layouts ({ i8*, i64 } for `&str`, { i8*, i64,
// i64 } for `String`): each index expression gets its own check, its own
// failure block and its own zero-extension.
func TestStringIndexBoundsCheckIsEmittedForEverySpelling(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    let s = "hello"
    println(s[1])
    let i = 2
    println(s[i])
    let l: i64 = 3
    println(s[l])
    let n: usize = 4
    println(s[n])
    let owned = "ab" + "cd"
    println(owned[0])
}
`, true)

	branches := strIndexBrRe.FindAllStringSubmatch(r.LLVMIR, -1)
	if len(branches) != 5 {
		t.Fatalf("expected one bounds branch per string index (5), got %d; IR:\n%s", len(branches), r.LLVMIR)
	}
	failLabels := map[string]bool{}
	okLabels := map[string]bool{}
	for _, m := range branches {
		if failLabels[m[2]] {
			t.Errorf("failure label %s is reused by two checks", m[2])
		}
		if okLabels[m[3]] {
			t.Errorf("continuation label %s is reused by two checks", m[3])
		}
		failLabels[m[2]] = true
		okLabels[m[3]] = true
		if body := strIndexBlock(r.LLVMIR, m[2]); !strings.Contains(body, "call void @kova_panic(i8*") {
			t.Errorf("failure block %s does not call kova_panic; body:\n%s", m[2], body)
		}
	}

	operands := strIndexPrintCharRe.FindAllStringSubmatch(r.LLVMIR, -1)
	if len(operands) != 5 {
		t.Fatalf("expected five kova_print_char calls, got %d; IR:\n%s", len(operands), r.LLVMIR)
	}
	defs := defsOf(r.LLVMIR)
	zexts := map[string]string{}
	for _, m := range strIndexZextRe.FindAllStringSubmatch(r.LLVMIR, -1) {
		zexts[m[1]] = m[2]
	}
	for _, m := range operands {
		def := defs[m[1]]
		if !strings.HasPrefix(def, "zext i8") {
			t.Errorf("kova_print_char operand %s is defined by %q; want a `zext i8 ... to i32`", m[1], def)
		}
		src, ok := zexts[m[1]]
		if !ok {
			t.Errorf("no `zext i8 ... to i32` defines the kova_print_char operand %s", m[1])
			continue
		}
		if byteDef := defs[src]; !strings.HasPrefix(byteDef, "load i8") {
			t.Errorf("the zero-extended value %s is defined by %q, want a `load i8`", src, byteDef)
		}
	}
}

// TestStringIndexBoundsCheckIsUnsigned pins why a negative offset is rejected
// by the same check: the comparison is unsigned, and the index reaches it
// sign-extended from the i32 default, so -1 reads as a huge offset. A signed
// comparison (`icmp sge`) would have let it through.
func TestStringIndexBoundsCheckIsUnsigned(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    let s = "hello"
    let k = -1
    println(s[k])
}
`, true)

	branches := strIndexBrRe.FindAllStringSubmatch(r.LLVMIR, -1)
	if len(branches) != 1 {
		t.Fatalf("expected exactly one bounds branch, got %d; IR:\n%s", len(branches), r.LLVMIR)
	}
	cond := branches[0][1]
	defs := defsOf(r.LLVMIR)
	if def := defs[cond]; !strings.HasPrefix(def, "icmp uge i64") {
		t.Fatalf("bounds condition %s is defined by %q, want an unsigned `icmp uge i64`", cond, def)
	}
	// main's body, not the whole module: the runtime's UTF-8 decoder is in the
	// same translation unit and legitimately uses signed comparisons for its
	// own offsets.
	if body := mainBody(r.LLVMIR); strings.Contains(body, "icmp sge i64") {
		t.Errorf("main contains a signed comparison, which would accept a negative offset; IR:\n%s", body)
	}
	// The index is sign-extended from the i32 default, so -1 is preserved and
	// the unsigned comparison rejects it.
	icmpOperand := ""
	for _, m := range strIndexIcmpRe.FindAllStringSubmatch(r.LLVMIR, -1) {
		if m[1] == cond {
			icmpOperand = m[2]
		}
	}
	if icmpOperand == "" {
		t.Fatalf("no `icmp uge i64` defines %s; IR:\n%s", cond, r.LLVMIR)
	}
	if def := defs[icmpOperand]; !strings.Contains(def, "sext i32") && !strings.Contains(def, "i64 -1") {
		t.Errorf("index operand %s is defined by %q, want a sign-extension of the i32 index", icmpOperand, def)
	}
}

// TestStringIndexOnArrayIsUnaffected keeps the fix scoped: array and slice
// indexing keep their existing lowering (no byte-length check, no `zext i8`),
// so a regression in the shared `*sema.IndexExpr` branch would be caught here
// as well as in pkg/e2e/e2e_index_test.go.
func TestStringIndexOnArrayIsUnaffected(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    let v = [10, 20, 30]
    let i = 1
    println(v[i])
}
`, true)

	if len(strIndexBrRe.FindAllStringSubmatch(r.LLVMIR, -1)) != 0 {
		t.Errorf("array indexing emitted a string bounds check; IR:\n%s", r.LLVMIR)
	}
	if strings.Contains(r.LLVMIR, "string index out of range") {
		t.Errorf("array indexing emitted the string-index panic text; IR:\n%s", r.LLVMIR)
	}
	// The array element is an i32 value; nothing about it is zero-extended
	// from an i8 byte.
	//
	// Only main's body is inspected: the Kova runtime (std/runtime/*.kova) is
	// compiled into every module and legitimately converts between i8 and i32
	// (kova_bytes_cmp returns a byte difference as an i32), so a whole-module
	// scan would flag the runtime rather than the lowering under test.
	body := mainBody(r.LLVMIR)
	if body == "" {
		t.Fatalf("no `define i32 @__kova_main()` in the emitted IR; IR:\n%s", r.LLVMIR)
	}
	for _, m := range strIndexZextRe.FindAllStringSubmatch(body, -1) {
		t.Errorf("array indexing zero-extended %s from %s; IR:\n%s", m[1], m[2], body)
	}
}

// mainBody returns the LLVM IR of the compiled program's own main function -
// from its `define i32 @__kova_main()` line to the next definition - so an
// assertion about lowering is not satisfied or violated by the runtime module
// that is compiled into the same translation unit.
func mainBody(ir string) string {
	const marker = "define i32 @__kova_main()"
	start := strings.Index(ir, marker)
	if start < 0 {
		return ""
	}
	rest := ir[start+len(marker):]
	if end := strings.Index(rest, "\ndefine "); end >= 0 {
		return rest[:end]
	}
	return rest
}
