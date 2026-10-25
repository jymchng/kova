package parser

import (
	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
	"github.com/kova/kova-compiler/pkg/lexer"
)

// ---- Statements ----

func (p *Parser) parseBlock() *ast.Block {
	startTok := p.expect(lexer.OpLBrace, "'{'")
	b := &ast.Block{Base: ast.Base{S: p.spanFrom(startTok)}}
	for !p.check(lexer.OpRBrace) && !p.atEnd() {
		s := p.parseStmt()
		if s != nil {
			b.Stmts = append(b.Stmts, s)
		}
	}
	p.expect(lexer.OpRBrace, "'}'")
	b.S = p.spanFrom(startTok)
	return b
}

func (p *Parser) parseStmt() ast.Stmt {
	switch p.peek().Kind {
	case lexer.KwLet:
		return p.parseLet()
	case lexer.KwConst:
		// `const` is an item, not a statement (see parseConstStmt).
		return p.parseConstStmt()
	case lexer.KwComptime:
		// comptime let, comptime if, comptime for
		p.advance()
		if p.check(lexer.KwLet) {
			s := p.parseLet()
			s.IsComptime = true
			return s
		}
		if p.check(lexer.KwIf) {
			return p.parseComptimeIf()
		}
		if p.check(lexer.KwFor) {
			return p.parseComptimeFor()
		}
		p.errorf(diagnostics.EParse015, p.peek().Span, "expected 'let', 'if', or 'for' after 'comptime'")
		return nil
	case lexer.KwReturn:
		tok := p.advance()
		var val ast.Expr
		if !p.check(lexer.OpSemi) && !p.check(lexer.OpRBrace) {
			val = p.parseExpr()
		}
		p.accept(lexer.OpSemi)
		return &ast.ReturnStmt{Base: ast.Base{S: p.spanFrom(tok)}, Value: val}
	case lexer.KwBreak:
		tok := p.advance()
		var val ast.Expr
		if !p.check(lexer.OpSemi) && !p.check(lexer.OpRBrace) {
			val = p.parseExpr()
		}
		p.accept(lexer.OpSemi)
		return &ast.BreakStmt{Base: ast.Base{S: p.spanFrom(tok)}, Value: val}
	case lexer.KwContinue:
		tok := p.advance()
		p.accept(lexer.OpSemi)
		return &ast.ContinueStmt{Base: ast.Base{S: p.spanFrom(tok)}}
	case lexer.KwWhile:
		return p.parseWhile()
	case lexer.KwLoop:
		return p.parseLoop()
	case lexer.KwFor:
		return p.parseFor()
	case lexer.KwIf:
		return p.parseIfStmt()
	case lexer.KwMatch:
		return p.parseMatchStmt()
	case lexer.OpLBrace:
		// Bare block as a statement
		blk := p.parseBlock()
		return blk
	}
	// Expression statement (possibly assignment)
	return p.parseExprStmt()
}

func (p *Parser) parseLet() *ast.LetStmt {
	startTok := p.expect(lexer.KwLet, "'let'")
	ls := &ast.LetStmt{}
	isMut := false
	if p.accept(lexer.KwMut) {
		isMut = true
	}
	ls.IsMut = isMut
	pat := p.parsePattern()
	ls.Pattern = pat
	if p.accept(lexer.OpColon) {
		ls.Type = p.parseType()
	}
	if p.accept(lexer.OpAssign) {
		ls.Init = p.parseExpr()
	}
	p.accept(lexer.OpSemi)
	ls.S = p.spanFrom(startTok)
	return ls
}

func (p *Parser) parseWhile() *ast.WhileStmt {
	startTok := p.expect(lexer.KwWhile, "'while'")
	cond := p.parseExpr()
	body := p.parseBlock()
	return &ast.WhileStmt{Base: ast.Base{S: p.spanFrom(startTok)}, Cond: cond, Body: body}
}

func (p *Parser) parseLoop() *ast.LoopStmt {
	startTok := p.expect(lexer.KwLoop, "'loop'")
	body := p.parseBlock()
	return &ast.LoopStmt{Base: ast.Base{S: p.spanFrom(startTok)}, Body: body}
}

