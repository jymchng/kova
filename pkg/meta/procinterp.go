// Package meta - extended proc_macro interpreter supporting structured
// TokenStream and DeriveInput values.
//
// The interpreter evaluates a subset of Kova at compile time. It supports:
//   - Literals: int, string, bool
//   - Arithmetic, comparison, logical operators
//   - If/else, while, for-loop (over lists)
//   - let/return/assign statements
//   - Field access on structured Values (input.name, field.type)
//   - List indexing (input.fields[0])
//   - Method calls on TokenStream (push_ident, push_punct, push_group,
//     push_type, push_string_literal, etc.) — the structured alternative
//     to string concatenation
//   - Function calls (TokenStream.new, String.new, len)
//   - Nested proc_macro calls (recursive, with depth limit)
//
// The interpreter returns Values. When a derive macro returns a
// TokenStream Value, the compiler renders it via Render() and re-parses
// it through the standard parser. Generated code thus undergoes
// normal name resolution, type checking, ownership checking, and
// safety validation.
package meta

import (
        "fmt"
        "strings"

        "github.com/kova/kova-compiler/pkg/ast"
        "github.com/kova/kova-compiler/pkg/diagnostics"
)

// ValueKind classifies the kind of interpreter value held in a Value.
type ValueKind int

const (
        ValueInt ValueKind = iota
        ValueString
        ValueBool
        ValueUnit
        // ValueStruct holds a structured compile-time value used to
        // represent DeriveInput / DeriveField / DeriveVariant inside the
        // interpreter. Struct values expose named fields that proc macros
        // can read via field access expressions (input.name, field.type).
        ValueStruct
        // ValueList holds a list of Values, used to represent e.g. the
        // .fields field of a DeriveInput (a list of DeriveField structs).
        ValueList
        // ValueTokenStream holds a *TokenStream pointer. Macros build
        // token streams via the builder API (push_ident, push_punct,
        // push_group, push_type) — NOT via string concatenation.
        ValueTokenStream
        // ValueDelim holds a DelimiterKind, used as an argument to
        // push_group (e.g. Delimiter.Braces).
        ValueDelim
        // ValueType holds an AST type expression, exposed by DeriveField.type
        // so macros can push it via TokenStream.push_type(ty).
        ValueType
)

// Value is an interpreter value. The active field is determined by Kind.
type Value struct {
        Kind ValueKind
        Int  int64
        Str  string
        Bool bool
        Delim DelimiterKind
        // Struct holds a map of field-name -> Value when Kind == ValueStruct.
        Struct map[string]Value
        // List holds an ordered slice of Values when Kind == ValueList.
        List []Value
        // TS holds a *TokenStream pointer when Kind == ValueTokenStream.
        TS *TokenStream
        // Ty holds an AST type expression when Kind == ValueType.
        Ty ast.Type
}

// procInterp walks AST nodes and evaluates them at compile time. It
// reports errors via the shared diagnostics Bag.
type procInterp struct {
        bag    *diagnostics.Bag
        table  *ProcMacroTable // for nested proc_macro calls
        // depth tracks the current recursion depth (nested macro calls).
        // Used to enforce MacroMaxRecursionDepth.
        depth int
        // steps counts the number of expression evaluations. Used to
        // enforce MacroMaxSteps (an interpreter step budget).
        steps int
}

const (
        // MacroMaxRecursionDepth is the maximum allowed nesting of
        // proc_macro calls. Exceeding this raises a diagnostic.
        MacroMaxRecursionDepth = 64
        // MacroMaxSteps is the maximum number of expression evaluations
        // a single proc_macro invocation can perform. Exceeding this
        // raises a "macro evaluation step limit exceeded" diagnostic.
        MacroMaxSteps = 100000
        // MacroMaxGeneratedTokens is the maximum size (in characters)
        // of the source text rendered from a TokenStream returned by a
        // proc_macro. Macros that generate extremely large output are
        // stopped to prevent accidental memory exhaustion.
        MacroMaxGeneratedTokens = 1 << 20 // 1 MiB
        // MacroMaxGeneratedDecls is the maximum number of top-level
        // items a single macro invocation may generate. Exceeding this
        // raises a "macro generated too many declarations" diagnostic.
        MacroMaxGeneratedDecls = 1024
)

func newProcInterp(bag *diagnostics.Bag) *procInterp {
        return &procInterp{bag: bag}
}

// execBlock evaluates a block of statements, returning the value of
// the trailing expression (or the last return statement's value).
func (p *procInterp) execBlock(b *ast.Block, env map[string]Value) (Value, string) {
        v, err, _ := p.execBlockReturn(b, env)
        return v, err
}

