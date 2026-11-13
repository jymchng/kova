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
	// A block is a lexical scope: every handle-typed `let` inside it owns a
	// reference that dies here (emitter_rc.go). The value of a block, if it has
	// one, escapes that scope, so it is retained before the scope's slots are
	// released - and it is then the caller's, exactly like a value returned
	// from a function.
	e.pushRCScope()
	for _, s := range b.Stmts {
		e.lowerStmt(s)
	}
	var lastVal string
	// Skip trailing-expr emission if the block is already terminated
	// (e.g. the last statement was a return, panic, or break).
	if b.Expr != nil && !(e.cur.curBB != nil && e.cur.curBB.terminated) {
		lastVal = e.lowerExpr(b.Expr)
		if isHandleType(b.Expr.Type()) && e.cur.curBB != nil && !e.cur.curBB.terminated {
			e.emitRetain(lastVal, b.Expr.Type())
		}
	}
	e.releaseRCScope()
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
                                        // The binding becomes an owner of a
                                        // handle-typed value: a fresh value (a
                                        // call, a concatenation, a
                                        // comprehension) hands its reference
                                        // over, a copy is retained here, and
                                        // the reference is released when the
                                        // enclosing scope ends.
                                        if !(e.cur.curBB != nil && e.cur.curBB.terminated) && isHandleType(v.Ty) {
                                                if !isFreshHandleRef(v.Init) {
                                                        e.emitRetain(val, v.Ty)
                                                }
                                                e.ownHandleSlot(slot, v.Ty)
                                        }
                                        // The initializer may have diverged (a
                                        // `panic(...)`, `return`, or a match
                                        // every arm of which diverges). The
                                        // binding is then unreachable and has
                                        // no value to store.
                                        if e.cur.curBB == nil || !e.cur.curBB.terminated {
                                                e.emitf("store %s %s, %s* %s", pty, val, pty, slot)
                                        }
                                } else if isHandleType(v.Ty) {
                                        // `let v: String` with no initializer holds no
                                        // reference yet; the first assignment to it must
                                        // not release the alloca's contents.
                                        e.rcMarkUninitialised(slot)
                                }
                        }
                }
        case *sema.ExprStmt:
                _ = e.lowerExpr(v.X)
        case *sema.ReturnStmt:
                if !e.cur.isAsync && e.hasPendingFinally() {
                        // The try regions this return leaves must run their
                        // `finally` blocks first (PRD p3-08: `finally` always
                        // runs, including on an early return). The value is
                        // parked in a slot by lowerReturnThroughFinally so the
                        // `finally` blocks cannot disturb it; a bare return has
                        // nothing to preserve and only runs them.
                        if v.Value != nil {
                                e.lowerReturnThroughFinally(v)
                                return
                        }
                        e.emitFinallysAbove(e.pendingFinallyBase() - 1)
                }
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
                        // Nothing escapes a bare return, so the frame's owned
                        // handle locals are released here.
                        e.releaseAllRCScopes()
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
                                // The returned handle becomes the caller's. Its
                                // reference is taken *before* the frame's locals are
                                // released, or the release could free the very value
                                // being returned (emitter_rc.go rule 4).
                                if !e.cur.isAsync {
                                        // A returned handle is retained before the
                                        // releases below, so the frame cannot free
                                        // the value it is handing back; the frame's
                                        // other owned locals die with the frame
                                        // whatever the return type is.
                                        if isHandleType(retTy) && !isFreshHandleRef(v.Value) {
                                                e.emitRetain(val, retTy)
                                        }
                                        e.releaseAllRCScopes()
                                }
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
        	if e.hasPendingFinally() && len(e.cur.loopStack) > 0 {
        		// Leaving the loop leaves every try region opened inside it, so
        		// their `finally` blocks run; regions outside the loop stay put.
        		e.emitFinallysAbove(e.cur.loopStack[len(e.cur.loopStack)-1].tryDepth - 1)
        	}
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
        	if e.hasPendingFinally() && len(e.cur.loopStack) > 0 {
        		// Leaving the loop leaves every try region opened inside it, so
        		// their `finally` blocks run; regions outside the loop stay put.
        		e.emitFinallysAbove(e.cur.loopStack[len(e.cur.loopStack)-1].tryDepth - 1)
        	}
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
                // A compound assignment reads the place, applies the operator
                // and stores the result: `x += 1` is `x = x + 1`. Until this
                // existed the operator was carried in the HIR and never read
                // here, so every `+=`, `-=`, `*=`, `/=`, `%=` and the bitwise
                // forms behaved as a plain `=`: `let mut x = 5; x += 1`
                // printed 1, `s += "b"` replaced the string instead of
                // appending, and `(*h).magic += 1u32` wrote 1.
                //
                // The read is on the address computed once above, so a target
                // whose path has a side effect - `a[f()] += 1` - calls f once.
                // Desugaring the statement to `x = x op v` at the source level
                // would evaluate the path twice.
                //
                // The result is a value this lowering built, so it is stored as
                // a fresh handle (no extra retain): for `s += "b"` the
                // concatenation returned its own reference, exactly as it would
                // for `s = s + "b"`.
                fresh := isFreshHandleRef(v.Value)
                if op := compoundBaseOp(v.Op); op != "" {
                        cur := e.fresh("curold")
                        e.emitf("%s = load %s, %s* %s", cur, lt, lt, addr)
                        if isStringTy(v.Target.Type()) && op == "+" {
                                // A string has no `add`: `+` allocates the
                                // concatenation and yields an owned String,
                                // which is why `s += "b"` appends on a
                                // `String`; the checker rejects it on a `&str`,
                                // where nothing can own the result.
                                val = e.lowerStringBinary("+", cur, v.Target.Type(), val, v.Target.Type())
                        } else if combined, ok := e.emitArithOp(op, cur, val, v.Target.Type()); ok {
                                val = combined
                        } else {
                                // The checker rejects an operator with no
                                // instruction for the target's type, so the two
                                // only disagree if one of them changed: keep the
                                // stored register rather than hand the store an
                                // undefined one.
                                val = cur
                        }
                        fresh = true
                }
                // A handle-typed place is an owner: assigning over it drops the
                // reference it held and takes one on the new value (never on a
                // fresh value, whose reference is moved in). A place that has
                // never held a value - a `let` without an initializer - has
                // nothing to drop.
                if isHandleType(v.Target.Type()) && !e.cur.isAsync {
                        uninitialised := false
                        if ve, ok := v.Target.(*sema.VarExpr); ok && ve.Var != nil {
                                if slot, ok2 := e.cur.varSlots[ve.Var]; ok2 {
                                        uninitialised = e.rcTakeUninitialised(slot)
                                        if uninitialised {
                                                // The first assignment initialises a `let`
                                                // without one: the slot becomes an owner
                                                // here, released in the scope the `let`
                                                // was written in. An already-owned slot is
                                                // *not* registered again - registering it in
                                                // an inner block's scope would release the
                                                // value the variable still holds.
                                                e.ownHandleSlot(slot, v.Target.Type())
                                        }
                                }
                        }
                        if !uninitialised {
                                old := e.fresh("rc.old")
                                e.emitf("%s = load %s, %s* %s", old, lt, lt, addr)
                                e.emitRelease(old, v.Target.Type())
                        }
                        if !fresh {
                                e.emitRetain(val, v.Target.Type())
                        }
                }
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
                        tryDepth: len(e.tryStack),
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
                        tryDepth: len(e.tryStack),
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
        case *sema.TryCatch:
        	// Statement position: the value, if any, is discarded.
        	_ = e.lowerTryCatch(v)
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
                tryDepth: len(e.tryStack),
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
        // Iterate over an array/slice/string/Vec. The loop variable is bound to
        // the element value (for an array/slice/Vec) or to the Unicode scalar
        // value (for a `&str`/`String`, which is UTF-8 decoded). The body is the
        // ordinary statement body; a value `for` adds only the accumulator that
        // lowerForBody pushes into.
        iter := e.lowerExpr(v.Iter)
        iterTy := v.Iter.Type()
        if iterTy == nil {
                return e.endForCollect(slot)
        }
        e.lowerIterFor(v.Var, v.Iter, iterTy, iter, func() { e.lowerForBody(v) })
        return e.endForCollect(slot)
}

