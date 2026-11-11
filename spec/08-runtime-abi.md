# 08 — Runtime, ABI, and Toolchain

This chapter defines how a checked Kova program becomes an executable: the
compiler pipeline, the generated program's entry point, symbol naming, the
calling convention, the C ABI for `extern` functions, the runtime library, the
builtins, and the async execution model. The language semantics are in chapters
03–07; this chapter is about the boundary between the language and the machine.

The key words MUST, MUST NOT, SHOULD, SHOULD NOT, and MAY are used as described
in chapter 00.

## 1. Compilation pipeline

A Kova program is compiled in these stages:

1. **Read and lex** each source file (chapter 01).
2. **Parse** each file into an AST (chapter 02).
3. **Load modules** and resolve the module graph (chapter 06).
4. **Analyze** the program: name resolution, type checking, monomorphization,
   trait/impl checking and compile-time evaluation. There is no ownership or
   borrow pass — a program is never rejected for how it uses a value
   (chapters 03–07).
5. **Emit LLVM IR** for every module and every monomorphized function,
   *including the runtime*: `std/runtime/*.kova` is Kova source appended to the
   program before stage 4, so it is analyzed and emitted with the program and
   needs no stage of its own (§5.1).
6. **Compile the IR** to an object file with `llc` (or `clang` as a fallback).
7. **Link** that one object with the system C linker driver against libc into a
   native executable. There is no second object and no runtime archive: the
   runtime functions are defined inside the program's own module.

The front end stops after stage 4 for `kova check`; stage 5 stops after writing
the `.ll` file for `kova ir`. A front-end error prevents stages 5–7. A warning
does not.

### 1.1 Target

The reference backend emits textual LLVM IR for:

```
target triple = "x86_64-pc-linux-gnu"
target datalayout = "e-m:e-p270:32:32-p271:32:32-p272:64:64-i64:64-i128:128-f80:128-n8:16:32:64-S128"
```

The backend is native-only in this version: it does not target WebAssembly,
Windows, or macOS. A conforming implementation MAY choose a different target as
long as the observable language semantics of this specification are preserved.

### 1.2 Driver commands

| Command | Effect |
| --- | --- |
| `kova check <input>` | parse, load, and type-check; no code generation |
| `kova ir <input> [-o out.ll]` | check and write LLVM IR (default `out.ll`) |
| `kova build <input> [-o output]` | check, compile, link (default `a.out`) |
| `kova run <input> [args...]` | build a temporary executable and run it |

`<input>` is a `.kova` file or a directory (chapter 06 §2.1). Options:

| Option | Meaning |
| --- | --- |
| `-o PATH` | output path |
| `-O LEVEL` | optimization level 0–3 passed to the IR compiler (default 0) |
| `-v` | verbose driver output |
| `--keep-ll` | keep the intermediate `.ll` file |
| `--keep-o` | keep the intermediate `.o` file |

`kova run` forwards arguments after the input file to the program and exits with
the program's exit status. A program that exits non-zero makes `kova run` exit
with the same status.

### 1.3 Environment

| Variable | Effect |
| --- | --- |
| `KOVA_STD` | directory holding the standard library **and** the runtime (chapter 06 §9) |

There is no runtime-specific variable, because there is no runtime file to
locate: `std/runtime/*.kova` is found by the standard-library search defined in
chapter 06 §9 — `$KOVA_STD` first, then the `std/` directories derived from the
running executable, then the build-time root, then the working-directory walk
and the system-wide install. A build that cannot find the runtime reports
`no Kova runtime source found` and lists every directory it searched.

## 2. Program entry point

A Kova program's entry point is the function named `main` in the root module.
The language requires `main` to take no parameters and to return `()` or `i32`
(chapter 05 §2.1).

In the generated object:

- the user's `main` is emitted under the symbol `__kova_main`;
- a wrapper named `main` with the C signature `i32 main(void)` calls
  `__kova_main` and returns its `i32` result;
