package llvm

import (
        "fmt"
        "strconv"
        "strings"

        "github.com/kova/kova-compiler/pkg/diagnostics"
        "github.com/kova/kova-compiler/pkg/sema"
)

// lowerBuiltin lowers a builtin call and owns the reference-counting
// bookkeeping for the handle temporaries its arguments build.
//
// A builtin lowers its arguments deep inside its own case branch
// (`case "println": e.lowerExpr(v.Args[0])`), so the wrapper takes the mark and
// then asks after the fact which of those arguments produced an owned handle
// (noteArgTemp reads the value back from lastVals, which lowerExpr records).
//
// Two families must not be released here:
//
//   - the Option/Result constructors (`Some`, `Ok`, `Err`), which insert the
//     value into the aggregate *without* a retain - the aggregate takes the
//     reference over, so releasing it would free the payload the value now
//     holds;
//   - anything returning a borrowed view (see returnsBorrowedView), whose
//     result may point into an argument's buffer.
func (e *Emitter) lowerBuiltin(v *sema.BuiltinExpr) string {
	mark := e.tempMark()
	res := e.lowerBuiltinInner(v)
	if !builtinTakesOverArg(v.Name) {
		for _, a := range v.Args {
			e.noteArgTemp(a)
		}
		e.releaseCallTemps(mark, v.Ty)
	} else {
		e.forgetTempsSince(mark)
	}
	return res
}

// builtinTakesOverArg reports whether a builtin stores its argument into a value
// without retaining it, so the argument's reference moves into that value and
// the caller must not release it.
func builtinTakesOverArg(name string) bool {
	switch name {
	case "some_ctor", "ok_ctor", "err_ctor":
		// `insertvalue` of the payload: the aggregate owns the reference.
		return true
	}
	return false
}