// lowerIterFor lowers the iteration *structure* over `iter`: body runs once per
// element, with vr bound to the element's value before each run. It reports
// whether the iterable's kind is one this back end walks.
//
// This is the one iteration every looping construct shares. A statement `for` and
// a value `for` supply lowerForBody, and a comprehension supplies "evaluate the
// filter, then push", so an iterable a `for` can walk is an iterable a
// comprehension can walk - which is exactly what the checker promises when it
// accepts an array, a slice, a `Vec` or a string for either of them (p2-06,
// p2-10). The per-kind helpers own how the elements are found; what an iteration
// *does* with the element is the caller's, and the only part that differs.
func (e *Emitter) lowerIterFor(vr *sema.LocalVar, iterExpr sema.Expr, iterTy *sema.Type, iter string, body func()) bool {
        switch iterTy.Kind {
        case sema.TypeStrRef, sema.TypeString:
                e.lowerStringFor(vr, iterExpr, iter, body)
        case sema.TypeArray:
                // An array value lives in storage, so its elements are read
                // through its address and the count is the static length.
                arrLL := e.llvmType(iterTy)
                elemLL := e.llvmType(iterTy.Elem)
                arrAddr := e.lowerAddr(iterExpr)
                e.lowerIndexFor(vr, strconv.Itoa(iterTy.Len), func(idx string) {
                        elemPtr := e.fresh("aep")
                        e.emitf("%s = getelementptr inbounds %s, %s* %s, i64 0, i64 %s",
                                elemPtr, arrLL, arrLL, arrAddr, idx)
                        elemReg := e.fresh("aev")
                        e.emitf("%s = load %s, %s* %s", elemReg, elemLL, elemLL, elemPtr)
                        e.storeLoopVar(vr, elemLL, elemReg)
                }, body)
        case sema.TypeSlice:
                e.lowerSliceFor(vr, iter, iterTy, body)
        case sema.TypeVec:
                // Vec<T> is { i8* data, i64 len, i64 cap }: the elements are the
                // first `len` slots the data pointer addresses, and the capacity
                // is irrelevant to iteration.
                dataPtr := e.fresh("vdat")
                e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 0", dataPtr, iter)
                vecLen := e.fresh("vlen")
                e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 1", vecLen, iter)
                elemLL := e.llvmType(iterTy.Elem)
                e.lowerIndexFor(vr, vecLen, func(idx string) {
                        elemPtr := e.fresh("vep")
                        e.emitf("%s = getelementptr inbounds %s, %s* %s, i64 %s",
                                elemPtr, elemLL, elemLL, dataPtr, idx)
                        elemReg := e.fresh("vev")
                        e.emitf("%s = load %s, %s* %s", elemReg, elemLL, elemLL, elemPtr)
                        e.storeLoopVar(vr, elemLL, elemReg)
                }, body)
        default:
                return false
        }
        return true
}

