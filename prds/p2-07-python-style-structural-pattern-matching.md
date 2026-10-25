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

**Status: implemented** (`feat(p2-07)`), with the deviations recorded in
[section 21](#21-deviations-recorded-at-implementation). Extends the existing
match parser and exhaustiveness checker: the pattern parser already produced
tuple, struct, enum and `_` forms, the p1-05 checker already walked them, and
p2-05's unpack lowering is what makes a `..` rest a borrowed view instead of a
copy. What this PRD adds is the two pattern forms that had no implementation —
a sequence pattern over a fixed- or run-time-length sequence, and an or-pattern
over alternatives — plus the tests and prose that pin them.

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

## 21. Deviations Recorded at Implementation

Section 2's claim that this PRD extends existing machinery held: the parser's
tuple/struct/enum/`_` forms, the p1-05 exhaustiveness walker and p2-05's unpack
lowering were all reused unchanged. The deviations are in naming, scope and
one deliberately refused spelling.

1. **The diagnostic codes are p2-05's, not a parallel `E-PAT-*` set.** This
   PRD's section 12 proposed `E-PAT-ARITY`, `E-PAT-DUP`, `E-PAT-FIELD` and
   `E-PAT-REST` beside the existing `E-UNPACK-*` codes. Two codes for one
   condition is a second thing to keep in sync and a second thing for a reader to
   learn, so the four conditions reuse the codes p2-05 already registered:
   `E-UNPACK-ARITY` (wrong number of elements, including a sequence pattern whose
   arity cannot equal an array's compile-time length), `E-UNPACK-DUP` (a name
   bound twice in one pattern), `E-UNPACK-FIELD` (a struct field the type does
   not have) and `E-UNPACK-REST` (a rest that is not last, or that binds a name
   in a tuple). Only one genuinely new condition got a new code: an or-pattern
   whose alternatives bind different names is `E-PAT-OR`.

2. **`E-PAT-EXHAUST` is not added here.** Section 12 of this PRD assumed the
   exhaustiveness work would land with it. It did not: `E-MATCH-*` belongs to
   p1-05, which owns the checker, so a match that misses a variant keeps
   reporting p1-05's code. What this PRD *does* guarantee is that its own
   diagnostics do not confuse that checker: a rejected pattern no longer counts
   as a live arm.

3. **A bracketed pattern over a tuple stays refused.** This PRD's section 7
   describes collection patterns without fixing their brackets. Indexing and
   destructuring already distinguish `t.0` from `xs[0]`, so a pattern keeps that
   distinction: `(a, b)` is a tuple pattern and `[a, b]` is a sequence pattern,
   and writing `[a, b]` against a tuple is rejected rather than silently treated
   as one spelling of the other. One shape, one spelling.

4. **Guards were not part of this implementation.** Section 1 lists guards with
   the rest of the surface, but `pattern if condition => body` already worked
   (documented under "Match guards") and belongs to p2-09, which owns the
   guard/or-pattern language surface. This PRD implements the *pattern* forms;
   no guard lowering was written or changed.

5. **A rest-less pattern over a slice or a `Vec` is accepted in an arm, and
   rejected in a `let`.** The two contexts have different obligations. A `let`
   must bind irrefutably, so p2-05 requires a `..` there (`E-UNPACK-REST`). An
   arm may fail, so its arity is a legal test against a run-time length;
   `[a, b]` over a `&[i32]` therefore matches exactly-two-element slices. The
   asymmetry is intentional and is stated in the README section.

6. **A dead sequence arm is now diagnosed rather than silently dropped.** A
   sequence pattern with no `..` against an array of known length whose arity
   differs can never match. The first implementation emitted the length test
   anyway, so `[a, b]` over `[1, 2, 3]` type-checked, matched nothing and
   printed the catch-all; the checker now reports `E-UNPACK-ARITY` naming both
   lengths. Section 13's "arity mismatches are diagnosed" is what this restores.

7. **An empty sequence pattern (`[]`) does not parse yet.** Section 14's coverage
   is met without it (an empty sequence is matched by `_`), and p2-05's array
   literal grammar has no empty form to reuse. Recorded as separate work rather
   than widened here.
