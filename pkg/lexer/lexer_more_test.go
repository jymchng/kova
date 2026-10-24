package lexer

import (
        "testing"
)

// Additional lexer tests targeting edge cases and error paths.

func TestLexEmpty(t *testing.T) {
        toks, bag := lex(t, "")
        if bag.HasErrors() {
                t.Errorf("empty input should not produce errors, got: %v", bag.Errors())
        }
        if len(toks) != 1 {
                t.Errorf("empty input should produce 1 token (EOF), got %d", len(toks))
        }
        if toks[0].Kind != TokenEOF {
                t.Errorf("expected EOF, got %v", toks[0].Kind)
        }
}

func TestLexOnlyWhitespace(t *testing.T) {
        toks, _ := lex(t, "   \t\n  \n  ")
        if len(toks) != 1 {
                t.Errorf("whitespace-only should produce 1 token (EOF), got %d", len(toks))
        }
}

func TestLexOnlyComment(t *testing.T) {
        toks, _ := lex(t, "// just a comment")
        if len(toks) != 1 {
                t.Errorf("comment-only should produce 1 token (EOF), got %d", len(toks))
        }
}

func TestLexBlockComment(t *testing.T) {
        toks, _ := lex(t, "/* block comment */ x")
        if len(toks) != 2 {
                t.Errorf("expected 2 tokens (ident + EOF), got %d", len(toks))
        }
        if toks[0].Kind != TokenIdent || toks[0].Value != "x" {
                t.Errorf("expected ident 'x', got %v", toks[0])
        }
}

func TestLexNestedBlockComment(t *testing.T) {
        toks, _ := lex(t, "/* outer /* inner */ still comment */ x")
        if len(toks) != 2 {
                t.Errorf("expected 2 tokens, got %d", len(toks))
        }
}

func TestLexUnclosedBlockComment(t *testing.T) {
        _, bag := lex(t, "/* unclosed comment")
        if !bag.HasErrors() {
                t.Error("expected error for unclosed block comment")
        }
}

func TestLexUnterminatedString(t *testing.T) {
        _, bag := lex(t, `"unterminated`)
        if !bag.HasErrors() {
                t.Error("expected error for unterminated string")
        }
}

func TestLexUnterminatedRawString(t *testing.T) {
        _, bag := lex(t, `r"unterminated`)
        if !bag.HasErrors() {
                t.Error("expected error for unterminated raw string")
        }
}

func TestLexStringWithEscapes(t *testing.T) {
        toks, bag := lex(t, `"hello\nworld\t"`)
        if bag.HasErrors() {
                t.Errorf("expected no errors, got: %v", bag.Errors())
        }
        if len(toks) != 2 {
                t.Errorf("expected 2 tokens, got %d", len(toks))
        }
}

func TestLexRawStringNoEscapes(t *testing.T) {
        toks, bag := lex(t, `r"no\nescapes"`)
        if bag.HasErrors() {
                t.Errorf("expected no errors, got: %v", bag.Errors())
        }
        if len(toks) != 2 {
                t.Errorf("expected 2 tokens, got %d", len(toks))
        }
        // Raw string should preserve the backslash literally
        if toks[0].Value != `no\nescapes` {
                t.Errorf("raw string value = %q, want %q", toks[0].Value, `no\nescapes`)
        }
}

func TestLexFString(t *testing.T) {
        toks, bag := lex(t, `f"hello {name}"`)
        if bag.HasErrors() {
                t.Errorf("expected no errors, got: %v", bag.Errors())
        }
        if len(toks) != 2 {
                t.Errorf("expected 2 tokens, got %d", len(toks))
        }
        if toks[0].Kind != TokenInterpLit {
                t.Errorf("expected TokenInterpLit, got %v", toks[0].Kind)
        }
}

func TestLexAllKeywords(t *testing.T) {
        keywords := []string{
                "fn", "let", "mut", "if", "else", "while", "for", "in", "loop",
                "break", "continue", "return", "struct", "enum", "trait", "impl",
                "match", "use", "mod", "pub", "self", "Self", "as", "where",
                "async", "await", "move", "dyn", "extern", "const", "static",
                "type", "true", "false", "comptime", "macro",
        }
        for _, kw := range keywords {
                toks, _ := lex(t, kw)
                if len(toks) < 2 {
                        t.Errorf("keyword %q produced %d tokens", kw, len(toks))
                        continue
                }
                if toks[0].Value != kw {
                        t.Errorf("keyword %q: token value = %q", kw, toks[0].Value)
                }
        }
}

func TestLexAllOperators(t *testing.T) {
        ops := []string{
                "+", "-", "*", "/", "%",
                "==", "!=", "<", ">", "<=", ">=",
                "&&", "||", "!", "&", "|", "^", "~",
                "<<", ">>",
                "=", "+=", "-=", "*=", "/=", "%=",
                "&=", "|=", "^=", "<<=", ">>=",
                "->", "=>", "::", "..", "..=",
                "(", ")", "{", "}", "[", "]",
                ",", ";", ":", ".", "?", "@", "$", "#",
        }
        for _, op := range ops {
                _, _ = lex(t, op)
                // We just verify the lexer doesn't crash on each operator.
        }
}

