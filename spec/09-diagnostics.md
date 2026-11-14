# 09 — Diagnostics

This chapter defines how a Kova implementation reports conditions it cannot
accept: the structure of a diagnostic, the rendered form, severity and
compilation behavior, the stable code registry, ordering and related locations,
and the limits on diagnostic output. The syntax and static rules that produce
the conditions are specified in chapters 01–08; this chapter is about the
messages themselves.

The key words MUST, MUST NOT, SHOULD, SHOULD NOT, and MAY are used as described
in chapter 00.

## 1. Diagnostic model

A **diagnostic** is a record with these fields:

| Field | Meaning |
| --- | --- |
| `Severity` | `error`, `warning`, or `note` |
| `Code` | the stable identity of the condition; empty for a note |
| `Span` | the primary source range the diagnostic is about |
| `Message` | one sentence of prose describing the condition |
| `Notes` | zero or more free-standing note strings attached to this record |
| `Related` | an optional second source range involved in the condition |
| `RelatedNote` | a sentence describing what the reader will find at `Related` |

A **bag** collects diagnostics from every compilation stage. A stage appends to
the bag; the driver renders the bag once it knows whether to stop.

Every `error` and `warning` MUST carry a code registered in the registry
(§5). A `note` carries no code: a note annotates another diagnostic or points
at a second location, and is not a condition of its own. A diagnostic with an
empty code and error severity is therefore invalid.

The message is prose. It MAY be reworded between compiler versions and MUST NOT
be used as the condition's identity. The code is the identity.

## 2. Rendered form

### 2.1 Primary line

A diagnostic with a source span is rendered on one header line followed by a
source snippet:

```
<file>:<line>:<column>: <severity>[<CODE>]: <message>
  | <source line>
  | <spaces>^
```

`<file>`, `<line>`, and `<column>` are the start of the primary span. Line and
column are 1-based; column counts bytes, not Unicode scalar values. The
severity word is followed by the code in square brackets, before the colon and
message. A note renders the same shape with the bare word `note` and no code:

```
<file>:<line>:<column>: note: <message>
  | <source line>
  | <spaces>^
```

The snippet reproduces the source line containing the start of the span and
places a single caret under the start column. The reference renderer does not
underline the whole span; the header's line and column identify it. If the
source file cannot be fetched, or the line does not exist, the snippet is
omitted and the header line is still rendered. A diagnostic MUST NOT fail
because the source it describes is unavailable.

### 2.2 Notes and related locations

A note recorded with `Bag.Note` is a separate diagnostic entry and is rendered
in the form of §2.1, in emission order after the diagnostic it annotates:

```
main.kova:2:35: error[E-WHERE-DUP]: duplicate where predicate `T: Show` in `fn f`
  | fn f[T](x: T) -> T where T: Show, T: Show { return x }
  |                                   ^
main.kova:2:26: note: the same predicate is written here
  | fn f[T](x: T) -> T where T: Show, T: Show { return x }
  |                          ^
```

A related span is rendered as an indented note followed by its own snippet:

```
error[E-UNPACK-ARITY]: this pattern binds 2 names, but the initializer has 3 elements
  |     let (a, b) = triple
  |                  ^
```

The `  note: ` prefix, without a file and line, is used for the `Notes` field
and for the `RelatedNote` of a related span. The reference compiler stages
populate `Related`/`RelatedNote` (for example, the move that invalidated a
value) and use `Bag.Note` for a second located diagnostic; they do not populate
the free-standing `Notes` field. An implementation MAY use either form as long
as the information is present.

### 2.3 Span-less form

A failure that has no source location — a missing input file, a failing
external tool, a linker error — is rendered as a bare line:

```
<severity>[<CODE>]: <message>
```

The reference driver uses this form for `E-CLI-*` diagnostics. It is the only
form for a failure outside a compilation; a source condition MUST use the
located form.

## 3. Severity and compilation behavior

### 3.1 Errors

An **error** means the program is not accepted. If any stage reports an error,
the driver MUST render the bag and MUST NOT continue to a later stage that
depends on the failed one:

- a parse error stops the pipeline before module analysis and type checking;
- a module-loading error stops the pipeline before type checking;
- a type-checking, trait, ownership, or const-evaluation error stops the
  pipeline before code generation;
- a code-generation or toolchain error stops before linking or execution.

The driver renders every diagnostic in the bag, including warnings emitted
before the error, in insertion order. It then exits with a non-zero status. The
reference driver uses status 1 for a compilation error and status 2 for a
command-line usage error.

### 3.2 Warnings

A **warning** reports a condition the implementation accepts but considers
suspicious: an unreachable match arm, a `try` block that cannot fail, a `with`
binding the body never uses, a `spawn` whose argument is not a `Future`. A
warning MUST NOT by itself stop compilation, prevent code generation, or change
the program's behavior.

Warnings are rendered when the compilation reaches a point where the bag is
inspected, whether or not the program also has errors. A successful `kova
check` prints its warnings to standard error and still exits 0:

```
main.kova:6:9: warning[W-MATCH-002]: unreachable match arm: variant `A` is already matched by an earlier arm
  |         E::A => 2,
  |         ^
OK: 1 file(s) type-checked
```

The `OK:` line is printed by `kova check` when no error was reported. It counts
the input paths named on the command line, not the modules loaded from them.

### 3.3 Notes

A **note** is informational. It never affects whether a program is accepted,
and it does not appear unless the diagnostic it annotates is rendered. Notes
are not a substitute for an error: a condition that makes a program invalid
MUST be reported as an error with a code.

## 4. Code grammar and stability

### 4.1 Shape

A code matches:

```text
^[EW]-[A-Z0-9]+-[A-Z0-9]+(-[A-Z0-9]+)*$
```

The first character is `E` for an error or `W` for a warning. The first segment
after the prefix is the **area**, a subsystem noun such as `TYPE`, `CALL`,
`MATCH`, `MOD`, `BORROW` (retired: the area keeps its reserved numbers and emits
no code, A.4), `LEX`, `PARSE`, `META`, `CONV`, `ENUM`, `CONST`,
`CTOR`, `NAME`, `DIAG`, `CLI`, `TRAIT`, `WHERE`, or `GENERIC`. The remaining
segments are the **name**. A name is either a mnemonic (`E-DIAG-UNREG`) or a
zero-padded number (`E-TYPE-014`), never both in one code. Numeric names keep
the long tail collision-free; mnemonics are used for the handful of conditions
a user is expected to handle by hand.

### 4.2 Severity is in the prefix

The `E-`/`W-` prefix is the code's severity. A registry entry whose prefix
disagrees with the severity it is registered under is a registry bug
(`E-DIAG-DUP`). A condition whose severity changes from warning to error — or
the reverse — MUST take a new code; the old code is retired, not reinterpreted.

### 4.3 Stability

Codes are stable identities:

- a code MUST NOT change meaning;
- a code MUST NOT be renumbered or renamed;
- a retired code MUST NOT be reused for a different condition, because an old
  bug report or test would then point at the wrong problem;
- rewording a message MUST leave the code unchanged;
- a new condition MUST take the next free number in its area (or a new
  mnemonic), not an existing number.

Tests and tools SHOULD assert codes, not message text. A user citing a
diagnostic SHOULD cite its code.

## 5. The registry

### 5.1 Single source of truth

The reference implementation keeps every code in one registry: code, severity,
and a one-line summary of the condition. The registry is validated when the
compiler starts. Validation rejects:

| Code | Condition |
| --- | --- |
| `E-DIAG-FMT` | a code literal does not match the grammar of §4.1 |
| `E-DIAG-DUP` | two entries claim the same code, or a code's prefix disagrees with its registered severity |
| `E-DIAG-UNREG` | a diagnostic is constructed with a code that is not in the registry |

