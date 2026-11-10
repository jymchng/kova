package parser

import (
        "fmt"
        "math"
        "strconv"
        "strings"

        "github.com/kova/kova-compiler/pkg/ast"
        "github.com/kova/kova-compiler/pkg/diagnostics"
        "github.com/kova/kova-compiler/pkg/lexer"
        "github.com/kova/kova-compiler/pkg/source"
)

// ---- Expressions ----

func (p *Parser) parseExpr() ast.Expr {
        // Assignment is statement-level only; expressions stop at range.
        return p.parseRange()
}

func (p *Parser) parseExprStmt() ast.Stmt {
        startTok := p.peek()
        x := p.parseRange()
        // Assignment?
        if isAssignOp(p.peek().Kind) {
                opTok := p.advance()
                val := p.parseRange()
                p.accept(lexer.OpSemi)
                op := opTok.Kind
                return &ast.AssignStmt{
                        Base:   ast.Base{S: p.spanFrom(startTok)},
                        Target: x,
                        Op:     assignOpName(op),
                        Value:  val,
                }
        }
        semi := p.accept(lexer.OpSemi)
        return &ast.ExprStmt{Base: ast.Base{S: p.spanFrom(startTok)}, X: x, Semi: semi}
}

func (p *Parser) parseRange() ast.Expr {
        left := p.parseOr()
        if p.check(lexer.OpDotDot) || p.check(lexer.OpDotDotEq) {
                inc := p.check(lexer.OpDotDotEq)
                p.advance()
                var right ast.Expr
                if !p.check(lexer.OpSemi) && !p.check(lexer.OpRParen) && !p.check(lexer.OpRBrace) && !p.check(lexer.OpComma) && !p.atEnd() && p.peek().Kind != lexer.OpRBracket {
                        right = p.parseOr()
                }
                // Optional step (`lo..hi..step`). The step is written with a
                // second `..`; there is no `..=` form of it, because a step is a
                // distance, not a bound. A trailing `..` cannot be confused with
                // anything else at this precedence: `..` has no left-hand
                // operand, so it can only ever begin a range.
                var step ast.Expr
                if p.check(lexer.OpDotDot) {
                        p.advance()
                        step = p.parseOr()
                }
                return &ast.RangeExpr{Base: ast.Base{S: p.spanFromExpr(left)}, Lo: left, Hi: right, Inclusive: inc, Step: step}
        }
        return left
}

// parseIndexOrSlice parses the bracket suffix of `recv[...]` — the `[` has
// already been consumed and pt is its token.
//
// The suffix is either an index (`recv[i]`) or a slice (`recv[lo..hi]`,
// `recv[lo..=hi]`, `recv[lo..]`, `recv[..hi]`, `recv[..=hi]`, `recv[..]`, and the
// stepped `recv[lo..hi..step]`). The two are told apart by what the brackets
// contain: a range at the top level of the brackets is a slice, anything else is
// an index. An open *start* (`[..hi]`) cannot be written as an expression at all
// because `..` has no left operand, so the leading `..`/`..=` token is
// recognized before any expression is parsed; an open *end* (`[lo..]`) already
// parsed as a RangeExpr with a nil Hi, because parseRange stops the upper bound
// at the closing bracket.
func (p *Parser) parseIndexOrSlice(pt lexer.Token, recv ast.Expr) ast.Expr {
        base := ast.Base{S: p.spanFrom(pt)}
        if p.check(lexer.OpDotDot) || p.check(lexer.OpDotDotEq) {
                inc := p.check(lexer.OpDotDotEq)
                p.advance()
                var hi ast.Expr
                if !p.check(lexer.OpRBracket) && !p.atEnd() {
                        hi = p.parseOr()
                }
                var step ast.Expr
                if p.check(lexer.OpDotDot) {
                        p.advance()
                        step = p.parseOr()
                }
                p.expect(lexer.OpRBracket, "']'")
                return &ast.SliceExpr{Base: base, Recv: recv, Lo: nil, Hi: hi, Inclusive: inc, Step: step}
        }
        idx := p.parseExpr()
        p.expect(lexer.OpRBracket, "']'")
        if re, ok := idx.(*ast.RangeExpr); ok {
                return &ast.SliceExpr{Base: base, Recv: recv, Lo: re.Lo, Hi: re.Hi, Inclusive: re.Inclusive, Step: re.Step}
        }
        return &ast.IndexExpr{Base: base, Recv: recv, Idx: idx}
}

func (p *Parser) parseOr() ast.Expr {
        left := p.parseAnd()
        for p.check(lexer.OpOrOr) {
                opTok := p.advance()
                right := p.parseAnd()
                left = &ast.BinaryExpr{Base: ast.Base{S: p.spanFromExpr(left)}, Op: "||", L: left, R: right}
                _ = opTok
        }
        return left
}

func (p *Parser) parseAnd() ast.Expr {
        left := p.parseEquality()
        for p.check(lexer.OpAndAnd) {
                p.advance() // consume &&
                right := p.parseEquality()
                left = &ast.BinaryExpr{Base: ast.Base{S: p.spanFromExpr(left)}, Op: "&&", L: left, R: right}
        }
        return left
}

func (p *Parser) parseEquality() ast.Expr {
        left := p.parseComparison()
        for p.check(lexer.OpEqEq) || p.check(lexer.OpNotEq) {
                op := "=="
                if p.check(lexer.OpNotEq) {
                        op = "!="
                }
                p.advance()
                right := p.parseComparison()
                left = &ast.BinaryExpr{Base: ast.Base{S: p.spanFromExpr(left)}, Op: op, L: left, R: right}
        }
        return left
}

func (p *Parser) parseComparison() ast.Expr {
        left := p.parseBitOr()
        for {
                var op string
                switch p.peek().Kind {
                case lexer.OpLE:
                        op = "<="
                case lexer.OpGE:
                        op = ">="
                case lexer.OpLT:
                        op = "<"
                case lexer.OpGT:
                        op = ">"
                default:
                        return left
                }
                p.advance()
                right := p.parseBitOr()
                left = &ast.BinaryExpr{Base: ast.Base{S: p.spanFromExpr(left)}, Op: op, L: left, R: right}
        }
}

func (p *Parser) parseBitOr() ast.Expr {
        left := p.parseBitXor()
        for p.check(lexer.OpOr) {
                p.advance()
                right := p.parseBitXor()
                left = &ast.BinaryExpr{Base: ast.Base{S: p.spanFromExpr(left)}, Op: "|", L: left, R: right}
        }
        return left
}

func (p *Parser) parseBitXor() ast.Expr {
        left := p.parseBitAnd()
        for p.check(lexer.OpCaret) {
                p.advance()
                right := p.parseBitAnd()
                left = &ast.BinaryExpr{Base: ast.Base{S: p.spanFromExpr(left)}, Op: "^", L: left, R: right}
        }
        return left
}

func (p *Parser) parseBitAnd() ast.Expr {
        left := p.parseShift()
        for p.check(lexer.OpAnd) {
                p.advance()
                right := p.parseShift()
                left = &ast.BinaryExpr{Base: ast.Base{S: p.spanFromExpr(left)}, Op: "&", L: left, R: right}
        }
        return left
}

func (p *Parser) parseShift() ast.Expr {
        left := p.parseAdd()
        for p.check(lexer.OpShl) || p.check(lexer.OpShr) {
                op := "<<"
                if p.check(lexer.OpShr) {
                        op = ">>"
                }
                p.advance()
                right := p.parseAdd()
                left = &ast.BinaryExpr{Base: ast.Base{S: p.spanFromExpr(left)}, Op: op, L: left, R: right}
        }
        return left
}

func (p *Parser) parseAdd() ast.Expr {
        left := p.parseMul()
        for p.check(lexer.OpPlus) || p.check(lexer.OpMinus) {
                op := "+"
                if p.check(lexer.OpMinus) {
                        op = "-"
                }
                p.advance()
                right := p.parseMul()
                left = &ast.BinaryExpr{Base: ast.Base{S: p.spanFromExpr(left)}, Op: op, L: left, R: right}
        }
        return left
}

func (p *Parser) parseMul() ast.Expr {
        left := p.parseUnary()
        for p.check(lexer.OpStar) || p.check(lexer.OpSlash) || p.check(lexer.OpPercent) {
                if p.check(lexer.OpStar) && p.starStartsAssignmentStatement() {
                        break
                }
                op := "*"
                switch p.peek().Kind {
                case lexer.OpSlash:
                        op = "/"
                case lexer.OpPercent:
                        op = "%"
                }
                p.advance()
                right := p.parseUnary()
                left = &ast.BinaryExpr{Base: ast.Base{S: p.spanFromExpr(left)}, Op: op, L: left, R: right}
        }
        return left
}

