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
| `E-TYPE-001` | `checkIntLitFits` (`pkg/sema/checker_exprs.go`): an integer literal a declared type cannot represent - `integer literal 300 does not fit in u8` | the literal |
| `E-TYPE-015` | `checkDeclaredReturn` (same file): a value a declared return type cannot accept - `cannot return &str from a function declared to return i32` | the `return` statement, or the trailing expression |

One of the two boundaries is a rule now, and it was a silent accept before: a
`use` declaration used to be skipped, so a program naming a module that is not
there diffed clean against stage-0. The analyzer resolves the standard library
the way `pkg/modloader` does - the longest prefix of the path whose `/`-joined
segments name a module in the tree (`std::io` -> `io`, `std::net::tcp` ->
`net/tcp`, `std::convert::From` -> `convert`) - against `std_module_exists` in
the generated `compiler/sema_names.kova`, which `cmd/semagen` derives from the
same std files (18 module paths today, one entry per file, so a directory that
holds no `mod.kova` is not a module and `use std::net;` does not resolve).
`pkg/harness/sema_use_tree_test.go` pins both halves of that rule.

What stays a refusal is every import the standard library alone cannot settle: a
path not rooted at `std` (a sibling module, `crate`, `self`, `super`, `nova` need
the project loader), an alias, a glob or a group (each binds a name this slice
does not track), a bare `use std;`, and a `std` path with no module behind it.
That last one is deliberately a refusal and *not* `E-MOD-NOTFOUND`: stage-0's
message embeds the searched-path list `cmd/kova` derives from the executable's own
directory, so the analyzer cannot reproduce it byte for byte, and a hand-written
approximation would be a divergence dressed as a rule.

