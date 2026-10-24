# PRD: Python-Style Unpacking and Multiple Assignment

## Priority and Implementation Order

- **Priority:** P2-05 (tier 2 of 4 — Fast ergonomics)
- **Tier rationale:** High value, low risk. Small parser/sema surface with few dependencies, done while the front end is stable.
- **Why this position:** Destructuring shares pattern-lowering machinery with structural pattern matching. Implementing it first means the pattern matcher is written once instead of twice.
- **Must be implemented after:** P1-00, P1-04
- **Unblocks:** P2-07, P2-10
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Add destructuring assignment and `let` patterns for tuples, structs, arrays, and rest elements, including simultaneous assignment with deterministic evaluation.

## 2. Status and Relationship to Existing Kova

Proposed for Kova v1.x. Extends the existing pattern and assignment infrastructure.

## 3. Problem Statement

Extracting multiple values currently requires repeated indexing or temporary variables. Simultaneous assignment is not expressible, so swaps and multi-return destructuring need temporaries.

## 4. Goals

- Support `let (a, b) = pair` and struct destructuring.
- Support `let [first, ..rest] = items`.
- Support simultaneous assignment `(a, b) = (b, a)`.
- Allow `_` for ignored elements.
- Check arity and types at compile time.
- Preserve evaluation order and ownership.

## 5. Non-Goals

- Dynamic unpacking of arbitrary iterables.
- Pattern matching guards in assignments.
- Implicit conversion between tuple and array.
- Multiple assignment to overlapping borrows.

## 6. Target Users and Use Cases

- Developers destructuring tuples and structs.
- Library authors returning multiple values.
- Compiler maintainers implementing assignment lowering.

## 7. Proposed Syntax

```kova
let (x, y) = point.coords()
let Point { x, y } = point
let [head, ..tail] = items
(a, b) = (b, a)
```

## 8. Semantics

- The right-hand side is evaluated once before bindings are assigned.
- Tuple/array patterns require matching arity or a rest pattern.
- Struct patterns require known field names.
- `_` discards a value and does not bind.
- Simultaneous assignment uses temporaries, so swaps work.
- Ownership moves apply to non-Copy values.

## 9. Implementation Approach

- Add tuple/struct/array patterns to `let` and assignment targets.
- Parse rest patterns and `_`.
- Sema compute arity, field names, and binding types.
- Lower to temporaries plus field/index projections.
- Enforce move/borrow rules on each binding.

## 10. Compiler Changes

- Parser: pattern targets in `let` and assignment.
- Sema: duplicate binding, arity, field, and type checks.
- HIR: introduce temporaries for simultaneous assignment.
- Codegen: emit projections and copies/moves.
- Diagnostics: point at the mismatched element.

## 11. Runtime and Standard Library Changes

- No new runtime for tuples/structs.
- Array rest patterns may create a slice view or copy.
- Drop order must follow the original values.

## 12. Diagnostics and Error Messages

- `E-UNPACK-ARITY`: pattern and value arity mismatch.
- `E-UNPACK-FIELD`: unknown struct field.
- `E-UNPACK-REST`: invalid rest position.
- `E-UNPACK-MOVE`: use of a moved binding.
- `E-UNPACK-DUP`: duplicate binding name.

## 13. Acceptance Criteria

- Tuple destructuring binds both values.
- Struct destructuring binds named fields.
- Rest patterns collect remaining elements.
- Swapping via simultaneous assignment works.
- Arity mismatches are diagnosed.

## 14. Test Coverage

- Parser tests for target patterns.
- Sema tests for arity, fields, and moves.
- Codegen tests for temporaries and projections.
- Integration tests for tuples, structs, arrays, swaps.
- Negative tests for duplicate/missing bindings.

## 15. Migration and Compatibility

Additive. Existing `let` bindings remain valid. A lint may suggest destructuring for repeated indexing.

## 16. Safety and Security

Simultaneous assignment must not observe partially updated values. Moves must not leave duplicate owners.

## 17. Performance Considerations

Use projections instead of copies where possible. Rest patterns should create views when safe.

## 18. Risks and Mitigations

- Pattern grammar overlaps with match patterns.
- Move semantics in simultaneous assignment are subtle.
- Rest patterns can hide allocation.
- Error messages for arity can be noisy.

## 19. Rollout Plan

Start with tuple/struct patterns, then arrays/rest, then simultaneous assignment.

## 20. Open Questions

- Should array rest patterns copy or borrow?
- Can nested patterns be used in assignment?
- How do `_` and shadowing interact?
