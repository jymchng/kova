# PRD: Verse-Inspired Persistent Weak Maps and Save/Load Integration

## Priority and Implementation Order

- **Priority:** P4-10 (tier 4 of 4 — Advanced and experimental)
- **Tier rationale:** Runtime, ABI or semantic rework. High risk and long horizon; sequenced by dependency, not by appeal.
- **Why this position:** Module-scoped weak tables layered on the GC and the persistence format, so it is the final item: both substrates must be frozen first.
- **Must be implemented after:** P1-00, P1-09, P4-07
- **Unblocks:** no other PRD in this set (leaf feature)
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Add module-scoped persistent weak maps keyed by player or persistent key, with automatic load on join and explicit save semantics, building on persistable types.

## 2. Status and Relationship to Existing Kova

Proposed for Kova v1.x. Depends on persistable types and runtime storage backends.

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
