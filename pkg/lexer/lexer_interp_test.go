package lexer

import "testing"

// Tests for f-string tokenisation when an interpolation body contains a string
// literal written with the same double quote as the f-string itself.
//
// lexString used to end an f"..." literal at the first unescaped '"', so
// `f"quoted={is_valid_utf8("a:b")}"` lexed as the token `quoted={is_valid_utf8(`
// - an interpolation body that never closes - followed by the tokens of
// `a:b")}"`. The parser then reported `unterminated interpolation in f-string`
// (pointing at the f-string, not at the inner quote) plus three cascading
// errors. The lexer now counts the braces of the body, so the quote that ends
// the f-string is the one at brace depth 0, while a quote inside a body is a
// string literal nested in that body.
func TestLexFStringNestedStringLiteral(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			"goal reproduction",
			`f"quoted={is_valid_utf8("a:b")}"`,
			`quoted={is_valid_utf8("a:b")}`,
		},
		{
			"nested literal containing braces",
			`f"{f("{k}")}"`,
			`{f("{k}")}`,
		},
		{
			// The nested literal keeps its own escape: the body text is
			// re-lexed by the parser, so `\n` is still a backslash and an
			// n here (resolving it would put a real newline inside the
			// nested literal, which the sub-lexer rejects).
			"nested literal keeps its escape",
			`f"{f("a\nb")}"`,
			`{f("a\nb")}`,
		},
		{
			// A literal body may contain anything a literal body can, including
			// the ';' that separates statements outside it: it is part of the
			// nested literal's own text.
			"nested literal containing a semicolon",
			`f"semi={f("a;b")}"`,
			`semi={f("a;b")}`,
		},
		{
			"escaped spelling still resolves",
			`f"q={f(\"a:b\")}"`,
			`q={f("a:b")}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			toks, bag := lex(t, tc.src)
			if bag.HasErrors() {
				t.Fatalf("expected no errors, got: %v", bag.Errors())
			}
			if len(toks) != 2 {
				t.Fatalf("expected 2 tokens (interp + EOF), got %d: %v", len(toks), toks)
			}
			if toks[0].Kind != TokenInterpLit {
				t.Fatalf("token kind = %v, want TokenInterpLit", toks[0].Kind)
			}
			if toks[0].Value != tc.want {
				t.Errorf("token value = %q, want %q", toks[0].Value, tc.want)
			}
		})
	}
}

// TestLexFStringUnclosedBodyEndsAtQuote pins the other half of the
// disambiguation: when no nested literal can be read, the quote really does end
// the f-string and the token keeps its unmatched `{` for the parser to report.
//
// The quote after `def` is followed by a newline, and the quote after `b` has no
// `}` after it, so neither opens a nested literal - a quote on a later line (or
// one that no body-closing brace follows) must not make the lexer swallow the
// rest of the file.
func TestLexFStringUnclosedBodyEndsAtQuote(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			"quote at end of line",
			"f\"abc{def\"\nlet s = \"x\"\n",
			"abc{def",
		},
		{
			// The candidate closing quote (before `b`) is followed by no
			// `}`, so the body cannot be closed by treating the quote
			// after `a` as a nested literal: it ends the f-string.
			"candidate closing quote followed by no closing brace",
			"f\"x{a\" + \"b\"",
			"x{a",
		},
		{
			// The candidate quote is preceded by the end of an identifier,
			// where no string literal can start, so it did not open one: it
			// ended a body the user left open and the rest of the line is code
			// (`let t = ...`). Reading it as a literal would swallow that code
			// as text and report `undefined name t` instead of the unterminated
			// body.
			"candidate quote preceded by an identifier character",
			"f\"open {x\" ; let t = \"}\" ; println(t)",
			"open {x",
		},
		{
			// The body closes normally, so the quote right after the `}`
			// is at depth 0 and ends the f-string: a quote later on the
			// same line is untouched.
			"body closes before the quote",
			"f\"a{b}\" ; let s = \"x\"",
			"a{b}",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			toks, bag := lex(t, tc.src)
			if bag.HasErrors() {
				t.Fatalf("expected no lexer errors, got: %v", bag.Errors())
			}
			if toks[0].Kind != TokenInterpLit {
				t.Fatalf("token kind = %v, want TokenInterpLit", toks[0].Kind)
			}
			if toks[0].Value != tc.want {
				t.Errorf("token value = %q, want %q", toks[0].Value, tc.want)
			}
		})
	}
}
