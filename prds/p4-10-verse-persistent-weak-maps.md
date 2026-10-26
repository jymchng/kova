# PRD: Verse-Inspired Persistent Weak Maps and Save/Load Integration

## Priority and Implementation Order

- **Priority:** P4-10 (tier 4 of 4 — Advanced and experimental)
- **Tier rationale:** Runtime, ABI or semantic rework. High risk and long horizon; sequenced by dependency, not by appeal.
- **Why this position:** Module-scoped weak tables layered on the GC and the persistence format, so it is the final item: both substrates must be frozen first.
- **Must be implemented after:** P1-00, P1-09, P4-04, P4-07
- **Unblocks:** no other PRD in this set (leaf feature)
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Add module-scoped persistent weak maps keyed by player or persistent key, with automatic load on join and explicit save semantics, building on persistable types.

## 2. Status and Relationship to Existing Kova

**Blocked — not started.** The sequencing rule in this PRD's own header has not
been met: P4-07 (persistable types) is postponed, so there is no serialization
format for a weak map to persist through, and no "across restart" behaviour to be
correct about. Section 20 records the measurement behind every prerequisite that
is missing, taken on the tree at commit `6c38a26` with a compiler built from it,
so a later attempt starts from facts rather than from this PRD's assumptions.

## 3. Problem Statement

Persisting per-player state currently requires manual database code and lifecycle management. Verse shows a simpler model: module-scoped weak maps automatically load saved values and persist writes.

## 4. Goals

- Provide `weak_map(Key, Value)` for persistent module state.
- Automatically load values when a key becomes active.
- Persist writes with explicit or transactional semantics.
- Provide defaults for missing keys.
- Support deletion and versioned values.
- Integrate with GC and session lifecycle.

## 5. Non-Goals

- Distributed multi-region consistency.
- Unbounded caches without eviction.
- Transparent persistence of arbitrary heap graphs.
- Cross-player shared mutable state without locking.

## 6. Target Users and Use Cases

- Game and application developers storing per-player progress.
- Library authors building save systems.
- Runtime maintainers implementing storage.

## 7. Verse Semantics to Adopt

- Persistent data is stored in module-scoped `weak_map(player, t)` variables.
- Values load automatically when a player joins.
- Missing keys return a default or fail depending on lookup form.
- Only persistable value types may be stored.
- Writes persist for the next session.
- Keys are lightweight and do not keep values alive indefinitely.

## 8. Proposed Kova Syntax and Example

```kova
module progress {
    var levels: weak_map[PlayerId, i32] = weak_map.new()

    fn get_level(key: PlayerId) -> i32 reads {
        levels.get(key).unwrap_or(1)
    }

    fn set_level(key: PlayerId, level: i32) writes {
        levels.insert(key, level)
    }
}
```

## 9. Language and Compiler Requirements

- Parser must support `weak_map[K, V]` types and module-scoped vars.
- Sema must require persistable key and value types.
- Sema must enforce module scope for persistent maps.
- Sema must check effects for reads/writes.
- Codegen must emit load/store hooks.
- Generics must support weak-map types with constraints.

## 10. Runtime and ABI Requirements

- Runtime must maintain a key-to-value table with weak keys.
- Loading must be lazy and must not block unrelated keys.
- Writes must be durable according to the configured backend.
- Eviction must not lose unpersisted changes.
- GC must trace strong values but not weak keys.

## 11. Diagnostics and Error Messages

- `E-PMAP-SCOPE`: persistent weak map declared outside module scope.
- `E-PMAP-TYPE`: key or value type is not persistable.
- `E-PMAP-EFFECT`: read/write without the required effect.
- `E-PMAP-LOAD`: backend load failure.
- `E-PMAP-EVICT`: value evicted with unsaved changes.

## 12. Acceptance Criteria

- A module-scoped weak map persists a value across restart.
- Missing keys return the documented default.
- A non-persistable value type is rejected.
- Reads and writes require correct effects.
- Eviction preserves durability guarantees.

## 13. Test Coverage

- Sema tests for scope and type constraints.
- Runtime tests for load/save and eviction.
- Integration tests across process restarts.
- Concurrency tests for simultaneous access.
- Failure tests for backend errors.

## 14. Migration and Compatibility

New API. Existing manual persistence remains valid. Provide adapters for common storage backends.

## 15. Safety and Security

Weak keys must not resurrect dead players. Stored values must be validated on load. Writes must be atomic per key.

## 16. Performance Considerations

Lookup should be O(1) expected. Lazy loading should avoid startup storms. Eviction should be bounded and observable.