func (e *Emitter) lowerBuiltinInner(v *sema.BuiltinExpr) string {
        switch v.Name {
        case "print", "eprint":
                // Build a single argument by concatenating all parts
                stream := "stdout"
                if v.Name == "eprint" {
                        stream = "stderr"
                }
                for i, a := range v.Args {
                        e.printArg(a, stream, v.Name, i)
                }
                return ""
        case "println", "eprintln":
                stream := "stdout"
                if v.Name == "eprintln" {
                        stream = "stderr"
                }
                for i, a := range v.Args {
                        e.printArg(a, stream, v.Name, i)
                }
                // Newline
                if stream == "stdout" {
                        // The newline is a char written by the Kova runtime, so a
                        // program's stdout has exactly one writer and the bytes
                        // come out in call order (see std/runtime/format.kova).
                        e.emitf("call void @kova_print_char(i32 10)")
                } else {
                        e.emitf("call void @kova_eprint_str(i8* @.nl, i64 1)")
                }
                return ""
        case "panic":
                // Call kova_panic with the message
                if len(v.Args) > 0 {
                        msg := e.lowerExpr(v.Args[0])
                        ty := v.Args[0].Type()
                        if ty != nil && (ty.Kind == sema.TypeStrRef || ty.Kind == sema.TypeString) {
                                ptr := e.fresh("ptr")
                                e.emitf("%s = extractvalue %s %s, 0", ptr, e.llvmType(ty), msg)
                                e.emitf("call void @kova_panic(i8* %s)", ptr)
                        }
                }
                e.emitf("call void @exit(i32 1) noreturn")
                e.emitf("unreachable")
                e.cur.curBB.terminated = true
                return ""
        case "assert", "debug_assert":
                // assert(cond[, msg]) — if cond is false, call kova_panic
                // with the message (or a default "assertion failed" message
                // if no message was supplied), then exit(1).
                if len(v.Args) < 1 {
                        return ""
                }
                condVal := e.lowerExpr(v.Args[0])
                // Compare cond (i1) to 0 (false).
                failCmp := e.fresh("af.cmp")
                e.emitf("%s = icmp eq i1 %s, 0", failCmp, condVal)
                // Labels must NOT start with % — the br instruction
                // adds the leading % via the format string.
                e.freshId++
                passLabel := fmt.Sprintf("assert_pass%d", e.freshId)
                e.freshId++
                failLabel := fmt.Sprintf("assert_fail%d", e.freshId)
                e.emitf("br i1 %s, label %%%s, label %%%s", failCmp, failLabel, passLabel)
                // Fail block: call kova_panic with the message (or default).
                e.newBB(failLabel)
                if len(v.Args) >= 2 && v.Args[1] != nil {
                        msgVal := e.lowerExpr(v.Args[1])
                        ty := v.Args[1].Type()
                        if ty != nil && (ty.Kind == sema.TypeStrRef || ty.Kind == sema.TypeString) {
                                ptr := e.fresh("aptr")
                                e.emitf("%s = extractvalue %s %s, 0", ptr, e.llvmType(ty), msgVal)
                                e.emitf("call void @kova_panic(i8* %s)", ptr)
                        } else {
                                e.emitf("call void @kova_panic(i8* null)")
                        }
                } else {
                        // No message supplied — use a default.
                        e.emitf("call void @kova_panic(i8* null)")
                }
                e.emitf("call void @exit(i32 1) noreturn")
                e.emitf("unreachable")
                // Pass block: continue normally.
                e.newBB(passLabel)
                return ""
        case "len":
                if len(v.Args) == 1 {
                        arg := v.Args[0]
                        ty := arg.Type()
                        if ty == nil {
                                // The length of an untyped value used to be
                                // reported as a literal 0, which is a *wrong
                                // value* rather than a missing one: a `Vec`
                                // whose type was unresolved measured as empty.
                                // Record the failure and keep the placeholder so
                                // lowering can continue (emitter_failures.go).
                                // A unit argument is exempt: it has no length,
                                // and 0 is the only answer it could have.
                                if !intentionallyUntyped(arg) {
                                        e.failUntyped(arg, "the argument of `len`")
                                }
                                return "0"
                        }
                        val := e.lowerExpr(arg)
                        reg := e.fresh("len")
                        switch ty.Kind {
                        case sema.TypeArray:
                                return strconv.Itoa(ty.Len)
                        case sema.TypeStrRef, sema.TypeString, sema.TypeSlice, sema.TypeVec,
                                sema.TypeSet, sema.TypeHashMap:
                                // A `Vec<T>` is { data, len, cap } exactly like a slice, and
                                // a `Set<T>`/`HashMap<K, V>` is { buckets, len, cap } with its
                                // length in the same field, so one extractvalue serves all of
                                // them. Without this case they fell through to the "0"
                                // fallback below, so `let vs = for x in xs { .. }` followed by
                                // `len(vs)` printed 0 however many elements the loop
                                // collected - and a set or map comprehension did the same.
                                e.emitf("%s = extractvalue %s %s, 1", reg, e.llvmType(ty), val)
                                return reg
                        }
                }
                return "0"
        case "block_on":
                // block_on(future) -> T
                // Drives the future to completion with the inline poll loop
                // (lowerDriveFuture) and loads the result the Ready poll left
                // behind, or nothing for a unit-returning future.
                if len(v.Args) == 0 {
                        return "undef"
                }
                futReg := e.lowerExpr(v.Args[0])
                futTy := v.Args[0].Type()
                if futTy == nil || !futTy.IsFuture() {
                        return "undef"
                }
                resPtr := e.lowerDriveFuture(futReg, e.llvmType(futTy), "bo")
                outTy := v.Ty
                if outTy == nil || outTy.Kind == sema.TypeUnit {
                        return "undef" // no payload to load
                }
                outLL := e.llvmType(outTy)
                // Cast resPtr to <outTy>* and load
                castReg := e.fresh("bo.cast")
                e.emitf("%s = bitcast i8* %s to %s*", castReg, resPtr, outLL)
                valReg := e.fresh("bo.val")
                e.emitf("%s = load %s, %s* %s", valReg, outLL, outLL, castReg)
                return valReg
        case "spawn":
                // spawn(future) -> ()
                // v1 runs the future to completion immediately (there is no
                // executor), which is exactly what driving it does - the result
                // is discarded.
                if len(v.Args) == 0 {
                        return ""
                }
                futReg := e.lowerExpr(v.Args[0])
                futTy := v.Args[0].Type()
                if futTy == nil || !futTy.IsFuture() {
                        return ""
                }
                e.lowerDriveFuture(futReg, e.llvmType(futTy), "sp")
                return ""
        case "make_future":
                // make_future(value: T) -> Future<T>
                // Heap-allocates a slot, stores the value in it, and builds the
                // { poll, state } pair by hand: the state pointer *is* the slot,
                // and the poll function is @__ready_poll, which reports Ready and
                // returns its state pointer unchanged (defined in
                // std/runtime/runtime.kova, so the module needs nothing linked
                // in).
                if len(v.Args) == 0 {
                        return "undef"
                }
                val := e.lowerExpr(v.Args[0])
                valTy := v.Args[0].Type()
                if valTy == nil {
                        return "undef"
                }
                lt := e.llvmType(valTy)
                // Heap-allocate a slot of the right size and alignment.
                size, align := llvmTypeSizeAlign(lt)
                if size == 0 {
                        size = 1
                }
                _ = align
                slot := e.fresh("mf.slot")
                e.emitf("%s = call i8* @kova_gc_alloc(i64 %d)", slot, size)
                // Cast to <lt>* and store the value.
                castReg := e.fresh("mf.cast")
                e.emitf("%s = bitcast i8* %s to %s*", castReg, slot, lt)
                e.emitf("store %s %s, %s* %s", lt, val, lt, castReg)
                // Build the { poll, state } pair. struct Future<T> is
                // { i8* (i8*, i32*)*, i8* } and @__ready_poll has exactly that
                // signature, so the function is stored as a plain constant - no
                // call, and no runtime helper to link.
                futReg := e.fresh("mf.fut")
                e.emitf("%s = insertvalue { i8* (i8*, i32*)*, i8* } undef, i8* (i8*, i32*)* @__ready_poll, 0", futReg)
                futDone := e.fresh("mf.fut2")
                e.emitf("%s = insertvalue { i8* (i8*, i32*)*, i8* } %s, i8* %s, 1", futDone, futReg, slot)
                return futDone
        case "vec_new":
                // Vec::new[T]() -> Vec<T> = { null, 0, 0 }
                reg := e.fresh("vn")
                e.emitf("%s = insertvalue { i8*, i64, i64 } undef, i8* null, 0", reg)
                reg2 := e.fresh("vn2")
                e.emitf("%s = insertvalue { i8*, i64, i64 } %s, i64 0, 1", reg2, reg)
                reg3 := e.fresh("vn3")
                e.emitf("%s = insertvalue { i8*, i64, i64 } %s, i64 0, 2", reg3, reg2)
                return reg3
        case "hashmap_new", "set_new":
                // HashMap::new[K,V]() / Set::new[T]() -> { null, 0, 0 }
                reg := e.fresh("hn")
                e.emitf("%s = insertvalue { i8*, i64, i64 } undef, i8* null, 0", reg)
                reg2 := e.fresh("hn2")
                e.emitf("%s = insertvalue { i8*, i64, i64 } %s, i64 0, 1", reg2, reg)
                reg3 := e.fresh("hn3")
                e.emitf("%s = insertvalue { i8*, i64, i64 } %s, i64 0, 2", reg3, reg2)
                return reg3
        case "gc_collect":
                reg := e.fresh("gc")
                e.emitf("%s = call i64 @kova_gc_collect()", reg)
                return reg
        // Reference-counting counters. Each one reads a counter the runtime
        // keeps, so a program can assert on reclamation rather than trust it.
        case "gc_live_bytes", "gc_freed_bytes", "gc_alloc_count", "gc_free_count":
                reg := e.fresh("gcnt")
                e.emitf("%s = call i64 @kova_%s()", reg, v.Name)
                return reg
        case "arg_count":
                // arg_count() -> usize: how many arguments the program was given,
                // including its own name at index 0. @kova_arg_count is *defined*
                // in std/runtime/args.kova, which is compiled into every program,
                // so there is no `declare` for it - a symbol both declared and
                // defined in one module is rejected by llc.
                reg := e.fresh("argc")
                e.emitf("%s = call i64 @kova_arg_count()", reg)
                return reg
        case "arg":
                // arg(i: usize) -> String: the i-th argument, or the empty string
                // when i is out of range. @kova_arg hands back the { i8*, i64 }
                // slice and buildString wraps it in the owned String the type
                // says, so arg()'s result is reference-counted like any other
                // String the program holds.
                idx := e.lowerExpr(v.Args[0])
                pair := e.fresh("argpair")
                e.emitf("%s = call { i8*, i64 } @kova_arg(i64 %s)", pair, idx)
                ptr := e.fresh("arg.p")
                e.emitf("%s = extractvalue { i8*, i64 } %s, 0", ptr, pair)
                ln := e.fresh("arg.l")
                e.emitf("%s = extractvalue { i8*, i64 } %s, 1", ln, pair)
                return e.buildString(ptr, ln)
        // ---- std.fs built-in lowering ----
        case "fs_read_file":
                // Returns String { i8* ptr, i64 len, i64 cap }
                pathVal := e.lowerExpr(v.Args[0])
                pathPtr := e.fresh("rf.ptr")
                pathLen := e.fresh("rf.plen")
                e.emitf("%s = extractvalue { i8*, i64 } %s, 0", pathPtr, pathVal)
                e.emitf("%s = extractvalue { i8*, i64 } %s, 1", pathLen, pathVal)
                // Allocate output slots for data and len
                outDataSlot := e.fresh("rf.outd")
                e.emitf("%s = alloca i8*", outDataSlot)
                outLenSlot := e.fresh("rf.outl")
                e.emitf("%s = alloca i64", outLenSlot)
                // Call kova_fs_read_file(path, path_len, &out_data, &out_len) -> i32 err
                errReg := e.fresh("rf.err")
                e.emitf("%s = call i32 @kova_fs_read_file(i8* %s, i64 %s, i8** %s, i64* %s)",
                        errReg, pathPtr, pathLen, outDataSlot, outLenSlot)
                // Load data and len from output slots
                dataReg := e.fresh("rf.data")
                e.emitf("%s = load i8*, i8** %s", dataReg, outDataSlot)
                lenReg := e.fresh("rf.len")
                e.emitf("%s = load i64, i64* %s", lenReg, outLenSlot)
                // Build String { i8* data, i64 len, i64 cap=len }
                strReg := e.fresh("rf.str")
                e.emitf("%s = insertvalue { i8*, i64, i64 } undef, i8* %s, 0", strReg, dataReg)
                strReg2 := e.fresh("rf.str2")
                e.emitf("%s = insertvalue { i8*, i64, i64 } %s, i64 %s, 1", strReg2, strReg, lenReg)
                strReg3 := e.fresh("rf.str3")
                e.emitf("%s = insertvalue { i8*, i64, i64 } %s, i64 %s, 2", strReg3, strReg2, lenReg)
                return strReg3
        case "fs_write_file":
                pathVal := e.lowerExpr(v.Args[0])
                dataVal := e.lowerExpr(v.Args[1])
                pathPtr := e.fresh("wf.ptr")
                pathLen := e.fresh("wf.plen")
                e.emitf("%s = extractvalue { i8*, i64 } %s, 0", pathPtr, pathVal)
                e.emitf("%s = extractvalue { i8*, i64 } %s, 1", pathLen, pathVal)
                dataPtr := e.fresh("wf.dptr")
                dataLen := e.fresh("wf.dlen")
                e.emitf("%s = extractvalue { i8*, i64 } %s, 0", dataPtr, dataVal)
                e.emitf("%s = extractvalue { i8*, i64 } %s, 1", dataLen, dataVal)
                errReg := e.fresh("wf.err")
                e.emitf("%s = call i32 @kova_fs_write_file(i8* %s, i64 %s, i8* %s, i64 %s)",
                        errReg, pathPtr, pathLen, dataPtr, dataLen)
                return errReg
        case "fs_append_file":
                pathVal := e.lowerExpr(v.Args[0])
                dataVal := e.lowerExpr(v.Args[1])
                pathPtr := e.fresh("af.ptr")
                pathLen := e.fresh("af.plen")
                e.emitf("%s = extractvalue { i8*, i64 } %s, 0", pathPtr, pathVal)
                e.emitf("%s = extractvalue { i8*, i64 } %s, 1", pathLen, pathVal)
                dataPtr := e.fresh("af.dptr")
                dataLen := e.fresh("af.dlen")
                e.emitf("%s = extractvalue { i8*, i64 } %s, 0", dataPtr, dataVal)
                e.emitf("%s = extractvalue { i8*, i64 } %s, 1", dataLen, dataVal)
                errReg := e.fresh("af.err")
                e.emitf("%s = call i32 @kova_fs_append_file(i8* %s, i64 %s, i8* %s, i64 %s)",
                        errReg, pathPtr, pathLen, dataPtr, dataLen)
                return errReg
        case "fs_read_to_string_result":
                // (path: &str) -> Result<String, i32>
                // Result layout: { i8 is_ok, { i8*, i64, i64 } value, i32 err }
                // On success: is_ok=1, value=String, err=0.
                // On failure: is_ok=0, value=empty String, err=KOVA_IO_ERR_* code.
                pathVal := e.lowerExpr(v.Args[0])
                pathPtr := e.fresh("rts.ptr")
                pathLen := e.fresh("rts.plen")
                e.emitf("%s = extractvalue { i8*, i64 } %s, 0", pathPtr, pathVal)
                e.emitf("%s = extractvalue { i8*, i64 } %s, 1", pathLen, pathVal)
                // Allocate output slots.
                outDataSlot := e.fresh("rts.outd")
                e.emitf("%s = alloca i8*", outDataSlot)
                outLenSlot := e.fresh("rts.outl")
                e.emitf("%s = alloca i64", outLenSlot)
                outErrSlot := e.fresh("rts.oute")
                e.emitf("%s = alloca i32", outErrSlot)
                // Call kova_fs_read_to_string(path, path_len, &out_data, &out_len, &out_err).
                e.emitf("call void @kova_fs_read_to_string(i8* %s, i64 %s, i8** %s, i64* %s, i32* %s)",
                        pathPtr, pathLen, outDataSlot, outLenSlot, outErrSlot)
                dataReg := e.fresh("rts.data")
                e.emitf("%s = load i8*, i8** %s", dataReg, outDataSlot)
                lenReg := e.fresh("rts.len")
                e.emitf("%s = load i64, i64* %s", lenReg, outLenSlot)
                errReg := e.fresh("rts.err")
                e.emitf("%s = load i32, i32* %s", errReg, outErrSlot)
                // Build the String value (ptr, len, cap=len).
                strReg := e.fresh("rts.str")
                e.emitf("%s = insertvalue { i8*, i64, i64 } undef, i8* %s, 0", strReg, dataReg)
                strReg2 := e.fresh("rts.str2")
                e.emitf("%s = insertvalue { i8*, i64, i64 } %s, i64 %s, 1", strReg2, strReg, lenReg)
                strReg3 := e.fresh("rts.str3")
                e.emitf("%s = insertvalue { i8*, i64, i64 } %s, i64 %s, 2", strReg3, strReg2, lenReg)
                // Branch on err != 0 to choose Ok vs. Err.
                errCmp := e.fresh("rts.cmp")
                e.emitf("%s = icmp eq i32 %s, 0", errCmp, errReg)
                e.freshId++
                okLabel := fmt.Sprintf("rts_ok%d", e.freshId)
                e.freshId++
                errLabel := fmt.Sprintf("rts_err%d", e.freshId)
                e.freshId++
                endLabel := fmt.Sprintf("rts_end%d", e.freshId)
                e.emitf("br i1 %s, label %%%s, label %%%s", errCmp, okLabel, errLabel)
                // Ok branch: { i8 1, String, i32 0 }.
                e.newBB(okLabel)
                okRes := e.fresh("rts.ok")
                e.emitf("%s = insertvalue { i8, { i8*, i64, i64 }, i32 } undef, i8 1, 0", okRes)
                okRes2 := e.fresh("rts.ok2")
                e.emitf("%s = insertvalue { i8, { i8*, i64, i64 }, i32 } %s, { i8*, i64, i64 } %s, 1", okRes2, okRes, strReg3)
                okRes3 := e.fresh("rts.ok3")
                e.emitf("%s = insertvalue { i8, { i8*, i64, i64 }, i32 } %s, i32 0, 2", okRes3, okRes2)
                e.emitf("br label %%%s", endLabel)
                // Err branch: { i8 0, empty String, err }.
                e.newBB(errLabel)
                emptyStr := e.fresh("rts.empty")
                e.emitf("%s = insertvalue { i8*, i64, i64 } undef, i8* null, 0", emptyStr)
                emptyStr2 := e.fresh("rts.empty2")
                e.emitf("%s = insertvalue { i8*, i64, i64 } %s, i64 0, 1", emptyStr2, emptyStr)
                emptyStr3 := e.fresh("rts.empty3")
                e.emitf("%s = insertvalue { i8*, i64, i64 } %s, i64 0, 2", emptyStr3, emptyStr2)
                errRes := e.fresh("rts.errres")
                e.emitf("%s = insertvalue { i8, { i8*, i64, i64 }, i32 } undef, i8 0, 0", errRes)
                errRes2 := e.fresh("rts.errres2")
                e.emitf("%s = insertvalue { i8, { i8*, i64, i64 }, i32 } %s, { i8*, i64, i64 } %s, 1", errRes2, errRes, emptyStr3)
                errRes3 := e.fresh("rts.errres3")
                e.emitf("%s = insertvalue { i8, { i8*, i64, i64 }, i32 } %s, i32 %s, 2", errRes3, errRes2, errReg)
                e.emitf("br label %%%s", endLabel)
                // End: phi.
                e.newBB(endLabel)
                phiReg := e.fresh("rts.phi")
                e.emitf("%s = phi { i8, { i8*, i64, i64 }, i32 } [ %s, %%%s ], [ %s, %%%s ]",
                        phiReg, okRes3, okLabel, errRes3, errLabel)
                return phiReg
        case "fs_write_string_result", "fs_append_string_result":
                // (path: &str, data: &str) -> Result<i32, i32>
                // Ok(written) on success, Err(errno_code) on failure.
                isAppend := v.Name == "fs_append_string_result"
                fnSym := "@kova_fs_write_string"
                if isAppend {
                        fnSym = "@kova_fs_append_string"
                }
                pathVal := e.lowerExpr(v.Args[0])
                dataVal := e.lowerExpr(v.Args[1])
                pathPtr := e.fresh("wts.ptr")
                pathLen := e.fresh("wts.plen")
                e.emitf("%s = extractvalue { i8*, i64 } %s, 0", pathPtr, pathVal)
                e.emitf("%s = extractvalue { i8*, i64 } %s, 1", pathLen, pathVal)
                dataPtr := e.fresh("wts.dptr")
                dataLen := e.fresh("wts.dlen")
                e.emitf("%s = extractvalue { i8*, i64 } %s, 0", dataPtr, dataVal)
                e.emitf("%s = extractvalue { i8*, i64 } %s, 1", dataLen, dataVal)
                outWrittenSlot := e.fresh("wts.outw")
                e.emitf("%s = alloca i64", outWrittenSlot)
                outErrSlot := e.fresh("wts.oute")
                e.emitf("%s = alloca i32", outErrSlot)
                e.emitf("call void %s(i8* %s, i64 %s, i8* %s, i64 %s, i64* %s, i32* %s)",
                        fnSym, pathPtr, pathLen, dataPtr, dataLen, outWrittenSlot, outErrSlot)
                writtenReg := e.fresh("wts.written")
                e.emitf("%s = load i64, i64* %s", writtenReg, outWrittenSlot)
                errReg := e.fresh("wts.err")
                e.emitf("%s = load i32, i32* %s", errReg, outErrSlot)
                // Convert written (i64) to i32 for Ok(written). Truncation is
                // safe in practice since file writes never exceed 2^31 bytes
                // in our target environment.
                writtenI32 := e.fresh("wts.w32")
                e.emitf("%s = trunc i64 %s to i32", writtenI32, writtenReg)
                errCmp := e.fresh("wts.cmp")
                e.emitf("%s = icmp eq i32 %s, 0", errCmp, errReg)
                e.freshId++
                okLabel := fmt.Sprintf("wts_ok%d", e.freshId)
                e.freshId++
                errLabel := fmt.Sprintf("wts_err%d", e.freshId)
                e.freshId++
                endLabel := fmt.Sprintf("wts_end%d", e.freshId)
                e.emitf("br i1 %s, label %%%s, label %%%s", errCmp, okLabel, errLabel)
                // Ok: { i8 1, i32 written, i32 0 }.
                e.newBB(okLabel)
                okRes := e.fresh("wts.ok")
                e.emitf("%s = insertvalue { i8, i32, i32 } undef, i8 1, 0", okRes)
                okRes2 := e.fresh("wts.ok2")
                e.emitf("%s = insertvalue { i8, i32, i32 } %s, i32 %s, 1", okRes2, okRes, writtenI32)
                okRes3 := e.fresh("wts.ok3")
                e.emitf("%s = insertvalue { i8, i32, i32 } %s, i32 0, 2", okRes3, okRes2)
                e.emitf("br label %%%s", endLabel)
                // Err: { i8 0, i32 0, i32 err }.
                e.newBB(errLabel)
                errRes := e.fresh("wts.errres")
                e.emitf("%s = insertvalue { i8, i32, i32 } undef, i8 0, 0", errRes)
                errRes2 := e.fresh("wts.errres2")
                e.emitf("%s = insertvalue { i8, i32, i32 } %s, i32 0, 1", errRes2, errRes)
                errRes3 := e.fresh("wts.errres3")
                e.emitf("%s = insertvalue { i8, i32, i32 } %s, i32 %s, 2", errRes3, errRes2, errReg)
                e.emitf("br label %%%s", endLabel)
                // End: phi.
                e.newBB(endLabel)
                phiReg := e.fresh("wts.phi")
                e.emitf("%s = phi { i8, i32, i32 } [ %s, %%%s ], [ %s, %%%s ]",
                        phiReg, okRes3, okLabel, errRes3, errLabel)
                return phiReg
        case "fs_exists":
                pathVal := e.lowerExpr(v.Args[0])
                pathPtr := e.fresh("ex.ptr")
                pathLen := e.fresh("ex.plen")
                e.emitf("%s = extractvalue { i8*, i64 } %s, 0", pathPtr, pathVal)
                e.emitf("%s = extractvalue { i8*, i64 } %s, 1", pathLen, pathVal)
                reg := e.fresh("ex.res")
                e.emitf("%s = call i32 @kova_fs_exists(i8* %s, i64 %s)", reg, pathPtr, pathLen)
                // Convert i32 to i1
                breg := e.fresh("ex.bool")
                e.emitf("%s = icmp ne i32 %s, 0", breg, reg)
                return breg
        case "fs_mkdir":
                pathVal := e.lowerExpr(v.Args[0])
                pathPtr := e.fresh("mk.ptr")
                pathLen := e.fresh("mk.plen")
                e.emitf("%s = extractvalue { i8*, i64 } %s, 0", pathPtr, pathVal)
                e.emitf("%s = extractvalue { i8*, i64 } %s, 1", pathLen, pathVal)
                reg := e.fresh("mk.res")
                e.emitf("%s = call i32 @kova_fs_mkdir(i8* %s, i64 %s)", reg, pathPtr, pathLen)
                return reg
        case "fs_remove":
                pathVal := e.lowerExpr(v.Args[0])
                pathPtr := e.fresh("rm.ptr")
                pathLen := e.fresh("rm.plen")
                e.emitf("%s = extractvalue { i8*, i64 } %s, 0", pathPtr, pathVal)
                e.emitf("%s = extractvalue { i8*, i64 } %s, 1", pathLen, pathVal)
                reg := e.fresh("rm.res")
                e.emitf("%s = call i32 @kova_fs_remove(i8* %s, i64 %s)", reg, pathPtr, pathLen)
                return reg
        case "fs_rename":
                oldVal := e.lowerExpr(v.Args[0])
                newVal := e.lowerExpr(v.Args[1])
                oldPtr := e.fresh("rn.op")
                oldLen := e.fresh("rn.ol")
                e.emitf("%s = extractvalue { i8*, i64 } %s, 0", oldPtr, oldVal)
                e.emitf("%s = extractvalue { i8*, i64 } %s, 1", oldLen, oldVal)
                newPtr := e.fresh("rn.np")
                newLen := e.fresh("rn.nl")
                e.emitf("%s = extractvalue { i8*, i64 } %s, 0", newPtr, newVal)
                e.emitf("%s = extractvalue { i8*, i64 } %s, 1", newLen, newVal)
                reg := e.fresh("rn.res")
                e.emitf("%s = call i32 @kova_fs_rename(i8* %s, i64 %s, i8* %s, i64 %s)",
                        reg, oldPtr, oldLen, newPtr, newLen)
                return reg
        case "fs_file_size":
                pathVal := e.lowerExpr(v.Args[0])
                pathPtr := e.fresh("sz.ptr")
                pathLen := e.fresh("sz.plen")
                e.emitf("%s = extractvalue { i8*, i64 } %s, 0", pathPtr, pathVal)
                e.emitf("%s = extractvalue { i8*, i64 } %s, 1", pathLen, pathVal)
                reg := e.fresh("sz.res")
                e.emitf("%s = call i64 @kova_fs_file_size(i8* %s, i64 %s)", reg, pathPtr, pathLen)
                return reg
        // ---- std.string built-in lowering ----
        case "str_starts_with":
                a := e.lowerExpr(v.Args[0])
                b := e.lowerExpr(v.Args[1])
                ap, al, bp, bl := e.extractStrPtrLen(a, b)
                reg := e.fresh("sw.res")
                e.emitf("%s = call i32 @kova_str_starts_with(i8* %s, i64 %s, i8* %s, i64 %s)", reg, ap, al, bp, bl)
                breg := e.fresh("sw.bool")
                e.emitf("%s = icmp ne i32 %s, 0", breg, reg)
                return breg
        case "str_ends_with":
                a := e.lowerExpr(v.Args[0])
                b := e.lowerExpr(v.Args[1])
                ap, al, bp, bl := e.extractStrPtrLen(a, b)
                reg := e.fresh("ew.res")
                e.emitf("%s = call i32 @kova_str_ends_with(i8* %s, i64 %s, i8* %s, i64 %s)", reg, ap, al, bp, bl)
                breg := e.fresh("ew.bool")
                e.emitf("%s = icmp ne i32 %s, 0", breg, reg)
                return breg
        case "str_contains":
                a := e.lowerExpr(v.Args[0])
                b := e.lowerExpr(v.Args[1])
                ap, al, bp, bl := e.extractStrPtrLen(a, b)
                reg := e.fresh("ct.res")
                e.emitf("%s = call i32 @kova_str_contains(i8* %s, i64 %s, i8* %s, i64 %s)", reg, ap, al, bp, bl)
                breg := e.fresh("ct.bool")
                e.emitf("%s = icmp ne i32 %s, 0", breg, reg)
                return breg
        case "str_find":
                a := e.lowerExpr(v.Args[0])
                b := e.lowerExpr(v.Args[1])
                ap, al, bp, bl := e.extractStrPtrLen(a, b)
                reg := e.fresh("fd.res")
                e.emitf("%s = call i64 @kova_str_find(i8* %s, i64 %s, i8* %s, i64 %s)", reg, ap, al, bp, bl)
                return reg
        case "str_eq":
                a := e.lowerExpr(v.Args[0])
                b := e.lowerExpr(v.Args[1])
                ap, al, bp, bl := e.extractStrPtrLen(a, b)
                reg := e.fresh("eq.res")
                e.emitf("%s = call i32 @kova_str_eq(i8* %s, i64 %s, i8* %s, i64 %s)", reg, ap, al, bp, bl)
                breg := e.fresh("eq.bool")
                e.emitf("%s = icmp ne i32 %s, 0", breg, reg)
                return breg
        case "str_to_lower":
                s := e.lowerExpr(v.Args[0])
                sp, sl := e.extractStrPtrLenFromExpr(s, v.Args[0])
                ptrReg := e.fresh("tl.res")
                e.emitf("%s = call i8* @kova_str_to_lower(i8* %s, i64 %s)", ptrReg, sp, sl)
                return e.buildString(ptrReg, sl)
        case "str_to_upper":
                s := e.lowerExpr(v.Args[0])
                sp, sl := e.extractStrPtrLenFromExpr(s, v.Args[0])
                ptrReg := e.fresh("tu.res")
                e.emitf("%s = call i8* @kova_str_to_upper(i8* %s, i64 %s)", ptrReg, sp, sl)
                return e.buildString(ptrReg, sl)
        case "str_trim":
                s := e.lowerExpr(v.Args[0])
                sp, sl := e.extractStrPtrLenFromExpr(s, v.Args[0])
                // Trim start: get new offset
                startOff := e.fresh("tr.start")
                e.emitf("%s = call i64 @kova_str_trim_start(i8* %s, i64 %s)", startOff, sp, sl)
                // Adjust pointer: ptr + startOff
                adjPtr := e.fresh("tr.ptr")
                e.emitf("%s = getelementptr i8, i8* %s, i64 %s", adjPtr, sp, startOff)
                // Adjust length: sl - startOff
                adjLen := e.fresh("tr.len1")
                e.emitf("%s = sub i64 %s, %s", adjLen, sl, startOff)
                // Trim end: get new length
                endLen := e.fresh("tr.len2")
                e.emitf("%s = call i64 @kova_str_trim_end(i8* %s, i64 %s)", endLen, adjPtr, adjLen)
                return e.buildString(adjPtr, endLen)
        case "str_replace":
                s := e.lowerExpr(v.Args[0])
                oldVal := e.lowerExpr(v.Args[1])
                newVal := e.lowerExpr(v.Args[2])
                sp, sl := e.extractStrPtrLenFromExpr(s, v.Args[0])
                op, ol := e.extractStrPtrLenFromExpr(oldVal, v.Args[1])
                np, nl := e.extractStrPtrLenFromExpr(newVal, v.Args[2])
                ptrReg := e.fresh("rp.res")
                e.emitf("%s = call i8* @kova_str_replace(i8* %s, i64 %s, i8* %s, i64 %s, i8* %s, i64 %s)",
                        ptrReg, sp, sl, op, ol, np, nl)
                newLenReg := e.fresh("rp.len")
                e.emitf("%s = call i64 @strlen(i8* %s)", newLenReg, ptrReg)
                return e.buildString(ptrReg, newLenReg)
        case "str_repeat":
                s := e.lowerExpr(v.Args[0])
                nVal := e.lowerExpr(v.Args[1])
                sp, sl := e.extractStrPtrLenFromExpr(s, v.Args[0])
                ptrReg := e.fresh("rp.res")
                e.emitf("%s = call i8* @kova_str_repeat(i8* %s, i64 %s, i64 %s)", ptrReg, sp, sl, nVal)
                newLenReg := e.fresh("rp.len")
                e.emitf("%s = call i64 @strlen(i8* %s)", newLenReg, ptrReg)
                return e.buildString(ptrReg, newLenReg)
        case "str_split":
                s := e.lowerExpr(v.Args[0])
                d := e.lowerExpr(v.Args[1])
                // Handle both &str ({ i8*, i64 }) and String ({ i8*, i64, i64 })
                sp := e.fresh("sp.s")
                sl := e.fresh("sp.sl")
                sTy := v.Args[0].Type()
                if sTy != nil && sTy.Kind == sema.TypeString {
                        e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 0", sp, s)
                        e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 1", sl, s)
                } else {
                        e.emitf("%s = extractvalue { i8*, i64 } %s, 0", sp, s)
                        e.emitf("%s = extractvalue { i8*, i64 } %s, 1", sl, s)
                }
                dp := e.fresh("sp.dp")
                dl := e.fresh("sp.dl")
                dTy := v.Args[1].Type()
                if dTy != nil && dTy.Kind == sema.TypeString {
                        e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 0", dp, d)
                        e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 1", dl, d)
                } else {
                        e.emitf("%s = extractvalue { i8*, i64 } %s, 0", dp, d)
                        e.emitf("%s = extractvalue { i8*, i64 } %s, 1", dl, d)
                }
                resReg := e.fresh("sp.res")
                e.emitf("%s = call { i8*, i64 } @kova_str_split(i8* %s, i64 %s, i8* %s, i64 %s)",
                        resReg, sp, sl, dp, dl)
                partsPtr := e.fresh("sp.ptr")
                e.emitf("%s = extractvalue { i8*, i64 } %s, 0", partsPtr, resReg)
                countReg := e.fresh("sp.cnt")
                e.emitf("%s = extractvalue { i8*, i64 } %s, 1", countReg, resReg)
                // Build Vec<&str> = { i8* data, i64 len, i64 cap }
                vecReg := e.fresh("sp.vec")
                e.emitf("%s = insertvalue { i8*, i64, i64 } undef, i8* %s, 0", vecReg, partsPtr)
                vecReg2 := e.fresh("sp.vec2")
                e.emitf("%s = insertvalue { i8*, i64, i64 } %s, i64 %s, 1", vecReg2, vecReg, countReg)
                vecReg3 := e.fresh("sp.vec3")
                e.emitf("%s = insertvalue { i8*, i64, i64 } %s, i64 %s, 2", vecReg3, vecReg2, countReg)
                return vecReg3
        // ---- std.io built-in lowering ----
        case "io_read_line":
                resReg := e.fresh("io.res")
                e.emitf("%s = call { i8*, i64 } @kova_io_read_line()", resReg)
                ptrReg := e.fresh("io.ptr")
                e.emitf("%s = extractvalue { i8*, i64 } %s, 0", ptrReg, resReg)
                lenReg := e.fresh("io.len")
                e.emitf("%s = extractvalue { i8*, i64 } %s, 1", lenReg, resReg)
                return e.buildString(ptrReg, lenReg)
        case "io_read_line_result":
                // () -> Result<Option<String>, i32>
                // LLVM types:
                //   String      = { i8*, i64, i64 }
                //   Option<Str> = { i8, { i8*, i64, i64 } }
                //   Result<Opt, i32> = { i8, { i8, { i8*, i64, i64 } }, i32 }
                // Runtime returns:
                //   status=0 -> Ok(None)
                //   status=1 -> Ok(Some(line))
                //   status=2 -> Err(err)
                outDataSlot := e.fresh("irl.outd")
                e.emitf("%s = alloca i8*", outDataSlot)
                outLenSlot := e.fresh("irl.outl")
                e.emitf("%s = alloca i64", outLenSlot)
                statusSlot := e.fresh("irl.status")
                e.emitf("%s = alloca i32", statusSlot)
                errSlot := e.fresh("irl.err")
                e.emitf("%s = alloca i32", errSlot)
                e.emitf("call void @kova_io_read_line_result(i8** %s, i64* %s, i32* %s, i32* %s)",
                        outDataSlot, outLenSlot, statusSlot, errSlot)
                dataReg := e.fresh("irl.data")
                e.emitf("%s = load i8*, i8** %s", dataReg, outDataSlot)
                lenReg := e.fresh("irl.len")
                e.emitf("%s = load i64, i64* %s", lenReg, outLenSlot)
                statusReg := e.fresh("irl.status.r")
                e.emitf("%s = load i32, i32* %s", statusReg, statusSlot)
                errReg := e.fresh("irl.err.r")
                e.emitf("%s = load i32, i32* %s", errReg, errSlot)
                // Build the String value (used by Ok(Some) case; for other cases
                // we use an empty string placeholder).
                lineStr := e.fresh("irl.str")
                e.emitf("%s = insertvalue { i8*, i64, i64 } undef, i8* %s, 0", lineStr, dataReg)
                lineStr2 := e.fresh("irl.str2")
                e.emitf("%s = insertvalue { i8*, i64, i64 } %s, i64 %s, 1", lineStr2, lineStr, lenReg)
                lineStr3 := e.fresh("irl.str3")
                e.emitf("%s = insertvalue { i8*, i64, i64 } %s, i64 %s, 2", lineStr3, lineStr2, lenReg)
                // Empty String for the None / Err cases.
                emptyStr := e.fresh("irl.empty")
                e.emitf("%s = insertvalue { i8*, i64, i64 } undef, i8* null, 0", emptyStr)
                emptyStr2 := e.fresh("irl.empty2")
                e.emitf("%s = insertvalue { i8*, i64, i64 } %s, i64 0, 1", emptyStr2, emptyStr)
                emptyStr3 := e.fresh("irl.empty3")
                e.emitf("%s = insertvalue { i8*, i64, i64 } %s, i64 0, 2", emptyStr3, emptyStr2)
                // Branch on status: 0=EOF, 1=OkSome, 2=Err.
                e.freshId++
                eofLabel := fmt.Sprintf("irl_eof%d", e.freshId)
                e.freshId++
                someLabel := fmt.Sprintf("irl_some%d", e.freshId)
                e.freshId++
                errLabel := fmt.Sprintf("irl_err%d", e.freshId)
                e.freshId++
                eofCheckLabel := fmt.Sprintf("irl_eof_check%d", e.freshId)
                e.freshId++
                endLabel := fmt.Sprintf("irl_end%d", e.freshId)
                // if status == 0 -> eof, elif status == 1 -> some, else err.
                isEof := e.fresh("irl.iseof")
                e.emitf("%s = icmp eq i32 %s, 0", isEof, statusReg)
                e.emitf("br i1 %s, label %%%s, label %%%s", isEof, eofLabel, eofCheckLabel)
                e.newBB(eofLabel)
                // Ok(None) = { i8 1, { i8 0, empty_string }, i32 0 }
                noneOpt := e.fresh("irl.noneopt")
                e.emitf("%s = insertvalue { i8, { i8*, i64, i64 } } undef, i8 0, 0", noneOpt)
                noneOpt2 := e.fresh("irl.noneopt2")
                e.emitf("%s = insertvalue { i8, { i8*, i64, i64 } } %s, { i8*, i64, i64 } %s, 1", noneOpt2, noneOpt, emptyStr3)
                noneRes := e.fresh("irl.noneress")
                e.emitf("%s = insertvalue { i8, { i8, { i8*, i64, i64 } }, i32 } undef, i8 1, 0", noneRes)
                noneRes2 := e.fresh("irl.noneress2")
                e.emitf("%s = insertvalue { i8, { i8, { i8*, i64, i64 } }, i32 } %s, { i8, { i8*, i64, i64 } } %s, 1", noneRes2, noneRes, noneOpt2)
                noneRes3 := e.fresh("irl.noneress3")
                e.emitf("%s = insertvalue { i8, { i8, { i8*, i64, i64 } }, i32 } %s, i32 0, 2", noneRes3, noneRes2)
                e.emitf("br label %%%s", endLabel)
                // Some case: Ok(Some(line))
                e.newBB(eofCheckLabel)
                isSome := e.fresh("irl.issome")
                e.emitf("%s = icmp eq i32 %s, 1", isSome, statusReg)
                e.emitf("br i1 %s, label %%%s, label %%%s", isSome, someLabel, errLabel)
                e.newBB(someLabel)
                someOpt := e.fresh("irl.someopt")
                e.emitf("%s = insertvalue { i8, { i8*, i64, i64 } } undef, i8 1, 0", someOpt)
                someOpt2 := e.fresh("irl.someopt2")
                e.emitf("%s = insertvalue { i8, { i8*, i64, i64 } } %s, { i8*, i64, i64 } %s, 1", someOpt2, someOpt, lineStr3)
                someRes := e.fresh("irl.someress")
                e.emitf("%s = insertvalue { i8, { i8, { i8*, i64, i64 } }, i32 } undef, i8 1, 0", someRes)
                someRes2 := e.fresh("irl.someress2")
                e.emitf("%s = insertvalue { i8, { i8, { i8*, i64, i64 } }, i32 } %s, { i8, { i8*, i64, i64 } } %s, 1", someRes2, someRes, someOpt2)
                someRes3 := e.fresh("irl.someress3")
                e.emitf("%s = insertvalue { i8, { i8, { i8*, i64, i64 } }, i32 } %s, i32 0, 2", someRes3, someRes2)
                e.emitf("br label %%%s", endLabel)
                // Err case: Err(err) = { i8 0, { i8 0, empty_string }, i32 err }
                e.newBB(errLabel)
                errOpt := e.fresh("irl.erropt")
                e.emitf("%s = insertvalue { i8, { i8*, i64, i64 } } undef, i8 0, 0", errOpt)
                errOpt2 := e.fresh("irl.erropt2")
                e.emitf("%s = insertvalue { i8, { i8*, i64, i64 } } %s, { i8*, i64, i64 } %s, 1", errOpt2, errOpt, emptyStr3)
                errRes := e.fresh("irl.errress")
                e.emitf("%s = insertvalue { i8, { i8, { i8*, i64, i64 } }, i32 } undef, i8 0, 0", errRes)
                errRes2 := e.fresh("irl.errress2")
                e.emitf("%s = insertvalue { i8, { i8, { i8*, i64, i64 } }, i32 } %s, { i8, { i8*, i64, i64 } } %s, 1", errRes2, errRes, errOpt2)
                errRes3 := e.fresh("irl.errress3")
                e.emitf("%s = insertvalue { i8, { i8, { i8*, i64, i64 } }, i32 } %s, i32 %s, 2", errRes3, errRes2, errReg)
                e.emitf("br label %%%s", endLabel)
                // Phi the three results.
                e.newBB(endLabel)
                phiReg := e.fresh("irl.phi")
                e.emitf("%s = phi { i8, { i8, { i8*, i64, i64 } }, i32 } [ %s, %%%s ], [ %s, %%%s ], [ %s, %%%s ]",
                        phiReg, noneRes3, eofLabel, someRes3, someLabel, errRes3, errLabel)
                return phiReg
        case "io_read_all":
                resReg := e.fresh("ioa.res")
                e.emitf("%s = call { i8*, i64 } @kova_io_read_all()", resReg)
                ptrReg := e.fresh("ioa.ptr")
                e.emitf("%s = extractvalue { i8*, i64 } %s, 0", ptrReg, resReg)
                lenReg := e.fresh("ioa.len")
                e.emitf("%s = extractvalue { i8*, i64 } %s, 1", lenReg, resReg)
                return e.buildString(ptrReg, lenReg)
        case "io_eof":
                reg := e.fresh("ieof")
                e.emitf("%s = call i32 @kova_io_eof()", reg)
                breg := e.fresh("ieof.b")
                e.emitf("%s = icmp ne i32 %s, 0", breg, reg)
                return breg
        case "io_write_bytes":
                // io_write_bytes(bytes: &str/String) -> i64
                // Writes the raw bytes (no UTF-8 validation, no newline).
                sVal := e.lowerExpr(v.Args[0])
                sp, sl := e.extractStrPtrLenFromExpr(sVal, v.Args[0])
                reg := e.fresh("iow")
                e.emitf("%s = call i64 @kova_io_write_bytes(i8* %s, i64 %s)", reg, sp, sl)
                return reg
        case "string_new":
                // String::new() -> { null, 0, 0 }
                reg := e.fresh("sn")
                e.emitf("%s = insertvalue { i8*, i64, i64 } undef, i8* null, 0", reg)
                reg2 := e.fresh("sn2")
                e.emitf("%s = insertvalue { i8*, i64, i64 } %s, i64 0, 1", reg2, reg)
                reg3 := e.fresh("sn3")
                e.emitf("%s = insertvalue { i8*, i64, i64 } %s, i64 0, 2", reg3, reg2)
                return reg3
        // ---- Byte-level built-in functions ----
        case "byte_at":
                // byte_at(s: &str/String, index: i64) -> u8
                sVal := e.lowerExpr(v.Args[0])
                idxVal := e.lowerExpr(v.Args[1])
                // Coerce index to i64 (the runtime expects i64).
                idxTy := v.Args[1].Type()
                if idxTy != nil && idxTy.IsInteger() && e.llvmType(idxTy) != "i64" {
                        coerced := e.fresh("ba.idx")
                        if idxTy.IsSigned() {
                                e.emitf("%s = sext %s %s to i64", coerced, e.llvmType(idxTy), idxVal)
                        } else {
                                e.emitf("%s = zext %s %s to i64", coerced, e.llvmType(idxTy), idxVal)
                        }
                        idxVal = coerced
                }
                sp, _ := e.extractStrPtrLenFromExpr(sVal, v.Args[0])
                ptrReg := e.fresh("ba.ptr")
                e.emitf("%s = getelementptr inbounds i8, i8* %s, i64 %s", ptrReg, sp, idxVal)
                reg := e.fresh("ba.val")
                e.emitf("%s = load i8, i8* %s", reg, ptrReg)
                return reg
        case "byte_len":
                // byte_len(s: &str/String) -> i64
                sVal := e.lowerExpr(v.Args[0])
                _, sl := e.extractStrPtrLenFromExpr(sVal, v.Args[0])
                return sl
        case "bytes_equal":
                // bytes_equal(a: &str/String, b: &str/String) -> bool
                aVal := e.lowerExpr(v.Args[0])
                bVal := e.lowerExpr(v.Args[1])
                ap, al := e.extractStrPtrLenFromExpr(aVal, v.Args[0])
                bp, bl := e.extractStrPtrLenFromExpr(bVal, v.Args[1])
                reg := e.fresh("beq")
                e.emitf("%s = call i32 @kova_bytes_eq(i8* %s, i64 %s, i8* %s, i64 %s)", reg, ap, al, bp, bl)
                breg := e.fresh("beq.b")
                e.emitf("%s = icmp ne i32 %s, 0", breg, reg)
                return breg
        case "bytes_copy":
                // bytes_copy(dst_ptr: i8*, src: &str/String, n: i64) -> ()
                dstVal := e.lowerExpr(v.Args[0])
                srcVal := e.lowerExpr(v.Args[1])
                nVal := e.lowerExpr(v.Args[2])
                sp, _ := e.extractStrPtrLenFromExpr(srcVal, v.Args[1])
                e.emitf("call void @kova_bytes_copy(i8* %s, i8* %s, i64 %s)", dstVal, sp, nVal)
                return ""
        case "bytes_fill":
                // bytes_fill(dst_ptr: i8*, n: i64, val: u8/i32) -> ()
                dstVal := e.lowerExpr(v.Args[0])
                nVal := e.lowerExpr(v.Args[1])
                valVal := e.lowerExpr(v.Args[2])
                e.emitf("call void @kova_bytes_fill(i8* %s, i64 %s, i32 %s)", dstVal, nVal, valVal)
                return ""
        case "find_byte":
                // find_byte(s: &str/String, val: u8/i32) -> i64
                sVal := e.lowerExpr(v.Args[0])
                valVal := e.lowerExpr(v.Args[1])
                sp, sl := e.extractStrPtrLenFromExpr(sVal, v.Args[0])
                reg := e.fresh("fb")
                e.emitf("%s = call i64 @kova_bytes_find_byte(i8* %s, i64 %s, i32 %s)", reg, sp, sl, valVal)
                return reg
        case "count_byte":
                // count_byte(s: &str/String, val: u8/i32) -> i64
                sVal := e.lowerExpr(v.Args[0])
                valVal := e.lowerExpr(v.Args[1])
                sp, sl := e.extractStrPtrLenFromExpr(sVal, v.Args[0])
                reg := e.fresh("cb")
                e.emitf("%s = call i64 @kova_bytes_count_byte(i8* %s, i64 %s, i32 %s)", reg, sp, sl, valVal)
                return reg
        case "is_valid_utf8":
                // is_valid_utf8(bytes: &str/String) -> bool
                // Calls kova_is_valid_utf8(ptr, len). Returns true iff the byte
                // sequence is valid UTF-8 according to RFC 3629 (no overlongs,
                // surrogates, out-of-range code points, truncated sequences,
                // or invalid continuation bytes).
                sVal := e.lowerExpr(v.Args[0])
                sp, sl := e.extractStrPtrLenFromExpr(sVal, v.Args[0])
                reg := e.fresh("ivu")
                e.emitf("%s = call i32 @kova_is_valid_utf8(i8* %s, i64 %s)", reg, sp, sl)
                breg := e.fresh("ivu.b")
                e.emitf("%s = icmp ne i32 %s, 0", breg, reg)
                return breg
        case "utf8_char_count":
                // utf8_char_count(s: &str/String) -> i64
                // Returns the number of Unicode scalar values in `s`, or -1
                // if `s` is not valid UTF-8.
                sVal := e.lowerExpr(v.Args[0])
                sp, sl := e.extractStrPtrLenFromExpr(sVal, v.Args[0])
                reg := e.fresh("ucc")
                e.emitf("%s = call i64 @kova_utf8_char_count(i8* %s, i64 %s)", reg, sp, sl)
                return reg
        case "string_from_utf8":
                // String::from_utf8(bytes: &str/String) -> String
                // Validates the bytes as UTF-8; if valid, allocates a new
                // owned String containing a copy of the bytes. If invalid,
                // returns a String with ptr=null, len=0, cap=0 (the caller
                // should call is_valid_utf8 first to detect the error case).
                sVal := e.lowerExpr(v.Args[0])
                sp, sl := e.extractStrPtrLenFromExpr(sVal, v.Args[0])
                sliceReg := e.fresh("sfu")
                e.emitf("%s = call { i8*, i64 } @kova_string_from_utf8(i8* %s, i64 %s)", sliceReg, sp, sl)
                ptrReg := e.fresh("sfu.p")
                e.emitf("%s = extractvalue { i8*, i64 } %s, 0", ptrReg, sliceReg)
                lenReg := e.fresh("sfu.l")
                e.emitf("%s = extractvalue { i8*, i64 } %s, 1", lenReg, sliceReg)
                // Build the owned String { i8*, i64, i64 } with cap = len.
                return e.buildString(ptrReg, lenReg)
        case "some_ctor":
                // Some(val) -> Option<T> = { i8 1, T val }
                if len(v.Args) == 0 {
                        return "undef"
                }
                val := e.lowerExpr(v.Args[0])
                elemTy := v.Args[0].Type()
                if elemTy == nil {
                        return "undef"
                }
                elemLL := e.llvmType(elemTy)
                reg := e.fresh("some")
                e.emitf("%s = insertvalue { i8, %s } undef, i8 1, 0", reg, elemLL)
                reg2 := e.fresh("some2")
                e.emitf("%s = insertvalue { i8, %s } %s, %s %s, 1", reg2, elemLL, reg, elemLL, val)
                return reg2
        case "none":
                // None -> Option<T> = { i8 0, T zeroinitializer }
                // Use the function's return type if available (for context inference)
                elemLL := "i32" // default
                noneTy := v.Ty
                // Override with function return type context when the expression's
                // own type has Unit as the element (the default/placeholder).
                if e.cur.fn != nil && e.cur.fn.RetType != nil &&
                        e.cur.fn.RetType.Kind == sema.TypeOption && e.cur.fn.RetType.Elem != nil {
                        if noneTy == nil || noneTy.Elem == nil || noneTy.Elem.Kind == sema.TypeUnit {
                                noneTy = e.cur.fn.RetType
                                v.Ty = noneTy // Update so downstream code sees the correct type
                        }
                }
                if noneTy != nil && noneTy.Elem != nil {
                        elemLL = e.llvmType(noneTy.Elem)
                }
                reg := e.fresh("none")
                e.emitf("%s = insertvalue { i8, %s } undef, i8 0, 0", reg, elemLL)
                reg2 := e.fresh("none2")
                e.emitf("%s = insertvalue { i8, %s } %s, %s zeroinitializer, 1", reg2, elemLL, reg, elemLL)
                return reg2
        case "ok_ctor":
                // Ok(val) -> Result<T,E> = { i8 1, T val, E zeroinitializer }
                if len(v.Args) == 0 {
                        return "undef"
                }
                val := e.lowerExpr(v.Args[0])
                okTy := v.Args[0].Type()
                if okTy == nil {
                        return "undef"
                }
                okLL := e.llvmType(okTy)
                errLL := "i32" // default
                if v.Ty != nil && v.Ty.Output != nil {
                        errLL = e.llvmType(v.Ty.Output)
                }
                reg := e.fresh("ok")
                e.emitf("%s = insertvalue { i8, %s, %s } undef, i8 1, 0", reg, okLL, errLL)
                reg2 := e.fresh("ok2")
                e.emitf("%s = insertvalue { i8, %s, %s } %s, %s %s, 1", reg2, okLL, errLL, reg, okLL, val)
                return reg2
        case "err_ctor":
                // Err(err) -> Result<T,E> = { i8 0, T zeroinitializer, E err }
                if len(v.Args) == 0 {
                        return "undef"
                }
                val := e.lowerExpr(v.Args[0])
                errTy := v.Args[0].Type()
                if errTy == nil {
                        return "undef"
                }
                errLL := e.llvmType(errTy)
                okLL := "i32" // default
                if v.Ty != nil && v.Ty.Elem != nil {
                        okLL = e.llvmType(v.Ty.Elem)
                }
                reg := e.fresh("err")
                e.emitf("%s = insertvalue { i8, %s, %s } undef, i8 0, 0", reg, okLL, errLL)
                reg2 := e.fresh("err2")
                e.emitf("%s = insertvalue { i8, %s, %s } %s, %s %s, 2", reg2, okLL, errLL, reg, errLL, val)
                return reg2
        }
        return ""
}

