# PRD: Rust-Style Const Generics

## Priority and Implementation Order

- **Priority:** P3-07 (tier 3 of 4 — Type-system depth)
- **Tier rationale:** Needs the P1 type system. Medium risk, mostly additive, unlocks the remaining ergonomics.
- **Why this position:** Extends monomorphization with value parameters. Higher risk than the rest of this tier, so it lands only after generic codegen has settled.
- **Must be implemented after:** P1-00, P1-03
- **Unblocks:** no other PRD in this set (leaf feature)
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Allow compile-time constant generic parameters for array lengths and numeric dimensions, enabling reusable fixed-size buffers and matrix types without runtime size fields.

## 2. Status and Relationship to Existing Kova

**Status: implemented** (`feat(p3-07)`), with the deviations recorded in
[section 21](#21-deviations-recorded-at-implementation). A `const` generic
parameter is a compile-time integer that takes part in the type, exactly as
section 7 writes it: `[const N: usize]` parses to the same `ast.GenericParam`
the pre-existing `[comptime N: usize]` spelling produces, so monomorphization
keys on the value either way and nothing written against `comptime` changes. The
value is inferred from the argument's array length (`dot(a, b)` needs no
turbofish), substituted into the body as an ordinary integer, and each distinct
value becomes its own instantiation with its own fixed-size array type — asserted
in the emitted IR by `pkg/e2e/e2e_const_generics_test.go`. The section-12 codes
are implemented under their own names (`E-CONST-TYPE`, `E-CONST-EVAL`,
`E-CONST-RANGE`, `E-CONST-MISMATCH`, `E-CONST-UNSUPPORTED`).

## 3. Problem Statement

Array lengths and numeric dimensions are not generic, so libraries must use runtime-sized vectors or duplicate code for each size. This loses bounds guarantees and optimization opportunities.

## 4. Goals

- Support `const N: usize` generic parameters.
- Allow array types `[T; N]` with `N` a const generic.
- Support const expressions in array lengths.
- Monomorphize per concrete const value.
- Enforce const-evaluable arguments.
- Expose const generics in traits and impls.

## 5. Non-Goals

- Full dependent types.
- Const generics over arbitrary structs in v1.
- Runtime-sized generic dimensions.
- Compile-time loops beyond simple const evaluation.

## 6. Target Users and Use Cases

- Library authors writing fixed-size buffers and math types.
- Performance-sensitive developers avoiding heap allocation.
- Compiler maintainers implementing monomorphization.

## 7. Proposed Syntax

```kova
struct Buffer[T, const N: usize] {
    data: [T; N],
    len: usize,
}

fn dot[const N: usize](a: [f64; N], b: [f64; N]) -> f64 {
    let mut sum = 0.0
    for i in 0..N { sum += a[i] * b[i] }
    sum
}
```

## 8. Semantics

- Const generic arguments must be compile-time constants of the declared type.
- `N` is substituted before layout and codegen.
- Each distinct `N` produces a distinct monomorphized type.
- Const expressions are evaluated in a restricted const evaluator.
- Array bounds checks may use `N` for static proofs.
- Const generics may appear in trait bounds and impls with restrictions.

## 9. Implementation Approach

- Add const generic parameters to the generic parameter AST.
- Parse `const N: usize` and const arguments in type positions.
- Sema maintain a const environment during monomorphization.
- Evaluate const expressions with overflow/range checks.
- Monomorphize types and functions per const value.

## 10. Compiler Changes

- Parser: const generic declarations and arguments.
- Sema: const type checking and evaluator.
- Monomorphization: key instantiations by const values.
- Codegen: emit fixed-size types and unrolled loops where possible.
- Diagnostics: const evaluation errors and mismatched lengths.

## 11. Runtime and Standard Library Changes

- No runtime representation of `N` beyond layout.
- Fixed-size arrays may live on the stack.
- Large const values can increase code size.

## 12. Diagnostics and Error Messages

- `E-CONST-TYPE`: const argument is not the declared type.
- `E-CONST-EVAL`: const expression cannot be evaluated.
- `E-CONST-RANGE`: const value out of range.
- `E-CONST-MISMATCH`: array lengths do not match.
- `E-CONST-UNSUPPORTED`: unsupported const operation.

## 13. Acceptance Criteria

- A fixed-size buffer generic over `N` compiles.
- Different `N` values produce distinct instantiations.
- Mismatched array lengths are rejected.
- Const expressions evaluate at compile time.
- Bounds checks can use `N` for optimization.

## 14. Test Coverage

- Parser tests for const generics.
- Sema/const-evaluator tests.
- Monomorphization tests for distinct values.
- Integration tests for buffers and math.
- Negative tests for invalid const expressions.

## 15. Migration and Compatibility

Additive. Runtime-sized collections remain available. Const generics are opt-in.

## 16. Safety and Security

