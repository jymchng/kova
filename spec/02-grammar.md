# 02 — Grammar

This chapter is the normative grammar of Kova. It defines which token sequences
form a syntactically valid program. Static and dynamic meaning are defined in
later chapters; a program that satisfies this grammar may still be rejected by
the checker.

The grammar is derived from the hand-written recursive-descent parser in
`pkg/parser`. Where the parser accepts a spelling that the language does not
otherwise describe, the spelling is listed in §17 and in chapter 11 rather than
being silently promoted to a rule.

## 1. Notation

The grammar uses ISO/IEC 14977-style EBNF with these conventions:

| Form | Meaning |
| --- | --- |
| `x ::= y` | production `x` is defined as `y` |
| `x y` | `x` followed by `y` |
| `x \| y` | either `x` or `y` |
| `[ x ]` | `x` is optional |
| `{ x }` | `x` occurs zero or more times |
| `( x )` | grouping |
| `"x"` | the literal token or character `x` |
| `x - y` | `x` except `y` (used only in prose) |
| `(* ... *)` | a comment |

Terminals written in upper case (`IDENT`, `INT_LIT`, `STRING_LIT`, ...) are the
token classes of chapter 01. Keywords are written as quoted lower-case words
(`"fn"`, `"let"`, `"match"`). Punctuation is quoted.

A production that ends in `[ ";" ]` accepts a semicolon but does not require one.
Kova has no automatic semicolon insertion: the parser stops a construct when the
next token cannot continue it, and a semicolon is merely one token that cannot
continue most expressions. The consequences are stated in §16.

## 2. Compilation unit

A **nova** is a directory tree of source files. Each file is parsed
independently as a sequence of items:

```ebnf
nova        ::= { item }
item        ::= attributes [ "pub" ] item_body
```

A leading `pub` makes the item visible outside its module (chapter 06). There is
no `pub(crate)`, `pub(super)`, or `pub(in path)` spelling; only the bare
`pub` token is recognized.

Attributes precede visibility, so `@derive(Debug) pub struct S` and
`pub @derive(Debug) struct S` are different token sequences; only the first is
accepted.

```ebnf
attributes  ::= { attribute }
attribute   ::= AT_NAME [ "(" [ attribute_arg { "," attribute_arg } [ "," ] ] ")" ]
attribute_arg ::= IDENT ":" expr
                | expr
```

`AT_NAME` is a single lexer token whose spelling is `@` followed by an
identifier, optionally followed by `.` and another identifier: `@derive`,
`@derive_macro`, `@my.namespace`. A bare `@` is a token but not a valid
attribute. The parser does not accept `#[...]` attributes.

An attribute is syntactically an item prefix. Attributes are also accepted on
members of a `trait` and an `impl` body. They are not accepted on statements,
expressions, parameters, fields, or variants.

### 2.1 Item kinds

```ebnf
item_body   ::= fn_item
              | struct_item
              | enum_item
              | trait_item
              | impl_item
              | const_item
              | static_item
              | type_alias
              | mod_item
              | use_item
              | macro_item
              | "comptime" ( fn_item | const_item | comptime_let_item )
              | "async" fn_item
              | "extern" [ STRING_LIT ] fn_item
```

The modifiers are prefixes on an item, not independent items. `comptime fn`,
`comptime const`, and `comptime let` are accepted; `async fn` is accepted;
`extern fn` and `extern "C" fn` are accepted. A modifier cannot be combined with
another modifier in the same declaration (`async extern fn` is not a
production).

`comptime let` at item level is a compile-time binding:

```ebnf
comptime_let_item ::= "let" pattern [ ":" type ] [ "=" expr ] [ ";" ]
```

## 3. Functions

```ebnf
fn_item     ::= "fn" IDENT [ generic_params ] "(" [ params ] ")"
                [ "->" type ] [ where_clauses ] ( block | ";" )

params      ::= param { "," param } [ "," ]
param       ::= self_param
              | IDENT ":" type [ "=" expr ]

self_param  ::= "self"
              | "&" "self"
              | "&" "mut" "self"
```

A function body is either a block or a semicolon. A semicolon means the
function has no body: it is a declaration that an `impl` or a trait supplies
elsewhere, or an `extern` function implemented in another language. The parser
accepts `;` on any function; the checker decides whether a bodyless function is
allowed in that position.

`self` is only meaningful as the first parameter of a method in an `impl` or
`trait`. The three receiver forms are a by-value receiver, a shared borrow, and
a mutable borrow. A receiver is not written with a type.

An ordinary parameter is always `name : type`; the type is required. A default
value is an arbitrary expression and is evaluated at the call site when the
argument is omitted (chapter 04 §4). A trailing comma is accepted.

The parser's recovery path accepts a leading `&` before a non-`self` parameter
name and discards it; that spelling is not part of the grammar. Write the
reference in the type: `x: &T`, not `&x: T`.

## 4. Generic parameters, bounds, and where clauses

