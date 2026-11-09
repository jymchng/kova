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

**Implemented.** The parser records the full use tree (groups, aliases, nested
groups, `self`, `super`, `nova`, glob); `pkg/sema/use_tree.go` expands it into a
canonical import list and resolves it against the module tree, and the checker
reads the resulting bindings back in value, type, constant and qualifier
position (`pkg/sema/checker_imports.go`).

What the pre-implementation compiler did with the same source, recorded because
each of these was a silent or misleading failure rather than a missing feature:
a grouped import parsed and bound *nothing* (the first `Parts` list of the
declaration was the only one the resolver read, so `use std::{string, io};` left
`is_ascii` unknown), an item imported from a sibling module was
`E-CALL-114 unknown function add` (the binding was recorded but never read), an
alias appeared to work only when a built-in happened to share the leaf name, and
`pub use facade::x` was rejected as `unresolved module path`.

Deviations from the original spec, both recorded rather than silent:

- **Standard-library members of a group are loaded, not just bound.** Binding a
  name is useless if the module it names was never read, and `pkg/modloader`'s
  `loadStdUse` only ever looked at the first `Parts` list of a declaration. It
  now expands the same tree (`expandStdUseTree`) and loads, for each member, the
  *longest prefix that names an existing standard-library module* — so
  `use std::{string, io};` loads both files, `use std::collections::sum;` loads
  `std/collections.kova` and leaves `sum` to the resolver, and
  `use std::io::{self, Read}` loads `std/io.kova` once for both members —
  loading happens before resolution and does not care whether a member names an
  item, which is why that spelling loads and then reports `Read`
  (`std/io.kova` declares no such item; §7 shows the shipped members). A
  member that names no module keeps its source-spanned
  `standard-library module 'std::nope' not found` diagnostic.
- **Built-in types are not importable.** §7's example writes
  `collections::HashMap as Map`, but `HashMap`, `Vec`, `Set`, `String`, `Option`
  and `Result` are compiler built-ins in Kova, not items of a module, so
  `use std::collections::HashMap as Map;` is rejected by `E-USE-UNRESOLVED`
  (`module 'std::collections' declares no item 'HashMap' and does not re-export
  one`). Importing a built-in would also have to rename its constructors and
  associated functions (`Map::new[i32, i32]()`), which is a change to the
  built-in type system and not to import ergonomics. Write the built-in name
  directly.

One rule the first cut got wrong, fixed here rather than left as a limitation:
an import **selects**. The bindings were read back only after the nova-wide
short-name slot had been consulted, so `use nova::right::value;` followed by
`value()` called another module's `value` — a program naming one item and
running another, and silent. Constants already had the right order
(`importedConst` before `Symbols.Consts`), which is how the inconsistency
surfaced. Function and type position now consult the module's bindings first;
the nova-wide fallback remains for names a module did not import.

## 3. Problem Statement

Kova imports are verbose and repetitive, especially when many items come from the same module. Long paths clutter signatures and make refactoring harder. Rust-style `use` grouping and aliases improve readability.

## 4. Goals

- Support grouped imports `use std::{io, fs};`.
- Support aliases `use path::Item as Alias;`.
- Support nested groups `use std::{io::{self, print}};` — the *syntax* the spec
  spelled with `Read`, which `std/io.kova` does not declare; §7 records why the
  shipped example names members that exist.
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
use nova::config::{Config, load as load_config}
pub use nova::api::Client
```

*Not as written:* the first line is the original spec's spelling, and it is
rejected — `std::io` declares no `Read`, and `HashMap` is a compiler built-in
rather than an item of `std::collections` (§2 records both deviations). The
shipped spelling of that line is `use std::{io::{self, print}, string};`; the
working example, which is also the acceptance program, is under `## Standard
Library` → `### Use trees` in README.md.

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
- `E-NAME-008`: the path is written with the retired root prefix, `crate::`
  (rejected, not aliased; the message names `nova::`). Covered by
  `pkg/parser/parser_nova_prefix_test.go:TestParseRejectsRetiredRootPrefix` and
  `TestParseRetiredRootPrefixNamesTheReplacement` (reported at the head of a
  `use`, expression, type and pattern path, with the replacement in the text),
  `pkg/sema/nova_root_test.go:TestRetiredRootPrefixIsRejected` (the import binds
  nothing) and `TestRetiredRootPrefixRejectedInExpressionAndTypePath` (the old
  spelling was accepted in those positions by an accidental fallback, so
  rejecting only the `use` form would have left it half-alive), and the negative
  integration fixture `tests/integration/use_nova_prefix_rejected`.

