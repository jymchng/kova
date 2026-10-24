# PRD: Python-Style Exception Handling Ergonomics

## Priority and Implementation Order

- **Priority:** P3-08 (tier 3 of 4 — Type-system depth)
- **Tier rationale:** Needs the P1 type system. Medium risk, mostly additive, unlocks the remaining ergonomics.
- **Why this position:** Wraps the P1 error model in try/except-style ergonomics without changing semantics; needs error conversion to be final first.
- **Must be implemented after:** P1-00, P1-06
- **Unblocks:** P3-09
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Add readable `try`/`catch`/`finally` syntax that lowers to Kova's Result-based error model, giving Python-like ergonomics without introducing unwinding exceptions.

## 2. Status and Relationship to Existing Kova

Proposed for Kova v1.x. Syntactic sugar over Result and Drop, not a new runtime exception mechanism.

## 3. Problem Statement

Kova's `?` and match-based error handling are explicit but verbose when several fallible operations share one recovery path. A structured try/catch form can group them while preserving typed errors and deterministic cleanup.

## 4. Goals

- Support `try { ... } catch e: ErrorType { ... } finally { ... }`.
- Allow multiple typed catch clauses.
- Lower to Result propagation and match without setjmp/longjmp.
- Guarantee `finally` runs on success, error, and early return.
- Preserve error type information.
- Allow rethrowing or converting errors.

## 5. Non-Goals

- Unchecked exceptions.
- Stack unwinding across FFI.
- Catching panics.
- Dynamic exception hierarchies.

## 6. Target Users and Use Cases

- Developers grouping fallible operations.
- Library authors exposing typed errors.
- Compiler maintainers implementing lowering.

## 7. Proposed Syntax

```kova
try {
    let data = read_file(path)?
    let config = parse(data)?
    start(config)
} catch e: ParseError {
    log(e)
    default_config()
} finally {
    cleanup()
}
```

## 8. Semantics

- `try` evaluates its block; a `?` or failing expression transfers to the matching catch.
- Catch clauses are tried in order by error type.
- The catch block's value becomes the try expression's value.
- `finally` always runs and does not change the result unless it fails.
- Unmatched errors propagate to the caller.
- No unwinding: lowering uses Result tags and branches.

## 9. Implementation Approach

- Parse `try`/`catch`/`finally` into a structured expression.
- Sema infer the success type and the error union.
- Lower to a block with a Result value and typed matches for catches.
- Insert `finally` cleanup on every exit edge.
- Reuse Drop/context-manager cleanup machinery.

## 10. Compiler Changes

- Parser: catch clause syntax and optional binding.
- Sema: error type unification and reachability of catch clauses.
- HIR: lower to Result + match + cleanup.
- Codegen: emit branches, not unwinding tables.
- Diagnostics: unreachable catch and incompatible error types.

## 11. Runtime and Standard Library Changes

- No exception runtime.
- Result representation remains unchanged.
- `finally` cleanup uses ordinary calls and Drop.

## 12. Diagnostics and Error Messages

- `E-TRY-TYPE`: catch error type not in the try error union.
- `E-TRY-UNREACH`: unreachable catch clause.
- `E-TRY-FINALLY`: finally block cannot complete normally.
- `E-TRY-NOERR`: try block cannot fail (warning).

## 13. Acceptance Criteria

- A failing operation transfers to the matching catch.
- Multiple catch clauses select by type.
- `finally` runs on success, failure, and early return.
- Unmatched errors propagate.
- No stack unwinding is used.

## 14. Test Coverage

- Parser tests for catch/finally forms.
- Sema tests for error unions and reachability.
- Codegen tests for branch-based lowering.
- Integration tests for nested try and cleanup.
- Negative tests for incompatible catches.

## 15. Migration and Compatibility

Additive sugar. Existing `?` and match code remains valid. A lint may suggest try/catch for repeated error handling.

## 16. Safety and Security

`finally` must run exactly once. Error values must not be lost or duplicated. Cleanup failures must be deterministic.

## 17. Performance Considerations

Lowering to branches avoids unwinding overhead. The success path should have no extra allocation.

## 18. Risks and Mitigations

- Users may expect Python exception semantics.
- Error type unions can become complex.
- Finally and early return interactions are subtle.
- Catch ordering can hide errors.

## 19. Rollout Plan

Start with single catch and finally, then multiple typed catches, then error conversion integration.

## 20. Open Questions

- Should catch clauses support guards?
- How are multiple error types represented?
- Can `finally` change the result?