func copyEnv(env map[string]Value) map[string]Value {
        out := make(map[string]Value, len(env))
        for k, v := range env {
                out[k] = v
        }
        return out
}

// execStmt evaluates one statement. The third return value is true if
// the statement was a `return` (so callers should propagate the value).
func (p *procInterp) execStmt(s ast.Stmt, env map[string]Value) (Value, string, bool) {
        if s == nil {
                return Value{Kind: ValueUnit}, "", false
        }
        switch v := s.(type) {
        case *ast.LetStmt:
                val, err := p.evalExpr(v.Init, env)
                if err != "" {
                        return Value{}, err, false
                }
                if ip, ok := v.Pattern.(*ast.IdentPattern); ok {
                        env[ip.Name] = val
                }
                return Value{Kind: ValueUnit}, "", false
        case *ast.ExprStmt:
                _, err := p.evalExpr(v.X, env)
                return Value{Kind: ValueUnit}, err, false
        case *ast.ReturnStmt:
                val, err := p.evalExpr(v.Value, env)
                if err != "" {
                        return Value{}, err, false
                }
                return val, "", true
        case *ast.AssignStmt:
                rhs, err := p.evalExpr(v.Value, env)
                if err != "" {
                        return Value{}, err, false
                }
                if id, ok := v.Target.(*ast.Ident); ok && len(id.Path) == 1 {
                        env[id.Path[0]] = rhs
                }
                return Value{Kind: ValueUnit}, "", false
        case *ast.IfStmt:
                cond, err := p.evalExpr(v.Cond, env)
                if err != "" {
                        return Value{}, err, false
                }
                if cond.Kind != ValueBool {
                        return Value{}, "if condition must be bool", false
                }
                if cond.Bool {
                        val, err, isRet := p.execBlockReturn(v.Then, env)
                        return val, err, isRet
                }
                if v.Else != nil {
                        return p.execStmt(v.Else, env)
                }
                return Value{Kind: ValueUnit}, "", false
        case *ast.WhileStmt:
                for {
                        cond, err := p.evalExpr(v.Cond, env)
                        if err != "" {
                                return Value{}, err, false
                        }
                        if cond.Kind != ValueBool {
                                return Value{}, "while condition must be bool", false
                        }
                        if !cond.Bool {
                                break
                        }
                        _, err, isRet := p.execBlockReturn(v.Body, env)
                        if err != "" {
                                return Value{}, err, false
                        }
                        if isRet {
                                val, _, _ := p.execBlockReturn(v.Body, env)
                                return val, "", true
                        }
                }
                return Value{Kind: ValueUnit}, "", false
        case *ast.ForStmt:
                iter, err := p.evalExpr(v.Iter, env)
                if err != "" {
                        return Value{}, err, false
                }
                if iter.Kind != ValueList {
                        return Value{}, "for-loop iterable must be a list", false
                }
                if ip, ok := v.Pattern.(*ast.IdentPattern); ok {
                        for _, item := range iter.List {
                                childEnv := copyEnv(env)
                                childEnv[ip.Name] = item
                                _, err, isRet := p.execBlockReturn(v.Body, childEnv)
                                if err != "" {
                                        return Value{}, err, false
                                }
                                if isRet {
                                        val, _, _ := p.execBlockReturn(v.Body, childEnv)
                                        return val, "", true
                                }
                                env[ip.Name] = childEnv[ip.Name]
                        }
                }
                return Value{Kind: ValueUnit}, "", false
        case *ast.Block:
                val, err, isRet := p.execBlockReturn(v, env)
                return val, err, isRet
        }
        return Value{Kind: ValueUnit}, "", false
}

// execBlockReturn runs a block and returns (value, error, isReturn).
func (p *procInterp) execBlockReturn(b *ast.Block, env map[string]Value) (Value, string, bool) {
        if b == nil {
                return Value{Kind: ValueUnit}, "", false
        }
        scope := copyEnv(env)
        for _, s := range b.Stmts {
                v, err, isReturn := p.execStmt(s, scope)
                if err != "" {
                        return Value{}, err, false
                }
                if isReturn {
                        return v, "", true
                }
        }
        return Value{Kind: ValueUnit}, "", false
}

// tick increments the step counter and returns true if the limit was
// exceeded. The caller should return an error in that case.
func (p *procInterp) tick() bool {
        p.steps++
        return p.steps > MacroMaxSteps
}

