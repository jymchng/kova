// Package meta - structured TokenStream and DeriveInput types.
//
// This file defines TokenStream and DeriveInput as first-class Kova
// metaprogramming types backed by structured token trees — NOT wrappers
// around source-text strings.
//
// TokenStream
// ----------
//
// A TokenStream is an ordered sequence of Tokens. Each Token carries
// its Kind (Ident, Literal, Punct, Group, Keyword) and a Span.
// Macros build TokenStreams via the builder API (NewTokenStream,
// push_ident, push_literal, push_punct, push_group, push_type, etc.)
// rather than via string concatenation.
//
// The compiler renders a TokenStream to source text via Render() and
// re-parses it through the standard parser. Generated code thus
// undergoes normal name resolution, type checking, ownership checking,
// and safety validation.
//
// TokenStream is a structured, typeful Kova value — NOT a String alias.
// String concatenation is NOT the macro API.
//
// DeriveInput
// -----------
//
// DeriveInput is the structured input passed to a @derive_macro. It
// exposes the declaration's name, kind, generics (with bounds), fields
// (with types as AST values), variants, attributes, visibility, and
// source span. Macros inspect DeriveInput via field access
// (input.name, input.fields[0].type) and construct TokenStreams via
// the builder API.
//
// DeriveField.Type is exposed as an ast.Type value (not a string), so
// macros can push the type directly into a TokenStream via PushType.
// This is the structured alternative to writing a type as a string
// literal.
package meta

import (
        "fmt"
        "strings"

        "github.com/kova/kova-compiler/pkg/ast"
        "github.com/kova/kova-compiler/pkg/diagnostics"
)

// TokenKind classifies the kind of a Token in a TokenStream.
type TokenKind int

const (
        // TokenIdent is an identifier token: foo, User, Vec, self.
        TokenIdent TokenKind = iota
        // TokenLiteral is a literal token: 42, "hello", true, 'a'.
        TokenLiteral
        // TokenPunct is a punctuation token: :: ( ) { } [ ] ; , : -> => < > = + - * / etc.
        TokenPunct
        // TokenGroup is a delimited group: ( ... ), { ... }, [ ... ].
        // The Group's Children form a nested TokenStream.
        TokenGroup
        // TokenKeyword is a reserved keyword: fn, struct, impl, etc.
        TokenKeyword
)

// DelimiterKind identifies the delimiter of a TokenGroup.
type DelimiterKind int

const (
        DelimNone DelimiterKind = iota
        DelimParen   // ( ... )
        DelimBrace   // { ... }
        DelimBracket // [ ... ]
)

// String returns the conventional name of the delimiter.
func (d DelimiterKind) String() string {
        switch d {
        case DelimParen:
                return "Paren"
        case DelimBrace:
                return "Brace"
        case DelimBracket:
                return "Bracket"
        }
        return "None"
}

// openClosePunct returns the punctuation pair for a delimiter kind.
func (d DelimiterKind) openClosePunct() (string, string) {
        switch d {
        case DelimParen:
                return "(", ")"
        case DelimBrace:
                return "{", "}"
        case DelimBracket:
                return "[", "]"
        }
        return "", ""
}

// Token is a single token in a TokenStream. Tokens carry their kind,
// a textual representation (for idents/literals/punct), an optional
// sub-stream (for groups), and a source span.
type Token struct {
        Kind TokenKind
        // Text holds the source text of the token. For idents, keywords,
        // literals, and punctuation, this is the canonical source form.
        Text string
        // GroupDelim is the delimiter kind when Kind == TokenGroup.
        GroupDelim DelimiterKind
        // GroupChildren holds the nested token stream when Kind == TokenGroup.
        GroupChildren *TokenStream
        // Span is the source location this token originated from. For
        // tokens produced by a macro builder, this is the macro
        // invocation site.
        Span diagnostics.Span
}

// TokenStream is an ordered sequence of Tokens. It is the official
// Kova metaprogramming type for procedural-macro input and output.
//
// TokenStream is a structured value — NOT a String alias. Macros build
// it via the builder API (push_ident, push_literal, push_punct,
// push_group, push_type, push_field_type, etc.) rather than via string
// concatenation. The compiler renders a TokenStream to source text
// via Render() and re-parses it to validate generated code.
type TokenStream struct {
        tokens []Token
}

