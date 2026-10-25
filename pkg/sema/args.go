// Package sema - argument binding for named arguments and defaults.
//
// This file implements the binding of call-site arguments (positional
// and named) to the callee's parameter list, including:
//
//   - Positional-before-named ordering enforcement.
//   - Duplicate-argument detection.
//   - Unknown-named-argument detection.
//   - Missing-required-argument detection.
//   - Default-value filling for omitted optional parameters.
//   - Default-expression evaluation in the callee's scope (so defaults
//     can refer to earlier parameters).
//
// The result is a canonical positional argument list in declaration
// order, suitable for type checking and code generation. The backend
// (LLVM emitter) iterates over the canonical list and emits each
// argument value in order; it does not need to know about named
// arguments or defaults.
//
// Evaluation order (documented):
//
//   1. Evaluate explicitly supplied argument expressions in source order.
//   2. Bind their results to parameters (positional first, then named).
//   3. Evaluate omitted default expressions in parameter declaration order.
//
// This matches the user's intuition that arguments are evaluated
// left-to-right as written, and that defaults fill in the gaps
// afterwards in the order the parameters were declared.
package sema

import (
        "fmt"

        "github.com/kova/kova-compiler/pkg/ast"
        "github.com/kova/kova-compiler/pkg/diagnostics"
)

// bindCallArgs binds the call-site arguments (RawArgs) to the callee's
// parameter list (params, with self/refs filtered out by the caller).
// It produces a canonical positional argument list in declaration
// order, with default expressions filled in for omitted optional
// parameters.
//
// The returned slice has exactly len(params) entries (or fewer if
// the callee is variadic — Kova has no varargs, so this case is
// treated as an error). Each entry is either:
//   - The checked expression supplied by the caller (positional or named).
//   - A checked default expression (if the parameter was omitted and
//     has a default). For defaults that reference earlier parameters,
//     the parameter names are substituted with the actual argument
//     expressions supplied at the call site, so the codegen sees a
//     closed-form expression it can evaluate.
//   - nil if the parameter was omitted and has no default (the caller
//     reports a missing-required-argument error).
//
// Diagnostics for ordering, duplicates, unknown names, and missing
// required args are reported through the bag.
//
// Evaluation order (documented):
//   1. Evaluate explicitly supplied argument expressions in source order.
//   2. Bind their results to parameters (positional first, then named).
//   3. For omitted defaults, substitute earlier param references with
//      their bound argument expressions, then check the substituted
//      default in the call-site scope. The substituted expression is
//      then evaluated by the codegen like any other argument.
//
// This matches the user's intuition that arguments are evaluated
// left-to-right as written, and that defaults fill in the gaps
// afterwards in the order the parameters were declared.
func (c *checker) bindCallArgs(rawArgs []ast.CallArg, params []ast.Param, callSpan diagnostics.Span, calleeName string) []Expr {
        return c.bindCallArgsAt(rawArgs, params, nil, callSpan, calleeName)
}

// callArgList returns the checked argument list for a call to a user-declared
// function or method, choosing between the call-site binder (which honours
// names, reports a missing required argument and fills omitted defaults) and
// the legacy positional checker.
//
// The choice is *not* "did the source write an argument". A call written with
// no arguments at all still has to be bound, because binding is what reports
// E-CALL-094 for a parameter that has no default and what substitutes a default
// for one that has. Dispatching on `len(rawArgs) > 0` sent a zero-argument call
// down the positional path, which performs neither check:
//
//        fn f(a: i32, b: i32) -> i32 { return a * 100 + b }
//        f()                  // type-checked, then called through two garbage slots
//
//        fn g(x: i32 = 7) -> i32 { return x }
//        g()                  // type-checked, printed 1 instead of 7
//
// checkArgs remains the path for a call whose argument list was *synthesized*
// rather than parsed -- `rawArgs` empty while `args` is populated, which is the
// RawArgs/Args contract documented on ast.CallExpr and the shape substExpr
// produces when it rewrites a default expression that itself contains a call.
//
// paramTypes may be nil; see bindCallArgsAt.
func (c *checker) callArgList(rawArgs []ast.CallArg, args []ast.Expr, params []ast.Param, paramTypes []*Type, decl *ast.FnDecl, callSpan diagnostics.Span, calleeName string) []Expr {
        if len(rawArgs) > 0 || len(args) == 0 {
                return c.bindCallArgsAt(rawArgs, params, paramTypes, callSpan, calleeName)
        }
        return c.checkArgs(args, decl)
}