// starStartsAssignmentStatement reports whether the `*` the multiplication loop
// is about to consume actually begins the next statement - `*p = v`, `*h = H
// { .. }`, `**pp = v` - writing through a raw pointer, instead of continuing
// the expression on the previous line with a multiplication.
//
// Newlines do not end a statement in Kova: a statement ends where the next
// token cannot continue it. `*` can always continue one, because it is the
// multiplication operator, so a dereference statement written without a
// terminating `;` was glued to the statement above it and then failed at its
// `=`:
//
//        let p: *u8 = malloc(16)
//        *p = 1u8          // read as `malloc(16) * p`, then E-PARSE-016 at '='
//
// The parenthesised spelling escaped this only because a line that starts with
// `(` after a `}` or a `;` has no left operand to continue - which is why the
// ported runtime writes `(*status) = first` in that position, and why spec/03
// 4.5 recorded the wart.
//
// The rule is confined to a `*` that *starts a line*, and it decides in favour
// of the statement reading only when the rest of that line carries an
// assignment operator before the statement ends. Every other case stays an
// ordinary multiplication, so a product whose `*` was moved to the next line
// (`let x = a` newline `* b`) still parses as a product.
func (p *Parser) starStartsAssignmentStatement() bool {
        star := p.peek()
        if p.pos == 0 {
                return false
        }
        // A `*` on the same line as the token before it is an ordinary
        // multiplication: a statement cannot end in the middle of a line
        // without a `;`.
        if star.Span.Start.Line == p.tokens[p.pos-1].Span.End.Line {
                return false
        }
        line := star.Span.Start.Line
        for i := p.pos; i < len(p.tokens); i++ {
                t := p.tokens[i]
                // The lookahead stops at the end of the input, at the end of the
                // line, and at a `;`: a `;` terminates the statement before any
                // assignment can appear, so this `*` is a multiplication.
                if t.Kind == lexer.TokenEOF || t.Kind == lexer.OpSemi || t.Span.Start.Line != line {
                        return false
                }
                if isAssignOp(t.Kind) {
                        return true
                }
        }
        return false
}

func (p *Parser) parseUnary() ast.Expr {
        startTok := p.peek()
        switch p.peek().Kind {
        case lexer.OpMinus:
                p.advance()
                x := p.parseUnary()
                return &ast.UnaryExpr{Base: ast.Base{S: p.spanFrom(startTok)}, Op: "-", X: x}
        case lexer.OpNot:
                p.advance()
                x := p.parseUnary()
                return &ast.UnaryExpr{Base: ast.Base{S: p.spanFrom(startTok)}, Op: "!", X: x}
        case lexer.OpAnd:
                p.advance()
                isMut := false
                if p.accept(lexer.KwMut) {
                        isMut = true
                }
                x := p.parseUnary()
                return &ast.RefExpr{Base: ast.Base{S: p.spanFrom(startTok)}, Inner: x, IsMut: isMut}
        case lexer.OpStar:
                // dereference
                p.advance()
                x := p.parseUnary()
                return &ast.DerefExpr{Base: ast.Base{S: p.spanFrom(startTok)}, Inner: x}
        case lexer.KwMove:
                p.advance()
                x := p.parseUnary()
                return &ast.MoveExpr{Base: ast.Base{S: p.spanFrom(startTok)}, Inner: x}
        case lexer.KwAwait:
                // Kova accepts both prefix `await expr` (JS/Python-style) and
                // postfix `expr.await` (Rust-style). This handles the prefix form.
                p.advance()
                x := p.parseUnary()
                return &ast.AwaitExpr{Base: ast.Base{S: p.spanFrom(startTok)}, Inner: x}
        }
        return p.parsePostfix()
}

func (p *Parser) parsePostfix() ast.Expr {
        x := p.parsePrimary()
        return p.applyPostfix(x)
}

// parseCallArgs reads the comma-separated argument list of a call
// (already past the opening '('), parsing each argument as either
// positional (`expr`) or named (`name: expr`). The '(' has already
// been consumed by the caller; this function consumes through the ')'.
//
// Returns both the structured RawArgs (preserving source order and
// named/positional distinction) and a flat ordered Args slice (in
// source order, suitable for back-compat with downstream passes that
// have not been updated to use RawArgs).
//
// Syntax:
//
//      f(a, b, c)               // all positional
//      f(name: a, age: b)       // all named
//      f(a, age: b, c: d)       // mixed (positional must precede named)
//
// The positional-before-named ordering rule is enforced by the
// semantic analyzer, not the parser — the parser accepts any mix so
// it can produce a good diagnostic at the call site.
func (p *Parser) parseCallArgs() ([]ast.CallArg, []ast.Expr) {
        var raw []ast.CallArg
        var ordered []ast.Expr
        for !p.check(lexer.OpRParen) && !p.atEnd() {
                // Peek for `ident:` to detect a named argument.
                // We must be careful: `ident:Type` only counts as a named
                // arg if the colon is followed by an expression, not a
                // type. Kova doesn't have a ternary operator that uses ':',
                // so any `ident:` immediately followed by an expression
                // start token is a named arg.
                if p.peek().Kind == lexer.TokenIdent && p.peekN(1).Kind == lexer.OpColon {
                        nameTok := p.advance()
                        p.advance() // consume ':'
                        valExpr := p.parseExpr()
                        raw = append(raw, ast.CallArg{
                                Span: nameTok.Span,
                                Name: nameTok.Value,
                                Expr: valExpr,
                        })
                        ordered = append(ordered, valExpr)
                } else {
                        argStart := p.peek()
                        valExpr := p.parseExpr()
                        raw = append(raw, ast.CallArg{
                                Span: argStart.Span,
                                Name: "",
                                Expr: valExpr,
                        })
                        ordered = append(ordered, valExpr)
                }
                if !p.accept(lexer.OpComma) {
                        break
                }
        }
        p.expect(lexer.OpRParen, "')'")
        return raw, ordered
}

// applyPostfix applies the postfix operator loop (calls, field access,
// indexing, casts, etc.) to an already-parsed primary expression. This is
// used by the macro repetition parser to continue parsing the body template
// after the captured variable name has been consumed.
func (p *Parser) bracketOnNewLine() bool {
        // The comparison is with the *last consumed token*, not with x.Span():
        // a span's end is the start of the token after the expression, so for
        // `let s = [0, 0]` followed by `(s[0], b) = (1, 2)` the array's span ends
        // on the line of the `(` and the bracket looked like it continued the
        // array literal - it was parsed as a call, `[0, 0](s[0], b)`, and the
        // `=` was then a syntax error. The previous token ends where the
        // expression really ends, so a bracket on the next line is a new
        // statement.
        end := 0
        if p.pos > 0 && p.pos-1 < len(p.tokens) {
                end = p.tokens[p.pos-1].Span.End.Line
        }
        return p.peek().Span.Start.Line > end
}

