package llvm

import (
        "fmt"
        "strconv"

        "github.com/kova/kova-compiler/pkg/diagnostics"
        "github.com/kova/kova-compiler/pkg/sema"
)

// ---- Block lowering ----

func (e *Emitter) lowerBlock(b *sema.Block) string {
        if b == nil {
                return ""
        }
        for _, s := range b.Stmts {
                e.lowerStmt(s)
        }
        var lastVal string
        // Skip trailing-expr emission if the block is already terminated
        // (e.g. the last statement was a return, panic, or break).
        if b.Expr != nil && !(e.cur.curBB != nil && e.cur.curBB.terminated) {
                lastVal = e.lowerExpr(b.Expr)
        }
        return lastVal
}

func (e *Emitter) lowerStmt(s sema.Stmt) {
        // If the current basic block is already terminated (e.g. by
        // a preceding return, panic, or break), skip emitting this
        // statement. This is the standard "unreachable code" guard
        // — the LLVM IR would be invalid if we kept emitting into a
        // terminated block.
        if e.cur.curBB != nil && e.cur.curBB.terminated {
                return
        }
        switch v := s.(type) {
        case *sema.LetStmt:
                if v.Var != nil {
                        pty := e.llvmType(v.Ty)
                        // In async mode, locals live in the state struct (already
                        // promoted by asyncLocalCollector). The varSlots map already
                        // points to the field index; we just store the init value.
                        if e.cur.isAsync {
                                if v.Init != nil {
                                        val := e.lowerExpr(v.Init)
                                        val = e.coerce(val, v.Init.Type(), v.Ty)
                                        addr, ok := e.asyncVarAddr(v.Var)
                                        if ok {
                                                // Cast i8* addr to <pty>*
                                                castReg := e.fresh("vc")
                                                e.emitf("%s = bitcast i8* %s to %s*", castReg, addr, pty)
                                                e.emitf("store %s %s, %s* %s", pty, val, pty, castReg)
                                        }
                                }
                        } else {
                                slot := e.fresh("v")
                                e.emitf("%s = alloca %s", slot, pty)
                                e.cur.varSlots[v.Var] = slot
                                if v.Init != nil {
                                        val := e.lowerExpr(v.Init)
                                        val = e.coerce(val, v.Init.Type(), v.Ty)
                                        // The initializer may have diverged (a
                                        // `panic(...)`, `return`, or a match
                                        // every arm of which diverges). The
                                        // binding is then unreachable and has
                                        // no value to store.
                                        if e.cur.curBB == nil || !e.cur.curBB.terminated {
                                                e.emitf("store %s %s, %s* %s", pty, val, pty, slot)
                                        }
                                }
                        }
                }
        case *sema.ExprStmt:
                _ = e.lowerExpr(v.X)
        case *sema.ReturnStmt:
                if e.cur.isAsync {
                        // Store the return value into the state struct's result field,
                        // then branch to the poll_end block. The poll_end block sets
                        // status=Ready and returns the result pointer.
                        resFieldIdx := -1
                        for i, fld := range e.cur.stateFields {
                                if fld.Name == "result" {
                                        resFieldIdx = i
                                        break
                                }
                        }
                        if v.Value != nil && resFieldIdx >= 0 {
                                val := e.lowerExpr(v.Value)
                                ty := v.Value.Type()
                                lt := e.llvmType(ty)
                                // Coerce to internal return type (T, not Future<T>)
                                val = e.coerce(val, ty, e.cur.fn.InternalRet)
                                addr := e.fresh("rsaddr")
                                e.emitf("%s = getelementptr inbounds %s, i8* %s, i32 0, i32 %d",
                                        addr, e.cur.stateTyName, e.cur.stateParam, resFieldIdx)
                                cast := e.fresh("rscast")
                                e.emitf("%s = bitcast i8* %s to %s*", cast, addr, lt)
                                e.emitf("store %s %s, %s* %s", lt, val, lt, cast)
                        }
                        e.emitf("br label %%poll_end")
                        e.cur.curBB.terminated = true
                } else if v.Value == nil {
                        // Bare return: check function's return type.
                        // For main() (which returns i32 for C ABI), emit ret i32 0.
                        // For void/unit functions, emit ret void.
                        if e.cur.fn != nil && e.cur.fn.Name == "main" {
                                e.emitf("ret i32 0")
                        } else if e.cur.fn != nil && e.cur.fn.RetType != nil && e.cur.fn.RetType.Kind != sema.TypeUnit {
                                lt := e.llvmType(e.cur.fn.RetType)
                                if lt == "{}" || lt == "void" {
                                        e.emitf("ret void")
                                } else {
                                        e.emitf("ret %s zeroinitializer", lt)
                                }
                        } else {
                                e.emitf("ret void")
                        }
                } else {
                        val := e.lowerExpr(v.Value)
                        ty := v.Value.Type()
                        retTy := e.cur.fn.RetType
                        if retTy == nil {
                                retTy = ty
                        }
                        // If the expression type and function return type differ but
                        // have the same Kind (e.g., Result<i32, Unit> vs Result<i32, i32>),
                        // we need to reconstruct the value with the correct type.
                        // For Result/Option, this means rebuilding the struct with
                        // the function's expected sub-types.
                        if ty != nil && retTy != nil && ty.Kind == retTy.Kind &&
                                (ty.Kind == sema.TypeResult || ty.Kind == sema.TypeOption) {
                                // Skip rebuild if types are identical (same LLVM representation)
                                if e.llvmType(ty) != e.llvmType(retTy) {
                                        val = e.rebuildResultValue(val, ty, retTy)
                                }
                        }
                        // Also handle cases where expression is Never (panic) — use retTy
                        if ty != nil && ty.Kind == sema.TypeNever {
                                // Never unifies with anything; emit the return type's zero
                                lt := e.llvmType(retTy)
                                if lt == "{}" || lt == "void" {
                                        e.emitf("ret void")
                                } else {
                                        e.emitf("ret %s zeroinitializer", lt)
                                }
                        } else {
                                // Coerce the value to the function's return type if needed.
                                // This handles cases like `return -1` in a function that
                                // returns i64, where the literal -1 defaults to i32.
                                val = e.coerce(val, ty, retTy)
                                lt := e.llvmType(retTy)
                                if lt == "{}" || lt == "void" {
                                        e.emitf("ret void")
                                } else {
                                        e.emitf("ret %s %s", lt, val)
                                }
                        }
                }
                e.cur.curBB.terminated = true
        case *sema.BreakStmt:
                // Branch to the break label of the innermost enclosing loop.
                if len(e.cur.loopStack) > 0 {
                        top := e.cur.loopStack[len(e.cur.loopStack)-1]
                        e.emitf("br label %%%s", top.breakLabel)
                } else {
                        // No enclosing loop; emit a real terminator to keep
                        // the IR well-formed. This is a compile-time error
                        // in the checker but the emitter should not crash.
                        e.emitf("unreachable")
                }
                e.cur.curBB.terminated = true
        case *sema.ContinueStmt:
                if len(e.cur.loopStack) > 0 {
                        top := e.cur.loopStack[len(e.cur.loopStack)-1]
                        e.emitf("br label %%%s", top.continueLabel)
                } else {
                        e.emitf("unreachable")
                }
                e.cur.curBB.terminated = true
        case *sema.AssignStmt:
                addr := e.lowerAddr(v.Target)
                val := e.lowerExpr(v.Value)
                val = e.coerce(val, v.Value.Type(), v.Target.Type())
                lt := e.llvmType(v.Target.Type())
                e.emitf("store %s %s, %s* %s", lt, val, lt, addr)
        case *sema.IfStmt:
                cond := e.lowerExpr(v.Cond)
                thenLabel := fmt.Sprintf("then%d", e.freshId)
                elseLabel := fmt.Sprintf("else%d", e.freshId)
                endLabel := fmt.Sprintf("endif%d", e.freshId)
                e.freshId++
                if v.Else == nil {
                        e.emitf("br i1 %s, label %%%s, label %%%s", cond, thenLabel, endLabel)
                } else {
                        e.emitf("br i1 %s, label %%%s, label %%%s", cond, thenLabel, elseLabel)
                }
                // Then block
                e.newBB(thenLabel)
                e.lowerBlock(v.Then)
                if !e.cur.curBB.terminated {
                        e.emitf("br label %%%s", endLabel)
                }
                // Else block
                if v.Else != nil {
                        e.newBB(elseLabel)
                        e.lowerBlock(v.Else)
                        if !e.cur.curBB.terminated {
                                e.emitf("br label %%%s", endLabel)
                        }
                }
                // End block
                e.newBB(endLabel)
        case *sema.ComptimeIfStmt:
                // Condition already evaluated at compile time.
                // Only the selected branch is in the HIR — just lower it.
                if v.Result && v.Then != nil {
                        e.lowerBlock(v.Then)
                } else if !v.Result && v.Else != nil {
                        e.lowerBlock(v.Else)
                }
        case *sema.ComptimeForStmt:
                // Loop already unrolled at compile time.
                // Just lower the unrolled body.
                if v.Body != nil {
                        e.lowerBlock(v.Body)
                }
        case *sema.WhileStmt:
                condLabel := fmt.Sprintf("while_cond%d", e.freshId)
                bodyLabel := fmt.Sprintf("while_body%d", e.freshId)
                endLabel := fmt.Sprintf("while_end%d", e.freshId)
                e.freshId++
                e.emitf("br label %%%s", condLabel)
                e.newBB(condLabel)
                cond := e.lowerExpr(v.Cond)
                e.emitf("br i1 %s, label %%%s, label %%%s", cond, bodyLabel, endLabel)
                e.newBB(bodyLabel)
                // `continue` jumps back to the condition block; `break` jumps to end.
                e.cur.loopStack = append(e.cur.loopStack, loopLabels{
                        continueLabel: condLabel,
                        breakLabel:    endLabel,
                })
                e.lowerBlock(v.Body)
                e.cur.loopStack = e.cur.loopStack[:len(e.cur.loopStack)-1]
                if !e.cur.curBB.terminated {
                        e.emitf("br label %%%s", condLabel)
                }
                e.newBB(endLabel)
        case *sema.LoopStmt:
                bodyLabel := fmt.Sprintf("loop_body%d", e.freshId)
                endLabel := fmt.Sprintf("loop_end%d", e.freshId)
                e.freshId++
                e.emitf("br label %%%s", bodyLabel)
                e.newBB(bodyLabel)
                // For `loop { ... }`, `continue` jumps back to the body top,
                // and `break` jumps to end.
                e.cur.loopStack = append(e.cur.loopStack, loopLabels{
                        continueLabel: bodyLabel,
                        breakLabel:    endLabel,
                })
                e.lowerBlock(v.Body)
                e.cur.loopStack = e.cur.loopStack[:len(e.cur.loopStack)-1]
                if !e.cur.curBB.terminated {
                        e.emitf("br label %%%s", bodyLabel)
                }
                e.newBB(endLabel)
        case *sema.ForStmt:
                e.lowerForStmt(v)
        case *sema.MatchStmt:
                e.lowerMatchStmt(v)
        }
}

