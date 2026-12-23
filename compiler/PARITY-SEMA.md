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
numbers below is to know exactly which rules it carries. Eleven of the
twenty-six codes the file names, each message copied from the stage-0 rule that
produces it rather than invented - the other fifteen, the six `match` reports
among them, are listed in the count section below:

numbers below is to know exactly which rules it carries. Twelve of the
twenty-seven codes the file names, each message copied from the stage-0 rule
that produces it rather than invented - the other fifteen, the six `match`
reports among them, are listed in the count section below:

| code | stage-0 rule it reproduces | emitted at |
| --- | --- | --- |
| `E-TYPE-035` | a name in value position that no `let`, parameter, function, builtin or `pub fn` of `std` introduces | the name |
| `E-CALL-114` | a call whose callee is a single-segment name that is no function and no builtin/std name | the callee |
| `E-TYPE-037` | `pkg/sema/checker_helpers.go`'s `intSuffix`/`suffixType`: a literal whose suffix is not an integer (or `f32`/`f64`) type | the literal |
| `E-TYPE-043` | the same file's `floatSuffix`: a float literal whose suffix is not `f32`/`f64` | the literal |
| `E-CALL-092` | `pkg/sema/checker_calls.go`: `arg_count()` takes none, `arg(i)` takes exactly one | the call |
| `E-CALL-091` | the same place: a subscript's index, or `arg(i)`'s, must be an integer | the index expression, or the call |
| `E-CALL-077` | `checkIndex` (`pkg/sema/checker_calls.go`): a receiver that is not an array, a slice or a string after one dereference per reference level - `cannot index type i32` | the index expression |
| `E-TYPE-001` | `checkIntLitFits` (`pkg/sema/checker_exprs.go`): an integer literal a declared type cannot represent - `integer literal 300 does not fit in u8` | the literal |
| `E-TYPE-015` | `checkDeclaredReturn` (same file): a value a declared return type cannot accept - `cannot return &str from a function declared to return i32` | the `return` statement, or the trailing expression |
| `E-CTOR-002` | `checkBuiltinCtor` (`pkg/sema/checker_ctors.go`): a prelude variant constructor called with no payload argument, so there is nothing to infer its generic parameters from - "cannot infer type arguments for `Ok()`: ..." | the call |
| `E-GENERIC-ARITY` | monomorphization (`pkg/sema/generics.go`): a turbofish naming a different number of arguments than the declaration has generic parameters - "generic function `id` expects 1 type argument(s), got 2" | the call |

| `E-TYPE-020` | `checkForRange` (`pkg/sema/checker_exprs.go`): a `for` range whose bounds are not both integers - "for loop range bounds must be integers, but they have types i32 and &str" | the range expression |
| `E-TYPE-004` | the same place: a `for` range whose pattern is not a single loop variable - "a for loop over a range binds a single loop variable, e.g. `for i in 0..n`" | the pattern |

One of the two boundaries is a rule now, and it was a silent accept before: a
`use` declaration used to be skipped, so a program naming a module that is not
there diffed clean against stage-0. The analyzer resolves the standard library
the way `pkg/modloader` does - the longest prefix of the path whose `/`-joined
segments name a module in the tree (`std::io` -> `io`, `std::net::tcp` ->
`net/tcp`) - against `std_module_exists` in the generated
`compiler/sema_names.kova`, which `cmd/semagen` derives from the same std files
(18 module paths today, one entry per file, so a directory that holds no
`mod.kova` is not a module and `use std::net;` does not resolve). One segment
past that module names an *item*, and the path is accepted only when the module
declares it: `std::convert::From` resolves because `std/convert.kova` says `pub
trait From`, and `std::io::Read` does not because `std::io` declares no `Read`.
That second table is generated from the same walk of the tree
(`std_module_has_item`, 165 module/item pairs across those 18 modules), and it
exists because stopping at the module prefix was this rule's last silent accept.
`pkg/harness/sema_use_tree_test.go` pins that rule, and
`tests/integration/test_module_import_unknown_item.kova` pins it against stage-0's
own `E-USE-UNRESOLVED`.

What stays a refusal is every import the standard library alone cannot settle: a
path not rooted at `std` (a sibling module, `crate`, `self`, `super`, `nova` need
the project loader), a bare `use

What stays a refusal is every import this slice cannot settle: a
path rooted at neither `std` nor `nova` (`crate`, `self`, `super` and a
relative sibling module need the project loader's ancestor walk), a glob (a
name this slice does not track), a bare `use
std;`, a `std` path with no module behind it, an
item the module does not declare (a `pub use` re-export included: it is not in
the table, so it stays a refusal), and a `std` path with two or more segments
below its module. The missing-module case is deliberately a refusal and *not*
`E-MOD-NOTFOUND`: stage-0's
message embeds the searched-path list `cmd/kova` derives from the executable's own
directory, so the analyzer cannot reproduce it byte for byte, and a hand-written
approximation would be a divergence dressed as a rule.

A group and an alias are not refusals. A use tree is expanded the way
`pkg/sema/use_tree.go` expands it: a group member inherits the prefix of the
group it is written in (`use std::{io, string};` checks `std::io` and
`std::string`, so it resolves exactly like the equivalent list of plain
declarations), a nested group inherits the concatenation, and a `self` member
names the module the prefix reached. An alias resolves its path and binds the
name after `as`. The bound names are kept in item order and seed the scope of
every body walked after the declaration, so a path qualified by an import
resolves (`use std::io as i;` makes `i::println(..)` readable). The member of
such a path is checked against the std and builtin surface, not against the
module's own item list - the generated tables carry no per-module item list - so
a member those surfaces do not name refuses rather than being accepted.

A `nova`-rooted path is resolved against the program's own module tree, the one
the loader walks: `nova::` is the root file's directory, and each segment has to
be a `mod` declaration of the file before it (a file that merely sits beside
another is not its submodule). The item is looked up in the parsed module, and
a `pub use` re-export is followed to the original declaration; a chain that
revisits a link refuses as a cycle. Two shapes are measured boundaries rather
than rules. A `pub use` of a private item: stage-0 reports `E-USE-VIS` with
`` `plus` is private, so importing it into module `facade` is not allowed ``
(and `module `<nova root>`` when the import is written in the root), a message
that needs the module display names, so the analyzer refuses by name instead of
guessing it. A re-exported *module*: stage-0's `followReexport` looks it up as an
item and reports `E-USE-UNRESOLVED`, so the analyzer refuses it too.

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
TestSemaParityWholeCorpus -v`), over all 872 fixtures, on top of `8041734` with
the tuple-literal rule of "The tuple literal" below:

```
whole-corpus MODE sema: 71 of 872 fixtures byte-identical to stage-0,
0 permitted to differ, 778 refused by the analyzer, 23 refused by the parser,
2m20.588s; every listed name still diverges
```

The same sweep at `8041734` without the tuple rule prints the same four counts
(`71 / 0 / 778 / 23`): the rule removes a refusal arm without turning any file
into an accepted one, and "The tuple literal" below records why.

Earlier measurements of this block quote `62 / 0 / 786 / 24` (`06f587e`) and
`61 / 0 / 787 / 24` (`a791c9d`). The constructor rule of "The prelude
constructors" is the first one since `a791c9d` to replace a *refusal* with an
answer, and it does it on the negative side: one fixture
(`test_generic_ctor_ambiguous`) stops being refused by the analyzer and starts
agreeing, which is the `787 -> 786` and the `61 -> 62` in the two blocks. The
`62 -> 71` since then is other cards landing on `main`; the parser's refusal
count moved from 24 to 23 for the same reason.