// storeLoopVar writes the element an iteration produced into the loop variable's
// slot, which is where the body reads it from. A loop written without a binding
// (`for _ in xs`, or a pattern the checker did not reduce to one variable) has no
// slot, and the element is then simply not stored.
func (e *Emitter) storeLoopVar(vr *sema.LocalVar, elemLL, val string) {
        if vr == nil {
                return
        }
        if slot, ok := e.cur.varSlots[vr]; ok {
                e.emitf("store %s %s, %s* %s", elemLL, val, elemLL, slot)
        }
}

// lowerStringFor lowers `for ch in s` for a `&str`/`String` receiver: one
// iteration per UTF-8 scalar value, so the loop variable is a `char` and the
// counter is a *byte offset* that advances by however many bytes the scalar it
// just produced occupied. Decoding happens once per iteration through
// kova_utf8_decode_at, which is also what rejects malformed input, so a
// multi-byte scalar is visited exactly once rather than once per byte.
//
// The offset lives in an alloca instead of an SSA register for the same reason
// every other counter here does: `continue` jumps back to the condition and
// `break` leaves the loop, and neither may skip or repeat the advance.
func (e *Emitter) lowerStringFor(vr *sema.LocalVar, iterExpr sema.Expr, iter string, body func()) {
        sp, sl := e.extractStrPtrLenFromExpr(iter, iterExpr)
        posSlot := e.fresh("forpos")
        e.emitf("%s = alloca i64", posSlot)
        e.emitf("store i64 0, i64* %s", posSlot)
        cpSlot := e.fresh("forcp")
        e.emitf("%s = alloca i32", cpSlot)
        // The loop variable is a `char` (i32), so its slot holds the decoded
        // scalar value.
        if vr != nil {
                charSlot := e.fresh("forvar")
                e.emitf("%s = alloca i32", charSlot)
                e.cur.varSlots[vr] = charSlot
        }
        condLabel := fmt.Sprintf("for_cond%d", e.freshId)
        bodyLabel := fmt.Sprintf("for_body%d", e.freshId)
        incLabel := fmt.Sprintf("for_inc%d", e.freshId)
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
        e.cur.loopStack = append(e.cur.loopStack, loopLabels{
                tryDepth: len(e.tryStack),
                continueLabel: incLabel,
                breakLabel:    endLabel,
        })
        // n is how many bytes the scalar at `pos` occupies - the advance this
        // iteration has to make. It is spilled because the advance is emitted
        // after the body, which may have opened blocks of its own.
        nReg := e.fresh("forn")
        e.emitf("%s = call i64 @kova_utf8_decode_at(i8* %s, i64 %s, i64 %s, i32* %s)",
                nReg, sp, sl, posReg, cpSlot)
        if vr != nil {
                cpReg := e.fresh("forcp.r")
                e.emitf("%s = load i32, i32* %s", cpReg, cpSlot)
                e.storeLoopVar(vr, "i32", cpReg)
        }
        advSlot := e.fresh("foradv")
        e.emitf("%s = alloca i64", advSlot)
        e.emitf("store i64 %s, i64* %s", nReg, advSlot)
        body()
        e.cur.loopStack = e.cur.loopStack[:len(e.cur.loopStack)-1]
        if !e.cur.curBB.terminated {
                e.emitf("br label %%%s", incLabel)
        }
        // The advance block is the `continue` target, so a `continue` skips the
        // rest of the body *and* still moves past the scalar it just read. A
        // `continue` aimed at the condition would leave the offset where it was
        // and read the same scalar forever.
        e.newBB(incLabel)
        advReg := e.fresh("foradv.r")
        e.emitf("%s = load i64, i64* %s", advReg, advSlot)
        newPos := e.fresh("forpos.new")
        e.emitf("%s = add i64 %s, %s", newPos, posReg, advReg)
        e.emitf("store i64 %s, i64* %s", newPos, posSlot)
        e.emitf("br label %%%s", condLabel)
        e.newBB(endLabel)
}