- if the user's `main` returns `()`, the wrapper returns 0;
- if the user's `main` returns `i32`, that value is the process exit status.

The wrapper is what makes the executable start correctly under the system
loader. A missing `main`, or a `main` whose parameters do not match the wrapper's
call, is not diagnosed by `check`; it fails when the wrapper's call is linked or
lowered (chapter 11).

A `main` returning `i32` is the supported way to set the exit status. The
builtin `exit` is not available in this version; a program that needs a
non-zero status returns it from `main`.

## 3. Symbol naming

### 3.1 Functions and methods

A free function is emitted under a symbol derived from its module and name:

```
kova_<module-base>_<name>
```

where `<module-base>` is the last segment of the module's full path, with every
character outside `[A-Za-z0-9]` replaced by `_`. Examples:

| Item | Symbol |
| --- | --- |
| `fn main` in the root | `__kova_main` |
| `fn add` in module `utils` | `kova_utils_add` |
| `fn shout` in module `a::wrap` | `kova_a__wrap_shout` |
| `fn get` in `impl Point` | `Point_get` (or the monomorphized spelling) |

A generic function or method is monomorphized: each distinct type/const argument
list produces a distinct symbol, with the arguments encoded in the name (for
example `id$i32`). Two instantiations never share a symbol.

An `extern` function keeps its declared name, because it names a symbol in
another object; it is not prefixed.

### 3.2 Closures and thunks

A closure is emitted as a private function plus an environment value. A
closure that is coerced to a `fn` pointer gets a per-coercion-site global and a
thunk; the global holds the environment pointer. Because the slot is per
coercion site, two closures created at the same site and coerced there share
one slot; a program MUST NOT rely on two such coercions being simultaneously
live (chapter 11).

### 3.3 String constants and globals

String literals are emitted as private unnamed constants `@.str.N`. Trap
messages for non-exhaustive matches and runtime bounds checks are interned as
additional private constants. Vtables for `impl Trait for Type` are emitted as
globals and referenced by `dyn Trait` fat pointers.

## 4. Calling convention and data representation

### 4.1 Internal calls

Kova functions use the target's ordinary C calling convention (LLVM's default
`ccc`). Values are passed by value using the LLVM type that corresponds to the
Kova type:

| Kova type | LLVM representation |
| --- | --- |
| `()` | `{}` (zero-sized; `void` as a return type) |
| `bool` | `i1` |
| `i8`/`u8` | `i8` |
| `i16`/`u16` | `i16` |
| `i32`/`u32` | `i32` |
| `i64`/`u64`/`isize`/`usize` | `i64` |
| `f16` | `half` |
| `f32` | `float` |
| `f64` | `double` |
| `char` | `i32` (a Unicode scalar value) |
| `&T`, `*T` | `<T>*` |
| `&str` | `{ i8*, i64 }` (pointer, byte length) |
| `String` | `{ i8*, i64, i64 }` (pointer, length, capacity) |
| `[T; N]` | `[N x <T>]` |
| `&[T]` | `{ i8*, i64 }` (pointer, element count) |
| `(T, U, ...)` | `{ <T>, <U>, ... }` |
| struct | `{ <field>, ... }` in declaration order |
| enum | `{ i32 tag, [M x i64] payload }` |
| `Vec[T]` | `{ i8*, i64, i64 }` (data, length, capacity) |
| `HashMap[K,V]`, `Set[T]` | `{ i8*, i64, i64 }` (buckets, length, capacity) |
| `Option[T]` | `{ i8 is_some, <T> }` |
| `Result[T,E]` | `{ i8 is_ok, <T>, <E> }` |
| `Future[T]` | `{ i8* (i8*, i32*)*, i8* }` (poll function, state) |
| `fn(...) -> T` | `<T> (<params>)*` |
| closure | `{ i8* fn, i8* env }` |
| `dyn Trait` | `{ i8* vtable, i8* data }` |

