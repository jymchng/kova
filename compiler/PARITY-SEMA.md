# Semantic parity contract (stage-0 sema vs the Kova analyzer)

Goal #10's acceptance criterion is the same shape as the front end's
(`compiler/PARITY.md`): the Kova-written analyzer must emit **the same
diagnostics** as stage-0 for every fixture, and a byte diff is the test. This
document fixes the format; `pkg/semadump` implements the stage-0 side.

## What is compared

For each fixture, stage-0's own pipeline runs and every entry of its
`diagnostics.Bag` is printed, in bag order, with:

* the severity,
* the diagnostic code,
* the span,
* the message text, byte for byte.

That covers the goal's three requirements (code, span, message) and adds
severity, because sema emits notes and warnings as well as errors: a note has no
code of its own, so a note rendered as an error would otherwise compare equal.

Order matters: two analyzers that find the same diagnostics in a different order
have different behaviour, so the diff is sensitive to it.

## Block format

Same driver protocol as the front end (stdin `MODE ...`, then one path per
line), one block per file:

```
@@FILE <path>
@DIAG
d <severity> <code> <span> "<message>"
@@END
```

* `<severity>` is `error`, `warning` or `note`.
* `<span>` is `<sl>:<sc>-<el>:<ec>@<so>-<eo>` (1-indexed line and column, raw
  byte offsets), as in the front-end contract.
* `<message>` is escaped exactly as `compiler/PARITY.md` specifies.

A file with no diagnostics gets the empty `@DIAG` body: an accepted program and
a program whose diagnostics were not reproduced are different results, and only
the empty body says the analyzer accepted it.

## What each side runs

Stage-0 (`cmd/semadump` -> `pkg/semadump.Run`) reproduces `kova check`, not a
bare `sema.Analyze`: it loads the file's own nova through `pkg/modloader`
(honouring `mod` declarations and `use` trees), appends the Kova-written runtime
sources via `pkg/rtsrc` (the runtime is part of every compilation), and then
calls `sema.AnalyzeModules`. A fixture that calls a runtime function therefore
gets the same module the real compiler sees, and the Kova analyzer has to resolve
it the same way.

## Reference and usage

```
go build -o /tmp/semadump ./cmd/semadump
printf 'MODE ast\ntests/integration/archetype_recursive.kova\n' | /tmp/semadump
```

prints

```
@@FILE tests/integration/archetype_recursive.kova
@DIAG
d error E-TYPE-027 14:5-14:9@649-653 "recursive struct `Node` has infinite size (...)"
@@END
```

## The diagnostics the analyzer can emit

The slice in `compiler/sema.kova` is a slice, so the honest way to read the
numbers below is to know exactly which rules it carries. Six, each copied from
the stage-0 rule that produces it rather than invented:

| code | stage-0 rule it reproduces | emitted at |
| --- | --- | --- |
| `E-TYPE-035` | a name in value position that no `let`, parameter, function, builtin or `pub fn` of `std` introduces | the name |
| `E-CALL-114` | a call whose callee is a single-segment name that is no function and no builtin/std name | the callee |
| `E-TYPE-037` | `pkg/sema/checker_helpers.go`'s `intSuffix`/`suffixType`: a literal whose suffix is not an integer (or `f32`/`f64`) type | the literal |
| `E-TYPE-043` | the same file's `floatSuffix`: a float literal whose suffix is not `f32`/`f64` | the literal |
| `E-CALL-092` | `pkg/sema/checker_calls.go`: `arg_count()` takes none, `arg(i)` takes exactly one | the call |
| `E-CALL-091` | the same place: `arg(i)`'s index must be an integer | the call |

Everything else refuses. That is the property this document exists to keep:
`MODE sema` may only print a `@DIAG` body it earned, so a construct outside the
slice stops the process with exit 2 and a message naming this file, never an
empty body that a reader would mistake for "stage-0 found nothing".

## Where the two sides stand today

The Kova side is `compiler/main.kova` in `MODE sema`, and
`pkg/harness/sema_parity_test.go` runs both over every `.kova` file in
`tests/integration` and `tests/acceptance`, failing on the first divergence with
the file, the line and the diagnostic.

Measured by that test (`go test ./pkg/harness -run
TestSemaParityWholeCorpus -v`), over all 870 fixtures:

```
whole-corpus MODE sema: 26 of 870 fixtures byte-identical to stage-0,
17 permitted to differ, 803 refused by the analyzer, 24 refused by the parser
```

So the analyzer covers name resolution plus those four literal/builtin rules for
the slice those 43 fixtures use, and refuses the rest rather than printing an
empty `@DIAG` body it did not earn: 803 files hit a construct
`compiler/sema.kova` does not model, and 24 are outside the Kova *parser*
(`compiler/PARITY.md`) and never reach semantic analysis at all. Both refusals
are exit 2 with no block on stdout, and the test fails if the message stops
naming one of the two contract documents.

The 17 divergences are measured, not permitted by degree:
`pkg/harness/testdata/sema_parity_divergences.txt` names each one, with the class
it belongs to (16 silent accepts of programs stage-0 rejects, and 1 fixture where
the driver reports `E-CALL-114 unknown function` instead of stage-0's
`E-CTOR-002`). That list may only shrink, and a name on it that starts agreeing
is logged as progress to prune - which is how the five names pruned by the
six-diagnostic slice were removed rather than forgotten.

## What parity will mean when the analyzer is complete

The contract above is the whole criterion: when every fixture is either
byte-identical or refused, the permit list is empty, and the refusal counts are
zero, `MODE sema` claims what `kova check` claims. The three capability gaps that
account for today's numbers — module/`use`-tree resolution, the type rules whose
codes the analyzer cannot yet emit, and pattern/exhaustiveness — are tracked
separately; this document fixes the format they will be judged in.
