// Package lexer converts Kova source text into a stream of tokens.
//
// Token categories include: identifiers, keywords, integer/float/string
// literals, runes, operators, delimiters, attribute markers (@Name), and
// string-interpolation fragments (f"..."). The lexer preserves source
// spans for diagnostics and is recoverable: it skips invalid bytes with
// an error token rather than aborting.
package lexer

import (
        "sort"
        "strings"
        "unicode/utf8"

        "github.com/kova/kova-compiler/pkg/diagnostics"
        "github.com/kova/kova-compiler/pkg/source"
)

// TokenKind enumerates token types.
type TokenKind int

const (
        // Special
        TokenEOF TokenKind = iota
        TokenError
        TokenNewline // significant for some grammar rules

        // Literals
        TokenIdent
        TokenIntLit    // 123, 0x7F, 0b101, 0o17
        TokenFloatLit  // 1.0, 1e10, 1.5e-3
        TokenStringLit // "hello", with escape sequences
        TokenRawString // r"..." (no escapes)
        TokenRuneLit   // 'a', '\n'
        TokenBoolLit   // true, false
        TokenNullLit   // null
        TokenInterpLit // f"..." (string interpolation - parts resolved by parser)

        // Keywords
        KwFn
        KwLet
        KwMut
        KwConst
        KwStruct
        KwEnum
        KwTrait
        KwImpl
        KwIf
        KwElse
        KwMatch
        KwWhile
        KwFor
        KwIn
        KwLoop
        KwBreak
        KwContinue
        KwReturn
        KwAsync
        KwAwait
        KwComptime
        KwAttribute // @attribute
        KwMacro
        KwPub
        KwUse
        KwMod
        KwAs
        KwWhere
        KwMove
        KwRef
        KwType
        KwTrue
        KwFalse
        KwNull
        KwSelf
        KwSelfType // Self
        KwSuper
        KwUnreachable
        // Try/catch/finally (PRD p3-08). Appended after the last keyword so
        // the positional kindNames table stays aligned by construction.
        KwTry
        KwCatch
        KwFinally
        // `with` (PRD p3-09). Appended after the last keyword for the same
        // reason: the positional kindNames table stays aligned by construction.
        KwWith

        // Type-related identifiers (treated as ordinary idents in lexer)
        // i32, i64, u32, u64, f32, f64, bool, str, String, etc. are identifiers.

        // Operators & punctuation
        OpArrow     // ->
        OpFatArrow   // =>
        OpEqEq      // ==
        OpNotEq     // !=
        OpLE        // <=
        OpGE        // >=
        OpLT
        OpGT
        OpPlus
        OpMinus
        OpStar
        OpSlash
        OpPercent
        OpAssign    // =
        OpAndAnd    // &&
        OpOrOr      // ||
        OpAnd       // &  (also reference)
        OpOr        // |
        OpCaret     // ^
        OpTilde     // ~
        OpNot       // !
        OpShl       // <<
        OpShr       // >>
        OpPlusEq
        OpMinusEq
        OpStarEq
        OpSlashEq
        OpPercentEq
        OpAndEq
        OpOrEq
        OpCaretEq
        OpShlEq
        OpShrEq
        OpQuestion       // ?
        OpDoubleColon    // ::
        OpColon          // :
        OpSemi           // ;
        OpDot            // .
        OpDotDot         // ..
        OpDotDotEq      // ..=
        OpComma          // ,
        OpLParen         // (
        OpRParen         // )
        OpLBrace         // {
        OpRBrace         // }
        OpLBracket       // [
        OpRBracket       // ]
        OpAt             // @ (attribute)
        OpDollar         // $ (macro/template vars)
        OpUnderscore     // _
        OpHash           // # (for compiler directives if needed)

        // Reserved-but-late-added keywords kept here so they don't shift
        // earlier indices in kindNames.
        KwStatic
        KwExtern
        KwDyn
        KwNova // the nova root, the head of a `nova::path`
        // The byte string literal forms (PRD p3-06) are token kinds, not a
        // prefix flag on the token value: `b"..."` and `br"..."` denote bytes,
        // while `"..."` and `r"..."` denote text, and the difference has to
        // survive to the parser so it can build the right node. They are kept
        // at the end for the same reason as the keywords above.
        TokenByteString    // b"..." (escapes processed, bytes kept verbatim)
        TokenRawByteString // br"..." / br#"..."# (no escapes)
)

