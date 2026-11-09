# The Kova Language Specification

**Version 1.0 — covering the Kova v1 compiler.**

This directory is the normative description of the Kova programming language:
its source text, grammar, static semantics, dynamic semantics, runtime
contract, diagnostics, and standard library. It is written for language users,
compiler implementers, and test authors. It is deliberately independent of any
one implementation file, but every normative claim is grounded in the shipped
compiler and in tests that execute it.

## Status

| Item | Value |
| --- | --- |
| Specification version | 1.0 |
| Language version | Kova v1 |
| Compiler reference | `cmd/kova` in this repository |
| Normative chapters | `01` through `11` |
| Conformance and deviations | `11-conformance.md` |
| Complete diagnostic registry | Appendix A of `09-diagnostics.md` |
| Test evidence | `tests/integration/`, `tests/acceptance/`, `pkg/**/*_test.go` |

The specification describes the language the compiler accepts today, including
its documented limits. It does not promise features listed as non-goals or
"not implemented" in `11-conformance.md`. Where the specification and the
compiler disagree, that is a defect in one of them and must be reported; do not
silently follow the compiler.

## Normative language

The key words **MUST**, **MUST NOT**, **REQUIRED**, **SHALL**, **SHALL NOT**,
**SHOULD**, **SHOULD NOT**, **RECOMMENDED**, **MAY**, and **OPTIONAL** in this
document are to be interpreted as described in RFC 2119 and RFC 8174.

A **normative** statement defines conformance. An **informative** statement
explains, illustrates, or records implementation evidence. Code examples are
normative when the surrounding text says so; otherwise they are illustrative.
Examples that are complete programs are marked `<!-- kova:program -->` and are
checked by `spec/check.sh`.

## Document map

| Chapter | Title | Normative content |
| --- | --- | --- |
| [00](00-conventions.md) | Conventions | Source model, names, spans, diagnostic format, conformance |
| [01](01-lexical.md) | Lexical structure | Encoding, comments, tokens, identifiers, literals, f-strings |
| [02](02-grammar.md) | Grammar | Complete EBNF and operator precedence |
| [03](03-types.md) | Type system | Types, generics, traits, aliases, inference, coercions, layout |
| [04](04-expressions.md) | Expressions | Evaluation order, operators, control flow, closures, async, `?`, `try`, `with` |
| [05](05-items-and-statements.md) | Items and statements | Declarations, patterns, bindings, blocks, loops |
| [06](06-modules.md) | Modules and novas | Files, `mod`, `use`, visibility, loading, cycles |
| [07](07-memory.md) | Ownership and memory | Moves, borrows, initialization, GC, panic, resource release |
| [08](08-runtime-abi.md) | Runtime and ABI | LLVM lowering, representations, calling convention, runtime services |
| [09](09-diagnostics.md) | Diagnostics | Format, code registry, severity, recovery, limits |
| [10](10-standard-library.md) | Standard library | `std::*` modules and built-in container methods |
| [11](11-conformance.md) | Conformance | Feature/test matrix, deviations, unsupported features |

## Reading order

A reader new to Kova should read `00`, `01`, `02`, and `03` in order, then
`04` and `05`, then `06` and `07`. `08` through `10` are reference material.
`11` is the audit trail: it maps every feature to executable evidence and lists
every known deviation from the idealised design.

## Conformance

An implementation conforms to this specification if it:

1. accepts every program in the positive conformance set,
2. rejects every program in the negative conformance set with the specified
   diagnostic code, and
3. produces the specified observable behaviour for every executable program.

The reference conformance sets are the integration suite (`tests/integration`)
and the acceptance suite (`tests/acceptance`). `spec/check.sh` verifies the
specification's own examples and checks that the suites pass. The matrix in
`11-conformance.md` names the specific tests for each normative section.

## Checking the specification

`spec/check.sh` extracts and checks the complete programs embedded in this
directory, then runs the selected conformance suites:

```sh
spec/check.sh --spec         # marked specification examples only
spec/check.sh --unit         # Go unit tests (make test)
spec/check.sh --integration  # integration programs (make test-integration)
spec/check.sh --acceptance   # acceptance programs (make test-acceptance)
spec/check.sh --all          # every check; the default with no flag
```

The compiler is taken from `$KOVA`, then `./kova`; if neither exists the script
runs `make build`. Each marked example is written to its own temporary
directory and checked with the reference compiler. A complete program is marked
with an HTML comment containing `kova:program` immediately before its `kova`
code fence. An optional `kova:output` comment block gives the exact stdout, in
which case the script also runs the program and compares the output. The exact
syntax is shown in `11-conformance.md` §2; `KEEP_SPEC_TMP=1` keeps the extracted
programs for inspection. A marked example that does not compile is a defect in
this specification, not a reason to relax the marker.

## Versioning

The specification version follows the language version. A change that alters
observable behaviour, accepted syntax, or a diagnostic code is a specification
change and MUST update the affected chapter and `11-conformance.md`. Diagnostic
codes are stable identities: a code is never reused or renumbered, and its
meaning never changes (see `09-diagnostics.md`).

## Source of truth

The specification is derived from, and continuously checked against:

- the lexer, parser, checker, and emitter under `pkg/` and `cmd/kova`;
- the language reference in `README.md`, which is user-facing prose;
- the PRDs under `prds/`, which record feature contracts and deviations;
- the executable tests under `tests/` and `pkg/**/*_test.go`.

When those disagree, the executable test is the strongest evidence of current
behaviour, the PRD is the strongest evidence of intended behaviour, and the
difference is recorded in `11-conformance.md` rather than hidden.
