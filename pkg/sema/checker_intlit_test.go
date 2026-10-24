package sema

import (
	"strings"
	"testing"
)

// Tests for integer literal typing and range checking.
//
// An unsuffixed integer literal used to be typed i32 unconditionally. The
// backend then emitted the raw constant text in an i32 position, where LLVM
// wraps it modulo 2^32, so `let big: i64 = 9000000000` stored and printed
// 410065408 (the low 32 bits of 0x218711A00). Literals that do not fit in i32
// are now typed i64, and a literal that cannot fit the fixed-width integer type
// of its position is reported instead of being truncated silently.

// firstLetInit returns the initialiser of the first `let` statement of the
// named function.
func firstLetInit(t *testing.T, prog *Program, fn string) Expr {
	t.Helper()
	for _, f := range prog.Modules[0].Functions {
		if f.Name != fn || f.Body == nil {
			continue
		}
		for _, st := range f.Body.Stmts {
			if ls, ok := st.(*LetStmt); ok {
				return ls.Init
			}
		}
	}
	t.Fatalf("function %s with a let statement not found", fn)
	return nil
}

// TestLargeIntLiteralIsTypedI64 is the core regression: the literal must be
// typed i64 (so the backend never puts it in an i32 slot) and it must still
// carry its full value.
func TestLargeIntLiteralIsTypedI64(t *testing.T) {
	src := `fn f() -> i64 {
    let big: i64 = 9000000000
    return big
}
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	init := firstLetInit(t, prog, "f")
	if init == nil || init.Type() == nil {
		t.Fatalf("no initialiser type: %v", init)
	}
	if init.Type().Kind != TypeI64 {
		t.Fatalf("literal type = %s, want i64", init.Type())
	}
	lit, ok := init.(*IntLit)
	if !ok {
		t.Fatalf("expected an *IntLit initialiser, got %T", init)
	}
	if lit.Val != 9000000000 {
		t.Fatalf("literal value = %d, want 9000000000", lit.Val)
	}
}

// TestSmallIntLiteralStaysI32 is the control: the default type of an ordinary
// literal is unchanged.
func TestSmallIntLiteralStaysI32(t *testing.T) {
	src := `fn f() -> i32 {
    let n: i32 = 41
    return n
}
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	init := firstLetInit(t, prog, "f")
	if init == nil || init.Type() == nil || init.Type().Kind != TypeI32 {
		t.Fatalf("literal type = %v, want i32", init.Type())
	}
}

// TestIntLiteralDoesNotFitDeclaredType checks the diagnostic for a literal
// whose value cannot be represented by the annotated type, and that the
// generic assignability error does not repeat it.
func TestIntLiteralDoesNotFitDeclaredType(t *testing.T) {
	src := `fn f() -> i32 {
    let x: i32 = 9000000000
    return x
}
`
	_, bag := analyze(t, src)
	errs := bag.Errors()
	if len(errs) != 1 {
		t.Fatalf("expected exactly one error, got %d: %v", len(errs), bag.All())
	}
	if want := "integer literal 9000000000 does not fit in i32"; !strings.Contains(errs[0].Message, want) {
		t.Fatalf("error = %q, want it to contain %q", errs[0].Message, want)
	}
}

// TestIntLiteralDoesNotFitUnsignedType covers a narrow unsigned target, which
// has to account for the value being non-negative and bounded by 2^8.
func TestIntLiteralDoesNotFitUnsignedType(t *testing.T) {
	src := `fn f() -> u8 {
    let x: u8 = 300u8
    return x
}
`
	_, bag := analyze(t, src)
	if len(bag.Errors()) != 1 {
		t.Fatalf("expected exactly one error, got: %v", bag.All())
	}
	if !strings.Contains(bag.Errors()[0].Message, "integer literal 300 does not fit in u8") {
		t.Fatalf("error = %q", bag.Errors()[0].Message)
	}
}

