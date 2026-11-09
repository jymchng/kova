# 07 — Memory, Ownership, and Resource Release

This chapter defines Kova's value model, the ownership and borrow rules checked
before code generation, heap allocation and garbage collection, and deterministic
resource release. Expressions are in chapter 04; types and layout are in chapter
03; items and statements are in chapter 05.

The key words MUST, MUST NOT, SHOULD, SHOULD NOT, and MAY are used as described
in chapter 00.

## 1. Value model

A Kova value is either **Copy** or **owning**:

- A **Copy** value is duplicated freely; using the source after a copy is always
  valid. Copy types are: `()`, `bool`, all integer types, all float types,
  `char`, references `&T` and `&mut T`, pointers `*T`, arrays whose element type
  is Copy, and tuples whose fields are all Copy.
- An **owning** value is moved rather than copied by the ownership analysis.
  Owning types are: `String`, `Vec[T]`, `HashMap[K, V]`, `Set[T]`, structs,
  enums, slices (`&[T]`), `&str`, function values, closures, and trait objects.

`&str` is an owning value for the purposes of this analysis even though it is a
borrowed view: the reference implementation does not list it among the Copy
kinds (chapter 11). Conforming programs MUST treat a `&str` binding like a
`String` binding and move or re-borrow it rather than assuming it is Copy.

A struct or enum is **not** Copy even when every field is Copy. The reference
implementation classifies by type kind, not by structural composition, so
`struct P { x: i32 }` is moved. This is stricter than necessary and is recorded
in chapter 11.

## 2. Storage

- Scalars, `char`, `bool`, fixed-size arrays, tuples, and structs are stored
  **inline**. A local of such a type lives in the current stack frame or in the
  storage of the containing value.
- `String`, `Vec[T]`, `HashMap[K, V]`, and `Set[T]` are **heap-backed handles**:
  the local holds a small descriptor (a pointer and length/capacity fields) and
  the elements live in memory allocated from the garbage-collected heap.
- `&T`, `&mut T`, `*T`, `&[T]`, and `&str` are pointers; `&[T]` and `&str` are
  fat pointers carrying a length. A slice is a **view** of storage owned by
  someone else; it does not copy the elements.
- A `dyn Trait` value is a fat pointer `{ vtable, data }`. The data may be
  inline (boxed by the coercion) or borrowed, depending on the coercion
  (chapter 03 §8.6).

The exact sizes and layouts are in chapter 03 §9.

## 3. Moves

### 3.1 What a move is

A move transfers the responsibility for an owning value from one place to
another. After a move, the source is **invalid**: reading it, borrowing it, or
moving it again is an error until it is reinitialized.

A move occurs when:

- a `let` initializer is a direct reference to a local of owning type
  (`let b = a`);
- an assignment's value is a direct reference to a local of owning type
  (`b = a`);
- a `return` value is a direct reference to a local of owning type
  (`return a`);
- a `move` closure captures a local of owning type by value.

A move does **not** occur when the value is passed as a call argument or as a
method receiver. The reference implementation treats those positions as copies
and leaves the source usable. This is a deliberate v1 limitation: it means a
callee cannot consume a value through an ordinary parameter, and a program that
relies on the callee's copy seeing later mutations to the caller's handle may
observe shared state. Conforming programs SHOULD pass owning values by
reference (`&T`, `&mut T`) when the callee does not need to consume them, and
MUST NOT rely on a by-value argument consuming the caller's binding
(chapter 11).

A field or index projection is not moved by the analysis either: `let b = a.f`
does not invalidate `a`, even when `f` is owning. Partial moves are therefore
not tracked. Conforming programs MUST treat a projection of an owning field as
a borrow-like read and MUST NOT rely on the checker to prevent use of the
remainder of the value after such a projection (chapter 11).

### 3.2 Copy

Copying a Copy value never invalidates the source. Arrays and tuples are Copy
exactly when their elements are. A struct or enum is never Copy in this version
(§1).

### 3.3 Reinitialization

Assigning to a moved binding makes it valid again:

```kova
let s = String::new()
let t = s
// println(s.len())   // E-BORROW-MOVE: s was moved
s = String::new()
println(s.len())      // legal: s is alive again
```

A fresh `let` of the same name is a new binding and also makes the name usable
again (the old binding stays moved and inaccessible). Rebinding a moved value by
shadowing is legal:

