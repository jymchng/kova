# Front-end parity contract (stage-0 Go front end vs the Kova front end)

Goal: the Kova-written front end under `compiler/` must produce byte-identical
token streams and AST dumps to stage-0 (`pkg/lexer`, `pkg/parser`, `pkg/ast`) for
every `.kova` file in `tests/integration` and `tests/acceptance`.

Both sides speak one text protocol so a plain byte diff is the test.

## Driver protocol (stdin -> stdout)

The Kova program reads all of stdin. The first line is the mode, every following
line is a path:

```
MODE tokens
tests/integration/foo.kova
tests/acceptance/bar/main.kova
```

Mode is one of `tokens`, `ast`, `both`. For each input path the program writes
exactly one block and nothing else:

```
@@FILE <path>
@TOKENS
<token lines>
@AST
<ast lines>
@DIAG
<diagnostic lines>
@@END
```

`@TOKENS`, `@AST` and `@DIAG` are present only in the modes that ask for them
(`both` emits all three, in that order). Section headers carry no indentation
and no trailing spaces.

## Token lines

```
t <sl>:<sc>-<el>:<ec>@<so>-<eo> <KIND> "<escaped value>"
```

* `sl:sc` is the 1-indexed line and column of the token's start, `el:ec` of its
  end; `so`/`eo` are the raw 0-indexed byte offsets. Column = `offset -
  lineStart + 1`, computed over bytes (see `pkg/source/source.go` `Resolve`), so
  a tab counts as one column.
* `<KIND>` is stage-0's `lexer.TokenKind.String()` spelling: `EOF`, `ERROR`,
  `NL`, `IDENT`, `INT`, `FLOAT`, `STRING`, `RAWSTRING`, `RUNE`, `BOOL`, `NULL`,
  `FSTRING`, the keyword spelling for keywords (`fn`, `let`, ..., `with`,
  `static`, `extern`, `dyn`, `nova`), the operator spelling for operators
  (`->`, `=>`, `==`, ..., `<<=`, `?`, `::`, `:`, `;`, `.`, `..`, `..=`, `,`,
  `(`, `)`, `{`, `}`, `[`, `]`, `@`, `$`, `_`, `#`), and `BYTESTRING` /
  `RAWBYTESTRING`.
* The value is the token's raw `Value` string, escaped as described below.

## AST lines

The dump is a generic, purely structural rendering of the AST value: no node
knows about the dump, the same rules apply to every type.

* A struct value renders as one line holding its Go type name (for a node, the
  concrete type of the interface value), then each field, in declaration order.
* A field renders as `<indent><Name>:` followed by
  * a scalar on the same line - `"text"` for a string, a decimal number for an
    integer, `true`/`false` for a bool;
  * nothing, when the value is a struct, pointer-to-struct, slice or interface
    that is dumped on the lines below at `indent+4`;
  * `nil` for a nil pointer or nil interface;
  * `[<len>]` for a slice, whose elements follow on lines at `indent+4`.
* A `diagnostics.Span` renders on one line as
  `<sl>:<sc>-<el>:<ec>@<so>-<eo>` (the `File` of each `Position` is not printed:
  every span in one file names that file).
* Indentation is two spaces per level. There are no blank lines and no trailing
  spaces. A slice element renders as a value at the element indent: a struct
  starts with its type-name line, a scalar prints alone on its line.

Example (a `*ast.File` holding one `*ast.FnDecl` with no body):

```
File
  Base:
    S: 1:1-3:2@0-20
  Path: "a.kova"
  Items: [1]
    FnDecl
      Base:
        S: 1:1-3:2@0-20
      Visibility: 0
      IsAsync: false
      ...
      Body: nil
  ModuleDocs: ""
```

## Diagnostic lines

```
d <CODE> <sl>:<sc>-<el>:<ec>@<so>-<eo> "<escaped message>"
```

One line per entry of stage-0's `diagnostics.Bag`, in bag order. The Kova front
end must produce the same codes, spans and message text, so the messages are
built from the same format strings.