```ebnf
generic_params ::= "[" generic_param { "," generic_param } [ "," ] "]"

generic_param  ::= [ "comptime" | "const" ] IDENT ":" type [ "=" expr ]
                 | IDENT [ ":" bound { "+" bound } ] [ "=" type ]
                 | "infer" IDENT [ ":" bound { "+" bound } ]
                 | "..." IDENT

bound          ::= type

where_clauses  ::= "where" where_predicate { "," where_predicate } [ "," ]
where_predicate ::= type ":" bound { "+" bound }
                  | expr
```

A type parameter may carry bounds inline (`T: Clone + Debug`) or in a `where`
clause (`where T: Clone + Debug`). A bound is parsed as a type, so a path such as
`std::fmt::Debug` is a bound and so is a generic trait `Into[T]`.

A const parameter is written `const N: T` or `comptime N: T`; the two spellings
denote the same parameter. Its type MUST be an integer type (chapter 03 §5.2).
A default value after `=` is a compile-time expression.

An `infer` parameter is an inference-only type parameter: it may appear in the
signature but is not written by the caller. A variadic parameter is written
`...T`; the lexer produces `..` followed by `.`, and the parser joins them.

A `where` clause may contain several predicates, may be repeated, and accepts a
trailing comma. A predicate is either a trait constraint (`T: Clone`) or a
compile-time comparison (`N > 0`). The parser distinguishes them by looking for
a comparison operator after the left-hand type; see §17.

## 5. Structs

```ebnf
struct_item ::= "struct" IDENT [ generic_params ] [ where_clauses ]
                ( ";" | "{" [ struct_field { [ "," ] struct_field } [ "," ] ] "}" )

struct_field ::= [ "pub" ] IDENT ":" type [ "=" expr ]
```

A `struct` with a semicolon and no body is an opaque or forward declaration.
A field may be `pub`, may have a default value, and is written `name: type`.
There is no tuple-struct declaration form (`struct Pair(i32, i32);`); tuple
values are written with the tuple type `(i32, i32)` instead.

## 6. Enums

```ebnf
enum_item   ::= "enum" IDENT [ generic_params ] [ where_clauses ]
                "{" { enum_variant [ "," ] } "}"

enum_variant ::= IDENT [ variant_payload ] [ "=" expr ]

variant_payload ::= "(" [ type { "," type } [ "," ] ] ")"
                  | "{" [ variant_field { [ "," ] variant_field } [ "," ] ] "}"

variant_field ::= IDENT ":" type
```

A variant is unit (`Empty`), tuple (`Circle(f64)`), or struct
(`Square { side: f64 }`). An optional `= expr` gives an explicit discriminant.
Variant fields are not `pub` and have no defaults.

## 7. Traits

```ebnf
trait_item  ::= "trait" IDENT [ generic_params ]
                [ ":" bound { "+" bound } ]
                [ where_clauses ]
                "{" { trait_member } "}"

trait_member ::= attributes [ "pub" ]
                 ( fn_item | const_item | assoc_type )

assoc_type  ::= "type" IDENT [ ":" bound { "+" bound } ] [ "=" type ] [ ";" ]
```

The optional `:` list after the trait name declares supertraits. A trait member
is a function, an associated constant, or an associated type. A function member
may syntactically have a body or end in `;`. A body in a trait is parsed as a
default method, but default-method dispatch is not implemented in this version:
the checker rejects it with `E-TRAIT-DEFAULT` and asks for a signature plus an
implementation in every impl (chapter 11).

An associated type is `type Item`, optionally with bounds and a default:
`type Item: Copy = i32`. The `=` is optional in a trait, because the trait may
leave the type to its implementations; it is required in an `impl`.

## 8. Implementations

```ebnf
impl_item   ::= "impl" [ generic_params ] type [ "for" type ]
                [ where_clauses ]
                "{" { impl_member } "}"

impl_member ::= attributes [ "pub" ] [ "async" | "comptime" ]*
                ( fn_item | assoc_type )
```

`impl Type { ... }` declares inherent methods for `Type`.
`impl Trait for Type { ... }` implements `Trait` for `Type`. The trait is the
type before `for`; the implementing type is the type after it. Generic
parameters precede both, as in `impl[T] Wrapper[T] { ... }`.

An impl member is a function or an associated type. The parser accepts `async`
and `comptime` before a member function; the checker decides whether the
modifier is meaningful for that method.

## 9. Constants, statics, and type aliases

```ebnf
const_item  ::= "const" IDENT [ ":" type ] "=" expr [ ";" ]

static_item ::= "static" [ "mut" ] IDENT ":" type "=" expr [ ";" ]

type_alias  ::= "type" IDENT [ generic_params ] "=" type [ ";" ]
```

A constant's type annotation is optional; the checker infers it from the
initializer. A static requires both a type and an initializer. `static mut`
is parsed as a mutable global declaration; in this version the checker does not
resolve uses of a `static`, so a program that reads or writes one reports an
undefined name (chapter 11).

