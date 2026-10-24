package llvm

import (
	"regexp"
	"strings"
	"testing"
)

// This file covers the lowering of a match arm's `if` guard. A guard is a
// run-time test that makes the arm refutable:
//
//   * it must be evaluated after the pattern's variables are bound, because it
//     may read them (`Some(x) if x > 5 => ..`),
//   * when it holds, the arm body runs,
//   * when it does not, the body is skipped and the *following* arm is tried.
//
// Both the statement lowering (lowerMatchStmt) and the expression lowering
// (lowerMatchExpr) need the guard: they are separate code paths and the
// statement one is used whenever a `match` is followed by more statements in
// its block. Before the fix neither path evaluated the guard, so a guarded arm
// was taken unconditionally as soon as its pattern matched.

// splitBlocks maps each LLVM block label to the ordered instruction lines of
// its block. Block labels are the only unindented lines that end in a colon.
func splitBlocks(ir string) map[string][]string {
	blocks := map[string][]string{}
	cur := ""
	for _, ln := range strings.Split(ir, "\n") {
		if ln == "" {
			continue
		}
		if !strings.HasPrefix(ln, " ") && strings.HasSuffix(ln, ":") {
			cur = strings.TrimSuffix(ln, ":")
			blocks[cur] = nil
			continue
		}
		if cur != "" {
			blocks[cur] = append(blocks[cur], strings.TrimSpace(ln))
		}
	}
	return blocks
}

// guardBranchRE matches the conditional branch emitArmGuard finishes an arm's
// binding block with: `br i1 %cond, label %<arm>_guard, label %<next>`.
var guardBranchRE = regexp.MustCompile(`^br i1 (%\S+), label %(\S+), label %(\S+)$`)

// guardBranches returns, keyed by the block that contains it, the guard branch
// emitted for each guarded arm: the taken target (the arm's body block, named
// `<arm>_guard`) and the not-taken target (the arm's fall-through).
func guardBranches(ir string) map[string][2]string {
	out := map[string][2]string{}
	for label, insns := range splitBlocks(ir) {
		for _, ln := range insns {
			m := guardBranchRE.FindStringSubmatch(ln)
			if m == nil {
				continue
			}
			taken := strings.TrimPrefix(m[2], "%")
			if !strings.HasSuffix(taken, "_guard") {
				continue
			}
			out[label] = [2]string{taken, strings.TrimPrefix(m[3], "%")}
		}
	}
	return out
}

// labelsWithSuffix returns the labels in blocks that end with suffix.
func labelsWithSuffix(blocks map[string][]string, suffix string) []string {
	var out []string
	for label := range blocks {
		if strings.HasSuffix(label, suffix) {
			out = append(out, label)
		}
	}
	return out
}

// blockContaining returns the label of the block holding the first instruction
// line that contains needle, and the line itself.
func blockContaining(blocks map[string][]string, needle string) (string, string) {
	for label, insns := range blocks {
		for _, ln := range insns {
			if strings.Contains(ln, needle) {
				return label, ln
			}
		}
	}
	return "", ""
}

// TestMatchGuardExprIsEvaluated covers the expression form: the guarded arm's
// guard is tested in the arm's binding block, and a false guard falls through
// to the arm that follows instead of executing the guarded body.
//
// Before the fix the guard was never lowered: `match n { 0 if n > 100 => 1,
// _ => 2 }` returned 1 for n = 0, so the phi entry for the guarded arm was the
// body constant while the guard block did not exist at all.
func TestMatchGuardExprIsEvaluated(t *testing.T) {
	ir, _ := compileToIR(t, `
fn f(n: i32) -> i32 {
    return match n {
        0 if n > 100 => 1,
        _ => 2,
    }
}
fn main() {
    println(f(0))
}
`)
	blocks := splitBlocks(ir)
	guards := guardBranches(ir)
	if len(guards) != 1 {
		t.Fatalf("expected exactly 1 guard branch (the guarded arm), got %d: %v", len(guards), guards)
	}
	var armBlock string
	var branch [2]string
	for label, b := range guards {
		armBlock, branch = label, b
	}
	bodyLabel, nextLabel := branch[0], branch[1]

	// The arm being guarded is the one whose label the body label extends.
	if armBlock+"_guard" != bodyLabel {
		t.Errorf("guard body block %q is not derived from the arm block %q", bodyLabel, armBlock)
	}
	// The guard test itself lives in the arm's binding block, after the
	// pattern test that entered it.
	guardLine := ""
	for _, ln := range blocks[armBlock] {
		if strings.Contains(ln, "icmp sgt") {
			guardLine = ln
		}
	}
	if guardLine == "" {
		t.Fatalf("arm block %q contains no guard comparison: %v", armBlock, blocks[armBlock])
	}
	if _, ok := blocks[bodyLabel]; !ok {
		t.Fatalf("guard body block %q was never defined", bodyLabel)
	}
	// A false guard must continue with the *following* arm, not skip to the
	// end of the match: the fall-through block must branch to another arm.
	if _, ok := blocks[nextLabel]; !ok {
		t.Fatalf("guard fall-through block %q was never defined", nextLabel)
	}
	nextIsArm := false
	for _, ln := range blocks[nextLabel] {
		if m := regexp.MustCompile(`^br label %(\S+)$`).FindStringSubmatch(ln); m != nil {
			if strings.HasPrefix(strings.TrimPrefix(m[1], "%"), "mexpr_arm") {
				nextIsArm = true
			}
		}
	}
	if !nextIsArm {
		t.Errorf("false guard fell through to %q, which does not continue with the next arm: %v",
			nextLabel, blocks[nextLabel])
	}
	// The guarded arm's value must reach the phi from the guard block, proving
	// the body runs only on the taken edge.
	if _, phi := blockContaining(blocks, "phi i32"); !strings.Contains(phi, "%"+bodyLabel) {
		t.Errorf("expected the phi to take the guarded arm's value from %q, got %q", bodyLabel, phi)
	}
}

