#!/bin/bash
# Coverage measurement script for the Kova compiler.
#
# Measures statement coverage of all first-party compiler packages
# (everything under pkg/) using Go's native coverage tooling.
#
# Usage:
#   ./scripts/coverage.sh           # measure and print summary
#   ./scripts/coverage.sh --html    # open HTML report in browser
#   ./scripts/coverage.sh --func    # print per-function report
#
# The script writes the raw coverage profile to /tmp/kova_cover.out.

set -e

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
PROJECT_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"

# Source the environment setup (Go + LLVM paths) if it exists.
source /home/z/my-project/scripts/env.sh 2>/dev/null || true

cd "$PROJECT_DIR"

OUT=/tmp/kova_cover.out

echo "Running tests with coverage..."
go test -coverpkg=./pkg/... -coverprofile="$OUT" ./pkg/... 2>&1 | tail -5

echo ""
echo "========================================="
echo "Coverage Summary"
echo "========================================="
go tool cover -func="$OUT" | tail -1

echo ""
echo "Per-package coverage:"
go tool cover -func="$OUT" | grep -v "^total" | \
    awk '{split($1,a,":"); split(a[1],b,"/"); f=b[length(b)]; print f, $3}' | \
    awk '{sum[$1]+=$2; cnt[$1]++} END {for (k in sum) printf "  %-25s %.1f%% avg (%d funcs)\n", k":", sum[k]/cnt[k], cnt[k]}' | \
    sort

# Handle optional modes
case "${1:-}" in
    --html)
        HTML_OUT=/tmp/kova_cover.html
        go tool cover -html="$OUT" -o "$HTML_OUT"
        echo ""
        echo "HTML report written to $HTML_OUT"
        ;;
    --func)
        echo ""
        echo "Per-function report:"
        go tool cover -func="$OUT"
        ;;
esac
