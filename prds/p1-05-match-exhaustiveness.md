# PRD: Match Exhaustiveness and Reachability

## Priority and Implementation Order

- **Priority:** P1-05 (tier 1 of 4 — Foundation)
- **Tier rationale:** Blocking substrate. Every later PRD lowers onto these; a change here invalidates later work.
- **Why this position:** Exhaustiveness is what makes payload enums safe to refactor. Shipping enums without it leaves silent runtime holes, and every later PRD that adds variants (errors, effects, evolution) depends on the checker.
- **Must be implemented after:** P1-00, P1-04
- **Unblocks:** P2-07, P2-09, P4-03, P4-08
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Guarantee that matches over finite types cover every variant, diagnose unreachable arms, and ensure non-exhaustive matches cannot produce uninitialized values.

## 2. Status and Relationship to Existing Kova

Implemented in Kova v1. This PRD expands the formal contract, implementation algorithm, and acceptance matrix.

## 3. Problem Statement

A non-exhaustive match can fall through and produce arbitrary values. Kova must require coverage for enums, Option, and Result while allowing guards and catch-alls where appropriate.

## 4. Goals

- Reject non-exhaustive matches over finite scrutinees.
- Name missing variants in diagnostics.
- Diagnose unreachable arms after catch-alls or duplicates.
- Treat guarded arms as refutable.
- Support wildcard and binding catch-alls.
- Trap safely if a runtime match cannot select an arm.

## 5. Non-Goals

- Full totality for integers or strings.
- Exhaustiveness over arbitrary predicates.
- SMT-based reasoning.
- Warnings for unreachable guards.

## 6. Target Users and Use Cases

- Developers matching enums/Option/Result.
- Compiler maintainers ensuring codegen has a value.
- Library authors relying on stable diagnostics.

## 7. Proposed Syntax

```kova
enum Color { Red, Green, Blue }

fn name(c: Color) -> String {
    match c {
        Color::Red => "red",
        Color::Green => "green",
    }
} // error: missing Color::Blue
```

## 8. Semantics

- A finite scrutinee has a known set of constructors.
- A wildcard or binding catches all remaining values.
- Guards do not count as unconditional coverage.
- An arm after an unconditional catch-all is unreachable.
- Duplicate constructor patterns are unreachable.
- If a match has errors already, exhaustiveness diagnostics are suppressed to avoid cascades.

## 9. Implementation Approach

- Compute the constructor set for finite types.
- Walk arms and mark covered constructors.
- Track wildcard coverage separately from guarded coverage.
- Report missing constructors by name.
- During codegen, emit an unreachable/trap default for non-exhaustive cases.

## 10. Compiler Changes

- Sema: finite-type classification and coverage analysis.
- Pattern visitor: collect constructors, wildcards, bindings, guards.
- Diagnostics: deterministic missing-variant ordering.
- Codegen: exhaustive switch plus trap default.
- Tests: matrix of nested and guarded patterns.

## 11. Runtime and ABI Changes

- No runtime for exhaustive matches.
- The trap default prevents undefined values if analysis is bypassed.
- Debug builds may report the unmatched value.

## 12. Diagnostics and Error Messages

- `E-MATCH-MISSING`: missing variants listed.
- `W-MATCH-UNREACH`: unreachable arm.
- `W-MATCH-DUP`: duplicate pattern.
- `E-MATCH-GUARD`: guard is not bool.
- `E-MATCH-OPEN`: non-finite type requires a catch-all.

## 13. Acceptance Criteria

- A missing enum variant fails compilation.
- A wildcard makes the match exhaustive.
- An arm after a catch-all is flagged unreachable.
- Guarded arms do not satisfy exhaustiveness alone.
- Runtime cannot fall through silently.

## 14. Test Coverage

- Sema tests for enum/Option/Result coverage.
- Nested-pattern exhaustiveness tests.
- Guard and catch-all tests.
- Codegen trap-default tests.
- Diagnostic snapshot tests.

## 15. Migration and Compatibility

Implemented. New variants added to an enum intentionally break exhaustive downstream matches; this is the desired compatibility signal.

## 16. Safety and Security

Exhaustiveness analysis must be sound for the runtime layout. Trap defaults must be emitted even if analysis is incomplete.

## 17. Performance Considerations

Coverage analysis is compile-time. Generated switches should be dense where possible.

## 18. Risks and Mitigations

- Nested patterns complicate coverage.
- Guards can make analysis conservative.
- Open enums need a catch-all.
- Diagnostics order must stay deterministic.

## 19. Rollout Plan

Maintain the existing negative suite; extend coverage when new pattern forms are added.

## 20. Open Questions

- Should open enums require a wildcard?
- How should guards affect reachability warnings?
- Should integer ranges get limited exhaustiveness?
