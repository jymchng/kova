# 03 — Types

This chapter defines Kova's type universe, how type expressions denote types,
when two types are the same, and which implicit conversions are permitted. It
also fixes the sizes and alignments the runtime ABI depends on. Expression
typing rules that are specific to an operator or a statement are defined in
chapters 04 and 05; memory and ownership rules are in chapter 07.

The key words MUST, MUST NOT, SHOULD, SHOULD NOT, and MAY are used as described
in chapter 00.

## 1. Type expressions and type identity

A type expression is the syntactic form defined in chapter 02 §13. Evaluating a
type expression in a scope yields a type. Type expressions are not first-class
values: there is no type-of-types, no `typeof`, and no reflection over types.

Two types are the **same type** when one of the following holds:

1. They are the same primitive type (table in §2).
2. They are the same nominal type declaration with the same type arguments, in
   the same module. Nominal identity is the declaration, not the spelling: an
   alias does not create a type (§4.3).
3. They are tuples with the same number of elements and the same element types,
   in order.
4. They are arrays with the same element type and the same length.
5. They are slices with the same element type and the same mutability marker.
6. They are references (or pointers) with the same element type and the same
   mutability marker.
7. They are function types with the same parameter types and the same return
   type.
8. They are the same built-in container (`Vec`, `HashMap`, `Set`, `Option`,
   `Result`, `Future`) with the same type arguments.
9. They are the same type parameter bound to the same type.
10. They are trait objects naming the same trait.

The reference implementation does not always compare types by this definition.
Where its behavior is observably more permissive, §8.2 and chapter 11 say so.
Programs MUST NOT rely on a conversion that this chapter does not grant, even if
the current checker accepts it.

A type is **sized** when it has a definite size known at compile time. Every
type in this chapter is sized except an unresolved projection (§8) and a type
parameter whose instantiation has not been chosen yet (§6). There is no
`?Sized` bound and no unsized type syntax beyond the slice view described in
§5.3.

## 2. The type universe

| Type | Spelling | Size (bytes) | Align | Summary |
| --- | --- | ---: | ---: | --- |
| unit | `()` or `unit` | 0 | 1 | the single value `()` |
| boolean | `bool` | 1 | 1 | `true`, `false` |
| signed integers | `i8` `i16` `i32` `i64` `isize` | 1/2/4/8/8 | same | two's-complement |
| unsigned integers | `u8` `u16` `u32` `u64` `usize` | 1/2/4/8/8 | same | modulo 2^N |
| floats | `f16` `f32` `f64` | 2/4/8 | same | IEEE-754; see §2.4 |
| character | `char` | 4 | 4 | Unicode scalar value |
| borrowed string | `str`, `&str` | 16 | 8 | `{ i8*, usize }` |
| owned string | `String` | 24 | 8 | `{ i8*, usize, usize }` |
| array | `[T; N]` | `size(T) * N` | `align(T)` | inline fixed-length sequence |
| slice view | `[T]`, `&[T]`, `&mut [T]` | 16 | 8 | `{ i8*, usize }` |
| tuple | `(T, U, ...)` | laid out | max | structural product |
| struct | `Name` / `Name[Args]` | laid out | max | nominal product |
| enum | `Name` / `Name[Args]` | laid out | max | tag plus payload |
| reference | `&T`, `&mut T` | 8 | 8 | borrowed address |
| pointer | `*T`, `*mut T` | 8 | 8 | raw address |
| function pointer | `fn(P, ...) -> R` | 8 | 8 | code address |
| closure | inferred | 16 | 8 | `{ fn_ptr, env_ptr }` |
| type parameter | `T` | chosen | chosen | generic placeholder |
| trait object | `dyn Trait` | 16 | 8 | `{ vtable, data }` |
| never | `Never` | 0 | 1 | no value |
| future | `Future[T]` | 16 | 8 | poll function plus state |
| vector | `Vec[T]` | 24 | 8 | `{ data, len, cap }` |
| hash map | `HashMap[K, V]` | 24 | 8 | `{ buckets, len, cap }` |
| hash set | `Set[T]` | 24 | 8 | `{ buckets, len, cap }` |
| option | `Option[T]` | 1 + pad + `size(T)` | `align(T)` | `{ is_some, value }` |
| result | `Result[T, E]` | 1 + pad + `T` + pad + `E` | max | `{ is_ok, ok, err }` |
| projection | `T::Item` | reduced | reduced | associated type (§8) |

The exact composite layouts are in §10.

### 2.1 The unit type

`()` is the unit type. Its only value is `()`. A function with no `->` clause
returns `()`. The unit type has size 0 and alignment 1; storing it emits no
data. `unit` is accepted as an alias spelling of `()`.

### 2.2 Boolean

`bool` has the two values `true` and `false`. It is not an integer: there is no
implicit conversion between `bool` and any integer type, and arithmetic on
`bool` is rejected. The boolean operators are `!`, `&&`, and `||` (chapter 04).

### 2.3 Integers

The integer types are `i8`, `i16`, `i32`, `i64`, `isize`, `u8`, `u16`, `u32`,
`u64`, and `usize`. Signed types use two's complement. Unsigned arithmetic is
modulo 2^N. The width of `isize` and `usize` is 64 bits on every supported target. They are
distinct type kinds from `i64` and `u64`, even though they have the same
representation; the integer widening rule of §8.1 makes same-signedness
same-width types mutually assignable, so `i64` and `isize` (and `u64` and
`usize`) are interchangeable in assignments.

