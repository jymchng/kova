package parser

import (
	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
	"github.com/kova/kova-compiler/pkg/lexer"
)

// parseTryCatch parses `try { } catch e: T { } ... finally { }` (PRD p3-08).
//
// The grammar is deliberately rigid - a `try` is always followed by a block, an
// optional run of `catch <binding>: <Type> { }` clauses, and an optional
// `finally { }` - because the two mistakes that are worth catching at parse
// time are structural: a `catch`/`finally` with no `{`, and a `try` with
// neither a `catch` nor a `finally`, which could only ever discard its errors
// rather than handle them.
//
// One node serves both statement and expression position (see ast.TryCatch), so
// the same function is used by parseStmt and by the expression dispatcher.
func (p *Parser) parseTryCatch() *ast.TryCatch {
	startTok := p.expect(lexer.KwTry, "'try'")
	tc := &ast.TryCatch{}
	tc.Body = p.parseBlock()
	for p.check(lexer.KwCatch) {
		cc := p.parseCatchClause()
		tc.Catches = append(tc.Catches, cc)
	}
	if p.check(lexer.KwFinally) {
		p.advance()
		tc.Finally = p.parseBlock()
	}
	if len(tc.Catches) == 0 && tc.Finally == nil {
		p.errorf(diagnostics.EParse006, tc.Body.Span(),
			"a `try` block must be followed by at least one `catch` clause or a `finally` block; without one its errors are discarded rather than handled")
	}
	tc.S = p.spanFrom(startTok)
	return tc
}

// parseCatchClause parses `catch <binding>: <Type> { ... }`.
//
// The binding is a name or `_`. The type is mandatory: it is what the clause
// dispatches on, and PRD p3-08's second acceptance criterion is that multiple
// catch clauses select by type. A clause with no type would have to mean "catch
// everything", which the PRD does not define.
func (p *Parser) parseCatchClause() ast.CatchClause {
	startTok := p.advance() // 'catch'
	cc := ast.CatchClause{}
	// `_` is a discard, not a name. The lexer hands it back as an ordinary
	// identifier -- isIdentStart accepts `_`, so the underscore token kind is
	// never produced for a lone `_` -- which means it is recognised by its
	// value here, exactly as the pattern parser recognises a wildcard
	// (ast.IdentPattern.IsWild). Testing the token kind instead left `_`
	// recorded as a binding, so `catch _: E { _.code }` resolved `_` to the
	// caught error; the AST contract says the binding is empty for `_`.
	if tok, ok := p.expectName("a name to bind the caught error to, or `_`"); ok {
		cc.BindSpan = tok.Span
		if tok.Value != "_" {
			cc.Binding = tok.Value
		}
	}
	p.expect(lexer.OpColon, "':' before the caught error type")
	cc.ErrType = p.parseType()
	cc.Body = p.parseBlock()
	cc.S = p.spanFrom(startTok)
	return cc
}
