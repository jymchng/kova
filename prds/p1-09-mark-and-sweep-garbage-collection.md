# PRD: Mark-and-Sweep Garbage Collection

## Priority and Implementation Order

- **Priority:** P1-09 (tier 1 of 4 — Foundation)
- **Tier rationale:** Blocking substrate. Every later PRD lowers onto these; a change here invalidates later work.
- **Why this position:** Already implemented and verified (conservative stack-root scanning plus `setjmp` register-flush roots; tests test_gc_collect_live, test_gc_stress, test_gc_retain_vec, test_gc_retain_closure). It stays in P1 because it is the memory substrate for generators, async tasks, weak maps and persistable graphs, and must be regression-locked before they land.
- **Must be implemented after:** nothing — this is an entry point of the plan
- **Unblocks:** P3-11, P4-01, P4-07, P4-10
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Provide conservative mark-and-sweep GC for heap-backed collections, strings, closures, and async state, with stack/VMA root scanning, interior-pointer tracing, a 1MB threshold, and `gc_collect()`.

## 2. Status and Relationship to Existing Kova

Implemented in Kova v1 and hardened with mapped-stack scanning and register-root flushing. This PRD expands the runtime contract and acceptance tests.

## 3. Problem Statement

Kova supports growable collections and owned strings. Without automatic reclamation, long-running programs exhaust memory. The runtime needs a conservative GC with documented thresholds and helpers.

## 4. Goals

- Allocate managed objects through the GC.
- Scan mapped stack memory conservatively.
- Trace pointers and interior references.
- Reclaim unreachable objects.
- Expose `gc_collect()`.
- Trigger collection at the 1MB threshold.

## 5. Non-Goals

- Precise root tracking.
- Generational/incremental GC.
- User-configurable policies beyond threshold.
- Hard real-time guarantees.

## 6. Target Users and Use Cases

- Developers allocating heap values.
- Runtime maintainers.
- Compiler maintainers.

## 7. Proposed Syntax

```kova
fn main() {
    let mut v = Vec::new[i32]()
    for i in 0..1000 { v.push(i) }
    let freed = gc_collect()
    println(v.len())
    println(freed)
}
```

## 8. Semantics

- All managed allocations carry a GC header.
- Roots are found by conservatively scanning the current thread's mapped stack VMA and saved registers.
- Interior pointers mark their containing object.
- Marked objects are traced recursively.
- Unmarked objects are swept and freed.
- Collection runs when allocation exceeds the threshold.

## 9. Implementation Approach

- Maintain a linked list of GC objects with size, mark bit, and next pointer.
- On allocation, update stack tracking and trigger collection at threshold.
- During collection, unmark all objects, scan mapped stack pages, scan setjmp-saved registers, trace, then sweep.
- Use interior-pointer range checks for roots and object fields.
- Raise the threshold adaptively if collection cannot free enough.

## 10. Compiler Changes

- Emit `kova_gc_alloc` for managed allocations.
- Emit `kova_gc_collect` for `gc_collect()`.
- Ensure generated code keeps roots on the stack across calls.
- Do not allocate managed objects with raw malloc in generated IR.

## 11. Runtime and ABI Changes

- Stack scan uses `/proc/self/maps` to avoid unmapped guard pages.
- `setjmp` flushes callee-saved registers for scanning.
- Object tracing scans pointer-aligned slots.
- Sweep unlinks and frees with `free`.
- `gc_collect` returns bytes freed.

## 12. Diagnostics and Error Messages

- `E-GC-OOM`: allocation failure.
- `W-GC-THRESHOLD`: repeated collections with little reclamation.
- `E-GC-UNMAPPED`: internal assertion if a scan range is invalid (debug).

## 13. Acceptance Criteria

- Live strings survive collection.
- Live vectors and their backing buffers survive.
- Captured closure environments survive.
- `gc_collect()` returns a non-negative byte count.
- Allocation-heavy loops complete without leaks or crashes.

## 14. Test Coverage

- `test_gc_collect_live`.
- `test_gc_stress`.
- `test_gc_retain_vec`.
- `test_gc_retain_closure`.
- Runtime unit tests for mark/sweep edge cases.

## 15. Migration and Compatibility

Implemented. Any root-scanning change requires the full GC integration suite.

## 16. Safety and Security

Never dereference unmapped stack memory. Conservative scanning may retain false positives but must never free a live object.

## 17. Performance Considerations

Scanning is proportional to stack size and object count. Keep object tracing linear and avoid repeated map parsing where possible.

## 18. Risks and Mitigations

- False retention.
- Stack scanning cost.
- Async state-machine roots.
- Unmapped-memory faults if bounds are wrong.

## 19. Rollout Plan

Maintain mapped-stack scanning and register flushing; add GC tests for every new heap-allocated runtime type.

## 20. Open Questions

- Should the GC become precise?
- How should multi-threaded stacks be scanned?
- Can collection be incremental?
