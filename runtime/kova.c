// Kova runtime library (C source).
//
// Provides:
//   - Memory allocation via the GC allocator
//   - String operations (concat, length, conversion to/from integers)
//   - Print helpers (int, float, bool, char, str) used by the LLVM IR
//   - Panic handler
//
// The runtime is compiled into a static archive (libkova.a) and linked
// into every Kova executable.

#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <stdint.h>
#include <stdbool.h>
#include <setjmp.h>
#include <errno.h>

// Mirror the KOVA_IO_ERR_* constants from runtime/kova.h, since
// kova.c does not include kova.h to avoid struct-redefinition conflicts.
#define KOVA_IO_ERR_NONE        0
#define KOVA_IO_ERR_NOT_FOUND   1
#define KOVA_IO_ERR_PERMISSION  2
#define KOVA_IO_ERR_BAD_PATH    3
#define KOVA_IO_ERR_IO          4
#define KOVA_IO_ERR_NOMEM       5
#define KOVA_IO_ERR_UNKNOWN   255

// kova.h is not included here because it would conflict with local
// definitions of kova_future etc. The structs needed by the stdlib
// runtime extensions are defined locally below.

// ---- Memory: reference counting with a cycle collector ----
//
// Kova's heap is reference counted. Every allocation carries a header with
//
//   - `rc`, the number of *owned* references to the object;
//   - the layout of the object's children, so a release and the cycle
//     collector can walk the object graph without guessing (see below).
//
// Ownership is emitted by the compiler, not inferred here. The emitter emits
// `kova_retain` at every point where a heap-backed value (String, Vec, Set,
// HashMap, closure environment, boxed aggregate) is copied into a new owner,
// and `kova_release` at every point where that owner dies. Codegen describes
// the copy/drop points in spec/07-memory.md; the runtime only counts.
//
// Three properties are deliberate:
//
//  1. **A fresh allocation has `rc == 0`.** Allocation does not by itself
//     create an owned reference; the first `kova_retain` does. An object no
//     owner ever claims - a temporary that is read and discarded inside one
//     expression - therefore stays at `rc == 0` and is never freed by a
//     release. That is the safe direction: an unbalanced retain leaks, it
//     cannot free memory another part of the program is still reading.
//
//  2. **`kova_retain`/`kova_release` are validated.** They resolve their
//     argument against the heap's pointer table and do nothing when it names
//     no live object. A release therefore cannot be tricked by a string
//     literal (a global, not a heap object), a slice view (an interior
//     pointer) or an already freed allocation into corrupting memory. This
//     is also what makes the emitted calls cheap to get right: a redundant
//     one is a no-op rather than a crash.
//
//  3. **`gc_collect()` is a cycle collector.** Reference counting reclaims
//     acyclic garbage at the moment the last owner goes away, so the only
//     garbage left is a cycle: two or more objects that keep each other at
//     `rc >= 1` while nothing outside the cycle points at any of them.
//     Collection is a trial deletion (Bacon & Rajan): subtract every
//     reference that comes from inside the heap from a copy of each count,
//     then treat the objects whose count is still positive as externally
//     referenced and mark everything reachable from them. What is left is
//     unreachable, and is freed. There is **no conservative stack scan**: the
//     collector never looks at the machine stack or the registers, because
//     with reference counting every live reference is already accounted for
//     in an object's count.
//
// Objects that no owner ever claimed (`rc == 0`) are never freed by a
// collection either, because a borrowed temporary in a live frame can point
// at one and the collector has no root set to prove otherwise. They are the
// price of a language with no borrow checker, and spec/07-memory.md records
// it as a limit rather than hiding it.

// The child layout of an object.
//
// KOVA_GC_CHILDREN_NONE   the payload holds no heap pointers (a character
//                         buffer, a hash-table bucket array, ...).
// KOVA_GC_CHILDREN_STRIDE the payload is an array of `stride`-byte elements
//                         whose *first* word is a heap pointer: a Vec's
//                         backing buffer of Strings, of Vecs, ...
//
// Only layouts that are exactly true are ever recorded. An object whose real
// layout is unknown is tagged NONE, which makes the collector under-count its
// references; under-counting keeps an object alive (a leak), while
// over-counting could free one that is still referenced.
#define KOVA_GC_CHILDREN_NONE   0
#define KOVA_GC_CHILDREN_STRIDE 1

// Collector marks (only live for the duration of one collection).
#define GC_MARK_CANDIDATE 1 // a cycle-collection candidate, not yet known live
#define GC_MARK_UNOWNED   2 // rc == 0: never collected (see (1) above)
#define GC_MARK_LIVE      3 // reachable from an externally referenced object
#define GC_MARK_DEAD      4 // proven garbage, about to be freed

// Forward declarations: gc_alloc collects at the threshold, gc_free_object
// releases children through the public entry point.
int64_t kova_gc_collect(void);
void kova_release(void *p);
void kova_gc_set_children_at(void *p, int64_t stride, int64_t off);

typedef struct gc_object {
    size_t size;   // payload size in bytes
    int64_t rc;    // owned references; 0 means "no owner"
    int64_t trial; // scratch: rc minus internal references, per collection
    int32_t kind;  // KOVA_GC_CHILDREN_*
    int32_t marked;
    int64_t stride; // element stride when kind == KOVA_GC_CHILDREN_STRIDE
    int64_t child_off; // byte offset of the pointer word inside one element
    struct gc_object *next;
    struct gc_object *prev; // doubly linked so a free can unlink in O(1)
    // Payload follows the header, 8-byte aligned by the header's own size.
} gc_object_t;

static gc_object_t *gc_head = NULL;
static int64_t gc_live_bytes = 0;    // bytes currently allocated
static int64_t gc_freed_bytes = 0;   // bytes returned by releases
static int64_t gc_alloc_count = 0;   // allocations ever made
static int64_t gc_free_count = 0;    // objects ever freed at rc == 0
static int64_t gc_collect_count = 0; // explicit + threshold collections
static int64_t gc_threshold = 1024 * 1024;

// A pointer table keyed by payload address.
//
// `kova_release` runs once per dead owner, so resolving its argument must not
// walk the object list: a program that builds 60 000 strings would pay
// O(objects) per release. The table is open addressed with tombstones and
// grows at a 70% load factor, which keeps both retain and release constant
// time, and it answers exactly - an interior pointer does not resolve.
typedef struct gc_slot {
    char *key; // payload address, NULL when empty, (char *)1 when a tombstone
    gc_object_t *obj;
} gc_slot_t;

static gc_slot_t *gc_table = NULL;
static size_t gc_table_cap = 0;
static size_t gc_table_len = 0;   // live entries
static size_t gc_table_used = 0;  // live entries + tombstones

static size_t gc_ptr_hash(const char *p) {
    uint64_t v = (uint64_t)(uintptr_t)p;
    v ^= v >> 33;
    v *= 0xff51afd7ed558ccdULL;
    v ^= v >> 33;
    v *= 0xc4ceb9fe1a85ec53ULL;
    v ^= v >> 33;
    return (size_t)v;
}

static void gc_table_put(char *key, gc_object_t *obj);

static void gc_table_grow(void) {
    size_t old_cap = gc_table_cap;
    gc_slot_t *old = gc_table;
    size_t new_cap = old_cap ? old_cap * 2 : 1024;
    gc_slot_t *fresh = (gc_slot_t *)calloc(new_cap, sizeof(gc_slot_t));
    if (!fresh) return; // keep the old table; correctness does not depend on it
    gc_table = fresh;
    gc_table_cap = new_cap;
    gc_table_len = 0;
    gc_table_used = 0;
    for (size_t i = 0; i < old_cap; i++) {
        if (old[i].key && old[i].key != (char *)1) gc_table_put(old[i].key, old[i].obj);
    }
    free(old);
}

static void gc_table_put(char *key, gc_object_t *obj) {
    if (gc_table_cap == 0 || (gc_table_used + 1) * 10 >= gc_table_cap * 7) gc_table_grow();
    if (gc_table_cap == 0) return;
    size_t mask = gc_table_cap - 1;
    size_t i = gc_ptr_hash(key) & mask;
    size_t tombstone = (size_t)-1;
    while (gc_table[i].key) {
        if (gc_table[i].key == key) {
            gc_table[i].obj = obj;
            return;
        }
        if (gc_table[i].key == (char *)1 && tombstone == (size_t)-1) tombstone = i;
        i = (i + 1) & mask;
    }
    if (tombstone != (size_t)-1) {
        i = tombstone;
    } else {
        gc_table_used++;
    }
    gc_table[i].key = key;
    gc_table[i].obj = obj;
    gc_table_len++;
}

// gc_lookup: the live object whose payload starts exactly at `p`, or NULL.
static gc_object_t *gc_lookup(const void *p) {
    if (!p || gc_table_cap == 0) return NULL;
    char *key = (char *)p;
    size_t mask = gc_table_cap - 1;
    size_t i = gc_ptr_hash(key) & mask;
    size_t probes = 0;
    while (gc_table[i].key) {
        if (gc_table[i].key == key) return gc_table[i].obj;
        i = (i + 1) & mask;
        if (++probes > gc_table_cap) break;
    }
    return NULL;
}

// gc_table_remove: drop `key` from the pointer table, leaving a tombstone.
static void gc_table_remove(const void *p) {
    if (!p || gc_table_cap == 0) return;
    char *key = (char *)p;
    size_t mask = gc_table_cap - 1;
    size_t i = gc_ptr_hash(key) & mask;
    size_t probes = 0;
    while (gc_table[i].key) {
        if (gc_table[i].key == key) {
            gc_table[i].key = (char *)1; // tombstone
            gc_table[i].obj = NULL;
            gc_table_len--;
            return;
        }
        i = (i + 1) & mask;
        if (++probes > gc_table_cap) return;
    }
}

