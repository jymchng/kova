# 05 — Items and Statements

This chapter defines Kova's declarations (items), the statements that make up
function bodies, the patterns those statements use, and the scope rules that
bind names. Expressions are in chapter 04; the grammar is in chapter 02; module
resolution is in chapter 06; ownership is in chapter 07.

The key words MUST, MUST NOT, SHOULD, SHOULD NOT, and MAY are used as described
in chapter 00.

## 1. Items

An **item** is a declaration that introduces a name into a module. The item
kinds are:

| Item | Introduces |
| --- | --- |
| `fn` | a function or method |
| `struct` | a nominal product type |
| `enum` | a nominal sum type |
| `trait` | a trait (method set and associated items) |
| `impl` | an inherent or trait implementation |
| `const` | a compile-time constant |
| `static` | a static variable (one address for the whole run; §8) |
| `type` | a transparent type alias |
| `mod` | a module (chapter 06) |
| `use` | an import (chapter 06) |
| `macro` | a syntax macro |
| `comptime let` | a compile-time binding |

Items appear at the top level of a file or inside an inline `mod` body. A
`const` or `let` in statement position is not an item; `const` there is
`E-PARSE-003`, and a local binding is written with `let` (§13.2).

Items are resolved before any function body is checked. Consequently an item may
refer to another item declared later in the same module, and a function may call
a function declared after it. Local bindings are not hoisted: a `let` is visible
only after its declaration (§15).

Every item except `impl`, `use`, and `macro` can be marked `pub`. `pub` makes
the item reachable from another module by a qualified path; without it the item
is private to its module. Visibility is enforced on qualified paths (chapter 06).
Struct fields are public by default in this version: field-level `pub` is
accepted and recorded but does not restrict access (chapter 11).

### 1.1 Attributes

An attribute is written `@Name` or `@Namespace.Name`, optionally followed by an
argument list:

```kova
@inline
fn fast(x: i32) -> i32 { return x + 1 }

@deprecated(reason: "use fast")
fn old(x: i32) -> i32 { return x }

@Web.Route(path: "/users")
fn handler() { }
```

The argument list accepts positional expressions and `key: value` pairs. The
names and meanings of attributes are defined by the compiler, the standard
library, or a user macro; an attribute is not a value and cannot be computed at
run time.

The compiler recognizes these built-in attribute names: `inline`, `derive`,
`deprecated`, `attribute`, `annotation`, `proc_macro`, `derive_macro`,
`attr_macro`, `func_macro`, `annotation_processor`, and `cfg`.

- `@attribute struct Name { ... }` declares an attribute schema. Uses of
  `@Name(...)` are validated against the schema's fields.
- `@annotation struct Name { ... }` is the same declaration under the annotation
  spelling.
- `@derive(Debug, Clone, PartialEq)` asks the compiler to synthesize the named
  implementations for the annotated struct or enum. `Debug`, `Clone`, and
  `PartialEq` are the built-in derives; a user-defined derive macro can be named
  as well.
- `@proc_macro`, `@derive_macro`, `@attr_macro`, `@func_macro`, and
  `@annotation_processor` mark a function as compile-time-only macro code. Such
  a function is not emitted as runtime code and cannot be called at run time.
- `@deprecated` marks an item as deprecated. The compiler records the attribute;
  it does not currently emit a warning at each use.
- `@inline` is accepted as a hint; the reference backend does not guarantee that
  it inlines the function.
- `@cfg(...)` is parsed; the reference implementation does not evaluate
  configuration predicates.

A namespaced attribute whose namespace is not `nova` or a declared annotation is
carried through for external tooling; an unknown *unqualified* attribute on a
function is `E-DEC-UNKNOWN` because an unqualified name is read as a decorator
reference (§11).

### 1.2 Decorators

An unqualified attribute on a function whose name resolves to a function is a
**decorator**. The decorator function's last parameter and return type MUST be
the same function type, and that type MUST match the decorated function's
signature (`E-DEC-SIG`). The decorated function is replaced by the decorator's
result:

<!-- kova:program -->
<!-- kova:output
enter
leave 42
42
-->
```kova
fn logged(f: fn(i32) -> i32) -> fn(i32) -> i32 {
    return move |x: i32| {
        println("enter")
        let r = f(x)
        println(f"leave {r}")
        return r
    }
}

@logged
fn double(x: i32) -> i32 { return x * 2 }

fn main() { println(double(21)) }
```

The expansion is a rewrite, not a new calling convention. `double` becomes a
function whose body calls `logged(__dec_0_double)`, and `__dec_0_double` holds
the body the author wrote. The call site is unchanged.

Decorators stack bottom-up: the decorator written nearest the function wraps it
first, and each decorator above wraps the result. A decorator may take its own
arguments (`@logged(level: 1)`); those arguments are bound to the decorator's
leading parameters and the wrapped function is passed last. An argument that
cannot be placed at a parameter is `E-DEC-ARG`; a cycle among decorations is
`E-DEC-CYCLE`. A decorator on a trait method, a struct, an enum, a `const`, or a
`static` is refused (`E-DEC-SIG`).

## 2. Functions

### 2.1 Declaration syntax

```ebnf
function   = [ "pub" ] { "@" attribute } [ "async" | "extern" abi-string? | "comptime" ] "fn" IDENT
             [ generic-params ] "(" [ param { "," param } [ "," ] ] ")" [ "->" type ]
             [ where-clauses ] ( block | ";" ) ;
param      = "self" | "&" "mut"? "self" | IDENT ":" type [ "=" expr ] ;
```

`async`, `extern`, and `comptime` are mutually exclusive in this version.

A function with a body is a definition. A function ending in `;` is a
declaration with no body: it is used for an `extern` function or a trait method
signature. A non-`extern`, non-trait function without a body is accepted by the
parser but has no runtime implementation; calling it fails at link time.

`main` is the program entry point. It takes no parameters in a conforming
program and may return `()` or `i32`; an `i32` return is the process exit code.
The reference checker does not reject a missing `main` or a `main` with
parameters; the failure appears at link time. Chapter 11 records this.

### 2.2 Parameters

A parameter is `name: Type`, optionally with a default (`name: Type = expr`).
A method may instead declare a receiver:

- `self` — the receiver is taken by value;
- `&self` — the receiver is borrowed shared;
- `&mut self` — the receiver is borrowed mutably.

A receiver must be the first parameter of a method. A free function cannot
declare `self`.