Integer operations do not trap on overflow or division by zero at the language
level; their behavior is the backend's (chapter 08). A program that needs
checked arithmetic MUST test before operating.

`i128` and `u128` are recognized as primitive type names by the parser, but the
type resolver has no mapping for them and currently denotes `()` (chapter 11).
They MUST NOT be used in conforming programs.

### 2.4 Floating point

The supported floating-point types are `f32` and `f64`. They follow IEEE-754
binary32 and binary64. A float literal defaults to `f64`; the suffixes `f32`
and `f64` select the type (chapter 01).

`f16` is a recognized type kind with a 2-byte representation, but it has no
literal suffix and the checker does not accept an `f64` literal where `f16` is
declared. It is usable only through an explicit `as f16` conversion and is not
part of the conforming surface (chapter 11). Once a value is an `f16` it is a
float like any other: it compares in the float domain, and it prints by being
widened to `f64` at the print call (chapter 10). `f128` is recognized as a name
but resolves to `()`.

Float comparison follows IEEE-754: `NaN` compares unequal to everything,
including itself. There is no total-order comparison operator.

### 2.5 Character

`char` is a Unicode scalar value (U+0000 through U+D7FF and U+E000 through
U+10FFFF). A character literal has type `char`. `char` has the same 4-byte
representation as `i32`, and the checker treats the `char`/`i32` pair as an
identity conversion in assignments and returns; no other integer type has that
relationship with `char`.

### 2.6 Strings

Kova has two string types:

- `str` and `&str` denote the same **borrowed string slice**: a 16-byte
  `{ i8*, usize }` view of UTF-8 bytes. `str` is not a distinct unsized type;
  writing `str` in a type position yields the same type as `&str`.
- `String` is an owned, growable, garbage-collected byte string with a 24-byte
  `{ i8*, usize, usize }` representation.

A string literal has type `&str`. A `String` can be viewed as `&str` and a
`&str` can be copied into a `String`; both conversions are inserted by the
checker at coercion sites (§8.3). They are not implicit in the bare
assignability relation (§8.1).

String indexing is by byte offset and is bounds-checked (chapter 04). A
`String`'s bytes are UTF-8; the language does not enforce that invariant on
values built through unsafe operations, because no such operations are exposed
in this version.

### 2.7 Never

`Never` (rendered `!` in diagnostics) is the bottom type. It has no values. An
expression of type `Never` arises from `panic(...)`, `exit(...)`, or a `loop`
with no `break`. `Never` is assignable to every type, which is what allows
`if c { 1 } else { panic("...") }` to have type `i32`.

`Never` has size 0 and alignment 1. A function declared to return `Never` MUST
not return normally.

### 2.8 The built-in `Value` type

`Value` is a compiler-provided tagged union of size 20 and alignment 4,
represented as `{ i32 tag, [16 x i8] payload }`. It exists for internal and
macro-generated code. Its tag values and payload interpretation are not
specified by this document and MUST NOT be relied on by ordinary programs.

## 3. Nominal types

A `struct`, `enum`, or `trait` declaration introduces a nominal type. Nominal
types are compared by declaration identity, not by their fields: two structs
with identical fields are different types.

### 3.1 Structs

A struct type is written `Name` or `Name[Arg, ...]`. It has the fields declared
in its definition, in declaration order. A field has a name, a type, an
optional default expression, and a visibility. Field access and construction
are defined in chapters 04 and 05.

The layout of a struct is the declaration-order layout in §9.2. A struct
declared with `;` and no body has no fields and size 0; it is an opaque type
whose values can only be obtained from functions that produce them.

### 3.2 Enums

An enum type is written `Name` or `Name[Arg, ...]`. Each variant is unit, tuple,
or struct, and carries the fields declared for it. The runtime representation is
a 4-byte tag followed by a payload large enough for the largest variant
(§9.3). Variant construction and pattern matching are defined in chapters 04
and 05.

### 3.3 Type aliases

`type A = B` declares a transparent alias. The name `A` is not a type of its
own: every use of `A` denotes exactly `B`, including in assignment, pattern
matching, construction, and field access. A generic alias substitutes its
arguments:

<!-- kova:program -->
<!-- kova:output
1
-->
```kova
type Pair[T] = (T, T)

fn main() {
    let p: Pair[i32] = (1, 2)
    println(p.0)
}
```

An alias may be used before its declaration and may chain through other
aliases. A cycle among aliases is a compile-time error (the resolver reports
the cycle; chapter 11 records the diagnostic code).

## 4. Composite types

### 4.1 Tuples

A tuple type is `(T, U, ...)`. `()` is the unit type, not the empty tuple
value. A one-element tuple is written `(T,)`; the trailing comma distinguishes
it from a parenthesized type. Tuple elements are accessed by index (`t.0`,
`t.1`), and tuple patterns destructure them.

Tuples are structural: `(i32, i32)` and `(i32, i32)` are the same type wherever
they are written. Tuples have no field names; the compiler records the decimal
index as the field name for diagnostics.

### 4.2 Arrays

An array type is `[T; N]`, where `N` is a compile-time integer expression. The
accepted forms of `N` are:

- an integer literal,
- a `const` item whose value is an integer,
- a const generic parameter in scope,
- arithmetic on those (`N`, `N * 2`, `N + 1`, and unary minus).

Any other expression in an array length is rejected with `E-CONST-UNSUPPORTED`.
The length MUST be non-negative and MUST fit in the target's address width.

