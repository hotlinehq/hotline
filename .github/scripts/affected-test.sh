#!/usr/bin/env bash
# Checks which parts affected.sh names for a change.
#   usage: affected-test.sh
set -u
here=$(cd "$(dirname "$0")" && pwd)
failures=0

# check NAME PARTS FILE... fails when a change of the files affects other parts.
check() {
  local name=$1 want=$2
  shift 2
  local got
  got=$(for file in "$@"; do echo "$file"; done | bash "$here/affected.sh" | sed -n 's/=true$//p' | tr '\n' ' ')
  if [ "${got% }" = "$want" ]; then
    echo "ok: $name"
  else
    echo "FAIL: $name: got '${got% }', want '$want'" >&2
    failures=$((failures + 1))
  fi
}

all="proxy control-plane app tools load"
check "the app alone" "app" src/hotline-control-plane-app/src/main.tsx
check "the control plane also affects its app" "control-plane app" src/hotline-control-plane/cmd/main.go
check "the proxy also affects the control plane, whose tests connect one" "proxy control-plane load" src/hotline-proxy/internal/ledger/ledger.go
check "the spec rules affect both programs" "proxy control-plane app load" src/hotline-spec/spec/spec.go
check "the spec converter does not affect the proxy" "control-plane app tools" src/hotline-spec-convert/join/join.go
check "a tool alone" "tools" src/hotline/metrics/radixtree/tree.go
check "the control plane's decision scenarios are read by the proxy's checks" "proxy control-plane app" src/hotline-control-plane/internal/decisions/features/decisions.feature
check "a decision links to the load test's README" "proxy tools load" load/README.md
check "a decision affects the checks of both programs" "proxy control-plane" docs/decisions/lint.md
check "several files affect the parts of each" "proxy app" src/hotline-testkit/tricky/tricky.go src/hotline-control-plane-app/package.json
check "a dependency affects everything" "$all" src/hotline-control-plane/go.mod
check "a workflow affects everything" "$all" .github/workflows/proxy.yml
check "a file no rule names affects everything" "$all" something/new.txt
check "a path with a space" "proxy" "src/hotline-testkit/a file.go"
check "no file affects nothing" ""

# Each folder of src and tools has a rule, so a new one is not forgotten.
for folder in "$here"/../../src/*/ "$here"/../../tools/*/; do
  folder=${folder#"$here"/../../}
  grep -qF -- "$folder*" "$here/affected.sh" || {
    echo "FAIL: affected.sh has no rule for $folder" >&2
    failures=$((failures + 1))
  }
done
exit $((failures > 0))
