#!/usr/bin/env python3
"""Prefix the Kova PRDs with an implementation-order priority.

Priority reflects *implementation order* derived from technical dependencies:
a PRD may not land before the features it lowers onto exist in the compiler.

  P1  Foundation        - blocking substrate; everything else lowers onto it
  P2  Fast ergonomics    - high value, low risk, few dependencies
  P3  Type system depth  - needs P1 type system, medium risk
  P4  Advanced           - runtime/ABI rework, high risk, long horizon

Renames prds/<slug>.md -> prds/p<tier>-<rank>-<slug>.md and inserts a
stable "Priority and Implementation Order" section into every file, then
regenerates prds/PRD-INDEX.md. Both paths are relative to the repository root
(prds/ is a sibling of this script's scripts/ directory).

The dependency graph
--------------------
Each PRD carries two lists in its generated section:

  Must be implemented after   the PRDs this one is gated on  (in-edges)
  Unblocks                    the PRDs gated on this one     (out-edges)

They are the *same* edge set seen from opposite ends: "A unblocks B" holds if
and only if B lists A under "Must be implemented after". Both lists are written
out in full in every PRD so a reader never has to reconstruct the graph by
grep, but maintaining them by hand made them drift: thirteen of the 110 edges
were named only on the dependent side. `validate_graph()` now recomputes the
inverse and refuses to write any file unless the two sides agree exactly, so a
future edit that touches one list without the other fails loudly instead of
silently publishing a half-truth. The same check rejects self-edges, unknown
slugs, cycles, and any dependency ranked at or after its dependent (which would
make the numeric prefix stop being a valid implementation order).
"""

from __future__ import annotations

import sys
from pathlib import Path

PRD_DIR = Path(__file__).resolve().parent.parent / "prds"