Const evaluation must not overflow silently. Large monomorphizations must be bounded to avoid code bloat.

## 17. Performance Considerations

Fixed-size arrays avoid heap allocation. Unrolling can improve loops but may increase code size.

## 18. Risks and Mitigations

- Const evaluator complexity.
- Monomorphization code bloat.
- Trait impl coherence with const parameters.
- Error messages for const values are hard.

## 19. Rollout Plan

Start with `usize` const parameters and array lengths, then const expressions, then traits/impls.

## 20. Open Questions

- Which const types are allowed in v1?
- Should const generics support defaults?
- How is code bloat controlled?

## 21. Deviations Recorded at Implementation

Each entry is a place where the implementation either departs from this PRD or
does less than it asks. They are recorded rather than quietly left out, and the
ones that are real work are tracked by their own goals.

1. **Two spellings denote one parameter.** Section 7 writes `const N: usize`;
   Kova already had `comptime N: usize` for the same thing. Both parse into
   `ast.GenericParam{IsComptimeValue: true, ValueType: …}` and are indistinguishable
   from that point on, so this PRD adds a spelling and the inference/codegen
   path — not a second feature. `pkg/parser/parser_const_generics_test.go` pins
   that the two spellings produce the same parameter.

2. **The value is inferred from an array length, and "cannot infer" is an
   error.** Section 7's own example calls `dot(a, b)`, which only works if `N`
   comes from the argument's length; `inferComptimeArgs`
   (`pkg/sema/checker_const_generics.go`) does that, and a parameter the
   arguments cannot bind (it appears in no array length and has no default) is
   `E-CONST-EVAL` at the call site. Explicit `f[3](…)` remains available.

3. **`N` is substituted in free functions and struct types.** It is an ordinary
   integer in a function body (`return N`, `while i < N`, `N * k`) and in a
   `let` annotation (`[i32; N]`, `[i32; N * 2]`), and a struct infers it from
   the length of the array field it sizes (`Buffer { data: [10, 20, 30] }` gives
   `N = 3`) or takes it explicitly (`Buffer[i32, 3] { .. }`). Three shapes are
   *not* substituted yet, and each is tracked separately:
   * a field whose array **element** is a type parameter
     (`struct Buffer[T, const N: usize] { data: [T; N] }`) — the type argument
     is not inferred through the field's array, so the field keeps an unresolved
     element type and llc rejects the build. This predates this PRD (it
     reproduces with `struct P[T] { data: [T; 2] }` and no const parameter at
     all);
   * a const parameter of an `impl` block or trait: the declaration parses and
     the parameter may be given (`impl[const N: i32] Sized2[N] for S[N]`), but a
     method body or signature cannot read it (`undefined name N`, or a `-1`
     length in the signature). Section 4's "expose const generics in traits and
     impls" is therefore only satisfied at the declaration;
   * arithmetic on a const parameter inside a struct **field length**
     (`data: [i32; N * 2]`) — the field-literal inference matches a bare length,
     while the same arithmetic works in a `let` annotation.

4. **Codes.** Section 12's five names are implemented as written
   (`E-CONST-TYPE`, `E-CONST-EVAL`, `E-CONST-RANGE`, `E-CONST-MISMATCH`,
   `E-CONST-UNSUPPORTED`) and are registered in `pkg/diagnostics/codes.go` with
   the p1-00 invariants. `E-CONST-TYPE` is raised for a parameter whose declared
   type is not an integer and for an argument that is not an integer constant;
   `E-CONST-RANGE` compares against the declared type rather than truncating.

5. **`usize` is not special, and the evaluator is 64-bit signed.** Any integer
   primitive may be the declared type; range is checked per type, but a value is
   carried as `int64`, so a literal above `i64::MAX` is not representable and
   `u64`/`u128`/`usize` parameters only require non-negativity. Section 20's
   "which const types are allowed in v1" is answered: the integer primitives.

6. **No code-bloat bound (section 16).** Monomorphization is per value with no
   cap and no warning; a program that instantiates thousands of values will
   grow. Section 20's "how is code bloat controlled" is unanswered in v1.

7. **Fixed-size types, but no unrolling (section 10, section 17).** `N` reaches
   codegen as the array's static length, so the buffer lives on the stack as a
   fixed-size aggregate; loops are *not* unrolled — `while i < N` stays a loop
   whose bound is the substituted value.

8. **Static bounds proofs (section 8) are not implemented.** `N` is available
   for a proof, and the length is exact in the type, but no static-proof pass
   consumes it; array and slice indexing still lack a run-time bounds check
   (tracked separately), so nothing here changes indexing safety.

9. **Defaults.** A default (`[const N: usize = 4]`) parses and is kept in
   `DefaultExpr`; a call that binds nothing falls back to it
   (`inferComptimeArgs`), and a call that supplies a value overrides it.
   Section 20 asked whether defaults should be supported: they are, in that one
   form.