static void gc_free_object(gc_object_t *obj);

// gc_child_count / gc_child: enumerate the heap objects a payload points at.
static int64_t gc_child_count(const gc_object_t *obj) {
    if (obj->kind != KOVA_GC_CHILDREN_STRIDE) return 0;
    if (obj->stride < 8) return 0;
    return (int64_t)(obj->size / (size_t)obj->stride);
}

static void *gc_child(const gc_object_t *obj, int64_t i) {
    return *(void **)((char *)(obj + 1) + (size_t)i * (size_t)obj->stride +
                      (size_t)obj->child_off);
}

// gc_alloc: allocate `size` bytes with the given child layout, rc == 0.
static void *gc_alloc(int64_t size, int64_t stride) {
    if (size <= 0) size = 1;
    if (gc_live_bytes + size > gc_threshold) {
        kova_gc_collect();
        if (gc_live_bytes + size > gc_threshold) {
            gc_threshold = (gc_live_bytes + size) * 2;
        }
    }
    gc_object_t *obj = (gc_object_t *)malloc(sizeof(gc_object_t) + (size_t)size);
    if (!obj) {
        fprintf(stderr, "kova: out of memory (alloc %lld bytes)\n", (long long)size);
        exit(1);
    }
    obj->size = (size_t)size;
    obj->rc = 0;
    obj->trial = 0;
    obj->kind = (stride >= 8) ? KOVA_GC_CHILDREN_STRIDE : KOVA_GC_CHILDREN_NONE;
    obj->stride = (stride >= 8) ? stride : 0;
    obj->child_off = 0;
    obj->marked = 0;
    obj->next = gc_head;
    obj->prev = NULL;
    if (gc_head) gc_head->prev = obj;
    gc_head = obj;
    gc_live_bytes += size;
    gc_alloc_count++;
    gc_table_put((char *)(obj + 1), obj);
    return (void *)(obj + 1);
}

// kova_gc_alloc: allocate `size` bytes of managed memory with no children.
void *kova_gc_alloc(int64_t size) {
    return gc_alloc(size, 0);
}

// gc_alloc_owned: allocate a buffer the runtime hands to a program-visible
// value, so the value's descriptor owns exactly one reference from birth.
// Everything the runtime builds - a concatenated string's characters, a Vec's
// backing buffer, a hash table's buckets - is allocated this way; codegen then
// retains it once per copy of the descriptor and releases it when the last copy
// dies, which is what makes a release able to free runtime-built storage.
static void *gc_alloc_owned(int64_t size) {
    void *p = gc_alloc(size, 0);
    gc_object_t *obj = gc_lookup(p);
    if (obj) obj->rc = 1;
    return p;
}

// gc_alloc_owned_strided: as gc_alloc_owned, for an array of `stride`-byte
// elements whose first word is a heap pointer.
// kova_gc_alloc_owned: allocate a buffer the emitter hands to a
// program-visible value, so the value owns exactly one reference from birth.
//
// A boxing coercion (a concrete value stored behind a `dyn Trait` fat pointer,
// a closure's `{ fn_ptr, env_ptr }` pair behind an `Fn` object) has to produce
// something whose count starts at 1: `kova_gc_alloc` returns count 0, which by
// design is never freed, so a box built that way could not be reclaimed when
// the last copy of the fat pointer dies.
void *kova_gc_alloc_owned(int64_t size) { return gc_alloc_owned(size); }

static void *gc_alloc_owned_strided(int64_t size, int64_t stride) {
    void *p = gc_alloc(size, stride);
    gc_object_t *obj = gc_lookup(p);
    if (obj) obj->rc = 1;
    return p;
}

// gc_stride_of: the child stride recorded for `p` (0 when it has no children).
static int64_t gc_stride_of(const void *p) {
    gc_object_t *obj = gc_lookup(p);
    return obj ? obj->stride : 0;
}

// kova_gc_alloc_strided: allocate an array of `stride`-byte elements whose
// first word is a heap pointer (a Vec's backing buffer of heap values).
void *kova_gc_alloc_strided(int64_t size, int64_t stride) {
    return gc_alloc(size, stride);
}

// kova_gc_set_children: record the child layout of an existing allocation.
//
// Codegen knows the element type of the Vec it is building and calls this once
// the first element has allocated the backing buffer. A later request for a
// different stride is ignored: the layout of a buffer is a property of its
// first allocation, and a caller that disagrees has the wrong type.
void kova_gc_set_children(void *p, int64_t stride) {
    kova_gc_set_children_at(p, stride, 0);
}

// kova_gc_set_children_at: as kova_gc_set_children, for elements whose heap
// pointer is not their first word.
//
// A `dyn Trait` element is a { vtable, data } fat pointer: the vtable is a
// global and the data word is the allocation that owns the value, so a
// `Vec[dyn Trait]` buffer can only be walked correctly with stride 16 and an
// offset of 8. Without the offset the buffer would either not release its
// elements (a leak) or release a vtable as if it were an allocation.
void kova_gc_set_children_at(void *p, int64_t stride, int64_t off) {
    gc_object_t *obj = gc_lookup(p);
    if (!obj) return;
    if (obj->kind != KOVA_GC_CHILDREN_NONE) return;
    if (stride < 8) return;
    if (off < 0 || off + 8 > stride) return;
    obj->kind = KOVA_GC_CHILDREN_STRIDE;
    obj->stride = stride;
    obj->child_off = off;
}

// kova_retain: record one more owned reference to `p`. Returns `p`, so the
// emitter can wrap a value where it is produced.
void *kova_retain(void *p) {
    gc_object_t *obj = gc_lookup(p);
    if (obj) obj->rc++;
    return p;
}

// gc_unlink: remove `obj` from the live object list in O(1).
//
// The list is threaded through the objects themselves and every free goes
// through here, so it must not walk: a program that allocates and drops
// 60 000 strings would pay O(live) per free, which is quadratic.
static void gc_unlink(gc_object_t *obj) {
    if (obj->prev) {
        obj->prev->next = obj->next;
    } else {
        gc_head = obj->next;
    }
    if (obj->next) obj->next->prev = obj->prev;
}

// gc_free_object: release the children of a dead owner, then the object.
static void gc_free_object(gc_object_t *obj) {
    int64_t n = gc_child_count(obj);
    for (int64_t i = 0; i < n; i++) {
        void *child = gc_child(obj, i);
        if (child) kova_release(child);
    }
    gc_table_remove((char *)(obj + 1));
    gc_unlink(obj);
    gc_live_bytes -= (int64_t)obj->size;
    gc_freed_bytes += (int64_t)obj->size;
    gc_free_count++;
    free(obj);
}

// kova_release: drop one owned reference to `p`, freeing it when the count
// reaches zero. A pointer that names no live object is ignored, and an object
// no owner ever claimed (rc == 0) is not freed: see the header comment.
void kova_release(void *p) {
    gc_object_t *obj = gc_lookup(p);
    if (!obj) return;
    if (obj->rc <= 0) return;
    obj->rc--;
    if (obj->rc == 0) gc_free_object(obj);
}

// kova_gc_rc: the reference count of the object `p` names, or 0.
int64_t kova_gc_rc(void *p) {
    gc_object_t *obj = gc_lookup(p);
    return obj ? obj->rc : 0;
}

// kova_gc_live_bytes: bytes currently held by managed allocations.
int64_t kova_gc_live_bytes(void) { return gc_live_bytes; }

// kova_gc_freed_bytes: bytes returned to the allocator at rc == 0.
int64_t kova_gc_freed_bytes(void) { return gc_freed_bytes; }

// kova_gc_alloc_count: allocations ever made from the managed heap.
int64_t kova_gc_alloc_count(void) { return gc_alloc_count; }

// kova_gc_free_count: objects ever freed because their count reached zero.
int64_t kova_gc_free_count(void) { return gc_free_count; }

// kova_gc_collect_count: collections performed (explicit or at the threshold).
int64_t kova_gc_collect_count(void) { return gc_collect_count; }

// gc_mark_live: mark `obj` and everything reachable from it as live.
static void gc_mark_live(gc_object_t *obj) {
    if (!obj || obj->marked == GC_MARK_LIVE || obj->marked == GC_MARK_DEAD) return;
    obj->marked = GC_MARK_LIVE;
    int64_t n = gc_child_count(obj);
    for (int64_t i = 0; i < n; i++) {
        gc_object_t *child = gc_lookup(gc_child(obj, i));
        if (child) gc_mark_live(child);
    }
}