var keywordMap = map[string]TokenKind{
        "fn":           KwFn,
        "let":          KwLet,
        "mut":          KwMut,
        "const":        KwConst,
        "struct":       KwStruct,
        "enum":         KwEnum,
        "trait":        KwTrait,
        "impl":         KwImpl,
        "if":           KwIf,
        "else":         KwElse,
        "match":        KwMatch,
        "while":        KwWhile,
        "for":          KwFor,
        "in":           KwIn,
        "loop":         KwLoop,
        "break":        KwBreak,
        "continue":     KwContinue,
        "return":       KwReturn,
        "async":        KwAsync,
        "await":        KwAwait,
        "comptime":     KwComptime,
        "attribute":    KwAttribute,
        "macro":        KwMacro,
        "pub":          KwPub,
        "use":          KwUse,
        "mod":          KwMod,
        "as":           KwAs,
        "where":        KwWhere,
        "move":         KwMove,
        "ref":          KwRef,
        "type":         KwType,
        "true":         KwTrue,
        "false":        KwFalse,
        "null":         KwNull,
        "self":         KwSelf,
        "Self":         KwSelfType,
        "super":        KwSuper,
        "unreachable":  KwUnreachable,
        "try":          KwTry,
        "catch":        KwCatch,
        "finally":      KwFinally,
        // `with` opens a context-manager block (PRD p3-09). It is a keyword
        // rather than an identifier so `with x = ..` cannot be misread as a
        // call to a function named `with`, and so no user name can shadow it.
        "with":         KwWith,
        "extern":       KwExtern,
        "static":       KwStatic,
        "dyn":          KwDyn,
        // `nova` is the root a program's modules live under, so it is a
        // keyword and not an identifier: nothing may take the name, and a path
        // that starts with it can mean only one thing. `crate` is deliberately
        // *not* a keyword -- it stays an ordinary identifier so that
        // pkg/parser can reject it as a path prefix with E-NAME-008, which is
        // what lets the diagnostic name the replacement.
        "nova": KwNova,
}

// keywordText maps every keyword token kind back to the source spelling the
// user wrote ("use" for KwUse), so diagnostics can say "keyword `use`" instead
// of the bare token name.
var keywordText = func() map[TokenKind]string {
        m := make(map[TokenKind]string, len(keywordMap))
        for text, kind := range keywordMap {
                m[kind] = text
        }
        return m
}()

// Keywords returns every reserved keyword spelling, sorted.
//
// keywordMap is the single source of truth for what may not be used as a name,
// so anything generating Kova source from Go identifiers (cmd/astgen, for
// example) asks here rather than keeping a copy that silently goes stale when a
// keyword is added -- which is how `finally` slipped past the generator and
// produced a mirror that would not compile.
func Keywords() []string {
        out := make([]string, 0, len(keywordMap))
        for text := range keywordMap {
                out = append(out, text)
        }
        sort.Strings(out)
        return out
}

// IsKeyword reports whether k is a reserved keyword. A keyword is a valid
// token but not a valid identifier, which is what the parser needs to tell
// apart when it expects a name.
func (k TokenKind) IsKeyword() bool {
        _, ok := keywordText[k]
        return ok
}

// Keyword returns the source spelling of a keyword token kind (KwUse -> "use").
// The second result is false when k is not a keyword.
func (k TokenKind) Keyword() (string, bool) {
        text, ok := keywordText[k]
        return text, ok
}

func (k TokenKind) String() string {
        switch k {
        case TokenEOF:
                return "EOF"
        case TokenError:
                return "ERROR"
        case TokenIdent:
                return "IDENT"
        case TokenIntLit:
                return "INT"
        case TokenFloatLit:
                return "FLOAT"
        case TokenStringLit:
                return "STRING"
        case TokenRawString:
                return "RAWSTRING"
        case TokenRuneLit:
                return "RUNE"
        case TokenBoolLit:
                return "BOOL"
        case TokenInterpLit:
                return "FSTRING"
        default:
                if int(k) >= len(kindNames) {
                        return "TOK?"
                }
                return kindNames[k]
        }
}

var kindNames = []string{
        "EOF", "ERROR", "NL",
        "IDENT", "INT", "FLOAT", "STRING", "RAWSTRING", "RUNE", "BOOL", "NULL", "FSTRING",
        "fn", "let", "mut", "const", "struct", "enum", "trait", "impl",
        "if", "else", "match", "while", "for", "in", "loop", "break", "continue", "return",
        "async", "await", "comptime", "attribute", "macro", "pub", "use", "mod", "as", "where",
        "move", "ref", "type", "true", "false", "null", "self", "Self", "super", "unreachable",
        "try", "catch", "finally", "with",
        "->", "=>", "==", "!=", "<=", ">=", "<", ">", "+", "-", "*", "/", "%", "=",
        "&&", "||", "&", "|", "^", "~", "!", "<<", ">>",
        "+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=", "<<=", ">>=",
        "?", "::", ":", ";", ".", "..", "..=", ",", "(", ")", "{", "}", "[", "]",
        "@", "$", "_", "#",
        // `nova` was appended to the enum without a matching entry here, so
        // every kind after it printed as its predecessor: KwNova as
        // "BYTESTRING", TokenByteString as "RAWBYTESTRING", and
        // TokenRawByteString as the out-of-range "TOK?". compiler/PARITY.md
        // names the three correct spellings (`nova`, `BYTESTRING`,
        // `RAWBYTESTRING`), so the table was the side that was wrong.
        "static", "extern", "dyn", "nova",
        "BYTESTRING", "RAWBYTESTRING",
}

