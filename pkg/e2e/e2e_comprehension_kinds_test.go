package e2e

import (
	"regexp"
	"strings"
	"testing"
)

// The four comprehension forms at the IR level.
//
// Every form is the same loop - the walk `lowerIterFor` emits, the clauses nested
// the same way, the filters branching the same way - and differs only in the
// accumulator the loop starts from and in what one iteration stores in it. These
// tests pin that difference, because the failure this replaced was silent: the
// checker inferred the right result type while the emitter pushed into a `Vec`
// regardless, so `{x % 2 for x in [1, 2, 3, 4]}` type-checked as a `Set<i32>` and
// ran as a four-element vector. A test that only reads program output would pass
// on the day the accumulator changed kind but not on the day it stopped being
// inserted into the loop body at all.
//
// The executable half of each rule is tests/integration/test_comprehension_set.kova,
// _map.kova and _tuple.kova; the types are pkg/sema/checker_comprehension_kinds_test.go.

// TestSetComprehensionInsertsTheElementInsideTheLoop pins the set accumulator:
// the insert is `kova_set_insert` - the same runtime call `s.insert(x)` lowers to,
// which is what makes a repeated element collapse - it sits in the loop's body
// block rather than after it, and the element it inserts is the head expression's
// value (`x % 2`, a urem), not the loop variable or a zero.
func TestSetComprehensionInsertsTheElementInsideTheLoop(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    let s = {x % 2 for x in [1, 2, 3, 4]}
    println(len(s))
}
`, true)
	body := functionBody(t, r.LLVMIR, "i32 @__kova_main()")
	blocks := irBlocks(body)

	if n := strings.Count(body, "call i8* @kova_set_insert"); n != 1 {
		t.Fatalf("the module has %d @kova_set_insert calls, want 1:\n%s", n, body)
	}
	label, text := blockWithPrefix(t, blocks, "for_body", body)
	if !strings.Contains(text, "@kova_set_insert") {
		t.Fatalf("the set insert is not in the loop body %s, so it does not run once "+
			"per element:\n%s", label, text)
	}
	if strings.Contains(body, "@kova_vec_push") {
		t.Fatalf("a set comprehension pushed into a vector, so the accumulator is "+
			"still the list one:\n%s", body)
	}

	// The inserted element is the head expression's value: `x % 2` is a remainder,
	// and it is what the slot the insert bitcasts holds.
	m := regexp.MustCompile(`(%[A-Za-z0-9_.$]+) = (?:srem|urem) i32 `).FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("the head expression `x %% 2` emitted no urem:\n%s", body)
	}
	rem := m[1]
	stored := regexp.MustCompile(`store i32 ` + regexp.QuoteMeta(rem) + `, i32\* (%[A-Za-z0-9_.$]+)`)
	sm := stored.FindStringSubmatch(body)
	if sm == nil {
		t.Fatalf("the set does not insert the head expression's value %s:\n%s", rem, body)
	}
	cast := regexp.MustCompile(regexp.QuoteMeta(sm[1]) + ` to i8\*`)
	if !cast.MatchString(body) {
		t.Fatalf("the head expression's value %s is stored but never handed to the "+
			"runtime as the element:\n%s", rem, body)
	}
}

// TestMapComprehensionInsertsKeyThenValue pins two things the map form adds: both
// expressions run once per surviving element (so both are inside the loop body),
// and the key is computed before the value, because that is the order they are
// written in and a value expression with a side effect must not jump ahead.
func TestMapComprehensionInsertsKeyThenValue(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    let m = {x: x * x for x in [1, 2, 3]}
    println(len(m))
}
`, true)
	body := functionBody(t, r.LLVMIR, "i32 @__kova_main()")

	if n := strings.Count(body, "call i8* @kova_hashmap_insert"); n != 1 {
		t.Fatalf("the module has %d @kova_hashmap_insert calls, want 1:\n%s", n, body)
	}
	label, text := blockWithPrefix(t, irBlocks(body), "for_body", body)
	if !strings.Contains(text, "@kova_hashmap_insert") {
		t.Fatalf("the map insert is not in the loop body %s:\n%s", label, text)
	}

	// Key slot and value slot, in emission order.
	m := regexp.MustCompile(`store i32 (%[A-Za-z0-9_.$]+), i32\* (%mc\.k[A-Za-z0-9_.$]*)`).
		FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("the map form stores no key into a key slot:\n%s", body)
	}
	keyVal, keySlot := m[1], m[2]
	v := regexp.MustCompile(`store i32 (%[A-Za-z0-9_.$]+), i32\* (%mc\.v[A-Za-z0-9_.$]*)`).
		FindStringSubmatch(body)
	if v == nil {
		t.Fatalf("the map form stores no value into a value slot:\n%s", body)
	}
	valSlot := v[2]
	if strings.Index(body, "* "+keySlot) > strings.Index(body, "* "+valSlot) {
		t.Fatalf("the value is computed before the key: %s is stored after %s",
			valSlot, keySlot)
	}
	// The key is the loop variable itself (`x`), loaded and stored straight
	// through; the value is a product (`x * x`).
	if mul := regexp.MustCompile(`(%[A-Za-z0-9_.$]+) = mul i32 `); mul.FindStringSubmatch(body) == nil {
		t.Fatalf("the head expression `x * x` emitted no mul:\n%s", body)
	}
	if !regexp.MustCompile(`store i32 ` + regexp.QuoteMeta(keyVal) + `, i32\* %mc\.k`).MatchString(body) {
		t.Fatalf("the map's key operand %s is not the expression written before the colon:\n%s",
			keyVal, body)
	}
}

