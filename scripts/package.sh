#!/usr/bin/env bash
#
# Build the release archive `kova-compiler.zip` from this repository and install
# it at the deliverable locations.
#
# The archive is *reproducible*: two runs over an unchanged tree produce
# byte-identical files, so the archive that was verified is the archive that is
# shipped. The format rules (one fixed timestamp per entry, on-disk permission
# bits, ascending names, entries at the archive root, no build outputs) live in
# `scripts/package_zip.py`; this script is the entry point that builds, checks,
# reports and installs.
#
# Usage:
#   scripts/package.sh [options] [DEST_DIR...]
#
# Options:
#   -o, --out FILE   also write the finished archive to FILE
#   -h, --help       print this help
#
# Arguments:
#   DEST_DIR...      install the archive into each directory. With no DEST_DIR
#                    the two release locations are used:
#                      <the repository's parent directory>
#                      /home/z/my-project/download
#
# Exit status: 0 when the archive was built, verified and installed; 1 on any
# error, including a failed `unzip -t` or an installed copy whose sha256 does
# not match the built archive.
#
# Examples:
#   make package                          # build and install the release
#   scripts/package.sh -o /tmp/kova.zip   # ... and keep a copy at /tmp/kova.zip
#   scripts/package.sh /tmp/dest          # install into /tmp/dest only
#
set -euo pipefail

readonly ARCHIVE_NAME="kova-compiler.zip"
readonly SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
readonly ROOT_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"

# The two locations this repository's releases are published to. Passing
# DEST_DIR arguments replaces them, which is how the packaging test keeps its
# side effects inside a temporary directory.
readonly DEFAULT_DESTS=(
    "$(dirname "$ROOT_DIR")"
    "/home/z/my-project/download"
)

die() {
    printf 'error: %s\n' "$*" >&2
    exit 1
}

usage() {
    cat <<'EOF'
Build the release archive kova-compiler.zip and install it at the deliverable
locations.

Usage:
  scripts/package.sh [options] [DEST_DIR...]

Options:
  -o, --out FILE   also write the finished archive to FILE
  -h, --help       print this help

Arguments:
  DEST_DIR...      install the archive into each directory. With no DEST_DIR the
                   two release locations are used: the repository's parent
                   directory, and /home/z/my-project/download.

The archive is reproducible: two runs over an unchanged tree are byte-identical,
and its entries are stamped with one fixed timestamp while keeping their on-disk
permission bits. The built `kova` binary and the other build outputs are never
packaged. See scripts/package_zip.py for the format rules and
pkg/harness/package_test.go for the test that pins them.

Exit status: 0 when the archive was built, verified and installed; 1 on any
error (including a failed `unzip -t` or an installed copy that does not match the
built archive).
EOF
}

require() {
    local tool
    for tool in "$@"; do
        command -v "$tool" >/dev/null 2>&1 || die "required tool '$tool' is not installed"
    done
}

# install_archive DIR -- copy the built archive into DIR and prove the copy is
# the same artifact (a truncated copy would otherwise be shipped silently).
install_archive() {
    local dir="$1" target got
    mkdir -p "$dir" || die "cannot create the destination directory $dir"
    target="$dir/$ARCHIVE_NAME"
    cp "$archive" "$target" || die "cannot copy the archive to $target"
    got="$(sha256sum "$target" | cut -d' ' -f1)"
    if [ "$got" != "$digest" ]; then
        die "the copy at $target does not match the built archive (sha256 $got, want $digest)"
    fi
    printf '==> installed %s\n' "$target"
}

out=""
while [ $# -gt 0 ]; do
    case "$1" in
        -o | --out)
            [ $# -ge 2 ] || die "option $1 needs a file argument"
            out="$2"
            shift 2
            ;;
        -o=* | --out=*)
            out="${1#*=}"
            shift
            ;;
        -h | --help)
            usage
            exit 0
            ;;
        --)
            shift
            break
            ;;
        -*)
            die "unknown option '$1' (try --help)"
            ;;
        *)
            break
            ;;
    esac
done

dests=("$@")
if [ ${#dests[@]} -eq 0 ]; then
    dests=("${DEFAULT_DESTS[@]}")
fi

require python3 unzip sha256sum cp mkdir wc tail

tmp="$(mktemp -d)" || die "cannot create a temporary directory"
trap 'rm -rf "$tmp"' EXIT

archive="$tmp/$ARCHIVE_NAME"

printf '==> packaging %s\n' "$ROOT_DIR"
python3 "$SCRIPT_DIR/package_zip.py" --root "$ROOT_DIR" --output "$archive"

# Integrity check on the finished archive, before anything is installed.
printf '==> unzip -t %s\n' "$ARCHIVE_NAME"
if ! unzip -t "$archive" >"$tmp/unzip-test.log" 2>&1; then
    cat "$tmp/unzip-test.log" >&2
    die "unzip -t rejected the archive: it is not a valid ZIP"
fi
tail -n 1 "$tmp/unzip-test.log"

entries="$(unzip -Z1 "$archive" | wc -l | tr -d ' ')"
size="$(wc -c <"$archive" | tr -d ' ')"
digest="$(sha256sum "$archive" | cut -d' ' -f1)"
printf '==> %s: %s entries, %s bytes, sha256 %s\n' "$ARCHIVE_NAME" "$entries" "$size" "$digest"

for dir in "${dests[@]}"; do
    install_archive "$dir"
done

if [ -n "$out" ]; then
    mkdir -p "$(dirname "$out")" || die "cannot create the directory for $out"
    cp "$archive" "$out" || die "cannot write $out"
    printf '==> wrote %s\n' "$out"
fi

printf '==> done: %s\n' "$ARCHIVE_NAME"