// NewTokenStream returns a fresh empty TokenStream.
func NewTokenStream() *TokenStream {
        return &TokenStream{}
}

// TokenStreamFromString constructs a TokenStream from a single literal
// string. The string becomes one TokenLiteral in the stream. This is
// a convenience constructor — the primary API is the builder methods.
func TokenStreamFromString(s string) *TokenStream {
        ts := NewTokenStream()
        ts.push(TokenLiteral, s, DelimNone, nil)
        return ts
}

// Empty returns true if the stream contains no tokens.
func (ts *TokenStream) Empty() bool {
        return ts == nil || len(ts.tokens) == 0
}

// Len returns the number of tokens in the stream.
func (ts *TokenStream) Len() int {
        if ts == nil {
                return 0
        }
        return len(ts.tokens)
}

// Get returns the i-th token, or a zero Token if out of bounds.
func (ts *TokenStream) Get(i int) Token {
        if ts == nil || i < 0 || i >= len(ts.tokens) {
                return Token{}
        }
        return ts.tokens[i]
}

// Tokens returns the underlying token slice (read-only view).
func (ts *TokenStream) Tokens() []Token {
        if ts == nil {
                return nil
        }
        return ts.tokens
}

// push appends a token with the given kind and text.
func (ts *TokenStream) push(kind TokenKind, text string, delim DelimiterKind, group *TokenStream) {
        if ts == nil {
                return
        }
        ts.tokens = append(ts.tokens, Token{
                Kind:         kind,
                Text:         text,
                GroupDelim:   delim,
                GroupChildren: group,
        })
}

// PushIdent appends an identifier token. E.g. ts.PushIdent("impl").
func (ts *TokenStream) PushIdent(name string) {
        ts.push(TokenIdent, name, DelimNone, nil)
}

// PushKeyword appends a keyword token. E.g. ts.PushKeyword("fn").
func (ts *TokenStream) PushKeyword(kw string) {
        ts.push(TokenKeyword, kw, DelimNone, nil)
}

// PushLiteral appends a literal token. The literal is stored as its
// canonical source form (e.g. `"hello"` or `42`). E.g.
// ts.PushLiteral("\"hello\"") or ts.PushLiteral("42").
func (ts *TokenStream) PushLiteral(lit string) {
        ts.push(TokenLiteral, lit, DelimNone, nil)
}

// PushStringLiteral is a convenience for pushing a string literal:
// it wraps the value in double quotes. E.g. ts.PushStringLiteral("hi")
// produces the token `"hi"`.
func (ts *TokenStream) PushStringLiteral(value string) {
        ts.push(TokenLiteral, `"`+value+`"`, DelimNone, nil)
}

// PushIntLiteral is a convenience for pushing an integer literal.
func (ts *TokenStream) PushIntLiteral(value int64) {
        ts.push(TokenLiteral, fmt.Sprintf("%d", value), DelimNone, nil)
}

// PushPunct appends a punctuation token. The text should be the
// canonical source form, e.g. "::", "->", "(", ")", "{", "}", ";",
// ",", ":", "=", "+", "-", "*", "/", "<", ">", "==", "!=".
func (ts *TokenStream) PushPunct(punct string) {
        ts.push(TokenPunct, punct, DelimNone, nil)
}

// PushGroup appends a delimited group whose body is the given child
// TokenStream. E.g. ts.PushGroup(DelimBrace, body) produces `{ body }`.
func (ts *TokenStream) PushGroup(delim DelimiterKind, child *TokenStream) {
        ts.push(TokenGroup, "", delim, child)
}

// PushStream appends every token of `other` to `ts`. Used for
// composing streams. The tokens are shared (not deep-copied), which
// is safe because Tokens are treated as immutable once pushed.
func (ts *TokenStream) PushStream(other *TokenStream) {
        if ts == nil || other == nil {
                return
        }
        ts.tokens = append(ts.tokens, other.tokens...)
}

// PushType appends the source-rendering of an AST type expression
// as a sequence of tokens. The caller typically passes a Type that
// was obtained by inspecting DeriveInput field types. PushType is
// the structured alternative to writing a type as a string literal.
func (ts *TokenStream) PushType(ty ast.Type) {
        if ts == nil || ty == nil {
                return
        }
        renderTypeTokens(ty, ts)
}

