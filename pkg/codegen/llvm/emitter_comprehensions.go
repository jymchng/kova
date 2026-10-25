package llvm

import (
	"fmt"

	"github.com/kova/kova-compiler/pkg/sema"
)

// lowerComprehension lowers `[expr for x in iter]` and its filtered form
// `[expr for x in iter if cond]` to the `Vec<T>` they describe (PRD p2-10).
//
// The comprehension *is* a loop that collects, so it is lowered as one: the
// accumulator is the empty `Vec<T>` a value `for` builds (beginVecSlot), the walk
// over the source is the same iteration (lowerIterFor), and appending an element
// is the same push (pushVecElem). Nothing here knows how an array, a slice, a
// `Vec` or a string is traversed, which is the point: a comprehension accepts
// exactly the iterables the checker accepts for a `for`, because it is that loop.
// Before this, the comprehension carried a second, private loop that understood
// only arrays and `Vec`s and fell back to a length of 0 for everything else - so a
// comprehension over the `&[T]` a slice expression produces, or over a `&str`,
// collected nothing and emitted an element store whose value had never been
// computed, i.e. invalid IR rather than a diagnostic.
//
// Clauses nest: `[e for x in xs for y in ys]` is the cross product, so clause i+1
// is lowered inside clause i's body and the value is pushed once per innermost
// iteration, in the order the loops run (PRD section 8: clauses evaluate
// left to right).
func (e *Emitter) lowerComprehension(v *sema.ComprehensionExpr) string {
	if v == nil || v.Expr == nil || len(v.Clauses) == 0 {
		return "undef"
	}
	// The element type is the value type the checker inferred for the
	// result vector - `Vec<T>` where T is what one iteration contributes.
	elemTy := v.Expr.Type()
	if v.Ty != nil && v.Ty.Elem != nil {
		elemTy = v.Ty.Elem
	}
	elemLL := e.llvmType(elemTy)
	if elemLL == "" || elemLL == "{}" {
		elemLL = "i64"
	}
	slot := e.beginVecSlot(nil)
	e.lowerComprehensionClause(v, 0, slot, elemTy, elemLL)
	return e.endForCollect(slot)
}

// lowerComprehensionClause lowers clause i of the comprehension - its iteration,
// guarded by its filters - with the remaining clauses (and finally the push of the
// value expression) nested inside. A nested clause's iterable is evaluated once
// per iteration of the clause above it, which is what makes the later clause able
// to walk something derived from an earlier variable.
func (e *Emitter) lowerComprehensionClause(v *sema.ComprehensionExpr, i int, slot string, elemTy *sema.Type, elemLL string) {
	cl := v.Clauses[i]
	iter := e.lowerExpr(cl.Iter)
	iterTy := cl.Iter.Type()
	if iterTy == nil {
		return
	}
	e.lowerIterFor(cl.Var, cl.Iter, iterTy, iter, func() {
		body := func() {
			if i+1 < len(v.Clauses) {
				e.lowerComprehensionClause(v, i+1, slot, elemTy, elemLL)
				return
			}
			e.pushVecElem(slot, elemLL, e.coerce(e.lowerExpr(v.Expr), v.Expr.Type(), elemTy))
		}
		e.lowerComprehensionFilters(cl.Filters, 0, body)
	})
}

// lowerComprehensionFilters evaluates a clause's filters in source order and runs
// body only when every one of them holds. A filter that fails branches straight to
// the advance block of the loop it guards (the same label `continue` uses), so the
// element is dropped *and* the loop still moves: the remainder of this clause's
// body - the nested clauses and the push - is skipped, exactly as a `continue`
// would skip it. That is also why the filters of an outer clause are evaluated
// once per element of that clause rather than once per innermost element.
func (e *Emitter) lowerComprehensionFilters(filters []sema.Expr, i int, body func()) {
	if i >= len(filters) {
		body()
		return
	}
	cond := e.lowerExpr(filters[i])
	keepLabel := fmt.Sprintf("comp_keep%d", e.freshId)
	e.freshId++
	skipLabel := e.cur.loopStack[len(e.cur.loopStack)-1].continueLabel
	e.emitf("br i1 %s, label %%%s, label %%%s", cond, keepLabel, skipLabel)
	e.cur.curBB.terminated = true
	e.newBB(keepLabel)
	e.lowerComprehensionFilters(filters, i+1, body)
}
