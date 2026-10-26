# PRD: Verse-Inspired Effect Specifiers and Effect Inference

## Priority and Implementation Order

- **Priority:** P4-04 (tier 4 of 4 — Advanced and experimental)
- **Tier rationale:** Runtime, ABI or semantic rework. High risk and long horizon; sequenced by dependency, not by appeal.
- **Why this position:** Effect inference must observe the final set of effects, including failure and async. Specifying it earlier would mean specifying it twice.
- **Must be implemented after:** P1-00, P4-01, P4-03
- **Unblocks:** P4-05, P4-10
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Introduce an explicit, compiler-checked effect system that records reads, writes, allocation, failure, suspension, and divergence in function signatures, with inference for internal functions.

## 2. Status and Relationship to Existing Kova

Proposed for Kova v1.x. Effects are a cross-cutting language feature touching parser, sema, codegen, and documentation.

## 3. Problem Statement

Kova function signatures describe parameter and return types but not observable behavior. Callers cannot tell whether a function mutates state, allocates, may fail, or may suspend. This weakens API review, prevents some optimizations, and makes concurrency safety harder to reason about.

## 4. Goals

- Add effect specifiers such as `reads`, `writes`, `allocates`, `decides`, `suspends`, and `computes`.
- Check that callees' effects are covered by callers' declared effects.
- Infer effects for private functions where inference is unambiguous.
- Expose effect information in diagnostics and documentation.
- Enable purity-based optimizations for `computes` functions.

## 5. Non-Goals

- Full capability-based security effects in the first release.
- Formal effect polymorphism beyond documented generic bounds.
- Runtime enforcement of effects after compilation.
- Effect inference across separately compiled novas without metadata.

## 6. Target Users and Use Cases

- Library authors documenting API behavior.
- Reviewers reasoning about mutation and concurrency.
- Compiler maintainers implementing optimization and safety checks.

## 7. Verse Semantics to Adopt

- Effects are part of a function signature and are compiler-enforced contracts.
- Effect families include cardinality, heap, suspension, divergence, and prediction.
- Exclusive specifiers such as `computes` and `transacts` cannot be combined with conflicting exclusive specifiers.
- Additive specifiers such as `reads`, `writes`, and `decides` may be combined.
- Effect propagation requires callers to declare at least the callee's effects.

## 8. Proposed Kova Syntax and Example

```kova
fn score_bonus(streak: i32) -> i32 computes {
    streak * 100
}

fn add_points(board: &mut Scoreboard, n: i32) writes {
    board.score += n
}

fn load_level() -> Level reads allocates suspends {
    let data = read_asset("level")?
    parse_level(data)
}
```

## 9. Language and Compiler Requirements

- Parser must accept effect specifier lists after the return type.
- Sema must build an effect set for every function and check call sites.
- Sema must infer effects for unannotated private functions or require annotations.
- Effect subtyping must allow a function to declare fewer effects when safe.
- Generic functions must propagate effects through type parameters.
- Trait methods must declare effects and impl methods must not exceed them.

## 10. Runtime and ABI Requirements

- Effects are erased at runtime except where needed for async or allocation accounting.
- `computes` functions must not allocate or access mutable globals.
- Metadata must be emitted for separately compiled modules and documentation.
- Runtime diagnostics may report effect violations only in debug builds.

## 11. Diagnostics and Error Messages

- `E-EFFECT-MISSING`: caller does not declare an effect required by a callee.
- `E-EFFECT-CONFLICT`: incompatible exclusive effects are combined.
- `E-EFFECT-INFER`: inference cannot determine a stable effect set.
- `E-EFFECT-OVERRIDE`: impl method exceeds its trait's declared effects.

## 12. Acceptance Criteria

- A function that mutates state without `writes` is rejected.
- A `computes` function that allocates is rejected.
- Effect inference succeeds for a private helper called only by a `writes` function.
- Public APIs expose effects in generated documentation.
- Existing programs without effect annotations can be migrated with inferred defaults.

## 13. Test Coverage

- Parser tests for all specifiers.
- Sema tests for propagation, subtyping, exclusivity, and trait overrides.
- Codegen tests for erased metadata.
- Integration tests for reads/writes/allocates/computes combinations.
- Negative tests for each diagnostic.

## 14. Migration and Compatibility

Introduce effects in permissive mode: unannotated functions infer effects, and only explicit conflicts are errors. Tighten to required annotations in a later language edition.

## 15. Safety and Security

Effect checking must not be bypassed by function pointers, trait objects, closures, or FFI. Unsafe blocks must document the effects they hide.

## 16. Performance Considerations

`computes` enables memoization and parallelization. Effect metadata should be compact and should not bloat binaries.

## 17. Risks and Mitigations

- Effect inference can become global and slow.
- Trait object dispatch may hide effects.
- Users may find annotation burden high.
- Separate compilation requires stable effect metadata.

## 18. Rollout Plan

Phase 1: parser and explicit effects on free functions. Phase 2: inference and diagnostics. Phase 3: traits, closures, and FFI. Phase 4: optimization passes gated on `computes`.

## 19. Open Questions

- Should effects be part of function types or separate constraints?
- How should `allocates` interact with the GC?
- Can effects be inferred across modules?
