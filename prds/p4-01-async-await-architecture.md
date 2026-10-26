# PRD: Async/Await Architecture

## Priority and Implementation Order

- **Priority:** P4-01 (tier 4 of 4 — Advanced and experimental)
- **Tier rationale:** Runtime, ABI or semantic rework. High risk and long horizon; sequenced by dependency, not by appeal.
- **Why this position:** Large runtime and codegen investment that needs closures, traits and GC to exist. It is the entry point to the whole concurrency half of the list.
- **Must be implemented after:** P1-00, P1-02, P1-07, P1-08, P1-09, P3-11
- **Unblocks:** P4-02, P4-04, P4-05
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Lower `async fn` into init/poll state machines with a stable future ABI, integrate the C runtime executor, and support `await`, `block_on`, `spawn`, and `make_future`.

## 2. Status and Relationship to Existing Kova

Implemented in Kova v1. This PRD documents the ABI, lowering pipeline, and detailed acceptance tests. The verification pass that measured this PRD against the compiler found two source-level gaps (the section 7 postfix spelling and the section 12 diagnostics) and two conditions that cannot be expressed in source; all four are recorded, with what was changed and what remains, in section 21.

## 3. Problem Statement

Asynchronous programming requires futures and suspension at await points. Kova lowers async functions to state machines; the behavior and ABI must be defined to preserve generated IR and runtime integration.

## 4. Goals

- Support `async fn` and `await`.
- Emit init, poll, and state struct per async function.
- Support `block_on`, `spawn`, and `make_future`.
- Integrate with the C runtime poll loop.
- Support async closures.
- Document FFI and threading constraints.

## 5. Non-Goals

- Full async IO backends (epoll/io_uring/kqueue).
- Complete cancellation support.
- Production-grade scheduling guarantees.
- Preemptive threading.

## 6. Target Users and Use Cases

- Developers writing concurrent programs.
- Runtime maintainers.
- Compiler maintainers.

## 7. Proposed Syntax

```kova
async fn fetch_two() -> (Data, Data) {
    let a = fetch("a").await
    let b = fetch("b").await
    (a, b)
}

fn main() {
    let result = block_on(fetch_two())
    println(result)
}
```

## 8. Semantics

- Calling an async fn returns a future without running the body.
- Poll drives the state machine until Ready or Pending.
- Await suspends the current state and polls the child future.
- State is stored in a heap state struct.
- `block_on` drives a future to completion.
- `spawn` schedules a future on the runtime.

## 9. Implementation Approach

- Transform async bodies into a state enum and poll switch.
- Store locals and child futures in the state struct.
- Generate init and poll functions.
- Lower await to child poll and resume-point handling.
- Link runtime poll/executor helpers.

## 10. Compiler Changes

- Parser: `async`, `await`.
- Sema: future typing and effect checks.
- State-machine transform: resume points, drops, locals.
- Codegen: init/poll functions and state allocation.
- Diagnostics: await outside async, non-future await.

## 11. Runtime and ABI Changes

- Future ABI: init, poll, drop.
- Executor drives ready queue.
- `block_on` loops until Ready.
- State structs are GC-managed.

## 12. Diagnostics and Error Messages

- `E-ASYNC-CTX`: await outside async.
- `E-ASYNC-TYPE`: await on non-future.
- `E-ASYNC-POLL`: invalid poll state.
- `E-ASYNC-FFI`: async across unsupported FFI.

## 13. Acceptance Criteria

- An async fn compiles to init/poll.
- Await suspends and resumes.
- `block_on` completes a future.
- Chained futures poll correctly.
- Spawned tasks run on the executor.

## 14. Test Coverage

- State-machine IR tests.
- Runtime poll/executor tests.
- Integration tests for chains and loops.
- `block_on`/spawn tests.
- Negative tests for async misuse.

## 15. Migration and Compatibility

Implemented. ABI changes require runtime versioning.

## 16. Safety and Security

Resume points must not skip drops. State structs must remain valid across suspension.

## 17. Performance Considerations

Avoid boxing child futures when size is known. Minimize state size and poll overhead.

## 18. Risks and Mitigations

- Resume-point bugs.
- State-size explosion.
- Cancellation gaps.
- Debugging generated state machines.

## 19. Rollout Plan

Maintain existing async tests; add cancellation and IO backends incrementally.

## 20. Open Questions

- Should futures be `Send`-like?
- How is cancellation represented?
- Can async fns be trait methods?

