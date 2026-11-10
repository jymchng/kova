package e2e

import (
	"strings"
	"testing"
)

// Reference counting, at the IR level.
//
// `pkg/codegen/llvm/emitter_rc.go` decides *where* a count moves; these tests
// pin that the decisions actually reach the module. They are the IR half of the
// behaviour the integration fixtures pin by running programs, and they exist
// because a change that silently stops emitting a retain or a release is
// invisible to every other kind of test: the program still prints the right
// answer, it just leaks (or, in the other direction, frees something another
// owner still names).
//
// The executable half:
//
//	tests/integration/test_rc_free_at_zero.kova     freed at count zero
//	tests/integration/test_rc_cycle_collected.kova  a two-object cycle
//	tests/integration/test_rc_cycle_no_leak.kova    no growth after collection
//	tests/integration/test_rc_boxed_trait_dropped.kova  a boxing coercion's box

// TestRetainReleaseEmittedForEveryHandleKind checks that every handle kind the
// language has is counted. Each of `String`, `Vec`, `Set`, `HashMap` and a
// `dyn Trait` object is copied into a second owner, which is what forces a
// retain, and dropped at the end of a scope, which is what forces a release.
func TestRetainReleaseEmittedForEveryHandleKind(t *testing.T) {
	r := CompileOK(t, `
trait Shape {
    fn area(self) -> i32;
}

struct Sq {
    s: i32,
}

impl Shape for Sq {
    fn area(self) -> i32 {
        return self.s * self.s
    }
}

fn main() {
    {
        let a = "h" + "i"
        let b = a
        println(b.len())
    }
    {
        let mut v = Vec::new[i32]()
        v.push(1)
        let w = v
        println(w.len())
    }
    {
        let mut s = Set::new[i32]()
        s.insert(1)
        let t = s
        println(t.len())
    }
    {
        let mut m = HashMap[i32, i32]::new()
        m.insert(1, 2)
        let n = m
        println(n.len())
    }
    {
        let d: dyn Shape = Sq { s: 2 }
        let e = d
        println(e.area())
    }
}
`, true)

	ir := r.LLVMIR
	for _, want := range []string{
		"call i8* @kova_retain",
		"call void @kova_release",
	} {
		if !strings.Contains(ir, want) {
			t.Fatalf("the emitted module has no `%s` call, so nothing is being "+
				"counted:\n%s", want, ir)
		}
	}
	// One retain per copied handle kind: five scopes above copy a String, a
	// Vec, a Set, a HashMap and a trait object. Asserting the number rather
	// than the presence is what catches a kind quietly dropping out of
	// `isHandleType`.
	if got := strings.Count(ir, "call i8* @kova_retain"); got < 5 {
		t.Errorf("only %d retain(s) in the module; each of the five handle kinds "+
			"is copied into a second owner and must be retained", got)
	}
}

// TestDynTraitBoxIsOwnedAndReleased pins the two halves of the boxed-aggregate
// case: the boxing coercion has to allocate a box whose count starts at one
// (`kova_gc_alloc_owned`, not `kova_gc_alloc`, whose count-0 objects are never
// freed), and the owner that dies has to release it.
//
// A trait object is a `{ vtable, data }` fat pointer, so the release reads word
// **1**. Reading word 0 would hand `kova_release` a pointer to a global vtable,
// which the runtime ignores: the box would leak while the IR still looked as if
// it were being freed -- which is exactly the bug this test was written for.
func TestDynTraitBoxIsOwnedAndReleased(t *testing.T) {
	r := CompileOK(t, `
trait Shape {
    fn area(self) -> i32;
}

struct Sq {
    s: i32,
}

impl Shape for Sq {
    fn area(self) -> i32 {
        return self.s * self.s
    }
}

fn main() {
    {
        let d: dyn Shape = Sq { s: 2 }
        println(d.area())
    }
}
`, true)

	ir := r.LLVMIR
	if !strings.Contains(ir, "call i8* @kova_gc_alloc_owned") {
		t.Errorf("the boxing coercion does not allocate an owned box, so nothing "+
			"can ever free it:\n%s", ir)
	}
	body := functionBody(t, ir, "i32 @__kova_main()")
	if !strings.Contains(body, "extractvalue { i8*, i8* }") {
		t.Fatalf("no fat-pointer extraction in main, so the box is not released:\n%s", body)
	}
	// The release has to name word 1 of the fat pointer.
	if !strings.Contains(body, ", 1\n") {
		t.Errorf("no extraction of word 1 (the data word) in main:\n%s", body)
	}
	if !strings.Contains(body, "call void @kova_release") {
		t.Errorf("the trait object's scope emits no release:\n%s", body)
	}
}

// TestEmittedIRHasNoConservativeRootScan guards the removal the pivot promised:
// no emitted module may refer to a stack or register scan, and neither may the
// runtime (pkg/harness/rc_runtime_test.go reads the C source for that).
//
// The collector that remains is the cycle collector, and the only runtime
// symbols it needs are `kova_gc_collect` and the count operations; a reappearing
// `gc_mark_slot` or a `__builtin_frame_address` in the runtime is how a
// conservative scan would come back.
func TestEmittedIRHasNoConservativeRootScan(t *testing.T) {
	r := CompileOK(t, `
fn build(n: i32) -> Vec[String] {
    let mut v = Vec::new[String]()
    let mut i = 0
    while i < n {
        v.push("s" + "x")
        i = i + 1
    }
    return v
}

fn main() {
    let v = build(4)
    println(v.len())
    println(gc_collect())
}
`, true)

	ir := r.LLVMIR
	for _, forbidden := range []string{
		"gc_mark_slot",
		"gc_scan",
		"stack_scan",
		"__builtin_frame_address",
		"@kova_gc_retain_root",
	} {
		if strings.Contains(ir, forbidden) {
			t.Errorf("the emitted module still refers to %q, i.e. a conservative "+
				"root scan survived the move to reference counting:\n%s",
				forbidden, ir)
		}
	}
	// The collector that is left is still reachable, and it is the only one. It
	// is a Kova definition now (std/runtime/gc.kova), so the module carries a
	// `define`; a `declare` would mean the collector had gone back to being
	// external code, and neither may appear twice.
	if !strings.Contains(ir, "define i64 @kova_gc_collect()") {
		t.Errorf("`gc_collect()` is not defined in the emitted module, so cycle "+
			"collection is unreachable:\n%s", ir)
	}
	if strings.Contains(ir, "declare i64 @kova_gc_collect()") {
		t.Errorf("`gc_collect()` is still declared next to its Kova definition:\n%s", ir)
	}
}
