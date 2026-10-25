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

Verified by commit `verify(p1-08)`, which audited sections 8, 12, 13 and 16
against the implementation and closed three gaps: an impl that omitted a
declared method left a `null` vtable slot (`E-TRAIT-METHOD`), an impl method
whose signature disagreed with the declaration gave one trait object two
disagreeing types (`E-TRAIT-IMPL`), and a trait method with a body was accepted
and silently not dispatched (`E-TRAIT-DEFAULT`). Object safety is now enforced
for the rule that actually breaks in this ABI - a method with its own type
parameters, which cannot fill a single vtable slot (`E-TRAIT-OBJECT`); such a
method used to surface as an internal `:0:0: error[E-TYPE-039]: unknown type T`,
because an impl method took its `IsGeneric` flag from the impl's generics only.

The same commit closed the receiver half of section 16, which had been asserted
in prose but never exercised: no test in the suite declared `&self`, and the
receiver was passed by value whatever its declaration said. Three separate
mismatches came out of the audit, each found by running the built binary rather
than `check`:

- `fn get(&self)` on a concrete owner type-checked and the binary died with
  SIGSEGV (exit 139): the call site passed the receiver's *value* to a callee
  whose signature is built from the declared receiver type (`{i32}*`). The call
  site now derives its shape from the declaration - the value for `self`, the
  address for `&self` / `&mut self` - as ordinary `RefExpr` / `DerefExpr` nodes,
  and the inserted reference is marked `IsAutoRef` so its borrow ends with the
  call instead of lasting to the end of the scope.
- A method call through a reference receiver was *rejected*: `r.get()` on a
  `&S`, and therefore section 7's own worked example
  `fn print_area(s: &dyn Shape) { println(s.area()) }`, failed with
  `E-CALL-116 unknown method area on type &dyn Shape`. Lookup now follows the
  receiver's reference levels, exactly like the explicit `(*s).area()` spelling,
  and the diagnostic names the type the program wrote rather than the pointee
  the lookup used.
- A `&self` trait method dispatched through a vtable segfaulted inside the
  vtable wrapper, which loaded the struct and passed it by value to a callee
  taking the address. The wrapper now forwards the data pointer it is given for
  a reference receiver and loads only for `self`, so a spelling behaves the same
  statically and dynamically.

Deviations from the original spec, recorded deliberately:

- An impl may declare a method the trait does not. It stays an inherent-style
  method, reachable by static dispatch only, because the vtable is built from
  the trait declaration (Rust rejects the extra method).
- The receiver kind is not compared (`fn area(self)` may be implemented as
  `fn area(&self)`). This is sound because each side derives its shape from the
  declaration it holds: the call site from the method's declared receiver, the
  vtable wrapper from the impl's. Both spellings dispatch - statically and
  dynamically - and each is covered by a test. (An earlier revision of this
  deviation said the two were interchangeable "because the vtable slot passes
  the data pointer either way"; that was wrong, and was the bug above.)
- Generic traits and generic impls skip the signature comparison: their declared
  types mention a type parameter that would need substitution first.
- Object safety is narrower than Rust's: a `-> Self` method is accepted (its
  slot holds the impl's own function and the call returns the concrete owner),
  and only method-level type parameters are rejected.
- Section 12's remaining two names keep the established codes: a conflicting
  impl is `E-NAME-002` (the coherence check every impl already goes through) and
  an invalid upcast is `E-TYPE-014`.

Test coverage added by the commit: `test_ref_self_receiver` (all three receiver
spellings, static), `test_dyn_trait_ref_param` (section 7's `&dyn Shape`
example with two impls and scalar plus `String` results),
`test_dyn_trait_ref_mut_self` (`&self` and `&mut self` through a vtable),
`test_ref_receiver_unknown_method` (following a reference is not a licence for
any method to exist), `pkg/sema/checker_receiver_ref_test.go` (the HIR contract)
and `pkg/codegen/llvm`'s `TestVtableWrapperReceiverShape` (the wrapper's inner
call).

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
