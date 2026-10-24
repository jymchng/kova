package llvm

import (
        "fmt"
        "strings"

        "github.com/kova/kova-compiler/pkg/sema"
)

// emitResultMethodCall lowers the built-in Result<T,E> / Option<T>
// methods beyond unwrap / is_ok / is_err / is_some / is_none (which
// are handled inline in emitter_calls.go).
//
// Supported builtins:
//   Result: unwrap_or, unwrap_or_else, expect, ok, err, map, map_err,
//           and_then, or_else, inspect, inspect_err
//   Option: unwrap_or, unwrap_or_else, expect, map, and_then, or_else
//
// Result<T,E> LLVM layout: { i8 is_ok, T value, E error }.
// Option<T>  LLVM layout: { i8 is_some, T value }.
func (e *Emitter) emitResultMethodCall(v *sema.MethodCallExpr) (string, bool) {
        switch v.BuiltinName {
        case "result_unwrap_or", "result_unwrap_or_else", "result_expect":
                return e.lowerResultUnwrapVariant(v), true
        case "result_ok", "result_err":
                return e.lowerResultOkErr(v), true
        case "result_map", "result_map_err", "result_and_then", "result_or_else",
                "result_inspect", "result_inspect_err":
                return e.lowerResultClosureMethod(v), true
        case "option_unwrap_or", "option_unwrap_or_else", "option_expect":
                return e.lowerOptionUnwrapVariant(v), true
        case "option_map", "option_and_then", "option_or_else":
                return e.lowerOptionClosureMethod(v), true
        }
        return "", false
}

// lowerResultUnwrapVariant lowers unwrap_or / unwrap_or_else / expect.
// On Ok, extract T and return it. On Err, return default (unwrap_or),
// call the closure with E (unwrap_or_else), or panic with msg (expect).
func (e *Emitter) lowerResultUnwrapVariant(v *sema.MethodCallExpr) string {
        resVal := e.lowerExpr(v.Recv)
        recvTy := v.Recv.Type()
        if recvTy == nil || !recvTy.IsResult() {
                return "undef"
        }
        okLL := e.llvmType(recvTy.Elem)
        errLL := e.llvmType(recvTy.Output)
        isOkReg := e.fresh("ruv.is")
        e.emitf("%s = extractvalue { i8, %s, %s } %s, 0", isOkReg, okLL, errLL, resVal)
        isOkI1 := e.fresh("ruv.is.i1")
        e.emitf("%s = trunc i8 %s to i1", isOkI1, isOkReg)

        e.freshId++
        okLabel := fmt.Sprintf("ruv_ok%d", e.freshId)
        e.freshId++
        errLabel := fmt.Sprintf("ruv_err%d", e.freshId)
        e.freshId++
        endLabel := fmt.Sprintf("ruv_end%d", e.freshId)
        e.emitf("br i1 %s, label %%%s, label %%%s", isOkI1, okLabel, errLabel)

        // Ok branch: extract T value.
        e.newBB(okLabel)
        valReg := e.fresh("ruv.val")
        e.emitf("%s = extractvalue { i8, %s, %s } %s, 1", valReg, okLL, errLL, resVal)
        e.emitf("br label %%%s", endLabel)
        okVal := valReg
        okBlock := okLabel

        // Err branch.
        e.newBB(errLabel)
        var errVal string
        switch v.BuiltinName {
        case "result_unwrap_or":
                errVal = e.lowerExpr(v.Args[0])
        case "result_unwrap_or_else":
                errReg := e.fresh("ruv.err")
                e.emitf("%s = extractvalue { i8, %s, %s } %s, 2", errReg, okLL, errLL, resVal)
                closureVal := e.lowerExpr(v.Args[0])
                closureTy := v.Args[0].Type()
                errVal = e.emitClosureCall(closureVal, closureTy, []string{errReg}, []*sema.Type{recvTy.Output}, recvTy.Elem)
        case "result_expect":
                msgVal := e.lowerExpr(v.Args[0])
                argTy := v.Args[0].Type()
                if argTy != nil && (argTy.Kind == sema.TypeStrRef || argTy.Kind == sema.TypeString) {
                        ptr := e.fresh("ruv.mptr")
                        e.emitf("%s = extractvalue %s %s, 0", ptr, e.llvmType(argTy), msgVal)
                        e.emitf("call void @kova_panic(i8* %s)", ptr)
                } else {
                        e.emitf("call void @kova_panic(i8* null)")
                }
                e.emitf("call void @exit(i32 1) noreturn")
                e.emitf("unreachable")
                errVal = "undef"
        }
        if v.BuiltinName != "result_expect" {
                e.emitf("br label %%%s", endLabel)
        }

        // End: phi.
        e.newBB(endLabel)
        if v.BuiltinName == "result_expect" {
                return okVal
        }
        phiReg := e.fresh("ruv.phi")
        e.emitf("%s = phi %s [ %s, %%%s ], [ %s, %%%s ]",
                phiReg, okLL, okVal, okBlock, errVal, errLabel)
        return phiReg
}