// evalExpr evaluates an expression to a Value.
func (p *procInterp) evalExpr(e ast.Expr, env map[string]Value) (Value, string) {
        if e == nil {
                return Value{Kind: ValueUnit}, ""
        }
        if p.tick() {
                return Value{}, "macro evaluation step limit exceeded"
        }
        switch v := e.(type) {
        case *ast.IntLit:
                return Value{Kind: ValueInt, Int: v.Value}, ""
        case *ast.StringLit:
                return Value{Kind: ValueString, Str: v.Value}, ""
        case *ast.BoolLit:
                return Value{Kind: ValueBool, Bool: v.Value}, ""
        case *ast.UnitLit:
                return Value{Kind: ValueUnit}, ""
        case *ast.Ident:
                if len(v.Path) == 1 {
                        if val, ok := env[v.Path[0]]; ok {
                                return val, ""
                        }
                        switch v.Path[0] {
                        case "true":
                                return Value{Kind: ValueBool, Bool: true}, ""
                        case "false":
                                return Value{Kind: ValueBool, Bool: false}, ""
                        }
                        // Delimiter enum constants: Braces, Parens, Brackets
                        switch v.Path[0] {
                        case "Braces":
                                return Value{Kind: ValueDelim, Delim: DelimBrace}, ""
                        case "Parens":
                                return Value{Kind: ValueDelim, Delim: DelimParen}, ""
                        case "Brackets":
                                return Value{Kind: ValueDelim, Delim: DelimBracket}, ""
                        }
                        return Value{}, fmt.Sprintf("undefined name %s", v.Path[0])
                }
                if len(v.Path) == 2 && v.Path[0] == "Delimiter" {
                        switch v.Path[1] {
                        case "Braces":
                                return Value{Kind: ValueDelim, Delim: DelimBrace}, ""
                        case "Parens":
                                return Value{Kind: ValueDelim, Delim: DelimParen}, ""
                        case "Brackets":
                                return Value{Kind: ValueDelim, Delim: DelimBracket}, ""
                        }
                }
                return Value{}, fmt.Sprintf("unsupported identifier path %v", v.Path)
        case *ast.BinaryExpr:
                return p.evalBinary(v, env)
        case *ast.UnaryExpr:
                x, err := p.evalExpr(v.X, env)
                if err != "" {
                        return Value{}, err
                }
                switch v.Op {
                case "-":
                        if x.Kind != ValueInt {
                                return Value{}, "unary - requires int"
                        }
                        return Value{Kind: ValueInt, Int: -x.Int}, ""
                case "!":
                        if x.Kind != ValueBool {
                                return Value{}, "unary ! requires bool"
                        }
                        return Value{Kind: ValueBool, Bool: !x.Bool}, ""
                }
                return Value{}, fmt.Sprintf("unsupported unary op %s", v.Op)
        case *ast.IfExpr:
                cond, err := p.evalExpr(v.Cond, env)
                if err != "" {
                        return Value{}, err
                }
                if cond.Kind != ValueBool {
                        return Value{}, "if condition must be bool"
                }
                if cond.Bool {
                        return p.execBlock(v.Then, env)
                }
                if v.Else != nil {
                        return p.execBlock(v.Else, env)
                }
                return Value{Kind: ValueUnit}, ""
        case *ast.BlockExpr:
                return p.execBlock(v.Block, env)
        case *ast.InterpString:
                var sb strings.Builder
                for _, part := range v.Parts {
                        if part.IsExpr {
                                val, err := p.evalExpr(part.Expr, env)
                                if err != "" {
                                        return Value{}, err
                                }
                                sb.WriteString(renderScalar(val))
                        } else {
                                sb.WriteString(part.Text)
                        }
                }
                return Value{Kind: ValueString, Str: sb.String()}, ""
        case *ast.FieldExpr:
                recv, err := p.evalExpr(v.Recv, env)
                if err != "" {
                        return Value{}, err
                }
                return p.readStructField(recv, v.Field)
        case *ast.IndexExpr:
                recv, err := p.evalExpr(v.Recv, env)
                if err != "" {
                        return Value{}, err
                }
                if recv.Kind != ValueList {
                        return Value{}, "indexing requires a list"
                }
                idx, err := p.evalExpr(v.Idx, env)
                if err != "" {
                        return Value{}, err
                }
                if idx.Kind != ValueInt {
                        return Value{}, "list index must be int"
                }
                i := int(idx.Int)
                if i < 0 || i >= len(recv.List) {
                        return Value{}, fmt.Sprintf("list index %d out of bounds", i)
                }
                return recv.List[i], ""
        case *ast.SliceExpr:
                // A slice of a compile-time list: `xs[lo..hi]` is the contained
                // run of values, the same bounds the runtime slice uses (an open
                // end is the list's own length, and `..=` includes its bound).
                recv, err := p.evalExpr(v.Recv, env)
                if err != "" {
                        return Value{}, err
                }
                if recv.Kind != ValueList {
                        return Value{}, "slicing requires a list"
                }
                lo, hi := 0, len(recv.List)
                if v.Lo != nil {
                        lv, err := p.evalExpr(v.Lo, env)
                        if err != "" {
                                return Value{}, err
                        }
                        if lv.Kind != ValueInt {
                                return Value{}, "slice bound must be int"
                        }
                        lo = int(lv.Int)
                }
                if v.Hi != nil {
                        hv, err := p.evalExpr(v.Hi, env)
                        if err != "" {
                                return Value{}, err
                        }
                        if hv.Kind != ValueInt {
                                return Value{}, "slice bound must be int"
                        }
                        hi = int(hv.Int)
                        if v.Inclusive {
                                hi++
                        }
                }
                if lo < 0 || hi < lo || hi > len(recv.List) {
                        return Value{}, fmt.Sprintf("slice %d..%d out of bounds for a list of length %d", lo, hi, len(recv.List))
                }
                return Value{Kind: ValueList, List: append([]Value{}, recv.List[lo:hi]...)}, ""
        case *ast.MethodCallExpr:
                return p.evalMethodCall(v, env)
        case *ast.CallExpr:
                return p.evalCall(v, env)
        case *ast.MacroCallExpr:
                if p.table == nil {
                        return Value{}, fmt.Sprintf("nested macro call %s! not allowed (no proc_macro table)", v.Name)
                }
                if p.depth >= MacroMaxRecursionDepth {
                        return Value{}, fmt.Sprintf("macro recursion depth limit exceeded (%d)", MacroMaxRecursionDepth)
                }
                md := p.table.Lookup(v.Name)
                if md == nil {
                        return Value{}, fmt.Sprintf("unknown proc_macro %s", v.Name)
                }
                argVals := make([]Value, len(v.Args))
                for i, a := range v.Args {
                        val, err := p.evalExpr(a, env)
                        if err != "" {
                                return Value{}, err
                        }
                        argVals[i] = val
                }
                childEnv := make(map[string]Value)
                for i, param := range md.Decl.Params {
                        if param.IsSelf || param.IsRefSelf {
                                continue
                        }
                        if i < len(argVals) {
                                childEnv[param.Name] = argVals[i]
                        }
                }
                savedDepth := p.depth
                p.depth++
                savedTable := p.table
                result, err := p.execBlock(md.Decl.Body, childEnv)
                p.table = savedTable
                p.depth = savedDepth
                if err != "" {
                        return Value{}, err
                }
                return result, ""
        }
        return Value{}, fmt.Sprintf("unsupported expression %T", e)
}

