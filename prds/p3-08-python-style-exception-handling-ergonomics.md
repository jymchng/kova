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

**Status: implemented** (`feat(p3-08)`), with the deviations recorded in
[section 21](#21-deviations-recorded-at-implementation). `try`/`catch`/`finally`
is sugar over the existing `Result` model, not a new runtime mechanism: no
setjmp, no longjmp, no landing pad, no exception table. Catch dispatch is
**static** — a `?` site's error type is known when the body is checked, so the
checker selects the clause it transfers to and codegen emits a branch to it. A
body's *error union* is the set of error types its own `?` sites can produce,
which makes "this clause can never run" (`E-TRY-TYPE`, `E-TRY-UNREACH`) and
"this body cannot fail" (`W-TRY-NOERR`) decidable without running anything.
`finally` runs on every exit edge — normal completion, a handled error, an
error that escapes unhandled, an early `return`, and `break`/`continue` — and
nested regions run innermost first, once each.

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

## 21. Deviations recorded at implementation

Each of these is a place where the implementation had to choose, or where the
PRD's text left a question open ([section 20](#20-open-questions)).

1. **The warning code is `W-TRY-NOERR`, not `E-TRY-NOERR`.** Section 12 lists it
   among the diagnostics but calls it a warning in the same line, and the code it
   assigns is `E-TRY-NOERR`. A code's area letter is part of its stable identity,
   so the registry entry is `W-TRY-NOERR`; the message and the condition are
   section 12's.

2. **`W-TRY-NOERR` always accompanies `E-TRY-TYPE`.** The union is empty exactly
   when no clause type can be in it, so a body that cannot fail makes *every*
   clause outside the union. There is consequently no program that emits the
   warning alone, and therefore no warning-only integration fixture — the
   warning is pinned by `pkg/sema/checker_try_test.go`. The pair is deliberate:
   the warning explains why the clauses are dead, the error names which clause
   is. They are not a cascade, because they answer different questions.

3. **`E-TRY-NOERR` is not the only new code.** A `try` with neither a `catch` nor
   a `finally` is rejected with the existing `E-PARSE-006`, because it is a
   structural mistake caught by the parser and the PRD's section-12 list does not
   cover it. A catch block whose value disagrees with the body's is
   `E-TYPE-002`, the shared "inconsistent types" code, rather than a p3-08
   specific one: it is the same condition a `match` with mismatched arms hits.

4. **Multiple error types are not represented as a union type.** Section 20 asks
   how they are represented; the answer is that they are not represented at all
   at run time. Errors are ordinary values with no tag, so a `try` introduces no
   `E1 | E2` type. The "union" section 12's message refers to is a compile-time
   set of the error types the body's `?` sites can produce, used only to decide
   which clause a `?` transfers to and which clauses are dead.

5. **A catch clause must name a type.** There is no catch-all clause. Section 7's
   grammar gives every clause a type and section 13's second criterion is that
   clauses select by type, so an untyped clause would have to mean "catch
   everything", which the PRD does not define. `catch _: E` catches without
   naming the *error*, not without naming its type.

6. **Catch clauses do not take guards.** Section 20 asks; the answer is no. A
   guard would have to be a run-time predicate over the error value, which is
   orthogonal to the static dispatch that makes the form need no exception table.
   The equivalent is a guard inside the catch block.

7. **`finally` cannot change the result.** Section 20 asks; the answer is no, and
   it is enforced rather than merely documented. A `return`, `break` or
   `continue` inside `finally` is `E-TRY-FINALLY` rather than a silent overwrite
   of the value the try was delivering, and so is a `finally` whose trailing
   expression is a non-unit value. A unit-valued trailing expression (the normal
   `finally { println(x) }`) stays legal.

8. **`finally` runs on the escaping-error edge.** This is section 13's "unmatched
   errors propagate" and section 16's "`finally` must run exactly once"
   interacting, and it is worth stating explicitly because it was the one edge
   the lowering initially missed: an error that leaves the function unhandled
   still passes through every `finally` it is leaving, innermost first. The same
   review found that an early `return` out of two nested regions ran only the
   inner cleanup; both are pinned by
   `tests/integration/test_try_catch_finally_escapes.kova`.

9. **`_` is a discard, not a binding.** `catch _: E { .. }` records no binding,
   so the error is not nameable inside the block. The lexer hands `_` back as an
   ordinary identifier, so the parser recognises it by value — the same way the
   pattern parser recognises a wildcard — instead of by token kind.

10. **The lowering's guarantees are asserted in the emitted IR**, not just
    described: `pkg/e2e/e2e_try_catch_test.go` checks that no `invoke`,
    `landingpad` or `resume` appears (section 13's "no stack unwinding"), that
    each clause gets its own block (section 13's typing criterion), and that the
    success path contains no heap allocation (section 17).
