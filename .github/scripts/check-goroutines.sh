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
# Go's own parser finds the go statements (check-goroutines/main.go).
#   usage: check-goroutines.sh [folder], the proxy's by default
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
folder=$(cd "${1:-"$(git rev-parse --show-toplevel)/src/hotline-proxy"}" && pwd)
# The checker uses only Go's standard library and is no module's, so it
# runs outside the repository's workspace.
if ! found=$(cd "$here/check-goroutines" && GOWORK=off go run main.go "$folder"); then
  echo "these goroutines have no panic catcher: run their work through internal/panics, or put a // uncaught: <reason> comment right above:"
  echo "$found"
  exit 1
fi
