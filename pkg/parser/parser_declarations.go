package parser

import (
	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
	"github.com/kova/kova-compiler/pkg/lexer"
)

// ---- Items ----

// parseItem parses one top-level item, returning nil when the construct could
// not be parsed so the caller simply adds nothing.
//
// The indirection matters: a parser that rejects its own header returns a nil
// *ast.FnDecl (and so on), and storing that pointer in an ast.Item produces an
// interface that is *not* nil. Unless it is converted back, the rejected
// declaration reaches the AST and the first consumer that dereferences it
// panics: `fn use() -> i32 { .. }` used to hang the parser, and once it is
// merely rejected it would have crashed the type checker instead.
func (p *Parser) parseItem() ast.Item {
	it := p.parseItemInner()
	if failedItem(it) {
		return nil
	}
	return it
}

// failedItem reports whether v is a missing declaration. It covers both the
// plain nil interface and the typed-nil pointer hiding inside it, which is how
// a rejected item must be told apart from the "let" items that share the
// ast.Item interface but are values rather than pointers.
func failedItem(v any) bool {
	switch t := v.(type) {
	case nil:
		return true
	case *ast.FnDecl:
		return t == nil
	case *ast.StructDecl:
		return t == nil
	case *ast.EnumDecl:
		return t == nil
	case *ast.TraitDecl:
		return t == nil
	case *ast.ImplDecl:
		return t == nil
	case *ast.ModDecl:
		return t == nil
	case *ast.UseDecl:
		return t == nil
	case *ast.ConstDecl:
		return t == nil
	case *ast.StaticDecl:
		return t == nil
	case *ast.TypeAliasDecl:
		return t == nil
	case *ast.MacroDef:
		return t == nil
	}
	return false
}

func (p *Parser) parseItemInner() ast.Item {
	attrs := p.parseAttributes()

	vis := ast.VisPrivate
	if p.accept(lexer.KwPub) {
		vis = ast.VisPub
	}

	switch p.peek().Kind {
	case lexer.KwFn:
		return p.parseFn(attrs, vis)
	case lexer.KwStruct:
		return p.parseStruct(attrs, vis)
	case lexer.KwEnum:
		return p.parseEnum(attrs, vis)
	case lexer.KwTrait:
		return p.parseTrait(attrs, vis)
	case lexer.KwImpl:
		return p.parseImpl(attrs, vis)
	case lexer.KwConst:
		return p.parseConst(attrs, vis)
	case lexer.KwStatic:
		return p.parseStatic(attrs, vis)
	case lexer.KwType:
		return p.parseTypeAlias(attrs, vis)
	case lexer.KwMod:
		return p.parseMod(attrs, vis)
	case lexer.KwMacro:
		return p.parseMacroDef()
	case lexer.KwUse:
		return p.parseUse(attrs, vis)
	case lexer.KwComptime:
		// comptime fn / comptime let
		p.advance()
		switch p.peek().Kind {
		case lexer.KwFn:
			fn := p.parseFn(attrs, vis)
			if fn == nil {
				return nil
			}
			fn.IsComptime = true
			return fn
		case lexer.KwConst:
			c := p.parseConst(attrs, vis)
			if c == nil {
				return nil
			}
			c.IsComptime = true
			return c
		case lexer.KwLet:
			return p.parseComptimeLet(attrs)
		default:
			p.errorf(diagnostics.EParse013, p.peek().Span, "expected 'fn', 'const', or 'let' after 'comptime'")
			p.synchronize()
			return nil
		}
	case lexer.KwAsync:
		// async fn
		p.advance()
		if !p.check(lexer.KwFn) {
			p.errorf(diagnostics.EParse010, p.peek().Span, "expected 'fn' after 'async'")
			p.synchronize()
			return nil
		}
		fn := p.parseFn(attrs, vis)
		if fn == nil {
			return nil
		}
		fn.IsAsync = true
		return fn
	case lexer.KwExtern:
		// extern "C" fn ...
		p.advance()
		// optional ABI string
		if p.check(lexer.TokenStringLit) || p.check(lexer.OpMinus) {
			p.advance()
		}
		if !p.check(lexer.KwFn) {
			p.errorf(diagnostics.EParse011, p.peek().Span, "expected 'fn' after 'extern'")
			p.synchronize()
			return nil
		}
		fn := p.parseFn(attrs, vis)
		if fn == nil {
			return nil
		}
		fn.IsExtern = true
		return fn
	default:
		p.errorf(diagnostics.EParse027, p.peek().Span, "unexpected token %s at top level", p.peek().Kind)
		p.synchronize()
		return nil
	}
}

// skipItem discards the remainder of the declaration that starts at the current
// token, up to and including the '{ .. }' body that closes it or the ';' that
// terminates it. Recovery code calls it when an item's header is unusable: the
// cursor must not be left sitting on the offending token, or the enclosing loop
// (which only knows it must make progress) would report the same problem again
// and again.
//
// A '{' at depth 0 belongs to the item, so the matching '}' closes it; a '}'
// seen at depth 0 cannot belong to this item and is left for the caller to
// report, which keeps a stray brace inside a block from swallowing the block's
// terminator.
func (p *Parser) skipItem() {
	depth := 0
	for !p.atEnd() {
		switch p.peek().Kind {
		case lexer.OpLBrace:
			depth++
		case lexer.OpRBrace:
			if depth == 0 {
				return
			}
			depth--
			if depth == 0 {
				p.advance()
				return
			}
		case lexer.OpSemi:
			if depth == 0 {
				p.advance()
				return
			}
		}
		p.advance()
	}
}

