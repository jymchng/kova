# PRD: Python-Style Slicing and Range Syntax

## Priority and Implementation Order

- **Priority:** P2-04 (tier 2 of 4 — Fast ergonomics)
- **Tier rationale:** High value, low risk. Small parser/sema surface with few dependencies, done while the front end is stable.
- **Why this position:** Independent of the type system and required by comprehensions and the collection-heavy stdlib work that follows.
- **Must be implemented after:** P1-00
- **Unblocks:** P2-10
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Add readable range and slice syntax for arrays, vectors, strings, and slices, including inclusive/exclusive bounds and optional steps, with checked and unchecked forms.

## 2. Status and Relationship to Existing Kova

**Status: implemented** (`feat(p2-04)`), with the deviations recorded in
section 21. Builds on existing indexing and slice types; extends the parser,
sema and codegen rather than replacing them.

## 3. Problem Statement

Subsequence access currently requires manual index arithmetic and loops. This is verbose, easy to get wrong at boundaries, and hides intent. Python-style slicing makes ranges explicit and composable while retaining static bounds checks where possible.

## 4. Goals

- Support `start..end`, `start..=end`, and open-ended `..end` / `start..` ranges.
- Support slice syntax `xs[start..end]` for arrays, vectors, strings, and slices.
- Support optional step syntax where documented.
- Provide checked slicing that fails or returns Option, and unchecked slicing in unsafe blocks.
- Allow ranges as `for` domains.

## 5. Non-Goals

- Negative-index semantics unless explicitly adopted.
- Multidimensional slicing and broadcasting.
- Mutating slice assignment in v1.
- Ranges over arbitrary user types without a Range trait.

## 6. Target Users and Use Cases

- Developers processing buffers, strings, and collections.
- Library authors writing parsers and codecs.
- Compiler maintainers implementing bounds checks.

## 7. Proposed Syntax

```kova
let head = &xs[0..4]
let tail = &xs[4..]
let inclusive = &xs[0..=3]
let every_other = &xs[0..10..2]
for i in 0..n { process(i) }
```

## 8. Semantics

- `start..end` excludes `end`; `start..=end` includes it.
- Open-ended ranges default to the collection length.
- A slice is a view with pointer and length; it does not copy.
- Out-of-bounds checked slicing fails or returns `None` according to the chosen API.
- Unchecked slicing requires an unsafe context and documents the invariant.

## 9. Implementation Approach

- Add `RangeExpr` and `SliceExpr` AST nodes; reuse range syntax in `for` domains.
- Parse postfix `[...]` with optional `..`, `..=`, and step components.
- Sema computes element type and validates index types.
- Lower slicing to `kova_slice_new(ptr, len, start, end)` or an inline bounds check.
- Reuse existing slice representation and borrowing rules.

## 10. Compiler Changes

- Lexer: add `..` and `..=` tokens if not already present.
- Parser: distinguish index, range, and slice forms by lookahead.
- Sema: allow range types as `for` domains and check step is numeric.
- Codegen: emit bounds checks in debug/checked mode and direct pointer arithmetic in unsafe mode.
- Borrow checker: slices inherit the borrow of the source.

## 11. Runtime and Standard Library Changes

- Checked slicing returns `Option[Slice[T]]` or fails in a failure context.
- Unchecked slicing is a zero-cost pointer/length construction.
- String slicing must respect UTF-8 boundaries and reject invalid cuts.

## 12. Diagnostics and Error Messages

- `E-SLICE-BOUND`: start/end types are not index-compatible.
- `E-SLICE-ORDER`: start greater than end for an ascending range.
- `E-SLICE-STEP`: zero or invalid step.
- `E-SLICE-UTF8`: string slice would split a code point.
- `E-SLICE-UNSAFE`: unchecked slicing outside unsafe.

## 13. Acceptance Criteria

- `xs[1..3]` returns the expected two elements.
- Open-ended and inclusive ranges behave correctly.
- `for i in 0..n` iterates the documented values.
- Out-of-bounds checked slicing fails safely.
- UTF-8-invalid string slices are rejected.

## 14. Test Coverage

- Parser tests for all range forms.
- Sema tests for index types and range domains.
- Codegen tests for bounds checks.
- Integration tests across arrays, vectors, strings, and slices.
- Negative tests for order, UTF-8, and unsafe misuse.

## 15. Migration and Compatibility

Additive. Existing indexing remains valid. A lint may suggest ranges for manual index loops.

## 16. Safety and Security

Checked slicing must never read outside the allocation. Borrowed slices must obey lifetime rules. String slicing must not create invalid UTF-8.

## 17. Performance Considerations

Checked slices should compile to a compare-and-branch. Unsafe slices are zero-cost. Avoid copying when a view suffices.

## 18. Risks and Mitigations

- Negative-index expectations from Python users.
- Step syntax may conflict with other operators.
- UTF-8 boundary handling is complex.
- Lifetime errors for slices can be confusing.

## 19. Rollout Plan

Ship range expressions and checked slices first, then open-ended and step forms, then unsafe unchecked slices.

## 20. Open Questions

- Should negative indices be supported?
- Is `a..b..c` the best step syntax?
- Should string slicing return `str` or a byte slice?

## 21. Implementation notes, deviations and tests

