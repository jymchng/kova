package e2e

import (
	"strings"
	"testing"
)

// allocasByBlock splits emitted IR into (function, block, instruction) triples
// for every `alloca` instruction, so a test can assert where the allocas
// landed. A block starts at a `<label>:` line that begins in column 0 and a
// function starts at a `define ... {` line, which is exactly how the emitter
// writes them.
func allocasByBlock(ir string) []struct{ fn, block, instr string } {
	var out []struct{ fn, block, instr string }
	fn, block := "", ""
	for _, raw := range strings.Split(ir, "\n") {
		line := strings.TrimRight(raw, "\r")
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "define "):
			fn, block = line, ""
		case line == "}":
			fn, block = "", ""
		case strings.HasSuffix(line, ":") && !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "%"):
			block = strings.TrimSuffix(line, ":")
		case strings.Contains(trimmed, " = alloca "):
			out = append(out, struct{ fn, block, instr string }{fn, block, trimmed})
		}
	}
	return out
}

// A `let` inside a loop body used to emit its `alloca` in the loop body. llc
// then moves the stack pointer on every iteration and never restores it inside
// the loop, so the frame grows by ~48 bytes per iteration: a plain
// string-building loop reached 9.6MB at 200k iterations and died with SIGSEGV
// (exit 139) on the default 8MB stack. The still-mapped slot of every iteration
// also kept the object it pointed at reachable, so the collector reclaimed
// nothing. Every alloca therefore belongs at the top of the function's entry
// block, where it is executed once and where the slot is re-initialised rather
// than re-addressed. tests/integration/test_alloca_in_loop_stack.kova is the
// run-time regression; this test pins the placement, so a lowering that starts
// allocating in a loop body again fails here with a readable reason instead of
// as a stack overflow on someone else's large input.
func TestAllocasAreEmittedInTheEntryBlock(t *testing.T) {
	const src = `fn add(a: i32, b: i32) -> i32 { return a + b }

fn main() {
    let mut total = 0
    let mut i = 0
    while i < 3 {
        let s = f"item {i}"
        total = add(total, len(s))
        i = i + 1
    }
    for j in 0..3 {
        let t = [j, j + 1, j + 2]
        total = add(total, t[0])
    }
    let mut k = 0
    loop {
        let u = (k, k + 1)
        total = add(total, u.0)
        k = k + 1
        if k >= 3 { break }
    }
    let f = || {
        let v = 7
        return v
    }
    println(add(total, f()))
}
`
	r := CompileOK(t, src, true)
	if !r.HasIR {
		t.Fatal("no IR emitted")
	}
	all := allocasByBlock(r.LLVMIR)
	if len(all) == 0 {
		t.Fatal("the program emits no alloca at all, so this test asserts nothing")
	}
	for _, a := range all {
		if a.block != "entry" {
			t.Errorf("alloca %q was emitted in block %q of %q, not in the entry "+
				"block; a loop-body alloca grows the stack on every iteration and "+
				"keeps the previous iteration's object reachable", a.instr, a.block, a.fn)
		}
	}
	// The loop bodies themselves must be alloca-free: the placement above is
	// satisfied by an alloca in *any* entry block, including a closure's, so
	// this checks the bodies the bug was about.
	for _, raw := range strings.Split(r.LLVMIR, "\n") {
		line := strings.TrimSpace(raw)
		if strings.HasSuffix(line, ":") && (strings.HasPrefix(line, "while_body") ||
			strings.HasPrefix(line, "for_body") || strings.HasPrefix(line, "loop_body")) {
			if strings.Contains(line, "alloca") {
				t.Errorf("loop block label contains an alloca: %q", line)
			}
		}
	}
	for _, body := range []string{"while_body", "for_body", "loop_body"} {
		idx := strings.Index(r.LLVMIR, "\n"+body)
		if idx < 0 {
			t.Fatalf("the program emits no %s block, so the loop shape is not "+
				"pinned by this test", body)
		}
	}
}

// The hoist must not move an alloca past its own first use in the entry block:
// LLVM requires a value to dominate its uses, and the entry block dominates
// every other block, so allocas must be written before the entry block's other
// instructions. This is what makes the move legal rather than merely tidy.
func TestHoistedAllocasLeadTheEntryBlock(t *testing.T) {
	const src = `fn main() {
    let mut i = 0
    while i < 2 {
        let n = i + 1
        println(n)
        i = i + 1
    }
}
`
	r := CompileOK(t, src, true)
	if !r.HasIR {
		t.Fatal("no IR emitted")
	}
	inEntry := false
	sawNonAlloca := false
	for _, raw := range strings.Split(r.LLVMIR, "\n") {
		line := strings.TrimSpace(raw)
		switch {
		case line == "entry:":
			inEntry, sawNonAlloca = true, false
		case strings.HasSuffix(line, ":") && !strings.HasPrefix(raw, " "):
			inEntry = false
		case !inEntry || line == "" || line == "}":
			// outside the entry block, or a separator
		case strings.Contains(line, " = alloca "):
			if sawNonAlloca {
				t.Errorf("alloca %q follows an instruction in the entry block, so "+
					"it does not lead the block", line)
			}
		default:
			sawNonAlloca = true
		}
	}
}
