# 10 — Standard Library

This chapter specifies the Kova standard library (`std::*`) and the built-in
types and functions that are available without an import. The module system
that loads `std::*` is in chapter 06 §9; the runtime services behind these
APIs are in chapter 08.

The key words MUST, MUST NOT, SHOULD, SHOULD NOT, and MAY are used as described
in chapter 00.

## 1. Scope and import

The standard library is a set of Kova modules under the compiler's `std`
directory. A module is loaded by a `use` declaration:

```kova
use std::fs;
use std::string;
use std::collections::HashMap as Map;
use std::net::tcp;
use std::crypto::hash::sha256;
```

The longest prefix of the path that names an existing standard-library module
is loaded; the remaining segments name an item in it. `use std::fs;` binds the
module name `fs`; `use std::fs::read_to_string;` binds the function directly.
A nested module such as `std::crypto::hash::sha256` is loaded from
`std/crypto/hash/sha256.kova`.

The built-in types (`String`, `Vec`, `HashMap`, `Set`, `Option`, `Result`,
`Future`) and their methods are **compiler built-ins**. They are available
without any import. `std::result` exists as documentation for the `Result`
methods but declares no items (§3.6); importing it is never required.

The modules currently shipped are:

| Module | Contents |
| --- | --- |
| `std::collections` | `reverse_i32`, `sum`, `max`, `min` |
| `std::context` | the `ContextManager` trait |
| `std::convert` | the `From` trait used by `?` for user-defined error conversion |
| `std::crypto::hash::sha256` | placeholder `block_size`, `output_size` |
| `std::fs` | file read/write/append, existence, size, removal, directory creation, rename |
| `std::io` | standard-stream printing, line reading, whole-input reading, EOF probe |
| `std::net::tcp` | placeholder `default_port`, `describe` |
| `std::primitives` | `enum Primitive`, one payload variant per primitive type, plus `primitive_name`, `primitive_size`, `primitive_is_numeric` |
| `std::result` | documentation only; no declarations |
| `std::string` | ASCII/UTF-8 validation and conversion |

The `sha256` and `tcp` modules are minimal fixtures used to exercise
multi-segment imports; they do not implement SHA-256 or TCP. Conforming
programs MUST NOT rely on them for cryptography or networking (chapter 11).

## 2. `std::collections`

`std::collections` provides four functions over `Vec[i32]`:

| Function | Signature | Behavior |
| --- | --- | --- |
| `reverse_i32` | `fn reverse_i32(v: Vec[i32]) -> Vec[i32]` | returns a new vector with the elements in reverse order |
| `sum` | `fn sum(v: Vec[i32]) -> i32` | returns the sum of all elements; `0` for an empty vector |
| `max` | `fn max(v: Vec<i32>) -> i32` | returns the maximum element; `0` for an empty vector |
| `min` | `fn min(v: Vec<i32>) -> i32` | returns the minimum element; `0` for an empty vector |

The functions take the vector by value in their signature. The reference
implementation does not move a call argument (chapter 07 §3.1), so the caller's
binding remains usable after the call. The returned vector from `reverse_i32`
is a fresh vector; it does not alias the input.

<!-- kova:program -->
<!-- kova:output
6
3
1
2
-->
```kova
use std::collections;

fn main() {
    let v = Vec::new[i32]()
    v.push(3)
    v.push(1)
    v.push(2)
    println(collections::sum(v))          // 6
    println(collections::max(v))          // 3
    println(collections::min(v))          // 1
    println(collections::reverse_i32(v)[..][0])  // 2
}
```

The empty-vector results of `max` and `min` are `0`, not `Option`; a program
that needs to distinguish an empty vector MUST check `v.is_empty()` first.

## 2a. `std::primitives`

`std::primitives` is a tagged union whose variants are the primitive types: it
carries a value of unknown primitive type without falling back to byte-level
encoding and without a trait object per primitive. That is what a dynamic value
stack, a serialization reader, or a debug dump needs, and it is the reason the
enum exists rather than a convention.

<!-- kova:program -->
<!-- kova:output
i32
f64
str
200
-->
```kova
use std::primitives::{self, Primitive};

fn describe(p: Primitive) -> &str {
    return primitives::primitive_name(p);
}

fn main() {
    let values = [Primitive::I32(-7), Primitive::F64(2.5), Primitive::Str("hi")];
    for v in values {
        println(describe(v));                    // i32, f64, str
    }
    let p = Primitive::U8(200);
    match p {
        Primitive::U8(n) => println(n),           // 200 - the payload, exact type
        _ => println("other"),
    }
}
```

