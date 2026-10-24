package sema

import (
        "testing"
)

func TestParseIntRawDecimal(t *testing.T) {
        cases := []struct {
                input string
                want  int64
        }{
                {"0", 0},
                {"42", 42},
                {"100", 100},
                {"999", 999},
                {"1_000_000", 1000000},
        }
        for _, c := range cases {
                v, _, err := parseIntRaw(c.input)
                if err != nil {
                        t.Errorf("parseIntRaw(%q) returned error: %v", c.input, err)
                }
                if v != c.want {
                        t.Errorf("parseIntRaw(%q) = %d, want %d", c.input, v, c.want)
                }
        }
}

func TestParseIntRawHex(t *testing.T) {
        cases := []struct {
                input string
                want  int64
        }{
                {"0xFF", 255},
                {"0x1A", 26},
                {"0xDEADBEEF", 0xDEADBEEF},
        }
        for _, c := range cases {
                v, _, err := parseIntRaw(c.input)
                if err != nil {
                        t.Errorf("parseIntRaw(%q) returned error: %v", c.input, err)
                }
                if v != c.want {
                        t.Errorf("parseIntRaw(%q) = %d, want %d", c.input, v, c.want)
                }
        }
}

func TestParseIntRawBinary(t *testing.T) {
        cases := []struct {
                input string
                want  int64
        }{
                {"0b1010", 10},
                {"0b11110000", 240},
        }
        for _, c := range cases {
                v, _, err := parseIntRaw(c.input)
                if err != nil {
                        t.Errorf("parseIntRaw(%q) returned error: %v", c.input, err)
                }
                if v != c.want {
                        t.Errorf("parseIntRaw(%q) = %d, want %d", c.input, v, c.want)
                }
        }
}

func TestParseIntRawOctal(t *testing.T) {
        cases := []struct {
                input string
                want  int64
        }{
                {"0o17", 15},
                {"0o777", 511},
        }
        for _, c := range cases {
                v, _, err := parseIntRaw(c.input)
                if err != nil {
                        t.Errorf("parseIntRaw(%q) returned error: %v", c.input, err)
                }
                if v != c.want {
                        t.Errorf("parseIntRaw(%q) = %d, want %d", c.input, v, c.want)
                }
        }
}

func TestParseIntRawWithSuffix(t *testing.T) {
        // parseIntRaw should parse the numeric part and return the suffix
        v, _, err := parseIntRaw("42i32")
        if err != nil {
                t.Errorf("parseIntRaw(\"42i32\") returned error: %v", err)
        }
        if v != 42 {
                t.Errorf("parseIntRaw(\"42i32\") = %d, want 42", v)
        }
}

func TestIntSuffix(t *testing.T) {
        // The scan is forward and base-aware: the suffix starts at the first
        // character that is not a digit of the literal's base. That means a
        // suffix ending in a digit (`u8`, `i32`, `u64`) is detected exactly
        // like a letter-ending one (`usize`, `isize`). The old backward scan
        // returned "" as soon as it met a digit, so `let x: u64 = 42u64` was
        // rejected with "cannot assign i32 to u64" and `let x = 42u64` was
        // typed i32.
        cases := []struct {
                input string
                want  string
        }{
                {"42", ""},
                {"0", ""},
                {"1_000", ""},
                {"1_000_000", ""},
                // Suffixes ending in digits — detected.
                {"42i8", "i8"},
                {"42i16", "i16"},
                {"42i32", "i32"},
                {"42i64", "i64"},
                {"42u8", "u8"},
                {"42u16", "u16"},
                {"42u32", "u32"},
                {"42u64", "u64"},
                {"3u8", "u8"},
                {"200i64", "i64"},
                {"42_000u64", "u64"},
                // Suffixes ending in letters — still detected.
                {"42usize", "usize"},
                {"42isize", "isize"},
        }
        for _, c := range cases {
                got := intSuffix(c.input)
                if got != c.want {
                        t.Errorf("intSuffix(%q) = %q, want %q", c.input, got, c.want)
                }
        }
}

func TestFloatSuffix(t *testing.T) {
        // floatSuffix scans backward, CONTINUING past digits, dots, and
        // exponent chars. When it hits a letter, it finds the start of the
        // suffix and returns it. This correctly detects "f32" and "f64".
        cases := []struct {
                input string
                want  string
        }{
                {"3.14", ""},
                {"1_000.5", ""},
                {"3.14f32", "f32"},
                {"3.14f64", "f64"},
                {"1.5e3", ""},
        }
        for _, c := range cases {
                got := floatSuffix(c.input)
                if got != c.want {
                        t.Errorf("floatSuffix(%q) = %q, want %q", c.input, got, c.want)
                }
        }
}

func TestSuffixType(t *testing.T) {
        prog := &Program{Types: NewTypeTable(), Symbols: NewSymbolTable()}
        c := newChecker(prog)
        cases := []struct {
                suffix string
                want   TypeKind
        }{
                {"i8", TypeI8},
                {"i16", TypeI16},
                {"i32", TypeI32},
                {"i64", TypeI64},
                {"isize", TypeISize},
                {"u8", TypeU8},
                {"u16", TypeU16},
                {"u32", TypeU32},
                {"u64", TypeU64},
                {"usize", TypeUSize},
                {"f32", TypeF32},
                {"f64", TypeF64},
        }
        for _, c2 := range cases {
                ty := c.suffixType(c2.suffix, prog.Types.I32)
                if ty == nil {
                        t.Errorf("suffixType(%q) returned nil", c2.suffix)
                        continue
                }
                if ty.Kind != c2.want {
                        t.Errorf("suffixType(%q).Kind = %v, want %v", c2.suffix, ty.Kind, c2.want)
                }
        }
}

func TestSubstType(t *testing.T) {
        prog := &Program{Types: NewTypeTable(), Symbols: NewSymbolTable()}
        c := newChecker(prog)
        i32 := prog.Types.I32
        // Empty env — returns the same type
        ty := c.substType(i32, map[string]*Type{})
        if ty != i32 {
                t.Errorf("substType with empty env should return the same type")
        }
}

func TestCheckConst(t *testing.T) {
	// checkConst requires the AST declaration the initializer is lowered from
	// (a synthetic Const without one - a `comptime let` - has nothing to
	// lower), so a declaration-less Const is left untouched rather than
	// panicking. The behaviour of a real `const` is covered by
	// checker_const_test.go.
	prog := &Program{Types: NewTypeTable(), Symbols: NewSymbolTable(), Bag: nil}
	c := newChecker(prog)
	con := &Const{Name: "N"}
	c.checkConst(con)
	if con.Value != nil || con.Type != nil {
		t.Fatalf("a Const without a declaration must be left alone, got value=%v type=%v", con.Value, con.Type)
	}
	c.checkConst(nil)
}
