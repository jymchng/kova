# PRD: Verse-Inspired Code Evolution and Backward Compatibility

## Priority and Implementation Order

- **Priority:** P4-08 (tier 4 of 4 — Advanced and experimental)
- **Tier rationale:** Runtime, ABI or semantic rework. High risk and long horizon; sequenced by dependency, not by appeal.
- **Why this position:** Defines compatibility guarantees across serialized data, match exhaustiveness and module boundaries; it can only be specified once all three exist.
- **Must be implemented after:** P1-00, P1-01, P1-05, P4-06, P4-07
- **Unblocks:** no other PRD in this set (leaf feature)
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Define publication-time compatibility rules so published Kova APIs cannot break existing users, with deprecation phases and explicit breaking-change escape hatches.

## 2. Status and Relationship to Existing Kova

Proposed for Kova v1.x. Primarily a tooling, metadata, and language-policy feature.

## 3. Problem Statement

Kova libraries can change public APIs without a formal compatibility contract. Downstream code may break silently, and there is no standard way to deprecate or version public definitions.

## 4. Goals

- Record public API metadata at publication time.
- Reject incompatible changes to published modules.
- Require deprecation warnings before removals.
- Allow additive changes such as new fields with defaults.
- Permit effect refinement (fewer effects) but not effect expansion.
- Provide an explicit versioning and migration workflow.

## 5. Non-Goals

- Guaranteeing binary compatibility for all internal symbols.
- Preventing all source-level breakage.
- Automatic code rewriting for migrations.
- Cross-language ABI stability.

## 6. Target Users and Use Cases

- Library authors publishing reusable Kova modules.
- Application developers depending on published APIs.
- Tooling maintainers building package registries.

## 7. Verse Semantics to Adopt

- Published public definitions become durable contracts.
- Effects may become more pure over time, never less.
- Structs may add fields but must retain existing fields.
- Closed enums cannot gain values after publication.
- Deprecations warn before becoming errors.
- Publication-time checks reject incompatible updates.

## 8. Proposed Kova Syntax and Example

```kova
# published module metadata
module game_api {
    pub const VERSION: i32 = 2;
    #[deprecated(since = "1.4", note = "use new_score")]
    pub fn old_score() -> i32 { ... }
}
```

## 9. Language and Compiler Requirements

- Parser must support `deprecated` and publication attributes.
- Sema must compare current public API against prior metadata.
- Tooling must store and retrieve API snapshots.
- Effect changes must be checked for compatibility.
- Generic bounds and trait impls must be compared structurally.

## 10. Runtime and ABI Requirements

- Runtime metadata must expose version and API fingerprints.
- Dynamic loading must reject incompatible modules.
- Registry integration must support immutable versions.
- Migration tooling must be able to read old metadata.

## 11. Diagnostics and Error Messages

- `E-EVOLVE-REMOVE`: removing a published public item.
- `E-EVOLVE-TYPE`: changing a published type incompatibly.
- `E-EVOLVE-EFFECT`: adding effects to a published function.
- `W-EVOLVE-DEPRECATED`: use of a deprecated item.

## 12. Acceptance Criteria

- Removing a public function from a published module fails.
- Adding an optional field passes compatibility checks.
- Adding an effect to a public function fails.
- Deprecated items warn but still compile.
- API metadata round-trips through the registry.

## 13. Test Coverage

- Golden tests for API snapshot generation.
- Compatibility tests for add/remove/change cases.
- Deprecation warning tests.
- Registry integration tests.
- Negative tests for each evolution diagnostic.

## 14. Migration and Compatibility

Adopt metadata generation first in report-only mode. Then enforce for new publications. Existing modules get a grace period and a baseline snapshot.

## 15. Safety and Security

Compatibility checks must not be bypassable by visibility tricks, re-exports, or trait impl changes.

## 16. Performance Considerations

API comparison should be incremental and cached. Metadata size must remain modest.

## 17. Risks and Mitigations

- Strict rules may slow library evolution.
- API fingerprints can be unstable across compiler versions.
- Re-exports can obscure the true public surface.
- Registry availability becomes a dependency.

## 18. Rollout Plan

Phase 1: API metadata and reporting. Phase 2: enforcement for new packages. Phase 3: deprecation workflow and migration tooling.

## 19. Open Questions

- Should semantic versioning be mandatory?
- How are accidentally published items handled?
- Can compatibility checks run offline?