// kova_gc_collect: reclaim reference cycles, and nothing else.
//
// Acyclic garbage is already gone - every release freed at the moment its
// last owner died - so a collection only has work when objects keep each
// other alive. The algorithm is trial deletion:
//
//   1. copy each object's count into `trial`;
//   2. subtract one from `trial` for every reference that comes from inside
//      the heap (the child layout recorded at allocation time makes this
//      exact, not a guess);
//   3. any object whose `trial` is still positive is referenced from outside
//      the heap - from a live frame - and is therefore a root: mark it and
//      everything it reaches as live;
//   4. everything that is still a candidate is unreachable, so it is a cycle:
//      free it.
//
// Objects with `rc == 0` take no part: no owner exists, so no release can free
// them and the collector has no root set that could prove a borrowed temporary
// in a live frame is not pointing at one.
//
// Returns the number of bytes reclaimed.
int64_t kova_gc_collect(void) {
    gc_collect_count++;
    int64_t freed = 0;
    for (gc_object_t *o = gc_head; o; o = o->next) {
        o->trial = o->rc;
        o->marked = (o->rc > 0) ? GC_MARK_CANDIDATE : GC_MARK_UNOWNED;
    }
    // Phase 1: trial deletion - subtract every reference that comes from
    // inside the heap.
    for (gc_object_t *o = gc_head; o; o = o->next) {
        int64_t n = gc_child_count(o);
        for (int64_t i = 0; i < n; i++) {
            gc_object_t *child = gc_lookup(gc_child(o, i));
            if (child) child->trial--;
        }
    }
    // Phase 2: mark from the objects that are referenced from outside.
    for (gc_object_t *o = gc_head; o; o = o->next) {
        if (o->marked == GC_MARK_CANDIDATE && o->trial > 0) gc_mark_live(o);
    }
    // Phase 3: what is still a candidate is an unreachable cycle.
    for (gc_object_t *o = gc_head; o; o = o->next) {
        if (o->marked == GC_MARK_CANDIDATE) o->marked = GC_MARK_DEAD;
    }
    // Phase 4: free the garbage. Children inside the garbage set are freed
    // with it, so they are not released here; a child outside the set is a
    // live owner and its count must drop.
    for (gc_object_t *o = gc_head; o; o = o->next) {
        if (o->marked != GC_MARK_DEAD) continue;
        int64_t n = gc_child_count(o);
        for (int64_t i = 0; i < n; i++) {
            gc_object_t *child = gc_lookup(gc_child(o, i));
            if (child && child->marked != GC_MARK_DEAD) kova_release(child);
        }
    }
    gc_object_t *cur = gc_head;
    while (cur) {
        gc_object_t *next = cur->next;
        if (cur->marked == GC_MARK_DEAD) {
            gc_unlink(cur);
            gc_table_remove((char *)(cur + 1));
            gc_live_bytes -= (int64_t)cur->size;
            gc_freed_bytes += (int64_t)cur->size;
            gc_free_count++;
            freed += (int64_t)cur->size;
            free(cur);
        }
        cur = next;
    }
    return freed;
}


// kova_panic prints a panic message to stderr and aborts the process.
//
// Panic strategy: abort (not unwinding). Kova v1 does not implement
// stack unwinding — a panic is a fatal, non-recoverable event that
// terminates the process immediately after the diagnostic is printed.
// This is documented in the language specification.
//
// Double-panic guard: the kova_panic_in_progress flag is set when
// kova_panic is entered. If kova_panic is called recursively (e.g.
// from a cleanup routine running during a panic), the guard triggers
// immediate abort without further formatting, preventing unbounded
// recursion.
static int kova_panic_in_progress = 0;

void kova_panic(const char *msg) {
    if (kova_panic_in_progress) {
        // Double-panic: abort immediately without further formatting.
        fputs("kova: double panic detected; aborting\n", stderr);
        abort();
    }
    kova_panic_in_progress = 1;
    fprintf(stderr, "kova: panic: %s\n", msg ? msg : "(no message)");
    kova_panic_in_progress = 0;
    exit(1);
}

// ---- String helpers ----

int64_t kova_str_len(const char *ptr, int64_t len) {
    return len;
}

int32_t kova_str_cmp(const char *a, int64_t la, const char *b, int64_t lb) {
    int64_t min = la < lb ? la : lb;
    int32_t r = memcmp(a, b, (size_t)min);
    if (r != 0) return r;
    if (la < lb) return -1;
    if (la > lb) return 1;
    return 0;
}

// kova_str_concat: allocate a new buffer holding a + b.
// Returns the pointer (caller treats as { ptr, len, cap }).
// Either input may be NULL (treated as empty).
char *kova_str_concat(const char *a, int64_t la, const char *b, int64_t lb) {
    if (la <= 0 || a == NULL) {
        int64_t sz = lb > 0 ? lb : 0;
        char *buf = (char *)gc_alloc_owned(sz);
        if (lb > 0 && b) memcpy(buf, b, (size_t)lb);
        return buf;
    }
    if (lb <= 0 || b == NULL) {
        char *buf = (char *)gc_alloc_owned(la);
        memcpy(buf, a, (size_t)la);
        return buf;
    }
    int64_t total = la + lb;
    char *buf = (char *)gc_alloc_owned(total);
    memcpy(buf, a, (size_t)la);
    memcpy(buf + la, b, (size_t)lb);
    return buf;
}

// Convert an i64 to a decimal string. Buffer must be at least 21 bytes.
void kova_int_to_str(int64_t value, char *buf) {
    snprintf(buf, 32, "%lld", (long long)value);
}

// Unsigned counterpart of kova_int_to_str: an unsigned value above i64::MAX has
// no signed 64-bit spelling, so formatting it through kova_int_to_str (%-lld)
// produced a negative number. Buffer must be at least 21 bytes.
void kova_u64_to_str(uint64_t value, char *buf) {
    snprintf(buf, 32, "%llu", (unsigned long long)value);
}

int64_t kova_str_to_int(const char *ptr, int64_t len) {
    char tmp[32];
    int64_t n = len < 31 ? len : 31;
    memcpy(tmp, ptr, (size_t)n);
    tmp[n] = 0;
    return (int64_t)strtoll(tmp, NULL, 10);
}

// ---- F-string interpolation formatting (PRD p2-03) ----
//
// The format-spec grammar lives in the compiler, not here: pkg/sema parses a
// spec such as `>8` or `.2f`, validates it against the interpolated
// expression's type at compile time and reports E-FMT-SPEC when the two do not
// fit. These helpers therefore take the *decoded* fields instead of the spec
// text, so there is exactly one implementation of the grammar and the runtime
// cannot come to disagree with the checker about what `{n:>8}` means.
//
// The encoding is shared with pkg/sema/format_spec.go and
// pkg/codegen/llvm/emitter_builtins.go:
//
//   base   2, 8, 10 or 16 for an integer (10 unless the spec names a base)
//   upper  1 for `X`, else 0
//   align  0 = left `<`, 1 = right `>` (the default), 2 = centre `^`
//   fill   the padding byte, ' ' unless the spec names a fill character
//   zero   1 for the `0` flag: zeros go after any sign or base prefix
//   width  minimum field width, 0 for no padding
//   prec   digits after the decimal point, -1 when the spec names none
//   ftype  0 = `%g` (the default), 1 = `%f`, 2 = `%e`
//
// Each helper returns a GC-allocated buffer and stores its byte length through
// out_len. The length excludes the terminating NUL: it becomes the String's
// length, which has to be what `len()` reports for the same text written as a
// literal.

// kova_fmt_pad copies body into a buffer at least `width` bytes wide, applying
// the alignment, fill byte and zero flag. `body` may be NULL when blen is 0.
static char *kova_fmt_pad(const char *body, int64_t blen, int64_t width,
                          int64_t align, int64_t fill, int64_t zero,
                          int64_t *out_len) {
    int64_t pad = width > blen ? width - blen : 0;
    int64_t total = blen + pad;
    // The `0` flag replaces the fill byte: `{n:06}` is `000042`, not `   042`.
    // Python's `0` implies both a '0' fill and `=` alignment (zeros go after the
    // sign), which is what the head handling below implements.
    char pad_byte = zero ? '0' : (char)fill;
    char *buf = (char *)gc_alloc_owned(total > 0 ? total : 1);
    int64_t pos = 0;
    int64_t head = 0;
    if (zero && pad > 0) {
        // A sign or a base prefix stays in front of the zeros: `-0042`,
        // `0x00ff`. Without this the digits moved and `-42` padded to 5 with
        // zeros read `000-42`.
        //
        // The two are not alternatives: a negative value written in a base has
        // both (`-0x2a`), and the zeros belong after both of them. Testing them
        // with an if/else-if meant the sign matched first and suppressed the
        // prefix test, so `{neg:08x}` came out `-0000x2a` -- zeros wedged
        // between the sign and the `0x`, which no reader can parse.
        if (blen > 0 && (body[0] == '-' || body[0] == '+')) {
            head = 1;
        }
        if (blen > head + 2 && body[head] == '0' &&
            (body[head + 1] == 'x' || body[head + 1] == 'X' ||
             body[head + 1] == 'o' || body[head + 1] == 'b')) {
            head += 2;
        }
    }
    if (head > 0) {
        memcpy(buf, body, (size_t)head);
        pos = head;
        for (int64_t i = 0; i < pad; i++) buf[pos++] = pad_byte;
        if (blen > head) memcpy(buf + pos, body + head, (size_t)(blen - head));
        pos += blen - head;
    } else if (align == 2 && pad > 0) {
        // Python puts the odd byte of a centred field on the right.
        int64_t left = pad / 2;
        for (int64_t i = 0; i < left; i++) buf[pos++] = pad_byte;
        if (blen > 0) memcpy(buf + pos, body, (size_t)blen);
        pos += blen;
        for (int64_t i = 0; i < pad - left; i++) buf[pos++] = pad_byte;
    } else if (align == 1 && pad > 0) {
        for (int64_t i = 0; i < pad; i++) buf[pos++] = pad_byte;
        if (blen > 0) memcpy(buf + pos, body, (size_t)blen);
        pos += blen;
    } else {
        if (blen > 0) memcpy(buf + pos, body, (size_t)blen);
        pos += blen;
        for (int64_t i = 0; i < pad; i++) buf[pos++] = pad_byte;
    }
    *out_len = pos;
    return buf;
}

// kova_fmt_magnitude renders mag in `base`, most significant digit first, and
// returns the number of bytes written.
static int64_t kova_fmt_magnitude(uint64_t mag, int64_t base, int64_t upper,
                                  char *out) {
    static const char lower_digits[] = "0123456789abcdef";
    static const char upper_digits[] = "0123456789ABCDEF";
    const char *digits = upper ? upper_digits : lower_digits;
    char tmp[72];
    int64_t n = 0;
    if (base < 2 || base > 16) base = 10;
    if (mag == 0) {
        tmp[n++] = '0';
    }
    while (mag > 0) {
        tmp[n++] = digits[(int)(mag % (uint64_t)base)];
        mag /= (uint64_t)base;
    }
    for (int64_t i = 0; i < n; i++) out[i] = tmp[n - 1 - i];
    return n;
}

