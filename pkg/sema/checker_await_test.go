package sema

import (
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Tests for the two source-level `await` conditions of PRD p4-01 section 12
// ("Diagnostics and Error Messages") and the negative tests section 14 asks
// for:
//
//	E-ASYNC-CTX   await outside async
//	E-ASYNC-TYPE  await on non-future
//
// Both used to be silently accepted. Every AwaitExpr was lowered the same way,
// so `fn main() { let x = await make_future(1) }` type-checked even though
// there is no suspendable body to suspend, and `async fn f() { await 41 }`
// type-checked even though there is nothing to poll - the awaited value was
// simply folded in. A program that read as "wait for this" therefore awaited
// nothing, which is the failure mode these tests exist to prevent.
//
// The distinction the tests also pin is *which* context counts: syntactic
// `async` on the innermost callable, not the sync-downgrade decision. An async
// fn whose body happens to contain no real awaits is still an async body, and
// an async closure nested in a plain fn is a suspendable body too, while a
// plain closure nested in an async fn is not.

// awaitMsgs returns the messages reported under one code, so a test can assert
// both the presence and the *only-once* behaviour of a diagnostic.
func awaitMsgs(bag *diagnostics.Bag, code diagnostics.Code) []string {
	var out []string
	for _, d := range bag.All() {
		if d.Code == code {
			out = append(out, d.Message)
		}
	}
	return out
}

// TestAwaitOutsideAsyncFunctionIsRejected: `await` in a plain function has no
// suspendable body. Only E-ASYNC-CTX is reported - the operand is a perfectly
// good Future<i32>, so blaming its type as well would report the same mistake
// twice.
func TestAwaitOutsideAsyncFunctionIsRejected(t *testing.T) {
	_, bag := analyze(t, `
fn main() {
    let x = await make_future(1)
}
`)
	msgs := awaitMsgs(bag, diagnostics.EAsyncCtx)
	if len(msgs) != 1 {
		t.Fatalf("got %d %s diagnostics (%v), want exactly 1", len(msgs), diagnostics.EAsyncCtx, msgs)
	}
	if other := awaitMsgs(bag, diagnostics.EAsyncType); len(other) != 0 {
		t.Fatalf("awaiting a real Future was also reported as %s: %v", diagnostics.EAsyncType, other)
	}
}

// TestAwaitOutsideAsyncReportsContextOnce: an `await` on a non-future outside
// an async body is one mistake, not two. E-ASYNC-CTX identifies the root cause
// (there is nothing to suspend); the type of the operand is not the author's
// first problem.
func TestAwaitOutsideAsyncReportsContextOnce(t *testing.T) {
	_, bag := analyze(t, `
fn main() {
    let x = await 1
}
`)
	if got := awaitMsgs(bag, diagnostics.EAsyncCtx); len(got) != 1 {
		t.Fatalf("got %d %s diagnostics, want exactly 1 (%v)", len(got), diagnostics.EAsyncCtx, got)
	}
	if got := awaitMsgs(bag, diagnostics.EAsyncType); len(got) != 0 {
		t.Fatalf("expected no %s alongside %s, got %v", diagnostics.EAsyncType, diagnostics.EAsyncCtx, got)
	}
}

// TestAwaitInConstInitializerIsRejected: a constant's initializer is not
// inside any function, so it inherits no async context even when the constant
// is first used inside an async fn.
func TestAwaitInConstInitializerIsRejected(t *testing.T) {
	_, bag := analyze(t, `
const C: i32 = await make_future(1)
fn main() {
    println(C)
}
`)
	if got := awaitMsgs(bag, diagnostics.EAsyncCtx); len(got) != 1 {
		t.Fatalf("got %d %s diagnostics, want exactly 1 (%v)", len(got), diagnostics.EAsyncCtx, got)
	}
}

// TestAwaitInPlainClosureInsideAsyncIsRejected: the flag describes the
// innermost callable. A plain closure body inside an async fn cannot suspend,
// so its `await` is E-ASYNC-CTX even though the enclosing body is async.
func TestAwaitInPlainClosureInsideAsyncIsRejected(t *testing.T) {
	_, bag := analyze(t, `
async fn outer() -> i32 {
    let g = || await make_future(1)
    let v = await make_future(2)
    return v
}
`)
	if got := awaitMsgs(bag, diagnostics.EAsyncCtx); len(got) != 1 {
		t.Fatalf("got %d %s diagnostics, want exactly 1 (%v)", len(got), diagnostics.EAsyncCtx, got)
	}
	if got := awaitMsgs(bag, diagnostics.EAsyncType); len(got) != 0 {
		t.Fatalf("expected no %s, got %v", diagnostics.EAsyncType, got)
	}
}

// TestAwaitInAsyncClosureIsAccepted: an async closure is a suspendable body of
// its own, and the enclosing async fn keeps its context after the closure body
// has been lowered (the flag is restored, not cleared).
func TestAwaitInAsyncClosureIsAccepted(t *testing.T) {
	prog, bag := analyze(t, `
async fn double(x: i32) -> i32 {
    let v = await make_future(x)
    return v * 2
}
fn main() {
    let g = async |y: i32| await double(y)
    let r = block_on(g(21))
    println(r)
}
`)
	requireNoErrors(t, bag)
	f := findFunction(t, prog, "double")
	if !f.HasAwaits || f.RetType == nil || !f.RetType.IsFuture() {
		t.Fatalf("double should be a Future-returning async fn, got RetType=%v HasAwaits=%v", f.RetType, f.HasAwaits)
	}
}

// TestAwaitOfNonFutureIsRejected: inside an async body, awaiting something
// that is not a Future<T> is E-ASYNC-TYPE. This is the case that used to be a
// deliberate no-op.
func TestAwaitOfNonFutureIsRejected(t *testing.T) {
	_, bag := analyze(t, `
async fn f() -> i32 {
    let v = await 41
    return v + 1
}
`)
	msgs := awaitMsgs(bag, diagnostics.EAsyncType)
	if len(msgs) != 1 {
		t.Fatalf("got %d %s diagnostics (%v), want exactly 1", len(msgs), diagnostics.EAsyncType, msgs)
	}
	want := "`await` expects a `Future<T>`, but this expression has type i32"
	if !contains(msgs[0], want) {
		t.Fatalf("message %q does not contain %q", msgs[0], want)
	}
	if got := awaitMsgs(bag, diagnostics.EAsyncCtx); len(got) != 0 {
		t.Fatalf("expected no %s in an async body, got %v", diagnostics.EAsyncCtx, got)
	}
}

// TestAwaitOfSyncDowngradedAsyncFnIsRejected pins the interaction with the
// sync-downgrade optimisation: an async fn with no real awaits returns T, not
// Future<T>, so awaiting its call yields T and is now reported instead of
// silently passing through. The back-compat path survives - the call is still
// usable, just without the `await` that claimed it would wait.
func TestAwaitOfSyncDowngradedAsyncFnIsRejected(t *testing.T) {
	_, bag := analyze(t, `
async fn plain(x: i32) -> i32 {
    return x + 1
}
async fn caller() -> i32 {
    let a = await plain(1)
    return a
}
`)
	msgs := awaitMsgs(bag, diagnostics.EAsyncType)
	if len(msgs) != 1 {
		t.Fatalf("got %d %s diagnostics (%v), want exactly 1", len(msgs), diagnostics.EAsyncType, msgs)
	}
}

// TestAwaitOfFutureIsAccepted: both spellings of `await` on a real Future<T>
// type-check and yield the future's output type. The postfix form is the one
// PRD section 7 writes (`fetch("a").await`); it is parsed into the same
// AwaitExpr as the prefix form, which is why one set of diagnostics covers
// both.
func TestAwaitOfFutureIsAccepted(t *testing.T) {
	prog, bag := analyze(t, `
async fn real(x: i32) -> i32 {
    let v = await make_future(x)
    return v * 2
}
async fn prefixed() -> i32 {
    let a = await real(1)
    return a
}
async fn postfixed() -> i32 {
    let a = real(2).await
    return a
}
`)
	requireNoErrors(t, bag)

	for _, name := range []string{"prefixed", "postfixed"} {
		f := findFunction(t, prog, name)
		if !f.HasAwaits {
			t.Fatalf("%s should have real awaits", name)
		}
		if f.RetType == nil || !f.RetType.IsFuture() {
			t.Fatalf("%s.RetType = %v, want Future<i32>", name, f.RetType)
		}
		if len(f.Body.Stmts) == 0 {
			t.Fatalf("%s has no body statements", name)
		}
		ls, ok := f.Body.Stmts[0].(*LetStmt)
		if !ok {
			t.Fatalf("%s: first statement is %T, want *LetStmt", name, f.Body.Stmts[0])
		}
		aw, ok := ls.Init.(*AwaitExpr)
		if !ok {
			t.Fatalf("%s: let init is %T, want *AwaitExpr (the postfix spelling must parse to the same node)", name, ls.Init)
		}
		if aw.Ty == nil || aw.Ty.Kind != TypeI32 {
			t.Fatalf("%s: await type = %v, want i32", name, aw.Ty)
		}
	}
}

// TestAwaitOfFutureInAsyncClosureIsAccepted keeps the postfix spelling honest
// in the other suspendable body: an async closure.
func TestAwaitOfFutureInAsyncClosureIsAccepted(t *testing.T) {
	_, bag := analyze(t, `
async fn real(x: i32) -> i32 {
    let v = await make_future(x)
    return v
}
fn main() {
    let g = async |y: i32| real(y).await
    let r = block_on(g(1))
    println(r)
}
`)
	requireNoErrors(t, bag)
}

