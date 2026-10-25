# PRD: Python-Style Unpacking and Multiple Assignment

## Priority and Implementation Order

- **Priority:** P2-05 (tier 2 of 4 — Fast ergonomics)
- **Tier rationale:** High value, low risk. Small parser/sema surface with few dependencies, done while the front end is stable.
- **Why this position:** Destructuring shares pattern-lowering machinery with structural pattern matching. Implementing it first means the pattern matcher is written once instead of twice.
- **Must be implemented after:** P1-00, P1-04
- **Unblocks:** P2-07, P2-10
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Add destructuring assignment and `let` patterns for tuples, structs, arrays, and rest elements, including simultaneous assignment with deterministic evaluation.

## 2. Status and Relationship to Existing Kova

**Status: implemented** (`feat(p2-05)`), with the deviations recorded in
section 21. Extends the existing pattern and assignment infrastructure: the
pattern parser already produced tuple, struct and `_` forms for `match`, and the
slice lowering added by p2-04 is what makes a rest element a view instead of a
copy.

## 3. Problem Statement

Extracting multiple values currently requires repeated indexing or temporary variables. Simultaneous assignment is not expressible, so swaps and multi-return destructuring need temporaries.

## 4. Goals

- Support `let (a, b) = pair` and struct destructuring.
- Support `let [first, ..rest] = items`.
- Support simultaneous assignment `(a, b) = (b, a)`.
- Allow `_` for ignored elements.
- Check arity and types at compile time.
- Preserve evaluation order and ownership.

## 5. Non-Goals

- Dynamic unpacking of arbitrary iterables.
- Pattern matching guards in assignments.
- Implicit conversion between tuple and array.
- Multiple assignment to overlapping borrows.

## 6. Target Users and Use Cases

- Developers destructuring tuples and structs.
- Library authors returning multiple values.
- Compiler maintainers implementing assignment lowering.

## 7. Proposed Syntax

```kova
let (x, y) = point.coords()
let Point { x, y } = point
let [head, ..tail] = items
(a, b) = (b, a)
```

## 8. Semantics

- The right-hand side is evaluated once before bindings are assigned.
- Tuple/array patterns require matching arity or a rest pattern.
- Struct patterns require known field names.
- `_` discards a value and does not bind.
- Simultaneous assignment uses temporaries, so swaps work.
- Ownership moves apply to non-Copy values.

## 9. Implementation Approach

- Add tuple/struct/array patterns to `let` and assignment targets.
- Parse rest patterns and `_`.
- Sema compute arity, field names, and binding types.
- Lower to temporaries plus field/index projections.
- Enforce move/borrow rules on each binding.

## 10. Compiler Changes

- Parser: pattern targets in `let` and assignment.
- Sema: duplicate binding, arity, field, and type checks.
- HIR: introduce temporaries for simultaneous assignment.
- Codegen: emit projections and copies/moves.
- Diagnostics: point at the mismatched element.

## 11. Runtime and Standard Library Changes

- No new runtime for tuples/structs.
- Array rest patterns may create a slice view or copy.
- Drop order must follow the original values.

## 12. Diagnostics and Error Messages

- `E-UNPACK-ARITY`: pattern and value arity mismatch.
- `E-UNPACK-FIELD`: unknown struct field.
- `E-UNPACK-REST`: invalid rest position.
- `E-UNPACK-MOVE`: use of a moved binding.
- `E-UNPACK-DUP`: duplicate binding name.

## 13. Acceptance Criteria

- Tuple destructuring binds both values.
- Struct destructuring binds named fields.
- Rest patterns collect remaining elements.
- Swapping via simultaneous assignment works.
- Arity mismatches are diagnosed.

## 14. Test Coverage

- Parser tests for target patterns.
- Sema tests for arity, fields, and moves.
- Codegen tests for temporaries and projections.
- Integration tests for tuples, structs, arrays, swaps.
- Negative tests for duplicate/missing bindings.

## 15. Migration and Compatibility

Additive. Existing `let` bindings remain valid. A lint may suggest destructuring for repeated indexing.

## 16. Safety and Security

Simultaneous assignment must not observe partially updated values. Moves must not leave duplicate owners.

## 17. Performance Considerations

Use projections instead of copies where possible. Rest patterns should create views when safe.

## 18. Risks and Mitigations

- Pattern grammar overlaps with match patterns.
- Move semantics in simultaneous assignment are subtle.
- Rest patterns can hide allocation.
- Error messages for arity can be noisy.

## 19. Rollout Plan

Start with tuple/struct patterns, then arrays/rest, then simultaneous assignment.