The other boundary is a return value at a declared return type whose pair this
slice cannot decide - a value whose type it cannot see, a declared type it cannot
resolve (a path, a generic application, a `&T` other than `&str`, a tuple, an
array, `i128`/`u128`/`f16`/`f128`), or a magnitude its `i64` arithmetic cannot
hold. Refusing there is the whole point: an empty `@DIAG` body
for a program stage-0 rejects reads exactly like an accepted program, and only a
refusal can be told apart from it.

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
TestSemaParityWholeCorpus -v`), over all 872 fixtures at `a791c9d`:

```
whole-corpus MODE sema: 61 of 872 fixtures byte-identical to stage-0,
0 permitted to differ, 787 refused by the analyzer, 24 refused by the parser,
46.082s; every listed name still diverges
```

(The corpus was 870 files for every measurement before `fbd1f9c`; the two
fixtures that commit added, `test_rc_element_read_copy.kova` and
`test_rc_vec_pop_transfer.kova`, are the difference, and both are refused by the
analyzer.)

So the analyzer covers name resolution, the literal and builtin shape rules, the
string-operand operator rules (`E-TYPE-007/009/010/012`), the compound
assignment rule (`E-TYPE-044`) and the declared-return-type boundary
(`E-TYPE-001`, `E-TYPE-015`) - sixteen codes in all, listed in the count
section below - for the slice those 61 non-refused fixtures use, and refuses the
rest rather than printing an empty `@DIAG` body it did not earn: 787 files hit a
construct `compiler/sema.kova`
does not model, and 24 are outside the Kova *parser* (`compiler/PARITY.md`) and
never reach semantic analysis at all. Both refusals are exit 2 with no block on
stdout, and the test fails if the message stops naming one of the two contract
documents.

That test builds both sides from the tree it is run in - `cmd/kova`, then
`compiler/main.kova` with it, then `pkg/semadump.Block` over the same list - so
a sweep cannot score the analyzer against a driver binary left over from an
earlier commit. It also asserts the two things a count cannot: every fixture is
accounted for by exactly one of the four outcomes, and the number actually
compared has a floor (`semaParityMinCompared`), so "the analyzer started
refusing everything" fails instead of quietly shrinking the comparison to the
one fixture that still agrees.

### The baseline these numbers are measured against (97285a3)

The counts above are today's. The baseline they move against is `97285a3`, the
commit the whole-corpus sweep was first run against (`dc88ac0` added
`pkg/harness/sema_parity_test.go` and changed no analyzer code, so the two trees
are the same slice), and it reproduces exactly from that commit:

```
$ git worktree add --detach /tmp/wt 97285a3     # 870 corpus files there
$ cp scripts/sema-corpus.py /tmp/wt/scripts/    # the script landed in 83f5b8b
$ cd /tmp/wt && scripts/sema-corpus.py --bindir /tmp/bin
corpus=870 (stage-0 accepts 542, rejects 328)
classification: diverge=22, refuse-analyzer=803, refuse-parser=24, same=21
positives: same=20 diverge=1 refused=521
negatives: same=1 diverge=21 refused=306
```

That is 43 fixtures the analyzer does not refuse (21 agree, 22 diverge) and 827
it refuses (803 by the analyzer, 24 by the parser), with no crash on either
side. The 22 are the number worth keeping, because they are not 22 of one kind:

| class | count | fixtures |
| --- | --- | --- |
| silent accept: an empty `@DIAG` body on a program stage-0 rejects | 18 | the two literal-suffix fixtures (`test_int_suffix_unknown`, `test_float_literal_suffix_f128`), the six string-operand and compound-assignment fixtures (`test_string_minus`, `test_string_plus_bool`, `test_string_plus_nonstring`, `test_mixed_width_arith_str`, `compound_assign_float_bitwise`, `compound_assign_str_ref`), the four declared-return-type fixtures (`test_return_type_mismatch`, `test_return_literal_out_of_range`, `test_trailing_return_mismatch`, `test_trailing_literal_out_of_range`) and the six module fixtures (`test_module_import_unknown_std`, `test_module_imports_neg`, `test_nested_std_unknown_module`, `test_walk_std_unknown/x`, `use_tree/facade`, `program5_use_tree/facade`) |
| false positive: a diagnostic stage-0 does not print | 1 | `test_debug_assert`, twice `E-CALL-114 unknown function debug_assert`, because a prelude builtin was not in the hand-written name table |
| wrong code or span | 3 | `test_argv_arity` and `test_argv_index_type`, which report `E-CALL-114` where stage-0 reports `E-CALL-092` and `E-CALL-091`, and `test_generic_ctor_ambiguous`, which reports `E-CALL-114` for `E-CTOR-002` |

The positive/negative split of the same run is the part a total hides: stage-0
accepts 542 fixtures and the analyzer agreed with 20 of them (1 diverged, 521
refused), while stage-0 rejects 328 and the analyzer agreed with exactly 1
(`test_bare_block_scope`; 21 diverged, 306 refused). Refusing is not a neutral
outcome - it covers 521 acceptances and 306 rejections - which is why the column
this contract is judged on is `same` and not `refused`.

Reproducing that by hand has one trap worth writing down, because it cost a
turn: the block header is `@@FILE `, seven characters, so a line split at
`[8:]` drops the first byte of every path, every key mismatches, and the run
reads as "agree 0, diverge 43". `scripts/sema-corpus.py` splits at
`len("@@FILE ")`; a hand-written batch has to do the same.

### The positive/negative split, which is the number a total hides

The classification above counts four outcomes over one corpus. Which *half* of
the contract each outcome lands on is the split, and it is the one to measure
progress against, because a refusal is not a neutral result: it covers most of
both halves.

| stage-0 | fixtures | `same` | `diverge` | refused |
| --- | --- | --- | --- | --- |
| accepts (`@DIAG` empty) - `97285a3` | 542 | 20 | 1 | 521 |
| rejects (a diagnostic) - `97285a3` | 328 | 1 | 21 | 306 |
| accepts - `2f27f23` | 544 | 21 | 0 | 523 (510 analyzer, 13 parser) |
| rejects - `2f27f23` | 328 | 15 | 1 | 312 (301 analyzer, 11 parser) |

So "every positive fixture is accepted" fails for 523 of 544 fixtures, and
"every negative fixture matches" for 313 of 328 - 835 of the 872 fixtures are
hidden behind a refusal today, which is why the sweep can report a clean pass
over 36 of them. The 36 `same` are 21 + 15: a total that reads refusals as
neutral moves when a *rule* lands (a negative stops being refused) and when an
*arm* lands (a positive stops being refused), and only the split says which -
Probe 3 below is the case where dropping one arm moved `same` by one and
`diverge` by two.

The one divergence is `test_generic_ctor_ambiguous` on the negative side, so
`diverge=1` is not a single class today: positives have none, negatives have a
wrong code (`E-CALL-114` for `E-CTOR-002`).

### How many diagnostic codes each side has

Three counts, each stated with the definition it is counted under and a
one-liner that reproduces it, because goals #131, #134 and #138 quote three
different numbers for the same corpus and a count whose definition is unstated
cannot be checked:

* **stage-0 over the corpus: 160 distinct codes.** A *distinct code* is a
  distinct token in field 3 of a `d` line, which is where a code sits in
  `d <severity> <code> <span> "<message>"`. The corpus produces 401 such lines
  (388 `error`, 8 `warning`, 5 `note`) across 328 files, which is the 328
  rejects exactly, and 160 distinct codes on them - 156 `E-` and 4 `W-`
  (`W-LET-EXHAUST`, `W-MATCH-001`, `W-MATCH-002`, `W-WITH-UNUSED`).
* **the registry: 350 codes**, 343 error and 7 warning, which is the `Total`
  row `spec/09-diagnostics.md` prints and the length of
  `pkg/diagnostics/registryEntries`; every one of the 160 is a registered code,
  checked as a set difference rather than by eye, so 190 registered codes are
  never produced by this corpus.
* **the analyzer: 16 codes**, the `ast::E...` constants `compiler/sema.kova`
  names: `E-CALL-091/092/112/114`,
  `E-TYPE-001/007/009/010/012/014/015/027/035/037/043/044`. Fifteen are
  arguments to `emit`; `E-TYPE-001` is written by the hand-rolled
  `emit_not_fit`, which is why "passes it to `emit`" is one short of the file's
  real reach and "names" is the definition that counts.

```
$ { printf 'MODE sema\n'; find tests/integration tests/acceptance -name '*.kova' -type f | sort; } \
    | semadump | awk '$1 == "d" && $3 ~ /^[EW]-/ {print $3}' | sort -u | wc -l
