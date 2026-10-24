// Package meta - derive code generation.
//
// This file implements @derive(Trait) code generation. When a struct is
// annotated with @derive(Debug), @derive(Clone), or @derive(PartialEq),
// the compiler injects synthetic AST `impl` blocks into the module's
// item list so the rest of the pipeline treats the derived methods as
// ordinary user-written methods.
//
// Supported derives:
//   - Debug    generates fn debug(self) -> String that produces a
//              "StructName { field: value, ... }" formatted string.
//   - Clone    generates fn clone(self) -> Self that returns a new
//              instance with each field cloned.
//   - PartialEq generates fn eq(self, other: Self) -> bool that compares
//              the two instances field-by-field with ==.
package meta

import (
        "fmt"
        "strings"

        "github.com/kova/kova-compiler/pkg/ast"
        "github.com/kova/kova-compiler/pkg/diagnostics"
)

// ExpandDerives scans all top-level items in the given files and, for
// every struct annotated with @derive(Trait), generates a synthetic
// impl block implementing the derived trait method. The synthetic impls
// are appended to the SAME file's Items list (so they live in the same
// module as the struct) before semantic analysis runs.
//
// This is the legacy entry point with no user-defined derive support.
// Use ExpandDerivesWithUser for full dispatch including user macros.
//
// Returns the number of impls generated (for diagnostics purposes).
func ExpandDerives(files []*ast.File, bag *diagnostics.Bag) int {
        return ExpandDerivesWithUser(files, nil, nil, nil, bag)
}

// ExpandDerivesWithUser is the main entry point for @derive(Trait)
// expansion. For each annotated struct, it checks (in order):
//
//  1. The UserMacroRegistry — if a user-defined derive macro with the
//     matching name is registered, it is invoked and its TokenStream
//     output is parsed and inserted.
//  2. The built-in derive set (Debug, Clone, PartialEq) — if the name
//     matches one of these, the corresponding hardcoded generator is
//     used.
//  3. Otherwise, an error is reported: "unknown derive target".
//
// This dispatch order ensures that user-defined derives can ADD to the
// macro set without modifying the compiler, and that built-in derives
// remain available as defaults.
//
// modulePaths[i] is the source module path of files[i] (or "" for the
// crate root). When a user-defined derive macro is looked up, the
// caller's module path is compared against the macro's defining module
// to enforce visibility: a macro must be `pub` to be used outside its
// defining module.
func ExpandDerivesWithUser(files []*ast.File, modulePaths []string, ur *UserMacroRegistry, pt *ProcMacroTable, bag *diagnostics.Bag) int {
        count := 0
        for i, f := range files {
                callerModule := ""
                if modulePaths != nil && i < len(modulePaths) {
                        callerModule = modulePaths[i]
                }
                var additions []ast.Item
                for _, item := range f.Items {
                        sd, ok := item.(*ast.StructDecl)
                        if !ok {
                                // Also handle enums
                                ed, isEnum := item.(*ast.EnumDecl)
                                if !isEnum {
                                        continue
                                }
                                for _, attr := range ed.Attrs {
                                        if attr.Name != AttrDerive {
                                                continue
                                        }
                                        for _, arg := range attr.PosArgs {
                                                traitName := simpleDeriveName(arg)
                                                if traitName == "" {
                                                        bag.Error(diagnostics.EMeta013, attr.Span,
                                                                "unknown derive target (no user-defined or built-in derive matches)")
                                                        continue
                                                }
                                                // For now, only user-defined derives are
                                                // supported on enums (built-ins are struct-only).
                                                if ur != nil && ur.LookupDerive(traitName) != nil {
                                                        if !checkMacroVisible(ur.LookupDerive(traitName).Module, ur.LookupDerive(traitName).IsPub, callerModule) {
                                                                bag.Error(diagnostics.EMeta007, attr.Span,
                                                                        "derive macro '%s' is not exported from module '%s' (declared without pub)",
                                                                        traitName, ur.LookupDerive(traitName).Module)
                                                                continue
                                                        }
                                                        di := BuildDeriveInputFromEnum(ed)
                                                        items, errMsg := InvokeUserDerive(ur, pt, traitName, di, bag)
                                                        if errMsg != "" {
                                                                bag.Error(diagnostics.EMeta001, attr.Span, "%s", errMsg)
                                                                continue
                                                        }
                                                        additions = append(additions, items...)
                                                        count += len(items)
                                                } else {
                                                        bag.Error(diagnostics.EMeta010, attr.Span, "no derive implementation found for %s on enum", traitName)
                                                }
                                        }
                                }
                                continue
                        }
                        for _, attr := range sd.Attrs {
                                if attr.Name != AttrDerive {
                                        continue
                                }
                                // @derive(Trait1, Trait2, ...) — positional args
                                // each arg is an Ident like "Debug".
                                for _, arg := range attr.PosArgs {
                                        traitName := simpleDeriveName(arg)
                                        if traitName == "" {
                                                bag.Error(diagnostics.EMeta012, attr.Span,
                                                        "unknown derive target (expected an identifier)")
                                                continue
                                        }
                                        // 1. Try user-defined derive first.
                                        if ur != nil {
                                                if md := ur.LookupDerive(traitName); md != nil {
                                                        if !checkMacroVisible(md.Module, md.IsPub, callerModule) {
                                                                bag.Error(diagnostics.EMeta007, attr.Span,
                                                                        "derive macro '%s' is not exported from module '%s' (declared without pub)",
                                                                        traitName, md.Module)
                                                                continue
                                                        }
                                                        di := BuildDeriveInputFromStruct(sd)
                                                        items, errMsg := InvokeUserDerive(ur, pt, traitName, di, bag)
                                                        if errMsg != "" {
                                                                bag.Error(diagnostics.EMeta001, attr.Span, "%s", errMsg)
                                                                continue
                                                        }
                                                        additions = append(additions, items...)
                                                        count += len(items)
                                                        continue
                                                }
                                        }
                                        // 2. Try built-in derive.
                                        if isBuiltinDerive(traitName) {
                                                impl := generateDeriveImpl(sd, traitName, bag)
                                                if impl != nil {
                                                        additions = append(additions, impl)
                                                        count++
                                                }
                                                continue
                                        }
                                        // 3. Unknown derive.
                                        bag.Error(diagnostics.EMeta011, attr.Span,
                                                "unknown derive target '%s' (no user-defined or built-in derive matches)",
                                                traitName)
                                }
                        }
                }
                // Append derived impls after user-written items in the same file.
                f.Items = append(f.Items, additions...)
        }
        return count
}

