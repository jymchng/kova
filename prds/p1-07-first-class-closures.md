# PRD: First-Class Closures and Callable Traits

## Priority and Implementation Order

- **Priority:** P1-07 (tier 1 of 4 — Foundation)
- **Tier rationale:** Blocking substrate. Every later PRD lowers onto these; a change here invalidates later work.
- **Why this position:** Closures are a lowering prerequisite for decorators, generators, async tasks, live variables and open-world dispatch. They must exist, with defined capture semantics, before any of those PRDs can be parsed.
- **Must be implemented after:** P1-00, P1-02, P1-03
- **Unblocks:** P3-04, P3-10, P3-11, P4-01, P4-05
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Support non-capturing and capturing closures, block bodies, move semantics, closures as arguments/returns, async closures, and callable trait objects.

## 2. Status and Relationship to Existing Kova

Implemented in Kova v1. This PRD expands the closure ABI, capture analysis, and acceptance contract.

## 3. Problem Statement

Functional and asynchronous programs need callable values. Kova must type-check, lower, and own closures consistently across expression bodies, captures, coercion, and async state machines.

## 4. Goals

- Support closure syntax with inferred/declared parameter and return types.
- Support block bodies and closure-local `return`.
- Support captures and `move`.
- Return capturing closures from functions.
- Support async closures.
- Support `Fn`, `FnMut`, `FnOnce` trait objects.

## 5. Non-Goals

- Full closure inlining.
- Unrestricted higher-order specialization.
- Runtime reflection over captures.
- Automatic clone of captured values.

## 6. Target Users and Use Cases

- Developers using higher-order functions and callbacks.
- Library authors implementing combinators.
- Compiler maintainers extending codegen.

## 7. Proposed Syntax

```kova
fn make_adder(offset: i32) -> fn(i32) -> i32 {
    return move |x: i32| x + offset
}

let add10 = make_adder(10)
println(add10(32))
```

## 8. Semantics

- A closure captures variables used in its body.
- `move` captures by value; default captures by reference where possible.
- A closure that mutates captures is `FnMut`; one that consumes is `FnOnce`.
- A capturing closure is represented as a fat pointer (code + environment).
- Coercion to a plain fn pointer uses a per-site thunk and global environment.
- Async closures lower to state machines.

## 9. Implementation Approach

- Parse closure expressions and capture modifiers.
- Sema compute captures and infer call trait.
- Allocate environment structs through the GC.
- Lower calls through a function pointer plus environment pointer.
- Generate coercion thunks for fn-pointer contexts.

## 10. Compiler Changes

- Parser: closure params, return annotation, block/expression bodies.
- Sema: capture analysis, trait inference, coercion checks.
- Codegen: environment layout, call shims, fat pointers.
- Async: closure state machine lowering.
- Diagnostics: capture/move/borrow errors.

## 11. Runtime and ABI Changes

- Environment structs are GC-managed.
- Fat pointers hold code and env pointers.
- Async closures use heap state machines.

## 12. Diagnostics and Error Messages

- `E-CLOSURE-CAPTURE`: invalid capture.
- `E-CLOSURE-MOVE`: use after move.
- `E-CLOSURE-TRAIT`: call trait mismatch.
- `E-CLOSURE-COERCE`: invalid fn-pointer coercion.
- `E-CLOSURE-ASYNC`: async closure in sync context.

## 13. Acceptance Criteria

- Expression and block closures run.
- Capturing closures return and execute.
- `move` closures own captures.
- `dyn Fn` dispatch works.
- Async closures work in documented cases.

## 14. Test Coverage

- Parser tests for closure forms.
- Sema capture and trait tests.
- Codegen environment/fat-pointer tests.
- Integration tests for returns, captures, dyn Fn.
- Async closure tests.

## 15. Migration and Compatibility

Implemented. New capture rules must remain backward compatible or be edition-gated.

## 16. Safety and Security

Captured references must not outlive their source. `move` must transfer ownership exactly once.

## 17. Performance Considerations

Capture only used variables. Inline non-escaping closures where possible.

## 18. Risks and Mitigations

- Capture analysis complexity.
- Per-site coercion limitations.
- Async state-machine bugs.
- Fat-pointer overhead.

## 19. Rollout Plan

Maintain existing closure tests; add new closure forms only with capture and ABI tests.

## 20. Open Questions

- Should capture modes be per-variable?
- Can closures be const?
- How are closure environments traced by GC?