func (p *Parser) parseFn(attrs []ast.Attribute, vis ast.Visibility) *ast.FnDecl {
	startTok := p.expect(lexer.KwFn, "'fn'")
	fn := &ast.FnDecl{Visibility: vis, Attrs: attrs}
	// A keyword is a valid token but not a valid identifier, so `fn use()`
	// names nothing. Report it once and skip the rest of the item: the old
	// code let expect() merely *report* the mismatch, still built an unnamed
	// FnDecl and returned with the cursor untouched, which made the top-level
	// loop re-parse the same token forever (the compiler hung on
	// `fn use() -> i32 { return 1; }` and grew the diagnostics bag until it
	// ran out of memory).
	nameTok, ok := p.expectName("function name")
	if !ok {
		p.skipItem()
		return nil
	}
	fn.Name = nameTok.Value
	fn.S = p.spanFrom(startTok)

	// Generics
	if p.check(lexer.OpLBracket) {
		fn.Generics = p.parseGenericParams()
	}

	// Parameters
	p.expect(lexer.OpLParen, "'('")
	for !p.check(lexer.OpRParen) && !p.atEnd() {
		param := p.parseParam()
		fn.Params = append(fn.Params, param)
		if !p.accept(lexer.OpComma) {
			break
		}
	}
	p.expect(lexer.OpRParen, "')'")

	// Return type
	if p.accept(lexer.OpArrow) {
		fn.RetType = p.parseType()
	}

	// Where clauses
	if p.check(lexer.KwWhere) {
		fn.WhereClauses = append(fn.WhereClauses, p.parseWhereClauses()...)
	}

	// Body or semicolon
	if p.accept(lexer.OpSemi) {
		// declaration only (trait method or extern)
		return fn
	}
	if p.check(lexer.OpLBrace) {
		fn.Body = p.parseBlock()
		fn.S = p.spanFrom(startTok)
		return fn
	}
	p.errorf(diagnostics.EParse018, p.peek().Span, "expected function body or ';'")
	return fn
}

func (p *Parser) parseParam() ast.Param {
	// self | &self | &mut self | name : type [= default]
	if p.check(lexer.KwSelf) {
		tok := p.advance()
		return ast.Param{Span: tok.Span, Name: "self", IsSelf: true}
	}
	if p.check(lexer.OpAnd) {
		startTok := p.peek()
		p.advance()
		isMut := false
		if p.accept(lexer.KwMut) {
			isMut = true
		}
		if p.check(lexer.KwSelf) {
			tok := p.advance()
			return ast.Param{
				Span:      diagnostics.Span{Start: startTok.Span.Start, End: tok.Span.End},
				Name:      "self",
				IsRefSelf: true,
				IsMutSelf: isMut,
			}
		}
		// Otherwise: this is a reference type for an ordinary param name.
		// Backtrack by synthesizing the & into the type.
		// We need a name first though.
	}
	nameTok := p.expect(lexer.TokenIdent, "parameter name")
	pm := ast.Param{Span: nameTok.Span, Name: nameTok.Value}
	p.expect(lexer.OpColon, "':'")
	pm.Type = p.parseType()
	// Default value
	if p.accept(lexer.OpAssign) {
		pm.Default = p.parseExpr()
	}
	return pm
}

func (p *Parser) parseGenericParams() []ast.GenericParam {
	p.expect(lexer.OpLBracket, "'['")
	var out []ast.GenericParam
	for !p.check(lexer.OpRBracket) && !p.atEnd() {
		// Check for a compile-time value parameter. Two spellings denote the
		// same parameter: `comptime name: type` (the original) and
		// `const name: type` (the Rust-style const-generic spelling of PRD
		// p3-07 section 7). Both set IsComptimeValue, so monomorphization keys
		// on the value either way.
		if p.check(lexer.KwComptime) || p.check(lexer.KwConst) {
			p.advance() // consume 'comptime' or 'const'
			nameTok := p.expect(lexer.TokenIdent, "comptime parameter name")
			gp := ast.GenericParam{
				Span:            nameTok.Span,
				Name:            nameTok.Value,
				IsComptimeValue: true,
			}
			// Expect `: type`
			p.expect(lexer.OpColon, "':' (comptime value type)")
			gp.ValueType = p.parseType()
			// Optional default value: `= expr`
			if p.accept(lexer.OpAssign) {
				gp.DefaultExpr = p.parseExpr()
			}
			out = append(out, gp)
			if !p.accept(lexer.OpComma) {
				break
			}
			continue
		}
		// Ordinary type parameter: `name: bounds = default`
		// Also handle `infer name: bounds` (infer-only parameter).
		// Also handle `...name` (variadic type parameter).
		if p.check(lexer.TokenIdent) && p.peek().Value == "infer" {
			p.advance() // consume 'infer'
			nameTok := p.expect(lexer.TokenIdent, "infer-only parameter name")
			gp := ast.GenericParam{Span: nameTok.Span, Name: nameTok.Value, InferOnly: true}
			if p.accept(lexer.OpColon) {
				for !p.check(lexer.OpComma) && !p.check(lexer.OpRBracket) && !p.atEnd() {
					gp.Bounds = append(gp.Bounds, p.parseType())
					if !p.accept(lexer.OpPlus) {
						break
					}
				}
			}
			out = append(out, gp)
			if !p.accept(lexer.OpComma) {
				break
			}
			continue
		}
		// Variadic: `...T`
		if p.check(lexer.OpDotDot) && p.peekN(1).Kind == lexer.OpDot {
			p.advance() // consume ..
			p.advance() // consume .
			nameTok := p.expect(lexer.TokenIdent, "variadic parameter name")
			gp := ast.GenericParam{Span: nameTok.Span, Name: nameTok.Value, IsVariadic: true}
			out = append(out, gp)
			if !p.accept(lexer.OpComma) {
				break
			}
			continue
		}
		nameTok := p.expect(lexer.TokenIdent, "generic parameter name")
		gp := ast.GenericParam{Span: nameTok.Span, Name: nameTok.Value}
		// Lifetime? skip (we don't support lifetime params in this version)
		if p.accept(lexer.OpColon) {
			for !p.check(lexer.OpComma) && !p.check(lexer.OpRBracket) && !p.atEnd() {
				gp.Bounds = append(gp.Bounds, p.parseType())
				if !p.accept(lexer.OpPlus) {
					break
				}
			}
		}
		if p.accept(lexer.OpAssign) {
			gp.Default = p.parseType()
		}
		out = append(out, gp)
		if !p.accept(lexer.OpComma) {
			break
		}
	}
	p.expect(lexer.OpRBracket, "']'")
	return out
}

