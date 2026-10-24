# PRD: Rust-Style Attributes and Derive

## Priority and Implementation Order

- **Priority:** P3-03 (tier 3 of 4 — Type-system depth)
- **Tier rationale:** Needs the P1 type system. Medium risk, mostly additive, unlocks the remaining ergonomics.
- **Why this position:** Derive unblocks equality, ordering, debugging and serialization for every later PRD's fixtures and tests; it must exist before persistable types.
- **Must be implemented after:** P1-00, P1-04, P1-08
- **Unblocks:** P3-10, P4-07
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Add `#[attribute]` metadata and `#[derive(...)]` for standard traits, enabling declarative opt-in behavior and reducing boilerplate for common implementations.

## 2. Status and Relationship to Existing Kova

Proposed for Kova v1.x. Requires parser, attribute resolution, and a derive expansion pass.

## 3. Problem Statement

Common trait implementations such as equality, hashing, cloning, and debug formatting are written manually. This is repetitive and easy to make inconsistent with the type's fields.

## 4. Goals

- Support attributes on functions, types, fields, and modules.
- Support `#[derive(Clone, Debug, PartialEq, Eq, Hash)]`.
- Allow custom attributes with documented semantics.
- Validate attribute placement and arguments.
- Expand derives deterministically before type checking.
- Expose unknown attributes as warnings or errors by policy.

## 5. Non-Goals

- Full procedural attribute macros in v1.
- Attributes that execute arbitrary code at compile time.
- Runtime reflection over attributes.
- Deriving traits with unsupported field types.

## 6. Target Users and Use Cases

- Library authors reducing boilerplate.
- Application developers deriving common behavior.
- Compiler maintainers implementing expansion.

## 7. Proposed Syntax

```kova
#[derive(Clone, Debug, PartialEq, Eq, Hash)]
struct Point {
    x: i32,
    y: i32,
}

#[deprecated(since := "1.2", note := "use new_api")]
fn old_api() { ... }
```

## 8. Semantics

- Attributes are attached to the following declaration or field.
- Derives generate impls in a deterministic order.
- A derive may reject types whose fields do not support the trait.
- Custom attributes are inert unless recognized by the compiler or a tool.
- Duplicate derives are rejected.
- Attribute arguments are type-checked where applicable.

## 9. Implementation Approach

- Parse `#[path(args)]` attributes and attach them to AST nodes.
- Resolve known attributes and validate placement.
- Run a derive expansion pass before sema.
- Generate impls using field projections and existing trait methods.
- Emit unknown attributes for tooling or warn.

## 10. Compiler Changes

- Lexer: add `#[` and `]` tokens.
- Parser: attribute lists and arguments.
- Sema: attribute validation and derive bounds.
- Expansion: synthesize impl items with source spans.
- Codegen: treat generated impls like handwritten ones.

## 11. Runtime and Standard Library Changes

- No runtime changes for standard derives.
- Debug formatting may use existing formatting helpers.
- Hash/Eq implementations must follow documented field order.

## 12. Diagnostics and Error Messages

- `E-ATTR-PLACE`: attribute not allowed here.
- `E-ATTR-UNKNOWN`: unknown attribute.
- `E-DERIVE-TRAIT`: unsupported derive target.
- `E-DERIVE-FIELD`: field type does not implement the required trait.
- `E-DERIVE-DUP`: duplicate derive.

## 13. Acceptance Criteria

- Deriving Clone/Debug/PartialEq generates working impls.
- A field type missing a required trait is rejected.
- Attributes on the wrong item produce a diagnostic.
- Duplicate derives are rejected.
- Custom inert attributes are preserved for tools.

## 14. Test Coverage

- Parser tests for attributes and args.
- Sema tests for placement and derive bounds.
- Expansion snapshot tests.
- Integration tests for derived behavior.
- Negative tests for invalid derives.

## 15. Migration and Compatibility

Additive. Handwritten impls remain valid. Derives can be adopted incrementally.

## 16. Safety and Security

Derived Hash/Eq must be consistent. Generated code must not bypass visibility or ownership rules.

## 17. Performance Considerations

Derives generate the same code as manual impls. Avoid unnecessary clones in derived methods.

## 18. Risks and Mitigations

- Attribute namespace collisions.
- Derive expansion order surprises.
- Generated code diagnostics map poorly to source.
- Procedural macros are a slippery slope.

## 19. Rollout Plan

Start with built-in derives, then custom inert attributes, then tooling metadata.

## 20. Open Questions

- Which derives ship in v1?
- Can users define custom derive macros?
- How are attribute arguments typed?