`pub enum Primitive` has one variant per row of the type table in chapter 03 §2:

| Variant | Payload | Size | Notes |
| --- | --- | ---: | --- |
| `Primitive::Unit` | `()` | 0 | the single unit value |
| `Primitive::Bool` | `bool` | 1 | |
| `Primitive::I8` | `i8` | 1 | two's complement |
| `Primitive::I16` | `i16` | 2 | |
| `Primitive::I32` | `i32` | 4 | |
| `Primitive::I64` | `i64` | 8 | |
| `Primitive::ISize` | `isize` | 8 | pointer width |
| `Primitive::U8` | `u8` | 1 | modulo 2^8 |
| `Primitive::U16` | `u16` | 2 | |
| `Primitive::U32` | `u32` | 4 | |
| `Primitive::U64` | `u64` | 8 | |
| `Primitive::USize` | `usize` | 8 | pointer width |
| `Primitive::F16` | `f16` | 2 | IEEE-754 binary16 |
| `Primitive::F32` | `f32` | 4 | IEEE-754 binary32 |
| `Primitive::F64` | `f64` | 8 | IEEE-754 binary64 |
| `Primitive::Char` | `char` | 4 | a Unicode scalar value |
| `Primitive::Str` | `&str` | 16 | `{ i8*, usize }`, a UTF-8 view |

Three properties are deliberate and normative:

1. **Every payload is stored by value**, so constructing a variant copies the
   value and matching recovers the exact type. There is no erased, `i64`-shaped
   middle state for a caller to get wrong.
2. **`String` has no variant.** `String` is the owned, growable library type and
   not a primitive, and a `Primitive` never owns the text it names: it holds the
   borrowed `&str` view. A program that needs ownership keeps the `String`
   alongside the tag.
3. **`i128`/`u128`/`f128` have no variant**, because the language has no type for
   them (chapter 03 §2): the names parse but resolve to `()`/unsupported, so no
   value of those widths exists to carry.

Three helpers travel with the enum:

| Function | Returns | Meaning |
| --- | --- | --- |
| `primitive_name(p: Primitive) -> &str` | `&str` | the source spelling of the payload's type (`"i32"`, `"f64"`, `"str"`, `"unit"`) |
| `primitive_size(p: Primitive) -> usize` | `usize` | the payload's size in bytes, taken from the type table above |
| `primitive_is_numeric(p: Primitive) -> bool` | `bool` | true for every integer and float width, false for `unit`, `bool`, `char` and `str` |

`primitive_name` returns a string literal, so it never allocates. `bool` and
`char` are excluded from `primitive_is_numeric` on purpose: both are
representable as integers, and both are values whose arithmetic is a bug rather
than a conversion.

## 3. Built-in types

### 3.1 `String`

`String` is an owning, growable byte string with the layout
`{ ptr: *u8, len: i64, cap: i64 }` (chapter 03 §9). Its contents are bytes;
the language does not require them to be valid UTF-8, but string operations
that interpret text assume UTF-8 conventions.

`String::new()` returns an empty string. `String::from_utf8(bytes: &str)`
returns a `String` copy of `bytes` when they are valid UTF-8 and an empty
`String` otherwise; use `is_valid_utf8` first to distinguish the error case.

The following methods are available on `String` and on `&str`:

| Method | Result | Behavior |
| --- | --- | --- |
| `.push_str(s: &str)` | `()` | appends `s` to a `String` in place |
| `.len()` | `usize` | byte length |
| `.is_empty()` | `bool` | true when the byte length is 0 |
| `.startswith(s: &str)` | `bool` | true when the receiver begins with `s` |
| `.endswith(s: &str)` | `bool` | true when the receiver ends with `s` |
| `.contains(s: &str)` | `bool` | true when `s` occurs in the receiver |
| `.find(s: &str)` | `i64` | byte offset of the first occurrence, or `-1` |
| `.trim()` | `String` | removes leading and trailing ASCII whitespace |
| `.trim_start()` | `String` | removes leading ASCII whitespace |
| `.trim_end()` | `String` | removes trailing ASCII whitespace |
| `.to_lower()` | `String` | ASCII lower-case conversion |
| `.to_upper()` | `String` | ASCII upper-case conversion |
| `.replace(old: &str, new: &str)` | `String` | replaces every occurrence of `old` |
| `.repeat(n: i64)` | `String` | repeats the receiver `n` times; `n <= 0` yields empty |
| `.split(sep: &str)` | `Vec<&str>` | splits on `sep`; an empty `sep` splits into one part per byte |
| `.eq(other: &str)` | `bool` | byte equality |
| `.byte_at(i: i64)` | `u8` | the byte at offset `i` |
| `.len_bytes()` | `i64` | byte length as `i64` |
| `.as_bytes()` | `&str` | the same bytes viewed as `&str` |
| `.is_ascii()` | `bool` | true when every byte is in `0x00..=0x7F` |
| `.bytes_eq(other: &str)` | `bool` | byte equality |
| `.find_byte(b: u8)` | `i64` | offset of the first occurrence of byte `b`, or `-1` |
| `.count_byte(b: u8)` | `i64` | number of occurrences of byte `b` |
| `.is_valid_utf8()` | `bool` | true when the bytes are valid UTF-8 (RFC 3629) |
| `.chars()` | receiver type | identity view used as the iterable of `for ch in s.chars()` |
| `.concat(other: &str)` | `String` | concatenates receiver and `other` |
| `.strip_prefix(p: &str)` | `String` | receiver without `p`, or the receiver unchanged when `p` is not a prefix |
| `.strip_suffix(s: &str)` | `String` | receiver without `s`, or the receiver unchanged when `s` is not a suffix |

Whitespace for `trim` is the ASCII set `space`, `\t`, `\n`, `\r`, `\v`, `\f`.
`to_lower` and `to_upper` change ASCII letters only; non-ASCII bytes are copied
unchanged. `find` and `split` work on bytes, so their offsets and parts are byte
offsets even when the string contains multi-byte UTF-8. `chars()` does not
allocate; iterating it yields Unicode scalar values (chapter 04 §7.4).

The checker accepts these methods on both `String` and `&str`. A mutating
method such as `push_str` on a `&str` is accepted by `check` but has no storage
to mutate; the reference implementation fails at run time. Conforming programs
MUST call mutating methods only on a `String` (chapter 11).

`+` concatenates two strings and yields a `String`; the comparison operators
`==` and `!=` compare string contents. `String` is not Copy (chapter 07 §1).

### 3.2 `Vec[T]`

`Vec[T]` is an owning growable array with the layout
`{ data: *T, len: i64, cap: i64 }`. `Vec::new[T]()` returns an empty vector;
the turbofish is required because there is no value to infer `T` from
(`E-CALL-066`).

| Method | Result | Behavior |
| --- | --- | --- |
| `.push(x: T)` | `()` | appends `x` |
| `.pop()` | `T` | removes and returns the last element; an empty vector yields the element type's zero value |
| `.len()` | `usize` | number of elements |
| `.is_empty()` | `bool` | true when the length is 0 |
| `.get(i: i64)` | `T` | element at index `i`; out of bounds is undefined (see below) |
| `.contains(x: T)` | `bool` | true when an element equals `x` |
| `.index_of(x: T)` | `i64` | index of the first equal element, or `-1` |
| `.first()` | `Option[T]` | `Some` of the first element, or `None` |
| `.last()` | `Option[T]` | `Some` of the last element, or `None` |
| `.map(f: fn(T) -> U)` | `Vec[U]` | returns a new vector of the closure's results |
| `.filter(f: fn(T) -> bool)` | `Vec[T]` | returns a new vector of the elements for which `f` is true |
| `.fold(init: A, f: fn(A, T) -> A)` | `A` | folds the elements from left to right |

`Vec` cannot be indexed directly: `v[i]` is `E-CALL-077`. Use `.get(i as i64)`
or take a slice first (`v[..][i]`). Slicing a `Vec` (`v[lo..hi]`) is checked at
run time (chapter 07 §9).

The checker does not bounds-check `.get`. The runtime returns a null pointer for
an out-of-bounds index and the generated code does not test it; an out-of-bounds
`.get` therefore reads arbitrary memory or crashes instead of returning
`Option` or panicking. Conforming programs MUST keep `.get` indices in bounds
and SHOULD use `.first()`/`.last()` or a checked slice when the index is not
known to be valid (chapter 11). `.pop()` on an empty vector returns the element
type's zero value; it is not an error.

### 3.3 `HashMap[K, V]`