// checkMacroVisible returns true if a macro defined in `macroModule`
// with `isPub=false` can be accessed from `callerModule`. The rule is:
//   - If the caller is in the same module as the macro definition,
//     it's always accessible (private to the module works).
//   - If the caller is in a different module, the macro must be `pub`.
//
// The "same module" check uses prefix matching: a macro defined in
// module "network::tcp" is accessible from "network::tcp" itself and
// from its submodules "network::tcp::server". (This is a slight
// relaxation of strict Rust-style privacy but is sufficient for v1.)
func checkMacroVisible(macroModule string, isPub bool, callerModule string) bool {
        if isPub {
                return true
        }
        // Same module?
        if macroModule == callerModule {
                return true
        }
        // Caller is a submodule of the macro's defining module?
        if macroModule != "" && strings.HasPrefix(callerModule, macroModule+"::") {
                return true
        }
        // Macro is in the root (""), so accessible to everyone by default.
        // This matches the existing behavior where root-module items are
        // globally visible without `pub`.
        if macroModule == "" {
                return true
        }
        return false
}

// simpleDeriveName extracts the trait name from a @derive positional arg.
// Unlike the legacy deriveTraitName, this returns ANY identifier — not
// just the built-in set — so user-defined derives can be dispatched.
// Returns "" if the arg is not a single-segment identifier.
func simpleDeriveName(arg ast.Expr) string {
        id, ok := arg.(*ast.Ident)
        if !ok || len(id.Path) != 1 {
                return ""
        }
        return id.Path[0]
}

// isBuiltinDerive returns true if name is one of the built-in derives
// (Debug, Clone, PartialEq) that the compiler implements directly.
func isBuiltinDerive(name string) bool {
        switch name {
        case "Debug", "Clone", "PartialEq":
                return true
        }
        return false
}

