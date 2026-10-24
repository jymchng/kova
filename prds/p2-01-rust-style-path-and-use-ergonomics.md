# PRD: Rust-Style Path and Use Ergonomics

## Priority and Implementation Order

- **Priority:** P2-01 (tier 2 of 4 — Fast ergonomics)
- **Tier rationale:** High value, low risk. Small parser/sema surface with few dependencies, done while the front end is stable.
- **Why this position:** Cheap parser and resolver work that sits directly on the P1 module system. It shortens every example and test written for the remaining 38 PRDs, so it pays for itself almost immediately.
- **Must be implemented after:** P1-00, P1-01
- **Unblocks:** no other PRD in this set (leaf feature)
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Improve module paths and `use` imports with grouped imports, aliases, nested paths, and concise re-exports, making large Kova codebases easier to navigate.

## 2. Status and Relationship to Existing Kova

Proposed for Kova v1.x. Parser and module-loader changes.

## 3. Problem Statement

Kova imports are verbose and repetitive, especially when many items come from the same module. Long paths clutter signatures and make refactoring harder. Rust-style `use` grouping and aliases improve readability.

## 4. Goals

- Support grouped imports `use std::{io, fs};`.
- Support aliases `use path::Item as Alias;`.
- Support nested groups `use std::{io::{self, Read}};`.
- Support re-exports `pub use`.
- Support relative and absolute path prefixes consistently.
- Improve unresolved-path diagnostics.

## 5. Non-Goals

- Glob imports in v1 unless explicitly enabled.
- Dynamic module loading.
- Package registry integration.
- Implicit prelude changes.

## 6. Target Users and Use Cases

- Developers organizing multi-file projects.
- Library authors exposing public APIs.
- Compiler maintainers implementing module resolution.

## 7. Proposed Syntax

```kova
use std::{io::{self, Read}, collections::HashMap as Map}
use crate::config::{Config, load as load_config}
pub use crate::api::Client
```

## 8. Semantics

- Grouped imports expand to individual imports.
- `self` in a group imports the module itself.
- Aliases are local to the importing module.
- `pub use` re-exports the imported item.
- Duplicate imports with different aliases are allowed; duplicate names are not.
- Paths resolve relative to the current module unless prefixed.

## 9. Implementation Approach

- Extend the `use` parser to support nested groups, aliases, and `self`.
- Expand groups into a canonical import list during parsing or an early pass.
- Resolve imports in the module loader with cycle detection.
- Record re-exports in module metadata.
- Improve diagnostics with the full expansion path.

## 10. Compiler Changes

- Parser: use-tree grammar.
- Module loader: canonicalize and resolve imports.
- Sema: alias binding and visibility checks.
- Codegen: names are resolved before codegen.
- Diagnostics: show the original and expanded path.

## 11. Runtime and Standard Library Changes

- No runtime changes.

## 12. Diagnostics and Error Messages

- `E-USE-UNRESOLVED`: path does not resolve.
- `E-USE-DUP`: duplicate imported name.
- `E-USE-VIS`: private item imported.
- `E-USE-CYCLE`: import cycle.
- `E-USE-GLOB`: glob import not enabled.

## 13. Acceptance Criteria

- Grouped imports resolve correctly.
- Aliases work in type and value positions.
- `self` imports the module.
- Re-exports are visible to downstream modules.
- Unresolved paths produce clear diagnostics.

## 14. Test Coverage

- Parser tests for use trees.
- Module-loader tests for resolution and cycles.
- Visibility tests.
- Integration tests for multi-file projects.
- Negative tests for duplicate/unresolved imports.

## 15. Migration and Compatibility

Additive. Existing single imports remain valid. A formatter can group imports automatically.

## 16. Safety and Security

Re-exports must respect visibility. Import cycles must be detected deterministically.

## 17. Performance Considerations

Import expansion is compile-time; resolution should be cached per module.

## 18. Risks and Mitigations

- Use-tree grammar complexity.
- Glob imports can create ambiguity.
- Re-export cycles.
- Diagnostics may be confusing for nested groups.

## 19. Rollout Plan

Start with grouped imports and aliases, then nested groups, then re-exports.

## 20. Open Questions

- Should glob imports be supported?
- How are conflicting aliases handled?
- Can `use` appear inside functions?
