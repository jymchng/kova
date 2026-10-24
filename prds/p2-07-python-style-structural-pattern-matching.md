# PRD: Python-Style Structural Pattern Matching

## Priority and Implementation Order

- **Priority:** P2-07 (tier 2 of 4 — Fast ergonomics)
- **Tier rationale:** High value, low risk. Small parser/sema surface with few dependencies, done while the front end is stable.
- **Why this position:** Natural follow-on to payload enums, exhaustiveness and destructuring: it reuses the matcher and the unpack lowering already built in P1 and P2.
- **Must be implemented after:** P1-00, P1-04, P1-05, P2-05
- **Unblocks:** no other PRD in this set (leaf feature)
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Add structural `match`/`case` patterns with destructuring, guards, OR patterns, and binding, complementing existing enum matching with shape-based matching over structs, tuples, and collections.

## 2. Status and Relationship to Existing Kova

Proposed for Kova v1.x. Extends the existing match parser and exhaustiveness checker.

## 3. Problem Statement

Kova can match enum variants, but destructuring nested structs/tuples and matching ad-hoc shapes requires nested matches and temporary bindings. Structural patterns make these cases direct and readable.

## 4. Goals

- Support `match value { pattern => expr }` with struct, tuple, array, and literal patterns.
- Bind fields and elements by name or position.
- Support guards `if cond`.
- Support OR patterns `p1 | p2`.
- Support rest patterns `..rest`.
- Integrate with exhaustiveness where the shape is finite.

## 5. Non-Goals

- Full Python class-pattern `__match_args__` protocol.
- Arbitrary predicate patterns.
- Pattern matching on unbounded integer ranges.
- Runtime reflection-based matching.

## 6. Target Users and Use Cases

- Developers destructuring nested data.
- Library authors writing parsers and interpreters.
- Compiler maintainers extending pattern checking.

## 7. Proposed Syntax

```kova
match response {
    HttpResponse { status: 200, body } => parse(body),
    HttpResponse { status: 404 } => None,
    HttpResponse { status, .. } if status >= 500 => retry(),
    _ => None,
}

match pair {
    (0, y) | (y, 0) => y,
    (x, y) => x + y,
}
```

## 8. Semantics

- Patterns are tried top-to-bottom.
- Bindings introduced by a pattern are in scope only in that arm.
- A guard may reference bindings from its pattern.
- OR patterns must bind the same names with the same types.
- Rest patterns collect remaining elements into a slice or tuple.
- Non-exhaustive matches over finite types are rejected.

## 9. Implementation Approach

- Add `MatchExpr`, `CaseArm`, and a pattern AST hierarchy.
- Parse struct/tuple/array/literal/rest/or patterns.
- Sema resolve field names and bind types.
- Compile to decision trees or sequential tests.
- Reuse exhaustiveness machinery for finite shapes.

## 10. Compiler Changes

- Parser: pattern grammar with precedence for `|` and `if`.
- Sema: binding scope, duplicate binding checks, type compatibility.
- HIR: lower patterns to tests and projections.
- Codegen: emit field loads, tag checks, and length checks.
- Diagnostics: source spans for each pattern.

## 11. Runtime and Standard Library Changes

- No new runtime for struct/tuple patterns.
- Array rest patterns may need length checks.
- Guards may fail or execute side effects; document evaluation order.

## 12. Diagnostics and Error Messages

- `E-PAT-FIELD`: unknown field in struct pattern.
- `E-PAT-BIND`: duplicate binding name.
- `E-PAT-OR`: OR arms bind different names/types.
- `E-PAT-EXHAUST`: non-exhaustive finite match.
- `E-PAT-REST`: rest pattern in an invalid position.

## 13. Acceptance Criteria

- Struct field patterns bind correctly.
- Tuple/array patterns destructure and bind rests.
- Guards fall through when false.
- OR patterns bind consistently.
- Missing finite variants are diagnosed.

## 14. Test Coverage

- Parser tests for each pattern form.
- Sema tests for bindings, guards, and exhaustiveness.
- Codegen tests for decision trees.
- Integration tests for nested data and parsers.
- Negative tests for duplicate/incompatible bindings.

## 15. Migration and Compatibility

Additive. Existing enum matches remain valid. Structural patterns can be adopted incrementally.

## 16. Safety and Security

Patterns must not read uninitialized fields. Guards must not mutate values being matched unless explicitly allowed.

## 17. Performance Considerations

Compile to decision trees to avoid repeated tests. Avoid allocating for rest patterns when a slice view suffices.

## 18. Risks and Mitigations

- Pattern grammar can become ambiguous.
- Exhaustiveness for structs with defaults is subtle.
- Guards complicate exhaustiveness.
- Debugging decision trees is harder.

## 19. Rollout Plan

Start with struct and tuple patterns, then arrays/rest, then OR patterns and guards.

## 20. Open Questions

- Should struct patterns require all fields or allow `..`?
- How do guards affect exhaustiveness?
- Can patterns match classes by identity?