// IsBuiltinDerive reports whether name is one of the compiler-provided trait
// names a `@derive(...)` attribute targets (Debug, Clone, PartialEq). The
// compiler synthesises the `impl <Name> for <Struct>` block itself, so those
// traits are never declared with a `trait` block in the program: semantic
// analysis must not treat an impl of one of them as an impl of an undeclared
// trait. Exported for pkg/sema, which validates impl trait references (see
// resolver.linkImplTraits).
func IsBuiltinDerive(name string) bool {
        switch name {
        case "Debug", "Clone", "PartialEq":
                return true
        }
        return false
}

// deriveTraitName extracts the trait name from a @derive positional arg.
// The arg is an *ast.Ident whose Path[0] is the trait name. Returns ""
// if the arg is not a recognized built-in derive target.
//
// Deprecated: use simpleDeriveName + isBuiltinDerive for new code.
func deriveTraitName(arg ast.Expr) string {
        name := simpleDeriveName(arg)
        if isBuiltinDerive(name) {
                return name
        }
        return ""
}

// generateDeriveImpl builds a synthetic *ast.ImplDecl that implements
// the given trait for the given struct. The impl's body is constructed
// programmatically (not parsed from source) but uses standard AST nodes
// so the rest of the pipeline can type-check and lower it normally.
func generateDeriveImpl(sd *ast.StructDecl, traitName string, bag *diagnostics.Bag) *ast.ImplDecl {
        span := sd.S
        // The impl's type target is the struct itself (as a NamedType).
        targetType := &ast.NamedType{
                Base:  ast.Base{S: span},
                Path:  []string{sd.Name},
                Args:  nil,
        }
        // The trait being implemented (also a NamedType).
        traitType := &ast.NamedType{
                Base: ast.Base{S: span},
                Path: []string{traitName},
        }
        impl := &ast.ImplDecl{
                Base:       ast.Base{S: span},
                Trait:      traitType,
                Type:       targetType,
                Methods:    []*ast.FnDecl{},
        }
        switch traitName {
        case "Debug":
                impl.Methods = append(impl.Methods, genDebugMethod(sd))
        case "Clone":
                impl.Methods = append(impl.Methods, genCloneMethod(sd))
        case "PartialEq":
                impl.Methods = append(impl.Methods, genPartialEqMethod(sd))
        default:
                bag.Error(diagnostics.EMeta008, span, "derive: trait %s not supported", traitName)
                return nil
        }
        return impl
}

// genDebugMethod generates:
//   fn debug(self) -> String {
//       return f"StructName { field1: {self.field1}, field2: {self.field2} }";
//   }
func genDebugMethod(sd *ast.StructDecl) *ast.FnDecl {
        span := sd.S
        // Build the interpolated string: f"Name { field: {self.field}, ... }"
        var parts []ast.InterpPart
        parts = append(parts, ast.InterpPart{Span: span, Text: sd.Name + " { "})
        for i, f := range sd.Fields {
                if i > 0 {
                        parts = append(parts, ast.InterpPart{Span: span, Text: ", "})
                }
                parts = append(parts, ast.InterpPart{Span: span, Text: f.Name + ": "})
                // The embedded expression is self.field
                selfIdent := &ast.Ident{Base: ast.Base{S: span}, Path: []string{"self"}}
                fieldExpr := &ast.FieldExpr{Base: ast.Base{S: span}, Recv: selfIdent, Field: f.Name}
                parts = append(parts, ast.InterpPart{Span: span, IsExpr: true, Expr: fieldExpr})
        }
        parts = append(parts, ast.InterpPart{Span: span, Text: " }"})
        interpStr := &ast.InterpString{Base: ast.Base{S: span}, Parts: parts}
        // Body: { return f"..."; }
        retStmt := &ast.ReturnStmt{Base: ast.Base{S: span}, Value: interpStr}
        body := &ast.Block{Base: ast.Base{S: span}, Stmts: []ast.Stmt{retStmt}}
        return &ast.FnDecl{
                Base:       ast.Base{S: span},
                Name:       "debug",
                Params:     []ast.Param{{Span: span, Name: "self", IsSelf: true}},
                RetType:    &ast.PrimitiveType{Base: ast.Base{S: span}, Name: "String"},
                Body:       body,
        }
}