A `const` is an item. It is not a statement: writing `const` inside a block is
`E-PARSE-003` and the declaration is consumed for recovery. Use `let` for a
local binding.

A type alias is transparent (chapter 03 §4). Generic aliases are accepted.

## 10. Modules

```ebnf
mod_item    ::= "mod" IDENT ( ";" | "{" { item } } | ε )
```

A `mod` declares a child module. With `;`, the module's source is loaded from
the file system. With a braced body, the body is an item list parsed in place.
The terminator is optional in the reference parser; the bare `mod name` form is
accepted as a file module. Chapter 06 defines loading and visibility.

## 11. Use declarations

```ebnf
use_item    ::= "use" use_tree { "," use_tree } [ ";" ]

use_tree    ::= use_prefix [ "as" IDENT ]

use_prefix  ::= use_segment { "::" use_segment }
                [ "::" ( "*" | "{" [ use_tree { "," use_tree } [ "," ] ] "}" ) ]

use_segment ::= IDENT | "self" | "super" | "nova"
```

A use tree names an item, a module, a glob, or a group. `self` denotes the
current module, `super` the parent module, and `nova` the nova root. `crate` is
deliberately not a path prefix; it is an ordinary identifier that the parser
rejects with `E-NAME-008` and a message naming `nova::`.

An alias binds the imported name: `use std::io as io`. An alias may follow a
group or a glob as well as a plain path. A group entry is itself a full use
tree, so `use a::{b as c, d::e}` is accepted.

## 12. Macros

```ebnf
macro_item  ::= "macro" IDENT "(" [ macro_param { "," macro_param } ] ")"
                "{" { expr [ ";" ] } "}"

macro_param ::= "$" IDENT ":" IDENT
              | "$" "(" "$" IDENT ":" IDENT ")" [ "," | ";" ] ( "*" | "+" )
```

A macro parameter is a `$name:fragment` pair. A repetition parameter is
`$($name:fragment)sep*` or `$($name:fragment)sep+`, where `sep` is a comma or a
semicolon. The body is a sequence of expressions; `$name` inside the body is a
substitution, and `$($name)sep*` is a repetition. The parser does not accept
item templates in a macro body.

A macro is invoked with `name!(...)`, `name![...]`, or `name!{...}`, and outside
a macro body also with `$name!(...)`. The arguments are comma-separated
expressions. The parser reads one expression per argument and stops at the first
token that is not a comma or the closing delimiter; a macro argument list
therefore uses the same expression grammar as a call.

## 13. Types

```ebnf
type        ::= projection
              | dyn_type
              | ref_type
              | ptr_type
              | array_type
              | slice_type
              | tuple_type
              | fn_type
              | fn_trait_type
              | self_type
              | named_type

projection  ::= "<" type [ "as" trait_path ] ">" "::" IDENT
              | "Self" "::" IDENT

dyn_type    ::= "dyn" type

ref_type    ::= "&" [ "mut" ] type
ptr_type    ::= "*" [ "mut" ] type

array_type  ::= "[" type ";" expr "]"
slice_type  ::= "[" type "]"

tuple_type  ::= "(" ")"
              | "(" type "," { type "," } ")"

fn_type     ::= "fn" "(" [ type { "," type } [ "," ] ] ")" [ "->" type ]

fn_trait_type ::= ( "Fn" | "FnMut" | "FnOnce" )
                  "(" [ type { "," type } [ "," ] ] ")" [ "->" type ]

self_type   ::= "Self"

named_type  ::= path [ type_args ]

type_args   ::= "[" [ type_arg { "," type_arg } [ "," ] ] "]"
              | "<" [ type_arg { "," type_arg } [ "," ] ] ">"

type_arg    ::= type | INT_LIT | "true" | "false"

trait_path  ::= IDENT { "::" IDENT }
```

A projection names an associated type: `<T as Trait>::Item` or `<T>::Item` when
the trait is determined by `T`'s bounds. `Self::Item` is the projection for the
current impl's owner type.

A `dyn` type denotes a trait object. The parser accepts `dyn` before any type
and stores the marker on a named type; the checker requires the inner type to be
a trait (chapter 03 §8).

An array type has a compile-time length expression. A slice type is written
`[T]` and is normally used behind a reference (`&[T]`, `&mut [T]`). `[T]` by
itself is a type but not a sized value type (chapter 03 §5.5).

`fn(T) -> R` is a function pointer type. `Fn(T) -> R`, `FnMut(T) -> R`, and
`FnOnce(T) -> R` are the built-in callable trait types. The parenthesized
parameter list is part of the type, not a call.

Named type arguments are written with brackets in Kova: `Vec[i32]`,
`HashMap[String, i32]`, `Buffer[i32, 3]`. Angle brackets are accepted as a
compatibility spelling in type position: `Vec<i32>`. The two spellings are
equivalent; the bracket spelling is primary and is the one new code SHOULD use.
In an angle-bracket list, `>>` closes two nested lists; the parser splits the
token.

