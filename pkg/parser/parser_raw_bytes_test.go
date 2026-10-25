package parser

import (
	"bytes"
	"testing"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
	"github.com/kova/kova-compiler/pkg/source"
)

// Parser side of the raw and byte string literals (PRD p3-06 section 14:
// "parser tests for delimiter handling").
//
// The lexer has already settled the two things the parser must not re-decide:
// which spelling was used and what bytes it denotes. The parser's job is to turn
// a byte-string token into a *ast.ByteStringLit carrying those bytes and a span
// covering the whole literal, and to leave the text forms as *ast.StringLit. The
// lexer's delimiter handling is pinned by pkg/lexer/lexer_raw_bytes_test.go; what
// is pinned here is the node, because a byte string that reached sema as a
// StringLit (or with its length changed by a decode) would type-check as text.

// parsePrimarySrc parses one primary expression from src and returns it.
func parsePrimarySrc(t *testing.T, src string) (ast.Expr, *diagnostics.Bag) {
	t.Helper()
	bag := diagnostics.NewBag()
	p := New(source.New("<test>", src), bag)
	return p.parsePrimary(), bag
}

// TestParseByteStringLiteral pins the node for both byte spellings: the bytes
// are verbatim - `b"\xFF"` is one 0xFF byte, not a UTF-8 re-encoding - and the
// span covers the whole literal from its leading `b`.
func TestParseByteStringLiteral(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want []byte
	}{
		{"processed escapes", `b"GET /"`, []byte("GET /")},
		{"an arbitrary byte", `b"\xFF"`, []byte{0xFF}},
		{"two arbitrary bytes", `b"\xFF\x00"`, []byte{0xFF, 0x00}},
		{"empty", `b""`, []byte{}},
		{"raw keeps the escape text", `br"\x41"`, []byte(`\x41`)},
		{"raw hash form", `br#"a"b"#`, []byte(`a"b`)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e, bag := parsePrimarySrc(t, tc.src)
			if bag.HasErrors() {
				t.Fatalf("unexpected parse errors: %v", bag.All())
			}
			lit, ok := e.(*ast.ByteStringLit)
			if !ok {
				t.Fatalf("node = %T, want *ast.ByteStringLit", e)
			}
			if !bytes.Equal(lit.Bytes, tc.want) {
				t.Fatalf("bytes = % x, want % x", lit.Bytes, tc.want)
			}
			if got := lit.S.End.Offset - lit.S.Start.Offset; got != len(tc.src) {
				t.Fatalf("span covers %d bytes, want %d (the whole literal)", got, len(tc.src))
			}
		})
	}
}

// TestParseRawStringStaysATextLiteral is the control: the raw *text* form is a
// StringLit whose value is the source between the delimiters, so the byte-string
// branch cannot be reached by a spelling that does not say `b`.
func TestParseRawStringStaysATextLiteral(t *testing.T) {
	e, bag := parsePrimarySrc(t, `r#"a"b"#`)
	if bag.HasErrors() {
		t.Fatalf("unexpected parse errors: %v", bag.All())
	}
	lit, ok := e.(*ast.StringLit)
	if !ok {
		t.Fatalf("node = %T, want *ast.StringLit", e)
	}
	if lit.Value != `a"b` {
		t.Fatalf("value = %q, want %q", lit.Value, `a"b`)
	}
}