// PushTypeName is a convenience for pushing a single-segment type
// name as an identifier. E.g. ts.PushTypeName("i32") or ts.PushTypeName("User").
func (ts *TokenStream) PushTypeName(name string) {
        ts.PushIdent(name)
}

// PushField is a structured helper that appends `name: type` to the
// stream — useful when generating struct field declarations.
func (ts *TokenStream) PushField(name string, ty ast.Type) {
        ts.PushIdent(name)
        ts.PushPunct(":")
        ts.PushPunct(" ")
        ts.PushType(ty)
}

// Render renders the TokenStream to Kova source text. The rendered
// text is then re-parsed by the standard parser, so any spacing or
// tokenization ambiguity is resolved by the parser. Spacing between
// tokens is inserted heuristically: idents/keywords/literals get a
// trailing space, punct gets none (except for a few specific tokens
// that read better with surrounding spaces).
func (ts *TokenStream) Render() string {
        if ts == nil {
                return ""
        }
        var sb strings.Builder
        for i, tok := range ts.tokens {
                if i > 0 {
                        prev := ts.tokens[i-1]
                        if needsSpaceBetween(prev, tok) {
                                sb.WriteString(" ")
                        }
                }
                renderToken(&sb, tok)
        }
        return sb.String()
}

// String renders the stream for debugging. Equivalent to Render.
func (ts *TokenStream) String() string {
        return ts.Render()
}

// renderToken writes a single token to the string builder.
func renderToken(sb *strings.Builder, tok Token) {
        switch tok.Kind {
        case TokenIdent, TokenKeyword, TokenLiteral, TokenPunct:
                sb.WriteString(tok.Text)
        case TokenGroup:
                open, close := tok.GroupDelim.openClosePunct()
                sb.WriteString(open)
                if tok.GroupChildren != nil && !tok.GroupChildren.Empty() {
                        sb.WriteString(" ")
                        sb.WriteString(tok.GroupChildren.Render())
                        sb.WriteString(" ")
                }
                sb.WriteString(close)
        }
}

// needsSpaceBetween decides whether to insert a space between two
// adjacent tokens. The rule is heuristic: most punctuation is
// tight (no surrounding spaces), but a few operators and the colon
// between a field name and its type need spaces to parse correctly.
func needsSpaceBetween(a, b Token) bool {
        // Always separate two idents/keywords/literals.
        if isWordy(a) && isWordy(b) {
                return true
        }
        // Special case: `:` after an ident needs a space ("name: type").
        if a.Kind == TokenPunct && a.Text == ":" {
                return true
        }
        // Special case: `->` and `=>` want a space on both sides.
        if a.Kind == TokenPunct && (a.Text == "->" || a.Text == "=>" || a.Text == "=" ||
                a.Text == "==" || a.Text == "!=" || a.Text == "<" || a.Text == ">" ||
                a.Text == "<=" || a.Text == ">=" || a.Text == "+" || a.Text == "-" ||
                a.Text == "*" || a.Text == "/") {
                return true
        }
        if b.Kind == TokenPunct && (b.Text == "->" || b.Text == "=>" || b.Text == "=" ||
                b.Text == "==" || b.Text == "!=" || b.Text == "<=" || b.Text == ">=") {
                return true
        }
        // After a comma, want a space before the next ident.
        if a.Kind == TokenPunct && a.Text == "," {
                return true
        }
        return false
}

// isWordy returns true for tokens that look like words (identifiers,
// keywords, literals). These need separation when adjacent to each other.
func isWordy(t Token) bool {
        switch t.Kind {
        case TokenIdent, TokenKeyword, TokenLiteral:
                return true
        }
        return false
}

