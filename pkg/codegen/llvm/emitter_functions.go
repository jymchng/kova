package llvm

import (
        "fmt"
        "strings"

        "github.com/kova/kova-compiler/pkg/sema"
)

// ---- Functions ----

func (e *Emitter) emitFunction(f *sema.Function) {
        if f.Decl == nil || f.Decl.Body == nil {
                // extern: emit declare
                e.emitExternDecl(f)
                return
        }
        // Skip generic functions that haven't been monomorphized — they have
        // no body to emit and their type info is incomplete.
        if f.IsGeneric && f.Body == nil {
                return
        }
        // An async fn that contains no await expressions is semantically
        // equivalent to a sync fn that returns T (not Future<T>). Lower it
        // through the sync path so callers don't need block_on. This also
        // preserves back-compat with examples that call async fns without
        // explicit awaiting.
        if f.IsAsync && f.HasAwaits {
                e.emitAsyncFunction(f)
                return
        }
        e.emitSyncFunction(f)
}

// emitAsyncFunction emits the three artifacts required for an async fn:
//  1. A named LLVM struct type for the state (params + locals + sub-future + result)
//  2. A `*_create(...)` init function that allocates and returns a Future<T>
//  3. A `*_poll(i8* state, i32* status_out) -> i8*` function that drives the
//     state machine, returning a pointer to the result on Ready (status=1)
//     or NULL on Pending (status=0).
func (e *Emitter) emitAsyncFunction(f *sema.Function) {
        // Set up async context
        old := e.cur
        e.cur = &funcCtx{
                fn:       f,
                varSlots: make(map[*sema.LocalVar]string),
                isAsync:  true,
        }
        e.cur.bb = 0
        // Compute the state struct type name and field list.
        // Layout: { i32 state, <params>, <locals>, { i8* poll, i8* state } sub, T result }
        stateName := fmt.Sprintf("%%kova.async.%s.state", f.LLVMName)
        if stateName == "" {
                stateName = "%kova.async." + f.Name + ".state"
        }
        e.cur.stateTyName = stateName
        // Field 0: state discriminator
        e.cur.stateFields = append(e.cur.stateFields, asyncField{Name: "state", Ty: "i32"})
        // Receiver (for async methods) and params follow.
        allParams := f.Params
        if f.IsMethod && f.Receiver != nil {
                allParams = append([]*sema.LocalVar{f.Receiver}, allParams...)
        }
        paramStartIdx := len(e.cur.stateFields)
        for _, p := range allParams {
                e.cur.stateFields = append(e.cur.stateFields, asyncField{
                        Name: p.Name, Ty: e.llvmType(p.Type),
                })
                // Register the param in varSlots so asyncVarAddr can find it.
                e.cur.varSlots[p] = fmt.Sprintf("field:%d", len(e.cur.stateFields)-1)
        }
        // Walk the body to find locals (let vars) that need state-struct slots.
        // We collect every local; proper liveness analysis is a future optimization.
        collector := &asyncLocalCollector{seen: make(map[*sema.LocalVar]bool)}
        collector.walkBlock(f.Body)
        for _, lv := range collector.locals {
                e.cur.stateFields = append(e.cur.stateFields, asyncField{
                        Name: lv.Name, Ty: e.llvmType(lv.Type),
                })
                // Remember the index so varSlots can map to the right GEP.
                // We use a placeholder; the actual GEP is computed on demand.
                e.cur.varSlots[lv] = fmt.Sprintf("field:%d", len(e.cur.stateFields)-1)
        }
        // Sub-future slot for awaiting other futures: { i8* poll, i8* state }
        subIdx := len(e.cur.stateFields)
        _ = subIdx // used by lowerAwaitExpr via name lookup
        e.cur.stateFields = append(e.cur.stateFields, asyncField{
                Name: "__sub_future", Ty: "{ i8* (i8*, i32*)*, i8* }",
        })
        // Result field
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

        // ---- Emit init function ----
        // Signature: %future @kova_async_<name>_create(param types...)
        //   - allocate state struct (via kova_gc_alloc)
        //   - store params
        //   - state = 0
        //   - return { poll_fn_ptr, state_ptr }
        initName := f.LLVMName + "_create"
        if f.LLVMName == "" {
                initName = "kova_async_" + f.Name + "_create"
        }
        // Reset BBs for the init function
        e.resetBlocks()
        e.newBB("entry")
        var initParams []string
        for i, p := range allParams {
                initParams = append(initParams, fmt.Sprintf("%s %%init.%d", e.llvmType(p.Type), i))
        }
        // Allocate state struct
        statePtrReg := e.fresh("state")
        e.emitf("%s = call i8* @kova_gc_alloc(i64 %d)", statePtrReg, sizeOfStruct(e.cur.stateFields))
        // Store each param into its field
        for i, p := range allParams {
                fieldIdx := paramStartIdx + i
                addrReg := e.fresh("paddr")
                e.emitf("%s = getelementptr inbounds %s, i8* %s, i32 0, i32 %d",
                        addrReg, stateName, statePtrReg, fieldIdx)
                // Cast i8* to field-pointer-type if needed
                fptrType := e.cur.stateFields[fieldIdx].Ty
                castReg := e.fresh("fptr")
                e.emitf("%s = bitcast i8* %s to %s*", castReg, addrReg, fptrType)
                e.emitf("store %s %%init.%d, %s* %s", e.llvmType(p.Type), i, fptrType, castReg)
        }
        // Initialize state=0 (already zeroed by gc_alloc, but explicit for clarity)
        stateAddrReg := e.fresh("saddr")
        e.emitf("%s = getelementptr inbounds %s, i8* %s, i32 0, i32 0",
                stateAddrReg, stateName, statePtrReg)
        stateAddrCast := e.fresh("scast")
        e.emitf("%s = bitcast i8* %s to i32*", stateAddrCast, stateAddrReg)
        e.emitf("store i32 0, i32* %s", stateAddrCast)
        // Build the Future<T> value: { poll_fn, state_ptr }
        pollFnName := f.LLVMName + "_poll"
        if f.LLVMName == "" {
                pollFnName = "kova_async_" + f.Name + "_poll"
        }
        pollFnCast := e.fresh("pollcast")
        e.emitf("%s = bitcast i8* (i8*, i32*)* @%s to i8*", pollFnCast, pollFnName)
        // Construct the struct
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
        _ = pollFnCast

        // ---- Emit poll function ----
        // Signature: i8* @kova_async_<name>_poll(i8* %state, i32* %status_out)
        e.resetBlocks()
        e.cur.stateParam = "%st.0"
        e.newBB("entry")
        // Load the state discriminator and switch on it.
        stateFieldAddr := e.fresh("sdaddr")
        e.emitf("%s = getelementptr inbounds %s, i8* %%st.0, i32 0, i32 0", stateFieldAddr, stateName)
        stateFieldCast := e.fresh("sdcast")
        e.emitf("%s = bitcast i8* %s to i32*", stateFieldCast, stateFieldAddr)
        stateVal := e.fresh("sdval")
        e.emitf("%s = load i32, i32* %s", stateVal, stateFieldCast)
        // Allocate await-point basic blocks. We don't know them upfront, so we
        // use an indirect approach: a switch on stateVal. For each known await
        // index N, we'll create a resume_N label. For the initial state 0, we
        // fall through to the body. We need to know the await count first.
        // Walk the body to count await points.
        awaitCount := countAwaits(f.Body)
        // Generate a switch instruction. The default is the "body" block (state 0).
        // Each resume point N+1 corresponds to await index N.
        bodyLabel := "body"
        endLabel := "poll_end"
        // First emit the switch
        switchInstr := fmt.Sprintf("switch i32 %s, label %%%s [", stateVal, bodyLabel)
        for i := 0; i < awaitCount; i++ {
                switchInstr += fmt.Sprintf("\n    i32 %d, label %%resume_%d", i+1, i)
        }
        switchInstr += " ]"
        e.emitf("%s", switchInstr)
        e.cur.curBB.terminated = true
        // Body block: lower the entire function body. When lowerExpr encounters
        // an AwaitExpr, it emits code that:
        //   - polls the sub-future
        //   - if Pending: stores state=N+1, sets *status_out=0, returns NULL
        //   - if Ready: extracts the result and continues
        e.newBB(bodyLabel)
        trailingVal := e.lowerBlock(f.Body)
        // If body falls off the end without an explicit return, treat the
        // block's trailing expression as the return value (when present)
        // and store it into the result field. Otherwise default-return zero.
        if !e.cur.curBB.terminated {
                if f.InternalRet != nil && f.InternalRet.Kind != sema.TypeUnit {
                        // Coerce the trailing value to InternalRet type (T, not Future<T>).
                        var val string
                        if trailingVal != "" {
                                val = trailingVal
                        } else {
                                val = "zeroinitializer"
                        }
                        // Determine the source type for coercion: the trailing expr's type,
                        // falling back to InternalRet for safety.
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
        // poll_end block: set status=1, mark state=-1, return result pointer
        e.newBB(endLabel)
        // Mark state as done
        doneStateAddr := e.fresh("dsdaddr")
        e.emitf("%s = getelementptr inbounds %s, i8* %%st.0, i32 0, i32 0", doneStateAddr, stateName)
        doneStateCast := e.fresh("dscast")
        e.emitf("%s = bitcast i8* %s to i32*", doneStateCast, doneStateAddr)
        e.emitf("store i32 -1, i32* %s", doneStateCast)
        // Set *status_out = 1
        e.emitf("store i32 1, i32* %%status_out")
        // Return pointer to result field
        resAddr2 := e.fresh("res2addr")
        e.emitf("%s = getelementptr inbounds %s, i8* %%st.0, i32 0, i32 %d",
                resAddr2, stateName, resultIdx)
        if f.InternalRet == nil || f.InternalRet.Kind == sema.TypeUnit {
                // Return NULL for unit-returning async fns (no payload)
                e.emitf("ret i8* null")
        } else {
                // Return the raw pointer (caller will cast and load)
                e.emitf("ret i8* %s", resAddr2)
        }
        e.cur.curBB.terminated = true

        // Resume blocks: for each await point N, emit a resume_N block.
        // In v1, these are only reached if a previous poll returned Pending at
        // await point N. They re-poll the saved sub-future and, if Ready,
        // continue execution from where the await left off. Since v1's
        // make_future always returns Ready on first poll, these blocks are
        // rarely exercised, but they must exist for the switch to be valid.
        //
        // For simplicity, each resume_N just branches back to the body block.
        // This is correct for v1 because:
        //   - The body block re-executes from the start, but the state field
        //     is now N+1, so... actually this would re-execute everything.
        //   - For v1, since awaits always return Ready immediately, the body
        //     runs to completion on the first poll. The resume_N case is
        //     unreachable in practice.
        // A proper implementation would save/restore the program counter
        // and locals. That's future work.
        for i := 0; i < awaitCount; i++ {
                e.newBB(fmt.Sprintf("resume_%d", i))
                // Re-poll the saved sub-future
                subFieldIdx := -1
                for j, fld := range e.cur.stateFields {
                        if fld.Name == "__sub_future" {
                                subFieldIdx = j
                                break
                        }
                }
                if subFieldIdx >= 0 {
                        subAddr := e.fresh("rs.subaddr")
                        e.emitf("%s = getelementptr inbounds %s, i8* %%st.0, i32 0, i32 %d",
                                subAddr, stateName, subFieldIdx)
                        subCast := e.fresh("rs.subcast")
                        e.emitf("%s = bitcast i8* %s to { i8* (i8*, i32*)*, i8* }*", subCast, subAddr)
                        subVal := e.fresh("rs.subval")
                        e.emitf("%s = load { i8* (i8*, i32*)*, i8* }, { i8* (i8*, i32*)*, i8* }* %s", subVal, subCast)
                        subPoll := e.fresh("rs.poll")
                        e.emitf("%s = extractvalue { i8* (i8*, i32*)*, i8* } %s, 0", subPoll, subVal)
                        subState := e.fresh("rs.state")
                        e.emitf("%s = extractvalue { i8* (i8*, i32*)*, i8* } %s, 1", subState, subVal)
                        statusSlot := e.fresh("rs.status")
                        e.emitf("%s = alloca i32", statusSlot)
                        e.emitf("store i32 0, i32* %s", statusSlot)
                        _ = e.fresh("rs.res")
                        // For v1 we just assume Ready and branch to the body to continue.
                        // This re-runs the body from scratch, which is wrong in general
                        // but works for v1's "always Ready" futures.
                }
                // Branch to the body block (re-runs from start; correct only for
                // futures that complete on first poll).
                e.emitf("br label %%body")
                e.cur.curBB.terminated = true
        }

        // Emit poll function
        e.out.WriteString(fmt.Sprintf("define i8* @%s(i8* %%st.0, i32* %%status_out) {\n", pollFnName))
        e.emitBlocks()
        e.out.WriteString("}\n\n")

        // Restore context
        e.cur = old
}

// emitSyncFunction is the original emitFunction body, renamed for clarity
// now that emitFunction dispatches between sync and async.
func (e *Emitter) emitSyncFunction(f *sema.Function) {
        // Set up context
        old := e.cur
        e.cur = &funcCtx{
                fn:       f,
                varSlots: make(map[*sema.LocalVar]string),
        }
        e.cur.bb = 0
        // Entry basic block
        e.newBB("entry")
        // Function signature
        var params []string
        allParams := f.Params
        if f.IsMethod && f.Receiver != nil {
                allParams = append([]*sema.LocalVar{f.Receiver}, allParams...)
        }
        for i, p := range allParams {
                pty := e.llvmType(p.Type)
                reg := fmt.Sprintf("%%arg.%d", i)
                params = append(params, pty+" "+reg)
        }
        retTy := e.llvmType(f.RetType)
        if retTy == "{}" {
                retTy = "void"
        }
        // Allocate stack slots for params (so we can take addresses)
        for i, p := range allParams {
                pty := e.llvmType(p.Type)
                slot := e.fresh("p")
                e.emitf("%s = alloca %s", slot, pty)
                e.emitf("store %s %%arg.%d, %s* %s", pty, i, pty, slot)
                e.cur.varSlots[p] = slot
        }
        // Lower body. A Kova function body is an expression, so its trailing
        // expression is the implicit return value and must be returned rather
        // than discarded.
        trailingVal := e.lowerBlock(f.Body)
        // Add return for void if not terminated
        if !e.cur.curBB.terminated {
                switch {
                case f.Name == "main":
                        // kova's main is wrapped to return i32 for the C runtime
                        e.emitf("ret i32 0")
                case f.RetType == nil || f.RetType.Kind == sema.TypeUnit:
                        e.emitf("ret void")
                case trailingVal != "":
                        // Return the trailing expression, coerced to the declared
                        // return type.
                        srcTy := f.RetType
                        if f.Body != nil && f.Body.Expr != nil && f.Body.Expr.Type() != nil {
                                srcTy = f.Body.Expr.Type()
                        }
                        val := e.coerce(trailingVal, srcTy, f.RetType)
                        if retTy == "void" {
                                // A zero-sized return type (a fieldless struct, or a
                                // `Never` function whose body fell through) is `void`
                                // in the LLVM signature, so there is no value to hand
                                // back: `ret void %sval.2` is not IR. The value carries
                                // no bits, and the caller materialises `undef` for the
                                // empty type (see lowerExpr).
                                e.emitf("ret void")
                        } else {
                                e.emitf("ret %s %s", retTy, val)
                        }
                default:
                        // Default-return zero
                        e.emitf("ret %s zeroinitializer", retTy)
                }
        }

        // Emit all basic blocks
        // An extern declaration names a symbol implemented outside Kova, so the
        // fallback is the declared name, never a `kova_` spelling: a wrong prefix
        // here is an undefined reference at link time for a symbol the source
        // does not mention.
        name := f.LLVMName
        if name == "" {
                name = f.Name
        }
        // Special case: user's `main` becomes `__kova_main`
        if f.Name == "main" {
                name = "__kova_main"
                // Override return type to i32 for compatibility with C main
                retTy = "i32"
        }
        e.out.WriteString(fmt.Sprintf("define %s @%s(%s) {\n", retTy, name, strings.Join(params, ", ")))
        e.emitBlocks()
        e.out.WriteString("}\n\n")
        e.cur = old
}

func (e *Emitter) emitExternDecl(f *sema.Function) {
        var params []string
        for _, p := range f.Params {
                params = append(params, e.llvmType(p.Type))
        }
        retTy := e.llvmType(f.RetType)
        if retTy == "{}" {
                retTy = "void"
        }
        name := f.LLVMName
        if name == "" {
                name = f.Name
        }
        e.declare(fmt.Sprintf("declare %s @%s(%s)\n", retTy, name, strings.Join(params, ", ")))
}

// ---- Basic blocks ----

func (e *Emitter) newBB(label string) *basicBlock {
        if e.cur == nil {
                return nil
        }
        // Track the previous block's label before switching to the new one.
        if e.cur.curBB != nil {
                e.cur.prevBBLabel = e.cur.curBB.label
        }
        id := e.cur.bb
        e.cur.bb++
        bb := &basicBlock{id: id, label: label}
        e.cur.bbs = append(e.cur.bbs, bb)
        e.cur.curBB = bb
        return bb
}

func (e *Emitter) emitf(format string, args ...any) {
        if e.cur == nil || e.cur.curBB == nil {
                return
        }
        line := fmt.Sprintf(format, args...)
        // An `alloca` is hoisted to the entry block instead of being written
        // where the lowering asked for it. An alloca in a loop body runs again
        // on every iteration and llc does not restore the stack pointer inside
        // the loop, so a `let` in a loop grows the frame by ~48 bytes per
        // iteration: 200k iterations of a plain string-building loop consumed
        // 9.6MB and died with SIGSEGV on the default 8MB stack. It also kept
        // every iteration's slot mapped, so every object those slots pointed at
        // stayed reachable and the collector reclaimed nothing. One slot per
        // lexical variable is what the source means: a `let` is re-initialised,
        // not re-addressed.
        if isAllocaInstr(line) {
                e.cur.allocas = append(e.cur.allocas, line)
                return
        }
        e.cur.curBB.code.WriteString("  " + line + "\n")
}

// isAllocaInstr reports whether line is an `alloca` instruction of the form
// `%reg = alloca <type>`. The left-hand side is matched structurally (a `%`
// register name with no whitespace in it) so an instruction that merely
// mentions an alloca in a comment or an operand cannot be mistaken for one.
func isAllocaInstr(line string) bool {
        eq := strings.Index(line, " = alloca ")
        if eq <= 1 || line[0] != '%' || strings.ContainsAny(line[:eq], " \t\n") {
                return false
        }
        return true
}

// emitBlocks writes e.cur's basic blocks to the module, with the hoisted
// allocas placed at the top of the entry block (see emitf). A hoisted alloca
// dominates every use the body makes of it, which is what makes the move
// legal; the frame is therefore sized once per function instead of once per
// loop iteration.
func (e *Emitter) emitBlocks() {
        for i, bb := range e.cur.bbs {
                e.out.WriteString(bb.label + ":\n")
                if i == 0 {
                        for _, a := range e.cur.allocas {
                                e.out.WriteString("  " + a + "\n")
                        }
                }
                e.out.WriteString(bb.code.String())
        }
}

// resetBlocks starts a fresh function body in the current context, clearing the
// block list and the hoisted allocas (they belong to exactly one function).
func (e *Emitter) resetBlocks() {
        e.cur.bbs = nil
        e.cur.allocas = nil
        e.cur.curBB = nil
        e.cur.prevBBLabel = ""
}

func (e *Emitter) fresh(prefix string) string {
        e.freshId++
        return fmt.Sprintf("%%%s.%d", prefix, e.freshId)
}

// emitDebugMetadata emits LLVM debug info metadata so that gdb/lldb can
// step through .kova source files. We emit a minimal DICompileUnit
// with file metadata for each source module.
func (e *Emitter) emitDebugMetadata() {
        e.out.WriteString("; Debug info metadata\n")
        // Emit DIFile entries for each source file
        fileId := 0
        for _, m := range e.prog.Modules {
                if m.SourcePath != "" {
                        e.out.WriteString(fmt.Sprintf("!%d = !DIFile(filename: \"%s\", directory: \".\")\n", fileId, m.SourcePath))
                        fileId++
                }
        }
        // Emit the compile unit
        e.out.WriteString(fmt.Sprintf("!llvm.dbg.cu = !{!%d}\n", fileId))
        e.out.WriteString(fmt.Sprintf("!%d = distinct !DICompileUnit(language: DW_LANG_C99, file: !0, producer: \"kova compiler 1.0\", isOptimized: false, runtimeVersion: 0, emissionKind: LineTablesOnly)\n", fileId))
        // Emit a basic DISubprogram for each function would go here.
        // For v1, we just emit the compile unit so debuggers can load the module.
        e.out.WriteString("\n")
}
