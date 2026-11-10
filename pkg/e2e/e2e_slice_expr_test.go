package e2e

import (
	"strings"
	"testing"
)

// Slice expressions `xs[lo..hi]` build a borrowed view, never a copy.
//
// The lowering is the part a reader cannot check by running a program: a view
// with the right length but the wrong base still prints *a* slice, and an
// unchecked view prints the right answer until the bound is out of range. The
// tests below pin the two halves of that contract in the emitted IR:
//
//   - the view is built as `{ i8*, i64 }` out of a `getelementptr` into the
//     receiver's own storage and a `sub` of the resolved bounds - no allocation
//     and no element-by-element copy, so the slice really is a view;
//   - the bounds are checked before the view exists, and a string slice also
//     checks that each cut lands on a UTF-8 boundary.
//
// The executable half of the same contract is
// tests/integration/test_slice_python_style.kova (every form on every receiver
// kind, read back through `len` and indexing) plus
// test_slice_runtime_out_of_range.kova and test_slice_runtime_utf8.kova, which
// prove the checks actually fire.

// TestSliceExprIsAViewNotACopy pins that an array slice is built by pointer
// arithmetic over the array's own storage.
func TestSliceExprIsAViewNotACopy(t *testing.T) {
	r := CompileOK(t, `fn take(s: &[i32]) -> i32 {
    return len(s)
}

fn main() -> i32 {
    let xs = [10, 20, 30, 40]
    let middle = xs[1..3]
    println(len(middle))
    return take(middle)
}`, true)
	ir := r.LLVMIR
	if !r.HasIR {
		t.Fatal("expected LLVM IR, got none")
	}

	// A view: a pointer into the array's storage, and a length computed as
	// `end - lo` rather than copied.
	if !strings.Contains(ir, "= getelementptr inbounds i32, i32* ") {
		t.Errorf("the slice does not take a pointer into the receiver's storage:\n%s", ir)
	}
	if !strings.Contains(ir, "= sub i64 ") {
		t.Errorf("the slice length is not computed as `end - lo`:\n%s", ir)
	}
	// The fat pointer: data word, then length word.
	if !strings.Contains(ir, "insertvalue { i8*, i64 } undef, i8* ") ||
		!strings.Contains(ir, "insertvalue { i8*, i64 } ") {
		t.Errorf("the slice is not built as a `{ i8*, i64 }` fat pointer:\n%s", ir)
	}
	// No allocation on the slicing path: a view never copies. The scan has to
	// look at the program's own functions rather than the whole module, because
	// the module now carries the runtime - whose allocator *does* call malloc -
	// and the slicing path is what must be free of it.
	body := irFunc(ir, "__kova_main") + "\n" + irFunc(ir, "take")
	if body == "\n" {
		t.Fatalf("no program functions in the IR:\n%s", ir)
	}
	for _, forbidden := range []string{"call i8* @malloc(", "call i8* @calloc(", "call i8* @realloc(", "call i8* @kova_gc_alloc("} {
		if strings.Contains(body, forbidden) {
			t.Errorf("slicing must not allocate, but the program's IR calls %s:\n%s", forbidden, body)
		}
	}
}

// TestSliceExprEmitsBoundsCheck pins that the view is preceded by a check that
// fails loudly instead of reading outside the allocation.
func TestSliceExprEmitsBoundsCheck(t *testing.T) {
	r := CompileOK(t, `fn main() -> i32 {
    let xs = [10, 20, 30, 40]
    let lo = 1
    let hi = 3
    let middle = xs[lo..hi]
    return len(middle)
}`, true)
	ir := r.LLVMIR

	// The three ways a slice can leave its sequence: a negative start, an end
	// past the length, and a start after the end.
	for _, want := range []string{
		"icmp slt i64 ",          // lo < 0
		"icmp sgt i64 ",          // end > total, and lo > end
		"slic_fail",              // the failure block
		"call void @kova_panic(", // loud, not silent
	} {
		if !strings.Contains(ir, want) {
			t.Errorf("the bounds check is missing %q:\n%s", want, ir)
		}
	}
	// The check runs before the view is built, so a rejected slice never
	// produces a pointer.
	fail := strings.Index(ir, "slic_fail")
	firstInsert := strings.Index(ir, "insertvalue { i8*, i64 } undef")
	if fail < 0 || firstInsert < 0 || fail > firstInsert {
		t.Errorf("the bounds check does not precede the view (fail at %d, first insertvalue at %d)", fail, firstInsert)
	}
}

