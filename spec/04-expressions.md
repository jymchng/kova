# 04 — Expressions

This chapter defines the evaluation of Kova expressions: what each form means,
in what order its subexpressions are evaluated, and what type it produces.
Statements and patterns are in chapter 05; the grammar is in chapter 02.

The key words MUST, MUST NOT, SHOULD, SHOULD NOT, and MAY are used as described
in chapter 00.

## 1. Values, places, and evaluation order

An expression is evaluated to a **value**. Some expressions also denote a
**place** (a storage location that can be assigned to or borrowed): a local
binding, a field projection, an index, a dereference. Assignment and borrowing
require a place (chapter 05).

Unless a construct says otherwise, subexpressions are evaluated **left to
right**:

- binary operands: left, then right;
- call arguments: source order (positional first, then named in written order);
- method calls: receiver first, then arguments;
- struct literals: fields in written order;
- array literals: elements in written order;
- `if`: condition first, then the selected branch;
- `match`: scrutinee first, then arms in source order until one matches;
- `for`: the domain once, then the body once per iteration;
- `try`: the body, then the selected catch or the finally block.

There is no short-circuit evaluation in this version: `a && b` and `a || b`
evaluate both operands, then combine them with a bitwise `and`/`or` on their
boolean representation. A program that relies on the right operand being
skipped MUST write an `if` instead (chapter 11).

## 2. Literals

A literal is a constant value written in source. Its type is determined by its
spelling and by the surrounding context (chapter 03 §8.6):

| Literal | Type |
| --- | --- |
| `123`, `0xFF`, `0b1010`, `0o17` | integer, default `i32` |
| `1.5`, `1e10` | float, default `f64` |
| `'a'`, `'\n'`, `'\u{1F600}'` | `char` |
| `"text"` | `&str` |
| `r"raw"`, `r#"raw"#` | `&str` |
| `b"bytes"`, `br"raw bytes"` | `[u8; N]` |
| `f"value = {x}"` | `String` |
| `true`, `false` | `bool` |
| `()` | `()` |

An f-string is evaluated by expanding each interpolation hole to a value,
formatting it, and concatenating the parts into a new `String` (chapter 01
§9). A byte string is an array of bytes, not text; using it where a text type
is required is `E-BYTES-TYPE`.

## 3. Paths and names

A path expression names a local, a parameter, a constant, a function, a type, a
module, or an enum variant. A path is resolved by the rules of chapter 06. A
path that names a function or a constant is a value; a path that names a type
is not.

`Self` inside an `impl` denotes the owner type. `Self { ... }` constructs it;
`Self::name` names an associated item. `Self` outside an `impl` is an error.

A bare variant name (`Some`, `None`, `Ok`, `Err`, or a user enum variant) is
resolved as a variant test or constructor, not as a binding, when the expected
type is the corresponding enum (chapter 05 §6).

## 4. Operators

The precedence and associativity of operators are defined in chapter 02 §17.
This section defines their meaning.

### 4.1 Unary operators

| Form | Meaning |
| --- | --- |
| `-e` | arithmetic negation of a numeric value |
| `!e` | logical negation of a `bool`, or bitwise complement of an integer |
| `&e` | shared borrow of a place |
| `&mut e` | mutable borrow of a place |
| `*e` | dereference of a reference |
| `move` | capture mode on a closure (not a value operator) |
| `await e` | await a `Future` (prefix spelling) |