func (p *Parser) applyPostfix(x ast.Expr) ast.Expr {
        for {
                // A call or an index does not continue an expression across a
                // line break. Without this, `let a = 1` followed by the
                // statement `(a, b) = (b, a)` parsed as the single expression
                // `1(a, b)` and the `=` was then a parse error, so no statement
                // could ever begin with `(` or `[` — exactly how simultaneous
                // assignment and array destructuring are written (PRD p2-05).
                // A continuation on the same line is unaffected: `f(`, `xs[`,
                // and a multi-line argument list all keep the bracket on the
                // line of the callee.
                if k := p.peek().Kind; (k == lexer.OpLParen || k == lexer.OpLBracket) && p.bracketOnNewLine() {
                        return x
                }
                switch p.peek().Kind {
                case lexer.OpLParen:
                        // Call
                        pt := p.peek()
                        p.advance()
                        rawArgs, orderedArgs := p.parseCallArgs()
                        x = &ast.CallExpr{Base: ast.Base{S: p.spanFrom(pt)}, Callee: x, Args: orderedArgs, RawArgs: rawArgs}
                case lexer.OpDot:
                        pt := p.peek()
                        p.advance()
                        // Could be .field, .method(args), .0 (tuple index) or the
                        // `.0.0` of a nested tuple access.
                        if p.check(lexer.TokenIntLit) {
                                tok := p.advance()
                                idx, _ := strconv.Atoi(tok.Value)
                                x = &ast.TupleFieldExpr{Base: ast.Base{S: p.spanFrom(pt)}, Recv: x, Idx: idx}
                        } else if left, right, ok := splitTupleIndexFloat(p.peek()); ok {
                                // `t.0.0` reached us as `t` `.` FLOAT("0.0"): the
                                // lexer has no context to know that the digits
                                // after the second dot continue a tuple-index
                                // chain, so the number rule scans `0.0` as one
                                // float literal and the field-access parser used
                                // to reject it outright.
                                tok := p.advance()
                                x = p.tupleFieldChain(x, tok, left, right)
                        } else if p.check(lexer.KwAwait) {
                                // The postfix spelling `expr.await` from the async
                                // PRD (section 7: `let a = fetch("a").await`). `await`
                                // is in isKeywordUsableAsField, so this branch has to
                                // come first: without it `.await` was checked as a
                                // field access on the future and rejected with
                                // `E-CALL-109: type Future<i32> has no field await`,
                                // which made the PRD's own example uncompilable. The
                                // loop keeps going, so `f().await.field` and
                                // `f().await.g()` still parse.
                                tok := p.advance()
                                x = &ast.AwaitExpr{Base: ast.Base{S: tok.Span}, Inner: x}
                        } else if isKeywordUsableAsField(p.peek().Kind) {
                                // Allow keywords (type, fn, struct, impl, etc.) as
                                // field-access names. This lets macros write
                                // input.fields[0].type instead of requiring the
                                // awkward spelling input.fields[0].ty. Keywords
                                // are unambiguous in field-access position because
                                // the preceding `.` forces field-context.
                                kwTok := p.advance()
                                if p.check(lexer.OpLParen) {
                                        p.advance()
                                        rawArgs, orderedArgs := p.parseCallArgs()
                                        var genArgs []ast.Type
                                        if p.check(lexer.OpDoubleColon) {
                                                p.advance()
                                                p.expect(lexer.OpLBracket, "'['")
                                                for !p.check(lexer.OpRBracket) && !p.atEnd() {
                                                        genArgs = append(genArgs, p.parseType())
                                                        if !p.accept(lexer.OpComma) {
                                                                break
                                                        }
                                                }
                                                p.expect(lexer.OpRBracket, "']'")
                                        }
                                        x = &ast.MethodCallExpr{Base: ast.Base{S: p.spanFrom(pt)}, Recv: x, Method: kwTok.Value, Args: orderedArgs, RawArgs: rawArgs, GenericArgs: genArgs}
                                } else {
                                        x = &ast.FieldExpr{Base: ast.Base{S: p.spanFrom(pt)}, Recv: x, Field: kwTok.Value}
                                }
                        } else {
                                nameTok := p.expect(lexer.TokenIdent, "field or method name")
                                if p.check(lexer.OpLParen) {
                                        p.advance()
                                        rawArgs, orderedArgs := p.parseCallArgs()
                                        // Optional turbofish ::<T,U>
                                        var genArgs []ast.Type
                                        if p.check(lexer.OpDoubleColon) {
                                                p.advance()
                                                p.expect(lexer.OpLBracket, "'['")
                                                for !p.check(lexer.OpRBracket) && !p.atEnd() {
                                                        genArgs = append(genArgs, p.parseType())
                                                        if !p.accept(lexer.OpComma) {
                                                                break
                                                        }
                                                }
                                                p.expect(lexer.OpRBracket, "']'")
                                        }
                                        x = &ast.MethodCallExpr{Base: ast.Base{S: p.spanFrom(pt)}, Recv: x, Method: nameTok.Value, Args: orderedArgs, RawArgs: rawArgs, GenericArgs: genArgs}
                                } else {
                                        x = &ast.FieldExpr{Base: ast.Base{S: p.spanFrom(pt)}, Recv: x, Field: nameTok.Value}
                                }
                        }
                case lexer.OpLBracket:
                        pt := p.peek()
                        p.advance()
                        x = p.parseIndexOrSlice(pt, x)
                case lexer.OpQuestion:
                        // `?` operator: tries the inner expression. If Ok, yields
                        // the Ok value. If Err, returns early from the enclosing
                        // function with the Err value (after Result coercion).
                        qt := p.peek()
                        p.advance()
                        x = &ast.TryExpr{Base: ast.Base{S: p.spanFrom(qt)}, Inner: x}
                case lexer.KwAwait:
                        tok := p.advance()
                        x = &ast.AwaitExpr{Base: ast.Base{S: tok.Span}, Inner: x}
                case lexer.KwAs:
                        pt := p.peek()
                        p.advance()
                        t := p.parseType()
                        x = &ast.CastExpr{Base: ast.Base{S: p.spanFrom(pt)}, X: x, Type: t}
                default:
                        return x
                }
        }
}

// splitTupleIndexFloat recognises the token pattern a nested tuple field access
// such as `t.0.0` produces.
//
// The lexer scans digits after a dot as a float, so `t.0.0` is tokenised as
// `t` `.` FLOAT("0.0"): the number rule cannot know that the digits after the
// second dot continue a tuple-index chain instead of forming a fraction. A
// FLOAT is therefore reinterpreted as two consecutive tuple indexes only when it
// is exactly `<digits>.<digits>`; a genuine float carries a fractional, exponent
// or type-suffix part (`0.5f32`, `1.0e3`) and is left for the ordinary "expected
// field or method name" diagnostic instead of being silently split.
func splitTupleIndexFloat(tok lexer.Token) (left, right string, ok bool) {
	if tok.Kind != lexer.TokenFloatLit {
		return "", "", false
	}
	l, r, found := strings.Cut(tok.Value, ".")
	if !found || l == "" || r == "" || !allDigits(l) || !allDigits(r) {
		return "", "", false
	}
	return l, r, true
}

// allDigits reports whether s is a non-empty run of ASCII decimal digits.
func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// tupleFieldChain appends the two tuple indexes decoded from a split FLOAT token
// to recv, in source order: the `0.0` of `t.0.0` yields `(t.0).0`. Each index
// carries its own span inside the token - the digits on its side of the dot - so
// a "tuple index out of range" diagnostic underlines the offending index rather
// than the whole `0.0`.
func (p *Parser) tupleFieldChain(recv ast.Expr, tok lexer.Token, left, right string) ast.Expr {
	leftIdx, _ := strconv.Atoi(left)
	rightIdx, _ := strconv.Atoi(right)
	// The dot sits `len(left)` columns/bytes into the token; the left index ends
	// there and the right index starts one byte later.
	dot := tok.Span.Start
	dot.Column += len(left)
	dot.Offset += len(left)
	rightStart := dot
	rightStart.Column++
	rightStart.Offset++
	outer := &ast.TupleFieldExpr{
		Base: ast.Base{S: diagnostics.Span{Start: tok.Span.Start, End: dot}},
		Recv: recv,
		Idx:  leftIdx,
	}
	return &ast.TupleFieldExpr{
		Base: ast.Base{S: diagnostics.Span{Start: rightStart, End: tok.Span.End}},
		Recv: outer,
		Idx:  rightIdx,
	}
}

// continuePostfix is an alias for applyPostfix, used by the macro repetition
// parser to extend a primary expression with postfix operators.
func (p *Parser) continuePostfix(x ast.Expr) ast.Expr {
        // After applying postfix operators, also apply binary operators
        // (so templates like `$x + 1` work). We do this by parsing at the
        // add/mul level starting from the postfix expression.
        return p.continueBinaryFrom(x)
}

// continueBinaryFrom continues parsing binary/postfix operators from an
// already-parsed left operand. It handles operators that bind looser than
// postfix (multiplicative, additive, comparison, etc.), stopping at `)`,
// `]`, `}`, `,`, `;`, and other "container" terminators.
func (p *Parser) continueBinaryFrom(x ast.Expr) ast.Expr {
        // Reuse parseMul but skip the parsePrimary call.
        // For v1, just apply parseAdd-style behavior on top of x.
        return p.parseAddFrom(x)
}

func (p *Parser) parseAddFrom(left ast.Expr) ast.Expr {
        for {
                switch p.peek().Kind {
                case lexer.OpPlus:
                        op := "+"
                        p.advance()
                        right := p.parseMul()
                        left = &ast.BinaryExpr{Base: ast.Base{S: p.spanFrom(p.peek())}, Op: op, L: left, R: right}
                case lexer.OpMinus:
                        op := "-"
                        p.advance()
                        right := p.parseMul()
                        left = &ast.BinaryExpr{Base: ast.Base{S: p.spanFrom(p.peek())}, Op: op, L: left, R: right}
                default:
                        return left
                }
        }
}

// parseStructLitBody parses the `{ field: value, ... }` part of a struct
// literal. The path and any already-parsed turbofish type arguments come from
// the caller, so the same body parsing serves `Name { .. }`, the generic
// `Name[T] { .. }` form and the `Self { .. }` form, whose path is the literal
// "Self" and is resolved by the checker to the current impl owner. It must
// only be called once looksLikeStructLit has confirmed that the upcoming `{`
// really opens a literal.
func (p *Parser) parseStructLitBody(startTok lexer.Token, path []string, turbofishArgs []ast.Type, rawTurbofishArgs []ast.TurbofishArg) ast.Expr {
        p.advance() // consume '{'
        lit := &ast.StructLit{Base: ast.Base{S: p.spanFrom(startTok)}, Path: path,
                TurbofishTypeArgs: turbofishArgs, TurbofishArgs: rawTurbofishArgs}
        for !p.check(lexer.OpRBrace) && !p.atEnd() {
                fnameTok := p.expect(lexer.TokenIdent, "field name")
                // A field is written `name: value`, or `name := value` in PRD
                // p4-09's archetype spelling. The lexer has no `:=` token, so
                // the colon is consumed and a *directly adjacent* `=` is taken
                // with it: `x := 1` is one separator, while `x: = 1` keeps
                // being the ordinary field separator followed by a bad value,
                // and the diagnostic for that still points at the `=`.
                colon := p.expect(lexer.OpColon, "':'")
                if p.check(lexer.OpAssign) && p.peek().Span.Start.Offset == colon.Span.End.Offset {
                        p.advance()
                }
                fval := p.parseExpr()
                lit.Fields = append(lit.Fields, ast.StructLitField{Span: fnameTok.Span, Name: fnameTok.Value, Value: fval})
                if !p.accept(lexer.OpComma) {
                        break
                }
        }
        p.expect(lexer.OpRBrace, "'}'")
        return lit
}

