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
	case lexer.KwTry:
		// `try` is the same node in both positions (see ast.TryCatch).
		return p.parseTryCatch()
	case lexer.KwWith:
		return p.parseWith()
	case lexer.KwAsync:
		// `async with` is diagnosed rather than left to the expression parser,
		// which would report a syntax error at `with` (PRD p3-09 E-WITH-ASYNC).
		if p.peekN(1).Kind == lexer.KwWith {
			return p.parseAsyncWith()
		}
		return p.parseExprStmt()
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

func (p *Parser) parseWhile() ast.Stmt {
	if p.checkLetSugar() {
		return p.parseWhileLet()
	}
	return p.parsePlainWhile()
}

func (p *Parser) parsePlainWhile() *ast.WhileStmt {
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

// parseIfStmt parses an `if` in statement position. Both spellings are
// accepted: the boolean `if condition { .. }` and the destructuring
// `if let pattern = scrutinee { .. }`, which desugars into the match it means
// (see parseIfLet).
func (p *Parser) parseIfStmt() ast.Stmt {
	if p.checkLetSugar() {
		return p.parseIfLetStmt()
	}
	return p.parsePlainIfStmt()
}

func (p *Parser) parsePlainIfStmt() *ast.IfStmt {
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
//
// The `if let` spelling yields a match expression, because that is the value
// expression it stands for; an `if let` used as a value therefore needs its
// `else`, exactly as it does in Rust, and without one the arms' types disagree
// instead of yielding a silent `()`.
func (p *Parser) parseIfExpr() ast.Expr {
	if p.checkLetSugar() {
		return p.parseIfLetExpr()
	}
	return p.parsePlainIfExpr()
}

func (p *Parser) parsePlainIfExpr() *ast.IfExpr {
	return ifExprFromStmt(p.parsePlainIfStmt())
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
	case *ast.MatchStmt:
		// `else if let ...`: the destructuring spelling is a match, so the else
		// block's trailing statement is that match. A trailing match statement
		// already delivers its block's value (see the checker's block
		// lowering), so no wrapper beyond the block is needed.
		ie.Else = &ast.Block{Base: ast.Base{S: e.S}, Stmts: []ast.Stmt{e}}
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

// ---- `if let` and `while let` ----
//
// Both spellings are sugar, and they are desugared here, while they are parsed,
// into the nodes the rest of the compiler already understands:
//
//	if let pattern = scrutinee [if guard] { body } [else { other }]
//	  =>  match scrutinee { pattern [if guard] => body, _ => other }
//
//	while let pattern = scrutinee [if guard] { body }
//	  =>  loop { match scrutinee { pattern [if guard] => body, _ => break } }
//
// Desugaring at the point of the parse is what keeps the sugar honest: bindings,
// guards, refutability, ownership, exhaustiveness and lowering are decided by
// one implementation - the matcher's - so an `if let` cannot behave differently
// from the `match` it stands for, and every future pattern form is available to
// it for free. The scrutinee stays a single expression node, so it is evaluated
// exactly once, and the bindings live in the arm's body block, so they end with
// it. Each desugaring keeps the source spans of the syntax it came from, which
// is what makes a diagnostic point at the user's `else` rather than at a
// synthesized node (see ast.ArmOrigin for the arms the compiler contributes).

// checkLetSugar reports whether the current keyword (`if` or `while`) is
// followed by `let`, i.e. whether this is the destructuring spelling.
func (p *Parser) checkLetSugar() bool {
	if !p.check(lexer.KwIf) && !p.check(lexer.KwWhile) {
		return false
	}
	return p.peekN(1).Kind == lexer.KwLet
}

// letSugarHead is the part both spellings share: `let pattern = scrutinee
// [if guard] { body }`, with the leading keyword still unconsumed.
type letSugarHead struct {
	pattern   ast.Pattern
	guard     ast.Expr
	scrutinee ast.Expr
	body      *ast.Block
}

// parseLetSugarHead parses the shared head of the sugar, leaving the current
// token on the binding block's `{`.
func (p *Parser) parseLetSugarHead() letSugarHead {
	p.expect(lexer.KwLet, "'let'")
	h := letSugarHead{pattern: p.parsePattern()}
	p.expect(lexer.OpAssign, "'='")
	h.scrutinee = p.parseExpr()
	if p.accept(lexer.KwIf) {
		h.guard = p.parseExpr()
	}
	h.body = p.parseBlock()
	return h
}

// letSugarArms builds the arm list the sugar stands for: the user's pattern
// first, then one total arm for the failure path. Writing the wildcard arm even
// when the user wrote no `else` is what makes the match exhaustive for the
// compiler; `origin` is what keeps the exhaustiveness checker quiet about an arm
// no one wrote.
func letSugarArms(h letSugarHead, fail *ast.Block, origin ast.ArmOrigin) []ast.MatchArm {
	return []ast.MatchArm{
		{
			Span:    diagnostics.Span{Start: h.pattern.Span().Start, End: h.body.S.End},
			Pattern: h.pattern,
			Guard:   h.guard,
			Body:    h.body,
		},
		{
			Span:    fail.S,
			Pattern: &ast.WildPattern{Base: ast.Base{S: fail.S}},
			Body:    fail,
			Origin:  origin,
		},
	}
}

// parseIfLetParts parses `if let pattern = scrutinee [if guard] { body }
// [else ..]` and returns the pieces of the match both statement and expression
// position need, so the two spellings cannot drift apart.
func (p *Parser) parseIfLetParts(keyword lexer.Token) (scrutinee ast.Expr, arms []ast.MatchArm, span diagnostics.Span) {
	h := p.parseLetSugarHead()
	fail, origin := p.parseLetElseBranch(h.body)
	return h.scrutinee, letSugarArms(h, fail, origin), p.spanFrom(keyword)
}

// parseLetElseBranch parses the failure arm of an `if let`: the `else` the user
// wrote, or the empty block that stands in for a missing one.
//
// The `else` may be a block or a nested conditional of either spelling (an `if`
// or an `if let`). A nested conditional becomes the else block's value, so a
// chain yields the value of the branch that ran - the same treatment the plain
// `if` chain gets.
func (p *Parser) parseLetElseBranch(then *ast.Block) (*ast.Block, ast.ArmOrigin) {
	if !p.accept(lexer.KwElse) {
		return &ast.Block{Base: ast.Base{S: then.S}}, ast.ArmLetFallthrough
	}
	if p.check(lexer.KwIf) {
		inner := p.parseIfStmt()
		return &ast.Block{Base: ast.Base{S: inner.Span()}, Stmts: []ast.Stmt{asBlockValue(inner)}}, ast.ArmLetElse
	}
	if p.check(lexer.OpLBrace) {
		return p.parseBlock(), ast.ArmLetElse
	}
	p.errorf(diagnostics.EParse014, p.peek().Span, "expected 'if' or '{' after 'else'")
	return &ast.Block{Base: ast.Base{S: then.S}}, ast.ArmLetFallthrough
}

// asBlockValue wraps a statement so that a block holding only it delivers its
// value: an `if` has to be its expression form to do that, and a desugared
// `if let` is already a match, whose trailing-statement promotion the checker
// performs on its own.
func asBlockValue(s ast.Stmt) ast.Stmt {
	if is, ok := s.(*ast.IfStmt); ok {
		return &ast.ExprStmt{Base: ast.Base{S: is.S}, X: ifExprFromStmt(is)}
	}
	return s
}

// parseIfLetStmt parses `if let` in statement position. The value of the match
// is discarded, exactly as a bare `match` statement's is.
func (p *Parser) parseIfLetStmt() *ast.MatchStmt {
	startTok := p.expect(lexer.KwIf, "'if'")
	scrut, arms, span := p.parseIfLetParts(startTok)
	return &ast.MatchStmt{Base: ast.Base{S: span}, Scrutinee: scrut, Arms: arms}
}

// parseIfLetExpr parses `if let` where a value is expected. Both branches are
// then consumed, so an `if let` in this position needs its `else`.
func (p *Parser) parseIfLetExpr() *ast.MatchExpr {
	startTok := p.expect(lexer.KwIf, "'if'")
	scrut, arms, span := p.parseIfLetParts(startTok)
	return &ast.MatchExpr{Base: ast.Base{S: span}, Scrutinee: scrut, Arms: arms}
}

// parseWhileLet parses `while let pattern = scrutinee [if guard] { body }` as
// the loop it stands for: repeat until the pattern fails. The scrutinee sits
// inside the loop body, so it is evaluated once per iteration - the property
// `while let` is for, and the reason the sugar cannot be written as a `while`
// whose condition tests a binding.
func (p *Parser) parseWhileLet() *ast.LoopStmt {
	startTok := p.expect(lexer.KwWhile, "'while'")
	scrut, arms, span := p.parseIfLetParts(startTok)
	// The failure arm leaves the loop instead of delivering a value, so an
	// exhausted scrutinee terminates the loop and the body runs once per match.
	arms[len(arms)-1].Body = &ast.Block{
		Base:  ast.Base{S: startTok.Span},
		Stmts: []ast.Stmt{&ast.BreakStmt{Base: ast.Base{S: startTok.Span}}},
	}
	ms := &ast.MatchStmt{Base: ast.Base{S: span}, Scrutinee: scrut, Arms: arms}
	return &ast.LoopStmt{Base: ast.Base{S: span}, Body: &ast.Block{Base: ast.Base{S: startTok.Span}, Stmts: []ast.Stmt{ms}}}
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
			// `_` is the wildcard, not a variable whose name happens to be an
			// underscore. The lexer folds it into the identifier token
			// (isIdentStart('_') is true, so the OpUnderscore case below never
			// sees it), which left the pattern as a plain IdentPattern named
			// `_`. Sema then defined a local of that name and recorded it as a
			// *binding*, so an or-pattern whose alternatives wrote `_` was
			// rejected for binding different names:
			//
			//     None | Some(_) => fallback()   // error[E-PAT-OR]
			//
			// which is PRD p2-09 section 7's own example. Marking the pattern
			// wild here rather than in sema keeps the AST truthful: every pass
			// that asks whether a pattern binds something (sema's checkPattern,
			// the hygiene walker in pkg/meta, the or-pattern binding comparison)
			// agrees, at any nesting depth, wherever `_` appears - in an arm, in
			// a `let`, inside a payload.
			return &ast.IdentPattern{Base: ast.Base{S: p.spanFrom(startTok)}, Name: path[0], IsWild: path[0] == "_"}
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