// TestIntLiteralDoesNotFitArgument covers the call-argument position, which
// reaches the check through tryCoerce rather than the let-statement path.
func TestIntLiteralDoesNotFitArgument(t *testing.T) {
	src := `fn take(n: i32) -> i32 { return n }

fn f() -> i32 {
    return take(9000000000)
}
`
	_, bag := analyze(t, src)
	if len(bag.Errors()) != 1 {
		t.Fatalf("expected exactly one error, got: %v", bag.All())
	}
	if !strings.Contains(bag.Errors()[0].Message, "integer literal 9000000000 does not fit in i32") {
		t.Fatalf("error = %q", bag.Errors()[0].Message)
	}
}

// TestIntLitFitsIn pins the representable range of every integer width.
func TestIntLitFitsIn(t *testing.T) {
	tt := NewTypeTable()
	cases := []struct {
		val  int64
		ty   *Type
		want bool
	}{
		{0, tt.I32, true},
		{2147483647, tt.I32, true},
		{2147483648, tt.I32, false},
		{-2147483648, tt.I32, true},
		{-2147483649, tt.I32, false},
		{9000000000, tt.I32, false},
		{9000000000, tt.I64, true},
		{9223372036854775807, tt.I64, true},
		{255, tt.U8, true},
		{256, tt.U8, false},
		{-1, tt.U8, false},
		{65535, tt.U16, true},
		{65536, tt.U16, false},
		{9223372036854775807, tt.U64, true},
		{9000000000, tt.ISize, true},
		{9000000000, tt.F64, true}, // non-integer targets are unconstrained
		{9000000000, nil, true},
	}
	for _, c := range cases {
		if got := intLitFitsIn(c.val, c.ty); got != c.want {
			t.Errorf("intLitFitsIn(%d, %v) = %v, want %v", c.val, c.ty, got, c.want)
		}
	}
}

// TestIntSuffixPrefixedLiterals: the letters a-f are digits in a hex literal,
// so `0xFF` has no type suffix. The old backward scan read the trailing `F`s of
// `0x7FFFFFFFFFFFFFFF` as a suffix, which fell through suffixType's default and
// left the literal typed i32 - truncating it to -1 at run time.
func TestIntSuffixPrefixedLiterals(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"0xFF", ""},
		{"0xDEADBEEF", ""},
		{"0x7FFFFFFFFFFFFFFF", ""},
		{"0x100000000", ""},
		{"0o777", ""},
		{"0b1010", ""},
		{"0xFFu8", "u8"},
		{"0b1010u16", "u16"},
		{"0o17u8", "u8"},
		{"0x7FFFFFFFFFFFFFFFi64", "i64"},
		{"42usize", "usize"},
		{"1_000", ""},
		// Digit-ending suffixes are now recognised in every base: the scan is
		// forward and base-aware, exactly like the parser's splitIntDigits.
		{"42u8", "u8"},
		{"42i32", "i32"},
		{"42u64", "u64"},
	}
	for _, c := range cases {
		if got := intSuffix(c.input); got != c.want {
			t.Errorf("intSuffix(%q) = %q, want %q", c.input, got, c.want)
		}
	}
}

func TestIntLitOfLooksThroughSign(t *testing.T) {
	pos := &IntLit{Val: 9000000000, Ty: NewTypeTable().I64}
	if v, ok := intLitOf(pos); !ok || v != 9000000000 {
		t.Fatalf("intLitOf(+9000000000) = %d, %v", v, ok)
	}
	neg := &UnaryExpr{Op: "-", X: pos, Ty: NewTypeTable().I64}
	if v, ok := intLitOf(neg); !ok || v != -9000000000 {
		t.Fatalf("intLitOf(-9000000000) = %d, %v", v, ok)
	}
	if _, ok := intLitOf(&UnitLit{}); ok {
		t.Fatal("intLitOf(unit) reported a literal")
	}
}