# slug: (tier, rank, rationale, depends_on, unblocks)
PRIORITY: dict[str, tuple[int, int, str, tuple[str, ...], tuple[str, ...]]] = {
    # ---------------------------------------------------------------- P1 ----
    "diagnostic-error-codes": (
        1, 0,
        "Every other PRD specifies its errors by code and requires negative tests "
        "that assert that code, but the compiler emits none today: 175 distinct "
        "code identifiers appear across the other forty PRDs and zero appear in "
        "pkg/diagnostics or in any of the 446 integration fixtures. Stable "
        "identifiers must exist before any other diagnostic-bearing feature is "
        "tested.",
        (),
        (),  # filled in below: this PRD unblocks every other one
    ),
    "cross-module-crate-system": (
        1, 1,
        "Every other PRD lands as code that spans modules. The module graph, "
        "visibility rules, import resolution and nova boundaries must be stable "
        "before feature work is layered on top of them, otherwise every later PRD "
        "needs to be re-validated against a moving module model.",
        (),
        (
            "generics-and-monomorphization",
            "rust-style-path-and-use-ergonomics",
            "verse-code-evolution-and-compatibility",
        ),
    ),
    "borrow-checker": (
        1, 2,
        "Ownership and borrow rules define the semantics that closures, async "
        "tasks, GC pinning and value semantics must respect. Changing the borrow "
        "model after those features exist invalidates all of them, so it is the "
        "second foundation stone.",
        (),
        (
            "first-class-closures",
            "rust-style-closure-capture-modes",
            "async-await-architecture",
            "verse-archetypes-and-value-semantics",
        ),
    ),
    "generics-and-monomorphization": (
        1, 3,
        "Payload enums, trait bounds, const generics, associated types and closure "
        "values all lower through monomorphization. It is the substrate for the "
        "entire type-system half of the list.",
        ("cross-module-crate-system",),
        (
            "first-class-closures",
            "enums-payloads-and-pattern-matching",
            "traits-and-dynamic-dispatch",
            "rust-style-where-clauses",
            "rust-style-const-generics",
            "rust-style-associated-types",
            "rust-style-turbofish-and-type-ascription",
            "verse-archetypes-and-value-semantics",
        ),
    ),
    "enums-payloads-and-pattern-matching": (
        1, 4,
        "Sum types are the data-modelling primitive behind Option/Result, error "
        "conversion, `if let`, structural pattern matching and code-evolution "
        "guarantees. Nothing user-facing about data modelling works without them.",
        ("generics-and-monomorphization",),
        (
            "match-exhaustiveness",
            "user-defined-error-conversion",
            "rust-style-if-let-and-while-let",
            "rust-style-match-guards-and-or-patterns",
            "python-style-structural-pattern-matching",
            "python-style-unpacking-and-multiple-assignment",
            "verse-expression-oriented-control-flow",
            "rust-style-attributes-and-derive",
        ),
    ),
    "match-exhaustiveness": (
        1, 5,
        "Exhaustiveness is what makes payload enums safe to refactor. Shipping "
        "enums without it leaves silent runtime holes, and every later PRD that "
        "adds variants (errors, effects, evolution) depends on the checker.",
        ("enums-payloads-and-pattern-matching",),
        (
            "rust-style-match-guards-and-or-patterns",
            "python-style-structural-pattern-matching",
            "verse-failure-as-control-flow-and-decides",
            "verse-code-evolution-and-compatibility",
        ),
    ),
    "user-defined-error-conversion": (
        1, 6,
        "Result-returning APIs appear in nearly every later stdlib and application "
        "feature. `?`-style conversion ergonomics must exist before those APIs "
        "proliferate, or the stdlib has to be rewritten a second time.",
        ("enums-payloads-and-pattern-matching",),
        (
            "python-style-exception-handling-ergonomics",
            "python-style-context-managers",
            "verse-persistable-types",
        ),
    ),
    "first-class-closures": (
        1, 7,
        "Closures are a lowering prerequisite for decorators, generators, async "
        "tasks, live variables and open-world dispatch. They must exist, with "
        "defined capture semantics, before any of those PRDs can be parsed.",
        ("borrow-checker", "generics-and-monomorphization"),
        (
            "rust-style-closure-capture-modes",
            "python-style-decorators",
            "python-style-generators-and-lazy-iteration",
            "async-await-architecture",
            "verse-live-variables",
        ),
    ),
    "traits-and-dynamic-dispatch": (
        1, 8,
        "Trait bounds and vtables gate associated types, where clauses, derive, "
        "context managers, generators, persistable types and open-world "
        "functions. It is the last foundation piece before ergonomics work.",
        ("generics-and-monomorphization",),
        (
            "rust-style-where-clauses",
            "rust-style-associated-types",
            "rust-style-attributes-and-derive",
            "python-style-context-managers",
            "verse-open-world-and-closed-world-functions",
            "verse-persistable-types",
            "async-await-architecture",
            "verse-archetypes-and-value-semantics",
        ),
    ),
    "mark-and-sweep-garbage-collection": (
        1, 9,
        "Already implemented and verified (conservative stack-root scanning plus "
        "`setjmp` register-flush roots; tests test_gc_collect_live, test_gc_stress, "
        "test_gc_retain_vec, test_gc_retain_closure). It stays in P1 because it is "
        "the memory substrate for generators, async tasks, weak maps and "
        "persistable graphs, and must be regression-locked before they land.",
        (),
        (
            "python-style-generators-and-lazy-iteration",
            "async-await-architecture",
            "verse-persistent-weak-maps",
            "verse-persistable-types",
        ),
    ),
    # ---------------------------------------------------------------- P2 ----
    "rust-style-path-and-use-ergonomics": (
        2, 1,
        "Cheap parser and resolver work that sits directly on the P1 module "
        "system. It shortens every example and test written for the remaining 38 "
        "PRDs, so it pays for itself almost immediately.",
        ("cross-module-crate-system",),
        (),
    ),
    "python-style-keyword-arguments-and-defaults": (
        2, 2,
        "Pure call-site and argument-lowering work with no type-system dependency. "
        "It removes boilerplate from the stdlib APIs that later PRDs use, so it "
        "should precede them.",
        (),
        (),
    ),
    "python-style-string-formatting-and-fstrings": (
        2, 3,
        "Self-contained lexer/sema feature that immediately improves diagnostics, "
        "test fixtures and logging output for all subsequent work.",
        (),
        (),
    ),
    "python-style-slicing-and-ranges": (
        2, 4,
        "Independent of the type system and required by comprehensions and the "
        "collection-heavy stdlib work that follows.",
        (),
        ("python-style-comprehensions",),
    ),
    "python-style-unpacking-and-multiple-assignment": (
        2, 5,
        "Destructuring shares pattern-lowering machinery with structural pattern "
        "matching. Implementing it first means the pattern matcher is written once "
        "instead of twice.",
        ("enums-payloads-and-pattern-matching",),
        (
            "python-style-structural-pattern-matching",
            "python-style-comprehensions",
        ),
    ),
    "verse-expression-oriented-control-flow": (
        2, 6,
        "Blocks-as-expressions remove the special-case codegen that `if let`, "
        "comprehensions, and the later failure/effect PRDs would otherwise each "
        "need. Cheapest while the CFG builder is still small.",
        ("enums-payloads-and-pattern-matching",),
        (
            "rust-style-if-let-and-while-let",
            "python-style-comprehensions",
            "verse-failure-as-control-flow-and-decides",
            "verse-live-variables",
        ),
    ),
    "python-style-structural-pattern-matching": (
        2, 7,
        "Natural follow-on to payload enums, exhaustiveness and destructuring: it "
        "reuses the matcher and the unpack lowering already built in P1 and P2.",
        (
            "enums-payloads-and-pattern-matching",
            "match-exhaustiveness",
            "python-style-unpacking-and-multiple-assignment",
        ),
        (),
    ),
    "rust-style-if-let-and-while-let": (
        2, 8,
        "Sugar over `match`; almost free once blocks are expressions and "
        "exhaustiveness exists, and it makes the parser's `if` handling final.",
        ("verse-expression-oriented-control-flow", "enums-payloads-and-pattern-matching"),
        ("verse-failure-as-control-flow-and-decides",),
    ),
    "rust-style-match-guards-and-or-patterns": (
        2, 9,
        "Extends the matcher built in P1-05 while that code is still fresh; small "
        "incremental cost and it closes the most common ergonomic gap in `match`.",
        ("match-exhaustiveness", "enums-payloads-and-pattern-matching"),
        (),
    ),
    "python-style-comprehensions": (
        2, 10,
        "Eager comprehension lowering reuses ranges, block expressions and "
        "destructuring. Lazy/generator-backed variants are deliberately out of "
        "scope here: they follow the generator PRD (P3-11) rather than preceding "
        "it.",
        (
            "python-style-slicing-and-ranges",
            "verse-expression-oriented-control-flow",
            "python-style-unpacking-and-multiple-assignment",
        ),
        (),
    ),
    # ---------------------------------------------------------------- P3 ----
    "rust-style-where-clauses": (
        3, 1,
        "Surface syntax over the bound checker that P1-08 already provides; cheap "
        "to add and it makes the generic APIs used by later PRDs readable.",
        ("traits-and-dynamic-dispatch", "generics-and-monomorphization"),
        ("rust-style-associated-types",),
    ),
    "rust-style-associated-types": (
        3, 2,
        "Completes the trait model and is required by the Iterator protocol that "
        "generators and comprehensions consume. Associated-type bounds are written "
        "with where clauses, so those land first.",
        (
            "traits-and-dynamic-dispatch",
            "generics-and-monomorphization",
            "rust-style-where-clauses",
        ),
        (
            "python-style-generators-and-lazy-iteration",
            "python-style-context-managers",
        ),
    ),
    "rust-style-attributes-and-derive": (
        3, 3,
        "Derive unblocks equality, ordering, debugging and serialization for every "
        "later PRD's fixtures and tests; it must exist before persistable types.",
        ("traits-and-dynamic-dispatch", "enums-payloads-and-pattern-matching"),
        ("python-style-decorators", "verse-persistable-types"),
    ),
    "rust-style-closure-capture-modes": (
        3, 4,
        "Refines closure lowering after closures have real users. This is a codegen "
        "and borrowck refinement, not new surface area, so it follows P1-07 "
        "feedback.",
        ("first-class-closures", "borrow-checker"),
        (),
    ),
    "rust-style-turbofish-and-type-ascription": (
        3, 5,
        "Diagnostics-driven ergonomics for generic call sites, best specified after "
        "the P1/P2 generic tests reveal where inference actually fails.",
        ("generics-and-monomorphization",),
        (),
    ),
    "rust-style-raw-and-byte-string-literals": (
        3, 6,
        "Isolated lexer feature with no type-system dependency; scheduled with the "
        "stdlib binary/crypto work that needs it rather than earlier.",
        (),
        (),
    ),
    "rust-style-const-generics": (
        3, 7,
        "Extends monomorphization with value parameters. Higher risk than the rest "
        "of this tier, so it lands only after generic codegen has settled.",
        ("generics-and-monomorphization",),
        (),
    ),
    "python-style-exception-handling-ergonomics": (
        3, 8,
        "Wraps the P1 error model in try/except-style ergonomics without changing "
        "semantics; needs error conversion to be final first.",
        ("user-defined-error-conversion",),
        ("python-style-context-managers",),
    ),
    "python-style-context-managers": (
        3, 9,
        "Needs a trait protocol with an associated guard type plus deterministic "
        "drop ordering, so P1-06, P1-08 and P3-02 must be stable before it can be "
        "specified precisely.",
        (
            "traits-and-dynamic-dispatch",
            "user-defined-error-conversion",
            "rust-style-associated-types",
            "python-style-exception-handling-ergonomics",
        ),
        (),
    ),
    "python-style-decorators": (
        3, 10,
        "Requires attribute syntax and first-class closure values to both exist, "
        "which places it after the attribute and closure PRDs.",
        ("first-class-closures", "rust-style-attributes-and-derive"),
        (),
    ),
    "python-style-generators-and-lazy-iteration": (
        3, 11,
        "State-machine lowering over GC-managed frames, requiring closures, GC and "
        "the Iterator trait. Highest-risk item in this tier, so it is scheduled "
        "last within P3.",
        (
            "first-class-closures",
            "mark-and-sweep-garbage-collection",
            "rust-style-associated-types",
        ),
        ("async-await-architecture",),
    ),
    # ---------------------------------------------------------------- P4 ----
    "async-await-architecture": (
        4, 1,
        "Large runtime and codegen investment that needs closures, traits and GC to "
        "exist. It is the entry point to the whole concurrency half of the list.",
        (
            "first-class-closures",
            "traits-and-dynamic-dispatch",
            "mark-and-sweep-garbage-collection",
            "borrow-checker",
            "python-style-generators-and-lazy-iteration",
        ),
        (
            "verse-structured-concurrency",
            "verse-effect-specifiers-and-inference",
            "verse-live-variables",
        ),
    ),
    "verse-structured-concurrency": (
        4, 2,
        "Builds directly on async tasks and specifies scopes, cancellation and "
        "joining; it cannot be specified before the task representation exists.",
        ("async-await-architecture",),
        (),
    ),
    "verse-failure-as-control-flow-and-decides": (
        4, 3,
        "Deep sema change touching every condition and loop. Much safer once "
        "expression lowering, `if let` and exhaustiveness are settled, so it comes "
        "after P2 rather than before.",
        (
            "verse-expression-oriented-control-flow",
            "rust-style-if-let-and-while-let",
            "match-exhaustiveness",
        ),
        ("verse-effect-specifiers-and-inference",),
    ),
    "verse-effect-specifiers-and-inference": (
        4, 4,
        "Effect inference must observe the final set of effects, including failure "
        "and async. Specifying it earlier would mean specifying it twice.",
        ("verse-failure-as-control-flow-and-decides", "async-await-architecture"),
        ("verse-live-variables", "verse-persistent-weak-maps"),
    ),
    "verse-live-variables": (
        4, 5,
        "Observes writes to variables inside the final block, closure and async "
        "lowering, and it must agree with the effect annotations that P4-04 infers "
        "(a live binding is itself an observable effect).",
        (
            "verse-expression-oriented-control-flow",
            "first-class-closures",
            "async-await-architecture",
            "verse-effect-specifiers-and-inference",
        ),
        (),
    ),
    "verse-open-world-and-closed-world-functions": (
        4, 6,
        "Extends dispatch semantics beyond the vtable model, so it must follow the "
        "trait dispatch PRD and any dynamic linking decisions.",
        ("traits-and-dynamic-dispatch",),
        ("verse-code-evolution-and-compatibility",),
    ),
    "verse-persistable-types": (
        4, 7,
        "Requires derive for serialization, a stable GC object-graph format and "
        "error reporting for decode failures; it is the last prerequisite of the "
        "compatibility work.",
        (
            "rust-style-attributes-and-derive",
            "mark-and-sweep-garbage-collection",
            "user-defined-error-conversion",
            "traits-and-dynamic-dispatch",
        ),
        ("verse-code-evolution-and-compatibility", "verse-persistent-weak-maps"),
    ),
    "verse-code-evolution-and-compatibility": (
        4, 8,
        "Defines compatibility guarantees across serialized data, match "
        "exhaustiveness and module boundaries; it can only be specified once all "
        "three exist.",
        (
            "verse-persistable-types",
            "cross-module-crate-system",
            "match-exhaustiveness",
            "verse-open-world-and-closed-world-functions",
        ),
        (),
    ),
    "verse-archetypes-and-value-semantics": (
        4, 9,
        "Reworks value versus reference semantics across the whole language. Only "
        "safe once ownership, generics and traits are fully settled, and it is the "
        "most invasive remaining change.",
        ("borrow-checker", "generics-and-monomorphization", "traits-and-dynamic-dispatch"),
        (),
    ),
    "verse-persistent-weak-maps": (
        4, 10,
        "Module-scoped weak tables layered on the GC and the persistence format, so "
        "it is the final item: both substrates must be frozen first.",
        (
            "mark-and-sweep-garbage-collection",
            "verse-persistable-types",
            # Section 9 ("Sema must check effects for reads/writes"), section 11
            # (E-PMAP-EFFECT) and section 12's "reads and writes require correct
            # effects" cannot be met without an effect annotation to check.
            "verse-effect-specifiers-and-inference",
        ),
        (),
    ),
}

