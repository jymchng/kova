#!/bin/bash
# stamp_check.sh - decide whether ./kova is a stale binary.
#
# The integration suite takes a stamp immediately before `make build` and used
# to require the rebuilt ./kova to be newer than it ([ ./kova -ot "$BUILD_STAMP" ]).
# That is a wall-clock comparison, and this host's clock steps *backwards*
# (measured: 12 backward steps in 300 x 3 ms samples, up to ~15 ms), so a
# freshly written binary can carry an mtime older than a stamp taken a moment
# earlier: the suite aborted with "ERROR: ./kova is a stale binary" for a binary
# it had just built. It reproduced 3/6 isolated runs and 33/300 in a shell loop.
#
# The stamp is therefore only a fast path. When the binary is newer than the
# stamp it is fresh, no question. When it is not, the decision is made on what
# the binary is actually built from: a source file (Go source under cmd/ and
# pkg/, go.mod, go.sum) newer than the binary is real staleness, and a stamp
# that merely looks newer is a clock step. That comparison is robust to a step
# of milliseconds because the sources do not change for the whole run.
#
# is_stale_binary BIN STAMP ROOT: 0 = stale (refuse), 1 = fresh (proceed).
# stamp_check_selftest: exercises both directions on a scratch tree.

# stamp_sources_newer_than BIN ROOT prints the first source file newer than BIN.
stamp_sources_newer_than() {
    local bin="$1" root="$2"
    find "$root/cmd" "$root/pkg" -type f -name '*.go' -newer "$bin" -print -quit 2>/dev/null
    if [ -e "$root/go.mod" ] && [ "$root/go.mod" -nt "$bin" ]; then
        printf '%s\n' "$root/go.mod"
    fi
    if [ -e "$root/go.sum" ] && [ "$root/go.sum" -nt "$bin" ]; then
        printf '%s\n' "$root/go.sum"
    fi
}

# is_stale_binary BIN STAMP ROOT: 0 when BIN must be refused as stale.
is_stale_binary() {
    local bin="$1" stamp="$2" root="$3"
    if [ ! -e "$bin" ]; then
        return 0
    fi
    # Fast path: written after the stamp -> fresh. A backward clock can make
    # this fail for a fresh binary, never the reverse, so it can only save work,
    # never produce a false "stale".
    if [ "$bin" -nt "$stamp" ]; then
        return 1
    fi
    # Slow path: the stamp is not trustworthy. A source newer than the binary
    # is genuine staleness; otherwise the stamp is just ahead of the clock.
    if [ -n "$(stamp_sources_newer_than "$bin" "$root")" ]; then
        return 0
    fi
    return 1
}

# stamp_check_selftest returns 0 when the comparator gets both decided cases
# right on a scratch tree, and prints which one it got wrong otherwise.
stamp_check_selftest() {
    local tmp rc=0
    tmp=$(mktemp -d) || return 1
    mkdir -p "$tmp/cmd" "$tmp/pkg"
    : > "$tmp/go.mod"
    : > "$tmp/cmd/a.go"
    printf 'binary\n' > "$tmp/kova"
    printf 'stamp\n' > "$tmp/stamp"
    # sources 2000, binary 2001, stamp 2002: a backward clock put the stamp in
    # the binary's future, but no source is newer than the binary.
    touch -d '2000-01-01 00:00:00' "$tmp/go.mod" "$tmp/cmd/a.go"
    touch -d '2001-01-01 00:00:00' "$tmp/kova"
    touch -d '2002-01-01 00:00:00' "$tmp/stamp"
    if is_stale_binary "$tmp/kova" "$tmp/stamp" "$tmp"; then
        echo "FAIL: a stamp in the binary's future (backward clock) was read as a stale binary" >&2
        rc=1
    fi
    # a source newer than the binary is genuine staleness
    : > "$tmp/pkg/b.go"
    touch -d '2003-01-01 00:00:00' "$tmp/pkg/b.go"
    if ! is_stale_binary "$tmp/kova" "$tmp/stamp" "$tmp"; then
        echo "FAIL: a source newer than the binary was not reported as stale" >&2
        rc=1
    fi
    # the ordinary fast path: the stamp is older than the binary
    touch -d '1999-01-01 00:00:00' "$tmp/stamp"
    if is_stale_binary "$tmp/kova" "$tmp/stamp" "$tmp"; then
        echo "FAIL: a binary newer than the stamp was reported as stale" >&2
        rc=1
    fi
    rm -rf "$tmp"
    return "$rc"
}

if [ "${BASH_SOURCE[0]}" = "$0" ]; then
    if stamp_check_selftest; then
        echo "stamp check: OK (a stamp in the future proceeds, a newer source refuses)"
    else
        exit 1
    fi
fi