// readStructField reads a named field from a struct Value, with special
// handling for DeriveInput/DeriveField/DeriveVariant field names.
func (p *procInterp) readStructField(v Value, field string) (Value, string) {
        switch v.Kind {
        case ValueStruct:
                if val, ok := v.Struct[field]; ok {
                        return val, ""
                }
                return Value{}, fmt.Sprintf("struct has no field %s", field)
        }
        return Value{}, fmt.Sprintf("cannot access field %s on %s", field, valueKindName(v.Kind))
}

// evalMethodCall handles method calls on interpreter values.
// Supports:
//   - TokenStream.push_ident(name)
//   - TokenStream.push_keyword(kw)
//   - TokenStream.push_literal(lit)
//   - TokenStream.push_string_literal(s)
//   - TokenStream.push_int_literal(n)
//   - TokenStream.push_punct(punct)
//   - TokenStream.push_group(delim, child)
//   - TokenStream.push_type(ty)
//   - TokenStream.push_stream(other)
//   - TokenStream.push_field(name, ty)
//   - TokenStream.len()
//   - TokenStream.is_empty()
//   - list.len(), list.is_empty()
//   - string.len(), string.is_empty()
func (p *procInterp) evalMethodCall(v *ast.MethodCallExpr, env map[string]Value) (Value, string) {
        recv, err := p.evalExpr(v.Recv, env)
        if err != "" {
                return Value{}, err
        }
        switch recv.Kind {
        case ValueTokenStream:
                return p.evalTokenStreamMethod(recv.TS, v, env)
        case ValueList:
                switch v.Method {
                case "len":
                        return Value{Kind: ValueInt, Int: int64(len(recv.List))}, ""
                case "is_empty":
                        return Value{Kind: ValueBool, Bool: len(recv.List) == 0}, ""
                }
                return Value{}, fmt.Sprintf("list has no method %s", v.Method)
        case ValueString:
                switch v.Method {
                case "len":
                        return Value{Kind: ValueInt, Int: int64(len(recv.Str))}, ""
                case "is_empty":
                        return Value{Kind: ValueBool, Bool: recv.Str == ""}, ""
                }
                return Value{}, fmt.Sprintf("string has no method %s", v.Method)
        case ValueStruct:
                return Value{}, fmt.Sprintf("struct value has no method %s", v.Method)
        }
        return Value{}, fmt.Sprintf("cannot call method %s on %s", v.Method, valueKindName(recv.Kind))
}

