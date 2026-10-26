# PRD: Python-Style Decorators

## Priority and Implementation Order

- **Priority:** P3-10 (tier 3 of 4 — Type-system depth)
- **Tier rationale:** Needs the P1 type system. Medium risk, mostly additive, unlocks the remaining ergonomics.
- **Why this position:** Requires attribute syntax and first-class closure values to both exist, which places it after the attribute and closure PRDs.
- **Must be implemented after:** P1-00, P1-07, P3-03
- **Unblocks:** no other PRD in this set (leaf feature)
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Add decorator syntax for functions, methods, and types, supporting compile-time expansion and a restricted runtime wrapper form for logging, caching, validation, and instrumentation.

## 2. Status and Relationship to Existing Kova

**Status: implemented** (`feat(p3-10)`), with the deviations recorded in
section 21. The parser needed no change: attributes already reached every
declaration, so the feature is a sema pass (`pkg/sema/decorators.go`) that runs
after the macro passes and before the resolver, plus four diagnostics in
`pkg/diagnostics/codes.go`.

## 3. Problem Statement

Cross-cutting concerns such as caching, tracing, and authorization currently require manual wrapper functions and repetitive call-site changes. Decorators make the transformation explicit at the declaration and keep call sites unchanged.

## 4. Goals

- Support `@decorator` on functions, methods, and types.
- Allow decorators with arguments.
- Support compile-time expansion for pure transformations.
- Support runtime wrappers for instrumentation where necessary.
- Preserve signatures, effects, and documentation.
- Reject decorators that violate ownership or effect contracts.

## 5. Non-Goals

- Arbitrary Python metaclasses.
- Unrestricted runtime monkey-patching.
- Decorators that can change a function's public type silently.
- Full procedural macro system in v1.

## 6. Target Users and Use Cases

- Library authors adding caching and validation.
- Application developers adding logging and metrics.
- Tooling authors generating wrappers.

## 7. Proposed Syntax

```kova
@cache(max_entries := 1024)
fn fib(n: i64) -> i64 computes { ... }

@logged(level := "debug")
fn handle(request: Request) -> Response { ... }
```

## 8. Semantics

- Decorators are applied bottom-up.
- A decorator receives the declaration and returns a replacement declaration.
- Compile-time decorators must be pure and must not depend on runtime state.
- Runtime wrappers must preserve the original function's effects or declare a superset.
- Decorator arguments are evaluated at compile time unless explicitly runtime.

## 9. Implementation Approach

- Parse `@path(args)` before declarations into a decorator list.
- Sema resolve decorator names and check argument types.
- Expansion pass applies decorators before type checking of the decorated item.
- For runtime wrappers, synthesize a wrapper function with the same signature.
- Emit metadata linking wrappers to originals for diagnostics.

## 10. Compiler Changes

- Parser: attach attributes/decorators to declarations.
- Sema: resolve decorator definitions and prevent cyclic decoration.
- Expansion: run compile-time decorators in a deterministic order.
- Type checker: verify signature and effect preservation.
- Codegen: emit wrapper bodies or expanded declarations.

## 11. Runtime and Standard Library Changes

- Compile-time decorators require no runtime.
- Runtime wrappers may allocate closures or dispatch tables.
- Caching decorators need a thread-safe or single-threaded cache policy.

## 12. Diagnostics and Error Messages

- `E-DEC-UNKNOWN`: unknown decorator.
- `E-DEC-ARG`: invalid decorator argument.
- `E-DEC-CYCLE`: cyclic decorator expansion.
- `E-DEC-EFFECT`: decorator adds effects not declared by the result.
- `E-DEC-SIG`: decorator changes the public signature illegally.

## 13. Acceptance Criteria

- A compile-time logging decorator expands and runs.
- A caching decorator preserves results and avoids duplicate calls.
- Decorator arguments are type-checked.
- Cyclic decoration is rejected.
- Effect violations are diagnosed.

## 14. Test Coverage

- Parser tests for decorator forms.
- Sema tests for resolution, args, and cycles.
- Expansion snapshot tests.
- Integration tests for cache/log/validate decorators.
- Negative tests for signature and effect changes.

## 15. Migration and Compatibility

Additive. Manual wrappers remain valid. Decorators are opt-in and can be adopted incrementally.

## 16. Safety and Security

Compile-time decorators must be sandboxed and deterministic. Runtime wrappers must not bypass ownership or effect checks.

## 17. Performance Considerations