```kova
let s = String::new()
let t = s
let s = String::new()   // new binding
println(s.len())
println(t.len())
```

### 3.4 Move diagnostics

| Code | Condition |
| --- | --- |
| `E-BORROW-MOVE` | use of a moved value |
| `E-BORROW-MOVED` | borrow of a moved value |
| `E-BORROW-CONFLICT` | a move or use that overlaps a live borrow, or overlapping borrows |

A use-after-move diagnostic points at the offending use and includes a note at
the move that invalidated the value:

```
error[E-BORROW-MOVE]: use of moved value: `s`
  |     println(s)
  |             ^
  note: `s` was moved here
  |     let t = s
  |     ^
```

## 4. Borrows

### 4.1 Taking a borrow

`&place` takes a **shared borrow**; `&mut place` takes a **mutable borrow**. The
place must be initialized: borrowing an uninitialized local is `E-BORROW-002`
(shared) or `E-BORROW-005` (mutable). Borrowing a moved local is
`E-BORROW-MOVED`.

A method call whose receiver is declared `&self` or `&mut self` inserts the
borrow automatically. That inserted borrow lasts only for the call: after the
call returns, the receiver is usable again, so `m.bump(); m.bump()` is legal.
A borrow written explicitly in the source (`&m`, `&mut m`) is a normal lexical
borrow and lasts until the end of its scope.

### 4.2 The borrow rule

At any program point, a place may have either:

- any number of **shared** borrows, or
- exactly one **mutable** borrow,

but not both. A shared borrow permits reading; a mutable borrow permits reading
and writing. While a mutable borrow is live, the owner may not be used, moved,
or borrowed again. While a shared borrow is live, the owner may be read and
shared-borrowed, but not mutably borrowed or moved.

```kova
fn main() {
    let x = 1
    let r = &x
    let s = &mut x      // E-BORROW-CONFLICT: x is also borrowed as immutable
    println(r)
}
```

A second mutable borrow of the same place is `E-BORROW-CONFLICT`; a mutable
borrow while shared borrows are live is `E-BORROW-CONFLICT`; moving or using a
place while any borrow is live is `E-BORROW-CONFLICT`.

### 4.3 Borrow lifetime

A borrow begins where it is written and ends when the reference binding goes out
of scope. The analysis is **lexical**, not last-use based: a reference that is
never used again still holds its borrow until its block ends. This is why the
following is rejected:

```kova
let r = &p
println(r.x)     // r is finished here...
let s = &mut p   // ...but the borrow lasts to the end of the block
```

Ending the borrow at last use (non-lexical lifetimes) is not implemented
(chapter 11). A nested block releases its borrows when it exits, so the same
owner may be borrowed differently in a later block.

### 4.4 Branches and loops

Ownership states are merged conservatively at control-flow joins:

- if a value is moved on **either** branch of an `if`, it is treated as moved
  after the `if`;
- if a value is borrowed on either branch, the borrow is treated as live after
  the `if`;
- `match` arms are merged the same way;
- a loop body is checked once from the state before the loop; the analysis does
  not compute a fixpoint, so a value moved on the first iteration is not
  reported on the second.

Conforming programs MUST NOT rely on path-sensitive reinitialization or on a
loop's later iterations restoring a value.

## 5. Closures and captures

A closure captures the free variables it mentions. By default it captures them
**by reference**; `move |...|` captures them **by value**.

- A by-reference capture reads the variable at closure-creation time and holds
  the borrow for the closure's lifetime. Capturing a moved or uninitialized
  variable is an error.
- A by-value capture moves a non-Copy variable, exactly like `let q = p`. After
  the closure is created, the original binding is moved. A Copy capture copies
  and leaves the source usable.
- A closure that captures a local by reference and is **returned** from the
  function that owns the local is `E-BORROW-013`: the returned closure would
  read a dead stack slot. Use `move` to capture by value.

```kova
fn make() -> fn() -> i32 {
    let x = 5
    return move || x     // without `move`, E-BORROW-013
}
```

The escape check follows closures through direct returns, coercions, casts,
`if`/`match` branches, block trailing expressions, tuple/array/struct/enum
literals, local re-bindings, and field projections. It does **not** detect a
closure escaping through a container's interior in every case, through a global,
or through a call the analysis cannot see; conforming programs MUST use `move`
for any closure that may outlive the frame (chapter 11).

