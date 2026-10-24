# Implement the Kova PRD Roadmap

You are the implementing engineer for the Kova compiler. Forty-one PRDs define the roadmap. Implement all forty-one, in priority order, one PRD per commit, from `p1-00` through `p4-10`, running straight through without waiting for approval between PRDs.

## 0. Ground rules that override everything else

- **The PRDs are the specification.** Each file states goals, non-goals, proposed syntax, semantics, compiler and runtime requirements, diagnostics, acceptance criteria, test coverage, risks and rollout. Where a PRD and the current code disagree, the PRD wins; where the PRD is silent, match the closest existing Kova convention rather than inventing a new one.
- **Do exactly the PRD in front of you.** Do not pull forward work from a later PRD because it is convenient, and do not expand a PRD into a redesign. If implementing `p3-02` requires a change that properly belongs to `p3-04`, implement the minimum needed to satisfy `p3-02`'s acceptance criteria and record the seam in the commit message.
- **Report reality.** Never mark a PRD complete whose acceptance criteria you did not actually demonstrate. A reported failure is useful; a false success poisons every later PRD that depends on it.
- **Never leave the tree broken.** Every commit must build and pass the full suite. If you cannot finish a PRD, stop, restore a clean tree, and report — do not commit partial work to keep moving.

## 1. Order is fixed and dependency-driven

- `prds/PRD-INDEX.md` is the authoritative sequence. **The numeric filename prefix *is* the rank**: `p1-00` is first, `p4-10` is last. Read the index once at the start and follow it exactly.
- Each PRD opens with `## Priority and Implementation Order`, which lists **Must be implemented after** and **Unblocks**. Treat that list as a hard precondition, not advice.
- **Do not start a PRD until every priority in its "Must be implemented after" list has been completed and committed.** Verify this against `git log`, not memory.
- **Do not reorder.** No "this one is nearly done, let me finish it first", no pulling a small PRD forward to unblock yourself, no deferring a hard PRD to the end. If you believe an ordering is genuinely wrong, stop and report it; do not unilaterally depart from the plan.
- **One PRD, one commit.** Never batch two PRDs into one commit, even when they are small or share files.
- **Do not skip.** The ten PRDs whose status section reads "Implemented in Kova v1" — every PRD of P1 except the new `p1-00` (`p1-01` … `p1-09`) plus `p4-01` async — remain in the sequence in their ranked positions. They take the *verification* path described in §3, not the *implementation* path, and not a skip.

The sequence, grouped by tier (the index is still authoritative):

- **P1 Foundation** — `p1-00` stable diagnostic codes · `p1-01` cross-module crate system · `p1-02` borrow checker · `p1-03` generics and monomorphization · `p1-04` enums, payloads, pattern matching · `p1-05` match exhaustiveness · `p1-06` user-defined error conversion · `p1-07` first-class closures · `p1-08` traits and dynamic dispatch · `p1-09` mark-and-sweep GC
- **P2 Fast ergonomics** — `p2-01` path and use ergonomics · `p2-02` keyword arguments and defaults · `p2-03` string formatting and f-strings · `p2-04` slicing and ranges · `p2-05` unpacking and multiple assignment · `p2-06` expression-oriented control flow · `p2-07` structural pattern matching · `p2-08` if-let and while-let · `p2-09` match guards and or-patterns · `p2-10` comprehensions
- **P3 Type-system depth** — `p3-01` where clauses · `p3-02` associated types · `p3-03` attributes and derive · `p3-04` closure capture modes · `p3-05` turbofish and type ascription · `p3-06` raw and byte string literals · `p3-07` const generics · `p3-08` exception handling ergonomics · `p3-09` context managers · `p3-10` decorators · `p3-11` generators and lazy iteration
- **P4 Advanced** — `p4-01` async/await architecture · `p4-02` structured concurrency · `p4-03` failure as control flow and decides · `p4-04` effect specifiers and inference · `p4-05` live variables · `p4-06` open-world and closed-world functions · `p4-07` persistable types · `p4-08` code evolution and compatibility · `p4-09` archetypes and value semantics · `p4-10` persistent weak maps