// lowerForRange lowers a numeric range loop (`for i in lo..hi` / `lo..=hi`) to
// an ordinary induction-variable loop over the integer values lo, lo+1, ...,
// hi-1 (or through hi for `..=`). The bounds are already lowered at the loop
// variable's type by the checker, so one alloca of that type holds the
// induction variable, and the comparison is signed or unsigned to match it.
//
// `continue` targets the increment block rather than the condition, so it still
// advances the induction variable (unlike a plain branch back to the head, which
// would re-run the same iteration forever).
func (e *Emitter) lowerForRange(v *sema.ForStmt) {
        var elemTy *sema.Type
        if v.Var != nil {
                elemTy = v.Var.Type
        }
        if elemTy == nil && v.Range != nil {
                elemTy = v.Range.ElemTy
        }
        if elemTy == nil {
                elemTy = e.prog.Types.I32
        }
        llTy := e.llvmType(elemTy)
        loTy := v.Range.Lo.Type()
        hiTy := v.Range.Hi.Type()
        lo := e.coerce(e.lowerExpr(v.Range.Lo), loTy, elemTy)
        hi := e.coerce(e.lowerExpr(v.Range.Hi), hiTy, elemTy)
        // The domain's step is lowered once, before the loop - it is an ordinary
        // expression, so re-evaluating it in the increment block would re-run a
        // call on every iteration - and it must be positive: a step of zero
        // never advances the induction variable and a negative step walks away
        // from the bound, so either one would spin forever instead of
        // iterating. A step written as a literal is rejected by the checker; a
        // computed one is guarded here, because its value is not known until it
        // runs.
        stepReg := "1"
        if v.Range.Step != nil {
                stepTy := v.Range.Step.Type()
                stepReg = e.coerce(e.lowerExpr(v.Range.Step), stepTy, elemTy)
                e.emitForStepGuard(stepReg, llTy, elemTy, v.Range.Step.Span())
        }
        iSlot := e.fresh("rngi")
        e.emitf("%s = alloca %s", iSlot, llTy)
        e.emitf("store %s %s, %s* %s", llTy, lo, llTy, iSlot)
        if v.Var != nil {
                e.cur.varSlots[v.Var] = iSlot
        }
        condLabel := fmt.Sprintf("for_cond%d", e.freshId)
        bodyLabel := fmt.Sprintf("for_body%d", e.freshId)
        incLabel := fmt.Sprintf("for_inc%d", e.freshId)
        endLabel := fmt.Sprintf("for_end%d", e.freshId)
        e.freshId++
        e.emitf("br label %%%s", condLabel)
        e.newBB(condLabel)
        iReg := e.fresh("rngi.r")
        e.emitf("%s = load %s, %s* %s", iReg, llTy, llTy, iSlot)
        pred := "slt"
        if elemTy != nil && elemTy.IsInteger() && !elemTy.IsSigned() {
                pred = "ult"
        }
        if v.Range.Inclusive {
                if pred == "slt" {
                        pred = "sle"
                } else {
                        pred = "ule"
                }
        }
        cmpReg := e.fresh("rngcmp")
        e.emitf("%s = icmp %s %s %s, %s", cmpReg, pred, llTy, iReg, hi)
        e.emitf("br i1 %s, label %%%s, label %%%s", cmpReg, bodyLabel, endLabel)
        e.newBB(bodyLabel)
        e.cur.loopStack = append(e.cur.loopStack, loopLabels{
                continueLabel: incLabel,
                breakLabel:    endLabel,
        })
        e.lowerForBody(v)
        e.cur.loopStack = e.cur.loopStack[:len(e.cur.loopStack)-1]
        if !e.cur.curBB.terminated {
                e.emitf("br label %%%s", incLabel)
        }
        e.newBB(incLabel)
        iInc := e.fresh("rngi.r")
        e.emitf("%s = load %s, %s* %s", iInc, llTy, llTy, iSlot)
        // The induction variable advances by the domain's step, which is 1
        // unless the loop was written `lo..hi..step`; the step was lowered once
        // at the loop variable's type before the loop started.
        next := e.fresh("rngi.n")
        e.emitf("%s = add %s %s, %s", next, llTy, iInc, stepReg)
        e.emitf("store %s %s, %s* %s", llTy, next, llTy, iSlot)
        e.emitf("br label %%%s", condLabel)
        e.newBB(endLabel)
}

