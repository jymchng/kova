# Baseline gate — measured before p1-00

Every PRD in `prds/` is judged by the same three suites. Those suites were
already green, and their exact totals were already known, *before* the first
PRD touched the tree. This file is the reference those later runs are compared
against; without it, "the suites are still green" has no meaning, because nobody
recorded what green looked like or how many cases it covered.

**Measured at commit** `707e4bb` *(`chore: ignore build artifacts and untrack the
kova binary`), working tree clean.*

## Result

| Suite | Command | Result |
| ----- | ------- | ------ |
| Go unit tests | `make test` | **1171 passed, 0 failed, 3 skipped** across 13 packages |
| Integration | `make test-integration` | **446 passed, 0 failed, 0 skipped** |
| Acceptance | `make test-acceptance` | **27 passed, 0 failed, 0 skipped** |

No suite is red at baseline. The gate is open: p1-00 starts from a measured,
all-green tree, so any later failure belongs to the change that introduced it
rather than to unmeasured pre-existing breakage.

## Toolchain

| Tool | Version |
| ---- | ------- |
| Go | `go1.26.8 linux/amd64` |
| LLVM (`llc`) | `Ubuntu LLVM version 21.1.8`, default target `x86_64-pc-linux-gnu` |
| gcc | `15.2.0` (builds `runtime/libkova.a`) |

## How the numbers were taken

`go test ./...` alone is not evidence: Go caches results, and a cached `ok` line
is a memory of a run, not a run. The unit totals below come from
`go test ./... -count=1 -v`, which forces every test to execute and prints one
`--- PASS:`/`--- FAIL:`/`--- SKIP:` line per test.

The two shell suites are not cached; `tests/run_integration.sh` and
`tests/run_acceptance.sh` build `./kova` first and then compile-and-run each
case, so their summary lines are direct counts.

### Per-package unit tests (`go test ./... -count=1 -v`)

All 13 packages report `ok`:

```
ok  github.com/kova/kova-compiler/cmd/kova        0.091s
ok  github.com/kova/kova-compiler/pkg/ast         0.008s
ok  github.com/kova/kova-compiler/pkg/codegen/llvm 0.283s
ok  github.com/kova/kova-compiler/pkg/diagnostics 0.011s
ok  github.com/kova/kova-compiler/pkg/e2e         0.593s
ok  github.com/kova/kova-compiler/pkg/harness     63.157s
ok  github.com/kova/kova-compiler/pkg/lexer       0.008s
ok  github.com/kova/kova-compiler/pkg/manifest    0.074s
ok  github.com/kova/kova-compiler/pkg/meta        0.074s
ok  github.com/kova/kova-compiler/pkg/modloader   0.181s
ok  github.com/kova/kova-compiler/pkg/parser      0.575s
ok  github.com/kova/kova-compiler/pkg/sema        0.585s
ok  github.com/kova/kova-compiler/pkg/source      0.067s
```

`pkg/harness` dominates the wall clock (~63 s of ~67 s): it is the package that
drives the real toolchain end to end.

### The three baseline skips are pre-existing, not new

A skipped test is neither a pass nor a failure, so each one is named here. All
three sit in `pkg/e2e` and each declares a known hang, which is why it is
skipped rather than asserted:

| Test | File | Declared reason |
| ---- | ---- | --------------- |
| `TestVariadicGeneric` | `pkg/e2e/e2e_coverage_test.go:132` | "variadic generics are not fully supported and may hang the compiler" |
| `TestWherePredicateFail` | `pkg/e2e/e2e_full_test.go:1227` | "where predicate evaluation may hang the compiler — known limitation" |
| `TestMacroStepLimit` | `pkg/e2e/e2e_full_test.go:1386` | "recursive macros may hang the compiler — known limitation" |

The baseline is therefore 1171 passing and 3 known-limitation skips. A PRD that
turns one of these skips into a pass must say so; a PRD that adds a fourth skip
is hiding a defect and fails this gate.

## Fixture accounting

p1-00 promises to migrate the diagnostics of *every* existing fixture, and it
states the counts it will migrate. Those counts were checked against the tree
rather than trusted:

| Class | Integration | Acceptance | Total | p1-00 claim |
| ----- | ----------- | ---------- | ----- | ----------- |
| Negative (`.expected` starts with `error:`) | 154 | 14 | **168** | 168 ✔ |
| Warning (`.expected` starts with `warning:`) | 2 | 2 | **4** | 4 ✔ |
| Positive (compiles and runs, output compared) | 290 | 11 | 301 | — |
| **All cases** | **446** | **27** | **473** | — |

The two numbers p1-00 depends on are exact, so its scripted rewrite has a known
target: 168 prefix edits plus 4 warning prefix edits, and 301 fixtures whose
expected output must not move.

The case totals themselves (446 and 27) are what the harnesses actually run.
That is worth stating explicitly, because they are *larger* than the counts
usually quoted for these suites: `tests/integration` holds 440 `.kova` cases and
single-file crates, plus 6 directory cases with no `main.kova`
(`test_import_cycle_walk`, `test_import_cycle_walk_self`, `test_inline_mod_walk`,
`test_mod_not_found_walk`, `test_walk_std_unknown`, `test_walk_std_use`) that are
compiled through the flat directory-walk entry mode. Any future "the suite count
did not change" check must compare against 446 and 27, not against a remembered
smaller number.

## Known pre-existing warnings (not failures, but recorded)

`make runtime` succeeds and emits three `-Wdiscarded-qualifiers` warnings, all in
`kova_str_split` in `runtime/kova.c` (lines 1037, 1058, 1068), e.g.:

```
runtime/kova.c:1068:29: warning: assignment discards 'const' qualifier from pointer target type
 1068 |     res.parts[part_idx].ptr = s + start;
```

These are baseline behaviour, not something a PRD introduced. They are recorded
here so that (a) no later run mistakes them for a regression, and (b) whichever
PRD touches `kova_str_split` knows there is a latent `const`-correctness defect
waiting there rather than discovering it from scratch.

## Clean-tree invariant

After all three suites ran, `git status --porcelain` was still 0 lines. The
build outputs the suites regenerate (`./kova`, `runtime/kova.o`,
`runtime/libkova.a`, intermediate `.ll`/`.o`/`a.out`, `__pycache__/`) are all
ignored, so a test run leaves no diff behind. Every PRD commit can therefore be
reviewed as a source diff only, and a dirty tree after a test run means a new
artifact escaped `.gitignore` — a defect in its own right.

## Reproducing this baseline

```sh
git checkout 707e4bb
make build && make runtime          # compiler + C runtime
go test ./... -count=1 -v           # 1171 pass, 0 fail, 3 skip
make test-integration               # 446 passed, 0 failed
make test-acceptance                # 27 passed, 0 failed
git status --porcelain              # must print nothing
```
