# PRD: Rust-Style if-let and while-let

## Priority and Implementation Order

- **Priority:** P2-08 (tier 2 of 4 — Fast ergonomics)
- **Tier rationale:** High value, low risk. Small parser/sema surface with few dependencies, done while the front end is stable.
- **Why this position:** Sugar over `match`; almost free once blocks are expressions and exhaustiveness exists, and it makes the parser's `if` handling final.
- **Must be implemented after:** P1-00, P1-04, P2-06
- **Unblocks:** P4-03
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Add `if let` and `while let` as concise conditional destructuring forms for Option, Result, and enum variants, reducing wildcard match boilerplate.

## 2. Status and Relationship to Existing Kova

**Status: implemented** (`feat(p2-08)`), with the deviations recorded in
[section 21](#21-deviations-recorded-at-implementation). Both spellings are
sugar over the match and the loop they stand for, and they are resolved by the
parser into those nodes
(`pkg/parser/parser_statements.go`), so the pattern rules, guards, ownership,
exhaustiveness and lowering are the matcher's own and are not reimplemented. The
one thing the sugar adds is `ast.MatchArm.Origin`, which is how the
exhaustiveness checker tells an arm a user wrote from the total arm the compiler
contributed; nothing else in the front end changed.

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

## 21. Deviations Recorded at Implementation

Section 9 suggests new `IfLetExpr`/`WhileLetExpr` AST nodes and a lowering in
"HIR". Neither was needed, and both would have been a second implementation of
things that already work: the parser resolves the sugar into the match and the
loop it means, so there is exactly one pattern checker, one guard lowering, one
ownership pass and one emitter path. The rest is the list of what section 12's
diagnostics became.

1. **There are no `IfLet*` AST nodes; the parser desugars.** `if let p = e { a }
   else { b }` is a `*ast.MatchStmt`/`*ast.MatchExpr` with the user's arm first
   and one total arm for the failure path; `while let p = e { a }` is a
   `*ast.LoopStmt` whose body is that match and whose failure arm is `break`.
   `ast.ArmOrigin` (`ArmWritten`, `ArmLetElse`, `ArmLetFallthrough`) records which
   arm is which, and is the only addition to the AST. Section 14's "HIR snapshot
   tests for desugaring" are therefore parser tests
   (`pkg/parser/parser_if_let_test.go`): the desugaring is complete before the
   HIR exists, and a snapshot of a synthesized tree would pin nothing a reader
   could check.

2. **`E-LET-PAT` is not added.** A pattern of the wrong shape is the matcher's
   diagnostic, not a new condition: `if let Some(v) = 5` is `E-CALL-053`
   ("Some pattern requires an Option<T> scrutinee, got i32"), a sequence
   pattern's arity is `E-UNPACK-ARITY`, a struct field is `E-UNPACK-FIELD`, and a
   duplicate binding is `E-UNPACK-DUP`. Two codes for one condition is a second
   thing to keep in sync (the p2-07 deviation record argues the same point).

3. **`E-LET-GUARD` is not added.** A guard is the match arm's guard, so
   `if let Some(v) = o if v` reports `E-MATCH-004` ("match guard must be bool")
   from the one place guards are checked, with the guard's own span. A separate
   code would mean a second guard check for the sugar to drift against.

4. **`E-LET-MOVE` is not added.** The scrutinee is an ordinary expression, so
   moving it is `E-BORROW-MOVE`/`E-BORROW-MOVED` with the location the ownership
   pass already produces. Section 8's "the scrutinee is borrowed or moved
   according to normal rules" is exactly what reusing the match gives.

5. **`E-LET-EXHAUST` became `W-LET-EXHAUST`, and it fires only for an `else`.**
   Section 12 calls it a warning, and it is one: an irrefutable pattern makes the
   `else` the user wrote dead. It is *not* reported when no `else` was written —
   the only unreachable arm there is the compiler's own total arm, which is not
   something a reader can act on, and warning about it would fire on every plain
   `if let x = e { .. }`. That distinction is what `ast.ArmOrigin` exists for.

   It also does not depend on the scrutinee being an enum: the desugaring is
   `match e { p => a, _ => b }`, so a pattern that cannot fail leaves the `_` arm
   nothing to match whether `e` is an `Option`, an `int`, a struct or a tuple, and
   `if let x = 5 { .. } else { .. }` warns exactly as the `Option` spelling does.
   The exhaustiveness pass returns early for a scrutinee type it cannot enumerate,
   so `checkMatchExhaustive` reports this one arm *before* that early return: the
   deadness of an `if let`'s `else` is not a judgement about the type's
   constructors, and a plain `match` over a non-enumerable type keeps its
   documented silence. Pinned by `pkg/sema/checker_if_let_test.go`
   (`TestIfLetElseIsDeadWhateverTheScrutineeType`, `…StaysQuietWhenItCanRun`,
   `TestMatchOverNonEnumerableScrutineeStaysSilent`) and by
   `tests/integration/test_if_let_else_unreachable_scalar.kova`. A sequence
   pattern is the one shape `patternCoverage` does not call irrefutable —
   `[a, ..rest]` needs at least one element — so an `else` after one stays
   unreported.

6. **`while let` has no value, and a `while let` guard is part of the condition.**
   Section 4 lists guards for both spellings; a guard on `while let` is the
   pattern arm's guard, so the loop stops at the first value that fails it rather
   than skipping it (a filter would need the body to re-test). Like `while`, the
   loop has no expression form: `let v = while let ..` is `E-EXPR-EMPTY`.

7. **`let-else` is not implemented**, as section 5 already says. `if let p = e
   { .. } else { .. }` is the form that exists.

8. **An `else if let` chain is one arm deep, not a new chain node.** The nested
   conditional is the `else` block's value, which is how an `if`/`else if` chain
   already delivers one value; `checkElseBranch` gained a `*ast.MatchStmt` case so
   the mixed spelling reaches the same place.