# The diagnostic-code PRD is a prerequisite for every other PRD: each one names
# codes in its diagnostics section and asserts them in its negative tests. Apply
# that edge here instead of repeating it in 40 tuples, which keeps the data
# readable and the graph symmetric by construction.
_PREREQ = "diagnostic-error-codes"
for _slug, (_t, _r, _rationale, _deps, _unb) in list(PRIORITY.items()):
    if _slug == _PREREQ:
        continue
    PRIORITY[_slug] = (_t, _r, _rationale, tuple(_deps) + (_PREREQ,), tuple(_unb))
_p_t, _p_r, _p_rationale, _p_deps, _ = PRIORITY[_PREREQ]
PRIORITY[_PREREQ] = (
    _p_t, _p_r, _p_rationale, _p_deps,
    tuple(s for s in PRIORITY if s != _PREREQ),
)

TIER_NAMES = {
    1: "Foundation",
    2: "Fast ergonomics",
    3: "Type-system depth",
    4: "Advanced and experimental",
}

TIER_BLURB = {
    1: "Blocking substrate. Every later PRD lowers onto these; a change here invalidates later work.",
    2: "High value, low risk. Small parser/sema surface with few dependencies, done while the front end is stable.",
    3: "Needs the P1 type system. Medium risk, mostly additive, unlocks the remaining ergonomics.",
    4: "Runtime, ABI or semantic rework. High risk and long horizon; sequenced by dependency, not by appeal.",
}