A parameter with a default may be omitted at the call site. Defaults are
evaluated at the call site, after the explicit arguments, in parameter
declaration order; a default may refer to an earlier parameter, and the reference
is substituted with the actual argument expression. A default MUST have the
parameter's declared type (`E-CALL-120`). Defaults are not part of the ABI.

### 2.3 Generics and bounds

Generic parameters are written in `[...]` after the function name. The forms are
defined in chapter 03 §5:

- `T` — a type parameter;
- `T: Bound + Bound` — a type parameter with inline bounds;
- `T = Default` — a type parameter with a default;
- `const N: i32` or `comptime N: i32` — a compile-time integer parameter,
  optionally with a default;
- `infer T` — an inference-only parameter that cannot be supplied explicitly;
- `...T` — a variadic parameter (parsed; no variadic semantics).

A `where` clause may follow the parameter list or the return type:

```kova
fn show[T](x: &T) -> &str where T: Named { return x.name() }
fn positive[const N: i32]() -> bool where N > 0 { return true }
```

The clause is a comma-separated list of trait constraints (`T: A + B`) and
compile-time predicates (`N > 0`). Inline bounds and `where` bounds are
flattened into one constraint list. A constraint naming an undeclared parameter
or trait is `E-WHERE-UNKNOWN`; a duplicate predicate is `E-WHERE-DUP`; a
malformed clause is `E-WHERE-PARSE`. Satisfaction is checked when the function
is instantiated (`E-WHERE-BOUND`). A compile-time predicate that cannot be
evaluated is `E-TYPE-041`; one that evaluates to false is `E-TYPE-042`.

### 2.4 Body and return

A function body is a block. The block's trailing expression, if any, is the
return value. An explicit `return expr` returns from the function. Return values
are checked with the return-boundary rule of chapter 03 §8.4, which is more
permissive than assignment for integer width and signedness.

A bare `return` in a function declared to return a non-unit type is accepted by
the reference checker and returns a zero value at run time; conforming programs
MUST write a value of the declared type. Chapter 11 records this deviation.

A `return` inside a closure returns from the closure, not from the enclosing
function (chapter 04 §9).

### 2.5 Async functions

`async fn f(...) -> T` declares an asynchronous function. Calling it produces a
`Future[T]`; the body runs when the future is polled. If the body contains no
real `await` of a `Future`, the function is **sync-downgraded** and returns `T`
directly. The lowering and await rules are in chapter 04 §10 and chapter 08.

### 2.6 Extern functions

`extern "C" fn name(...) -> T;` declares a function implemented outside Kova.
It has no body and is called with the C ABI. The ABI string is optional and
currently only `"C"` is meaningful. An `extern` function is not generic and
cannot be `async` or `comptime`.

### 2.7 Comptime functions

`comptime fn name(...) -> T { ... }` declares a function that exists only at
compile time. It is not emitted as runtime code, and a runtime call is
`E-CALL-114` ("unknown function"). Comptime functions are used by the macro and
compile-time machinery; their bodies are checked, but they cannot be reached
from ordinary runtime code.

## 3. Structs

### 3.1 Declaration

```ebnf
struct     = [ "pub" ] { "@" attribute } "struct" IDENT [ generic-params ]
             [ where-clauses ] ( ";" | "{" { field } "}" ) ;
field      = [ "pub" ] IDENT ":" type [ "=" expr ] [ "," ] ;
```

A struct is a nominal product type. Its fields are laid out in declaration
order (chapter 03 §9.2). A field may declare a default expression; a
construction that omits the field evaluates the default at the construction site
(chapter 04 §8.1). A field without a default MUST be supplied at every
construction (`E-ARCH-MISSING`); a field supplied twice is `E-ARCH-FIELD`; a
default whose value does not have the field's type is `E-ARCH-DEFAULT`.

`struct Name;` declares an **opaque** struct with no fields. Its values can only
be produced by functions that construct them; it has size 0. An opaque struct is
useful as a handle whose representation is private to a module.

A struct that stores itself by value, directly or through a chain of by-value
fields, has infinite size and is `E-TYPE-027`. Indirection through a reference,
pointer, `Vec`, `HashMap`, `Set`, `Option`, or `Result` breaks the cycle.

Duplicate field names in one declaration are not currently rejected; the
reference implementation keeps both. Conforming programs MUST NOT declare two
fields with the same name (chapter 11).

### 3.2 Construction and value semantics

A struct is a value type: it has no identity, no inheritance, and no methods of
its own. Methods are declared in an `impl` (§6). Construction, field access, and
destructuring are defined in chapters 04 and 05 §13–14.

Assigning or passing a struct copies its bytes if the struct is `Copy`-like
(contains only primitive values); a struct containing a `String`, `Vec`,
`HashMap`, `Set`, or another owning value is moved, not copied. Chapter 07
defines the move rules.

## 4. Enums

### 4.1 Declaration

```ebnf
enum       = [ "pub" ] { "@" attribute } "enum" IDENT [ generic-params ]
             [ where-clauses ] "{" { variant } "}" ;
variant    = IDENT [ "(" type { "," type } [ "," ] ")" | "{" { field } "}" ]
             [ "=" const-expr ] [ "," ] ;
```

Each variant is one of:

- a **unit variant** — `Name`;
- a **tuple variant** — `Name(T, U, ...)`;
- a **struct variant** — `Name { field: T, ... }`.

An optional `= const-expr` gives the variant an explicit discriminant. The
discriminant MUST be an integer constant expression; it is used as the runtime
tag and by the exhaustiveness checker. A variant without an explicit
discriminant takes the previous variant's value plus one, starting at 0.

The runtime representation is a 4-byte tag followed by a payload large enough
for the largest variant (chapter 03 §9.3). Variant construction and matching are
in chapters 04 and 05 §14.

### 4.2 Exhaustiveness

A `match` over an enum, `Option`, or `Result` MUST cover every variant unless an
arm is irrefutable. A missing variant is an `E-MATCH-*` error naming the missing
variants. A `match` over a type without a finite variant set is not required to
be exhaustive; if no arm matches at run time, the program panics. Unreachable
arms produce warnings. The full rules are in chapter 04 §7.3.

## 5. Traits

### 5.1 Declaration

```ebnf
trait      = [ "pub" ] { "@" attribute } "trait" IDENT [ generic-params ]
             [ ":" type { "+" type } ] [ where-clauses ]
             "{" { trait-member } "}" ;
trait-member = fn-signature | const-item | assoc-type ;
assoc-type = "type" IDENT [ ":" type { "+" type } ] [ "=" type ] ";" ;
```

