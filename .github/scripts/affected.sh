#!/usr/bin/env bash
# affected.sh says which parts of the repository a change can break, so a pull
# request runs only their lint and tests (Peter, 2026-12-24). It reads the
# changed files, one a line, and prints a line for each part, such as
# "proxy=true". The parts are:
#
#   proxy          the proxy, with its config, the spec rules and the test kit
#   control-plane  the control plane, with the spec converter
#   app            the control plane's browser app
#   tools          our tools, the examples, and the modules nothing here uses
#   load           what the load test and the mutation tests build
#
# A file that no rule names affects every part, so a forgotten rule costs time
# and hides nothing. main runs everything.
#   usage: git diff --name-only --no-renames main... | affected.sh
set -euo pipefail

# parts_of prints the parts that a change of one file can break. The first
# rule that fits counts.
parts_of() {
  case "$1" in
    # Every module's dependencies meet in the workspace.
    *go.mod | *go.sum) echo proxy control-plane app tools load ;;
    # The control plane's tests connect a real proxy.
    src/hotline-proxy/*) echo proxy control-plane load ;;
    # Both programs read configs and specs with these.
    src/hotline-proxy-config/* | src/hotline-spec/*) echo proxy control-plane app load ;;
    src/hotline-testkit/*) echo proxy ;;
    # The app's tests use a real control plane. stripe-openapi converts too.
    src/hotline-spec-convert/*) echo control-plane app tools ;;
    # The proxy's decision checks look for a scenario of every decision here too.
    src/hotline-control-plane/internal/decisions/*) echo proxy control-plane app ;;
    src/hotline-control-plane/*) echo control-plane app ;;
    # The app's test job also runs the control plane's decision checks, which
    # read a file of the app.
    src/hotline-control-plane-app/*) echo app ;;
    src/hotline/*) echo tools ;;
    # The tests read some of these specs, and the source of Stripe's.
    specs/*) echo proxy control-plane tools load ;;
    tools/stripe-openapi/*) echo control-plane tools ;;
    # They write files that the lint of a program compares.
    tools/c4-arch-lint/*) echo proxy control-plane tools ;;
    tools/go-lineage/* | tools/metrics-registry/*) echo proxy tools ;;
    # The proxy's decision checks read these.
    tools/aws-openapi/* | examples/* | site/*) echo proxy tools ;;
    # A decision links to it, and the proxy's checks follow the link.
    load/README.md) echo proxy tools load ;;
    load/*) echo tools load ;;
    deploy/*) echo proxy ;;
    # The decision checks of both programs read these.
    docs/* | .claude/* | *.md) echo proxy control-plane ;;
    *) echo proxy control-plane app tools load ;;
  esac
}

affected=" "
while IFS= read -r file; do
  affected+="$(parts_of "$file") "
done
for part in proxy control-plane app tools load; do
  if [[ $affected == *" $part "* ]]; then echo "$part=true"; else echo "$part=false"; fi
done