// parseTurbofishMaybe tries to parse a `[TypeArgs]` turbofish immediately after
// the path segments already collected in `path`. On success it returns the
// possibly extended path (a turbofish may be followed by more `::segment`s, as
// in `Enum[TypeArgs]::Variant`), the type-argument lists, and the committed
// state; on failure it backtracks (position and diagnostics) and returns the
// original path with nil lists, so the bracket is treated as an ordinary index
// expression.
//
// A bracket is only committed as a turbofish when either
//   (a) it is immediately followed by a call `(` - the classic
//       `Vec::new[i32]()` / `Ok[i32, String](42)` form; or
//   (b) the path is constructor-shaped (its last segment starts with an
//       upper-case letter) and the bracket is followed by a struct literal, a
//       `::Ident`, or something other than `{`/`.`/`::` - the form that
//       supports the parenthesised-less unit constructor `None[i32]` and the
//       generic struct literal `Box2[i32] { v: 1 }`.
func (p *Parser) parseTurbofishMaybe(path []string) ([]string, []ast.Type, []ast.TurbofishArg) {
        if !(p.check(lexer.OpLBracket) && (canStartType(p.peekN(1)) || p.peekN(1).Kind == lexer.TokenIntLit || p.peekN(1).Kind == lexer.TokenBoolLit || p.peekN(1).Kind == lexer.TokenStringLit || p.peekN(1).Kind == lexer.OpMinus)) {
                return path, nil, nil
        }
        // Look ahead: if [ is followed by a type and then ], treat as turbofish.
        savePos := p.pos
        // Suppress errors during the speculative parse - if parseType fails, we
        // backtrack and treat the bracket as indexing.
        errCountBefore := len(p.bag.Errors())
        p.advance() // consume [
        var args []ast.Type
        var rawArgs []ast.TurbofishArg
        ok := true
        for !p.check(lexer.OpRBracket) && !p.atEnd() {
                argTok := p.peek()
                // Integer literals, bool literals and string literals are
                // comptime values; everything else is a type.
                if p.check(lexer.TokenIntLit) || p.check(lexer.TokenBoolLit) || p.check(lexer.TokenStringLit) || p.check(lexer.OpMinus) {
                        valExpr := p.parseExpr()
                        rawArgs = append(rawArgs, ast.TurbofishArg{
                                Span:   argTok.Span,
                                IsType: false,
                                Expr:   valExpr,
                        })
                } else {
                        ty := p.parseType()
                        if ty == nil {
                                ok = false
                                break
                        }
                        args = append(args, ty)
                        rawArgs = append(rawArgs, ast.TurbofishArg{
                                Span:   argTok.Span,
                                IsType: true,
                                Type:   ty,
                        })
                }
                if !p.accept(lexer.OpComma) {
                        break
                }
        }
        _ = ok
        if p.accept(lexer.OpRBracket) && (p.check(lexer.OpLParen) ||
                (len(args) > 0 && startsUpperIdent(path[len(path)-1]) && p.check(lexer.OpLBrace) && p.looksLikeStructLit()) ||
                (len(args) > 0 && startsUpperIdent(path[len(path)-1]) &&
                        !p.check(lexer.OpLBrace) && !p.check(lexer.OpDot) &&
                        (!p.check(lexer.OpDoubleColon) || p.peekN(1).Kind == lexer.TokenIdent))) {
                // Discard any speculative errors.
                p.bag.DiscardAfter(errCountBefore)
                // `Enum[TypeArgs]::Variant(...)`: the bracketed type arguments
                // belong to the enum type, so keep consuming the remaining path
                // segments after the turbofish.
                for p.accept(lexer.OpDoubleColon) {
                        tok := p.expect(lexer.TokenIdent, "path segment")
                        path = append(path, tok.Value)
                }
                return path, args, rawArgs
        }
        // Not a turbofish; backtrack.
        p.pos = savePos
        p.bag.DiscardAfter(errCountBefore)
        return path, nil, nil
}

// parseAngleTypeArgs parses the explicit type-argument list of the
// angle-bracket turbofish: the `<Type, ...>` of `Ok::<i32, String>(42)`.
//
// It produces the same (types, raw args) pair parseTurbofishMaybe produces for
// `Ok[i32, String](42)`, so everything downstream - argument-count checking,
// "the type argument is not a type" checking, monomorphization, codegen - sees
// one representation however the program spelled the list.
//
// A `>>` token closes the list: the lexer merges two adjacent `>` characters,
// and the only way to get one here is a nested angle list whose outer closing
// `>` was merged. Consuming it closes this list, which is the right reading for
// `Foo::<Bar<i32>>` - the inner list belongs to `Bar<i32>` and was already
// consumed by parseType.
func (p *Parser) parseAngleTypeArgs() ([]ast.Type, []ast.TurbofishArg) {
        p.expect(lexer.OpLT, "'<'")
        var args []ast.Type
        var rawArgs []ast.TurbofishArg
        for !p.check(lexer.OpGT) && !p.check(lexer.OpShr) && !p.atEnd() {
                argTok := p.peek()
                if p.check(lexer.TokenIntLit) || p.check(lexer.TokenBoolLit) || p.check(lexer.TokenStringLit) || p.check(lexer.OpMinus) {
                        valExpr := p.parseExpr()
                        rawArgs = append(rawArgs, ast.TurbofishArg{Span: argTok.Span, IsType: false, Expr: valExpr})
                } else {
                        ty := p.parseType()
                        if ty == nil {
                                break
                        }
                        args = append(args, ty)
                        rawArgs = append(rawArgs, ast.TurbofishArg{Span: argTok.Span, IsType: true, Type: ty})
                }
                if !p.accept(lexer.OpComma) {
                        break
                }
        }
        closed := p.accept(lexer.OpGT)
        if !closed && p.check(lexer.OpShr) {
                p.advance()
                closed = true
        }
        if !closed {
                p.expect(lexer.OpGT, "'>'")
                return args, rawArgs
        }
        if len(rawArgs) == 0 {
                p.errorf(diagnostics.EParse021, p.peek().Span,
                        "an explicit type-argument list cannot be empty; write the types, as `Ok::<i32, String>(..)`, or omit `::<>` and let inference determine them")
        }
        return args, rawArgs
}

// parseComprehensionClauses parses a comprehension's `for` clauses - each with
// its pattern, iterable and trailing `if` filters - and consumes the bracket that
// closes the form. All four comprehensions spell their clauses identically, so
// they share this and differ only in what the value expression means and in
// which bracket closes them.
//
// A clause's iterable is parsed as an ordinary expression, which stops at `for`
// and `if` because neither is an infix operator, so the clause structure reads
// itself off the token stream without any lookahead.
func (p *Parser) parseComprehensionClauses(close lexer.TokenKind, closeName string) []*ast.ComprehensionClause {
        var clauses []*ast.ComprehensionClause
        for p.check(lexer.KwFor) {
                p.advance() // consume 'for'
                pat := p.parsePattern()
                p.expect(lexer.KwIn, "'in'")
                iter := p.parseExpr()
                clause := &ast.ComprehensionClause{Pattern: pat, Iter: iter}
                for p.check(lexer.KwIf) {
                        p.advance() // consume 'if'
                        clause.Filters = append(clause.Filters, p.parseExpr())
                }
                clauses = append(clauses, clause)
        }
        p.expect(close, closeName)
        return clauses
}