// evalTokenStreamMethod dispatches a method call on a *TokenStream.
// This is the core of the structured TokenStream builder API.
func (p *procInterp) evalTokenStreamMethod(ts *TokenStream, v *ast.MethodCallExpr, env map[string]Value) (Value, string) {
        switch v.Method {
        case "push_ident":
                if len(v.Args) != 1 {
                        return Value{}, "push_ident takes 1 argument"
                }
                arg, err := p.evalExpr(v.Args[0], env)
                if err != "" {
                        return Value{}, err
                }
                if arg.Kind != ValueString {
                        return Value{}, "push_ident requires a string"
                }
                ts.PushIdent(arg.Str)
                return Value{Kind: ValueUnit}, ""
        case "push_keyword":
                if len(v.Args) != 1 {
                        return Value{}, "push_keyword takes 1 argument"
                }
                arg, err := p.evalExpr(v.Args[0], env)
                if err != "" {
                        return Value{}, err
                }
                if arg.Kind != ValueString {
                        return Value{}, "push_keyword requires a string"
                }
                ts.PushKeyword(arg.Str)
                return Value{Kind: ValueUnit}, ""
        case "push_literal":
                if len(v.Args) != 1 {
                        return Value{}, "push_literal takes 1 argument"
                }
                arg, err := p.evalExpr(v.Args[0], env)
                if err != "" {
                        return Value{}, err
                }
                if arg.Kind != ValueString {
                        return Value{}, "push_literal requires a string"
                }
                ts.PushLiteral(arg.Str)
                return Value{Kind: ValueUnit}, ""
        case "push_string_literal":
                if len(v.Args) != 1 {
                        return Value{}, "push_string_literal takes 1 argument"
                }
                arg, err := p.evalExpr(v.Args[0], env)
                if err != "" {
                        return Value{}, err
                }
                if arg.Kind != ValueString {
                        return Value{}, "push_string_literal requires a string"
                }
                ts.PushStringLiteral(arg.Str)
                return Value{Kind: ValueUnit}, ""
        case "push_int_literal":
                if len(v.Args) != 1 {
                        return Value{}, "push_int_literal takes 1 argument"
                }
                arg, err := p.evalExpr(v.Args[0], env)
                if err != "" {
                        return Value{}, err
                }
                if arg.Kind != ValueInt {
                        return Value{}, "push_int_literal requires an int"
                }
                ts.PushIntLiteral(arg.Int)
                return Value{Kind: ValueUnit}, ""
        case "push_punct":
                if len(v.Args) != 1 {
                        return Value{}, "push_punct takes 1 argument"
                }
                arg, err := p.evalExpr(v.Args[0], env)
                if err != "" {
                        return Value{}, err
                }
                if arg.Kind != ValueString {
                        return Value{}, "push_punct requires a string"
                }
                ts.PushPunct(arg.Str)
                return Value{Kind: ValueUnit}, ""
        case "push_group":
                if len(v.Args) != 2 {
                        return Value{}, "push_group takes 2 arguments (delimiter, child)"
                }
                delimVal, err := p.evalExpr(v.Args[0], env)
                if err != "" {
                        return Value{}, err
                }
                if delimVal.Kind != ValueDelim {
                        return Value{}, "push_group's first argument must be a Delimiter (Braces, Parens, or Brackets)"
                }
                childVal, err := p.evalExpr(v.Args[1], env)
                if err != "" {
                        return Value{}, err
                }
                if childVal.Kind != ValueTokenStream {
                        return Value{}, "push_group's second argument must be a TokenStream"
                }
                ts.PushGroup(delimVal.Delim, childVal.TS)
                return Value{Kind: ValueUnit}, ""
        case "push_type":
                if len(v.Args) != 1 {
                        return Value{}, "push_type takes 1 argument"
                }
                arg, err := p.evalExpr(v.Args[0], env)
                if err != "" {
                        return Value{}, err
                }
                if arg.Kind != ValueType {
                        return Value{}, "push_type requires a Type value (e.g. field.type)"
                }
                ts.PushType(arg.Ty)
                return Value{Kind: ValueUnit}, ""
        case "push_stream":
                if len(v.Args) != 1 {
                        return Value{}, "push_stream takes 1 argument"
                }
                arg, err := p.evalExpr(v.Args[0], env)
                if err != "" {
                        return Value{}, err
                }
                if arg.Kind != ValueTokenStream {
                        return Value{}, "push_stream requires a TokenStream"
                }
                ts.PushStream(arg.TS)
                return Value{Kind: ValueUnit}, ""
        case "push_field":
                // push_field(name, ty) — pushes "name: ty" tokens
                if len(v.Args) != 2 {
                        return Value{}, "push_field takes 2 arguments (name, type)"
                }
                nameVal, err := p.evalExpr(v.Args[0], env)
                if err != "" {
                        return Value{}, err
                }
                if nameVal.Kind != ValueString {
                        return Value{}, "push_field name must be a string"
                }
                typeVal, err := p.evalExpr(v.Args[1], env)
                if err != "" {
                        return Value{}, err
                }
                if typeVal.Kind != ValueType {
                        return Value{}, "push_field type must be a Type value"
                }
                ts.PushIdent(nameVal.Str)
                ts.PushPunct(":")
                ts.PushType(typeVal.Ty)
                return Value{Kind: ValueUnit}, ""
        case "len":
                return Value{Kind: ValueInt, Int: int64(ts.Len())}, ""
        case "is_empty":
                return Value{Kind: ValueBool, Bool: ts.Empty()}, ""
        }
        return Value{}, fmt.Sprintf("TokenStream has no method %s", v.Method)
}

