#!/usr/bin/env bash
# spec/check.sh -- check the specification's examples and conformance suites.
#
# The specification marks a complete program with
#
#     <!-- kova:program -->
#
# immediately before a ```kova code fence.  An optional expected-output block
# may sit between the marker and the fence:
#
#     <!-- kova:program -->
#     <!-- kova:output
#     hello
#     -->
#     ```kova
#     fn main() { println("hello") }
#     ```
#
# Every marked program is written to its own temporary directory as main.kova
# and type-checked with the reference compiler.  A program that declares
# `fn main` and has an expected-output block is also executed, and its stdout
# must match the block byte for byte.
#
# Usage:
#     spec/check.sh [--spec] [--unit] [--integration] [--acceptance] [--all]
#
# With no flags, all four checks run.  Flags may be combined.  The compiler is
# taken from $KOVA when set, otherwise from ./kova; if neither exists it is
# built with `make build`.
#
# Exit status:
#     0  every selected check passed
#     1  at least one selected check failed
#     2  the script could not run a check (bad option, missing compiler,
#        missing python3, malformed specification marker)

set -u

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PROJECT_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
cd "$PROJECT_DIR" || exit 2

usage() {
    cat <<'EOF'
Usage: spec/check.sh [--spec] [--unit] [--integration] [--acceptance] [--all]

  --spec         check the specification's marked programs
  --unit         run `make test`
  --integration  run `make test-integration`
  --acceptance   run `make test-acceptance`
  --all          run every check (the default when no flag is given)

Environment:
  KOVA           path to the compiler binary (default: ./kova)
  KEEP_SPEC_TMP  set to 1 to keep the extracted examples
EOF
}

RUN_SPEC=0
RUN_UNIT=0
RUN_INTEGRATION=0
RUN_ACCEPTANCE=0

if [ "$#" -eq 0 ]; then
    RUN_SPEC=1
    RUN_UNIT=1
    RUN_INTEGRATION=1
    RUN_ACCEPTANCE=1
else
    for arg in "$@"; do
        case "$arg" in
            --spec)        RUN_SPEC=1 ;;
            --unit)        RUN_UNIT=1 ;;
            --integration) RUN_INTEGRATION=1 ;;
            --acceptance)  RUN_ACCEPTANCE=1 ;;
            --all)
                RUN_SPEC=1
                RUN_UNIT=1
                RUN_INTEGRATION=1
                RUN_ACCEPTANCE=1
                ;;
            -h|--help)
                usage
                exit 0
                ;;
            *)
                echo "spec/check.sh: unknown option: $arg" >&2
                usage >&2
                exit 2
                ;;
        esac
    done
fi

# ---------------------------------------------------------------------------
# Locate the compiler.
# ---------------------------------------------------------------------------

KOVA_BIN=""
if [ -n "${KOVA:-}" ]; then
    if [ -x "$KOVA" ]; then
        KOVA_BIN="$KOVA"
    elif command -v "$KOVA" >/dev/null 2>&1; then
        KOVA_BIN="$(command -v "$KOVA")"
    else
        echo "spec/check.sh: KOVA=$KOVA is not an executable or a command" >&2
        exit 2
    fi
elif [ -x "$PROJECT_DIR/kova" ]; then
    KOVA_BIN="$PROJECT_DIR/kova"
else
    echo "spec/check.sh: ./kova not found; building it with 'make build'" >&2
    if ! make build; then
        echo "spec/check.sh: compiler build failed" >&2
        exit 2
    fi
    if [ ! -x "$PROJECT_DIR/kova" ]; then
        echo "spec/check.sh: 'make build' did not produce ./kova" >&2
        exit 2
    fi
    KOVA_BIN="$PROJECT_DIR/kova"
fi

