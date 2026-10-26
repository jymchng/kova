# Kova PRD Index — Implementation Order

41 PRDs, ordered by the sequence in which they should be implemented. The numeric filename prefix *is* the priority: `p1-00-…` is first, `p4-10-…` is last.

Priority is a dependency ordering, not an importance ranking. A PRD is early because later features lower onto it, not because it is more exciting. Each PRD repeats its own constraint set in the "Priority and Implementation Order" section.

## How to read the dependency columns

Each PRD lists two columns, and they are the same edges seen from opposite ends: "A unblocks B" holds if and only if B names A under "Must be implemented after". Both lists are written out in full rather than shortened to direct gates, so no reader has to reconstruct the graph by grep, and neither list is transitive.

That invariant is enforced, not just documented: `scripts/apply_prd_priority.py` recomputes the inverse of every "Must be implemented after" entry and refuses to regenerate any file if the matching "Unblocks" entry is absent, if an edge names an unknown PRD or names itself, if the graph contains a cycle, or if an edge points at a PRD that is not ranked strictly earlier. The tables below show the gating direction only; the reverse direction lives in each PRD's "Unblocks" line.

| Tier | Name | Meaning |
| ---- | ---- | ------- |
| P1 | Foundation | Blocking substrate. Every later PRD lowers onto these; a change here invalidates later work. |
| P2 | Fast ergonomics | High value, low risk. Small parser/sema surface with few dependencies, done while the front end is stable. |
| P3 | Type-system depth | Needs the P1 type system. Medium risk, mostly additive, unlocks the remaining ergonomics. |
| P4 | Advanced and experimental | Runtime, ABI or semantic rework. High risk and long horizon; sequenced by dependency, not by appeal. |

## P1 — Foundation

| Order | PRD | Depends on |
| ----- | --- | ---------- |
| P1-00 | [diagnostic-error-codes](p1-00-diagnostic-error-codes.md) | — |
| P1-01 | [cross-module-crate-system](p1-01-cross-module-crate-system.md) | P1-00 |
| P1-02 | [borrow-checker](p1-02-borrow-checker.md) | P1-00 |
| P1-03 | [generics-and-monomorphization](p1-03-generics-and-monomorphization.md) | P1-00, P1-01 |
| P1-04 | [enums-payloads-and-pattern-matching](p1-04-enums-payloads-and-pattern-matching.md) | P1-00, P1-03 |
| P1-05 | [match-exhaustiveness](p1-05-match-exhaustiveness.md) | P1-00, P1-04 |
| P1-06 | [user-defined-error-conversion](p1-06-user-defined-error-conversion.md) | P1-00, P1-04 |
| P1-07 | [first-class-closures](p1-07-first-class-closures.md) | P1-00, P1-02, P1-03 |
| P1-08 | [traits-and-dynamic-dispatch](p1-08-traits-and-dynamic-dispatch.md) | P1-00, P1-03 |
| P1-09 | [mark-and-sweep-garbage-collection](p1-09-mark-and-sweep-garbage-collection.md) | P1-00 |

## P2 — Fast ergonomics

| Order | PRD | Depends on |
| ----- | --- | ---------- |
| P2-01 | [rust-style-path-and-use-ergonomics](p2-01-rust-style-path-and-use-ergonomics.md) | P1-00, P1-01 |
| P2-02 | [python-style-keyword-arguments-and-defaults](p2-02-python-style-keyword-arguments-and-defaults.md) | P1-00 |
| P2-03 | [python-style-string-formatting-and-fstrings](p2-03-python-style-string-formatting-and-fstrings.md) | P1-00 |
| P2-04 | [python-style-slicing-and-ranges](p2-04-python-style-slicing-and-ranges.md) | P1-00 |
| P2-05 | [python-style-unpacking-and-multiple-assignment](p2-05-python-style-unpacking-and-multiple-assignment.md) | P1-00, P1-04 |
| P2-06 | [verse-expression-oriented-control-flow](p2-06-verse-expression-oriented-control-flow.md) | P1-00, P1-04 |
| P2-07 | [python-style-structural-pattern-matching](p2-07-python-style-structural-pattern-matching.md) | P1-00, P1-04, P1-05, P2-05 |
| P2-08 | [rust-style-if-let-and-while-let](p2-08-rust-style-if-let-and-while-let.md) | P1-00, P1-04, P2-06 |
| P2-09 | [rust-style-match-guards-and-or-patterns](p2-09-rust-style-match-guards-and-or-patterns.md) | P1-00, P1-04, P1-05 |
| P2-10 | [python-style-comprehensions](p2-10-python-style-comprehensions.md) | P1-00, P2-04, P2-05, P2-06 |

## P3 — Type-system depth

