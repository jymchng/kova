# PRD: Generics and Monomorphization

## Priority and Implementation Order

- **Priority:** P1-03 (tier 1 of 4 — Foundation)
- **Tier rationale:** Blocking substrate. Every later PRD lowers onto these; a change here invalidates later work.
- **Why this position:** Payload enums, trait bounds, const generics, associated types and closure values all lower through monomorphization. It is the substrate for the entire type-system half of the list.
- **Must be implemented after:** P1-00, P1-01
- **Unblocks:** P1-04, P1-07, P1-08, P3-01, P3-02, P3-05, P3-07, P4-09
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Support generic functions, structs, methods, inference, turbofish, and monomorphization, including correct substitution of `Self`, cross-module owners, and imported generic definitions.

## 2. Status and Relationship to Existing Kova

Implemented in Kova v1. This PRD details the monomorphization pipeline and acceptance coverage.

## 3. Problem Statement

Reusable algorithms and containers require parametric polymorphism. Without monomorphization, generic Kova code cannot target native LLVM IR efficiently. Incorrect `Self` or owner substitution can emit invalid IR.

## 4. Goals

- Support generic functions, structs, and methods with `[T]`.
- Infer type arguments when possible.
- Support turbofish construction.
- Monomorphize for concrete types.
- Substitute `Self` and generic owners correctly.
- Support cross-module generic definitions and use sites.

## 5. Non-Goals

- Higher-kinded types.
- Full generic traits beyond documented support.
- Whole-program devirtualization.
- Runtime generic dispatch.

## 6. Target Users and Use Cases

- Library authors building collections and algorithms.
- Developers using Vec/HashMap and custom containers.
- Compiler maintainers working on codegen.

## 7. Proposed Syntax

```kova
struct Stack[T] { items: Vec[T] }

impl[T] Stack[T] {
    fn push(self, value: T) { self.items.push(value) }
    fn pop(self) -> Option[T] { self.items.pop() }
}

let s = Stack::new[i32]()
```

## 8. Semantics

- Generic parameters are replaced by concrete types at instantiation.
- Inference uses argument and expected-type constraints.
- Explicit turbofish arguments override inference.
- `Self` resolves to the concrete owner type.
- Each concrete instantiation has a unique mangled symbol.
- Recursive generic instantiations must terminate.

## 9. Implementation Approach

- Represent generic parameters on declarations.
- Sema build a substitution map from explicit or inferred arguments.
- Instantiate function/struct layouts per concrete key.
- Mangle symbols with owner and type arguments.
- Cache instantiations to avoid duplicates.

## 10. Compiler Changes

- Parser: generic declarations and turbofish.
- Sema: inference, bounds, `Self` substitution.
- Monomorphizer: worklist of pending instantiations.
- Codegen: emit concrete functions and types.
- Diagnostics: arity, unresolved inference, recursive instantiation.

## 11. Runtime and ABI Changes

- No runtime representation of type parameters.
- Generic containers use existing GC allocations.
- Static dispatch only for generic code.

## 12. Diagnostics and Error Messages

- `E-GENERIC-ARITY`: wrong number of type arguments.
- `E-GENERIC-INFER`: cannot infer type parameter.
- `E-GENERIC-BOUND`: bound not satisfied.
- `E-GENERIC-RECURSE`: infinite instantiation.
- `E-GENERIC-OWNER`: unresolved owner/Self.

## 13. Acceptance Criteria

- A generic function compiles for multiple concrete types.
- Inference works for call arguments.
- Turbofish resolves ambiguity.
- `Self` in a method returns the concrete owner.
- Cross-module generic calls compile and run.

## 14. Test Coverage

- Sema tests for inference and bounds.
- Monomorphization tests for symbol uniqueness.
- Cross-module generic tests.
- Self-return and nested generic tests.
- Negative tests for recursion and arity.

## 15. Migration and Compatibility

Implemented. New generic forms must preserve mangling stability or version symbols.

## 16. Safety and Security

Substitution must be complete before layout/codegen. Recursive instantiation must be detected, not stack-overflowed.

## 17. Performance Considerations

Monomorphization increases code size; cache instantiations and avoid duplicate symbols.

## 18. Risks and Mitigations

- Code bloat.
- Mangling collisions.
- Cross-module declaration lookup.
- Inference ambiguity.

## 19. Rollout Plan

Maintain instantiation cache and add tests for every new generic form.

## 20. Open Questions

- Should generic code support dynamic dispatch?
- Can generic bounds be inferred from impls?
- How are generic symbols versioned?