SECTION = "## Priority and Implementation Order"


def build_section(slug: str, tier: int, rank: int,
                  rationale: str, depends: tuple[str, ...],
                  unblocks: tuple[str, ...], all_slugs: dict[str, str]) -> str:
    lines = [SECTION, ""]
    lines.append(f"- **Priority:** P{tier}-{rank:02d} (tier {tier} of 4 — {TIER_NAMES[tier]})")
    lines.append(f"- **Tier rationale:** {TIER_BLURB[tier]}")
    lines.append("- **Why this position:** " + " ".join(rationale.split()))
    if depends:
        deps = ", ".join(
            all_slugs[d] for d in sorted(depends, key=lambda s: PRIORITY[s][:2])
        )
        lines.append(f"- **Must be implemented after:** {deps}")
    else:
        lines.append("- **Must be implemented after:** nothing — this is an entry point of the plan")
    if unblocks:
        unlocked = ", ".join(
            all_slugs[u] for u in sorted(unblocks, key=lambda s: PRIORITY[s][:2])
        )
        lines.append(f"- **Unblocks:** {unlocked}")
    else:
        lines.append("- **Unblocks:** no other PRD in this set (leaf feature)")
    lines.append(
        "- **Sequencing rule:** do not start this PRD until every PRD listed under "
        "\"Must be implemented after\" has landed and its acceptance criteria are "
        "green in CI."
    )
    lines.append("")
    return "\n".join(lines)