An array is stored inline. `[T; N]` and `[T; M]` are different types when
`N != M`. An array can be borrowed as a whole (`&[T; N]`) or viewed as a slice
(`&[T]`) through the coercion in §8.3.

An empty array literal `[]` is not accepted by the parser (chapter 02 §14.4).
An empty array value can be produced by a comprehension or by a function
returning `[T; 0]`, but there is no literal spelling.

### 4.3 Slices

`[T]`, `&[T]`, and `&mut [T]` all denote a **slice view**: a 16-byte
`{ i8*, usize }` pair. `[T]` is not an unsized array type; it is the same
borrowed view without an explicit `&`. The mutability marker is part of the
type for `&mut [T]`.

A slice is produced by:

- slicing an array, a slice, or a `Vec` (`xs[lo..hi]`),
- coercing `&[T; N]` or `&Vec[T]` to `&[T]`,
- calling a standard-library function that returns one.

Slice bounds are checked at run time by the operations that use them (chapter
04). A slice does not own its elements.

### 4.4 References

`&T` is a shared reference and `&mut T` is a mutable reference. Both are
8-byte addresses. A reference is produced by the `&` and `&mut` operators
applied to a place. Nothing is checked about how many references name one place
or how long they live; chapter 07 §4 states what a reference means and what a
program has to keep true about its validity.

`&str` is not a reference to a `str` value; it is the borrowed string slice of
§2.6. `&[T]` is not a reference to a slice value; it is the slice view of §4.3.
Those two spellings are special-cased by the type resolver.

### 4.5 Pointers

`*T` and `*mut T` are raw pointers, 8 bytes. They are distinct from references:
a pointer is not a reference and nothing tracks what it points at. A
pointer is produced by an explicit `as` cast from a reference, an integer, or
another pointer (a pointer-to-pointer cast is a bitcast).

A raw pointer **is** dereferenceable: `*p` reads the pointee and `(*p) = v`
writes it, exactly as `*(&x)` does for a reference. This is the escape hatch a
runtime written in Kova needs and cannot be written without: managed memory is
reached through the address an allocator returned, reinterpreted with
`p as *Header`, never through a reference, because there is no expression that
turns an allocated address into one. A dereference of anything that is neither
a reference nor a pointer is still `E-TYPE-013`.

Pointers support element-scaled arithmetic: `p + n` and `p - n`, where `p` is a
pointer and `n` is an integer, yield a pointer `n` elements away (the step is
`sizeof(T)`, not one byte). Buffers are walked with it. A pointer on the right
(`n + p`) and pointer-plus-pointer have no meaning and are rejected. Pointers
do not support comparison: two addresses are compared as integers, `p as usize`.

There is no `null` value of pointer type in the conforming language. The token
`null` is lexed and parsed, but the checker does not resolve it; it reports an
undefined name (chapter 11). An allocation result is tested against zero
through `p as usize == 0`.

A dereference is an assignment target like any other place, so the plain
spelling is the one to use: `*p = v`, `*h = H { magic: 1, len: 2 }`, `**pp = v`
and `*p += v` all write the storage the pointer names, and `(*h).field = v`
names a header field.