160
$ { printf 'MODE sema\n'; find tests/integration tests/acceptance -name '*.kova' -type f | sort; } \
    | semadump | awk '$1 == "d" {print $3}' | sort -u | wc -l
165
$ grep -c '{Code: ' pkg/diagnostics/codes.go
350
$ grep -oE 'ast::E[A-Za-z]+[0-9]{3}' compiler/sema.kova | sort -u | wc -l
16
```

The second line is the naive count, and it is 165 rather than 160: five `note`
lines carry no code, so their field 3 is the span, and the five distinct spans
add five tokens. The analyzer line needs `[0-9]{3}` in the pattern - the older
spelling `ast::E[A-Za-z0-9]+` also matches `ast::EnumDecl` and prints one more
than the file has codes (17 today and 13 at `16c68ce`, for 16 and 12 real
codes).

The `-type f` is load-bearing: `find ... -name '*.kova'` alone prints 873
paths, because `tests/integration/test_module_read_error/child.kova` is a
*directory*, and a batched driver reports "is a directory" for it while the
corpus is 872 files - the same off-by-one a total hides.

#### Why the first count is 160 and not 100

Goal #138 was written to correct "160" down to "100 distinct codes ... 98 `E-`
codes plus 2 `W-MATCH`", measured at `83f5b8b`. That measurement does not
reproduce, at `83f5b8b` or at `a791c9d`: with `cmd/semadump` built from each of
the two commits and fed the same `MODE sema` batch, both give 401 `d` lines,
328 files with at least one diagnostic and **160 distinct codes**, 156 `E-` and
4 `W-`, prefix for prefix the same. Goal #134's 160 was the number that was
right.

The 100 is a truncated prefix histogram rather than a second measurement. The
corpus has 31 `E-<area>`/`W-<area>` prefixes; #138 lists twelve, ten of whose
counts match today's exactly (31 `E-CALL`, 30 `E-TYPE`, 7 `E-ENUM`, 6 `E-NAME`,
6 `E-PARSE`, 4 `E-CTOR`, 4 `E-MATCH`, 4 `E-META`, 3 `E-CONV`, 2 `W-MATCH`),
undercounts two (`E-CONST` 2 for 7, `E-MOD` 1 for 4) and drops nineteen - 52
codes, 50 `E-` plus `W-LET` and `W-WITH`. That closes the gap instead of
leaving it open: 98 + 50 + 5 + 3 = 156 `E-` and 2 + 2 = 4 `W-`, which is the
measured total.

The other two numbers in the two goals are stale in opposite directions, so each
is stated with the commit it was taken at: the registry is 350 codes, not the
278 `#134` quotes (`grep -c '{Code: ' pkg/diagnostics/codes.go`), and the
analyzer's reach was 2 at `dc88ac0` (`E-TYPE-035`, `E-CALL-114`), 6 at
`83f5b8b` (the six `#138` quotes: `E-CALL-091/092/114`,
`E-TYPE-035/037/043`) and is 16 at `a791c9d`.