A malformed registry is a compiler bug, not a user error. The reference
implementation refuses to start rather than emitting misleading output. At a
call site, an unregistered code is replaced by an `E-DIAG-UNREG` diagnostic
that names the attempted code and the message, so the mistake is visible in the
output instead of silently producing an unknown identity.

`W-DIAG-UNUSED` is the fourth registry-integrity code: a registered code that
no call site emits. It is produced by the registry test harness, not by
compiling a user program; it exists so the registry cannot grow a code that
documents a diagnostic the compiler does not actually produce. A code with no
call site and no registry entry is equally a defect, but the registry cannot
detect it; the call site's `E-DIAG-UNREG` does.

### 5.2 Adding a code

A new condition MUST add its constant, its registry entry, and the call site
that emits it in one change. The reference repository's tests derive the set of
emitted codes from the compiler's source with `go/ast` and compare it with the
registry; an unused entry warns, and an unregistered call site fails at run
time. An implementation SHOULD enforce the same invariant.

### 5.3 Areas

The registry is grouped by area. An area is chosen for the reader, not for the
compiler's package layout: it names the kind of mistake, so a reader who sees
`E-WITH-TRAIT` knows to add an `impl`, while a reader who sees `E-CALL-069`
knows to look at a call's argument list. The areas and their scopes are:

| Area | Scope | Codes |
| --- | --- | ---: |
| `ARCH` | archetype (struct) construction | 3 |
| `ASSOC` | associated types | 6 |
| `ASYNC` | `await` and async context | 2 |
| `BORROW` | moves, borrows, initialization, closure escape — retired: the numbers stay reserved and no code is emitted (A.4) | 0 |
| `BYTES` | byte strings used as text | 1 |
| `CALL` | calls, methods, builtins, patterns, field access, unknown names | 121 |
| `CG` | codegen lowering: a construct the backend cannot lower | 1 |
| `CLI` | command-line driver, its environment, and external tools | 7 |
| `CONST` | constants and const generics | 11 |
| `CONV` | `?` error conversion and `From` impls | 13 |
| `CTOR` | enum/variant construction | 5 |
| `DEC` | decorators | 4 |
| `DIAG` | registry integrity | 4 |
| `ENUM` | enum declarations, variants, layouts | 16 |
| `EXPR` | expression-position control flow | 2 |
| `FMT` | f-string formatting | 3 |
| `GENERIC` | generic arity | 1 |
| `LET` | `if let` exhaustiveness | 1 |
| `LEX` | lexing | 11 |
| `MATCH` | pattern matching | 6 |
| `META` | macros and metaprogramming | 13 |
| `MOD` | module loading and identity | 5 |
| `NAME` | names, traits, impls | 8 |
| `PARSE` | parsing | 27 |
| `PAT` | or-pattern binding agreement | 1 |
| `SLICE` | slicing | 4 |
| `STR` | raw and byte string literals | 2 |
| `TRAIT` | trait contracts and object safety | 4 |
| `TRY` | `try`/`catch`/`finally` | 4 |
| `TYPE` | types and type checking | 45 |
| `UNPACK` | destructuring | 4 |
| `USE` | imports, re-exports, visibility | 6 |
| `WHERE` | `where` clauses | 4 |
| `WITH` | `with` statements | 5 |

The counts are the reference registry's counts at specification version 1.0;
they are informative. Appendix A lists every code with its registered summary.
A conforming implementation MUST use the same code for the same condition when
it implements that condition, and MUST NOT assign a registered code to a
different condition. An implementation that does not implement a condition MAY
omit its diagnostic; it MUST NOT report the condition under an unrelated code.

### 5.4 Selected families

The following families are called out because their codes are part of the
language's user-facing contract. The full list, including every numbered
`E-CALL-*` and `E-TYPE-*` code, is in Appendix A.

**Lexing (`E-LEX-*`).** Malformed escapes, unterminated strings, runes, raw
strings, and block comments. Chapter 01 §9 defines each condition.

**Parsing (`E-PARSE-*`).** Unexpected tokens, missing delimiters, misplaced
`const` or `..`, malformed macro repetition, and the parser's error limit
(§6). Chapter 02 defines the grammar.

**Types (`E-TYPE-*`).** Assignability, operators, conditions, tuple indices,
aliases, recursive layouts, undefined names, and the internal `E-TYPE-039`.
`E-TYPE-014` is the ordinary "cannot assign X to Y" error; `E-TYPE-035` is an
undefined name; `E-TYPE-027` is an infinitely sized recursive value type.

**Calls and patterns (`E-CALL-*`).** Unknown functions and methods, argument
count and type mismatches, missing and duplicate named arguments, field errors,
builtin arity and types, collection-method closure contracts, enum and struct
pattern arity, and `E-CALL-114` for an unknown function. This area is large
because a call site is where most static rules meet.

**Ownership (`E-BORROW-*`) is retired.** The borrow checker was removed, so no
code in this area is emitted and the numbers stay reserved (appendix A.4). A
program is never rejected for how it uses a value: chapter 07 defines what is
guaranteed instead.

**Traits (`E-TRAIT-*`, `E-WHERE-*`, `E-ASSOC-*`).** A missing impl method,
a signature mismatch, a default body, an object-unsafe trait, an unsatisfied
bound, a duplicate predicate, and associated-type contract violations.
Chapters 03 and 05 define the contracts.

**Modules (`E-MOD-*`, `E-USE-*`, `E-NAME-007/008`).** Missing and duplicate
modules, cycles, unresolved imports, duplicate bindings, private access, glob
imports, re-export cycles, and the retired `crate::` prefix (`E-NAME-008`). Chapter 06 defines
each condition.

**Resources (`E-WITH-*`, `E-TRY-*`).** A resource without `ContextManager`, an
escaping resource, `async with`, malformed `with`, a `finally` that cannot
complete normally, an unreachable `catch`, and the `W-TRY-NOERR` warning.
Chapters 04 and 07 define the protocols.

**Registry (`E-DIAG-*`, `W-DIAG-UNUSED`).** The integrity conditions of §5.1.

## 6. Ordering, deduplication, and limits

### 6.1 Order

Diagnostics are rendered in **emission order**, not sorted by file or line.
Stages run in pipeline order, so a parse diagnostic precedes a type diagnostic;
within a stage, the order is the order in which the checker visits the program.
Related notes follow the diagnostic they annotate. A conforming implementation
MAY choose a different order, but MUST NOT reorder a diagnostic ahead of the
one it annotates.

### 6.2 Deduplication

The same condition MUST NOT be reported twice at the same span with the same
message. The reference implementation additionally avoids repeated diagnostics
in two places:

- a module that fails to load keeps one diagnostic and is not reported again
  for every importer;
- an import cycle is reported once per cycle signature, even when several
  importers close the same cycle.

A diagnostic that is emitted speculatively during parser lookahead is discarded
if the parser backtracks; the bag supports removing entries after a saved
index. This is an implementation technique, not a user-visible promise: a
conforming implementation MUST NOT emit a diagnostic for a construct it then
accepts.

### 6.3 Parse error limit

The parser stops after 1000 parse diagnostics for one file and appends
`E-PARSE-023`:

```
error[E-PARSE-023]: too many syntax errors (1000); stopping
```

The limit exists so that a file with a systematic syntax error does not produce
unbounded output or unbounded recovery work. Recovery MUST make forward
progress: each iteration consumes at least one token, and the parser MUST NOT
loop on the same input. The 1000 limit counts parse diagnostics only; later
stages do not run after a parse error, so no other stage contributes to it.

### 6.4 Cascades

A single mistake can produce several diagnostics when later code depends on the
failed construct. The implementation SHOULD suppress cascades where it can —
for example, by binding an erroneous expression to an error type and continuing
— but the specification does not require an exact diagnostic count. A test that
asserts rejection SHOULD assert the presence of the expected code, not the
total number of messages. A test that asserts the absence of a code MUST run on
a program that reaches the relevant stage.

