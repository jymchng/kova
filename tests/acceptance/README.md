# Acceptance programs (Section 8)

These are complete Kova programs, written the way a user writes one, for the
seven acceptance programs of Section 8 of the assignment. They are compiled by
the real compiler (sema → LLVM IR → `llc` → `gcc`) and linked against the real C
runtime and standard library, then executed and compared against recorded
output. Nothing here is a unit-test stub.

Run them with:

```
make test-acceptance          # or: ./tests/run_acceptance.sh [case_name]
```

The runner builds the compiler first and aborts with exit status 2 if that
build fails (or if the resulting binary was not actually rebuilt), rather than
executing a stale `./kova` — every result below therefore comes from a binary
built from the sources under test.

The runner is `tests/run_integration.sh` with `TEST_DIR` pointed at this
directory, so the conventions are exactly the ones described in that script:

| File                          | Meaning                                              |
| ----------------------------- | ---------------------------------------------------- |
| `<case>.kova`                 | single-file case                                     |
| `<case>/main.kova`            | directory case (module files live beside `main.kova`) |
| `<case>.expected`             | expected stdout of a successful run                  |
| `<case>.expected` = `error: …`| the compiler must reject the program with that text **and** exit non-zero |
| `<case>.expected` = `warning: …` | the program must type-check (exit 0) while the compiler emits that warning |
| `<case>.stdin`, `<case>/main.stdin` | fixture piped into the program's stdin         |
| `<case>.stdin_closed`, `<case>/main.stdin_closed` | program runs with stdin closed (the `std::io` error path) |

Expected files for directory cases sit next to the directory
(`<case>/main.kova` + `<case>.expected`), matching the integration harness.

## The programs