def validate_graph() -> list[str]:
    """Return every way the dependency graph fails to be a valid order.

    The graph is written twice in the data (once as "Must be implemented after",
    once as "Unblocks"), so it can be written wrong in four ways: the two halves
    disagree, an edge names a PRD that is not in the plan or names itself, the
    graph has a cycle, or an edge points at a PRD that is not ranked strictly
    earlier. Any of those makes the numeric filename prefix a lie, so the caller
    refuses to write files when the list is non-empty.
    """
    problems: list[str] = []
    rank = {slug: (t, r) for slug, (t, r, *_rest) in PRIORITY.items()}
    depends = {slug: set(deps) for slug, (*_h, deps, _u) in PRIORITY.items()}
    unblocks = {slug: set(unb) for slug, (*_h, _d, unb) in PRIORITY.items()}

    def fmt(slug: str) -> str:
        t, r = rank[slug]
        return f"P{t}-{r:02d} {slug}"

    for slug in PRIORITY:
        for dep in sorted(depends[slug]):
            if dep not in PRIORITY:
                problems.append(f"{slug}: depends on unknown PRD {dep!r}")
                continue
            if dep == slug:
                problems.append(f"{fmt(slug)}: depends on itself")
            elif rank[dep] >= rank[slug]:
                problems.append(
                    f"{fmt(slug)}: depends on {fmt(dep)}, which is not ranked "
                    "strictly before it"
                )
            if slug not in unblocks[dep]:
                problems.append(
                    f"{fmt(slug)} depends on {fmt(dep)}, but {fmt(dep)} does not "
                    f"list {fmt(slug)} under \"Unblocks\""
                )
        for target in sorted(unblocks[slug]):
            if target not in PRIORITY:
                problems.append(f"{slug}: unblocks unknown PRD {target!r}")
            elif slug not in depends[target]:
                problems.append(
                    f"{fmt(slug)} lists {fmt(target)} under \"Unblocks\", but "
                    f"{fmt(target)} does not depend on it"
                )

    # Depth-first search over "depends on": a back-edge to a node still on the
    # stack is a cycle, which would make the plan unimplementable as written.
    done: set[str] = set()
    stack: list[str] = []
    on_stack: set[str] = set()

    def walk(slug: str) -> None:
        stack.append(slug)
        on_stack.add(slug)
        for dep in sorted(depends[slug]):
            if dep not in PRIORITY or dep in done:
                continue
            if dep in on_stack:
                cycle = stack[stack.index(dep):] + [dep]
                problems.append("dependency cycle: " + " -> ".join(map(fmt, cycle)))
            else:
                walk(dep)
        stack.pop()
        on_stack.discard(slug)
        done.add(slug)

    for slug in sorted(PRIORITY, key=lambda s: rank[s]):
        if slug not in done:
            walk(slug)
    return problems


