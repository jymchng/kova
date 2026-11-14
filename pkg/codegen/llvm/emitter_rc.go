package llvm

import (
	"github.com/kova/kova-compiler/pkg/sema"
)

// Reference counting in emitted code.
//
// The runtime counts references (std/runtime/gc.kova);
// this file is where the compiler says *when* a count changes. Codegen emits
// exactly two calls:
//
//	kova_retain(i8*)    a heap-backed value has been copied into a new owner
//	kova_release(i8*)   an owner has died
//
// A "heap-backed value" - a *handle* - is one whose representation is a small
// descriptor whose first word points into the managed heap:
//
//	String     { i8* data, i64 len }          -> word 0 owns `data`
//	Vec[T]     { i8* data, i64 len, i64 cap } -> word 0 owns `data`
//	Set[T]     { i8* data, i64 len, i64 cap } -> word 0 owns the buckets
//	HashMap    { i8* data, i64 len, i64 cap } -> word 0 owns the buckets
//
// Copies of an *inline* value (an integer, a struct, an array, a `&T`) are
// byte copies of something that owns no heap buffer, so nothing is emitted for
// them; a struct or tuple that contains a handle is retained field by field at
// the point where it is built, in the literal lowerings.
//
// Ownership rules, in one place, because every emit site below depends on
// them holding:
//
//  1. A **fresh** handle - the result of a call, a method call, a builtin that
//     builds a value, a comprehension, or a string concatenation - carries one
//     owned reference with it. Storing it into a local or returning it moves
//     that reference; no retain is emitted.
//  2. Any **copy** of an existing handle - a variable read, a field read, an
//     index read, an `if`/`match`/block value, a coercion - is retained before
//     it is stored into a new owner, because two owners now name one object.
//  3. Every owner **releases** what it holds when it dies:
//       - a local's slot, at the end of the lexical scope that declared it
//         (`rcScope`, below) and before a `return`;
//       - a container element, key or value, by the buffer that holds it -
//         the buffer is released as a unit and the runtime releases its
//         children through the child layout the emitter records with
//         `kova_gc_set_children` (see tagVecBuffer);
//       - a struct/tuple/array/enum payload, field by field, at the point
//         where the aggregate is built (see retainStore).
//  4. A `return`ed handle is retained before the returning frame's locals are
//     released, so the value the caller receives cannot be freed by the frame
//     that produced it.
//
// The failure modes are deliberately asymmetric. A retain that is never
// matched leaks one reference and the object survives; a *release* that is
// unmatched could free an object another owner still names. The runtime makes
// even that survivable - `kova_release` resolves its argument against the
// heap's pointer table and ignores anything that is not a live object's
// payload start, and it never frees an object no owner has claimed - but the
// rules above are what keep the counts balanced rather than merely safe.

// compoundBaseOp returns the operator a compound assignment applies, or "" for
// a plain `=`.
//
// The parser records the statement's spelling (`"+="`, `">>="`) in the HIR and
// the lowering needs the operator behind it (`"+"`, `">>"`). Keeping this in one
// place means the set of compound forms the language accepts is listed once,
// rather than in the parser, the checker and the emitter separately.
func compoundBaseOp(op string) string {
	if len(op) < 2 || op[len(op)-1] != '=' || op == "=" || op == "==" || op == "!=" ||
		op == "<=" || op == ">=" {
		return ""
	}
	return op[:len(op)-1]
}

// isHandleType reports whether a value of type t is a reference-counted
// handle: a value that owns a managed allocation through one of its words.
func isHandleType(t *sema.Type) bool {
	return handleWord(t) >= 0
}

// handleWord is the index of the word in `t`'s representation that owns the
// managed allocation, or -1 when `t` owns nothing.
//
// Most handles put it first: a `String`, `Vec`, `Set` or `HashMap` descriptor
// is { ptr, ... }. A trait object is not a descriptor but a `{ vtable, data }`
// fat pointer, and it is word **1** that owns the box a boxing coercion
// allocated -- word 0 is a pointer to a global vtable, so counting it would
// retain, release and free a constant, which is why the index has to be a
// property of the type rather than of the calling site.
func handleWord(t *sema.Type) int {
	if t == nil {
		return -1
	}
	switch t.Kind {
	case sema.TypeString, sema.TypeVec, sema.TypeSet, sema.TypeHashMap:
		return 0
	case sema.TypeTraitObj:
		return 1
	case sema.TypeClosure:
		// A closure value is { fn_ptr, env_ptr }: word 0 is code, word 1 is
		// the environment the closure creation allocated.
		return 1
	}
	return -1
}