## 7. Diagnostic-related compiler behavior

The following behaviors are observable and normative:

- `kova check` exits 0 when no error was reported, including when warnings
  were; it exits 1 when an error was reported; it exits 2 for a command-line
  usage error.
- `kova run` exits with the compiled program's exit status when the program
  exits non-zero, and with 1 when the program cannot be built or executed.
- A warning is printed to standard error, never standard output. The program's
  own output is unaffected.
- The `OK: <n> file(s) type-checked` line is printed to standard error on a
  successful `kova check`; `<n>` is the number of input paths, not the number
  of loaded modules.
- A panic is a runtime event, not a diagnostic: it prints
  `kova: panic: <message>` and exits 1 (chapter 07 §8.3). It is not rendered by
  the diagnostic bag and carries no code.
- An external tool failure (`llc`, `gcc`, `ar`) is `E-CLI-004`; a missing or
  unreadable input is `E-CLI-001`/`E-CLI-002`; a module graph that cannot be
  loaded is `E-CLI-003`; an output file that cannot be written is
  `E-CLI-006`; a program that cannot be executed is `E-CLI-005`.

## 8. Conformance requirements

A conforming implementation:

1. MUST attach a registered code to every error and warning it emits, and MUST
   use the code registered for that condition.
2. MUST NOT attach a code to a note.
3. MUST render, at minimum, the severity, code, message, and a source location
   for every source diagnostic. The exact layout of §2 is the reference
   renderer's; an implementation MAY differ in whitespace and snippet style.
4. MUST stop before code generation after an error, and MUST continue after a
   warning.
5. MUST exit non-zero when it rejects a program and zero when it accepts it,
   with warnings not affecting the status.
6. MUST make forward progress on malformed input and MUST stop after a finite
   number of parse diagnostics (the reference limit is 1000).
7. MUST NOT reuse a retired code or change a code's meaning.
8. SHOULD report a related location for a condition that involves two
   locations, such as a move and a later use.
9. SHOULD assert codes rather than message text in its own tests.

An implementation that accepts a program this specification rejects is
non-conforming even if it emits no diagnostic. An implementation that rejects a
program this specification accepts is non-conforming even if the diagnostic is
well formed.

## 9. Deviations and known limits

1. **The registry is the reference implementation's, not a language-level
   namespace.** A different implementation may have additional internal codes,
   but it MUST NOT reuse a registered code for a different condition.
2. **`W-DIAG-UNUSED` is test-only.** It is not emitted while compiling a user
   program; the reference test harness produces it by scanning the compiler's
   source for code references.
3. **`E-DIAG-*` conditions are compiler bugs, not user errors.** A user cannot
   normally trigger them; they are listed so a report that contains one is
   identifiable.
4. **Messages are not stable.** Only codes and severity are. A test that
   matches message text is testing prose, not the language.
5. **The parser's 1000-diagnostic limit is a reference choice.** An
   implementation MAY choose a different finite limit, but it MUST document it
   and MUST stop rather than loop.
6. **Diagnostic order is not specified.** Only the relative order of a
   diagnostic and its own notes is.
7. **The renderer prints a single caret at the start column**, not an
   underline spanning the whole primary span. The span's extent is available in
   the structured diagnostic but is not drawn.
8. **The reference compiler does not populate the free-standing `Notes`
   field**; it uses located notes and related spans instead. The field exists
   in the model and is rendered if present.

## 10. Implementation evidence

- Diagnostic model, bag, rendering, notes, related spans, and the bare
  `Line` form: `pkg/diagnostics/diagnostics.go` (`Severity`, `Position`,
  `Span`, `Diagnostic`, `Bag`, `Render`, `renderSnippet`, `severityLabel`,
  `Line`).
- Registry, grammar, stability, and validation: `pkg/diagnostics/codes.go`
  (`Code`, `codeGrammar`, `Entry`, `registryEntries`, `Lookup`, `All`),
  `pkg/diagnostics/validate.go` (`mustRegistry`, `BuildRegistry`,
  `UnusedCodes`).
- Registry tests: `pkg/diagnostics/codes_test.go`
  (`TestRegistryIsWellFormed`, `TestRegistryRejectsMalformedCode`,
  `TestRegistryRejectsDuplicateCode`, `TestRegistryRejectsSeverityMismatch`,
  `TestEveryRegisteredCodeIsEmitted`).
- Renderer tests: `pkg/diagnostics/diagnostics_test.go`.
- Parser limit and recovery: `pkg/parser/parser.go` (`maxParseErrors`,
  `halted`, `synchronize`), `pkg/parser/parser_repeat_test.go`.
- Driver behavior and exit status: `cmd/kova/main.go` (`compileToIR`,
  `cmdCheck`, `cmdIR`, `cmdBuild`, `cmdRun`, `fail`).
- Module diagnostic deduplication: `pkg/modloader/modloader.go` (load states,
  cycle signature).
- Located notes: `pkg/sema/checker_bounds.go` (`E-WHERE-DUP`),
  `pkg/sema/checker_assoc_types.go`, `pkg/sema/checker_from.go`.
- Executable evidence: the diagnostic assertions in `pkg/parser/*_test.go`,
  `pkg/sema/*_test.go`, `pkg/harness/*_test.go`, and the negative fixtures in
  `tests/integration/`.


## Appendix A. Complete code registry

This appendix is the complete set of registered codes in the reference
implementation, grouped by area and sorted by code. The **Condition**
column is the registry summary; `<text>` and `<number>` are placeholders
for values supplied by the diagnostic site. The summary states the
condition, not the exact rendered message, which may be reworded.

| Area | Codes | Error | Warning |
| --- | ---: | ---: | ---: |
| ARCH — Archetype construction | 3 | 3 | 0 |
| ASSOC — Associated types | 6 | 6 | 0 |
| ASYNC — Async/await | 2 | 2 | 0 |
| BYTES — Byte strings | 1 | 1 | 0 |
| CALL — Calls, methods, patterns, and builtins | 121 | 120 | 1 |
| CG — Codegen lowering | 1 | 1 | 0 |
| CLI — Command-line driver | 7 | 7 | 0 |
| CONST — Constants and const generics | 11 | 11 | 0 |
| CONV — Error conversion (`?` and `From`) | 13 | 13 | 0 |
| CTOR — Enum and variant construction | 5 | 5 | 0 |
| DEC — Decorators | 4 | 4 | 0 |
| DIAG — Diagnostic registry integrity | 4 | 3 | 1 |
| ENUM — Enums | 16 | 16 | 0 |
| EXPR — Expression-position control flow | 2 | 2 | 0 |
| FMT — F-string formatting | 3 | 3 | 0 |
| GENERIC — Generic arity | 1 | 1 | 0 |
| LET — `if let` | 1 | 0 | 1 |
| LEX — Lexing | 11 | 11 | 0 |
| MATCH — Pattern matching | 6 | 4 | 2 |
| META — Macros and metaprogramming | 13 | 13 | 0 |
| MOD — Modules | 5 | 5 | 0 |
| NAME — Names, traits, and impls | 8 | 8 | 0 |
| PARSE — Parsing | 27 | 27 | 0 |
| PAT — Or-patterns | 1 | 1 | 0 |
| SLICE — Slicing | 4 | 4 | 0 |
| STR — String literals | 2 | 2 | 0 |
| TRAIT — Traits and dynamic dispatch | 4 | 4 | 0 |
| TRY — `try`/`catch`/`finally` | 4 | 3 | 1 |
| TYPE — Types | 45 | 45 | 0 |
| UNPACK — Destructuring | 4 | 4 | 0 |
| USE — Imports and visibility | 6 | 6 | 0 |
| WHERE — `where` clauses | 4 | 4 | 0 |
| WITH — `with` statements | 5 | 4 | 1 |
| **Total** | **350** | **343** | **7** |