The classification `#138` asks to confirm unchanged has moved too, in the
direction the contract wants: 61 of 872 fixtures byte-identical to stage-0, 0
permitted to differ, 787 refused by the analyzer and 24 by the parser, against
the 26/17/803/24 it expected. `scripts/sema-corpus.py` splits the same run as
positives `same=39 diverge=0 refused=505` and negatives `same=22 diverge=0
refused=306` over a corpus of 544 accepted and 328 rejected fixtures. The
542/328 split `#134` measured at `97285a3` is the stable part; the corpus has
since grown by the two `fbd1f9c` fixtures and the internal split is what each
slice moves.

**What has moved since, item by item.** Diffing those 870 rows against the 872
at `16c68ce` gives 21 fixtures changing class, none of them backwards (the type
representation below moves the totals again, to 61/787):

| movement | count | fixtures |
| --- | --- | --- |
| diverge -> same | 15 | the two suffix, six string/compound, four return-type and two argv fixtures above, plus `test_debug_assert` |
| diverge -> refused by the analyzer | 6 | the six module fixtures above, which stage-0 rejects and the analyzer now refuses instead of accepting |
| still diverging | 1 | `test_generic_ctor_ambiguous`, the only name left in `pkg/harness/testdata/sema_parity_divergences.txt` |
| new fixtures | 2 | `test_rc_element_read_copy`, `test_rc_vec_pop_transfer` (added by `fbd1f9c`), both refused by the analyzer |

The arithmetic closes, which is the check the sweep itself makes: 21 + 15 = 36
agree, 22 - 15 - 6 = 1 diverges, 803 + 6 + 2 = 811 refused by the analyzer, and
the parser's 24 do not move. The rules that closed the 15 are the ones the
commits between the two measurements name - `b08640d` (literal suffixes and the
argv shapes: `E-TYPE-037/043`, `E-CALL-091/092`), `031d2dd` (the string-operand
and compound-assignment rules, `E-TYPE-007/009/010/012/044`), `99243b2` (the
generated name tables, which is why a prelude `debug_assert` stopped being an
unknown function) and `b309a50` (the import refusal and the return boundary,
`E-TYPE-001/015`). This paragraph compares the two endpoints; the per-commit
splits those messages quote are measured at their own commits, not re-derived
here.

**The premise this replaces.** The refusal-arms goal recorded "21 of the 31
fixtures the analyzer does not refuse still diverge, 18 of them silent accepts".
Measured twice, the tree does not say that: the analyzer does not refuse 43
fixtures, not 31, and 22 of them diverge, not 21. The `18` was right and the two
totals it was divided out of were not, so the divergence rate being aimed at is
22/43 (51%) rather than 21/31 (68%), and it is now 1/37 (2.7%). Both totals are
re-measured from a fresh build of both sides at the commit above rather than
read off a previous report - the frozen-binary trap `scripts/parity-corpus.py`
had to fix is the reason that rule is stated instead of assumed.

### Which constructs to write next

A count says how far the slice reaches; it does not say *where* to push. The
driver names the construct it refuses, and `scripts/sema-corpus.py` collects
those names into a histogram, so the next production to write is a measurement
rather than a guess:

```
$ scripts/sema-corpus.py            # rebuilds both sides, then measures
corpus=872 (stage-0 accepts 544, rejects 328)
classification: diverge=1, refuse-analyzer=811, refuse-parser=24, same=36
positives: same=21 diverge=0 refused=523
negatives: same=15 diverge=1 refused=312
refusal reasons (count, whether stage-0 accepts the fixture):
   110 pos  a parameter type
   101 pos  a `struct` declaration
    57 pos  a `mod` declaration
    46 neg  a type annotation
    44 neg  a `struct` declaration
    41 pos  a call through a qualified name or a type-argument list
    40 neg  a `mod` declaration
    36 pos  an `enum` declaration
    33 neg  a parameter type
    33 pos  a type annotation
    ...
```

The `a `use` declaration` row an earlier measurement of this block carried (63
accepted fixtures) is gone: resolving the standard library moved those files to
the arms behind the import, which is why `a parameter type` reads 110 here where
that earlier measurement read 102, `a `struct` declaration` reads 101 where it
read 94 and `a `mod` declaration` reads 57 where it read 52. The classification
itself did not move (`same=36`, `diverge=1`, `refuse-analyzer=811`,
`refuse-parser=24` before and after), because a newly analysed import still meets
a construct the slice refuses a line or two later - the three unknown-module
fixtures now refuse with the precise arm instead of the blanket one.

