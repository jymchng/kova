package llvm

import (
        "fmt"
        "strconv"
        "strings"

        "github.com/kova/kova-compiler/pkg/sema"
)

func (e *Emitter) lowerCall(v *sema.CallExpr) string {
        // Fn/FnMut/FnOnce trait object dispatch: load vtable[0] (the call thunk),
        // extract data ptr, and call call_thunk(data, args...).
        if v.IsFnTraitCall && v.CalleeExpr != nil {
                recv := e.lowerExpr(v.CalleeExpr)
                // recv is a { i8* vtable, i8* data } fat pointer.
                vtablePtr := e.fresh("ft.vt")
                e.emitf("%s = extractvalue { i8*, i8* } %s, 0", vtablePtr, recv)
                dataPtr := e.fresh("ft.data")
                e.emitf("%s = extractvalue { i8*, i8* } %s, 1", dataPtr, recv)
                // Load the call thunk ptr from vtable[0].
                thunkAddr := e.fresh("ft.thunkaddr")
                e.emitf("%s = getelementptr inbounds i8*, i8* %s, i32 0", thunkAddr, vtablePtr)
                thunkPtr := e.fresh("ft.thunk")
                e.emitf("%s = load i8*, i8** %s", thunkPtr, thunkAddr)
                // Build args: data ptr first, then user args.
                var args []string
                args = append(args, "i8* "+dataPtr)
                for _, a := range v.Args {
                        val := e.lowerExpr(a)
                        args = append(args, e.llvmType(a.Type())+" "+val)
                }
                retTy := e.llvmType(v.Ty)
                if retTy == "{}" {
                        retTy = "void"
                }
                // Build the function pointer type for the call thunk.
                var paramLLs []string
                paramLLs = append(paramLLs, "i8*")
                for _, a := range v.Args {
                        paramLLs = append(paramLLs, e.llvmType(a.Type()))
                }
                fnPtrTy := retTy + " (" + strings.Join(paramLLs, ", ") + ")*"
                if retTy == "void" {
                        fnPtrTy = "void (" + strings.Join(paramLLs, ", ") + ")*"
                }
                castFn := e.fresh("ft.castfn")
                e.emitf("%s = bitcast i8* %s to %s", castFn, thunkPtr, fnPtrTy)
                if retTy == "void" {
                        e.emitf("call void %s(%s)", castFn, strings.Join(args, ", "))
                        return ""
                }
                reg := e.fresh("ft.call")
                e.emitf("%s = call %s %s(%s)", reg, retTy, castFn, strings.Join(args, ", "))
                return reg
        }
        if v.Callee == nil {
                // Indirect call through a local variable (closure or function pointer).
                if v.CalleeExpr != nil {
                        if ve, ok := v.CalleeExpr.(*sema.VarExpr); ok {
                                if slot, ok := e.cur.varSlots[ve.Var]; ok {
                                        // Check the variable's type to determine call strategy.
                                        varTy := ve.Var.Type
                                        if varTy != nil && varTy.Kind == sema.TypeClosure {
                                                // Capturing closure: load fat pointer { i8*, i8* },
                                                // extract fn_ptr and env_ptr, call fn_ptr(env_ptr, args...).
                                                fatVal := e.fresh("cload")
                                                e.emitf("%s = load { i8*, i8* }, { i8*, i8* }* %s", fatVal, slot)
                                                fnPtr := e.fresh("cfn")
                                                e.emitf("%s = extractvalue { i8*, i8* } %s, 0", fnPtr, fatVal)
                                                envPtr := e.fresh("cenv")
                                                e.emitf("%s = extractvalue { i8*, i8* } %s, 1", envPtr, fatVal)
                                                // Build args: env_ptr first, then user args.
                                                var args []string
                                                args = append(args, "i8* "+envPtr)
                                                for _, a := range v.Args {
                                                        val := e.lowerExpr(a)
                                                        args = append(args, e.llvmType(a.Type())+" "+val)
                                                }
                                                retTy := e.llvmType(v.Ty)
                                                if retTy == "{}" {
                                                        retTy = "void"
                                                }
                                                // Cast fn_ptr to the correct function type.
                                                var paramLLs []string
                                                paramLLs = append(paramLLs, "i8*")
                                                for _, a := range v.Args {
                                                        paramLLs = append(paramLLs, e.llvmType(a.Type()))
                                                }
                                                fnPtrTy := retTy + " (" + strings.Join(paramLLs, ", ") + ")*"
                                                if retTy == "void" {
                                                        fnPtrTy = "void (" + strings.Join(paramLLs, ", ") + ")*"
                                                }
                                                castFn := e.fresh("ccf")
                                                e.emitf("%s = bitcast i8* %s to %s", castFn, fnPtr, fnPtrTy)
                                                if retTy == "void" {
                                                        e.emitf("call void %s(%s)", castFn, strings.Join(args, ", "))
                                                        return ""
                                                }
                                                reg := e.fresh("ccall")
                                                e.emitf("%s = call %s %s(%s)", reg, retTy, castFn, strings.Join(args, ", "))
                                                return reg
                                        }
                                        // Non-capturing closure or function pointer (TypeFn).
                                        // Load the function pointer (with its correct type from the
                                        // variable's Type) and call it directly. We do NOT use the
                                        // i8* load path because that would misinterpret the bits of
                                        // the function pointer as a raw i8*.
                                        var args []string
                                        for _, a := range v.Args {
                                                val := e.lowerExpr(a)
                                                args = append(args, e.llvmType(a.Type())+" "+val)
                                        }
                                        retTy := e.llvmType(v.Ty)
                                        if retTy == "{}" {
                                                retTy = "void"
                                        }
                                        // fnVal is the loaded function pointer (e.g. i32 (i32)*).
                                        fnVal := e.lowerExpr(v.CalleeExpr)
                                        if strings.HasPrefix(fnVal, "@") {
                                                // Direct call to a known function (e.g. a non-capturing
                                                // closure lowered as @name).
                                                if retTy == "void" {
                                                        e.emitf("call void %s(%s)", fnVal, strings.Join(args, ", "))
                                                        return ""
                                                }
                                                reg := e.fresh("icall")
                                                e.emitf("%s = call %s %s(%s)", reg, retTy, fnVal, strings.Join(args, ", "))
                                                return reg
                                        }
                                        // Indirect call: fnVal is a register holding a function pointer.
                                        // Build the function pointer type from the args' types and the
                                        // return type, then call fnVal directly (no bitcast needed
                                        // because fnVal already has the right LLVM type).
                                        var paramLLs []string
                                        for _, a := range v.Args {
                                                paramLLs = append(paramLLs, e.llvmType(a.Type()))
                                        }
                                        fnPtrTy := retTy + " (" + strings.Join(paramLLs, ", ") + ")*"
                                        if retTy == "void" {
                                                fnPtrTy = "void (" + strings.Join(paramLLs, ", ") + ")*"
                                        }
                                        _ = fnPtrTy // fnVal already has the right type
                                        if retTy == "void" {
                                                e.emitf("call void %s(%s)", fnVal, strings.Join(args, ", "))
                                                return ""
                                        }
                                        reg := e.fresh("icall")
                                        e.emitf("%s = call %s %s(%s)", reg, retTy, fnVal, strings.Join(args, ", "))
                                        return reg
                                }
                        }
                }
                // Any other callee expression - a call result (`pick()(41)`),
                // a field projection (`h.callback()`), an indexed element, an
                // `if` expression - produces the callable as a *value*, so the
                // call goes through that value. Before this existed every one of
                // these fell through to `return "undef"`, which compiled: the
                // program called whatever bits sat in the return register and
                // printed garbage (1222745576 for `pick()(41)` instead of 42).
                if v.CalleeExpr != nil {
                        return e.lowerCallThroughValue(v)
                }
                return "undef"
        }
        // Async fn calls dispatch to the *_create init function, which returns
        // a Future<T> value (rather than executing the body synchronously).
        name := v.Callee.LLVMName
        if name == "" {
                name = "kova_" + v.Callee.Name
        }
        if v.Callee.Name == "main" {
                name = "__kova_main"
        }
        if v.Callee.IsAsync && v.Callee.HasAwaits {
                name = name + "_create"
        }
        // A handle built while lowering an argument - the result of an inner
        // call, or a view copied to satisfy a parameter type - is owned by the
        // argument expression alone: the callee borrows its parameters rather
        // than owning them (nothing releases a parameter slot), so unless the
        // caller drops the reference once the call returns, nothing ever does.
        mark := e.tempMark()
        var args []string
        for i, a := range v.Args {
                val := e.lowerExpr(a)
                e.noteCallTemp(a, val)
                argTy := a.Type()
                // The value is emitted at the *argument's* type, which is the
                // parameter's type only when sema inserted a conversion.
                // Implicit integer widening in argument position (`take(x.o)`
                // with `o: u8` and `n: i64`) is accepted by the checker and
                // leaves the argument an i8, so the call used to pass
                // `i8 %fld` to a function defined with an i64 parameter: llc
                // kept the module and the callee read the register's undefined
                // upper bytes (a stored 0 printed as 2467710464). Convert
                // here, with the same helper the explicit cast and the
                // arithmetic promotions use, and pass the value at the
                // parameter's type.
                if v.Callee != nil && i < len(v.Callee.Params) && v.Callee.Params[i] != nil {
                        if paramTy := v.Callee.Params[i].Type; paramTy != nil {
                                if conv := e.numericConvert(val, "argcv", argTy, paramTy); conv != val {
                                        val = conv
                                        argTy = paramTy
                                }
                        }
                }
                args = append(args, e.llvmType(argTy)+" "+val)
        }
        // If the callee is a method and async, the receiver is the first arg.
        if v.Callee.IsMethod && v.Callee.Receiver != nil {
                // Already handled by lowerMethodCall which prepends recv.
        }
        retTy := e.llvmType(v.Ty)
        if retTy == "{}" {
                retTy = "void"
        }
        reg := e.fresh("call")
        if retTy == "void" {
                e.emitf("call void @%s(%s)", name, strings.Join(args, ", "))
                e.releaseCallTemps(mark, v.Ty)
                return ""
        }
        e.emitf("%s = call %s @%s(%s)", reg, retTy, name, strings.Join(args, ", "))
        e.releaseCallTemps(mark, v.Ty)
        return reg
}

// lowerCallThroughValue emits an indirect call whose callee is not a local
// binding: the callee expression is lowered to the callable *value* first and the
// call is emitted through it.
//
// Both callable representations are handled by emitClosureCall, which owns the
// two ABIs - fat pointer `{ fn_ptr, env_ptr }` for a capturing closure and a plain
// function pointer for a non-capturing closure, a `fn` value or a coercion thunk.
// Splitting the two here again would duplicate that knowledge, which is how the
// callee paths drifted apart in the first place.
//
// Args are lowered after the callee so the source order of side effects is kept.
func (e *Emitter) lowerCallThroughValue(v *sema.CallExpr) string {
	calleeTy := v.CalleeExpr.Type()
	if calleeTy == nil {
		// Nothing is known about the callable, so nothing can be emitted
		// correctly. Staying with undef keeps the old behaviour for a shape the
		// type checker has already rejected; it is not a silent fallback for a
		// well-typed program.
		return "undef"
	}
	calleeVal := e.lowerExpr(v.CalleeExpr)
	argVals := make([]string, 0, len(v.Args))
	argTys := make([]*sema.Type, 0, len(v.Args))
	mark := e.tempMark()
	for _, a := range v.Args {
		val := e.lowerExpr(a)
		e.noteCallTemp(a, val)
		argVals = append(argVals, val)
		argTys = append(argTys, a.Type())
	}
	reg := e.emitClosureCall(calleeVal, calleeTy, argVals, argTys, v.Ty)
	e.releaseCallTemps(mark, v.Ty)
	return reg
}