// isFreshHandleRef reports whether the expression produces a handle that
// already carries an owned reference (rule 1 above), so that storing it into a
// new owner must not retain it. Everything else is a copy (rule 2).
func isFreshHandleRef(ex sema.Expr) bool {
	if ex == nil {
		return false
	}
	switch v := ex.(type) {
	case *sema.MethodCallExpr:
		// Most methods that return a handle build a new one (`to_string`,
		// `split`, `map`, `trim`, ...), so the result carries its own
		// reference. The element readers do not: `get`, `first`, `last`,
		// `front`, `back` and `peek` hand back a *copy* of a descriptor the
		// container still owns, so the copy has to be retained before it is
		// stored anywhere. `pop` is the exception - it removes the element
		// and hands its reference over - and `option_unwrap`/`result_unwrap`
		// are readers like `get`, not element removals.
		// The spellings below are the HIR's normalized `BuiltinName`s, not
		// the source spellings: the emitter dispatches on `vec_get`, and a
		// list written with `get` matched nothing, so every `v.get(i)` that
		// was pushed into another container was stored *without* a retain
		// and the copy died with the source (measured: copying a Vec[String]
		// through `out.push(names.get(i))` turned every earlier element into
		// the newest one).
		//
		// `option_unwrap` and `result_unwrap` are on this list for that same
		// reason: their lowering is an `extractvalue` of the payload word out
		// of the option's own `{ tag, payload }` aggregate (emitter_calls.go,
		// the "option_unwrap"/"result_unwrap" arms), so what they hand back is
		// a second name for a descriptor the option still owns. Measured with
		// one compiler and a one-line edit to this list per row, on a program
		// that pushes `o.unwrap()` into a Vec, lets the Option and the local
		// that fed it die inside a block, allocates 50 same-size strings, and
		// then reads the Vec:
		//
		//	classified   element after the churn
		//	fresh        ZZZZ-ZZZZ-ZZZZ / false  (the owner's release freed it)
		//	copy         oooo-oooo-oooo / true
		//
		// The Option has to be built inline from a live local for that
		// comparison to be about this row. An Option *returned* from a function
		// currently hands back a payload the callee has already released (the
		// `Some(x)` store does not retain), so a program written that way
		// measures that defect instead and prints ZZZZ under either
		// classification.
		//
		// `vec_pop` is the opposite case and must stay *off* this list: it is a
		// transfer, not a read. `kova_vec_pop` removes the element and clears
		// the vacated slot (std/runtime/collections.kova), so the caller
		// receives the reference the buffer used to hold and storing it into a
		// new owner must not retain again. Both classifications print every
		// value correctly, so the transfer has to be pinned by a byte count -
		// and the count only moves once the buffers are gone. 100 push-then-pop
		// iterations inside one function, `gc_live_bytes()` sampled before and
		// after the call:
		//
		//	classified   live bytes left behind
		//	fresh        0
		//	copy         1500  (15 per iteration, one payload block each)
		//
		// Sampling inside the loop instead reads 0 for both builds, because the
		// destination Vec still owns every element at that point; the extra
		// reference only becomes visible once the container is released. That
		// is the trap the first version of this comment fell into.
		//
		// Keep this list in step with the `case` labels in emitter_calls.go that
		// lower to an element read: emitter_rc_fresh_test.go reads that file,
		// finds every such label, and compares it with this classification.
		if v.IsBuiltin {
			switch v.BuiltinName {
			case "vec_get", "vec_first", "vec_last", "hashmap_get",
				"option_unwrap", "result_unwrap":
				return false
			}
		}
		if v.Method != nil {
			switch v.Method.Name {
			case "get", "pop", "first", "last", "front", "back", "peek":
				return false
			}
		}
		return true
	case *sema.CallExpr, *sema.BuiltinExpr,
		*sema.ComprehensionExpr, *sema.StringLit, *sema.FunctionRefExpr,
		*sema.ClosureExpr:
		// A string literal is not a heap object at all (its bytes live in a
		// global), which the validated release copes with; treating it as
		// fresh keeps the emitted IR smaller.
		return true
	case *sema.BinaryExpr:
		// `a + b` on two strings allocates a new buffer.
		return isHandleType(ex.Type())
	case *sema.CoerceExpr:
		// The coercions that allocate a box produce a value that carries the
		// reference the box was born with, so storing it must not retain.
		// Every other coercion either reuses an existing pointer or produces
		// something that owns nothing.
		if coercerBoxes(v) {
			return true
		}
		return isFreshHandleRef(v.Inner)
	}
	return false
}