// lowerResultOkErr lowers res.ok() -> Option<T> and res.err() -> Option<E>
// using an LLVM select on isOk. We construct the Option's is_some flag
// (is_ok for .ok(), !is_ok for .err()) and the value field in one block.
func (e *Emitter) lowerResultOkErr(v *sema.MethodCallExpr) string {
        resVal := e.lowerExpr(v.Recv)
        recvTy := v.Recv.Type()
        if recvTy == nil || !recvTy.IsResult() {
                return "undef"
        }
        okLL := e.llvmType(recvTy.Elem)
        errLL := e.llvmType(recvTy.Output)
        isOkReg := e.fresh("roe.is")
        e.emitf("%s = extractvalue { i8, %s, %s } %s, 0", isOkReg, okLL, errLL, resVal)
        isOkI1 := e.fresh("roe.is.i1")
        e.emitf("%s = trunc i8 %s to i1", isOkI1, isOkReg)

        var extractedVal string
        var optIsSomeI1 string
        var optElemLL string
        if v.BuiltinName == "result_ok" {
                optIsSomeI1 = isOkI1
                optElemLL = okLL
                extractedVal = e.fresh("roe.ext")
                e.emitf("%s = extractvalue { i8, %s, %s } %s, 1", extractedVal, okLL, errLL, resVal)
        } else { // result_err
                notIsOk := e.fresh("roe.notisok")
                e.emitf("%s = xor i1 %s, true", notIsOk, isOkI1)
                optIsSomeI1 = notIsOk
                optElemLL = errLL
                extractedVal = e.fresh("roe.ext")
                e.emitf("%s = extractvalue { i8, %s, %s } %s, 2", extractedVal, okLL, errLL, resVal)
        }
        optIsSomeI8 := e.fresh("roe.isi8")
        e.emitf("%s = select i1 %s, i8 1, i8 0", optIsSomeI8, optIsSomeI1)
        optVal := e.fresh("roe.opt")
        e.emitf("%s = insertvalue { i8, %s } undef, i8 %s, 0", optVal, optElemLL, optIsSomeI8)
        optVal2 := e.fresh("roe.opt2")
        e.emitf("%s = insertvalue { i8, %s } %s, %s %s, 1", optVal2, optElemLL, optVal, optElemLL, extractedVal)
        return optVal2
}

