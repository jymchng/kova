# PRD: Verse-Inspired Persistable Types and Schema Versioning

## Priority and Implementation Order

- **Priority:** P4-07 (tier 4 of 4 — Advanced and experimental)
- **Tier rationale:** Runtime, ABI or semantic rework. High risk and long horizon; sequenced by dependency, not by appeal.
- **Why this position:** Requires derive for serialization, a stable GC object-graph format and error reporting for decode failures; it is the last prerequisite of the compatibility work.
- **Must be implemented after:** P1-00, P1-06, P1-08, P1-09, P3-03
- **Unblocks:** P4-08, P4-10
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Introduce a `persistable` marker and serialization contract for structs, enums, and classes, with explicit schema versioning and safe load behavior.

## 2. Status and Relationship to Existing Kova

Proposed for Kova v1.x. Requires runtime serialization, compiler validation, and module metadata.

## 3. Problem Statement

Kova has no first-class way to declare that a type may be saved and loaded across program runs. Ad-hoc serialization risks unstable layouts, unsafe deserialization, and silent data corruption after schema changes.

## 4. Goals

- Allow `persistable` on structs, enums, and final classes.
- Validate that all fields are persistable.
- Emit stable field identifiers and schema metadata.
- Support versioned schema evolution with defaults for new fields.
- Reject unsafe or non-serializable field types.
- Provide a runtime save/load API with clear error handling.

## 5. Non-Goals

- Binary compatibility with arbitrary foreign formats.
- Automatic persistence of functions or trait objects.
- Distributed consistency protocols.
- Transparent persistence of mutable global state.

## 6. Target Users and Use Cases

- Developers saving player progress, settings, and world state.
- Library authors defining durable data models.
- Runtime maintainers implementing serialization.

## 7. Verse Semantics to Adopt

- `<persistable>` marks classes, structs, and enums as saveable.
- Persistable classes must be final, non-generic, and have only persistable fields.
- Persistable structs are immutable after publication.
- Persistable enums may be closed or open for future values.
- Built-in persistable types include primitives, arrays, maps, options, and tuples.
- Persistence stores values with schema/version information.

## 8. Proposed Kova Syntax and Example

```kova
#[persistable]
struct PlayerProfile {
    version: i32 = 1,
    name: String = "",
    unlocked: Vec[String] = Vec::new(),
    best_times: HashMap[String, f64] = HashMap::new(),
}
```

## 9. Language and Compiler Requirements

- Parser must accept a `persistable` attribute.
- Sema must validate field types recursively.
- Sema must reject generic persistable types in v1.
- Sema must check that initializers are constant expressions.
- Codegen must emit stable schema descriptors.
- Schema changes must be checked against compatibility rules.

## 10. Runtime and ABI Requirements

- Serializer must encode schema ID, version, field tags, and values.
- Deserializer must reject unknown required fields and apply defaults for added fields.
- Runtime must enforce integer range limits for persisted ints.
- Storage backend must be pluggable (file, memory, engine).
- Load errors must be recoverable and must not leave partial objects.

## 11. Diagnostics and Error Messages

- `E-PERSIST-TYPE`: field type is not persistable.
- `E-PERSIST-FINAL`: persistable class is not final.
- `E-PERSIST-GENERIC`: generic persistable type is unsupported.
- `E-PERSIST-INIT`: field initializer calls a function.
- `E-PERSIST-VERSION`: schema change violates compatibility.

## 12. Acceptance Criteria

- A persistable struct round-trips through save/load.
- A non-persistable field type is rejected.
- Adding a field with a default loads old data.
- Removing a required field is rejected at publication/check time.
- Corrupt data returns a typed load error.

## 13. Test Coverage

- Sema tests for field validation and attributes.
- Serializer round-trip tests for all built-in types.
- Schema evolution tests for add/remove/rename.
- Fuzz tests for corrupt input.
- Integration tests for save/load across process restarts.

## 14. Migration and Compatibility

New attribute and APIs. Existing manual serialization remains valid. Provide a derive-like implementation for common formats.

## 15. Safety and Security

Deserialization must validate lengths, tags, and ranges before allocation. Untrusted input must not trigger arbitrary code or unbounded allocation.

## 16. Performance Considerations

Serialization should be zero-copy where possible. Schema metadata should be interned. Load should stream large collections.

## 17. Risks and Mitigations

- Schema evolution rules can become too restrictive.
- Cross-platform float and integer representation differences.
- Large persisted graphs can exhaust memory.
- Security issues from untrusted input.

## 18. Rollout Plan

Start with structs and enums, then final classes. Add versioning before exposing persistence to end users. Require compatibility checks in CI.

## 19. Open Questions

- Should persistence be binary, textual, or pluggable from day one?
- How are renamed fields migrated?
- Can persistable types contain references to other persistable types?