## 20. Open Questions

- Should array rest patterns copy or borrow?
- Can nested patterns be used in assignment?
- How do `_` and shadowing interact?

## 21. Implementation notes, deviations and tests

Both features are lowered by *desugaring in the checker* rather than by adding
new HIR nodes. A destructuring `let` becomes a hidden temporary binding of the
whole value followed by one ordinary `let` per name, each reading a projection of
the temporary:

```kova
let (a, b) = pair     ->  let __unpack1 = pair
                          let a = __unpack1.0
                          let b = __unpack1.1
```

and a simultaneous assignment becomes the same temporary followed by ordinary
assignments to the places the targets name:

```kova
(a, b) = (b, a)       ->  let __unpack1 = (b, a)
                          a = __unpack1.0
                          b = __unpack1.1
```

Two properties fall out of that shape, and they are the reason for it. The
right-hand side is evaluated exactly once, into a temporary, before any target is
written, so a swap cannot observe a half-updated value (section 16) and neither
can `(m, n) = (n, m + n)`. And everything downstream already works: the borrow
checker, the async local promotion, the comptime and match passes and code
generation see only ordinary `let` and assignment statements and ordinary field,
index and slice expressions - including the rest element, which reuses the
checked slice lowering from p2-04 and therefore keeps its bounds guarantee. New
HIR nodes for patterns in binding position would have had to teach every one of
those passes the new node, which is how an array rest would end up reading
outside its sequence in one of them.

### Where the pieces live

| Concern | Location |
| --- | --- |
| Syntax node (`ArrayPattern`) | `pkg/ast/ast.go` |
| Grammar: `[a, b]`, `[head, ..tail]`, `[..]`, `(a, b) = ...` as a statement | `pkg/parser/parser_statements.go`, `pkg/parser/parser_expressions.go` |
| Lowering, arity/field/rest/duplicate checks, target places | `pkg/sema/checker_unpack.go` |
| Hooked into `let` and assignment | `pkg/sema/checker_exprs.go` (`checkLet`, `checkStmt`) |
| Splicing the extra statements into the enclosing block | `pkg/sema/checker.go`, `pkg/sema/checker_exprs.go` (`checkBlockExpecting`) |
| A tuple of `Copy` fields is `Copy` | `pkg/sema/borrow.go` (`isCopyType`) |
| Macro hygiene of pattern bindings | `pkg/meta/meta.go` (`walkPattern`, `walkStmt`) |

### Deviations from this PRD

1. **`E-UNPACK-MOVE` was not registered.** Section 12's fifth code names "use of
   a moved binding", which is exactly the condition `E-BORROW-MOVE` already
   reports for every other move in the language (p1-02). A second code for one
   condition would either double-report a move or split the error model by
   spelling, so destructuring reports `E-BORROW-MOVE`:
   `let [first, ..rest] = xs` on a `Vec` moves `xs`, and a later `len(xs)` is
   `error[E-BORROW-MOVE]: use of moved value: `xs``.
2. **`E-UNPACK-ARITY` covers the whole "the value has the wrong shape" family.**
   Beyond a count mismatch it also reports a tuple pattern on a non-tuple value
   and a destructuring assignment whose right-hand side is neither a tuple nor an
   array, because all three are the same mistake from the reader's point of view:
   the pattern and the value do not describe the same shape.
3. **A slice or `Vec` pattern's rest must come last.** Section 20 asks whether an
   array rest should copy or borrow: it borrows, binding `&[T]` over the elements
   the pattern does not name (a view, no allocation, no copy). A *fixed-size*
   array has a compile-time length, so `[..head, last]` and `[a, ..mid, d]` are
   positioned exactly. A slice or a `Vec` does not, so a non-final rest would need
   `len - k` offsets; it is rejected with `E-UNPACK-REST` rather than placed
   wrongly. This answers section 20's first open question.