// Token is a single lexed token with source span.
type Token struct {
        Kind  TokenKind
        Span  diagnostics.Span
        Value string // raw lexeme (or processed string literal value for STRING)
        // For interpolation strings, Value holds the raw f"..." text and the parser
        // re-lexes it into segments.
        //
        // BodyOffsets holds, for an f-string, the source byte offset of each
        // interpolation body's opening '{'. Value is escape-processed, so an
        // index into it is not an offset into the file and cannot be used to
        // point a diagnostic at the expression the reader wrote; these offsets
        // can. See parseInterpString.
        BodyOffsets []int
}

// Lexer scans a SourceFile.
type Lexer struct {
        src       *source.SourceFile
        content   string
        pos       int
        tokens    []Token
        bag       *diagnostics.Bag
        keepNL    bool // whether to emit TokenNewline (only used in some contexts)
}

// New constructs a Lexer over the given source file.
func New(src *source.SourceFile, bag *diagnostics.Bag) *Lexer {
        return &Lexer{src: src, content: src.Content, bag: bag}
}

func (l *Lexer) here(start int) diagnostics.Position {
        line, col := l.src.Resolve(start)
        // Offset is mapped into the origin file's coordinates so that it indexes
        // the same file Path names. For an ordinary file that is a no-op; for an
        // f-string interpolation body it turns a body-relative offset into one
        // that can be used to slice the real file.
        return diagnostics.Position{File: l.src.Path, Line: line, Column: col, Offset: l.src.OriginOffset(start)}
}

func (l *Lexer) span(start, end int) diagnostics.Span {
        return diagnostics.Span{Start: l.here(start), End: l.here(end)}
}

func (l *Lexer) emit(kind TokenKind, start, end int, val string) {
        l.tokens = append(l.tokens, Token{Kind: kind, Span: l.span(start, end), Value: val})
}

// emitInterp is emit for an f-string token, which also carries the source
// offsets of its interpolation bodies (see Token.BodyOffsets).
func (l *Lexer) emitInterp(kind TokenKind, start, end int, val string, bodies []int) {
        l.tokens = append(l.tokens, Token{Kind: kind, Span: l.span(start, end), Value: val, BodyOffsets: bodies})
}

func (l *Lexer) errorf(code diagnostics.Code, start, end int, format string, args ...any) {
        l.bag.Error(code, l.span(start, end), format, args...)
}

// Lex produces the full token stream, terminating with TokenEOF.
func (l *Lexer) Lex() []Token {
        for l.pos < len(l.content) {
                c := l.content[l.pos]

                // Whitespace
                if c == ' ' || c == '\t' || c == '\r' {
                        l.pos++
                        continue
                }
                if c == '\n' {
                        if l.keepNL {
                                l.emit(TokenNewline, l.pos, l.pos+1, "\n")
                        }
                        l.pos++
                        continue
                }
                // Line comment
                if c == '/' && l.peek(1) == '/' {
                        start := l.pos
                        for l.pos < len(l.content) && l.content[l.pos] != '\n' {
                                l.pos++
                        }
                        // emit as skipped whitespace; not a token
                        _ = start
                        continue
                }
                // Block comment
                if c == '/' && l.peek(1) == '*' {
                        start := l.pos
                        l.pos += 2
                        depth := 1
                        for l.pos < len(l.content) && depth > 0 {
                                if l.content[l.pos] == '/' && l.peek(1) == '*' {
                                        depth++
                                        l.pos += 2
                                } else if l.content[l.pos] == '*' && l.peek(1) == '/' {
                                        depth--
                                        l.pos += 2
                                } else {
                                        l.pos++
                                }
                        }
                        if depth > 0 {
                                l.errorf(diagnostics.ELex007, start, l.pos, "unterminated block comment")
                        }
                        continue
                }

                start := l.pos

                // Raw and interpolated string prefixes (r"...", f"...") must be
                // checked before identifiers since both 'r' and 'f' are valid
                // identifier starts.
                //
                // PRD p3-06 adds the delimiter and byte forms. Each test only
                // commits when the *whole* prefix is present (`r` + `"`, `r` +
                // one or more `#` + `"`, `b` + `"`, `b` + `r` + ...), so a
                // variable named `r`, `b` or `br` keeps lexing as an identifier:
                // `let b = 2.5` must not become a byte string.
                if c == 'r' && l.peek(1) == '"' {
                        l.pos += 2 // consume r"
                        l.lexString(start, true, false, false)
                        continue
                }
                if c == 'r' && l.peek(1) == '#' {
                        if hashes, ok := l.rawDelimAt(l.pos + 1); ok {
                                l.pos += 1 + hashes + 1 // r, the #s, and the "
                                l.lexRawDelim(start, hashes, false)
                                continue
                        }
                }
                if c == 'b' && l.peek(1) == '"' {
                        l.pos += 2 // consume b"
                        l.lexString(start, false, false, true)
                        continue
                }
                if c == 'b' && l.peek(1) == 'r' {
                        if l.peek(2) == '"' {
                                l.pos += 3 // consume br"
                                l.lexString(start, true, true, true)
                                continue
                        }
                        if l.peek(2) == '#' {
                                if hashes, ok := l.rawDelimAt(l.pos + 2); ok {
                                        l.pos += 2 + hashes + 1 // br, the #s, and the "
                                        l.lexRawDelim(start, hashes, true)
                                        continue
                                }
                        }
                }
                if c == 'f' && l.peek(1) == '"' {
                        l.pos += 2 // consume f"
                        l.lexString(start, false, true, false)
                        continue
                }
                // Identifiers / keywords
                if isIdentStart(c) {
                        l.lexIdent(start)
                        continue
                }
                // Numbers
                if c >= '0' && c <= '9' {
                        l.lexNumber(start)
                        continue
                }
                // Strings
                if c == '"' {
                        l.pos++ // consume opening quote
                        l.lexString(start, false, false, false)
                        continue
                }
                // Rune literal
                if c == '\'' {
                        l.lexRune(start)
                        continue
                }
                // Attribute marker @Name or @Namespace.Name
                if c == '@' {
                        l.pos++
                        // Capture identifier name following @
                        if l.pos < len(l.content) && isIdentStart(l.content[l.pos]) {
                                idStart := l.pos
                                for l.pos < len(l.content) && isIdentCont(l.content[l.pos]) {
                                        l.pos++
                                }
                                // Check for Namespace.Name
                                if l.pos < len(l.content) && l.content[l.pos] == '.' &&
                                        l.pos+1 < len(l.content) && isIdentStart(l.content[l.pos+1]) {
                                        l.pos++ // consume '.'
                                        for l.pos < len(l.content) && isIdentCont(l.content[l.pos]) {
                                                l.pos++
                                        }
                                }
                                name := l.content[idStart:l.pos]
                                l.emit(OpAt, start, l.pos, "@"+name)
                        } else {
                                l.emit(OpAt, start, l.pos, "@")
                        }
                        continue
                }
                // Operators / punctuation
                l.lexOp(start)
        }
        // EOF token
        l.emit(TokenEOF, l.pos, l.pos, "")
        return l.tokens
}