// extractStrPtrLen extracts (ptr, len, ptr, len) from two &str values.
// Used by string comparison built-ins that take two &str arguments.
func (e *Emitter) extractStrPtrLen(aVal, bVal string) (ap, al, bp, bl string) {
        ap = e.fresh("sxp.ap")
        e.emitf("%s = extractvalue { i8*, i64 } %s, 0", ap, aVal)
        al = e.fresh("sxp.al")
        e.emitf("%s = extractvalue { i8*, i64 } %s, 1", al, aVal)
        bp = e.fresh("sxp.bp")
        e.emitf("%s = extractvalue { i8*, i64 } %s, 0", bp, bVal)
        bl = e.fresh("sxp.bl")
        e.emitf("%s = extractvalue { i8*, i64 } %s, 1", bl, bVal)
        return
}

// extractSingleStrPtrLen extracts (ptr, len) from a single &str or String value.
// For String ({ i8*, i64, i64 }), extracts fields 0 and 1.
// For &str ({ i8*, i64 }), extracts fields 0 and 1.
func (e *Emitter) extractSingleStrPtrLen(sVal string) (ptr, length string) {
        // Both &str and String have ptr at index 0 and len at index 1.
        // We use a generic approach: extractvalue with the first two fields
        // works for both { i8*, i64 } and { i8*, i64, i64 } because
        // extractvalue uses indices, not type matching.
        // However, LLVM IR requires the type in the instruction. Since we
        // can't determine the type here, we try both: first as &str, then
        // fall back to String. In practice, the LLVM optimizer handles this
        // if we just use the correct type.
        //
        // Since our built-in string functions receive &str arguments (string
        // literals and &str references), the type is { i8*, i64 }.
        // For String values, the caller should use extractvalue directly.
        ptr = e.fresh("sxp.s")
        e.emitf("%s = extractvalue { i8*, i64 } %s, 0", ptr, sVal)
        length = e.fresh("sxp.l")
        e.emitf("%s = extractvalue { i8*, i64 } %s, 1", length, sVal)
        return
}

