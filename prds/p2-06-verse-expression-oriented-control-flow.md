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

**Status: implemented** (`feat(p2-06)`), with the deviations recorded in
[section 20](#20-deviations-recorded-at-implementation). Builds on existing
expression parsing and codegen.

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

## 20. Deviations recorded at implementation

1. **`first(...)` is not implemented.** Section 8 proposes
   `first (item in inventory, is_weapon(item)) { item }`. Nothing in Kova spells
   it, its failure semantics ("yields the first successful iteration value or
   fails") belong to the failure-as-control-flow model of PRD p4-03, and no
   acceptance criterion in section 12 names it. The expression forms that do
   have a settled meaning are implemented; `first` is left to p4-03.

2. **`while` and `loop` have no expression spelling.** Section 7 says "a loop
   expression yields an array of body values", but a `while` may run zero times
   and has no iteration to collect from, so it would have no value and no length.
   Both are rejected in value position with `E-EXPR-EMPTY` at the keyword, which
   answers section 19's "what is the type of a loop that may run zero times?"
   for the loops that exist: a `for` yields `Vec<T>` (possibly empty), a `while`
   or a `loop` yields nothing and is refused rather than silently yielding a
   unit. Section 5's non-goal "making every loop a value if it may run zero times
   without an explicit default" is respected — a `for` needs no default because
   its length is its iteration count.

3. **`break` and `continue` carry no values; `break <expr>` is an error.**
   Section 19 asks whether break values should be supported in v1. They are not:
   a collecting loop's value is the vector it built, so there is no channel for a
   break value to travel through. `break 99` used to type-check and then discard
   the `99`; it is now rejected with `E-EXPR-BREAK`, one of the codes section 11
   names.

4. **`E-EXPR-BRANCH` and `E-EXPR-EXHAUST` were not registered as new codes.**
   Both conditions already had codes before this PRD — mismatched `if` branches
   are `E-TYPE-023` ("if/else branches have mismatched types: &str vs i32") and a
   non-exhaustive value-producing `match` uses the exhaustiveness codes landed by
   p1-04/p1-05 — and re-spelling them would have changed messages the existing
   fixtures pin. The two conditions section 11 lists are enforced; only the
   vocabulary differs, and no emitted diagnostic is left without a registered
   code.

5. **A non-iterable domain in a `for` expression reuses `E-CALL-079`**, the code
   the comprehension lowering already uses for "this domain is not iterable",
   with the message naming the `for` expression. Its registry summary was widened
   to cover both spellings. A *statement* `for` over a non-iterable still runs
   zero times silently; only the value-producing spelling must name an iterable,
   because for it an empty vector with no explanation is not an acceptable answer.

6. **The collected vector is heap-allocated and grown by `kova_vec_push`.** It
   starts as `{ i8* null, i64 0, i64 0 }` (exactly what `Vec::new[T]()` builds),
   so a zero-iteration loop yields a usable empty vector. Section 16 asks for
   "stack allocation preferred for small loop results"; no small-size buffer is
   implemented, so a hot collecting loop pays one allocation plus its growth
   steps. The body is still evaluated exactly once per iteration, which is the
   other half of section 16's requirement.

7. **A `for` in *trailing statement* position is promoted to its block's value**
   when the block's declared value is a `Vec<T>`, or when nothing declares one but
   the block is already value-consuming (the body of another `for` expression, a
   match arm whose value is used). That is what makes a nested collection —
   `for i in 0..3 { for j in 0..=i { i * 10 + j } }` — readable without
   parentheses. The gate is deliberately narrow: `fn f() -> i32 { for ... }` keeps
   the `for` as a *statement* - its body values are discarded - rather than
   becoming "this body yields nothing to collect". The declared `i32` return is
   then simply unsatisfied, and Kova does not currently diagnose a function that
   declares a return type and never returns: a pre-existing gap this PRD neither
   creates nor closes (on the base commit `feat(p2-05)` the same program is
   accepted and prints `0 1 2 0`, identically to the tree that landed this PRD).

8. **A block in expression position marks itself value-consuming**, so a trailing
   `if`, `match` or `for` inside `{ ... }` delivers its value even when nothing
   declares the block's type. Before, `let pick = { if c { 1 } else { 2 } }` bound
   a `()`: the trailing `if` stayed a statement and its branch value was thrown
   away. This is section 4's "allow blocks in expression position" and section 7's
   "blocks create scopes and yield their last expression".

9. **A collected vector is read as a `Vec`, not by indexing it.** `v[i]` on a
   `Vec` is not an accepted spelling (a pre-existing rule, `E-CALL-077`), so the
   documented ways to read a collected value are `len(v)`, iterating it, passing
   `&v` where a `&[T]` is expected, and taking the view `v[..]`. The PRD's section
   8 example only reads the collection's length, so no acceptance criterion needs
   index syntax.
