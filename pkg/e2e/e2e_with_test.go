package e2e

import (
	"regexp"
	"strings"
	"testing"
)

// IR-level tests for `with` (PRD p3-09).
//
// Three of the PRD's claims are about the emitted code and cannot be settled by
// a type-checking test or by running a program:
//
//   - section 17: "`with` should lower to direct cleanup calls with no heap
//     allocation" and "avoid dynamic dispatch when the resource type is static";
//   - section 10: "Codegen: emit cleanup before each return/failure branch and
//     once at normal exit" - i.e. cleanup is on *every* exit edge;
//   - section 8: nested resources release in reverse order, which for a single
//     block means the synthesized closes are written backwards.
//
// The failure these pin is not hypothetical. `with` is a desugaring onto
// p3-08's try/finally (see pkg/sema/checker_with.go), so an implementation that
// allocated a guard object, or that resolved `close` through the vtable instead
// of directly, or that skipped the cleanup on the `?` edge, would type check and
// run correctly on the happy path while breaking the promise that makes the form
// free.
//
// Note on exit edges: `with` lowers to a `try { body } finally { close() }`, and
// p3-08's `finally` is a branch-based cleanup. Each edge that leaves the block
// carries its own close, and the joins are unreachable when the body returns on
// every path - so "cleanup runs exactly once" (section 16) is a run-time claim,
// counted at run time by tests/integration/test_with_*.kova rather than by
// counting call sites here. What is asserted here is the weaker, static promise:
// that every exit edge *has* a close, that there is one per binding, and that
// they are emitted in reverse acquisition order.

// withIRProgram acquires two resources of *different* types, which is what makes
// the two emitted closes distinguishable: each impl mangles its own symbol, so
// the IR shows which release was written first. A single type would leave the
// order unreadable from the call names alone.
const withIRProgram = `
trait ContextManager {
    fn close(self);
}

struct FileRes {
    tag: i32
}

struct LockRes {
    tag: i32
}

impl ContextManager for FileRes {
    fn close(self) {
        println(f"close file {self.tag}")
    }
}

impl ContextManager for LockRes {
    fn close(self) {
        println(f"close lock {self.tag}")
    }
}

fn main() {
    with f = FileRes { tag: 1 }, l = LockRes { tag: 2 } {
        println(f.tag + l.tag)
    }
}
`

// withErrorEdgeProgram has a `?` and an early `return` inside the body, so the
// block has two exit edges that both leave the function, plus the resource is
// actually read (which keeps W-WITH-UNUSED out of a test about IR).
const withErrorEdgeProgram = `
trait ContextManager {
    fn close(self);
}

struct FileRes {
    tag: i32
}

struct E {
    code: i32
}

impl ContextManager for FileRes {
    fn close(self) {
        println(f"close {self.tag}")
    }
}

fn risky(b: bool) -> Result<i32, E> {
    if b { return Err(E { code: 7 }) }
    return Ok(1)
}

fn work(b: bool) -> Result<i32, E> {
    with r = FileRes { tag: 9 } {
        println(r.tag)
        let v: i32 = risky(b)?
        return Ok(v)
    }
    return Ok(0)
}

fn main() {
    let x = work(true)
    match x {
        Ok(v) => println(v),
        Err(e) => println(f"err {e.code}")
    }
}
`

// Symbols of the two `close` impls in withIRProgram. The trait method mangles
// with the trait name appended, and the vtable wrapper is `...$vtwrap`, so the
// trailing "(" is what keeps a name from matching its own wrapper.
const (
	fileCloseSym = "kova___FileRes_close_ContextManager"
	lockCloseSym = "kova___LockRes_close_ContextManager"
)

// irFunc returns the IR body of the function whose symbol is exactly sym, so
// that asking for `main` does not return the vtable wrapper for something else.
// It returns "" when no such definition exists.
func irFunc(ir, sym string) string {
	lines := strings.Split(ir, "\n")
	start := -1
	for i, ln := range lines {
		if strings.HasPrefix(ln, "define ") && strings.Contains(ln, "@"+sym+"(") {
			start = i
			break
		}
	}
	if start < 0 {
		return ""
	}
	for j := start + 1; j < len(lines); j++ {
		if lines[j] == "}" {
			return strings.Join(lines[start:j+1], "\n")
		}
	}
	return strings.Join(lines[start:], "\n")
}