// extractStrPtrLenFromExpr extracts (ptr, len) from a value, checking its
// sema type to determine whether it's &str ({ i8*, i64 }) or String
// ({ i8*, i64, i64 }). This avoids LLVM IR type mismatches.
func (e *Emitter) extractStrPtrLenFromExpr(val string, expr sema.Expr) (ptr, length string) {
	return e.strPtrLenByType(val, expr.Type())
}

// buildString constructs a String { i8* ptr, i64 len, i64 cap } from a ptr and len.
func (e *Emitter) buildString(ptr, length string) string {
        r1 := e.fresh("bs.1")
        e.emitf("%s = insertvalue { i8*, i64, i64 } undef, i8* %s, 0", r1, ptr)
        r2 := e.fresh("bs.2")
        e.emitf("%s = insertvalue { i8*, i64, i64 } %s, i64 %s, 1", r2, r1, length)
        r3 := e.fresh("bs.3")
        e.emitf("%s = insertvalue { i8*, i64, i64 } %s, i64 %s, 2", r3, r2, length)
        return r3
}

// printArg writes one argument of print/println/eprint/eprintln to `stream`.
//
// The stream is a property of the call, not of the value, so it is chosen once
// here and every case below spells its helper from that one name. It used to be
// honoured in the string case only: the integer, float, bool and char cases
// called the stdout helpers unconditionally, so `eprint(2.5)` put its digits on
// stdout and only the surrounding newline on stderr, while spec/10 documents
// `eprint(args...)` as "write to stderr". A program could not separate its
// diagnostics from its data for any type but text. The runtime keeps one
// formatter per type and one binding per descriptor (std/runtime/format.kova),
// so `print` and `eprint` can now differ only in where the bytes go.
func (e *Emitter) printArg(arg sema.Expr, stream, call string, index int) {
        ty := arg.Type()
        if ty == nil {
                // A print argument with no type used to be dropped here with a
                // bare `return`: the call emitted its other arguments and the
                // newline, so the program ran and printed nothing for this one,
                // with no diagnostic and exit status 0. Recorded instead, so the
                // CLI reports E-CG-001 and never builds the module (see
                // emitter_failures.go). Unit is the exception, and it is the same
                // `return`: a value with no value prints nothing, which is what
                // `println(())` has always done and still does.
                if !intentionallyUntyped(arg) {
                        e.failUntyped(arg, fmt.Sprintf("argument %d of `%s`", index+1, call))
                }
                return
        }
        // The helper family for this stream: `kova_print_*` writes fd 1,
        // `kova_eprint_*` writes fd 2. Both are defined for every printable
        // type, so no case has to know which stream it is on.
        sink := "kova_print"
        if stream != "stdout" {
                sink = "kova_eprint"
        }
        val := e.lowerExpr(arg)
        lt := e.llvmType(ty)
        switch {
        case ty.IsInteger():
                // An unsigned value prints through the u64 helper: the signed one
                // takes an int64_t and formats it with %lld, so a u64 above
                // i64::MAX printed as a negative number (`18446744073709551615u64`
                // printed -1). Below i64::MAX both helpers print the same digits,
                // so no existing output changes.
                if !ty.IsSigned() {
                        u64Reg := val
                        if lt != "i64" {
                                u64Reg = e.fresh("u64")
                                e.emitf("%s = zext %s %s to i64", u64Reg, lt, val)
                        }
                        e.emitf("call void @%s_u64(i64 %s)", sink, u64Reg)
                        break
                }
                // Cast to i64 for printing (but skip if already i64)
                if lt == "i64" {
                        e.emitf("call void @%s_int(i64 %s)", sink, val)
                } else {
                        i64Reg := e.fresh("i64")
                        if ty.IsSigned() {
                                e.emitf("%s = sext %s %s to i64", i64Reg, lt, val)
                        } else {
                                e.emitf("%s = zext %s %s to i64", i64Reg, lt, val)
                        }
                        e.emitf("call void @%s_int(i64 %s)", sink, i64Reg)
                }
        case ty.IsFloat():
                // Every float prints through the float helper, whose parameter is
                // a double, so anything narrower has to be widened first. This
                // used to test `ty.Kind == sema.TypeF32` only, which left an f16
                // (`half` in IR) passed unconverted: `let h: f16 = 2.5 as f16;
                // println(h)` checked clean and then died in llc with "'%ld.3'
                // defined with type 'half' but expected 'double'". Widening on
                // the IR type instead of on the sema kind is the same rule
                // lowerFormattedNumber already uses, so a new float width cannot
                // reintroduce the gap in one path and not the other.
                f64Reg := val
                if lt != "double" {
                        f64Reg = e.fresh("f64")
                        e.emitf("%s = fpext %s %s to double", f64Reg, lt, val)
                }
                e.emitf("call void @%s_float(double %s)", sink, f64Reg)
        case ty.IsBool():
                // zext i1 to i32 before calling the bool helper, whose parameter
                // is the C `int` a comparison produces.
                b32 := e.fresh("b32")
                e.emitf("%s = zext i1 %s to i32", b32, val)
                e.emitf("call void @%s_bool(i32 %s)", sink, b32)
        case ty.Kind == sema.TypeChar:
                e.emitf("call void @%s_char(i32 %s)", sink, val)
        case ty.Kind == sema.TypeStrRef, ty.Kind == sema.TypeString:
                ptrReg := e.fresh("sptr")
                lenReg := e.fresh("slen")
                e.emitf("%s = extractvalue %s %s, 0", ptrReg, lt, val)
                e.emitf("%s = extractvalue %s %s, 1", lenReg, lt, val)
                e.emitf("call void @%s_str(i8* %s, i64 %s)", sink, ptrReg, lenReg)
        }
}

