package lexer

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Tests for the raw and byte string forms added by PRD p3-06.
//
// The feature is entirely a lexer decision: `r"..."`, `r#"..."#`, `r##"..."##`
// and deeper are *raw* (no escape is processed and the closing delimiter must
// repeat the opening '#' count exactly), and `b"..."` / `br"..."` /
// `br#"..."#` denote bytes rather than text. Everything downstream - the parser
// node, the `[u8; N]` type and the `&[u8]` view - depends on the token kind and
// the token value being right here, so these tests assert the kind, the exact
// value (byte for byte) and the span of every form, plus the two diagnostics
// the forms can raise.
//
// They also pin the negative half of the prefix rule: `b`, `br` and `r` are
// ordinary identifiers, so `let b = 2.5` must not become a byte string. That is
// why each prefix test only commits when the *whole* prefix is present, and it
// is pinned by TestLexRawBytePrefixesDoNotStealIdentifiers.

// TestLexRawStringForms pins each raw spelling's kind and its value. A raw
// string's value is the source between the delimiters with nothing removed: a
// backslash is an ordinary character, so `r"a\d"` is three characters and not
// an "unknown escape" error, and a bare `"` is ordinary content in `r#"..."#`.
func TestLexRawStringForms(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{"empty", `r""`, ""},
		{"backslash is content", `r"a\d"`, `a\d`},
		{"escapes are not processed", `r"\n\t\\"`, `\n\t\\`},
		{"hash form allows a bare quote", `r#"a"b"#`, `a"b`},
		{"hash form is empty", `r#""#`, ""},
		{"two hashes allow a quote and a hash", `r##"a"#b"##`, `a"#b`},
		{"three hashes", `r###"a"##b"###`, `a"##b`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			toks, bag := lex(t, tc.src)
			if bag.HasErrors() {
				t.Fatalf("unexpected lexer errors: %v", bag.All())
			}
			if got := kinds(toks); !equalKinds(got, []TokenKind{TokenRawString}) {
				t.Fatalf("kinds = %v, want [TokenRawString]", got)
			}
			if got := values(toks); !equalStrings(got, []string{tc.want}) {
				t.Fatalf("value = %q, want %q", got[0], tc.want)
			}
		})
	}
}

// TestLexRawStringClosingDelimiterNeedsTheExactHashCount pins the rule that
// makes the delimiter count significant: in `r#"a"# "b"` the `"#` closes the
// first literal and the following `"b"` is a *separate*, ordinary string. Without
// this, a lexer that stopped at the first `"` would swallow the rest of the line
// and one that ignored the count could not tell `"#` from `"`.
func TestLexRawStringClosingDelimiterNeedsTheExactHashCount(t *testing.T) {
	toks, bag := lex(t, `r#"a"# "b"`)
	if bag.HasErrors() {
		t.Fatalf("unexpected lexer errors: %v", bag.All())
	}
	if got := kinds(toks); !equalKinds(got, []TokenKind{TokenRawString, TokenStringLit}) {
		t.Fatalf("kinds = %v, want [TokenRawString TokenStringLit]", got)
	}
	if got := values(toks); !equalStrings(got, []string{"a", "b"}) {
		t.Fatalf("values = %v, want [a b]", got)
	}
}

// TestLexRawStringKeepsNewlines pins the multi-line half of the feature: a raw
// string may span lines, so the `\n` that ends a normal string literal here is
// ordinary content. PRD p3-06 is explicit that only *indentation stripping* is a
// non-goal, not multi-line content itself.
func TestLexRawStringKeepsNewlines(t *testing.T) {
	toks, bag := lex(t, "r\"line one\nline two\"")
	if bag.HasErrors() {
		t.Fatalf("unexpected lexer errors: %v", bag.All())
	}
	if got := kinds(toks); !equalKinds(got, []TokenKind{TokenRawString}) {
		t.Fatalf("kinds = %v, want [TokenRawString]", got)
	}
	want := "line one\nline two"
	if got := values(toks); !equalStrings(got, []string{want}) {
		t.Fatalf("value = %q, want %q", got[0], want)
	}
}

// TestLexNormalStringStillRejectsNewline is the other side of the previous test:
// relaxing the newline guard for raw strings must not let a normal string run
// across lines. `"line one` is still E-LEX-011 at the quote.
//
// Only the first diagnostic is asserted: after the error the lexer resumes at
// the newline, so the text after it (`line two"`) is lexed again and the closing
// quote starts a second, also unterminated, literal. That recovery is the
// pre-existing behaviour for any unterminated string and is why this test does
// not demand a single diagnostic.
func TestLexNormalStringStillRejectsNewline(t *testing.T) {
	_, bag := lex(t, "\"line one\nline two\"")
	if !bag.HasErrors() {
		t.Fatal("expected an unterminated-string error for a newline inside \"...\"")
	}
	d := bag.All()[0]
	if d.Code != diagnostics.ELex011 {
		t.Fatalf("code = %s, want %s", d.Code, diagnostics.ELex011)
	}
	if !strings.Contains(d.Message, "unterminated string literal") {
		t.Fatalf("message = %q, want the unterminated-string wording", d.Message)
	}
}

