package parser

import (
	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
	"github.com/kova/kova-compiler/pkg/lexer"
)

// parseWith parses `with a = e1, b = e2 { body }` (PRD p3-09).
//
// The grammar has one shape, and the two mistakes worth catching at parse time
// are structural:
//
//   - a binding that is not `name = expr`, which cannot be given a meaning:
//     `with f { }` would have to mean either "reuse an existing `f`" or
//     "nothing", and the PRD defines neither; and
//   - a `with` with no bindings, which would be a bare block wearing a keyword.
//
// `_` is rejected as a binding name for the opposite reason `catch _: E` is
// accepted: a caught error is *read* through its binding, so discarding it is
// meaningful, whereas a resource must be named for cleanup to have a receiver
// to call `close` on. Discarding it would acquire something nothing can release.
func (p *Parser) parseWith() *ast.WithStmt {
	startTok := p.expect(lexer.KwWith, "'with'")
	ws := &ast.WithStmt{}
	for {
		bindTok := p.peek()
		isMut := p.accept(lexer.KwMut)
		if t := p.peek(); t.Kind != lexer.TokenIdent {
			// There is no resource name. With nothing parsed yet that is a
			// `with` with no binding at all; after a comma it is a dangling
			// one. Both are `with`'s own syntax, so both carry E-WITH-PARSE
			// rather than the generic E-PARSE-006, and the block is still
			// parsed so the same mistake does not also produce a cascade of
			// undefined-name errors from the body.
			if len(ws.Bindings) == 0 {
				p.errorf(diagnostics.EWithParse, t.Span,
					"a `with` statement needs at least one resource binding: `with f = open(..) { .. }`")
			} else {
				p.errorf(diagnostics.EWithParse, t.Span,
					"expected a name to bind the resource to, found %s", tokenDescription(t))
			}
			break
		}
		name := p.advance()
		if name.Value == "_" {
			p.errorf(diagnostics.EWithParse, name.Span,
				"`with` cannot bind the resource to `_`: cleanup calls `close` on the binding, so a resource with no name could never be released")
		}
		b := ast.WithBinding{Name: name.Value, IsMut: isMut, Base: ast.Base{S: bindTok.Span}}
		p.expect(lexer.OpAssign, "'=' after the resource name: `with f = open(..) { .. }`")
		b.Value = p.parseExpr()
		ws.Bindings = append(ws.Bindings, b)
		if !p.accept(lexer.OpComma) {
			break
		}
	}
	ws.Body = p.parseBlock()
	ws.S = p.spanFrom(startTok)
	return ws
}

// parseAsyncWith reports `async with` (PRD p3-09 section 12's E-WITH-ASYNC).
//
// Kova has no suspending cleanup - release is an ordinary call - so an `async
// with` could not do anything an ordinary `with` does not already do, except
// imply a guarantee it cannot keep. Naming the construct is better than leaving
// it to the expression parser, which reported a syntax error at `with` and so
// named neither the construct nor the reason.
//
// The statement is still parsed and returned so that one mistake yields one
// diagnostic: a `with` that has been read cannot also produce a cascade of
// "undefined name" errors from its body.
func (p *Parser) parseAsyncWith() ast.Stmt {
	startTok := p.expect(lexer.KwAsync, "'async'")
	ws := p.parseWith()
	p.errorf(diagnostics.EWithAsync, p.spanFrom(startTok),
		"`async with` is not supported: Kova has no suspending cleanup, so an asynchronous resource would not be released by `with`; use an ordinary `with`")
	return ws
}
