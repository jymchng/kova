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

**Status: implemented** (`feat(p2-09)`), with the deviations recorded in
[section 21](#21-deviations-recorded-at-implementation). Extends the existing
match parser and exhaustiveness checker: guards arrived with the matcher
(P1-05, `E-MATCH-004` for a non-`bool` guard) and or-patterns with the
structural pattern work (P2-07, including the binding-unification rule and its
`E-PAT-OR`). What this PRD owns is their *language surface* as one documented
feature — the precedence of `|` against the guard's `if`, the wildcard rule that
decides whether an alternative binds anything at all, guards as refutable
coverage in the exhaustiveness pass, and the audit that every acceptance
criterion in section 13 is pinned by a test rather than assumed.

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

## 21. Deviations Recorded at Implementation

The language surface of this PRD was already in place when it was implemented:
guards arrived with the matcher (P1-05) and or-patterns with the structural
pattern work (P2-07), and both are documented in the README ("Match guards",
"Sequence patterns and or-patterns"). What this PRD contributed is the audit
that says so, the one defect that audit found, and the tests that hold the
surface still. Each acceptance criterion of section 13 was checked against the
compiler, not assumed:

| Section 13 criterion | Where it is pinned |
| --- | --- |
| Or-pattern alternatives match correctly | `tests/integration/test_match_or_patterns.kova`, `test_match_or_wildcards.kova` |
| A false guard falls through to later arms | `tests/integration/test_match_guards.kova`, `test_match_guards_unmatched.kova` |
| Or-pattern bindings have consistent types | `pkg/sema/checker_pattern_structural_test.go` (`E-PAT-OR`), `tests/integration/test_match_or_divergent_bindings.kova` |
| Exhaustiveness rejects coverage that relies only on guarded arms | `pkg/sema/checker_exhaustive_test.go` ("a guarded arm does not count as coverage, neither variant is covered"), plus `tests/integration/test_match_guards_unmatched.kova`, where a guarded chain that no value satisfies is non-exhaustive and traps instead of taking an arm |
| Evaluation order is preserved | `pkg/sema/checker_match_guard_test.go`, `tests/integration/test_match_guards.kova`, `test_match_guard_order.kova` (guards run once, only after their pattern matched, in arm order, and read the binding an or-pattern alternative wrote) and `test_match_or_patterns.kova` (alternatives tried left to right) |

The deviations:

1. **The diagnostics of section 12 are owned by earlier PRDs, and keep their
   codes.** `E-MATCH-OR` is `E-PAT-OR` (introduced by P2-07, which owns the
   binding-unification rule), `E-MATCH-GUARD` is `E-MATCH-004` (P1-05),
   `E-MATCH-UNREACH` is `W-MATCH-001` and `E-MATCH-EXHAUST` is `E-MATCH-003`
   (both P1-05). No new code was added: a condition that already has a code
   keeps it, so program output does not change because a PRD arrived later.

2. **A guarded arm is treated as refutable coverage, not as an error site.**
   Section 8 says a guarded arm does not provide unconditional coverage. That is
   implemented as *not counting* the arm's variants as covered (so a match whose
   variants are all guarded is `E-MATCH-003` naming the missing variant), not as
   a separate "guard-dependent" diagnostic. The result is one message per
   missing variant rather than one per guarded arm.

3. **`_` inside an alternative was a binding, and that made section 7's own
   example fail.** The wildcard is lexed as an identifier, and the parser left
   `ast.IdentPattern.IsWild` unset, so sema defined a local named `_` and
   recorded it as a *binding*. The alternatives of an or-pattern are compared as
   binding sets, so

   ```kova
   None | Some(_) => fallback()   // section 7's first example
   ```

   was rejected with `E-PAT-OR` for binding `_` on one side only, and the same
   happened to `(0, _) | (_, 0)`. The parser now marks `_` wild at every nesting
   depth, which is what the AST field was for; sema, the hygiene walker in
   `pkg/meta` and the binding comparison then agree that a wildcard binds
   nothing. The regression is pinned three ways: a parser test on the AST flag
   (`pkg/parser/parser_wild_pattern_test.go`), a sema test on the binding sets
   (`pkg/sema/checker_match_or_wildcard_test.go`), and an end-to-end fixture
   (`tests/integration/test_match_or_wildcards.kova`). Note that the negative
   case still fires: `None | Some(x)` remains `E-PAT-OR`.

4. **Guards may call functions, and may have side effects.** Section 20 leaves
   this open; the answer implemented is yes, a guard is an ordinary `bool`
   expression, evaluated once, only after its pattern matched, in arm order, and
   never for an arm whose pattern failed. Section 16's "guards must not observe
   uninitialized bindings" holds because the bindings are written by the pattern
   test that precedes the guard in the emitted code. The order itself is pinned
   by `tests/integration/test_match_guard_order.kova`, whose guards print their
   own tags: the expected output *is* the evaluation order, so an eager guard or
   a guard run for an arm whose pattern failed changes it.

5. **Pattern grammar: `|` binds tighter than the guard's `if`.** `p1 | p2 if c`
   is a guard over the whole or-pattern, never an or-pattern whose second
   alternative carries the guard. This is section 10's precedence question,
   answered the way Rust and OCaml spell it, and the only reading under which
   `if` can follow a pattern at all.