// lowerIndexFor lowers the shape every counter-driven iterable shares: an i64
// index from 0 up to `n`, where n is a length register (a slice's or a `Vec`'s
// length word) or a static length literal (an array's). bind runs at the top of
// each iteration to copy the element at the current index into the loop
// variable's slot, and is called only when the loop actually binds a variable.
//
// The index is an alloca rather than an SSA register so the three ways out of a
// body stay distinct: falling off the end advances and jumps back, `continue`
// jumps to the condition without advancing twice, and `break` reaches the end
// label without touching the index at all.
func (e *Emitter) lowerIndexFor(vr *sema.LocalVar, n string, bind func(idx string), body func()) {
        iSlot := e.fresh("i")
        e.emitf("%s = alloca i64", iSlot)
        e.emitf("store i64 0, i64* %s", iSlot)
        if vr != nil {
                elemLL := e.llvmType(vr.Type)
                if elemLL == "" {
                        elemLL = "i64"
                }
                varSlot := e.fresh("forvar")
                e.emitf("%s = alloca %s", varSlot, elemLL)
                e.cur.varSlots[vr] = varSlot
        }
        condLabel := fmt.Sprintf("for_cond%d", e.freshId)
        bodyLabel := fmt.Sprintf("for_body%d", e.freshId)
        incLabel := fmt.Sprintf("for_inc%d", e.freshId)
        endLabel := fmt.Sprintf("for_end%d", e.freshId)
        e.freshId++
        e.emitf("br label %%%s", condLabel)
        e.newBB(condLabel)
        iReg := e.fresh("i")
        e.emitf("%s = load i64, i64* %s", iReg, iSlot)
        cmpReg := e.fresh("cmp")
        e.emitf("%s = icmp slt i64 %s, %s", cmpReg, iReg, n)
        e.emitf("br i1 %s, label %%%s, label %%%s", cmpReg, bodyLabel, endLabel)
        e.newBB(bodyLabel)
        e.cur.loopStack = append(e.cur.loopStack, loopLabels{
                tryDepth: len(e.tryStack),
                continueLabel: incLabel,
                breakLabel:    endLabel,
        })
        if vr != nil {
                bind(iReg)
        }
        body()
        e.cur.loopStack = e.cur.loopStack[:len(e.cur.loopStack)-1]
        if !e.cur.curBB.terminated {
                e.emitf("br label %%%s", incLabel)
        }
        // The advance block is the `continue` target: the rest of the body is
        // skipped, but the index still moves. Aiming `continue` at the condition
        // instead left the index where it was, so `for x in xs { if ... {
        // continue } }` re-ran the same iteration forever - the loop never
        // reached its own increment.
        e.newBB(incLabel)
        iCur := e.fresh("i")
        e.emitf("%s = load i64, i64* %s", iCur, iSlot)
        oneReg := e.fresh("one")
        e.emitf("%s = add i64 %s, 1", oneReg, iCur)
        e.emitf("store i64 %s, i64* %s", oneReg, iSlot)
        e.emitf("br label %%%s", condLabel)
        e.newBB(endLabel)
}