A zero-sized value has no bits; it is represented by an empty struct and a
function returning it returns `void`. A caller materializes `undef` for an empty
value it must pass or store.

Aggregate values are passed and returned by value in this ABI. The emitter
copies an aggregate at a store or call boundary; it does not implicitly pass a
pointer unless the source type is a reference or the callee's type is an
`extern` declaration that says so.

### 4.2 `extern` functions

An `extern "C" fn` is declared with the C ABI and the name written in the
source. Its parameter and return types are lowered with the table above. An
`extern` function:

- MUST NOT be generic, `async`, or `comptime`;
- has no body (it ends in `;`);
- is not mangled and is not emitted as a definition;
- may be called like an ordinary function.

The ABI string is optional. Only `"C"` is meaningful in this version; any other
string is accepted by the parser but the call still uses the C convention. An
`extern` declaration is the only supported way to call code written in another
language.

#### 4.2.1 The libc substrate

A program can reach the C library without the Kova runtime at all, which is the
substrate the Kova-written runtime is built on. The declarations below are the
primitive set; each is a plain `extern "C" fn` and each keeps the C symbol:

```kova
extern "C" fn write(fd: i32, buf: *u8, n: usize) -> isize;
extern "C" fn read(fd: i32, buf: *u8, n: usize) -> isize;
extern "C" fn malloc(n: usize) -> *u8;
extern "C" fn free(p: *u8);
extern "C" fn mmap(addr: *u8, len: usize, prot: i32, flags: i32, fd: i32, off: i64) -> *u8;
extern "C" fn munmap(addr: *u8, len: usize) -> i32;
extern "C" fn abort();
```

Four rules make the set usable, and each is a property a conforming
implementation MUST have:

1. **The symbol is the declared name.** An `extern` declaration is never
   mangled, so `write` is `@write`. A prefixed or mangled spelling names a
   symbol nothing implements and turns a valid program into an undefined
   reference at link time.
2. **A declaration is emitted once.** An implementation that pre-declares C
   symbols for its own use MUST NOT repeat a declaration the program makes:
   LLVM rejects a second `declare` of one symbol. A program's declaration that
   disagrees with a pre-declared one is dropped and reported, because a symbol
   can have only one type.
3. **Pointers convert to and from integers with `as`.** `p as usize` lowers to
   `ptrtoint` and `i as *T` to `inttoptr`, widening the integer to the target's
   pointer width first. This is not a convenience: `*T == *T` is not a supported
   comparison (chapter 04), so testing an allocation against a null pointer -
   the one check every allocator wrapper needs - is written `p as usize == 0`,
   and the "no hint" address `mmap` takes is written `0 as *u8`.
4. **A libc-only program references no runtime symbol.** If every outside call
   is an `extern` declaration of a libc function, the emitted module contains no
   `kova_*` reference, and the object links against libc alone.

An implementation MUST accept such a program, and the reference driver needs no
flag for it: `kova build <file>` always emits one object that it links with the
system C linker driver, so a program whose outside calls are all libc
declarations simply does not pull the runtime in. `tests/integration/test_extern_libc.kova`
is the conformance check: it allocates with `malloc`, fills and writes through
the returned pointer, reads a byte count back with Kova arithmetic, maps and
unmaps a page with `mmap`/`munmap`, and prints only through `write` on fd 1. The
`.link_no_runtime` marker beside it is historical — it selected the link mode
back when skipping the runtime required opting out of it, and every test now
links that way.

Because a program in this mode has no formatting layer, output is built from
Kova arithmetic and single-byte writes. It MUST NOT mix `write` on a descriptor
with buffered stdio calls such as `putchar`: the C library buffers stdio
differently when stdout is a pipe, and the two outputs then interleave in an
order the program does not control.

### 4.3 Variadic C functions