Read the `pos`/`neg` column before optimising: a class with a large `pos`
count is capability the analyzer is missing on programs stage-0 *accepts* (so
modelling it turns refusals into `same`), while a large `neg` count is a rule
the analyzer cannot check (so modelling the construct without the rule turns a
clean refusal into a silent accept, which is the one outcome this contract
forbids). The two biggest classes in that measurement were parameter types (110
accepted, 33 rejected) and `struct` declarations (101 accepted, 44 rejected),
read off the `pos`/`neg` rows of the histogram above rather than counted a
second time here, and both were gated on the same missing layer: a type
representation, so a declared type can be resolved instead of refused. That
layer is the subject of the next subsection; the histogram now starts at `a call
through a qualified name or a type-argument list` (54 accepted), because the
parameter and `struct` rows are gone.

Every refusal name in that histogram is an arm of `compiler/sema.kova`'s
catch-alls - one arm per AST variant, so a new construct gets its own line
instead of joining "this expression" - and `--list <class>` names the fixtures
behind a count.

The 1 divergence that measurement carried was measured, not permitted by degree:
`pkg/harness/testdata/sema_parity_divergences.txt` named it -
`tests/integration/test_generic_ctor_ambiguous.kova`, where the driver reported
`E-CALL-114 unknown function` instead of stage-0's `E-CTOR-002`, because variant
constructors are not functions and the generated name tables cannot describe
them. The type representation below turned it into a named refusal, and the list
is now empty. That list may only shrink, and a name on it that starts agreeing is logged
as progress to prune - which is how the twenty-one names pruned so far were
removed rather than forgotten: five by the six-diagnostic slice, and six more
(the four string-operator fixtures and the two compound-assignment ones) when
`check_binary`/`check_compound` were wired to the walkers and a `let` binding
started carrying its initialiser's type.

### The type representation, and the arms it unlocked (measured)

`compiler/sema.kova` now carries a `Ty` - the rendered type name plus the class
the rules branch on - and `resolve_type(t, generics, decls)` answers it for the
primitives, `Vec`/`HashMap`/`Set`/`Option`/`Result` with their arguments,
`&T`/`*T`, `[T; N]`/`[T]`, a tuple, a function type, a generic parameter in
scope and a declared `struct`/`enum`/alias. A type it cannot resolve is refused
by name and never approximated: `dyn`, `Self`, a module-qualified path, an
associated-type projection, a function-trait type and a type argument list on a
declared type each have their own arm.

That one layer replaced the largest blanket arms - `a parameter type` (110
accepted fixtures), a `struct` declaration (101 accepted, 44 rejected), a type
annotation (33 accepted, 46 rejected), an `enum` declaration, a `type` alias, a
`const` and a `static` - and each replacement landed with the rule that enables
it: E-TYPE-014 for a parameter, E-TYPE-015/E-TYPE-001 for the declared type of a
binding and of a return, E-CALL-112 for an argument, and the duplicate-field and
recursive-size rules for the two declaration forms.

Measured with both sides rebuilt from the tree, before and after:

| | before | after |
| --- | --- | --- |
| `same` | 36 | 61 |
| positives `same` | 21 | 39 |
| negatives `same` | 15 | 22 |
| `diverge` | 1 | 0 |
| `refuse-analyzer` | 811 | 787 |
| `refuse-parser` | 24 | 24 |

```
corpus=872 (stage-0 accepts 544, rejects 328)
classification: refuse-analyzer=787, refuse-parser=24, same=61
positives: same=39 diverge=0 refused=505
negatives: same=22 diverge=0 refused=306
```

`diverge` fell from 1 to 0 rather than rising, and that is the part that took
the work. Resolving a type lets the walkers reach constructs the old slice
refused a line earlier, and four families of rules that had been unreachable
since the first commit became reachable *and unmodelled* - twelve negative
fixtures accepted silently: named and keyword arguments, decorators, a variant
constructor, and three integer-literal range rules (plus the mixed int/float
operator rule). Each is a named refusal now - `a call with a named argument`,
`an attributed function`, `a call to a type or variant constructor`, `an
integer literal beside a narrower sibling`, `an integer literal wider than u64`,
`an assignment of an integer literal the target cannot hold`, `a binary
operator that mixes an integer and a float` - so the next slice aims at a rule
instead of at an empty answer. Two positive fixtures that used to agree now
refuse for that reason: a refusal is a smaller answer than a silent accept, and
`same` still rose 36 -> 61.

