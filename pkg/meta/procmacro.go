// Package meta - procedural macros (@proc_macro).
//
// A @proc_macro function is a compile-time-callable function. When
// invoked via `name!(args)`, the function body is interpreted by a
// small AST-walking interpreter (defined in procinterp.go) and the
// resulting value is substituted at the call site as a literal.
//
// The interpreter supports a strict subset of Kova: int/string/bool
// literals, arithmetic (+,-,*,/), string concatenation via +, simple
// if/else, return statements, calls to other @proc_macro functions,
// and block expressions. The return type must be a primitive literal
// type (i32, &str, bool, etc.).
//
// Example:
//
//   @proc_macro
//   fn double_str(s: &str) -> &str {
//       return s + s;
//   }
//
//   fn main() {
//       let s = double_str!("hi");  // expands to "hihi"
//       println(s);
//   }
package meta

import (
        "fmt"

        "github.com/kova/kova-compiler/pkg/ast"
        "github.com/kova/kova-compiler/pkg/diagnostics"
)

// ProcMacroDef is a compile-time-callable function. It holds the AST
// declaration so the interpreter can walk the body.
type ProcMacroDef struct {
        Name string
        Decl *ast.FnDecl
}

// ProcMacroTable is the registry of all @proc_macro functions in the
// program, keyed by function name.
type ProcMacroTable struct{ macros map[string]*ProcMacroDef }

// NewProcMacroTable constructs an empty table.
func NewProcMacroTable() *ProcMacroTable {
        return &ProcMacroTable{macros: make(map[string]*ProcMacroDef)}
}

// Register adds a proc_macro definition to the table.
func (t *ProcMacroTable) Register(md *ProcMacroDef) { t.macros[md.Name] = md }

// Lookup finds a proc_macro by name. Returns nil if not found.
func (t *ProcMacroTable) Lookup(name string) *ProcMacroDef { return t.macros[name] }

// CollectProcMacros scans all files for @proc_macro fn declarations and
// registers them in the given table. This runs after parsing (so the
// AST is available) but before semantic analysis (so the macros are
// available for call-site expansion).
func CollectProcMacros(files []*ast.File, t *ProcMacroTable) {
        for _, f := range files {
                for _, item := range f.Items {
                        fn, ok := item.(*ast.FnDecl)
                        if !ok {
                                continue
                        }
                        for _, attr := range fn.Attrs {
                                if attr.Name == AttrProcMacro {
                                        t.Register(&ProcMacroDef{Name: fn.Name, Decl: fn})
                                        break
                                }
                        }
                }
        }
}

// ExpandProcMacro attempts to expand a proc_macro invocation. If `name`
// matches a registered proc_macro, the function body is interpreted at
// compile time using the given args (which must be literals). The
// return value is converted back to an AST literal expression and
// returned. If `name` is not a proc_macro, returns (nil, "") so the
// caller can fall through to declarative-macro handling.
//
// On error, returns (nil, "error message").
func ExpandProcMacro(t *ProcMacroTable, name string, args []ast.Expr, bag *diagnostics.Bag) (ast.Expr, string) {
        if t == nil {
                return nil, ""
        }
        md := t.Lookup(name)
        if md == nil {
                return nil, ""
        }
        // Evaluate args to interpreter values.
        interp := newProcInterp(bag)
        interp.table = t // enable nested proc_macro calls
        argVals := make([]Value, len(args))
        for i, a := range args {
                v, err := interp.evalExpr(a, nil)
                if err != "" {
                        return nil, fmt.Sprintf("proc_macro %s: argument %d: %s", name, i, err)
                }
                argVals[i] = v
        }
        // Bind args to parameter names.
        env := make(map[string]Value)
        for i, p := range md.Decl.Params {
                if p.IsSelf || p.IsRefSelf {
                        continue
                }
                if i < len(argVals) {
                        env[p.Name] = argVals[i]
                }
        }
        // Interpret the body.
        result, err := interp.execBlock(md.Decl.Body, env)
        if err != "" {
                return nil, fmt.Sprintf("proc_macro %s: %s", name, err)
        }
        // Convert the result back to an AST literal.
        expr := valueToExpr(result)
        if expr == nil {
                return nil, fmt.Sprintf("proc_macro %s: result type %v is not convertible to a literal", name, result.Kind)
        }
        return expr, ""
}

// valueToExpr converts an interpreter Value to an AST literal expression
// suitable for substitution at the call site. Returns nil if the value
// type cannot be represented as a literal.
func valueToExpr(v Value) ast.Expr {
        switch v.Kind {
        case ValueInt:
                return &ast.IntLit{Value: v.Int}
        case ValueString:
                return &ast.StringLit{Value: v.Str}
        case ValueBool:
                return &ast.BoolLit{Value: v.Bool}
        }
        return nil
}

// silence unused warning
var _ = diagnostics.Position{}