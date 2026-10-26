# PRD: Python-Style Context Managers

## Priority and Implementation Order

- **Priority:** P3-09 (tier 3 of 4 — Type-system depth)
- **Tier rationale:** Needs the P1 type system. Medium risk, mostly additive, unlocks the remaining ergonomics.
- **Why this position:** Needs a trait protocol with an associated guard type plus deterministic drop ordering, so P1-06, P1-08 and P3-02 must be stable before it can be specified precisely.
- **Must be implemented after:** P1-00, P1-06, P1-08, P3-02, P3-08
- **Unblocks:** no other PRD in this set (leaf feature)
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Add `with` blocks that acquire and deterministically release resources, with compiler-enforced cleanup on success, failure, and early return.

## 2. Status and Relationship to Existing Kova

**Status: implemented** (`feat(p3-09)`), with the deviations recorded in
[section 21](#21-deviations-recorded-at-implementation). `with` is a
**desugaring**, not a runtime mechanism: the checker lowers
`with a = e1, b = e2 { body }` onto the p3-08 try/finally it already has —
`let a = e1; let b = e2; try { body } finally { b.close(); a.close() }` — so it
inherits every exit edge (normal completion, an early `return`, a `?` that
leaves the function, `break`/`continue`) and needs **no guard object, no heap
allocation, no unwinding and no dynamic dispatch**. What makes a type a resource
is the `ContextManager` trait in `std/context.kova`
(`fn close(self)`), and release order is the reverse of acquisition order
because a resource's cleanup must run after everything that could still use it.

## 3. Problem Statement

Resource cleanup currently relies on manual `close` calls. Error paths, early returns, and nested resources make leaks and double-closes likely. A `with` construct centralizes acquisition and guarantees release.

## 4. Goals

- Support `with` blocks for files, locks, transactions, and user resources.
- Guarantee cleanup on normal exit, failure, and early return.
- Reject use-after-close when statically detectable.
- Support multiple nested resources.
- Allow `async with` for suspending resources later.

## 5. Non-Goals

- Exception-style unwinding semantics.
- Implicit cleanup of arbitrary heap objects.
- Runtime finalizers as the primary mechanism.
- Resource pooling policies.

## 6. Target Users and Use Cases

- Developers working with files, sockets, locks, and transactions.
- Library authors exposing scoped resources.
- Runtime maintainers implementing cleanup.

## 7. Proposed Syntax

```kova
with file = File::open("data.txt")? {
    for line in file.lines() {
        println(line)
    }
}

with lock = mutex.lock() {
    counter += 1
}
```

## 8. Semantics

- `with` evaluates the acquire expression once and binds the resource.
- The body runs in a new scope.
- On exit, `close`/`release` runs exactly once, even on failure or early return.
- Nested `with` blocks release in reverse order.
- The resource binding is immutable unless declared `mut`.

## 9. Implementation Approach

- Add a `WithExpr` AST node with one or more bindings and a body.
- Sema require the resource type to implement `ContextManager` or `Drop`.
- Lower `with` to a block with a hidden guard object whose destructor releases.
- For failure/early return, ensure cleanup is on every exit edge.
- Provide a stdlib adapter for files and locks.

## 10. Compiler Changes

- Parser: parse `with name = expr { ... }` and comma-separated bindings.
- Sema: resolve the cleanup method and check borrow rules.
- HIR: introduce a scope guard and explicit cleanup edges.
- Codegen: emit cleanup before each return/failure branch and once at normal exit.
- Borrow checker: resource cannot escape the block by reference.

## 11. Runtime and Standard Library Changes

- Cleanup calls are ordinary function calls; no special runtime required if Drop exists.
- Async context managers require suspension-aware cleanup.
- Double-close must be prevented by state in the resource.

## 12. Diagnostics and Error Messages

- `E-WITH-TRAIT`: resource type does not implement ContextManager/Drop.
- `E-WITH-ESCAPE`: resource reference escapes the block.
- `E-WITH-UNUSED`: binding is never used (warning).
- `E-WITH-ASYNC`: `async with` used outside an async context.

## 13. Acceptance Criteria

- A file is closed after a normal `with` block.
- A file is closed when the body fails or returns early.
- Nested resources release in reverse order.
- A non-resource type is rejected.
- A resource reference cannot escape the block.

## 14. Test Coverage

- Parser tests for single and multiple bindings.
- Sema tests for trait requirements and escapes.
- Codegen tests for cleanup on every exit edge.
- Integration tests with files, locks, and nested blocks.
- Failure/early-return cleanup tests.

## 15. Migration and Compatibility

Additive. Manual close remains valid. A lint can suggest `with` for paired acquire/release calls.

## 16. Safety and Security

Cleanup must run exactly once. Panics or failures during cleanup must be handled deterministically. Resource escape must be rejected.

## 17. Performance Considerations

`with` should lower to direct cleanup calls with no heap allocation. Avoid dynamic dispatch when the resource type is static.

## 18. Risks and Mitigations

- Cleanup during failure can mask the original error.
- Async cleanup adds complexity.
- Borrow rules around resource escape are subtle.
- Double-close bugs in user implementations.

## 19. Rollout Plan

Start with synchronous `with` and static dispatch, then add async support and dynamic ContextManager objects.

## 20. Open Questions

- Should `with` use a trait or a built-in Drop?
- How are cleanup errors reported?
- Can multiple resources share one `with`?

## 21. Deviations recorded at implementation

Each of these is a place where the implementation had to choose, or where the
PRD's text left a question open ([section 20](#20-open-questions)).

1. **It is a trait, not a built-in `Drop`.** Section 20 asks. The answer is
   `ContextManager`, declared in `std/context.kova`: `pub trait ContextManager {
   fn close(self); }`. A type opts in by implementing it, so whether a value is a
   resource is stated in exactly one place and cannot be inferred from a method
   that happens to be called `close`.

2. **`close` takes `self` by value and returns nothing.** Release is the last
   thing that happens to the resource inside the block, so the cleanup consumes
   the binding — that is what makes a second release impossible to write, and the
   borrow checker enforces it rather than the implementation. Returning nothing
   is what stops cleanup from replacing the block's own result, the same rule
   p3-08 section 16 puts on `finally`. A cleanup that must report a failure has
   to record it in the resource's own fields.

3. **There is no hidden guard object, and no destructor.** Section 9 sketches a
   block with a hidden guard whose destructor releases. The implementation
   instead lowers onto p3-08's try/finally, which is *why* section 17's "no heap
   allocation" and "avoid dynamic dispatch" hold: there is no object to allocate,
   the resource stays in a stack slot, and `close` is a direct call to the impl's
   symbol. `pkg/e2e/e2e_with_test.go` asserts the absence of allocator calls and
   of any vtable read in the cleanup.

4. **"Exactly once" is a run-time property, and it is delivered per exit edge.**
   Section 16's rule holds — one release per resource per run — but the emitted
   *shape* is one close on each edge that leaves the block, not one shared call
   site, exactly as p3-08's `finally` is emitted. Counting call sites would
   therefore be wrong; the count is pinned at run time by
   `tests/integration/test_with_exit_edges.kova` (three edges, one `close` line
   each) and by `tests/acceptance/ergonomics_context_managers.kova`, and the
   static promise (every returning block has released) by
   `TestWithLoweringClosesOnEveryExitEdge`.

5. **The warning code is `W-WITH-UNUSED`, not `E-WITH-UNUSED`.** Section 12 calls
   it a warning while assigning an `E-` code. A code's area letter is part of its
   stable identity, so the registry entry is `W-WITH-UNUSED`; the condition and
   the message are section 12's. This is the same correction p3-08 made for
   `W-TRY-NOERR`.

6. **`E-WITH-PARSE` is new and not in section 12.** A `with` with no binding at
   all, a dangling comma after one, and `_` as the binding name are structural
   mistakes the grammar catches, and section 12 lists no code for them. They all
   report `E-WITH-PARSE`, and the block is still parsed so one mistake yields one
   diagnostic instead of a cascade of undefined names from the body.

7. **`with _ = ..` is rejected.** A caught error is *read* through its binding, so
   `catch _: E` discarding it is meaningful; a resource must be named because
   cleanup calls `close` on the binding. Discarding it would acquire something
   nothing could ever release.

8. **A resource cannot escape the block** (section 13, `E-WITH-ESCAPE`). Returning
   it, or storing it into a binding declared outside the block, is rejected: the
   release runs when the block ends, so an escaped reference would name a
   resource that had already been released. What is *not* a separate analysis is
   a reference taken through `&` and handed out — the escape check follows the
   binding through the block's statements and expressions, and anything it cannot
   see is left to the borrow checker's ordinary rules rather than guessed at.

9. **Multiple resources in one `with` are supported** — section 20 asks, and
   section 10's grammar already specifies the comma list. They are acquired left
   to right and released right to left, which is the same order nested blocks
   produce, and both are pinned by tests.

10. **`async with` is rejected unconditionally** (`E-WITH-ASYNC`). Section 12
    describes it as "used outside an async context", but Kova has no suspending
    cleanup at all: release is an ordinary call, so an `async with` could not do
    anything an ordinary `with` does not, except imply a guarantee it cannot keep.
    The construct is named rather than left to the expression parser, so the
    message explains the reason instead of reporting a stray `with`.

11. **No file or lock adapter ships with it.** Sections 9 and 11 ask for a
    stdlib adapter for files and locks. `std::fs` is path-based
    (`read_to_string(path)`, `write_string(path, ..)`), so there is no open
    handle to close, and Kova has no lock type. `std/context.kova` therefore
    ships the protocol only, and every acceptance criterion about "a file is
    closed" is demonstrated with a user-defined `ContextManager`, which is the
    shape a real adapter would present anyway.

12. **The binding's immutability is recorded but not yet enforced.** Section 8
    says the binding is immutable unless declared `mut`. `ast.WithBinding.IsMut`
    and the desugared `LetStmt.IsMut` carry the bit, and `with mut` accepts a
    reassignment — but the store that should be *rejected* through a non-`mut`
    binding is not, because that check is missing compiler-wide, not only for
    `with`. It is recorded as its own follow-up. `pkg/sema/checker_with_test.go`
    contains a test that fails loudly once the check exists, so this record
    cannot go stale.

13. **`with` is a reserved word, so section 15 is not purely additive.** Section 15
    calls the change additive. Syntax cannot be: `with` joins the keyword table
    next to `where`, `match` and `for`, so a program that used `with` as a
    method, field or binding *name* must rename it. One existing fixture did
    exactly that — `tests/integration/test_self_struct_literal.kova` declares a
    method `with`, and it is now `rebuild` with the reason recorded in the case.
    Manual `close` calls, the rest of section 15's promise, remain valid
    unchanged. Reserving the word globally rather than recognising it only at the
    start of a statement matches how every other keyword in the language is
    lexed, and keeps `async with` decidable without lookahead.

14. **`with` is a statement, not the `WithExpr` section 9 names.** Section 9 asks
    for "a `WithExpr` AST node". The node is `ast.WithStmt`, because the construct
    exists to scope a side effect and no section of the PRD gives it a value —
    section 7's examples are all statements, and section 13's criteria are all
    about *when* `close` runs, not what the block evaluates to. `try` is both a
    statement and an expression only because p3-08 explicitly asks for its value;
    making `with` the same shape would have had to invent a value it does not
    have. A `with` used in value position is therefore rejected by the statement
    parser rather than silently yielding unit
    (`TestParseWithInValuePositionIsRejected` pins the rejection, so this record
    cannot go stale).
