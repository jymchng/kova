package e2e

import (
	"regexp"
	"strings"
	"testing"
)

// Comprehensions walk every iterable a `for` walks (PRD p2-10), at the IR level.
//
// A comprehension is a loop that collects, so the emitter lowers it as one: the
// accumulator a value `for` builds, the iteration that `for` uses, and the same
// push. The tests here pin that shape against the failure it replaced - a second,
// private loop inside lowerComprehension that knew only arrays and `Vec`s and used
// a length of 0 for every other iterable. That fallback compiled a `Vec` that
// stayed empty *and* stored an element value that had never been computed, so
// `[x for x in xs[1..4]]` produced `store i32 , i32* %slot` - invalid IR the
// backend rejected - instead of the three elements the checker had promised.
//
// The runtime half is tests/integration/test_comprehension_iterables.kova; the
// `for`-expression half is e2e_for_expr_test.go, and the iterable rule itself is
// the checker's (pkg/sema/checker_calls.go, ECall079).
func TestComprehensionOverSliceWalksTheView(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    let xs = [1, 2, 3, 4, 5]
    let mid = xs[1..4]
    let sq = [x * x for x in mid]
    println(len(sq))
}
`, true)
	body := functionBody(t, r.LLVMIR, "i32 @__kova_main()")
	blocks := irBlocks(body)

	// The loop's bound is the length word of the `{ i8*, i64 }` view - field 1 of
	// the slice - not a constant and not the array's static length.
	condLabel, condText := blockWithPrefix(t, blocks, "for_cond", body)
	m := regexp.MustCompile(`icmp slt i64 (%[A-Za-z0-9_.$]+), (%[A-Za-z0-9_.$]+)`).FindStringSubmatch(condText)
	if m == nil {
		t.Fatalf("the loop condition in %s is not an index comparison against a length:\n%s", condLabel, condText)
	}
	bound := m[2]
	fromView := regexp.MustCompile(regexp.QuoteMeta(bound) + ` = extractvalue \{ i8\*, i64 \} %[A-Za-z0-9_.$]+, 1`)
	if !fromView.MatchString(body) {
		t.Fatalf("the loop bound %s is not field 1 of the slice's { i8*, i64 } view, so the comprehension is not walking the view:\n%s", bound, body)
	}

	// The element is read through the view's data pointer - field 0 of the same
	// value - GEP'd by the loop index.
	bodyLabel, bodyText := blockWithPrefix(t, blocks, "for_body", body)
	if !regexp.MustCompile(`getelementptr inbounds i32, i32\* %[A-Za-z0-9_.$]+, i64 %`).MatchString(bodyText) {
		t.Fatalf("the loop body %s does not index the slice's data pointer:\n%s", bodyLabel, bodyText)
	}
	if !vecPushCallRe.MatchString(bodyText) {
		t.Fatalf("the loop body %s does not push, so nothing is collected:\n%s", bodyLabel, bodyText)
	}
}

// TestComprehensionOverStringWalksScalars pins the second iterable the old
// comprehension could not lower: a `&str` is walked one UTF-8 scalar at a time,
// so the loop decodes through kova_utf8_decode_at and pushes a 4-byte `char`
// rather than one byte per iteration.
func TestComprehensionOverStringWalksScalars(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    let cs = [c for c in "héllo"]
    println(len(cs))
}
`, true)
	body := functionBody(t, r.LLVMIR, "i32 @__kova_main()")
	blocks := irBlocks(body)
	bodyLabel, bodyText := blockWithPrefix(t, blocks, "for_body", body)
	if !strings.Contains(bodyText, "@kova_utf8_decode_at") {
		t.Fatalf("the loop body %s does not decode a scalar, so it is not walking UTF-8:\n%s", bodyLabel, bodyText)
	}
	if !regexp.MustCompile(`kova_vec_push\([^)]*, i64 4, `).MatchString(bodyText) {
		t.Fatalf("the loop body %s does not push a 4-byte `char`, so the collected element is not a scalar:\n%s", bodyLabel, bodyText)
	}
}