// evalCall handles free function calls (e.g., TokenStream.new(),
// String::new(), len(list), panic(msg), assert(cond[, msg])).
//
// panic(msg): raises a compile-time panic. The interpreter returns a
// special error message prefixed with "panic: " so the caller (proc_macro
// dispatcher) can identify it as a user-triggered panic rather than an
// internal compiler error.
//
// assert(cond[, msg]): evaluates the condition; if false, raises a
// compile-time panic with the message (or a default "assertion failed").
func (p *procInterp) evalCall(v *ast.CallExpr, env map[string]Value) (Value, string) {
        // panic(msg) — compile-time panic.
        if id, ok := v.Callee.(*ast.Ident); ok && len(id.Path) == 1 && id.Path[0] == "panic" {
                if len(v.Args) < 1 {
                        return Value{}, "panic: (no message)"
                }
                msg, err := p.evalExpr(v.Args[0], env)
                if err != "" {
                        return Value{}, err
                }
                if msg.Kind == ValueString {
                        return Value{}, fmt.Sprintf("panic: %s", msg.Str)
                }
                return Value{}, "panic: (non-string message)"
        }
        // assert(cond[, msg]) — compile-time assertion.
        if id, ok := v.Callee.(*ast.Ident); ok && len(id.Path) == 1 && id.Path[0] == "assert" {
                if len(v.Args) < 1 {
                        return Value{}, "assert expects 1 or 2 arguments"
                }
                cond, err := p.evalExpr(v.Args[0], env)
                if err != "" {
                        return Value{}, err
                }
                if cond.Kind != ValueBool {
                        return Value{}, "assert condition must be bool"
                }
                if !cond.Bool {
                        // Assertion failed — raise a compile-time panic.
                        if len(v.Args) >= 2 {
                                msg, msgErr := p.evalExpr(v.Args[1], env)
                                if msgErr == "" && msg.Kind == ValueString {
                                        return Value{}, fmt.Sprintf("panic: assertion failed: %s", msg.Str)
                                }
                        }
                        return Value{}, "panic: assertion failed"
                }
                return Value{Kind: ValueUnit}, ""
        }
        // TokenStream::new() / TokenStream.new() -> empty TokenStream
        if id, ok := v.Callee.(*ast.Ident); ok && len(id.Path) == 2 && id.Path[0] == "TokenStream" && id.Path[1] == "new" {
                return Value{Kind: ValueTokenStream, TS: NewTokenStream()}, ""
        }
        // String::new() -> ""
        if id, ok := v.Callee.(*ast.Ident); ok && len(id.Path) == 2 && id.Path[0] == "String" && id.Path[1] == "new" {
                return Value{Kind: ValueString, Str: ""}, ""
        }
        // len(x) -> int
        if id, ok := v.Callee.(*ast.Ident); ok && len(id.Path) == 1 && id.Path[0] == "len" {
                if len(v.Args) != 1 {
                        return Value{}, "len() takes 1 argument"
                }
                arg, err := p.evalExpr(v.Args[0], env)
                if err != "" {
                        return Value{}, err
                }
                switch arg.Kind {
                case ValueString:
                        return Value{Kind: ValueInt, Int: int64(len(arg.Str))}, ""
                case ValueList:
                        return Value{Kind: ValueInt, Int: int64(len(arg.List))}, ""
                case ValueTokenStream:
                        return Value{Kind: ValueInt, Int: int64(arg.TS.Len())}, ""
                }
                return Value{}, "len() requires string, list, or TokenStream"
        }
        return Value{}, fmt.Sprintf("unsupported call expression")
}

