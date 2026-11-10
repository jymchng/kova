#!/bin/bash
# scripts/release.sh -- build the release artifacts for a version tag.
#
# This script is the *single* implementation of "what a release contains". The
# GitHub Actions workflow (.github/workflows/release.yml) does not rebuild the
# artifact set in YAML; it sets up the toolchain and calls this script. That is
# deliberate: a release workflow written in YAML can only be tested by pushing a
# tag, so the first real run would be the first test, and an artifact set that
# was never built the way CI builds it is exactly how a release ships missing a
# file. Here the same code path runs locally.
#
# Usage:
#     scripts/release.sh --version v1.2.3 [--dist DIR] [--publish]
#     scripts/release.sh --dry-run [--version vX.Y.Z] [--dist DIR]
#
#     --version V   the version being released. Required unless --dry-run
#                   without a tag, in which case a placeholder is used.
#     --dist DIR    where the artifacts are written (default: dist/).
#     --publish     create the GitHub release from the artifacts. Requires the
#                   tag to exist, to point at HEAD, and `gh` to be authenticated.
#     --dry-run     build and checksum, but never publish, and tolerate a
#                   missing tag so the artifact set can be inspected before the
#                   tag is created.
#
# Exit status:
#     0   artifacts built (and, with --publish, the release created)
#     1   the release could not be built or the state is not releasable
#     2   usage error, or a required tool is missing
#
# What a release contains
# -----------------------
#   kova-<version>-linux-x86_64.tar.gz   the compiler plus std/, which is the
#                                        runtime as well as the standard library
#                                        (std/runtime/*.kova is compiled into
#                                        every program), so a compiler without
#                                        it cannot build anything.
#   SHA256SUMS                           one line per asset, in the `sha256sum
#                                        -c` format, covering *every* asset in
#                                        the release and nothing else.
#
# Which compiler is inside
# ------------------------
# The `kova` in the asset is built by `make build`, i.e. the Go stage-0 compiler
# that this tree really contains. When `compiler/main.kova` exists -- the Kova
# entry point of the self-hosted compiler -- the script additionally runs
# scripts/bootstrap.sh and ships the stage-1 and stage-2 binaries it produces.
# The generated release notes always state which stages are present, because a
# release that silently ships only a bootstrap compiler while its README talks
# about self-hosting is a false claim about the project's state.

set -u

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
PROJECT_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
cd "$PROJECT_DIR" || exit 2

# The Kova entry point of the self-hosted compiler. Until this exists there is
# no stage-1 binary to ship; see the "Which compiler is inside" note above.
SELF_HOST_ENTRY="compiler/main.kova"

VERSION=""
DIST_DIR="dist"
PUBLISH=0
DRY_RUN=0

usage() {
    sed -n '2,60p' "$0" | sed 's/^# \{0,1\}//'
}

die() {
    echo "release: $*" >&2
    exit 1
}

die_usage() {
    echo "release: $*" >&2
    echo "Try 'scripts/release.sh --help'." >&2
    exit 2
}

while [ $# -gt 0 ]; do
    case "$1" in
        --version)
            [ $# -ge 2 ] || die_usage "--version needs a value"
            VERSION="$2"
            shift 2
            ;;
        --version=*)
            VERSION="${1#--version=}"
            shift
            ;;
        --dist)
            [ $# -ge 2 ] || die_usage "--dist needs a value"
            DIST_DIR="$2"
            shift 2
            ;;
        --dist=*)
            DIST_DIR="${1#--dist=}"
            shift
            ;;
        --publish)
            PUBLISH=1
            shift
            ;;
        --dry-run)
            DRY_RUN=1
            shift
            ;;
        -h|--help)
            usage
            exit 0
            ;;
        *)
            die_usage "unknown argument: $1"
            ;;
    esac
done

# ---------------------------------------------------------------------------
# The version.
#
# A release is identified by a tag, so the tag is the source of truth: when
# --version is not given, the commit must carry a tag and that tag is the
# version. Requiring it to be an *exact* tag (not "the nearest tag, plus
# commits") is what stops a release from being built out of a commit that is
# not the one that was tagged.
# ---------------------------------------------------------------------------
TAG_IS_EXACT=0
if [ -z "$VERSION" ]; then
    if VERSION=$(git describe --tags --exact-match 2>/dev/null); then
        TAG_IS_EXACT=1
    elif [ "$DRY_RUN" -eq 1 ]; then
        VERSION="v0.0.0-dryrun"
    else
        die "no --version given and HEAD is not tagged; a release is built from a tag, not from an arbitrary commit"
    fi
fi

case "$VERSION" in
    v[0-9]*) ;;
    *) die "version '$VERSION' does not look like a version tag (expected v<major>.<minor>.<patch>)" ;;
esac

# ---------------------------------------------------------------------------
# Tools. Each one is used unconditionally, so a missing tool is a usage error
# and not something to discover after half the artifacts exist.
# ---------------------------------------------------------------------------
for tool in make go git tar sha256sum; do
    command -v "$tool" > /dev/null 2>&1 || {
        echo "release: required tool '$tool' is not on PATH" >&2
        exit 2
    }