// lowerInterp builds a String from interpolation parts. The result is a
// {i8*, i64, i64} value (matching Kova's String type). Each part is
// converted to a {i8*, i64} pair and concatenated via the runtime helper.
func (e *Emitter) lowerInterp(v *sema.InterpExpr) string {
        // Allocate a stack slot for the result String and initialize it empty.
        resTy := "{ i8*, i64, i64 }"
        resSlot := e.fresh("interp")
        e.emitf("%s = alloca %s", resSlot, resTy)
        // Initialize: ptr=null, len=0, cap=0
        zeroPtr := e.fresh("zp")
        e.emitf("%s = getelementptr inbounds %s, %s* %s, i32 0, i32 0", zeroPtr, resTy, resTy, resSlot)
        e.emitf("store i8* null, i8** %s", zeroPtr)
        zeroLen := e.fresh("zl")
        e.emitf("%s = getelementptr inbounds %s, %s* %s, i32 0, i32 1", zeroLen, resTy, resTy, resSlot)
        e.emitf("store i64 0, i64* %s", zeroLen)

        for _, p := range v.Parts {
                var partPtr, partLen string
                if p.IsExpr {
                        val := e.lowerExpr(p.Expr)
                        ty := p.Expr.Type()
                        if ty == nil {
                                // Either lowerExpr recorded the failure
                                // (E-CG-001) or the part is a unit, which has no
                                // text to contribute. A part with no type
                                // contributes no text either way.
                                continue
                        }
                        // A reference is displayed through its pointee, so
                        // `f"{&n:>5}"` formats the number: deref first, then run
                        // the ordinary chain on the loaded value.
                        for ty.Kind == sema.TypeRef && ty.Elem != nil {
                                loaded := e.fresh("deref")
                                e.emitf("%s = load %s, %s %s", loaded, e.llvmType(ty.Elem), e.llvmType(ty), val)
                                val = loaded
                                ty = ty.Elem
                        }
                        if ty.Kind == sema.TypeUnit {
                                // A call with no result contributes no text, and
                                // says so here rather than falling through to the
                                // same `continue` an unsupported type uses.
                                partPtr = "null"
                                partLen = "0"
                        } else if p.HasSpec && (ty.IsInteger() || ty.IsFloat()) {
                                // A numeric spec (width, fill, alignment, the
                                // `0` flag, a base or a float type) is applied
                                // by the runtime helper, which is the only place
                                // the decoded fields are turned into digits.
                                partPtr, partLen = e.lowerFormattedNumber(val, ty, p.SpecFields)
                        } else if ty.IsInteger() {
                                bufReg := e.fresh("ibuf")
                                e.emitf("%s = alloca [32 x i8]", bufReg)
                                ptrReg := e.fresh("ibufptr")
                                e.emitf("%s = getelementptr [32 x i8], [32 x i8]* %s, i32 0, i32 0", ptrReg, bufReg)
                                lt := e.llvmType(ty)
                                if !ty.IsSigned() {
                                        // Unsigned parts format through the unsigned
                                        // helper: kova_int_to_str takes an int64_t
                                        // and formats with %lld, so a u64 above
                                        // i64::MAX interpolated as -1.
                                        u64Reg := val
                                        if lt != "i64" {
                                                u64Reg = e.fresh("u64")
                                                e.emitf("%s = zext %s %s to i64", u64Reg, lt, val)
                                        }
                                        e.emitf("call void @kova_u64_to_str(i64 %s, i8* %s)", u64Reg, ptrReg)
                                } else if lt == "i64" {
                                        e.emitf("call void @kova_int_to_str(i64 %s, i8* %s)", val, ptrReg)
                                } else {
                                        i64Reg := e.fresh("i64")
                                        e.emitf("%s = sext %s %s to i64", i64Reg, lt, val)
                                        e.emitf("call void @kova_int_to_str(i64 %s, i8* %s)", i64Reg, ptrReg)
                                }
                                partPtr = ptrReg
                                // Compute actual strlen of the buffer
                                lenReg := e.fresh("slen")
                                e.emitf("%s = call i64 @strlen(i8* %s)", lenReg, ptrReg)
                                partLen = lenReg
                        } else if ty.IsBool() {
                                // Print bool as "true" or "false"
                                // Use a conditional to select the string literal
                                trueName := fmt.Sprintf("@.istr.%d", len(e.strs))
                                e.out.WriteString(fmt.Sprintf("%s = private unnamed_addr constant [5 x i8] c\"true\\00\"\n", trueName))
                                e.strs = append(e.strs, stringConst{Name: trueName, Value: "true"})
                                falseName := fmt.Sprintf("@.istr.%d", len(e.strs))
                                e.out.WriteString(fmt.Sprintf("%s = private unnamed_addr constant [6 x i8] c\"false\\00\"\n", falseName))
                                e.strs = append(e.strs, stringConst{Name: falseName, Value: "false"})
                                // Branch on the bool value
                                boolVal := e.fresh("bv")
                                e.emitf("%s = icmp eq i1 %s, 1", boolVal, val)
                                // Allocate a slot for the pointer
                                ptrSlot := e.fresh("bptr")
                                e.emitf("%s = alloca i8*", ptrSlot)
                                truePtr := e.fresh("btp")
                                e.emitf("%s = getelementptr [5 x i8], [5 x i8]* %s, i32 0, i32 0", truePtr, trueName)
                                falsePtr := e.fresh("bfp")
                                e.emitf("%s = getelementptr [6 x i8], [6 x i8]* %s, i32 0, i32 0", falsePtr, falseName)
                                // Select the right pointer
                                selReg := e.fresh("bsel")
                                e.emitf("%s = select i1 %s, i8* %s, i8* %s", selReg, boolVal, truePtr, falsePtr)
                                e.emitf("store i8* %s, i8** %s", selReg, ptrSlot)
                                partPtr = selReg
                                // Length: 4 for true, 5 for false
                                selLen := e.fresh("blen")
                                e.emitf("%s = select i1 %s, i64 4, i64 5", selLen, boolVal)
                                partLen = selLen
                        } else if ty.Kind == sema.TypeStrRef || ty.Kind == sema.TypeString {
                                partPtr = e.fresh("sptr")
                                partLen = e.fresh("slen")
                                e.emitf("%s = extractvalue %s %s, 0", partPtr, e.llvmType(ty), val)
                                e.emitf("%s = extractvalue %s %s, 1", partLen, e.llvmType(ty), val)
                        } else if ty.IsFloat() {
                                // Floats had no arm at all, so `f"{1.5}"` and
                                // `f"{score:.2f}"` contributed nothing and the
                                // text around them ran together. The default
                                // fields mean `%g`, which is what `println(1.5)`
                                // prints: one number must not have two
                                // spellings.
                                partPtr, partLen = e.lowerFormattedNumber(val, ty, sema.FormatFields{
                                        Base: 10, Prec: -1, Align: 1, Fill: ' ',
                                })
                        } else if ty.Kind == sema.TypeChar {
                                // A char's text form is the character, not the
                                // number behind it: `f"{c}"` must print what
                                // `println(c)` prints. Both go through
                                // kova_char_to_utf8, so the encoding lives once.
                                // (This arm used to zext the code point and call
                                // kova_int_to_str, so `f"{'e'}"` printed `101`
                                // and an interpolated newline became `10`.)
                                bufReg := e.fresh("cbuf")
                                e.emitf("%s = alloca [4 x i8]", bufReg)
                                ptrReg := e.fresh("cbufptr")
                                e.emitf("%s = getelementptr [4 x i8], [4 x i8]* %s, i32 0, i32 0", ptrReg, bufReg)
                                lenReg := e.fresh("clen")
                                e.emitf("%s = call i64 @kova_char_to_utf8(i32 %s, i8* %s)", lenReg, val, ptrReg)
                                partPtr = ptrReg
                                partLen = lenReg
                        } else {
                                continue
                        }
                        if p.HasSpec && ty.Kind != sema.TypeUnit {
                                // A spec on text -- a string, a bool or a char --
                                // pads the text the value already has. Only the
                                // field width, the alignment and the fill byte
                                // can be in play: FormatSpec.Check rejects a
                                // precision and the `0` flag for these kinds.
                                partPtr, partLen = e.lowerFormattedText(partPtr, partLen, p.SpecFields)
                        }
                } else {
                        // Literal string part: build a fresh global constant
                        name := fmt.Sprintf("@.istr.%d", len(e.strs))
                        esc := llvmEsc(p.Text)
                        e.out.WriteString(fmt.Sprintf("%s = private unnamed_addr constant [%d x i8] c\"%s\\00\"\n",
                                name, len(p.Text)+1, esc))
                        e.strs = append(e.strs, stringConst{Name: name, Value: p.Text})
                        partPtr = e.fresh("sptr")
                        e.emitf("%s = getelementptr [%d x i8], [%d x i8]* %s, i32 0, i32 0",
                                partPtr, len(p.Text)+1, len(p.Text)+1, name)
                        partLen = strconv.Itoa(len(p.Text))
                }
                // Load current ptr/len from the slot
                curPtrPtr := e.fresh("curpp")
                e.emitf("%s = getelementptr inbounds %s, %s* %s, i32 0, i32 0", curPtrPtr, resTy, resTy, resSlot)
                curPtr := e.fresh("curp")
                e.emitf("%s = load i8*, i8** %s", curPtr, curPtrPtr)
                curLenPtr := e.fresh("curlp")
                e.emitf("%s = getelementptr inbounds %s, %s* %s, i32 0, i32 1", curLenPtr, resTy, resTy, resSlot)
                curLen := e.fresh("curl")
                e.emitf("%s = load i64, i64* %s", curLen, curLenPtr)
                // Concatenate: returns a new i8* (or NULL if both inputs are empty)
                newPtr := e.fresh("newp")
                e.emitf("%s = call i8* @kova_str_concat(i8* %s, i64 %s, i8* %s, i64 %s)",
                        newPtr, curPtr, curLen, partPtr, partLen)
                // Update slot: ptr=newPtr, len=curLen+partLen, cap=curLen+partLen
                newLen := e.fresh("newl")
                e.emitf("%s = add i64 %s, %s", newLen, curLen, partLen)
                e.emitf("store i8* %s, i8** %s", newPtr, curPtrPtr)
                e.emitf("store i64 %s, i64* %s", newLen, curLenPtr)
        }
        // Load final value
        ld := e.fresh("interpval")
        e.emitf("%s = load %s, %s* %s", ld, resTy, resTy, resSlot)
        return ld
}