// lowerResultClosureMethod lowers map / map_err / and_then / or_else /
// inspect / inspect_err. Branches on is_ok and calls a closure with
// either the Ok value (map, and_then, inspect) or the Err value
// (map_err, or_else, inspect_err).
func (e *Emitter) lowerResultClosureMethod(v *sema.MethodCallExpr) string {
        resVal := e.lowerExpr(v.Recv)
        recvTy := v.Recv.Type()
        if recvTy == nil || !recvTy.IsResult() {
                return "undef"
        }
        okLL := e.llvmType(recvTy.Elem)
        errLL := e.llvmType(recvTy.Output)
        resLL := "{ i8, " + okLL + ", " + errLL + " }"
        isOkReg := e.fresh("rcm.is")
        e.emitf("%s = extractvalue %s %s, 0", isOkReg, resLL, resVal)
        isOkI1 := e.fresh("rcm.is.i1")
        e.emitf("%s = trunc i8 %s to i1", isOkI1, isOkReg)

        e.freshId++
        okLabel := fmt.Sprintf("rcm_ok%d", e.freshId)
        e.freshId++
        errLabel := fmt.Sprintf("rcm_err%d", e.freshId)
        e.freshId++
        endLabel := fmt.Sprintf("rcm_end%d", e.freshId)
        e.emitf("br i1 %s, label %%%s, label %%%s", isOkI1, okLabel, errLabel)

        onOk := v.BuiltinName == "result_map" || v.BuiltinName == "result_and_then" || v.BuiltinName == "result_inspect"
        closureVal := e.lowerExpr(v.Args[0])
        closureTy := v.Args[0].Type()
        var closureInputTy *sema.Type
        if onOk {
                closureInputTy = recvTy.Elem
        } else {
                closureInputTy = recvTy.Output
        }

        // Ok branch.
        e.newBB(okLabel)
        var okBranchResult string
        if onOk {
                tVal := e.fresh("rcm.t")
                e.emitf("%s = extractvalue %s %s, 1", tVal, resLL, resVal)
                // Determine the closure's actual return type. For map/inspect,
                // it's v.Ty.Elem (the Ok type of the output Result). For and_then,
                // it's v.Ty (the whole Result).
                var closureRetTy *sema.Type
                switch v.BuiltinName {
                case "result_map", "result_inspect":
                        closureRetTy = v.Ty.Elem
                case "result_and_then":
                        closureRetTy = v.Ty
                }
                callRes := e.emitClosureCall(closureVal, closureTy, []string{tVal}, []*sema.Type{closureInputTy}, closureRetTy)
                switch v.BuiltinName {
                case "result_inspect":
                        okBranchResult = resVal
                case "result_and_then":
                        okBranchResult = callRes
                case "result_map":
                        // Wrap callRes in Ok(callRes) — build Result<U, E> with is_ok=1,
                        // value=callRes, error=zeroinitializer.
                        mappedRes := e.fresh("rcm.mapped")
                        e.emitf("%s = insertvalue %s undef, i8 1, 0", mappedRes, e.llvmType(v.Ty))
                        mappedRes2 := e.fresh("rcm.mapped2")
                        e.emitf("%s = insertvalue %s %s, %s %s, 1", mappedRes2, e.llvmType(v.Ty), mappedRes, e.llvmType(v.Ty.Elem), callRes)
                        okBranchResult = mappedRes2
                }
        } else {
                // map_err / or_else / inspect_err: Ok branch propagates the
                // original Result. But map_err changes the Err type from E to F,
                // so we need to rebuild the value to the target's Result type.
                // Since this is the Ok branch, the source's Err field is unused —
                // we extract the Ok value and build a new Ok(T) with the target's
                // Err type as zeroinitializer.
                if v.BuiltinName == "result_map_err" || v.BuiltinName == "result_inspect_err" {
                        // Build Ok(T) with target's Err type as zeroinitializer.
                        tVal := e.fresh("rcm.okt")
                        e.emitf("%s = extractvalue %s %s, 1", tVal, resLL, resVal)
                        rebuiltOk := e.fresh("rcm.rebuiltok")
                        e.emitf("%s = insertvalue %s undef, i8 1, 0", rebuiltOk, e.llvmType(v.Ty))
                        rebuiltOk2 := e.fresh("rcm.rebuiltok2")
                        e.emitf("%s = insertvalue %s %s, %s %s, 1", rebuiltOk2, e.llvmType(v.Ty), rebuiltOk, e.llvmType(v.Ty.Elem), tVal)
                        rebuiltOk3 := e.fresh("rcm.rebuiltok3")
                        e.emitf("%s = insertvalue %s %s, %s zeroinitializer, 2", rebuiltOk3, e.llvmType(v.Ty), rebuiltOk2, e.llvmType(v.Ty.Output))
                        okBranchResult = rebuiltOk3
                } else if v.BuiltinName == "result_or_else" {
                        // or_else: the Ok type doesn't change; just propagate.
                        okBranchResult = resVal
                } else {
                        okBranchResult = resVal
                }
        }
        e.emitf("br label %%%s", endLabel)
        okBlock := okLabel

        // Err branch.
        e.newBB(errLabel)
        var errBranchResult string
        if !onOk {
                eVal := e.fresh("rcm.e")
                e.emitf("%s = extractvalue %s %s, 2", eVal, resLL, resVal)
                // Determine the closure's actual return type. For map_err, it's
                // v.Ty.Output (the Err type of the output Result). For or_else,
                // it's v.Ty (the whole Result). For inspect_err, it's Unit.
                var closureRetTy *sema.Type
                switch v.BuiltinName {
                case "result_map_err":
                        closureRetTy = v.Ty.Output
                case "result_or_else":
                        closureRetTy = v.Ty
                case "result_inspect_err":
                        closureRetTy = nil // Unit; not used.
                }
                callRes := e.emitClosureCall(closureVal, closureTy, []string{eVal}, []*sema.Type{closureInputTy}, closureRetTy)
                switch v.BuiltinName {
                case "result_inspect_err":
                        errBranchResult = resVal
                case "result_or_else":
                        errBranchResult = callRes
                case "result_map_err":
                        // Wrap callRes in Err(callRes) — build Result<T, F> with is_ok=0,
                        // ok=zeroinitializer, error=callRes.
                        mappedRes := e.fresh("rcm.mappederr")
                        e.emitf("%s = insertvalue %s undef, i8 0, 0", mappedRes, e.llvmType(v.Ty))
                        mappedRes2 := e.fresh("rcm.mappederr2")
                        e.emitf("%s = insertvalue %s %s, %s %s, 2", mappedRes2, e.llvmType(v.Ty), mappedRes, e.llvmType(v.Ty.Output), callRes)
                        errBranchResult = mappedRes2
                }
        } else {
                // map / and_then / inspect: Err branch propagates the original Err.
                // But map changes the Ok type from T to U, so we may need to rebuild.
                // We're in the Err branch, so the source's Ok field is unused —
                // we extract the Err value and build a new Err(E) with the target's
                // Ok type as zeroinitializer.
                if v.BuiltinName == "result_map" || v.BuiltinName == "result_inspect" {
                        // Build Err(E) with target's Ok type as zeroinitializer.
                        eVal2 := e.fresh("rcm.errext")
                        e.emitf("%s = extractvalue %s %s, 2", eVal2, resLL, resVal)
                        rebuiltErr := e.fresh("rcm.rebuilterr")
                        e.emitf("%s = insertvalue %s undef, i8 0, 0", rebuiltErr, e.llvmType(v.Ty))
                        rebuiltErr2 := e.fresh("rcm.rebuilterr2")
                        e.emitf("%s = insertvalue %s %s, %s zeroinitializer, 1", rebuiltErr2, e.llvmType(v.Ty), rebuiltErr, e.llvmType(v.Ty.Elem))
                        rebuiltErr3 := e.fresh("rcm.rebuilterr3")
                        e.emitf("%s = insertvalue %s %s, %s %s, 2", rebuiltErr3, e.llvmType(v.Ty), rebuiltErr2, e.llvmType(v.Ty.Output), eVal2)
                        errBranchResult = rebuiltErr3
                } else {
                        errBranchResult = resVal
                }
        }
        e.emitf("br label %%%s", endLabel)
        errBlock := errLabel

        // End: phi.
        e.newBB(endLabel)
        phiReg := e.fresh("rcm.phi")
        e.emitf("%s = phi %s [ %s, %%%s ], [ %s, %%%s ]",
                phiReg, e.llvmType(v.Ty), okBranchResult, okBlock, errBranchResult, errBlock)
        return phiReg
}