char *kova_fmt_int(int64_t v, int64_t base, int64_t upper, int64_t width,
                   int64_t align, int64_t fill, int64_t zero,
                   int64_t *out_len) {
    char body[96];
    int64_t n = 0;
    uint64_t mag;
    if (base != 2 && base != 8 && base != 16) base = 10;
    if (v < 0) {
        body[n++] = '-';
        // Negating i64::MIN is undefined; take the magnitude in two steps.
        mag = (uint64_t)(-(v + 1)) + 1;
    } else {
        mag = (uint64_t)v;
    }
    if (base == 16) {
        body[n++] = '0';
        body[n++] = upper ? 'X' : 'x';
    } else if (base == 8) {
        body[n++] = '0';
        body[n++] = 'o';
    } else if (base == 2) {
        body[n++] = '0';
        body[n++] = 'b';
    }
    n += kova_fmt_magnitude(mag, base, upper, body + n);
    return kova_fmt_pad(body, n, width, align, fill, zero, out_len);
}

char *kova_fmt_uint(uint64_t v, int64_t base, int64_t upper, int64_t width,
                    int64_t align, int64_t fill, int64_t zero,
                    int64_t *out_len) {
    char body[96];
    int64_t n = 0;
    if (base != 2 && base != 8 && base != 16) base = 10;
    if (base == 16) {
        body[n++] = '0';
        body[n++] = upper ? 'X' : 'x';
    } else if (base == 8) {
        body[n++] = '0';
        body[n++] = 'o';
    } else if (base == 2) {
        body[n++] = '0';
        body[n++] = 'b';
    }
    n += kova_fmt_magnitude(v, base, upper, body + n);
    return kova_fmt_pad(body, n, width, align, fill, zero, out_len);
}

char *kova_fmt_f64(double v, int64_t prec, int64_t ftype, int64_t width,
                   int64_t align, int64_t fill, int64_t zero,
                   int64_t *out_len) {
    char body[512];
    int n;
    if (ftype == 1) {
        n = prec >= 0 ? snprintf(body, sizeof body, "%.*f", (int)prec, v)
                      : snprintf(body, sizeof body, "%f", v);
    } else if (ftype == 2) {
        n = prec >= 0 ? snprintf(body, sizeof body, "%.*e", (int)prec, v)
                      : snprintf(body, sizeof body, "%e", v);
    } else {
        n = prec >= 0 ? snprintf(body, sizeof body, "%.*g", (int)prec, v)
                      : snprintf(body, sizeof body, "%g", v);
    }
    if (n < 0) n = 0;
    if ((size_t)n >= sizeof body) n = (int64_t)sizeof body - 1;
    return kova_fmt_pad(body, n, width, align, fill, zero, out_len);
}

char *kova_fmt_str(const char *s, int64_t slen, int64_t width, int64_t align,
                   int64_t fill, int64_t *out_len) {
    if (slen < 0) slen = 0;
    return kova_fmt_pad(s, slen, width, align, fill, 0, out_len);
}

// ---- Print helpers ----

void kova_print_str(const char *ptr, int64_t len) {
    if (len > 0) fwrite(ptr, 1, (size_t)len, stdout);
}

void kova_println_str(const char *ptr, int64_t len) {
    if (len > 0) fwrite(ptr, 1, (size_t)len, stdout);
    putchar('\n');
}

void kova_print_int(int64_t v) {
    printf("%lld", (long long)v);
}

// Unsigned counterpart of kova_print_int: an unsigned value above i64::MAX has
// no signed 64-bit spelling, so printing it through kova_print_int (%-lld)
// showed a negative number.
void kova_print_u64(uint64_t v) {
    printf("%llu", (unsigned long long)v);
}

void kova_print_float(double v) {
    printf("%g", v);
}

void kova_print_bool(int v) {
    fputs(v ? "true" : "false", stdout);
}

// (Clang's i1 type isn't directly available in C, so use int instead.)
void kova_print_bool_int(int v) {
    fputs(v ? "true" : "false", stdout);
}

// kova_char_to_utf8 encodes c as UTF-8 into buf and returns the number of bytes
// written, or 0 for a value that is not a Unicode scalar (negative, or past
// 0x10FFFF). At most four bytes are written, so buf must have room for four.
//
// This is the one place where a Kova char becomes bytes. `println(c)` and an
// f-string's `{c}` both go through it, so the two spellings of "print this char"
// cannot disagree -- and they did: interpolation rendered the code point, so
// `println(f"{c}")` printed `101` for 'e' while `println(c)` printed `e`, and a
// newline interpolated into a log line became the text `10`.
int64_t kova_char_to_utf8(int32_t c, char *buf) {
    if (c < 0) {
        return 0;
    }
    if (c < 0x80) {
        buf[0] = (char)c;
        return 1;
    }
    if (c < 0x800) {
        buf[0] = (char)(0xC0 | (c >> 6));
        buf[1] = (char)(0x80 | (c & 0x3F));
        return 2;
    }
    if (c < 0x10000) {
        buf[0] = (char)(0xE0 | (c >> 12));
        buf[1] = (char)(0x80 | ((c >> 6) & 0x3F));
        buf[2] = (char)(0x80 | (c & 0x3F));
        return 3;
    }
    if (c < 0x110000) {
        buf[0] = (char)(0xF0 | (c >> 18));
        buf[1] = (char)(0x80 | ((c >> 12) & 0x3F));
        buf[2] = (char)(0x80 | ((c >> 6) & 0x3F));
        buf[3] = (char)(0x80 | (c & 0x3F));
        return 4;
    }
    return 0;
}

void kova_print_char(int32_t c) {
    char buf[4];
    int64_t n = kova_char_to_utf8(c, buf);
    if (n > 0) {
        fwrite(buf, 1, (size_t)n, stdout);
    }
}

// ---- String format placeholder used by stderr printing ----
char __kova_fmt_s[] = "%s";

// ---- Async (v1: stub; tasks run synchronously) ----

typedef void (*kova_task_fn)(void *);

void kova_spawn(kova_task_fn fn, void *arg) {
    // v1: run synchronously
    fn(arg);
}

void kova_yield(void) {
    // no-op
}

// ---- Future runtime ----
//
// Kova futures are represented as a struct { poll_fn, state_ptr }.
// The poll function signature is: i8* poll(i8* state, i32* status_out)
//   - Returns: pointer to the result (NULL for unit-returning futures)
//   - Writes to *status_out: 0 = Pending, 1 = Ready
//
// `kova_block_on` drives a future to completion by polling it in a loop
// until it returns Ready. For futures that don't actually suspend (no
// real I/O), this completes in a single iteration.

typedef struct kova_future {
    void *poll_fn;   // i8* (*)(i8*, i32*)
    void *state;     // opaque state pointer
} kova_future;

// kova_block_on: drives a future to completion, returning the result pointer.
// For v1 (no real async I/O), futures complete on first poll. The loop
// still handles the rare case where a future returns Pending once and then
// becomes Ready on the next poll.
void *kova_block_on(kova_future fut) {
    int32_t status = 0;
    typedef void *(*poll_fn_t)(void *, int32_t *);
    poll_fn_t poll = (poll_fn_t) fut.poll_fn;
    void *state = fut.state;
    void *result = poll(state, &status);
    // For real async we'd loop with a yield here. For v1 (synchronous lowering
    // when no awaits hit Pending, or trivial futures that return Ready
    // immediately), one poll is enough. We still loop to handle the rare
    // multi-step case.
    int max_iters = 1000000;  // safety bound to avoid infinite loops
    while (status != 1 && max_iters-- > 0) {
        kova_yield();
        result = poll(state, &status);
    }
    if (status != 1) {
        fprintf(stderr, "kova: block_on exceeded iteration bound\n");
        abort();
    }
    return result;
}

// kova_spawn_future: schedules a future on the runtime executor.
// v1: single-threaded, runs to completion immediately via block_on.
void kova_spawn_future(kova_future fut) {
    kova_block_on(fut);
}

// kova_ready_poll: the poll function for futures created by make_future().
// Such futures wrap an already-computed value; the "state" pointer is the
// result pointer itself. Polling always returns Ready with that pointer.
void *kova_ready_poll(void *state, int32_t *status_out) {
    *status_out = 1;
    return state;
}

// kova_make_ready_future: wraps a heap-allocated value into a Ready future.
// The caller is responsible for having already stored the value at *result.
// Returns a Future whose state pointer is `result` and whose poll function
// is kova_ready_poll.
kova_future kova_make_ready_future(void *result) {
    kova_future fut;
    fut.poll_fn = (void *) kova_ready_poll;
    fut.state = result;
    return fut;
}

// ---- Panic variants ----

void kova_abort_with_msg(const char *msg) {
    fprintf(stderr, "kova: %s\n", msg);
    abort();
}

// ---- Vec<T> runtime ----
//
// Vec<T> is represented as { i8* data, i64 len, i64 cap }.
// The data pointer points to a heap-allocated buffer of `cap` elements,
// each of `elem_size` bytes. When `len == cap`, the buffer is realloc'd
// to `cap * 2` (or 8 if cap is 0).

// kova_vec_new: creates an empty Vec. Returns a {ptr, 0, 0} triple.
// We return via two out-params (len, cap) and the data pointer as ret val.
void *kova_vec_new(void) {
    return NULL; // empty vec: null data, len=0, cap=0
}