func (l *Lexer) peek(off int) byte {
        p := l.pos + off
        if p < 0 || p >= len(l.content) {
                return 0
        }
        return l.content[p]
}

func (l *Lexer) lexIdent(start int) {
        for l.pos < len(l.content) && isIdentCont(l.content[l.pos]) {
                l.pos++
        }
        name := l.content[start:l.pos]
        if kw, ok := keywordMap[name]; ok {
                switch kw {
                case KwTrue:
                        l.emit(TokenBoolLit, start, l.pos, "true")
                case KwFalse:
                        l.emit(TokenBoolLit, start, l.pos, "false")
                case KwNull:
                        l.emit(TokenNullLit, start, l.pos, "null")
                default:
                        l.emit(kw, start, l.pos, name)
                }
        } else {
                l.emit(TokenIdent, start, l.pos, name)
        }
}

func (l *Lexer) lexNumber(start int) {
        // Handle hex/oct/bin
        if l.content[l.pos] == '0' && l.pos+1 < len(l.content) {
                next := l.content[l.pos+1]
                if next == 'x' || next == 'X' {
                        l.pos += 2
                        for l.pos < len(l.content) && isHex(l.content[l.pos]) {
                                l.pos++
                        }
                        l.lexIntSuffix()
                        l.emit(TokenIntLit, start, l.pos, l.content[start:l.pos])
                        return
                }
                if next == 'o' || next == 'O' {
                        l.pos += 2
                        for l.pos < len(l.content) && isOctal(l.content[l.pos]) {
                                l.pos++
                        }
                        l.lexIntSuffix()
                        l.emit(TokenIntLit, start, l.pos, l.content[start:l.pos])
                        return
                }
                if next == 'b' || next == 'B' {
                        l.pos += 2
                        for l.pos < len(l.content) && (l.content[l.pos] == '0' || l.content[l.pos] == '1') {
                                l.pos++
                        }
                        l.lexIntSuffix()
                        l.emit(TokenIntLit, start, l.pos, l.content[start:l.pos])
                        return
                }
        }
        // Decimal int or float
        for l.pos < len(l.content) && isDigit(l.content[l.pos]) {
                l.pos++
        }
        isFloat := false
        if l.pos < len(l.content) && l.content[l.pos] == '.' &&
                l.pos+1 < len(l.content) && isDigit(l.content[l.pos+1]) {
                isFloat = true
                l.pos++
                for l.pos < len(l.content) && isDigit(l.content[l.pos]) {
                        l.pos++
                }
        }
        if l.pos < len(l.content) && (l.content[l.pos] == 'e' || l.content[l.pos] == 'E') {
                isFloat = true
                l.pos++
                if l.pos < len(l.content) && (l.content[l.pos] == '+' || l.content[l.pos] == '-') {
                        l.pos++
                }
                for l.pos < len(l.content) && isDigit(l.content[l.pos]) {
                        l.pos++
                }
        }
        // Type suffix (i32, u64, f32, etc.) - we keep the suffix in the literal value
        l.lexIntSuffix()
        if isFloat {
                l.emit(TokenFloatLit, start, l.pos, l.content[start:l.pos])
        } else {
                l.emit(TokenIntLit, start, l.pos, l.content[start:l.pos])
        }
}

