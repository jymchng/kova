# PRD: Python-Style Comprehensions and Generator Expressions

## Priority and Implementation Order

- **Priority:** P2-10 (tier 2 of 4 — Fast ergonomics)
- **Tier rationale:** High value, low risk. Small parser/sema surface with few dependencies, done while the front end is stable.
- **Why this position:** Eager comprehension lowering reuses ranges, block expressions and destructuring. Lazy/generator-backed variants are deliberately out of scope here: they follow the generator PRD (P3-11) rather than preceding it.
- **Must be implemented after:** P1-00, P2-04, P2-05, P2-06
- **Unblocks:** no other PRD in this set (leaf feature)
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Add concise list, map, and set comprehensions with filters and nested iteration, plus a lazy generator-expression form, while preserving Kova's static typing and ownership rules.

## 2. Status and Relationship to Existing Kova

Proposed for Kova v1.x. This is primarily parser/sema/codegen sugar over existing collection and iterator APIs; no runtime ABI change is required for the eager forms.

## 3. Problem Statement

Kova requires explicit loops and temporary mutable collections for common transformations. This makes data-processing code noisy, encourages index-based loops, and obscures intent. Python comprehensions show that a compact expression can express map/filter/flat-map patterns without sacrificing readability.

## 4. Goals

- Support list comprehensions `[expr for x in iterable if cond]`.
- Support map comprehensions `{k: v for k, v in pairs if cond}`.
- Support set comprehensions where a set type exists.
- Support nested `for` clauses and multiple filters.
- Evaluate clauses left-to-right with lexical scoping.
- Provide a lazy generator-expression form for streaming.

## 5. Non-Goals

- Implicit parallelism in comprehensions.
- A general-purpose macro system.
- Changing existing loop semantics.
- Unbounded lazy streams without backpressure.

## 6. Target Users and Use Cases

- Application developers transforming collections.
- Library authors writing iterator adapters.
- Compiler maintainers implementing lowering and diagnostics.

## 7. Proposed Syntax

```kova
let squares = [x * x for x in 0..10 if x % 2 == 0]
let index = {name: len(name) for name in names}
let pairs = [(x, y) for x in xs for y in ys if x < y]
let lazy = (x * 2 for x in xs if x > 0)
```

## 8. Semantics

- The first clause introduces the element variable; later clauses may reference earlier variables.
- Filters are evaluated in source order and short-circuit the current element.
- The result type is inferred from the element expression.
- Generator expressions produce a lazy iterator that borrows or owns captured values according to normal rules.
- Break/continue/return inside a comprehension are rejected; use a normal loop.

## 9. Implementation Approach

- Add `ComprehensionExpr` and `GeneratorExpr` AST nodes with ordered clauses.
- Parse `[`/`{`/`(` forms and disambiguate from literals by looking for `for`.
- Desugar eager forms to a hidden accumulator plus nested loops during sema or an early HIR pass.
- Desugar lazy forms to an iterator state machine or closure chain.
- Reuse existing `Vec`, `HashMap`, and iterator builtins rather than adding new runtime primitives.

## 10. Compiler Changes

- Lexer: no new tokens; `for`, `if`, and braces already exist.
- Parser: precedence for element expression versus clauses; support tuple targets.
- Sema: create a nested scope per clause, infer element/key/value types, and check filters are bool.
- HIR: lower to explicit loops with a synthetic result variable.
- Codegen: emit existing `Vec::push` / map insert calls and reserve capacity when the length is known.

## 11. Runtime and Standard Library Changes

- No new runtime functions for eager comprehensions.
- Lazy generators need an iterator protocol or reuse the closure-based iterator API.
- Borrowed iterables must not outlive the comprehension result unless the result is lazy and owns them.

## 12. Diagnostics and Error Messages

- `E-COMP-PARSE`: ambiguous comprehension header.
- `E-COMP-FILTER`: filter expression is not `bool`.
- `E-COMP-SCOPE`: clause variable used before declaration.
- `E-COMP-CONTROL`: break/continue/return inside a comprehension.
- `E-COMP-LAZY`: lazy result escapes borrowed data.

## 13. Acceptance Criteria

- A filtered list comprehension compiles and produces the expected Vec.
- A nested comprehension evaluates clauses in the documented order.
- A map comprehension infers key and value types.
- A generator expression yields values lazily without materializing the input.
- Invalid filter and scope uses produce the documented diagnostics.

## 14. Test Coverage

- Parser tests for each bracket form and nested clauses.
- Sema tests for scope, inference, and filter typing.
- Codegen snapshot tests for desugared loops.
- Integration tests for list/map/set and lazy generators.
- Negative tests for control-flow and borrow errors.

## 15. Migration and Compatibility

Purely additive. Existing loops remain valid. A lint may suggest comprehensions for simple map/filter loops, but no automatic rewrite is required.

## 16. Safety and Security

Desugaring must preserve ownership and drop order. Lazy generators must not capture references that can dangle. Evaluation order must be deterministic.

## 17. Performance Considerations

Eager comprehensions should reserve capacity when the source length is known. Lazy generators should avoid intermediate collections. Nested loops must not re-evaluate invariant expressions.

## 18. Risks and Mitigations

- Ambiguity between map literals and map comprehensions.
- Lazy generator lifetime errors can be subtle.
- Deep nesting may produce large HIR.
- Set support depends on the standard library.

## 19. Rollout Plan

Implement eager list and map comprehensions first, then nested clauses, then lazy generator expressions. Keep the desugaring pass isolated so diagnostics remain source-mapped.

## 20. Open Questions

- Should set comprehensions ship before a standard Set type exists?
- Can comprehensions contain `await`?
- Should lazy generators be a separate PRD?
