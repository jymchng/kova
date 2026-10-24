# PRD: Verse-Inspired Open-World and Closed-World Functions

## Priority and Implementation Order

- **Priority:** P4-06 (tier 4 of 4 — Advanced and experimental)
- **Tier rationale:** Runtime, ABI or semantic rework. High risk and long horizon; sequenced by dependency, not by appeal.
- **Why this position:** Extends dispatch semantics beyond the vtable model, so it must follow the trait dispatch PRD and any dynamic linking decisions.
- **Must be implemented after:** P1-00, P1-08
- **Unblocks:** P4-08
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Distinguish open-world functions (extensible dispatch, effect-aware) from closed-world functions (sealed, optimizable), giving Kova explicit control over extensibility and performance.

## 2. Status and Relationship to Existing Kova

Proposed for Kova v1.x. Complements traits, modules, and effect checking.

## 3. Problem Statement

Kova traits and modules do not clearly distinguish APIs intended for extension from APIs intended to be sealed. This makes it hard to optimize closed code and hard to reason about downstream implementations.

## 4. Goals

- Add `open` and `closed` function/class modifiers.
- Allow open functions to be extended only through explicit mechanisms.
- Allow closed functions to be inlined and devirtualized aggressively.
- Check that closed-world assumptions are not violated by imports.
- Document the compatibility contract for each.

## 5. Non-Goals

- Multiple inheritance.
- Runtime monkey-patching.
- Unrestricted extension of published closed APIs.
- Separate compilation without metadata.

## 6. Target Users and Use Cases

- Library authors choosing extension points.
- Performance-sensitive application developers.
- Compiler maintainers implementing devirtualization.

## 7. Verse Semantics to Adopt

- Verse distinguishes open-world and closed-world functions.
- Closed-world functions can be fully analyzed and optimized.
- Open-world functions support extension and dynamic dispatch.
- Effects and access specifiers interact with world assumptions.
- Publication can freeze a closed-world contract.

## 8. Proposed Kova Syntax and Example

```kova
closed fn hash(x: i32) -> i32 { ... }
open trait Codec {
    fn encode(self, value: i32) -> String
}
```

## 9. Language and Compiler Requirements

- Parser must accept `open` and `closed` modifiers.
- Sema must resolve extension points and enforce closed boundaries.
- Codegen must devirtualize closed calls and preserve open vtables.
- Modules must record world assumptions in metadata.
- Traits must state whether downstream impls are allowed.

## 10. Runtime and ABI Requirements

- Closed calls may be direct or inlined.
- Open calls use vtables or dispatch tables.
- Runtime must reject attempts to extend closed types.
- Metadata must support cross-module optimization.

## 11. Diagnostics and Error Messages

- `E-WORLD-EXTEND`: extending a closed function or type.
- `E-WORLD-ESCAPE`: closed value escapes into open context unsafely.
- `E-WORLD-METADATA`: missing world metadata for separate compilation.
- `E-WORLD-OVERRIDE`: open method signature mismatch.

## 12. Acceptance Criteria

- A closed function is not overridable.
- An open trait can be implemented in another module.
- Closed calls devirtualize in generated IR.
- Extending a closed type is rejected.
- Metadata survives separate compilation.

## 13. Test Coverage

- Sema tests for modifiers and extension rules.
- Codegen tests for direct vs vtable dispatch.
- Cross-module tests for open/closed boundaries.
- Negative tests for illegal extension.
- Performance tests for devirtualization.

## 14. Migration and Compatibility

Default existing traits to open and existing free functions to closed, then let authors annotate. Warn on ambiguous cases.

## 15. Safety and Security

Closed-world assumptions must not be violated by dynamic loading, reflection, or FFI. Open dispatch must preserve type safety.

## 16. Performance Considerations

Closed functions enable inlining, constant folding, and devirtualization. Open dispatch should remain predictable.

## 17. Risks and Mitigations

- World modifiers add cognitive load.
- Separate compilation can invalidate assumptions.
- Overusing closed limits extensibility.
- Trait coherence issues across modules.

## 18. Rollout Plan

Introduce modifiers in report-only mode, then enforce for new code. Add cross-module metadata before enabling aggressive optimization.

## 19. Open Questions

- Are free functions closed by default?
- Can a closed trait have open methods?
- How does FFI interact with closed-world assumptions?
