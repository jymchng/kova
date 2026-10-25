// Kova runtime header.
#ifndef KOVA_H
#define KOVA_H

#include <stdint.h>
#include <stddef.h>

#ifdef __cplusplus
extern "C" {
#endif

// Memory
void *kova_gc_alloc(int64_t size);
int64_t kova_gc_collect(void);

// Diagnostics
void kova_panic(const char *msg);
void kova_abort_with_msg(const char *msg);

// Strings
int64_t kova_str_len(const char *ptr, int64_t len);
int32_t kova_str_cmp(const char *a, int64_t la, const char *b, int64_t lb);
char *kova_str_concat(const char *a, int64_t la, const char *b, int64_t lb);
void kova_int_to_str(int64_t value, char *buf);
int64_t kova_str_to_int(const char *ptr, int64_t len);

// F-string interpolation formatting (PRD p2-03).
//
// The format spec is parsed and validated by the compiler
// (pkg/sema/format_spec.go); these helpers receive its decoded fields, so the
// grammar has one implementation. See runtime/kova.c for the encoding.
char *kova_fmt_int(int64_t v, int64_t base, int64_t upper, int64_t width,
                   int64_t align, int64_t fill, int64_t zero,
                   int64_t *out_len);
char *kova_fmt_uint(uint64_t v, int64_t base, int64_t upper, int64_t width,
                    int64_t align, int64_t fill, int64_t zero,
                    int64_t *out_len);
char *kova_fmt_f64(double v, int64_t prec, int64_t ftype, int64_t width,
                   int64_t align, int64_t fill, int64_t zero,
                   int64_t *out_len);
char *kova_fmt_str(const char *s, int64_t slen, int64_t width, int64_t align,
                   int64_t fill, int64_t *out_len);

// kova_char_to_utf8 encodes a char as UTF-8 and returns the byte count. It is
// shared by `println(c)` and by f-string interpolation of a char, so the two
// spellings cannot disagree about what text a char has (PRD p2-03 section 18).
int64_t kova_char_to_utf8(int32_t c, char *buf);

// Print helpers (called from generated LLVM IR)
void kova_print_str(const char *ptr, int64_t len);
void kova_println_str(const char *ptr, int64_t len);
void kova_print_int(int64_t v);
void kova_print_float(double v);
void kova_print_bool(int v);
void kova_print_char(int32_t c);

// Async (v1: synchronous stubs)
typedef void (*kova_task_fn)(void *);
void kova_spawn(kova_task_fn fn, void *arg);
void kova_yield(void);

// ---- Future runtime ----
// Kova futures: { i8* poll_fn, i8* state }
// poll_fn signature: i8* poll(i8* state, i32* status_out)
//   *status_out: 0 = Pending, 1 = Ready
//   returns: pointer to result on Ready, NULL on Pending or for unit results.
typedef struct kova_future {
    void *poll_fn;
    void *state;
} kova_future;

void *kova_block_on(kova_future fut);
void kova_spawn_future(kova_future fut);

// make_future support: wraps an already-computed value into a Ready future.
void *kova_ready_poll(void *state, int32_t *status_out);
kova_future kova_make_ready_future(void *result);

#ifdef __cplusplus
}
#endif

// ---- Vec<T> runtime ----
void *kova_vec_new(void);
void *kova_vec_push(void *data, int64_t *len, int64_t *cap, int64_t elem_size, void *elem);
void *kova_vec_get(void *data, int64_t len, int64_t elem_size, int64_t idx);
int32_t kova_vec_pop(void *data, int64_t *len, int64_t elem_size, void *out);
int64_t kova_vec_len(int64_t len);
int32_t kova_vec_is_empty(int64_t len);

// ---- HashMap<K,V> runtime ----
void *kova_hashmap_new(void);
void *kova_hashmap_insert(void *buckets, int64_t *len, int64_t *cap, int64_t key_size, int64_t val_size, void *key, void *val);
void *kova_hashmap_get(void *buckets, int64_t cap, int64_t key_size, int64_t val_size, void *key);
int32_t kova_hashmap_contains(void *buckets, int64_t cap, int64_t key_size, int64_t val_size, void *key);
int32_t kova_hashmap_remove(void *buckets, int64_t cap, int64_t key_size, int64_t val_size, void *key, int64_t *len);
int64_t kova_hashmap_len(int64_t len);
int32_t kova_hashmap_is_empty(int64_t len);

// ---- Set<T> runtime ----
void *kova_set_new(void);
void *kova_set_insert(void *buckets, int64_t *len, int64_t *cap, int64_t key_size, void *key);
int32_t kova_set_contains(void *buckets, int64_t cap, int64_t key_size, void *key);
int32_t kova_set_remove(void *buckets, int64_t cap, int64_t key_size, void *key, int64_t *len);

// ---- std.fs runtime: file I/O ----
// Uses output parameters instead of struct-by-value returns to avoid
// ABI mismatches between C and LLVM IR.

// Read entire file. Returns 0 on success (fills out_data/out_len).
int32_t kova_fs_read_file(const char *path, int64_t path_len,
                           char **out_data, int64_t *out_len);

