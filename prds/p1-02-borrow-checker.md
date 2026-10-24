# PRD: Borrow Checker and Move Tracking

## Priority and Implementation Order

- **Priority:** P1-02 (tier 1 of 4 — Foundation)
- **Tier rationale:** Blocking substrate. Every later PRD lowers onto these; a change here invalidates later work.
- **Why this position:** Ownership and borrow rules define the semantics that closures, async tasks, GC pinning and value semantics must respect. Changing the borrow model after those features exist invalidates all of them, so it is the second foundation stone.
- **Must be implemented after:** nothing — this is an entry point of the plan
- **Unblocks:** P1-07, P3-04, P4-01, P4-09
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Track moves and borrows through scopes, reject use-after-move and conflicting borrows, and emit precise source-spanned diagnostics while preserving accepted ownership patterns.

## 2. Status and Relationship to Existing Kova

Implemented in Kova v1 at the documented scope. This PRD expands the analysis algorithm and acceptance matrix.

## 3. Problem Statement

Kova is ownership-aware. Without move tracking and borrow validation, programs can use moved values or violate aliasing invariants. The compiler must detect these and explain them clearly.

## 4. Goals

- Track moves of owned values.
- Detect use-after-move.
- Enforce one mutable or many shared borrows.
- Detect borrow-while-moved.
- Report source-spanned diagnostics.
- Preserve valid borrow patterns.

## 5. Non-Goals

- Full NLL/lifetime inference.
- Two-phase borrows.
- Complete lifetime elision.
- Runtime borrow checking.

## 6. Target Users and Use Cases

- Kova developers writing ownership-sensitive code.
- Compiler maintainers.
- Library authors documenting ownership.

## 7. Proposed Syntax

```kova
fn consume(s: String) { ... }

fn main() {
    let s = "hello"
    consume(s)
    println(s) // error: use after move
}
```

## 8. Semantics

- A move transfers ownership and invalidates the source.
- Shared borrows allow reads; mutable borrows are exclusive.
- A value cannot be borrowed while moved.
- Borrows end at their last use (documented scope).
- Copy types are not moved.
- Diagnostics identify the value and both locations.

## 9. Implementation Approach

- Build a control-flow graph per function.
- Track move/borrow state at each program point.
- Merge states at joins and report conflicts.
- Attach source spans to moves and borrows.
- Suppress cascades after the first error.

## 10. Compiler Changes

- Sema: ownership state and CFG traversal.
- Borrow checker: move/borrow lattice and diagnostics.
- HIR: explicit move/borrow markers.
- Codegen: no runtime checks for statically valid code.
- Tests: positive accepted patterns and negative errors.

## 11. Runtime and ABI Changes

- No runtime borrow checks in release builds.
- Debug builds may assert ownership invariants.
- Drop runs when an owner goes out of scope.

## 12. Diagnostics and Error Messages

- `E-BORROW-MOVE`: use after move.
- `E-BORROW-CONFLICT`: mutable/shared conflict.
- `E-BORROW-MOVED`: borrow while moved.
- `E-BORROW-ESCAPE`: borrow outlives owner.
- `W-BORROW-UNUSED`: unnecessary borrow.

## 13. Acceptance Criteria

- Use-after-move is diagnosed.
- Conflicting borrows are diagnosed.
- Borrow-while-moved is diagnosed.
- Valid shared/mutable patterns compile.
- Diagnostics point at both relevant spans.

## 14. Test Coverage

- CFG ownership tests.
- Positive borrow-pattern tests.
- Negative move/borrow tests.
- Integration tests with collections and closures.
- Diagnostic snapshot tests.

## 15. Migration and Compatibility

Implemented. Tightening rules requires an edition or lint stage.

## 16. Safety and Security

The analysis must be sound for all control-flow paths. Unsafe blocks must document the invariants they bypass.

## 17. Performance Considerations

Analysis is compile-time; avoid quadratic state merging where possible.

## 18. Risks and Mitigations

- False positives.
- CFG explosion.
- Lifetime precision gaps.
- Interaction with closures and async.

## 19. Rollout Plan

Maintain the accepted-pattern suite; add NLL-style precision only with edition gating.

## 20. Open Questions

- Should borrows end at last use or scope end?
- How are async borrows tracked?
- Can users opt out with unsafe?