// lowerSliceFor lowers `for x in xs` for a `&[T]` receiver. A slice is the
// borrowed fat pointer { i8*, i64 } - a data pointer and an element count - so
// iteration is the index walk an array takes, with the length word standing in
// for the static length. Elements are read through the data pointer the value
// holds rather than through the value's own alloca: the slice points at storage
// it does not own, so there is no array storage to GEP into.
func (e *Emitter) lowerSliceFor(vr *sema.LocalVar, iter string, iterTy *sema.Type, body func()) {
        dataPtr := e.fresh("sdat")
        e.emitf("%s = extractvalue { i8*, i64 } %s, 0", dataPtr, iter)
        sliceLen := e.fresh("slen")
        e.emitf("%s = extractvalue { i8*, i64 } %s, 1", sliceLen, iter)
        elemLL := e.llvmType(iterTy.Elem)
        e.lowerIndexFor(vr, sliceLen, func(idx string) {
                elemPtr := e.fresh("sep")
                e.emitf("%s = getelementptr inbounds %s, %s* %s, i64 %s",
                        elemPtr, elemLL, elemLL, dataPtr, idx)
                elemReg := e.fresh("sev")
                e.emitf("%s = load %s, %s* %s", elemReg, elemLL, elemLL, elemPtr)
                e.storeLoopVar(vr, elemLL, elemReg)
        }, body)
}

// beginForCollect allocates the vector a value-producing `for` collects into.
func (e *Emitter) beginForCollect(v *sema.ForStmt) string {
        if v == nil || v.Collect == nil {
                return ""
        }
        return e.beginVecSlot(v.Collect)
}