| Program | Case | What it demonstrates |
| ------- | ---- | -------------------- |
| 1 generic constructors | `program1_generic_constructors` | `Ok[i32, String](42)`, `Err[i32, String]("bad")`, `Some[i32](7)`, `None[i32]`, nested `Ok[Option<i32>, String](Some[i32](5))`, a `String` payload, inference forms and a constructor returned from a typed function — every payload is unwrapped and printed, so a discarded type argument shows up as a wrong value |
| | `program1_generic_constructors_arity`, `program1_generic_constructors_unknown`, `program1_generic_constructors_payload`, `program1_generic_constructors_infer` | rejected: wrong number of type arguments, unknown type name, payload/type-argument mismatch, nothing to infer from |
| 2 user-defined enums | `program2_user_enums` | unit, one-field, multi-field and `String` payloads; a payload that is another enum (nested patterns are really tested); a generic enum (`Maybe[i32]::Just(21)`); an enum declared in `shapes.kova` whose operations live in that module and are called from the importing program |
| | `program2_user_enums_xmod` | the **importing-module** leg: every match over an imported payload-carrying enum lives in `main.kova` (the module that imports the types), not in the module that owns them — a non-generic imported enum (one-field, two-field, unit), a re-match after the payload was bound, a *generic* imported enum instantiated with an explicit turbofish, and a nested imported payload (`Outer::Wrap(Inner::Two(n))`) with a catch-all sub-pattern arm (`Wrap(other)`); every printed value is a bound payload |
| | `program2_user_enums_arity`, `program2_user_enums_pattern_arity` | rejected: wrong number of constructor arguments, wrong number of bound fields in a pattern |
| 3 exhaustiveness | `program3_exhaustiveness` | full coverage of an enum, of `Option` and of `Result` with no wildcard; wildcard and binding catch-alls; bare variant names (`Some`/`None`); a nested enum; non-enumerable scrutinees (`i32`, `bool`) with an explicit default arm |
| | `program3_missing_variant`, `program3_missing_option`, `program3_missing_result` | rejected: missing variant, missing `None`, missing `Err`, each named in the diagnostic |
| | `program3_unreachable_arm`, `program3_duplicate_variant` | accepted with a warning: dead arm after a catch-all, variant matched twice |
| 4 error conversion | `program4_error_conversion` | `impl From<ParseErr> for AppErr` really runs at two `?` sites; the caller receives the converted `AppErr`, while the `Ok` path is untouched |
| | `program4_error_conversion_multi` | one source error type converted into two different application error types, selected by each enclosing function's declared error type |
| | `program4_error_conversion_missing`, `program4_error_conversion_wrong_signature` | rejected: no conversion declared; `fn from` whose parameter does not match the impl's source type |
| 5 import cycles | `program5_imports_valid` | diamond imports (`a` → `c` ← `b`), a repeated `mod a;`, and a directory module (`util/mod.kova`) — reaching an already-loaded module is not a cycle |
| | `program5_use_tree` | the `use` tree itself, executed: a group from a sibling module with its members aliased (`{self, add as sum, Widget as W}`), an alias in type and value position (`W`, `sum`), the `self` member (`utils::plus`), two names that exist only as a façade's `pub use` (`increment`, `Padding`), a grouped standard-library import (`std::{io::{self, print}, string}`), and an import that **selects**: `use nova::right::value;` prints 2 although `left::value` (99) is what the nova-wide short name would answer — an alias has no nova-wide name to fall back on, so a group that expanded only its first member does not compile |
| | `program5_cycle_self`, `program5_cycle_mutual`, `program5_cycle_three` | rejected with the full chain (`a.kova -> a.kova`, `a.kova -> b.kova -> a.kova`, `a.kova -> b.kova -> c.kova -> a.kova`) and a source location, instead of recursing forever |
| 6 stdin EOF | `program6_stdin_eof` | multi-line input with a blank line in the middle and a final line without a trailing newline: the blank line is a line (never EOF), nothing is lost at the end, the byte total matches the fixture, and EOF is sticky over three further reads |
| | `program6_stdin_blank_only` | three blank lines then EOF — a reader that confused empty with end-of-input would report zero lines |
| | `program6_stdin_err` | stdin closed: a failed read is `Err`, never `Ok(None)`, and stays an error |
| 7 end-to-end | `program7_end_to_end` | all six features in one run: stdin lines counted with a blank line and no trailing newline; shapes selected from line lengths; a payload-carrying enum and its exhaustive operations imported from `shapes.kova`; `?` driving the user-defined `From` conversion (printing the *converted* code 1007); explicit generic constructors `Ok[Option<i32>, String]` with `Some[i32]`/`None[i32]` |
| p2-02 ergonomics | `ergonomics_keyword_args` | named arguments and default values executed end to end: all three defaults filled in one call, a middle parameter chosen by name (`port: 443`), two keywords written in the reverse of declaration order (`tls: 0, port: 8443`), a default computed from an earlier parameter (`factor: i32 = base + 1`, printing 42 where overriding it prints 18), and a call written with no arguments at all (`ready()`, printing 801 from two defaults). Each parameter occupies its own digit range, so a default filled when it should not be, or an argument bound to the wrong parameter, changes the number instead of matching it |
| p2-03 formatting | `ergonomics_string_format` | format specs executed end to end: a header and two data rows built from a left-aligned text column, a right-aligned integer column, money at `.2f`, a right-aligned bool, a computed row total (`12 * 2.5` printed as `30.00`), an identifier in `08x` (`48879` printed as `0x00beef`, then in decimal so a dropped `x` shows), a ratio at `.1f` and a unit price as a share of the total at `.3f` |
| p2-04 slicing | `ergonomics_slicing` | slices executed end to end: a header-and-records payload split at its separator by slicing, the record fields counted through string views, totals over slices of an array and of a `Vec` (open-ended, inclusive and whole-sequence spellings included), a slice of a slice (`all[1..][..1]`), a stepped range domain walking every other sample, an empty slice at the end, an owned `String` sliced like a `&str`, and a line read at run time sliced from its second byte. Every printed number changes if the view's data word or its length word is wrong |
| p2-05 unpacking | `ergonomics_unpacking` | destructuring executed end to end: a tuple returned by a function bound in one `let`, a struct taken apart by field name with `..` for the rest, an array split into first, a middle *view* and last (`[first, ..middle, last]`), a bare `..` fixing `[.., tail]`, a `Vec` grown at run time destructured with its rest read as a view, a nested `(Point { x, .. }, [_, last])` pattern, a swap and a three-way rotation, a right-hand side that reads both old values (`(m, n) = (n, m + n)`), and a destructuring assignment into a field and an element (`(corner.x, slots[1]) = (100, 200)`). Every printed number changes if the temporary is not evaluated once, if a binding is dropped, or if the rest view's base or length is wrong |
| p2-06 expression-oriented control flow | `ergonomics_expression_control_flow` | values produced by control flow, executed end to end: an `if` expression and a bare block in a `let`, a `match` expression's arm value, and collecting `for` loops over an array, a numeric range, a string, a `Vec` and a nested `for` whose body is itself a collecting loop - read back through `len`, through a `&v` slice parameter and through the `v[..]` view. `continue` skips an iteration's element and `break` stops collecting (the two counts differ by exactly that), a domain that never iterates yields a vector of length 0, and every printed total changes if an element is dropped, duplicated or collected in the wrong order |
| p2-07 structural pattern matching | `ergonomics_structural_pattern_matching` | sequence patterns and or-patterns executed end to end: a rest-less array arm chosen by the array's compile-time length (`[a, b, c]`), a head with its rest (`[first, ..rest]`) and a bare `[.., last]`, the same three arities tested against a *slice's* run-time length field (three-element, two-element and one-element views of one array, plus a `Vec` that grows between two calls), a refutable element pattern where the second arm must not be reached by a value whose second element is not `0`, an or-pattern whose binding comes from whichever alternative matched (`(0, y) | (y, 0)` over `(0, 5)` and `(6, 0)`), and a shorthand struct field bound inside an alternative - printing `42` for the `200` arm and `43` for the `503` one, where binding a slot per alternative printed `0`. Every printed number changes if the length test is dropped, a rest view's base or length is wrong, an element pattern is not tested, or an alternative writes the wrong slot |
| p2-08 if-let and while-let | `ergonomics_if_let_and_while_let` | the two destructuring spellings executed end to end: an `if let` over an enum payload with a guard that accepts one sample (`1000`) and rejects another to the `else`, an `else if let` leg and a final `else` reached by a missing payload (`-3`, which is the sample's own id negated, so a wrong branch prints a number that belongs to no branch), an `if let` in value position taken and not taken (`8` and `0`), a `while let` draining a three-element slice through a call that returns `Option` (`13` over `3` iterations), a guard on a `while let` that *stops* the loop at the first element failing it (`4`, not `4 + 9`, which is what a guard implemented as a body filter would print), a `Result`-driven loop whose `break` stops it after two iterations (`3` and `2`), and a loop whose first test already fails (`0`). Every printed number changes if the scrutinee is evaluated twice, a binding leaks out of its block, the `else` is dropped, or a guard is treated as anything but part of the condition |
| p2-09 match guards and or-patterns | `ergonomics_match_guards` | guards and or-patterns executed end to end: a decision list of three guarded arms over one `i32` (`500`/`50`/`5`/`0` print `3`/`2`/`1`/`0`, so a guard consulted out of order or not at all shows up as the wrong digit), a guarded payload arm with an unguarded fallback for the same variant (`Shape::Circle(150)` prints `1`, `Shape::Circle(50)` prints `2` - the fallback, not the guarded arm), two guarded `Rect` arms distinguished by their guards (`3`, `4`) and a third for the case neither guard accepts (`5`), an or-pattern arm whose guard reads the binding of whichever alternative matched (`(0, 11)` and `(11, 0)` both print `22` while `(0, 3)` fails the guard and prints `3` - a binding taken from the first alternative would print `0` for the second case), one arm covering two variants where the guard tests the payload and not the variant (`7`, `7`, `1000`, `1000`), and the statement form adding each guarded value exactly once while the `_` arm adds nothing (`115`). Every printed number changes if a guard is ignored, evaluated before its pattern matched, or given the wrong alternative's binding |
| p2-10 comprehensions | `ergonomics_comprehensions` | comprehensions executed end to end: a map over a six-reading sample, a filter over a slice view of its middle (`temps[1..5]`), two filters on one clause keeping only the readings between 10 and 26, a two-station by three-slot cross product whose first, fourth and last entries must be 110, 210 and 230 (an accumulator pushed once per outer element would print three numbers, and a swapped clause order would put 210 first), the same table restricted by a filter on the *outer* clause and one on the inner (`220`, `230` only), a nested clause walking what the outer clause bound (`[c * 2 for row in grid for c in row if c != 2]`, where a clause that re-walked the grid would collect two elements instead of five), a string as the inner iterable (codes 11, 12, 21, 22), and a comprehension that keeps nothing, whose `len` is subtracted from the sample size so a vector that kept everything would print 0 instead of 6. Every printed number changes if a filter is attached to the wrong clause, the clause order is reversed, the accumulator survives between comprehensions, or the push happens once per outer element |

## Notes for maintainers

* Expected output is recorded from the program's intended semantics, and the
  numbers are chosen so that a wrong implementation is visible: byte totals
  catch skipped or duplicated lines, printed payloads catch discarded type
  arguments, and the converted error code catches a conversion that never runs.
* Program 3 deliberately keeps nested sub-patterns on *user-defined* enums.
  Nested patterns on the built-in `Option`/`Result` constructors are a separate,
  known limitation with its own tests; do not add a passing acceptance case for
  them until that is fixed.
* The programs that import a module, convert an error with `?`, or read stdin
  hoist any module-qualified call out of f-string interpolations, which the
  current compiler does not accept inside `{}` yet.
