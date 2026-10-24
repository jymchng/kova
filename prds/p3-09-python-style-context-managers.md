# PRD: Python-Style Context Managers

## Priority and Implementation Order

- **Priority:** P3-09 (tier 3 of 4 — Type-system depth)
- **Tier rationale:** Needs the P1 type system. Medium risk, mostly additive, unlocks the remaining ergonomics.
- **Why this position:** Needs a trait protocol with an associated guard type plus deterministic drop ordering, so P1-06, P1-08 and P3-02 must be stable before it can be specified precisely.
- **Must be implemented after:** P1-00, P1-06, P1-08, P3-02, P3-08
- **Unblocks:** no other PRD in this set (leaf feature)
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Add `with` blocks that acquire and deterministically release resources, with compiler-enforced cleanup on success, failure, and early return.

## 2. Status and Relationship to Existing Kova

Proposed for Kova v1.x. Depends on a ContextManager/Drop-like trait and codegen cleanup paths.

## 3. Problem Statement

Resource cleanup currently relies on manual `close` calls. Error paths, early returns, and nested resources make leaks and double-closes likely. A `with` construct centralizes acquisition and guarantees release.

## 4. Goals

- Support `with` blocks for files, locks, transactions, and user resources.
- Guarantee cleanup on normal exit, failure, and early return.
- Reject use-after-close when statically detectable.
- Support multiple nested resources.
- Allow `async with` for suspending resources later.

## 5. Non-Goals

- Exception-style unwinding semantics.
- Implicit cleanup of arbitrary heap objects.
- Runtime finalizers as the primary mechanism.
- Resource pooling policies.

## 6. Target Users and Use Cases

- Developers working with files, sockets, locks, and transactions.
- Library authors exposing scoped resources.
- Runtime maintainers implementing cleanup.

## 7. Proposed Syntax

```kova
with file = File::open("data.txt")? {
    for line in file.lines() {
        println(line)
    }
}

with lock = mutex.lock() {
    counter += 1
}
```

## 8. Semantics

- `with` evaluates the acquire expression once and binds the resource.
- The body runs in a new scope.
- On exit, `close`/`release` runs exactly once, even on failure or early return.
- Nested `with` blocks release in reverse order.
- The resource binding is immutable unless declared `mut`.

## 9. Implementation Approach

- Add a `WithExpr` AST node with one or more bindings and a body.
- Sema require the resource type to implement `ContextManager` or `Drop`.
- Lower `with` to a block with a hidden guard object whose destructor releases.
- For failure/early return, ensure cleanup is on every exit edge.
- Provide a stdlib adapter for files and locks.

## 10. Compiler Changes

- Parser: parse `with name = expr { ... }` and comma-separated bindings.
- Sema: resolve the cleanup method and check borrow rules.
- HIR: introduce a scope guard and explicit cleanup edges.
- Codegen: emit cleanup before each return/failure branch and once at normal exit.
- Borrow checker: resource cannot escape the block by reference.

## 11. Runtime and Standard Library Changes

- Cleanup calls are ordinary function calls; no special runtime required if Drop exists.
- Async context managers require suspension-aware cleanup.
- Double-close must be prevented by state in the resource.

## 12. Diagnostics and Error Messages

- `E-WITH-TRAIT`: resource type does not implement ContextManager/Drop.
- `E-WITH-ESCAPE`: resource reference escapes the block.
- `E-WITH-UNUSED`: binding is never used (warning).
- `E-WITH-ASYNC`: `async with` used outside an async context.

## 13. Acceptance Criteria

- A file is closed after a normal `with` block.
- A file is closed when the body fails or returns early.
- Nested resources release in reverse order.
- A non-resource type is rejected.
- A resource reference cannot escape the block.

## 14. Test Coverage

- Parser tests for single and multiple bindings.
- Sema tests for trait requirements and escapes.
- Codegen tests for cleanup on every exit edge.
- Integration tests with files, locks, and nested blocks.
- Failure/early-return cleanup tests.

## 15. Migration and Compatibility

Additive. Manual close remains valid. A lint can suggest `with` for paired acquire/release calls.

## 16. Safety and Security

Cleanup must run exactly once. Panics or failures during cleanup must be handled deterministically. Resource escape must be rejected.

## 17. Performance Considerations

`with` should lower to direct cleanup calls with no heap allocation. Avoid dynamic dispatch when the resource type is static.

## 18. Risks and Mitigations

- Cleanup during failure can mask the original error.
- Async cleanup adds complexity.
- Borrow rules around resource escape are subtle.
- Double-close bugs in user implementations.

## 19. Rollout Plan

Start with synchronous `with` and static dispatch, then add async support and dynamic ContextManager objects.

## 20. Open Questions

- Should `with` use a trait or a built-in Drop?
- How are cleanup errors reported?
- Can multiple resources share one `with`?
