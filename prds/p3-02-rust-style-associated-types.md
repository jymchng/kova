# PRD: Rust-Style Associated Types

## Priority and Implementation Order

- **Priority:** P3-02 (tier 3 of 4 — Type-system depth)
- **Tier rationale:** Needs the P1 type system. Medium risk, mostly additive, unlocks the remaining ergonomics.
- **Why this position:** Completes the trait model and is required by the Iterator protocol that generators and comprehensions consume. Associated-type bounds are written with where clauses, so those land first.
- **Must be implemented after:** P1-00, P1-03, P1-08, P3-01
- **Unblocks:** P3-09, P3-11
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Add associated types to traits and impls, with projection syntax, so generic APIs can express related types without extra type parameters.

## 2. Status and Relationship to Existing Kova

**Status: implemented** (`feat(p3-02)`), with the deviations recorded in
[section 21](#21-deviations-recorded-at-implementation). Most of section 7's
surface did not parse before this PRD. Measured on the parent commit with a
compiler built from it, a trait-side bare `type Item` was
`E-PARSE-006: expected '=', found ;`, an impl-side `type Item = i32` was
`E-PARSE-012: expected 'fn' in impl body`, and `Self::Item` in a signature was
`E-PARSE-018: expected function body or ';'`; the one spelling that did parse - a
trait-side `type Item = i32` - was routed to `parseTypeAlias`, recorded as an
ordinary type-alias member, and read by no pass, so the program type-checked with
the declaration ignored. There was no associated-type node in `pkg/ast` at all.
The parser was completed and the semantic layer written from scratch; see
section 21.

This is parser + sema only; no runtime or codegen ABI change. A projection is
resolved to a type some impl already declares and `Self::Item` reduces to the
type the trait's own signature would otherwise have had to spell out, so no
value-passing or layout rule moves.

## 3. Problem Statement

Kova traits cannot name a related output type. APIs such as iterators and codecs must add extra generic parameters or use dynamic trait objects, which is verbose and loses type information.

## 4. Goals

- Allow `type Item` in traits.
- Allow impls to specify associated types.
- Support projection syntax `T::Item` and `<T as Trait>::Item`.
- Check associated type bounds and defaults where supported.
- Resolve projections during type checking.
- Integrate with monomorphization and trait objects.

## 5. Non-Goals

- Higher-kinded types.
- Associated consts in v1 (separate feature).
- Generic associated types with lifetimes in v1.
- Full type-level computation.

## 6. Target Users and Use Cases

- Library authors designing iterator and codec traits.
- Application developers writing generic algorithms.
- Compiler maintainers implementing trait resolution.

## 7. Proposed Syntax

```kova
trait Iterator {
    type Item
    fn next(&mut self) -> Option[Self::Item]
}

impl Iterator for Range {
    type Item = i32
    fn next(&mut self) -> Option[i32] { ... }
}

fn collect[I: Iterator](iter: I) -> Vec[I::Item] { ... }
```

## 8. Semantics

- A trait may declare zero or more associated types.
- Each impl must provide exactly one concrete type per associated type.
- Projection resolves through the impl selected by trait resolution.
- Associated types may have bounds.
- Defaults may be allowed only if unambiguous.
- Trait objects may need associated type bindings.

## 9. Implementation Approach

- Add associated type declarations to trait AST.
- Parse `type Name` in traits and `type Name = T` in impls.
- Extend the type AST with projection nodes.
- Sema normalize projections using impl selection.
- Monomorphization substitutes concrete associated types.

## 10. Compiler Changes

- Parser: associated type syntax and projections.
- Sema: trait/impl checking, missing/duplicate associated types.
- Normalization: reduce projections to concrete types.
- Monomorphization: key impls by associated type bindings.
- Diagnostics: ambiguous or unresolved projections.

## 11. Runtime and Standard Library Changes

- No new runtime for static dispatch.
- Trait objects require vtable slots or associated type bindings.
- Layout depends on the resolved concrete type.

## 12. Diagnostics and Error Messages

- `E-ASSOC-MISSING`: impl omits an associated type.
- `E-ASSOC-DUP`: duplicate associated type.
- `E-ASSOC-BOUND`: associated type does not satisfy bounds.
- `E-ASSOC-PROJECT`: cannot resolve projection.
- `E-ASSOC-OBJECT`: trait object needs an associated type binding.

## 13. Acceptance Criteria

- An iterator trait with `Item` compiles.
- An impl supplies the concrete item type.
- Generic code can use `I::Item`.
- Missing associated types are rejected.
- Trait objects with bindings work where documented.

## 14. Test Coverage

- Parser tests for associated types/projections.
- Sema tests for impl completeness and bounds.
- Normalization tests.
- Integration tests for iterators/codecs.
- Negative tests for ambiguous projections.

## 15. Migration and Compatibility

Additive. Traits without associated types remain valid.

## 16. Safety and Security

Projection normalization must terminate and must not select ambiguous impls.

## 17. Performance Considerations

Static associated types monomorphize to concrete code. Trait objects add vtable indirection.

## 18. Risks and Mitigations

- Trait resolution complexity.
- Ambiguity with generic parameters.
- Trait object ergonomics.
- Error messages for projections are hard.

## 19. Rollout Plan

Start with single associated type and static dispatch, then bounds, then trait-object bindings.

## 20. Open Questions

- Should associated type defaults be supported?
- How are ambiguous projections diagnosed?
- Can associated types be generic?

## 21. Deviations Recorded at Implementation

Section 7's surface was mostly unparsed when this PRD started. Measured on the
parent commit `10482a9` with a compiler built from that commit: a trait-side bare
`type Item` failed with `E-PARSE-006: expected '=', found ;`, an impl-side
`type Item = i32` failed with `E-PARSE-012: expected 'fn' in impl body`, and
`Self::Item` in a signature failed with `E-PARSE-018: expected function body or
';'`. The only spelling that parsed was a trait-side declaration carrying a
default (`type Item = i32`), because `parseTrait` routed a `type` member to
`parseTypeAlias`: it became an ordinary `ast.TypeAliasDecl` member, and no sema
pass read trait members, so the program type-checked with the declaration
ignored. There was no associated-type node in `pkg/ast` at all. The parser was
completed rather than extended (an associated-type member keeps its name, bounds
and default; `Self::Item` and `<T as Trait>::Item` build a `ProjectionType`) and
sema was written from scratch. Each acceptance criterion of section 13 was
verified against the compiler:

| Section 13 criterion | Where it is pinned |
| --- | --- |
| An iterator trait with `Item` compiles | `pkg/sema/checker_assoc_types_test.go` (`TestAssocTypeProgramCompiles`), `tests/integration/test_assoc_types.kova` |
| An impl supplies the concrete item type | `tests/integration/test_assoc_types.kova` (`range 1 2`, `words w`), `pkg/parser/parser_assoc_type_test.go` (`TestParseImplAssocTypeBindings`) |
| Generic code can use `I::Item` | `pkg/sema/checker_assoc_types_test.go` (`TestAssocProjectionThroughTypeParameterIsDeferred`), `tests/acceptance/ergonomics_associated_types.kova` (`rest 66`, `many 300` from one generic loop) |
| Missing associated types are rejected | `tests/integration/test_assoc_missing` (`E-ASSOC-MISSING`), `TestAssocTypeMissingIsRejected` |
| Trait objects with bindings work where documented | documented as rejected: `tests/integration/test_assoc_object` (`E-ASSOC-OBJECT`); the spelling that keeps the type is a generic bound |

Section 14's coverage: `pkg/parser/parser_assoc_type_test.go` (5 tests),
`pkg/sema/checker_assoc_types_test.go` (13 tests), seven integration fixtures
(`test_assoc_types` positive plus the six negatives) and the acceptance program
`ergonomics_associated_types.kova` with its row in `tests/acceptance/README.md`.

The deviations:

1. **`T::Item` stays a path at the parse layer.** The parser cannot tell a type
   parameter from a module, so `I::Item` is parsed as `NamedType{Path: [I, Item]}`
   and pkg/sema decides: the first segment is looked up in the type-parameter
   scope first, then the full path as a type, and only when both fail and the
   prefix is a declared type is the spelling read as a projection. Pinned by
   `TestParseBareProjectionIsAPath`.
2. **Reduction is per impl, and deferral is explicit.** `Self::Item` reduces
   through the impl currently being checked, which is what makes a trait's
   `Option[Self::Item]` and an impl's `Option[i32]` the same signature and turns
   a disagreeing impl into the pre-existing `E-TRAIT-IMPL`. `I::Item` through a
   type parameter has no selectable impl, so it is carried as a symbolic
   `TypeProjection` (`types.go`) and substituted in `substType` during
   monomorphization - the same boundary at which p3-01 checks a bound.
3. **A bound on an associated type is checked against the binding**, at the impl,
   rather than at each use (`E-ASSOC-BOUND`). A binding that is still a type
   parameter (`impl[T] ... { type Item = T }`) is not decided there, for the same
   reason a `where` predicate on an impl is not.
4. **Defaults are supported and lose to an explicit binding**
   (`type Step = i32`; `TestAssocTypeDefaultsAreFilledIn`). Section 8's "defaults
   may be allowed only if unambiguous" is met by making the impl's binding win.
5. **`dyn Trait` for a trait with associated types is rejected**
   (`E-ASSOC-OBJECT`), with the diagnostic naming the generic-bound spelling.
   Section 8 says trait objects "may need associated type bindings"; this ABI
   cannot write one, and a zero-sized payload is worse than a refusal.
6. **Projection through a primitive qualifier is not reduced.** A primitive impl
   leaves `Impl.Owner` nil (the p3-01 deviation), so `i32::Item` has nothing to
   key the impl lookup on and is `E-ASSOC-PROJECT`.
7. **An associated type bound to a type mentioning the impl's own parameters** is
   resolved symbolically and not re-reduced per impl instantiation; the concrete
   cases and the generic-function case are covered.
8. **`dyn Iterator[Item = i32]` is not parsed**, so the "trait objects with
   bindings" half of section 13 stays unimplemented and is documented as such in
   README's "Associated types" section.
9. **A signature-level projection diagnostic is emitted twice at one site.** The
   existing checker resolves a function's declared types twice, so any diagnostic
   raised while resolving one is reported twice: `tests/integration/test_assoc_projection.kova`
   produces two identical `E-ASSOC-PROJECT` lines for one `Other::Item`, exactly
   as the parent commit produces two identical
   `error[E-TYPE-039]: unknown type NoSuchType` lines for the same shape (measured
   on `10482a9`). Body-level diagnostics are reported once. The doubling
   therefore predates this PRD and is left to its own fix rather than repaired
   inside the associated-type work; `tests/run_integration.sh` matches only the
   first line of a `.expected`, so the fixture pins the code and the message, not
   the number of occurrences.

Two gaps this PRD surfaced in the existing checker, queued separately rather
than papered over: a `&mut` borrow of a local is never released at the end of the
statement that takes it (a second `&mut` borrow of the same local is
`E-BORROW-CONFLICT`, so the acceptance program uses one instance per call), and
`Type.String` renders a named struct through `NamedType.Path`, which prints as
`\.::Name` in a diagnostic (associated-type messages use the bare name).