// lowerMethodCall lowers `recv.method(args)` and owns the reference-counting
// bookkeeping for the call's temporaries.
//
// The receiver is as much an unnamed temporary as an argument is:
// `label(i).len()` builds a String that only the call names, and since the
// callee borrows the receiver it receives by value, the caller has to drop that
// reference once the call has returned. The args are marked inside the body
// (they are lowered one at a time there), the receiver here, because it is
// lowered before the dispatch decides which path the call takes.
//
// A method that returns a borrowed view (`trim`, a slicing helper) is the one
// exception: releasing the buffer the view points into would leave the result
// dangling, so releaseCallTemps only forgets the temporaries in that case.
func (e *Emitter) lowerMethodCall(v *sema.MethodCallExpr) string {
	mark := e.tempMark()
	res := e.lowerMethodCallInner(v)
	e.noteArgTemp(v.Recv)
	e.releaseCallTemps(mark, v.Ty)
	return res
}

func (e *Emitter) lowerMethodCallInner(v *sema.MethodCallExpr) string {
        recv := e.lowerExpr(v.Recv)
        if v.IsBuiltin {
                // Result/Option method dispatch (delegated to emitter_result_methods.go).
                if r, ok := e.emitResultMethodCall(v); ok {
                        return r
                }
                switch v.BuiltinName {
                case "__vtable_dispatch":
                        // Trait object dispatch: recv is a { i8* vtable, i8* data } fat pointer.
                        // The vtable contains wrapper functions that take i8* data and
                        // internally load+cast to the correct struct type.
                        vtablePtr := e.fresh("vt.vt")
                        e.emitf("%s = extractvalue { i8*, i8* } %s, 0", vtablePtr, recv)
                        dataPtr := e.fresh("vt.data")
                        e.emitf("%s = extractvalue { i8*, i8* } %s, 1", dataPtr, recv)
                        // Find the method's index in the TRAIT's method list.
                        methodIdx := 0
                        if v.Method != nil && v.Method.Impl != nil && v.Method.Impl.Trait != nil {
                                for i, m := range v.Method.Impl.Trait.Methods {
                                        if m.Name == v.Method.Name {
                                                methodIdx = i
                                                break
                                        }
                                }
                        }
                        // Load the function pointer from the vtable.
                        fnPtrAddr := e.fresh("vt.fpaddr")
                        e.emitf("%s = getelementptr inbounds i8*, i8* %s, i32 %d",
                                fnPtrAddr, vtablePtr, methodIdx)
                        fnPtrReg := e.fresh("vt.fp")
                        e.emitf("%s = load i8*, i8** %s", fnPtrReg, fnPtrAddr)
                        // The wrapper takes i8* data and returns the result type.
                        retTy := e.llvmType(v.Ty)
                        if retTy == "{}" {
                                retTy = "void"
                        }
                        // Build the args: just the data pointer (wrapper handles the rest).
                        var args []string
                        args = append(args, "i8* "+dataPtr)
                        for _, a := range v.Args {
                                val := e.lowerExpr(a)
                                args = append(args, e.llvmType(a.Type())+" "+val)
                        }
                        // Cast the function pointer to the right type.
                        var paramTypes []string
                        paramTypes = append(paramTypes, "i8*")
                        for _, a := range v.Args {
                                paramTypes = append(paramTypes, e.llvmType(a.Type()))
                        }
                        fnTy := retTy + " (" + strings.Join(paramTypes, ", ") + ")*"
                        castFn := e.fresh("vt.castfn")
                        e.emitf("%s = bitcast i8* %s to %s", castFn, fnPtrReg, fnTy)
                        reg := e.fresh("vt.call")
                        if retTy == "void" {
                                e.emitf("call void %s(%s)", castFn, strings.Join(args, ", "))
                                return ""
                        }
                        e.emitf("%s = call %s %s(%s)", reg, retTy, castFn, strings.Join(args, ", "))
                        return reg
                case "vec_push":
                        // v.push(val): call kova_vec_push(data, &len, &cap, elem_size, &val)
                        vecAddr := e.lowerAddr(v.Recv)
                        vecTy := v.Recv.Type()
                        if vecTy == nil || !vecTy.IsVec() {
                                return "undef"
                        }
                        elemTy := e.llvmType(vecTy.Elem)
                        elemSize, _ := llvmTypeSizeAlign(elemTy)
                        if elemSize == 0 {
                                elemSize = 1
                        }
                        dataAddr := e.fresh("vp.data")
                        e.emitf("%s = getelementptr inbounds { i8*, i64, i64 }, i8* %s, i32 0, i32 0", dataAddr, vecAddr)
                        lenAddr := e.fresh("vp.len")
                        e.emitf("%s = getelementptr inbounds { i8*, i64, i64 }, i8* %s, i32 0, i32 1", lenAddr, vecAddr)
                        capAddr := e.fresh("vp.cap")
                        e.emitf("%s = getelementptr inbounds { i8*, i64, i64 }, i8* %s, i32 0, i32 2", capAddr, vecAddr)
                        dataVal := e.fresh("vp.dataval")
                        e.emitf("%s = load i8*, i8** %s", dataVal, dataAddr)
                        if len(v.Args) == 0 {
                                return "undef"
                        }
                        elemVal := e.lowerExpr(v.Args[0])
                        // Store the element exactly as the argument was lowered. This path does
                        // no destination-aware conversion of its own: the element slot is the
                        // element type, so a `&str` argument that has to become an owned `String`
                        // must arrive here as a sema.CoerceExpr (checker_calls.go, `case "push"`),
                        // which lowerCoerceExpr materialises. Storing a value whose type does not
                        // match the slot is invalid IR that llc rejects by name, and the store
                        // instruction below prints the destination type either way - so the type
                        // the value itself was defined with is the only evidence (pkg/e2e/
                        // ir_store_types.go checks it).
                        // The buffer becomes an owner of the element
                        // (emitter_rc.go rule 3): the element's reference is
                        // released when the buffer dies, not when the source
                        // local does.
                        e.retainStore(elemVal, vecTy.Elem, isFreshHandleRef(v.Args[0]))
                        elemSlot := e.fresh("vp.elem")
                        e.emitf("%s = alloca %s", elemSlot, elemTy)
                        e.emitf("store %s %s, %s* %s", elemTy, elemVal, elemTy, elemSlot)
                        elemCast := e.fresh("vp.ecast")
                        e.emitf("%s = bitcast %s* %s to i8*", elemCast, elemTy, elemSlot)
                        newData := e.fresh("vp.newdata")
                        e.emitf("%s = call i8* @kova_vec_push(i8* %s, i64* %s, i64* %s, i64 %d, i8* %s)",
                                newData, dataVal, lenAddr, capAddr, elemSize, elemCast)
                        e.emitf("store i8* %s, i8** %s", newData, dataAddr)
                        e.tagVecBuffer(newData, vecTy.Elem, elemSize)
                        return ""
                case "vec_pop":
                        vecAddr := e.lowerAddr(v.Recv)
                        vecTy := v.Recv.Type()
                        if vecTy == nil || !vecTy.IsVec() {
                                return "undef"
                        }
                        elemTy := e.llvmType(vecTy.Elem)
                        elemSize, _ := llvmTypeSizeAlign(elemTy)
                        if elemSize == 0 {
                                elemSize = 1
                        }
                        dataAddr := e.fresh("vpop.data")
                        e.emitf("%s = getelementptr inbounds { i8*, i64, i64 }, i8* %s, i32 0, i32 0", dataAddr, vecAddr)
                        lenAddr := e.fresh("vpop.len")
                        e.emitf("%s = getelementptr inbounds { i8*, i64, i64 }, i8* %s, i32 0, i32 1", lenAddr, vecAddr)
                        dataVal := e.fresh("vpop.dv")
                        e.emitf("%s = load i8*, i8** %s", dataVal, dataAddr)
                        outSlot := e.fresh("vpop.out")
                        e.emitf("%s = alloca %s", outSlot, elemTy)
                        outCast := e.fresh("vpop.oc")
                        e.emitf("%s = bitcast %s* %s to i8*", outCast, elemTy, outSlot)
                        success := e.fresh("vpop.ok")
                        e.emitf("%s = call i32 @kova_vec_pop(i8* %s, i64* %s, i64 %d, i8* %s)",
                                success, dataVal, lenAddr, elemSize, outCast)
                        reg := e.fresh("vpop.val")
                        e.emitf("%s = load %s, %s* %s", reg, elemTy, elemTy, outSlot)
                        return reg
                case "vec_len":
                        lenReg := e.fresh("vl")
                        e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 1", lenReg, recv)
                        return lenReg
                case "vec_is_empty":
                        lenReg := e.fresh("vie.len")
                        e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 1", lenReg, recv)
                        cmpReg := e.fresh("vie.cmp")
                        e.emitf("%s = icmp eq i64 %s, 0", cmpReg, lenReg)
                        return cmpReg
                case "vec_get":
                        if len(v.Args) == 0 {
                                return "undef"
                        }
                        idx := e.lowerExpr(v.Args[0])
                        // Coerce index to i64 (runtime expects i64)
                        idxTy := v.Args[0].Type()
                        if idxTy != nil && idxTy.IsInteger() && e.llvmType(idxTy) != "i64" {
                                coerced := e.fresh("vg.idx")
                                if idxTy.IsSigned() {
                                        e.emitf("%s = sext %s %s to i64", coerced, e.llvmType(idxTy), idx)
                                } else {
                                        e.emitf("%s = zext %s %s to i64", coerced, e.llvmType(idxTy), idx)
                                }
                                idx = coerced
                        }
                        vecTy := v.Recv.Type()
                        if vecTy == nil || !vecTy.IsVec() {
                                return "undef"
                        }
                        elemTy := e.llvmType(vecTy.Elem)
                        elemSize, _ := llvmTypeSizeAlign(elemTy)
                        if elemSize == 0 {
                                elemSize = 1
                        }
                        dataReg := e.fresh("vg.data")
                        e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 0", dataReg, recv)
                        lenReg := e.fresh("vg.len")
                        e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 1", lenReg, recv)
                        ptrReg := e.fresh("vg.ptr")
                        e.emitf("%s = call i8* @kova_vec_get(i8* %s, i64 %s, i64 %d, i64 %s)",
                                ptrReg, dataReg, lenReg, elemSize, idx)
                        castReg := e.fresh("vg.cast")
                        e.emitf("%s = bitcast i8* %s to %s*", castReg, ptrReg, elemTy)
                        valReg := e.fresh("vg.val")
                        e.emitf("%s = load %s, %s* %s", valReg, elemTy, elemTy, castReg)
                        return valReg
                case "vec_contains":
                        vecTy := v.Recv.Type()
                        if vecTy == nil || !vecTy.IsVec() || len(v.Args) == 0 {
                                return "0"
                        }
                        elemTy := e.llvmType(vecTy.Elem)
                        elemSize, _ := llvmTypeSizeAlign(elemTy)
                        if elemSize == 0 { elemSize = 1 }
                        dataReg := e.fresh("vc.data")
                        e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 0", dataReg, recv)
                        lenReg := e.fresh("vc.len")
                        e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 1", lenReg, recv)
                        elemVal := e.lowerExpr(v.Args[0])
                        elemSlot := e.fresh("vc.elem")
                        e.emitf("%s = alloca %s", elemSlot, elemTy)
                        e.emitf("store %s %s, %s* %s", elemTy, elemVal, elemTy, elemSlot)
                        elemCast := e.fresh("vc.ecast")
                        e.emitf("%s = bitcast %s* %s to i8*", elemCast, elemTy, elemSlot)
                        resultReg := e.fresh("vc.result")
                        e.emitf("%s = call i32 @%s(i8* %s, i64 %s, i64 %d, i8* %s)",
                                resultReg, keyedSymbol("kova_vec_contains", vecTy.Elem), dataReg, lenReg, elemSize, elemCast)
                        breg := e.fresh("vc.bool")
                        e.emitf("%s = icmp ne i32 %s, 0", breg, resultReg)
                        return breg
                case "vec_index_of":
                        vecTy := v.Recv.Type()
                        if vecTy == nil || !vecTy.IsVec() || len(v.Args) == 0 {
                                return "0"
                        }
                        elemTy := e.llvmType(vecTy.Elem)
                        elemSize, _ := llvmTypeSizeAlign(elemTy)
                        if elemSize == 0 { elemSize = 1 }
                        dataReg := e.fresh("vio.data")
                        e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 0", dataReg, recv)
                        lenReg := e.fresh("vio.len")
                        e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 1", lenReg, recv)
                        elemVal := e.lowerExpr(v.Args[0])
                        elemSlot := e.fresh("vio.elem")
                        e.emitf("%s = alloca %s", elemSlot, elemTy)
                        e.emitf("store %s %s, %s* %s", elemTy, elemVal, elemTy, elemSlot)
                        elemCast := e.fresh("vio.ecast")
                        e.emitf("%s = bitcast %s* %s to i8*", elemCast, elemTy, elemSlot)
                        resultReg := e.fresh("vio.result")
                        e.emitf("%s = call i64 @%s(i8* %s, i64 %s, i64 %d, i8* %s)",
                                resultReg, keyedSymbol("kova_vec_index_of", vecTy.Elem), dataReg, lenReg, elemSize, elemCast)
                        return resultReg
                case "vec_first":
                        vecTy := v.Recv.Type()
                        if vecTy == nil || !vecTy.IsVec() {
                                return "undef"
                        }
                        elemTy := e.llvmType(vecTy.Elem)
                        dataReg := e.fresh("vf.data")
                        e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 0", dataReg, recv)
                        lenReg := e.fresh("vf.len")
                        e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 1", lenReg, recv)
                        // Check if len == 0
                        isEmptyReg := e.fresh("vf.empty")
                        e.emitf("%s = icmp eq i64 %s, 0", isEmptyReg, lenReg)
                        // Branch: if empty -> None, else -> Some
                        e.freshId++
                        someLabel := fmt.Sprintf("vf_some%d", e.freshId)
                        e.freshId++
                        noneLabel := fmt.Sprintf("vf_none%d", e.freshId)
                        e.freshId++
                        endLabel := fmt.Sprintf("vf_end%d", e.freshId)
                        e.emitf("br i1 %s, label %%%s, label %%%s", isEmptyReg, noneLabel, someLabel)
                        // Some block: get element at index 0
                        e.newBB(someLabel)
                        castReg := e.fresh("vf.cast")
                        e.emitf("%s = bitcast i8* %s to %s*", castReg, dataReg, elemTy)
                        valReg := e.fresh("vf.val")
                        e.emitf("%s = load %s, %s* %s", valReg, elemTy, elemTy, castReg)
                        // Build Option { i8 1, elemTy val }
                        someReg := e.fresh("vf.some")
                        e.emitf("%s = insertvalue { i8, %s } undef, i8 1, 0", someReg, elemTy)
                        someReg2 := e.fresh("vf.some2")
                        e.emitf("%s = insertvalue { i8, %s } %s, %s %s, 1", someReg2, elemTy, someReg, elemTy, valReg)
                        e.emitf("br label %%%s", endLabel)
                        // None block
                        e.newBB(noneLabel)
                        noneReg := e.fresh("vf.none")
                        e.emitf("%s = insertvalue { i8, %s } undef, i8 0, 0", noneReg, elemTy)
                        noneReg2 := e.fresh("vf.none2")
                        e.emitf("%s = insertvalue { i8, %s } %s, %s zeroinitializer, 1", noneReg2, elemTy, noneReg, elemTy)
                        e.emitf("br label %%%s", endLabel)
                        // End: phi
                        e.newBB(endLabel)
                        phiReg := e.fresh("vf.phi")
                        e.emitf("%s = phi { i8, %s } [ %s, %%%s ], [ %s, %%%s ]",
                                phiReg, elemTy, someReg2, someLabel, noneReg2, noneLabel)
                        return phiReg
                case "vec_last":
                        vecTy := v.Recv.Type()
                        if vecTy == nil || !vecTy.IsVec() {
                                return "undef"
                        }
                        elemTy := e.llvmType(vecTy.Elem)
                        dataReg := e.fresh("vl.data")
                        e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 0", dataReg, recv)
                        lenReg := e.fresh("vl.len")
                        e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 1", lenReg, recv)
                        isEmptyReg := e.fresh("vl.empty")
                        e.emitf("%s = icmp eq i64 %s, 0", isEmptyReg, lenReg)
                        e.freshId++
                        someLabel := fmt.Sprintf("vl_some%d", e.freshId)
                        e.freshId++
                        noneLabel := fmt.Sprintf("vl_none%d", e.freshId)
                        e.freshId++
                        endLabel := fmt.Sprintf("vl_end%d", e.freshId)
                        e.emitf("br i1 %s, label %%%s, label %%%s", isEmptyReg, noneLabel, someLabel)
                        // Some block: get element at index len-1
                        e.newBB(someLabel)
                        lastIdx := e.fresh("vl.idx")
                        e.emitf("%s = sub i64 %s, 1", lastIdx, lenReg)
                        elemSize, _ := llvmTypeSizeAlign(elemTy)
                        if elemSize == 0 { elemSize = 1 }
                        ptrReg := e.fresh("vl.ptr")
                        e.emitf("%s = call i8* @kova_vec_get(i8* %s, i64 %s, i64 %d, i64 %s)",
                                ptrReg, dataReg, lenReg, elemSize, lastIdx)
                        castReg := e.fresh("vl.cast")
                        e.emitf("%s = bitcast i8* %s to %s*", castReg, ptrReg, elemTy)
                        valReg := e.fresh("vl.val")
                        e.emitf("%s = load %s, %s* %s", valReg, elemTy, elemTy, castReg)
                        someReg := e.fresh("vl.some")
                        e.emitf("%s = insertvalue { i8, %s } undef, i8 1, 0", someReg, elemTy)
                        someReg2 := e.fresh("vl.some2")
                        e.emitf("%s = insertvalue { i8, %s } %s, %s %s, 1", someReg2, elemTy, someReg, elemTy, valReg)
                        e.emitf("br label %%%s", endLabel)
                        // None block
                        e.newBB(noneLabel)
                        noneReg := e.fresh("vl.none")
                        e.emitf("%s = insertvalue { i8, %s } undef, i8 0, 0", noneReg, elemTy)
                        noneReg2 := e.fresh("vl.none2")
                        e.emitf("%s = insertvalue { i8, %s } %s, %s zeroinitializer, 1", noneReg2, elemTy, noneReg, elemTy)
                        e.emitf("br label %%%s", endLabel)
                        // End: phi
                        e.newBB(endLabel)
                        phiReg := e.fresh("vl.phi")
                        e.emitf("%s = phi { i8, %s } [ %s, %%%s ], [ %s, %%%s ]",
                                phiReg, elemTy, someReg2, someLabel, noneReg2, noneLabel)
                        return phiReg
                case "vec_map":
                        // v.map(|x: T| U) -> Vec<U>
                        // 1. Allocate result Vec<U> = { null, 0, 0 }.
                        // 2. Loop over input: for each element, call closure(elem) -> U, push to result.
                        // 3. Return result Vec<U>.
                        recvVal := recv
                        recvTy := v.Recv.Type()
                        if recvTy == nil || !recvTy.IsVec() {
                                return "undef"
                        }
                        if len(v.Args) < 1 {
                                return "undef"
                        }
                        inElemTy := recvTy.Elem
                        outElemTy := v.Ty.Elem
                        inElemLL := e.llvmType(inElemTy)
                        outElemLL := e.llvmType(outElemTy)
                        inElemSize, _ := llvmTypeSizeAlign(inElemLL)
                        if inElemSize == 0 {
                                inElemSize = 1
                        }
                        outElemSize, _ := llvmTypeSizeAlign(outElemLL)
                        if outElemSize == 0 {
                                outElemSize = 1
                        }
                        // Lower the closure value once (outside the loop).
                        closureVal := e.lowerExpr(v.Args[0])
                        closureTy := v.Args[0].Type()
                        // Allocate result vec slot.
                        resVecSlot := e.fresh("vm.res")
                        e.emitf("%s = alloca { i8*, i64, i64 }", resVecSlot)
                        // Initialize: ptr=null, len=0, cap=0.
                        rpd := e.fresh("vm.rpd")
                        e.emitf("%s = getelementptr inbounds { i8*, i64, i64 }, { i8*, i64, i64 }* %s, i32 0, i32 0", rpd, resVecSlot)
                        e.emitf("store i8* null, i8** %s", rpd)
                        rld := e.fresh("vm.rld")
                        e.emitf("%s = getelementptr inbounds { i8*, i64, i64 }, { i8*, i64, i64 }* %s, i32 0, i32 1", rld, resVecSlot)
                        e.emitf("store i64 0, i64* %s", rld)
                        rcd := e.fresh("vm.rcd")
                        e.emitf("%s = getelementptr inbounds { i8*, i64, i64 }, { i8*, i64, i64 }* %s, i32 0, i32 2", rcd, resVecSlot)
                        e.emitf("store i64 0, i64* %s", rcd)
                        // Extract input vec data/len.
                        inData := e.fresh("vm.ind")
                        e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 0", inData, recvVal)
                        inLen := e.fresh("vm.inl")
                        e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 1", inLen, recvVal)
                        // Loop: i = 0; while i < inLen { ... i++ }.
                        iSlot := e.fresh("vm.i")
                        e.emitf("%s = alloca i64", iSlot)
                        e.emitf("store i64 0, i64* %s", iSlot)
                        condLabel := fmt.Sprintf("vm_cond%d", e.freshId)
                        bodyLabel := fmt.Sprintf("vm_body%d", e.freshId)
                        endLabel := fmt.Sprintf("vm_end%d", e.freshId)
                        e.freshId++
                        e.emitf("br label %%%s", condLabel)
                        e.newBB(condLabel)
                        iReg := e.fresh("vm.ir")
                        e.emitf("%s = load i64, i64* %s", iReg, iSlot)
                        cmpReg := e.fresh("vm.cmp")
                        e.emitf("%s = icmp slt i64 %s, %s", cmpReg, iReg, inLen)
                        e.emitf("br i1 %s, label %%%s, label %%%s", cmpReg, bodyLabel, endLabel)
                        e.newBB(bodyLabel)
                        // Load input element.
                        elemPtr := e.fresh("vm.ep")
                        e.emitf("%s = getelementptr inbounds %s, %s* %s, i64 %s",
                                elemPtr, inElemLL, inElemLL, inData, iReg)
                        elemVal := e.fresh("vm.ev")
                        e.emitf("%s = load %s, %s* %s", elemVal, inElemLL, inElemLL, elemPtr)
                        // Call the closure with elemVal.
                        callRes := e.emitClosureCall(closureVal, closureTy, []string{elemVal}, []*sema.Type{inElemTy}, outElemTy)
                        // The result buffer owns the mapped element.
                        e.retainStore(callRes, outElemTy, false)
                        // Push callRes to result vec.
                        pushSlot := e.fresh("vm.psh")
                        e.emitf("%s = alloca %s", pushSlot, outElemLL)
                        e.emitf("store %s %s, %s* %s", outElemLL, callRes, outElemLL, pushSlot)
                        pushCast := e.fresh("vm.pc")
                        e.emitf("%s = bitcast %s* %s to i8*", pushCast, outElemLL, pushSlot)
                        rdVal := e.fresh("vm.rdv")
                        e.emitf("%s = load i8*, i8** %s", rdVal, rpd)
                        newRd := e.fresh("vm.nrd")
                        e.emitf("%s = call i8* @kova_vec_push(i8* %s, i64* %s, i64* %s, i64 %d, i8* %s)",
                                newRd, rdVal, rld, rcd, outElemSize, pushCast)
                        e.emitf("store i8* %s, i8** %s", newRd, rpd)
                        e.tagVecBuffer(newRd, outElemTy, outElemSize)
                        // i = i + 1.
                        oneReg := e.fresh("vm.one")
                        e.emitf("%s = add i64 %s, 1", oneReg, iReg)
                        e.emitf("store i64 %s, i64* %s", oneReg, iSlot)
                        e.emitf("br label %%%s", condLabel)
                        e.newBB(endLabel)
                        // Load and return the result vec.
                        resVec := e.fresh("vm.resv")
                        e.emitf("%s = load { i8*, i64, i64 }, { i8*, i64, i64 }* %s", resVec, resVecSlot)
                        return resVec
                case "vec_filter":
                        // v.filter(|x: T| bool) -> Vec<T>
                        recvVal := recv
                        recvTy := v.Recv.Type()
                        if recvTy == nil || !recvTy.IsVec() {
                                return "undef"
                        }
                        if len(v.Args) < 1 {
                                return "undef"
                        }
                        inElemTy := recvTy.Elem
                        inElemLL := e.llvmType(inElemTy)
                        inElemSize, _ := llvmTypeSizeAlign(inElemLL)
                        if inElemSize == 0 {
                                inElemSize = 1
                        }
                        closureVal := e.lowerExpr(v.Args[0])
                        closureTy := v.Args[0].Type()
                        // Allocate result vec slot.
                        resVecSlot := e.fresh("vf.res")
                        e.emitf("%s = alloca { i8*, i64, i64 }", resVecSlot)
                        rpd := e.fresh("vf.rpd")
                        e.emitf("%s = getelementptr inbounds { i8*, i64, i64 }, { i8*, i64, i64 }* %s, i32 0, i32 0", rpd, resVecSlot)
                        e.emitf("store i8* null, i8** %s", rpd)
                        rld := e.fresh("vf.rld")
                        e.emitf("%s = getelementptr inbounds { i8*, i64, i64 }, { i8*, i64, i64 }* %s, i32 0, i32 1", rld, resVecSlot)
                        e.emitf("store i64 0, i64* %s", rld)
                        rcd := e.fresh("vf.rcd")
                        e.emitf("%s = getelementptr inbounds { i8*, i64, i64 }, { i8*, i64, i64 }* %s, i32 0, i32 2", rcd, resVecSlot)
                        e.emitf("store i64 0, i64* %s", rcd)
                        inData := e.fresh("vf.ind")
                        e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 0", inData, recvVal)
                        inLen := e.fresh("vf.inl")
                        e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 1", inLen, recvVal)
                        iSlot := e.fresh("vf.i")
                        e.emitf("%s = alloca i64", iSlot)
                        e.emitf("store i64 0, i64* %s", iSlot)
                        condLabel := fmt.Sprintf("vf_cond%d", e.freshId)
                        bodyLabel := fmt.Sprintf("vf_body%d", e.freshId)
                        keepLabel := fmt.Sprintf("vf_keep%d", e.freshId)
                        incLabel := fmt.Sprintf("vf_inc%d", e.freshId)
                        endLabel := fmt.Sprintf("vf_end%d", e.freshId)
                        e.freshId++
                        e.emitf("br label %%%s", condLabel)
                        e.newBB(condLabel)
                        iReg := e.fresh("vf.ir")
                        e.emitf("%s = load i64, i64* %s", iReg, iSlot)
                        cmpReg := e.fresh("vf.cmp")
                        e.emitf("%s = icmp slt i64 %s, %s", cmpReg, iReg, inLen)
                        e.emitf("br i1 %s, label %%%s, label %%%s", cmpReg, bodyLabel, endLabel)
                        e.newBB(bodyLabel)
                        elemPtr := e.fresh("vf.ep")
                        e.emitf("%s = getelementptr inbounds %s, %s* %s, i64 %s",
                                elemPtr, inElemLL, inElemLL, inData, iReg)
                        elemVal := e.fresh("vf.ev")
                        e.emitf("%s = load %s, %s* %s", elemVal, inElemLL, inElemLL, elemPtr)
                        predVal := e.emitClosureCall(closureVal, closureTy, []string{elemVal}, []*sema.Type{inElemTy}, e.prog.Types.Bool)
                        // The result buffer owns the element it keeps.
                        e.retainStore(elemVal, inElemTy, false)
                        // If predVal (i1) is true, push elemVal to result, else skip.
                        keepCmp := e.fresh("vf.kc")
                        e.emitf("%s = icmp ne i1 %s, 0", keepCmp, predVal)
                        e.emitf("br i1 %s, label %%%s, label %%%s", keepCmp, keepLabel, incLabel)
                        e.newBB(keepLabel)
                        pushSlot := e.fresh("vf.psh")
                        e.emitf("%s = alloca %s", pushSlot, inElemLL)
                        e.emitf("store %s %s, %s* %s", inElemLL, elemVal, inElemLL, pushSlot)
                        pushCast := e.fresh("vf.pc")
                        e.emitf("%s = bitcast %s* %s to i8*", pushCast, inElemLL, pushSlot)
                        rdVal := e.fresh("vf.rdv")
                        e.emitf("%s = load i8*, i8** %s", rdVal, rpd)
                        newRd := e.fresh("vf.nrd")
                        e.emitf("%s = call i8* @kova_vec_push(i8* %s, i64* %s, i64* %s, i64 %d, i8* %s)",
                                newRd, rdVal, rld, rcd, inElemSize, pushCast)
                        e.emitf("store i8* %s, i8** %s", newRd, rpd)
                        e.tagVecBuffer(newRd, inElemTy, inElemSize)
                        e.emitf("br label %%%s", incLabel)
                        e.newBB(incLabel)
                        oneReg := e.fresh("vf.one")
                        e.emitf("%s = add i64 %s, 1", oneReg, iReg)
                        e.emitf("store i64 %s, i64* %s", oneReg, iSlot)
                        e.emitf("br label %%%s", condLabel)
                        e.newBB(endLabel)
                        resVec := e.fresh("vf.resv")
                        e.emitf("%s = load { i8*, i64, i64 }, { i8*, i64, i64 }* %s", resVec, resVecSlot)
                        return resVec
                case "vec_fold":
                        // v.fold(init: A, |acc: A, x: T| A) -> A
                        recvVal := recv
                        recvTy := v.Recv.Type()
                        if recvTy == nil || !recvTy.IsVec() || len(v.Args) < 2 {
                                return "undef"
                        }
                        inElemTy := recvTy.Elem
                        inElemLL := e.llvmType(inElemTy)
                        accTy := v.Ty
                        accLL := e.llvmType(accTy)
                        closureVal := e.lowerExpr(v.Args[1])
                        closureTy := v.Args[1].Type()
                        // Initialize accumulator slot with init.
                        initVal := e.lowerExpr(v.Args[0])
                        accSlot := e.fresh("vf.acc")
                        e.emitf("%s = alloca %s", accSlot, accLL)
                        e.emitf("store %s %s, %s* %s", accLL, initVal, accLL, accSlot)
                        inData := e.fresh("vfold.ind")
                        e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 0", inData, recvVal)
                        inLen := e.fresh("vfold.inl")
                        e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 1", inLen, recvVal)
                        iSlot := e.fresh("vfold.i")
                        e.emitf("%s = alloca i64", iSlot)
                        e.emitf("store i64 0, i64* %s", iSlot)
                        condLabel := fmt.Sprintf("vfold_cond%d", e.freshId)
                        bodyLabel := fmt.Sprintf("vfold_body%d", e.freshId)
                        endLabel := fmt.Sprintf("vfold_end%d", e.freshId)
                        e.freshId++
                        e.emitf("br label %%%s", condLabel)
                        e.newBB(condLabel)
                        iReg := e.fresh("vfold.ir")
                        e.emitf("%s = load i64, i64* %s", iReg, iSlot)
                        cmpReg := e.fresh("vfold.cmp")
                        e.emitf("%s = icmp slt i64 %s, %s", cmpReg, iReg, inLen)
                        e.emitf("br i1 %s, label %%%s, label %%%s", cmpReg, bodyLabel, endLabel)
                        e.newBB(bodyLabel)
                        elemPtr := e.fresh("vfold.ep")
                        e.emitf("%s = getelementptr inbounds %s, %s* %s, i64 %s",
                                elemPtr, inElemLL, inElemLL, inData, iReg)
                        elemVal := e.fresh("vfold.ev")
                        e.emitf("%s = load %s, %s* %s", elemVal, inElemLL, inElemLL, elemPtr)
                        accVal := e.fresh("vfold.av")
                        e.emitf("%s = load %s, %s* %s", accVal, accLL, accLL, accSlot)
                        newAcc := e.emitClosureCall(closureVal, closureTy,
                                []string{accVal, elemVal},
                                []*sema.Type{accTy, inElemTy}, accTy)
                        e.emitf("store %s %s, %s* %s", accLL, newAcc, accLL, accSlot)
                        oneReg := e.fresh("vfold.one")
                        e.emitf("%s = add i64 %s, 1", oneReg, iReg)
                        e.emitf("store i64 %s, i64* %s", oneReg, iSlot)
                        e.emitf("br label %%%s", condLabel)
                        e.newBB(endLabel)
                        finalAcc := e.fresh("vfold.fin")
                        e.emitf("%s = load %s, %s* %s", finalAcc, accLL, accLL, accSlot)
                        return finalAcc
                case "string_push_str":
                        // s.push_str(other) — concatenate other onto s
                        strAddr := e.lowerAddr(v.Recv)
                        if len(v.Args) < 1 {
                                return "undef"
                        }
                        otherVal := e.lowerExpr(v.Args[0])
                        otherTy := v.Args[0].Type()
                        if otherTy == nil {
                                return "undef"
                        }
                        // Extract other's ptr and len
                        otherPtr := e.fresh("sps.op")
                        e.emitf("%s = extractvalue %s %s, 0", otherPtr, e.llvmType(otherTy), otherVal)
                        otherLen := e.fresh("sps.ol")
                        e.emitf("%s = extractvalue %s %s, 1", otherLen, e.llvmType(otherTy), otherVal)
                        // Get s's current ptr/len
                        sPtrAddr := e.fresh("sps.sp")
                        e.emitf("%s = getelementptr inbounds { i8*, i64, i64 }, i8* %s, i32 0, i32 0", sPtrAddr, strAddr)
                        sLenAddr := e.fresh("sps.sl")
                        e.emitf("%s = getelementptr inbounds { i8*, i64, i64 }, i8* %s, i32 0, i32 1", sLenAddr, strAddr)
                        sCapAddr := e.fresh("sps.sc")
                        e.emitf("%s = getelementptr inbounds { i8*, i64, i64 }, i8* %s, i32 0, i32 2", sCapAddr, strAddr)
                        sPtrVal := e.fresh("sps.spv")
                        e.emitf("%s = load i8*, i8** %s", sPtrVal, sPtrAddr)
                        sLenVal := e.fresh("sps.slv")
                        e.emitf("%s = load i64, i64* %s", sLenVal, sLenAddr)
                        sCapVal := e.fresh("sps.scv")
                        e.emitf("%s = load i64, i64* %s", sCapVal, sCapAddr)
                        // Call kova_str_concat (allocates new buffer)
                        newPtr := e.fresh("sps.np")
                        e.emitf("%s = call i8* @kova_str_concat(i8* %s, i64 %s, i8* %s, i64 %s)",
                                newPtr, sPtrVal, sLenVal, otherPtr, otherLen)
                        newLen := e.fresh("sps.nl")
                        e.emitf("%s = add i64 %s, %s", newLen, sLenVal, otherLen)
                        // Store back
                        e.emitf("store i8* %s, i8** %s", newPtr, sPtrAddr)
                        e.emitf("store i64 %s, i64* %s", newLen, sLenAddr)
                        e.emitf("store i64 %s, i64* %s", newLen, sCapAddr)
                        return ""
                case "string_len":
                        strVal := recv
                        recvTy := v.Recv.Type()
                        lenReg := e.fresh("sl")
                        if recvTy != nil && recvTy.Kind == sema.TypeString {
                                e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 1", lenReg, strVal)
                        } else {
                                e.emitf("%s = extractvalue { i8*, i64 } %s, 1", lenReg, strVal)
                        }
                        return lenReg
                case "string_is_empty":
                        strVal := recv
                        recvTy := v.Recv.Type()
                        lenReg := e.fresh("sie")
                        if recvTy != nil && recvTy.Kind == sema.TypeString {
                                e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 1", lenReg, strVal)
                        } else {
                                e.emitf("%s = extractvalue { i8*, i64 } %s, 1", lenReg, strVal)
                        }
                        cmpReg := e.fresh("sie.cmp")
                        e.emitf("%s = icmp eq i64 %s, 0", cmpReg, lenReg)
                        return cmpReg
                case "string_starts_with":
                        recvVal := recv
                        argVal := e.lowerExpr(v.Args[0])
                        sp, sl := e.extractStrPtrLenFromExpr(recvVal, v.Recv)
                        pp, pl := e.extractStrPtrLenFromExpr(argVal, v.Args[0])
                        reg := e.fresh("ssw")
                        e.emitf("%s = call i32 @kova_str_starts_with(i8* %s, i64 %s, i8* %s, i64 %s)", reg, sp, sl, pp, pl)
                        breg := e.fresh("ssw.b")
                        e.emitf("%s = icmp ne i32 %s, 0", breg, reg)
                        return breg
                case "string_ends_with":
                        recvVal := recv
                        argVal := e.lowerExpr(v.Args[0])
                        sp, sl := e.extractStrPtrLenFromExpr(recvVal, v.Recv)
                        pp, pl := e.extractStrPtrLenFromExpr(argVal, v.Args[0])
                        reg := e.fresh("sew")
                        e.emitf("%s = call i32 @kova_str_ends_with(i8* %s, i64 %s, i8* %s, i64 %s)", reg, sp, sl, pp, pl)
                        breg := e.fresh("sew.b")
                        e.emitf("%s = icmp ne i32 %s, 0", breg, reg)
                        return breg
                case "string_contains":
                        recvVal := recv
                        argVal := e.lowerExpr(v.Args[0])
                        sp, sl := e.extractStrPtrLenFromExpr(recvVal, v.Recv)
                        pp, pl := e.extractStrPtrLenFromExpr(argVal, v.Args[0])
                        reg := e.fresh("sct")
                        e.emitf("%s = call i32 @kova_str_contains(i8* %s, i64 %s, i8* %s, i64 %s)", reg, sp, sl, pp, pl)
                        breg := e.fresh("sct.b")
                        e.emitf("%s = icmp ne i32 %s, 0", breg, reg)
                        return breg
                case "string_find":
                        recvVal := recv
                        argVal := e.lowerExpr(v.Args[0])
                        sp, sl := e.extractStrPtrLenFromExpr(recvVal, v.Recv)
                        pp, pl := e.extractStrPtrLenFromExpr(argVal, v.Args[0])
                        reg := e.fresh("sfd")
                        e.emitf("%s = call i64 @kova_str_find(i8* %s, i64 %s, i8* %s, i64 %s)", reg, sp, sl, pp, pl)
                        return reg
                case "string_eq":
                        recvVal := recv
                        argVal := e.lowerExpr(v.Args[0])
                        sp, sl := e.extractStrPtrLenFromExpr(recvVal, v.Recv)
                        pp, pl := e.extractStrPtrLenFromExpr(argVal, v.Args[0])
                        reg := e.fresh("seq")
                        e.emitf("%s = call i32 @kova_str_eq(i8* %s, i64 %s, i8* %s, i64 %s)", reg, sp, sl, pp, pl)
                        breg := e.fresh("seq.b")
                        e.emitf("%s = icmp ne i32 %s, 0", breg, reg)
                        return breg
                case "string_trim":
                        recvVal := recv
                        sp, sl := e.extractStrPtrLenFromExpr(recvVal, v.Recv)
                        startOff := e.fresh("str.start")
                        e.emitf("%s = call i64 @kova_str_trim_start(i8* %s, i64 %s)", startOff, sp, sl)
                        adjPtr := e.fresh("str.ptr")
                        e.emitf("%s = getelementptr i8, i8* %s, i64 %s", adjPtr, sp, startOff)
                        adjLen := e.fresh("str.len1")
                        e.emitf("%s = sub i64 %s, %s", adjLen, sl, startOff)
                        endLen := e.fresh("str.len2")
                        e.emitf("%s = call i64 @kova_str_trim_end(i8* %s, i64 %s)", endLen, adjPtr, adjLen)
                        return e.buildString(adjPtr, endLen)
                case "string_trim_start":
                        recvVal := recv
                        sp, sl := e.extractStrPtrLenFromExpr(recvVal, v.Recv)
                        startOff := e.fresh("sts.off")
                        e.emitf("%s = call i64 @kova_str_trim_start(i8* %s, i64 %s)", startOff, sp, sl)
                        adjPtr := e.fresh("sts.ptr")
                        e.emitf("%s = getelementptr i8, i8* %s, i64 %s", adjPtr, sp, startOff)
                        adjLen := e.fresh("sts.len")
                        e.emitf("%s = sub i64 %s, %s", adjLen, sl, startOff)
                        return e.buildString(adjPtr, adjLen)
                case "string_trim_end":
                        recvVal := recv
                        sp, sl := e.extractStrPtrLenFromExpr(recvVal, v.Recv)
                        endLen := e.fresh("ste.len")
                        e.emitf("%s = call i64 @kova_str_trim_end(i8* %s, i64 %s)", endLen, sp, sl)
                        return e.buildString(sp, endLen)
                case "string_to_lower":
                        recvVal := recv
                        sp, sl := e.extractStrPtrLenFromExpr(recvVal, v.Recv)
                        ptrReg := e.fresh("stl")
                        e.emitf("%s = call i8* @kova_str_to_lower(i8* %s, i64 %s)", ptrReg, sp, sl)
                        return e.buildString(ptrReg, sl)
                case "string_to_upper":
                        recvVal := recv
                        sp, sl := e.extractStrPtrLenFromExpr(recvVal, v.Recv)
                        ptrReg := e.fresh("stu")
                        e.emitf("%s = call i8* @kova_str_to_upper(i8* %s, i64 %s)", ptrReg, sp, sl)
                        return e.buildString(ptrReg, sl)
                case "string_replace":
                        recvVal := recv
                        oldVal := e.lowerExpr(v.Args[0])
                        newVal := e.lowerExpr(v.Args[1])
                        sp, sl := e.extractStrPtrLenFromExpr(recvVal, v.Recv)
                        op, ol := e.extractStrPtrLenFromExpr(oldVal, v.Args[0])
                        np, nl := e.extractStrPtrLenFromExpr(newVal, v.Args[1])
                        ptrReg := e.fresh("srp")
                        e.emitf("%s = call i8* @kova_str_replace(i8* %s, i64 %s, i8* %s, i64 %s, i8* %s, i64 %s)",
                                ptrReg, sp, sl, op, ol, np, nl)
                        newLenReg := e.fresh("srp.len")
                        e.emitf("%s = call i64 @strlen(i8* %s)", newLenReg, ptrReg)
                        return e.buildString(ptrReg, newLenReg)
                case "string_repeat":
                        recvVal := recv
                        nVal := e.lowerExpr(v.Args[0])
                        sp, sl := e.extractStrPtrLenFromExpr(recvVal, v.Recv)
                        ptrReg := e.fresh("srp")
                        e.emitf("%s = call i8* @kova_str_repeat(i8* %s, i64 %s, i64 %s)", ptrReg, sp, sl, nVal)
                        newLenReg := e.fresh("srp.len")
                        e.emitf("%s = call i64 @strlen(i8* %s)", newLenReg, ptrReg)
                        return e.buildString(ptrReg, newLenReg)
                case "string_split":
                        recvVal := recv
                        dVal := e.lowerExpr(v.Args[0])
                        sp, sl := e.extractStrPtrLenFromExpr(recvVal, v.Recv)
                        dp, dl := e.extractStrPtrLenFromExpr(dVal, v.Args[0])
                        resReg := e.fresh("ssp")
                        e.emitf("%s = call { i8*, i64 } @kova_str_split(i8* %s, i64 %s, i8* %s, i64 %s)",
                                resReg, sp, sl, dp, dl)
                        partsPtr := e.fresh("ssp.ptr")
                        e.emitf("%s = extractvalue { i8*, i64 } %s, 0", partsPtr, resReg)
                        countReg := e.fresh("ssp.cnt")
                        e.emitf("%s = extractvalue { i8*, i64 } %s, 1", countReg, resReg)
                        vecReg := e.fresh("ssp.vec")
                        e.emitf("%s = insertvalue { i8*, i64, i64 } undef, i8* %s, 0", vecReg, partsPtr)
                        vecReg2 := e.fresh("ssp.vec2")
                        e.emitf("%s = insertvalue { i8*, i64, i64 } %s, i64 %s, 1", vecReg2, vecReg, countReg)
                        vecReg3 := e.fresh("ssp.vec3")
                        e.emitf("%s = insertvalue { i8*, i64, i64 } %s, i64 %s, 2", vecReg3, vecReg2, countReg)
                        return vecReg3
                case "string_byte_at":
                        // text.byte_at(index) -> u8
                        recvVal := recv
                        idxVal := e.lowerExpr(v.Args[0])
                        sp, _ := e.extractStrPtrLenFromExpr(recvVal, v.Recv)
                        ptrReg := e.fresh("sba.ptr")
                        e.emitf("%s = getelementptr inbounds i8, i8* %s, i64 %s", ptrReg, sp, idxVal)
                        reg := e.fresh("sba.val")
                        e.emitf("%s = load i8, i8* %s", reg, ptrReg)
                        return reg
                case "string_len_bytes":
                        // text.len_bytes() -> i64
                        recvVal := recv
                        _, sl := e.extractStrPtrLenFromExpr(recvVal, v.Recv)
                        return sl
                case "string_as_bytes":
                        // text.as_bytes() -> &str (same pointer+len, just different view)
                        // Returns the &str view of the string's bytes.
                        recvVal := recv
                        sp, sl := e.extractStrPtrLenFromExpr(recvVal, v.Recv)
                        strReg := e.fresh("sab")
                        e.emitf("%s = insertvalue { i8*, i64 } undef, i8* %s, 0", strReg, sp)
                        strReg2 := e.fresh("sab2")
                        e.emitf("%s = insertvalue { i8*, i64 } %s, i64 %s, 1", strReg2, strReg, sl)
                        return strReg2
                case "string_is_ascii":
                        // text.is_ascii() -> bool
                        // Calls the runtime helper kova_str_is_ascii(ptr, len), which
                        // returns 1 if every byte in [ptr, ptr+len) is in 0x00..0x7F,
                        // 0 otherwise. Empty strings are ASCII.
                        recvVal := recv
                        sp, sl := e.extractStrPtrLenFromExpr(recvVal, v.Recv)
                        reg := e.fresh("sia")
                        e.emitf("%s = call i32 @kova_str_is_ascii(i8* %s, i64 %s)", reg, sp, sl)
                        // Convert i32 -> i1 for bool semantics.
                        breg := e.fresh("sia.b")
                        e.emitf("%s = icmp ne i32 %s, 0", breg, reg)
                        // Return as i1 (bool); the emitter treats bool values as i1.
                        return breg
                case "string_bytes_eq":
                        // text.bytes_eq(other) -> bool
                        recvVal := recv
                        argVal := e.lowerExpr(v.Args[0])
                        sp, sl := e.extractStrPtrLenFromExpr(recvVal, v.Recv)
                        pp, pl := e.extractStrPtrLenFromExpr(argVal, v.Args[0])
                        reg := e.fresh("sbeq")
                        e.emitf("%s = call i32 @kova_bytes_eq(i8* %s, i64 %s, i8* %s, i64 %s)", reg, sp, sl, pp, pl)
                        breg := e.fresh("sbeq.b")
                        e.emitf("%s = icmp ne i32 %s, 0", breg, reg)
                        return breg
                case "string_find_byte":
                        // text.find_byte(val) -> i64
                        recvVal := recv
                        valVal := e.lowerExpr(v.Args[0])
                        sp, sl := e.extractStrPtrLenFromExpr(recvVal, v.Recv)
                        reg := e.fresh("sfb")
                        e.emitf("%s = call i64 @kova_bytes_find_byte(i8* %s, i64 %s, i32 %s)", reg, sp, sl, valVal)
                        return reg
                case "string_count_byte":
                        // text.count_byte(val) -> i64
                        recvVal := recv
                        valVal := e.lowerExpr(v.Args[0])
                        sp, sl := e.extractStrPtrLenFromExpr(recvVal, v.Recv)
                        reg := e.fresh("scb")
                        e.emitf("%s = call i64 @kova_bytes_count_byte(i8* %s, i64 %s, i32 %s)", reg, sp, sl, valVal)
                        return reg
                case "string_is_valid_utf8":
                        // text.is_valid_utf8() -> bool
                        // Calls kova_is_valid_utf8(ptr, len). For a value already
                        // typed String/&str the result is normally true, but the
                        // API is provided so users can validate bytes from
                        // external sources stored as &str.
                        recvVal := recv
                        sp, sl := e.extractStrPtrLenFromExpr(recvVal, v.Recv)
                        reg := e.fresh("ivu")
                        e.emitf("%s = call i32 @kova_is_valid_utf8(i8* %s, i64 %s)", reg, sp, sl)
                        breg := e.fresh("ivu.b")
                        e.emitf("%s = icmp ne i32 %s, 0", breg, reg)
                        return breg
                case "string_chars":
                        // text.chars() -> &str (identity view).
                        // Returns the receiver value as-is. The for-loop emitter
                        // handles UTF-8 decoding when iterating over a &str/String.
                        return recv
                case "string_concat":
                        // text.concat(other) -> String
                        // Uses kova_str_concat to concatenate the two strings
                        recvVal := recv
                        otherVal := e.lowerExpr(v.Args[0])
                        sp, sl := e.extractStrPtrLenFromExpr(recvVal, v.Recv)
                        op, ol := e.extractStrPtrLenFromExpr(otherVal, v.Args[0])
                        ptrReg := e.fresh("sc")
                        e.emitf("%s = call i8* @kova_str_concat(i8* %s, i64 %s, i8* %s, i64 %s)", ptrReg, sp, sl, op, ol)
                        // Total length = sl + ol
                        totalLen := e.fresh("sc.len")
                        e.emitf("%s = add i64 %s, %s", totalLen, sl, ol)
                        return e.buildString(ptrReg, totalLen)
                case "string_strip_prefix":
                        // text.strip_prefix(prefix) -> String
                        // If text starts with prefix, returns the remaining part.
                        // Otherwise returns the original text.
                        recvVal := recv
                        argVal := e.lowerExpr(v.Args[0])
                        sp, sl := e.extractStrPtrLenFromExpr(recvVal, v.Recv)
                        pp, pl := e.extractStrPtrLenFromExpr(argVal, v.Args[0])
                        // Check starts_with
                        swReg := e.fresh("ssp.sw")
                        e.emitf("%s = call i32 @kova_str_starts_with(i8* %s, i64 %s, i8* %s, i64 %s)", swReg, sp, sl, pp, pl)
                        swBool := e.fresh("ssp.b")
                        e.emitf("%s = icmp ne i32 %s, 0", swBool, swReg)
                        e.freshId++
                        stripLabel := fmt.Sprintf("ssp_strip%d", e.freshId)
                        e.freshId++
                        keepLabel := fmt.Sprintf("ssp_keep%d", e.freshId)
                        e.freshId++
                        endLabel := fmt.Sprintf("ssp_end%d", e.freshId)
                        e.emitf("br i1 %s, label %%%s, label %%%s", swBool, stripLabel, keepLabel)
                        // Strip block: return text[prefix_len..]
                        e.newBB(stripLabel)
                        newPtr := e.fresh("ssp.ptr")
                        e.emitf("%s = getelementptr inbounds i8, i8* %s, i64 %s", newPtr, sp, pl)
                        newLen := e.fresh("ssp.len")
                        e.emitf("%s = sub i64 %s, %s", newLen, sl, pl)
                        stripResult := e.buildString(newPtr, newLen)
                        e.emitf("br label %%%s", endLabel)
                        // Keep block: return original text
                        e.newBB(keepLabel)
                        keepResult := e.buildString(sp, sl)
                        e.emitf("br label %%%s", endLabel)
                        // End: phi
                        e.newBB(endLabel)
                        phiReg := e.fresh("ssp.phi")
                        e.emitf("%s = phi { i8*, i64, i64 } [ %s, %%%s ], [ %s, %%%s ]",
                                phiReg, stripResult, stripLabel, keepResult, keepLabel)
                        return phiReg
                case "string_strip_suffix":
                        // text.strip_suffix(suffix) -> String
                        // If text ends with suffix, returns the part before it.
                        // Otherwise returns the original text.
                        recvVal := recv
                        argVal := e.lowerExpr(v.Args[0])
                        sp, sl := e.extractStrPtrLenFromExpr(recvVal, v.Recv)
                        pp, pl := e.extractStrPtrLenFromExpr(argVal, v.Args[0])
                        // Check ends_with
                        ewReg := e.fresh("sse.ew")
                        e.emitf("%s = call i32 @kova_str_ends_with(i8* %s, i64 %s, i8* %s, i64 %s)", ewReg, sp, sl, pp, pl)
                        ewBool := e.fresh("sse.b")
                        e.emitf("%s = icmp ne i32 %s, 0", ewBool, ewReg)
                        e.freshId++
                        stripLabel := fmt.Sprintf("sse_strip%d", e.freshId)
                        e.freshId++
                        keepLabel := fmt.Sprintf("sse_keep%d", e.freshId)
                        e.freshId++
                        endLabel := fmt.Sprintf("sse_end%d", e.freshId)
                        e.emitf("br i1 %s, label %%%s, label %%%s", ewBool, stripLabel, keepLabel)
                        // Strip block: return text[0..len-suffix_len]
                        e.newBB(stripLabel)
                        newLen := e.fresh("sse.len")
                        e.emitf("%s = sub i64 %s, %s", newLen, sl, pl)
                        stripResult := e.buildString(sp, newLen)
                        e.emitf("br label %%%s", endLabel)
                        // Keep block: return original text
                        e.newBB(keepLabel)
                        keepResult := e.buildString(sp, sl)
                        e.emitf("br label %%%s", endLabel)
                        // End: phi
                        e.newBB(endLabel)
                        phiReg := e.fresh("sse.phi")
                        e.emitf("%s = phi { i8*, i64, i64 } [ %s, %%%s ], [ %s, %%%s ]",
                                phiReg, stripResult, stripLabel, keepResult, keepLabel)
                        return phiReg
                case "option_unwrap":
                        // opt.unwrap() -> T: loads is_some, panics if 0, returns value
                        optVal := recv
                        recvTy := v.Recv.Type()
                        if recvTy == nil || !recvTy.IsOption() {
                                return "undef"
                        }
                        elemLL := e.llvmType(recvTy.Elem)
                        isSomeReg := e.fresh("ou.is")
                        e.emitf("%s = extractvalue { i8, %s } %s, 0", isSomeReg, elemLL, optVal)
                        // is_some is stored as i8; convert to i1 for the branch.
                        isSomeI1 := e.fresh("ou.is.i1")
                        e.emitf("%s = trunc i8 %s to i1", isSomeI1, isSomeReg)
                        // Branch: if isSome == 0 (false), panic.
                        e.freshId++
                        okLabel := fmt.Sprintf("ou_ok%d", e.freshId)
                        e.freshId++
                        failLabel := fmt.Sprintf("ou_fail%d", e.freshId)
                        e.emitf("br i1 %s, label %%%s, label %%%s", isSomeI1, okLabel, failLabel)
                        // Fail block: panic with "unwrap on None".
                        e.newBB(failLabel)
                        e.emitf("call void @kova_panic(i8* null)")
                        e.emitf("call void @exit(i32 1) noreturn")
                        e.emitf("unreachable")
                        // OK block: extract and return the value.
                        e.newBB(okLabel)
                        valReg := e.fresh("ou.val")
                        e.emitf("%s = extractvalue { i8, %s } %s, 1", valReg, elemLL, optVal)
                        return valReg
                case "option_is_some":
                        optVal := recv
                        isReg := e.fresh("ois.is")
                        e.emitf("%s = extractvalue { i8, %s } %s, 0", isReg, e.llvmType(v.Recv.Type().Elem), optVal)
                        cmpReg := e.fresh("ois.cmp")
                        e.emitf("%s = icmp ne i8 %s, 0", cmpReg, isReg)
                        return cmpReg
                case "option_is_none":
                        optVal := recv
                        isReg := e.fresh("oin.is")
                        e.emitf("%s = extractvalue { i8, %s } %s, 0", isReg, e.llvmType(v.Recv.Type().Elem), optVal)
                        cmpReg := e.fresh("oin.cmp")
                        e.emitf("%s = icmp eq i8 %s, 0", cmpReg, isReg)
                        return cmpReg
                case "result_unwrap":
                        // res.unwrap() -> T: loads is_ok, panics if 0, returns value
                        resVal := recv
                        recvTy := v.Recv.Type()
                        if recvTy == nil || !recvTy.IsResult() {
                                return "undef"
                        }
                        okLL := e.llvmType(recvTy.Elem)
                        errLL := e.llvmType(recvTy.Output)
                        isOkReg := e.fresh("ru.is")
                        e.emitf("%s = extractvalue { i8, %s, %s } %s, 0", isOkReg, okLL, errLL, resVal)
                        // is_ok is stored as i8; convert to i1 for the branch.
                        isOkI1 := e.fresh("ru.is.i1")
                        e.emitf("%s = trunc i8 %s to i1", isOkI1, isOkReg)
                        // Branch: if isOk == 0 (false), panic.
                        e.freshId++
                        okLabel := fmt.Sprintf("ru_ok%d", e.freshId)
                        e.freshId++
                        failLabel := fmt.Sprintf("ru_fail%d", e.freshId)
                        e.emitf("br i1 %s, label %%%s, label %%%s", isOkI1, okLabel, failLabel)
                        // Fail block: panic with "unwrap on Err".
                        e.newBB(failLabel)
                        e.emitf("call void @kova_panic(i8* null)")
                        e.emitf("call void @exit(i32 1) noreturn")
                        e.emitf("unreachable")
                        // OK block: extract and return the value.
                        e.newBB(okLabel)
                        valReg := e.fresh("ru.val")
                        e.emitf("%s = extractvalue { i8, %s, %s } %s, 1", valReg, okLL, errLL, resVal)
                        return valReg
                case "result_is_ok":
                        resVal := recv
                        recvTy := v.Recv.Type()
                        if recvTy == nil || !recvTy.IsResult() {
                                return "undef"
                        }
                        okLL := e.llvmType(recvTy.Elem)
                        errLL := e.llvmType(recvTy.Output)
                        isReg := e.fresh("rik.is")
                        e.emitf("%s = extractvalue { i8, %s, %s } %s, 0", isReg, okLL, errLL, resVal)
                        cmpReg := e.fresh("rik.cmp")
                        e.emitf("%s = icmp ne i8 %s, 0", cmpReg, isReg)
                        return cmpReg
                case "result_is_err":
                        resVal := recv
                        recvTy := v.Recv.Type()
                        if recvTy == nil || !recvTy.IsResult() {
                                return "undef"
                        }
                        okLL := e.llvmType(recvTy.Elem)
                        errLL := e.llvmType(recvTy.Output)
                        isReg := e.fresh("rie.is")
                        e.emitf("%s = extractvalue { i8, %s, %s } %s, 0", isReg, okLL, errLL, resVal)
                        cmpReg := e.fresh("rie.cmp")
                        e.emitf("%s = icmp eq i8 %s, 0", cmpReg, isReg)
                        return cmpReg
                case "to_string":
                        // Convert recv to a String
                        recvVal := recv
                        recvTy := v.Recv.Type()
                        if recvTy == nil {
                                return "undef"
                        }
                        // Allocate a buffer and convert
                        bufReg := e.fresh("buf")
                        e.emitf("%s = alloca [32 x i8]", bufReg)
                        ptrReg := e.fresh("bufptr")
                        e.emitf("%s = getelementptr [32 x i8], [32 x i8]* %s, i32 0, i32 0", ptrReg, bufReg)
                        if recvTy.IsInteger() {
                                lt := e.llvmType(recvTy)
                                if !recvTy.IsSigned() {
                                        // An unsigned receiver formats through the
                                        // unsigned helper, so `u64::MAX.to_string()`
                                        // is not the signed spelling (-1).
                                        u64Reg := recvVal
                                        if lt != "i64" {
                                                u64Reg = e.fresh("ts.u64")
                                                e.emitf("%s = zext %s %s to i64", u64Reg, lt, recvVal)
                                        }
                                        e.emitf("call void @kova_u64_to_str(i64 %s, i8* %s)", u64Reg, ptrReg)
                                } else if lt == "i64" {
                                        e.emitf("call void @kova_int_to_str(i64 %s, i8* %s)", recvVal, ptrReg)
                                } else {
                                        i64Reg := e.fresh("ts.i64")
                                        e.emitf("%s = sext %s %s to i64", i64Reg, lt, recvVal)
                                        e.emitf("call void @kova_int_to_str(i64 %s, i8* %s)", i64Reg, ptrReg)
                                }
                        }
                        // Build a String { ptr, len, cap }.
                        // Compute the actual strlen of the buffer (so the
                        // String's len field matches the actual content,
                        // not the full 32-byte buffer size).
                        lenReg := e.fresh("ts.len")
                        e.emitf("%s = call i64 @strlen(i8* %s)", lenReg, ptrReg)
                        reg := e.fresh("s")
                        e.emitf("%s = insertvalue { i8*, i64, i64 } undef, i8* %s, 0", reg, ptrReg)
                        reg2 := e.fresh("s2")
                        e.emitf("%s = insertvalue { i8*, i64, i64 } %s, i64 %s, 1", reg2, reg, lenReg)
                        reg3 := e.fresh("s3")
                        e.emitf("%s = insertvalue { i8*, i64, i64 } %s, i64 %s, 2", reg3, reg2, lenReg)
                        return reg3
                case "hashmap_insert":
                        // m.insert(key, val)
                        mapAddr := e.lowerAddr(v.Recv)
                        mapTy := v.Recv.Type()
                        if mapTy == nil || !mapTy.IsHashMap() {
                                return "undef"
                        }
                        keyTy := e.llvmType(mapTy.Elem)
                        valTy := e.llvmType(mapTy.Output)
                        keySize, _ := llvmTypeSizeAlign(keyTy)
                        valSize, _ := llvmTypeSizeAlign(valTy)
                        if keySize == 0 {
                                keySize = 1
                        }
                        if valSize == 0 {
                                valSize = 1
                        }
                        // Extract buckets/len/cap addresses
                        bAddr := e.fresh("hi.b")
                        e.emitf("%s = getelementptr inbounds { i8*, i64, i64 }, i8* %s, i32 0, i32 0", bAddr, mapAddr)
                        lAddr := e.fresh("hi.l")
                        e.emitf("%s = getelementptr inbounds { i8*, i64, i64 }, i8* %s, i32 0, i32 1", lAddr, mapAddr)
                        cAddr := e.fresh("hi.c")
                        e.emitf("%s = getelementptr inbounds { i8*, i64, i64 }, i8* %s, i32 0, i32 2", cAddr, mapAddr)
                        bVal := e.fresh("hi.bv")
                        e.emitf("%s = load i8*, i8** %s", bVal, bAddr)
                        // Get key and val
                        if len(v.Args) < 2 {
                                return "undef"
                        }
                        keyVal := e.lowerExpr(v.Args[0])
                        valVal := e.lowerExpr(v.Args[1])
                        // The bucket array owns its key and value copies.
                        e.retainStore(keyVal, mapTy.Elem, isFreshHandleRef(v.Args[0]))
                        e.retainStore(valVal, mapTy.Output, isFreshHandleRef(v.Args[1]))
                        // Allocate temp slots
                        keySlot := e.fresh("hi.k")
                        e.emitf("%s = alloca %s", keySlot, keyTy)
                        e.emitf("store %s %s, %s* %s", keyTy, keyVal, keyTy, keySlot)
                        valSlot := e.fresh("hi.v")
                        e.emitf("%s = alloca %s", valSlot, valTy)
                        e.emitf("store %s %s, %s* %s", valTy, valVal, valTy, valSlot)
                        // Cast to i8*
                        keyCast := e.fresh("hi.kc")
                        e.emitf("%s = bitcast %s* %s to i8*", keyCast, keyTy, keySlot)
                        valCast := e.fresh("hi.vc")
                        e.emitf("%s = bitcast %s* %s to i8*", valCast, valTy, valSlot)
                        // Call insert
                        newBuckets := e.fresh("hi.nb")
                        e.emitf("%s = call i8* @%s(i8* %s, i64* %s, i64* %s, i64 %d, i64 %d, i8* %s, i8* %s)",
                                newBuckets, keyedSymbol("kova_hashmap_insert", mapTy.Elem), bVal, lAddr, cAddr, keySize, valSize, keyCast, valCast)
                        e.emitf("store i8* %s, i8** %s", newBuckets, bAddr)
                        return ""
                case "hashmap_get":
                        // m.get(key) -> V
                        mapVal := recv
                        mapTy := v.Recv.Type()
                        if mapTy == nil || !mapTy.IsHashMap() {
                                return "undef"
                        }
                        keyTy := e.llvmType(mapTy.Elem)
                        valTy := e.llvmType(mapTy.Output)
                        keySize, _ := llvmTypeSizeAlign(keyTy)
                        valSize, _ := llvmTypeSizeAlign(valTy)
                        if keySize == 0 {
                                keySize = 1
                        }
                        if valSize == 0 {
                                valSize = 1
                        }
                        bVal := e.fresh("hg.b")
                        e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 0", bVal, mapVal)
                        cVal := e.fresh("hg.c")
                        e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 2", cVal, mapVal)
                        if len(v.Args) < 1 {
                                return "undef"
                        }
                        keyVal := e.lowerExpr(v.Args[0])
                        // Allocate key slot and store the original (un-coerced) key value
                        keySlot := e.fresh("hg.k")
                        e.emitf("%s = alloca %s", keySlot, keyTy)
                        e.emitf("store %s %s, %s* %s", keyTy, keyVal, keyTy, keySlot)
                        keyCast := e.fresh("hg.kc")
                        e.emitf("%s = bitcast %s* %s to i8*", keyCast, keyTy, keySlot)
                        // Call get
                        ptrReg := e.fresh("hg.p")
                        e.emitf("%s = call i8* @%s(i8* %s, i64 %s, i64 %d, i64 %d, i8* %s)",
                                ptrReg, keyedSymbol("kova_hashmap_get", mapTy.Elem), bVal, cVal, keySize, valSize, keyCast)
                        // A key that is not in the map makes the runtime return
                        // null, and loading through null killed the program with
                        // a segfault and no output at all. Fail loudly instead,
                        // in the same shape the emitter already uses for a
                        // non-exhaustive match and `unwrap` on None/Err.
                        e.emitNullTrap(ptrReg, v.Span(),
                                "hashmap key not found at %s: `HashMap.get` was given a key the map does not contain, so there is no value to return; check `contains` first",
                                formatTrapSpan(v.Span()))
                        // Cast and load
                        castReg := e.fresh("hg.vc")
                        e.emitf("%s = bitcast i8* %s to %s*", castReg, ptrReg, valTy)
                        valReg := e.fresh("hg.v")
                        e.emitf("%s = load %s, %s* %s", valReg, valTy, valTy, castReg)
                        return valReg
                case "hashmap_contains":
                        // m.contains(key) -> bool
                        mapVal := recv
                        mapTy := v.Recv.Type()
                        if mapTy == nil || !mapTy.IsHashMap() {
                                return "undef"
                        }
                        keyTy := e.llvmType(mapTy.Elem)
                        valTy := e.llvmType(mapTy.Output)
                        keySize, _ := llvmTypeSizeAlign(keyTy)
                        valSize, _ := llvmTypeSizeAlign(valTy)
                        if keySize == 0 {
                                keySize = 1
                        }
                        if valSize == 0 {
                                valSize = 1
                        }
                        bVal := e.fresh("hc.b")
                        e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 0", bVal, mapVal)
                        cVal := e.fresh("hc.c")
                        e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 2", cVal, mapVal)
                        if len(v.Args) < 1 {
                                return "undef"
                        }
                        keyVal := e.lowerExpr(v.Args[0])
                        keySlot := e.fresh("hc.k")
                        e.emitf("%s = alloca %s", keySlot, keyTy)
                        e.emitf("store %s %s, %s* %s", keyTy, keyVal, keyTy, keySlot)
                        keyCast := e.fresh("hc.kc")
                        e.emitf("%s = bitcast %s* %s to i8*", keyCast, keyTy, keySlot)
                        reg := e.fresh("hc.r")
                        e.emitf("%s = call i32 @%s(i8* %s, i64 %s, i64 %d, i64 %d, i8* %s)",
                                reg, keyedSymbol("kova_hashmap_contains", mapTy.Elem), bVal, cVal, keySize, valSize, keyCast)
                        cmpReg := e.fresh("hc.b")
                        e.emitf("%s = icmp ne i32 %s, 0", cmpReg, reg)
                        return cmpReg
                case "hashmap_len":
                        lenReg := e.fresh("hl")
                        e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 1", lenReg, recv)
                        return lenReg
                case "hashmap_is_empty":
                        lenReg := e.fresh("hie.l")
                        e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 1", lenReg, recv)
                        cmpReg := e.fresh("hie.c")
                        e.emitf("%s = icmp eq i64 %s, 0", cmpReg, lenReg)
                        return cmpReg
                case "hashmap_remove":
                        // m.remove(key) -> bool
                        mapAddr := e.lowerAddr(v.Recv)
                        mapTy := v.Recv.Type()
                        if mapTy == nil || !mapTy.IsHashMap() {
                                return "undef"
                        }
                        keyTy := e.llvmType(mapTy.Elem)
                        valTy := e.llvmType(mapTy.Output)
                        keySize, _ := llvmTypeSizeAlign(keyTy)
                        valSize, _ := llvmTypeSizeAlign(valTy)
                        if keySize == 0 {
                                keySize = 1
                        }
                        if valSize == 0 {
                                valSize = 1
                        }
                        bVal := e.fresh("hr.b")
                        bAddr := e.fresh("hr.ba")
                        e.emitf("%s = getelementptr inbounds { i8*, i64, i64 }, i8* %s, i32 0, i32 0", bAddr, mapAddr)
                        e.emitf("%s = load i8*, i8** %s", bVal, bAddr)
                        cVal := e.fresh("hr.c")
                        cAddr := e.fresh("hr.ca")
                        e.emitf("%s = getelementptr inbounds { i8*, i64, i64 }, i8* %s, i32 0, i32 2", cAddr, mapAddr)
                        e.emitf("%s = load i64, i64* %s", cVal, cAddr)
                        lAddr := e.fresh("hr.la")
                        e.emitf("%s = getelementptr inbounds { i8*, i64, i64 }, i8* %s, i32 0, i32 1", lAddr, mapAddr)
                        if len(v.Args) < 1 {
                                return "undef"
                        }
                        keyVal := e.lowerExpr(v.Args[0])
                        keySlot := e.fresh("hr.k")
                        e.emitf("%s = alloca %s", keySlot, keyTy)
                        e.emitf("store %s %s, %s* %s", keyTy, keyVal, keyTy, keySlot)
                        keyCast := e.fresh("hr.kc")
                        e.emitf("%s = bitcast %s* %s to i8*", keyCast, keyTy, keySlot)
                        reg := e.fresh("hr.r")
                        e.emitf("%s = call i32 @%s(i8* %s, i64 %s, i64 %d, i64 %d, i8* %s, i64* %s)",
                                reg, keyedSymbol("kova_hashmap_remove", mapTy.Elem), bVal, cVal, keySize, valSize, keyCast, lAddr)
                        cmpReg := e.fresh("hr.b")
                        e.emitf("%s = icmp ne i32 %s, 0", cmpReg, reg)
                        return cmpReg
                case "set_insert":
                        // s.insert(key)
                        setAddr := e.lowerAddr(v.Recv)
                        setTy := v.Recv.Type()
                        if setTy == nil || !setTy.IsSet() {
                                return "undef"
                        }
                        keyTy := e.llvmType(setTy.Elem)
                        keySize, _ := llvmTypeSizeAlign(keyTy)
                        if keySize == 0 {
                                keySize = 1
                        }
                        bAddr := e.fresh("si.b")
                        e.emitf("%s = getelementptr inbounds { i8*, i64, i64 }, i8* %s, i32 0, i32 0", bAddr, setAddr)
                        lAddr := e.fresh("si.l")
                        e.emitf("%s = getelementptr inbounds { i8*, i64, i64 }, i8* %s, i32 0, i32 1", lAddr, setAddr)
                        cAddr := e.fresh("si.c")
                        e.emitf("%s = getelementptr inbounds { i8*, i64, i64 }, i8* %s, i32 0, i32 2", cAddr, setAddr)
                        bVal := e.fresh("si.bv")
                        e.emitf("%s = load i8*, i8** %s", bVal, bAddr)
                        if len(v.Args) < 1 {
                                return "undef"
                        }
                        keyVal := e.lowerExpr(v.Args[0])
                        // The bucket array owns its copy of the member.
                        e.retainStore(keyVal, setTy.Elem, isFreshHandleRef(v.Args[0]))
                        keySlot := e.fresh("si.k")
                        e.emitf("%s = alloca %s", keySlot, keyTy)
                        e.emitf("store %s %s, %s* %s", keyTy, keyVal, keyTy, keySlot)
                        keyCast := e.fresh("si.kc")
                        e.emitf("%s = bitcast %s* %s to i8*", keyCast, keyTy, keySlot)
                        newBuckets := e.fresh("si.nb")
                        e.emitf("%s = call i8* @%s(i8* %s, i64* %s, i64* %s, i64 %d, i8* %s)",
                                newBuckets, keyedSymbol("kova_set_insert", setTy.Elem), bVal, lAddr, cAddr, keySize, keyCast)
                        e.emitf("store i8* %s, i8** %s", newBuckets, bAddr)
                        return ""
                case "set_contains":
                        // s.contains(key) -> bool
                        setVal := recv
                        setTy := v.Recv.Type()
                        if setTy == nil || !setTy.IsSet() {
                                return "undef"
                        }
                        keyTy := e.llvmType(setTy.Elem)
                        keySize, _ := llvmTypeSizeAlign(keyTy)
                        if keySize == 0 {
                                keySize = 1
                        }
                        bVal := e.fresh("sc.b")
                        e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 0", bVal, setVal)
                        cVal := e.fresh("sc.c")
                        e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 2", cVal, setVal)
                        if len(v.Args) < 1 {
                                return "undef"
                        }
                        keyVal := e.lowerExpr(v.Args[0])
                        keySlot := e.fresh("sc.k")
                        e.emitf("%s = alloca %s", keySlot, keyTy)
                        e.emitf("store %s %s, %s* %s", keyTy, keyVal, keyTy, keySlot)
                        keyCast := e.fresh("sc.kc")
                        e.emitf("%s = bitcast %s* %s to i8*", keyCast, keyTy, keySlot)
                        reg := e.fresh("sc.r")
                        e.emitf("%s = call i32 @%s(i8* %s, i64 %s, i64 %d, i8* %s)",
                                reg, keyedSymbol("kova_set_contains", setTy.Elem), bVal, cVal, keySize, keyCast)
                        cmpReg := e.fresh("sc.b")
                        e.emitf("%s = icmp ne i32 %s, 0", cmpReg, reg)
                        return cmpReg
                case "set_remove":
                        // s.remove(key) -> bool
                        setAddr := e.lowerAddr(v.Recv)
                        setTy := v.Recv.Type()
                        if setTy == nil || !setTy.IsSet() {
                                return "undef"
                        }
                        keyTy := e.llvmType(setTy.Elem)
                        keySize, _ := llvmTypeSizeAlign(keyTy)
                        if keySize == 0 {
                                keySize = 1
                        }
                        bAddr := e.fresh("sr.b")
                        e.emitf("%s = getelementptr inbounds { i8*, i64, i64 }, i8* %s, i32 0, i32 0", bAddr, setAddr)
                        bVal := e.fresh("sr.bv")
                        e.emitf("%s = load i8*, i8** %s", bVal, bAddr)
                        cAddr := e.fresh("sr.c")
                        e.emitf("%s = getelementptr inbounds { i8*, i64, i64 }, i8* %s, i32 0, i32 2", cAddr, setAddr)
                        cVal := e.fresh("sr.cv")
                        e.emitf("%s = load i64, i64* %s", cVal, cAddr)
                        lAddr := e.fresh("sr.l")
                        e.emitf("%s = getelementptr inbounds { i8*, i64, i64 }, i8* %s, i32 0, i32 1", lAddr, setAddr)
                        if len(v.Args) < 1 {
                                return "undef"
                        }
                        keyVal := e.lowerExpr(v.Args[0])
                        keySlot := e.fresh("sr.k")
                        e.emitf("%s = alloca %s", keySlot, keyTy)
                        e.emitf("store %s %s, %s* %s", keyTy, keyVal, keyTy, keySlot)
                        keyCast := e.fresh("sr.kc")
                        e.emitf("%s = bitcast %s* %s to i8*", keyCast, keyTy, keySlot)
                        reg := e.fresh("sr.r")
                        e.emitf("%s = call i32 @%s(i8* %s, i64 %s, i64 %d, i8* %s, i64* %s)",
                                reg, keyedSymbol("kova_set_remove", setTy.Elem), bVal, cVal, keySize, keyCast, lAddr)
                        cmpReg := e.fresh("sr.b")
                        e.emitf("%s = icmp ne i32 %s, 0", cmpReg, reg)
                        return cmpReg
                case "len":
                        recvTy := v.Recv.Type()
                        if recvTy == nil {
                                return "0"
                        }
                        reg := e.fresh("len")
                        switch recvTy.Kind {
                        case sema.TypeArray:
                                return strconv.Itoa(recvTy.Len)
                        case sema.TypeStrRef, sema.TypeString, sema.TypeSlice:
                                e.emitf("%s = extractvalue %s %s, 1", reg, e.llvmType(recvTy), recv)
                                return reg
                        }
                        return "0"
                }
        }
        if v.Method == nil {
                return "undef"
        }
        name := v.Method.LLVMName
        if name == "" {
                name = "kova_" + v.Method.Name
        }
        // Async methods dispatch to *_create instead of the (non-existent) body.
        if v.Method.IsAsync && v.Method.HasAwaits {
                // The create function uses the same mangled name as the sync body
                // would have, plus the "_create" suffix.
                name = name + "_create"
        }
        var args []string
        // First arg is receiver (passed by value for v1)
        args = append(args, e.llvmType(v.Recv.Type())+" "+recv)
        mark := e.tempMark()
        for _, a := range v.Args {
                val := e.lowerExpr(a)
                e.noteCallTemp(a, val)
                args = append(args, e.llvmType(a.Type())+" "+val)
        }
        retTy := e.llvmType(v.Ty)
        if retTy == "{}" {
                retTy = "void"
        }
        reg := e.fresh("mcall")
        if retTy == "void" {
                e.emitf("call void @%s(%s)", name, strings.Join(args, ", "))
                e.releaseCallTemps(mark, v.Ty)
                return ""
        }
        e.emitf("%s = call %s @%s(%s)", reg, retTy, name, strings.Join(args, ", "))
        e.releaseCallTemps(mark, v.Ty)
        return reg
}
