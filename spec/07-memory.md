# 07 — Memory, References, and Resource Release

This chapter defines Kova's value model, how values are stored, what a reference
is, how heap memory is reclaimed, and how a resource is released
deterministically. Expressions are in chapter 04; types and layout are in
chapter 03; items and statements are in chapter 05.

**Kova has no borrow checker.** There is no ownership analysis, no move tracking,
no lifetime checking and no pass that rejects a program for *how* it uses a
value. `pkg/sema` type-checks a program and lowers it; everything this chapter
says about aliasing, reference validity and reachability is an obligation on the
program, not a check the compiler performs. §10 lists the resulting limits, and
§4.4 and §5.1 state the two places where a program can reach dead storage.

The key words MUST, MUST NOT, SHOULD, SHOULD NOT, and MAY are used as described
in chapter 00.

## 1. Value model

A Kova value is one of three shapes:

- **Inline.** `()`, `bool`, integers, floats, `char`, `&T`, `&mut T`, `*T`,
  arrays, tuples, structs, enums, `Option[T]` and `Result[T, E]` live in the
  bytes of the place that holds them — a stack slot, a field, or an element.
  Copying the bytes copies the value, and the source stays usable, because
  nothing is invalidated by a read.
- **Heap-backed handle.** `String`, `Vec[T]`, `HashMap[K, V]` and `Set[T]` are a
  small descriptor (a pointer plus length/capacity fields); the elements live in
  memory allocated from the managed heap (§7). Copying the descriptor copies the
  **handle**, not the buffer: `let t = s` gives two handles over one allocation.
- **View.** `&[T]` and `&str` are fat pointers `{ data, len }` naming element
  storage that someone else owns; `dyn Trait` is `{ vtable, data }`. A view
  copies nothing.

There is no `Copy` bound and no type-level classification to satisfy: the
`Copy`-versus-owning distinction survives only in the one rule that needs it, the
repeat form `[value; count]` (§6.2), which asks whether the element's
representation owns a heap buffer.

## 2. Storage

- Inline values are stored in the current stack frame, or inside the storage of
  the aggregate that contains them.
- `String`, `Vec[T]`, `HashMap[K, V]` and `Set[T]` keep their bytes on the
  managed heap (§7) and their descriptor inline.
- `&T`, `&mut T`, `*T` are one word; `&[T]` and `&str` are two. A slice is a
  view: nothing is copied, and nothing keeps the viewed storage alive except a
  reachable handle or an outstanding frame (§4).
- A `dyn Trait` value is a fat pointer; the data may be boxed by the coercion or
  borrowed, depending on the coercion (chapter 03 §8.6).

Exact sizes and layouts are in chapter 03 §9.

## 3. Assignment, arguments and aliasing

### 3.1 Assignment copies

`let t = s`, `t = s`, `return s` and assigning into a field each copy the
representation. Nothing is invalidated: after `let t = s` both names are usable
and both hold the same value, and for a heap-backed type both hold handles to one
buffer.

```kova
fn main() {
    let s = "hello"
    let t = s
    println(s)      // accepted: the two names hold the same handle
    println(t)
}
```

### 3.2 Arguments and receivers copy the descriptor

Passing a value to a parameter copies its representation into the callee's
frame, exactly like an assignment. For a heap-backed type the copy is the
*descriptor*: the callee gets its own pointer, length and capacity, all naming
the caller's buffer. The two descriptors do not stay in step. A `push` in the
callee that fits the shared buffer writes into that buffer, while the caller's
length is unchanged; a `push` that has to grow allocates a new buffer that only
the callee's descriptor names:

```kova
fn push_one(v: Vec[i32]) {
    v.push(7)
    println(f"inside = {v.len()}")   // 2
}

fn main() {
    let v = Vec::new[i32]()
    v.push(1)
    push_one(v)
    println(f"caller = {v.len()}")    // 1: the caller's descriptor did not change
}
```

There is no "consuming" parameter and no partial move: a projection `a.f` reads
the field's representation and leaves `a` whole. Sharing a heap-backed value
deliberately requires a reference to the value itself (§4), not a copy of its
descriptor.

### 3.3 Aliasing is what a reference means

Two references over one place are ordinary, and a write through one is visible
through the other, because they name the same bytes:

