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
whole-corpus MODE sema: 32 of 870 fixtures byte-identical to stage-0,
11 permitted to differ, 803 refused by the analyzer, 24 refused by the parser
```

So the analyzer covers name resolution, the literal and builtin shape rules, the
string-operand operator rules (`E-TYPE-007/009/010/012`) and the compound
assignment rule (`E-TYPE-044`) - eleven codes in all - for the slice those 43
fixtures use, and refuses the rest rather than printing an empty `@DIAG` body it
did not earn: 803 files hit a construct `compiler/sema.kova` does not model, and
24 are outside the Kova *parser* (`compiler/PARITY.md`) and never reach semantic
analysis at all. Both refusals are exit 2 with no block on stdout, and the test
fails if the message stops naming one of the two contract documents.

### Which constructs to write next

A count says how far the slice reaches; it does not say *where* to push. The
driver names the construct it refuses, and `scripts/sema-corpus.py` collects
those names into a histogram, so the next production to write is a measurement
rather than a guess:

```
$ scripts/sema-corpus.py            # rebuilds both sides, then measures
corpus=870 (stage-0 accepts 542, rejects 328)
classification: diverge=11, refuse-analyzer=803, refuse-parser=24, same=32
positives: same=21 diverge=0 refused=521
negatives: same=11 diverge=11 refused=306
refusal reasons (count, whether stage-0 accepts the fixture):
   110 pos  a parameter type
   101 pos  a `struct` declaration
    57 pos  a `mod` declaration
    46 neg  a type annotation
    44 neg  a `struct` declaration
    42 pos  a call through a qualified name or a type-argument list
    36 pos  an `enum` declaration
    ...
```

Read the `pos`/`neg` column before optimising: a class with a large `pos`
count is capability the analyzer is missing on programs stage-0 *accepts* (so
modelling it turns refusals into `same`), while a large `neg` count is a rule
the analyzer cannot check (so modelling the construct without the rule turns a
clean refusal into a silent accept, which is the one outcome this contract
forbids). The two biggest classes today are parameter types (110 accepted
fixtures) and `struct` declarations (101), and both are gated on the same
missing layer: a type representation, so a declared type can be resolved
instead of refused.

Every refusal name in that histogram is an arm of `compiler/sema.kova`'s
catch-alls - one arm per AST variant, so a new construct gets its own line
instead of joining "this expression" - and `--list <class>` names the fixtures
behind a count.

The 11 divergences are measured, not permitted by degree:
`pkg/harness/testdata/sema_parity_divergences.txt` names each one, with the class
it belongs to (10 silent accepts of programs stage-0 rejects, and 1 fixture where
the driver reports `E-CALL-114 unknown function` instead of stage-0's
`E-CTOR-002`). That list may only shrink, and a name on it that starts agreeing
is logged as progress to prune - which is how the eleven names pruned so far were
removed rather than forgotten: five by the six-diagnostic slice, and six more
(the four string-operator fixtures and the two compound-assignment ones) when
`check_binary`/`check_compound` were wired to the walkers and a `let` binding
started carrying its initialiser's type.

## What parity will mean when the analyzer is complete

The contract above is the whole criterion: when every fixture is either
byte-identical or refused, the permit list is empty, and the refusal counts are
zero, `MODE sema` claims what `kova check` claims. The three capability gaps that
account for today's numbers — module/`use`-tree resolution, the type rules whose
codes the analyzer cannot yet emit, and pattern/exhaustiveness — are tracked
separately; this document fixes the format they will be judged in.