// Write data to a file. Returns 0 on success.
int32_t kova_fs_write_file(const char *path, int64_t path_len,
                           const char *data, int64_t data_len);

// Append data to a file. Returns 0 on success.
int32_t kova_fs_append_file(const char *path, int64_t path_len,
                            const char *data, int64_t data_len);

// ---- Result-aware file I/O ----
//
// These functions return a struct { i8* data, i64 len, i32 err } via
// output parameters (to avoid struct-by-value ABI mismatch). On success,
// err==0 and the data/len slots are filled. On failure, err is set to
// a non-zero errno-derived code (positive: libc errno value mapped to
// the kova_io_err_* constants below; -1 means "unknown I/O error").
//
// Distinct from the legacy kova_fs_* helpers which return only 0/non-zero.

// Standard errno-mapped error codes returned by kova_fs_read_to_string
// and kova_fs_write_string. These are stable across platforms (mapped
// from libc errno inside the runtime) and used by the std::fs library
// to populate the Err side of Result<T, i32>.
#define KOVA_IO_ERR_NONE        0
#define KOVA_IO_ERR_NOT_FOUND   1   // ENOENT  - file not found
#define KOVA_IO_ERR_PERMISSION  2   // EACCES  - permission denied
#define KOVA_IO_ERR_BAD_PATH    3   // ENAMETOOLONG / EINVAL / ENOTDIR
#define KOVA_IO_ERR_IO          4   // generic I/O error (EIO, etc.)
#define KOVA_IO_ERR_NOMEM       5   // ENOMEM  - out of memory
#define KOVA_IO_ERR_UNKNOWN   255   // unmapped errno

// Read a file's entire contents as text. Returns:
//   *out_data, *out_len, *out_err — err==0 on success.
void kova_fs_read_to_string(const char *path, int64_t path_len,
                             char **out_data, int64_t *out_len,
                             int32_t *out_err);

// Write `data` to `path` (overwriting if it exists). Returns:
//   *out_err — 0 on success, non-zero on error.
// `*out_written` receives the number of bytes written (always 0 on error).
void kova_fs_write_string(const char *path, int64_t path_len,
                           const char *data, int64_t data_len,
                           int64_t *out_written, int32_t *out_err);

// Append `data` to `path` (creating it if missing). Returns err==0 on success.
void kova_fs_append_string(const char *path, int64_t path_len,
                            const char *data, int64_t data_len,
                            int64_t *out_written, int32_t *out_err);

// Check if file exists. Returns 1 if exists, 0 otherwise.
int32_t kova_fs_exists(const char *path, int64_t path_len);

// Create directory. Returns 0 on success.
int32_t kova_fs_mkdir(const char *path, int64_t path_len);

// Remove file. Returns 0 on success.
int32_t kova_fs_remove(const char *path, int64_t path_len);

// Rename/move file. Returns 0 on success.
int32_t kova_fs_rename(const char *old_path, int64_t old_len,
                       const char *new_path, int64_t new_len);

// Get file size. Returns -1 on error.
int64_t kova_fs_file_size(const char *path, int64_t path_len);

// ---- std.string runtime: string operations ----

// Returns 1 if s starts with prefix
int32_t kova_str_starts_with(const char *s, int64_t slen,
                             const char *prefix, int64_t plen);

// Returns 1 if s ends with suffix
int32_t kova_str_ends_with(const char *s, int64_t slen,
                           const char *suffix, int64_t slen2);

// Returns 1 if s contains substring
int32_t kova_str_contains(const char *s, int64_t slen,
                          const char *sub, int64_t sublen);

// Find first occurrence of sub in s. Returns byte offset or -1 if not found.
int64_t kova_str_find(const char *s, int64_t slen,
                      const char *sub, int64_t sublen);

// Returns 1 if strings are equal
int32_t kova_str_eq(const char *a, int64_t alen,
                    const char *b, int64_t blen);

// Trim leading whitespace. Returns new length (ptr unchanged).
int64_t kova_str_trim_start(const char *s, int64_t len);

// Trim trailing whitespace. Returns new length (ptr unchanged, but start offset is 0).
int64_t kova_str_trim_end(const char *s, int64_t len);

// Convert to lowercase (in-place, GC-allocated copy)
char *kova_str_to_lower(const char *s, int64_t len);

// Convert to uppercase (in-place, GC-allocated copy)
char *kova_str_to_upper(const char *s, int64_t len);

// Split string by delimiter. Returns GC-allocated array of {ptr, len} pairs.
// Returns {i8* parts, i64 count} where parts points to an array of kova_str_slice.
typedef struct kova_split_result {
    kova_str_slice *parts;
    int64_t count;
} kova_split_result;

kova_split_result kova_str_split(const char *s, int64_t slen,
                                  const char *delim, int64_t dlen);

// Repeat string n times. Returns GC-allocated buffer.
char *kova_str_repeat(const char *s, int64_t slen, int64_t n);

// Replace all occurrences of old with new. Returns GC-allocated buffer.
char *kova_str_replace(const char *s, int64_t slen,
                       const char *old_str, int64_t old_len,
                       const char *new_str, int64_t new_len);