// TestStringSliceEmitsUTF8Checks pins that both cuts of a string slice are
// tested for a continuation byte, so a slice can never yield invalid UTF-8.
func TestStringSliceEmitsUTF8Checks(t *testing.T) {
	r := CompileOK(t, `fn main() -> i32 {
    let text = "hello"
    let word = text[1..3]
    return len(word)
}`, true)
	// Only the program's own main is inspected: the Kova runtime
	// (std/runtime/*.kova) is compiled into the same module and its UTF-8
	// decoder has masks of its own, so a whole-module count would measure the
	// runtime instead of this lowering.
	ir := mainBody(r.LLVMIR)
	if ir == "" {
		t.Fatalf("no `define i32 @__kova_main()` in the emitted IR")
	}

	// Two cuts, so two boundary checks: the load, the 0xC0 mask and the
	// comparison against 0x80 (both written as signed i8 literals by the
	// printer), plus the failure block.
	if got := strings.Count(ir, "and i8 "); got != 2 {
		t.Errorf("expected one UTF-8 check per cut (2), got %d:\n%s", got, ir)
	}
	if !strings.Contains(ir, "icmp eq i8 ") {
		t.Errorf("the UTF-8 continuation-byte test is missing:\n%s", ir)
	}
	if !strings.Contains(ir, "utf8_fail") {
		t.Errorf("the UTF-8 failure block is missing:\n%s", ir)
	}
	// An array slice must not pay for the string check.
	arr := CompileOK(t, `fn main() -> i32 {
    let xs = [1, 2, 3]
    return len(xs[0..2])
}`, true)
	if strings.Contains(arr.LLVMIR, "utf8_fail") {
		t.Errorf("an array slice must not emit a UTF-8 check:\n%s", arr.LLVMIR)
	}
}

// TestSliceOfSliceNarrowsTheView pins that slicing a slice extracts its two
// words and re-points them, rather than re-slicing the original receiver.
func TestSliceOfSliceNarrowsTheView(t *testing.T) {
	r := CompileOK(t, `fn main() -> i32 {
    let xs = [10, 20, 30, 40]
    let all = xs[..]
    let middle = all[1..]
    return len(middle)
}`, true)
	ir := r.LLVMIR
	if strings.Count(ir, "extractvalue { i8*, i64 } ") < 2 {
		t.Errorf("a slice of a slice does not read both words of the receiver:\n%s", ir)
	}
}

// TestSliceStepIsRejected pins the deviation recorded in PRD p2-04 section 2:
// a slice is contiguous, so a step other than 1 is a diagnostic, not a stride.
// Only a `for` loop's range domain takes a step.
func TestSliceStepIsRejected(t *testing.T) {
	r := CompileFail(t, `fn main() -> i32 {
    let xs = [10, 20, 30, 40]
    let every = xs[0..4..2]
    return len(every)
}`)
	if !HasErrorContaining(r.Bag, "a slice is contiguous") {
		t.Errorf("expected the step diagnostic, got: %v", r.Bag.All())
	}
}

// TestForRangeStepIsGuardedAndHoisted pins the two properties of a stepped range
// domain that a passing program cannot show: the step is read once, before the
// loop, and a computed step that is not positive fails loudly instead of
// spinning forever. A step of zero never advances the induction variable and a
// negative step walks away from the bound, so both would loop until something
// else stopped them.
func TestForRangeStepIsGuardedAndHoisted(t *testing.T) {
	r := CompileOK(t, `fn main() -> i32 {
    let step = 2
    let n = 0
    for i in 0..10..step {
        n = n + i
    }
    return n
}`, true)
	ir := r.LLVMIR

	// The guard: a signedness-matched comparison against zero and a failure
	// block that panics.
	if !strings.Contains(ir, "icmp sle i") {
		t.Errorf("the step is not compared against zero:\n%s", ir)
	}
	if !strings.Contains(ir, "for_step_fail") {
		t.Errorf("the step's failure block is missing:\n%s", ir)
	}

	// Hoisted: the increment block does not call anything, so the step's
	// expression (here a load, in general any expression) is not re-evaluated
	// once per iteration.
	inc := strings.Index(ir, "for_inc")
	if inc < 0 {
		t.Fatalf("the loop's increment block is missing:\n%s", ir)
	}
	incBlock := ir[inc:]
	if end := strings.Index(incBlock, "for_end"); end > 0 {
		incBlock = incBlock[:end]
	}
	if strings.Contains(incBlock, "call i32 @") {
		t.Errorf("the increment block calls a function: the step is re-evaluated per iteration:\n%s", incBlock)
	}

	// A plain `lo..hi` loop pays for none of it.
	plain := CompileOK(t, `fn main() -> i32 {
    let n = 0
    for i in 0..10 {
        n = n + i
    }
    return n
}`, true)
	if strings.Contains(plain.LLVMIR, "for_step_fail") {
		t.Errorf("a loop with the implicit step 1 must not emit a step guard:\n%s", plain.LLVMIR)
	}
}
