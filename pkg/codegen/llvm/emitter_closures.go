package llvm

import (
        "fmt"
        "strings"

        "github.com/kova/kova-compiler/pkg/ast"
        "github.com/kova/kova-compiler/pkg/sema"
)

// lowerCoerceExpr boxes a concrete value into a trait object (dyn Trait).
// Emits code to:
//  1. Heap-allocate space for the value (kova_gc_alloc)
//  2. Store the value at the allocated address
//  3. Get the vtable pointer for the concrete type's impl of the trait
//  4. Build the fat pointer { vtable, data_ptr }
//
// For trait upcasts (IsUpcast=true), Inner is already a fat pointer;
// we just keep the same data pointer and use the supertrait's vtable
// (which is a prefix of the subtrait's vtable).
func (e *Emitter) lowerCoerceExpr(v *sema.CoerceExpr) string {
        // Handle &str -> String coercion: allocate a fresh owned String
        // containing a copy of the &str's bytes.
        if v.IsStrRefToString {
                innerVal := e.lowerExpr(v.Inner)
                sp, sl := e.extractStrPtrLenFromExpr(innerVal, v.Inner)
                // A string literal is not a heap object: its bytes live in a
                // global for the life of the program. Copying them into a
                // managed buffer buys nothing and costs a leak under reference
                // counting -- the copy is an expression temporary, and no local
                // ever owns it, so nothing would release it. `join("abc",
                // "def")` leaked one 3-byte object per literal that way.
                //
                // Naming the global directly is safe because a String's bytes
                // are never written in place: every operation that produces
                // text (`+`, `to_upper`, `replace`, ...) allocates a new
                // buffer, and `cap == len` here says as much. It is also safe
                // to release: `kova_release` resolves its argument against the
                // managed heap's pointer table, and a global is not in it.
                if _, isLit := v.Inner.(*sema.StringLit); isLit {
                        return e.buildString(sp, sl)
                }
                // Otherwise the view names a buffer an owner still holds, so a
                // String needs bytes of its own. Allocate a GC buffer of size
                // sl and copy the source bytes into it:
                // kova_str_concat(NULL, 0, sp, sl) returns a GC-allocated copy.
                ptrReg := e.fresh("srs.ptr")
                e.emitf("%s = call i8* @kova_str_concat(i8* null, i64 0, i8* %s, i64 %s)", ptrReg, sp, sl)
                return e.buildString(ptrReg, sl)
        }
        // Handle String -> &str coercion: extract the first two fields of
        // the String { i8*, i64, i64 } to produce a { i8*, i64 } &str view.
        if v.IsStringToStrRef {
                innerVal := e.lowerExpr(v.Inner)
                ptrReg := e.fresh("sts.ptr")
                e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 0", ptrReg, innerVal)
                lenReg := e.fresh("sts.len")
                e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 1", lenReg, innerVal)
                strReg := e.fresh("sts.str")
                e.emitf("%s = insertvalue { i8*, i64 } undef, i8* %s, 0", strReg, ptrReg)
                strReg2 := e.fresh("sts.str2")
                e.emitf("%s = insertvalue { i8*, i64 } %s, i64 %s, 1", strReg2, strReg, lenReg)
                return strReg2
        }
        // Handle &[T; N] / &Vec[T] -> &[T]: build the { i8*, i64 } fat pointer
        // a slice value is. A reference to an array (or to a Vec) is a bare
        // pointer to the aggregate, so the data word is that pointer bitcast to
        // i8* and the length is either the array's static length or the Vec's
        // own len field.
        if v.IsSliceFromRef {
                return e.lowerSliceFromRefCoerce(v)
        }
        // Handle Result<T, Unit> -> Result<T, F> coercion: rebuild the
        // value with the target's F type as zeroinitializer in the err slot.
        // (Used when `Ok(value)` is assigned to a Result<T, F> variable.)
        if v.IsResultErrRebuild {
                innerVal := e.lowerExpr(v.Inner)
                return e.rebuildResultValue(innerVal, v.Inner.Type(), v.Ty)
        }
        // Handle Result<Unit, E> -> Result<T, E> coercion: rebuild the
        // value with the target's T type as zeroinitializer in the ok slot.
        // (Used when `Err(error)` is assigned to a Result<T, E> variable.)
        if v.IsResultOkRebuild {
                innerVal := e.lowerExpr(v.Inner)
                return e.rebuildResultValue(innerVal, v.Inner.Type(), v.Ty)
        }
        // Handle TypeClosure -> TypeFn coercion: extract {fn_ptr, env_ptr} from
        // the closure fat pointer and store them into a per-site global, then
        // return a per-site thunk function as the TypeFn value. The thunk reads
        // fn_ptr and env_ptr from the global and calls fn_ptr(env_ptr, args...).
        // This allows returning capturing closures from functions declared with
        // fn(...) -> ... return types.
        if v.IsClosureToFn {
                return e.lowerClosureToFnCoerce(v)
        }
        // Handle Fn/FnMut/FnOnce trait object coercion: wrap a callable (TypeFn
        // or TypeClosure) into a { vtable, data } fat pointer so it can be
        // invoked uniformly via vtable dispatch.
        if v.IsFnTraitObj {
                return e.lowerFnTraitCoerce(v)
        }
        // Handle trait upcasting: dyn SubTrait -> dyn SuperTrait
        if v.IsUpcast {
                fatPtr := e.lowerExpr(v.Inner)
                // Extract the data pointer (keep it as-is)
                dataPtr := e.fresh("uc.data")
                e.emitf("%s = extractvalue { i8*, i8* } %s, 1", dataPtr, fatPtr)
                // Look up the supertrait's vtable for the original concrete type.
                // SourceConcreteType tells us which concrete type originally
                // implemented the subtrait.
                if v.SourceConcreteType != nil {
                        superVtableName := e.vtableName(v.Trait, &sema.Type{
                                Kind:  sema.TypeStruct,
                                Named: v.SourceConcreteType,
                                Name:  v.SourceConcreteType.Name,
                                Path:  v.SourceConcreteType.Path,
                        })
                        reg := e.fresh("uc.fat")
                        e.emitf("%s = insertvalue { i8*, i8* } undef, i8* getelementptr inbounds ([%d x i8*], [%d x i8*]* %s, i32 0, i32 0), 0",
                                reg, vtableMethodCount(v.Trait), vtableMethodCount(v.Trait), superVtableName)
                        reg2 := e.fresh("uc.fat2")
                        e.emitf("%s = insertvalue { i8*, i8* } %s, i8* %s, 1", reg2, reg, dataPtr)
                        return reg2
                }
                // Fallback: use the subtrait's vtable (incorrect but won't crash)
                subVtable := e.fresh("uc.subvt")
                e.emitf("%s = extractvalue { i8*, i8* } %s, 0", subVtable, fatPtr)
                reg := e.fresh("uc.fat")
                e.emitf("%s = insertvalue { i8*, i8* } undef, i8* %s, 0", reg, subVtable)
                reg2 := e.fresh("uc.fat2")
                e.emitf("%s = insertvalue { i8*, i8* } %s, i8* %s, 1", reg2, reg, dataPtr)
                return reg2
        }
        // Lower the inner value
        val := e.lowerExpr(v.Inner)
        concreteTy := v.ConcreteType
        if concreteTy == nil {
                return "undef"
        }
        lt := e.llvmType(concreteTy)
        // Heap-allocate space for the value
        size, align := llvmTypeSizeAlign(lt)
        if size == 0 {
                size = 1
        }
        _ = align
        dataPtr := e.fresh("co.data")
        // Owned, not merely allocated: this box *is* the trait object's value,
        // so the last copy of the fat pointer must be able to free it.
        e.emitf("%s = call i8* @kova_gc_alloc_owned(i64 %d)", dataPtr, size)
        // Store the value
        castData := e.fresh("co.cast")
        e.emitf("%s = bitcast i8* %s to %s*", castData, dataPtr, lt)
        e.emitf("store %s %s, %s* %s", lt, val, lt, castData)
        // Build the vtable name: @vtable_<Trait>_<ConcreteType>
        vtableName := e.vtableName(v.Trait, concreteTy)
        // Build the fat pointer { vtable, data }
        reg := e.fresh("co.fat")
        e.emitf("%s = insertvalue { i8*, i8* } undef, i8* getelementptr inbounds ([%d x i8*], [%d x i8*]* %s, i32 0, i32 0), 0",
                reg, vtableMethodCount(v.Trait), vtableMethodCount(v.Trait), vtableName)
        reg2 := e.fresh("co.fat2")
        e.emitf("%s = insertvalue { i8*, i8* } %s, i8* %s, 1", reg2, reg, dataPtr)
        return reg2
}

