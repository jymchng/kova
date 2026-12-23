#!/bin/bash
# Integration test harness for the Kova compiler.
#
# Each test is a .kova file with an expected output in a .expected file.
# The harness compiles each test end-to-end (lex -> parse -> sema -> LLVM IR
# -> llc -> link with runtime -> execute) and compares the actual output
# to the expected output.
#
# Tests whose .expected file starts with "error:" are NEGATIVE tests —
# they expect the compiler to reject the program with a specific error
# message. The test passes only if the compiler exits with a non-zero status
# *and* its output contains the expected error text.
#
# Tests whose .expected file does NOT start with "error:" are POSITIVE
# tests — they expect the program to compile and run, producing the
# expected output.
#
# Standard input for a positive test:
#   - <test>.stdin         : piped into the program's stdin
#   - <test>.link_no_runtime : historical marker. Every test now links the
#                              object alone (the runtime is Kova source emitted
#                              into the same object), so the marker no longer
#                              changes anything; it is kept so the fixtures that
#                              carry it - the libc-only programs - stay labelled.
#   - <test>.stderr        : a second expected file, for a program whose stdout
#                              and stderr must be judged separately. The
#                              .expected file is then the program's stdout only
#                              and this one is its stderr; a run passes only if
#                              each matches its own file. Without it the two
#                              streams are merged, which cannot tell a write to
#                              fd 1 from the same bytes on fd 2.
#   - <test>.stdin_closed  : the program runs with stdin closed (0<&-), which
#                            is how the std::io error path is exercised
#                            (read_line_result() must return Err, not EOF)
#
# Where a program may write:
#   Every case gets a private scratch directory, and the program the case
#   compiles runs with that directory as its *current* directory. A fixture that
#   needs to touch the filesystem therefore names its files relative to `.` -
#   "note.txt", "case_dir/note.txt" - and never an absolute path such as
#   /tmp/note.txt. The base the scratch directories are created under is
#   KOVA_TEST_TMPDIR, defaulting to $TMPDIR and then /tmp (the mktemp default),
#   and it is probed by creating a directory and writing a byte into it before
#   anything else runs: a base that cannot do that is reported as an environment
#   failure (exit 2, naming the directory and KOVA_TEST_TMPDIR) instead of
#   surfacing later as a pile of failing filesystem fixtures. Hardcoding /tmp is
#   what made nine fixtures report content diffs on a host whose /tmp happened to
#   be full, which reads exactly like a compiler regression and is not one.
#
# Usage: ./tests/run_integration.sh [test_name]
#
# Every compiler invocation -- and the compiled program itself -- runs under a
# wall-clock limit, so a hang fails its own case instead of stalling the whole
# run. The limit defaults to 30s and can be raised on a slow machine with
#   KOVA_TEST_TIMEOUT=120 ./tests/run_integration.sh
# A step that had to be killed is reported as
#   FAIL: <case> (<step> timed out after <N>s -- possible hang)
# and is *always* a failure: a killed compiler produced no verdict, so it can
# never satisfy a negative test's expected diagnostic, however much of that text
# it happened to print before it stopped answering. The import-cycle fixtures
# (test_import_cycle_*) are the reason this guard exists: on the pre-fix module
# loader `./kova check` on one of those directories never returned, so a
# reintroduced hang would have wedged CI instead of failing a test.
#
# The limit is enforced by bash itself rather than by one `timeout(1)` process
# per wrapped step: on this sandbox each `timeout` invocation costs ~110 ms, so
# the wrapper -- not the compiler -- dominated the run (see the
# "Per-invocation wall-clock limits" section below for the mechanism). The
# guard needs nothing but bash; a shell that cannot provide it aborts the run
# instead of quietly testing without one.
#
# Exit status:
#   0  every selected test passed
#   1  at least one test failed
#   2  the run could not be trusted and was aborted before/around testing:
#      the compiler build failed, ./kova was stale, the C runtime failed to
#      compile, the per-test timeout guard could not be set up, the case
#      directory is missing/empty, the named case does not exist, or no test
#      was actually executed

# Note: Do NOT use `set -e` here — we need to handle compiler failures
# gracefully (negative tests expect them).

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
PROJECT_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
# The stale-binary decision (see "Build the compiler" below) lives in its own
# file so it can be exercised without running the suite: a wall-clock comparison
# cannot tell a freshly built binary from a stale one on a host whose clock
# steps backwards.
source "$SCRIPT_DIR/stamp_check.sh"
# The directory holding the cases to run. Defaults to tests/integration; the
# acceptance suite (tests/run_acceptance.sh) points it at tests/acceptance and
# reuses every convention documented above.
TEST_DIR="${KOVA_TEST_DIR:-$SCRIPT_DIR/integration}"

source /tmp/env.sh 2>/dev/null || true

cd "$PROJECT_DIR"

