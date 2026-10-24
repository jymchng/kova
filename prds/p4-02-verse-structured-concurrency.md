# PRD: Verse-Inspired Structured Concurrency

## Priority and Implementation Order

- **Priority:** P4-02 (tier 4 of 4 — Advanced and experimental)
- **Tier rationale:** Runtime, ABI or semantic rework. High risk and long horizon; sequenced by dependency, not by appeal.
- **Why this position:** Builds directly on async tasks and specifies scopes, cancellation and joining; it cannot be specified before the task representation exists.
- **Must be implemented after:** P1-00, P4-01
- **Unblocks:** no other PRD in this set (leaf feature)
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Add structured concurrency primitives `sync`, `race`, `rush`, and `branch` plus scoped `spawn`, with deterministic lifetimes and cancellation tied to lexical scope.

## 2. Status and Relationship to Existing Kova

Proposed for Kova v1.x. Extends the existing async/await and runtime executor.

## 3. Problem Statement

Kova's async support provides futures and await but lacks a complete structured model for combining concurrent work. Users must manually join, cancel, and propagate errors, which risks leaks and nondeterministic cleanup.

## 4. Goals

- Provide `sync` to run all arms and wait for all.
- Provide `race` to wait for the first successful arm and cancel the rest.
- Provide `rush` to wait for the first completed arm and cancel the rest.
- Provide `branch` for scoped background work that joins at scope exit.
- Provide `spawn` for detached tasks with explicit ownership.
- Require `suspends` for all structured concurrency forms.

## 5. Non-Goals

- Preemptive OS threads as the default model.
- Unbounded task pools without backpressure.
- Cross-isolate shared memory without synchronization.
- Implicit cancellation of detached tasks.

## 6. Target Users and Use Cases

- Developers writing concurrent game logic, IO fan-out, and UI workflows.
- Runtime maintainers implementing the executor.
- Library authors building async combinators.

## 7. Verse Semantics to Adopt

- Structured concurrency expressions have lifetimes bound to their enclosing scope.
- `sync` waits for all arms; `race` and `rush` cancel losers.
- `branch` starts work in the current scope and joins at scope exit.
- `spawn` creates an independently managed task.
- All structured concurrency requires the `suspends` effect.

## 8. Proposed Kova Syntax and Example

```kova
async fn load_scene() -> Scene suspends {
    sync {
        let terrain = load_terrain()
        let textures = load_textures()
        Scene { terrain, textures }
    }
}

async fn fastest_mirror() -> Response suspends {
    race {
        fetch("primary")
        fetch("backup")
    }
}
```

## 9. Language and Compiler Requirements

- Parser must add postfix/block forms for `sync`, `race`, `rush`, `branch`, and `spawn`.
- Sema must require `suspends` and compute arm result types.
- Sema must define how arm failures and cancellation propagate.
- Codegen must emit task records, join points, and cancellation edges.
- Borrow checking must prevent borrowing task-local data beyond scope.
- Async closures and functions must compose with the new forms.

## 10. Runtime and ABI Requirements

- Scheduler must support deterministic join and cancellation.
- Task records must be GC-managed or reference-counted with clear ownership.
- Cancellation must run cleanup and destructors.
- Race losers must not leak or continue writing observable state.
- Runtime must expose instrumentation for task counts and queue depth.

## 11. Diagnostics and Error Messages

- `E-CONC-SUSPENDS`: structured concurrency used without `suspends`.
- `E-CONC-ARM-TYPE`: arms produce incompatible result types.
- `E-CONC-ESCAPE`: task-local reference escapes its scope.
- `E-CONC-CANCEL`: cancellation-unsafe operation used in a race arm.

## 12. Acceptance Criteria

- `sync` runs arms concurrently and returns all results.
- `race` returns the first success and cancels the rest.
- `rush` returns the first completion, success or failure.
- Leaving a `branch` scope waits for or cancels its tasks deterministically.
- Cancellation runs destructors exactly once.

## 13. Test Coverage

- Runtime tests for join, cancellation, and cleanup.
- Integration tests for sync/race/rush/branch/spawn.
- Stress tests with many tasks and nested scopes.
- Negative tests for missing `suspends` and escaping references.
- Determinism tests for cancellation order under a test scheduler.

## 14. Migration and Compatibility

Existing async/await remains valid. New constructs are additive. The runtime gains a structured-task layer above the current future executor.

## 15. Safety and Security

Structured scopes must not outlive borrowed data. Detached `spawn` requires owned captured values. Cancellation must be cooperative and must not interrupt unsafe critical sections.

## 16. Performance Considerations

Common sync/race paths should avoid heap allocation when arms are statically known. Scheduler overhead must be measured against existing async futures.

## 17. Risks and Mitigations

- Cancellation semantics can be subtle across FFI.
- Race results may be nondeterministic, complicating tests.
- Task leaks are easy if detached spawn is overused.
- Nested scopes increase runtime bookkeeping.

## 18. Rollout Plan

Implement sync/race first, then branch, then spawn. Keep a deterministic test scheduler. Add cancellation-safety annotations before enabling detached tasks in production.

## 19. Open Questions

- Should `race` return the first success or first completion?
- How should errors from canceled arms be reported?
- Is `spawn` allowed to escape module boundaries?