func (p *Parser) parseFor() *ast.ForStmt {
	startTok := p.expect(lexer.KwFor, "'for'")
	pat := p.parsePattern()
	p.expect(lexer.KwIn, "'in'")
	iter := p.parseExpr()
	body := p.parseBlock()
	return &ast.ForStmt{Base: ast.Base{S: p.spanFrom(startTok)}, Pattern: pat, Iter: iter, Body: body}
}

// parseForExpr parses a `for` in *expression* position and yields the
// collecting form: `let doubled = for x in scores { x * 2 }` produces one
// element per iteration. The grammar is the statement's, so the two spellings
// cannot drift apart; only the node differs, and that is what tells the checker
// the body values are consumed rather than discarded.
func (p *Parser) parseForExpr() *ast.ForExpr {
	fs := p.parseFor()
	return &ast.ForExpr{Base: fs.Base, Pattern: fs.Pattern, Iter: fs.Iter, Body: fs.Body}
}

func (p *Parser) parseIfStmt() *ast.IfStmt {
	return p.parseIfLike(lexer.KwIf)
}

// parseIfExpr parses `if` where an *expression* is expected (`let x = if ...`,
// `return if ...`, an argument, a match arm, ...) and yields the equivalent
// value expression instead of a statement.
//
// The statement form is still produced in statement position (parseStatement
// dispatches on `if` before any expression is parsed), so a bare
// `if c { ... }` in a body stays a statement and keeps discarding its value.
// In value position, though, the if's value *is* consumed, so the parser has to
// hand the checker a node that can produce one: before this, the statement was
// wrapped in a synthetic block, so `let x: i32 = if c { 1 } else { 2 }` was
// typed `()` and reported the useless `cannot assign () to i32`.
func (p *Parser) parseIfExpr() *ast.IfExpr {
	return ifExprFromStmt(p.parseIfStmt())
}

// ifExprFromStmt rewrites a parsed if statement as an if *expression*. An
// `else if` chain is folded into the else block's trailing expression, which is
// exactly how the checker already represents a block whose value is an if
// (checkBlockExpecting gives a block's trailing expression the block's declared
// type), so the chain keeps producing a single value.
func ifExprFromStmt(is *ast.IfStmt) *ast.IfExpr {
	ie := &ast.IfExpr{Base: is.Base, Cond: is.Cond, Then: is.Then}
	switch e := is.Else.(type) {
	case *ast.Block:
		ie.Else = e
	case *ast.IfStmt:
		ie.Else = &ast.Block{
			Base:  ast.Base{S: e.S},
			Stmts: []ast.Stmt{&ast.ExprStmt{Base: ast.Base{S: e.S}, X: ifExprFromStmt(e)}},
		}
	}
	return ie
}

// parseIfLike handles both `if` (statement) and `if` (expression); for the
// statement form we just wrap a block, for the expression form the parser
// returns it as an expression when called from parsePrimary.
func (p *Parser) parseIfLike(_ lexer.TokenKind) *ast.IfStmt {
	startTok := p.expect(lexer.KwIf, "'if'")
	cond := p.parseExpr()
	then := p.parseBlock()
	var els ast.Stmt
	if p.accept(lexer.KwElse) {
		if p.check(lexer.KwIf) {
			els = p.parseIfStmt()
		} else if p.check(lexer.OpLBrace) {
			els = p.parseBlock()
		} else {
			p.errorf(diagnostics.EParse014, p.peek().Span, "expected 'if' or '{' after 'else'")
		}
	}
	return &ast.IfStmt{Base: ast.Base{S: p.spanFrom(startTok)}, Cond: cond, Then: then, Else: els}
}