// parseWhereClauses parses `where` and the comma-separated predicate list that
// follows it.
//
// One `where` may introduce several predicates - PRD p3-01 section 4 asks for
// `where T: Read + Debug, U: Write + Clone` - and a declaration that stopped
// after the first one would silently drop the rest, which for a bound means
// never checking it. Parsing the list in one place also gives every declaration
// kind the same syntax: functions, methods, structs, enums, traits and impls all
// call this, so `where` cannot mean different things depending on where it is
// written.
//
// A second `where` keyword after the list (`where T: A where U: B`) is accepted
// as well; the pre-p3-01 parser already tolerated that spelling, so treating it
// as an error would have broken a shape nothing complains about today.
//
// A `where` that names no bound and no predicate is reported here: there is
// nothing for the checker to resolve, and the alternative - emitting an empty
// clause - reads as "no constraint" for a construct whose whole job is to state
// one.
func (p *Parser) parseWhereClauses() []ast.WhereClause {
	var out []ast.WhereClause
	for p.check(lexer.KwWhere) {
		whereTok := p.advance() // 'where'
		if p.check(lexer.OpLBrace) || p.check(lexer.OpSemi) || p.atEnd() {
			p.bag.Error(diagnostics.EWhereParse, whereTok.Span,
				"a where clause needs a bound (`T: Trait`) or a compile-time predicate (`N > 0`)")
			break
		}
		for {
			wc := p.parseWherePredicate()
			if len(wc.Bounds) == 0 && wc.Predicate == nil {
				p.bag.Error(diagnostics.EWhereParse, wc.Span,
					"a where clause needs a bound (`T: Trait`) or a compile-time predicate (`N > 0`)")
			}
			out = append(out, wc)
			if !p.accept(lexer.OpComma) {
				break
			}
			if p.check(lexer.OpLBrace) || p.check(lexer.OpSemi) || p.atEnd() {
				break // trailing comma
			}
		}
	}
	return out
}

