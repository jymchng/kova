package parser

import (
	"testing"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
	"github.com/kova/kova-compiler/pkg/source"
)

// Tests for the magnitude of an integer literal.
//
// parseIntRaw converted a literal's magnitude with strconv.ParseInt(..., 64),
// so every literal above i64::MAX was rejected at parse time:
//
//	integer literal 9223372036854775808u64 is out of range for i64
//
// The suffix was irrelevant (the identical diagnostic appeared without it and
// under an `i64` annotation), which shows the int64 conversion, not the suffix
// scan, was the limit - and it made u64's own upper half unwritable, since
// u64::MAX is 18446744073709551615. The magnitude is now parsed as a uint64 and
// carried in ast.IntLit.UVal (with Big marking the values int64 cannot hold),
// so sema can range-check it against the type the position declares.

// TestParseIntRawAcceptsTheWholeU64Domain is the core regression: a magnitude
// above i64::MAX is parsed rather than rejected.
func TestParseIntRawAcceptsTheWholeU64Domain(t *testing.T) {
	cases := []struct {
		in     string
		want   uint64
		suffix string
	}{
		{"9223372036854775807", 9223372036854775807, ""},   // i64::MAX
		{"9223372036854775808", 9223372036854775808, ""},   // i64::MAX + 1
		{"18446744073709551615", 18446744073709551615, ""}, // u64::MAX
		{"9223372036854775808u64", 9223372036854775808, "u64"},
		{"18446744073709551615u64", 18446744073709551615, "u64"},
		{"18446744073709551615usize", 18446744073709551615, "usize"},
		{"0xFFFFFFFFFFFFFFFF", 18446744073709551615, ""},
		{"0xFFFFFFFFFFFFFFFFu64", 18446744073709551615, "u64"},
		{"18_446_744_073_709_551_615", 18446744073709551615, ""},
		{"0b1111111111111111111111111111111111111111111111111111111111111111", 18446744073709551615, ""},
	}
	for _, tc := range cases {
		got, suffix, err := parseIntRaw(tc.in)
		if err != nil {
			t.Errorf("parseIntRaw(%q) returned error: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("parseIntRaw(%q) = %d, want %d", tc.in, got, tc.want)
		}
		if suffix != tc.suffix {
			t.Errorf("parseIntRaw(%q) suffix = %q, want %q", tc.in, suffix, tc.suffix)
		}
	}
}

// TestParseIntRawRejectsBeyondU64 pins the other half of the rule: a magnitude
// no Kova integer type can hold is still an error, and the caller reports it
// against u64 (the widest type) instead of i64.
func TestParseIntRawRejectsBeyondU64(t *testing.T) {
	for _, in := range []string{"18446744073709551616", "18446744073709551616u64", "99999999999999999999"} {
		if _, _, err := parseIntRaw(in); err == nil {
			t.Errorf("parseIntRaw(%q) accepted a magnitude beyond u64", in)
		}
	}
}

// literalIntLit parses `fn main() { let x = <raw> }` and returns the literal.
func literalIntLit(t *testing.T, raw string) *ast.IntLit {
	t.Helper()
	bag := diagnostics.NewBag()
	sf := source.New("<lit>", "fn main() {\n    let x = "+raw+"\n}\n")
	p := New(sf, bag)
	f := p.ParseFile()
	if bag.HasErrors() {
		t.Fatalf("parsing %q produced diagnostics: %v", raw, bag.All())
	}
	for _, it := range f.Items {
		fn, ok := it.(*ast.FnDecl)
		if !ok || fn.Name != "main" {
			continue
		}
		for _, st := range fn.Body.Stmts {
			let, ok := st.(*ast.LetStmt)
			if !ok {
				continue
			}
			if lit, ok := let.Init.(*ast.IntLit); ok {
				return lit
			}
		}
	}
	t.Fatalf("no integer literal found in %q", raw)
	return nil
}

// TestParsedLiteralCarriesTheExactMagnitude pins that the parsed AST keeps the
// full magnitude in UVal and flags the values Value cannot hold, so a consumer
// that needs the exact value has one and a consumer reading Value is not fooled
// into thinking it is exact.
func TestParsedLiteralCarriesTheExactMagnitude(t *testing.T) {
	cases := []struct {
		raw     string
		wantMag uint64
		wantBig bool
	}{
		{"42", 42, false},
		{"9223372036854775807", 9223372036854775807, false},
		{"9223372036854775808", 9223372036854775808, true},
		{"18446744073709551615u64", 18446744073709551615, true},
	}
	for _, tc := range cases {
		lit := literalIntLit(t, tc.raw)
		if lit.Mag() != tc.wantMag {
			t.Errorf("%s: Mag() = %d, want %d", tc.raw, lit.Mag(), tc.wantMag)
		}
		if lit.Big != tc.wantBig {
			t.Errorf("%s: Big = %v, want %v", tc.raw, lit.Big, tc.wantBig)
		}
		if !tc.wantBig && lit.Value != int64(tc.wantMag) {
			t.Errorf("%s: Value = %d, want %d", tc.raw, lit.Value, tc.wantMag)
		}
		if lit.UVal != tc.wantMag {
			t.Errorf("%s: UVal = %d, want %d", tc.raw, lit.UVal, tc.wantMag)
		}
	}
}

// TestLiteralBeyondU64StillReported is the guard rail for the diagnostic: the
// rejected literal must be reported (rc != 0) and the message must name u64,
// the widest integer type, since that is the type whose range is exceeded.
func TestLiteralBeyondU64StillReported(t *testing.T) {
	bag := diagnostics.NewBag()
	sf := source.New("<lit>", "fn main() {\n    let x = 18446744073709551616\n}\n")
	p := New(sf, bag)
	p.ParseFile()
	if !bag.HasErrors() {
		t.Fatal("a magnitude beyond u64 was accepted")
	}
	found := false
	for _, d := range bag.Errors() {
		if d.Message == "integer literal 18446744073709551616 is out of range for u64" {
			found = true
		}
	}
	if !found {
		t.Errorf("expected the 'out of range for u64' diagnostic, got: %v", bag.All())
	}
}