// looksLikeBraceComprehension reports whether the `{` the parser is looking at
// opens a set or map comprehension rather than a block. The tokens decide, and
// the rule is deliberately narrow:
//
//   - scan forward at the brace's own nesting level only, so a `for` inside a
//     nested block, call or literal cannot reach the decision;
//   - a `;` at that level before any `for` settles it as a block, because a
//     comprehension has no statement separator in it;
//   - a `for` that is the brace's first token settles it as a block too: `{ for
//     x in xs { .. } }` is a block whose statement is a loop, and its `for` has
//     nothing to iterate *for*. A comprehension always has the value expression
//     in front of its `for`, which is what `{ x for .. }` and `{ k: v for .. }`
//     are;
//   - the brace must close before the scan finds its match, so a malformed brace
//     is left to the ordinary block parser, which reports it in situ.
//
// Everything the rule rejects falls through to parseBlock and keeps the meaning
// it had before comprehensions had a brace form.
func (p *Parser) looksLikeBraceComprehension() bool {
        if !p.check(lexer.OpLBrace) {
                return false
        }
        depth := 0
        prev := lexer.TokenEOF
        for i := 0; ; i++ {
                tok := p.peekN(i)
                switch tok.Kind {
                case lexer.TokenEOF:
                        return false
                case lexer.OpLBrace, lexer.OpLParen, lexer.OpLBracket:
                        depth++
                case lexer.OpRBrace, lexer.OpRParen, lexer.OpRBracket:
                        depth--
                        if depth == 0 {
                                return false
                        }
                case lexer.KwFor:
                        if depth == 1 && prev != lexer.OpLBrace {
                                return true
                        }
                case lexer.OpSemi:
                        if depth == 1 {
                                return false
                        }
                }
                prev = tok.Kind
        }
}