// parseWherePredicate parses ONE predicate of a `where` clause, without the
// `where` keyword and without consuming a following comma: either a trait
// constraint (`T: Clone + Debug`) or a compile-time predicate (`N > 0`). Callers
// go through parseWhereClauses, which owns the keyword and the comma list, so
// the two spellings a caller sees are always a list.
//
// The span is the predicate's first token rather than the `where` keyword: a
// diagnostic about `U: Write` has to point at `U`, not at the word six columns
// to its left. Each predicate of a list therefore carries its own location.
func (p *Parser) parseWherePredicate() ast.WhereClause {
	wc := ast.WhereClause{Span: p.peek().Span}
	// Check if this is a predicate (e.g. `where N > 0`) vs a
	// trait constraint (e.g. `where T: Clone`). Predicates have
	// comparison operators (<, >, <=, >=, ==, !=) after the first
	// expression, while trait constraints have `:`.
	//
	// Strategy: parse the first type, then check if the next token
	// is `:` (trait constraint) or a comparison operator (predicate).
	// If it's a comparison, re-parse the whole thing as an expression.
	if p.check(lexer.OpLT) || p.check(lexer.OpGT) || p.check(lexer.OpLE) || p.check(lexer.OpGE) || p.check(lexer.OpEqEq) || p.check(lexer.OpNotEq) {
		// This looks like a predicate — but we need the left-hand side.
		// The left-hand side is already a comptime value name. Re-parse
		// as an expression: save position, try expression parse.
		savePos := p.pos
		errCountBefore := len(p.bag.Errors())
		expr := p.parseExpr()
		if p.bag.HasErrors() && len(p.bag.Errors()) > errCountBefore {
			// Expression parse failed — backtrack and try type:bounds.
			p.pos = savePos
			p.bag.DiscardAfter(errCountBefore)
		} else {
			wc.Predicate = expr
			wc.IsPredicate = true
			return wc
		}
	}
	// Parse as trait constraint: Target: Bounds.
	wc.Target = p.parseType()
	if p.accept(lexer.OpColon) {
		for !p.check(lexer.OpLBrace) && !p.check(lexer.OpSemi) && !p.check(lexer.OpComma) && !p.atEnd() {
			wc.Bounds = append(wc.Bounds, p.parseType())
			if !p.accept(lexer.OpPlus) {
				break
			}
		}
	} else {
		// No colon after type — might be a predicate we didn't detect.
		// Try to parse the rest as a comparison expression.
		if p.check(lexer.OpLT) || p.check(lexer.OpGT) || p.check(lexer.OpLE) || p.check(lexer.OpGE) || p.check(lexer.OpEqEq) || p.check(lexer.OpNotEq) {
			if nt, ok := wc.Target.(*ast.NamedType); ok && len(nt.Path) == 1 {
				opTok := p.advance()
				// Map token kind to operator string.
				op := ""
				switch opTok.Kind {
				case lexer.OpLT:
					op = "<"
				case lexer.OpGT:
					op = ">"
				case lexer.OpLE:
					op = "<="
				case lexer.OpGE:
					op = ">="
				case lexer.OpEqEq:
					op = "=="
				case lexer.OpNotEq:
					op = "!="
				}
				rhs := p.parseExpr()
				wc.Predicate = &ast.BinaryExpr{
					Op: op,
					L:  &ast.Ident{Path: []string{nt.Path[0]}},
					R:  rhs,
				}
				wc.IsPredicate = true
				wc.Target = nil
				return wc
			}
		}
	}
	return wc
}

func (p *Parser) parseStruct(attrs []ast.Attribute, vis ast.Visibility) *ast.StructDecl {
	startTok := p.expect(lexer.KwStruct, "'struct'")
	sd := &ast.StructDecl{Visibility: vis, Attrs: attrs}
	// Check if attrs included @attribute or @annotation
	for _, a := range attrs {
		if a.Name == "attribute" || a.Name == "annotation" {
			sd.IsAttribute = true
		}
	}
	nameTok, ok := p.expectName("struct name")
	if !ok {
		p.skipItem()
		return nil
	}
	sd.Name = nameTok.Value
	if p.check(lexer.OpLBracket) {
		sd.Generics = p.parseGenericParams()
	}
	if p.check(lexer.KwWhere) {
		sd.WhereClauses = append(sd.WhereClauses, p.parseWhereClauses()...)
	}
	// Body
	if p.accept(lexer.OpSemi) {
		// Forward declaration / opaque struct
		sd.S = p.spanFrom(startTok)
		return sd
	}
	p.expect(lexer.OpLBrace, "'{'")
	for !p.check(lexer.OpRBrace) && !p.atEnd() {
		field := ast.FieldDecl{}
		if p.accept(lexer.KwPub) {
			field.IsPub = true
		}
		nameTok := p.expect(lexer.TokenIdent, "field name")
		field.Span = nameTok.Span
		field.Name = nameTok.Value
		p.expect(lexer.OpColon, "':'")
		field.Type = p.parseType()
		if p.accept(lexer.OpAssign) {
			field.Default = p.parseExpr()
		}
		p.accept(lexer.OpComma)
		sd.Fields = append(sd.Fields, field)
	}
	p.expect(lexer.OpRBrace, "'}'")
	sd.S = p.spanFrom(startTok)
	return sd
}

func (p *Parser) parseEnum(attrs []ast.Attribute, vis ast.Visibility) *ast.EnumDecl {
	startTok := p.expect(lexer.KwEnum, "'enum'")
	ed := &ast.EnumDecl{Visibility: vis, Attrs: attrs}
	nameTok, ok := p.expectName("enum name")
	if !ok {
		p.skipItem()
		return nil
	}
	ed.Name = nameTok.Value
	if p.check(lexer.OpLBracket) {
		ed.Generics = p.parseGenericParams()
	}
	if p.check(lexer.KwWhere) {
		ed.WhereClauses = append(ed.WhereClauses, p.parseWhereClauses()...)
	}
	p.expect(lexer.OpLBrace, "'{'")
	for !p.check(lexer.OpRBrace) && !p.atEnd() {
		// expectName only *reports* a mismatch; it does not consume the
		// offending token. Without the explicit skipVariant() below, a token
		// that cannot begin a variant (e.g. the '<' of `enum Wrap<T>`) is
		// re-reported on every iteration until maxParseErrors stops the loop,
		// so `enum Wrap<T> { .. }` yielded ~1000 identical diagnostics and, on
		// the unbounded original, ran the process out of memory.
		nameTok, ok := p.expectName("variant name")
		if !ok {
			p.skipVariant()
			continue
		}
		v := ast.EnumVariant{Span: nameTok.Span, Name: nameTok.Value, IsUnit: true}
		if p.check(lexer.OpLParen) {
			// tuple variant: Name(T, U, ...)
			p.advance()
			v.IsTuple = true
			v.IsUnit = false
			for !p.check(lexer.OpRParen) && !p.atEnd() {
				ft := p.parseType()
				v.Fields = append(v.Fields, ast.FieldDecl{Type: ft, Span: ft.Span()})
				if !p.accept(lexer.OpComma) {
					break
				}
			}
			p.expect(lexer.OpRParen, "')'")
		} else if p.check(lexer.OpLBrace) {
			// struct variant: Name { x: T, y: U }
			v.IsUnit = false
			p.advance()
			for !p.check(lexer.OpRBrace) && !p.atEnd() {
				fStart := p.peek()
				fname := p.expect(lexer.TokenIdent, "field name")
				p.expect(lexer.OpColon, "':'")
				ft := p.parseType()
				v.Fields = append(v.Fields, ast.FieldDecl{Name: fname.Value, Type: ft, Span: fStart.Span})
				p.accept(lexer.OpComma)
			}
			p.expect(lexer.OpRBrace, "'}'")
		}
		if p.accept(lexer.OpAssign) {
			v.Discrim = p.parseExpr()
		}
		p.accept(lexer.OpComma)
		ed.Variants = append(ed.Variants, v)
	}
	p.expect(lexer.OpRBrace, "'}'")
	ed.S = p.spanFrom(startTok)
	return ed
}

