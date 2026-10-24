// Package parser turns a token stream into an AST.
//
// The parser is a hand-written recursive-descent parser with one-token
// lookahead (Pratt-style operator-precedence for binary expressions).
// It recovers from errors using synchronization tokens so a single typo
// doesn't suppress the rest of the file.
package parser

import (
        "fmt"
        "strings"

        "github.com/kova/kova-compiler/pkg/ast"
        "github.com/kova/kova-compiler/pkg/diagnostics"
        "github.com/kova/kova-compiler/pkg/lexer"
        "github.com/kova/kova-compiler/pkg/source"
)

// Parser holds parsing state.
type Parser struct {
        src    *source.SourceFile
        tokens []lexer.Token
        pos    int
        bag    *diagnostics.Bag
        file   *ast.File
        // inMacroBody indicates we're parsing inside a macro definition body,
        // where $name is a substitution variable, not a macro call.
        inMacroBody bool
        // errCount is how many *distinct* diagnostics the parser has emitted.
        // Together with the duplicate check in errorf it bounds pathological
        // input: see maxParseErrors and halted.
        errCount int
        // seenErrors remembers every diagnostic already reported, keyed by its
        // span and message (see errorKey). Two recovery shapes hand the user the
        // same message at the same span over and over - once per nesting level
        // or per loop iteration - so without the record the maxParseErrors
        // budget, not the input, decides how much output there is: `fn main() {`
        // followed by 2000 `{` reported "expected '}', found EOF" 999 times.
        seenErrors map[string]struct{}
        // repeatedErrors counts the reports dropped by that check. It is what
        // bounds the repeats themselves: see maxRepeatedErrors and stalled.
        repeatedErrors int
        // stalled is the sticky state of a parser that kept reporting the same
        // thing without making progress and gave up quietly. It is not a
        // diagnostic - the repeats were already described once - but atEnd
        // reports it like the error budget so no recovery loop can spin.
        stalled bool
}

// New constructs a parser over the given source file. The diagnostics bag
// must be the same one the lexer used so error positions are consistent.
func New(src *source.SourceFile, bag *diagnostics.Bag) *Parser {
        lx := lexer.New(src, bag)
        return &Parser{src: src, tokens: lx.Lex(), bag: bag, seenErrors: map[string]struct{}{}}
}

// ParseFile parses the entire file.
func (p *Parser) ParseFile() *ast.File {
        f := &ast.File{Path: p.src.Path}
        p.file = f
        for !p.atEnd() {
                if p.peek().Kind == lexer.TokenEOF {
                        break
                }
                // Skip stray semicolons at top level
                if p.peek().Kind == lexer.OpSemi {
                        p.advance()
                        continue
                }
                start := p.pos
                item := p.parseItem()
                if item != nil {
                        f.Items = append(f.Items, item)
                }
                // Guarantee forward progress. Item parsers report what went
                // wrong and then resynchronize, but several recovery paths
                // cannot consume anything (synchronize stops *at* a '}' or at
                // the next declaration keyword, and parseItem's default case
                // reports and returns). Without this guard the loop would
                // re-parse the same token forever, appending diagnostics until
                // the process ran out of memory - the pre-existing hang on
                // `fn use() -> i32 { .. }` and on `enum E<T> { .. }`.
                if p.pos == start && !p.atEnd() {
                        p.errorf(diagnostics.EParse025, p.peek().Span, "unexpected %s at top level", tokenDescription(p.peek()))
                        p.advance()
                }
        }
        return f
}

// maxParseErrors is the number of diagnostics the parser will emit before it
// gives up. Broken input must produce a *bounded* result: recovery code inside
// nested declaration loops (parseEnum, parseStruct, ...) can also fail to
// consume a token, and those loops only consult atEnd(). Once the budget is
// spent the parser reports it once and halted() turns atEnd() true, so every
// such loop terminates instead of spinning.
const maxParseErrors = 1000

// maxRepeatedErrors is how many copies of an already-reported diagnostic one
// parse may drop before the parser gives up (stalled). Duplicates do not count
// against maxParseErrors - they carry no new information - so a recovery path
// that reports without consuming a token would otherwise have no bound at all.
//
// It equals maxParseErrors on purpose: before duplicates were dropped, a
// cascade of identical reports spent the error budget, so the parser already
// stopped reporting once ~1000 of them had been seen. Keeping the two limits
// equal means a file whose cascade fits in the budget now keeps every *distinct*
// diagnostic that follows (they no longer compete with the duplicates), while a
// file whose cascade exceeds it gives up at the same point as before.
const maxRepeatedErrors = maxParseErrors