def main() -> int:
    problems = validate_graph()
    if problems:
        print(f"error: invalid dependency graph ({len(problems)} problem(s))", file=sys.stderr)
        for problem in problems:
            print(f"  - {problem}", file=sys.stderr)
        return 1

    if not PRD_DIR.is_dir():
        print(f"error: {PRD_DIR} not found", file=sys.stderr)
        return 1

    # Stems may already carry a `p<tier>-<rank>-` prefix from a previous run;
    # strip it so the script is idempotent.
    import re

    prefixed = re.compile(r"^p[1-9]-\d{2}-")
    # Only PRD documents count. The directory also holds PRD-INDEX.md and the
    # implementation prompt, which are not PRDs and must not be treated as
    # slugs the plan forgot to list.
    prd_files = [
        p for p in PRD_DIR.glob("*.md")
        if p.read_text(encoding="utf-8").lstrip().startswith("# PRD:")
    ]
    existing = sorted(prefixed.sub("", p.stem) for p in prd_files)
    missing = [s for s in PRIORITY if s not in existing]
    extra = [s for s in existing if s not in PRIORITY]
    if missing or extra:
        print(f"error: plan/file mismatch\n  missing={missing}\n  extra={extra}", file=sys.stderr)
        return 1

    ordered = sorted(PRIORITY.items(), key=lambda kv: (kv[1][0], kv[1][1]))
    label = {slug: f"P{t}-{r:02d}" for slug, (t, r, *_rest) in PRIORITY.items()}
    filename = {slug: f"p{t}-{r:02d}-{slug}.md" for slug, (t, r, *_rest) in PRIORITY.items()}

    renamed = 0
    for slug, (tier, rank, rationale, depends, unblocks) in ordered:
        # the file may already carry a prefix from a previous run
        candidates = sorted(PRD_DIR.glob(f"*{slug}.md"))
        if not candidates:
            print(f"error: missing file for {slug}", file=sys.stderr)
            return 1
        src = candidates[0]
        body = src.read_text(encoding="utf-8")
        section = build_section(slug, tier, rank, rationale, depends, unblocks, label)

        if SECTION in body:
            head, _, tail = body.partition(SECTION)
            # tail runs to the next top-level "## " heading
            marker = "\n## "
            idx = tail.find(marker)
            rest = "\n" + tail[idx + 1:] if idx != -1 else ""
            body = head.rstrip("\n") + "\n\n" + section + "\n" + rest
        else:
            lines = body.split("\n")
            # insert after the "# PRD: ..." title (and any blank line that follows)
            i = 0
            while i < len(lines) and not lines[i].startswith("# "):
                i += 1
            i += 1
            while i < len(lines) and lines[i].strip() == "":
                i += 1
            lines[i:i] = section.split("\n")
            body = "\n".join(lines)

        dst = PRD_DIR / f"p{tier}-{rank:02d}-{slug}.md"
        # remove any stale priority-prefixed copy of the same slug
        for stale in PRD_DIR.glob(f"p*-*-{slug}.md"):
            if stale != dst:
                stale.unlink()
        dst.write_text(body, encoding="utf-8")
        if dst != src:
            if src.exists():
                src.unlink()
            renamed += 1

    write_index(ordered, label, filename)
    print(f"renamed {renamed} PRDs, {len(ordered)} total")
    return 0


