package e2e

import (
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// The cast matrix, end to end.
//
// `as` is a closed matrix: pkg/sema/checker_cast.go decides which pairs are
// allowed (number<->number, address<->address, address<->integer) and
// pkg/codegen/llvm's numericConvert is supposed to implement exactly those.
// When the two disagree the failure is silent in the checker and fatal in the
// backend, which is how `"x" as char`, `true as char` and - after those were
// fixed - every `&T as i32` reached llc:
//
//	let n: i32 = 1; let v: &i32 = &n; let r: i32 = v as i32
//	// ./kova check: OK: 1 file(s) type-checked
//	// llc: '%ld.4' defined with type 'ptr' but expected 'i32'
//	//      store i32 %ld.4, i32* %v.3
//
// The char-shaped tests could not see that one: they cast from numbers, and a
// reference is an address. So this test stops sampling the interesting pairs
// and enumerates the whole matrix instead. For every (source, target) cell it
// requires one of exactly two outcomes:
//
//   - the checker rejects it, and the only diagnostic is E-TYPE-045 (a
//     rejected cast must not cascade, and no other rule may be the reason); or
//   - the checker accepts it, and the emitted module passes the store-type
//     resolver in ir_store_types.go - the same rule llc's verifier applies, so
//     a value of one type can never be stored into a slot of another - and, when
//     the cell is an address<->integer conversion, the module contains the
//     ptrtoint/inttoptr instruction that conversion is supposed to be. A cell
//     that "works" because no instruction was emitted at all (the operand
//     happened to have the right type already) is not proof, so the address
//     cells assert the instruction by name.
//
// Everything is one program per cell, so a cell's verdict is independent of its
// neighbours; the subtests run in parallel because each is an independent sema
// run.

// castMatrixProgram wraps one cast in a program that declares a value of every
// non-literal source kind, so a cell can name any of them.
func castMatrixProgram(expr, target string) string {
	return fmt.Sprintf(`
extern "C" fn malloc(n: usize) -> *u8;
struct S { n: i32 }
fn mk() -> String { let s: String = "x"; return s }
fn main() {
    let p: *u8 = malloc(4)
    let n: i32 = 5
    let r: &i32 = &n
    let s: String = mk()
    let t: (i32, i32) = (1, 2)
    let mut v: Vec[i32] = Vec::new[i32]()
    v.push(1)
    let out: %s = %s as %s
    println("ok")
}
`, target, expr, target)
}

// castMatrixSources is one value of every type a cast could name as its source,
// spelled as an expression the program above can evaluate.
func castMatrixSources() []struct{ name, expr string } {
	return []struct{ name, expr string }{
		// Every integer width, so a width the backend mishandles cannot hide
		// behind a representative one.
		{"i8", "65i8"},
		{"u8", "65u8"},
		{"i16", "65i16"},
		{"u16", "65u16"},
		{"i32", "65i32"},
		{"u32", "65u32"},
		{"i64", "65i64"},
		{"u64", "65u64"},
		{"isize", "65isize"},
		{"usize", "65usize"},
		{"char", "'A'"},
		{"f16", "1.5 as f16"},
		{"f32", "1.5f32"},
		{"f64", "1.5"},
		// Both spellings of an address.
		{"ptr", "p"},
		{"ref", "r"},
		// The shapes a cast has no conversion for at all.
		{"bool", "true"},
		{"strref", `"x"`},
		{"string", "s"},
		{"unit", "()"},
		{"struct", "S { n: 1 }"},
		{"vec", "v"},
		{"tuple", "t"},
	}
}

// castMatrixTargets is every type a cast could name as its target.
func castMatrixTargets() []string {
	return []string{
		"i8", "u8", "i16", "u16", "i32", "u32", "i64", "u64", "isize", "usize",
		"char", "f16", "f32", "f64",
		"*u8", "&i32",
	}
}

// isAddressSpelling reports whether a matrix spelling names an address type.
func isAddressSpelling(s string) bool {
	return s == "ptr" || s == "ref" || s == "*u8" || s == "&i32"
}

// isIntegerSpelling reports whether a matrix spelling names an integer target
// (char is deliberately not one: a cast to char from an address is rejected).
func isIntegerSpelling(s string) bool {
	switch s {
	case "i8", "u8", "i16", "u16", "i32", "u32", "i64", "u64", "isize", "usize":
		return true
	}
	return false
}

// TestCastMatrixEveryPairIsRejectedOrCompiles is the guard for "nothing that
// passes `check` can fail in llc", stated over the whole matrix rather than
// over the cells someone thought of.
func TestCastMatrixEveryPairIsRejectedOrCompiles(t *testing.T) {
	var accepted, rejected atomic.Int64
	for _, src := range castMatrixSources() {
		for _, target := range castMatrixTargets() {
			src, target := src, target
			t.Run(src.name+"_to_"+target, func(t *testing.T) {
				t.Parallel()
				r := Compile(castMatrixProgram(src.expr, target), true)

				if r.Bag.HasErrors() {
					rejected.Add(1)
					// A rejected cell. The rejection must be the cast rule's
					// own diagnostic, and nothing else: a second code would
					// mean the cast leaked into the positions it is written in.
					for _, d := range r.Bag.Errors() {
						if d.Code != diagnostics.EType045 {
							t.Fatalf("cell %s -> %s was rejected with %s, not the cast rule's E-TYPE-045: %s",
								src.name, target, d.Code, d.Message)
						}
					}
					if r.HasIR || r.LLVMIR != "" {
						t.Fatalf("cell %s -> %s was rejected but still reached codegen", src.name, target)
					}
					return
				}

				// An accepted cell: the backend has to be able to lower it.
				accepted.Add(1)
				if !r.HasIR || r.LLVMIR == "" {
					t.Fatalf("cell %s -> %s passed `check` but no IR was emitted", src.name, target)
				}
				mismatches, unknown := irStoreTypeReport(r.LLVMIR)
				for _, m := range mismatches {
					t.Errorf("cell %s -> %s passed `check` but emits a store llc rejects: %s", src.name, target, m)
				}
				if len(unknown) > 0 {
					// The resolver could not type the value, so this cell was
					// not actually checked; fail rather than pass vacuously.
					t.Fatalf("cell %s -> %s: the store resolver does not model %v, so the cell cannot be verified",
						src.name, target, unknown)
				}

				// Address <-> integer must be a real conversion, not a value
				// that happened to arrive with the right type.
				switch {
				case isAddressSpelling(src.name) && isIntegerSpelling(target):
					if !strings.Contains(r.LLVMIR, "ptrtoint") {
						t.Errorf("cell %s -> %s is an address-to-integer cast but the module has no ptrtoint:\n%s",
							src.name, target, functionBody(t, r.LLVMIR, "i32 @__kova_main()"))
					}
				case isIntegerSpelling(src.name) && isAddressSpelling(target):
					if !strings.Contains(r.LLVMIR, "inttoptr") {
						t.Errorf("cell %s -> %s is an integer-to-address cast but the module has no inttoptr:\n%s",
							src.name, target, functionBody(t, r.LLVMIR, "i32 @__kova_main()"))
					}
				}
			})
		}
	}
	// Both halves must actually have run: a matrix that silently stopped
	// accepting (or stopped rejecting) would otherwise verify nothing. This
	// has to be a cleanup, not a plain statement: the cells are parallel
	// subtests, so they only run after this function's body has returned.
	t.Cleanup(func() {
		if accepted.Load() == 0 {
			t.Fatal("the matrix accepted no cell at all, so the accepted half verified nothing")
		}
		if rejected.Load() == 0 {
			t.Fatal("the matrix rejected no cell at all, so the rejection half verified nothing")
		}
		t.Logf("cast matrix: %d cells, %d accepted, %d rejected",
			accepted.Load()+rejected.Load(), accepted.Load(), rejected.Load())
	})
}

// TestCastReferenceToIntegerEmitsPtrtoint pins the specific defect this matrix
// was written for, at the instruction level: a reference is an address, so
// `&T as <integer>` is ptrtoint and `integer as &T` is inttoptr, exactly as for
// a raw pointer. Both directions used to pass `check` and die in llc because
// numericConvert's pointer arms tested sema.TypePtr only.
func TestCastReferenceToIntegerEmitsPtrtoint(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    let n: i32 = 7
    let v: &i32 = &n
    let wide: i64 = v as i64
    let narrow: i8 = v as i8
    let addr: usize = v as usize
    let back: &i32 = addr as &i32
    let raw: *u8 = v as *u8
    println(wide); println(narrow); println(addr != 0); println(back as usize != 0); println(raw as usize != 0)
}
`, true)
	body := functionBody(t, r.LLVMIR, "i32 @__kova_main()")
	if !strings.Contains(body, "ptrtoint") {
		t.Errorf("`&i32 as i64` must emit ptrtoint:\n%s", body)
	}
	// A target narrower than the pointer goes through i64 and a trunc, so the
	// value keeps its low bits instead of being handed on at the wrong width.
	if !strings.Contains(body, "trunc i64") {
		t.Errorf("a narrow integer target must truncate the pointer-width value:\n%s", body)
	}
	if !strings.Contains(body, "inttoptr") {
		t.Errorf("`usize as &i32` must emit inttoptr:\n%s", body)
	}

	mismatches, unknown := irStoreTypeReport(r.LLVMIR)
	for _, m := range mismatches {
		t.Errorf("store type mismatch: %s", m)
	}
	if len(unknown) > 0 {
		t.Errorf("the store resolver does not model %v", unknown)
	}
}