func valueKindName(k ValueKind) string {
        switch k {
        case ValueInt:
                return "int"
        case ValueString:
                return "string"
        case ValueBool:
                return "bool"
        case ValueUnit:
                return "unit"
        case ValueStruct:
                return "struct"
        case ValueList:
                return "list"
        case ValueTokenStream:
                return "TokenStream"
        case ValueDelim:
                return "Delimiter"
        case ValueType:
                return "Type"
        }
        return "unknown"
}

func (p *procInterp) evalBinary(v *ast.BinaryExpr, env map[string]Value) (Value, string) {
        l, err := p.evalExpr(v.L, env)
        if err != "" {
                return Value{}, err
        }
        r, err := p.evalExpr(v.R, env)
        if err != "" {
                return Value{}, err
        }
        switch v.Op {
        case "+":
                if l.Kind == ValueInt && r.Kind == ValueInt {
                        return Value{Kind: ValueInt, Int: l.Int + r.Int}, ""
                }
                // String concatenation (string + string)
                if l.Kind == ValueString && r.Kind == ValueString {
                        return Value{Kind: ValueString, Str: l.Str + r.Str}, ""
                }
                return Value{}, "type mismatch for + (use TokenStream.push_* methods to build TokenStreams)"
        case "-":
                if l.Kind == ValueInt && r.Kind == ValueInt {
                        return Value{Kind: ValueInt, Int: l.Int - r.Int}, ""
                }
                return Value{}, "type mismatch for -"
        case "*":
                if l.Kind == ValueInt && r.Kind == ValueInt {
                        return Value{Kind: ValueInt, Int: l.Int * r.Int}, ""
                }
                return Value{}, "type mismatch for *"
        case "/":
                if l.Kind == ValueInt && r.Kind == ValueInt {
                        if r.Int == 0 {
                                return Value{}, "division by zero"
                        }
                        return Value{Kind: ValueInt, Int: l.Int / r.Int}, ""
                }
                return Value{}, "type mismatch for /"
        case "%":
                if l.Kind == ValueInt && r.Kind == ValueInt {
                        if r.Int == 0 {
                                return Value{}, "modulo by zero"
                        }
                        return Value{Kind: ValueInt, Int: l.Int % r.Int}, ""
                }
                return Value{}, "type mismatch for %"
        case "==":
                return Value{Kind: ValueBool, Bool: valuesEqual(l, r)}, ""
        case "!=":
                return Value{Kind: ValueBool, Bool: !valuesEqual(l, r)}, ""
        case "<":
                if l.Kind == ValueInt && r.Kind == ValueInt {
                        return Value{Kind: ValueBool, Bool: l.Int < r.Int}, ""
                }
                if l.Kind == ValueString && r.Kind == ValueString {
                        return Value{Kind: ValueBool, Bool: l.Str < r.Str}, ""
                }
                return Value{}, "type mismatch for <"
        case ">":
                if l.Kind == ValueInt && r.Kind == ValueInt {
                        return Value{Kind: ValueBool, Bool: l.Int > r.Int}, ""
                }
                if l.Kind == ValueString && r.Kind == ValueString {
                        return Value{Kind: ValueBool, Bool: l.Str > r.Str}, ""
                }
                return Value{}, "type mismatch for >"
        case "<=":
                if l.Kind == ValueInt && r.Kind == ValueInt {
                        return Value{Kind: ValueBool, Bool: l.Int <= r.Int}, ""
                }
                if l.Kind == ValueString && r.Kind == ValueString {
                        return Value{Kind: ValueBool, Bool: l.Str <= r.Str}, ""
                }
                return Value{}, "type mismatch for <="
        case ">=":
                if l.Kind == ValueInt && r.Kind == ValueInt {
                        return Value{Kind: ValueBool, Bool: l.Int >= r.Int}, ""
                }
                if l.Kind == ValueString && r.Kind == ValueString {
                        return Value{Kind: ValueBool, Bool: l.Str >= r.Str}, ""
                }
                return Value{}, "type mismatch for >="
        case "&&":
                if l.Kind == ValueBool && r.Kind == ValueBool {
                        return Value{Kind: ValueBool, Bool: l.Bool && r.Bool}, ""
                }
                return Value{}, "type mismatch for &&"
        case "||":
                if l.Kind == ValueBool && r.Kind == ValueBool {
                        return Value{Kind: ValueBool, Bool: l.Bool || r.Bool}, ""
                }
                return Value{}, "type mismatch for ||"
        }
        return Value{}, fmt.Sprintf("unsupported binary op %s", v.Op)
}

