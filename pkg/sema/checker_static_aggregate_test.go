package sema

import (
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// staticInitFullyFolded reports whether every leaf of a lowered static
// initializer is something codegen can write as an LLVM constant: a literal, a
// `&str` literal, a cast or negation of one, or an aggregate of those.
//
// It replaces the old isConstantStaticInit predicate the production checker used
// to consult. The rule now lives in one place - checker.foldStaticInit, which
// reuses the `const` evaluator - so the tests assert the *shape of the folded
// result* ("no computed node survived") instead of re-running a second copy of
// the rule, which is exactly the duplication that let a `const` fold arithmetic
// while a `static` refused it.
func staticInitFullyFolded(e Expr) bool {
	switch v := e.(type) {
	case *IntLit, *FloatLit, *BoolLit, *CharLit, *UnitLit, *StringLit:
		return true
	case *CastExpr:
		return staticInitFullyFolded(v.X)
	case *UnaryExpr:
		return v.Op == "-" && staticInitFullyFolded(v.X)
	case *StructLit:
		for _, f := range v.Fields {
			if !staticInitFullyFolded(f.Value) {
				return false
			}
		}
		return true
	case *TupleLit:
		for _, el := range v.Elems {
			if !staticInitFullyFolded(el) {
				return false
			}
		}
		return true
	case *ArrayLit:
		if v.RepeatVal != nil {
			if _, ok := v.RepeatCnt.(*IntLit); !ok {
				return false
			}
			return staticInitFullyFolded(v.RepeatVal)
		}
		for _, el := range v.Elems {
			if !staticInitFullyFolded(el) {
				return false
			}
		}
		return true
	}
	return false
}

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
		if !staticInitFullyFolded(s.Value) {
			t.Errorf("static %s: the initializer is not fully folded (%T), so codegen would emit zeroinitializer", tc.name, s.Value)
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
	if !staticInitFullyFolded(n.Value) {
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
	if !staticInitFullyFolded(s.Value) {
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

// TestStaticFoldsConstantArithmetic is the parity the folder exists for: a
// `static` initializer is folded by the *same* evaluator a `const` initializer
// uses, so every expression a `const` accepts is accepted here too, folded to
// the literal it stands for.
//
// Before this the static position had its own predicate that knew only literals,
// casts and negations, so `static THRESHOLD: i32 = 1024 * 1024` and
// `static BITS: i32 = 1 << 20` were E-CONST-UNSUPPORTED while the identical
// `const` declarations folded - a runtime threshold had to be written as a
// folded decimal, which is exactly the sort of number nobody can check by eye.
//
// The assertions are on the *folded* value, not merely on acceptance: an
// initializer that type-checks but still holds a computed node would reach
// codegen and be emitted as `zeroinitializer`.
func TestStaticFoldsConstantArithmetic(t *testing.T) {
	src := `
struct Cfg { threshold: i64, bits: i32, enabled: bool }

const BASE: i32 = 40

static THRESHOLD: i32 = 1024 * 1024
static BITS: i32 = 1 << 20
static SHIFTED_DOWN: i32 = 1024 >> 3
static COMPARED: bool = 2 + 2 == 4
static NEGATED: i32 = -(2 + 3)
static VIA_CONST: i32 = BASE + 2
static CFG: Cfg = Cfg { threshold: 512 * 2, bits: 5 << 1, enabled: 1 < 2 }
static T: (i32, i32) = (2 * 3, 10 - 4)
static A: [i32; 2] = [2 * 3, 10 - 4]
static Z: [u8; 8] = [7 + 1; 4 + 4]

fn main() {
    println(THRESHOLD)
}
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)

	intVal := func(name string) (int64, bool) {
		t.Helper()
		lit, ok := staticByName(t, prog, name).Value.(*IntLit)
		if !ok {
			return 0, false
		}
		return lit.Val, true
	}
	for _, tc := range []struct {
		name string
		want int64
	}{
		{"THRESHOLD", 1024 * 1024},
		{"BITS", 1 << 20},
		{"SHIFTED_DOWN", 1024 >> 3},
		{"NEGATED", -5},
		{"VIA_CONST", 42},
	} {
		got, ok := intVal(tc.name)
		if !ok {
			t.Fatalf("static %s lowered to %T, want an *IntLit (the initializer was not folded)",
				tc.name, staticByName(t, prog, tc.name).Value)
		}
		if got != tc.want {
			t.Errorf("static %s folded to %d, want %d", tc.name, got, tc.want)
		}
	}

	if bl, ok := staticByName(t, prog, "COMPARED").Value.(*BoolLit); !ok || !bl.Val {
		t.Errorf("static COMPARED lowered to %T, want BoolLit(true)", staticByName(t, prog, "COMPARED").Value)
	}

	// A folded field of a struct constant: one global of the aggregate's shape,
	// with each field already reduced to its literal.
	cfg, ok := staticByName(t, prog, "CFG").Value.(*StructLit)
	if !ok {
		t.Fatalf("static CFG lowered to %T, want *StructLit", staticByName(t, prog, "CFG").Value)
	}
	if len(cfg.Fields) != 3 {
		t.Fatalf("static CFG lowered with %d field(s), want 3", len(cfg.Fields))
	}
	for i, want := range []int64{1024, 10} {
		lit, ok := cfg.Fields[i].Value.(*IntLit)
		if !ok || lit.Val != want {
			t.Errorf("static CFG field %d lowered to %T, want IntLit(%d)", i, cfg.Fields[i].Value, want)
		}
	}
	if bl, ok := cfg.Fields[2].Value.(*BoolLit); !ok || !bl.Val {
		t.Errorf("static CFG's `enabled` field lowered to %T, want BoolLit(true)", cfg.Fields[2].Value)
	}

	// The tuple and array positions fold the same way.
	tup, ok := staticByName(t, prog, "T").Value.(*TupleLit)
	if !ok {
		t.Fatalf("static T lowered to %T, want *TupleLit", staticByName(t, prog, "T").Value)
	}
	for i, want := range []int64{6, 6} {
		lit, ok := tup.Elems[i].(*IntLit)
		if !ok || lit.Val != want {
			t.Errorf("static T element %d lowered to %T, want IntLit(%d)", i, tup.Elems[i], want)
		}
	}
	arr, ok := staticByName(t, prog, "A").Value.(*ArrayLit)
	if !ok {
		t.Fatalf("static A lowered to %T, want *ArrayLit", staticByName(t, prog, "A").Value)
	}
	for i, want := range []int64{6, 6} {
		lit, ok := arr.Elems[i].(*IntLit)
		if !ok || lit.Val != want {
			t.Errorf("static A element %d lowered to %T, want IntLit(%d)", i, arr.Elems[i], want)
		}
	}

	// The repeat form's count is folded too: `[7 + 1; 4 + 4]` is eight bytes of
	// eight, and the count became the literal that sizes the storage.
	z, ok := staticByName(t, prog, "Z").Value.(*ArrayLit)
	if !ok {
		t.Fatalf("static Z lowered to %T, want *ArrayLit", staticByName(t, prog, "Z").Value)
	}
	if z.RepeatVal == nil {
		t.Fatal("static Z is not a repeat-form array literal")
	}
	if cnt, ok := z.RepeatCnt.(*IntLit); !ok || cnt.Val != 8 {
		t.Errorf("static Z's repeat count lowered to %T, want IntLit(8)", z.RepeatCnt)
	}
	if lit, ok := z.RepeatVal.(*IntLit); !ok || lit.Val != 8 {
		t.Errorf("static Z's repeated value lowered to %T, want IntLit(8)", z.RepeatVal)
	}
	if z.Ty == nil || z.Ty.Len != 8 {
		t.Errorf("static Z's array type is %v, want a length of 8", z.Ty)
	}

	for _, name := range []string{"THRESHOLD", "CFG", "T", "A", "Z"} {
		if !staticInitFullyFolded(staticByName(t, prog, name).Value) {
			t.Errorf("static %s: a computed node survived the fold, so codegen would emit zeroinitializer", name)
		}
	}
}

// TestStaticFoldReportsOneDiagnosticPerProblem pins the interaction between the
// static folder and the const evaluator: a fold that has *already* reported its
// own problem (here a division by zero) must not be answered with a second,
// less specific "must be a constant expression" at the same initializer.
func TestStaticFoldReportsOneDiagnosticPerProblem(t *testing.T) {
	_, bag := analyze(t, `static A: i32 = 1 / 0
fn main() { println(A) }`)
	requireConstCode(t, bag, diagnostics.EConst006)
	for _, e := range bag.Errors() {
		if e.Code == diagnostics.EConstUnsupported {
			t.Errorf("a division by zero also produced %s: %s", e.Code, e.Message)
		}
	}
}

// TestStaticRejectsValuesThatNeedStorageAtRunTime is the other half of the rule:
// folding must not turn a read of module state into a constant. A field of
// another static is known only once that global is written, so it stays
// E-CONST-UNSUPPORTED however simple the expression looks.
func TestStaticRejectsValuesThatNeedStorageAtRunTime(t *testing.T) {
	_, bag := analyze(t, `
struct Pair { a: i32, b: i32 }
static P: Pair = Pair { a: 1, b: 2 }
static A: i32 = P.a + 1
fn main() { println(A) }
`)
	requireConstCode(t, bag, diagnostics.EConstUnsupported)
}
