package sema

import (
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Aggregate constants for `static`.
//
// A static used to accept only a literal, a `&str` literal, or a cast or
// negation of one, so a runtime could keep one global *per scalar* but never the
// one global its state actually is: `static GC: GcState = GcState { threshold:
// 1024, live: 0 }` was E-CONST-UNSUPPORTED while four separate `static mut`
// scalars were fine. The rule is the same in both directions - an aggregate is a
// constant exactly when every part of it is - so what is pinned here is the
// recursion and its two edges: a non-constant part anywhere inside is still
// rejected, and an owner anywhere inside is still refused.
//
// Pinned executably by tests/integration/test_static_struct_fields.kova
// (positive) and test_static_aggregate_not_constant.kova (negative).

// staticByName returns the HIR node of a declared static.
func staticByName(t *testing.T, prog *Program, name string) *Static {
	t.Helper()
	for _, m := range prog.Modules {
		for _, s := range m.Statics {
			if s.Name == name {
				return s
			}
		}
	}
	t.Fatalf("static %q not found in program", name)
	return nil
}

// TestStaticAcceptsAggregateConstants covers the three aggregate shapes and
// checks the lowered initializer really is the aggregate literal - not a
// zeroinitializer standing in for one - because a static that type-checks and
// then initialises to zero is the failure mode a shape-only test misses.
func TestStaticAcceptsAggregateConstants(t *testing.T) {
	src := `
struct Pair { a: i32, b: i32 }
struct Nested { p: Pair, tag: u8, nums: [i32; 3] }

static P: Pair = Pair { a: 0, b: 1 }
static T: (i32, f64, bool) = (7, 2.5, true)
static A: [i32; 4] = [10, 20, 30, 40]
static Z: [u8; 3] = [7; 3]
static N: Nested = Nested { p: Pair { a: 5, b: 6 }, tag: 9u8, nums: [1, 2, 3] }

fn main() {
    println(P.a)
}
`
	prog := mustCheckProgram(t, src)

	for _, tc := range []struct {
		name string
		want func(Expr) bool
		desc string
	}{
		{"P", func(e Expr) bool { _, ok := e.(*StructLit); return ok }, "a struct literal"},
		{"T", func(e Expr) bool { _, ok := e.(*TupleLit); return ok }, "a tuple literal"},
		{"A", func(e Expr) bool { _, ok := e.(*ArrayLit); return ok }, "an array literal"},
		{"Z", func(e Expr) bool { _, ok := e.(*ArrayLit); return ok }, "an array repeat literal"},
	} {
		s := staticByName(t, prog, tc.name)
		if s.Value == nil {
			t.Fatalf("static %s has no lowered initializer", tc.name)
		}
		if !tc.want(s.Value) {
			t.Errorf("static %s lowered to %T, want %s", tc.name, s.Value, tc.desc)
		}
		if !isConstantStaticInit(s.Value) {
			t.Errorf("static %s: isConstantStaticInit(%T) is false, so codegen would emit zeroinitializer", tc.name, s.Value)
		}
	}

	// The declared type reaches the initializer, so an unsuffixed literal takes
	// the element type instead of the `i32` default. Without this `[7; 3]` was a
	// `[i32; 3]` assigned to a `[u8; 3]`.
	z := staticByName(t, prog, "Z")
	arr := z.Value.(*ArrayLit)
	if arr.RepeatVal == nil {
		t.Fatal("static Z is not a repeat-form array literal")
	}
	if got := arr.RepeatVal.Type(); got == nil || got.Kind != TypeU8 {
		t.Errorf("static Z's repeat value has type %s, want u8 (the declared element type)", got)
	}

	// A nested aggregate is a constant when its parts are.
	n := staticByName(t, prog, "N")
	if !isConstantStaticInit(n.Value) {
		t.Errorf("static N (nested struct) is not accepted as a constant")
	}
}

// TestStaticRejectsNonConstantAggregateParts is the negative half: one
// non-constant field is enough, at any depth.
func TestStaticRejectsNonConstantAggregateParts(t *testing.T) {
	for _, tc := range []struct {
		name string
		src  string
		want string
	}{
		{
			name: "call inside a struct field",
			src: `
struct Pair { a: i32, b: i32 }
fn compute() -> i32 { return 3 }
static P: Pair = Pair { a: compute(), b: 1 }
fn main() { println(P.a) }
`,
			want: "must be a constant expression",
		},
		{
			name: "call inside a nested struct field",
			src: `
struct Inner { n: i32 }
struct Outer { i: Inner }
fn compute() -> i32 { return 3 }
static O: Outer = Outer { i: Inner { n: compute() } }
fn main() { println(O.i.n) }
`,
			want: "must be a constant expression",
		},
		{
			name: "call inside an array element",
			src: `
fn compute() -> i32 { return 3 }
static A: [i32; 2] = [1, compute()]
fn main() { println(A[0]) }
`,
			want: "must be a constant expression",
		},
		{
			name: "repeat count that is not an integer literal",
			src: `
fn count() -> i32 { return 3 }
static A: [i32; 3] = [1; count()]
fn main() { println(A[0]) }
`,
			want: "must be a constant expression",
		},
		{
			name: "tuple element that is a call",
			src: `
fn compute() -> i32 { return 3 }
static T: (i32, i32) = (1, compute())
fn main() { println(T.0) }
`,
			want: "must be a constant expression",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, bag := analyze(t, tc.src)
			requireErrorContaining(t, bag, tc.want)
		})
	}
}