func (p *Parser) parseMatchStmt() *ast.MatchStmt {
	startTok := p.expect(lexer.KwMatch, "'match'")
	scrut := p.parseExpr()
	p.expect(lexer.OpLBrace, "'{'")
	ms := &ast.MatchStmt{Base: ast.Base{S: p.spanFrom(startTok)}, Scrutinee: scrut}
	for !p.check(lexer.OpRBrace) && !p.atEnd() {
		arm := p.parseMatchArm()
		ms.Arms = append(ms.Arms, arm)
		if !p.accept(lexer.OpComma) {
			if p.check(lexer.OpRBrace) {
				break
			}
		}
	}
	p.expect(lexer.OpRBrace, "'}'")
	return ms
}

func (p *Parser) parseMatchArm() ast.MatchArm {
	start := p.peek().Span
	pat := p.parsePattern()
	// or-pattern
	for p.accept(lexer.OpOr) {
		alt := p.parsePattern()
		pat = &ast.OrPattern{Base: ast.Base{S: diagnostics.Span{Start: pat.Span().Start, End: alt.Span().End}}, Alts: []ast.Pattern{pat, alt}}
	}
	var guard ast.Expr
	if p.accept(lexer.KwIf) {
		guard = p.parseExpr()
	}
	p.expect(lexer.OpFatArrow, "'=>'")
	var body *ast.Block
	if p.check(lexer.OpLBrace) {
		body = p.parseBlock()
	} else if p.check(lexer.KwReturn) || p.check(lexer.KwBreak) || p.check(lexer.KwContinue) {
		// Statement arm: parse one statement and wrap it in a block
		stmt := p.parseStmt()
		body = &ast.Block{Base: ast.Base{S: stmt.Span()}, Stmts: []ast.Stmt{stmt}}
	} else {
		// Single expression arm: wrap in a block
		ex := p.parseExpr()
		body = &ast.Block{Base: ast.Base{S: ex.Span()}, Stmts: []ast.Stmt{&ast.ExprStmt{Base: ast.Base{S: ex.Span()}, X: ex, Semi: false}}}
	}
	return ast.MatchArm{Span: diagnostics.Span{Start: start.Start, End: body.S.End}, Pattern: pat, Guard: guard, Body: body}
}

func isAssignOp(k lexer.TokenKind) bool {
	switch k {
	case lexer.OpAssign, lexer.OpPlusEq, lexer.OpMinusEq, lexer.OpStarEq, lexer.OpSlashEq,
		lexer.OpPercentEq, lexer.OpAndEq, lexer.OpOrEq, lexer.OpCaretEq, lexer.OpShlEq, lexer.OpShrEq:
		return true
	}
	return false
}

func assignOpName(k lexer.TokenKind) string {
	switch k {
	case lexer.OpAssign:
		return "="
	case lexer.OpPlusEq:
		return "+="
	case lexer.OpMinusEq:
		return "-="
	case lexer.OpStarEq:
		return "*="
	case lexer.OpSlashEq:
		return "/="
	case lexer.OpPercentEq:
		return "%="
	case lexer.OpAndEq:
		return "&="
	case lexer.OpOrEq:
		return "|="
	case lexer.OpCaretEq:
		return "^="
	case lexer.OpShlEq:
		return "<<="
	case lexer.OpShrEq:
		return ">>="
	}
	return "="
}

// ---- Patterns ----

func (p *Parser) parsePattern() ast.Pattern {
	startTok := p.peek()
	pat := p.parsePatternAtom()
	// Or-pattern: a | b | c
	if p.check(lexer.OpOr) {
		alts := []ast.Pattern{pat}
		for p.accept(lexer.OpOr) {
			alts = append(alts, p.parsePatternAtom())
		}
		s := diagnostics.Span{Start: startTok.Span.Start, End: p.peek().Span.Start}
		return &ast.OrPattern{Base: ast.Base{S: s}, Alts: alts}
	}
	return pat
}

