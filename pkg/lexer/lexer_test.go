package lexer

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
	"github.com/kova/kova-compiler/pkg/source"
)

// lex is the shared test helper: it builds a fresh Lexer over the supplied
// source text and returns the resulting token stream (including the trailing
// EOF token). Errors emitted into the diagnostics bag are returned alongside.
func lex(t *testing.T, src string) ([]Token, *diagnostics.Bag) {
	t.Helper()
	bag := diagnostics.NewBag()
	sf := source.New("<test>", src)
	return New(sf, bag).Lex(), bag
}

// kinds converts a token slice into a slice of TokenKind values, dropping the
// trailing EOF token. Useful for asserting on the structural shape of the
// token stream without worrying about literal values.
func kinds(toks []Token) []TokenKind {
	// Drop trailing EOF so test output is focused on the meaningful tokens.
	out := make([]TokenKind, 0, len(toks))
	for _, tk := range toks {
		if tk.Kind == TokenEOF {
			continue
		}
		out = append(out, tk.Kind)
	}
	return out
}

// values extracts the Value field of every non-EOF token, in order.
func values(toks []Token) []string {
	out := make([]string, 0, len(toks))
	for _, tk := range toks {
		if tk.Kind == TokenEOF {
			continue
		}
		out = append(out, tk.Value)
	}
	return out
}

// TestLexer_IdentifiersAndKeywords verifies that the lexer distinguishes
// ordinary identifiers from language keywords like `fn`, `let`, and `struct`.
func TestLexer_IdentifiersAndKeywords(t *testing.T) {
	toks, bag := lex(t, "fn let struct foo bar _baz")
	if bag.HasErrors() {
		t.Fatalf("unexpected lexer errors: %v", bag.All())
	}
	wantKinds := []TokenKind{KwFn, KwLet, KwStruct, TokenIdent, TokenIdent, TokenIdent}
	if got := kinds(toks); !equalKinds(got, wantKinds) {
		t.Fatalf("kinds = %v, want %v", got, wantKinds)
	}
	wantVals := []string{"fn", "let", "struct", "foo", "bar", "_baz"}
	if got := values(toks); !equalStrings(got, wantVals) {
		t.Fatalf("values = %v, want %v", got, wantVals)
	}
}

// TestLexer_IntegerLiterals checks decimal, hex, octal, and binary integer
// literals, all of which the lexer emits as TokenIntLit with the raw lexeme
// preserved in Value.
func TestLexer_IntegerLiterals(t *testing.T) {
	toks, bag := lex(t, "42 0x7F 0o17 0b101 1_000")
	if bag.HasErrors() {
		t.Fatalf("unexpected lexer errors: %v", bag.All())
	}
	want := []string{"42", "0x7F", "0o17", "0b101", "1_000"}
	if got := values(toks); !equalStrings(got, want) {
		t.Fatalf("integer values = %v, want %v", got, want)
	}
	for _, tk := range toks {
		if tk.Kind == TokenEOF {
			continue
		}
		if tk.Kind != TokenIntLit {
			t.Fatalf("expected INT for %q, got %s", tk.Value, tk.Kind)
		}
	}
}

// TestLexer_FloatLiterals verifies plain decimal floats and floats with
// exponent parts. Both surface as TokenFloatLit.
func TestLexer_FloatLiterals(t *testing.T) {
	toks, bag := lex(t, "1.0 1.5e-3 3.14E+10 0.5")
	if bag.HasErrors() {
		t.Fatalf("unexpected lexer errors: %v", bag.All())
	}
	want := []string{"1.0", "1.5e-3", "3.14E+10", "0.5"}
	if got := values(toks); !equalStrings(got, want) {
		t.Fatalf("float values = %v, want %v", got, want)
	}
	for _, tk := range toks {
		if tk.Kind == TokenEOF {
			continue
		}
		if tk.Kind != TokenFloatLit {
			t.Fatalf("expected FLOAT for %q, got %s", tk.Value, tk.Kind)
		}
	}
}

// TestLexer_StringLiteralWithEscapes verifies that ordinary string literals
// process escape sequences and store the *decoded* value in Value.
func TestLexer_StringLiteralWithEscapes(t *testing.T) {
	toks, bag := lex(t, `"hello\nworld\t\"quoted\""`)
	if bag.HasErrors() {
		t.Fatalf("unexpected lexer errors: %v", bag.All())
	}
	if len(toks) != 2 { // STRING + EOF
		t.Fatalf("expected 1 token, got %d", len(toks))
	}
	tk := toks[0]
	if tk.Kind != TokenStringLit {
		t.Fatalf("expected STRING, got %s", tk.Kind)
	}
	// Escapes are decoded: \n -> newline, \t -> tab, \" -> double quote.
	want := "hello\nworld\t\"quoted\""
	if tk.Value != want {
		t.Fatalf("string value = %q, want %q", tk.Value, want)
	}
}

// TestLexer_RawString verifies that r"..." raw string literals do NOT process
// backslash escapes — the content is preserved verbatim.
func TestLexer_RawString(t *testing.T) {
	toks, bag := lex(t, `r"raw\nstring\t"`)
	if bag.HasErrors() {
		t.Fatalf("unexpected lexer errors: %v", bag.All())
	}
	if len(toks) != 2 {
		t.Fatalf("expected 1 token, got %d", len(toks))
	}
	tk := toks[0]
	if tk.Kind != TokenRawString {
		t.Fatalf("expected RAWSTRING, got %s", tk.Kind)
	}
	// Backslashes are preserved literally in raw strings.
	want := `raw\nstring\t`
	if tk.Value != want {
		t.Fatalf("raw string value = %q, want %q", tk.Value, want)
	}
}