// kova_vec_push: pushes an element onto the vec. Returns the (possibly
// reallocated) data pointer. The caller must update their local copy.
// Parameters: data (current), len (current), cap (current), elem_size,
// element pointer. Updates *len and *cap in place.
void *kova_vec_push(void *data, int64_t *len, int64_t *cap, int64_t elem_size, void *elem) {
    int64_t cur_len = *len;
    int64_t cur_cap = *cap;
    if (cur_len >= cur_cap) {
        int64_t new_cap = cur_cap == 0 ? 4 : cur_cap * 2;
        // A grown buffer keeps the child layout its elements were allocated
        // with, so the cycle collector can still walk the Vec's elements.
        int64_t stride = gc_stride_of(data);
        void *new_data = gc_alloc_owned_strided(new_cap * elem_size, stride);
        if (data && cur_len > 0) {
            memcpy(new_data, data, (size_t)(cur_len * elem_size));
            // The copy owns the elements it now holds, so each element's
            // reference is counted once for the new buffer. Without this the
            // release of the old buffer below would free the very objects the
            // new buffer just took over, because a growth *moves* the elements
            // rather than duplicating them.
            if (stride >= 8) {
                for (int64_t i = 0; i < cur_len; i++) {
                    void *child = *(void **)((char *)new_data + (size_t)(i * stride));
                    if (child) kova_retain(child);
                }
            }
        }
        // The descriptor's reference moves to the new buffer; another
        // descriptor that copied the old one keeps it alive through its own
        // reference, which is why this release cannot free a shared buffer.
        kova_release(data);
        data = new_data;
        *cap = new_cap;
    }
    memcpy((char*)data + cur_len * elem_size, elem, (size_t)elem_size);
    *len = cur_len + 1;
    return data;
}

// kova_vec_get: gets a pointer to the element at index `idx`.
// Returns NULL if out of bounds.
void *kova_vec_get(void *data, int64_t len, int64_t elem_size, int64_t idx) {
    if (idx < 0 || idx >= len) {
        return NULL;
    }
    return (char*)data + idx * elem_size;
}

// kova_vec_pop: pops the last element. Copies it into `out` (which must
// be at least elem_size bytes). Returns 1 on success, 0 if empty.
int32_t kova_vec_pop(void *data, int64_t *len, int64_t elem_size, void *out) {
    if (*len == 0) {
        return 0;
    }
    *len = *len - 1;
    memcpy(out, (char*)data + (*len) * elem_size, (size_t)elem_size);
    return 1;
}

// kova_vec_len: returns the length of a vec.
int64_t kova_vec_len(int64_t len) {
    return len;
}

// kova_vec_is_empty: returns 1 if empty, 0 otherwise.
int32_t kova_vec_is_empty(int64_t len) {
    return len == 0 ? 1 : 0;
}

// ---- HashMap<K,V> runtime ----
//
// HashMap is represented as { i8* buckets, i64 len, i64 cap }.
// Internally, `buckets` points to an array of slots, each of size
// (key_size + val_size + 1). The extra byte is a "occupied" flag.
// Open addressing with linear probing. Hash is FNV-1a of the key bytes.

// Slot layout: [occupied:1 byte] [key:key_size] [val:val_size]

// Compute FNV-1a hash of arbitrary bytes.
static int64_t kova_hash(const void *data, int64_t len) {
    const uint8_t *p = (const uint8_t *)data;
    int64_t hash = 1469598103934665603ULL;
    for (int64_t i = 0; i < len; i++) {
        hash ^= (int64_t)p[i];
        hash *= 1099511628211ULL;
    }
    return hash;
}

// kova_hashmap_new: creates an empty map. Returns NULL (no buckets yet).
void *kova_hashmap_new(void) {
    return NULL;
}

// kova_hashmap_insert: inserts (key, val). If key exists, overwrites val.
// Returns the (possibly reallocated) buckets pointer.
// Updates *len and *cap in place.
void *kova_hashmap_insert(void *buckets, int64_t *len, int64_t *cap,
                           int64_t key_size, int64_t val_size,
                           void *key, void *val) {
    int64_t slot_size = 1 + key_size + val_size;
    int64_t cur_cap = *cap;
    if (cur_cap == 0) {
        cur_cap = 8;
        buckets = gc_alloc_owned(cur_cap * slot_size);
        memset(buckets, 0, (size_t)(cur_cap * slot_size));
        *cap = cur_cap;
    }
    // Check load factor — resize if > 75%
    if (*len * 4 >= cur_cap * 3) {
        int64_t new_cap = cur_cap * 2;
        void *new_buckets = gc_alloc_owned(new_cap * slot_size);
        memset(new_buckets, 0, (size_t)(new_cap * slot_size));
        // Rehash all existing entries
        for (int64_t i = 0; i < cur_cap; i++) {
            uint8_t *slot = (uint8_t *)buckets + i * slot_size;
            if (slot[0] == 0) continue;
            void *old_key = slot + 1;
            int64_t h = kova_hash(old_key, key_size);
            int64_t idx = (h & 0x7FFFFFFFFFFFFFFFLL) % new_cap;
            while (1) {
                uint8_t *new_slot = (uint8_t *)new_buckets + idx * slot_size;
                if (new_slot[0] == 0) {
                    memcpy(new_slot, slot, slot_size);
                    break;
                }
                idx = (idx + 1) % new_cap;
            }
        }
        // The descriptor's reference moves to the new bucket array. Every key
        // and value copied into it was retained at insert time, so the copies
        // in the old array are aliases and dropping the array loses nothing.
        kova_release(buckets);
        buckets = new_buckets;
        cur_cap = new_cap;
        *cap = cur_cap;
    }
    // Find slot for this key
    int64_t h = kova_hash(key, key_size);
    int64_t idx = (h & 0x7FFFFFFFFFFFFFFFLL) % cur_cap;
    while (1) {
        uint8_t *slot = (uint8_t *)buckets + idx * slot_size;
        if (slot[0] == 0) {
            // Empty slot — insert
            slot[0] = 1;
            memcpy(slot + 1, key, key_size);
            memcpy(slot + 1 + key_size, val, val_size);
            *len = *len + 1;
            break;
        }
        // Check if key matches
        if (memcmp(slot + 1, key, key_size) == 0) {
            // Key exists — overwrite value
            memcpy(slot + 1 + key_size, val, val_size);
            break;
        }
        idx = (idx + 1) % cur_cap;
    }
    return buckets;
}

// kova_hashmap_get: returns pointer to value, or NULL if not found.
void *kova_hashmap_get(void *buckets, int64_t cap,
                        int64_t key_size, int64_t val_size, void *key) {
    if (buckets == NULL || cap == 0) return NULL;
    int64_t slot_size = 1 + key_size + val_size;
    int64_t h = kova_hash(key, key_size);
    int64_t idx = (h & 0x7FFFFFFFFFFFFFFFLL) % cap;
    for (int64_t i = 0; i < cap; i++) {
        uint8_t *slot = (uint8_t *)buckets + idx * slot_size;
        if (slot[0] == 0) return NULL;
        if (memcmp(slot + 1, key, key_size) == 0) {
            return slot + 1 + key_size;
        }
        idx = (idx + 1) % cap;
    }
    return NULL;
}

// kova_hashmap_contains: returns 1 if key exists, 0 otherwise.
int32_t kova_hashmap_contains(void *buckets, int64_t cap,
                                int64_t key_size, int64_t val_size, void *key) {
    return kova_hashmap_get(buckets, cap, key_size, val_size, key) != NULL ? 1 : 0;
}

// kova_hashmap_remove: removes key. Returns 1 if found, 0 if not.
// Does NOT shrink the table — just marks slot as empty.
int32_t kova_hashmap_remove(void *buckets, int64_t cap,
                             int64_t key_size, int64_t val_size, void *key,
                             int64_t *len) {
    if (buckets == NULL || cap == 0) return 0;
    int64_t slot_size = 1 + key_size + val_size;
    int64_t h = kova_hash(key, key_size);
    int64_t idx = (h & 0x7FFFFFFFFFFFFFFFLL) % cap;
    for (int64_t i = 0; i < cap; i++) {
        uint8_t *slot = (uint8_t *)buckets + idx * slot_size;
        if (slot[0] == 0) return 0;
        if (memcmp(slot + 1, key, key_size) == 0) {
            slot[0] = 0;
            *len = *len - 1;
            return 1;
        }
        idx = (idx + 1) % cap;
    }
    return 0;
}

// kova_hashmap_len: returns the number of entries.
int64_t kova_hashmap_len(int64_t len) {
    return len;
}

// kova_hashmap_is_empty: returns 1 if empty.
int32_t kova_hashmap_is_empty(int64_t len) {
    return len == 0 ? 1 : 0;
}

// ---- Set<T> runtime ----
// Set is a HashMap<T, unit> where val_size = 0.
// We reuse the hashmap functions with val_size=0, but the slot layout
// becomes [occupied:1] [key:key_size] (no value bytes).

// kova_set_new: same as hashmap_new
// kova_set_insert: same as hashmap_insert with val_size=0
// kova_set_contains: same as hashmap_contains with val_size=0
// kova_set_remove: same as hashmap_remove with val_size=0
// We provide thin wrappers for clarity.

void *kova_set_new(void) { return kova_hashmap_new(); }

void *kova_set_insert(void *buckets, int64_t *len, int64_t *cap,
                       int64_t key_size, void *key) {
    // Use val_size=0, val=NULL
    return kova_hashmap_insert(buckets, len, cap, key_size, 0, key, NULL);
}

int32_t kova_set_contains(void *buckets, int64_t cap,
                           int64_t key_size, void *key) {
    return kova_hashmap_contains(buckets, cap, key_size, 0, key);
}

int32_t kova_set_remove(void *buckets, int64_t cap,
                         int64_t key_size, void *key, int64_t *len) {
    return kova_hashmap_remove(buckets, cap, key_size, 0, key, len);
}

// ============================================================
// std.fs runtime: filesystem operations
// ============================================================

// Local struct definitions (matching kova.h but without including it
// to avoid redefinition conflicts with kova_future etc.)
typedef struct kova_str_slice {
    char *ptr;
    int64_t len;
} kova_str_slice;