// coercerBoxes reports whether the coercion allocates a box that the resulting
// value owns -- a concrete value stored behind a trait-object fat pointer, or a
// closure's `{ fn_ptr, env_ptr }` pair stored behind an `Fn` object.
//
// Such a value carries its own reference from birth (the box is allocated with
// `kova_gc_alloc_owned`), so storing it into a local or a field must not retain
// it, while a copy of an existing fat pointer must. Getting this wrong in the
// fresh direction leaks one box per value; getting it wrong in the other
// direction frees a box that another owner still names.
func coercerBoxes(v *sema.CoerceExpr) bool {
	if v == nil {
		return false
	}
	switch {
	case v.IsStringToStrRef, v.IsSliceFromRef, v.IsResultErrRebuild,
		v.IsResultOkRebuild, v.IsClosureToFn, v.IsUpcast:
		// These either reuse a pointer an owner already holds (so a copy has
		// to retain) or produce a value that owns nothing.
		return false
	case v.IsStrRefToString:
		// A String built from a &str view owns its bytes; from a literal it
		// names a global, whose release the runtime ignores.
		return true
	case v.IsFnTraitObj:
		// An Fn object over a TypeFn names a code pointer, which is not an
		// allocation; over a TypeClosure it boxes the fat pointer.
		src := v.SrcType
		if src == nil && v.Inner != nil {
			src = v.Inner.Type()
		}
		return src != nil && src.Kind == sema.TypeClosure
	}
	// The default path boxes the concrete value behind a `dyn Trait`.
	return true
}

// lowerClosureToFnCoerce lowers a CoerceExpr with IsClosureToFn=true.
//
// Input  : Inner is a TypeClosure fat pointer { i8* fn_ptr, i8* env_ptr }.
// Output : a TypeFn function pointer (i8*).
//
// Mechanism:
//  1. Lower Inner to obtain the fat pointer value.
//  2. Extract fn_ptr and env_ptr from the fat pointer.
//  3. Store fn_ptr and env_ptr into per-CoerceExpr-site globals.
//  4. Return a per-site thunk function as the TypeFn value.
//
// The thunk has the TypeFn signature (no env arg) and internally reads
// fn_ptr + env_ptr from the globals and dispatches the call.
//
// v1 limitation: the globals are shared across evaluations of the same
// CoerceExpr site. If a function returning a capturing closure is called
// multiple times, each call overwrites the globals, and previously-returned
// closures will use the most recent env. The Fn trait object path avoids
// this limitation (see limitation 3).
func (e *Emitter) lowerClosureToFnCoerce(v *sema.CoerceExpr) string {
        // Assign a unique site ID per CoerceExpr site. We use a counter on
        // the emitter to ensure stable names across the same emission.
        if e.closureToFnSites == nil {
                e.closureToFnSites = make(map[*sema.CoerceExpr]int)
        }
        siteID, ok := e.closureToFnSites[v]
        if !ok {
                e.closureToFnCounter++
                siteID = e.closureToFnCounter
                e.closureToFnSites[v] = siteID
        }
        // Lower the inner closure expression to obtain the fat pointer value.
        fatVal := e.lowerExpr(v.Inner)
        // Extract fn_ptr and env_ptr from the fat pointer.
        fnPtr := e.fresh("c2f.fn")
        e.emitf("%s = extractvalue { i8*, i8* } %s, 0", fnPtr, fatVal)
        envPtr := e.fresh("c2f.env")
        e.emitf("%s = extractvalue { i8*, i8* } %s, 1", envPtr, fatVal)
        // Per-site globals for fn_ptr and env_ptr.
        fnGlobalName := fmt.Sprintf("@__kova_c2f_fn_%d", siteID)
        envGlobalName := fmt.Sprintf("@__kova_c2f_env_%d", siteID)
        // Emit the globals lazily (once per site). They are 8-byte slots
        // initialized to null. We track emission in the decls builder.
        if !e.closureToFnEmitted[siteID] {
                e.decls.WriteString(fmt.Sprintf("%s = global i8* null\n", fnGlobalName))
                e.decls.WriteString(fmt.Sprintf("%s = global i8* null\n", envGlobalName))
                e.closureToFnEmitted[siteID] = true
        }
        // The site's global becomes an owner of the environment.
        //
        // A bare `fn` value is a code pointer: it cannot carry the
        // environment, so the globals do. That makes the global an owner, and
        // an owner has to take a reference (the closure value's own reference
        // dies with the value, which the coercion consumes) and give up the
        // one it held before (the previous evaluation's environment, which
        // nothing else can reach: a stale `fn` value's thunk reads these
        // globals, never the pointer it replaced). Without the release, a loop
        // that builds a closure at one site leaks one environment per
        // iteration; with it, at most one environment per site is alive.
        oldEnv := e.fresh("c2f.oldenv")
        e.emitf("%s = load i8*, i8** %s", oldEnv, envGlobalName)
        e.emitf("call void @kova_release(i8* %s)", oldEnv)
        if isFreshHandleRef(v.Inner) {
                // The closure value is a temporary whose reference this store
                // takes over; retaining would leave the object with a count
                // nothing owns.
                e.emitf("store i8* %s, i8** %s", envPtr, envGlobalName)
        } else {
                // The closure came from a variable, so its reference stays with
                // that owner and the global needs one of its own.
                e.emitf("%s = call i8* @kova_retain(i8* %s)", e.fresh("c2f.ret"), envPtr)
        }
        e.emitf("store i8* %s, i8** %s", fnPtr, fnGlobalName)
        // Emit the thunk function lazily (once per site).
        thunkName := fmt.Sprintf("__kova_c2f_thunk_%d", siteID)
        if !e.closureToFnThunkEmitted[siteID] {
                e.emitClosureToFnThunk(thunkName, fnGlobalName, envGlobalName, v.Ty)
                e.closureToFnThunkEmitted[siteID] = true
        }
        // The TypeFn value is the address of the thunk function.
        // Convert to i8* so it can be stored in any TypeFn-typed slot.
        cast := e.fresh("c2f.cast")
        retTyLL := "i8*"
        _ = retTyLL
        e.emitf("%s = bitcast i8* (i8*, ...)* @%s to i8*", cast, thunkName)
        return cast
}