# ---------------------------------------------------------------------------
# Where the suite is allowed to write.
#
# Resolved once, here, before anything else creates a directory: the timeout
# guard below needs a FIFO, every case needs a scratch directory, the compiler
# writes its temporary IR through os.TempDir(), llc and gcc write objects, and a
# fixture's program writes the files it is testing. All of it lands under one
# base, and TMPDIR is exported as that base so the child tools inherit it.
#
# The probe is a real write, not an access(2) check: a full tmpfs is writable by
# mode and still fails to hold a byte, which is precisely the case that made
# nine filesystem fixtures fail as content diffs on a machine whose /tmp was at
# 100% while the compiler under test was perfectly healthy.
# ---------------------------------------------------------------------------
SCRATCH_BASE="${KOVA_TEST_TMPDIR:-${TMPDIR:-/tmp}}"
case "$SCRATCH_BASE" in
    /*) ;;
    *) SCRATCH_BASE="$PROJECT_DIR/$SCRATCH_BASE" ;;
esac

# scratch_base_failure reports an unusable scratch base as the environment
# failure it is and stops the run, rather than letting the fixtures discover it
# one content diff at a time.
scratch_base_failure() {
    echo "ERROR: the integration suite's scratch directory is unusable: $SCRATCH_BASE" >&2
    echo "       $1" >&2
    echo "       Every case writes its files there, and so do the compiler, llc and gcc," >&2
    echo "       so this is an environment failure, not a test failure - no case has run." >&2
    echo "       Point the suite at a writable directory:" >&2
    echo "           KOVA_TEST_TMPDIR=/path/with/space $0 ${1:+[test_name]}" >&2
    exit 2
}

[ -d "$SCRATCH_BASE" ] || scratch_base_failure "it is not a directory."

SCRATCH_PROBE=""
SCRATCH_PROBE=$(mktemp -d "$SCRATCH_BASE/kova-scratch-probe.XXXXXX" 2>/dev/null) \
    || scratch_base_failure "a directory cannot be created in it (mktemp -d failed)."
printf 'probe\n' > "$SCRATCH_PROBE/probe" 2>/dev/null \
    || { rm -rf "$SCRATCH_PROBE" 2>/dev/null; scratch_base_failure "a file cannot be written in it (it may be read-only or full)."; }
rm -rf "$SCRATCH_PROBE"

export TMPDIR="$SCRATCH_BASE"

# ---------------------------------------------------------------------------
# Per-invocation wall-clock limits.
#
# A step that overruns the limit is reported as
#   FAIL: <case> (<step> timed out after <N>s -- possible hang)
# and is always a failure; see the header for why a killed compiler can never
# satisfy a negative test.
#
# The limit used to be enforced with `timeout(1)`. That is the obvious tool, but
# it costs one process spawn per wrapped step, and on this sandbox's PATH
# `timeout` is the Rust coreutils build, which takes ~110 ms even for
# `timeout 30 true` (about 3 ms of which is the work `true` itself). With up to
# five wrapped steps per case the wrapper -- not the compiler -- dominated the
# run: the suite took roughly 2.5x as long as the same suite with the wrapper
# disabled. The limit is therefore enforced by the shell itself:
#
#   * a step runs in the background inside a one-line wrapper whose only other
#     job is to report the *step's* exit status on a FIFO that is opened
#     read/write once for the whole run, so opening it never blocks and reading
#     it never sees EOF;
#   * `read -t` on that fd is a shell builtin: it returns the instant the step
#     finishes, or once the limit has elapsed, without spawning a process, so a
#     wrapped step costs one extra fork (~4 ms) instead of ~110 ms;
#   * the wrapper records the step's own pid, so a step that overran the limit is
#     terminated as a *tree*: the step, the helpers a compiler spawned (gcc's
#     cc1/as/ld, for example) and anything a hung program forked are all
#     signalled. Killing the wrapper alone is not enough -- a step reached
#     through a command substitution is in no process group of its own, and a
#     program left spinning behind a dead wrapper is exactly what the previous
#     `timeout(1)` prevented. The tree is TERMed first and KILLed if it is still
#     there after a short grace period, because a compiler that ignores TERM must
#     not stall the run either;
#   * a killed step is reported with status 124, the status `timeout(1)` uses,
#     so `is_timeout_status` and every caller's message stay as they were.
#
# The start-up self-check below proves the mechanism works (a broken `read -t
# -u` would otherwise disable the whole guard silently) and the run aborts with
# exit status 2 if it does not.
# ---------------------------------------------------------------------------
TEST_TIMEOUT="${KOVA_TEST_TIMEOUT:-30}"
case "$TEST_TIMEOUT" in
    ''|0|*[!0-9]*)
        echo "ERROR: KOVA_TEST_TIMEOUT must be a positive number of seconds (got '${KOVA_TEST_TIMEOUT:-}')." >&2
        exit 2
        ;;
esac

# is_timeout_status reports whether a status came from the guard killing the
# step rather than from the step deciding to exit non-zero. 124 is what the
# guard returns for a step it had to terminate; 137 is kept because a step that
# died from SIGKILL is just as killed.
is_timeout_status() {
    [ "$1" -eq 124 ] || [ "$1" -eq 137 ]
}

# Job control is a bonus, never the mechanism: with `set -m` every background
# step is additionally the leader of its own process group, which lets the guard
# stop a step and its children with one kill(). It cannot be relied on -- bash
# does not put a step started inside a command substitution into a group of its
# own, and `run_program` reaches this guard that way -- so the group kill is only
# tried first; the /proc sweep below is what always reaches the step.
JOB_CONTROL_AVAILABLE=0
if set -m 2>/dev/null; then
    case "$-" in *m*) JOB_CONTROL_AVAILABLE=1 ;; esac
fi

# TIMEOUT_FD carries each step's completion report. It is a FIFO opened
# read/write by this shell, which is therefore both its reader and its writer:
# the open cannot block and the read can never see EOF, so `read -t` on it is
# exactly "wait for the step to report, or for the limit to elapse".
TIMEOUT_FD=7
TIMEOUT_FIFO_DIR=""
TIMED_OUTPUT_FILE=""
TIMED_PID_FILE=""

guard_cleanup() {
    [ -n "$TIMEOUT_FIFO_DIR" ] && rm -rf "$TIMEOUT_FIFO_DIR"
    return 0
}
trap guard_cleanup EXIT

TIMEOUT_FIFO_DIR=$(mktemp -d) \
    || { echo "ERROR: mktemp -d failed -- cannot set up the per-test timeout." >&2; exit 2; }
TIMED_OUTPUT_FILE="$TIMEOUT_FIFO_DIR/step.out"
# TIMED_PID_FILE holds the pid of the step the current wrapper is running; the
# wrapper writes it as soon as it has forked the step.
TIMED_PID_FILE="$TIMEOUT_FIFO_DIR/step.pid"
if ! mkfifo "$TIMEOUT_FIFO_DIR/step.fifo" 2>/dev/null; then
    echo "ERROR: mkfifo failed -- cannot set up the per-test timeout." >&2
    exit 2
fi
# Probe the open in a subshell first, because a failed `exec` redirection ends a
# non-interactive shell outright instead of letting this branch report it.
if ! ( exec 7<>"$TIMEOUT_FIFO_DIR/step.fifo" ) 2>/dev/null; then
    echo "ERROR: cannot open the FIFO the per-test timeout needs." >&2
    exit 2
fi
exec 7<>"$TIMEOUT_FIFO_DIR/step.fifo"

# Self-check: this guard is the only thing between a hang and an indefinitely
# stalled run, so prove it reports before a single case is executed.
if ! printf 'KOVA-GUARD 0\n' >&"$TIMEOUT_FD" \
   || ! IFS= read -r -t "$TEST_TIMEOUT" -u "$TIMEOUT_FD" _guard_probe \
   || [ "$_guard_probe" != "KOVA-GUARD 0" ]; then
    echo "ERROR: the shell-native per-test timeout does not work on fd $TIMEOUT_FD (bash $BASH_VERSION)." >&2
    echo "       'read -t -u' must be usable -- refusing to run tests without a guard." >&2
    exit 2
fi

# guard_step_pid prints the pid of the step the current wrapper is running. It
# is empty for the first milliseconds of a step, and for a wrapper that died
# before it could fork the step.
guard_step_pid() {
    [ -s "$TIMED_PID_FILE" ] && cat "$TIMED_PID_FILE"
    return 0
}

# guard_child_pids prints the pids whose parent is $1. /proc is the one source of
# that information that needs no external tool; where it is not there, nothing is
# printed and the sweep below degrades to the group kill.
guard_child_pids() {
    local want="$1" stat line fields pid ppid
    for stat in /proc/[0-9]*/stat; do
        # stderr is redirected *first*: a /proc entry can vanish between the glob
        # and this read (processes are exiting all the time), and bash reports a
        # failed input redirection on its own stderr, which -- inside the command
        # substitution run_program is called from -- would land in the captured
        # output of the test that is being timed out.
        read -r line 2>/dev/null < "$stat" || continue
        fields=${line##*') '}               # drop "pid (comm) ", comm may hold ')'
        fields=${fields#* }                 # drop the single-letter state
        ppid=${fields%% *}                  # what is left starts with the parent
        [ "$ppid" = "$want" ] || continue
        pid=${stat#/proc/}
        printf '%s\n' "${pid%/stat}"
    done
}

# guard_tree_pids prints $1 and every process below it, children before parents,
# so a caller can signal a whole tree leaves-first.
guard_tree_pids() {
    local pid="$1" child
    for child in $(guard_child_pids "$pid"); do
        guard_tree_pids "$child"
    done
    printf '%s\n' "$pid"
}

# guard_snapshot_tree prints the frozen signal list for a step: the tree below
# $1, then the tree below $2, children before parents and every pid once.
#
# A step has to be signalled as a *tree*, not as a single process. The compiler
# steps spawn gcc/cc1/as/ld, and the program step is started from inside a
# command substitution, where bash makes neither it nor its wrapper a
# process-group leader: `kill -- -$pid` fails there, and signalling only the
# wrapper left a timed-out program spinning forever (measured: the orphan kept
# running after the run had already reported `program timed out`), which is the
# leak the previous `timeout(1)` did not have.
#
# The list is taken *once*, before the first signal, and the caller signals that
# same list for the TERM and the KILL. Re-walking /proc between the two is not
# equivalent: bash runs a step's `case` compound through an intermediate
# subshell, that subshell has no `trap '' TERM`, so the TERM phase kills it and
# reparents the real step to init -- where a fresh sweep rooted at the (now
# dead) wrapper can no longer find it, and a step that ignores TERM outlives the
# guard. Only the snapshot still names it.
guard_snapshot_tree() {
    local step_pid="$1" pid="$2" p seen=" "
    for p in $(guard_tree_pids "$step_pid") $(guard_tree_pids "$pid"); do
        [ -n "$p" ] || continue
        case "$seen" in *" $p "*) continue ;; esac
        seen="$seen$p "
        printf '%s\n' "$p"
    done
}

# guard_signal_pids signals every pid in "$@" with $1. The list comes from
# guard_snapshot_tree, so this never consults /proc again: a pid that has since
# died or been reparented is still signalled, which is the point.
guard_signal_pids() {
    local sig="$1" p
    shift
    for p in "$@"; do
        [ -n "$p" ] || continue
        kill "-$sig" "$p" 2>/dev/null || true
    done
}

# guard_terminate stops a step that overran the limit: TERM, a short grace period
# (paced by the completion fd, which also swallows a report a dying step may
# still manage to write), then KILL. The step is stopped before its wrapper, so a
# wrapper that dies first cannot hide it.
guard_terminate() {
    local pid="$1" step_pid i=0 alive=1
    local -a targets=()
    step_pid=$(guard_step_pid)

    # Freeze the descendant set before anything is signalled, then signal that
    # one list in both phases (see guard_snapshot_tree): a step that ignores TERM
    # must still be KILLed even when the intermediate subshell died first and
    # reparented it to init.
    targets=($(guard_snapshot_tree "$step_pid" "$pid"))

    if [ "$JOB_CONTROL_AVAILABLE" -eq 1 ]; then
        kill -TERM -- "-$pid" 2>/dev/null || true       # one syscall when the
    fi                                                  # shell did group it
    guard_signal_pids TERM "${targets[@]}"

    while [ "$i" -lt 25 ] && [ "$alive" -eq 1 ]; do
        alive=0
        if [ -n "$step_pid" ] && kill -0 "$step_pid" 2>/dev/null; then alive=1; fi
        if kill -0 "$pid" 2>/dev/null; then alive=1; fi
        if [ "$alive" -eq 1 ]; then
            read -r -t 0.02 -u "$TIMEOUT_FD" _ 2>/dev/null
        fi
        i=$((i + 1))
    done

    if [ "$JOB_CONTROL_AVAILABLE" -eq 1 ]; then
        kill -KILL -- "-$pid" 2>/dev/null || true
    fi
    guard_signal_pids KILL "${targets[@]}"
}

# guard_run runs its arguments under the per-invocation limit, leaves their
# combined output in $TIMED_OUTPUT_FILE, and returns the step's own exit status
# (124 when the guard had to kill it). $1 is the step's stdin convention --
# none, pipe or closed -- which is applied to the *step* rather than to the
# guard_run call: run_program's callers capture its output with a command
# substitution, and bash points an asynchronous command's stdin at /dev/null
# inside one, so a redirection made outside the background command never reaches
# the program (a test's .stdin fixture would be thrown away and a .stdin_closed
# case would quietly see an empty stdin instead of a closed one).
guard_run() {
    local stdin_mode="$1" status line pid start tries
    shift
    start=$SECONDS
    tries=0
    : > "$TIMED_PID_FILE"
    {
        # The step is a background child *of the wrapper* so that the wrapper can
        # record its pid -- the guard needs it to stop a step that outlives its
        # wrapper (see guard_snapshot_tree). Job control is switched off here so
        # the step stays in this group (the /proc sweep reaches it either way,
        # and a shell that owns a job prints a job notice into the test output
        # when it reaps one).
        set +m 2>/dev/null
        if [ -n "${GUARD_STDERR_FILE:-}" ]; then
            # The caller wants the two streams judged separately, so stderr goes
            # to its own file instead of into the combined one (see the
            # ".stderr fixtures" section below).
            case "$stdin_mode" in
                closed) "$@" 0<&- ;;
                pipe)   "$@" < "$STDIN_FILE" ;;
                *)      "$@" ;;
            esac > "$TIMED_OUTPUT_FILE" 2> "$GUARD_STDERR_FILE" &
        else
            # The default: both streams into one file, so a fixture that writes
            # to each sees the bytes in call order, which is what every other
            # case in the suite compares.
            case "$stdin_mode" in
                closed) "$@" 0<&- ;;
                pipe)   "$@" < "$STDIN_FILE" ;;
                *)      "$@" ;;
            esac > "$TIMED_OUTPUT_FILE" 2>&1 &
        fi
        guard_step=$!
        printf '%s\n' "$guard_step" > "$TIMED_PID_FILE"
        wait "$guard_step"
        printf 'KOVA-STEP %s\n' "$?" >&"$TIMEOUT_FD"
    } &
    pid=$!

    while :; do
        if IFS= read -r -t "$TEST_TIMEOUT" -u "$TIMEOUT_FD" line; then
            break
        fi
        # `read` also returns non-zero when it is interrupted -- a SIGCHLD as
        # the step exits is the usual case, and it arrives with the report
        # already queued -- so the elapsed deadline (not the status) decides
        # that the step really overran the limit. The retry count bounds a read
        # that keeps failing without the clock advancing.
        if [ $((SECONDS - start)) -ge "$TEST_TIMEOUT" ] || [ "$tries" -ge 5000 ]; then
            guard_terminate "$pid"
            wait "$pid" 2>/dev/null
            # A report written as the step was being killed must not be read as
            # the *next* step finishing.
            read -r -t 0.05 -u "$TIMEOUT_FD" _ 2>/dev/null
            return 124
        fi
        tries=$((tries + 1))
    done

    case "$line" in
        'KOVA-STEP '*) status="${line#KOVA-STEP }" ;;
        *)             status="" ;;
    esac
    case "$status" in
        ''|*[!0-9]*) status=125 ;;      # not a status report: guard failure
    esac
    wait "$pid" 2>/dev/null
    return "$status"
}

