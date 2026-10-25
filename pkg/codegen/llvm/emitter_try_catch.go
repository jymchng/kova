package llvm

import (
	"fmt"

	"github.com/kova/kova-compiler/pkg/sema"
)

// This file lowers `try`/`catch`/`finally` (PRD p3-08).
//
// The lowering is branch-based, exactly as the PRD's non-goals require: there is
// no setjmp, no longjmp, no landing pad and no exception table. Three facts make
// that possible:
//
//   - A `?` inside the body knows its error type at compile time, so the checker
//     already chose the catch clause it transfers to (sema.TryExpr.Catch). The
//     emitter only has to branch to that clause's block.
//   - A `finally` block must run on every exit edge, so a stack of the try
//     regions currently open is kept; leaving a region (by `?`, by `return`, by
//     `break`/`continue`, or normally) emits the `finally` blocks of the regions
//     being left, innermost first.
//   - The try's value reaches its join point through a stack slot, because the
//     success path and every catch path store into it. A slot also keeps the
//     join block simple: N+1 predecessors write it, one `load` reads it.

// tryFrame is one `try` region being lowered.
type tryFrame struct {
	// ctx is the function the frame belongs to. A closure body is emitted by a
	// nested emitFunction call, and a `?` inside it must not jump to a label in
	// the enclosing function, so frames are only visible to their own function.
	ctx     *funcCtx
	handler map[*sema.CatchClause]string // clause -> catch block label
	slots   map[*sema.CatchClause]string // clause -> alloca holding the caught error
	finally *sema.Block
}

// frameForCatch returns the index and frame that own the given catch clause.
func (e *Emitter) frameForCatch(c *sema.CatchClause) (int, *tryFrame) {
	for i := len(e.tryStack) - 1; i >= 0; i-- {
		fr := e.tryStack[i]
		if fr.ctx != e.cur {
			continue
		}
		if _, ok := fr.handler[c]; ok {
			return i, fr
		}
	}
	return -1, nil
}

// hasPendingFinally reports whether the current function is inside a try region
// that has a `finally` and has not yet been left.
func (e *Emitter) hasPendingFinally() bool {
	for i := len(e.tryStack) - 1; i >= 0; i-- {
		if e.tryStack[i].ctx != e.cur {
			continue
		}
		if e.tryStack[i].finally != nil {
			return true
		}
	}
	return false
}

// pendingFinallyBase is the index of the OUTERMOST `try` frame belonging to the
// current function, or len(e.tryStack) when it is inside none. Passing
// `base - 1` to emitFinallysAbove therefore leaves every frame of this function,
// so a `return` or an escaping error runs all of them, innermost first.
//
// The innermost index is deliberately not used: with nested regions such as
// `try { try { return 1 } finally { inner } } finally { outer }` both cleanups
// must run, and keeping the innermost frame would leave `outer` out entirely --
// which is exactly what happened while this returned the innermost index.
func (e *Emitter) pendingFinallyBase() int {
	for i := 0; i < len(e.tryStack); i++ {
		if e.tryStack[i].ctx == e.cur {
			return i
		}
	}
	return len(e.tryStack)
}

// emitFinallysAbove emits the `finally` blocks of every frame with index > keep,
// so passing `idx-1` includes the frame at idx and passing `idx` excludes it.
// innermost first, and leaves the stack exactly as it found it.
//
// Each block is emitted with the frames at or above it hidden, so a `return` or
// `?` inside a `finally` cannot run that `finally` a second time - it sees only
// the regions still enclosing it. A `finally` that already diverged ends the
// run: the remaining blocks belong to paths that are no longer reachable.
func (e *Emitter) emitFinallysAbove(keep int) {
	saved := e.tryStack
	defer func() { e.tryStack = saved }()
	for i := len(saved) - 1; i > keep; i-- {
		fr := saved[i]
		if fr.ctx != e.cur || fr.finally == nil {
			continue
		}
		e.tryStack = saved[:i]
		e.lowerBlock(fr.finally)
		if e.cur.curBB != nil && e.cur.curBB.terminated {
			return
		}
	}
}