// emitClosureToFnThunk emits a thunk function that wraps a TypeClosure
// (which has signature `retTy (i8* env, params...)`) into a TypeFn-style
// function (signature `retTy (params...)`). The thunk reads fn_ptr and
// env_ptr from the named globals and dispatches the call.
func (e *Emitter) emitClosureToFnThunk(thunkName, fnGlobalName, envGlobalName string, fnTy *sema.Type) {
        if fnTy == nil || (len(fnTy.Params) == 0 && fnTy.Ret == nil) {
                // Should not happen, but be defensive.
                e.out.WriteString(fmt.Sprintf("define void @%s() {\n  ret void\n}\n\n", thunkName))
                return
        }
        // Build the LLVM parameter list for the TypeFn signature.
        var paramLLs []string
        var paramNames []string
        for i, pt := range fnTy.Params {
                ptLL := e.llvmType(pt)
                paramName := fmt.Sprintf("%%arg.%d", i)
                paramLLs = append(paramLLs, ptLL+" "+paramName)
                paramNames = append(paramNames, paramName)
        }
        retLL := e.llvmType(fnTy.Ret)
        if retLL == "{}" {
                retLL = "void"
        }
        // Emit the function header.
        e.out.WriteString(fmt.Sprintf("define %s @%s(%s) {\n", retLL, thunkName, strings.Join(paramLLs, ", ")))
        e.out.WriteString("entry:\n")
        // Load fn_ptr and env_ptr from the globals.
        e.out.WriteString(fmt.Sprintf("  %%th.fn = load i8*, i8** %s\n", fnGlobalName))
        e.out.WriteString(fmt.Sprintf("  %%th.env = load i8*, i8** %s\n", envGlobalName))
        // Build the closure function type: retTy (i8* env, params...)*
        var closureParamLLs []string
        closureParamLLs = append(closureParamLLs, "i8*")
        for _, pt := range fnTy.Params {
                closureParamLLs = append(closureParamLLs, e.llvmType(pt))
        }
        var fnPtrTyStr string
        if retLL == "void" {
                fnPtrTyStr = "void (" + strings.Join(closureParamLLs, ", ") + ")*"
        } else {
                fnPtrTyStr = retLL + " (" + strings.Join(closureParamLLs, ", ") + ")*"
        }
        e.out.WriteString(fmt.Sprintf("  %%th.fn.cast = bitcast i8* %%th.fn to %s\n", fnPtrTyStr))
        // Build args: env_ptr first, then user args (each prefixed with its LLVM type).
        var args []string
        args = append(args, "i8* %th.env")
        for i, pn := range paramNames {
                args = append(args, e.llvmType(fnTy.Params[i])+" "+pn)
        }
        // Call the closure function via the loaded function pointer.
        if retLL == "void" {
                e.out.WriteString(fmt.Sprintf("  call void %%th.fn.cast(%s)\n", strings.Join(args, ", ")))
                e.out.WriteString("  ret void\n")
        } else {
                e.out.WriteString(fmt.Sprintf("  %%th.r = call %s %%th.fn.cast(%s)\n", retLL, strings.Join(args, ", ")))
                e.out.WriteString(fmt.Sprintf("  ret %s %%th.r\n", retLL))
        }
        e.out.WriteString("}\n\n")
}

// lowerFnTraitCoerce wraps a callable (TypeFn or TypeClosure) into a
// dyn Fn/FnMut/FnOnce trait object — a fat pointer { vtable, data }.
//
// The vtable contains ONE entry: a "call" thunk with signature
// `retTy (i8* data, params...)`. The thunk knows how to dispatch based
// on the source callable type:
//
//   - TypeFn (function pointer): data is the function pointer (8 bytes).
//     The thunk casts data to `retTy (params...)*` and calls it.
//
//   - TypeClosure (capturing closure): data is a heap-allocated copy of
//     the closure fat pointer { fn_ptr, env_ptr } (16 bytes). The thunk
//     loads fn_ptr and env_ptr from data, then calls fn_ptr(env_ptr, args...).
//
// Each (kind, source_type, signature) combination gets a distinct vtable,
// generated lazily and cached via e.fnTraitVtables.
func (e *Emitter) lowerFnTraitCoerce(v *sema.CoerceExpr) string {
        // Build the inner value: for TypeFn this is the function ptr (i8*);
        // for TypeClosure this is the fat pointer { fn_ptr, env_ptr }.
        innerVal := e.lowerExpr(v.Inner)
        srcTy := v.SrcType
        if srcTy == nil {
                srcTy = v.Inner.Type()
        }
        // Derive a unique key for the vtable based on:
        //   - Fn trait kind (Fn/FnMut/FnOnce)
        //   - source type kind (TypeFn or TypeClosure)
        //   - signature (params + ret)
        key := e.fnTraitVtableKey(v.Trait.Name, srcTy)
        vtableName := e.fnTraitVtables[key]
        if vtableName == "" {
                // Generate a new vtable for this combination.
                vtableName = fmt.Sprintf("@__kova_fntrait_vtable_%d", len(e.fnTraitVtables)+1)
                e.fnTraitVtables[key] = vtableName
                // Emit a call thunk function and store its address in the vtable.
                thunkName := fmt.Sprintf("__kova_fntrait_thunk_%d", len(e.fnTraitVtables))
                e.emitFnTraitCallThunk(thunkName, srcTy, v.Ty)
                // Emit the vtable as a [1 x i8*] global pointing to the thunk.
                e.decls.WriteString(fmt.Sprintf("%s = global [1 x i8*] [\n", vtableName))
                e.decls.WriteString(fmt.Sprintf("    i8* bitcast (void (...)* @%s to i8*)\n", thunkName))
                e.decls.WriteString("]\n")
        }
        // Build the data pointer.
        var dataVal string
        if srcTy.Kind == sema.TypeFn {
                // TypeFn: data is the function pointer (cast to i8*).
                // The inner value is either `@fn_name` (function pointer) or an
                // already-loaded i8* function pointer.
                if strings.HasPrefix(innerVal, "@") {
                        // Function symbol; cast to i8*.
                        cast := e.fresh("fnt.fn.cast")
                        // Build a param-type-string for the bitcast type.
                        var paramLLs []string
                        for _, p := range srcTy.Params {
                                paramLLs = append(paramLLs, e.llvmType(p))
                        }
                        retLL := e.llvmType(srcTy.Ret)
                        if retLL == "{}" {
                                retLL = "void"
                        }
                        fnPtrTy := retLL + " (" + strings.Join(paramLLs, ", ") + ")*"
                        if retLL == "void" {
                                fnPtrTy = "void (" + strings.Join(paramLLs, ", ") + ")*"
                        }
                        e.emitf("%s = bitcast %s %s to i8*", cast, fnPtrTy, innerVal)
                        dataVal = cast
                } else {
                        // Already a loaded function pointer (i8* or similar).
                        dataVal = innerVal
                }
        } else if srcTy.Kind == sema.TypeClosure {
                // TypeClosure: heap-allocate a { fn_ptr, env_ptr } struct and
                // store the fat pointer there. data = ptr to that struct.
                fatPtrSlot := e.fresh("fnt.fat.slot")
                e.emitf("%s = call i8* @kova_gc_alloc_owned(i64 16)", fatPtrSlot)
                fatCast := e.fresh("fnt.fat.cast")
                e.emitf("%s = bitcast i8* %s to { i8*, i8* }*", fatCast, fatPtrSlot)
                e.emitf("store { i8*, i8* } %s, { i8*, i8* }* %s", innerVal, fatCast)
                dataVal = fatPtrSlot
        } else {
                dataVal = "null"
        }
        // Build the trait object fat pointer { vtable, data }.
        reg := e.fresh("fnt.fat")
        e.emitf("%s = insertvalue { i8*, i8* } undef, i8* getelementptr inbounds ([1 x i8*], [1 x i8*]* %s, i32 0, i32 0), 0",
                reg, vtableName)
        reg2 := e.fresh("fnt.fat2")
        e.emitf("%s = insertvalue { i8*, i8* } %s, i8* %s, 1", reg2, reg, dataVal)
        return reg2
}

// fnTraitVtableKey returns a string key uniquely identifying a Fn-trait
// vtable by (kind, source_type_kind, signature). This is used to dedup
// vtable emission for the same combination.
func (e *Emitter) fnTraitVtableKey(kind string, srcTy *sema.Type) string {
        var sb strings.Builder
        sb.WriteString(kind)
        sb.WriteString("_")
        if srcTy != nil {
                switch srcTy.Kind {
                case sema.TypeFn:
                        sb.WriteString("fn")
                case sema.TypeClosure:
                        sb.WriteString("closure")
                default:
                        sb.WriteString("other")
                }
                for _, p := range srcTy.Params {
                        sb.WriteString("_")
                        sb.WriteString(e.llvmType(p))
                }
                sb.WriteString("_ret_")
                sb.WriteString(e.llvmType(srcTy.Ret))
        }
        return sb.String()
}