## 21. Deviations recorded during verification

The body of this PRD described the intended architecture; this section records
what the compiler actually did when the document was measured against it, what
changed, and what is still not true. It is the authoritative list - the earlier
sections are left as written.

### 21.1 `E-ASYNC-CTX` and `E-ASYNC-TYPE` were not implemented (fixed)

Section 12 named four codes and none existed: `grep E-ASYNC` over `pkg/`
returned nothing, and neither condition was reported. Both conditions were
silently accepted instead:

- `fn main() { let x = await make_future(1) }` type-checked. `main` is not
  async, so there is nothing to suspend, and the emitter lowered the `await` as
  an ordinary call to the callee's `_create` - a future that is never polled.
  The program read as "wait for this" and awaited nothing.
- `async fn f() -> i32 { let v = await 41; return v }` type-checked. `41` is an
  `i32`; the awaited value was folded straight through by a deliberate
  "back-compat" branch, so the `await` was a no-op with no way to tell.

Both are now reported, with the codes section 12 specifies:

| Code | Condition | Where |
| ---- | --------- | ----- |
| `E-ASYNC-CTX` | `await` in a body that cannot suspend: a plain `fn`, a non-`async` closure (even nested in an `async fn`), a `const` initializer, a `comptime` evaluation | `pkg/sema/checker_exprs.go` (the `AwaitExpr` case), using the `asyncCtx` flag maintained in `pkg/sema/checker.go`, `checker_const.go` and `checker_exprs.go`'s closure body |
| `E-ASYNC-TYPE` | `await` applied to a value whose type is not `Future<T>` - including the call of a *sync-downgraded* `async fn`, which returns `T` | same site |

Design points worth keeping:

- The flag is **syntactic** async-ness, so an `async fn` that the sync-downgrade
  optimisation turns into a plain function still has a suspendable body and its
  own `await`s are not errors. What the downgrade changes is the *caller's*
  side: `await trivial(1)` is `E-ASYNC-TYPE` because the call yields `T`.
- The context is per callable and restored on the way out (like `closureReturn`),
  so a plain closure inside an `async fn` is rejected while the enclosing body
  keeps working, and a generic function monomorphized from inside an async
  context does not inherit it.
- One mistake yields one diagnostic: an `await` outside an async body reports
  `E-ASYNC-CTX` only, not the operand's type as well. An operand whose own
  check already failed (`innerTy == nil`) adds nothing.

### 21.2 `expr.await` (section 7) did not parse as an operator (fixed)

Section 7 writes the postfix form:

```kova
let a = fetch("a").await
```

`await` is in `isKeywordUsableAsField` (so `input.type`-style field names keep
working), and that branch in `applyPostfix` ran before the `KwAwait` case, so
`.await` was parsed as a *field access* and the program was rejected with
`error[E-CALL-109]: type Future<Data> has no field await`. The PRD's own example
did not compile; only the prefix form (`await fetch("a")`) worked, which is what
every test and example in the repository happened to use, so nothing caught it.

`pkg/parser/parser_expressions.go` now checks for `.await` before the
keyword-as-field branch. Both spellings produce the same `*ast.AwaitExpr`, so
one set of sema checks, one emitter path and one pair of diagnostics cover them.
Postfix binds like any other postfix operator, so `f().await.field` parses as a
field of the awaited value.

### 21.3 `E-ASYNC-POLL` is not registered (deliberate)

"Invalid poll state" is an internal property of the emitted state machine, not
something a source program can spell. The state discriminator is written by the
emitter (`-1` after completion, `N+1` before suspending at await point `N`) and
read only by the generated `switch`; a value outside that range is a compiler
bug, not a user error, and p1-00's invariant (`W-DIAG-UNUSED`: a registered code
with no emission site is itself a defect) rejects registering a code that no
call site can produce. The generated switch keeps `body` as its default arm, so
an out-of-range state re-enters the body rather than branching to an undefined
label.

### 21.4 `E-ASYNC-FFI` is not registered (deliberate)

Kova's only FFI surface is `extern fn`, which declares a *synchronous* C
function: it cannot be `async`, and a declared async function cannot be
`extern`. So the condition "async across unsupported FFI" has no source
spelling: awaiting an `extern fn`'s result is `E-ASYNC-TYPE` (the result is not
a `Future<T>`), and calling one from inside an async body is an ordinary
synchronous call, which is exactly what a C function is. Should Kova ever grow
an `async extern` declaration, this code becomes registrable; until then it is
omitted rather than left as an unreachable entry.