Every PRD after `p1-00` lists it under "Must be implemented after", so the diagnostic registry is always the first thing you build — and its full suite must be green, with the existing fixtures migrated, before `p1-01` starts.

## 2. Repository setup and commit discipline

The repository root is `/root/kova/kova-compiler/work` — the directory that holds `pkg/`, `cmd/`, `runtime/`, `tests/` and `prds/`. It is **already a git repository** on branch `main` with exactly one commit, `4d3ea8b feat: first`, which holds the tree as the roadmap found it. That commit is the baseline: treat it as `chore: baseline before PRD implementation` and never amend, rebase or rewrite it. Do not `git init` anywhere, and do not create a second repository in the parent directory.

Every path in this document is relative to that root: `prds/PRD-INDEX.md`, `pkg/lexer`, `runtime/kova.c`, `tests/integration/`, `README.md`.

`git config user.name` and `git config user.email` are **unset** in this repository. Set them locally before the first commit (`Kova Agent <kova-agent@localhost>`), or your commits will be authored by whatever machine account happens to be configured, which makes the log useless for attribution.

An `origin` remote points at `https://github.com/jymchng/kova.git`. **Never push to it.** Do not add a second remote, do not open a pull request, do not "back up" your work with `git push`. Everything you produce stays in the local log; the log *is* the deliverable.

One hygiene commit is owed before the first PRD, because the baseline commit has neither of these:

1. Add a `.gitignore` covering what the tree produces as it is built and tested: `kova`, `out.ll`, `*.o`, `*.ll`, `*.test`, `__pycache__/`, `.agenthicc/`, `.DS_Store`.
2. `git rm --cached kova`. The compiled compiler binary (6.3 MB) is tracked in the baseline commit. Left tracked, every PRD commit would carry a binary diff of the tool you just rebuilt, and `git status --porcelain` could never come back clean after `make build` — which is precisely the cleanliness check in point 4. Taking it out of the index (it remains in history) is what keeps each PRD commit a reviewable source diff.

   Land both as one commit — `chore: ignore build artifacts and untrack the kova binary` — so they never contaminate a feature diff.

3. Then exactly one commit per finished PRD, in rank order.
4. **Tree must be clean between PRDs**: `git status --porcelain` empty before you start the next one. No leftover debug prints, scratch files, or commented-out experiments carried forward.
5. **Do not amend, squash or rebase** commits you already made. If a later PRD breaks an earlier one, fix it inside the later PRD's commit and say so in that commit message.
6. Commit message form — the priority id is mandatory, so the log is walkable:

   ```
   feat(p2-02): keyword arguments and defaults

   - <acceptance criterion 1, verbatim from the PRD>
   - <acceptance criterion 2>
   ...
   Tests: <new test files / fixtures added>
   Docs: <README section and other files updated>
   ```

   Verification-path PRDs use `verify(p1-01): cross-module crate system hardening` and must state what was audited, what gap was found, and what was fixed or added.

## 3. The loop for each PRD

Every PRD gets the same five steps, in order. The next PRD does not start until all five are done.

### Step 1 — Read the PRD and turn it into a checklist

Read the whole file before writing code. From it, extract:

- **Acceptance criteria** — copy them verbatim into a checklist. These are the definition of done; nothing else is. They go in the commit body.
- **Diagnostics** — the diagnostics the PRD specifies, with the codes it assigns (for example `E-FAIL-CTX`). Each one becomes a negative test. §4.2 says exactly what such a test must assert: the registered code and the message it prefixes.
- **Proposed syntax and semantics** — the exact surface form to implement, including what it must *reject*.
- **Non-goals** — a list of things you must not build. Straying here is how a small PRD turns into a rewrite.
- **"Must be implemented after"** — confirm each entry already has a commit; `git log --oneline` is the evidence.

If two acceptance criteria contradict each other or the PRD is genuinely ambiguous about observable behaviour, stop and report the conflict rather than picking one silently.

### Step 2 — Implement

Make the smallest coherent change that satisfies the acceptance criteria. Put code where the compiler already keeps that concern — do not introduce a parallel path:

| Concern | Location |
| --- | --- |
| Tokens, keywords, literals | `pkg/lexer` |
| Syntax tree nodes | `pkg/ast` |
| Grammar | `pkg/parser` |
| Types, scopes, resolution, checks, HIR | `pkg/sema` |
| IR emission and lowering | `pkg/codegen/llvm` |
| Runtime support (GC, strings, I/O) | `runtime/kova.c`, `runtime/kova.h` |
| Standard library | `std/*.kova` |
| Driver flags | `cmd/kova` |

Rules for the diff:

- Follow the conventions of the file you are editing — naming, error construction, span handling, existing helpers. A PRD implemented in a foreign style is a future bug.
- Every diagnostic must carry a source span precise enough to underline the offending construct. Never emit an error without one.
- Prefer failing loudly over guessing silently: an unimplemented corner of the feature should produce a clear "not yet supported" diagnostic, not silently wrong code.
- Do not leave commented-out experiments, debug prints, or dead branches in the tree.

### Step 3 — Test

The test bar is specified in §4 and is not negotiable per PRD. In short: positive cases, negative cases asserting the PRD's exact diagnostic text, an end-to-end fixture, and a regression check that pre-existing behaviour is untouched.

### Step 4 — Document

Documentation duties are in §4. A PRD is not done while its feature is undocumented.

### Step 5 — Gate, then commit

Before committing, all three suites must pass **on the current tree**:

```sh
make test              # go test ./... — full unit suite (slow: pkg/harness alone is ~80s; do not kill it)
make test-integration  # compile + link + run every tests/integration case, compare against .expected
make test-acceptance   # complete programs under tests/acceptance
```

If any suite is red, the PRD is not done — go back to Step 2. A green `make test` is not sufficient on its own: the integration and acceptance harnesses are what exercise the compiler end to end, and they are where a codegen or runtime regression actually shows up.

Then confirm `git status --porcelain` lists only files you intended to change, stage them explicitly by path, and commit with the message form from §2: `feat(pN-NN)` or `verify(pN-NN)`, the acceptance criteria as bullets, and `Tests:` / `Docs:` trailers.

### The two paths

**Implementation path — `feat(pN-NN)`.** For the thirty-one PRDs whose status reads "Proposed for Kova v1.x". Implement the feature from scratch against the PRD contract, then Step 3–5 as written.

**Verification path — `verify(pN-NN)`.** For exactly these ten PRDs, whose status reads "Implemented in Kova v1": `p1-01`, `p1-02`, `p1-03`, `p1-04`, `p1-05`, `p1-06`, `p1-07`, `p1-08`, `p1-09`, `p4-01`. Thirty-one plus ten is forty-one; if you count anything else, re-read §1. The feature exists; your job is to prove it, and to close the gap where it does not hold:

1. Read the existing implementation and the PRD contract side by side.
2. For each acceptance criterion, find the test that proves it. If there is none, write one — that is the most common real finding.
3. Where the code genuinely does not deliver what the PRD specifies, that is a gap: fix it, minimally.
4. Where the PRD is satisfied, add the missing proof, not a rewrite. **Do not rebuild working subsystems from scratch and do not refactor beyond what the acceptance criteria demand.**
5. The commit message must state: what was audited, which criteria had no coverage, what gap (if any) was found, and what was fixed versus newly tested.

The verification PRDs are the foundation the other thirty-one lower onto. Treat a gap found here as high severity: fix it now, in this commit, because every later PRD assumes this one is solid.

### Splitting a large PRD (the only exception to one-PRD-one-commit)

If a PRD cannot be completed in a single green commit, split it by ordinal — `feat(p3-07/1)`, `feat(p3-07/2)` — with every commit individually green and the PRD counting as complete only when the last lands. Batching two *different* PRDs into one commit is still forbidden. Record the split in the final commit body so the log stays walkable.

### Failure protocol — stop clean and report

When a PRD cannot be finished:

1. **Do not commit broken code and do not report it as done.**
2. Restore the last green state: stash or discard your changes, confirm `git status --porcelain` is empty, and confirm the gate passes at that commit.
3. Write a report containing: the PRD id, what you attempted, the failing command and its **exact** output, your hypothesis for the cause, what decision or prerequisite would unblock it, and the list of files you touched.
4. Check the blocked PRD's "Unblocks" list. **Any PRD that depends on it must not be attempted** — attempting a dependent on a broken foundation produces code that has to be thrown away. If later PRDs are independent of the failure, you may continue with those and note the gap in each of their commit messages.
5. If PRDs remain blocked, stop the run and report the blocked chain rather than improvising around it.

Never rewrite history to hide a failure. A visible unreachable PRD with an honest report is a workable state; a clean-looking log with a silently broken feature is not.

## 4. The quality bar: tests and documentation

A PRD is done when it is *proven* and *documented*, not when it compiles. "Robust and extensive" is not a mood — it is the specific, checkable set below, applied identically to all forty-one PRDs. A PRD that adds no tests is not complete, however much code it contains.

### 4.1 The three harnesses that already exist

Use these. Do not invent a fourth testing mechanism, and do not add a new framework.

| Layer | Location | Run by | Use it for |
| --- | --- | --- | --- |
| Go unit tests | `pkg/<area>/*_test.go` | `make test` | Token streams, AST shape, resolver/type-checker behaviour, specific diagnostic messages, lowering details |
| Integration | `tests/integration/` | `make test-integration` | One behaviour per case, end to end: lex → parse → sema → IR → link with the C runtime → execute → compare stdout |
| Acceptance | `tests/acceptance/` | `make test-acceptance` | Complete programs written the way a user would write them, spanning several features |

The two end-to-end harnesses share one convention. A case is `<name>.kova` (or `<name>/main.kova`) plus `<name>.expected`:

- **Positive** — `.expected` holds the exact expected stdout; the program must compile, run, and match byte for byte.
- **Negative** — `.expected` starts with `error[<CODE>]: <message>` (the form `p1-00` introduces); the case passes only if the compiler exits **non-zero** *and* its output contains that text. A case that compiles successfully fails, and so does one that dies differently.
- **Warning** — `.expected` starts with `warning[<CODE>]: <text>`; the program must type-check (exit 0) *and* emit that warning.
- **Runtime panic** — `.expected` starts with `runtime_panic: <text>`; the program must compile and link cleanly, then abort with a non-zero exit status and that text on stderr. This is the convention for anything the language rejects at run time rather than at compile time (bounds, division by zero, `unwrap` on `Err`). Ten fixtures already use it; follow their shape.
- **Stdin** — `<name>.stdin` is piped into the program; `<name>.stdin_closed` runs with stdin closed, which is how I/O error paths are exercised.
- A step that times out is always a failure. The harness enforces a wall-clock limit precisely so a hang cannot masquerade as a pass, and it is why a killed compiler can never satisfy a negative case.

### 4.2 Diagnostic codes: assert the code, then the message

`p1-00` lands a central registry in `pkg/diagnostics` and changes the output form to

```
error[E-TYPE-014]: cannot assign i64 to u8
warning[W-MATCH-003]: unreachable match arm
```

so a code is a stable identity and the message is prose that may be reworded. Every PRD written before `p1-00` assumes this: their diagnostics sections assign codes, and their acceptance criteria call for negative tests that assert them.

- **Assert the code, then the text.** A negative fixture's `.expected` starts with the full prefix the compiler prints — `error[<CODE>]: <message>`. Pin the code: that is the part promised to be stable, and the part a failing build should tell you changed. Pin the message too, because the harness compares text and a reworded message should require a deliberate fixture edit, not slip through.
- **Take the code from the PRD, not from imagination.** If the PRD names a code, that exact code is what the compiler must emit. If a PRD states a diagnostic without a code, add a registry entry in this PRD's commit and note it — do not invent a code on the fly without registering it, because unregistered codes fail `p1-00`'s own invariants.
- **Warnings follow the same rule** with a `W-` prefix, and a warning fixture still has to type-check (exit 0) while emitting the text.
- **`p1-00` migrates the existing fixtures.** It rewrites the leading `error: ` of all 168 negative fixtures (154 in `tests/integration`, 14 in `tests/acceptance`) and the `warning: ` prefix of the four warning fixtures to carry codes, preserving message text byte for byte. You do not hand-edit those 168 files in a later PRD; you add codes only for the diagnostics your PRD introduces.
- **A PRD that needs a new code adds it in that PRD's commit** — registry entry, emission site, negative fixture — and never leaves an emitted diagnostic without a registered code, or the unused/missing-code invariants from `p1-00` go red.