A type argument may be a type, an integer literal, or a boolean literal. The
literal forms are compile-time value arguments for const generic parameters.
A string literal is not accepted in type-argument position, although an
expression turbofish accepts one (§14.3).

### 13.1 Paths

```ebnf
path        ::= path_head { "::" IDENT }
path_head   ::= IDENT | "nova"
```

`nova::` names the nova root. A path whose first segment is `crate` is rejected
with `E-NAME-008`. `Self` is not a path head in this production; it is handled
by `self_type`, `projection`, and the expression productions.

## 14. Expressions

```ebnf
expr        ::= range_expr

range_expr  ::= or_expr [ ( ".." | "..=" ) [ or_expr ] [ ".." or_expr ] ]

or_expr     ::= and_expr { "||" and_expr }
and_expr    ::= equality { "&&" equality }
equality    ::= comparison { ( "==" | "!=" ) comparison }
comparison  ::= bitor { ( "<" | ">" | "<=" | ">=" ) bitor }
bitor       ::= bitxor { "|" bitxor }
bitxor      ::= bitand { "^" bitand }
bitand      ::= shift { "&" shift }
shift       ::= add { ( "<<" | ">>" ) add }
add         ::= mul { ( "+" | "-" ) mul }
mul         ::= unary { ( "*" | "/" | "%" ) unary }

unary       ::= ( "-" | "!" | "&" [ "mut" ] | "*" | "move" | "await" ) unary
              | postfix

postfix     ::= primary { postfix_op }

postfix_op  ::= "(" [ call_args ] ")"
              | "." ( IDENT | keyword_field | INT_LIT | tuple_index_float )
                [ "(" [ call_args ] ")" [ turbofish ] ]
              | "[" index_or_slice "]"
              | "?"
              | "." "await"
              | "as" type
```

Assignment is not an expression. It is a statement form (§15.1). This is why
`parseExpr` stops at a range: `a = b` is parsed by the statement parser, and an
assignment cannot appear where a value is required.

### 14.1 Primary expressions

```ebnf
primary     ::= literal
              | path [ turbofish ] [ struct_literal ]
              | "Self" [ "::" IDENT { "::" IDENT } ] [ turbofish ]
                [ struct_literal ]
              | "(" ")"
              | "(" expr ")"
              | "(" expr "," [ expr { "," expr } [ "," ] ] ")"
              | "[" array_body "]"
              | block
              | if_expr
              | for_expr
              | while_expr
              | loop_expr
              | try_expr
              | match_expr
              | closure
              | "async" ( block | closure )
              | macro_call

literal     ::= INT_LIT | FLOAT_LIT | STRING_LIT | RAW_STRING
              | BYTE_STRING | RAW_BYTE_STRING | CHAR_LIT
              | "true" | "false" | "null" | FSTRING_LIT
```

A parenthesized expression `(e)` is the expression `e`; a one-element tuple
requires a trailing comma, `(e,)`. `()` is the unit value.

`null` is parsed as the identifier `null` and resolved by the checker as the
null value of a pointer-like type (chapter 03 §4.5).

### 14.2 Blocks and control flow as expressions

```ebnf
block       ::= "{" { statement } "}"

if_expr     ::= "if" if_head block [ "else" ( if_expr | block ) ]
if_head     ::= expr
              | "let" pattern "=" expr [ "if" expr ]

for_expr    ::= "for" pattern "in" expr block

while_expr  ::= "while" expr block
loop_expr   ::= "loop" block

try_expr    ::= "try" block { catch_clause } [ "finally" block ]
catch_clause ::= "catch" ( IDENT | "_" ) ":" type block

match_expr  ::= "match" expr "{" { match_arm } "}"

match_arm   ::= pattern { "|" pattern } [ "if" expr ] "=>"
                ( block | statement | expr ) [ "," ]
```

A block's value is its final expression statement when that statement has no
semicolon; otherwise the block's value is unit. Every statement in a block is
described in §15.

`if let pattern = scrutinee { ... }` is sugar for a `match` with a wildcard
failure arm (chapter 05 §7). `while let` is sugar for a `loop` containing that
match. The sugar is desugared at parse time, so its scoping and ownership are
exactly the `match`'s.

`while` and `loop` are accepted in expression position only so the parser can
report a useful diagnostic: `E-EXPR-EMPTY` says that a loop that may run zero
times has no value and that a `for` expression collects. They do not produce a
value.

`try` is both a statement and an expression. The value of the expression is the
value of the selected `catch` block; a `try` with only `finally` and no `catch`
is rejected at parse time (`E-PARSE-006`).

`match` arms are separated by commas, but the comma after a block-bodied arm is
optional. An arm body may be a block, a single `return`/`break`/`continue`
statement, or an expression.

### 14.3 Paths, turbofish, and struct literals