// genCloneMethod generates:
//   fn clone(self) -> Self {
//       return Self { field1: self.field1, field2: self.field2, ... };
//   }
func genCloneMethod(sd *ast.StructDecl) *ast.FnDecl {
        span := sd.S
        var fields []ast.StructLitField
        for _, f := range sd.Fields {
                selfIdent := &ast.Ident{Base: ast.Base{S: span}, Path: []string{"self"}}
                fieldExpr := &ast.FieldExpr{Base: ast.Base{S: span}, Recv: selfIdent, Field: f.Name}
                fields = append(fields, ast.StructLitField{Span: span, Name: f.Name, Value: fieldExpr})
        }
        structLit := &ast.StructLit{Base: ast.Base{S: span}, Path: []string{sd.Name}, Fields: fields}
        retStmt := &ast.ReturnStmt{Base: ast.Base{S: span}, Value: structLit}
        body := &ast.Block{Base: ast.Base{S: span}, Stmts: []ast.Stmt{retStmt}}
        return &ast.FnDecl{
                Base:    ast.Base{S: span},
                Name:    "clone",
                Params:  []ast.Param{{Span: span, Name: "self", IsSelf: true}},
                RetType: &ast.SelfType{Base: ast.Base{S: span}},
                Body:    body,
        }
}

// genPartialEqMethod generates:
//   fn eq(self, other: Self) -> bool {
//       return self.field1 == other.field1 && self.field2 == other.field2 && ...;
//   }
func genPartialEqMethod(sd *ast.StructDecl) *ast.FnDecl {
        span := sd.S
        if len(sd.Fields) == 0 {
                // Empty struct: always equal.
                retStmt := &ast.ReturnStmt{Base: ast.Base{S: span},
                        Value: &ast.BoolLit{Base: ast.Base{S: span}, Value: true}}
                body := &ast.Block{Base: ast.Base{S: span}, Stmts: []ast.Stmt{retStmt}}
                return &ast.FnDecl{
                        Base:    ast.Base{S: span},
                        Name:    "eq",
                        Params: []ast.Param{
                                {Span: span, Name: "self", IsSelf: true},
                                {Span: span, Name: "other", Type: &ast.SelfType{Base: ast.Base{S: span}}},
                        },
                        RetType: &ast.PrimitiveType{Base: ast.Base{S: span}, Name: "bool"},
                        Body:    body,
                }
        }
        // Build the chained && expression: f1==o.f1 && f2==o.f2 && ...
        var chain ast.Expr
        for i, f := range sd.Fields {
                selfIdent := &ast.Ident{Base: ast.Base{S: span}, Path: []string{"self"}}
                otherIdent := &ast.Ident{Base: ast.Base{S: span}, Path: []string{"other"}}
                lhs := &ast.FieldExpr{Base: ast.Base{S: span}, Recv: selfIdent, Field: f.Name}
                rhs := &ast.FieldExpr{Base: ast.Base{S: span}, Recv: otherIdent, Field: f.Name}
                eq := &ast.BinaryExpr{Base: ast.Base{S: span}, Op: "==", L: lhs, R: rhs}
                if i == 0 {
                        chain = eq
                } else {
                        chain = &ast.BinaryExpr{Base: ast.Base{S: span}, Op: "&&", L: chain, R: eq}
                }
        }
        retStmt := &ast.ReturnStmt{Base: ast.Base{S: span}, Value: chain}
        body := &ast.Block{Base: ast.Base{S: span}, Stmts: []ast.Stmt{retStmt}}
        return &ast.FnDecl{
                Base: ast.Base{S: span},
                Name: "eq",
                Params: []ast.Param{
                        {Span: span, Name: "self", IsSelf: true},
                        {Span: span, Name: "other", Type: &ast.SelfType{Base: ast.Base{S: span}}},
                },
                RetType: &ast.PrimitiveType{Base: ast.Base{S: span}, Name: "bool"},
                Body:    body,
        }
}

// String renders a derive summary for diagnostics/debugging.
func DeriveSummary(sd *ast.StructDecl) string {
        var traits []string
        for _, attr := range sd.Attrs {
                if attr.Name != AttrDerive {
                        continue
                }
                for _, arg := range attr.PosArgs {
                        if name := deriveTraitName(arg); name != "" {
                                traits = append(traits, name)
                        }
                }
        }
        if len(traits) == 0 {
                return ""
        }
        return fmt.Sprintf("%s derives %s", sd.Name, strings.Join(traits, ", "))
}

// silence unused warning
var _ = diagnostics.Position{}