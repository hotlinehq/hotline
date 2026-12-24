#!/usr/bin/env bash
# check-image-sbom.sh checks that the SBOM (the list of what is inside) in a
# saved image names a library of each kind, on every platform. The scanner that
# writes it finds the Go libraries in the program, and those of the browser app
# only by files that we add, so it could lose them unseen.
#   usage: check-image-sbom.sh IMAGE.tar NAME..., such as pkg:npm/react@
set -euo pipefail
image=$1
shift
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
tar -C "$work" -xf "$image"
sboms=$(grep -l '"predicateType": *"https://spdx.dev/Document' "$work"/blobs/sha256/* || true)
[ -n "$sboms" ] || { echo "the image has no SBOM"; exit 1; }
for sbom in $sboms; do
  for name in "$@"; do
    grep -qF "$name" "$sbom" || { echo "an SBOM of the image does not name $name"; exit 1; }
  done
done
echo "$(wc -l <<<"$sboms") SBOMs name $*"
