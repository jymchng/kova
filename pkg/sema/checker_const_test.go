package sema

import (
	"math"
	"strings"
	"testing"
)

// Tests for `const` items.
//
// A `const` used to be accepted by the parser and recorded by the resolver, but
// the record was never read: every *use* of the name was reported as
// `undefined name N` at the use site, which pointed away from the declaration
// and explained nothing. A named constant is also the natural way to write the
// count of the repeat form of an array literal, so the failure showed up there
// too.
//
// The model pinned here: a `const` is an item, lowered once before any function
// body; its initializer must be a constant expression and is folded to the
// literal it stands for; a use of the name folds to that literal, so it works
// in every position a literal works in, including `[val; N]` and `[T; N]`; the
// type annotation is optional. A `comptime const` is deliberately left alone,
// exactly as the resolver left it, because the comptime machinery consumes it
// and nothing at run time may.
//
// Pinned executably by tests/integration/test_const_items.kova (positive) and
// test_const_item_invalid/ (negative).

// constByName returns the HIR node of a declared constant.
func constByName(t *testing.T, prog *Program, name string) *Const {
	t.Helper()
	for _, m := range prog.Modules {
		for _, c := range m.Consts {
			if c.Name == name {
				return c
			}
		}
	}
	t.Fatalf("constant %q not found in program", name)
	return nil
}

// returnValueOf returns the value expression of the n-th `return` of a function.
func returnValueOf(t *testing.T, prog *Program, fnName string, n int) Expr {
	t.Helper()
	fn := findFunction(t, prog, fnName)
	if fn.Body == nil {
		t.Fatalf("function %q has no body", fnName)
	}
	var seen int
	for _, st := range fn.Body.Stmts {
		rs, ok := st.(*ReturnStmt)
		if !ok {
			continue
		}
		if seen == n {
			return rs.Value
		}
		seen++
	}
	t.Fatalf("no return statement #%d in %q", n, fnName)
	return nil
}

// TestConstAnnotatedFoldsToLiteral is the reported reproduction: an annotated
// constant must be usable as an ordinary name, and the use must fold to the
// literal the constant stands for (so no storage is needed at run time).
func TestConstAnnotatedFoldsToLiteral(t *testing.T) {
	src := `const N: i32 = 3
fn f() -> i32 { return N }
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)

	con := constByName(t, prog, "N")
	if con.Type == nil || con.Type.Kind != TypeI32 {
		t.Fatalf("const N type = %s, want i32", con.Type)
	}
	lit, ok := con.Value.(*IntLit)
	if !ok {
		t.Fatalf("const N value is %T, want *IntLit", con.Value)
	}
	if lit.Val != 3 || lit.Ty.Kind != TypeI32 {
		t.Fatalf("const N value = %d (%s), want 3 (i32)", lit.Val, lit.Ty)
	}

	// The use in the body must be the same literal, not a variable read: the
	// name has no storage.
	use, ok := returnValueOf(t, prog, "f", 0).(*IntLit)
	if !ok {
		t.Fatalf("use of N lowered to %T, want *IntLit", returnValueOf(t, prog, "f", 0))
	}
	if use.Val != 3 {
		t.Fatalf("use of N = %d, want 3", use.Val)
	}
}

// TestConstUnannotatedInfersType pins that the annotation is optional, like
// `let`'s: `const N = 3` is an i32, `const A = 42u64` is a u64.
func TestConstUnannotatedInfersType(t *testing.T) {
	src := `const N = 3
const A = 42u64
const F = 1.25
const S = "hi"
const B = false
fn main() { println(N) println(A) println(F) println(S) println(B) }
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)

	cases := []struct {
		name string
		kind TypeKind
	}{
		{"N", TypeI32},
		{"A", TypeU64},
		{"F", TypeF64},
		{"S", TypeStrRef},
		{"B", TypeBool},
	}
	for _, tc := range cases {
		con := constByName(t, prog, tc.name)
		if con.Type == nil || con.Type.Kind != tc.kind {
			t.Errorf("const %s type = %s, want %v", tc.name, con.Type, tc.kind)
		}
		if con.Value == nil {
			t.Errorf("const %s has no folded value", tc.name)
		}
	}
}

