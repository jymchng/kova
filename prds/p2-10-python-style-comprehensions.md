# PRD: Python-Style Comprehensions and Generator Expressions

## Priority and Implementation Order

- **Priority:** P2-10 (tier 2 of 4 — Fast ergonomics)
- **Tier rationale:** High value, low risk. Small parser/sema surface with few dependencies, done while the front end is stable.
- **Why this position:** Eager comprehension lowering reuses ranges, block expressions and destructuring. Lazy/generator-backed variants are deliberately out of scope here: they follow the generator PRD (P3-11) rather than preceding it.
- **Must be implemented after:** P1-00, P2-04, P2-05, P2-06
- **Unblocks:** no other PRD in this set (leaf feature)
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Add concise list, map, and set comprehensions with filters and nested iteration, plus a lazy generator-expression form, while preserving Kova's static typing and ownership rules.

## 2. Status and Relationship to Existing Kova

**Status: implemented** (`feat(p2-10)`), with the deviations recorded in
[section 21]. All four *eager* forms are in the language and covered end to end,
and the bracket is what decides which collection is built:

- `[expr for x in iter]` collects a `Vec<T>` (the form this PRD started as);
- `{expr for x in iter}` collects a `Set<T>`, one slot per distinct element;
- `{key: value for x in iter}` collects a `HashMap<K, V>`, a repeated key keeping
  the last value written;
- `(expr for x in anArray)` collects a fixed-length tuple whose arity is the
  source's static length. Because the arity is part of the tuple's type, that
  form takes exactly one `for` clause, no filter, and a source whose length the
  compiler can read (an array); `E-CALL-079` says which of those it is and names
  the list form to write instead.

Every form takes nested clauses and several filters per clause (the tuple excepted,
for the reason above), and every form is lowered as the `for` loop it describes.
Two gaps remain, both in section 21: the lazy generator form of section 7 belongs
to P3-11, and a *range* is still not accepted as a comprehension source.

This is primarily parser/sema/codegen sugar over existing collection and iterator
APIs; no runtime ABI change is required for the eager forms.

## 3. Problem Statement

Kova requires explicit loops and temporary mutable collections for common transformations. This makes data-processing code noisy, encourages index-based loops, and obscures intent. Python comprehensions show that a compact expression can express map/filter/flat-map patterns without sacrificing readability.

## 4. Goals

- Support list comprehensions `[expr for x in iterable if cond]`.
- Support map comprehensions `{k: v for k, v in pairs if cond}`.
- Support set comprehensions where a set type exists.
- Support nested `for` clauses and multiple filters.
- Evaluate clauses left-to-right with lexical scoping.
- Provide a lazy generator-expression form for streaming.

## 5. Non-Goals

- Implicit parallelism in comprehensions.
- A general-purpose macro system.
- Changing existing loop semantics.
- Unbounded lazy streams without backpressure.

## 6. Target Users and Use Cases

- Application developers transforming collections.
- Library authors writing iterator adapters.
- Compiler maintainers implementing lowering and diagnostics.

## 7. Proposed Syntax

```kova
let squares = [x * x for x in 0..10 if x % 2 == 0]
let index = {name: len(name) for name in names}
let pairs = [(x, y) for x in xs for y in ys if x < y]
let lazy = (x * 2 for x in xs if x > 0)
```

## 8. Semantics

- The first clause introduces the element variable; later clauses may reference earlier variables.
- Filters are evaluated in source order and short-circuit the current element.
- The result type is inferred from the element expression.
- Generator expressions produce a lazy iterator that borrows or owns captured values according to normal rules.
- Break/continue/return inside a comprehension are rejected; use a normal loop.

## 9. Implementation Approach

- Add `ComprehensionExpr` and `GeneratorExpr` AST nodes with ordered clauses.
- Parse `[`/`{`/`(` forms and disambiguate from literals by looking for `for`.
- Desugar eager forms to a hidden accumulator plus nested loops during sema or an early HIR pass.
- Desugar lazy forms to an iterator state machine or closure chain.
- Reuse existing `Vec`, `HashMap`, and iterator builtins rather than adding new runtime primitives.

## 10. Compiler Changes

- Lexer: no new tokens; `for`, `if`, and braces already exist.
- Parser: precedence for element expression versus clauses; support tuple targets.
- Sema: create a nested scope per clause, infer element/key/value types, and check filters are bool.
- HIR: lower to explicit loops with a synthetic result variable.
- Codegen: emit existing `Vec::push` / map insert calls and reserve capacity when the length is known.

