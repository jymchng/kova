# PRD: Stable Diagnostic Codes and Error Identifiers

## Priority and Implementation Order

- **Priority:** P1-00 (tier 1 of 4 — Foundation)
- **Tier rationale:** Blocking substrate. Every later PRD lowers onto these; a change here invalidates later work.
- **Why this position:** Every other PRD specifies its errors by code and requires negative tests that assert that code, but the compiler emits none today: 175 distinct code identifiers appear across the other forty PRDs and zero appear in pkg/diagnostics or in any of the 446 integration fixtures. Stable identifiers must exist before any other diagnostic-bearing feature is tested.
- **Must be implemented after:** nothing — this is an entry point of the plan
- **Unblocks:** P1-01, P1-02, P1-03, P1-04, P1-05, P1-06, P1-07, P1-08, P1-09, P2-01, P2-02, P2-03, P2-04, P2-05, P2-06, P2-07, P2-08, P2-09, P2-10, P3-01, P3-02, P3-03, P3-04, P3-05, P3-06, P3-07, P3-08, P3-09, P3-10, P3-11, P4-01, P4-02, P4-03, P4-04, P4-05, P4-06, P4-07, P4-08, P4-09, P4-10
- **Sequencing rule:** do not start this PRD until every PRD listed under "Must be implemented after" has landed and its acceptance criteria are green in CI.


## 1. Executive Summary

Give every compiler diagnostic a stable, registered code and print it with the message: `error[E-CALL-001]: unknown argument 'name'`. The code is the error's identity; the message stays human-readable prose that may be reworded. All later PRDs specify diagnostics by code, and their negative tests assert that code, so this feature must land before any of them.

## 2. Status and Relationship to Existing Kova

Implemented in Kova v1.x. Landed in the commit `feat(p1-00): stable diagnostic codes and error identifiers`. **This is a prerequisite for the other forty PRDs**: their diagnostics sections assign codes such as `E-FAIL-CTX`, and their acceptance criteria require negative tests that assert those codes. Before this commit the compiler emitted no codes at all — 175 distinct code identifiers appeared across the other forty PRDs, and not one appeared in `pkg/diagnostics` or in any of the 446 integration fixtures.

What landed, in the terms of §9:

- `pkg/diagnostics/codes.go`: a string-backed `Code` type, one typed constant per code, and the `registryEntries` table (`Code`, `Severity`, one-line `Summary`), validated at package initialisation into a lookup `map[Code]Entry` by `mustRegistry` (`pkg/diagnostics/validate.go`).
- 289 codes assigned to every existing emission site — 323 coded emit sites across 31 production files in `pkg/lexer`, `pkg/parser`, `pkg/sema`, `pkg/meta`, `pkg/modloader` and `cmd/kova` — covering 285 errors and 4 warnings in the areas `CALL` (119), `TYPE` (42), `PARSE` (27), `CONV` (13), `ENUM` (13), `META` (13), `BORROW` (12), `LEX` (11), `NAME` (7), `CLI` (6), `CONST` (6), `CTOR` (5), `MOD` (5), `DIAG` (3), `MATCH` (3), plus `W-MATCH` (2), `W-CALL` (1) and `W-DIAG` (1).
- `Diagnostic.Code`, rendered as `severity[CODE]: message` by `Bag.Render` and by `diagnostics.Line` for the spanless CLI failures; `Bag.Error`/`Bag.Warning` now take a `Code` as their first argument, so a code-less diagnostic is a compile error.
- 172 fixtures migrated (168 negative, 4 warning) with the message text byte-identical; `tests/run_integration.sh` now requires the code prefix and reports `CODE-MISSING` otherwise.
- `work/README.md` gained a `### Diagnostic codes` section: the format, the grammar, the area table, the immutability rules, and where the registry lives.

**Deviations from this spec, recorded rather than left silent:**

1. §13's example `error[E-TYPE-014]: cannot assign i64 to u8` is honoured literally: `E-TYPE-014` is the assignment-mismatch condition, confirmed by `./kova check` on `let small: u8 = big`.
2. The illustrative `W-MATCH-003` in §7 and in the implementation prompt is not used: the two unreachable-arm conditions are `W-MATCH-001` (an earlier arm matches everything) and `W-MATCH-002` (a variant already matched), numbered by walk order rather than by the example.
3. Notes carry no code. A note annotates the diagnostic above it and is not a condition of its own, so `Bag.Note` keeps its existing signature and `severityLabel` omits the bracket for notes. Every *error and warning* names a registered code, as §13 requires. `Bag.Add` keeps taking a raw `Diagnostic` because the bag uses it internally for notes and for the E-DIAG-UNREG fallback; no compiler stage calls it — `Bag.Error`/`Bag.Warning` are the only emission path outside `pkg/diagnostics`, and `TestErrorAndWarningRequireCode` fails if either stops taking a `Code` as its first argument.
4. An `E-PARSE-001` entry was created during the mechanical pass, but no production site emitted it — the only reference was a parser unit test. The unused-code test caught it and the entry was removed instead of shipping a registry row whose summary was a placeholder. No code is reused for anything else; the number is simply absent, which the stability rule allows and renumbering would not.
5. `pkg/diagnostics/codes.go`, `validate.go` and `codes_test.go` are `gofmt`-clean. The rest of the tree does not pass `gofmt` at the baseline commit (55 files, space-indented), and this commit does not reflow the files it touches: a formatting sweep across unrelated files would bury a 172-fixture migration in whitespace noise. That debt is unchanged, not added to.