```kova
struct P { x: i32 }

fn bump(p: &mut P) { p.x = p.x + 1 }

fn main() {
    let mut p = P { x: 1 }
    let a = &p
    let b = &mut p
    b.x = 10                // `a` sees this
    bump(&mut p)            // and so does the frame's own `p`
    println(f"{a.x} {b.x} {p.x}")   // 11 11 11
}
```

`&Vec[T]` and `&mut Vec[T]` are the same statement about a heap-backed value: a
reference names the descriptor, so a `push` through it does update the length the
caller sees. Conforming programs MUST NOT rely on value isolation between
references, and MUST NOT rely on a by-value argument sharing a *descriptor*.

## 4. References

### 4.1 Taking a reference

`&place` and `&mut place` evaluate to the address of that place. Every place
that can be named can be referenced; a method call whose receiver is declared
`&self` or `&mut self` inserts the reference automatically, and the inserted
reference is marked `IsAutoRef` so tooling can tell it from a written one. The
marker changes no behaviour: `m.bump(); m.bump()` is accepted, and so is
`(&mut m).bump()`.

### 4.2 No exclusivity is checked

Any number of references, of either kind, may be live over the same place at the
same time. A shared reference beside a mutable one, two mutable references, a
write through one while the other is read — none of it is rejected, and none of
it is undefined at the language level as long as the referenced storage is alive:
they all name the same bytes, so a write through one is observed through the
other.

```kova
fn main() {
    let mut x = 1
    let r = &x
    let s = &mut x
    *s = 2
    println(f"{*r}")    // 2: `r` and `s` name the same place
}
```

Conforming programs MUST NOT rely on the compiler to reject overlapping
references, and MUST NOT assume a `&mut` is the only live reference to its place.

`tests/integration/test_ref_two_mut_ok.kova` is the executable form of that
paragraph for the strictest case: two `&mut` to one struct are taken at the same
time, both are passed to a function that writes through them, and the caller,
each reference and the struct itself all print the same final field. The program
was a conflict error (`E-BORROW-CONFLICT`) before the pass was removed.

### 4.3 Validity

A reference MUST NOT outlive the storage it names.

- For a heap-backed value the storage lives on the managed heap, and an owner
  keeps it alive: the object is freed when the last handle that holds a
  reference to it is released (§7.1). A reference stored in a heap object — a
  field, an element, a closure environment — is an owner like any other, so it
  keeps its target alive.
- For an inline value the storage is a stack slot, and its lifetime is the
  lifetime of the frame. Nothing extends it: capturing the address of a local in
  a value that outlives the frame produces a dangling reference.

§4.4 and §5.1 name the two constructs where a program can produce one today.

### 4.4 References to stack storage and the frame

The compiler does not check that a reference dies with its frame. A program that
stores `&x` — for a local `x` of inline type — in an outer binding, returns it,
or captures it in a value that escapes the function, reads dead storage after the
frame returns, and the read is meaningless. Conforming programs MUST keep such a
reference inside the frame that declares the local.

A by-reference closure capture is the case with language support behind it: at
the point where the closure is created, the captured local is moved from the
frame onto the managed heap (§5.1), so the reference the environment stores stays
valid for as long as the closure does.

## 5. Closures and captures

A closure captures each free variable it mentions in an environment struct that
is allocated with `kova_gc_alloc`, so the environment outlives the frame. The
field for a capture is either a **copy of the value** (`move |..|`) or a
**reference to the variable** (the default).

- The default capture is a reference, so the closure reads and writes the very
  same variable the enclosing function names. A write through the closure is
  visible in the enclosing frame, and it is what makes a counter closure work:

  ```kova
  fn main() {
      let mut count = 0
      let inc = || { count = count + 1 }
      inc()
      inc()
      println(f"{count}")     // 2
  }
  ```

- `move |..|` stores the value instead. The closure then owns its storage: later
  writes to the original are invisible to it, and the original stays usable
  after the closure is created. `move` is a description of *where the capture is
  stored*, not an ownership event: `let f = move || p.x` leaves `p` usable.

### 5.1 The captured local outlives the frame