// halted reports whether the parser has given up: either it spent the
// maxParseErrors budget on distinct diagnostics or it stopped making progress
// while repeating one (see maxRepeatedErrors). The state is sticky: a halted
// parser consumes nothing further.
func (p *Parser) halted() bool { return p.stalled || p.errCount >= maxParseErrors }

// tokenDescription names a token for a diagnostic, spelling out keywords as
// "keyword `use`" because a keyword is a perfectly valid token that simply
// cannot appear where an identifier is required - saying "found use" makes the
// reader hunt for a stray declaration.
func tokenDescription(t lexer.Token) string {
        if kw, ok := t.Kind.Keyword(); ok {
                return "keyword `" + kw + "`"
        }
        return t.Kind.String()
}

// ---- Cursor helpers ----

func (p *Parser) peek() lexer.Token {
        if p.pos >= len(p.tokens) {
                return lexer.Token{Kind: lexer.TokenEOF}
        }
        return p.tokens[p.pos]
}

func (p *Parser) peekN(n int) lexer.Token {
        if p.pos+n >= len(p.tokens) {
                return lexer.Token{Kind: lexer.TokenEOF}
        }
        return p.tokens[p.pos+n]
}

func (p *Parser) advance() lexer.Token {
        t := p.peek()
        if p.pos < len(p.tokens) {
                p.pos++
        }
        return t
}

// pushBack inserts a synthetic token at the current position so that
// the next peek()/advance() will return it. Used to split >> into two >
// tokens when parsing nested generic type arguments with <> syntax.
func (p *Parser) pushBack(tok lexer.Token) {
        if p.pos > 0 {
                // Insert at current position by prepending.
                p.tokens = append(p.tokens[:p.pos], append([]lexer.Token{tok}, p.tokens[p.pos:]...)...)
        } else {
                p.tokens = append([]lexer.Token{tok}, p.tokens...)
        }
}

// prevSpan returns the span of the most recently advanced-past token.
func (p *Parser) prevSpan() diagnostics.Span {
        if p.pos > 0 && p.pos-1 < len(p.tokens) {
                return p.tokens[p.pos-1].Span
        }
        return diagnostics.Span{}
}

// atEnd reports that there are no more tokens to parse, or that the parser has
// given up after too many errors. Every recovery loop uses it as a guard, so a
// parser that has stopped cannot keep spinning (see maxParseErrors).
func (p *Parser) atEnd() bool { return p.halted() || p.peek().Kind == lexer.TokenEOF }

func (p *Parser) check(k lexer.TokenKind) bool { return p.peek().Kind == k }

func (p *Parser) accept(k lexer.TokenKind) bool {
        if p.check(k) {
                p.advance()
                return true
        }
        return false
}

func (p *Parser) expect(k lexer.TokenKind, what string) lexer.Token {
        t := p.peek()
        if t.Kind != k {
                p.errorf(diagnostics.EParse006, t.Span, "expected %s, found %s", what, tokenDescription(t))
                // Do not consume; let caller resynchronize.
                return t
        }
        return p.advance()
}

// expectName consumes and returns an identifier token, which is how a
// declaration spells its own name. When the current token is not an identifier
// the mismatch is reported and ok=false is returned *without consuming*: a
// reserved keyword such as `use` is a valid token that simply cannot be a name
// (the message says "keyword `use`"), and the caller has to recover, because a
// cursor left sitting on a token nobody can consume is exactly what made the
// top-level loop re-parse `fn use() -> i32 { .. }` until it ran out of memory
// (see ParseFile's forward-progress guard and maxParseErrors).
func (p *Parser) expectName(what string) (lexer.Token, bool) {
        t := p.peek()
        if t.Kind != lexer.TokenIdent {
                p.errorf(diagnostics.EParse006, t.Span, "expected %s, found %s", what, tokenDescription(t))
                return t, false
        }
        return p.advance(), true
}

// errorf reports a syntax error. Two rules keep pathological input from
// flooding the diagnostics bag:
//
//   - The parser emits at most maxParseErrors *distinct* diagnostics; past that
//     point it reports the cap once and stops.
//   - A diagnostic that repeats a span+message already reported is dropped
//     (see errorKey and maxRepeatedErrors), because several recovery paths
//     report the same thing without consuming a token. Two examples, both one
//     problem at one span:
//
//     fn main() { {{{{{{{ ...        // 2000 unclosed braces
//     fn main() -> i32 { return (((( // 2000 unclosed parens
//
//     The first reported "expected '}', found EOF" once per unclosed brace as
//     the recursion unwound, the second "expected ')', found ;" once per level,
//     until the budget stopped them: 999 copies each. The user needs the first
//     of each, and the budget should be spent on distinct problems - which is
//     also why dropping duplicates must not weaken termination: maxRepeatedErrors
//     gives up on a parser that keeps reporting without progress, and atEnd
//     reports that give-up state to every recovery loop exactly like the budget.
func (p *Parser) errorf(code diagnostics.Code, span diagnostics.Span, format string, args ...any) {
        if p.halted() {
                return
        }
        msg := fmt.Sprintf(format, args...)
        key := errorKey(span, msg)
        if _, repeated := p.seenErrors[key]; repeated {
                p.repeatedErrors++
                if p.repeatedErrors > maxRepeatedErrors {
                        p.stalled = true
                }
                return
        }
        p.seenErrors[key] = struct{}{}
        p.errCount++
        if p.errCount == maxParseErrors {
                p.bag.Error(diagnostics.EParse023, span, "too many syntax errors (%d); stopping", maxParseErrors)
                return
        }
        // "%s" keeps a message that itself contains a '%' from being read as a
        // format string by the diagnostics bag. The code is the caller's: it
        // names the condition, and errorf only decides whether to report it.
        p.bag.Error(code, span, "%s", msg)
}

