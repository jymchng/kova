# PRD: Rust-Style Where Clauses

## Priority and Implementation Order

- **Priority:** P3-01 (tier 3 of 4 — Type-system depth)
- **Tier rationale:** Needs the P1 type system. Medium risk, mostly additive, unlocks the remaining ergonomics.
- **Why this position:** Surface syntax over the bound checker that P1-08 already provides; cheap to add and it makes the generic APIs used by later PRDs readable.
- **Must be implemented after:** P1-00, P1-03, P1-08
- **Unblocks:** P3-02
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Add `where` clauses for generic bounds, keeping complex constraints out of parameter lists and enabling readable, reusable generic APIs.

## 2. Status and Relationship to Existing Kova

**Status: implemented** (`feat(p3-01)`), with the deviations recorded in
[section 21](#21-deviations-recorded-at-implementation). The surface of section 7
is in the language: a `where` list after the signature (or after the return
type), comma-separated predicates, `+` inside one predicate, and the same clause
on functions, methods, `impl` blocks, traits, structs and enums. Inline bounds
stay sugar: both spellings are flattened into one bound list and checked by one
pass, so they cannot disagree. Satisfaction is checked at instantiation, as
section 8 asks, and section 12's four codes exist. Two limits are recorded rather
than claimed: a bound on a *primitive* type argument is unsatisfiable today
(`impl Trait for i32` registers no owner) and satisfaction is not checked at
struct/enum instantiation.

This is parser + sema only; no runtime or codegen change.

## 3. Problem Statement

Generic bounds inline in parameter lists become unreadable when there are several parameters and traits. Where clauses separate constraints from the signature and make error messages clearer.

## 4. Goals

- Support `where T: Trait + OtherTrait`.
- Support bounds on associated types and lifetimes.
- Allow multiple where predicates with commas.
- Preserve current inline bounds as sugar.
- Improve diagnostics for unsatisfied where predicates.
- Support where clauses on impls and traits.

## 5. Non-Goals

- Full higher-ranked trait bounds in v1.
- Constraint solving beyond existing trait resolution.
- Negative bounds.
- Type-level logic programming.

## 6. Target Users and Use Cases

- Library authors writing generic algorithms.
- Developers reading complex APIs.
- Compiler maintainers improving diagnostics.

## 7. Proposed Syntax

```kova
fn process[T, U](input: T, output: U) -> Result[U, Error]
where
    T: Read + Debug,
    U: Write + Clone,
{
    ...
}

impl[T] Display for Wrapper[T]
where
    T: Display,
{
    ...
}
```

## 8. Semantics

- Where predicates are checked at instantiation.
- They are equivalent to inline bounds.
- Multiple bounds may be combined with `+`.
- Where clauses may appear on functions, impls, traits, and methods.
- Unsatisfied predicates produce targeted diagnostics.
- Where clauses participate in trait selection.

## 9. Implementation Approach

- Extend generic declaration AST with a where-predicate list.
- Parse `where` after the signature and before the body.
- Normalize where predicates into the existing bound environment.
- Sema report each unsatisfied predicate separately.
- Codegen unaffected.

## 10. Compiler Changes

- Parser: where-clause grammar.
- Sema: predicate normalization and checking.
- Trait resolution: include where bounds.
- Diagnostics: point at the failing predicate.
- Formatting: preserve where-clause style.

## 11. Runtime and Standard Library Changes

- No runtime changes.

## 12. Diagnostics and Error Messages

- `E-WHERE-PARSE`: malformed where clause.
- `E-WHERE-UNKNOWN`: unknown type parameter.
- `E-WHERE-BOUND`: unsatisfied bound.
- `E-WHERE-DUP`: duplicate predicate.

## 13. Acceptance Criteria

- A function with a where clause compiles.
- Inline and where bounds are equivalent.
- Unsatisfied bounds are reported clearly.
- Where clauses work on impls.
- Multiple predicates are supported.

## 14. Test Coverage

- Parser tests for where syntax.
- Sema tests for normalization and diagnostics.
- Trait-resolution tests.
- Integration tests for generic algorithms.
- Negative tests for unsatisfied bounds.

## 15. Migration and Compatibility

Additive sugar. Existing inline bounds remain valid.

## 16. Safety and Security

Where clauses must not bypass trait coherence checks.

## 17. Performance Considerations

No runtime cost; trait selection is compile-time.

## 18. Risks and Mitigations

- Grammar ambiguity with block braces.
- Error messages may duplicate inline bounds.
- Where clauses on impls can be complex.
- Formatting churn.

## 19. Rollout Plan

Implement parsing and normalization first, then diagnostics, then impl/trait coverage.

## 20. Open Questions

- Should where clauses support lifetime bounds?
- How are duplicate predicates handled?
- Can where clauses appear before the return type?

## 21. Deviations Recorded at Implementation

The PRD was written as if `where` were new syntax and new checking. Both had
precursors: the parser already accepted `where T: Named` (one predicate, no
commas) and wrote it onto `ast.FnDecl.WhereClauses`, and sema parsed it into
nothing - neither the inline bounds (`GenericParam.Bounds`) nor the where
predicates were read by any pass, so `fn f[T: Named](x: T) { x.name() }` and
`f(5)` both type-checked and the constraint was decoration. What this PRD
contributed is the *list* surface, the normalization that makes the two spellings
one constraint, the diagnostics, and the check itself. Each acceptance criterion
of section 13 was verified against the compiler:

| Section 13 criterion | Where it is pinned |
| --- | --- |
| A function with a where clause compiles | `tests/integration/test_where_clause.kova`, `tests/acceptance/ergonomics_where_clauses.kova` (`weight 11`, `both 7011`, `scaled 33`, `sum 44`) |
| Inline and where bounds are equivalent | `pkg/sema/checker_bounds_test.go` (`TestBoundsFromBothSpellingsNormaliseTheSame`, `TestInlineBoundUnsatisfiedIsTheSameDiagnostic`), `tests/acceptance/ergonomics_where_clauses.kova` (`inline 11` equals `weight 11`), integration `test_where_bound_unsatisfied` / `test_where_inline_bound_unsatisfied` (the same `E-WHERE-BOUND` text) |
| Unsatisfied bounds are reported clearly | `tests/integration/test_where_bound_unsatisfied`, `..._inline_...`, `..._impl_...` ("type i32 does not satisfy the `Named` bound on type parameter `T` of `describe`") |
| Where clauses work on impls | `tests/integration/test_where_clause` (`impl[T] Named for Box[T] where T: Named`), `test_where_impl_bound_unsatisfied`, `pkg/sema/checker_bounds_test.go` (`TestGenericImplWhereBoundIsChecked`), acceptance `crate 20` / `nested 30` |
| Multiple predicates are supported | `pkg/parser/parser_where_clause_test.go` (`TestParseWhereClauseList`, `...ListWithPlusBounds`), `pkg/sema/checker_bounds_test.go` (`TestWhereBoundOnAListKeepsEveryPredicate`, `TestOneUnsatisfiedPredicateOfAListIsEnough`), integration `test_where_clause` (`T: Named, T: Tagged`), acceptance `both 7011` |

Section 14's test coverage is `pkg/parser/parser_where_clause_test.go` (8 tests),
`pkg/sema/checker_bounds_test.go` (13 tests), the ten integration fixtures above
and the acceptance program.

The deviations:

1. **A where list is comma-separated, and each predicate has its own span.**
   Section 7 writes the predicates one per line with a trailing comma; the parser
   accepts that and the one-line `where T: Measured, T: Labelled` form, because a
   comma is what separates them either way. Each predicate keeps its own span, so
   a diagnostic points at the predicate that failed rather than at the `where`
   keyword - which is what section 10 asks for.

2. **The two spellings are one list, not two code paths.** Section 9 says to
   "normalize where predicates into the existing bound environment". The
   existing environment was not a checked one, so instead both spellings are
   flattened by `collectTraitBounds` into one `[]traitBound` and judged by one
   function. An impl's clause and a method's own clause are collected together,
   because `impl[T] Show for Box[T] where T: Named` constrains the methods of the
   impl exactly as a clause on the method would.

3. **Section 8's "checked at instantiation" is taken literally, which splits the
   checks in two.** Shape errors (a predicate naming no parameter of the
   declaration, a bound that names no declared trait, the same predicate twice, a
   malformed clause) are decidable from the declaration and are reported once, at
   the declaration; satisfaction is not decidable there and is reported per
   instantiation, at the bound, when monomorphization binds the type parameters.
   A generic function that is never instantiated therefore validates its clauses
   but is never judged satisfied - there is no argument to judge. Rust defers
   both to call sites; this split is deliberate, because it means one diagnostic
   for a mistake in the declaration instead of one per call.

4. **The four codes of section 12 are used as written, but `E-WHERE-UNKNOWN`
   covers two conditions.** An unknown type parameter and a bound that names no
   declared trait are both "this clause names something that is not there", and
   both are reported at the clause: `` `U` is not a type parameter of `fn f` ``
   and ``the bound `Thing` on `T` in `fn f` does not name a declared trait``.
   `E-WHERE-PARSE` is emitted by the parser; `E-WHERE-BOUND` and `E-WHERE-DUP`
   by sema. Compile-time predicates keep the code they already had: `where N > 0`
   on a `comptime` parameter is evaluated by the existing comptime path and
   reports `E-TYPE-042` when false, rather than being re-spelled as a where code.

5. **"Support bounds on associated types and lifetimes" (section 4) is out of
   scope by construction.** Kova has no lifetimes and no associated types; a
   `where` target must name a type parameter of the declaration, and anything
   else (`where Vec[T]: Clone`) is `E-WHERE-UNKNOWN`. Adding lifetimes to the
   language is not a where-clause change.

6. **Two bounds are not enforced, and the gaps are recorded rather than
   papered over.**
   - A **primitive** type argument can never satisfy a bound: `impl Trait for i32`
     leaves `Impl.Owner` nil (the resolver only resolves an `impl` target that is
     a `*ast.NamedType`), so the impl is never found as evidence. The limiter is
     the impl registry, not the bound check - the same nil owner is what crashes
     the compiler on a *method-bearing* impl of a primitive. Tracked separately
     from this PRD; the where-clause fixtures use declared types for that reason.
   - A `where` clause on a **struct, enum or trait** declaration is validated for
     shape but its satisfaction is not checked when the type is instantiated:
     `struct Holder[T] where T: Measured` still accepts `Holder { item: 5 }`.
     Section 8's rule is implemented on the function/method path, where
     monomorphization is; a type instantiation has no equivalent hook yet.

7. **The condition PRD p1-03 section 12 calls `E-GENERIC-BOUND` is reported as
   `E-WHERE-BOUND`.** One condition has one code: `E-GENERIC-BOUND` would name
   the identical check, and registering it as an alias would either duplicate the
   emit or leave a code the compiler never prints, which the p1-00 unused-code
   test forbids. p1-03 section 21 records the mapping from its side. What p1-03
   reports as missing ("`gp.Bounds` is read nowhere in `pkg/sema`") is closed
   here: the inline spelling is read by `collectTraitBounds` alongside the
   `where` predicates, and both are enforced by the same pass.

7. **One pre-existing test had to change, because its program was one of the
   silent ones.** `pkg/e2e/e2e_coverage_test.go`'s `TestWherePredicate` asserted
   that `fn max[T](a: T, b: T) -> T where T: Ord` with `max[i32](10, 20)`
   compiled - with no `trait Ord` declared anywhere and no impl written, which
   passed only because no bound was read. It now declares a trait, a type and an
   impl and instantiates with that type, which is what it was always meant to
   test (that a where clause parses and reaches codegen).