A trait declares a set of methods, associated constants, and associated types.
Its supertraits are written after `:`. A trait may be generic.

A method member is a signature ending in `;`. A method with a body is parsed but
rejected with `E-TRAIT-DEFAULT`: default method bodies are not dispatched in this
version, so every impl MUST provide every method. An associated type may have
bounds and a default (`type Item: Copy = i32`); an impl may omit it only when a
default exists. An associated constant is parsed when it has an initializer
(`const N: i32 = 3;`), but associated constants are not readable in this version
(`T::N` is `E-TYPE-035`); chapter 11 records this.

### 5.2 Trait objects

`dyn Trait` is a trait object: a 16-byte `{ vtable, data }` pair that dispatches
the trait's methods dynamically. A trait is object-safe when every method is
dispatchable through a fixed vtable slot. A trait that declares a method with its
own type parameters is not object-safe (`E-TRAIT-OBJECT`); a trait that declares
an associated type is not object-safe (`E-ASSOC-OBJECT`). The built-in callable
traits `Fn`, `FnMut`, and `FnOnce` are object-safe.

A concrete type that implements a trait coerces to `dyn Trait`. A `dyn SubTrait`
upcasts to `dyn SuperTrait` when `SubTrait` lists `SuperTrait` as a supertrait.
Method calls on `dyn Trait` use the vtable; calls on a concrete type use static
dispatch.

## 6. Implementations

### 6.1 Declaration

```ebnf
impl       = [ "pub" ] { "@" attribute } "impl" [ generic-params ]
             type [ "for" type ] [ where-clauses ]
             "{" { impl-member } "}" ;
impl-member = fn | assoc-type ;
```

There are two forms:

- **inherent impl** — `impl Type { ... }` adds methods to a nominal type;
- **trait impl** — `impl Trait for Type { ... }` implements a trait.

An impl may be generic (`impl[T] Box[T] { ... }`) and may carry a `where`
clause. The impl body may contain methods and associated-type bindings
(`type Item = i32;`). It may not contain associated constants.

A method in an impl may be `pub`, `async`, or `comptime`. Its receiver is
declared as in §2.2. An inherent method is looked up on the receiver's type after
looking through references; a trait method is found through the trait impl.

### 6.2 Conformance

A trait impl MUST:

- name a declared trait (`E-NAME-006` if not);
- provide every method the trait declares, with a matching signature
  (`E-TRAIT-IMPL` for a parameter or return-type mismatch);
- provide exactly one binding for each associated type that has no default
  (`E-ASSOC-MISSING`), no duplicate binding (`E-ASSOC-DUP`), and no binding for
  an associated type the trait does not declare (`E-ASSOC-UNKNOWN`);
- satisfy the declared bounds of each associated type (`E-ASSOC-BOUND`).

A type may have at most one impl of a given trait; a second is `E-NAME-002`
("conflicting implementations"). An inherent impl and a trait impl may coexist.

### 6.3 `Self`

Inside an `impl`, `Self` denotes the owner type. `Self { ... }` constructs it,
and `Self::name` names an associated item. `Self` outside an `impl` is an error.
A trait method signature may use `Self` to refer to the implementing type.

## 7. Constants

### 7.1 Declaration

```ebnf
const      = [ "pub" ] { "@" attribute } "const" IDENT [ ":" type ] "=" const-expr ";"? ;
```

A `const` item gives a compile-time value a name. The type annotation is
optional; when present, the initializer is checked against it exactly as a `let`
initializer is. When absent, the type is the initializer's type.

The initializer MUST be a **constant expression**:

- a literal (integer, float, `bool`, `char`, or string);
- a signed literal;
- another constant, including one declared later in the same module;
- an associated integer constant such as `u64::MAX` or `i32::MIN`;
- arithmetic (`+`, `-`, `*`, `/`, `%`), a shift (`<<`, `>>`, with a count in
  `0`-`63`), or comparison (`==`, `!=`, `<`, `<=`, `>`, `>=`) over constant
  expressions.

Anything else is `E-CONST-004` at the declaration. A constant defined in terms of
itself, directly or through a cycle, is reported as a cycle. Division by zero in
a constant expression is an error.

A constant whose type **owns heap storage** cannot exist at all, and is reported
as `E-CONST-007` naming the type. The reason is not that the initializer is
insufficiently constant — `pub const A: String = "x"` has a literal — but that
the value would have to be allocated at run time, so it is not something the
compiler can know before the program starts. An owned `String`, `Vec`, `Set`,
`HashMap`, closure environment or trait object is in this class, and so is any
struct, enum, tuple or array that holds one anywhere inside it: a `struct P {
name: String }` owns storage through its field. The message names the type as
declared — an alias is reported with both spellings, since `type S = String`
resolves transparently and the reader wrote `S` — and, for `String`, the spelling
that works:

```kova
const NAME: &str = "kova"          // OK: the bytes are compile-time data
// const OWNED: String = "kova"    // E-CONST-007: a String is allocated at run time
```

A `&str` constant is a borrowed view of bytes that do live at compile time, which
is why it can be a constant where a `String` cannot. `&[T]` and `&T` are borrowed
in the same way; a `[T; N]` of scalars owns nothing and stays on the `E-CONST-004`
path, because allocation is not why its initializer was refused. A `static` may
not hold an owning type either, for the different reason that no scope ever ends
for a global (see `E-CONST-UNSUPPORTED`); a runtime that needs such a value
stores a raw pointer and fills it before use.

A constant is folded at compile time: a use of its name is the literal it stands
for. It has no runtime storage and works in every position a literal works in,
including an array length (`[T; N]`) and a repeat count (`[value; N]`).

A `const` is item-level only. Writing one inside a block is `E-PARSE-003`; use
`let` for a local binding.

Constant visibility follows function visibility: a `pub` constant (or any
constant of the root module) is reachable by its short name from every module,
and every constant is reachable through its module path. A non-`pub` constant of
another module is rejected at its use site (`E-USE-PRIVATE`).

`comptime const` is consumed by the compile-time machinery and is not a runtime
name.

### 7.2 Associated constants

The primitive integer types define `MAX` and `MIN` as associated constants
(`u64::MAX`, `i32::MIN`). These are the only associated constants the checker
resolves. A user trait's associated constant is parsed but not accessible
(§5.1).

## 8. Statics

```ebnf
static     = [ "pub" ] { "@" attribute } "static" [ "mut" ] IDENT ":" type "=" expr ";"? ;
```

