package llvm

import (
	"fmt"

	"github.com/kova/kova-compiler/pkg/sema"
)

// lowerComprehension lowers one of the four comprehension forms to the
// collection its bracket names (PRD p2-10 and the set/map/tuple extension):
//
//	[expr for x in iter]      -> Vec<T>
//	{expr for x in iter}      -> Set<T>
//	{key: val for x in iter}  -> HashMap<K, V>
//	(expr for x in iter)      -> (T, ..., T), a fixed-length tuple
//
// The comprehension *is* a loop that collects, so all four are lowered as one: the
// walk over the source is the same iteration (lowerIterFor), the clauses nest the
// same way, and the filters branch the same way. What differs is only the
// accumulator the loop starts from and what one iteration stores in it, which is
// why the four kinds share lowerComprehensionClause and differ in the push they
// hand it. Nothing here knows how an array, a slice, a `Vec` or a string is
// traversed, which is the point: a comprehension accepts exactly the iterables the
// checker accepts for a `for`, because it is that loop.
//
// Clauses nest: `[e for x in xs for y in ys]` is the cross product, so clause i+1
// is lowered inside clause i's body and the value is stored once per innermost
// iteration, in the order the loops run (PRD section 8: clauses evaluate
// left to right).
func (e *Emitter) lowerComprehension(v *sema.ComprehensionExpr) string {
	if v == nil || v.Expr == nil || len(v.Clauses) == 0 {
		return "undef"
	}
	switch v.Kind {
	case sema.CompSet, sema.CompMap:
		return e.lowerHashComprehension(v)
	case sema.CompTuple:
		return e.lowerTupleComprehension(v)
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
	e.lowerComprehensionClause(v, 0, func() {
		e.pushVecElemTyped(slot, elemLL, elemTy, e.coerce(e.lowerExpr(v.Expr), v.Expr.Type(), elemTy))
	})
	return e.endForCollect(slot)
}

// lowerHashComprehension lowers the brace forms, which collect into the same
// three-word `{ i8*, i64, i64 }` descriptor a `Vec` uses - buckets, length,
// capacity - so the accumulator is beginVecSlot's zeroed descriptor and the insert
// is the runtime call the equivalent method lowers to. A set is a map without a
// value, so the two differ only in the call and in what one iteration computes.
//
// The duplicate policy follows from `kova_set_insert` being idempotent for a key
// it already holds: `{x % 2 for x in [1, 2, 3, 4]}` has two elements, because a set
// has no second slot for a value it already keys. A map comprehension keeps the
// last write for a repeated key, exactly as `m.insert(k, v)` in a loop would.
func (e *Emitter) lowerHashComprehension(v *sema.ComprehensionExpr) string {
	slot := e.beginVecSlot(nil)
	if v.Kind == sema.CompMap {
		keyTy := v.Key.Type()
		valTy := v.Expr.Type()
		if v.Ty != nil {
			if v.Ty.Elem != nil {
				keyTy = v.Ty.Elem
			}
			if v.Ty.Output != nil {
				valTy = v.Ty.Output
			}
		}
		e.lowerComprehensionClause(v, 0, func() {
			// Key first, then value: the entry is written that way round and a
			// value expression with a side effect must not jump ahead of the key.
			key := e.lowerExpr(v.Key)
			val := e.lowerExpr(v.Expr)
			e.insertMapEntry(slot, keyTy, valTy, key, val)
		})
		return e.endForCollect(slot)
	}
	elemTy := v.Expr.Type()
	if v.Ty != nil && v.Ty.Elem != nil {
		elemTy = v.Ty.Elem
	}
	e.lowerComprehensionClause(v, 0, func() {
		e.insertSetElem(slot, elemTy, e.lowerExpr(v.Expr))
	})
	return e.endForCollect(slot)
}

// lowerTupleComprehension lowers `(expr for x in anArray)`. The result's arity is
// fixed by the checker (it is the source array's static length), so the elements
// are collected in an `[N x T]` buffer indexed by the iteration count and the
// tuple value is built from it afterwards with one extractvalue/insertvalue pair
// per element. Building it that way keeps the stores and the aggregate's own type
// apart: a struct field index in a getelementptr has to be a constant, and the
// iteration count is a register.
func (e *Emitter) lowerTupleComprehension(v *sema.ComprehensionExpr) string {
	if v.Ty == nil || v.Ty.Kind != sema.TypeTuple || len(v.Ty.Fields) == 0 {
		return "undef"
	}
	n := len(v.Ty.Fields)
	elemTy := v.Expr.Type()
	if v.Ty.Fields[0].Type != nil {
		elemTy = v.Ty.Fields[0].Type
	}
	elemLL := e.llvmType(elemTy)
	if elemLL == "" || elemLL == "{}" {
		elemLL = "i64"
	}
	tupLL := e.llvmType(v.Ty)
	arrLL := fmt.Sprintf("[%d x %s]", n, elemLL)
	buf := e.fresh("tup.buf")
	e.emitf("%s = alloca %s", buf, arrLL)
	idxSlot := e.fresh("tup.i")
	e.emitf("%s = alloca i64", idxSlot)
	e.emitf("store i64 0, i64* %s", idxSlot)
	e.lowerComprehensionClause(v, 0, func() {
		val := e.coerce(e.lowerExpr(v.Expr), v.Expr.Type(), elemTy)
		idx := e.fresh("tup.iv")
		e.emitf("%s = load i64, i64* %s", idx, idxSlot)
		dst := e.fresh("tup.ep")
		e.emitf("%s = getelementptr inbounds %s, %s* %s, i64 0, i64 %s", dst, arrLL, arrLL, buf, idx)
		e.emitf("store %s %s, %s* %s", elemLL, val, elemLL, dst)
		next := e.fresh("tup.in")
		e.emitf("%s = add i64 %s, 1", next, idx)
		e.emitf("store i64 %s, i64* %s", next, idxSlot)
	})
	storage := e.fresh("tup.av")
	e.emitf("%s = load %s, %s* %s", storage, arrLL, arrLL, buf)
	value := "undef"
	for i := 0; i < n; i++ {
		elem := e.fresh("tup.e")
		e.emitf("%s = extractvalue %s %s, %d", elem, arrLL, storage, i)
		built := e.fresh("tup.v")
		e.emitf("%s = insertvalue %s %s, %s %s, %d", built, tupLL, value, elemLL, elem, i)
		value = built
	}
	return value
}

// insertSetElem adds one element to the set a comprehension accumulates. The
// accumulator is the descriptor beginVecSlot built and the insert is the call
// `s.insert(x)` lowers to, so a set comprehension and a loop of inserts build the
// same set - including the idempotence that makes a repeated element vanish.
func (e *Emitter) insertSetElem(slot string, elemTy *sema.Type, val string) {
	elemLL := e.llvmType(elemTy)
	if elemLL == "" || elemLL == "{}" {
		elemLL = "i64"
	}
	size, _ := llvmTypeSizeAlign(elemLL)
	if size == 0 {
		size = 1
	}
	// The set's bucket array owns its copy of the member.
	e.retainStore(val, elemTy, false)
	bAddr := e.fresh("sc.b")
	e.emitf("%s = getelementptr inbounds { i8*, i64, i64 }, { i8*, i64, i64 }* %s, i32 0, i32 0", bAddr, slot)
	lAddr := e.fresh("sc.l")
	e.emitf("%s = getelementptr inbounds { i8*, i64, i64 }, { i8*, i64, i64 }* %s, i32 0, i32 1", lAddr, slot)
	cAddr := e.fresh("sc.c")
	e.emitf("%s = getelementptr inbounds { i8*, i64, i64 }, { i8*, i64, i64 }* %s, i32 0, i32 2", cAddr, slot)
	buckets := e.fresh("sc.bv")
	e.emitf("%s = load i8*, i8** %s", buckets, bAddr)
	elemSlot := e.fresh("sc.k")
	e.emitf("%s = alloca %s", elemSlot, elemLL)
	e.emitf("store %s %s, %s* %s", elemLL, val, elemLL, elemSlot)
	elemCast := e.fresh("sc.kc")
	e.emitf("%s = bitcast %s* %s to i8*", elemCast, elemLL, elemSlot)
	grown := e.fresh("sc.nb")
	e.emitf("%s = call i8* @%s(i8* %s, i64* %s, i64* %s, i64 %d, i8* %s)",
		grown, keyedSymbol("kova_set_insert", elemTy), buckets, lAddr, cAddr, size, elemCast)
	e.emitf("store i8* %s, i8** %s", grown, bAddr)
}

// insertMapEntry adds one key/value pair to the map a comprehension accumulates,
// with the call `m.insert(k, v)` lowers to. Both operands are stored in temporaries
// first because the runtime takes addresses, and the runtime owns the growth: it
// returns the new bucket pointer, which is written back into the descriptor.
func (e *Emitter) insertMapEntry(slot string, keyTy, valTy *sema.Type, key, val string) {
	keyLL := e.llvmType(keyTy)
	if keyLL == "" || keyLL == "{}" {
		keyLL = "i64"
	}
	valLL := e.llvmType(valTy)
	if valLL == "" || valLL == "{}" {
		valLL = "i64"
	}
	keySize, _ := llvmTypeSizeAlign(keyLL)
	if keySize == 0 {
		keySize = 1
	}
	valSize, _ := llvmTypeSizeAlign(valLL)
	if valSize == 0 {
		valSize = 1
	}
	// The map's bucket array owns its copies of the key and the value.
	e.retainStore(key, keyTy, false)
	e.retainStore(val, valTy, false)
	bAddr := e.fresh("mc.b")
	e.emitf("%s = getelementptr inbounds { i8*, i64, i64 }, { i8*, i64, i64 }* %s, i32 0, i32 0", bAddr, slot)
	lAddr := e.fresh("mc.l")
	e.emitf("%s = getelementptr inbounds { i8*, i64, i64 }, { i8*, i64, i64 }* %s, i32 0, i32 1", lAddr, slot)
	cAddr := e.fresh("mc.c")
	e.emitf("%s = getelementptr inbounds { i8*, i64, i64 }, { i8*, i64, i64 }* %s, i32 0, i32 2", cAddr, slot)
	buckets := e.fresh("mc.bv")
	e.emitf("%s = load i8*, i8** %s", buckets, bAddr)
	keySlot := e.fresh("mc.k")
	e.emitf("%s = alloca %s", keySlot, keyLL)
	e.emitf("store %s %s, %s* %s", keyLL, key, keyLL, keySlot)
	valSlot := e.fresh("mc.v")
	e.emitf("%s = alloca %s", valSlot, valLL)
	e.emitf("store %s %s, %s* %s", valLL, val, valLL, valSlot)
	keyCast := e.fresh("mc.kc")
	e.emitf("%s = bitcast %s* %s to i8*", keyCast, keyLL, keySlot)
	valCast := e.fresh("mc.vc")
	e.emitf("%s = bitcast %s* %s to i8*", valCast, valLL, valSlot)
	grown := e.fresh("mc.nb")
	e.emitf("%s = call i8* @%s(i8* %s, i64* %s, i64* %s, i64 %d, i64 %d, i8* %s, i8* %s)",
		grown, keyedSymbol("kova_hashmap_insert", keyTy), buckets, lAddr, cAddr, keySize, valSize, keyCast, valCast)
	e.emitf("store i8* %s, i8** %s", grown, bAddr)
}

// lowerComprehensionClause lowers clause i of the comprehension - its iteration,
// guarded by its filters - with the remaining clauses (and finally push) nested
// inside. A nested clause's iterable is evaluated once per iteration of the clause
// above it, which is what makes the later clause able to walk something derived
// from an earlier variable.
//
// push is what one innermost iteration contributes to the accumulator, so it is the
// only part of the loop the four comprehension kinds do not share.
func (e *Emitter) lowerComprehensionClause(v *sema.ComprehensionExpr, i int, push func()) {
	cl := v.Clauses[i]
	iter := e.lowerExpr(cl.Iter)
	iterTy := cl.Iter.Type()
	if iterTy == nil {
		return
	}
	e.lowerIterFor(cl.Var, cl.Iter, iterTy, iter, func() {
		body := func() {
			if i+1 < len(v.Clauses) {
				e.lowerComprehensionClause(v, i+1, push)
				return
			}
			push()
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