// ---- `for` used as a value (PRD p2-06) ----

// lowerForStmt lowers a `for` loop and returns the vector it collected, or ""
// for a statement loop whose body values are discarded.
//
// The loop itself is the ordinary lowering - one `for` implementation, not two:
// the collect binding only adds an accumulator and a push of the value the body
// already produces. Every iterable therefore collects with the iteration rules
// it already had: an array's static length, a slice's and a `Vec`'s length word,
// a string's UTF-8 scalars, and a range's induction variable.
func (e *Emitter) lowerForStmt(v *sema.ForStmt) string {
        slot := e.beginForCollect(v)
        if v.Range != nil {
                // Numeric range loop `for i in lo..hi` / `lo..=hi`.
                e.lowerForRange(v)
                return e.endForCollect(slot)
        }
        // Iterate over an array/slice/string/Vec. The loop variable is
        // bound to the element value (for arrays/slices/Vecs) or to
        // the Unicode scalar value (for &str/String — UTF-8 decoded).
        iter := e.lowerExpr(v.Iter)
        iterTy := v.Iter.Type()
        if iterTy == nil {
                return e.endForCollect(slot)
        }
        switch iterTy.Kind {
        case sema.TypeStrRef, sema.TypeString:
                // UTF-8 scalar-value iteration.
                // State: byte-offset `pos` starting at 0, advancing by
                // the number of bytes consumed by kova_utf8_decode_at.
                // Loop var type is `char` (i32).
                sp, sl := e.extractStrPtrLenFromExpr(iter, v.Iter)
                posSlot := e.fresh("forpos")
                e.emitf("%s = alloca i64", posSlot)
                e.emitf("store i64 0, i64* %s", posSlot)
                cpSlot := e.fresh("forcp")
                e.emitf("%s = alloca i32", cpSlot)
                // Allocate a slot for the loop variable so the body can
                // read it. The slot is i32 (char type).
                if v.Var != nil {
                        charSlot := e.fresh("forvar")
                        e.emitf("%s = alloca i32", charSlot)
                        e.cur.varSlots[v.Var] = charSlot
                }
                condLabel := fmt.Sprintf("for_cond%d", e.freshId)
                bodyLabel := fmt.Sprintf("for_body%d", e.freshId)
                endLabel := fmt.Sprintf("for_end%d", e.freshId)
                e.freshId++
                e.emitf("br label %%%s", condLabel)
                e.newBB(condLabel)
                posReg := e.fresh("forpos.r")
                e.emitf("%s = load i64, i64* %s", posReg, posSlot)
                cmpReg := e.fresh("forcmp")
                e.emitf("%s = icmp slt i64 %s, %s", cmpReg, posReg, sl)
                e.emitf("br i1 %s, label %%%s, label %%%s", cmpReg, bodyLabel, endLabel)
                e.newBB(bodyLabel)
                // Push loop labels for break/continue.
                e.cur.loopStack = append(e.cur.loopStack, loopLabels{
                        continueLabel: condLabel,
                        breakLabel:    endLabel,
                })
                if v.Var != nil {
                        // Decode one scalar value at `pos`. n = decode_at(ptr, len, pos, &cp).
                        nReg := e.fresh("forn")
                        e.emitf("%s = call i64 @kova_utf8_decode_at(i8* %s, i64 %s, i64 %s, i32* %s)",
                                nReg, sp, sl, posReg, cpSlot)
                        // Load the decoded codepoint and store into the var's slot.
                        cpReg := e.fresh("forcp.r")
                        e.emitf("%s = load i32, i32* %s", cpReg, cpSlot)
                        if slot, ok := e.cur.varSlots[v.Var]; ok {
                                e.emitf("store i32 %s, i32* %s", cpReg, slot)
                        }
                        // Save nReg for the increment step. Stash the position
                        // increment in a temp alloca to avoid SSA issues.
                        advSlot := e.fresh("foradv")
                        e.emitf("%s = alloca i64", advSlot)
                        e.emitf("store i64 %s, i64* %s", nReg, advSlot)
                        e.lowerForBody(v)
                        if !e.cur.curBB.terminated {
                                // pos = pos + advance
                                advReg := e.fresh("foradv.r")
                                e.emitf("%s = load i64, i64* %s", advReg, advSlot)
                                newPos := e.fresh("forpos.new")
                                e.emitf("%s = add i64 %s, %s", newPos, posReg, advReg)
                                e.emitf("store i64 %s, i64* %s", newPos, posSlot)
                                e.emitf("br label %%%s", condLabel)
                        }
                } else {
                        // No loop variable — still need to advance pos
                        // to make progress and avoid an infinite loop.
                        nReg := e.fresh("forn")
                        e.emitf("%s = call i64 @kova_utf8_decode_at(i8* %s, i64 %s, i64 %s, i32* %s)",
                                nReg, sp, sl, posReg, cpSlot)
                        advSlot := e.fresh("foradv")
                        e.emitf("%s = alloca i64", advSlot)
                        e.emitf("store i64 %s, i64* %s", nReg, advSlot)
                        e.lowerForBody(v)
                        if !e.cur.curBB.terminated {
                                advReg := e.fresh("foradv.r")
                                e.emitf("%s = load i64, i64* %s", advReg, advSlot)
                                newPos := e.fresh("forpos.new")
                                e.emitf("%s = add i64 %s, %s", newPos, posReg, advReg)
                                e.emitf("store i64 %s, i64* %s", newPos, posSlot)
                                e.emitf("br label %%%s", condLabel)
                        }
                }
                // Pop loop labels.
                e.cur.loopStack = e.cur.loopStack[:len(e.cur.loopStack)-1]
                e.newBB(endLabel)
        case sema.TypeArray:
                // Index-based iteration: 0 .. array length.
                lenReg := strconv.Itoa(iterTy.Len)
                iSlot := e.fresh("i")
                e.emitf("%s = alloca i64", iSlot)
                e.emitf("store i64 0, i64* %s", iSlot)
                // Allocate slot for the loop variable.
                if v.Var != nil {
                        elemLlTy := e.llvmType(iterTy.Elem)
                        varSlot := e.fresh("forvar")
                        e.emitf("%s = alloca %s", varSlot, elemLlTy)
                        e.cur.varSlots[v.Var] = varSlot
                }
                condLabel := fmt.Sprintf("for_cond%d", e.freshId)
                bodyLabel := fmt.Sprintf("for_body%d", e.freshId)
                endLabel := fmt.Sprintf("for_end%d", e.freshId)
                e.freshId++
                e.emitf("br label %%%s", condLabel)
                e.newBB(condLabel)
                iReg := e.fresh("i")
                e.emitf("%s = load i64, i64* %s", iReg, iSlot)
                cmpReg := e.fresh("cmp")
                e.emitf("%s = icmp slt i64 %s, %s", cmpReg, iReg, lenReg)
                e.emitf("br i1 %s, label %%%s, label %%%s", cmpReg, bodyLabel, endLabel)
                e.newBB(bodyLabel)
                e.cur.loopStack = append(e.cur.loopStack, loopLabels{
                        continueLabel: condLabel,
                        breakLabel:    endLabel,
                })
                if v.Var != nil {
                        // Bind v.Var = iter[i] (array element).
                        arrAddr := e.lowerAddr(v.Iter)
                        elemPtr := e.fresh("aep")
                        e.emitf("%s = getelementptr inbounds %s, %s* %s, i64 0, i64 %s",
                                elemPtr, e.llvmType(iterTy), e.llvmType(iterTy), arrAddr, iReg)
                        elemReg := e.fresh("aev")
                        e.emitf("%s = load %s, %s* %s", elemReg, e.llvmType(iterTy.Elem), e.llvmType(iterTy.Elem), elemPtr)
                        if slot, ok := e.cur.varSlots[v.Var]; ok {
                                e.emitf("store %s %s, %s* %s", e.llvmType(iterTy.Elem), elemReg, e.llvmType(iterTy.Elem), slot)
                        }
                }
                e.lowerForBody(v)
                e.cur.loopStack = e.cur.loopStack[:len(e.cur.loopStack)-1]
                if !e.cur.curBB.terminated {
                        oneReg := e.fresh("one")
                        e.emitf("%s = add i64 %s, 1", oneReg, iReg)
                        e.emitf("store i64 %s, i64* %s", oneReg, iSlot)
                        e.emitf("br label %%%s", condLabel)
                }
                e.newBB(endLabel)
        case sema.TypeVec:
                // Vec<T>: { i8* data, i64 len, i64 cap }. Iterate by index.
                dataPtr := e.fresh("vdat")
                e.emitf("%s = extractvalue %s %s, 0", dataPtr, e.llvmType(iterTy), iter)
                vecLen := e.fresh("vlen")
                e.emitf("%s = extractvalue %s %s, 1", vecLen, e.llvmType(iterTy), iter)
                iSlot := e.fresh("i")
                e.emitf("%s = alloca i64", iSlot)
                e.emitf("store i64 0, i64* %s", iSlot)
                // Allocate slot for the loop variable.
                if v.Var != nil {
                        elemLlTy := e.llvmType(iterTy.Elem)
                        varSlot := e.fresh("forvar")
                        e.emitf("%s = alloca %s", varSlot, elemLlTy)
                        e.cur.varSlots[v.Var] = varSlot
                }
                condLabel := fmt.Sprintf("for_cond%d", e.freshId)
                bodyLabel := fmt.Sprintf("for_body%d", e.freshId)
                endLabel := fmt.Sprintf("for_end%d", e.freshId)
                e.freshId++
                e.emitf("br label %%%s", condLabel)
                e.newBB(condLabel)
                iReg := e.fresh("i")
                e.emitf("%s = load i64, i64* %s", iReg, iSlot)
                cmpReg := e.fresh("cmp")
                e.emitf("%s = icmp slt i64 %s, %s", cmpReg, iReg, vecLen)
                e.emitf("br i1 %s, label %%%s, label %%%s", cmpReg, bodyLabel, endLabel)
                e.newBB(bodyLabel)
                e.cur.loopStack = append(e.cur.loopStack, loopLabels{
                        continueLabel: condLabel,
                        breakLabel:    endLabel,
                })
                if v.Var != nil {
                        elemTy := iterTy.Elem
                        elemSize := e.llvmType(elemTy)
                        elemPtr := e.fresh("vep")
                        e.emitf("%s = getelementptr inbounds %s, %s* %s, i64 %s",
                                elemPtr, elemSize, elemSize, dataPtr, iReg)
                        elemReg := e.fresh("vev")
                        e.emitf("%s = load %s, %s* %s", elemReg, elemSize, elemSize, elemPtr)
                        if slot, ok := e.cur.varSlots[v.Var]; ok {
                                e.emitf("store %s %s, %s* %s", elemSize, elemReg, elemSize, slot)
                        }
                }
                e.lowerForBody(v)
                e.cur.loopStack = e.cur.loopStack[:len(e.cur.loopStack)-1]
                if !e.cur.curBB.terminated {
                        oneReg := e.fresh("one")
                        e.emitf("%s = add i64 %s, 1", oneReg, iReg)
                        e.emitf("store i64 %s, i64* %s", oneReg, iSlot)
                        e.emitf("br label %%%s", condLabel)
                }
                e.newBB(endLabel)
        }
        return e.endForCollect(slot)
}

