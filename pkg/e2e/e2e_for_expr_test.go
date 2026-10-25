package e2e

import (
	"regexp"
	"strings"
	"testing"
)

// `for` used as a value (PRD p2-06), at the IR level.
//
// The value of a `for` expression is a `Vec<T>` the loop collects into: the
// emitter allocates the vector as an ordinary local, and the body's own value is
// pushed onto it once per iteration through `kova_vec_push`. Nothing else in the
// loop changes, which is the point of the lowering - an array, a slice, a `Vec`,
// a string and a numeric range all collect with the iteration rules they already
// had, and a *statement* `for` keeps discarding its body values.
//
// These tests pin that shape, because it is what makes the two halves agree: if
// the push moved outside the loop body, or if a statement loop started
// collecting, the programs would still compile and the difference would only
// show up as a wrong length at run time.
//
// The checker half is pinned by pkg/sema/checker_for_expr_test.go, the parser
// half by pkg/parser/parser_for_expr_test.go, and the executable behaviour by
// tests/integration/test_for_expr.kova.

var (
	// vecPushCallRe captures `call i8* @kova_vec_push(...)`.
	vecPushCallRe = regexp.MustCompile(`call i8\* @kova_vec_push\(`)
	// forBlockLabelRe matches a block label line such as `for_body12:`.
	forBlockLabelRe = regexp.MustCompile(`^([A-Za-z_.][A-Za-z0-9_.]*):$`)
)

// irBlocks splits a function body into basic blocks keyed by label. The entry
// block (the instructions before the first label) is keyed "".
func irBlocks(body string) map[string]string {
	blocks := map[string]string{}
	cur := ""
	var sb strings.Builder
	flush := func() {
		blocks[cur] = sb.String()
		sb.Reset()
	}
	for _, line := range strings.Split(body, "\n") {
		if m := forBlockLabelRe.FindStringSubmatch(strings.TrimSpace(line)); m != nil {
			flush()
			cur = m[1]
			continue
		}
		sb.WriteString(line)
		sb.WriteString("\n")
	}
	flush()
	return blocks
}

// blockWithPrefix returns the instruction text of the first block whose label
// starts with prefix, failing the test when there is none.
func blockWithPrefix(t *testing.T, blocks map[string]string, prefix, ir string) (label, text string) {
	t.Helper()
	for label, text := range blocks {
		if strings.HasPrefix(label, prefix) {
			return label, text
		}
	}
	t.Fatalf("no block labelled %s* in the emitted IR:\n%s", prefix, ir)
	return "", ""
}

// TestForExpressionPushesTheBodyValueInsideTheLoop is the core IR regression:
// the `kova_vec_push` call must sit in the loop's body block, so the body's
// value is collected once per iteration rather than once in total.
func TestForExpressionPushesTheBodyValueInsideTheLoop(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    let doubled = for x in [10, 20, 30] { x * 2 }
    println(len(doubled))
}
`, true)
	body := functionBody(t, r.LLVMIR, "i32 @__kova_main()")
	if got := len(vecPushCallRe.FindAllString(body, -1)); got != 1 {
		t.Fatalf("the function carries %d `kova_vec_push` call sites, want exactly 1 (the loop body):\n%s", got, body)
	}
	blocks := irBlocks(body)
	bodyLabel, bodyText := blockWithPrefix(t, blocks, "for_body", body)
	if !vecPushCallRe.MatchString(bodyText) {
		t.Fatalf("the push is not in the loop body block %s, so the body value is not collected per iteration:\n%s", bodyLabel, bodyText)
	}
	condLabel, condText := blockWithPrefix(t, blocks, "for_cond", body)
	if vecPushCallRe.MatchString(condText) {
		t.Fatalf("the push is in the condition block %s, so it would run before the body:\n%s", condLabel, condText)
	}
	// The vector is an ordinary local with the `Vec<T>` representation.
	if !strings.Contains(body, "alloca { i8*, i64, i64 }") {
		t.Fatalf("no `{ i8*, i64, i64 }` accumulator is allocated in the function:\n%s", body)
	}
}

// TestForExpressionYieldsTheCollectedVector pins the value half: the
// expression's value is the vector that was collected into, so the `let` slot is
// written from the accumulator (not from an empty vector, and not skipped).
func TestForExpressionYieldsTheCollectedVector(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    let doubled = for x in [10, 20, 30] { x * 2 }
    println(len(doubled))
}
`, true)
	body := functionBody(t, r.LLVMIR, "i32 @__kova_main()")
	// The accumulated vector is loaded out of the collection slot after the
	// loop ends and stored into the `let`'s slot.
	out := regexp.MustCompile(`(%[A-Za-z0-9_.$]+) = load \{ i8\*, i64, i64 \}, \{ i8\*, i64, i64 \}\* (%for\.collect[A-Za-z0-9_.$]*)`).FindStringSubmatch(body)
	if out == nil {
		t.Fatalf("the collected vector is never loaded out of its slot:\n%s", body)
	}
	if !strings.Contains(body, "store { i8*, i64, i64 } "+out[1]+", { i8*, i64, i64 }*") {
		t.Fatalf("the loaded vector %s is not stored into a local, so the `let` would not hold it:\n%s", out[1], body)
	}
	// `len(doubled)` reads the length word of that vector (field 1). Without the
	// `Vec` case in the builtin lowering this fell through to the constant 0.
	if !regexp.MustCompile(`extractvalue \{ i8\*, i64, i64 \} %[A-Za-z0-9_.$]+, 1`).MatchString(body) {
		t.Fatalf("`len` does not extract field 1 of the vector, so it would report 0 whatever was collected:\n%s", body)
	}
}

// TestForExpressionOverRangeCollectsToo pins that a numeric range domain
// collects with the same push path: a range `for` is lowered by
// lowerForRange, and that path must feed the accumulator as well.
func TestForExpressionOverRangeCollectsToo(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    let squares = for i in 0..4 { i * i }
    println(len(squares))
}
`, true)
	body := functionBody(t, r.LLVMIR, "i32 @__kova_main()")
	if !vecPushCallRe.MatchString(body) {
		t.Fatalf("a range `for` expression emits no collect push:\n%s", body)
	}
	_, bodyText := blockWithPrefix(t, irBlocks(body), "for_body", body)
	if !vecPushCallRe.MatchString(bodyText) {
		t.Fatalf("the range loop's push is not in its body block:\n%s", bodyText)
	}
}

// TestStatementForDoesNotCollect is the regression guard on the other side: a
// `for` in statement position still discards its body values, so it must not
// allocate an accumulator or call the collect path at all.
func TestStatementForDoesNotCollect(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    for x in [10, 20, 30] {
        println(x * 2)
    }
}
`, true)
	body := functionBody(t, r.LLVMIR, "i32 @__kova_main()")
	if vecPushCallRe.MatchString(body) {
		t.Fatalf("a statement `for` calls `kova_vec_push`, so it collects values it should discard:\n%s", body)
	}
	if strings.Contains(body, "for.collect") {
		t.Fatalf("a statement `for` allocates a collection slot:\n%s", body)
	}
}
