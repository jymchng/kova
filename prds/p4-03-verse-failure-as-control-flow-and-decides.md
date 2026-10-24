# PRD: Verse-Inspired Failure as Control Flow and Decides Semantics

## Priority and Implementation Order

- **Priority:** P4-03 (tier 4 of 4 — Advanced and experimental)
- **Tier rationale:** Runtime, ABI or semantic rework. High risk and long horizon; sequenced by dependency, not by appeal.
- **Why this position:** Deep sema change touching every condition and loop. Much safer once expression lowering, `if let` and exhaustiveness are settled, so it comes after P2 rather than before.
- **Must be implemented after:** P1-00, P1-05, P2-06, P2-08
- **Unblocks:** P4-04
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Adopt Verse's first-class failure model alongside Kova's Result/Option types: expressions may succeed with a value or fail with no value, and failure becomes the primary control-flow signal in conditions, loops, and failable functions.

## 2. Status and Relationship to Existing Kova

Proposed for Kova v1.x. This is a language-level feature that must interoperate with existing Option/Result, error propagation, and ownership rules.

## 3. Problem Statement

Kova currently relies on boolean conditions, match, and Result propagation for validation. This separates checks from the operation that can fail, produces verbose code for chained fallible operations, and makes partial functions easy to misuse. Verse demonstrates a simpler model: an operation either produces a value or fails, and failure contexts decide what happens next.

## 4. Goals

- Introduce a `decides` effect and failable expression semantics.
- Allow array indexing, map lookup, comparisons, and explicit `?` queries to fail without throwing exceptions.
- Allow failure contexts in `if`, `while`, `for`, and `first` conditions.
- Bind values only when a preceding failable expression succeeds.
- Preserve Kova's Result and Option types for explicit error information.
- Reject failable expressions outside a failure context at compile time.

## 5. Non-Goals

- Exception-style unwinding across FFI.
- Replacing Result with failure for operations that must carry rich error payloads.
- Implicit conversion of every failure into a runtime panic.
- Speculative execution across side-effecting operations without explicit opt-in.

## 6. Target Users and Use Cases

- Application developers writing validation-heavy parsing, lookup, and game-logic code.
- Library authors exposing partial APIs such as safe indexing and parsers.
- Compiler maintainers implementing control-flow lowering and diagnostics.

## 7. Verse Semantics to Adopt

- Failable expressions either succeed with a value or produce no value; they do not throw.
- The query operator `?` turns `false` into failure and every other value into success.
- `<decides>` marks a function whose body is a failure context.
- Failure contexts include `if` conditions, `for` domains, and `first` clauses.
- Conditions may bind values (`if (x := a[i])`) and subsequent clauses see earlier bindings.
- Speculative execution lets failed branches roll back in controlled contexts.

## 8. Proposed Kova Syntax and Example

```kova
fn find_positive(items: []i32, index: i32) -> Option[i32] {
    if (value := items[index]?, value > 0) {
        return Some(value)
    }
    None
}

fn validate_age(age: i32) -> bool decides {
    age >= 0
    age <= 150
}
```

## 9. Language and Compiler Requirements

- Parser must add `decides` as an effect clause and `?` as a postfix query operator.
- Sema must track failable expressions and require a failure context.
- Sema must prove that each branch of a failable `if` binds variables consistently.
- Codegen must lower failure to explicit success flags and branch targets, not setjmp/longjmp.
- Borrow checking must define rollback behavior for speculative evaluation.
- Error messages must identify the nearest enclosing failure context.

## 10. Runtime and ABI Requirements

- No runtime exception object is required; failure is represented by control flow.
- Optional stack unwinding metadata may be emitted for debuggers but must not drive semantics.
- Existing Option and Result layouts must remain ABI-stable.
- Failable FFI calls must be wrapped by explicit adapters.

## 11. Diagnostics and Error Messages

- `E-FAIL-CTX`: failable expression used outside a failure context.
- `E-FAIL-BIND`: a variable bound in one condition clause is used in a branch where it may not exist.
- `E-FAIL-EFFECT`: a function calls a `decides` function without declaring `decides`.
- `E-FAIL-SPEC`: speculative execution contains an unapproved side effect.

## 12. Acceptance Criteria

- A program using chained `if (x := lookup[k], x > 0)` compiles and runs.
- A failable expression outside a failure context is rejected with `E-FAIL-CTX`.
- `decides` functions propagate failure to callers.
- Array indexing failure does not terminate the process.
- Existing Result-based programs continue to compile unchanged.

## 13. Test Coverage

- Parser tests for `?` and `decides`.
- Sema positive and negative tests for failure contexts and bindings.
- Codegen tests for success-flag lowering.
- Integration tests for safe indexing, lookup chains, and `first`.
- Regression suite for Option/Result interoperability.

## 14. Migration and Compatibility

Failure is additive. Existing `?` error propagation keeps its meaning. Developers may opt into failure contexts incrementally. A compatibility lint should suggest failure syntax for repetitive `if let` validation, but no existing code is rewritten automatically.

## 15. Safety and Security

Failure must never skip destructors or leak owned resources. Speculative execution must be restricted to pure or explicitly rollback-capable operations.

## 16. Performance Considerations

Failure checks should compile to predictable branches. The common path should not allocate. Chained conditions should avoid repeated bounds checks when the compiler can prove them.

## 17. Risks and Mitigations

- Interaction between failure and Result can confuse users; documentation must clearly separate the two.
- Speculative execution can duplicate side effects if not constrained.
- Deeply chained failure contexts may produce complex control-flow graphs.
- Generics and trait objects may need effect-aware bounds.

## 18. Rollout Plan

Start with `?`, `decides`, and failure contexts in `if`/`while`; add `for` and `first` after sema stabilization. Ship behind a feature flag until the negative diagnostic suite is complete.

## 19. Open Questions

- Should `?` on a Result unwrap the success value or preserve existing error propagation?
- Is speculative execution required for v1, or can it be a later extension?
- How should failure interact with async cancellation?
