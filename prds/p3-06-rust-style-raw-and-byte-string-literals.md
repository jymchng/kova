# PRD: Rust-Style Raw and Byte String Literals

## Priority and Implementation Order

- **Priority:** P3-06 (tier 3 of 4 — Type-system depth)
- **Tier rationale:** Needs the P1 type system. Medium risk, mostly additive, unlocks the remaining ergonomics.
- **Why this position:** Isolated lexer feature with no type-system dependency; scheduled with the stdlib binary/crypto work that needs it rather than earlier.
- **Must be implemented after:** P1-00
- **Unblocks:** no other PRD in this set (leaf feature)
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Add raw string literals with configurable delimiters and byte string literals with explicit types, simplifying escapes and binary protocol code.

## 2. Status and Relationship to Existing Kova

**Status: implemented** (`feat(p3-06)`), with the deviations recorded in
[section 21](#21-deviations-recorded-at-implementation). Lexer, parser and
type-checking changes: the three spellings `r"..."` / `r#"..."#`, `b"..."` and
`br"..."` lex into their own token kinds and lower to ordinary `[u8; N]` arrays,
so indexing, `len`, Copy semantics and the array-to-slice view are the ones the
language already had. `E-BYTES-TYPE` is reported at every position where the
checker knows the target type is text.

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

## 21. Deviations Recorded at Implementation

Sections 12-14 were verified against the compiler. Each acceptance criterion of
section 13:

| Section 13 criterion | Where it is pinned |
| --- | --- |
| Raw strings preserve backslashes and quotes | `pkg/lexer/lexer_raw_bytes_test.go` (`TestLexRawStringForms`), `tests/integration/test_raw_and_byte_strings.kova` (`\d+\.\d+` with `byte_len` 8), `tests/acceptance/ergonomics_raw_and_byte_strings.kova` (the regex and the JSON template printed verbatim) |
| Nested delimiters work | `TestLexRawStringForms` (`r##"a"#b"##`, `r###"a"##b"###`), `TestLexRawStringClosingDelimiterNeedsTheExactHashCount`, `tests/integration/test_raw_and_byte_strings.kova` (`tag "a"#b`) |
| Byte strings contain the expected bytes | `TestByteStringValueIsVerbatimBytes`, `tests/integration/test_raw_and_byte_strings.kova` (255/0/127 and the CR/LF of `b"...\r\n"`), acceptance (`75, 2, 0, 15` and the checksums `73051` / `53051`) |
| Invalid UTF-8 in a normal string is rejected | **not implemented - deviation 1**; the standard library's `is_valid_utf8`, `utf8_char_count` and `String::from_utf8` keep the check, documented in README and below |
| Raw byte strings preserve arbitrary bytes | `TestLexRawByteStringValueIsVerbatimBytes`, `TestLexMismatchedRawByteDelimiterIsTheSameRule`, `tests/integration/test_raw_and_byte_strings.kova` (`br#"\x00"#` is four bytes), acceptance (`b"\x41"` = one byte 65 against `br#"\x41"#` = four bytes beginning 92) |

Section 14's coverage: `pkg/lexer/lexer_raw_bytes_test.go` (11 tests: kinds,
values, spans, byte-exactness, the closing-count rule, precedence over
identifiers and both diagnostics), `pkg/sema/checker_byte_string_test.go` (4
tests: the `[u8; N]` type, the five text positions, the bytes-position control
and the "about the literal, not the array" boundary), eight integration fixtures
(`test_raw_and_byte_strings` positive plus the seven negatives), and the
acceptance program `ergonomics_raw_and_byte_strings.kova` with its row in
`tests/acceptance/README.md`.

The deviations, each a decision rather than an omission:

1. **`E-STR-UTF8` is not registered and invalid UTF-8 in a normal string is not
   rejected** (section 12's third code and section 13's fourth criterion). This is
   the approved choice: `std/string.kova` exposes `is_valid_utf8(s: &str)`,
   `utf8_char_count(s: &str)` and `String::from_utf8(bytes: &str)` over a `&str`,
   and five fixtures (`tests/integration/test_utf8_validation.kova`,
   `tests/integration/e2e_utf8_validation.kova`, `test_string_chars.kova`,
   `test_string_is_ascii.kova`, `test_module_imports.kova`) hand those functions a
   deliberately invalid `"\x80"`. A lexer that refused the escape would make the
   library's own validation unreachable and its tests unwritable, so validation
   stays in the library and `"..."` keeps accepting `\xNN`. A code with no call
   site is not registered, because `TestEveryRegisteredCodeIsEmitted` (P1-00)
   fails the build for one; the reasoning is repeated in
   `pkg/diagnostics/codes.go` beside the string-literal codes.
2. **A byte string is always `[u8; N]`, never a `Vec<u8>`** (section 8 says
   "fixed-size array or byte slice according to context", section 20 asks which it
   should default to). The literal has no inference context of its own, and
   section 8's own last bullet requires the length to be known at compile time,
   so the array is the only spelling that satisfies both. The slice is the
   existing array-to-slice view: `frame[4..]` is a `&[u8]`. Consequence: a bare
   array is not coerced to `&[u8]` at an argument position, so a `&[u8]`
   parameter takes `frame[..]`; this matches every other array in the language and
   is stated in README.
3. **Multi-line raw strings are allowed** (section 20's second question). Only
   indentation *stripping* is a non-goal (section 5), and the newline is content:
   `byte_len` of a two-line raw string counts it. The normal-string guard was
   narrowed to `c == '\n' && !raw`, so `"..."` still ends at a newline
   (`TestLexNormalStringStillRejectsNewline`).
4. **`E-BYTES-TYPE` is applied at five positions, not only where section 12's
   sentence was written**: a `let`/assignment annotation, a `return`, a
   struct-literal field and a call argument, plus the trailing-expression form
   through the same return path. One position reports one diagnostic - the rule,
   not the rule plus a generic type mismatch - which is pinned by asserting the
   exact error count per position.
5. **The rule is about the literal, not about arrays of bytes.** The marker is a
   field on the HIR array literal (`ArrayLit.FromByteString`), so it does not
   survive a binding: `let a = b"GET"` is an ordinary `[u8; 3]` and a later
   `let s: &str = a` is the ordinary `E-TYPE-014`. That is deliberate - the
   marker exists to explain a spelling the reader just wrote, not to make every
   array suspect - and is pinned by
   `TestBytesTypeIsAboutTheLiteralNotTheArray`.
6. **A malformed raw literal reports twice.** `E-STR-RAWTERM`/`E-STR-DELIM` is
   followed by `E-PARSE-016: expected expression, found EOF` because the lexer
   returns after the error and the parser then sees end of input. This is the
   pre-existing behaviour for an unterminated normal string (`E-LEX-011` produces
   the same pair), so it was left alone rather than special-cased; the negative
   fixtures assert the `E-STR-*` code and its message.
7. **A byte string's elements are `u8` literals**, so the array's element type is
   fixed by the spelling and cannot widen the way `[1, 300]` widens to `i32`:
   `let b: [i32; 3] = b"GET"` is `cannot assign [u8; 3] to [i32; 3]`. Section 9
   does not ask for a context-directed element type and section 16 forbids an
   implicit reinterpretation, so no context is consulted.
8. **No `c"..."` C-string form** (section 20's third question) while this PRD is
   the one adding literal forms: it needs a pointer/ownership story that NUL
   termination on a `[u8; N]` does not answer, and sections 4-5 do not ask for
   it.