// bindCallArgsAt is bindCallArgs with the parameters' *resolved* types supplied
// by the caller. When a generic function has just been instantiated, those types
// are the instantiated ones; resolving the parameter type expressions again here
// would substitute the generic parameter from whatever type environment happens
// to be current, i.e. from the *caller's* one. Inside another generic function
// that is a different type: `fn id[T](x: T) -> T` called as `id[Box[T]](...)`
// from `fn wrap[T](x: T)` was checked against the caller's `T` (i32) instead of
// `Box[i32]`, and a correct program was rejected with
// `argument 1 has type Box, but the parameter has type i32`.
//
// paramTypes may be nil or shorter than params, in which case the declared type
// expression is resolved exactly as before.
func (c *checker) bindCallArgsAt(rawArgs []ast.CallArg, params []ast.Param, paramTypes []*Type, callSpan diagnostics.Span, calleeName string) []Expr {
        // 1. Validate ordering: positional args must precede named args.
        seenNamed := false
        for _, a := range rawArgs {
                if a.Name != "" {
                        seenNamed = true
                        continue
                }
                if seenNamed {
                        c.bag.Error(diagnostics.ECall099, a.Span, "positional argument follows named argument in call to %s", calleeName)
                }
        }
        // 2. Detect an argument supplied more than once: the same parameter
        // named twice, or a keyword naming a parameter that a positional
        // argument has already filled. Positional arguments occupy the first
        // `positionalCount` parameter slots (see step 3), so a keyword aimed at
        // one of those slots is a second binding of the same parameter.
        //
        // Only the named-vs-named shape used to be reported: the keyword in
        // `f(1, a: 5)` was then dropped by the `if bound[idx]` guard in step 3,
        // so the call type-checked and silently used the positional value.
        paramIdx := make(map[string]int)
        for i, p := range params {
                if p.Name != "" {
                        paramIdx[p.Name] = i
                }
        }
        positionalCount := 0
        for _, a := range rawArgs {
                if a.Name == "" {
                        positionalCount++
                }
        }
        seen := make(map[string]bool)
        for _, a := range rawArgs {
                if a.Name == "" {
                        continue
                }
                idx, known := paramIdx[a.Name]
                if seen[a.Name] || (known && idx < positionalCount) {
                        c.bag.Error(diagnostics.ECall069, a.Span, "argument `%s` was provided more than once in call to %s", a.Name, calleeName)
                }
                seen[a.Name] = true
        }
        // 3. Bind.
        // Allocate the canonical result slice (one per param).
        // We keep both the checked HIR expr and the original AST expr
        // for each parameter — the AST expr is used to substitute
        // references in later default expressions.
        result := make([]Expr, len(params))
        rawResult := make([]ast.Expr, len(params))
        bound := make([]bool, len(params))
        // paramTypeAt returns the type an argument for parameter i must be
        // usable at: the pre-resolved instantiated type when the caller supplied
        // one, otherwise the declared type expression resolved speculatively
        // (errors from an unbound generic parameter are discarded, and the
        // argument is then left unchecked, as before).
        paramTypeAt := func(i int) *Type {
                if i < len(paramTypes) && paramTypes[i] != nil {
                        return paramTypes[i]
                }
                if i >= len(params) || params[i].Type == nil {
                        return nil
                }
                snap := len(c.bag.All())
                pt := c.resolveType(params[i].Type)
                if len(c.bag.All()) != snap {
                        c.bag.DiscardAfter(snap)
                        return nil
                }
                return pt
        }
        // Positional binding: walk args in order, assign to the i-th
        // unbound param.
        posIdx := 0
        for _, a := range rawArgs {
                if a.Name != "" {
                        continue
                }
                if posIdx >= len(params) {
                        c.bag.Error(diagnostics.ECall104, a.Span, "too many arguments to %s (expected %d, got more)", calleeName, len(params))
                        break
                }
                // Resolve the parameter's declared type *before* lowering the
                // argument: the argument has to be usable at that type, so the
                // expectation must be installed while the argument is checked
                // (a match in argument position unifies its arms at it), not
                // only afterwards. The speculative resolve discards errors
                // emitted for unbound generic type params (the same approach
                // used in checkArgs).
                pt := paramTypeAt(posIdx)
                // Contextual closure-parameter inference: if the argument is a
                // closure expression (or move-wrapped closure) and the parameter
                // has a callable (TypeFn / TypeClosure) type, propagate the
                // expected parameter types. This lets unannotated closure params
                // inherit types from the call site (e.g. apply(21, |x| x * 2)
                // infers x: i32 from `op: fn(i32) -> i32`).
                checked := c.checkExprAs(a.Expr, pt, callableParams(pt))
                // Apply tryCoerce based on the param's declared type. This is
                // required for coercions like TypeClosure/TypeFn -> dyn Fn trait
                // object, or TypeClosure -> TypeFn, to take effect when the call
                // goes through bindCallArgs (i.e. when RawArgs is populated —
                // the common case for direct calls).
                if pt != nil {
                        checked = c.tryCoerce(checked, pt)
                }
                // A value the coercion could not make usable at the parameter type
                // is a type error; report it here rather than passing it on to the
                // backend, which stored it in the wrong LLVM type (`f("hi")` for an
                // i64 parameter printed the string's pointer bits).
                c.checkArgValue(calleeName, checked, pt, posIdx+1)
                result[posIdx] = checked
                rawResult[posIdx] = a.Expr
                bound[posIdx] = true
                posIdx++
        }
        // Named binding.
        for _, a := range rawArgs {
                if a.Name == "" {
                        continue
                }
                idx, ok := paramIdx[a.Name]
                if !ok {
                        c.bag.Error(diagnostics.ECall117, a.Span, "unknown named argument `%s` in call to %s", a.Name, calleeName)
                        continue
                }
                if bound[idx] {
                        // Already bound by a positional arg or duplicate named.
                        // (Duplicate was reported above; just skip.)
                        continue
                }
                // Same as the positional case: resolve the parameter's
                // declared type before lowering the argument, so the argument
                // is checked against the type it has to be usable at.
                pt := paramTypeAt(idx)
                checked := c.checkExprAs(a.Expr, pt, callableParams(pt))
                // Apply tryCoerce for named args too (same logic as positional).
                if pt != nil {
                        checked = c.tryCoerce(checked, pt)
                        c.checkArgValue(calleeName, checked, pt, idx+1)
                }
                result[idx] = checked
                rawResult[idx] = a.Expr
                bound[idx] = true
        }
        // 4. Fill defaults for unbound params.
        // For each omitted parameter with a default, substitute references
        // to earlier parameters in the default expression with the actual
        // argument expressions supplied at the call site. This lets the
        // codegen evaluate the default as a closed-form expression
        // (e.g. `base * 2` with base bound to `10` becomes `10 * 2`).
        for i, p := range params {
                if bound[i] {
                        continue
                }
                if p.Default == nil {
                        c.bag.Error(diagnostics.ECall094, callSpan, "missing required argument `%s` in call to %s", p.Name, calleeName)
                        continue
                }
                // Build a substitution map: param name -> bound AST expr.
                subst := make(map[string]ast.Expr)
                for j := 0; j < i; j++ {
                        if bound[j] && params[j].Name != "" {
                                subst[params[j].Name] = rawResult[j]
                        }
                }
                // Substitute references in the default expression.
                substituted := substExpr(p.Default, subst)
                checkedDefault := c.checkExpr(substituted)
                if checkedDefault == nil {
                        continue
                }
                result[i] = checkedDefault
                bound[i] = true
        }
        return result
}