func (e *Emitter) isBoolConst(_ sema.Expr) bool { return false }

// lowerFormattedNumber renders a number through the runtime's format helper,
// returning the buffer and its byte length. num is the value's register and ty
// its type; f is the spec decoded by the checker.
//
// Every field is passed as an i64 -- including the base, the alignment, the
// fill byte and the `0` flag -- so the runtime never parses spec text and the
// compiler never formats digits. The one implementation of the grammar is
// sema.ParseFormatSpec and the one implementation of the digits is
// std/runtime/format.kova.
func (e *Emitter) lowerFormattedNumber(num string, ty *sema.Type, f sema.FormatFields) (string, string) {
        lenSlot := e.fresh("fmtlen")
        e.emitf("%s = alloca i64", lenSlot)
        lt := e.llvmType(ty)
        ptr := e.fresh("fmtp")
        if ty.IsFloat() {
                d := num
                if lt != "double" {
                        d = e.fresh("f64")
                        e.emitf("%s = fpext %s %s to double", d, lt, num)
                }
                e.emitf("%s = call i8* @kova_fmt_f64(double %s, i64 %d, i64 %d, i64 %d, i64 %d, i64 %d, i64 %d, i64* %s)",
                        ptr, d, f.Prec, f.FloatT, f.Width, f.Align, f.Fill, f.Zero, lenSlot)
        } else if ty.IsSigned() {
                v64 := num
                if lt != "i64" {
                        v64 = e.fresh("i64")
                        e.emitf("%s = sext %s %s to i64", v64, lt, num)
                }
                e.emitf("%s = call i8* @kova_fmt_int(i64 %s, i64 %d, i64 %d, i64 %d, i64 %d, i64 %d, i64 %d, i64* %s)",
                        ptr, v64, f.Base, f.Upper, f.Width, f.Align, f.Fill, f.Zero, lenSlot)
        } else {
                // An unsigned value goes through kova_fmt_uint: kova_fmt_int
                // takes an int64_t, so a u64 above i64::MAX would come out as a
                // negative number, which is the reason kova_u64_to_str exists
                // for the unformatted path.
                v64 := num
                if lt != "i64" {
                        v64 = e.fresh("u64")
                        e.emitf("%s = zext %s %s to i64", v64, lt, num)
                }
                e.emitf("%s = call i8* @kova_fmt_uint(i64 %s, i64 %d, i64 %d, i64 %d, i64 %d, i64 %d, i64 %d, i64* %s)",
                        ptr, v64, f.Base, f.Upper, f.Width, f.Align, f.Fill, f.Zero, lenSlot)
        }
        ln := e.fresh("fmtl")
        e.emitf("%s = load i64, i64* %s", ln, lenSlot)
        return ptr, ln
}