func TestLexIntegerLiterals(t *testing.T) {
        cases := []string{
                "0", "42", "100", "999",
                "0x1A", "0xFF", "0xDEADBEEF",
                "0o17", "0o777",
                "0b1010", "0b11110000",
                "1_000_000",
        }
        for _, lit := range cases {
                toks, bag := lex(t, lit)
                if bag.HasErrors() {
                        t.Errorf("literal %q produced errors: %v", lit, bag.Errors())
                }
                if len(toks) != 2 {
                        t.Errorf("literal %q produced %d tokens, want 2", lit, len(toks))
                }
        }
}

func TestLexFloatLiterals(t *testing.T) {
        cases := []string{
                "3.14", "0.5", "100.0", "0.0",
                "1e10", "1.5e3", "2.5E-2",
        }
        for _, lit := range cases {
                toks, bag := lex(t, lit)
                if bag.HasErrors() {
                        t.Errorf("float literal %q produced errors: %v", lit, bag.Errors())
                }
                if len(toks) != 2 {
                        t.Errorf("float literal %q produced %d tokens, want 2", lit, len(toks))
                }
        }
}

func TestLexIntegerSuffixes(t *testing.T) {
        suffixes := []string{
                "42i8", "42i16", "42i32", "42i64", "42isize",
                "42u8", "42u16", "42u32", "42u64", "42usize",
        }
        for _, lit := range suffixes {
                toks, bag := lex(t, lit)
                if bag.HasErrors() {
                        t.Errorf("literal %q produced errors: %v", lit, bag.Errors())
                }
                if len(toks) != 2 {
                        t.Errorf("literal %q produced %d tokens, want 2", lit, len(toks))
                }
        }
}

func TestLexFloatSuffixes(t *testing.T) {
        suffixes := []string{"3.14f32", "3.14f64"}
        for _, lit := range suffixes {
                toks, bag := lex(t, lit)
                if bag.HasErrors() {
                        t.Errorf("float literal %q produced errors: %v", lit, bag.Errors())
                }
                if len(toks) != 2 {
                        t.Errorf("float literal %q produced %d tokens, want 2", lit, len(toks))
                }
        }
}

func TestLexCharLiterals(t *testing.T) {
        cases := []string{"'a'", "'A'", "'0'", "'\\n'", "'\\t'", "'\\''"}
        for _, lit := range cases {
                toks, bag := lex(t, lit)
                if bag.HasErrors() {
                        t.Errorf("char literal %q produced errors: %v", lit, bag.Errors())
                }
                if len(toks) != 2 {
                        t.Errorf("char literal %q produced %d tokens, want 2", lit, len(toks))
                }
        }
}

func TestLexUnclosedChar(t *testing.T) {
        _, bag := lex(t, "'a")
        if !bag.HasErrors() {
                t.Error("expected error for unclosed char literal")
        }
}

func TestLexAttributeSimple(t *testing.T) {
        toks, bag := lex(t, "@inline")
        if bag.HasErrors() {
                t.Errorf("expected no errors, got: %v", bag.Errors())
        }
        if len(toks) != 2 {
                t.Errorf("expected 2 tokens, got %d", len(toks))
        }
}

func TestLexAttributeWithArgs(t *testing.T) {
        toks, bag := lex(t, `@Deprecated(reason: "old")`)
        if bag.HasErrors() {
                t.Errorf("expected no errors, got: %v", bag.Errors())
        }
        if len(toks) < 2 {
                t.Errorf("expected at least 2 tokens, got %d", len(toks))
        }
}

func TestLexNamespacedAttribute(t *testing.T) {
        toks, bag := lex(t, `@Web.Route(path: "/users")`)
        if bag.HasErrors() {
                t.Errorf("expected no errors, got: %v", bag.Errors())
        }
        if len(toks) < 2 {
                t.Errorf("expected at least 2 tokens, got %d", len(toks))
        }
}

func TestLexIdentifierWithUnderscore(t *testing.T) {
        toks, _ := lex(t, "_foo _bar_ __baz")
        if len(toks) != 4 {
                t.Errorf("expected 4 tokens, got %d", len(toks))
        }
}

func TestLexLineNumber(t *testing.T) {
        toks, _ := lex(t, "fn main()\n{\n}\n")
        // Verify line numbers are tracked
        for _, tok := range toks {
                if tok.Span.Start.Line < 1 {
                        t.Errorf("token %v has line < 1: %d", tok.Kind, tok.Span.Start.Line)
                }
        }
}

func TestLexColumnNumber(t *testing.T) {
        toks, _ := lex(t, "fn main()")
        if len(toks) < 2 {
                t.Fatal("expected at least 2 tokens")
        }
        // 'fn' starts at column 1
        if toks[0].Span.Start.Column != 1 {
                t.Errorf("'fn' column = %d, want 1", toks[0].Span.Start.Column)
        }
        // 'main' starts at column 4
        if toks[1].Span.Start.Column != 4 {
                t.Errorf("'main' column = %d, want 4", toks[1].Span.Start.Column)
        }
}
