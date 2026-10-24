# PRD: Rust-Style Match Guards and Or-Patterns

## Priority and Implementation Order

- **Priority:** P2-09 (tier 2 of 4 — Fast ergonomics)
- **Tier rationale:** High value, low risk. Small parser/sema surface with few dependencies, done while the front end is stable.
- **Why this position:** Extends the matcher built in P1-05 while that code is still fresh; small incremental cost and it closes the most common ergonomic gap in `match`.
- **Must be implemented after:** P1-00, P1-04, P1-05
- **Unblocks:** no other PRD in this set (leaf feature)
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Add guard expressions and `|` or-patterns to match arms, enabling compact alternatives and condition-dependent matching without duplicating arms.

## 2. Status and Relationship to Existing Kova

Proposed for Kova v1.x. Extends existing match parser and exhaustiveness checker.

## 3. Problem Statement

Kova match arms cannot express alternatives or refined conditions. Users duplicate arm bodies or nest matches, which increases code size and the chance of inconsistent behavior.

## 4. Goals

- Support `pattern if condition => expr`.
- Support `p1 | p2 => expr`.
- Allow guards to reference pattern bindings.
- Require or-patterns to bind the same names/types.
- Account for guards in exhaustiveness.
- Preserve evaluation order and side effects.

## 5. Non-Goals

- Guard-dependent exhaustiveness proofs beyond documented cases.
- Pattern matching on arbitrary boolean expressions.
- Binding mode modifiers beyond normal ownership.
- Compile-time evaluation of guards.

## 6. Target Users and Use Cases

- Developers matching enums with conditions.
- Library authors writing concise dispatch logic.
- Compiler maintainers implementing pattern checking.

## 7. Proposed Syntax

```kova
match value {
    Some(x) if x > 0 => positive(x),
    Some(0) => zero(),
    None | Some(_) => fallback(),
}

match pair {
    (0, y) | (y, 0) => y,
    (x, y) => x + y,
}
```

## 8. Semantics

- Arms are tried top-to-bottom.
- A guard is evaluated only after its pattern matches.
- If a guard fails, matching continues with later arms.
- Or-patterns try alternatives left-to-right.
- All alternatives must bind the same names with compatible types.
- A guarded arm does not provide unconditional coverage for exhaustiveness.

## 9. Implementation Approach

- Extend the pattern AST with `OrPattern` and an optional guard.
- Parse `|` with pattern precedence and `if` guards.
- Sema unify bindings across alternatives and check guards are bool.
- Lower to nested tests and guard branches.
- Update exhaustiveness to treat guards as refutable.

## 10. Compiler Changes

- Parser: precedence for `|` versus `if`.
- Sema: binding consistency and type unification.
- HIR: lower or-patterns to alternative tests.
- Codegen: emit short-circuit tests and guard branches.
- Diagnostics: identify the failing alternative.

## 11. Runtime and Standard Library Changes

- No runtime changes.
- Guards may have side effects; document that they can run during matching.
- Pattern tests must not mutate scrutinees.

## 12. Diagnostics and Error Messages

- `E-MATCH-OR`: alternatives bind different names/types.
- `E-MATCH-GUARD`: guard is not bool.
- `E-MATCH-UNREACH`: unreachable arm after a catch-all.
- `E-MATCH-EXHAUST`: missing variant not covered by guarded arms.

## 13. Acceptance Criteria

- Or-pattern alternatives match correctly.
- A false guard falls through to later arms.
- Or-pattern bindings have consistent types.
- Exhaustiveness rejects coverage that relies only on guarded arms.
- Evaluation order is preserved.

## 14. Test Coverage

- Parser tests for or/guard syntax.
- Sema tests for binding unification and guards.
- Exhaustiveness tests with guards.
- Integration tests for enum and tuple matches.
- Negative tests for inconsistent bindings.

## 15. Migration and Compatibility

Additive. Existing match arms remain valid. Guards and or-patterns can be adopted incrementally.

## 16. Safety and Security

Guards must not observe uninitialized bindings. Side effects in guards must be documented and deterministic.

## 17. Performance Considerations

Compile or-patterns to short-circuit tests. Avoid duplicating guard evaluation.

## 18. Risks and Mitigations

- Guard side effects can surprise.
- Exhaustiveness with guards is subtle.
- Or-pattern binding unification can be complex.
- Pattern grammar ambiguity with `|` expressions.

## 19. Rollout Plan

Implement or-patterns first, then guards, then exhaustiveness integration.

## 20. Open Questions

- Can guards call arbitrary functions?
- Should or-patterns allow different binding modes?
- How are guard failures reported in diagnostics?