// lowerFormattedText pads text that already has its final content, which is how
// a spec applies to a string, a bool or a char. The length the helper reports is
// the padded length, so the String this becomes reports the same `len()` as the
// literal it prints.
func (e *Emitter) lowerFormattedText(ptrReg, lenReg string, f sema.FormatFields) (string, string) {
        lenSlot := e.fresh("padlen")
        e.emitf("%s = alloca i64", lenSlot)
        ptr := e.fresh("padp")
        e.emitf("%s = call i8* @kova_fmt_str(i8* %s, i64 %s, i64 %d, i64 %d, i64 %d, i64* %s)",
                ptr, ptrReg, lenReg, f.Width, f.Align, f.Fill, lenSlot)
        ln := e.fresh("padl")
        e.emitf("%s = load i64, i64* %s", ln, lenSlot)
        return ptr, ln
}

// Helper: escape a string for an LLVM IR `c"..."` constant.
//
// LLVM's c"..." syntax understands only `\XX` two-digit hex escapes (and
// `\\`); a backslash before any other byte is kept literally, so the `\"` this
// helper used to emit for a quote did not escape it at all - the quote ended
// the string early, the parsed byte count no longer matched the declared array
// length, and llc rejected the module with
//   constant expression type mismatch: got type '[2 x i8]' but expected '[4 x i8]'
// for `let s = "a\"b"`. Emit every byte that is not a safe printable ASCII
// character as `\XX` instead. That is unambiguous because the lexer consumes
// exactly two hex digits, so a following hex digit (the 'A' in `\0A` + "A")
// stays its own byte.
func llvmEsc(s string) string {
        var b strings.Builder
        for _, c := range []byte(s) {
                switch {
                case c >= 32 && c < 127 && c != '"' && c != '\\':
                        b.WriteByte(c)
                default:
                        b.WriteString(fmt.Sprintf("\\%02X", c))
                }
        }
        return b.String()
}

// Add diagnostic span helper import
var _ = diagnostics.Span{}
