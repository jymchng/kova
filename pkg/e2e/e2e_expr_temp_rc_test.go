package e2e

import (
	"strings"
	"testing"
)

// An expression's temporaries, at the IR level.
//
// The executable half is tests/integration/test_rc_expr_temp.kova and
// tests/integration/test_rc_call_arg_temp.kova; this file pins the two IR
// properties those fixtures depend on and cannot see from inside a running
// program.
//
//  1. A method's receiver is lowered **once**. Every builtin method branch used
//     to re-lower `v.Recv` although the function prologue had already lowered it
//     (`case "string_len": strVal := e.lowerExpr(v.Recv)`), so `label(i).len()`
//     emitted two calls to label, used the second, and abandoned the first. That
//     is a leak *and* a duplicated side effect: a receiver with a `print` in it
//     printed twice. A single `@kova___label` in the body is the assertion that
//     the prologue value is the one every branch uses.
//  2. The receiver's reference is released once the call has consumed it, so a
//     loop of `label(i).len()` does not grow the live set.

const exprTempReceiverProgram = `
fn label(n: i32) -> String {
    return "s" + n.to_string()
}

fn main() {
    let mut i: i32 = 0
    let mut total: i64 = 0
    while i < 3 {
        total = total + label(i).len()
        i = i + 1
    }
    println(total)
}
`

// TestMethodReceiverLoweredOnce pins that the receiver appears once in the
// emitted body, not once per branch.
func TestMethodReceiverLoweredOnce(t *testing.T) {
	r := CompileOK(t, exprTempReceiverProgram, true)
	body := functionBody(t, r.LLVMIR, "i32 @__kova_main()")

	if got := strings.Count(body, "@kova___label"); got != 1 {
		t.Fatalf("the receiver `label(i)` was lowered %d times, want 1: a "+
			"second lowering duplicates the call and abandons the first "+
			"buffer. Body:\n%s", got, body)
	}
}

// TestReceiverTempIsReleased pins that the receiver of a call that consumed it
// is released right after the call: exactly one `kova_release` in the loop body,
// since the receiver is the only handle this program builds.
func TestReceiverTempIsReleased(t *testing.T) {
	r := CompileOK(t, exprTempReceiverProgram, true)
	body := functionBody(t, r.LLVMIR, "i32 @__kova_main()")

	if got := strings.Count(body, "call void @kova_release"); got != 1 {
		t.Fatalf("want exactly one release for the receiver temporary, got %d. "+
			"Body:\n%s", got, body)
	}
	// The release must follow the call that consumed the value: a release
	// emitted before it would hand the callee a freed buffer.
	call := strings.Index(body, "@kova___label")
	release := strings.Index(body, "call void @kova_release")
	if call < 0 || release < 0 || release < call {
		t.Fatalf("the release (%d) must follow the receiver's call (%d). Body:\n%s",
			release, call, body)
	}
}

// TestCopiedArgumentIsNotReleased pins the other half of the rule: passing a
// handle a local already owns must not release it at the call site, because the
// local releases it when its scope ends. Two releases for one `let`-bound string
// would be a double free.
func TestCopiedArgumentIsNotReleased(t *testing.T) {
	r := CompileOK(t, `
fn width(s: String) -> i64 {
    return s.len()
}

fn main() {
    let s: String = "hello"
    let n: i64 = width(s)
    println(n)
}
`, true)
	body := functionBody(t, r.LLVMIR, "i32 @__kova_main()")

	if got := strings.Count(body, "call void @kova_release"); got != 1 {
		t.Fatalf("a copied argument must not be released at the call site, so the "+
			"only release is the local's own: got %d. Body:\n%s", got, body)
	}
}