// emitFnTraitCallThunk emits a thunk function that dispatches a Fn-trait
// object call. The thunk signature is:
//
//      define retTy @thunk(i8* %data, params...)
//
// Body:
//   - For TypeFn source: cast %data to `retTy (params...)*` and call it.
//   - For TypeClosure source: load { fn_ptr, env_ptr } from %data, then
//     call fn_ptr(env_ptr, params...).
func (e *Emitter) emitFnTraitCallThunk(thunkName string, srcTy, fnTraitTy *sema.Type) {
        // Build thunk parameter list: i8* data first, then user params.
        var paramLLs []string
        var paramNames []string
        paramLLs = append(paramLLs, "i8* %th.data")
        paramNames = append(paramNames, "%th.data")
        for i, p := range fnTraitTy.Params {
                ptLL := e.llvmType(p)
                pn := fmt.Sprintf("%%th.arg.%d", i)
                paramLLs = append(paramLLs, ptLL+" "+pn)
                paramNames = append(paramNames, pn)
        }
        retLL := e.llvmType(fnTraitTy.Ret)
        if retLL == "{}" {
                retLL = "void"
        }
        e.out.WriteString(fmt.Sprintf("define %s @%s(%s) {\n", retLL, thunkName, strings.Join(paramLLs, ", ")))
        e.out.WriteString("entry:\n")
        if srcTy.Kind == sema.TypeFn {
                // Cast data to retTy (params...)* and call it.
                var fnParamLLs []string
                for _, p := range fnTraitTy.Params {
                        fnParamLLs = append(fnParamLLs, e.llvmType(p))
                }
                fnPtrTy := retLL + " (" + strings.Join(fnParamLLs, ", ") + ")*"
                if retLL == "void" {
                        fnPtrTy = "void (" + strings.Join(fnParamLLs, ", ") + ")*"
                }
                e.out.WriteString(fmt.Sprintf("  %%th.fn.cast = bitcast i8* %%th.data to %s\n", fnPtrTy))
                var args []string
                for i, pn := range paramNames[1:] { // skip data
                        args = append(args, e.llvmType(fnTraitTy.Params[i])+" "+pn)
                }
                if retLL == "void" {
                        e.out.WriteString(fmt.Sprintf("  call void %%th.fn.cast(%s)\n", strings.Join(args, ", ")))
                        e.out.WriteString("  ret void\n")
                } else {
                        e.out.WriteString(fmt.Sprintf("  %%th.r = call %s %%th.fn.cast(%s)\n", retLL, strings.Join(args, ", ")))
                        e.out.WriteString(fmt.Sprintf("  ret %s %%th.r\n", retLL))
                }
        } else if srcTy.Kind == sema.TypeClosure {
                // Load { fn_ptr, env_ptr } from data.
                e.out.WriteString("  %th.fat.cast = bitcast i8* %th.data to { i8*, i8* }*\n")
                e.out.WriteString("  %th.fat = load { i8*, i8* }, { i8*, i8* }* %th.fat.cast\n")
                e.out.WriteString("  %th.fn = extractvalue { i8*, i8* } %th.fat, 0\n")
                e.out.WriteString("  %th.env = extractvalue { i8*, i8* } %th.fat, 1\n")
                // Cast fn_ptr to retTy (i8* env, params...)*.
                var closureParamLLs []string
                closureParamLLs = append(closureParamLLs, "i8*")
                for _, p := range fnTraitTy.Params {
                        closureParamLLs = append(closureParamLLs, e.llvmType(p))
                }
                fnPtrTy := retLL + " (" + strings.Join(closureParamLLs, ", ") + ")*"
                if retLL == "void" {
                        fnPtrTy = "void (" + strings.Join(closureParamLLs, ", ") + ")*"
                }
                e.out.WriteString(fmt.Sprintf("  %%th.fn.cast = bitcast i8* %%th.fn to %s\n", fnPtrTy))
                // Build args: env first, then user args.
                var args []string
                args = append(args, "i8* %th.env")
                for i, pn := range paramNames[1:] {
                        args = append(args, e.llvmType(fnTraitTy.Params[i])+" "+pn)
                }
                if retLL == "void" {
                        e.out.WriteString(fmt.Sprintf("  call void %%th.fn.cast(%s)\n", strings.Join(args, ", ")))
                        e.out.WriteString("  ret void\n")
                } else {
                        e.out.WriteString(fmt.Sprintf("  %%th.r = call %s %%th.fn.cast(%s)\n", retLL, strings.Join(args, ", ")))
                        e.out.WriteString(fmt.Sprintf("  ret %s %%th.r\n", retLL))
                }
        } else {
                // Fallback: just return zero.
                if retLL != "void" {
                        e.out.WriteString(fmt.Sprintf("  ret %s zeroinitializer\n", retLL))
                } else {
                        e.out.WriteString("  ret void\n")
                }
        }
        e.out.WriteString("}\n\n")
}

// vtableName returns the LLVM symbol name for a vtable global.
func (e *Emitter) vtableName(trait *sema.NamedType, concrete *sema.Type) string {
        traitName := "unknown"
        if trait != nil {
                traitName = sanitize(trait.Name)
        }
        concreteName := "unknown"
        if concrete != nil {
                concreteName = sanitizeTypeName(concrete)
        }
        return "@vtable_" + traitName + "_" + concreteName
}

// vtableMethodCount returns the number of methods in a trait.
func vtableMethodCount(trait *sema.NamedType) int {
        if trait == nil {
                return 0
        }
        return len(trait.Methods)
}

// emitVtables emits vtable global constants for all impl Trait for Type
// declarations in the program.
func (e *Emitter) emitVtables() {
        emitted := make(map[string]bool)
        for _, m := range e.prog.Modules {
                for _, im := range m.Impls {
                        if im.Trait == nil || im.Owner == nil {
                                continue
                        }
                        if implIsGeneric(im) {
                                // A generic impl (`impl[T] Trait<..> for Type`) has
                                // no monomorphic method bodies: its methods only
                                // exist once instantiated, under a mangled name. A
                                // vtable entry would be a wrapper around a symbol
                                // that is never defined, and llc rejected the whole
                                // module with "use of undefined value
                                // '@kova___AppErr_from_From_T_'" as soon as a
                                // generic `From` impl was used by the `?` operator.
                                // There is nothing a (trait, concrete type) vtable
                                // could point at for a generic impl, so it
                                // contributes no vtable.
                                continue
                        }
                        vt := e.vtableName(im.Trait, e.namedType(im.Owner))
                        if emitted[vt] {
                                // A second impl of the same trait for the same owner
                                // type (for example `impl From<IoErr> for AppErr` and
                                // `impl From<ParseErr> for AppErr`) would otherwise
                                // define the same vtable global twice, which llc
                                // rejects. The vtable is only used for dynamic
                                // dispatch, which is keyed on (trait, concrete type);
                                // emitting it once keeps the module valid, while each
                                // impl's methods keep their own distinct symbols (see
                                // sema.Impl.TraitKey).
                                continue
                        }
                        emitted[vt] = true
                        e.emitVtableFor(im)
                }
        }
}

// implIsGeneric reports whether an impl block's methods are generic, i.e.
// whether they only ever exist as monomorphised instances (an `impl[T] ..`
// block, or an impl of a generic owner type). Such an impl has no emitted
// template method body, so emitting a vtable wrapper for it would reference an
// undefined symbol.
func implIsGeneric(im *sema.Impl) bool {
        if im == nil {
                return true
        }
        for _, m := range im.Methods {
                if m != nil && m.IsGeneric {
                        return true
                }
        }
        return false
}

// emitVtableFor emits a single vtable global for an impl block.
// The vtable has one entry per trait method (in declaration order),
// pointing to a wrapper function that takes i8* and passes it to the actual
// impl method: loaded as a value for a `self` receiver, handed over as the
// address for `&self` / `&mut self`.
func (e *Emitter) emitVtableFor(im *sema.Impl) {
        trait := im.Trait
        concrete := im.Owner
        vtName := e.vtableName(trait, e.namedType(concrete))
        n := len(trait.Methods)
        if n == 0 {
                e.out.WriteString(fmt.Sprintf("%s = global [0 x i8*] []\n", vtName))
                return
        }
        // Build the vtable: [N x i8*] containing function pointers.
        // For each trait method, we generate a wrapper that takes i8* data
        // and calls the actual impl method with the loaded struct value.
        var entries []string
        for _, traitMethod := range trait.Methods {
                // Find the impl method with the same name
                var fn *sema.Function
                for _, m := range im.Methods {
                        if m.Name == traitMethod.Name {
                                fn = m
                                break
                        }
                }
                if fn == nil {
                        entries = append(entries, "i8* null")
                        continue
                }
                // Generate a wrapper function
                wrapperName := e.emitVtableWrapper(fn, concrete, traitMethod)
                // Use the correct return type for the vtable entry
                wrapRetTy := e.llvmType(fn.RetType)
                if wrapRetTy == "{}" {
                        wrapRetTy = "void"
                }
                // Build the parameter types for the vtable entry: i8* data + method args
                var wrapParamTypes []string
                wrapParamTypes = append(wrapParamTypes, "i8*")
                for _, p := range fn.Params {
                        wrapParamTypes = append(wrapParamTypes, e.llvmType(p.Type))
                }
                wrapFnTy := wrapRetTy + " (" + strings.Join(wrapParamTypes, ", ") + ")*"
                entries = append(entries, fmt.Sprintf("i8* bitcast (%s @%s to i8*)", wrapFnTy, wrapperName))
        }
        e.out.WriteString(fmt.Sprintf("%s = global [%d x i8*] [%s]\n", vtName, n, strings.Join(entries, ", ")))
}