The totals are the codes the registry declares, counted from
`pkg/diagnostics/codes.go`. A retired area is not counted: the seven
`E-BORROW-*` numbers are reserved rather than registered (A.4), so they appear in
no row above and in neither total.

### A.1 ARCH — Archetype construction

| Code | Severity | Condition |
| --- | --- | --- |
| `E-ARCH-DEFAULT` | error | the default for field `<text>` of `<text>` has type `<text>`, but the field has type `<text>` |
| `E-ARCH-FIELD` | error | field `<text>` is given more than once in this `<text>` construction: a literal sets each field exactly once |
| `E-ARCH-MISSING` | error | `<text>` construction is missing required field `<text>`: give it a value, or declare a default on the field (`<text>: <text> = <text>`) so omitting it means something |

### A.2 ASSOC — Associated types

| Code | Severity | Condition |
| --- | --- | --- |
| `E-ASSOC-BOUND` | error | associated type `<text>` is bound to `<text>`, which does not satisfy its declared bound `<text>` |
| `E-ASSOC-DUP` | error | duplicate associated type `<text>` |
| `E-ASSOC-MISSING` | error | `impl <text>` does not provide the associated type `<text>` that trait `<text>` declares |
| `E-ASSOC-OBJECT` | error | trait `<text>` declares associated type(s) (`<text>`), so `dyn <text>` cannot name a concrete layout |
| `E-ASSOC-PROJECT` | error | cannot resolve the projection `<text>` |
| `E-ASSOC-UNKNOWN` | error | trait `<text>` declares no associated type `<text>` |

### A.3 ASYNC — Async/await

| Code | Severity | Condition |
| --- | --- | --- |
| `E-ASYNC-CTX` | error | `await` outside an async function or async closure: there is no suspendable body for it to suspend |
| `E-ASYNC-TYPE` | error | `await` expects a `Future<T>`, but this expression has type `<text>`, so there is nothing to poll |

### A.4 BORROW — retired

The borrow checker was removed when Kova's memory model became the collector's:
there is no move tracking, no exclusivity rule and no lifetime analysis, so **no
code in this area is emitted** (chapter 07). The codes below were emitted before
that change. They are retired rather than unregistered — chapter 00 forbids
reusing a code for a different condition — and a program is accepted where one of
them used to be reported:

| Retired code | Former condition |
| --- | --- |
| `E-BORROW-002` | immutable borrow of a value that was not initialized |
| `E-BORROW-005` | mutable borrow of a value that was not initialized |
| `E-BORROW-012` | use of a possibly-uninitialized value |
| `E-BORROW-013` | closure captures a local by reference and is returned from the function that owns it: use `move` |
| `E-BORROW-CONFLICT` | conflicting borrow: a mutable and a shared borrow, or a move, overlap |
| `E-BORROW-MOVE` | use of a moved value |
| `E-BORROW-MOVED` | borrow after a move |

`E-BORROW-013` is worth naming: the program it rejected — a returned closure with
a by-reference capture — reads a dead stack slot, and rejecting it was the only
thing standing between a user and that read. The capture now moves the local onto
the managed heap instead (chapter 07 §5.1), so the program is both accepted and
correct.

### A.5 BYTES — Byte strings

| Code | Severity | Condition |
| --- | --- | --- |
| `E-BYTES-TYPE` | error | a byte string is bytes, not text: it cannot be used where <text> is required |

### A.6 CALL — Calls, methods, patterns, and builtins