// TestLexByteStringForms pins the byte spellings. `b"..."` processes escapes
// (so `\r\n` really are CR and LF) while `br"..."` and `br#"..."#` do not (so
// `\x00` is four bytes: backslash, 'x', '0', '0'). Both are bytes; the kind is
// what tells the parser to build a byte-string node rather than a text one.
func TestLexByteStringForms(t *testing.T) {
	cases := []struct {
		name string
		src  string
		kind TokenKind
		want string
	}{
		{"plain", `b"GET /"`, TokenByteString, "GET /"},
		{"empty", `b""`, TokenByteString, ""},
		{"escapes are processed", `b"a\tb\r\n"`, TokenByteString, "a\tb\r\n"},
		{"raw keeps the escape text", `br"a\tb"`, TokenRawByteString, `a\tb`},
		{"raw hash form", `br#"a"b"#`, TokenRawByteString, `a"b`},
		{"raw two hashes", `br##"a"#b"##`, TokenRawByteString, `a"#b`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			toks, bag := lex(t, tc.src)
			if bag.HasErrors() {
				t.Fatalf("unexpected lexer errors: %v", bag.All())
			}
			if got := kinds(toks); !equalKinds(got, []TokenKind{tc.kind}) {
				t.Fatalf("kinds = %v, want [%v]", got, tc.kind)
			}
			if got := values(toks); !equalStrings(got, []string{tc.want}) {
				t.Fatalf("value = %q, want %q", got[0], tc.want)
			}
		})
	}
}

// TestLexByteStringValueIsVerbatimBytes pins that a byte string carries bytes
// and not a decoded character: `b"\xFF"` is exactly one byte 0xFF. A lexer that
// ran the value through UTF-8 would produce two bytes (0xC3 0xBF) or a
// replacement character, and the array's length - which is the type's - would
// then be wrong as well.
func TestLexByteStringValueIsVerbatimBytes(t *testing.T) {
	toks, bag := lex(t, `b"\xFF\x00\x7F"`)
	if bag.HasErrors() {
		t.Fatalf("unexpected lexer errors: %v", bag.All())
	}
	tok := toks[0]
	if tok.Kind != TokenByteString {
		t.Fatalf("kind = %v, want TokenByteString", tok.Kind)
	}
	want := []byte{0xFF, 0x00, 0x7F}
	if len(tok.Value) != len(want) {
		t.Fatalf("value has %d bytes, want %d (% x)", len(tok.Value), len(want), want)
	}
	for i := range want {
		if tok.Value[i] != want[i] {
			t.Fatalf("byte %d = %#x, want %#x (value % x)", i, tok.Value[i], want[i], []byte(tok.Value))
		}
	}
}

// TestLexRawByteStringValueIsVerbatimBytes is the raw half of the previous test:
// nothing is processed, so `br"\xFF"` is four bytes and its elements are the
// characters '\\', 'x', 'F', 'F'.
func TestLexRawByteStringValueIsVerbatimBytes(t *testing.T) {
	toks, bag := lex(t, `br"\xFF"`)
	if bag.HasErrors() {
		t.Fatalf("unexpected lexer errors: %v", bag.All())
	}
	if toks[0].Kind != TokenRawByteString {
		t.Fatalf("kind = %v, want TokenRawByteString", toks[0].Kind)
	}
	if want := `\xFF`; toks[0].Value != want {
		t.Fatalf("value = %q (% x), want %q", toks[0].Value, []byte(toks[0].Value), want)
	}
	if got := len(toks[0].Value); got != 4 {
		t.Fatalf("value has %d bytes, want 4", got)
	}
}

// TestLexRawBytePrefixesDoNotStealIdentifiers pins the prefix rule from the
// other side. `b` is a legal identifier start and `br`/`r` are legal
// identifiers, so the literal branches must only commit when the whole prefix
// (including the opening quote) is present: `let b = 2.5` must keep lexing `b`
// as a name, and a variable called `bravo` must not become `br` + `avo`.
func TestLexRawBytePrefixesDoNotStealIdentifiers(t *testing.T) {
	toks, bag := lex(t, `b br r bravo bar rx`)
	if bag.HasErrors() {
		t.Fatalf("unexpected lexer errors: %v", bag.All())
	}
	want := []TokenKind{TokenIdent, TokenIdent, TokenIdent, TokenIdent, TokenIdent, TokenIdent}
	if got := kinds(toks); !equalKinds(got, want) {
		t.Fatalf("kinds = %v, want %v", got, want)
	}
	if got := values(toks); !equalStrings(got, []string{"b", "br", "r", "bravo", "bar", "rx"}) {
		t.Fatalf("values = %v, want the six identifiers", got)
	}
}

