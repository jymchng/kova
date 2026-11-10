#!/bin/bash
# Acceptance-test runner: the Section 8 acceptance programs.
#
# Unlike the integration suite (which probes one behaviour per file), every
# case under tests/acceptance/ is a complete program written the way a user
# would write it, and it is compiled and *executed* with the real compiler,
# LLVM backend, runtime (std/runtime/*.kova, emitted into the program) and
# standard library. The runner is the integration
# harness with TEST_DIR pointed at tests/acceptance, so all of its conventions
# apply unchanged:
#
#   <case>.kova  or  <case>/main.kova   the program under test
#   <case>.expected                     exact stdout of a successful run;
#                                       "error: ..."   -> the compiler must
#                                                        reject the program with
#                                                        this text and a
#                                                        non-zero exit status;
#                                       "warning: ..." -> the program must
#                                                        type-check (exit 0)
#                                                        while the compiler
#                                                        emits this warning
#   <case>.stdin                        piped into the program's stdin
#   <case>/main.stdin                   ... same, for directory cases (the
#                                       harness derives the fixture path from
#                                       the program path)
#   <case>.stdin_closed / main.stdin_closed
#                                       the program runs with stdin closed, so
#                                       the std::io error path is reachable
#
# Expected files for directory cases live next to the directory, matching the
# integration harness:
#   tests/acceptance/<case>/main.kova  +  tests/acceptance/<case>.expected
#
# Program 1  generic constructors        Program 5  import cycles (valid+invalid)
# Program 2  user-defined enums          Program 6  multi-line/blank-line stdin EOF
# Program 3  match exhaustiveness        Program 7  end-to-end combination
# Program 4  error conversion
#
# Usage: ./tests/run_acceptance.sh [case_name]

set -u
SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"

export KOVA_TEST_DIR="$SCRIPT_DIR/acceptance"
exec "$SCRIPT_DIR/run_integration.sh" "$@"