A by-reference capture stores the *address* of the local. A stack slot dies with
the frame, and nothing rejects a closure that leaves the frame with the address
of one. So the local moves instead of the diagnostic: at the creation of the
first closure that captures a local by reference, the local's storage is
allocated from the managed heap, the stack slot's value is copied into it, and
from that point on the enclosing frame and every closure that captures that
variable share the one cell. The environment holds the cell's address, the
environment counts as an owner of the cell, and the value lives for as long as
the closure that captured it is reachable:

```kova
fn make() -> dyn Fn() -> i32 {
    let x = 5
    return || x            // accepted, and prints 5: `x` now lives on the heap
}
```

`tests/integration/test_closure_return_byref_capture.kova` is that program, and
`test_closure_capture_mutates_outer.kova` is its other half: the move is
invisible to a closure that stays inside the frame, and two closures that capture
one variable still share it. Requirement `E-BORROW-013` used to reject the
returned-closure program; the code is retired (§11).

## 6. Destructuring and the repeat form

### 6.1 Destructuring

A destructuring `let` or assignment binds each element from the value's
representation, copying it into the new binding. `let (a, b) = pair` evaluates
`pair` once and binds the fields; `let [head, ..tail] = xs` binds `head` by value
and `tail` as a `&[T]` view of the remaining elements. A `..` rest in a slice or
`Vec` pattern is a view, not a copy. A tuple's `..` ignores the unnamed fields.
Duplicate bindings are `E-UNPACK-DUP`; arity mismatches are `E-UNPACK-ARITY`
(chapter 05 §12.2).

### 6.2 The repeat form `[value; count]`

`[value; count]` evaluates `value` once and stores that one representation into
every slot. For an inline element that is exactly one element per slot. For a
heap-backed element it would make every slot share one buffer, and the form
promises slots that can be written independently, so the checker rejects the
repetition of an element whose representation owns heap storage when `count > 1`
(in `pkg/sema/checker_repeat_copy.go`, `repeatElementOwnsHeap`). `count` of 0 or
1 stays accepted for every type, since nothing is duplicated, and an element that
owns no heap storage — a scalar, a reference, `&str`, an array of those — keeps
the form for every `count`. The alternative, duplicating the buffer per slot,
would allocate `count` buffers that nothing ever frees and that no operation can
tell apart, because Kova strings are immutable.

## 7. Heap memory, reference counting and cycle collection

### 7.1 The managed heap

All heap storage — string buffers, `Vec` backing arrays, hash-map buckets, set
slots, closure environments, and any compiler-allocated temporary that outlives
its expression — is allocated by the runtime's managed allocator
(`kova_gc_alloc`). There is no manual `free`, no `unsafe` block, and no
user-visible allocator API.

Reclamation is **reference counting**. Every managed object carries a count of
the owned references to it, and the compiler emits the two calls that move that
count: `kova_retain` where a handle is copied into a new owner, and
`kova_release` where an owner dies. An owner is

- a local of handle type (`String`, `Vec`, `Set`, `HashMap`), released when the
  lexical scope that declared it exits and before a `return` leaves the frame;
- a container — a `Vec`'s backing buffer, a set's or map's buckets — released as
  a unit, which releases its elements through the layout the emitter records
  with `kova_gc_set_children`;
- an aggregate field, retained when the value is stored into it and released
  when the aggregate dies;
- a boxing coercion's box — the concrete value behind a `dyn Trait` fat
  pointer, or a closure's `{ fn_ptr, env_ptr }` pair — which is born owned and
  released by the last copy of the pointer it sits behind. The owning word is
  word 1 for those two: word 0 is a vtable or a code pointer, neither of which
  is an allocation.

An object whose count reaches zero is freed **immediately**, together with the
children it owns. Garbage therefore does not accumulate: a loop that builds and
drops 60 000 strings holds one string's worth of heap at a time, and the bytes a
frame owned are back with the system allocator before the next statement runs
(§7.2 — no user code runs on that path).

Reference counting alone cannot free everything. Two objects that name each
other keep each other's count at 1, so no release ever reaches zero and the pair
is unreachable garbage. That shape, and only that shape, is what the **cycle
collector** exists for, and what `gc_collect()` runs:

1. **Trial deletion.** Copy every count into a scratch field, then subtract one
   for each reference that comes from inside the heap. The element layout
   recorded at allocation time makes that exact rather than a guess.
