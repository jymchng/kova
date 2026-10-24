# PRD: Rust-Style Closure Capture Modes

## Priority and Implementation Order

- **Priority:** P3-04 (tier 3 of 4 — Type-system depth)
- **Tier rationale:** Needs the P1 type system. Medium risk, mostly additive, unlocks the remaining ergonomics.
- **Why this position:** Refines closure lowering after closures have real users. This is a codegen and borrowck refinement, not new surface area, so it follows P1-07 feedback.
- **Must be implemented after:** P1-00, P1-02, P1-07
- **Unblocks:** no other PRD in this set (leaf feature)
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Make closure capture modes explicit and predictable, including `move`, by-reference, and mutable capture, with compiler analysis for ownership and escape.

## 2. Status and Relationship to Existing Kova

Proposed for Kova v1.x. Extends existing closure sema and codegen.

## 3. Problem Statement

Closure capture is currently implicit. Users can accidentally move values, hold references too long, or mutate captured state unexpectedly. Explicit modes make intent clear and improve error messages.

## 4. Goals

- Support `move` closures and default by-reference capture.
- Support explicit mutable capture where documented.
- Analyze captures individually per variable.
- Reject captures that outlive borrowed data.
- Allow `move` to transfer ownership into async blocks.
- Preserve closure call traits (`Fn`, `FnMut`, `FnOnce`).

## 5. Non-Goals

- Full Rust capture precision for every field in v1.
- Implicit cloning of captured values.
- Dynamic capture mode selection at runtime.
- Closures that capture raw pointers without unsafe.

## 6. Target Users and Use Cases

- Developers writing callbacks and async blocks.
- Library authors returning closures.
- Compiler maintainers implementing capture analysis.

## 7. Proposed Syntax

```kova
let mut count = 0
let mut inc = move || { count += 1; count }
let read = || count
let mut mutate = move || { count += 10 }

async move {
    use_value(count).await
}
```

## 8. Semantics

- By default, closures capture by shared borrow when possible.
- `move` captures by value.
- A closure that mutates a capture is `FnMut`; one that consumes is `FnOnce`.
- Captures are computed per variable, not per closure wholesale in v1.
- A closure cannot outlive a borrow it captures.
- `move` async blocks own their captures across await points.

## 9. Implementation Approach

- Extend closure parsing with capture-mode modifiers.
- Sema perform capture analysis over the closure body.
- Infer `Fn`/`FnMut`/`FnOnce` from usage.
- Lower captures to an environment struct with fields per variable.
- Enforce move/borrow rules at closure creation and call sites.

## 10. Compiler Changes

- Parser: `move` and mutable-capture syntax.
- Sema: capture set, mode, and trait inference.
- Borrow checker: lifetime and mutation checks.
- Codegen: environment layout and call shims.
- Diagnostics: identify the captured variable and mode conflict.

## 11. Runtime and Standard Library Changes

- No special runtime if environments are ordinary structs.
- Async move blocks store captured values in state machines.
- Drop order follows environment field order.

## 12. Diagnostics and Error Messages

- `E-CLOSURE-MOVE`: use of a moved capture.
- `E-CLOSURE-BORROW`: closure outlives captured borrow.
- `E-CLOSURE-MUT`: mutation through a shared capture.
- `E-CLOSURE-TRAIT`: closure does not implement the required call trait.

## 13. Acceptance Criteria

- A by-reference closure observes mutations made before the call.
- A `move` closure owns its captures.
- A mutating closure is inferred as `FnMut`.
- Escaping a borrowed capture is rejected.
- Async `move` captures survive await points.

## 14. Test Coverage

- Parser tests for capture modifiers.
- Sema tests for capture sets and traits.
- Borrow-checker tests for escapes.
- Integration tests for callbacks and async captures.
- Negative tests for move/borrow errors.

## 15. Migration and Compatibility

Additive. Existing closures keep their current inferred behavior. `move` is opt-in.

## 16. Safety and Security

Capture analysis must be sound for all escape paths. Async state machines must not retain dangling references.

## 17. Performance Considerations

Capture only what is used. Avoid cloning when a borrow suffices. Environment layout should be compact.

## 18. Risks and Mitigations

- Capture analysis is complex.
- Trait inference can be surprising.
- Async move semantics interact with cancellation.
- Error messages may be noisy.

## 19. Rollout Plan

Implement move closures first, then per-variable capture analysis, then async move integration.

## 20. Open Questions

- Should capture modes be per variable or per closure?
- How does `move` interact with Copy types?
- Can closures capture fields individually?