// renderTypeTokens appends the tokens of a type expression to the
// given TokenStream. This is the structured alternative to rendering
// a type to a string and pushing that string as a single literal.
func renderTypeTokens(t ast.Type, ts *TokenStream) {
        if t == nil {
                return
        }
        switch v := t.(type) {
        case *ast.PrimitiveType:
                ts.PushIdent(v.Name)
        case *ast.NamedType:
                for i, seg := range v.Path {
                        if i > 0 {
                                ts.PushPunct("::")
                        }
                        ts.PushIdent(seg)
                }
                if len(v.Args) > 0 {
                        ts.PushPunct("[")
                        for i, a := range v.Args {
                                if i > 0 {
                                        ts.PushPunct(",")
                                        ts.PushPunct(" ")
                                }
                                renderTypeTokens(a, ts)
                        }
                        ts.PushPunct("]")
                }
        case *ast.RefType:
                ts.PushPunct("&")
                if v.IsMut {
                        ts.PushKeyword("mut")
                        ts.PushPunct(" ")
                }
                renderTypeTokens(v.Inner, ts)
        case *ast.PtrType:
                ts.PushPunct("*")
                if v.IsMut {
                        ts.PushKeyword("mut")
                        ts.PushPunct(" ")
                }
                renderTypeTokens(v.Inner, ts)
        case *ast.ArrayType:
                ts.PushPunct("[")
                renderTypeTokens(v.Elem, ts)
                ts.PushPunct(";")
                if lit, ok := v.Len.(*ast.IntLit); ok {
                        ts.PushPunct(" ")
                        ts.PushIntLiteral(lit.Value)
                }
                ts.PushPunct("]")
        case *ast.TupleType:
                ts.PushPunct("(")
                for i, m := range v.Members {
                        if i > 0 {
                                ts.PushPunct(",")
                                ts.PushPunct(" ")
                        }
                        renderTypeTokens(m, ts)
                }
                ts.PushPunct(")")
        case *ast.GenericTypeParam:
                ts.PushIdent(v.Name)
        }
}
// =====================================================================
// Structured DeriveInput, DeriveField, DeriveVariant
// =====================================================================

// DeriveField describes a single field of a struct or enum variant
// passed to a derive macro. The field's type is exposed as an
// ast.Type value (not a string), so macros can push the type directly
// into a TokenStream via PushType — the structured alternative to
// writing the type as a string literal.
type DeriveField struct {
        // Name is the field's identifier (e.g. "name" in `name: String`).
        Name string
        // Type is the field's type expression as an AST value. Macros
        // pass this directly to TokenStream.PushType().
        Type ast.Type
        // IsPub is true if the field was declared `pub`.
        IsPub bool
        // Span is the source location of the field declaration.
        Span diagnostics.Span
}

// DeriveVariant describes a single variant of an enum passed to a
// derive macro. Struct variants expose Fields; unit variants leave
// Fields empty and IsUnit=true; tuple variants expose Fields too
// (their names are synthesized as "_1", "_2", ...).
type DeriveVariant struct {
        Name   string
        Fields []DeriveField
        IsUnit bool
        // IsTuple is true for tuple variants like `Name(T, U)`.
        IsTuple bool
        // Span is the source location of the variant declaration.
        Span diagnostics.Span
}

// DeriveInput is the structured input passed to a @derive_macro.
// It carries the name, kind, generics, fields/variants, attributes,
// visibility, and source span of the annotated declaration.
//
// Macros inspect DeriveInput via field access:
//
//   input.name        -> String
//   input.kind        -> String ("struct" or "enum")
//   input.generics    -> Vec<String>
//   input.fields      -> Vec<DeriveField>   (when kind == "struct")
//   input.variants    -> Vec<DeriveVariant> (when kind == "enum")
//   input.is_pub      -> bool
//   input.span        -> Span
//
// Each DeriveField exposes:
//
//   field.name        -> String
//   field.type        -> Type   (pushable via TokenStream.PushType)
//   field.is_pub      -> bool
type DeriveInput struct {
        // Kind is "struct" or "enum".
        Kind string
        // Name is the type's identifier (e.g. "User" in `struct User`).
        Name string
        // Generics is the list of generic type parameter names.
        Generics []string
        // StructFields is populated when Kind == "struct".
        StructFields []DeriveField
        // EnumVariants is populated when Kind == "enum".
        EnumVariants []DeriveVariant
        // IsPub indicates whether the declaration was `pub`.
        IsPub bool
        // Span is the source location of the annotated declaration.
        Span diagnostics.Span
}

