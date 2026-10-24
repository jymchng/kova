// Package meta - user-defined derive macros and attribute macros
// defined in Kova source code.
//
// This file implements the collection, registration, and dispatch of
// user-defined derive macros (declared with @derive_macro) and
// attribute macros (declared with @attr_macro). They are written
// entirely in Kova: the macro body is interpreted at compile time by
// the proc macro interpreter (procinterp.go) and the returned source
// text is parsed and inserted into the program.
//
// Built-in derives (Debug, Clone, PartialEq) and built-in attributes
// are still hardcoded in derive.go, but the dispatch checks user-defined
// macros FIRST, so users can override or add to the built-in set
// without modifying the compiler.
package meta

import (
        "fmt"
        "strings"

        "github.com/kova/kova-compiler/pkg/ast"
        "github.com/kova/kova-compiler/pkg/diagnostics"
        "github.com/kova/kova-compiler/pkg/parser"
        "github.com/kova/kova-compiler/pkg/source"
)

// UserDeriveMacro is a derive macro implementation defined in Kova
// source code (via @derive_macro fn Name(input: DeriveInput) -> TokenStream).
// The body is interpreted at compile time when the derive is applied.
type UserDeriveMacro struct {
        // Name is the derive name as it appears in @derive(Name).
        // By convention it matches the function name minus the "derive_" prefix.
        Name string
        // Decl is the AST function declaration.
        Decl *ast.FnDecl
        // Span is the source location of the @derive_macro attribute.
        Span diagnostics.Span
        // Module is the source module path where the macro was defined.
        // Used for cross-module visibility checks.
        Module string
        // IsPub indicates whether the macro was declared with `pub`.
        IsPub bool
}

// UserAttrMacro is an attribute macro implementation defined in Kova
// source code (via @attr_macro fn Name(args: &str, input: TokenStream) -> TokenStream).
type UserAttrMacro struct {
        Name   string
        Decl   *ast.FnDecl
        Span   diagnostics.Span
        Module string
        IsPub  bool
}

// UserFuncMacro is a function-like proc macro defined in Kova source
// code (via @func_macro fn Name(args: &str) -> TokenStream).
type UserFuncMacro struct {
        Name   string
        Decl   *ast.FnDecl
        Span   diagnostics.Span
        Module string
        IsPub  bool
}

// UserMacroRegistry collects all user-defined macros (derive, attr,
// func) and provides lookup by name. Each macro carries its source
// module path so callers can enforce visibility rules.
type UserMacroRegistry struct {
        derives map[string]*UserDeriveMacro
        attrs   map[string]*UserAttrMacro
        funcs   map[string]*UserFuncMacro
}

// NewUserMacroRegistry constructs an empty registry.
func NewUserMacroRegistry() *UserMacroRegistry {
        return &UserMacroRegistry{
                derives: make(map[string]*UserDeriveMacro),
                attrs:   make(map[string]*UserAttrMacro),
                funcs:   make(map[string]*UserFuncMacro),
        }
}

// RegisterDerive adds a user-defined derive macro. The Name field
// is the lookup key (what users write in @derive(Name)).
func (r *UserMacroRegistry) RegisterDerive(m *UserDeriveMacro) {
        r.derives[m.Name] = m
}

// RegisterAttr adds a user-defined attribute macro.
func (r *UserMacroRegistry) RegisterAttr(m *UserAttrMacro) {
        r.attrs[m.Name] = m
}

// RegisterFunc adds a user-defined function-like proc macro.
func (r *UserMacroRegistry) RegisterFunc(m *UserFuncMacro) {
        r.funcs[m.Name] = m
}

// LookupDerive returns the user-defined derive macro for the given name
// or nil if not registered.
func (r *UserMacroRegistry) LookupDerive(name string) *UserDeriveMacro {
        if r == nil {
                return nil
        }
        return r.derives[name]
}

// LookupAttr returns the user-defined attribute macro for the given
// name (without namespace) or nil if not registered.
func (r *UserMacroRegistry) LookupAttr(name string) *UserAttrMacro {
        if r == nil {
                return nil
        }
        return r.attrs[name]
}

// LookupFunc returns the user-defined function-like proc macro.
func (r *UserMacroRegistry) LookupFunc(name string) *UserFuncMacro {
        if r == nil {
                return nil
        }
        return r.funcs[name]
}

