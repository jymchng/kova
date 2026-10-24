# PRD: Cross-Module Crate System

## Priority and Implementation Order

- **Priority:** P1-01 (tier 1 of 4 — Foundation)
- **Tier rationale:** Blocking substrate. Every later PRD lowers onto these; a change here invalidates later work.
- **Why this position:** Every other PRD lands as code that spans modules. The module graph, visibility rules, import resolution and crate boundaries must be stable before feature work is layered on top of them, otherwise every later PRD needs to be re-validated against a moving module model.
- **Must be implemented after:** nothing — this is an entry point of the plan
- **Unblocks:** P2-01, P4-08
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Define module discovery, `mod`/`use` resolution, visibility, inline modules, cycle detection, duplicate registration rules, and manifest-driven compilation.

## 2. Status and Relationship to Existing Kova

Implemented in Kova v1. This PRD expands the resolver contract and acceptance coverage.

## 3. Problem Statement

Real programs span multiple files. Kova needs deterministic module discovery, visibility, and cycle detection; defects can silently accept invalid programs or reject valid ones.

## 4. Goals

- Load `foo.kova` or `foo/mod.kova`.
- Support inline `mod foo { ... }`.
- Support `use` and `pub`.
- Detect direct, indirect, and multi-module cycles.
- Prevent duplicate registration.
- Support std imports in flat walk mode.
- Support `kova.toml` manifests.

## 5. Non-Goals

- External package registries.
- Dynamic loading.
- Version solving.
- Remote modules.

## 6. Target Users and Use Cases

- Developers organizing multi-file projects.
- Library authors exposing APIs.
- Compiler maintainers.

## 7. Proposed Syntax

```kova
mod math {
    pub fn add(a: i32, b: i32) -> i32 { a + b }
}

use math::add

fn main() { println(add(2, 3)) }
```

## 8. Semantics

- Module identity is path-based.
- `mod foo;` searches `foo.kova` then `foo/mod.kova`.
- Private items are inaccessible across module boundaries.
- Shared dependencies load once.
- Import cycles are rejected with a chain.
- Inline modules follow the same visibility rules as file modules.

## 9. Implementation Approach

- Build a module graph from the entry file.
- Resolve `mod` declarations to paths.
- Load and register modules once.
- Resolve `use` imports against the graph.
- Run cycle detection before sema.

## 10. Compiler Changes

- Parser: `mod`, `use`, visibility.
- Module loader: discovery, canonicalization, cycle detection.
- Sema: import binding and visibility checks.
- Diagnostics: unresolved module/import chains.
- Manifest: module root configuration.

## 11. Runtime and ABI Changes

- No runtime changes; module resolution is compile-time.

## 12. Diagnostics and Error Messages

- `E-MOD-NOTFOUND`: module file missing.
- `E-MOD-CYCLE`: import cycle with chain.
- `E-MOD-DUP`: duplicate module registration.
- `E-USE-PRIVATE`: private item access.
- `E-MOD-PATH`: ambiguous module path.

## 13. Acceptance Criteria

- Multi-file projects build.
- Inline modules work.
- Cycles are rejected with a chain.
- Private access is rejected.
- Flat walk mode resolves std imports.

## 14. Test Coverage

- Module-discovery tests.
- Cycle tests.
- Visibility tests.
- Manifest tests.
- Cross-module integration tests.

## 15. Migration and Compatibility

Implemented. New discovery rules must preserve existing path identities.

## 16. Safety and Security

Resolver must not follow symlinks unpredictably or load untrusted paths outside the project root without policy.

## 17. Performance Considerations

Cache module metadata and avoid reparsing shared modules.

## 18. Risks and Mitigations

- Path ambiguity.
- Cycle detection complexity.
- Std discovery depending on cwd.
- Manifest/module root conflicts.

## 19. Rollout Plan

Maintain resolver tests; add package support behind manifest versioning.

## 20. Open Questions

- Should modules support re-exports?
- How are duplicate names across modules resolved?
- Can modules be conditionally compiled?