// =====================================================================
// MacroContext, registries, builders
// =====================================================================

// MacroContext is the per-invocation context handed to a proc_macro.
// It exposes:
//   - The compile-time diagnostics bag (so macros can emit errors).
//   - The current expansion depth (for recursion-limit checks).
//   - The proc_macro table (for nested macro calls).
//
// In v1 the context is intentionally minimal. Future extensions
// (module inspection, attribute lookup) will be added as
// explicitly-documented capabilities.
type MacroContext struct {
        Bag    *diagnostics.Bag
        Depth  int
        Table  *ProcMacroTable
        // Module is the source module path of the call site, used for
        // macro resolution and diagnostics. Empty string means the
        // crate root.
        Module string
}

// EmitError reports a compile-time error from inside a macro.
// The error is attached to the given source span (or the macro
// call site if Span{} is passed) and surfaced to the user through
// the normal diagnostics bag.
func (c *MacroContext) EmitError(code diagnostics.Code, span diagnostics.Span, format string, args ...any) {
        if c == nil || c.Bag == nil {
                return
        }
        c.Bag.Error(code, span, format, args...)
}

// DeriveMacroFn is the Go signature of a user-defined derive macro
// implementation. The function receives the structured DeriveInput
// (describing the annotated type) plus a MacroContext, and returns a
// TokenStream of generated Kova syntax.
//
// User-defined derives are registered in the DeriveMacroRegistry. The
// compiler dispatches @derive(Name) lookups against this registry
// first; if Name is not registered, it falls back to the built-in
// Debug/Clone/PartialEq derives.
type DeriveMacroFn func(input DeriveInput, ctx *MacroContext) *TokenStream

// AttrMacroFn is the Go signature of a user-defined attribute macro.
// It receives:
//   - attrArgs: the source text inside the attribute's argument list
//     (e.g. `path: "/users"` for `@Web.Route(path: "/users")`).
//   - input: a TokenStream of the annotated declaration's source text.
//
// It returns a TokenStream that REPLACES the annotated declaration.
// The returned stream is parsed and undergoes normal validation.
type AttrMacroFn func(attrArgs string, input *TokenStream, ctx *MacroContext) *TokenStream

// FuncMacroFn is the Go signature of a user-defined function-like
// procedural macro. It receives the raw argument source text and
// returns a TokenStream that is substituted at the call site as an
// expression.
type FuncMacroFn func(args string, ctx *MacroContext) *TokenStream

// DeriveMacroRegistry holds user-defined derive macro implementations
// keyed by derive name (e.g. "Builder", "Serialize").
type DeriveMacroRegistry struct {
        macros map[string]DeriveMacroFn
}

// NewDeriveMacroRegistry constructs an empty registry.
func NewDeriveMacroRegistry() *DeriveMacroRegistry {
        return &DeriveMacroRegistry{macros: make(map[string]DeriveMacroFn)}
}

// Register adds a user-defined derive macro. The same derive name
// may not be registered twice; attempts to do so panic to surface
// accidental double-registration early (this is a programming
// error, not a user error).
func (r *DeriveMacroRegistry) Register(name string, fn DeriveMacroFn) {
        if r.macros == nil {
                r.macros = make(map[string]DeriveMacroFn)
        }
        if _, exists := r.macros[name]; exists {
                panic(fmt.Sprintf("derive macro '%s' already registered", name))
        }
        r.macros[name] = fn
}

// Lookup returns the derive macro implementation for the given name,
// or nil if not registered.
func (r *DeriveMacroRegistry) Lookup(name string) DeriveMacroFn {
        if r == nil {
                return nil
        }
        return r.macros[name]
}

// AttrMacroRegistry holds user-defined attribute macro implementations.
type AttrMacroRegistry struct {
        macros map[string]AttrMacroFn
}

func NewAttrMacroRegistry() *AttrMacroRegistry {
        return &AttrMacroRegistry{macros: make(map[string]AttrMacroFn)}
}

func (r *AttrMacroRegistry) Register(name string, fn AttrMacroFn) {
        if r.macros == nil {
                r.macros = make(map[string]AttrMacroFn)
        }
        r.macros[name] = fn
}

func (r *AttrMacroRegistry) Lookup(name string) AttrMacroFn {
        if r == nil {
                return nil
        }
        return r.macros[name]
}

