package e2e

import (
	"strings"
	"testing"
)

// TestProgram_GenericCompositeTypeArgumentEmittedTwice is the codegen half of
// the proof in pkg/sema/checker_generic_nested_test.go: two instantiations of one
// generic function at two instantiations of one generic struct must both reach
// the emitted module.
//
// They used to share one mangled symbol (`id$Box`), so only one `define` was
// emitted and the call to the other instantiation returned the first one's
// value. llc rejects that ("'%call.12' defined with type '{ i32 }' but expected
// '{ double }'"), so no program using a composite turbofish type argument at two
// concrete types could be compiled at all.
func TestProgram_GenericCompositeTypeArgumentEmittedTwice(t *testing.T) {
	r := CompileOK(t, `
struct Box[T] {
    v: T,
}

fn id[T](x: T) -> T {
    return x
}

fn asi32(x: i32) -> Box[i32] {
    return id[Box[i32]](Box[i32] { v: x })
}

fn asf64(x: f64) -> Box[f64] {
    return id[Box[f64]](Box[f64] { v: x })
}

fn main() {
    println(asi32(4).v)
    println(asf64(2.5).v)
}
`, true)
	if !r.HasIR {
		t.Fatalf("expected LLVM IR, got diagnostics %v", r.Bag.All())
	}
	defs := 0
	for _, line := range strings.Split(r.LLVMIR, "\n") {
		if strings.HasPrefix(line, "define") && strings.Contains(line, "@kova___id$Box") {
			defs++
		}
	}
	if defs != 2 {
		t.Fatalf("expected 2 emitted instantiations of id, got %d\n%s", defs, r.LLVMIR)
	}
	if !strings.Contains(r.LLVMIR, "@kova___id$Box_i32") || !strings.Contains(r.LLVMIR, "@kova___id$Box_f64") {
		t.Fatalf("the instantiations do not carry their type arguments in the symbol:\n%s", r.LLVMIR)
	}
}