# timed runs its arguments under the per-invocation limit and captures their
# combined output. It must never be called inside a command substitution: the
# results are returned in the globals TIMED_OUTPUT and TIMED_STATUS, which a
# subshell would discard.
timed() {
    guard_run none "$@"
    TIMED_STATUS=$?
    TIMED_OUTPUT=$(<"$TIMED_OUTPUT_FILE")
}

# run_program_in_scratch runs the compiled program with the case's scratch
# directory as its working directory, which is the contract the fixtures rely on
# when they name a file "note.txt" instead of "/tmp/note.txt". It is a shell
# function rather than a `cd` around the call because guard_run backgrounds the
# command it is given; the `cd` then applies to that one subshell and cannot
# change the directory the rest of the run compiles from.
run_program_in_scratch() {
    cd "${PROGRAM_CWD:-.}" 2>/dev/null || return 126
    exec "$1"
}

# run_program executes the compiled program with the stdin convention chosen by
# the caller (STDIN_MODE: none, pipe or closed), under the per-invocation limit
# so a program that never exits fails its own case instead of stalling the run.
# Its output is echoed and its exit status returned (124 when it had to be
# killed), which is what the callers' `actual=$(run_program 2>&1)` captures.
#
# STDERR_SPLIT_FILE, when the caller sets it, is where the program's stderr goes
# instead of into the combined output (see the ".stderr fixtures" section
# below). guard_run honours it for whichever step is running, and the only step
# a caller splits is the program's own, so the assignment cannot leak into the
# compiler steps: run_program is always reached through `$(...)`, which is a
# subshell.
run_program() {
    local status out
    if [ -n "${STDERR_SPLIT_FILE:-}" ]; then
        GUARD_STDERR_FILE="$STDERR_SPLIT_FILE"
    fi
    guard_run "$STDIN_MODE" run_program_in_scratch "$PROGRAM_EXE"
    status=$?
    out=$(<"$TIMED_OUTPUT_FILE")
    [ -n "$out" ] && printf '%s\n' "$out"
    return "$status"
}