def write_index(ordered, label, filename) -> None:
    out = [
        "# Kova PRD Index — Implementation Order",
        "",
        "41 PRDs, ordered by the sequence in which they should be implemented. The "
        "numeric filename prefix *is* the priority: `p1-00-…` is first, `p4-10-…` is "
        "last.",
        "",
        "Priority is a dependency ordering, not an importance ranking. A PRD is "
        "early because later features lower onto it, not because it is more "
        "exciting. Each PRD repeats its own constraint set in the "
        "\"Priority and Implementation Order\" section.",
        "",
        "## How to read the dependency columns",
        "",
        "Each PRD lists two columns, and they are the same edges seen from "
        "opposite ends: \"A unblocks B\" holds if and only if B names A under "
        "\"Must be implemented after\". Both lists are written out in full rather "
        "than shortened to direct gates, so no reader has to reconstruct the "
        "graph by grep, and neither list is transitive.",
        "",
        "That invariant is enforced, not just documented: "
        "`scripts/apply_prd_priority.py` recomputes the inverse of every "
        "\"Must be implemented after\" entry and refuses to regenerate any file "
        "if the matching \"Unblocks\" entry is absent, if an edge names an "
        "unknown PRD or names itself, if the graph contains a cycle, or if an "
        "edge points at a PRD that is not ranked strictly earlier. The tables "
        "below show the gating direction only; the reverse direction lives in "
        "each PRD's \"Unblocks\" line.",
        "",
        "| Tier | Name | Meaning |",
        "| ---- | ---- | ------- |",
    ]
    for t in sorted(TIER_NAMES):
        out.append(f"| P{t} | {TIER_NAMES[t]} | {TIER_BLURB[t]} |")

    for tier in sorted(TIER_NAMES):
        out += ["", f"## P{tier} — {TIER_NAMES[tier]}", ""]
        out.append("| Order | PRD | Depends on |")
        out.append("| ----- | --- | ---------- |")
        for slug, (t, r, *rest) in ordered:
            if t != tier:
                continue
            # rest == [rationale, depends_on, unblocks]
            deps = rest[1]
            dep_txt = (
                ", ".join(label[d] for d in sorted(deps, key=lambda s: PRIORITY[s][:2]))
                if deps
                else "—"
            )
            out.append(f"| {label[slug]} | [{slug}]({filename[slug]}) | {dep_txt} |")

    out += [
        "",
        "## Reading the plan as milestones",
        "",
        "- **M1 (P1-00 … P1-09).** Stable diagnostic codes and the registry that "
        "enforces them, then the module system, ownership, generics, sum types, "
        "exhaustiveness, error conversion, closures, traits, GC. After M1 the "
        "compiler can express the data and abstraction model every other PRD "
        "assumes, and every later negative test asserts a code rather than prose.",
        "- **M2 (P2-01 … P2-10).** Syntax ergonomics: paths, keyword arguments, "
        "f-strings, slicing, unpacking, destructuring, block expressions, `if let`, "
        "match guards, comprehensions. After M2 ordinary application code reads "
        "well.",
        "- **M3 (P3-01 … P3-11).** Type-system depth: where clauses, associated "
        "types, derive, capture modes, turbofish, const generics, literal forms, "
        "exception ergonomics, context managers, decorators, generators.",
        "- **M4 (P4-01 … P4-10).** Async, structured concurrency, failure/decides, "
        "effects, live variables, open-world functions, persistable types, "
        "compatibility, archetypes, persistent weak maps.",
        "",
        "## Reordering rules",
        "",
        "1. A PRD may move earlier only if all of its \"Must be implemented after\" "
        "entries have landed; it may always move later.",
        "2. Splitting a PRD across tiers is allowed, provided the split is recorded "
        "as two files so the numeric prefix stays a total order.",
        "3. A newly discovered PRD is inserted with a rank suffix at the correct "
        "dependency depth (for example `p2-09b-…`) rather than renumbering 41 files.",
        "",
    ]
    (PRD_DIR / "PRD-INDEX.md").write_text("\n".join(out), encoding="utf-8")


if __name__ == "__main__":
    raise SystemExit(main())