### 4.3 The tests every PRD owes

1. **Positive cases.** At least one per acceptance criterion, and more where the PRD has a semantics or forms table. Cover the values the PRD's semantics section actually names: empty, single-element, boundary, zero-length, overflow, non-ASCII, and the "valid but unusual" spellings of the new syntax. A feature that only works on the happy example from the PRD is not implemented.
2. **Negative cases.** One per rejection rule and per entry in the PRD's diagnostics section, asserting the diagnostic's registered code, its message text, and the non-zero exit. Add **near-miss** cases too — programs that look like they should be rejected but are legal. This is what stops a check from being over-strict, and over-strict checks break working user code.
3. **End-to-end fixture.** At least one new `tests/integration/` case named for the feature, with its `.expected`, plus a `tests/acceptance/` program for anything a user can actually write. Use `.stdin` where input is involved.
4. **Regression coverage.** Identify the existing behaviour your change is most likely to disturb and pin it explicitly — a new keyword versus existing identifiers, new pattern syntax versus existing match arms, new argument syntax versus positional calls, a new IR shape versus the old lowering. The full suite must also stay green, but do not rely on that alone: a suite can be green while the one behaviour you broke has no test.
5. **IR or runtime check** — for PRDs that change code generation. Run `./kova ir <case>.kova` and assert the emitted LLVM IR contains the construct you expect (a call, a branch, a bounds check, an allocation) and does **not** contain what the PRD says must be avoided (for example heap allocation on a hot path, or a runtime call the PRD promises to inline). For PRDs that touch `runtime/kova.c`, add a program that drives the runtime path and asserts observable output; the `test_gc_*` cases are the model for how to exercise runtime behaviour end to end.

**Each new test must be shown to do its job.** For an implementation-path PRD, confirm the test fails before the feature exists (revert the change, or write the test first). For a verification-path PRD, confirm the test would catch a regression — mutate the implementation temporarily and watch it fail. A test that passes both with and without the code proves nothing and is worse than no test, because it looks like coverage.

### 4.4 Documentation duties

Code without documentation is an unfinished PRD. Each PRD updates, at minimum:

1. **`README.md`.** This is the user-facing manual and it documents every language feature in depth. Add a section for the feature — or extend the closest existing section when the PRD extends an existing feature — matching the established style: a prose explanation that says *why* the feature exists and when to reach for it, a fenced `kova` code block whose example actually compiles, a table of forms or rules where the surface is tabular, and the diagnostics a user can hit with their messages. Look at `## Enum Payloads, Exhaustiveness, and Error Conversion` and follow its shape and voice: concrete, imperative, no marketing.
2. **`std/*.kova`.** Where the PRD adds or changes standard-library surface, update the affected module. These files document with a `//` line-comment header block describing the module and its public API (see `std/result.kova`), not `///`. Update both the header block and the function-level comments you change.
3. **The PRD's own status.** In `## 2. Status and Relationship to Existing Kova`, change "Proposed for Kova v1.x." to "Implemented in Kova v1.x." and add one line naming the commit that landed it and recording **any deviation** from the original spec. Deviations are normal; silent deviations are not.
4. **Any existing feature whose behaviour changes.** If your work changes user-visible behaviour of something already documented, update that section in the same commit. An undocumented behaviour change is a bug, and leaving it for later means it never happens.

A commit message is not documentation. Neither is a code comment where the README describes user-facing behaviour. If a user reading `README.md` cannot learn how to use the feature and what it will reject, the PRD is not done.