// TestConstFromAnotherConst folds a constant whose initializer names another
// constant, including a forward reference: the pre-pass lowers every constant
// before any body, and constValue lowers one on demand when the name is reached
// first.
func TestConstFromAnotherConst(t *testing.T) {
	src := `const N: i32 = 3
const M: i32 = N + 1
const FWD: i32 = LATER
const LATER: i32 = 42
fn main() { println(M) println(FWD) }
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)

	for _, tc := range []struct {
		name string
		want int64
	}{{"N", 3}, {"M", 4}, {"FWD", 42}, {"LATER", 42}} {
		lit, ok := constByName(t, prog, tc.name).Value.(*IntLit)
		if !ok {
			t.Fatalf("const %s value is not an *IntLit", tc.name)
		}
		if lit.Val != tc.want {
			t.Errorf("const %s = %d, want %d", tc.name, lit.Val, tc.want)
		}
	}
}

// TestConstArithmeticAndComparison pins the folded operator set: arithmetic and
// comparison over literals, plus a signed literal and a boolean operation.
func TestConstArithmeticAndComparison(t *testing.T) {
	src := `const K: i32 = 1024 * 4
const R: i32 = 7 % 4
const NEG: i32 = -7
const BIG: bool = K > 0
const NOTBIG: bool = !(K > 0)
const BOTH: bool = BIG && true
const U: u64 = u64::MAX
const MIN: i32 = i32::MIN
const SHL: i32 = 1 << 20
const SHR: i32 = 1024 >> 3
fn main() { println(K) println(R) println(NEG) println(BIG) println(NOTBIG) println(BOTH) println(U) println(MIN) println(SHL) println(SHR) }
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)

	if lit := constByName(t, prog, "K").Value.(*IntLit); lit.Val != 4096 {
		t.Errorf("K = %d, want 4096", lit.Val)
	}
	if lit := constByName(t, prog, "R").Value.(*IntLit); lit.Val != 3 {
		t.Errorf("R = %d, want 3", lit.Val)
	}
	if lit := constByName(t, prog, "NEG").Value.(*IntLit); lit.Val != -7 {
		t.Errorf("NEG = %d, want -7", lit.Val)
	}
	for _, name := range []string{"BIG", "BOTH"} {
		bl, ok := constByName(t, prog, name).Value.(*BoolLit)
		if !ok || !bl.Val {
			t.Errorf("const %s is not the folded true", name)
		}
	}
	if bl, ok := constByName(t, prog, "NOTBIG").Value.(*BoolLit); !ok || bl.Val {
		t.Error("const NOTBIG is not the folded false")
	}
	u := constByName(t, prog, "U").Value.(*IntLit)
	if u.Mag() != math.MaxUint64 {
		t.Errorf("U = %d, want %d", u.Mag(), uint64(math.MaxUint64))
	}
	if lit := constByName(t, prog, "MIN").Value.(*IntLit); lit.Val != math.MinInt32 {
		t.Errorf("MIN = %d, want %d", lit.Val, int64(math.MinInt32))
	}
	// A shift is folded by the same folder, so `1 << 20` is a constant value and
	// not a "not a constant expression" rejection - which is what made a static
	// threshold have to be written as a folded decimal.
	if lit := constByName(t, prog, "SHL").Value.(*IntLit); lit.Val != 1<<20 {
		t.Errorf("SHL = %d, want %d", lit.Val, 1<<20)
	}
	if lit := constByName(t, prog, "SHR").Value.(*IntLit); lit.Val != 128 {
		t.Errorf("SHR = %d, want 128", lit.Val)
	}
}

// TestConstSuppliesArrayLengthAndRepeatCount is the reason the goal was found:
// a named constant is the natural way to write the count of `[val; N]`, and it
// must also give `[T; N]` a length instead of falling back to -1.
func TestConstSuppliesArrayLengthAndRepeatCount(t *testing.T) {
	src := `const N: i32 = 3
fn f() -> i32 {
    let r: [i32; N] = [7; N]
    return r[0]
}
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)

	_, ty := letExpr(t, prog, "f", 0)
	if ty == nil || ty.Kind != TypeArray {
		t.Fatalf("let type = %s, want an array", ty)
	}
	if ty.Len != 3 {
		t.Fatalf("array length = %d, want 3 (the value of N)", ty.Len)
	}
}

// TestConstLocalShadowsConstant pins the lookup order: a local binding of the
// same name wins inside a body, exactly as it does over a function name.
func TestConstLocalShadowsConstant(t *testing.T) {
	src := `const N: i32 = 3
fn f() -> i32 {
    let N = 99
    return N
}
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	if _, ok := returnValueOf(t, prog, "f", 0).(*VarExpr); !ok {
		t.Fatalf("use of the shadowing local lowered to %T, want *VarExpr", returnValueOf(t, prog, "f", 0))
	}
}