## 17. Risks and Mitigations

- Backend latency can block gameplay.
- Weak-map eviction semantics can surprise users.
- Concurrent writes may conflict.
- Storage growth without compaction.

## 18. Rollout Plan

Start with in-memory and file-backed implementations. Add transactional writes and eviction policies before production use. Integrate with persistable schema versioning.

## 19. Open Questions

- Are writes immediate or batched?
- What happens when a key is evicted with unsaved data?
- Should weak maps be available outside modules?

## 20. Blocked: the Measured State

Every line below is a measurement on the tree at `6c38a26`
(`git status --porcelain` empty, unit green, integration 629/0, acceptance 46/0),
not a reading of another PRD. Commands are shown so each can be re-run.

1. **Section 8's own example does not parse.** On a file containing §8's
   `mod progress { var levels: weak_map[i32, i32] = weak_map.new() ... }`:

   ```
   error[E-PARSE-027]: unexpected token IDENT at top level   (at `var`)
   error[E-PARSE-018]: expected function body or ';'         (at the `reads` effect)
   ```

   `var` is not a declaration form at module scope, and `reads` is not an effect
   annotation; §9 requires the parser to support both.

2. **`weak_map` is not a type.** `let m: weak_map[i32, i32] = 1` reports
   `error[E-TYPE-039]: unknown type weak_map (env depth=0)`. §9 asks for the type
   and for generic constraints over it; neither exists.

3. **Module-scoped mutable state does not exist.** `static COUNTER: i32 = 2` with
   `println(COUNTER)` reports `error[E-TYPE-035]: undefined name COUNTER`: the
   declaration is registered and never read, its initializer is never checked and
   it has no storage. §4's "persistent module state" therefore has no slot to live
   in, whatever the storage backend would be.

4. **No effect system to check §9 / §11 / §12 criterion 4 against.** P4-04 was
   skipped in this run; `E-PMAP-EFFECT` has nothing to compare, and §12's "reads
   and writes require correct effects" cannot be satisfied or tested.

5. **No serialization layer, so no "across restart" behaviour.** P4-07 is
   postponed, and it is itself blocked: its row in `prds/PRD-INDEX.md:76` lists
   P3-03, which is also postponed (`#[` is `E-PARSE-027` today). Concretely,
   `grep -rn 'serial\|encode\|decode\|to_bytes\|from_bytes' std/*.kova
   std/*/*.kova` returns nothing: the standard library can move bytes
   (`std::fs`, `std::crypto`) but nothing can turn a struct or enum value into
   bytes, so §12 criterion 1 ("persists a value across restart") has no substrate.

6. **The GC has no weak references.** `grep -rn weak runtime/kova.c` returns
   nothing. The collector is one `gc_head` list with a `marked` byte per object
   (`runtime/kova.c:47-56`) and no liveness query, so §10's "GC must trace strong
   values but not weak keys" and §7's "keys are lightweight and do not keep values
   alive indefinitely" would each need a new runtime concept (weak pointer plus
   finalisation ordering), which is the ABI rework this PRD's tier rationale
   assumes. `std/` has no map type either: `collections.kova` is a
   `Vec`-and-slice module.

7. **The recorded prerequisites are incomplete.** The header of this PRD and
   `prds/PRD-INDEX.md:79` list P1-00, P1-09, P4-07. §9 ("Sema must check effects
   for reads/writes"), §11 (`E-PMAP-EFFECT`) and §12 criterion 4 also require
   P4-04, and the module-scope storage in item 3 is the substrate P4-07 does not
   provide. The P4-04 edge is now in the graph (this PRD's header, P4-04's
   "Unblocks" line, `prds/PRD-INDEX.md` and the `PRIORITY` table in
   `scripts/apply_prd_priority.py`, regenerated by that script so its
   inverse-edge and acyclicity checks accepted it). The module-scope storage
   dependency has no PRD of its own; it is item 2 of the plan below.

### What a later attempt should do first

In order, because each step is what makes the next one testable:

1. Land P4-07's serialization format (which needs P3-03's attribute syntax).
2. Give module-scoped declarations storage and name resolution (`static` today:
   `pkg/sema/resolver.go:551` writes `prog.Symbols.Statics`, and nothing reads it).
3. Land P4-04's effects, so a `reads`/`writes` annotation exists to check.
4. Add weak-reference support to the collector, then the `weak_map[K, V]` type and
   its load/store hooks.

Only step 4 is this PRD's own work; the first three are prerequisites this PRD's
header does not currently name.