| Code | Severity | Condition |
| --- | --- | --- |
| `E-CALL-001` | error | <text> |
| `E-CALL-002` | error | <text> is not a struct |
| `E-CALL-003` | error | Err pattern requires a Result<T, E> scrutinee, got <text> |
| `E-CALL-004` | error | HashMap::new requires turbofish: HashMap::new[K,V]() |
| `E-CALL-005` | error | None pattern requires an Option<T> scrutinee, got <text> |
| `E-CALL-006` | error | Ok pattern requires a Result<T, E> scrutinee, got <text> |
| `E-CALL-007` | error | Option.and_then closure must return Option<U> |
| `E-CALL-008` | error | Option.and_then closure must take exactly one parameter |
| `E-CALL-009` | error | Option.and_then closure parameter type <text> does not match element type <text> |
| `E-CALL-010` | error | Option.and_then expects 1 closure argument |
| `E-CALL-011` | error | Option.expect expects 1 argument (a message string) |
| `E-CALL-012` | error | Option.map closure must take exactly one parameter |
| `E-CALL-013` | error | Option.map closure parameter type <text> does not match element type <text> |
| `E-CALL-014` | error | Option.map expects 1 closure argument |
| `E-CALL-015` | error | Option.or_else closure must take no parameters |
| `E-CALL-016` | error | Option.or_else closure return type <text> does not match Option type <text> |
| `E-CALL-017` | error | Option.or_else expects 1 closure argument |
| `E-CALL-018` | error | Option.unwrap_or default type <text> does not match element type <text> |
| `E-CALL-019` | error | Option.unwrap_or expects 1 argument (default value) |
| `E-CALL-020` | error | Option.unwrap_or_else closure must take no parameters |
| `E-CALL-021` | error | Option.unwrap_or_else closure return type <text> does not match element type <text> |
| `E-CALL-022` | error | Option.unwrap_or_else expects 1 argument (a closure) |
| `E-CALL-023` | error | Result.and_then closure error type <text> does not match receiver error type <text> |
| `E-CALL-024` | error | Result.and_then closure must return Result<U, E> |
| `E-CALL-025` | error | Result.and_then closure must take exactly one parameter |
| `E-CALL-026` | error | Result.and_then closure parameter type <text> does not match Ok type <text> |
| `E-CALL-027` | error | Result.and_then expects 1 closure argument |
| `E-CALL-028` | error | Result.expect expects 1 argument (a message string) |
| `E-CALL-029` | error | Result.inspect closure must take exactly one parameter |
| `E-CALL-030` | error | Result.inspect closure parameter type <text> does not match Ok type <text> |
| `E-CALL-031` | error | Result.inspect expects 1 closure argument |
| `E-CALL-032` | error | Result.inspect_err closure must take exactly one parameter |
| `E-CALL-033` | error | Result.inspect_err closure parameter type <text> does not match Err type <text> |
| `E-CALL-034` | error | Result.inspect_err expects 1 closure argument |
| `E-CALL-035` | error | Result.map closure must take exactly one parameter |
| `E-CALL-036` | error | Result.map closure parameter type <text> does not match Ok type <text> |
| `E-CALL-037` | error | Result.map expects 1 closure argument |
| `E-CALL-038` | error | Result.map_err closure must take exactly one parameter |
| `E-CALL-039` | error | Result.map_err closure parameter type <text> does not match Err type <text> |
| `E-CALL-040` | error | Result.map_err expects 1 closure argument |
| `E-CALL-041` | error | Result.or_else closure must return Result<T, F> |
| `E-CALL-042` | error | Result.or_else closure must take exactly one parameter |
| `E-CALL-043` | error | Result.or_else closure ok type <text> does not match receiver ok type <text> |
| `E-CALL-044` | error | Result.or_else closure parameter type <text> does not match Err type <text> |
| `E-CALL-045` | error | Result.or_else expects 1 closure argument |
| `E-CALL-046` | error | Result.unwrap_or default type <text> does not match Ok type <text> |
| `E-CALL-047` | error | Result.unwrap_or expects 1 argument (default value) |
| `E-CALL-048` | error | Result.unwrap_or_else closure must take exactly one parameter (the error) |
| `E-CALL-049` | error | Result.unwrap_or_else closure parameter type <text> does not match Err type <text> |
| `E-CALL-050` | error | Result.unwrap_or_else closure return type <text> does not match Ok type <text> |
| `E-CALL-051` | error | Result.unwrap_or_else expects 1 argument (a closure) |
| `E-CALL-052` | error | Set::new requires turbofish: Set::new[T]() |
| `E-CALL-053` | error | Some pattern requires an Option<T> scrutinee, got <text> |
| `E-CALL-054` | error | Vec.filter closure must return bool, got <text> |
| `E-CALL-055` | error | Vec.filter closure must take exactly one parameter (the element) |
| `E-CALL-056` | error | Vec.filter closure parameter type <text> does not match element type <text> |
| `E-CALL-057` | error | Vec.filter expects exactly one closure argument |
| `E-CALL-058` | error | Vec.fold closure must take (acc, x) parameters |
| `E-CALL-059` | error | Vec.fold closure's accumulator type <text> does not match initial value type <text> |
| `E-CALL-060` | error | Vec.fold closure's element parameter type <text> does not match element type <text> |
| `E-CALL-061` | error | Vec.fold closure's return type <text> does not match accumulator type <text> |
| `E-CALL-062` | error | Vec.fold expects an initial value and a closure |
| `E-CALL-063` | error | Vec.map closure must take exactly one parameter (the element) |
| `E-CALL-064` | error | Vec.map closure parameter type <text> does not match element type <text> |
| `E-CALL-065` | error | Vec.map expects exactly one closure argument |
| `E-CALL-066` | error | Vec::new requires turbofish: Vec::new[T]() |
| `E-CALL-067` | error | `Self { .. }` is only valid inside an impl block |
| `E-CALL-068` | error | ambiguous call to <text>: <number> impl methods accept the argument types (<text>); the arguments do not select one |
| `E-CALL-069` | error | argument `<text>` was provided more than once in call to <text> |
| `E-CALL-070` | error | array repeat count <text> is too large (maximum <number>) |
| `E-CALL-071` | error | array repeat count must be an integer literal constant, but got <text> |
| `E-CALL-072` | error | array repeat count must not be negative |
| `E-CALL-073` | error | assert condition must be bool, got <text> |
| `E-CALL-074` | error | assert expects 1 or 2 arguments (cond[, msg]) |
| `E-CALL-075` | error | block_on expects a Future<T>, got <text> |
| `E-CALL-076` | error | block_on takes exactly one argument |
| `E-CALL-077` | error | cannot index or slice type <text> |
| `E-CALL-078` | error | cannot repeat a non-Copy element <number> times: the element type <text> owns heap storage, so every slot would share it; write the elements out explicitly (e.g. `[a, b, c]`) or use a count of 1 |
| `E-CALL-079` | error | a comprehension or a `for` expression requires an iterable type (array, Vec, slice, or string) |
| `E-CALL-080` | error | could not infer type arguments for generic function <text>; use turbofish: <text>[type](args) |
| `E-CALL-081` | error | debug_assert condition must be bool, got <text> |
| `E-CALL-082` | error | debug_assert expects 1 or 2 arguments (cond[, msg]) |
| `E-CALL-083` | error | enum <text> has no variant <text> |
| `E-CALL-084` | error | enum `<text>` expects <number> type argument(s), got <number> |
| `E-CALL-085` | error | enum variant <text>::<text> binds <number> field(s), but the pattern has <number> |
| `E-CALL-086` | error | fs_append_string_result takes 2 arguments (path, data) |
| `E-CALL-087` | error | fs_read_file takes exactly 1 argument (path) |
| `E-CALL-088` | error | fs_read_to_string_result takes exactly 1 argument (path) |
| `E-CALL-089` | error | fs_write_string_result takes 2 arguments (path, data) |
| `E-CALL-091` | error | index must be an integer, but got <text> |
| `E-CALL-092` | error | len() takes exactly one argument |
| `E-CALL-093` | error | make_future takes exactly one argument |
| `E-CALL-094` | error | missing required argument `<text>` in call to <text> |
| `E-CALL-095` | error | no field <text> on <text> |
| `E-CALL-096` | error | no field <text> on type <text> |
| `E-CALL-097` | error | no impl method <text> matches the argument types (<text>); candidates are <text> |
| `E-CALL-098` | error | parameter `<text>` has no default, but follows a parameter with a default; required parameters must precede defaulted parameters |
| `E-CALL-099` | error | positional argument follows named argument in call to <text> |
| `E-CALL-100` | error | spawn takes exactly one argument |
| `E-CALL-101` | error | struct `<text>` expects <number> type argument(s), got <number> |
| `E-CALL-102` | error | struct pattern <text> binds <number> field(s), but <text> has <number> (use `..` to ignore the rest) |
| `E-CALL-103` | error | struct pattern <text> binds <number> field(s), but <text> has only <number> |
| `E-CALL-104` | error | too many arguments to <text> (expected <number>, got more) |
| `E-CALL-105` | error | trait <text> has no method <text> |
| `E-CALL-106` | error | tuple pattern binds <number> element(s), but the scrutinee is a <number>-tuple (the `..` stands for the remaining element(s)) |
| `E-CALL-107` | error | tuple pattern binds <number> element(s), but the scrutinee is a <number>-tuple (use `..` to ignore the tail) |
| `E-CALL-108` | error | tuple pattern requires a tuple scrutinee, got <text> |
| `E-CALL-109` | error | type <text> has no field <text> |
| `E-CALL-110` | error | type mismatch in `<text>`: field `<text>` has type <text>, but the value has type <text> |
| `E-CALL-111` | error | type mismatch in array literal: element <number> has type <text>, but the array's element type is <text> |
| `E-CALL-112` | error | type mismatch in call to `<text>`: argument <number> has type <text>, but the parameter has type <text> |
| `E-CALL-113` | error | unknown enum variant <text> |
| `E-CALL-114` | error | unknown function <text> |
| `E-CALL-115` | error | unknown macro <text> |
| `E-CALL-116` | error | unknown method <text> on type <text> |
| `E-CALL-117` | error | unknown named argument `<text>` in call to <text> |
| `E-CALL-118` | error | unknown type <text> |
| `E-CALL-119` | error | unsupported pattern form <text> |
| `E-CALL-120` | error | the default value for parameter `<text>` has type <text>, but the parameter has type <text> |
| `E-CALL-121` | error | an array literal's elements must all have the same type and, for a nested array, the same length: element <number> has type <text>, but element <number> has type <text> |
| `W-CALL-001` | warning | spawn expects a Future<T>, got <text> (will still run) |

### A.7 CG — Codegen lowering

| Code | Severity | Condition |
| --- | --- | --- |
| `E-CG-001` | error | codegen could not lower <text>: <text> |

This area reports a compiler bug rather than a mistake in the program, which is
why it is separate from the checker's areas: the checker accepted the program,
so the source is not at fault and there is no edit the reader can make. The
condition is a value the backend had no instruction for — today, an expression
whose type the checker left unresolved. The reference implementation used to
drop such a value instead: `println(a::x)`, where a cross-module static's
declared type had not been resolved, emitted no instruction for the argument and
printed a bare newline, with no diagnostic and exit status 0. Reporting is the
contract: a module that silently lost a value MUST NOT reach `llc`, so the
diagnostic is emitted before the IR leaves the compiler. Each refused expression
produces its own diagnostic at its own span, so the report points at the
construct rather than listing positions in a sentence.

An expression that has no value is not a failure to lower it. A unit expression
carries no type because it carries no value, so `()` - and the programs built
from it, such as `println(())` and `let x: () = ();` - is exempt and keeps its
meaning: printing a unit prints nothing. The exemption is by node kind, and the
backend checks the list against `pkg/sema/hir.go`: only a node whose `Type`
method returns a literal nil qualifies, while a type the checker has not resolved
yet returns a nil *field* and MUST still be reported. That is the boundary
between "this expression has no value" and "the checker never settled this
expression".

### A.8 CLI — Command-line driver