`-e` produces the same type as `e` for an integer or float. The result of
negating the minimum signed value is the same bit pattern (two's complement);
there is no overflow trap.

`!e` produces `bool` when `e` is `bool`, and the same integer type when `e` is
an integer. Applying `!` to any other type is not defined; the checker currently
passes the operand through and the backend emits a bitwise complement of its
representation (chapter 11).

`*e` requires `e` to be a reference (`&T` or `&mut T`) and produces `T`. A raw
pointer cannot be dereferenced in this version (`E-TYPE-013`).

### 4.2 Arithmetic

The operators are `+`, `-`, `*`, `/`, and `%`. They require numeric operands
(integer or float) and are computed in the **operand type** of chapter 03 §8.7.
The result has that type.

- Integer `+`, `-`, `*` wrap modulo 2^N for unsigned types and use the
  backend's two's-complement behavior for signed types. There is no overflow
  trap.
- Integer `/` is `sdiv` for signed types and `udiv` for unsigned types;
  `%` is `srem`/`urem`. Division by zero and signed division overflow are
  undefined behavior at the LLVM level; a conforming program MUST NOT divide by
  zero.
- Float arithmetic follows IEEE-754. Division by zero produces infinity or
  `NaN`, not a trap.
- `%` is not defined for floats in this version; the checker accepts the
  operand types but the backend has no float remainder instruction.

`+` is overloaded for strings: if both operands are strings (`&str` or
`String`), it concatenates them and produces a new `String`. A string mixed with
a number is `E-TYPE-009`; a non-`+` arithmetic operator on a string is
`E-TYPE-007`.

### 4.3 Bitwise and shift operators

`&`, `|`, and `^` require integer operands and produce the operand type. They
are not defined for floats, strings, or `bool` (although the checker does not
always reject those; see chapter 11).

`<<` and `>>` require an integer left operand and an integer right operand. The
result has the left operand's type. `>>` is arithmetic (`ashr`) for signed left
operands and logical (`lshr`) for unsigned ones. The shift count is not masked
and is not checked; a count greater than or equal to the bit width is undefined
behavior at the LLVM level.

### 4.4 Comparison

`==`, `!=`, `<`, `>`, `<=`, and `>=` produce `bool`. The accepted operand pairs
are:

- two integer operands (computed in the operand type),
- two float operands,
- two `char` operands, or `char` with an integer,
- two `bool` operands for `==` and `!=`,
- two strings for all six operators (byte-wise lexicographic order).

Two structs, two enums, a struct and anything else, or a `bool` with `<` are not
comparable (`E-TYPE-012`). There is no structural equality for user types.

Comparison is not chained specially: `a < b < c` parses as `(a < b) < c` and is
rejected because `bool` is not comparable with the operand type.

### 4.5 Logical operators

`&&` and `||` are defined on `bool` and produce `bool`. They do **not**
short-circuit: both operands are evaluated, then combined with `and`/`or`. The
checker currently does not reject non-`bool` operands; conforming programs MUST
use `bool` operands (chapter 11).

### 4.6 Ranges

A range expression is `lo..hi`, `lo..=hi`, `lo..hi..step`, or an open form with
a missing bound. A range is **not** a first-class value: writing one where a
value is required is `E-TYPE-005`. It is accepted only:

- as the domain of a `for` loop (`for i in 0..n`),
- as the suffix of a slice (`xs[lo..hi]`),
- as the domain of a `comptime for`.

The start, end, and step are ordinary runtime expressions, evaluated once
before the loop starts. The loop variable takes their common numeric type. A
literal step MUST be positive; a computed step is checked at run time and a
non-positive step panics (`E-SLICE-STEP` for a literal, a runtime panic for a
computed one).

### 4.7 Casts

`e as T` is an explicit conversion. The result has type `T`. A cast is valid
exactly when the implementation has a conversion for the pair: a number to a
number (every integer width, `char` and `f16`/`f32`/`f64`), an address (`&T`,
`*T`) to an address, or an address to and from an integer. Everything else —
`"x" as char`, `true as char`, `1 as String`, `() as u8` — is `E-TYPE-045`,
reported once at the cast; chapter 03 §8.5 has the full matrix and the
float-truncation rule.

## 5. Calls

### 5.1 Direct calls

A call is `callee(args)`. The callee may be a function path, a method, a
function-typed value, a closure, or a constructor. Arguments are comma-separated
expressions; a trailing comma is accepted.

A function call is checked against the callee's parameter list:

- every required parameter MUST be supplied exactly once;
- positional arguments MUST precede named arguments;
- an unknown named argument is `E-CALL-*`;
- a missing required argument is `E-CALL-094`;
- a duplicate argument is `E-CALL-069`;
- a positional argument after a named one is an error.

A parameter with a default may be omitted. Defaults are evaluated at the call
site, after the explicit arguments, in parameter declaration order. A default
may refer to earlier parameters; the reference is substituted with the actual
argument expression. A default MUST have the parameter's type (`E-CALL-120`).
Defaults are not part of the callee's ABI.

Named arguments work for free functions, methods, associated functions, and
generic functions. The parameter name is part of the practical public API.

### 5.2 Method calls

`recv.method(args)` looks up `method` on the receiver's type (after looking
through references), then on its inherent impls and trait impls. The receiver is
passed according to the method's declared receiver:

- `self` takes the receiver by value (a move unless the type is Copy);
- `&self` borrows it shared;
- `&mut self` borrows it mutably.

The receiver is evaluated before the arguments. A method call with explicit
generic arguments writes them **after** the argument list:
`recv.method(args)::[T]`. The spelling `recv.method[T](args)` is parsed as an
index followed by a call and is not a method turbofish.