`static` declares a global variable: one address for the whole run, written by
one function and read by another, which is what a runtime keeps its state in (a
collector's object-list head, its counters, its allocation threshold, an input
buffer).

```kova
static mut COUNT: i64 = 0
static mut HEAD: *Node = 0 as *Node      // the null a list head starts as
static GREETING: &str = "static"         // {pointer, length} over .rodata
```

The initializer is a **constant expression**, folded at compile time by the same
evaluator a `const` initializer uses (§7.1), so the two positions cannot
disagree about what is constant. It may be a literal, a `&str` literal,
arithmetic, comparison or shift over those, a cast or negation of one, or an
**aggregate literal whose every field is itself one of those**, and it is folded
to the literal or aggregate of literals it stands for. `static THRESHOLD: i32 =
1024 * 1024` and `const THRESHOLD: i32 = 1024 * 1024` are the same value, and
the computed form is preferred to a folded decimal nobody can check by eye.
Anything the folder cannot reduce - a call, a read of another static, a field
access - is `E-CONST-UNSUPPORTED`, because the storage exists before `main`
runs, so there is no moment at which such an expression could be evaluated.

```kova
struct Pair { a: i32, b: i32 }
struct GcState { head: *u8, live: i64, threshold: i64, tracing: bool }

const BASE: i32 = 40

static mut COUNT: i64 = 0
static mut PAIR: Pair = Pair { a: 10, b: 20 }                      // struct literal
static mut STATE: GcState = GcState { head: 0 as *u8, live: 0, threshold: 1024 * 1024, tracing: false }
static mut ORDER: (i32, f64, bool) = (7, 2.5, 1 < 2)              // tuple literal, folded
static mut BUF: [u8; 4] = [1, 2, 3, 4]                           // array literal
static mut ZEROED: [u8; 64] = [0; 8 * 8]                          // repeat form, folded count
static mut DERIVED: i32 = BASE + 2                                // a named constant
```

An aggregate is a constant exactly when every part of it is, and the rule is
recursive: a struct literal may contain a nested struct literal, a tuple literal
or an array literal, and each of those is judged by the same rule. The aggregate
is laid out as one global of the aggregate's type, initialised with the
corresponding constant struct or array initialiser, so module state can be one
object of the shape the code wants rather than several scalars every reader has
to reassemble. Two consequences:

- the fields are written in the **declared** order on the storage, whatever order
  the literal named them in, and an omitted field carries the default the checker
  inserted, exactly as in a `let`;
- the length of an array initializer is part of the type, so a repeat count
  (`[v; N]`) must itself be a compile-time integer.

Reading and writing a field of an aggregate static is ordinary field access on
the global's address (`PAIR.a = 65`), and `&PAIR` names that same storage; the
aggregate is stored in place, never copied out to a temporary for a field read.

A static may not have an owned heap type (`String`, `Vec`, `Set`, `HashMap`,
`char`-independent closure environment, or a boxed `dyn Trait`), **at any
depth**: a global is an owner whose scope never ends, so such a value would
never be released, and an aggregate that merely *contains* one is refused for the
same reason. The same code is reported either way, and the fix it names is the
one a runtime uses: keep a raw pointer and allocate into it. Chapter 03 §9.5
states the type rule and why the walk is recursive.

Reading a static loads its storage and writing one stores to it, so a write in
one function is visible to every other. As with `let`, `mut` is not enforced by
the reference implementation (chapter 11 records that deviation for locals too).

A static belongs to the module that declares it, and its name is resolved in
that module. Two modules may therefore each declare a static with the same
unqualified name: `left::x` and `right::x` are two separate storages with their
own initializers and their own declared types, and writing one leaves the other
untouched. Inside a module a bare `x` names that module's static; from another
module the qualified `left::x` names the one declared there. `pub` governs only
whether another module may name it at all - it never merges two same-named
statics, and it never decides which storage a bare name inside a module reaches.
Because a static's type is part of its declaration, a read of another module's
static carries that declared type even when the reading module is checked
first - one test (`tests/integration/test_static_same_name_across_modules`)
pins both halves.

A use that `pub` does not permit is `E-USE-PRIVATE`, exactly as for a constant, a
function or a type: a static is an item like any other, so a `pub`-less static's
storage is no more nameable from a sibling module than its declaration is -
neither by its qualified path (`m::f_n`) nor by a bare name. The declaring module
keeps full access to its own storage, `pub` statics stay reachable across
modules, and `tests/integration/test_static_private_xmod` /
`test_static_private_same_module` pin the rejected and the allowed halves.

## 9. Type aliases

```ebnf
type-alias = [ "pub" ] { "@" attribute } "type" IDENT [ generic-params ] "=" type ";"? ;
```

A type alias is transparent: `type A = B` makes `A` denote exactly `B` in every
position, including assignment, pattern matching, construction, and field
access. A generic alias substitutes its arguments (`type Pair[T] = (T, T)`).

An alias may be used before its declaration and may chain through other aliases.
A cycle among aliases is `E-TYPE-032`. Supplying type arguments to a non-generic
alias is `E-TYPE-031`; supplying the wrong number is `E-TYPE-033`.

## 10. Macros

### 10.1 Definition and invocation

```ebnf
macro-def  = "macro" IDENT "(" [ macro-param { "," macro-param } ] ")" "{" { expr ";"? } "}" ;
macro-param = "$" IDENT ":" IDENT
            | "$" "(" "$" IDENT ":" IDENT ")" [ "," | ";" ] ( "*" | "+" ) ;
```

A macro is a syntax template. Parameters are written `$name:fragment`, where the
fragment names the syntactic category (`expr`, `ident`, `ty`, `tt`, and so on).
A repetition parameter is written `$($name:frag),*` or `$($name:frag),+`; `*`
allows zero repetitions and `+` requires at least one. The separator is a comma
or semicolon.

A macro is invoked with `name!(...)`, `name![...]`, or `name!{...}`. The
arguments are parsed according to the declared fragments and substituted into the
body. The expansion is re-parsed and checked by the ordinary compiler passes, so
a macro cannot bypass name resolution, type checking, ownership, or safety
checks.

### 10.2 Hygiene and limits

Bindings introduced by a macro body (a `let`, a closure parameter, a `for`
variable) are renamed with a hygiene suffix (`name__hyg<N>`) so that they cannot
collide with call-site names. Free names (references to outer-scope names) are
left unchanged.

Macro execution is bounded:

- nested macro recursion depth: 64;
- expression evaluations per invocation: 100,000;
- rendered generated source: 1 MiB;
- generated top-level declarations: 1,024.

