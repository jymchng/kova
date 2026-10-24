package lexer

import "testing"

// TestKeywordTextRoundTrip checks the reverse lookup the parser needs to say
// "keyword `use`" instead of "KwUse": every entry of keywordMap must map back
// to the spelling the user wrote, and must be recognized as a keyword.
func TestKeywordTextRoundTrip(t *testing.T) {
	if len(keywordMap) == 0 {
		t.Fatal("keywordMap is empty")
	}
	for text, kind := range keywordMap {
		if !kind.IsKeyword() {
			t.Errorf("IsKeyword(%v) = false, want true (%q is a keyword)", kind, text)
		}
		got, ok := kind.Keyword()
		if !ok {
			t.Errorf("Keyword(%v) reported not-a-keyword, want %q", kind, text)
			continue
		}
		if got != text {
			t.Errorf("Keyword(%v) = %q, want %q", kind, got, text)
		}
	}
}

// TestNonKeywordsAreNotKeywords guards the other direction: the lookup must not
// claim that an identifier or a punctuation token is a reserved word, or the
// parser would mislabel ordinary tokens in its diagnostics.
func TestNonKeywordsAreNotKeywords(t *testing.T) {
	for _, k := range []TokenKind{TokenIdent, TokenEOF, TokenError, OpPlus, OpLBrace, TokenStringLit} {
		if k.IsKeyword() {
			t.Errorf("IsKeyword(%v) = true, want false", k)
		}
		if text, ok := k.Keyword(); ok {
			t.Errorf("Keyword(%v) = %q, true; want false", k, text)
		}
	}
}

// TestLexerClassifiesKeywordItemNameSpotCheck is a cheap end-to-end check that
// the token stream really carries a keyword token (not an identifier) for the
// names the parser tests use, so those tests exercise keyword rejection rather
// than an identifier that happens to be spelled like a keyword.
func TestLexerClassifiesKeywordItemNameSpotCheck(t *testing.T) {
	toks, bag := lex(t, "fn use struct loop enum match trait impl const return")
	if bag.HasErrors() {
		t.Fatalf("unexpected lexer errors: %v", bag.Errors())
	}
	want := []TokenKind{KwFn, KwUse, KwStruct, KwLoop, KwEnum, KwMatch, KwTrait, KwImpl, KwConst, KwReturn}
	if len(toks) != len(want)+1 { // + trailing EOF
		t.Fatalf("expected %d tokens (+EOF), got %d: %v", len(want), len(toks)-1, kinds(toks))
	}
	for i, w := range want {
		if toks[i].Kind != w {
			t.Errorf("token %d = %v, want %v", i, toks[i].Kind, w)
		}
	}
}
