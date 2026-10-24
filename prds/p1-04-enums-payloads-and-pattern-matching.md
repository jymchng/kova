# PRD: Enums with Payloads and Pattern Matching

## Priority and Implementation Order

- **Priority:** P1-04 (tier 1 of 4 — Foundation)
- **Tier rationale:** Blocking substrate. Every later PRD lowers onto these; a change here invalidates later work.
- **Why this position:** Sum types are the data-modelling primitive behind Option/Result, error conversion, `if let`, structural pattern matching and code-evolution guarantees. Nothing user-facing about data modelling works without them.
- **Must be implemented after:** P1-00, P1-03
- **Unblocks:** P1-05, P1-06, P2-05, P2-06, P2-07, P2-08, P2-09, P3-03
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Support algebraic enum variants with zero, one, or many payload fields, construct them with explicit or inferred generics, and destructure them through match patterns and bindings.

## 2. Status and Relationship to Existing Kova

Implemented in Kova v1. This PRD expands the documented contract with implementation guidance and detailed acceptance criteria.

## 3. Problem Statement

Earlier Kova could name enum variants but could not reliably construct payload-bearing values, extract fields, or match nested shapes. This blocked Option/Result, recursive data, and generic containers.

## 4. Goals

- Support unit, tuple, and struct variants.
- Support construction such as `Shape::Circle(5)` and `Ok[i32, String](42)`.
- Bind payload fields in match arms.
- Support nested and generic enum values.
- Resolve imported enums across modules.
- Reject inline recursive enums with a clear diagnostic.

## 5. Non-Goals

- Procedural macros that generate enum methods.
- Automatic derive of arbitrary traits.
- Runtime reflection over variants.
- Open enums that gain variants at runtime.

## 6. Target Users and Use Cases

- Application developers modeling algebraic data.
- Library authors implementing Option/Result and ASTs.
- Compiler maintainers preserving layout and diagnostics.

## 7. Proposed Syntax

```kova
enum Shape {
    Circle(f64),
    Rect { w: f64, h: f64 },
}

fn area(s: Shape) -> f64 {
    match s {
        Shape::Circle(r) => 3.14159 * r * r,
        Shape::Rect { w, h } => w * h,
    }
}
```

## 8. Semantics

- Each variant has a stable tag and a payload layout.
- Tuple variants store fields positionally; struct variants store named fields.
- Pattern bindings are scoped to their arm and must match the payload shape.
- Explicit generic arguments are checked against the variant signature.
- Recursive enums must use indirection (Box/pointer).
- Exhaustiveness applies to finite variants.

## 9. Implementation Approach

- Represent enum declarations and variant constructors in the AST.
- Sema resolves variant types, generic arguments, and payload fields.
- Compute a tag-plus-payload layout with alignment per variant.
- Lower construction to tag store plus payload initialization.
- Lower patterns to tag tests and field projections.

## 10. Compiler Changes

- Parser: enum declarations, `Variant(...)` construction, struct-variant literals, patterns.
- Sema: generic argument checking, field resolution, binding scope.
- Layout: max payload size, tag width, alignment.
- Codegen: constructors, tag checks, projections, phi nodes.
- Diagnostics: arity, unknown field, recursive-size errors.

## 11. Runtime and ABI Changes

- No runtime reflection required.
- Recursive payloads use existing Box/pointer allocation.
- GC traces enum payloads conservatively.

## 12. Diagnostics and Error Messages

- `E-ENUM-ARITY`: wrong number of payload fields.
- `E-ENUM-FIELD`: unknown struct-variant field.
- `E-ENUM-GENERIC`: wrong generic argument count.
- `E-ENUM-RECURSIVE`: inline recursive enum.
- `E-ENUM-PATTERN`: pattern shape does not match variant.

## 13. Acceptance Criteria

- `Shape::Circle(5)` constructs and matches.
- Struct-variant fields bind by name.
- Nested enum values construct and match.
- Imported enums resolve payload fields.
- Inline recursion is rejected.

## 14. Test Coverage

- Parser tests for variants and patterns.
- Sema tests for payload and generic checks.
- Layout tests for tag/payload size and alignment.
- Integration tests for Option/Result, ASTs, nested enums.
- Negative tests for arity, fields, recursion.

## 15. Migration and Compatibility

Already integrated. Future changes must preserve tag/payload ABI and existing match semantics.

## 16. Safety and Security

Pattern matching must not read inactive payload fields. Generic substitution must be complete before layout.

## 17. Performance Considerations

Use the smallest tag that fits. Avoid boxing non-recursive payloads. Compile matches to tag switches.

## 18. Risks and Mitigations

- Layout ABI changes break generated code.
- Large payloads inflate enum size.
- Cross-module field resolution can be incomplete.
- Recursive enums without indirection are invalid.

## 19. Rollout Plan

Maintain existing coverage; any layout change requires a versioned ABI and full integration run.

## 20. Open Questions

- Should niche optimization remove the tag for Option-like enums?
- Can variants have visibility modifiers?
- Should enums support associated methods?
