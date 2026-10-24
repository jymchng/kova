# PRD: Rust-Style Where Clauses

## Priority and Implementation Order

- **Priority:** P3-01 (tier 3 of 4 — Type-system depth)
- **Tier rationale:** Needs the P1 type system. Medium risk, mostly additive, unlocks the remaining ergonomics.
- **Why this position:** Surface syntax over the bound checker that P1-08 already provides; cheap to add and it makes the generic APIs used by later PRDs readable.
- **Must be implemented after:** P1-00, P1-03, P1-08
- **Unblocks:** P3-02
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Add `where` clauses for generic bounds, keeping complex constraints out of parameter lists and enabling readable, reusable generic APIs.

## 2. Status and Relationship to Existing Kova

Proposed for Kova v1.x. Parser and sema changes.

## 3. Problem Statement

Generic bounds inline in parameter lists become unreadable when there are several parameters and traits. Where clauses separate constraints from the signature and make error messages clearer.

## 4. Goals

- Support `where T: Trait + OtherTrait`.
- Support bounds on associated types and lifetimes.
- Allow multiple where predicates with commas.
- Preserve current inline bounds as sugar.
- Improve diagnostics for unsatisfied where predicates.
- Support where clauses on impls and traits.

## 5. Non-Goals

- Full higher-ranked trait bounds in v1.
- Constraint solving beyond existing trait resolution.
- Negative bounds.
- Type-level logic programming.

## 6. Target Users and Use Cases

- Library authors writing generic algorithms.
- Developers reading complex APIs.
- Compiler maintainers improving diagnostics.

## 7. Proposed Syntax

```kova
fn process[T, U](input: T, output: U) -> Result[U, Error]
where
    T: Read + Debug,
    U: Write + Clone,
{
    ...
}

impl[T] Display for Wrapper[T]
where
    T: Display,
{
    ...
}
```

## 8. Semantics

- Where predicates are checked at instantiation.
- They are equivalent to inline bounds.
- Multiple bounds may be combined with `+`.
- Where clauses may appear on functions, impls, traits, and methods.
- Unsatisfied predicates produce targeted diagnostics.
- Where clauses participate in trait selection.

## 9. Implementation Approach

- Extend generic declaration AST with a where-predicate list.
- Parse `where` after the signature and before the body.
- Normalize where predicates into the existing bound environment.
- Sema report each unsatisfied predicate separately.
- Codegen unaffected.

## 10. Compiler Changes

- Parser: where-clause grammar.
- Sema: predicate normalization and checking.
- Trait resolution: include where bounds.
- Diagnostics: point at the failing predicate.
- Formatting: preserve where-clause style.

## 11. Runtime and Standard Library Changes

- No runtime changes.

## 12. Diagnostics and Error Messages

- `E-WHERE-PARSE`: malformed where clause.
- `E-WHERE-UNKNOWN`: unknown type parameter.
- `E-WHERE-BOUND`: unsatisfied bound.
- `E-WHERE-DUP`: duplicate predicate.

## 13. Acceptance Criteria

- A function with a where clause compiles.
- Inline and where bounds are equivalent.
- Unsatisfied bounds are reported clearly.
- Where clauses work on impls.
- Multiple predicates are supported.

## 14. Test Coverage

- Parser tests for where syntax.
- Sema tests for normalization and diagnostics.
- Trait-resolution tests.
- Integration tests for generic algorithms.
- Negative tests for unsatisfied bounds.

## 15. Migration and Compatibility

Additive sugar. Existing inline bounds remain valid.

## 16. Safety and Security

Where clauses must not bypass trait coherence checks.

## 17. Performance Considerations

No runtime cost; trait selection is compile-time.

## 18. Risks and Mitigations

- Grammar ambiguity with block braces.
- Error messages may duplicate inline bounds.
- Where clauses on impls can be complex.
- Formatting churn.

## 19. Rollout Plan

Implement parsing and normalization first, then diagnostics, then impl/trait coverage.

## 20. Open Questions

- Should where clauses support lifetime bounds?
- How are duplicate predicates handled?
- Can where clauses appear before the return type?