Compile-time expansion has zero runtime cost. Caching decorators should avoid locks on single-threaded paths. Wrapper overhead must be measurable.

## 18. Risks and Mitigations

- Decorator order surprises users.
- Runtime wrappers can hide effects.
- Compile-time execution introduces trust issues.
- Debugging expanded code is harder.

## 19. Rollout Plan

Start with compile-time decorators and a small standard set, then add restricted runtime wrappers.

## 20. Open Questions

- Should decorators be attributes or a separate syntax?
- Can decorators apply to modules?
- How are decorator-generated errors mapped to source?

## 21. What Actually Shipped, and the Deviations

`@decorator` is implemented as a **source-level rewrite inside sema**, not as a
new calling convention:

- A decorator is an ordinary function whose last parameter and return type are
  the same `fn` type. `@logged fn double(x: i32) -> i32` becomes two ordinary
  functions: `double`, whose body calls `logged(__dec_0_double)`, and
  `__dec_0_double`, the body the author wrote. Everything after the pass - the
  resolver, argument checking, ownership, codegen - sees hand-written code.
- A stack is applied **bottom-up** (section 8), so the decorator nearest the
  function wraps it first and the one written above it is outermost.
- A decorator's own parameters are bound from the attribute's arguments
  (section 8, "Decorator arguments ... evaluated at compile time"), and the
  wrapped function is passed after them.
- The decorated name keeps the decorator's signature, so the call site is
  unchanged; a decorator whose `fn` type is not the wrapped function's signature
  is `E-DEC-SIG` (sections 5 and 9).

Deviations, each with the reason it is one:

1. **Compile-time execution is a rewrite, not an interpreter.** Section 9's
   "expansion pass applies decorators before type checking of the decorated
   item" is satisfied, but section 4's "compile-time expansion for pure
   transformations" is not a separate *purity-checked* mode: the decorator is
   ordinary code, and the wrapper it produces is called at run time. A decorator
   that only rearranges a call costs one closure allocation per decorated
   function; nothing checks that a decorator is pure, because there is no
   compile-time-only execution mode to check it in.
2. **`E-DEC-EFFECT` is not registered.** Kova has no effect system until p4-04,
   so section 12's effect diagnostic has no condition it could ever report. A
   code the compiler cannot emit would violate p1-00's unused-code invariant, so
   the code is deliberately absent rather than registered and dead; section 4's
   "runtime wrappers must preserve the original function's effects or declare a
   superset" is unenforceable until effects exist.
3. **A decorator on a *method* is refused when its receiver is a struct or an
   enum.** The synthesized wrapper is a closure that captures the decorator, and
   a closure of that shape does not yet coerce to a `fn` value when the signature
   mentions a user-defined type:
   `fn logged(f: fn(C) -> i32) -> fn(C) -> i32 { return move |c: C| f(c) }` is
   rejected on its own, with no decorator involved, as `E-TYPE-015: cannot return
   <unknown> from a function declared to return fn(C) -> i32`. The pass reports
   that at the decoration site instead of letting it surface inside a decorator
   that is written correctly, and a sema test
   (`TestDecoratorRejectsUserTypedParameterUntilClosuresCoerce`) fails loudly
   when the coercion is fixed so the restriction cannot outlive its cause.
4. **A decorator on a *type*, a `const` or a `static` is refused**, not
   implemented. Section 4 asks for decorators "on functions, methods, and types",
   and section 20 leaves the model open ("Should decorators be attributes or a
   separate syntax?", "Can decorators apply to modules?"). A decorator is defined
   here as a function from a function to a function, and a struct has no body to
   wrap, so `@logged struct S` is `E-DEC-SIG` naming what the author can do
   instead. Accepting it silently - which is what happened before the check
   existed - is the failure mode this PRD must not ship.
5. **A namespaced attribute that resolves to nothing is not `E-DEC-UNKNOWN`.**
   `@Web.Route(path: "/users")` has always been carried through as a foreign
   annotation for other tooling, and two committed fixtures depend on it. Only an
   unqualified name is treated as a decorator reference; a namespaced one is a
   decorator only when it resolves to a declared `impl` method.
6. **No metadata links a wrapper to its original** (section 9's last bullet,
   "emit metadata linking wrappers to originals for diagnostics"). The rename is
   visible in the function name (`__dec_<n>_<name>`) and in the emitted symbol,
   which is what a debugging session needs, but nothing emits a structured
   original-of record.