The runtime's `printf`-family declarations are emitted as C variadic functions
(`...`). Kova source cannot declare a variadic `extern` function in this
version; variadic parameters are parsed but have no variadic semantics
(chapter 03).

## 5. The runtime library

The runtime is Kova source under `std/runtime/`. There is no C runtime file, no C
compiler in the build path, and no runtime archive on the link line: `pkg/rtsrc`
compiles `std/runtime/*.kova` into the same module as the program, so every
native build is one self-contained object. §5.1 describes the mechanism; the list
below is the set of operations that runtime provides.

- the garbage-collected allocator and collector (§6);
- string construction, comparison, conversion, search, trim, case conversion,
  split, repeat, replace, and UTF-8 validation/decoding;
- integer, float, boolean, character, and string printing, including the
  formatting helpers used by f-strings;
- panic and abort entry points;
- `Vec`, `HashMap`, and `Set` storage operations;
- file I/O and stdin/stdout/stderr helpers used by `std::fs` and `std::io`;
- the future executor and `make_future` support.

The runtime is an implementation detail. A conforming implementation MAY provide
the same operations in another form, provided the observable behavior of the
builtins and standard library is preserved.

Runtime entry points that generated code calls directly include:

| Function | Signature (C) | Purpose |
| --- | --- | --- |
| `kova_gc_alloc` | `void *(int64_t)` | allocate managed memory |
| `kova_gc_collect` | `int64_t(void)` | run a collection, return bytes freed |
| `kova_panic` | `void (const char *)` | print a panic and exit 1 |
| `kova_abort_with_msg` | `void (const char *)` | print and abort |
| `kova_str_concat` | `char *(const char *, int64_t, const char *, int64_t)` | concatenate |
| `kova_str_cmp` | `int32_t (...)` | compare strings |
| `kova_str_eq` | `int32_t (...)` | string equality |
| `kova_print_str` / `kova_println_str` | `void (const char *, int64_t)` | print text |
| `kova_print_int` | `void (int64_t)` | print an integer |
| `kova_print_float` | `void (double)` | print a float; a narrower argument is `fpext`'d to `double` by the caller |
| `kova_print_bool` | `void (int)` | print a boolean |
| `kova_print_char` | `void (int32_t)` | print a character |
| `kova_fmt_int` / `kova_fmt_uint` / `kova_fmt_f64` / `kova_fmt_str` | formatting helpers | f-string formatting |
| `kova_vec_new` / `kova_vec_push` / `kova_vec_get` / `kova_vec_pop` | Vec storage | growable array |
| `kova_hashmap_new` / `kova_hashmap_insert` / `kova_hashmap_get` / `kova_hashmap_contains` / `kova_hashmap_remove` | hash table | map storage |
| `kova_hashmap_insert_str` / `_get_str` / `_contains_str` / `_remove_str` | hash table, text keys | map storage keyed by `String`/`&str` |
| `kova_set_new` / `kova_set_insert` / `kova_set_contains` / `kova_set_remove` | hash set | set storage |
| `kova_set_insert_str` / `_contains_str` / `_remove_str` | hash set, text members | set storage for `Set[String]`/`Set[&str]` |

The `_str` spellings take exactly the same arguments as their blob counterparts
and keep the same descriptor and slot layout; they differ only in what the table
hashes and compares. A key is a handle (`{ ptr, len, cap }` for a `String`,
`{ ptr, len }` for a `&str`), so the generic spelling would identify it by the
address of its buffer. `kova_key_hash`/`kova_key_eq` in
`std/runtime/collections.kova` select the identity from the handle's first two
words, and the emitter picks the spelling from the map's declared key type.
| `kova_block_on` | `void *(kova_future)` | drive a future to completion |
| `kova_spawn_future` | `void (kova_future)` | run a future |
| `kova_make_ready_future` | `kova_future (void *)` | wrap a value in a Ready future |
| `kova_set_args` | `void (int32_t, char **)` | record the process arguments (§5.2) |
| `kova_arg_count` | `int64_t(void)` | number of recorded arguments |
| `kova_arg` | `{i8*, i64} (int64_t)` | the `i`-th argument as pointer/length, `""` out of range |