This half is mostly unwritten: the Kova parser refuses a construct it cannot
reproduce rather than printing a rebuilt node without its diagnostic. The one
entry it does reproduce is for a `use` path written with the
retired `crate::` root prefix (E-NAME-008): `pkg/parser` rebuilds the path and
keeps going, so `compiler/parser.kova` records the same entry (same code, the
head segment's span, the same message) and continues too. A file with any other
diagnostic is still refused, and this file's staged-state notes say so where
they describe it.

## Escaping

Strings (token values and diagnostic messages) are printed between `"` and `"`
with this exact escaping, on both sides:

* `\` -> `\\`, `"` -> `\"`, `\n` -> `\n`, `\r` -> `\r`, `\t` -> `\t`;
* bytes 0x20..0x7E otherwise print as themselves;
* every other byte prints as `\xNN` with lowercase hex digits (`\x00`, `\xff`).

## Reference implementation

`make parity` runs `scripts/parity-corpus.py`, which builds both sides from the
working tree before classifying anything (`go build ./cmd/frontdump`, then
`./kova build compiler/main.kova` with the driver written outside the
repository), refuses to run when a binary it was handed is older than the source
files it must reflect, and prints the commit, the build time of each side and
the newest source file behind it in the report header. The number in a commit
message should always be quoted with that header.

`./frontdump` (built from `cmd/frontdump`) is the stage-0 side of the protocol,
and `pkg/frontdump` is the same implementation as a library, which is how
`pkg/harness/frontend_parity_test.go` calls it (in-process, so a parity failure
is never an exec failure). `compiler/main.kova` plus `compiler/lexer.kova` are
the Kova side, built with the compiler under test:

```
./kova build compiler/main.kova -o /tmp/kfront
printf 'MODE tokens\ncompiler/main.kova\n' | /tmp/kfront
```

`pkg/harness/frontend_parity_test.go` runs both over the fixture corpus and
fails on the first divergence, reporting the file, the line inside that file's
block and the construct (the token's kind and span) together with both sides of
the line.

### Staged state

The contract is implemented in two halves, and the driver is explicit about
which one it speaks:

* `MODE tokens` -- **done**. `compiler/lexer.kova` is a port of
  `pkg/lexer/lexer.go`, and its token stream is byte-identical to stage-0's for
  every one of the 849 `.kova` files under `tests/integration` and
  `tests/acceptance` (kinds, spans and escaped values alike).
* `MODE ast` / `MODE both` -- **a growing slice is done, the rest is refused**.
  `compiler/parser.kova` builds `compiler/ast.kova` values from the lexer's
  recorded token stream and `compiler/dump.kova` mirrors the structural dump
  above. It covers `fn`/`struct`/`use`/`mod`/`type`/`const`/`static` items, the
  primitive, named, reference, pointer, array, tuple and function (`fn(T) -> R`)
  types, the `let`,
  expression, `return`, `if`, `while`, `break`, `continue`, `loop`, `for`,
  `match`, `try`/`catch`/`finally`, `with`, `comptime if`, `comptime for`,
  assignment and block statements, the whole pattern grammar (ident, wild,
  literal, `mut`, or, `&`, tuple with `..`, array with `..name`, tuple-variant
  enum patterns with `..`, struct patterns with shorthand fields and `..`, and
  unit enum paths), the closure productions (`|a, b: T| expr`, `|| expr`, an
  optional `-> T`, a block body wrapped in a `BlockExpr`, `move |..|` as a
  `MoveExpr` around the closure because stage-0's unary arm for `move` runs
  before its primary dispatcher, and `async |..|` / `async { .. }`), and the
  expression ladder through literals, paths, parens,
  calls, field access, indexing, casts, ranges, slices, the `try` operator and
  the unary operators, and the control-flow forms *where a value is expected*:
  `if`/`else` (an `else if` chain folded into the else block's trailing
  expression, exactly as stage-0's `ifExprFromStmt` does), `match`, `for` (the
  collecting `ForExpr`), `try`, a bare `{ .. }` block as a `BlockExpr` whose base
  is the block's own span, and a `while`/`loop` in value position wrapped in a
  `BlockExpr` over the loop. Each of those reuses the corresponding *statement*
  production and converts the node, because stage-0's grammar is the statement's
  - so the two spellings cannot drift apart - and the brace is classified by
  stage-0's bounded token scan before a token is consumed, so a set/map
  comprehension is still recognised as one rather than parsed as a block. It
  also covers the array repeat form `[val; count]` (an `ArrayLit` whose `Elems`
  is empty and whose `RepeatVal`/`RepeatCnt` carry the two children) and all
  four comprehensions - `[expr for ..]`, `{expr for ..}`, `{key: val for ..}`
  and `(expr for ..)` - through one clause parser, stage-0's
  `parseComprehensionClauses`: a clause is `for pattern in iter` followed by any
  number of `if` filters, its iterable is an ordinary expression that stops in
  front of `for`/`if` because neither is an infix operator, and the four forms
  differ only in the value expression and in which bracket closes them, so the
  `ComprehensionKind` travels with the node. Grammar
  outside that slice makes the driver
  exit 2 with a message naming this file rather than emitting a partial `@AST`
  section, because a partial section could diff clean against stage-0's full one
  and report agreement that does not exist. The slice is held to byte parity on
  a curated fixture list in `pkg/harness/frontend_parity_ast_test.go` (both
  emitting modes), on the pattern program in
  `frontend_parity_patterns_test.go`, on the closure/function-type program in
  `frontend_parity_closures_test.go` and on the comprehension/repeat program in
  `frontend_parity_comprehensions_test.go`, and the refusal is pinned in the
  first.
  Known residue on the way to the full grammar, measured with
  `scripts/parity-corpus.py`, which now builds both sides from the tree it is
  measuring: `go build ./cmd/frontdump` and `./kova build compiler/main.kova`
  into a scratch directory outside the repository, refusing to run against a
  binary older than the sources it must reflect, and printing the commit and
  both build times before the counts. At the literal-decoding commit (2f12a51
  with that work in the tree), one `--rebuild --json` run over the 865 corpus
  files reports `same=747 diverge=81 refused=37 crash=0`; the working tree that
  carries the macro-body landing (`$` arm, `*` statement-start guard and the
  body-less `FnDecl` span pin, all described below) measures
  `same=825 diverge=16 refused=24 crash=0` the same way, and against a driver
  built from that base commit over the 861 files both runs share the per-file
  diff is exactly `same=743 diverge=81 refused=37` -> `same=821 diverge=16
  refused=24`: 13 files left the refusal column (the 8 macro fixtures plus five
  pointer-store fixtures) and 66 left the divergence column (every one of them
  the body-less `FnDecl` span), while one of those 13 --
  `tests/integration/test_compound_assign_deref.kova`, which now parses -- landed
  in the divergence column instead, the node-overwrite defect already filed as
  its own goal. Two fixtures moved between runs on a driver built at that
  base, so no count here should be read as more exact than +/- one fixture:
  `tests/integration/test_vec_algorithms.kova` and
  `tests/acceptance/program2_user_enums/main.kova`. Measured at `a217538` with
  both sides built from the tree, eight consecutive `MODE both` runs of the
  driver on the first file produced five distinct dumps, four of them
  byte-identical to stage-0's one, and eight runs on the second also produced
  five distinct dumps with four matching stage-0; over the whole corpus the same
  driver classified the 861 files as `same=820 diverge=17 refused=24`, then as
  `821/16/24`, then as `820/17/24` again, one row moving between `same` and
  `diverge`, and one run in four classified
  `tests/acceptance/program2_user_enums/main.kova` as `crash` with `signal 11`,
  so the +/- one caveat covers the crash column too. The flap is diagnosed, and
  it is not in the parser: `std/runtime/gc.kova`'s `gc_alloc` returned payload
  slots whose bytes were never written, so a cold parse read what the previous
  allocation had left there. Replacing only that one file — with the version
  that zeroes the block it hands out — inside an otherwise `a217538` tree makes
  both fixtures dump identically in 8 of 8 runs, each of them stage-0's (the swap
  is measured with that commit's own compiler); so the counts in this paragraph
  describe the pre-fix tree, and the caveat below records both measurements,
  including the `same=836 diverge=7 refused=24 crash=0` this working tree
  measures at `f157246` with both sides built from it. Nor do they describe the
  tree this chapter is written in: the flap has not recurred since the zeroing
  landed - the sweep over these 869 fixtures reports 7 permitted names and 0 of
  them unstable - and both names left
  `pkg/harness/testdata/parity_corpus_divergences.txt` by prune rather than by
  hand, in `d93af24`, the commit that took that file from 16 names to 7 and the
  one the paragraph on `test_primitives_roundtrip.kova` below measures.
  A driver built from `a217538` reproduces the flap in two commands — one
  reference hash, then six `MODE both` runs of one path piped through `md5sum`
  (a driver compiled by this tree against this tree's zeroing `gc.kova` is stable
  - the caveat below records the difference rather than hiding it):

  ```
  printf 'MODE both\n%s\n' "$PWD/tests/acceptance/program2_user_enums/main.kova" | /path/to/frontdump | md5sum
  for i in $(seq 6); do printf 'MODE both\n%s\n' "$PWD/tests/acceptance/program2_user_enums/main.kova" | /path/to/kfront 2>/dev/null | md5sum; done | sort | uniq -c
  ```

  After the macro-body landing
  the 24 refusals are the unwritten grammar: 3 expression-position forms (down
  from 16 -- 8 were macro bodies and 5 more were the pointer stores the `*`
  guard now parses), 6 literals whose decoded
  value is not valid UTF-8, the 4 backslashes and 1 lone brace the f-string
  guards refuse, 3 type-argument lists in a pattern, 2 patterns, 1 field
  access, and one each of a `const` statement in statement position, an empty
  angle-bracket list, a bare `{` and an `async` statement — and none of
  the 865 crashes. Two entries of that list are gone rather than smaller: the
  12 "escape sequences" and the 4 "byte-string literals" this paragraph used to
  carry were the parser's private decoder refusing `\xNN`, `\u{...}` and `\0`
  and its `refuse("a byte-string literal")` arm, both of which the
  literal-decoding landing (see below) removed — 6 of those files moved to
  `same`, 6 turned into the UTF-8 refusals listed above because their literals
  really do hold bytes no `String` can, and the corpus itself has grown from
  857 to 865 files since, so the difference between the two triples is not all
  movement.
  The literal-decoding landing behind those numbers is worth its own paragraph,
  because it deleted two things a reader of this contract had been told to
  expect. `compiler/parser.kova` used to keep a second decoder beside
  `compiler/lexer.kova`'s (`int_magnitude`, `float_value`, `decode_string`,
  `rune_value`), resolving the four named escapes and refusing `\xNN`,
  `\u{...}` and `\0` with "this escape sequence in a string literal", and it
  refused every `b"..."`/`br"..."` with "a byte-string literal". Both are gone:
  the four helpers are deleted, `parse_lit` builds `IntLit`/`FloatLit`/
  `StringLit`/`CharLit`/`ByteStringLit` from `compiler/litdec.kova`'s buffer,
  and the only question left is the one the AST mirror forces —
  `StringLit.value` is a `String` and a `String` in this language is UTF-8, so a
  literal whose decoded bytes are not valid UTF-8 has no value to agree on.
  That case is refused by name rather than replaced with U+FFFD or truncated:
  the driver says `the string literal "\xc3", whose decoded value is not valid
  UTF-8`, so a file with two such literals names the one it stopped at. Six
  corpus fixtures land there (the UTF-8 validation programs, which exist to hold
  exactly those bytes); stage-0 accepts them because a Go string is a byte
  string, so this is a mirror limitation recorded as a refusal, not a decode
  difference.

  That refusal is gone. `litdec::to_string_raw` copies the decoded buffer into
  the mirror's `String` one byte at a time, and the only way to get a lone
  continuation byte back as text is a 256-byte table split on `|`: splitting is
  the operation that does not stop at a code point boundary, unlike slicing
  (measured: slicing one byte out of a `"\x00...\xff"` table panics). Measured
  at `24de7aa` with both sides built from the tree: `same=848 diverge=0
  refused=24 crash=0` before, `same=854 diverge=0 refused=18 crash=0` after, and
  no fixture moved the other way. The six that moved are
  `tests/integration/e2e_utf8_validation.kova`,
  `test_module_imports.kova`, `test_runtime_strings_in_kova.kova`,
  `test_runtime_utf8_in_kova.kova`, `test_string_is_ascii.kova` and
  `test_utf8_validation.kova`, all byte-identical now. The node half is pinned
  by `pkg/harness/frontend_parity_literals_test.go`'s
  `TestFrontendParityNonUTF8StringLiterals`, which compares a file holding a
  lone continuation byte, a truncated lead, a surrogate spelled in bytes, the
  separator byte among invalid ones and a valid pair as the control.

  The decoding itself is held to stage-0 twice over: byte for byte
  per literal token by `pkg/harness/litdec_test.go` through
  `compiler/litmap.kova`, and node for node — including `ByteStringLit`'s bytes
  and the escapes' decoded values — by `pkg/harness/frontend_parity_literals_test.go`,
  whose `MODE both` fixture writes `\x41`, `\u{1F600}`, `\0`, `r"\x41"`,
  `b"\xFF\x00A"`, `br"\xFFA"`, `0x1f` and `1.5f32`. A rune escape is
  deliberately absent from that fixture: the lexer ends `'\x41'` at the
  backslash with E-LEX-010, so those files belong to the diagnostics half of the
  contract, not to this one.
  Landing that decoder moved one fixture from the refusal column into the
  comparison, where that landing measured it **not** agreeing:
  `tests/integration/test_primitives_roundtrip.kova` was refused for its
  `"h\u{e9}llo"`, and now that `\u{...}` decodes it parses — and its dump differs
  from stage-0 on every run, at the `check(Primitive::I8((-7) as i8));` statement
  of `main`. Stage-1 prints an `IntLit` there whose own span is
  `91:26-91:36@4507-4517`, the `4000000000` of the `U32` line seven statements
  later, instead of the `CallExpr` stage-0 has: one AST node of the file is
  overwritten by a later one, and the subtree hanging off it goes with it (1748
  differing lines, stage-1 151 lines shorter). It is not this decoder's bug and
  it is not new: the same dump on a copy of the fixture with `\u{e9}` spelled `e`
  — which the pre-decoder parser accepts — diverges identically, three runs out
  of three, so the parser has been able to produce this dump since before the
  decode landing; that fixture simply never got as far as being compared. Five
  smaller cut-downs of the file (its own `check`, `main` grown one statement at
  a time) all agree, so the trigger needs the whole file, which is why the
  node-overwrite is filed as its own goal rather than guessed at here.
  That measurement did not survive the fix, and the fix turned out not to be in
  the parser at all. The node overwrite and the run-to-run flap were one runtime
  defect, the one goals #94/#111 recorded: `gc_alloc` (std/runtime/gc.kova)
  handed back uninitialised `malloc` payload, and `gc_child_count` walks a
  strided payload by *capacity*, so `gc_free_object` released the stale pointers
  sitting in element slots the program had never written. Those spurious
  releases decremented the count of whatever live object was at that address,
  freed it early, and a later allocation handed the same bytes back for a
  different `Vec` - which is the slot the dump then read. Zeroing every
  allocation made each unwritten slot read null, and `gc_free_object` skips
  those. Both fixtures this paragraph is about now agree with stage-0. Measured
  on the tree this paragraph is written in - `a35cd1d` plus an uncommitted
  diagnostic that adds one `Code` constant and changes no parser production or
  dump output - with both sides built from it, two `MODE both` runs apiece:
  `tests/integration/test_primitives_roundtrip.kova` prints
  `2b91089272f934fa368b5a5585e2846f` and
  `tests/integration/test_vec_algorithms.kova` prints
  `968adeeb71d8803f6c9d24cddb061686`, the hash this chapter already quotes as
  stage-0's, each matching stage-0's own dump on both runs.
  So neither entry was removed by hand when the node overwrite was fixed: both
  were *pruned*, because both had started agreeing, in the commit that took the
  permit list from 16 names to 7 (`d93af24`; its own message says 15 and
  `6e00e38` corrects the census). Pruning is the direction the sweep rewards
  rather than fails on, and it says so in its own line, wrapped here (only the
  elapsed time moves between runs):

    whole-corpus MODE both: 838 of 869 fixtures byte-identical to stage-0, 7
    permitted to differ (0 of them unstable, goal #69), 24 refused cleanly, 25
    driver rounds (0 retried after an intermittent exit), 4.805s; every listed
    name still diverges

  which is re-checkable per fixture with

    for f in tests/integration/test_primitives_roundtrip.kova \
             tests/integration/test_vec_algorithms.kova; do
      printf 'MODE both\n%s\n' "$PWD/$f" | kfront | md5sum
    done

  against the same loop through `frontdump`.
  The "the list may only shrink" rule an earlier version of this paragraph
  invoked is about exactly that direction, not its opposite: a name may be added
  only for a divergence whose cause, span and owner are written down, never to
  absorb new or *unexplained* residue, and a name that starts agreeing is pruned
  instead of kept. Read as a ban on naming a measured divergence, that rule kept
  this fixture out and left `TestFrontendParityWholeCorpus` failing on every run
  - a worse record than an entry whose cause, span and owner are written down.
  `pkg/harness/testdata/parity_corpus_divergences.txt` now closes with the same
  reading, so the list and this chapter cannot tell a reader two different
  things about these two files: the entry was a promise about a measured dump,
  the fix was found in the runtime rather than in the parser, and the prune the
  test reports - not a hand edit - is what retired it.
  The `same=171 diverge=17` this chapter once reported for the
  first slice came from a driver frozen in `/root/gotmp`, not from the commit
  under discussion, and is superseded by the numbers above. The divergences are
  the next parser goals; none of them is agreement, and a count quoted without
  its commit and its second run is not a baseline. The tooling change that made
  the script build both sides touches no file either side is built from, so the
  same numbers hold for the commit that lands it, which is what a re-run of
  `make parity` there should confirm rather than assume.
  An earlier classification of the residue, taken when it held 67 divergences at
  an older tree, found one span class plus two stragglers: of the differing span
  lines, 99 kept the same *start* and differed in the *end*, because stage-0
  evaluates `spanFrom` earlier than this parser does — a trait member
  `fn next(&mut self) -> Option[Self::Item];` is `6:5-6:12` there (the span stops
  at the `(`) and `6:5-7:1` here (it runs to the end of the line). That
  description belongs to that measurement, not to `ccad0f3`: which class each of
  the current divergences falls into is what the goals that close them have to
  re-measure. `tests/acceptance/ergonomics_slicing/main.kova` still
  desynchronises the whole dump at `ccad0f3`. That sentence used to call the
  cause a parse difference in the slice-tail family; measured at `bf5a54f` it is
  not (every slice tail in the file parses), the postfix-tail paragraph below
  records the node it actually was and the allocator defect behind it, and the
  file is byte-identical to stage-0 on a driver built from this tree.

  The `if let`/`while let` landing closed eight refusals and no divergence (485
  from 477 byte-identical, 280 refusals from 288): every such fixture now dumps
  byte-identically. Both spellings are sugar that stage-0 desugars *while
  parsing* (`parseIfLetStmt`, `parseWhileLet`), so the Kova side builds the same
  nodes rather than a second meaning: `if let PAT = E [if G] { B } [else { O }]`
  becomes `match E { PAT [if G] => B, _ => O }` and `while let` becomes
  `loop { match E { PAT [if G] => B, _ => break } }`. Two details are what the
  corpus pinned down and a plausible reading would have got wrong. The head
  arm's span starts at the **pattern's** first token, not at `let` (8 columns
  later in `    if let Json::Num(n) = j {`), so the head carries the pattern's
  token index alongside the pattern itself. And the failure arm's span and
  wildcard pattern come from the *parsed* `else` block while `while let`
  replaces only its **body** with `break`, so the arm keeps the else's span and
  the loop's `break` block is a one-token span on the `while` keyword. An `if
  let` in value position is the match *expression* it stands for, which is what
  makes `let picked = if let Some(v) = o { v } else { 0 }` parse.

  The bracketed-list landing closed six refusals and two divergences (477 from
  471 byte-identical, 288 refusals from 294). stage-0 commits a `[...]` after a
  path as a type-argument list only when the list holds at least one *type*
  argument and, when it holds no call at its end, only on a capitalised path:
  `args` in `parseTurbofishMaybe` is the type-argument slice, so the two
  constructor-shaped clauses sit behind `len(args) > 0` and a list of comptime
  values alone (`A[0]` in `println(A[0])`) stays an index expression. This
  parser refuses rather than collecting diagnostics and backtracking, so the
  speculative list has to be decided *before* a token is consumed: `tf_commit_ahead`
  scans to the matching `]`, requires every token inside to be one a type list
  can hold (`as`, `.` and a range cannot, which keeps `v[i as usize]` and
  `v[len(v)]` out of the type parser), and requires what follows to prove a
  list - a call `(`, or on a capitalised path a struct literal, a further
  `::segment`, or any token that cannot continue an index expression. A nested
  bracket counts as a list token because `[T; N]` is a type, so
  `Vec::new[Vec[i32]]()` keeps its list; without that the two
  `test_rc_cycle_*.kova` fixtures regressed from byte-identical to an
  `IndexExpr` around the callee.

  The binary-span landing changed no byte and removed the last *start*-position
  rule the chapter had to explain. `mk_bin` no longer takes a start from its
  caller — each ladder level used to capture `lstart()`, the position of the
  token the parser had recorded last, and hand it down — it reads the left
  operand's own base start through `expr_start(left)` = `span_of_expr(left).start`,
  the accessor the mirror's `Span()` walk already provides, and the same accessor
  now anchors a range's low bound. stage-0 builds every binary node with
  `spanFromExpr(left)`, so `fc() + 1` starts at its `(`, `p.n + 1` at its `.` and
  `a[0] + 2` at its `[`, not at the first letter of the left operand's text; the
  class the first slice reported (`same=171 diverge=17`: a binary base starting
  at that first letter when the left operand was a call or a field access) had in
  fact already been closed by the `mk`/`mkp` rewrite, and what this landing adds
  is that the start now comes from the *node* instead of from ambient state.
  That distinction is not academic: a production that builds a node without
  `mk`/`mkp` — `match`, `for`, `if`, `try`/`catch` and a bare block all use a
  plain `base_from(start)` after their body is parsed — leaves the ambient
  position pointing *inside* the body, so a binary expression over one would
  start there. Measured with `frontdump` and `kfront` both built from this tree,
  the change is byte-neutral: `same=503 diverge=67 refused=284 crash=0` both
  before and after, and all 855 fixtures (the corpus plus the new span program)
  produce identical output under both builds. The property itself is pinned by
  `pkg/harness/frontend_parity_binary_spans_test.go`, which parses a program
  spelling a call, a field access, an index, a plain identifier and a chain on
  the left of `+`, diffs it against stage-0 in `MODE both` and `MODE ast`, and
  then reads each `BinaryExpr`'s base offset out of the dump and requires it to
  be the left operand's — and requires it *not* to be the left operand's first
  letter. The call, field and index shapes are satisfied by the old ambient rule
  too (every postfix node's base starts at its operator token), so the fixture
  also spells the two shapes that separate the rules: a `match` and an `if` on
  the left of `+`. Those build their node with a plain `base_from(start)` after
  the body is parsed, so the ambient rule anchors the binary expression *inside*
  the body while stage-0 anchors it on the keyword. Measured: with the
  pre-change parser this test fails on the `match` case with stage-0
  `S: 16:12-20:1@340-393` (the `match`) against the driver's
  `S: 18:14-20:1@379-393` (the `1` of the first arm); with the change it passes.

  A caveat that matters for any harness built on this corpus, and for every
  count quoted above: on a driver built from `a217538`, whose
  `gc_alloc` did not zero the block it returned, the dump was not deterministic
  for two fixtures. Running such a `kfront` on
  `tests/integration/test_vec_algorithms.kova` yielded different dumps on
  successive runs - `Method: "get"` became `Method: "acc"`, an `Op: "=="`
  became `Op: "ac"`, an `Ident` became an `IntLit` - so a single corpus pass
  could report a fixture as byte-identical in one run and divergent in the next,
  and no parity assertion over the full corpus could be green while it stood.
  The whole-corpus sweep is green today because the allocator read below was
  fixed, not because that assertion was weakened or the fixture dropped.
  Measured at `a217538` with both sides built from the tree, eight `MODE both`
  runs of one path produced five distinct dumps on that fixture, four of them
  stage-0's, and eight runs of `tests/acceptance/program2_user_enums/main.kova`
  also produced five distinct dumps with four stage-0's - so the earlier reading
  that this was "exactly this one fixture" (`ccad0f3`, one run) was one fixture
  short, and the corpus it moves in is quoted as a range for that reason
  (`820/17` and `821/16` in three runs over the 861 files at `a217538`).

  Its cause is *not* the conditionally-reassigned `let mut Vec` miscompile this
  chapter used to name: that host defect was found and fixed (the emitter
  registered a reassigned handle slot for release a second time in the assigning
  block's scope, so the block's exit freed the value the local still held), and
  the fixture above was re-measured afterwards at HEAD with a freshly built
  driver - eight runs produced five distinct dumps, so the flapping survived that
  fix. It is identified now, and the read is in the allocator rather than in the
  parser: `gc_alloc` returned `malloc`'d payload slots whose bytes were never
  written, so a cold parse read whatever the previous allocation had left there
  - the same defect the wrong-node notes below record from the other side, which
  is also why neither AddressSanitizer (the bytes read belong to a live object)
  nor a warm re-parse of the same path can see it. Zeroing the block `gc_alloc`
  returns removes the symptom: at `a217538`, a driver whose only difference from
  that commit is `std/runtime/gc.kova` dumps both fixtures identically in 8 of 8
  runs, every one of them stage-0's. That swap is the extent of the claim: it
  holds for the driver `a217538`'s compiler builds, and not as a statement about
  every driver, because a driver compiled by *this* tree is stable on both
  fixtures only with the zeroing file. Measured at `f157246` with the same `kova`
  and `KOVA_STD` pointed at two `std` trees, the zeroing one gives three
  identical runs apiece for all nine paths this class is filed under, every one
  of them stage-0's: `/root/gotmp/g94e/r2.kova` `eb1eae53`, its 17-line cut-down
  `/root/gotmp/g94/min.kova` `d3d2672e`, `test_compound_assign_deref.kova`
  `f89ff1c4`, `ergonomics_slicing/main.kova` `a82fdf38`,
  `test_assign_target_not_place.kova` `5939ad65`,
  `test_cast_reference_to_integer.kova` `591c7647`, `/root/gotmp/v111/cast89.kova`
  `99632aec`, `test_vec_algorithms.kova` `a48ae231` and
  `program2_user_enums/main.kova` `6cd10c54`; the parent commit's `malloc` file
  leaves the two flapping fixtures unstable - five distinct dumps in six runs of
  `test_vec_algorithms.kova`, two of them stage-0's `968adeeb`, and six distinct
  dumps in six runs of `program2_user_enums/main.kova`, none of them stage-0's
  `01c7b155` - and `ergonomics_slicing/main.kova` diverges deterministically on
  it (6 of 6 runs, `2c7e0e72`, first at block line 1476). A read of undefined
  memory therefore shows up as a function of the code the driver's own emitter
  produced and of the heap it then walks, not of the allocator's version alone.
  Counts measured before the fix are still quoted with the commit they were
  measured on, and the +/- one fixture they carry is an artefact of that
  allocator, not of the grammar; the `same=836 diverge=7 refused=24 crash=0` this
  chapter now quotes is this working tree's sweep at `f157246` over the 867
  fixtures it carries - the 863 it tracks (`a217538`'s 861 plus
  `test_gc_vec_pop_transfer.kova` and `test_unit_in_aggregate.kova`) and the four
  untracked static-visibility fixtures.

  A note on *how* that class was found, because the obvious tool cannot see it.
  The defect is a free-then-reallocate: the stale descriptor names a buffer that
  was released and then handed to a different `Vec` at the same address, so the
  read is of live memory belonging to another object and no address-based
  sanitizer can flag it. Measured at `e81cb6c` with a sanitizer build of the
  driver - `./kova ir compiler/main.kova -o main.ll`,
  `llc-19 -O1 -relocation-model=pic -filetype=obj -o main.o main.ll`,
  `gcc -fsanitize=address -g -O1 main.o -o kfront_asan` - and `MODE both` for a
  cut-down of `test_compound_assign_deref.kova` (a `malloc`'d block written
  through `*p` and then through a cast `*Header`, with compound stores): the
  plain driver diverges from stage-0 at block line 456 - stage-0's `CallExpr`
  against the driver's `FieldExpr`, `d3d2672e` against `f782c6a3` - while the
  ASan driver prints stage-0's block byte for byte (`d3d2672e` both) and reports
  no invalid access at all. Its only output is LeakSanitizer's: 61 440 bytes in
  4 objects from `kova_dumpio_grow`, 13 512 bytes in 563 objects from
  `kova_lexer_ob_num`, 74 952 bytes in 567 allocations in total. The quarantine
  erased the symptom instead of exposing it. `MALLOC_PERTURB_` says the same
  thing from the other side and is a diagnosis aid rather than a detector: on
  that driver the cut-down is stage-0's under `8`, `85`, `170` and `255` and the
  divergent dump only under the default `0`, which is malloc's reuse pattern
  changing, not the program becoming right. This class therefore has to be
  chased through the runtime's allocation and release bookkeeping rather than an
  address sanitizer - and there the attribution needs care too: a probe that
  numbers the `releaseSlots` releases points at the *nearest preceding* release,
  not at the free, because `gc_free_object` walks children and re-enters
  `kova_release` for each, so the mark recorded when an object finally reaches
  zero belongs to its outer trigger (the run that produced the fix traced a
  poison/keep-unreused build instead, and the culprit was the uninitialised
  block `gc_alloc` handed out, not a mis-retained store). Its smallest
  *deterministic* reproducer is `tests/integration/test_compound_assign_deref.kova`
  at block line 486 (stage-0's `CallExpr` against the driver's `FieldExpr`), not
  the slicing fixture that first showed it.

  Two of the dump rules the corpus pinned down are worth naming, because both
  were invisible in the tree's shape and only a byte diff could show them. A
  unit enum pattern (`Shape::Point` in a match arm) carries `RestIndex: 0`, not
  the `-1` the tuple and struct payload forms use: stage-0 builds that node with
  a composite literal that sets neither `HasRest` nor `RestIndex`, so the field
  keeps its zero value, and the 19 fixtures whose first difference was that line
  are now byte-identical. And `IntLit.UVal` is a `uint64` printed by Go's `%d`,
  so a magnitude above the `int64` range renders unsigned: the corpus's
  `18446744073709551615` printed as `-1` (and the same node crashed the driver
  in `test_int_lit_u64_into_i64.kova`) until `dumpio::dunum` gained an unsigned
  path, which is what removed the last crash.

  The magnitude *above* u64 was the other half of the same field and is now
  stage-0's too. `strconv.ParseUint` returns `math.MaxUint64` together with a
  range error, so stage-0 keeps the saturated value in `UVal` (`Big` set, since
  it exceeds `i64::MAX`) and reports E-PARSE-022 at the literal. The Kova port
  accumulated the digits in a wrapping u64 product instead, so
  `18446744073709551616` dumped `UVal: 0` / `Big: false` and printed nothing in
  the @DIAG section: `tests/integration/test_int_lit_u64_overflow.kova` was
  `same=841 diverge=7` for that reason. `litdec::int_scan` now saturates at the
  maximum and records the overflow separately, the parser emits the diagnostic
  into dumpio's buffer (stashed by `main.kova` so it lands after the @DIAG
  header), and the fixture is byte-identical: `same=842 diverge=6 refused=24`
  over the 872 fixtures. `pkg/harness/frontend_parity_u64_overflow_test.go`
  pins the block and names the `UVal`, `Big`, span and diagnostic lines.

  The comprehension landing closed 25 refusals at once and showed how the
  refusal histogram hides shared grammar: 13 of the fixtures it unblocked never
  got past the *repeat* form (`static A: [i32; 4] = [0; 4]` is an initializer, so
  a static's array literal refused before the rest of the file was reached), and
  12 of the f-string refusals are files that only now reach the interpolated
  literal because the comprehension in front of it parses. The two divergences
  it left (`test_static_folded_init.kova`, `test_static_struct_fields.kova`) are
  one defect, not two: `A[0]` on a *capitalised* name is committed as a
  turbofish instead of an index, so `println(A[0])` dumps a bare `Ident` where
  stage-0 dumps an `IndexExpr` whose receiver is `A`. `parse_turbofish_maybe`'s
  last-upper rule fires whenever the bracket is followed by something that
  cannot continue an index expression, and `)` qualifies; that is its own goal.

  The call-argument widening landing removed 50 divergences that were never a
  parser defect at all. Every fixture that differed first on a `MatchArm.Origin`
  line (51 of them) was the host compiler miscompiling the driver: `take(x.o)`
  with `o: u8` and `take(n: i64)` was emitted as
  `call i64 @kova___take(i8 %fld.10)` against
  `define i64 @kova___take(i64 %arg.0)`, because the argument was printed at its
  own width. llc accepts that, and the callee reads the register's undefined
  upper bytes, so an `Origin: u8` holding 0 arrived as 20224 (and 2048/2304 for
  other arms). The conversion now happens at the call site through the same
  helper the explicit cast uses: `zext` for an unsigned source, `sext` for a
  signed one, and nothing at all when the argument's type already matches the
  parameter's (converting the *spelling* without the value broke three fixtures
  whose `Ok(...)` argument is an aggregate whose inferred type differs from the
  parameter's, which is how that half was caught). Pinned by
  tests/integration/test_field_widen_arg.kova and
  pkg/e2e/e2e_call_arg_widen_test.go.

  The NamedType landing fixed the largest divergence class, 93 of the 183
  divergences, and retires a span rule that had been assumed rather than read:
  stage-0 constructs `&ast.NamedType{Base: ast.Base{S: p.spanFrom(startTok)}}`
  *before* it reads the generic arguments and never widens the base afterwards,
  so `let grown: Vec<i32>` dumps a type whose span is `Vec` alone (123:20-123:23)
  and not the whole `Vec<i32>` (123:20-123:29). Building the base after the
  argument list -- which this parser did -- made every annotated generic type in
  the corpus differ, and nothing but a corpus diff could show it, because the
  node's *shape* was right. The base is now captured before the loop, the way
  stage-0 captures it, and 31 of the 93 files became byte-identical outright.

  The control-flow landing is what moved 66 files out of the refusal column:
  before it, `if`, `match`, `for`, `try`, `{` and `while`/`loop` in expression
  position all stopped at "does not cover this keyword in expression position".
  Eight of those files are now byte-identical and 50 became divergences, and the
  divergence is one known language defect rather than a parsing gap:
  `tests/acceptance/ergonomics_expression_control_flow/main.kova` now differs
  from stage-0 on nothing but the `MatchArm.Origin` line, which this compiler
  widens to 20224 where the field holds 0 (the narrow-field widening goal). A
  `while`/`loop` in value position is the one case that was *shaped* right and
  still not equal: stage-0 also reports E-EXPR-EMPTY there, and this front end
  emitted no `@DIAG` section, so the file differed on the diagnostic half.
  That half is now carried for this one diagnostic: `loop_expr` records
  E-EXPR-EMPTY at the keyword with stage-0's message, the parser writes it into
  dumpio's buffer, and `main.kova` stashes it across the AST dump and prints it
  under `@DIAG`. A loop in *statement* position still reports nothing, because
  it has no value to deliver. Measured over the 872 fixtures with both sides
  built from this tree, `tests/integration/test_for_expr_loop_position.kova`
  moved from diverge to same (`same=842 diverge=6 refused=24`, from
  `same=841 diverge=7 refused=24`), and it was pruned from the permit list.

  The malformed-`where` landing carries the first parser diagnostic through that
  section. stage-0 reports E-WHERE-PARSE and recovers when a `where` clause
  states no constraint, and `compiler/parser.kova` built the very same AST
  without the diagnostic, so `tests/integration/test_where_malformed.kova`
  differed on `@DIAG` alone. `parse_where_clauses` now records the diagnostic at
  exactly stage-0's two sites - the `where` keyword when no clause follows it
  (`where {`, `where ;`, end of input), and the clause's own span when the
  clause names a target but no bound and no predicate (`where T`) - with
  stage-0's message, into `dumpio`'s buffer; `main.kova` stashes that buffer
  across the AST dump and prints it under `@DIAG`, in both emitting modes. The
  recovery itself is unchanged and now held to the reference: measured over the
  872 fixtures with both sides built from this tree, the fixture moved from
  diverge to same (`same=842 diverge=6 refused=24`, from `841/7/24`), and it was
  pruned from the permit list. `pkg/harness/frontend_parity_where_test.go` pins
  the whole block for both shapes, a malformed second clause of a list, and the
  two well-formed spellings that must stay silent.

  records no such diagnostic, so the file differs on the diagnostic half.

  The function-type production also carried the language defect the generics
  goal tracks: `let mut ret: Vec<ast::Type> = one_type(unit_type())` followed by
  `if at("->") { ret = one_type(parse_type()) }` is the conditionally reassigned
  `let mut` Vec local, and it left the `FnType` holding a dangling element, so
  *every* dump of a `fn(..) -> ..` type segfaulted the driver. Built in two whole
  branches instead, that class is gone: the corpus crashes fell from 4 to 1, and
  the files that used to die before printing a byte
  (`test_decorator_arg`, `test_decorator_cycle`, `test_decorator_type`,
  `test_int_lit_u64_into_i64`) now dump cleanly.


  Three span rules were wrong and are now the ones stage-0 uses. A node that
  stage-0 constructs through its opening delimiter -- a tuple, array, enum or
  struct *pattern*, and a struct *literal* -- is built with `spanFrom(startTok)`
  at that point, before its elements are parsed, so the base covers only the
  opener: `let (a, b) = pair` dumps a `TuplePattern` whose span is the `(` alone,
  and `Point { x: 3 }` dumps a `StructLit` base that ends where the first field
  name begins. Computing those bases after the elements (as this parser did)
  makes every one of them run to the closing delimiter, which is why 46 corpus
  files moved from a divergence to a byte-identical dump when it was fixed. A literal
  pattern's base is the literal token's own span, not `spanFrom`, so
  `let 1 = x` stops at the token's end. And a block or statement wrapped around
  an arm's single expression inherits that expression's *own* base
  (`span_of_expr`), which for every postfix node starts at its operator -- a
  `CallExpr` at its `(`, not at the callee.

  The largest refusal groups name the grammar still missing, in the order the
  script prints them, measured over the 857 corpus files with both sides rebuilt
  from this tree by `scripts/parity-corpus.py --rebuild` (`same=729 diverge=80
  refused=48 crash=0`; the report header names `bf5a54f (dirty)` because the
  measurement is of the working tree that is this commit): “this expression”
  (16), an escape sequence in a string literal (12), a backslash in an
  interpolation body (4, the f-string guard below), a byte-string literal (4), a
  type-argument list in a pattern (3), a field access (2), a pattern (2), and one
  each for a `const` declaration in statement position, an empty angle-bracket
  type-argument list, a `}` that closes no interpolation, the token `{`, and an
  `async` statement. One group is down by five of its seven files, the field
  access, and seven earlier groups are gone outright —
  a keyword in expression position (was 76), f-string interpolation (was 231),
  closures (was 42), the array repeat form (was 10), the four comprehension forms
  (24 together), `if let` (7) and the token `>` in an angle-bracket type list
  (was 8) now all parse — and the pattern group is down to the type-argument list
  inside a pattern that is still refused.

  The keyword-as-member landing closed the last field-access refusal but one, and
  the largest single file in the corpus. A `.` settles what follows it: nothing
  but a member name can, so stage-0 keeps a list of keywords that may name a
  field or a method (`isKeywordUsableAsField`, thirty-one spellings from `type`
  to `extern`) and builds the same `FieldExpr` — or `MethodCallExpr` with its own
  optional turbofish — that an identifier would build. This driver demanded
  `IDENT` and refused the rest, which is why `test_derive_push_type.kova`, a
  derive macro reading `first.type` through `push_type`, could not be parsed at
  all. Measured with both sides rebuilt from this tree by
  `scripts/parity-corpus.py --rebuild` (857 files): `same=730 diverge=80
  refused=47 crash=0`. The same command over a `git worktree` pinned at the
  parent commit `e213117` reports `same=728 diverge=81 refused=48 crash=0`, and
  comparing the two `--json` row sets per file names exactly two files whose
  classification moved: `test_derive_push_type.kova` (refused -> same), which is
  this change, and `tests/integration/test_vec_algorithms.kova` (diverge ->
  same), which was the flapping fixture of the determinism goals on a driver of
  that vintage and not a result of this change — six runs of this driver on it
  gave six hashes
  (968adeeb/c5f59bfe/a3951e62/7657bed9/c1e0a19b/a3ddb52b) and four runs of the
  `e213117` driver gave three (968adeeb/7c1525c6/e0fb616f/968adeeb) against a
  reference hash of 968adeeb, so it agrees with stage-0 whenever the parse happens
  to be warm. Excluding that one, the delta is exactly the derive fixture, which
  is why the `same` column reads 730 here and 729 in a run that caught the flap in
  its `diverge` column. `refused` falls 48 -> 47 and the field-access group
  2 -> 1 in the two histograms; the
  remaining refusal is `test_tuple_nested_field_float.kova`, whose `x.0.5f32` is
  a *float* in field position and is supposed to stay refused (stage-0 reports
  E-PARSE-006 for it, and the split-float rule that reads `c.0.0` declines a
  suffixed text for exactly that reason).

  The order of the postfix arms is the part that is easy to get wrong, so it is
  worth stating: tuple index (`INT`), then the split float of `t.0.0`, then
  `.await` as an `AwaitExpr` — `await` is on the usable list *and* is the async
  postfix, so asking the keyword question first would turn `f().await.type` into
  a field named `await` — then the keyword-as-field arm, then `IDENT`, and only
  then the refusal. The identifier and keyword arms now share one construction
  (`dot_member`), because two copies of a span rule and of the
  argument-list/turbofish rule are two chances to drift. `pkg/harness/
  frontend_parity_keyword_fields_test.go` pins each of those orders in `MODE
  both` against stage-0 — the whole list one field access per keyword, the
  derive shape, chained keyword members, a keyword method call, a keyword method
  call with a turbofish, `await` before a keyword, the three identifier shapes
  that were lifted into the shared construction, and the three keywords that are
  deliberately *not* usable as members (`loop`, `try`, `dyn`), which stay
  E-PARSE-006 on the reference side and refusals here — plus the derive fixture
  itself byte for byte, so the file the goal names cannot regress.

  The angle-list landing closed the last `>`-in-a-type-list refusal, and the
  match-arm span rule closed with it. Measured with one baseline driver built
  from `d6366de` in a `git worktree` and one from this tree, over the same 857
  paths, with `--json` from both and the two row sets compared per file: ten
  files moved from refused to byte-identical and seven from diverge to
  byte-identical, so `refused` fell 63 -> 53, `diverge` 87 -> 80 and `same` 707
  -> 724. The baseline in that comparison is `same=707 diverge=87 refused=63`,
  not the `706/88/63` the paragraph above records, and the difference is the
  one flapping row: `tests/integration/test_vec_algorithms.kova`, the fixture the
  caveat above records as flapping at that base, sat in `same` for the
  baseline and in `diverge` for the first run over this tree. Two consecutive
  `--rebuild` runs over the landed
  tree therefore report `same=723 diverge=81` and `same=724 diverge=80` with
  `refused=53` and the same fixture, still flapping on that tree, as the only
  difference, which is why the count is quoted here as
  `same=723-724 diverge=80-81 refused=53`. The ten
  are the eight
  fixtures that spell `::<..>` — the three integration constructors with their
  arity, nested, generic-function and cross-module variants, plus the two
  acceptance programs — and `test_match_guards.kova` and
  `test_match_semantics.kova`, which had been stopping on the same `>` token
  inside a *type* written in the arm they end. The seven are the arm-span rule:
  stage-0 ends a `MatchArm` at `body.S.End`, the body block's own end, not at
  the token the cursor happens to sit on, and the two differ whenever the block
  was synthesised around a single expression whose span stops before the cursor
  (`Ok(o) => match o { .. }` builds the match's base right after its `{`), so
  `program1_generic_constructors`, `program6_stdin_eof_loop`,
  `test_generic_ctor_explicit`, `test_io_eof_nested_match`,
  `test_match_arm_block_if`, `test_match_arm_block_if_no_value` and
  `test_zero_sized_return` now dump byte-identically.

  Two shapes drive the production itself, and both are places where a plausible
  reading differs from stage-0's. `Enum::<T>::Variant` keeps consuming the path
  segments that follow the list and then stops — stage-0 breaks out of its path
  loop there rather than re-testing for another `::<` — so the list hangs off a
  path that continues past it. And a nested list's `>` and the enclosing list's
  arrive as one `>>` token, which is split in *type* position by
  `parse_type_body` (it consumes the `>>` as this list's close and pushes a
  synthetic `>` back for the enclosing list, carried in `ps_vgt` and honoured by
  `at()`/`bump()`/`cur_start()`) but *swallowed* at an angle list's own
  terminator, mirroring stage-0's `if !closed && p.check(OpShr) { p.advance() }`.
  `Ok::<Vec<i32>>(1)` closes on the split and `Ok::<Vec[i32]>>(1)` on the
  swallow; both are byte-identical, and both are pinned.

  Three shapes are refused rather than ported, because stage-0 accepts the file
  and reports a diagnostic this parser has no sink for: an empty list
  (`Ok::<>(1)`, E-PARSE-021), two lists on one path (`Ok::<i32>[i32](1)`,
  E-PARSE-021) and a list after `self`/`Self` (`Self::<i32>(1)`, E-PARSE-006 —
  stage-0's `self` branch expects a path segment after every `::`, so the shape
  is outside the grammar on both sides). `A::<7>(1)` needs no guard: stage-0's
  own value-argument arm calls `parseExpr`, which reads `7 > (1)` as a
  comparison and then wants a `>` that is not there (E-PARSE-006), and the port
  stops on the same token. The refusal half is therefore recorded where the
  divergence is: `pkg/harness/frontend_parity_angle_lists_test.go` compares six
  programs byte for byte (including the two `>>` shapes and the untouched
  `a < b`), asserts the argument *counts* a dump-only diff could not isolate
  (`TurbofishTypeArgs: [2]`, `TurbofishArgs: [2]`), and holds each of the three
  refusals to its exit code, its message and stage-0's diagnostic code.
  `TestFrontendParityRefusesOutsideSlice` moved off the angle fixture, which is
  now one of the eleven curated fixtures this landing added to
  `frontend_parity_ast_test.go`, and names a byte-string literal instead.

  The postfix-tail landing closed the rest of the field-access group and, with
  it, the last postfix refusals: `c.0.0` and `expr.await`. Both are cases where
  what follows the `.` is a token the lexer could not classify as a name.
  `c.0.0` arrives as `c` `.` FLOAT("0.0") because the number rule cannot know
  that the digits after the second dot continue a tuple-index chain rather than
  form a fraction; the parser splits such a token into two `TupleFieldExpr`s
  when both sides of its dot are plain decimal digit runs, giving each index a
  span over its own digits (`span_between`, the one place a node's two ends both
  fall inside one token), and leaves a genuine float to the field-access refusal
  - `x.0.5f32` and `x.0e3` are still refused, because stage-0 answers them with
  E-PARSE-006 and this parser has no diagnostic sink. `expr.await` is the
  postfix spelling the async PRD writes: `await` is a keyword *and* a usable
  field name, so the arm has to sit before the field arm, the node's base is the
  `await` token's own span, and the postfix loop continues, which is why
  `f().await.value` and `f().await.next()` parse.

  Measured over the same 857 paths with both sides rebuilt from this tree:
  `same=729 diverge=80 refused=48 crash=0`, against `same=723 diverge=81
  refused=53` at `bf5a54f`. Five files moved from refused to byte-identical -
  `test_tuple_nested_field`, `test_tuple_nested_field_range`,
  `test_tuple_ref_field`, `test_async_await_spellings` and the acceptance program
  `p4_01_async_await` - and one moved between `diverge` and `same`,
  `tests/integration/test_vec_algorithms.kova`, which was the flapping fixture the
  caveat above records and not a result of this change. `test_tuple_nested_field_float`
  is still refused, correctly: stage-0 reports E-PARSE-006 for `x.0.5f32`, so a
  node built here could not diff clean.

  The goal that prompted this landing named two groups, and one of them was
  already closed before the landing: it reported "the token `]` here" on seven
  fixtures, but at `bf5a54f` six of those seven (`test_array_index_i32`,
  `test_string_index`, `test_index_ref`, `test_compound_assign_single_eval`,
  `test_while_let`, `ergonomics_match_guards`) were already byte-identical and
  the seventh, `tests/acceptance/ergonomics_slicing/main.kova`, was a divergence
  and not a refusal. Every slice tail those files use - `v[..]`, `v[..1]`,
  `v[1..]`, `v[0..=1]`, `v[..=1]`, `v[1..3..2]`, `s[..0]` and a plain `v[i]` -
  parses, so that half needed a pin rather than a production:
  `pkg/harness/frontend_parity_postfix_test.go` now holds each shape, counting
  the nodes because a byte diff alone cannot say which tail was read.

  The divergence in `ergonomics_slicing/main.kova` was *not* a slice-tail parse
  difference either, contrary to the sentence this chapter used to carry, and it
  is no longer a divergence: its first differing node was the `X` of an
  `ExprStmt` for `println(head)`, which this driver dumped as the `Ident` for a
  `Vec::new[i32]` written thirty lines later - one element slot holding a node a
  later allocation had built, which is the allocator defect the caveat above
  records and not a grammar gap. Measured with both sides built from the tree
  that zeroes `gc_alloc`, the whole `MODE both` block is stage-0's byte for byte:
  eight separate runs of the driver on that file, and three parses of it inside
  one process, all produced the one hash `frontdump` produces. Measured the other
  way, with the parent commit's `gc.kova` (the `malloc` version) in an otherwise
  identical `std` tree and the same compiler, the file diverges first at block
  line 1476 - stage-0's `CallExpr` against the driver's `Ident` - so the grammar
  half was already right and the fixture was measuring the allocator. Both
  directions are pinned by `pkg/harness/frontend_parity_repeat_dump_test.go`,
  which parses that file, its 13-line cut-down, `test_compound_assign_deref.kova`
  with its 14-line cut-down, and the two fixtures that used to flap, three times
  apiece *inside one process*, and requires every block to equal both its
  neighbours and stage-0's: the run-to-run half is what the flapping fixtures
  violated, and a test that parses each file once cannot see it.

  The f-string landing is the largest single step this corpus has taken, so it
  is worth recording what happened to the 231 files rather than only the total.
  Measured with one baseline driver built from `f1fdd70` in a `git worktree` and
  one built from `9332cf6` in another, over the same 857 paths, with `--json`
  from both and the two row sets compared per file: 199 became byte-identical,
  22 now parse cleanly but diverge, and 10 are still refused, against a baseline
  of `same=507 diverge=66 refused=284 crash=0` (three consecutive baseline runs
  printed those three numbers). Both halves of that split are +/- one fixture
  rather than exact, because two files moved between `same` and `diverge` from
  run to run even on one binary. `tests/integration/test_vec_algorithms.kova`
  produced 7 distinct dumps in 8 baseline runs, 2 of them byte-identical to
  stage-0, and 5 distinct dumps in 8 runs of the f-string driver, 4 of them
  identical (a second sample of the same eight runs gave 3 distinct dumps, 6 of
  them identical, which is why no ratio is quoted here);
  `tests/acceptance/program2_user_enums/main.kova` - one of the 231 -
  matched stage-0 in 4 of 6 runs of that driver. The same pairing therefore also
  reads `508/65/284` and `200/21`, and that is the reading the 9332cf6 message
  quotes: neither figure is wrong, but neither reproduces without the other. The
  10 are guards and other gaps, not the f-string: 4 are `a backslash in an
  interpolation body`, 1 is a `}` that closes no interpolation (stage-0 makes
  that E-FMT-BRACE, which is a @DIAG the parser does not carry), 3 are
  an escape sequence inside a literal run, and 2 are unrelated (an
  angle-bracket `>` and an `async` statement). None of the 231 crashes.

  The 22 divergences are the honest cost of the change: they are files that used
  to stop at their first f-string and now parse far enough to reach the next
  gap, not one of them became a refusal for a different construct, and
  `crash=0` on both sides. That is narrower than what this paragraph used to
  claim - "no fixture that was byte-identical at `f1fdd70` stopped being so" -
  because a per-file diff can only support that for the run it was printed from:
  the flapping fixture above is `same` at `f1fdd70` in some runs and `diverge`
  in others, so the diff behind the 9332cf6 message found exactly one
  `same`-to-`diverge` file (that one) and the diff behind this paragraph finds
  none, and the difference between them is not a change in the parser. What the
  next gap *was* is measurable too, and worth naming, because "they reach the
  next gap" invites the reader to imagine twenty unwritten productions: of the
  21 files that differ in the run classified here, 20 differ first on a
  *declaration's base span*, of exactly the shape the body-less `FnDecl` rule
  above records - `S: 3:5-3:12` from stage-0 against `S: 3:5-4:1` from this
  driver in `test_trait_basic_dispatch`, whose node is the `TraitMember`'s
  `FnDecl`: stage-0 ends `fn draw` at the name, this parser ran on to the first
  token of the following line - and the one that is not is
  `tests/integration/test_int_lit_u64_magnitude.kova`, whose first differing
  line is a `CallExpr` against an `IntLit`, i.e. a large literal magnitude that
  no grammar would change. 21 of the 22 measure `same` at `4b4bbe9`, where that
  span rule landed. So `diverge` rose 66 -> 88 while `refused` fell 284 -> 63,
  and the divergences are one span rule, one literal and one flapping fixture -
  flapping then, closed by the allocator fix recorded above - rather than a
  backlog. A divergence is at least measured per file and named by
  its first differing line; a refusal tells the next reader nothing about what
  is inside the file.

  The pairing reproduces from a clean tree in four commands and one comparison -
  each side built from its own worktree, then the two row sets diffed by file
  (every row is `{file, kind, msg}`):

  ```
  git worktree add --detach /tmp/base f1fdd70
  git worktree add --detach /tmp/fstr 9332cf6
  (cd /tmp/base && scripts/parity-corpus.py --rebuild --build-dir /tmp/pb --json /tmp/base.json)
  (cd /tmp/fstr && scripts/parity-corpus.py --rebuild --build-dir /tmp/pf --json /tmp/fstr.json)
  python3 - /tmp/base.json /tmp/fstr.json <<'EOF'
  import json, collections, sys
  b = {r["file"]: r["kind"] for r in json.load(open(sys.argv[1]))["rows"]}
  f = {r["file"]: r["kind"] for r in json.load(open(sys.argv[2]))["rows"]}
  print(collections.Counter((b[k], f[k]) for k in b if b[k] != f[k]))
  print([k for k in b if b[k] == "same" and f.get(k) != "same"])
  EOF
  ```

  which prints `Counter({('refused', 'same'): 199, ('refused', 'diverge'): 22})`
  and the fixtures that lost `same` (`[]` here, the flapping one on the run the
  message quotes), and the flap itself with eight runs of one path through each
  driver against one run through stage-0:

  ```
  printf 'MODE both\n%s\n' "$PWD/tests/integration/test_vec_algorithms.kova" | /tmp/pb/frontdump | md5sum
  for i in $(seq 8); do printf 'MODE both\n%s\n' "$PWD/tests/integration/test_vec_algorithms.kova" | /tmp/pb/kfront 2>/dev/null | md5sum; done | sort | uniq -c
  ```

  which prints one reference hash and then a histogram of eight dumps - 7
  distinct with 2 matching in the sample quoted above, and a different split on
  the next sample, which is the point.

  The production itself is the only one in this parser that re-enters the
  lexer: `parse_interp_string` walks the token's bytes once, `{{`/`}}` collapse
  to one brace, and each `{...}` body is split from its optional `:spec` and
  re-lexed from the file at the body's own offset (`lexer::tk_push`,
  `lex_range`, `tk_pop`), so an expression inside an interpolation carries the
  line and column the reader wrote. Two consequences are easy to get wrong and
  are both visible in the dump: every `InterpPart.Span` is the *whole* token's
  span rather than the part's own, and an absent format spec carries the zero
  span `0:0-0:0@0-0` while a present one carries the span of the spec's own
  bytes, which are not a token at all. `pkg/harness/frontend_parity_interp_test.go`
  pins one fixture with all seven corpus forms in `MODE both` byte for byte and
  then asserts the shape a diff of a *different* bug would not notice: both
  halves of a part, both spec spellings, the collapsed `{{n}}` run and the zero
  format span.

  Where a body starts is not this walk's private business. `compiler/lexer.kova`
  recorded every body's opening offset while it scanned the token itself
  (`bg_pend`/`bg_commit`, read through `tk_body_count`/`tk_body_off`), and
  `parse_interp_string` now checks the walk against that table: a body the lexer
  did not record, a body at an offset it did not record, or a body it recorded
  that the walk never reached refuses the file instead of dumping a node built
  from a different body. Before that check the table was written but unread by
  the front end - each side was self-consistent, so the two could disagree
  silently with only the *dump* differing. `pkg/harness/interp_body_test.go` is
  the other half: it runs `compiler/bodymap.kova` over three fixtures (a `:spec`,
  a nested struct literal inside a body, and an escaped `{{`), compares every
  `B`/`O` line with stage-0's `Token.BodyOffsets`, and compares every re-lexed
  body's `t` lines with pkg/lexer over a sub-source - kind and all six span
  fields. Measured load-bearing both ways: recording `bg_pend(lx_pos + 1)` fails
  it on `test_interp_format_spec.kova` (`O 43 0 1530` against `O 43 0 1531`),
  and moving bodymap's re-lex one byte in fails it on the same file's
  `R 43 0 2` against `R 43 0 0`.

  Two cases are refused rather than ported, because stage-0 walks the token's
  *decoded* value while this walks the file's bytes, and in exactly these two
  the body it would re-lex is not the body stage-0 re-lexed: a literal run whose
  decode spells a brace (`\{`, `\x7B`, `\u{7B}`), and a body holding a
  backslash outside a nested quoted literal (a backslash *inside* one is safe,
  because the lexer copies a nested literal byte for byte). A refusal is honest
  there; a node built from different text would not be.

  The keyword class is worth recording as closed, because two of the keywords it
  was named after turn out to have no expression production in stage-0 to port:
  `comptime` is an item and *statement* keyword only (`comptime if`, `comptime
  for`), and a bare `comptime expr` is not grammar stage-0 accepts -- probed,
  stage-0 dumps a unit for the `comptime` token and the rest of the line as a
  separate statement, so there is no node to reproduce. What stage-0 does
  dispatch on in expression position -- `move`, prefix `await`, `try`, `panic`,
  the `nova` root, `self`/`Self`, and `name!(...)` -- parses here and is
  byte-identical. `try` is one node (`ast.TryCatch`) serving both statement and
  expression position, as stage-0's single `parseTryCatch` is; both spellings
  compare equal.

  The macro invocation was the silent one, and it is why an exit code is not a
  parity check. A `name!(...)` in expression position used to be read as a path:
  `foo!(1)` dumped an `Ident` "foo" and leaked the `!(1)` into a following
  statement, so the file exited 0, its refusal count did not move, and its dump
  differed from stage-0. stage-0 tests for the `!` *before* it consumes the
  identifier (pkg/parser's parsePrimary, on TokenIdent and the `nova` root
  only), and `parse_macro_call` ports that check with all three delimiter pairs
  and comma-separated arguments; tests/integration/test_proc_macro.kova is
  byte-identical as a result. The macro *declaration* body was the other half --
  inside a body `$name` is a substitution variable, which parse_primary had
  never learned -- and it was the largest single cause inside what was then a
  16-file "this expression" bucket. It has since landed, and the two paragraphs
  after the keyword fixture describe it and the two productions its own fixtures
  needed on the way.

  `pkg/harness/frontend_parity_keywords_test.go` pins the whole class in one
  curated fixture compared byte for byte in `MODE both`: `move`, prefix `await`,
  both `try` positions, `comptime if` and `comptime for`, the `nova` root,
  `self`/`Self`, and two macro invocations. It asserts the `MacroCallExpr`
  *count* (2) as well as the dump, because the path-reading path parsed cleanly
  and produced zero of them.

  The `$` arm itself is three productions behind one `if at("$")` in
  `parse_primary`, because stage-0's OpDollar dispatch has three shapes and only
  one of them is a macro *call*. Inside a body `$name` is an `Ident` spanning
  from the `$` to the *start of the following token* -- in
  `frontend_parity_macros_test.go`'s fixture `$a + $b` dumps its `$a` as
  3:5-3:8, not 3:5-3:7 -- and `$($name ...)sep*`/`sep+` is a `MacroRepeatExpr`
  whose `Var`, `Separator` and `Body` are stage-0's fields. A repetition's
  template is the captured variable extended by stage-0's `parseAddFrom`
  (`continuePostfix` -> `continueBinaryFrom` -> `parseAddFrom`), so a template
  may carry `+`/`-` links and nothing looser, and each link's `Base` is the
  zero-width span that loop builds at the token after its right operand --
  reproduced literally rather than corrected, because the dump prints it.
  Outside a body `$name!(args)` is a `MacroCallExpr` whose base starts at the
  `$`; `parse_macro_call_tail` is shared with the `name!(args)` spelling so the
  two cannot drift apart in their argument handling. The arm is pinned by
  `pkg/harness/frontend_parity_macros_test.go`, whose fixture writes `$a + $b`, a
  `,`-separated `*` repetition, a `,`-separated `+` repetition, a repetition
  around an arithmetic template (`[$($x + 1),*]`), a block body and a
  `$name!(...)` invocation, and which asserts the `MacroDef`, `MacroRepeatExpr`,
  `MacroCallExpr`, `MacroParam` and separator counts plus the substitution's span
  as well as the byte comparison -- because a parser that read the `$` as
  punctuation exits 0 and only the dump would notice.
  Eight fixtures left the refusal column for it and every one is byte-identical
  in `MODE both`: `test_macro_basic`, `test_macro_arithmetic`,
  `test_macro_hygiene`, `test_macro_hygiene_shadow`, `test_macro_repetition`,
  `test_macro_repetition_array`, `user_macro_xmod/macros.kova` and
  `test_private_module_helpers`. The last one needs a second production to parse
  at all, which is the next paragraph.

  The same landing carries two productions the macro fixtures needed on the way,
  and both are visible in the counts below, so they are named here rather than
  left to look like free movement:

  * a `*` that begins a line and is followed on that line by an assignment
    operator starts a *statement*, not a multiplication
    (`star_starts_assignment_statement`, consulted from `mul_op`). Without it
    `let p = &mut n` / `*p = 5` reads as `&mut n * p` and the `=` has nothing to
    attach to, which is why `test_private_module_helpers` (whose body stores
    through `*p`) and three other pointer-store fixtures were refused. Four
    corpus files left the refusal column for it and all four are byte-identical.
  * a body-less `FnDecl`'s base is pinned right after the name, the way stage-0
    sets `fn.S = spanFrom(startTok)` and only re-spans a function that has a
    body. This is not an `extern`-only rule: a trait or `impl` member written
    `fn f(self) -> i32;` is the same node, and 66 corpus files -- traits, impls,
    `where` clauses, dyn-trait programs, `From` conversions and the overload
    fixtures among them -- were diverging on exactly that span
    (`S: 10:5-10:12` from stage-0 against `S: 10:5-11:5` from this parser, i.e.
    the whole signature and its `;`) and are byte-identical now.

  No corpus file dies on a signal at commit `feb128a`: the script measures
  `same=507 diverge=66 refused=284 crash=0` over the 857 files (the +/- one
  fixture the residue line above records is the driver nondeterminism that
  caveat tracks), and the per-file refusal sweep - one driver process per
  fixture, so every parse is a cold one - reports 573 parsed, 284 refused
  cleanly and 0 crashed. The SIGSEGV class this chapter used to track is closed,
  and the fixtures it named are the evidence: `test_decorator_arg.kova`,
  `test_decorator_cycle.kova`, `test_decorator_type.kova` and
  `test_int_lit_u64_into_i64.kova` each print a full block today, ten runs apiece
  with no signal, because the parser learned the grammar they use rather than
  dying on it.
  What could still kill the driver was *nesting depth*. It runs on the machine
  stack, so 157 nested parenthesised expressions, 310 nested `!`, 362 nested
  `Vec[..]`, 598 nested `match`, 628 nested `if` and 670 nested blocks exhausted
  that stack and the process died with SIGSEGV - empty stdout, empty stderr -
  which is why such a file could only ever appear as an unclassified `crash`
  count rather than as a refusal. Those are the *first* depths that died; the
  deepest that finished is one less in every case (156/309/361/597/627/669), and
  the header of `pkg/harness/frontend_parity_depth_test.go` records that
  spelling, so the two lists are one measurement quoted two ways and must not be
  read as disagreeing. The boundary is a property of the shape as much as of the
  machine - re-measured on a driver built from feb128a, a nested `match` dies at
  595 inside a braced arm but at 133 as a bare arm expression - so every shape
  pinned below is built far past its number rather than one level past it.
  The same is true in kind, not degree, for the iteratively built
  chains: `a.b.b...` and `1+1+...` recurse once per link, so a single expression
  with twenty thousand of them died too. stage-0 is a Go program with a growable
  stack and renders all of these, so this is a limitation of the port and not of
  the grammar; the honest answer for a file this parser cannot finish is a
  verdict. `deepen()` in compiler/parser.kova charges one level per recursive
  descent into an expression, type, statement, block or pattern and one per
  binary or postfix chain link, and refuses past 100 - exit 2 naming this
  chapter, with no block on stdout - so the file can be classified. It refuses
  nothing the corpus contains: the counts above are unchanged by it.
  `pkg/harness/frontend_parity_depth_test.go` pins both halves, because either
  one alone can be satisfied dishonestly: six deep shapes (parens, unary,
  blocks, `Vec[..]`, field chain, binary chain) must refuse with the depth
  message rather than die (against the unguarded driver they fail with
  `died on segmentation fault`), and 20 000 sibling statements, 4 000 sibling
  array elements and 40-deep nesting must still parse byte-identically to
  stage-0 - a counter that accumulated across siblings instead of along the path
  would refuse those, and a limit set high enough to accept the deep shapes
  would not protect the stack.

  One crash class is fixed rather than diagnosed: a float literal used to abort
  the driver inside glibc `strtod`, because `float_value` passed its own source
  buffer as the `char **endptr` out-parameter, which glibc writes through. The
  failure was `Fatal glibc error: strtod_l.c:1499 (____strtod_l_internal):
  assertion failed: numsize == 1 && n < d`, before a byte of the block was
  printed, on every file
  holding a float literal. The copy now lives in a reused module static and the
  out-parameter is null.
  Two tests hold that argument in place, because nothing else in the suite would
  notice it going back: the token half of the protocol never calls `float_value`,
  most fixtures hold no float at all, and this script reports a dead driver as a
  `crash` count rather than as a failure. `TestFrontendParityFloatLiterals`
  (`pkg/harness/frontend_parity_float_literals_test.go`) compares four corpus
  fixtures - twelve spellings in one file, `f32` literals widened to `f64`,
  fractions in arithmetic position, `f32` and unsuffixed literals side by side in
  an array - byte for byte with stage-0 in `MODE both` and `MODE ast`, and fails
  naming the glibc assertion if stderr holds one; `TestDriverParsesEveryFloatSpelling`
  does the same for one synthetic file of seventeen spellings the corpus does not
  contain, up to a 200-digit mantissa, which is the input that takes strtod's slow
  bignum path where the assertion lives. Reverting the one argument makes the
  synthetic test fail with exactly that message, which is how the guard was
  checked. Measured at feb128a with both sides built from that tree, and counting
  a file as holding a float literal when stage-0's AST contains an `ast.FloatLit`
  node, 33 of the 857 corpus files hold one: 19 parse cleanly, 14 are refused and
  none crashes. Every refusal is grammar other than floats -- 13 stop at an
  interpolated f-string and one (`test_tuple_nested_field_float.kova`, whose
  `x.0.5f32` is a genuine float in field position) at the field-access refusal
  that case is meant to get -- so a float literal no longer stops a fixture from
  being measured at all. The definition is part of the number: a token-level one
  (a `FLOAT` token in the stream) counts 35 files with the same 19 parsed but 16
  refused, because three of its extra files hold a `FLOAT` that is a tuple index
  and not a literal (`t.0.0` in `test_tuple_nested_field.kova`, `c.0.5` in
  `test_tuple_nested_field_range.kova`, `r.0.0` in `test_tuple_ref_field.kova`),
  while `test_runtime_format_in_kova.kova` is in the AST set alone because its
  `FloatLit` is re-lexed from an interpolation body and so has no top-level
  `FLOAT` token. Either triple reproduces from this tree with both sides built
  from it (`go build -o /tmp/frontdump ./cmd/frontdump`,
  `./kova build compiler/main.kova -o /tmp/kfront`):

  ```
  find tests/integration tests/acceptance -name '*.kova' -type f | sort > /tmp/corpus
  (printf 'MODE ast\n'; cat /tmp/corpus) | /tmp/frontdump |
    awk '/^@@FILE /{f=$2} /^ *FloatLit$/{print f}' | sort -u > /tmp/float
  while read -r f; do printf 'MODE both\n%s\n' "$f" | /tmp/kfront >/dev/null 2>&1
    echo $?; done < /tmp/float | sort | uniq -c
  ```

  which prints `19 0` and `14 2`; swapping `MODE ast` for `MODE tokens` and the
  `awk` rule for `/^t [^ ]* FLOAT( |$)/` gives the token triple, `19 0` and
  `16 2`.

  Two divergence classes accounted for most of the rest, and both are now
  closed on the host side. A declaration's generic parameter list used to be the
  one from a *later* declaration (measured on
  `tests/integration/test_const_generics.kova`, where `fn dot[const N: i32]`
  declared `N` at 17:14 but dumped the parameter declared at 32:18): that was the
  conditionally reassigned `let mut Vec` host miscompile, so the
  `let mut generics = new_generics(); if at("[") { generics = ... }` sites lost
  the list they had just built. With the emitter fix in place the fixture's whole
  `MODE both` block (2186 lines) is byte-identical to `frontdump`, so the class
  is gone; the branch-per-shape style at those sites is kept for clarity, not
  because the reassignment would still lose the value.

  The other was a backend defect, not a parser one: a `u8` struct field widened
  to a wider integer read the wrong bytes, so `MatchArm.Origin` (a `u8` alias)
  dumped `2048` or `2304` where stage-0 dumps `0`. Measured independently of the
  parser at the time - `struct S { a: i64, o: u8, b: i64 }` with `take(x.o)` and
  `fn take(n: i64)` printed `780954368` for a field holding `0`. The argument is
  now widened at the call site (`zext` for an unsigned source, `sext` for a
  signed one, nothing when the types already match), and the same probe prints
  `0` and `7`; the four fixtures that differed only on that line are expected to
  be byte-identical now, which the next full corpus pass should confirm rather
  than assume.


The statement-position `const` refusal is closed. stage-0 does not stop at one:
`parseConstStmt` records E-PARSE-003 at the `const` token, parses the name, an
optional annotation, an optional initialiser and an optional `;` for recovery,
and returns nil, so the block keeps only the statements around it.
compiler/parser.kova's block loop now calls `const_stmt_recover`, which does the
same and writes the diagnostic through the @DIAG sink (`diag` into dumpio's
buffer, stashed by main.kova across the AST dump), and `tests/integration/
test_const_item_local.kova` is `same` instead of refused. Measured with both
sides built from this tree: `scripts/parity-corpus.py --why
tests/integration/test_const_item_local.kova` reads `refused` before - the
driver's message named the `const` declaration in statement position - and
`same` after, and the whole-corpus sweep reads `842 of 872 fixtures
byte-identical to stage-0, 7 permitted to differ (0 of them unstable, goal #69),
23 refused cleanly` on the tree the landing was measured on (one fewer refusal,
same agreements). The merged tree at this commit measures `849 of 872
fixtures byte-identical to stage-0, 0 permitted to differ, 23 refused cleanly`:
the extra agreements are other landings that came in with main, not this one.
pkg/harness/frontend_parity_const_stmt_test.go pins six spellings - typed,
untyped, no initialiser, no trailing `;`, between two statements and in a nested
block - each byte for byte against stage-0, with the E-PARSE-003 line at the
`const` token and no `ConstDecl` node in the dump.

The @DIAG sink's first entry closed `test_try_catch_no_handler.kova`, one of
the permitted divergences. stage-0 does not refuse a `try` that has neither a
`catch` nor a `finally`: it builds the ordinary `TryCatch` and records
E-PARSE-006 at the body block's span. This parser built the same node and
printed an empty @DIAG, so the fixture differed on exactly that one line. `diag`
in compiler/parser.kova now writes the protocol's
`d <CODE> <span> "<message>"` line into dumpio's buffer, main.kova stashes it
across the AST dump and prints it after the @DIAG header (the stash the sema
mode already uses), and the try production records E-PARSE-006 when both its
`catches` and its `finally_` are empty. Measured with both sides built from this
tree: `scripts/parity-corpus.py --why
tests/integration/test_try_catch_no_handler.kova` reports `same` (it reported
`diverge` before), and the whole-corpus sweep reports `842 of 872 fixtures
byte-identical to stage-0, 6 permitted to differ (0 of them unstable, goal #69),
24 refused cleanly`. The name is pruned from
pkg/harness/testdata/parity_corpus_divergences.txt, and
pkg/harness/frontend_parity_try_test.go pins both directions - the unhandled
forms in statement and expression position and a nested one inside a handler
carry the line, the handled ones carry none - because a sink that emitted it
unconditionally would pass a one-sided test. This is one diagnostic, not the
@DIAG half: the other permitted divergences are unchanged.

### Reference-side requirements the corpus exposed

Two defects in the reference side had to be fixed before a corpus-wide diff
could mean anything:

* `pkg/frontdump` could not render a file holding a float literal:
  `ast.FloatLit.Value` is a `float64`, `isScalar` did not list float kinds, and
  the dump aborted with `frontdump: unhandled field kind float64 in Value of
  FloatLit` on 33 of the 849 fixtures. Floats are scalars now and print as Go's
  `%g`.
* `pkg/lexer`'s positional `kindNames` table had no entry for `nova`, so every
  kind after it printed as its predecessor -- `KwNova` as `BYTESTRING`,
  `TokenByteString` as `RAWBYTESTRING`, `TokenRawByteString` as `TOK?`. The
  spellings this file specifies are the correct ones, so the table carries
  `nova` and `pkg/lexer/lexer_kindname_test.go` fails if a kind is ever added
  without a name again.

A `.kova` entry that is a directory (`tests/integration/test_module_read_error/
child.kova`) is skipped by the harness, not fed to either side.

### A lone `}` in an f-string (measured)

The f-string chapter above counted `f"a}b"` among the files still refused, and
noted that stage-0 makes it `E-FMT-BRACE` - "a @DIAG the parser does not carry".
The parser carries diagnostics now (`parser::diag`, the same sink that renders
`E-PARSE-022` and the parse diagnostics `MODE sema` prints), so the case is
reproduced rather than refused.

Measured: stage-0 reports one `E-FMT-BRACE` at the whole f-string token
(8:13-8:19@287-293 for the corpus fixture) and *drops* the brace from the
literal run - the `InterpPart` text for `f"a}b"` is `"ab"`, not `"a}b"`, because
the brace is neither text nor an interpolation. The scan flushes the run up to
the brace and restarts after it, which is stage-0's own `i++; continue`.

```
before  refused: kfront: the parser does not cover a `}` outside an interpolation in an f-string; see compiler/PARITY.md
after   same: tests/integration/test_interp_brace_neg.kova
```

`pkg/harness/frontend_parity_fstring_brace_test.go` pins the whole `MODE both`
block against stage-0 for the corpus fixture and for a mixed program (a lone
brace, a real interpolation and the escaped `}}`), and asserts the token is an
`FSTRING` whose lone brace is gone from the text while `}}` still collapses to
one brace.