### 21.5 "Await suspends and resumes" is structural, not dynamic (open)

Section 13 asks that "await suspends and resumes". What exists:

- Each await point is a state transition: the sub-future is stored in the state
  struct's `{ i8*, i8* }` slot, the discriminator is set to `N+1`, `*status_out`
  is set to `0` and the poll function returns `NULL` - the shape section 8
  describes.
- The poll function's `switch i32 <state>` has one `resume_N` arm per await
  point, reachable from state `N+1`.

What does not exist, and is why section 13's bullet is only met structurally:

- A `resume_N` block re-enters the body **from its start**; the program counter
  and the locals of the suspended activation are not restored at the point of
  suspension (the run continues on the replayed state machine). The emitter
  says so in place.
- No v1 future ever answers `Pending`: `make_future` builds a future whose poll
  returns `Ready` immediately, an async fn's poll either runs to completion or
  returns the result of a nested poll that is itself always `Ready`, and
  `spawn` polls synchronously (`kova_block_on`). With no `Pending`, the
  `resume_N` arms and the `Pending` branch are unreachable, so no test can
  observe a resume.

The program-counter save/restore is listed as remaining work in the README's
Roadmap ("Async resume-point lowering"); it is a state-machine rework (each
await point becomes a re-entry label with its own segment, and the locals
collected by `asyncLocalCollector` become the activation record), not a fix to
be smuggled into this verification pass. The deviation is recorded here, in the
README's async section and in the feature table, so no document claims a
behaviour no test drives.

### 21.6 `spawn` runs synchronously (v1, unchanged)

Section 8 says `spawn` schedules a future on the runtime. In v1 the runtime
entry point (`kova_spawn_future`) calls `kova_block_on`, so a spawned task runs
to completion before `spawn` returns; the emitter does call the runtime's
scheduler entry point (that is asserted in `pkg/e2e/e2e_await_test.go`), which
is the seam a real executor replaces. `spawn` given a non-`Future` reports
`W-CALL-001`.

### 21.7 Test coverage added for this section

| What | Where |
| ---- | ----- |
| `E-ASYNC-CTX` / `E-ASYNC-TYPE`, positive cases for both spellings, context restoration, no double-reporting | `pkg/sema/checker_await_test.go` (9 tests) |
| `.await` parses as an operator, prefix still does, keyword fields unaffected | `pkg/parser/parser_await_test.go` (4 tests) |
| init/poll symbols, the discriminator switch and its resume arms, the state struct's future slot, `block_on`/`spawn` runtime calls, no IR for a rejected program | `pkg/e2e/e2e_await_test.go` (6 tests) |
| both spellings, a chain and an await in a loop, executed | `tests/integration/test_async_await_spellings` |
| the two negative conditions, with their codes | `tests/integration/test_async_await_outside_async`, `test_async_await_non_future` |
| section 13's criteria as one user-written program, executed | `tests/acceptance/p4_01_async_await` |

### 21.8 Two more holes measured while auditing section 10/12, not fixed here

Measuring the flags this pass added turned up two defects that are *outside* the
criteria section 13 states and are therefore recorded rather than fixed - each
is a separate, smaller change, and neither is needed for any criterion above to
hold:

- **A `comptime` body inherits the enclosing async fn's context.** `async fn f()
  { comptime let X: i32 = await make_future(1) ... }`, `comptime if 1 > 0 {
  ... await ... }` and `comptime for i in 0..2 { ... await ... }` all type-check,
  although a comptime body is evaluated at compile time and can suspend nothing -
  the same three statements in a plain `fn` do report `E-ASYNC-CTX`. The
  `asyncCtx` flag is saved and restored around a function body, a closure body
  and a `const` initializer, but not around a comptime body, so section 21.1's
  claim that a "`comptime` evaluation" is an `E-ASYNC-CTX` context is true only
  outside an async fn.
- **A rejected `await` cascades into the caller.** `await 41` in an async fn
  reports `E-ASYNC-TYPE`, and because `exprHasRealAwait` still sees no real
  await, the function is sync-downgraded to return `T`, so `block_on(f())` in
  `main` then reports `E-CALL-075` as well: one mistake, two diagnostics, the
  second one blaming a call the author wrote correctly. Section 21.1's
  "one mistake yields one diagnostic" holds for the `E-ASYNC-CTX` shape only.

Both are queued with their reproduction steps and the intended fix.