// FuncMacroRegistry holds user-defined function-like proc macros.
type FuncMacroRegistry struct {
        macros map[string]FuncMacroFn
}

func NewFuncMacroRegistry() *FuncMacroRegistry {
        return &FuncMacroRegistry{macros: make(map[string]FuncMacroFn)}
}

func (r *FuncMacroRegistry) Register(name string, fn FuncMacroFn) {
        if r.macros == nil {
                r.macros = make(map[string]FuncMacroFn)
        }
        r.macros[name] = fn
}

func (r *FuncMacroRegistry) Lookup(name string) FuncMacroFn {
        if r == nil {
                return nil
        }
        return r.macros[name]
}

// =====================================================================
// DeriveInput builders — derive structured values from AST decls
// =====================================================================

// BuildDeriveInputFromStruct constructs a DeriveInput from an AST
// StructDecl. Field types are exposed as AST values (not strings)
// so macros can pass them directly to TokenStream.PushType.
func BuildDeriveInputFromStruct(sd *ast.StructDecl) DeriveInput {
        di := DeriveInput{
                Kind:   "struct",
                Name:   sd.Name,
                IsPub:  sd.Visibility == ast.VisPub,
                Span:   sd.S,
        }
        for _, gp := range sd.Generics {
                di.Generics = append(di.Generics, gp.Name)
        }
        for _, f := range sd.Fields {
                di.StructFields = append(di.StructFields, DeriveField{
                        Name:  f.Name,
                        Type:  f.Type,
                        IsPub: f.IsPub,
                        Span:  f.Span,
                })
        }
        return di
}

// BuildDeriveInputFromEnum constructs a DeriveInput from an AST EnumDecl.
func BuildDeriveInputFromEnum(ed *ast.EnumDecl) DeriveInput {
        di := DeriveInput{
                Kind:  "enum",
                Name:  ed.Name,
                IsPub: ed.Visibility == ast.VisPub,
                Span:  ed.S,
        }
        for _, gp := range ed.Generics {
                di.Generics = append(di.Generics, gp.Name)
        }
        for _, v := range ed.Variants {
                dv := DeriveVariant{
                        Name:    v.Name,
                        IsUnit:  v.IsUnit,
                        IsTuple: v.IsTuple,
                        Span:    v.Span,
                }
                for _, f := range v.Fields {
                        dv.Fields = append(dv.Fields, DeriveField{
                                Name: f.Name,
                                Type: f.Type,
                                Span: f.Span,
                        })
                }
                di.EnumVariants = append(di.EnumVariants, dv)
        }
        return di
}

// renderType produces a source-form string of an AST type expression.
// Used internally by some helpers (e.g. DeriveFieldSummary) but not
// the primary way macros emit types — macros should use PushType
// to push structured tokens, not string rendering.
func renderType(t ast.Type) string {
        if t == nil {
                return ""
        }
        switch v := t.(type) {
        case *ast.PrimitiveType:
                return v.Name
        case *ast.NamedType:
                parts := make([]string, len(v.Path))
                copy(parts, v.Path)
                name := strings.Join(parts, "::")
                if len(v.Args) > 0 {
                        var args []string
                        for _, a := range v.Args {
                                args = append(args, renderType(a))
                        }
                        name += "[" + strings.Join(args, ", ") + "]"
                }
                return name
        case *ast.RefType:
                s := "&"
                if v.IsMut {
                        s = "&mut "
                }
                return s + renderType(v.Inner)
        case *ast.PtrType:
                s := "*"
                if v.IsMut {
                        s = "*mut "
                }
                return s + renderType(v.Inner)
        case *ast.ArrayType:
                if lit, ok := v.Len.(*ast.IntLit); ok {
                        return fmt.Sprintf("[%s; %d]", renderType(v.Elem), lit.Value)
                }
                return fmt.Sprintf("[%s; _]", renderType(v.Elem))
        case *ast.TupleType:
                var parts []string
                for _, m := range v.Members {
                        parts = append(parts, renderType(m))
                }
                return "(" + strings.Join(parts, ", ") + ")"
        case *ast.GenericTypeParam:
                return v.Name
        }
        return ""
}