// errorKey identifies a diagnostic for errorf's duplicate check: the same
// message at the same source region is the same problem, however many recovery
// paths found it. The file name is part of the key so diagnostics from
// different modules are never merged.
func errorKey(span diagnostics.Span, msg string) string {
        return fmt.Sprintf("%s:%d:%d-%d:%d\x00%s",
                span.Start.File, span.Start.Line, span.Start.Column,
                span.End.Line, span.End.Column, msg)
}

func (p *Parser) warnf(code diagnostics.Code, span diagnostics.Span, format string, args ...any) {
        p.bag.Warning(code, span, format, args...)
}

func (p *Parser) spanFrom(start lexer.Token) diagnostics.Span {
        return diagnostics.Span{Start: start.Span.Start, End: p.peek().Span.Start}
}

func (p *Parser) spanFromPos(start diagnostics.Position) diagnostics.Span {
        return diagnostics.Span{Start: start, End: p.peek().Span.Start}
}

// spanFromExpr builds a span starting at the given expression's start.
func (p *Parser) spanFromExpr(start ast.Expr) diagnostics.Span {
        return diagnostics.Span{Start: start.Span().Start, End: p.peek().Span.Start}
}

// looksLikeStructLit returns true if the upcoming token sequence looks like
// `{ ident :` or `{ }` (which would form a struct literal). This avoids
// misinterpreting `if x { ... }` as `if x {} ` with a struct literal arg.
func (p *Parser) looksLikeStructLit() bool {
        if !p.check(lexer.OpLBrace) {
                return false
        }
        next := p.peekN(1)
        if next.Kind == lexer.OpRBrace {
                return true // empty struct literal
        }
        if next.Kind == lexer.TokenIdent && p.peekN(2).Kind == lexer.OpColon {
                return true
        }
        return false
}

// ---- Attribute parsing ----

// parseAttributes consumes any leading @Name(...) or @attribute markers.
// Returns the collected attributes (which may be empty). The caller should
// invoke this BEFORE parsing visibility/keyword for an item.
func (p *Parser) parseAttributes() []ast.Attribute {
        var out []ast.Attribute
        for p.check(lexer.OpAt) {
                out = append(out, p.parseAttribute())
        }
        return out
}

func (p *Parser) parseAttribute() ast.Attribute {
        tok := p.advance() // the @Name token (lexer already joined)
        a := ast.Attribute{Span: tok.Span}
        // The lexer packs the marker and the name into one OpAt token whose
        // value always starts with '@' ("@Name", "@Namespace.Name", or a lone
        // "@"), so the marker is simply stripped here.
        val := strings.TrimPrefix(tok.Value, "@")
        // Check for namespace: @Namespace.Name
        if dot := strings.Index(val, "."); dot > 0 {
                a.Namespace = val[:dot]
                a.Name = val[dot+1:]
        } else {
                a.Name = val
        }
        // Optional argument list
        if p.check(lexer.OpLParen) {
                p.advance()
                a.Parsed = true
                for !p.check(lexer.OpRParen) && !p.atEnd() {
                        // Check if this is a key:value pair or a positional arg
                        if p.peek().Kind == lexer.TokenIdent && p.peekN(1).Kind == lexer.OpColon {
                                keyTok := p.advance()
                                key := keyTok.Value
                                p.advance() // colon
                                val := p.parseExpr()
                                a.Args = append(a.Args, ast.KeyValue{
                                        Span:  p.peek().Span,
                                        Key:   key,
                                        Value: val,
                                })
                        } else {
                                // Positional argument (e.g. derive(Debug, Clone))
                                val := p.parseExpr()
                                a.PosArgs = append(a.PosArgs, val)
                        }
                        if !p.accept(lexer.OpComma) {
                                break
                        }
                }
                p.expect(lexer.OpRParen, "')'")
        }
        return a
}