// substExpr walks an AST expression and replaces identifier references
// to names in `subst` with the corresponding expression. Used to
// substitute earlier-parameter references in default expressions
// with the actual argument expressions supplied at the call site.
//
// For example, if the default is `base * 2` and `base` is bound to
// the literal `10`, substExpr returns `10 * 2`.
func substExpr(e ast.Expr, subst map[string]ast.Expr) ast.Expr {
        if e == nil {
                return nil
        }
        switch v := e.(type) {
        case *ast.Ident:
                if len(v.Path) == 1 {
                        if val, ok := subst[v.Path[0]]; ok {
                                return val
                        }
                }
                return v
        case *ast.BinaryExpr:
                return &ast.BinaryExpr{Base: v.Base, Op: v.Op,
                        L: substExpr(v.L, subst),
                        R: substExpr(v.R, subst)}
        case *ast.UnaryExpr:
                return &ast.UnaryExpr{Base: v.Base, Op: v.Op, X: substExpr(v.X, subst)}
        case *ast.CallExpr:
                newArgs := make([]ast.Expr, len(v.Args))
                for i, a := range v.Args {
                        newArgs[i] = substExpr(a, subst)
                }
                return &ast.CallExpr{Base: v.Base, Callee: substExpr(v.Callee, subst), Args: newArgs}
        case *ast.MethodCallExpr:
                newArgs := make([]ast.Expr, len(v.Args))
                for i, a := range v.Args {
                        newArgs[i] = substExpr(a, subst)
                }
                return &ast.MethodCallExpr{Base: v.Base, Recv: substExpr(v.Recv, subst),
                        Method: v.Method, Args: newArgs, GenericArgs: v.GenericArgs}
        case *ast.FieldExpr:
                return &ast.FieldExpr{Base: v.Base, Recv: substExpr(v.Recv, subst), Field: v.Field}
        case *ast.IndexExpr:
                return &ast.IndexExpr{Base: v.Base, Recv: substExpr(v.Recv, subst), Idx: substExpr(v.Idx, subst)}
        case *ast.SliceExpr:
                return &ast.SliceExpr{Base: v.Base,
                        Recv:      substExpr(v.Recv, subst),
                        Lo:        substExpr(v.Lo, subst),
                        Hi:        substExpr(v.Hi, subst),
                        Step:      substExpr(v.Step, subst),
                        Inclusive: v.Inclusive}
        case *ast.RangeExpr:
                return &ast.RangeExpr{Base: v.Base, Lo: substExpr(v.Lo, subst), Hi: substExpr(v.Hi, subst),
                        Step: substExpr(v.Step, subst), Inclusive: v.Inclusive}
        case *ast.InterpString:
                newParts := make([]ast.InterpPart, len(v.Parts))
                for i, part := range v.Parts {
                        if part.IsExpr {
                                newParts[i] = ast.InterpPart{
                                        Span: part.Span, IsExpr: true,
                                        Expr:   substExpr(part.Expr, subst),
                                        Format: part.Format,
                                }
                        } else {
                                newParts[i] = part
                        }
                }
                return &ast.InterpString{Base: v.Base, Parts: newParts}
        case *ast.TupleLit:
                newElems := make([]ast.Expr, len(v.Elems))
                for i, e := range v.Elems {
                        newElems[i] = substExpr(e, subst)
                }
                return &ast.TupleLit{Base: v.Base, Elems: newElems}
        case *ast.ArrayLit:
                newElems := make([]ast.Expr, len(v.Elems))
                for i, e := range v.Elems {
                        newElems[i] = substExpr(e, subst)
                }
                return &ast.ArrayLit{Base: v.Base, Elems: newElems}
        }
        return e
}