// TestConstInitializerMustBeConstant rejects a non-constant initializer at the
// declaration, which is the one place that can explain the problem. The old
// behaviour accepted the declaration and then blamed every use.
func TestConstInitializerMustBeConstant(t *testing.T) {
	src := `const N: i32 = f()
fn f() -> i32 { return 1 }
fn main() { println(N) }
`
	_, bag := analyze(t, src)
	requireErrorContaining(t, bag, "must be initialised with a constant expression")
	// Exactly once: the declaration is lowered once, not once per use.
	var n int
	for _, d := range bag.Errors() {
		if strings.Contains(d.Message, "must be initialised with a constant expression") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("reported the non-constant initializer %d times, want 1: %v", n, bag.Errors())
	}
}

// TestConstSelfReferenceReported pins the cycle guard: a constant defined in
// terms of itself is diagnosed instead of recursing without bound.
func TestConstSelfReferenceReported(t *testing.T) {
	src := `const A: i32 = A
fn main() { println(A) }
`
	_, bag := analyze(t, src)
	requireErrorContaining(t, bag, "defined in terms of itself")
}

// TestConstMutualReferenceReported is the same guard through a cycle of two
// constants.
func TestConstMutualReferenceReported(t *testing.T) {
	src := `const A: i32 = B
const B: i32 = A
fn main() { println(A) }
`
	_, bag := analyze(t, src)
	requireErrorContaining(t, bag, "defined in terms of itself")
}

// TestConstLiteralDoesNotFitDeclaredType pins that the annotated form uses the
// same literal-fit rule an annotated `let` uses.
func TestConstLiteralDoesNotFitDeclaredType(t *testing.T) {
	src := `const N: u8 = 300
fn main() { println(N) }
`
	_, bag := analyze(t, src)
	requireErrorContaining(t, bag, "integer literal 300 does not fit in u8")
}

// TestConstKindMismatchReported pins that a value of an unrelated type is
// rejected with the ordinary assignability message.
func TestConstKindMismatchReported(t *testing.T) {
	src := `const B: bool = 3
fn main() { println(B) }
`
	_, bag := analyze(t, src)
	requireErrorContaining(t, bag, "cannot assign i32 to bool")
}

// TestConstDivisionByZeroReported pins the arithmetic guard.
func TestConstDivisionByZeroReported(t *testing.T) {
	src := `const N: i32 = 1 / 0
fn main() { println(N) }
`
	_, bag := analyze(t, src)
	requireErrorContaining(t, bag, "division by zero in constant expression")
}

// TestConstStatementPositionRejected pins that a `const` written inside a block
// is rejected at the declaration with a message naming the fix, instead of
// being parsed as an expression (the old `expected expression, found const`).
func TestConstStatementPositionRejected(t *testing.T) {
	src := `fn main() { const N: i32 = 3; println(N) }
`
	_, bag := analyze(t, src)
	requireErrorContaining(t, bag, "only allowed at item level; use `let`")
}

// TestComptimeConstStaysOutOfScope pins the deliberate behaviour the goal
// records: a `comptime const` is consumed by the comptime machinery and is not
// registered as a name, so it keeps behaving exactly as it did.
func TestComptimeConstStaysOutOfScope(t *testing.T) {
	src := `comptime const N: i32 = 3
fn main() { println(1) }
`
	prog, bag := analyze(t, src)
	if prog.Symbols.Consts["N"] != nil {
		t.Fatal("a comptime const must not be registered as a name")
	}
	// Its own initializer is still not lowered by the const pre-pass.
	if c := constByName(t, prog, "N"); c.Value != nil {
		t.Fatalf("comptime const N was lowered to %T", c.Value)
	}
	requireNoErrors(t, bag)
}

// TestConstCrossModuleFolds pins that a constant declared in another module is
// usable both qualified and by short name, and can give a type a length.
func TestConstCrossModuleFolds(t *testing.T) {
	modSrc := `pub const SIDES: i32 = 4
pub const NAME: str = "square"
`
	mainSrc := `mod shape
use shape::SIDES
fn f() -> i32 {
    let r: [i32; SIDES] = [1; SIDES]
    return r[3]
}
fn g() -> str { return shape::NAME }
`
	bag, prog := analyzeModulePair(t, "shape", modSrc, mainSrc)
	requireNoErrors(t, bag)

	_, ty := letExpr(t, prog, "f", 0)
	if ty == nil || ty.Kind != TypeArray || ty.Len != 4 {
		t.Fatalf("array type = %s, want [i32; 4]", ty)
	}
	sl, ok := returnValueOf(t, prog, "g", 0).(*StringLit)
	if !ok || sl.Val != "square" {
		t.Fatalf("qualified const NAME folded to %v", returnValueOf(t, prog, "g", 0))
	}
}
