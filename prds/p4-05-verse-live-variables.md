# PRD: Verse-Inspired Live Variables and Reactive Dependencies

## Priority and Implementation Order

- **Priority:** P4-05 (tier 4 of 4 — Advanced and experimental)
- **Tier rationale:** Runtime, ABI or semantic rework. High risk and long horizon; sequenced by dependency, not by appeal.
- **Why this position:** Observes writes to variables inside the final block, closure and async lowering, and it must agree with the effect annotations that P4-04 infers (a live binding is itself an observable effect).
- **Must be implemented after:** P1-00, P1-07, P2-06, P4-01, P4-04
- **Unblocks:** no other PRD in this set (leaf feature)
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Add live variables whose values automatically recompute when dependencies change, enabling reactive UI, game state, and derived values without manual observer code.

## 2. Status and Relationship to Existing Kova

Proposed for Kova v1.x. This is a significant runtime and sema feature; an initial read-only subset is recommended.

## 3. Problem Statement

Keeping derived state in sync currently requires explicit assignments, callbacks, or observer registries. These are error-prone: updates can be missed, dependency graphs become implicit, and tearing occurs when several related values change.

## 4. Goals

- Allow `live` declarations and `set live` assignments.
- Track reads performed while evaluating a live expression.
- Recompute dependents when any dependency changes.
- Support immutable and mutable live variables.
- Provide deterministic update ordering and cycle detection.
- Expose introspection for debugging dependency graphs.

## 5. Non-Goals

- Distributed reactive graphs across processes.
- Automatic persistence of live variables.
- Speculative recomputation on untrusted threads.
- Replacing all mutable state with reactive state.

## 6. Target Users and Use Cases

- UI and game developers synchronizing derived state.
- Application developers building dashboards and reactive pipelines.
- Library authors exposing computed properties.

## 7. Verse Semantics to Adopt

- A live variable recomputes when anything read while evaluating its guard changes.
- Forms include `var live X = Exp`, `set live X = Exp`, and immutable `live X = Exp`.
- Dependencies are tracked dynamically, not declared manually.
- Live variables underpin `await`, `upon`, and `when` in Verse.
- Update ordering must be deterministic and cycles must be rejected.

## 8. Proposed Kova Syntax and Example

```kova
var health: i32 = 100
var max_health: i32 = 100
live health_ratio: f64 = health as f64 / max_health as f64

fn damage(n: i32) {
    health -= n
    // health_ratio updates automatically
}
```

## 9. Language and Compiler Requirements

- Parser must support `live` in declarations and `set live` assignments.
- Sema must infer the dependency set of a live expression.
- Sema must detect cycles and reject writes to immutable live variables.
- Borrow checking must prevent mutation during evaluation.
- Codegen must emit dependency registration and invalidation calls.
- Live expressions must compose with generics and closures.

## 10. Runtime and ABI Requirements

- Runtime must maintain a dependency graph with stable node IDs.
- Updates must be batched and ordered deterministically.
- Evaluation must be re-entrant-safe or explicitly reject re-entrancy.
- GC must trace live-variable nodes and dependency edges.
- Debug builds should expose graph snapshots.

## 11. Diagnostics and Error Messages

- `E-LIVE-CYCLE`: dependency cycle detected.
- `E-LIVE-IMMUTABLE`: assignment to an immutable live variable.
- `E-LIVE-BORROW`: mutable borrow conflicts with live evaluation.
- `E-LIVE-ESCAPE`: live expression captures a value that does not outlive it.

## 12. Acceptance Criteria

- A live variable updates after a dependency changes.
- Chained live variables update in dependency order.
- Cycles are rejected at compile time or first evaluation.
- Immutable live variables reject assignment.
- Existing mutable variables are unaffected.

## 13. Test Coverage

- Sema tests for dependency inference and cycles.
- Runtime tests for update ordering and batching.
- Integration tests for derived game/UI state.
- Stress tests with large dependency graphs.
- Negative tests for borrow and escape errors.

## 14. Migration and Compatibility

Live variables are opt-in. Existing code continues to use ordinary mutation. Provide a lint that suggests `live` for manually synchronized derived fields.

## 15. Safety and Security

Evaluation must not observe partially updated graphs. Mutation of a dependency during evaluation must be rejected or queued deterministically.

## 16. Performance Considerations

Dependency tracking should be cheap on reads. Updates should be batched to avoid repeated recomputation. Graph memory must be reclaimable.

## 17. Risks and Mitigations

- Dynamic dependency tracking can create surprising update sets.
- Re-entrant updates can cause infinite loops.
- Debugging reactive graphs is harder than tracing assignments.
- GC integration adds complexity.

## 18. Rollout Plan

Start with immutable live variables and acyclic graphs. Add mutable live variables and batching after the runtime stabilizes. Defer `upon`/`when` integration.

## 19. Open Questions

- Should cycles be compile-time errors or runtime errors?
- How are live variables observed across modules?
- What is the update order for siblings?
