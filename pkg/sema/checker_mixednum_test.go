package sema

import (
	"strings"
	"testing"
)

// Tests for mixed-width numeric arithmetic.
//
// Every binary numeric operation used to be typed as, and lowered in, its LEFT
// operand's type: the right operand was converted to the left one and nothing
// converted the result back. So `let a = 1; let b: i64 = 2; let c = a + b`
// emitted `add i32 %a, %b` whose i32 result was then stored into an i64 slot,
// which llc rejected with
//
//	'%tmp.8' defined with type 'i32' but expected 'i64'
//
// `check` reported no error at all, so the program only failed at code
// generation. The operands are now computed in a common type (i64 there), which
// pkg/codegen/llvm/emitter_mixednum_test.go pins at the IR level and
// tests/integration/test_mixed_width_arith.kova pins end to end.

// letInitOf returns the initialiser of the `let <name>` statement of the named
// function.
func letInitOf(t *testing.T, prog *Program, fn, name string) Expr {
	t.Helper()
	var names []string
	for _, f := range prog.Modules[0].Functions {
		if f.Name != fn || f.Body == nil {
			continue
		}
		for _, st := range f.Body.Stmts {
			ls, ok := st.(*LetStmt)
			if !ok {
				continue
			}
			if ls.Name == name {
				return ls.Init
			}
			names = append(names, ls.Name)
		}
	}
	t.Fatalf("let %s in %s not found (lets present: %v)", name, fn, names)
	return nil
}

// TestOperandType pins the promotion rule itself: the lossless common type wins,
// two integer-like operands of the same width keep the left type, char behaves
// like the i32 it is in the backend, and pairs with no usable conversion report
// nil so the caller can decide.
func TestOperandType(t *testing.T) {
	tt := NewTypeTable()
	cases := []struct {
		name string
		l, r *Type
		want *Type
	}{
		{"i32 + i64", tt.I32, tt.I64, tt.I64},
		{"i64 + i32", tt.I64, tt.I32, tt.I64},
		{"i32 + i32", tt.I32, tt.I32, tt.I32},
		{"i32 + u32 (same width, no lossless type)", tt.I32, tt.U32, tt.I32},
		{"u32 + i32 (left type wins)", tt.U32, tt.I32, tt.U32},
		{"u32 + i64 (no usable conversion)", tt.U32, tt.I64, nil},
		{"f32 + f64", tt.F32, tt.F64, tt.F64},
		{"f64 + f32", tt.F64, tt.F32, tt.F64},
		{"i32 + f64 (no implicit conversion)", tt.I32, tt.F64, nil},
		{"char + i32", tt.Char, tt.I32, tt.I32},
		{"i32 + char", tt.I32, tt.Char, tt.I32},
		{"char + char", tt.Char, tt.Char, tt.Char},
		{"nil operand", nil, tt.I32, nil},
	}
	for _, c := range cases {
		if got := operandType(c.l, c.r); got != c.want {
			t.Errorf("operandType(%v, %v) [%s] = %v, want %v", c.l, c.r, c.name, got, c.want)
		}
	}
}

// TestMixedWidthArithmeticRecordsOperandType is the checker-level regression: the
// binary expression must carry the common operand type, and that must be the
// expression's own type too (so the enclosing let/store agrees with the emitted
// instruction).
func TestMixedWidthArithmeticRecordsOperandType(t *testing.T) {
	cases := []struct {
		name string
		let  string
		src  string
		want TypeKind
	}{
		{
			"int literal promoted to the i64 sibling",
			"c",
			"fn f() -> i64 {\n    let a = 1\n    let b: i64 = 2\n    let c = a + b\n    return c\n}\n",
			TypeI64,
		},
		{
			"i64 promoted over the narrower left operand",
			"c",
			"fn f() -> i64 {\n    let a: i64 = 3\n    let b = 2\n    let c = a + b\n    return c\n}\n",
			TypeI64,
		},
		{
			"literal on the left of an i64",
			"c",
			"fn f() -> i64 {\n    let big: i64 = 9000000000\n    let c = 1 + big\n    return c\n}\n",
			TypeI64,
		},
		{
			"usize minus an i32 variable keeps the left type",
			"d",
			"fn f(n: usize) -> usize {\n    let i: i32 = 2\n    let d = n - 1 - i\n    return d\n}\n",
			TypeUSize,
		},
	}
	for _, c := range cases {
		prog, bag := analyze(t, c.src)
		requireNoErrors(t, bag)
		init := letInitOf(t, prog, "f", c.let)
		be, ok := init.(*BinaryExpr)
		if !ok {
			t.Fatalf("%s: initialiser is %T, want *BinaryExpr", c.name, init)
		}
		if be.OperandTy == nil || be.OperandTy.Kind != c.want {
			t.Errorf("%s: OperandTy = %v, want %v", c.name, be.OperandTy, c.want)
		}
		if init.Type() == nil || init.Type().Kind != c.want {
			t.Errorf("%s: expression type = %v, want %v", c.name, init.Type(), c.want)
		}
	}
}