```ebnf
turbofish   ::= "[" [ turbofish_arg { "," turbofish_arg } [ "," ] ] "]"
             |  "::" "<" type { "," type } [ "," ] ">"

turbofish_arg ::= type
                | INT_LIT
                | "true" | "false"
                | STRING_LIT
                | "-" expr

struct_literal ::= "{" [ field_init { "," field_init } [ "," ] ] "}"

field_init  ::= IDENT ( ":" | ":=" ) expr
```

A path expression may carry explicit generic arguments: `id[i32](1)`,
`Vec::new[i32]()`, `Ok[i32, String](42)`. The bracket spelling is the primary
turbofish, and the angle spelling `Ok::<i32, String>(42)` is accepted for the
same construct: the `::<` form parses into exactly the same arguments, so the
two spellings are interchangeable and neither is preferred by the language. In
expression position the angle form is only recognized after `::`, which is why
`a < b` stays a comparison and needs no lookahead. A list may not be empty
(`Ok::<>(1)` is an error), and two lists on one constructor (`Ok[i32]::<i32>`)
are an error rather than a silent choice between them.

A `.` after a type name is not a path continuation: the member there is an
associated item, which is reached with `::`, so `Vec.new()` is not a call and
`Vec.new` is not a field access (chapter 04 §5.2 reports both with
`E-TYPE-046`).

The parser commits a `[` to a turbofish only when the bracket contains
type-like tokens and is followed by `(`, or when the path's last segment starts
with an upper-case letter and the bracket is followed by a struct literal, a
`::` segment, or a token that does not continue an expression. Otherwise the
bracket is an index. This is what makes `xs[0]` an index and `id[i32](1)` a
generic call; see §17.

A struct literal is recognized only when the `{` is followed by `}` or by
`IDENT :`. This is what keeps `if x { ... }`, `while x { ... }`, and
`match x { ... }` from being read as struct literals. Consequently a struct
literal MUST write `field: value`; the shorthand `Point { x, y }` is not
accepted. The `:=` separator is accepted as an alternate spelling of `:`, but
only when the `=` is directly adjacent to the colon.

A path expression without a following struct literal is an identifier or a
qualified name. `Self { ... }` and `Self::assoc` are accepted in an `impl`
context and are resolved by the checker to the impl's owner type.

### 14.4 Arrays and comprehensions

```ebnf
array_body  ::= expr [ ";" expr ]
              | expr { "," expr } [ "," ]
              | expr comprehension_clause { comprehension_clause }

set_or_map_comprehension ::= "{" expr "for" clause_list "}"          (* set   *)
                           | "{" expr ":" expr "for" clause_list "}" (* map   *)
tuple_comprehension       ::= "(" expr "for" clause_list ")"         (* tuple *)

comprehension_clause ::= "for" pattern "in" expr { "if" expr }
clause_list          ::= comprehension_clause { comprehension_clause }
```

An array literal is a comma-separated list (`[1, 2, 3]`), a repeat form
(`[0; 8]`), or a comprehension (`[x * 2 for x in xs if x > 0]`). The empty array
`[]` is not accepted by the parser; use `Vec::new()` or a typed empty array
binding.

A comprehension has four spellings and the bracket decides the collection:
`[..]` produces a `Vec<T>`, `{..}` a `Set<T>`, `{k: v ..}` a `HashMap<K, V>`, and
`(..)` a fixed-length tuple. Every spelling takes several `for` clauses and
several `if` filters per clause (§8.4 of chapter 4), except the tuple form, which
takes exactly one clause and no filter.

A brace followed by `for` as its first token is a block whose statement is a
loop, not a comprehension: a comprehension always writes its value expression
before the `for` that walks for it. A `;` at the brace's own nesting level before
any `for` likewise settles the token as a block, which is what leaves an ordinary
`{ .. }` block meaning what it always meant.

### 14.5 Indexing and slicing

```ebnf
index_or_slice ::= expr
                 | ( ".." | "..=" ) [ or_expr ] [ ".." or_expr ]
                 | expr ( ".." | "..=" ) [ or_expr ] [ ".." or_expr ]
```

`xs[i]` indexes. `xs[lo..hi]`, `xs[lo..=hi]`, `xs[lo..]`, `xs[..hi]`,
`xs[..=hi]`, and `xs[..]` slice. A stepped slice `xs[lo..hi..step]` is parsed
but the checker requires the step to be `1` (`E-SLICE-STEP`); a slice is
contiguous. The bounds are checked at run time.

A range expression used as an ordinary value is rejected by the checker: `..`
is only a `for` domain (and a slice suffix), not a first-class value. The parser
still builds a range node so the diagnostic can name the construct.

### 14.6 Closures

```ebnf
closure     ::= [ "move" ] ( "|" [ closure_params ] "|" | "||" )
                [ "->" type ]
                ( block | expr )

closure_params ::= closure_param { "," closure_param } [ "," ]
closure_param  ::= IDENT [ ":" type ]
```

A closure is `|x| expr`, `|x: i32| -> i32 { ... }`, or `|| expr`. A `move`
prefix captures by value. `async |x| ...` and `async || ...` are async closures.
An `async { ... }` block is parsed as a block expression; the checker treats it
as an async block.