// beginForCollect allocates the vector a value-producing `for` collects into and
// registers its slot for the collection binding, so the enclosing expression can
// read it. It returns the slot, or "" for a statement loop.
//
// The vector starts empty - a null data pointer, length 0, capacity 0, which is
// the representation `Vec::new[T]()` builds - so a loop that runs zero times
// yields an empty vector that can still be read, pushed onto and dropped.
func (e *Emitter) beginForCollect(v *sema.ForStmt) string {
        if v == nil || v.Collect == nil {
                return ""
        }
        slot := e.fresh("for.collect")
        e.emitf("%s = alloca { i8*, i64, i64 }", slot)
        v0 := e.fresh("for.collect.v")
        e.emitf("%s = insertvalue { i8*, i64, i64 } undef, i8* null, 0", v0)
        v1 := e.fresh("for.collect.v")
        e.emitf("%s = insertvalue { i8*, i64, i64 } %s, i64 0, 1", v1, v0)
        v2 := e.fresh("for.collect.v")
        e.emitf("%s = insertvalue { i8*, i64, i64 } %s, i64 0, 2", v2, v1)
        e.emitf("store { i8*, i64, i64 } %s, { i8*, i64, i64 }* %s", v2, slot)
        e.cur.varSlots[v.Collect] = slot
        return slot
}