Exceeding a limit produces a diagnostic; the compiler does not loop forever.

### 10.3 Metaprogramming attributes

A function marked `@proc_macro`, `@derive_macro`, `@attr_macro`, or
`@func_macro` is compile-time-only and is registered as a macro implementation.
A `@derive_macro` receives a `DeriveInput` describing the annotated declaration
and returns a `TokenStream`; the stream is rendered to source and parsed as
ordinary items. A `@attr_macro` receives the attribute arguments and the
annotated item's tokens. A `@func_macro` implements a function-like macro.

A derive macro that returns a `String` instead of a `TokenStream` is rejected.
The structured builder API (`TokenStream::new`, `push_ident`, `push_keyword`,
`push_punct`, `push_group`, `push_type`, and so on) is the supported way to
construct generated code. The `DeriveInput` and `TokenStream` types are
described in chapter 10.

## 11. Compile-time evaluation

### 11.1 `comptime let`

`comptime let name = expr` binds a compile-time value. At item level it is
registered like a constant and can be used as an array length or repeat count.
In a block it binds a local compile-time value. It binds exactly one name;
destructuring is `E-TYPE-001`. The initializer MUST be evaluable at compile time.

### 11.2 `comptime if`

```kova
comptime if N > 0 {
    // emitted when N > 0
} else {
    // emitted otherwise
}
```

The condition is evaluated at compile time. Only the selected branch is checked
and emitted; the other branch is not compiled. A condition that cannot be
evaluated is `E-TYPE-018`.

### 11.3 `comptime for`

```kova
comptime for i in 0..N {
    // body unrolled once per value of i
}
```

The loop is unrolled at compile time. The bounds and the optional step are
compile-time integer expressions. The step MUST be positive (`E-SLICE-STEP`),
and the loop MUST NOT exceed 1024 iterations (`E-TYPE-017`). Each iteration's
body is checked with the loop variable substituted by its concrete value. A bound
that cannot be evaluated is `E-TYPE-016`.

## 12. Statements

A function body is a sequence of statements. A statement is one of:

| Statement | Form |
| --- | --- |
| block | `{ ... }` |
| binding | `let [mut] pattern [: type] [= expr] [;]` |
| assignment | `place op expr` (`=`, `+=`, `-=`, `*=`, `/=`, `%=`, `&=`, `|=`, `^=`, `<<=`, `>>=`) |
| expression | `expr [;]` |
| return | `return [expr] [;]` |
| break | `break [expr] [;]` |
| continue | `continue [;]` |
| while | `while cond { ... }` |
| loop | `loop { ... }` |
| for | `for pattern in domain { ... }` |
| if | `if cond { ... } [else ...]` |
| match | `match scrutinee { arms }` |
| try | `try { ... } catch ... [finally ...]` |
| with | `with binding { ... }` |
| comptime | `comptime let`, `comptime if`, `comptime for` |

The parser also accepts `if let`, `while let`, and `for` with a range domain as
sugar for the corresponding `match`/`loop`/range lowering (chapter 04).

### 12.1 Blocks and scopes

A block `{ ... }` introduces a new scope. Its statements are evaluated in order.
If the final statement is an expression without a semicolon, that expression's
value is the block's value; otherwise the block's value is `()`. A trailing
`if`, `match`, `for`, or nested block delivers its value; a trailing `let`,
`return`, `break`, `continue`, `while`, or `loop` does not.

A block used as a statement discards its value. A block may appear anywhere an
expression is expected (chapter 04 §7.1).

### 12.2 `let` bindings

```ebnf
let-stmt   = "let" [ "mut" ] pattern [ ":" type ] [ "=" expr ] [ ";" ] ;
```

A `let` introduces one or more local bindings. The pattern is matched against the
initializer. The type annotation is optional; when present, the initializer is
checked against it, coercions are inserted, and an integer literal that does not
fit is `E-TYPE-001`.

The initializer is optional. `let x: i32` declares a local whose storage is not
written; reading it before the first assignment reads whatever the slot holds,
because nothing tracks initialization (chapter 07 §10). Conforming programs MUST
assign before reading.

`mut` before the pattern makes the bindings mutable. The reference checker
records mutability but does not enforce it: assigning to a binding declared
without `mut` is accepted. Conforming programs MUST NOT rely on this; a binding
that is assigned after its declaration SHOULD be declared `mut` (chapter 11).
`mut` is only accepted before the whole pattern; `let (mut a, b) = ...` is a
parse error.

The pattern MUST be irrefutable. An identifier, `_`, a tuple pattern, an array
pattern, and a struct pattern are irrefutable. A literal, an enum-variant
pattern, and an or-pattern are refutable and are rejected in a `let`
(`E-TYPE-001`: "a `let` pattern must be irrefutable"). Use `match` for a
refutable pattern.

A `let` may shadow an earlier binding of the same name in the same scope; the
new binding is visible from its declaration onward, and the old one is not
accessible by that name. Shadowing an item name with a local is also permitted.

#### Destructuring

The supported `let` patterns are:

| Pattern | Example | Binds |
| --- | --- | --- |
| identifier | `let x = e` | the value |
| wildcard | `let _ = e` | nothing (the value is evaluated) |
| tuple | `let (a, b) = e` | the tuple's fields, in order |
| tuple with rest | `let (a, .., z) = e` | named fields; `..` ignores the middle |
| struct | `let P { x, y } = e` | the named fields (shorthand or `field: name`) |
| struct with rest | `let P { x, .. } = e` | named fields; `..` ignores the rest |
| array | `let [a, b] = e` | elements by position |
| array with rest | `let [a, ..mid, z] = e` | named elements; `mid` binds a `&[T]` view of the middle |
| nested | `let (P { x, .. }, [_, z]) = e` | whatever the inner patterns name |

Destructuring is desugared into a hidden temporary and projections of it. The
right-hand side is evaluated once, before any binding is introduced. A pattern
may bind a name only once (`E-UNPACK-DUP`). Tuple and fixed-array patterns are
checked for arity (`E-UNPACK-ARITY`). A struct pattern names every field it uses;
omitting a field without `..` is `E-UNPACK-FIELD`, and naming a field the struct
does not have is `E-UNPACK-FIELD`.

For a slice or a `Vec`, the length is only known at run time, so the pattern MUST
contain a `..` rest and the rest MUST be last (`E-UNPACK-REST`). The names before
the rest are read through checked one-element views; a sequence that is too short
panics with the pattern's span. The rest binds a `&[T]` view, not a copy.