An associated function is called through the type: `Type::new(args)`,
`Vec::new[i32]()`. It has no receiver, so a `.` after the type is neither a
field access nor a method call (§6.1): a type name is not a value. An associated
item MUST be reached with `::`, and the dot spelling is rejected with one
`E-TYPE-046` reported at the type name, naming the member and the spelling to
use — `` `Vec` is a type, not a value: `Vec.new` is not a field access - an
associated item is reached with `::`, so write `Vec::new` ``. The called
spelling (`Vec.len()`, `Vec.new()`) gets the parallel sentence — "is not a
method call" — because a bracket-free call parses as a method call; the code,
the position and the rule are the same, and exactly one finding is reported
(the receiver is not checked again, so no `E-TYPE-035` or `E-CALL-109` follows
it). Associated constants follow the same spelling (`i64::MAX`, `i32::MIN`,
chapter 05 §7.2), as does an associated type named through its owner
(`Self::Item`, chapter 05 §5).

The rule is about the name being a *type*, not about the member, so it never
outranks a value: a local, static, function or constant spelled like a type (a
local `let Vec = S { n: 1 };` followed by `Vec.n`) makes the dot an ordinary
field access on that value, exactly as it would for any other name.

### 5.3 Callable values

A value of function type (`fn(...) -> R`), closure type, or `dyn Fn...` type can
be called with `f(args)`. The call is indirect. The callee expression may be any
expression, not only a local binding: `pick()(41)` calls the function returned by
`pick`. A call through a value checks the argument types against the callable's
signature and produces its return type.

### 5.4 Generic arguments

A generic function is instantiated explicitly with a turbofish after its path:
`identity[i32](1)`. Type arguments and const value arguments are written in the
same bracket list, in declaration order. A generic function may also infer its
arguments from the call; an argument that cannot be inferred and has no default
is `E-GENERIC-ARITY`. An infer-only parameter never occupies a turbofish slot;
supplying it is `E-TYPE-011`.

A generic enum constructor carries its arguments on the enum or the variant:
`Maybe[i32]::Just(21)`, `Maybe::Just[i32](21)`, `Maybe::Nothing[i32]`.

### 5.5 Built-in calls

The compiler recognizes a small set of built-in functions and methods. They are
documented in chapter 10; the expression-level rules are:

- `println(args...)` and `print(args...)` write to standard output and return
  `()`;
- `len(x)` returns `usize` for a string, array, slice, `Vec`, `HashMap`, or
  `Set`;
- `panic(msg)` returns `Never` and aborts;
- `assert(cond)` and `debug_assert(cond)` require `bool`;
- `exit(code)` returns `Never`;
- `arg_count()` returns `usize` and `arg(i)` returns `String`: the program's
  command-line arguments, with the program's own name at index 0 and `""` for an
  out-of-range index (chapter 08 §5.2);
- `block_on(future)`, `spawn(future)`, and `make_future(value)` are the async
  builtins of §9;
- `Some`, `None`, `Ok`, and `Err` are constructors, not ordinary functions.

A built-in may be shadowed by a user declaration of the same name only where
the resolver allows it; chapter 10 states the exact rule.

## 6. Field, tuple, index, and slice access

### 6.1 Field access

`recv.field` reads a struct field. The receiver may be a value or a reference;
a reference is looked through one level per reference. The result is a place if
the receiver is a place and the field is accessible, otherwise a value.

A tuple element is accessed with a decimal index: `t.0`, `t.1`. The lexer scans
`0.0` as one float literal; the parser splits a float of the exact form
`digits.digits` into two tuple indexes, so `t.0.0` means `(t.0).0`.

A field that does not exist is `E-CALL-096`. A private field accessed from
another module is `E-USE-PRIVATE`.

### 6.2 Indexing

`recv[i]` indexes an array, a slice, or a string. The index MUST be an integer
(`E-CALL-091`); it is widened to the pointer-index type by the backend.

- An array or slice index produces the element type.
- A string index produces `char`: it reads the **byte** at that offset, widened
  to `char`. It is not a Unicode scalar iteration; on a multibyte string the
  byte may be a continuation byte. Use `chars()` to iterate scalars.
- A `Vec` cannot be indexed directly (`E-CALL-077`). Take a view first:
  `v[..][i]`.

Array and slice indexing is bounds-checked at run time for strings; array and
slice indexing keep the lowering described in chapter 08. A string index at or
past its byte length panics.

### 6.3 Slicing

