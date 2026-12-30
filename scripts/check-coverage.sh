#!/usr/bin/env bash
set -euo pipefail

# check-coverage.sh — Require tests to run every statement.
#
# Usage:
#   ./scripts/check-coverage.sh [coverage.out]
#
# If no coverage file is provided, one is generated via `go test`.
#
# To cover code that talks to Things Cloud or the filesystem, use startCloud in
# cmd/fake_cloud_test.go. Remove code that cannot be reached.

COVERFILE="${1:-}"

if [[ -z "$COVERFILE" ]]; then
  COVERFILE="$(mktemp)"
  trap 'rm -f "$COVERFILE"' EXIT
  echo "Generating coverage profile..."
  go test ./... -coverprofile="$COVERFILE" -covermode=atomic -count=1
fi

if [[ ! -s "$COVERFILE" ]]; then
  echo "ERROR: coverage file is missing or empty: $COVERFILE"
  exit 1
fi

# Each line after the first is "file:line.col,line.col statements count".
uncovered="$(awk 'NR > 1 && $3 == 0 { sub(/\.[0-9]+,/, "-", $1); sub(/\.[0-9]+$/, "", $1); print "  " $1 }' "$COVERFILE" | sort -V)"

if [[ -n "$uncovered" ]]; then
  echo "Coverage check failed. These lines are not covered:"
  echo "$uncovered"
  exit 1
fi

echo "Coverage check passed: every statement is covered."