# fail_step records a failed step of the current case. A step killed by the
# limit is named as a possible hang, which is the actionable message: the
# compiler never produced a verdict.
fail_step() {
    local test_name="$1" label="$2" status="$3"
    if is_timeout_status "$status"; then
        echo "FAIL: $test_name ($label timed out after ${TEST_TIMEOUT}s -- possible hang)"
    else
        echo "FAIL: $test_name ($label error)"
    fi
    FAIL=$((FAIL + 1))
    FAILED_TESTS+=("$test_name")
}

# ---------------------------------------------------------------------------
# Build the compiler.
#
# The suite must never run against a binary that was not produced from the
# source under test. Swallowing the build failure (`make build > /dev/null
# 2>&1`) meant the harness happily exercised whatever stale ./kova was left in
# the project root and reported "All tests passed!" for a tree that does not
# even compile. Two things prevent that now:
#
#   1. the build's exit status is checked and its output is shown; a failure
#      aborts the run before a single test is executed;
#   2. after a successful build, ./kova must be newer than a stamp taken
#      immediately before the build, so a build that silently did nothing
#      (leaving a stale binary in place) is caught as well.
#
# (2) used to be the bare wall-clock test `[ ./kova -ot "$BUILD_STAMP" ]`, and
# that test is wrong on this host: its clock steps backwards (measured: 12
# backward steps in 300 x 3 ms samples, up to ~15 ms), so a binary written a
# moment after the stamp can still carry an older mtime and the suite aborted
# with "ERROR: ./kova is a stale binary" for a binary it had just built
# (reproduced 3/6 isolated runs, 33/300 in a loop). tests/stamp_check.sh keeps
# the stamp as a fast path - a binary newer than it is fresh, and a clock step
# can only make that test fail, never wrongly pass - and decides the doubtful
# case on the sources the binary is built from: a Go source, go.mod or go.sum
# newer than ./kova is real staleness, a stamp that merely looks newer is not.
# The self-check below proves both directions on a scratch tree.
#
# `-buildvcs=false` is forced because VCS stamping makes `go build` abort with
# "error obtaining VCS status ... Use -buildvcs=false to disable VCS stamping"
# when the compiler sources live in a directory tree that contains a *broken*
# .git -- for example a release copy unpacked under /tmp, where /tmp/.git
# exists. An extracted copy must build without a usable git repository; the
# compiler does not embed VCS metadata anyway.
# ---------------------------------------------------------------------------
if ! stamp_check_selftest; then
    echo "ERROR: the stale-binary check does not work on this host -- refusing to run tests." >&2
    exit 2