`recv[range]` produces a slice view (`&[T]` or `&mut [T]`) or a `&str` for a
string receiver. The accepted forms are:

| Form | Meaning |
| --- | --- |
| `xs[lo..hi]` | elements `lo` through `hi-1` |
| `xs[lo..=hi]` | elements `lo` through `hi` |
| `xs[lo..]` | from `lo` to the end |
| `xs[..hi]` | from the start through `hi-1` |
| `xs[..=hi]` | from the start through `hi` |
| `xs[..]` | the whole sequence |
| `xs[lo..hi..step]` | parsed, but `step` MUST be `1` (`E-SLICE-STEP`) |

The receiver may be an array, a slice, a `Vec`, or a string. A reference is
looked through. Slicing a string uses **byte** offsets and the result MUST be
valid UTF-8; a cut inside a code point is rejected at compile time for a literal
and panics at run time otherwise (`E-SLICE-UTF8`). Both bounds are checked; a
negative literal bound is `E-SLICE-BOUND`, a descending pair is
`E-SLICE-ORDER`, and an out-of-range literal bound is `E-SLICE-BOUND`.

The result of slicing a `Vec` is a view of the elements that exist, not of its
spare capacity. The result of slicing a string is `&str`.

## 7. Control-flow expressions

### 7.1 Blocks

A block `{ ... }` is an expression. It introduces a new scope, evaluates its
statements in order, and yields the value of its final expression statement when
that statement has no semicolon. Otherwise it yields `()`. A trailing `if`,
`match`, `for`, or nested block delivers its value; a trailing `let`, `return`,
`break`, `continue`, `while`, or `loop` does not.

A block used as a statement discards its value. A block may appear anywhere an
expression is expected.

### 7.2 `if` and `if let`

`if cond { ... } else { ... }` evaluates `cond`, which MUST be `bool`
(`E-TYPE-021`), then evaluates the selected branch. Both branches are checked
against a common type; a mismatch is `E-TYPE-023`. A branch of type `Never`
unifies with the other branch.

Without an `else`, the `if` has type `()`, even if the then-branch produces a
value; the value is discarded. An `if` used where a value is required therefore
needs both branches to produce one.

`if let pattern = scrutinee { ... }` is sugar for a `match` with a wildcard
failure arm (chapter 05 §7). It desugars at parse time, so its scoping and
lowering are the match's. An `if let` used as a value needs an `else`.

### 7.3 `match`

`match scrutinee { arms }` evaluates the scrutinee once, then tries arms in
source order. For each arm:

1. the pattern is matched against the scrutinee;
2. if it matches, its bindings are introduced and the guard (if any) is
   evaluated;
3. if the guard is true (or absent), the arm body is evaluated and its value is
   the match's value;
4. otherwise the next arm is tried.

A guard MUST be `bool` (`E-MATCH-004`). A guard is evaluated after the pattern
matched and may read the pattern's bindings. A guard that is false skips the arm
and does not make later arms unreachable.

All arm bodies are checked against a common type; a mismatch is `E-MATCH-001`.
An arm of type `Never` unifies with the others. A `match` in statement position
discards its value.

A `match` over an enum, `Option`, or `Result` MUST cover every variant unless an
arm is irrefutable (`_`, a binding, or a nested irrefutable pattern); a missing
variant is `E-MATCH-*` and names the missing variants.

Coverage is judged on the **patterns**, not only on the variant names. An arm
whose payload pattern is refutable covers only the payloads that pattern matches,
so a variant is covered when one arm's payload pattern is irrefutable for it or
when the arms together cover every sub-variant of an enumerable payload. This
applies recursively: over `Option[Option[i32]]`, `Some(Some(v))` with `None`
leaves `Some(None)` uncovered, and the diagnostic names it:

```kova
fn unwrap_twice(o: Option[Option[i32]]) -> i32 {
    match o {
        Some(Some(v)) => return v,      // error[E-MATCH-003]: non-exhaustive match
        None => return 0 - 1,           // on Option: missing variant `Some(None)`
    }
}
```

Coverage recursion stops at payloads that are not enumerable (an integer, a
string, a struct): a literal pattern there (`Some(0)`) is judged at the
constructor level, exactly like a `match` over an integer is, because deciding
whether a set of literals covers a type is not something this compiler does. A
`match` over a type without a finite variant set is not required to be
exhaustive; if no arm matches at run time, the program panics with a
non-exhaustive-match message. Unreachable arms produce warnings.

`match` is an expression and a statement; the same node serves both positions.

### 7.4 `for`

`for pattern in domain { body }` evaluates the domain once and the body once per
iteration. The accepted domains are:

- an array, walked by its static length;
- a slice or a `Vec`, walked by its length;
- a string, walked by UTF-8 scalar values (`char`);
- a numeric range (`lo..hi`, `lo..=hi`, `lo..hi..step`), lowered to an
  induction variable.

A domain of any other type is not iterable. In **statement** position a
non-iterable domain silently runs zero times; in **expression** position it is
`E-CALL-079`.

In expression position the loop collects one element per iteration into a
`Vec<T>`; the body's trailing value is the element. `continue` skips that
iteration's element; `break` stops collecting. `break` carries no value in this
version (`E-EXPR-BREAK`). A loop that runs zero times collects an empty
`Vec<T>`.

A `for` in statement position discards the body's values and allocates nothing
for a collection.

### 7.5 `while` and `loop`

`while cond { ... }` evaluates `cond` before each iteration; it MUST be `bool`.
`loop { ... }` repeats until a `break` or `return` exits it.

Neither `while` nor `loop` is a value-producing expression: using one where a
value is required is `E-EXPR-EMPTY`. `break` and `continue` are statements and
carry no values.

### 7.6 `try` and `catch`

`try` is both an expression and a statement. Its forms are:

| Form | Meaning |
| --- | --- |
| `try { ... } catch e: E { ... }` | body value, or catch value when a `?` in the body fails with `E` |
| `try { ... } catch _: E { ... }` | same, discarding the error |
| `try { ... } catch a: E1 { ... } catch b: E2 { ... }` | clauses tried in source order |
| `try { ... } finally { ... }` | no recovery; the error still propagates, cleanup always runs |
| `try { ... } catch e: E { ... } finally { ... }` | both |

A `try` with neither `catch` nor `finally` is `E-PARSE-006`.

A catch clause's type is mandatory. Dispatch is **static**: each `?` site in the
body has a known error type, and the compiler branches to the clause whose type
matches that site. There is no run-time type tag and no exception unwinding.
Clauses are checked in source order; a clause whose type cannot occur in the
body is `E-TRY-TYPE`; a clause already covered by an earlier one is
`E-TRY-UNREACH`; a body with no `?` produces `W-TRY-NOERR`.

Catch bodies are checked outside the try region, so an error raised while
handling one propagates outwards rather than to a sibling clause. An error that
no clause names propagates to the caller, so the enclosing function may still be
declared `Result<_, E2>`.

`finally` runs on every exit from the try region, exactly once: normal
completion, a handled error, an unhandled error, `return`, `break`, and
`continue`. Nested regions run their cleanups innermost first. A `finally` block
MUST NOT `return`, `break`, or `continue`, and MUST yield `()`; otherwise it is
`E-TRY-FINALLY`.

### 7.7 `with`

`with` is a statement, not an expression. It binds one or more resources and
releases them when the block exits:

<!-- kova:program -->
<!-- kova:output
use 1
release 1
after
-->
```kova
use std::context

struct Session { id: i32 }

impl ContextManager for Session {
    fn close(self) { println(f"release {self.id}") }
}

fn main() {
    with s = Session { id: 1 } {
        println(f"use {s.id}")
    }
    println("after")
}
```

The resource type MUST implement `ContextManager` from `std::context`, whose
`close(self)` method is called on release (`E-WITH-TRAIT`). The binding is
`name = expr` or `mut name = expr`; `_` is rejected (`E-WITH-PARSE`). Several
bindings are released right to left; nested blocks release inner before outer.
The release runs on every exit edge exactly once (normal completion, `return`,
`?`, `break`, `continue`). The resource may not escape the block: returning it
or storing it into an outer binding is `E-WITH-ESCAPE`. `async with` is
`E-WITH-ASYNC`. An unused binding produces `W-WITH-UNUSED`.

`with` lowers to the same branch-based `finally` machinery as `try`; it uses no
stack unwinding and no heap allocation for the guard.

## 8. Construction

### 8.1 Struct literals

`Name { field: expr, ... }` constructs a struct. The alternate separator `:=`
is accepted. The shorthand `Name { x, y }` is not accepted; write `Name { x: x,
y: y }`.

Every field MUST be bound exactly once unless it declares a default. An omitted
field with a default takes the default, evaluated at the construction site. A
missing field without a default is `E-ARCH-MISSING`; a duplicate is
`E-ARCH-FIELD`; an unknown field is `E-CALL-095`; a default of the wrong type is
`E-ARCH-DEFAULT`.