// parsePatternTypeArgs parses a `[T, U, ...]` type-argument list in a pattern
// (the turbofish of `Shape::Circle[i32](r)`). A pattern has no indexing, so the
// caller only reaches this when the current token is `[`. Type arguments and
// comptime values are accepted and kept apart exactly as on an Ident turbofish.
func (p *Parser) parsePatternTypeArgs() ([]ast.Type, []ast.TurbofishArg) {
	p.expect(lexer.OpLBracket, "'['")
	var args []ast.Type
	var raw []ast.TurbofishArg
	for !p.check(lexer.OpRBracket) && !p.atEnd() {
		argTok := p.peek()
		if p.check(lexer.TokenIntLit) || p.check(lexer.TokenBoolLit) || p.check(lexer.TokenStringLit) || p.check(lexer.OpMinus) {
			valExpr := p.parseExpr()
			raw = append(raw, ast.TurbofishArg{Span: argTok.Span, IsType: false, Expr: valExpr})
		} else {
			ty := p.parseType()
			if ty == nil {
				break
			}
			args = append(args, ty)
			raw = append(raw, ast.TurbofishArg{Span: argTok.Span, IsType: true, Type: ty})
		}
		if !p.accept(lexer.OpComma) {
			break
		}
	}
	p.expect(lexer.OpRBracket, "']'")
	return args, raw
}