// lexIntSuffix consumes a numeric literal's trailing type suffix (`u8`, `i32`,
// `usize`, `f32`, ...) and leaves it inside the token's raw text, so the parser
// and the type checker can see which type the literal asks for. The base
// prefixes need it just as much as the decimal path: without this call
// `0xFFu8` lexed as `0xFF` followed by the identifier `u8`, so the suffix never
// reached the checker and the literal was rejected with "undefined name u8".
func (l *Lexer) lexIntSuffix() {
        for l.pos < len(l.content) && isIdentCont(l.content[l.pos]) {
                l.pos++
        }
}

func (l *Lexer) lexString(start int, raw, interp, bytesLit bool) {
        // On entry: l.pos points just past the opening quote (or r"/f").
        // start is the position of r/f/".
        var sb strings.Builder
        // bodies records the source offset of each interpolation body's opening
        // '{' (see Token.BodyOffsets) so the parser can give the re-read
        // expression a position in this file rather than one in a detached
        // copy of the text.
        var bodies []int
        // depth counts the braces of an f-string interpolation body. The quote
        // that ends an f-string is the one at depth 0; a quote deeper inside a
        // `{...}` body opens a string literal nested in the body, so
        // `f"quoted={is_valid_utf8("a:b")}"` keeps the whole body in the token
        // instead of ending the f-string at the first inner quote - which left an
        // unmatched `{` and reported `unterminated interpolation in f-string`
        // followed by three cascading parse errors.
        depth := 0
        for l.pos < len(l.content) {
                c := l.content[l.pos]
                if interp {
                        // `{{` is an escaped brace in the literal text: the parser
                        // decodes it, and it does not open an interpolation.
                        if c == '{' && depth == 0 && l.peekByte(1) == '{' {
                                sb.WriteString("{{")
                                l.pos += 2
                                continue
                        }
                        if c == '"' && depth > 0 && l.interpQuoteStartsLiteral() {
                                if end := l.nestedStringEnd(); end > 0 {
                                        // A string literal inside the body. Its text is
                                        // copied verbatim, because the body is re-lexed
                                        // by the parser: an escape belongs to the nested
                                        // literal, not to the f-string, so the `\n` of
                                        // `f"{f("a\nb")}"` is preserved for it.
                                        sb.WriteString(l.content[l.pos:end])
                                        l.pos = end
                                        continue
                                }
                        }
                        if c == '{' {
                                if depth == 0 {
                                        // Opening brace of an interpolation body. The `{{`
                                        // escape was consumed above, so a depth-0 brace here
                                        // always starts a real body; remember where it is in
                                        // the file so the expression re-read from it can
                                        // report its real position.
                                        bodies = append(bodies, l.pos)
                                }
                                depth++
                        } else if c == '}' && depth > 0 {
                                depth--
                        }
                }
                if c == '"' {
                        l.pos++
                        kind := TokenStringLit
                        switch {
                        case bytesLit && raw:
                                kind = TokenRawByteString
                        case bytesLit:
                                kind = TokenByteString
                        case raw:
                                kind = TokenRawString
                        case interp:
                                kind = TokenInterpLit
                        }
                        if interp {
                                l.emitInterp(kind, start, l.pos, sb.String(), bodies)
                        } else {
                                l.emit(kind, start, l.pos, sb.String())
                        }
                        return
                }
                if c == '\n' && !raw {
                        l.errorf(diagnostics.ELex011, start, l.pos, "unterminated string literal")
                        return
                }
                if raw {
                        sb.WriteByte(c)
                        l.pos++
                        continue
                }
                if c == '\\' {
                        l.pos++
                        if l.pos >= len(l.content) {
                                l.errorf(diagnostics.ELex009, start, l.pos, "unterminated escape in string")
                                return
                        }
                        esc := l.content[l.pos]
                        switch esc {
                        case 'n':
                                sb.WriteByte('\n')
                        case 't':
                                sb.WriteByte('\t')
                        case 'r':
                                sb.WriteByte('\r')
                        case '\\':
                                sb.WriteByte('\\')
                        case '"':
                                sb.WriteByte('"')
                        case '\'':
                                sb.WriteByte('\'')
                        case '0':
                                sb.WriteByte(0)
                        case 'x':
                                if l.pos+2 < len(l.content) {
                                        val, ok := parseHex2(l.content[l.pos+1 : l.pos+3])
                                        if ok {
                                                sb.WriteByte(val)
                                                l.pos += 2
                                                break
                                        }
                                }
                                l.errorf(diagnostics.ELex003, l.pos, l.pos+1, "invalid \\x escape")
                        case 'u':
                                if l.pos+1 < len(l.content) && l.content[l.pos+1] == '{' {
                                        end := l.pos + 2
                                        for end < len(l.content) && l.content[end] != '}' {
                                                end++
                                        }
                                        if end >= len(l.content) {
                                                l.errorf(diagnostics.ELex006, l.pos, l.pos, "unterminated \\u escape")
                                        } else {
                                                hex := l.content[l.pos+2 : end]
                                                r, ok := parseHexRunes(hex)
                                                if !ok {
                                                        l.errorf(diagnostics.ELex002, l.pos, end, "invalid \\u escape: %s", hex)
                                                } else {
                                                        sb.WriteRune(r)
                                                }
                                                l.pos = end
                                        }
                                } else {
                                        l.errorf(diagnostics.ELex001, l.pos, l.pos, "\\u escape requires { ... }")
                                }
                        default:
                                sb.WriteByte(esc)
                        }
                        l.pos++
                        continue
                }
                sb.WriteByte(c)
                l.pos++
        }
        l.errorf(diagnostics.ELex011, start, l.pos, "unterminated string literal")
}

