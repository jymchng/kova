package llvm

import (
	"strings"

	"github.com/kova/kova-compiler/pkg/sema"
)

// A by-reference closure capture must survive the frame that declares it.
//
// The default capture mode stores the *address* of the captured local in the
// closure's environment (`sema.CaptureByRef`), which is what makes a mutation
// performed through the closure visible in the enclosing function:
//
//	fn main() {
//	    let mut count = 0
//	    let inc = || { count = count + 1 }
//	    inc(); inc()
//	    println(f"{count}")     // 2
//	}
//
// The environment itself is allocated with `kova_gc_alloc`, so a `move` capture
// - which stores the value - can be returned from its declaring function safely.
// A by-reference capture could not: it stored the address of a *stack* slot, and
// the collector has no way to keep a stack frame alive. A closure that outlived
// its frame therefore read whatever the next call left in that slot:
//
//	fn make() -> dyn Fn() -> i32 {
//	    let x = 5
//	    return || x             // no `move`
//	}
//	fn main() {
//	    let f = make()
//	    println(f())            // was 22514, not 5
//	}
//
// Borrow checking used to reject that program (`E-BORROW-013`: "closure
// captures `x` by reference, but it is returned from the function that owns
// `x`"). The borrow checker is gone, so the rejection went with it - and the
// program is a memory-safety hole rather than a language rule: there is nothing
// a user can see in it that says "this is wrong".
//
// So the local moves instead of the diagnostic. When the first closure that
// captures a local by reference is created, the local's storage is allocated
// from the managed heap, the stack slot is copied into it, and from that point
// on `varSlots` names the heap cell. The environment stores the cell's address,
// the collector traces it from the environment, and the value outlives the
// frame for exactly as long as the closure that captured it is reachable:
//
//	%boxraw = call i8* @kova_gc_alloc(i64 8)
//	%box    = bitcast i8* %boxraw to i32*
//	%boxv   = load i32, i32* %v4        ; the stack slot, still a GC root here
//	          store i32 %boxv, i32* %box
//
// There is no analysis to get wrong and no program to reject: every capture is
// accepted, and every capture reads live storage. Two closures capturing the
// same local share the one cell (the second capture finds `heapSlots` already
// set), so a mutation through either is seen through the other, exactly as it is
// seen by the enclosing frame.

// heapSlotForCapture returns the storage a by-reference capture should store.
//
// `slot` is what `varSlots` holds for `lv` right now. Three cases leave it
// alone, because the storage it names is already managed and outlives the frame:
//
//   - async lowering keeps every local in the GC-allocated state struct, which
//     `varSlots` spells `field:N`;
//   - a closure body's own captures point into the enclosing environment, which
//     is GC-allocated - moving one into a fresh cell would give the inner
//     closure its own copy of a variable the outer closure still shares;
//   - the local has already been moved (or was never captured by reference), so
//     there is one cell already and a second one would split the variable.
//
// Every other slot is a stack `alloca`, and is moved onto the heap here.
func (e *Emitter) heapSlotForCapture(lv *sema.LocalVar, slot string) string {
	if lv == nil || slot == "" {
		return slot
	}
	if e.cur.heapSlots == nil {
		e.cur.heapSlots = make(map[*sema.LocalVar]bool)
	}
	if e.cur.isAsync || strings.HasPrefix(slot, "field:") {
		e.cur.heapSlots[lv] = true
		return slot
	}
	if !lv.NeedsHeapSlot || e.cur.heapSlots[lv] {
		return slot
	}
	ty := e.llvmType(lv.Type)
	size, _ := llvmTypeSizeAlign(ty)
	if size <= 0 {
		// Unit and types the layout helper does not model: the stack slot is
		// all there is, and there is nothing to copy out of it.
		return slot
	}
	raw := e.fresh("boxraw")
	e.emitf("%s = call i8* @kova_gc_alloc(i64 %d)", raw, size)
	box := e.fresh("box")
	e.emitf("%s = bitcast i8* %s to %s*", box, raw, ty)
	cur := e.fresh("boxv")
	e.emitf("%s = load %s, %s* %s", cur, ty, ty, slot)
	e.emitf("store %s %s, %s* %s", ty, cur, ty, box)
	e.cur.varSlots[lv] = box
	e.cur.heapSlots[lv] = true
	return box
}