// structLLVMType returns the LLVM type string for a named struct by looking
// up its resolved fields from the program's module list.
func (e *Emitter) structLLVMType(nt *sema.NamedType) string {
        if nt == nil {
                return "{}"
        }
        // Search all modules for the struct definition
        for _, m := range e.prog.Modules {
                for _, s := range m.Structs {
                        if s.Named == nt && s.Decl != nil {
                                // Build the LLVM type from the AST field decls
                                var parts []string
                                for _, f := range s.Decl.Fields {
                                        parts = append(parts, e.llvmTypeFromAST(f.Type))
                                }
                                if len(parts) == 0 {
                                        return "{}"
                                }
                                return "{" + strings.Join(parts, ", ") + "}"
                        }
                }
        }
        return "{}"
}

// llvmTypeFromAST converts an AST type to an LLVM type string (used for
// struct fields where we need to resolve from the AST decl).
func (e *Emitter) llvmTypeFromAST(t ast.Type) string {
        if t == nil {
                return "i32"
        }
        switch v := t.(type) {
        case *ast.PrimitiveType:
                return e.primitiveLLVMType(v.Name)
        case *ast.NamedType:
                if len(v.Path) == 1 && isPrimitive(v.Path[0]) {
                        return e.primitiveLLVMType(v.Path[0])
                }
                // Look up the named type
                for _, m := range e.prog.Modules {
                        for _, s := range m.Structs {
                                if s.Named.Name == v.Path[len(v.Path)-1] {
                                        return e.structLLVMType(s.Named)
                                }
                        }
                }
                return "i8*"
        }
        return "i32"
}

func (e *Emitter) primitiveLLVMType(name string) string {
        switch name {
        case "bool":
                return "i1"
        case "i8":
                return "i8"
        case "i16":
                return "i16"
        case "i32":
                return "i32"
        case "i64":
                return "i64"
        case "isize":
                return "i64"
        case "u8":
                return "i8"
        case "u16":
                return "i16"
        case "u32":
                return "i32"
        case "u64":
                return "i64"
        case "usize":
                return "i64"
        case "f32":
                return "float"
        case "f64":
                return "double"
        case "char":
                return "i32"
        case "str":
                return "{ i8*, i64 }"
        case "String":
                return "{ i8*, i64, i64 }"
        }
        return "i32"
}

func isPrimitive(name string) bool {
        switch name {
        case "bool", "i8", "i16", "i32", "i64", "isize",
                "u8", "u16", "u32", "u64", "usize",
                "f16", "f32", "f64", "char", "str", "String":
                return true
        }
        return false
}

// emitVtableWrapper generates a wrapper function that takes an i8* data
// pointer (plus any additional args) and calls the actual impl method. A method
// declared `self` receives the loaded struct; one declared `&self` / `&mut self`
// receives the data pointer itself (see the call-args block below).
func (e *Emitter) emitVtableWrapper(fn *sema.Function, concrete *sema.NamedType, traitMethod *sema.Function) string {
        wrapperName := fn.LLVMName + "$vtwrap"
        // Determine the receiver type by looking up the concrete struct's
        // resolved type from the program's struct list.
        recvTy := e.structLLVMType(concrete)
        retTy := e.llvmType(fn.RetType)
        if retTy == "{}" {
                retTy = "void"
        }
        // Build the wrapper's param list: i8* data, then the method's params (excluding self)
        var wrapParams []string
        wrapParams = append(wrapParams, "i8* %data")
        for i, p := range fn.Params {
                wrapParams = append(wrapParams, fmt.Sprintf("%s %%arg.%d", e.llvmType(p.Type), i))
        }
        // Emit the wrapper function
        e.out.WriteString(fmt.Sprintf("define %s @%s(%s) {\n", retTy, wrapperName, strings.Join(wrapParams, ", ")))
        e.out.WriteString("entry:\n")
        // Cast i8* to <recvTy>*
        e.out.WriteString(fmt.Sprintf("  %%w.cast = bitcast i8* %%data to %s*\n", recvTy))
        // Call the actual method with the receiver + additional args
        fnName := fn.LLVMName
        if fnName == "" {
                fnName = "kova_" + fn.Name
        }
        // Build call args: first the receiver, then the wrapper's args.
        //
        // The receiver's shape follows the method's *declared* receiver kind,
        // exactly as the call site does (sema.checker.receiverArgFor): a method
        // declared `self` takes the value, so the struct is loaded; one declared
        // `&self` / `&mut self` takes the *address*, which is the data pointer
        // the vtable handed the wrapper, so it is passed as is. Loading for a
        // reference receiver is the same mismatch one level in - it puts a field
        // value where the callee dereferences a pointer, so `dyn Shape` with
        // `fn area(&self)` type-checked and the binary then died with SIGSEGV
        // inside this wrapper while the static call printed the right answer.
        byRef := fn.Receiver != nil && fn.Receiver.Type != nil && fn.Receiver.Type.Kind == sema.TypeRef
        var callArgs []string
        if byRef {
                callArgs = append(callArgs, recvTy+"* %w.cast")
        } else {
                e.out.WriteString(fmt.Sprintf("  %%w.val = load %s, %s* %%w.cast\n", recvTy, recvTy))
                callArgs = append(callArgs, recvTy+" %w.val")
        }
        for i := range fn.Params {
                callArgs = append(callArgs, fmt.Sprintf("%s %%arg.%d", e.llvmType(fn.Params[i].Type), i))
        }
        if retTy == "void" {
                e.out.WriteString(fmt.Sprintf("  call void @%s(%s)\n", fnName, strings.Join(callArgs, ", ")))
                e.out.WriteString("  ret void\n")
        } else {
                e.out.WriteString(fmt.Sprintf("  %%w.call = call %s @%s(%s)\n", retTy, fnName, strings.Join(callArgs, ", ")))
                e.out.WriteString(fmt.Sprintf("  ret %s %%w.call\n", retTy))
        }
        e.out.WriteString("}\n\n")
        return wrapperName
}

// methodFnType returns the LLVM function type for a method when used in a
// vtable. The receiver is replaced with i8* (since the vtable caller passes
// the data pointer).
func (e *Emitter) methodFnType(fn *sema.Function, concrete *sema.NamedType) string {
        var params []string
        // First param is the receiver, replaced with i8*
        params = append(params, "i8*")
        for _, p := range fn.Params {
                params = append(params, e.llvmType(p.Type))
        }
        retTy := e.llvmType(fn.RetType)
        if retTy == "{}" {
                retTy = "void"
        }
        return retTy + " (" + strings.Join(params, ", ") + ")*"
}

// namedType builds the runtime *Type for a *NamedType (helper for codegen).
func (e *Emitter) namedType(nt *sema.NamedType) *sema.Type {
        if nt == nil {
                return nil
        }
        return &sema.Type{Kind: sema.TypeStruct, Named: nt, Name: nt.Name, Path: nt.Path}
}

// sanitize makes a string safe for use in LLVM symbol names.
func sanitize(s string) string {
        var b strings.Builder
        for _, c := range s {
                if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
                        b.WriteRune(c)
                } else {
                        b.WriteByte('_')
                }
        }
        return b.String()
}

