package e2e

import (
	"regexp"
	"strings"
	"testing"
)

// `continue` in a `for` over a sequence advances the iteration (PRD p2-06 shape,
// found while wiring comprehensions to the same loop for PRD p2-10).
//
// The index-driven loops (array, slice, `Vec`) used to register the *condition*
// as `continue`'s target, while the increment was emitted only on the fall-off-the
// -end path. A `continue` therefore jumped back to the comparison with the index
// unchanged and re-ran the same element forever:
//
//	for x in [1, 2, 3, 4] { if x == 2 { continue } sum = sum + x }
//
// never terminated - the whole program hung with no diagnostic (the string walk
// had the same shape, saving its byte advance the same way). The range loop
// (lowerForRange) already had the right structure, an increment block that is the
// continue target; these tests pin that the three sequence loops now have it too.
//
// The runtime half is tests/integration/test_comprehension_iterables.kova
// ("for-continue": the skipped element contributes nothing and the loop ends).
func TestForContinueTargetsTheIncrementBlock(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    let mut sum = 0
    for x in [1, 2, 3] {
        if x == 2 {
            continue
        }
        sum = sum + x
    }
    println(f"{sum}")
}
`, true)
	body := functionBody(t, r.LLVMIR, "i32 @__kova_main()")
	blocks := irBlocks(body)

	incLabel, incText := blockWithPrefix(t, blocks, "for_inc", body)
	if !regexp.MustCompile(`add i64 %[A-Za-z0-9_.$]+, 1`).MatchString(incText) {
		t.Fatalf("the increment block %s does not advance the index:\n%s", incLabel, incText)
	}
	if !strings.Contains(incText, "br label %for_cond") {
		t.Fatalf("the increment block %s does not branch back to the condition:\n%s", incLabel, incText)
	}

	// Every branch back to the condition comes from the increment block, so no
	// path can reach the comparison with the index unchanged. The only other
	// branch to it is the entry into the loop.
	if got := strings.Count(body, "label %for_cond"); got != 2 {
		t.Fatalf("%d branches target the condition; want 2 (the loop entry and the "+
			"increment block), because any further one would skip the increment:\n%s", got, body)
	}
	// Both ways out of the body - the `continue` and the fall-through after the
	// `if` - reach that block.
	if got := strings.Count(body, "label %"+incLabel); got < 2 {
		t.Fatalf("%s is reached from %d place(s); the `continue` and the fall-through "+
			"both have to reach it, or one of them skips the increment:\n%s", incLabel, got, body)
	}
}

// TestForContinueOverStringAdvancesTheByteOffset pins the same rule for the
// string walk, whose advance is a saved byte count rather than a constant 1.
func TestForContinueOverStringAdvancesTheByteOffset(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    let s = "abc"
    for ch in s {
        if ch == 'b' {
            continue
        }
        println(f"{ch}")
    }
}
`, true)
	body := functionBody(t, r.LLVMIR, "i32 @__kova_main()")
	blocks := irBlocks(body)
	incLabel, incText := blockWithPrefix(t, blocks, "for_inc", body)
	if !strings.Contains(incText, "@kova_utf8_decode_at") && !regexp.MustCompile(`load i64, i64\* %foradv`).MatchString(incText) {
		t.Fatalf("the increment block %s does not apply the scalar's byte advance:\n%s", incLabel, incText)
	}
	if !strings.Contains(incText, "br label %for_cond") {
		t.Fatalf("the increment block %s does not branch back to the condition:\n%s", incLabel, incText)
	}
	if strings.Contains(blockTextOf(t, blocks, "for_body", body), "br label %for_cond") {
		t.Fatalf("the string loop body branches straight to the condition, past the advance:\n%s",
			blockTextOf(t, blocks, "for_body", body))
	}
}

// blockTextOf returns a block's text without failing on absence, for negative
// assertions.
func blockTextOf(t *testing.T, blocks map[string]string, prefix, ir string) string {
	t.Helper()
	for label, text := range blocks {
		if strings.HasPrefix(label, prefix) {
			return text
		}
	}
	t.Fatalf("no block labelled %s* in:\n%s", prefix, ir)
	return ""
}