## 3. Problem Statement

Kova reports errors as `error: <message>` with a source span. The message is the only identifier, so:

- **Tests pin prose.** All 168 negative fixtures (154 in `tests/integration`, 14 in `tests/acceptance`) match message text, and every one of them breaks if a message is reworded. Rewording a message for clarity — a routine improvement — silently breaks tests, and the temptation is to freeze clumsy wording instead.
- **Users cannot reference an error.** "Compile error: cannot assign i64 to u8" is not searchable in a issue tracker, a changelog, or documentation.
- **PRDs cannot be precise.** Every PRD in this roadmap names codes (`E-FAIL-CTX`, `E-DIAG-FMT`, …) because prose alone does not identify a diagnostic across implementations. Without codes in output, those acceptance criteria are unsatisfiable.

A stable code separates identity from presentation, which is the whole point.

## 4. Goals

- Define one canonical code per distinct diagnosable condition, in a central registry.
- Print codes on errors and warnings in a stable, parseable form.
- Keep message text after the code, so the explanation stays readable.
- Guarantee no diagnostic can be emitted without a registered code.
- Guarantee no registered code goes unused, and no code is ever reused for a different condition.
- Migrate all existing fixtures and document the format.
- Make the code the assertion target for tests, and the reference target for PRDs and docs.

## 5. Non-Goals

- Localized messages (a separate concern; codes make it easier later).
- JSON or machine-readable diagnostics on stdout.
- Changing exit codes, or encoding severity into the process status.
- Renumbering or retiring existing message text.
- A public stability pledge across major versions — codes are stable within a major version.

## 6. Target Users and Use Cases

- **Users** reporting a bug and citing `E-CALL-001` instead of pasting prose.
- **Documentation authors** linking a README section to specific codes.
- **Test authors** asserting a code plus text instead of exact prose.
- **PRD authors** specifying behaviour by code with a stable shared vocabulary.
- **Tooling** (editors, CI) matching on codes without parsing prose.

## 7. Proposed Syntax and Format

The registry maps a code to a severity and a summary:

```kova
// pkg/diagnostics/codes.go (illustrative shape)
// E-CALL-001  error    unknown or misspelled argument name
// E-TYPE-014  error    cannot assign value of type A to type B
// W-MATCH-003 warning  unreachable match arm
```

Compiler output puts the code immediately after the severity word, before the message:

```
error[E-TYPE-014]: cannot assign i64 to u8
  --> examples/conv.kova:7:14
   |
 7 |     let small: u8 = big
   |                    ^^^ value of type i64 cannot be assigned to u8
```

Warning form is identical with a `W-` code:

```
warning[W-MATCH-003]: unreachable match arm: variant `A` is already matched by an earlier arm
```

Code shape is `E-<AREA>-<NAME>`, or `W-<AREA>-<NAME>` for warnings, matching `^[EW]-[A-Z0-9]+-[A-Z0-9]+(-[A-Z0-9]+)*$` — an area and a name are both mandatory, and one further qualifier segment is permitted. `<AREA>` is a short subsystem noun (`TYPE`, `CALL`, `MATCH`, `MOD`, `BORROW`, `GC`, `PARSE`, …). `<NAME>` is a mnemonic or a zero-padded number, never both in one code.

## 8. Semantics

- One code per distinct condition a user can act on differently. Two conditions sharing a code cannot be fixed by the same edit, so they are separate codes.
- The same code may be emitted from several call sites; it identifies the condition, not the location.
- **Codes are immutable.** Rewording a message never changes its code. Retiring a condition reserves its code permanently — a retired code is never reassigned, or old bug reports become misleading.
- Severity lives in the code prefix (`E`/`W`) and must match the registry entry; a mismatch is a compile-time failure in the compiler's own test suite, not a runtime check.
- Message text remains a complete, self-contained sentence explaining the problem and, where the PRD calls for it, the fix.

## 9. Implementation Approach

1. Add `pkg/diagnostics/codes.go`: a `Code` type (string-backed), typed constants per code, and a registry map from `Code` to `{Severity, Summary}`.
2. Extend `Diagnostic` with a `Code` field and render it in the existing formatting path, so every consumer (CLI, tests) gets the new form for free.
3. Change the diagnostic constructors to require a code — remove any code-less path, so omission is a compile error rather than a review comment.
4. Walk every construction site in `pkg/lexer`, `pkg/parser`, `pkg/sema`, `pkg/modloader` and `pkg/codegen/llvm` and assign the right code, adding registry entries as needed.
5. Add the registry invariants as tests (see §14).
6. Migrate the fixtures mechanically (§15), then update `work/README.md` with the format and the code-to-section mapping.

