package e2e

import (
	"regexp"
	"strings"
	"testing"
)

// Array indexing used to type-check and then emit invalid LLVM IR when the
// index had the default integer type (i32):
//
//	fn main() { let v = [10, 20, 30]; let i = 1; println(v[i]) }
//
// `./kova check` returned 0, and `./kova run` died in llc with
//
//	'%ld.8' defined with type 'i32' but expected 'i64'
//	%arrptr.9 = getelementptr inbounds [3 x i32], [3 x i32]* %v.1, i64 0, i64 %ld.8
//
// because the index register was produced as i32 while the GEP index operand
// is i64. The index is now widened to the pointer-index type on every indexing
// path (value read and the address behind `v[i] = x`).
//
// These tests pin the emitted IR: the index operand of an array GEP must never
// be a raw i32 value, and an i32 index must appear as a `sext`/`zext` to i64.

// defineRe captures `%reg = <opcode> <rest>` definitions so a GEP's index
// operand can be traced back to the instruction that produced it.
var defineRe = regexp.MustCompile(`^\s*(%[A-Za-z0-9_.$]+)\s*=\s*(.+)$`)

// gepIndexRe captures the trailing index operand of a getelementptr line:
// `..., i64 0, i64 %reg` (also the one-index form `i8* %p, i64 %reg`).
var gepIndexRe = regexp.MustCompile(`getelementptr[^\n]*,i\d+\s+(%[A-Za-z0-9_.$]+)`)

// arrayExprIndexRe captures the index register of the array GEP this goal
// reports: `getelementptr inbounds [N x T], [N x T]* %slot, i64 0, i64 %reg`.
var arrayExprIndexRe = regexp.MustCompile(
	`getelementptr inbounds \[[^\]]+\], \[[^\]]+\]\* (%[A-Za-z0-9_.$]+), i64 0, i64 (%[A-Za-z0-9_.$]+)`)

// defsOf indexes every register definition in the IR by register name.
func defsOf(ir string) map[string]string {
	defs := make(map[string]string)
	for _, line := range strings.Split(ir, "\n") {
		if m := defineRe.FindStringSubmatch(line); m != nil {
			defs[m[1]] = strings.TrimSpace(m[2])
		}
	}
	return defs
}

// TestArrayIndexI32IndexIsWidenedToI64 is the core regression: the reported
// program must emit a GEP whose index operand is an i64 register (produced by
// widening the i32 index), never the i32 value itself.
func TestArrayIndexI32IndexIsWidenedToI64(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    let v = [10, 20, 30]
    let i = 1
    println(v[i])
}
`, true)

	if !strings.Contains(r.LLVMIR, "sext i32") {
		t.Errorf("expected the i32 index to be sign-extended to i64; IR:\n%s", r.LLVMIR)
	}
	if !arrayExprIndexRe.MatchString(r.LLVMIR) {
		t.Errorf("expected an array getelementptr; IR:\n%s", r.LLVMIR)
	}

	defs := defsOf(r.LLVMIR)
	// Every array GEP index operand must be an i64 value, and it must not be
	// the register a `load i32` produced (the pre-fix shape).
	for _, m := range arrayExprIndexRe.FindAllStringSubmatch(r.LLVMIR, -1) {
		idx := m[2]
		def := defs[idx]
		if strings.HasPrefix(def, "load i32") {
			t.Errorf("array GEP index %s is a raw i32 load (%q); IR:\n%s", idx, def, r.LLVMIR)
		}
		if !strings.Contains(def, "to i64") && !strings.Contains(def, " i64 ") {
			t.Errorf("array GEP index %s is not an i64 value (defined by %q)", idx, def)
		}
	}

	// The same rule applies to every getelementptr in the module: an index
	// operand must never be a freshly loaded i32.
	for _, m := range gepIndexRe.FindAllStringSubmatch(r.LLVMIR, -1) {
		if def := defs[m[1]]; strings.HasPrefix(def, "load i32") {
			t.Errorf("getelementptr index %s is a raw i32 load (%q); IR:\n%s", m[1], def, r.LLVMIR)
		}
	}
}

// TestArrayIndexEveryIntegerWidthReadsWronglyBeforeTheFix covers the widths a
// user can actually name. The unsigned and 8/64-bit indices must widen with the
// matching conversion (zero-extension for unsigned, sign-extension for signed),
// and an i64-sized index must need none.
func TestArrayIndexEveryIntegerWidth(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    let v = [10, 20, 30]
    let s: i32 = 2
    let l: i64 = 2
    let u: u32 = 1
    let b: u8 = 2
    let n: usize = 1
    println(v[s])
    println(v[l])
    println(v[u])
    println(v[b])
    println(v[n])
}
`, true)

	defs := defsOf(r.LLVMIR)
	sawSext, sawZext := false, false
	for _, m := range arrayExprIndexRe.FindAllStringSubmatch(r.LLVMIR, -1) {
		def := defs[m[2]]
		switch {
		case strings.HasPrefix(def, "sext i32"):
			sawSext = true
		case strings.HasPrefix(def, "zext"):
			sawZext = true
		case strings.Contains(def, "load i64"):
			// usize/u64/isize/i64 indices are already i64: no conversion.
		case strings.Contains(def, " i64 "):
			// An i64 value (e.g. `add i64`) needs no conversion either.
		default:
			t.Errorf("array GEP index %s has an unexpected definition: %q", m[2], def)
		}
	}
	if !sawSext {
		t.Errorf("expected a sign-extension for the i32 index; IR:\n%s", r.LLVMIR)
	}
	if !sawZext {
		t.Errorf("expected a zero-extension for an unsigned index; IR:\n%s", r.LLVMIR)
	}
}

// TestArrayIndexAssignmentWidensIndexToo pins the address path: `v[i] = 99`
// goes through lowerAddr, which had the same i32 hole as the value read.
func TestArrayIndexAssignmentWidensIndexToo(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    let mut v = [10, 20, 30]
    let i = 1
    v[i] = 99
    println(v[i])
}
`, true)

	if !strings.Contains(r.LLVMIR, "sext i32") {
		t.Errorf("expected the assignment's index to be widened; IR:\n%s", r.LLVMIR)
	}
	defs := defsOf(r.LLVMIR)
	for _, m := range gepIndexRe.FindAllStringSubmatch(r.LLVMIR, -1) {
		if def := defs[m[1]]; strings.HasPrefix(def, "load i32") {
			t.Errorf("getelementptr index %s is a raw i32 load (%q); IR:\n%s", m[1], def, r.LLVMIR)
		}
	}
}

// TestIndexNonIntegerIsDiagnosed is the other half of the goal: an index that
// is not an integer has no meaning and must be rejected at check time instead
// of being lowered.
func TestIndexNonIntegerIsDiagnosed(t *testing.T) {
	r := CompileFail(t, `
fn main() {
    let v = [10, 20, 30]
    println(v["x"])
}
`)
	if !HasErrorContaining(r.Bag, "index must be an integer, but got &str") {
		t.Fatalf("expected the non-integer index diagnostic, got: %v", r.Bag.All())
	}
	if errs := r.Bag.Errors(); len(errs) != 1 {
		t.Errorf("expected exactly one diagnostic, got %d: %v", len(errs), errs)
	}
}