done

if [ "$PUBLISH" -eq 1 ]; then
    command -v gh > /dev/null 2>&1 || {
        echo "release: --publish needs 'gh' on PATH" >&2
        exit 2
    }
    gh auth status > /dev/null 2>&1 || {
        echo "release: --publish needs an authenticated 'gh' (run 'gh auth login')" >&2
        exit 2
    }
fi

# ---------------------------------------------------------------------------
# Releasable state.
#
# Publishing a release from a dirty tree publishes something nobody can rebuild
# from the tag, so the tree must be clean and the tag must point at HEAD. In
# dry-run mode the tree still has to be clean -- an artifact built from
# uncommitted edits is not the artifact the release would contain -- but a
# missing tag is fine, because that is the normal state before the tag is cut.
# ---------------------------------------------------------------------------
if [ -n "$(git status --porcelain)" ]; then
    die "the working tree has uncommitted changes; a release must be built from a commit"
fi

if [ "$TAG_IS_EXACT" -eq 0 ] && git rev-parse -q --verify "refs/tags/$VERSION" > /dev/null 2>&1; then
    TAG_IS_EXACT=1
fi

if [ "$PUBLISH" -eq 1 ]; then
    git rev-parse -q --verify "refs/tags/$VERSION" > /dev/null 2>&1 \
        || die "tag '$VERSION' does not exist; create it and push it first (the workflow runs on the tag push)"
    TAG_COMMIT=$(git rev-list -n 1 "$VERSION")
    HEAD_COMMIT=$(git rev-parse HEAD)
    [ "$TAG_COMMIT" = "$HEAD_COMMIT" ] \
        || die "tag '$VERSION' points at $TAG_COMMIT, but HEAD is $HEAD_COMMIT; publish the tagged commit, not a later one"
fi

echo "release: version   $VERSION"
echo "release: commit    $(git rev-parse --short HEAD)"
echo "release: dist      $DIST_DIR"

# ---------------------------------------------------------------------------
# Build.
#
# `make build` writes ./kova with the build-time std/ fallback baked in, so the
# binary in the asset can find the std/ that ships beside it. buildRootDir is
# baked to *this* checkout, which is why the tarball carries std/ too: an
# installed compiler looks beside itself first, and only then falls back.
# ---------------------------------------------------------------------------
rm -rf "$DIST_DIR"
mkdir -p "$DIST_DIR" || die "cannot create $DIST_DIR"

STAGE_DIR="$DIST_DIR/stage0"
mkdir -p "$STAGE_DIR"

echo "release: building the stage-0 compiler (make build)"
if ! make build > "$DIST_DIR/build.log" 2>&1; then
    echo "release: 'make build' failed:" >&2
    tail -20 "$DIST_DIR/build.log" >&2
    exit 1
fi
[ -x ./kova ] || die "'make build' succeeded but ./kova is missing"

cp ./kova "$STAGE_DIR/kova" || die "cannot copy the compiler into $STAGE_DIR"
[ -d std ] || die "std/ is missing; the compiler cannot run without it"
cp -R std "$STAGE_DIR/std" || die "cannot copy std/ into $STAGE_DIR"

STAGES_INCLUDED="stage-0 (Go bootstrap compiler)"

# ---------------------------------------------------------------------------
# Self-hosted stages, when the Kova compiler source exists.
#
# scripts/bootstrap.sh builds stage-1 (the Kova compiler compiled by stage-0)
# and stage-2 (stage-1 compiling itself) and checks that the two emit
# byte-identical IR. Its output directory is reused here so a release ships the
# same binaries that passed that check.
# ---------------------------------------------------------------------------
if [ -f "$SELF_HOST_ENTRY" ]; then
    echo "release: $SELF_HOST_ENTRY found -- building the self-hosted stages"
    if ! "$SCRIPT_DIR/bootstrap.sh" --dist "$DIST_DIR/bootstrap" > "$DIST_DIR/bootstrap.log" 2>&1; then
        echo "release: the self-hosted bootstrap failed:" >&2
        tail -20 "$DIST_DIR/bootstrap.log" >&2
        exit 1
    fi
    for stage in stage1 stage2; do
        [ -x "$DIST_DIR/bootstrap/$stage" ] \
            || die "bootstrap.sh did not produce $stage, but $SELF_HOST_ENTRY exists"
        mkdir -p "$DIST_DIR/$stage"
        cp "$DIST_DIR/bootstrap/$stage" "$DIST_DIR/$stage/kova"
        cp -R std "$DIST_DIR/$stage/std"
    done
    STAGES_INCLUDED="stage-0 (Go bootstrap compiler), stage-1 and stage-2 (self-hosted)"
fi