case "$KOVA_BIN" in
    /*) ;;
    *) KOVA_BIN="$PWD/$KOVA_BIN" ;;
esac

if ! command -v python3 >/dev/null 2>&1; then
    echo "spec/check.sh: python3 is required to extract marked examples" >&2
    exit 2
fi

SPEC_FAIL=0
SUITE_FAIL=0
SPEC_TMP=""

cleanup() {
    if [ -n "$SPEC_TMP" ] && [ "${KEEP_SPEC_TMP:-0}" != "1" ]; then
        rm -rf "$SPEC_TMP"
    elif [ -n "$SPEC_TMP" ]; then
        echo "spec/check.sh: kept extracted examples in $SPEC_TMP" >&2
    fi
}
trap cleanup EXIT

# ---------------------------------------------------------------------------
# Extract marked programs.
# ---------------------------------------------------------------------------

if [ "$RUN_SPEC" -eq 1 ]; then
    SPEC_TMP="$(mktemp -d "${TMPDIR:-/tmp}/kova-spec.XXXXXX")" || {
        echo "spec/check.sh: cannot create a temporary directory" >&2
        exit 2
    }
    MANIFEST="$SPEC_TMP/manifest.tsv"

    python3 - "$SCRIPT_DIR" "$SPEC_TMP" >"$MANIFEST" <<'PY'
import os
import sys

spec_dir, out_dir = sys.argv[1], sys.argv[2]
errors = []
count = 0

for name in sorted(os.listdir(spec_dir)):
    if not name.endswith(".md"):
        continue
    path = os.path.join(spec_dir, name)
    with open(path, "r", encoding="utf-8") as fh:
        lines = fh.read().splitlines()

    i = 0
    while i < len(lines):
        if lines[i].strip() != "<!-- kova:program -->":
            i += 1
            continue

        marker_line = i + 1
        where = "%s:%d" % (path, marker_line)
        i += 1

        while i < len(lines) and lines[i].strip() == "":
            i += 1

        output = None
        if i < len(lines) and lines[i].strip().startswith("<!-- kova:output"):
            header = lines[i].strip()
            if header != "<!-- kova:output":
                errors.append("%s: expected '<!-- kova:output' on its own line" % where)
                break
            i += 1
            out_lines = []
            while i < len(lines) and lines[i].strip() != "-->":
                out_lines.append(lines[i])
                i += 1
            if i >= len(lines):
                errors.append("%s: unterminated kova:output block" % where)
                break
            i += 1
            output = "\n".join(out_lines)
            if output:
                output += "\n"
            while i < len(lines) and lines[i].strip() == "":
                i += 1

        if i >= len(lines) or not lines[i].lstrip().startswith("```"):
            errors.append("%s: expected a fenced code block after the marker" % where)
            break

        info = lines[i].strip()[3:].strip()
        if info not in ("kova", ""):
            errors.append("%s: expected a ```kova fence, found ```%s" % (where, info))
            break
        i += 1

        code = []
        while i < len(lines) and not lines[i].lstrip().startswith("```"):
            code.append(lines[i])
            i += 1
        if i >= len(lines):
            errors.append("%s: unterminated kova code fence" % where)
            break
        i += 1

        count += 1
        case_dir = os.path.join(out_dir, "%03d-%s" % (count, name[:-3]))
        os.makedirs(case_dir, exist_ok=True)
        with open(os.path.join(case_dir, "main.kova"), "w", encoding="utf-8") as fh:
            fh.write("\n".join(code) + "\n")
        if output is not None:
            with open(os.path.join(case_dir, "expected.txt"), "w", encoding="utf-8") as fh:
                fh.write(output)
        print("%s\t%s\t%d" % (case_dir, where, 1 if output is not None else 0))

if errors:
    for e in errors:
        print("spec/check.sh: " + e, file=sys.stderr)
    sys.exit(1)

if count == 0:
    print("spec/check.sh: no <!-- kova:program --> examples found", file=sys.stderr)
    sys.exit(1)
PY

    if [ "$?" -ne 0 ]; then
        echo "spec/check.sh: example extraction failed" >&2
        exit 2
    fi

    echo "spec/check.sh: checking marked examples with $KOVA_BIN"
    SPEC_TOTAL=0
    SPEC_PASSED=0

    while IFS=$'\t' read -r CASE_DIR WHERE HAS_OUTPUT; do
        [ -n "$CASE_DIR" ] || continue
        SPEC_TOTAL=$((SPEC_TOTAL + 1))

        if ! "$KOVA_BIN" check "$CASE_DIR/main.kova" >"$CASE_DIR/check.out" 2>"$CASE_DIR/check.err"; then
            echo "FAIL $WHERE: check rejected the example"
            sed 's/^/    /' "$CASE_DIR/check.err"
            SPEC_FAIL=$((SPEC_FAIL + 1))
            continue
        fi

        if [ "$HAS_OUTPUT" -eq 1 ]; then
            if ! grep -qE 'fn[[:space:]]+main[[:space:]]*\(' "$CASE_DIR/main.kova"; then
                echo "FAIL $WHERE: expected output is given but the example has no fn main"
                SPEC_FAIL=$((SPEC_FAIL + 1))
                continue
            fi
            if ! "$KOVA_BIN" run "$CASE_DIR/main.kova" >"$CASE_DIR/run.out" 2>"$CASE_DIR/run.err"; then
                echo "FAIL $WHERE: kova run failed"
                sed 's/^/    /' "$CASE_DIR/run.err"
                SPEC_FAIL=$((SPEC_FAIL + 1))
                continue
            fi
            if ! diff -u "$CASE_DIR/expected.txt" "$CASE_DIR/run.out" >"$CASE_DIR/diff.txt"; then
                echo "FAIL $WHERE: output differs from kova:output"
                sed 's/^/    /' "$CASE_DIR/diff.txt"
                SPEC_FAIL=$((SPEC_FAIL + 1))
                continue
            fi
        fi

        SPEC_PASSED=$((SPEC_PASSED + 1))
    done <"$MANIFEST"

    echo "spec/check.sh: $SPEC_PASSED/$SPEC_TOTAL marked example(s) passed"
fi

# ---------------------------------------------------------------------------
# Run the selected suites.
# ---------------------------------------------------------------------------

run_suite() {
    local label="$1"
    shift
    echo "spec/check.sh: running $label"
    if "$@"; then
        echo "spec/check.sh: PASS $label"
    else
        echo "spec/check.sh: FAIL $label" >&2
        SUITE_FAIL=$((SUITE_FAIL + 1))
    fi
}

if [ "$RUN_UNIT" -eq 1 ]; then
    run_suite "unit tests (make test)" make test
fi
if [ "$RUN_INTEGRATION" -eq 1 ]; then
    run_suite "integration suite (make test-integration)" make test-integration
fi
if [ "$RUN_ACCEPTANCE" -eq 1 ]; then
    run_suite "acceptance suite (make test-acceptance)" make test-acceptance
fi

if [ "$SPEC_FAIL" -ne 0 ] || [ "$SUITE_FAIL" -ne 0 ]; then
    echo "spec/check.sh: FAILED (spec examples: $SPEC_FAIL failed, suites: $SUITE_FAIL failed)" >&2
    exit 1
fi

echo "spec/check.sh: OK"
exit 0