// nonSelfParams returns the parameter list excluding `self`/`&self`/`&mut self`
// receivers. Used by the argument binder, which works on the parameter list
// excluding the implicit receiver.
func nonSelfParams(decl *ast.FnDecl) []ast.Param {
        if decl == nil {
                return nil
        }
        var out []ast.Param
        for _, p := range decl.Params {
                if p.IsSelf || p.IsRefSelf {
                        continue
                }
                out = append(out, p)
        }
        return out
}

// validateParamDefaults checks at declaration time that:
//   - Default expressions type-check against their parameter's declared type.
//   - Parameters with defaults appear after parameters without defaults.
//
// This is called once per function declaration during resolution so
// errors are reported before any call sites are checked.
func (c *checker) validateParamDefaults(fn *Function, decl *ast.FnDecl) {
        if decl == nil {
                return
        }
        // Ordering: required params must precede defaulted params.
        seenDefault := false
        for _, p := range decl.Params {
                if p.IsSelf || p.IsRefSelf {
                        continue
                }
                if p.Default != nil {
                        seenDefault = true
                        continue
                }
                if seenDefault {
                        c.bag.Error(diagnostics.ECall098, p.Span, "parameter `%s` has no default, but follows a parameter with a default; required parameters must precede defaulted parameters", p.Name)
                }
        }
        c.checkParamDefaultTypes(decl)
}