// lowerForBody lowers one iteration of the body and, when the loop is a value,
// pushes the body's own value onto the collected vector. The body is evaluated
// exactly once per element (PRD section 16): its trailing value is what is
// pushed, so an iteration that `continue`s pushes nothing - the block is
// terminated before the value is produced - and a `break` stops collecting.
func (e *Emitter) lowerForBody(v *sema.ForStmt) {
        val := e.lowerBlock(v.Body)
        if v == nil || v.Collect == nil || val == "" {
                return
        }
        if e.cur == nil || e.cur.curBB == nil || e.cur.curBB.terminated {
                return
        }
        slot, ok := e.cur.varSlots[v.Collect]
        if !ok {
                return
        }
        elemTy := v.CollectElem
        if elemTy == nil && v.Body != nil && v.Body.Expr != nil {
                elemTy = v.Body.Expr.Type()
        }
        elemLL := e.llvmType(elemTy)
        if elemLL == "" {
                elemLL = "i64"
        }
        if v.Body != nil && v.Body.Expr != nil {
                val = e.coerce(val, v.Body.Expr.Type(), elemTy)
        }
        elemSize, _ := llvmTypeSizeAlign(elemLL)
        if elemSize == 0 {
                elemSize = 1
        }
        elemSlot := e.fresh("for.elem")
        e.emitf("%s = alloca %s", elemSlot, elemLL)
        e.emitf("store %s %s, %s* %s", elemLL, val, elemLL, elemSlot)
        elemCast := e.fresh("for.elemc")
        e.emitf("%s = bitcast %s* %s to i8*", elemCast, elemLL, elemSlot)
        dataAddr := e.fresh("for.pd")
        e.emitf("%s = getelementptr inbounds { i8*, i64, i64 }, { i8*, i64, i64 }* %s, i32 0, i32 0", dataAddr, slot)
        lenAddr := e.fresh("for.pl")
        e.emitf("%s = getelementptr inbounds { i8*, i64, i64 }, { i8*, i64, i64 }* %s, i32 0, i32 1", lenAddr, slot)
        capAddr := e.fresh("for.pc")
        e.emitf("%s = getelementptr inbounds { i8*, i64, i64 }, { i8*, i64, i64 }* %s, i32 0, i32 2", capAddr, slot)
        dataVal := e.fresh("for.pdv")
        e.emitf("%s = load i8*, i8** %s", dataVal, dataAddr)
        newData := e.fresh("for.nd")
        e.emitf("%s = call i8* @kova_vec_push(i8* %s, i64* %s, i64* %s, i64 %d, i8* %s)",
                newData, dataVal, lenAddr, capAddr, elemSize, elemCast)
        e.emitf("store i8* %s, i8** %s", newData, dataAddr)
}