### 14.7 Macro calls

```ebnf
macro_call  ::= ( IDENT | "$" IDENT ) "!" macro_delimiters
macro_delimiters ::= "(" [ expr { "," expr } ] ")"
                   | "[" [ expr { "," expr } ] "]"
                   | "{" [ expr { "," expr } ] "}"
```

### 14.8 Field and method access

`a.b` is a field access. `a.0` and `a.0.0` are tuple-field accesses; the lexer
scans `0.0` as one float literal, and the parser splits a float of the exact
form `digits.digits` into two tuple indexes. `a.m(args)` is a method call.
`a.await` is a postfix await. A small set of keywords (`type`, `fn`, `struct`,
`impl`, `match`, `async`, `await`, `self`, `Self`, `mut`, `as`, `where`, ...) is
accepted after `.` as a field or method name, so macros can write
`input.fields[0].type`.

A method call's explicit generic arguments are written **after** the argument
list: `recv.method(args)::[T]`. The spelling `recv.method[T](args)` is parsed as
an index followed by a call and is not a method turbofish.

## 15. Statements

```ebnf
statement   ::= let_stmt
              | comptime_stmt
              | return_stmt
              | break_stmt
              | continue_stmt
              | while_stmt
              | loop_stmt
              | for_stmt
              | if_stmt
              | match_stmt
              | try_stmt
              | with_stmt
              | block
              | expr_stmt

let_stmt    ::= "let" [ "mut" ] pattern [ ":" type ] [ "=" expr ] [ ";" ]

comptime_stmt ::= "comptime" ( let_stmt | comptime_if | comptime_for )

comptime_if ::= "if" expr block [ "else" ( comptime_if | block ) ]
comptime_for ::= "for" IDENT "in" expr block

return_stmt ::= "return" [ expr ] [ ";" ]
break_stmt  ::= "break" [ expr ] [ ";" ]
continue_stmt ::= "continue" [ ";" ]

while_stmt  ::= "while" while_head block
while_head  ::= expr
              | "let" pattern "=" expr [ "if" expr ]

loop_stmt   ::= "loop" block

for_stmt    ::= "for" pattern "in" expr block

if_stmt     ::= "if" if_head block [ "else" ( if_stmt | block ) ]

match_stmt  ::= "match" expr "{" { match_arm } "}"

try_stmt    ::= "try" block { catch_clause } [ "finally" block ]

with_stmt   ::= "with" with_binding { "," with_binding } block
with_binding ::= [ "mut" ] IDENT "=" expr

expr_stmt   ::= expr [ assign_op expr ] [ ";" ]
assign_op   ::= "=" | "+=" | "-=" | "*=" | "/=" | "%="
              | "&=" | "|=" | "^=" | "<<=" | ">>="
```

A `let` without an initializer declares an uninitialized binding; the checker
requires it to be assigned before use. The pattern may be a name, a tuple, an
array, a struct, or an enum pattern (chapter 05 §6). `let mut` makes the binding
mutable; `mut` is not accepted inside a destructuring pattern in the reference
parser (`let (mut a, b) = ...` is a syntax error).

`return` and `break` take an optional value. `break` with a value is how a
`loop` yields a value in the checker; see chapter 04 §7. There are no loop
labels.

`comptime if` and `comptime for` are compile-time statements. `comptime for`
requires a range expression (or a single expression, treated as `0..expr`) and
unrolls its body at compile time.

`with` binds one or more resources and releases them when the block exits by
any edge. A binding is `name = expr` or `mut name = expr`; `_` is rejected
because cleanup needs a name to call `close` on. `async with` is parsed and
reported as `E-WITH-ASYNC`.

`try`/`catch`/`finally` is one node in both statement and expression position.
A `catch` clause requires a binding (or `_`) and a type; dispatch is static by
that type. `finally` runs on every exit edge.

### 15.1 Assignment

Assignment is a statement, not an expression. The target is an arbitrary
expression parsed at range precedence, and the checker requires it to be a
place. Compound assignment is spelled `+=`, `-=`, `*=`, `/=`, `%=`, `&=`, `|=`,
`^=`, `<<=`, `>>=`. There is no `**=` or `&&=`.

Simultaneous assignment is written with a tuple target:
`(a, b) = (b, a)`. The parser sees a parenthesized expression target followed by
`=`. Array destructuring assignment uses an array pattern in the same position.

## 16. Newlines, semicolons, and block values

Kova has no automatic semicolon insertion and no significant newline token in
the normal grammar. A newline is whitespace. The parser stops a construct when
the next token cannot continue it; a semicolon is accepted and ignored in most
statement positions.

Consequences that are normative:

1. An expression continues across a newline when the next token can continue it.
   `let a = 1` followed by `+ 2` is one initializer, `1 + 2`. A `.field` or
   `.method()` on the next line continues the expression.
