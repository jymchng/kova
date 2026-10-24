package meta

import (
        "strings"
        "testing"
)

func TestDelimiterKindString(t *testing.T) {
        cases := []struct {
                d    DelimiterKind
                want string
        }{
                {DelimParen, "Paren"},
                {DelimBrace, "Brace"},
                {DelimBracket, "Bracket"},
                {DelimNone, "None"},
        }
        for _, c := range cases {
                if got := c.d.String(); got != c.want {
                        t.Errorf("DelimiterKind(%d).String() = %q, want %q", c.d, got, c.want)
                }
        }
}

func TestNewTokenStream(t *testing.T) {
        ts := NewTokenStream()
        if ts == nil {
                t.Fatal("NewTokenStream returned nil")
        }
        if !ts.Empty() {
                t.Error("new TokenStream should be empty")
        }
        if ts.Len() != 0 {
                t.Errorf("Len() = %d, want 0", ts.Len())
        }
}

func TestTokenStreamFromString(t *testing.T) {
        ts := TokenStreamFromString("hello")
        if ts == nil {
                t.Fatal("TokenStreamFromString returned nil")
        }
        if ts.Len() != 1 {
                t.Fatalf("Len() = %d, want 1", ts.Len())
        }
        tok := ts.Get(0)
        if tok.Kind != TokenLiteral {
                t.Errorf("token Kind = %v, want TokenLiteral", tok.Kind)
        }
        if tok.Text != "hello" {
                t.Errorf("token Text = %q, want %q", tok.Text, "hello")
        }
}

func TestTokenStreamEmptyFunc(t *testing.T) {
        var ts *TokenStream
        if !ts.Empty() {
                t.Error("nil TokenStream should be Empty")
        }
        ts = NewTokenStream()
        if !ts.Empty() {
                t.Error("new TokenStream should be Empty")
        }
}

func TestTokenStreamLen(t *testing.T) {
        var ts *TokenStream
        if ts.Len() != 0 {
                t.Errorf("nil TokenStream Len = %d, want 0", ts.Len())
        }
        ts = NewTokenStream()
        ts.PushIdent("foo")
        ts.PushIdent("bar")
        if ts.Len() != 2 {
                t.Errorf("Len = %d, want 2", ts.Len())
        }
}

func TestTokenStreamGet(t *testing.T) {
        ts := NewTokenStream()
        ts.PushIdent("foo")
        // Valid index
        tok := ts.Get(0)
        if tok.Text != "foo" {
                t.Errorf("Get(0).Text = %q", tok.Text)
        }
        // Out of bounds - negative
        tok = ts.Get(-1)
        if tok.Kind != 0 || tok.Text != "" {
                t.Errorf("Get(-1) should return zero Token, got %+v", tok)
        }
        // Out of bounds - too large
        tok = ts.Get(99)
        if tok.Kind != 0 || tok.Text != "" {
                t.Errorf("Get(99) should return zero Token, got %+v", tok)
        }
        // nil TokenStream
        var nilTs *TokenStream
        tok = nilTs.Get(0)
        if tok.Kind != 0 {
                t.Errorf("nil.Get(0) should return zero Token")
        }
}

func TestTokenStreamTokens(t *testing.T) {
        ts := NewTokenStream()
        ts.PushIdent("a")
        ts.PushIdent("b")
        toks := ts.Tokens()
        if len(toks) != 2 {
                t.Errorf("Tokens() len = %d, want 2", len(toks))
        }
        // nil TokenStream returns nil
        var nilTs *TokenStream
        if nilTs.Tokens() != nil {
                t.Error("nil.Tokens() should return nil")
        }
}

func TestPushIdent(t *testing.T) {
        ts := NewTokenStream()
        ts.PushIdent("foo")
        ts.PushIdent("bar")
        if ts.Len() != 2 {
                t.Fatalf("Len = %d, want 2", ts.Len())
        }
        if ts.Get(0).Text != "foo" || ts.Get(0).Kind != TokenIdent {
                t.Errorf("Get(0) = %+v, want TokenIdent 'foo'", ts.Get(0))
        }
}

func TestPushKeyword(t *testing.T) {
        ts := NewTokenStream()
        ts.PushKeyword("fn")
        if ts.Get(0).Kind != TokenKeyword {
                t.Errorf("Kind = %v, want TokenKeyword", ts.Get(0).Kind)
        }
}

func TestPushPunct(t *testing.T) {
        ts := NewTokenStream()
        ts.PushPunct("::")
        ts.PushPunct(";")
        if ts.Len() != 2 {
                t.Fatalf("Len = %d, want 2", ts.Len())
        }
        if ts.Get(0).Kind != TokenPunct {
                t.Errorf("Kind = %v, want TokenPunct", ts.Get(0).Kind)
        }
}

func TestPushLiteral(t *testing.T) {
        ts := NewTokenStream()
        ts.PushLiteral("42")
        ts.PushLiteral(`"hello"`)
        if ts.Len() != 2 {
                t.Fatalf("Len = %d, want 2", ts.Len())
        }
        if ts.Get(0).Kind != TokenLiteral {
                t.Errorf("Kind = %v, want TokenLiteral", ts.Get(0).Kind)
        }
}