// handlePtr extracts the heap pointer of a handle value: word 0 of the
// descriptor, which is the allocation the reference is counted on.
func (e *Emitter) handlePtr(val string, t *sema.Type) string {
	reg := e.fresh("rc.ptr")
	e.emitf("%s = extractvalue %s %s, %d", reg, e.llvmType(t), val, handleWord(t))
	return reg
}

// emitRetain records one more owner of `val`. It is a no-op for a value that
// is not a handle, and it returns the register a caller may keep using.
func (e *Emitter) emitRetain(val string, t *sema.Type) string {
	if !isHandleType(t) || val == "" {
		return val
	}
	ptr := e.handlePtr(val, t)
	reg := e.fresh("rc.ret")
	e.emitf("%s = call i8* @kova_retain(i8* %s)", reg, ptr)
	return reg
}

// emitRelease drops one owner of `val`. The runtime ignores a pointer that
// names no live allocation, so this is safe on a global string literal or on
// an object that another release already freed.
func (e *Emitter) emitRelease(val string, t *sema.Type) {
	if !isHandleType(t) || val == "" {
		return
	}
	ptr := e.handlePtr(val, t)
	e.emitf("call void @kova_release(i8* %s)", ptr)
}

// isTextHandle reports whether t is a text handle - `String` or `&str` - whose
// identity as a map key or a set member is the bytes it points at rather than
// the handle's own storage.
func isTextHandle(t *sema.Type) bool {
	if t == nil {
		return false
	}
	return t.Kind == sema.TypeString || t.Kind == sema.TypeStrRef
}

// keyedSymbol picks the runtime entry point for a map or set operation: the
// text-keyed spelling when the key is a text handle, the blob spelling
// otherwise. The two differ only in what the runtime hashes and compares (see
// std/runtime/collections.kova), never in the descriptor or the slot layout.
func keyedSymbol(base string, keyTy *sema.Type) string {
	if isTextHandle(keyTy) {
		return base + "_str"
	}
	return base
}

// retainStore retains `val` before it is stored into a heap-owning field,
// element or payload slot, so the aggregate names the object with a reference
// of its own. `fresh` says whether the value already carries an owned
// reference that the store is taking over.
func (e *Emitter) retainStore(val string, t *sema.Type, fresh bool) {
	if fresh {
		return
	}
	e.emitRetain(val, t)
}