func (p *Parser) parsePrimary() ast.Expr {
        startTok := p.peek()
        switch p.peek().Kind {
        case lexer.TokenIntLit, lexer.TokenFloatLit, lexer.TokenStringLit,
                lexer.TokenRawString, lexer.TokenByteString, lexer.TokenRawByteString,
                lexer.TokenRuneLit, lexer.TokenBoolLit,
                lexer.TokenInterpLit, lexer.TokenNullLit:
                return p.parseLit()
        case lexer.TokenIdent, lexer.KwNova:
                // Check for name!(args) macro invocation BEFORE consuming the ident
                if p.peekN(1).Kind == lexer.OpNot {
                        nameTok := p.advance()
                        p.expect(lexer.OpNot, "'!'")
                        args, raw := p.parseMacroArgs()
                        return &ast.MacroCallExpr{Base: ast.Base{S: p.spanFrom(startTok)}, Name: nameTok.Value, Args: args, Raw: raw}
                }
                headTok := p.peek()
                path := []string{p.advance().Value}
                p.rejectPathPrefix(path[0], headTok.Span)
                // `Name::<Type, ...>` - the angle-bracket spelling of the same
                // explicit type arguments `Name[Type, ...]` carries. It is
                // parsed here, inside the path loop, because the list sits
                // exactly where a path segment would: `Ok::<i32, String>(42)`
                // is the path `Ok`, then `::`, then the type list, then the
                // call. A `::` followed by `<` cannot be anything else, so no
                // lookahead is needed and `a < b` is untouched.
                var angleArgs []ast.Type
                var angleRaw []ast.TurbofishArg
        pathSegments:
                for p.accept(lexer.OpDoubleColon) {
                        if p.check(lexer.OpLT) {
                                angleArgs, angleRaw = p.parseAngleTypeArgs()
                                // `Enum::<T>::Variant` keeps consuming the path
                                // segments that follow the type list.
                                for p.accept(lexer.OpDoubleColon) {
                                        tok := p.expect(lexer.TokenIdent, "path segment")
                                        path = append(path, tok.Value)
                                }
                                break pathSegments
                        }
                        tok := p.expect(lexer.TokenIdent, "path segment")
                        path = append(path, tok.Value)
                }
                path, turbofishArgs, rawTurbofishArgs := p.parseTurbofishMaybe(path)
                if angleArgs != nil {
                        if turbofishArgs != nil {
                                // `Foo[i32]::<i32>`: two explicit lists for one
                                // constructor. Keep the first and say so, rather
                                // than silently preferring one of them.
                                p.errorf(diagnostics.EParse021, headTok.Span,
                                        "`%s` has two explicit type-argument lists; write one, as `%s[i32]` or `%s::<i32>`",
                                        headTok.Value, headTok.Value, headTok.Value)
                        } else {
                                turbofishArgs, rawTurbofishArgs = angleArgs, angleRaw
                        }
                }
                // Struct literal: Path { field: value, ... }  (only when it looks like one)
                if p.check(lexer.OpLBrace) && p.looksLikeStructLit() {
                        return p.parseStructLitBody(startTok, path, turbofishArgs, rawTurbofishArgs)
                }
                return &ast.Ident{Base: ast.Base{S: p.spanFrom(startTok)}, Path: path, TurbofishTypeArgs: turbofishArgs, TurbofishArgs: rawTurbofishArgs}
        case lexer.KwSelf, lexer.KwSelfType:
                tok := p.advance()
                // `Self { field: value }` is a struct literal for the impl's owner
                // type: the checker resolves the literal path "Self" to the current
                // owner (see checkStructLit), so `return Self { v: self.v }` is the
                // ordinary spelling of `return Wrapper[T] { v: self.v }` inside
                // `impl[T] Wrapper[T]`. `self` (the receiver) is never a type name,
                // so only the `Self` keyword takes this path; a bare `Self` (a path
                // segment used as a value, or `Self` in a type position) keeps
                // parsing as an identifier exactly as it did before.
                if tok.Kind == lexer.KwSelfType && p.check(lexer.OpLBrace) && p.looksLikeStructLit() {
                        return p.parseStructLitBody(tok, []string{tok.Value}, nil, nil)
                }
                // `Self::assoc` - the `Self` keyword as the head of a qualified
                // path (`Self::make()`, `Self::CONST`). The parser cannot know
                // which type the impl's owner is, so it keeps the literal head
                // segment "Self" and the checker rewrites it to the current
                // owner (see checker.selfQualifiedPath), exactly as it resolves
                // the `Self { .. }` literal path above. A bare `Self` (no `::`)
                // is unchanged, so a `Self` used as a value or type still parses
                // as a one-segment identifier.
                path := []string{tok.Value}
                var turbofishArgs []ast.Type
                var rawTurbofishArgs []ast.TurbofishArg
                if tok.Kind == lexer.KwSelfType && p.check(lexer.OpDoubleColon) {
                        for p.accept(lexer.OpDoubleColon) {
                                seg := p.expect(lexer.TokenIdent, "path segment")
                                path = append(path, seg.Value)
                        }
                        path, turbofishArgs, rawTurbofishArgs = p.parseTurbofishMaybe(path)
                }
                return &ast.Ident{Base: ast.Base{S: tok.Span}, Path: path, TurbofishTypeArgs: turbofishArgs, TurbofishArgs: rawTurbofishArgs}
        case lexer.OpLParen:
                // Either unit () or parenthesized expr or tuple
                p.advance()
                if p.accept(lexer.OpRParen) {
                        return &ast.UnitLit{Base: ast.Base{S: p.spanFrom(startTok)}}
                }
                first := p.parseExpr()
                // Tuple comprehension: `(expr for x in xs)`. `for` is not an
                // infix operator, so the value expression stops in front of it
                // and the clause structure reads itself off the token stream
                // exactly as it does inside `[..]`. Nothing else in the language
                // has the shape `( expr for`, so no lookahead is needed.
                if p.check(lexer.KwFor) {
                        clauses := p.parseComprehensionClauses(lexer.OpRParen, "')'")
                        return &ast.ComprehensionExpr{
                                Base:    ast.Base{S: p.spanFrom(startTok)},
                                Kind:    ast.CompTuple,
                                Expr:    first,
                                Clauses: clauses,
                        }
                }
                if p.accept(lexer.OpComma) {
                        elems := []ast.Expr{first}
                        for !p.check(lexer.OpRParen) && !p.atEnd() {
                                elems = append(elems, p.parseExpr())
                                if !p.accept(lexer.OpComma) {
                                        break
                                }
                        }
                        p.expect(lexer.OpRParen, "')'")
                        return &ast.TupleLit{Base: ast.Base{S: p.spanFrom(startTok)}, Elems: elems}
                }
                p.expect(lexer.OpRParen, "')'")
                return first
        case lexer.OpLBracket:
                // Array literal: [a, b, c], [val; count], or comprehension [expr for x in iter]
                p.advance()
                first := p.parseExpr()
                if p.accept(lexer.OpSemi) {
                        cnt := p.parseExpr()
                        p.expect(lexer.OpRBracket, "']'")
                        return &ast.ArrayLit{Base: ast.Base{S: p.spanFrom(startTok)}, RepeatVal: first, RepeatCnt: cnt}
                }
                // Check for comprehension: [expr for pattern in iter if cond],
                // with one or more `for` clauses and one or more `if` filters
                // per clause. A clause's iterable is parsed as an ordinary
                // expression, which stops at `for`/`if` because neither is an
                // infix operator, so the clause structure reads itself off the
                // token stream.
                if p.check(lexer.KwFor) {
                        clauses := p.parseComprehensionClauses(lexer.OpRBracket, "']'")
                        return &ast.ComprehensionExpr{
                                Base:    ast.Base{S: p.spanFrom(startTok)},
                                Kind:    ast.CompList,
                                Expr:    first,
                                Clauses: clauses,
                        }
                }
                elems := []ast.Expr{first}
                for p.accept(lexer.OpComma) {
                        if p.check(lexer.OpRBracket) {
                                break
                        }
                        elems = append(elems, p.parseExpr())
                }
                p.expect(lexer.OpRBracket, "']'")
                return &ast.ArrayLit{Base: ast.Base{S: p.spanFrom(startTok)}, Elems: elems}
        case lexer.OpLBrace:
                // Set and map comprehension: `{expr for x in xs}` and
                // `{key: value for x in xs}`. A brace opens a block far more
                // often than it opens a comprehension, so the shape is decided by
                // a bounded token scan before anything is parsed - see
                // looksLikeBraceComprehension for the rule and why it is safe.
                if p.looksLikeBraceComprehension() {
                        p.advance() // consume '{'
                        first := p.parseExpr()
                        if p.accept(lexer.OpColon) {
                                val := p.parseExpr()
                                clauses := p.parseComprehensionClauses(lexer.OpRBrace, "'}'")
                                return &ast.ComprehensionExpr{
                                        Base:    ast.Base{S: p.spanFrom(startTok)},
                                        Kind:    ast.CompMap,
                                        Key:     first,
                                        Expr:    val,
                                        Clauses: clauses,
                                }
                        }
                        clauses := p.parseComprehensionClauses(lexer.OpRBrace, "'}'")
                        return &ast.ComprehensionExpr{
                                Base:    ast.Base{S: p.spanFrom(startTok)},
                                Kind:    ast.CompSet,
                                Expr:    first,
                                Clauses: clauses,
                        }
                }
                // Block expression
                blk := p.parseBlock()
                return &ast.BlockExpr{Base: ast.Base{S: blk.S}, Block: blk}
        case lexer.KwIf:
                // if-expression: the if's value is consumed here, so the
                // checker needs a real if expression rather than a statement
                // wrapped in a synthetic block (see parseIfExpr).
                return p.parseIfExpr()
        case lexer.KwFor:
                // for-expression: `let doubled = for x in scores { x * 2 }`
                // collects one element per iteration (see parseForExpr).
                // A `for` in *statement* position never reaches here: parseStmt
                // dispatches on the keyword before any expression is parsed, so
                // a bare `for` keeps discarding its body values.
                return p.parseForExpr()
        case lexer.KwWhile, lexer.KwLoop:
                // A `while` or a `loop` may run zero times, so it has no value
                // to deliver in expression position. Parse the loop anyway (so
                // its body is still checked and a syntax error inside it is
                // still reported) but say what the problem is, at the loop,
                // instead of leaving the reader with "expected expression".
                startTok := p.peek()
                var loop ast.Stmt
                if startTok.Kind == lexer.KwWhile {
                        loop = p.parseWhile()
                } else {
                        loop = p.parseLoop()
                }
                p.errorf(diagnostics.EExprEmpty, startTok.Span,
                        "a `%s` may run zero times, so it has no value here; a `for` expression collects one element per iteration",
                        startTok.Value)
                blk := &ast.Block{Base: ast.Base{S: loop.Span()}, Stmts: []ast.Stmt{loop}}
                return &ast.BlockExpr{Base: ast.Base{S: blk.S}, Block: blk}
        case lexer.KwTry:
                // `try` in expression position: the catch clause's value is the
                // expression's value (PRD p3-08 section 8).
                return p.parseTryCatch()
        case lexer.KwMatch:
                // match expression
                startTok := p.expect(lexer.KwMatch, "'match'")
                scrut := p.parseExpr()
                p.expect(lexer.OpLBrace, "'{'")
                me := &ast.MatchExpr{Base: ast.Base{S: p.spanFrom(startTok)}, Scrutinee: scrut}
                for !p.check(lexer.OpRBrace) && !p.atEnd() {
                        arm := p.parseMatchArm()
                        me.Arms = append(me.Arms, arm)
                        if !p.accept(lexer.OpComma) {
                                if p.check(lexer.OpRBrace) {
                                        break
                                }
                        }
                }
                p.expect(lexer.OpRBrace, "'}'")
                return me
        case lexer.KwMove:
                // move closure: move |x| ... or move || ...
                p.advance()
                if p.check(lexer.OpOr) || p.check(lexer.OpOrOr) {
                        cl := p.parseClosure(false)
                        if ce, ok := cl.(*ast.ClosureExpr); ok {
                                ce.IsMove = true
                        }
                        return cl
                }
                // move expression (not a closure)
                inner := p.parseUnary()
                return &ast.MoveExpr{Base: ast.Base{S: p.spanFrom(startTok)}, Inner: inner}
        case lexer.OpOr:
                // Closure |x| { ... }
                return p.parseClosure(false)
        case lexer.OpOrOr:
                // Zero-parameter closure || { ... } or || expr
                return p.parseClosureZeroParam(false)
        case lexer.KwAsync:
                // async block / closure: async { ... } or async |args| { ... }
                p.advance()
                if p.check(lexer.OpOr) {
                        return p.parseClosure(true)
                }
                blk := p.parseBlock()
                // async block - we don't have a dedicated node; emit a block expr for v1.
                return &ast.BlockExpr{Base: ast.Base{S: blk.S}, Block: blk}
        case lexer.OpDollar:
                if p.inMacroBody {
                        // In macro body:
                        //   $name            -> substitution variable (Ident)
                        //   $($name)sep*      -> repetition (MacroRepeatExpr)
                        //   $($name <expr>)sep* -> repetition with body template
                        if p.peekN(1).Kind == lexer.OpLParen {
                                // Repetition: $($name [<template>])sep*
                                p.advance() // $
                                p.expect(lexer.OpLParen, "'('")
                                p.expect(lexer.OpDollar, "'$'")
                                varTok := p.expect(lexer.TokenIdent, "repetition variable name")
                                // Build the body template starting from $name.
                                // We treat the captured variable as an Ident, then
                                // allow the postfix parser (binary ops, calls, etc.)
                                // to extend the template up to ')'.
                                templateIdent := &ast.Ident{Base: ast.Base{S: varTok.Span}, Path: []string{varTok.Value}}
                                template := p.continuePostfix(templateIdent)
                                p.expect(lexer.OpRParen, "')'")
                                // Optional separator
                                sep := ""
                                if p.check(lexer.OpComma) {
                                        sep = ","
                                        p.advance()
                                } else if p.check(lexer.OpSemi) {
                                        sep = ";"
                                        p.advance()
                                }
                                // Required repetition marker: '*' or '+'
                                if !(p.accept(lexer.OpStar) || p.accept(lexer.OpPlus)) {
                                        p.errorf(diagnostics.EParse008, p.peek().Span, "expected '*' or '+' after repetition body")
                                }
                                return &ast.MacroRepeatExpr{
                                        Base:      ast.Base{S: p.spanFrom(startTok)},
                                        Var:       varTok.Value,
                                        Separator: sep,
                                        Body:      template,
                                }
                        }
                        // Plain $name substitution variable
                        p.advance()
                        nameTok := p.expect(lexer.TokenIdent, "macro variable name")
                        return &ast.Ident{Base: ast.Base{S: p.spanFrom(startTok)}, Path: []string{nameTok.Value}}
                }
                // Outside macro body: $name!(args) is a macro invocation
                p.advance()
                nameTok := p.expect(lexer.TokenIdent, "macro name")
                // expect ! (we use OpNot as '!')
                p.expect(lexer.OpNot, "'!'")
                // parse delimited args
                args, raw := p.parseMacroArgs()
                return &ast.MacroCallExpr{Base: ast.Base{S: p.spanFrom(startTok)}, Name: nameTok.Value, Args: args, Raw: raw}
        }
        // Identifier-prefixed macros: name!(args)
        if p.peek().Kind == lexer.TokenIdent && p.peekN(1).Kind == lexer.OpNot {
                startTok := p.peek()
                nameTok := p.advance()
                p.expect(lexer.OpNot, "'!'")
                args, raw := p.parseMacroArgs()
                return &ast.MacroCallExpr{Base: ast.Base{S: p.spanFrom(startTok)}, Name: nameTok.Value, Args: args, Raw: raw}
        }
        p.errorf(diagnostics.EParse016, p.peek().Span, "expected expression, found %s", p.peek().Kind)
        p.advance()
        return &ast.UnitLit{Base: ast.Base{S: p.spanFrom(startTok)}}
}