func TestPushGroup(t *testing.T) {
        ts := NewTokenStream()
        inner := NewTokenStream()
        inner.PushIdent("x")
        ts.PushGroup(DelimParen, inner)
        if ts.Len() != 1 {
                t.Fatalf("Len = %d, want 1", ts.Len())
        }
        tok := ts.Get(0)
        if tok.Kind != TokenGroup {
                t.Errorf("Kind = %v, want TokenGroup", tok.Kind)
        }
        if tok.GroupDelim != DelimParen {
                t.Errorf("GroupDelim = %v, want DelimParen", tok.GroupDelim)
        }
        if tok.GroupChildren == nil || tok.GroupChildren.Len() != 1 {
                t.Errorf("GroupChildren wrong: %+v", tok.GroupChildren)
        }
}

func TestPushBraceGroup(t *testing.T) {
        ts := NewTokenStream()
        inner := NewTokenStream()
        inner.PushIdent("x")
        ts.PushGroup(DelimBrace, inner)
        tok := ts.Get(0)
        if tok.GroupDelim != DelimBrace {
                t.Errorf("GroupDelim = %v, want DelimBrace", tok.GroupDelim)
        }
}

func TestPushBracketGroup(t *testing.T) {
        ts := NewTokenStream()
        inner := NewTokenStream()
        inner.PushIdent("x")
        ts.PushGroup(DelimBracket, inner)
        tok := ts.Get(0)
        if tok.GroupDelim != DelimBracket {
                t.Errorf("GroupDelim = %v, want DelimBracket", tok.GroupDelim)
        }
}

func TestRender(t *testing.T) {
        ts := NewTokenStream()
        ts.PushKeyword("fn")
        ts.PushIdent("main")
        ts.PushPunct("(")
        ts.PushPunct(")")
        ts.PushGroup(DelimBrace, NewTokenStream())
        out := ts.Render()
        if !strings.Contains(out, "fn") {
                t.Errorf("expected 'fn' in render, got: %s", out)
        }
        if !strings.Contains(out, "main") {
                t.Errorf("expected 'main' in render, got: %s", out)
        }
        if !strings.Contains(out, "{}") {
                t.Errorf("expected '{}' in render, got: %s", out)
        }
}

func TestRenderNil(t *testing.T) {
        var ts *TokenStream
        out := ts.Render()
        if out != "" {
                t.Errorf("nil.Render() = %q, want empty", out)
        }
}

func TestRenderEmpty(t *testing.T) {
        ts := NewTokenStream()
        out := ts.Render()
        if out != "" {
                t.Errorf("empty.Render() = %q, want empty", out)
        }
}

func TestRenderWithNestedGroups(t *testing.T) {
        ts := NewTokenStream()
        inner := NewTokenStream()
        inner.PushIdent("x")
        inner.PushPunct(",")
        inner.PushIdent("y")
        ts.PushGroup(DelimParen, inner)
        out := ts.Render()
        if !strings.Contains(out, "(") || !strings.Contains(out, ")") {
                t.Errorf("expected parens in render, got: %s", out)
        }
}

func TestClone(t *testing.T) {
        // TokenStream doesn't have a Clone method, but PushStream can
        // be used to copy tokens into a new stream.
        ts := NewTokenStream()
        ts.PushIdent("foo")
        ts.PushIdent("bar")
        clone := NewTokenStream()
        clone.PushStream(ts)
        if clone.Len() != ts.Len() {
                t.Errorf("Clone Len = %d, want %d", clone.Len(), ts.Len())
        }
        // Modify the clone — original should be unchanged
        clone.PushIdent("baz")
        if ts.Len() != 2 {
                t.Errorf("Original was modified by clone mutation: Len = %d", ts.Len())
        }
        if clone.Len() != 3 {
                t.Errorf("Clone Len after push = %d, want 3", clone.Len())
        }
}

func TestCloneNil(t *testing.T) {
        // PushStream on a nil source should be a no-op.
        ts := NewTokenStream()
        ts.PushIdent("a")
        ts.PushStream(nil)
        if ts.Len() != 1 {
                t.Errorf("Len after PushStream(nil) = %d, want 1", ts.Len())
        }
}

func TestExtend(t *testing.T) {
        ts := NewTokenStream()
        ts.PushIdent("a")
        other := NewTokenStream()
        other.PushIdent("b")
        other.PushIdent("c")
        ts.PushStream(other)
        if ts.Len() != 3 {
                t.Errorf("Len after Extend = %d, want 3", ts.Len())
        }
}

func TestExtendNil(t *testing.T) {
        ts := NewTokenStream()
        ts.PushIdent("a")
        ts.PushStream(nil)
        if ts.Len() != 1 {
                t.Errorf("Len after Extend(nil) = %d, want 1", ts.Len())
        }
}
