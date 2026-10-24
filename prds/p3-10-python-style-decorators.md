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

Proposed for Kova v1.x. Needs parser and sema support plus a clear macro/expansion model.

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