// sanitizeTypeName produces a short, identifier-safe name for a type.
func sanitizeTypeName(t *sema.Type) string {
        if t == nil {
                return "void"
        }
        switch t.Kind {
        case sema.TypeUnit:
                return "unit"
        case sema.TypeBool:
                return "bool"
        case sema.TypeI32:
                return "i32"
        case sema.TypeI64:
                return "i64"
        case sema.TypeU32:
                return "u32"
        case sema.TypeU64:
                return "u64"
        case sema.TypeF64:
                return "f64"
        case sema.TypeString:
                return "string"
        case sema.TypeStrRef:
                return "strref"
        case sema.TypeStruct, sema.TypeEnum:
                if t.Named != nil {
                        return sanitize(t.Named.Name)
                }
                return "anon"
        case sema.TypeTraitObj:
                if t.Trait != nil {
                        return "dyn_" + sanitize(t.Trait.Name)
                }
                return "dyn"
        }
        return "t"
}

// closureFunction returns the HIR Function the emitter installs as the current
// function while lowering a closure body.
//
// The checker registers one for every closure under v.FnName in
// Symbols.Functions (see checkClosureWithExpected), carrying the closure's
// declared parameter and return types - exactly the context lowerStmt's
// ReturnStmt case needs (fn.RetType, fn.InternalRet, fn.Name). A synthetic
// Function built from the ClosureExpr is returned when the lookup fails, so the
// emitter never runs with e.cur.fn == nil and a block-bodied closure containing
// `return` cannot dereference a nil function pointer.
func (e *Emitter) closureFunction(v *sema.ClosureExpr) *sema.Function {
        if f, ok := e.prog.Symbols.Functions[v.FnName]; ok && f != nil {
                return f
        }
        return &sema.Function{Name: v.FnName, RetType: v.RetType, InternalRet: v.RetType}
}

// emitClosureFunction emits the LLVM function definition for a closure.
// The closure is a non-capturing function with the same signature as
// the closure's declared parameters and return type.
//
// v1: closures are non-capturing. The function takes the closure's
// declared parameters directly (no environment pointer).
func (e *Emitter) emitClosureFunction(v *sema.ClosureExpr) {
        // Check if already emitted.
        if _, ok := e.emittedClosures[v.FnName]; ok {
                return
        }
        e.emittedClosures[v.FnName] = true
        // Async closures with real awaits are lowered via the async state-machine
        // path (matching the lowering of top-level async fns). Non-capturing
        // async closures can use the existing emitAsyncFunction directly.
        // Capturing async closures need env-handling integrated into the state
        // machine — handled by emitAsyncClosureFunction below.
        if v.IsAsync {
                // Look up the closure's HIR Function to read HasAwaits.
                if clFn, ok := e.prog.Symbols.Functions[v.FnName]; ok && clFn.HasAwaits {
                        e.emitAsyncClosureFunction(v, clFn)
                        return
                }
                // No real awaits: sync-downgrade — fall through to the regular
                // sync closure emission below.
        }
        // Set up context. The context carries the closure's own HIR Function
        // (the one the checker registered under v.FnName), so a `return` inside
        // the body resolves against the closure's declared return type rather
        // than the enclosing function's: lowerStmt's ReturnStmt case reads
        // e.cur.fn.RetType/InternalRet. Leaving fn nil made a block-bodied
        // closure containing `return` crash the compiler with a nil pointer
        // dereference. A closure is a function of its own, so `return` returns
        // from it.
        savedCur := e.cur
        e.cur = &funcCtx{
                fn:       e.closureFunction(v),
                varSlots: make(map[*sema.LocalVar]string),
        }
        e.cur.bb = 0
        e.newBB("entry")

        // Build parameter list.
        var paramTypes []string
        paramIndex := 0

        // If the closure has captures, the first parameter is i8* env.
        if v.HasEnv {
                paramTypes = append(paramTypes, "i8*")
                // Store env pointer in a slot for later access.
                envSlot := e.fresh("env")
                e.emitf("%s = alloca i8*", envSlot)
                e.emitf("store i8* %%0, i8** %s", envSlot)
                // Create env access slots for each capture.
                // We store the env pointer and use GEP to access fields.
                for _, cap := range v.Captures {
                        // Load the env pointer.
                        envPtr := e.fresh("envp")
                        e.emitf("%s = load i8*, i8** %s", envPtr, envSlot)
                        // Cast to the env struct type.
                        envLL := e.llvmType(v.EnvType)
                        envCast := e.fresh("envc")
                        e.emitf("%s = bitcast i8* %s to %s*", envCast, envPtr, envLL)
                        // GEP to the capture's field.
                        fieldPtr := e.fresh("capfp")
                        e.emitf("%s = getelementptr inbounds %s, %s* %s, i32 0, i32 %d",
                                fieldPtr, envLL, envLL, envCast, cap.EnvIndex)
                        // For ref captures: the field is a pointer to the original variable.
                        // For value captures: the field IS the variable's storage.
                        // Store the capture mode so lowerExpr/lowerAddr can handle
                        // the two cases differently.
                        e.cur.varSlots[cap.Var] = fieldPtr
                        // The field lives in this closure's GC-allocated
                        // environment, so a nested closure capturing the same
                        // variable shares it instead of taking a copy.
                        if e.cur.heapSlots == nil {
                                e.cur.heapSlots = make(map[*sema.LocalVar]bool)
                        }
                        e.cur.heapSlots[cap.Var] = true
                        if e.cur.captureModes == nil {
                                e.cur.captureModes = make(map[*sema.LocalVar]sema.CaptureMode)
                        }
                        e.cur.captureModes[cap.Var] = cap.Mode
                }
                paramIndex = 1
        }

        // Assign closure parameters to slots.
        for _, p := range v.Params {
                pt := e.llvmType(p.Type)
                slot := e.fresh("cp")
                e.emitf("%s = alloca %s", slot, pt)
                e.emitf("store %s %%%d, %s* %s", pt, paramIndex, pt, slot)
                e.cur.varSlots[p] = slot
                paramTypes = append(paramTypes, pt)
                paramIndex++
        }
        // Lower the body expression.
        bodyVal := e.lowerExpr(v.Body)
        retTy := e.llvmType(v.RetType)
        if retTy == "{}" {
                retTy = "void"
        }
        // The body's value is coerced to the declared return type, exactly as at
        // a function's trailing-expression boundary (see emitFunction). The body
        // of a closure annotated `-> T` may have a different numeric type from T:
        // `|| -> f64 { b }` loads the captured f32 into a float register, so the
        // `ret double` needs the `fpext` numericConvert inserts. Without this the
        // module reached llc with "'%crv.8' defined with type 'float' but expected
        // 'double'". A non-numeric pair (a reference, a string, a struct) is
        // returned unchanged by coerce. A body that produced no value - an
        // explicit `return` already terminated the block, or every branch of a
        // trailing if/else returned - has nothing to convert.
        if bodyVal != "" && v.RetType != nil && v.Body != nil {
                if bodyTy := v.Body.Type(); bodyTy != nil {
                        bodyVal = e.coerce(bodyVal, bodyTy, v.RetType)
                }
        }
        // Return the body value - but only when the body has not already
        // terminated the block. A `return` inside the body emits its own `ret`,
        // so emitting a second one here would leave two terminators in one
        // basic block (invalid IR, and `ret void` twice was exactly what a
        // `|| { return }` closure used to produce). This mirrors
        // emitSyncFunction, which guards its trailing return the same way.
        if e.cur.curBB == nil || !e.cur.curBB.terminated {
                switch {
                case retTy == "void":
                        e.emitf("ret void")
                case bodyVal != "":
                        e.emitf("ret %s %s", retTy, bodyVal)
                default:
                        // The body fell through without a value (e.g. every
                        // branch of a trailing if/else returned): hand back a
                        // zeroinitializer instead of emitting `ret i32 ` with no
                        // operand. The instruction is unreachable in that case,
                        // exactly as in emitSyncFunction's default arm.
                        e.emitf("ret %s zeroinitializer", retTy)
                }
        }
        // Emit all basic blocks to e.out.
        e.out.WriteString(fmt.Sprintf("define %s @%s(%s) {\n", retTy, v.FnName, strings.Join(paramTypes, ", ")))
        e.emitBlocks()
        e.out.WriteString("}\n\n")
        // Restore context.
        e.cur = savedCur
}

