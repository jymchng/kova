package e2e

import (
	"strings"
	"testing"
)

// A sequence pattern over a slice or a `Vec` reads its elements through the
// sequence's data pointer, and the reads are only in range once the length test
// has held. The lowering therefore emits the comparison *first* and the element
// loads in the block it branches to.
//
// That ordering is invisible to a reader of the source and to a passing program:
// a pattern that reads before the test returns the right answer until the
// sequence is shorter than the pattern, at which point it reads past the end
// instead of falling through to the next arm. So it is pinned in the IR.
//
// The executable half of the same contract is
// tests/integration/test_match_sequence_patterns.kova (the arm is selected by a
// slice's run-time length, with a one-element view among the scrutinees) plus
// tests/acceptance/ergonomics_structural_pattern_matching.kova.

// TestSeqPatternLoadsFollowTheLengthTest pins that no element of a slice is
// loaded before the comparison that makes the load safe.
func TestSeqPatternLoadsFollowTheLengthTest(t *testing.T) {
	r := CompileOK(t, `fn first_after_zero(xs: &[i32]) -> i32 {
    return match xs {
        [0, b, ..rest] => b,
        _ => -1,
    }
}

fn main() {
    let xs = [0, 7, 9]
    println(first_after_zero(xs[..]))
}`, true)
	if !r.HasIR {
		t.Fatal("expected LLVM IR, got none")
	}
	ir := r.LLVMIR

	lenIdx := -1
	brIdx := -1
	loadIdx := -1
	for i, line := range strings.Split(ir, "\n") {
		switch {
		case lenIdx < 0 && strings.Contains(line, "= icmp sge i64") && strings.Contains(line, "seq.len"):
			lenIdx = i
		case lenIdx >= 0 && brIdx < 0 && strings.Contains(line, "br i1") && strings.Contains(line, "seq.lenok"):
			brIdx = i
		case brIdx >= 0 && loadIdx < 0 && strings.Contains(line, "seq.ev") && strings.Contains(line, "= load"):
			loadIdx = i
		}
	}
	if lenIdx < 0 {
		t.Fatalf("no run-time length test was emitted for a slice scrutinee:\n%s", ir)
	}
	if brIdx < 0 {
		t.Fatalf("the length test is not a branch, so the matches below it cannot be guarded by it:\n%s", ir)
	}
	if loadIdx < 0 {
		t.Fatalf("the element pattern's value was never loaded:\n%s", ir)
	}
	if !(lenIdx < brIdx && brIdx < loadIdx) {
		t.Fatalf("the element is loaded at line %d, before the length test (line %d) and its branch (line %d): "+
			"a shorter sequence would be read out of bounds", loadIdx, lenIdx, brIdx)
	}

	// The branch must actually guard the load: the label it jumps to on success
	// is the block the load lives in.
	lines := strings.Split(ir, "\n")
	brLine := lines[brIdx]
	start := strings.Index(brLine, "label %")
	if start < 0 {
		t.Fatalf("the length branch names no target: %q", brLine)
	}
	rest := brLine[start+len("label %"):]
	end := strings.IndexAny(rest, ", ")
	if end < 0 {
		t.Fatalf("the length branch's success target is not a label: %q", brLine)
	}
	okBlock := rest[:end]
	guarded := false
	for _, line := range lines[brIdx+1 : loadIdx+1] {
		if strings.TrimSpace(line) == okBlock+":" {
			guarded = true
		}
	}
	if !guarded {
		t.Fatalf("the element load at line %d is not in the block %q the length branch selects:\n%s",
			loadIdx, okBlock, ir)
	}
}

// TestSeqPatternOfBindingsTestsOnlyTheLength pins the other half: a pattern whose
// written elements are all bindings needs no element read to decide the arm, so
// none may appear on the test path - they would be dead work on every value and an
// out-of-range read on the one the length test rejects.
func TestSeqPatternOfBindingsTestsOnlyTheLength(t *testing.T) {
	r := CompileOK(t, `fn pair(xs: &[i32]) -> i32 {
    return match xs {
        [a, b, ..rest] => a * 10 + b,
        _ => -1,
    }
}

fn main() {
    let xs = [1, 2, 3]
    println(pair(xs[..]))
}`, true)
	if !r.HasIR {
		t.Fatal("expected LLVM IR, got none")
	}
	ir := r.LLVMIR

	body := functionBody(t, ir, "i32 @kova___pair")
	lines := strings.Split(body, "\n")
	brIdx := -1
	for i, line := range lines {
		if strings.Contains(line, "br i1") && strings.Contains(line, "seq.lenok") {
			brIdx = i
			break
		}
	}
	if brIdx < 0 {
		t.Fatalf("a rest pattern over a slice must compare the length in a branch:\n%s", body)
	}
	for i, line := range lines {
		if i >= brIdx {
			break
		}
		if strings.Contains(line, "seq.ep.") && strings.Contains(line, "getelementptr") {
			t.Fatalf("element %d is read on the test path (line %d, before the length branch at %d): "+
				"the elements are only needed by the arm body:\n%s", i, i, brIdx, body)
		}
	}
}
