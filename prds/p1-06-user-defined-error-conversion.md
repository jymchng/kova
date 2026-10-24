# PRD: User-Defined Error Conversion

## Priority and Implementation Order

- **Priority:** P1-06 (tier 1 of 4 — Foundation)
- **Tier rationale:** Blocking substrate. Every later PRD lowers onto these; a change here invalidates later work.
- **Why this position:** Result-returning APIs appear in nearly every later stdlib and application feature. `?`-style conversion ergonomics must exist before those APIs proliferate, or the stdlib has to be rewritten a second time.
- **Must be implemented after:** P1-00, P1-04
- **Unblocks:** P3-08, P3-09, P4-07
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Define the `?` operator, `From` trait, conversion resolution, and diagnostics that allow fallible functions to convert errors into the enclosing function's error type.

## 2. Status and Relationship to Existing Kova

Implemented in Kova v1. This PRD documents the conversion contract, lowering, and acceptance tests in more detail.

## 3. Problem Statement

`?` must return early with an error, but the inner error type often differs from the caller's. Without a validated conversion mechanism, programs either fail to compile or silently use the wrong representation.

## 4. Goals

- Propagate errors with `?`.
- Support built-in `&str` to `String` coercion where relevant.
- Support `trait From[T]` and `impl From<X> for Y`.
- Invoke the declared conversion at `?` sites.
- Reject missing, ambiguous, or malformed conversions.
- Reject duplicate impls.

## 5. Non-Goals

- Unchecked exception-style unwinding.
- Automatic conversion without a declared impl.
- Conversion across FFI runtimes.
- Runtime dynamic conversion registries.

## 6. Target Users and Use Cases

- Library authors defining domain errors.
- Application developers propagating IO/parse errors.
- Compiler maintainers extending error handling.

## 7. Proposed Syntax

```kova
struct ParseError { message: String }
struct AppError { source: String }

impl From[ParseError] for AppError {
    fn from(e: ParseError) -> Self {
        AppError { source: e.message }
    }
}

fn load() -> Result[Config, AppError] {
    let text = read_file()?
    let cfg = parse(text)?
    Ok(cfg)
}
```

## 8. Semantics

- `?` evaluates the inner Result; on Err it converts and returns early.
- If inner and outer error types match, no conversion is needed.
- If they differ, exactly one `From` impl must apply.
- Conversion is a normal static call, not a runtime cast.
- Duplicate impls for the same source/target are rejected.
- Generic impls are monomorphized before use.

## 9. Implementation Approach

- Collect `From` impls during sema into a conversion table.
- At a `?` site, compute the inner error type and enclosing error type.
- Resolve a unique conversion and insert a call in HIR.
- Mangle impl methods by trait type arguments.
- Report missing/ambiguous conversions with both types.

## 10. Compiler Changes

- Parser: `?` postfix and `impl From[...] for ...` syntax.
- Sema: trait resolution, conversion table, duplicate detection.
- HIR: insert conversion call and early return.
- Codegen: normal function call plus Result construction.
- Diagnostics: source spans for inner/outer error types.

## 11. Runtime and ABI Changes

- No special runtime; Result layout and early return are ordinary code.
- String coercion may allocate through the GC.
- Conversion functions may fail only if declared.

## 12. Diagnostics and Error Messages

- `E-FROM-MISSING`: no conversion from inner to outer error.
- `E-FROM-AMBIG`: multiple applicable conversions.
- `E-FROM-DUP`: duplicate impl.
- `E-FROM-SIG`: malformed `from` signature.
- `E-TRY-TYPE`: `?` used on a non-Result value.

## 13. Acceptance Criteria

- A user-defined conversion makes `?` compile and run.
- Missing conversion produces both type names.
- Two different source conversions targeting one error type work.
- Duplicate impls are rejected.
- Same-type propagation requires no conversion.

## 14. Test Coverage

- Sema tests for conversion resolution and duplicates.
- Mangling tests for generic impls.
- Integration tests for chained `?` conversions.
- Negative tests for missing/ambiguous conversion.
- Acceptance tests for real IO/parse errors.

## 15. Migration and Compatibility

Implemented. Existing error types remain compatible; new conversions are additive.

## 16. Safety and Security

Conversions must not lose error information silently unless the impl explicitly does so. Ambiguity must never pick an arbitrary impl.

## 17. Performance Considerations

Conversion calls should inline when small. Avoid boxing error payloads on the success path.

## 18. Risks and Mitigations

- Generic impl resolution can be expensive.
- Mangling collisions.
- Ambiguous conversions in large trait graphs.
- Error payload allocation on the hot path.

## 19. Rollout Plan

Maintain conversion table invariants; add new impls only with ambiguity tests.

## 20. Open Questions

- Should `?` support a custom conversion function?
- Can conversions be fallible?
- How are conversions resolved across crates?
