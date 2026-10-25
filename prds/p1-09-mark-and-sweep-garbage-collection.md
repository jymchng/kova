# PRD: Mark-and-Sweep Garbage Collection

## Priority and Implementation Order

- **Priority:** P1-09 (tier 1 of 4 — Foundation)
- **Tier rationale:** Blocking substrate. Every later PRD lowers onto these; a change here invalidates later work.
- **Why this position:** Already implemented and verified (conservative stack-root scanning plus `setjmp` register-flush roots; tests test_gc_collect_live, test_gc_stress, test_gc_retain_vec, test_gc_retain_closure). It stays in P1 because it is the memory substrate for generators, async tasks, weak maps and persistable graphs, and must be regression-locked before they land.
- **Must be implemented after:** P1-00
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

Verified end to end (`tests/integration/test_gc_collect_live`, `test_gc_retain_vec`,
`test_gc_retain_closure`, `test_gc_reclaim`, `test_gc_live_set`). The last criterion
holds for a loop whose body allocates but declares no `let`: a `let` inside a loop
body still grows the stack once per iteration (see section 18), so such a loop
crashes at roughly 170 000 iterations on the default 8MB stack for reasons that are
not in the collector.

## 14. Test Coverage

- `test_gc_collect_live`.
- `test_gc_stress`.
- `test_gc_retain_vec`.
- `test_gc_retain_closure`.
- Runtime unit tests for mark/sweep edge cases.
- `test_gc_reclaim` — 2000 dropped strings, so `gc_collect()` must report a
  *positive* reclaimed count (the older cases asserted only `>= 0`, which a sweep
  that never freed anything would also satisfy), and a live string built the same
  way must still read back.
- `test_gc_live_set` — 60 000 live strings, built inside a helper function that
  returns the vector, so at collection time they are reachable only through the
  backing buffer (the building loop's slots are below the collector's stack
  pointer): the case asserts that a collection with the whole live set reachable
  reclaims less than the live data's own size (60 000 x 2 bytes), which is what
  pins the heap-to-heap trace — with `gc_mark`'s tracing disabled it reports
  174 427 bytes instead of 54 461 and the case fails. It is also the regression
  guard for the mark phase's cost (section 17): 238.7s with the linear walk
  against 0.09s with the index, and the harness fails a case over its wall-clock
  limit.

## 15. Migration and Compatibility

Implemented. Any root-scanning change requires the full GC integration suite.

## 16. Safety and Security

Never dereference unmapped stack memory. Conservative scanning may retain false positives but must never free a live object.

## 17. Performance Considerations

Scanning is proportional to stack size and object count. Keep object tracing linear and avoid repeated map parsing where possible.

Verified: the root scan is a single pass over the mapped stack VMA (plus the
`setjmp` register block) and `/proc/self/maps` is parsed once per collection. What
was *not* linear is the resolution of a pointer slot: walking the whole object list
per slot made a collection O(objects x slots), and the heap whose live set sits at
the threshold is exactly where that bites. A `Vec` of 60 000 live strings (about
0.5MB live as string data, about 1.1MB allocated over the run, so the 1MB
threshold fires mid-loop) took **238.7s** -- 18.4s at half the elements, the
super-quadratic growth those cache misses produce -- and now takes **0.09s**
with byte-identical output, because the mark phase snapshots the objects' data ranges into an array
sorted once per collection and resolves a slot by binary search. A 300 000-element
`Vec[i32]` (1.2MB, several automatic collections, a live string across them) runs
in 1.2s. The original linear walk remains as the fallback when the index array
cannot be grown, so a failed `realloc` costs speed and never correctness.

## 18. Risks and Mitigations

- False retention — inherent to conservative scanning: a stale word that points
  into an object keeps it alive. Accepted, and it must never become the reverse.
- False retention amplified by codegen: a `let` inside a loop body emits `alloca`
  *in that body*, so llc adjusts the stack once per iteration (about 48 bytes). A
  plain string-building loop therefore consumes 9.6MB of stack at 200 000
  iterations and dies with SIGSEGV on the default 8MB stack, and because each
  iteration's slot stays mapped the conservative scan keeps every one of its
  objects reachable, so that loop reclaims nothing (`gc_collect()` returns 0). Both
  halves were reproduced; the same binary completes under `ulimit -s 65536`. This
  is an alloca-placement bug in the emitter, not a root-discovery one, and it is
  the next tracked fix.
- Stack scanning cost — bounded by the stack VMA, which is why the mapped range is
  used instead of a guessed high-water mark.
- Async state-machine roots — a task's state struct is GC-allocated, so it is
  traced like any other object.
- Unmapped-memory faults if bounds are wrong — the scan stops at the mapping end
  reported by the kernel and never dereferences past it.

## 19. Rollout Plan

Maintain mapped-stack scanning and register flushing; add GC tests for every new heap-allocated runtime type.

## 20. Open Questions

- Should the GC become precise?
- How should multi-threaded stacks be scanned?
- Can collection be incremental?