§4 gives the ABI those signatures follow. It is the normative interface between
generated code and the runtime.

### 5.1 Runtime functions written in Kova

A runtime function may be implemented in Kova instead of C. It is written in
`std/runtime/*.kova` as a `pub extern "C" fn` **with a body**:

```kova
pub extern "C" fn kova_bytes_find_byte(s: *u8, len: i64, byte_val: i32) -> i64 {
    let target = (byte_val & 255) as u8
    let i = 0
    while i < len {
        if *(s + i) == target { return i }
        i = i + 1
    }
    return 0 - 1
}
```

`pub` is needed only when the caller is **another** module: the runtime module is
compiled as an ordinary module, so a non-`pub` item is absent from the
program-wide short-name slot and from the export lookup. Code written *inside*
`std/runtime/*.kova` — a helper calling a helper, or a function calling a private
`extern "C"` declaration — sees every item of its own module, `pub` or not
(chapter 06 §10), which is why the runtime's internal helpers are declared plain
`fn`.

Two properties of that spelling make it a drop-in replacement:

- `extern` suppresses name mangling (`fnLLVMName` in `pkg/sema/resolver.go`), so
  the emitted symbol is exactly `kova_bytes_find_byte` - the same name the
  emitter calls and the same name the retired C runtime used to define;
- a body makes it a *definition*, so codegen emits
  `define i64 @kova_bytes_find_byte(i8*, i64, i32)` with the C ABI described in
  §4, not a `declare`.

The compiler compiles these sources into every program it builds (`pkg/rtsrc`,
found through the same std search as `use std::...`; `KOVA_STD` overrides it), so
the emitted module is self-contained: it defines the runtime, it does not expect
an archive. Three rules follow, and each is enforced by a test:

1. A symbol is defined in exactly one place. Moving a function to Kova deletes
   its C body in the same change (`pkg/rtsrc/rtsrc_test.go` fails on any symbol
   defined in both).
2. The emitter must not `declare` a symbol that the runtime defines - llc
   rejects a module that both declares and defines a function, so those entries
   are removed from `emitRuntimeDecls` as symbols move.
3. The signature is the C one: `i32` for a boolean, `i64` for a size, `*u8` for
   a `char *`, and a null pointer is `0 as *u8`.

The port is complete: every symbol in the table above is defined by
`std/runtime/*.kova` and `runtime/` no longer exists. The tranches landed in this
order — the byte-level group (`kova_bytes_cmp`, `_eq`, `_copy`, `_fill`,
`_find_byte`, `_count_byte`), the UTF-8 group (`kova_char_to_utf8`,
`kova_str_is_ascii`, `kova_is_valid_utf8`, `kova_utf8_decode_at`,
`kova_utf8_char_count`), the string predicates and offsets (`kova_str_len`,
`kova_str_cmp`, `kova_str_trim_start`, `kova_str_trim_end`), the whole managed
heap (`kova_gc_alloc`, `_owned`, `_strided`, `_owned_strided`,
`kova_gc_set_children`, `_at`, `kova_gc_stride_of`, `kova_retain`,
`kova_release`, `kova_gc_rc`, `kova_gc_collect`, and the five counter queries) in
`std/runtime/gc.kova`, then printing and formatting, `Vec`/`HashMap`/`Set`
storage, file I/O and stdin, and finally the future executor and the argument
entry points of §5.2.

The heap is the tranche that matters most, because everything that allocates sat
behind it: once the allocator, the counts and the collector are Kova, a C
function that needs managed storage calls `kova_gc_alloc_owned` across the C ABI
and never touches a header. Two spellings the port needed are worth recording:
every top-level item the runtime calls must be `pub` (a private `fn` is not
resolvable even inside its own module), and an `extern "C" fn ...;` declaration
must be `pub` for the same reason.

