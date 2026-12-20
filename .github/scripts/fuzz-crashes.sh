#!/usr/bin/env bash
# fuzz-crashes.sh shows why a fuzz process crashed, after a fuzz run failed.
# A crash leaves a Go panic or fatal error in its worker's file in
# HOTLINE_FUZZ_LOGS, and a fuzz test whose setup failed says "fuzz setup
# failed:". Each one is printed, and marked as an error on GitHub.
set -uo pipefail
crashed=0
for log in "$HOTLINE_FUZZ_LOGS"/*.log; do
  first=$(grep -m1 -E '^(panic|fatal error|fuzz setup failed):' "$log" 2>/dev/null) || continue
  crashed=1
  echo "::error title=fuzz process crashed::$first"
  echo "::group::$(basename "$log")"
  cat "$log"
  echo "::endgroup::"
done
[ "$crashed" = 1 ] || echo "no fuzz process crashed"