## 11. Runtime and Standard Library Changes

- No new runtime functions for eager comprehensions.
- Lazy generators need an iterator protocol or reuse the closure-based iterator API.
- Borrowed iterables must not outlive the comprehension result unless the result is lazy and owns them.

## 12. Diagnostics and Error Messages

- `E-COMP-PARSE`: ambiguous comprehension header.
- `E-COMP-FILTER`: filter expression is not `bool`.
- `E-COMP-SCOPE`: clause variable used before declaration.
- `E-COMP-CONTROL`: break/continue/return inside a comprehension.
- `E-COMP-LAZY`: lazy result escapes borrowed data.

## 13. Acceptance Criteria

- A filtered list comprehension compiles and produces the expected Vec.
- A nested comprehension evaluates clauses in the documented order.
- A map comprehension infers key and value types.
- A generator expression yields values lazily without materializing the input.
- Invalid filter and scope uses produce the documented diagnostics.

## 14. Test Coverage

- Parser tests for each bracket form and nested clauses.
- Sema tests for scope, inference, and filter typing.
- Codegen snapshot tests for desugared loops.
- Integration tests for list/map/set and lazy generators.
- Negative tests for control-flow and borrow errors.

## 15. Migration and Compatibility

Purely additive. Existing loops remain valid. A lint may suggest comprehensions for simple map/filter loops, but no automatic rewrite is required.

## 16. Safety and Security

Desugaring must preserve ownership and drop order. Lazy generators must not capture references that can dangle. Evaluation order must be deterministic.

## 17. Performance Considerations

Eager comprehensions should reserve capacity when the source length is known. Lazy generators should avoid intermediate collections. Nested loops must not re-evaluate invariant expressions.

## 18. Risks and Mitigations

- Ambiguity between map literals and map comprehensions.
- Lazy generator lifetime errors can be subtle.
- Deep nesting may produce large HIR.
- Set support depends on the standard library.

## 19. Rollout Plan

Implement eager list and map comprehensions first, then nested clauses, then lazy generator expressions. Keep the desugaring pass isolated so diagnostics remain source-mapped.

## 20. Open Questions

- Should set comprehensions ship before a standard Set type exists?
- Can comprehensions contain `await`?
- Should lazy generators be a separate PRD?

## 21. Deviations Recorded at Implementation

The comprehension is lowered as *the loop it describes*, not as a second loop:
`pkg/codegen/llvm/emitter_comprehensions.go` builds the accumulator a value `for`
builds, walks the source with the iteration `for` uses (`lowerIterFor` in
`pkg/codegen/llvm/emitter_statements.go`), and appends with the same push. Clauses
nest, so clause *i+1* is lowered inside clause *i*'s body and the push sits in the
innermost body. One consequence is worth stating because it is the contract:
whatever a `for` can walk, a comprehension can collect from, because there is only
one iteration.

Section 13's acceptance criteria, each checked against the compiler:

| Section 13 criterion | Where it is pinned |
| --- | --- |
| A filtered list comprehension compiles and produces the expected Vec | `tests/integration/test_comprehension_filter.kova`, `test_comprehension_iterables.kova`, `test_comprehension_clauses.kova` |
| A nested comprehension evaluates clauses in the documented order | `tests/integration/test_comprehension_clauses.kova` (the cross product, outer clause slowest; an outer filter drops a whole sweep, an inner one drops a pair), `tests/acceptance/ergonomics_comprehensions.kova`, `pkg/e2e/e2e_comprehension_iterables_test.go` (one loop nested in the other, the push in the innermost body) |
| A comprehension walks the iterable it is given | `tests/integration/test_comprehension_iterables.kova` over an array, a `Vec`, a `&[T]` slice and a `&str`; `test_comprehension_clauses.kova` repeats a slice, a string and a `Vec` as the *inner* clause; `pkg/e2e/e2e_comprehension_iterables_test.go` pins the emitted walk (the slice's length word, the string's scalar decode) |
| The element variable is scoped to the comprehension, per clause | `pkg/sema/checker_comprehension_scope_test.go` |
| A non-iterable source is rejected | `E-CALL-079` from `pkg/sema/checker_calls.go` (`checkComprehension`), `tests/integration/test_comprehension_not_iterable.kova` |
| An invalid filter produces a diagnostic | `E-TYPE-021` ("comprehension filter must be bool"), `tests/integration/test_comprehension_filter_not_bool.kova`, `pkg/sema/checker_comprehension_scope_test.go` |
| A set comprehension collects a `Set<T>`, one slot per distinct element | `tests/integration/test_comprehension_set.kova` (`{x % 2 for x in xs}` over six values has two elements, and `contains` answers for the set), `test_comprehension_nested_filtered.kova` (a cross clause and a `&str` source), `pkg/sema/checker_comprehension_kinds_test.go` (`TestComprehensionKindDecidesTheResultType`), `pkg/e2e/e2e_comprehension_kinds_test.go` (`TestSetComprehensionInsertsTheElementInsideTheLoop`) |
| A map comprehension infers key and value types | `tests/integration/test_comprehension_map.kova` (`{x: x * x for x in xs}` is a `HashMap<i32, i32>`; a repeated key keeps the last value written), `test_comprehension_nested_filtered.kova` (a key and a value expression with a filter), `pkg/sema/checker_comprehension_kinds_test.go` (`TestComprehensionKindDecidesTheResultType`, `TestComprehensionMapCarriesBothExpressions`), `pkg/e2e/e2e_comprehension_kinds_test.go` (`TestMapComprehensionInsertsKeyThenValue`) |
| A tuple comprehension's arity is its source's static length, in source order | `tests/integration/test_comprehension_tuple.kova` (every field printed), `pkg/sema/checker_comprehension_kinds_test.go` (`TestTupleComprehensionArityComesFromItsSource`), `pkg/e2e/e2e_comprehension_kinds_test.go` (`TestTupleComprehensionWritesOneFieldPerElement`); the three sources it cannot take are pinned by `test_comprehension_tuple_not_fixed.kova` (a `Vec`), `test_comprehension_tuple_filtered.kova` (a filter) and `test_comprehension_tuple_multi_clause.kova` (two clauses), plus `TestComprehensionRejections` |
| The bracket decides the collection, and the declared type must agree with it | `pkg/parser/parser_comprehension_kind_test.go` (`TestComprehensionBracketDecidesTheKind`), `tests/integration/test_comprehension_set_wrong_dest.kova` (`let v: Vec[i32] = {x for x in xs}` is `E-TYPE-014`: `Set<i32>` is not a `Vec<i32>`), `pkg/sema/checker_comprehension_kinds_test.go` (`TestComprehensionRejections`) |
| A generator expression yields values lazily | **not implemented** - the one remaining gap, delivered by P3-11 as a `yield`-based generator function rather than a bracket form (see deviation 1) |

The executable half of all four forms is `tests/acceptance/ergonomics_comprehensions.kova`,
which prints every number a wrong implementation would change: a map that pushes
once per element instead of once per pair, a filter applied to the wrong clause, an
accumulator that survives from one comprehension to the next, and the brace and
paren forms collecting into the collection their bracket names.

The deviations:

1. **The lazy generator form is the one remaining gap; the set, map and tuple
   forms are implemented.** When this PRD landed only the list form existed:
   `{k: v for ...}` and `(expr for ...)` were parse errors, and a set
   comprehension had nowhere to go. The bracket now decides the collection, so
   `{expr for ...}` is a `Set<T>`, `{k: v for ...}` is a `HashMap<K, V>` and
   `(expr for ...)` is a fixed-length tuple. That last form is why the lazy
   spelling has to move: section 7 proposed `(x * 2 for x in xs if x > 0)` for
   the lazy generator, and the parenthesis is now the *eager* tuple form. A tuple's
   arity is part of its type, so `(.. for ..)` takes exactly one `for` clause, no
   filter, and a source whose length the compiler can read - an array. Anything
   else is `E-CALL-079` with the offending part named ("cannot filter", "takes one
   `for` clause", "needs a fixed-length source ...") and the list form to write
   instead. The lazy form is therefore P3-11's `yield`-based generator function and
   the iterator protocol that PRD defines, not a bracket form of this PRD; for the
   same reason section 9's separate `GeneratorExpr` node was not added, and one
   `ComprehensionExpr` carries a `Kind` (`CompList`, `CompSet`, `CompMap`,
   `CompTuple`) that the parser fixes from the bracket and the checker switches on
   in exactly one place. Nested `for` clauses and multiple filters per clause *are*
   implemented, for the list, set and map forms.

2. **A range is not yet a comprehension source.** `[x * x for x in 0..10]` -
   section 7's own first example - is rejected, twice: by the range expression's
   existing rule (`E-TYPE-005`: "a range expression (`..`) is only supported as the
   iterable of a `for` loop", which `checkRangeExpr` decides from the *syntactic*
   position) and then by `E-CALL-079`, because the range's type never reaches
   `checkComprehension`. Accepting it needs that position rule widened to a
   comprehension clause and a range branch in `lowerIterFor` (the range lowering
   lives in `lowerForRange`, which is driven by a `*sema.ForStmt`, not by an
   iterable expression). Recorded as follow-up work rather than implemented here;
   the workaround is a `for` expression (`for i in 0..10 { i * i }`), which
   collects exactly the same vector.

3. **The section 12 codes do not exist, and the diagnostics that do exist are
   borrowed.** `E-COMP-PARSE`, `E-COMP-FILTER`, `E-COMP-SCOPE`, `E-COMP-CONTROL`
   and `E-COMP-LAZY` were not added: a non-iterable source reports `E-CALL-079`,
   the code the `for` expression already used for the same rule; an unparsable form
   reports the parser's own codes; a non-bool filter reports `E-TYPE-021`, the code
   an `if` condition uses, with a comprehension-specific message. The set, map and
   tuple forms added none either: a comprehension assigned to the wrong collection
   is `E-TYPE-014` (the assignment rule, `Set<i32>` to `Vec<i32>`), and a tuple
   comprehension that cannot have a fixed arity is `E-CALL-079` with a
   form-specific message ("cannot filter", "takes one `for` clause", "needs a
   fixed-length source"), the same code the non-iterable source already used.

4. **`break`, `continue` and `return` are not rejected inside a comprehension**
   (section 8 asks for `E-COMP-CONTROL`). They are currently lowered as they are in
   the loop the comprehension is: `break` stops collecting and yields the vector
   collected so far, `continue` skips that element's push, and `return` leaves the
   enclosing function with the comprehension abandoned. Rejecting them is the
   documented intent and is tracked as follow-up work.

5. **A clause binds a single identifier.** `[a for (a, b) in pairs]` is rejected as
   an undefined name rather than destructured: `checkComprehension` reduces an
   `IdentPattern` to a variable and the parser accepts any pattern. Extending it to
   the `for` statement's pattern binder is follow-up work; the diagnostic is
   imperfect (it names `a`, not the clause pattern) but nothing miscompiles.

6. **Two defects were found and fixed while pinning this PRD.**

   - *A comprehension could not walk a slice or a string.* The checker accepted
     those sources (`ECall079` names them) but `lowerComprehension` carried its
     own loop that understood only arrays and `Vec`s and fell back to a length of
     0 for everything else - so `[x for x in xs[1..4]]` collected nothing *and*
     emitted `store i32 , i32* %slot` (an element value that was never computed),
     which `llc` rejected. Comprehensions now share the `for` iteration, so the
     slice and string walks came with it.
   - *The element variable was bound in the enclosing scope.* A comprehension
     leaked its variable afterwards, and a second comprehension reusing the name
     kept the first one's `LocalVar` (because `Scope.Define` refuses to overwrite
     a name and the failure was ignored), so its body read the previous loop's
     slot: `[x * 2 for x in [1, 2, 3]]` followed by `[x * 3 for x in [10, 20,
     30]]` collected `9, 9, 9`. `checkComprehension` now gives each clause its own
     scope, exactly as a `for` statement binds its pattern - which is also what
     makes a second clause able to rebind a name.
   - *A filter was not type-checked.* `[x for x in xs if x]` was accepted on an
     `i32` filter (and pushed on its low bit) although the same test as a statement
     `if` is `E-TYPE-021`. `checkComprehension` now checks every filter as a
     condition.

7. **A `continue` inside a sequence `for` loop hung the program.** Not part of
   this PRD's surface, but it is the same loop: the index-driven loops (array,
   slice, `Vec`) and the string walk registered the *condition* as `continue`'s
   target while emitting their advance only on the fall-through path, so
   `for x in xs { if cond { continue } }` re-ran the same element forever. All
   three now have an increment block - the structure the range loop already had -
   and it is `continue`'s target (`pkg/e2e/e2e_for_continue_test.go`,
   `tests/integration/test_comprehension_iterables.kova`). A comprehension's filter
   branches to that same block (`pkg/e2e/e2e_comprehension_iterables_test.go`).

[section 21]: #21-deviations-recorded-at-implementation