| Code | Severity | Condition |
| --- | --- | --- |
| `E-CLI-001` | error | the command line named no input file |
| `E-CLI-002` | error | the input file or directory could not be read |
| `E-CLI-003` | error | the module graph could not be loaded |
| `E-CLI-004` | error | an external build tool (llc, gcc, ar) failed |
| `E-CLI-005` | error | the compiled program could not be executed |
| `E-CLI-006` | error | an output or scratch file could not be created or written |
| `E-CLI-007` | error | `KOVA_STD` names `<text>`, which holds no standard-library sources (a `<name>.kova` file, a `<name>/mod.kova` directory module, or `runtime/*.kova`); set it to the std/ directory or unset it |

### A.9 CONST — Constants and const generics

| Code | Severity | Condition |
| --- | --- | --- |
| `E-CONST-001` | error | constant <text> has no initializer |
| `E-CONST-002` | error | constant <text> is defined in terms of itself |
| `E-CONST-004` | error | constant <text> must be initialised with a constant expression: a literal, another constant, or arithmetic or comparison on those |
| `E-CONST-005` | error | constant expression value <text> does not fit in <text> |
| `E-CONST-006` | error | division by zero in constant expression |
| `E-CONST-007` | error | constant <text> of type <text> cannot be a compile-time constant: the type owns heap storage and has to be allocated at run time |
| `E-CONST-EVAL` | error | const generic argument cannot be evaluated at compile time: <text> |
| `E-CONST-MISMATCH` | error | const generic arguments disagree for <text>: <number> and <number> |
| `E-CONST-RANGE` | error | const generic value <number> is out of range for <text> |
| `E-CONST-TYPE` | error | const generic parameter <text> must have an integer type, not <text> |
| `E-CONST-UNSUPPORTED` | error | unsupported const expression in an array length: <text> |

### A.10 CONV — Error conversion (`?` and `From`)

| Code | Severity | Condition |
| --- | --- | --- |
| `E-CONV-001` | error | ? operator error conversion from <text> to <text> is ambiguous: <number> `impl From` conversions match |
| `E-CONV-002` | error | ? operator error type <text> does not match the enclosing function's error type <text> and no `impl From<<text>> for <text>` conversion is declared |
| `E-CONV-003` | error | `from` must not be an async function: the `?` operator calls it synchronously |
| `E-CONV-004` | error | `from` must return the implementing type <text>, but it returns <text> |
| `E-CONV-005` | error | `from` must take exactly one parameter, but this impl's `from` takes <number> |
| `E-CONV-006` | error | `from` takes <text>, but this impl declares `From<<text>>` |
| `E-CONV-007` | error | `impl <text>` must define a method `fn from(v: <text>) -> <text>` for the `?` operator to use it |
| `E-CONV-008` | error | `impl From<<text>> for <text>` must define a method `fn from(v: <text>) -> <text>` |
| `E-CONV-009` | error | the `From` trait takes exactly 1 type argument, but this impl provides <number> |
| `E-CONV-010` | error | the generic conversion `impl <text>` cannot be instantiated for the source type <text> |
| `E-CONV-011` | error | `from` must take <text>, but this impl's `from` takes <text> |
| `E-CONV-012` | error | `from` must return the implementing type <text>, but it returns <text> |
| `E-CONV-013` | error | the generic conversion `impl <text>` could not be given a callable symbol |

### A.11 CTOR — Enum and variant construction

| Code | Severity | Condition |
| --- | --- | --- |
| `E-CTOR-001` | error | `<text>` takes <number> payload argument(s), got <number> |
| `E-CTOR-002` | error | cannot infer type arguments for `<text>()`: the constructor has no payload argument to infer from; write the turbofish form `<text>[<text>](value)` |
| `E-CTOR-003` | error | generic constructor `<text>` expects <number> type argument(s), got <number>; write `<text>[<text>]` or omit the type arguments and let inference determine them |
| `E-CTOR-004` | error | generic constructor `None` expects <number> type argument, got <number> |
| `E-CTOR-005` | error | type argument mismatch in `<text>`: the constructor was given the type <text> for its payload, but the payload expression has type <text> |

### A.12 DEC — Decorators

| Code | Severity | Condition |
| --- | --- | --- |
| `E-DEC-ARG` | error | decorator `<text>` cannot be given those arguments: <text> |
| `E-DEC-CYCLE` | error | cyclic decoration: `<text>` is decorated with `<text>`, which is itself decorated (directly or transitively) by `<text>` |
| `E-DEC-SIG` | error | `<text>` cannot be used as a decorator here: <text> |
| `E-DEC-UNKNOWN` | error | unknown decorator `<text>`: no function of that name is declared, and it is not a builtin attribute, an `@annotation` type or a macro |

### A.13 DIAG — Diagnostic registry integrity

| Code | Severity | Condition |
| --- | --- | --- |
| `E-DIAG-DUP` | error | two registry entries share a code, or a code prefix disagrees with its severity |
| `E-DIAG-FMT` | error | a code literal does not match the code grammar |
| `E-DIAG-UNREG` | error | a diagnostic was constructed with a code that is not in the registry |
| `W-DIAG-UNUSED` | warning | a registered code is never emitted by any call site |

### A.14 ENUM — Enums

| Code | Severity | Condition |
| --- | --- | --- |
| `E-ENUM-001` | error | ambiguous enum variant `<text>`: it is declared by more than one enum; qualify it as `Enum::<text>(...)` |
| `E-ENUM-002` | error | ambiguous enum variant `<text>`: it is declared by more than one enum; qualify it as `Enum::<text>` |
| `E-ENUM-003` | error | ambiguous enum variant `<text>`; qualify it as `Enum::<text>` |
| `E-ENUM-004` | error | cannot compute the layout of enum `<text>`: its variants contain it without indirection, so it has infinite size |
| `E-ENUM-005` | error | cannot infer type arguments for generic enum `<text>`; use the turbofish form `<text>[types]` |
| `E-ENUM-006` | error | enum `<text>` has no variant `<text>` |
| `E-ENUM-007` | error | enum `<text>` is not generic and takes no type arguments |
| `E-ENUM-008` | error | enum variant `<text>::<text>` takes <number> field argument(s), got <number> |
| `E-ENUM-009` | error | enum variant `<text>::<text>` takes <number> field argument(s); write `<text>::<text>(...)` |
| `E-ENUM-010` | error | generic enum `<text>` expects <number> type argument(s), got <number> |
| `E-ENUM-011` | error | pattern `<text>` does not match scrutinee of type <text> |
| `E-ENUM-012` | error | pattern `<text>` is an enum variant, but the scrutinee has type <text> |
| `E-ENUM-013` | error | type mismatch in `<text>::<text>`: field <number> has type <text>, but the argument has type <text> |
| `E-ENUM-014` | error | enum variant `<text>::<text>` has no field `<text>` |
| `E-ENUM-015` | error | field `<text>` is given more than once in `<text>` |
| `E-ENUM-016` | error | missing field `<text>` in `<text>` |

### A.15 EXPR — Expression-position control flow

| Code | Severity | Condition |
| --- | --- | --- |
| `E-EXPR-BREAK` | error | `break` carries no value, so <text> would be discarded |
| `E-EXPR-EMPTY` | error | this construct is used where a value is consumed, but it produces none: <text> |

### A.16 FMT — F-string formatting

| Code | Severity | Condition |
| --- | --- | --- |
| `E-FMT-BRACE` | error | a `}` in an f-string does not close an interpolation; write `}}` for a literal brace |
| `E-FMT-DISPLAY` | error | `<text>` has no text form, so it cannot be interpolated in an f-string |
| `E-FMT-SPEC` | error | unsupported format spec in an f-string: <text> |

### A.17 GENERIC — Generic arity

| Code | Severity | Condition |
| --- | --- | --- |
| `E-GENERIC-ARITY` | error | generic function `<text>` expects <number> explicit argument(s), got <number> |

### A.18 LET — `if let`