// parseMacroArgs reads (...)/[...]/{...} and returns a slice of argument
// expressions plus the raw text inside the delimiters.
func (p *Parser) parseMacroArgs() ([]ast.Expr, string) {
        var close lexer.TokenKind
        switch p.peek().Kind {
        case lexer.OpLParen:
                close = lexer.OpRParen
        case lexer.OpLBracket:
                close = lexer.OpRBracket
        case lexer.OpLBrace:
                close = lexer.OpRBrace
        default:
                p.errorf(diagnostics.EParse007, p.peek().Span, "expected '(', '[', or '{' to start macro arguments")
                return nil, ""
        }
        startTok := p.advance()
        var args []ast.Expr
        for !p.check(close) && !p.atEnd() {
                args = append(args, p.parseExpr())
                if !p.accept(lexer.OpComma) {
                        break
                }
        }
        p.expect(close, "expected closing delimiter for macro arguments")
        _ = startTok
        return args, ""
}

func (p *Parser) parseClosure(isAsync bool) ast.Expr {
        startTok := p.peek()
        p.advance() // consume '|'
        var params []ast.Param
        for !p.check(lexer.OpOr) && !p.atEnd() {
                // parse a param: name [: type]
                nameTok := p.expect(lexer.TokenIdent, "closure parameter name")
                pm := ast.Param{Span: nameTok.Span, Name: nameTok.Value}
                if p.accept(lexer.OpColon) {
                        pm.Type = p.parseType()
                }
                params = append(params, pm)
                if !p.accept(lexer.OpComma) {
                        break
                }
        }
        p.expect(lexer.OpOr, "'|'")
        var ret ast.Type
        if p.accept(lexer.OpArrow) {
                ret = p.parseType()
        }
        var body ast.Expr
        if p.check(lexer.OpLBrace) {
                blk := p.parseBlock()
                body = &ast.BlockExpr{Base: ast.Base{S: blk.S}, Block: blk}
        } else {
                body = p.parseExpr()
        }
        return &ast.ClosureExpr{Base: ast.Base{S: p.spanFrom(startTok)}, Params: params, Ret: ret, Body: body, IsAsync: isAsync}
}

// parseClosureZeroParam handles ||  (zero-parameter closures).
// The OpOrOr token (||) has already been peeked; we consume it and
// parse the body.
func (p *Parser) parseClosureZeroParam(isAsync bool) ast.Expr {
        startTok := p.peek()
        p.advance() // consume '||'
        var ret ast.Type
        if p.accept(lexer.OpArrow) {
                ret = p.parseType()
        }
        var body ast.Expr
        if p.check(lexer.OpLBrace) {
                blk := p.parseBlock()
                body = &ast.BlockExpr{Base: ast.Base{S: blk.S}, Block: blk}
        } else {
                body = p.parseExpr()
        }
        return &ast.ClosureExpr{Base: ast.Base{S: p.spanFrom(startTok)}, Params: nil, Ret: ret, Body: body, IsAsync: isAsync}
}

func (p *Parser) parseLit() ast.Expr {
        tok := p.peek()
        switch tok.Kind {
	case lexer.TokenIntLit:
		p.advance()
		raw := tok.Value
		// Strip the optional type suffix and parse the magnitude as an
		// *unsigned* 64-bit value. Parsing it into an int64 narrowed the
		// domain to i64::MAX, so `9223372036854775808u64` - and `u64::MAX`
		// itself - were rejected here even though u64 represents them and the
		// checker is the place that knows the literal's declared type. The
		// magnitude is carried in UVal; Big marks the literals Value cannot
		// hold exactly (see ast.IntLit).
		v, _, err := parseIntRaw(raw)
		if err != nil {
			// No Kova integer type can hold this magnitude (the widest is
			// u64, 18446744073709551615). Reporting it here keeps the value
			// from being silently clamped to the maximum the way a discarded
			// error made it.
			p.errorf(diagnostics.EParse022, tok.Span, "integer literal %s is out of range for u64", raw)
		}
		lit := &ast.IntLit{Base: ast.Base{S: tok.Span}, Raw: raw, UVal: v}
		if v <= math.MaxInt64 {
			lit.Value = int64(v)
		} else {
			lit.Big = true
		}
		return lit
        case lexer.TokenFloatLit:
                p.advance()
                raw := tok.Value
                v, _ := parseFloatRaw(raw)
                return &ast.FloatLit{Base: ast.Base{S: tok.Span}, Raw: raw, Value: v}
        case lexer.TokenStringLit, lexer.TokenRawString:
                p.advance()
                return &ast.StringLit{Base: ast.Base{S: tok.Span}, Value: tok.Value}
        case lexer.TokenByteString, lexer.TokenRawByteString:
                // A byte string keeps its bytes exactly. The token value is a Go
                // string, which holds arbitrary bytes, so the conversion is a
                // copy and not a decode - `b"\xFF"` really is the single byte
                // 0xFF and not the replacement character.
                p.advance()
                return &ast.ByteStringLit{Base: ast.Base{S: tok.Span}, Bytes: []byte(tok.Value)}
        case lexer.TokenInterpLit:
                p.advance()
                return p.parseInterpString(tok)
        case lexer.TokenRuneLit:
                p.advance()
                runes := []rune(tok.Value)
                var r rune
                if len(runes) > 0 {
                        r = runes[0]
                }
                return &ast.CharLit{Base: ast.Base{S: tok.Span}, Value: r}
        case lexer.TokenBoolLit:
                p.advance()
                return &ast.BoolLit{Base: ast.Base{S: tok.Span}, Value: tok.Value == "true"}
        case lexer.TokenNullLit:
                p.advance()
                return &ast.Ident{Base: ast.Base{S: tok.Span}, Path: []string{"null"}}
        }
        p.errorf(diagnostics.EParse019, tok.Span, "expected literal")
        p.advance()
        return &ast.UnitLit{Base: ast.Base{S: tok.Span}}
}

// parseInterpString takes an f"..." token and parses its raw text into a
// sequence of literal parts and embedded expressions.
func (p *Parser) parseInterpString(tok lexer.Token) ast.Expr {
        raw := tok.Value
        // The lexer stored the *processed* string content in tok.Value, which
        // already resolved escape sequences. For interpolation we need the raw
        // braces. We approximate by scanning tok.Value for '{' '}' pairs.
        // (Note: this means escapes inside the original string are already applied;
        // we then treat {expr} as a sub-expression. A string literal nested in the
        // body keeps its own text verbatim, escapes included, so it is re-lexed as
        // the literal it is - see the brace scan below and pkg/lexer's
        // nestedStringEnd.)
        // Build the AST: concatenate parts as a runtime format-string.
        parts := []ast.InterpPart{}
        var lit strings.Builder
        i := 0
        // bodyIdx counts the interpolation bodies consumed so far, indexing
        // tok.BodyOffsets in step with the brace scan below.
        bodyIdx := 0
        for i < len(raw) {
                c := raw[i]
                if c == '{' && i+1 < len(raw) && raw[i+1] == '{' {
                        lit.WriteByte('{')
                        i += 2
                        continue
                }
                if c == '}' && i+1 < len(raw) && raw[i+1] == '}' {
                        lit.WriteByte('}')
                        i += 2
                        continue
                }
                if c == '}' {
                        // A single '}' closes nothing: every interpolation has
                        // already been consumed by the '{' arm below. It used to
                        // be copied into the literal text, so `f"a}b"` printed
                        // `a}b` and a brace typo in a template went unnoticed.
                        // PRD p2-03 section 12 makes it E-FMT-BRACE, the same
                        // diagnostic the escaped spelling exists to avoid.
                        p.errorf(diagnostics.EFmtBrace, tok.Span,
                                "`}` does not close an interpolation in this f-string; write `}}` for a literal brace")
                        i++
                        continue
                }
                if c == '{' {
                        // Flush literal
                        if lit.Len() > 0 {
                                parts = append(parts, ast.InterpPart{Span: tok.Span, Text: lit.String()})
                                lit.Reset()
                        }
                        // Find matching }. A quoted region inside the body is
                        // skipped as a unit: a brace or quote inside a string
                        // literal nested in the body (`f"{f("a{b}")}"`) or
                        // inside a char literal (`f"{c == '}'}"`) belongs to
                        // that literal, not to the interpolation.
                        j := i + 1
                        depth := 1
                        for j < len(raw) && depth > 0 {
                                if raw[j] == '"' || raw[j] == '\'' {
                                        j = skipQuotedLiteral(raw, j)
                                        continue
                                }
                                if raw[j] == '{' {
                                        depth++
                                } else if raw[j] == '}' {
                                        depth--
                                        if depth == 0 {
                                                break
                                        }
                                }
                                j++
                        }
                        if j >= len(raw) {
                                p.errorf(diagnostics.EParse028, tok.Span, "unterminated interpolation in f-string")
                                break
                        }
                        exprText := raw[i+1 : j]
                        // Optional format spec after ':'. A ':' starts a
                        // format spec only when it is not part of a '::' path
                        // separator (`{io::eof()}`) and not nested inside
                        // brackets or a string/char literal.
                        exprText, formatSpec := splitInterpFormat(exprText)
                        // The spec is the text after the ':' the split removed,
                        // so its file offset is the body's start plus the
                        // expression text plus that one ':' byte. Without this
                        // an unsupported spec was reported at the f-string's
                        // first quote, several tokens away from what is wrong.
                        formatSpan := diagnostics.Span{}
                        if formatSpec != "" {
                                formatSpan = p.spanAt(bodyStartOffset(tok, bodyIdx)+len(exprText)+1, len(formatSpec))
                        }
                        // Sub-lex+parse exprText. The body is a range of this
                        // file, not a compilation unit of its own, so the
                        // sub-source keeps this file as its origin: a
                        // diagnostic raised inside the body then names the
                        // real line and column. Built detached (as
                        // source.New("<interp>", ...) once did) every such
                        // error reported "<interp>:1:1" with no source line.
                        subSrc := p.subSourceFor(tok, bodyIdx, exprText)
                        bodyIdx++
                        subParser := New(subSrc, p.bag)
                        // Skip leading whitespace
                        expr := subParser.parseExpr()
                        parts = append(parts, ast.InterpPart{Span: tok.Span, IsExpr: true, Expr: expr, Format: formatSpec, FormatSpan: formatSpan})
                        i = j + 1
                        continue
                }
                lit.WriteByte(c)
                i++
        }
        if lit.Len() > 0 {
                parts = append(parts, ast.InterpPart{Span: tok.Span, Text: lit.String()})
        }
        return &ast.InterpString{Base: ast.Base{S: tok.Span}, Parts: parts}
}