The slice forms are a *view* of the receiver's storage, so they land on the
representation `pkg/sema` already has for `&[T]` and `&str` - the fat pointer
`{ i8*, i64 }` - instead of introducing a new one. A range used as a `for`
domain was already lowered to an induction-variable loop; what was missing there
was the `lo..hi..step` spelling.

### Where the pieces live

| Concern | Location |
| --- | --- |
| Syntax nodes (`SliceExpr`, `RangeExpr.Step`) | `pkg/ast/ast.go` |
| Grammar: `[lo..hi]`, `[lo..=hi]`, `[..hi]`, `[lo..]`, `[..]`, `[lo..hi..step]` | `pkg/parser/parser_expressions.go` |
| Answering "index or slice?" by lookahead | `pkg/parser/parser_expressions.go` (the postfix `[` arm) |
| Types, compile-time bounds, UTF-8 cuts, step rules | `pkg/sema/checker_slices.go` |
| `for` step coercion and its literal rules | `pkg/sema/checker_exprs.go` (`checkForRange`) |
| HIR (`SliceExpr`, `ForRange.Step`) | `pkg/sema/hir.go` |
| Lowering, bounds check, UTF-8 check, step guard | `pkg/codegen/llvm/emitter_slices.go`, `emitter_statements.go` |

### Deviations from this PRD

1. **There is no unchecked slicing, so `E-SLICE-UNSAFE` does not exist.** Kova
   v1 has no `unsafe` construct of any kind, so section 12's fifth code has no
   site to report and was not registered; registering it would fail `p1-00`'s
   unused-code invariant. Sections 10, 11 and 19's checked/unchecked split
   therefore collapses into "every slice is checked": a bound known at compile
   time is a diagnostic, and one that only exists at run time is a loud panic -
   the same choice `xs[i]`, division and `unwrap` already make.
2. **A failed check panics rather than returning `Option`.** Section 11 offers
   `Option[Slice[T]]` or a failure context; neither was added, because every
   other bounds failure in the language aborts with the file, line and column of
   the offending expression, and a second convention for one operation would
   split the error model. The message carries the slice's own span, so the
   panic is traceable.
3. **A stepped slice is rejected, not lowered.** Section 7's
   `xs[0..10..2]` cannot be represented: the view is `{ i8*, i64 }`, a data
   pointer and a length, which has no stride, so the "slice" would silently mean
   a contiguous run of the wrong elements. `xs[lo..hi..step]` is parsed and then
   reported as `E-SLICE-STEP`; only the literal step 1 is accepted, because it
   names the step the plain spelling already has. Steps are honoured where they
   can be - the `for` domain in section 4's last bullet.
4. **Negative indexes remain unsupported**, per section 5. A negative literal
   bound is `E-SLICE-BOUND`; a negative bound that only exists at run time is
   caught by the emitted signed comparison and panics instead of being read as a
   huge unsigned offset. This answers section 20's first open question.
5. **`a..b..c` was kept as the step spelling** (section 20's second question):
   it is the form the `for` domain already used, so the slice and the loop read
   the same way.
6. **String slicing yields `&str`**, not a byte slice (section 20's third
   question), so the result remains printable and remains checked for UTF-8
   validity on both cuts.
7. **No new code for "this type has no subsequence":** `E-CALL-077` (already
   `cannot index type <text>`) reports `cannot slice type <text>` for a receiver
   that is neither an array, a slice, a `Vec` nor a string, and its registry
   summary now says "cannot index or slice type <text>". The brackets are one
   syntax, so they share one diagnostic.
8. **The borrow rule is inherited, not new.** A slice borrows the storage it
   views, and the existing checker decides whether the receiver is still live.
   Like `return &local`, a view returned from the function that owns an array or
   a `Vec` is *not* rejected today; that hole predates this PRD, is a property of
   `p1-02`'s lifetime model, and is recorded here rather than papered over.
9. **`comptime for` takes the step too** (the same `lo..hi..step` spelling,
   required to be a positive integer literal because it is unrolled), which
   section 7 does not mention but the runtime loop would otherwise be the only
   form that could express it.

### Tests

| Suite | Coverage |
| --- | --- |
| Parser (`pkg/parser/parser_more_test.go`) | every slice form as a table, `xs[1]` still an index, `for i in 0..10..2` carries its step |
| Sema/e2e (`pkg/e2e/e2e_slice_expr_test.go`) | the view is pointer arithmetic plus `sub`, not a copy or an allocation; the bounds check precedes the view; a string slice checks both cuts and an array slice does not; slice-of-slice re-points the receiver's words; a stepped slice is rejected; the `for` step is hoisted and guarded, and a plain loop pays for neither |
| Integration (positive) | `test_slice_python_style` (every form on an array, a slice, a `Vec`, a `&str`, an owned `String` and a reference, plus a slice of a slice), `test_for_range_step`, `test_for_range_step_once` (the step is evaluated once) |
| Integration (negative) | `test_slice_bound_not_integer`, `test_slice_bound_negative`, `test_slice_bound_past_end`, `test_slice_order`, `test_slice_step`, `test_slice_utf8_boundary`, `test_slice_non_sequence`, `test_for_range_step_zero` |
| Integration (runtime) | `test_slice_runtime_out_of_range`, `test_slice_runtime_utf8`, `test_for_range_step_negative_runtime` |
| Acceptance | `tests/acceptance/ergonomics_slicing/` - a payload split by slicing, fields counted through string views, totals over array and `Vec` slices, a stepped loop, a slice of a slice and a line sliced at run time |