// lowerOptionUnwrapVariant lowers opt.unwrap_or / unwrap_or_else / expect.
func (e *Emitter) lowerOptionUnwrapVariant(v *sema.MethodCallExpr) string {
        optVal := e.lowerExpr(v.Recv)
        recvTy := v.Recv.Type()
        if recvTy == nil || !recvTy.IsOption() {
                return "undef"
        }
        elemLL := e.llvmType(recvTy.Elem)
        isSomeReg := e.fresh("ouv.is")
        e.emitf("%s = extractvalue { i8, %s } %s, 0", isSomeReg, elemLL, optVal)
        isSomeI1 := e.fresh("ouv.is.i1")
        e.emitf("%s = trunc i8 %s to i1", isSomeI1, isSomeReg)

        e.freshId++
        someLabel := fmt.Sprintf("ouv_some%d", e.freshId)
        e.freshId++
        noneLabel := fmt.Sprintf("ouv_none%d", e.freshId)
        e.freshId++
        endLabel := fmt.Sprintf("ouv_end%d", e.freshId)
        e.emitf("br i1 %s, label %%%s, label %%%s", isSomeI1, someLabel, noneLabel)

        // Some branch: extract T.
        e.newBB(someLabel)
        valReg := e.fresh("ouv.val")
        e.emitf("%s = extractvalue { i8, %s } %s, 1", valReg, elemLL, optVal)
        e.emitf("br label %%%s", endLabel)
        someVal := valReg
        someBlock := someLabel

        // None branch.
        e.newBB(noneLabel)
        var noneVal string
        switch v.BuiltinName {
        case "option_unwrap_or":
                noneVal = e.lowerExpr(v.Args[0])
        case "option_unwrap_or_else":
                closureVal := e.lowerExpr(v.Args[0])
                closureTy := v.Args[0].Type()
                noneVal = e.emitClosureCall(closureVal, closureTy, []string{}, []*sema.Type{}, recvTy.Elem)
        case "option_expect":
                msgVal := e.lowerExpr(v.Args[0])
                argTy := v.Args[0].Type()
                if argTy != nil && (argTy.Kind == sema.TypeStrRef || argTy.Kind == sema.TypeString) {
                        ptr := e.fresh("ouv.mptr")
                        e.emitf("%s = extractvalue %s %s, 0", ptr, e.llvmType(argTy), msgVal)
                        e.emitf("call void @kova_panic(i8* %s)", ptr)
                } else {
                        e.emitf("call void @kova_panic(i8* null)")
                }
                e.emitf("call void @exit(i32 1) noreturn")
                e.emitf("unreachable")
                noneVal = "undef"
        }
        if v.BuiltinName != "option_expect" {
                e.emitf("br label %%%s", endLabel)
        }

        // End: phi.
        e.newBB(endLabel)
        if v.BuiltinName == "option_expect" {
                return someVal
        }
        phiReg := e.fresh("ouv.phi")
        e.emitf("%s = phi %s [ %s, %%%s ], [ %s, %%%s ]",
                phiReg, elemLL, someVal, someBlock, noneVal, noneLabel)
        return phiReg
}