// Use __attribute__((packed)) to match LLVM IR struct layout (no padding).
// LLVM's { i8*, i64, i32 } has no padding, but C's natural alignment
// would add 4 bytes of padding after the i32 field.
typedef struct __attribute__((packed)) kova_read_result {
    char *data;
    int64_t len;
    int32_t err;
} kova_read_result;

typedef struct __attribute__((packed)) kova_write_result {
    int64_t written;
    int32_t err;
} kova_write_result;

typedef struct kova_split_result {
    kova_str_slice *parts;
    int64_t count;
} kova_split_result;

#include <sys/stat.h>
#include <unistd.h>

// Helper: copy path to a NUL-terminated buffer (GC-allocated)
static char *make_cstr(const char *path, int64_t path_len) {
    char *buf = (char *)gc_alloc_owned(path_len + 1);
    memcpy(buf, path, path_len);
    buf[path_len] = '\0';
    return buf;
}

// Use output parameters instead of struct-by-value returns to avoid
// ABI mismatches between C and LLVM IR struct layouts.

int32_t kova_fs_read_file(const char *path, int64_t path_len,
                           char **out_data, int64_t *out_len) {
    // Initialize output slots to empty (NULL, 0) so callers get a
    // well-defined empty String on error rather than undefined data.
    *out_data = NULL;
    *out_len = 0;
    char *cpath = make_cstr(path, path_len);
    FILE *f = fopen(cpath, "rb");
    if (!f) return 1;
    fseek(f, 0, SEEK_END);
    long size = ftell(f);
    fseek(f, 0, SEEK_SET);
    if (size < 0) { fclose(f); return 2; }
    char *buf = (char *)gc_alloc_owned(size + 1);
    if (!buf) { fclose(f); return 3; }
    size_t nread = fread(buf, 1, size, f);
    fclose(f);
    buf[nread] = '\0';
    *out_data = buf;
    *out_len = (int64_t)nread;
    return 0;
}

int32_t kova_fs_write_file(const char *path, int64_t path_len,
                           const char *data, int64_t data_len) {
    char *cpath = make_cstr(path, path_len);
    FILE *f = fopen(cpath, "wb");
    if (!f) return 1;
    size_t nwritten = fwrite(data, 1, data_len, f);
    fclose(f);
    return (nwritten == (size_t)data_len) ? 0 : 2;
}

int32_t kova_fs_append_file(const char *path, int64_t path_len,
                            const char *data, int64_t data_len) {
    char *cpath = make_cstr(path, path_len);
    FILE *f = fopen(cpath, "ab");
    if (!f) return 1;
    size_t nwritten = fwrite(data, 1, data_len, f);
    fclose(f);
    return (nwritten == (size_t)data_len) ? 0 : 2;
}

int32_t kova_fs_exists(const char *path, int64_t path_len) {
    char *cpath = make_cstr(path, path_len);
    struct stat st;
    return stat(cpath, &st) == 0 ? 1 : 0;
}

int32_t kova_fs_mkdir(const char *path, int64_t path_len) {
    char *cpath = make_cstr(path, path_len);
    return mkdir(cpath, 0755) == 0 ? 0 : 1;
}

int32_t kova_fs_remove(const char *path, int64_t path_len) {
    char *cpath = make_cstr(path, path_len);
    return remove(cpath) == 0 ? 0 : 1;
}

int32_t kova_fs_rename(const char *old_path, int64_t old_len,
                       const char *new_path, int64_t new_len) {
    char *cold = make_cstr(old_path, old_len);
    char *cnew = make_cstr(new_path, new_len);
    return rename(cold, cnew) == 0 ? 0 : 1;
}

int64_t kova_fs_file_size(const char *path, int64_t path_len) {
    char *cpath = make_cstr(path, path_len);
    struct stat st;
    if (stat(cpath, &st) != 0) return -1;
    return (int64_t)st.st_size;
}

// ============================================================
// std.fs runtime: result-aware file I/O
//
// These functions return errno-mapped error codes (the KOVA_IO_ERR_*
// constants defined in kova.h) so callers can distinguish failure
// modes (file not found vs. permission denied vs. generic I/O error).
// On success, err is set to 0 (KOVA_IO_ERR_NONE).
// ============================================================

// Map libc errno to a stable KOVA_IO_ERR_* code.
static int32_t map_errno_to_io_err(int e) {
    switch (e) {
    case 0:           return KOVA_IO_ERR_NONE;
    case ENOENT:      return KOVA_IO_ERR_NOT_FOUND;
    case EACCES:      return KOVA_IO_ERR_PERMISSION;
    case EISDIR:      return KOVA_IO_ERR_PERMISSION;  // treating "is a directory" as permission
    case ENAMETOOLONG: return KOVA_IO_ERR_BAD_PATH;
    case EINVAL:      return KOVA_IO_ERR_BAD_PATH;
    case ENOTDIR:     return KOVA_IO_ERR_BAD_PATH;
    case ENOMEM:      return KOVA_IO_ERR_NOMEM;
    default:          return KOVA_IO_ERR_IO;
    }
}

void kova_fs_read_to_string(const char *path, int64_t path_len,
                             char **out_data, int64_t *out_len,
                             int32_t *out_err) {
    // Initialize output slots to empty so callers get a well-defined
    // value on error rather than undefined data.
    *out_data = NULL;
    *out_len = 0;
    *out_err = KOVA_IO_ERR_NONE;

    char *cpath = make_cstr(path, path_len);
    errno = 0;
    FILE *f = fopen(cpath, "rb");
    if (!f) {
        *out_err = map_errno_to_io_err(errno);
        return;
    }
    if (fseek(f, 0, SEEK_END) != 0) {
        *out_err = map_errno_to_io_err(errno);
        fclose(f);
        return;
    }
    long size = ftell(f);
    if (size < 0) {
        *out_err = map_errno_to_io_err(errno);
        fclose(f);
        return;
    }
    if (fseek(f, 0, SEEK_SET) != 0) {
        *out_err = map_errno_to_io_err(errno);
        fclose(f);
        return;
    }
    // Allocate size + 1 (a size of 0 still allocates 1 byte for the
    // NUL terminator, so empty files return a valid empty String).
    char *buf = (char *)gc_alloc_owned((size_t)size + 1);
    if (!buf) {
        *out_err = KOVA_IO_ERR_NOMEM;
        fclose(f);
        return;
    }
    size_t nread = fread(buf, 1, (size_t)size, f);
    int fread_err = ferror(f);
    int feof_flag = feof(f);
    fclose(f);
    if (fread_err && !feof_flag) {
        // Genuine I/O error (not EOF).
        *out_err = KOVA_IO_ERR_IO;
        return;
    }
    buf[nread] = '\0';
    *out_data = buf;
    *out_len = (int64_t)nread;
    *out_err = KOVA_IO_ERR_NONE;
}

void kova_fs_write_string(const char *path, int64_t path_len,
                           const char *data, int64_t data_len,
                           int64_t *out_written, int32_t *out_err) {
    *out_written = 0;
    *out_err = KOVA_IO_ERR_NONE;

    char *cpath = make_cstr(path, path_len);
    errno = 0;
    FILE *f = fopen(cpath, "wb");
    if (!f) {
        *out_err = map_errno_to_io_err(errno);
        return;
    }
    size_t nwritten = fwrite(data, 1, (size_t)data_len, f);
    int fwrite_err = ferror(f);
    int close_err = fclose(f);
    if (fwrite_err) {
        *out_err = KOVA_IO_ERR_IO;
        return;
    }
    if (close_err != 0) {
        *out_err = map_errno_to_io_err(errno);
        return;
    }
    *out_written = (int64_t)nwritten;
    *out_err = KOVA_IO_ERR_NONE;
}

void kova_fs_append_string(const char *path, int64_t path_len,
                            const char *data, int64_t data_len,
                            int64_t *out_written, int32_t *out_err) {
    *out_written = 0;
    *out_err = KOVA_IO_ERR_NONE;

    char *cpath = make_cstr(path, path_len);
    errno = 0;
    FILE *f = fopen(cpath, "ab");
    if (!f) {
        *out_err = map_errno_to_io_err(errno);
        return;
    }
    size_t nwritten = fwrite(data, 1, (size_t)data_len, f);
    int fwrite_err = ferror(f);
    int close_err = fclose(f);
    if (fwrite_err) {
        *out_err = KOVA_IO_ERR_IO;
        return;
    }
    if (close_err != 0) {
        *out_err = map_errno_to_io_err(errno);
        return;
    }
    *out_written = (int64_t)nwritten;
    *out_err = KOVA_IO_ERR_NONE;
}

// ============================================================
// std.string runtime: string operations
// ============================================================

int32_t kova_str_starts_with(const char *s, int64_t slen,
                             const char *prefix, int64_t plen) {
    if (plen > slen) return 0;
    return memcmp(s, prefix, plen) == 0 ? 1 : 0;
}

int32_t kova_str_ends_with(const char *s, int64_t slen,
                           const char *suffix, int64_t suflen) {
    if (suflen > slen) return 0;
    return memcmp(s + slen - suflen, suffix, suflen) == 0 ? 1 : 0;
}

int32_t kova_str_contains(const char *s, int64_t slen,
                          const char *sub, int64_t sublen) {
    if (sublen == 0) return 1;
    if (sublen > slen) return 0;
    for (int64_t i = 0; i <= slen - sublen; i++) {
        if (memcmp(s + i, sub, sublen) == 0) return 1;
    }
    return 0;
}

int64_t kova_str_find(const char *s, int64_t slen,
                      const char *sub, int64_t sublen) {
    if (sublen == 0) return 0;
    if (sublen > slen) return -1;
    for (int64_t i = 0; i <= slen - sublen; i++) {
        if (memcmp(s + i, sub, sublen) == 0) return i;
    }
    return -1;
}

