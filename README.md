# Kova Compiler

Kova is a **typed, reference-counted, async-capable** programming language. This
repository contains a self-contained compiler for Kova implemented in
[Go](https://go.dev) 1.24 — the *stage-0 bootstrap compiler* — targeting native
executables through textual [LLVM IR](https://llvm.org/docs/LangRef.html)
assembled by `llc-19` and linked by `gcc`.

There is **no C runtime**. The runtime is Kova source under `std/runtime/`,
type-checked by this compiler and emitted into the same module as the program,
so a linked object needs nothing but libc. See
[Runtime and the Kova-written standard library](#runtime-and-the-kova-written-standard-library)
for how that happened and what it replaced.

The compiler does not yet host itself: it is written in Go, and the Kova-written
front end is being built beside it, pinned by the parity contracts in
`compiler/PARITY.md` and `compiler/PARITY-SEMA.md`. See
[Hosting and the Bootstrap Stages](#hosting-and-the-bootstrap-stages) for what
that means concretely, including what is *not* there yet.

The compiler is structured as a classic pipeline:

```
                          +-----------+
   Kova source (.kova)  |  source   |   raw bytes + line/column resolution
                          +-----------+
                                |
                                v
                          +-----------+
                          |   lexer   |   Token stream (with spans)
                          +-----------+
                                |
                                v
                          +-----------+
                          |  parser   |   AST (lossless surface tree)
                          +-----------+
                                |
                                v
                          +-----------+
                          | resolver  |   global symbol table + type registry
                          +-----------+
                                |
                                v
                          +-----------+
                          | checker   |   type checking + HIR lowering
                          +-----------+
                                |
                                v
                          +-----------+
                          |   HIR     |   typed, named-resolution IR
                          +-----------+
                                |
                                v
                          +-----------+
                          | LLVM emit |   textual LLVM IR (.ll)
                          +-----------+
                                |
                                v
                          +-----------+
                          |  llc-19   |   native object file (.o)
                          +-----------+
                                |
                                v
                          +-----------+
                          |   gcc     |   link .o + libc -> exe  (no runtime archive)
                          +-----------+
                                |
                                v
                          +-----------+
                          | executable|
                          +-----------+
```

Each stage reports diagnostics through a single `*diagnostics.Bag` so error
messages can always point back to the exact byte span that caused them.

The parser is also built to make progress on broken input. An item whose header
is unusable is reported once and then skipped, and a token that cannot begin the
construct being parsed is always consumed, never just reported: e.g. the `<` of
`enum Wrap<T>` (Kova spells generics `Wrap[T]`) yields one diagnostic per stage
and the enum body is resynchronized, instead of re-reporting the same token on
every iteration of the variant loop. Recovery never repeats itself either: a
diagnostic that repeats a span and message already reported is dropped, because
a cascade of nested unclosed delimiters hands the user the *same* message once
per nesting level - `fn main() {` followed by 2000 `{` reported
`expected '}', found EOF` 999 times, and 2000 unclosed `(` in a `return`
expression reported `expected ')', found ;` once per level - and only the first of
each is information. On top of that no run emits more than `maxParseErrors`
(1000) *distinct* diagnostics, and a parser that reports 1000 already-reported
diagnostics without moving on gives up quietly, so malformed source can never
spin the compiler or grow the diagnostics bag without bound. The most common
header mistake is a reserved keyword where a name belongs: `fn use()`,
`struct loop`, `type while`, ... Each is rejected with one source-spanned
diagnostic that names the token as a keyword (`expected function name, found
keyword \`use\``) and the rest of the file is still parsed.

---

## Project Layout

| Path | Purpose |
| --- | --- |
| `cmd/kova/main.go` | CLI driver: `kova build / run / check / ir` |
| `pkg/source/source.go` | `SourceFile` with line/column resolution |
| `pkg/diagnostics/diagnostics.go` | `Diagnostic`, `Bag`, span-based errors |
| `pkg/lexer/lexer.go` | Tokenizer (identifiers, keywords, literals, operators, attributes, f-strings) |
| `pkg/ast/ast.go` | AST node definitions |
| `pkg/parser/parser.go` | Recursive-descent parser with Pratt-style precedence |
| `pkg/sema/sema.go` | `Program` container + `Analyze` entry point |
| `pkg/sema/types.go` | `Type` representation, `TypeTable`, builtin types |
| `pkg/sema/scope.go` | Lexical scope chain |
| `pkg/sema/resolver.go` | Top-level declaration pass + `use` resolution |
| `pkg/sema/checker.go` | Type checker + HIR lowering |
| `pkg/sema/checker_calls.go` | Builtin function & method dispatch (incl. `Vec.map/filter/fold`, UTF-8 helpers) |
| `pkg/sema/hir.go` | HIR node definitions (typed, name-resolved) |
| `pkg/modloader/modloader.go` | Module discovery: `mod` submodules + `use std::X` imports, with import-cycle detection (Unseen/Loading/Loaded/Failed states + active import stack); a module path is derived from the file's nova-relative location, so one file reached through several `mod` declarations is loaded and registered once |
| `pkg/codegen/llvm/emitter.go` | LLVM IR text emitter |
| `pkg/codegen/llvm/emitter_statements.go` | For-loop lowering (UTF-8 scalar iteration, Vec/array/slice) |
| `pkg/codegen/llvm/emitter_calls.go` | Method-call lowering (incl. `vec_map`/`vec_filter`/`vec_fold`) |
| `pkg/codegen/llvm/emitter_closure_call.go` | Helper for indirect calls through closure values |
| `pkg/codegen/llvm/emitter_result_methods.go` | Result/Option method lowering (map/map_err/and_then/or_else/unwrap_or/etc.) |
| `pkg/codegen/llvm/emitter_try.go` | `?` operator lowering (early-return on Err) |
| `std/string.kova` | Pure-Kova UTF-8 / ASCII validation library |
| `std/collections.kova` | Pure-Kova Vec<i32> algorithms (sum, max, min, reverse_i32) |
| `std/io.kova` | Pure-Kova stdin/stdout/stderr + byte-level I/O + Result-aware `read_line_result()` |
| `std/fs.kova` | Pure-Kova filesystem wrappers (Result-aware + legacy read/write/append/exists/remove/mkdir/rename) |
| `std/result.kova` | Documentation-only module for the built-in Result<T,E> type |
| `std/net/tcp.kova` | Nested std module for testing multi-segment imports |
| `std/crypto/hash/sha256.kova` | 3-segment nested std module for testing |
| `std/runtime/runtime.kova`, `std/runtime/strings.kova`, `std/runtime/collections.kova`, `std/runtime/format.kova`, `std/runtime/io.kova`, `std/runtime/fs.kova`, `std/runtime/gc.kova`, `std/runtime/args.kova` | The runtime, written in Kova. `extern "C" fn` definitions keep their C symbol names, so the emitter's existing `declare`s and the runtime's definitions are the same functions; `pkg/rtsrc` compiles these into every program's module. There is no C runtime file and no runtime archive |
| `compiler/ast.kova`, `compiler/ast.shape` | The AST mirror, generated from `pkg/ast` and `pkg/diagnostics` by `cmd/astgen` and pinned fresh by `make test`. Its existence is what lets a Kova-written front end consume the same tree shape stage-0 does |
| `compiler/PARITY.md`, `compiler/PARITY-SEMA.md` | The token/AST and diagnostic parity contracts a Kova-written front end and analyzer must satisfy, byte for byte, against stage-0 |
| `spec/` | The normative language specification, chapters 00–11, with every complete example checked by `spec/check.sh` |
| `.github/workflows/ci.yml`, `.github/workflows/release.yml` | Remote validation on every push, and the tag-triggered release |
| `examples/*.kova`, `examples/*/main.kova` | Single-file examples (Hello, Fibonacci, structs, enums, loops, async, attributes) and multi-file nova examples (`multimod/`, `acceptance/result_io/`) |
| `Makefile` | `build`, `ci`, `test`, `test-integration`, `test-acceptance`, `spec`, `examples`, `install`, `package`, `release`, `coverage`, `vet`, `fmt`, `clean` |

---

## Build & Run

### Prerequisites

- **Go** 1.24 or newer (the project uses `go.mod` with `go 1.24`).
- **LLVM 19** — specifically the `llc-19` binary on `PATH` (used to compile
  emitted `.ll` IR to a `.o` object file).
- **gcc** (or `clang`) — the linker: `llc-19` produces the object file and `gcc`
  links it against libc. There is no runtime archive to compile, because the
  runtime is Kova source emitted into that same object.

If you are using a locally-extracted Go installation, set `GOROOT` and prepend
its `bin` to `PATH`:

```sh
export GOROOT=/path/to/go-1.24
export PATH=$GOROOT/bin:$PATH
```

### Building

```sh
make            # builds ./kova
make ci         # runs what the CI workflow runs, in the same order: build, vet, unit, integration, acceptance, spec
make test       # runs go test ./... (includes the AST-mirror freshness guard)
make test-integration   # runs the end-to-end integration suite
make test-acceptance    # runs the Section 8 acceptance programs
make examples   # builds & runs every example program (single-file + multi-file novas)
make install    # installs ./kova into $(PREFIX)/bin and std/ into $(PREFIX)/share/kova/std (may need sudo)
make package    # rebuilds the release archive kova-compiler.zip
make release-dry-run VERSION=v0.1.0   # builds the release assets and SHA256SUMS without publishing
make clean      # removes ./kova, *.o, *.ll, a.out
```

`make ci` is the local copy of the CI job: it runs `build`, `vet`, `test`,
`test-integration`, `test-acceptance` and `spec` in that order, stops at the
first failure naming the step, and prints a one-line summary at the end. It is
what to run to reproduce a red workflow without reading the YAML;
`pkg/harness/ci_make_target_test.go` fails if `make ci` and
`.github/workflows/ci.yml` drift apart.

`make spec` runs `spec/check.sh`, which compiles and runs every program marked
`<!-- kova:program -->` in `spec/` and also drives the three test suites
(`spec/check.sh --spec` runs only the marked examples). CI's last step is
`spec/check.sh --spec`, since the suites have their own steps; `make ci` runs
the same command.

A plain `go build -o kova ./cmd/kova` also works if you don't have
`make` available.

`make build` passes `-buildvcs=false` (the default `GOFLAGS`) so that it also
works when the sources are extracted beneath a directory containing a broken
`.git`; see [Testing](#testing) for why that matters.

---

## Runtime and the Kova-written Standard Library

A build produces **one object** and links it against libc. There is no runtime
archive to compile, no C runtime source to find, and no second link input,
because the runtime is Kova source that the compiler type-checks and emits
alongside the program.

What this replaced: `runtime/kova.c` and `runtime/kova.h`, compiled by `gcc` into
`runtime/libkova.a` and linked into every executable. The port moved every
`kova_*` symbol the emitter calls into `std/runtime/*.kova`, and the C file, the
archive, the `runtime` make target, the `--no-runtime` flag and the
`KOVA_RUNTIME`/`KOVA_RUNTIME_DIR` overrides were deleted with it. The guard that
keeps them deleted is `pkg/harness/no_c_runtime_test.go` (plus
`readme_no_c_runtime_test.go` for this page and `e2e_no_c_runtime_test.go` for
emitted IR).

### How a Kova runtime works

A runtime function is spelled `extern "C" fn` **with a body**, and `pub` when
another module calls it:

```kova
pub extern "C" fn kova_vec_get(data: *u8, len: i64, elem_size: i64, idx: i64) -> *u8 {
    if idx < 0 || idx >= len {
        return 0 as *u8
    }
    return data + idx * elem_size
}
```

`pub` is needed because the emitter's call is written in the *program's* module,
not in `std/runtime/collections.kova`; a helper that only its own module calls
needs no `pub`, and most of the runtime's internal helpers are declared without it
(chapter 06 §10: `pub` governs cross-module access only).

`extern` suppresses name mangling, so the emitted symbol is exactly `kova_vec_get`
— the name the emitter already declares — and the body makes it a definition
rather than a declaration, so the C ABI in chapter 08 §4 applies to both sides.
Nothing else is needed: `pkg/rtsrc` locates `std/runtime/*.kova`, parses it, and
appends it to the file list sema checks and codegen emits, so the runtime is
analyzed by the same type checker as user code and lands in the same module.

Three consequences are worth knowing as a user:

- **The runtime is type-checked on every build.** A mistake in it is a diagnostic
  in `std/runtime/*.kova`, not a `cc1:` error from a C compiler that is no longer
  in the build path.
- **There is nothing to opt out of.** `--no-runtime` is gone because a build is
  always one object; a program whose outside calls are all libc `extern`
  declarations simply never pulls the runtime in.
- **Finding the runtime is finding `std/`.** `pkg/modloader` searches for the
  `runtime` directory with the same candidate list it uses for `use std::…`
  (see [Standard Library](#standard-library)): `$KOVA_STD` first, then the
  directories derived from the running executable, then the build-time root, then
  the working-directory walk, then `/usr/local/share/kova/std`. When none
  matches, the compiler reports `no Kova runtime source found` and lists every
  directory it tried.

### What the runtime provides

| Area | Source |
| --- | --- |
| Managed allocator, reference counts, cycle collection, live/freed counters | `std/runtime/gc.kova` |
| Panic and abort entry points, process arguments (`arg_count`, `arg`) | `std/runtime/runtime.kova`, `std/runtime/args.kova` |
| String construction, comparison, search, trim, case, split, repeat, replace, UTF-8 | `std/runtime/strings.kova` |
| Integer/float/bool/char/string printing and the f-string formatters | `std/runtime/format.kova` |
| `Vec`, `HashMap` and `Set` storage | `std/runtime/collections.kova` |
| stdin/stdout/stderr, line reading, whole-input reading, EOF | `std/runtime/io.kova` |
| File read/write/append/exists/remove/mkdir/rename, errno mapping | `std/runtime/fs.kova` |

`pkg/rtsrc/rtsrc_test.go` pins that every symbol the emitter calls has a Kova
definition, that no symbol is defined twice, and that no ported symbol is still a
bare declaration; chapter 08 §5 is the normative statement of the interface.

## Hosting and the Bootstrap Stages

The compiler in this repository is written in Go. That is deliberate and
temporary: it is the **bootstrap**, and the language is expected to compile
itself. Three stages name the parts of that:

| Stage | Produced by | What it is |
| --- | --- | --- |
| **stage-0** | `make build` (this repository) | the Go compiler; the reference implementation today |
| **stage-1** | stage-0 compiling the Kova compiler source | the first compiler for Kova, written in Kova |
| **stage-2** | stage-1 compiling the same source | the fixed point: stage-1 and stage-2 must agree |

The fixed point is the real proof. A language feature that only stage-0 can
express is a feature the language does not have, and a compiler that cannot
reproduce itself has a bug in one of the two stages — so the test is not "does it
build", it is "do stage-1 and stage-2 emit the **same bytes**".

### What exists today

| Piece | Where | Guard |
| --- | --- | --- |
| Stage-0, complete: lexer, parser, sema, LLVM emitter, driver | `pkg/`, `cmd/kova` | `make test`, the three suites, `spec/check.sh` |
| AST mirror — stage-0's AST and diagnostics as Kova declarations | `compiler/ast.kova`, `compiler/ast.shape`, generated by `cmd/astgen` | `make test` runs `astgen -check`, so a change to `pkg/ast` cannot land without regenerating it |
| A Kova program that builds, reads back and matches a nested tree, proving the mirror is usable | `compiler/ast_selftest.kova` | `pkg/harness/ast_mirror_test.go` |
| Front-end parity contract: identical token streams, AST dumps and diagnostics | `compiler/PARITY.md`, `compiler/PARITY-SEMA.md` | stage-0's side is executable: `pkg/frontdump` / `cmd/frontdump` and `pkg/semadump` |

### What does not exist yet

There is no Kova lexer, parser, semantic analyzer or emitter, so there is nothing
for stage-0 to compile into a stage-1 compiler:

- **There is no stage-1 binary**, and no `make` target or script that produces
  one. `scripts/bootstrap.sh` does not exist.
- **`make build` produces stage-0 only.** There is no self-hosted compiler to
  install, and the release artifacts are stage-0 plus `std/`.
- **The parity harnesses have one side.** `frontdump` and `semadump` can dump what
  stage-0 does for any fixture; there is no Kova front end to diff against them
  yet.

The order the remaining work has to happen in, and why: the lexer and parser come
first (`compiler/PARITY.md` fixes the protocol their output has to match), then
the semantic analyzer (`compiler/PARITY-SEMA.md`), then the emitter, because each
stage is compared against stage-0 before the next one can be trusted.

### How stage-1 and stage-2 will be built

Once the Kova compiler source can be compiled by stage-0, the three-stage build
is:

```sh
make build                                    # stage-0: ./kova
./kova build compiler/main.kova -o kova-stage1   # stage-1: a compiler written in Kova
./kova-stage1 build compiler/main.kova -o kova-stage2   # stage-2: the fixed point
```

and the check is that the two hosted stages agree — byte-identical emitted IR for
the compiler source and for every fixture in `tests/integration`, plus the full
suite run through `kova-stage1`:

```sh
diff <(./kova-stage1 ir compiler/main.kova) <(./kova-stage2 ir compiler/main.kova)
```

`scripts/bootstrap.sh` is where those commands will live, and a CI `bootstrap`
job is where they will run. **Neither exists yet** — the commands above name the
build that has to exist, not a build you can run in this tree today.

Chapter 11 §5.1 of the specification is the normative statement of this: stage-0
is the reference implementation *and* a bootstrap, and a hosted compiler is
judged by agreement with it, byte for byte, rather than by re-reading the prose.

## CLI Usage

The `kova` binary exposes four subcommands:

| Command | Description |
| --- | --- |
| `kova build <file.kova> [-o out]` | Compile to a native executable (default `a.out`) |
| `kova run <file.kova> [args...]` | Compile and execute in one step |
| `kova check <file.kova>` | Type-check only; emit no code |
| `kova ir <file.kova> [-o out.ll]` | Emit LLVM IR text only |

Common flags accepted by every command:

| Flag | Effect |
| --- | --- |
| `-o PATH` | Output path (`a.out` for `build`, `out.ll` for `ir`) |
| `-O LEVEL` | LLVM optimization level (0–3, default 0) |
| `-v` | Verbose output (prints intermediate paths) |
| `--keep-ll` | Keep the intermediate `.ll` file |
| `--keep-o` | Keep the intermediate `.o` file |

There is nothing to opt out of at link time: every build produces one object and
links it against libc, because the runtime is Kova source inside that object.
A program whose external calls are all libc `extern "C"` declarations needs no
special flag — `tests/integration/test_extern_libc*.kova` are ordinary fixtures.

### Environment variables

| Variable | Effect |
| --- | --- |
| `KOVA_STD` | Directory holding the standard library (`std/<name>.kova`). |
| `KOVA_TEST_TIMEOUT` | Seconds before a step of `tests/run_integration.sh` (and the acceptance suite, which reuses it) is killed and reported as a hang (default 30). |

A build needs no other path, because there is no runtime file to find. The
compiler locates `std/` — which holds the standard library *and* the runtime
(`std/runtime/*.kova`) — without depending on the current working directory,
in this order (`pkg/modloader` `stdSearchDirs`):

1. `$KOVA_STD`, when set: an explicit instruction, so it comes first.
2. directories derived from the running executable — `<exe-dir>/std` (the
   in-tree layout `make build` produces), `<exe-dir>/../std`, and
   `<exe-dir>/../share/kova/std` (the installed `<prefix>/bin/kova` layout that
   `make install` sets up).
3. `<build-root>/std`, the project root baked in at build time with
   `-ldflags "-X main.buildRootDir=$(ROOT_DIR)"` — the fallback that keeps a
   *relocated* binary (a copied file, a release asset) working.
4. `<dir>/std` walking up to 8 parents of the current working directory: the
   historical development-checkout behaviour, kept as a fallback.
5. `/usr/local/share/kova/std`, the system-wide install.

Because `std/` is required, a release asset ships it beside the binary
(`scripts/release.sh`); a bare `kova` copied somewhere else still builds
programs only if it can reach a `std/` by one of the rules above.

### Examples

```sh
# Type-check a file without compiling:
./kova check examples/hello.kova

# Emit LLVM IR text:
./kova ir examples/fibonacci.kova -o fib.ll

# Build a native executable:
./kova build examples/structs.kova -o structs

# Compile and run in one shot:
./kova run examples/enums.kova

# A multi-file example nova is run through its entry file main.kova;
# `make examples` discovers and runs these too, not only examples/*.kova:
./kova run examples/multimod/main.kova
```

### Diagnostic codes

Every error and warning the compiler emits carries a **stable code** next to the
severity word, before the message:

```
examples/conv.kova:7:14: error[E-TYPE-014]: cannot assign i64 to u8
  |     let small: u8 = big
  |                    ^
```

The code is the diagnostic's *identity*; the message beside it is prose and may
be reworded without changing the code. Warnings use the identical form with a
`W-` code:

```
warning[W-MATCH-001]: unreachable match arm: an earlier arm already matches every value
```

A failure that happens outside a compilation — a missing input file, a failing
`llc`/`gcc`/`ar` — has no span to point at, so it prints the same
`severity[CODE]: message` shape without a location:

```
error[E-CLI-001]: no input file
```

**Grammar.** A code is `E-<AREA>-<NAME>` for errors and `W-<AREA>-<NAME>` for
warnings, matching

```
^[EW]-[A-Z0-9]+-[A-Z0-9]+(-[A-Z0-9]+)*$
```

`<AREA>` is a subsystem noun, `<NAME>` a mnemonic (`E-DIAG-UNREG`) or a
zero-padded number (`E-TYPE-014`) — never both in one code. A mnemonic reads
better for the handful of codes a user handles by hand; a number keeps the long
tail collision-free. `grep -o 'error\[[^]]*\]'` on a build log lists every
distinct condition without parsing prose.

**Where codes are listed.** `pkg/diagnostics/codes.go` is the single registry:
one typed `Code` constant per code, plus one `registryEntries` row per code
recording its severity and a one-line user-facing summary. `diagnostics.All()`
returns every entry ordered by code, and `diagnostics.Lookup` resolves one. The
current areas and their entry counts:

| Area | Codes | Covers |
| :--- | ---: | :--- |
| `E-CALL` | 119 | calls, arguments, overloads, arity, argument types |
| `E-TYPE` | 41 | type checking, inference, assignment, generics arity |
| `E-PARSE` | 27 | syntax and parser recovery |
| `E-ENUM` | 16 | enum declarations, payloads, constructors |
| `E-CONV` | 13 | `?`/`From` error conversion |
| `E-META` | 13 | derive macros and `TokenStream` |
| `E-LEX` | 11 | literal and token lexing |
| `E-NAME` | 8 | name resolution, trait lookup, conflicting impls |
| `E-BORROW` | 0 | retired with the borrow checker: the numbers stay reserved, and no code in this area is emitted |
| `E-ASSOC` | 6 | associated types: impl bindings, bounds, projections, trait objects |
| `E-CLI` | 6 | command line, input/output files, toolchain, program exit |
| `E-USE` | 6 | public-item access, `use` path resolution, re-export visibility and cycles, glob imports |
| `E-CONST` | 5 | `const`, `comptime`, associated constants |
| `E-CTOR` | 5 | struct/enum constructor fields |
| `E-MOD` | 5 | module graph and imports |
| `E-MATCH` | 4 | match compilation |
| `E-SLICE` | 4 | slice bounds, order, step, UTF-8 boundary |
| `E-TRAIT` | 4 | impl conformance, object safety, trait default bodies |
| `E-UNPACK` | 4 | destructuring arity, fields, repeated bindings, rest placement |
| `E-WHERE` | 4 | `where` clauses and generic bounds |
| `E-DIAG` | 3 | the registry itself |
| `E-FMT` | 3 | f-string interpolation and format specs |
| `E-STR` | 2 | raw string delimiters and termination |
| `E-EXPR` | 2 | a construct used where a value is consumed but produces none |
| `W-MATCH` | 2 | unreachable match arms |
| `E-BYTES` | 1 | a byte string used where text is required |
| `E-PAT` | 1 | or-pattern alternative rules |
| `W-CALL` | 1 | `spawn` on a non-`Future` |
| `W-DIAG` | 1 | an unregistered/unused registry entry |
| `W-LET` | 1 | an `if let` whose `else` branch can never run |

That is 325 codes in total: 320 errors and 5 warnings. The counts are a snapshot,
not a contract — `TestEveryRegisteredCodeIsEmitted` fails the build if a
registered code has no call site, so this table can only go stale by
under-reporting a code that was just added.

**Rules.** One code per condition a user can act on differently; the same code
may be emitted from several call sites, because it identifies the condition and
not the location. Codes are immutable: rewording a message never changes its
code, existing numbers are never renumbered, and a retired code is reserved for
ever — an old bug report must not come to mean something else. Codes are fixed
compiler constants, never interpolated from paths, identifiers or environment
values.

**Adding a code.** Add the constant, the registry entry and the call site that
emits it *in the same edit*; the three invariants are enforced by tests rather
than by review:

| Mistake | Caught by |
| :--- | :--- |
| literal that breaks the grammar | `E-DIAG-FMT` from `BuildRegistry` |
| the same code claimed twice | `E-DIAG-DUP` from `BuildRegistry` |
| `E-`/`W-` prefix disagrees with the registered severity | `E-DIAG-DUP` from `BuildRegistry` |
| `Bag.Error`/`Bag.Warning` called with an unregistered code | `E-DIAG-UNREG`, reported instead of the message |
| a registered code no call site emits | `W-DIAG-UNUSED` from the unused-code test |

`pkg/diagnostics/codes_test.go` holds those tests; the unused-code test scans the
compiler's own source with `go/ast` for identifiers naming a registered code, so
a registry entry without a call site fails the build. Because the invariants are
checked at package initialisation too, an invalid registry makes the compiler
refuse to start rather than print an identity nothing can look up. Notes carry
no code: a note annotates the diagnostic above it and is not a condition of its
own.

**Tests and fixtures.** Negative fixtures in `tests/integration` and
`tests/acceptance` assert `error[<CODE>]: <message>`; `tests/run_integration.sh`
requires the code prefix and fails a negative case with `CODE-MISSING` if it is
absent, so a fixture cannot silently keep asserting prose. A new error gets a
fixture that pins its code plus the message text; the message must remain
byte-identical apart from the prefix.

---

## Language Features (v1)

| Status | Feature |
| :---: | :--- |
| ✅ | **Functions** (incl. `async fn`, `extern fn`, generic skeleton `[T]`) |
| ✅ | **Structs** with fields, default values, `pub` visibility |
| ✅ | **Enums** — unit, tuple, and struct variants, with real payload construction (`Shape::Circle(5)`) and payload-binding patterns; nested, generic and cross-module enums included; a struct/enum that stores itself by value is rejected at check time as infinitely sized (indirect it with `&T` or `Vec[T]`), and generic enums/variant constructors use the `[T]` turbofish (`enum List[T]`, `Maybe::Just[i32](21)`) |
| ✅ | **Traits** (declaration skeleton; dispatch is roadmap) |
| ✅ | **`impl` blocks** for inherent + trait methods |
| ✅ | **Primitives**: `i8 i16 i32 i64 isize` / `u8 u16 u32 u64 usize` / `f16 f32 f64` / `bool char str String` |
| ✅ | **Named constants** — `const NAME: T = <constant expression>` (the annotation is optional, like `let`'s); the initializer must be a literal, another constant (including a forward reference), an associated integer constant such as `u64::MAX`, or arithmetic/comparison over those, and is folded at compile time, so a use of the name *is* the literal — it needs no storage and works in every position a literal works in, including the count of `[val; N]` and the length of `[T; N]`; a non-constant initializer is rejected at the declaration (`constant N must be initialised with a constant expression: …`), a constant defined in terms of itself is `constant A is defined in terms of itself`, and a `const` inside a block reports `const declarations are only allowed at item level; use let for a local binding`; a non-`pub` constant of another module is rejected at its use site (`constant m::SECRET is private and cannot be accessed from module`), on the expression path and on the compile-time array-length/repeat-count path alike — see [Named constants](#named-constants-const) |
| ✅ | **Integer literals** — decimal, `0x`/`0o`/`0b` and `_` separators; an unsuffixed literal that does not fit `i32` is typed `i64` (so `let big: i64 = 9000000000` prints `9000000000`); a type suffix selects the type in every base, including one ending in a digit (`42u64`, `0xFFu8`), and an unknown suffix is reported, and a literal that cannot fit the integer type of its position — including a struct field, an array element, a tuple element, a `return` value, a body's trailing expression, a `match` arm or an annotated closure body — is a compile-time error (`integer literal 9000000000 does not fit in i32`) instead of a silent truncation, while an unsuffixed literal whose position already declares an integer type takes that type when the value fits it (`let u: u8 = 42`, `let w: u32 = 1`, `let n: usize = 10`, `let x: i8 = -5`, `let b: [u8; 2] = [1, 2]`), so an unsigned or narrowing annotation is honoured instead of being compared with the `i32` default, and the same rule retypes a bare literal beside a *non-literal* operand that already has the declared type, so the two spellings of one sum agree (`let x: u8 = 3; let a: u8 = 1 + x` and `let a: u8 = x + 1` both take `u8`, in either order, and a `u32`/`usize` sibling keeps its own width) while a sibling of another type still names the real types (`let u: u8 = 1 + y` with `y: i64` is `cannot assign i64 to u8`) and a literal the annotation cannot hold keeps its range diagnostic (`let u: u8 = 300 + x` is `integer literal 300 does not fit in u8`), and with no annotation at all a bare literal beside a *wider* operand takes that operand's type, so a boundary value is usable by name (`println(i64::MAX > 0)` and `println(0 < i64::MAX)` are both well-typed comparisons, as are the literal spelling `9223372036854775807 > 0`, `i64::MIN < 0`, `u64::MAX > 0` and `i64::MAX > 0i64`) while a literal the *promoted* operand type cannot hold keeps the range diagnostic at the literal's own position, which after the promotion is the pair with no lossless common type at all (`let small: i32 = 5; println(small + 18446744073709551615)` is `integer literal 18446744073709551615 does not fit in i32`, and `let x: u8 = 3; println(x + 300)` is `integer literal 300 does not fit in u8`), because `let small: i32 = 5; println(small < i64::MAX)` and `println(small + 9000000000)` promote to `i64` and are accepted (printing `true` and `9000000005`); an array literal is as wide as its widest element and its elements are compared with one another, so `[1, "x"]` is `type mismatch in array literal: element 2 has type &str, but the array's element type is i32` rather than invalid LLVM IR, while an element of a different integer width or signedness (`[1, 2u8]`, `[2u8, 1]`, `[1, 2usize]`) is still accepted and converted at the store, and the same lossless join widens a narrower *float* element (`[1.5f32, 2.5]` is a `[f64; 2]` printing `1.5` and `2.5`, the way `1.5f32 + 2.5` already promoted) while an integer beside a float (`[1, 2.5]`) still has no common numeric type and is reported |
| ✅ | **Call arguments** — an argument is lowered at the parameter's declared type and then compared with it, so a value no coercion can make usable there is a compile-time error: `fn f(x: i64) { println(x) }` called as `f("hi")` reports “type mismatch in call to `f`: argument 1 has type &str, but the parameter has type i64” rather than printing the `&str`'s pointer bits (`100224092274695`), and `f(3)` for a `f64` parameter is rejected instead of printing `0`. The comparison applies to the arguments of function, method and trait-method calls (reached from `bindCallArgs`, the path every call with arguments takes), is skipped for a generic `T` slot and for a `Self` parameter checked outside its own `impl`, and only arguments no coercion could place at the parameter are reported, so integer widths and signedness (`g(2)` for `n: usize` keeps working, the backend converts at the store), the closure→`fn`, `&str`↔`String`, `&[T; N]`/`&Vec[T]`→`&[T]` and `Result`/`Option` rebuilds all stay accepted, and a composite value at a scalar parameter — a struct, enum, tuple, array, slice, reference, closure or trait object — is reported, because the scalar's representation is fixed and the store would read the aggregate's first word (`struct P { a: i32, b: i32 }` at `x: i64` printed `7`). A composite *argument* is compared with a composite *parameter* as well, slot by slot, because the emitter passes an aggregate argument through unchanged: `struct B { y: i32 }` at a `fn take(a: A)` parameter printed `10` (B's field read as A's), a `(1, 2)` at a `(i64, i64)` parameter, an `[1, 2]` at a `[i32; 3]` parameter (the third slot read from the stack), a `&B` at a `&A` parameter and an array at a `Vec<i32>` parameter are all reported now, while a matching composite argument, the `Result`/`Option` placeholder rebuild (`wide(Ok(0))` for `r: Result<i64, String>`) and a tuple/array literal retyped from the parameter stay accepted. A call through a *value* of a callable type — a closure or function-pointer local (`let f = |x: i64| println(x); f("hi")` printed the `&str`'s pointer bits), a fn-typed parameter or a `dyn Fn` object — is compared the same way against the callable type's own parameter list, so it is rejected too |
| ✅ | **Arrays** `[T; N]`, **tuples** `(T, U)` with field access (`.0`, `.1`, and nested chains such as `t.0.0` / `d.0.0.0`), **slices** `&[T]` (indexing follows a reference receiver: `r[i]` on a `&[T; N]`, a `&mut [T; N]`, a `&str`/`String` or a reference to any of those is the element of the pointed-to value, one dereference per reference level, on the read path and on the address path behind `r[i] = x`), and the **repeat literal** `[val; count]`, which fills every slot with `val` (the count is part of the array's type, so it must be an integer literal constant — a named `const` folds to one — and an element that owns heap storage, such as a `String`, `Vec`, `HashMap`, `Set` or a composite containing one, is refused for a count above 1, because every slot would share the one value's buffer) |
| ✅ | **References** `&T` and `&mut T` |
| ✅ | **Pattern matching** — literals, identifiers, wildcards, enums, structs, or-patterns; built-in `Ok`/`Err`/`Some`/`None` constructors accept an explicit type-argument list (`Ok[i32, String](42)`, `Some[i32](7)`, `None[i32]`); built-in variant patterns test their sub-patterns recursively, so `Ok(0)` and `Ok(_)` select different arms; string-literal patterns (`"a"`) compare string contents on both `str`/`&str` and `String` scrutinees; a tuple, enum-payload or struct pattern may name only the fields it needs and let a single `..` stand for the rest (`(first, ..)`, `(.., last)`, `(a, .., c)`, `Shape::Rect(w, ..)`, `P { a, .. }`), while a `..` outside such a pattern is rejected — see [Tuple and struct rest patterns](#tuple-and-struct-rest-patterns); a sequence pattern (`[a, b]`, `[head, ..tail]`, `[a, ..mid, c]`) tests position, its arity being the whole test — checked against an array's compile-time length, tested against a slice's or a `Vec`'s run-time one, with the element loads kept behind that test — and an or-pattern `p1 | p2` matches when any alternative does, with every alternative binding the same names and the body reading whichever one matched — see [Sequence patterns and or-patterns](#sequence-patterns-and-or-patterns) |
| ✅ | **`if let` and `while let`** — the destructuring spellings of `if` and `while`, sugar over the `match`/loop they stand for: `if let Some(v) = o { .. } else { .. }` evaluates its scrutinee once, binds in the success block only, and takes a guard (`if let Some(v) = o if v > 0`), an `else if let` chain and both branches in value position; `while let Some(x) = next() { .. }` repeats until the pattern fails, evaluating the scrutinee once per iteration, with a guard as part of the condition and `break`/`continue` addressing the loop — patterns, guards and lowering are the matcher's own, so a wrong-shaped pattern and a non-`bool` guard keep their `E-PAT-*`/`E-MATCH-004` codes, and an `else` a pattern that cannot fail makes dead is `warning[W-LET-EXHAUST]` — see [`if let` and `while let`](#if-let-and-while-let) |
| ✅ | **Match guards** — `pattern if condition => body` is a run-time test evaluated once, *after* the arm's pattern matched and its bindings were written, so a guard may read the payload the pattern bound (`Shape::Circle(r) if r > 10`); a guard that does not hold skips the arm and the following arms are tried exactly as if the pattern had failed, which makes a guarded arm refutable coverage — a match whose variants are covered only by guarded arms is non-exhaustive (`E-MATCH-003` names the missing variant) while a guarded duplicate of an earlier arm is *not* reported unreachable; a guard must be `bool` (`E-MATCH-004`), may call functions and have side effects, and combines with an or-pattern, where the guard reads whichever alternative matched — see [Match guards](#match-guards) |
| ✅ | **Destructuring and simultaneous assignment** — `let (a, b) = pair`, `let Point { x, y } = p`, `let [head, ..tail] = xs` with `_` discards, nested patterns and a `..` rest (a `&[T]` view), plus `(a, b) = (b, a)` writing locals, fields and elements from one evaluation of the right-hand side; arity, field names, duplicate bindings and misplaced rests are compile-time errors, and a destructuring assignment cannot target a non-place — see [Destructuring and Simultaneous Assignment](#destructuring-and-simultaneous-assignment) |
| ✅ | **Match exhaustiveness** — a match over a finite enum/`Option`/`Result` scrutinee must cover every variant unless a `_` or binding catch-all is present; the missing variants are named and obviously dead arms warn (`unreachable match arm`) |
| ✅ | **Match arm result types** — the arms of a match are unified and coerced, so every arm the phi selects has the same LLVM type: integer widths widen, `&str`/`String` and `Result`/`Option` payload slots are rebuilt, and arms of *different* concrete types join at the declared result type when it is a trait object both of them implement (`fn pick(n: i32) -> dyn Shape { match n { 0 => Circle { r: 2 }, _ => Square { s: 3 } } }` boxes each arm into a `dyn Shape` fat pointer); arms with no such common type keep the `match arm result type X does not match the other arms' type Y` error |
| ✅ | **User-defined error conversion** — `?` returns early with the enclosing function's error type, applying the built-in `&str`→`String` coercion or a declared `impl From<E> for E2` conversion; a missing, ambiguous, or malformed conversion is a compile-time error, and a second `impl` of the same trait for the same type is rejected at its declaration |
| ✅ | **`try` / `catch` / `finally`** — Python-shaped ergonomics over the same `Result` model, for the case where several fallible steps share one recovery path: `try { … } catch e: E { … } finally { … }`, with several typed `catch` clauses, `_` to catch without naming the error, a catch block's value as the `try`'s value, and `finally` running on the success edge, the error edge, the escaping-error edge and an early `return` — lowered to Result tags and branches, with no setjmp/longjmp and no exception table — see [`try`, `catch`, and `finally`](#try-catch-and-finally) |
| ✅ | **Decorators** — `@name` and `@name(args)` above a function hand it to a decorator function and publish the result under the same name, so the call site does not change: a decorator is an ordinary function whose last parameter and return type are the same `fn` type, the expansion is a rewrite into two ordinary functions (`double` calling `logged(__dec_0_double)`, where the latter is the body the author wrote) rather than a new calling convention, a stack applies bottom-up, a decorator's own parameters are bound from the attribute's arguments ahead of the wrapped function, and the decorated name keeps the decorator's signature — `E-DEC-UNKNOWN` (an attribute on a function that names nothing, which used to be ignored), `E-DEC-ARG` (an argument that cannot be placed at the decorator's parameter), `E-DEC-SIG` (not a decorator, a decorator whose `fn` type is not the wrapped signature, a trait method, or a type/`const`/`static`), and `E-DEC-CYCLE` (decorations that feed back into each other). A namespaced attribute that resolves to no decorator stays a foreign annotation (`@Web.Route(..)` still compiles). Not yet: a decorator on a method whose receiver is a struct or an enum, because the wrapper's closure cannot yet coerce to a `fn` value over user-defined types — see [Decorators](#decorator-wrapping-a-function-without-touching-its-call-sites) |
| ✅ | **Import cycle detection** — direct, indirect, and 3-module `mod` cycles are rejected with the full chain (`a.kova -> b.kova -> a.kova`) and a source location; diamond and repeated imports stay valid |
| ✅ | **Reliable EOF semantics** — `io::read_line_result()` distinguishes `Ok(Some(line))` / `Ok(None)` / `Err`; a blank line is never EOF, and CRLF/UTF-8/large input plus repeated reads after EOF follow the documented contract |
| ✅ | **Control flow**: `if` / `else if` / `else`, `while`, `loop`, `for x in iter`, `for i in lo..hi` / `lo..=hi` / `lo..hi..step` (a runtime numeric range, lowered to an induction-variable loop; the start, the end and the optional step are ordinary runtime expressions evaluated once, the step must be positive, and the loop variable takes their common numeric type); `xs[lo..hi]` / `xs[..]` slicing with checked bounds (see [Slicing and Ranges](#slicing-and-ranges)), `break`, `continue`, `return`, and a bare block statement `{ ... }` (its body is emitted in order and it has its own scope; a trailing bare block delivers the enclosing block's value, a non-trailing one discards its own); every one of `if`/`else`, a bare block, `match` and `for` is also an *expression* where its value is consumed - the branches and arms are unified at the declared type, a bare block yields its last expression, and a `for` collects one element per iteration into a `Vec<T>` (see [Expression-Oriented Control Flow](#expression-oriented-control-flow-blocks-if-match-and-for-as-values)) |
| ✅ | **String interpolation** `f"{x}"` with format spec support `f"{x:02x}"`; the body is a full expression, so module-qualified and nested calls work (`f"{io::eof()}"`, `f"{byte_len(io::read_line())}"`) |
| ✅ | **Raw and byte string literals** — `r"..."` and `r#"..."#` (and deeper: the closing `#` count must match the opening one), with a raw string allowed to span lines and keep its newlines, plus `b"..."`, `br"..."` and `br#"..."#` byte strings typed `[u8; N]` with the length known at compile time (index one for a `u8`, write `[..]` for a `&[u8]`); raw means no escape is processed, so `r"\d+"` keeps its backslash and `br"\x41"` is four bytes where `b"\x41"` is one, and a byte string keeps arbitrary bytes including invalid UTF-8; a byte string used where text is required is `E-BYTES-TYPE` at every position that declares text, and a malformed raw literal is `E-STR-RAWTERM` or `E-STR-DELIM` — see [Raw strings and byte strings](#raw-strings-and-byte-strings) |
| ✅ | **Const generic parameters** — a generic parameter may be a compile-time integer instead of a type: `fn dot[const N: usize](a: [f64; N], b: [f64; N]) -> f64`, the spelling PRD p3-07 uses (the older `[comptime N: usize]` denotes the same parameter, so nothing written against it changes). `N` sizes arrays, is usable as an ordinary value in the body (`return N`, `while i < N`, `N * k`), and each distinct value is a distinct monomorphization with its own symbol and its own fixed-size array type. The value is *inferred* from the argument's array length, so the calls are written `dot(a, b)`, and `dot[3](a, b)` names it explicitly; a struct infers it from the length of the array field it types (`struct Buffer[const N: usize] { data: [i32; N] }` with `Buffer { data: [10, 20, 30] }` gives `N = 3`), and `Buffer[i32, 3] { .. }` spells the whole instance out. An argument that is not an integer constant is `E-CONST-TYPE` (the parameter's declared type must be an integer), an argument that cannot be evaluated is `E-CONST-EVAL`, one that does not fit is `E-CONST-RANGE`, two lengths naming one `N` and disagreeing are `E-CONST-MISMATCH`, and an array length that could never be a constant is `E-CONST-UNSUPPORTED` — see [Const generic parameters](#const-generic-parameters) |
| ✅ | **Custom attributes** `@attribute struct Foo {}` and `@Name(key: value)` |
| ✅ | **Generics** — monomorphization of generic functions, structs, AND struct methods with type inference and turbofish syntax `Stack::new[i32]()`; a method of a generic owner whose signature says `Self` (return or parameter type) is specialised for the concrete owner, so `impl[T] Wrap[T] { fn dup(self) -> Self }` returns `Wrap<i32>` and emits `{i32}` rather than a `define {void}`/`alloca {void}` that llc rejects (`tests/integration/test_generic_method_self_return`); the same specialisation works when the generic owner is declared in another module — the declaring struct's field type expressions are looked up program-wide (`checker.structDeclFor`), so an imported `Wrap[i32]` is instantiated as `Wrap$i32` and not as a unit-valued `Wrap$unit`, whether the method returns `Self`/`Wrap[T]`, returns the type argument itself, or is a literal written in the importing module (`tests/integration/test_generic_method_xmod`); an impl method may also *build* its owner with the `Self { field: value }` literal spelling (`tests/integration/test_self_struct_literal`) |
| ✅ | **Traits** — trait definitions, `impl Trait for Type`, `dyn Trait` fat pointers with vtable-based dynamic dispatch, trait upcasting (`dyn SubTrait` → `dyn SuperTrait`), and wrapper functions for type-safe dispatch |
| ✅ | **Generic bounds and `where` clauses** — `fn f[T](x: T) -> i32 where T: Measured, T: Labelled` states the same constraint as the inline `[T: Measured]` spelling, and both are flattened into one bound list checked by one pass: a comma-separated list applies every predicate, `+` combines bounds inside one, and `where` is accepted on functions, methods, `impl` blocks, traits, structs and enums. Shape errors (unknown parameter, bound that names no declared trait, duplicate predicate, malformed clause) are reported once at the declaration as `E-WHERE-UNKNOWN` / `E-WHERE-DUP` / `E-WHERE-PARSE`; satisfaction is checked per instantiation at monomorphization (`E-WHERE-BOUND`, "type i32 does not satisfy the `Named` bound on type parameter `T` of `describe`"), where a supertrait bound stands in for its supertraits, an impl's clause constrains its methods, and `dyn` objects satisfy the bounds they name. `where N > 0` on a `comptime` parameter stays the compile-time predicate path (`E-TYPE-042`). Not yet enforced: bounds on a primitive argument (`impl Trait for i32` registers no owner) and satisfaction at struct/enum instantiation. See "Generic bounds and where clauses" |
| ✅ | **Associated types** — a trait names a related type (`type Item`), each impl supplies it (`type Item = i32`), and `Self::Item` / `I::Item` / `<I as Iterator>::Item` name it as a type. `Self::Item` in a trait signature reduces to the binding of the impl being checked (which is what makes the trait's `Option[Self::Item]` and the impl's `Option[i32]` the same signature), `I::Item` through a type parameter stays symbolic until monomorphization substitutes the argument, and a projection that can be decided and does not reduce is reported where it is written. The contract is checked per impl: a missing binding (`E-ASSOC-MISSING`), a repeated one (`E-ASSOC-DUP`), one the trait does not declare (`E-ASSOC-UNKNOWN`), one that breaks the declared bound (`E-ASSOC-BOUND`), an unresolvable projection (`E-ASSOC-PROJECT`), and `dyn Trait` for a trait with associated types (`E-ASSOC-OBJECT`). Trait defaults are supported. Not yet: bindings that mention the impl's own type parameters, and associated-type bindings on `dyn` (`dyn Iterator[Item = i32]`). See "Associated types" |
| ✅ | **`async fn`** — full state-machine lowering: each async fn becomes a state struct + init function + poll function; `await` polls the sub-future and suspends on Pending. Both spellings are accepted and lower to the same node — postfix `f().await` (the form PRD p4-01 section 7 writes) and prefix `await f()` — and the two conditions of PRD section 12 that a program can spell are reported instead of being silently accepted: `E-ASYNC-CTX` (`await` in a body that cannot suspend: a plain `fn`, a non-`async` closure, a `const` initializer, a `comptime` evaluation) and `E-ASYNC-TYPE` (`await` on something that is not a `Future<T>`, including the call of a sync-downgraded async fn). `E-ASYNC-POLL` and `E-ASYNC-FFI` are deliberately unregistered — no source program can produce them — see PRD p4-01 section 21. Not yet: real resume points (the poll switch's `resume_N` blocks re-enter the body from the start) and asynchronous `spawn` — see [Roadmap](#roadmap) |
| ✅ | **Async runtime** — `block_on(future)`, `spawn(future)`, `make_future(value)` builtins; runtime executor with poll loop |
| ✅ | **`comptime let` / `comptime fn`** — compile-time evaluation skeleton |
| ✅ | **Built-ins**: `print`, `println`, `eprint`, `eprintln`, `len`, `panic`, `block_on`, `spawn`, `make_future`, `arg_count`, `arg` |
| ✅ | **Macros** (skeleton): `vec!`, `println!`, `format!` |
| ✅ | **Explicit generic constructors** — `Ok[i32, String](42)` and the `Ok::<i32, String>(42)` spelling parse into the same explicit type-argument list, which is validated (count, known type names, payload compatibility) and honoured rather than discarded — see [Explicit generic enum constructors](#explicit-generic-enum-constructors) |
| ✅ | **Reference-counted memory with cycle collection** — the compiler emits `kova_retain`/`kova_release` around every copy and every dead owner, so an acyclic object is freed the moment its last owner goes; `gc_collect()` (and an automatic collection at a 1 MiB threshold that doubles) reclaims the cycles a count cannot, by trial deletion. There is no borrow checker, no ownership pass, and no `free` for a program to call |
| ✅ | **Standard library: Vec\<T\>** — growable heap-backed array with `push`, `pop`, `get`, `len`, `is_empty`, and `Vec::new[T]()` turbofish construction; runtime-backed dynamic allocation with automatic growth |
| ✅ | **Standard library: HashMap\<K,V\>** — hash table with `insert`, `get`, `contains`, `remove`, `len`, `is_empty`; FNV-1a hashing, open addressing with linear probing, automatic resize at 75% load factor |
| ✅ | **Standard library: Set\<T\>** — hash set (HashMap\<T, unit\>) with `insert`, `contains`, `remove`, `len`, `is_empty` |
| ✅ | **Comprehensions: all four forms** — the bracket decides the collection: `[expr for x in iter]` produces `Vec<T>`, `{expr for x in iter}` a `Set<T>`, `{key: value for x in iter}` a `HashMap<K, V>`, and `(expr for x in anArray)` a fixed-length tuple. Every form takes nested clauses (`for y in ys`) and several `if` filters per clause, and every form is lowered as the `for` loop it describes, so it walks exactly what a `for` walks |
| ✅ | **Standard library: Option\<T\>** — `Some(T)` / `None` with `unwrap`, `is_some`, `is_none` |
| ✅ | **Standard library: Result\<T,E\>** — `Ok(T)` / `Err(E)` with `unwrap`, `is_ok`, `is_err` |
| ✅ | **Standard library: String** — growable UTF-8 string with `String::new()`, `push_str`, `len` |
| ✅ | **Reference counting + cycle collector** — retain/release emitted at every copy and every dead owner, immediate free at count zero, trial-deletion cycle collection behind the `gc_collect()` builtin and an automatic 1 MiB threshold |
| ✅ | **Debug info** — DWARF line tables via LLVM `!DICompileUnit` metadata for gdb/lldb integration |
| ✅ | **Pub visibility** — non-`pub` items are not visible by short name outside their declaring module |
| ✅ | **Metaprogramming** — unified attribute system with `@Namespace.Name` syntax, `@derive(Debug)` macro, typed `@annotation` schemas with field validation, declarative `macro name!($a:expr)` expansion with substitution, built-in attribute recognition (`@inline`, `@derive`, `@deprecated`, `@cfg`, `@proc_macro`) |
| ✅ | **Cross-module nova system** — `mod foo;` loads submodules from `foo.kova` or `foo/mod.kova`; `mod foo { ... }` declares a module inline, with no file to resolve, whose body items are reached as `foo::item`; `use foo::bar;` imports symbols; `pub` visibility; `kova.toml` manifest support; multi-file compilation with recursive module discovery |
| ✅ | **First-class closures** — non-capturing and capturing closures, `move` semantics, block-bodied closures whose `return` returns from the closure itself, capturing async closures with full state-machine lowering, returning capturing closures from functions declared with `fn(...)` return types (auto-coercion via per-site thunk + heap-allocated env) |
| ✅ | **Callable trait objects** — built-in `Fn(Args) -> Ret`, `FnMut(Args) -> Ret`, `FnOnce(Args) -> Ret` trait types with vtable-based dynamic dispatch; any function pointer or closure can be coerced into a `dyn Fn(...)` fat pointer and called uniformly |
| 🚧 | **Procedural macros** — `@proc_macro` attribute is recognized but compile-time execution is limited |

---

## Memory, References, and the Garbage Collector

Kova has **no borrow checker**. There is no ownership pass, no move tracking and
no lifetime checking: `pkg/sema` type-checks a program and lowers it, and nothing
rejects a program for *how* it uses a value. Heap memory is reclaimed by
reference counting, with a cycle collector for the shapes a count cannot free,
and what remains is a model a program has to keep true about itself. Chapter 07 of the specification is the normative statement.

### What a value is

- **Inline** — scalars, `bool`, `char`, references, pointers, arrays, tuples,
  structs, enums, `Option[T]`, `Result[T, E]` — live in the bytes of the place
  that holds them; copying the bytes copies the value.
- **Heap-backed handle** — `String`, `Vec[T]`, `HashMap[K, V]`, `Set[T]` — is a
  descriptor (pointer plus length/capacity) whose bytes live on the managed
  heap. Copying the descriptor copies the *handle*, not the buffer.
- **View** — `&[T]`, `&str`, `dyn Trait` — names element storage someone else
  owns and copies nothing.

### Assignment never invalidates anything

`let t = s` leaves `s` usable, and so do `t = s`, `return s` and `move |..| s`.
Two handles over one allocation are ordinary:

```kova
fn main() {
    let s = "hello"
    let t = s
    println(s)      // accepted: the two names hold the same handle
    println(t)
}
```

A by-value argument copies the descriptor, so the callee's length and capacity
diverge from the caller's: a `push` inside the callee is invisible to the caller's
`len`, and a growing `push` allocates a buffer only the callee names. Sharing a
heap-backed value deliberately is spelled with a reference — `&Vec[T]`,
`&mut Vec[T]`.

### References

`&place` and `&mut place` produce an address, and any number of references of
either kind may name one place at once. Overlapping references are not an error,
`&mut` is not exclusive, and a write through one is seen through all of them:

```kova
struct P { x: i32 }

fn bump(p: &mut P) { p.x = p.x + 1 }

fn main() {
    let mut p = P { x: 1 }
    let a = &p
    let b = &mut p
    b.x = 10
    bump(&mut p)
    println(f"{a.x} {b.x} {p.x}")   // 11 11 11
}
```

A reference must not outlive the storage it names. For a heap buffer the
collector keeps the bytes alive while any handle or reference to them is
reachable; for an inline local the *frame* is the lifetime, and the compiler does
not check it — see chapter 07 §4.3.

Three programs that the removed pass rejected are fixtures now, because a model
is proved by the programs it accepts: `test_ref_assignment_keeps_source` (use
after a copy), `test_ref_two_mut_ok` (two `&mut` to one value, both written
through) and `test_closure_return_byref_capture` (a reference to a local that
outlives its frame because the capture moved the local to the heap).

### Closures capture by reference unless you say `move`

A closure stores its captures in an environment struct allocated with
`kova_gc_alloc`. By default the field holds a **reference to the variable**, so a
write through the closure is a write to the enclosing variable (a counter
closure works). With `move |..|` the field holds a **copy of the value** instead.

A by-reference capture therefore has to survive the frame that declares it, and
it does: when the first closure that captures a local by reference is created,
the local is moved from the stack onto the managed heap, and the environment
stores the cell's address. The collector keeps the cell alive for as long as the
closure is reachable, so a returned closure reads live storage:

```kova
fn make() -> dyn Fn() -> i32 {
    let x = 5
    return || x            // accepted, and prints 5
}
```

That is `pkg/codegen/llvm/emitter_capture_box.go`; the specs used to reject this
program instead (`E-BORROW-013`), and the code is now retired. See "Capturing
closures" below for the halves that are pinned by fixtures.

### Garbage collection

Heap storage comes from `kova_gc_alloc`, and every managed object carries a
count of the owned references to it. The compiler emits `kova_retain` where a
handle is copied into a new owner and `kova_release` where an owner dies — a
local at the end of its scope, a container when its buffer dies, an aggregate
field with the aggregate — so an acyclic object is freed the moment the last
owner lets go, and garbage does not accumulate.

Two objects that name each other keep each other's count at 1, and no release
ever reaches zero. That is the one case a count cannot handle, and what
`gc_collect()` is for: it subtracts, from each count, the references that come
from inside the heap, and everything still unreferenced from outside is inside
an unreachable cycle and is freed. It returns the bytes it reclaimed, which is
0 for a program with no cycles. A collection also runs on its own when the
allocated bytes exceed a threshold (1 MiB at first, doubled when a collection
does not bring the heap under it).

There are no destructors and no finalizers, so a resource that must be released
deterministically uses `with`, which lowers to `try { .. } finally { close() }`.

### Known limits

- A reference to an inline local is not checked against its frame; only closure
  captures are moved onto the heap for you (chapter 07 §4.4, §5.1).
- Heap-backed values are not isolated between references, and a by-value
  argument shares the buffer but not the descriptor.
- `[value; count]` rejects an element that owns heap storage when `count > 1`.
- Array and slice indexing are unchecked at run time; string indexing is checked.
- Reclaiming a cycle takes a collection: a two-object cycle keeps its bytes until
  `gc_collect()` runs, either explicitly or because allocation crossed the
  threshold. Reclamation itself is exact — a value is freed when its last owner
  is gone, never because a stack word or a register still holds its address
  (chapter 07 §7).

## Integer Literals

An unsuffixed integer literal is typed from its value: `i32` normally, and
`i64` when the value does not fit in `i32`, and `u64` when it does not fit in
`i64` either. The magnitude is carried without narrowing to `int64`, so the whole
of `u64`'s domain is writable, `18446744073709551615u64` included. That rule is what makes a large
literal keep its value end to end — the backend emits the literal's digits
directly as an LLVM integer constant, so a literal typed `i32` while holding a
64-bit magnitude was wrapped modulo 2³² by the assembler:

```kova
fn main() {
    let big: i64 = 9000000000        // 0x2_1871_1A00
    println(big)                     // prints 9000000000 (was 410065408)
}
```

The same applies to the prefixed spellings and to literals under a unary sign:

| Literal | Type | Printed value |
| --- | --- | --- |
| `42` | `i32` | `42` |
| `2147483647` | `i32` | `2147483647` |
| `2147483648` | `i64` | `2147483648` |
| `9000000000` | `i64` | `9000000000` |
| `0x100000000` | `i64` | `4294967296` |
| `0x7FFFFFFFFFFFFFFF` | `i64` | `9223372036854775807` |
| `-9000000000` | `i64` | `-9000000000` |
| `1_000_000` | `i32` | `1000000` |
| `42u64` | `u64` | `42` |
| `42i8` | `i8` | `42` |
| `0xFFu8` | `u8` | `255` |
| `9223372036854775808` | `u64` | `9223372036854775808` |
| `18446744073709551615u64` | `u64` | `18446744073709551615` |
| `0xFFFFFFFFFFFFFFFF` | `u64` | `18446744073709551615` |
| `-9223372036854775808` | `i64` | `-9223372036854775808` |

### Named constants (`const`)

A `const` item gives a compile-time value a name:

```kova
const SIDES: i32 = 4          // the annotation is optional, like `let`'s
const INFERRED = 4            // i32, inferred from the initializer
const AREA: i32 = SIDES * SIDES
const NAME: str = "square"
const BIG: bool = AREA > 0
const UMAX: u64 = u64::MAX

fn main() {
    println(AREA)             // 16
    let r: [i32; SIDES] = [7; SIDES]
    println(r[3])             // 7
}
```

The value is folded at compile time: a use of the name *is* the literal the
constant stands for, so the constant needs no storage at run time and works in
every position a literal works in — a `let` initialiser, a call argument, an
operand, a `match` arm, the count of the repeat form `[val; N]`, and the length
of an array type `[T; N]`.

An initializer must be a *constant expression*: a literal (integer, float,
`bool`, `char` or string), a signed literal, another constant, an associated
integer constant such as `u64::MAX`, or arithmetic (`+ - * / %`) and comparison
(`== != < <= > >=`) over those. A constant may refer to another constant,
including one declared *later* in the file. Anything else is rejected at the
declaration, with the initializer's source span — the one place that can explain
the problem:

```
error: constant N must be initialised with a constant expression: a literal, another constant, or arithmetic or comparison on those
```

The type annotation behaves exactly like `let`'s: when it is present the value is
checked against it (`const N: u8 = 300` is `integer literal 300 does not fit in
u8`, `const B: bool = 3` is `cannot assign i32 to bool`), and when it is absent
the type is the initializer's own. A constant defined in terms of itself —
directly, or through a cycle of several constants — is reported as `constant A is
defined in terms of itself` rather than recursing. A `const` written inside a
block is rejected at the declaration, because an item has no item list there and
the name could never be resolved:

```
error: `const` declarations are only allowed at item level; use `let` for a local binding
```

A bare constant name is resolved **module-scoped first**: inside the module that
declares it, a constant is reachable by its short name whether or not it is
`pub`, so `const PRIV: i32 = 3` followed by
`pub fn use_priv() -> i32 { return PRIV * 2 }` in `m.kova` folds to `6` — before
this, a non-`pub` constant of a child module was reachable *only* through its
module path (`m::PRIV`), and the short spelling reported `undefined name PRIV`
plus a cascading `cannot apply '*' to ? and i32: the operands have no common
numeric type`. A `pub const` (or any constant of the root module) is reachable
by its short name from every module, and every constant is reachable through its
module path (`shape::SIDES`), so a constant declared in another module folds to
its value in the importing module too. Visibility is enforced exactly like a
function's: a non-`pub` constant of another module is rejected at its use site,
on a qualified path,

```
error: constant m::SECRET is private and cannot be accessed from module
```

The same check covers the compile-time integer path, so a private constant used
as an array length or a repeat count (`let a: [i32; m::SECRET]`, `[7; m::SECRET]`)
is rejected there rather than silently folded. The module-scoped lookup is also
what keeps two modules that each declare a private `N` from shadowing one
another — each folds to its own value — and it does not leak the name: a bare
`PRIV` written in *another* module is simply `undefined name PRIV`, since only a
`pub` constant (and a constant of the root module) has a program-wide short name.
A `pub` constant, a constant used inside the very module that declares it (by its
short name or through its module path, e.g. `PRIV` or `m::PRIV` from inside
`m.kova`), and the root module's own constants keep working exactly as before;
see the constraints column of the `const` row in
[Language Features](#language-features-v1).

A `comptime const` is consumed by the compile-time machinery and is deliberately
*not* a runtime name; it keeps its previous behaviour.

### Associated constants (`MAX` / `MIN`)

The boundary values can also be written by name. The primitive integer types
define the associated constants `MAX` and `MIN`, so `i64::MAX`, `i32::MIN`,
`u64::MAX` and `usize::MAX` are integer literals *of the named type* — the same
type an annotated literal would take — usable anywhere a value of that type is
(a `let` initialiser, a call argument, an operand):

```kova
fn main() {
    println(i64::MAX)        // 9223372036854775807
    println(i32::MIN)        // -2147483648
    println(u64::MAX)        // 18446744073709551615
    println(i64::MAX > 0)    // true
    let x: u64 = u64::MAX
    println(x)               // 18446744073709551615
}
```

The comparison spelling works because the bare `0` takes the *wider* operand's
type (`i64`), even though no annotation declares it; the literal spelling
`9223372036854775807 > 0`, `0 < i64::MAX`, `i64::MIN < 0` and `u64::MAX > 0` are
all well typed for the same reason. Before that rule the `0` kept its `i32`
default and the wide operand was rejected as `integer literal 9223372036854775807
does not fit in i32`. The same promotion makes a wide constant usable beside a
*narrower* typed operand: with `let small: i32 = 5`, `println(small < i64::MAX)`
and `println(small + 9000000000)` both compute in `i64` and print `true` and
`9000000005`, because the literal operand is range-checked against the type the
operands are computed in rather than the sibling's raw type. See
[Integer Literals](#integer-literals) for the full rule (a literal is only ever
*widened* or computed in the promoted type, and a pair with no lossless common
type still reports the range error).

`MIN` of an unsigned type is `0`, the only value its domain has for that bound.
`usize` and `isize` are 64 bits wide, so `usize::MAX`/`isize::MIN` match
`u64::MAX`/`i64::MIN`. The constant carries the named type, so `let x: i32 =
i64::MAX` is the ordinary range error `integer literal 9223372036854775807 does
not fit in i32` rather than a silent truncation. A member other than `MAX` or
`MIN` on one of these types is reported by name:

```
error: type i64 has no associated constant FOO; the primitive integer types define MAX and MIN
```

A literal's position can also *give* it a type. An unsuffixed literal written
where an integer type is already declared takes that type whenever the value fits
it, so `let u: u8 = 42`, `let w: u32 = 1`, `let n: usize = 10`, `let x: i8 = -5`
and `let b: [u8; 2] = [1, 2]` are literals *of the annotated type* rather than
`i32` values compared with it (see "Type suffixes" below for what that fixed).

The check then uses that literal against the type of the position it lands in — a
`let` annotation, a call argument, a struct or enum field, an array element, a
tuple element, a return value, an assignment, or the sibling operand of an
arithmetic expression. That last position works in both directions: a bare literal
takes the sibling's type whether the sibling is the *wider* or the *narrower* of
the two, so `i64::MAX > 0` is a well-typed comparison rather than a range error
against the literal's `i32` default, and `1 + x` and `x + 1` with `x: u16` are both
a `u16` sum rather than one of them being an `i32` (see "Type suffixes" below).
The literal is then range-checked against the type the two operands are *computed
in* — the promoted operand type, not the sibling's raw type — so with
`let small: i32 = 5` the comparison `small < i64::MAX` and the sum
`small + 9000000000` are accepted and compute in `i64`. A value that cannot be
represented there is reported instead of being truncated, which now means a pair
with no lossless common type at all, where the arithmetic falls back to the left
operand's type and the literal really would be truncated:

```kova
fn main() {
    let x: i32 = 9000000000     // 0x218711A00 needs 34 bits
    println(x)
}
```

```
error: integer literal 9000000000 does not fit in i32
```

The check follows composite literals down to the slot a literal really lands
in, so a `struct` field or an array element gets the same precise message:

```kova
struct P { n: i32 }

fn main() {
    let p = P { n: 9000000000 }   // this used to print 410065408
    let a: [i32; 2] = [1, 9000000000]
    println(p.n)
    println(a[1])
}
```

```
error: integer literal 9000000000 does not fit in i32
error: integer literal 9000000000 does not fit in i32
```

The declared type of a *struct-literal field* and of an *enum-variant argument*
gives the literal its type the same way, so `struct Box { v: u8 }` accepts
`Box { v: 7 }` and `enum E { A(u8) }` accepts `E::A(7)` without a suffix. Before,
the field and payload value kept the `i32` default and was then compared with the
declared type, so both were rejected with a "type mismatch in `Box`: field `v`
has type u8, but the value has type i32" (and its `E::A` payload counterpart)
even though the suffixed `Box { v: 7u8 }` / `E::A(7u8)` and the identical literal
in a `let` annotation, a call argument or an array element were all accepted. A
literal the field cannot hold is still reported against that field
(`Box { v: 300 }` is `integer literal 300 does not fit in u8`), and a *value* of
another type is still the genuine mismatch (`Box { v: x }` with `x: i32` keeps
the field diagnostic).

An array literal with no annotation is as wide as its widest element, so
`[1, 9000000000]` is a `[i64; 2]` that prints both values (inferring the element
type from the first element alone made the second element print `410065408`).

An array's **length** is part of its type, and the elements of a nested literal
must agree on it as well as on the element type. `[[1, 2], [3]]` was typed from
its first element as `[[i32; 2]; 2]`, passed `kova check` (rc=0) and then died in
`llc` with `'%arrval.10' defined with type '[1 x i32]' but expected '[2 x i32]'`;
it is now `E-CALL-121`, which names the rule and both elements:

```kova
let a = [[1, 2], [3]]                // E-CALL-121: element 2 has type [i32; 1],
                                     // but element 1 has type [i32; 2]
let b = [[1, 2], [3, 4]]             // [ [i32; 2]; 2 ] - accepted
```

The same rule holds wherever one array is assigned to another, not only in a
literal: with `three: [i32; 3]`, `let two: [i32; 2] = three` is
`cannot assign [i32; 3] to [i32; 2]`, and a `Vec<[i32; 2]>` cannot be
initialised from a `Vec<[i32; 3]>` (the comparison is per element, so the length
difference is seen there too). A length that is still an unbound const generic
(`[T; N]` before inference) stays a wildcard, so
`fn dot[const N: usize](a: [f64; N], b: [f64; N])` is unaffected. A nested literal
whose elements differ in *type* keeps the older, more specific `E-CALL-111`
(`[["a"], [1]]`), because no common element type exists to compare lengths with.
Pinned by `tests/integration/test_array_literal_jagged`,
`test_array_literal_jagged_annotated`, `test_array_literal_jagged_mixed_type`,
`test_array_length_assign`, the positive `test_array_literal_nested`, and
`pkg/sema/checker_arraylit_test.go`
(`TestArrayLitJaggedNestedRejected`, `TestArrayLengthIsPartOfTheTypeOutsideALiteral`,
`TestArrayLitNestedSameLengthAccepted`).

The same lossless join types a *float* pair: an `f32` element widens to `f64`
(`CommonNumericType`, the rule `1.5f32 + 2.5` already follows) and the narrower
element is converted at the store, so `[1.5f32, 2.5]` is a `[f64; 2]` whose two
elements print `1.5` and `2.5`. Reading the element type off the first element
that had one made that pair a refusal - `element 2 has type f64, but the array's
element type is f32` - while the arithmetic spelling of the same two values was
accepted and promoted. An integer beside a float is *not* joined: the two have no
common numeric type, so `[1, 2.5]` (and its float-first spelling `[2.5, 1]`) stays
an error, the same answer `n + x` gets; and an `f32` pair stays `[f32; n]`,
because the join of two `f32` elements is `f32` itself.

```kova
let a = [1.5f32, 2.5]                // [f64; 2]; a[0] is 1.5, a[1] is 2.5
let b = [2.5, 1.5f32]                // [f64; 2]; the element order does not matter
let c = [1.5f32, 2.5f32]             // [f32; 2]; the join is narrow only if both are
```

The elements are also compared *with one another*, and the element type of an
annotated array (`[T; n]`, or a parameter/return slot) is the declared one, so
elements that need an ordinary coercion are lowered at it. `[owned, "d"]` with
`owned: String` allocates the `&str` element too, and both spellings of the same
array agree:

```kova
let a: [String; 2] = ["e", "f"]     // both elements are owned Strings
println(a[1])                        // f
```

Integer elements of different widths or signedness still agree, in either
order: an integer mix is typed as the array's element type and converted when
the value is stored into the element slot, exactly like `u32 + i64` (which is
typed as its left operand). So `[1, 2u8]`, `[1u8, 2]`, `[2u8, 1]`, `[1, 2u32]`
and `[1, 2usize]` stay legal and print the element's value, and `[1, 2i64]`
still widens the array to `[i64; 2]`:

```kova
let a = [1, 2u8]                     // [i32; 2]; a[1] is 2
let b = [2u8, 1]                     // [u8; 2];  b[0] is 2
let c = [1, 2i64]                    // [i64; 2]; c[1] is 2
```

Elements that have no common element type are rejected at the offending
element's own span instead of being lowered into a slot of the wrong LLVM type.
Before this check the array's element type was simply the first element's, so
`[1, "x"]` passed `kova check` (rc=0) and then died in the backend with
`'%sval2.6' defined with type '{ ptr, i64 }' but expected 'i32'`, `[1, 2.5]`
printed the first element twice, `[true, 1]` read a bool out of an i32 slot, and
`[A { x: 1 }, B { y: 2 }]` - two structs of the same size - built and read a
field of the wrong variant:

```kova
fn main() {
    let a = [1, "x"]
    println(a[0])
}
```

```
error: type mismatch in array literal: element 2 has type &str, but the array's element type is i32
```

Reference tests: `tests/integration/test_array_literal_element_types.kova`
(positive: uniform, widened, coerced and annotated element types),
`tests/integration/test_array_literal_mixed_int_elements.kova` (positive:
elements of different integer widths and signedness, in both orders),
`tests/integration/test_array_literal_mixed_float_elements.kova` (positive: an
`f32` element beside an `f64` element, in both orders, plus an `f32` *value*, a
mixed pair inside a longer array, an annotated `[f64; 2]` and the two-`f32` pair
that stays `[f32; 2]`),
`tests/integration/test_array_literal_element_mismatch.kova` and
`tests/integration/test_array_literal_int_float_element_mismatch.kova`
(negative: an integer element beside a float one); the rule is pinned by
`pkg/sema/checker_arraylit_test.go`.

The repeat form `[val; count]` builds an array of `count` copies of `val`. The
parser puts the value and the count into `ArrayLit.RepeatVal`/`RepeatCnt` and
leaves `Elems` empty, and the array lowering used to walk only `Elems` - so it
allocated the array and stored nothing at all, and every element kept the
undefined value an `alloca` starts with. `let r = [7; 3]; println(r[0])` printed
`0` (all three slots were `0`), and the same read inside a larger program
returned whatever the previous frame had left on the stack. Every slot is now
filled with the value (by a loop rather than unrolled stores, so a large count
does not bloat the function body):

```kova
let plain = [7; 3]                   // 7 7 7
let annotated: [i32; 3] = [7; 3]     // the annotation fixes the element type
let bytes: [u8; 2] = [7; 2]          // stores bytes, not i32s
let ps = [P { n: 4 }; 3]             // a scalars-only composite element is copied too
let grid = [[1; 3]; 2]               // nesting works: grid[1][0] is 1
```

The count is part of the array's *type* (`[T; count]`), so it must be an integer
literal constant: the language has no runtime-sized arrays, so a variable, an
arithmetic expression or a call cannot supply it, and the rejection is reported
at the count's own source position. A named constant *is* such a constant, since
a `const` folds to a literal (`let r: [i32; N] = [7; N]` with `const N: i32 = 3`
is a `[i32; 3]` filled with `7`s):

```kova
fn main() {
    let k = 3
    let r = [7; k]
    println(r[0])
}
```

```
error: array repeat count must be an integer literal constant, but got i32
```

That count used to fall back to a length of zero instead, so the program above
typed the array as a `[i32; 0]` and read `r[0]` past its single storage slot,
while the annotated spelling `let r: [i32; 3] = [7; k]` reached llc as
`'%arrval.3' defined with type '[0 x i32]' but expected '[3 x i32]'`. A negative
count is reported separately (`array repeat count must not be negative`), and a
count larger than `1048576` is refused rather than building a gigabyte `alloca`
(`array repeat count 2000000 is too large (maximum 1048576)`). Reference tests:
`tests/integration/test_array_repeat.kova` (positive: unannotated, annotated,
zero-length, suffixed-literal, `&str` and struct elements, nesting, whole-array
assignment and `&[7; 3]`) and
`tests/integration/test_array_repeat_count_invalid.kova` (negative); the count
rules are pinned by `TestArrayRepeatCountMustBeConstant` and the element-type
rules by `TestArrayRepeatLiteralType` in `pkg/sema/checker_arraylit_test.go`.
A named constant supplies both the count and the length, and is pinned by
`tests/integration/test_const_items.kova` and
`tests/integration/test_const_cross_module/` (see
[Named constants](#named-constants-const)).

The repeated value is lowered **once** and its representation stored into every
slot, which is exactly right for a Copy element - a primitive, a reference, or a
composite of those - and wrong for an element that owns heap storage: all
`count` slots would share the single buffer that one evaluation produced. The
emitted IR for `let a: [String; 3] = ["hi"; 3]` had one `@kova_str_concat`
result stored into the array three times. Such a repeat is now rejected at the
repeated value, naming the element type:

```kova
fn main() {
    let a: [String; 3] = ["hi"; 3]
    println(a[0])
}
```

```
error: cannot repeat a non-Copy element 3 times: the element type String owns heap storage, so every slot would share it; write the elements out explicitly (e.g. `[a, b, c]`) or use a count of 1
```

A count of 1 (and of 0) never duplicates ownership, so every element type keeps
those, and `&str` is a borrowed view, while a scalars-only struct, a tuple of
scalars and a payloadless enum carry no heap storage, so they keep the form too
(`[[1; 3]; 2]` nests as well). The language already moves a non-Copy value on
assignment (`let t = s` reports `use of moved value: s`), so duplicating an
owned value is inconsistent with the rest of the language rather than merely
surprising; the alternative of generating `count` genuinely independent copies
was rejected because Kova has no destructor and never frees an owned value, so
those extra buffers could never be released. Reference tests:
`tests/integration/test_array_repeat_owned_element.kova` (negative: a `String`
element, one reached through a local, and a struct whose field owns heap
storage) and `tests/integration/test_array_repeat_copy_elements.kova` (positive:
count 1 and 0, `&str`, a scalars-only struct, a tuple of scalars, a payloadless
enum and a nested repeat); the rule is decided in
`pkg/sema/checker_repeat_copy.go` and pinned by
`TestArrayRepeatRejectsOwningElement` in `pkg/sema/checker_repeat_copy_test.go`.

Struct-literal field values are compared with the declared field type as well,
so `P { n: "hello" }` for `n: i32` is reported as a struct field type mismatch
rather than being handed to the backend as ill-typed LLVM IR.

Call arguments are compared with the parameter type they are lowered at, so a
value that no coercion can make usable there is reported at the call site
instead of being stored into an LLVM slot of a different type:

```kova
fn f(x: i64) { println(x) }

fn main() {
    f("hi")
}
```

```
error: type mismatch in call to `f`: argument 1 has type &str, but the parameter has type i64
```

The same check used to be missing for a *scalar* argument whose type simply is
not the parameter's: `f(3)` for a `f64` parameter type-checked and printed `0`
(the `i32` `3` read as a double), and an integer of any width was accepted for a
`bool` or a `String` parameter. A *composite* argument in a scalar parameter was
accepted too, and was read as the aggregate's first word: a `struct P { a: i32,
b: i32 }` passed to `fn f(x: i64)` printed `7` (field `b` dropped), an
`[1, 2, 3]` printed `1`, a `(1, 2)` printed `1`, `&y` printed the address as an
integer and an `E::A(3)` printed `0` — all at check time. A scalar parameter's
LLVM representation is fully determined by its type, so there is no conversion
the emitter could apply, and every one of those is now reported:

```kova
struct P { a: i32, b: i32 }

fn f(x: i64) { println(x) }

fn main() {
    let p = P { a: 7, b: 9 }
    f(p)
}
```

```
error: type mismatch in call to `f`: argument 1 has type P, but the parameter has type i64
```

The comparison is limited to arguments no coercion could place at the parameter:
integer widths and signedness keep their ordinary meaning between two scalar
arguments (the backend converts at the store, exactly as at the return
boundary), the `&str`↔`String`, closure→`fn`, `Result`/`Option`, `dyn Trait` and
`&[T; N]`/`&Vec[T]`→`&[T]` coercions are applied first, and a generic `T` slot is
skipped (the monomorphized body re-checks the call with concrete types). A
`Self` parameter checked outside its own `impl` has no type to compare against.

A composite *argument* is compared with a composite *parameter* too, slot by
slot: the emitter passes an aggregate argument through unchanged, so a value of
another aggregate type was stored as-is and the callee read whatever field sat at
the same offset — `struct A { x: i32 }` + `struct B { y: i32 }` accepted
`take(B { y: 10 })` at `fn take(a: A) -> i32 { return a.x }` and printed `10`,
`(1, 2)` was accepted at a `(i64, i64)` parameter, `[1, 2]` was accepted at a
`[i32; 3]` parameter (and read the third slot from the stack), `&b` (a `&B`) was
accepted at a `&A` parameter and `[1, 2, 3]` was accepted at a `Vec<i32>`
parameter:

```kova
struct A { x: i32 }
struct B { y: i32 }

fn take(a: A) -> i32 { return a.x }

fn main() {
    println(take(B { y: 10 }))
}
```

```
error: type mismatch in call to `take`: argument 1 has type B, but the parameter has type A
```

Every supported conversion is consulted first, so a matching struct, tuple,
array, `Vec`, slice, `&Struct`, enum or `Option`/`Result` argument keeps working,
`&str` still converts to `String`, a concrete type to `dyn Trait`,
`&[T; N]`/`&Vec[T]` to `&[T]`, an unsuffixed literal still takes the declared
element type, and the `Result`/`Option` placeholder rebuild is unchanged:
`wide(Ok(0))` is typed `Result<i32, ()>` by the checker because the constructor
leaves its unresolved slot as unit, yet the parameter's `Result<i64, String>` is
what gets created, and that program has always compiled and run correctly. A
tuple or array *literal* in argument position is still retyped from the
parameter when the shape matches, so `take((1, 2))` at a `(i64, i64)` parameter
and `take([1, 2, 3])` at a `[i32; 3]` parameter are accepted; only a value whose
type is already fixed can mismatch. Two integer-like element slots have to have
the same representation (an `i32` element is not an `i64` element, while `char`
and `i32` are both `i32`), and an array's length is part of the comparison.

Reference tests: `tests/integration/test_call_arg_types.kova` (positive:
literals, integer widths, a `f64` literal, closure→`fn` coercion and an
unresolved `Result` constructor in argument position),
`tests/integration/test_call_arg_composite_ok.kova` (positive: a matching
argument for every composite parameter kind, including the conversions above) and
`tests/integration/test_call_arg_type_mismatch.kova`,
`test_call_arg_composite_mismatch.kova`,
`test_call_arg_composite_struct_mismatch.kova`,
`test_call_arg_composite_tuple_mismatch.kova` and
`test_call_arg_composite_array_mismatch.kova` (negative); the rule is pinned by
`pkg/sema/checker_callargs_test.go`.

A call through a *value* of a callable type is compared the same way. Such a
call — a closure or function-pointer local, a fn-typed parameter, or a
`dyn Fn` object — reaches neither the argument binder nor the direct-call
checker, so it used to accept any argument and reinterpret its bits:

```kova
fn main() {
    let f = |x: i64| println(x)
    f("hi")
}
```

```
error: type mismatch in call to `f`: argument 1 has type &str, but the parameter has type i64
```

The argument is now compared with the callable type's own parameter list, and the
ordinary coercions are applied first, so the accepted forms — a non-capturing
closure local, an annotated `fn(..) -> ..` local, a fn-typed parameter (a
higher-order call), a closure argument with contextual parameter inference, and
an integer of a different width in argument position — keep working. Reference
tests: `tests/integration/test_indirect_call_types.kova` (positive) and
`tests/integration/test_indirect_call_arg_mismatch.kova` (negative); the rule is
pinned by the `TestIndirectCall*` tests in `pkg/sema/checker_callargs_test.go`.

A tuple literal gets the same treatment: its elements are lowered at the
declared element type (a `&str` element of a `String` slot is allocated as an
owned `String`, exactly like a struct field), and an element whose type really
disagrees is reported against the tuple's own span:

```kova
fn main() {
    let x: i64 = 5
    let t: (i32, i32) = (x, 1)
    println(t.0)
}
```

```
error: cannot assign (i64, i32) to (i32, i32)
```

Before, the two tuples were compared by their nil named back-reference, so any
pair of tuples was accepted and the disagreement only surfaced as an llc
failure on the ill-typed store (`'%tupval.8' defined with type '{ i64, i32 }'
but expected '{ i32, i32 }'`).

A tuple's fields are reached with a numeric field name, and a field that is
itself a tuple is indexed in the same step — `c.0.0`, `t.1.1`, and longer chains
such as `d.0.0.0`. This used to be unparseable:

```kova
fn main() {
    let c = ((1, 2), 3)
    println(c.0.0)      // error: expected field or method name, found FLOAT
}
```

The lexer has no context for the second `.`: once it is scanning a number it
reads the digits `0.0` as a single float literal, so the parser was handed
`c` `.` `FLOAT("0.0")` and accepted only a *single* numeric field. It now splits
such a FLOAT into two consecutive tuple indexes whenever both sides of its dot
are plain decimal digit runs, which is exactly what a nested access looks like,
and each index keeps its own source span — so `c.0.5`, where the inner tuple has
no field 5, is reported against just the `5`:

```
error: tuple index out of range
```

A *genuine* float in field position is not reinterpreted: `x.0.5f32` and
`x.0.0e3` still report `expected field or method name, found FLOAT`, because a
fraction, exponent or type suffix means the token is a number, not a pair of
indexes. Nested access works in every expression position — on a local, a call
result (`pair().1.0`), an array element (`arr[0].0.1`), a condition, a loop
condition or body, a `match` scrutinee and inside arithmetic — since it is an
ordinary expression, not a special statement form.

A tuple field is also reachable through a reference. `r.0` on a `&(i32, i32)`
means the field of the value the reference points at — the same thing the
explicit `(*r).0` names. The checker dereferences a `&T`/`&mut T` receiver
first, inserting one `DerefExpr` per reference level (exactly the node the
explicit spelling would write), so a tuple behind a reference is read the way a
struct behind one always was (`r.b` on a `&P`):

```kova
fn first(r: &(i32, i32)) -> i32 { return r.0 }
fn innerLeft(r: &((i32, i32), i32)) -> i32 { return r.0.1 }
fn rightInner(r: &(i32, (i32, i32))) -> i32 { return r.1.0 }
```

Before, only a `TypeTuple` receiver was accepted, so every one of those was
rejected — and because the arity check ran on the *reference* type, the message
blamed the index, which was in range (a `&((i32, i32), i32)` is simply not a
tuple). A receiver that really is not a tuple now names the receiver type:

```
error: type i32 is not a tuple, so it has no field 0
```

while an index the tuple genuinely does not have keeps `tuple index out of
range`, because there the receiver *is* a tuple and the index is the thing to
fix.

Indexing follows the same rule for the receiver it reads *through*: `r[i]` on a
`&[i32; 3]` is the element of the value the reference points at - the same thing
the explicit `(*r)[i]` names - and `r[i] = x` on a `&mut [i32; 3]` writes it.
The checker inserts the same `DerefExpr`, one per reference level, so what the
emitter sees is the plain array, slice or string it already knows how to index,
on the value path and on the address path behind an assignment:

```kova
fn first(r: &[i32; 3]) -> i32 { return r[0] }
fn at(r: &[i32; 3], i: i32) -> i32 { return r[i] }
fn write(r: &mut [i32; 3], i: i32) { r[i] = 99 }

fn main() {
    let a = [1, 2, 3]
    let r = &a
    println(r[0])                  // 1
    println(r[len(a) - 1])         // 3

    let mut m = [7, 8, 9]
    let mr = &mut m
    mr[1] = 99
    println(mr[1])                 // 99

    let text = "hello"
    let tr = &text
    println(tr[1])                 // e
}
```

Before, the index case accepted only a bare array, slice or string receiver, so
every one of those was rejected with

```
error: cannot index type &[i32; 3]
```

even though the field behind the same reference was always readable (`r.b` on a
`&P`, `r.0` on a `&(i32, i32)`). A receiver that is a reference to something
that cannot be indexed at all is still rejected, and the message names the type
the dereference reached (`cannot index type i32` for `x[0]` on a `&i32`), the
same way the field diagnostic names the pointed-to type. A `&[T]` receiver is
not affected: `&[T]` denotes the borrowed view itself rather than a reference to
a slice value (see `resolveType`), so it already took the slice path and no
dereference is inserted for it. Reference tests:
`tests/integration/test_index_ref.kova` (positive: a `&` and a `&mut` receiver,
a parameter, a reference local, a reference to a reference, a nested array
behind a reference, a reference stored in a struct field and one read through
`self`, string indexing through a reference, every index width, and the explicit
`(*r)[i]` spelling) and `tests/integration/test_index_ref_non_indexable.kova`
(negative); the inserted node is pinned by
`TestIndexThroughReferenceDerefsReceiver`, `TestSliceReceiverIsAlreadyASlice`
and `TestIndexReferenceToNonIndexableRejected` in
`pkg/sema/checker_index_test.go`, the emitted IR by
`pkg/e2e/e2e_index_ref_test.go` (the index GEPs through the pointer loaded from
the reference - on the value path and through the store behind `r[i] = x` - and
`r[0]` and `(*r)[0]` emit the same instructions), and the rule lives in
`sema.checkIndex`, through the `derefReceiver` helper it shares with field
access.

An array **field** reached through a reference (`b.items[i]` on a `&Buf`) reads
and writes the pointed-to struct's array. The emitter's field-*address* path
(`lowerAddr`'s `FieldExpr` case) used to start from `lowerAddr(recv)`, which for
a reference-typed receiver is the address of the reference *variable* - a `T**`
- and then GEP'd the field as if that slot were the struct, so

```kova
struct Buf { items: [i32; 3] }
fn read(b: &Buf) -> i32 { return b.items[1] }
let x = Buf { items: [10, 20, 30] }
println(read(&x))                  // printed 32765, not 20
```

emitted `getelementptr inbounds {[3 x i32]}, {[3 x i32]}* %p.1` over the `alloca`
of the reference. A reference receiver now loads the pointer it holds and GEPs
the field through the loaded register, which is what the value path (a bare
`b.items`, or a non-array field such as `b.tag`) already did; the same base is
used by the `&b.items` -> `&[i32]` slice coercion, whose data word is a bitcast
of that field address and whose length word is the array's static length. See
`tests/integration/test_array_field_through_ref.kova` (positive) and
`pkg/e2e/e2e_array_field_ref_test.go` (the emitted field GEP must be based on a
`load T*, T** %slot`, never an `alloca`).

A tuple *pattern* follows the same numeric field order and may likewise name only
the elements it needs: `(first, ..)`, `(.., last)`, `(a, .., c)` and `(..)` are
all accepted (at most one `..` per pattern), the rest standing for the elements
the pattern does not name, and the same spelling works in an enum tuple-variant
payload pattern (`Shape::Rect(w, ..)`) and a struct pattern (`P { a, .. }`). See
[Tuple and struct rest patterns](#tuple-and-struct-rest-patterns).

| Program | Diagnostic |
| --- | --- |
| `let x: i32 = 9000000000` | `integer literal 9000000000 does not fit in i32` |
| `let b: u8 = 300u8` | `integer literal 300 does not fit in u8` |
| `take(9000000000)` where `take(n: i32)` | `integer literal 9000000000 does not fit in i32` |
| `let a: i32 = 5; a + 18446744073709551615` | `integer literal 18446744073709551615 does not fit in i32` |
| `struct P { n: i32 }` + `P { n: 9000000000 }` | `integer literal 9000000000 does not fit in i32` |
| `let a: [u8; 2] = [1, 300]` | `integer literal 300 does not fit in u8` |
| `let x: i64 = 99999999999999999999` | `integer literal 99999999999999999999 is out of range for u64` |
| `let x: i64 = 9223372036854775808` | `integer literal 9223372036854775808 does not fit in i64` |
| `fn f() -> i32 { 9000000000 }` (trailing body literal) | `integer literal 9000000000 does not fit in i32` |
| `fn f() -> u8 { return 300 }` | `integer literal 300 does not fit in u8` |
| `match n { 0 => 9000000000, _ => 1 }` as a `-> i32` body | `integer literal 9000000000 does not fit in i32` |
| `\|\| -> i32 { 9000000000 }` | `integer literal 9000000000 does not fit in i32` |

A literal larger than `u64` has no representation in any Kova integer type and is rejected at
parse time with `integer literal 18446744073709551616 is out of range for u64`, a diagnostic that
names the widest type (it used to blame `i64` for every magnitude above `i64::MAX`). Everything below that boundary is usable: the magnitude is parsed as an
unsigned 64-bit value and range-checked against the type the literal's position
declares, so a literal above `i64::MAX`
is accepted — typed `u64` (or `usize` on a 64-bit target) from its position or
its suffix — instead of being rejected outright, and `-9223372036854775808`
(i64::MIN, whose magnitude does not fit i64 either) is accepted where an `i64` is
declared. Printing follows the value's type: an unsigned value is printed through
the unsigned helper, so `println(18446744073709551615u64)` prints
`18446744073709551615` rather than `-1` (the signed helper formats with `%lld`).

### Declared return boundaries

A literal is also checked where a *declared* return type fixes its width: the
value of a `return`, a function body's trailing expression, a `match` arm whose
result is the body's value, and the body of a closure annotated `-> T`. All four
positions used to be unguarded - a trailing expression was never coerced, a
`match` result was unified to the widest arm and then stored, and a closure's
annotation was recorded but never consulted:

```kova
fn trailing() -> i32 { 9000000000 }                            // printed 0
fn ret() -> u8 { return 300 }                                  // printed 44
fn arm(n: i32) -> i32 { match n { 0 => 9000000000, _ => 1 } }  // printed 410065408
fn main() { let g = || -> i32 { 9000000000 } }                 // printed 410065408
```

Each is now the same `integer literal 9000000000 does not fit in i32`
diagnostic the identical literal already got in a `let` annotation.

An annotated closure also has to *satisfy* its annotation, exactly like a
function body, and the coercions the annotation promises are inserted:
`|| -> String { "x" }` allocates the owned `String` (it used to type-check and
then die in `llc` on the `'{ ptr, i64 }'` vs `'{ ptr, i64, i64 }'` store), while
`|| -> i32 { "hi" }` is `cannot return &str from a closure declared to return i32`
and `|| -> String { 42 }` is
`cannot return i32 from a closure declared to return String`. The *numeric*
conversions the annotation promises are inserted at the closure's own `ret` too,
not only at a named function's: a closure body is lowered like any other
trailing expression and then converted to the declared type, so `|| -> f64 { b }`
emits the `fpext` its captured `f32` needs instead of handing `llc` a `float`
register where the `ret double` asks for a `double`
(`'%crv.8' defined with type 'float' but expected 'double'`), and the same
applies to an integer capture of a different width.

A *value* whose integer type differs from the declared one in width or
signedness is **not** diagnosed: it is converted by the backend - `trunc`, `zext`,
`sext`, or a same-width `bitcast`. When the declared type is narrower and the
value does not fit it, that conversion drops the high bits silently, and the
program keeps compiling:

```kova
fn f(b: i64) -> i32 { return b }

fn main() {
    println(f(9000000000))    // 410065408 - the low 32 bits of 0x218711A00
}
```

This is the decided rule, and it is deliberately more permissive than the `let`
and assignment rule next door:

* **an integer of any width or signedness is accepted** and converted by the
  backend: `trunc` when the value is narrowed, `sext`/`zext` when it is widened,
  and nothing at all when the LLVM register widths already match (a same-width
  signedness change such as `i32 -> u32` reinterprets the bits, so `return -1`
  from a `-> u32` function prints `4294967295`). `len` and indexing hand out
  `usize` everywhere, so `fn size(s: String) -> i32 { return len(s) }` - a
  `usize -> i32` narrowing - has to stay legal; requiring an explicit conversion
  at every return would be hostile, and this is the one place where a value may
  lose bits without a diagnostic;
* **the `char`/`i32` pair is the backend identity** - `char` is one `i32`
  register (see "Primitives"), exactly as it is for an assignment - so a `-> i32`
  function may return the codepoint its `for ch in s.chars()` loop read
  (`fn code_point(s: String) -> i32 { for ch in s.chars() { return ch } ... }`
  prints `65` for `"A"` and `233` for `"é"`), and a `-> char` function may return
  an `i32` codepoint. `char` against a *different* integer width is a real
  mismatch: a `-> u8` function cannot return a `char`;
* **a float is accepted only when the conversion preserves the value**: `f32`
  widens to `f64` with `fpext` - exactly the pair `CommonNumericType` already
  treats as lossless when it promotes `1.5f32 + 2.5` and joins `[1.5f32, 2.5]`
  to `[f64]` - so `fn f(b: f32) -> f64 { return b }` is accepted and prints the
  value unchanged. The opposite direction, `f64 -> f32`, *rounds* the value to a
  different real number, is granted nowhere else in the language
  (`let x: f32 = 1.5` is already `cannot assign f64 to f32`) and is not forced
  by any std API, so it keeps the diagnostic and has to be written `x as f32`.
  A float against a non-float (and `f32` against `f32`) is not this conversion;
* **everything else keeps the long-standing diagnostic**: a `bool`, a string or
  a struct shares no representation with the declared type, so
  `fn f(b: bool) -> i32 { return b }` is still
  `cannot return bool from a function declared to return i32`;
* **a literal is not a value**: the literal-fit check runs first, so
  `fn f() -> i32 { 9000000000 }` remains
  `integer literal 9000000000 does not fit in i32` even though
  `fn f(b: i64) -> i32 { return b }` is accepted. A literal's width is a property
  of the source text; a value's width is a property of its producer, and only the
  producer can be asked to write a conversion.

Write the conversion when the width matters: `return x as i32` truncates
explicitly and `return x as i64` widens, so a narrowing return is a choice the
source states instead of one the backend makes quietly, and a reader cannot miss
it.

Reference tests: `tests/integration/test_return_value_conversion_rule.kova`
prints every accepted pair (the `i64 -> i32` truncation `410065408`, the
same-width `i32 -> u32` `4294967295`, the `u64 -> u8` narrowing `44`, the
`usize -> i32` `len` idiom, both widenings, the body-trailing spelling, the
`as i32` escape hatch and both directions of the `char`/`i32` identity), while
`tests/integration/test_return_value_rule_non_integer.kova` (negative) pins the
other side (`bool -> i32` and `char -> u8` are rejected). The float half of the
rule has its own pair: `tests/integration/test_return_float_widening.kova` prints
the `f32 -> f64` widening at all four boundaries - including a closure widening
the `f32` it captured, the shape that used to die in `llc` - while
`tests/integration/test_return_float_narrowing.kova` (negative) pins the other
side (`f64 -> f32` is rejected). The full matrix - pair
by pair, with the instruction each one emits - is pinned at the unit level by
`pkg/sema/checker_return_rule_test.go` (`TestBoundaryValueConversionMatrix`,
`TestDeclaredBoundaryValueConversionsAccepted`,
`TestDeclaredBoundaryNonIntegerStillRejected`), next to the pre-existing
`TestReturnIntegerWidthCoercion` / `tests/integration/test_return_int_coercion.kova`
(`usize -> i32`, `usize -> i64`, `u8 -> u32`, an `i32` literal into `i64`) and the
end-to-end `tests/integration/test_declared_boundary_value_conversion.kova`
(`410065408` for the `i64 -> i32` program above, next to the `-> i64` and
unannotated-closure spellings that keep their value).

### Assignment targets

An assignment target is a declared type in exactly the same sense as a `let`
annotation, so the right-hand side of `=` is treated like a `let` initialiser:
it is checked *at* the target type (a `match` there unifies its arms at it), the
conversions the target promises are inserted, and a value that has no conversion
is reported instead of being handed to the backend:

```kova
trait Shape { fn area(self) -> i32; }
struct Circle { r: i32 }
struct Square { s: i32 }
impl Shape for Circle { fn area(self) -> i32 { return self.r * self.r * 3; } }
impl Shape for Square { fn area(self) -> i32 { return self.s * self.s; } }

fn main() {
    let mut v: dyn Shape = Circle { r: 1 }
    v = Square { s: 3 }        // boxes the Square into a fat pointer (was: llc error)
    println(v.area())          // 9
}
```

Before, `*ast.AssignStmt` only ran the integer-literal-fit check: it never called
`tryCoerce` and never compared the value with the target type, so the line above
stored a bare `{ i32 }` into the `{ ptr, ptr }` slot of the fat pointer -
`./kova check` was clean and the program died in `llc` with
`'%sval.15' defined with type '{ i32 }' but expected '{ ptr, ptr }'` - while a
`v = 5` on the same local type-checked and stored an `i32` there. Both now get a
source-spanned diagnostic naming the target type (`dyn Shape`; a trait object
used to render as `<unknown>`):

```
error: cannot assign i32 to dyn Shape
```

The assignment follows the same integer rules as `let`, which makes the two
spellings agree instead of leaving the assignment more permissive than the
initialiser. A *value* of a different integer width or signedness is reported
(`let x: i32 = 0; x = big()` with `big() -> i64` is `cannot assign i64 to i32`,
where the assignment used to truncate silently to `410065408`), so the
std-shaped byte counter declares the type the promoted expression has:

```kova
let mut total: i64 = 0
total = total + byte_len(line)   // byte_len returns i64
```

An integer *literal* the target cannot represent keeps the precise message it
already got in a `let`: `x = 9000000000` against an `i32` is
`integer literal 9000000000 does not fit in i32`, and the same literal written
in the initialiser (`let x: i32 = 9000000000`) reports it the same way. The
assignment used to print `410065408` for it, exactly like the value case above.

The one exception is the `char`/`i32` pair: a `char` *is* an `i32` in the backend
(see "Primitives"; `ch` from `s.chars()` is documented as `(i32)`), the two
already mix in arithmetic (`ch + off`), and the codepoint accumulator is written
that way, so the identity is accepted in both directions rather than rejected as
a conversion:

```kova
let last = 0                     // inferred i32
for ch in "café".chars() { last = ch }
println(last)                    // 233
```

This is the opposite of the leniency a declared *return* boundary keeps (the
previous section): `fn f(b: i64) -> i32 { return b }` is still accepted because
`len` hands out `usize` everywhere, while an assignment or a `let` reports the
disagreement. Write `x = big() as i32` when the truncation is what you mean.

Reference tests: `tests/integration/test_assign_dyn_trait.kova` (positive: bare
reassignment, inside `if`/`else`, in a loop, same concrete type again, second
method), `tests/integration/test_assign_dyn_trait_mismatch.kova` (negative),
`tests/integration/test_assign_narrowing_int.kova` (negative: a narrowing *value*
and the inferred-`i32` byte counter), `tests/integration/test_int_literal_assign_out_of_range.kova`
(negative: a literal the target cannot represent), and
`tests/integration/test_assign_int_value_ok.kova` (positive: the counter declared
`i64`, widening assignments, a same-width literal), pinned at the unit level by
`pkg/sema/checker_assign_test.go`.

### `if`/`else` as a value

An `if`/`else` whose value is *consumed* is an expression: its branches are
unified at the declared type, and each branch is coerced to it before the phi.
That is the same expected-type-aware unification a `match` gets, and it is what
makes the two reported reproductions work:

```kova
trait Shape { fn area(self) -> i32; }
struct Circle { r: i32 }
struct Square { s: i32 }
impl Shape for Circle { fn area(self) -> i32 { return self.r * self.r * 3; } }
impl Shape for Square { fn area(self) -> i32 { return self.s * self.s; } }

fn pick(n: i32) -> dyn Shape {
    // Branches of two different concrete types: they have no common type of
    // their own, so they unify at the declared `dyn Shape` and both are boxed.
    let v: dyn Shape = if n == 0 { Circle { r: 2 } } else { Square { s: 3 } }
    return v
}
```

The parser used to lower a value-position `if` to a *statement* inside a
synthetic block, so the if had no value at all and the checker said so - with a
type it could not even name, at the wrong line:

```
error: cannot assign () to <unknown>      (at the `let`)
```

Now `*ast.IfExpr` is built in expression position, the declared type is threaded
into both branches, and every branch that yields a value is delivered at it.
All of these spellings work, and each branch reaches its own implementor's
method:

| spelling | example |
| --- | --- |
| `let` annotation | `let v: dyn Shape = if n == 0 { Circle { r: 2 } } else { Square { s: 3 } }` |
| same concrete type in both branches | `let v: dyn Shape = if n == 0 { Circle { r: 2 } } else { Circle { r: 3 } }` |
| `return` | `return if n == 0 { Circle { r: 4 } } else { Square { s: 5 } }` |
| call argument | `area_of(if n == 0 { Circle { r: 2 } } else { Square { s: 3 } })` |
| function-body tail statement | `fn tail(n: i32) -> dyn Shape { if n == 0 { Circle { r: 6 } } else { Square { s: 7 } } }` |
| `else if` chain | `let v: dyn Shape = if n == 0 { Circle { r: 1 } } else if n == 1 { Square { s: 2 } } else { Circle { r: 3 } }` |
| an ordinary (non-trait) declared type | `let x: i32 = if n == 0 { 1 } else { 2 }` (an unannotated `let x = if .. { .. } else { .. }` infers from the branches; a narrower branch is widened at the store, e.g. `let x: i64 = if c { 1 } else { 2 }`) |

The boundaries are deliberate, and each one is pinned by a fixture:

* a branch that is neither the declared type nor convertible to it is reported
  at *that branch*, naming both sides, instead of being left to the backend:

  ```
  error: if/else branches have mismatched types: &str vs i32
  ```

* an `if` **without** an `else` has no value of its own (the then-branch's value
  is discarded, exactly as in statement position), so `let x: i32 = if c { 1 }`
  is still reported - now as `cannot assign () to i32` at the declaration;

* an `if` used as an ordinary statement is unchanged: `fn f() { if c { 7 } else
  { 8 } }` stays accepted and discards the values, so a `()`-returning body that
  ends in an if keeps compiling as it did;

* every position that can hold a value accepts an `if`/`else` there, so the
  branch-typing machinery is reachable from all of them: a `let` annotation, an
  inferred `let`, `return`, a body's trailing statement, a call argument, a
  `match` arm body, an array or tuple element, a struct field, an arithmetic
  operand, an assignment target, an index expression, a closure body, a block
  expression, a `match` scrutinee, an `if`/`while` condition, an `else if` chain
  and a nested if inside a branch (pinned by
  `tests/integration/test_if_value_positions.kova`).

* a `match` arm body written as a *block* delivers its value the same way a
  brace-less arm does: the trailing `if`/`else` (like a trailing `match`) is
  lowered as a value whenever the match's value is used, so
  `let m = match c { true => { if c { 5 } else { 6 } }, false => 7 }` is
  accepted and prints the branch values - including an `else if` chain and a
  nested if inside the arm block - instead of the misleading
  `match arm yields no value, but the other arms yield i32`
  (`tests/integration/test_match_arm_block_if.kova`). An arm block whose
  trailing `if` has no `else` still yields nothing, so that diagnostic remains
  for the genuinely value-less spelling
  (`tests/integration/test_match_arm_block_if_no_value.kova`).

Reference tests: `tests/integration/test_if_value_dyn_trait.kova` (positive:
every spelling in the table above), `tests/integration/test_if_value_int.kova`
(positive: annotation, widening, inference, `else if`, argument, `&str` and the
statement form), `tests/integration/test_if_value_positions.kova` (positive:
every value position listed above), the negative fixtures
`tests/integration/test_if_value_dyn_trait_mismatch.kova`,
`tests/integration/test_if_value_no_else.kova` and
`tests/integration/test_if_value_literal_fit.kova`, plus
`tests/integration/test_match_arm_block_if.kova` (positive: the block-bodied
match arm) and `tests/integration/test_match_arm_block_if_no_value.kova`
(negative), and at the unit level
`pkg/sema/checker_if_value_test.go` (branch types, boxing of each branch, the
else-if chain, the trailing-statement form, the literal-fit walk through a
branch and both diagnostics) and
`pkg/sema/checker_match_arm_block_if_test.go` (the block-bodied arm, its
`else if` chain and nested if, the mismatched-branch diagnostic, the
no-else negative and the unchanged statement-position match), with the parser
shapes pinned by
`pkg/parser/parser_more_test.go` (`TestParseIfExpr`,
`TestParseIfExprElseIfChain`).

A *literal* at these positions is the opposite case - its value is known at
compile time and cannot have been meant to lose its high bits - so it is checked
against the declared type, as the four rows above record. An `if` used as a value
is one of these positions and carries the same rule: its branches are joined and
the result is converted to the surrounding slot, so a branch's literal is
compared with that slot exactly like a `match` arm's body is. Both spellings
below therefore get the *literal* diagnostic, at the literal's own source
position - and the second one used to be accepted and silently truncated, while
the `match` spelling of the same program already reported the literal:

```kova
let x: i32 = if c { 9000000000 } else { 1 }                    // integer literal ... does not fit in i32
fn f(c: bool) -> i32 { return if c { 9000000000 } else { 1 } }  // the same
```

An `if` **without** an `else` is not such a position - it has no value to deliver
- so no literal rule fires there and `let x: i32 = if c { 9000000000 }` keeps the
"the declaration cannot take a unit" diagnostic
(`tests/integration/test_if_value_no_else.kova`). The two rules are what
`pkg/sema/checker_declared_return_test.go` pins together: the literal failures in
`TestDeclaredBoundaryLiteralFits`, and the preserved value conversions in
`TestDeclaredBoundaryLiteralsThatFit`.

Reference tests: `tests/integration/test_declared_boundary_literals_ok.kova` and
`test_closure_annotation_string_coercion.kova` (positive) with the negative
fixtures `test_trailing_literal_out_of_range.kova`,
`test_return_literal_out_of_range.kova`, `test_match_arm_literal_out_of_range.kova`,
`test_closure_annotation_literal_range.kova` and
`test_closure_annotation_mismatch.kova`; the decided value-level semantics are
pinned by `test_declared_boundary_value_conversion.kova`, and the rule is pinned
by `pkg/sema/checker_declared_return_test.go`.

A *bare block* `{ ... }` follows the same rule, and it used to be dropped
entirely: `checkStmt`'s `case *ast.Block` type-checked the block and then
returned nil, so the block never reached the HIR and the emitter never saw it.
Every statement inside was silently skipped -

```kova
fn reported() {
    println(1)
    {
        println(2)
        println(3)
    }
    println(4)
}
```

printed `1` and `4` - and a trailing `{ 5 }` made the enclosing function return
`0` with no diagnostic at all. The statement is now checked into an `ExprStmt`
wrapping the block's `BlockExpr`, so the body is lowered in order, the block
keeps its own scope, and in trailing position it is promoted to the enclosing
block's value exactly like a trailing expression statement or a trailing
`match` statement:

```kova
fn literal() -> i32 {
    { 5 }
}

fn computed(n: i32) -> i32 {
    { n + 1 }
}

fn structured() -> P {
    { P { v: 7 } }
}
```

A bare block that is *not* in trailing position runs its body and discards its
value, the same way the value of an `if` or a `match` statement is discarded, so
a write inside one lands in the enclosing local:

```kova
let mut m = [7, 8, 9]
{
    m[0] = 99
}
println(m[0])          // 99
```

The body is checked in its own scope, so a `let` inside a bare block does not
escape it (and does not shadow the name outside it). Reference tests:
`tests/integration/test_bare_block.kova` (positive: the reported reproduction, a
trailing literal / computed / struct value, a `return` inside the block, a write
through the block, a discarded value, nested blocks, a block inside a loop body
with `continue`/`break` and inside an `if` body, and shadowing) and
`test_bare_block_scope.kova` (negative: `error: undefined name x`); the HIR shape
is pinned by `TestBareBlockStatementIsKeptInTheHIR`,
`TestTrailingBareBlockDeliversItsValue`,
`TestBareBlockValueIsDiscardedWhenNotTrailing` and
`TestBareBlockKeepsItsOwnScope` in `pkg/sema/checker_bare_block_test.go`, and the
emitted IR by `pkg/e2e/e2e_bare_block_test.go` (all four statements' print calls
are emitted, and a trailing block's `add` reaches the `ret`).

### Type suffixes

A type suffix selects the literal's type, including one that ends in a digit:
`42u64` is a `u64`, `42i8` an `i8`, `200i64` an `i64`, exactly like the
letter-ending `42usize`/`42isize`. The suffix is scanned *forward and
base-aware*, so the letters `a`-`f` of a hex literal stay part of the number:
`0xFF` has no suffix, while `0xFFu8` is a `u8`. The lexer keeps the suffix in the
token for every base, so the prefixed spelling now works end to end too
(`0b1010u16`, `0o17u8`). A suffix that is not an integer type at all is reported
instead of being ignored:

```kova
fn main() {
    let x: i64 = 200i64      // i64: prints 200
    let y: u8  = 0xFFu8      // u8:  prints 255
    let z = 42zz             // not a type
}
```

```
error: unknown integer type suffix "zz" in literal 42zz
```

An *unsuffixed* literal written where the integer type is already declared takes
that type whenever the value can be represented, so `let x: u8 = 42`,
`let w: u32 = 1`, `let n: usize = 10`, `let x: i8 = -5` and
`let b: [u8; 2] = [1, 2]` all work without a suffix. Only a value the declared
type cannot represent is still reported (`let x: u8 = 256` is
`integer literal 256 does not fit in u8`), and a *value* of another type is the
ordinary assignability error (`let v: u8 = some_u32` is
`cannot assign u32 to u8`).

The same literal used to keep the `i32` default, and the position's type was then
compared with that default: `let x: u8 = 42` was rejected with
`cannot assign i32 to u8` (and `let n: usize = 10`, `let w: u32 = 1`,
`let x: i8 = 5` likewise, since the assignability rule only widens within one
signedness — `i32` -> `i64`), even though the literal fits the annotation
exactly and the identical literal in a call-argument slot of that type was
accepted. A type suffix still overrides the annotation
(`let x: u8 = 42u32` is `cannot assign u32 to u8`).

The same retyping rule reaches a *constant integer expression*, not only a bare
literal: `let u: u8 = 1 + 2`, `let u: u32 = 1 * 2`, `let u: usize = 1 + 2`,
`let u8: u8 = 1 + 2 * 3`, `let b: [u8; 2] = [1 + 1, 2]` and a function whose
declared return type is the annotation all take the declared type, and every
operand is lowered at it (`let big: u32 = 4000000000 + 200000000` is only
representable because both operands are `u32`). Only an expression whose every
leaf is an unsuffixed literal the annotation can represent — or a negated literal
the width can carry, see below — is retyped, and the folded value is checked
against it, so a constant the annotation cannot hold is reported rather than
wrapped:

```kova
let u: u8 = 200 + 100
```

```text
error: integer expression evaluates to 300, which does not fit in u8
```

A leaf the annotation cannot represent (`let u: u8 = 300 - 100`) is not retyped
at all and keeps the ordinary assignability diagnostic, and an expression whose
operands have other types keeps its own typing — so mixed-width promotion
(`a: i32 + b: i64` is `i64`) is untouched.

A *negated* leaf is the one leaf an unsigned annotation cannot represent as a
value — `-2` is not a `u8` — and it takes the annotation all the same, because the
expression is computed modulo the type's width and that computation agrees with
the folded value: `-2 + 3` is `254 + 3 = 1` as a `u8`, exactly the folded value.
`let f: u8 = -2 + 3`, `let f: u8 = 3 + -2`, `let f: u16 = 2 * -3 + 10`,
`let f: u8 = -1 + (1 << 3)`, `let f: u64 = -1 + 2` and `let f: usize = -1 + 1`
are therefore accepted (before this the leaf kept its `i32` default and the whole
expression was rejected with `cannot assign i32 to u8`, while the signed spelling
`let f: i8 = -2 + 3` worked). Only the operators that are congruent modulo the
width take part — `+`, `-`, `*`, `<<` and the bitwise operators — so a `/`, `%`
or `>>` anywhere in the expression keeps the ordinary typing and the ordinary
diagnostic: `let f: u8 = -4 / -1` is `cannot assign i32 to u8` (as a `u8` the
operands are `252` and `255`, so the computed value is `0`, not the folded `4`),
and the same holds for `let f: u8 = -4 % 3` and `let f: u8 = (-8 >> 1) + 9`.

The value that has to fit the annotation is the folded value of the *annotated
position*; an intermediate of a nested operand is not observable in a modular
expression and is therefore not checked, so `let f: u32 = -1 - 1 + 4` is `2`,
`let f: u8 = 250 + 10 - 5` is `255` and `let f: i8 = 100 * 2 - 100` is `100`,
although the nested `-2` / `200` does not fit the annotation. A folded value that
genuinely does not fit is still reported, naming it — `let f: u8 = -2 + 1` is
`integer expression evaluates to -1, which does not fit in u8` rather than
`cannot assign i32 to u8` — and a non-modular expression keeps the strict
per-intermediate check, because there the intermediate *is* observable:
`let f: u8 = (200 + 100) / 3` reports the nested `300` (as a `u8` the expression
computes `44 / 3 = 14`, not the folded `100`). A *bare* negated literal is not a
constant expression, so `let f: u8 = -1` keeps its precise
`integer literal -1 does not fit in u8`.

A *mixed* expression — one unsuffixed literal beside a value that already has the
declared type — is retyped by the same rule, so the two spellings of one sum
agree: with `let x: u8 = 3`, both `let a: u8 = x + 1` and `let a: u8 = 1 + x` take
the declared type and print `4`, in either operand order. The literal operand
really is the declared type and not an `i32` widened at the store
(`let t: u8 = 1 << x` shifts a `u8`), the sibling keeps its own width
(`let w: u32 = 1000; let c: u32 = 1 + w` is a `u32` sum), and the rule is the
declared type's rule, so it reaches every annotated position that threads a type
into the expression — a call argument, a declared return type, an annotated
array element, a struct-literal field and an enum-variant argument. The sibling must already *have* the declared type: `let u: u8 =
1 + y` with `y: i64` is still `cannot assign i64 to u8` in both orders, and a
literal the annotation cannot represent keeps its precise range diagnostic
(`let u: u8 = 300 + x` is `integer literal 300 does not fit in u8`).

A bare literal also takes the type of its *sibling operand* when no annotation
declares one, whichever direction the two differ in, so a boundary value written
by name is usable in a comparison and a narrow sibling is usable on either side of
the literal. The primitive integer types' `MAX`/`MIN` (see
[Associated constants](#associated-constants-max--min)) resolve to an ordinary
literal of the named type, so `println(i64::MAX > 0)` typed the wide operand `i64`
while the `0` kept its `i32` default — and the sibling rule below then rejected the
*wide* operand as `integer literal 9223372036854775807 does not fit in i32`, a
message that named the wrong side of the comparison. The `0` now takes the
sibling's type, so all of these are the same well-typed `bool`:

```kova
println(i64::MAX > 0)              // true
println(0 < i64::MAX)              // true
println(9223372036854775807 > 0)   // true: the same rule, written as a literal
println(i64::MIN < 0)              // true
println(u64::MAX > 0)              // true
let x: i64 = 9223372036854775807   // the typed-local spelling
println(x > 0)                     // true
println(i64::MAX > 0i64)           // true: the suffixed spelling, unchanged
```

The literal takes the sibling's type in *both* directions, so the inferred type of
an operation no longer depends on the order its operands are written in: with
`x: u16`, `x + 1` computed in `u16` (the left operand's type wins the fallback for
operands with no common type) while the mirrored `1 + x` kept the literal's `i32`
default and computed in `i32` — so `let c = 1 + x` was accepted where
`let d: u16 = c` rejected `let c = x + 1`, and vice versa for `let d: i32 = c`. Both
spellings now compute in the sibling's type: `u8`, `u16`, `i8`, `i16` and `usize`
included, and a suffixed sibling such as `1 + 2u8` too. `i32 + i64` promotion is
untouched. The literal operand is range-checked against the type the two operands
are *computed in* — the promoted operand type — and not against the sibling's raw
type, so a wider sibling no longer rejects a literal that nothing truncates:

```kova
fn main() {
    let small: i32 = 5
    println(small < i64::MAX)      // true - the comparison promotes to i64
    println(small + 9000000000)    // 9000000005 - the sum promotes to i64
}
```

The raw sibling type decides only when there is no lossless common type at all:
`i32` with `u64`, a same-size mixed-signedness pair such as `i32`/`u32`, and the
narrower-than-`i32` siblings (`u8`/`i32` has no lossless join either). There the
arithmetic falls back to the left operand's type, so a literal the sibling cannot
hold really would be truncated and the precise range diagnostic survives, naming
the literal's own position:

```kova
fn main() {
    let small: i32 = 5
    println(small + u64::MAX)   // integer literal 18446744073709551615 does not fit in i32
    let x: u8 = 3
    println(x + 300)            // integer literal 300 does not fit in u8
}
```

Reference tests: `tests/integration/test_annotated_int_literals.kova` (positive:
`u8`/`u32`/`usize` annotations, the `n - 1 - i` `usize` arithmetic that needs
them, signed narrowing, an annotated `[u8; 3]` array and a suffixed literal),
`tests/integration/test_annotated_int_expr.kova` (positive: constant expressions
in a `let`, an annotated array element, a call argument, a declared return type,
precedence/nesting and the bitwise/shift operators),
`tests/integration/test_annotated_int_expr_unsigned_negation.kova` (positive: a
leading/trailing negated leaf under `u8`/`u16`/`u32`/`u64`/`usize` and the
narrowing `i8` annotation, the negated leaf under `*`/`<<`, and the unobservable
negative intermediate of `-1 - 1 + 4` / `250 + 10 - 5` / `100 * 2 - 100`),
`tests/integration/test_annotated_int_expr_literal_operand.kova` (positive: a bare
literal beside a non-literal operand of the declared type in both operand orders,
a `u32`/`usize` sibling, the annotated call-argument/return-type/array-element
positions and the width-sensitive `<<`/`-` cases),
`tests/integration/test_annotated_int_literal_out_of_range.kova`,
`test_annotated_int_literal_nonliteral.kova`,
`test_annotated_int_expr_overflow.kova`,
`test_annotated_int_expr_overflow_signed.kova`,
`test_annotated_int_expr_unsigned_negation_out_of_range.kova` (negative: a
negated leaf is retyped but the folded `-1` is reported as
`integer expression evaluates to -1, which does not fit in u8`) and
`test_annotated_int_expr_unsigned_negation_nonmodular.kova` (negative: `-4 / -1`
keeps the ordinary `cannot assign i32 to u8`, because `/`, `%` and `>>` are not
congruent modulo the width),
`test_annotated_int_expr_literal_operand_mismatch.kova` and
`test_annotated_int_expr_literal_operand_mismatch_reversed.kova` (negative: a
sibling of another type is not retyped, in both orders) and
`test_annotated_int_expr_literal_operand_out_of_range.kova` (negative: the range
diagnostic survives), with the typing rule, the range boundary, the folded-value
check, the sibling rule in both directions and the signed/array/tuple spellings
pinned by
`pkg/sema/checker_annotated_intlit_test.go`,
`pkg/sema/checker_annotated_intexpr_test.go`,
`pkg/sema/checker_constint_negation_test.go` (the modular-negation rule: the
accepted spellings, the `sub i8 0, 2` bit pattern the negated leaf carries, the
reported `-1`/`-6`/`-2` folded values, the bare `-1` literal, the non-modular
`/`/`%`/`>>` spellings and the checked/unchecked intermediates),
`pkg/sema/checker_binary_lit_operand_test.go` and
`pkg/sema/checker_binary_lit_widen_test.go`. A *wide* operand beside a narrow bare
literal sibling has its own positive fixture,
`tests/integration/test_int_assoc_const_operand.kova` (`i64::MAX > 0` and
`0 < i64::MAX` in both orders, the literal spelling, `i64::MIN < 0`, the suffixed
and typed-local spellings, `u64`/`usize`/`isize` siblings, a call argument and an
`if` condition, and arithmetic on a wide constant), with the deliberate boundary
pinned by `tests/integration/test_int_assoc_const_operand_out_of_range.kova`
(negative: a wide constant beside a *typed* operand the promoted type cannot
hold is still `integer literal 18446744073709551615 does not fit in i32`, because
`i32` and `u64` share no lossless common type). The promoted-operand check has its
own unit tests in `pkg/sema/checker_binary_lit_promoted_test.go` (positive:
`small < i64::MAX` and `small + 9000000000` with `let small: i32 = 5` compute in
`i64`; negative: the no-common-type and narrow-sibling pairs keep the range
message). The inferred,
*unannotated* narrower-than-`i32` case has its own pair,
`tests/integration/test_int_lit_narrow_sibling_order.kova` (positive: `1 + x` and
`x + 1` for `u8`/`u16`/`i16`/`usize` and a suffixed sibling, each pair printing
the same value with an annotated follow-up pinning the inferred type) and
`test_int_lit_narrow_sibling_out_of_range.kova` (negative: a value the narrow
sibling cannot hold keeps its `i32` default and the precise range message).

Reference tests: `tests/integration/test_int_literal_i64.kova` (positive, prints
every value above), `tests/integration/test_int_literal_containers.kova`
(positive: struct fields, nested struct literals and array element widening) and
the negative fixtures `tests/integration/test_int_literal_out_of_range.kova`,
`test_int_literal_struct_field_range.kova` and
`test_int_literal_array_element_range.kova`. The typing rule, the range helper,
the diagnostic texts and the composite-literal walk are additionally pinned by
`pkg/sema/checker_intlit_test.go` and `pkg/sema/checker_intlit_containers_test.go`.
The suffix rules are pinned by `pkg/sema/checker_intsuffix_test.go`,
`pkg/lexer/lexer_test.go` (`TestLexer_IntegerSuffixes`) and the executable
fixtures `tests/integration/test_int_suffix_types.kova` (positive),
`test_int_suffix_mismatch.kova` and `test_int_suffix_unknown.kova` (negative).
The magnitudes above `i64::MAX` are pinned by
`tests/integration/test_int_lit_u64_magnitude.kova` (positive: `9223372036854775808u64`,
the same value unsuffixed under a `u64`/`usize` annotation, the literal
`18446744073709551615u64`, the hex spelling, `u64` arithmetic and the i64
minimum `-9223372036854775808`) with
the negative fixtures
`test_int_lit_u64_overflow.kova` (one more than `u64::MAX` is
`out of range for u64`) and `test_int_lit_u64_into_i64.kova` (a magnitude u64
holds but the declared `i64` does not is `does not fit in i64`), plus
`pkg/parser/parser_intlit_magnitude_test.go`, `pkg/sema/checker_intlit_magnitude_test.go`
and `pkg/e2e/e2e_intlit_magnitude_test.go` (the emitted constant carries the exact
digits and unsigned values print through the unsigned helper).
The associated constants `MAX`/`MIN` on the primitive integer types are pinned by
`tests/integration/test_int_assoc_constants.kova` (positive: `MAX` and `MIN` on
every integer type, in an annotated `let`, a call argument and an operand) and
`test_int_assoc_constants_unknown_member.kova` (negative: `i64::FOO`), plus
`pkg/sema/checker_assoc_const_test.go`.

### Mixed-width arithmetic

A binary numeric operation is computed in the *common* type of its two operands,
not in its left operand's type, and the result has that type. `let a = 1` (`i32`)
plus `let b: i64 = 2` is an `i64` addition, and so is `1 + big` for
`big: i64 = 9000000000`; a comparison between `small: i32` and `big: i64` is made
in `i64` (previously the wide side was truncated to `i32`, so `small < big` could
take the wrong branch). `f32 + f64` promotes to `f64` the same way, and an
explicit `as` conversion and an implicit promotion share one conversion routine.

Before, the right operand was converted to the left operand's type and the
result kept it, so `let a = 1; let b: i64 = 2; let c = a + b` produced an `i32`
add whose result was stored into an `i64` slot. `kova check` reported no error;
only `llc` failed, with `'%tmp.8' defined with type 'i32' but expected 'i64'`.

Two operand pairs are reported instead of lowered, because there is no
conversion the user could have meant:

| Program | Diagnostic |
| --- | --- |
| `n: i32 + "x"` | `cannot apply '+' to i32 and &str: the operands have no common numeric type (a string concatenates with another string using '+')` |
| `n: i32 + 1.5` | `cannot apply '+' to i32 and f64: the operands have no common numeric type` |

The string row keeps the wording of that rule and only appends what a string
does support (`-` appends `(a string supports '+' concatenation and the
comparison operators only)` instead), so a string/number pair still reads as the
mixed-operand diagnostic it always was; the two rows in the table above are the
canonical rendering.

Two operands that both have an LLVM integer representation but no lossless
common type (`u32 + i64`, `usize - 1`) keep the long-standing rule of computing
in the left operand's type and converting the right one — that is what the
standard library relies on (`std/collections.kova` does `v.get(n - 1 - i)`).

Reference tests: `tests/integration/test_mixed_width_arith.kova` (positive) and
the negative fixtures `test_mixed_width_arith_float.kova` and
`test_mixed_width_arith_str.kova`. The typing rule, the operand-type table and
the diagnostics are pinned by `pkg/sema/checker_mixednum_test.go`, and the
emitted instructions (`add i64` + `sext`, `icmp slt i64`, `fadd double` +
`fpext`) by `pkg/codegen/llvm/emitter_mixednum_test.go`.

### Interpolation bodies: `::` paths, nested calls, nested literals, and format specs

An f-string body is a full expression, so a module-qualified call and a call
nested inside another call both work: `f"{io::eof()}"` and
`f"len={byte_len(io::read_line())}"` compile, as long as the module alias is in
scope (`use std::io`). A format spec remains an optional `{expr:spec}` suffix.

The body is split into expression and format spec at the first `:` that is not
part of a `::`, not nested inside brackets, and not inside a string or char
literal. The old rule was simply "the first colon", and `:` is also the module
path separator, so `f"{io::eof()}"` was cut into the expression `io` and the
format spec `:eof()`:

```
<interp>:1:1: error: undefined name io
```

while `f"len={byte_len(io::read_line())}"` did not even parse
(`<interp>:1:12: error: expected ')', found EOF`). Hoisting such a call into a
local first was the only workaround. The same rule fixes a `:` inside a char
literal, which used to be split mid-literal (`f"{c == ':'}"` reported
`unterminated rune literal`).

A string or char literal written *directly* in the body may use the same quote as
the f-string that contains it:

```
println(f"quoted={string::is_valid_utf8("a:b")}")   // quoted=true
```

The same `"` both ends an f-string and starts a string literal, so the lexer has
to tell them apart by the body's braces: the quote that ends the f-string is the
one at brace depth 0, while a quote inside `{...}` opens a literal nested in the
body. Until this fix `lexString` stopped at the first unescaped `"`, so the token
became `quoted={string::is_valid_utf8(` - an interpolation body that never closes
- and the parser reported `unterminated interpolation in f-string` (pointing at
the f-string, not at the inner quote) followed by `expected ')', found IDENT` and
`expected expression, found :`.

A quote only opens a nested literal when a `}` still follows it on the same line
*and* the byte before the quote can end an expression (so the quote is preceded by
`(`, `,`, `[`, whitespace, an operator, `:` or `=`, never by the end of an
identifier). That keeps the unterminated spellings unchanged: `f"abc{def"` is still
reported once, as `unterminated interpolation in f-string`, and so is an
unterminated body followed by more code on the same line as in
`f"open {x" ; let t = "}"` (the quote there is preceded by the `x` that ends the
open body, so it ends the f-string; without that rule the body would read as
`x" ; let t = `, swallowing the `let t` and reporting `undefined name t` at its use
instead of pointing at the body). The escaped spelling `f"...(\"a:b\")"` and
hoisting the value into a local both keep working, and a brace inside the nested
literal (`f"braces={byte_len("{k}")}"` is `3`), a `}` inside a char literal
(`f"bracechar={is_colon('}')}"` is `false`) or a `;` inside the nested literal
(`f"semi={byte_len("a;b")}"` is `3`) belongs to that literal, not to the
interpolation. An escape belongs to the nested literal too: in `f"{f("a\nb")}"` the
`\n` is that literal's newline, not the f-string's.

| Program | Diagnostic |
| --- | --- |
| `f"{io::eof()}"` without `use std::io` | `unknown function eof` (previously `undefined name io`) |
| `f"{nope::f()}"` | `unknown function f` |

A module-qualified call inside an interpolation now reports the same diagnostic
as the identical call outside one.

Reference tests: `tests/integration/test_interp_qualified_call.kova` (positive:
a qualified call, a qualified call nested in a user call, a qualified call in a
builtin call's argument list, a `:` inside a char literal, and a real format
spec -- which is now *applied*, so `{n:5}` prints `    7` rather than `7`; the
empty `.stdin` puts stdin at EOF, so `io::eof()` is true everywhere)
and the negative fixture `tests/integration/test_interp_qualified_call_unknown.kova`
(a qualified call whose module was never imported). The nested-literal spelling is
covered by `tests/integration/test_interp_nested_string_literal.kova` (an
unescaped literal in the body, one carrying its own escape, one containing
braces, one containing a `;`, a `}` inside a char literal, and the escaped and
hoisted spellings). The
split rule, the nested-literal AST, and the one-diagnostic unterminated body are
pinned by `pkg/parser/parser_interp_test.go`; the token itself - including the
quote that still ends an unterminated f-string - by
`pkg/lexer/lexer_interp_test.go`.

### Format specs: base, width, alignment, fill, precision and the `0` flag

A spec after the `:` tells the interpolation how to render the value. Before
this was implemented the spec was *parsed and then dropped*: `f"hex={n:02x}"`
printed `hex=255`, so the format a reader wrote silently did not apply. A spec
that cannot apply is now a compile-time error rather than a wrong number, and a
spec that can is carried through the checker into the runtime helper that renders
the digits, so the compiler and the runtime cannot disagree about what `{n:>8}`
means.

The grammar is Python's, restricted to the forms below:

```text
[[fill]align][0][width][.precision][type]
```

| Part | Spellings | Applies to |
| --- | --- | --- |
| `fill` | any single character except `{` `}`, only when `align` follows | all |
| `align` | `<` left, `>` right (the default), `^` centre | all |
| `0` | pad with zeros after any sign or base prefix | integers, floats |
| `width` | minimum field width | all |
| `.precision` | digits after the decimal point | floats only |
| `type` | `d` `x` `X` `o` `b` (integer), `f` `e` `g` (float), `s` (text) | per kind |

`fill` is only a fill when an alignment follows it, which is how `0>3`
(fill `'0'`, right aligned, width 3) stays distinct from `03` (the `0` flag,
width 3). A width larger than `1048576` is rejected instead of being handed to
the runtime.

```kova
fn main() {
    let n = 255
    let f = 3.14159
    let s = "hi"
    let c = 'e'

    println(f"hex={n:02x} oct={n:o} bin={n:b} up={n:X}")   // hex=0xff oct=0o377 bin=0b11111111 up=0XFF
    println(f"zero={n:08d}")                               // zero=00000255
    println(f"right=[{n:>8}] left=[{n:<8}] centre=[{n:^8}]") // right=[     255] left=[255     ] centre=[  255   ]
    println(f"fill=[{n:*>8}]")                             // fill=[*****255]
    println(f"prec={f:.2f} both=[{f:>10.3f}]")             // prec=3.14 both=[     3.142]
    println(f"str=[{s:>6}] strfill=[{s:*^6}]")             // str=[    hi] strfill=[**hi**]
    println(f"char=[{c:>3}]")                              // char=[  e]
}
```

Details worth knowing:

- **A base writes its prefix.** `x`, `X`, `o` and `b` render `0xff`, `0XFF`,
  `0o377`, `0b11111111`. Python's `x` writes the bare digits; Kova has no
  alternate-form flag in this subset, so the prefix is what makes the base
  readable at the call site. The `0` flag inserts zeros *after* the prefix
  (`0x00ff`) and after a sign (`-00042`); a negative value written in a base has
  both, so `{neg:08x}` is `-0x0002a` — the prefix stays next to the digits
  rather than being split off by the zeros.
- **No spec is the default rendering.** `f"{n}"` and `println(n)` agree, for
  every kind: an integer, a float (`%g`, `3.14159`), a bool (`true`/`false`), a
  String, and a char, which contributes *the character* — `f"{'e'}"` is `e`,
  not `101`, and `f"{nl}"` for `'\n'` is a real line break. One value must not
  have two spellings, so `println` and interpolation share a single encoder
  (`kova_char_to_utf8`).
- **Text pads, it does not truncate.** A width, an alignment and a fill apply to
  a string, a bool (`true`/`false`) or a char; a precision or the `0` flag on
  text is rejected rather than ignored. A char is padded as the one character it
  is, so `{c:>4}` is `   e`.
- **A reference shows its pointee.** `f"{&n:>6}"` formats the number: the
  reference is loaded, then the pointee's kind decides which specs are legal.
- **Unit contributes nothing.** `f"before{push(1)}after"` is legal and prints
  `beforeafter`. A struct, an enum or an array has no text form at all, and
  interpolating one is `E-FMT-DISPLAY` instead of the empty string it used to
  produce.
- **Escaped braces stay literal.** `f"braces={{n}}"` prints `braces={n}`; a
  single `}` that closes no interpolation is `E-FMT-BRACE`.

| Broken spec | Diagnostic |
| --- | --- |
| `f"{n:.2f}"` on an integer | ``error[E-FMT-SPEC]: `f` is not an integer format type: use `d`, `x`, `X`, `o` or `b` `` |
| `f"{s:0s}"` on a String | ``error[E-FMT-SPEC]: the `0` flag pads with zeros, which applies to a number, not to text `` |
| `f"{f:.}"` | ``error[E-FMT-SPEC]: precision needs at least one digit: write `.2`, not `.` `` |
| `f"point={p}"` on a struct | ``error[E-FMT-DISPLAY]: `Point` has no text form, so it cannot be interpolated in an f-string`` |
| `f"a}b"` | ``error[E-FMT-BRACE]: `}` does not close an interpolation in this f-string; write `}}` for a literal brace`` |

The spec diagnostic underlines the spec itself, not the f-string's opening
quote, so `f"{n:.2f}"` points at the `f`.

Reference tests: `tests/integration/test_interp_format_spec.kova` (positive:
every base, the `0` flag — including a negative value in a base, `-0x0002a` —
all three alignments, a fill character, floats with `.2f`/width/`e`, padded
text and a padded char, an unsigned value above `i64::MAX`, a reference, and
escaped braces), `test_interp_default_matches_println.kova` (the default
rendering of every kind, compared against the text `println` writes, so one
value cannot have two spellings), the negative fixtures
`test_interp_format_spec_neg.kova` (`E-FMT-SPEC`),
`test_interp_no_text_form.kova` (`E-FMT-DISPLAY`) and
`test_interp_brace_neg.kova` (`E-FMT-BRACE`). The grammar, the type fit and the
decoded fields the runtime consumes are pinned by
`pkg/sema/format_spec_test.go`; the checker's acceptance and rejection, the
spec's span and the pointee rule by
`pkg/sema/checker_interp_format_test.go`; the brace rule and the escaped
spellings by `pkg/parser/parser_interp_brace_test.go`; and the char's text form
(and that an integer still formats as one) by `pkg/e2e/e2e_interp_char_test.go`.

### String literals: escapes and the emitted constant

Every string literal becomes one LLVM `c"..."` global whose declared array length
is the literal's decoded byte length plus the NUL terminator, and the two halves
have to agree. LLVM's `c"..."` syntax understands only `\XX` two-digit hex escapes
(and `\\`); a backslash before any other byte is kept *literally*, so the `\"` the
emitter used to write for a quote did not escape it — the quote ended the string
early and the declared length no longer matched the parsed text:

```kova
let s = "a\"b"
println(byte_len(s))
```

```text
error: llc: exit status 1
...: constant expression type mismatch: got type '[2 x i8]' but expected '[4 x i8]'
@.str.0 = private unnamed_addr constant [4 x i8] c"a\"b\00"
```

The literal type-checked (`OK: 1 file(s) type-checked`) and then could not be
built at all, and goal #59's decision to accept an unescaped nested literal made
the same failure reachable through the f-string spelling. Every byte that is not a
safe printable ASCII character is now written as `\XX`, which is unambiguous
because the lexer consumes exactly two hex digits — a printable hex digit right
after an escape (the `0` in `"t\t 0"`) stays its own byte. Quotes, backslashes,
`\n`, `\t` and bytes ≥ `0x7F` therefore all survive: `"a\"b"` is the three bytes
`a`, `"`, `b`; `"a\\b"` is `a`, `\`, `b`; and the nested spelling
`f"len={byte_len("a\"b")}"` prints `len=3`.

Reference tests: `tests/integration/test_string_escapes.kova` (positive: `\"`,
`\\`, `\n`, `\t`, a mixed literal and both nested f-string spellings, printing the
byte lengths and the decoded values), with the escaping itself pinned by
`pkg/codegen/llvm/emitter_more_test.go` (`TestEmitLLVMEsc`) and the
declared-length/decoded-text agreement by `pkg/e2e/e2e_string_escape_test.go`
(`TestStringConstantLengthMatchesDecodedText`, which decodes each emitted
`c"..."` the way the LLVM lexer does and compares the byte count with the declared
array length).

### Raw strings and byte strings

Four literal spellings cover text that fights the escape rules and data that is
not text at all:

| Spelling | Kind | Escapes | May contain |
| :--- | :--- | :--- | :--- |
| `"..."` | text | processed | anything, written escaped |
| `r"..."` | text, raw | **none** | a `"` only as its own closing quote |
| `r#"..."#`, `r##"..."##`, … | text, raw | **none** | a bare `"`, and `"#`, once you open with the matching `#` count |
| `b"..."` | bytes | processed | arbitrary bytes, including invalid UTF-8 |
| `br"..."`, `br#"..."#`, … | bytes, raw | **none** | arbitrary bytes, verbatim |

A raw string is raw: a backslash is an ordinary byte, so `r"\d+\.\d+"` is the eight
bytes a regex engine needs and `r"a\nb"` is four characters rather than three. The
closing delimiter must repeat the opening `#` count exactly, which is what lets a
raw string contain the quote that delimits it:

```kova
let pattern = r"\d+\.\d+"              // \d+\.\d+ (byte_len 8)
let json    = r#"{"name": "Ada"}"#  // {"name": "Ada"}
let nested  = r##"see "a"#b"##       // see "a"#b
```

A raw string may also span lines: unlike `"..."`, a real newline inside `r"..."` is
content rather than the end of the literal, so a raw string written across two lines
(`KOVA/1` then `READY`) has `byte_len` 12 rather than failing to lex. Indentation is
*not* stripped - PRD p3-06 section 5 makes indentation stripping a non-goal.

A byte string denotes the fixed-size array `[u8; N]`, where `N` is the number of
bytes the literal holds and is therefore known at compile time. `b"..."` still
processes escapes, so `b"GET / HTTP/1.1\r\n"` ends with a CR and an LF; `br"..."` processes
nothing, so `br"\x41"` is the four bytes `\`, `x`, `4`, `1` while `b"\x41"` is the single
byte 65. Byte strings keep arbitrary bytes: `b"\xFF\x00"` is two bytes, 255 and 0,
and it is *not* a UTF-8 re-encoding of anything.

Because the type is an array, everything an array already does works here -
`len`, indexing (which yields a `u8`) and the array-to-slice view:

```kova
let frame = b"KOVA\x02\x00\x0F"
println(len(frame))       // 7
println(frame[0])         // 75, 'K'
let payload: &[u8] = frame[4..]
println(len(payload))     // 3
```

At a `&[u8]` parameter, pass the view: `take(payload)` and `take(frame[..])` are
both accepted, while `take(frame)` is a type mismatch, because `[u8; 7]` is not
`&[u8]` - the same rule every other array follows.

The three diagnostics:

| Code | When |
| :--- | :--- |
| `E-STR-RAWTERM` | a raw string's opening delimiter is never closed: ``unterminated raw string: the opening `#"` has no closing `"#` `` |
| `E-STR-DELIM` | the closing delimiter's `#` count differs from the opening one: `mismatched raw string delimiter: opened with 1 '#' and closed with 2` |
| `E-BYTES-TYPE` | a byte string stands where text is required - a `let`/assignment annotation, a `return`, a struct-literal field or a call argument: `a byte string is bytes, not text: it cannot be used where &str is required; use a string literal for text or [u8; 3] for the bytes` |

`E-BYTES-TYPE` is about the *literal*, not about arrays of bytes. `let a = b"GET"`
is an ordinary `[u8; 3]`, so `let s: &str = a` reports the ordinary assignment
mismatch (`E-TYPE-014`): there is no "byte string type" that could be checked
later, only a spelling whose value the checker can explain at the position where
it is used.

Reference tests: `tests/integration/test_raw_and_byte_strings.kova` (positive:
every spelling read back, the escapes, the arbitrary bytes and the slice view);
the negative fixtures `test_raw_string_unterminated`,
`test_raw_string_delim_mismatch`, `test_raw_byte_string_delim_mismatch`,
`test_byte_string_let_as_str`, `test_byte_string_return_as_str`,
`test_byte_string_field_as_str` and `test_byte_string_arg_as_str` (one per
diagnostic and per text position); `pkg/lexer/lexer_raw_bytes_test.go` (kinds,
values, spans, byte-exactness, the closing-count rule and the rule that a prefix
does not steal an identifier: `let b = 2.5` still lexes `b` as a name);
`pkg/sema/checker_byte_string_test.go` (the `[u8; N]` type and one diagnostic per
text position); and the acceptance program
`tests/acceptance/ergonomics_raw_and_byte_strings.kova`.

**Deviation: no `E-STR-UTF8`.** PRD p3-06 section 12 lists a code for invalid
UTF-8 in a normal string, and it is deliberately not implemented: `"..."` keeps
accepting `\xNN` byte escapes, because `std/string.kova` exposes
`is_valid_utf8(s: &str)`, `utf8_char_count(s: &str)` and
`String::from_utf8(bytes: &str)`, and five fixtures (`test_utf8_validation`,
`e2e_utf8_validation`, `test_string_chars`, `test_string_is_ascii` and
`test_module_imports`) feed those a deliberately invalid `"\x80"`. Rejecting the
escape in the lexer would make the standard library's own UTF-8 validation
untestable and unreachable, so validation stays where the library puts it - in a
function a program calls - and `b"..."` is the spelling for bytes that are not
text. The decision and its consequences are recorded in the PRD's section 21.

### Const generic parameters

A generic parameter is normally a type. A **const** parameter is a compile-time
integer that takes part in the type as well:

```kova
fn dot[const N: i32](a: [f64; N], b: [f64; N]) -> f64 {
    let mut sum = 0.0
    let mut i = 0
    while i < N {
        sum = sum + a[i] * b[i]
        i = i + 1
    }
    return sum
}

fn main() {
    println(dot([1.0, 2.0, 3.0], [4.0, 5.0, 6.0]))   // 32, instantiated at N = 3
    println(dot([1.0, 2.0], [3.0, 4.0]))             // 11, instantiated at N = 2
}
```

The same source function becomes **two** functions, because the length is part
of the type rather than a field beside it: the two calls above compile to two
symbols (`kova___size$_N2`-style, one per value) whose parameter is `[2 x i32]`
and `[4 x i32]` respectively. `pkg/e2e/e2e_const_generics_test.go` asserts
exactly that in the emitted IR, because it is the one claim a type-checking test
cannot see.

**The value is inferred.** `N` appears as an array length in the signature, so
each call supplies it from the array it passes — no turbofish is needed, and the
two instantiations are chosen per call. `dot[3](a, b)` is the same instantiation
written explicitly. A parameter the arguments cannot bind is reported rather
than guessed:

```
error[E-CONST-EVAL]: could not infer const generic argument N; name it explicitly, as in f[N](...)
```

**`N` is an ordinary value inside the body.** It is substituted like a literal,
so `return N`, `while i < N` and `N * k` are ordinary integer expressions;
`let b: [i32; N]` and `let b: [i32; N * 2]` work too, because the compile-time
integer evaluator has the value in scope.

**A struct can be generic over a length.** The value is inferred from the field
the parameter sizes, so the literal does not repeat it:

```kova
struct Buffer[const N: i32] {
    data: [i32; N],
    len: i32,
}

fn main() {
    let b = Buffer { data: [10, 20, 30], len: 3 }   // N = 3 from the field
    println(b.data[2])                              // 30
}
```

`Buffer[i32, 3] { .. }` names the instance explicitly, in the same position the
declaration lists the parameters, and a type parameter and a const parameter may
share a list (`struct Buffer[T, const N: i32]`).

**Array lengths may be const expressions.** `[i32; 2 * 3]` is six elements and
`[i32; K]` for `const K: i32 = 3` is three; a length that can never be evaluated
(a call, say) is `E-CONST-UNSUPPORTED` rather than a `-1` length that reaches
llc.

#### Diagnostics

| Code | Raised when |
| --- | --- |
| `E-CONST-TYPE` | the parameter's declared type is not an integer (`[const N: bool]`) |
| `E-CONST-EVAL` | the argument cannot be evaluated, including "nothing could infer it" |
| `E-CONST-RANGE` | the value does not fit the declared type (`h[300]` on a `u8` parameter) |
| `E-CONST-MISMATCH` | two parameters naming one `N` received different lengths (`dot([1,2,3], [4,5])`) |
| `E-CONST-UNSUPPORTED` | an array length that is not a literal, a constant, a const parameter or arithmetic on those |

Range is checked rather than truncated, and "cannot infer" is an error rather
than a silent zero: both used to be ways for a wrong length to reach codegen.

**Not supported yet**, and reported by their own goals rather than silently
wrong:

* a struct field whose array *element* is a type parameter
  (`struct Buffer[T, const N: usize] { data: [T; N] }`) — the type argument is
  not inferred through the field's array, so the field keeps an unresolved
  element type; `struct Buf[const N: i32] { data: [i32; N] }` is the working
  spelling;
* a const parameter of an `impl` or trait: the declaration parses and the
  parameter may be given, but a method body or signature cannot read `N` yet
  (`undefined name N`), so only free functions and structs substitute it;
* arithmetic on a const parameter *inside a struct field's length*
  (`data: [i32; N * 2]`) — the field-literal inference matches a bare length
  only, while the same arithmetic works in a `let` annotation.

Reference tests: `tests/integration/test_const_generics.kova` (positive: two
inferred instantiations, the explicit `dot[3]` spelling, `N` as a value,
`N * k`, `N` as a loop bound, a nested `[[i32; 2]; N]` length, a fixed-size
buffer built from a literal, and const-expression lengths); the negative
fixtures `test_const_generic_eval`, `test_const_generic_mismatch`,
`test_const_generic_range`, `test_const_generic_type` and
`test_const_generic_unsupported` (one per code); the unit tests
`pkg/sema/checker_const_generics_test.go` (five inference shapes plus one case
per diagnostic, asserting each fires exactly once) and
`pkg/parser/parser_const_generics_test.go` (the `const` spelling on a function,
the rule that `const` and `comptime` denote the same parameter, a mixed
`[T, const N]` list on a struct, and the optional default); the IR test
`pkg/e2e/e2e_const_generics_test.go` (one definition per value, the array width
in each definition and call, the buffer's `{[3 x i32], i32}` layout, and no
`[-1 x T]` anywhere); and the acceptance program
`tests/acceptance/ergonomics_const_generics.kova`.

---

## Enum Payloads, Exhaustiveness, and Error Conversion

Kova's user-defined enums, its match checker, and the `?` operator share one
invariant: a value that is built must be the value read back, and a match the
compiler accepts must select a real arm. This section documents the exact
implemented behaviour and the supported constraints of those features. Every
claim is exercised by an executable acceptance program under
`tests/acceptance/` (`program1_*` … `program4_*`) and by integration cases in
`tests/integration/`.

### Explicit generic enum constructors

The built-in constructors `Ok`, `Err`, `Some`, and `None` accept an optional
explicit type-argument list — the same `[T, …]` turbofish used for generic
functions and `Vec::new[T]()`. The `::<…>` spelling is the same construct and
parses into the same list:

```kova
let a: Result<i32, String>         = Ok[i32, String](42)
let b: Result<i32, String>         = Err[i32, String]("bad")
let c: Option<i32>                 = Some[i32](7)
let d: Option<i32>                 = None[i32]
let e: Result<Option<i32>, String> = Ok[Option<i32>, String](Some[i32](5))
let f: Result<String, String>      = Ok[String, String]("owned")
```

```kova
let g: Result<i32, String>         = Ok::<i32, String>(42)
let h: Result<i32, String>         = Err::<i32, String>("bad")
let i: Option<i32>                 = Some::<i32>(7)
let j: Option<i32>                 = None::<i32>
let k: Result<Option<i32>, String> = Ok::<Option<i32>, String>(Some::<i32>(5))
```

The two spellings are interchangeable — the parser fills the same two AST fields,
so the checks, the monomorphization and the emitted code are identical. A list
that is empty (`Ok::<>(1)`) and a second list on one constructor
(`Ok[i32]::<i32>`) are both errors rather than a silent choice:

| Program | Diagnostic |
| --- | --- |
| `Ok::<>(1)` | `an explicit type-argument list cannot be empty; write the types, as Ok::<i32, String>(..), or omit ::<> and let inference determine them` |
| `Ok[i32]::<i32>` | `` `Ok` has two explicit type-argument lists; write one, as `Ok[i32]` or `Ok::<i32>` `` |

The written arguments **describe the value that is built and are validated** —
they are not discarded:

| Constructor | Type arguments | Result |
| --- | --- | --- |
| `Ok[T, E](value)` | 2 | `Result<T, E>`, Ok half |
| `Err[T, E](error)` | 2 | `Result<T, E>`, Err half |
| `Some[T](value)` | 1 | `Option<T>` |
| `None[T]` | 1 | `Option<T>` |

Each violation is a source-spanned compile-time error:

| Program | Diagnostic |
| --- | --- |
| `Ok[i32](42)` | ``generic constructor `Ok` expects 2 type argument(s), got 1; write `Ok[T, E]` or omit the type arguments and let inference determine them`` |
| `Some[i32, i32](1)` | ``generic constructor `Some` expects 1 type argument(s), got 2; write `Some[T]` or omit the type arguments and let inference determine them`` |
| `None[i32, i32]` | ``generic constructor `None` expects 1 type argument, got 2`` |
| `Ok[Bogus, String](42)` | `unknown type Bogus` |
| `Ok[String, String](42)` | ``type argument mismatch in `Ok` `` |
| `Ok(42)` with no target type to learn from | ``cannot infer type arguments for `Ok()` `` |

Omitting the list preserves the previous inference behaviour: `Ok(42)`,
`Err("x")`, `Some(2)`, and `None` are typed from the surrounding context — a
`let` annotation, a declared return type, or a function argument. A constructor
returned from a function whose declared type supplies the arguments behaves the
same way:

```kova
fn ok_from_function() -> Result<i32, String> { return Ok[i32, String](42) }
```

### User-defined enum payloads

`Enum::Variant(args)` really stores its payload, and a pattern binds the stored
value. Unit, one-field, multi-field, `String`, nested-enum, generic, and
cross-module enums are all supported:

```kova
enum Inner { One(i32), Two(i32), Zero }
enum Outer { Wrap(Inner), Plain(i32) }
enum Maybe[T] { Nothing, Just(T) }
enum Message { Quit, Text(String), Pair(i32, i32) }

let m = Message::Pair(3, 7)
match m {
    Message::Quit      => 0,             // unit variant
    Message::Text(s)   => byte_len(s) as i32,  // one field (non-scalar)
    Message::Pair(a,b) => a * 100 + b,     // two fields
}

match Outer::Wrap(Inner::Two(3)) {         // nested payload pattern tests the
    Outer::Wrap(Inner::One(n)) => n,       //   sub-enum, it does not merely bind it
    Outer::Wrap(Inner::Two(n)) => n * 10,
    Outer::Wrap(other)         => 0 - 1,   // irrefutable sub-pattern catch-all
    Outer::Plain(n)            => n + n,
}

let g = Maybe[i32]::Just(21)               // generic: turbofish on the enum *type*
```

#### A program may name a type `Value`

`Value` reads like a compiler-provided name, but it is not a keyword and it is
not reserved: `enum Value { .. }` or `struct Value { .. }` shadows the built-in
heterogeneous `Value` exactly as any other declaration shadows a prelude name,
and an annotation `v: Value` then names the program's type. This used to fail in
a way that looked like a payload bug — the annotation resolved to the built-in
`Value` struct while `Value::Point(..)` resolved to the enum, so a correct match
was rejected with `pattern Value::Point is an enum variant, but the scrutinee has
type struct`. `test_enum_value_shadows_builtin` and
`program2_user_enums_value_shadowing` are that program, with a struct payload, a
`(String, i32)` payload and a unit variant.

A generic variant constructor carries its type arguments explicitly. Write them
on the enum path (`Maybe[i32]::Just(21)`) or on the variant
(`Maybe::Just[i32](21)`, `Maybe::Nothing[i32]`); the surrounding annotation alone
does not supply them, so the bare spelling is an error even in a position that
already names the type:

```
error: cannot infer type arguments for generic enum `Maybe::Nothing`; use the turbofish form `Maybe::Nothing[types]`
error: cannot infer type arguments for generic enum `Maybe::Just`; use the turbofish form `Maybe::Just[types]`
```

Both explicit spellings are accepted and run, and the turbofish really does
select the payload type: destructuring the value binds it (matching
`Maybe::Just[i32](21)` against `Maybe::Just(v)` binds `21`, and
`Maybe::Nothing[i32]` takes the `Nothing` arm). Printing an enum value directly
does *not* print its payload — an enum has no built-in display, so
`println(Maybe::Just[i32](21))` prints an empty line; convert it with a `match`
first (see the `enums.kova` example). A generic enum is *declared* with the
`[T]` parameter list (`enum Maybe[T] { Nothing, Just(T) }`, `enum List[T]`);
angle brackets are not Kova syntax, so `enum Wrap<T>` is a parse error
(`expected '{', found <`).

Arity is checked on both construction and pattern sides:

| Program | Diagnostic |
| --- | --- |
| `Message::Number(1, 2)` where the variant takes 1 field | ``enum variant `Message::Number` takes 1 field argument(s), got 2`` |
| `match m { Message::Quit(x) => … }` | `enum variant Message::Quit binds 0 field(s), but the pattern has 1` |
| `Maybe::Just(1)` / `Maybe::Nothing` for a generic enum with no type argument | ``cannot infer type arguments for generic enum `Maybe::Just`; use the turbofish form `Maybe::Just[types]` `` |

Pattern arity is exact *unless* the pattern uses the `..` rest element: a payload
pattern may name only the fields it needs and let `..` stand for the rest
(`Shape::Rect(w, ..)`, `Shape::Tri(a, .., c)`), so a multi-field variant does not
force every field into the pattern. The rest element is described in
[Tuple and struct rest patterns](#tuple-and-struct-rest-patterns).

The turbofish is accepted in **patterns** and on **struct literals** as well, so
a match on a generic enum and a generic struct literal read exactly like the
corresponding construction. A pattern may name the type arguments on the variant
(`Maybe::Just[i32](x)`, `Maybe::Nothing[i32]`) or on the enum
(`Maybe[i32]::Just(x)`), and a struct literal may carry them before its brace
(`Box2[i32] { v: 1 }`) in any expression position, including as a call argument.
Inside an `impl`, the owner type may be named `Self` instead: `Self { v: self.v }`
is the literal spelling of `Wrapper[T] { v: self.v }`, and `Self` takes no
turbofish because it already denotes the concrete owner.

```kova
fn area(s: Shape[i32]) -> i32 {
    match s {
        Shape::Circle[i32](r) => r * r * 3,   // turbofish on the variant
        Shape::Point[i32]      => 0,
    }
}

take(Box2[i32] { v: 7 })                       // turbofish'd literal as an argument
```

In a pattern the scrutinee's type is what determines each variant's field types,
so the arguments are validated (an unknown type name is reported, and a generic
enum must receive the right number of arguments) but a redundant turbofish on a
non-generic enum (`Shape::Circle[i32](r)`) is accepted as inert. The count is
checked on the struct-literal side too: `B[i32, bool] { v: 1 }` for a
one-parameter struct reports ``struct `B` expects 1 type argument(s), got 2``.
Before this, both positions failed to parse at all (`expected '=>', found [`
for a pattern and `expected ')', found {` for an argument). Covered by
`tests/integration/test_turbofish_pattern`,
`tests/integration/test_turbofish_pattern_xmod` (a generic enum imported from
another module), `tests/integration/test_turbofish_struct_lit_arg`, and the
negative `tests/integration/test_turbofish_pattern_count`.

An enum crosses module boundaries: a type declared in `shapes.kova` is built in
the importing program with `Shape::Circle(5)`, and the payload can be matched
either by functions in the module that owns the type or directly in the
*importing* module. Both halves are covered:

| Case | Where the match lives | Reference test |
| --- | --- | --- |
| non-generic imported enum | owning module | `tests/integration/test_enum_payload_xmod/` (`shape::area`) |
| non-generic imported enum | **importing** module | `tests/integration/test_enum_payload_xmod_match/` |
| generic imported enum (`Shape[T]`) | **importing** module | `tests/integration/test_enum_payload_xmod_match_generic/` |

```kova
// main.kova — the match of an imported enum lives here, not in shape.kova
mod shape use Shape
use shape::mk_circle

fn area(s: Shape) -> i32 {
    match s {
        Shape::Circle(r) => r * r,   // r, w and h are bound here
        Shape::Rect(w, h) => w * h,
        Shape::Point => 0,
    }
}
```

The variant field lists of an imported enum are resolved **before** the pattern
checker reads them (`patternEnumVariants` in `pkg/sema/checker_enums.go`). For a
generic enum declaration, whose fields are otherwise built per instantiation,
the fields are resolved from the declaration with the type parameters bound to
opaque placeholders, so the arity check and the payload binding types are still
correct. The same resolved list feeds the exhaustiveness pass
(`enumVariantList`), so an omitted variant of an imported enum is named in the
missing-variant diagnostic. `pkg/sema/checker_enums_xmod_test.go` pins all
three: matching in the importing module type-checks and binds `i32` payloads, a
match that omits `Shape::Point` is rejected, and no spurious
`binds 0 field(s)` arity error appears for a generic imported enum.

### Struct variants and the enum value layout

A variant may carry **named** fields, and both halves of that spelling — the
literal and the pattern — bind by *field name*, in any order:

```kova
enum Shape {
    Circle(f64),
    Rect { w: f64, h: f64 },
    Unit,
}

fn area(s: Shape) -> f64 {
    match s {
        Shape::Circle(r) => 3.14159 * r * r,
        Shape::Rect { w, h } => w * h,     // binds w and h by name
        Shape::Unit => 0.0,
    }
}

let a = Shape::Rect { w: 3.0, h: 4.0 }
let b = Shape::Rect { h: 4.0, w: 3.0 }     // order does not matter
```

The payload is stored positionally — the tag, then the variant's fields in
*declaration* order — so the checker re-orders a literal's initialisers and a
pattern's bindings into declaration order and lowers both onto the same nodes the
tuple spelling builds. The layout and the emitter are unchanged by the spelling.
A named pattern may use `..` (`Shape::Rect { w, .. }`) exactly like a struct or
tuple pattern. A field the variant does not declare, a field given twice, and a
field never initialised or bound are separate compile-time errors:

| Program | Diagnostic |
| --- | --- |
| `Shape::Rect { w: 1, h: 2, d: 3 }` | `error[E-ENUM-014]: enum variant `Shape::Rect` has no field `d`` |
| `Shape::Rect { w: 1, w: 2, h: 3 }` | `error[E-ENUM-015]: field `w` is initialized more than once in `Shape::Rect`` |
| `Shape::Rect { w: 1 }` | `error[E-ENUM-016]: missing field `h` in `Shape::Rect`` |
| `match s { Shape::Rect { w } => … }` | `error[E-ENUM-016]: missing field `h` in `Shape::Rect`; bind every field or write `..` to ignore the rest` |

Covered by `tests/integration/test_enum_struct_variant` (the PRD's own
`Shape`/`area` example, executed, including both initialiser orders and `{ h, w }`
binding), `…_generic` (`Pair[i32]::P { a, b }`), `…_nested`, `…_xmod` (an imported
struct variant) and the four negative cases above; `pkg/sema/checker_enum_struct_variants_test.go`
pins the reordering and the diagnostics directly.

**Value layout.** An enum value is one tag word followed by a payload buffer:

```
{ i32 tag, [M x i64] payload }
```

* `M` is the **max** over all variants of that variant's aligned field layout,
  rounded up to a multiple of 8 bytes, minimum one word. Every variant of an
  enum therefore has the same size, which is what lets a match write any variant
  into the buffer it was handed; an enum whose variants are all small gets a
  smaller buffer (`enum Small { A(i8), B(i32, i32), C }` is `[1 x i64]`, i.e. 8
  bytes).
* The buffer is an array of `i64`, never of `i8`, so the payload starts 8-byte
  aligned inside the struct.
* Field offsets inside a variant respect each field's natural alignment, so a
  variant that mixes widths has padding holes rather than a packed layout. The
  stress case `Rect { b: i8, n: i32, d: f64, s: String }` places the fields at
  byte offsets **0, 4, 8, 16** (40 bytes → `[5 x i64]`); a packed layout would
  give 0, 1, 5, 13 and misalign the `f64`.
* The tag is **always one `i32` word**, whatever the number of variants. That is a
  deliberate deviation from PRD p1-04 section 17's "use the smallest tag that
  fits": a `u8` tag would be enough for up to 256 variants, but narrowing it
  changes every tag store, tag comparison and tag switch at once — an ABI change
  (section 19) worth at most 3 bytes per value next to an 8-byte-aligned payload
  buffer of at least 8 bytes. The deviation is pinned by
  `TestEnumTagIsAlwaysAnI32Word`, so narrowing the tag cannot happen by accident.

The layout is computed by `enumPayloadBytes`, `enumPayloadArrayType` and
`enumFieldOffsets` in `pkg/codegen/llvm/emitter_enums.go`, which construction
(`emitter_expressions.go`) and destructuring (`emitter_match.go`) both go
through, so the two sides cannot disagree. `pkg/codegen/llvm/emitter_enum_layout_test.go`
pins the arithmetic (offsets `0/4/8/16`, buffer `[5 x i64]`, max-over-variants,
word rounding, the unresolved-field recovery shape, and that a self-referential
field still yields a finite size), `pkg/e2e/e2e_enum_layout_test.go` pins the
emitted IR (the `{ i32, [5 x i64] }` spelling, the exact set of payload offsets
`{0, 4, 8, 16}`, the i32 tag read/store/compare, and that a small enum does not
inherit a large payload), and `tests/integration/test_enum_payload_layout_mixed`
reads every field of the width-mixing variant back at run time.

### Inline recursion: a type may not store itself by value

A struct or enum that stores itself *by value* has no finite layout: `Expr`
would have to contain an `Expr` inside an `Expr`. Such a declaration is rejected
at check time, before any layout is instantiated:

```kova
enum Expr {
    Lit(i32),
    Neg(Expr),   // rejected: an Expr stored inside an Expr
}
```

```
error: recursive enum `Expr` has infinite size (cycle: Expr -> Expr::Neg -> Expr): the payload of `Expr::Neg` stores `Expr` inline; indirect it through a reference/pointer (`&Expr`) or a heap container such as `Vec<Expr>`
```

The same rule covers a struct, with field wording instead of payload wording:

```kova
struct Node { next: Node }
```

```
error: recursive struct `Node` has infinite size (cycle: Node -> Node.next -> Node): field `Node.next` stores `Node` inline; indirect it through a reference/pointer (`&Node`) or a heap container such as `Vec<Node>`
```

The parenthesised chain names every hop of the cycle, so cycles that cross
declarations are readable too: two enums (`enum A { X(B) }` plus
`enum B { Y(A) }`) report `A -> A::X -> B -> B::Y -> A`, and a struct/enum pair
(`struct S { e: Expr }` plus `enum Expr { Lit(i32), Neg(S) }`) reports
`S -> S.e -> Expr -> Expr::Neg -> S`. The diagnostic carries the span of the
field or payload that closes the cycle.

An indirection breaks the cycle, because a reference or a container is one
pointer wide no matter what it refers to:

```kova
enum Expr {
    Lit(i32),
    Neg(&Expr),      // accepted: a pointer, not an inline Expr
    Sum(Vec[Expr]),  // accepted: heap-backed, one pointer wide
}
struct Node { kids: Vec[Node] }   // accepted
```

`&T` / `&mut T`, a raw pointer `*T`, a slice `&[T]`, a trait object
(`dyn Trait`), and the heap-backed `Vec`, `String`, `str`, `HashMap` and `Set`
all stop the walk. A fixed-size array stays inline, so `enum E { A([E; 2]) }`
is rejected like a bare `E`, and `Option[T]` / `Result[T, E]` are laid out
inline too, so wrapping the self-reference in one of them does *not* help:
`enum E { A(Option[E]) }` and `enum E { A(Result[E, i32]) }` are both
rejected.

Generic arguments are substituted while walking, so
`enum List[T] { Nil, Cons(T, List[T]) }` is rejected as
`List -> List::Cons -> List` for every instantiation (`List[i32]`, ...); the
check runs before monomorphization, which is what keeps the compiler from
expanding one instantiation after another - the pre-fix behaviour was an
unbounded loop instead of a diagnostic.

> **Aliases are followed.** A `type A = B` alias is transparent to the walk, so
> a cycle spelled through one is reported exactly as if the target had been
> written inline - including an alias chain (`type A = B` where `B = Expr`) and
> a generic alias (`type Pair[T] = (T, T)` used as `Pair[Expr]`). An alias whose
> target is an indirection (`type ExprList = Vec[Expr]`) still breaks the cycle
> and keeps the type finite.

> **Aliases are transparent to type checking too.** Resolution substitutes the
> right-hand side, so a name introduced by `type A = B` - including an alias
> chain, a generic alias (`type Pair[T] = (T, T)` used as `Pair[i32]`), and an
> alias to a primitive or a struct - behaves everywhere exactly as if `B` had
> been written at that spot. In particular a `match` whose scrutinee is declared
> as `type ShapeAlias = Shape` accepts `Shape::Circle(r)` patterns and binds `r`,
> exhaustiveness reports a missing `Shape` variant, values can be constructed
> with either spelling (`Shape::Circle(2)` or `ShapeAlias::Rect(3, 4)`), and
> field access and arithmetic work through an alias. A pattern that really names
> an enum variant against a non-enum (possibly aliased) scrutinee is still
> rejected, and the message names the underlying type; a cyclic alias
> (`type A = B` / `type B = A`) is reported as
> ``type alias `A` is cyclic and cannot be expanded`` rather than recursing.
> Cases: `tests/integration/test_type_alias_enum` (positive),
> `tests/integration/test_type_alias_enum_xmod` (positive, cross-module alias
> and alias chain), `tests/integration/test_type_alias_not_enum` (negative),
> `tests/integration/test_type_alias_cyclic` (negative), and the `pkg/sema`
> tests in `checker_alias_test.go`.

Reference cases: `tests/integration/test_recursive_enum_inline` (negative,
non-generic), `tests/integration/test_recursive_enum_generic` (negative,
generic `enum List[T]`), `tests/integration/test_recursive_enum_alias`
(negative, payload spelled through a `type ExprAlias = Expr` alias),
`tests/integration/test_recursive_enum_indirected` (positive: the `Vec[Expr]`
payload stays finite and prints `7`), and the `pkg/sema` unit tests
`TestInlineRecursiveEnumRejected` and `TestInlineRecursiveIndirectionAccepted`.

### String literal patterns

A string literal pattern compares string *contents*. The scrutinee may be a
`str`/`&str` or an owned `String`, and the pattern may appear at the top level
or nested inside another pattern:

```kova
fn classify(s: &str) -> i32 {
    match s {
        "" => 0,          // the empty string is a valid pattern
        "a" => 1,
        "ab" => 2,        // "a" does not match "ab" (length is compared first)
        _ => 9,
    }
}

fn from_result(r: Result<String, String>) -> i32 {
    match r {
        Ok("ok") => 1,    // nested inside a built-in Result pattern
        Ok(_) => 2,
        Err("bad") => 3,
        Err(_) => 4,
    }
}
```

The comparison is length first, then byte-for-byte (the runtime
`kova_str_eq`), so it is content-based rather than pointer-based: a `String`
allocated at run time matches the same literal as a compile-time literal, and
the comparison is case- and byte-sensitive (UTF-8 payloads compare equal only
when their bytes are equal). String literal patterns also work on the payload
of a user-defined enum variant, e.g. `match m { Msg::Text("hi") => .. }`. See
`tests/integration/test_match_string_patterns.kova`.

> **Note.** Kova has no `if let` construct; `if let Some(x) = o { … }` is a
> parse error. Pattern testing is available through `match` (both the
> expression and statement forms), which is what the example above uses.

### Match exhaustiveness

A `match` on a scrutinee with a finite set of variants — a user enum, `Option`,
or `Result` — must cover every variant unless an arm is irrefutable (`_`, a
binding, or a nested irrefutable pattern):

| Program | Result |
| --- | --- |
| every variant written out | accepted; the arm is really selected at run time |
| `_`, or a binding such as `any =>`, catch-all | a partial match is legal |
| a variant omitted and no catch-all | **error** naming every missing variant |
| a variant named only by a *refutable* payload pattern | **error** naming the payload path that is left open |

```
error: non-exhaustive match on Shape: missing variant `Empty`
error: non-exhaustive match on Option: missing variant `None`
error: non-exhaustive match on Result: missing variant `Err`
error: non-exhaustive match on E: missing variants `B`, `C`, `D`; add the missing arm(s) or a wildcard (`_`) arm
error[E-MATCH-003]: non-exhaustive match on Option: missing variant `Some(None)`
```

#### Nested payload coverage

Coverage is judged on the patterns, not only on the variant names. An arm whose
payload pattern is refutable covers only the payloads that pattern matches, so
`Some(Some(v))` leaves `Some(None)` open, and the diagnostic says so:

```kova
fn unwrap_twice(o: Option[Option[i32]]) -> i32 {
    match o {
        Some(Some(v)) => return v,      // error[E-MATCH-003]: non-exhaustive match
        None => return 0 - 1,           // on Option: missing variant `Some(None)`
    }
}
```

The check recurses through enumerable payloads (a user enum, `Option`,
`Result`), and an arm that binds its payload, or a `_`, covers the whole thing.
`match r { Ok(Ok(v)) => .., Err(e) => .. }` over
`Result[Result[i32, String], String]` is `missing variant Ok(Err)`. Coverage
stops where the compiler's knowledge stops: a payload that is not enumerable (an
`i32`, a `String`, a struct) is judged at the constructor level, so `Some(0)`
plus `Some(_)` is accepted the way a `match` over an integer is. A guarded arm
never establishes coverage, at any depth.

Before this, the outer variant's arm was enough: the program compiled and then
exited 255 with no output, because the emitter's fall-off-the-end trap was
reachable. `test_match_nested_partial` and `program3_nested_partial` are that
program; `test_match_nested_result` covers the `Result` and user-enum shapes.

Scrutinees without a finite variant set (`i32`, `bool`, `&str`, …) are **not**
required to be exhaustive. This is a deliberate deviation from PRD p1-05
section 12's `E-MATCH-OPEN` ("non-finite type requires a catch-all"): Kova has no
open-enum concept to be open *about*, section 5 lists "full totality for
integers or strings" as a non-goal, and section 20 leaves "should open enums
require a wildcard?" as an open question. Requiring a catch-all on every
`i32`/`&str` match would reject programs that are legal today without making any
match safer, so the check traps on the no-arm-matched path at run time instead
(shown below). `E-MATCH-OPEN` is therefore intentionally absent from the code
registry rather than registered and dead. Bare variant names (`Some`, `None`, `Ok`, `Err`, and
unqualified user-enum variants) are variant tests, not bindings, so
`match o { Some => 1, None => 0 }` selects the real variant.

A match on a scrutinee without a finite variant set that no arm matches is a
**runtime** failure, not a silent fall-through. The compiler emits a trap on the
no-arm-matched path, so the program reports the failing match and exits with a
non-zero status instead of continuing with an arbitrary value:

```
fn classify(n: i32) -> i32 {
    match n {
        0 => 100,
        1 => 200,
    }
}
```

```
$ kova run classify.kova
kova: panic: non-exhaustive match at classify.kova:2:5: no arm matched the scrutinee value
```

Adding an irrefutable arm (`_`, or a binding such as `other =>`) makes the match
total and removes the trap. This applies to both the expression form and the
statement form of `match`; a match over a finite variant set is checked at
compile time instead, so its no-arm-matched path is dead code.

Obviously dead arms are reported as warnings while the program still
type-checks:

```
warning: unreachable match arm: an earlier arm already matches every value
warning: unreachable match arm: variant `A` is already matched by an earlier arm
```

Those dead-arm warnings are *derived* from the pattern shapes, so they are only
emitted when every pattern in the match was actually checked. A pattern the
checker had to reject — a variant arity mismatch, an unknown variant name, a
scrutinee of the wrong type — is lowered to a rejected fallback rather than a
plain irrefutable one, and a match containing such a pattern reports only the
real error:

```kova
match s { Shape::Circle(r, g) => 1, Shape::Square => 2 }
```

```
error: enum variant Shape::Circle binds 1 field(s), but the pattern has 2
```

A rejected pattern also matches no value, so it can no longer make the arms
after it look unreachable, and it is never itself reported as a missing
variant. The negative fixture `tests/integration/test_match_arity_no_cascade.kova`
pins the single-error output (and the cross-module variant in
`test_enum_payload_xmod_match` shows the same for an imported enum).

### Match guards

An arm may carry a guard: `pattern if condition => body`. A guard is a real
run-time test. It is evaluated *after* the arm's pattern matched and that
pattern's variables were bound, so it may read the values the pattern bound:

| Guard | Effect |
| --- | --- |
| holds | the arm body runs |
| does not hold | the arm is skipped and the following arms are tried, exactly as if the pattern had failed |

```kova
enum Shape { Circle(i32), Rect(i32, i32), Point }

fn classify(s: Shape) -> i32 {
    return match s {
        Shape::Circle(r) if r > 10 => 1,   // r is the payload bound by the pattern
        Shape::Circle(r) => 2,             // reached when r <= 10
        Shape::Rect(w, h) if w > h => 3,
        Shape::Rect(w, h) => 4,
        Shape::Point => 5,
    }
}

fn grade(n: i32) -> i32 {
    return match n {
        _ if n < 0 => 0,   // guards are consulted in source order,
        _ if n == 0 => 1,  // so a chain of guarded wildcards is a decision list
        _ => 2,
    }
}
```

The statement form of `match` behaves identically to the expression form; both
evaluate the guard and skip the body when it is false. Three consequences are
worth relying on:

* A guard does not make its arm cover its pattern. `match n { _ if n > 100 => 1 }`
  is still non-exhaustive, so a program that reaches the end of such a match with
  no guard holding traps (see the runtime failure above) instead of taking an
  arbitrary arm's value.
* A guard does not make later arms unreachable either: the dead-arm analysis
  ignores guards, so `E::A if cond => 1, E::A => 2` is not reported as an
  `unreachable match arm`, while the unguarded duplicate `E::A => 1, E::A => 2`
  still is.
* A guard may bind and compare through nested patterns
  (`Some(Some(x)) if x > 5 => ..`) and over the payload of a user enum, and it
  may contain a nested `match` without disturbing the outer arm's lowering.
* A *range* is not a pattern form: `1..=5 => 1` is not accepted. A `..`/`..=`
  token in pattern position is only the *rest element* of a tuple or
  enum-variant pattern (see [Tuple and struct rest
  patterns](#tuple-and-struct-rest-patterns)), never a range, so `1..=5` is
  reported where `=>` was expected as `expected '=>', found ..=`; the spelling
  to use is the guarded arm shown in `grade` above,
  `n if n >= 1 && n <= 5 => 1`. If a pattern form the checker does not
  implement should ever reach it, it is reported as
  `unsupported pattern form <form>` at the pattern's span and lowered to a
  *rejected* placeholder that is never treated as a catch-all. The silent
  `return &WildPat{}` fallback at the end of `checkPattern` was removed for
  exactly that reason: it lowered an unhandled pattern to an *irrefutable*
  wildcard with no diagnostic, so such an arm matched everything and swallowed
  every following arm at run time while the dead-arm analysis counted it as a
  catch-all.

* A guard must be a `bool`. A guard is a run-time condition exactly like an
  `if` condition, so a non-`bool` guard is rejected with `E-MATCH-004` instead
  of being lowered anyway:

  ```
  error[E-MATCH-004]: match guard must be bool, got i32
  ```

  The rule is not cosmetic. Before it existed, a non-`bool` guard either
  miscompiled silently or surfaced a backend failure as if the compiler were
  broken:

  | Guard | What used to happen |
  | --- | --- |
  | `x if 42` | compiled and evaluated as false, so the arm was skipped for every value |
  | `x if "yes"` | reached `llc`, which rejected `br i1 %sval` (`'{ ptr, i64 }' but expected 'i1'`), reported as `E-CLI-004: llc: exit status 1` |
  | `x if 1.5` | emitted `br i1 1.5`, rejected by `llc` with "floating point constant invalid for type" |

Fixtures: `tests/integration/test_match_guards.kova` (every assertion in it
fails if a guard is ignored or evaluated before the bindings),
`tests/integration/test_match_guards_unmatched.kova` (all arms guarded, none
holds, so the match traps), and the two negatives
`tests/integration/test_match_guard_not_bool.kova` /
`test_match_guard_not_bool_string.kova` (an `i32` and a `&str` guard, asserting
`E-MATCH-004`; the second one is the case that used to leak an `llc` error).
`tests/integration/test_match_guard_order.kova` pins the evaluation order by
printing each guard's own tag: a guard runs once, only after its pattern
matched, in arm order, and reads the binding an or-pattern alternative wrote.
The acceptance program `tests/acceptance/ergonomics_match_guards.kova` runs the
whole surface end to end, including a guarded arm with an unguarded fallback for
the same variant and one arm covering two variants.

### Tuple and struct rest patterns

A tuple pattern may name only the elements it needs and let a `..` stand for the
rest. The rest element binds nothing; it is the pattern's way of saying "and the
elements I did not name":

```kova
fn main() {
    let t = (10, 20, 30)
    match t { (first, ..) => println(first) }   // 10
    match t { (.., last) => println(last) }     // 30
    match t { (a, .., c) => println(a + c) }    // 40
    match t { (..) => println(999) }            // 999
}
```

The rest may sit at the head, the tail, or between named elements, and a pattern
may contain at most one. Each *named* element binds the field it names: an
element written before the rest binds the leading fields by position, and an
element written after the rest binds a trailing field, counted from the end (the
first element after the rest binds the last field, the next the second-to-last,
and so on). With `n` elements written and the rest at index `r` — the number of
elements written before it — the element at index `i < r` binds field `i`, and
the element at index `i >= r` binds field `nFields - (n - i)`:

```kova
fn main() {
    let t = (1, 2, 3, 4)
    match t { (a, .., d) => { println(a); println(d); } }   // 1 then 4
}
```

Nested patterns rest independently, and the rest is *refutable-free*: it tests
nothing, so an all-irrefutable tuple pattern (`(a, ..)`, `(..)`, `(a, _, ..)`)
counts as a catch-all for the exhaustiveness pass, while a refutable element
still tests its field (`(0, ..)` must not match `(1, 2)`):

```kova
fn main() {
    let n = ((1, 2), 3)
    match n { ((a, ..), rest) => { println(a); println(rest); } }  // 1 then 3
}
```

The same spelling is accepted in an enum tuple-variant payload pattern, where the
rest stands for the payload fields the pattern does not name:

```kova
enum Shape { Point, Rect(i32, i32), Tri(i32, i32, i32) }

fn main() {
    let r = Shape::Rect(7, 8)
    match r { Shape::Rect(w, ..) => println(w), _ => println(0) }       // 7
    match r { Shape::Rect(.., h) => println(h), _ => println(0) }       // 8
    let t = Shape::Tri(1, 2, 3)
    match t { Shape::Tri(a, .., c) => println(a + c), _ => println(0) } // 4
}
```

A payload pattern that names only one variant is still a partial pattern, so such
a match needs a catch-all (`_`) arm exactly as an exhaustive `match` always does.

A struct pattern shares the `..`: `P { a, .. }` names the fields it needs and
lets `..` stand for the ones it does not. Each named field binds its own value,
a refutable field still tests that field, and a pattern that names only some
fields *without* `..` is rejected:

```kova
struct P { a: i32, b: i32, c: i32 }

fn main() {
    let p = P { a: 10, b: 20, c: 30 }
    match p { P { a, .. } => println(a) }            // 10
    match p { P { b: only, .. } => println(only) }   // 20
    match p { P { a: 0, .. } => println(100), P { a: v, .. } => println(v) }  // 10
}
```

`..` outside a tuple or enum-variant pattern has no elements to stand for, so it
is rejected at its own span with the spelling that works; a second `..` in one
pattern is rejected too; and a tuple pattern that spells fewer elements than the
scrutinee has, *without* a `..`, is an error because it would have to invent the
elements it does not name:

```
error: `..` rest pattern is only allowed inside a tuple or enum-variant pattern, e.g. `(first, ..)`
error: a tuple pattern may contain at most one `..` rest element
error: tuple pattern binds 2 element(s), but the scrutinee is a 3-tuple (use `..` to ignore the tail)
error: struct pattern P binds 1 field(s), but P has 2 (use `..` to ignore the rest)
```

Reference fixtures: `tests/integration/test_tuple_pattern_rest.kova` (every rest
position, a nested `((a, ..), rest)`, a refutable element, a reference receiver
and a rest inside a struct field pattern), `test_struct_pattern_rest.kova` and
`test_enum_payload_rest.kova` (positive); `test_tuple_pattern_arity.kova`,
`test_tuple_pattern_rest_outside.kova` and `test_struct_pattern_missing_field.kova`
(negative). The parse and the arity / field-index rules are pinned by
`pkg/parser/parser_pattern_rest_test.go` and `pkg/sema/checker_pattern_rest_test.go`.

### Sequence patterns and or-patterns

A `match` arm may test a sequence by position and may offer alternatives. A
sequence pattern is the arm counterpart of the `let [head, ..tail] = xs` binding
form from [Destructuring and Simultaneous Assignment](#destructuring-and-simultaneous-assignment);
what a `let` had to prove statically, an arm may test at run time.

**A sequence pattern tests the length.** A rest-less pattern binds exactly the
elements it writes, so it matches only a sequence of that length; a pattern with
a `..` binds at least its written elements and lets the rest stand for the
remainder:

| Pattern | Matches |
| --- | --- |
| `[a, b]` | exactly two elements |
| `[a, b, ..rest]` | two or more; `rest` is the `&[T]` view of the rest |
| `[.., last]` | one or more; `last` is the final element |
| `[a, ..mid, c]` | two or more; `mid` is the view between them |

The `..name` rest is a **borrowed view** of the scrutinee's own storage, exactly
as in the `let` form: nothing is copied or allocated, and the view's length is
the scrutinee's length minus the elements the pattern names.

Whether the length can be known at compile time decides how the pattern is
compiled, and that difference is visible to the programmer:

| Scrutinee | Length | Consequence |
| --- | --- | --- |
| `[T; N]` | compile time | the arity is checked against `N`; a rest-less pattern of another arity is `error[E-UNPACK-ARITY]` naming both lengths, because the arm could never match |
| `&[T]`, `Vec[T]`, `String`/`&str` | run time | any arity is a legal test; a sequence of the wrong length simply falls through to the next arm |

The run-time case is also why a failed pattern can never read past its sequence:
the length comparison is emitted as a branch, and the element loads and their
sub-pattern tests live in the block that branch jumps to, so a one-element slice
is never asked for its second element. When every written element is just a
binding, no element is loaded at all - the length comparison is the whole test.

**Elements may themselves be refutable.** `[0, y, ..]` matches only a sequence
whose first element is `0`, and the second arm below is not reached by a value
whose second element is not `0`:

```kova
fn classify(xs: &[i32]) -> i32 {
    return match xs {
        [a, b, c, ..rest] => a * 10000 + b * 100 + c + len(rest) as i32,
        [a, b, ..rest] => a * 100 + b + len(rest) as i32,
        [only] => only,
        _ => -1,
    }
}
```

**An or-pattern matches when any alternative does.** Every alternative binds the
*same names*, because the arm body has one variable set: whichever alternative
matched is the one that writes it. Alternatives that bind different names are
`error[E-PAT-OR]`, which names both sets.

The wildcard `_` binds nothing, at any depth, so it agrees with any other
alternative that also binds nothing: `None | Some(_)` is one arm covering the
whole of `Option<T>`, and so is `(0, _) | (_, 0)`. What does not agree is a
wildcard on one side and a name on the other - `None | Some(x)` binds `x` for
the second alternative only, so the body has no single value to read and the arm
is `E-PAT-OR`. Writing `_` where a name is wanted is therefore not a way to
silence the check, and the check is not a way to forbid the wildcard: `_` used
to reach it as an ordinary binding *named* `_`, which made the natural spelling
above a compile error.

```kova
struct Reply {
    status: i32,
    body: i32,
}

fn main() {
    let items = [10, 20, 30]

    // An array's length is a compile-time fact: the arm is chosen by it.
    match items { [a, b, c] => println(a + b + c), _ => println(-1) }                 // 60
    match items { [first, ..rest] => println(first + len(rest) as i32), _ => println(-1) }  // 12

    // A slice's length is a run-time value: the pattern *is* the test.
    println(classify(items[..]))      // 102030
    println(classify(items[..2]))     // 1020

    // The binding comes from whichever alternative matched.
    let p = (0, 5)
    println(match p { (0, y) | (y, 0) => y, _ => -1 })   // 5

    // A shorthand field inside an alternative reads that alternative's value.
    let early = Reply { status: 200, body: 42 }
    println(match early {
        Reply { status: 500, body } | Reply { status: 200, body } => body,
        _ => -1,
    })                                                   // 42
}
```

Fixtures: `tests/integration/test_match_sequence_patterns.kova` (arrays, slices
and a `Vec`; rest at the front, in the middle and at the end; a refutable
element; a sequence of tuples) and `test_match_or_patterns.kova` (a binding taken
from either alternative, a shorthand field inside an alternative, three
alternatives, an or-pattern nested in a sequence element, and an or-pattern that
matches nothing and falls through), and `test_match_or_wildcards.kova` (a
wildcard alternative at every depth: an `Option`, a tuple, a variant payload,
and a `let _`, none of which bind a name); negatives
`test_match_sequence_arity.kova`
(`E-UNPACK-ARITY`) and `test_match_or_divergent_bindings.kova` (`E-PAT-OR`, one
error with no cascade). The acceptance program
`tests/acceptance/ergonomics_structural_pattern_matching.kova` runs the whole
surface end to end.

### `if let` and `while let`

Matching a single variant used to need a whole `match` with a wildcard arm.
`if let` and `while let` are the short spellings, and they are exactly that:
sugar over the `match` and the loop they stand for, so the pattern rules, the
guards and the lowering are the matcher's own.

```kova
fn main() {
    let some: Option<i32> = Some(7)
    let none: Option<i32> = None

    // The success branch runs; the else runs on failure.
    if let Some(v) = some {
        println(v)                                       // 7
    } else {
        println(-1)
    }

    // A guard is part of the pattern's test.
    if let Some(v) = some if v > 5 {
        println(v * 10)                                  // 70
    } else {
        println(-1)
    }

    // In value position both branches deliver the value.
    let picked = if let Some(x) = some { x + 1 } else { 0 }
    println(picked)                                      // 8
    println(if let Some(x) = none { x } else { -7 })      // -7
}
```

`if let pattern = scrutinee [if guard] { .. } [else ..]` evaluates the scrutinee
**once**, tests the pattern, and runs the success block with the bindings the
pattern made. Those bindings are scoped to that block: the `else` cannot see
them, and neither can the statement after the `if let`.

| Form | Meaning |
| --- | --- |
| `if let Some(v) = o { .. }` | run the block when `o` is `Some` |
| `if let Some(v) = o if v > 0 { .. }` | ... and the guard holds |
| `if let Some(v) = o { .. } else { .. }` | the `else` runs when the pattern or the guard fails |
| `if let .. { .. } else if let .. { .. } else { .. }` | a chain, mixing both spellings |
| `let x = if let .. { .. } else { .. }` | a value: both branches are required, as for `if` |

Every pattern the matcher accepts works here — enum payloads, `Option`/`Result`,
structs, tuples, sequences, literals and `_` — because the pattern *is* a match
arm's pattern. The diagnostics are the matcher's too: a wrong-shaped pattern is
`error[E-CALL-053]`/`error[E-PAT-*]`, and a non-`bool` guard is
`error[E-MATCH-004]`. One warning
is new here: an `else` that a pattern which cannot fail makes dead is
`warning[W-LET-EXHAUST]`, reported at the `else` — the thing a reader can change.
It is a statement about the *pattern*, not about the scrutinee's type:
`if let x = 5 { .. } else { .. }` and `if let S { v } = s { .. } else { .. }` warn
exactly as the `Option` spelling does, because the sugar's `_` arm has nothing
left to match whatever the scrutinee is. A pattern that *can* fail — a literal, a
variant, a struct field tested against a literal, or any binding behind a guard —
leaves the `else` reachable and is silent. A sequence pattern is the one shape the
pass does not call total: `[a, ..rest]` needs at least one element, so an `else`
after it is not reported.

`while let` repeats until the pattern fails:

```kova
fn next(xs: &[i32], i: i32) -> Option<i32> {
    if i < len(xs) as i32 {
        return Some(xs[i as usize])
    }
    return None
}

fn main() {
    let xs = [10, 20, 30]
    let mut i = 0
    let mut total = 0
    while let Some(x) = next(xs[..], i) {
        total = total + x
        i = i + 1
    }
    println(total)      // 60
    println(i)          // 3
}
```

The scrutinee sits *inside* the loop, so it is evaluated once per iteration:
that is what makes `while let` a drain rather than an infinite test of the first
value. A guard on a `while let` belongs to the condition, not to the body — the
loop stops at the first value the guard rejects, exactly as it stops at the first
value the pattern rejects:

```kova
fn next(xs: &[i32], i: i32) -> Option<i32> {
    if i < len(xs) as i32 {
        return Some(xs[i as usize])
    }
    return None
}

fn main() {
    let xs = [10, 20, 30]
    let mut i = 0
    let mut kept = 0
    // The `20` fails the guard, so the loop ends there: it is not skipped.
    while let Some(x) = next(xs[..], i) if x < 20 {
        kept = kept + x
        i = i + 1
    }
    println(kept)       // 10, not 40
    println(i)          // 1
}
```

`break` and `continue` in the body still address the loop, so an early exit is
one statement. Like `while`, the `while let` loop has no value: `let v = while
let ..` is `error[E-EXPR-EMPTY]`, because a loop that may run zero times has
nothing to deliver.

Fixtures: `tests/integration/test_if_let.kova` (`Option`, `Result`, an enum
payload, a struct field, a tuple and a sequence pattern; a guard that accepts one
value and rejects another; an `else if let` chain; an `if let` in value position,
in a nested block and as a match arm's value) and `test_while_let.kova` (a slice
drained through a call, a guard that stops the loop, `break`/`continue` in the
body, `Option<(i32, i32)>` and `Result`-driven loops, a loop that never runs);
negatives `test_if_let_binding_scope.kova` (`E-TYPE-035`: the binding does not
escape), `test_if_let_guard_not_bool.kova` (`E-MATCH-004`) and
`test_if_let_pattern_mismatch.kova` (`E-CALL-053`); the warning fixtures
`test_if_let_else_unreachable.kova` and `test_if_let_else_unreachable_scalar.kova`
(`W-LET-EXHAUST`, the second over a non-enumerable scrutinee). The shape of the
desugaring is pinned by `pkg/parser/parser_if_let_test.go` and the checker's half
by `pkg/sema/checker_if_let_test.go`. The acceptance program
`tests/acceptance/ergonomics_if_let_and_while_let.kova` runs the whole surface
end to end.

### User-defined error conversion

The `?` operator returns early with the enclosing function's error type. When
the inner `Result`'s error type differs, the error is converted before being
returned. Two conversions exist, applied in this order:

1. **Built-in coercions** — `&str` → `String`, including the same rebuild
   inside a nested `Result`/`Option` payload.
2. **A declared `From` impl** — the conversion is a function the program writes,
   and it is *that* function the compiler calls. The trait ships in
   `std::convert`, so a program imports it instead of re-declaring it:

```kova
use std::convert::From

struct ParseErr { code: i32 }
struct AppErr   { code: i32 }

impl From<ParseErr> for AppErr {
    fn from(v: ParseErr) -> Self { return AppErr { code: v.code + 1000 } }
}

fn parse(spec: i32) -> Result<i32, ParseErr> { /* … Err(ParseErr { … }) … */ }

// `?` converts ParseErr -> AppErr here; the caller of `double` sees AppErr
// with the converted code, never the original ParseErr.
fn double(spec: i32) -> Result<i32, AppErr> {
    let first: i32 = parse(spec)?
    return Ok(first * 2)
}
```

One source error type may convert into several **targets**; each `?` site
selects the conversion matching its own function's declared error type
(`tests/acceptance/program4_error_conversion_multi/`).

`use std::convert::From` is all a program needs: the trait is
`pub trait From[T] { fn from(v: T) -> Self; }`, declared in
`std/convert.kova` and documented in chapter 10. Importing it does **not** make
any pair convertible — the `impl` still decides which failure becomes which, and
a pair without one is still `E-CONV-002`. Declaring the trait in the program
keeps working exactly as before, because the checker recognises it by name and
by the `from` method; that is the spelling the older programs and
`program4_error_conversion` use. `program4_error_conversion_std` and
`test_from_std_conversion` are the imported version end to end.

| Program | Diagnostic |
| --- | --- |
| no usable conversion | ``? operator error type IoErr does not match the enclosing function's error type AppErr and no `impl From<IoErr> for AppErr` conversion is declared`` |
| `fn from` parameter is not the impl's source type | `` `from` takes i32, but this impl declares `From<ParseErr>` `` |
| an `impl From<X> for Y` whose `From` trait is not declared in the program | ``the `From` trait is not declared, so `impl From<IoErr> for AppErr` cannot be used as an error conversion`` — reported at the impl's trait reference, with a note naming the declaration to add |
| an `impl` of a trait that is not declared anywhere (e.g. `impl NopeTrait for C { .. }`) | ``unknown trait `NopeTrait`: no trait named `NopeTrait` is declared in this program`` |
| an `impl` whose trait name resolves to a non-trait (`impl NotATrait for C` where `NotATrait` is a struct) | ``` `NotATrait` is not a trait, so `impl NotATrait for C` cannot be checked ``` |
| a second `impl From` for the same source → target pair (duplicate impl) | ``conflicting implementations of trait `From<IoErr>` for type `AppErr``` — reported at the duplicate declaration, with a note pointing at the first impl |
| a second `impl` of any trait for the same type (e.g. `impl Drawable for Circle` twice) | ``conflicting implementations of trait `Drawable` for type `Circle``` |
| a generic `impl[T] From[..] for X` whose `from` does not take the type the impl converts from | ``` `from` takes i32, but this impl declares `From<T>` ``` — reported at the impl's `from` parameter, even if no `?` operator uses the impl |
| a generic `impl[T] From[T] for X` whose `from` does not return `X` | ``` `from` must return the implementing type `AppErr`, but it returns i32 ``` |
| a generic `impl[T] From[T] for X` whose *implementing* type is itself generic (`impl[T] From<T> for Wrap[T]`) | **supported**: the conversion is instantiated for the concrete source type, and its monomorphised `from` returns the substituted owner (`Wrap$i32`), so `?` into `Result<i32, Wrap[i32]>` calls it and `err.value` prints the converted payload (`tests/integration/test_from_generic_owner`) |
| a generic `impl[T] From[i32] for Wrap[T]` whose `T` only appears in the target (not derivable from the source type) | ``? operator error type i32 does not match the enclosing function's error type Wrap and no `impl From<i32> for Wrap` conversion is declared`` — reported at the `?` site |

When several conversions apply to one `?` site the program is **rejected**, never
resolved by picking one: ``? operator error conversion from IoErr to AppErr
is ambiguous: 2 `impl From` conversions match`` (`E-CONV-001`), reported at the
`?` operator and naming both types and the number of matching impls
(`tests/integration/test_from_ambiguous_xmod`,
`pkg/sema/checker_from_ambiguity_test.go`). The two impls there live in
different modules, which is why the ambiguity is reachable at all: two impls of
one trait for one type declared in the *same* module are rejected earlier, at the
second impl (`E-NAME-002`). A concrete `impl From[X] for Y` and a generic
`impl[T] From[T] for Y` are **not** ambiguous — the directly declared impl is
selected, the generic one is not consulted, and the rule is pinned rather than
left to registry order (`TestFromConversionConcreteImplWinsOverGeneric`). When
the inner and outer error types are the same type, no conversion is selected at
all: the lowered `TryExpr` carries no `Conv`, so the value is propagated
untouched even if the program happens to declare `impl From[E] for E`
(`TestFromConversionNotSelectedForIdenticalTypes`).

PRD p1-06 section 12 names these diagnostics symbolically
(`E-FROM-MISSING`, `E-FROM-AMBIG`, `E-FROM-DUP`, `E-FROM-SIG`, `E-TRY-TYPE`);
the shipped registry keeps the established per-area spelling instead — a missing
conversion is `E-CONV-002`, ambiguity `E-CONV-001`, the malformed-`from`
signature cases `E-CONV-003` … `E-CONV-013`, a duplicate impl `E-NAME-002` (the
same conflicting-impl check every trait impl goes through), and `?` on a
non-`Result` / in a function that does not return `Result` are `E-TYPE-002` /
`E-TYPE-003`. The code is part of the contract — every negative test above asserts
the code, not just the message.

> **Constraints.** The `From` trait must be declared in the program (or imported)
> for an impl to register. `impl From<IoErr> for AppErr` in a program that never
> declares `trait From[T] { fn from(v: T) -> Self; }` is rejected **at the impl**
> with ``the `From` trait is not declared, so `impl From<IoErr> for AppErr` cannot
> be used as an error conversion`` plus a note naming the declaration to add
> (`tests/integration/test_from_trait_not_declared`); it is no longer accepted
> silently and then blamed on a `?` site that "declares no `impl From` conversion".
> The same check rejects an impl of a trait that does not exist at all
> (``unknown trait `NopeTrait` …``) and an impl whose trait name is not a trait.
> An impl may also be written *before* the `trait` it implements: once every
> module is resolved, each impl's trait reference is re-linked, so
> `impl Shape for Circle` above `trait Shape { .. }` still works with `dyn Shape`
> (`tests/integration/test_impl_trait_declared_later`). A trait may be implemented
> for a given type only once: a second `impl` (same trait, same type arguments) is
> rejected at its declaration with ``conflicting implementations of trait `T` for
> type `U```, rather than being silently registered until codegen emits a duplicate
> symbol. A generic `impl[T] From[T] for X` **is** selected at a `?` site: the
> impl is instantiated (monomorphised) for the concrete source type each `?`
> operator actually sees, so `impl[T] From[T] for AppErr { fn from(v: T) -> Self }`
> converts an `i32` error, a struct error and every other source type, each with
> its own monomorphised `from` (`tests/integration/test_from_generic`, plus
> `pkg/sema/checker_from_generic_test.go`). The source pattern may be composite
> (`impl[T] From<Vec[T]> for X`) as long as every type parameter of the impl is
> determined by the source type; `impl[T] From<i32> for Wrap[T]`, whose `T` only
> appears in the target, cannot be instantiated and is reported as a missing
> conversion instead. A generic *implementing* type is instantiated like any
> other generic impl: `impl[T] From<T> for Wrap[T]` produces the monomorphised
> owner `Wrap$i32`, because monomorphization substitutes the owner in a
> method's declared `Self` return type (the same substitution that makes
> `impl[T] Wrap[T] { fn dup(self) -> Self }` return `Wrap<i32>` instead of
> emitting a `define {void}` that llc rejects with "void type only allowed for
> function results"). `?` into `Result<i32, Wrap[i32]>` therefore calls the
> instantiated conversion and the converted payload reaches the caller
> (`tests/integration/test_from_generic_owner`,
> `tests/integration/test_generic_method_self_return`,
> `pkg/sema/checker_from_generic_test.go`, `pkg/e2e/e2e_from_test.go`). The `from` signature is validated against the impl's own
> declaration - it must take the type the impl converts from and return the
> implementing type - and a directly declared `impl From<X> for Y` for the exact
> pair always wins over a generic impl that would also apply. Converting several
> *different* source types into one
> *same* target type **is** supported: each impl method's LLVM symbol carries the
> implemented trait's type arguments (`AppErr_from_From_IoErr_` vs
> `AppErr_from_From_ParseErr_`), so the two conversions no longer collapse into a
> single mangled name, and each `?` site calls the conversion matching its inner
> error type (`tests/integration/test_from_two_sources`). The vtable for a
> (trait, concrete type) pair is emitted once, keeping the module valid.
> A *static* call through a method that several impls of one trait for one owner
> type provide (`C::conv(x)` with both `impl Conv<A> for C` and
> `impl Conv<B> for C`) is dispatched by the argument types, exactly like the `?`
> operator's `From` conversion: `C::conv(A{x: 10})` calls the `Conv<A>` impl and
> `C::conv(B{x: 10})` calls the `Conv<B>` impl, instead of the last-registered
> impl silently winning (`tests/integration/test_static_overload_dispatch`,
> `test_static_overload_xmod` for a call across modules). A single candidate is
> called directly, and an **inherent (non-trait) method of a given name on the
> owner takes priority over a trait-impl method of the same name**, matching
> Rust: with both `impl C { fn conv(v: A) -> i32 }` and
> `impl Conv[A] for C { fn conv(v: A) -> i32 }`, `C::conv(A { x: 10 })` runs the
> inherent method regardless of declaration order, instead of being rejected as
> ambiguous (the two impls are registered under the same `C::conv` key, and
> `Symbols.Functions["C::conv"]` holds whichever was declared last, so the
> inherent method is selected explicitly, not by registration order). Ordinary
> `Owner::method` calls whose name is unique are unaffected
> (`tests/integration/test_static_overload_inherent`,
> `tests/integration/test_from_two_sources`,
> `pkg/sema/checker_static_overload_test.go`). When the argument types do not
> select exactly one candidate the call is rejected at type-check time with a
> source-spanned `error: ambiguous call to C::conv: 2 impl methods accept the
> argument types (...); the arguments do not select one`
> (`tests/integration/test_static_overload_ambiguous`) or
> `error: no impl method C::conv matches the argument types (i32)`
> (`tests/integration/test_static_overload_no_match`), rather than compiling
> against an arbitrary impl. Every candidate in those lists is labelled with the
> implementing trait and its type arguments - `C::conv(A) [Conv[A]]` versus
> `C::conv(A) [Conv[B]]`, or `[inherent]` for an inherent impl method - so two
> impls that differ *only* in the trait's type arguments (whose declared
> parameter types render identically) can still be told apart; a duplicate
> (trait, owner) pair is rejected as a conflicting impl, so the label names
> exactly one impl each.

A method of an impl can build its owner with the `Self { field: value }`
spelling: the parser recognises the `Self` keyword followed by a literal brace
and the checker resolves the literal's path to the impl's owner, so
`return Self { v: self.v }` is the ordinary way to write
`return Wrapper[T] { v: self.v }` and it monomorphises identically
(`tests/integration/test_self_struct_literal`, which also covers an empty
owner and two instantiations of one generic owner). `Self` followed by anything
other than a literal brace still parses as an identifier (a bare `Self`, and
`Self` in a *type* position such as `-> Self` or `let x: Self`, behave exactly
as before), and outside an impl block there is no owner to resolve to, so the
literal is rejected with `` `Self { .. }` is only valid inside an impl block ``
instead of the misleading `unknown type Self`
(`tests/integration/test_self_literal_outside_impl`). The turbofish spelling
`Self[T] { .. }` is not accepted - `Self` already denotes the concrete owner.

The same `Self` keyword also heads a qualified path in expression position:
`Self::make()` (and `Self::make(v)`, `Self::make[i32](v)`, or `Self::assoc` used
as a value) parses as an ordinary path whose literal head segment `Self` the
checker rewrites to the current impl owner (`checker.selfQualifiedPath`), so it
reaches exactly the same `Owner::assoc` symbol as the explicit `Owner::assoc()`
spelling - for a plain and a generic owner (the *declaration* name is used, so
the associated function is found and monomorphised as usual) and inside a
trait-impl method (where the owner is the implementing type, not the trait).
Outside an impl there is no owner to rewrite to, so the path is left alone and
rejected by the ordinary resolver instead of `expected expression, found ::`
(`tests/integration/test_self_assoc_path` asserts the printed values;
`pkg/parser/parser_self_path_test.go` pins the parse and
`pkg/sema/checker_self_path_test.go` the resolution plus the negative case).
The turbofish, if any, belongs to the associated function after the segments
(`Self::make[i32](v)`); a `Self[i32]::assoc` spelling is not accepted.

### `try`, `catch`, and `finally`

`?` is the right tool when every failure in a function has the same destination.
It is the wrong tool when several fallible steps share *one* recovery path,
because each one then needs its own `match` to say the same thing. `try` groups
them:

```kova
struct ParseError {
    code: i32,
}

fn read(path: str) -> Result<i32, ParseError> {
    if len(path) == 0 {
        return Err(ParseError { code: 1 })
    }
    return Ok(30)
}

fn load(n: i32) -> Result<i32, ParseError> {
    if n < 0 {
        return Err(ParseError { code: 2 })
    }
    return Ok(n)
}

fn run() -> i32 {
    let v = try {
        let a: i32 = read("config")?
        let b: i32 = load(a)?
        b
    } catch e: ParseError {
        e.code * 100
    } finally {
        println("cleanup")
    }
    return v
}
```

`run()` prints `cleanup` and then `30`: `read` succeeds with `30`, `load`
succeeds with `30`, and `b` (the block's trailing expression) is the value of the
whole `try`. Had `read` failed, the `catch` would run instead and its value would
become the `try`'s value.

**This is not an exception mechanism.** Kova errors are ordinary values with no
run-time type tag, so nothing compares an error against a clause's type at run
time. It does not need to: a `?` site's error type is known when the body is
checked, so the compiler picks the clause that site transfers to and emits a
branch to it. There is no `setjmp`, no `longjmp` and no exception table, and no
allocation on the success path. One consequence is worth knowing: because the
`?` transfers to a clause rather than out of the function, a handled `?` is legal
in a function that does not itself return `Result`.

#### The forms

| Form | Meaning |
| --- | --- |
| `try { … } catch e: E { … }` | the body's value, or the catch block's when the body fails with `E` |
| `try { … } catch _: E { … }` | the same, without naming the error — `_` is a discard, not a variable |
| `try { … } catch a: E1 { … } catch b: E2 { … }` | clauses are tried **in source order**; each `?` transfers to the clause matching its own error type |
| `try { … } finally { … }` | no recovery: the error still leaves the function, but cleanup always runs |
| `try { … } catch e: E { … } finally { … }` | both |
| `try { … }` | rejected — it would discard its errors rather than handle them (`E-PARSE-006`) |

A clause's type is mandatory: it is what the clause dispatches on. A `try` in
statement position discards its value; in expression position — including as a
block's trailing expression — that value is used.

#### What `finally` guarantees

`finally` runs on **every** exit from the try region, exactly once:

| Exit edge | Does `finally` run? |
| --- | --- |
| the body completes normally | yes, then the body's value is the try's value |
| the body fails and a clause handles it | yes, after the catch block's body |
| the body fails and **no clause handles it** | yes, then the error leaves the function |
| `return` from inside the body | yes, then the function returns |
| `break` / `continue` out of the body | yes, then the loop continues |
| an error raised *inside* a catch block | yes, then the error leaves the function |

With nested regions the cleanups run innermost first, and each runs exactly once.
A `finally` therefore may not take an exit of its own: a `return`, `break` or
`continue` there would replace the result the try was delivering
(`E-TRY-FINALLY`), and neither may it yield a value that could be mistaken for
that result — `finally { println(x) }` is fine because its trailing expression is
unit, but `finally { 1 }` is not.

Catch bodies are checked *outside* their try region, so an error raised while
handling one propagates outwards rather than to a sibling clause.

#### What the error union is

A try body's **error union** is the set of error types its own `?` sites can
produce. An error a nested `try` catches never reaches the outer one, so it is
not in the outer union. That set is what makes the two "this clause can never
run" questions decidable without running anything, and it is what an unmatched
error escapes through: an error no clause names propagates to the caller, which
is why the enclosing function may still be declared `Result<_, E2>`.

#### Diagnose before you run

| Code | Reported when |
| --- | --- |
| `E-TRY-TYPE` | a clause names a type the body cannot fail with; the message names both the clause's type and the body's union |
| `E-TRY-UNREACH` | an earlier clause already catches that type |
| `E-TRY-FINALLY` | the `finally` block contains `return`/`break`/`continue`, or yields a non-unit value |
| `E-PARSE-006` | a `try` with neither a `catch` nor a `finally` |
| `W-TRY-NOERR` | the body contains no `?`, so no clause can ever run (a warning) |

`W-TRY-NOERR` always accompanies `E-TRY-TYPE`, because an empty error union means
no clause type can be in it — the warning explains why the errors are there.

### `with`: deterministic resource release

`finally` releases whatever the try block acquired, but it releases it *by hand*:
every acquire needs a matching `close` in the `finally`, and the pairing is
checked by nothing. `with` makes the pairing the compiler's job:

```kova
use std::context;

struct Session {
    id: i32,
}

impl ContextManager for Session {
    fn close(self) {
        println(f"release {self.id}")
    }
}

fn main() {
    with s = Session { id: 1 } {
        println(f"use {s.id}")
    }
    println("after")
}
```

That prints `use 1`, `release 1`, `after`: the release runs after the body and
before whatever follows the block.

What makes a type a resource is the `ContextManager` trait from
`std/context.kova`, which declares one method, `fn close(self)`. There is no
implicit `Drop`, so whether a value is a resource is stated in exactly one place
and cannot be inferred from a method that happens to be called `close`. `close`
takes `self` **by value**: releasing is the last thing that happens to the
resource inside the block, so the cleanup consumes the binding, and a second
release has nothing left to call. That is also why the binding cannot be
discarded - `with _ = ..` is rejected, because there would be nothing to release.

#### Every exit edge, exactly once

A `with` block lowers to `try { body } finally { close() }` over the `try`
machinery above, so it inherits its exit edges. The release runs when the body
ends normally, when the body returns early, when a `?` leaves the function, and
when a `break`/`continue` leaves the block - once per run, never twice:

```kova
use std::context;

struct Session {
    id: i32,
}

impl ContextManager for Session {
    fn close(self) {
        println(f"release {self.id}")
    }
}

struct Failure {
    code: i32,
}

fn risky(b: bool) -> Result<i32, Failure> {
    if b {
        return Err(Failure { code: 77 })
    }
    return Ok(7)
}

fn guarded(b: bool) -> Result<i32, Failure> {
    with s = Session { id: 7 } {
        println(f"use {s.id}")
        let v: i32 = risky(b)?   // this `?` leaves the function...
        return Ok(v)             // ...and this `return` does too
    }
    return Ok(0)                 // both edges release first
}

fn main() {
    match guarded(true) {
        Ok(v) => println(f"ok {v}"),
        Err(e) => println(f"err {e.code}"),
    }
    match guarded(false) {
        Ok(v) => println(f"ok {v}"),
        Err(e) => println(f"err {e.code}"),
    }
}
```

Because the cleanup is the same branch-based `finally`, a `with` block uses **no
stack unwinding and no heap allocation**: there is no guard object, and the
resource lives in a stack slot. `close` is resolved statically for a known
resource type, so the call is direct - the vtable is not read.

#### Order, nesting, and forms

| Form | Meaning |
| --- | --- |
| `with s = e { .. }` | one resource; `e` is evaluated once |
| `with a = e1, b = e2 { .. }` | several resources, released right to left (`b` then `a`) |
| `with mut s = e { .. }` | the binding may be reassigned inside the block |
| nested `with` blocks | the inner resource is released first |

Release order is the reverse of acquisition order, because a resource's cleanup
must run after everything that could still use it: a `with` holding a lock and a
file releases the file before the lock, and an inner block releases before the
block that encloses it. The body is a new scope, so no binding outlives it, and a
resource may not escape it - returning one, or storing it into a binding declared
outside the block, is `E-WITH-ESCAPE`. The block's `close` runs when the block
ends, so an escaped reference would name a resource that had already been
released.

#### Diagnose before you run

| Code | Reported when |
| --- | --- |
| `E-WITH-TRAIT` | the resource's type does not implement `ContextManager`; the message names the `impl` to add |
| `E-WITH-ESCAPE` | the resource is returned, or stored into a binding declared outside the block |
| `E-WITH-PARSE` | a `with` with no binding at all, a dangling comma, or `_` as the binding name |
| `E-WITH-ASYNC` | `async with`, which Kova cannot honour: there is no suspending cleanup |
| `W-WITH-UNUSED` | the body never reads the binding (a warning) - holding a resource for a region without touching it is legitimate |

An unused binding is a warning rather than an error because `with lock =
mutex.lock() { .. }` is a reasonable way to hold something for a region, and the
body doing nothing with it is not a mistake. `async with` is *named* instead of
being left to the expression parser, so the diagnostic explains that the form
would promise a suspension-aware release the compiler cannot perform; use an
ordinary `with`.

One gap is worth stating plainly: `with mut` records the intent to reassign, but
the store itself is not yet rejected for a non-`mut` binding, because that check
is not enforced compiler-wide yet (it has its own follow-up). Write `with mut`
when you intend to reassign.

### `@decorator`: wrapping a function without touching its call sites

A decorator is an ordinary function whose last parameter and return type are the
same `fn` type. `@logged` above a function hands that function to `logged` and
publishes what `logged` returns under the same name:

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
fn double(x: i32) -> i32 {
    return x * 2
}

fn main() {
    println(double(21))
}
```

That prints `enter`, `leave 42`, `42`, and the call site is the one the program
would use with no decorator at all: `double(21)` still takes one `i32` and still
returns one.

The expansion is a **rewrite, not a new calling convention**. The program above
becomes two ordinary functions - `double`, whose body calls
`logged(__dec_0_double)`, and `__dec_0_double`, which is the body the author
wrote - so the resolver, the argument checker and codegen never learn
what a decorator is, and a decorated function is as ordinary as a hand-written
wrapper function. Two consequences are worth knowing:

- The decorated name is still checked against the decorator's signature. A
  decorator whose `fn` type differs from the function it wraps would change the
  public type, which is refused (`E-DEC-SIG`) instead of being allowed to alter
  what callers may pass.
- The wrapper is a closure, so it allocates its environment on the GC heap. A
  decorator that only rearranges a call pays nothing at run time; one that
  captures state (a counter, a cache key) pays one allocation per decorated
  function, not per call.

#### Order, arguments, and stacking

| Form | Meaning |
| --- | --- |
| `@logged fn f(..)` | `f` becomes `logged(<original f>)` |
| `@logged(level: 1) fn f(..)` | the decorator's own parameters are bound from the attribute's arguments, and the wrapped function is passed after them: `fn logged(level: i32, f: fn(i32) -> i32) -> fn(i32) -> i32` |
| `@a` over `@b` over `fn f` | applied **bottom-up**: `b` wraps `f` first, then `a` wraps that, so `a` is outermost |

Stacking bottom-up is the rule Python uses, and it is the one that keeps the
reading order of a stack meaningful: the decorator written nearest the function
is the one closest to the function's own behaviour, and the one written above it
sees that behaviour, not the raw function.

#### Diagnose before you run

| Code | Reported when |
| --- | --- |
| `E-DEC-UNKNOWN` | the attribute on a function names no function, builtin attribute, `@annotation` type or macro - an attribute that used to be ignored silently |
| `E-DEC-ARG` | the decorator exists and has the right shape, but an attribute argument cannot be placed at its parameter (`@logged("debug")` for `level: i32`) |
| `E-DEC-SIG` | the name resolves to something that is not a decorator (its last parameter is not a function), a decorator whose `fn` type is not the wrapped function's signature, a decorator on a **trait method** (no body to wrap), or a decorator on a struct, an enum, a `const` or a `static` |
| `E-DEC-CYCLE` | the decorations feed back into each other, directly (`@f` on `f`) or transitively (`@p` on `q`, `@q` on `p`) |

A namespaced attribute that resolves to no decorator, such as
`@Web.Route(path: "/users")`, is **not** an error: Kova has always carried such
foreign attributes through for other tooling to read, and only an unqualified
name is treated as a decorator reference. That is deliberately asymmetric - a
bare `@nope` on a function has no other reading.

#### What is not supported yet

Two limits are worth stating plainly rather than discovering:

- **A decorator on a method** is refused when its receiver type is a struct or an
  enum: the synthesized wrapper is a closure that captures the decorator, and a
  closure of that shape does not yet coerce to a `fn` value when the signature
  mentions a user-defined type, so the decoration is reported at the `@` instead
  of failing inside a decorator that is written correctly. Functions over
  scalars, `String` and `&str` work today; the underlying coercion is its own
  follow-up.
- **A decorator on a type** (`@logged struct S`) is refused for the same kind of
  reason, and for a sharper one: the pass wraps a function, and a struct has no
  body to wrap, so there is nothing to do - accepting the attribute would make
  the source claim something the compiler ignores.


---

## Traits: Impl Conformance, Object Safety, and Dispatch

A trait is a method set, `impl Trait for Type` supplies it, and `dyn Trait` is a
16-byte fat pointer `{ data, vtable }`. The vtable is built from the trait
**declaration** (`buildTraitMethodList`), in declaration order, so every
implementor of one trait agrees on slot indices by construction: a known concrete
type dispatches statically, and a trait object dispatches through one vtable load
and one indirect call. Upcasting (`dyn SubTrait` -> `dyn SuperTrait`) keeps the
data pointer and selects the super-trait vtable; an upcast between unrelated
traits is rejected instead of reinterpreted (`let y: dyn B = x` for `x: dyn A`
reports `cannot assign dyn A to dyn B`, `E-TYPE-014`).

Because the vtable comes from the declaration, an impl that does not line up with
it can leave a `null` slot or give one trait object two disagreeing types. Both
are rejected **at the impl** now, before any code is emitted (PRD p1-08 sections
13 and 16):

| Program | Diagnostic |
| --- | --- |
| an impl that omits a declared method | `` `impl Shape for Circle` does not implement `name`: the trait declares `fn name` and every declared method needs an implementation (a missing one would leave a null vtable slot) `` (`E-TRAIT-METHOD`, at the impl) |
| an impl method with a different return type | `` `Circle::area` does not match the signature trait `Shape` declares for it: the trait returns `i32`, the impl returns `String` `` (`E-TRAIT-IMPL`) |
| an impl method with a different parameter type | `` `S::scale` does not match the signature trait `Scale` declares for it: parameter 1 is `i32`, the impl declares `String` `` (`E-TRAIT-IMPL`) |
| an impl method with a different parameter count | `` `S::scale` does not match the signature trait `Scale` declares for it: the trait takes 1 parameter(s), the impl takes 0 `` (`E-TRAIT-IMPL`) |
| a trait method that declares a body | ``trait `Greeter` declares a body for `twice`: default method bodies are not dispatched yet, declare the signature (`fn twice(self, ...) -> T;`) and implement it in every impl`` (`E-TRAIT-DEFAULT`, at the declaration) |
| `dyn Trait` where the trait has a method with its own type parameters | ``trait `Mapper` is not object-safe: `fn map_it` declares its own type parameters (`T`), and a vtable slot is one fixed function pointer, so `dyn Mapper` cannot be built from it`` (`E-TRAIT-OBJECT`, at the `dyn` spelling) |

`tests/integration/test_trait_impl_missing_method`,
`test_trait_impl_bad_signature`, `test_trait_impl_default_body` and
`test_trait_object_not_safe` pin the four rejections end to end;
`test_trait_impl_dispatch` pins the accepted side (static dispatch, dynamic
dispatch through one call site, and an extra inherent-style method), and
`pkg/sema/checker_traitimpl_validate_test.go` covers the accepted shapes the
comparison must not over-reach on (`-> Self` implemented as the owner type, a
trait method with no receiver, a generic trait, an extra method).

### Receivers: `&self`, `&mut self`, and `&dyn Trait`

A method's receiver is part of its signature, and the call site has to agree with
it. There are three spellings, and each one dispatches:

```kova
struct Counter { n: i32 }

impl Counter {
    fn get(self) -> i32 { return self.n }          // by value
    fn peek(&self) -> i32 { return self.n }        // shared reference
    fn bump(&mut self) { self.n = self.n + 1 }     // mutable reference
}
```

**Lookup follows references.** `r.peek()` where `r: &Counter` finds
`Counter::peek`, and so does `rr.peek()` where `rr: &&Counter` — every reference
level is followed, exactly like the explicit `(*r).peek()` / `(**r).peek()`
spellings. Lookup inserts that same `DerefExpr`, so the type checker and the
emitter both see the shape a hand-written dereference produces.
This is what makes PRD p1-08 section 7's own example work:

```kova
fn print_area(s: &dyn Shape) {
    println(s.area())       // the fat pointer is loaded out of `s`, then dispatched
}
```

**The argument follows the declared receiver, not the receiver's own type.** A
method declared `self` takes the value; one declared `&self` / `&mut self` takes
the *address* of the receiver. The checker builds whichever the declaration
calls for (`receiverArgFor`), again as ordinary `RefExpr` / `DerefExpr` nodes.

**The inserted reference is a temporary.** It is marked `RefExpr.IsAutoRef`, so
tooling can tell it from one the program wrote, and nothing depends on the
distinction: repeated mutation through the same owner is legal -
`m.bump(); m.bump(); println(m.peek())` - and so is holding `let r = &mut m`
across both calls, because overlapping references are accepted (see
[Memory, References, and the Garbage Collector](#memory-references-and-the-garbage-collector)).

**Vtable wrappers obey the same rule.** A vtable slot is one `i8*` of data, so
the wrapper is where the two conventions meet: for a `self` receiver it loads the
struct and passes the value, for `&self` / `&mut self` it forwards the data
pointer itself as the address. Each spelling therefore behaves the same whether
the call is dispatched statically or through a `dyn Trait`.

**An associated function has no receiver.** A function declared in an `impl`
without a `self` parameter belongs to the type rather than to a value, so it is
called through the type: `Stack::new()`, `Vec::new[i32]()`. The dot spelling is
neither a call nor a field access — a type name is not a value — and is rejected
with `E-TYPE-046`, which names the member and the spelling to use (*`Vec` is a
type, not a value: `Vec.new` is not a field access - an associated item is
reached with `::`, so write `Vec::new`*); `Vec.len()` gets the parallel "is not
a method call" sentence. The associated constants of the primitive integer types
already worked this way (`i64::MAX`, [Associated
constants](#associated-constants-max--min)). A value whose name is spelled like a
type still wins, so `Vec.n` on a local named `Vec` is an ordinary field access,
not this diagnostic.

**The diagnostic names the type the program wrote.** `p.missing()` on a
`&Rect` reports ``unknown method missing on type &Rect`` (`E-CALL-116`) - the
pointee the lookup used internally is an implementation detail and blaming it
would point at a type that does not appear at the call site. A type from another
module keeps its qualifier (`&net::Socket`), because there the module *is* part
of what the reader wrote; a root-module type is printed by its bare name, since
the resolver's own prefix for that module (`.::`) spells no module at all.

This is independent of the deviation below: an *impl* may still spell the
receiver differently from its trait declaration, and both spellings now work
because each side derives its shape from the declaration it is holding.

`tests/integration/test_ref_self_receiver` pins static dispatch of all three
spellings (`3/5/15/105/5`, including `&self` on a temporary and `&self`
returning an aggregate), `test_dyn_trait_ref_param` pins `&dyn Trait` with two
impls and both a scalar and a `String` result (`12/rect!/12/circle!/12/circle`),
`test_dyn_trait_ref_mut_self` pins `&self` and `&mut self` *through a vtable*
(`1/1/1/120/110`), and `test_ref_receiver_unknown_method` pins that following a
reference is not a licence for any reference to have any method.
`pkg/sema/checker_receiver_ref_test.go` holds the same contract at the HIR level,
and `pkg/codegen/llvm`'s `TestVtableWrapperReceiverShape` pins the wrapper's
inner call.

> **Deliberate deviations.** Four rules are looser or narrower than Rust's, each
> for a reason that is visible in this ABI:
>
> - **An impl may declare a method the trait does not.** It becomes an
>   *inherent-style* method on the owner type: reachable by static dispatch
>   (`c.diameter()`), never a vtable slot, because the vtable is built from the
>   declaration. Rust rejects it; Kova accepts it and documents that it is not
>   dynamically dispatchable.
> - **The receiver kind is not compared** (`fn area(self)` may be implemented as
>   `fn area(&self)`). Each spelling dispatches: the call site takes its shape
>   from the method's *declared* receiver type - the value for `self`, the
>   address for `&self` / `&mut self` - and the callee's signature is built from
>   the same declaration, so the two agree. (Earlier versions of this note
>   claimed the two spellings were interchangeable "because the vtable slot
>   passes the data pointer either way"; that was wrong, not just loose: the
>   call passed the receiver *by value* whatever the declaration said, so
>   `fn get(&self)` type-checked and the binary then dereferenced a field value
>   as a pointer. See "Receivers: `&self`, `&mut self`, and `&dyn Trait`".)
> - **Generic traits and generic impls skip the signature comparison.** Their
>   declared types mention a type parameter that would have to be substituted
>   first, and a half-substituted comparison would report mismatches that are not
>   there; the impl is still checked for missing methods.
> - **Object safety is enforced only for the rule that actually breaks here** - a
>   method with its own type parameters (see below). A method declaring `-> Self`
>   is *not* rejected: its vtable slot holds the impl's own function and the call
>   site gets the concrete owner back (`let e = d.dup()` prints `e.k`), so this
>   ABI dispatches it correctly even though Rust would refuse the trait object.
>
> PRD p1-08 section 12's other two names keep the established codes instead of
> new identifiers: a conflicting impl is `E-NAME-002` (the same coherence check
> every trait impl goes through, see the error-conversion section above) and an
> invalid upcast is `E-TYPE-014`.

Two internal failures were fixed alongside the checks, because both surfaced as
errors the user could not act on:

- An impl method with its **own** type parameters (`fn map_it[T](self, v: T)`)
  used to be resolved and body-checked with `T` unbound, because an impl method
  took its `IsGeneric` flag from the *impl's* generics only. Top-level functions
  already take it from their own parameters; impl methods now do too, so the
  method is checked at monomorphization time like any other generic function.
  Before this, a program that merely mentioned such a method reported
  `:0:0: error[E-TYPE-039]: unknown type T (env depth=0)` - an internal type
  error at no source location.
- The object-safety check runs where `dyn Trait` is resolved, so the report
  replaces that same `:0:0` internal error for a trait object built from an
  object-unsafe trait: one located `E-TRAIT-OBJECT` at the `dyn` spelling instead
  of an unlocated internal error.

### Generic bounds and where clauses

A generic declaration can state its constraints inline, on the parameter, or in a
`where` list after the signature. The two spellings are **one constraint**: they
are flattened into a single bound list and checked by one pass, so a bound cannot
be enforced in one spelling and ignored in the other (PRD p3-01).

```kova
trait Measured { fn weight(self) -> i32; }
trait Labelled { fn label(self) -> i32; }
struct Sample { id: i32, w: i32 }

impl Measured for Sample { fn weight(self) -> i32 { return self.w } }
impl Labelled for Sample { fn label(self) -> i32 { return self.id } }

fn weight_of[T](x: T) -> i32 where T: Measured { return x.weight() }

// the same constraint, inline: every call that compiles for one compiles for the other
fn inline_weight[T: Measured](x: T) -> i32 { return x.weight() }

// one list, several predicates, each checked on its own
fn describe[T](x: T) -> i32 where T: Measured, T: Labelled {
    return x.label() * 1000 + x.weight()
}

// `+` combines bounds inside one predicate, as it does inline
fn both[T](x: T) -> i32 where T: Measured + Labelled {
    return x.weight() + x.label()
}
```

`where` is accepted wherever a generic declaration can appear: functions,
methods, `impl` blocks, traits, structs and enums. An impl's clause constrains
its methods, so `impl[T] Measured for Crate[T] where T: Measured` is what makes
`Crate[Sample]` Measured *because* `Sample` is, and the same rule recurses
through `Crate[Crate[Sample]]`.

**Satisfaction is checked at instantiation.** Monomorphization binds the type
parameters, so it is the first point at which "does this argument implement that
trait?" has an answer; that is where each predicate is checked against the impl
registry, and each unsatisfied predicate is reported separately, at the bound:

| Program | Diagnostic |
| --- | --- |
| `fn describe[T](x: T) -> i32 where T: Named` called as `describe(5)` | ``type `i32` does not satisfy the `Named` bound on type parameter `T` of `describe` `` (`E-WHERE-BOUND`) |
| the same bound written inline (`fn describe[T: Named]`) | the same `E-WHERE-BOUND`, with the same text |
| a bound on an impl method (`impl[T] Named for Box[T] where T: Named`) instantiated with `i32` | ``type `i32` does not satisfy the `Named` bound on type parameter `T` of `name` `` (`E-WHERE-BOUND`) |
| `where U: Named` for a parameter the declaration does not have | `` `U` is not a type parameter of `fn f` `` (`E-WHERE-UNKNOWN`) |
| `where T: Thing` where `Thing` is a struct or enum, or not declared | ``the bound `Thing` on `T` in `fn f` does not name a declared trait`` (`E-WHERE-UNKNOWN`) |
| `where T: Named, T: Named` | ``duplicate where predicate `T: Named` in `fn f` `` (`E-WHERE-DUP`) |
| `fn f[T](x: T) -> i32 where T` | ``a where clause needs a bound (`T: Trait`) or a compile-time predicate (`N > 0`)`` (`E-WHERE-PARSE`) |
| `pair[i32](1, 2)` where `fn pair[A, B]` | ``generic function `pair` expects 2 type argument(s), got 1`` (`E-GENERIC-ARITY`) |
| `id[i32, i64](1)` where `fn id[A]` | ``generic function `id` expects 1 type argument(s), got 2`` (`E-GENERIC-ARITY`) |

A turbofish has to describe the declaration it names: one type argument per
type parameter and one value argument per `comptime` parameter, in declaration
order. A count that does not match is reported at the turbofish
(`E-GENERIC-ARITY`) before monomorphization runs, because too few arguments
would leave the remaining parameters unbound and surface as the internal
`E-TYPE-039: unknown type B`, while too many would be discarded without a
word. Omitting the turbofish is unaffected: inference still fills every
parameter.

The shape checks — unknown parameter, non-trait bound, duplicate predicate,
malformed clause — need nothing but the declaration, so they run once at the
declaration rather than once per call site. The satisfaction check needs the
type arguments, so it runs per instantiation.

**Supertraits stand in for their supertraits.** A `Weighed : Measured` bound is
enough to forward a parameter into a function that asks for `Measured`:
`fn scaled_weight[T](x: T) where T: Weighed { weight_of(x) + scale_of(x) }`
compiles, because a `Weighed` type is `Measured` by the supertrait chain, and
`dyn` objects satisfy the bounds of the trait they name and of its supertraits.

**Compile-time predicates are not bounds.** `where N > 0` on a
`comptime` parameter is the pre-existing comptime predicate path: it is evaluated
when the function is instantiated with a value, and reports `E-TYPE-042` when it
is false (`tests/integration/test_where_predicate`). A `where` clause may mix the
two forms, and each half is checked by the pass that can decide it.

**What is not enforced yet:**

- A bound on a **primitive** type argument is always unsatisfied, because
  `impl Trait for i32` does not register its owner: the resolver only sets
  `Impl.Owner` for a named type, so `impl Ord for i32 {}` compiles but never
  counts as evidence for `where T: Ord` at `T = i32`.
- A `where` clause on a **struct, enum or trait** declaration is validated for
  shape, but the satisfaction check is not run when the type is instantiated, so
  `struct Holder[T] where T: Measured` still accepts `Holder { item: 5 }`.

`tests/integration/test_where_clause` (one clause, a comma-separated list, and
impl-level clauses, executed), `tests/acceptance/ergonomics_where_clauses.kova`
(the same surface end to end), and the negatives
`test_where_bound_unsatisfied`, `test_where_inline_bound_unsatisfied`,
`test_where_impl_bound_unsatisfied`, `test_where_unknown_param`,
`test_where_bound_not_trait`, `test_where_duplicate` and `test_where_malformed`
pin the surface; `pkg/parser/parser_where_clause_test.go` and
`pkg/sema/checker_bounds_test.go` pin the parse and normalization rules.

---
### Associated types

A trait can name a related type and leave the concrete type to each impl
(PRD p3-02). The trait writes `type Item` (optionally with a bound, optionally
with a default); the impl writes `type Item = i32`; and any of `Self::Item`,
`I::Item` or the explicit `<I as Iterator>::Item` names it as a type:

```kova
trait Iterator {
    type Item
    fn next(&mut self) -> Option[Self::Item];
}

struct Range { cur: i32, hi: i32 }

impl Iterator for Range {
    type Item = i32
    fn next(&mut self) -> Option[Self::Item] {
        if self.cur < self.hi {
            self.cur = self.cur + 1
            return Some(self.cur)
        }
        return None
    }
}

// `I::Item` in a generic signature: not reducible until I is known
fn first_of[I: Iterator](it: &mut I) -> Option[I::Item] {
    return it.next()
}
```

**Reduction happens through the selected impl.** `Self::Item` in a trait's own
signature denotes the type *the impl being checked* binds, which is what makes
`fn next(&mut self) -> Option[Self::Item]` in the trait and
`fn next(&mut self) -> Option[i32]` in the impl the same signature. `I::Item`
where `I` is still a type parameter has no impl to select, so it stays a
symbolic projection and is substituted during monomorphization - the same point
at which a `where` bound is checked. A projection that *can* be decided (its
qualifier is a concrete declared type) and does not reduce is reported where it
is written.

| Program | Diagnostic |
| --- | --- |
| an impl that omits a declared associated type | `` `impl Iterator for Range` does not provide the associated type `Item` that trait `Iterator` declares `` (`E-ASSOC-MISSING`) |
| `type Item = i32` written twice in one impl or trait | ``duplicate associated type `Item` in `impl Iterator for Range` `` (`E-ASSOC-DUP`) |
| a binding the trait does not declare (`type Extra = i64`) | ``trait `Iterator` declares no associated type `Extra`, so `impl Iterator for Range` cannot bind it`` (`E-ASSOC-UNKNOWN`) |
| `type Item: Named` bound to a type with no `Named` impl | ``associated type `Item` of `impl Iterator for Holder` is bound to `Plain`, which does not satisfy its declared bound `Named` `` (`E-ASSOC-BOUND`) |
| `Other::Item` where no impl of a trait declaring `Item` exists | ``cannot resolve the projection `Other::Item`: no impl of any trait declaring `Item` exists for `Other` `` (`E-ASSOC-PROJECT`) |
| `let d: dyn Iterator = ..` | ``trait `Iterator` declares associated type(s) (`Item`), so `dyn Iterator` cannot name a concrete layout: use a generic parameter with the trait as a bound`` (`E-ASSOC-OBJECT`) |

**Defaults.** A trait may write `type Step = i32`. An impl that binds nothing
inherits the default; an impl that binds the name overrides it, so a default can
never win over an explicit binding.

**Trait objects.** `dyn Trait` for a trait that declares associated types is
rejected (`E-ASSOC-OBJECT`) rather than given a zero-sized payload: the object
names no concrete `Item`, so there is no layout for the fat pointer to describe.
The spelling that keeps the type is a generic parameter with the trait as a
bound, which is what both tests below use.

`tests/integration/test_assoc_types` (both spellings of the projection, a
default and a bound, executed) and
`tests/acceptance/ergonomics_associated_types.kova` (two impls binding one name
to different value streams, a generic accumulator over `I::Item`) pin the
behaviour end to end, with the negatives `test_assoc_missing`,
`test_assoc_duplicate`, `test_assoc_unknown`, `test_assoc_bound`,
`test_assoc_projection` and `test_assoc_object`; the parse rules are pinned by
`pkg/parser/parser_assoc_type_test.go` and the checks by
`pkg/sema/checker_assoc_types_test.go`.

**What is not implemented yet:** an associated type whose binding mentions the
impl's own type parameters is resolved to a symbolic projection and is not
re-reduced per instantiation of the *impl* (the concrete cases above are), and
`dyn Trait` cannot yet be written with an associated-type binding
(`dyn Iterator[Item = i32]`), which is the PRD's "trait objects with bindings"
acceptance criterion. Both are recorded in `prds/p3-02` section 21.

---
## Structured Metaprogramming: DeriveInput and TokenStream

Kova's metaprogramming API treats `DeriveInput` and `TokenStream` as
first-class, structured language types — NOT as wrappers around source-
text strings.

### TokenStream

A `TokenStream` is an ordered sequence of structured tokens. Each token
carries its `Kind` (Ident, Literal, Punct, Group, Keyword) and a source
span. TokenStreams are built programmatically via the builder API:

```kova
let ts = TokenStream::new()
ts.push_keyword("impl")
ts.push_ident("MyType")
ts.push_group(Braces, body)
return ts
```

Builder methods:
- `TokenStream::new()` — construct an empty stream
- `push_ident(name)` — push an identifier token
- `push_keyword(kw)` — push a keyword token (`fn`, `struct`, `impl`, ...)
- `push_literal(text)` — push a literal token (raw source form)
- `push_string_literal(value)` — push a string literal (auto-quoted)
- `push_int_literal(n)` — push an integer literal
- `push_punct(punct)` — push punctuation (`::`, `(`, `)`, `{`, `}`, `;`, ...)
- `push_group(delim, child)` — push a delimited group (`Braces`, `Parens`, `Brackets`)
- `push_type(ty)` — push an AST type's tokens directly (structured alternative to writing the type as a string)
- `push_stream(other)` — append all tokens of another stream
- `push_field(name, ty)` — push `name: type` (helper for struct field declarations)
- `len()`, `is_empty()` — inspection

The `Delimiter` constants are `Braces`, `Parens`, `Brackets`.

The compiler renders a TokenStream to source text via `Render()` and
re-parses it through the standard parser. Generated code thus undergoes
normal name resolution, type checking and safety validation. Macros cannot bypass the compiler's correctness checks.

### DeriveInput

A `DeriveInput` is the structured input passed to a `@derive_macro`.
It exposes the declaration's name, kind, generics, fields, variants,
visibility, and source span:

```kova
input.name        // String
input.kind        // String: "struct" or "enum"
input.generics    // Vec<String>
input.fields      // Vec<DeriveField>     (when kind == "struct")
input.variants    // Vec<DeriveVariant>   (when kind == "enum")
input.is_pub      // bool
```

Each `DeriveField` exposes:
```kova
field.name        // String
field.type        // Type (pushable via TokenStream.push_type)
field.is_pub     // bool
```

Each `DeriveVariant` exposes:
```kova
variant.name      // String
variant.fields    // Vec<DeriveField>
variant.is_unit   // bool
variant.is_tuple  // bool
```

### Defining a derive macro

```kova
@derive_macro
pub fn derive_Greet(input: DeriveInput) -> TokenStream {
    let ts = TokenStream::new()
    ts.push_keyword("impl")
    ts.push_ident(input.name)
    let body = TokenStream::new()
    body.push_keyword("fn")
    body.push_ident("greet")
    body.push_punct("(")
    body.push_ident("self")
    body.push_punct(")")
    body.push_punct("->")
    body.push_ident("str")
    let fbody = TokenStream::new()
    fbody.push_keyword("return")
    fbody.push_string_literal("hello from " + input.name)
    fbody.push_punct(";")
    body.push_group(Braces, fbody)
    ts.push_group(Braces, body)
    return ts
}

@derive(Greet)
struct User { age: i32 }

fn main() {
    let u = User { age: 30 }
    println(u.greet())
}
```

### Cross-module use

A derive macro declared `pub` in one module can be imported and used
in another:

```kova
mod macros

@derive(Greet)
struct Foo { x: i32 }

fn main() {
    let f = Foo { x: 1 }
    println(f.greet())
}
```

### String concatenation is NOT the macro API

Returning a String from a derive macro is rejected with an error.
Macros must build TokenStreams via the structured builder API:

```kova
// REJECTED — string concatenation is not the macro API.
@derive_macro
fn derive_Bad(input: DeriveInput) -> TokenStream {
    return "impl " + input.name + " { ... }"  // ERROR: must return TokenStream
}
```

### Resource limits

Macro execution is bounded:
- `MacroMaxRecursionDepth` = 64 (nested proc-macro calls)
- `MacroMaxSteps` = 100,000 (expression evaluations per invocation)
- `MacroMaxGeneratedTokens` = 1 MiB (rendered source text size)
- `MacroMaxGeneratedDecls` = 1,024 (top-level items per invocation)

Exceeding any limit raises a diagnostic; macros never crash the
compiler silently.

### Macro hygiene

Identifiers introduced by a macro body (let-bindings, closure params,
for-loop variables) are renamed with a hygiene suffix (`name__hyg<N>`)
so they cannot collide with call-site identifiers. Free variables
(references to outer-scope names) are left unchanged.

---

## Named Arguments, Default Argument Values, and Default Generic Type Arguments

Kova supports three related language features that make function and
type APIs more ergonomic: named call arguments, default parameter
values, and default generic type arguments.

### Named arguments

Call sites may supply arguments by name using `name: expr` syntax:

```kova
fn create_user(name: &str, age: i32, active: bool) -> User {
    // ...
}

let user = create_user(name: "Alice", age: 25, active: true)
let user = create_user("Alice", age: 25, active: true)  // mixed
```

Rules:
- Positional arguments must precede named arguments.
- A parameter cannot be supplied more than once (compile-time error).
- Unknown named arguments produce a compile-time error.
- Missing required arguments produce a compile-time error.
- These rules apply to a call written with no arguments at all: `f()` for
  `fn f(a: i32)` is a missing-argument error (`E-CALL-094`), not a call
  with an empty argument list, and `f(1, a: 5)` is a duplicate
  (`E-CALL-069`) rather than a silently ignored keyword.
- Named arguments are resolved statically — no runtime reflection.
- Argument expressions are evaluated in source order (positional first,
  then named in the order written). Defaults for omitted parameters are
  evaluated afterwards in parameter declaration order.
- Named arguments work with free functions, methods, associated
  functions, and generic functions.

### Default argument values

Parameters may declare a default value using `= expr`:

```kova
fn connect(host: &str, port: i32 = 8080, timeout: i32 = 5000) -> Connection {
    // ...
}

let a = connect("localhost")                          // port=8080, timeout=5000
let b = connect("localhost", 9000)                    // timeout=5000
let c = connect("localhost", timeout: 10000)          // port=8080 (default)
let d = connect(host: "example.com", timeout: 10000)   // port=8080 (default)
```

Rules:
- Parameters with defaults must appear after parameters without
  defaults in the declaration (compile-time error otherwise).
- A default must be usable at its parameter's declared type. The
  mismatch is reported where the wrong default is written, not at
  every call site that happens to omit the argument:

  ```kova
  fn f(x: i32 = "not an int") -> i32 { x }
  // error[E-CALL-120]: the default value for parameter `x` has type &str,
  //                     but the parameter has type i32
  ```

  A default that names a parameter declared before it, or a module
  constant of the enclosing module, is checked in that scope and is
  accepted.
- Default values are evaluated at the call site when the corresponding
  argument is omitted — NOT once at declaration time. Each call gets a
  fresh evaluation.
- Defaults may reference earlier parameters:

  ```kova
  fn configure(base: i32, doubled: i32 = base * 2) -> i32 {
      doubled
  }

  let result = configure(10)  // result is 20
  ```

  The reference to `base` is substituted with the actual argument
  expression supplied at the call site (e.g. `10`), so the codegen
  sees a closed-form expression like `10 * 2` and evaluates it like
  any other argument expression. The default sees the same value the
  explicit argument would have supplied.
- Defaults may NOT reference later parameters (forward references
  are not allowed).
- A default cannot yet name a constant declared in a *non-root*
  module: `const K: i32 = 5;` and `fn f(x: i32 = K)` in the same
  module file are reported as `E-TYPE-035 undefined name K`,
  because a default expression is resolved in the root module's scope
  rather than in the module that declares the function. A default in
  the root module, and a constant of the root module used by any
  module, both work.
- Defaults are NOT evaluated when an explicit argument is supplied.
- A call written with no arguments at all fills every default, and is
  bound exactly like a call that writes some: it works for a free
  function, for a method (whose receiver is not an argument), and
  across a module boundary. A parameter of that function without a
  default is still reported as missing (`E-CALL-094`).
- Default values do not change the function's external ABI. The
  caller fills in defaults at the call site; the callee receives a
  normal positional argument list.

### Default generic type arguments

Generic type parameters may declare a default type using `= Type`:

```kova
struct Container[T = i32] {
    value: T,
}

struct Entry[K, V = i32] {
    key: K,
    value: V,
}
```

Usage:
- `Container` (no args) → `Container<i32>` (default applied)
- `Container[bool]` → `Container<bool>` (default overridden)
- `Entry[bool]` → `Entry<bool, i32>` (V defaults to i32)
- `Entry[bool, String]` → `Entry<bool, String>` (V overridden)

Rules:
- Generic parameters without defaults must precede generic parameters
  with defaults (compile-time error otherwise).
- Explicit type arguments take precedence over defaults.
- Inference takes precedence over defaults: if the compiler can infer
  a type argument from context (e.g. struct-literal field types), the
  inferred type is used instead of the default.
- A default is a fallback, not a mechanism for suppressing type
  errors. If inference fails AND there is no default, the compiler
  reports a missing-type-argument error.
- Defaults are validated when the generic declaration is checked.
- Default type arguments are distinct from default function-argument
  values. They are not conflated in the AST, type checker, or docs.

### Cross-module behavior

Named arguments, defaults, and default generic type arguments work
identically across modules. A function declared with defaults in one
module can be called from another module with the same argument-
binding rules. A generic type declared with default type arguments in
one module can be referenced from another module with the same
default-application rules.

### Public API implications

Named arguments make parameter names part of the practical public API.
Renaming a parameter of a `pub` function is a breaking change for
callers that use named arguments. Default value changes are not ABI-
breaking (defaults are filled at the call site, not by the callee),
but may be behavior-breaking if callers depend on the old value.

### Diagnostics

The compiler reports actionable errors with source spans for:
- Missing required arguments
- Duplicate arguments
- Unknown named arguments
- Positional arguments following named arguments
- Required parameters following defaulted parameters (declaration error)
- Missing generic type arguments
- Required generic parameters following defaulted generic parameters

## Slicing and Ranges

A slice is a *view* of part of a sequence: `xs[1..3]` is elements 1 and 2 of
`xs`, without copying them. The same spelling works on an array, on a slice, on
a `Vec` and on a string, and a slice of a slice narrows an existing view. Reach
for it whenever the thing you want to hand on is "this part of that buffer" -
a header split off a payload, the tail of a line, a window over samples - because
the alternative is index arithmetic written by hand, which is where boundary
mistakes live.

```kova
fn total(values: &[i32]) -> i32 {
    let sum = 0
    let i = 0
    while i < len(values) {
        sum = sum + values[i]
        i = i + 1
    }
    return sum
}

fn first_word(text: &str) -> &str {
    let i = 0
    while i < len(text) {
        if text[i] == ' ' {
            return text[..i]
        }
        i = i + 1
    }
    return text[..]
}

fn main() -> i32 {
    let xs = [10, 20, 30, 40]
    println(total(xs[1..3]))     // 50: elements 1 and 2
    println(total(xs[2..]))      // 70: from 2 to the end
    println(total(xs[..2]))      // 30: from the start
    println(total(xs[0..=1]))    // 30: the inclusive spelling
    println(total(xs[..]))       // 100: the whole sequence

    let line = "header body"
    println(first_word(line))    // header
    println(line[7..])           // body

    // Every other element, through a stepped `for` domain.
    let everyOther = 0
    for i in 0..4..2 {
        everyOther = everyOther + xs[i]
    }
    println(everyOther)          // 40
    return 0
}
```

### The slice forms

A slice needs no `&`: the result *is* the borrow, so `xs[1..3]` has type
`&[i32]` while `xs` is `[i32; 4]`, and `s[1..3]` has type `&str` while `s` is a
`&str` or an owned `String`. (`&xs[1..3]` is therefore a reference *to a slice*,
exactly as `&xs[0]` is a reference to an element.)

| Form | Meaning | `[10, 20, 30, 40]` gives |
| ---- | ------- | ------------------------ |
| `xs[1..3]` | from 1, up to but not including 3 | `[20, 30]` |
| `xs[0..=2]` | inclusive: through element 2 | `[10, 20, 30]` |
| `xs[2..]` | from 2 to the sequence's own end | `[30, 40]` |
| `xs[..2]` | from its own start up to 2 | `[10, 20]` |
| `xs[..=2]` | from its own start through 2 | `[10, 20, 30]` |
| `xs[..]` | the whole sequence | `[10, 20, 30, 40]` |
| `xs[2..2]` | empty: equal bounds are legal anywhere, including `xs[4..]` at the end | `[]` |

A bound may be any integer expression, and the sequence's length is read at run
time for a `Vec` - the view covers the elements that exist, never the spare
capacity. A reference is looked through, so `r[1..3]` on a `&[i32; 4]` slices the
array the reference points at, the same one-level-per-reference rule `r[i]`
follows.

Slicing a string is a **byte** offset, like `s[i]`, and the result is a `&str`
that must still be valid UTF-8. `"héllo"[0..1]` is `"h"` and `"héllo"[3..]` is
`"llo"`, because `é` occupies bytes 1 and 2; a cut inside a code point is
rejected. Both cuts are tested - `[lo..hi]` at `lo` and `hi` - so a view can
never split a character.

### Ranges as `for` domains

The same `lo..hi` spelling is a loop domain, and it takes an optional positive
step: `for i in 0..n` walks `0, 1, …, n-1`, `0..=n` includes `n`, and
`0..10..2` walks `0, 2, 4, 6, 8`. The start, the end and the step are ordinary
runtime expressions, each evaluated once before the loop starts, and the loop
variable takes their common numeric type. A step larger than the range runs the
body once (or not at all when the range is empty), `continue` still advances the
induction variable, and `comptime for` unrolls with the same step semantics.

A step of zero would never advance and a negative step would walk away from the
bound, so a literal step must be positive - rejected at compile time - and a
computed step is guarded at run time.

### Diagnose before you run

Every slice is checked, on both ends, before the view exists: there is no
`unsafe` in Kova v1, so there is no way to ask for an unchecked slice, and no
unchecked variant to reach for. A bound that is provably wrong at compile time
is a diagnostic; a bound that is only wrong at run time panics with the file,
line and column of the slice expression, rather than reading outside the
allocation.

| Diagnostic | When |
| ---------- | ---- |
| `error[E-SLICE-BOUND]: slice bound must be an integer, but got &str` | a bound is not an integer |
| `error[E-SLICE-BOUND]: slice start -1 is negative: a slice index counts from the beginning of the sequence` | a negative literal bound: there are no negative indexes |
| `error[E-SLICE-BOUND]: slice end 9 is past the end of a sequence of length 3` | a literal bound past the end of an array or a string literal |
| `error[E-SLICE-ORDER]: slice start 2 is greater than its end 1: a slice's bounds must ascend, and an empty slice is written with equal bounds` | `xs[2..1]` |
| `error[E-SLICE-STEP]: invalid slice step 2: a slice is contiguous, so its step must be 1` | a stepped slice: a `{ i8*, i64 }` view has no stride, so only the step 1 means anything |
| `error[E-SLICE-STEP]: invalid for loop step 0: a range's step must be positive` | a literal `for` step of zero or less |
| `error[E-SLICE-UTF8]: string slice cuts through a UTF-8 code point: byte 1 (the slice start) is a continuation byte` | a literal string cut inside a character |
| ``error[E-CALL-077]: cannot slice type i32: only an array, a slice, a `Vec` and a string have a subsequence`` | the receiver has no subsequence |
| `kova: panic: slice out of range at <file>:<line>:<col>: the bounds are not a valid subsequence of the sequence` | a run-time bound outside the sequence |
| `kova: panic: string slice cuts through a UTF-8 code point at <file>:<line>:<col>: the cut is not a character boundary` | a run-time string cut inside a character |
| `kova: panic: for loop step must be positive at <file>:<line>:<col>: a step of zero or less never reaches the loop's bound` | a computed `for` step of zero or less |

A stepped slice is not a copy with a stride but a rejected spelling: the honest
way to walk every other element is the `for` step above. Working coverage lives
in `tests/integration/test_slice_python_style.kova` (every form on every
receiver kind), `test_slice_bound_*.kova` / `test_slice_order.kova` /
`test_slice_step.kova` / `test_slice_utf8_boundary.kova` /
`test_slice_non_sequence.kova` (the diagnostics), the
`test_slice_runtime_*.kova` panics, and `test_for_range_step*.kova` for the
stepped loop; `tests/acceptance/ergonomics_slicing/` runs the whole surface as
one program.

---

## Destructuring and Simultaneous Assignment

A `let` can name the parts of a value in one step, and one assignment can write
several places from one evaluation of its right-hand side. Both are desugared
into ordinary bindings and projections of a hidden temporary, so the rest of the
language applies unchanged: destructuring a non-`Copy` value moves it, a rest
element is a view, and every element the pattern reads is bounds-checked - a
fixed-size array's arity is proven when the program is compiled, and an element
of a slice or a `Vec` is read through a checked one-element slice view, so a
sequence that is too short panics instead of reading past its data.

```kova
struct Point { x: i32, y: i32 }
struct Record { id: i32, name: &str, score: i32 }

fn min_max(values: &[i32]) -> (i32, i32) {
    let lo = values[0]
    let hi = values[0]
    let i = 1
    while i < len(values) {
        if values[i] < lo {
            lo = values[i]
        }
        if values[i] > hi {
            hi = values[i]
        }
        i = i + 1
    }
    return (lo, hi)
}

fn total(values: &[i32]) -> i32 {
    let sum = 0
    let i = 0
    while i < len(values) {
        sum = sum + values[i]
        i = i + 1
    }
    return sum
}

fn main() -> i32 {
    // A call that returns several values.
    let samples = [40, 12, 99, 7]
    let (lo, hi) = min_max(samples[..])
    println(lo)                      // 7
    println(hi)                      // 99

    // A struct by field name, with `..` for the fields you do not need.
    let Record { id, score, .. } = Record { id: 7, name: "nova", score: 90 }
    println(id)                      // 7
    println(score)                   // 90

    // A sequence by position: first, the middle as a view, and last.
    let codes = [11, 22, 33, 44, 55]
    let [first, ..middle, last] = codes
    println(first)                   // 11
    println(len(middle))             // 3
    println(total(middle))           // 99
    println(last)                    // 55

    // A Vec whose length only exists at run time: same spelling, and the rest
    // is last because nothing else can be positioned.
    let mut grown: Vec<i32> = Vec::new[i32]()
    grown.push(8)
    grown.push(16)
    grown.push(32)
    let [head, ..tail] = grown
    println(head)                    // 8
    println(total(tail))             // 48

    // `_` discards a position without naming it.
    let Point { y: oy, .. } = Point { x: 3, y: 4 }
    println(oy)                      // 4

    // A swap needs no temporary of your own...
    let a = 1
    let b = 2
    (a, b) = (b, a)
    println(a * 10 + b)              // 21

    // ...and a right-hand side is one evaluation, so it may use both old values.
    let m = 10
    let n = 20
    (m, n) = (n, m + n)
    println(m)                       // 20
    println(n)                       // 30

    // Targets may be places, not only locals.
    let corner = Point { x: 0, y: 0 }
    let slots = [0, 0]
    (corner.x, slots[1]) = (100, 200)
    println(corner.x)                // 100
    println(slots[1])                // 200
    return 0
}
```

### The pattern forms

| Form | Written as | Binds |
| ---- | ---------- | ----- |
| tuple | `let (x, y) = pair`, `let (ox, oy) = coords(p)` | the tuple's fields, in order |
| struct | `let Point { x, y } = p`, `let Point { y: only, .. } = p` | the named fields, shorthand or `field: name` |
| array | `let [a, b] = xs`, `let [..head, last] = xs`, `let [a, ..mid, d] = xs`, `let [..] = xs` | elements by position, positioned exactly because the length is in the type; a `..` name binds the elements it stands for |
| slice, `Vec` | `let [head, ..tail] = xs`, `let [..] = xs` | the same by position, but the `..` rest is required: the length exists only at run time, so the rest is what the compiler can check |
| discard | `let (a, _) = pair`, `(_, only) = (1, 2)` | nothing: the value is dropped, not bound |
| nested | `let (Point { x, .. }, [_, last]) = bundle` | whatever the inner patterns name |
| simultaneous assignment | `(a, b) = (b, a)`, `[p, q, r] = [r, p, q]`, `(p.x, xs[1]) = (100, 200)` | existing places: a local, a field, an element |

A pattern may nest as deeply as the value does, and the mixed pattern above
destructures a tuple of a struct and an array in one statement.

### What the semantics guarantee

- **The right-hand side is evaluated once, before any target is written.** That
  is what makes `(a, b) = (b, a)` a swap and `(m, n) = (n, m + n)` take the old
  `m` for its second element. A function call on the right runs once, however
  many names are bound from it.
- **Arity is checked at compile time**, for a tuple against its field count and
  for an array against its length. A slice or a `Vec` has no compile-time length,
  so it must be destructured with a rest: `let [a, b] = s` cannot be proven to
  fit and is rejected, and `let [head, ..tail] = s` is the spelling the compiler
  can check. A rest that is not last needs element positions that do not exist
  until run time, so it is rejected rather than placed wrongly. The names written
  *before* a rest are still proven: each one is read as a one-element slice of the
  sequence, so a sequence that is too short panics with the pattern's span instead
  of reading past the end.
- **A struct pattern names every field it uses**, so a field you meant to keep is
  never silently dropped: write `..` for the rest.
- **One name, one binding.** A pattern (or an assignment's target list) may not
  bind the same name twice; the second binding would overwrite the first without
  a word.
- **Destructuring copies what it binds.** The original is still readable after
  `let (a, b) = pair`, whether `pair` is a tuple of scalars or a struct holding a
  `Vec`: a destructuring binding reads the representation, and nothing is
  invalidated.
- **The rest is a view, not a copy.** `[head, ..tail]` binds `tail` to a `&[T]`
  over the elements the pattern does not name - the same checked slice lowering
  [Slicing and Ranges](#slicing-and-ranges) describes, so it allocates nothing and
  reading an element of it is bounds-checked. `[a, ..mid, d]` over a
  four-element array binds the two middle elements only.
- **A `let` pattern must be irrefutable.** A literal, a range or an `enum` variant
  can fail to match, so it belongs in a `match`; `let 1 = x` is rejected.
- **`comptime let` binds one name** and does not destructure.

A statement may begin with `(` or `[`: a call or an index is not continued across
a line break, so a line that starts with a bracket after a `let` is a new
statement rather than a call of the previous line's value. A bracket on the same
line as its callee still continues the expression, including a multi-line
argument list.

### Diagnose before you run

Every rejection names the element or the field it is about.

| Diagnostic | When |
| ---------- | ---- |
| ``error[E-UNPACK-ARITY]: tuple pattern binds 2 element(s), but the value is a 3-tuple (use `..` to ignore the tail)`` | the pattern and the value disagree on arity |
| ``error[E-UNPACK-ARITY]: array pattern binds 2 element(s), but the value has 4 (use `..` to ignore the tail)`` | the same for an array whose length is known |
| `error[E-UNPACK-ARITY]: tuple pattern requires a tuple value, but this is Point` | a tuple pattern on a non-tuple |
| `error[E-UNPACK-ARITY]: a destructuring assignment needs a tuple or an array on the right, but this is i32` | `(a, b) = 3` |
| `error[E-UNPACK-FIELD]: unknown field `z` in pattern for Point` | a struct pattern names a field the struct does not have |
| ``error[E-UNPACK-FIELD]: struct pattern binds 1 of Point's 2 field(s); write `..` to ignore the rest`` | a struct pattern omits a field without `..` |
| ``error[E-UNPACK-REST]: in a slice or `Vec` pattern the `..` rest must come last, because the length is only known at run time; write `[head, ..tail]`, not `[..tail, last]` `` | a non-final rest on a slice or `Vec` |
| ``error[E-UNPACK-REST]: a slice or `Vec` pattern needs a `..` rest, because its length is only known at run time; write `[head, ..tail]` `` | a pattern over a slice or a `Vec` with no rest |
| ``error[E-UNPACK-DUP]: duplicate binding `a` in one pattern: each name may be bound once (the first binding is at 5:10)`` | one pattern binds a name twice |
| ``error[E-UNPACK-DUP]: duplicate target `a` in one destructuring assignment: each place may be written once`` | one target list writes a place twice |
| `error[E-TYPE-001]: cannot assign to this expression: a destructuring target must be a local, a field or an element` | `(1, b) = (2, 3)` |
| ``error[E-TYPE-001]: a `let` pattern must be irrefutable; a literal, enum or or-pattern can fail to match, so write it in a `match` `` | `let 1 = x` |
| ``error[E-TYPE-001]: a `comptime let` binds a single name; destructuring is not supported at compile time`` | `comptime let (a, b) = ...` |
| ``error[E-CALL-119]: unsupported pattern form `[a, b]` array pattern; it binds elements in a `let` or a destructuring assignment, and matching a sequence by position in a `match` arm is not supported`` | an array pattern in a `match` arm |
| `kova: panic: slice out of range at <file>:<line>:<col>: the bounds are not a valid subsequence of the sequence` | a sequence shorter than the names the pattern writes before its `..` (a run-time condition: `let [first, ..rest] = emptyVec`) |

Working coverage lives in `tests/integration/test_unpack_tuple.kova`,
`test_unpack_struct.kova`, `test_unpack_array_rest.kova`, `test_unpack_vec.kova`,
`test_unpack_wildcard.kova` and `test_unpack_swap.kova` (the positive forms),
`test_unpack_arity.kova`, `test_unpack_field.kova`,
`test_unpack_fields_omitted.kova`, `test_unpack_dup.kova`,
`test_unpack_rest_position.kova`, `test_unpack_target.kova`,
`test_unpack_refutable.kova`, `test_unpack_move.kova`,
`test_unpack_slice_no_rest.kova` and `test_unpack_vec_no_rest.kova` (the
diagnostics), `test_unpack_short_sequence.kova` (the run-time panic), and
`tests/acceptance/ergonomics_unpacking/` runs the whole surface as one program.

---

## Expression-Oriented Control Flow: Blocks, `if`, `match` and `for` as Values

Every control-flow construct can stand where a value is consumed. `if`/`else` and
`match` already could, and a bare block yields its last expression; a `for` in
expression position collects one element per iteration into a `Vec<T>`. The point
is that a conditional value, or a collection built from a transformation, is
written once, at the place it is needed, instead of through a temporary that each
branch or each iteration has to write:

```kova
fn main() {
    let score = 120
    let label = if score > 100 { "high" } else { "low" }
    let doubled = for x in [10, 20, 30] { x * 2 }
    println(f"{label} {len(doubled)}")
}
```

```
high 3
```

Before this, building that vector took a mutable `Vec`, a loop and a `push`
written out by hand, and a conditional value took a `let` plus an assignment in
each branch.

### The forms

| spelling | what it yields | example |
| --- | --- | --- |
| `if`/`else` | the taken branch's value, both branches unified at the declared type | `let label = if score > 100 { "high" } else { "low" }` |
| bare block | its last expression, in its own scope | `let area = { let r = 3; r * r }` |
| `match` | the matched arm's value, exhaustively | `let size = match n { 0 => 0, _ => 1 }` |
| `for` | a `Vec<T>` holding one element per iteration | `let doubled = for x in scores { x * 2 }` |
| `while` / `loop` | nothing - `E-EXPR-EMPTY` | (there is no spelling) |
| `break <expr>` | nothing - `E-EXPR-BREAK` | (there is no spelling) |

### A `for` collects where a value is consumed, and discards where it is not

The two spellings share one grammar, one checker path and one lowering; only the
node differs, and that is what decides whether the body's value is used:

```kova
// statement position: the body's value is discarded, nothing is allocated
for x in [1, 2, 3] { println(x * 2) }

// expression position: the body's value is collected, one element per iteration
let doubled = for x in [1, 2, 3] { x * 2 }
println(len(doubled))          // 3
```

The body is evaluated **exactly once per iteration** - its own trailing value is
what is pushed, so there is no second traversal and no double evaluation of a
condition or a body. That also fixes the meaning of the two jumps inside a
collecting loop:

```kova
// `continue` skips that iteration's element; `break` stops collecting.
let odd = for n in 0..6 { if n % 2 == 0 { continue } n }
println(len(odd))              // 3   (1, 3, 5)
let early = for n in 0..6 { if n == 4 { break } n }
println(len(early))            // 4   (0, 1, 2, 3)
```

A `break` carries **no** value: the value of a collecting loop is the vector it
built, so there is nowhere for a `break 99` to deliver one. That spelling used to
type-check and then drop the `99`, which read like a break-with-value while
meaning a plain `break`; it is now rejected with `E-EXPR-BREAK`.

### A loop that runs zero times collects zero elements

That is the answer to "what is the type of a loop that may run zero times?" for a
`for`: `Vec<T>`, possibly empty. There is no default to invent, and no value to
lose, so `let none = for n in 0..0 { n }` is well typed and `len(none)` is `0`.
A `while` or a `loop` is the opposite case: it has no iteration to collect from
and no length to report, so neither has an expression spelling at all
(`E-EXPR-EMPTY`, reported at the keyword).

The only `for` body that has no element type is one that yields nothing - a body
whose last statement is a `println`, say. That is rejected too (`E-EXPR-EMPTY`),
naming the two spellings that do have a meaning: end the body with the value to
collect, or write the loop as a statement.

### Any domain collects, with the iteration rules it already had

The lowering reuses the loop: an array is walked by its static length, a slice and
a `Vec` by their length word, a string by UTF-8 scalar values, and a range by its
induction variable - so every domain collects what it iterated, including the
checked bounds of slicing and the positive-step rule of a stepped range.

```kova
let squares = for i in 0..4 { i * i }              // 0, 1, 4, 9          -> len 4
let scalars = for c in "héllo" { c }               // h, é, l, l, o        -> len 5
let labels = for n in [1, 5, 9] { if n > 4 { "big" } else { "small" } }
let blocks = for n in [1, 2] { let m = n * 10; m + 1 }   // 11, 21
```

A domain that is not iterable at all is rejected (`E-CALL-079`) rather than
silently collecting nothing: a *statement* `for` over a non-iterable runs zero
times, which for a value-producing loop would be an empty vector with no
explanation.

### A trailing `for` is the block's value

Inside a block whose value is consumed - the body of another `for` expression, a
function declaring `-> Vec<T>` - a `for` in trailing position is promoted to the
block's value, exactly as a trailing `match` and a trailing `if` already were.
That is what makes a nested collection read naturally:

```kova
let rows = for i in 0..3 { for j in 0..=i { i * 10 + j } }
println(len(rows))             // 3
for row in rows { println(len(row)) }   // 1, 2, 3
```

The promotion is deliberately narrow: it applies when the block's declared value is
a `Vec<T>` or when nothing declares one but the block is already value-consuming.
`fn f() -> i32 { for i in 0..3 { println(i) } }` is therefore not re-read as a
collection that yields nothing: the `for` stays a statement, the body values it
produces are discarded, and the function simply reaches its end without a value.
Kova does not currently diagnose a function that declares a return type and never
returns - a pre-existing gap this feature neither creates nor closes (the same
program is accepted, and prints `0 1 2 0`, on the commit before it landed).

### Blocks yield their last expression

A block in expression position is consumed by construction, so a trailing `if`,
`match` or `for` inside it delivers its value even when nothing declares the
block's type:

```kova
let pick = { if 1 > 0 { 7 } else { 9 } }
println(pick)                  // 7
```

Before, such a block was typed `()`: the trailing `if` stayed a statement and its
branch value was thrown away.

### Reading a collected vector

A `for` expression's value is an ordinary `Vec<T>`, so it is read the way a `Vec`
is: `len(v)`, iterate it with `for x in v`, pass `&v` where a `&[T]` is expected,
or take a view with `v[..]` and index the view.

```kova
let counted = for i in 0..4 { i * 3 }
println(counted[..][1])        // 3
println(len(counted[..]))      // 4
```

`v[i]` on a `Vec` directly is not an accepted spelling (it reports
`cannot index type Vec<i32>`); `v[..]` is the view that is.

### Diagnose before you run

| Diagnostic | When |
| ---------- | ---- |
| ``error[E-EXPR-EMPTY]: a `while` may run zero times, so it has no value here; a `for` expression collects one element per iteration`` | `let v = while flag { ... }` (a `loop` says the same) |
| ``error[E-EXPR-EMPTY]: a `for` expression collects one value per iteration, but this body yields none; end the body with the value to collect, or write the loop as a statement`` | `let v = for x in xs { println(x) }` |
| ``error[E-EXPR-BREAK]: `break` carries no value: a `for` expression's value is what its body yields, so this value would be discarded`` | `break 99` |
| ``error[E-CALL-079]: a `for` expression needs an iterable type (an array, a slice, a `Vec` or a string), but this is i32`` | `let v = for x in 5 { x }` |
| `error[E-TYPE-023]: if/else branches have mismatched types: &str vs i32` | an `if` expression whose branches cannot be unified (the pre-existing branch diagnostic this PRD left in place) |
| `error[E-CALL-077]: cannot index type Vec<i32>` | `v[0]` on a collected vector; write `v[..][0]` |

Working coverage lives in `tests/integration/test_for_expr.kova` (arrays, ranges,
strings, an `if` body, a block body, `continue`/`break`, an empty range and a `Vec`
domain), `test_for_expr_nested.kova` (a collecting loop inside a collecting loop, a
block delivering a trailing `if`, and a `-> Vec<T>` body), and
`test_for_expr_zero_iterations.kova` (zero iterations, from a range and from an
empty `Vec`); the rejections are pinned by `test_for_expr_no_value.kova`,
`test_for_expr_loop_position.kova`, `test_for_expr_not_iterable.kova` and
`test_break_value.kova`, the emitted IR by `pkg/e2e/e2e_for_expr_test.go` (the
collect push sits in the loop body and a statement loop collects nothing), the
result types by `pkg/sema/checker_for_expr_test.go`, and the grammar by
`pkg/parser/parser_for_expr_test.go`. `tests/acceptance/ergonomics_expression_control_flow/`
runs the whole surface as one program.

Known limits, all pre-existing or intentional:

- A statement `for` over a non-iterable still runs zero times silently; only the
  value-producing spelling is required to name an iterable.
- A collected vector is allocated on the heap and grown by `kova_vec_push`; there
  is no small-size stack buffer, so a hot loop that collects pays one allocation
  and its growth steps (PRD p2-06 section 16's "prefer stack allocation for small
  loop results" is not implemented).
- `break` and `continue` carry no values, so a collecting loop has no early-exit
  value of its own other than the elements it already pushed (PRD p2-06 section 9's
  "break/continue value semantics" are answered by that rule rather than by
  break-with-value).
- `first(...)` from the PRD's proposed syntax is not implemented; nothing in Kova
  spells it, and it would need the search semantics PRD p4-03 describes.

---

## Comprehensions

A comprehension is a `for` loop that collects, written where a value is expected:
`[expr for x in iter]` is the `Vec<T>` that appending `expr` once per element
produces. The point is not new machinery - the lowering *is* the loop, with an
accumulator and a push added - it is that a map, a filter or a cross product is
stated once, in one expression, instead of in a temporary `Vec`, a `mut` binding
and a body that only pushes.

```kova
let temps = [12, 25, 31, 8, 19, 40]
let doubled = [t * 2 for t in temps]                  // map: every element
let hot = [t for t in temps if t > 25]                // filter: keep some
let grid = [[1, 2, 3], [4, 5, 6]]
let cells = [c * 10 for row in grid for c in row]     // cross product
```

### The four forms

The bracket decides the collection, so the spelling above keeps meaning what it
meant and the other three are the same expression collected differently:

| Form | Result | What one iteration does |
| ---- | ------ | ----------------------- |
| `[expr for x in iter]` | `Vec<T>` | pushes `expr` |
| `{expr for x in iter}` | `Set<T>` | inserts `expr` |
| `{key: value for x in iter}` | `HashMap<K, V>` | inserts the entry |
| `(expr for x in anArray)` | an N-tuple, N = the array's static length | writes field `i` |

The duplicate policy falls out of the collection instead of out of a rule of its
own: a set has one slot per distinct element, so `{x % 2 for x in [1, 2, 3, 4]}`
has two elements and not four, and a map keeps the last write for a repeated key,
exactly as a loop of `m.insert(k, v)` would.

```kova
let xs = [1, 2, 3, 4]
let parity = {x % 2 for x in xs}                 // Set<i32>: 0 and 1, len 2
let squares = {x: x * x for x in xs}             // HashMap<i32, i32>: 3 -> 9
let firsts = (x * 10 for x in [1, 2, 3])         // (i32, i32, i32): 10, 20, 30
println(f"{firsts.1}")                            // 20 - a field, not an index
```

A tuple's arity is part of its type, so its source has to be a length the
compiler can read - an array, whose length is in its type - and it takes exactly
one `for` clause and no filters. Two clauses are a cross product and a filter
keeps a run-time number of elements; neither has an arity a tuple type can carry,
so both are `E-CALL-079` and name the list form that does collect them. A tuple
comprehension with a filter would otherwise have to leave a field unwritten.

Nothing else differs between the four: the clauses nest the same way, a later
clause may walk what an earlier one bound, and a filter is a condition after the
clause it is written on.

The list form's result is an ordinary `Vec<T>`, element type inferred from the
value expression, so it is read the way any vector is - `len(v)`, `for x in v`,
`&v` for a `&[T]` parameter, `v[..][i]` for an element view. A set and a map are
read through `len`, `contains` and `get`; a tuple through its fields.

### Clauses and filters

A comprehension has one or more `for` clauses and, after each, zero or more `if`
filters:

```kova
let pairs = [x * 100 + y for x in [1, 2] for y in [10, 20, 30]]
// 110, 120, 130, 210, 220, 230 - six pairs, the *outer* clause varying slowest

let upper = [x * 100 + y for x in [1, 2] if x == 2 for y in [10, 20, 30] if y >= 20]
// 220, 230
```

The clauses nest left to right and their scopes nest with them, so a later clause
may walk something an earlier one bound (`for row in grid for c in row`) and a
later clause's iterable is evaluated once per element of the clause above it. A
filter belongs to the clause it follows, which is what makes the two filters above
different: the first drops a whole `x` sweep, the second drops single pairs. Two
filters on one clause are both applied, in source order.

The element variable of a clause is scoped to the comprehension - it does not
survive it, and two comprehensions may reuse the same name without sharing a
variable.

### What it walks

A comprehension walks exactly what a `for` loop walks, because it is that loop:
an array by its static length, a slice and a `Vec` by their length word, a
`&str`/`String` by UTF-8 scalar values (so `"héllo"` yields five `char`s, not six
bytes).

```kova
let xs = [1, 2, 3, 4, 5]
let mid = xs[1..4]                 // a &[i32] view: 2, 3, 4
let squares = [x * x for x in mid]                     // 4, 9, 16
let letters = [c for c in "abc"]                       // three chars
let mut v = Vec::new[i32](); v.push(7); v.push(8)
let scaled = [x * b for x in xs for b in v]            // ten products
```

### Diagnose before you run

| Diagnostic | When |
| ---------- | ---- |
| ``error[E-CALL-079]: a comprehension needs an iterable type (an array, a slice, a `Vec` or a string), but this is i32`` | `[x for x in 5]` |
| `error[E-TYPE-021]: comprehension filter must be bool, got i32` | `[x for x in xs if x]` - a filter is a condition, checked like an `if` condition |
| `error[E-TYPE-035]: undefined name a` | a clause whose pattern is not a plain identifier, e.g. `[a for (a, b) in pairs]` |
| ``error[E-CALL-079]: a tuple comprehension takes one `for` clause, ...`` | `(x for x in xs for y in xs)` - a cross product has no fixed arity |
| ``error[E-CALL-079]: a tuple comprehension cannot filter, ...`` | `(x for x in xs if x > 1)` - a filter makes the count a run-time number |
| ``error[E-CALL-079]: a tuple comprehension needs a fixed-length source ...`` | `(x for x in v)` where `v` is a `Vec` |
| `error[E-TYPE-014]: cannot assign Set<i32> to Vec<i32>` | `let v: Vec[i32] = {x for x in xs}` - the bracket decides, the destination must agree |

Working coverage: `tests/integration/test_comprehension_basic.kova` and
`test_comprehension_filter.kova` (the original forms), `test_comprehension_iterables.kova`
(an array, a `Vec`, a slice view and a string, a filter that keeps nothing, and the
same slice through a statement `for`), `test_comprehension_clauses.kova` (the cross
product, an outer filter against an inner one, two filters on one clause, nesting
over a grid, a string, a slice and a `Vec`), `test_comprehension_set.kova` (the
duplicate policy and `contains`), `test_comprehension_map.kova` (keys, values, and
the last write winning), `test_comprehension_tuple.kova` and
`test_comprehension_tuple_multi_clause.kova`/`_not_fixed`/`_filtered` (the arity
rule and the three reasons it refuses), `test_comprehension_nested_filtered.kova`
(a cross product and a filter in the brace forms) and
`test_comprehension_set_wrong_dest.kova` (the bracket against the annotation); the
rejections are also pinned by `test_comprehension_not_iterable.kova` and
`test_comprehension_filter_not_bool.kova`.
`pkg/e2e/e2e_comprehension_iterables_test.go` pins the emitted walk (the slice's
length word, the string's scalar decode, the filter's branch),
`pkg/sema/checker_comprehension_scope_test.go` pins the scoping rules, and
`pkg/sema/checker_comprehension_kinds_test.go` pins the bracket-to-type mapping and
the four refusals. `tests/acceptance/ergonomics_comprehensions.kova` runs the whole
surface as one program.

Known limits:

- **A range is not yet a comprehension source**: `[x * x for x in 0..10]` is
  rejected by the range expression's own rule ("a range expression is only
  supported as the iterable of a `for` loop"). Write the loop, or collect from the
  array the range produces.
- A set and a map comprehension collect from the same walk as the list form, so
  they share its limits; the lazy generator form belongs to PRD p3-11.
- `break`, `continue` and `return` are not rejected inside a comprehension (they
  are not reachable from the value expression, but the rule PRD p2-10 section 8
  asks for is not enforced).
- Capacity is not reserved: the accumulator starts empty and grows by
  `kova_vec_push`, so a large comprehension pays the growth steps.
- A clause binds a single identifier. A destructuring clause pattern is rejected
  (as an undefined name) rather than supported.

---

## Panic Handling

Kova implements panic as a distinct control-flow event — not an
ordinary return value and not equivalent to `Result<T, E>`.

### When to use panic vs. Result vs. Option

- **`Result<T, E>`**: expected operational failures (file not found,
  network errors, parse errors, invalid input). Use `?` to propagate.
- **`Option<T>`**: values that may be absent.
- **`panic`**: unexpected failures, violated invariants, explicit
  panics, failed assertions, invalid `unwrap` of `None`/`Err`.

A function that can panic does **not** need a `Result` return type
merely because a panic is possible.

### The `panic` function

```kova
panic("something went wrong")
panic(f"unexpected state: {state}")
```

`panic(msg) -> Never`. The `Never` type is Kova's bottom type — it
represents computations that do not return normally. `Never` unifies
with any other type in type-inference positions (if/match branches,
return values), so this type-checks:

```kova
fn get_value(valid: bool) -> i32 {
    if valid {
        42
    } else {
        panic("invalid value")
    }
}
```

### The `Never` type

`Never` is a built-in type. It can be used explicitly:

```kova
fn always_panic(msg: &str) -> Never {
    panic(msg)
}
```

`Never` has no values. It integrates with:
- Type inference: a `Never` expression in one branch of an `if`/`match`
  adopts the type of the other branch.
- Return-type checking: a function returning `Never` never returns.
- Control-flow analysis: code after an unconditional `panic` is
  unreachable; the codegen skips emitting it.

### Assertions

```kova
assert(value >= 0)
assert(value >= 0, "value must be non-negative")
assert(value >= 0, f"invalid value: {value}")
debug_assert(value < limit, "value exceeds limit")
```

- The condition must have type `bool`.
- A failed assertion triggers `panic`.
- `debug_assert` is identical to `assert` in v1 (build configurations
  are not yet implemented; when added, `debug_assert` will be
  conditionally compiled out in release builds).

### Panic strategy: abort (not unwinding)

Kova v1 uses **abort** as the panic strategy. A panic is a fatal,
non-recoverable event that terminates the process immediately after
the diagnostic is printed. Stack unwinding is NOT implemented —
destructors and cleanup do NOT run during panic.

This is the smallest safe design consistent with Kova's current
compiler architecture (LLVM IR plus a runtime written in Kova). The runtime
`kova_panic`
function:
1. Prints `kova: panic: <message>` to stderr.
2. Calls `exit(1)`.

The codegen emits `call kova_panic` + `call exit(1)` + `unreachable`
after a panic, and the basic block is marked terminated so subsequent
statements are skipped.

### Double-panic guard

The runtime has a `kova_panic_in_progress` flag. If `kova_panic` is
called recursively (e.g. from a cleanup routine running during a
panic), the guard triggers immediate `abort()` without further
formatting, preventing unbounded recursion.

### `unwrap` panics

`.unwrap()` on `Option<T>` and `Result<T, E>` panics if the value is
`None` or `Err`:

```kova
let x: Option[i32] = Some(42);
let v = x.unwrap();  // OK, v == 42

let y: Option[i32] = None;
let w = y.unwrap();  // panic
```

The panic message is a default "unwrap on None/Err" diagnostic. (v1
does not yet include source-location information in the panic message;
this is a known limitation.)

### Panic vs. `?` operator

The `?` operator propagates `Result` errors. It does NOT catch or
convert panics:

```kova
fn load_config(path: &str) -> Result[i32, i32] {
    let text = Ok(read_file(path));  // Result error propagates
    let v = text.unwrap();           // panic if Err — NOT caught by ?
    Ok(v)
}
```

### Compile-time panic

`panic` and `assert` inside `@proc_macro` functions are evaluated by
the compile-time interpreter. A compile-time panic becomes a
compile-time diagnostic — it does NOT crash the compiler process:

```kova
@proc_macro
fn maybe_panic(should: bool) -> i32 {
    if should {
        panic("compile-time panic from proc_macro")
    }
    return 42
}

fn main() {
    let v = maybe_panic!(true)  // compile error: panic in proc_macro
}
```

The diagnostic preserves the panic message and identifies the
proc_macro that triggered it.

### Panic recovery

Panic recovery (`catch_unwind`) is **not implemented** in v1. The
abort strategy means panics are fatal. The internal architecture is
compatible with adding explicit recovery later (the `kova_panic`
function is the single entry point; a future `catch_unwind` could
use `setjmp`/`longjmp` or a separate panic-state mechanism).

### Async, threading, and FFI

- **Async**: panics inside async functions follow the same abort
  strategy. The async state machine is not unwound — the process
  terminates. This is consistent with the sync abort policy.
- **Threading**: Kova v1 does not implement threading. When threading
  is added, the panic state (`kova_panic_in_progress`) will need to
  be thread-local.
- **FFI**: Kova v1 supports `extern "C"` functions. A panic inside
  an `extern "C"` function follows the abort strategy — the process
  terminates. This is safe because no unwinding crosses the ABI
  boundary (there's no unwinding at all).

### Diagnostics

Unhandled panics produce:

```
kova: panic: <message>
```

on stderr, followed by process termination with exit code 1. The
diagnostic is flushed before termination.

---

## Async Architecture

Kova's async implementation follows the Rust model: `async fn` returns a
`Future<T>`, and `await` polls the future, suspending if it's Pending.

### Future<T> ABI

A `Future<T>` is represented at the LLVM level as a 16-byte struct:

```llvm
{ i8* (i8*, i32*)*, i8* }
```

- **poll_fn**: function pointer with signature `i8* poll(i8* state, i32* status_out)`.
  Returns a pointer to the result on Ready, or NULL on Pending.
  Writes `1` to `*status_out` on Ready, `0` on Pending.
- **state**: opaque pointer to the async fn's state struct.

### State-machine lowering

For each `async fn foo(a: A, b: B) -> T { ... await ... }`, the compiler
emits three artifacts:

1. **State struct** `%kova.async.foo.state = type { i32, A, B, <locals...>, {i8*,i8*} sub_future, T result }`
2. **Init function** `foo_create(a: A, b: B) -> Future<T>` — allocates the
   state struct, stores params, sets `state=0`, returns the Future.
3. **Poll function** `foo_poll(i8* state, i32* status) -> i8*` — switches on
   the state discriminator, runs the body, and at each `await`:
   - Polls the sub-future
   - If Ready: extracts the result and continues
   - If Pending: saves `state=N+1`, stores the sub-future, returns Pending

### Await spellings

Both spellings parse to the same `AwaitExpr` and drive the same state machine,
so every rule below applies to both:

```kova
let a = fetch("a").await     // postfix, the spelling PRD p4-01 section 7 uses
let b = await fetch("b")     // prefix
```

The postfix form is an operator, not a field access: it binds like `.field` and
chains, so `f().await.len` is the length of the awaited value. (Before the
p4-01 verification pass `.await` was captured by the keyword-as-field-name rule,
so `fetch("a").await` was rejected with `error[E-CALL-109]: type Future<Data>
has no field await` — the PRD's own example did not compile.)

### Sync-downgrade optimization

An `async fn` whose body contains **no real awaits** (i.e. no `await` of
a `Future<T>` expression) is lowered as a regular sync function returning
`T` directly. This preserves back-compat with simple async code that
doesn't actually need suspension, and avoids the overhead of state-machine
allocation for trivial async fns.

A downgraded function returns `T`, not `Future<T>`, so its call must **not** be
awaited: `await trivial(1)` is `E-ASYNC-TYPE` (there is nothing to poll) and
`block_on(trivial(1))` is `E-CALL-075`. Call it directly, like any other
function.

### Async diagnostics

The two conditions PRD p4-01 section 12 names that a source program can
actually spell are errors with stable codes:

| Code | Reported when |
| ---- | ------------- |
| `E-ASYNC-CTX` | `await` appears where nothing can suspend: a plain `fn`, a non-`async` closure (even inside an `async fn`), a `const` initializer, or a `comptime` evaluation. Message: `` `await` outside an async function or async closure: there is no suspendable body for it to suspend `` |
| `E-ASYNC-TYPE` | `await` is applied to a value whose type is not `Future<T>` — a literal (`await 41`), a plain value, or the call of a sync-downgraded `async fn`. Message: `` `await` expects a `Future<T>`, but this expression has type i32, so there is nothing to poll `` |

Both used to be silent: every `AwaitExpr` was lowered the same way, so
`fn main() { let x = await make_future(1) }` type-checked and awaited nothing.
One mistake yields one diagnostic — an `await` outside an async body reports
`E-ASYNC-CTX` only, not the type of its operand as well.

The other two codes in PRD section 12 are deliberately **not** registered,
because neither has a source condition that could emit it: `E-ASYNC-POLL`
("invalid poll state") describes an internal property of the emitted state
machine, and Kova's only FFI surface (`extern fn`) declares synchronous C
functions, so awaiting one is already `E-ASYNC-TYPE`. A registered code the
compiler can never emit is itself a defect (`W-DIAG-UNUSED`), so the omission
is recorded in PRD p4-01 section 21 instead of being papered over.

Two properties of the lowering are unchanged and still incomplete; both are
listed in [Roadmap](#roadmap): the resume blocks a poll jumps to when a
suspended future becomes ready re-enter the body from its start instead of
restoring the program counter, and no v1 future ever answers `Pending`
(`make_future` wraps an already-computed value, `spawn` polls synchronously),
so that path is unreachable rather than proven.

### Builtins

| Builtin | Signature | Description |
|---------|-----------|-------------|
| `block_on(fut)` | `Future<T> -> T` | Drives the future to completion synchronously |
| `spawn(fut)` | `Future<T> -> ()` | Schedules the future on the runtime (v1: runs sync) |
| `make_future(v)` | `T -> Future<T>` | Wraps a value in an immediately-Ready future (useful for testing) |
| `arg_count()` | `() -> usize` | Number of command-line arguments, the program's own name included at index 0 |
| `arg(i)` | `usize -> String` | The `i`-th command-line argument, or `""` when `i` is out of range |

The first three are the async builtins this chapter is about; `arg_count` and
`arg` are covered in [Command-line arguments](#command-line-arguments) below.

### Command-line arguments

A Kova `main` takes no parameters, so a program reads its arguments through two
builtins instead of an `argc, argv` signature:

```kova
fn main() {
    // index 0 is the program's own name, exactly as the kernel reports it
    let mut i: usize = 0
    while i < arg_count() {
        println(arg(i))
        i = i + 1
    }
    println("[", arg(9999), "]")   // out of range prints nothing: ""
}
```

The compiler emits the platform entry point itself — `main(i32 argc, i8** argv)`
— and its first act is to record the arguments, so user code never spells them.
Two consequences are worth knowing:

- `arg(i)` is a *value* at every index: out of range yields the empty string
  rather than reading past the end of the array, so a computed index is safe;
- a module that declares its own `arg` or `arg_count` keeps it — the builtin is
  consulted only when no user function matches, which is why
  `tests/integration/test_if_value_dyn_trait.kova` (it declares
  `fn arg(n: i32) -> i32`) calls its own function.

The arguments themselves are the process's, untouched: a word containing spaces
stays one argument. `tests/integration/test_argv_builtins.kova` and
`test_argv_builtin_shadowing.kova` are the fixtures, `spec/08-runtime-abi.md`
§5.2 is the mechanism.

### Runtime

The runtime is Kova source under `std/runtime/` (`runtime.kova`, `strings.kova`,
`gc.kova`, `collections.kova`, `format.kova`, `io.kova`, `fs.kova`, `args.kova`),
compiled into every program's module. There is no C runtime file and no C
compiler in the build path. The functions behind this chapter's builtins:

- `__ready_poll(state, status_out)` — the poll function `make_future` names; it
  always reports Ready with the value it was given;
- driving a future to completion is emitted as a three-block loop
  (`pkg/codegen/llvm/emitter_async.go`, `lowerDriveFuture`), so there is no
  `kova_block_on` entry point any more;
- `arg_count`/`arg` are lowered to `kova_arg_count`/`kova_arg` in
  `std/runtime/args.kova`.

---

## Closures and Callable Trait Objects

Kova supports first-class closures with three independent features that
compose cleanly:

### Closure syntax

```kova
|x: i32| x * 2          // non-capturing
|| 42                   // zero-param
move |x: i32| x + bias  // move-capture (takes ownership of `bias`)
async |x: i32| await double(x)   // async closure
```

### Block-bodied closures and `return`

A closure is a function of its own, so a `return` inside its block body returns
from the *closure*, not from the enclosing function, and the emitter lowers it
against the closure's own signature:

```kova
fn main() -> i32 {
    let ident = |n: i32| -> i32 { return n }
    let with_loop = |n: i32| -> i32 {
        let mut i = 0
        while i < 3 { i = i + 1 }
        return n + i
    }
    return ident(7) + with_loop(7)
}
```

Each closure is emitted as its own LLVM function with a `ret` of its declared
return type, and the enclosing function keeps its own trailing return, so the
closure's `return` cannot escape into the caller. Expression-bodied closures
(`|n: i32| n + 1`) and block bodies without `return` behave the same way.

Before this was fixed, `emitClosureFunction` lowered the closure body with the
enclosing context still installed (`e.cur.fn` is nil for a closure), so
`lowerStmt`'s `ReturnStmt` case dereferenced a nil function pointer and *every*
block-bodied closure containing `return` crashed the compiler with

```
panic: runtime error: invalid memory address or nil pointer dereference
... pkg/codegen/llvm/emitter_statements.go lowerStmt (e.cur.fn.RetType)
```

(rc=2, no IR at all). The emitter now installs the closure's HIR Function - the
one the checker registers under the closure's `FnName`, carrying its declared
parameter and return types - as the current function while the body is lowered,
falling back to a synthetic function built from the `ClosureExpr` so the current
function can never be nil again. Reference fixtures:
`tests/integration/test_closure_block_return.kova` (the crashing spellings: a
bare `return`, a `return` after a loop, a `return` in an `if`/`else`, a
zero-parameter closure and a closure declared inside another closure) and the
unit tests `TestClosureFunctionNeverNil`,
`TestBlockClosureWithReturnLowersToItsOwnFunction` and
`TestBlockClosureReturnDoesNotEscapeEnclosingFunction` in
`pkg/codegen/llvm/emitter_closure_return_test.go`.

Two checker-side gaps used to make the `return` path unusable even when the
program was well-formed, and both are fixed: the checker lowered a `return`
inside a closure body against the *enclosing function's* return type, so
`let f = |n: i32| -> i32 { return n }` inside a `fn main()` that returns `()`
was rejected with `cannot return i32 from a function declared to return ()`
even though the closure is annotated `-> i32` (and the identical closure inside
`fn main() -> i32` was accepted only because the enclosing type happened to be
`i32`), and a block body whose only value came from `return` and which carried no
`-> T` annotation did not infer its return type from that `return`, so the
closure was typed `void (...)` and calling it yielded no value.

The checker now installs the closure's own return-type context
(`checker.closureReturn`) around the body, so a `return` inside a closure is
checked against the closure's declared return type - `-> T` when it is written,
and the returned expressions themselves when it is not - and never against the
enclosing function's. An annotated closure gets exactly the treatment a named
function's `return` gets (the declared type is the expected type, the coercions
the annotation promises are inserted, and a value the annotation cannot accept is
reported by the same rules, e.g. `|n: i32| -> i32 { return "x" }` is `cannot
return &str from a closure declared to return i32`). An unannotated block-bodied
closure whose block value is unit but whose body contains `return` statements is
typed by the first returned value, and every other returned value is checked
against it, so `|x: i32| { return x }` is `fn(i32) -> i32` and lowers to
`define i32 @__kova_closure_N(i32)` with `ret i32`, while two returned values that
share no type are reported the same way an annotated closure's mismatch is.
Expression-bodied (`|x: i32| x`) and block-tail-expression (`|x: i32| { x }`)
closures are unchanged. Reference fixtures:
`tests/integration/test_closure_return_annotation_in_unit_fn.kova` and
`test_closure_return_inferred_block.kova` (positive) with the negatives
`test_closure_return_mismatch.kova` and
`test_closure_return_mismatch_inferred.kova`; the checker behaviour is pinned by
`TestClosureReturnTypeIsTheClosureOwn`,
`TestUnannotatedClosureInfersItsReturnTypeFromReturn` and
`TestClosureReturnMismatchIsReported` in
`pkg/sema/checker_closure_return_test.go`, and the lowering by
`TestUnannotatedBlockClosureReturnInfersItsRet` in
`pkg/codegen/llvm/emitter_closure_return_test.go`.

### Capturing closures

A closure that references variables from the enclosing scope captures
them by reference by default. `move |...|` captures by value instead,
copying each captured value into the closure's environment.

The capture environment is represented at the LLVM level as an
anonymous struct, heap-allocated via `kova_gc_alloc` so it survives
across function returns. The closure value is a 16-byte fat pointer:

```
{ i8* fn_ptr, i8* env_ptr }
```

The closure function itself takes `i8* env` as its first parameter;
captures are accessed via GEP into the env struct.

#### Capture modes

A capture is not an ownership event: `move` decides *where the capture is
stored*, and nothing becomes unusable afterwards.

- `move |..|` stores a **copy of the value** in the environment, so the closure
  owns its own storage and later writes to the original are invisible to it. The
  original binding stays usable, exactly as `let q = x` leaves `x` usable.
- A closure **without** `move` stores a **reference to the variable**, so the
  closure reads and writes the enclosing variable itself. That is what makes a
  counter closure work:

  ```kova
  fn main() {
      let mut count = 0
      let inc = || { count = count + 1 }
      inc()
      inc()
      println(f"{count}")     // 2
  }
  ```

#### A capture always outlives its frame

The environment struct is GC-allocated, so it survives a return — but a capture
without `move` stores the *address* of the captured variable. A stack slot dies
with the frame, and with no borrow checker there is nothing to reject a closure
that leaves the frame holding an address into it. So the local moves instead of
being rejected: at the creation of the first closure that captures it by
reference, the local's storage is allocated from the managed heap, its value is
copied in, and from then on the enclosing frame and every closure that captured
it share the one cell.

```kova
fn make() -> dyn Fn() -> i32 {
    let x = 5
    return || x        // accepted, and prints 5
}
```

The environment holds the cell's address, the collector traces the environment,
and the cell lives for as long as the closure that captured it is reachable. Two
closures capturing one variable share the one cell, so a mutation through either
is seen by both and by the enclosing frame.

Fixtures: `tests/integration/test_closure_return_byref_capture` (the returned
closure reads 5 after the `clobber()` that used to overwrite its slot) and
`test_closure_capture_mutates_outer` (both closures and the frame agree).
`pkg/codegen/llvm/emitter_capture_box.go` is the lowering; `LocalVar.NeedsHeapSlot`
comes from the capture analysis in `pkg/sema/checker_exprs.go`.

Before the move, this program printed whatever the next call left in the dead
slot — `22514` in one run — and the only thing standing between a user and that
read was the `E-BORROW-013` check, which was removed along with the borrow
checker.

#### Calling a callable value, not just a callable variable

An indirect call may have any expression as its callee, and the two spellings of
the same call must agree:

```kova
fn inc(x: i32) -> i32 { return x + 1 }
fn pick() -> fn(i32) -> i32 { return inc }

println(pick()(41))     // 42 - callee is the result of a call
let f = pick()
println(f(41))          // 42 - callee is a local binding
```

`lowerCall` knew only the local-binding spelling: it looked the callee up in the
current frame's slots and, for every other callee expression, returned `undef`.
`pick()(41)` therefore compiled and printed whatever bits sat in the return
register (`1222745576`), and `make()()` on a returned capturing closure printed
`10` instead of `5`. Any callee that is not a local now goes through
`lowerCallThroughValue`, which lowers the callee to its value and hands it to
`emitClosureCall` — the helper that already owns both callable ABIs (the
`{ i8* fn_ptr, i8* env_ptr }` fat pointer of a capturing closure and the plain
function pointer of a non-capturing one). The bound and the unbound spellings share one code path
again, and `tests/integration/test_closure_call_result` asserts both, plus a
returned capturing closure called immediately and a fn value passed on as an
argument.

### Returning capturing closures from functions

A capturing closure can be returned from a function declared with a
`fn(...) -> ...` return type — the compiler auto-coerces the
`TypeClosure` fat pointer to a `TypeFn` function pointer via a per-site
thunk:

```kova
fn make_adder(offset: i32) -> fn(i32) -> i32 {
    return move |x: i32| x + offset
}
```

Mechanism:

1. The closure function and env are emitted normally.
2. A per-CoerceExpr-site global pair (`@__kova_c2f_fn_N`,
   `@__kova_c2f_env_N`) stores the closure's `{ fn_ptr, env_ptr }`.
3. A per-site thunk function reads the globals and dispatches:
   `define retTy @thunk(params...) { call retTy @closure_fn(i8* env, params...) }`
4. The thunk function's address is returned as the `TypeFn` value.

**v1 limitation:** each CoerceExpr site uses a single global slot. If
a function returning a capturing closure is called multiple times
(e.g. `make_adder(5)` then `make_adder(10)`), each call overwrites the
globals — previously-returned closures will use the most recent env.
For per-instance correctness, use `dyn Fn(...)` trait objects (below).

### Async closures

`async |args| -> body` is lowered into the same async state-machine
form as a top-level `async fn`. Calling the closure produces a
`Future<T>` that the caller can `await` or `block_on`:

```kova
let async_double = async |y: i32| await double(y)
let result = block_on(async_double(21))
```

For **non-capturing** async closures, the closure value is the
`@<fn>_create` function pointer (no env needed).

For **capturing** async closures, the state struct additionally
contains the env pointer as a field. The `_create` function takes
`(i8* env, params...)`, stores env into the state, and returns a
Future. The `_poll` function loads env from the state, sets up capture
varSlots via GEP into the env struct, then lowers the body as usual.

If the body has no real awaits (awaits of `Future<T>`), the closure is
sync-downgraded to a regular sync closure returning `T` directly.

### Callable trait objects: `Fn` / `FnMut` / `FnOnce`

Kova recognizes three built-in callable trait types:

```kova
fn apply(op: dyn Fn(i32) -> i32, v: i32) -> i32 {
    return op(v)
}
```

Any function pointer (`fn(i32) -> i32`) or closure (capturing or not)
whose signature matches can be coerced into a `dyn Fn(...) -> ...`
trait object. The trait object is a 16-byte fat pointer:

```
{ i8* vtable, i8* data }
```

The vtable contains a single entry — a "call" thunk with signature
`retTy (i8* data, params...)`. The thunk dispatches based on the
source callable type:

- **From `TypeFn`** (function pointer): `data` IS the function pointer.
  The thunk casts `data` to `retTy (params...)*` and calls it.

- **From `TypeClosure`** (capturing closure): `data` is a
  heap-allocated copy of the closure fat pointer `{ fn_ptr, env_ptr }`.
  The thunk loads `fn_ptr` and `env_ptr` from `data`, then calls
  `fn_ptr(env_ptr, params...)`.

Each `(kind, src_type, signature)` combination generates one vtable +
thunk pair (deduplicated). Calls through `dyn Fn` extract the vtable
and data, load `vtable[0]` (the call thunk), and dispatch.

`FnMut` and `FnOnce` are recognized identically — the dispatch
mechanism is the same; the names carry the callable's intended
capture semantics (mutation between calls, single-call consumption)
and nothing is checked against them.

### Example: combining all three features

```kova
fn make_multiplier(factor: i32) -> dyn Fn(i32) -> i32 {
    return move |x: i32| x * factor   // capturing closure -> dyn Fn
}

fn apply(op: dyn Fn(i32) -> i32, v: i32) -> i32 {
    return op(v)
}

fn main() {
    let mul3 = make_multiplier(3)
    println(f"mul3(14) = {mul3(14)}")        // 42

    let r = apply(move |x: i32| x + 100, 7)  // capturing closure as dyn Fn
    println(f"apply(7) = {r}")               // 107
}
```

---

## Example Programs

### hello.kova

```kova
fn main() {
    println("Hello, Kova!");
    let x: i32 = 10;
    let y: i32 = 20;
    let z = x + y;
    println(f"Sum: {z}");
}
```

Expected output:

```
Hello, Kova!
Sum: 30
```

### fibonacci.kova

```kova
fn fib(n: i32) -> i32 {
    if n < 2 { return n; }
    return fib(n - 1) + fib(n - 2);
}

fn main() {
    let i: i32 = 0;
    while i < 10 {
        println(f"fib({i}) = {fib(i)}");
        i = i + 1;
    }
}
```

Expected output:

```
fib(0) = 0
fib(1) = 1
fib(2) = 1
fib(3) = 2
fib(4) = 3
fib(5) = 5
fib(6) = 8
fib(7) = 13
fib(8) = 21
fib(9) = 34
```

### generic_pair.kova

Demonstrates generic function monomorphization: `make_pair[T, U]` and
`first_of[T, U]` are each instantiated at `i32, i32` based on argument type
inference. The compiler generates specialized LLVM functions
`make_pair$i32$i32` and `first_of$i32$i32`.

Expected output:
```
first = 10
second = 20
first_of = 10
sum = 7
```

### trait_shapes.kova

Demonstrates trait definitions, impl blocks, and `dyn Trait` dynamic dispatch.
`Circle` and `Square` both implement `Drawable`; values are stored as
`dyn Drawable` fat pointers and method calls go through vtables.

Expected output:
```
circle draw = 10
square draw = 12
```

### dyn_dispatch.kova

Trait objects passed as function parameters. `describe(dyn Animal)` accepts
any type implementing `Animal`; the vtable dispatch selects the right method
implementation at runtime.

Expected output:
```
sound=11 legs=4
sound=4 legs=8
```

### vec_basic.kova

Demonstrates `Vec<T>` — Kova's growable heap-backed array. Created via
`Vec::new[i32]()` (turbofish for type inference), elements are pushed/popped
dynamically, and the underlying buffer grows automatically via `realloc`.

Expected output:
```
len = 3
first = 10
second = 20
popped = 30
len after pop = 2
```

### references.kova

Demonstrates what a reference is in a language without a borrow checker:
- Several shared references (`&T`) to one value, all live at once
- Assignment copying, so the source stays usable
- A mutable reference beside a shared one, with the write seen by both

Expected output:
```
r1.x = 10
r2.y = 20
a = 42, b = 42
p2.x = 1, p3.x = 1
p.x = 11
```

### structs.kova

```kova
struct Point { x: i32, y: i32 }

impl Point {
    fn new(x: i32, y: i32) -> Point {
        return Point { x: x, y: y };
    }
    fn distance_squared(self) -> i32 {
        return self.x * self.x + self.y * self.y;
    }
}

fn main() {
    let p = Point { x: 3, y: 4 };
    println(f"Point: ({p.x}, {p.y})");
    println(f"Distance squared: {p.distance_squared()}");
    let q = Point::new(5, 12);
    println(f"Distance squared: {q.distance_squared()}");
}
```

Expected output:

```
Point: (3, 4)
Distance squared: 25
Distance squared: 169
```

### enums.kova

```kova
enum Shape { Circle, Rectangle, Square, Triangle }

fn name_of(s: Shape) -> &str {
    match s {
        Circle    => return "Circle",
        Rectangle => return "Rectangle",
        Square    => return "Square",
        Triangle  => return "Triangle",
    }
    return "";
}

fn main() {
    let s = Shape::Circle;
    println(f"Shape: {name_of(s)}");
    let r = Shape::Rectangle;
    println(f"Shape: {name_of(r)}");
}
```

Expected output:

```
Shape: Circle
Shape: Rectangle
```

### loops.kova

FizzBuzz from 1 to 15, then prints the sum of `0..10`.

Expected output (truncated):

```
Sum of 0..10 = 45
1
2
Fizz
4
Buzz
Fizz
7
8
Fizz
Buzz
11
Fizz
13
14
FizzBuzz
```

### async.kova

`async fn` declarations are accepted. An async fn with no real awaits (i.e.
no `await` of a `Future<T>`) is lowered as a regular sync function — calling
it returns `T` directly. This preserves the simple "async just runs" model
for trivial cases.

Expected output:

```
Hello, World!
Got: 42
```

### async_counter.kova

Demonstrates the full state-machine lowering. `compute_value` and
`double_chain` are async fns that `await make_future(...)`, where
`make_future` constructs an immediately-Ready `Future<T>`. Because the
await targets are real futures, the compiler emits a state struct, an
init function (`*_create`), and a poll function (`*_poll`) for each.
`block_on` drives the state machine to completion and extracts the result.

Expected output:

```
compute_value(21) = 142
double_chain(10) = 12
```

### async_chained.kova

A chain of async fns that each await a real `Future<T>`. Demonstrates
nested async calls, the `spawn` builtin, and mixed sync/async call sites.

Expected output:

```
compute() = 1113
done
```

### async_loops.kova

An async fn with a `while` loop that `await`s inside the loop body each
iteration. The state machine must preserve `total` and `i` across awaits
(they're promoted to state-struct fields by the asyncLocalCollector).

Expected output:

```
sum_until(5) = 10
sum_until(10) = 45
```

### attributes.kova

Demonstrates `@attribute struct` declarations and custom `@Name(k: v)`
attributes on functions.

Expected output:

```
I am deprecated but still work
Done
```

---

## Modules and Novas

A program is a tree of modules rooted at the entry file. The module graph is
resolved before type checking, so a missing file, a duplicate name or an import
cycle is reported as a module error rather than as a confusing cascade of
"undefined type" diagnostics later.

### Terminology: nova, package, module

Three nouns, and this page uses each in exactly one sense:

* a **nova** is the unit the compiler is pointed at and compiles as a whole: one
  entry file, every module it reaches, one linked binary. Its modules can name
  each other from the **nova root**, `nova::` (`nova::utils::add` is `add` in the
  root-level `utils`, whichever module writes the path), and a `pub` item is
  reachable *nova-wide* by its short name. `nova` is a keyword, so no module,
  type, function or local may take the name.
* a **module** is one node of that tree: a file reached by `mod name;`, an inline
  `mod name { ... }` body, or the entry file itself (the root module).
* a **package** is the *generic* noun from packaging in general -- a directory
  with a `kova.toml`, the thing `make package` produces. Every Kova package
  contains exactly one nova today, so the two are not distinguished anywhere
  else. When this page says "nova", it means the compiled unit.

The root prefix has exactly one spelling, and the old one is **not** kept as an
alias: the compiler rejects it with `error[E-NAME-008]`, whose message names the
replacement, because a silently-accepted second spelling would leave half the
programs in the world teaching a form this compiler does not document. The
retired word is an ordinary identifier, so a program that writes it gets that
diagnostic rather than something vague like `undefined name`:

```sh
$ kova check main.kova
main.kova:11:5: error[E-NAME-008]: `crate::` is not a Kova path prefix; write `nova::` for the nova root
  | use crate::utils::add;
  |     ^
```

### Declaring modules

`mod name;` loads a file. `mod name { ... }` declares the module inline, in the
same file it is used from:

```kova
mod math {
    pub fn add(a: i32, b: i32) -> i32 {
        return a + b
    }
}

use math;

fn main() {
    println(math::add(2, 3))
}
```

`mod name;` searches, in this order:

1. `name.kova` next to the declaring file,
2. `name/mod.kova` (the directory-and-`mod.kova` layout).

The first hit wins, so a file module is preferred over a directory module when
both exist, and module identity is the resolved path: two modules that resolve to
the same file are one module, loaded once, however many `mod` declarations name
it.

Inline modules nest to any depth and get dotted paths: `mod outer { mod inner {
... } }` declares both `outer` and `outer::inner`, and `outer::inner::f` reaches
a function in the inner one. A module name may be declared only once — a second
`mod tools { ... }` in the same file is rejected with `E-MOD-DUP` at the second
`mod`, because the two bodies would claim the same dotted path.

### Visibility

An item declared without `pub` is private to its module. Reaching it from a
*different* module is rejected, whether it is a function, a constant or a type:

```kova
mod hidden {
    struct Secret {          // no `pub`: private to `hidden`
        value: i32
    }
    pub fn make() -> i32 {
        return 42
    }
}

fn main() {
    // error[E-USE-PRIVATE]: type hidden::Secret is private ...
    //   let s: hidden::Secret = ...
    println(hidden::make())   // fine: `pub fn`
}
```

The rule is enforced on **qualified** paths (`m::item`). A bare name is shared
across modules — the root module's declaration wins a name collision — so
`use m;` plus a bare `item` is not the way to cross a module boundary; write
`m::item` and the visibility check applies. Struct *fields* are public by
default in Kova v1: field-level `pub` is accepted and recorded, but the checker
does not yet restrict field access across modules.

### Cycles

An import cycle is rejected with the whole chain, at the `mod` declaration that
closes it:

```
error[E-MOD-CYCLE]: import cycle detected: a.kova -> b.kova -> a.kova
```

The chain names every file on the cycle, starting and ending at the same file,
so the import to break is visible without instrumenting the loader.

A **diamond is not a cycle**: two modules that both import a third one, and an
entry module that imports all three, load that third module once and every
importer sees the same declarations. That is the shape most programs have, so
the loader keys on the module path and the *chain being loaded*, not on "has this
file been visited". `program5_imports_shared` and
`test_import_shared_dependency` are the diamond; `program5_cycle_mutual`,
`_self`, `_three` and the `test_import_cycle_*` fixtures are the real cycles, and
each one is also a hanging-detector case: the loader reports the cycle instead of
recursing until a per-test wall-clock limit fires.

### Flat walk mode

For a directory of loose files with no `mod` declarations, `kova check <dir>` and
`kova run <dir>` compile every `.kova` file in the directory as one nova, in
sorted order. `std` imports resolve in this mode too, which is how the
integration suite compiles its mixed-file fixtures.

### Module diagnostics

| Code | Raised when |
| :--- | :--- |
| `E-MOD-NOTFOUND` | `mod name;` resolves to no file, or `use std::name` resolves to no std module |
| `E-MOD-DUP` | two modules claim the same dotted path |
| `E-MOD-CYCLE` | the module graph contains an import cycle (the message carries the chain) |
| `E-USE-PRIVATE` | a private function, constant or type is reached from another module |
| `E-MOD-001` | a module file was found but could not be loaded (I/O or parse failure) |
| `E-MOD-002` | a standard-library module was found but could not be loaded |

## Value Types and Archetype Construction

A struct is a value type: it has no identity, no inheritance and no methods of its
own (methods live in an `impl`). Construction accepts the archetype spelling from
PRD p4-09 and the pre-existing one, and the two mean the same thing:

```kova
struct Vector2 {
    x: f64 = 0.0,
    y: f64 = 0.0,
}

struct Label {
    name: String,       // no default: the literal must supply it
    count: i32 = 3,
    factor: f64 = 0.5,
}

fn main() {
    let origin = Vector2{}                     // x = 0.0, y = 0.0
    let unit_x = Vector2{ x := 1.0 }           // y keeps its default
    let same   = Vector2{ x: 1.0, y: 0.0 }     // `:` is the same separator
    let label  = Label{ name := "hi" }         // count = 3, factor = 0.5
    println(f"{origin.x} {unit_x.y} {same.x} {label.count}");
}
```

`:=` is not a new token. The lexer has no `:=` production, so the parser consumes
the `:` and folds in an immediately adjacent `=`. `x: = 1` therefore stays the
ordinary separator followed by a value that fails to parse, and the diagnostic for
it still points at the `=`.

### Field defaults

A default is a value expression written on the field (`count: i32 = 3`) and it is
applied by every construction that omits the field. Before this, `struct V { x: i32 = 5 }`
with `V {}` type-checked and then printed `0`: the default was parsed, stored on
the declaration and never read by anything, so the omitted field kept whatever its
storage happened to hold. A default may itself be an archetype (`origin: Vector2 =
Vector2 { x: 1.0, y: 2.0 }`), which is how nested values get defaults.

Defaults are checked where they are applied, against the field's declared type.
The consequence is deliberate and worth knowing: a construction that supplies the
field never evaluates its default, so a default with the wrong type is reported by
the constructions that omit it and by nothing else. A declaration on its own stays
quiet rather than rejecting a program that never relies on the default.

### Every field is bound

Partial construction is rejected, because a value type has no "unset" state:

| Code | Raised when |
| :--- | :--- |
| `E-ARCH-MISSING` | the literal omits a field that declares no default |
| `E-ARCH-FIELD` | the literal gives the same field twice |
| `E-ARCH-DEFAULT` | the field's default does not have the field's type |
| `E-TYPE-027` | a struct stores itself by value, so its size is infinite |

`E-ARCH-FIELD` replaces a silent precedence rule: the emitter stores each named
field in order, so `V { x := 1, x := 2 }` used to print `2`. `E-TYPE-027` is the
recursion diagnostic that already existed for enums, reused for structs rather
than duplicated under the PRD's `E-ARCH-CYCLE` name - one condition, one code.

A literal that names an unknown field reports that field once (`E-CALL-095`) and
does not additionally report the fields it failed to bind: one mistake, one error.

### Value semantics: what is and is not implemented

Structs are already value types in the parts that matter for copying and layout:
they are copied on assignment and argument passing, they are stored inline, and a
type that stores itself inline is rejected instead of producing an infinite
layout. Two things from PRD p4-09 are **not** implemented:

- **Structural equality.** `==` on two structs of the same type is still
  `E-TYPE-012` (`cannot compare V with V`). p4-09 section 12 asks for it, and
  the code it would need (`E-ARCH-EQ`) is deliberately not registered: a
  registered code with no emit site is a promise the compiler does not keep.
- **Classes and identity equality.** Kova has no `class` and no inheritance, so
  "class equality remains identity-based" has no substrate to test. Section 21 of
  the PRD records this as a deviation rather than pretending the criterion is met.

## Standard Library

Kova's standard library is split between **compiler built-ins** (lowered
directly to runtime calls) and **ordinary Kova modules** under `std/` that
users import with the `use` declaration. Both layers compile through the
normal pipeline — there is no hidden compiler magic for library functions.

### Module imports

```kova
use std::string;        // load std/string.kova
use std::collections;   // load std/collections.kova
```

The compiler resolves `use std::<name>;` by searching (in order):

1. `$KOVA_STD/<name>.kova` (or `$KOVA_STD/<name>/mod.kova`)
2. the `std/` directory beside the running executable — `<exe-dir>/std`, plus the
   installed layouts `<exe-dir>/../std` and `<exe-dir>/../share/kova/std`
3. `<build-root>/std`, the project root baked in by the Makefile with
   `-ldflags "-X main.buildRootDir=$(ROOT_DIR)"` (so a relocated binary still
   finds its standard library)
4. `<cwd>/std/<name>.kova` walking up to 8 parent directories
5. `/usr/local/share/kova/std/<name>.kova`

The search never depends on the current working directory: only steps 4-5 are
cwd-derived, and they are fallbacks. If the module is not found, the compiler
emits an error like
`standard-library module 'std::nonexistent' not found` followed by every path it
searched and a `KOVA_STD` hint — unknown modules are **never** silently resolved
to global built-ins.

Once imported, public functions are accessed via the module path:

```kova
use std::string;
fn main() {
    assert(string::is_valid_utf8("café"));
}
```

Duplicate imports of the same module are idempotent. The built-in
short-name forms (`is_valid_utf8(...)`, `byte_at(...)`, etc.) remain
available globally for backward compatibility — when a call has a
module prefix (e.g. `string::is_valid_utf8`), the compiler resolves it
as a user function and the library module wins.

### `std::primitives`: a primitive value that carries its own type

`std/primitives.kova` declares `pub enum Primitive` with **one payload variant per
primitive type**, so a value of unknown primitive type can be carried, compared,
printed and dispatched on without a `Vec[u8]` and without a trait object per
primitive. That is what a dynamic value stack, a serialization reader, an
interpreter's operand slot or a debug dump needs.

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
    match Primitive::U8(200) {
        Primitive::U8(n) => println(n),           // 200 - the payload, exact type
        _ => println("other"),
    }
}
```

| Variant | Payload | Size | Notes |
| --- | --- | ---: | --- |
| `Primitive::Unit` | `()` | 0 | the single unit value |
| `Primitive::Bool` | `bool` | 1 | |
| `Primitive::I8` / `I16` / `I32` / `I64` | `i8` / `i16` / `i32` / `i64` | 1 / 2 / 4 / 8 | two's complement |
| `Primitive::ISize` | `isize` | 8 | pointer width |
| `Primitive::U8` / `U16` / `U32` / `U64` | `u8` / `u16` / `u32` / `u64` | 1 / 2 / 4 / 8 | modulo 2^N |
| `Primitive::USize` | `usize` | 8 | pointer width |
| `Primitive::F16` / `F32` / `F64` | `f16` / `f32` / `f64` | 2 / 4 / 8 | IEEE-754 binary16/32/64 |
| `Primitive::Char` | `char` | 4 | a Unicode scalar value |
| `Primitive::Str` | `&str` | 16 | `{ i8*, usize }`, a UTF-8 view |

Three rules the enum encodes, and why:

- **Every payload is stored by value.** Constructing a variant copies the value and
  matching recovers the exact type, so there is no erased `i64`-shaped middle state
  for a caller to get wrong.
- **`String` has no variant.** `String` is the owned, growable library type, not a
  primitive, and a `Primitive` never owns the text it names: `Primitive::Str` holds
  the borrowed `&str` view. A program that needs ownership keeps the `String`
  beside the tag.
- **`i128`/`u128`/`f128` have no variant**, because the language has no type for
  them (chapter 03 §2): the names parse but no value of those widths exists.

Three helpers come with it, so callers do not re-derive the mapping:
`primitive_name(p) -> &str` (the source spelling, a literal, so it never
allocates), `primitive_size(p) -> usize` (the payload's width, for fixed-slot
layouts) and `primitive_is_numeric(p) -> bool` (`true` for every integer and float
width, `false` for `unit`, `bool`, `char` and `str` — `bool` and `char` are
representable as integers, and their arithmetic is a bug rather than a
conversion).

Chapter 10 §2a is the normative version, and
`tests/integration/test_primitives_roundtrip.kova` constructs, matches and prints
every variant.

### Use trees: grouped imports, aliases, `self`, and re-exports

A `use` declaration is a tree, and every member of it is imported. Groups are
expanded, aliases rename the binding, the `self` member imports the module the
group is written in, and a `pub use` republishes what it names:

```kova
mod utils;
mod facade;
mod left;
mod right;

use nova::utils::{self, add as sum, Widget as W};   // a group: the module and two items
use nova::facade::{increment, Padding};             // both arrive through a `pub use`
use nova::right::value;                             // this `value`, not `left`'s
use std::{io::{self, print}, string};                // two std modules, and `io` itself

fn main() {
    let w: W = W { w: 4 };                           // the alias in type position
    let p: Padding = Padding { p: 100 };
    let total = sum(5, 10) + increment(0, 0) + utils::plus(1, 2) + w.w + p.p;
    print("grouped total = ");                       // an item of the nested group
    io::println(f"{total}");                         // the `self` member, as a qualifier
    let picked = value();
    let ascii = string::is_ascii("abc");
    println(f"selected value = {picked}");           // 2 — `left::value` is 99
    println(f"string::is_ascii = {ascii}");
}
```

`facade.kova` is what makes the second line work — and it is that file, not a
paraphrase of it:

```kova
pub use nova::utils::{plus as increment, Padding};
```

Both blocks are the code under `tests/acceptance/program5_use_tree/`, which the
acceptance suite compiles, links and runs, so neither can drift from the shipped
behaviour without a test going red: `pkg/harness` compares the program block
against `main.kova` (`TestReadmeUseTreeExampleIsTheAcceptanceProgram`) and this
one against `facade.kova`
(`TestReadmeUseTreeFacadeSnippetIsTheAcceptanceModule`). The `utils`, `left` and
`right` modules are the rest of the program; `left` exists only to give `value`
a nova-wide rival, because an import has to *select*.

Path spellings resolve the same way everywhere: `nova::` is the nova root,
each leading `super::` climbs one parent, `self::` is the module the `use` is
written in, and an unprefixed path is relative to that module first and then to
each of its ancestors, so an inner module shadows an outer one. An
imported name — an alias included — works in value position (`add(5, 10)`), in
type position (`let w: W = W { w: 4 };`), as a constant, and as a path qualifier
(`str_util::is_ascii(s)` after `use std::string as str_util`).

An import **selects**: the name a `use` binds means the item that declaration
names, ahead of the nova-wide short-name reach a `pub` item otherwise has. So
`use nova::right::value;` calls `right`'s `value` even when another module's
`value` is the one the nova-wide lookup would have found — a program that
names one function and runs another is the one failure mode an import must not
have. A name the module did *not* import keeps the fallback, so existing code
that leans on the nova-wide reach is unchanged.

Diagnostics, all reported at the `use` declaration:

| Code | Raised when |
|------|-------------|
| `E-USE-UNRESOLVED` | the module resolves but declares no item of that name, and no re-export supplies one |
| `E-NAME-007` | the module part of the path names no module |
| `E-USE-DUP` | one local name is bound to two different items (importing the *same* item twice is allowed) |
| `E-USE-VIS` | the item exists but is private to another module |
| `E-USE-CYCLE` | a `pub use` chain leads back to a link it has already walked |
| `E-USE-GLOB` | `use a::*` — glob imports are not enabled; name the items |
| `E-NAME-008` | the path is written with the retired root prefix; the message names `nova::` |

A grouped `std::` import loads every module it names, not just the first:
`use std::{string, io};` reads both `std/string.kova` and `std/io.kova`, so both
`string::` and `io::` members resolve. For each member the *longest prefix that
names an existing standard-library module* is the module, and the rest of the
path names an item in it — `use std::collections::sum;` loads
`std/collections.kova` rather than looking for a module called
`collections::sum`. Built-in types are **not** importable: `HashMap`, `Vec`,
`Set`, `String`, `Option` and `Result` are compiler built-ins rather than items
of a module, so `use std::collections::HashMap as Map;` is rejected with
`E-USE-UNRESOLVED` — write the built-in name directly.

A member of a nested group is reported by the member as written *and* the path
it expanded to, so the offending member of `use std::{io, nope::Thing}` is
identifiable from the message alone. Once an import fails, the names it would
have bound stay unbound: the checker never silently falls back to a
same-named item elsewhere in the nova.


### `std::result`

The `Result<T, E>` type is a built-in compiler type with the LLVM layout
`{ i8 is_ok, T value, E error }`. It is NOT defined as a Kova enum —
the compiler recognizes `Ok`, `Err`, and the result methods directly.
`std/result.kova` is a documentation-only module; importing it is not
required to use the Result API.

```kova
use std::result;  // optional — Result methods are always available
fn parse(text: String) -> Result<i32, String> {
    if text.len_bytes() == 0 {
        return Err("empty input")
    }
    return Ok(42)
}
```

#### Construction

| Constructor | Type | Behavior |
|-------------|------|----------|
| `Ok(value)` | `T -> Result<T, _>` | Builds an Ok value. The Err type defaults to `()`; it is coerced to the target type on assignment. |
| `Err(error)` | `E -> Result<_, E>` | Builds an Err value. The Ok type defaults to `()`; it is coerced to the target type on assignment. |
| `Ok[T, E](value)` | 2 type args | Explicit form. Validates the argument count and names (`error: unknown type Bogus`) and rejects a payload that does not match `T` (`type argument mismatch in `Ok``). |
| `Err[T, E](error)` | 2 type args | Explicit form of the Err half. |
| `Some[T](value)` / `None[T]` | 1 type arg | Explicit `Option` constructors. `Some[i32, i32](1)` is rejected: `generic constructor `Some` expects 1 type argument(s), got 2`. |

The bare forms (`Ok(42)`, `Err("x")`, `Some(2)`, `None`) keep working exactly as
before by inferring the arguments from the surrounding context. See [Explicit
generic enum constructors](#explicit-generic-enum-constructors) for the full
rules and diagnostics.

#### Methods (compiler built-ins)

| Method | Signature | Behavior |
|--------|-----------|----------|
| `is_ok()` | `-> bool` | True if Ok. |
| `is_err()` | `-> bool` | True if Err. |
| `unwrap()` | `-> T` | Returns T on Ok; **panics** on Err. |
| `unwrap_or(default)` | `T -> T` | Returns T on Ok, default on Err. |
| `unwrap_or_else(fn)` | `fn(E) -> T  ->  T` | Calls fn with E only on Err. |
| `expect(msg)` | `&str -> T` | Returns T on Ok; panics with msg on Err. |
| `ok()` | `-> Option<T>` | `Some(T)` on Ok, `None` on Err. |
| `err()` | `-> Option<E>` | `Some(E)` on Err, `None` on Ok. |
| `map(fn)` | `fn(T) -> U  ->  Result<U, E>` | Transforms Ok; preserves Err. |
| `map_err(fn)` | `fn(E) -> F  ->  Result<T, F>` | Transforms Err; preserves Ok. |
| `and_then(fn)` | `fn(T) -> Result<U, E>  ->  Result<U, E>` | Chains fallible operations on Ok. |
| `or_else(fn)` | `fn(E) -> Result<T, F>  ->  Result<T, F>` | Recovers on Err. |
| `inspect(fn)` | `fn(T) -> ()  ->  Result<T, E>` | Calls fn on Ok for side effects; returns original. |
| `inspect_err(fn)` | `fn(E) -> ()  ->  Result<T, E>` | Calls fn on Err for side effects; returns original. |

#### The `?` operator

```kova
fn parse_and_double(text: String) -> Result<i32, String> {
    let n = parse_int(text)?   // extracts i32 or returns Err(String) early
    return Ok(n * 2)
}
```

`?` requires the inner expression to have type `Result<T, E>`. The
expression's type is `T`. On Err, the enclosing function returns
early with a `Result<Unit, E2>` value, where `E2` is the enclosing
function's **declared** error type. The enclosing function MUST return
`Result<_, _>`; using `?` in a function that returns `i32` or `()` is a
compile-time error.

When `E` differs from `E2`, the error value is converted before being
returned, using (in order):

1. the built-in coercions — `&str` → `String`, including the same rebuild
   inside a nested `Result`/`Option` payload; then
2. a conversion the program declares itself:

   ```kova
   trait From[T] { fn from(v: T) -> Self; }
   impl From<E> for E2 {
       fn from(v: E) -> Self { /* return the converted error */ }
   }
   ```

   The declared `from` function is what the compiler calls, so the caller
   observes the converted value.

If neither is available the `?` operator is a compile-time error
(``? operator error type … does not match the enclosing function's error
type … and no `impl From<…> for …` conversion is declared``), and a second
`impl` for the same source → target pair is rejected at its declaration
(``conflicting implementations of trait `From<E>` for type `E2```). See [User-defined error
conversion](#user-defined-error-conversion) for the exact diagnostics and the
current constraints (the trait must be declared, generic `From` impls are not
selected, and several sources into one target are not yet supported).

#### Panic behavior

`unwrap()` and `expect(msg)` call `kova_panic` + `exit(1)` on Err.
`unwrap_or` / `unwrap_or_else` never panic. `map` / `map_err` /
`and_then` / `or_else` / `inspect` / `inspect_err` never panic.

#### Consumption

All Result methods take the receiver by value: the Result's representation
is copied into the method's frame. Closures passed to `unwrap_or_else` / `map` / `map_err` /
`and_then` / `or_else` / `inspect` / `inspect_err` are called only
when needed (Ok for `map`/`and_then`/`inspect`; Err for
`unwrap_or_else`/`map_err`/`or_else`/`inspect_err`). The closure's
return type must be compatible with the method's output type.

#### Nested and generic results

`Result<Result<i32, String>, String>`, `Result<Option<i32>, String>`,
and `Result<(), i32>` are all supported. The `Ok`/`Err` constructors
produce `Result<T, ()>` / `Result<(), E>` by default; the compiler
coerces to the target type via field-level rebuilding (including
recursive rebuilding for nested Result/Option and `&str` → `String`
field coercion).

Nested generic payloads may also be written with an explicit type-argument
list, e.g. `Ok[Option<i32>, String](Some[i32](5))` or `Ok[Option<i32>,
String](None[i32])`.

### `std::string`

| Function | Signature | Behavior |
|----------|-----------|----------|
| `is_ascii(s)` | `&str -> bool` | True iff every byte in `s` is in `0x00..0x7F`. Empty strings are ASCII. |
| `is_valid_utf8(s)` | `&str -> bool` | Validates `s` against RFC 3629. Rejects overlongs, surrogates (`U+D800..U+DFFF`), code points above `U+10FFFF`, truncated sequences, and invalid continuation bytes. Empty input is valid. |
| `utf8_char_count(s)` | `&str -> i64` | Returns the number of Unicode scalar values in `s`, or `-1` if `s` is not valid UTF-8. |
| `bytes_to_string(s)` | `&str -> String` | Allocates an owned copy of `s` if `s` is valid UTF-8; otherwise returns an empty `String`. |

These functions are written in pure Kova (in `std/string.kova`) using
only the byte-level built-ins `byte_at` and `byte_len`. The compiler
also exposes the same names as global built-ins (which lower directly
to runtime helpers `kova_str_is_ascii`, `kova_is_valid_utf8`, and
`kova_utf8_char_count`) — the library versions are the canonical
public API and are emitted by the compiler's normal pipeline.

### String methods

| Method | Receiver | Result | Notes |
|--------|----------|--------|-------|
| `len_bytes()` | `String` / `&str` | `i64` | Number of bytes (not chars). |
| `byte_at(i)` | `String` / `&str` | `u8` | Bounds-checked byte access. |
| `is_ascii()` | `String` / `&str` | `bool` | True iff every byte is in `0x00..0x7F`. |
| `is_valid_utf8()` | `String` / `&str` | `bool` | RFC 3629 validation. |
| `chars()` | `String` / `&str` | `&str` (identity view) | Returns the receiver so `for ch in text.chars() { ... }` performs UTF-8 scalar iteration. |
| `concat(other)` | `String` | `String` | Concatenation. |
| `push_str(other)` | `String` | `()` | In-place append. |
| `eq(other)` | `String` / `&str` | `bool` | Byte equality. |
| `startswith(p)` / `endswith(p)` | `String` / `&str` | `bool` | Prefix/suffix tests. |
| `contains(p)` | `String` / `&str` | `bool` | Substring search. |
| `find(p)` | `String` / `&str` | `i64` | Returns byte index or `-1`. |
| `trim()` / `trim_start()` / `trim_end()` | `String` / `&str` | `String` | Whitespace trimming. |
| `to_lower()` / `to_upper()` | `String` / `&str` | `String` | ASCII case folding. |
| `replace(old, new)` | `String` / `&str` | `String` | Replace all occurrences. |
| `repeat(n)` | `String` / `&str` | `String` | Repeat `n` times. |
| `split(d)` | `String` / `&str` | `Vec<&str>` | Split on delimiter. |
| `strip_prefix(p)` / `strip_suffix(p)` | `String` / `&str` | `String` | Strip prefix/suffix if present. |
| `as_bytes()` | `String` / `&str` | `&str` | View as raw bytes. |
| `find_byte(b)` | `String` / `&str` | `i64` | Index of first occurrence of byte. |
| `count_byte(b)` | `String` / `&str` | `i64` | Count occurrences of byte. |

### `String::from_utf8`

```kova
let s = String::from_utf8(bytes);   // bytes: &str/String
```

Validates the input as UTF-8 and returns an owned `String` containing
a fresh copy of the bytes. If the bytes are not valid UTF-8, returns
a `String` with `len_bytes() == 0` — call `is_valid_utf8` first if
you need to distinguish the error case.

### Unicode scalar iteration

```kova
for ch in "café".chars() {
    // ch has type char (i32); one iteration per Unicode scalar value
}
```

The for-loop emitter decodes UTF-8 byte sequences into Unicode scalar
values via the runtime helper `kova_utf8_decode_at(ptr, len, pos,
&codepoint)`, which returns the number of bytes consumed (1..4) and
writes the codepoint to the output parameter. The loop advances by
that amount, so a 4-byte emoji yields one iteration, not four.

This is **scalar value** iteration, not grapheme-cluster iteration.
Combining marks and emoji ZWJ sequences yield one iteration per scalar
value (e.g. `é` is one scalar in NFC but two in NFD; `👨‍👩‍👧` is five
scalars). Full grapheme segmentation is not provided.

### `std::collections`

| Function | Signature | Behavior |
|----------|-----------|----------|
| `reverse_i32(v)` | `Vec<i32> -> Vec<i32>` | Returns a new `Vec<i32>` with elements in reverse order. Consumes the input. |
| `sum(v)` | `Vec<i32> -> i32` | Returns the sum of elements (0 for empty). |
| `max(v)` | `Vec<i32> -> i32` | Maximum element, or 0 for empty. |
| `min(v)` | `Vec<i32> -> i32` | Minimum element, or 0 for empty. |

### `std::io`

The standard I/O module provides access to the three standard streams
(stdin, stdout, stderr) plus byte-level read/write helpers. The
implementation wraps the runtime helpers `kova_io_read_line`,
`kova_io_read_all`, `kova_io_eof`, `kova_io_write_bytes`, and the
`print`/`println`/`eprint`/`eprintln` built-ins. Public functions are
written in Kova (in `std/io.kova`) and lowered through the normal
compiler pipeline.

| Function | Signature | Behavior |
|----------|-----------|----------|
| `print(s)` | `&str -> ()` | Write `s` to stdout without a trailing newline. |
| `println(s)` | `&str -> ()` | Write `s` to stdout followed by a newline. |
| `eprint(s)` | `&str -> ()` | Write `s` to stderr without a trailing newline. |
| `eprintln(s)` | `&str -> ()` | Write `s` to stderr followed by a newline. |
| `write_bytes(bytes)` | `&str -> i64` | Write raw bytes to stdout. Returns the number of bytes written (may be less than the input length on error). Does not interpret the bytes as UTF-8 — embedded NUL bytes are preserved. |
| `read_line()` | `-> String` | **(legacy)** Read a single line from stdin (trailing newline stripped). Returns an empty String at EOF. Cannot distinguish an empty input line from EOF. |
| `read_line_result()` | `-> Result<Option<String>, i32>` | **(recommended)** Read a line, EOF, or I/O error as a typed result. See below. |
| `read_all()` | `-> String` | Read the entire stdin stream into a String. Returns an empty String at EOF or on read error. Embedded NUL bytes are preserved. |
| `eof()` | `-> bool` | **(legacy)** Peek at stdin EOF state. May report false even after EOF due to stdio buffering; prefer `read_line_result()` for reliable detection. |

#### EOF semantics — `read_line_result()`

`read_line_result() -> Result<Option<String>, i32>` distinguishes three
states without relying on a stale EOF flag:

| Return value | Meaning |
|--------------|---------|
| `Ok(Some(line))` | A line was read. `line` may be empty (e.g. user pressed Enter on an empty line). Trailing newline and any trailing `'\r'` (CRLF) are stripped. |
| `Ok(None)` | End of stdin reached. Subsequent calls return `Ok(None)` repeatedly (idempotent). |
| `Err(errno)` | I/O error. `errno` is a `KOVA_IO_ERR_*` code (see `std::fs`). |

This API does NOT rely on a stale `eof()` flag — each call probes the
stream and returns the appropriate status from a single `getline()`.
Empty lines are distinguishable from EOF, and buffered reads preserve
unread input across calls.

Example:

```kova
use std::io;
fn main() {
    loop {
        let r = io::read_line_result();
        if r.is_err() {
            io::eprintln("error");
            break;
        }
        let opt = r.unwrap();
        if opt.is_none() {
            io::println("EOF");
            break;
        }
        let line = opt.unwrap();
        io::println(line);
    }
}
```

#### EOF semantics — legacy `read_line()` / `eof()`

`read_line()` returns an empty String at EOF. An empty line on stdin
(`\n` alone) also yields an empty String after newline stripping, so to
distinguish the two cases, call `eof()` before calling `read_line()`,
or — better — use `read_line_result()`.

#### Binary vs. text I/O

Text I/O (`print`, `println`, `read_line`) preserves UTF-8 byte
sequences but does not validate them — embedded NUL bytes are
preserved. The `byte_len(s)` and `byte_at(s, i)` built-ins give direct
access to the raw bytes. Use `string::is_valid_utf8(s)` to validate
input before treating it as text.

### `std::fs`

The filesystem module provides both a Result-aware API (recommended
for new code) and a legacy boolean-returning API (preserved for
backward compatibility). The implementation is in `std/fs.kova`.

#### Result-aware API (recommended)

These functions return Kova's built-in `Result<T, i32>` type. The `i32`
error code is a stable KOVA_IO_ERR_* constant (see below). On success,
`read_to_string` returns `Ok(string)` and `write_string`/`append_string`
return `Ok(bytes_written)`.

| Function | Signature | Behavior |
|----------|-----------|----------|
| `read_to_string(path)` | `&str -> Result<String, i32>` | Read the entire file as a String. Returns `Ok(string)` on success or `Err(errno_code)` on failure. |
| `write_string(path, content)` | `&str, &str -> Result<i32, i32>` | Write `content` to `path` (overwrites). Returns `Ok(bytes_written)` or `Err(errno_code)`. |
| `append_string(path, content)` | `&str, &str -> Result<i32, i32>` | Append `content` to `path` (creates if missing). Returns `Ok(bytes_written)` or `Err(errno_code)`. |

Error codes (returned as the `Err` value):
- `0` — success
- `1` — file not found (`ENOENT`)
- `2` — permission denied (`EACCES` / `EISDIR`)
- `3` — invalid path (`ENAMETOOLONG` / `EINVAL` / `ENOTDIR`)
- `4` — generic I/O error
- `5` — out of memory
- `255` — unmapped errno

#### Legacy API (preserved for backward compat)

These functions return primitives or empty strings on failure and
cannot distinguish a successful empty result from an error. Prefer
the Result-aware API above for new code.

| Function | Signature | Behavior |
|----------|-----------|----------|
| `read_to_string_legacy(path)` | `&str -> String` | Read entire file. Returns empty String on any error. |
| `write_string_legacy(path, content)` | `&str, &str -> i32` | Write `content` to `path`. Returns 0 on success, non-zero on error. |
| `append_string_legacy(path, content)` | `&str, &str -> i32` | Append `content` to `path`. Returns 0 on success, non-zero on error. |
| `exists(path)` | `&str -> bool` | Returns true if `path` exists (as a file or directory). |
| `file_size(path)` | `&str -> i64` | Returns the file size in bytes, or `-1` on error. |
| `remove(path)` | `&str -> i32` | Delete the file at `path`. Returns 0 on success, non-zero on error. |
| `mkdir(path)` | `&str -> i32` | Create a directory at `path` (permissions 0755). Returns 0 on success, non-zero on error (e.g. directory already exists). |
| `rename(old, new)` | `&str, &str -> i32` | Rename `old` to `new`. Returns 0 on success, non-zero on error. |

Error handling: file operations return primitive integers or booleans
rather than `Result<T, E>` to match the existing runtime API. Callers
should check the return value of every operation. The `read_to_string`
helper returns an empty String on error — call `exists()` first if you
need to distinguish the error case from a legitimately empty file.

### Module import search order

The compiler resolves `use std::<name>;` (single-segment) and
`use std::<a>::<b>::<c>;` (multi-segment) by searching the following
locations, in order:

1. `$KOVA_STD/<a>/<b>/<c>.kova` (or `$KOVA_STD/<a>/<b>/<c>/mod.kova`)
2. `<exe-dir>/std/<a>/<b>/<c>.kova` — the `std/` directory beside the running
   executable (plus the installed layouts `<exe-dir>/../std` and
   `<exe-dir>/../share/kova/std`)
3. `<build-root>/std/<a>/<b>/<c>.kova` — the project root baked in by the
   Makefile, so a relocated binary still finds its standard library
4. `<cwd>/std/<a>/<b>/<c>.kova` walking up to 8 parent directories
5. `/usr/local/share/kova/std/<a>/<b>/<c>.kova`

Only steps 4-5 consult the working directory, and they are fallbacks: a program
that imports the standard library compiles and runs from any directory, and when
nothing matches the diagnostic lists every path that was searched.

For single-segment `use std::string;`, `<a> = "string"` so it looks
for `std/string.kova`. For two-segment `use std::net::tcp;`, `<a>/<b>
= "net/tcp"` so it looks for `std/net/tcp.kova`. For three-segment
`use std::crypto::hash::sha256;`, it looks for
`std/crypto/hash/sha256.kova`. The full multi-segment path is
preserved as the module's FullPath (e.g. `std::crypto::hash::sha256`),
and exported functions are accessed as
`sha256::block_size()` — the last segment is the local name.

Unknown multi-segment modules produce a clear error:
`standard-library module 'std::net/nonexistent' not found`.

Import cycles are detected and reported, not silently deduplicated. The
modloader tracks every module as Unseen / Loading / Loaded (plus a Failed
state) and keeps the active import stack; a module reached while it is still
*loading* is a cycle. Direct (`a -> a`), two-module, and longer cycles are
rejected with the full chain and the source location of the offending `mod`
declaration:

```
error: import cycle detected: a.kova -> b.kova -> a.kova
```

Reaching a module that is already *loaded* is not a cycle, so a diamond
(`a -> c` and `b -> c`) and a repeated `mod a;` declaration stay valid. See
`tests/acceptance/program5_*`.

The same check covers the **directory-walk entry mode** - `kova check <dir>` for
a directory with no `main.kova`/`lib.kova` and no `kova.toml`, i.e. a nova
whose modules are found by walking the directory rather than from an entry
file. That walk is deliberately flat (it never follows a `mod` declaration, so
it can never recurse), but the walked files' import graph is validated with the
same Unseen/Loading/Loaded/Failed states, so a cycle written in this layout is
now rejected with the same chain and location instead of type-checking as
`OK: 1 file(s) type-checked`:

```
error: import cycle detected: a.kova -> b.kova -> a.kova
```

Only imports between files inside the walked directory are followed, and the
module list itself is unchanged (every file is still loaded once, under its
path-derived module name), so shared dependencies and repeated `mod`
declarations stay valid in this mode too. A walked file whose `mod` cannot be
resolved is reported with the same `module 'x' not found: no x.kova or
x/mod.kova found` diagnostic entry-file mode produces — the walk still does not
*follow* it (a missing file has no import edge, so nothing is loaded and no
cycle is invented), but the broken reference is no longer ignored. The directory cases
`tests/integration/test_import_cycle_walk` (mutual cycle) and
`tests/integration/test_import_cycle_walk_self` (self-import) are the
walk-mode companions of the entry-file fixtures
`test_import_cycle_{self,mutual,three,nested}`.

The walk resolves the **standard library** as well. A `use std.X;` in a walked
file is loaded through the same `findStdModuleFile` + `loadModule` path the
entry-file loader uses, at module path `std::X`, so a library-style nova - one
with neither an entry file nor a `main.kova`/`lib.kova` - can use `std` without
being rewritten as an entry-file nova:

```sh
$ kova check <dir>          # dir holds only x.kova: `use std::io;` + a library fn
OK: 1 file(s) type-checked
$ kova run <dir>            # and the nova's own main builds and runs
walk mode can use std::io
```

Before that, the walk parsed only the files it found and left `use std.X;` to
the type checker, which has no module named `std` in the flat module list, so
the identical nova was rejected with `error: unresolved module path: std`
while the same `use std::io;` inside an entry file type-checked. Two properties
are what make sharing the machinery safe, and both are pinned by tests:

- **the same diagnostic in both modes.** An unknown `std.nope` is reported with
  the same message and the same source span in either entry mode
  (`standard-library module 'std::nope' not found: no std/nope.kova or
  std/nope/mod.kova found`, pointing at the `use`);
- **bounded, like entry-file mode.** A std module that `mod`-imports a name only
  the nova has is resolved next to the *std* file, so the nova's same-named
  file is not pulled into the std module and no cycle is invented; a cyclic pair
  inside the `std` directory is reported as an ordinary
  `import cycle detected: ...` instead of being followed forever; and two walked
  files that both `use std::io;` add one `std::io` to the module list.

The directory cases `tests/integration/test_walk_std_use` (positive - the nova
is type-checked, linked and run) and `test_walk_std_unknown` (negative) cover
this mode end to end; the loader behaviour is pinned by
`pkg/modloader/walk_std_test.go`.

A `mod` declaration that resolves to something the compiler cannot read as a
file fails with a single, single-line message that names the failing operation
and the path exactly once. The common cause is a *directory* named `foo.kova/`
sitting where the module file was expected (a denied read produces the same
shape):

```
error: failed to load module 'child': read /abs/path/child.kova: is a directory
```

`failed to load module 'child'` is the importer's context -- it says *which*
import failed -- while `read <path>: is a directory` is `os.ReadFile`'s own
`*fs.PathError`. `pkg/source.Read` returns that error unchanged; it used to
re-prefix it with `fmt.Errorf("read %s: %w", path, err)`, which printed the
operation and the path twice
(`read child.kova: read child.kova: is a directory`). Because the underlying
`*fs.PathError` is returned untouched, `errors.Is(err, fs.ErrNotExist)` still
classifies a missing file for callers that inspect the error. Regression
evidence: the directory case `tests/integration/test_module_read_error/` (the
module name resolves to a directory) and `pkg/source`'s
`TestReadDirectoryErrorIsNotDoublePrefixed` /
`TestReadMissingFile` unit tests, which assert the exact strings.

For user-defined modules, `mod foo;` declarations are resolved
relative to the current file's directory (`./foo.kova` or
`./foo/mod.kova`). Nested user modules work via the directory form:
`mod utils;` inside `main.kova` loads `./utils/mod.kova` (or
`./utils.kova`), and a `mod sub;` inside `utils/mod.kova` loads
`./utils/sub.kova` — see `tests/integration/user_nested_mod/` for a
worked example.

An **inline module** declares the module in place, with no file to resolve:

```kova
mod inner {
    pub fn helper() -> i32 { return 7; }
    pub struct P { pub v: i32 }
}

fn main() -> i32 {
    println(inner::helper());
    let p = inner::P { v: 5 };
    println(p.v);
    return 0;
}
```

The body is a list of **items**, not statements, and it becomes a real module
named after the declaration, so its items are reached as `inner::helper` and
`inner::P` exactly like the items of a file module. Inline modules nest
(`mod outer { mod deep { .. } }` gives `outer::deep::three()`), a body may `use`
other modules, and the loader descends into a body to resolve the imports it
declares, each relative to the declaring file exactly as the top-level spelling
is: a `mod foo;` written *inside* a body loads the sibling `foo.kova` (or
`foo/mod.kova`) and registers it under the nova-relative name `foo`, so the
body's `foo::item` resolves, and a `use std::io;` written inside a body loads
`std/io.kova` as `std::io` just as the top-level spelling does. A nested
`mod foo;` whose file is absent is a broken reference like any other, reported at
the nested declaration with `module 'foo' not found: no foo.kova or
foo/mod.kova found`. The body is expanded before the macro passes, so an
`@derive` or an attribute inside an inline body is expanded like one in a file.

A name written inside a body is resolved **relative to the module the body belongs
to**, which matters as soon as that module is nested inside another one. The body
of `mod wrap { .. }` written in `a.kova` is the module `a::wrap`, so its `shout`
is registered as `a::wrap::shout`, while the body of `a.kova` itself -- the module
`a` -- writes the call as `wrap::shout`. The lookup used to try that path as
written and then fall back to its *last segment*, which in `a.kova` is the
unrelated `a::shout`:

```kova
// a.kova
mod wrap { pub fn shout() -> i32 { return 31; } }
pub fn shout() -> i32 { return wrap::shout() + 100; }
```

`wrap::shout()` called `a::shout`, which called itself: `./kova check` accepted the
program and `./kova run` died of a stack overflow (exit status 255) instead of
printing `131`. A qualified name is now tried relative to the module being checked
and each of its ancestors before the nova-relative spelling, so the innermost
module scope wins and the enclosing module's same-named item can no longer shadow
a nested module's item -- the order a single-segment name already follows. The
rule covers the qualified spellings that share the lookup: a `const` (`wrap::N`
folds to the nested module's constant even when the enclosing module declares an
`N` of its own) and a compile-time array length (`[i32; wrap::N]`). Regression
evidence: `tests/integration/test_inline_mod_shadow` (prints `131`, `31`, `7`, `7`,
`7`; on the pre-fix compiler that program exits 255) and the `pkg/sema` unit tests
`TestQualifiedCandidatesOrder`, `TestNestedInlineModuleCallResolvesToNestedModule`
(which pins that `a::shout` and `a::wrap::shout` keep distinct LLVM symbols,
`kova_a_shout` and `kova_a__wrap_shout`) and
`TestQualifiedConstInNestedInlineModule`.

Two things the loader must not do with an inline body, both of which used to
make the spelling unusable: the body has no file, so no
`inner.kova`/`inner/mod.kova` lookup happens (it reported `module 'inner' not
found: no inner.kova or inner/mod.kova found` for a body written right there in
the source), and the body is not a statement block (reading it with the statement
parser produced three cascading `expected expression` errors for `pub`, `fn` and
`->`). Declaring the same module name twice in one place is reported at the
second declaration: `duplicate module "inner": a module of that name is already
declared`. Regression evidence: `tests/integration/test_inline_mod` (qualified
calls, a struct literal, a nested inline module), `tests/integration/test_inline_mod_file_mod`
and `test_inline_mod_std_use` (a body's `mod util;` and `use std::io;` resolve,
and `test_inline_mod_missing` reports a nested `mod` with no file), and the
`pkg/modloader` tests `TestLoadInlineModuleIsNotLookedUpAsAFile`,
`TestLoadWalkInlineModuleIsNotLookedUpAsAFile`,
`TestLoadInlineModuleKeepsFileModuleResolutionWorking` and the seven
`TestLoad{,Walk}InlineBody*` cases in `pkg/modloader/inline_mod_nested_test.go`.

A `mod foo;` whose file/directory does not exist is reported **at the
declaration**, in both entry modes, rather than being skipped:

```
error: module 'nope' not found: no nope.kova or nope/mod.kova found
  | mod nope;
  | ^
```

The entry file itself is still loaded — only the unresolvable import is dropped —
so the remaining declarations are read as usual. This used to be silently
accepted: `pkg/parser` stored the module *name* in `ModDecl.Path` (`mod nope;` →
`Path = "nope"`) and the loader read any non-empty `Path` as "this import is
resolved elsewhere, skip it", which made the module-not-found branch unreachable
for every ordinary `mod` declaration. A nova in an otherwise empty directory
therefore type-checked as `OK: 1 file(s) type-checked` (exit 0) with an import
that does not exist, and if the ignored module was later used the only
diagnostic was `unknown function f` at the call site, which never named the
missing module. Because the failure now happens while loading, the reader gets
that one clear message instead of the cascade. The declaration is also the
location, so a file with several imports points at the one that is broken; a
sibling module that does exist (`mod ok;` next to `mod nope;`) still loads
normally. Regression evidence: `tests/integration/test_mod_not_found` (the
declaration alone), `test_mod_not_found_used` (a missing module that is used),
`test_mod_not_found_walk` (the same in the directory-walk entry mode), and the
`pkg/modloader` tests `TestLoadWithMissingSubmodule`,
`TestLoadMissingModuleUsedLaterNamesTheModule`,
`TestLoadWalkMissingModuleIsReportedOncePerDeclaration`,
`TestLoadMissingModuleDoesNotBreakResolvableNeighbours`.

A file reached through more than one `mod` declaration is loaded and registered
**once**. `mod` resolution is directory-based, so `mod a;` in `b.kova` and
`mod a;` in `main.kova` both resolve to the same root-level `a.kova`. The module
path is derived from where the file actually lives in the nova — its
nova-relative path, with `foo/mod.kova` mapping to its directory `foo` and
`main.kova`/`lib.kova` to the root module — not from the importing module.
Deriving `a` from main's declaration but `b::a` from b's read, parsed and
registered that one file twice, and the resolver then rejected its declarations
with a spurious `duplicate type T`, so an ordinary three-module program in which
each module names the module it imports — and any diamond whose shared module
declares a type — could not be compiled at all. Because the path comes from the
file's location it is independent of which declaration is visited first, so
`use a::T` resolves from either importer. Regression evidence:
`tests/integration/test_sibling_module_import/` (`b.kova` declares `mod a;` and
`main.kova` declares `mod a;` and `mod b;`; the program prints the dispatched
`dyn T` value) and `tests/integration/test_shared_module_diamond/` (two sibling
modules each import one shared module that declares a struct), plus the
`pkg/modloader` tests `TestLoadSiblingImportLoadsSharedFileOnce`,
`TestLoadSiblingImportIsOrderIndependent`,
`TestLoadSharedDependencyWithTypeIsLoadedOnce` and
`TestLoadDirectorySubmoduleKeepsItsDirectoryName`.

### Visibility rules

| Visibility | Accessible inside same module | Accessible from importers |
|------------|-------------------------------|---------------------------|
| `pub fn` / `pub struct` / `pub const` | yes | yes |
| `fn` / `struct` / `const` (no `pub`) | yes | **no** — compiler rejects `module::private_func()` with "function X is private and cannot be accessed from module Y" |

Methods inside `impl` blocks are accessed via their owner type's
namespace (e.g. `Stack::new[i32]()`) and follow the type's visibility,
not the method's. A `pub struct Stack { ... }` with `impl Stack {
fn new() -> Stack { ... } }` is callable as `Stack::new(...)` from
any importer.

### `Vec<T>` methods (built-in)

| Method | Signature | Notes |
|--------|-----------|-------|
| `push(x)` | `T -> ()` | Append, growing capacity as needed. |
| `pop()` | `-> T` | Remove and return last (panics if empty). |
| `len()` | `-> usize` | Current length. |
| `is_empty()` | `-> bool` | `len() == 0`. |
| `get(i)` | `i64 -> T` | Bounds-checked element access. |
| `contains(x)` | `T -> bool` | Linear search. |
| `index_of(x)` | `T -> i64` | First matching index, or `-1`. |
| `first()` / `last()` | `-> Option<T>` | First/last element. |
| `map(closure)` | `fn(T) -> U  ->  Vec<U>` | Apply transformation, return new Vec. |
| `filter(closure)` | `fn(T) -> bool  ->  Vec<T>` | Keep elements satisfying predicate. |
| `fold(init, closure)` | `A, fn(A, T) -> A  ->  A` | Left-fold with explicit initial accumulator. |

#### Closure parameter types — contextual inference

Kova supports **contextual (bidirectional) closure parameter type
inference**. When a closure is passed directly to a function whose
parameter has a known callable type (`fn(T) -> U` or a closure trait),
the closure's parameters can be omitted and are inferred from the
expected signature. For example:

```kova
fn apply(value: i32, op: fn(i32) -> i32) -> i32 {
    return op(value)
}

fn main() {
    // x's type (i32) is inferred from op: fn(i32) -> i32
    let r = apply(21, |x| x * 2)
}
```

The same inference applies to `Vec.map`, `Vec.filter`, and `Vec.fold`:

```kova
let doubled = vec.map(|x| x * 2)            // x: i32 inferred from Vec<i32>
let positives = vec.filter(|x| x > 0)       // x: i32 inferred
let total = vec.fold(0, |acc, x| acc + x)   // acc: i32, x: i32 inferred
```

Closures used outside an inference context (e.g. `let f = |x| x` with
no surrounding call) currently default to `x: ()` — they cannot have
their types inferred. Annotate them explicitly:

```kova
let f: fn(i32) -> i32 = |x| x * 2  // explicit annotation
let g = |x: i32| x * 2             // or annotate inside the closure
```

The closure return type is always inferred from the body. A type
mismatch inside the closure body (e.g. comparing `x: i32` to a `&str`
literal) produces a normal type-checking error.

#### Capturing closures

`map`/`filter`/`fold` accept both non-capturing closures (lowered as
function pointers) and `move`-capturing closures (lowered as fat
pointers `{ fn_ptr, env_ptr }`). The emitter handles both cases.

#### Iterator abstraction

Kova does not yet have a public `Iterator` trait. The reusable
iteration abstraction is the for-loop protocol: the for-loop emitter
in `pkg/codegen/llvm/emitter_statements.go` handles `&str`/`String`,
fixed-size arrays, and `Vec<T>` directly via index-based or
UTF-8-position-based loops. `map`/`filter`/`fold` are lowered
inline (they do not require an `Iterator` trait). A future revision
will introduce a public `Iterator` trait so user-defined collections
can participate in the same protocol.

### Byte-level operations

| Function | Signature | Notes |
|----------|-----------|-------|
| `byte_at(s, i)` | `&str, i64 -> u8` | Bounds-checked byte access. |
| `byte_len(s)` | `&str -> i64` | Byte length. |
| `bytes_equal(a, b)` | `&str, &str -> bool` | Byte equality. |
| `bytes_copy(dst, src, n)` | `*u8, &str, i64 -> ()` | `memcpy`-like. |
| `bytes_fill(dst, n, val)` | `*u8, i64, u8 -> ()` | `memset`-like. |
| `find_byte(s, b)` | `&str, u8 -> i64` | First index of byte, or `-1`. |
| `count_byte(s, b)` | `&str, u8 -> i64` | Count of byte. |

Byte indexing (`s.byte_at(i)`) returns a `u8`; the `chars()` iterator
returns a `char` (i32 codepoint). They are different operations:
`"café".byte_at(3)` returns `195` (the first byte of `é`), while
iterating `chars()` of `"café"` yields four values: `99, 97, 102, 233`.

The index spelling `s[i]` is a *byte* offset as well: `s[i]` is the byte at
offset `i`, zero-extended to the declared result type `char` (i32). It is
therefore a byte view rather than a Unicode scalar decode — on a multibyte
string an offset can land on a UTF-8 continuation byte, and the `char` is that
byte's value (`"aébc"[1]` is `195`, the first byte of `é`, not `233`, and
`"aébc"[2]` is the continuation byte `169`). `byte_at(s, i)` is the named
accessor for the same operation (it returns a `u8`), and `chars()` is the
iterator that decodes scalars. Every integer index width is accepted — the
backend widens the index exactly like an array index — and both the `&str`
(`{ i8*, i64 }`) and `String` (`{ i8*, i64, i64 }`) layouts take the same path.
An offset at or past `byte_len(s)`, or a negative one (the comparison is
unsigned, so a negative index reads as a huge offset), is a run-time panic
rather than a read past the string's buffer:

```
kova: panic: string index out of range at <file>:<line>:<col>: the index is not a valid byte offset into the string
```

`./kova check` still succeeds for such a program — the length is only known at
run time for a borrowed string — so the failure is a panic with a non-zero exit
status, like a non-exhaustive `match`. The reference fixtures are
`tests/integration/test_string_index` and `test_string_index_multibyte`
(positive), and `test_string_index_out_of_range`,
`test_string_index_negative` and `test_string_index_literal_out_of_range`
(runtime panic).

### UTF-8 boundary reference

| Code point | Bytes | Example |
|------------|-------|---------|
| `U+0000..U+007F` (ASCII) | 1 | `'A'` = 0x41 |
| `U+0080..U+07FF` | 2 | `é` = 0xC3 0xA9 |
| `U+0800..U+FFFF` (excl. surrogates) | 3 | `世` = 0xE4 0xB8 0x96 |
| `U+10000..U+10FFFF` | 4 | `🌍` = 0xF0 0x9F 0x8C 0x8D |

Rejected by `is_valid_utf8`:
- Leading bytes `0x80..0xC1` (continuation bytes or overlong)
- Leading bytes `0xF5..0xFF` (would exceed `U+10FFFF`)
- Continuation bytes outside `0x80..0xBF`
- Truncated sequences (input ends mid-multibyte)
- Overlong encodings (e.g. `0xC0 0x80` for `U+0000`)
- Surrogate code points `U+D800..U+DFFF` (encoded as `0xED 0xA0 0x80`..`0xED 0xBF 0xBF`)
- Code points above `U+10FFFF` (e.g. `0xF4 0x90 0x80 0x80` for `U+110000`)

---

## Six-Feature Completion Checklist

The six features below were implemented, run end to end, and audited. Each row
names the concrete evidence a reader can re-run from the repository root.
Reproducing the whole checklist takes four commands:

```sh
go test ./...                    # Go unit tests, all packages
./tests/run_integration.sh       # prints its own "Results: N passed, 0 failed" line
./tests/run_acceptance.sh        # 57 passed, 0 failed (the programs below)
make examples                    # 20 example programs (single-file + multi-file novas)
```

| # | Feature | Status | Evidence to run | Constraints still tracked |
| :-: | --- | :-: | --- | --- |
| 1 | Explicit generic enum constructors (`Ok[i32, String](42)`, `Some[i32](7)`, `None[i32]`, `Ok::<i32, String>(42)`) | ✅ | `tests/acceptance/program1_*`, `tests/integration/test_generic_ctor_*` (explicit, angle, nested, arity, payload, unknown, ambiguous, **generic-function and cross-module runtime cases**), `pkg/sema` unit tests | an unknown type argument is reported at the type's own span (see the diagnostic row below) |
| 2 | User-defined enum payloads (unit / 1-field / multi-field / nested / generic / imported) | ✅ | `tests/acceptance/program2_*` (match in the owner module and in the importing module), `test_enum_payload_*`, `test_match_scrutinee_once` (one evaluation per `match`), `test_enum_payload_move` (a `String` payload moved out of a variant, read twice, and rebuilt in a loop) | recursive payloads must be indirected; a type that stores itself by value is rejected at check time (see the inline-recursion row below); Kova has no borrow checker (see the memory section), so a payload binding is a reference-counted read rather than a move the compiler enforces — binding never invalidates the scrutinee |
| 3 | Match exhaustiveness over finite enum/`Option`/`Result` scrutinees | ✅ | `tests/acceptance/program3_*`, `test_exhaustive_*`, `test_match_arity_no_cascade` | dead-arm diagnostics are warnings; a rejected pattern suppresses the derived warnings for its whole match; a pattern form the checker does not implement is reported as `unsupported pattern form` and never treated as a catch-all, and a *range* (`1..=5`) is not a pattern form at all — it is rejected at its span (`expected '=>', found ..=`, since `..`/`..=` in pattern position is only the rest element of a tuple/enum-variant pattern) — so write `n if n >= 1 && n <= 5` instead |
| 4 | User-defined error conversion (`?` + `trait From[T]` / `impl From<E> for E2`) | ✅ | `tests/acceptance/program4_*`, `tests/integration/test_from_*` (positive and negative), `pkg/sema/checker_from*_test.go`, `pkg/e2e/e2e_from_test.go` | generic `From` impls **are** selected at `?` (instantiated per concrete source type — see the constraints below), and the one rule that looks like a limit is deliberate: when two equally specific conversions match one `?` site the program is rejected (`E-CONV-001`) instead of picking one |
| 5 | Import cycle detection (direct / 2-module / 3-module, with chain + location) | ✅ | `tests/acceptance/program5_*`, `pkg/modloader` unit tests | only imports *between the files the walk found* are followed, so a `mod` resolving outside the walked directory is not part of that nova (such a `mod` is still *reported* as `module 'x' not found` at its declaration, in both entry modes — see the missing-`mod` row below — it is just never followed) |
| 6 | Reliable EOF semantics (`io::read_line_result()`) | ✅ | `tests/acceptance/program6_*`, `e2e_io_rlr_*` | `read_line()` / `eof()` remain legacy |
| — | The directory-walk entry mode (`kova check <dir>`, i.e. a nova with no `main.kova`/`lib.kova`) resolves the standard library: a `use std.X;` in a walked file loads `std/X.kova` (or `std/X/mod.kova`) as the module `std::X`, so a library-style nova can use `std` instead of failing with `unresolved module path: std`; an unknown `std.nope` gets the same source-spanned `standard-library module 'std::nope' not found: …` diagnostic as in entry-file mode, and the resolution stays bounded (a std module that `mod`-imports a name only the nova has invents no cycle; a cyclic pair inside the `std` directory is reported as an ordinary `import cycle detected: …`; two walked files importing one std module add it once) | ✅ | `tests/integration/test_walk_std_use` (positive: checked, linked and run), `tests/integration/test_walk_std_unknown` (negative), `pkg/modloader/walk_std_test.go`, `pkg/modloader/std_search_test.go` | the *search path* for the std directory is independent of the cwd (see the standard-library search row below); `KOVA_STD` still overrides every candidate |
| — | A `mod foo;` whose file/directory is absent is a broken reference, reported at the declaration with `module 'foo' not found: no foo.kova or foo/mod.kova found` in **both** entry modes (the entry file is still loaded, and in the walk mode the import is still never followed, so no cycle is invented for it) | ✅ | `tests/integration/test_mod_not_found`, `test_mod_not_found_used`, `test_mod_not_found_walk` (all negative), `pkg/modloader/TestLoadWithMissingSubmodule`, `TestLoadMissingModuleUsedLaterNamesTheModule`, `TestLoadWalkMissingModuleIsReportedOncePerDeclaration` | `ModDecl.Path` was removed from the AST: the grammar has no explicit-path `mod` spelling, so "an import that is resolved elsewhere" never existed |
| — | One source file reached through several `mod` declarations is loaded and registered **once**: the module path is derived from the file's nova-relative location (`foo/mod.kova` → `foo`, `main.kova`/`lib.kova` → the root module), not from the importing module, so `main.kova`'s `mod a;` and `b.kova`'s `mod a;` both name the root-level `a.kova` "a" and it is read, parsed and registered once | ✅ | `tests/integration/test_sibling_module_import/`, `tests/integration/test_shared_module_diamond/` (both positive), `pkg/modloader/TestLoadSiblingImportLoadsSharedFileOnce`, `TestLoadSiblingImportIsOrderIndependent`, `TestLoadSharedDependencyWithTypeIsLoadedOnce`, `TestLoadDirectorySubmoduleKeepsItsDirectoryName`, `TestLoadSharedDependencyIsNotACycle` | a three-module program in which each module names the module it imports, and a diamond whose shared module declares a type, used to be rejected with a spurious `duplicate type`; a shared file is now one module named after its location (`c`), not one per importer (`a::c`, `b::c`) |
| — | A `use` declaration is a tree and every member of it is imported: groups (`use std::{io, fs};`), aliases (`use std::string as str_util;`), the `self` member (`use std::{io::{self, print}};` binds both the module `io` and its `print`), nested groups (`use nova::{utils::{add, plus as inc}};`), and re-exports (`pub use nova::utils::add;` makes `add` reachable as `facade::add`, and `pub use nova::io::{self}` republishes a *module* so `facade::io::shout` resolves). Paths agree everywhere: `nova::` is the nova root, each leading `super::` climbs one parent, `self::` is the importing module, and an unprefixed path is tried against the importing module first, then each ancestor, then the root, so an inner module shadows an outer one. An imported name — alias included — works in value position (`add(5, 10)`), type position (`let w: W = W { w: 4 };`), as a constant, and as a path qualifier (`str_util::is_ascii(s)`). Before this the tree was only half read: `use std::{string, io};` parsed and bound *nothing* (the call then failed with `unknown function is_ascii`, a message that never mentions the import), `add` imported from a sibling module was `unknown function add`, an alias worked only where a built-in happened to share the name, and `pub use` was rejected as `unresolved module path`. | ✅ | `tests/integration/use_tree/` (positive, multi-file: grouped import, `self` member, two re-exported names, compiled and run), `tests/integration/use_tree_std/` (positive: one grouped `std::` import loads both standard-library modules), `tests/integration/use_tree_glob/` (negative), `tests/acceptance/program5_use_tree/` (acceptance program: group with aliased members, `self` member, two names that exist only as re-exports, a grouped `std::` import, and an import that selects between two same-named `pub` functions), `pkg/sema/use_tree_precedence_test.go` (`TestImportSelectsOverNovaWideFunction`, `TestImportSelectsOverNovaWideType`, `TestImportSelectsOverNovaWideConst`, `TestImportedTypeFieldOfOtherModuleIsRejected`, `TestNovaWideShortNameStillResolves`, `TestAliasedImportSelectsOverNovaWideName`), `pkg/harness/readme_use_tree_test.go` (`TestReadmeUseTreeExampleIsTheAcceptanceProgram` for the program block, `TestReadmeUseTreeFacadeSnippetIsTheAcceptanceModule` for the `facade.kova` one), `pkg/modloader/use_tree_std_test.go` (`TestExpandStdUseTreeGroupPrefix`, `TestExpandStdUseTreeNestedWithSelf`, `TestLoadStdUseLoadsEveryGroupMember`, `TestLoadStdUseNestedSelfMemberLoadsOnce`, `TestLoadStdUseItemSuffixLoadsEnclosingModule`, `TestLoadStdUseUnknownMemberStillNamesTheModule`), `pkg/sema/use_tree_test.go` (`TestGroupedUseTreeBindsEveryMember`, `TestNestedGroupImportsInnermostMember`, `TestUseAliasWorksInTypeAndValuePosition`, `TestUseSelfMemberImportsModule`, `TestReexportVisibleDownstream`, `TestReexportedModuleIsVisibleDownstream`, `TestUseSuperPrefixReachesParentModule`, and the negative `TestUseUnresolvedItemDiagnostic`, `TestUseUnresolvedModuleDiagnostic`, `TestUseDuplicateNameDiagnostic`, `TestUseSameImportTwiceIsNotDuplicate`, `TestUsePrivateItemDiagnostic`, `TestUseGlobRejected`, `TestUseReexportCycleDiagnostic`, `TestBrokenReexportChainIsNotACycle`), `pkg/parser/parser_use_tree_test.go` (`TestParseGroupedUse`, `TestParseUseAlias`, `TestParseNestedUseGroupWithSelf`, `TestParseUsePathKeywords`, `TestParseUseGlob`, `TestParsePubUse`) | glob imports (`use a::*`) are refused with `E-USE-GLOB` rather than binding everything; built-in types (`HashMap`, `Vec`, `Set`, `String`, `Option`, `Result`) are not importable, so `use std::collections::HashMap as Map;` is `E-USE-UNRESOLVED` — write the built-in name; `use` is still item-level only (not inside a function body); a *path-qualified* import selects: `use nova::right::value;` calls right's `value` even when another module's `value` is what the nova-wide short-name slot holds, while a bare `use value;` keeps the nova-wide reach a `pub` item already had and so does not select between two same-named `pub` items
| — | Built-in `Ok`/`Err`/`Some`/`None` patterns test their sub-patterns recursively (literal, binding and nested, e.g. `Ok(0)`, `Ok(Some(1))`) | ✅ | `tests/integration/test_match_builtin_subpatterns`, `pkg/codegen/llvm` unit tests | — |
| — | `Self { field: value }` is accepted as a struct literal inside an `impl`: the parser recognises the `Self` keyword followed by a literal brace (`parser.parseStructLitBody`) and emits the literal path `Self`, which the checker resolves to the impl's owner — the monomorphised owner while a generic method's body is checked, else the enclosing function's impl owner (`checkStructLit` / `selfOwnerNamed`), so the generic-inference path behaves exactly as for the explicit `Wrapper[T] { .. }` spelling; `Self` followed by anything else stays an identifier, and outside an impl the literal is rejected with `` `Self { .. }` is only valid inside an impl block `` | ✅ | `tests/integration/test_self_struct_literal` (positive, plain + generic + empty owner), `tests/integration/test_self_literal_outside_impl` (negative), `pkg/parser/parser_self_literal_test.go`, `pkg/sema/checker_self_literal_test.go` | `Self` in a *type* position (`-> Self`, `let x: Self`) already resolved and is unchanged; a `Self[T] { .. }` turbofish is not accepted (the supported spelling is `Self { .. }`) |
| — | `Self::assoc` in expression position (`Self::make()`, `Self::make(v)`, `Self::make[i32](v)`, `Self::assoc` as a value) parses as a qualified path whose literal head segment `Self` the checker rewrites to the current impl owner (`checker.selfQualifiedPath`), so it resolves to exactly the same `Owner::assoc` symbol as the explicit `Owner::assoc()` spelling — plain, generic (the *declaration* owner name is used, so the associated function is found and monomorphised) and inside a trait-impl method (owner = the implementing type, not the trait); outside an impl there is no owner, so the path is left unchanged and rejected by the ordinary resolver rather than `expected expression, found ::` | ✅ | `tests/integration/test_self_assoc_path` (positive: call, call-with-argument, bound and chained results), `pkg/parser/parser_self_path_test.go`, `pkg/sema/checker_self_path_test.go` | a bare `Self` and `Self` in a type position are unchanged; the turbofish follows the segments (`Self::make[i32](v)`) — `Self[i32]::assoc` is not accepted, write the explicit `Owner[i32]::assoc` |
| — | A function that *returns* a fieldless (zero-sized) struct builds and runs — free, inherent method, static associated function, and a trailing-expression body alike. An empty type is `{}` at the LLVM level (the same representation `()` uses) and `void` in a function *signature*, so a call to such a function produces no value token; every consumer that stores the value then emitted the invalid line `store {} , {}* %v.N`, which llc rejects with `expected value token`, i.e. the program could not be built at all. The expression value now materialises as `undef` of the empty type (`Emitter.lowerExpr`), and a trailing-expression body returns `void` instead of `ret void %sval.N` (`emitFunction`); because `()` shares the empty representation, the same fix covers `let x = f()` for a unit-returning `f`, an assignment target, a struct field, a call argument and an array element | ✅ | `tests/integration/test_zero_sized_return` (positive: free function, `Self`-returning method, `Owner::assoc`, trailing-expression body, argument slot, struct field, `mut` assignment, match arm, `if`/`else` value, unit-returning call in a `let`, array element), `pkg/codegen/llvm/emitter_zero_sized_test.go` | a *local* of the same type (`let e = Empty { };`) always worked, because a struct literal lowers to a real `load {}` register; the emitted signature stays `define void` — a fieldless result carries no bits, so nothing is lost by dropping the value at the ABI boundary |
| — | Monomorphizing a method (or a struct literal) of a generic owner declared in *another* module substitutes the owner's type arguments: the generic monomorphizers derive them from the declaring struct's field type expressions, and that lookup now scans every module (`checker.structDeclFor`, the struct analogue of `findEnumDecl`) instead of only the module currently being checked — so `impl[T] Wrapper[T] { fn dup(self) -> Self }` called on an imported `Wrapper[i32]` instantiates `wrap::Wrapper$i32` (a `{i32}` receiver and result) rather than `wrap::Wrapper$unit` (`{}` fields and a `void` result, which llc rejects with `void type only allowed for function results` or `'%call.2' defined with type '{ i32 }' but expected '{}'`), for the `-> Self` and `-> Wrapper[T]` spellings alike, for a method returning the type argument itself, and for literals written in the importing module | ✅ | `tests/integration/test_generic_method_xmod` (imported generic type + impl: both return spellings, a `T`-returning accessor, a method that rebuilds the owner, and annotated/inferred/turbofish literals), `pkg/sema/checker_generic_xmod_test.go` | the same method already worked while the struct and its impl lived in the entry module (`tests/integration/test_generic_method_self_return`); a same-named type in two modules is still rejected as `duplicate type`, so a shadowing field type cannot be written today |
| — | String-literal patterns compare contents (`str`/`&str` and `String`), at top level and nested | ✅ | `tests/integration/test_match_string_patterns`, `pkg/codegen/llvm` unit tests | — |
| — | Binary operators on two string operands: `+` concatenates into a fresh owned `String`, `==`/`!=` compare length-then-bytes and `<`/`>`/`<=`/`>=` order by bytes at run time, all of them usable as a real `Bool`; every other operator, or a string mixed with a non-string, is a source-spanned check-time error instead of invalid IR (or, for `+`/`==`, no instruction at all) | ✅ | `tests/integration/test_string_plus_concat`, `test_string_compare` (positive), `test_string_minus`, `test_string_plus_nonstring`, `test_string_plus_bool` (negative), `pkg/sema/checker_stringop_test.go`, `pkg/codegen/llvm/emitter_stringop_test.go` | a string mixed with a *number* keeps the documented `the operands have no common numeric type` diagnostic, with the string rule appended; there is no `String::from` and no implicit string↔number conversion — an owned copy of a `&str` is `String::from_utf8`/`string::bytes_to_string`, or `a + ""` |
| — | A string literal's emitted LLVM constant always declares the array length its text really decodes to: every byte LLVM's `c"..."` syntax cannot take literally is written as a `\XX` hex escape (the syntax understands only `\XX` and `\\` — a `\"` left the backslash literal and let the quote end the string early), so `"a\"b"` is the three bytes `a`, `"`, `b`, `"a\\b"` is `a`, `\`, `b`, `\n`/`\t`/bytes ≥ `0x7F` all survive, and a printable hex digit right after an escape stays its own byte. Before this, `let s = "a\"b"` type-checked and then could not be built at all (`constant expression type mismatch: got type '[2 x i8]' but expected '[4 x i8]'` from `llc`), and goal #59's nested f-string spelling `f"len={byte_len("a\"b")}"` reached the same failure | ✅ | `tests/integration/test_string_escapes` (positive: `\"`, `\\`, `\n`, `\t`, a mixed literal and both nested f-string spellings, printing the byte lengths and the decoded values), `pkg/codegen/llvm/emitter_more_test.go` (`TestEmitLLVMEsc`), `pkg/e2e/e2e_string_escape_test.go` (`TestStringConstantLengthMatchesDecodedText`) | the declared length is the literal's decoded byte length plus the NUL terminator; the same escaping covers f-string literal parts and the runtime panic messages |
| — | End-to-end combination of all six in one program | ✅ | `tests/acceptance/program7_end_to_end` (built and executed) | — |
| — | Non-exhaustive matches on non-enumerable scrutinees (`i32`, `bool`, …) trap at run time instead of yielding an uninitialized value | ✅ | `tests/integration/test_match_nonexhaustive_{int,bool,stmt,wildcard}`, `pkg/sema` and `pkg/codegen/llvm` unit tests | — |
| — | Match arms of different concrete types join at the declared `dyn Trait` result type (each arm boxed before the phi) | ✅ | `tests/integration/test_match_arm_trait_object`, `test_match_arm_trait_object_mismatch` (negative), `pkg/sema` and `pkg/e2e` unit tests | the declared type is threaded from a function's return type, a function-body tail expression, a `let` annotation, a call argument, an assignment target and an `if`/`else` branch (see the `if`/`else` value row below) |
| — | An `if`/`else` used as a value is an expression: its branches are unified at the declared type and each branch is coerced before the phi, so two different concrete implementors of a `dyn Trait` result (and two branches of the same concrete type) both work in `let`/`return`/call-argument/trailing-statement/`else if` position, and a branch that cannot be delivered there gets a source-spanned `if/else branches have mismatched types: X vs Y` instead of `cannot assign () to <unknown>` | ✅ | `tests/integration/test_if_value_dyn_trait` (positive: same-type, mixed-type, `return`, argument, trailing statement, `else if`, second method), `test_if_value_int` (positive: annotation, widening, inference, `else if`, argument, `&str`, statement form), `test_if_value_dyn_trait_mismatch`, `test_if_value_no_else` and `test_if_value_literal_fit` (negative), `test_if_value_positions` (positive: every position that can hold a value), `test_match_arm_block_if` (positive: block-bodied arm with `if`/`else`, `else if` chain, nested if, statements before the trailing if, `&str` value) and `test_match_arm_block_if_no_value` (negative), `pkg/sema/checker_if_value_test.go`, `pkg/sema/checker_match_arm_block_if_test.go`, `pkg/parser/parser_more_test.go` (`TestParseIfExpr`, `TestParseIfExprElseIfChain`) | an `if` *without* an `else` has no value, so `let x: i32 = if c { 1 }` is still `cannot assign () to i32`; an `if` used as a statement (including a trailing one in a `()`-returning body) keeps discarding its branch values; a branch's literal is checked against the declared slot, so `let x: i32 = if c { 9000000000 } else { 1 }` and the same `if` in a `-> i32` return are `integer literal ... does not fit in i32` (the `let` used to say `cannot assign i64 to i32` and the return used to be accepted and silently truncated); a `match` arm body written as a *block* whose trailing statement is an `if`/`else` now yields the if's value when the match's value is used, even with nothing declaring the match's type (an unannotated `let m = match c { true => { if c { 5 } else { 6 } }, false => 7 }`), `else if` chains and a nested if inside the arm block included, while an arm block whose trailing if has no `else` still yields nothing |
| — | An assignment to a local of a declared type behaves like a `let` initialiser: a concrete value assigned to a `dyn Trait` local is boxed (`v = Square { s: 3 }` after `let mut v: dyn Shape`), a `char`/`i32` pair is accepted as the backend identity, and a value with no conversion (including a narrowing integer *value*) is reported with a source-spanned `cannot assign X to Y` naming the target type | ✅ | `tests/integration/test_assign_dyn_trait`, `test_assign_dyn_trait_mismatch` (negative), `test_assign_narrowing_int` (negative), `test_int_literal_assign_out_of_range` (negative), `test_assign_int_value_ok`, `pkg/sema/checker_assign_test.go` | a declared *return* boundary keeps its documented integer leniency (`fn f(b: i64) -> i32 { return b }` still truncates); an assignment and a `let` do not |
| — | A *value* at a declared return boundary keeps its documented integer leniency: an integer of any width or signedness is converted by the backend (`trunc` when it is narrowed, `sext`/`zext` when it is widened, and nothing at all when the LLVM register widths already match, so a same-width signedness change reinterprets the bits), and the `char`/`i32` pair is accepted as the backend identity (`char` is one `i32` register), so `fn f(b: i64) -> i32 { return b }` prints `410065408` for `9000000000`, `fn size(s: String) -> i32 { return len(s) }` stays legal, and the codepoint a `for ch in s.chars()` loop read may be returned from a `-> i32` function (and an `i32` codepoint from a `-> char` one); a `bool`, a string, a struct and `char` against a *different* width are still `cannot return X from a function declared to return Y`, the float pair is split (the value-preserving `f32 -> f64` widening is converted with `fpext` at every declared boundary - including a closure's own `ret`, so `|| -> f64 { b }` no longer dies in `llc` - while the lossy `f64 -> f32` keeps the diagnostic and has to be written `x as f32`), and a *literal* the declared type cannot represent is still `integer literal N does not fit in T` (the literal-fit check runs first) | ✅ | `tests/integration/test_return_value_conversion_rule`, `test_return_value_rule_non_integer` (negative), `test_return_float_widening`, `test_return_float_narrowing` (negative), `test_return_int_coercion`, `test_declared_boundary_value_conversion`, `pkg/sema/checker_return_rule_test.go` | the conversion is implicit but the loss is not silent: `return x as i32` is how a program states a narrowing; an assignment and a `let` are stricter and report the disagreement (`cannot assign i64 to i32`) |
| — | A trait may be implemented for a given type only once: a duplicate `impl` is rejected at its declaration, naming the trait and the owner type, instead of silently overwriting the earlier impl's methods and emitting a duplicate mangled symbol | ✅ | `tests/integration/test_duplicate_impl`, `tests/integration/test_from_duplicate_impl` (negative), `pkg/sema` and `pkg/e2e` unit tests | the conflict is checked per module, and its key is the source spelling of the trait and its type arguments, so differently-spelled duplicates of the same type can still reach the `?`-site ambiguity error rather than the declaration check |
| — | Impl-method LLVM symbols include the implemented trait's type arguments, so distinct impls of one trait for one owner type (`impl From<IoErr> for AppErr` and `impl From<ParseErr> for AppErr`, `impl Conv<A> for C` / `impl Conv<B> for C`) no longer emit duplicate definitions; the (trait, concrete type) vtable is emitted once | ✅ | `tests/integration/test_from_two_sources`, `tests/integration/test_static_overload_dispatch`, `test_static_overload_inherent`, `test_static_overload_xmod`, `test_static_overload_ambiguous` and `test_static_overload_no_match` (negative), `pkg/sema/resolver_mangle_test.go`, `pkg/sema/checker_static_overload_test.go`, `pkg/e2e/e2e_from_test.go`, `pkg/e2e/e2e_features_test.go` (`TestStaticImplMethodOverloadDispatch`, `TestStaticImplMethodOverloadAmbiguousRejected`) | a *static* `Owner::method` call shared by several trait impls is dispatched by the argument types, not by registration order (see the "A *static* call through a method that several impls of one trait for one owner type provide" paragraph above); an argument type that selects no impl, or more than one, is rejected at check time (`ambiguous call to C::conv` / `no impl method C::conv matches the argument types`) instead of silently binding to the last-registered one, and an inherent (non-trait) method of a given name on the owner takes priority over a trait-impl method of the same name, regardless of declaration order (`tests/integration/test_static_overload_inherent`, `pkg/sema/checker_static_overload_test.go`, `TestStaticOverloadInherentMethodWins`); the reported candidates are labelled with the implementing trait and its type arguments (`C::conv(A) [Conv[A]]` versus `[Conv[B]]`) so impls that differ only there are still told apart (`pkg/sema/checker_static_overload_test.go`, `TestStaticOverloadAmbiguousLabelsIdentifyImpls`) |
| — | An impl's trait reference is validated once every module is resolved: `impl From<X> for Y` without a declared `trait From[T]` is rejected at the impl (with a note naming the declaration to add) instead of being accepted silently and surfacing as a misleading `?`-site "no `impl From` conversion is declared"; an impl of a trait that does not exist (`unknown trait` for the missing name) or whose name is not a trait is rejected too, and an impl written *before* its `trait` declaration is still linked to it (so `dyn` dispatch works) | ✅ | `tests/integration/test_from_trait_not_declared` (negative), `tests/integration/test_impl_trait_declared_later`, `pkg/sema/resolver_impltrait_test.go` | the check is source-spelling based and per program; the built-in `@derive(Debug\|Clone\|PartialEq)` impls the compiler synthesises are exempt because those traits are compiler-provided |
| — | A type that stores itself by value (directly or transitively) is rejected at check time with ``recursive enum `Expr` has infinite size (cycle: Expr -> Expr::Neg -> Expr)`` (the same rule covers structs and cycles across two declarations) instead of emitting IR that `llc` rejects; an indirection (`&Expr`) or a heap container (`Vec[Expr]`) keeps the type finite. Generic enums are declared `enum List[T]`, and a generic *variant constructor* needs an explicit turbofish (`Maybe::Nothing[i32]`, `Maybe::Just[i32](21)`, `Maybe[i32]::Just(21)`); the same turbofish is accepted in patterns (`Shape::Circle[i32](r)`, `Maybe[i32]::Just(x)`) and on struct literals in any position including a call argument (`Box2[i32] { v: 7 }`) | ✅ | `tests/integration/test_recursive_enum_inline`, `tests/integration/test_recursive_enum_generic`, `tests/integration/test_recursive_enum_alias`, `tests/integration/test_recursive_enum_indirected`, `pkg/sema/checker_rectypes_test.go` | `type A = B` aliases are followed (an alias chain and a generic alias too), so a cycle spelled through one is diagnosed; `Option[T]` / `Result[T, E]` are laid out inline and do not break a cycle |
| — | The runtime is Kova source compiled into the program, not a C archive: `std/runtime/*.kova` defines every `kova_*` symbol as an `extern "C" fn` **with a body**, so the definition keeps the C symbol name the emitter declares; `pkg/rtsrc` finds the sources through the same search that resolves `use std::` (`pkg/modloader`) and appends them to the compilation, so the runtime is type-checked by the same checker and emitted into the program's own module, and a linked executable needs only libc. `runtime/kova.c`, `runtime/kova.h`, `runtime/libkova.a`, `make runtime`, `--no-runtime`, `$KOVA_RUNTIME` / `$KOVA_RUNTIME_DIR` and the `buildRuntimeDir` ldflag are all gone, and `make install` installs `std/` instead of a runtime archive | ✅ | `pkg/rtsrc/rtsrc_test.go` (`TestRuntimeHasKovaSources`, `TestPortedSymbolsAreKova`, `TestNoRuntimeSymbolIsDefinedTwice`), `pkg/harness/no_c_runtime_test.go` (`TestCRuntimeFilesAreGone`, `TestNoBuildStepCompilesACRuntime`, `TestMakefileHasNoRuntimeTarget`, `TestCleanTargetRemovesNoRuntimeArtifacts`), `pkg/e2e/e2e_no_c_runtime_test.go` (`TestEveryEmittedKovaSymbolIsDefinedInTheModule`, `TestRuntimeIsKovaSourceNotAnArchive`), `pkg/e2e/e2e_runtime_port_test.go`, `pkg/harness/cli_runtime_test.go`, `pkg/harness/readme_no_c_runtime_test.go` (`TestReadmeDropsRetiredCRuntimeInstructions`, `TestReadmeMentionsMakeRuntimeOnlyAsRetired`, `TestReadmeEnvironmentTableHasNoRuntimeOverride`, `TestReadmeFlagsTableHasNoNoRuntimeFlag`, `TestReadmeMakefileRowNamesRealTargets`, `TestReadmeRuntimeRowListsEveryRuntimeSource`) -- the page is a claim like any other, so the instructions it gives are pinned too | finding the runtime is finding `std/` (the next row), so `$KOVA_STD` overrides it; a missing runtime is reported as `no Kova runtime source found` plus every directory searched, never as a `cc1:` error, because no C compiler is in the build path |
| — | The standard-library search is independent of the current working directory: `use std.X;` resolves `$KOVA_STD` first, then the `std/` directory beside the running executable (`<exe-dir>/std`, plus the installed `<exe-dir>/../std` and `<exe-dir>/../share/kova/std`), then `<build-root>/std` for the project root baked in by `make build` (`-ldflags "-X main.buildRootDir=$(ROOT_DIR)"`), then the historical cwd walk (up to 8 parents) and `/usr/local/share/kova/std` — so the cwd is only a fallback and a program that imports the standard library builds and runs from any directory (before: `standard-library module 'std::string' not found` unless the cwd sat inside the source tree or `KOVA_STD` was set); when nothing matches the diagnostic lists every candidate path it tried plus a `KOVA_STD` hint instead of the bare `no std/<name>.kova found` | ✅ | `pkg/harness/cli_std_test.go` (a built binary run from a foreign cwd: in-tree, relocated through the baked root, `std/` beside the binary with no baked root at all, and the missing-std diagnostic listing the searched paths), `pkg/modloader/std_search_test.go` (candidate order, `$KOVA_STD` precedence, resolution through the build-time root from a foreign cwd, the `<name>/mod.kova` form, a directory named like the module is not a module, the multi-segment error listing) | the module spelling stays `use std::X;` — a directory that is not named `std` is still not found; `make install` copies only the binary, so an installed compiler relies on the build-time root baked in by `make build` |
| — | An integer literal's magnitude is carried without narrowing to `int64`, so the whole of `u64`'s domain is writable: `9223372036854775808u64` and `18446744073709551615u64` (and the same values unsuffixed under a `u64`/`usize` annotation, or with no annotation at all) print their exact values, an unsuffixed literal above `i64::MAX` is typed `u64`, and `-9223372036854775808` (i64::MIN) is accepted under an `i64` annotation; a magnitude no Kova integer type can hold (`18446744073709551616`) is still rejected, now with `integer literal … is out of range for u64`, and a magnitude that fits `u64` but not the declared `i64` is reported as `integer literal … does not fit in i64` | ✅ | `tests/integration/test_int_lit_u64_magnitude`, `test_int_lit_u64_overflow` (negative), `test_int_lit_u64_into_i64` (negative), `pkg/parser/parser_intlit_magnitude_test.go`, `pkg/sema/checker_intlit_magnitude_test.go`, `pkg/e2e/e2e_intlit_magnitude_test.go` | an unsigned value is printed through `kova_print_u64` (`%llu`) rather than the signed helper, so a u64 above `i64::MAX` no longer prints as a negative number; composite-expression literals (`let u: u8 = 1 + 2`) are still a separate tracked gap |
| — | Inline module bodies (`mod foo { ... }`) declare a module in place: the body is parsed as a list of **items** (not a statement block) and becomes a real module named after the declaration, so its items are reached as `foo::item` (functions, structs, and `use` inside the body all behave like a file module's), inline modules nest (`mod outer { mod deep { .. } }` → `outer::deep::three()`), and the body is expanded before the macro passes so an `@derive`/attribute inside it is expanded like one in a file. The loader descends into a body to resolve the imports it declares, each relative to the declaring file as the top-level spelling is: a nested `mod foo;` loads the sibling `foo.kova`/`foo/mod.kova` under the nova-relative name `foo` (so the body's `foo::item` resolves, and a missing one is reported at the nested declaration with the usual `module 'foo' not found: no foo.kova or foo/mod.kova found` instead of being silently dropped), and a nested `use std::io;` loads `std/io.kova` as `std::io` instead of failing with `unresolved module path: std`. No file is resolved for an inline body, so the misleading `module 'inner' not found: no inner.kova or inner/mod.kova found` and the three cascading `expected expression` parse errors for `pub`/`fn`/`->` are gone, and a name that is already taken is reported at the second declaration as `duplicate module "inner": a module of that name is already declared`. A name written inside a body is resolved relative to the module the body belongs to, so a nested module's item is not shadowed by the enclosing module's same-named item: `mod wrap { pub fn shout() -> i32 { return 31; } }` plus `pub fn shout() -> i32 { return wrap::shout() + 100; }` in `a.kova` used to resolve `wrap::shout()` to `a.kova`'s own `shout`, which called itself — `./kova check` accepted the program and `./kova run` died of a stack overflow (exit status 255) instead of printing `131`; a qualified name is now tried relative to the current module and its ancestors before the nova-relative spelling (the innermost scope wins, as for a single-segment name), and the same rule covers a qualified `const` (`wrap::N` folds to the nested module's constant even when the enclosing module declares an `N` of its own) and a compile-time array length (`[i32; wrap::N]`) | ✅ | `tests/integration/test_inline_mod` (positive: qualified calls, a struct literal, a nested inline module), `pkg/modloader/inline_mod_test.go` (`TestLoadInlineModuleIsNotLookedUpAsAFile`, `TestLoadWalkInlineModuleIsNotLookedUpAsAFile`, `TestLoadInlineModuleKeepsFileModuleResolutionWorking`), `tests/integration/test_inline_mod_file_mod` and `test_inline_mod_std_use` (positive: a body's `mod util;` and `use std::io;`), `test_inline_mod_missing` (negative: a nested `mod` with no file), `pkg/modloader/inline_mod_nested_test.go` (the seven `TestLoad{,Walk}InlineBody*` cases), `tests/integration/test_inline_mod_shadow` (positive: prints `131`, `31`, `7`, `7`, `7`; the same program exits 255 on the pre-fix compiler), `pkg/sema/checker_qualify_test.go` (`TestQualifiedCandidatesOrder`, `TestNestedInlineModuleCallResolvesToNestedModule` — pins that `a::shout` and `a::wrap::shout` keep the distinct LLVM symbols `kova_a_shout` and `kova_a__wrap_shout` — and `TestQualifiedConstInNestedInlineModule`) | the loader resolves a body's nested imports but declares no module for the body itself — pkg/sema's `expandInlineModules` is what turns the body into a module, modelled as a file with no path; a `pub fn main` inside an inline body is still treated as the entry point, exactly as a `pub fn main` in a file module is |
| — | Nested tuple field access works: `c.0.0`, `t.1.1` and deeper chains (`d.0.0.0`) are two (or more) chained tuple indexes rather than a parse error, on a local, a call result (`pair().1.0`), an array element (`arr[0].0.1`) and in every expression position (condition, loop, `match` scrutinee, arithmetic). The lexer has no context for the second `.`, so the digits after it are scanned as one float literal (`c.0.0` arrives as `c` `.` `FLOAT("0.0")`) and the parser splits such a FLOAT into its two indexes when both sides of its dot are plain decimal digit runs; each index keeps its own source span, so `c.0.5` (no field 5 in the inner tuple) is `tuple index out of range` underlining just the `5`. A *genuine* float in field position (`x.0.5f32`, `x.0.0e3`) is not reinterpreted and still reports `expected field or method name, found FLOAT` | ✅ | `tests/integration/test_tuple_nested_field` (positive), `test_tuple_nested_field_range` and `test_tuple_nested_field_float` (negative), `pkg/parser/parser_tuplefield_test.go`, `pkg/sema/checker_tuplelit_test.go` (`TestNestedTupleFieldAccessIsTyped`, `TestNestedTupleFieldOutOfRangeIsReported`) | a single numeric field (`.0`) was already accepted and is unchanged; only digit-only index pairs are split, so an index cannot carry a type suffix or an exponent |
| — | A tuple field is reachable through a reference receiver: `r.0` on a `&(i32, i32)` (and `r.1`, the nested `r.0.1` / `r.1.0`, `r.0.0.0`, a `&mut` receiver, a reference local, a `&(i32, i32)` stored in a struct field and `self.v.1` inside a method) is the field of the pointed-to value — the checker inserts the same `DerefExpr` the explicit `(*r).0` names, one per reference level, so the emitter lowers it exactly like an explicit `*`. Before, only a `TypeTuple` receiver was accepted, so a tuple behind a reference could not be read at all and the rejected access was reported as `tuple index out of range`, blaming an index that was in range (a `&((i32, i32), i32)` is not a tuple). A receiver that is not a tuple now names the receiver type (`type i32 is not a tuple, so it has no field 0`), while an index the tuple genuinely lacks still reports `tuple index out of range` | ✅ | `tests/integration/test_tuple_ref_field` (positive), `test_tuple_ref_field_out_of_range` and `test_tuple_field_non_tuple` (negative) | only `&T`/`&mut T` are followed, matching struct field access and every other receiver position, so a receiver of any other type keeps its own diagnostic and `x.0` on an `i32` is never silently accepted |
| — | Indexing through a reference receiver: `r[i]` on a `&[i32; 3]` (and a `&mut [i32; 3]`, a reference local, a parameter, a reference to a reference, a nested array behind a reference, a reference stored in a struct field, one read through `self`, and a `&str`/`String` behind a reference) is the element of the value the reference points at — the checker inserts the same `DerefExpr` the explicit `(*r)[i]` names, one per reference level, so the emitter lowers it exactly like an explicit `*`, on the value path and on the address path behind `r[i] = x` (the write stores through the pointer loaded from the reference). Before, the index case accepted only a bare array, slice or string receiver, so an array one dereference away was rejected with `cannot index type &[i32; 3]`, even though the field behind the same reference (`r.b` on a `&P`, `r.0` on a `&(i32, i32)`) was always readable. A receiver that is a reference to something not indexable is still rejected, and the message names the type the dereference reached (`cannot index type i32` for `x[0]` on a `&i32`) | ✅ | `tests/integration/test_index_ref` (positive: a `&[T; N]` local, a parameter, a `&mut [T; N]` write, a slice parameter read through a `&[T]` local, a `&mut [T]` element write, a reference to a reference, a nested array, a reference in a struct field, a reference read through `self`, a `&str` behind a reference, and every integer index width), `test_index_ref_non_indexable` (negative), `pkg/e2e/e2e_index_ref_test.go` (the index GEPs through the pointer loaded from the reference, on the read and the store path, a slice element write stores through the slice's data pointer rather than `undef`, and `r[0]`/`(*r)[0]` emit the same instructions), `pkg/sema/checker_index_test.go` (`TestIndexThroughReferenceDerefsReceiver`, `TestSliceReceiverIsAlreadyASlice`, `TestIndexReferenceToNonIndexableRejected`) | only `&T`/`&mut T` are followed, matching field access and every other receiver position; a `&[T]` receiver is the borrowed view itself (not a reference), so it inserts no dereference and keeps the slice path; `v[i]` on a `Vec` is not an accepted spelling at all, with or without a reference, and keeps its own diagnostic; the mutability of a write is the checker's existing local-mutability rule, unchanged — a write through a shared reference is no more rejected than `r.v = 7` on a `&P` already was |
| — | An array field reached through a reference is read and written at the pointed-to struct's array: `b.items[i]` on a `&Buf` and `b.items[i] = x` on a `&mut Buf` address the field through the pointer the reference holds, not through the reference's own stack slot. Before, the emitter's field-address path (`lowerAddr`'s `FieldExpr` case) started from `lowerAddr(recv)`, which for a reference-typed receiver is the address of the reference *variable* — a `T**` — and GEP'd the field as if that slot were the struct, so `struct Buf { items: [i32; 3] }` with `fn read(b: &Buf) -> i32 { return b.items[1] }` emitted `getelementptr inbounds {[3 x i32]}, {[3 x i32]}* %p.1` over the `alloca` of the reference and returned stack garbage (`32765`) instead of `20`. A reference receiver now loads the pointer it holds first (`%ld = load …** %p.1`) and GEPs the field through the loaded register, exactly as the value path (a bare `b.items`, or a non-array field such as `b.tag`) already did. The same base is used by the `&b.items` -> `&[i32]` slice coercion: the fat pointer's data word is a bitcast of that field address and its length word is the array's static length, so `len(s)` and `s[i]` both read the pointed-to array | ✅ | `tests/integration/test_array_field_through_ref` (positive: a literal and a computed index, `len` of the field, the field by value, `self` in a method, `&b.items` -> `&[i32]` read through `s[i]`/`len(s)`, a nested struct field, and a `&mut` write read back through the same reference; the pre-fix compiler prints garbage for every array-field leg), `pkg/e2e/e2e_array_field_ref_test.go` (the field GEP's base is a `load T*, T** %slot` and never an `alloca` — on the read path, the store path and the slice's data word — and the slice length word is the array's static length) | only the address path was wrong: reading the whole field by value (`let a = b.items`) and a non-array field (`b.tag`) already took the value path and were correct; a reference to a reference is not followed (field access dereferences one level, as everywhere else), and indexing a *temporary* array value (`make()[1]`) is a separate tracked gap that also returns garbage |
| — | A bare block statement `{ ... }` is lowered like any other statement body: `sema.checkStmt`'s `case *ast.Block` used to type-check the block and then return nil, so the block never reached the HIR and the emitter never saw it — every statement inside was silently skipped (`fn main() { println(1) { println(2) } println(4) }` printed `1` and `4`) and a trailing `{ 5 }` made the enclosing function return `0` with no diagnostic at all. The block is now checked into an `ExprStmt` wrapping its `BlockExpr`, so its body is emitted in order, it keeps its own scope, and in trailing position it is promoted to the enclosing block's value exactly like a trailing expression statement or a trailing `match` statement; a bare block that is *not* in trailing position runs its body and discards its value, the same way the value of an `if`/`match` statement is discarded | ✅ | `tests/integration/test_bare_block` (positive), `test_bare_block_scope` (negative), `pkg/e2e/e2e_bare_block_test.go` (all four statements' print calls are emitted; a trailing block's `add` reaches the `ret`), `pkg/sema/checker_bare_block_test.go` (`TestBareBlockStatementIsKeptInTheHIR`, `TestTrailingBareBlockDeliversItsValue`, `TestBareBlockValueIsDiscardedWhenNotTrailing`, `TestBareBlockKeepsItsOwnScope`) | the value of a non-trailing bare block is discarded, so a bare block is not a way to deliver a value from the middle of a block; the body is checked in its own scope, so a `let` inside does not escape it; a `;` after a bare block statement is still a parse error (`expected expression, found ;`) |
| — | A tuple or enum-payload pattern may name only the elements it needs and let a single `..` stand for the rest: the rest binds nothing, may sit at the head (`(.., last)`), the tail (`(first, ..)`) or between named elements (`(a, .., c)`), and a named element written *after* the rest binds a trailing field counted from the end (with `n` elements written and the rest at index `r`, an element at index `i < r` binds field `i`, and one at `i >= r` binds field `nFields - (n - i)`). The same `..` is accepted in an enum tuple-variant payload pattern (`Shape::Rect(w, ..)`) and in a struct pattern (`P { a, .. }`). Before, `..` was not parsed at all (`error: expected pattern, found ..`) and a tuple pattern bound nothing (the emitter read `sext i32 undef` for each element). The rest is *refutable-free*, so an all-irrefutable tuple pattern (`(a, ..)`, `(..)`, `(a, _, ..)`) counts as a catch-all for the exhaustiveness pass while `(0, ..)` still tests field 0. Diagnostics: a pattern that spells fewer elements than the scrutinee has *without* `..` is rejected as `` tuple pattern binds 2 element(s), but the scrutinee is a 3-tuple (use `..` to ignore the tail) `` (struct form: `` struct pattern P binds 1 field(s), but P has 2 (use `..` to ignore the rest) ``); a bare `..` outside a tuple or enum-variant pattern is rejected at its own span as `` `..` rest pattern is only allowed inside a tuple or enum-variant pattern, e.g. `(first, ..)` ``; and a second `..` in one pattern is rejected as `` a tuple pattern may contain at most one `..` rest element `` | ✅ | `tests/integration/test_tuple_pattern_rest`, `test_struct_pattern_rest`, `test_enum_payload_rest` (positive), `test_tuple_pattern_arity`, `test_tuple_pattern_rest_outside`, `test_struct_pattern_missing_field` (negative), `pkg/parser/parser_pattern_rest_test.go`, `pkg/sema/checker_pattern_rest_test.go` | a `..` in pattern position is a *rest element*, never a range, so `1..=5 => 1` is still not a pattern form (reported as `expected '=>', found ..=`) — write the guarded arm `n if n >= 1 && n <= 5 => 1`; the rest is not a binding, so it cannot be read |
| — | A runtime `for` loop iterates over a numeric range: `for i in lo..hi` walks `lo, lo+1, …, hi-1` and `lo..=hi` includes `hi`. The bounds are ordinary runtime expressions, evaluated once before the loop (so `for i in 0..n` with a computed `n` works), and the loop variable takes their common numeric type — `for i in 0..limit` with `let limit: i64` binds `i: i64`, an unsigned spelling (`0u8..4u8`) keeps its own unsigned comparison, and an empty or reversed range runs the body zero times. `break` leaves the loop and `continue` still advances the induction variable. Before this, a runtime range loop was rejected with the internal-looking `unsupported expression *ast.RangeExpr`, even though `comptime for i in 0..N` (unrolled) and `for x in iter` (over an array/slice/string/`Vec`) both worked; a range used as an ordinary value now names the supported spelling (`` a range expression (`..`) is only supported as the iterable of a `for` loop, e.g. `for i in 0..n` ``), a non-integer bound is `for loop range bounds must be integers, but they have types i32 and &str`, and a pattern other than a single name is `a for loop over a range binds a single loop variable` | ✅ | `tests/integration/test_for_range` (positive: exclusive, inclusive, `continue`/`break`, runtime bound, empty range, widened bound, nested, unsigned), `tests/integration/test_for_range_bad_bound` (negative), `pkg/sema/checker_forrange_test.go` | the range is not a first-class value (it cannot be stored in a variable or returned); `..`/`..=` remain available for `comptime for` and as the tuple/enum-variant pattern rest element |
| — | The release archive is reproducible: `make package` (`scripts/package.sh` over `scripts/package_zip.py`) writes `kova-compiler.zip` with one fixed timestamp per entry, each file's on-disk permission bits, ascending root-level names, no stored directory entries and no build outputs, so two runs over an unchanged tree are byte-identical — `zip(1)` would stamp every entry with its own mtime — and each installed copy is compared to the built archive by sha256, so a truncated copy cannot be shipped silently | ✅ | `pkg/harness/package_test.go` (`TestPackageArchiveIsReproducible`, `TestPackageArchiveFormat`, `TestPackageScriptGuards`), `make package` | byte-identity holds for a fixed `python3`/zlib on one machine, which is what the test pins by building the archive twice; the archive is *source*, so the built `kova` binary and the other build outputs are never packaged |
| — | String indexing (`s[i]`) is a **byte** offset whose result is the declared `char` (i32): the loaded `i8` byte is zero-extended to i32 on the string path (the pre-fix lowering handed the raw `i8` register on, so `let s = "hello"; println(s[1])` type-checked and then died in llc with `'%elem.8' defined with type 'i8' but expected 'i32'`), and the offset is checked against `byte_len(s)` with an **unsigned** comparison that traps instead of reading past the buffer (`string index out of range at <span>: the index is not a valid byte offset into the string`, `./kova check` still rc=0) — the literal, i32, i64 and usize index spellings and both the `&str` and `String` layouts take the same path | ✅ | `tests/integration/test_string_index`, `test_string_index_multibyte` (positive), `test_string_index_out_of_range`, `test_string_index_negative`, `test_string_index_literal_out_of_range` (runtime panic), `pkg/e2e/e2e_string_index_test.go` (emitted `zext i8 ... to i32` + bounds branch + trap block, per spelling), `pkg/sema/checker_index_test.go` (`TestStringIndexResultTypeIsChar`, `TestStringIndexAnyIntegerWidthTypeChecks`, `TestStringIndexNonIntegerRejected`) | `s[i]` is a byte view, not a scalar decode: on a multibyte string an offset may land on a UTF-8 continuation byte and the `char` is that byte's value — `byte_at(s, i)` is the named byte accessor and `chars()` decodes scalars; array/slice indexing keeps its own lowering (no byte-length check, no `zext i8`); the check is a run-time one, so an out-of-range offset is a panic and never a compile error |
| — | The primitive integer types define the associated constants `MAX` and `MIN`: `i64::MAX`, `i32::MIN`, `u32::MIN`, `u64::MAX`, `usize::MAX` (and every other built-in integer type) are integer literals *of the named type*, so they work as a `let` initialiser, a call argument or an operand, `let x: u64 = u64::MAX` holds the exact boundary, `MIN` of an unsigned type is `0`, and `usize`/`isize` are 64 bits wide so their bounds match `u64`/`i64`; the constant carries its type, so `let x: i32 = i64::MAX` is the ordinary `integer literal … does not fit in i32`, and a member other than `MAX`/`MIN` on one of these types is reported by name (`type i64 has no associated constant FOO; the primitive integer types define MAX and MIN`) instead of `undefined name FOO`. The *operand* position works even when the sibling is a bare literal with no annotation: a bare literal takes a *wider* operand's type, so `println(i64::MAX > 0)`, `println(0 < i64::MAX)`, `println(i64::MIN < 0)`, `println(u64::MAX > 0)` and the literal spelling `println(9223372036854775807 > 0)` all type-check (before this the `0` kept its `i32` default and the wide operand was rejected as `integer literal 9223372036854775807 does not fit in i32`), while a wide constant beside a *narrower* typed operand now promotes (`let small: i32 = 5; println(small < i64::MAX)` is `true`, `println(small + 9000000000)` is `9000000005`) and a sibling the promoted type cannot hold still reports the wide literal at its own position (`let small: i32 = 5; println(small + u64::MAX)` is `integer literal 18446744073709551615 does not fit in i32`) | ✅ | `tests/integration/test_int_assoc_constants` (positive: every integer type's `MAX`/`MIN`, annotated `let`, call argument, operand), `tests/integration/test_int_assoc_const_operand` (positive: `i64::MAX > 0` and `0 < i64::MAX` in both orders, the literal spelling, `i64::MIN < 0`, the suffixed and typed-local spellings, `u64`/`usize`/`isize` siblings, a call argument, an `if` condition, arithmetic on a wide constant), `test_int_assoc_const_operand_out_of_range` (negative: a wide constant beside a typed operand the promoted type cannot hold), `test_int_assoc_constants_unknown_member` (negative), `pkg/sema/checker_assoc_const_test.go`, `pkg/sema/checker_binary_lit_widen_test.go`, `pkg/sema/checker_binary_lit_promoted_test.go` | only the two-segment `Type::MEMBER` spelling on a primitive integer type is intercepted (a user function named `MAX`, a module path and a user-defined type are untouched), and a bare `MAX` is still an undefined name; float types (`f64::MAX`) are not covered and still report `undefined name MAX`; the sibling rule is no longer one-directional: a bare literal takes a *narrower* sibling's type as well when its value is representable, so `1 + x` and `x + 1` with `x: u8` are both a `u8` sum, while a literal that does not fit the sibling keeps its `i32` default and the range message survives |
| — | A `const` item gives a compile-time value a name and is usable as an ordinary expression: the declaration is registered in the module's symbol table (by short name for a `pub` constant or any constant of the root module, and always by mangled path), the initializer is lowered **once, before any function body of any module**, and every *use* of the name folds to the literal it stands for — so a constant needs no storage at run time and works in every position a literal works in, including the count of `[val; N]` and the length of `[T; N]` (which the compile-time integer evaluator resolves, instead of falling back to a `-1` length that reached llc as `alloca [-1 x i32]`). The annotation is optional like `let`'s (`const N = 3` infers `i32`), a constant may be defined from another constant including a **forward** reference, and the initializer must be a constant expression: a literal (integer, float, `bool`, `char`, string), a signed literal, another constant, an associated integer constant such as `u64::MAX`, or arithmetic (`+ - * / %`) and comparison (`== != < <= > >=`) over those. Anything else is rejected **at the declaration** with the initializer's span — `constant N must be initialised with a constant expression: a literal, another constant, or arithmetic or comparison on those` — instead of the declaration being accepted and every use then reported as `undefined name N`; a constant defined in terms of itself (directly or through a cycle) is `constant A is defined in terms of itself`, a value that does not fit the annotated type is the ordinary `integer literal 300 does not fit in u8` / `cannot assign i32 to bool`, `1 / 0` is `division by zero in constant expression`, and a `const` inside a block reports `const declarations are only allowed at item level; use let for a local binding` (the declaration site is the only place that can name the fix, and an item has no item list inside a block). A local binding of the same name shadows the constant inside a body, and a `comptime const` stays out of scope as before, because the comptime machinery consumes it and nothing at run time may | ✅ | `tests/integration/test_const_items` (positive: annotated and inferred, from another constant, forward reference, arithmetic, comparison, signed literal, `u64::MAX`/`i32::MIN`, float, char, bool, `&str`, `[7; N]`, `[T; N]`, local shadowing), `tests/integration/test_const_cross_module` (positive: short name, qualified `shape::SIDES`, a constant defined from a constant across modules, `[i32; SIDES]`), `test_const_item_not_constant` (negative: non-constant initializer), `test_const_item_local` (negative: statement position), `pkg/sema/checker_const_test.go`, `pkg/sema/checker_const_vis_test.go`, `pkg/parser/parser_const_test.go`, `tests/integration/test_const_private_qualified` and `test_const_private_array_len` (negative: a private constant on a qualified path and as an array length), `tests/integration/test_const_private_same_module` (positive: own-module private constant read by its *short* name and by `m::PRIV`, `pub` constant cross-module, root private constant), `test_const_private_short_name_other_module` (negative: a child module's private constant is not in scope by its short name elsewhere) | the folded operator set is 64-bit signed arithmetic, so a *computed* constant larger than `i64::MAX` is not supported (write the literal instead); a constant of a struct/enum/tuple/array type is not supported (the initializer must reduce to a literal); only the two-segment `Type::MEMBER` spelling on a primitive integer type is intercepted for `MAX`/`MIN`, and a bare `MAX` is still an undefined name; constant visibility is enforced like function visibility: a non-`pub` constant of another module is rejected at its use site (`constant m::SECRET is private and cannot be accessed from module`) on both the expression path and the compile-time array-length/repeat-count path, while a `pub` constant, a constant used inside its own module (by its short name or through its module path) and the root module's own constants keep working; a non-`pub` constant declared in a *child* module is reachable by its short name inside the module that declares it (`pkg/sema/checker_const.go`'s `lookupConstName` consults the current module's own `Consts` list before the program-wide short-name slot) and is not in scope at all in another module (a bare `PRIV` there is `undefined name PRIV`, while the qualified `m::PRIV` is the private-use diagnostic), so two modules that each declare a private `N` fold to their own values |
| — | The collector's mark phase resolves a pointer slot through an address index that is sorted once per collection instead of walking the whole object list per slot: a `Vec` of 60 000 strings (about 0.5MB live as string data and about 1.1MB allocated over the run, so the 1MB threshold fires mid-loop) took 238.7s - 18.4s at half the elements, which is the super-quadratic growth the walk's cache misses produce - and now takes 0.09s, with byte-identical output; the object list, the 1MB threshold and the root rule are unchanged -- a root is still an object whose trial count stays positive, never a word found on the stack, and the original linear walk survives as the fallback when the index array cannot be grown, so a failed `realloc` costs speed and never correctness. `gc_collect()` returns the bytes it actually reclaimed, which is now asserted as a positive count rather than `>= 0`. | ✅ | `tests/integration/test_gc_live_set` (60 000 live strings built in a helper function so they are reachable only through the vector's buffer: a collection with that whole live set reachable may reclaim no more than the growth garbage, which pins the heap-to-heap trace, and the first and last element are read back), `tests/integration/test_gc_reclaim` (`freed > 0` after 2000 dropped strings, plus a live string built the same way read back afterwards), `test_gc_collect_live`, `test_gc_retain_vec`, `test_gc_retain_closure`, `test_gc_stress`, `tests/integration/test_alloca_in_loop_stack` | a `let` inside a loop body used to emit `alloca` *in that body*, so llc adjusted the stack every iteration (about 48 bytes): a plain string-building loop reached 9.6MB at 200 000 iterations and died with SIGSEGV on the default 8MB stack, and because every iteration's slot stayed mapped the conservative scan kept each of its objects reachable, so that loop reclaimed nothing. That was a codegen defect (alloca placement), not a collector one, and it is fixed: every `alloca` now leads its function's entry block, so the frame is sized once and the slot is re-initialised rather than re-addressed. Measured on the same 2000-iteration string loop calling `gc_collect()` each time: 9 995 bytes reclaimed before, 26 876 after — the difference is the per-iteration string the old slot kept reachable. `tests/integration/test_alloca_in_loop_stack` is the run-time regression (200 000 iterations) and `pkg/e2e/e2e_alloca_entry_block_test.go` pins the placement in the emitted IR |

| — | An unknown type name is reported **at its own span**: `E-TYPE-039` used to be emitted with an empty span, so an unknown type argument printed as `:0:0: error[E-TYPE-039]: unknown type Bogus (env depth=0)` — a location no reader can look at. The type's span is threaded from `resolveType` into `resolveNamed`, so the diagnostic underlines the name in every position that resolves a type (annotation, `-> T`, parameter, `Result<i32, String>` argument list, and an explicit constructor's `Ok::<i32, Missing>` list). The message text is unchanged, so the table in `spec/09-diagnostics.md` still describes it | ✅ | `pkg/sema/checker_unknown_type_span_test.go` (`TestUnknownTypeDiagnosticCarriesASpan` for the five positions, `TestUnknownTypeDiagnosticSpanPointsAtTheName` asserts the underlined text *is* the name), `tests/integration/test_generic_ctor_unknown`, `tests/acceptance/program1_generic_constructors_unknown` | the `(env depth=N)` suffix is retained deliberately: it is the registered summary and the PRDs quote it; the span is what a reader needs |
The per-feature reference — exact behaviours, diagnostics, and constraints — is
in [Enum Payloads, Exhaustiveness, and Error Conversion](#enum-payloads-exhaustiveness-and-error-conversion)
and in the `std::io` / `std::result` sections below.

---

## Roadmap

### Formerly reported limitations

Six behaviours were reported as limitations. Each one is implemented now, and
each is pinned by an acceptance program and an integration fixture that fails
without the implementation:

| Reported limitation | What it does now | Proof |
| --- | --- | --- |
| Explicit generic enum constructors (`Ok::<i32, String>(42)`) were not accepted | The angle spelling parses into the same explicit type-argument list as the bracket spelling, and that list is validated (count, known types, payload compatibility) and honoured | `program1_generic_constructors_angle`, `test_generic_ctor_angle_style*`, `pkg/parser/parser_angle_turbofish_test.go` |
| User-defined enum payload bindings failed | `enum Value { Point(Point), Pair(String, i32), Empty }` binds a struct payload, a mixed two-field payload and a unit variant; the failure was the name `Value` being treated as unshadowable, not the binding | `program2_user_enums_value_shadowing`, `test_enum_value_shadows_builtin`, `pkg/sema/checker_exhaustive_nested_test.go` |
| Match exhaustiveness accepted a partially covered payload | Coverage recurses through enumerable payloads, so `Some(Some(v))` with `None` is `missing variant Some(None)` instead of a program that exits 255 at run time | `program3_nested_partial`, `program3_nested_full`, `test_match_nested_*`, `pkg/sema/checker_exhaustive_nested.go` |
| User-defined error conversion needed the program to declare `From` | `std::convert` declares the trait; `use std::convert::From` plus an `impl From[A] for B` is all a program writes, and `?` calls that impl | `program4_error_conversion_std`, `test_from_std_conversion`, `std/convert.kova` |
| Import cycles were not detected | A cycle is `E-MOD-CYCLE` with the whole chain, and a diamond is accepted (one module, one set of declarations) | `program5_cycle_mutual/_self/_three`, `program5_imports_shared`, `test_import_cycle_*`, `test_import_shared_dependency` |
| EOF handling was unreliable | `io::read_line_result()` returns `Ok(Some(line))` for a blank line, `Ok(None)` at EOF (stable on later calls) and `Err(errno)` for a failed read | `program6_stdin_eof_loop`, `e2e_io_rlr_*`, `test_io_eof_nested_match` |

The compiler is now feature-complete for v1. Remaining work for future versions:

- **Async resume-point lowering** — proper save/restore of program counter at each await point
- **Real async I/O** — `epoll`/`io_uring`/`kqueue` integration
- **Optionally-boxed captures** — move *every* by-reference capture onto the managed heap at creation, so a closure that stays inside its frame pays one allocation per capture
- **Generic traits** — trait methods that use the trait's own type params
- **Trait object downcasting** — `dyn Trait` → concrete type
- **Macro system** — full procedural and declarative macros
- **Cross-module nova system** — external nova dependencies via `kova.toml`
- **Per-instance closure-to-fn coercion** — the current `TypeClosure -> TypeFn` coercion uses per-CoerceExpr-site globals, so calling a closure-returning function multiple times overwrites earlier envs. Per-instance thunks (via JIT or fat-pointer `TypeFn` representation) would remove this limitation.

---

## Testing

Unit tests live next to the code they exercise and follow Go conventions
(`*_test.go`):

```sh
go test ./...                    # run everything
go test ./pkg/lexer/ -v          # verbose, single package
go test ./pkg/parser/ -run TestParser_StructDecl -v
```

Integration tests live in `tests/integration/` and run the full pipeline
(lex → parse → sema → LLVM IR → `llc-19` → link → execute) for each
`.kova` file, comparing stdout against a paired `.expected` file:

```sh
./tests/run_integration.sh                  # run all
./tests/run_integration.sh test_string_chars # run a single test
```

A case is either a single `.kova` file (`test_name.kova` +
`test_name.expected`) or a directory. A directory containing `main.kova` is
compiled from that entry file; a directory **without** an entry file is compiled
by pointing the compiler at the directory itself (`./kova check <dir>`), which is
the flat directory-walk entry mode - that is how the walk-mode import-cycle cases
`test_import_cycle_walk` and `test_import_cycle_walk_self` are expressed, and
how the walk-mode standard-library cases `test_walk_std_use` (positive: the
nova is built and run), `test_walk_std_unknown` (negative: an unknown
`std.nope` is reported) and `test_mod_not_found_walk` (negative: a `mod` whose
file is absent is reported, with the entry-file companions `test_mod_not_found`
and `test_mod_not_found_used`) are expressed.

Negative tests (`.expected` starts with `error:`) assert that the
compiler rejects the program with a specific diagnostic. A `.expected` file
starting with `warning:` asserts that the program type-checks (exit 0) while
the compiler emits that warning, and a `.stdin` fixture (or a `.stdin_closed`
marker) supplies the program's standard input.

Every case also gets a private, empty scratch directory, and the compiled program
runs with that directory as its working directory. A fixture that touches the
filesystem therefore names its files relatively (`"note.txt"`,
`"case_dir/note.txt"`) and never an absolute `/tmp/...` path - a hardcoded `/tmp`
made the suite's verdict depend on the machine, because on a host whose `/tmp` is
a full or read-only tmpfs the filesystem fixtures write nothing and fail as
content diffs, which looks like a compiler regression and is not one. The scratch
directories are created under `KOVA_TEST_TMPDIR`, which defaults to `$TMPDIR` and
then `/tmp` (the `mktemp` default); the base is probed with a real write before
the first case runs, is exported as `TMPDIR` for the compiler's temporary IR and
for `llc`/`gcc` intermediates, and an unusable base is reported as an
*environment* failure - exit status 2 naming the directory - instead of as a pile
of failing fixtures:

```sh
KOVA_TEST_TMPDIR=/var/tmp/kova-tests ./tests/run_integration.sh
```

Acceptance programs live in `tests/acceptance/`. They are complete Kova
programs - built and executed by the real compiler, LLVM backend and standard
library, with the runtime compiled in from `std/runtime/` - for the seven Section 8 acceptance programs (generic
constructors, user-defined enum payloads, match exhaustiveness, error
conversion, import cycles, stdin/EOF semantics, and an end-to-end combination),
each with its rejected/invalid companion cases:

```sh
make test-acceptance                        # or: ./tests/run_acceptance.sh
./tests/run_acceptance.sh program7_end_to_end  # run a single case
```

`tests/run_acceptance.sh` is the integration harness with `TEST_DIR` pointed at
`tests/acceptance/`, so both suites share one set of conventions; see
`tests/acceptance/README.md` for the case-by-case table.

Both suites refuse to report success for work that did not happen. Before any
case runs, the harness builds the compiler and aborts with exit status **2** if
`make build` fails (printing the build output) or if the resulting `./kova` was
not actually rebuilt — so a broken build can never be reported as a pass
against a stale binary. It also aborts if the shell-native per-test timeout
cannot be set up, if
the case directory is missing or empty, if a named case does not exist, or if
no test actually executed:

```sh
./tests/run_integration.sh     # exit 0 = all passed, 1 = a test failed,
                               # 2 = the run was aborted and cannot be trusted
```

Both suites also refuse to *stall*. Every compiler invocation - `check`, `ir`,
`llc`, link - and every compiled program runs under a wall-clock limit (30
seconds by default), so a single hanging case fails its own case instead of
blocking the whole run:

```sh
KOVA_TEST_TIMEOUT=120 ./tests/run_integration.sh   # raise the limit (seconds)
```

A step that had to be killed is reported as a timeout *failure*

```
FAIL: <case> (<step> timed out after <N>s -- possible hang)
```

and never counts as a pass - not even for a negative test whose expected
diagnostic text happened to appear in the killed compiler's partial output,
because a killed compiler produced no verdict. `KOVA_TEST_TIMEOUT` must be a
positive number of seconds; anything else aborts the run with exit status **2**.
The check/IR/LLVM steps of the import-cycle fixtures
(`tests/integration/test_import_cycle_*`) are the cases this guard exists for:
they used to make the harness wait forever.

The limit is enforced by bash itself rather than by one `timeout(1)` process per
wrapped step. `timeout` is the obvious tool, but every invocation is a process
spawn - ~110 ms on a machine whose `timeout` is a Rust coreutils build, against
~3 ms of work for `timeout 30 true` - and with up to five wrapped steps per case
the wrapper rather than the compiler dominated the run (the suite took about
2.5x as long as the same suite with the wrapper disabled). The harness instead
runs each step in the background inside a one-line wrapper that reports the
step's *own* exit status and *pid* on a FIFO, waits for that report or for the
limit using the `read -t` builtin, and stops a step that overran the limit
together with everything it spawned - the compiler's `gcc`/`cc1`/`as`/`ld`
helpers, or whatever a hung program forked - by walking `/proc` **once** to
freeze the step's descendant list, then signalling that same list TERM first and
KILL after the grace period. Taking the list once is not a micro-optimisation:
bash runs a step's `case` compound through an intermediate subshell that carries
no `trap '' TERM`, so the TERM phase can kill that subshell and reparent the real
step to init, where a fresh sweep rooted at the now-dead wrapper no longer finds
it. A compiler that spawned helpers - or that ignores TERM - therefore cannot
outlive the guard, because only the frozen snapshot still names the survivor for
the KILL. Killing a whole tree rather than one process is not
decoration: the program step is the one step the harness runs from inside a
command substitution, where bash gives neither the step nor its wrapper a
process group of its own, so a guard that signalled only the wrapper reported
`program timed out` correctly and left the program spinning at 100% CPU behind
it. The guard needs nothing but bash, and aborts the run with exit status **2**
at start-up if the mechanism cannot be set up, instead of silently testing
without a limit.

For the build to work from an unpacked copy of the project, `make build` uses
`-buildvcs=false` by default (`GOFLAGS ?= -buildvcs=false`). Go's VCS stamping
otherwise aborts with `error obtaining VCS status ... Use -buildvcs=false to
disable VCS stamping` when the sources live inside a directory tree that
contains a broken `.git` — for example a release archive extracted under
`/tmp`, where `/tmp/.git` exists. The harness forces the same flag on the build
it performs; an extracted copy therefore builds and tests itself without a
usable git repository.

These guards are themselves covered by `pkg/harness/harness_test.go`, which
points the real harness at throw-away projects whose `make build` fails, whose
`make build` succeeds without refreshing `./kova`, or which are a verbatim copy
of the repository extracted beneath a broken `.git` ancestor (plus a control
assertion that a plain `go build` fails there, proving the sandbox reproduces
the problem). It also covers the per-test timeout itself from both sides: a throw-away project
whose compiler never returns - and ignores `SIGTERM` - must fail its own case,
must really be killed, and must not make the harness shell out to an external
`timeout`; and a project whose fake compiler *succeeds* but emits IR for a
program that never exits must fail its own case without leaving that program (or
the process it started) running behind it, including a program that traps and
ignores `SIGTERM` and so survives into the KILL phase of the guard. `go test -short ./...` skips the build sandbox to stay fast.

`pkg/harness/cli_runtime_test.go` uses the same black-box approach for the
runtime itself: it builds the real `kova` binary and runs it from directories
outside the repository, so what it pins is that the runtime a program needs is
found through `std/` from any working directory - and that when nothing is found
the compiler says `no Kova runtime source found` and lists every directory it
searched, rather than naming `runtime/kova.c` or a `cc1:` error from a C
compiler that is no longer in the build path. See [Runtime and the Kova-written
standard library](#runtime-and-the-kova-written-standard-library). The search
order those cases exercise is pinned directly by
`pkg/modloader/std_search_test.go`, which needs no toolchain.

Test coverage spans:

- `pkg/lexer/lexer_test.go` — tokenization of identifiers, keywords,
  integers, floats, strings (regular + raw + interpolated), operators,
  comments, attributes.
- `pkg/parser/parser_test.go` — top-level `fn`/`struct`/`enum`/`impl`
  declarations, `let` statements with and without type annotations,
  match expressions, interpolated strings, attribute-prefixed structs.
- `pkg/parser/parser_const_test.go` — the `const` item's surface syntax: the
  type annotation is optional (`const MAX = 100` keeps no type), the annotated
  spelling keeps both the type and the initializer, `comptime const` still
  parses and is marked, and a `const` in statement position is reported at the
  declaration with `` `const` declarations are only allowed at item level; use
  `let` for a local binding `` while the rest of the block still parses (no
  cascading `expected expression` errors).
- `pkg/sema/checker_const_test.go` — the `const` model: an annotated constant
  folds to a literal and the *use* is that literal (no storage), an unannotated
  constant infers its type (i32/u64/f64/&str/bool), a constant may be defined
  from another constant including a forward reference, arithmetic and comparison
  fold (`1024 * 4`, `7 % 4`, `-7`, `K > 0`, `!`, `&&`), `u64::MAX` and `i32::MIN`
  are usable as values, a constant supplies both the count of `[val; N]` and the
  length of `[T; N]`, a local binding shadows the constant inside a body, and
  the rejections are pinned one by one (non-constant initializer — reported
  exactly once, at the declaration; self-reference and a two-constant cycle;
  `integer literal 300 does not fit in u8`; `cannot assign i32 to bool`;
  `division by zero in constant expression`; statement position; a `comptime
  const` staying out of scope), plus the cross-module case (short name,
  qualified `shape::SIDES`, and `[i32; SIDES]`).
- `pkg/parser/parser_keyword_name_test.go` — broken-input recovery: a reserved
  keyword in name position (every item kind, plus the `comptime`/`async`/
  `extern` forms and impl/trait members) yields exactly one keyword-naming
  diagnostic, the rejected declaration never leaks into the AST as a typed-nil
  pointer, and parsing hangs neither on those inputs nor on thousands of stray
  `}` tokens.
- `pkg/lexer/lexer_keyword_test.go` — the keyword reverse lookup
  (`TokenKind.Keyword`/`IsKeyword`) the parser uses to spell keywords in
  diagnostics.
- `pkg/e2e/e2e_keyword_item_test.go` — the same rejection end to end
  (lex → parse → sema): `fn use() -> i32 { .. }` is reported, not hung,
  and the declarations around it still reach the later stages.
- `pkg/sema/sema_test.go` — type-checking of hello-world, undefined-name
  errors, type-mismatch errors, struct field resolution, method-call
  resolution, primitive type inference.
- `tests/integration/test_string_is_ascii.kova` — `String.is_ascii()`
  regression tests (ASCII vs non-ASCII, multibyte UTF-8, empty string,
  String-typed values, `as_bytes()` view).
- `tests/integration/test_utf8_validation.kova` — RFC 3629 validation:
  empty, ASCII, 2/3/4-byte boundaries (`U+007F`, `U+0080`, `U+07FF`,
  `U+0800`, `U+FFFF`, `U+10000`, `U+10FFFF`), overlongs, surrogates,
  out-of-range code points, truncated sequences, invalid continuation
  bytes, `String::from_utf8`, `utf8_char_count`.
- `tests/integration/test_string_chars.kova` — Unicode scalar-value
  iteration: empty, ASCII, 2-byte (`café`), 3-byte (`こんにちは`), 4-byte
  (`😀`), mixed (`Hi😀世`), boundary codepoints, borrowing & lifetime,
  for-loop over `String` directly, for-loop over `&str` literal.
- `tests/integration/test_string_index*.kova` — string indexing `s[i]` as a
  *byte* offset returning the declared `char` (i32): the literal, i32, i64 and
  usize spellings and both the `&str` and `String` layouts
  (`test_string_index.kova`), the byte-versus-scalar distinction on a multibyte
  string (`test_string_index_multibyte.kova`: `"aébc"` is 5 bytes but 4
  scalars, and `s[i]` agrees with `byte_at`), and the three runtime panics that
  pin the bounds check (`test_string_index_out_of_range.kova`,
  `test_string_index_negative.kova`,
  `test_string_index_literal_out_of_range.kova`).
- `tests/integration/test_int_assoc_constants.kova` — `MAX`/`MIN` on every
  primitive integer type as an integer literal of the named type: all twenty
  boundary values, the annotated-`let` spelling (`let x: u64 = u64::MAX`), a
  call argument and an operand; the negative companion
  `test_int_assoc_constants_unknown_member.kova` pins the precise
  `type i64 has no associated constant FOO; …` diagnostic. The resolution and
  the literal representation are pinned by `pkg/sema/checker_assoc_const_test.go`.
- `tests/integration/test_int_assoc_const_operand.kova` — a *wide* operand beside
  a narrow bare-literal sibling: `i64::MAX > 0` and `0 < i64::MAX` in both operand
  orders, the literal spelling `9223372036854775807 > 0`, `i64::MIN < 0`, the
  suffixed (`i64::MAX > 0i64`) and typed-local spellings, `u64`/`usize`/`isize`
  siblings, a call argument and an `if` condition, and arithmetic on a wide
  constant; the negative companion
  `test_int_assoc_const_operand_out_of_range.kova` pins the deliberate boundary
  (a wide constant beside a *typed* operand the promoted type cannot hold is still
  `integer literal 18446744073709551615 does not fit in i32`, since `i32` and `u64`
  share no lossless common type). The literal operand's range check follows the
  *promoted* operand type, pinned by `pkg/sema/checker_binary_lit_promoted_test.go`
  (positive: `small < i64::MAX` and `small + 9000000000` with `let small: i32 = 5`
  compute in `i64`; negative: `i32`/`u64`, `i32`/`u32` and the `u8` sibling keep the
  range message). The sibling rule in
  both directions is pinned by `pkg/sema/checker_binary_lit_widen_test.go`
  (`TestNarrowSiblingRetypesTheLiteralInBothOrders`,
  `TestNarrowSiblingOutOfRangeKeepsRangeMessage`) and, for the inferred
  narrower-than-`i32` case, by `tests/integration/test_int_lit_narrow_sibling_order.kova`
  with the negative companion `test_int_lit_narrow_sibling_out_of_range.kova`.
- `tests/integration/test_string_plus_concat.kova` / `test_string_compare.kova`
  — the string operators: run-time concatenation for all four `&str`/`String`
  operand spellings (plus chaining and empty operands on either side) and all
  six comparison operators (`String` against `&str` in both positions, prefix
  ordering, use as an `if` condition), with the negative companions
  `test_string_minus.kova`, `test_string_plus_nonstring.kova` and
  `test_string_plus_bool.kova`. The typing rules and the emitted runtime calls
  are pinned by `pkg/sema/checker_stringop_test.go` and
  `pkg/codegen/llvm/emitter_stringop_test.go`.
- `tests/integration/test_string_escapes.kova` — a string literal's emitted
  LLVM constant declares exactly the byte count its text decodes to: `\"` (a
  real quote, three bytes), `\\`, `\n`, `\t`, a literal mixing all of them, and
  the same literals nested in an f-string interpolation, with the escaping
  pinned by `pkg/codegen/llvm/emitter_more_test.go` and the
  declared-length/decoded-text agreement by
  `pkg/e2e/e2e_string_escape_test.go`.
- `tests/integration/test_vec_algorithms.kova` — `Vec.map` / `Vec.filter`
  / `Vec.fold`: empty/single/multiple-element collections, output-type
  change (i32 → String), capturing closures, chained composition,
  fold with non-zero initial accumulator, fold where accumulator type
  differs from element type.
- `tests/integration/test_vec_algorithms_neg.kova` — negative tests for
  map/filter/fold (param type mismatch, etc.).
- `tests/integration/test_module_imports.kova` — `use std::string` /
  `use std::collections`: imported functions, public types, cross-module
  generic calls, duplicate imports, local shadowing of built-ins.
- `tests/integration/test_module_imports_neg.kova` — unknown module error.
- `tests/integration/test_module_imports_unknown_name.kova` — unknown
  name in imported module error.
- `tests/integration/test_module_import_io.kova` — `use std::io` end-to-end
  (print/println/write_bytes/eprintln).
- `tests/integration/test_module_import_fs.kova` — `use std::fs` end-to-end
  (write/read/exists/remove).
- `tests/integration/test_module_import_unknown_std.kova` — unknown
  std module error.
- `tests/integration/test_module_import_io_unknown_name.kova` — unknown
  std::io name error.
- `tests/integration/test_cross_module_collections.kova` — `use
  std::collections` combined with built-in `Vec.map/filter/fold`.
- `tests/integration/user_module_vis/` — directory test verifying
  that private functions in user modules cannot be accessed from
  importers (negative test).
- `tests/integration/e2e_io_stdout.kova` — program A: stdout via
  `std::io` (print/println/write_bytes).
- `tests/integration/e2e_io_stdin.kova` — program B: stdin via
  `std::io` (reads lines from a `.stdin` file piped by the harness).
- `tests/integration/e2e_io_read_all.kova` — read entire stdin via
  `io::read_all`.
- `tests/integration/e2e_io_eof.kova` — EOF detection via `io::eof()`.
- `tests/integration/e2e_binary_io.kova` — byte-level I/O with
  embedded NUL bytes (verifies `byte_at`, `byte_len`, `write_bytes`
  preserve explicit length).
- `tests/integration/e2e_fs_read_write.kova` — program C/D: file
  read/write via `std::fs` (write/read/append/remove round-trip).
- `tests/integration/e2e_wordcount.kova` — program F: realistic CLI
  utility (line/word/byte counter reading from stdin).
- `tests/integration/e2e_cross_module_io.kova` — program E:
  cross-module integration (std::io + std::string + std::fs).
- `tests/integration/e2e_*.kova` (other) — earlier end-to-end
  programs (ASCII validation, Unicode iteration, UTF-8 validation,
  generic collection processing, cross-module integration).

The integration test runner supports stdin injection via a paired
`.stdin` file: if `tests/integration/<name>.stdin` exists, its
contents are piped to the program's stdin before comparing stdout
against the `.expected` file. A paired `<name>.stdin_closed` marker
instead runs the program with stdin closed (`0<&-`), which is how the
`std::io` error path is exercised: `read_line_result()` must return
`Err`, not EOF. The piped form is used by the e2e_io_stdin,
e2e_io_read_all, e2e_io_eof, e2e_io_rlr_*, and e2e_wordcount tests.

The pass count is printed at the end of the integration run, in this shape:

```
Results: N passed, 0 failed (0 skipped)
All tests passed!
```

`N` is a property of the tree, not of the harness, so it is read off that line
rather than remembered: `tests/run_integration.sh` counts one case per top-level
`*.kova` file, per directory holding `main.kova`, and per directory with no
`main.kova` but a sibling `<dir>.expected`, and its header carries the census
command and the totals measured at named commits (716 at `0787f48`, 717 at
`f157246`, 721 at `3e3cda4`, each figure read from that run's own `Results:`
line with the census agreeing). A total copied forward from an older tree is how
two stale figures survived in this document after the corpus had moved past
them - one of them by more than two hundred cases - and the same remembered
number is how a plan came to expect a total that no tree reported.

### Packaging the release

The release archive is the repository's source tree, and it is built
reproducibly:

```sh
make package                        # build, verify and install kova-compiler.zip
scripts/package.sh -o /tmp/kova.zip # ... and keep a copy at /tmp/kova.zip
scripts/package.sh /tmp/dest        # install into /tmp/dest only
```

`make package` runs `scripts/package.sh`, which writes the archive with
`scripts/package_zip.py` - not with `zip(1)`, which stamps every entry with the
file's own mtime, records the packaging machine's local time zone and is not
installed everywhere. The format rules are:

- every entry carries one fixed timestamp (`2026-10-16 00:00:00`), never a
  file's mtime, so two runs over an unchanged tree produce byte-identical
  archives;
- every entry keeps its on-disk permission bits, so `tests/run_integration.sh`
  and `scripts/*.sh` are still executable after extraction while data files are
  not made executable;
- entries are stored in ascending name order at the archive root, with no
  wrapping directory and no stored directory entries - an extracted archive is
  the source tree itself;
- the build outputs are never packaged (`kova`, `a.out`, `out.ll`, plus the
  retired `runtime/kova.o` / `runtime/libkova.a` names, still listed so an older
  tree cannot ship them), and neither is `.git/` or `__pycache__/`;
- `unzip -t` runs on the finished archive, and every installed copy is compared
  to the built archive by sha256, so a truncated copy cannot be shipped
  silently; the run ends with a report naming the entry count, the size and the
  sha256 of the archive.

`pkg/harness/package_test.go` pins the whole procedure: byte-identical archives
across two runs, the fixed stamp, the preserved modes, the exclusions, the
ascending root-level order, the fact that the digest really depends on the tree,
and the two refusals (an unknown option, and a source tree with nothing in it).

---

## License

Licensed under the **MIT License**. See [`LICENSE`](./LICENSE) for the full
text.

Copyright (c) 2025 **Kova Compiler Contributors**.
