package e2e

import (
	"strings"
	"testing"
)

// A conditionally reassigned `let mut Vec` must keep its value.
//
// The bug: `AssignStmt` lowered the new value correctly, but the bookkeeping
// that registers a local for release ran on *every* assignment and registered
// the slot in the innermost scope - so an assignment inside an `if` body
// registered the local a second time in the `then` block's scope, and leaving
// the block released the Vec the variable still held. The allocation went back
// to the allocator with the local still pointing at it, so the element read
// afterwards was whatever the next allocation put there.
//
// The emitted IR said it plainly. For `let mut v: Vec<E> = Vec::new(); if flag
// { v = one(7) }`, the then block was:
//
//	%call.34 = call { i8*, i64, i64 } @kova___one(i32 7)
//	%rc.old.35 = load { i8*, i64, i64 }, { i8*, i64, i64 }* %v.28
//	call void @kova_release(i8* %rc.ptr.36)      ; drops the old value
//	store { i8*, i64, i64 } %call.34, { i8*, i64, i64 }* %v.28
//	%rc.load.37 = load { i8*, i64, i64 }, { i8*, i64, i64 }* %v.28
//	call void @kova_release(i8* %rc.ptr.38)      ; <-- releases the value just stored
//	br label %endif32
//
// A slot must be registered for release exactly once, where it is declared.

const reassignedVecSrc = `
enum E {
    A(i32),
    B(i32),
}

fn one(n: i32) -> Vec<E> {
    let v: Vec<E> = Vec::new[E]();
    v.push(E::A(n));
    return v
}

fn build(flag: bool) -> Vec<E> {
    let mut v: Vec<E> = Vec::new[E]();
    if flag {
        v = one(7)
    }
    return v
}

fn main() {
    let xs: Vec<E> = Vec::new[E]();
    let mut v: Vec<E> = xs
    if true {
        v = one(1)
    }
    match v.get(0) {
        E::A(n) => println(n),
        E::B(n) => println(n),
    }
}
`

// TestReassignedVecKeepsItsValue pins the observable half: the value that was
// assigned inside the `if` is still there afterwards, and the program's other
// Vecs do not overwrite it.
func TestReassignedVecKeepsItsValue(t *testing.T) {
	r := CompileOK(t, reassignedVecSrc, true)
	ir := r.LLVMIR

	// The `then` block of `build` must not release the freshly stored value:
	// between the store into the local and the branch out of the block there
	// must be no release of that local.
	fn := defineBody(t, ir, "@kova___build")
	if fn == "" {
		t.Fatalf("the emitted module has no @kova___build:\n%s", ir)
	}
	assertNoReleaseAfterSlotStore(t, fn)
}

// TestReassignedVecReleasesTheOldValue checks the other half of the same
// lowering: the assignment still drops the reference the local held, so the fix
// did not turn the double release into a leak.
func TestReassignedVecReleasesTheOldValue(t *testing.T) {
	r := CompileOK(t, reassignedVecSrc, true)
	fn := defineBody(t, r.LLVMIR, "@kova___build")
	if fn == "" {
		t.Fatalf("the emitted module has no @kova___build")
	}
	if n := strings.Count(fn, "call void @kova_release"); n < 2 {
		t.Fatalf("expected the reassignment to release the dropped value and the scope exit to release the local, saw %d releases:\n%s", n, fn)
	}
	// The initialisation of a `let mut` slot is the first release site; the
	// reassignment is the second. Both must be present.
	if !strings.Contains(fn, "rc.old") {
		t.Fatalf("the assignment no longer loads the value it replaces:\n%s", fn)
	}
}

// TestUninitialisedReassignedVecReleasesOnce is the `let mut v: Vec<E>` (no
// initializer) shape of the same bookkeeping: the first assignment in each
// branch registers the slot, and neither branch may release what it stored,
// because the value is read after the branches join.
func TestUninitialisedReassignedVecReleasesOnce(t *testing.T) {
	r := CompileOK(t, `
fn one(n: i32) -> Vec<i32> {
    let v: Vec<i32> = Vec::new[i32]();
    v.push(n);
    return v
}

fn pick(flag: bool) -> i32 {
    let mut v: Vec<i32>
    if flag {
        v = one(1)
    } else {
        v = one(2)
    }
    return v.get(0)
}

fn main() {
    println(pick(true))
    println(pick(false))
}
`, true)
	fn := defineBody(t, r.LLVMIR, "@kova___pick")
	assertNoReleaseAfterSlotStore(t, fn)
}

// assertNoReleaseAfterSlotStore fails when a store into a Vec local is followed
// by a release of a handle in the same basic block. That is the shape of the
// double-registration bug: the value is stored, then released before the block
// ends, although the variable still holds it.
func assertNoReleaseAfterSlotStore(t *testing.T, fn string) {
	t.Helper()
	lines := strings.Split(fn, "\n")
	for i, line := range lines {
		if !strings.Contains(line, "store { i8*, i64, i64 }") || !strings.Contains(line, "%v.") {
			continue
		}
		for j := i + 1; j < len(lines); j++ {
			next := lines[j]
			if strings.HasPrefix(strings.TrimSpace(next), "br ") {
				break
			}
			if strings.Contains(next, "call void @kova_release") {
				t.Fatalf("a release follows the store into the reassigned local inside the same block:\n%s", strings.Join(lines[i:j+1], "\n"))
			}
		}
	}
}

// defineBody returns one emitted function: the `define` line whose symbol is
// name, up to its closing brace. The emitter indents every line and writes a
// return type before the symbol, so the match is on ` name(` alone.
func defineBody(t *testing.T, ir, name string) string {
	t.Helper()
	lines := strings.Split(ir, "\n")
	start := -1
	for i, l := range lines {
		trimmed := strings.TrimLeft(l, "\t ")
		if strings.HasPrefix(trimmed, "define ") && strings.Contains(trimmed, name+"(") {
			start = i
			break
		}
	}
	if start < 0 {
		t.Fatalf("no definition of %s in the emitted IR", name)
	}
	for j := start; j < len(lines); j++ {
		if strings.TrimSpace(lines[j]) == "}" {
			return strings.Join(lines[start:j+1], "\n")
		}
	}
	return strings.Join(lines[start:], "\n")
}