// TestLexRawStringTokenSpanCoversTheLiteral pins the span, because the span is
// what a diagnostic points at. It must start at the leading `r` (or `b`) - not
// at the opening quote - and end one past the closing delimiter, so the
// caret under an E-STR-* diagnostic covers the whole literal the reader wrote.
func TestLexRawStringTokenSpanCoversTheLiteral(t *testing.T) {
	const src = `let a = r#"x"#`
	toks, bag := lex(t, src)
	if bag.HasErrors() {
		t.Fatalf("unexpected lexer errors: %v", bag.All())
	}
	var tok *Token
	for i := range toks {
		if toks[i].Kind == TokenRawString {
			tok = &toks[i]
		}
	}
	if tok == nil {
		t.Fatalf("no raw-string token in %v", kinds(toks))
	}
	if tok.Span.Start.Offset != strings.Index(src, `r#"`) {
		t.Fatalf("start offset = %d, want %d", tok.Span.Start.Offset, strings.Index(src, `r#"`))
	}
	if tok.Span.End.Offset != len(src) {
		t.Fatalf("end offset = %d, want %d (one past the closing '#')", tok.Span.End.Offset, len(src))
	}
	if tok.Span.Start.Line != 1 || tok.Span.Start.Column != 9 {
		t.Fatalf("start = %d:%d, want 1:9", tok.Span.Start.Line, tok.Span.Start.Column)
	}
	if tok.Span.End.Line != 1 || tok.Span.End.Column != 15 {
		t.Fatalf("end = %d:%d, want 1:15", tok.Span.End.Line, tok.Span.End.Column)
	}
}

// TestLexByteStringTokenSpanCoversTheLiteral is the byte-form version of the
// span assertion: the span starts at the `b` of `br#`, which is the character a
// reader sees first.
func TestLexByteStringTokenSpanCoversTheLiteral(t *testing.T) {
	const src = `br#"\x00"#`
	toks, bag := lex(t, src)
	if bag.HasErrors() {
		t.Fatalf("unexpected lexer errors: %v", bag.All())
	}
	tok := toks[0]
	if tok.Kind != TokenRawByteString {
		t.Fatalf("kind = %v, want TokenRawByteString", tok.Kind)
	}
	if tok.Span.Start.Offset != 0 || tok.Span.End.Offset != len(src) {
		t.Fatalf("span = %d..%d, want 0..%d", tok.Span.Start.Offset, tok.Span.End.Offset, len(src))
	}
}

// TestLexUnterminatedRawString pins E-STR-RAWTERM. The message names the
// delimiter the reader forgot to close, which is the whole point of having a
// code separate from E-LEX-011: with `r#"` open, "unterminated string" leaves
// the reader guessing which `#`-count was expected.
func TestLexUnterminatedRawStringWithDelimiter(t *testing.T) {
	_, bag := lex(t, `r#"abc`)
	d := onlyDiagnostic(t, bag)
	if d.Code != diagnostics.EStrRawTerm {
		t.Fatalf("code = %s, want %s", d.Code, diagnostics.EStrRawTerm)
	}
	if !strings.Contains(d.Message, `unterminated raw string: the opening `+"`#\"`"+` has no closing `+"`\"#`") {
		t.Fatalf("message = %q, want it to name the `#\"` delimiter", d.Message)
	}
}

// TestLexMismatchedRawDelimiter pins E-STR-DELIM: the counts are reported, so a
// reader who opened with one '#' and closed with two is told the two numbers
// rather than only that the input ran out. The span still covers the literal.
func TestLexMismatchedRawDelimiter(t *testing.T) {
	_, bag := lex(t, `r#"abc"##`)
	d := onlyDiagnostic(t, bag)
	if d.Code != diagnostics.EStrDelim {
		t.Fatalf("code = %s, want %s", d.Code, diagnostics.EStrDelim)
	}
	if !strings.Contains(d.Message, "opened with 1 '#' and closed with 2") {
		t.Fatalf("message = %q, want the two delimiter counts", d.Message)
	}
}

// TestLexMismatchedRawByteDelimiterIsTheSameRule pins that the byte form shares
// the delimiter rule rather than having its own: `br#"a"##` is the same
// E-STR-DELIM as `r#"a"##`.
func TestLexMismatchedRawByteDelimiterIsTheSameRule(t *testing.T) {
	_, bag := lex(t, `br#"a"##`)
	d := onlyDiagnostic(t, bag)
	if d.Code != diagnostics.EStrDelim {
		t.Fatalf("code = %s, want %s", d.Code, diagnostics.EStrDelim)
	}
}

// onlyDiagnostic asserts that exactly one diagnostic was reported and returns
// it. A lexer error is followed by one token-level recovery at most, so a second
// diagnostic means the literal was reported twice - which the reader would see
// as two errors for one typo.
func onlyDiagnostic(t *testing.T, bag *diagnostics.Bag) diagnostics.Diagnostic {
	t.Helper()
	all := bag.All()
	if len(all) != 1 {
		t.Fatalf("expected exactly 1 diagnostic, got %d: %v", len(all), all)
	}
	return all[0]
}