// TestWithLoweringCallsCloseOncePerResource is PRD section 8's "close/release
// runs exactly once" at the level IR can state it: one synthesized call per
// binding inside the block, and one definition of each `close` - a desugaring
// that cloned the impl per binding would show two definitions, and one that
// forgot a binding would show a single call.
func TestWithLoweringCallsCloseOncePerResource(t *testing.T) {
	r := CompileOK(t, withIRProgram, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	main := irFunc(r.LLVMIR, "__kova_main")
	if main == "" {
		t.Fatalf("no __kova_main in the IR:\n%s", r.LLVMIR)
	}
	for _, sym := range []string{fileCloseSym, lockCloseSym} {
		if n := strings.Count(r.LLVMIR, "define void @"+sym+"("); n != 1 {
			t.Errorf("expected exactly one definition of %s, found %d", sym, n)
		}
		if n := strings.Count(main, "call void @"+sym+"("); n != 1 {
			t.Errorf("expected one `close` call for %s in main, found %d:\n%s", sym, n, main)
		}
	}
}

// TestWithLoweringHasNoUnwinding: the cleanup is a branch-based `finally`, so
// the same constructs p3-08 forbids must be absent here too.
func TestWithLoweringHasNoUnwinding(t *testing.T) {
	r := CompileOK(t, withIRProgram, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	for _, bad := range unwindConstructs {
		if strings.Contains(r.LLVMIR, bad) {
			t.Errorf("the `with` lowering must not use %q; it lowers to a branch-based try/finally", bad)
		}
	}
}

// TestWithLoweringEmitsFinallyCleanupBlock: the desugaring is visible in the IR
// as the try machinery, and the closes sit *after* the body and *before* the
// join - that is what makes them the cleanup rather than part of the body.
func TestWithLoweringEmitsFinallyCleanupBlock(t *testing.T) {
	r := CompileOK(t, withIRProgram, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	main := irFunc(r.LLVMIR, "__kova_main")
	if main == "" {
		t.Fatalf("no __kova_main in the IR:\n%s", r.LLVMIR)
	}
	if !strings.Contains(main, "try_join") {
		t.Errorf("expected the try/finally join block the `with` desugars to:\n%s", main)
	}
	bodyEnd := strings.Index(main, "call void @kova_print_int(")
	join := strings.Index(main, "br label %try_join")
	if bodyEnd < 0 || join < 0 {
		t.Fatalf("could not locate the body print and the join branch:\n%s", main)
	}
	for _, sym := range []string{fileCloseSym, lockCloseSym} {
		at := strings.Index(main, "call void @"+sym+"(")
		if at < 0 {
			t.Fatalf("no close call for %s in main:\n%s", sym, main)
		}
		if at < bodyEnd {
			t.Errorf("%s is released before the block body has run", sym)
		}
		if at > join {
			t.Errorf("%s is released after the join, i.e. outside the cleanup", sym)
		}
	}
}

// TestWithLoweringClosesOnEveryExitEdge is PRD section 10: "emit cleanup before
// each return/failure branch and once at normal exit". The body has two edges
// that leave the function - the `?` on `risky` and the early `return Ok(v)` - so
// the invariant is stated per basic block: any block that returns must have
// released first. An implementation that handled only the normal exit would
// leave the `try_err` block returning with the resource still open.
func TestWithLoweringClosesOnEveryExitEdge(t *testing.T) {
	r := CompileOK(t, withErrorEdgeProgram, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	work := irFunc(r.LLVMIR, "kova___work")
	if work == "" {
		t.Fatalf("no kova___work in the IR:\n%s", r.LLVMIR)
	}
	// The `?` tests the Result tag and branches to the error edge: this is the
	// failure branch section 10 requires to carry cleanup.
	if !strings.Contains(work, "br i1 ") {
		t.Errorf("expected the `?` to branch on the Result tag:\n%s", work)
	}
	if !strings.Contains(work, "try_join") {
		t.Errorf("expected a try/finally join block:\n%s", work)
	}

	// Split into basic blocks and require a release in every block that returns.
	var block []string
	var name string
	checked := 0
	endBlock := func() {
		if len(block) == 0 {
			return
		}
		text := strings.Join(block, "\n")
		if strings.Contains(text, "\n  ret ") || strings.HasPrefix(text, "  ret ") {
			checked++
			if !strings.Contains(text, "call void @"+fileCloseSym+"(") {
				t.Errorf("block %q returns without releasing the resource:\n%s", name, text)
			}
		}
		block, name = nil, ""
	}
	for _, ln := range strings.Split(work, "\n") {
		if ln != "" && !strings.HasPrefix(ln, " ") && strings.HasSuffix(ln, ":") {
			endBlock()
			name = ln
		}
		block = append(block, ln)
	}
	endBlock()
	if checked < 2 {
		t.Fatalf("expected at least two returning blocks (the `?` edge and the early return), found %d:\n%s", checked, work)
	}
}

// TestWithLoweringHasNoGuardAllocation is PRD section 17: "no heap allocation".
// A guard object would show up as an allocator call; the resources here are
// plain structs living in stack slots, so the only allocation-shaped symbols in
// the module must be none at all.
func TestWithLoweringHasNoGuardAllocation(t *testing.T) {
	r := CompileOK(t, withIRProgram, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	// Scope the scan to the program's own functions: the module carries the
	// runtime, and the runtime's allocator calls malloc by definition. What
	// must not allocate is the `with` lowering itself.
	body := irFunc(r.LLVMIR, "__kova_main")
	if body == "" {
		t.Fatalf("no __kova_main in the IR:\n%s", r.LLVMIR)
	}
	allocs := regexp.MustCompile(`call\s+[^@]*@(kova_alloc|malloc|calloc|realloc)\(`)
	if m := allocs.FindAllString(body, -1); len(m) > 0 {
		t.Errorf("`with` must lower to direct cleanup calls with no heap allocation, found %v", m)
	}
}

// TestWithLoweringUsesStaticDispatch is PRD section 17's "avoid dynamic dispatch
// when the resource type is static". `close` must be a direct call to the impl's
// symbol, not an indirect call through the vtable slot - an indirect call would
// read the function pointer out of `@vtable_ContextManager_*` and `call` it
// through a register.
func TestWithLoweringUsesStaticDispatch(t *testing.T) {
	r := CompileOK(t, withIRProgram, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	main := irFunc(r.LLVMIR, "__kova_main")
	if main == "" {
		t.Fatalf("no __kova_main in the IR:\n%s", r.LLVMIR)
	}
	if strings.Contains(main, "vtable_ContextManager") {
		t.Errorf("the cleanup must not read the vtable for a statically known resource:\n%s", main)
	}
	for _, sym := range []string{fileCloseSym, lockCloseSym} {
		if direct := "call void @" + sym + "("; !strings.Contains(main, direct) {
			t.Errorf("expected a direct call %q in main:\n%s", direct, main)
		}
	}
}

// TestWithReleaseOrderIsReversedInTheIR pins the *order* of the two closes.
//
// Acquisition order is `f` then `l`, so release must be `l` then `f`: the close
// for the lock has to be emitted before the close for the file. A desugaring
// that wrote the closes in acquisition order would pass every diagnostic test
// and reverse only PRD section 8's "nested `with` blocks release in reverse
// order" - which is precisely the property that keeps a lock from being dropped
// before the data it guards.
func TestWithReleaseOrderIsReversedInTheIR(t *testing.T) {
	r := CompileOK(t, withIRProgram, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	main := irFunc(r.LLVMIR, "__kova_main")
	if main == "" {
		t.Fatalf("no __kova_main in the IR:\n%s", r.LLVMIR)
	}
	fileAt := strings.Index(main, "call void @"+fileCloseSym+"(")
	lockAt := strings.Index(main, "call void @"+lockCloseSym+"(")
	if fileAt < 0 || lockAt < 0 {
		t.Fatalf("expected both closes in main (file at %d, lock at %d):\n%s", fileAt, lockAt, main)
	}
	if lockAt > fileAt {
		t.Errorf("the second-acquired resource (LockRes) must be released first, but the lock closes at %d and the file at %d:\n%s",
			lockAt, fileAt, main)
	}
}