// emitAsyncClosureFunction lowers an async closure (with real awaits) into
// the async state-machine form. Mirrors emitAsyncFunction but additionally
// handles the closure environment:
//
//   - Non-capturing async closures: the closure's _create function takes
//     (params...) and returns Future<T>. The state struct contains the
//     state discriminator, params, locals, sub-future, and result fields.
//   - Capturing async closures: the closure's _create function takes
//     (i8* env, params...) and returns Future<T>. The state struct
//     additionally contains the env pointer as a field; the poll function
//     loads env_ptr from the state, sets up capture varSlots via GEP into
//     the env struct, then lowers the body as usual.
//
// The closure's value (returned by lowerExpr) is `@<fn>_create` (non-
// capturing) or `{ @<fn>_create, env_ptr }` (capturing). Calling the
// closure invokes _create, which produces a Future<T> that the caller can
// `await` or `block_on`.
func (e *Emitter) emitAsyncClosureFunction(v *sema.ClosureExpr, f *sema.Function) {
        // For non-capturing async closures, delegate to the existing
        // emitAsyncFunction — the closure Function has all the right fields
        // (Body, Params, InternalRet, RetType=Future<T>, LLVMName, etc.).
        if !v.HasEnv {
                // The closure Function's LLVMName is "kova_<fnName>"; emitAsyncFunction
                // uses it to derive _create and _poll names. We just call it.
                e.emitAsyncFunction(f)
                return
        }
        // Capturing async closures: we need to integrate env handling. We
        // extend the state struct to hold the env pointer (as a single i8*
        // field after the state discriminator), and the poll function sets up
        // capture varSlots by GEP-ing into the env struct.
        //
        // State struct layout:
        //   { i32 state, i8* env, <params>, <locals>, { i8*, i8* } sub, T result }
        //
        // _create signature: %future @<fn>_create(i8* env, params...)
        //   - allocates state struct, stores env_ptr, stores params, returns Future
        //
        // _poll signature: i8* @<fn>_poll(i8* state, i32* status_out)
        //   - loads env_ptr from state, sets up capture varSlots, lowers body

        // Set up async context.
        old := e.cur
        e.cur = &funcCtx{
                fn:       f,
                varSlots: make(map[*sema.LocalVar]string),
                isAsync:  true,
        }
        e.cur.bb = 0
        // Compute the state struct type name and field list.
        stateName := fmt.Sprintf("%%kova.async.%s.state", f.LLVMName)
        e.cur.stateTyName = stateName
        // Field 0: state discriminator
        e.cur.stateFields = append(e.cur.stateFields, asyncField{Name: "state", Ty: "i32"})
        // Field 1: env pointer (for capturing async closures).
        envFieldIdx := len(e.cur.stateFields)
        e.cur.stateFields = append(e.cur.stateFields, asyncField{Name: "env", Ty: "i8*"})
        // Params follow.
        paramStartIdx := len(e.cur.stateFields)
        for _, p := range f.Params {
                e.cur.stateFields = append(e.cur.stateFields, asyncField{
                        Name: p.Name, Ty: e.llvmType(p.Type),
                })
                e.cur.varSlots[p] = fmt.Sprintf("field:%d", len(e.cur.stateFields)-1)
        }
        // Walk the body to find locals.
        collector := &asyncLocalCollector{seen: make(map[*sema.LocalVar]bool)}
        collector.walkBlock(f.Body)
        for _, lv := range collector.locals {
                e.cur.stateFields = append(e.cur.stateFields, asyncField{
                        Name: lv.Name, Ty: e.llvmType(lv.Type),
                })
                e.cur.varSlots[lv] = fmt.Sprintf("field:%d", len(e.cur.stateFields)-1)
        }
        // Sub-future slot.
        e.cur.stateFields = append(e.cur.stateFields, asyncField{
                Name: "__sub_future", Ty: "{ i8* (i8*, i32*)*, i8* }",
        })
        // Result field.
        resultIdx := len(e.cur.stateFields)
        resTy := e.llvmType(f.InternalRet)
        e.cur.stateFields = append(e.cur.stateFields, asyncField{
                Name: "result", Ty: resTy,
        })
        // Emit the named struct type definition.
        var fields []string
        for _, fld := range e.cur.stateFields {
                fields = append(fields, fld.Ty)
        }
        e.out.WriteString(fmt.Sprintf("%s = type { %s }\n", stateName, strings.Join(fields, ", ")))

        // ---- Emit _create function ----
        // Signature: %future @<fn>_create(i8* env, params...)
        initName := f.LLVMName + "_create"
        e.resetBlocks()
        e.newBB("entry")
        // Build init params: i8* env first, then user params.
        var initParams []string
        initParams = append(initParams, "i8* %init.env")
        for i, p := range f.Params {
                initParams = append(initParams, fmt.Sprintf("%s %%init.%d", e.llvmType(p.Type), i))
        }
        // Allocate state struct.
        statePtrReg := e.fresh("state")
        e.emitf("%s = call i8* @kova_gc_alloc(i64 %d)", statePtrReg, sizeOfStruct(e.cur.stateFields))
        // Store env_ptr into state.field[envFieldIdx].
        envAddr := e.fresh("eaddr")
        e.emitf("%s = getelementptr inbounds %s, i8* %s, i32 0, i32 %d",
                envAddr, stateName, statePtrReg, envFieldIdx)
        e.emitf("store i8* %%init.env, i8** %s", envAddr)
        // Store params.
        for i, p := range f.Params {
                fieldIdx := paramStartIdx + i
                addrReg := e.fresh("paddr")
                e.emitf("%s = getelementptr inbounds %s, i8* %s, i32 0, i32 %d",
                        addrReg, stateName, statePtrReg, fieldIdx)
                fptrType := e.cur.stateFields[fieldIdx].Ty
                castReg := e.fresh("fptr")
                e.emitf("%s = bitcast i8* %s to %s*", castReg, addrReg, fptrType)
                e.emitf("store %s %%init.%d, %s* %s", e.llvmType(p.Type), i, fptrType, castReg)
        }
        // Initialize state=0.
        stateAddrReg := e.fresh("saddr")
        e.emitf("%s = getelementptr inbounds %s, i8* %s, i32 0, i32 0",
                stateAddrReg, stateName, statePtrReg)
        stateAddrCast := e.fresh("scast")
        e.emitf("%s = bitcast i8* %s to i32*", stateAddrCast, stateAddrReg)
        e.emitf("store i32 0, i32* %s", stateAddrCast)
        // Build Future<T> value: { poll_fn, state_ptr }.
        pollFnName := f.LLVMName + "_poll"
        futReg := e.fresh("fut")
        e.emitf("%s = insertvalue { i8* (i8*, i32*)*, i8* } undef, i8* (i8*, i32*)* @%s, 0",
                futReg, pollFnName)
        futReg2 := e.fresh("fut2")
        e.emitf("%s = insertvalue { i8* (i8*, i32*)*, i8* } %s, i8* %s, 1",
                futReg2, futReg, statePtrReg)
        e.emitf("ret { i8* (i8*, i32*)*, i8* } %s", futReg2)
        e.cur.curBB.terminated = true
        futTy := e.llvmType(f.RetType)
        e.out.WriteString(fmt.Sprintf("define %s @%s(%s) {\n", futTy, initName, strings.Join(initParams, ", ")))
        e.emitBlocks()
        e.out.WriteString("}\n\n")

        // ---- Emit _poll function ----
        // Signature: i8* @<fn>_poll(i8* %state, i32* %status_out)
        e.resetBlocks()
        e.cur.stateParam = "%st.0"
        e.newBB("entry")
        // Load state discriminator and switch on it.
        stateFieldAddr := e.fresh("sdaddr")
        e.emitf("%s = getelementptr inbounds %s, i8* %%st.0, i32 0, i32 0", stateFieldAddr, stateName)
        stateFieldCast := e.fresh("sdcast")
        e.emitf("%s = bitcast i8* %s to i32*", stateFieldCast, stateFieldAddr)
        stateVal := e.fresh("sdval")
        e.emitf("%s = load i32, i32* %s", stateVal, stateFieldCast)
        // Count await points.
        awaitCount := countAwaits(f.Body)
        bodyLabel := "body"
        endLabel := "poll_end"
        switchInstr := fmt.Sprintf("switch i32 %s, label %%%s [", stateVal, bodyLabel)
        for i := 0; i < awaitCount; i++ {
                switchInstr += fmt.Sprintf("\n    i32 %d, label %%resume_%d", i+1, i)
        }
        switchInstr += " ]"
        e.emitf("%s", switchInstr)
        e.cur.curBB.terminated = true
        // Body block: set up capture varSlots, then lower the body.
        e.newBB(bodyLabel)
        // Load env_ptr from state.field[envFieldIdx] and set up capture varSlots.
        if v.HasEnv {
                envLoadAddr := e.fresh("acenv.addr")
                e.emitf("%s = getelementptr inbounds %s, i8* %%st.0, i32 0, i32 %d",
                        envLoadAddr, stateName, envFieldIdx)
                envLoad := e.fresh("acenv.val")
                e.emitf("%s = load i8*, i8** %s", envLoad, envLoadAddr)
                // Cast env_ptr to env struct type.
                envLL := e.llvmType(v.EnvType)
                envCast := e.fresh("acenv.cast")
                e.emitf("%s = bitcast i8* %s to %s*", envCast, envLoad, envLL)
                // Set up varSlots for each capture: GEP into env struct.
                for _, cap := range v.Captures {
                        fieldPtr := e.fresh("accap.fp")
                        e.emitf("%s = getelementptr inbounds %s, %s* %s, i32 0, i32 %d",
                                fieldPtr, envLL, envLL, envCast, cap.EnvIndex)
                        e.cur.varSlots[cap.Var] = fieldPtr
                        // The field lives in this closure's GC-allocated
                        // environment, so a nested closure capturing the same
                        // variable shares it instead of taking a copy.
                        if e.cur.heapSlots == nil {
                                e.cur.heapSlots = make(map[*sema.LocalVar]bool)
                        }
                        e.cur.heapSlots[cap.Var] = true
                        if e.cur.captureModes == nil {
                                e.cur.captureModes = make(map[*sema.LocalVar]sema.CaptureMode)
                        }
                        e.cur.captureModes[cap.Var] = cap.Mode
                }
        }
        // Lower the body.
        trailingVal := e.lowerBlock(f.Body)
        // If body falls off the end without an explicit return, treat the
        // block's trailing expression as the return value (when present)
        // and store it into the result field. Otherwise default-return zero.
        if !e.cur.curBB.terminated {
                if f.InternalRet != nil && f.InternalRet.Kind != sema.TypeUnit {
                        var val string
                        if trailingVal != "" {
                                val = trailingVal
                        } else {
                                val = "zeroinitializer"
                        }
                        srcTy := f.InternalRet
                        if f.Body != nil && f.Body.Expr != nil && f.Body.Expr.Type() != nil {
                                srcTy = f.Body.Expr.Type()
                        }
                        val = e.coerce(val, srcTy, f.InternalRet)
                        resAddr := e.fresh("resaddr")
                        e.emitf("%s = getelementptr inbounds %s, i8* %%st.0, i32 0, i32 %d",
                                resAddr, stateName, resultIdx)
                        resCast := e.fresh("recast")
                        e.emitf("%s = bitcast i8* %s to %s*", resCast, resAddr, resTy)
                        e.emitf("store %s %s, %s* %s", resTy, val, resTy, resCast)
                }
                e.emitf("br label %%%s", endLabel)
        }
        // poll_end block.
        e.newBB(endLabel)
        doneStateAddr := e.fresh("dsdaddr")
        e.emitf("%s = getelementptr inbounds %s, i8* %%st.0, i32 0, i32 0", doneStateAddr, stateName)
        doneStateCast := e.fresh("dscast")
        e.emitf("%s = bitcast i8* %s to i32*", doneStateCast, doneStateAddr)
        e.emitf("store i32 -1, i32* %s", doneStateCast)
        e.emitf("store i32 1, i32* %%status_out")
        resAddr2 := e.fresh("res2addr")
        e.emitf("%s = getelementptr inbounds %s, i8* %%st.0, i32 0, i32 %d",
                resAddr2, stateName, resultIdx)
        if f.InternalRet == nil || f.InternalRet.Kind == sema.TypeUnit {
                e.emitf("ret i8* null")
        } else {
                e.emitf("ret i8* %s", resAddr2)
        }
        e.cur.curBB.terminated = true
        // Resume blocks (mirror emitAsyncFunction).
        for i := 0; i < awaitCount; i++ {
                e.newBB(fmt.Sprintf("resume_%d", i))
                e.emitf("br label %%body")
                e.cur.curBB.terminated = true
        }
        // Emit the poll function.
        e.out.WriteString(fmt.Sprintf("define i8* @%s(i8* %%st.0, i32* %%status_out) {\n", pollFnName))
        e.emitBlocks()
        e.out.WriteString("}\n\n")
        e.cur = old
}

