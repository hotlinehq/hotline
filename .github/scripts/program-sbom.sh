#!/usr/bin/env bash
# program-sbom.sh writes the SBOM (software bill of materials: the list of
# libraries inside) of the released programs, in CycloneDX form. It reads the
# list from a finished program, so it cannot name another version than the
# program holds: a list made from the module's own files did, as the programs are
# built with the versions of the whole Go workspace (Peter, 2026-12-24, Q50).
# One SBOM serves every program, so it fails when their libraries differ.
#   usage: program-sbom.sh FOLDER LABEL, with FOLDER/hotline-proxy_LABEL_*.tar.gz
set -euo pipefail
folder=$(cd "$1" && pwd)
label=$2
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

for tarball in "$folder/hotline-proxy_${label}"_*.tar.gz; do
  system=$(basename "$tarball" .tar.gz)
  mkdir "$work/$system"
  tar -C "$work/$system" -xzf "$tarball" hotline-proxy
  go version -m "$work/$system/hotline-proxy" |
    awk '$1 == "dep" || $1 == "=>" { print $1, $2, $3 }' > "$work/$system/libraries"
  [ -s "$work/$system/libraries" ] || { echo "$system names no library"; exit 1; }
done
for system in "$work"/*; do
  diff "$work/hotline-proxy_${label}_linux_amd64/libraries" "$system/libraries" || {
    echo "$(basename "$system") has other libraries than linux_amd64, so one SBOM cannot serve both"
    exit 1
  }
done

# The tool is pinned by version; Go checks it against its checksum database.
go run github.com/CycloneDX/cyclonedx-gomod/cmd/cyclonedx-gomod@v1.9.0 \
  bin -json -licenses=false -version "$label" \
  -output "$folder/hotline-proxy_${label}_sbom.cdx.json" "$work/hotline-proxy_${label}_linux_amd64/hotline-proxy"