`HashMap[K, V]` is an owning hash table with the layout
`{ buckets: *u8, len: i64, cap: i64 }`. `HashMap::new[K, V]()` returns an empty
map; both type arguments are required (`E-CALL-004`). Keys are identified by
their bytes, hashed with FNV-1a and placed by linear probing. The table grows
when its load factor exceeds 75%.

A key of type `String` or `&str` is a **handle**, and its identity is the text
it points at, not the address of the buffer: `m.insert(f"key{i}", v)` followed
by `m.get("key11")` finds the entry even though the two keys were built in
different buffers. Every other key type is identified by its storage bytes
(`i32`, a struct, a tuple), which is the same thing for a value that *is* its
representation. The two behaviours are the blob and text spellings of the same
runtime table (`std/runtime/collections.kova`), selected by the emitter from the
declared key type.

| Method | Result | Behavior |
| --- | --- | --- |
| `.insert(k: K, v: V)` | `()` | inserts or overwrites the value for `k` |
| `.get(k: K)` | `V` | value for `k`; a missing key is undefined (see below) |
| `.contains(k: K)` | `bool` | true when `k` is present |
| `.remove(k: K)` | `bool` | removes `k`, returning whether it was present |
| `.len()` | `usize` | number of entries |
| `.is_empty()` | `bool` | true when there are no entries |

`.get` returns `V`, **not** `Option[V]`. A missing key makes the runtime return
a null pointer, and the generated code tests it: the program stops with

```
kova: panic: hashmap key not found at prog.kova:4:14: `HashMap.get` was given a key the map does not contain, so there is no value to return; check `contains` first
```

and exits with status 1. The failure is defined - it names the rule and the call
site - but it is still a failure: a program that may look up an absent key MUST
call `.contains(k)` first (chapter 11).

The key and value arguments are checked against the receiver's type arguments,
with the same coercions a declared parameter gets: `m.insert("a", 1)` on a
`HashMap[String, V]` converts the `&str` literal to an owned `String`, and a key
of an unrelated type is `E-CALL-112` naming the method, the argument position
and the two types. The emitter stores the argument into a slot of the declared
type, so a value of another type cannot be passed through.

### 3.4 `Set[T]`

`Set[T]` is an owning hash set with the layout
`{ buckets: *u8, len: i64, cap: i64 }`. It is a `HashMap[T, ()]`, so a member is
identified exactly like a map key: by its text for `String`/`&str`, by its
storage bytes otherwise. `Set::new[T]()` requires the turbofish (`E-CALL-052`).

| Method | Result | Behavior |
| --- | --- | --- |
| `.insert(x: T)` | `()` | inserts `x`; inserting an existing element is idempotent |
| `.contains(x: T)` | `bool` | true when `x` is present |
| `.remove(x: T)` | `bool` | removes `x`, returning whether it was present |
| `.len()` | `usize` | number of elements |
| `.is_empty()` | `bool` | true when the set is empty |

`Set` has no iteration API in this version. A program that needs the elements
must build a `Vec` as it inserts them.

### 3.5 `Option[T]`

`Option[T]` is the built-in optional type, written `Some(x)` or `None`. Its
methods are compiler built-ins and need no import:

| Method | Result | Behavior |
| --- | --- | --- |
| `.is_some()` | `bool` | true for `Some` |
| `.is_none()` | `bool` | true for `None` |
| `.unwrap()` | `T` | returns the payload; panics on `None` |
| `.unwrap_or(default: T)` | `T` | payload, or `default` on `None` |
| `.unwrap_or_else(f: fn() -> T)` | `T` | payload, or `f()` on `None` |
| `.expect(msg: &str)` | `T` | payload; panics with `msg` on `None` |
| `.map(f: fn(T) -> U)` | `Option[U]` | applies `f` to `Some`, preserves `None` |
| `.and_then(f: fn(T) -> Option[U])` | `Option[U]` | applies `f` to `Some`, preserves `None` |
| `.or_else(f: fn() -> Option[T])` | `Option[T]` | returns the receiver on `Some`, or `f()` on `None` |

The closure's parameter and return types must match the element type; a
mismatch is `E-CALL-007`–`E-CALL-022` as listed in chapter 09. `unwrap` and
`expect` panic through the runtime path of chapter 07 §8.3.

### 3.6 `Result[T, E]`

`Result[T, E]` is the built-in result type, written `Ok(x)` or `Err(e)`. Its
methods are compiler built-ins; `std::result` only documents them:

| Method | Result | Behavior |
| --- | --- | --- |
| `.is_ok()` | `bool` | true for `Ok` |
| `.is_err()` | `bool` | true for `Err` |
| `.unwrap()` | `T` | returns the `Ok` payload; panics on `Err` |
| `.unwrap_or(default: T)` | `T` | `Ok` payload, or `default` on `Err` |
| `.unwrap_or_else(f: fn(E) -> T)` | `T` | `Ok` payload, or `f(error)` on `Err` |
| `.expect(msg: &str)` | `T` | `Ok` payload; panics with `msg` on `Err` |
| `.ok()` | `Option[T]` | `Some` of the `Ok` payload, or `None` |
| `.err()` | `Option[E]` | `Some` of the `Err` payload, or `None` |
| `.map(f: fn(T) -> U)` | `Result[U, E]` | transforms `Ok`, preserves `Err` |
| `.map_err(f: fn(E) -> F)` | `Result[T, F]` | transforms `Err`, preserves `Ok` |
| `.and_then(f: fn(T) -> Result[U, E])` | `Result[U, E]` | chains on `Ok`, preserves `Err` |
| `.or_else(f: fn(E) -> Result[T, F])` | `Result[T, F]` | chains on `Err`, preserves `Ok` |
| `.inspect(f: fn(T) -> ())` | `Result[T, E]` | calls `f` on `Ok`, returns the receiver |
| `.inspect_err(f: fn(E) -> ())` | `Result[T, E]` | calls `f` on `Err`, returns the receiver |

The `?` operator is specified in chapter 04 §12. It extracts the `Ok` payload
or returns the `Err` early; when the enclosing function's error type differs,
the error is converted by `From` (chapter 03 §8.7). `?` accepts only `Result`,
not `Option` (`E-TYPE-002`).

### 3.7 `Future[T]`

`Future[T]` is the built-in future type. It has no methods; it is consumed by
`await`, `block_on`, or `spawn` (chapters 04 §13 and 08 §8).

## 4. Built-in functions

The following functions are resolved by name when no user function shadows
them. A module-qualified call resolves to the user or standard-library
function instead.

| Function | Type | Behavior |
| --- | --- | --- |
| `print(args...)` | `()` | writes the arguments to stdout, concatenated, no separator |
| `println(args...)` | `()` | like `print`, then a newline |
| `eprint(args...)` | `()` | writes to stderr |
| `eprintln(args...)` | `()` | writes to stderr, then a newline |
| `len(x)` | `usize` | length of an array, slice, string, or `Vec` |
| `panic(message)` | `Never` | prints `kova: panic: <message>` and exits 1 |
| `assert(cond[, message])` | `()` | panics when `cond` is false |
| `debug_assert(cond[, message])` | `()` | same as `assert` in v1 |
| `gc_collect()` | `i64` | runs a collection; returns bytes freed |
| `arg_count()` | `usize` | number of command-line arguments, including the program's own name at index 0 |
| `arg(i)` | `String` | the `i`-th command-line argument; `""` when `i` is out of range |
| `block_on(future)` | `T` | drives `Future[T]` to completion |
| `spawn(future)` | `()` | runs a `Future[T]`; v1 runs it synchronously |
| `make_future(value)` | `Future[T]` | wraps a computed value in a Ready future |

`print`/`println`/`eprint`/`eprintln` accept any number of arguments of
printable types and concatenate their printed forms without a separator. A
program that wants a separator writes it explicitly.

The destination belongs to the builtin, not to the argument's type: `print` and
`println` write descriptor 1 and `eprint` and `eprintln` write descriptor 2 for
*every* printable type, so `eprint(2.5)`, `eprint(7)`, `eprint(true)`,
`eprint('c')` and `eprint("text")` all leave stdout untouched. A program can
therefore keep its diagnostics out of the data it pipes to another process. The
runtime keeps one formatter per type and one exported binding per descriptor
(`kova_print_*` for stdout, `kova_eprint_*` for stderr), so the two builtins
cannot disagree about how a value is spelled - only about where the bytes go.

A float prints as its decimal value whatever its width. `f16` and `f32` are
widened to `f64` before they reach the printing helper, whose parameter is a
`double` (chapter 08 §5.1), and the widening is exact - every `f16` and `f32`
value is representable as an `f64` - so `let h: f16 = 2.5 as f16; println(h)`
prints `2.5` and a program never has to convert before printing. The same
widening applies inside an interpolation (`f"{h}"`) and to a value that arrives
from a field, an element or a tuple.