2. A call or index bracket at the start of a new line does **not** continue the
   previous expression. `f()` followed by `(g())` is two statements, and
   `let a = [0, 0]` followed by `(a[0], b) = ...` is an assignment, not a call
   on the array. A `(` or `[` on the same line as the callee does continue it,
   including a multi-line argument list.
3. A block's value is its last expression statement if that statement has no
   semicolon. A trailing `if`, `match`, `block`, or `for` expression delivers
   its value; a trailing `let`, `return`, `break`, `continue`, `while`, or
   `loop` does not.
4. Trailing commas are accepted in parameter lists, generic parameter lists,
   call arguments, array and tuple literals, struct literals, enum variants,
   match arms, use groups, and where clauses.
5. A semicolon after an item is accepted where the item grammar shows it; a
   stray semicolon at top level or in a module body is skipped.

## 17. Precedence and associativity

From tightest to loosest:

| Level | Operators / forms | Associativity |
| --- | --- | --- |
| 1 | postfix: call `()`, field `.`, method, index/slice `[]`, `?`, `.await`, `as` | left |
| 2 | prefix: `-`, `!`, `&`, `&mut`, `*`, `move`, `await` | right (prefix) |
| 3 | `*`, `/`, `%` | left |
| 4 | `+`, `-` | left |
| 5 | `<<`, `>>` | left |
| 6 | `&` | left |
| 7 | `^` | left |
| 8 | `\|` | left |
| 9 | `<`, `>`, `<=`, `>=` | left |
| 10 | `==`, `!=` | left |
| 11 | `&&` | left |
| 12 | `\|\|` | left |
| 13 | `..`, `..=` (with optional step) | non-associative |
| 14 | assignment (statement only) | right |

The comparison operators are left-associative in the reference parser, so
`a < b < c` parses as `(a < b) < c` and is then rejected by the checker because
`bool` is not comparable with the operand type. Equality is likewise
left-associative. There is no chained-comparison special case.

`as` is a postfix operator, so it binds tighter than any binary operator:
`x as i64 + 1` is `(x as i64) + 1`, and `-x as i64` is `-(x as i64)`.
`?` is postfix and binds to the expression immediately before it.

A range has no left-associative chaining. `a..b..c` is the stepped range with
step `c`; `a..b..c..d` is not a production.

## 18. Ambiguities and accepted legacy spellings

The following rules describe how the reference parser resolves constructs that
could otherwise be read two ways. They are normative for this version.

### 18.1 Bracket versus angle generics

- Type arguments use `[T]` as the primary spelling; `<T>` is accepted in type
  position only.
- In a nested angle-bracket type, `>>` closes two lists. The parser splits the
  token and pushes a synthetic `>` back for the outer list.
- An expression path uses `[T]` only. `::<T>` is not accepted.
- A `[` after an expression is a turbofish only under the lookahead rule in
  §14.3; otherwise it is an index.

### 18.2 `..` as rest versus range

In pattern position, `..` is always a rest element and never a range. A range
pattern `1..=5` is not a pattern form; the parser reports `expected '=>', found
..=` and the checker's fallback message suggests a guard. In expression
position, `..` is a range and is accepted only as a `for` domain or a slice
suffix. In a type-argument list, `..` is not a range.

### 18.3 `try` and `with`

`try` is both a statement and an expression; the same node is used in both
positions. `with` is statement-only. `async with` is parsed and reported as
`E-WITH-ASYNC`; it is not an alternate spelling of `with`.

### 18.4 `for` as an expression

A `for` in statement position discards its body values. A `for` in expression
position collects one element per iteration into a `Vec<T>`. The grammar is the
same; the position decides the node. `while` and `loop` in expression position
are parsed and rejected with `E-EXPR-EMPTY`, because they may run zero times
and have no value.

### 18.5 `if let` and `while let`

Both are sugar. The parser desugars them at parse time into `match` and `loop`
nodes, so there is no separate runtime form. An `if let` used as a value needs
an `else`, because the desugared match needs a value for the failure arm.

### 18.6 Struct literals and block braces

A `{` is a struct literal only when it is `{}` or begins with `IDENT :`.
Therefore:

- `if x { ... }` parses the condition as `x`, not as a struct literal `x { ... }`.
- `match x { ... }` parses the scrutinee as `x`.
- `for x in xs { ... }` parses the iterable as `xs`.
- A genuine struct literal in a condition needs parentheses or a binding:
  `if (Point { x: 1 }).x > 0 { ... }`.

### 18.7 Method turbofish order

A method's explicit type arguments follow the argument list:
`recv.method(args)::[T]`. The call-like spelling `recv.method[T](args)` is
parsed as indexing and then calling the result, which is almost always a type
error.

### 18.8 `where` predicate detection

A `where` predicate is a trait constraint when the left-hand type is followed by
`:`, and a compile-time predicate when it is followed by a comparison operator.
The parser first tries an expression parse for the comparison forms, backtracks
on failure, and otherwise parses `type : bounds`. A predicate that is neither
is `E-WHERE-PARSE`.

