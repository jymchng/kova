# PRD: Rust-Style if-let and while-let

## Priority and Implementation Order

- **Priority:** P2-08 (tier 2 of 4 — Fast ergonomics)
- **Tier rationale:** High value, low risk. Small parser/sema surface with few dependencies, done while the front end is stable.
- **Why this position:** Sugar over `match`; almost free once blocks are expressions and exhaustiveness exists, and it makes the parser's `if` handling final.
- **Must be implemented after:** P1-04, P2-06
- **Unblocks:** no other PRD in this set (leaf feature)
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Add `if let` and `while let` as concise conditional destructuring forms for Option, Result, and enum variants, reducing wildcard match boilerplate.

## 2. Status and Relationship to Existing Kova

Proposed for Kova v1.x. Parser and sema sugar over existing match/loop constructs.

## 3. Problem Statement

Matching one variant currently requires a full match with a wildcard arm, or nested `if` plus `match`. This obscures simple conditional extraction and makes loops over fallible iterators verbose.

## 4. Goals

- Support `if let pattern = expr { ... } else { ... }`.
- Support `while let pattern = expr { ... }`.
- Allow guards `if let Some(x) = opt if x > 0`.
- Bind variables only in the success branch.
- Integrate with exhaustiveness and ownership.
- Desugar to existing match/loop forms.

## 5. Non-Goals

- `let-else` in v1 (separate PRD if desired).
- Pattern matching in arbitrary boolean expressions.
- Implicit unwrapping of Option/Result.
- Loops that continue after a failed pattern.

## 6. Target Users and Use Cases

- Developers handling Option/Result values.
- Library authors writing iterator loops.
- Compiler maintainers implementing lowering.

## 7. Proposed Syntax

```kova
if let Some(value) = map.get(key) {
    println(value)
} else {
    println("missing")
}

while let Some(item) = iter.next() {
    process(item)
}
```

## 8. Semantics

- `if let` evaluates the scrutinee once, then tests the pattern.
- Bindings are in scope only in the success block.
- The `else` block does not see pattern bindings.
- `while let` repeats until the pattern fails.
- A guard may follow the pattern.
- The scrutinee is borrowed or moved according to normal rules.

## 9. Implementation Approach

- Add `IfLetExpr` and `WhileLetExpr` AST nodes.
- Parse `if let pattern = expr [if guard]` and `while let ...`.
- Sema reuse pattern binding and type checking.
- Desugar to match/loop during HIR lowering.
- Preserve source spans for diagnostics.

## 10. Compiler Changes

- Parser: distinguish `if let` from `if` condition.
- Sema: scope bindings and check guards.
- HIR: lower to match with a wildcard else arm.
- Codegen: reuse existing match/loop codegen.
- Borrow checker: apply normal scrutinee rules.

## 11. Runtime and Standard Library Changes

- No runtime changes.
- Iterator `next()` returns Option and is consumed normally.

## 12. Diagnostics and Error Messages

- `E-LET-PAT`: invalid pattern in if-let.
- `E-LET-GUARD`: guard is not bool.
- `E-LET-MOVE`: binding moves a value used later.
- `E-LET-EXHAUST`: warning when the else branch is unreachable.

## 13. Acceptance Criteria

- `if let Some(x)` binds and runs the success branch.
- The else branch runs on failure.
- `while let` iterates until failure.
- Guards filter matches.
- Bindings do not leak outside the block.

## 14. Test Coverage

- Parser tests for both forms.
- Sema tests for bindings and guards.
- HIR snapshot tests for desugaring.
- Integration tests for Option/Result loops.
- Negative tests for invalid patterns.

## 15. Migration and Compatibility

Additive. Existing match and loop code remains valid. A lint may suggest if-let for single-variant matches.

## 16. Safety and Security

Scrutinee evaluation must happen once. Moves must follow ownership rules. Guards must not observe partially moved values.

## 17. Performance Considerations

Desugars to the same code as an equivalent match; no additional runtime cost.

## 18. Risks and Mitigations

- Syntax overlaps with ordinary `if` conditions.
- Guard plus move semantics can confuse.
- `while let` with a failing iterator may loop forever if not advanced.
- Error messages may point to desugared code.

## 19. Rollout Plan

Implement `if let` first, then `while let`, then guards.

## 20. Open Questions

- Should `let-else` be included?
- Can if-let chains combine multiple patterns?
- How are refutable patterns diagnosed?
