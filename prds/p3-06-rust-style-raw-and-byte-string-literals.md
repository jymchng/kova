# PRD: Rust-Style Raw and Byte String Literals

## Priority and Implementation Order

- **Priority:** P3-06 (tier 3 of 4 — Type-system depth)
- **Tier rationale:** Needs the P1 type system. Medium risk, mostly additive, unlocks the remaining ergonomics.
- **Why this position:** Isolated lexer feature with no type-system dependency; scheduled with the stdlib binary/crypto work that needs it rather than earlier.
- **Must be implemented after:** nothing — this is an entry point of the plan
- **Unblocks:** no other PRD in this set (leaf feature)
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Add raw string literals with configurable delimiters and byte string literals with explicit types, simplifying escapes and binary protocol code.

## 2. Status and Relationship to Existing Kova

Proposed for Kova v1.x. Lexer and type-checking changes.

## 3. Problem Statement

Strings containing quotes, backslashes, or binary bytes require heavy escaping. This hurts readability and is error-prone for regexes, JSON templates, and protocol constants.

## 4. Goals

- Support `r"..."`, `r#"..."#`, and deeper raw delimiters.
- Support `b"..."` byte strings with `[u8; N]` or `Vec[u8]` semantics.
- Support raw byte strings `br"..."`.
- Reject invalid UTF-8 in normal strings; allow arbitrary bytes in byte strings.
- Preserve source spans and diagnostics.

## 5. Non-Goals

- Compile-time regex literals.
- Multi-line string indentation stripping in v1.
- Heredoc syntax.
- Implicit conversion between `str` and byte strings.

## 6. Target Users and Use Cases

- Developers writing regexes, JSON, and protocol constants.
- Library authors handling binary data.
- Compiler maintainers implementing lexing.

## 7. Proposed Syntax

```kova
let pattern = r"\d+\.\d+"
let json = r#"{"name": "Ada"}"#
let bytes = b"GET / HTTP/1.1\r\n"
let raw_bytes = br#"\x00\xFF"#
```

## 8. Semantics

- Raw strings do not process escapes.
- The number of `#` delimiters must match the closing delimiter.
- Byte strings produce a fixed-size array or byte slice according to context.
- Normal string literals remain UTF-8.
- Raw byte strings preserve bytes exactly.
- Literal length is known at compile time.

## 9. Implementation Approach

- Extend the lexer with raw and byte string modes.
- Track delimiter counts and closing sequences.
- Add `ByteStringLiteral` AST nodes with byte content.
- Sema infer array/vector type from context or default to `&[u8]`.
- Codegen emit constant data and length.

## 10. Compiler Changes

- Lexer: state machine for raw/byte strings.
- Parser: literal nodes and type context.
- Sema: UTF-8 validation for normal strings, byte validation for byte strings.
- Codegen: intern constants and emit pointers.
- Diagnostics: precise spans for unterminated literals.

## 11. Runtime and Standard Library Changes

- No runtime for constant literals.
- Byte strings used as `Vec[u8]` may copy at runtime.
- Normal strings remain UTF-8 and GC-managed.

## 12. Diagnostics and Error Messages

- `E-STR-RAWTERM`: unterminated raw string.
- `E-STR-DELIM`: mismatched raw delimiter count.
- `E-STR-UTF8`: invalid UTF-8 in a normal string.
- `E-BYTES-TYPE`: byte string used where `str` is required.

## 13. Acceptance Criteria

- Raw strings preserve backslashes and quotes.
- Nested delimiters work.
- Byte strings contain the expected bytes.
- Invalid UTF-8 in a normal string is rejected.
- Raw byte strings preserve arbitrary bytes.

## 14. Test Coverage

- Lexer tests for all raw/byte forms.
- Parser tests for delimiter handling.
- Sema tests for UTF-8 and type contexts.
- Integration tests for regex/JSON/protocol constants.
- Negative tests for unterminated/mismatched literals.

## 15. Migration and Compatibility

Additive. Existing escaped strings remain valid.

## 16. Safety and Security

Byte strings must not be implicitly interpreted as UTF-8. Raw strings must not bypass length validation.

## 17. Performance Considerations

Literal data is emitted as constants. No runtime parsing or allocation for literals.

## 18. Risks and Mitigations

- Delimiter counting is easy to get wrong.
- Byte-string typing can be ambiguous.
- Source spans across multi-line literals are tricky.
- Tooling must understand raw delimiters.

## 19. Rollout Plan

Implement raw strings first, then byte strings, then raw byte strings.

## 20. Open Questions

- Should byte strings default to arrays or slices?
- Are multi-line raw strings allowed?
- Should there be a `c"..."` C-string form?
