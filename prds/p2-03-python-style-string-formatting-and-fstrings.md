# PRD: Python-Style String Formatting and F-Strings

## Priority and Implementation Order

- **Priority:** P2-03 (tier 2 of 4 — Fast ergonomics)
- **Tier rationale:** High value, low risk. Small parser/sema surface with few dependencies, done while the front end is stable.
- **Why this position:** Self-contained lexer/sema feature that immediately improves diagnostics, test fixtures and logging output for all subsequent work.
- **Must be implemented after:** P1-00
- **Unblocks:** no other PRD in this set (leaf feature)
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Add f-string interpolation with format specifiers, width, precision, alignment, and compile-time validation, while keeping Kova's existing formatting APIs available.

## 2. Status and Relationship to Existing Kova

**Status: implemented** (`feat(p2-03)`), with the deviations recorded in
section 18. Lexer/parser plus runtime formatting helpers.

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

## 18. Implementation notes, deviations and tests

Most of the surface this PRD asks for already existed when the work started:
f-strings lex and parse into literal and expression parts, escaped `{{` and `}}`
produce literal braces, `{expr:spec}` is split at the right colon, and evaluation
order is the source order of the parts. What did not exist was the spec:
`pkg/parser` carried the text after the `:` into `InterpPart.Format`, `pkg/sema`
copied it into the HIR, and no later stage read it, so `f"hex={n:02x}"` printed
`hex=255`. This commit implements the missing half -- grammar, compile-time
validation and rendering -- and fixes two defects it exposed: a float part
contributed no text at all (`f"{1.5}"` printed nothing), and a `char` part padded
by the wrong rule.

### Where the pieces live

| Concern | Location |
| --- | --- |
| Grammar, type fit, decoding for the runtime | `pkg/sema/format_spec.go` |
| Spec span and the stray-brace rule | `pkg/parser/parser_expressions.go` |
| Validation, span choice, HIR fields | `pkg/sema/checker_calls.go` (`checkInterpFormat`) |
| Rendering to digits and padding | `runtime/kova.c` (`kova_fmt_*`) |
| Calls to those helpers | `pkg/codegen/llvm/emitter_builtins.go` |

The grammar is implemented exactly once, in Go, and the runtime receives the
*decoded* fields (`base`, `upper`, `align`, `fill`, `zero`, `width`, `prec`,
`ftype`) rather than spec text, so the checker and the runtime cannot come to
disagree about what a spec means.

### Deviations from this PRD

