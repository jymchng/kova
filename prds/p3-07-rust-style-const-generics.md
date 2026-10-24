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

Proposed for Kova v1.x. Major sema and monomorphization feature.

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