fi
case "${GOFLAGS:-}" in
    *buildvcs*) ;;                                     # caller already decided
    "")         export GOFLAGS="-buildvcs=false" ;;
    *)          export GOFLAGS="$GOFLAGS -buildvcs=false" ;;
esac

echo "Building kova compiler..."
BUILD_LOG=$(mktemp)
BUILD_STAMP=$(mktemp)
if ! make build > "$BUILD_LOG" 2>&1; then
    echo "ERROR: 'make build' failed -- refusing to run tests against a stale binary." >&2
    echo "---------------------------- make build ----------------------------" >&2
    cat "$BUILD_LOG" >&2
    echo "--------------------------------------------------------------------" >&2
    rm -f "$BUILD_LOG" "$BUILD_STAMP"
    exit 2
fi
rm -f "$BUILD_LOG"

if [ ! -x ./kova ]; then
    echo "ERROR: 'make build' succeeded but ./kova is missing or not executable -- cannot run tests." >&2
    rm -f "$BUILD_STAMP"
    exit 2
fi
if is_stale_binary ./kova "$BUILD_STAMP" "$PROJECT_DIR"; then
    echo "ERROR: ./kova is a stale binary ('make build' did not rebuild it) -- refusing to run tests." >&2
    rm -f "$BUILD_STAMP"
    exit 2
fi
rm -f "$BUILD_STAMP"

PASS=0
FAIL=0
SKIP=0
FAILED_TESTS=()

