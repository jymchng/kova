# PRD: Rust-Style Associated Types

## Priority and Implementation Order

- **Priority:** P3-02 (tier 3 of 4 — Type-system depth)
- **Tier rationale:** Needs the P1 type system. Medium risk, mostly additive, unlocks the remaining ergonomics.
- **Why this position:** Completes the trait model and is required by the Iterator protocol that generators and comprehensions consume. Associated-type bounds are written with where clauses, so those land first.
- **Must be implemented after:** P1-00, P1-03, P1-08, P3-01
- **Unblocks:** P3-09, P3-11
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Add associated types to traits and impls, with projection syntax, so generic APIs can express related types without extra type parameters.

## 2. Status and Relationship to Existing Kova

Proposed for Kova v1.x. Extends trait resolution and type checking.

## 3. Problem Statement

Kova traits cannot name a related output type. APIs such as iterators and codecs must add extra generic parameters or use dynamic trait objects, which is verbose and loses type information.

## 4. Goals

- Allow `type Item` in traits.
- Allow impls to specify associated types.
- Support projection syntax `T::Item` and `<T as Trait>::Item`.
- Check associated type bounds and defaults where supported.
- Resolve projections during type checking.
- Integrate with monomorphization and trait objects.

## 5. Non-Goals

- Higher-kinded types.
- Associated consts in v1 (separate feature).
- Generic associated types with lifetimes in v1.
- Full type-level computation.

## 6. Target Users and Use Cases

- Library authors designing iterator and codec traits.
- Application developers writing generic algorithms.
- Compiler maintainers implementing trait resolution.

## 7. Proposed Syntax

```kova
trait Iterator {
    type Item
    fn next(&mut self) -> Option[Self::Item]
}

impl Iterator for Range {
    type Item = i32
    fn next(&mut self) -> Option[i32] { ... }
}

fn collect[I: Iterator](iter: I) -> Vec[I::Item] { ... }
```

## 8. Semantics

- A trait may declare zero or more associated types.
- Each impl must provide exactly one concrete type per associated type.
- Projection resolves through the impl selected by trait resolution.
- Associated types may have bounds.
- Defaults may be allowed only if unambiguous.
- Trait objects may need associated type bindings.

## 9. Implementation Approach

- Add associated type declarations to trait AST.
- Parse `type Name` in traits and `type Name = T` in impls.
- Extend the type AST with projection nodes.
- Sema normalize projections using impl selection.
- Monomorphization substitutes concrete associated types.

## 10. Compiler Changes

- Parser: associated type syntax and projections.
- Sema: trait/impl checking, missing/duplicate associated types.
- Normalization: reduce projections to concrete types.
- Monomorphization: key impls by associated type bindings.
- Diagnostics: ambiguous or unresolved projections.

## 11. Runtime and Standard Library Changes

- No new runtime for static dispatch.
- Trait objects require vtable slots or associated type bindings.
- Layout depends on the resolved concrete type.

## 12. Diagnostics and Error Messages

- `E-ASSOC-MISSING`: impl omits an associated type.
- `E-ASSOC-DUP`: duplicate associated type.
- `E-ASSOC-BOUND`: associated type does not satisfy bounds.
- `E-ASSOC-PROJECT`: cannot resolve projection.
- `E-ASSOC-OBJECT`: trait object needs an associated type binding.

## 13. Acceptance Criteria

- An iterator trait with `Item` compiles.
- An impl supplies the concrete item type.
- Generic code can use `I::Item`.
- Missing associated types are rejected.
- Trait objects with bindings work where documented.

## 14. Test Coverage

- Parser tests for associated types/projections.
- Sema tests for impl completeness and bounds.
- Normalization tests.
- Integration tests for iterators/codecs.
- Negative tests for ambiguous projections.

## 15. Migration and Compatibility

Additive. Traits without associated types remain valid.

## 16. Safety and Security

Projection normalization must terminate and must not select ambiguous impls.

## 17. Performance Considerations

Static associated types monomorphize to concrete code. Trait objects add vtable indirection.

## 18. Risks and Mitigations

- Trait resolution complexity.
- Ambiguity with generic parameters.
- Trait object ergonomics.
- Error messages for projections are hard.

## 19. Rollout Plan

Start with single associated type and static dispatch, then bounds, then trait-object bindings.

## 20. Open Questions

- Should associated type defaults be supported?
- How are ambiguous projections diagnosed?
- Can associated types be generic?
