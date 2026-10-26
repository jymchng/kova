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

The names below are this PRD's; the compiler implements four of the five under
the codes a later PRD registered for the same conditions (see section 21). The
condition is what is specified here, and every one of them is now reported.

- `E-GENERIC-ARITY`: wrong number of type arguments. Implemented as
  `E-GENERIC-ARITY` (this PRD's name, registered by the fix that added it):
  a turbofish naming too few *or* too many arguments is reported at the
  turbofish, before monomorphization. Before that, too few left the remaining
  type parameters unbound and surfaced as `:0:0: error[E-TYPE-039]: unknown
  type B`, and too many were silently discarded.
- `E-GENERIC-INFER`: cannot infer type parameter. Implemented as `E-CALL-080`
  (``could not infer type arguments for generic function `f`; use turbofish:
  `f[type](args)` ``).
- `E-GENERIC-BOUND`: bound not satisfied. Implemented as `E-WHERE-BOUND` by PRD
  p3-01, which treats an inline `[T: Trait]` bound and a `where T: Trait`
  predicate as one constraint checked by one pass:
  ``type `i32` does not satisfy the `Named` bound on type parameter `T` of
  `describe` ``.
- `E-GENERIC-RECURSE`: infinite instantiation. Not implemented; monomorphization
  is bounded by the instantiation cache rather than by a depth check.
- `E-GENERIC-OWNER`: unresolved owner/Self. Not implemented as its own code; an
  `Self` that resolves to nothing is reported as `E-TYPE-035` (undefined name)
  or `E-TYPE-039` (unknown type), depending on where it is written.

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

## 21. Deviations From This PRD

Recorded when the bounds-and-arity gap was closed, because this PRD's section 12
names codes the compiler does not use.

1. **Two of the five codes are issued under names registered elsewhere.**
   `E-GENERIC-BOUND` is `E-WHERE-BOUND` and `E-GENERIC-INFER` is `E-CALL-080`.
   Registering this PRD's names as aliases was rejected: a code is the stable
   identity of *one* condition, and two codes for one condition would let a test
   or a bug report cite a name the compiler never prints. The p1-00 invariants
   also require that every registered code have a call site, so an alias would
   either duplicate the emit or sit permanently unused.
2. **`E-GENERIC-RECURSE` and `E-GENERIC-OWNER` have no code.** Neither has a
   condition to report today: infinite instantiation is prevented by the
   monomorphization cache rather than detected, and an unresolved `Self` is
   already covered by the general unknown-name and unknown-type diagnostics. A
   code with no call site fails the p1-00 unused-code test, so inventing them
   now would mean registering a diagnostic the compiler never emits.
3. **Bound enforcement is p3-01's, not this PRD's.** The check runs at
   monomorphization against the impl registry, which is what section 8 asks for,
   but the equality of the inline and `where` spellings, the supertrait rule and
   the impl-clause rule are p3-01 section 8's semantics. The one shape still not
   enforced is a bound on a *primitive* argument (`impl Trait for i32` registers
   no owner) - see the p3-01 deviations and `E-TRAIT-OBJECT`'s neighbours in
   `pkg/diagnostics/codes.go`.
4. **Two gaps in this PRD's section 13 are still open, tracked as their own
   work.** Bounds at struct, enum and trait instantiation are not enforced (only
   function monomorphization is), and `impl Trait for i32` is accepted into the
   registry but crashes the checker when a trait method's declared signature is
   compared, because a primitive owner has no `NamedType` back-reference.