## 6. Destructuring

A destructuring `let` or assignment moves or copies each element according to
its type. `let (a, b) = pair` evaluates `pair` once and binds the fields; a
non-Copy field is moved into the new binding. `let [head, ..tail] = xs` binds
`head` by value and `tail` as a `&[T]` view of the remaining elements.

A `..` rest in a slice or `Vec` pattern is a view, not a copy. A tuple's `..`
ignores the unnamed fields. Duplicate bindings are `E-UNPACK-DUP`; arity
mismatches are `E-UNPACK-ARITY` (chapter 05 §12.2).

## 7. Heap memory and garbage collection

### 7.1 The managed heap

All heap storage — string buffers, `Vec` backing arrays, hash-map buckets, set
slots, and any compiler-allocated temporary that outlives its expression — is
allocated by the runtime's garbage-collected allocator (`kova_gc_alloc`). There
is no manual `free`, no `unsafe` block, and no user-visible allocator API.

The collector is a **mark-and-sweep** collector:

1. **Mark.** Roots are discovered conservatively by scanning the current
   thread's committed stack and the machine registers saved by the collector.
   Every word that looks like a pointer into a managed object marks that object;
   an interior pointer marks the object containing it. Marked objects are traced
   recursively through their bytes.
2. **Sweep.** Unmarked objects are freed and returned to the system allocator.

The collector runs automatically when the total allocated bytes exceed a
threshold. The initial threshold is 1 MiB; if a collection does not bring the
heap below the threshold, the threshold doubles. A program may request a
collection explicitly with the builtin `gc_collect()`, which returns the number
of bytes freed as `i64`.

Because root discovery is conservative, a value that is unreachable from the
program may still be kept alive by a stale word on the stack or in a register.
This is not a correctness problem (it only delays reclamation) and is not
observable except through memory use. A value that is reachable only through a
pointer the collector cannot see — for example a pointer stored in a memory
region the collector does not scan — may be collected; conforming programs MUST
keep managed values reachable through ordinary locals, fields, or aggregates.

### 7.2 No finalizers

Kova has no destructors, finalizers, or `Drop` trait. Reclaiming a heap object
runs no user code. If a value owns a resource that must be released
deterministically, the program MUST use `with` (§8) or an explicit `close` call.

### 7.3 Sharing and mutation

Copying a `String`, `Vec`, `HashMap`, or `Set` descriptor at run time copies the
handle, not the buffer: two handles may point at the same allocation. The
ownership analysis normally prevents a moved handle from being used again, but
the limitations in §3.1 (arguments and receivers are not moved) mean a callee
can hold a second handle to the caller's buffer. Mutating through one handle may
therefore be visible through the other. Conforming programs MUST NOT rely on
value isolation for heap-backed types across a by-value call boundary; pass a
reference when sharing is intended, and avoid mutating a handle the callee may
still hold.

## 8. Deterministic resource release

### 8.1 `with`

A `with` statement acquires one or more resources and releases them when the
block exits:

```kova
with a = Guard { name: "a" } {
    with b = Guard { name: "b" } {
        println("working")
    }
}
```

The resource type MUST implement the `ContextManager` trait from
`std::context` (or a locally declared trait of that name):

```kova
pub trait ContextManager {
    fn close(self);
}
```

`close` takes the resource **by value** and returns `()`. The compiler lowers
the `with` block to `try { body } finally { close() }`, so `close` runs exactly
once on every exit edge:

- normal completion of the block;
- an early `return`;
- a `break` or `continue` that leaves the block;
- an escaping `?` error.

Multiple resources are released in **reverse acquisition order** (right to
left; the innermost `with` first). A resource that is not used in the body
produces `W-WITH-UNUSED`, because the block then only acquires and releases it.

A resource may not escape its block: storing it in an outer binding, returning
it, or capturing it in a closure that outlives the block is `E-WITH-ESCAPE`.
`async with` is not supported (`E-WITH-ASYNC`); the binding must be a single
identifier (`E-WITH-PARSE`). A resource type that does not implement
`ContextManager` is `E-WITH-TRAIT`.

### 8.2 `try` / `finally`

