# 00 — Conventions

This chapter defines the vocabulary and source model used by every later
chapter. It is normative unless marked informative.

## 1. Specification units

A **program** is a *nova*: a directory tree of Kova source files plus the
standard library it imports. A **nova** is the unit of compilation. A **module**
is a named collection of items; every source file declares one module, and an
inline `mod` body declares a nested module. The **root module** is the module
of the entry file (`main.kova`, `lib.kova`, or the file named on the command
line).

A **source file** is a sequence of bytes, conventionally UTF-8. The compiler
treats the file as bytes for spans and lexing; identifiers are ASCII, a
character literal decodes one UTF-8 scalar value, and string contents are byte
sequences. An invalid UTF-8 byte outside a string or comment is a lexical error
(`E-LEX-005`); inside a string it is preserved as a byte, because Kova strings
are byte strings with UTF-8 conventions. A UTF-8 byte-order mark at the start
of a file is not skipped; its bytes are not valid token starts (chapter 01 §1).

> Informative: the lexer stores the file content as a Go `string` (arbitrary
> bytes), and `pkg/source` resolves byte offsets to 1-based line and column.

## 2. Positions and spans

A **position** identifies a byte in a source file by:

- `File`: the path the compiler was given (or the module's synthetic path);
- `Line`: 1-based line number, counting `\n`;
- `Column`: 1-based byte column within the line;
- `Offset`: 0-based byte offset from the start of the file.

A **span** is a half-open range `[Start, End)` between two positions. Every
syntax node, token, and diagnostic carries a span. A diagnostic identifies the
span it reports; the reference renderer marks the span's start with a caret
(chapter 09 §2.1). When a condition involves two locations (for example a move
and a later use), the diagnostic carries a **related span** as well.

The end position of a span is the position immediately after the last byte of
the construct. An empty span (Start == End) is legal and denotes a point.

## 3. Names and identifiers

Identifiers are ASCII: an identifier starts with `[A-Za-z_]` and continues with
`[A-Za-z0-9_]`. Kova has no Unicode identifiers. A name that is a reserved
keyword (see `01-lexical.md` §4) is a token but not an identifier; using one
where a name is required is a syntax error that names the keyword.

Names are case-sensitive. `Self` (capital S) is a keyword and a type name;
`self` (lowercase) is the receiver keyword and an ordinary value name in
method bodies.

## 4. Compilation model

The reference implementation is a pipeline:

```
source bytes
  -> lexer        tokens + spans
  -> parser       surface AST
  -> resolver     module graph, symbol tables, type declarations
  -> checker      type checking, HIR lowering (no ownership or borrow pass)
  -> LLVM emitter textual LLVM IR
  -> llc-19       object file
  -> gcc          native executable, linked against libc
```

The first four stages are the **front end**; they MUST reject a non-conforming
program before any machine code is produced. The emitter and runtime MUST
preserve the semantics in `04`, `07`, and `08`.

> Informative: the compiler's driver is `cmd/kova`; the checker is `pkg/sema`;
> the emitter is `pkg/codegen/llvm`; the runtime is Kova source under
> `std/runtime/`, pulled into the program's own module by `pkg/rtsrc` (chapter
> 08 §5.1). There is no C runtime.

## 5. Diagnostics

A diagnostic has a severity, a stable code, a primary span, a message, optional
notes, and an optional related span. It is rendered as:

```
<file>:<line>:<column>: <severity>[<CODE>]: <message>
```

Examples:

```
main.kova:3:9: error[E-TYPE-002]: cannot assign i64 to i32
main.kova:7:1: warning[W-MATCH-002]: unreachable match arm
```

Notes and related spans follow the primary line, indented or prefixed by the
renderer. Severity is `error`, `warning`, or `note`. Every error and warning
MUST carry a registered code; a note carries no code. The complete registry and
the rules for adding codes are in `09-diagnostics.md`.

A conforming implementation MUST make forward progress on malformed input and
MUST stop after a finite number of parse diagnostics for one file (the
reference limit is 1000; chapter 09 §6.3). It MUST NOT repeat a diagnostic with
the same span and message.

## 6. Terms

| Term | Meaning |
| --- | --- |
| **item** | A top-level declaration: `fn`, `struct`, `enum`, `trait`, `impl`, `const`, `static`, `type`, `mod`, `use`, `macro`. |
| **statement** | A construct inside a block: `let`, expression statement, assignment, `return`, `break`, `continue`, `while`, `loop`, `for`, `if`, `match`, `comptime if`, `comptime for`, `with`, `try`. |
| **expression** | A construct that produces a value or diverges. |
| **pattern** | A construct that tests and binds parts of a value. |
| **binding** | A name introduced by `let`, a parameter, a pattern, a `for` header, a closure parameter, or a `with` clause. |
| **place** | An expression that denotes storage: a local, a field, an index, a dereference. |
| **value** | The result of evaluating an expression. |
| **type** | A static classification of values. |
| **trait** | A named set of method signatures and associated types. |
| **impl** | A declaration that supplies a trait's members for a type, or inherent methods for a type. |
| **nova** | A compilation unit: a directory tree of modules. |
| **module** | A namespace of items, backed by one source file or one inline `mod` body. |
| **monomorphization** | Replacing a generic item with a concrete copy for each type argument set. |
| **move** | Transferring ownership of a value from one binding to another. |
| **borrow** | A temporary reference (`&T` or `&mut T`) to a value without transferring ownership. |

## 7. Normative and informative text

A paragraph is normative if it uses a requirement keyword or states a rule
about accepted programs or observable behaviour. A paragraph beginning with
"Informative:" or labelled "Implementation note" is explanatory and does not
by itself define conformance.

Grammar fragments in this specification use the notation of `02-grammar.md`
§2. A grammar fragment that appears in another chapter is normative and is
repeated in full in chapter 02.

## 8. Conformance and evidence

The specification's own examples are checked by `spec/check.sh`. The broader
conformance matrix in `11-conformance.md` maps each feature to integration and
acceptance tests. A feature is **conforming** only when:

1. this specification states its rule;
2. at least one executable test exercises the rule; and
3. the test passes on the reference compiler.

A feature that is implemented but unspecified is a documentation defect; a
feature that is specified but unimplemented is a conformance defect. Both are
listed in chapter 11.