// hashRunAt reports the number of consecutive '#' bytes starting at offset off.
func (l *Lexer) hashRunAt(off int) int {
        n := 0
        for off+n < len(l.content) && l.content[off+n] == '#' {
                n++
        }
        return n
}

// rawDelimAt checks whether a raw-string prefix with delimiters starts at offset
// off: one or more '#' immediately followed by the opening `"`. It reports the
// number of '#' on success, which is the count the closing delimiter must match.
func (l *Lexer) rawDelimAt(off int) (int, bool) {
        n := l.hashRunAt(off)
        if n == 0 {
                return 0, false
        }
        if off+n < len(l.content) && l.content[off+n] == '"' {
                return n, true
        }
        return 0, false
}

// closingDelimAt reports whether the closing delimiter `"` followed by exactly
// hashes '#' bytes sits at offset off. "Exactly" is what makes the count
// significant: in `r#"a"##` the `"` is followed by two '#' and so does not
// close a one-'#' string (PRD p3-06 section 8).
func (l *Lexer) closingDelimAt(off, hashes int) bool {
        if off >= len(l.content) || l.content[off] != '"' {
                return false
        }
        return l.hashRunAt(off+1) == hashes
}

// lexRawDelim scans a raw string whose opening delimiter carries an explicit
// number of '#' bytes: `r#"..."#`, `r##"..."##`, and the byte forms
// `br#"..."#` / `br##"..."##`. On entry l.pos points just past the opening
// delimiter (`r#"""` -> just past the `"`); start is the position of the
// leading `r` or `b`, so the token's span covers the whole literal.
//
// Raw means raw: no escape is processed, a backslash is an ordinary byte, and
// (PRD p3-06 section 5's non-goal is only about stripping indentation) a newline
// is ordinary content too. The only thing that ends the literal is the closing
// `"` followed by the same number of '#' the opening had.
func (l *Lexer) lexRawDelim(start, hashes int, bytesLit bool) {
        var sb strings.Builder
        // A `"` followed by a *different* number of '#' is a near miss. Recording
        // the count lets an unterminated literal say what it actually saw
        // (E-STR-DELIM) instead of only that the input ran out, which is the
        // difference between "you miscounted" and "you forgot the terminator".
        mismatched := 0
        for l.pos < len(l.content) {
                if l.closingDelimAt(l.pos, hashes) {
                        l.pos += 1 + hashes
                        kind := TokenRawString
                        if bytesLit {
                                kind = TokenRawByteString
                        }
                        l.emit(kind, start, l.pos, sb.String())
                        return
                }
                if l.content[l.pos] == '"' {
                        if k := l.hashRunAt(l.pos + 1); k > 0 && k != hashes {
                                mismatched = k
                        }
                }
                sb.WriteByte(l.content[l.pos])
                l.pos++
        }
        if mismatched > 0 {
                l.errorf(diagnostics.EStrDelim, start, l.pos,
                        "mismatched raw string delimiter: opened with %d '#' and closed with %d", hashes, mismatched)
                return
        }
        marks := strings.Repeat("#", hashes)
        l.errorf(diagnostics.EStrRawTerm, start, l.pos,
                "unterminated raw string: the opening `%s\"` has no closing `\"%s`", marks, marks)
}

// peekByte returns the byte n positions after l.pos, or 0 at end of input.
func (l *Lexer) peekByte(n int) byte {
        if l.pos+n < len(l.content) {
                return l.content[l.pos+n]
        }
        return 0
}