// skipVariant resynchronizes after a token that cannot begin an enum variant.
// It always consumes at least one token and stops after the next ',' (which it
// consumes) or before a '}' (which it leaves for the variant loop to close), so
// the loop in parseEnum is guaranteed to make forward progress instead of
// re-reporting the same error until the diagnostics budget runs out.
func (p *Parser) skipVariant() {
	for !p.atEnd() {
		switch p.peek().Kind {
		case lexer.OpComma:
			p.advance()
			return
		case lexer.OpRBrace:
			return
		}
		p.advance()
	}
}

func (p *Parser) parseTrait(attrs []ast.Attribute, vis ast.Visibility) *ast.TraitDecl {
	startTok := p.expect(lexer.KwTrait, "'trait'")
	td := &ast.TraitDecl{Visibility: vis, Attrs: attrs}
	nameTok, ok := p.expectName("trait name")
	if !ok {
		p.skipItem()
		return nil
	}
	td.Name = nameTok.Value
	if p.check(lexer.OpLBracket) {
		td.Generics = p.parseGenericParams()
	}
	// supertraits:  trait Foo: Bar + Baz { ... }
	if p.accept(lexer.OpColon) {
		for !p.check(lexer.OpLBrace) && !p.atEnd() {
			td.Supertraits = append(td.Supertraits, p.parseType())
			if !p.accept(lexer.OpPlus) {
				break
			}
		}
	}
	if p.check(lexer.KwWhere) {
		td.WhereClauses = append(td.WhereClauses, p.parseWhereClauses()...)
	}
	p.expect(lexer.OpLBrace, "'{'")
	for !p.check(lexer.OpRBrace) && !p.atEnd() {
		// Each member is a fn, const, or type alias.
		mAttrs := p.parseAttributes()
		mVis := ast.VisPrivate
		if p.accept(lexer.KwPub) {
			mVis = ast.VisPub
		}
		var member ast.Node
		switch p.peek().Kind {
		case lexer.KwFn:
			member = p.parseFn(mAttrs, mVis)
		case lexer.KwConst:
			member = p.parseConst(mAttrs, mVis)
		case lexer.KwType:
			// `type Item` / `type Item: Copy` is an associated type the impls
			// must supply (PRD p3-02); `type Item = i32` additionally carries a
			// default. Either way it is not a member method, so it is recorded
			// on the declaration rather than in Members.
			if at := p.parseAssocType(mAttrs, mVis); at != nil {
				td.AssocTypes = append(td.AssocTypes, at)
			}
			continue
		default:
			p.errorf(diagnostics.EParse017, p.peek().Span, "expected fn/const/type in trait body")
			p.skipItem()
			continue
		}
		if failedItem(member) {
			continue
		}
		td.Members = append(td.Members, ast.TraitMember{Node: member})
	}
	p.expect(lexer.OpRBrace, "'}'")
	td.S = p.spanFrom(startTok)
	return td
}