// TestComprehensionFilterJumpsToTheAdvance pins the filter's lowering: it is a
// guard on everything this clause would do (the push, and any clause nested under
// it), not a `continue` that skips the loop's advance. So the guard's false edge
// must land on the *advance* block of the loop it guards, the block that
// increments the index and branches back to the condition. Aiming it at the
// condition instead would drop the element and re-run it forever.
func TestComprehensionFilterJumpsToTheAdvance(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    let big = [x for x in [1, 2, 3, 4] if x > 2]
    println(len(big))
}
`, true)
	body := functionBody(t, r.LLVMIR, "i32 @__kova_main()")
	blocks := irBlocks(body)

	keepLabel, keepText := blockWithPrefix(t, blocks, "comp_keep", body)
	if !vecPushCallRe.MatchString(keepText) {
		t.Fatalf("the kept branch %s does not push:\n%s", keepLabel, keepText)
	}

	// The guard is the branch that names the keep block; its other edge is the
	// advance block of the same loop, which must itself push nothing.
	guard := regexp.MustCompile(`br i1 %[A-Za-z0-9_.$]+, label %` + regexp.QuoteMeta(keepLabel) +
		`, label %(for_inc[0-9]+)\n`)
	m := guard.FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("no guard branches to %s and to a loop advance block:\n%s", keepLabel, body)
	}
	incName := m[1]
	incLabel, incText := blockWithPrefix(t, blocks, incName, body)
	if vecPushCallRe.MatchString(incText) {
		t.Fatalf("the advance block %s pushes, so a filtered-out element is still collected:\n%s", incLabel, incText)
	}
	if !regexp.MustCompile(`add i64 %[A-Za-z0-9_.$]+, 1`).MatchString(incText) {
		t.Fatalf("the advance block %s does not increment the loop index:\n%s", incLabel, incText)
	}
	if !strings.Contains(incText, "br label %for_cond") {
		t.Fatalf("the advance block %s does not branch back to the condition:\n%s", incLabel, incText)
	}
}

// TestComprehensionNestedClausesNestLoops pins the clause structure at the IR
// level: `[.. for x in xs for y in ys]` is one loop inside the other, the push
// sits in the innermost body, and the outer loop's advance runs after the inner
// loop has finished - so the pair count is a product, not a sum, and the value
// expression is evaluated once per pair.
func TestComprehensionNestedClausesNestLoops(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    let pairs = [x * 10 + y for x in [1, 2] for y in [3, 4, 5]]
    println(len(pairs))
}
`, true)
	body := functionBody(t, r.LLVMIR, "i32 @__kova_main()")
	blocks := irBlocks(body)

	// Two distinct condition blocks, and the second is reached from inside the
	// first one's body: a lowering that flattened the clauses would emit one.
	condRe := regexp.MustCompile(`for_cond([0-9]+):`)
	labels := condRe.FindAllStringSubmatch(body, -1)
	if len(labels) != 2 {
		t.Fatalf("found %d loop conditions, want 2 (one per clause):\n%s", len(labels), body)
	}
	outer, inner := labels[0][1], labels[1][1]
	_, outerBody := blockWithPrefix(t, blocks, "for_body"+outer, body)
	if !strings.Contains(outerBody, "br label %for_cond"+inner) {
		t.Fatalf("the outer body does not enter the inner clause's loop for_cond%s, so the clauses are not nested:\n%s",
			inner, outerBody)
	}

	// The push belongs to the innermost body, and the inner loop advances before
	// the outer one does.
	_, innerBody := blockWithPrefix(t, blocks, "for_body"+inner, body)
	if !vecPushCallRe.MatchString(innerBody) {
		t.Fatalf("the inner body does not push, so nothing is collected per pair:\n%s", innerBody)
	}
	if vecPushCallRe.MatchString(outerBody) {
		t.Fatalf("the outer body pushes outside the inner loop, so the result is per outer element:\n%s", outerBody)
	}
	_, innerEnd := blockWithPrefix(t, blocks, "for_end"+inner, body)
	if !strings.Contains(innerEnd, "br label %for_inc"+outer) {
		t.Fatalf("after the inner loop ends the outer clause does not advance (for_inc%s):\n%s", outer, innerEnd)
	}
}
