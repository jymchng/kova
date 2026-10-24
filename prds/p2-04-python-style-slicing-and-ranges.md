# PRD: Python-Style Slicing and Range Syntax

## Priority and Implementation Order

- **Priority:** P2-04 (tier 2 of 4 — Fast ergonomics)
- **Tier rationale:** High value, low risk. Small parser/sema surface with few dependencies, done while the front end is stable.
- **Why this position:** Independent of the type system and required by comprehensions and the collection-heavy stdlib work that follows.
- **Must be implemented after:** nothing — this is an entry point of the plan
- **Unblocks:** P2-10
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Add readable range and slice syntax for arrays, vectors, strings, and slices, including inclusive/exclusive bounds and optional steps, with checked and unchecked forms.

## 2. Status and Relationship to Existing Kova

Proposed for Kova v1.x. Builds on existing indexing and slice types; requires parser, sema, and codegen changes.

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