1. **A base writes its prefix** (`{n:x}` renders `0xff`, not Python's `ff`).
   This subset has no alternate-form (`#`) flag, so the prefix is the only thing
   that says which base produced the digits. The `0` flag inserts zeros after the
   prefix (`0x00ff`) and after a sign (`-00042`) — both, for a negative value in
   a base: `{neg:08x}` is `-0x0002a`.
2. **Unit interpolates as empty text and is not an error.** `f"before{f()}after"`
   prints `beforeafter`, matching what a call with no result should contribute.
   A struct, an enum, an array or a trait object *is* `E-FMT-DISPLAY`: those the
   reader expects to print, and the empty string they used to get was a silent
   wrong answer.
3. **A reference displays through its pointee**, and takes the pointee's kind for
   its spec (`f"{&n:>6}"` formats the number). This PRD does not mention
   references; the alternative (empty text) is another silent lie.
4. **`E-FMT-EXPR` and `E-FMT-ESCAPE` (section 12) are not new codes.** A
   malformed embedded expression is already reported by the expression parser and
   its own codes (`E-PARSE-*`), and a malformed escape by the lexer (`E-LEX-*`).
   Minting parallel codes would give one mistake two identities. The two codes
   this PRD needed that did not exist -- `E-FMT-SPEC` and `E-FMT-DISPLAY` -- were
   registered here, together with `E-FMT-BRACE` for the stray `}` that used to be
   copied into the literal text.
5. **"Integrate with the existing Display/Debug traits" (section 4) has no
   counterpart**: Kova has no `Display` trait, and section 5 rules out a
   user-defined format grammar. Formatting is built in per kind -- integer,
   float, text -- which is the whole set of types `KindForType` accepts.
6. **`width` counts bytes, not code points** (section 11 asks for "correct
   Unicode"). Kova's `String` length is a byte count and `len()` reports it, so a
   width is measured the same way; padding only ever adds fill around the value,
   so it can never split a code point (section 16 holds). A width therefore
   counts columns exactly for ASCII, and multi-byte text pads short by its extra
   bytes.
7. **A precision on a string is rejected** rather than truncating it. Truncation
   is the one operation that *would* split a code point, and section 16 forbids
   that, so the form is refused instead of implemented half-way.

### Two defects verification found, and what they changed

The first commit shipped the spec feature with the suite green, and the first
commit's own README stated the rule that gave it away ("`f"{n}"` and
`println(n)` agree"). Two shapes broke that rule silently, so both are fixed
here as a second `feat(p2-03)` commit rather than an amendment.

1. **A char rendered its code point.** `println('e')` wrote `e`, but
   `f"{'e'}"` wrote `101`, and `f"before{nl}after"` with `'\n'` wrote
   `before10after` — a line break replaced by two characters that only look like
   a number. The interp arm zext'ed the codepoint and called `kova_int_to_str`
   while `println` went through `kova_print_char`, so the two spellings of "print
   this char" had two implementations. They now share one
   (`kova_char_to_utf8`, four bytes, used by both), a char's text form is the
   character, and a spec pads that character (`{c:>4}` is `   e`). This also
   removed a contradiction inside the feature: `KindForType` classifies a char as
   text — it accepts `s` and rejects `x` — while codegen was padding the digits
   of its code point.
2. **The `0` flag split a sign from a base prefix.** `{neg:08x}` wrote
   `-0000x2a`: zeros wedged between the `-` and the `0x`, which reads as neither
   a number nor a format. `kova_fmt_pad` tested for a sign and a prefix with an
   if/else-if, so the sign matched first and suppressed the prefix test; it now
   counts both (`-0x0002a`, `-0o00052`, `-0b0101010`), which is what deviation 1
   above already promised.

Neither shape had a fixture, which is why the suite stayed green: the char was
pinned only as `char=[  65]` — the wrong answer recorded as correct — and no
case combined a negative value, a base and the `0` flag.
`test_interp_default_matches_println.kova` now compares interpolation against
`println` for every kind and fails on a difference, and
`test_interp_format_spec.kova` carries the sign + prefix + `0` case and pads a
char as a char. `pkg/e2e/e2e_interp_char_test.go` pins the lowering (the char
part calls the encoder, the integer part still does not), so a future refactor
cannot reintroduce the numeric path without failing in Go.

### Tests

- `tests/integration/test_interp_format_spec.kova` -- every base, the `0` flag,
  all three alignments, a fill character, floats (`%g`, `.2f`, width + precision,
  `e`), padded text, an unsigned value above `i64::MAX`, a reference, escaped
  braces, and an alignment-only spec.
- Negative fixtures `test_interp_format_spec_neg.kova` (`E-FMT-SPEC`),
  `test_interp_no_text_form.kova` (`E-FMT-DISPLAY`) and
  `test_interp_brace_neg.kova` (`E-FMT-BRACE`).
- `tests/acceptance/ergonomics_string_format/` -- the same surface inside a
  program written the way a user writes one: an aligned report, a computed
  total, an identifier in `08x`.
- `pkg/sema/format_spec_test.go` -- the grammar (including `0>3` versus `03`),
  rejection of malformed and unbounded specs, the type fit per kind, `Describe`
  round-trips, the decoding the runtime consumes, and `KindForType`
  (references included).
- `pkg/sema/checker_interp_format_test.go` -- what the checker accepts and
  rejects, that the diagnostic underlines the spec (line *and* column, and its
  width), the pointee rule for references, and unit-as-empty.
- `pkg/parser/parser_interp_brace_test.go` -- the stray `}`, the escaped
  spellings, and a brace inside a body or a nested literal.
- Two pre-existing fixtures changed because the spec they carried is now applied:
  `test_interp_qualified_call` and `test_interp_nested_string_literal` both used
  `{n:5}` and expected `7`; they expect `    7` now, with the reason recorded in
  the fixture comments.
- `test_interp_default_matches_println.kova` -- the default rendering of every
  kind against the text `println` writes (i32, negative, `u32` above
  `i64::MAX`, f64, bool, String, char, and the `'\n'`/`'\t'` chars compared as
  values), plus that a spec is layout only.
- `pkg/e2e/e2e_interp_char_test.go` -- the char part calls `kova_char_to_utf8`
  into a four-byte buffer and no longer calls `kova_int_to_str`, while an integer
  part still does (so the guard cannot pass vacuously); a spec on a char keeps
  the character and pads it through `kova_fmt_str`.