int32_t kova_str_eq(const char *a, int64_t alen,
                    const char *b, int64_t blen) {
    if (alen != blen) return 0;
    return memcmp(a, b, alen) == 0 ? 1 : 0;
}

static int is_space(char c) {
    return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f';
}

int64_t kova_str_trim_start(const char *s, int64_t len) {
    int64_t i = 0;
    while (i < len && is_space(s[i])) i++;
    return i; // number of bytes to skip from the start
}

int64_t kova_str_trim_end(const char *s, int64_t len) {
    int64_t i = len;
    while (i > 0 && is_space(s[i - 1])) i--;
    return i; // new length
}

char *kova_str_to_lower(const char *s, int64_t len) {
    char *buf = (char *)gc_alloc_owned(len + 1);
    for (int64_t i = 0; i < len; i++) {
        char c = s[i];
        if (c >= 'A' && c <= 'Z') c += 32;
        buf[i] = c;
    }
    buf[len] = '\0';
    return buf;
}

char *kova_str_to_upper(const char *s, int64_t len) {
    char *buf = (char *)gc_alloc_owned(len + 1);
    for (int64_t i = 0; i < len; i++) {
        char c = s[i];
        if (c >= 'a' && c <= 'z') c -= 32;
        buf[i] = c;
    }
    buf[len] = '\0';
    return buf;
}

kova_split_result kova_str_split(const char *s, int64_t slen,
                                  const char *delim, int64_t dlen) {
    kova_split_result res = {NULL, 0};
    if (dlen == 0) {
        // Split by characters
        res.parts = (kova_str_slice *)gc_alloc_owned(slen * sizeof(kova_str_slice));
        for (int64_t i = 0; i < slen; i++) {
            res.parts[i].ptr = s + i;
            res.parts[i].len = 1;
        }
        res.count = slen;
        return res;
    }
    // Count parts
    int64_t count = 1;
    for (int64_t i = 0; i <= slen - dlen; ) {
        if (memcmp(s + i, delim, dlen) == 0) {
            count++;
            i += dlen;
        } else {
            i++;
        }
    }
    res.parts = (kova_str_slice *)gc_alloc_owned(count * sizeof(kova_str_slice));
    int64_t part_idx = 0;
    int64_t start = 0;
    for (int64_t i = 0; i <= slen - dlen; ) {
        if (memcmp(s + i, delim, dlen) == 0) {
            res.parts[part_idx].ptr = s + start;
            res.parts[part_idx].len = i - start;
            part_idx++;
            i += dlen;
            start = i;
        } else {
            i++;
        }
    }
    // Last part
    res.parts[part_idx].ptr = s + start;
    res.parts[part_idx].len = slen - start;
    part_idx++;
    res.count = part_idx;
    return res;
}

char *kova_str_repeat(const char *s, int64_t slen, int64_t n) {
    if (n <= 0) {
        char *buf = (char *)gc_alloc_owned(1);
        buf[0] = '\0';
        return buf;
    }
    int64_t total = slen * n;
    char *buf = (char *)gc_alloc_owned(total + 1);
    for (int64_t i = 0; i < n; i++) {
        memcpy(buf + i * slen, s, slen);
    }
    buf[total] = '\0';
    return buf;
}

char *kova_str_replace(const char *s, int64_t slen,
                       const char *old_str, int64_t old_len,
                       const char *new_str, int64_t new_len) {
    if (old_len == 0) {
        char *buf = (char *)gc_alloc_owned(slen + 1);
        memcpy(buf, s, slen);
        buf[slen] = '\0';
        return buf;
    }
    // Count occurrences
    int64_t count = 0;
    for (int64_t i = 0; i <= slen - old_len; ) {
        if (memcmp(s + i, old_str, old_len) == 0) {
            count++;
            i += old_len;
        } else {
            i++;
        }
    }
    int64_t result_len = slen + count * (new_len - old_len);
    char *buf = (char *)gc_alloc_owned(result_len + 1);
    int64_t j = 0;
    int64_t i = 0;
    while (i < slen) {
        if (i <= slen - old_len && memcmp(s + i, old_str, old_len) == 0) {
            memcpy(buf + j, new_str, new_len);
            j += new_len;
            i += old_len;
        } else {
            buf[j++] = s[i++];
        }
    }
    buf[result_len] = '\0';
    return buf;
}

// ============================================================
// std.io runtime: stdin / stderr
// ============================================================

kova_str_slice kova_io_read_line(void) {
    kova_str_slice res = {NULL, 0};
    char *buf = NULL;
    size_t cap = 0;
    ssize_t n = getline(&buf, &cap, stdin);
    if (n <= 0) {
        if (buf) free(buf);
        return res;
    }
    // Copy to GC-allocated buffer
    char *gcbuf = (char *)gc_alloc_owned(n + 1);
    memcpy(gcbuf, buf, n);
    gcbuf[n] = '\0';
    free(buf);
    // Strip trailing newline
    if (n > 0 && gcbuf[n - 1] == '\n') n--;
    res.ptr = gcbuf;
    res.len = n;
    return res;
}

// Result-aware line reader. Output parameter layout:
//   *status_out  = 0 -> EOF, *out_data = NULL, *out_len = 0
//   *status_out  = 1 -> Ok(Some(line)), *out_data and *out_len filled
//   *status_out  = 2 -> I/O error, *out_err = KOVA_IO_ERR_* code
void kova_io_read_line_result(char **out_data, int64_t *out_len,
                               int32_t *status_out, int32_t *out_err) {
    *out_data = NULL;
    *out_len = 0;
    *status_out = 0;  // default: EOF
    *out_err = KOVA_IO_ERR_NONE;

    char *buf = NULL;
    size_t cap = 0;
    errno = 0;
    ssize_t n = getline(&buf, &cap, stdin);
    if (n < 0) {
        // getline returns -1 on EOF or error. feof/ferror distinguish.
        if (buf) free(buf);
        if (ferror(stdin)) {
            *status_out = 2;  // Err
            *out_err = map_errno_to_io_err(errno);
        } else {
            *status_out = 0;  // EOF (Ok(None))
        }
        return;
    }
    if (n == 0) {
        // Defensive: getline returned 0 bytes without EOF. Treat as EOF.
        if (buf) free(buf);
        *status_out = 0;
        return;
    }
    // n > 0: a line was read. Copy to GC-allocated buffer.
    char *gcbuf = (char *)gc_alloc_owned((size_t)n + 1);
    if (!gcbuf) {
        if (buf) free(buf);
        *status_out = 2;
        *out_err = KOVA_IO_ERR_NOMEM;
        return;
    }
    memcpy(gcbuf, buf, (size_t)n);
    gcbuf[n] = '\0';
    free(buf);
    // Strip trailing newline (but not for empty input where n==0).
    int64_t final_len = n;
    if (final_len > 0 && gcbuf[final_len - 1] == '\n') {
        final_len--;
        // Also strip '\r' if present (CRLF line endings).
        if (final_len > 0 && gcbuf[final_len - 1] == '\r') {
            final_len--;
        }
    }
    *out_data = gcbuf;
    *out_len = final_len;
    *status_out = 1;  // Ok(Some(line))
}

void kova_eprint_str(const char *ptr, int64_t len) {
    if (ptr && len > 0) fwrite(ptr, 1, len, stderr);
}

void kova_eprintln_str(const char *ptr, int64_t len) {
    if (ptr && len > 0) fwrite(ptr, 1, len, stderr);
    fputc('\n', stderr);
}

// Read the entire stdin stream into a GC-allocated buffer.
// Returns {ptr, len}. len == 0 on EOF or read error.
kova_str_slice kova_io_read_all(void) {
    kova_str_slice res = {NULL, 0};
    // Grow a heap buffer as we read chunks.
    int64_t cap = 4096;
    int64_t len = 0;
    char *buf = (char *)gc_alloc_owned(cap);
    if (!buf) return res;
    while (1) {
        if (len + 4096 > cap) {
            int64_t newcap = cap * 2;
            char *newbuf = (char *)gc_alloc_owned(newcap);
            if (!newbuf) return res;
            memcpy(newbuf, buf, len);
            buf = newbuf;
            cap = newcap;
        }
        size_t nread = fread(buf + len, 1, 4096, stdin);
        len += (int64_t)nread;
        if (nread < 4096) {
            if (feof(stdin)) break;
            if (ferror(stdin)) {
                // Return what we have so far rather than dropping data.
                break;
            }
        }
    }
    // NUL-terminate (does not affect len).
    if (len >= cap) {
        // Grow by one byte to safely NUL-terminate.
        char *newbuf = (char *)gc_alloc_owned(len + 1);
        if (!newbuf) return res;
        memcpy(newbuf, buf, len);
        buf = newbuf;
    }
    buf[len] = '\0';
    res.ptr = buf;
    res.len = len;
    return res;
}

// Read up to `max` bytes from stdin into `buf`.
// Returns the number of bytes read (>= 0), or -1 on error.
// A return value of 0 indicates EOF.
int64_t kova_io_read_bytes(char *buf, int64_t max) {
    if (!buf || max <= 0) return -1;
    size_t nread = fread(buf, 1, (size_t)max, stdin);
    if (nread == 0 && ferror(stdin)) return -1;
    return (int64_t)nread;
}

// Write `len` bytes from `data` to stdout. Returns the number of bytes
// written (may be less than `len` on error).
int64_t kova_io_write_bytes(const char *data, int64_t len) {
    if (!data || len <= 0) return 0;
    size_t nwritten = fwrite(data, 1, (size_t)len, stdout);
    return (int64_t)nwritten;
}

