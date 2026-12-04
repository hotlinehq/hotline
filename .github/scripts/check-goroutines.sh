#!/usr/bin/env bash
# check-goroutines.sh fails when proxy code starts a goroutine with no
# panic catcher. No server catches a panic in a goroutine of its own, so
# one panic there stops the whole proxy (F201, Peter, 2026-12-04, Q3). A
# goroutine either runs its work through internal/panics, or the comment
# right above its go statement holds a marker that says why it needs no
# catcher:
#
#   // uncaught: it copies bytes and reads nothing of them.
#   go func() { ... }()
#
# Tests are left out.
#   usage: check-goroutines.sh [folder], the proxy's by default
set -euo pipefail
folder=${1:-"$(git rev-parse --show-toplevel)/src/hotline-proxy"}
found=$(find "$folder" -name '*.go' ! -name '*_test.go' -print0 | sort -z | xargs -0 awk '
  FNR == 1 { marked = 0 }
  /^[[:space:]]*\/\// {
    if ($0 ~ /\/\/ uncaught: [^[:space:]]/) marked = 1
    next
  }
  /^[[:space:]]*go[[:space:]]/ {
    if (!marked) print FILENAME ":" FNR ": " $0
  }
  { marked = 0 }
')
if [ -n "$found" ]; then
  echo "these goroutines have no panic catcher: run their work through internal/panics, or put a // uncaught: <reason> comment right above:"
  echo "$found"
  exit 1
fi