// lowerReturnThroughFinally emits a `return` that is inside a try region: the
// value is computed and parked in a slot, the pending `finally` blocks run, and
// only then does the function return. Parking the value first matters - the
// `finally` blocks run in between, and PRD p3-08 section 16 requires the error
// value (and, here, the result) not to be lost or duplicated.
func (e *Emitter) lowerReturnThroughFinally(v *sema.ReturnStmt) {
	val := e.lowerExpr(v.Value)
	ty := v.Value.Type()
	retTy := e.cur.fn.RetType
	if retTy == nil {
		retTy = ty
	}
	// Rebuild a Result/Option whose slots differ from the declared return type,
	// exactly as the ordinary return path does.
	if ty != nil && retTy != nil && ty.Kind == retTy.Kind &&
		(ty.Kind == sema.TypeResult || ty.Kind == sema.TypeOption) &&
		e.llvmType(ty) != e.llvmType(retTy) {
		val = e.rebuildResultValue(val, ty, retTy)
	} else {
		val = e.coerce(val, ty, retTy)
	}
	lt := e.llvmType(retTy)
	slot := e.fresh("ret.park")
	e.emitf("%s = alloca %s", slot, lt)
	e.emitf("store %s %s, %s* %s", lt, val, lt, slot)
	e.emitFinallysAbove(e.pendingFinallyBase() - 1)
	if e.cur.curBB == nil || e.cur.curBB.terminated {
		return
	}
	r := e.fresh("ret.v")
	e.emitf("%s = load %s, %s* %s", r, lt, lt, slot)
	e.emitf("ret %s %s", lt, r)
	e.cur.curBB.terminated = true
}

// lowerTryCatch lowers a try/catch/finally and yields its value ("" when the
// try produces none).
func (e *Emitter) lowerTryCatch(v *sema.TryCatch) string {
	id := e.freshId
	e.freshId++
	joinLabel := fmt.Sprintf("try_join%d", id)

	fr := &tryFrame{
		ctx:     e.cur,
		handler: make(map[*sema.CatchClause]string, len(v.Catches)),
		slots:   make(map[*sema.CatchClause]string, len(v.Catches)),
		finally: v.Finally,
	}
	for i, cc := range v.Catches {
		fr.handler[cc] = fmt.Sprintf("try_catch%d_%d", id, i)
		// The caught error value needs a home the catch block can read. The
		// whole point of the binding is that `catch e: IoErr { ... }` can use
		// `e`, so it is a real local slot rather than a discarded argument.
		if cc.Binding != nil {
			lt := e.llvmType(cc.ErrType)
			slot := e.fresh("try.errs")
			e.emitf("%s = alloca %s", slot, lt)
			fr.slots[cc] = slot
		}
	}

	tcTy := v.Ty
	hasValue := tcTy != nil && tcTy.Kind != sema.TypeUnit && e.llvmType(tcTy) != "{}" && e.llvmType(tcTy) != "void"
	var resultSlot string
	if hasValue {
		lt := e.llvmType(tcTy)
		resultSlot = e.fresh("try.res")
		e.emitf("%s = alloca %s", resultSlot, lt)
	}

	depth := len(e.tryStack)
	e.tryStack = append(e.tryStack, fr)

	// Value of a block whose value is the try's, used to coerce at the join.
	blockValType := func(b *sema.Block) *sema.Type {
		if b == nil {
			return nil
		}
		if b.Expr != nil {
			return b.Expr.Type()
		}
		return b.Type
	}
	storeResult := func(val string, valTy *sema.Type) {
		if !hasValue {
			return
		}
		lt := e.llvmType(tcTy)
		e.emitf("store %s %s, %s* %s", lt, e.coerce(val, valTy, tcTy), lt, resultSlot)
	}

	reachedJoin := false

	// Success path: the body's value, then this region's own `finally`.
	bodyVal := e.lowerBlock(v.Body)
	if e.cur.curBB == nil || !e.cur.curBB.terminated {
		e.emitFinallysAbove(depth - 1)
		if e.cur.curBB != nil && !e.cur.curBB.terminated {
			storeResult(bodyVal, blockValType(v.Body))
			e.emitf("br label %%%s", joinLabel)
			e.cur.curBB.terminated = true
			reachedJoin = true
		}
	}

	// One block per catch clause. They are entered only from a `?` that the
	// checker matched to this clause, so there is no run-time test here.
	for _, cc := range v.Catches {
		e.newBB(fr.handler[cc])
		if cc.Binding != nil {
			e.cur.varSlots[cc.Binding] = fr.slots[cc]
		}
		cval := e.lowerBlock(cc.Body)
		if e.cur.curBB == nil || !e.cur.curBB.terminated {
			e.emitFinallysAbove(depth - 1)
			if e.cur.curBB != nil && !e.cur.curBB.terminated {
				storeResult(cval, blockValType(cc.Body))
				e.emitf("br label %%%s", joinLabel)
				e.cur.curBB.terminated = true
				reachedJoin = true
			}
		}
	}

	e.tryStack = e.tryStack[:depth]
	e.newBB(joinLabel)
	if !reachedJoin {
		// Every path diverged (each one returned, panicked or looped forever),
		// so nothing reaches the join. Saying so keeps the IR well-formed
		// instead of leaving a block with no terminator.
		e.emitf("unreachable")
		e.cur.curBB.terminated = true
		return ""
	}
	if hasValue {
		lt := e.llvmType(tcTy)
		r := e.fresh("try.val")
		e.emitf("%s = load %s, %s* %s", r, lt, lt, resultSlot)
		return r
	}
	return ""
}