2. **Mark from outside.** An object whose scratch count is still positive is
   referenced from a live frame, so it is a root; it and everything it reaches
   stay.
3. **Free the rest.** Every remaining candidate is inside an unreachable cycle
   and is freed.

`gc_collect()` returns the number of bytes it reclaimed as `i64`. A program
without cycles gets 0 from it, because there is nothing left to reclaim — that
is the reference count having done the work already, not a failure to collect. A
collection also runs on its own when allocation crosses a threshold (1 MiB
initially, doubling whenever a collection does not bring the heap below it), so
a program that builds cycles and never calls `gc_collect()` still reclaims them.

Reclamation is exact, not conservative: a value is freed when its last owner is
gone, and never before. Nothing rescues a value whose only reference is a word
on the stack, in a register, or in a struct a raw pointer wrote through — the
ownership the compiler emits is the whole of the guarantee. Conforming programs
MUST NOT keep the only reference to a managed value anywhere the compiler cannot
see it as a local, a field, an element or a closure environment.

Two limits are recorded rather than papered over:

- A local of an `async` function lives in the state struct that outlives the
  poll call that created it, so it is not released at scope exit; the
  environment's lifetime governs it instead.
- A handle built while lowering an expression that *consumes* it - the result of
  an inner call handed straight to an outer one, a method's receiver
  (`label(i).len()`), an operand of a string concatenation or comparison
  (`"pre-" + label(i)`), or a builtin's argument (`println(label(i))`) - is named
  by no local, and no callee can free it either: a callee borrows its parameters
  rather than owning them (`ownHandleSlot` records `let` slots and assignment
  targets, never a parameter slot, so no release is emitted for one). The caller
  therefore releases it once the consumer has returned, which is what
  `exprTemp`/`releaseCallTemps` in `pkg/codegen/llvm/emitter_rc.go` do for the
  function, method, through-value, builtin and string-operator paths. Two
  exceptions keep the rule honest:
  - a value the expression merely *copies* - a variable read, a field read, an
    index read - is not recorded: the copy borrows the owner's reference for the
    duration of the call and the owner still releases it, so a release here would
    be one too many;
  - a consumer that hands back a *view into* its input (`fn head2(s: String) ->
    &str { return s[0..2] }`, the `trim` builtins) does not release the
    argument, because the result would then point at freed bytes. A view into a
    temporary therefore keeps that temporary alive for the life of the program,
    which is the shape of this limit that remains.
  `tests/integration/test_rc_call_arg_temp.kova` and `test_rc_expr_temp.kova`
  pin the rule: 500-1 000 iterations of each shape leave the live-byte total
  unchanged and free one buffer per iteration, where before this existed the same
  loops leaked (measured: 7 890 bytes and no frees for the argument case, 4 780
  for a receiver whose builtin branch lowered it twice, 2 390 for an operand and
  for a builtin argument) and `gc_collect()` found nothing to reclaim, because a
  leaked count-1 object is not a cycle.

One representation limit is not a leak but a shared-state rule. A `fn(T) -> R`
value is a bare code pointer, so a capturing closure coerced to it cannot carry
its environment; the environment lives in a per-site global that the thunk
reads, and that global owns it — each creation releases the environment it
replaces, so at most one is alive per closure site. Two `fn` values produced at
the same site therefore share the most recent captures, and a program that needs
independent capture state MUST use a `dyn Fn` object (whose fat pointer carries
its own environment), not a `fn` pointer.

### 7.2 No finalizers

Kova has no destructors, finalizers, or `Drop` trait. Reclaiming a heap object
runs no user code. If a value owns a resource that must be released
deterministically, the program MUST use `with` (§8) or an explicit `close` call.

### 7.3 Sharing and mutation

Copying a `String`, `Vec`, `HashMap`, or `Set` descriptor copies the handle, not
the buffer, so two handles may point at one allocation, and so may any number of
references and views. Mutating through one is visible through the others (§3.3).
That is the language's memory model rather than a gap in it: allocation is
reclaimed by a reference count that every owner shares, and shared mutation is
what a reference means. A
program that needs two independent buffers MUST build the second one.

