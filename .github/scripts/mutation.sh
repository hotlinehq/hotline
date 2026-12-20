#!/usr/bin/env bash
# mutation.sh plants small bugs in the named files of the proxy, one at a
# time, and runs the package's tests against each: a bug no test notices
# "lives", and marks a case nobody tests (docs/decisions/mutation.md). It
# runs Gremlins on the files given only, so the nightly run stays short.
#
# usage: mutation.sh <package> <feature files or ""> <file>...
#   package        the package to test, from src/hotline-proxy, such as .
#                  or ../hotline-proxy-config
#   feature files  the Gherkin files the package's tests run, comma
#                  separated, as HOTLINE_FEATURES takes them; "" for all
#   file           a file to plant bugs in, from the package's folder
#
# With MUTATION_WHOLE_MODULE=1 each planted bug runs the tests of the whole
# module, not only the package's own: for a file the proxy's scenarios
# test more than its package's tests do, such as the export queue.
#
# It fails when a planted bug lives, or sits on a line no test runs, and
# lists each one, with its file and line, in the job summary when it runs
# on GitHub.
set -euo pipefail
package=$1 features=$2
shift 2
keep=" $* "
cd "$(git rev-parse --show-toplevel)/src/hotline-proxy"

# Gremlins takes files to leave out, not files to keep, so every other file
# under the package's folder is left out. It names them from that folder.
skip=()
while IFS= read -r file; do
  case "$keep" in *" $file "*) ;; *) skip+=(--exclude-files "^${file//./\\.}\$") ;; esac
done < <(cd "$package" && find . -name '*.go' ! -name '*_test.go' | sed 's|^\./||' | sort)

# Gremlins times each planted bug against one run of the tests, so a run
# from Go's test cache would make every bug time out.
go clean -testcache
out=$(mktemp -d)
status=0
whole=()
# Go counts a test's coverage only for its own package unless told
# otherwise. Since the proxy's packages were split, the scenarios that run
# a file such as verify.go live in another package, so the whole module's
# tests must count coverage of every package, or the file's lines look as
# if no test runs them.
if [ "${MUTATION_WHOLE_MODULE:-}" = 1 ]; then whole=(--integration --coverpkg ./...); fi
HOTLINE_FEATURES=$features gremlins unleash "${skip[@]}" "${whole[@]}" --workers 2 --timeout-coefficient 10 \
  --threshold-efficacy 100 "$package" | tee "$out/mutation.txt" || status=$?
# Gremlins v0.6.0 exited 0 even below the threshold, so a living bug is
# found in its output.
missed='^ *(LIVED|NOT COVERED) '
if grep -qE "$missed" "$out/mutation.txt"; then status=1; fi

if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
  {
    echo "### Planted bugs in $* that no test noticed"
    grep -E "$missed" "$out/mutation.txt" || echo "None: every planted bug made a test fail."
  } >> "$GITHUB_STEP_SUMMARY"
fi
exit "$status"