// TestMixedWidthComparisonRecordsOperandType covers comparisons, which used to
// truncate the wider side: `small: i32 < big: i64` compared the low 32 bits of
// big, so a correct program could take the wrong branch.
func TestMixedWidthComparisonRecordsOperandType(t *testing.T) {
	src := "fn f(small: i32, big: i64) -> bool {\n    return small < big\n}\n"
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	for _, fn := range prog.Modules[0].Functions {
		if fn.Name != "f" || fn.Body == nil {
			continue
		}
		for _, st := range fn.Body.Stmts {
			rs, ok := st.(*ReturnStmt)
			if !ok {
				continue
			}
			be, ok := rs.Value.(*BinaryExpr)
			if !ok {
				t.Fatalf("return value is %T, want *BinaryExpr", rs.Value)
			}
			if be.OperandTy == nil || be.OperandTy.Kind != TypeI64 {
				t.Fatalf("comparison OperandTy = %v, want i64", be.OperandTy)
			}
			if be.Ty == nil || be.Ty.Kind != TypeBool {
				t.Fatalf("comparison type = %v, want bool", be.Ty)
			}
			return
		}
	}
	t.Fatal("return statement not found")
}

// TestMixedFloatArithmeticPromotes covers the float half of the rule: f32 + f64
// computes in f64, and the f32 side is widened by the emitter.
func TestMixedFloatArithmeticPromotes(t *testing.T) {
	src := "fn f() -> f64 {\n    let x: f32 = 1.5f32\n    let y: f64 = 2.5\n    let z = x + y\n    return z\n}\n"
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	init := letInitOf(t, prog, "f", "z")
	be, ok := init.(*BinaryExpr)
	if !ok {
		t.Fatalf("initialiser is %T, want *BinaryExpr", init)
	}
	if be.OperandTy == nil || be.OperandTy.Kind != TypeF64 {
		t.Fatalf("OperandTy = %v, want f64", be.OperandTy)
	}
}

// TestNoCommonOperandTypeIsDiagnosed covers the pairs that are reported instead
// of being lowered: an integer with a string, and an integer with a float. Both
// used to type-check cleanly and fail in the backend ('integer constant must have
// integer type', 'use of undefined value', or an LLVM verification error).
func TestNoCommonOperandTypeIsDiagnosed(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			"int + &str",
			"fn f() -> i32 {\n    let n = 1\n    let s = \"x\"\n    return n + s\n}\n",
			"cannot apply '+' to i32 and &str: the operands have no common numeric type",
		},
		{
			"i32 * f64",
			"fn f() -> f64 {\n    let n: i32 = 2\n    return n * 1.5\n}\n",
			"cannot apply '*' to i32 and f64: the operands have no common numeric type",
		},
	}
	for _, c := range cases {
		_, bag := analyze(t, c.src)
		if !bag.HasErrors() {
			t.Errorf("%s: expected the diagnostic %q, got no errors", c.name, c.want)
			continue
		}
		found := false
		for _, d := range bag.Errors() {
			if strings.Contains(d.Message, c.want) {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: no diagnostic contains %q; got %v", c.name, c.want, bag.All())
		}
	}
}

// TestSameWidthSignMixIsNotDiagnosed is the control for the pair that shares an
// LLVM width: i32 + u32 needs no conversion and must keep type-checking, exactly
// as it did before the rule existed.
func TestSameWidthSignMixIsNotDiagnosed(t *testing.T) {
	src := "fn f(a: i32, b: u32) -> i32 {\n    return a + b\n}\n"
	_, bag := analyze(t, src)
	requireNoErrors(t, bag)
}