// CollectUserMacros scans all files for @derive_macro, @attr_macro, and
// @func_macro function declarations and registers them. The macro is
// registered under its function name (e.g., fn derive_Builder -> "Builder"
// if the function name starts with "derive_", otherwise the function name
// itself).
func CollectUserMacros(files []*ast.File, modulePaths []string, r *UserMacroRegistry) {
        for i, f := range files {
                modPath := ""
                if modulePaths != nil && i < len(modulePaths) {
                        modPath = modulePaths[i]
                }
                for _, item := range f.Items {
                        fn, ok := item.(*ast.FnDecl)
                        if !ok {
                                continue
                        }
                        for _, attr := range fn.Attrs {
                                switch attr.Name {
                                case AttrDeriveMacro:
                                        name := deriveMacroName(fn.Name)
                                        r.RegisterDerive(&UserDeriveMacro{
                                                Name:   name,
                                                Decl:   fn,
                                                Span:   attr.Span,
                                                Module: modPath,
                                                IsPub:  fn.Visibility == ast.VisPub,
                                        })
                                case AttrAttrMacro:
                                        r.RegisterAttr(&UserAttrMacro{
                                                Name:   fn.Name,
                                                Decl:   fn,
                                                Span:   attr.Span,
                                                Module: modPath,
                                                IsPub:  fn.Visibility == ast.VisPub,
                                        })
                                case AttrFuncMacro:
                                        r.RegisterFunc(&UserFuncMacro{
                                                Name:   fn.Name,
                                                Decl:   fn,
                                                Span:   attr.Span,
                                                Module: modPath,
                                                IsPub:  fn.Visibility == ast.VisPub,
                                        })
                                }
                        }
                }
        }
}

// deriveMacroName converts a function name like "derive_Builder" to the
// derive lookup name "Builder". If the function name doesn't start with
// "derive_", the function name is used as-is.
func deriveMacroName(fnName string) string {
        if strings.HasPrefix(fnName, "derive_") {
                return fnName[len("derive_"):]
        }
        return fnName
}

// parseGeneratedSource parses a string of Kova source into a list of
// AST items. Used by user-defined derive/attr/func macros to convert
// their TokenStream output back into AST nodes. Errors are reported
// to the diagnostics bag.
//
// Resource limits enforced:
//   - MacroMaxGeneratedTokens: source text length must not exceed this.
//   - MacroMaxGeneratedDecls: number of resulting items must not exceed this.
func parseGeneratedSource(src, macroName, macroKind string, bag *diagnostics.Bag) ([]ast.Item, string) {
        if len(src) > MacroMaxGeneratedTokens {
                bag.Error(diagnostics.EMeta002, diagnostics.Span{},
                        "%s macro %s generated %d bytes of source (limit %d)",
                        macroKind, macroName, len(src), MacroMaxGeneratedTokens)
                return nil, fmt.Sprintf("%s macro %s exceeded generated token limit", macroKind, macroName)
        }
        sf := source.New("<"+macroKind+":"+macroName+">", src)
        subBag := diagnostics.NewBag()
        p := parser.New(sf, subBag)
        f := p.ParseFile()
        if subBag.HasErrors() {
                for _, d := range subBag.Errors() {
                        bag.Error(diagnostics.EMeta004, diagnostics.Span{}, "%s macro %s generated invalid syntax: %s", macroKind, macroName, d.Message)
                }
                return nil, fmt.Sprintf("%s macro %s generated invalid syntax", macroKind, macroName)
        }
        if len(f.Items) > MacroMaxGeneratedDecls {
                bag.Error(diagnostics.EMeta003, diagnostics.Span{},
                        "%s macro %s generated %d declarations (limit %d)",
                        macroKind, macroName, len(f.Items), MacroMaxGeneratedDecls)
                return nil, fmt.Sprintf("%s macro %s exceeded generated declaration limit", macroKind, macroName)
        }
        return f.Items, ""
}

// InvokeUserDerive runs the user-defined derive macro named `name` on
// the given DeriveInput. The macro body returns a TokenStream Value
// (constructed via push_ident/push_punct/push_group/push_type — the
// structured builder API). The TokenStream is rendered to source
// text via Render() and re-parsed as Kova source; the resulting
// top-level items are returned for insertion into the program.
//
// Returns (nil, "") if the macro is not registered (caller should fall
// through to the next handler).
// Returns (nil, "error") if the macro exists but invocation failed.
// Returns (items, "") on success.
func InvokeUserDerive(r *UserMacroRegistry, pt *ProcMacroTable, name string, input DeriveInput, bag *diagnostics.Bag) ([]ast.Item, string) {
        if r == nil {
                return nil, ""
        }
        md := r.LookupDerive(name)
        if md == nil {
                return nil, ""
        }
        interp := newProcInterp(bag)
        interp.table = pt
        env := make(map[string]Value)
        env["input"] = makeDeriveInputValue(input)
        result, err := interp.execBlock(md.Decl.Body, env)
        if err != "" {
                return nil, fmt.Sprintf("derive macro %s: %s", name, err)
        }
        // The macro must return a TokenStream Value (built via the
        // structured builder API, NOT a string).
        if result.Kind != ValueTokenStream {
                return nil, fmt.Sprintf("derive macro %s: must return a TokenStream (built via push_ident/push_punct/push_group/push_type), got %s", name, valueKindName(result.Kind))
        }
        renderedSrc := result.TS.Render()
        if strings.TrimSpace(renderedSrc) == "" {
                return nil, ""
        }
        items, perr := parseGeneratedSource(renderedSrc, name, "derive", bag)
        if perr != "" {
                return nil, perr
        }
        return items, ""
}

