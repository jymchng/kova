package parser

import (
        "github.com/kova/kova-compiler/pkg/ast"
        "github.com/kova/kova-compiler/pkg/diagnostics"
        "github.com/kova/kova-compiler/pkg/lexer"
)

// ---- Types ----

func (p *Parser) parseType() ast.Type {
        return p.parseTypePrec(0)
}

func (p *Parser) parseTypePrec(_ int) ast.Type {
        startTok := p.peek()
        // `<T as Trait>::Item` - the explicit associated-type projection (PRD
        // p3-02). The `<` cannot begin any other type in this position, so the
        // form is unambiguous; `<T>::Item` is accepted too, with the trait left
        // to be deduced from T's bounds.
        if p.check(lexer.OpLT) {
                p.advance()
                qualifier := p.parseType()
                traitName := ""
                if p.accept(lexer.KwAs) {
                        traitTok := p.expect(lexer.TokenIdent, "trait name")
                        traitName = traitTok.Value
                        for p.accept(lexer.OpDoubleColon) {
                                seg := p.expect(lexer.TokenIdent, "trait name")
                                traitName = seg.Value
                        }
                }
                p.expect(lexer.OpGT, "'>'")
                p.expect(lexer.OpDoubleColon, "'::'")
                nameTok := p.expect(lexer.TokenIdent, "associated type name")
                return &ast.ProjectionType{
                        Base:      ast.Base{S: p.spanFrom(startTok)},
                        Qualifier: qualifier,
                        Trait:     traitName,
                        Name:      nameTok.Value,
                }
        }
        // dyn Trait — trait object (fat pointer)
        if p.check(lexer.KwDyn) {
                p.advance()
                inner := p.parseType()
                // Wrap in a NamedType with path ["dyn", <trait path...>]
                // The checker recognizes this pattern and builds a TypeTraitObj.
                if nt, ok := inner.(*ast.NamedType); ok {
                        path := append([]string{"dyn"}, nt.Path...)
                        return &ast.NamedType{Base: ast.Base{S: p.spanFrom(startTok)}, Path: path}
                }
                return inner
        }
        // Reference
        if p.check(lexer.OpAnd) {
                p.advance()
                isMut := false
                if p.accept(lexer.KwMut) {
                        isMut = true
                }
                // lifetime 'name (we don't support lexing lifetimes yet, skip)
                inner := p.parseType()
                return &ast.RefType{Base: ast.Base{S: p.spanFrom(startTok)}, Inner: inner, IsMut: isMut}
        }
        // Pointer (raw): *T or *mut T  (we treat * in type position as raw pointer)
        if p.check(lexer.OpStar) {
                p.advance()
                isMut := false
                if p.accept(lexer.KwMut) {
                        isMut = true
                }
                inner := p.parseType()
                return &ast.PtrType{Base: ast.Base{S: p.spanFrom(startTok)}, Inner: inner, IsMut: isMut}
        }
        // Array [T; N] or slice [T]
        if p.check(lexer.OpLBracket) {
                p.advance()
                elem := p.parseType()
                if p.accept(lexer.OpSemi) {
                        len := p.parseExpr()
                        p.expect(lexer.OpRBracket, "']'")
                        return &ast.ArrayType{Base: ast.Base{S: p.spanFrom(startTok)}, Elem: elem, Len: len}
                }
                p.expect(lexer.OpRBracket, "']'")
                return &ast.SliceType{Base: ast.Base{S: p.spanFrom(startTok)}, Elem: elem}
        }
        // Tuple (T, U, ...) or unit ()
        if p.check(lexer.OpLParen) {
                p.advance()
                if p.accept(lexer.OpRParen) {
                        return &ast.UnitType{Base: ast.Base{S: p.spanFrom(startTok)}}
                }
                var members []ast.Type
                for {
                        members = append(members, p.parseType())
                        if !p.accept(lexer.OpComma) {
                                break
                        }
                        if p.check(lexer.OpRParen) {
                                break
                        }
                }
                p.expect(lexer.OpRParen, "')'")
                return &ast.TupleType{Base: ast.Base{S: p.spanFrom(startTok)}, Members: members}
        }
        // Function type: fn(T, U) -> R
        if p.check(lexer.KwFn) {
                p.advance()
                p.expect(lexer.OpLParen, "'('")
                var params []ast.Type
                for !p.check(lexer.OpRParen) && !p.atEnd() {
                        params = append(params, p.parseType())
                        if !p.accept(lexer.OpComma) {
                                break
                        }
                }
                p.expect(lexer.OpRParen, "')'")
                var ret ast.Type = &ast.UnitType{}
                if p.accept(lexer.OpArrow) {
                        ret = p.parseType()
                }
                return &ast.FnType{Base: ast.Base{S: p.spanFrom(startTok)}, Params: params, Ret: ret}
        }
        // Self, or the associated-type projection `Self::Item` (PRD p3-02)
        if p.check(lexer.KwSelfType) {
                tok := p.advance()
                if p.check(lexer.OpDoubleColon) {
                        p.advance()
                        nameTok := p.expect(lexer.TokenIdent, "associated type name")
                        return &ast.ProjectionType{
                                Base:          ast.Base{S: p.spanFrom(startTok)},
                                QualifierName: "Self",
                                Name:          nameTok.Value,
                        }
                }
                return &ast.SelfType{Base: ast.Base{S: tok.Span}}
        }
        // Named type with optional path
        if p.check(lexer.TokenIdent) || p.check(lexer.KwNova) {
                headTok := p.peek()
                path := []string{p.advance().Value}
                p.rejectPathPrefix(path[0], headTok.Span)
                for p.accept(lexer.OpDoubleColon) {
                        tok := p.expect(lexer.TokenIdent, "type path segment")
                        path = append(path, tok.Value)
                }
                // Primitive short names: i32, u64, etc.
                if len(path) == 1 && isPrimitiveName(path[0]) {
                        return &ast.PrimitiveType{Base: ast.Base{S: p.spanFrom(startTok)}, Name: path[0]}
                }
                // Fn/FnMut/FnOnce callable trait objects: Fn(args...) -> Ret.
                // These are built-in traits with parenthesized param types
                // and an optional return type, e.g. `Fn(i32) -> i32` or
                // `dyn Fn(i32, i32) -> i32`. We represent them as NamedType
                // with a special path marker so the checker can recognize
                // them and build a TypeTraitObj with Fn-trait semantics.
                if len(path) == 1 && isFnTraitName(path[0]) && p.check(lexer.OpLParen) {
                        p.advance() // consume '('
                        var params []ast.Type
                        for !p.check(lexer.OpRParen) && !p.atEnd() {
                                params = append(params, p.parseType())
                                if !p.accept(lexer.OpComma) {
                                        break
                                }
                        }
                        p.expect(lexer.OpRParen, "')'")
                        var ret ast.Type = &ast.UnitType{}
                        if p.accept(lexer.OpArrow) {
                                ret = p.parseType()
                        }
                        // Mark the path so the checker recognizes this as a Fn trait.
                        // We use "Fn(...)" prefix as the path to disambiguate from
                        // a user-defined trait named "Fn".
                        return &ast.FnTraitType{
                                Base:   ast.Base{S: p.spanFrom(startTok)},
                                Kind:   path[0],
                                Params: params,
                                Ret:    ret,
                        }
                }
                nt := &ast.NamedType{Base: ast.Base{S: p.spanFrom(startTok)}, Path: path}
                // Generic args — may include comptime value args (int/bool literals)
                // Support both [T] and <T> syntax for generic type arguments.
                // [T] is the primary Kova syntax; <T> is accepted for Rust compatibility.
                if p.check(lexer.OpLBracket) || p.check(lexer.OpLT) {
                        closingTok := lexer.OpRBracket
                        closingName := "']'"
                        useAngle := false
                        if p.check(lexer.OpLT) {
                                closingTok = lexer.OpGT
                                closingName = "'>'"
                                useAngle = true
                        }
                        p.advance()
                        for !p.check(closingTok) && !p.atEnd() {
                                // If using <> syntax and we encounter >> (OpShr), split it
                                // into two > tokens: one closes the inner generic, one closes
                                // this one. We handle this by treating OpShr as a closing >
                                // and inserting a synthetic > for the outer context.
                                if useAngle && p.check(lexer.OpShr) {
                                        // Replace the >> with > (advance past it).
                                        p.advance()
                                        // The caller's loop will find the next > for the outer
                                        // generic. But since we consumed the whole >>, we need
                                        // to signal that one > remains. We do this by NOT
                                        // consuming the closing token (leave it for the outer
                                        // parseType to find). Actually, the simplest approach:
                                        // break out of this loop (the > part of >> closes this
                                        // generic) and leave a synthetic > token for the outer
                                        // context.
                                        break
                                }
                                // Check for comptime value arg: integer or bool literal
                                if p.check(lexer.TokenIntLit) || p.check(lexer.TokenBoolLit) {
                                        argTok := p.peek()
                                        valExpr := p.parseExpr()
                                        nt.Args = append(nt.Args, &ast.ComptimeTypeArg{
                                                Base: ast.Base{S: argTok.Span},
                                                Expr: valExpr,
                                        })
                                } else {
                                        nt.Args = append(nt.Args, p.parseType())
                                }
                                if !p.accept(lexer.OpComma) {
                                        break
                                }
                        }
                        if useAngle && p.check(lexer.OpShr) {
                                // >> encountered: consume it as the closing > for this generic.
                                // The remaining > will close the outer generic (since parseType
                                // will be called again by the outer parser and it will find the
                                // > in the token stream... but we consumed the whole >>).
                                // Actually, the outer parser's closingTok is also OpGT, so it
                                // will also need to handle >>. The issue is that after we
                                // consume >>, there's no > left for the outer parser.
                                //
                                // Solution: split the >> into two > tokens at the lexer level
                                // when inside a generic context. But the lexer doesn't track
                                // context. Instead, we can "un-consume" one > by pushing a
                                // synthetic token.
                                //
                                // For now, just consume the >> as the closing token and let
                                // the outer parser figure out the rest. If the outer parser
                                // also expects >, it will find it's already consumed — but this
                                // won't work.
                                //
                                // Actually the simplest correct fix: when using <> syntax and
                                // we encounter OpShr at the closing position, consume it and
                                // push back a synthetic OpGT token so the outer parser can
                                // also close.
                                p.advance()
                                // Push a synthetic > token back for the outer parser.
                                p.pushBack(lexer.Token{Kind: lexer.OpGT, Span: p.prevSpan(), Value: ">"})
                        } else {
                                p.expect(closingTok, closingName)
                        }
                }
                return nt
        }
        p.errorf(diagnostics.EParse021, p.peek().Span, "expected type, found %s", p.peek().Kind)
        p.advance() // skip the offending token to make progress
        return &ast.UnitType{Base: ast.Base{S: p.spanFrom(startTok)}}
}

