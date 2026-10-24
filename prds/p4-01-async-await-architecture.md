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

Implemented in Kova v1. This PRD documents the ABI, lowering pipeline, and detailed acceptance tests.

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