// InvokeUserAttrMacro runs the user-defined attribute macro named `name`.
// Attribute macros REPLACE the annotated declaration with the returned
// items. The two parameters are bound positionally as `args` (the raw
// attribute argument text) and `input` (the annotated declaration's
// source text wrapped in a TokenStream).
//
// Returns (nil, "") if the macro is not registered.
func InvokeUserAttrMacro(r *UserMacroRegistry, pt *ProcMacroTable, name string, attrArgs string, inputSrc string, bag *diagnostics.Bag) ([]ast.Item, string) {
        if r == nil {
                return nil, ""
        }
        md := r.LookupAttr(name)
        if md == nil {
                return nil, ""
        }
        interp := newProcInterp(bag)
        interp.table = pt
        env := make(map[string]Value)
        if len(md.Decl.Params) >= 1 {
                env[md.Decl.Params[0].Name] = Value{Kind: ValueString, Str: attrArgs}
        }
        if len(md.Decl.Params) >= 2 {
                // Pass the input source as a TokenStream Value so the
                // macro can either pass it through or transform it.
                env[md.Decl.Params[1].Name] = Value{Kind: ValueTokenStream, TS: TokenStreamFromString(inputSrc)}
        }
        result, err := interp.execBlock(md.Decl.Body, env)
        if err != "" {
                return nil, fmt.Sprintf("attr macro %s: %s", name, err)
        }
        if result.Kind != ValueTokenStream {
                return nil, fmt.Sprintf("attr macro %s: must return a TokenStream, got %s", name, valueKindName(result.Kind))
        }
        renderedSrc := result.TS.Render()
        if strings.TrimSpace(renderedSrc) == "" {
                return nil, ""
        }
        items, perr := parseGeneratedSource(renderedSrc, name, "attr", bag)
        if perr != "" {
                return nil, perr
        }
        return items, ""
}

// InvokeUserFuncMacro runs a user-defined function-like proc macro.
// The macro returns a TokenStream Value. We render it to source text,
// wrap it in "fn __macro_result_fn() { return <gen>; }" so the parser
// accepts it as a top-level item, parse the file, and extract the
// return expression.
//
// Returns (nil, "") if the macro is not registered.
func InvokeUserFuncMacro(r *UserMacroRegistry, pt *ProcMacroTable, name string, argsSrc string, bag *diagnostics.Bag) (ast.Expr, string) {
        if r == nil {
                return nil, ""
        }
        md := r.LookupFunc(name)
        if md == nil {
                return nil, ""
        }
        interp := newProcInterp(bag)
        interp.table = pt
        env := make(map[string]Value)
        if len(md.Decl.Params) > 0 {
                paramName := md.Decl.Params[0].Name
                env[paramName] = Value{Kind: ValueString, Str: argsSrc}
        }
        result, err := interp.execBlock(md.Decl.Body, env)
        if err != "" {
                return nil, fmt.Sprintf("func macro %s: %s", name, err)
        }
        if result.Kind != ValueTokenStream {
                return nil, fmt.Sprintf("func macro %s: must return a TokenStream, got %s", name, valueKindName(result.Kind))
        }
        renderedSrc := result.TS.Render()
        if strings.TrimSpace(renderedSrc) == "" {
                return &ast.UnitLit{}, ""
        }
        wrappedSrc := "fn __macro_result_fn() { return " + renderedSrc + "; }"
        sf := source.New("<func_macro:"+name+">", wrappedSrc)
        subBag := diagnostics.NewBag()
        p := parser.New(sf, subBag)
        f := p.ParseFile()
        if subBag.HasErrors() {
                for _, d := range subBag.Errors() {
                        bag.Error(diagnostics.EMeta009, diagnostics.Span{}, "func macro %s generated invalid expression: %s", name, d.Message)
                }
                return nil, fmt.Sprintf("func macro %s generated invalid expression", name)
        }
        for _, item := range f.Items {
                if fn, ok := item.(*ast.FnDecl); ok && fn.Body != nil {
                        for _, s := range fn.Body.Stmts {
                                if ret, ok := s.(*ast.ReturnStmt); ok && ret.Value != nil {
                                        return ret.Value, ""
                                }
                        }
                }
        }
        return nil, fmt.Sprintf("func macro %s: generated source has no extractable expression", name)
}