// checkParamDefaultTypes reports E-CALL-120 when a default expression is not
// usable at its parameter's declared type (PRD p2-02 section 12: "default
// expression has an incompatible type"). Without it the mismatch surfaced only
// once somebody *called* the function and the default was substituted into the
// call site -- `fn f(x: i32 = "not an int")` type-checked on its own.
//
// The default is checked in a throwaway child scope that declares the
// parameters *before* it, because section 8 allows a default to name an earlier
// parameter (`fn configure(base: i32, doubled: i32 = base * 2)`); without those
// declarations every such default would look like an undefined name.
//
// The probe is speculative: every diagnostic it produces is discarded and only
// the one mismatch this function owns is kept. A default that merely reaches a
// name this scope cannot resolve is still left to the call site, which
// substitutes the real argument expression and checks it there.
func (c *checker) checkParamDefaultTypes(decl *ast.FnDecl) {
        savedScope, savedExpected := c.scope, c.expectedType
        c.expectedType = nil
        defer func() { c.scope, c.expectedType = savedScope, savedExpected }()

        c.scope = NewScope(savedScope)
        for _, p := range decl.Params {
                if p.IsSelf || p.IsRefSelf {
                        continue
                }
                pt := c.probeParamType(p)
                if p.Default != nil && pt != nil {
                        snap := len(c.bag.All())
                        checked := c.checkExpr(p.Default)
                        c.bag.DiscardAfter(snap)
                        if at := exprTypeOf(checked); at != nil && !c.defaultUsableAt(at, pt) {
                                c.bag.Error(diagnostics.ECall120, p.Default.Span(),
                                        "the default value for parameter `%s` has type %s, but the parameter has type %s",
                                        p.Name, at, pt)
                        }
                }
                // Declared *after* its own default is checked, so a default can
                // see the parameters before it and not itself.
                //
                // The symbol carries a real *LocalVar: a default that names an
                // earlier parameter lowers to a VarExpr, and VarExpr.Type()
                // reads through Var. Without one the probe dereferences nil
                // (`fn configure(base: i32, doubled: i32 = base * 2)` segfaulted
                // the compiler). Index -1 keeps this synthetic local
                // distinguishable from a real slot, since the HIR it produces is
                // discarded and must never reach code generation.
                if p.Name != "" && pt != nil {
                        lv := &LocalVar{Name: p.Name, Type: pt, Index: -1, Span: p.Span}
                        c.scope.Define(p.Name, &Symbol{Kind: SymLocal, Name: p.Name, Typ: pt, Var: lv, Span: p.Span})
                }
        }
}

// probeParamType resolves a parameter's declared type for the default-value
// probe, discarding any diagnostic: an unbound generic parameter is not an error
// here, it only means this parameter has no type to compare a default against.
func (c *checker) probeParamType(p ast.Param) *Type {
        if p.Type == nil {
                return nil
        }
        snap := len(c.bag.All())
        pt := c.resolveType(p.Type)
        if len(c.bag.All()) != snap {
                c.bag.DiscardAfter(snap)
                return nil
        }
        return pt
}

// defaultUsableAt reports whether a default value of type `at` may initialise a
// parameter of type `pt`. It applies the same predicate set checkArgValue
// applies to a call argument, because a default is exactly an argument the
// compiler supplies on the caller's behalf -- and the backend stores it in the
// same parameter slot.
func (c *checker) defaultUsableAt(at, pt *Type) bool {
        if at == nil || pt == nil {
                return true
        }
        if at.Kind == TypeTypeParam || pt.Kind == TypeTypeParam || pt.Kind == TypeFuture {
                return true
        }
        if pt.Kind == TypeUnit || at.Kind == TypeUnit {
                return true
        }
        if !scalarArgType(pt) {
                return c.compositeArgCompatible(at, pt)
        }
        return c.assignable(at, pt) || c.payloadConvertible(at, pt) || bothIntegerLike(at, pt)
}

// exprTypeOf is a nil-safe Type() accessor: a default expression the probe could
// not lower has no type, and "no type" must never be reported as a mismatch.
func exprTypeOf(e Expr) *Type {
        if e == nil {
                return nil
        }
        return e.Type()
}

// fmtBindingError formats a binding-error message for diagnostics.
// Kept here to centralize the wording across call and method-call sites.
func fmtBindingError(calleeName, kind, paramName string) string {
        switch kind {
        case "missing":
                return fmt.Sprintf("missing required argument `%s` in call to %s", paramName, calleeName)
        case "duplicate":
                return fmt.Sprintf("argument `%s` was provided more than once in call to %s", paramName, calleeName)
        case "unknown":
                return fmt.Sprintf("unknown named argument `%s` in call to %s", paramName, calleeName)
        }
        return ""
}