func (p *Parser) parseImpl(attrs []ast.Attribute, vis ast.Visibility) *ast.ImplDecl {
	startTok := p.expect(lexer.KwImpl, "'impl'")
	id := &ast.ImplDecl{Visibility: vis, Attrs: attrs}
	if p.check(lexer.OpLBracket) {
		id.Generics = p.parseGenericParams()
	}
	// Parse a type, optionally followed by 'for' Trait
	t1 := p.parseType()
	if p.accept(lexer.KwFor) {
		id.Trait = t1
		id.Type = p.parseType()
	} else {
		id.Type = t1
	}
	if p.check(lexer.KwWhere) {
		id.WhereClauses = append(id.WhereClauses, p.parseWhereClauses()...)
	}
	p.expect(lexer.OpLBrace, "'{'")
	for !p.check(lexer.OpRBrace) && !p.atEnd() {
		mAttrs := p.parseAttributes()
		mVis := ast.VisPrivate
		if p.accept(lexer.KwPub) {
			mVis = ast.VisPub
		}
		// Skip async/comptime modifiers
		isAsync := false
		isComptime := false
		for {
			if p.check(lexer.KwAsync) {
				isAsync = true
				p.advance()
			} else if p.check(lexer.KwComptime) {
				isComptime = true
				p.advance()
			} else {
				break
			}
		}
		// `type Item = i32` binds an associated type the implemented trait
		// declares (PRD p3-02). It sits in the impl body beside the methods
		// because it belongs to this impl, not to the owner type.
		if p.check(lexer.KwType) {
			if at := p.parseAssocType(mAttrs, mVis); at != nil {
				id.AssocTypes = append(id.AssocTypes, at)
			}
			continue
		}
		if !p.check(lexer.KwFn) {
			p.errorf(diagnostics.EParse012, p.peek().Span, "expected 'fn' or 'type' in impl body")
			p.skipItem()
			continue
		}
		fn := p.parseFn(mAttrs, mVis)
		if fn == nil {
			continue
		}
		fn.IsAsync = isAsync
		fn.IsComptime = isComptime
		id.Methods = append(id.Methods, fn)
	}
	p.expect(lexer.OpRBrace, "'}'")
	id.S = p.spanFrom(startTok)
	return id
}

func (p *Parser) parseConst(attrs []ast.Attribute, vis ast.Visibility) *ast.ConstDecl {
	startTok := p.expect(lexer.KwConst, "'const'")
	cd := &ast.ConstDecl{Visibility: vis, Attrs: attrs}
	nameTok, ok := p.expectName("constant name")
	if !ok {
		p.skipItem()
		return nil
	}
	cd.Name = nameTok.Value
	// The type annotation is optional, like `let`'s: `const N = 3` infers the
	// type from the initializer, and `const N: i32 = 3` states it. Requiring
	// the annotation used to reject the natural spelling with
	// "expected ':', found =" at the `=`, so the two forms disagreed with
	// `let` for no reason.
	if p.accept(lexer.OpColon) {
		cd.Type = p.parseType()
	}
	p.expect(lexer.OpAssign, "'='")
	cd.Value = p.parseExpr()
	p.accept(lexer.OpSemi)
	cd.S = p.spanFrom(startTok)
	return cd
}

// parseConstStmt reports a `const` written in statement position and consumes
// it, so the rest of the block still parses.
//
// A `const` is an item: it is registered in the module's symbol table before
// any body is lowered, which is what lets every use fold to the constant's
// value. A declaration inside a block has no item list to be registered in, so
// accepting it here would produce a name that no use can resolve - exactly the
// "declared but not in scope" failure this feature exists to remove. The
// declaration site is the only place that can say so, and it is also the only
// place where the fix (`let`) is obvious, so the diagnostic is emitted here and
// the declaration is consumed for recovery.
func (p *Parser) parseConstStmt() ast.Stmt {
	startTok := p.advance() // 'const'
	p.errorf(diagnostics.EParse003, startTok.Span, "`const` declarations are only allowed at item level; use `let` for a local binding")
	cd := &ast.ConstDecl{}
	cd.S = p.spanFrom(startTok)
	if nameTok, ok := p.expectName("constant name"); ok {
		cd.Name = nameTok.Value
		if p.accept(lexer.OpColon) {
			cd.Type = p.parseType()
		}
		if p.accept(lexer.OpAssign) {
			cd.Value = p.parseExpr()
		}
	}
	p.accept(lexer.OpSemi)
	return nil
}

func (p *Parser) parseStatic(attrs []ast.Attribute, vis ast.Visibility) *ast.StaticDecl {
	startTok := p.expect(lexer.KwStatic, "'static'")
	sd := &ast.StaticDecl{Visibility: vis, Attrs: attrs}
	if p.accept(lexer.KwMut) {
		sd.IsMut = true
	}
	nameTok, ok := p.expectName("static name")
	if !ok {
		p.skipItem()
		return nil
	}
	sd.Name = nameTok.Value
	p.expect(lexer.OpColon, "':'")
	sd.Type = p.parseType()
	p.expect(lexer.OpAssign, "'='")
	sd.Value = p.parseExpr()
	p.accept(lexer.OpSemi)
	sd.S = p.spanFrom(startTok)
	return sd
}

func (p *Parser) parseTypeAlias(attrs []ast.Attribute, vis ast.Visibility) *ast.TypeAliasDecl {
	startTok := p.expect(lexer.KwType, "'type'")
	td := &ast.TypeAliasDecl{Visibility: vis, Attrs: attrs}
	nameTok, ok := p.expectName("type name")
	if !ok {
		p.skipItem()
		return nil
	}
	td.Name = nameTok.Value
	if p.check(lexer.OpLBracket) {
		td.Generics = p.parseGenericParams()
	}
	p.expect(lexer.OpAssign, "'='")
	td.Type = p.parseType()
	p.accept(lexer.OpSemi)
	td.S = p.spanFrom(startTok)
	return td
}