// tagVecBuffer records the child layout of a Vec's backing buffer.
//
// The collector has to know which words of a buffer are heap pointers without
// guessing: an over-count could free a live object, so a layout is only ever
// recorded when it is exactly true. A Vec of strings, of Vecs, of sets or of
// maps stores a descriptor per element whose word 0 is the element's own
// allocation, which is precisely KOVA_GC_CHILDREN_STRIDE with stride =
// element size. A Vec of integers, floats, chars, structs or arrays owns no
// heap memory, so nothing is recorded and the collector under-counts (keeping
// objects alive rather than freeing them).
//
// The recorded count is the buffer's *capacity*, because that is what the
// buffer object knows (std/runtime/gc.kova gc_child_count), so "exactly true"
// rests on the slots between len and cap reading null: gc_alloc zeroes every
// allocation, and kova_vec_pop clears the slot it vacates.
//
// Only the zeroing is measured load-bearing. At 8ca90e6, keeping the zeroing
// and reverting std/runtime/collections.kova to the parent commit - so pop
// leaves its vacated slot exactly as it was - leaves every fixture that the
// zeroing fixed byte-identical to stage-0's dump: the pointer-slot reducer
// /root/gotmp/g94e/r2.kova, tests/integration/test_compound_assign_deref.kova,
// tests/acceptance/ergonomics_slicing/main.kova and
// tests/integration/test_vec_algorithms.kova. Reverting the zeroing instead
// brings the wrong-node dumps back. So the stale pointer that released a live
// object lived in a slot the program had *never written*, not in one pop had
// vacated, and pop's clear is a documented invariant of the buffer's accounting
// - a vacated slot must not keep claiming a reference it has handed over -
// whose load-bearing shape has not been found. The null measurement is recorded
// in tests/integration/test_gc_vec_pop_transfer.kova.
func (e *Emitter) tagVecBuffer(dataPtr string, elemTy *sema.Type, elemSize int64) {
	if !isHandleType(elemTy) || dataPtr == "" || elemSize <= 0 {
		return
	}
	off := int64(handleWord(elemTy)) * 8
	if off == 0 {
		e.emitf("call void @kova_gc_set_children(i8* %s, i64 %d)", dataPtr, elemSize)
		return
	}
	e.emitf("call void @kova_gc_set_children_at(i8* %s, i64 %d, i64 %d)", dataPtr, elemSize, off)
}

// ---- Temporaries built while lowering a call's arguments ----

// exprTemp is one owned handle built while lowering an argument expression.
//
// It is owned by nothing else: no local slot holds it, no field, element or
// return value takes it over, and a callee borrows its parameters instead of
// owning them - ownHandleSlot is called for `let` bindings and assignments, not
// for parameter slots, so nothing in the callee releases them. The caller
// therefore drops the reference the moment the call returns, which is what
// releaseTempsSince does.
type exprTemp struct {
	val string
	ty  *sema.Type
}

// tempMark records where the current argument's temporaries start. A call site
// takes the mark before it lowers its first argument and passes it to
// releaseTempsSince once the call has been emitted, so nested calls release
// their own temporaries innermost first.
func (e *Emitter) tempMark() int {
	if e.cur == nil {
		return 0
	}
	return len(e.cur.exprTemps)
}

// noteCallTemp records that lowering argument `a` produced `val`, when that
// value is an owned handle the argument expression built (rule 1: a call
// result, a method result, a concatenation, a comprehension, a closure). A
// *copy* of an existing handle is not recorded: the copy borrows the owner's
// reference for the duration of the call and the owner still releases it.
func (e *Emitter) noteCallTemp(a sema.Expr, val string) {
	if e.cur == nil || a == nil || val == "" {
		return
	}
	ty := a.Type()
	if !isHandleType(ty) || !isFreshHandleRef(a) {
		return
	}
	e.cur.exprTemps = append(e.cur.exprTemps, exprTemp{val: val, ty: ty})
}

// releaseTempsSince releases the argument temporaries recorded since `mark`,
// newest first, and forgets them.
//
// It emits nothing once the current block is terminated: the release would be
// unreachable IR and the leak it leaves is bounded by the frame that is
// returning - the same trade releaseSlots makes.
func (e *Emitter) releaseTempsSince(mark int) {
	if e.cur == nil {
		return
	}
	if mark < 0 {
		mark = 0
	}
	if mark > len(e.cur.exprTemps) {
		mark = len(e.cur.exprTemps)
	}
	temps := e.cur.exprTemps[mark:]
	e.cur.exprTemps = e.cur.exprTemps[:mark]
	if e.cur.curBB == nil || e.cur.curBB.terminated {
		return
	}
	for i := len(temps) - 1; i >= 0; i-- {
		e.emitRelease(temps[i].val, temps[i].ty)
	}
}