// endForCollect loads the collected vector out of its slot, which is the value of
// a `for` expression. It returns "" for a statement loop.
func (e *Emitter) endForCollect(slot string) string {
        if slot == "" {
                return ""
        }
        out := e.fresh("for.collect.out")
        e.emitf("%s = load { i8*, i64, i64 }, { i8*, i64, i64 }* %s", out, slot)
        return out
}

// emitForStepGuard branches to a loud runtime failure unless a stepped range
// domain's step is positive. `for i in lo..hi..step` advances by `step`, so a
// step of zero never moves the induction variable and a negative one moves it
// away from the bound it is compared against: both would loop forever. The
// checker rejects a step written as a literal; this guard covers the computed
// step whose value only exists at run time.
//
// The comparison matches the loop variable's signedness, mirroring the loop's
// own comparison: for an unsigned type only zero is invalid, because a negative
// value has no unsigned spelling.
func (e *Emitter) emitForStepGuard(step, llTy string, elemTy *sema.Type, span diagnostics.Span) {
        if e.cur == nil || e.cur.curBB == nil {
                return
        }
        e.freshId++
        failLabel := fmt.Sprintf("for_step_fail%d", e.freshId)
        e.freshId++
        okLabel := fmt.Sprintf("for_step_ok%d", e.freshId)
        bad := e.fresh("rngstep.bad")
        if elemTy != nil && elemTy.IsInteger() && !elemTy.IsSigned() {
                e.emitf("%s = icmp eq %s %s, 0", bad, llTy, step)
        } else {
                e.emitf("%s = icmp sle %s %s, 0", bad, llTy, step)
        }
        e.emitf("br i1 %s, label %%%s, label %%%s", bad, failLabel, okLabel)
        e.newBB(failLabel)
        msg := e.internTrapString(fmt.Sprintf(
                "for loop step must be positive at %s: a step of zero or less never reaches the loop's bound",
                formatTrapSpan(span)))
        e.emitf("call void @kova_panic(i8* %s)", msg)
        e.emitf("call void @exit(i32 1) noreturn")
        e.emitf("unreachable")
        e.newBB(okLabel)
}