| Code | Severity | Condition |
| --- | --- | --- |
| `W-LET-EXHAUST` | warning | the `else` branch of this `if let` can never run: the pattern always matches |

### A.19 LEX — Lexing

| Code | Severity | Condition |
| --- | --- | --- |
| `E-LEX-001` | error | \\u escape requires { ... } |
| `E-LEX-002` | error | invalid \\u escape: <text> |
| `E-LEX-003` | error | invalid \\x escape |
| `E-LEX-004` | error | invalid rune literal |
| `E-LEX-005` | error | unexpected character <quoted> |
| `E-LEX-006` | error | unterminated \\u escape |
| `E-LEX-007` | error | unterminated block comment |
| `E-LEX-008` | error | unterminated escape in rune |
| `E-LEX-009` | error | unterminated escape in string |
| `E-LEX-010` | error | unterminated rune literal |
| `E-LEX-011` | error | unterminated string literal |

### A.20 MATCH — Pattern matching

| Code | Severity | Condition |
| --- | --- | --- |
| `E-MATCH-001` | error | match arm result type <text> does not match the other arms' type <text> |
| `E-MATCH-002` | error | match arm yields no value, but the other arms yield <text> |
| `E-MATCH-003` | error | non-exhaustive match on <text>: <text>; add the missing arm(s) or a wildcard (`_`) arm |
| `E-MATCH-004` | error | match guard must be bool, got <text> |
| `W-MATCH-001` | warning | unreachable match arm: an earlier arm already matches every value |
| `W-MATCH-002` | warning | unreachable match arm: variant `<text>` is already matched by an earlier arm |

### A.21 META — Macros and metaprogramming

| Code | Severity | Condition |
| --- | --- | --- |
| `E-META-001` | error | <text> |
| `E-META-002` | error | <text> macro <text> generated <number> bytes of source (limit <number>) |
| `E-META-003` | error | <text> macro <text> generated <number> declarations (limit <number>) |
| `E-META-004` | error | <text> macro <text> generated invalid syntax: <text> |
| `E-META-005` | error | annotation processor for '@<text>' is not exported from module '<text>' |
| `E-META-006` | error | annotation processor name '<text>' does not follow convention 'process_<Name>' |
| `E-META-007` | error | derive macro '<text>' is not exported from module '<text>' (declared without pub) |
| `E-META-008` | error | derive: trait <text> not supported |
| `E-META-009` | error | func macro <text> generated invalid expression: <text> |
| `E-META-010` | error | no derive implementation found for <text> on enum |
| `E-META-011` | error | unknown derive target '<text>' (no user-defined or built-in derive matches) |
| `E-META-012` | error | unknown derive target (expected an identifier) |
| `E-META-013` | error | unknown derive target (no user-defined or built-in derive matches) |

### A.22 MOD — Modules

| Code | Severity | Condition |
| --- | --- | --- |
| `E-MOD-001` | error | failed to load module '<text>': <value> |
| `E-MOD-002` | error | failed to load standard-library module 'std::<text>': <value> |
| `E-MOD-CYCLE` | error | import cycle detected: <text> |
| `E-MOD-DUP` | error | duplicate module <quoted>: a module of that name is already declared |
| `E-MOD-NOTFOUND` | error | module <text> not found: <value> |

### A.23 NAME — Names, traits, and impls

| Code | Severity | Condition |
| --- | --- | --- |
| `E-NAME-001` | error | `<text>` is not a trait, so `impl <text><text>` cannot be checked |
| `E-NAME-002` | error | conflicting implementations of trait `<text>` for type `<text>` |
| `E-NAME-003` | error | duplicate type <text> |
| `E-NAME-004` | error | generic parameter `<text>` has no default, but follows a parameter with a default; required parameters must precede defaulted parameters |
| `E-NAME-005` | error | the `From` trait is not declared, so `impl <text><text>` cannot be used as an error conversion |
| `E-NAME-006` | error | unknown trait `<text>`: no trait named `<text>` is declared in this program |
| `E-NAME-007` | error | unresolved module path: <text> |
| `E-NAME-008` | error | `crate::` is not a Kova path prefix; write `nova::` for the nova root |

### A.24 PARSE — Parsing

| Code | Severity | Condition |
| --- | --- | --- |
| `E-PARSE-002` | error | `..` rest pattern is only allowed inside a tuple or enum-variant pattern, e.g. `(first, ..)` |
| `E-PARSE-003` | error | `const` declarations are only allowed at item level; use `let` for a local binding |
| `E-PARSE-004` | error | a tuple pattern may contain at most one `..` rest element |
| `E-PARSE-005` | error | an enum payload pattern may contain at most one `..` rest element |
| `E-PARSE-006` | error | expected <text>, found <text> |
| `E-PARSE-007` | error | expected '(', '[', or '{' to start macro arguments |
| `E-PARSE-008` | error | expected '*' or '+' after repetition body |
| `E-PARSE-009` | error | expected '*' or '+' after repetition pattern |
| `E-PARSE-010` | error | expected 'fn' after 'async' |
| `E-PARSE-011` | error | expected 'fn' after 'extern' |
| `E-PARSE-012` | error | expected 'fn' in impl body |
| `E-PARSE-013` | error | expected 'fn', 'const', or 'let' after 'comptime' |
| `E-PARSE-014` | error | expected 'if' or '{' after 'else' |
| `E-PARSE-015` | error | expected 'let', 'if', or 'for' after 'comptime' |
| `E-PARSE-016` | error | expected expression, found <text> |
| `E-PARSE-017` | error | expected fn/const/type in trait body |
| `E-PARSE-018` | error | expected function body or ';' |
| `E-PARSE-019` | error | expected literal |
| `E-PARSE-020` | error | expected pattern, found <text> |
| `E-PARSE-021` | error | expected type, found <text> |
| `E-PARSE-022` | error | integer literal <text> is out of range for u64 |
| `E-PARSE-023` | error | too many syntax errors (<number>); stopping |
| `E-PARSE-024` | error | type arguments in a pattern must follow an enum variant, e.g. `Enum::Variant[T]` |
| `E-PARSE-025` | error | unexpected <text> at top level |
| `E-PARSE-026` | error | unexpected <text> in module body |
| `E-PARSE-027` | error | unexpected token <text> at top level |
| `E-PARSE-028` | error | unterminated interpolation in f-string |

### A.25 PAT — Or-patterns

| Code | Severity | Condition |
| --- | --- | --- |
| `E-PAT-OR` | error | or-pattern alternatives bind different names or types: <text> |

### A.26 SLICE — Slicing

| Code | Severity | Condition |
| --- | --- | --- |
| `E-SLICE-BOUND` | error | slice bound is not a valid index into this sequence: <text> |
| `E-SLICE-ORDER` | error | slice start <number> is greater than its end <number> |
| `E-SLICE-STEP` | error | invalid slice or for loop step <text>: a slice is contiguous, so its step must be 1, and a range's step must be positive |
| `E-SLICE-UTF8` | error | string slice cuts through a UTF-8 code point: byte <number> is a continuation byte |

### A.27 STR — String literals

| Code | Severity | Condition |
| --- | --- | --- |
| `E-STR-DELIM` | error | mismatched raw string delimiter: opened with <number> '#' and closed with <number> |
| `E-STR-RAWTERM` | error | unterminated raw string: the opening delimiter has no closing one |

### A.28 TRAIT — Traits and dynamic dispatch

| Code | Severity | Condition |
| --- | --- | --- |
| `E-TRAIT-DEFAULT` | error | trait `<text>` declares a body for `<text>`: default method bodies are not dispatched yet, declare the signature and implement it in every impl |
| `E-TRAIT-IMPL` | error | `<text>` does not match the signature trait `<text>` declares for it: <text> |
| `E-TRAIT-METHOD` | error | `impl <text>` does not implement `<text>`: the trait declares `fn <text>` and every method a trait declares needs an implementation |
| `E-TRAIT-OBJECT` | error | trait `<text>` is not object-safe: `<text>`: a `dyn <text>` trait object cannot be built from it |