// rememberHandleVal records the value `ex` lowered to, when that value is a
// handle. It is called from lowerExpr for every expression, and read back by
// noteArgTemp, which is how a call site that has already lowered its operands
// somewhere else (a builtin's switch, a method's dispatch) still knows which
// register its temporary lives in.
func (e *Emitter) rememberHandleVal(ex sema.Expr, val string) {
	if e.cur == nil || ex == nil || val == "" || !isHandleType(ex.Type()) {
		return
	}
	if e.cur.lastVals == nil {
		e.cur.lastVals = make(map[sema.Expr]string)
	}
	e.cur.lastVals[ex] = val
}

// noteArgTemp records the argument `a` as an owned temporary when the value it
// just lowered to is one: `isFreshHandleRef` says the expression built the
// handle rather than copying one, which is the whole distinction - a copied
// handle still has its owner, and releasing it here would be one too many.
//
// It looks the value up instead of taking it as a parameter because the call
// sites that need it (the builtin switch, the method dispatch) lower their
// arguments deep inside a branch and have no register to hand over.
func (e *Emitter) noteArgTemp(a sema.Expr) {
	if e.cur == nil || a == nil || !isHandleType(a.Type()) || !isFreshHandleRef(a) {
		return
	}
	val, ok := e.cur.lastVals[a]
	if !ok || val == "" {
		return
	}
	e.cur.exprTemps = append(e.cur.exprTemps, exprTemp{val: val, ty: a.Type()})
}

// returnsBorrowedView reports whether a call returning `t` may hand back a
// pointer *into* one of its arguments rather than a value of its own: a `&str`
// view (`fn head2(s: String) -> &str { return s[0..2] }`, and the `trim`
// builtins, which return a `buildString` over the input buffer), a slice, or a
// raw pointer.
//
// Such a call is the one case where the caller must NOT drop an argument
// temporary: the returned view has no owner of its own, so releasing the buffer
// it points into would leave the result dangling. The leak that follows is the
// documented limit (spec/07-memory.md 7.1): a view into a temporary lives as
// long as the temporary, and nothing names the temporary.
func returnsBorrowedView(t *sema.Type) bool {
	if t == nil {
		return false
	}
	switch t.Kind {
	case sema.TypeStrRef, sema.TypeSlice, sema.TypePtr:
		return true
	}
	return false
}

// forgetTempsSince drops the temporary records recorded since `mark` without
// releasing anything, so an object stays alive for a view to point into.
func (e *Emitter) forgetTempsSince(mark int) {
	if e.cur == nil {
		return
	}
	if mark < 0 {
		mark = 0
	}
	if mark > len(e.cur.exprTemps) {
		mark = len(e.cur.exprTemps)
	}
	e.cur.exprTemps = e.cur.exprTemps[:mark]
}

// releaseCallTemps ends a call's temporary scope: it releases the temporaries
// recorded since `mark`, unless the call returns a borrowed view, in which case
// it only forgets them.
func (e *Emitter) releaseCallTemps(mark int, ret *sema.Type) {
	if returnsBorrowedView(ret) {
		e.forgetTempsSince(mark)
		return
	}
	e.releaseTempsSince(mark)
}

// ---- Tracking a `let` with no initializer ----

// rcMarkUninitialised records that `slot` has never held a value, so an
// assignment to it must not release the garbage the alloca contains. It also
// records the scope depth of the declaring `let`, so the release that the first
// assignment registers belongs to that scope and not to whichever inner block
// performed the assignment.
func (e *Emitter) rcMarkUninitialised(slot string) {
	if e.cur == nil || slot == "" {
		return
	}
	if e.cur.rcUninit == nil {
		e.cur.rcUninit = make(map[string]bool)
	}
	e.cur.rcUninit[slot] = true
	if e.cur.rcDecl == nil {
		e.cur.rcDecl = make(map[string]int)
	}
	if n := len(e.cur.rcScopes); n > 0 {
		e.cur.rcDecl[slot] = n
	}
}

// rcTakeUninitialised reports whether `slot` was still uninitialised, and
// clears the mark: the first assignment initialises it.
func (e *Emitter) rcTakeUninitialised(slot string) bool {
	if e.cur == nil || e.cur.rcUninit == nil {
		return false
	}
	if !e.cur.rcUninit[slot] {
		return false
	}
	delete(e.cur.rcUninit, slot)
	return true
}