// lowerSliceFromRefCoerce builds the { i8*, i64 } fat pointer that a slice
// value is, from a reference to a whole array (`&[T; N]`) or to a `Vec[T]`.
//
// A slice and a reference to an aggregate have different representations - the
// slice is a fat pointer, the reference a bare pointer - so no instruction can
// turn one into the other implicitly. Before this lowering existed the
// reference was passed as-is: `fn count(s: &[i32]) -> i32 { return len(s) }`
// called as `count(&a)` for `a = [10, 20, 30]` printed -886764008 (the callee
// read the length from an argument register the caller never filled) and
// `fn var(s: &[i32], i: i32) -> i32 { return s[i] }` called as `var(&a, 1)`
// printed 31518 (the index itself came from the wrong register). A literal
// index appeared to work only because the first word of the fat pointer the
// callee loads is the array's data pointer, which the caller had passed in the
// first argument register by accident.
//
// The two source shapes differ in where the length comes from:
//
//   - an array reference: the inner value *is* the array's address, so the
//     data word is that pointer bitcast to i8* and the length is the array's
//     static length, known at compile time;
//   - a Vec reference: the inner value points at the Vec's { i8* data,
//     i64 len, i64 cap } struct, so both words are loaded from it, which is
//     what makes a `&Vec[T]` slice see the Vec's current length.
func (e *Emitter) lowerSliceFromRefCoerce(v *sema.CoerceExpr) string {
        innerVal := e.lowerExpr(v.Inner)
        src := v.Inner.Type()
        var ptrReg, lenReg string
        if src != nil && src.Elem != nil && src.Elem.Kind == sema.TypeVec {
                dataAddr := e.fresh("sls.da")
                e.emitf("%s = getelementptr inbounds { i8*, i64, i64 }, { i8*, i64, i64 }* %s, i32 0, i32 0",
                        dataAddr, innerVal)
                ptrReg = e.fresh("sls.ptr")
                e.emitf("%s = load i8*, i8** %s", ptrReg, dataAddr)
                lenAddr := e.fresh("sls.la")
                e.emitf("%s = getelementptr inbounds { i8*, i64, i64 }, { i8*, i64, i64 }* %s, i32 0, i32 1",
                        lenAddr, innerVal)
                lenReg = e.fresh("sls.len")
                e.emitf("%s = load i64, i64* %s", lenReg, lenAddr)
        } else {
                arrLL := e.llvmType(src) // [N x T]*
                ptrReg = e.fresh("sls.ptr")
                e.emitf("%s = bitcast %s %s to i8*", ptrReg, arrLL, innerVal)
                n := 0
                if src != nil && src.Elem != nil {
                        n = src.Elem.Len
                }
                lenReg = fmt.Sprintf("%d", n)
        }
        fat0 := e.fresh("sls.f0")
        e.emitf("%s = insertvalue { i8*, i64 } undef, i8* %s, 0", fat0, ptrReg)
        fat1 := e.fresh("sls.f1")
        e.emitf("%s = insertvalue { i8*, i64 } %s, i64 %s, 1", fat1, fat0, lenReg)
        return fat1
}
