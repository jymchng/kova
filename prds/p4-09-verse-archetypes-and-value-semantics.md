# PRD: Verse-Inspired Archetypes and Value-Type Semantics

## Priority and Implementation Order

- **Priority:** P4-09 (tier 4 of 4 — Advanced and experimental)
- **Tier rationale:** Runtime, ABI or semantic rework. High risk and long horizon; sequenced by dependency, not by appeal.
- **Why this position:** Reworks value versus reference semantics across the whole language. Only safe once ownership, generics and traits are fully settled, and it is the most invasive remaining change.
- **Must be implemented after:** P1-00, P1-02, P1-03, P1-08
- **Unblocks:** no other PRD in this set (leaf feature)
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Adopt Verse-style archetype construction and clarify value-type semantics for structs, classes, and enums, including defaults, immutability, and copy/identity behavior.

## 2. Status and Relationship to Existing Kova

Proposed for Kova v1.x. Clarifies and extends existing struct/enum construction.

## 3. Problem Statement

Kova construction syntax and value semantics are inconsistent across structs, classes, and enums. Users must remember which types copy, which share identity, and how defaults are applied.

## 4. Goals

- Provide uniform archetype construction `Type{ field := value }`.
- Apply field defaults deterministically.
- Define structural equality for value types.
- Define identity equality for classes.
- Reject partial construction unless explicitly optional.
- Support nested archetype construction.

## 5. Non-Goals

- Prototype-based inheritance.
- Implicit field creation.
- Mutable structs by default.
- Replacing classes with structs wholesale.

## 6. Target Users and Use Cases

- All Kova developers constructing data values.
- Library authors defining value types.
- Compiler maintainers implementing layout and equality.

## 7. Verse Semantics to Adopt

- Archetypes are constructed with `Type{Field := Value}`.
- Structs are immutable value types without methods or inheritance.
- Enums are fixed named values with exhaustive matching.
- Classes have identity and support inheritance.
- Defaults are evaluated in the defining scope.
- Value types compare structurally; classes compare by identity unless overridden.

## 8. Proposed Kova Syntax and Example

```kova
struct Vector2 {
    x: f64 = 0.0,
    y: f64 = 0.0,
}

let origin = Vector2{}
let unit_x = Vector2{ x := 1.0 }
let same = unit_x == Vector2{ x := 1.0 }  // true
```

## 9. Language and Compiler Requirements

- Parser must support archetype construction with named fields.
- Sema must validate field names and required fields.
- Sema must apply defaults and detect cycles.
- Codegen must emit deterministic layout and equality.
- Construction must work in const contexts where possible.
- Field ordering and padding must be specified.

## 10. Runtime and ABI Requirements

- Value types may be passed by value or reference as an optimization.
- Identity for classes requires stable object headers.
- Structural equality must handle nested values and cycles safely.
- Copying must respect ownership and destructors.

## 11. Diagnostics and Error Messages

- `E-ARCH-FIELD`: unknown or duplicate field.
- `E-ARCH-MISSING`: required field missing.
- `E-ARCH-DEFAULT`: invalid default expression.
- `E-ARCH-CYCLE`: recursive value type has infinite size.
- `E-ARCH-EQ`: structural equality not defined for a field type.

## 12. Acceptance Criteria

- `Vector2{x := 1.0}` constructs with y defaulted.
- Structural equality returns true for equal value types.
- Class equality remains identity-based by default.
- Recursive inline value types are rejected.
- Nested archetypes construct correctly.

## 13. Test Coverage

- Parser tests for construction forms.
- Sema tests for defaults and missing fields.
- Codegen tests for layout and equality.
- Integration tests for nested values and copies.
- Negative tests for recursive value types.

## 14. Migration and Compatibility

Existing constructors remain valid. Add archetype syntax as the preferred form and warn on inconsistent patterns.

## 15. Safety and Security

Copying must not duplicate owned resources incorrectly. Equality must not recurse infinitely on cyclic class graphs.

## 16. Performance Considerations

Small value types should be stack-allocated and passed in registers where possible. Equality should short-circuit.

## 17. Risks and Mitigations

- Value vs identity semantics can confuse users.
- Structural equality on large graphs is expensive.
- Default evaluation order must be specified.
- ABI layout changes affect generated code.

## 18. Rollout Plan

Unify struct and enum construction first, then add class archetypes. Specify equality and copy semantics before enabling optimization.

## 19. Open Questions

- Should class construction use archetype syntax universally?
- How are private fields handled in archetype construction?
- Can defaults reference other fields?