run_test() {
    local test_file="$1"
    local test_dir=$(dirname "$test_file")
    local test_name
    if [ -d "$test_file" ]; then
        # Walk-mode directory case: the directory has no main.kova, so it is
        # handed to the compiler as-is and loaded by the flat directory walk
        # (`./kova check <dir>`), the entry mode a user gets by pointing the
        # compiler at a directory that has no entry file. The case is named
        # after the directory and its .expected file sits next to the others.
        test_name=$(basename "$test_file")
        local expected_file="$TEST_DIR/${test_name}.expected"
    else
        test_name=$(basename "$test_file" .kova)
        # For directory tests (main.kova in a subdirectory), use the directory
        # name as the test name and look for the .expected file in the parent.
        if [ "$test_name" == "main" ]; then
            test_name=$(basename "$test_dir")
            expected_file="$TEST_DIR/${test_name}.expected"
        else
            local expected_file="${test_file%.kova}.expected"
        fi
    fi
    local tmpdir
    if ! tmpdir=$(mktemp -d "$SCRATCH_BASE/kova-case.XXXXXX" 2>/dev/null); then
        echo "ERROR: cannot create a scratch directory for case '$test_name' in $SCRATCH_BASE" >&2
        echo "       That is an environment failure, not a test failure (see 'Where a program" >&2
        echo "       may write' in this script's header)." >&2
        guard_cleanup
        exit 2
    fi

    if [ ! -f "$expected_file" ]; then
        echo "SKIP: $test_name (no .expected file)"
        SKIP=$((SKIP + 1))
        rm -rf "$tmpdir"
        return
    fi

    expected=$(cat "$expected_file")

    # A fixture's first line selects its mode. Since P1-00 the two diagnostic
    # modes carry the diagnostic's registry code:
    #
    #   error[E-TYPE-014]: msg     the compiler must reject the program with that
    #                              code *and* a message containing `msg`
    #   warning[W-MATCH-001]: msg  the program must type-check while emitting it
    #   error: msg / warning: msg  the pre-P1-00 form. A fixture in this form no
    #                              longer passes: the code is the part promised
    #                              to be stable, so a test asserting only prose
    #                              pins the wording instead, and is reported as
    #                              CODE-MISSING below rather than silently
    #                              passing on the message alone.
    #
    # The code is matched as a fixed string (grep -F) because `[` and `]` are
    # regex metacharacters, while the message is still matched as a regex,
    # which is what fixtures relying on `.*` expect.
    local mode=output expected_code="" expected_text=""
    local expected_first="${expected%%$'\n'*}"
    case "$expected_first" in
        error\[*\]:*|warning\[*\]:*)
            mode="${expected_first%%\[*}"
            expected_code="${expected_first#*[}"
            expected_code="${expected_code%%]*}"
            expected_text="${expected#*]: }"
            ;;
        error:*)   mode=error;   expected_text="${expected#error: }" ;;
        warning:*) mode=warning; expected_text="${expected#warning: }" ;;
    esac

    if [ "$mode" = error ]; then
        # NEGATIVE TEST: expect compiler to produce an error
        local expected_error="$expected_text"

        # Run type-check — it must fail, i.e. report the expected diagnostic
        # *and* exit with a non-zero status. Checking the status as well as the
        # text catches a diagnostic that is printed but does not actually
        # reject the program.
        timed ./kova check "$test_file"
        check_output="$TIMED_OUTPUT"
        check_status=$TIMED_STATUS

        if is_timeout_status "$check_status"; then
            # A compiler that had to be killed produced no verdict, so it cannot
            # satisfy a negative test -- not even when its partial output already
            # contains the expected text.
            echo "FAIL: $test_name (negative: compiler timed out after ${TEST_TIMEOUT}s -- possible hang)"
            echo "  Expected error: $expected_error"
            echo "  Got: $check_output" | head -5
            FAIL=$((FAIL + 1))
            FAILED_TESTS+=("$test_name")
        elif [ -z "$expected_code" ]; then
            # Ordering matters: a killed compiler is reported as a hang even
            # when the fixture is also uncoded, because a hang is a compiler
            # defect and must never be masked by a fixture defect.
            echo "FAIL: $test_name (negative: CODE-MISSING -- fixture asserts no diagnostic code)"
            echo "  Expected error: $expected_error"
            echo "  Fix: rewrite the .expected prefix as 'error[<CODE>]: <msg>'."
            FAIL=$((FAIL + 1))
            FAILED_TESTS+=("$test_name")
        elif [ $check_status -eq 0 ]; then
            echo "FAIL: $test_name (negative: expected non-zero exit status)"
            echo "  Expected error: $expected_error"
            echo "  Got: $check_output" | head -5
            FAIL=$((FAIL + 1))
            FAILED_TESTS+=("$test_name")
        elif ! echo "$check_output" | grep -qF "error[$expected_code]"; then
            # The code is the assertion's identity: right prose under the wrong
            # code is a different condition, so it fails.
            echo "FAIL: $test_name (negative: expected code $expected_code)"
            echo "  Expected error: $expected_code: $expected_error"
            echo "  Got: $check_output" | head -5
            FAIL=$((FAIL + 1))
            FAILED_TESTS+=("$test_name")
        elif echo "$check_output" | grep -q "$expected_error"; then
            echo "PASS: $test_name (negative)"
            PASS=$((PASS + 1))
        else
            echo "FAIL: $test_name (negative)"
            echo "  Expected error: $expected_error"
            echo "  Got: $check_output" | head -5
            FAIL=$((FAIL + 1))
            FAILED_TESTS+=("$test_name")
        fi

        rm -rf "$tmpdir"
        return
    fi

    # Check if this is a runtime-panic test (expected output starts with "runtime_panic:").
    # These tests expect the program to compile cleanly but panic at runtime,
    # producing a specific panic message on stderr and a non-zero exit code.
    if [[ "$expected" == runtime_panic:* ]]; then
        local expected_panic="${expected#runtime_panic: }"

        # Type-check must pass.
        timed ./kova check "$test_file"
        if [ "$TIMED_STATUS" -ne 0 ]; then
            fail_step "$test_name" "type-check" "$TIMED_STATUS"
            [ -n "$TIMED_OUTPUT" ] && printf '%s\n' "$TIMED_OUTPUT" | head -5
            rm -rf "$tmpdir"
            return
        fi

        # Generate IR + compile + link.
        timed ./kova ir "$test_file" -o "$tmpdir/out.ll"
        if [ "$TIMED_STATUS" -ne 0 ]; then
            fail_step "$test_name" "IR generation" "$TIMED_STATUS"
            [ -n "$TIMED_OUTPUT" ] && printf '%s\n' "$TIMED_OUTPUT" | head -5
            rm -rf "$tmpdir"
            return
        fi
        timed llc-19 -O0 -relocation-model=pic -filetype=obj -o "$tmpdir/out.o" "$tmpdir/out.ll"
        if [ "$TIMED_STATUS" -ne 0 ]; then
            fail_step "$test_name" "LLC" "$TIMED_STATUS"
            [ -n "$TIMED_OUTPUT" ] && printf '%s\n' "$TIMED_OUTPUT" | head -5
            rm -rf "$tmpdir"
            return
        fi
        timed gcc -o "$tmpdir/exe" "$tmpdir/out.o"
        if [ "$TIMED_STATUS" -ne 0 ]; then
            fail_step "$test_name" "link" "$TIMED_STATUS"
            [ -n "$TIMED_OUTPUT" ] && printf '%s\n' "$TIMED_OUTPUT" | head -5
            rm -rf "$tmpdir"
            return
        fi

        # Execute and capture stderr.
        local PROGRAM_EXE="$tmpdir/exe"
        local PROGRAM_CWD="$tmpdir"
        local STDIN_MODE=none
        actual=$(run_program 2>&1)
        exit_code=$?

        if is_timeout_status "$exit_code"; then
            echo "FAIL: $test_name (runtime panic: program timed out after ${TEST_TIMEOUT}s -- possible infinite loop)"
            echo "  Expected panic: $expected_panic"
            echo "  Got: $actual"
            FAIL=$((FAIL + 1))
            FAILED_TESTS+=("$test_name")
        elif echo "$actual" | grep -q "$expected_panic"; then
            echo "PASS: $test_name (runtime panic)"
            PASS=$((PASS + 1))
        else
            echo "FAIL: $test_name (runtime panic)"
            echo "  Expected panic: $expected_panic"
            echo "  Got: $actual"
            echo "  Exit: $exit_code"
            FAIL=$((FAIL + 1))
            FAILED_TESTS+=("$test_name")
        fi

        rm -rf "$tmpdir"
        return
    fi

    # Check if this is a warning test (expected output starts with "warning:").
    # These tests expect the program to type-check successfully (exit status 0)
    # while the compiler still reports a specific warning diagnostic, for
    # example an unreachable match arm (dead code after a catch-all) or an arm
    # that repeats a variant already matched.
    if [ "$mode" = warning ]; then
        local expected_warning="$expected_text"

        timed ./kova check "$test_file"
        check_output="$TIMED_OUTPUT"
        check_status=$TIMED_STATUS

        if is_timeout_status "$check_status"; then
            echo "FAIL: $test_name (warning: compiler timed out after ${TEST_TIMEOUT}s -- possible hang)"
            echo "$check_output" | head -5
            FAIL=$((FAIL + 1))
            FAILED_TESTS+=("$test_name")
            rm -rf "$tmpdir"
            return
        fi

        if [ $check_status -ne 0 ]; then
            echo "FAIL: $test_name (warning: unexpected compile failure)"
            echo "$check_output" | head -5
            FAIL=$((FAIL + 1))
            FAILED_TESTS+=("$test_name")
            rm -rf "$tmpdir"
            return
        fi

        if [ -z "$expected_code" ]; then
            echo "FAIL: $test_name (warning: CODE-MISSING -- fixture asserts no diagnostic code)"
            echo "  Expected warning: $expected_warning"
            echo "  Fix: rewrite the .expected prefix as 'warning[<CODE>]: <msg>'."
            FAIL=$((FAIL + 1))
            FAILED_TESTS+=("$test_name")
        elif ! echo "$check_output" | grep -qF "warning[$expected_code]"; then
            echo "FAIL: $test_name (warning: expected code $expected_code)"
            echo "  Expected warning: $expected_code: $expected_warning"
            echo "  Got: $check_output" | head -5
            FAIL=$((FAIL + 1))
            FAILED_TESTS+=("$test_name")
        elif echo "$check_output" | grep -q "$expected_warning"; then
            echo "PASS: $test_name (warning)"
            PASS=$((PASS + 1))
        else
            echo "FAIL: $test_name (warning)"
            echo "  Expected warning: $expected_warning"
            echo "$check_output" | head -5
            FAIL=$((FAIL + 1))
            FAILED_TESTS+=("$test_name")
        fi

        rm -rf "$tmpdir"
        return
    fi

    # POSITIVE TEST: expect program to compile and run

    # Type-check
    timed ./kova check "$test_file"
    if [ "$TIMED_STATUS" -ne 0 ]; then
        fail_step "$test_name" "type-check" "$TIMED_STATUS"
        [ -n "$TIMED_OUTPUT" ] && printf '%s\n' "$TIMED_OUTPUT" | head -5
        rm -rf "$tmpdir"
        return
    fi

    # Generate LLVM IR
    timed ./kova ir "$test_file" -o "$tmpdir/out.ll"
    if [ "$TIMED_STATUS" -ne 0 ]; then
        fail_step "$test_name" "IR generation" "$TIMED_STATUS"
        [ -n "$TIMED_OUTPUT" ] && printf '%s\n' "$TIMED_OUTPUT" | head -5
        rm -rf "$tmpdir"
        return
    fi

    # Compile IR to object
    timed llc-19 -O0 -relocation-model=pic -filetype=obj -o "$tmpdir/out.o" "$tmpdir/out.ll"
    if [ "$TIMED_STATUS" -ne 0 ]; then
        fail_step "$test_name" "LLC" "$TIMED_STATUS"
        [ -n "$TIMED_OUTPUT" ] && printf '%s\n' "$TIMED_OUTPUT" | head -5
        rm -rf "$tmpdir"
        return
    fi

    # Link. The link line is the object alone: the runtime is Kova source
    # emitted into that object (std/runtime/*.kova), so nothing else is needed
    # but libc. There is no runtime archive and no C runtime object to add, and
    # a program that still referenced a symbol only a C runtime could define
    # would fail here with an undefined reference -- a successful link is
    # therefore the assertion that the C runtime is gone.
    timed gcc -o "$tmpdir/exe" "$tmpdir/out.o"
    if [ "$TIMED_STATUS" -ne 0 ]; then
        fail_step "$test_name" "link" "$TIMED_STATUS"
        [ -n "$TIMED_OUTPUT" ] && printf '%s\n' "$TIMED_OUTPUT" | head -5
        rm -rf "$tmpdir"
        return
    fi

    # Execute. The program runs inside the case's scratch directory, so a
    # fixture that writes a file names it relative to `.` (see the header). If a
    # .stdin file exists next to the test, pipe its
    # contents into the program's stdin. A .stdin_closed marker runs the
    # program with stdin closed instead (the std::io error path).
    local PROGRAM_EXE="$tmpdir/exe"
    local PROGRAM_CWD="$tmpdir"
    local STDIN_FILE="${test_file%.kova}.stdin"
    if [ -f "${test_file%.kova}.stdin_closed" ]; then
        local STDIN_MODE=closed
    elif [ -f "$STDIN_FILE" ]; then
        local STDIN_MODE=pipe
    else
        local STDIN_MODE=none
    fi

    # A fixture that ships a ".stderr" file wants the two streams judged
    # separately instead of merged: the .expected file is then the *stdout* and
    # the .stderr file is the stderr, and neither may contain the other's bytes.
    # This is the only way to test which descriptor a write reached, because a
    # merged capture cannot tell `eprint(2.5)` on fd 2 from the same digits on
    # fd 1 - the bytes, and even their order relative to stdout, are identical.
    local EXPECTED_ERR_FILE="${test_file%.kova}.stderr"
    local STDERR_SPLIT_FILE=""
    if [ -f "$EXPECTED_ERR_FILE" ]; then
        STDERR_SPLIT_FILE="$tmpdir/program.stderr"
    fi
    actual=$(run_program 2>&1)
    exit_code=$?

    if is_timeout_status "$exit_code"; then
        echo "FAIL: $test_name (program timed out after ${TEST_TIMEOUT}s -- possible infinite loop)"
        echo "  Expected: $expected"
        echo "  Got:      $actual"
        FAIL=$((FAIL + 1))
        FAILED_TESTS+=("$test_name")
    elif [ "$actual" == "$expected" ] && [ $exit_code -eq 0 ]; then
        if [ -n "$STDERR_SPLIT_FILE" ]; then
            local expected_err actual_err
            expected_err=$(cat "$EXPECTED_ERR_FILE")
            actual_err=$(cat "$STDERR_SPLIT_FILE" 2>/dev/null)
            if [ "$actual_err" == "$expected_err" ]; then
                echo "PASS: $test_name (stdout and stderr)"
                PASS=$((PASS + 1))
            else
                echo "FAIL: $test_name (stderr)"
                echo "  Expected stderr: $expected_err"
                echo "  Got stderr:      $actual_err"
                echo "  (stdout matched its .expected file)"
                FAIL=$((FAIL + 1))
                FAILED_TESTS+=("$test_name")
            fi
        else
            echo "PASS: $test_name"
            PASS=$((PASS + 1))
        fi
    else
        echo "FAIL: $test_name"
        echo "  Expected: $expected"
        echo "  Got:      $actual"
        if [ -n "$STDERR_SPLIT_FILE" ]; then
            echo "  Expected stderr: $(cat "$EXPECTED_ERR_FILE")"
            echo "  Got stderr:      $(cat "$STDERR_SPLIT_FILE" 2>/dev/null)"
        fi
        echo "  Exit:     $exit_code"
        FAIL=$((FAIL + 1))
        FAILED_TESTS+=("$test_name")
    fi

    rm -rf "$tmpdir"
}