The permit-list is empty for the first time.
`tests/integration/test_generic_ctor_ambiguous.kova`, its only name, now
refuses as `a call to a type or variant constructor` instead of printing
`E-CALL-114 unknown function` where stage-0 prints `E-CTOR-002`.

### Measured: which half of the contract each arm is gating

Adding a refusal arm makes the histogram finer; removing one is what turns a
refusal into an answer. Which of the two moves the corpus is a measurement, not
a guess, and three throwaway probes settle it.

**Probe 1 - no refusal at all.** Replace `refuse`'s body with nothing (so the
walkers keep walking whatever the arm would have stopped at), rebuild, and run
the sweep:

```
scripts/sema-corpus.py --bindir <dir>
  classification: crash=6, diverge=556, refuse-parser=24, same=284
  positives: same=267 diverge=257 refused=13
  negatives: same=17  diverge=299 refused=11
```

Read both halves. **267 of the 542 fixtures stage-0 accepts need no new rule at
all** - only a walker that reaches the end of the file, because a positive
fixture's body is empty and every construct in it only has to be *bound*
correctly, not *checked*. The 257 that still diverge do so because walking an
unmodelled construct emits diagnostics stage-0 never prints (Probe 2). On the
other side, `negatives same` barely moves (15 -> 17): a negative fixture needs
its *rule*, and walking it harder cannot supply one. So the positive half of
this contract is gated by refusal arms and the negative half by rules, and a
slice that only removes arms will read as `diverge`, not as progress.

**Probe 2 - false positives while walking.** The 257 divergent positives carry
1746 analyzer lines against stage-0's zero, and all but one are
`E-CALL-114 unknown function` (912) or `E-TYPE-035 undefined name` (251), plus a
single `E-TYPE-044`. They are not noise: every one names something a construct
*introduces* and the slice does not bind - a module alias from `use` (`io` 205,
`fs` 37, `string` 14), a variant constructor (`Ok` 109, `Err` 65, `Some` 50,
`None` 30 - variants are not functions, which is also the one permitted
divergence), a capitalised type or trait in call position (`Vec` 57, `Shape` 41,
`TokenStream` 32, `Primitive` 16, `HashMap` 8), a type or const generic
parameter (`N` 9), a primitive type name used as a value (`i64` 15, `u64` 8), a
closure parameter (`g`, `op`), a field or an `impl` member (`C`), and a
lower-case module path segment (`shapes`, `common`). Each is one binding rule,
and no arm can be removed until the bindings it implies exist.

**Probe 3 - one arm, removed honestly.** Dropping only `a parameter type` (the
largest class) moves `same` 36 -> 37 but takes `diverge` 1 -> 3: two negative
fixtures that stage-0 rejects at `E-CALL-112` become silent accepts, which is
the one outcome this document forbids. It also *creates* a 51-fixture class -
`a return value whose type the slice cannot see` (35 accepted, 16 rejected) -
because a `return p` whose `p` is a parameter needs the parameter's declared
type to be a type, not `ty_unknown`. That is the whole argument for the next
layer being a type representation rather than a wider walker.

The consequence for ordering: a type representation (`Ty` plus `resolve_type`,
so a declared type is resolved instead of refused) unlocks the parameter,
`let`-annotation, `struct`, `enum`, `type`-alias, `const` and `static` arms and
is what the two biggest classes are waiting on; the binding rules Probe 2 lists
unlock the walker arms; and pattern/exhaustiveness (`E-MATCH-*`, unreachable
for want of any `match` walker) is the third capability, whose 20 diagnostics
across 20 fixtures cannot appear until the `match` statement is modelled.
Making a rule fire without its arm, or an arm pass without its rule, is what
these numbers are here to prevent.

## What parity will mean when the analyzer is complete

The contract above is the whole criterion: when every fixture is either
byte-identical or refused, the permit list is empty, and the refusal counts are
zero, `MODE sema` claims what `kova check` claims. Of the three capability gaps
that account for today's numbers, module/`use`-tree resolution landed first
(`resolve_use_decl`, commit c07337f: a `std` path whose segments name a module
the generated `sema_names::std_module_exists` table lists is resolved, and one
that does not, or that is not rooted at `std`, or that binds a name this slice
does not track, is refused rather than silently accepted). The other two - the
type rules whose codes the analyzer cannot yet emit, and
pattern/exhaustiveness - are tracked separately; this document fixes the format
they will be judged in.