Each move is checked against the C function it replaces, not against a
re-reading of it: a fixture that drives the builtins behind the symbol is run
once on the commit before the move and once after, and the two outputs are
compared byte for byte. That is what catches a sign flip in an ordering or an
off-by-one in a trim offset, both of which produce plausible-looking output.

Because the runtime is now one Kova module inside the program's own module, rule 2
is what keeps the build honest: a symbol the runtime defines must not also be
`declare`d by the emitter, so a symbol's `declare` in `emitRuntimeDecls` is
deleted in the same change that moves its body. That list now carries only the
libc entry points (`malloc`, `write`, `fopen`, …) that Kova source cannot define.

Two spellings are worth knowing while writing this code. A store through a
pointer is written `*p = v`: a dereference is an assignment target like any other
place, at any depth (`**pp = v`), and the parenthesis around either side is never
required. Loop counters and offsets are annotated `i64` rather than inferred, so
the arithmetic matches the C ABI's `int64_t`.

Parenthesising the target is a readability choice, not a requirement. Where the
address is itself a computed expression, `(*(buf + i)) = v` states the order of
operations a routine like `kova_str_concat` wants - build the address, then
store through it - and that spelling is what much of the ported runtime uses; it
means exactly what `*(buf + i) = v` means, and either is accepted. The one rule to
remember is the line rule, which chapters 03 §4.5 and 05 §12.3-12.4 state in
full: a `*` that begins a line begins a dereference statement when that line
carries an assignment operator, and is a multiplication otherwise, so the product
of the previous statement's value survives when it is genuinely a product.

### 5.2 Command-line arguments

A Kova `main` takes no parameters (chapter 05), and the arguments still have to
reach the program. The compiler therefore emits the platform entry point itself:

```llvm
define i32 @main(i32 %argc, i8** %argv) {
entry:
  call void @kova_set_args(i32 %argc, i8** %argv)
  %r = call i32 @__kova_main()
  ret i32 %r
}
```

`@__kova_main` is the user's `main` under its mangled name, so its signature stays
`i32(void)` whatever the platform entry point looks like. The two functions
behind the builtins live in `std/runtime/args.kova` (§5.1) and obey three rules:

- the raw `argv` pointer is stored, not copied: it lives for the whole process,
  and copying it would allocate before `main` runs;
- `arg(i)` reports `""` for any index outside `[0, arg_count())` instead of
  reading past the end of the array, so an out-of-range index is a value, not
  undefined behaviour;
- `arg(i)` returns an *owned* `String` (it allocates through
  `kova_string_from_utf8`), because the emitter wraps the returned
  `{pointer, length}` in the `String` the type says, and that value is reference
  counted like any other.

Because `arg_count()` and `arg(i)` are builtins resolved by name, a module that
declares its own function under either name keeps it: the built-in is consulted
only when no user function matches (chapter 10 §4). Without that rule a fixture
with `fn arg(n: i32) -> i32` would silently run the built-in and print the
executable's own path instead of its result.

## 6. Memory management at run time

The collector is a Kova function (`kova_gc_collect` in `std/runtime/gc.kova`); it
is described in chapter 07 §7. From the ABI's point of view:

- every managed allocation returns a pointer whose preceding header is private
  to the collector;
- generated code never frees a managed pointer;
- the collector may run at any allocation;
- the collector needs no root scan of the stack or the registers: trial
  deletion compares each object's count with the references recorded inside the
  heap, so an object still named from a live frame keeps a positive trial count
  and is marked live from there (chapter 07 §7). A pointer the compiler cannot
  see as a local, a field, an element or a closure environment is therefore not
  a root — the guarantee chapter 07 §7 states, not a limitation to work around;
- `gc_collect()` is the only explicit collection trigger.

## 7. Builtins

