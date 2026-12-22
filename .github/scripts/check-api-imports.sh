#!/usr/bin/env bash
# check-api-imports.sh fails when the control plane's API code, its generated
# code and package operation that it stands on, imports anything but Go's
# standard library and this module (Peter, 2026-12-21: no runtime library of
# a code generator). What the domain packages import is theirs to say: accounts
# hashes passwords with golang.org/x/crypto. Tests are left out.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)/src/hotline-control-plane"
imports=$(go list -f '{{join .Imports "\n"}}' ./internal/adminapi ./internal/operation)
# Outside the standard library a path starts with a host name, with a dot.
if found=$(grep -E '^[^/]*\.' <<<"$imports"); then
  echo "the API code imports these from outside Go's standard library:"
  echo "$found"
  exit 1
fi
