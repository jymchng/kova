# PRD: Python-Style Generators and Lazy Iteration

## Priority and Implementation Order

- **Priority:** P3-11 (tier 3 of 4 — Type-system depth)
- **Tier rationale:** Needs the P1 type system. Medium risk, mostly additive, unlocks the remaining ergonomics.
- **Why this position:** State-machine lowering over GC-managed frames, requiring closures, GC and the Iterator trait. Highest-risk item in this tier, so it is scheduled last within P3.
- **Must be implemented after:** P1-00, P1-07, P1-09, P3-02
- **Unblocks:** P4-01
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Add generator functions with `yield`, lazy iterator chaining, and deterministic cleanup so large or infinite sequences can be processed without materializing intermediate collections.

## 2. Status and Relationship to Existing Kova

Proposed for Kova v1.x. Requires state-machine lowering and an iterator protocol.

## 3. Problem Statement

Kova's collection APIs tend to materialize intermediate vectors. For large inputs, infinite sequences, or streaming IO this is wasteful. Generators express lazy production directly and compose into pipelines.

## 4. Goals

- Support `yield value` in generator functions.
- Infer an iterator return type.
- Allow `yield from` or delegation where documented.
- Support lazy `map`, `filter`, `take`, and `zip` chains.
- Run `finally`/Drop cleanup when a generator is abandoned.
- Reject `yield` outside a generator.

## 5. Non-Goals

- Bidirectional coroutine `send`/`throw`.
- Parallel generator execution.
- Unbounded buffering.
- Generator-based async syntax (separate from async/await).

## 6. Target Users and Use Cases

- Developers processing streams and large files.
- Library authors building iterator pipelines.
- Compiler maintainers implementing state machines.

## 7. Proposed Syntax

```kova
fn naturals() -> Iterator[i32] {
    let mut i = 0
    loop {
        yield i
        i += 1
    }
}

for n in naturals().take(5) {
    println(n)
}
```

## 8. Semantics

- A generator function returns an iterator when called; the body runs on first `next`.
- `yield` suspends and resumes at the next call.
- Generator locals live in a heap or stack state object.
- Dropping an iterator runs cleanup exactly once.
- Infinite generators are allowed; consumers must bound them.

## 9. Implementation Approach

- Add `yield` and `yield from` expressions.
- Sema mark the enclosing function as a generator and infer `Iterator[T]`.
- Lower generator bodies to a state machine with a resume index.
- Store locals and yield slots in a state struct.
- Reuse the existing iterator trait and for-loop lowering.

## 10. Compiler Changes

- Parser: parse `yield` and `yield from`.
- Sema: check yield types and generator context.
- HIR: transform generator body into a `next` method state machine.
- Codegen: emit state enum/struct and switch on resume point.
- Borrow checker: generator state follows normal ownership.

## 11. Runtime and Standard Library Changes

- Iterator protocol requires `next() -> Option[T]`.
- State objects are GC-managed or owned by the iterator handle.
- Cleanup must run when the iterator is dropped before completion.
- No thread-local generator stacks if state machines are used.

## 12. Diagnostics and Error Messages

- `E-GEN-CONTEXT`: `yield` outside a generator.
- `E-GEN-TYPE`: yielded value type mismatch.
- `E-GEN-INFINITE`: warning when an infinite generator is used without a bound.
- `E-GEN-CLEANUP`: cleanup cannot be guaranteed.

## 13. Acceptance Criteria

- A finite generator yields the expected sequence.
- An infinite generator works with `take`.
- Generator locals survive across yields.
- Dropping a partially consumed generator runs cleanup.
- `yield` outside a generator is rejected.

## 14. Test Coverage

- Parser tests for yield forms.
- Sema tests for generator inference.
- State-machine codegen tests.
- Integration tests for finite/infinite/pipeline cases.
- Cleanup and drop tests.

## 15. Migration and Compatibility

Additive. Existing loops and iterators remain valid. Generators can be introduced alongside eager collection APIs.

## 16. Safety and Security

State machines must not expose uninitialized locals across yields. Cleanup must run on all drop paths.

## 17. Performance Considerations

Avoid heap allocation for small generators when escape analysis allows. Pipelines should fuse where possible. Lazy iteration should not allocate per element unnecessarily.

## 18. Risks and Mitigations

- State-machine lowering is complex.
- Infinite generators can hang programs.
- Drop/cleanup semantics are easy to get wrong.
- Debugging suspended generators is harder.

## 19. Rollout Plan

Implement finite generators first, then `yield from`, then iterator adapters, then cleanup edge cases.

## 20. Open Questions

- Should generators use `Iterator` or a separate `Generator` trait?
- Can generators be async?
- How are generator state objects allocated?
