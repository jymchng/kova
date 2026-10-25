package sema

import (
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Const generic parameters (PRD p3-07), type-checking side.
//
// A const parameter is a compile-time integer that participates in the type: in
//
//	fn dot[const N: usize](a: [f64; N], b: [f64; N]) -> f64
//
// N is part of both parameter types and of the instantiation key. Two things
// follow, and both are pinned here:
//
//   - the value must be *inferred* from the argument's array length, so
//     `dot(a, b)` works without a turbofish, and two calls with different
//     lengths produce two distinct instantiations rather than one broken one;
//   - the section-12 diagnostics are raised when the arguments cannot supply a
//     usable value: it is not an integer (E-CONST-TYPE), it cannot be evaluated
//     (E-CONST-EVAL), it does not fit the declared type (E-CONST-RANGE), two
//     lengths name the same N with different values (E-CONST-MISMATCH), or the
//     array length is an expression that can never be a const (E-CONST-
//     UNSUPPORTED).
//
// The integration fixtures tests/integration/test_const_generic* exercise the
// same paths through the real binary.

// requireConstCode asserts the bag contains exactly one error with this code.
func requireConstCode(t *testing.T, bag *diagnostics.Bag, code diagnostics.Code) {
	t.Helper()
	n := 0
	for _, d := range bag.Errors() {
		if d.Code == code {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("want exactly one %s, got %d in %v", code, n, bag.All())
	}
}

// TestConstGenericInferredFromArrayLength pins the inference that makes the
// PRD's own `dot(a, b)` spelling compile, in both generic spellings.
func TestConstGenericInferredFromArrayLength(t *testing.T) {
	ok := []struct {
		name string
		src  string
	}{
		{"const spelling, inferred from the argument", `
			fn dot[const N: i32](a: [f64; N], b: [f64; N]) -> f64 {
				let mut sum = 0.0
				let mut i = 0
				while i < N { sum = sum + a[i] * b[i]; i = i + 1 }
				return sum
			}
			fn main() { println(dot([1.0, 2.0, 3.0], [4.0, 5.0, 6.0])) }`},
		{"comptime spelling still works", `
			fn dot[comptime N: i32](a: [f64; N], b: [f64; N]) -> i32 { return N }
			fn main() { println(dot([1.0, 2.0], [3.0, 4.0])) }`},
		{"two lengths give two instantiations", `
			fn size[const N: i32](a: [i32; N]) -> i32 { return N }
			fn main() {
				println(size([1, 2]))
				println(size([1, 2, 3, 4]))
			}`},
		{"an explicit value argument is accepted", `
			fn size[const N: i32](a: [i32; N]) -> i32 { return N }
			fn main() { println(size[3]([1, 2, 3])) }`},
		{"a const generic struct infers its length from the field", `
			struct Buf[const N: i32] { data: [i32; N], len: i32 }
			fn main() {
				let b = Buf { data: [10, 20, 30], len: 3 }
				println(b.len)
			}`},
	}
	for _, tc := range ok {
		t.Run(tc.name, func(t *testing.T) {
			_, bag := analyze(t, tc.src)
			requireNoErrors(t, bag)
		})
	}
}

// TestConstGenericMismatchedLengthsRejected pins E-CONST-MISMATCH: two
// parameters naming the same N must agree.
func TestConstGenericMismatchedLengthsRejected(t *testing.T) {
	_, bag := analyze(t, `
		fn dot[const N: i32](a: [f64; N], b: [f64; N]) -> f64 { return 0.0 }
		fn main() {
			let a = [1.0, 2.0, 3.0]
			let b = [4.0, 5.0]
			println(dot(a, b))
		}`)
	requireConstCode(t, bag, diagnostics.EConstMismatch)
}

// TestConstGenericTypeMustBeInteger pins E-CONST-TYPE.
func TestConstGenericTypeMustBeInteger(t *testing.T) {
	_, bag := analyze(t, `
		fn g[const N: bool](x: i32) -> i32 { return x }
		fn main() { println(g(1)) }`)
	requireConstCode(t, bag, diagnostics.EConstType)
}

// TestConstGenericRangeChecked pins E-CONST-RANGE: const evaluation must not
// truncate silently.
func TestConstGenericRangeChecked(t *testing.T) {
	_, bag := analyze(t, `
		fn h[const N: u8](a: [i32; N]) -> i32 { return N }
		fn main() {
			let a = [1, 2, 3]
			println(h[300](a))
		}`)
	requireConstCode(t, bag, diagnostics.EConstRange)
}

// TestConstGenericUninferable pins E-CONST-EVAL: N appears in no array length,
// so the arguments cannot supply it and the call must say so rather than
// monomorphize with an unresolved length.
func TestConstGenericUninferable(t *testing.T) {
	_, bag := analyze(t, `
		fn g[const N: i32](x: i32) -> i32 { return x + N }
		fn main() { println(g(1)) }`)
	requireConstCode(t, bag, diagnostics.EConstEval)
}

// TestConstGenericUnsupportedLength pins E-CONST-UNSUPPORTED: a call can never
// size an array.
func TestConstGenericUnsupportedLength(t *testing.T) {
	_, bag := analyze(t, `
		fn f() -> i32 { return 3 }
		fn main() {
			let a: [i32; f()] = [1, 2, 3]
			println(len(a))
		}`)
	requireConstCode(t, bag, diagnostics.EConstUnsupported)
}