// interpQuoteStartsLiteral reports whether the '"' at l.pos can start a string
// literal where it stands, i.e. whether the byte before it can end an
// expression. In `f"open {x" ; let t = "}"` the quote after `x` is preceded by an
// identifier character, so it is not opening a literal at all: it ended the body
// the user left open, and reading it as a literal would swallow the `let t` as
// text and report `undefined name t` at its use instead of the unterminated body.
// A literal is always preceded by `(`, `,`, `[`, whitespace, an operator, `:`,
// `{` or `=` - never by the end of an identifier or of another expression - so
// the check stays true for `f"{f("a;b")}"` as well.
func (l *Lexer) interpQuoteStartsLiteral() bool {
        if l.pos == 0 {
                return true
        }
        switch prev := l.content[l.pos-1]; {
        case prev >= 'a' && prev <= 'z', prev >= 'A' && prev <= 'Z',
                prev >= '0' && prev <= '9', prev == '_',
                prev == ')', prev == ']', prev == '"', prev == '\'':
                return false
        }
        return true
}

// nestedStringEnd decides whether the '"' at l.pos opens a string literal
// nested in an f-string interpolation body, returning the index just past its
// closing quote (0 when it is not a nested literal).
//
// The same source character ends an f-string and starts a nested literal, so
// the two are told apart by what follows: a nested literal closes on the same
// line, and the body that contains it must still be closable there - a '}' has
// to follow the closing quote. `f"quoted={is_valid_utf8("a:b")}"` has both,
// while the unterminated spelling `f"abc{def"` has neither: there the quote
// really does end the f-string, the body stays open, and the parser reports it
// from the token text.
func (l *Lexer) nestedStringEnd() int {
        end := 0
        for i := l.pos + 1; i < len(l.content) && end == 0; {
                switch l.content[i] {
                case '\\':
                        i += 2
                case '"':
                        end = i + 1
                case '\n':
                        return 0
                default:
                        i++
                }
        }
        if end == 0 {
                return 0
        }
        for i := end; i < len(l.content); i++ {
                switch l.content[i] {
                case '}':
                        return end
                case '\n':
                        return 0
                }
        }
        return 0
}

func (l *Lexer) lexRune(start int) {
        // l.pos points at opening '
        l.pos++
        if l.pos >= len(l.content) {
                l.errorf(diagnostics.ELex010, start, l.pos, "unterminated rune literal")
                return
        }
        var r rune
        if l.content[l.pos] == '\\' {
                l.pos++
                if l.pos >= len(l.content) {
                        l.errorf(diagnostics.ELex008, start, l.pos, "unterminated escape in rune")
                        return
                }
                switch l.content[l.pos] {
                case 'n':
                        r = '\n'
                case 't':
                        r = '\t'
                case 'r':
                        r = '\r'
                case '\\':
                        r = '\\'
                case '\'':
                        r = '\''
                case '"':
                        r = '"'
                case '0':
                        r = 0
                default:
                        r = rune(l.content[l.pos])
                }
                l.pos++
        } else {
                // Decode one UTF-8 rune.
                s := l.pos
                _, size := utf8.DecodeRuneInString(l.content[l.pos:])
                if size == 0 {
                        l.errorf(diagnostics.ELex004, start, l.pos, "invalid rune literal")
                        return
                }
                runes := []rune(l.content[s : s+size])
                if len(runes) != 1 {
                        l.errorf(diagnostics.ELex004, start, l.pos, "invalid rune literal")
                        return
                }
                r = runes[0]
                l.pos += size
        }
        if l.pos >= len(l.content) || l.content[l.pos] != '\'' {
                l.errorf(diagnostics.ELex010, start, l.pos, "unterminated rune literal")
                return
        }
        l.pos++
        l.emit(TokenRuneLit, start, l.pos, string(r))
}

func isAscii(s string) bool {
        if len(s) == 0 {
                return false
        }
        for i := 0; i < len(s); i++ {
                if s[i] >= 128 {
                        return false
                }
        }
        return true
}

// (kept for legacy references; not currently used after lexRune rewrite)
var _ = isAscii