`len(x)` is a builtin rather than a method; `len(x)` is the only spelling for
arrays and slices. `String`, `Vec`, `HashMap`, and `Set` also have `.len()`.

`arg_count()` and `arg(i)` read the process's command-line arguments. A Kova
`main` takes no parameters, so the arguments are recorded before user code runs:
the compiler emits the platform entry point as `main(argc, argv)`, and its first
act is the runtime call that saves them (chapter 08 §5.2). The observable
consequences are that `arg(0)` is the program's own name, `arg(i)` is `""` for
any `i >= arg_count()`, and the argument words are passed through exactly as the
process received them — a word containing spaces stays one argument. `arg(i)`
allocates the `String` it returns, so the result is reference counted like any
other.

`assert` and `debug_assert` require a `bool` condition (`E-CALL-073`,
`E-CALL-081`) and accept an optional message. A failed assertion with no
message prints `kova: panic: (no message)`.

### 4.1 Constructors

| Constructor | Result | Notes |
| --- | --- | --- |
| `String::new()` | `String` | empty string |
| `String::from_utf8(bytes: &str)` | `String` | empty string on invalid UTF-8 |
| `Vec::new[T]()` | `Vec[T]` | turbofish required |
| `HashMap::new[K, V]()` | `HashMap[K, V]` | turbofish required |
| `Set::new[T]()` | `Set[T]` | turbofish required |
| `Ok(value)` / `Ok[T, E](value)` | `Result[T, E]` | inferred or explicit |
| `Err(error)` / `Err[T, E](error)` | `Result[T, E]` | inferred or explicit |
| `Some(value)` / `Some[T](value)` | `Option[T]` | inferred or explicit |
| `None` / `None[T]` | `Option[T]` | explicit form when inference fails |

The inferred forms are checked against the context; a payload whose type does
not match the explicit type argument is `E-CTOR-005`. A generic constructor
called with the wrong number of type arguments is `E-CTOR-003`/`E-CTOR-004`.

### 4.2 Byte and UTF-8 functions

These free functions operate on the bytes of a `&str`:

| Function | Type | Behavior |
| --- | --- | --- |
| `byte_at(s, i)` | `u8` | byte at offset `i` |
| `byte_len(s)` | `i64` | byte length |
| `bytes_equal(a, b)` | `bool` | byte equality |
| `bytes_copy(dst, src, n)` | `()` | copies `n` bytes from `src` into `dst` |
| `bytes_fill(dst, n, val)` | `()` | fills `n` bytes of `dst` with `val` |
| `find_byte(s, b)` | `i64` | first offset of byte `b`, or `-1` |
| `count_byte(s, b)` | `i64` | number of occurrences of byte `b` |
| `is_valid_utf8(s)` | `bool` | RFC 3629 validation |
| `utf8_char_count(s)` | `i64` | number of scalar values, or `-1` on invalid UTF-8 |

`std::string` provides the same validation functions as module items:
`is_ascii`, `is_valid_utf8`, `utf8_char_count`, and `bytes_to_string`. The
global names and the `std::string` names are two spellings of the same
operations; a program SHOULD use the module form for new code.

### 4.3 Filesystem functions

`std::fs` is the public API; the `fs_*` names are the compiler's built-in
spellings of the same operations. A program SHOULD call the `std::fs`
functions.

| Function | Type | Behavior |
| --- | --- | --- |
| `read_to_string(path)` | `Result[String, i32]` | reads the whole file |
| `write_string(path, content)` | `Result[i32, i32]` | writes (overwrites) the file; `Ok(bytes_written)` |
| `append_string(path, content)` | `Result[i32, i32]` | appends, creating the file; `Ok(bytes_written)` |
| `read_to_string_legacy(path)` | `String` | whole file, or empty on error |
| `write_string_legacy(path, content)` | `i32` | `0` on success |
| `append_string_legacy(path, content)` | `i32` | `0` on success |
| `exists(path)` | `bool` | true when the path exists |
| `file_size(path)` | `i64` | size in bytes, or `-1` on error |
| `remove(path)` | `i32` | deletes a file; `0` on success |
| `mkdir(path)` | `i32` | creates a directory with mode `0755`; `0` on success |
| `rename(old, new)` | `i32` | renames; `0` on success |

The `Err` payload of the Result-aware functions is an errno-mapped code:

| Value | Meaning |
| ---: | --- |
| `0` | success (`KOVA_IO_ERR_NONE`) |
| `1` | not found (`ENOENT`) |
| `2` | permission denied (`EACCES`/`EISDIR`) |
| `3` | bad path (`ENAMETOOLONG`/`EINVAL`/`ENOTDIR`) |
| `4` | generic I/O error |
| `5` | out of memory |
| `255` | unmapped errno |

`read_to_string_legacy` cannot distinguish an empty file from an error; a
program that needs the distinction MUST use `read_to_string`.

### 4.4 Standard-stream functions

`std::io` provides:

| Function | Type | Behavior |
| --- | --- | --- |
| `print(s)` | `()` | writes `s` to stdout without a newline |
| `println(s)` | `()` | writes `s` to stdout with a newline |
| `eprint(s)` | `()` | writes `s` to stderr without a newline |
| `eprintln(s)` | `()` | writes `s` to stderr with a newline |
| `write_bytes(bytes)` | `i64` | writes raw bytes to stdout; returns bytes written |
| `read_line()` | `String` | reads one line, stripping the newline; empty on EOF |
| `read_line_result()` | `Result[Option[String], i32]` | `Ok(Some(line))`, `Ok(None)` at EOF, or `Err(errno)` |
| `read_all()` | `String` | reads all of stdin |
| `eof()` | `bool` | legacy EOF probe |

`read_line` cannot distinguish an empty line from EOF; `read_line_result` can
and SHOULD be preferred. `read_line_result` strips a trailing `\n` and a
trailing `\r` from a CRLF ending, preserves embedded NUL bytes and multi-byte
UTF-8, and returns `Ok(None)` repeatedly after EOF. `eof()` peeks at the stdio
state and may return `false` while data is still buffered; it is legacy.

The `print`/`println`/`eprint`/`eprintln` items in `std::io` have the same
observable behavior as the builtins of the same name. A module-qualified call
such as `io::print("x")` resolves to the standard-library function; an
unqualified call resolves to the builtin unless a user function shadows it.

## 5. `std::context`

`std::context` declares the resource protocol used by `with`:

```kova
pub trait ContextManager {
    fn close(self);
}
```

A resource type opts in by implementing the trait:

<!-- kova:program -->
<!-- kova:output
working
releasing db
-->
```kova
use std::context;

struct Guard { name: String }

impl ContextManager for Guard {
    fn close(self) {
        println(f"releasing {self.name}")
    }
}

fn main() {
    with g = Guard { name: "db" } {
        println("working")
    }
}
```

`close` takes the resource by value, returns `()`, and runs exactly once when
the `with` block exits, on every exit edge. Multiple resources are released in
reverse acquisition order. The full protocol, including `E-WITH-ESCAPE`,
`E-WITH-TRAIT`, and `W-WITH-UNUSED`, is in chapter 07 §8.1.

## 5a. `std::convert`

`std::convert` declares the conversion the `?` operator uses when the error type
of the call does not match the error type of the enclosing function:

```kova
pub trait From[T] {
    fn from(v: T) -> Self;
}
```

A program implements the trait for the pair it wants to convert, and `?` calls
that method:

```kova
use std::convert::From

enum FileError { Missing }
enum AppError  { File(FileError) }

impl From[FileError] for AppError {
    fn from(e: FileError) -> AppError {
        return AppError::File(e)
    }
}

fn read() -> Result[String, FileError] { return Err(FileError::Missing) }

fn config() -> Result[String, AppError] {
    let text = read()?          // Err(FileError) becomes Err(AppError)
    return Ok(text)
}
```

The conversion is never implicit: importing the trait makes no pair convertible
by itself. Without an `impl` for the pair, the `?` is `E-CONV-002`, and an
ambiguous set of possible targets is `E-CONV-001`. The destination type is the
`impl`'s owner, so two error types can be converted into the same application
error without losing which layer failed. A program may also declare the trait
itself; the checker recognises it by name (`From`) and method (`from`), which is
how the mechanism worked before this module existed.

## 6. `std::result`

`std::result` contains no declarations. Its source is a documentation block
that describes the built-in `Result` methods and the `?` operator. Importing it
is harmless but never necessary; the methods are available on every
`Result<T, E>` value without an import.

## 7. `std::net::tcp` and `std::crypto::hash::sha256`

These modules exist to exercise multi-segment standard-library imports:

| Module | Function | Result |
| --- | --- | --- |
| `std::net::tcp` | `default_port()` | `80` |
| `std::net::tcp` | `describe()` | `"TCP socket"` |
| `std::crypto::hash::sha256` | `block_size()` | `64` |
| `std::crypto::hash::sha256` | `output_size()` | `32` |

They are not networking or cryptography implementations. A program that needs
those services must provide them itself; the standard library does not.

## 8. Method availability and shadowing

A user-declared inherent method takes precedence over a built-in method of the
same name. An `impl` method is resolved before the built-in method table; a
module-qualified function call resolves to the named module's function, not to
a builtin. A builtin is used only when no user function, imported function, or
inherent method of that name matches.

The fallback method names `to_string`, `len`, `push`, `pop`, `insert`, and
`remove` are accepted on receivers for which no more specific built-in method
matches. This is an implementation convenience; a program SHOULD use the
specific methods documented above. A call to an unknown method that is not one
of those names is `E-CALL-116`.

## 9. Deviations and known limits

1. **`std::result` is empty.** `Result` methods are built-ins, not module
   items.
2. **`std::net::tcp` and `std::crypto::hash::sha256` are placeholders**, not
   real networking or hashing.
3. **`HashMap.get` returns `V`, not `Option[V]`.** A missing key panics with a
   message naming the call site; check `.contains` first.
4. **`Vec.get` is not bounds-checked.** An out-of-bounds index reads arbitrary
   memory or crashes.
5. **`Vec.pop` on an empty vector returns the element type's zero value**, not
   an `Option`.
6. **Built-in method argument types are largely unchecked.** The checker
   validates closure shapes, some defaults, and the key/value arguments of
   `HashMap`/`Set`, but many methods still accept mismatched argument types that
   fail in the backend or at run time.
7. **String methods are accepted on `&str`**, including mutating methods such
   as `push_str`; only a `String` has storage to mutate.
8. **`HashMap`/`Set` have no iteration API.**
9. **`to_lower`/`to_upper` are ASCII-only**; non-ASCII bytes are unchanged.
10. **`split` with an empty separator splits by byte**, not by Unicode scalar
    value.
11. **`trim` recognizes ASCII whitespace only**, not the full Unicode
    `White_Space` property.
12. **`std::collections` is limited to `Vec[i32]`**; there is no generic
    collection algorithm module.
13. **There is no `std::env`, `std::process`, `std::time`, or `std::math`.**
    A program that needs those services must provide them or call an `extern`
    C function.
14. **The `fs_*`, `str_*`, `io_*`, and byte-level free functions are built-in
    spellings** that bypass the module system. They are retained for
    compatibility; new code SHOULD use the `std::*` names.

## 10. Implementation evidence

- Module sources: `std/collections.kova`, `std/context.kova`, `std/fs.kova`,
  `std/io.kova`, `std/result.kova`, `std/string.kova`,
  `std/net/tcp.kova`, `std/crypto/hash/sha256.kova`.
- Built-in function and method checking: `pkg/sema/checker_calls.go`
  (`print`, `println`, `panic`, `assert`, `len`, `block_on`, `spawn`,
  `make_future`, `gc_collect`, `String::new`, `Vec::new`, `HashMap::new`,
  `Set::new`, `fs_*`, `str_*`, `io_*`, `byte_*`, and the `String`/`Option`/
  `Result`/`Vec`/`HashMap`/`Set` method tables).
- Built-in lowering: `pkg/codegen/llvm/emitter_calls.go`,
  `pkg/codegen/llvm/emitter_builtins.go`,
  `pkg/codegen/llvm/emitter_result_methods.go`,
  `pkg/codegen/llvm/emitter_slices.go`.
- Runtime behavior: `std/runtime/*.kova` (chapter 08 §5) — `kova_vec_*`,
  `kova_hashmap_*`, `kova_set_*`, `kova_str_*`, `kova_io_*`, `kova_fs_*`,
  `kova_fmt_*` — compiled into the program's own module by `pkg/rtsrc`.
- Module loading and std search: `pkg/modloader/modloader.go`
  (`loadStdUses`, `findStdModule`).
- Executable evidence: `tests/integration/test_std_*`, `test_string_*`,
  `test_vec_*`, `test_option_*`, `test_result_*`, `test_hashmap_*`,
  `test_set_*`, `test_fs_*`, `test_io_*`, the acceptance programs, and the
  probes in this chapter run with the reference `./kova` binary during
  writing.