### 7.4 What a byte count means, and why it no longer depends on the C compiler

`gc_collect()` returns the sum of the sizes the allocator was asked for, over the
objects it freed, and `gc_live_bytes()` is maintained the same way: the requested
`sz` is added when an object is allocated and subtracted when it is freed. Both
are therefore arithmetic on the request rather than a measurement of the process
heap — a 2-byte `String` counts 2 bytes whatever the allocator rounds it up to,
and the figures do not move with the C library.

The counters are also a function of the emitted IR alone. Root discovery is the
`kova_retain`/`kova_release` the compiler emits, and the collector reaches an
object's children through the layout `kova_gc_set_children` recorded, so what is
live is what the counts say is live. The same program compiled against these
sources reports the same `gc_live_bytes()` and the same reclaimed byte count
under any conforming compiler at any optimisation level.

That was not always true, and the record matters because a fixture can be built
on the numbers. The pre-port C collector — the file that lived in `runtime/`
and that the runtime port deleted (chapter 08 §5.1) — discovered roots by
scanning memory: it walked the mapped stack from the current stack pointer to
the top of the stack's VMA, scanned the `setjmp` register save area, and traced
an object by treating any word in its payload that happened to fall inside
*another* managed object as a reference. Its allocation accounting was exact too,
but the set of objects those scans called live was a function of what words
happen to sit in dead stack slots and stale save areas — the C compiler's
choice, not the program's. No undefined behaviour was involved; the input to the
collector was codegen.

The consequence was measured, not theorised. `test_gc_live_set.kova` builds
60 000 two-byte strings into a `Vec` — whose doubling abandons growth buffers
summing to 2²…2¹⁶ elements × 8 bytes = 1 048 544 bytes on the way — and then
calls `gc_collect()` with the whole set still reachable through the buffer. Same
emitted IR, same runtime source, same `-O2`: **gcc 15 reported 54 457 bytes
reclaimed and gcc 13.3.0 reported 1 234 110**, the second figure being that
abandoned pool nearly intact, while the number of threshold collections that had
fired on the way was 5 against 3. The feedback is the point: the threshold is
tested against bytes the accounting says are allocated, so retaining garbage — a
stale stack word naming it — delays the next collection, which leaves more
garbage standing when the explicit one runs. Every element read back as `sx` in
both runs, so the count was never a property of the live set.

The same sensitivity reproduces on one compiler by changing only codegen: a
standalone reconstruction of that collector, driven through the same allocation
sequence, reports 382 142 bytes reclaimed and 644 322 live under `gcc -O0`, and
382 144 / 644 288 under `-O1` — one object's worth of difference, every element
intact in both. Nothing about the program changed; a stack slot did.

Two rules follow.

- A fixture MUST NOT assert an absolute byte count whose value depends on when a
  collection fired. Assert what is read back, or a delta across an operation the
  fixture performs itself. `test_gc_live_set.kova` asserts the 60 000 elements
  and the length; the count assertions that remain — `test_rc_free_at_zero.kova`,
  `test_gc_reclaim.kova`, `test_rc_cycle_collected.kova`,
  `test_rc_cycle_no_leak.kova`, `test_rc_boxed_trait_dropped.kova`,
  `test_rc_closure_env_bounded.kova` — are deltas around a release or a
  `gc_collect()` the fixture calls, which §7.1 makes exact.
- A collector MUST NOT rediscover roots by scanning memory. A scan is exactly
  what made the numbers toolchain-dependent, and
  `pkg/harness/rc_runtime_test.go` fails if one comes back.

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

Multiple resources are released in **reverse acquisition order** (right to left;
the innermost `with` first). A resource that is not used in the body produces
`W-WITH-UNUSED`, because the block then only acquires and releases it.

A resource may not escape its block: storing it in an outer binding, returning
it, or capturing it in a closure that outlives the block is `E-WITH-ESCAPE`.
`async with` is not supported (`E-WITH-ASYNC`); the binding must be a single
identifier (`E-WITH-PARSE`). A resource type that does not implement
`ContextManager` is `E-WITH-TRAIT`.

Because `close` consumes the binding's *representation*, releasing a handle does
not itself free the buffer while another owner still names it: the runtime frees
it once the last owner releases it. `with` is about running `close`, not about freeing memory.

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