## 10. Compiler Changes

- `pkg/diagnostics`: `Code` type, `Severity`, registry, `Diagnostic.Code`, rendering change.
- `pkg/lexer`, `pkg/parser`, `pkg/sema`, `pkg/modloader`, `pkg/codegen/llvm`: every `Bag.Error` / `Bag.Warning` call gains a code — those are the two constructors the bag exposes today, alongside `Add` and `Note` — and each distinct message gets a registry entry.
- CLI: no new flags. Output shape changes for both `check` and `build`.
- A package-level test fails the build if a diagnostic can be constructed without a code.

## 11. Runtime and ABI Changes

None. Diagnostics are produced entirely at compile time; the C runtime, generated code and program behaviour are untouched.

## 12. Diagnostics and Error Messages

This PRD's own codes, which exercise the format it introduces:

- `E-DIAG-UNREG` — a diagnostic was constructed with a code absent from the registry.
- `E-DIAG-DUP` — two registry entries share a code, or a code's prefix disagrees with its severity.
- `E-DIAG-FMT` — a code literal does not match the grammar.
- `W-DIAG-UNUSED` — a registered code is never emitted by any call site.

## 13. Acceptance Criteria

- Every compiler error and warning prints a code in the documented form.
- `kova check` on a file with a known error produces `error[E-TYPE-014]: cannot assign i64 to u8` (code plus the existing message, unchanged).
- The registry rejects a duplicate code, a malformed code, and a severity/prefix mismatch.
- A diagnostic constructed without a code does not compile.
- Every registry entry is emitted by at least one call site; the unused-code test fails if one is not.
- All existing negative fixtures are migrated and the full suite is green.
- Message text is preserved verbatim for every migrated fixture — only the code prefix is added.
- `work/README.md` documents the format, the grammar, and where codes are listed.

## 14. Test Coverage

- **Registry unit tests**: duplicate detection, grammar validation, severity/prefix agreement, unused-entry detection.
- **Rendering tests**: error form, warning form, span alignment, multi-line messages, and the interaction with existing span formatting.
- **Migration tests**: every migrated fixture asserts code plus text; a fixture asserting only text (no code) fails the new expectation.
- **Negative tests**: a malformed code literal, a duplicate registration and an unregistered code each produce `E-DIAG-FMT`, `E-DIAG-DUP`, `E-DIAG-UNREG` respectively.
- **Regression**: the full integration and acceptance suites pass after migration, proving the change touched identity only and not behaviour.

## 15. Migration and Compatibility

Mechanical and single-commit: rewrite the leading `error: ` of each negative fixture to `error[<CODE>]: ` with the code the implementation now emits, leaving the message text byte-identical. The same for `warning: ` → `warning[<CODE>]: `.

Compatibility notes:

- The change is visible in output, so the migration must land with the implementation, in the same commit. A tree where code emits codes but fixtures expect prose is red.
- Because the message is preserved verbatim, users' muscle memory and existing documentation remain valid; only the prefix is new.
- No grammar or program semantics change, so no user program needs editing.

## 16. Safety and Security

Codes are fixed compiler constants — never interpolate file paths, user identifiers, or environment values into them. Messages keep their existing rules: no absolute paths that leak the build environment, no memory addresses. The code must never be able to encode user input, or it stops being a stable identifier and becomes a data channel.

## 17. Performance Considerations

Codes are compile-time constants; adding one string field to a diagnostic has no measurable effect on a failing compile and no effect at all on a successful one. Do not build the code string dynamically at emit time — use interned constants so compilation-time allocation stays flat and the registry can be checked statically.

## 18. Risks and Mitigations

- **Fixture churn (168 cases).** Mitigate with a scripted rewrite plus a byte-diff review that permits only the prefix to change; the diff must show message text untouched.
- **Code proliferation and duplication.** Different call sites inventing near-identical codes. Mitigate by reviewing the registry as a user-facing surface, one entry per actionable condition, with the summary written for a user rather than a compiler developer.
- **Test brittleness just moves.** Assertions now pin codes; that is intended, since codes are the thing promised to be stable — but it means a wrongly chosen code is expensive to change. Choose codes deliberately and reserve retired ones.
- **Half-migrated suites.** Land in one commit; never leave the tree with mixed formats.

## 19. Rollout Plan

1. Land the registry, the `Code` type, rendering, and the constructor change with a handful of codes.
2. Assign codes to every existing construction site; the unused/duplicate tests drive completeness.
3. Migrate fixtures mechanically; run the full suite.
4. Document the format in `work/README.md` and publish the code list.
5. Only then start the remaining PRDs, whose negative tests assert codes from the outset.

Every later PRD lists this one under "Must be implemented after".

## 20. Open Questions

- Prefix form (`error[E-X]: msg`) versus suffix form (`error: msg [E-X]`): prefix is conventional; suffix would let existing substring assertions keep passing and shrink the migration.
- Should warnings share the numeric space with errors, or keep entirely separate namespaces per area?
- Do codes need a documented stability guarantee across major versions, or only within one?
- Should the registry summary text be surfaced anywhere (docs generation), or kept internal?
