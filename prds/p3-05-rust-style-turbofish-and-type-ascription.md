# PRD: Rust-Style Turbofish and Type Ascription

## Priority and Implementation Order

- **Priority:** P3-05 (tier 3 of 4 — Type-system depth)
- **Tier rationale:** Needs the P1 type system. Medium risk, mostly additive, unlocks the remaining ergonomics.
- **Why this position:** Diagnostics-driven ergonomics for generic call sites, best specified after the P1/P2 generic tests reveal where inference actually fails.
- **Must be implemented after:** P1-00, P1-03
- **Unblocks:** no other PRD in this set (leaf feature)
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Add `::<T>` turbofish syntax for explicit generic arguments and type ascription in bindings/expressions, improving inference control and error messages.

## 2. Status and Relationship to Existing Kova

Proposed for Kova v1.x. Parser and sema changes; no runtime impact.

## 3. Problem Statement

Kova already has turbofish in some forms, but explicit type arguments and ascriptions are inconsistent. When inference fails or is ambiguous, users lack a uniform way to state the intended type.

## 4. Goals

- Support `function::<T>(...)` and `Type::<T>::method()` forms.
- Support `let x: T = expr` and expression ascription `expr: T`.
- Use explicit arguments before inference.
- Diagnose arity and bound mismatches clearly.
- Preserve source spans for IDE tooling.

## 5. Non-Goals

- Full bidirectional type inference.
- Type holes `_` in all positions in v1.
- Runtime type reflection.
- Changing existing inference behavior for unambiguous code.

## 6. Target Users and Use Cases

- Developers resolving inference ambiguity.
- Library authors documenting generic APIs.
- Compiler maintainers improving diagnostics.

## 7. Proposed Syntax

```kova
let values = Vec::<i32>::new()
let parsed = parse::<i64>(text)
let count: usize = items.len()
let widened = (x as i64) + 1
```

## 8. Semantics

- Turbofish supplies generic arguments in declaration order.
- Explicit arguments are checked before inference fills the rest.
- Type ascription constrains the expression type.
- Ascription is a checked coercion, not an unchecked cast.
- `as` remains for numeric casts and must be distinguished from `:` ascription.

## 9. Implementation Approach

- Extend the parser for `::<...>` in expression paths and `:` ascription.
- Represent explicit type arguments and ascription nodes in the AST.
- Sema apply explicit arguments to the generic environment before inference.
- Check ascription compatibility and insert coercions.
- Improve diagnostics to show inferred versus ascribed types.

## 10. Compiler Changes

- Parser: path segments with generic argument lists.
- Sema: generic argument arity, bounds, and defaults.
- Type checker: ascription constraints and coercion insertion.
- HIR: no new runtime forms.
- Diagnostics: point at the turbofish or ascription span.

## 11. Runtime and Standard Library Changes

- No runtime changes.
- Numeric casts still use existing conversion instructions.

## 12. Diagnostics and Error Messages

This PRD is not implemented (it is postponed), but two of its four codes already
exist, because the conditions are reachable through the turbofish syntax the
compiler does parse. The status of each is stated so a reader does not assume
ascription works:

- `E-GENERIC-ARITY`: wrong number of explicit type arguments. **Implemented and
  emitted**, for a free function's turbofish, in both directions:
  ``generic function `pair` expects 2 type argument(s), got 1``. Struct and enum
  turbofish report the equivalent check as `E-CALL-101` / `E-ENUM-010`. Method
  turbofish (`obj.method[T](..)`) does not parse yet, so it cannot report this.
- `E-GENERIC-BOUND`: explicit type does not satisfy bounds. **Implemented as
  `E-WHERE-BOUND`** (PRD p3-01); see p1-03 section 21 for why the name differs.
  It fires for an explicitly named type argument exactly as it does for an
  inferred one, because satisfaction is checked at monomorphization.
- `E-ASCRIBE-TYPE`: expression type incompatible with ascription. Not
  implemented; `expr as T` parses as a *cast*, which has its own codes.
- `E-ASCRIBE-INFER`: ascription cannot be resolved. Not implemented.

## 13. Acceptance Criteria

- Turbofish resolves an ambiguous generic call.
- Type ascription constrains a literal or collection.
- Wrong generic arity is diagnosed.
- Incompatible ascription is rejected.
- Existing inference remains unchanged for unambiguous code.

## 14. Test Coverage

- Parser tests for turbofish and ascription.
- Sema tests for explicit generics and bounds.
- Diagnostic tests for arity/type mismatches.
- Integration tests for collections and parsing.
- Regression tests for existing inference.

## 15. Migration and Compatibility

Additive. Existing turbofish forms remain valid. Ascription is optional.

## 16. Safety and Security

Ascription must not introduce unchecked casts. Explicit generic arguments must not bypass trait bounds.

## 17. Performance Considerations

No runtime cost. Better inference may reduce generic instantiation errors.

## 18. Risks and Mitigations

- Syntax overlap with `::` paths and `:` type annotations.
- Ascription versus cast confusion.
- Explicit args can make code noisy.
- Inference diagnostics may change.

## 19. Rollout Plan

Unify existing turbofish parsing first, then add ascription, then improve diagnostics.

## 20. Open Questions

- Should `_` type holes be allowed?
- Is `expr: T` ascription or only binding annotation?
- How do explicit args interact with defaults?