func (p *Parser) parsePatternAtom() ast.Pattern {
	startTok := p.peek()
	switch p.peek().Kind {
	case lexer.OpUnderscore:
		p.advance()
		return &ast.WildPattern{Base: ast.Base{S: p.spanFrom(startTok)}}
	case lexer.TokenIntLit:
		lit := p.parseLit()
		if il, ok := lit.(*ast.IntLit); ok {
			return &ast.LitPattern{Base: ast.Base{S: il.S}, Value: il}
		}
	case lexer.TokenBoolLit:
		lit := p.parseLit()
		if bl, ok := lit.(*ast.BoolLit); ok {
			return &ast.LitPattern{Base: ast.Base{S: bl.S}, Value: bl}
		}
	case lexer.TokenStringLit:
		lit := p.parseLit()
		if sl, ok := lit.(*ast.StringLit); ok {
			return &ast.LitPattern{Base: ast.Base{S: sl.S}, Value: sl}
		}
	case lexer.OpAnd:
		// &pattern (reference pattern) - treat as inner pattern
		p.advance()
		inner := p.parsePatternAtom()
		return inner
	case lexer.OpLParen:
		// Tuple pattern, optionally with a `..` rest element: `(a, b)`,
		// `(first, ..)`, `(.., last)`, `(a, .., b)`, `(..)`.
		p.advance()
		tp := &ast.TuplePattern{Base: ast.Base{S: p.spanFrom(startTok)}, RestIndex: -1}
		for !p.check(lexer.OpRParen) && !p.atEnd() {
			if p.check(lexer.OpDotDot) {
				restTok := p.advance()
				if tp.HasRest {
					p.errorf(diagnostics.EParse004, restTok.Span, "a tuple pattern may contain at most one `..` rest element")
				} else {
					tp.HasRest = true
					tp.RestIndex = len(tp.Subs)
					// A tuple's `..` stands for fields the pattern does not name,
					// and those fields may have different types, so there is no
					// single type a name could have. Naming one used to fail with
					// a bare "expected ')', found IDENT", which says nothing about
					// what to write instead.
					if p.check(lexer.TokenIdent) {
						nameTok := p.advance()
						p.errorf(diagnostics.EUnpackRest, nameTok.Span,
							"a tuple pattern's `..` cannot bind a name: the remaining fields may have different types, so bind them by position, or use a sequence pattern `[head, ..tail]`")
					}
				}
			} else {
				tp.Subs = append(tp.Subs, p.parsePattern())
			}
			if !p.accept(lexer.OpComma) {
				break
			}
		}
		p.expect(lexer.OpRParen, "')'")
		return tp
	case lexer.OpLBracket:
		// Array pattern: `[a, b]`, `[head, ..tail]`, `[..]`. This is the
		// sequence spelling of a tuple pattern, so it records the rest
		// position the same way; `let [a, b] = xs` destructures an array, a
		// slice or a `Vec` by position (PRD p2-05).
		p.advance()
		ap := &ast.ArrayPattern{Base: ast.Base{S: p.spanFrom(startTok)}, RestIndex: -1}
		for !p.check(lexer.OpRBracket) && !p.atEnd() {
			if p.check(lexer.OpDotDot) {
				restTok := p.advance()
				if ap.HasRest {
					p.errorf(diagnostics.EParse004, restTok.Span, "an array pattern may contain at most one `..` rest element")
				} else {
					ap.HasRest = true
					ap.RestIndex = len(ap.Subs)
					// An optional name binds the rest: `[head, ..tail]` binds
					// `tail` to the remaining elements as a `&[T]` view.
					if p.check(lexer.TokenIdent) {
						ap.RestName = p.advance().Value
					}
				}
			} else {
				ap.Subs = append(ap.Subs, p.parsePattern())
			}
			if !p.accept(lexer.OpComma) {
				break
			}
		}
		p.expect(lexer.OpRBracket, "']'")
		return ap
	case lexer.OpDotDot:
		// A `..` outside a tuple/array/enum payload pattern has no elements to
		// stand for. Name the supported spellings instead of falling into
		// the generic "expected pattern, found ..".
		p.errorf(diagnostics.EParse002, startTok.Span, "`..` rest pattern is only allowed inside a tuple, array or enum-variant pattern, e.g. `(first, ..)`")
		p.advance()
		return &ast.WildPattern{Base: ast.Base{S: p.spanFrom(startTok)}}
	case lexer.TokenIdent, lexer.KwNova:
		// Could be: identifier, path::Enum::Variant, or struct pattern
		headTok := p.peek()
		path := []string{p.advance().Value}
		p.rejectPathPrefix(path[0], headTok.Span)
		// Optional turbofish on a path segment, e.g. `Shape::Circle[i32](r)`,
		// `Maybe[i32]::Just(x)` or the payload-less `Shape::Point[i32]`.
		// A pattern contains no indexing, so a `[` after a path segment is
		// unambiguously a type-argument list and needs no lookahead.
		var turbofishArgs []ast.Type
		var rawTurbofishArgs []ast.TurbofishArg
		if p.check(lexer.OpLBracket) {
			turbofishArgs, rawTurbofishArgs = p.parsePatternTypeArgs()
		}
		for p.accept(lexer.OpDoubleColon) {
			tok := p.expect(lexer.TokenIdent, "pattern path segment")
			path = append(path, tok.Value)
			if p.check(lexer.OpLBracket) {
				turbofishArgs, rawTurbofishArgs = p.parsePatternTypeArgs()
			}
		}
		// Tuple variant: Path(T, U, ...), with an optional `..` rest element.
		if p.check(lexer.OpLParen) {
			p.advance()
			ep := &ast.EnumPattern{Base: ast.Base{S: p.spanFrom(startTok)}, Path: path, HasParen: true, RestIndex: -1,
				TurbofishTypeArgs: turbofishArgs, TurbofishArgs: rawTurbofishArgs}
			for !p.check(lexer.OpRParen) && !p.atEnd() {
				if p.check(lexer.OpDotDot) {
					restTok := p.advance()
					if ep.HasRest {
						p.errorf(diagnostics.EParse005, restTok.Span, "an enum payload pattern may contain at most one `..` rest element")
					} else {
						ep.HasRest = true
						ep.RestIndex = len(ep.Subs)
					}
				} else {
					ep.Subs = append(ep.Subs, p.parsePattern())
				}
				if !p.accept(lexer.OpComma) {
					break
				}
			}
			p.expect(lexer.OpRParen, "')'")
			return ep
		}
		// Struct pattern: Path { x: pat, y, .. }
		if p.check(lexer.OpLBrace) {
			p.advance()
			sp := &ast.StructPattern{Base: ast.Base{S: p.spanFrom(startTok)}, Path: path}
			for !p.check(lexer.OpRBrace) && !p.atEnd() {
				if p.accept(lexer.OpDotDot) {
					sp.HasRest = true
					break
				}
				fStart := p.peek()
				name := p.expect(lexer.TokenIdent, "field name").Value
				if p.accept(lexer.OpColon) {
					sub := p.parsePattern()
					sp.Fields = append(sp.Fields, ast.StructPatternField{Span: fStart.Span, Name: name, Sub: sub})
				} else {
					// shorthand: name binds to ident of same name
					sp.Fields = append(sp.Fields, ast.StructPatternField{Span: fStart.Span, Name: name, IsShorthand: true})
				}
				if !p.accept(lexer.OpComma) {
					break
				}
			}
			p.expect(lexer.OpRBrace, "'}'")
			return sp
		}
		// Bare identifier (last path segment). A turbofish here has no variant
		// to attach to, so point at the supported spelling instead of silently
		// dropping the type arguments.
		if len(path) == 1 {
			if len(rawTurbofishArgs) > 0 {
				p.errorf(diagnostics.EParse024, startTok.Span, "type arguments in a pattern must follow an enum variant, e.g. `Enum::Variant[T]`")
			}
			return &ast.IdentPattern{Base: ast.Base{S: p.spanFrom(startTok)}, Name: path[0]}
		}
		// Path::Variant without args - treat as enum pattern
		return &ast.EnumPattern{Base: ast.Base{S: p.spanFrom(startTok)}, Path: path, IsUnit: true, HasParen: false,
			TurbofishTypeArgs: turbofishArgs, TurbofishArgs: rawTurbofishArgs}
	}
	p.errorf(diagnostics.EParse020, p.peek().Span, "expected pattern, found %s", p.peek().Kind)
	p.advance()
	return &ast.WildPattern{Base: ast.Base{S: p.spanFrom(startTok)}}
}