// isPrimitiveName reports whether s is a type name the parser turns into a
// primitive type node without consulting the type environment.
//
// `Value` used to be on this list, and that made it unshadowable: a program
// that declared `enum Value { .. }` had its annotations resolved to the
// built-in heterogeneous `Value` struct while its own constructors and patterns
// resolved to the enum, so `match v { Value::P(p) => .. }` reported
// `E-ENUM-012: pattern is an enum variant, but the scrutinee has type struct`
// against correct code. Every other built-in name on the list is a keyword-like
// name no program can declare; `Value` is not, so it is resolved like any other
// type name and only falls back to the built-in when nothing declares it
// (sema.resolveNamed).
func isPrimitiveName(s string) bool {
        switch s {
        case "i8", "i16", "i32", "i64", "i128", "isize",
                "u8", "u16", "u32", "u64", "u128", "usize",
                "f16", "f32", "f64", "f128",
                "bool", "char", "str", "unit":
                return true
        }
        return false
}

// isFnTraitName returns true if s is one of the built-in callable trait
// names: Fn, FnMut, or FnOnce. These are recognized in type position
// and produce a FnTraitType AST node with parenthesized param types.
func isFnTraitName(s string) bool {
        switch s {
        case "Fn", "FnMut", "FnOnce":
                return true
        }
        return false
}