// lowerOptionClosureMethod lowers opt.map / and_then / or_else.
func (e *Emitter) lowerOptionClosureMethod(v *sema.MethodCallExpr) string {
        optVal := e.lowerExpr(v.Recv)
        recvTy := v.Recv.Type()
        if recvTy == nil || !recvTy.IsOption() {
                return "undef"
        }
        inElemLL := e.llvmType(recvTy.Elem)
        optLL := "{ i8, " + inElemLL + " }"
        isSomeReg := e.fresh("ocm.is")
        e.emitf("%s = extractvalue %s %s, 0", isSomeReg, optLL, optVal)
        isSomeI1 := e.fresh("ocm.is.i1")
        e.emitf("%s = trunc i8 %s to i1", isSomeI1, isSomeReg)

        e.freshId++
        someLabel := fmt.Sprintf("ocm_some%d", e.freshId)
        e.freshId++
        noneLabel := fmt.Sprintf("ocm_none%d", e.freshId)
        e.freshId++
        endLabel := fmt.Sprintf("ocm_end%d", e.freshId)
        e.emitf("br i1 %s, label %%%s, label %%%s", isSomeI1, someLabel, noneLabel)

        closureVal := e.lowerExpr(v.Args[0])
        closureTy := v.Args[0].Type()
        outOptLL := e.llvmType(v.Ty)
        outElemLL := ""
        if strings.HasPrefix(outOptLL, "{ i8, ") && strings.HasSuffix(outOptLL, " }") {
                outElemLL = strings.TrimSuffix(strings.TrimPrefix(outOptLL, "{ i8, "), " }")
        }

        // Some branch: extract T, call closure.
        e.newBB(someLabel)
        tVal := e.fresh("ocm.t")
        e.emitf("%s = extractvalue %s %s, 1", tVal, optLL, optVal)
        var someBranchResult string
        switch v.BuiltinName {
        case "option_map":
                callRes := e.emitClosureCall(closureVal, closureTy, []string{tVal}, []*sema.Type{recvTy.Elem}, v.Ty.Elem)
                someOpt := e.fresh("ocm.some")
                e.emitf("%s = insertvalue %s undef, i8 1, 0", someOpt, outOptLL)
                someOpt2 := e.fresh("ocm.some2")
                e.emitf("%s = insertvalue %s %s, %s %s, 1", someOpt2, outOptLL, someOpt, outElemLL, callRes)
                someBranchResult = someOpt2
        case "option_and_then":
                someBranchResult = e.emitClosureCall(closureVal, closureTy, []string{tVal}, []*sema.Type{recvTy.Elem}, v.Ty)
        case "option_or_else":
                someBranchResult = optVal
        }
        e.emitf("br label %%%s", endLabel)
        someBlock := someLabel

        // None branch.
        e.newBB(noneLabel)
        var noneBranchResult string
        switch v.BuiltinName {
        case "option_map":
                noneOpt := e.fresh("ocm.none")
                e.emitf("%s = insertvalue %s undef, i8 0, 0", noneOpt, outOptLL)
                noneOpt2 := e.fresh("ocm.none2")
                e.emitf("%s = insertvalue %s %s, %s zeroinitializer, 1", noneOpt2, outOptLL, noneOpt, outElemLL)
                noneBranchResult = noneOpt2
        case "option_and_then":
                noneOpt := e.fresh("ocm.none")
                e.emitf("%s = insertvalue %s undef, i8 0, 0", noneOpt, outOptLL)
                noneOpt2 := e.fresh("ocm.none2")
                e.emitf("%s = insertvalue %s %s, %s zeroinitializer, 1", noneOpt2, outOptLL, noneOpt, outElemLL)
                noneBranchResult = noneOpt2
        case "option_or_else":
                noneBranchResult = e.emitClosureCall(closureVal, closureTy, []string{}, []*sema.Type{}, v.Ty)
        }
        e.emitf("br label %%%s", endLabel)
        noneBlock := noneLabel

        // End: phi.
        e.newBB(endLabel)
        phiReg := e.fresh("ocm.phi")
        e.emitf("%s = phi %s [ %s, %%%s ], [ %s, %%%s ]",
                phiReg, outOptLL, someBranchResult, someBlock, noneBranchResult, noneBlock)
        return phiReg
}