func (l *Lexer) lexOp(start int) {
        c := l.content[l.pos]
        l.pos++
        // two: try to consume one more char as the two-char form, else emit one-char form.
        two := func(b byte, twoKind, oneKind TokenKind) {
                if l.pos < len(l.content) && l.content[l.pos] == b {
                        l.pos++
                        l.emit(twoKind, start, l.pos, "")
                } else {
                        l.emit(oneKind, start, l.pos, "")
                }
        }
        // twoOrThree: try <b1><b2> first (three-char with =), then <b1> alone (two-char), else one-char.
        twoOrThree := func(b1, b2 byte, threeKind, twoKind, oneKind TokenKind) {
                if l.pos < len(l.content) && l.content[l.pos] == b1 {
                        if l.pos+1 < len(l.content) && l.content[l.pos+1] == b2 {
                                l.pos += 2
                                l.emit(threeKind, start, l.pos, "")
                                return
                        }
                        l.pos++
                        l.emit(twoKind, start, l.pos, "")
                        return
                }
                l.emit(oneKind, start, l.pos, "")
        }
        switch c {
        case '-':
                if l.pos < len(l.content) && l.content[l.pos] == '>' {
                        l.pos++
                        l.emit(OpArrow, start, l.pos, "")
                        return
                }
                two('=', OpMinusEq, OpMinus)
        case '=':
                // Could be ==, =>, or =
                if l.pos < len(l.content) && l.content[l.pos] == '=' {
                        l.pos++
                        l.emit(OpEqEq, start, l.pos, "")
                        return
                }
                two('>', OpFatArrow, OpAssign)
        case '!':
                two('=', OpNotEq, OpNot)
        case '<':
                if l.pos < len(l.content) && l.content[l.pos] == '<' {
                        l.pos++
                        two('=', OpShlEq, OpShl)
                        return
                }
                two('=', OpLE, OpLT)
        case '>':
                if l.pos < len(l.content) && l.content[l.pos] == '>' {
                        l.pos++
                        two('=', OpShrEq, OpShr)
                        return
                }
                two('=', OpGE, OpGT)
        case '+':
                two('=', OpPlusEq, OpPlus)
        case '*':
                two('=', OpStarEq, OpStar)
        case '/':
                two('=', OpSlashEq, OpSlash)
        case '%':
                two('=', OpPercentEq, OpPercent)
        case '&':
                if l.pos < len(l.content) && l.content[l.pos] == '&' {
                        l.pos++
                        l.emit(OpAndAnd, start, l.pos, "")
                        return
                }
                two('=', OpAndEq, OpAnd)
        case '|':
                if l.pos < len(l.content) && l.content[l.pos] == '|' {
                        l.pos++
                        l.emit(OpOrOr, start, l.pos, "")
                        return
                }
                two('=', OpOrEq, OpOr)
        case '^':
                two('=', OpCaretEq, OpCaret)
        case ':':
                two(':', OpDoubleColon, OpColon)
        case '.':
                if l.pos < len(l.content) && l.content[l.pos] == '.' {
                        l.pos++
                        if l.pos < len(l.content) && l.content[l.pos] == '=' {
                                l.pos++
                                l.emit(OpDotDotEq, start, l.pos, "")
                        } else {
                                l.emit(OpDotDot, start, l.pos, "")
                        }
                } else {
                        l.emit(OpDot, start, l.pos, "")
                }
        case ';':
                l.emit(OpSemi, start, l.pos, "")
        case ',':
                l.emit(OpComma, start, l.pos, "")
        case '(':
                l.emit(OpLParen, start, l.pos, "")
        case ')':
                l.emit(OpRParen, start, l.pos, "")
        case '{':
                l.emit(OpLBrace, start, l.pos, "")
        case '}':
                l.emit(OpRBrace, start, l.pos, "")
        case '[':
                l.emit(OpLBracket, start, l.pos, "")
        case ']':
                l.emit(OpRBracket, start, l.pos, "")
        case '?':
                l.emit(OpQuestion, start, l.pos, "")
        case '$':
                l.emit(OpDollar, start, l.pos, "")
        case '_':
                l.emit(OpUnderscore, start, l.pos, "")
        case '#':
                l.emit(OpHash, start, l.pos, "")
        case '~':
                l.emit(OpTilde, start, l.pos, "")
        default:
                l.errorf(diagnostics.ELex005, start, l.pos, "unexpected character %q", c)
        }
        _ = twoOrThree
}

func isIdentStart(c byte) bool {
        return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
}

func isIdentCont(c byte) bool {
        return isIdentStart(c) || (c >= '0' && c <= '9')
}

func isDigit(c byte) bool  { return c >= '0' && c <= '9' }
func isHex(c byte) bool     { return isDigit(c) || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') }
func isOctal(c byte) bool   { return c >= '0' && c <= '7' }

func parseHex2(s string) (byte, bool) {
        if len(s) != 2 {
                return 0, false
        }
        v := byte(0)
        for i := 0; i < 2; i++ {
                c := s[i]
                var d byte
                switch {
                case c >= '0' && c <= '9':
                        d = c - '0'
                case c >= 'a' && c <= 'f':
                        d = c - 'a' + 10
                case c >= 'A' && c <= 'F':
                        d = c - 'A' + 10
                default:
                        return 0, false
                }
                v = v<<4 | d
        }
        return v, true
}

func parseHexRunes(hex string) (rune, bool) {
        v := uint32(0)
        if len(hex) == 0 || len(hex) > 8 {
                return 0, false
        }
        for i := 0; i < len(hex); i++ {
                c := hex[i]
                var d uint32
                switch {
                case c >= '0' && c <= '9':
                        d = uint32(c - '0')
                case c >= 'a' && c <= 'f':
                        d = uint32(c-'a') + 10
                case c >= 'A' && c <= 'F':
                        d = uint32(c-'A') + 10
                default:
                        return 0, false
                }
                v = v<<4 | d
        }
        return rune(v), true
}