A generic struct literal may carry a turbofish before the brace:
`Box[i32] { value: 1 }`. Inside an `impl`, `Self { ... }` constructs the owner
type and takes no turbofish.

### 8.2 Enum construction

`Enum::Variant` constructs a unit variant. `Enum::Variant(args)` constructs a
tuple variant. `Enum::Variant { field: expr }` constructs a struct variant.
Payload arity is checked exactly. A generic enum needs its type arguments on the
enum or the variant (`Maybe[i32]::Just(21)`, `Maybe::Just[i32](21)`); the bare
spelling is an error even when the surrounding annotation names the type.

### 8.3 Array literals

An array literal is one of:

- `[e1, e2, ...]` — elements in order;
- `[value; count]` — `count` copies of `value`;
- `[expr for pattern in domain ...]` — a comprehension (§8.4).

The empty literal `[]` is not accepted by the parser. The element type of a
comma-separated literal is inferred from its elements; all elements MUST have a
common type (`E-CALL-111`). An unsuffixed integer element takes the array's
element type when the surrounding annotation supplies one. The elements of a
nested literal MUST also agree on their length, because an array's length is part
of its type (`E-CALL-121`): `[[1, 2], [3]]` is rejected, naming the two lengths,
instead of being typed `[[i32; 2]; 2]` and failing in the backend. The literal's
length MUST equal the length of a declared array type, in a `let`, an assignment,
a `return`, a field initializer or a call argument (`E-TYPE-014`,
`E-CALL-112`); a length that is still an unbound const generic (`[T; N]` before
inference) is a wildcard. An array whose element types differ only in length is
reported the same way wherever one array is assigned to another (`[i32; 3]` to
`[i32; 2]`, inside a `Vec` as well).

The repeat form requires `count` to be a non-negative integer constant
expression: a literal, a named `const`, or arithmetic or a shift over those,
folded by the same evaluator a `const` initializer uses (chapter 05 §7.1), so
`[0; 4 + 4]` and `const N: i32 = 8; [0; N]` size the array identically. A
variable or a call has no value the checker can know, and is `E-CALL-071`; a
negative count is `E-CALL-072` and the maximum is 2^20 (`E-CALL-070`).

### 8.4 Comprehensions

A comprehension is a `for` loop that collects. It has four spellings, and the
bracket decides the collection the result is:

| Spelling | Type | Semantics |
| -------- | ---- | --------- |
| `[expr for p in d ...]` | `Vec<T>` | every surviving combination appends `expr` |
| `{expr for p in d ...}` | `Set<T>` | every surviving combination inserts `expr`; a value already present is not stored twice |
| `{key: value for p in d ...}` | `HashMap<K, V>` | every surviving combination inserts the entry; a repeated key keeps the last write |
| `(expr for p in anArray)` | an N-tuple | field `i` receives `expr` on iteration `i` |

Clauses are processed left to right; each `for` introduces its pattern bindings
for the clauses and filters to its right, and each `if` filters the current
element. The head expression is evaluated once per surviving combination.
Multiple `for` clauses nest like nested loops.

The result type follows from the bracket: `T` is the head expression's type for a
list or a set, `K` and `V` are the key and value expressions' types for a map, and
a tuple's field type is the head expression's type for every field. A filter MUST
be `bool`. A non-iterable domain is `E-CALL-079`, as are the three shapes that
have no fixed arity to build: a tuple comprehension with more than one clause,
with a filter, or over a source whose length is not in its type (a `Vec`, a slice
or a string). A comprehension whose result does not match the destination
annotation is the ordinary assignment error (`E-TYPE-014`).

## 9. Closures

### 9.1 Syntax and type

A closure is `|params| body`, `|| body`, or `move |params| body`, optionally
with `-> T` before the body. `async |params| body` and `async || body` are
async closures.

A closure has an anonymous closure type. Its parameters may be annotated; an
unannotated parameter takes its type from the expected function type at the
coercion site. Its return type is the annotation if written, otherwise the
body's value type; a block body with `return` statements infers the return type
from the first returned value and checks the rest against it.

A `return` inside a closure returns from the closure, not from the enclosing
function. An annotated closure checks its returned values with the same
return-boundary rule as a named function (chapter 03 §8.4), naming the closure
in the diagnostic.

### 9.2 Captures

A closure that references a local from the enclosing scope captures it:

- without `move`, by reference (the environment stores the variable's address,
  so a write through the closure is a write to the variable);
- with `move`, by value (the environment stores a copy of the value, and the
  original binding stays usable).