The compiler recognizes the following builtins. They are resolved by name when
no user function shadows them; a module-qualified call resolves to the user
function or standard-library module instead.

| Builtin | Type | Behavior |
| --- | --- | --- |
| `print(args...)` | `()` | write the arguments to stdout, concatenated, no separator |
| `println(args...)` | `()` | like `print`, then a newline |
| `eprint(args...)` | `()` | write to stderr |
| `eprintln(args...)` | `()` | write to stderr, then a newline |
| `len(x)` | `usize` | length of an array (static), slice, string, or `Vec` |
| `panic(message)` | `Never` | print `kova: panic: <message>` and exit 1 |
| `assert(cond[, message])` | `()` | panic if `cond` is false |
| `debug_assert(cond[, message])` | `()` | same as `assert` in v1 |
| `gc_collect()` | `i64` | run a collection, return bytes freed |
| `arg_count()` | `usize` | number of command-line arguments, the program's own name included |
| `arg(i)` | `String` | the `i`-th command-line argument; `""` out of range |
| `block_on(future)` | `T` | drive `Future[T]` to completion and return its value |
| `spawn(future)` | `()` | run `Future[T]`; v1 runs it synchronously to completion |
| `make_future(value)` | `Future[T]` | wrap an already-computed value in a Ready future |

`print`/`println`/`eprint`/`eprintln` accept any number of arguments of printable
types and concatenate their printed forms without a separator. A program that
wants a separator writes it in the format string or as an argument.

`len` is a builtin rather than a method; `len(x)` is the only spelling. A `Vec`
has a `.len()` method in addition (chapter 10).

`assert` and `debug_assert` require a `bool` condition; a non-`bool` is
`E-CALL-073`/`E-CALL-081`. The message, when supplied, is a string.

`String::new()` is special-cased by the checker to produce an empty `String`
value; `Vec::new[T]()`, `HashMap::new[K,V]()`, and `Set::new[T]()` are
special-cased to produce empty containers.

## 8. Async execution model

### 8.1 Futures

A `Future[T]` is the pair `{ poll_fn, state }`:

- `poll_fn` has the C signature `void *poll(void *state, int32_t *status)`;
- `status` is 0 for `Pending` and 1 for `Ready`;
- the return value is a pointer to the result on `Ready`, or null for a unit
  result or on `Pending`.

### 8.2 Async functions

An `async fn` whose body contains a real `await` is lowered to three artifacts:

1. a named state struct holding the state discriminator, the parameters, every
   local, a sub-future slot, and the result;
2. an init function that allocates the state and returns a `Future[T]` whose
   poll function is the third artifact;
3. a poll function that runs the body until completion or a suspension point,
   returning the result pointer and setting `status`.

An `async fn` whose body contains no real `await` is **sync-downgraded**: it is
emitted as an ordinary function returning `T`, not `Future[T]`. This is
observable: a call to such a function yields `T`, and `await` on that call is
`E-ASYNC-TYPE` because the operand is not a future.

### 8.3 `await`

`await` is allowed only in an async function, an async closure, or another
context that can suspend (`E-ASYNC-CTX`). Its operand MUST be a `Future[T]`
(`E-ASYNC-TYPE`). In this version, `await` on a `Future` that is not a
sync-downgraded call polls the sub-future and suspends while it reports
`Pending`. Because the v1 executor runs futures synchronously and every
generated future answers `Ready` on its first poll, a program does not observe
a real suspension; the `Pending` path exists in the ABI and the lowering, not in
the scheduler.

`await` is written postfix (`f().await`) or prefix (`await f()`); both lower to
the same node.

### 8.4 `block_on`, `spawn`, `make_future`

- `block_on(fut)` polls `fut` until `Ready` and returns its value. It is the
  ordinary way to run an async function from a synchronous `main`.
- `spawn(fut)` schedules `fut`; in v1 it calls `block_on(fut)` immediately, so
  the future runs to completion before `spawn` returns.