## 13. Acceptance Criteria

- Grouped imports resolve correctly. **Covered by**
  `pkg/sema/use_tree_test.go:TestGroupedUseTreeBindsEveryMember` (asserts the
  three bindings the group produces, and their source module/name),
  `TestNestedGroupImportsInnermostMember`, and
  `tests/integration/use_tree/` (a multi-file program that compiles and runs).
  Mutation-checked: dropping group members in `expandUseTree` fails all three.
- Aliases work in type and value positions. **Covered by**
  `TestUseAliasWorksInTypeAndValuePosition` (one alias naming a type, one naming
  a function) and the integration case. Mutation-checked: removing the
  type-position import lookup makes it fail with `unknown type W`.
- `self` imports the module. **Covered by** `TestUseSelfMemberImportsModule`,
  which also asserts the binding is recorded as a module rather than an item,
  and by the integration case, whose `self` binding is then used as the
  qualifier `utils::plus(1, 2)`.
- Re-exports are visible to downstream modules. **Covered by**
  `TestReexportVisibleDownstream` (item, including an aliased re-export) and
  `TestReexportedModuleIsVisibleDownstream` (`pub use nova::io::{self}` then
  `use facade::io::shout`). Mutation-checked: removing the re-export follow
  fails both.
- Unresolved paths produce clear diagnostics. **Covered by**
  `TestUseUnresolvedItemDiagnostic` (`E-USE-UNRESOLVED`),
  `TestUseUnresolvedModuleDiagnostic` (`E-NAME-007`),
  `TestUseDuplicateNameDiagnostic` (`E-USE-DUP`),
  `TestUsePrivateItemDiagnostic` (`E-USE-VIS`),
  `TestUseGlobRejected` (`E-USE-GLOB`),
  `TestUseReexportCycleDiagnostic` (`E-USE-CYCLE`), and
  `TestBrokenReexportChainIsNotACycle`, which pins the difference between a
  chain that ends nowhere and one that loops — the two shared a message before
  it was written.
