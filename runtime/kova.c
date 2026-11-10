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

// ---- Memory: the managed heap lives in std/runtime/gc.kova ----
//
// Allocation, reference counting and the cycle collector are Kova functions in
// std/runtime/gc.kova now, compiled into every program. What is left in C calls
// them across the C ABI, so the symbol names below are the contract: a C
// function that needs managed storage calls one of them and never touches a
// header itself.
void *kova_gc_alloc(int64_t size);
void *kova_gc_alloc_owned(int64_t size);
void *kova_gc_alloc_strided(int64_t size, int64_t stride);
void *kova_gc_alloc_owned_strided(int64_t size, int64_t stride);
int64_t kova_gc_stride_of(const void *p);
void kova_gc_set_children(void *p, int64_t stride);
void kova_gc_set_children_at(void *p, int64_t stride, int64_t off);
void *kova_retain(void *p);
void kova_release(void *p);
int64_t kova_gc_collect(void);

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


// ---- String helpers ----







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







// ---- Print helpers ----








// kova_char_to_utf8 encodes c as UTF-8 into buf and returns the number of bytes
// written, or 0 for a value that is not a Unicode scalar (negative, or past
// 0x10FFFF). At most four bytes are written, so buf must have room for four.
//
// This is the one place where a Kova char becomes bytes. `println(c)` and an
// f-string's `{c}` both go through it, so the two spellings of "print this char"
// cannot disagree -- and they did: interpolation rendered the code point, so
// `println(f"{c}")` printed `101` for 'e' while `println(c)` printed `e`, and a
// newline interpolated into a log line became the text `10`.
// kova_char_to_utf8 is implemented in std/runtime/runtime.kova and compiled
// into every program. kova_print_char below still calls it by name: the symbol
// is unchanged, so a C caller and an emitted call reach the same definition.
//
// Those definitions are Kova source now, so this translation unit needs the
// prototypes the removed C definitions used to provide.
int64_t kova_char_to_utf8(int32_t c, char *buf);
int32_t kova_is_valid_utf8(const char *s, int64_t len);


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


// ---- Vec<T>, HashMap<K,V>, Set<T> ----
//
// Moved to std/runtime/collections.kova: the containers are now written in
// Kova, so the C bodies are gone - a symbol defined twice is a module llc
// rejects.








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
    char *buf = (char *)kova_gc_alloc_owned(path_len + 1);
    memcpy(buf, path, path_len);
    buf[path_len] = '\0';
    return buf;
}

// Use output parameters instead of struct-by-value returns to avoid
// ABI mismatches between C and LLVM IR struct layouts.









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




// ============================================================
// std.string runtime: string operations
// ============================================================













// ============================================================
// std.io runtime: stdin / stderr
// ============================================================


// Result-aware line reader. Output parameter layout:
//   *status_out  = 0 -> EOF, *out_data = NULL, *out_len = 0
//   *status_out  = 1 -> Ok(Some(line)), *out_data and *out_len filled
//   *status_out  = 2 -> I/O error, *out_err = KOVA_IO_ERR_* code



// Read the entire stdin stream into a GC-allocated buffer.
// Returns {ptr, len}. len == 0 on EOF or read error.

// Read up to `max` bytes from stdin into `buf`.
// Returns the number of bytes read (>= 0), or -1 on error.
// A return value of 0 indicates EOF.


// Check if stdin is at EOF. Returns 1 if EOF has been reached, 0 otherwise.

// ============================================================
// Byte-level operations
// ============================================================

// The byte-level operations (kova_bytes_cmp, kova_bytes_eq, kova_bytes_copy,
// kova_bytes_fill, kova_bytes_find_byte, kova_bytes_count_byte) now live in
// std/runtime/runtime.kova and are compiled into every program, so they are no
// longer defined here. A symbol must be defined in exactly one of the two
// places: llc rejects a module that both declares and defines it.

// ---- Vec search operations ----



// ============================================================
// UTF-8 operations
// ============================================================

// The UTF-8 group (kova_str_is_ascii, kova_is_valid_utf8, kova_utf8_decode_at,
// kova_utf8_char_count) is implemented in std/runtime/runtime.kova and compiled
// into every program, so it is not defined here.