- `make_future(value)` allocates a slot for `value` in managed memory and
  returns a future whose poll function is `kova_ready_poll`; polling it always
  returns `Ready` with the stored value.

The executor is single-threaded. There is no preemption, no parallel execution,
and no real I/O readiness integration in this version.

## 9. Traps and process termination

A runtime check that fails calls `kova_panic`, which prints

```
kova: panic: <message>
```

to standard error and exits with status 1. The message includes the source
location for compiler-generated checks:

- string index out of range;
- slice out of range;
- string slice cuts through a UTF-8 code point;
- a non-exhaustive `match` with no matching arm;
- a failed `assert`.

An explicit `panic(message)` prints the message. A panic does not unwind, does
not run `finally`, and does not run `with` cleanup (chapter 07 §8.3).

A double panic (a panic raised while a panic is being handled) prints
`kova: double panic detected; aborting` and calls `abort()`.

## 10. Toolchain requirements

A conforming build requires:

- an LLVM IR compiler: `llc-19`, `llc`, `clang-19`, or `clang` (tried in that
  order);
- a linker driver: `gcc`, `cc`, `clang`, or `clang-19` (tried in that order).

There is no C-compilation step, because there is no C runtime: the only C
compiler in the picture is the linker driver that resolves libc.

The compiler driver reports a missing tool with a diagnostic listing the tools
it tried. It does not fall back to an interpreter or a bytecode VM.

## 11. Deviations and known limits

1. **Native x86-64 Linux is the only target** of the reference backend.
2. **The C ABI is the only foreign ABI.** Other ABI strings are parsed but do
   not change the convention.
3. **Variadic `extern` declarations are not supported** from Kova source.
4. **`spawn` is synchronous** in v1; it does not run concurrently.
5. **Futures never suspend observably** in v1; `Pending` exists in the ABI but
   the executor runs a future to completion.
6. **`exit` is not a builtin**; use the return value of `main`.
7. **Closure-to-`fn` coercions at one site share a global environment slot**, so
   two simultaneously live coercions at the same site are not supported.
8. **Symbol names are derived from the last module-path segment**, so two
   modules with the same base name can collide. The module system normally
   prevents this by giving each file a unique nova-relative path; a flat walk of
   nested directories with equal leaf names can still collide.
9. **The generated IR is not portable** across targets without recompilation.

## 12. Implementation evidence

- Driver and pipeline: `cmd/kova/main.go` (`compileToIR`, `buildExe`,
  `cmdCheck`, `cmdIR`, `cmdRun`, `llcToObj`, `linkExe`).
- IR emission and type mapping: `pkg/codegen/llvm/emitter.go` (`Emit`,
  `llvmType`, `emitMainWrapper`, `emitRuntimeDecls`).
- Function and extern emission: `pkg/codegen/llvm/emitter_functions.go`
  (`emitFunction`, `emitSyncFunction`, `emitAsyncFunction`, `emitExternDecl`).
- Builtins: `pkg/codegen/llvm/emitter_builtins.go` (`lowerBuiltin`).
- Async lowering: `pkg/codegen/llvm/emitter_async.go`.
- Runtime interface: `std/runtime/*.kova` — located by
  `pkg/modloader` (`RuntimeSources`) and appended to the compilation by
  `pkg/rtsrc` (`Files`), so the runtime is analyzed and emitted like program
  source.
- Symbol mangling: `pkg/sema/resolver.go` (`mangleLLVM`, `sanitize`),
  `pkg/sema/checker_generics.go`.
- Builtin checking: `pkg/sema/checker_calls.go` (`print`, `println`, `panic`,
  `assert`, `len`, `block_on`, `spawn`, `make_future`, `gc_collect`).
- Executable evidence: `tests/integration/test_async*.kova`,
  `test_closure_*`, `test_extern*`, and the CLI tests under `pkg/harness/`.