// parseAssocType parses an associated-type member of a trait or impl body (PRD
// p3-02): `type Item`, `type Item: Copy`, `type Item = i32`, and in a trait also
// the defaulted `type Item: Copy = i32`. The node is the TypeAliasDecl that
// already carries a name, an optional type and bounds; what makes it an
// associated type rather than a file-level alias is the position, and the one
// grammar difference that follows from it - the `=` is optional, because a trait
// declares the type and its impls supply it.
func (p *Parser) parseAssocType(attrs []ast.Attribute, vis ast.Visibility) *ast.TypeAliasDecl {
	startTok := p.expect(lexer.KwType, "'type'")
	td := &ast.TypeAliasDecl{Visibility: vis, Attrs: attrs}
	nameTok, ok := p.expectName("associated type name")
	if !ok {
		p.skipItem()
		return nil
	}
	td.Name = nameTok.Value
	// `type Item: Copy + Clone`
	if p.accept(lexer.OpColon) {
		for {
			td.Bounds = append(td.Bounds, p.parseType())
			if !p.accept(lexer.OpPlus) {
				break
			}
		}
	}
	if p.accept(lexer.OpAssign) {
		td.Type = p.parseType()
	}
	p.accept(lexer.OpSemi)
	td.S = p.spanFrom(startTok)
	return td
}

func (p *Parser) parseMod(attrs []ast.Attribute, vis ast.Visibility) *ast.ModDecl {
	startTok := p.expect(lexer.KwMod, "'mod'")
	md := &ast.ModDecl{Visibility: vis, Attrs: attrs}
	nameTok, ok := p.expectName("module name")
	if !ok {
		p.skipItem()
		return nil
	}
	md.Name = nameTok.Value
	if p.accept(lexer.OpSemi) {
		md.S = p.spanFrom(startTok)
		return md
	}
	if p.check(lexer.OpLBrace) {
		// `mod foo { ... }`: the body belongs to the module `foo` and has no
		// file to resolve, so it is parsed as a list of items rather than as a
		// block of statements (see parseModuleBody).
		md.Inline = true
		md.Items = p.parseModuleBody()
	}
	// A `mod foo` with neither `;` nor `{` is accepted as a file module. The
	// terminator is optional in practice -- the repository's own fixtures and
	// unit tests write the bare `mod foo` form -- and no other item can follow
	// a module name on the same declaration, so there is nothing to diagnose.
	md.S = p.spanFrom(startTok)
	return md
}

// parseModuleBody parses the braced body of an inline module, which is a list of
// *items*: `mod inner { pub fn helper() -> i32 { return 7; } }`.
//
// The body must not be read as a block of statements. parseBlock would hand
// `pub`, `fn` and `->` to the expression parser and report three cascading
// "expected expression" errors for a perfectly ordinary inline module.
//
// The loop mirrors ParseFile, including its forward-progress guard: item
// parsers resynchronize but several recovery paths stop *at* the offending
// token, and a body that never consumes anything would append diagnostics until
// the bag was exhausted instead of terminating.
func (p *Parser) parseModuleBody() []ast.Item {
	items := []ast.Item{}
	p.expect(lexer.OpLBrace, "'{'")
	for !p.check(lexer.OpRBrace) && !p.atEnd() {
		// Skip stray semicolons, as at top level.
		if p.peek().Kind == lexer.OpSemi {
			p.advance()
			continue
		}
		start := p.pos
		item := p.parseItem()
		if item != nil {
			items = append(items, item)
		}
		if p.pos == start && !p.atEnd() {
			p.errorf(diagnostics.EParse026, p.peek().Span, "unexpected %s in module body", tokenDescription(p.peek()))
			p.advance()
		}
	}
	p.expect(lexer.OpRBrace, "'}'")
	return items
}

func (p *Parser) parseMacroDef() *ast.MacroDef {
	startTok := p.expect(lexer.KwMacro, "'macro'")
	nameTok, ok := p.expectName("macro name")
	if !ok {
		p.skipItem()
		return nil
	}
	md := &ast.MacroDef{Name: nameTok.Value}
	// Parse parameters: ($a:expr, $b:ty, $($x:expr),* ...)
	p.expect(lexer.OpLParen, "'('")
	for !p.check(lexer.OpRParen) && !p.atEnd() {
		// Repetition? $($name:frag)sep* or +
		if p.check(lexer.OpDollar) && p.peekN(1).Kind == lexer.OpLParen {
			// Consume $( $name:frag )sep*
			p.advance() // $
			p.expect(lexer.OpLParen, "'('")
			p.expect(lexer.OpDollar, "'$'")
			innerName := p.expect(lexer.TokenIdent, "macro parameter name").Value
			p.expect(lexer.OpColon, "':'")
			innerFrag := p.expect(lexer.TokenIdent, "fragment type").Value
			p.expect(lexer.OpRParen, "')'")
			// Optional separator (a single token like ',' or ';')
			sep := ""
			if p.check(lexer.OpComma) {
				sep = ","
				p.advance()
			} else if p.check(lexer.OpSemi) {
				sep = ";"
				p.advance()
			}
			// Required repetition marker: '*' or '+'
			minCount := 0
			if p.accept(lexer.OpStar) {
				minCount = 0
			} else if p.accept(lexer.OpPlus) {
				minCount = 1
			} else {
				p.errorf(diagnostics.EParse009, p.peek().Span, "expected '*' or '+' after repetition pattern")
			}
			md.Params = append(md.Params, ast.MacroParam{
				Name:         innerName,
				Fragment:     innerFrag,
				IsRepetition: true,
				Separator:    sep,
				MinCount:     minCount,
			})
		} else {
			// Expect $name:fragment
			p.expect(lexer.OpDollar, "'$'")
			nameTok := p.expect(lexer.TokenIdent, "macro parameter name")
			p.expect(lexer.OpColon, "':'")
			fragTok := p.expect(lexer.TokenIdent, "fragment type")
			md.Params = append(md.Params, ast.MacroParam{
				Name:     nameTok.Value,
				Fragment: fragTok.Value,
			})
		}
		if !p.accept(lexer.OpComma) {
			break
		}
	}
	p.expect(lexer.OpRParen, "')'")
	// Parse body: { ... } — parse expressions with $ as substitution vars
	p.expect(lexer.OpLBrace, "'{'")
	p.inMacroBody = true
	for !p.check(lexer.OpRBrace) && !p.atEnd() {
		ex := p.parseExpr()
		md.Body = append(md.Body, ex)
		p.accept(lexer.OpSemi)
	}
	p.inMacroBody = false
	p.expect(lexer.OpRBrace, "'}'")
	md.S = p.spanFrom(startTok)
	return md
}