A capture is not an ownership event: `move` describes where the capture is
stored, and nothing becomes unusable afterwards. A by-reference capture has to
stay valid after the frame returns, so the captured local is moved from the stack
onto the managed heap when the first closure that references it is created
(chapter 07 §5.1).

The capture environment is a GC-allocated anonymous struct; the closure value is
`{ fn_ptr, env_ptr }`. A by-reference capture stores a pointer to the captured
variable, and the variable has to survive the frame: when the first closure that
captures a local by reference is created, the local is moved from the stack onto
the managed heap and the environment stores the cell's address (chapter 07 §5.1).
A closure that leaves the frame therefore reads live storage, and no program has
to be rejected for it — `fn make() -> dyn Fn() -> i32 { let x = 5; return || x }`
prints 5.

### 9.3 Callable coercions

A closure can be coerced to a `fn` pointer when the signatures match, and to
`dyn Fn(...)`, `dyn FnMut(...)`, or `dyn FnOnce(...)` when the signatures
match. A capturing closure coerced to `fn` uses a per-site global pair and a
thunk; the v1 implementation has one global slot per coercion site, so two
returned closures from the same site overwrite each other (chapter 11). Use
`dyn Fn` for per-instance correctness.

## 10. Async and await

An `async fn` call produces a `Future[T]` and the body runs when the future is
polled. `await` drives a future to completion; it is written prefix (`await
f()`) or postfix (`f().await`), and both spellings produce the same node.
Postfix `.await` binds like a field access and chains.

`await` is permitted only in an `async fn` or an `async` closure. Anywhere else
it is `E-ASYNC-CTX`. Its operand MUST have type `Future[T]`; awaiting a plain
value is `E-ASYNC-TYPE`. The result is `T`.

An `async fn` whose body contains no real `await` of a `Future` is
**sync-downgraded**: it returns `T` directly, not `Future[T]`. Awaiting such a
call is `E-ASYNC-TYPE`, and `block_on` on it is `E-CALL-075`. Call it directly.

The async builtins are:

| Builtin | Type | Meaning |
| --- | --- | --- |
| `block_on(fut)` | `Future[T] -> T` | drive to completion synchronously |
| `spawn(fut)` | `Future[T] -> ()` | schedule (v1 runs synchronously) |
| `make_future(v)` | `T -> Future[T]` | wrap a ready value |

The lowering is described in chapter 08. In v1 no future ever answers
`Pending`; the suspension path is present but unreachable.

## 11. The `?` operator

`expr?` requires `expr` to have type `Result[T, E]`. Its value is `T` on `Ok`.
On `Err(e)`, it returns early from the enclosing function with an error value
converted to the function's declared error type `E2`.

The enclosing function MUST return `Result<_, E2>` (`E-TYPE-003`). The operand
MUST be a `Result` (`E-TYPE-002`); `Option` is not accepted. When `E` differs
from `E2`, the error is converted by:

1. the built-in coercions (`&str` to `String`, including inside nested
   `Result`/`Option` payloads), then
2. a user-declared `impl From[E] for E2` conversion.

If neither applies, the `?` site is `E-CONV-002`; an ambiguous conversion is
`E-CONV-001`.

Inside a `try` block, a `?` whose error type matches a catch clause transfers to
that clause instead of leaving the function. This makes a handled `?` legal in a
function that does not itself return `Result`. An error no clause matches
propagates out of the function as above.

## 12. Diagnostics

The principal expression diagnostics are:

| Code | Meaning |
| --- | --- |
| `E-TYPE-002` | `?` operand is not a `Result` |
| `E-TYPE-003` | `?` used in a function that does not return `Result` |
| `E-TYPE-005` | range used as a value |
| `E-TYPE-007` | invalid operator for a string |
| `E-TYPE-008` | no common operand type |
| `E-TYPE-009` | string mixed with a number in arithmetic |
| `E-TYPE-010` | `+` on a string and a non-string |
| `E-TYPE-012` | operands are not comparable |
| `E-TYPE-021` | `if`/`while` condition is not `bool` |
| `E-TYPE-023` | `if` branches have mismatched types |
| `E-TYPE-046` | a type name is not a value: an associated item is reached with `::`, not `.` |
| `E-MATCH-001` | match arm result type mismatch |
| `E-MATCH-004` | match guard is not `bool` |
| `E-EXPR-EMPTY` | `while`/`loop`/valueless `for` used as a value |
| `E-EXPR-BREAK` | `break` carries a value |
| `E-CALL-070` | array repeat count too large |
| `E-CALL-071` | array repeat count is not an integer literal |
| `E-CALL-072` | array repeat count is negative |
| `E-CALL-077` | receiver cannot be indexed or sliced |
| `E-CALL-079` | `for` expression domain is not iterable |
| `E-CALL-091` | index is not an integer |
| `E-CALL-094` | missing required argument |
| `E-CALL-095` | unknown struct field |
| `E-CALL-096` | unknown field or method |
| `E-CALL-111` | array literal element type mismatch |
| `E-CALL-120` | default argument has the wrong type |
| `E-CALL-121` | array literal elements disagree on length |
| `E-SLICE-BOUND` | slice bound is invalid |
| `E-SLICE-ORDER` | slice bounds descend |
| `E-SLICE-STEP` | slice or loop step is invalid |
| `E-SLICE-UTF8` | string slice cuts a code point |
| `E-TRY-TYPE` | catch type cannot occur |
| `E-TRY-UNREACH` | catch clause is unreachable |
| `E-TRY-FINALLY` | `finally` completes abnormally or yields a value |
| `E-WITH-TRAIT` | resource does not implement `ContextManager` |
| `E-WITH-ESCAPE` | resource escapes the `with` block |
| `E-WITH-PARSE` | malformed `with` binding |
| `E-WITH-ASYNC` | `async with` is not supported |
| `E-ASYNC-CTX` | `await` outside an async context |
| `E-ASYNC-TYPE` | `await` operand is not a future |
| `E-CONV-001` | ambiguous `?` error conversion |
| `E-CONV-002` | no `?` error conversion |

## 13. Deviations and known limits

1. **`&&` and `||` do not short-circuit**, and the checker does not enforce
   `bool` operands.
2. **Unary `-` and `!` do not validate their operand types.** `-true` is
   accepted; `!5` is a bitwise complement.
3. **`Vec` cannot be indexed directly**; `v[i]` is `E-CALL-077`, and `v[..][i]`
   is the spelling.
4. **`?` accepts only `Result`, not `Option`.**
5. **`break` never carries a value.**
6. **`try` catch dispatch is static by error type**, not a run-time exception
   mechanism.
7. **`with` is a statement**, not an expression.
8. **Capturing closure to `fn` uses one global slot per coercion site**, so
   multiple returned closures from the same site share the latest environment.
9. **Closure escape is diagnosed only at `return`**, and not through containers
    or globals.
10. **Async futures never answer `Pending`**; the resume path is present but
    unreachable. A no-await async fn is sync-downgraded to return `T`.
11. **No structural equality** for structs or enums; `==` is not defined for
    them.
12. **Integer overflow and division by zero are not trapped**; division by zero
    is undefined behavior at the LLVM level.
13. **`as` rejects a pair with no conversion** (`E-TYPE-045`); a cast between
    two identical aggregates is rejected along with the rest, because aggregate
    identity is not proved.

## 14. Implementation evidence

- Binary and unary typing: `pkg/sema/checker_exprs.go` `checkBinary`,
  `checkUnary`, `checkStringBinary`, `checkBinaryOperands`.
- Calls, named arguments, defaults, and method calls:
  `pkg/sema/checker_calls.go`, `pkg/parser/parser_expressions.go`.
- Indexing and slicing: `pkg/sema/checker_calls.go` `checkIndex`;
  `pkg/sema/checker_slices.go` `checkSlice`.
- Control-flow expressions: `pkg/sema/checker_exprs.go`, `checker_ifs.go`,
  `checker_match_arms.go`, `checker_for_expr_test.go`.
- `?`, `try`, and `with`: `pkg/sema/checker_from.go`,
  `pkg/sema/checker_try_test.go`, `pkg/parser/parser_try.go`,
  `pkg/parser/parser_with.go`.
- Closures: `pkg/sema/checker_exprs.go` closure paths,
  `pkg/sema/checker_closure_*_test.go`, `pkg/codegen/llvm/emitter_closures.go`.
- Async: `pkg/sema` async checking, `pkg/codegen/llvm/emitter_async.go`, and
  the future support in `std/runtime/` (`kova_block_on`, `kova_spawn_future`,
  `kova_make_ready_future`).
- Lowering of operators and calls: `pkg/codegen/llvm/emitter_expressions.go`.
- Executable evidence: `tests/integration/test_for_expr.kova`,
  `test_slice_python_style.kova`, `test_match_guards.kova`,
  `test_closure_*`, `test_try_*`, `test_with_*`, `test_async_*`, and the
  acceptance programs under `tests/acceptance/`.
- The examples in this chapter were checked with the reference `./kova` binary
  during writing.
