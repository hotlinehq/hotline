#!/usr/bin/env bash
# fuzz-target.sh fuzzes one target of the proxy for a while, the way the
# nightly fuzz workflow and the pull request one both run it
# (docs/decisions/fuzzing.md).
#
# usage: fuzz-target.sh <target> <package> <tags> <fuzz time>
#   target     the fuzz test, such as FuzzVerifyChange
#   package    its package, from src/hotline-proxy, such as ./internal/proxy
#   tags       the build tags it needs, "" for none
#   fuzz time  how long it runs: a number and s, m or h, such as 5m
#
# Run it from src/hotline-proxy. HOTLINE_FUZZ_LOGS names the folder each
# fuzz worker writes its output to (internal/fuzzlog).
#
# go test's own -timeout does not cover fuzzing, so timeout stops a run
# that is still going 3 minutes after its fuzz time. SIGQUIT makes Go
# print where every goroutine waits before it exits.
set -euo pipefail
target=$1 package=$2 tags=$3 fuzztime=$4
mkdir -p "$HOTLINE_FUZZ_LOGS"
if [[ ! "$fuzztime" =~ ^([0-9]+)([smh])$ ]]; then
  echo "fuzz time must be a number and s, m or h, such as 5m" >&2
  exit 2
fi
number="${BASH_REMATCH[1]}"
case "${BASH_REMATCH[2]}" in
  s) seconds=$((10#$number)) ;;
  m) seconds=$((10#$number * 60)) ;;
  h) seconds=$((10#$number * 3600)) ;;
esac
timeout --signal=QUIT --kill-after=30s "$((seconds + 180))s" \
  go test -tags "$tags" -run '^$' -fuzz "^${target}\$" -fuzztime "$fuzztime" "$package"