func (p *Parser) parseUse(attrs []ast.Attribute, vis ast.Visibility) *ast.UseDecl {
	startTok := p.expect(lexer.KwUse, "'use'")
	ud := &ast.UseDecl{Visibility: vis, Attrs: attrs}
	ud.Paths = append(ud.Paths, p.parseUsePath())
	for p.accept(lexer.OpComma) {
		ud.Paths = append(ud.Paths, p.parseUsePath())
	}
	p.accept(lexer.OpSemi)
	ud.S = p.spanFrom(startTok)
	return ud
}

func (p *Parser) parseUsePath() ast.UsePath {
	start := p.peek().Span
	up := ast.UsePath{Span: start}
	// Parse path segments. The first one is a path *head* in this member, so it
	// is where a retired root prefix is reported (`use crate::x;`).
	headTok := p.peek()
	up.Parts = append(up.Parts, p.parseUseSegment())
	p.rejectPathPrefix(up.Parts[0], headTok.Span)
	for p.accept(lexer.OpDoubleColon) {
		if p.accept(lexer.OpStar) {
			up.Glob = true
			break
		}
		if p.check(lexer.OpLBrace) {
			p.advance()
			for !p.check(lexer.OpRBrace) && !p.atEnd() {
				up.Group = append(up.Group, p.parseUsePath())
				if !p.accept(lexer.OpComma) {
					break
				}
			}
			p.expect(lexer.OpRBrace, "'}'")
			break
		}
		up.Parts = append(up.Parts, p.parseUseSegment())
	}
	// alias
	if p.accept(lexer.KwAs) {
		alias := p.expect(lexer.TokenIdent, "alias name")
		up.Alias = alias.Value
	}
	return up
}

// parseUseSegment reads one segment of a use path. Besides a plain identifier a
// use path may name one of the path keywords `self`, `super` and `nova`, so
// `use self::config::Config`, `use super::io` and `use nova::api::Client` all
// parse. The keyword is kept verbatim in the segment list: pkg/sema's use-tree
// expansion is what gives it a meaning (a leading `self` denotes the module the
// `use` is written in, a leading `super` its parent, `nova` the nova root), so
// the parser stays a pure syntax pass and needs no module tree of its own.
func (p *Parser) parseUseSegment() string {
	switch p.peek().Kind {
	case lexer.TokenIdent, lexer.KwSelf, lexer.KwSuper, lexer.KwNova:
		return p.advance().Value
	}
	p.expect(lexer.TokenIdent, "use path segment")
	return ""
}

// retirablePathPrefix is the one spelling Kova used to accept as a path root
// and no longer does. It is not a keyword: keeping it an ordinary identifier is
// what lets a program *write* it, so the compiler can answer with a diagnostic
// that names the replacement instead of a bare "expected expression, found
// crate". Every path parser calls rejectPathPrefix on the head segment, so
// there is exactly one rule and one message.
const retirablePathPrefix = "crate"

// pathPrefixReplacement is the spelling a retired prefix must be written as.
const pathPrefixReplacement = "nova::"

// rejectPathPrefix reports E-NAME-008 when a path is written with the retired
// root prefix. It is called on the *first* segment of a path only: a later
// segment spells a module or an item, and `a::crate` is an ordinary unresolved
// name rather than a root prefix.
func (p *Parser) rejectPathPrefix(seg string, span diagnostics.Span) {
	if seg != retirablePathPrefix {
		return
	}
	p.errorf(diagnostics.EName008, span,
		"`crate::` is not a Kova path prefix; write `%s` for the nova root", pathPrefixReplacement)
}

func (p *Parser) parseComptimeLet(attrs []ast.Attribute) ast.Item {
	// comptime let ...
	startTok := p.expect(lexer.KwLet, "'let'")
	pat := p.parsePattern()
	var t ast.Type
	if p.accept(lexer.OpColon) {
		t = p.parseType()
	}
	var init ast.Expr
	if p.accept(lexer.OpAssign) {
		init = p.parseExpr()
	}
	p.accept(lexer.OpSemi)
	return &ast.LetStmt{
		Base:       ast.Base{S: p.spanFrom(startTok)},
		IsComptime: true,
		Pattern:    pat,
		Type:       t,
		Init:       init,
	}
}