### A.29 TRY — `try`/`catch`/`finally`

| Code | Severity | Condition |
| --- | --- | --- |
| `E-TRY-FINALLY` | error | the `finally` block of a `try` cannot complete normally: it must not `return`, `break` or `continue`, and it yields no value |
| `E-TRY-TYPE` | error | `catch` clause binds <text>, which the `try` block cannot fail with; its errors are <text> |
| `E-TRY-UNREACH` | error | unreachable `catch` clause: an earlier clause already catches <text> |
| `W-TRY-NOERR` | warning | the `try` block cannot fail: it contains no operation that reports an error, so no `catch` clause can ever run |

### A.30 TYPE — Types

| Code | Severity | Condition |
| --- | --- | --- |
| `E-TYPE-001` | error | <text> |
| `E-TYPE-002` | error | ? operator requires a Result<T, E> value, got <text> |
| `E-TYPE-003` | error | ? operator used in a function that does not return Result<_, _> |
| `E-TYPE-004` | error | a for loop over a range binds a single loop variable, e.g. `for i in 0..n` |
| `E-TYPE-005` | error | a range expression (`..`) is only supported as the iterable of a `for` loop, e.g. `for i in 0..n` |
| `E-TYPE-006` | error | attr macro <text>: cannot serialize item of type <type> |
| `E-TYPE-007` | error | cannot apply '<text>' to <text> and <text>: a string supports concatenation with '+' and the comparison operators only |
| `E-TYPE-008` | error | cannot apply '<text>' to <text> and <text>: the operands have no common numeric type |
| `E-TYPE-009` | error | cannot apply '<text>' to <text> and <text>: the operands have no common numeric type <text> |
| `E-TYPE-010` | error | cannot apply '+' to <text> and <text>: string concatenation needs two strings |
| `E-TYPE-011` | error | cannot explicitly supply argument for infer-only parameter in <text> |
| `E-TYPE-012` | error | cannot compare <text> with <text> |
| `E-TYPE-013` | error | cannot dereference <text> |
| `E-TYPE-014` | error | cannot assign <text> to <text> |
| `E-TYPE-015` | error | cannot return <text> from a <text> declared to return <text> |
| `E-TYPE-016` | error | comptime for loop bounds could not be evaluated at compile time |
| `E-TYPE-017` | error | comptime for loop exceeds 1024 iterations (limit) |
| `E-TYPE-018` | error | comptime if condition could not be evaluated at compile time |
| `E-TYPE-020` | error | for loop range bounds must be integers, but they have types <text> and <text> |
| `E-TYPE-021` | error | if condition must be bool, got <text> |
| `E-TYPE-022` | error | if/else <text> branch yields no value, but the other branch yields <text> |
| `E-TYPE-023` | error | if/else branches have mismatched types: <text> vs <text> |
| `E-TYPE-024` | error | integer expression evaluates to <text>, which does not fit in <text> |
| `E-TYPE-025` | error | missing type argument for generic parameter `<text>` of <text> |
| `E-TYPE-026` | error | missing type argument for generic parameter `<text>` of type alias `<text>` |
| `E-TYPE-027` | error | recursive <text> `<text>` has infinite size (cycle: <text>): <text> stores `<text>` inline; indirect it through a reference/pointer (`&<text>`) or a heap container such as `Vec<<text>>` |
| `E-TYPE-028` | error | tuple index out of range |
| `E-TYPE-029` | error | type <text> has no associated constant <text>; the primitive integer types define MAX and MIN |
| `E-TYPE-030` | error | type <text> is not a tuple, so it has no field <number> |
| `E-TYPE-031` | error | type alias `<text>` does not take generic arguments |
| `E-TYPE-032` | error | type alias `<text>` is cyclic and cannot be expanded |
| `E-TYPE-033` | error | type alias `<text>` takes <number> type argument(s), got <number> |
| `E-TYPE-034` | error | type parameter <text> does not take generic arguments |
| `E-TYPE-035` | error | undefined name <text> |
| `E-TYPE-036` | error | unknown binary op <text> |
| `E-TYPE-037` | error | unknown integer type suffix <quoted> in literal <text> |
| `E-TYPE-038` | error | unknown trait <text> for dyn |
| `E-TYPE-039` | error | unknown type <text> (env depth=<number>) |
| `E-TYPE-040` | error | unsupported expression <type> |
| `E-TYPE-041` | error | where predicate in <text> could not be evaluated at compile time |
| `E-TYPE-042` | error | where predicate in <text> evaluated to false |
| `E-TYPE-043` | error | the suffix <text> is not a float literal suffix (only f32 and f64 are accepted), so <text> has type f64 |
| `E-TYPE-044` | error | the operator of a compound assignment <text> has no meaning for the type of its target, <text>, which has no arithmetic for it |
| `E-TYPE-045` | error | cannot cast <text> to <text>: `as` converts numbers (every integer width, `char`, f16/f32/f64) and addresses (`&T`/`*T`) only, and the operand or the target is neither |
| `E-TYPE-046` | error | <text> is a type, not a value: <text> is not a field access or a method call, and an associated item is reached with `::`, so write <text> |

### A.31 UNPACK — Destructuring

| Code | Severity | Condition |
| --- | --- | --- |
| `E-UNPACK-ARITY` | error | destructuring pattern or target list binds <number> element(s), but the value has <number> |
| `E-UNPACK-DUP` | error | duplicate binding `<text>` in one destructuring pattern or assignment |
| `E-UNPACK-FIELD` | error | struct pattern names an unknown field `<text>`, or omits fields without `..` |
| `E-UNPACK-REST` | error | `..` rest element in an unsupported position |

### A.32 USE — Imports and visibility

| Code | Severity | Condition |
| --- | --- | --- |
| `E-USE-CYCLE` | error | re-export cycle: `<text>` re-exports itself through `<text>` |
| `E-USE-DUP` | error | duplicate imported name `<text>`: already bound by another `use` |
| `E-USE-GLOB` | error | glob import `<text>` is not enabled; name the imported items explicitly |
| `E-USE-PRIVATE` | error | private item <text> is not accessible from module <text> |
| `E-USE-UNRESOLVED` | error | use path `<text>` does not resolve: `<text>` |
| `E-USE-VIS` | error | `<text>` is private, so importing it into module `<text>` is not allowed |

### A.33 WHERE — `where` clauses

| Code | Severity | Condition |
| --- | --- | --- |
| `E-WHERE-BOUND` | error | type `<text>` does not satisfy the `<text>` bound on type parameter `<text>` of `<text>` |
| `E-WHERE-DUP` | error | duplicate `where` predicate `<text>` |
| `E-WHERE-PARSE` | error | a `where` clause needs a bound (`T: Trait`) or a compile-time predicate (`N > 0`) |
| `E-WHERE-UNKNOWN` | error | `where` names a type parameter or trait the declaration does not have: <text> |

### A.34 WITH — `with` statements

| Code | Severity | Condition |
| --- | --- | --- |
| `E-WITH-ASYNC` | error | `async with` is not supported: Kova has no suspending cleanup, so an asynchronous resource would not be released by `with` |
| `E-WITH-ESCAPE` | error | `with` resource `<text>` escapes its own block: <text>, but the cleanup runs at the end of that block, so the escaped reference would outlive the resource it names |
| `E-WITH-PARSE` | error | malformed `with` statement: <text> |
| `E-WITH-TRAIT` | error | `with` resource type `<text>` does not implement `<text>`, so there is no cleanup to run: add `impl <text> for <text> { fn close(self) { .. } }` |
| `W-WITH-UNUSED` | warning | `with` binds `<text>`, but the body never uses it, so the block only acquires and releases the resource |