// lowerAddr returns the address (pointer) of an lvalue expression.
// Used for assignment targets and aggregate field/index access.
func (e *Emitter) lowerAddr(ex sema.Expr) string {
        if ex == nil {
                return "undef"
        }
        switch v := ex.(type) {
        case *sema.ArrayLit:
                // Allocate space for the array and store each element, then
                // return the alloca'd pointer so callers can GEP into it.
                ty := e.llvmType(v.Ty)
                reg := e.fresh("arraddr")
                e.emitf("%s = alloca %s", reg, ty)
                if v.RepeatVal != nil {
                        // The repeat form in an address position (`&[7; 3]`, a
                        // whole-array assignment target): one value copied into
                        // every slot.
                        ety := v.Ty.Elem
                        if ety == nil {
                                ety = v.RepeatVal.Type()
                        }
                        val := e.coerce(e.lowerExpr(v.RepeatVal), v.RepeatVal.Type(), ety)
                        e.emitArrayRepeatFill(reg, ty, e.llvmType(ety), val, arrayLen(v.Ty))
                        return reg
                }
                for i, el := range v.Elems {
                        val := e.lowerExpr(el)
                        ptr := e.fresh("aptr")
                        e.emitf("%s = getelementptr inbounds %s, %s* %s, i64 0, i64 %d",
                                ptr, ty, ty, reg, i)
                        e.emitf("store %s %s, %s* %s", e.llvmType(el.Type()), val, e.llvmType(el.Type()), ptr)
                }
                return reg
        case *sema.TupleLit:
                // Allocate space for the tuple and store each element, then
                // return the alloca'd pointer.
                ty := e.llvmType(v.Ty)
                reg := e.fresh("tupaddr")
                e.emitf("%s = alloca %s", reg, ty)
                for i, el := range v.Elems {
                        val := e.lowerExpr(el)
                        ptr := e.fresh("tptr")
                        e.emitf("%s = getelementptr inbounds %s, %s* %s, i64 0, i32 %d",
                                ptr, ty, ty, reg, i)
                        e.emitf("store %s %s, %s* %s", e.llvmType(el.Type()), val, e.llvmType(el.Type()), ptr)
                }
                return reg
        case *sema.VarExpr:
                // In async mode, var lives in the state struct.
                if e.cur.isAsync {
                        if addr, ok := e.asyncVarAddr(v.Var); ok {
                                return addr
                        }
                }
                if slot, ok := e.cur.varSlots[v.Var]; ok {
                        // For ref-captured variables, the slot points to a field
                        // in the env struct that contains a pointer to the original
                        // variable. The address of the original variable is obtained
                        // by loading the pointer from the env field.
                        if mode, isCap := e.cur.captureModes[v.Var]; isCap && mode == sema.CaptureByRef {
                                ty := e.llvmType(v.Var.Type)
                                ptrReg := e.fresh("cara")
                                e.emitf("%s = load %s*, %s** %s", ptrReg, ty, ty, slot)
                                return ptrReg
                        }
                        return slot
                }
                return "undef"
        case *sema.DerefExpr:
                // Address of *p is just p
                return e.lowerExpr(v.Inner)
        case *sema.CallExpr, *sema.MethodCallExpr:
                // A call is not an lvalue: its result value lives in a
                // (virtual) SSA register rather than in addressable storage.
                // Composite results such as arrays, tuples and structs can still
                // be indexed, field-accessed or referenced afterwards, and every
                // one of those operations reaches for a pointer through
                // lowerAddr. Spill the result into a fresh alloca so the
                // aggregate's address (and therefore its element/field
                // addresses) is a real, addressable slot instead of `undef`,
                // which is what `make()[1]` used to return: the array branch of
                // IndexExpr then computed its GEP from `undef` and read stack
                // garbage. Scalar results keep the historical `undef` answer,
                // because taking their address is not an operation the frontend
                // produces here.
                var ty *sema.Type
                var val string
                switch c := ex.(type) {
                case *sema.CallExpr:
                        ty = c.Ty
                        val = e.lowerCall(c)
                case *sema.MethodCallExpr:
                        ty = c.Ty
                        val = e.lowerMethodCall(c)
                }
                if ty == nil || val == "" || val == "undef" {
                        return "undef"
                }
                // Only composite results have addressable storage worth
                // spilling; a scalar temporary has no fields or elements to
                // address, so keep the historical answer for it.
                switch ty.Kind {
                case sema.TypeArray, sema.TypeTuple, sema.TypeStruct, sema.TypeEnum,
                        sema.TypeVec, sema.TypeSlice, sema.TypeStrRef, sema.TypeString:
                default:
                        return "undef"
                }
                llTy := e.llvmType(ty)
                reg := e.fresh("calladdr")
                e.emitf("%s = alloca %s", reg, llTy)
                e.emitf("store %s %s, %s* %s", llTy, val, llTy, reg)
                return reg
        case *sema.FieldExpr:
                recvTy := v.Recv.Type()
                // A reference receiver (&T / &mut T) *holds* the address of the
                // pointee, so the field's address is the reference's value GEP'd
                // by the field index. Taking the address of the reference
                // variable instead (lowerAddr(v.Recv)) yields the address of the
                // reference itself - a `T**` - and the field GEP then read the
                // field out of the reference's own stack slot: with
                // `struct Buf { items: [i32; 3] }` and
                // `fn read(b: &Buf) -> i32 { return b.items[1] }` the emitted
                // `getelementptr inbounds {[3 x i32]}, {[3 x i32]}* %p.1` used
                // `%p.1`, the alloca of the reference, as if it were the struct
                // pointer, so the read returned stack garbage.
                if recvTy != nil && recvTy.Kind == sema.TypeRef && recvTy.Elem != nil {
                        innerTy := e.llvmType(recvTy.Elem)
                        ptr := e.lowerExpr(v.Recv)
                        reg := e.fresh("fldaddr")
                        e.emitf("%s = getelementptr inbounds %s, %s* %s, i32 0, i32 %d",
                                reg, innerTy, innerTy, ptr, v.Field.Index)
                        return reg
                }
                recvAddr := e.lowerAddr(v.Recv)
                lt := e.llvmType(recvTy)
                reg := e.fresh("fldaddr")
                e.emitf("%s = getelementptr inbounds %s, %s* %s, i32 0, i32 %d",
                        reg, lt, lt, recvAddr, v.Field.Index)
                return reg
        case *sema.IndexExpr:
                ty := v.Recv.Type()
                if ty == nil {
                        return "undef"
                }
                // A slice (and the two string layouts) is a {ptr, len} *value*,
                // so the element address is the data pointer the value holds,
                // GEP'd by the index - exactly the address the loading path
                // reads through. Only the array case had an address path, so
                // `s[i] = x` on a slice receiver emitted
                // `store i32 42, i32* undef` (invalid IR that the backend
                // accepted and the program then crashed on): the write went
                // nowhere. A slice element write is reachable now that indexing
                // follows a reference receiver (a `&mut [T]` parameter), and it
                // has to store through the pointer the slice holds.
                if ty.Kind == sema.TypeSlice || ty.Kind == sema.TypeStrRef || ty.Kind == sema.TypeString {
                        recv := e.lowerExpr(v.Recv)
                        idx := e.ptrIndex(e.lowerExpr(v.Idx), v.Idx.Type())
                        rawPtr := e.fresh("rawptr")
                        e.emitf("%s = extractvalue %s %s, 0", rawPtr, e.llvmType(ty), recv)
                        elemTy := "i8"
                        if ty.Kind == sema.TypeSlice {
                                elemTy = e.llvmType(ty.Elem)
                        }
                        reg := e.fresh("idxaddr")
                        e.emitf("%s = getelementptr inbounds %s, %s* %s, i64 %s",
                                reg, elemTy, elemTy, rawPtr, idx)
                        return reg
                }
                recvAddr := e.lowerAddr(v.Recv)
                // The stored-to index must be widened to the GEP index type
                // exactly as the loading path does (see ptrIndex).
                idx := e.ptrIndex(e.lowerExpr(v.Idx), v.Idx.Type())
                if ty.Kind == sema.TypeArray {
                        lt := e.llvmType(ty)
                        reg := e.fresh("idxaddr")
                        e.emitf("%s = getelementptr inbounds %s, %s* %s, i64 0, i64 %s",
                                reg, lt, lt, recvAddr, idx)
                        return reg
                }
                return "undef"
        }
        return "undef"
}