func valuesEqual(a, b Value) bool {
        if a.Kind != b.Kind {
                return false
        }
        switch a.Kind {
        case ValueInt:
                return a.Int == b.Int
        case ValueString:
                return a.Str == b.Str
        case ValueBool:
                return a.Bool == b.Bool
        case ValueUnit:
                return true
        case ValueList:
                if len(a.List) != len(b.List) {
                        return false
                }
                for i := range a.List {
                        if !valuesEqual(a.List[i], b.List[i]) {
                                return false
                        }
                }
                return true
        case ValueDelim:
                return a.Delim == b.Delim
        }
        return false
}

// renderValue produces a debug-style string of a Value.
func renderValue(v Value) string {
        switch v.Kind {
        case ValueInt:
                return fmt.Sprintf("int(%d)", v.Int)
        case ValueString:
                return fmt.Sprintf("str(%q)", v.Str)
        case ValueBool:
                return fmt.Sprintf("bool(%v)", v.Bool)
        case ValueUnit:
                return "unit"
        case ValueStruct:
                return fmt.Sprintf("struct(%d fields)", len(v.Struct))
        case ValueList:
                return fmt.Sprintf("list(%d items)", len(v.List))
        case ValueTokenStream:
                return fmt.Sprintf("TokenStream(%d tokens)", v.TS.Len())
        case ValueDelim:
                return fmt.Sprintf("Delimiter(%s)", v.Delim)
        case ValueType:
                return fmt.Sprintf("Type(%q)", renderType(v.Ty))
        }
        return "<unknown>"
}

// renderScalar renders a Value as its scalar string form (no type prefix).
// Used for interpolating values into f-strings.
func renderScalar(v Value) string {
        switch v.Kind {
        case ValueInt:
                return fmt.Sprintf("%d", v.Int)
        case ValueString:
                return v.Str
        case ValueBool:
                if v.Bool {
                        return "true"
                }
                return "false"
        case ValueUnit:
                return ""
        }
        return ""
}

// makeDeriveInputValue converts a DeriveInput struct into an interpreter
// Value (Kind=ValueStruct), so user-defined proc macros can read its
// fields (input.name, input.kind, input.fields, etc.).
//
// DeriveField.Type is exposed as a ValueType (Kind==ValueType) carrying
// the AST type expression — so macros can push it via
// TokenStream.push_type(field.type), the structured alternative to
// writing the type as a string literal.
func makeDeriveInputValue(di DeriveInput) Value {
        fields := make(map[string]Value)
        fields["name"] = Value{Kind: ValueString, Str: di.Name}
        fields["kind"] = Value{Kind: ValueString, Str: di.Kind}
        fields["is_pub"] = Value{Kind: ValueBool, Bool: di.IsPub}
        // Generics as a list of strings
        var generics []Value
        for _, g := range di.Generics {
                generics = append(generics, Value{Kind: ValueString, Str: g})
        }
        fields["generics"] = Value{Kind: ValueList, List: generics}
        // Struct fields as a list of DeriveField structs
        var list []Value
        for _, f := range di.StructFields {
                sf := make(map[string]Value)
                sf["name"] = Value{Kind: ValueString, Str: f.Name}
                sf["type"] = Value{Kind: ValueType, Ty: f.Type}
                sf["is_pub"] = Value{Kind: ValueBool, Bool: f.IsPub}
                list = append(list, Value{Kind: ValueStruct, Struct: sf})
        }
        // Variants as a list of DeriveVariant structs
        var variants []Value
        for _, v := range di.EnumVariants {
                sv := make(map[string]Value)
                sv["name"] = Value{Kind: ValueString, Str: v.Name}
                sv["is_unit"] = Value{Kind: ValueBool, Bool: v.IsUnit}
                sv["is_tuple"] = Value{Kind: ValueBool, Bool: v.IsTuple}
                var vfields []Value
                for _, f := range v.Fields {
                        sf := make(map[string]Value)
                        sf["name"] = Value{Kind: ValueString, Str: f.Name}
                        sf["type"] = Value{Kind: ValueType, Ty: f.Type}
                        sf["is_pub"] = Value{Kind: ValueBool, Bool: f.IsPub}
                        vfields = append(vfields, Value{Kind: ValueStruct, Struct: sf})
                }
                sv["fields"] = Value{Kind: ValueList, List: vfields}
                variants = append(variants, Value{Kind: ValueStruct, Struct: sv})
        }
        fields["fields"] = Value{Kind: ValueList, List: list}
        fields["variants"] = Value{Kind: ValueList, List: variants}
        return Value{Kind: ValueStruct, Struct: fields}
}

// silence unused warnings
var _ = strings.NewReader
var _ = diagnostics.Position{}