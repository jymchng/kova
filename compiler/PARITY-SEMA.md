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

The Kova side will be `compiler/main.kova` in `MODE sema`, and
`pkg/harness/sema_parity_test.go` will run both over `tests/integration` and
`tests/acceptance`, failing on the first divergence with the file, the line and
the diagnostic.