- An imported name selects the item the import names. **Covered by**
  `pkg/sema/use_tree_precedence_test.go` in three positions —
  `TestImportSelectsOverNovaWideFunction` (the same-name rival returns a
  different type, so `let s: String = value();` type-checks only if the import
  answered), `TestImportSelectsOverNovaWideType` (the literal must use the
  imported struct's field), `TestImportSelectsOverNovaWideConst` — plus
  `TestImportedTypeFieldOfOtherModuleIsRejected` (the *other* module's field is
  not a field of the imported type) and `TestNovaWideShortNameStillResolves`
  (the fallback an unimported name relies on is intact). Mutation-checked: with
  the nova-wide slot consulted first, the function and type tests fail.
- The documented example is the program the suite runs. **Covered by**
  `pkg/harness/TestReadmeUseTreeExampleIsTheAcceptanceProgram`, which compares
  the `## Standard Library` → `### Use trees` program block to
  `tests/acceptance/program5_use_tree/main.kova` statement by statement, and by
  `TestReadmeUseTreeFacadeSnippetIsTheAcceptanceModule`, which compares the
  section's *second* block — the one-line `facade.kova` the page says "is what
  makes the second line work" — to that file, and which fails if the section
  grows a third block without a guard. Before the first of them existed the page
  showed `use std::{io::{self, Read}, collections::HashMap as Map};`, which the
  compiler rejects with two `E-USE-UNRESOLVED` errors; the second closed the
  matching hole on the facade line, where a drifted `plus`→`add` rename would
  have changed the printed number rather than producing a diagnostic.

## 14. Test Coverage

- Parser tests for use trees: `pkg/parser/parser_use_tree_test.go` — grouped,
  aliased, nested-with-`self`, the three path keywords, glob, `pub use`.
- Resolution and cycle behaviour: `pkg/sema/use_tree_test.go` — re-export
  chains, a re-exported module, a chain that loops and a chain that ends
  nowhere. Module *loading* is unchanged by this PRD and keeps
  `pkg/modloader`'s cycle tests.
- Binding precedence: `pkg/sema/use_tree_precedence_test.go` — the import wins
  over a same-named nova-wide item in value, type and constant position, and
  the fallback still answers where nothing was imported.
- Visibility tests: `TestUsePrivateItemDiagnostic`.
- Integration tests for multi-file projects: `tests/integration/use_tree/`.
- Acceptance program: `tests/acceptance/program5_use_tree/` — a nova that
  compiles, links and *runs*, covering a group with aliased members, the `self`
  member, two records that exist only as re-exports, a grouped `std::` import
  and an import that selects between two same-named `pub` functions. Three
  mutations were applied and each turned it red: dropping the aliased group
  member (`E-CALL-114 unknown function sum`), dropping `string` from the std
  group (`E-CALL-114 unknown function is_ascii`), and restoring the
  nova-wide-first precedence (prints 99 where the recording is 2).
- Negative tests for duplicate/unresolved imports:
  `TestUseDuplicateNameDiagnostic`, `TestUseUnresolvedItemDiagnostic`,
  `TestUseUnresolvedModuleDiagnostic`, and the
  `tests/integration/use_tree_glob/` fixture.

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

- Should glob imports be supported? **No, not in this version.** `use a::*` is
  rejected by name: `E-USE-GLOB`, "glob import `utils::*` is not enabled; name
  the imported items explicitly", instead of binding everything the source
  module happens to declare, which is what a glob would have done silently.
  Nothing in `tests/` or `std/` uses one.
- How are conflicting aliases handled? **One local name, one item.** A second
  `use` that binds the same name to a *different* module or item is `E-USE-DUP`
  at the second declaration, naming the binding it collides with; importing the
  same item twice under the same name is accepted, since it changes nothing.
  Two *different* aliases for one item remain legal, which is the case the PRD
  asks for.
- Can `use` appear inside functions? **No.** `use` stays an item, as it was
  before this PRD. Accepting it in a block would need block-scoped import
  bindings, and the checker's scopes carry locals, not modules; that is a
  separate change, not a parser relaxation.

## 21. What Implementation Taught This PRD

The PRD asks for a canonical expansion "during parsing or an early pass". It is
done in `pkg/sema`, not in the parser, for one reason: an expansion has to know
the module tree to give `self`, `super` and `nova` a meaning, and the parser has
no module tree. The parser therefore only records the tree, and the resolver
decides. This also keeps `use` diagnostics next to the module diagnostics that
share their vocabulary.

Two rules the PRD does not state but the shipped behaviour requires:

- A path the module tree consumes *entirely* names a module, not an item in it.
  Without that rule `use std::string;` and `use self;`-style members have to be
  special-cased, and `use nova::utils;` (a module) is indistinguishable from
  `use nova::utils::add` (an item) by segment count alone.
- An import **selects**, and must be consulted before the nova-wide
  short-name slot. The first implementation asked the nova-wide slot first and
  the import second, so with `left::value -> i32` and `right::value -> String`,
  `use nova::right::value;` then `value()` called *left's* function — a program
  that names one item and runs another. Constants were already right
  (`lookupConstName` asks `importedConst` before `Symbols.Consts`), which is what
  made the inconsistency visible. Function and type position now ask the
  module's bindings first and use the nova-wide slot only for a name the module
  did not import; the fallback itself is unchanged, so existing code that leans
  on it still compiles (`TestNovaWideShortNameStillResolves`).
- A bare `use Name` with no module part falls back to the nova-wide reach a
  `pub` item already has elsewhere in the checker. Two `pub` items of one name in
  different modules are disambiguated by a *path-qualified* import
  (`use nova::right::value;`) but not by a bare `use value;`; that is the
  general short-name rule rather than a property of imports.

Re-exports are collected for every module *before* any import is resolved. A
single pass would make a facade's republished name visible only to modules
visited after the facade, and module order is an implementation detail the
program must not be able to observe.