// TestTupleComprehensionWritesOneFieldPerElement pins the tuple accumulator: the
// arity is the source array's static length, so the buffer is `[N x T]` indexed by
// the iteration count, and the tuple value is built afterwards with one
// insertvalue per field, in field order. The order is what makes `t.0` the first
// element rather than the last, and the index chain is what lets a run-time count
// write fields whose indices must be constants.
func TestTupleComprehensionWritesOneFieldPerElement(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    let t = (x * 10 for x in [1, 2, 3])
    println(t.0)
}
`, true)
	body := functionBody(t, r.LLVMIR, "i32 @__kova_main()")

	if !strings.Contains(body, "= alloca [3 x i32]") {
		t.Fatalf("no [3 x i32] buffer: a tuple comprehension collects into a buffer "+
			"sized by the source's static length:\n%s", body)
	}

	// The element store is indexed by the loop-counted slot, not by a constant.
	gep := regexp.MustCompile(`(%[A-Za-z0-9_.$]+) = getelementptr inbounds \[3 x i32\], \[3 x i32\]\* (%tup\.buf[A-Za-z0-9_.$]*), i64 0, i64 (%[A-Za-z0-9_.$]+)`)
	gm := gep.FindStringSubmatch(body)
	if gm == nil {
		t.Fatalf("the tuple buffer is never written through an index:\n%s", body)
	}
	if !regexp.MustCompile(regexp.QuoteMeta(gm[3]) + ` = load i64, i64\* %tup\.i`).MatchString(body) {
		t.Fatalf("the buffer index %s is not the iteration count:\n%s", gm[3], body)
	}
	if _, text := blockWithPrefix(t, irBlocks(body), "for_body", body); !strings.Contains(text, "store i32") {
		t.Fatalf("the tuple element is not stored in the loop body:\n%s", text)
	}

	// Exactly one insertvalue per field, indices 0..2 in that order.
	fields := regexp.MustCompile(`= insertvalue \{i32, i32, i32\} [^,]+, i32 [^,]+, (\d+)`).
			FindAllStringSubmatch(body, -1)
	if len(fields) != 3 {
		t.Fatalf("the tuple is built with %d insertvalue instructions, want 3 (one "+
			"per field):\n%s", len(fields), body)
	}
	for i, f := range fields {
		if f[1] != string(rune('0'+i)) {
			t.Fatalf("insertvalue %d writes field %s, want %d:\n%s", i, f[1], i, body)
		}
	}
}

// TestListComprehensionStillPushes is the regression guard for the form that
// already worked: adding three accumulators must not have moved the list form off
// `kova_vec_push`, and it must not have started inserting into a set or a map.
func TestListComprehensionStillPushes(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    let v = [x * 2 for x in [1, 2, 3]]
    println(len(v))
}
`, true)
	body := functionBody(t, r.LLVMIR, "i32 @__kova_main()")

	_, text := blockWithPrefix(t, irBlocks(body), "for_body", body)
	if !strings.Contains(text, "@kova_vec_push") {
		t.Fatalf("the list comprehension no longer pushes in the loop body:\n%s", text)
	}
	for _, call := range []string{"@kova_set_insert", "@kova_hashmap_insert"} {
		if strings.Contains(body, call) {
			t.Fatalf("a list comprehension calls %s:\n%s", call, body)
		}
	}
}