// beginVecSlot allocates an empty `Vec<T>` on the stack and, when collect is not
// nil, registers the slot for that binding so the enclosing expression can read
// the result. It is the accumulator a value `for` and a comprehension both start
// from; the two differ only in what they push.
//
// The vector starts empty - a null data pointer, length 0, capacity 0, which is
// the representation `Vec::new[T]()` builds - so a loop or comprehension that
// runs zero times yields an empty vector that can still be read, pushed onto and
// dropped.
func (e *Emitter) beginVecSlot(collect *sema.LocalVar) string {
        slot := e.fresh("for.collect")
        e.emitf("%s = alloca { i8*, i64, i64 }", slot)
        v0 := e.fresh("for.collect.v")
        e.emitf("%s = insertvalue { i8*, i64, i64 } undef, i8* null, 0", v0)
        v1 := e.fresh("for.collect.v")
        e.emitf("%s = insertvalue { i8*, i64, i64 } %s, i64 0, 1", v1, v0)
        v2 := e.fresh("for.collect.v")
        e.emitf("%s = insertvalue { i8*, i64, i64 } %s, i64 0, 2", v2, v1)
        e.emitf("store { i8*, i64, i64 } %s, { i8*, i64, i64 }* %s", v2, slot)
        if collect != nil {
                e.cur.varSlots[collect] = slot
        }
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
        e.pushVecElemTyped(slot, elemLL, elemTy, val)
}

// pushVecElem appends one element of LLVM type elemLL to the vector in vecSlot,
// growing it through the runtime's kova_vec_push, which owns the reallocation and
// returns the vector's new data pointer.
func (e *Emitter) pushVecElem(vecSlot, elemLL, val string) {
        e.pushVecElemTyped(vecSlot, elemLL, nil, val)
}

// pushVecElemTyped is pushVecElem with the element's sema type, so that a
// buffer holding handles records its child layout and owns the element it is
// given (see emitter_rc.go).
func (e *Emitter) pushVecElemTyped(vecSlot, elemLL string, elemTy *sema.Type, val string) {
        if elemLL == "" {
                elemLL = "i64"
        }
        e.retainStore(val, elemTy, false)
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
        e.emitf("%s = getelementptr inbounds { i8*, i64, i64 }, { i8*, i64, i64 }* %s, i32 0, i32 0", dataAddr, vecSlot)
        lenAddr := e.fresh("for.pl")
        e.emitf("%s = getelementptr inbounds { i8*, i64, i64 }, { i8*, i64, i64 }* %s, i32 0, i32 1", lenAddr, vecSlot)
        capAddr := e.fresh("for.pc")
        e.emitf("%s = getelementptr inbounds { i8*, i64, i64 }, { i8*, i64, i64 }* %s, i32 0, i32 2", capAddr, vecSlot)
        dataVal := e.fresh("for.pdv")
        e.emitf("%s = load i8*, i8** %s", dataVal, dataAddr)
        newData := e.fresh("for.nd")
        e.emitf("%s = call i8* @kova_vec_push(i8* %s, i64* %s, i64* %s, i64 %d, i8* %s)",
                newData, dataVal, lenAddr, capAddr, elemSize, elemCast)
        e.emitf("store i8* %s, i8** %s", newData, dataAddr)
        e.tagVecBuffer(newData, elemTy, elemSize)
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
                // A `static` names storage, not a stack slot: its address is
                // the module-level global, which is what a store to it and a
                // `&STATIC` both want.
                if v.Var != nil && v.Var.Static != nil {
                        return e.staticAddr(v.Var.Static)
                }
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
                        // An indexed target whose receiver has no type used to
                        // become `store i32 42, i32* undef`: the write went
                        // nowhere, with no diagnostic. Recorded so the CLI
                        // reports E-CG-001 (emitter_failures.go).
                        e.failUntyped(v.Recv, "the receiver of an indexed assignment target")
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