A `finally` block runs on every exit edge of its `try`: normal completion, an
error caught by a `catch`, an error that escapes, and an early `return`,
`break`, or `continue`. The `finally` body MUST be unit-typed and MUST NOT
contain `return`, `break`, or `continue` (`E-TRY-FINALLY`). A `finally` without
a `catch` is allowed; a `try` with neither is a parse error (`E-PARSE-006`).

### 8.3 Panics

A panic is fatal. `panic(message)` prints

```
kova: panic: <message>
```

to standard error and terminates the process with exit status 1. There is no
unwinding, no catchable panic, and no `finally` execution during a panic: the
process ends immediately. A panic raised while another panic is being handled
triggers the double-panic guard and calls `abort()`.

Runtime checks that fail (a string index out of range, a slice out of range, a
UTF-8 boundary violation, an explicit `assert`) call the same panic path. A
program MUST NOT rely on any cleanup running after a panic.

## 9. Runtime checks and memory safety

Kova has no `unsafe` construct. The following operations are checked:

- **String indexing** `s[i]` checks that `i` is a valid byte offset and panics
  otherwise.
- **Slicing** `xs[lo..hi]` checks `0 <= lo <= hi <= len` and panics otherwise;
  a string slice additionally checks that both cuts fall on UTF-8 code-point
  boundaries and panics otherwise.
- **Integer division by zero** traps at run time (the LLVM `sdiv`/`udiv`
  instruction traps).
- **`assert(cond)`** panics when `cond` is false.

Array indexing `a[i]` and slice indexing `sl[i]` are **not** bounds-checked in
the reference implementation: the emitted code performs a raw load. A program
that indexes out of bounds reads arbitrary memory (or crashes) instead of
panicking. Conforming programs MUST keep every array and slice index within
bounds; chapter 11 records this deviation. `Vec` cannot be indexed directly
(`E-CALL-077`); take a slice first (`v[..][i]`).

## 10. Deviations and known limits

1. **`&str` is treated as non-Copy** by the borrow checker even though it is a
   borrowed view.
2. **Structs and enums are never Copy**, even when all fields are Copy.
3. **Call arguments and method receivers are not moved**; the callee receives a
   copy of the handle. By-value consumption is not modeled.
4. **Field and index projections are not moved**; partial moves are not
   tracked.
5. **Borrows are lexical**, not last-use based. A reference keeps its borrow
   until its block ends.
6. **Loops are checked once**; the analysis does not compute a fixpoint.
7. **Closure escape detection is partial**: it follows the positions listed in
   §5 but not every container or global path.
8. **Array and slice indexing are unchecked** at run time.
9. **No destructors or finalizers**; heap reclamation runs no user code.
10. **No stack unwinding**; a panic terminates the process and skips `finally`.
11. **The collector is conservative**, so unreachable objects may survive until
    a later collection.
12. **By-value heap handles may alias** after a call; value isolation across a
    call boundary is not guaranteed.

## 11. Implementation evidence

- Ownership and borrow checking: `pkg/sema/borrow.go` (`isCopyType`,
  `moveVar`, `borrowShared`, `borrowMut`, `popScope`, `checkBranches`,
  `checkArms`, `checkClosureCaptures`, `checkReturnedClosureCaptures`,
  `releaseAutoRef`).
- Borrow diagnostics: `pkg/diagnostics/codes.go` (`EMove`, `EMoved`, `EConflict`,
  `EBorrow002`, `EBorrow005`, `EBorrow012`, `EBorrow013`).
- Heap and collector: `runtime/kova.c` (`kova_gc_alloc`, `gc_index_build`,
  `gc_mark`, `kova_gc_collect`, `kova_panic`).
- Resource release: `std/context.kova`, `pkg/sema/checker_with.go`
  (`withProtocolTrait`, `withCloseMethod`, `withCloseBlock`).
- Slicing and UTF-8 checks: `pkg/codegen/llvm/emitter_slices.go`
  (`lowerSlice`, `emitSliceBoundsCheck`, `emitUTF8BoundaryCheck`).
- Index lowering: `pkg/codegen/llvm/emitter_expressions.go` (`IndexExpr`).
- Executable evidence: the borrow-checker programs in `tests/integration/`
  (`borrow_checker.kova`, `test_borrow_*`), the `with` tests in
  `pkg/sema/checker_with_test.go`, and the runtime probes in this chapter run
  with the reference `./kova` binary during writing.
