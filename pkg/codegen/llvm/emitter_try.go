package llvm

import (
	"fmt"

	"github.com/kova/kova-compiler/pkg/sema"
)

// lowerTryExpr lowers the `?` operator. The inner expression has type
// Result<T, E>; the enclosing function returns Result<U, E2> where E2
// is compatible with E.
//
// Emitted code:
//   1. Lower the inner expression to get its Result<T, E> value.
//   2. Extract the is_ok tag (i8 at index 0).
//   3. Branch on is_ok:
//      - Ok: extract the T value (index 1) and yield it as the
//            expression's value.
//      - Err: extract the E value (index 2), build a Result<Unit, E2>
//             with is_ok=0, ok=zeroinitializer, err=<coerced E value>,
//             and emit `ret` (early return from the enclosing function).
//   4. The Ok branch falls through to the next instruction.
//
// Note: this relies on the enclosing function's return block. Since
// the emitter emits instructions inline, the early return is just a
// `ret` instruction in the Err block. The Ok block continues with
// whatever code follows the TryExpr.
func (e *Emitter) lowerTryExpr(v *sema.TryExpr) string {
	innerVal := e.lowerExpr(v.Inner)
	innerTy := v.Inner.Type()
	if innerTy == nil || !innerTy.IsResult() {
		return "undef"
	}
	okLL := e.llvmType(innerTy.Elem)
	errLL := e.llvmType(innerTy.Output)
	resLL := "{ i8, " + okLL + ", " + errLL + " }"

	isOkReg := e.fresh("try.is")
	e.emitf("%s = extractvalue %s %s, 0", isOkReg, resLL, innerVal)
	isOkI1 := e.fresh("try.is.i1")
	e.emitf("%s = trunc i8 %s to i1", isOkI1, isOkReg)

	e.freshId++
	okLabel := fmt.Sprintf("try_ok%d", e.freshId)
	e.freshId++
	errLabel := fmt.Sprintf("try_err%d", e.freshId)
	e.emitf("br i1 %s, label %%%s, label %%%s", isOkI1, okLabel, errLabel)

	// Err branch: extract E value, build Result<Unit, E2>, return early.
	e.newBB(errLabel)
	errReg := e.fresh("try.err")
	e.emitf("%s = extractvalue %s %s, 2", errReg, resLL, innerVal)

	// Inside a `try` region, an error the checker matched to a catch clause
	// transfers to that clause instead of returning from the function: store
	// the error value where the clause's binding reads it, run the `finally`
	// blocks of the regions being left (PRD p3-08: `finally` runs on the error
	// path too), and branch to the clause's block. There is no run-time type
	// test here - the clause was chosen at check time, which is the whole
	// reason this lowering needs no exception table.
	if v.Catch != nil {
		if idx, fr := e.frameForCatch(v.Catch); fr != nil {
			if slot := fr.slots[v.Catch]; slot != "" {
				lt := e.llvmType(v.ErrType)
				e.emitf("store %s %s, %s* %s", lt, errReg, lt, slot)
			}
			e.emitFinallysAbove(idx)
			if e.cur.curBB == nil || !e.cur.curBB.terminated {
				e.emitf("br label %%%s", fr.handler[v.Catch])
				e.cur.curBB.terminated = true
			}
			// The Ok path continues exactly as it would without a handler.
			e.newBB(okLabel)
			okReg := e.fresh("try.ok")
			e.emitf("%s = extractvalue %s %s, 1", okReg, resLL, innerVal)
			return okReg
		}
	}

	// Coerce E to the enclosing function's E2. When the program declares a
	// matching `impl From<E> for E2`, call that conversion so the converted
	// value is what the caller receives; otherwise fall back to the built-in
	// field coercions (&str -> String, recursive Result/Option rebuilds).
	var errVal string
	if v.Conv != nil && v.Conv.Fn != nil {
		fnName := v.Conv.Fn.LLVMName
		if fnName == "" {
			fnName = "kova_" + v.Conv.Fn.Name
		}
		srcLL := e.llvmType(v.Conv.Src)
		dstLL := e.llvmType(v.Conv.Dst)
		convReg := e.fresh("try.conv")
		e.emitf("%s = call %s @%s(%s %s)", convReg, dstLL, fnName, srcLL, errReg)
		errVal = convReg
	} else if v.FnResultType != nil && v.FnResultType.IsResult() {
		fnErrTy := v.FnResultType.Output
		if e.llvmType(innerTy.Output) != e.llvmType(fnErrTy) {
			errVal = e.coerceFieldValue(errReg, innerTy.Output, fnErrTy)
		} else {
			errVal = errReg
		}
	} else {
		errVal = errReg
	}

	// Build the early-return value: Result<Unit, E2> with is_ok=0,
	// ok=zeroinitializer, err=<coerced E value>.
	if v.FnResultType != nil && v.FnResultType.IsResult() {
		fnResLL := e.llvmType(v.FnResultType)
		fnOkLL := e.llvmType(v.FnResultType.Elem)
		fnErrLL := e.llvmType(v.FnResultType.Output)
		earlyRet := e.fresh("try.ret")
		e.emitf("%s = insertvalue %s undef, i8 0, 0", earlyRet, fnResLL)
		earlyRet2 := e.fresh("try.ret2")
		e.emitf("%s = insertvalue %s %s, %s zeroinitializer, 1", earlyRet2, fnResLL, earlyRet, fnOkLL)
		earlyRet3 := e.fresh("try.ret3")
		e.emitf("%s = insertvalue %s %s, %s %s, 2", earlyRet3, fnResLL, earlyRet2, fnErrLL, errVal)
		// An error that no clause handles leaves the enclosing function -- PRD
		// p3-08 section 13, "unmatched errors propagate to the caller". This is
		// an exit edge like any other, so the `finally` blocks of every try
		// region being left must run before the function actually returns.
		// Leaving them out dropped cleanup on precisely the path where an error
		// escapes and the caller is least able to compensate. The value being
		// returned is computed first and stays in an SSA register, so running
		// the blocks in between cannot lose or duplicate it (section 16).
		e.emitFinallysAbove(e.pendingFinallyBase() - 1)
		if e.cur.curBB == nil || !e.cur.curBB.terminated {
			e.emitf("ret %s %s", fnResLL, earlyRet3)
		}
	} else {
		// No enclosing Result return type — this is a type error already
		// reported by the checker. Emit unreachable to keep the IR valid.
		e.emitf("unreachable")
	}
	e.cur.curBB.terminated = true

	// Ok branch: extract the T value.
	e.newBB(okLabel)
	okReg := e.fresh("try.ok")
	e.emitf("%s = extractvalue %s %s, 1", okReg, resLL, innerVal)
	return okReg
}