No parentheses are needed on the left of `=`. They never were a style choice:
without a terminating `;` the statement parser read a line-leading `*` as the
multiplication of the statement above it, so `(*p) = v` was the only spelling
that reached the assignment and `*p = v` was `E-PARSE-016` ("expected
expression, found ="). A `*` that begins a line now begins a dereference
statement whenever that line carries an assignment operator, so both spellings
work and the unparenthesised one is preferred; chapter 05 12.3 and 12.4 state
the rule, and a product whose `*` was moved to the next line still parses as a
product.

### 4.6 Function types

`fn(P1, P2, ...) -> R` is a function pointer type. It is 8 bytes and has the
calling convention of chapter 08. The parameter and return types are part of the
type; a function pointer does not carry an environment. A function item can be
used where a matching `fn` type is expected, and a non-capturing or capturing
closure can be coerced to a `fn` type when the signatures match (§8.3).

An `async fn` has a function type whose result is `Future[R]` rather than `R`
when referenced as a value; the `async` marker is recorded on the type. Calling
an `async fn` produces a `Future[R]`.

### 4.7 Closure types

A closure expression has an anonymous closure type (`TypeClosure`), 16 bytes:
a code pointer and an environment pointer. Closure types are not nameable in
source. A closure can be:

- called directly through its inferred call operator,
- coerced to a `fn` pointer when it does not need its environment (the
  reference implementation allows capturing closures too, via a thunk),
- coerced to `dyn Fn(...)`, `dyn FnMut(...)`, or `dyn FnOnce(...)`.

The three callable traits are built into the compiler; they are not declared in
the standard library. Their type syntax is `Fn(P, ...) -> R`, `FnMut(...)`, and
`FnOnce(...)`.

### 4.8 Built-in containers

The following container types are built into the language, not declared in the
standard library:

| Type | Arguments | Representation |
| --- | --- | --- |
| `Vec[T]` | one | `{ i8* data, i64 len, i64 cap }` |
| `HashMap[K, V]` | two | `{ i8* buckets, i64 len, i64 cap }` |
| `Set[T]` | one | `{ i8* buckets, i64 len, i64 cap }` |
| `Option[T]` | one | `{ i1 is_some, T value }` plus padding |
| `Result[T, E]` | two | `{ i1 is_ok, T ok, E err }` plus padding |

A missing argument list is accepted by the resolver and defaults to `i32` for
`Vec` and `Set`, `(i32, i32)` for `HashMap`, `()` for `Option`, and
`((), ())` for `Result`. Conforming programs SHOULD always write the arguments;
the defaults exist for error recovery and macro-generated code.

Construction and methods are specified in chapter 10. `Option` and `Result`
values can be built with `Some`, `None`, `Ok`, and `Err`; the checker rebuilds
an under-specified constructor when the surrounding context supplies the
missing type arguments (§8.3).

### 4.9 Futures

`Future[T]` is the type of an asynchronous computation that produces `T`. It is
16 bytes: a poll-function pointer and an opaque state pointer. `async fn`
declarations return `Future[T]`; `await` consumes one (chapter 04). `Future` is
not a general user-constructible container: there is no `Future` literal and no
`Future::new`.

## 5. Generic types

### 5.1 Type parameters

A generic declaration introduces type parameters in `[...]` after its name:

```kova
struct Box[T] { value: T }
fn identity[T](x: T) -> T { return x }
```

A type parameter is a type whose identity is its binding at the instantiation.
Inside the declaration, `T` denotes that parameter. A type parameter MUST NOT be
applied to type arguments (`T[i32]` is `E-TYPE-034`).

### 5.2 Const generic parameters

A const generic parameter is a compile-time integer that is part of the type:

```kova
fn dot[const N: i32](a: [f64; N], b: [f64; N]) -> f64 { ... }
struct Buffer[const N: i32] { data: [i32; N], len: i32 }
```

`const N: T` and `comptime N: T` are the same declaration. The declared type
MUST be an integer type; a const parameter of any other type is rejected. The
value is supplied either explicitly in a turbofish (`dot[3](a, b)`) or inferred
from a use in the signature (the array lengths above). A const parameter that
cannot be inferred and is not defaulted is `E-GENERIC-ARITY`.

Two instantiations with different const values are different types and produce
different monomorphized functions. The value is part of the mangled symbol name.

### 5.3 Defaults

A type parameter may have a default: `struct Pair[T = i32]`. A trailing
parameter that the use does not supply takes its default. A const parameter may
also have a default (`const N: i32 = 3`). Defaults are applied left to right;
a parameter without a default that is followed by one with a default cannot be
omitted.

### 5.4 Infer-only and variadic parameters

`infer T` declares an inference-only type parameter. It never occupies a
turbofish slot; supplying it explicitly is `E-TYPE-011`.

`...T` declares a variadic type parameter. The reference implementation accepts
the syntax and treats it as a parameter with no fixed turbofish slot, but it
does not implement variadic packing or repetition. Programs that need a
variable number of values SHOULD use a slice or a `Vec` (chapter 11).

### 5.5 Monomorphization

Every use of a generic function or type with concrete arguments produces a
**monomorphized instance**. The instance has its own symbol name derived from
the declaration and the arguments; two instantiations with different type or
const arguments are distinct functions or types. The checker substitutes the
arguments into the declaration's signature and body before checking the
instance. A generic function that is never instantiated is still checked as a
template; operations that are not justified by its bounds are rejected at
declaration time.

The monomorphized name is an implementation detail. Programs MUST NOT depend on
its spelling.

### 5.6 Bounds

A type parameter may carry trait bounds, inline or in a `where` clause:

```kova
fn show[T: Named](x: &T) -> &str { return x.name() }
fn show2[T](x: &T) -> &str where T: Named { return x.name() }
```

The two spellings are one constraint list. A bound is satisfied when the
instantiated type implements the named trait, directly or through a supertrait
chain. Bounds on a function or method are checked when the function is
instantiated. A type parameter that is only used as an opaque value (passed to
another generic function, stored in a container) needs no bound.

A `where` clause may also contain a compile-time comparison (`where N > 0`).
Those predicates are parsed and checked as compile-time conditions; they do not
affect the runtime type.

Struct and enum instantiation bounds are parsed but not yet enforced by the
checker; chapter 11 records this gap. Conforming programs SHOULD still write the
bounds they require.

## 6. Trait objects

`dyn Trait` is a trait object: a 16-byte fat pointer `{ vtable, data }` that
dispatches the trait's methods dynamically. A value of a concrete type that
implements `Trait` can be coerced to `dyn Trait` (§8.3). A `dyn SubTrait` can be
upcast to `dyn SuperTrait` when `SubTrait` has `SuperTrait` in its supertrait
list.

A trait is **object-safe** when every method it declares is dispatchable through
a fixed vtable slot. In this version a trait is not object-safe if:

- it declares a method with its own type parameters (`E-TRAIT-OBJECT`), or
- it declares an associated type (`E-ASSOC-OBJECT`).

A trait with a default method body is rejected earlier (`E-TRAIT-DEFAULT`);
every method must be a signature and every impl must provide it (chapter 11).

The built-in callable traits `Fn`, `FnMut`, and `FnOnce` are object-safe by
construction. A `fn` value or a closure whose signature matches can be coerced
to the corresponding `dyn Fn...` type.

Method calls on `dyn Trait` use the vtable; method calls on a concrete type use
static dispatch. The two are observationally equivalent for a correct program.

## 7. Associated types

A trait may declare an associated type:

```kova
trait Iterator {
    type Item;
    fn next(&mut self) -> Option[Self::Item];
}
```

An impl supplies it exactly once:

```kova
impl Iterator for Counter {
    type Item = i32;
    fn next(&mut self) -> Option[i32] { ... }
}
```

A use of an associated type is a **projection**. The accepted spellings are:

- `Self::Item` inside the trait or an impl,
- `I::Item` where `I` is a type parameter in scope,
- `<T as Trait>::Item` when the trait must be named explicitly.

A trait may give a default (`type Item = i32`); an impl that omits the
associated type takes the default. An impl that supplies it twice is
`E-ASSOC-DUP`; an impl that omits a non-defaulted one is `E-ASSOC-MISSING`.

An unresolved projection has kind `TypeProjection` and no layout of its own.
Monomorphization replaces it with the concrete type selected by the impl
(`E-ASSOC-PROJECT` if no impl can be selected). A projection whose qualifier is
a `dyn Trait` is rejected because a trait object cannot name a concrete
associated type (`E-ASSOC-OBJECT`).

## 8. Type relations

### 8.1 Assignability

The **assignability** relation decides whether a value of type `S` may be used
where type `D` is declared, in a `let` annotation, an assignment, a call
argument, or a struct field initializer. The relation is:

1. `S` and `D` are the same type.
2. `S` is `Never`.
3. `S` and `D` are integer types of the same signedness and `size(S) <=
   size(D)` (widening). Same-width conversions between signed and unsigned
   types are **not** assignable.
4. `S` and `D` are the same built-in container kind and their arguments are
   **compatible** in the sense of §8.2. This covers `Vec`, `Slice`, `Array`,
   `Option`, `Result`, `HashMap`, `Set`, and tuples.
5. `S` is a closure and `D` is a `fn` type with an identical signature.
6. `D` is a slice and `S` is `&[T; N]` or `&Vec[T]` with a compatible element
   type.
7. `S` is a concrete type that implements the trait named by `D = dyn Trait`.
8. `S = dyn SubTrait` and `SubTrait` implements the trait named by `D = dyn
   SuperTrait`.
9. `S` is `char` and `D` is `i32`, or `S` is `i32` and `D` is `char`
   (representation identity).

Assignability does **not** include:

- `&str` to `String`, or `String` to `&str` (the coercion in §8.3 inserts the
  copy or view),
- float widening (`f32` to `f64`); only the declared-return boundary accepts it
  (§8.4),
- integer narrowing, or widening across signedness,
- `bool` to or from an integer,
- any pointer/reference reinterpretation beyond the slice rule above.

`String` and `&str` are treated as compatible inside a container argument by
§8.2, so `Vec[String]` and `Vec[&str]` are mutually assignable in the reference
implementation. That leniency is recorded in chapter 11 and SHOULD NOT be
relied on; use an explicit conversion.

### 8.2 Compatibility inside containers

For the structural cases in §8.1 rule 4, two argument types are **compatible**
when:

- they are identical,
- one is `String` and the other is `&str`,
- both are the same integer kind (for example both `i32`), or
- they are recursively compatible containers of the same kind.

Compatibility is deliberately weaker than identity: it exists so that the
checker can rebuild a container whose payload slot changed representation, not
to grant general coercions. A program that stores a `String` into a
`Vec[&str]` through this rule gets the container rebuilt; the resulting view is
only valid while the `String` is alive (chapter 07).

### 8.3 Coercions

A **coercion** is a representation change the checker inserts at a site that
declares a target type. Coercions are applied to:

- a `let` binding with a type annotation,
- an assignment,
- a call argument,
- a `return` value and a function's trailing expression,
- a struct field initializer and an enum payload slot,
- an array element when the array has a declared element type,
- an argument of a builtin container method that stores its argument in the
  element slot and therefore declares the element type: `push`, `contains` and
  `index_of` on `Vec[T]`. `v.push("lit")` on a `Vec[String]` coerces the
  `&str` literal exactly as a `let` binding of type `String` does.

A coercion is the only mechanism that changes representation. Nothing on the
store side adapts a value to its destination: the element slot of a
`Vec[String]` is a three-word `{ ptr, len, cap }` handle and the value stored
into it must already be one, so a program in which the coercion above were
skipped would store a two-word `&str` view into a three-word slot - invalid IR,
which `llc` rejects by name. That is worth knowing because the emitted `store`
instruction prints the *destination* type in both cases and therefore looks
identical either way; what tells them apart is the type the stored value's own
producing instruction declares (pinned in `pkg/e2e/ir_store_types.go` and the
`pkg/e2e` container tests, with the observable behaviour in
`tests/integration/test_vec_string_push_literal.kova` and
`tests/integration/test_vec_string_push_if_expr.kova`).

The accepted coercions are:

| Source | Target | Effect |
| --- | --- | --- |
| `&str` | `String` | copy the bytes into a new owned string |
| `String` | `&str` | view the owned buffer as `{ ptr, len }` |
| `&[T; N]` | `&[T]` | build the fat pointer with length `N` |
| `&Vec[T]` | `&[T]` | build the fat pointer from the vector's length |
| `Result[T, E]` | `Result[T', E']` | rebuild each payload slot if every slot is inner-coercible |
| `Option[T]` | `Option[T']` | rebuild the payload slot if it is inner-coercible |
| closure | `fn(...) -> R` | build a thunk when the signatures match |
| `fn` / closure | `dyn Fn(...)` / `FnMut` / `FnOnce` | build a callable vtable |
| concrete `T` | `dyn Trait` | build a vtable for `T`'s impl |
| `dyn Sub` | `dyn Super` | upcast the vtable |

A Result/Option payload slot is **inner-coercible** when it is identical, is
the unit placeholder of an unresolved constructor, is `&str`/`String`, or is a
recursively inner-coercible Result/Option. A slot that genuinely disagrees is
not coerced; the assignment then fails with `E-TYPE-014`.

A coercion produces a view, and a view does not keep its source alive: the
`String -> &str` conversion yields a pointer into the string's buffer, and the
program MUST keep a handle or the frame that holds the buffer alive for as long
as the view is used (chapter 07 §4.3).

### 8.4 Declared return boundaries

A `return` value, a function body's trailing expression, a match arm that
supplies the body's value, and a closure body with an annotated return type are
checked by a **return-boundary** rule that is more permissive than
assignability:

- an assignable value is accepted;
- an integer of any width or signedness is accepted and converted by the
  backend (`trunc`, `sext`, `zext`, or a no-op for a same-width signedness
  change);
- the `char`/`i32` pair is accepted as the representation identity;
- `f32 -> f64` is accepted and converted with `fpext`;
- `f64 -> f32` is **not** accepted (it rounds the value and must be written
  `x as f32`);
- an integer literal that the declared type cannot represent is
  `E-TYPE-001`, checked before the conversion rule;
- every other mismatch is `E-TYPE-015` (`cannot return X from a function
  declared to return Y`).

The integer leniency exists because `len` and indexing return `usize`
everywhere; a program that wants a specific width SHOULD write an explicit
`as` conversion rather than relying on the backend's truncation.

### 8.5 Explicit conversions with `as`

`expr as T` is an explicit conversion. The checker resolves `T`, gives the
expression type `T`, and validates the pair: a cast is accepted exactly when the
implementation converts it, and anything else is `E-TYPE-045`, reported once at
the cast, naming the source type, the target type and the set a cast accepts.

The accepted pairs are:

- number to number: every integer width, `char` and the floats `f16`, `f32`,
  `f64`, in any combination;
- address to address: `&T` to `*U`, `*T` to `&U`, `*T` to `*U`, and `&T` to
  `&U` (a bitcast, or no instruction when the pointee types already agree);
- address to integer and integer to address (`ptrtoint` / `inttoptr`), in
  either spelling of an address: `p as usize` and `r as usize` are both
  `ptrtoint`, and `0 as *u8` and `0 as &u8` are both `inttoptr`. A reference
  `&T` and a raw pointer `*T` are the same machine address and are emitted as
  the same pointer, so a cast treats them alike; only the rules of the language
  keep them apart, not the conversion matrix.

A `char` is a number for these purposes, not an address: `p as char` and
`c as *u8` are `E-TYPE-045` even though `p as i32` is accepted. A boolean, a
string (`&str`, `String`, a slice), the unit value, a function value, a closure,
a trait object, a future and any aggregate (`[T; N]`, `Vec<T>`, `Set<T>`,
`HashMap<K, V>`, a tuple, a struct, an enum, `Option<T>`, `Result<T, E>`) are
neither numbers nor addresses, so a cast from or to one of them is `E-TYPE-045`:
there is no run-time representation to convert, and passing the value through
unchanged is what made `"x" as char` and `() as char` compile into a store of
the wrong width or a read of an uninitialised slot. A cast whose operand or
target is a type parameter (or an unreduced associated type) is accepted, because
what it stands for is only known when the item is instantiated.

The backend implements these conversions as:

- integer to integer: `trunc` when narrowing, `sext`/`zext` when widening, and
  no instruction when the widths match (a same-width signedness change);
- integer to float: `sitofp`;
- float to integer: `fptosi` for a signed target, `fptoui` for an unsigned
  target;
- float to float: `fpext` when widening, `fptrunc` when narrowing;
- any other pair: no conversion exists, so the cast is rejected at check time
  (`E-TYPE-045`) and never reaches the backend.

`char` takes part in this matrix as the 32-bit integer that holds its code point,
in both directions: `65u8 as char`, `67i64 as char` and `(69.0 as f64) as char`
emit the same extension, truncation or float conversion an `i32` target would
(`zext i8 ... to i32`, `trunc i64 ... to i32`, `fptoui double ... to i32`), and
`c as i64`, `c as u8` and `c as f64` convert away from that width. A cast to
`char` therefore always ends in a 32-bit value, whatever width its operand had.

A float source is truncated toward zero, because that is what the conversion
instruction (`fptoui`, as `char` is unsigned at that width) does: `1.5 as char`
is U+0001 and `65.9 as char` is U+0041 (`'A'`), not the nearest code point.
There is no rounding and no range check. A negative or out-of-range float has no
defined result (`fptoui` outside its range is poison in LLVM), so a conforming
program MUST NOT cast a float outside `0 ..= 0x10FFFF` to `char`.

Because the checker validates the pair, a non-numeric `as` such as `1 as String`
is rejected (`E-TYPE-045`) rather than accepted with no defined semantics.

### 8.6 Literal typing

The type of a literal is chosen as follows.

**Integer literals.** An unsuffixed integer literal has type `i32` if its
magnitude fits in `i32`. If the position has a fixed target type and the
magnitude fits that type, the literal takes the target type instead. Otherwise
the literal is `i64` if it fits, and `u64` if it fits only in `u64`. A suffix
(`42u8`, `0xFFi64`) selects the type directly; an unknown suffix is
`E-TYPE-037`. A literal whose magnitude does not fit its selected target type
is `E-TYPE-001`. The magnitude is used for the check, so `-128i8` is accepted
and `128i8` is not.

**Float literals.** An unsuffixed float literal has type `f64`. The suffixes
`f32` and `f64` select the type; any other suffix (notably `f16` and `f128`,
which are type names rather than literal suffixes) is `E-TYPE-043` and the
literal keeps type `f64`, so the annotation or operand it is written beside is
not reported a second time.

**Other literals.** A character literal has type `char`; `true` and `false`
have type `bool`; a string literal has type `&str`; a byte string has type
`[u8; N]` where `N` is its byte length. A byte string is not text and is
rejected where a text type is required (`E-BYTES-TYPE`).

### 8.7 Common numeric type

A binary arithmetic or comparison operation on two numeric operands is computed
in an **operand type** chosen as follows:

1. If one operand is losslessly convertible to the other's type, that type is
   chosen (`i32` with `i64` gives `i64`; `f32` with `f64` gives `f64`).
2. Otherwise, if both operands are integer-like (an integer or `char`), the
   left operand's type is chosen and the right operand is converted to it.
   This is the long-standing fallback that makes `usize - 1` and `u32 + i64`
   work; it can truncate the right operand when the left type is narrower.
3. Otherwise there is no operand type and the operation is `E-TYPE-008`.

Lossless conversion is identity, same-signedness integer widening, and
`f32 -> f64`. In particular, `i32 + u32` and `u32 + i64` are accepted through
rule 2 and computed in the left operand's type, while `i32 + f64` and
`i32 + "x"` have no operand type and are rejected. A program that needs a
specific width SHOULD convert an operand explicitly rather than rely on the
fallback.

The result of an arithmetic or bitwise operation has the operand type. A
comparison produces `bool` but is performed in the operand type. Shifts use the
left operand's type for the result and require an integer right operand.

## 9. Layout

### 9.1 Primitive sizes

The sizes in the table in §2 are normative for the ABI of chapter 08. The
alignment of a primitive is its size, except that `bool` and `()` have
alignment 1.

### 9.2 Struct layout

A struct's fields are laid out in declaration order. Before each field, the
offset is rounded up to the field's alignment; the field is then placed at that
offset. The total size is rounded up to the struct's alignment, which is the
maximum field alignment (1 for an empty struct). There is no field reordering
and no user-controlled `repr`.

### 9.3 Enum layout

An enum is a 4-byte tag followed by a payload. The payload offset is rounded up
to the maximum payload alignment. The payload is large enough for the largest
variant, laid out like a struct of that variant's fields. The total size is
rounded up to the maximum alignment (at least 4). The tag value is the
variant's declaration index unless an explicit discriminant is written; the
checker uses the discriminant for exhaustiveness and for `match` lowering.

### 9.4 Container layout

- `Option[T]`: a 1-byte `is_some` flag, padding to `align(T)`, then a `T`.
- `Result[T, E]`: a 1-byte `is_ok` flag, padding to `align(T)`, a `T`, padding
  to `align(E)`, then an `E`.
- `Vec[T]`, `HashMap[K, V]`, `Set[T]`: 24 bytes, 8-byte aligned.
- slice, `Future[T]`, `dyn Trait`: 16 bytes, 8-byte aligned.
- closure: 16 bytes, 8-byte aligned.
- `String`: 24 bytes, 8-byte aligned.
- `&T`, `&mut T`, `*T`, `*mut T`, `fn(...)`: 8 bytes, 8-byte aligned.

The `Option` and `Result` layouts are not niche-optimized: an `Option[&T]` is
larger than a `&T`. Programs MUST NOT assume a particular padding byte value.

### 9.5 Static storage

A `static` is one address for the whole run, laid out exactly as chapter 05 §8
describes its value, so its type has to satisfy one property that no other
position requires: it must be **statically storable**. A type is statically
storable when it has a fixed layout and owns no heap value, and the property is
recursive over the type's structure:

- a primitive, `&str`, reference, raw pointer, function type or unit is statically
  storable;
- a struct or tuple is statically storable when **every** field is;
- an array or slice is statically storable when its element type is;
- `String`, `Vec`, `Set`, `HashMap`, a closure environment and a boxed
  `dyn Trait` are not, and neither is any aggregate that contains one.

The last clause is the one that is easy to get wrong. A global is an owner whose
scope never ends, so an owned handle reached through a struct field is never
released; refusing only the top-level type would let
`struct State { name: String }` through and leak the `String` for the life of the
process. The walk therefore descends into fields and elements, and a value that
fails it is reported where the static is declared (`E-CONST-UNSUPPORTED`), with
the fix a runtime actually uses: keep a raw pointer and allocate into it.

References and raw pointers stop the walk because they are addresses, not owners,
which is exactly the shape a runtime's own state takes:

```kova
struct GcState { head: *u8, live: i64, threshold: i64, tracing: bool }

static mut STATE: GcState = GcState { head: 0 as *u8, live: 0, threshold: 1024, tracing: false }
```

An aggregate literal is a legal initializer because it is itself a constant
expression: every field is one, recursively (chapter 05 §8). The recursion is over
the *same* rule the children obey - a field may be a literal, arithmetic, a
comparison or a shift over literals, a cast or negation of one, or a nested
aggregate - because one folder decides for both positions, so a field that a
`const` would accept cannot be refused here. A `String` field would make the
literal non-constant as well as the type unstorable, and both checks agree rather
than one masking the other.

## 10. Subtyping and variance

Kova has no general subtyping. The only subtyping-like relations are:

- `Never` is assignable to every type (a bottom type);
- `dyn SubTrait` upcasts to `dyn SuperTrait`;
- a concrete type coerces to `dyn Trait` when it implements the trait.

Generic types are invariant: `Vec[Sub]` is not assignable to `Vec[Super]`, and
there is no variance annotation. A program that needs a container of trait
objects writes `Vec[dyn Trait]` and coerces each element.

## 11. Type-level diagnostics

The principal type diagnostics are listed here; chapter 09 defines the complete
registry and the rendering format.

| Code | Meaning |
| --- | --- |
| `E-TYPE-001` | integer literal does not fit the target type |
| `E-TYPE-008` | no common numeric type for a binary operation |
| `E-TYPE-011` | explicit argument for an infer-only parameter |
| `E-TYPE-013` | dereference of a non-reference |
| `E-TYPE-014` | value is not assignable to the declared type |
| `E-TYPE-015` | value cannot be returned from the declared return type |
| `E-TYPE-025` | missing type argument for a generic parameter |
| `E-TYPE-034` | type parameter applied to type arguments |
| `E-TYPE-035` | undefined name used as a type or value |
| `E-TYPE-037` | unknown integer literal suffix |
| `E-TYPE-043` | unknown float literal suffix |
| `E-TYPE-039` | unknown type name |
| `E-GENERIC-ARITY` | wrong number of explicit generic arguments |
| `E-TRAIT-OBJECT` | trait is not object-safe |
| `E-ASSOC-MISSING` | impl omits a required associated type |
| `E-ASSOC-DUP` | impl binds an associated type twice |
| `E-ASSOC-UNKNOWN` | impl binds an associated type the trait does not declare |
| `E-ASSOC-BOUND` | associated type does not satisfy its declared bounds |
| `E-ASSOC-PROJECT` | projection cannot be reduced |
| `E-ASSOC-OBJECT` | trait object with an associated type |
| `E-WHERE-UNKNOWN` | bound names no declared trait |
| `E-WHERE-BOUND` | instantiation does not satisfy a bound |

## 12. Deviations and known limits

The following are properties of the reference implementation that a conforming
program must not depend on. Chapter 11 records them alongside the rest of the
implementation status.

1. **`i128`/`u128`** are recognized names but resolve to `()`.
2. **`f16`** is a type kind with a representation, but no literal suffix and no
   assignment from an `f64` literal; **`f128`** resolves to `()`.
3. **Reference assignability is not structural.** The checker accepts a value
   of any reference type where any other reference type is declared, including
   `&mut T -> &T` and `&T -> &mut T`, and including different element types.
   The intended rule is element identity plus mutability compatibility; the
   implementation does not enforce it. Programs MUST write the exact reference
   type they mean.
4. **Function-pointer assignability is not structural.** Any `fn` type is
   assignable to any other `fn` type in a `let` or assignment. Closure-to-`fn`
   coercions do check the signature. Programs SHOULD write the exact `fn` type.
5. **`as` is validated, not coerced.** A pair the backend has no conversion for
   is `E-TYPE-045` (§8.5), so a cast never reaches the backend unchanged.
   A cast between two identical aggregates is rejected too: the checker does not
   prove aggregate identity, so `s as S` is an error even though the value needs
   no conversion.
6. **`null` is parsed but unresolved.** There is no null value.
7. **Pointer dereference is checked loosely.** `*p` reads and `*p = v` stores at
   any depth (chapter 03 §4.5), but the checker does not prove that the address
   is valid or that the pointee is alive; `E-TYPE-013` covers only dereferencing
   a value that is neither a reference nor a pointer.
8. **Struct and enum bounds are not enforced at instantiation.** Function and
   method bounds are.
9. **Variadic type parameters have no variadic semantics.** `...T` is accepted
   but does not pack or repeat arguments.
10. **`String`/`&str` compatibility inside containers** is weaker than identity;
    a rebuilt container may hold a view whose lifetime is not tracked through
    the container.
11. **No `repr`, no lifetimes, no `?Sized`, no unsized types, no variance.**
12. **Default method bodies** in traits are rejected; every impl must supply
    every method.

## 13. Implementation evidence

- Type kinds, layouts, `String`, `CanBeLosslesslyConverted`, and
  `CommonNumericType`: `pkg/sema/types.go`.
- Primitive resolution, alias expansion, `dyn` resolution, projections, and
  generic argument defaults: `pkg/sema/checker_types.go`.
- Assignability, `tryCoerce`, `checkDeclaredReturn`, `boundaryValueConversion`,
  literal typing, and suffix handling: `pkg/sema/checker_exprs.go` and
  `pkg/sema/checker_helpers.go`.
- Container constructors and compatibility: `pkg/sema/checker_helpers.go`,
  `pkg/sema/checker_ctors.go`.
- Generic arity, inference, monomorphization, and const parameters:
  `pkg/sema/checker_generics.go`, `pkg/sema/checker_const_generics.go`.
- Bounds: `pkg/sema/checker_bounds.go`.
- Associated types: `pkg/sema/checker_assoc_types.go`.
- Trait object safety and impl conformance: `pkg/sema/checker_traitimpl.go`.
- Numeric conversion lowering: `pkg/codegen/llvm/emitter_expressions.go`
  (`numericConvert`).
- Executable evidence: `tests/integration/` and `tests/acceptance/`, including
  `test_assign_dyn_trait.kova`, the const-generics integration tests, and the
  type-coercion tests. The examples in this chapter were checked with the
  reference `./kova` binary during writing.