1. **Nothing is checked about value use.** There is no borrow checker: no move
   tracking, no exclusivity rule, no lifetime rule, and no diagnostic for
   overlapping references (§4.2).
2. **A reference to stack storage is not checked against its frame.** A program
   that stores such a reference in something that outlives the frame reads dead
   storage (§4.4). By-reference closure captures are the exception the language
   handles: the captured local is moved onto the managed heap (§5.1).
3. **Heap-backed values are not isolated.** Two handles, references or views of
   one allocation see each other's writes (§3.3, §7.3).
4. **The repeat form rejects an owning element with `count > 1`** instead of
   producing independent copies (§6.2).
5. **Array and slice indexing are unchecked** at run time (§9).
6. **`&mut` is not exclusive** and does not imply anything about other
   references (§4.2).
7. **No destructors or finalizers**; heap reclamation runs no user code (§7.2).
8. **No stack unwinding**; a panic terminates the process and skips `finally`
   (§8.3).
9. **A reference cycle is reclaimed only by a collection**, not by the release
   that would have freed a chain: `gc_collect()`, or the automatic collection at
   the allocation threshold, is what frees it (§7.1).
10. **Closure environments and captured cells are owned by the closure**, not by
    the frame that made it: a closure kept alive by a global keeps its captures
    alive, and they die with the closure's last owner.
11. **Some handles are never released**, listed in §7.1: a local of an `async`
    function, and a handle built and consumed inside one expression.

## 11. Implementation evidence

- Captured locals that must outlive their frame:
  `pkg/codegen/llvm/emitter_capture_box.go` (`heapSlotForCapture`), fed by
  `LocalVar.NeedsHeapSlot` from the capture analysis in
  `pkg/sema/checker_exprs.go`; closure environments are allocated with
  `kova_gc_alloc` in `pkg/codegen/llvm/emitter_expressions.go`.
- The repeat-form rule: `pkg/sema/checker_repeat_copy.go`
  (`repeatElementOwnsHeap`), applied from `pkg/sema/checker_calls.go`.
- Heap, reference counts and cycle collector: `std/runtime/gc.kova`
  (`kova_gc_alloc` and its `_owned`/`_strided` variants,
  `kova_gc_set_children`, `kova_retain`, `kova_release`, `kova_gc_rc`,
  `kova_gc_stride_of`, `kova_gc_collect`, `gc_lookup`, `gc_child`,
  `gc_mark_live_from`), the abort path in `std/runtime/format.kova`
  (`kova_panic`), and the retain/release decisions in
  `pkg/codegen/llvm/emitter_rc.go`. Nothing here is C any more: the collector
  was the last tranche of the runtime port, and chapter 08 §5.1 records it.
- Executable evidence for counts and cycles:
  `tests/integration/test_rc_free_at_zero.kova`,
  `test_rc_call_arg_temp.kova`, `test_rc_expr_temp.kova`,
  `test_rc_cycle_collected.kova`,
  `test_rc_cycle_no_leak.kova`, `test_gc_reclaim.kova`, `test_gc_live_set.kova`.
- The toolchain dependence §7.4 records, and the guard against its return:
  `pkg/harness/rc_runtime_test.go` (`TestRuntimeHasNoTracingOrStackScanningCollector`
  fails if a stack VMA walk, a register save area or an interior-pointer payload
  scan reappears in `std/runtime/*.kova`).
- Resource release: `std/context.kova`, `pkg/sema/checker_with.go`
  (`withProtocolTrait`, `withCloseMethod`, `withCloseBlock`).
- Slicing and UTF-8 checks: `pkg/codegen/llvm/emitter_slices.go`
  (`lowerSlice`, `emitSliceBoundsCheck`, `emitUTF8BoundaryCheck`).
- Index lowering: `pkg/codegen/llvm/emitter_expressions.go` (`IndexExpr`).
- Executable evidence: `tests/integration/test_ref_*` (assignment, aliasing,
  overlapping references), `test_closure_return_byref_capture`,
  `test_closure_capture_mutates_outer`, `test_gc_*` (allocation, retention,
  collection, stress), the `with` tests in `pkg/sema/checker_with_test.go`, and
  `examples/references.kova`.