// canStartType returns true if the given token could begin a type expression.
// This is used by the turbofish lookahead to avoid misinterpreting array
// indexing like a[0] as a turbofish syntax a[Type](...).
func canStartType(t lexer.Token) bool {
        switch t.Kind {
        case lexer.TokenIdent:
                return true
        case lexer.OpAnd, lexer.OpStar, lexer.OpLParen, lexer.OpLBracket:
                return true
        }
        return false
}

// isKeywordUsableAsField returns true for keywords that may legitimately
// appear as the field-name portion of a field-access expression
// (e.g. `obj.type`, `obj.fn`, `obj.struct`). Allowing these as field
// names lets macros reference DeriveField.type and similar structured
// fields without contortions. The preceding `.` token forces field
// context, so there is no parsing ambiguity.
func isKeywordUsableAsField(k lexer.TokenKind) bool {
        switch k {
        case lexer.KwType, lexer.KwFn, lexer.KwStruct, lexer.KwEnum,
                lexer.KwTrait, lexer.KwImpl, lexer.KwMod, lexer.KwUse,
                lexer.KwPub, lexer.KwConst, lexer.KwStatic, lexer.KwLet,
                lexer.KwIf, lexer.KwElse, lexer.KwFor, lexer.KwWhile,
                lexer.KwIn, lexer.KwReturn, lexer.KwBreak, lexer.KwContinue,
                lexer.KwMatch, lexer.KwAsync, lexer.KwAwait, lexer.KwSelf,
                lexer.KwSelfType, lexer.KwMut, lexer.KwAs, lexer.KwWhere,
                lexer.KwMacro, lexer.KwComptime, lexer.KwExtern:
                return true
        }
        return false
}