// Check if stdin is at EOF. Returns 1 if EOF has been reached, 0 otherwise.
int32_t kova_io_eof(void) {
    // Peek without consuming: clear EOF if not set, then check.
    // Note: if data is buffered by stdio, this may return 0 even though
    // no more lines are available until the buffer is drained.
    if (feof(stdin)) return 1;
    int c = fgetc(stdin);
    if (c == EOF) return 1;
    ungetc(c, stdin);
    return 0;
}

// ============================================================
// Byte-level operations
// ============================================================

int32_t kova_bytes_cmp(const char *a, int64_t a_len,
                       const char *b, int64_t b_len) {
    int64_t min = a_len < b_len ? a_len : b_len;
    int32_t r = memcmp(a, b, min);
    if (r != 0) return r;
    if (a_len < b_len) return -1;
    if (a_len > b_len) return 1;
    return 0;
}

int32_t kova_bytes_eq(const char *a, int64_t a_len,
                      const char *b, int64_t b_len) {
    if (a_len != b_len) return 0;
    return memcmp(a, b, a_len) == 0 ? 1 : 0;
}

void kova_bytes_copy(char *dst, const char *src, int64_t n) {
    if (n > 0 && dst && src) memcpy(dst, src, n);
}

void kova_bytes_fill(char *dst, int64_t n, int32_t val) {
    if (n > 0 && dst) memset(dst, (int)(val & 0xFF), n);
}

int64_t kova_bytes_find_byte(const char *s, int64_t len, int32_t byte_val) {
    char target = (char)(byte_val & 0xFF);
    for (int64_t i = 0; i < len; i++) {
        if (s[i] == target) return i;
    }
    return -1;
}

int64_t kova_bytes_count_byte(const char *s, int64_t len, int32_t byte_val) {
    char target = (char)(byte_val & 0xFF);
    int64_t count = 0;
    for (int64_t i = 0; i < len; i++) {
        if (s[i] == target) count++;
    }
    return count;
}

// ---- Vec search operations ----

int32_t kova_vec_contains(void *data, int64_t len, int64_t elem_size, void *elem) {
    if (!data || !elem || len <= 0) return 0;
    char *p = (char *)data;
    for (int64_t i = 0; i < len; i++) {
        if (memcmp(p + i * elem_size, elem, elem_size) == 0) return 1;
    }
    return 0;
}

int64_t kova_vec_index_of(void *data, int64_t len, int64_t elem_size, void *elem) {
    if (!data || !elem || len <= 0) return -1;
    char *p = (char *)data;
    for (int64_t i = 0; i < len; i++) {
        if (memcmp(p + i * elem_size, elem, elem_size) == 0) return i;
    }
    return -1;
}

// ============================================================
// UTF-8 operations
// ============================================================

int32_t kova_str_is_ascii(const char *s, int64_t len) {
    if (!s || len <= 0) return 1;
    for (int64_t i = 0; i < len; i++) {
        if (((unsigned char)s[i]) >= 0x80) return 0;
    }
    return 1;
}

// Validate UTF-8 according to RFC 3629. Returns 1 if valid, 0 otherwise.
// Rejects: invalid leading bytes, invalid continuation bytes (0x80..0xBF required),
// truncated sequences, overlong encodings, surrogate code points (U+D800..U+DFFF),
// and code points above U+10FFFF.
int32_t kova_is_valid_utf8(const char *s, int64_t len) {
    if (!s || len <= 0) return 1;
    int64_t i = 0;
    while (i < len) {
        unsigned char b0 = (unsigned char)s[i];
        // ASCII: 0x00..0x7F
        if (b0 <= 0x7F) { i++; continue; }
        // Two-byte: 0xC2..0xDF (0xC0/0xC1 are overlongs of ASCII)
        if (b0 >= 0xC2 && b0 <= 0xDF) {
            if (i + 1 >= len) return 0;
            unsigned char b1 = (unsigned char)s[i+1];
            if ((b1 & 0xC0) != 0x80) return 0;
            i += 2;
            continue;
        }
        // Three-byte: 0xE0..0xEF
        if (b0 >= 0xE0 && b0 <= 0xEF) {
            if (i + 2 >= len) return 0;
            unsigned char b1 = (unsigned char)s[i+1];
            unsigned char b2 = (unsigned char)s[i+2];
            if ((b1 & 0xC0) != 0x80) return 0;
            if ((b2 & 0xC0) != 0x80) return 0;
            uint32_t cp = ((uint32_t)(b0 & 0x0F) << 12)
                        | ((uint32_t)(b1 & 0x3F) << 6)
                        | ((uint32_t)(b2 & 0x3F));
            // Overlong check: minimum 3-byte encoding covers U+0800
            if (cp < 0x0800) return 0;
            // Surrogates: U+D800..U+DFFF
            if (cp >= 0xD800 && cp <= 0xDFFF) return 0;
            i += 3;
            continue;
        }
        // Four-byte: 0xF0..0xF4
        if (b0 >= 0xF0 && b0 <= 0xF4) {
            if (i + 3 >= len) return 0;
            unsigned char b1 = (unsigned char)s[i+1];
            unsigned char b2 = (unsigned char)s[i+2];
            unsigned char b3 = (unsigned char)s[i+3];
            if ((b1 & 0xC0) != 0x80) return 0;
            if ((b2 & 0xC0) != 0x80) return 0;
            if ((b3 & 0xC0) != 0x80) return 0;
            uint32_t cp = ((uint32_t)(b0 & 0x07) << 18)
                        | ((uint32_t)(b1 & 0x3F) << 12)
                        | ((uint32_t)(b2 & 0x3F) << 6)
                        | ((uint32_t)(b3 & 0x3F));
            // Overlong check: minimum 4-byte encoding covers U+10000
            if (cp < 0x10000) return 0;
            // Out-of-range: max is U+10FFFF
            if (cp > 0x10FFFF) return 0;
            // 0xF5..0xFF are invalid leading bytes
            i += 4;
            continue;
        }
        // 0x80..0xC1: invalid leading byte (continuation byte or overlong)
        return 0;
    }
    return 1;
}

// Decode one UTF-8 sequence at byte offset `pos` in [s, s+len).
// Returns the number of bytes consumed (1..4) on success, 0 on invalid input.
// Writes the decoded scalar value (a value in [0, 0x10FFFF], excluding
// surrogates) to *out_codepoint on success.
int64_t kova_utf8_decode_at(const char *s, int64_t len, int64_t pos,
                            uint32_t *out_codepoint) {
    if (!s || pos < 0 || pos >= len) return 0;
    unsigned char b0 = (unsigned char)s[pos];
    // ASCII fast path
    if (b0 <= 0x7F) {
        if (out_codepoint) *out_codepoint = (uint32_t)b0;
        return 1;
    }
    // Two-byte
    if (b0 >= 0xC2 && b0 <= 0xDF) {
        if (pos + 1 >= len) return 0;
        unsigned char b1 = (unsigned char)s[pos+1];
        if ((b1 & 0xC0) != 0x80) return 0;
        if (out_codepoint) {
            *out_codepoint = ((uint32_t)(b0 & 0x1F) << 6)
                           | ((uint32_t)(b1 & 0x3F));
        }
        return 2;
    }
    // Three-byte
    if (b0 >= 0xE0 && b0 <= 0xEF) {
        if (pos + 2 >= len) return 0;
        unsigned char b1 = (unsigned char)s[pos+1];
        unsigned char b2 = (unsigned char)s[pos+2];
        if ((b1 & 0xC0) != 0x80) return 0;
        if ((b2 & 0xC0) != 0x80) return 0;
        uint32_t cp = ((uint32_t)(b0 & 0x0F) << 12)
                    | ((uint32_t)(b1 & 0x3F) << 6)
                    | ((uint32_t)(b2 & 0x3F));
        if (cp < 0x0800) return 0;
        if (cp >= 0xD800 && cp <= 0xDFFF) return 0;
        if (out_codepoint) *out_codepoint = cp;
        return 3;
    }
    // Four-byte
    if (b0 >= 0xF0 && b0 <= 0xF4) {
        if (pos + 3 >= len) return 0;
        unsigned char b1 = (unsigned char)s[pos+1];
        unsigned char b2 = (unsigned char)s[pos+2];
        unsigned char b3 = (unsigned char)s[pos+3];
        if ((b1 & 0xC0) != 0x80) return 0;
        if ((b2 & 0xC0) != 0x80) return 0;
        if ((b3 & 0xC0) != 0x80) return 0;
        uint32_t cp = ((uint32_t)(b0 & 0x07) << 18)
                    | ((uint32_t)(b1 & 0x3F) << 12)
                    | ((uint32_t)(b2 & 0x3F) << 6)
                    | ((uint32_t)(b3 & 0x3F));
        if (cp < 0x10000) return 0;
        if (cp > 0x10FFFF) return 0;
        if (out_codepoint) *out_codepoint = cp;
        return 4;
    }
    return 0;
}

int64_t kova_utf8_char_count(const char *s, int64_t len) {
    if (!s || len <= 0) return 0;
    int64_t i = 0, count = 0;
    while (i < len) {
        int64_t n = kova_utf8_decode_at(s, len, i, NULL);
        if (n == 0) return -1;
        i += n;
        count++;
    }
    return count;
}

kova_str_slice kova_string_from_utf8(const char *s, int64_t len) {
    kova_str_slice empty = { NULL, 0 };
    if (!s || len < 0) return empty;
    if (len == 0) {
        // Empty string: return a valid empty slice pointing to a null-terminated empty buffer.
        char *p = (char *)gc_alloc_owned(1);
        if (p) p[0] = '\0';
        kova_str_slice r = { p, 0 };
        return r;
    }
    if (!kova_is_valid_utf8(s, len)) return empty;
    char *p = (char *)gc_alloc_owned(len + 1);
    if (!p) return empty;
    memcpy(p, s, len);
    p[len] = '\0';
    kova_str_slice r = { p, len };
    return r;
}
