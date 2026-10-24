# PRD: Verse-Inspired Expression-Oriented Control Flow

## Priority and Implementation Order

- **Priority:** P2-06 (tier 2 of 4 — Fast ergonomics)
- **Tier rationale:** High value, low risk. Small parser/sema surface with few dependencies, done while the front end is stable.
- **Why this position:** Blocks-as-expressions remove the special-case codegen that `if let`, comprehensions, and the later failure/effect PRDs would otherwise each need. Cheapest while the CFG builder is still small.
- **Must be implemented after:** P1-00, P1-04
- **Unblocks:** P2-08, P2-10, P4-03, P4-05
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Make every control-flow construct an expression that produces a value, including if, match, loops, blocks, for, and first, so Kova code composes without temporary statements.

## 2. Status and Relationship to Existing Kova

Proposed for Kova v1.x. Builds on existing expression parsing and codegen.

## 3. Problem Statement

Kova still treats several control-flow forms as statements or requires explicit returns. This prevents concise value-producing code and forces temporary variables, especially for conditional initialization and collection building.

## 4. Goals

- Allow `if`, `match`, `block`, `for`, and `first` to produce values.
- Define consistent result types and unit fallbacks.
- Support `break`/`continue` with values where documented.
- Allow blocks in expression position.
- Make loops usable in collection construction.
- Preserve exhaustiveness and type safety.

## 5. Non-Goals

- Making every loop a value if it may run zero times without an explicit default.
- Implicit null for empty expressions.
- Changing statement syntax incompatibly.
- Full logic-programming search semantics.

## 6. Target Users and Use Cases

- Application developers writing concise data transformations.
- Library authors building iterators and combinators.
- Compiler maintainers implementing expression lowering.

## 7. Verse Semantics to Adopt

- Everything is an expression, including if, loops, declarations, and blocks.
- An if expression yields the value of the taken branch.
- A loop expression yields an array of body values.
- `first` yields the first successful iteration value or fails.
- Blocks create scopes and yield their last expression.

## 8. Proposed Kova Syntax and Example

```kova
let label = if score > 100 { "high" } else { "low" }
let doubled = for x in scores { x * 2 }
let first_weapon = first (item in inventory, is_weapon(item)) { item }
```

## 9. Language and Compiler Requirements

- Parser must allow control-flow forms in expression position.
- Sema must unify branch and loop element types.
- Sema must define the type of empty/zero-iteration loops.
- Codegen must emit phi nodes or result slots for expression values.
- Exhaustiveness checking must apply to value-producing matches.
- Break/continue value semantics must be specified.

## 10. Runtime and ABI Requirements

- Loop result arrays require allocation or stack buffers.
- `first` requires early-exit control flow.
- Debug info must map expression results to source.
- No hidden global state for loop accumulation.

## 11. Diagnostics and Error Messages

- `E-EXPR-BRANCH`: incompatible branch result types.
- `E-EXPR-EMPTY`: expression may produce no value without a default.
- `E-EXPR-BREAK`: break value used in an invalid context.
- `E-EXPR-EXHAUST`: value-producing match is not exhaustive.

## 12. Acceptance Criteria

- An if expression in a let binding compiles and runs.
- A for expression produces a collection of body values.
- A block expression yields its final expression.
- An empty value-producing loop requires an explicit default or is rejected.
- Match expression exhaustiveness is enforced.

## 13. Test Coverage

- Parser tests for expression-position control flow.
- Sema tests for result type unification.
- Codegen tests for phi/result slots.
- Integration tests for conditional and loop values.
- Negative tests for incompatible branches.

## 14. Migration and Compatibility

Most forms are additive. Existing statement-style control flow remains valid. A lint can suggest expression form where it removes temporary variables.

## 15. Safety and Security

Value-producing loops must not leak partially built collections on failure. Destructors must run on early exit.

## 16. Performance Considerations

Stack allocation should be preferred for small loop results. Avoid double evaluation of conditions and bodies.

## 17. Risks and Mitigations

- Result-type inference can become ambiguous.
- Loop-value allocation may surprise performance-sensitive users.
- Break/continue values complicate control-flow lowering.
- Interaction with failure and async constructs.

## 18. Rollout Plan

Start with if and block expressions, then match, then loops and `first`. Stabilize diagnostics before removing any statement-only restrictions.

## 19. Open Questions

- What is the type of a loop that may run zero times?
- Should break values be supported in v1?
- How do expression loops interact with cancellation?
