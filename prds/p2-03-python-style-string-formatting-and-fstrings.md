# PRD: Python-Style String Formatting and F-Strings

## Priority and Implementation Order

- **Priority:** P2-03 (tier 2 of 4 — Fast ergonomics)
- **Tier rationale:** High value, low risk. Small parser/sema surface with few dependencies, done while the front end is stable.
- **Why this position:** Self-contained lexer/sema feature that immediately improves diagnostics, test fixtures and logging output for all subsequent work.
- **Must be implemented after:** nothing — this is an entry point of the plan
- **Unblocks:** no other PRD in this set (leaf feature)
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Add f-string interpolation with format specifiers, width, precision, alignment, and compile-time validation, while keeping Kova's existing formatting APIs available.

## 2. Status and Relationship to Existing Kova

Proposed for Kova v1.x. Lexer/parser plus runtime formatting helpers.

## 3. Problem Statement

String construction currently uses concatenation or explicit format calls. This is verbose and error-prone. Python f-strings show a readable syntax that keeps expressions next to their output.

## 4. Goals

- Support `f"...{expr}..."` interpolation.
- Support format specifiers such as `{x:.2f}`, `{n:>8}`, and `{name}`.
- Allow escaped braces.
- Validate format specs at compile time where the type is known.
- Preserve evaluation order of interpolated expressions.
- Integrate with existing Display/Debug traits.

## 5. Non-Goals

- Python's full format mini-language.
- Locale-aware formatting.
- User-defined format string grammars.
- Runtime compilation of format strings.

## 6. Target Users and Use Cases

- All developers producing user-facing text.
- Library authors implementing Display.
- Compiler maintainers implementing lexing and lowering.

## 7. Proposed Syntax

```kova
let msg = f"{name}: {score:.2f} ({rank:>3})"
let literal = f"{{not interpolated}}"
println(f"{count} items")
```

## 8. Semantics

- Interpolated expressions are evaluated left-to-right.
- The result is a `String`.
- A bare `{expr}` uses the default Display format.
- Format specs are validated against the expression type.
- Escaped `{{` and `}}` produce literal braces.
- Nested format specs are limited to documented forms.

## 9. Implementation Approach

- Lex f-strings into a sequence of literal and expression segments.
- Parse each segment's expression and format spec.
- Sema type-check interpolated expressions and specs.
- Lower to a sequence of `String` builder appends and format calls.
- Reuse existing integer/float/string formatting runtime helpers.

## 10. Compiler Changes

- Lexer: handle f-string quoting, escapes, and nested braces.
- Parser: parse embedded expressions with normal expression grammar.
- Sema: check Display bounds and format spec compatibility.
- Codegen: emit builder calls in evaluation order.
- Diagnostics: map errors back to the f-string source span.

## 11. Runtime and Standard Library Changes

- Use a `StringBuilder` or existing concat helpers.
- Format helpers for int, float, bool, char, and string.
- Width/precision formatting must handle Unicode correctly.

## 12. Diagnostics and Error Messages

- `E-FMT-BRACE`: unbalanced braces.
- `E-FMT-EXPR`: invalid embedded expression.
- `E-FMT-SPEC`: unsupported format specifier.
- `E-FMT-DISPLAY`: type does not implement Display.
- `E-FMT-ESCAPE`: invalid escape sequence.

## 13. Acceptance Criteria

- An f-string with multiple expressions interpolates correctly.
- Format specs for width and precision work.
- Escaped braces produce literal braces.
- Invalid specs are rejected at compile time.
- Evaluation order is preserved.

## 14. Test Coverage

- Lexer tests for quoting/escaping.
- Parser tests for embedded expressions.
- Sema tests for format spec validation.
- Integration tests for all built-in types.
- Negative tests for malformed f-strings.

## 15. Migration and Compatibility

Additive. Existing string formatting APIs remain valid. A lint may suggest f-strings for simple concatenation.

## 16. Safety and Security

Format strings must not allow arbitrary code execution. Evaluation order must be deterministic. Unicode formatting must not split code points.

## 17. Performance Considerations

Use a single builder allocation sized from literal lengths. Avoid intermediate strings per segment when possible.

## 18. Risks and Mitigations

- Nested braces and expressions complicate lexing.
- Format spec parser can grow into a mini-language.
- Unicode width is hard.
- Error spans inside strings are tricky.

## 19. Rollout Plan

Ship basic interpolation first, then format specs, then advanced alignment/width.

## 20. Open Questions

- Should f-strings support arbitrary expressions or only identifiers?
- How much of Python's format spec should be supported?
- Should there be a separate `format!` macro?