4. **Nested patterns are allowed** (section 20's second question), in a `let` and
   in an assignment target alike: `let (Point { x, .. }, [_, last]) = bundle`
   projects `bundle.0.x` and `bundle.1.1`.
5. **`_` does not shadow** (section 20's third question): it discards and binds
   nothing, so a name of that spelling elsewhere is unaffected, and two `_` in one
   pattern are not a duplicate binding.
6. **Array patterns are a binding form, not a match arm.** A sequence pattern in a
   `match` arm needs refutable element patterns and a per-arm arity check, which
   is structural pattern matching (p2-07). Until then `match` reports
   `error[E-CALL-119]: unsupported pattern form `[a, b]` array pattern; ...`
   instead of naming a Go type.
7. **Simultaneous assignment is `=` only.** `+=` and the other compound operators
   against a destructuring target are rejected: `a += b` on two places would have
   to decide, per target, whether the value is the old one or the new one.
8. **A destructuring target list must match the value exactly** - there is no rest
   in an assignment target, because a rest there would have to be a place for a
   slice it does not have.
9. **`comptime let` does not destructure.** It is folded by the resolver, which
   binds one name; a pattern there would need a comptime tuple-projection path
   that no PRD asks for, so it is refused with a precise message.
10. **The parser learned that a statement may begin with `(` or `[`.** A call or an
    index no longer continues an expression across a line break: without that,
    `let a = 1` followed by `(a, b) = (b, a)` parsed as the single expression
    `1(a, b)` and the `=` was a syntax error, so simultaneous assignment was
    unspellable at all. A bracket on the same line as its callee still continues
    the expression, including a multi-line argument list.
11. **Two hygiene defects were fixed here**, because destructuring is what exposed
    them: the macro-hygiene walker renamed only a lone `let`/`for` identifier
    (a `let (a, b) = ...` inside a macro body leaked its names), and it rebuilt a
    `TuplePattern` without `HasRest`/`RestIndex`, so a rest pattern inside a macro
    body would have bound the wrong fields.

12. **A slice or `Vec` pattern must carry a `..` rest, and the elements a
    pattern names before it are read through a checked one-element view.** The
    first draft lowered the named elements of *any* sequence as ordinary index
    expressions, on the assumption that indexing is bounds-checked. It is not:
    `xs[i]` has no run-time check for an array or a slice (only string indexing
    has one), so `let xs = [10, 20, 30]; let s = xs[2..]; let [only, beyond] = s`
    type-checked and then printed `30` followed by stack garbage, and
    `let [a, ..rest] = emptyVec` dereferenced the Vec's data pointer and died
    with no message at all. Both are now closed on this side of the boundary:
    a pattern over a type whose length exists only at run time is rejected
    without a rest (`E-UNPACK-REST` names the spelling that can be checked), and
    with a rest each named element is read as `s[i..i+1][0]` - the checked slice
    lowering of PRD p2-04, whose `[0]` is in bounds because the view was just
    proven to hold one element. A too-short sequence therefore panics with the
    pattern's span. A *fixed-size* array keeps the plain index: its arity was
    proven at compile time, so a run-time check there could never fail and
    unpacking stays zero-cost. The underlying `xs[i]` gap is a separate defect
    of the indexing lowering, tracked on its own rather than papered over here.

### Tests

- `pkg/parser/parser_unpack_test.go`: every array-pattern form, the second-`..`
  rejection, a statement beginning with `(`/`[` (including after a `let` whose
  initializer ends with `]`, the shape that made the span comparison wrong), and
  a call that still continues on its own line.
- `pkg/sema/checker_unpack_test.go`: the lowering's *shape* (the temporary, the
  projections, the binding types), that the right-hand side is one call, every
  diagnostic with its code and wording, no cascade after a rejected pattern,
  `comptime` refusal, and an array pattern in `match`, plus
  `TestUnpackRuntimeLengthElementsAreChecked` - the elements of a run-time-length
  sequence are `s[i..i+1][0]` while an array's stay plain indexes, so the check
  cannot be dropped and the zero-cost path cannot silently acquire it.
- `tests/integration/test_unpack_short_sequence` (a `runtime_panic` fixture: a
  rest on an empty `Vec` panics with the pattern's span instead of dereferencing
  the null data pointer).
- `pkg/meta/meta_test.go`: hygiene renames every name of an array pattern
  (including the rest name) and preserves a tuple pattern's rest position.
- Integration, positive: `test_unpack_tuple`, `test_unpack_struct`,
  `test_unpack_array_rest`, `test_unpack_vec`, `test_unpack_wildcard`,
  `test_unpack_swap`.
- Integration, negative (each asserting its registered code):
  `test_unpack_arity`, `test_unpack_field`, `test_unpack_fields_omitted`,
  `test_unpack_dup`, `test_unpack_rest_position`, `test_unpack_target`,
  `test_unpack_refutable`, `test_unpack_move`. All eight were joined by
  `test_unpack_slice_no_rest` and `test_unpack_vec_no_rest` (deviation 12).
- Acceptance: `tests/acceptance/ergonomics_unpacking/` runs the whole surface as
  one program (tuple, struct, array with rest, `Vec`, nested pattern, swap,
  rotation, assignment into a field and an element), with every printed number
  chosen so a wrong lowering cannot match it.