### 18.9 Reserved but unparsed words

`ref` and `unreachable` are reserved keywords (chapter 01 §4) but have no
expression or pattern production in this version. Writing `ref x` or
`unreachable` in expression position is `E-PARSE-016` (`expected expression`).
They remain reserved so a future version can give them meaning without breaking
existing programs.

### 18.10 `crate::` (`E-NAME-008`)

`crate` is an ordinary identifier, not a keyword. A path whose first segment is
`crate` is rejected by every path parser with `E-NAME-008`, whose message names
`nova::` as the replacement. This is a deliberate compatibility diagnostic, not
a grammar production.

## 19. Implementation evidence

- Top-level items and attributes: `pkg/parser/parser.go` `ParseFile`,
  `parseAttributes`, `parseAttribute`; `pkg/parser/parser_declarations.go`
  `parseItem`, `parseItemInner`.
- Functions, parameters, generics, where clauses: `parseFn`, `parseParam`,
  `parseGenericParams`, `parseWhereClauses`, `parseWherePredicate`.
- Structs, enums, traits, impls: `parseStruct`, `parseEnum`, `parseTrait`,
  `parseImpl`, `parseAssocType`.
- Constants, statics, aliases, modules, use trees: `parseConst`, `parseStatic`,
  `parseTypeAlias`, `parseMod`, `parseModuleBody`, `parseUse`, `parseUsePath`.
- Macros: `parseMacroDef`, `parseMacroArgs`, and the `OpDollar` branches of
  `parsePrimary`.
- Types: `pkg/parser/parser_types.go` `parseTypePrec`, `isPrimitiveName`,
  `isFnTraitName`, `canStartType`, `isKeywordUsableAsField`.
- Statements and patterns: `pkg/parser/parser_statements.go` `parseStmt`,
  `parseLet`, `parseWhile`, `parseLoop`, `parseFor`, `parseIfLike`,
  `parseMatchStmt`, `parseMatchArm`, `parsePattern`, `parsePatternAtom`,
  `parseComptimeIf`, `parseComptimeFor`.
- Expressions: `pkg/parser/parser_expressions.go` `parseExpr`, `parseRange`,
  `parseIndexOrSlice`, the precedence functions `parseOr` through `parseMul`,
  `parseUnary`, `applyPostfix`, `parseCallArgs`, `parsePrimary`, `parseClosure`,
  `parseTurbofishMaybe`, `parseStructLitBody`.
- `try` and `with`: `pkg/parser/parser_try.go` `parseTryCatch`,
  `parseCatchClause`; `pkg/parser/parser_with.go` `parseWith`, `parseAsyncWith`.
- Executable evidence: `tests/integration/` (one fixture per feature),
  `tests/acceptance/` (multi-feature programs), and the parser unit tests under
  `pkg/parser/*_test.go`.
- Verified during writing: a program using generic structs and impls, enum
  tuple/struct variants, `match`, slices, closures, `if`/`match` expressions,
  `comptime if`/`comptime for`, comprehensions, `Fn(i32) -> i32`, const
  generics, `@derive(Debug)`, and `macro double($x:expr)` type-checks with the
  reference `./kova` binary.

## 20. Grammar deviations and known limits

The following are accepted or rejected by the parser in ways that a reader
might not expect. They are recorded here and in chapter 11.

- `[]` is not an empty array literal; `[` immediately requires an expression.
- Struct-literal shorthand (`Point { x, y }`) is not accepted; write
  `Point { x: x, y: y }`.
- A struct literal with a comptime-only turbofish (`Arr[3] { ... }`) is not
  recognized by the turbofish lookahead unless the bracket also contains a
  type argument or is followed by `(`. Use inference (`Arr { ... }`) or a typed
  binding.
- `let (mut a, b) = ...` is not accepted; `mut` is only allowed after `let`.
- `ref` patterns and `ref` expressions are not implemented.
- `unreachable` is reserved but not parsed; use `panic(...)` (chapter 10).
- Range patterns (`1..=5`) are not a pattern form; use a guard.
- There are no loop labels, `break 'label`, or `continue 'label`.
- There is no `unsafe` block, `async` block node distinct from a block, or
  `await` in a `for` header beyond the ordinary expression grammar.
- `async with` is diagnosed, not supported.
- `pub` has no restricted forms (`pub(crate)`, `pub(super)`).
- A trait method signature requires `;` (or a body); a missing terminator is
  `E-PARSE-018`.
- A trait method body is parsed but rejected with `E-TRAIT-DEFAULT`; declare
  the signature and implement it in every impl.
- `static` and `static mut` are parsed but their uses are not resolved by the
  checker in this version (`E-TYPE-035`, undefined name).
- A macro body is a sequence of expressions; item-generating macros are not
  part of this grammar.
- `extern` accepts an optional string literal; the parser also consumes a `-`
  after `extern` as a recovery quirk. Only `extern "C" fn` has defined meaning
  (chapter 08).