# ---------------------------------------------------------------------------
# Package one tarball per stage. The tarball root is the install layout --
# `kova` beside `std/` -- so extracting it produces a working compiler with no
# further assembly.
# ---------------------------------------------------------------------------
ARTIFACTS=()
for stage in stage0 stage1 stage2; do
    [ -d "$DIST_DIR/$stage" ] || continue
    name="kova-$VERSION-linux-x86_64-$stage.tar.gz"
    if ! tar czf "$DIST_DIR/$name" -C "$DIST_DIR/$stage" ./kova ./std; then
        die "cannot write $DIST_DIR/$name"
    fi
    ARTIFACTS+=("$name")
done

if [ "${#ARTIFACTS[@]}" -eq 0 ]; then
    die "no artifacts were produced; refusing to publish an empty release"
fi

# ---------------------------------------------------------------------------
# Checksums.
#
# Written over every asset, sorted, so the file is reproducible and covers
# exactly what is uploaded. It is built from the artifact list rather than from
# a glob, because a glob would also pick up build.log, the per-stage staging
# directories and SHA256SUMS itself.
# ---------------------------------------------------------------------------
(
    cd "$DIST_DIR" || exit 1
    printf '%s\n' "${ARTIFACTS[@]}" | LC_ALL=C sort | xargs sha256sum
) > "$DIST_DIR/SHA256SUMS" || die "cannot write $DIST_DIR/SHA256SUMS"

# Verify before anything is uploaded: a checksum file that does not match its
# own assets is worse than none, because it looks like integrity.
if ! (cd "$DIST_DIR" && sha256sum -c SHA256SUMS > /dev/null); then
    die "SHA256SUMS does not verify against the artifacts it was built from"
fi

echo "release: artifacts"
for name in "${ARTIFACTS[@]}"; do
    printf '  %s (%s bytes)\n' "$name" "$(wc -c < "$DIST_DIR/$name")"
done
echo "release: checksums"
sed 's/^/  /' "$DIST_DIR/SHA256SUMS"

# ---------------------------------------------------------------------------
# Release notes.
#
# Generated, not hand-written: the notes name the commit, list the assets and
# state which compiler stages the release actually contains. The last line is
# the one that keeps the release honest -- it is derived from the artifacts that
# exist, so a release cannot claim to be self-hosted while shipping only the
# bootstrap compiler.
# ---------------------------------------------------------------------------
NOTES="$DIST_DIR/release-notes.md"
PREVIOUS_TAG=$(git describe --tags --abbrev=0 'HEAD^' 2>/dev/null || true)
{
    echo "# Kova $VERSION"
    echo
    echo "Built from \`$(git rev-parse --short HEAD)\`."
    echo
    echo "## Compiler stages in this release"
    echo
    echo "$STAGES_INCLUDED."
    echo
    if [ -f "$SELF_HOST_ENTRY" ]; then
        echo "The self-hosted stages were produced by \`scripts/bootstrap.sh\`, which builds"
        echo "stage-1 with stage-0, builds stage-2 with stage-1, and requires the two to emit"
        echo "byte-identical LLVM IR for the compiler source and for every fixture in"
        echo "\`tests/integration\`."
    else
        echo "This release contains **only the stage-0 bootstrap compiler**. The self-hosted"
        echo "compiler (\`$SELF_HOST_ENTRY\`) does not exist in this tree yet, so there is no"
        echo "stage-1 or stage-2 binary to ship, and nothing in this release is self-hosted."
    fi
    echo
    echo "## Assets"
    echo
    for name in "${ARTIFACTS[@]}"; do
        echo "- \`$name\` — the compiler and \`std/\` in the install layout"
    done
    echo "- \`SHA256SUMS\` — \`sha256sum -c SHA256SUMS\` verifies every asset above"
    echo
    echo "## Changes since ${PREVIOUS_TAG:-the first commit}"
    echo
    if [ -n "$PREVIOUS_TAG" ]; then
        git log --no-merges --format='- %s' "$PREVIOUS_TAG..HEAD" | sed 's/ *$//'
    else
        git log --no-merges --format='- %s' HEAD | sed 's/ *$//'
    fi
} > "$NOTES" || die "cannot write $NOTES"

if [ "$PUBLISH" -eq 0 ]; then
    echo "release: notes written to $NOTES (not publishing; pass --publish to create the GitHub release)"
    echo "release: dry run complete for $VERSION"
    exit 0
fi

# ---------------------------------------------------------------------------
# Publish.
#
# `gh release create` uploads the assets and fails if any upload fails, so a
# release that exists is a release whose assets arrived. --verify-tag makes gh
# refuse a version for which no tag exists, which is the mistake that produces a
# release pointing at nothing.
# ---------------------------------------------------------------------------
echo "release: creating the GitHub release for $VERSION"
if ! gh release create "$VERSION" \
        --title "Kova $VERSION" \
        --notes-file "$NOTES" \
        --verify-tag \
        "${ARTIFACTS[@]/#/$DIST_DIR/}" \
        "$DIST_DIR/SHA256SUMS"; then
    die "'gh release create' failed; the release was not published"
fi

echo "release: published $VERSION"