// ---- Scope tracking: where a local's reference is released ----

// rcSlot is one owned local: the alloca that holds a handle.
type rcSlot struct {
	slot string
	ty   *sema.Type
}

// rcScope is the set of owned locals introduced by one lexical block.
type rcScope struct {
	slots []rcSlot
}

// pushRCScope starts a lexical scope. lowerBlock calls it on entry and
// popRCScope on exit, so a `let` inside a loop body releases its value once per
// iteration instead of at the end of the function.
func (e *Emitter) pushRCScope() {
	if e.cur == nil {
		return
	}
	e.cur.rcScopes = append(e.cur.rcScopes, &rcScope{})
}

// ownHandleSlot records that `slot` holds an owned reference to a handle of
// type ty, to be released when its scope ends.
//
// Registration is idempotent per slot. It has to be: an assignment inside a
// nested block would otherwise register the slot a second time in *that*
// block's scope, and the block's exit would release a value the variable still
// holds. That is exactly how a conditionally reassigned `let mut v: Vec<..>`
// lost its elements - `if c { v = one() }` released the freshly stored Vec at
// the end of the `then` block and left `v` dangling.
//
// A slot declared without an initializer (`let v: String`) is registered by its
// first assignment; the depth recorded at the `let` puts that release in the
// declaring scope, not the assigning one.
func (e *Emitter) ownHandleSlot(slot string, ty *sema.Type) {
	if e.cur == nil || !isHandleType(ty) || slot == "" {
		return
	}
	// Locals of an async function live in the GC-allocated state struct and
	// outlive the poll call that created them; an async closure's captures
	// likewise live in an environment. Releasing those here would free storage
	// the state machine still reads, so they are left to the environment's
	// lifetime instead (recorded as a limit in spec/07-memory.md).
	if e.cur.isAsync {
		return
	}
	if e.cur.rcOwned[slot] {
		return
	}
	n := len(e.cur.rcScopes)
	if n == 0 {
		return
	}
	idx := n - 1
	if depth, ok := e.cur.rcDecl[slot]; ok && depth >= 1 && depth <= n {
		idx = depth - 1
	}
	if e.cur.rcOwned == nil {
		e.cur.rcOwned = make(map[string]bool)
	}
	e.cur.rcOwned[slot] = true
	e.cur.rcScopes[idx].slots = append(e.cur.rcScopes[idx].slots, rcSlot{slot: slot, ty: ty})
}

// releaseRCScope releases the owned locals of the innermost scope, newest
// first, and pops it. It emits nothing once the current block is terminated:
// the value is already dead on that path and the release would be unreachable
// IR (the leak it leaves is bounded by the frame that is returning).
func (e *Emitter) releaseRCScope() {
	if e.cur == nil || len(e.cur.rcScopes) == 0 {
		return
	}
	n := len(e.cur.rcScopes)
	sc := e.cur.rcScopes[n-1]
	e.cur.rcScopes = e.cur.rcScopes[:n-1]
	e.releaseSlots(sc)
}

// releaseAllRCScopes releases every scope still open in the current function,
// innermost first. `return` uses it so a frame's locals die with the frame.
func (e *Emitter) releaseAllRCScopes() {
	if e.cur == nil {
		return
	}
	for len(e.cur.rcScopes) > 0 {
		n := len(e.cur.rcScopes)
		sc := e.cur.rcScopes[n-1]
		e.cur.rcScopes = e.cur.rcScopes[:n-1]
		e.releaseSlots(sc)
	}
}

// releaseSlots emits the releases for one scope, last declared first.
func (e *Emitter) releaseSlots(sc *rcScope) {
	if sc == nil || e.cur.curBB == nil || e.cur.curBB.terminated {
		return
	}
	for i := len(sc.slots) - 1; i >= 0; i-- {
		s := sc.slots[i]
		lt := e.llvmType(s.ty)
		reg := e.fresh("rc.load")
		e.emitf("%s = load %s, %s* %s", reg, lt, lt, s.slot)
		e.emitRelease(reg, s.ty)
	}
}