// TestMatchGuardStmtIsEvaluated is the statement-form counterpart and the
// regression test for the statement lowering: the guarded arm's test must be
// emitted there too. It is a distinct code path, and the two disagreed before
// the fix: the statement form ran the guarded body for every value whose
// *pattern* matched, ignoring the guard completely.
func TestMatchGuardStmtIsEvaluated(t *testing.T) {
	ir, _ := compileToIR(t, `
fn f(n: i32) -> i32 {
    let mut picked = 0
    match n {
        0 if n > 100 => { picked = 1 },
        _ => { picked = 2 },
    }
    return picked
}
fn main() {
    println(f(0))
}
`)
	blocks := splitBlocks(ir)
	if len(labelsWithSuffix(blocks, "_guard")) == 0 {
		t.Fatalf("statement-form match emitted no guard block; blocks: %v", labelsWithSuffix(blocks, ""))
	}
	guards := guardBranches(ir)
	if len(guards) != 1 {
		t.Fatalf("expected exactly 1 guard branch in the statement form, got %d: %v", len(guards), guards)
	}
	var armBlock string
	var branch [2]string
	for label, b := range guards {
		armBlock, branch = label, b
	}
	// The statement lowering names its blocks match_arm*/match_next*, so the
	// guard must be attached to those rather than to the expression lowering's
	// mexpr_* blocks.
	if !strings.HasPrefix(armBlock, "match_arm") {
		t.Errorf("expected the guard to be on a statement-form arm block (match_arm*), got %q", armBlock)
	}
	if !strings.HasPrefix(branch[1], "match_next") {
		t.Errorf("expected a false guard to fall through to the next statement-form arm (match_next*), got %q", branch[1])
	}
	if !strings.Contains(strings.Join(blocks[armBlock], "\n"), "icmp sgt") {
		t.Errorf("statement-form arm block %q contains no guard comparison: %v", armBlock, blocks[armBlock])
	}
}

// TestMatchGuardRunsAfterPatternBindings checks the ordering requirement: the
// guard is evaluated *after* bindPatternVars, so `Some(x) if x > 5` compares
// the value the pattern bound. The guard's operand is loaded back from the
// pattern's slot, which must have been stored first.
func TestMatchGuardRunsAfterPatternBindings(t *testing.T) {
	ir, _ := compileToIR(t, `
fn g(o: Option<i32>) -> i32 {
    return match o {
        Some(x) if x > 5 => x * 10,
        Some(x) => x,
        None => -1,
    }
}
fn main() {
    println(g(None))
}
`)
	blocks := splitBlocks(ir)
	guards := guardBranches(ir)
	if len(guards) != 1 {
		t.Fatalf("expected exactly 1 guard branch, got %d: %v", len(guards), guards)
	}
	var armBlock string
	for label := range guards {
		armBlock = label
	}
	insns := blocks[armBlock]
	bindIdx, cmpIdx := -1, -1
	for i, ln := range insns {
		if strings.HasPrefix(ln, "store i32 ") && strings.Contains(ln, "i32* %pv.") {
			bindIdx = i
		}
		if strings.Contains(ln, "icmp sgt") {
			cmpIdx = i
		}
	}
	if bindIdx < 0 {
		t.Fatalf("expected the arm block to bind the Option payload into a %%pv. slot: %v", insns)
	}
	if cmpIdx < 0 {
		t.Fatalf("expected the arm block to contain the guard comparison: %v", insns)
	}
	if cmpIdx < bindIdx {
		t.Errorf("guard comparison at instruction %d precedes the pattern binding at %d: the guard reads an unbound value: %v",
			cmpIdx, bindIdx, insns)
	}
	if !strings.Contains(insns[cmpIdx], "%pv.") && !strings.Contains(insns[cmpIdx-1], "%pv.") {
		t.Errorf("guard does not read the value bound by the pattern: %v", insns[bindIdx:cmpIdx+1])
	}
}

// TestMatchGuardAbsentIsUnchanged is the control: an arm without a guard must
// keep the old shape, with no `_guard` block and no extra conditional branch
// beyond the pattern tests. A guard must not be invented where none exists.
func TestMatchGuardAbsentIsUnchanged(t *testing.T) {
	cases := map[string]string{
		"expression form": `
fn f(n: i32) -> i32 {
    return match n {
        0 => 1,
        _ => 2,
    }
}
fn main() {
    println(f(0))
}
`,
		"statement form": `
fn f(n: i32) -> i32 {
    let mut picked = 0
    match n {
        0 => { picked = 1 },
        _ => { picked = 2 },
    }
    return picked
}
fn main() {
    println(f(0))
}
`,
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			ir, _ := compileToIR(t, src)
			blocks := splitBlocks(ir)
			if got := labelsWithSuffix(blocks, "_guard"); len(got) != 0 {
				t.Errorf("unguarded arms produced guard blocks: %v", got)
			}
			if got := guardBranches(ir); len(got) != 0 {
				t.Errorf("unguarded arms produced guard branches: %v", got)
			}
		})
	}
}