| Order | PRD | Depends on |
| ----- | --- | ---------- |
| P3-01 | [rust-style-where-clauses](p3-01-rust-style-where-clauses.md) | P1-00, P1-03, P1-08 |
| P3-02 | [rust-style-associated-types](p3-02-rust-style-associated-types.md) | P1-00, P1-03, P1-08, P3-01 |
| P3-03 | [rust-style-attributes-and-derive](p3-03-rust-style-attributes-and-derive.md) | P1-00, P1-04, P1-08 |
| P3-04 | [rust-style-closure-capture-modes](p3-04-rust-style-closure-capture-modes.md) | P1-00, P1-02, P1-07 |
| P3-05 | [rust-style-turbofish-and-type-ascription](p3-05-rust-style-turbofish-and-type-ascription.md) | P1-00, P1-03 |
| P3-06 | [rust-style-raw-and-byte-string-literals](p3-06-rust-style-raw-and-byte-string-literals.md) | P1-00 |
| P3-07 | [rust-style-const-generics](p3-07-rust-style-const-generics.md) | P1-00, P1-03 |
| P3-08 | [python-style-exception-handling-ergonomics](p3-08-python-style-exception-handling-ergonomics.md) | P1-00, P1-06 |
| P3-09 | [python-style-context-managers](p3-09-python-style-context-managers.md) | P1-00, P1-06, P1-08, P3-02, P3-08 |
| P3-10 | [python-style-decorators](p3-10-python-style-decorators.md) | P1-00, P1-07, P3-03 |
| P3-11 | [python-style-generators-and-lazy-iteration](p3-11-python-style-generators-and-lazy-iteration.md) | P1-00, P1-07, P1-09, P3-02 |

## P4 — Advanced and experimental

| Order | PRD | Depends on |
| ----- | --- | ---------- |
| P4-01 | [async-await-architecture](p4-01-async-await-architecture.md) | P1-00, P1-02, P1-07, P1-08, P1-09, P3-11 |
| P4-02 | [verse-structured-concurrency](p4-02-verse-structured-concurrency.md) | P1-00, P4-01 |
| P4-03 | [verse-failure-as-control-flow-and-decides](p4-03-verse-failure-as-control-flow-and-decides.md) | P1-00, P1-05, P2-06, P2-08 |
| P4-04 | [verse-effect-specifiers-and-inference](p4-04-verse-effect-specifiers-and-inference.md) | P1-00, P4-01, P4-03 |
| P4-05 | [verse-live-variables](p4-05-verse-live-variables.md) | P1-00, P1-07, P2-06, P4-01, P4-04 |
| P4-06 | [verse-open-world-and-closed-world-functions](p4-06-verse-open-world-and-closed-world-functions.md) | P1-00, P1-08 |
| P4-07 | [verse-persistable-types](p4-07-verse-persistable-types.md) | P1-00, P1-06, P1-08, P1-09, P3-03 |
| P4-08 | [verse-code-evolution-and-compatibility](p4-08-verse-code-evolution-and-compatibility.md) | P1-00, P1-01, P1-05, P4-06, P4-07 |
| P4-09 | [verse-archetypes-and-value-semantics](p4-09-verse-archetypes-and-value-semantics.md) | P1-00, P1-02, P1-03, P1-08 |
| P4-10 | [verse-persistent-weak-maps](p4-10-verse-persistent-weak-maps.md) | P1-00, P1-09, P4-04, P4-07 |

## Reading the plan as milestones

- **M1 (P1-00 … P1-09).** Stable diagnostic codes and the registry that enforces them, then the module system, ownership, generics, sum types, exhaustiveness, error conversion, closures, traits, GC. After M1 the compiler can express the data and abstraction model every other PRD assumes, and every later negative test asserts a code rather than prose.
- **M2 (P2-01 … P2-10).** Syntax ergonomics: paths, keyword arguments, f-strings, slicing, unpacking, destructuring, block expressions, `if let`, match guards, comprehensions. After M2 ordinary application code reads well.
- **M3 (P3-01 … P3-11).** Type-system depth: where clauses, associated types, derive, capture modes, turbofish, const generics, literal forms, exception ergonomics, context managers, decorators, generators.
- **M4 (P4-01 … P4-10).** Async, structured concurrency, failure/decides, effects, live variables, open-world functions, persistable types, compatibility, archetypes, persistent weak maps.

## Reordering rules

1. A PRD may move earlier only if all of its "Must be implemented after" entries have landed; it may always move later.
2. Splitting a PRD across tiers is allowed, provided the split is recorded as two files so the numeric prefix stays a total order.
3. A newly discovered PRD is inserted with a rank suffix at the correct dependency depth (for example `p2-09b-…`) rather than renumbering 41 files.