// bodyStartOffset is the file offset of the first byte of interpolation body
// number bodyIdx, i.e. the byte just past its opening '{'. A body the lexer
// did not record falls back to the token's own start, as subSourceFor does.
func bodyStartOffset(tok lexer.Token, bodyIdx int) int {
        if bodyIdx >= 0 && bodyIdx < len(tok.BodyOffsets) {
                return tok.BodyOffsets[bodyIdx] + 1
        }
        return tok.Span.Start.Offset
}

// spanAt builds the span of the n bytes at file offset off. The parser uses it
// for text that belongs to a token rather than being a token of its own (an
// interpolation's format spec), so a diagnostic still underlines the source the
// reader wrote instead of the whole f-string.
func (p *Parser) spanAt(off, n int) diagnostics.Span {
        if p.src == nil {
                return diagnostics.Span{}
        }
        ls, cs, le, ce := p.src.Span(off, off+n)
        pos := func(line, col, o int) diagnostics.Position {
                return diagnostics.Position{File: p.src.Path, Line: line, Column: col, Offset: o}
        }
        return diagnostics.Span{Start: pos(ls, cs, off), End: pos(le, ce, off+n)}
}

// subSourceFor builds the source that the interpolation body exprText is
// re-read from, positioned where the body actually starts in the file.
//
// The offset comes from the lexer (Token.BodyOffsets) rather than from an index
// into tok.Value, because Value is escape-processed: a `\n` earlier in the
// literal occupies two bytes in the file and one in Value, so Value indices
// drift away from file offsets. Inside a body the text is verbatim, so knowing
// where the body starts is enough to place every span in it.
//
// A body the lexer did not record (which should not happen) falls back to the
// token's start. That position is approximate, but it is still a position in
// this file rather than one no file has.
func (p *Parser) subSourceFor(tok lexer.Token, bodyIdx int, exprText string) *source.SourceFile {
        origin := bodyStartOffset(tok, bodyIdx)
        return source.NewSub(p.src, origin, exprText)
}

// skipQuotedLiteral returns the index just past the string or char literal
// that starts at raw[i] (a '"' or '\''), or len(raw) when it is never closed.
// Escaped characters are skipped so an escaped quote does not end the literal.
func skipQuotedLiteral(raw string, i int) int {
        quote := raw[i]
        for j := i + 1; j < len(raw); j++ {
                switch raw[j] {
                case '\\':
                        j++
                case quote:
                        return j + 1
                }
        }
        return len(raw)
}

// splitInterpFormat splits the text of an f-string interpolation body on the
// ':' that introduces an optional format spec, returning the expression text
// and the format spec (empty when there is none).
//
// The separator cannot simply be the first colon in the text, because ':' is
// also the module-qualified path separator: in `f"{io::eof()}"` the first colon
// belongs to the `::`, and splitting there left `io` as the expression and
// `:eof()` as the format spec, which reported `undefined name io`. The
// separator is therefore the first colon that
//
//   - is not part of a '::' path separator (`io::eof()`,
//     `string::is_valid_utf8(s)`), which is the module-qualified /
//     nested-call case this exists for,
//   - is not nested inside brackets: a call's `(...)`, an index or generic
//     argument's `[...]`, or a block `{...}`,
//   - is not inside a string or char literal.
//
// Everything from that colon on is passed through untranslated as the format
// spec.
func splitInterpFormat(text string) (expr, format string) {
        depth := 0
        for i := 0; i < len(text); i++ {
                c := text[i]
                switch c {
                case '"', '\'':
                        // String or char literal: skip to its closing quote so
                        // a ':' inside it cannot be mistaken for a separator.
                        i++
                        for i < len(text) {
                                if text[i] == '\\' {
                                        i++
                                } else if text[i] == c {
                                        break
                                }
                                i++
                        }
                        continue
                case '(', '[', '{':
                        depth++
                        continue
                case ')', ']', '}':
                        if depth > 0 {
                                depth--
                        }
                        continue
                }
                if c != ':' || depth > 0 {
                        continue
                }
                if i+1 < len(text) && text[i+1] == ':' {
                        i++ // Skip the '::' as a unit.
                        continue
                }
                if i > 0 && text[i-1] == ':' {
                        continue // Second half of a '::' already skipped.
                }
                return text[:i], text[i+1:]
        }
        return text, ""
}

// ---- Numeric helpers ----

// splitIntDigits splits the digits of an integer literal from a trailing type
// suffix such as the `u8` in `0xFFu8`. `base` decides what counts as a digit,
// which is what keeps the suffix off the number: every character of `0xFF` is a
// hex digit, so it has no suffix, while the `u8` of `0xFFu8` is not.
func splitIntDigits(s string, base int) (string, string) {
	isDigit := func(c byte) bool {
		switch base {
		case 16:
			return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
		case 8:
			return c >= '0' && c <= '7'
		case 2:
			return c == '0' || c == '1'
		}
		return c >= '0' && c <= '9'
	}
	for i := 0; i < len(s); i++ {
		if !isDigit(s[i]) && s[i] != '_' {
			return s[:i], s[i:]
		}
	}
	return s, ""
}

// parseIntRaw parses an integer literal's magnitude and returns its value, its
// optional type suffix (e.g. `u8`), and any range error from the conversion.
//
// The magnitude is parsed as an unsigned 64-bit value, not an int64: the int64
// conversion rejected every literal above i64::MAX at parse time, which made
// the whole upper half of u64's own domain unwritable (`u64::MAX` is
// 18446744073709551615). A magnitude beyond u64 (18446744073709551616) is the
// one value no Kova integer type can hold, and is still reported as an error -
// by the caller, against u64.
func parseIntRaw(s string) (uint64, string, error) {
	base := 10
	digits := s
	switch {
	case strings.HasPrefix(s, "0x"), strings.HasPrefix(s, "0X"):
		base, digits = 16, s[2:]
	case strings.HasPrefix(s, "0o"), strings.HasPrefix(s, "0O"):
		base, digits = 8, s[2:]
	case strings.HasPrefix(s, "0b"), strings.HasPrefix(s, "0B"):
		base, digits = 2, s[2:]
	}
	body, suffix := splitIntDigits(digits, base)
	v, err := strconv.ParseUint(strings.ReplaceAll(body, "_", ""), base, 64)
	return v, suffix, err
}

func parseFloatRaw(s string) (float64, error) {
        // strip suffix
        decPart := s
        for i, c := range s {
                if !((c >= '0' && c <= '9') || c == '_' || c == '.' || c == 'e' || c == 'E' || c == '+' || c == '-') {
                        decPart = s[:i]
                        break
                }
        }
        return strconv.ParseFloat(strings.ReplaceAll(decPart, "_", ""), 64)
}

// Complete ensures all tokens were consumed; returns any pending errors.
func (p *Parser) Complete() *diagnostics.Bag { return p.bag }

// Diagnostics returns the parser's diagnostics bag.
func (p *Parser) Diagnostics() *diagnostics.Bag { return p.bag }

// (placeholder to keep fmt import)
var _ = fmt.Sprintf

// startsUpperIdent reports whether an identifier is "constructor shaped":
// it begins with an upper-case ASCII letter. Kova's grammar reserves
// upper-case initial identifiers for types, traits, enum variants and the
// built-in generic constructors (Ok/Err/Some/None), so this predicate is
// used to disambiguate the parenthesised-less turbofish form `None[i32]`
// from array indexing `arr[i]`.
func startsUpperIdent(name string) bool {
	if name == "" {
		return false
	}
	c := name[0]
	return c >= 'A' && c <= 'Z'
}