# ---------------------------------------------------------------------------
# How many cases a run counts, and how to quote the total.
#
# A case is one of exactly three things the loop below finds:
#   * a top-level `*.kova` file in the case directory,
#   * a directory holding `main.kova` (compiled from its entry file),
#   * a directory with no `main.kova` but a sibling `<dir>.expected` in the case
#     directory - the flat directory-walk entry mode.
# A `.expected` file with no `.kova` beside it is not a case, and a directory
# with neither shape is skipped, so a total can be predicted before running:
#
#   (ls tests/integration/*.kova
#    for e in tests/integration/*/; do b=$(basename "$e")
#        [ -f "$e/main.kova" ] || [ -f "tests/integration/$b.expected" ] && echo x
#    done) | wc -l
#
# Measured totals, each read off the `Results:` line of a run on the tree it
# names: 716 at 0787f48 (660 + 50 + 6), 717 at f157246 (661 + 50 + 6, the commit
# that added tests/integration/test_gc_vec_pop_transfer.kova), and 721 at
# 3e3cda4 (663 + 52 + 6: e0de1bf added the two top-level test_assoc_call_*
# fixtures and 3e3cda4 the two static-visibility directories
# test_static_private_same_module/ and test_static_private_xmod/). The census
# above reproduces all three from those commit trees, so a total quoted in a
# commit message or in a plan must be copied from that run's own `Results:` line
# at that commit, never carried forward from an older total and never adjusted
# by arithmetic: the count moves with every fixture that lands, and a figure one
# above 717 was repeated in three commit goals for a tree that never reported it.
# ---------------------------------------------------------------------------

