package e2e

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Tests for the async/await surface of PRD p4-01, exercising the whole front
// end so the IR - not only the diagnostics - is what gets pinned.
//
// The acceptance criteria this file covers are section 13's first four:
//
//	"An async fn compiles to init/poll"   -> *_create and *_poll symbols
//	"Await suspends and resumes"          -> the state discriminator switch and
//	                                         the resume_N blocks it targets
//	"block_on completes a future"         -> the inline poll loop at the
//	                                         block_on call site in main
//	"Chained futures poll correctly"      -> two async fns, both state machines,
//	                                         joined by an awaited sub-future call
//
// Section 7's postfix spelling (`fetch("a").await`) is covered too: it used to
// be parsed as a field access and rejected, so it is worth an IR-level test
// rather than only the parser one.
//
// What is *not* covered here, and cannot be until a future can answer Pending,
// is that a suspended poll resumes where it left off: the emitter's resume_N
// blocks re-enter the body from the top (see the comment in
// emitAsyncFunction), and no v1 future ever reports Pending, so the path is
// unreachable. The deviation is recorded in PRD section 21 and in the README.

const awaitChainedProgram = `
async fn make(x: i32) -> i32 {
    let v = await make_future(x)
    return v * 2
}

async fn chain(x: i32) -> i32 {
    let a = make(x).await
    let b = await make(a)
    return a + b
}

fn main() {
    let r = block_on(chain(3))
    println(r)
}
`

// TestAsyncFnEmitsInitAndPoll is section 13's first bullet: the artifacts are
// an init function, a poll function and a switch on the state discriminator
// whose arms are the await points.
func TestAsyncFnEmitsInitAndPoll(t *testing.T) {
	r := CompileOK(t, awaitChainedProgram, true)
	for _, want := range []string{"_create", "_poll", "switch i32"} {
		if !strings.Contains(r.LLVMIR, want) {
			t.Errorf("expected IR to contain %q for an async fn", want)
		}
	}
	// `chain` has two awaits, so its poll function must have the two resume
	// blocks the switch jumps to; a state machine that emitted only the body
	// block would still compile, but nothing could resume it.
	if !strings.Contains(r.LLVMIR, "resume_0") || !strings.Contains(r.LLVMIR, "resume_1") {
		t.Errorf("expected resume blocks for both await points in %q", "chain")
	}
	// The nested future is saved in the state struct, which is what a resume
	// would poll again; without the slot the state machine cannot even record
	// what it suspended on. State fields have no names in the emitted type, so
	// the slot is recognised by its Future<T> struct type inside a `.state`
	// definition.
	if !stateStructHoldsFuture(r.LLVMIR) {
		t.Errorf("expected an async state struct to carry a future slot (%s)", "{ i8* (i8*, i32*)*, i8* }")
	}
}

// stateStructHoldsFuture reports whether some emitted `*.state = type { ... }`
// definition contains the 16-byte Future<T> struct, i.e. whether a state
// machine has a slot for the future it is suspended on.
func stateStructHoldsFuture(ir string) bool {
	const futureTy = "{ i8* (i8*, i32*)*, i8* }"
	for _, line := range strings.Split(ir, "\n") {
		if strings.Contains(line, ".state = type") && strings.Contains(line, futureTy) {
			return true
		}
	}
	return false
}

// TestPostfixAwaitDrivesTheStateMachine is section 7's spelling taken through
// the emitter: the program above uses `make(x).await` for one await and the
// prefix form for the other, and both must produce a real state machine.
func TestPostfixAwaitDrivesTheStateMachine(t *testing.T) {
	r := CompileOK(t, `
async fn real(x: i32) -> i32 {
    let v = await make_future(x)
    return v + 1
}

async fn caller() -> i32 {
    let a = real(1).await
    return a
}

fn main() {
    let r = block_on(caller())
    println(r)
}
`, true)
	for _, want := range []string{"caller_create", "caller_poll", "resume_0"} {
		if !strings.Contains(r.LLVMIR, want) {
			t.Errorf("expected %q in the IR for a postfix-await async fn", want)
		}
	}
}

// TestBlockOnDrivesFuture: `block_on` polls the future it is given through the
// poll function stored in the future itself, in an inline loop that reads the
// status the poll writes back. The loop used to be a runtime function
// (`kova_block_on`), which is why the symbol is asserted *absent*: driving a
// future is emitter work now, so the module needs nothing from a runtime
// library to complete one.
func TestBlockOnDrivesFuture(t *testing.T) {
	r := CompileOK(t, `
async fn one() -> i32 {
    let v = await make_future(1)
    return v
}
fn main() {
    println(block_on(one()))
}
`, true)
	for _, want := range []string{
		"= call i8* %bo.poll.",  // indirect call through the future's poll field
		"icmp eq i32 %bo.sv.",   // the Ready test on the status out-parameter
		"@__ready_poll",         // the poll function of a `make_future` future
	} {
		if !strings.Contains(r.LLVMIR, want) {
			t.Errorf("expected %q in the IR for block_on", want)
		}
	}
	if strings.Contains(r.LLVMIR, "@kova_block_on") {
		t.Error("block_on must be driven inline now, not by a runtime function")
	}
}

// TestSpawnDrivesFuture: `spawn` runs the future to completion in v1 (PRD
// section 21 records the missing executor), which is the same drive the
// `block_on` lowering emits - so it must reach the poll function through the
// future struct, and must not call a runtime scheduler.
func TestSpawnDrivesFuture(t *testing.T) {
	r := CompileOK(t, `
async fn compute() -> i32 {
    let v = await make_future(42)
    return v
}
fn main() {
    spawn(compute())
    println("done")
}
`, true)
	if !strings.Contains(r.LLVMIR, "= call i8* %sp.poll.") {
		t.Error("expected spawn to poll the future through its poll field")
	}
	if strings.Contains(r.LLVMIR, "@kova_spawn_future") {
		t.Error("spawn must drive the future inline now, not via a runtime scheduler")
	}
}

// TestAwaitOutsideAsyncIsRejectedNoIR is section 12/14's first negative case at
// the emitter boundary: not only is E-ASYNC-CTX reported, no IR is produced, so
// the program cannot reach a backend that would treat the await as a plain
// call to `_create`.
func TestAwaitOutsideAsyncIsRejectedNoIR(t *testing.T) {
	r := CompileFail(t, `
fn main() {
    let x = await make_future(1)
    println(x)
}
`)
	if !hasCode(r.Bag.Errors(), diagnostics.EAsyncCtx) {
		t.Fatalf("expected %s, got %v", diagnostics.EAsyncCtx, r.Bag.Errors())
	}
	if r.HasIR {
		t.Errorf("expected no IR for a program rejected with %s", diagnostics.EAsyncCtx)
	}
}

// TestAwaitNonFutureIsRejected is section 12's second negative case: awaiting a
// plain i32 inside an async fn.
func TestAwaitNonFutureIsRejected(t *testing.T) {
	r := CompileFail(t, `
async fn f() -> i32 {
    let v = await 41
    return v
}
fn main() {
    println(block_on(f()))
}
`)
	if !hasCode(r.Bag.Errors(), diagnostics.EAsyncType) {
		t.Fatalf("expected %s, got %v", diagnostics.EAsyncType, r.Bag.Errors())
	}
}

// hasCode reports whether the diagnostics carry a particular registry code.
func hasCode(ds []diagnostics.Diagnostic, code diagnostics.Code) bool {
	for _, d := range ds {
		if d.Code == code {
			return true
		}
	}
	return false
}