// TestStaticRejectsOwnerHiddenInAnAggregate is the hole the recursion closes.
// `staticTypeAllowed` used to look only at the top-level type, so a
// `struct State { name: String }` was storable as far as that check was
// concerned; the initializer was rejected a moment later for an unrelated
// reason, which is why nobody noticed. Now that a `State { name: "x" }` is a
// legal constant, the type check is the only thing standing between the program
// and a global that owns a String no scope will ever release.
func TestStaticRejectsOwnerHiddenInAnAggregate(t *testing.T) {
	for _, tc := range []struct {
		name string
		src  string
		want string
	}{
		{
			name: "String field in a struct",
			src: `
struct State { name: String, n: i32 }
static S: State = State { name: "x", n: 1 }
fn main() { println(S.n) }
`,
			want: "may not hold",
		},
		{
			name: "String nested one level deeper",
			src: `
struct Inner { name: String }
struct Outer { i: Inner }
static O: Outer = Outer { i: Inner { name: "x" } }
fn main() { println(1) }
`,
			want: "may not hold",
		},
		{
			name: "Vec element in an array of Vecs",
			src: `
static V: [Vec[i32]; 2] = [1, 2]
fn main() { println(1) }
`,
			want: "may not hold",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, bag := analyze(t, tc.src)
			requireErrorContaining(t, bag, tc.want)
			requireConstCode(t, bag, diagnostics.EConstUnsupported)
		})
	}
}

// TestStaticPointerFieldsAreAllowed pins the other side of that walk: a pointer
// is an address, not an owner, so a struct of raw pointers - which is what a
// runtime's state actually looks like - must stay storable.
func TestStaticPointerFieldsAreAllowed(t *testing.T) {
	src := `
struct GcState { head: *u8, live: i64, threshold: i64 }

static GC: GcState = GcState { head: 0 as *u8, live: 0, threshold: 1024 }

fn main() {
    println(GC.threshold)
    println(GC.head as usize)
}
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	s := staticByName(t, prog, "GC")
	if !isConstantStaticInit(s.Value) {
		t.Errorf("a struct of pointers and integers must be a constant aggregate")
	}
}

// TestStaticRejectsOwnerHiddenInAnEnumPayload extends the walk to sums.
//
// The recursion was written for struct, tuple and array types first, and an enum
// fell through to "allowed": `static M: Maybe = Maybe::N` was accepted even when
// another variant carried a `String`, which is the same leak the struct case
// closes, reached through a tag instead of a field. A static's *type* has to be
// storable whatever value it holds right now, so every variant is walked.
func TestStaticRejectsOwnerHiddenInAnEnumPayload(t *testing.T) {
	src := `
enum Maybe { S(String), N }
static M: Maybe = Maybe::N
fn main() { println(1) }
`
	_, bag := analyze(t, src)
	if !bag.HasErrors() {
		t.Fatalf("a static of an enum type whose variant holds a String was accepted; " +
			"the global would own a String no scope releases")
	}
	requireErrorContaining(t, bag, "may not hold")
	requireConstCode(t, bag, diagnostics.EConstUnsupported)
}