// TestLexer_InterpolatedString verifies that f"..." is recognized as a single
// TokenInterpLit token. The parser is responsible for splitting the literal
// into text and expression parts; the lexer just emits the whole f-string.
func TestLexer_InterpolatedString(t *testing.T) {
	toks, bag := lex(t, `f"Hello {name}!"`)
	if bag.HasErrors() {
		t.Fatalf("unexpected lexer errors: %v", bag.All())
	}
	if len(toks) != 2 {
		t.Fatalf("expected 1 token, got %d", len(toks))
	}
	tk := toks[0]
	if tk.Kind != TokenInterpLit {
		t.Fatalf("expected FSTRING, got %s", tk.Kind)
	}
	want := "Hello {name}!"
	if tk.Value != want {
		t.Fatalf("interp string value = %q, want %q", tk.Value, want)
	}
}

// TestLexer_Operators verifies the full set of multi-character and
// single-character operators required by the language grammar.
func TestLexer_Operators(t *testing.T) {
	src := "-> => == != <= >= << >> :: ..= +="
	toks, bag := lex(t, src)
	if bag.HasErrors() {
		t.Fatalf("unexpected lexer errors: %v", bag.All())
	}
	want := []TokenKind{
		OpArrow, OpFatArrow, OpEqEq, OpNotEq, OpLE, OpGE,
		OpShl, OpShr, OpDoubleColon, OpDotDotEq, OpPlusEq,
	}
	if got := kinds(toks); !equalKinds(got, want) {
		t.Fatalf("operator kinds = %v, want %v", got, want)
	}
}

// TestLexer_Comments verifies that line comments (`//`) and block comments
// (`/* ... */`) are skipped entirely and produce no tokens. The lexer should
// also handle nested block comments.
func TestLexer_Comments(t *testing.T) {
	src := `// line comment
/* block comment */
let x = 1; /* nested /* comment */ still */
// trailing`
	toks, bag := lex(t, src)
	if bag.HasErrors() {
		t.Fatalf("unexpected lexer errors: %v", bag.All())
	}
	// Expected: let x = 1 ;
	want := []TokenKind{KwLet, TokenIdent, OpAssign, TokenIntLit, OpSemi}
	if got := kinds(toks); !equalKinds(got, want) {
		t.Fatalf("kinds = %v, want %v", got, want)
	}
}

// TestLexer_Attributes verifies that @Name attributes are lexed as a single
// OpAt token whose Value carries the full "@Name" text.
func TestLexer_Attributes(t *testing.T) {
	toks, bag := lex(t, "@attribute @Foo")
	if bag.HasErrors() {
		t.Fatalf("unexpected lexer errors: %v", bag.All())
	}
	if len(toks) != 3 { // 2 attributes + EOF
		t.Fatalf("expected 2 attribute tokens, got %d", len(toks))
	}
	for i, want := range []string{"@attribute", "@Foo"} {
		if toks[i].Kind != OpAt {
			t.Fatalf("token %d kind = %s, want OpAt", i, toks[i].Kind)
		}
		if toks[i].Value != want {
			t.Fatalf("token %d value = %q, want %q", i, toks[i].Value, want)
		}
	}
}

// TestLexer_Punctuation verifies that single-character delimiters (parens,
// braces, brackets, semicolons, commas, dots, colons) are emitted correctly.
func TestLexer_Punctuation(t *testing.T) {
	toks, bag := lex(t, "(){}[];,.:?")
	if bag.HasErrors() {
		t.Fatalf("unexpected lexer errors: %v", bag.All())
	}
	want := []TokenKind{
		OpLParen, OpRParen,
		OpLBrace, OpRBrace,
		OpLBracket, OpRBracket,
		OpSemi, OpComma, OpDot, OpColon, OpQuestion,
	}
	if got := kinds(toks); !equalKinds(got, want) {
		t.Fatalf("punctuation kinds = %v, want %v", got, want)
	}
}

// TestLexer_UnterminatedString verifies that an unterminated string literal
// reports a lexer error and recovers gracefully.
func TestLexer_UnterminatedString(t *testing.T) {
	_, bag := lex(t, `"unterminated`)
	if !bag.HasErrors() {
		t.Fatalf("expected lexer error for unterminated string, got none")
	}
	found := false
	for _, d := range bag.All() {
		if strings.Contains(d.Message, "unterminated string") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected an 'unterminated string' error message, got: %v", bag.All())
	}
}

// equalKinds reports whether two token-kind slices are equal element-by-element.
func equalKinds(a, b []TokenKind) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// equalStrings reports whether two string slices are equal element-by-element.
func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestLexer_IntegerSuffixes: a literal's type suffix is part of the integer
// token in every base, so the checker can see the requested type. The
// base-prefixed branches used to skip the suffix loop, which made `0xFFu8`
// lex as `0xFF` followed by the identifier `u8` (the checker then reported the
// nonsensical "undefined name u8").
func TestLexer_IntegerSuffixes(t *testing.T) {
	toks, bag := lex(t, "42u64 42u8 0xFFu8 0b1010u16 0o17u8 0x7FFFFFFFFFFFFFFF 42usize")
	if bag.HasErrors() {
		t.Fatalf("unexpected lexer errors: %v", bag.All())
	}
	want := []string{
		"42u64", "42u8", "0xFFu8", "0b1010u16", "0o17u8",
		"0x7FFFFFFFFFFFFFFF", "42usize",
	}
	if got := values(toks); !equalStrings(got, want) {
		t.Fatalf("integer values = %v, want %v", got, want)
	}
	for _, tk := range toks {
		if tk.Kind == TokenEOF {
			continue
		}
		if tk.Kind != TokenIntLit {
			t.Fatalf("expected INT for %q, got %s", tk.Value, tk.Kind)
		}
	}
}
