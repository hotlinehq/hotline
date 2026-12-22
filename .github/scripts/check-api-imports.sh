#!/usr/bin/env bash
# check-api-imports.sh fails when the control plane's API code, its generated
# code and the packages that code stands on, imports anything but Go's
# standard library and this module (Peter, 2026-12-21: no runtime library of
# a code generator). Tests are left out.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)/src/hotline-control-plane"
packages=$(go list -deps -f '{{if not .Standard}}{{.ImportPath}}{{end}}' ./internal/adminapi)
if found=$(grep -v '^hotline-control-plane/' <<<"$packages"); then
  echo "the API code imports these from outside Go's standard library:"
  echo "$found"
  exit 1
fi