// ---- Synchronization ----

func (p *Parser) synchronize() {
	for !p.atEnd() {
		switch p.peek().Kind {
		case lexer.OpSemi:
			p.advance()
			return
		case lexer.KwFn, lexer.KwStruct, lexer.KwEnum, lexer.KwTrait, lexer.KwImpl,
			lexer.KwConst, lexer.KwStatic, lexer.KwType, lexer.KwMod, lexer.KwUse,
			lexer.OpRBrace:
			return
		}
		p.advance()
	}
}

// parseComptimeIf parses a comptime if statement: `comptime if cond { ... }`.
// The 'comptime' and 'if' keywords have already been consumed by the caller.
// Actually, the caller consumed 'comptime' but NOT 'if' — let me check.
// Wait — the caller (parseStmt) consumed 'comptime' and checked for 'if'.
// So 'if' is NOT yet consumed when parseComptimeIf is called.
func (p *Parser) parseComptimeIf() ast.Stmt {
	startTok := p.expect(lexer.KwIf, "'if'") // consume 'if'
	cond := p.parseExpr()
	thenBlock := p.parseBlock()
	var els ast.Stmt
	if p.accept(lexer.KwElse) {
		if p.check(lexer.KwIf) {
			els = p.parseComptimeIf()
		} else {
			els = p.parseBlock()
		}
	}
	return &ast.ComptimeIfStmt{
		Base: ast.Base{S: p.spanFrom(startTok)},
		Cond: cond,
		Then: thenBlock,
		Else: els,
	}
}

// parseComptimeFor parses a comptime for loop: `comptime for i in lo..hi { ... }`.
// The 'comptime' keyword has been consumed; 'for' is NOT yet consumed.
func (p *Parser) parseComptimeFor() ast.Stmt {
	startTok := p.expect(lexer.KwFor, "'for'") // consume 'for'
	nameTok := p.expect(lexer.TokenIdent, "loop variable name")
	p.expect(lexer.KwIn, "'in'")
	// Parse the range expression. The parser's parseRange handles
	// `lo..hi` as a RangeExpr.
	rangeExpr := p.parseExpr()
	var lo, hi, step ast.Expr
	if re, ok := rangeExpr.(*ast.RangeExpr); ok {
		lo = re.Lo
		hi = re.Hi
		step = re.Step
	} else {
		// Single expression: treat as 0..expr
		lo = &ast.IntLit{Value: 0}
		hi = rangeExpr
	}
	body := p.parseBlock()
	return &ast.ComptimeForStmt{
		Base:    ast.Base{S: p.spanFrom(startTok)},
		VarName: nameTok.Value,
		Lo:      lo,
		Hi:      hi,
		Step:    step,
		Body:    body,
	}
}
