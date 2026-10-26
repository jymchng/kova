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

Partially implemented in Kova v1. Section 4's archetype construction
(`Type{ field := value }`), section 4's "apply field defaults deterministically",
section 4's "reject partial construction" and section 11's construction
diagnostics (`E-ARCH-FIELD`, `E-ARCH-MISSING`, `E-ARCH-DEFAULT`) are implemented
and covered by unit, integration and acceptance tests. Structural equality
(section 7, section 12 criterion 2), identity equality for classes (criterion 3),
`E-ARCH-EQ`, const-context construction (section 9) and the `E-ARCH-CYCLE`
spelling are not implemented. Section 21 records each of those, whether it is a
deviation or a gap, and what a later pass would need; section 20 lists what
landed and where.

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

## 20. Implementation Status

What landed in this pass, and the test that holds it in place:

| Requirement | Where | Pinned by |
| :--- | :--- | :--- |
| `Type{ field := value }` construction | `pkg/parser/parser_expressions.go` (`parseStructLitBody`) | `TestArchetypeShorthandSeparator`, `tests/integration/archetype_defaults.kova` |
| Field defaults applied to omitted fields | `pkg/sema/checker_calls.go` (`checkStructLit`), `pkg/sema/types.go` (`Field.Default`), `pkg/sema/resolver.go` (`resolveStruct`), `pkg/sema/checker_generics.go` (both monomorphisers) | `TestArchetypeDefaultFillsOmittedField`, `archetype_defaults.kova` |
| Nested archetype construction (a default that is itself a construction) | same | `archetype_defaults.kova` (`Nested{}`) |
| Partial construction rejected (`E-ARCH-MISSING`) | `checkStructLit` | `TestArchetypeMissingFieldIsRejected`, `archetype_missing_field.kova` |
| Duplicate field rejected (`E-ARCH-FIELD`) | `checkStructLit` | `TestArchetypeDuplicateFieldIsRejected`, `archetype_duplicate_field.kova` |
| Invalid default expression (`E-ARCH-DEFAULT`) | `checkStructLit` | `TestArchetypeBadDefaultIsRejected`, `archetype_bad_default.kova` |
| Recursive inline value type rejected | pre-existing `checkInlineRecursiveTypes` (`E-TYPE-027`) | `archetype_recursive.kova` (struct; the existing recursion tests cover enums) |
| One mistake, one error | `checkStructLit`'s `malformed` flag | `TestArchetypeUnknownFieldDoesNotCascade` |

The parser change is deliberately not a lexer change: the lexer has no `:=`
token, so `parseStructLitBody` folds a `=` that is *directly adjacent* to the
`:` separator into it. `x: = 1` therefore remains the ordinary separator followed
by a value that does not parse, and keeps pointing at the `=`.

## 21. Deviations and Decisions

1. **Structural equality is not implemented (section 7, section 12 criterion 2).**
   `==` on two structs of the same type is still `E-TYPE-012`. This is the
   largest unmet requirement in this PRD. `E-ARCH-EQ` is therefore *not*
   registered: registering a code that nothing can emit would break the
   project-wide rule that every registered code has a real call site (P1-00's
   unused-code invariant), and a registered code with no emit site reads as a
   implemented feature to anyone grepping for it.

2. **"Class equality remains identity-based" (criterion 3) has no substrate.**
   Kova has no `class` keyword and no inheritance, so there is no type whose
   equality could be identity-based. Recorded as a deviation rather than faked
   with a test that asserts nothing.

3. **`E-ARCH-CYCLE` is not registered; the condition is `E-TYPE-027`.** Section 11
   asks for a second code for "recursive value type has infinite size". That
   condition already has an identity, a message that names the cycle
   (`recursive struct S has infinite size (cycle: S -> S.next -> S)`), and a
   fixture suite. One condition reported under two names would let the same
   mistake appear as two different diagnostics depending on which pass reached it
   first.

4. **`E-ARCH-FIELD` covers duplicates only, not unknown fields.** Section 11 says
   "unknown or duplicate field". An unknown field is already `E-CALL-095`
   (`no field nope on P`), documented and asserted; adding `E-ARCH-FIELD` for it
   would be a second name for a condition that already has one. Splitting the two
   is the same rule as (3): one condition, one code.

5. **Defaults are evaluated at the construction site, not "in the defining scope"
   (section 7).** A default stays an AST expression on the field
   (`Field.Default`) and is checked and lowered where a construction omits the
   field, so it sees the names in scope there. The visible consequence is
   recorded as a test: a default whose type is wrong is diagnosed by the
   constructions that omit the field and by nothing else
   (`TestArchetypeBadDefaultOnlyWhereApplied`). A declaration that is never
   constructed with the field omitted stays quiet.

6. **Const-context construction (section 9) is not supported.** `const ORIGIN: V =
   V {}` is `E-CONST-004` ("must be initialised with a constant expression"); the
   constraint's "where possible" is not satisfied here, so it is recorded rather
   than claimed.

7. **Layout (section 9).** A struct is an LLVM literal struct in declaration
   order, one slot per field, with no reordering and no packing: `struct Mixed {
   a: i8, b: i32, c: i8 }` is `{i8, i32, i8}` and the padding is LLVM's ordinary
   ABI padding. This is unchanged by this pass and is stated here because section
   9 asks for the ordering and padding to be specified rather than discovered.