The `use`-tree landing (a group and an alias resolved, see "The group and alias
half of a `use` tree") moves the sweep again: the branch alone measured
`61 -> 63`, and on the tree merged with main's module tree, module-qualified
types and enum payloads it prints `73 / 0 / 776 / 23`. The branch's two were
`tests/integration/use_tree_std/main.kova` (the grouped `std` import) and
`tests/integration/test_module_imports_duplicate.kova` (a qualified path
through an import), with no new divergence.
Later landings move those counts again, and the current one is quoted where it
was measured rather than carried forward: at the method-call landing below the
same sweep prints `70 / 0 / 778 / 24` (`3m21.794s` on a shared machine), and
`scripts/sema-corpus.py` on the tree it landed on reads `same=70,
refuse-analyzer=778, refuse-parser=24`, with the pre-landing run on the same
tree at `same=64, refuse-analyzer=784`. The 62 here and the 64 there are the
same kind of number at two trees, not a contradiction: the doc's blocks are
measurements, and other arms landed between them.

The container-constructor landing ("The container constructor, and the `const`
it lets report") is measured on `96be078`: `same=125` -> `same=128`,
`refuse-analyzer` 730 -> 727, `refuse-parser` stays 17, `diverge` stays 0. The
three that became byte-identical are `test_const_vec_not_constant.kova` (whose
`E-CONST-007` line is now reproduced) and the two
`test_const_private_short_name_other_module` fixtures.

The index subscript is the next landing, measured at `8041734` with
`scripts/sema-corpus.py` before and after:

```
same=71 diverge=0 refuse-analyzer=778 refuse-parser=23
same=73 diverge=0 refuse-analyzer=776 refuse-parser=23
```

`checkIndex` is modelled for the part this slice can decide: the index operand
must be an integer (`E-CALL-091`), and the receiver - after one dereference per
reference level - must be an array, a slice or a string (`E-CALL-077`). The `an
index expression` arm held 12 fixtures; it now holds one, whose new reason is
`an index expression whose operand types the slice cannot see`. The two that
became byte-identical are `test_string_index_negative.kova` and
`test_string_index_literal_out_of_range.kova`; the one left refuses because its
index is `byte_len(s)`, a builtin call whose return type this slice does not
model. Nine of the twelve now refuse behind another arm (a byte-string literal,
a slice expression, a field access, a return value the slice cannot see, ...),
and none diverges. The whole-corpus test prints:

```
whole-corpus MODE sema: 73 of 872 fixtures byte-identical to stage-0,
0 permitted to differ, 776 refused by the analyzer, 23 refused by the parser,
2m15.805s; every listed name still diverges
```

The cast landing ("Casts: the `as` matrix") moves it once more:
`73 / 0 / 776 / 23` -> `75 / 0 / 774 / 23`. Two fixtures become byte-identical
(`test_char_cast_bad_source`, `test_char_cast_float_truncates`) and no new
divergence appears.

The `loop` landing ("A `loop` statement: the body is walked") prints
`74 / 0 / 781 / 17` both before and after: the `a `loop`` arm (15 fixtures, all
accepted by stage-0) is gone, but every one of those fixtures then meets a
`a method call` or a `a `match` statement` arm, so no file becomes fully
accepted. The counts are unchanged because the arm moved, not because it was
answered - the histogram now names the next slice.

The `const` landing ("A `const` of an allocating type") moves it once more:
`74 / 0 / 781 / 17` -> `78 / 0 / 777 / 17`. Two fixtures of the arm now agree
(`test_const_string_not_constant`, `test_const_string_alias_not_constant`), the
container one stays refused by name, and two more
(`test_const_private_short_name_other_module/{m,main}.kova`) agree because a
`const` now binds its name for the items below it.

The module-path call landing ("A call through a module path") is measured on
`96be078`: `same=125` -> `same=128`, `refuse-analyzer` 730 -> 727,
`refuse-parser` stays 17, `diverge` stays 0. The `a call through a qualified
name or a type-argument list` arm goes from 76 (60 pos, 16 neg) to 54 (40 pos,
14 neg); the three fixtures that became byte-identical are
`tests/integration/nova_basic/main.kova`, `nova_nested/main.kova` and
`user_nested_mod/main.kova`.

The prelude-constructor landing ("A prelude constructor with an explicit
type-argument list") is measured on `96be078`: the call arm goes 76 -> 61 while
`same` stays 125, `refuse-analyzer` 730, `refuse-parser` 17 and `diverge` 0. The
reason `same` does not move is measured in that section: every fixture that left
the arm meets another named refusal.

The builtin-result landing ("A builtin call's result type") is measured on
`96be078`: `same` 125 -> 129, `refuse-analyzer` 730 -> 726, `refuse-parser`
stays 17, `diverge` stays 0. The `a return value whose type the slice cannot
see` arm goes from 53 (41 pos, 12 neg) to 42 (33 pos, 9 neg). Five fixtures
become byte-identical and one (`test_gc_stress.kova`) moves from `same` to
refused, because a mixed-signedness assignment is now refused instead of
silently accepted -- the section records why.

The turbofish call is the next landing, measured at `96be078` with

The `Self` struct literal is the next landing, measured at `96be078` with

The range `for` loop is the next landing, measured at `96be078` with
`scripts/sema-corpus.py` before and after:

```
same=125 diverge=0 refuse-analyzer=730 refuse-parser=17
same=128 diverge=0 refuse-analyzer=727 refuse-parser=17
```

A generic function is now analysed with its type parameters in scope (`T`
resolves to a type name it carries), and a call written `f[T](x)` on one this
file declares checks the explicit type-argument count against the declaration
(`E-GENERIC-ARITY`, stage-0's own message) and then compares the arguments
against the substituted parameters. A comptime/const parameter, a bound or a
default still refuses at the declaration, and a call that would need type
*inference* (`identity(42)`) refuses rather than compare an argument with an
unsubstituted name. Three fixtures became byte-identical
(`test_turbofish.kova`, `test_generic_arity_too_few.kova`,
`test_generic_arity_too_many.kova`); the `a generic function` arm went from 9
fixtures to 0, and the `a call through a qualified name or a type-argument list`
arm from 76 to 28 (the rest now refuse with a more specific reason, such as `a
call through a qualified name with a type-argument list` or `a type-argument
list on a name that is not a function`), with no new divergence. The
whole-corpus test prints:

```
whole-corpus MODE sema: 128 of 872 fixtures byte-identical to stage-0,
0 permitted to differ, 727 refused by the analyzer, 17 refused by the parser,
3m51.39s; every listed name still diverges
```

same=125 diverge=0 refuse-analyzer=730 refuse-parser=17
```

The totals do not move, and that is a measured result rather than a missing
measurement. `Self` now resolves to the impl's target type, both in type
position and as the path of a struct literal, so the `a `Self` struct literal`
arm is empty - but each of its three fixtures refuses on the next construct.
`test_self_literal_outside_impl.kova` now says `a `Self` struct literal outside
an `impl``, and the two positive fixtures (`test_self_struct_literal.kova`,
`test_zero_sized_return.kova`) stop at `a return value whose type the slice
cannot see`: a method's `-> Self` return is a declared type this slice cannot
express on its return boundary, and the struct literal it returns has no type
here either. No fixture became byte-identical and none diverged, which is why
the classification line is the same on both sides.

The `Self` *return* boundary is the next landing: a declared `-> Self` inside an
impl now carries the owner type, so the returned value is compared with it (a
`Self { .. }` literal and a `let t: Self` binding both have that type), and
`Self` outside an impl refuses by name. Measured at `96be078` with
`scripts/sema-corpus.py` before and after:

```
same=125 diverge=0 refuse-analyzer=730 refuse-parser=17
same=125 diverge=0 refuse-analyzer=730 refuse-parser=17
```

The totals do not move again, and the reason is the same kind of measurement:
the three fixtures that used to stop at a `Self` literal now stop at the next
construct - a generic `impl` block (`test_self_struct_literal.kova`), a call
through a qualified name, `Self::make()` (`test_self_assoc_path.kova`), and a
declared struct return type this slice cannot resolve
(`test_zero_sized_return.kova`) - so no fixture became byte-identical and none
diverged. The whole-corpus test prints:

```
whole-corpus MODE sema: 125 of 872 fixtures byte-identical to stage-0,
0 permitted to differ, 730 refused by the analyzer, 17 refused by the parser,
3m54.318s; every listed name still diverges

same=126 diverge=0 refuse-analyzer=729 refuse-parser=17
```

`for i in 0..n` is modelled for the part this slice can decide
(`checkForRange`): both bounds are walked and must have the same integer type,
which is the loop variable's type inside the body's scope; non-integer bounds are
stage-0's `E-TYPE-020` naming both types, a pattern that is not one name is
`E-TYPE-004`, and a step, a non-range iterable or two different integer widths
refuse by name. The `a `for` loop` arm held 10 fixtures; it is empty now.
`test_for_range_bad_bound.kova` is the one fixture that became byte-identical -
it is the `E-TYPE-020` diagnostic, with the same code, span and text - while the
others refuse on a construct this slice does not model (`continue` in the loop
body, a range step, an iterable that is not a range, an array literal), and none
diverged. The whole-corpus test prints:

```
whole-corpus MODE sema: 126 of 872 fixtures byte-identical to stage-0,
0 permitted to differ, 729 refused by the analyzer, 17 refused by the parser,
3m46.908s; every listed name still diverges
```

(The corpus was 870 files for every measurement before `fbd1f9c`; the two
fixtures that commit added, `test_rc_element_read_copy.kova` and
`test_rc_vec_pop_transfer.kova`, are the difference, and both are refused by the
analyzer.)

The project-module `use` landing (a `nova`-rooted path resolved against the
module tree, with `pub use` re-exports followed) is measured the same way, with
`scripts/sema-corpus.py` on both sides of the change and the same stage-0
driver, the only difference being `kfront`:

```
                    same  diverge  refuse-analyzer  refuse-parser
before               125        0              730             17
after                125        0              730             17
```

The totals do not move because no fixture is finished by the rule, but the arm
it removes does: `a `use` path that is not rooted at `std`` held 11 fixtures
and holds 7. Two of them now stop at `a struct literal whose type is not a
struct this file declared` and two at `a `use` path whose item is not found`.
`same` cannot increase while the next rule is missing, which is the recorded
reason it does not.

So the analyzer covers name resolution, the literal and builtin shape rules, the
string-operand operator rules (`E-TYPE-007/009/010/012`), the compound
assignment rule (`E-TYPE-044`), the constructor's ambiguity rule (`E-CTOR-002`),
the index subscript's operand rules (`E-CALL-077`, `E-CALL-091`), the turbofish
call rule (`E-GENERIC-ARITY`) and the declared-return-type boundary
(`E-TYPE-001`, `E-TYPE-015`) - nineteen of the twenty-six codes catalogued in
the count section below, the other seven arriving with the `match` rules under
"Measured: `match` arms, guards and patterns" - for the slice those 128
non-refused fixtures use, and refuses the rest rather than printing an empty
`@DIAG` body it did not earn: 727 files hit a construct
`compiler/sema.kova` does not model, and 17 are outside the Kova *parser*
(`compiler/PARITY.md`) and never reach semantic analysis at all. Both refusals are exit 2 with no block on

the index subscript's operand rules (`E-CALL-077`, `E-CALL-091`), the range
`for` loop's bounds and pattern rules (`E-TYPE-020`, `E-TYPE-004`)
and the declared-return-type boundary
(`E-TYPE-001`, `E-TYPE-015`) - twenty of the twenty-seven codes catalogued in
the count section below, the other seven arriving with the `match` rules under
"Measured: `match` arms, guards and patterns" - for the slice those 126
non-refused fixtures use, and refuses the
rest rather than printing an empty `@DIAG` body it did not earn: 729 files hit a
construct `compiler/sema.kova`
does not model, and 17 are outside the Kova *parser* (`compiler/PARITY.md`) and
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

### The baseline these numbers are measured against (`97285a3`, `031d2dd`,
`b309a50`)

The counts above are today's. Going back to the commits the first measurements
were taken at is worth doing once, because it is what separates the two things a
classification mixes: the *slice* and the rule that happened to land that week.
At the first two commits below the totals are identical and every number inside
them moved, which is what a baseline paragraph loses when it quotes only one
half of its own sentence; the third is the landing that moved the totals
themselves, and it is the one three goals were written against.

`97285a3` is the commit the whole-corpus sweep was first run against (`dc88ac0`
added `pkg/harness/sema_parity_test.go` and changed no analyzer code, so the two
trees are the same slice), and `031d2dd` is the commit that wired the
string-operand and compound-assignment rules into the walkers. Both reproduce
from their own tree with the same three commands:

```
$ git worktree add --detach /root/gotmp/base <commit>   # 870 corpus files at both
$ cp scripts/sema-corpus.py /root/gotmp/base/scripts/   # the script landed in 83f5b8b
$ cd /root/gotmp/base && scripts/sema-corpus.py --bindir /root/gotmp/bin
```

```
                                  97285a3                   031d2dd                   b309a50
corpus                            870 (accepts 542,         870 (accepts 542,         870 (accepts 542,
                                  rejects 328)              rejects 328)              rejects 328)
classification                    diverge=22, same=21,      diverge=11, same=32,      diverge=1, same=36,
                                  refuse-analyzer=803,      refuse-analyzer=803,      refuse-analyzer=809,
                                  refuse-parser=24          refuse-parser=24          refuse-parser=24
positives                         same=20 diverge=1         same=21 diverge=0         same=21 diverge=0
                                  refused=521               refused=521               refused=521
negatives                         same=1 diverge=21         same=11 diverge=11        same=15 diverge=1
                                  refused=306               refused=306               refused=312
```

The third column is the commit that refused the import and added the return
boundary (`b309a50`, "sema: refuse an import, and check the return boundary the
slice can decide"); the goal that asked for this table calls it `e66b0ed`, a
SHA that does not resolve in this repository (`git cat-file -t e66b0ed` fails),
and `b309a50` is the commit whose diff produces the numbers it quotes - the same
36 / 1 / 809 / 24, the same `21 / 0 / 521` and `15 / 1 / 312`, and the same
13-code reach (`grep -oE 'ast::E[A-Za-z]+[0-9]{3}' compiler/sema.kova | sort -u
| wc -l` -> 13 there, against 17 today).

The totals are the same at the first two commits - 43 fixtures the analyzer does
not refuse (21 + 22 at `97285a3`, 32 + 11 at `031d2dd`) and 827 it refuses (803
by the analyzer, 24 by the parser, with no crash on either side) - so "43
non-refused, of which 21 agree" describes a rule that has since moved, not the
slice. The third column is where the totals themselves move, and they move in
the direction the contract wants while reading as the opposite: 37 non-refused
(36 + 1) and 833 refused (809 + 24), because six of the ten remaining silent
accepts became clean refusals rather than answers. A count that treats
"refused" as neutral scores that landing backwards; the class table below reads
it as the removal of six wrong answers, which is what it is.

Diffing the two `--json` row sets per file says it precisely: eleven
fixtures change class, all eleven `diverge` -> `same`, and no fixture moves in
any other direction on either half. They are the eleven a rule can close, and
the commit that closed each was measured by probing the candidates one at a time
(`kfront` against `cmd/semadump` on that fixture alone, at `b08640d`, `83f5b8b`,
`ac8b4e4` and `031d2dd`):

| commit | fixtures that stop diverging there | rule |
| --- | --- | --- |
| `b08640d` | `test_int_suffix_unknown`, `test_float_literal_suffix_f128` | the literal suffixes (`E-TYPE-037`, `E-TYPE-043`) |
| `b08640d` | `test_argv_arity`, `test_argv_index_type` | the argv builtin shapes (`E-CALL-092`, `E-CALL-091`) |
| `b08640d` | `test_debug_assert` | `debug_assert` added to the name table, which removes a diagnostic stage-0 never prints |
| `031d2dd` | `test_string_minus`, `test_string_plus_bool`, `test_string_plus_nonstring`, `test_mixed_width_arith_str` | the string-operand rules (`E-TYPE-007/009/010/012`) |
| `031d2dd` | `compound_assign_float_bitwise`, `compound_assign_str_ref` | the compound-assignment rule (`E-TYPE-044`) |

`83f5b8b` and `ac8b4e4` move none of the eleven, so that split is two rule
landings rather than a drift. What is left at `031d2dd` is worth naming by class
rather than as "11", because a class is what the next slice can aim at:

| class | `97285a3` | `031d2dd` | at `031d2dd` |
| --- | --- | --- | --- |
| silent accept: an empty `@DIAG` body on a program stage-0 rejects | 18 | 10 | the six module fixtures and the four declared-return-type fixtures |
| false positive: a diagnostic stage-0 does not print | 1 | 0 | - |
| wrong code or span | 3 | 1 | `test_generic_ctor_ambiguous`: `E-CALL-114` for `E-CTOR-002` |

The eighteen silent accepts at `97285a3` are the two literal-suffix fixtures
(`test_int_suffix_unknown`, `test_float_literal_suffix_f128`), the six
string-operand and compound-assignment fixtures (`test_string_minus`,
`test_string_plus_bool`, `test_string_plus_nonstring`,
`test_mixed_width_arith_str`, `compound_assign_float_bitwise`,
`compound_assign_str_ref`), the four declared-return-type fixtures
(`test_return_type_mismatch`, `test_return_literal_out_of_range`,
`test_trailing_return_mismatch`, `test_trailing_literal_out_of_range`) and the
six module fixtures (`test_module_import_unknown_std`, `test_module_imports_neg`,
`test_nested_std_unknown_module`, `test_walk_std_unknown/x`, `use_tree/facade`,
`program5_use_tree/facade`); the ten left at `031d2dd` are the last two groups,
the ones no operator rule touches. The false positive is `test_debug_assert` -
twice `E-CALL-114 unknown function debug_assert`, because a prelude builtin was
not in the name table - and it is the only divergence on the *positive* side,
which is why `positives` reads `diverge=1` at `97285a3` and `diverge=0` at
`031d2dd`. The wrong-code class is `test_argv_arity` and `test_argv_index_type`,
reporting `E-CALL-114` where stage-0 reports `E-CALL-092` and `E-CALL-091`, plus
`test_generic_ctor_ambiguous`, reporting `E-CALL-114` for `E-CTOR-002`.

**The `b309a50` landing, which is where three of those four classes end.** Two
rules landed in one commit and between them they empty the column the
`031d2dd` paragraph above is about: every `use` declaration refuses (the
analyzer no longer skips an import), and the declared-return-type boundary is
checked (`E-TYPE-001` for a literal the declared type cannot hold, `E-TYPE-015`
for a value it cannot accept). The ten silent accepts at `031d2dd` become four
fixtures that now agree byte for byte
(`test_return_type_mismatch`, `test_return_literal_out_of_range`,
`test_trailing_return_mismatch`, `test_trailing_literal_out_of_range`) and six
that now refuse cleanly (`test_module_import_unknown_std`, `test_module_imports_neg`,
`test_nested_std_unknown_module`, `test_walk_std_unknown/x`, `use_tree/facade`,
`program5_use_tree/facade`). So the class table collapses: silent accepts
10 -> 0, false positives 0 -> 0, wrong code 1 -> 1, and the one remaining
divergence in the whole corpus is `test_generic_ctor_ambiguous` reporting
`E-CALL-114` where stage-0 reports `E-CTOR-002`. The permit list says the same
thing without a comment:

```
$ git show 031d2dd:pkg/harness/testdata/sema_parity_divergences.txt | grep -vc '^#'
11
$ git show b309a50:pkg/harness/testdata/sema_parity_divergences.txt | grep -vc '^#'
1
```

That is also the commit whose refusal histogram carries the `a `use`
declaration` row - 63 fixtures stage-0 accepts - because refusing every import
is what puts those files there. It is the pre-landing shape of the block below,
and it is worth keeping as a number rather than as history: 102 accepted
`a parameter type`, 94 accepted `a `struct` declaration`, 63 accepted `a `use`
declaration`, 52 accepted `a `mod` declaration`. Resolving the tree instead of
refusing it (`c07337f`) removes the `use` row and moves its files to the arms
behind the import, which is why the same four rows read 110 / 101 / - / 57
today.

The shape of the goal this replaces is the part worth restating, because it is
the one readers keep quoting. What `b309a50` left for a later slice was *not*
another refusal: an import that names a real `std` module had to be **resolved**
- accepted, so `use std::io;` stops being a refusal and the body behind it
becomes the next slice's problem - against a table generated the way
`cmd/semagen` generates the name tables, and refused only where the loader
cannot confirm it. That landed as `c07337f` and is described under "The
diagnostics the analyzer can emit" above, including the half that deliberately
stays a refusal: `E-MOD-NOTFOUND`'s message embeds the searched-path list
`cmd/kova` derives from the executable's own directory, so an analyzer that
cannot see that list cannot print it byte for byte.

The positive/negative split of the same runs is the part a total hides:
stage-0 accepts 542 fixtures and the analyzer agreed with 20 of them (1
diverged, 521 refused), then 21 (0 diverged, 521 refused), then 21 again (0
diverged, 521 refused), while stage-0 rejects 328 and the analyzer agreed with
exactly 1 (`test_bare_block_scope`; 21 diverged, 306 refused), then 11 (11
diverged, 306 refused), then 15 (1 diverged, 312 refused). The six extra
negative refusals in the third column are the module fixtures, and the four
return-type fixtures are four of its fifteen `same`. Refusing is not a neutral
outcome - it covers 521 of the 542 acceptances at all three commits and 306 of
the 328 rejections at the first two - which is why the column this contract is
judged on is `same` and not `refused`.

The totals move for two different reasons, and mixing them up is how a landing
gets scored backwards. A refusal that becomes an *answer* moves `same` without
touching the refusal counts - at `a791c9d` the same script prints `same=61,
diverge=0, refuse-analyzer=787, refuse-parser=24`, and with the constructor rule
on top of `06f587e` it prints `same=62, diverge=0, refuse-analyzer=786,
refuse-parser=24`. A wrong *answer* that becomes a refusal moves both: that is
the third column above, `803 + 6 -> 809` refused because six silent accepts
stopped being accepts. So `43` and `827` are the stable part across the two
baseline commits and the internal split is what a later slice moves first,
which is the reading the movement table further down assumes; the third column
is the case those two commits do not show, where the honest answer is a
refusal.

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
| accepts (`@DIAG` empty) - `97285a3` | 542 | 20 | 1 | 521 (508 analyzer, 13 parser) |
| rejects (a diagnostic) - `97285a3` | 328 | 1 | 21 | 306 (295 analyzer, 11 parser) |
| accepts - `031d2dd` | 542 | 21 | 0 | 521 (508 analyzer, 13 parser) |
| rejects - `031d2dd` | 328 | 11 | 11 | 306 (295 analyzer, 11 parser) |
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

Three counts, each stated with the definition it is counted under and the
commands that reproduce it, because goals #131, #134 and #138 quote three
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
* **the analyzer: 26 codes**, the `ast::E...`/`ast::W...` constants

* **the analyzer: 27 codes**, the `ast::E...`/`ast::W...` constants
  `compiler/sema.kova` names: `E-CALL-077/091/092/112/114`,
  `E-CTOR-002`, `E-GENERIC-ARITY`,
  `E-MATCH-001/002/003/004`,
  `E-TYPE-001/007/009/010/012/014/015/027/035/037/043/044`,
  `W-LET-EXHAUST`, `W-MATCH-001`, `W-MATCH-002`. Twenty-two are arguments to

  `E-TYPE-001/004/007/009/010/012/014/015/020/027/035/037/043/044`,
  `W-LET-EXHAUST`, `W-MATCH-001`, `W-MATCH-002`. Twenty-three are arguments to
  `emit` and three to `emit_warn` (`W-LET-EXHAUST` is the third: a dead arm is
  dead code, and rejecting the program would break a defensive trailing `_`, so
  the severity word is what tells the two apart). The last one, `E-TYPE-001`, is
  written by the hand-rolled `emit_not_fit` through `dumpio::put`, which is why
  "passes it to `emit`" is one short of the file's real reach and "names" is the
  definition that counts; a pattern that stops at `E` is three short as well,
  because it misses the warnings.

```
$ { printf 'MODE sema\n'; find tests/integration tests/acceptance -name '*.kova' -type f | sort; } \
    | semadump | awk '$1 == "d" && $3 ~ /^[EW]-/ {print $3}' | sort -u | wc -l
160
$ { printf 'MODE sema\n'; find tests/integration tests/acceptance -name '*.kova' -type f | sort; } \
    | semadump | awk '$1 == "d" {print $3}' | sort -u | wc -l
165
$ grep -c '{Code: ' pkg/diagnostics/codes.go
350
$ grep -oE 'emit\(ast::[A-Za-z0-9]+' compiler/sema.kova | grep -oE 'ast::[A-Za-z0-9]+' | sort -u | wc -l
20
$ grep -oE 'emit_warn\(ast::[A-Za-z0-9]+' compiler/sema.kova | grep -oE 'ast::[A-Za-z0-9]+' | sort -u | wc -l
3
$ grep -c 'dumpio::put(ast::' compiler/sema.kova
1
```

The second line is the naive count, and it is 165 rather than 160: five `note`
lines carry no code, so their field 3 is the *span*, and the five distinct spans
(`7:28-7:29@217-218`, `12:5-13:5@352-372`, `22:1-28:1@672-783`,
`23:6-23:10@833-837`, `24:1-28:1@800-869`) add five tokens - 160 + 5 = 165, not
160 + 1.

The analyzer is 20 + 3 + 1 = 24, and the naive spelling of that count is two
over: `grep -oE 'ast::[EW][A-Za-z0-9]+' compiler/sema.kova | sort -u | wc -l`
prints 26, because the pattern also matches `ast::EnumDecl` and `ast::Expr`, two
names that are not codes. The set difference names exactly those two:

```
$ comm -13 <( { grep -oE 'emit\(ast::[A-Za-z0-9]+' compiler/sema.kova | grep -oE 'ast::[A-Za-z0-9]+'
    grep -oE 'emit_warn\(ast::[A-Za-z0-9]+' compiler/sema.kova | grep -oE 'ast::[A-Za-z0-9]+'
    grep -oE 'dumpio::put\(ast::[A-Za-z0-9]+' compiler/sema.kova | grep -oE 'ast::[A-Za-z0-9]+'; } | sort -u ) \
  <(grep -oE 'ast::[EW][A-Za-z0-9]+' compiler/sema.kova | sort -u)
ast::EnumDecl
ast::Expr
```

so 26 - 2 = 24. The two spurious names are also why this count has to be measured
at each commit instead of derived from the one before it: with the `E`-only
spelling the section started from, `grep -oE 'ast::E[A-Za-z0-9]+' compiler/sema.kova
| sort -u | wc -l` prints 18 at `06f587e`, where the file named 16 codes - the
same two names, 18 - 2 = 16 - and 14 at `16c68ce`, where it named 13, because
`ast::EnumDecl` does not appear in that revision and `ast::Expr` is the only
spurious match there. Two commits, two offsets (+2 and +1), one for each way the
overcount can come out: the commit message of `06f587e` says "17 for 16" and "13
for 12", which is the same measurement with `ast::EnumDecl` alone counted as
spurious and that single overcount then subtracted from both ends - one short at
both ends, and the reason every figure in this section is re-measured rather than
carried forward.

The five string and compound-assignment codes are the case that went the other
way. At `ac8b4e4` the file named 11 codes while six rules were reachable:
`check_binary` and `check_compound` built every message of
`E-TYPE-007/009/010/012/044` (`:444` and `:527` there) and no function called
either one. `031d2dd` wired both to the walkers (`:840` and `:1145`), which is
what moved the four string-operator and the two compound-assignment fixtures to
`same`, and one call site per rule is what every one of the 24 above has today.

The `-type f` is load-bearing: `find ... -name '*.kova'` alone prints one path
more than the corpus holds, because
`tests/integration/test_module_read_error/child.kova` is a *directory* - 875
paths against 874 files on the tree this paragraph was measured on, whose corpus
carries two fixtures the 872-file measurements above predate:
`tests/integration/test_unwrap_or_transfer.kova`, which stage-0 accepts and which
therefore moves none of the three counts, and
`tests/integration/test_module_import_unknown_item.kova`, which stage-0 rejects
with `E-USE-UNRESOLVED` and which therefore moves all three. Measured both ways
with one batched `cmd/semadump` run each: over the 872 files the fence above was
taken on, 401 `d` lines, 160 distinct codes and a naive 165; over the 874 the
tree now holds, 402, 161 and 166, with the extra line the `use` path's
`E-USE-UNRESOLVED` on the new fixture. Both triples are stated because both are
true of a tree, and a reader re-running the fence on today's corpus would
otherwise see three numbers one higher than the block.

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
analyzer's reach is a progression rather than a number - 2 at `dc88ac0`
(`E-TYPE-035`, `E-CALL-114`), 6 at `83f5b8b` (the six `#138` quotes:
`E-CALL-091/092/114`, `E-TYPE-035/037/043`), 11 at `031d2dd` (the five
string-operand and compound-assignment codes), **13 at `b309a50`** - the
return boundary's `E-TYPE-001` and `E-TYPE-015`, which is the "thirteen codes"
a later goal quotes -, 16 at `a791c9d` (the type representation's `E-TYPE-014`,
`E-CALL-112`, `E-TYPE-027`), 17 with the constructor rule and 24 with the `match`
rules (`E-MATCH-001/002/003/004`, `W-MATCH-001`, `W-MATCH-002`,
`W-LET-EXHAUST`). `git show <commit>:compiler/sema.kova | grep -oE
'emit(_warn)?\(ast::[A-Za-z0-9]+' | grep -oE 'ast::[A-Za-z0-9]+' | sort -u | wc -l`,
plus the one `dumpio::put` site `b309a50` adds, reproduces every one of them,
which is the reason the figure is written as a
series: each goal quoted the reach of its own week and read it as the file's.

The classification `#138` asks to confirm unchanged has moved too, in the
direction the contract wants: 62 of 872 fixtures byte-identical to stage-0, 0
permitted to differ, 786 refused by the analyzer and 24 by the parser, against
the 26/17/803/24 it expected. `scripts/sema-corpus.py` splits the same run as
positives `same=39 diverge=0 refused=505` and negatives `same=23 diverge=0
refused=305` over a corpus of 544 accepted and 328 rejected fixtures. The
542/328 split `#134` measured at `97285a3` is the stable part; the corpus has
since grown by the two `fbd1f9c` fixtures and the internal split is what each
slice moves.

**What has moved since, item by item.** Diffing those 870 rows against the 872
at `16c68ce` gives 21 fixtures changing class, none of them backwards (the type
representation below moves the totals again, to 61/787, and the constructor rule
after that to 62/786):

| movement | count | fixtures |
| --- | --- | --- |
| diverge -> same | 15 | the two suffix, six string/compound, four return-type and two argv fixtures above, plus `test_debug_assert` |
| diverge -> refused by the analyzer | 6 | the six module fixtures above, which stage-0 rejects and the analyzer now refuses instead of accepting |
| still diverging | 1 | `test_generic_ctor_ambiguous`, the only name left in `pkg/harness/testdata/sema_parity_divergences.txt` |
| new fixtures | 2 | `test_rc_element_read_copy`, `test_rc_vec_pop_transfer` (added by `fbd1f9c`), both refused by the analyzer |

The arithmetic closes, which is the check the sweep itself makes: 21 + 15 = 36
agree, 22 - 15 - 6 = 1 diverges, 803 + 6 + 2 = 811 refused by the analyzer, and
the parser's 24 do not move. The rules that closed the 15 are the ones the
commits between the two measurements name - `b08640d` (literal suffixes, the argv
shapes and the builtin name table that a prelude `debug_assert` was missing:
`E-TYPE-037/043`, `E-CALL-091/092`), `031d2dd` (the string-operand and
compound-assignment rules, `E-TYPE-007/009/010/012/044`) and `b309a50` (the
import refusal and the return boundary, `E-TYPE-001/015`: probing the four
return-type fixtures and the six module fixtures at that commit finds four
`same` and six refusals, where `031d2dd` had ten silent accepts). `99243b2` is
deliberately not in that list: it generated `compiler/sema_names.kova`, and its
own message records the classification unchanged either side of it
(`same=32, diverge=11`). `test_debug_assert` already agrees at `b08640d` -
measured by probing it at `b08640d`, `83f5b8b`, `ac8b4e4` and `031d2dd`, the
first of which is the commit whose diff adds `if same(n, "debug_assert")` to the
hand-written table - so the name that closed it was written by hand there and
the generator preserved it afterwards. This paragraph compares the two
endpoints; the per-commit splits those messages quote are measured at their own
commits, not re-derived here.

**The premise this replaces.** The refusal-arms goal recorded "21 of the 31
fixtures the analyzer does not refuse still diverge, 18 of them silent accepts".
Measured twice, the tree does not say that: the analyzer does not refuse 43
fixtures, not 31, and at `97285a3` 22 of them diverge, not 21. The `18` was
right and the two totals it was divided out of were not, so the divergence rate
being aimed at is 22/43 (51%) rather than 21/31 (68%), and by `2f27f23` it is
1/37 (2.7%) - both readings of the same 43 that the section above shows splitting
21/22 at `97285a3` and 32/11 at `031d2dd`. Both totals are re-measured from a
fresh build of both sides at the commit named rather than read off a previous
report - the frozen-binary trap `scripts/parity-corpus.py` had to fix is the
reason that rule is stated instead of assumed.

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
accepted fixtures) is gone, and it is worth naming whose histogram that was,
because the four rows the pre-landing report quotes are not wrong - they are
`b309a50`'s. Built from that commit's own worktree
(`git worktree add --detach <tmp> b309a50 && cd <tmp> && scripts/sema-corpus.py
--bindir <bin> --json <file>`), the same block reads 102 accepted
`a parameter type`, 94 accepted `a `struct` declaration`, 63 accepted `a `use`
declaration`, 52 accepted `a `mod` declaration` over the same corpus and the
same 36 / 1 / 809 / 24 classification, and that is the shape refusing every
import leaves: those 63 files stop at the declaration instead of a line later.
Resolving the standard library (`c07337f`) moves them to the arms behind the
import, which is why `a parameter type` reads 110 here where that commit read
102, `a `struct` declaration` reads 101 where it read 94, `a `mod`
declaration` reads 57 where it read 52, and there is no `use` row at all. So
the histogram is a measurement of the tree it was taken on, not a running
total, and a report that quotes it without the commit behind it is off by
whichever landing came last. The classification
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
binding and of a return, E-CALL-112 for an argument, and E-TYPE-027, the
recursive-size rule, for a `struct` declaration.

The recursive-size rule is the only declaration-form rule this slice carries, and
an earlier revision of this paragraph claimed a duplicate-field rule beside it.
Stage-0 has no duplicate-field rule at declaration level at all - a struct that
declares one field name twice is accepted, and so is the analyzer, so that pair
is `same` rather than a matched rule:

```
$ printf 'MODE sema\n.../dupdecl.kova\n' | semadump   # struct S { a: i32, a: i32 }
@@FILE .../dupdecl.kova
@DIAG
@@END
```

The duplicate-field rule stage-0 does carry is on a *construction literal*, and
the slice now models the literal for a struct this file declares (see the
struct-literal section at the end), so that program is checked rather than
refused:

```
$ printf 'MODE sema\n.../duplit.kova\n' | semadump    # let s = S { a: 1, a: 2 };
d error E-ARCH-FIELD 3:23-3:24@54-55 "field `a` is given more than once in this `S` construction: a literal sets each field exactly once"
```

A duplicate variant - `enum E { A, A }`, which stage-0 also accepts - is refused
the same way, with ``an `enum` with two variants of one name``. Neither refusal is
a silent accept: until the literal and the duplicate-variant declaration are
modelled, refusing is the answer that cannot diff clean, and the recursive-size
rule stays the one declaration rule measured byte-identical against stage-0.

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

### The tuple literal (measured)

`walk_expr` has one arm per AST variant, and `ast::Expr::TupleLit` was refused
(`a tuple literal`). It is now walked element by element, and `ty_of_expr`
answers its type as the tuple of its element types (`tuple_ty`), which carries
both the arity and the spelling stage-0 prints -- `(i32, i64)`. An element whose
type the slice cannot see makes the whole type unknown, and a one-element
literal (`(x,)`) is refused by name, because the one-element tuple *type* is
already refused by `resolve_type`.

Measured with both sides rebuilt from the tree, over the 872 fixtures:

| | before | after |
| --- | --- | --- |
| the `a tuple literal` refusal arm | 15 (8 pos, 7 neg) | 0 |
| `same` | 71 | 71 |
| `diverge` | 0 | 0 |
| `refuse-analyzer` | 778 | 778 |
| `refuse-parser` | 23 | 23 |

`same` does not move, and that is a measurement rather than a regression: each
of the 15 fixtures meets another named refusal after its first tuple literal, so
none of them becomes fully accepted. The arm each one lands in next:

| fixture | next refusal |
| --- | --- |
| `test_match_or_divergent_bindings`, `test_match_or_patterns` | a `match` expression |
| `test_tuple_pattern_arity`, `test_tuple_pattern_rest` | a `match` statement |
| `test_tuple_nested_field`, `test_unit_in_aggregate`, `test_unpack_swap`, `test_unpack_tuple` | a declared return type the slice cannot resolve |
| `test_unpack_arity`, `test_unpack_dup`, `test_unpack_wildcard` | this pattern |
| `test_int_literal_tuple_element_range`, `test_tuple_element_type_mismatch`, `test_tuple_literal_annotated` | an assignment this slice has not measured |
| `test_tuple_nested_field_range` | a tuple-field access |

So the next fixture that can move `same` is behind one of those arms -- the
tuple-field access, tuple patterns, the tuple return type or the annotated tuple
assignment -- not behind another tuple-literal rule. This landing removes the
arm; the refusal histogram now points at the real next slice.

### Casts: the `as` matrix (measured)

`walk_expr` refused `ast::Expr::CastExpr` outright (`a cast`). It now walks the
operand, resolves the target type through `resolve_type`, reads the operand's
type, and applies `cast_verdict`, the port of `pkg/sema/checker_cast.go`'s
`castIsDefined`: number to number (every integer width, `char`, f16/f32/f64),
address to address, address to integer and integer to address. `char` is a
number here, not an address, so `p as char` is rejected exactly as stage-0
rejects it. A rejected pair is reported as `E-TYPE-045` with stage-0's message,
built from the same pieces (`cast_set` is `castAcceptedSet`, `cast_kind` is
`castKindPhrase`); a pair whose message the slice could not spell byte for byte
is refused by name (`a cast between types this slice has not measured`).

`ty_of_expr` now gives `x as T` the target type when `T` is a primitive type (or
`()`), so a cast is a value of a known type for the rules downstream. Any other
target keeps no type there, and a rule that needs one refuses by name.

### A `loop` statement: the body is walked

`walk_stmt` refused `ast::Stmt::LoopStmt` outright (`a `loop``). It now walks the
body block in a nested scope, exactly as it walks any block: the bindings a
`loop` body introduces do not leak past it, and every rule inside the body
applies unchanged. An empty body slot is left alone rather than guessed at.

Measured with both sides rebuilt from the tree:

| | before | after |
| --- | --- | --- |
| the `a cast` refusal arm | 8 (7 pos, 1 neg) | 0 |
| `same` | 73 | 75 |
| `diverge` | 0 | 0 |
| `refuse-analyzer` | 776 | 774 |
| `refuse-parser` | 23 | 23 |

Two fixtures become byte-identical: `test_char_cast_bad_source` (both
`E-TYPE-045` lines, spans included) and `test_char_cast_float_truncates` (every
numeric pair, no diagnostics). The other six move to named arms:
`a cast whose source type the slice cannot see` (3), `an integer literal wider
than i64` (1) and `an index expression` (2).

| the `a `loop`` refusal arm | 15 (15 pos, 0 neg) | 0 |
| `same` | 74 | 74 |
| `diverge` | 0 | 0 |
| `refuse-analyzer` | 781 | 781 |
| `refuse-parser` | 17 | 17 |

`same` does not move, and the reason is measured rather than assumed: every one
of the 15 fixtures is a read-line loop whose body calls a method
(`r.is_err()`, `opt.is_none()`, `r.unwrap()`) or runs a `match` statement, so
each moves to `a method call` (13) or `a `match` statement` (2). Those are
separate arms with their own rules; the `loop` itself no longer gates them.

### A `const` of an allocating type (measured)

`check_const` refused every declared type `scalar_static_ty` did not recognise
(`a `const` whose declared type allocates`). The rule it was standing in for is
stage-0's `reportConstNotConstant` (`pkg/sema/checker_const.go`): when the
declared type owns heap storage, the initializer is already as constant as it
can be, so the diagnostic explains the *type* instead of asking for a literal:

```
d error E-CONST-007 13:23-13:26@652-655 "constant A of type `String` cannot be a compile-time constant: an owned `String` is allocated at run time, so it is not a value the compiler can know before the program starts; declare it `&str`, a borrowed view of compile-time bytes, or build the `String` at run time"
```

The slice decides the case it can: an owned `String` declared type with a
literal initializer is reported exactly, including the alias spelling
`` `S` (which denotes `String`) `` (`const_type_label` mirrors
`constDeclaredTypeLabel`, and `const_alloc_kind` mirrors `staticTypeAllowed` for
the types this slice resolves). A `Vec`/`Set`/`HashMap` is refused by name --
its initializer would have to be lowered before stage-0's message is the one
above -- and so is a type whose fields the slice cannot walk (`struct`, `enum`,
`Option`, a tuple, an array). A `const` also binds its name for the items below
it, which is what makes the two private-name fixtures agree.

| | before | after |
| --- | --- | --- |
| the `a `const` whose declared type allocates` arm | 3 (0 pos, 3 neg) | 0 |
| `a `const` of a container type that owns heap storage` | 0 | 1 |
| `same` | 74 | 78 |
| `diverge` | 0 | 0 |
| `refuse-analyzer` | 781 | 777 |
| `refuse-parser` | 17 | 17 |

### The container constructor, and the `const` it lets report (measured)

A prelude container's constructor -- `Vec::new[i32]()`, and the same shape for
`Set` and `HashMap` -- was refused as `a call through a qualified name or a
type-argument list`, because the turbofish made `qualified_member` decline the
path. `container_new_shape` now recognises it (a two-segment path
`C::new`, the container's own number of type arguments -- one for `Vec`/`Set`,
two for `HashMap` -- and no value arguments), `walk_call` walks its (empty)
argument list, and `call_ty` answers its result type as the resolved container
spelling (`Vec<i32>`).

That is what lets the `const` rule report rather than refuse: for
`const V: Vec<i32> = Vec::new[i32]()` the declared type owns heap storage and
the initializer is a call the slice has now decided, so `check_const` prints
stage-0's own line:

```
d error E-CONST-007 8:38-10:1@489-493 "constant V of type `Vec<i32>` cannot be a compile-time constant: the type owns heap storage that is allocated at run time; build it at run time instead"
```

Any other initializer of a heap-owning container is refused by name
(`a `const` of a container whose initialiser this slice cannot decide`), and a
`const` now binds its name for the items below it, so the fixture's `V.len()`
resolves through the method-call rule.

Measured with both sides rebuilt from the tree, over the 872 fixtures:

| | before | after |
| --- | --- | --- |

### A call through a module path (measured)

`walk_call` refused every callee that was not a single-segment path once the
std/builtin `qualified_member` check declined it, so `m::f(x)` for a module of
the crate was `a call through a qualified name or a type-argument list`.
`module_of_path` -- the loader's own rule, already used to resolve a
qualified type -- finds the module's file beside the current one, and
`walk_module_call` looks the member up in that module's declarations, resolves
its parameter types in the module's own scope, checks the arity and compares
each argument with its parameter. It refuses by name when the member does not
exist, is private, is generic, has a `self` parameter, or when an argument's
type cannot be compared: each of those is a stage-0 diagnostic this slice does
not spell exactly. A call into an inline module (items in the AST, no file on
disk) refuses as `a call into a module with no file of its own`.

| | before | after |
| --- | --- | --- |
| the call arm | 76 (60 pos, 16 neg) | 54 (40 pos, 14 neg) |
| `same` | 125 | 128 |
| `diverge` | 0 | 0 |
| `refuse-analyzer` | 730 | 727 |
| `refuse-parser` | 17 | 17 |
| `a `const` whose declared type allocates` arm | 3 | 2 |


The arm still holds the prelude constructors with an explicit type-argument
list (`Ok[i32, String](42)`, `Some[i32](7)`), type-qualified calls (`T::f(x)`),
generic `f[T](x)` and inline-module members -- each a separate rule, and the
next slice is whichever of them the histogram names.

### A prelude constructor with an explicit type-argument list (measured)

`walk_call` refused `Ok[i32, String](42)`, `Some[i32](7)`, `None[i32]` and
`Err[i32, String]("bad")` as `a call through a qualified name or a
type-argument list`, because the turbofish made the callee not a single-segment
path. It now recognises a prelude constructor with an explicit list: each type
argument is resolved with `resolve_type`, the count is checked against the
constructor's own (two for `Ok`/`Err`, one for `Some`/`None`), and the payload
goes through the existing `ctor_call` checks. The parser records the type
arguments in `turbofish_args` as well, so that list is accepted when every entry
is a type. A wrong count refuses (`a constructor with the wrong number of type
arguments`) -- stage-0's E-CTOR-003 message and span are not spelled yet -- and
so do a payload-type mismatch (E-CTOR-005) and an unknown type argument
(E-TYPE-039).

| | before | after |
| --- | --- | --- |
| the call arm | 76 (60 pos, 16 neg) | 61 (53 pos, 8 neg) |
| `same` | 125 | 125 |
| `diverge` | 0 | 0 |
| `refuse-analyzer` | 730 | 730 |
| `refuse-parser` | 17 | 17 |

`same` does not increase, and the reason is measured: all 15 fixtures that left
the arm meet another named refusal -- a return value whose type the slice cannot
see (6), a constructor arity it refuses (4), an annotated binding whose
initialiser type it cannot see (2), a type name it cannot resolve (2), and a
qualified name (1). Each of those is a separate rule; the prelude constructor is
no longer what gates them.

### A builtin call's result type (measured)

`cmd/semagen` wrote the name tables but no types, so `let xs = str_split(s,
',')` or `return arg(i)` bound an unknown and every later rule refused with `a
return value whose type the slice cannot see`. The generator now also writes
the result of a call when the answer is static in the source it already reads:

* `std_result`: each std `pub fn`'s declared return type, rendered by
  `renderType` (primitives, `Vec<T>`-style arguments, `&T`/`*T`, tuples).
* `builtin_result`: the `Ty:` field of each builtin dispatch arm, when every
  return in the arm agrees and it is a static `c.prog.Types.X` or
  `c.prog.Types.makeX(...)` (`I32`, `String`, `makeVec(c.prog.Types.Unit)`).

An arm whose answer depends on its arguments (`recv.Type().Elem`, `spec.RetType`)
is absent: that is the genuinely generic case, and `Vec::get` keeps refusing by
name. `call_ty` returns the rendered type through `ty_of_rendered`, which is
the same classification `resolve_type` makes from the AST.

Two more rules were needed to keep the corpus at zero divergences once those
types were known: a plain assignment to a typed binding is checked with
`assign_verdict` (emitting `E-TYPE-014`), and a mixed-width integer pair in a
binary expression promotes to the wider type. A pair of *different
signedness* refuses instead of being reported, because stage-0 decides it
through expected-type checking, which this slice does not model.

| | before | after |
| --- | --- | --- |
| the `a return value whose type the slice cannot see` arm | 53 (41 pos, 12 neg) | 42 (33 pos, 9 neg) |
| `same` | 125 | 129 |
| `diverge` | 0 | 0 |
| `refuse-analyzer` | 730 | 726 |
| `refuse-parser` | 17 | 17 |

### An annotated `let` whose initialiser is a known call (measured)

`let x: T = v` resolves T and applies stage-0's assignment rule to v
(`check_let_type`), and the rule that was missing was v's type: a call bound an
unknown unless its callee was a function declared in the same file, so the arm
`an annotated binding whose initialiser type the slice cannot see` held every
annotated binding initialised by a std function, a builtin or a constructor.
With the generated result tables above, `call_ty` answers the first two, and the
annotation is checked for them exactly as for a declared function:
`let x: i32 = len("abc")` now reports stage-0's `E-TYPE-014 cannot assign usize
to i32` at the whole binding instead of refusing. An initialiser whose type is
still unknown - a constructor call, whose result needs inference - keeps the
named refusal, so the arm stays honest rather than shrinking to a guess.

Measured with `scripts/sema-corpus.py`, both sides rebuilt, on top of the
builtin-result landing:

```
before   corpus=872 (stage-0 accepts 544, rejects 328)
         classification: refuse-analyzer=730, refuse-parser=17, same=125
         positives: same=80 diverge=0 refused=464
         negatives: same=45 diverge=0 refused=283
         arm `an annotated binding whose initialiser type the slice cannot see`: 16 (4 pos, 12 neg)
after    corpus=872 (stage-0 accepts 544, rejects 328)
         classification: refuse-analyzer=726, refuse-parser=17, same=129
         positives: same=82 diverge=0 refused=462
         negatives: same=47 diverge=0 refused=281
         arm `an annotated binding whose initialiser type the slice cannot see`: 13 (2 pos, 11 neg)
```

The two `test_annotated_int_expr_literal_operand_mismatch` fixtures are the two
that become byte-identical: `let v: u8 = 1 + y` with a real `i64` sibling now
reports the same `E-TYPE-014` stage-0 does, in both operand orders. Three more
leave the arm for a different refusal (`test_assign_through_deref`,
`test_compound_assign_deref` at `an assignment to a place other than a name`;
`test_int_lit_narrow_sibling_order` at `a folded constant whose declared type it
does not fit`), and two enter it (`test_annotated_int_expr_literal_operand`, at
its annotated array literal, and `test_indirect_call_arg_mismatch`, at a closure
initialiser) because the rule in front of them now resolves.

The thirteen left are behind constructs other cards own rather than this arm:
ten are `match`/`if let` rules (`E-MATCH-*`, `W-MATCH-001`, `W-LET-EXHAUST`,
`E-TYPE-035` after an `if let`), one is the `f16` float-literal suffix, one an
annotated array literal, and one a closure initialiser.

`pkg/harness/sema_annotated_let_test.go` pins the outcomes: a declared
call that agrees, the declared-call mismatch, the builtin-call mismatch
(`len` -> usize against an `i32` annotation), `Some(v)`'s payload type (accepted
at `Option<i32>`, reported as `cannot assign Option<i32> to i32` at a scalar
annotation), the `Option<i64>` case that needs stage-0's expected-type
inference (refused), and the `Ok` constructor refusal held to exit 2 naming this
document with no block printed.

### The annotated-binding arm, fixture by fixture (measured)

The arm `an annotated binding whose initialiser type the slice cannot see`
still held 13 fixtures after the call-result landing (2 accepted by stage-0, 11
rejected). Each one stops for a reason that was recorded nowhere, so this table
names them, grouped by the initialiser's shape:

| shape | count | fixtures | why the type is unknown |
| --- | --- | --- | --- |
| prelude constructor call | 10 | `program3_missing_option`, `program3_unreachable_arm`, `test_exhaustive_missing_option`, `test_exhaustive_option_result`, `test_exhaustive_unreachable_after_wildcard`, `test_if_let_binding_scope`, `test_if_let_else_unreachable`, `test_if_let_guard_not_bool` (`Some`); `program3_missing_result`, `test_exhaustive_missing_result` (`Ok`) | `call_ty` had no result for `Some`/`Ok`/`Err`/`None`: `Some(v)` is `Option<T>`, while `Ok`/`Err`/`None` leave one parameter to stage-0's expected-type inference |
| closure literal | 1 | `test_indirect_call_arg_mismatch` | `ty_of_expr` has no `ClosureExpr` arm: a closure's type is built only for an unannotated `let` (`bind_closure`) |
| array literal | 1 | `test_annotated_int_expr_literal_operand` | `ty_of_expr` has no `ArrayLit` arm |
| float literal with an unknown suffix | 1 | `test_float_literal_suffix_f16` | `f16` is not a known float suffix, so the literal is untyped (stage-0 types it `f64` and reports `E-TYPE-043` at it) |

The largest group is the constructor call, and `Some(v)` is the half whose
result the payload alone determines: `call_ty` now takes `Decls` and answers it
as `Option<T>` when the payload's type is known. `Ok`, `Err` and `None` stay
unknown on purpose - their missing parameter comes from the annotation, and
guessing it would be the expected-type inference this slice refuses everywhere
else - so the two `Ok` fixtures stay in the arm.

Measured with `scripts/sema-corpus.py`, both sides rebuilt:

```
before   classification: refuse-analyzer=726, refuse-parser=17, same=129
         arm `an annotated binding whose initialiser type the slice cannot see`: 13 (2 pos, 11 neg)
after    classification: refuse-analyzer=726, refuse-parser=17, same=129
         arm `an annotated binding whose initialiser type the slice cannot see`: 5 (1 pos, 4 neg)
```

`diverge` stays 0 and `same` does not move, and the reason is recorded per
group rather than rounded up:

* **constructor** (implemented): the eight `Some` fixtures stop at the next
  construct, not at this arm - five at `a match on an `Option` or `Result`
  subject` and three at `a `match` statement` - both refusals this slice already
  owns, so none becomes byte-identical. The arm is what shrank: 13 -> 5.
* **closure**: one fixture, and it is the only group where `same` could rise by
  one (the file's remaining diagnostic is an `E-CALL-112` the slice already
  models), but it is the smallest group and is not implemented here.
* **array literal**: `same` cannot rise until an array literal has a type, and
  the fixture also carries discarded `E-TYPE-014`s from the annotated binary
  expressions before it.
* **float literal with an unknown suffix**: `same` cannot rise until the `f16`
  annotation is a type the comparison can resolve; the literal's own
  `E-TYPE-043` is modelled, but the `let` refuses before the block is printed.

### The prelude constructors: one rule modelled, the rest refused

That refusal was the honest answer for a rule the slice did not have, not a
solution to it: stage-0 checks `Ok`, `Err`, `Some` and `None` in their own path
(`pkg/sema/checker_ctors.go`'s `checkBuiltinCtor`, before ordinary call
resolution), so a constructor can never be reported as an unknown function. One
rule of that path is now modelled in `walk_call`, copied from the rule that
prints it:

| shape | stage-0 | analyzer |
| --- | --- | --- |
| `Ok()` / `Some()`, no payload argument and no turbofish | `E-CTOR-002` at the call | `E-CTOR-002`, same code, span and text |
| `Ok(1, 2)`, a payload arity mismatch | `E-CTOR-001` | refused: `a call to a type or variant constructor` |
| `Some(1)`, a payload to infer from | nothing | refused, the same arm |
| `None()`, which takes no payload by design | nothing | refused, the same arm |
| `Ok[i32, String](42)`, an explicit type-argument list | nothing | refused: `a call through a qualified name or a type-argument list` |
| `Ok()` beside a declared type (`let a: i32 = Ok()`) | `E-CTOR-002` | refused: `an annotated binding whose initialiser type the slice cannot see` |

The modelled rule is the only one whose message the slice can produce byte for
byte, and the guard is the last four rows of the table: a constructor shape
needs E-CTOR-001/003/004/005 to be answered, so those refuse rather than fall
through to `E-CALL-114`. That is the invariant worth keeping -
`E-CALL-114 unknown function Ok` is a diagnostic stage-0 cannot print for a name
it resolves as a constructor, so the wrong code was worse than no answer.

The rule is deliberately in `walk_call` rather than in the generated builtin
table `compiler/sema_names.kova`: `is_builtin` and `is_std` answer "does this
name exist", and the constructor rule is about a *call's shape*, so teaching the
table the constructor names would have made `Ok` resolve as an ordinary call
instead of checking it. Measured before and after, with both sides rebuilt:

```
before   classification: refuse-analyzer=787, refuse-parser=24, same=61
         positives: same=39 diverge=0 refused=505
         negatives: same=22 diverge=0 refused=306
after    classification: refuse-analyzer=786, refuse-parser=24, same=62
         positives: same=39 diverge=0 refused=505
         negatives: same=23 diverge=0 refused=305
```

One negative fixture moves and nothing else does: positives stay
`39 / 0 / 505`, and no fixture that was compared becomes refused. The fixture's
`MODE sema` block is now stage-0's byte for byte -

```
d error E-CTOR-002 5:15-6:1@255-258 "cannot infer type arguments for `Ok()`: the constructor has no payload argument to infer from; write the turbofish form `Ok[T, E](value)`"
```

- including the span, which starts at the call's `(` rather than at the callee
name the old `E-CALL-114` used. The sweep prints `62 of 872 ... 786 refused by
the analyzer, 24 refused by the parser` in `44.507s` (`ok ... 50.493s`), which is
the same run the block above quotes.

### The method-call landing: the String/&str method set (measured)

`checkMethodCall` (`pkg/sema/checker_calls.go`) resolves a method against the receiver's type: a declared type's impl methods, then the builtin sets of String/&str, Option, Result, Vec, HashMap and Set, then the type-independent `to_string`/`len`/`push`/`pop`/`insert`/`remove`, and finally E-CALL-116. The slice refused every method call, which was a 12-fixture arm (all 12 accepted by stage-0).

What it resolves now is the one method set it can answer exactly: the String/&str switch, transcribed case for case (26 methods, with their result types so a chain like `text.as_bytes().len_bytes()` or an annotated `let n: usize = parts.len()` keeps a type), plus the two fallbacks whose result is the same for every receiver (`to_string` is `String`, `len` is `usize`). Everything else refuses by name: `a method call on a receiver type the slice cannot see` when the receiver is `ty_unknown`, `a method call this slice does not model` when the type is known but the method is not in the table, and `a method call with a named argument` / `a method call with a type-argument list` for the two shapes whose rules are elsewhere. Guessing a result type instead would let a later rule print a diagnostic stage-0 never prints, which is the outcome this contract forbids.

Of the 12: six become `same`, four stay refused under the two new arms, and two now refuse a line later at another named construct (an interpolated f-string, a `for` loop) because the method in front of it resolves. Measured with `scripts/sema-corpus.py`, both sides rebuilt from the tree:

| | before | after |
| --- | --- | --- |
| `same` | 64 | 70 |
| positives `same` | 42 | 48 |
| negatives `same` | 22 | 22 |
| `diverge` | 0 | 0 |
| `refuse-analyzer` | 784 | 778 |
| `refuse-parser` | 24 | 24 |

```
before  classification: refuse-analyzer=784, refuse-parser=24, same=64
        positives: same=42 diverge=0 refused=502
        negatives: same=22 diverge=0 refused=306
after   classification: refuse-analyzer=778, refuse-parser=24, same=70
        positives: same=48 diverge=0 refused=496
        negatives: same=22 diverge=0 refused=306
```

The six are `test_rc_call_arg_temp`, `test_rc_expr_temp`, `test_runtime_str_order_in_kova`, `test_std_bytes`, `test_std_string_edge` and `test_std_string_methods`. The two still in an arm are `test_hashmap_string_insert_param` and `test_set_string_insert_param` (container methods, beside the `HashMap::new()` associated call they also use), and `test_argv_builtins` / `test_std_app` are the unknown-receiver pair: the first calls a method on `arg(...)` whose builtin result type the slice does not carry, the second on `str_split(...)`'s. Neither is a method-resolution question, so neither is guessed at here.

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

### The scope-list defect goal #127 filed: true at `d5ca9d3`, fixed at `97285a3`

That goal was concrete enough to settle by measurement: a scope holding three or
more bindings loses names, so `let v1 = 1; let v2 = 2; let v3 = 3; println(v1)`
reports `E-TYPE-035: undefined name v1`, five bindings lose `v1`, `v2` and `v4`,
and the loss is either in `bind`'s element-by-element copy
(`out.push(names.get(i))`) or in `Vec::push`'s growth. The symptom is real, but
it existed for exactly one commit - the one where the analyzer first became
reachable, `d5ca9d3` - and the layer the goal blames is not the layer at fault.

One `kfront` per commit, built from that commit, is enough to see it:

```
git worktree add /root/gotmp/pre <commit>
cd /root/gotmp/pre && go build -o kova ./cmd/kova \
  && KOVA_STD=$PWD/std ./kova build compiler/main.kova -o kfront
printf 'MODE sema\n<fixture>\n' | ./kfront     # reference: cmd/semadump, same protocol
```

| program (every bound name is read) | `d5ca9d3` | `97285a3` and every commit to `06f587e` |
| --- | --- | --- |
| three bindings, only `v1` read | `E-TYPE-035 5:13-5:15@72-74 "undefined name v1"` | empty `@DIAG` |
| three bindings | `"undefined name v1"` | empty `@DIAG` |
| five bindings | `v1`, `v2`, `v4` | empty `@DIAG` |
| eight bindings | `v1`, `v2`, `v4`, `v5`, `v6`, `v7` | empty `@DIAG` |

`cmd/semadump` prints an empty body for all four, and the driver's stderr is
empty with exit 0 on both sides of the fix: nothing is refusing here, so the
analyzer answers wrongly without saying so. The five-binding row is the filed
`v1`, `v2`, `v4` pattern verbatim, which is what identifies `d5ca9d3` as the
tree the goal was measured on.

The copy loop and `Vec::push` both work, at `d5ca9d3` as at `HEAD`: what was
missing is one instruction in the *store*. `@kova_sema_bind` in the IR the
driver was compiled from has one `@kova_vec_get` and two `@kova_retain` calls at
`d5ca9d3`, and the `vec_get` result reaches `@kova_vec_push` with no retain in
between; at `97285a3` the same function has three, the extra one immediately
after the `vec_get`. So the element read handed back a descriptor the scope
still owned, the copy stored it without retaining, the scope's own release freed
the string the copy named, and the name stayed *in* the list with its bytes
gone. `97285a3`'s message names the cause (`isFreshHandleRef` listed the source
spellings `get`/`pop`/`first`/... while the HIR carries `vec_get`/`vec_pop`/...,
so no element read was classified as a copy) and
`tests/integration/test_vec_string_copy_retain.kova` pins the behaviour.

The correction that matters is where the fix lands: `97285a3` repaired every
element read in the language, not the scope list. A probe run at `83f5b8b` -
the last commit before `Scope` grew its type list, and the tree whose `bind` the
goal quotes verbatim - already prints the empty body, so re-running the probe
there or at `HEAD` closes the premise as "not reproducible", which is half
right: the symptom is gone, it was not invented, and the scope needs a
regression test rather than another fix.

That the empty body means "names found" and not "statements skipped" is
measured twice. At `83f5b8b`, five bindings plus one genuinely undefined name
report exactly one diagnostic, byte-identical to `cmd/semadump`:
`d error E-TYPE-035 9:13-9:20@138-145 "undefined name missing"`. And a `bind`
that drops one copied element (skip index 1 of the copy loop) reproduces the
filed symptom - three bindings report `undefined name v2`, five report `v2`,
`v3`, `v4` - so a test over these programs fails on the filed symptom and passes
on the tree. `pkg/harness/sema_scope_test.go` is that test.

One cross-reference belongs here because no other file carries it: the scope list
and the type lattice are built by a single call. `bind_pattern` (:2364 at
`06f587e` and at `97a071e`, the statement walker's only caller of `bind` at
:1070 - the other caller is the `fn` parameter loop at :2755) supplies both the
copied name list and its type, and the type it is handed is `ty_of_expr`'s
(:1163), so the correction goal #140 describes - passing `ty_of_expr(init,
names)` into the binding instead of `ty_unknown` - is an edit to the same
`bind_pattern` -> `bind` call the scope list is built by. A change to `bind`'s
copy loop, to its parameters, or to the order it fills `names`/`tname`/`tcls`
therefore moves the lattice along with the list, and
`TestSemaScopeKeepsEveryBinding` and `TestSemaScopeReportsOnlyTheMissingName`
are the only assertion either layer has: whichever edit lands first must re-run
both. They landed apart here - the feed is `031d2dd`, five commits after
`97285a3`, and it changed `bind_pattern`'s argument rather than `bind`'s loop -
so that sequencing was luck rather than a rule, and the next commit that does
touch the loop has to carry the lattice change with it.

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

### What the sweep itself asserts

"The harness will run both sides over `tests/integration` and
`tests/acceptance`" is no longer a promise: `dc88ac0` added
`pkg/harness/sema_parity_test.go` and its permit list, both tracked, and the
sweep is the measurement every count in this document comes from. Four
properties make those counts a measurement instead of a claim, and each is
asserted in the file rather than described in this one:

1. **Both sides are built from the tree the test is run in.**
   `sema_parity_test.go:111` calls `frontendDriver`
   (`pkg/harness/frontend_parity_test.go:82-102`), which runs `go build` on
   `cmd/kova` and then `./kova build compiler/main.kova -o <tmp>/kfront`; the
   reference body comes from `pkg/semadump.Block` in the same process (`:151`),
   the library `cmd/semadump` wraps. The log is the receipt: the run quoted
   above printed `go build -o .../001/kova -ldflags -X
   main.buildRootDir=<tree> ./cmd/kova` and then `.../001/kova build
   <tree>/compiler/main.kova -o .../002/kfront`, both `err=<nil>`, so a sweep
   cannot score the analyzer against a driver binary left over from an earlier
   commit.
2. **The corpus is the two directories the contract names, in `MODE sema`.**
   `parityCorpus` walks `tests/integration` and `tests/acceptance`
   (`frontend_parity_test.go:42`), and `runSemaDriver` (`:163-172`) feeds one
   path per process on stdin (`MODE sema\n<abs path>`, `:167`), which is why a
   refusal is attributed to its own file instead of to a stream that went wrong
   earlier. 872 fixtures, accounted for as `61 + 0 + 787 + 24` at `97a071e` - the
   commit the floor below is measured at - as `62 + 0 + 786 + 24` once the
   constructor rule of "The prelude constructors" is in the tree, and as
   `79 + 0 + 769 + 24` with the `match` rules of "Measured: `match` arms, guards
   and patterns"; the corpus is 872 in all three.
3. **A divergence fails unless it is measured, and a measured name cannot
   silently become a refusal.** `:205-210` fails on the first differing `@DIAG`
   line, quoting the stage-0 line, the analyzer line and both body lengths
   (`failSemaDivergence`, `:330`); `:227-229` fails a permitted name that a
   refusal now replaces, because a refusal where a comparison used to exist is a
   regression rather than residue.
4. **A refusal must stay tellable apart from a crash and from a silent accept.**
   `:213-216` fails an exit-2 refusal that still printed a block, and
   `:221-226` fails an exit-2 refusal whose stderr names neither
   `compiler/PARITY-SEMA.md` (a construct the analyzer does not model) nor
   `compiler/PARITY.md` (grammar outside the Kova parser). The property is
   "names one of the two contract documents", not "names PARITY-SEMA.md": both
   refusals are honest, and the two counts are what keep them apart - which is
   why the parser's half now has a ceiling. `semaParityMaxParserRefused = 24`
   (`:87-107`, asserted at `:290-293`) holds that count monotone: grammar lands,
   so a parser refusal may only shrink, and the sweep fails naming the inflated
   number when it does not. The disjunction alone could not catch the case that
   matters - an *analyzer* refusal site edited to name `compiler/PARITY.md`
   passes the "names one of the two documents" test, prints no block, leaves
   `compared` untouched and touches no permit-list name, so it would simply
   reclassify one fixture from the analyzer count to the parser count with a log
   line as the only trace. Both directions are measured: the sweep is green at
   the measured count (`24 refused by the parser` below), and with one `refuse`
   site in `compiler/sema.kova` made to name `compiler/PARITY.md` for a
   singleton refusal reason (`an integer literal wider than u64`, one fixture)
   the same sweep FAILS with `25 of 874 fixtures were refused by the Kova parser
   (exit 2 naming compiler/PARITY.md) against a ceiling of 24 ... which moves the
   fixture out of the analyzer count without changing the 79 compared`, i.e. the
   compared count did not move and only the ceiling noticed.

The non-vacuity guard is the fifth property, and it is the one that had gone
stale: `semaParityMinCompared` stood at `32` while 61 fixtures were agreeing, so
29 fixtures could have dropped out of the comparison without the sweep saying
anything, in a constant whose comment claimed four fixtures of headroom. It now
trails the measured count by four again (`57` against `61` at `97a071e`, `:80`;
the constructor and `match` landings described below move it to `58` against
`62` and `75` against `79` when their code lands), because the
floor is the only guard against the one direction the rest of the file cannot
see: a fixture that was compared and is now *refused* is not in the permit list,
so nothing else notices the sweep getting smaller. The accounting check
(`:252-255`, every fixture in exactly one of the four outcomes), the
empty-comparison check (`:256-258`), the corpus-size check (`:113-115`) and the
wall-clock ceiling (`:89`, `:285-288`) are unchanged. The sweep is green at the
new floor: `go test ./pkg/harness -run TestSemaParityWholeCorpus -count=1 -v`
-> `whole-corpus MODE sema: 61 of 872 fixtures byte-identical to stage-0, 0
permitted to differ, 787 refused by the analyzer, 24 refused by the parser,
46.649s; every listed name still diverges`, `ok
github.com/kova/kova-compiler/pkg/harness 51.681s`. Setting it to `62` instead -
the count the constructor landing below reaches - is what makes the floor
load-bearing rather than decorative: the same sweep then FAILS with `only 61 of
872 fixtures matched stage-0 byte for byte (0 permitted divergences, 787
analyzer refusals, 24 parser refusals); 61 agreeing files is not parity over
this slice`.

### Measured: `match` arms, guards and patterns

`match` was the largest single construct the analyzer refused, and the refusal was
honest but coarse: one `refuse` at the `match` meant no arm, guard, pattern or
scrutinee in the corpus was ever compared, including the rules that had nothing
to do with exhaustiveness. The slice now models the form - it walks the
scrutinee once, walks each arm's guard and body in that arm's own pattern scope,
and extends `bind_pattern` past `IdentPattern` to the wildcard, literal, tuple,
enum, struct, or-pattern and rest patterns - and ports stage-0's rules verbatim:
the missing-variant report (`E-MATCH-001..004`, `E-MATCH-001`/`002` for the arm
type, `E-MATCH-004` for a non-bool guard) and the unreachable-arm warnings
(`W-MATCH-001` after an irrefutable arm, `W-MATCH-002` for a duplicate variant),
each at the arm and scrutinee spans stage-0 uses (`checker_match_arms.go:400`,
`:450`, `:461`). Measured before and after, both sides rebuilt:

```
before   classification: refuse-analyzer=786, refuse-parser=24, same=62
         positives: same=39 diverge=0 refused=505
         negatives: same=23 diverge=0 refused=305
after    classification: refuse-analyzer=769, refuse-parser=24, same=79
         positives: same=42 diverge=0 refused=502
         negatives: same=37 diverge=0 refused=291
```

Seventeen fixtures move, all in one direction: 3 positives
(`tests/acceptance/program3_missing_option.kova`, `..._missing_result.kova`,
`..._missing_variant.kova`) and 14 negatives (the `test_exhaustive_*`,
`test_if_let_*`, `test_match_*` and `test_exhaustive_duplicate_variant` set).
`diverge` stays at 0: nothing that was compared got *worse*, which is the
direction the permit list cannot see. Two of the seventeen needed the arm
model rather than the exhaustiveness rule and cost a second pass:
`test_if_let_else_unreachable.kova` reports `W-LET-EXHAUST`, not `W-MATCH-001`,
because the `else` belongs to a `let` and stage-0 tells the two apart by arm
origin (`ArmLetElse`), and `test_if_let_guard_not_bool.kova` only reaches
`E-MATCH-004` with "got i32" because the pattern-bound name's type is not
knowable here, so the guard is reported the way stage-0 reports an unknown type.

The full sweep, at the raised floor: `go test ./pkg/harness -run
TestSemaParityWholeCorpus -count=1 -v` -> `whole-corpus MODE sema: 79 of 872
fixtures byte-identical to stage-0, 0 permitted to differ, 769 refused by the
analyzer, 24 refused by the parser, 50.103s; every listed name still diverges`,
`ok github.com/kova/kova-compiler/pkg/harness 55.809s`. The non-vacuity floor
moved with it (`75` against `79`, `:80`), since the paragraph above described the
previous commit's `58` against `62`; the permit list needed no pruning, because
no fixture that was permitted now agrees - the seventeen new agreements were all
refusals before, and a refusal is not a permission.

### Measured: `match` expressions

A `match` used as a value was refused at one arm (`a `match` expression`), so the
subject, every arm's pattern, guard and body, and the arms' result-type join went
unchecked even when the match itself was ordinary. The slice now walks it: the
subject once, each arm in a scope of its own (the pattern binds into it, the
guard and the body are walked there), and it carries pkg/sema's one arm-level
report it can decide exactly - E-MATCH-004, a guard that is not a bool, at the
guard's own span with stage-0's message (`checker_match_arms.go:400`). A match
read as a value (a `return`, a `let` initialiser, an argument) is also typed now
when its arms agree, by the same join the walk uses, so the return-boundary rule
can decide it instead of refusing the value.

The patterns the arm walker binds are the wildcard, a plain identifier binding,
a literal (compared with the subject's type and width, refusing a pair stage-0
would report), and an or-pattern whose alternatives bind nothing. The arms'
result types are joined only where stage-0's `joinMatchArmType` is the identity
for this slice: equal types, two integer widths of one signedness, and `&str`
beside `String`.

Everything else keeps a named refusal rather than a guessed answer:

* a subject that may be an enum - a declared type, `Option`, `Result` - because
  the missing-variant error (E-MATCH-003) and the two unreachable-arm warnings
  (W-MATCH-001/002) are not modelled;
* payload, struct, tuple, array and range patterns, a `ref` binding, and an
  or-pattern that binds;
* a guard whose type the slice cannot see;
* arms whose result types do not join - which is also where E-MATCH-001 and
  E-MATCH-002 live, so those fixtures refuse instead of being accepted silently;
* the `match` *statement* form, which has its own arm.

### Measured: an array literal

`[...]` was one refusal, so neither the elements nor the length of an array were ever named. The slice now types both forms:

* the comma-separated literal walks its elements in order and unifies their types into one element type - the same type, two integer widths (what `[1, 2u8]` and `[1u8, 2]` rely on), or two float widths (`[1.5f32, 2.5]` is `f64`) - and its type is `[T; N]` with `N` the element count. An element whose type is unknown, a pair that does not unify, and an integer literal that does not fit the settled element type each refuse.
* the repeat form `[v; n]` walks the value and the count, requires the count to be an integer literal at most the checker's bound, and requires the element to be Copy by inspection (a scalar, or a nested array of them) whenever `n > 1`. Its type is `[T; n]`.

What is not modelled is what would need the full checker: an element typed by the surrounding declared type (`let a: [String; 2] = ["a", "b"]` coerces both elements), the mismatch diagnostics `E-CALL-111`/`E-CALL-121`, and the repeat form's `E-CALL-070`/`071`/`072`/`078` reports. Those files keep a named refusal instead - `array elements of different types`, `a repeat count that is not an integer literal`, `a repeated element that may own heap storage` - because a refusal is a smaller answer than a wrong diagnostic.

### Measured: a slice expression

`recv[lo..hi]` was one refusal. The slice now types it the way stage-0's `checkSlice` does for the cases this file can decide: the receiver must be a string (`&str`/`String`) or a sequence whose rendered type names its element and, for an array, its length (`&[T]`, `Vec<T>`, `[T; N]`, with one reference level read through); every bound must be an integer; the step must be absent or the literal `1`; constant bounds are judged against a known length (a negative bound, a start after the end, a bound past the end all refuse rather than print E-SLICE-BOUND/ORDER); and a string cut that lands on a UTF-8 continuation byte is reported exactly as stage-0 reports it - E-SLICE-UTF8, at the slice's span, with the byte and which end in the message. The result is `&str` for a string and `&[T]` for a sequence, so a later rule can read it.

What stays refused is every receiver or bound whose stage-0 answer is not certain: a receiver that is not a sequence (stage-0 prints E-CALL-077 there), a bound or step whose type the slice cannot name, a step other than 1, and a `Vec`/array receiver reached through more than one reference level. A string literal receiver is the one shape whose constant checks are exact here, because its decoded bytes are in the AST.

### Measured: an assignment to a place

An assignment whose target was not a plain name was one refusal, so a field, an element or a dereference store was never checked at all - not the target's type, not the value's. The target is now resolved as a place: the base binding first (the same rules the plain-name target already had), then each link - a struct field through the file's field table (`p.x` on `&mut P` reads through the reference to `P`), an element through the receiver's sequence type with its index walked and required to be an integer (`xs[i]`, `[i32; 3]` and `Vec<i32>` alike), and a dereference through the pointer or reference type (`*p`, `(*c).calls`). The value is then walked and checked against the place's type with the ordinary assignability verdict, and a compound operator is checked against that same type by the rule the plain-name target uses.

There is no immutability rule to reproduce: Kova accepts `let x = 1; x = 2`, a store through `&T` and a store through `*T` - measured against stage-0, all three print an empty `@DIAG` - so a target is not refused for being immutable. What a place chain cannot decide refuses by name instead: an unknown base, a field the table does not hold, a receiver that is not a sequence, an index whose type is unknown or not an integer, a dereference of a non-pointer, a value whose type the slice cannot see, and a pair whose assignability is not measured.

Measured on the corpus, both sides rebuilt from the tree:

```
before   corpus=872 (stage-0 accepts 544, rejects 328)
         classification: refuse-analyzer=784, refuse-parser=24, same=64
         positives: same=42 diverge=0 refused=502
         negatives: same=22 diverge=0 refused=306
         arm `a match expression`: 23 (17 accepted + 6 rejected by stage-0)
after    corpus=872 (stage-0 accepts 544, rejects 328)
         classification: refuse-analyzer=779, refuse-parser=24, same=69
         positives: same=45 diverge=0 refused=499
         negatives: same=24 diverge=0 refused=304
         arm `a match expression`: 0
```

Five fixtures now agree with stage-0 byte for byte
(`test_exhaustive_nonenum`, `test_match_arm_widen`, `test_match_guard_not_bool`,
`test_match_guard_not_bool_string`, `test_match_guards_unmatched`), and
`diverge` stays 0: the other eighteen stop at a finer arm - 5 at a declared-type
subject, 5 at an `Option`/`Result` subject, 4 at arms whose result types differ,
2 at a pattern, 1 at an arm whose result type the slice cannot see, 1 at a
constructor call - which is the histogram's whole purpose. The non-vacuity floor
moved with it (`65` against `69`). `pkg/harness/sema_match_expr_test.go` pins the
three outcomes: an accepted match, the two E-MATCH-004 lines byte for byte, and
the refusal of arms stage-0 rejects with E-MATCH-001.

         classification: refuse-analyzer=781, refuse-parser=17, same=74
         positives: same=45 diverge=0 refused=499
         negatives: same=29 diverge=0 refused=299
         arm `an array literal`: 40 (18 accepted + 22 rejected)

         classification: refuse-analyzer=781, refuse-parser=17, same=74
         positives: same=45 diverge=0 refused=499
         negatives: same=29 diverge=0 refused=299
         arm `an assignment to a place other than a name`: 4 (3 accepted + 1 rejected)
after    corpus=872 (stage-0 accepts 544, rejects 328)
         classification: refuse-analyzer=781, refuse-parser=17, same=74
         positives: same=45 diverge=0 refused=499
         negatives: same=29 diverge=0 refused=299
         arm `an array literal`: 0
```

`same` does not rise, and the measurement says why: every one of the 18 accepted fixtures goes on to an arm this slice still refuses - 7 an index expression, 6 a comprehension, 1 a slice expression, 1 an assignment, 1 a repeat count that is not a literal, 1 a declared return type and 1 a pattern. The array literal was the first obstacle, not the last, and an array's ordinary use is `a[i]`, which is a different arm. The 22 rejected fixtures likewise stop later (6 at a slice expression, 4 at an assignment, 2 at a comprehension, 2 at an array length, 1 each at a `match` expression, an index expression and a repeat count) or at this slice's own refusal for the 5 whose elements do not unify. `diverge` stays 0 in both directions. `pkg/harness/sema_array_lit_test.go` pins the accepting shapes (mixed integer elements, the repeat form, a nested literal, all read with `len`) and the two refusals.

         classification: refuse-analyzer=781, refuse-parser=17, same=74
         positives: same=45 diverge=0 refused=499
         negatives: same=29 diverge=0 refused=299
         arm `a slice expression`: 3 (1 accepted + 2 rejected)
after    corpus=872 (stage-0 accepts 544, rejects 328)
         classification: refuse-analyzer=779, refuse-parser=17, same=76
         positives: same=46 diverge=0 refused=498
         negatives: same=30 diverge=0 refused=298
         arm `a slice expression`: 0
```

Two fixtures now agree with stage-0 byte for byte: the accepted
`test_slice_runtime_utf8` (its cut is a variable, so no compile-time boundary check applies) and the rejected `test_slice_utf8_boundary` (the E-SLICE-UTF8 line above). The third, `test_slice_non_sequence`, stops at this slice's refusal (`a slice of a type this slice cannot see`) because the rest of that file reads the result through `len`, whose type this slice does not model either. `diverge` stays 0. The non-vacuity floor moved with the count (`72` against `76`), and `pkg/harness/sema_slice_test.go` pins the accepting shape, the exact E-SLICE-UTF8 line, and the by-name refusal.

         arm `an assignment to a place other than a name`: 0
```

`same` does not rise, and the measurement says why: the three accepted fixtures go on to a `struct literal` or a `field access` used as a value (`p.x + 1`, `a.x` in an f-string), which are other arms, and the rejected one reaches a tuple target this slice cannot resolve instead of stage-0's E-TYPE-001. `diverge` stays 0. `pkg/harness/sema_assign_place_test.go` pins a field store through `&mut`, an element store through a mutable slice and a raw-pointer store, plus the by-name refusal of a field store on a scalar.

### Measured: type arguments in type position

`T[i32]` on a type this file declares was one refusal. The declaration table now records each declared type's type-parameter count (`gcount`, beside `names`/`kinds`, filled from a generic struct's own parameters), and `resolve_type` resolves every argument of the list - so a bad argument is reported on its own - before checking the count against it. A right count resolves to the declared type's plain name, which is what stage-0 prints: it monomorphizes the type but renders it by its declaration path (`Pair`, not `Pair<i32>`). A wrong count refuses by name (`a type argument list of the wrong length`); stage-0 is silent about too many arguments and reports a missing one as E-TYPE-025 at a zero span, which this slice declines to print.

### Measured: an `impl` target with type arguments

`walk_impl` resolved its target with an empty generics list, so `impl
Pair[i32, i64]` had nowhere to put its arguments and `impl Pair[T, U]` did not
even have `T`/`U` in scope - the target refused at the type-argument list. The
target's bare name arguments are now the impl's generics: they are in scope for
the target and for every method signature, a written type argument (`i32`) is
resolved as an ordinary type, and the list length is checked against the
declaration's parameter count. A wrong count refuses by name
(`a type argument list of the wrong length`); stage-0 reports a missing one as
two E-TYPE-025 lines at a zero span, which this slice declines to print.

Measured on the corpus, both sides rebuilt from the tree:

```
before   corpus=872 (stage-0 accepts 544, rejects 328)
         classification: refuse-analyzer=730, refuse-parser=17, same=125
         positives: same=80 diverge=0 refused=464
         negatives: same=45 diverge=0 refused=283
         arm `a type argument list on a declared type`: 5 (5 accepted)

         arm `a type name that names no declaration in the file`: 31
after    corpus=872 (stage-0 accepts 544, rejects 328)
         classification: refuse-analyzer=730, refuse-parser=17, same=125
         positives: same=80 diverge=0 refused=464
         negatives: same=45 diverge=0 refused=283
         arm `a type argument list on a declared type`: 1 (1 accepted)
```

`same` does not rise, and the measurement says why: the five fixtures are generic-heavy programs, and after the type-argument list four of them stop at `a type name that names no declaration in the file` - the `T`/`U` of an `impl Pair[T, U]` target are not in the analyzer's scope, and an imported type is not in the file's declaration table - while the fifth (`test_enum_payload_xmod_match_generic`, whose `Shape[i32]` comes from `use Shape`) still stops at this arm, because an imported type is not a declaration this file carries. Each would go on to a `match`, an f-string or a constructor call. `diverge` stays 0. `pkg/harness/sema_generic_type_args_test.go` pins the accepting shape and the by-name wrong-count refusal.

         arm `a type argument list on a declared type`: 0
         arm `a type name that names no declaration in the file`: 36
```

`same` does not rise: all five fixtures move to `a type name that names no
declaration in the file`, which is the next construct this slice does not carry -
a struct literal whose field type is the struct's own parameter `T`
(`walk_struct_lit` resolves a field with an empty generics list), or an imported
type that is not in this file's declaration table (`use Shape`, then
`Shape[i32]`). Past that they would reach a `match`, an f-string or a
constructor call. `diverge` stays 0.

### Measured: a struct literal of a generic struct

The struct-literal rule resolved every field type in the current module's empty parameter scope, so `Pair { first: t }` on `struct Pair[T, U]` read `first: T` as a type name nothing declared. A field's type is now read in the declaration's own parameter scope (`fgenerics`), the one the struct's fields were recorded with.

A field whose declared type is the bare parameter `T` infers that parameter from its value, and a second field of the same `T` must agree: `Pair { first: 1, second: "x" }` is accepted with `T = i32` and `U = &str`, while `Same { a: 1, b: "x" }` refuses by name (`a struct literal field that contradicts an inferred type argument`). stage-0 reports that one as E-CALL-110 with the inferred field type, which this slice does not print. A field of a *composite* type mentioning a parameter (`Vec<T>`) is still compared as text and refuses when the value's type differs, and a missing field whose type mentions a parameter refuses rather than printing the parameter where stage-0 prints the instantiated type. The turbofish spelling `Pair[i32] { .. }` keeps its own refusal.

Measured on the corpus, both sides rebuilt from the tree. The "before" is this branch's parent, which carries the `impl`-target slice of card #208:

```
before   corpus=872 (stage-0 accepts 544, rejects 328)
         classification: refuse-analyzer=730, refuse-parser=17, same=125
         positives: same=80 diverge=0 refused=464
         negatives: same=45 diverge=0 refused=283
         arm `a type name that names no declaration in the file`: 36
         arm `a declared return type the slice cannot resolve`: 12
after    corpus=872 (stage-0 accepts 544, rejects 328)
         classification: refuse-analyzer=730, refuse-parser=17, same=125
         positives: same=80 diverge=0 refused=464
         negatives: same=45 diverge=0 refused=283
         arm `a type name that names no declaration in the file`: 33
         arm `a declared return type the slice cannot resolve`: 15
```

`same` does not rise, and the measurement says why: three of the five fixtures move to `a declared return type the slice cannot resolve` - their methods return `Pair[T, U]`, a declared generic type this slice's return boundary does not name - and the other two still stop at a type name outside the file's table (the turbofish struct literal, and the imported `Shape`). `diverge` stays 0. `pkg/harness/sema_generic_struct_lit_test.go` pins the inferred-field accept and the contradiction refusal.

### Measured: a generic type in declared return position

The declared-return boundary carries the written type, but a `NamedType` with arguments still collapsed to one scalar id through `ret_id`, so `fn make(..) -> Pair[T, U]` was `a declared return type the slice cannot resolve`. `return_named_ty` now resolves such an application: a builtin container through `resolve_type`, or a declared struct/enum whose argument count is checked against the declaration and whose ordinary arguments are resolved. An argument written as a bare name the file does not declare is an `impl`'s type parameter (a generic function is refused), so it is counted but skipped - the return boundary has no generics list of its own.

The returned value is then compared with the declaration's type (`check_named_return`): a scalar against a declared type reproduces stage-0's E-TYPE-015 with the declaration's own rendering (`cannot return i32 from a function declared to return Pair`), and a pair the slice has not measured refuses by name. A wrong argument count refuses by name too; stage-0 prints two E-TYPE-025 lines at a zero span.

Measured on the corpus, both sides rebuilt from the tree:

```
before   corpus=872 (stage-0 accepts 544, rejects 328)
         classification: refuse-analyzer=730, refuse-parser=17, same=125
         positives: same=80 diverge=0 refused=464
         negatives: same=45 diverge=0 refused=283
         arm `a declared return type the slice cannot resolve`: 11 (8 accepted + 3 rejected)
after    corpus=872 (stage-0 accepts 544, rejects 328)
         classification: refuse-analyzer=730, refuse-parser=17, same=125
         positives: same=80 diverge=0 refused=464
         negatives: same=45 diverge=0 refused=283
         arm `a declared return type the slice cannot resolve`: 8 (5 accepted + 3 rejected)
```

`same` does not rise: the three fixtures that move (the generic-struct method pair) stop at `a type name that names no declaration in the file`, which is the next construct this slice does not carry - a type argument in a turbofish call and a struct field of the struct's own parameter. The other eight in the arm are qualified types from another module and associated paths, which this slice does not resolve at the boundary either. `diverge` stays 0. `pkg/harness/sema_generic_return_test.go` pins the two accepting shapes, the exact E-TYPE-015 line and the by-name count refusal.

### The item half of a `use` path

`resolve_use_path` accepted a path as soon as the longest prefix that names a
standard-library module was found, and never looked at what came after it. So
`use std::io::Read;` resolved: the module `std::io` exists. stage-0 resolves that
trailing segment as an *item* of the module (`pkg/sema/use_tree.go:561`) and
rejects the path with `E-USE-UNRESOLVED`: "module `std::io` declares no item
`Read` and does not re-export one". Four spellings were silently accepted this
way, and all four exited 0 with an empty `@DIAG` against a program stage-0
rejects: `std::io::Read`, `std::io::Nonexistent`, `std::collections::HashMap`
and `std::collections::Nope`. The other twelve shapes of the probe - the module
paths the rule already decided, `std::io::print`, `std::convert::From`,
`std::runtime::gc::gc_alloc`, `std::io::print::x`, the non-`std` roots, the
aliases, the globs - did not move.

The fix is a second generated table, because "does this module declare this
item" is answered by the same walk `std_module_exists` comes from: `cmd/semagen`
now records each module's top-level `pub` items as well - the name
`publicItemName` gives each of `pkg/ast`'s seven item kinds - and emits
`std_module_has_item`, 165 module/item pairs across those 18 modules, as nested
per-module `same(...)` branches rather than one `||`, since the generated dialect
has neither `||` nor a name that may shadow the `module` keyword.
`resolve_use_path` then reads a path in three cases: the whole path is a module
(accept), one segment past it (accept only if the module declares the item), two
or more (refuse - that segment names a module this slice has not found, not an
item, so the path is not settled here). `cmd/semagen/items_test.go` asserts the
table holds `(io, print)`, `(convert, From)`, `(collections, sum)` and does not
hold `(io, Read)`, `(collections, HashMap)`, so a std tree that grows or loses an
item is caught at generation time rather than in a fixture.

Measured on the corpus, both sides rebuilt:

```
before   corpus=874  classification: diverge=1, refuse-analyzer=770, refuse-parser=24, same=79
after    corpus=874  classification: refuse-analyzer=771, refuse-parser=24, same=79
         positives: same=42 diverge=0 refused=503
         negatives: same=37 diverge=0 refused=292
```

The one fixture that moves is `tests/integration/test_module_import_unknown_item.kova`,
and it was added here for a reason worth writing down: measured first against the
873 fixtures that already existed, this change moved *nothing* - both runs printed
`refuse-analyzer=770, refuse-parser=24, same=79` - because the only item-level
`use` in the corpus is `std::convert::From`, which resolves. The corpus could not
see the bug the probe found, so a corpus report alone would have called the fix a
no-op. With the fixture in place the same measurement has a direction:
`diverge=1` before, `0` after, and the refusal histogram gains one row, the
refusal this rule now prints - `a `use` of an item the standard-library module
does not declare` - counted against a negative fixture. The
fixture is a negative test against stage-0's own message
(`tests/run_integration.sh test_module_import_unknown_item` -> PASS), so the rule
is pinned on both sides: stage-0 prints `E-USE-UNRESOLVED`, the analyzer refuses
instead of accepting, and `pkg/harness/sema_use_tree_test.go` pins both
directions of the driver-level rule (`std::io::print` and `std::collections::sum`
accept; `std::io::Read`, `std::collections::HashMap` and `std::nope::x` refuse).

The refusal is a refusal and not a reproduction of `E-USE-UNRESOLVED`: the
message names the module and the item, which this arm knows, but stage-0 reports
it at the use path's own span, and reproducing a diagnostic the slice does not
model is exactly what the contract tells it not to do.

### The module tree: a `mod` declaration is resolved, not refused

`mod` was one of the largest single refusal arms: 84 fixtures at `adbf3f2`
(45 that stage-0 accepts, 39 that it rejects). It is also the one construct
whose resolution is not a matter of opinion - `pkg/modloader` already does it
before stage-0's sema runs, so the analyzer can apply the loader's own rules
(spec/06-modules.md §3.1): a file module is searched for relative to the
**declaring file's directory**, `name.kova` first and then `name/mod.kova`; an
inline module body is a module of its own; and the same file reached through
several declarations is loaded once.

`compiler/sema.kova` now walks that tree. A file module is read, parsed with the
same `lexer`/`parser` the driver uses, and analyzed under its own declaration
scope; an inline module body is analyzed in place, and its `mod` declarations
resolve relative to the same file. A file already loaded is reused (a diamond
dependency is not an error); a file reached while it is still loading is an
import cycle and refuses, as do a `mod` whose file is absent, a file that cannot
be read, and a name declared twice in one module.

What the analyzer does **not** do is resolve across modules. This slice has no
cross-module scope, so a module reached by `mod` is analyzed with `q_depth` set
and the first diagnostic one of its bodies would emit is a refusal
(`a diagnostic in a module this slice loaded`) rather than an answer computed
against a scope it cannot see. A module that analyzes clean adds nothing, which
is exactly what stage-0 has for it; anything else stays a refusal. The same rule
is why the arm did not simply become a set of new accepts: a program whose
modules import each other still stops at its next construct, and one whose
imports are private or cyclic still refuses at the module graph.

Measured on the 872-fixture corpus, both sides rebuilt (`scripts/sema-corpus.py`):


### `enum` payloads: the declaration is modelled (measured)

`decl_add_enum` used to refuse any variant with fields (`an `enum` variant with
a payload`), so an enum with a payload was opaque: nothing behind its
declaration was ever analyzed. That arm was the corpus's top refusal (51
fixtures, 34 stage-0 accepts and 17 rejects at `adbf3f2`), and it was also the
first construct `MODE sema` refused on its own sources.

The declaration is now modelled the way a struct's is. Each variant's
constructor name and every payload field (label, type, span) are flattened into
`Decls` (`vowner`/`vname`/`vlabel`/`vftype`/`vfspan`), so a variant's constructor
name and payload types are in the declaration table beside the struct fields.
Payload types are resolved eagerly with the struct field types, and one the
slice cannot resolve refuses (`an `enum` payload type this slice cannot
resolve`). The inline-size rule walked only struct fields; it now walks enum
payloads too, and reports stage-0's enum wording - `recursive enum `Expr` has
infinite size (cycle: Expr -> Expr::Neg -> Expr): the payload of `Expr::Neg`
stores `Expr` inline; ...` - with the payload span, which is the `E-TYPE-027` no
corpus fixture pins because those fixtures construct the enum and refuse at the
constructor first. `pkg/harness/sema_enum_payload_test.go` pins the three
outcomes: a payload declaration both sides accept, the recursive enum both
sides reject with the same line, and a `Vec`-indirected payload both accept.

Construction and patterns are still outside the slice, and each refuses at its
own named arm rather than being guessed at: `E::V(args)` is `a call through a
qualified name or a type-argument list` (or `a call to a type or variant
constructor` for the bare `V(args)` form), a variant pattern is reached through
`a `match` statement` (or `this pattern`), and a struct variant literal is
checked field by field (unknown, repeated and missing fields are E-ENUM-014,
E-ENUM-015 and E-ENUM-016 - see the struct-literal section at the end). Generic
enums, discriminants and variant fields with defaults or attributes keep their
own refusal arms. On the self-sema run over
`compiler/*.kova`, the first refusal after this construct is `a module-qualified
type`.

Measured on the corpus, both sides rebuilt from the tree:

```
before   corpus=872 (stage-0 accepts 544, rejects 328)
         classification: refuse-analyzer=787, refuse-parser=24, same=61
         positives: same=39 diverge=0 refused=505
         negatives: same=22 diverge=0 refused=306
after    corpus=872 (stage-0 accepts 544, rejects 328)
         classification: refuse-analyzer=786, refuse-parser=24, same=62
         positives: same=40 diverge=0 refused=504
         negatives: same=22 diverge=0 refused=306
```

The refusal histogram for the `a `mod` declaration` arm itself goes to zero:

```
before   84   a `mod` declaration        (45 accepted, 39 rejected)
after     0   a `mod` declaration
```

and the 84 fixtures are accounted for, one per outcome (the count is what
`scripts/sema-corpus.py --json` reports per row, grouped by the next reason):

| after | count | fixtures stop at |
| --- | --- | --- |
| same | 1 | `tests/integration/user_nested_mod/utils/mod.kova`, a clean tree |
| refuse: module import cycle | 24 | `a module import cycle` |
| refuse: qualified name | 24 | `a call through a qualified name or a type-argument list` |
| refuse: other construct | 19 | the next arm the slice does not model (field access, trait, f-string, array literal, enum payload, generic struct, extern, static mut, bare `str`, default parameter, macro; a struct literal is modelled now) |

| refuse: other construct | 19 | the next arm the slice does not model (struct literal, field access, trait, f-string, array literal, enum payload, generic struct, extern, static mut, bare `str`, macro; a default parameter is modelled now) |
| refuse: module graph | 10 | 4 `a `mod` declaration whose file is not found`, 4 `a diagnostic in a module this slice loaded`, 1 `a duplicate module name`, 1 `a module file that cannot be read` |
| refuse: type path or use | 6 | 2 `use` group, 1 `use` alias, 1 `use` path not rooted at `std`, 1 `use` glob, 1 qualified type path |

Every refusal is the honest limit of the same slice, not a lost answer: the
cycle, missing-file, unreadable-file and duplicate cases are exactly the module
graph errors stage-0 reports as `E-MOD-CYCLE`, `E-MOD-NOTFOUND`, `E-MOD-001` and
`E-MOD-DUP`, whose messages embed paths and chains this slice does not reproduce;
the 24 qualified names need a cross-module resolver; and the rest are the arms
they were always going to meet once the declaration stopped hiding them.

The full sweep prints the same classification:

```
whole-corpus MODE sema: 62 of 872 fixtures byte-identical to stage-0,
0 permitted to differ, 786 refused by the analyzer, 24 refused by the parser,
1m4.612s; every listed name still diverges
```

### Parse diagnostics in `MODE sema`

The parser's own diagnostics are part of stage-0's bag before the analyzer
runs, and `pkg/sema.AnalyzeModules` returns as soon as `bag.HasErrors()` - so
for a fixture the parser reports on, stage-0 prints the parse diagnostic(s) and
nothing else. `MODE sema` reproduces that: `parser::sema_diags` renders the
recorded lines with the severity this protocol carries
(`d error E-PARSE-003 ...`), and the driver skips `sema::analyze` when
`parser::diag_count()` is non-zero instead of letting the analyzer answer a
question stage-0 never asked. Before this, a fixture whose parse carried a
diagnostic was printed with the analyzer's answer alone - `test_const_item_local.kova`
had stage-0's `E-PARSE-003` and the driver's `undefined name N`.

Measured with both sides built from the tree:

```
whole-corpus MODE sema: 71 of 872 fixtures byte-identical to stage-0,
0 permitted to differ, 778 refused by the analyzer, 23 refused by the parser,
2m12.476s
```

`test_const_item_local.kova` and `test_for_expr_loop_position.kova` are the two
that moved: the first was refused by the parser before, the second by the
analyzer. `semaParityMaxParserRefused` is lowered to the measured 23.

### `enum` payloads: the declaration is modelled (measured)

`decl_add_enum` used to refuse any variant with fields (`an `enum` variant with
a payload`), so an enum with a payload was opaque: nothing behind its
declaration was ever analyzed. That arm was the corpus's top refusal (51
fixtures, 34 stage-0 accepts and 17 rejects at `adbf3f2`), and it was also the
first construct `MODE sema` refused on its own sources.

The declaration is now modelled the way a struct's is. Each variant's
constructor name and every payload field (label, type, span) are flattened into
`Decls` (`vowner`/`vname`/`vlabel`/`vftype`/`vfspan`), so a variant's constructor
name and payload types are in the declaration table beside the struct fields.
Payload types are resolved eagerly with the struct field types, and one the
slice cannot resolve refuses (`an `enum` payload type this slice cannot
resolve`). The inline-size rule walked only struct fields; it now walks enum
payloads too, and reports stage-0's enum wording - `recursive enum `Expr` has
infinite size (cycle: Expr -> Expr::Neg -> Expr): the payload of `Expr::Neg`
stores `Expr` inline; ...` - with the payload span, which is the `E-TYPE-027` no
corpus fixture pins because those fixtures construct the enum and refuse at the
constructor first. `pkg/harness/sema_enum_payload_test.go` pins the three
outcomes: a payload declaration both sides accept, the recursive enum both
sides reject with the same line, and a `Vec`-indirected payload both accept.

Construction and patterns are still outside the slice, and each refuses at its
own named arm rather than being guessed at: `E::V(args)` is `a call through a
qualified name or a type-argument list` (or `a call to a type or variant
constructor` for the bare `V(args)` form), a variant pattern is reached through
`a `match` statement` (or `this pattern`), and a struct variant literal is
checked field by field (unknown, repeated and missing fields are E-ENUM-014,
E-ENUM-015 and E-ENUM-016 - see the struct-literal section at the end). Generic
enums, discriminants and variant fields with defaults or attributes keep their
own refusal arms. On the self-sema run over
`compiler/*.kova`, the first refusal after this construct is `a module-qualified
type`.

Measured on the corpus, both sides rebuilt from the tree:

```
before   corpus=872 (stage-0 accepts 544, rejects 328)
         classification: refuse-analyzer=787, refuse-parser=24, same=61
         positives: same=39 diverge=0 refused=505
         negatives: same=22 diverge=0 refused=306


         arm `an enum variant with a payload`: 34 pos + 17 neg = 51
after    corpus=872 (stage-0 accepts 544, rejects 328)
         classification: refuse-analyzer=785, refuse-parser=24, same=63
         positives: same=41 diverge=0 refused=503
         negatives: same=22 diverge=0 refused=306
         arm `an enum variant with a payload`: 0
```

The 51 fixtures stop at these arms instead: 17 at a `match` statement, 10 at a
qualified call or type-argument list, 6 at a `match` expression, 6 at a struct
literal, 2 at a generic `enum` declaration, 2 at an `impl` block, 2 at a
constructor call, 1 each at a `dyn` type, a struct field storing a declared type
inline, a type alias chain and a generic `type` alias, and 2 now agree with
stage-0 byte for byte (`tests/integration/test_type_alias_enum_xmod/shape.kova`
and `tests/integration/use_nova_prefix/shapes.kova`, both payload declarations
with nothing else the slice cannot see). `diverge` stays 0: no fixture that was
compared got worse. The sweep:

```
whole-corpus MODE sema: 63 of 872 fixtures byte-identical to stage-0, 0
permitted to differ, 785 refused by the analyzer, 24 refused by the parser,
52.416s; every listed name still diverges
ok  github.com/kova/kova-compiler/pkg/harness 54.524s
```

### A module-qualified type: resolved through the module tree (measured)

`resolve_type` refused every named type with more than one path segment (`a
module-qualified type`) right after the `dyn` check, so a file that typed
anything as `types::Point` or `ast::Expr` was never analyzed past it - on the
compiler's own sources, `ast::Span` in a struct field was the first one.

The path is now resolved instead of refused. The head segment has to name a
module the crate declares - `Decls.modnames`, seeded from the root file's `mod`
items and extended by the module tree as it loads, so a path whose first
segment is a *type* (`Other::Item`, an associated projection) or a module the
program never imported still refuses. The module file is then found with the
loader's own rule (`module_of_path`: beside the declaring file, `name.kova`
before `name/mod.kova`, one directory per segment for a nested `a::wrap::P`),
parsed with the same `lexer`/`parser` the driver uses, and the item looked up:
a `struct` or `enum` is a named type whose name is stage-0's rendering of the
path (`ast::Expr`), and a `type` alias is followed with that module's own
declarations in scope. An item the module does not declare refuses by name.

The corpus barely moves, and the reason is worth recording: exactly one fixture
carried this arm, `tests/integration/test_assoc_projection.kova`, and it is a
negative whose `Other::Item` is an associated-type projection rather than a
module type. It keeps refusing, at the more precise arm, so the classification
is unchanged and only the histogram row moves:

```
before   corpus=872 (stage-0 accepts 544, rejects 328)
         classification: refuse-analyzer=784, refuse-parser=24, same=64
         positives: same=42 diverge=0 refused=502
         negatives: same=22 diverge=0 refused=306
         arm `a module-qualified type`: 1 neg
after    corpus=872 (stage-0 accepts 544, rejects 328)
         classification: refuse-analyzer=784, refuse-parser=24, same=64
         positives: same=42 diverge=0 refused=502
         negatives: same=22 diverge=0 refused=306
         arm `a module-qualified type`: 0
         arm `a qualified type that names no module`: 1 neg
```

(The two sections above are this tree's other landings - the module tree and
the enum payloads - and the counts here are measured on top of both, which is
why `same` is 64 rather than the 61 main carries.)

What the corpus cannot show is the point of the change: the compiler's own
sources. `MODE sema compiler/sema.kova` refused at this arm before; it now
advances to the next one, `a `struct` field whose type stores a declared type
inline`, which is reached while analyzing `compiler/ast.kova` (sema.kova
declares `mod ast;` and the tree loads it) at `Diagnostic.related: Vec[Span]`.
Through the crate root (`MODE sema compiler/main.kova`) the next refusal is `a
diagnostic in a module this slice loaded`, the quiet-scope guard of the module
tree section above. `pkg/harness/sema_qualified_type_test.go` pins both
directions of the new rule: a program that types a parameter as `types::Point`
with `mod types;` produces stage-0's empty body, and the same program without
the declaration refuses naming the arm.

The sweep is unchanged, which is the honest result of a rule that replaces one
refusal with a deeper one on the only fixture that reaches it:

```
whole-corpus MODE sema: 64 of 872 fixtures byte-identical to stage-0, 0
permitted to differ, 784 refused by the analyzer, 24 refused by the parser,
51.532s; every listed name still diverges
ok  github.com/kova/kova-compiler/pkg/harness 53.485s
```



### A closure expression (measured)

A closure was a flat refusal (`a closure`), so the arm hid everything about the
construct behind one line. `walk_closure` now binds the parameters (an annotated
type through `resolve_type`, an unannotated one as an unknown), walks the body
with the enclosing scope still visible (a closure captures), and checks a value
crossing a declared `-> T` against T with stage-0's own "closure" wording -
`cannot_return` names the construct from `q_closure` instead of always saying
"function". A `let` binding of a closure records the function type and the
parameter list beside it (`name#n`, `name#i`, a spelling no source identifier
can collide with), so a call through the binding gets the declared-function
treatment: the same lenient matrix, the same `E-CALL-112` message at the
argument's own span.

Refused by name: `move`/`async`, a `self` parameter, a parameter default, an
unannotated block body (stage-0 *infers* its return type from every `return`
value, and this slice does not infer), and a call to a binding whose type it
cannot see.

Measured with `scripts/sema-corpus.py`, both sides built from the tree:

```
before  corpus=872 (stage-0 accepts 544, rejects 328)
        classification: refuse-analyzer=778, refuse-parser=23, same=71
        the `a closure` arm holds 15 fixtures (10 accepted by stage-0,
        5 rejected)
after   classification: refuse-analyzer=774, refuse-parser=23, same=75
        the `a closure` arm holds 0
```

Four fixtures became byte-identical - `test_closure_annotation_literal_range`,
`test_closure_annotation_mismatch`, `test_closure_annotation_string_coercion`
and `test_closure_return_mismatch` - and no fixture diverges. The other eleven
now refuse on the next construct instead: seven on an interpolated f-string,
two on an unannotated block body, and two on a return value the slice cannot
see. The whole-corpus sweep prints:

```
whole-corpus MODE sema: 75 of 872 fixtures byte-identical to stage-0,
0 permitted to differ, 774 refused by the analyzer, 23 refused by the parser,
2m51.186s; every listed name still diverges
```

Merged with origin/main (which brought the `use` group-alias slice) the sweep
reads `same=77, diverge=0, refuse-analyzer=772, refuse-parser=23`; the two extra
agreements are that landing's, not this one's.

`pkg/harness/sema_closure_test.go` pins the shapes: an expression body with a
typed parameter and a matching call, an annotated block body returning `&str`
where `String` is declared, the `E-TYPE-015` mismatch (with "closure" in the
message and the body block's span), the `E-CALL-112` argument mismatch, and the
two refusals above held to exit 2 naming this document with no block printed.

### The group and alias half of a `use` tree

`resolve_use_path` accepted one leaf: a plain path it could walk down to a
standard-library module. A group (`use std::{io, fs};`) and an alias
(`use std::io as i;`) refused by name, because each binds a local name the slice
did not track - so a program stage-0 accepts stopped at its import.

The tree is now expanded the way `pkg/sema/use_tree.go` expands it. A member
inherits its group's prefix and is resolved on its own (`use std::{io, string};`
checks `std::io` and `std::string`, exactly the two checks the equivalent plain
list makes), a nested group inherits the concatenation, a `self` member names
the module reached so far, and an alias resolves its path and binds the name
after `as`. The bindings are a scope: they are collected in item order and seed
every body walked after their declaration, so `i::println(..)` reads a path
through the import. The member of such a path is checked against the std and
builtin surfaces (the generated tables carry no per-module item list), and a
member they do not name refuses.

Measured on the branch before the merge, both sides rebuilt:

```
before   corpus=872 (stage-0 accepts 544, rejects 328)
         classification: refuse-analyzer=787, refuse-parser=24, same=61
         positives: same=39 diverge=0 refused=505
         negatives: same=22 diverge=0 refused=306
after    corpus=872 (stage-0 accepts 544, rejects 328)
         classification: refuse-analyzer=785, refuse-parser=24, same=63
         positives: same=41 diverge=0 refused=503
         negatives: same=22 diverge=0 refused=306
```

and on the tree merged with main's module tree, module-qualified types and
enum payloads:

```
corpus=872 (stage-0 accepts 544, rejects 328)
classification: refuse-analyzer=776, refuse-parser=23, same=73
positives: same=44 diverge=0 refused=500
negatives: same=29 diverge=0 refused=299
```

No measurement carries a divergence. On the branch, two fixtures moved from
refused to agreeing: `tests/integration/use_tree_std/main.kova` (the grouped
`std` import) and `tests/integration/test_module_imports_duplicate.kova` (a
qualified call through `use std::string`). The refusal histogram loses the
`a `use` group` row (3 fixtures) and the `a `use` alias` row (1); the non-`std`
ones stop one step later at `a `use` path that is not rooted at `std``.
Resolved imports also let more files walk past a qualified call: on the branch
that row fell from 70 to 48 while the arms behind it gained the difference,
which is the histogram moving one layer deeper, not a change in parity.

### A `trait` declaration

`trait` was the largest refusal arm left after `mod`: 43 fixtures on this tree
(21 that stage-0 accepts, 22 that it rejects). It was refused wholesale, so no
trait in the corpus was ever compared, and a file that declares nothing but a
trait could not be analyzed at all.

The slice now records a trait the way stage-0's resolver does, in the terms it
already has for the other type declarations:

* the trait **name** joins the declaration table (`Decls.trnames`), so it is a
  known type name; a second declaration of the same short name in one module is
  refused as `a duplicate type declaration` (stage-0's `E-NAME-003`), and a
  trait used in ordinary type position refuses as `a trait name as a type`
  rather than resolving to a named type stage-0 would reject - a trait is only
  a type behind `dyn`, an `impl` or a bound, none of which this slice models;
* each **member signature** is recorded and its types resolved by
  `check_decl_types`, once the whole file's declarations are known: every
  non-self parameter and the return type. A `self` receiver is expected and is
  not a type to resolve, but a typed or defaulted self is refused.

Any part the slice cannot decide refuses by name rather than being accepted
unchecked: a generic trait, a supertrait, a `where` clause, an attribute, an
associated type, a `const` member, a generic method, a method with a `where`
clause, an `async`/`comptime`/`extern` method, a default body, a default
parameter and a typed self. Each carries rules of its own (`E-ASSOC-*`,
`E-TRAIT-DEFAULT`, `E-CONST-*`, generic instantiation) that this slice does not
implement.

Measured with `scripts/sema-corpus.py`, both sides rebuilt:

### An indirection is not an inline edge: `Vec[Span]` is a field the walk can stop at (measured)

The inline-size walk followed a struct field only when its resolved type was a
bare declared name, and refused anything else whose rendered type *mentioned* a
declaration (`a `struct` field whose type stores a declared type inline`). That
is right for a tuple or an array - `struct A { p: (A, i32) }` really does store
`A` inline - but wrong for a heap container, a reference, a pointer, a slice or
`String`: those are one pointer wide, so the declaration is behind the pointer
and cannot make the layout infinite. `compiler/ast.kova`'s
`Diagnostic.related: Vec[Span]` is the first field the self-sema run met.

The walk now applies the same `indirect_name` test the enum payload branch
already used: a rendered type whose head is `Vec<`, `HashMap<`, `Set<`, `String`,
`&`, `*` or `[` is not an inline edge, while `Option<...>`, `Result<...>`, tuples
and arrays still refuse rather than being followed blindly. Direct cycles are
unchanged, which is the property the blunt rule existed for:
`pkg/harness/sema_inline_field_test.go` pins `Vec[Item]` accepted, `Option[Item]`
refused by name and `struct Node { next: Node }` reported as the same
`E-TYPE-027` stage-0 prints.

The corpus has one fixture at this arm and it moves one arm deeper rather than
becoming an answer - `tests/integration/test_reassigned_vec_conditional.kova`
now stops at `a call through a qualified name or a type-argument list`
(`Vec::new[E]()`) - so the classification is unchanged:

### A generic `struct` declaration: type parameters in scope for the fields (measured)

`decl_add_struct` refused every struct with generics (`a generic `struct`
declaration`), 21 corpus fixtures. It now records the type parameters and stores
them with each field, so `resolve_type` resolves `struct Pair[T, U] { first: T,
second: U }` - and `struct Nested[T] { items: Vec[T] }` - against the parameters
in scope instead of refusing the declaration. The shapes that carry their own
rules keep refusing by name: a bounded parameter (`[T: Clone]`, the bound's trait
resolution), a default (`[T = i32]`), a comptime or variadic parameter, an
infer-only one, and a duplicate parameter name. Applying a generic type
(`Pair[i32, u32]`), generic functions, `impl` blocks and where clauses are still
outside the slice, which is why every moved fixture stops at one of them:

```
before   corpus=872 (stage-0 accepts 544, rejects 328)
         classification: refuse-analyzer=784, refuse-parser=24, same=64
         positives: same=42 diverge=0 refused=502
         negatives: same=22 diverge=0 refused=306
         arm `a `trait` declaration`: 21 pos, 22 neg
after    corpus=872 (stage-0 accepts 544, rejects 328)
         classification: refuse-analyzer=783, refuse-parser=24, same=65
         positives: same=43 diverge=0 refused=501
         negatives: same=22 diverge=0 refused=306
         arm `a `trait` declaration`: 0
```

The 43 fixtures are accounted for, one per outcome:

| after | count | |
| --- | --- | --- |
| same | 1 | `tests/integration/test_sibling_module_import/a.kova`, `pub trait T { fn f(self) -> i32; }` |
| refuse: a generic `trait` declaration | 16 | `trait From[T]`, `trait Iterator`, ... |
| refuse: an `impl` block | 14 | the trait was the first unmodeled item; the impl behind it is next |
| refuse: an associated type in a trait | 5 | `type Item;` in the trait body |
| refuse: a `use` path that is not rooted at `std` | 2 | the trait was reached through a loaded module |
| refuse: a supertrait | 2 | `trait A: B` |
| refuse: a `dyn` type | 1 | |
| refuse: a trait method with a default body | 1 | |
| refuse: a generic trait method | 1 | |

Exactly one fixture changes class, and it changes it in the direction the
contract wants: `refuse-analyzer -> same`, nothing moves to `diverge`, and no
compared fixture becomes refused. The full sweep:

```
whole-corpus MODE sema: 65 of 872 fixtures byte-identical to stage-0, 0
permitted to differ, 783 refused by the analyzer, 24 refused by the parser,
2m49.877s; every listed name still diverges
ok  github.com/kova/kova-compiler/pkg/harness 177.905s
```

The 42 that still refuse are the honest limit of the same slice: a generic
trait needs generic instantiation, an associated type its `E-ASSOC-*` rules, a
supertrait the trait lattice, and the `impl` behind most of them is its own
arm. None of them is answered wrongly, which is the property this section
exists to keep.

`pkg/harness/sema_trait_test.go` pins both directions at the driver level: a
trait whose members are plain signatures produces stage-0's empty body, and the
same trait with a generic parameter refuses naming `a generic `trait`
declaration`.

### An `impl` block: methods walked, undecidable parts refused (measured)

`impl` was one refusal arm, so no method body in the corpus was ever analyzed
through it. `walk_impl` now models the declaration in the slice's terms: the
target type is resolved once, and every method is walked as an ordinary function
whose receiver binds `self` to that type (`walk_fn` takes the owner as an
optional `Vec[Ty]`, so a `self` parameter on a free function is still a
refusal). What the slice cannot decide by name refuses at its own arm rather
than being skipped: a trait impl (stage-0 resolves the trait and can report
`E-NAME-005` for one that is not declared), generic parameters, a where clause,
an attribute, and an associated type.

### A field access: resolved against the receiver's declared type (measured)

`FieldExpr` was one refusal arm, so no field access in the corpus was ever
compared and no type rule could see through one. `field_expr_ty` now resolves
it: the receiver's type comes from `ty_of_expr`, the reference layers stage-0
auto-derefs are stripped (`&T`, `&mut T`), the owner is looked up in the
declaration table, and the field's declared type is resolved and returned.
Anything the slice cannot decide refuses by name: an owner that is not a
declared struct, a field the struct does not declare (stage-0's E-CALL-096 is
not reproduced), and a receiver whose type is unknown.

Threading the declaration table through `ty_of_expr` (and the rules that call
it: `binary_ty`, `check_binary`, `check_return_value`, `check_compound`,
`check_let_type`, `walk_call`, `walk_expr`) is what makes the resolved type
useful: without it a `return p.x + p.y` would still be an unknown at the
return boundary.

Measured on the 872-fixture corpus, both sides rebuilt (`scripts/sema-corpus.py`):

```
before   classification: refuse-analyzer=784, refuse-parser=24, same=64
         positives: same=42 diverge=0 refused=502
         negatives: same=22 diverge=0 refused=306
         arm `an impl block`: 13 pos + 5 neg = 18
after    classification: refuse-analyzer=784, refuse-parser=24, same=64
         positives: same=42 diverge=0 refused=502
         negatives: same=22 diverge=0 refused=306
         arm `an impl block`: 0
```

The arm is gone and `diverge` stays 0, but `same` does not move, and that is
worth recording rather than rounding up: every one of the 18 fixtures has a
second construct outside the slice, so none can become byte-identical by
modelling `impl` alone. The 18 now stop at these arms: 10 at "an `impl` block
for a trait", 3 at a field access, 2 at a struct literal, 1 at a default
parameter, 1 at an index expression and 1 at a tuple-field access. Closing any of
those is a separate landing.

The sweep:

         arm `a `struct` field whose type stores a declared type inline`: 1 pos

         arm `a generic `struct` declaration`: 18 pos + 3 neg = 21
after    corpus=872 (stage-0 accepts 544, rejects 328)
         classification: refuse-analyzer=784, refuse-parser=24, same=64
         positives: same=42 diverge=0 refused=502
         negatives: same=22 diverge=0 refused=306
         arm `a `struct` field whose type stores a declared type inline`: 0
```

What moves is the self-sema run: `MODE sema compiler/sema.kova` advanced past
this arm and now refuses at `an extern declaration` (`extern "C" fn exit(code:
i32);`). Through the crate root, `MODE sema compiler/main.kova` still stops at `a
diagnostic in a module this slice loaded`, the quiet-scope guard.

         arm `a generic `struct` declaration`: 0
```

`diverge` stays 0, and that is the part worth checking for a declaration rule: a
negative fixture accepted unchecked would print an empty body. The 21 stop at
these arms instead: 7 at an `impl` block, 4 at a type name that names no
declaration in the file (a generic *function*'s parameter, the next gap), 4 at a
generic parameter with a default, 2 at a comptime generic parameter, 2 at a
`trait` declaration, 1 at a type argument list on a declared type and 1 at a
variadic generic parameter. `pkg/harness/
sema_generic_struct_test.go` pins `Pair[T, U]`/`Nested[T]` accepted and a bounded
parameter refused by name.

```
whole-corpus MODE sema: 64 of 872 fixtures byte-identical to stage-0, 0
permitted to differ, 784 refused by the analyzer, 24 refused by the parser,
2m52.176s; every listed name still diverges
ok  github.com/kova/kova-compiler/pkg/harness 179.492s
```

`pkg/harness/sema_impl_test.go` pins both directions: an inherent impl whose
method the slice checks end to end prints stage-0's empty body, and a trait impl
refuses with the arm named and no block on stdout.

### Constructor calls: a type or variant name resolves to stage-0's answer

The `a call to a type or variant constructor` arm refused every capitalised
callee - 32 fixtures at `56f13d6`, 14 that stage-0 accepts and 18 that it
rejects - because one capital letter can mean three different things and the
analyzer modelled none of them. Each is answered now, with stage-0's own rule
and message:

| shape | stage-0 | analyzer |
| --- | --- | --- |
| `Ok(v)`, `Err(v)`, `Some(v)`, `None()` | accepted | accepted, arguments walked |
| `Ok()`, `Err()`, `Some()` | `E-CTOR-002` "cannot infer type arguments ..." | same code, span and text |
| `Ok(1, 2)`, `None(1)` | `E-CTOR-001` "`Ok` takes 1 payload argument(s), got 2" | same |
| `E::A(1)`, `E::B`, `A(1)`, `B` | accepted | accepted |
| wrong variant arity | `E-ENUM-008` | same |
| `E::Nope(1)` | `E-ENUM-006` "enum `E` has no variant `Nope`" | same |
| `E::A` (payload variant as a value) | `E-ENUM-009` | same |
| `P(1)`, `P` a declared type | `E-CALL-114 unknown function P` | same |

The span is the call's own - the argument list - for `E-CALL-114`,
`E-CTOR-001`/`002` and `E-ENUM-006`/`008`, which is where pkg/sema reports them;
the analyzer's unknown-call report used the callee's span and now uses the
call's, the same correction. A variant the enum does not declare is named
(`E-ENUM-006`) rather than reported as an unknown call, and the payload lists
`decl_add_enum` already flattened are what count a variant's fields (`vowners`/
`vnames` add the unit variants, which have no payload entry).

### Interpolated f-strings: text plus checked expressions

`ast::Expr::InterpString` was one refusal arm ("an interpolated f-string", 26
corpus fixtures at `56f13d6`: 24 stage-0 accepts and 2 rejects), so a program
whose only unmodelled construct was `f"x = {x}"` was never analyzed past that
line. stage-0's `checkInterp` (pkg/sema/checker_calls.go) checks every
interpolation's expression with the ordinary expression checker, types the
whole string as `String`, and validates a format spec against the expression's
type in `checkInterpFormat`.

The analyzer walks the same shape: each part that is an expression is walked in
the enclosing scope (so an undefined name inside `{...}` is `E-TYPE-035` at the
name, exactly where stage-0 reports it), text parts are literals, and the
f-string's type is `String`. A format spec is the rule the slice does not
model - it is checked against the expression's type, including
`E-FMT-SPEC`/`E-FMT-DISPLAY` - so it refuses by name instead of ignoring the
spec, which would silently contradict the format the reader wrote.

Measured on the corpus with both sides rebuilt:

### A default parameter: validated at the call site (measured)

`fn f(x: i32 = 1)` refused as `a default parameter` (15 fixtures at
`56f13d6`). The two rules stage-0 applies are `validateParamDefaults`
(`pkg/sema/args.go`): a required parameter after a defaulted one is
`E-CALL-098` at the parameter, and a default whose type the parameter's
declared type cannot accept is `E-CALL-120` at the default. The default is
probed in a scope holding the parameters before it, because a default may name
an earlier one (`fn configure(base: i32, doubled: i32 = base * 2)`).

Where the check runs matters, and the slice now runs it where stage-0 does:
from the **call rule**, not from resolution (`pkg/sema/checker_calls.go` calls
`validateParamDefaults` when it resolves a call). A function nobody calls
reports nothing, so `fn f(x: i32 = "not an int")` alone is accepted - a
declaration-time check would look right on every corpus fixture that calls the
function and be wrong here. `pkg/harness/sema_default_param_test.go` pins that
case, the two diagnostics and the accepting shapes.

A call may also omit an argument whose parameter has a default; one that omits
a required parameter is stage-0's `E-CALL-094`, which this slice still refuses
(`a call whose argument count differs from the declaration`). A default this
slice cannot type - one naming a `const`, for instance - refuses by name
(`a default parameter value this slice cannot type`) rather than answer
nothing.

### An attributed `struct` declaration: `@annotation` modelled (measured)

`decl_add_struct` refused every struct carrying an attribute - `an attribute
`struct`` when the attribute marked it as an annotation type, `an attributed
`struct` declaration` otherwise - 24 fixtures at `5e41683` (16 stage-0 accepts,
8 rejects; the card's 19 is this arm at `adbf3f2`).

One attribute is now modelled and the rest refuse by name. `@annotation` marks
the struct as an annotation schema: it generates no code and has no diagnostic
of its own at the declaration (its schema *is* the struct's field list, which is
recorded like any struct's), so accepting it silently ignores nothing. A
`@derive` generates impls into the same file and those impls are checked like
any code, so it refuses (`a `@derive` attribute`); a decorator on a struct is
stage-0's E-DEC-SIG and refuses too (`a struct attribute other than
`@annotation``). An annotation's *use* (`@Deprecated(since: 2025)` on a
function) is validated by stage-0 against that schema (E-META-001), and is not
modelled: an attributed item still refuses at its own arm (`an attributed
function`).

### A `@derive` attribute on a struct: the three builtin derives (measured)

`decl_add_struct` refused every attributed struct, so `@derive(Debug)` on a
`struct` stopped the file at the declaration - 24 fixtures at `5e41683` carry an
attribute there, 18 of them a `@derive`.

A `@derive` is not a marker: `pkg/meta` expands it into an `impl` block per
trait and stage-0's sema checks that block as ordinary code. The generated
shape is fixed (`pkg/meta/derive.go`):

```
Debug      fn debug(self) -> String   return f"S { x: {self.x}, .. }";
Clone      fn clone(self) -> Self     return Self { x: self.x, .. };
PartialEq  fn eq(self, other: Self)   return self.x == other.x && ..;
```

so accepting a derive means asserting that code has no diagnostic. Two of the
three can be decided from the struct's field types: `Debug` interpolates every
field (a field type with no text form is E-FMT-DISPLAY) and `PartialEq`
compares every field with `==`. Only the scalar classes with a known text form
are accepted (`i32`-style integers, `bool`, `char`, `&str`, `String`); a float
is left out of `PartialEq` because its equality carries a warning this slice
does not model, and a struct, enum or container field refuses. `Clone` only
rebuilds the struct field by field at the same types, so nothing beyond the
declaration is left to decide.

Anything else refuses by name, never silently: an unknown trait or a
user-defined derive (`a `@derive` of a trait this slice does not model`), a
`Debug` field with no text form, a `PartialEq` field that cannot be compared,
named arguments on the attribute, and a decorator on a struct
(`an attributed `struct` declaration`).

### A comprehension: the clauses are walked (measured)

`ast::Expr::ComprehensionExpr` refused as `a comprehension` - 6 fixtures at
`5e41683` (3 stage-0 accepts, 3 rejects). `walk_comprehension` now checks the
form the way `checkComprehension` does (`pkg/sema/checker_calls.go`): each
clause's iterable is walked and resolved in the scope of the clauses before it,
its binding is added for that clause, the clause's filters are walked and
checked as conditions (`E-TYPE-021 comprehension filter must be bool, got i32`),
and the element expression - and a map literal's key - is walked in the
innermost scope. A domain that is typed but not iterable is `E-CALL-079` at the
iterable, with stage-0's wording.

The iterable's element type is read out of the rendered type name
(`Vec<T>`, `[T; N]`, `[T]`, and `char` for a string) by `comp_elem_ty`. A shape
this slice cannot read refuses by name
(`a comprehension over an iterable whose element type this slice cannot read`),
as does a filter it cannot type, a binding that is not a name, and a tuple
comprehension whose arity rule goes beyond one unfiltered clause over a
fixed-length array.

### A `try` expression: the operand rule (measured)

`ast::Expr::TryExpr` refused as `a `try` expression` - 2 fixtures at
`5e41683`, both stage-0 rejects. `walk_try` now walks and types the operand the
way `checker_exprs.go`'s `TryExpr` case does, and reproduces the one rule it can
decide: an operand whose type is known and is not a `Result<T, E>` is
`E-TYPE-002` at the whole `e?`, with stage-0's message
(`? operator requires a Result<T, E> value, got i32`).

The rules past that point - which enclosing `catch` clause an error type
transfers to, and whether the function's declared `Result<_, E2>` accepts that
error type - compare trait-level types this slice does not model. A `Result`
operand therefore refuses by name
(`a `?` on a Result, whose error transfer this slice cannot decide`), as does
an operand the slice cannot type.

### A `match` statement: scalar scrutinees and flat patterns (measured)

`ast::Stmt::MatchStmt` refused as `a `match` statement` - 30 fixtures at
`5e41683` (the card's 7 is this arm at `adbf3f2`).

`walk_match_stmt` checks the statement form the way `checker_exprs.go`'s
`MatchStmt` case does, as far as this slice can decide:

- the scrutinee is walked and typed; a scrutinee of a named type refuses,
  because exhaustiveness (`E-MATCH-003`) is a rule for enumerable scrutinees
  and this slice cannot enumerate one, so it cannot answer "exhaustive" for a
  match that is not;
- each arm's pattern is bound against the scrutinee - an identifier (including
  `_`, which binds nothing) or a literal; any other pattern refuses
  (`this pattern`);
- an arm that came from `if let`/`while let` sugar refuses, because the `else`
  arm of an irrefutable `if let` carries `W-LET-EXHAUST`, a warning this slice
  does not model;
- a guard is walked and must be `bool` (`E-MATCH-004 match guard must be bool,
  got i32`); a guard the slice cannot type refuses;
- the arm body block is walked in the arm's scope.

A match statement in trailing position is the block's value, so its arms cross
the declared return type: `check_match_trailing_value` reproduces the
literal-fit half of that (`E-TYPE-001`, the same rule `check_return_value`
applies to a trailing expression). That rule is what keeps
`test_match_arm_literal_out_of_range.kova` byte-identical instead of a
divergence - the arm's `9000000000` does not fit the declared `i32`.

Measured on the corpus, both sides rebuilt from the tree:

```
before   corpus=872 (stage-0 accepts 544, rejects 328)
         classification: refuse-analyzer=776, refuse-parser=23, same=73
         positives: same=44 diverge=0 refused=500
         negatives: same=29 diverge=0 refused=299
         arm `a call to a type or variant constructor`: 14 pos + 18 neg
after    corpus=872 (stage-0 accepts 544, rejects 328)
         classification: refuse-analyzer=772, refuse-parser=23, same=77
         positives: same=44 diverge=0 refused=500
         negatives: same=33 diverge=0 refused=295
         arm `a call to a type or variant constructor`: 0
```

Four fixtures moved from refused to agreeing:
`tests/acceptance/program2_user_enums_arity.kova`,
`tests/integration/test_enum_payload_arity.kova`,
`tests/integration/test_generic_ctor_ambiguous.kova` and
`tests/integration/test_recursive_enum_alias.kova`. No measurement carries a
divergence. The sweep:

```
whole-corpus MODE sema: 77 of 872 fixtures byte-identical to stage-0, 0
permitted to differ, 772 refused by the analyzer, 23 refused by the parser,
2m46.726s; every listed name still diverges
ok  github.com/kova/kova-compiler/pkg/harness 174.732s
```

`pkg/harness/sema_constructor_test.go` pins the table: six programs compared
byte for byte against stage-0, one per shape, each held to the codes it is the
evidence for so an agreeing-but-empty pair cannot pass.

### A struct literal: fields against the declaration (measured)

`ast::Expr::StructLit` was refused as `a struct literal`, the arm 39 fixtures
carried at `8041734` (22 stage-0 accepts, 17 rejects). It is now checked the
way `pkg/sema/checker_calls.go`'s `checkStructLit` checks it: the type path is
resolved against this file's declarations, every named field must exist on the
struct (`E-CALL-095 no field x on S`), may be given once (`E-ARCH-FIELD`), its
value is walked and compared with the declared field type (the annotated
literal-fit rule, `E-TYPE-001`, and the assignment verdict, `E-CALL-110`), and
a field the literal omits is `E-ARCH-MISSING` - this slice refuses a field with
a default, so every omitted field here is required. A duplicate or unknown
field suppresses the missing-field filling exactly as stage-0 does (one
mistake, one diagnostic).

The same `ast.StructLit` node is how the parser spells a struct-variant
literal (`Shape::Rect { w: 1 }`), so that half is checked too, against the
payload fields `Decls` already records: `E-ENUM-014` for an unknown field,
`E-ENUM-015` for a repeated one, `E-ENUM-016` for an omitted one, and the same
value check per field.

Everything the rule cannot decide refuses by name rather than resolving to a
plausible type: a module-qualified literal path, `Self`, a variant this slice
cannot see, a type-argument list, a struct the file does not declare, and a
field value whose type the slice cannot see.

Measured on the corpus, both sides rebuilt from the tree:

```
before   corpus=872 (stage-0 accepts 544, rejects 328)
         classification: refuse-analyzer=778, refuse-parser=23, same=71
         positives: same=42 diverge=0 refused=502
         negatives: same=29 diverge=0 refused=299
         arm `a struct literal`: 22 pos + 17 neg = 39
after    corpus=872 (stage-0 accepts 544, rejects 328)
         classification: refuse-analyzer=775, refuse-parser=23, same=74
         positives: same=42 diverge=0 refused=502
         negatives: same=32 diverge=0 refused=296
         arm `a struct literal`: 0
```

`diverge` stays 0 on both halves: no fixture that was compared got worse. The
39 fixtures stop at these arms instead - 8 at a field access, 6 at a return
value the slice cannot see, 4 at an interpolated f-string, 4 at a reference
expression, 3 at a `match` statement, 3 at a pattern, 2 at an assignment to a
place other than a name, 2 at a module-qualified literal, 1 each at a
byte-string literal, an unmeasured call argument, a closure and a `Self`
literal - and 3 now agree with stage-0 byte for byte: the three
`test_enum_struct_variant_{duplicate,missing,unknown}_field.kova` fixtures,
each of which is a payload declaration plus one variant literal and nothing
else the slice cannot see.

before   classification: refuse-analyzer=778, refuse-parser=23, same=71
         positives: same=42 diverge=0 refused=502
         negatives: same=29 diverge=0 refused=299
         arm `a field access`: 4 pos + 1 neg = 5
after    classification: refuse-analyzer=777, refuse-parser=23, same=72
         positives: same=43 diverge=0 refused=501
         negatives: same=29 diverge=0 refused=299
         arm `a field access`: 0
```

The arm is gone, one fixture agrees (`tests/integration/test_shared_module_diamond/shared.kova`,
whose `p.x + p.y` now reaches the return boundary as an `i32`), and `diverge`
stays 0. The other four stop at these arms: 3 at "a `use` path that is not
rooted at `std`" (the diamond's importers) and 1 at a struct literal.

         arm `a default parameter`: 9 pos + 6 neg = 15
after    corpus=872 (stage-0 accepts 544, rejects 328)
         classification: refuse-analyzer=771, refuse-parser=23, same=78
         positives: same=47 diverge=0 refused=497
         negatives: same=31 diverge=0 refused=297
         arm `a default parameter`: 0
```

Five fixtures now agree byte for byte:
`tests/acceptance/ergonomics_keyword_args/server.kova`,
`tests/integration/keyword_args/config.kova`,
`keyword_args_bad_default.kova` (`E-CALL-120`),
`keyword_args_required_after_default.kova` (`E-CALL-098`) and
`keyword_args_zero_defaults/cfg.kova`. The other ten stop at another
unmodelled arm: named arguments (3), f-strings (3), a qualified call (1), an
`impl` block (1), a missing required argument at a call (1) and one default
value this slice cannot type (1). `diverge` stays 0.

         classification: refuse-analyzer=781, refuse-parser=17, same=74
         positives: same=45 diverge=0 refused=499
         negatives: same=29 diverge=0 refused=299
         arm `an attribute `struct`` / `an attributed `struct` declaration`: 24

         classification: refuse-analyzer=781, refuse-parser=17, same=74
         positives: same=45 diverge=0 refused=499
         negatives: same=29 diverge=0 refused=299
         struct-attribute arm: 24 (18 of them `@derive`)

         classification: refuse-analyzer=781, refuse-parser=17, same=74
         positives: same=45 diverge=0 refused=499
         negatives: same=29 diverge=0 refused=299
         arm `a `try` expression`: 2 neg
after    corpus=872 (stage-0 accepts 544, rejects 328)
         classification: refuse-analyzer=781, refuse-parser=17, same=74
         positives: same=45 diverge=0 refused=499
         negatives: same=29 diverge=0 refused=299
         arm `an attribute `struct`` / `an attributed `struct` declaration`: 0
```

`same` does **not** increase, and the reason is measurable rather than a guess:
every one of the 24 fixtures reaches another production this slice does not
model, so none can become byte-identical from this change alone. The 24 stop at
`an attributed function` (5: the annotation fixtures, whose `@Deprecated(..) fn`
is next), `a `@derive` attribute` (18) and `a struct attribute other than
`@annotation`` (1, the decorator). The totals are otherwise unchanged, and
`diverge` stays 0.

`pkg/harness/sema_attributed_struct_test.go` pins both halves: an annotation
declaration whose file stage-0 accepts produces the empty body on both sides,
and a `@derive` struct and a decorated one each refuse with exit 2, no block on
stdout, and the arm named in stderr.

         struct-attribute arm: 6 (5 `@annotation` structs, 1 decorator)
```

Of the 18 derive fixtures, 5 are accepted at the declaration and stop at the
next unmodelled production (`a struct literal`) and 13 refuse by name. `same`
does **not** increase, and the reason is measurable: every accepted fixture
goes on to a struct literal, a field access or a method call, so none can
become byte-identical from this change alone. `diverge` stays 0 on both
halves.

`pkg/harness/sema_derive_test.go` pins both halves: a struct deriving
`Debug, Clone, PartialEq` over scalar fields is stage-0's empty body on both
sides, and an unknown derive, a `Debug` struct field, a `PartialEq` float field
and a decorator each refuse with exit 2, no block on stdout, and the arm named
in stderr.

         classification: refuse-analyzer=781, refuse-parser=17, same=74
         positives: same=45 diverge=0 refused=499
         negatives: same=29 diverge=0 refused=299
         arm `a comprehension`: 3 pos + 3 neg = 6

### An attribute on a function: decided, never ignored (measured)

`walk_fn` refused every attributed function (`an attributed function`, 10
fixtures: 5 stage-0 accepts, 5 rejects). An attribute is not one construct:
pkg/sema/decorators.go decides each one in order - a builtin attribute
(pkg/meta.IsBuiltinAttr), an `@annotation` type's name and a macro's name are
not decorators; a namespaced name is one only when it resolves to an impl
method; anything else is a decorator, and a decorator that resolves to no
function is `E-DEC-UNKNOWN`.

The slice decides the last case and refuses the rest by name. `@nope` on a
function is reproduced byte for byte from `ast::EDecUnknown` at the attribute's
span, because the message names nothing the slice cannot see. A builtin
attribute (`@func_macro`, `@inline`, ...) refuses as `a builtin attribute`, a
resolved decorator (`@twice`, `@selfdec`) as `a decorator application` - the
E-DEC-ARG, E-DEC-SIG and E-DEC-CYCLE rules behind it are not modelled - and a
namespaced one as `a namespaced attribute`. The `@annotation`/macro guard is
deliberate: an unknown name whose file declares a macro or an `@annotation` type
refuses (`an annotation or macro attribute`) instead of printing an
E-DEC-UNKNOWN stage-0 would not.

```
before   corpus=872 (stage-0 accepts 544, rejects 328)
         classification: refuse-analyzer=781, refuse-parser=17, same=74
         positives: same=45 diverge=0 refused=499
         negatives: same=29 diverge=0 refused=299
         arm `an attributed function`: 5 pos + 5 neg = 10
after    corpus=872 (stage-0 accepts 544, rejects 328)
         classification: refuse-analyzer=780, refuse-parser=17, same=75
         positives: same=45 diverge=0 refused=499
         negatives: same=30 diverge=0 refused=298
         arm `a comprehension`: 0
```

One fixture now agrees byte for byte:
`tests/integration/test_comprehension_not_iterable.kova`, whose
`[x for x in 5]` is exactly the E-CALL-079 line above. The other five stop at
`an array literal` - every comprehension in the corpus iterates `[1, 2, 3]`,
which is its own arm - so `test_comprehension_filter_not_bool.kova` and
`test_comprehension_tuple_filtered.kova` cannot reach their filter rules
until array literals are modelled. That is the reason `same` rises by one
rather than by more. `diverge` stays 0.

`pkg/harness/sema_comprehension_test.go` pins the accepting shapes (over a
string, with and without a filter), the non-iterable domain and the non-bool
filter, byte for byte against stage-0.

         arm `a `try` expression`: 0
```

`same` does **not** increase, and the reason is measured: both fixtures go on
to a call to a type or variant constructor (`Ok(10)?` and `return Ok(v)`), so
neither can become byte-identical from this change alone - the `E-TYPE-002` line
they now produce is discarded when the file refuses later. `diverge` stays 0.

`pkg/harness/sema_try_test.go` pins the decidable case byte for byte against
stage-0 (an `i32` operand), including the span that ends at the next token.

         classification: refuse-analyzer=781, refuse-parser=17, same=74
         positives: same=45 diverge=0 refused=499
         negatives: same=29 diverge=0 refused=299
         arm `a `match` statement`: 30
after    corpus=872 (stage-0 accepts 544, rejects 328)
         classification: refuse-analyzer=777, refuse-parser=17, same=78
         positives: same=48 diverge=0 refused=496
         negatives: same=30 diverge=0 refused=298
         arm `a `match` statement`: 0
```

Four fixtures now agree byte for byte:
`test_match_nonexhaustive_int.kova`, `test_match_nonexhaustive_bool.kova`,
`test_match_nonexhaustive_stmt.kova` and
`test_match_arm_literal_out_of_range.kova`. The other 26 stop at these arms:
19 at `a `match` whose exhaustiveness this slice cannot decide` (an enum,
`Option`, `Result` or `if let` scrutinee), 2 at `this pattern`, 1 each at a
field access, `if let`/`while let` sugar, an f-string, a closure and a
constructor call. `diverge` stays 0.

`pkg/harness/sema_match_stmt_test.go` pins the accepting shapes, the guard
diagnostic and both refusals.

The sweep:

```
whole-corpus MODE sema: 74 of 872 fixtures byte-identical to stage-0, 0
permitted to differ, 775 refused by the analyzer, 23 refused by the parser
ok  github.com/kova/kova-compiler/pkg/harness
```

         arm `an interpolated f-string`: 24 pos + 2 neg
after    corpus=872 (stage-0 accepts 544, rejects 328)
         classification: refuse-analyzer=764, refuse-parser=23, same=85
         positives: same=56 diverge=0 refused=488
         negatives: same=29 diverge=0 refused=299
         arm `an interpolated f-string`: 0
         arm `an f-string format spec`: 5 pos + 1 neg
```

Twelve fixtures moved from refused to agreeing:
`tests/integration/e2e_io_eof.kova`, `e2e_io_read_all.kova`,
`e2e_io_stdout.kova`, `e2e_nested_std_module.kova`,
`nova_nested/greeter.kova`, `test_module_import_io.kova`,
`test_panic_formatted.kova`, `test_ref_assignment_keeps_source.kova`,
`test_std_fs.kova`, `test_std_negative.kova`, `test_std_string.kova` and
`test_string_escapes.kova`. No measurement carries a divergence: the two
negative fixtures of the old arm stay refused, one now at the format-spec arm
and one at `a call through a qualified name or a type-argument list`.

whole-corpus MODE sema: 72 of 872 fixtures byte-identical to stage-0, 0
permitted to differ, 777 refused by the analyzer, 23 refused by the parser,
2m27.72s; every listed name still diverges
--- PASS: TestSemaParityWholeCorpus (153.92s)
```

`pkg/harness/sema_field_test.go` pins both directions: a struct field read by
value and through a reference analyzes clean on both sides, and a field the
struct does not declare refuses with the arm named and no block on stdout.

### An `extern` declaration: the signature is modelled (measured)

`walk_fn` refused every `extern "C" fn ...;` with `an extern declaration`. stage-0
does not: the resolver registers the declaration like any other function, and
`checkFunction` returns as soon as `Decl.Body` is nil, so nothing is checked
beyond the signature it resolved (`pkg/sema/checker.go`).

A bodyless `extern` is now accepted. Its parameters and return type are the ones
`collect_fns` already resolved for every `FnDecl` (refusing by name the shapes it
cannot), a call to it is an ordinary call compared against those parameters, and
an `extern` declaration *with* a body refuses as `an extern declaration with a
body` - stage-0 checks that body as an ordinary function body, and the slice does
not model the pair yet. An attributed, generic or where-claused function refuses
as before.

### A `dyn` type: the trait object is resolved (measured)

`resolve_type` refused every `dyn` spelling with `a `dyn` type`. stage-0 resolves
`dyn Trait` by the trait's **last** path segment, program-wide, renders it
`dyn Trait`, and reports E-TYPE-038 `unknown trait %s for dyn` at the type when
the name is no trait (`pkg/sema/checker_types.go`, `pkg/sema/types.go`).

`resolve_dyn_type` now resolves the two spellings this slice can see: an
unqualified `dyn Trait` whose trait the file declares (`Decls.trnames`), and a
module-qualified `dyn module::Trait` looked up in that module's file (`dk_trait`).
Both become a named `Ty` (`dyn Trait`), so `dyn T` against `dyn T` assigns and a
concrete type against a trait object stays a measured refusal (`assign_verdict`
returns -1 for a named pair) instead of a wrong `cannot assign` line.

What still refuses, by name: `a `dyn` type that names no trait this slice can
see` - a trait imported with `use` is not visible where declaration types are
resolved, and printing E-TYPE-038 for it would be a divergence on a program
stage-0 accepts; `a `dyn` type with type arguments` (a function trait);
`a `dyn` type without a trait name`; and a qualified spelling whose module
declares no such trait. Object safety (E-TRAIT-OBJECT) and associated types
(E-ASSOC-OBJECT) are unreachable through a trait this slice accepted, because a
generic trait method and an associated type in a trait are refused at the
declaration.

### A trait `impl` block: validated against the trait's declaration (measured)

`walk_impl` refused every `impl Trait for T` with `an `impl` block for a trait` -
24 fixtures at this tree. stage-0 resolves the trait by its last path segment,
resolves the owner type, and validates the block against the trait: a declared
method the impl omits is E-TRAIT-METHOD, an impl method whose signature differs
is E-TRAIT-IMPL, and a second impl of one trait for one type is E-NAME-002
(`pkg/sema/checker_traitimpl.go`, `pkg/sema/resolver.go`).

The slice now resolves a trait the file declares (`Decls.trnames`), walks the
methods with `self` bound to the owner exactly as for an inherent impl, and
checks each one against the trait's recorded declaration (`tmowner`/`tmname`/
`tmpstart`/`tmpcount`/`tmret` beside `tftype`): every declared method is
implemented, and its non-self parameter count, parameter types and return type
match. Anything it cannot answer exactly refuses by name instead of printing an
approximation:

* `an `impl` that does not implement every method the trait declares`
  (stage-0: E-TRAIT-METHOD),
* `an impl method whose parameter type differs from the trait's` /
  `... whose return type differs from the trait's` /
  `... with more/fewer parameters than the trait declares` (E-TRAIT-IMPL),
* `a duplicate `impl` block` (E-NAME-002), detected by short name of the trait
  and of the owner type; two impls in *different module files* are not compared,
  which is the one gap this rule leaves,
* `an `impl` block for a trait this file does not declare` and
  `an `impl` block for a generic trait` for an imported, standard-library or
  parameterised trait, whose methods the slice cannot resolve against a
  declaration it does not hold.

An extra method is accepted, exactly as stage-0 accepts it: it is an
inherent-style method of the owner and never a vtable slot.

### A macro definition: accepted, because sema never sees it (measured)

`ast::Item::MacroDef` was a blanket refusal - eight fixtures at this tree, all
accepted by stage-0. stage-0 registers a declarative macro in `pkg/meta`'s macro
table before its analyzer runs, and the analyzer never looks at the definition:
the body is a token tree, not typed expressions, so there is no semantic rule to
check and nothing to refuse.

The definition is accepted now. The **call** stays refused (`a macro call`),
because expansion happens before stage-0's analyzer sees the program while this
driver reads the unexpanded AST, where `name!(..)` is a `MacroCallExpr`.

### A generic function: the declaration is a template (measured)

`walk_fn` refused every declaration with generic parameters (`a generic
function`) - nine fixtures at this tree, six accepted and three rejected by
stage-0. stage-0 registers the declaration and delays the body: `checkFunction`
returns for `IsGeneric`, and each instantiation is checked at its call site.

Two things changed. `collect_fns` resolves a declaration's type parameters
through its own signature (`generic_type_names` gives `T` for `fn id[T](x: T)`,
so `x: T` is a known type instead of an unknown name), and `walk_fn` accepts a
declaration whose generic parameters are plain type parameters **without walking
its body** - stage-0 emits nothing from a generic body at the declaration, so
walking it could only produce diagnostics stage-0 never prints. That is pinned
by an accepting program whose generic body reads an undefined name and which
both sides accept (`pkg/harness/sema_generic_fn_test.go`).

What refuses by name: `a generic parameter with a bound`, `... with a default`,
`a const generic parameter` (`comptime N: i32` / `const N: i32`, whose rules -
E-CONST-TYPE for a non-integer type, E-CONST-EVAL for an argument no call can
supply, E-TYPE-042 for a false where predicate - are not modelled), an
infer-only or variadic parameter, a where clause, and `a call to a generic
function` (monomorphization substitutes the parameters and infers the const
arguments before comparing them; this slice does neither, so a comparison would
either invent a mismatch against an unsubstituted `T` or miss one).

### A const generic parameter: the declaration is modelled (measured)

Declarations with generic parameters all refused as `a generic function` - nine
fixtures at this tree, every one of them carrying `comptime N: i32` or
`const N: i32`. A const generic parameter is a compile-time *value* parameter,
and stage-0 registers the declaration while checking its body only per
instantiation (`checkFunction` returns for `IsGeneric`), so the declaration is
what a slice can decide.

`walk_generic_params` now accepts an integer-typed const parameter with no
bound and no default, and the body of such a declaration is **not** walked,
because stage-0 emits nothing from a generic body at the declaration. It refuses
by name: a non-integer value type (`a const generic parameter that is not an
integer` - stage-0's E-CONST-TYPE appears only once the function is
instantiated), a default, a bound, an infer-only or variadic parameter, and a
where clause. A type parameter still refuses as `a generic function`: that
declaration is a template whose body stage-0 checks per instantiation, which is
a separate landing. `a call to a generic function` refuses too - the call site
infers const arguments and substitutes type parameters, and this slice does
neither, so comparing an argument with the unsubstituted parameter type would
invent diagnostics or miss them (stage-0's E-CONST-EVAL).

### A `for` statement: iterable walked, pattern bound, body walked (measured)

`ast::Stmt::ForStmt` was a blanket refusal - seven fixtures at this tree. The
statement is now walked the way stage-0 walks it: the iterable as an ordinary
expression, the loop pattern bound into a body scope, and the body with that
scope. A `for` over an iterable the slice can name is therefore accepted exactly
when stage-0 accepts it (the pinned program iterates a `&str` parameter and only
reads the loop variable).

The **element type is deliberately not invented**. An integer range yields the
bound's type, a `Vec[T]` yields `T` and a `String` yields `char`, and this slice
has no structured type for a container, so the pattern binds as an unknown; a
later rule then refuses on the unknown instead of printing a diagnostic stage-0
would not. Labeled loops refuse by name, and the iterable and the pattern keep
their own arms (`a range expression`, `a wildcard binding`, ...), so the next
missing production is named where it is missing.

Measured with `scripts/sema-corpus.py`, both sides rebuilt from the tree:

```
before  classification: refuse-analyzer=776, refuse-parser=23, same=73
        positives: same=44 diverge=0 refused=500
        negatives: same=29 diverge=0 refused=299
after   classification: refuse-analyzer=776, refuse-parser=23, same=73
        positives: same=44 diverge=0 refused=500
        negatives: same=29 diverge=0 refused=299
```

The `an extern declaration` row goes from six fixtures to none, and `same` does
**not** move: each of the six stops at its next construct instead, which is the
honest reading of this landing rather than a rise. The six and where they stop:

| fixture | now refuses at |
| --- | --- |
| `test_assign_target_not_place.kova` | an annotated binding whose initialiser type the slice cannot see |
| `test_char_cast_width.kova` | a cast |
| `test_extern_libc.kova` | a cast |
| `test_private_module_helpers.kova` | an assignment to a place other than a name |
| `test_raw_ptr_memory.kova` | a cast |
| `test_runtime_bytes_in_kova.kova` | a cast |

Self-sema over `compiler/` does not advance either, and for a reason outside this
arm: `analyze_items` runs `collect_decls` and `check_decl_types` over every
declaration before the first `FnDecl` is walked, and `compiler/sema.kova` stops
there at `a `struct` field whose type stores a declared type inline`. A minimal
program holding one `extern "C" fn f(x: i32) -> i32;` is the direct measurement
of this arm: it refused before and is accepted now, so the `extern` row is gone
from the path as soon as the declaration pass ahead of it is modelled.

`pkg/harness/sema_extern_test.go` pins both shapes: a bodyless declaration with
a call to it (byte-identical to stage-0, an empty body) and the refusal for a
declaration with a body.

whole-corpus MODE sema: 78 of 872 fixtures byte-identical to stage-0, 0
permitted to differ, 771 refused by the analyzer, 23 refused by the parser
ok  github.com/kova/kova-compiler/pkg/harness
```

before  classification: refuse-analyzer=781, refuse-parser=17, same=74
        positives: same=45 diverge=0 refused=499
        negatives: same=29 diverge=0 refused=299
after   classification: refuse-analyzer=781, refuse-parser=17, same=74
        positives: same=45 diverge=0 refused=499
        negatives: same=29 diverge=0 refused=299
```

The `a `dyn` type` row goes from nine fixtures to none, and `same` does **not**
move: eight of the nine stop at the next unmodelled construct (`an `impl` block
for a trait`, the arm the trait declaration slice leaves) and the ninth,
`test_dyn_trait_xmod/main.kova`, stops at the imported-trait spelling above.
`test_dyn_unknown_trait.kova` is the one negative fixture in the group; it is
refused, never silently accepted. The nine are
`test_assign_dyn_trait`, `test_call_arg_composite_ok`,
`test_dyn_trait_ref_mut_self`, `test_dyn_trait_ref_param`, `test_dyn_trait_xmod`,
`test_dyn_unknown_trait`, `test_if_value_dyn_trait`, `test_match_arm_trait_object`
and `test_trait_param_dispatch`.

`pkg/harness/sema_dyn_test.go` pins the accepting program (a `dyn` parameter, a
`&dyn` parameter and a `dyn` struct field, byte-identical to stage-0) and the
refusal for `dyn Nope`, which stage-0 rejects with E-TYPE-038.

permitted to differ, 781 refused by the analyzer, 17 refused by the parser
ok  github.com/kova/kova-compiler/pkg/harness
```

The `an `impl` block for a trait` row goes from 24 fixtures to none, and `same`
does **not** move: of the 24, 11 stop next at `a field access`, 6 at the
undeclared-trait arm above, 3 at the generic-trait one, and one each at a
duplicate impl, an interpolated f-string, a return-type mismatch and a missing
method. Every one of those is a later construct, so this landing removes an arm
without turning a fixture into agreement - recorded here rather than claimed as
a rise.

`pkg/harness/sema_trait_impl_test.go` pins the accepting program (a trait with a
value and a reference receiver, implemented with matching signatures) and four
refusals whose stage-0 blocks carry the diagnostic behind them: a missing method,
a wrong return type, a duplicate impl and an undeclared trait.

permitted to differ, 781 refused by the analyzer, 17 refused by the parser
ok  github.com/kova/kova-compiler/pkg/harness
```

before  classification: refuse-analyzer=781, refuse-parser=17, same=74
        positives: same=45 diverge=0 refused=499
        negatives: same=29 diverge=0 refused=299
after   classification: refuse-analyzer=780, refuse-parser=17, same=75
        positives: same=46 diverge=0 refused=498
        negatives: same=29 diverge=0 refused=299
```

The `a macro definition` row goes from eight fixtures to none, and one of the
eight becomes **byte-identical**: `tests/integration/user_macro_xmod/macros.kova`
is a macro-definition file with no call. The other seven
(`test_macro_arithmetic`, `test_macro_basic`, `test_macro_hygiene`,
`test_macro_hygiene_shadow`, `test_macro_repetition`,
`test_macro_repetition_array` and `user_macro_xmod/main.kova`) now stop at
`a macro call`, which is the next arm rather than a statement about this one.

`pkg/harness/sema_macro_test.go` pins both halves: a definition with no call is
byte-identical to stage-0, and a definition with a call is refused at the call.

whole-corpus MODE sema: 75 of 872 fixtures byte-identical to stage-0, 0
permitted to differ, 780 refused by the analyzer, 17 refused by the parser
ok  github.com/kova/kova-compiler/pkg/harness
```

permitted to differ, 781 refused by the analyzer, 17 refused by the parser
ok  github.com/kova/kova-compiler/pkg/harness
```

The `a generic function` row goes from nine fixtures to none, and `same` does
**not** move, for a reason worth stating: all nine carry const/comptime
parameters, so each lands in one of the new arms (8 `a const generic parameter`,
1 `a generic parameter with a default`) and each of their call sites also uses
an explicit type-argument list or needs const inference. The change also lets
several files that used to stop at `a type name that names no declaration in the
file` - a `T` in a signature - advance to the arm behind it: 4 to `a where
clause`, 3 to a type-argument-list call, 2 to `a const generic parameter`, 2 to
`a call to a generic function`, 2 to `a generic parameter with a bound`, and one
each to `a `match` statement`, `an `impl` block for a trait` and `a call with a
named argument`. No fixture that agreed before refuses now: `same` is unchanged
and the whole-corpus sweep passes.

The `a generic function` row goes from nine fixtures to none, and `same` does
**not** move: the nine land in the arms behind it - 3 at a type-argument-list
call, 2 at a where clause, and one each at a generic-parameter default, a call to
a generic function, a non-integer const type and a `for` loop. `diverge` stays 0,
and no fixture that agreed before refuses now.

`pkg/harness/sema_const_generic_test.go` pins the accepting declaration (with a
body both sides must ignore) and the three refusals - a non-integer const type, a
default, and a call that needs const inference, the last against stage-0's
E-CONST-EVAL.

         arm `an attributed function`: 0
```

Nine of the ten move to `a builtin attribute` (6), `a decorator application`
(2) and `a namespaced attribute` (1); the tenth, `test_decorator_unknown.kova`,
now agrees with stage-0 - the one case the slice can decide, and the `same`
74 -> 75. `diverge` stays 0. `pkg/harness/sema_attr_test.go` pins both
directions: the E-DEC-UNKNOWN line equal to stage-0's, and `@inline` refused by
name.

```
whole-corpus MODE sema: 75 of 872 fixtures byte-identical to stage-0, 0
permitted to differ, 780 refused by the analyzer, 17 refused by the parser,
2m52.406s; every listed name still diverges
ok  github.com/kova/kova-compiler/pkg/harness 179.896s
```

whole-corpus MODE sema: 78 of 872 fixtures byte-identical to stage-0, 0
permitted to differ, 777 refused by the analyzer, 17 refused by the parser
ok  github.com/kova/kova-compiler/pkg/harness
```

The `a `for` loop` row goes from seven fixtures to none, and `same` does **not**
move: five of the seven iterate a range (`a range expression`) and two iterate a
`.chars()` method call (`a method call`), both arms of their own. `diverge` stays
0, and no fixture that agreed before refuses now.

`pkg/harness/sema_for_test.go` pins the accepting program and the two refusals
that replaced the statement arm.

### A call to a generic function: inference from the argument types (measured)

`walk_fn` refused every generic function (`a generic function`, 9 fixtures) and
`collect_fns` resolved parameters with an empty generic list, so a parameter
written as `T` refused one step earlier (`a type name that names no declaration
in the file`, 31 fixtures). Both are modelled now:

- a function's type parameters are checked and recorded (`fn_generic_names`:
  bounds, defaults, comptime, infer-only and variadic parameters each keep a
  named refusal), and each is bound in the body's scope as an opaque named type,
  so `x: T` resolves to `T`;
- a return type that mentions a parameter is bound as `#ret` - a name no source
  identifier can spell, the same idiom the closure bindings use - and
  `check_return_value` accepts only a value of exactly that type, refusing
  anything else instead of printing a message with an unsubstituted `T`;
- a call to a generic function infers each parameter written as a bare `T` from
  the argument's type, refuses when one parameter receives two different types,
  and refuses when a parameter is not determined at all. It then substitutes
  into the parameter and return types, so arity, assignability and the call's
  value type are checked as for a plain function;
- an explicit turbofish (`id[i32](1)`) still refuses, as `a call through a
  qualified name or a type-argument list`.

Inference is exact-match on purpose. stage-0's `unifyTypes` binds a
`TypeTypeParam` only where the parameter *is* that parameter (it descends into
references, pointers, arrays, slices, tuples, struct fields and function types,
but not into `Vec`/`Option`/`Result`). A parameter nested in `Vec[T]` therefore
refuses here (`a generic argument this slice cannot infer`) rather than being
inferred: stage-0's own inference does not descend into `Vec` either, but it
would for `&T`, where refusing is the honest answer instead of printing an
E-CALL-080 stage-0 would not print.

Measured with both sides rebuilt:

### A `use` glob

The goal asked for glob *expansion* - "every public item of the module is
bound". The tree does not do that: `pkg/sema/use_tree.go`'s `bindUse` reports
`E-USE-GLOB` and binds nothing (`prds/p2-01`: "glob imports are not enabled in
this version"), and `tests/integration/use_tree_glob` is a negative fixture.
Expanding the glob would be a silent accept of a program stage-0 rejects, which
this contract forbids, so the analyzer reproduces stage-0's line instead - for
the corpus fixture and for a standalone `use std::io::*;`, byte for byte:

```
@@FILE tests/integration/use_tree_glob/main.kova
@DIAG
d error E-USE-GLOB 3:5-3:10@16-21 "glob import `utils::*` is not enabled; name the imported items explicitly"
@@END
```

The message names the member as written (no inherited group prefix) and the
span is the use path's, both read from `bindUse` rather than invented.

After a glob stage-0 binds nothing, but its checker still resolves some names
through a nova-wide short-name fallback this slice does not model. A name that
appears after a rejected glob is therefore refused (`a name after a rejected
`use` glob`) rather than answered - a wrong answer there would be a divergence
dressed as a rule.

Measured, both sides rebuilt:

### An `if` expression

`if` in value position was a blanket refusal in `walk_expr`, and `ty_of_expr`
had no arm for it at all, so a program as ordinary as
`let x: i32 = if c { 1 } else { 2 }` stopped at its first if.

The slice now models it as the statement form plus a result type:

* the condition is walked, and checked with stage-0's own rule: its type must
  be `bool`, and a non-bool one is `E-TYPE-021` at the condition's span -
  `if condition must be bool, got i32`. A condition whose type the slice
  cannot see refuses rather than being assumed bool.
* both branches are walked as blocks in their own scope (the `if` statement's
  rule); `if_expr_ty` joins the branches' trailing values with stage-0's
  arm-result join when both are one type this slice can render, and refuses
  (`an `if` expression whose branch types the slice cannot join`) when the
  join is not decidable - a mismatch is stage-0's `E-TYPE-023`, which this slice
  does not reproduce.
* an `else`-less `if` refuses by name (`an `if` expression without an `else``).
  stage-0 types it as `()` and only rejects it where the value is consumed
  (`cannot assign () to i32` for an annotated binding), but the slice cannot
  tell a consumed value from a discarded one at the expression, and `()` is a
  pair its assignment matrix accepts - so refusing is the only outcome that
  cannot become a silent accept.

Measured with `scripts/sema-corpus.py`, both sides rebuilt:

### A macro function's signature: the meta types are in scope (measured)

`collect_fns` resolved every parameter type with an empty scope, so a macro
function's `input: DeriveInput` refused as `a type name that names no
declaration in the file`.  Inside a macro function stage-0 has the compiler's
meta types in scope (`pkg/meta/tokentree.go`: `TokenStream`, `Token`,
`DeriveInput`, `DeriveField`, `DeriveVariant`, `MacroContext`), so they are
threaded through the generic-name list - "a name in scope that is not a
declaration of this file" - whenever the function carries a macro marker.

**Which body is checked.** The card calls this "a macro body", but the two
constructs are different: an `ast::Item::MacroDef`'s body is a token tree, not
typed expressions (the section above records that stage-0 registers the macro
and the analyzer never sees it), while the body stage-0 *does* check is the one
of an attributed `@proc_macro`/`@derive_macro` function.  Walking that body
needs the attribute rules first - this slice still refuses `an attributed
function` - so this landing is the signature half: the meta types resolve, and
the refusal is the attribute rather than a name that declares nothing.

The six fixtures that move are the macro library files:
`user_derive/macros.kova`, `user_derive_priv/macros.kova`,
`user_derive_struct_xmod/macros.kova`, `user_derive_xmod/macros.kova`,
`test_attr_macro.kova` and `test_attr_macro_pass.kova`, all accepted by stage-0
and all still refused here at the attribute.  The classification is unchanged:

### Container type arguments: `Ty` carries what `Vec[i32]` means

`Ty` was a rendered name plus a class, so `Vec[i32]` was only the string
`Vec<i32>`: a rule that needed the element type had to slice it back out of the
name (the array/slice prefix tests) or give up (every container method). It now
carries `args` (the rendered argument types) and `argcls` (their classes), and
so does every binding in `Scope` - a `let` that dropped them would put every
downstream rule back where it was.

What reads them: `ty_deref`/`ty_indexable`/`index_ty` (an array or slice index
is the element type, and a reference keeps its inner container's arguments),
`is_container` with `method_result` (the simple Vec, Option, HashMap and Set
methods stage-0 declares), and `resolve_type`, which fills them for a
container, array, slice, reference, pointer and tuple.

### The tuple return boundary: the written type, checked member by member

The declared-return boundary carried one scalar id (`sn_ret_*`), so a tuple type
in return position was `a declared return type the slice cannot resolve`, and
every body behind it refused. The boundary now carries the written type
(`Vec[ast::Type]`) instead of only its id: `ret_id` still decides the scalar
cases exactly as before, and a tuple is compared member by member. A tuple
literal is checked element-wise against the declared members with the same
assignability matrix an annotation uses (a pair it has not measured refuses by
name); any other value is compared as one type. A mismatch prints stage-0's
`E-TYPE-015` with both whole tuple types rendered, e.g. `cannot return
(bool, i32) from a function declared to return (i32, bool)`.

Measured on the corpus, both sides rebuilt from this tree:

### Tuple field access: `t.0` resolves to its member

The expression walker refused `ast::Expr::TupleFieldExpr` outright, so a
program that read a tuple member was never analysed past it - the arm held 5
fixtures at `96be078` (1 stage-0 accepts, 4 rejects). The rule is stage-0's
`TupleFieldExpr` case (`pkg/sema/checker_exprs.go`): dereference the receiver,
answer the member for an index inside the tuple, and report `E-TYPE-028 tuple
index out of range` or `E-TYPE-030 type X is not a tuple, so it has no field N`
at the access itself.

The tuple's members are read from its rendered type name - the only structure
this slice carries for a tuple - by splitting at top-level commas with bracket
depth, so a comma inside a nested type does not end a member, and
`ty_from_rendered` gives a member back its class.

Measured on the corpus, both sides rebuilt:

### A struct literal through a `type` alias: not a struct (measured)

The card that prompted this asked for a struct literal written through an alias
to be checked against the struct's fields, on the assumption that an alias
"names a type the analyzer already resolves in type position". Measured against
stage-0, that holds for a `use`-imported name and **not** for a `type` alias:
at a construction site stage-0's `lookupNamedType` returns the alias's own
`NamedType`, whose kind is not a struct, so `type T = P; T { x: 1 }` reports

```
d error E-CALL-002 9:13-9:17@74-78 "T is not a struct"
```

and returns a unit literal without reading the fields - even though `P` is a
struct and `T` is accepted everywhere a type is expected. `walk_struct_lit`
now reproduces that line (at the literal's path span) instead of refusing the
file, which would have been a smaller answer than the one stage-0 gives.

The spelling the card names - `use m::Thing; let t = Thing { .. }` - is a
different binding: the import resolves to the struct's own `NamedType`, so the
literal *is* checked. It is reached only once sibling-module `use` paths
resolve, which is card #189's rule and not in this branch; this slice still
refuses at the `use` itself.

Measured on the corpus, both sides rebuilt from the tree (the baseline in a
detached worktree at the same commit):

```
before   corpus=872 (stage-0 accepts 544, rejects 328)
         classification: refuse-analyzer=730, refuse-parser=17, same=125
         positives: same=80 diverge=0 refused=464
         negatives: same=45 diverge=0 refused=283
after    corpus=872 (stage-0 accepts 544, rejects 328)
         classification: refuse-analyzer=728, refuse-parser=17, same=127
         positives: same=82 diverge=0 refused=462
         negatives: same=45 diverge=0 refused=283
```

The two new agreements are `tests/integration/test_generic_fn_basic.kova` and
`tests/integration/test_generic_two_instances.kova`. The arms move as follows
(before -> after): `a generic function` 9 -> 0, `a type name that names no
declaration in the file` 31 -> 12, `a comptime generic parameter` 2 -> 14,
`a where clause` 0 -> 4, `a generic parameter with a bound` 0 -> 3, `a call
through a qualified name or a type-argument list` 76 -> 79, `a type argument
list on a declared type` 5 -> 7, `a return value whose type the slice cannot
see` 53 -> 54, `an `impl` block for a trait` 25 -> 26, `a call with a named
argument` 10 -> 11, `a generic parameter with a default` 4 -> 5, and `an array
length that is not an integer literal` 2 -> 0. `diverge` stays 0.

`pkg/harness/sema_generic_fn_test.go` pins the three outcomes: `id(42)`,
`id("s")` and `add(10, 20)` agreeing; `id[i32](1)` refused by the turbofish arm;
and `each(v)` on `Vec[T]` refused by the inference arm.

```
whole-corpus MODE sema: 127 of 872 fixtures byte-identical to stage-0, 0
permitted to differ, 728 refused by the analyzer, 17 refused by the parser,
3m2.403s; every listed name still diverges
ok  github.com/kova/kova-compiler/pkg/harness 194.398s
```

         arm `a `use` glob`: 1 neg

         arm `a type name that names no declaration in the file`: 24 pos + 7 neg
after    corpus=872 (stage-0 accepts 544, rejects 328)
         classification: refuse-analyzer=730, refuse-parser=17, same=125
         positives: same=80 diverge=0 refused=464
         negatives: same=45 diverge=0 refused=283
         arm `a `use` glob`: 0
         arm `a name after a rejected `use` glob`: 1 neg
```

No fixture changes class, so `same` does not increase, and that is the reason
recorded: the corpus's only glob is `use_tree_glob/main.kova`, which stage-0
rejects, and whose body reads `add` from the globbed module through the
fallback above - so the honest outcome is a refusal at that name, not an
agreement. A program that uses a glob and then stays inside the slice does
agree (the `std::io::*` probe above is exactly that, and
`pkg/harness/sema_use_tree_test.go` pins it against stage-0).

### A bare type name: resolved against std, refused when it names nothing (measured)

`resolve_type` refused every bare type name the file did not itself declare
(`a type name that names no declaration in the file`, 12 fixtures on this
tree). The name now goes through the same kind of tables a function name does:

- the standard library's public type surface, generated by `cmd/semagen` from
  the std tree (`std_type_exists`: every public `struct`, `enum` and `type`
  alias), and its traits in a *separate* table (`std_trait_exists`), because a
  trait is not a type: a bare one refuses as `a trait name as a type`, exactly
  as a file-declared trait already did;
- the names a local `use` imports from a module of the file (`use
  shapes::Shape;` records `Shape` when `shapes.kova` really declares it), which
  is the module-tree half. The `use` itself is still resolved by the item walk,
  and a non-std one is still refused there - the type resolves first, which is
  what moves the refusal from the type to the import.

**What the tree says about an unknown name.** The card asks for stage-0's
E-TYPE-035, but stage-0 does not report E-TYPE-035 for a type: an unknown type
is `E-TYPE-039` with the message `unknown type Nope (env depth=0)`, and the
number of times it is printed depends on where the type is written (measured:
twice for a parameter, a return type and a struct field, once for a `let`
annotation; nothing at all inside a generic function that is never
instantiated). Reproducing that byte for byte would need the duplication and
the environment depth modelled, so this slice keeps refusing by name (`a type
name that names nothing`) rather than printing an approximation of a
diagnostic it does not model - the contract's rule for every other arm. The
measured shapes are `tests/integration`-style probes recorded here:

```
fn f(x: Nope) -> i32        -> d error E-TYPE-039 1:9-1:13@8-12 "unknown type Nope (env depth=0)"
                              (twice; the return type and a struct field are the same, a `let` annotation once)
fn f[T](x: Nope) -> i32     -> (nothing: the generic function is never instantiated)
fn conv(x: From)           -> d error E-TYPE-039 ... "unknown type From (env depth=0)"   (From is a trait, not a type)
```

```
before   corpus=872 (stage-0 accepts 544, rejects 328)
         classification: refuse-analyzer=728, refuse-parser=17, same=127
         positives: same=82 diverge=0 refused=462
         negatives: same=45 diverge=0 refused=283
after    corpus=872 (stage-0 accepts 544, rejects 328)
         classification: refuse-analyzer=728, refuse-parser=17, same=127
         positives: same=82 diverge=0 refused=462
         negatives: same=45 diverge=0 refused=283
```

The arm goes 12 -> 10: two fixtures (`tests/acceptance/std_primitives.kova`
and `tests/integration/test_primitives_roundtrip.kova`, both naming
`Primitive`) advance past it to `a `match` statement`. The other ten are macro
library files that name `TokenStream`/`DeriveInput`, the compiler's meta types:
stage-0 rejects those as unknown outside a macro body (`unknown type
TokenStream`), and accepts them inside one, where this slice does not check the
body - so the honest answer stays a refusal, and `same` does not move.

```
whole-corpus MODE sema: 127 of 872 fixtures byte-identical to stage-0, 0
permitted to differ, 728 refused by the analyzer, 17 refused by the parser,
3m31.18s; every listed name still diverges
ok  github.com/kova/kova-compiler/pkg/harness 224.782s
```

         arm `an `if` expression`: 3 pos, 2 neg
after    corpus=872 (stage-0 accepts 544, rejects 328)
         classification: refuse-analyzer=729, refuse-parser=17, same=126
         positives: same=81 diverge=0 refused=463
         negatives: same=45 diverge=0 refused=283
         arm `an `if` expression`: 0
         arm `an `if` expression whose branch types the slice cannot join`: 2
         arm `an `if` expression without an `else``: 1
```

The 5 fixtures are accounted for: 1 becomes `same`
(`tests/integration/test_if_value_int.kova`), 1 stops at an array literal, 2
at the branch join (`test_if_value_literal_fit.kova`, where stage-0 reports the
literal-fit `E-TYPE-001` at a branch literal, and
`tests/acceptance/ergonomics_expression_control_flow/main.kova`), and 1 at the
`else`-less rule (`test_if_value_no_else.kova`). Exactly one fixture changes
class, in the direction the contract wants, and nothing moves to `diverge`.

`pkg/harness/sema_if_expr_test.go` pins all three outcomes against stage-0: a
plain value if prints the empty body, `if 1 { 2 } else { 3 }` prints stage-0's
one `E-TYPE-021` line, and the `else`-less value if refuses naming the arm.

         arm `a type name that names no declaration in the file`: 18 pos + 7 neg
```

`pkg/harness/sema_macro_body_test.go` pins it: a `@derive_macro` function taking
a `DeriveInput` refuses at the attribute, never at the type name.

### An associated call on a meta type: named, not folded into the qualified-call arm

`TokenStream::new()` has a head that is neither a module nor a type the file
declares, so it refused as the generic `a call through a qualified name or a
type-argument list`.  The head is one of the compiler's meta types
(pkg/meta/tokentree.go), whose associated functions are the macro builder API -
rules this slice does not model - so the call now refuses as `an associated
call on a meta type`, the specific arm instead of the generic one.

The corpus does not move on this tree: the meta builder calls are inside macro
function bodies, and walking those is the macro-function card (not in this
tree), so no fixture reaches the arm yet.  The classification is unchanged and
there is no divergence:

```
corpus=872 (stage-0 accepts 544, rejects 328)
classification: refuse-analyzer=730, refuse-parser=17, same=125
positives: same=80 diverge=0 refused=464
negatives: same=45 diverge=0 refused=283
arm `a call through a qualified name or a type-argument list`: 60 pos + 16 neg
arm `an associated call on a meta type`: 0 (unreachable until a macro body is walked)
```

`pkg/harness/sema_assoc_meta_test.go` pins the refusal: a `TokenStream::new()`
call is refused by the meta-type arm, with no block on stdout.

### The self-sema ratchet (measured)

The self-hosting milestone - the Kova analyzer checking its own source tree -
had no measurement: each card advanced past one refusal and the distance lived
only in a report.  `pkg/harness/sema_self_ratchet_test.go` measures it: the
driver runs `MODE sema` over every `compiler/*.kova` source, one process per
file (a refusal ends the process, so a batch could only report the first), and
counts the files that complete with a block.

Measured 2026-12-23 at `96be078`:

```
self-sema: 2 of 15 compiler sources complete (13 refused), 25.6s
the first refusal is compiler/ast_selftest.kova: kfront: the analyzer does
not cover a struct literal for a module-qualified type; see
compiler/PARITY-SEMA.md
```

The floor is 2 (`semaSelfMinCompleted`), and it is a ratchet: raise it when a
card makes another file complete, never lower it.  A completing file must also
agree with stage-0 byte for byte - the test fails a file that now diverges, not
just a count that fell - and the failure message names the first non-completing
file and its refusal reason, so the next card is obvious.  The sweep is held to
`semaParityBudget` (four minutes) and takes about half a minute today.

         classification: refuse-analyzer=730, refuse-parser=17, same=125
         positives: same=80 diverge=0 refused=464
         negatives: same=45 diverge=0 refused=283
```

`diverge` stays 0, and the arm this card is about shrinks to nothing: `a method
call this slice does not model` 3 pos -> 0 (the `a method call on a receiver
whose type the slice cannot see` arm is unchanged). But **`same` does not
increase**: every file that got past those calls meets another arm this slice
does not model - `String::from_utf8`'s associated call
(`test_runtime_strings_in_kova`), an array literal
(`test_array_annotated_unsigned`, `test_call_arg_composite_array_mismatch`),
the tuple return boundary (`ergonomics_unpacking`), and
`HashMap::new[..]()`/`Set::new[..]()` in the two insert fixtures. Each of those
is its own card's arm, so this landing is the structural half of the card and
the `same` criterion waits on them.

`diverge` is 0 before and after, and the `a declared return type the slice
cannot resolve` arm falls from 9 pos to 5 pos (its 3 neg are unchanged). Four
fixtures get past it - `test_tuple_nested_field` and `test_unit_in_aggregate`
(now at `a tuple-field access`), `test_unpack_swap` (at `an assignment to a
place other than a name`) and `test_unpack_tuple` (at `this pattern`) - and
**`same` does not increase** because each of the four meets another arm this
slice does not model. Each of those is its own card's arm, which is the
recorded reason the count cannot move here.

         positives: same=80 diverge=0 refused=464
         negatives: same=47 diverge=0 refused=281
```

The `a tuple-field access` arm goes 5 -> 0. Two fixtures agree -
`test_tuple_field_non_tuple` and `test_tuple_nested_field_range` - and the
other three move one step deeper: `test_tuple_ref_field` and
`test_tuple_ref_field_out_of_range` stop at `a reference expression`, and
`test_call_arg_composite_tuple_mismatch` at `a call argument this slice has not
measured`. `diverge` is 0 before and after.

`same` does **not** increase, and the reason is measured: no corpus fixture
spells a struct literal through a `type` alias, and the `use`-alias fixtures are
behind the unmerged #189 rule. `diverge` stays 0.
