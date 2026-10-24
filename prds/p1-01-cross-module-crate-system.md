# PRD: Cross-Module Crate System

## Priority and Implementation Order

- **Priority:** P1-01 (tier 1 of 4 — Foundation)
- **Tier rationale:** Blocking substrate. Every later PRD lowers onto these; a change here invalidates later work.
- **Why this position:** Every other PRD lands as code that spans modules. The module graph, visibility rules, import resolution and crate boundaries must be stable before feature work is layered on top of them, otherwise every later PRD needs to be re-validated against a moving module model.
- **Must be implemented after:** P1-00
- **Unblocks:** P1-03, P2-01, P4-08
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Define module discovery, `mod`/`use` resolution, visibility, inline modules, cycle detection, duplicate registration rules, and manifest-driven compilation.

## 2. Status and Relationship to Existing Kova

Implemented in Kova v1. Landed in the commit `verify(p1-01): cross-module crate system hardening`. This PRD expands the resolver contract and acceptance coverage.

**What was audited, criterion by criterion (§13):**

| Criterion | Implementation | Proof |
| --- | --- | --- |
| Multi-file projects build | `pkg/modloader` builds the graph from the entry file; `mod name;` searches `name.kova` then `name/mod.kova` | `test_module_imports`, `test_module_import_fs`, `test_module_import_io`, `sibling_import_test.go`, `modloader_test.go` |
| Inline modules work | `expandInlineModules` (pkg/sema/sema.go) gives every inline body a dotted path, depth first | `test_inline_mod`, `test_inline_mod_file_mod`, `test_inline_mod_shadow`, `test_inline_mod_std_use`, `test_inline_mod_walk`, `inline_mod_test.go`, `inline_mod_nested_test.go` |
| Cycles are rejected with a chain | `Loader.reportCycle` + `cycleChain` name every file on the cycle, at the `mod` that closes it | `test_import_cycle_mutual`, `test_import_cycle_nested`, `test_import_cycle_self`, `test_import_cycle_three`, `test_import_cycle_walk*`, `program5_cycle_*`, `cycle_test.go`, `cycle_walk_test.go` |
| Private access is rejected | private functions (`checker_calls.go`), constants (`constAccessible`) and — added here — types (`typeAccessible`) | `user_module_vis`, `test_const_private_qualified`, `test_const_private_array_len`, `private_type_xmod`, and the positive near-miss `pub_type_xmod` |
| Flat walk mode resolves std imports | directory entry compiles every `.kova` in sorted order, std search unchanged | `test_walk_std_use`, `test_walk_std_unknown`, `test_inline_mod_walk`, `walk_std_test.go`, `std_search_test.go` |

**Gaps found and what was done about them:**

1. **The five codes §12 names did not exist.** The compiler emitted `E-MOD-003` (cycle), `E-MOD-004` (module not found), `E-MOD-005` (std module not found), `E-TYPE-019` (duplicate module), `E-CALL-090` (private function) and `E-CONST-003` (private constant) instead. Since §12 assigns these conditions their codes, the constants, registry entries and seven emit sites were renamed to `E-MOD-CYCLE`, `E-MOD-NOTFOUND`, `E-MOD-DUP` and `E-USE-PRIVATE` (the two not-found variants and the two privacy variants each collapse onto one code: same condition, several call sites, §8). Twenty fixtures were migrated with the message text untouched; both suites stayed green, so the rename was identity-only.
2. **Private types were not enforced.** `let s: m::Secret = ...` against a non-`pub` struct type-checked and ran. `NamedType` now records its declared visibility and `resolveType`'s qualified-path branch reports `E-USE-PRIVATE`, the same rule private functions and constants already followed. Proven by `private_type_xmod` (rejected) and `pub_type_xmod` (one `pub` type reachable across modules, one private type still reachable by qualified path from inside its own module).
3. **Duplicate-module rejection had no test.** The behaviour existed; `test_dup_inline_module` now pins it with `E-MOD-DUP`.

**Deviations, recorded rather than left silent:**

- `E-MOD-PATH` is not emitted and not registered. §8 fixes the search order (`name.kova` before `name/mod.kova`), so resolution is deterministic and no "ambiguous module path" condition is reachable; shipping a registered-but-unused code would fail p1-00's unused-code invariant, and inventing a condition to justify it would contradict §8.
- Struct **fields** remain public by default: a field declared without `pub` is still readable across a module boundary. Enforcing per-field privacy is a language change, not a p1-01 fix — it rejects the field access in essentially every existing cross-module program (the whole integration suite went red when tried), because Kova structs have never required `pub` on fields. `pub` on a field is parsed and recorded so the check can be added by the PRD that specifies it. The README documents the current rule.
- `E-MOD-001` and `E-MOD-002` (a module file that was found but could not be read or parsed) are emitted but not named by §12; they are registered and documented in the README's module table.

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