# Find and run tests.
# Tests can be:
#   - Single .kova files (test_name.kova)
#   - Directories with main.kova (test_name/main.kova)
#   - Directories without an entry file (test_name/ + test_name.expected): the
#     directory itself is compiled, which exercises the flat directory-walk
#     entry mode (modules found by walking, no kova.toml/main.kova).

# Guard: an empty or missing case directory must fail loudly. Without this the
# loop below simply finds nothing and the run ends with "0 passed, 0 failed /
# All tests passed!", which looks like success.
if [ ! -d "$TEST_DIR" ] || [ -z "$(ls -A "$TEST_DIR" 2>/dev/null)" ]; then
    echo "ERROR: no test cases found in $TEST_DIR"
    exit 2
fi

if [ -n "$1" ]; then
    # An explicitly named case must exist. Otherwise the filters below would
    # simply find nothing (a mistyped name has no .expected file, so it would
    # be quietly reported as "SKIP") and the run would end with a cheerful
    # "0 passed, 0 failed / All tests passed!" for a case that never ran.
    if [ -f "$TEST_DIR/$1/main.kova" ]; then
        run_test "$TEST_DIR/$1/main.kova"
    elif [ -f "$TEST_DIR/$1.kova" ]; then
        run_test "$TEST_DIR/$1.kova"
    elif [ -d "$TEST_DIR/$1" ] && [ -f "$TEST_DIR/$1.expected" ]; then
        run_test "$TEST_DIR/$1"
    else
        echo "ERROR: no such test case '$1' in $TEST_DIR" >&2
        exit 2
    fi
else
    # Collect all test entries (files and dirs)
    for entry in "$TEST_DIR"/*; do
        if [ -d "$entry" ]; then
            # Directory test — main.kova is compiled from its entry file, a
            # directory without one is compiled by the flat directory walk.
            if [ -f "$entry/main.kova" ]; then
                run_test "$entry/main.kova"
            elif [ -f "$TEST_DIR/$(basename "$entry").expected" ]; then
                run_test "$entry"
            fi
        elif [ -f "$entry" ] && [[ "$entry" == *.kova ]]; then
            run_test "$entry"
        fi
    done
fi

# Clean up

echo ""
echo "========================================="
echo "Results: $PASS passed, $FAIL failed ($SKIP skipped)"
if [ $FAIL -gt 0 ]; then
    echo "Failed tests: ${FAILED_TESTS[*]}"
    exit 1
fi
# Nothing ran: every case was skipped, or the selection matched no case at all.
# Reporting "All tests passed!" here would be a false success, because no test
# was actually executed.
if [ $PASS -eq 0 ]; then
    echo "ERROR: no tests were run -- refusing to report success." >&2
    exit 2
fi
echo "All tests passed!"
exit 0
