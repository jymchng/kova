# PRD: Traits and Dynamic Dispatch

## Priority and Implementation Order

- **Priority:** P1-08 (tier 1 of 4 — Foundation)
- **Tier rationale:** Blocking substrate. Every later PRD lowers onto these; a change here invalidates later work.
- **Why this position:** Trait bounds and vtables gate associated types, where clauses, derive, context managers, generators, persistable types and open-world functions. It is the last foundation piece before ergonomics work.
- **Must be implemented after:** P1-00, P1-03
- **Unblocks:** P3-01, P3-02, P3-03, P3-09, P4-01, P4-06, P4-07, P4-09
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Support trait declarations, inherent and trait impls, `dyn Trait` fat pointers, vtables, upcasting, wrapper dispatch, and cross-module/generic trait use.

## 2. Status and Relationship to Existing Kova

Implemented in Kova v1. This PRD expands the vtable ABI, dispatch rules, and acceptance matrix.

## 3. Problem Statement

Polymorphism requires shared behavior definitions and runtime dispatch. Traits, impls, `dyn Trait`, vtables, and upcasting must cooperate safely with the type system and codegen.

## 4. Goals

- Support trait declarations and method signatures.
- Support inherent and trait impl blocks.
- Support `dyn Trait` fat pointers.
- Emit vtables and dispatch wrappers.
- Support upcasting.
- Allow concrete values to coerce into trait objects.
- Resolve traits across modules.

## 5. Non-Goals

- Trait object downcasting.
- Full generic trait polymorphism beyond v1.
- Multiple inheritance.
- Runtime reflection over methods.

## 6. Target Users and Use Cases

- Developers defining reusable interfaces.
- Library authors exposing plugin APIs.
- Compiler maintainers.

## 7. Proposed Syntax

```kova
trait Shape {
    fn area(self) -> f64
}

struct Circle { r: f64 }
impl Shape for Circle {
    fn area(self) -> f64 { 3.14159 * self.r * self.r }
}

fn print_area(s: &dyn Shape) {
    println(s.area())
}
```

## 8. Semantics

- A trait defines a method set.
- An impl provides concrete methods for a type.
- `dyn Trait` is a fat pointer { data, vtable }.
- Vtable slots follow a stable trait declaration order.
- Upcasting preserves the data pointer and selects a compatible vtable.
- Static dispatch is used for concrete types; dynamic dispatch for trait objects.

## 9. Implementation Approach

- Collect trait declarations and impls during sema.
- Assign vtable slot indices deterministically.
- Emit vtable constants per impl.
- Coerce concrete values to fat pointers at trait-object boundaries.
- Generate wrapper functions for upcasting and calls.

## 10. Compiler Changes

- Parser: trait/impl declarations and `dyn` types.
- Sema: method resolution, impl coherence, object safety.
- Codegen: vtables, fat pointers, dispatch shims.
- Cross-module: export trait/impl metadata.
- Diagnostics: missing methods, object-safety violations.

## 11. Runtime and ABI Changes

- Fat pointers are two words.
- Vtables are static data.
- GC traces the data pointer and vtable as roots/metadata.

## 12. Diagnostics and Error Messages

- `E-TRAIT-METHOD`: missing trait method.
- `E-TRAIT-IMPL`: impl does not match trait.
- `E-TRAIT-OBJECT`: trait is not object-safe.
- `E-TRAIT-UPCAST`: invalid upcast.
- `E-TRAIT-COHERENCE`: conflicting impls.

## 13. Acceptance Criteria

- Trait methods dispatch statically and dynamically.
- `dyn Trait` calls the correct impl.
- Upcasting works.
- Missing methods are rejected.
- Cross-module traits resolve.

## 14. Test Coverage

- Sema trait resolution tests.
- Vtable layout tests.
- Integration tests for dyn dispatch/upcasting.
- Cross-module trait tests.
- Negative object-safety tests.

## 15. Migration and Compatibility

Implemented. Vtable layout changes require versioning.

## 16. Safety and Security

Vtable slots must match declarations. Fat pointers must not outlive their data. Object safety must be enforced.

## 17. Performance Considerations

Static dispatch where possible. Vtable dispatch is one indirection. Avoid boxing when a concrete type is known.

## 18. Risks and Mitigations

- Vtable ABI stability.
- Cross-module coherence.
- Object-safety complexity.
- Dispatch overhead.

## 19. Rollout Plan

Maintain vtable layout tests; add downcasting and generic traits only with ABI versioning.

## 20. Open Questions

- Should traits support associated types?
- Can trait objects be downcast?
- How are default methods dispatched?