// ---- std.io runtime: stdin ----

// Read a line from stdin. Returns {ptr, len} where ptr is GC-allocated.
// len == 0 on EOF. A trailing newline (if any) is stripped from the
// returned bytes, so an empty line ("\n") returns len==0 just like EOF.
// To distinguish, use kova_io_eof() before calling kova_io_read_line().
kova_str_slice kova_io_read_line(void);

// Result-aware line reader. Returns one of three states:
//   *status_out = 0   -> Ok(None)        : EOF reached (no more data).
//   *status_out = 1   -> Ok(Some(line)) : a line was read.
//   *status_out = 2   -> Err(io_error)  : I/O error.
//
// On Ok(Some), *out_data and *out_len are filled with the line bytes
// (trailing newline stripped; ptr is GC-allocated).
// On Ok(None) / Err, *out_data = NULL and *out_len = 0.
// On Err, *out_err is filled with a KOVA_IO_ERR_* code.
void kova_io_read_line_result(char **out_data, int64_t *out_len,
                               int32_t *status_out, int32_t *out_err);

// Read the entire stdin stream into a GC-allocated buffer.
// Returns {ptr, len}. len == 0 on EOF or read error.
kova_str_slice kova_io_read_all(void);

// Read up to `max` bytes from stdin into `buf`.
// Returns the number of bytes read (>= 0), or -1 on error.
// A return value of 0 indicates EOF.
int64_t kova_io_read_bytes(char *buf, int64_t max);

// Write `len` bytes from `data` to stdout. Returns the number of bytes
// written (may be less than `len` on error).
int64_t kova_io_write_bytes(const char *data, int64_t len);

// Check if stdin is at EOF. Returns 1 if EOF has been reached, 0 otherwise.
// Note: this queries the underlying stream state. If data has been buffered
// by a previous read_line call, this may return 0 even though no more lines
// remain until the buffer is consumed.
int32_t kova_io_eof(void);

// Write to stderr
void kova_eprint_str(const char *ptr, int64_t len);
void kova_eprintln_str(const char *ptr, int64_t len);

// ---- Byte-level operations ----

// Compare two byte sequences. Returns 0 if equal, <0 if a < b, >0 if a > b.
int32_t kova_bytes_cmp(const char *a, int64_t a_len,
                       const char *b, int64_t b_len);

// Check if two byte sequences are equal. Returns 1 if equal, 0 otherwise.
int32_t kova_bytes_eq(const char *a, int64_t a_len,
                      const char *b, int64_t b_len);

// Copy n bytes from src to dst. Does not handle overlapping regions.
void kova_bytes_copy(char *dst, const char *src, int64_t n);

// Fill n bytes of dst with the given byte value.
void kova_bytes_fill(char *dst, int64_t n, int32_t val);

// Find first occurrence of byte in sequence. Returns index or -1 if not found.
int64_t kova_bytes_find_byte(const char *s, int64_t len, int32_t byte_val);

// Count occurrences of byte in sequence.
int64_t kova_bytes_count_byte(const char *s, int64_t len, int32_t byte_val);

// ---- Vec search operations ----
// Check if vec contains a value. Returns 1 if found, 0 otherwise.
int32_t kova_vec_contains(void *data, int64_t len, int64_t elem_size, void *elem);
// Find index of first matching element. Returns index or -1 if not found.
int64_t kova_vec_index_of(void *data, int64_t len, int64_t elem_size, void *elem);

// ---- UTF-8 operations ----

// Check if every byte in [s, s+len) is in the ASCII range 0x00..0x7F.
// Returns 1 if all bytes are ASCII (empty string returns 1), 0 otherwise.
int32_t kova_str_is_ascii(const char *s, int64_t len);

// Validate UTF-8 encoding of the byte sequence [s, s+len).
// Returns 1 if the entire sequence is valid UTF-8, 0 otherwise.
// Rejects: invalid leading bytes, invalid continuation bytes,
// truncated sequences, overlong encodings, surrogate code points,
// and code points above U+10FFFF.
int32_t kova_is_valid_utf8(const char *s, int64_t len);

// Decode the UTF-8 sequence starting at byte offset `pos` in [s, s+len).
// On success, writes the decoded Unicode scalar value to *out_codepoint
// and returns the number of bytes consumed (1..4).
// On invalid input, returns 0 and leaves *out_codepoint unchanged.
// Never reads beyond s+len.
int64_t kova_utf8_decode_at(const char *s, int64_t len, int64_t pos,
                            uint32_t *out_codepoint);

// Count the number of valid Unicode scalar values in [s, s+len).
// Returns -1 if the input is not valid UTF-8.
int64_t kova_utf8_char_count(const char *s, int64_t len);

// Construct an owned String from a byte sequence. If the bytes are not
// valid UTF-8, returns a String with ptr=NULL and len=0 (the caller
// should call kova_is_valid_utf8 first to check validity and handle
// the error). On success, allocates a fresh buffer and copies the bytes.
kova_str_slice kova_string_from_utf8(const char *s, int64_t len);

#endif // KOVA_H
