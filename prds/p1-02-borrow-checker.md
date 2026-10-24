# PRD: Borrow Checker and Move Tracking

## Priority and Implementation Order

- **Priority:** P1-02 (tier 1 of 4 — Foundation)
- **Tier rationale:** Blocking substrate. Every later PRD lowers onto these; a change here invalidates later work.
- **Why this position:** Ownership and borrow rules define the semantics that closures, async tasks, GC pinning and value semantics must respect. Changing the borrow model after those features exist invalidates all of them, so it is the second foundation stone.
- **Must be implemented after:** P1-00
- **Unblocks:** P1-07, P3-04, P4-01, P4-09
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Track moves and borrows through scopes, reject use-after-move and conflicting borrows, and emit precise source-spanned diagnostics while preserving accepted ownership patterns.

## 2. Status and Relationship to Existing Kova

Implemented in Kova v1. Landed in the commit `verify(p1-02): borrow checker
hardening`. This PRD expands the analysis algorithm and acceptance matrix.

**What was audited, criterion by criterion (§13):**

| Criterion | Implementation | Proof |
| --- | --- | --- |
| Use-after-move is diagnosed | `useVar` reports `E-BORROW-MOVE` when the state is moved | `test_borrow_use_after_move`, `TestBorrowUseAfterMove`, `TestBorrowUseAfterMovePointsAtBothSpans` |
| Conflicting borrows are diagnosed | `borrowShared`/`borrowMut` enforce one-mutable-OR-many-shared, and a move or use that overlaps a borrow reports `E-BORROW-CONFLICT` | `test_borrow_shared_while_mut`, `test_borrow_mut_while_shared`, `test_borrow_double_mut`, `test_borrow_move_while_borrowed`, `TestBorrowMutWhileShared`, `TestBorrowSharedWhileMut`, `TestBorrowDoubleMut`, `TestBorrowMoveWhileBorrowed` |
| Borrow-while-moved is diagnosed | `borrowShared`/`borrowMut` report `E-BORROW-MOVED` when the state is moved | **newly tested**: `test_borrow_while_moved`, `test_borrow_while_moved_mut`, `TestBorrowWhileMovedPointsAtBothSpans` |
| Valid shared/mutable patterns compile | many shared borrows and a single mutable borrow are accepted; a borrow now ends with the scope that created it | `test_borrow_multiple_shared_ok`, `test_borrow_single_mut_ok`, `test_borrow_copy_not_moved`, `test_borrow_reassign_after_move`, **newly tested**: `test_borrow_scope_release_ok`, `test_borrow_mut_scope_release_ok`, `TestBorrowScopeExitReleasesBorrow`, `test_borrow_branch_else_ok` |
| Diagnostics point at both relevant spans | `Diagnostic.Related`/`RelatedNote` plus `Bag.ErrorRelated` render the second location with its own source line and caret | `TestBorrowUseAfterMovePointsAtBothSpans`, `TestBorrowWhileMovedPointsAtBothSpans` |

**Gaps found and what was done about them:**

1. **Criterion 5 was not met at all.** Every borrow diagnostic carried a single
   span and no second location, so "use of moved value" never said where the
   value was moved — §8 asks diagnostics to identify the value *and both
   locations*. FIXED: `Diagnostic` gained `Related`/`RelatedNote`, `Bag` gained
   `ErrorRelated`, the renderer gained a second snippet block (refactored into
   `renderSnippet`), and the checker now records `moveSite`/`borrowSite` so
   `E-BORROW-MOVE`, `E-BORROW-MOVED` and `E-BORROW-CONFLICT` (use of a mutably
   borrowed value) point at the move or borrow that caused them.
2. **A borrow never ended, so criterion 4 failed for a scoped borrow.**
   `popScope` released nothing and `releaseBorrowShared`/`releaseBorrowMut`
   were defined but never called, so a borrow lasted until the end of the
   function: `{ let r = &p; }` followed by `&mut p` was rejected even though no
   borrow was live. FIXED: a reference variable now records what it borrows
   (`borrowOf`) and `popScope` releases exactly the borrows its scope created.
   Verified against a binary built from the previous commit: before, both
   `test_borrow_scope_release_ok` and `test_borrow_mut_scope_release_ok` failed
   with `E-BORROW-CONFLICT`; after, both compile and run.
3. **The else arm inherited the then arm's state**, so a valid `if`/`else` was
   rejected: if the then arm moved a value, a use in the else arm was reported
   as a use-after-move. §9 asks for states to be merged at joins. FIXED: the
   two arms are now checked from the same pre-branch snapshot and their states
   are merged afterwards (a value moved on either path counts as moved, the
   conservative direction). Match arms get the same treatment. Proven by
   `test_borrow_branch_else_ok` (accepted) and `test_borrow_branch_maybe_moved`
   (still rejected, because the use is reachable on the path where the value is
   gone).
4. **Criterion 3 had no test at all.** The behaviour worked — `&p` after
   `let q = p` reported the borrow — but nothing pinned it. NEWLY TESTED by the
   two `test_borrow_while_moved*` fixtures and the Go test above.
5. **One mistake produced two errors.** Taking `&p` of a moved `p` reported both
   `use of moved value` and `cannot borrow ... because it was moved`, which §9
   asks to suppress. FIXED: a reference to a plain variable is judged by the
   borrow itself rather than by a preceding `useVar` check.
6. **§12's five names did not exist.** The compiler emitted twelve anonymous
   numeric codes (`E-BORROW-001` … `E-BORROW-012`). FIXED: renamed to
   `E-BORROW-MOVE`, `E-BORROW-MOVED` and `E-BORROW-CONFLICT`; the nine numeric
   codes collapse onto these three because each group is one condition with
   several call sites (the same collapsing §12 itself implies). Seven fixtures
   were migrated with the message text untouched, so the rename was
   identity-only.

**Deviations, recorded rather than left silent:**

- `E-BORROW-ESCAPE` and `W-BORROW-UNUSED` are named by §12 but are not
  implemented and not registered. A borrow that outlives its owner needs the
  lifetime inference §5 lists as a non-goal, and an unnecessary borrow needs
  last-use tracking. Registering either without an emit site would fail the
  `W-DIAG-UNUSED` invariant p1-00 enforces, so neither exists.
- **Borrows end at scope exit, not at last use.** This is the documented scope
  §8 hedges on. `let r = &p; use(r); let s = &mut p` is still rejected because
  `r`'s scope has not ended. Last-use release is the NLL refinement §5 rules
  out; the README states the rule as it is.
- **Definite initialisation keeps three numeric codes.** `E-BORROW-002` (borrow
  uninitialised, shared), `E-BORROW-005` (borrow uninitialised, mutable) and
  `E-BORROW-012` (use of a possibly-uninitialised value) diagnose a condition
  §12 does not name, so they were not folded into a condition they are not.
  `E-CONST-001/002/004/005/006` already sets this precedent.
- **The analysis is a linear walk, not a real CFG.** §9 describes building a
  control-flow graph per function; the implementation walks the HIR in source
  order, which agrees with a CFG for straight-line code, `if`/`else` and match
  (now that arms are merged) but not for loops or `break`/`continue` paths. A
  loop body is checked once, and a move inside it is treated as having happened
  after it. Making this a real dataflow analysis is a rewrite, which this PRD
  change was explicitly scoped out of.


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