A tuple pattern's `..` cannot bind a name, because the remaining fields may have
different types; use an array pattern's named rest (`[head, ..tail]`) for a
homogeneous sequence.

`comptime let` binds a single name and does not destructure.

### 12.3 Assignment

An assignment writes a **place**:

```ebnf
assign-stmt = place ( "=" | "+=" | "-=" | "*=" | "/=" | "%="
                    | "&=" | "|=" | "^=" | "<<=" | ">>=" ) expr [ ";" ] ;
place       = IDENT | place "." IDENT | place "[" expr "]" | "*" expr ;
```

The target MUST be a local binding, a field projection, an index, or a
dereference. Any other target is `E-TYPE-001` ("cannot assign to this
expression"), which names the offending expression - `*p + 1 = v` is
rejected because a sum names no storage, even though `*p` alone does. The
value is checked against the target's type with the same conversions and
literal-fit rules as a `let` annotation.

A dereference needs no parentheses: `*p = v` is the spelling, not
`(*p) = v`. Both parse, but only the first was ever intended; chapter 03 §4.5
records why the second used to be the only one that worked.

A compound assignment `place op= value` reads the place, applies `op`, and writes
the result back. The place is evaluated once: `a[f()] += 1` calls `f` once, and
`(*h).magic += 1` reads and writes the field through the one address `h` names.

The operator is applied to two values of the place's own type, so it must have a
meaning for that type - the same set chapter 04 defines for the binary form:

- integers and `char`: all ten operators;
- floats: `+ - * /` (the typed literal types included);
- an owned `String`: `+` only, which appends;
- a borrowed `&str`: none, because the concatenation allocates a buffer and a
  borrowed view cannot own it;
- everything else - structs, enums, tuples, `bool` - none.

A form outside that set is `E-TYPE-044`, which names the statement's operator and
the target's type, and the message gives the rewrite when there is one
(`f %= 0.5` on an `f64` says `%` is defined for integers only).

The reference checker does not enforce that a binding was declared `mut` before
assignment (chapter 11).

#### Simultaneous assignment

A tuple or array of places on the left is a **destructuring assignment**:

```kova
(a, b) = (b, a)
(p.x, xs[1]) = (100, 200)
```

The right-hand side is evaluated once, before any target is written. Each target
is written exactly once; a duplicate target is `E-UNPACK-DUP`. The arity rules
are the same as for a destructuring `let` (`E-UNPACK-ARITY`). A destructuring
assignment target must be a tuple or array of places; a non-place element is
`E-TYPE-001`.

### 12.4 Expression statements

An expression followed by `;` is an expression statement; its value is
discarded. The semicolon may be omitted at the end of a block, in which case the
expression is the block's value. A non-trailing expression without a semicolon is
still a statement; the parser uses the line and block structure of chapter 02 to
decide where the expression ends.

The one ambiguity a line break has to settle is a statement that begins with
`*`, because `*` can continue the expression above it as a multiplication. A
`*` that starts a line begins a new statement - a dereference target - when the
rest of that line carries an assignment operator; otherwise it continues the
expression, so a product split over two lines is still a product:

```kova
let p: *u8 = malloc(16)
*p = 1u8                  // a store through p: two statements, not one product

let area = width
    * height              // no assignment on the line: one product
```

### 12.5 `return`

`return [expr]` returns from the enclosing function or closure. The value is
checked against the declared return type with the return-boundary rule of chapter
03 §8.4. A bare `return` returns `()`; in a function declared to return a
non-unit type the reference checker accepts it and returns a zero value, which
conforming programs MUST NOT rely on (chapter 11).

A `return` outside a function is a parse error.

### 12.6 `break` and `continue`

`break` exits the innermost enclosing loop. `continue` starts the next iteration
of the innermost enclosing loop. Neither carries a value in this version:
`break expr` is `E-EXPR-BREAK`. Loop labels are not supported; a label token is
lexed as a character literal and rejected.

The reference checker does not reject `break` or `continue` outside a loop;
the parser accepts them and the backend may emit an invalid branch. Conforming
programs MUST place them inside a loop (chapter 11).

### 12.7 `while` and `loop`

`while cond { body }` evaluates `cond` before each iteration. The condition MUST
be `bool` (`E-TYPE-021`). `loop { body }` repeats until a `break` or `return`
exits it. Neither is a value-producing expression; using one where a value is
required is `E-EXPR-EMPTY`.

`while let pattern = scrutinee [if guard] { body }` is sugar for a loop that
re-evaluates the scrutinee each iteration and breaks when the pattern fails
(chapter 04 §7.5).

### 12.8 `for`

`for pattern in domain { body }` evaluates the domain once and the body once per
iteration. The accepted domains are:

- an array, walked by its static length;
- a slice or a `Vec`, walked by its length;
- a string, walked by UTF-8 scalar values (`char`);
- a numeric range (`lo..hi`, `lo..=hi`, `lo..hi..step`).

A range domain binds a single loop variable; any other pattern is
`E-TYPE-004`. A non-range domain accepts any pattern syntactically, but the
reference checker only binds a plain identifier; a tuple or struct pattern binds
nothing and later uses are undefined. Conforming programs MUST use a single
identifier as the `for` pattern (chapter 11).

In statement position the loop discards the body's values. In expression
position (`let v = for ...`) the loop collects one element per iteration into a
`Vec<T>` (chapter 04 §7.4). A non-iterable domain silently runs zero times in
statement position; in expression position it is `E-CALL-079`. Conforming
programs MUST use an iterable domain.

### 12.9 `if` and `match` statements

`if cond { ... } [else ...]` in statement position evaluates one branch and
discards its value. The condition MUST be `bool` (`E-TYPE-021`). `if let` is
sugar for a `match` (chapter 04 §7.2).

`match scrutinee { arms }` in statement position evaluates the selected arm and
discards its value. Arm patterns, guards, exhaustiveness, and unreachable-arm
warnings are defined in chapter 04 §7.3.

### 12.10 `try` and `with`

`try { ... } catch e: E { ... } [finally { ... }]` is both a statement and an
expression. As a statement, its value is discarded. The forms, static catch
dispatch, `finally` rules, and `with` resource release are defined in chapter 04
§7.6–7.7.

`with` is a statement only. It binds one or more resources, calls
`ContextManager::close` on each when the block exits, and releases multiple
resources right to left. The resource type MUST implement `ContextManager`
(`E-WITH-TRAIT`); the resource may not escape the block (`E-WITH-ESCAPE`);
`async with` is `E-WITH-ASYNC`.

## 13. Patterns

### 13.1 Pattern forms

| Pattern | Syntax | Matches |
| --- | --- | --- |
| binding | `name` | anything; binds the value |
| wildcard | `_` | anything; binds nothing |
| literal | `42`, `true`, `"text"` | that value |
| tuple | `(p, q, ...)` | a tuple of the same arity |
| tuple rest | `(p, .., q)` | a tuple; `..` ignores the unnamed fields |
| array | `[p, q, ...]` | an array, slice, or `Vec` by position |
| array rest | `[p, ..rest]` | the rest binds a `&[T]` view |
| struct | `Path { field: p, name, .. }` | a struct or struct-variant value |
| enum unit | `Enum::Variant` | that unit variant |
| enum tuple | `Enum::Variant(p, ...)` | that tuple variant and its payload |
| enum struct | `Enum::Variant { field: p, .. }` | that struct variant and its fields |
| enum rest | `Enum::Variant(p, ..)` | a tuple variant; `..` ignores the tail |
| or | `p \| q \| ...` | any alternative |
| reference | `&p` | the same as `p` (the reference is looked through) |

A pattern may carry explicit type arguments on an enum variant:
`Maybe[i32]::Just(x)`, `Shape::Circle[i32](r)`. The scrutinee's type already
determines the variant's field types, so the arguments are validated but not
required.

Range patterns (`1..=5`) are not produced by the parser and are not supported.
Array patterns in `match` arms are rejected with `E-CALL-119`; array patterns
are supported in `let` and destructuring assignment.

### 13.2 Irrefutability

A pattern is **irrefutable** when it matches every value of its type: a binding,
`_`, a tuple/array/struct pattern whose subpatterns are irrefutable, or an
or-pattern whose alternatives are all irrefutable. A literal, an enum-variant
pattern, and a range are **refutable**.

A `let` pattern MUST be irrefutable. A `match` arm pattern may be refutable; an
arm whose pattern is irrefutable makes later arms unreachable (`W-MATCH-001`).
An `if let` pattern is refutable by construction; if it is irrefutable, the
`else` branch is unreachable (`W-LET-EXHAUST`).

### 13.3 Binding rules

A pattern binds each name at most once. Binding the same name twice in one
pattern is `E-UNPACK-DUP`. The bindings introduced by a pattern are in scope in
the arm's guard and body (for `match`) or in the rest of the block (for `let`).

An or-pattern's alternatives MUST bind the same set of names with the same types;
otherwise it is `E-PAT-OR`.

A pattern binding is immutable unless the enclosing `let` is declared `mut`.
Pattern-level `mut` is not accepted by the parser; write `let mut x` for a single
binding.

### 13.4 Match arms

A match arm is `pattern [if guard] => body`. The body may be:

- a block `{ ... }`;
- a single expression;
- a `return`, `break`, or `continue` statement.

A guard MUST be `bool` (`E-MATCH-004`). A guard is evaluated after the pattern
matches and may read the pattern's bindings. A false guard skips the arm without
making later arms unreachable.

## 14. Scopes and name binding

### 14.1 Block scope

Each block introduces a scope. A `let` binding is visible from its declaration to
the end of the block. An inner block may shadow an outer binding; when the inner
block ends, the outer binding is visible again.

### 14.2 Loop scope

A `for` loop introduces a scope around its body for the loop variable. The
variable is visible in the body and is re-bound on each iteration. A `while` or
`loop` body is a block with its own scope.

### 14.3 Match scope

Each match arm introduces a scope for its pattern bindings. The bindings are
visible in the guard and the arm body and are not visible in other arms.

### 14.4 Closure scope

A closure's parameters are in scope in its body. A closure may capture names from
the enclosing function; captures and their ownership rules are in chapter 04 §9
and chapter 07.

### 14.5 Item scope

Items are module-scoped. A function, type, constant, trait, or module declared in
a module is visible throughout that module, regardless of declaration order.
Visibility controls access from other modules (chapter 06). A local binding may
shadow an item name inside its scope.

## 15. Diagnostics

The principal item and statement diagnostics are:

| Code | Meaning |
| --- | --- |
| `E-PARSE-003` | `const` in statement position |
| `E-PARSE-004` | more than one `..` in a tuple pattern |
| `E-PARSE-005` | more than one `..` in an enum payload pattern |
| `E-PARSE-006` | expected token (general syntax error) |
| `E-PARSE-007` | malformed macro argument list |
| `E-PARSE-010` | expected `fn` after `async` |
| `E-PARSE-011` | expected `fn` after `extern` |
| `E-PARSE-012` | expected `fn` or `type` in an impl body |
| `E-PARSE-013` | expected `fn`, `const`, or `let` after `comptime` |
| `E-PARSE-015` | expected `let`, `if`, or `for` after `comptime` |
| `E-PARSE-016` | expected expression |
| `E-PARSE-017` | expected `fn`, `const`, or `type` in a trait body |
| `E-PARSE-018` | expected a function body or `;` |
| `E-PARSE-020` | expected pattern |
| `E-PARSE-024` | type arguments in a pattern without an enum variant |
| `E-PARSE-027` | unexpected token at top level |
| `E-NAME-002` | conflicting trait implementations |
| `E-NAME-003` | duplicate type |
| `E-NAME-006` | unknown trait |
| `E-NAME-008` | retired `crate::` path prefix |
| `E-WHERE-PARSE` | malformed `where` clause |
| `E-WHERE-UNKNOWN` | `where` names an undeclared parameter or trait |
| `E-WHERE-DUP` | duplicate `where` predicate |
| `E-WHERE-BOUND` | instantiation does not satisfy a bound |
| `E-TRAIT-DEFAULT` | trait method has a body |
| `E-TRAIT-IMPL` | impl method does not match the trait signature |
| `E-TRAIT-OBJECT` | trait is not object-safe |
| `E-ASSOC-MISSING` | impl omits a required associated type |
| `E-ASSOC-DUP` | impl binds an associated type twice |
| `E-ASSOC-UNKNOWN` | impl binds an unknown associated type |
| `E-ASSOC-BOUND` | associated type does not satisfy its bound |
| `E-ASSOC-OBJECT` | trait object with an associated type |
| `E-CONST-004` | initializer is not a constant expression |
| `E-CONST-007` | the type owns heap storage, so it cannot be a compile-time constant |
| `E-CONST-EVAL` | const generic argument cannot be evaluated |
| `E-CONST-MISMATCH` | two const arguments for one parameter disagree |
| `E-CONST-RANGE` | const argument does not fit its declared type |
| `E-CONST-TYPE` | const parameter type is not an integer |
| `E-CONST-UNSUPPORTED` | not a constant expression (an array length, or a `static` initializer) |
| `E-ARCH-MISSING` | construction omits a required field |
| `E-ARCH-FIELD` | construction gives a field twice |
| `E-ARCH-DEFAULT` | field default has the wrong type |
| `E-CALL-095` | unknown struct field |
| `E-CALL-114` | call to an unknown or comptime-only function |
| `E-CALL-119` | unsupported pattern form |
| `E-CALL-120` | default argument has the wrong type |
| `E-TYPE-001` | general type error, including refutable `let` pattern and bad assignment target |
| `E-TYPE-004` | range `for` pattern is not a single name |
| `E-TYPE-016` | `comptime for` bounds cannot be evaluated |
| `E-TYPE-017` | `comptime for` exceeds 1024 iterations |
| `E-TYPE-018` | `comptime if` condition cannot be evaluated |
| `E-TYPE-021` | `if`/`while` condition is not `bool` |
| `E-TYPE-027` | recursive by-value type |
| `E-TYPE-035` | undefined name |
| `E-TYPE-041` | `where` predicate cannot be evaluated |
| `E-TYPE-042` | `where` predicate is false |
| `E-UNPACK-ARITY` | pattern and value disagree on arity |
| `E-UNPACK-DUP` | duplicate binding or target |
| `E-UNPACK-FIELD` | unknown or omitted struct field in a pattern |
| `E-UNPACK-REST` | `..` in an unsupported position |
| `E-EXPR-BREAK` | `break` carries a value |
| `E-DEC-UNKNOWN` | unknown decorator |
| `E-DEC-ARG` | decorator argument cannot be placed |
| `E-DEC-SIG` | decorator signature does not match |
| `E-DEC-CYCLE` | cyclic decoration |
| `E-WITH-TRAIT` | resource does not implement `ContextManager` |
| `E-WITH-ESCAPE` | resource escapes its block |
| `E-WITH-PARSE` | malformed `with` binding |
| `E-WITH-ASYNC` | `async with` is not supported |
| `E-META-*` | macro registration, expansion, or resource-limit error |

## 16. Deviations and known limits

The following are properties of the reference implementation that a conforming
program MUST NOT depend on. Chapter 11 records them with the rest of the
implementation status.

1. **Mutability is not enforced.** Assigning to a binding declared without
   `mut` is accepted. Write `mut` when a binding is assigned.
2. **`break` and `continue` outside a loop are not diagnosed.** They are
   accepted by the checker.
3. **A bare `return` in a non-unit function is accepted** and returns a zero
   value.
4. **A missing `main`, or a `main` with parameters, is not diagnosed** by
   `check`; the failure appears at link time.
5. **`static mut` mutability is not enforced.** Writing to a static declared
   without `mut` is accepted, exactly as assigning to a non-`mut` local is. A
   static's *type* is checked (no owned handle at any depth) and its initializer
   is checked as a constant expression, so an unimplemented-static claim would be
   wrong: read and write a static as chapter 05 §8 describes.
6. **Associated constants are not readable.** A trait may declare
   `const N: i32 = 3;` but `T::N` is undefined. Only `MAX`/`MIN` on primitive
   integer types work.
7. **Duplicate function definitions are not rejected** by `check`; the backend
   fails when it emits two symbols with the same name.
8. **Duplicate struct field names are not rejected.**
9. **A `for` pattern other than a single identifier binds nothing**; uses of
   its names are undefined.
10. **A non-iterable `for` domain silently runs zero times in statement
    position.**
11. **Struct field visibility is not enforced.** Field-level `pub` is recorded
    but access is not restricted across modules.
12. **Trait default method bodies are rejected** (`E-TRAIT-DEFAULT`); every impl
    must supply every method.
13. **`mut` inside a pattern is not parsed** (`let (mut a, b)` is a parse
    error); only `let mut` before the whole pattern is accepted.
14. **Loop labels are not supported.**
15. **Range patterns are not supported.**
16. **Array patterns in `match` arms are not supported** (`E-CALL-119`).
17. **`comptime fn` is compile-time-only** and cannot be called at run time.
18. **`comptime let` binds a single name**; it does not destructure.
19. **Variadic type parameters have no variadic semantics** (chapter 03).
20. **`@inline`, `@deprecated`, and `@cfg` are recorded but have no effect** in
    the reference backend.

## 17. Implementation evidence

- Item parsing: `pkg/parser/parser_declarations.go` (`parseFn`, `parseStruct`,
  `parseEnum`, `parseTrait`, `parseImpl`, `parseConst`, `parseStatic`,
  `parseTypeAlias`, `parseMod`, `parseMacroDef`, `parseUse`,
  `parseComptimeLet`).
- Attribute parsing: `pkg/parser/parser.go` (`parseAttribute`).
- Statement parsing: `pkg/parser/parser_statements.go`,
  `pkg/parser/parser_expressions.go` (`parseExprStmt`, `parsePattern`).
- Item and statement checking: `pkg/sema/checker_exprs.go` (`checkStmt`,
  `checkLet`, `checkDeclaredValue`), `pkg/sema/checker_unpack.go`.
- Pattern checking and matching: `pkg/sema/checker_calls.go` (`checkPattern`),
  `pkg/sema/checker_enums.go`, `pkg/sema/checker_match_arms.go`.
- Traits and impls: `pkg/sema/checker_traitimpl.go`,
  `pkg/sema/checker_bounds.go`, `pkg/sema/checker_assoc_types.go`.
- Constants: `pkg/sema/checker_const.go`.
- Compile-time evaluation: `pkg/sema/checker_exprs.go`
  (`ComptimeIfStmt`, `ComptimeForStmt`), `pkg/sema/resolver.go`.
- Macros and metaprogramming: `pkg/meta/meta.go`, `pkg/meta/derive.go`,
  `pkg/meta/usermacros.go`, `pkg/meta/tokentree.go`,
  `pkg/parser/parser_declarations.go` (`parseMacroDef`).
- Decorators: `pkg/sema` decorator pass and `checker_decorator_test.go`.
- Executable evidence: `tests/integration/test_comptime_for.kova`,
  `test_comptime_if.kova`, `test_const_items.kova`, `test_unpack_*.kova`,
  `test_for_range.kova`, `test_for_range_step.kova`, and the acceptance programs
  under `tests/acceptance/`. The examples in this chapter were checked with the
  reference `./kova` binary during writing.
